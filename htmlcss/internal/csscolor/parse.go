package csscolor

import (
	"math"
	"strings"
	"sync"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Kind is what a parsed color value is.
type Kind uint8

const (
	Absolute     Kind = iota // a color known at parse time
	CurrentColor             // currentcolor: the used `color`
	LightDark                // light-dark(A, B)
	Mix                      // color-mix() over a deferred color
	Relative                 // a relative color over a deferred origin
	Contrast                 // contrast-color() over a deferred color
)

// Value is a parsed <color>. Only an Absolute value is resolved at parse
// time; the others resolve where the color is used (Resolve).
type Value struct {
	Kind  Kind
	Color Color

	A, B *Value // LightDark: the light and dark colors; Mix: the two colors

	mix mixSpec // Mix
	rel *relSpec
}

// Context is what resolving a deferred color reads.
type Context struct {
	CurrentColor Color
	Dark         bool // the used color-scheme is dark
}

// Resolve returns the absolute color a value stands for in ctx.
func (v *Value) Resolve(ctx Context) Color {
	switch v.Kind {
	case CurrentColor:
		return ctx.CurrentColor
	case LightDark:
		if ctx.Dark {
			return v.B.Resolve(ctx)
		}
		return v.A.Resolve(ctx)
	case Mix:
		c, _ := mixColors(v.mix, v.A.Resolve(ctx), v.B.Resolve(ctx))
		return c
	case Relative:
		c, _ := v.rel.compute(v.rel.origin.Resolve(ctx))
		return c
	case Contrast:
		return contrastColor(v.A.Resolve(ctx))
	}
	return v.Color
}

// DependsOnCurrentColor reports a value whose color follows `color`.
func (v *Value) DependsOnCurrentColor() bool {
	switch v.Kind {
	case CurrentColor:
		return true
	case LightDark, Mix:
		return v.A.DependsOnCurrentColor() || v.B.DependsOnCurrentColor()
	case Contrast:
		return v.A.DependsOnCurrentColor()
	case Relative:
		return v.rel.origin.DependsOnCurrentColor()
	}
	return false
}

var parseCache sync.Map // string → *Value (nil: invalid)

// ParseString parses a <color> from text.
func ParseString(s string) (*Value, bool) {
	if v, ok := parseCache.Load(s); ok {
		pv, _ := v.(*Value)
		return pv, pv != nil
	}
	v, ok := Parse(csssyntax.ParseComponentValues(s))
	if !ok {
		v = nil
	}
	parseCache.Store(s, v)
	return v, ok
}

// Parse parses a <color> from component values (whitespace around it is
// ignored).
func Parse(vs []csssyntax.ComponentValue) (*Value, bool) {
	vs = trimWS(vs)
	if len(vs) != 1 {
		return nil, false
	}
	return parseOne(&vs[0])
}

func parseOne(c *csssyntax.ComponentValue) (*Value, bool) {
	switch c.Type {
	case csssyntax.Hash:
		col, ok := parseHex(c.Value)
		return abs(col), ok
	case csssyntax.Ident:
		return parseKeyword(strings.ToLower(c.Value))
	case csssyntax.Function:
		name := strings.ToLower(c.Value)
		switch name {
		case "rgb", "rgba":
			return parseFunction(c, rgbSpec)
		case "hsl", "hsla":
			return parseFunction(c, hslSpec)
		case "hwb":
			return parseFunction(c, hwbSpec)
		case "lab":
			return parseFunction(c, labSpec)
		case "lch":
			return parseFunction(c, lchSpec)
		case "oklab":
			return parseFunction(c, oklabSpec)
		case "oklch":
			return parseFunction(c, oklchSpec)
		case "color":
			return parseColorFunction(c)
		case "color-mix":
			return parseColorMix(c)
		case "contrast-color":
			a, ok := Parse(c.Children)
			if !ok {
				return nil, false
			}
			if a.Kind == Absolute {
				return abs(contrastColor(a.Color)), true
			}
			return &Value{Kind: Contrast, A: a}, true
		case "light-dark":
			args := splitCommas(c.Children)
			if len(args) != 2 {
				return nil, false
			}
			a, ok1 := Parse(args[0])
			b, ok2 := Parse(args[1])
			if !ok1 || !ok2 {
				return nil, false
			}
			return &Value{Kind: LightDark, A: a, B: b}, true
		}
	}
	return nil, false
}

func abs(c Color) *Value { return &Value{Kind: Absolute, Color: c} }

func parseKeyword(k string) (*Value, bool) {
	switch k {
	case "currentcolor":
		return &Value{Kind: CurrentColor}, true
	case "transparent":
		return abs(Color{Space: SRGB}), true
	}
	if rgb, ok := namedColors[k]; ok {
		return abs(rgb8(rgb)), true
	}
	if rgb, ok := systemColors[k]; ok {
		return abs(rgb8(rgb)), true
	}
	return nil, false
}

func rgb8(v uint32) Color {
	return Color{Space: SRGB, C: [3]float64{float64(v>>16&255) / 255, float64(v>>8&255) / 255, float64(v&255) / 255}, Alpha: 1}
}

// parseHex parses <hex-color> digits (3, 4, 6 or 8).
func parseHex(h string) (Color, bool) {
	d := make([]float64, 0, 8)
	for i := 0; i < len(h); i++ {
		c := h[i]
		switch {
		case c >= '0' && c <= '9':
			d = append(d, float64(c-'0'))
		case c >= 'a' && c <= 'f':
			d = append(d, float64(c-'a'+10))
		case c >= 'A' && c <= 'F':
			d = append(d, float64(c-'A'+10))
		default:
			return Color{}, false
		}
	}
	col := Color{Space: SRGB, Alpha: 1}
	switch len(d) {
	case 3, 4:
		for i := 0; i < len(d); i++ {
			v := (d[i]*16 + d[i]) / 255
			if i < 3 {
				col.C[i] = v
			} else {
				col.Alpha = v
			}
		}
	case 6, 8:
		for i := 0; i < len(d); i += 2 {
			v := (d[i]*16 + d[i+1]) / 255
			if i < 6 {
				col.C[i/2] = v
			} else {
				col.Alpha = v
			}
		}
	default:
		return Color{}, false
	}
	return col, true
}

// --- the color functions ---

// channelSpec is one channel's grammar: what 100% is, whether it is a
// hue, and its clamp range.
type channelSpec struct {
	name     string
	pctRef   float64
	hue      bool
	min, max float64 // clamp (min > max: none)
	pctOnly  bool    // legacy syntax: a percentage is required
}

// funcSpec describes rgb(), hsl(), …: the space, its channels, and
// whether the legacy comma syntax exists.
type funcSpec struct {
	space    Space
	ch       [3]channelSpec
	legacy   bool
	scale    float64 // stored channel = parsed / scale (rgb: 255)
	numOrPct bool    // legacy rgb: all numbers or all percentages
}

var (
	noClamp   = [2]float64{1, -1}
	rgbSpec   = funcSpec{space: SRGB, legacy: true, scale: 255, numOrPct: true, ch: [3]channelSpec{{name: "r", pctRef: 255, min: 0, max: 255}, {name: "g", pctRef: 255, min: 0, max: 255}, {name: "b", pctRef: 255, min: 0, max: 255}}}
	hslSpec   = funcSpec{space: HSL, legacy: true, scale: 1, ch: [3]channelSpec{{name: "h", hue: true, min: 1, max: -1}, {name: "s", pctRef: 100, min: 0, max: 100, pctOnly: true}, {name: "l", pctRef: 100, min: 0, max: 100, pctOnly: true}}}
	hwbSpec   = funcSpec{space: HWB, scale: 1, ch: [3]channelSpec{{name: "h", hue: true, min: 1, max: -1}, {name: "w", pctRef: 100, min: 0, max: 100}, {name: "b", pctRef: 100, min: 0, max: 100}}}
	labSpec   = funcSpec{space: Lab, scale: 1, ch: [3]channelSpec{{name: "l", pctRef: 100, min: 0, max: 100}, {name: "a", pctRef: 125, min: 1, max: -1}, {name: "b", pctRef: 125, min: 1, max: -1}}}
	lchSpec   = funcSpec{space: LCH, scale: 1, ch: [3]channelSpec{{name: "l", pctRef: 100, min: 0, max: 100}, {name: "c", pctRef: 150, min: 0, max: math.Inf(1)}, {name: "h", hue: true, min: 1, max: -1}}}
	okSpec    = [3]channelSpec{{name: "l", pctRef: 1, min: 0, max: 1}, {name: "a", pctRef: 0.4, min: 1, max: -1}, {name: "b", pctRef: 0.4, min: 1, max: -1}}
	oklabSpec = funcSpec{space: OKLab, scale: 1, ch: okSpec}
	oklchSpec = funcSpec{space: OKLCH, scale: 1, ch: [3]channelSpec{{name: "l", pctRef: 1, min: 0, max: 1}, {name: "c", pctRef: 0.4, min: 0, max: math.Inf(1)}, {name: "h", hue: true, min: 1, max: -1}}}
)

var _ = noClamp

// parseFunction parses rgb() / hsl() / hwb() / lab() / lch() / oklab() /
// oklch(): the modern space-separated syntax (with `none`, mixed numbers
// and percentages, `/ alpha`, and `from <color>` relative colors) or, for
// rgb() and hsl(), the legacy comma syntax.
func parseFunction(c *csssyntax.ComponentValue, spec funcSpec) (*Value, bool) {
	args := trimWS(c.Children)
	if spec.legacy && hasComma(args) {
		col, ok := parseLegacy(args, spec)
		return abs(col), ok
	}
	if len(args) > 0 && args[0].Type == csssyntax.Ident && strings.EqualFold(args[0].Value, "from") {
		return parseRelative(args[1:], spec, spec.space)
	}
	chans, alpha, ok := splitModern(args, 3)
	if !ok {
		return nil, false
	}
	col := Color{Space: spec.space, Alpha: 1}
	for i, t := range chans {
		ch := spec.ch[i]
		ch.pctOnly = false // the modern syntax takes numbers too
		v, none, ok := channel(t, ch, nil)
		if !ok {
			return nil, false
		}
		if none {
			col.None[i] = true
			continue
		}
		col.C[i] = store(v, spec, i)
	}
	if alpha != nil {
		a, none, ok := channel(alpha, alphaSpec, nil)
		if !ok {
			return nil, false
		}
		col.Alpha, col.None[3] = a, none
	}
	return abs(col), true
}

var alphaSpec = channelSpec{name: "alpha", pctRef: 1, min: 0, max: 1}

// store converts a parsed channel value to the stored scale.
func store(v float64, spec funcSpec, i int) float64 {
	if spec.ch[i].hue {
		return v
	}
	return v / spec.scale
}

// channel parses one channel component: a number, a percentage, an angle
// (hues), `none`, a math function, or — in a relative color — a channel
// keyword. Values clamp to the channel's range.
func channel(t *csssyntax.ComponentValue, spec channelSpec, vars map[string]cssmath.Value) (float64, bool, bool) {
	var v float64
	switch t.Type {
	case csssyntax.Ident:
		id := strings.ToLower(t.Value)
		if id == "none" {
			return 0, true, true
		}
		x, ok := vars[id]
		if !ok {
			return 0, false, false
		}
		v = x.A
	case csssyntax.Number:
		if spec.pctOnly {
			return 0, false, false
		}
		v = t.Num
	case csssyntax.Percentage:
		if spec.hue {
			return 0, false, false
		}
		v = t.Num / 100 * spec.pctRef
	case csssyntax.Dimension:
		if !spec.hue {
			return 0, false, false
		}
		d, ok := angleDeg(t.Num, t.Unit())
		if !ok {
			return 0, false, false
		}
		v = d
	case csssyntax.Function:
		env := cssmath.Env{PctBase: spec.pctRef, PercentNumber: !spec.hue, Vars: vars}
		r, ok := cssmath.Eval(t, env)
		if !ok {
			return 0, false, false
		}
		switch {
		case r.IsNumber():
			v = r.A
		case spec.hue && r.T == cssmath.Angle:
			v = r.A
		default:
			return 0, false, false
		}
	default:
		return 0, false, false
	}
	if math.IsNaN(v) {
		v = 0
	}
	if spec.min <= spec.max {
		v = math.Max(spec.min, math.Min(spec.max, v))
	}
	return v, false, true
}

func angleDeg(n float64, unit string) (float64, bool) {
	switch strings.ToLower(unit) {
	case "deg":
		return n, true
	case "grad":
		return n * 0.9, true
	case "rad":
		return n * 180 / math.Pi, true
	case "turn":
		return n * 360, true
	}
	return 0, false
}

// parseLegacy parses rgb(r, g, b[, a]) / hsl(h, s, l[, a]): no `none`,
// and rgb channels all numbers or all percentages.
func parseLegacy(args []csssyntax.ComponentValue, spec funcSpec) (Color, bool) {
	parts := splitCommas(args)
	if len(parts) != 3 && len(parts) != 4 {
		return Color{}, false
	}
	col := Color{Space: spec.space, Alpha: 1}
	var kind csssyntax.TokenType = 255
	for i, p := range parts {
		p = trimWS(p)
		if len(p) != 1 {
			return Color{}, false
		}
		t := &p[0]
		if t.Type == csssyntax.Ident {
			return Color{}, false // `none` and channel keywords are modern-only
		}
		cs := alphaSpec
		if i < 3 {
			cs = spec.ch[i]
		}
		if spec.numOrPct && i < 3 && t.Type != csssyntax.Function {
			if kind == 255 {
				kind = t.Type
			} else if kind != t.Type {
				return Color{}, false
			}
		}
		v, _, ok := channel(t, cs, nil)
		if !ok {
			return Color{}, false
		}
		if i < 3 {
			col.C[i] = store(v, spec, i)
		} else {
			col.Alpha = v
		}
	}
	return col, true
}

// splitModern splits `c1 c2 c3 [ / alpha ]`.
func splitModern(args []csssyntax.ComponentValue, n int) ([]*csssyntax.ComponentValue, *csssyntax.ComponentValue, bool) {
	var chans []*csssyntax.ComponentValue
	var alpha *csssyntax.ComponentValue
	slash := false
	for i := range args {
		t := &args[i]
		switch {
		case t.Type == csssyntax.Whitespace:
		case t.Type == csssyntax.Delim && t.Delim == '/':
			if slash || len(chans) != n {
				return nil, nil, false
			}
			slash = true
		case slash:
			if alpha != nil {
				return nil, nil, false
			}
			alpha = t
		case t.Type == csssyntax.Comma:
			return nil, nil, false
		default:
			chans = append(chans, t)
		}
	}
	if len(chans) != n || slash && alpha == nil {
		return nil, nil, false
	}
	return chans, alpha, true
}

// --- color() ---

var rgbSpaceSpec = [3]channelSpec{{name: "r", pctRef: 1, min: 1, max: -1}, {name: "g", pctRef: 1, min: 1, max: -1}, {name: "b", pctRef: 1, min: 1, max: -1}}
var xyzSpaceSpec = [3]channelSpec{{name: "x", pctRef: 1, min: 1, max: -1}, {name: "y", pctRef: 1, min: 1, max: -1}, {name: "z", pctRef: 1, min: 1, max: -1}}

func colorSpaceSpec(name string) (funcSpec, bool) {
	s, ok := spaceNames[strings.ToLower(name)]
	if !ok {
		return funcSpec{}, false
	}
	switch s {
	case SRGB, SRGBLinear, DisplayP3, A98RGB, ProPhotoRGB, Rec2020:
		return funcSpec{space: s, scale: 1, ch: rgbSpaceSpec}, true
	case XYZD50, XYZD65:
		return funcSpec{space: s, scale: 1, ch: xyzSpaceSpec}, true
	}
	return funcSpec{}, false
}

// parseColorFunction parses color( [from <color>]? <space> c1 c2 c3 [/ a]? ).
func parseColorFunction(c *csssyntax.ComponentValue) (*Value, bool) {
	args := trimWS(c.Children)
	if len(args) > 0 && args[0].Type == csssyntax.Ident && strings.EqualFold(args[0].Value, "from") {
		rest := trimWS(args[1:])
		if len(rest) == 0 {
			return nil, false
		}
		// from <color> <space> …
		i := 1
		for i < len(rest) && rest[i].Type == csssyntax.Whitespace {
			i++
		}
		if i >= len(rest) || rest[i].Type != csssyntax.Ident {
			return nil, false
		}
		spec, ok := colorSpaceSpec(rest[i].Value)
		if !ok {
			return nil, false
		}
		withoutSpace := append(append([]csssyntax.ComponentValue{}, rest[:i]...), rest[i+1:]...)
		return parseRelative(withoutSpace, spec, spec.space)
	}
	if len(args) == 0 || args[0].Type != csssyntax.Ident {
		return nil, false
	}
	spec, ok := colorSpaceSpec(args[0].Value)
	if !ok {
		return nil, false
	}
	chans, alpha, ok := splitModern(args[1:], 3)
	if !ok {
		return nil, false
	}
	col := Color{Space: spec.space, Alpha: 1}
	for i, t := range chans {
		v, none, ok := channel(t, spec.ch[i], nil)
		if !ok {
			return nil, false
		}
		col.C[i], col.None[i] = v, none
	}
	if alpha != nil {
		a, none, ok := channel(alpha, alphaSpec, nil)
		if !ok {
			return nil, false
		}
		col.Alpha, col.None[3] = a, none
	}
	return abs(col), true
}

// --- relative colors (css-color-5 §4) ---

type relSpec struct {
	origin *Value
	spec   funcSpec
	chans  []*csssyntax.ComponentValue
	alpha  *csssyntax.ComponentValue
}

// parseRelative parses `<origin> c1 c2 c3 [/ alpha]` after `from`.
func parseRelative(args []csssyntax.ComponentValue, spec funcSpec, _ Space) (*Value, bool) {
	args = trimWS(args)
	if len(args) == 0 {
		return nil, false
	}
	origin, ok := parseOne(&args[0])
	if !ok {
		return nil, false
	}
	chans, alpha, ok := splitModern(args[1:], 3)
	if !ok {
		return nil, false
	}
	rs := &relSpec{origin: origin, spec: spec, chans: chans, alpha: alpha}
	if origin.Kind == Absolute {
		col, ok := rs.compute(origin.Color)
		if !ok {
			return nil, false
		}
		return abs(col), true
	}
	// Check the channel grammar against a placeholder origin now; the
	// value itself resolves where it is used.
	if _, ok := rs.compute(Color{Space: SRGB, Alpha: 1}); !ok {
		return nil, false
	}
	return &Value{Kind: Relative, rel: rs}, true
}

// compute computes a relative color from its resolved origin: the origin's
// channels in the function's space become the channel keywords.
func (rs *relSpec) compute(origin Color) (Color, bool) {
	o := origin.Convert(rs.spec.space)
	vars := map[string]cssmath.Value{}
	for i, ch := range rs.spec.ch {
		v := o.C[i]
		if o.None[i] {
			v = 0
		}
		if !ch.hue {
			v *= rs.spec.scale
		}
		vars[ch.name] = cssmath.Value{A: v}
	}
	alpha := o.Alpha
	if o.None[3] {
		alpha = 0
	}
	vars["alpha"] = cssmath.Value{A: alpha}
	col := Color{Space: rs.spec.space, Alpha: 1}
	for i, t := range rs.chans {
		ch := rs.spec.ch[i]
		ch.pctOnly = false
		v, none, ok := channel(t, ch, vars)
		if !ok {
			return Color{}, false
		}
		col.None[i] = none
		col.C[i] = store(v, rs.spec, i)
	}
	if rs.alpha != nil {
		a, none, ok := channel(rs.alpha, alphaSpec, vars)
		if !ok {
			return Color{}, false
		}
		col.Alpha, col.None[3] = a, none
	} else {
		col.Alpha = alpha
	}
	return col, true
}

// --- helpers ---

func trimWS(vs []csssyntax.ComponentValue) []csssyntax.ComponentValue {
	for len(vs) > 0 && vs[0].Type == csssyntax.Whitespace {
		vs = vs[1:]
	}
	for len(vs) > 0 && vs[len(vs)-1].Type == csssyntax.Whitespace {
		vs = vs[:len(vs)-1]
	}
	return vs
}

func hasComma(vs []csssyntax.ComponentValue) bool {
	for i := range vs {
		if vs[i].Type == csssyntax.Comma {
			return true
		}
	}
	return false
}

func splitCommas(vs []csssyntax.ComponentValue) [][]csssyntax.ComponentValue {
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

// contrastColor is contrast-color(): white or black, whichever contrasts
// more with c as a solid background (css-color-5 §contrast-color; ties go
// to white). Like Blink, the contrast is the WCAG 2 ratio of the 8-bit
// sRGB color.
func contrastColor(c Color) Color {
	r, g, b, _ := c.SRGBA()
	lum := func(v float64) float64 {
		v = math.Round(v*255) / 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	l := 0.2126*lum(r) + 0.7152*lum(g) + 0.0722*lum(b)
	white := 1.05 / (l + 0.05)
	black := (l + 0.05) / 0.05
	if black > white {
		return Color{Space: SRGB, Alpha: 1}
	}
	return Color{Space: SRGB, C: [3]float64{1, 1, 1}, Alpha: 1}
}
