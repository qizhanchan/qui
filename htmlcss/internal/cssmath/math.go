// Package cssmath evaluates CSS math functions (css-values-4 §10):
// calc(), min(), max(), clamp(), round(), mod(), rem(), the trigonometric
// and exponential functions, abs(), sign() and the numeric constants, on
// css-syntax tokens with css-values-4 §10.7 type checking.
package cssmath

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// A length may hold a percentage whose basis is unknown until layout: such
// a value is kept as px + pct% (Value.A, Value.B), which is exact for the
// linear operations (+, -, scaling). A function that is not linear in its
// argument (min, max, clamp, round, …) needs the basis.

// Type is a math value's type (css-values-4 §10.7 type checking): the
// exponent of each base type. A percentage is typed as the length it
// resolves against (qui evaluates math only where % is a length), so
// calc(20% * 0.5em / 1px) is a length.
type Type [5]int8

const (
	baseLength = iota
	baseAngle
	baseTime
	baseFrequency
	baseResolution
)

var (
	Number     = Type{}
	Length     = Type{baseLength: 1}
	Angle      = Type{baseAngle: 1}
	Time       = Type{baseTime: 1}
	Frequency  = Type{baseFrequency: 1}
	Resolution = Type{baseResolution: 1}
)

// Value is an evaluated math value a + b% (b, the percentage part of a
// length, scaled by any factors applied since).
type Value struct {
	T    Type
	A, B float64
	Pct  bool // the value is (or holds) a percentage
}

// IsNumber reports a <number>.
func (v Value) IsNumber() bool { return v.T == Number }

// Env is the context math evaluation reads: the font size em resolves
// against and, when known (>= 0), the percentage basis.
type Env struct {
	Em      float64
	PctBase float64 // the percentage basis, < 0 when unknown

	// PercentNumber types a percentage as a <number> (PctBase's fraction)
	// instead of a length: color channels (css-color-5 relative colors).
	PercentNumber bool
	// Vars are identifiers standing for values: a relative color's channel
	// keywords (r, g, b, alpha, …).
	Vars map[string]Value
}

// EvalString evaluates a value that is a single math function.
func EvalString(s string, env Env) (Value, bool) {
	vs := csssyntax.ParseComponentValues(s)
	var fn *csssyntax.ComponentValue
	for i := range vs {
		if vs[i].Type == csssyntax.Whitespace {
			continue
		}
		if fn != nil {
			return Value{}, false
		}
		fn = &vs[i]
	}
	if fn == nil || fn.Type != csssyntax.Function {
		return Value{}, false
	}
	return env.function(fn)
}

// IsMathFunction reports whether a function name is a math function.
func IsMathFunction(name string) bool {
	switch strings.ToLower(name) {
	case "calc", "-webkit-calc", "min", "max", "clamp", "round", "mod", "rem",
		"sin", "cos", "tan", "asin", "acos", "atan", "atan2",
		"pow", "sqrt", "hypot", "log", "exp", "abs", "sign":
		return true
	}
	return false
}

