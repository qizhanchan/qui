package cssprops

import (
	"strings"
)

// baseType names a target numeric type. The first seven are the base types
// of css-values-4 §10.7.1 ("CSSNumericType"); number and integer have no
// base type.
type baseType int8

const (
	baseLength baseType = iota
	baseAngle
	baseTime
	baseFrequency
	baseResolution
	baseFlex
	basePercent
	nBase

	baseNumber  baseType = 100
	baseInteger baseType = 101
)

// unitBase maps a dimension unit (lowercase) to its base type
// (css-values-4 §6-§7, css-values-4 §6.1 container units, css-grid-2 fr).
var unitBase = func() map[string]baseType {
	m := map[string]baseType{}
	for _, u := range strings.Fields(`em rem ex rex cap rcap ch rch ic ric lh rlh
		vw svw lvw dvw vh svh lvh dvh vi svi lvi dvi vb svb lvb dvb
		vmin svmin lvmin dvmin vmax svmax lvmax dvmax
		cqw cqh cqi cqb cqmin cqmax
		cm mm q in pt pc px`) {
		m[u] = baseLength
	}
	for _, u := range []string{"deg", "grad", "rad", "turn"} {
		m[u] = baseAngle
	}
	for _, u := range []string{"s", "ms"} {
		m[u] = baseTime
	}
	for _, u := range []string{"hz", "khz"} {
		m[u] = baseFrequency
	}
	for _, u := range []string{"dpi", "dpcm", "dppx", "x"} {
		m[u] = baseResolution
	}
	m["fr"] = baseFlex
	return m
}()

// ctype is a CSSNumericType (css-values-4 §10.7.1): an exponent per base
// type plus a percent hint (-1 for none).
type ctype struct {
	e    [nBase]int8
	hint int8
}

func newType() ctype { return ctype{hint: -1} }

func typeOf(b baseType) ctype {
	t := newType()
	t.e[b] = 1
	return t
}

// applyHint applies a percent hint (css-typed-om "apply the percent hint").
func (t ctype) applyHint(h int8) ctype {
	t.hint = h
	if h >= 0 && t.e[basePercent] != 0 {
		t.e[h] += t.e[basePercent]
		t.e[basePercent] = 0
	}
	return t
}

func (t ctype) equalExps(u ctype) bool { return t.e == u.e }

// addTypes implements "add two types" (css-typed-om §5.6.4, referenced by
// css-values-4 §10.7.1).
func addTypes(a, b ctype) (ctype, bool) {
	switch {
	case a.hint >= 0 && b.hint >= 0 && a.hint != b.hint:
		return ctype{}, false
	case a.hint >= 0 && b.hint < 0:
		b = b.applyHint(a.hint)
	case b.hint >= 0 && a.hint < 0:
		a = a.applyHint(b.hint)
	}
	if a.equalExps(b) {
		return a, true
	}
	pa, pb := a.e[basePercent] != 0, b.e[basePercent] != 0
	other := func(t ctype) bool {
		for i := baseType(0); i < basePercent; i++ {
			if t.e[i] != 0 {
				return true
			}
		}
		return false
	}
	if (pa || pb) && (other(a) || other(b)) {
		for h := baseType(0); h < basePercent; h++ {
			aa, bb := a.applyHint(int8(h)), b.applyHint(int8(h))
			if aa.equalExps(bb) {
				return aa, true
			}
		}
	}
	return ctype{}, false
}

// multiplyTypes implements "multiply two types".
func multiplyTypes(a, b ctype) (ctype, bool) {
	switch {
	case a.hint >= 0 && b.hint >= 0 && a.hint != b.hint:
		return ctype{}, false
	case a.hint >= 0 && b.hint < 0:
		b = b.applyHint(a.hint)
	case b.hint >= 0 && a.hint < 0:
		a = a.applyHint(b.hint)
	}
	r := a
	for i := range r.e {
		r.e[i] += b.e[i]
	}
	return r, true
}

func invertType(a ctype) ctype {
	for i := range a.e {
		a.e[i] = -a.e[i]
	}
	return a
}

