package htmlcss

import (
	"math"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Media queries (mediaqueries-4/5) and container queries
// (css-conditional-5 §container-rule) evaluated on css-syntax tokens, with
// the three-valued logic of mediaqueries-4 §3: a <general-enclosed> or an
// unknown feature value is "unknown", which `not` keeps unknown and which
// is false at the top. qui models a desktop browser window: a screen in
// light mode with a fine, hovering pointer.

// mqResult is a query's three-valued result.
type mqResult uint8

const (
	mqFalse mqResult = iota
	mqTrue
	mqUnknown
)

func mqBool(b bool) mqResult {
	if b {
		return mqTrue
	}
	return mqFalse
}

func (r mqResult) not() mqResult {
	switch r {
	case mqTrue:
		return mqFalse
	case mqFalse:
		return mqTrue
	}
	return mqUnknown
}

// mqEnv is what queries are evaluated against.
type mqEnv struct {
	width, height float64 // the viewport, or the query container's content box
	hasWidth      bool
	hasHeight     bool // a container answers height queries only with size containment
	container     bool
	em            float64
	// style answers a container style() query: (--name: value), or
	// (--name) alone (value "" with hasValue false).
	style func(name, value string, hasValue bool) mqResult
	// unknown, when set, records that a <general-enclosed> or unknown
	// feature was evaluated (container queries: such a query is false,
	// as in Chrome, whatever its boolean structure).
	unknown *bool
}

func (env mqEnv) sawUnknown() mqResult {
	if env.unknown != nil {
		*env.unknown = true
	}
	return mqUnknown
}

// mediaEnv is a document viewport's environment.
func mediaEnv(w, h float32) mqEnv {
	return mqEnv{width: float64(w), height: float64(h), hasWidth: true, hasHeight: true, em: initialRemPx}
}

// evalMediaList evaluates a <media-query-list>: true when any query is.
// An empty list is true; an invalid query is "not all".
func evalMediaList(src string, env mqEnv) bool {
	vs := csssyntax.ParseComponentValues(src)
	parts := splitTopCommas(vs)
	if len(parts) == 1 && len(trimCalcTokens(parts[0])) == 0 {
		return true
	}
	for _, p := range parts {
		if evalMediaQuery(trimCalcTokens(p), env) == mqTrue {
			return true
		}
	}
	return false
}

// evalMediaQuery evaluates one <media-query>.
func evalMediaQuery(vs []csssyntax.ComponentValue, env mqEnv) mqResult {
	s := &mqStream{v: vs}
	s.ws()
	if s.peekParen() || s.atIdent("not") && s.nextIsParen() {
		r, ok := s.condition(env, true)
		s.ws()
		if !ok || !s.end() {
			return mqFalse
		}
		return r
	}
	negate, only := false, false
	if s.atIdent("not") {
		negate = true
		s.next()
	} else if s.atIdent("only") {
		only = true
		s.next()
	}
	_ = only
	t := s.peek()
	if t == nil || t.Type != csssyntax.Ident {
		return mqFalse
	}
	mt := strings.ToLower(t.Value)
	switch mt {
	case "only", "not", "and", "or", "layer":
		return mqFalse // reserved: an invalid query
	}
	s.next()
	r := mqBool(mt == "all" || mt == "screen")
	if s.atIdent("and") {
		s.next()
		c, ok := s.condition(env, false)
		if !ok {
			return mqFalse
		}
		r = mqAnd(r, c)
	}
	s.ws()
	if !s.end() {
		return mqFalse
	}
	if negate {
		// `not` applies to the whole query; unknown stays false.
		if r == mqUnknown {
			return mqFalse
		}
		r = r.not()
	}
	return r
}

func mqAnd(a, b mqResult) mqResult {
	switch {
	case a == mqFalse || b == mqFalse:
		return mqFalse
	case a == mqTrue && b == mqTrue:
		return mqTrue
	}
	return mqUnknown
}

func mqOr(a, b mqResult) mqResult {
	switch {
	case a == mqTrue || b == mqTrue:
		return mqTrue
	case a == mqFalse && b == mqFalse:
		return mqFalse
	}
	return mqUnknown
}

type mqStream struct {
	v []csssyntax.ComponentValue
	i int
}

func (s *mqStream) ws() {
	for s.i < len(s.v) && s.v[s.i].Type == csssyntax.Whitespace {
		s.i++
	}
}
func (s *mqStream) end() bool { return s.i >= len(s.v) }
func (s *mqStream) peek() *csssyntax.ComponentValue {
	s.ws()
	if s.end() {
		return nil
	}
	return &s.v[s.i]
}
func (s *mqStream) next() { s.i++; s.ws() }
func (s *mqStream) atIdent(name string) bool {
	t := s.peek()
	return t != nil && t.Type == csssyntax.Ident && strings.EqualFold(t.Value, name)
}

// peekParen reports a token that can start a condition: ( … ), or a
// function (<general-enclosed>, style()) — but not a math function, which
// is a range feature's operand.
func (s *mqStream) peekParen() bool {
	return condStart(s.peek())
}

func condStart(t *csssyntax.ComponentValue) bool {
	return t != nil && (t.Type == csssyntax.LeftParen || t.Type == csssyntax.Function && !isMathFunction(t.Value))
}
func (s *mqStream) nextIsParen() bool {
	j := s.i + 1
	for j < len(s.v) && s.v[j].Type == csssyntax.Whitespace {
		j++
	}
	return j < len(s.v) && condStart(&s.v[j])
}

// condition: not <in-parens> | <in-parens> [and <in-parens>]* |
// <in-parens> [or <in-parens>]* (or only where orOK).
func (s *mqStream) condition(env mqEnv, orOK bool) (mqResult, bool) {
	if s.atIdent("not") {
		s.next()
		r, ok := s.inParens(env)
		return r.not(), ok
	}
	r, ok := s.inParens(env)
	if !ok {
		return mqFalse, false
	}
	switch {
	case s.atIdent("and"):
		for s.atIdent("and") {
			s.next()
			x, ok := s.inParens(env)
			if !ok {
				return mqFalse, false
			}
			r = mqAnd(r, x)
		}
	case s.atIdent("or"):
		if !orOK {
			return mqFalse, false
		}
		for s.atIdent("or") {
			s.next()
			x, ok := s.inParens(env)
			if !ok {
				return mqFalse, false
			}
			r = mqOr(r, x)
		}
	}
	return r, true
}

// inParens: ( <condition> ) | ( <feature> ) | style( … ) | <general-enclosed>.
func (s *mqStream) inParens(env mqEnv) (mqResult, bool) {
	t := s.peek()
	if t == nil {
		return mqFalse, false
	}
	s.next()
	switch t.Type {
	case csssyntax.LeftParen:
		inner := &mqStream{v: t.Children}
		inner.ws()
		if inner.peekParen() || inner.atIdent("not") && inner.nextIsParen() {
			r, ok := inner.condition(env, true)
			inner.ws()
			if ok && inner.end() {
				return r, true
			}
			return env.sawUnknown(), true // <general-enclosed>
		}
		r, ok := evalFeature(trimCalcTokens(t.Children), env)
		if !ok {
			return env.sawUnknown(), true
		}
		return r, true
	case csssyntax.Function:
		if env.container && strings.EqualFold(t.Value, "style") && env.style != nil {
			return evalStyleQuery(t.Children, env), true
		}
		return env.sawUnknown(), true // <general-enclosed> (and scroll-state())
	}
	return mqFalse, false
}

// evalStyleQuery evaluates style( <style-feature> ) on custom properties.
func evalStyleQuery(vs []csssyntax.ComponentValue, env mqEnv) mqResult {
	inner := &mqStream{v: vs}
	inner.ws()
	if inner.peekParen() || inner.atIdent("not") && inner.nextIsParen() {
		r, ok := inner.condition(env, true)
		if ok {
			return r
		}
		return mqUnknown
	}
	vs = trimCalcTokens(vs)
	if len(vs) == 0 || vs[0].Type != csssyntax.Ident || !strings.HasPrefix(vs[0].Value, "--") {
		return mqUnknown
	}
	name := vs[0].Value
	rest := trimCalcTokens(vs[1:])
	if len(rest) == 0 {
		return env.style(name, "", false)
	}
	if rest[0].Type != csssyntax.Colon {
		return mqUnknown
	}
	return env.style(name, tokensText(trimCalcTokens(rest[1:])), true)
}

// --- features ---

// mqValue is a feature value: a number (lengths in px, resolutions in
// dppx, ratios as their quotient) or an identifier.
type mqValue struct {
	num   float64
	ident string
	isNum bool
}

// evalFeature evaluates the inside of ( … ): a boolean, plain or range
// feature. ok is false for something that is not a feature (then the
// parens are <general-enclosed>).
func evalFeature(vs []csssyntax.ComponentValue, env mqEnv) (mqResult, bool) {
	if len(vs) == 1 && vs[0].Type == csssyntax.Ident {
		return featureBoolean(strings.ToLower(vs[0].Value), env)
	}
	for i := range vs {
		if vs[i].Type == csssyntax.Colon {
			name := trimCalcTokens(vs[:i])
			if len(name) != 1 || name[0].Type != csssyntax.Ident {
				return mqFalse, false
			}
			return featurePlain(strings.ToLower(name[0].Value), trimCalcTokens(vs[i+1:]), env)
		}
	}
	return featureRange(vs, env)
}

// featureKind describes a feature's value type.
type featureKind uint8

const (
	fRange featureKind = iota // a numeric range feature
	fDiscrete
)

// mediaFeatureValue is the environment's value of a feature.
func mediaFeatureValue(name string, env mqEnv) (mqValue, featureKind, mqResult) {
	num := func(v float64) (mqValue, featureKind, mqResult) { return mqValue{num: v, isNum: true}, fRange, mqTrue }
	id := func(v string) (mqValue, featureKind, mqResult) { return mqValue{ident: v}, fDiscrete, mqTrue }
	if env.container {
		switch name {
		case "width", "inline-size":
			if !env.hasWidth {
				return mqValue{}, fRange, mqUnknown
			}
			return num(env.width)
		case "height", "block-size":
			if !env.hasHeight {
				return mqValue{}, fRange, mqUnknown
			}
			return num(env.height)
		case "aspect-ratio":
			if !env.hasWidth || !env.hasHeight || env.height == 0 {
				return mqValue{}, fRange, mqUnknown
			}
			return num(env.width / env.height)
		case "orientation":
			if !env.hasWidth || !env.hasHeight {
				return mqValue{}, fDiscrete, mqUnknown
			}
			if env.height >= env.width {
				return id("portrait")
			}
			return id("landscape")
		}
		return mqValue{}, fRange, mqFalse
	}
	dpr := float64(devicePixelRatio())
	switch name {
	case "width", "device-width":
		return num(env.width)
	case "height", "device-height":
		return num(env.height)
	case "aspect-ratio", "device-aspect-ratio":
		if env.height == 0 {
			return num(math.Inf(1))
		}
		return num(env.width / env.height)
	case "resolution":
		return num(dpr)
	case "-webkit-device-pixel-ratio":
		return num(dpr)
	case "color":
		return num(8)
	case "color-index", "monochrome", "grid":
		return num(0)
	case "orientation":
		if env.height >= env.width {
			return id("portrait")
		}
		return id("landscape")
	case "prefers-color-scheme":
		return id("light")
	case "prefers-reduced-motion", "prefers-reduced-transparency", "prefers-contrast", "prefers-reduced-data":
		return id("no-preference")
	case "forced-colors", "inverted-colors":
		return id("none")
	case "hover", "any-hover":
		return id("hover")
	case "pointer", "any-pointer":
		return id("fine")
	case "scripting":
		return id("none")
	case "display-mode":
		return id("browser")
	case "update":
		return id("fast")
	case "overflow-block", "overflow-inline":
		return id("scroll")
	case "color-gamut":
		return id("srgb")
	case "dynamic-range", "video-dynamic-range":
		return id("standard")
	case "scan":
		return id("progressive")
	case "environment-blending":
		return id("opaque")
	case "-webkit-transform-3d":
		return num(1)
	}
	return mqValue{}, fRange, mqFalse
}

var knownMediaFeatures = map[string]bool{
	"width": true, "height": true, "aspect-ratio": true, "device-width": true, "device-height": true,
	"device-aspect-ratio": true, "resolution": true, "-webkit-device-pixel-ratio": true, "color": true,
	"color-index": true, "monochrome": true, "grid": true, "orientation": true, "prefers-color-scheme": true,
	"prefers-reduced-motion": true, "prefers-reduced-transparency": true, "prefers-contrast": true,
	"prefers-reduced-data": true, "forced-colors": true, "inverted-colors": true, "hover": true,
	"any-hover": true, "pointer": true, "any-pointer": true, "scripting": true, "display-mode": true,
	"update": true, "overflow-block": true, "overflow-inline": true, "color-gamut": true,
	"dynamic-range": true, "video-dynamic-range": true, "scan": true, "environment-blending": true,
	"-webkit-transform-3d": true,
}

var knownContainerFeatures = map[string]bool{
	"width": true, "height": true, "inline-size": true, "block-size": true, "aspect-ratio": true, "orientation": true,
}

func knownFeature(name string, env mqEnv) bool {
	if env.container {
		return knownContainerFeatures[name]
	}
	return knownMediaFeatures[name]
}

// featureBoolean evaluates (feature): true unless the value is zero or
// none (mediaqueries-4 §2.4.3).
func featureBoolean(name string, env mqEnv) (mqResult, bool) {
	if !knownFeature(name, env) {
		return mqFalse, false
	}
	v, _, r := mediaFeatureValue(name, env)
	if r != mqTrue {
		return r, true
	}
	if v.isNum {
		return mqBool(v.num != 0), true
	}
	switch v.ident {
	case "none", "no-preference", "light":
		// prefers-color-scheme has no false value; light is the default.
		if name == "prefers-color-scheme" {
			return mqTrue, true
		}
		return mqFalse, true
	}
	return mqTrue, true
}

// featurePlain evaluates (feature: value), including min- / max-.
func featurePlain(name string, vs []csssyntax.ComponentValue, env mqEnv) (mqResult, bool) {
	op := "="
	base := name
	if strings.HasPrefix(name, "min-") {
		op, base = ">=", name[4:]
	} else if strings.HasPrefix(name, "max-") {
		op, base = "<=", name[4:]
	}
	if base == "-webkit-min-device-pixel-ratio" || name == "-webkit-min-device-pixel-ratio" {
		op, base = ">=", "-webkit-device-pixel-ratio"
	} else if name == "-webkit-max-device-pixel-ratio" {
		op, base = "<=", "-webkit-device-pixel-ratio"
	}
	if !knownFeature(base, env) {
		return mqFalse, false
	}
	have, kind, r := mediaFeatureValue(base, env)
	if op != "=" && kind != fRange {
		return mqFalse, false // min-/max- only on range features
	}
	want, ok := featureOperand(base, vs, env)
	if !ok {
		return mqFalse, false
	}
	if r != mqTrue {
		return r, true
	}
	return mqBool(compareMQ(have, op, want)), true
}

// featureRange evaluates `name op v`, `v op name` and `v op name op v`.
func featureRange(vs []csssyntax.ComponentValue, env mqEnv) (mqResult, bool) {
	// Split into operands and comparison operators.
	var operands [][]csssyntax.ComponentValue
	var ops []string
	start := 0
	for i := 0; i < len(vs); i++ {
		if vs[i].Type != csssyntax.Delim || (vs[i].Delim != '<' && vs[i].Delim != '>' && vs[i].Delim != '=') {
			continue
		}
		op := string(vs[i].Delim)
		end := i
		if vs[i].Delim != '=' && i+1 < len(vs) && vs[i+1].Type == csssyntax.Delim && vs[i+1].Delim == '=' {
			op += "="
			i++
		}
		operands = append(operands, trimCalcTokens(vs[start:end]))
		ops = append(ops, op)
		start = i + 1
	}
	operands = append(operands, trimCalcTokens(vs[start:]))
	isName := func(o []csssyntax.ComponentValue) (string, bool) {
		if len(o) == 1 && o[0].Type == csssyntax.Ident {
			n := strings.ToLower(o[0].Value)
			if knownFeature(n, env) {
				return n, true
			}
		}
		return "", false
	}
	rangeCheck := func(name string, op string, o []csssyntax.ComponentValue, nameLeft bool) (mqResult, bool) {
		have, kind, r := mediaFeatureValue(name, env)
		if kind != fRange {
			return mqFalse, false
		}
		want, ok := featureOperand(name, o, env)
		if !ok {
			return mqFalse, false
		}
		if r != mqTrue {
			return r, true
		}
		if !nameLeft {
			op = flipOp(op)
		}
		return mqBool(compareMQ(have, op, want)), true
	}
	switch len(ops) {
	case 1:
		if n, ok := isName(operands[0]); ok {
			return rangeCheck(n, ops[0], operands[1], true)
		}
		if n, ok := isName(operands[1]); ok {
			return rangeCheck(n, ops[0], operands[0], false)
		}
	case 2:
		n, ok := isName(operands[1])
		if !ok || ops[0][0] != ops[1][0] || ops[0][0] == '=' {
			return mqFalse, false // a < b > c is invalid
		}
		a, ok1 := rangeCheck(n, ops[0], operands[0], false)
		b, ok2 := rangeCheck(n, ops[1], operands[2], true)
		if !ok1 || !ok2 {
			return mqFalse, false
		}
		return mqAnd(a, b), true
	}
	return mqFalse, false
}

// featureOperand parses a feature's value.
func featureOperand(name string, vs []csssyntax.ComponentValue, env mqEnv) (mqValue, bool) {
	if len(vs) == 0 {
		return mqValue{}, false
	}
	switch name {
	case "aspect-ratio", "device-aspect-ratio":
		// <ratio> = <number> [ / <number> ]?
		var nums []float64
		slash := false
		for i := range vs {
			switch t := &vs[i]; t.Type {
			case csssyntax.Whitespace:
			case csssyntax.Number:
				nums = append(nums, t.Num)
			case csssyntax.Delim:
				if t.Delim != '/' || slash || len(nums) != 1 {
					return mqValue{}, false
				}
				slash = true
			default:
				return mqValue{}, false
			}
		}
		switch {
		case len(nums) == 1 && !slash:
			return mqValue{num: nums[0], isNum: true}, true
		case len(nums) == 2 && slash:
			if nums[1] == 0 {
				return mqValue{num: math.Inf(1), isNum: true}, true
			}
			return mqValue{num: nums[0] / nums[1], isNum: true}, true
		}
		return mqValue{}, false
	}
	if len(vs) != 1 {
		return mqValue{}, false
	}
	t := &vs[0]
	_, kind, _ := mediaFeatureValue(name, env)
	if kind == fDiscrete {
		if t.Type != csssyntax.Ident {
			return mqValue{}, false
		}
		return mqValue{ident: strings.ToLower(t.Value)}, true
	}
	switch name {
	case "resolution":
		var v cssmath.Value
		var ok bool
		switch t.Type {
		case csssyntax.Dimension:
			v, ok = dimensionValue(t)
		case csssyntax.Function:
			v, ok = cssmath.Eval(t, cssmath.Env{Em: env.em, PctBase: -1})
		}
		if !ok || v.T != cssmath.Resolution {
			return mqValue{}, false
		}
		return mqValue{num: v.A, isNum: true}, true
	case "color", "color-index", "monochrome", "grid", "-webkit-device-pixel-ratio", "-webkit-transform-3d":
		switch t.Type {
		case csssyntax.Number:
			return mqValue{num: t.Num, isNum: true}, true
		case csssyntax.Function:
			v, ok := cssmath.Eval(t, cssmath.Env{PctBase: -1})
			if ok && v.IsNumber() {
				return mqValue{num: v.A, isNum: true}, true
			}
		}
		return mqValue{}, false
	}
	// A <length>.
	switch t.Type {
	case csssyntax.Number:
		if t.Num == 0 {
			return mqValue{num: 0, isNum: true}, true
		}
		return mqValue{}, false
	case csssyntax.Dimension:
		px, ok := mqLength(t.Num, t.Unit(), env)
		return mqValue{num: px, isNum: true}, ok
	case csssyntax.Function:
		v, ok := cssmath.Eval(t, cssmath.Env{Em: env.em, PctBase: -1})
		if !ok || v.T != cssmath.Length || v.B != 0 {
			return mqValue{}, false
		}
		return mqValue{num: v.A, isNum: true}, true
	}
	return mqValue{}, false
}

// mqLength converts a length in a query to px: em and rem are the initial
// font size, viewport units the viewport (mediaqueries-4 §1.3).
func mqLength(n float64, unit string, env mqEnv) (float64, bool) {
	u := strings.ToLower(unit)
	if _, ok := unitGroup(u); ok {
		c := &unitContext{vp: viewportSize{float32(env.width), float32(env.height)}, rem: initialRemPx, em: float32(env.em),
			font: initialRootUnits().font, rootFont: initialRootUnits().font, lh: initialRootUnits().lh, rlh: initialRootUnits().lh}
		if env.container {
			c.vp = defaultViewport()
		}
		c.cqW, c.cqH = c.vp[0], c.vp[1]
		return float64(float32(n) * c.unitPx(u)), true
	}
	v, ok := cssmath.EvalString("calc("+formatNum(n)+u+")", cssmath.Env{PctBase: -1})
	if !ok || v.T != cssmath.Length {
		return 0, false
	}
	return v.A, true
}

func dimensionValue(t *csssyntax.ComponentValue) (cssmath.Value, bool) {
	return cssmath.EvalString("calc("+formatNum(t.Num)+t.Unit()+")", cssmath.Env{PctBase: -1})
}

func formatNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func compareMQ(have mqValue, op string, want mqValue) bool {
	if !have.isNum || !want.isNum {
		return op == "=" && have.ident == want.ident && !have.isNum && !want.isNum
	}
	const eps = 1e-6
	switch op {
	case "=":
		return math.Abs(have.num-want.num) < eps
	case "<":
		return have.num < want.num-eps
	case "<=":
		return have.num <= want.num+eps
	case ">":
		return have.num > want.num+eps
	case ">=":
		return have.num >= want.num-eps
	}
	return false
}

// --- token helpers ---

func trimCalcTokens(vs []csssyntax.ComponentValue) []csssyntax.ComponentValue {
	for len(vs) > 0 && vs[0].Type == csssyntax.Whitespace {
		vs = vs[1:]
	}
	for len(vs) > 0 && vs[len(vs)-1].Type == csssyntax.Whitespace {
		vs = vs[:len(vs)-1]
	}
	return vs
}

func splitTopCommas(vs []csssyntax.ComponentValue) [][]csssyntax.ComponentValue {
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

// tokensText serializes component values (css-syntax-3 §9), for comparing
// style() query values with computed custom properties.
func tokensText(vs []csssyntax.ComponentValue) string {
	return strings.TrimSpace(csssyntax.SerializeComponentValues(vs))
}