// function evaluates a math function token.
func (env Env) function(fn *csssyntax.ComponentValue) (Value, bool) {
	name := strings.ToLower(fn.Value)
	args := splitCalcArgs(fn.Children)
	switch name {
	case "calc", "-webkit-calc":
		if len(args) != 1 {
			return Value{}, false
		}
		return env.sum(args[0])
	}
	vals := make([]Value, 0, len(args))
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
			return Value{}, false
		}
		vals = append(vals, v)
	}
	if len(vals) == 0 {
		return Value{}, false
	}
	switch name {
	case "min", "max", "hypot":
		return env.reduce(name, vals)
	case "clamp":
		if len(vals) != 3 {
			return Value{}, false
		}
		// clamp(MIN, VAL, MAX) = max(MIN, min(VAL, MAX)): MIN wins over
		// MAX (css-values-4 §10.2).
		hi, ok := env.reduce("min", []Value{vals[1], vals[2]})
		if !ok {
			return Value{}, false
		}
		return env.reduce("max", []Value{vals[0], hi})
	case "round":
		if len(vals) == 1 {
			// The step defaults to 1 only for a <number>.
			if !vals[0].IsNumber() {
				return Value{}, false
			}
			vals = append(vals, Value{A: 1})
		}
		if len(vals) != 2 {
			return Value{}, false
		}
		if strategy == "" {
			strategy = "nearest"
		}
		return env.stepped(name+":"+strategy, vals[0], vals[1])
	case "mod", "rem":
		if len(vals) != 2 {
			return Value{}, false
		}
		return env.stepped(name, vals[0], vals[1])
	case "abs", "sign":
		if len(vals) != 1 {
			return Value{}, false
		}
		x, ok := env.resolved(vals[0])
		if !ok {
			return Value{}, false
		}
		if name == "abs" {
			x.A = math.Abs(x.A)
			return x, true
		}
		s := 0.0
		switch {
		case x.A > 0:
			s = 1
		case x.A < 0:
			s = -1
		case math.IsNaN(x.A):
			s = math.NaN()
		}
		return Value{A: s}, true
	case "sin", "cos", "tan":
		if len(vals) != 1 || !vals[0].IsNumber() && vals[0].T != Angle {
			return Value{}, false
		}
		r := vals[0].A
		if vals[0].T == Angle {
			r = r * math.Pi / 180
		}
		f := map[string]func(float64) float64{"sin": math.Sin, "cos": math.Cos, "tan": math.Tan}[name]
		return Value{A: f(r)}, true
	case "asin", "acos", "atan":
		if len(vals) != 1 || !vals[0].IsNumber() {
			return Value{}, false
		}
		f := map[string]func(float64) float64{"asin": math.Asin, "acos": math.Acos, "atan": math.Atan}[name]
		return Value{T: Angle, A: f(vals[0].A) * 180 / math.Pi}, true
	case "atan2":
		if len(vals) != 2 || vals[0].T != vals[1].T {
			return Value{}, false
		}
		y, ok1 := env.resolved(vals[0])
		x, ok2 := env.resolved(vals[1])
		if !ok1 || !ok2 {
			return Value{}, false
		}
		return Value{T: Angle, A: math.Atan2(y.A, x.A) * 180 / math.Pi}, true
	case "pow":
		if len(vals) != 2 || !vals[0].IsNumber() || !vals[1].IsNumber() {
			return Value{}, false
		}
		return Value{A: math.Pow(vals[0].A, vals[1].A)}, true
	case "sqrt", "exp":
		if len(vals) != 1 || !vals[0].IsNumber() {
			return Value{}, false
		}
		if name == "sqrt" {
			return Value{A: math.Sqrt(vals[0].A)}, true
		}
		return Value{A: math.Exp(vals[0].A)}, true
	case "log":
		if len(vals) < 1 || len(vals) > 2 || !vals[0].IsNumber() {
			return Value{}, false
		}
		r := math.Log(vals[0].A)
		if len(vals) == 2 {
			if !vals[1].IsNumber() {
				return Value{}, false
			}
			r /= math.Log(vals[1].A)
		}
		return Value{A: r}, true
	}
	return Value{}, false
}

// reduce evaluates min(), max() and hypot() over same-typed arguments.
func (env Env) reduce(name string, vals []Value) (Value, bool) {
	out, ok := env.resolved(vals[0])
	if !ok {
		return Value{}, false
	}
	sum := out.A * out.A
	for _, v := range vals[1:] {
		x, ok := env.resolved(v)
		if !ok || out.T != x.T {
			return Value{}, false
		}
		switch name {
		case "min":
			if x.A < out.A || math.IsNaN(x.A) {
				out.A = x.A
			}
		case "max":
			if x.A > out.A || math.IsNaN(x.A) {
				out.A = x.A
			}
		case "hypot":
			sum += x.A * x.A
		}
	}
	if name == "hypot" {
		out.A = math.Sqrt(sum)
	}
	return out, true
}

// stepped evaluates round(), mod() and rem() (css-values-4 §10.3-10.4).
func (env Env) stepped(op string, a, b Value) (Value, bool) {
	x, ok1 := env.resolved(a)
	step, ok2 := env.resolved(b)
	if !ok1 || !ok2 || x.T != step.T {
		return Value{}, false
	}
	A, B := x.A, step.A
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
			return Value{}, false
		}
	}
	return Value{T: x.T, A: r}, true
}

// resolved folds a value's percentage part into px when the basis is
// known; a value still holding a percentage cannot feed a nonlinear
// function.
func (env Env) resolved(v Value) (Value, bool) {
	if v.B == 0 {
		return v, true
	}
	if env.PctBase < 0 {
		return Value{}, false
	}
	return Value{T: v.T, A: v.A + v.B/100*env.PctBase, Pct: true}, true
}