func (t ctype) isNumber() bool {
	for _, e := range t.e {
		if e != 0 {
			return false
		}
	}
	return t.hint < 0
}

// matches reports whether t matches the target (css-values-4 §10.7.1
// "a type matches <length>" etc.): the only non-zero exponent is 1 for the
// target's base, or percent when percentages are allowed.
func (t ctype) matches(tg numTarget) bool {
	switch tg.base {
	case baseNumber, baseInteger:
		if t.isNumber() {
			return true
		}
		if tg.percent {
			return t.onlyBase(basePercent) && t.hint < 0
		}
		return false
	case basePercent:
		return t.onlyBase(basePercent) && t.hint < 0
	}
	if t.onlyBase(tg.base) {
		return tg.percent || t.hint < 0
	}
	return tg.percent && t.onlyBase(basePercent)
}

func (t ctype) onlyBase(b baseType) bool {
	for i, e := range t.e {
		if baseType(i) == b {
			if e != 1 {
				return false
			}
		} else if e != 0 {
			return false
		}
	}
	return true
}

// numTarget is what a numeric primitive accepts.
type numTarget struct {
	base    baseType
	percent bool // <X-percentage>
}

// mathFunctions are css-values-4 §10 (plus sibling-index()/sibling-count()
// from css-values-5 §8, which Blink ships).
var mathFunctions = map[string]bool{
	"calc": true, "min": true, "max": true, "clamp": true, "round": true, "mod": true,
	"rem": true, "sin": true, "cos": true, "tan": true, "asin": true, "acos": true,
	"atan": true, "atan2": true, "pow": true, "sqrt": true, "hypot": true, "log": true,
	"exp": true, "abs": true, "sign": true, "sibling-index": true, "sibling-count": true,
}

// numeric matches one component value against a numeric target.
func (m *matcher) numeric(tg numTarget, n *Node, v ComponentValue) bool {
	inRange := func(f float64) bool {
		return !n.HasRange || f >= n.RangeMin && f <= n.RangeMax
	}
	switch v.Kind() {
	case KindNumber:
		switch tg.base {
		case baseNumber:
			return inRange(v.Number())
		case baseInteger:
			return v.IsInteger() && inRange(v.Number())
		case baseLength:
			// css-values-4 §6.1: unitless zero is a <length>.
			return v.Number() == 0 && inRange(0)
		}
		return false
	case KindPercentage:
		if tg.base == basePercent || tg.percent {
			return inRange(v.Number())
		}
		return false
	case KindDimension:
		b, ok := unitBase[strings.ToLower(v.Unit())]
		if !ok || b != tg.base {
			return false
		}
		return inRange(v.Number())
	case KindFunction:
		name := strings.ToLower(v.Text())
		if !mathFunctions[name] {
			return false
		}
		t, ok := m.mathType(v, tg)
		if !ok {
			return false
		}
		return t.matches(tg)
	case KindIdent:
		if m.channelKW[strings.ToLower(v.Text())] {
			return tg.base == baseNumber || tg.base == basePercent || tg.base == baseAngle || tg.percent
		}
	}
	return false
}

// mathType type-checks a math function (css-values-4 §10.7). Percentages
// are allowed only when the target allows them; they then resolve against
// the target's base type through the percent hint.
func (m *matcher) mathType(fn ComponentValue, tg numTarget) (ctype, bool) {
	c := &calcChecker{m: m, tg: tg}
	t, ok := c.function(fn)
	if !ok {
		return ctype{}, false
	}
	return t, true
}

type calcChecker struct {
	m     *matcher
	tg    numTarget
	depth int
}

