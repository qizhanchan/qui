package htmlcss

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Math functions (css-values-4 §10, Blink's CSSMathExpressionNode): calc(),
// min(), max(), clamp(), round(), mod(), rem(), the trigonometric and
// exponential functions, abs(), sign() and the constants e, pi, infinity
// and NaN, evaluated on css-syntax tokens with their types checked.
//
// A length may hold a percentage whose basis is unknown until layout: a
// <length-percentage> value is kept as px + pct% (calcValue.a, .b), which
// is exact for the linear operations (+, -, scaling). A function that is
// not linear in its argument (min, max, clamp, round, …) needs the basis:
// without one, such a value does not evaluate here (the caller keeps it
// for layout, see pctInsideMathFn).

// calcType is a math value's type (css-values-4 §10.7 type checking): the
// exponent of each base type. A percentage is typed as the length it
// resolves against (qui evaluates math only where % is a length), so
// calc(20% * 0.5em / 1px) is a length.
type calcType [5]int8

const (
	baseLength = iota
	baseAngle
	baseTime
	baseFrequency
	baseResolution
)

var (
	typeNumber     = calcType{}
	typeLength     = calcType{baseLength: 1}
	typeAngle      = calcType{baseAngle: 1}
	typeTime       = calcType{baseTime: 1}
	typeFrequency  = calcType{baseFrequency: 1}
	typeResolution = calcType{baseResolution: 1}
)

// calcValue is an evaluated math value a + b% (b, the percentage part of a
// length, scaled by any factors applied since).
type calcValue struct {
	t    calcType
	a, b float64
	pct  bool // the value is (or holds) a percentage
}

func (v calcValue) isNumber() bool { return v.t == typeNumber }

// calcEnv is the context math evaluation reads: the font size em resolves
// against and, when known (>= 0), the percentage basis.
type calcEnv struct {
	em      float64
	pctBase float64
}

// evalMathValue evaluates a value that is a single math function.
func evalMathValue(s string, env calcEnv) (calcValue, bool) {
	vs := csssyntax.ParseComponentValues(s)
	var fn *csssyntax.ComponentValue
	for i := range vs {
		if vs[i].Type == csssyntax.Whitespace {
			continue
		}
		if fn != nil {
			return calcValue{}, false
		}
		fn = &vs[i]
	}
	if fn == nil || fn.Type != csssyntax.Function {
		return calcValue{}, false
	}
	return env.function(fn)
}

// isMathFunction reports whether a function name is a math function.
func isMathFunction(name string) bool {
	switch strings.ToLower(name) {
	case "calc", "-webkit-calc", "min", "max", "clamp", "round", "mod", "rem",
		"sin", "cos", "tan", "asin", "acos", "atan", "atan2",
		"pow", "sqrt", "hypot", "log", "exp", "abs", "sign":
		return true
	}
	return false
}

// function evaluates a math function token.
func (env calcEnv) function(fn *csssyntax.ComponentValue) (calcValue, bool) {
	name := strings.ToLower(fn.Value)
	args := splitCalcArgs(fn.Children)
	switch name {
	case "calc", "-webkit-calc":
		if len(args) != 1 {
			return calcValue{}, false
		}
		return env.sum(args[0])
	}
	vals := make([]calcValue, 0, len(args))
	var strategy string
	for i, a := range args {
		if name == "round" && i == 0 && len(args) == 3 {
			if id, ok := singleIdent(a); ok {
				strategy = id
				continue
			}
		}
		v, ok := env.sum(a)
		if !ok {
			return calcValue{}, false
		}
		vals = append(vals, v)
	}
	if len(vals) == 0 {
		return calcValue{}, false
	}
	switch name {
	case "min", "max", "hypot":
		return env.reduce(name, vals)
	case "clamp":
		if len(vals) != 3 {
			return calcValue{}, false
		}
		// clamp(MIN, VAL, MAX) = max(MIN, min(VAL, MAX)): MIN wins over
		// MAX (css-values-4 §10.2).
		hi, ok := env.reduce("min", []calcValue{vals[1], vals[2]})
		if !ok {
			return calcValue{}, false
		}
		return env.reduce("max", []calcValue{vals[0], hi})
	case "round":
		if len(vals) == 1 {
			// The step defaults to 1 only for a <number>.
			if !vals[0].isNumber() {
				return calcValue{}, false
			}
			vals = append(vals, calcValue{a: 1})
		}
		if len(vals) != 2 {
			return calcValue{}, false
		}
		if strategy == "" {
			strategy = "nearest"
		}
		return env.stepped(name+":"+strategy, vals[0], vals[1])
	case "mod", "rem":
		if len(vals) != 2 {
			return calcValue{}, false
		}
		return env.stepped(name, vals[0], vals[1])
	case "abs", "sign":
		if len(vals) != 1 {
			return calcValue{}, false
		}
		x, ok := env.resolved(vals[0])
		if !ok {
			return calcValue{}, false
		}
		if name == "abs" {
			x.a = math.Abs(x.a)
			return x, true
		}
		s := 0.0
		switch {
		case x.a > 0:
			s = 1
		case x.a < 0:
			s = -1
		case math.IsNaN(x.a):
			s = math.NaN()
		}
		return calcValue{a: s}, true
	case "sin", "cos", "tan":
		if len(vals) != 1 || !vals[0].isNumber() && vals[0].t != typeAngle {
			return calcValue{}, false
		}
		r := vals[0].a
		if vals[0].t == typeAngle {
			r = r * math.Pi / 180
		}
		f := map[string]func(float64) float64{"sin": math.Sin, "cos": math.Cos, "tan": math.Tan}[name]
		return calcValue{a: f(r)}, true
	case "asin", "acos", "atan":
		if len(vals) != 1 || !vals[0].isNumber() {
			return calcValue{}, false
		}
		f := map[string]func(float64) float64{"asin": math.Asin, "acos": math.Acos, "atan": math.Atan}[name]
		return calcValue{t: typeAngle, a: f(vals[0].a) * 180 / math.Pi}, true
	case "atan2":
		if len(vals) != 2 || vals[0].t != vals[1].t {
			return calcValue{}, false
		}
		y, ok1 := env.resolved(vals[0])
		x, ok2 := env.resolved(vals[1])
		if !ok1 || !ok2 {
			return calcValue{}, false
		}
		return calcValue{t: typeAngle, a: math.Atan2(y.a, x.a) * 180 / math.Pi}, true
	case "pow":
		if len(vals) != 2 || !vals[0].isNumber() || !vals[1].isNumber() {
			return calcValue{}, false
		}
		return calcValue{a: math.Pow(vals[0].a, vals[1].a)}, true
	case "sqrt", "exp":
		if len(vals) != 1 || !vals[0].isNumber() {
			return calcValue{}, false
		}
		if name == "sqrt" {
			return calcValue{a: math.Sqrt(vals[0].a)}, true
		}
		return calcValue{a: math.Exp(vals[0].a)}, true
	case "log":
		if len(vals) < 1 || len(vals) > 2 || !vals[0].isNumber() {
			return calcValue{}, false
		}
		r := math.Log(vals[0].a)
		if len(vals) == 2 {
			if !vals[1].isNumber() {
				return calcValue{}, false
			}
			r /= math.Log(vals[1].a)
		}
		return calcValue{a: r}, true
	}
	return calcValue{}, false
}

// reduce evaluates min(), max() and hypot() over same-typed arguments.
func (env calcEnv) reduce(name string, vals []calcValue) (calcValue, bool) {
	out, ok := env.resolved(vals[0])
	if !ok {
		return calcValue{}, false
	}
	sum := out.a * out.a
	for _, v := range vals[1:] {
		x, ok := env.resolved(v)
		if !ok || out.t != x.t {
			return calcValue{}, false
		}
		switch name {
		case "min":
			if x.a < out.a || math.IsNaN(x.a) {
				out.a = x.a
			}
		case "max":
			if x.a > out.a || math.IsNaN(x.a) {
				out.a = x.a
			}
		case "hypot":
			sum += x.a * x.a
		}
	}
	if name == "hypot" {
		out.a = math.Sqrt(sum)
	}
	return out, true
}

// stepped evaluates round(), mod() and rem() (css-values-4 §10.3-10.4).
func (env calcEnv) stepped(op string, a, b calcValue) (calcValue, bool) {
	x, ok1 := env.resolved(a)
	step, ok2 := env.resolved(b)
	if !ok1 || !ok2 || x.t != step.t {
		return calcValue{}, false
	}
	A, B := x.a, step.a
	var r float64
	switch op {
	case "mod":
		if B == 0 || math.IsInf(A, 0) {
			r = math.NaN()
		} else {
			r = A - B*math.Floor(A/B)
			if math.IsInf(B, 0) && (A < 0) != (B < 0) && A != 0 {
				r = math.NaN()
			} else if math.IsInf(B, 0) {
				r = A
			}
		}
	case "rem":
		if B == 0 || math.IsInf(A, 0) {
			r = math.NaN()
		} else if math.IsInf(B, 0) {
			r = A
		} else {
			r = math.Mod(A, B)
		}
	default: // round:<strategy>
		if B == 0 {
			r = math.NaN()
			break
		}
		B = math.Abs(B)
		lo := math.Floor(A/B) * B
		hi := lo + B
		switch strings.TrimPrefix(op, "round:") {
		case "up":
			r = math.Ceil(A/B) * B
		case "down":
			r = lo
		case "to-zero":
			r = math.Trunc(A/B) * B
		case "nearest":
			if A-lo < hi-A {
				r = lo
			} else {
				r = hi // a tie rounds up (towards +∞)
			}
		default:
			return calcValue{}, false
		}
	}
	return calcValue{t: x.t, a: r}, true
}

// resolved folds a value's percentage part into px when the basis is
// known; a value still holding a percentage cannot feed a nonlinear
// function.
func (env calcEnv) resolved(v calcValue) (calcValue, bool) {
	if v.b == 0 {
		return v, true
	}
	if env.pctBase < 0 {
		return calcValue{}, false
	}
	return calcValue{t: v.t, a: v.a + v.b/100*env.pctBase, pct: true}, true
}

// sum evaluates <calc-sum> = <calc-product> [ [ '+' | '-' ] <calc-product> ]*.
// The operators must be surrounded by whitespace (css-values-4 §10.1).
func (env calcEnv) sum(vs []csssyntax.ComponentValue) (calcValue, bool) {
	vs = trimCalcWS(vs)
	start, op := 0, rune('+')
	var acc calcValue
	first := true
	for i := 0; i <= len(vs); i++ {
		at := i == len(vs)
		if !at {
			c := &vs[i]
			if c.Type != csssyntax.Delim || (c.Delim != '+' && c.Delim != '-') || i == 0 ||
				vs[i-1].Type != csssyntax.Whitespace || i+1 >= len(vs) || vs[i+1].Type != csssyntax.Whitespace {
				continue
			}
		}
		term, ok := env.product(vs[start:i])
		if !ok {
			return calcValue{}, false
		}
		if first {
			acc, first = term, false
		} else {
			if acc.t != term.t {
				return calcValue{}, false
			}
			sign := 1.0
			if op == '-' {
				sign = -1
			}
			acc = addCalc(acc, term, sign)
		}
		if !at {
			op = vs[i].Delim
			start = i + 1
		}
	}
	return acc, true
}

func addCalc(a, b calcValue, sign float64) calcValue {
	return calcValue{t: a.t, a: a.a + sign*b.a, b: a.b + sign*b.b, pct: a.pct || b.pct}
}

// product evaluates <calc-product> = <calc-value> [ [ '*' | '/' ] <calc-value> ]*.
func (env calcEnv) product(vs []csssyntax.ComponentValue) (calcValue, bool) {
	vs = trimCalcWS(vs)
	var acc calcValue
	have := false
	var op rune
	for i := 0; i < len(vs); i++ {
		c := &vs[i]
		if c.Type == csssyntax.Whitespace {
			continue
		}
		if c.Type == csssyntax.Delim && (c.Delim == '*' || c.Delim == '/') {
			if !have || op != 0 {
				return calcValue{}, false
			}
			op = c.Delim
			continue
		}
		v, ok := env.value(c)
		if !ok {
			return calcValue{}, false
		}
		switch {
		case !have:
			acc, have = v, true
			continue
		case op == 0:
			return calcValue{}, false // two values with no operator
		case op == '*':
			m, ok := env.multiply(acc, v, false)
			if !ok {
				return calcValue{}, false
			}
			acc = m
		case op == '/':
			m, ok := env.multiply(acc, v, true)
			if !ok {
				return calcValue{}, false
			}
			acc = m
		}
		op = 0
	}
	if !have || op != 0 {
		return calcValue{}, false
	}
	return acc, true
}

// multiply multiplies (or divides) two values, adding (or subtracting)
// their types (css-values-4 §10.7.3). It stays linear in the percentage
// basis while at most one factor holds a percentage — and a divisor none.
func (env calcEnv) multiply(x, y calcValue, divide bool) (calcValue, bool) {
	if x.b != 0 && y.b != 0 || divide && y.b != 0 {
		var ok1, ok2 bool
		if x, ok1 = env.resolved(x); !ok1 {
			return calcValue{}, false
		}
		if y, ok2 = env.resolved(y); !ok2 {
			return calcValue{}, false
		}
	}
	var out calcValue
	for i := range out.t {
		if divide {
			out.t[i] = x.t[i] - y.t[i]
		} else {
			out.t[i] = x.t[i] + y.t[i]
		}
	}
	out.pct = x.pct || y.pct
	switch {
	case divide:
		out.a, out.b = x.a/y.a, x.b/y.a
	case y.b != 0:
		out.a, out.b = x.a*y.a, x.a*y.b
	default:
		out.a, out.b = x.a*y.a, x.b*y.a
	}
	return out, true
}

// value evaluates one <calc-value>: a number, dimension, percentage,
// constant, nested ( <calc-sum> ) or math function.
func (env calcEnv) value(c *csssyntax.ComponentValue) (calcValue, bool) {
	switch c.Type {
	case csssyntax.Number:
		return calcValue{a: c.Num}, true
	case csssyntax.Percentage:
		return calcValue{t: typeLength, b: c.Num, pct: true}, true
	case csssyntax.Dimension:
		return env.dimension(c.Num, c.Unit())
	case csssyntax.Ident:
		switch strings.ToLower(c.Value) {
		case "e":
			return calcValue{a: math.E}, true
		case "pi":
			return calcValue{a: math.Pi}, true
		case "infinity":
			return calcValue{a: math.Inf(1)}, true
		case "-infinity":
			return calcValue{a: math.Inf(-1)}, true
		case "nan":
			return calcValue{a: math.NaN()}, true
		}
	case csssyntax.LeftParen:
		return env.sum(c.Children)
	case csssyntax.Function:
		if isMathFunction(c.Value) {
			return env.function(c)
		}
	}
	return calcValue{}, false
}

// dimension converts a dimension to its kind's canonical unit.
func (env calcEnv) dimension(n float64, unit string) (calcValue, bool) {
	u := strings.ToLower(unit)
	switch u {
	case "px":
		return calcValue{t: typeLength, a: n}, true
	case "em":
		em := env.em
		if em < 0 {
			em = initialRemPx
		}
		return calcValue{t: typeLength, a: n * em}, true
	case "rem":
		return calcValue{t: typeLength, a: n * initialRemPx}, true
	case "deg":
		return calcValue{t: typeAngle, a: n}, true
	case "grad":
		return calcValue{t: typeAngle, a: n * 0.9}, true
	case "rad":
		return calcValue{t: typeAngle, a: n * 180 / math.Pi}, true
	case "turn":
		return calcValue{t: typeAngle, a: n * 360}, true
	case "s":
		return calcValue{t: typeTime, a: n}, true
	case "ms":
		return calcValue{t: typeTime, a: n / 1000}, true
	case "hz":
		return calcValue{t: typeFrequency, a: n}, true
	case "khz":
		return calcValue{t: typeFrequency, a: n * 1000}, true
	case "dppx", "x":
		return calcValue{t: typeResolution, a: n}, true
	case "dpi":
		return calcValue{t: typeResolution, a: n / 96}, true
	case "dpcm":
		return calcValue{t: typeResolution, a: n * 2.54 / 96}, true
	}
	for _, p := range cssPxPerUnit {
		if u == p.unit {
			return calcValue{t: typeLength, a: n * float64(p.px)}, true
		}
	}
	return calcValue{}, false
}

// splitCalcArgs splits a function's arguments on top-level commas.
func splitCalcArgs(vs []csssyntax.ComponentValue) [][]csssyntax.ComponentValue {
	var out [][]csssyntax.ComponentValue
	start := 0
	for i := range vs {
		if vs[i].Type == csssyntax.Comma {
			out = append(out, vs[start:i])
			start = i + 1
		}
	}
	return append(out, vs[start:])
}

func trimCalcWS(vs []csssyntax.ComponentValue) []csssyntax.ComponentValue {
	for len(vs) > 0 && vs[0].Type == csssyntax.Whitespace {
		vs = vs[1:]
	}
	for len(vs) > 0 && vs[len(vs)-1].Type == csssyntax.Whitespace {
		vs = vs[:len(vs)-1]
	}
	return vs
}

func singleIdent(vs []csssyntax.ComponentValue) (string, bool) {
	vs = trimCalcWS(vs)
	if len(vs) == 1 && vs[0].Type == csssyntax.Ident {
		return strings.ToLower(vs[0].Value), true
	}
	return "", false
}

// mathLength evaluates a math function as a <length-percentage> in px,
// percentages against pctRef.
func mathLength(s string, fontSize, pctRef float32) (float32, bool) {
	v, ok := evalMathValue(s, calcEnv{em: float64(fontSize), pctBase: float64(pctRef)})
	if !ok {
		return 0, false
	}
	switch v.t {
	case typeLength:
		px := v.a + v.b/100*float64(pctRef)
		return finiteCalc(px), true
	case typeNumber:
		// A unitless zero is a length; other numbers are calc() operands
		// some callers accept (parseLengthOrNumber).
		return finiteCalc(v.a), true
	}
	return 0, false
}

// finiteCalc clamps a math result to the range a used value can take
// (css-values-4 §10.9: infinity clamps to the largest value, NaN is 0).
func finiteCalc(f float64) float32 {
	switch {
	case math.IsNaN(f):
		return 0
	case f > math.MaxFloat32/2:
		return math.MaxFloat32 / 2
	case f < -math.MaxFloat32/2:
		return -math.MaxFloat32 / 2
	}
	return float32(f)
}

// mathLengthPct evaluates a math function as px + a fraction of an
// unknown percentage basis.
func mathLengthPct(s string, fontSize float32) (px, frac float32, hasPct, ok bool) {
	v, ok := evalMathValue(s, calcEnv{em: float64(fontSize), pctBase: -1})
	if !ok || v.t != typeLength && !(v.isNumber() && v.a == 0) {
		return 0, 0, false, false
	}
	return finiteCalc(v.a), float32(v.b / 100), v.pct, true
}