// sum evaluates <calc-sum> = <calc-product> [ [ '+' | '-' ] <calc-product> ]*.
// The operators must be surrounded by whitespace (css-values-4 §10.1).
func (env Env) sum(vs []csssyntax.ComponentValue) (Value, bool) {
	vs = trimCalcWS(vs)
	start, op := 0, rune('+')
	var acc Value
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
			return Value{}, false
		}
		if first {
			acc, first = term, false
		} else {
			if acc.T != term.T {
				return Value{}, false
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

func addCalc(a, b Value, sign float64) Value {
	return Value{T: a.T, A: a.A + sign*b.A, B: a.B + sign*b.B, Pct: a.Pct || b.Pct}
}

// product evaluates <calc-product> = <calc-value> [ [ '*' | '/' ] <calc-value> ]*.
func (env Env) product(vs []csssyntax.ComponentValue) (Value, bool) {
	vs = trimCalcWS(vs)
	var acc Value
	have := false
	var op rune
	for i := 0; i < len(vs); i++ {
		c := &vs[i]
		if c.Type == csssyntax.Whitespace {
			continue
		}
		if c.Type == csssyntax.Delim && (c.Delim == '*' || c.Delim == '/') {
			if !have || op != 0 {
				return Value{}, false
			}
			op = c.Delim
			continue
		}
		v, ok := env.value(c)
		if !ok {
			return Value{}, false
		}
		switch {
		case !have:
			acc, have = v, true
			continue
		case op == 0:
			return Value{}, false // two values with no operator
		case op == '*':
			m, ok := env.multiply(acc, v, false)
			if !ok {
				return Value{}, false
			}
			acc = m
		case op == '/':
			m, ok := env.multiply(acc, v, true)
			if !ok {
				return Value{}, false
			}
			acc = m
		}
		op = 0
	}
	if !have || op != 0 {
		return Value{}, false
	}
	return acc, true
}

// multiply multiplies (or divides) two values, adding (or subtracting)
// their types (css-values-4 §10.7.3). It stays linear in the percentage
// basis while at most one factor holds a percentage — and a divisor none.
func (env Env) multiply(x, y Value, divide bool) (Value, bool) {
	if x.B != 0 && y.B != 0 || divide && y.B != 0 {
		var ok1, ok2 bool
		if x, ok1 = env.resolved(x); !ok1 {
			return Value{}, false
		}
		if y, ok2 = env.resolved(y); !ok2 {
			return Value{}, false
		}
	}
	var out Value
	for i := range out.T {
		if divide {
			out.T[i] = x.T[i] - y.T[i]
		} else {
			out.T[i] = x.T[i] + y.T[i]
		}
	}
	out.Pct = x.Pct || y.Pct
	switch {
	case divide:
		out.A, out.B = x.A/y.A, x.B/y.A
	case y.B != 0:
		out.A, out.B = x.A*y.A, x.A*y.B
	default:
		out.A, out.B = x.A*y.A, x.B*y.A
	}
	return out, true
}

// value evaluates one <calc-value>: a number, dimension, percentage,
// constant, nested ( <calc-sum> ) or math function.
func (env Env) value(c *csssyntax.ComponentValue) (Value, bool) {
	switch c.Type {
	case csssyntax.Number:
		return Value{A: c.Num}, true
	case csssyntax.Percentage:
		if env.PercentNumber {
			return Value{A: c.Num / 100 * env.PctBase}, true
		}
		return Value{T: Length, B: c.Num, Pct: true}, true
	case csssyntax.Dimension:
		return env.dimension(c.Num, c.Unit())
	case csssyntax.Ident:
		if v, ok := env.Vars[strings.ToLower(c.Value)]; ok {
			return v, true
		}
		switch strings.ToLower(c.Value) {
		case "e":
			return Value{A: math.E}, true
		case "pi":
			return Value{A: math.Pi}, true
		case "infinity":
			return Value{A: math.Inf(1)}, true
		case "-infinity":
			return Value{A: math.Inf(-1)}, true
		case "nan":
			return Value{A: math.NaN()}, true
		}
	case csssyntax.LeftParen:
		return env.sum(c.Children)
	case csssyntax.Function:
		if IsMathFunction(c.Value) {
			return env.function(c)
		}
	}
	return Value{}, false
}

// dimension converts a dimension to its kind's canonical unit.
func (env Env) dimension(n float64, unit string) (Value, bool) {
	u := strings.ToLower(unit)
	switch u {
	case "px":
		return Value{T: Length, A: n}, true
	case "em":
		em := env.Em
		if em < 0 {
			em = initialRem
		}
		return Value{T: Length, A: n * em}, true
	case "rem":
		return Value{T: Length, A: n * initialRem}, true
	case "deg":
		return Value{T: Angle, A: n}, true
	case "grad":
		return Value{T: Angle, A: n * 0.9}, true
	case "rad":
		return Value{T: Angle, A: n * 180 / math.Pi}, true
	case "turn":
		return Value{T: Angle, A: n * 360}, true
	case "s":
		return Value{T: Time, A: n}, true
	case "ms":
		return Value{T: Time, A: n / 1000}, true
	case "hz":
		return Value{T: Frequency, A: n}, true
	case "khz":
		return Value{T: Frequency, A: n * 1000}, true
	case "dppx", "x":
		return Value{T: Resolution, A: n}, true
	case "dpi":
		return Value{T: Resolution, A: n / 96}, true
	case "dpcm":
		return Value{T: Resolution, A: n * 2.54 / 96}, true
	}
	for _, p := range cssPxPerUnit {
		if u == p.unit {
			return Value{T: Length, A: n * p.px}, true
		}
	}
	return Value{}, false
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

// initialRem is 1rem where no root applies (callers absolutize rem first).
const initialRem = 16

// absolute length units in px (css-values-4 §6.2.1).
var cssPxPerUnit = [...]struct {
	unit string
	px   float64
}{
	{"cm", 96 / 2.54}, {"mm", 96 / 25.4}, {"q", 96 / 101.6},
	{"in", 96}, {"pc", 16}, {"pt", 96.0 / 72},
}

// Eval evaluates a math function token.
func Eval(fn *csssyntax.ComponentValue, env Env) (Value, bool) {
	if fn.Type != csssyntax.Function || !IsMathFunction(fn.Value) {
		return Value{}, false
	}
	return env.function(fn)
}