func (c *calcChecker) function(fn ComponentValue) (ctype, bool) {
	c.depth++
	defer func() { c.depth-- }()
	if c.depth > 32 {
		return ctype{}, false
	}
	name := strings.ToLower(fn.Text())
	args := splitArgs(fn.Children())
	sums := func(lo, hi int) ([]ctype, bool) {
		if len(args) < lo || hi >= 0 && len(args) > hi {
			return nil, false
		}
		var ts []ctype
		for _, a := range args {
			t, ok := c.sum(a)
			if !ok {
				return nil, false
			}
			ts = append(ts, t)
		}
		return ts, true
	}
	addAll := func(ts []ctype) (ctype, bool) {
		r := ts[0]
		for _, t := range ts[1:] {
			var ok bool
			if r, ok = addTypes(r, t); !ok {
				return ctype{}, false
			}
		}
		return r, true
	}
	number := func(ts []ctype) (ctype, bool) {
		for _, t := range ts {
			if !t.isNumber() {
				return ctype{}, false
			}
		}
		return newType(), true
	}
	switch name {
	case "calc":
		ts, ok := sums(1, 1)
		if !ok {
			return ctype{}, false
		}
		return ts[0], true
	case "min", "max", "hypot":
		ts, ok := sums(1, -1)
		if !ok {
			return ctype{}, false
		}
		return addAll(ts)
	case "clamp":
		if len(args) != 3 {
			return ctype{}, false
		}
		var ts []ctype
		for i, a := range args {
			if (i == 0 || i == 2) && isNoneArg(a) {
				continue
			}
			t, ok := c.sum(a)
			if !ok {
				return ctype{}, false
			}
			ts = append(ts, t)
		}
		return addAll(ts)
	case "round":
		if len(args) > 0 && len(stripWS(args[0])) == 1 && stripWS(args[0])[0].Kind() == KindIdent {
			switch strings.ToLower(stripWS(args[0])[0].Text()) {
			case "nearest", "up", "down", "to-zero":
				args = args[1:]
			}
		}
		ts, ok := sums(1, 2)
		if !ok {
			return ctype{}, false
		}
		return addAll(ts)
	case "mod", "rem", "atan2":
		ts, ok := sums(2, 2)
		if !ok {
			return ctype{}, false
		}
		t, ok := addAll(ts)
		if !ok {
			return ctype{}, false
		}
		if name == "atan2" {
			return typeOf(baseAngle), true
		}
		return t, true
	case "abs":
		ts, ok := sums(1, 1)
		if !ok {
			return ctype{}, false
		}
		return ts[0], true
	case "sign":
		if _, ok := sums(1, 1); !ok {
			return ctype{}, false
		}
		return newType(), true
	case "sin", "cos", "tan":
		ts, ok := sums(1, 1)
		if !ok {
			return ctype{}, false
		}
		if !ts[0].isNumber() && !ts[0].onlyBase(baseAngle) {
			return ctype{}, false
		}
		return newType(), true
	case "asin", "acos", "atan":
		ts, ok := sums(1, 1)
		if !ok {
			return ctype{}, false
		}
		if _, ok := number(ts); !ok {
			return ctype{}, false
		}
		return typeOf(baseAngle), true
	case "pow", "log":
		lo, hi := 2, 2
		if name == "log" {
			lo = 1
		}
		ts, ok := sums(lo, hi)
		if !ok {
			return ctype{}, false
		}
		return number(ts)
	case "sqrt", "exp":
		ts, ok := sums(1, 1)
		if !ok {
			return ctype{}, false
		}
		return number(ts)
	case "sibling-index", "sibling-count":
		if len(stripWS(fn.Children())) != 0 {
			return ctype{}, false
		}
		return newType(), true
	}
	return ctype{}, false
}

func isNoneArg(a []ComponentValue) bool {
	a = stripWS(a)
	return len(a) == 1 && a[0].Kind() == KindIdent && strings.EqualFold(a[0].Text(), "none")
}

// splitArgs splits a function's contents at top-level commas. An empty
// content gives no arguments.
func splitArgs(vals []ComponentValue) [][]ComponentValue {
	if len(stripWS(vals)) == 0 {
		return nil
	}
	var out [][]ComponentValue
	cur := []ComponentValue{}
	for _, v := range vals {
		if v.Kind() == KindComma {
			out = append(out, cur)
			cur = []ComponentValue{}
			continue
		}
		cur = append(cur, v)
	}
	return append(out, cur)
}

// sum type-checks <calc-sum> = <calc-product> [ [ '+' | '-' ] <calc-product> ]*
// where '+' and '-' must be surrounded by whitespace (css-values-4 §10.1).
func (c *calcChecker) sum(vals []ComponentValue) (ctype, bool) {
	// Trim surrounding whitespace.
	for len(vals) > 0 && vals[0].Kind() == KindWhitespace {
		vals = vals[1:]
	}
	for len(vals) > 0 && vals[len(vals)-1].Kind() == KindWhitespace {
		vals = vals[:len(vals)-1]
	}
	if len(vals) == 0 {
		return ctype{}, false
	}
	var (
		result ctype
		have   bool
		start  = 0
	)
	flush := func(end int) bool {
		t, ok := c.product(vals[start:end])
		if !ok {
			return false
		}
		if !have {
			result, have = t, true
			return true
		}
		result, ok = addTypes(result, t)
		return ok
	}
	for i := 1; i+1 < len(vals); i++ {
		v := vals[i]
		if v.Kind() == KindDelim && (v.Text() == "+" || v.Text() == "-") &&
			vals[i-1].Kind() == KindWhitespace && vals[i+1].Kind() == KindWhitespace {
			if !flush(i) {
				return ctype{}, false
			}
			start = i + 1
		}
	}
	if !flush(len(vals)) {
		return ctype{}, false
	}
	return result, true
}

// product type-checks <calc-product> = <calc-value> [ [ '*' | '/' ] <calc-value> ]*.
func (c *calcChecker) product(vals []ComponentValue) (ctype, bool) {
	vals = stripWS(vals)
	if len(vals) == 0 || len(vals)%2 == 0 {
		return ctype{}, false
	}
	t, ok := c.value(vals[0])
	if !ok {
		return ctype{}, false
	}
	for i := 1; i+1 < len(vals); i += 2 {
		op := vals[i]
		if op.Kind() != KindDelim || op.Text() != "*" && op.Text() != "/" {
			return ctype{}, false
		}
		u, ok := c.value(vals[i+1])
		if !ok {
			return ctype{}, false
		}
		if op.Text() == "/" {
			u = invertType(u)
		}
		if t, ok = multiplyTypes(t, u); !ok {
			return ctype{}, false
		}
	}
	return t, true
}

// value type-checks <calc-value> = <number> | <dimension> | <percentage> |
// <calc-keyword> | ( <calc-sum> ) | a nested math function.
func (c *calcChecker) value(v ComponentValue) (ctype, bool) {
	switch v.Kind() {
	case KindNumber:
		return newType(), true
	case KindDimension:
		b, ok := unitBase[strings.ToLower(v.Unit())]
		if !ok {
			return ctype{}, false
		}
		return typeOf(b), true
	case KindPercentage:
		// Percentages are only valid where the context allows them
		// (css-values-4 §10.7: "if percentages are not allowed ... the
		// math function is invalid").
		if !c.tg.percent && c.tg.base != basePercent {
			return ctype{}, false
		}
		t := typeOf(basePercent)
		if c.tg.percent && c.tg.base < nBase {
			// Percentages resolve against the target type.
			return t, true
		}
		return t, true
	case KindIdent:
		switch strings.ToLower(v.Text()) {
		case "e", "pi", "infinity", "-infinity", "nan":
			return newType(), true
		}
		if c.m.channelKW[strings.ToLower(v.Text())] {
			return newType(), true
		}
		return ctype{}, false
	case KindBlock:
		if v.Text() != "(" {
			return ctype{}, false
		}
		return c.sum(v.Children())
	case KindFunction:
		name := strings.ToLower(v.Text())
		if (name == "anchor" || name == "anchor-size") && c.tg.base == baseLength {
			// css-anchor-position-1 §2.2 / §3.1: anchor() and anchor-size()
			// are <length>s inside math functions (`top: calc(anchor(bottom)
			// + 4px)`); the property's own grammar decides where they go.
			return typeOf(baseLength), true
		}
		if !mathFunctions[name] {
			return ctype{}, false
		}
		return c.function(v)
	}
	return ctype{}, false
}
