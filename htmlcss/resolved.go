package htmlcss

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/htmlcss/internal/csscolor"
	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// The resolved-value layer (RFC 0006 P6 item 3, gap 06-4): the value
// getComputedStyle reports for a longhand — its computed value (css-cascade
// §4.4) in Chrome's serialization: absolute lengths in px, math functions
// evaluated, colors as rgb()/rgba(), keywords that compute to something
// else replaced, whitespace normalized. Layout-dependent resolved values
// (width, height, insets, margins of a box) are the host's: it reads the
// box geometry.

// ComputedValue returns the computed value of property prop for e styled
// as cs (e's current style when nil): the cascaded value, else the
// inherited one for an inherited property, else the initial value.
func (e *El) ComputedValue(cs *ComputedStyle, prop string) string {
	if cs == nil {
		cs = e.lastCS
	}
	if cs == nil {
		return ""
	}
	prop = strings.ToLower(strings.TrimSpace(prop))
	if _, set := cs.raw[prop]; !set {
		if a, ok := cssprops.Aliases()[prop]; ok {
			if _, aset := cs.raw[a]; aset || !cssprops.Supported(prop) {
				prop = a
			}
		}
	}
	if lhs := shorthandLonghands[prop]; len(lhs) > 0 {
		return e.computedShorthand(cs, prop, lhs)
	}
	var parent *ComputedStyle
	var pe *El
	if pe = e.inheritParent(); pe != nil {
		parent = pe.lastCS
	}
	v, own := specifiedValue(cs, prop)
	if !own {
		if cssprops.Inherited(prop) && pe != nil && parent != nil {
			return pe.ComputedValue(parent, prop)
		}
		iv, ok := cssprops.InitialValue(prop)
		if !ok {
			if d := propertyDefaultFor(prop); d != "" {
				iv = d
			} else {
				return ""
			}
		}
		v = iv
	}
	return computeValue(prop, v, cs, parent)
}

// specifiedValue is the cascaded value of a longhand, read from the
// element's merged declarations directly or through a shorthand.
func specifiedValue(cs *ComputedStyle, prop string) (string, bool) {
	if v, ok := cs.raw[prop]; ok && cssWideKeyword(v) == "" {
		return v, true
	}
	for _, sh := range shorthandsOf[prop] {
		if pv, ok := cs.raw[sh]; ok && cssWideKeyword(pv) == "" {
			if v, ok := longhandFromShorthand(sh, pv, prop); ok {
				return v, true
			}
		}
	}
	return "", false
}

func propertyDefaultFor(prop string) string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return propertyDefs[prop].Initial
}

// computeValue turns a specified value into its computed form.
func computeValue(prop, v string, cs, parent *ComputedStyle) string {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	em := cs.FontSize
	if prop == "font-size" && parent != nil {
		em = parent.FontSize
	}
	switch prop {
	case "font-weight":
		return computeFontWeight(low, parent)
	case "font-size":
		if cs.FontSize > 0 {
			return fmtNum(float64(cs.FontSize)) + "px"
		}
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width", "outline-width", "column-rule-width":
		style := strings.TrimSuffix(prop, "width") + "style"
		if s, _ := specifiedValue(cs, style); s == "" || strings.EqualFold(s, "none") || strings.EqualFold(s, "hidden") {
			if prop != "outline-width" || !strings.EqualFold(s, "auto") {
				return "0px"
			}
		}
		switch low {
		case "thin":
			return "1px"
		case "medium":
			return "3px"
		case "thick":
			return "5px"
		}
	case "background-position-x", "background-position-y", "mask-position-x", "mask-position-y":
		return positionKeywords(v)
	case "font-family":
		return normalizeList(v)
	case "word-spacing":
		if low == "normal" {
			return "0px" // css-text-4: normal computes to zero
		}
	}
	n := &valueNormalizer{em: em, rem: cs.RootFontSize, color: cs.Color, colorish: colorish(prop)}
	if prop == "color" && parent != nil {
		n.color = parent.Color // currentcolor in color is the inherited color
	}
	if n.rem <= 0 {
		n.rem = 16
	}
	out, ok := n.normalize(v)
	if !ok {
		return v
	}
	return canonicalForProp(prop, out, false)
}

// colorish reports a property whose value can hold colors.
func colorish(prop string) bool {
	if strings.Contains(prop, "color") || strings.Contains(prop, "shadow") || strings.Contains(prop, "image") ||
		prop == "fill" || prop == "stroke" || prop == "filter" || prop == "backdrop-filter" || prop == "background" {
		return true
	}
	if p, ok := cssprops.Lookup(prop); ok {
		g := p.Value
		return strings.Contains(g, "<color>") || strings.Contains(g, "<paint>") || strings.Contains(g, "<image>")
	}
	return false
}

// computeFontWeight resolves keywords and the relative weights against
// the parent's weight (css-fonts-4 §2.2 table).
func computeFontWeight(v string, parent *ComputedStyle) string {
	pw := 400.0
	if parent != nil && parent.FontWeight > 0 {
		pw = float64(parent.FontWeight)
	}
	switch v {
	case "normal":
		return "400"
	case "bold":
		return "700"
	case "bolder":
		switch {
		case pw < 350:
			return "400"
		case pw < 550:
			return "700"
		case pw < 900:
			return "900"
		}
		return fmtNum(pw)
	case "lighter":
		switch {
		case pw < 100:
			return fmtNum(pw)
		case pw < 550:
			return "100"
		case pw < 750:
			return "400"
		}
		return "700"
	}
	n := &valueNormalizer{}
	if out, ok := n.normalize(v); ok {
		return out
	}
	return v
}

// positionKeywords computes a background-position-x/y list: keywords
// become percentages, lengths absolute.
func positionKeywords(v string) string {
	parts := strings.Split(v, ",")
	for i, p := range parts {
		f := strings.Fields(strings.ToLower(p))
		for j, t := range f {
			switch t {
			case "left", "top":
				f[j] = "0%"
			case "center":
				f[j] = "50%"
			case "right", "bottom":
				f[j] = "100%"
			}
		}
		// `right 10px` is calc(100% - 10px); a lone edge keyword is its
		// percentage.
		if len(f) == 2 && (f[0] == "0%" || f[0] == "100%") && !strings.HasSuffix(f[1], "%") {
			if f[0] == "0%" {
				f = f[1:]
			} else {
				f = []string{"calc(100% - " + f[1] + ")"}
			}
		}
		parts[i] = strings.Join(f, " ")
	}
	return strings.Join(parts, ", ")
}

// normalizeList collapses the whitespace of a comma-separated list.
func normalizeList(v string) string {
	parts := strings.Split(v, ",")
	for i, p := range parts {
		parts[i] = strings.Join(strings.Fields(p), " ")
	}
	return strings.Join(parts, ", ")
}

// valueNormalizer rewrites a value's component values into computed form.
type valueNormalizer struct {
	em, rem  float32
	color    qui.Color
	colorish bool
	// specified serializes a specified value: units, named colors and
	// math functions stay as written (normalized), legacy rgb()/hsl()/hex
	// colors become rgb().
	specified bool
}

// csscolorOf is a qui color as a css-color sRGB value.
func csscolorOf(c qui.Color) csscolor.Color {
	return csscolor.Color{Space: csscolor.SRGB, C: [3]float64{float64(c.R), float64(c.G), float64(c.B)}, Alpha: float64(c.A)}
}

// absoluteLengthPx is the px size of each absolute or font-relative unit
// computed values resolve.
func (n *valueNormalizer) unitPx(unit string) (float64, bool) {
	switch strings.ToLower(unit) {
	case "px":
		return 1, true
	case "in":
		return 96, true
	case "cm":
		return 96 / 2.54, true
	case "mm":
		return 96 / 25.4, true
	case "q":
		return 96 / 101.6, true
	case "pt":
		return 96.0 / 72, true
	case "pc":
		return 16, true
	case "em":
		if n.em > 0 {
			return float64(n.em), true
		}
	case "rem":
		return float64(n.rem), true
	}
	return 0, false
}

func (n *valueNormalizer) normalize(v string) (string, bool) {
	p := csssyntax.NewParser(v, nil)
	vs := p.ParseComponentValues()
	var b strings.Builder
	n.list(vs, &b)
	return b.String(), true
}

// list writes component values with Chrome's spacing: one space between
// tokens, ", " after commas, none inside parentheses.
func (n *valueNormalizer) list(vs []csssyntax.ComponentValue, b *strings.Builder) {
	pendingSpace := false
	first := true
	for i := range vs {
		c := &vs[i]
		if c.Type == csssyntax.Whitespace {
			pendingSpace = true
			continue
		}
		if c.IsDelim(',') || c.Type == csssyntax.Comma {
			b.WriteString(", ")
			pendingSpace, first = false, true
			continue
		}
		if c.IsDelim('/') {
			b.WriteString(" / ")
			pendingSpace, first = false, true
			continue
		}
		if !first && pendingSpace {
			b.WriteByte(' ')
		}
		n.item(c, b)
		pendingSpace, first = false, false
	}
}

func (n *valueNormalizer) item(c *csssyntax.ComponentValue, b *strings.Builder) {
	switch c.Type {
	case csssyntax.Dimension:
		if n.specified {
			b.WriteString(fmtNum(c.Num) + strings.ToLower(c.Unit()))
			return
		}
		if f, ok := n.unitPx(c.Unit()); ok {
			b.WriteString(fmtNum(c.Num*f) + "px")
			return
		}
		b.WriteString(fmtNum(c.Num) + strings.ToLower(c.Unit()))
		return
	case csssyntax.Number:
		b.WriteString(fmtNum(c.Num))
		return
	case csssyntax.Percentage:
		b.WriteString(fmtNum(c.Num) + "%")
		return
	case csssyntax.Ident, csssyntax.Hash:
		if n.colorish && !(n.specified && c.Type == csssyntax.Ident) {
			if s, ok := n.colorText(c); ok {
				b.WriteString(s)
				return
			}
		}
	case csssyntax.Function:
		name := strings.ToLower(c.Value)
		if n.gradient(c, b) {
			return
		}
		if name == "attr" {
			// attr() serializes as written (Chrome keeps it unparsed).
			b.WriteString(csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{*c}))
			return
		}
		if cssmath.IsMathFunction(name) && !n.specified {
			if s, ok := n.math(c); ok {
				b.WriteString(s)
				return
			}
		}
		if n.colorish && (!n.specified || legacyColor(c)) {
			if s, ok := n.colorText(c); ok {
				b.WriteString(s)
				return
			}
		}
		b.WriteString(name)
		b.WriteByte('(')
		n.list(c.Children, b)
		b.WriteByte(')')
		return
	case csssyntax.LeftParen, csssyntax.LeftBracket:
		open, close := byte('('), byte(')')
		if c.Type == csssyntax.LeftBracket {
			open, close = '[', ']'
		}
		b.WriteByte(open)
		n.list(c.Children, b)
		b.WriteByte(close)
		return
	}
	b.WriteString(csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{*c}))
}

// math evaluates a math function to a single computed value.
func (n *valueNormalizer) math(c *csssyntax.ComponentValue) (string, bool) {
	v, ok := cssmath.Eval(c, cssmath.Env{Em: float64(n.em), PctBase: -1})
	if !ok || math.IsNaN(v.A) || math.IsInf(v.A, 0) {
		return "", false
	}
	switch v.T {
	case cssmath.Number:
		if v.Pct {
			return fmtNum(v.B) + "%", true
		}
		return fmtNum(v.A), true
	case cssmath.Length:
		switch {
		case !v.Pct:
			return fmtNum(v.A) + "px", true
		case v.A == 0:
			return fmtNum(v.B) + "%", true
		}
		sign, a := " + ", v.A
		if a < 0 {
			sign, a = " - ", -a
		}
		return "calc(" + fmtNum(v.B) + "%" + sign + fmtNum(a) + "px)", true
	case cssmath.Angle:
		if !v.Pct {
			return fmtNum(v.A) + "deg", true
		}
	case cssmath.Time:
		if !v.Pct {
			return fmtNum(v.A) + "s", true
		}
	}
	return "", false
}

// colorText serializes a legacy sRGB color (named, hex, rgb(), hsl(),
// hwb(), currentcolor) the way Chrome does: rgb(r, g, b) or rgba(r, g, b,
// a). Colors in other spaces keep their own syntax.
func (n *valueNormalizer) colorText(c *csssyntax.ComponentValue) (string, bool) {
	if c.Type == csssyntax.Ident {
		if _, ok := csscolor.ParseString(c.Value); !ok {
			return "", false
		}
	}
	cv, ok := csscolor.Parse([]csssyntax.ComponentValue{*c})
	if !ok {
		return "", false
	}
	col := cv.Resolve(csscolor.Context{CurrentColor: csscolorOf(n.color)})
	switch col.Space {
	case csscolor.SRGB, csscolor.HSL, csscolor.HWB:
	default:
		return "", false
	}
	r, g, bl, a := col.SRGBA()
	ch := func(f float64) string {
		return strconv.Itoa(int(math.Round(math.Max(0, math.Min(1, f)) * 255)))
	}
	if a >= 1 {
		return "rgb(" + ch(r) + ", " + ch(g) + ", " + ch(bl) + ")", true
	}
	return "rgba(" + ch(r) + ", " + ch(g) + ", " + ch(bl) + ", " + fmtAlpha(a) + ")", true
}

// fmtAlpha is Chrome's alpha serialization: the fewest decimals (up to 3)
// that round-trip through an 8-bit alpha.
func fmtAlpha(a float64) string {
	a = math.Max(0, math.Min(1, a))
	q := math.Round(a * 255)
	for d := 2; d <= 3; d++ {
		p := math.Pow(10, float64(d))
		r := math.Round(a*p) / p
		if math.Round(r*255) == q {
			return fmtNum(r)
		}
	}
	return fmtNum(math.Round(a*1000) / 1000)
}

// fmtNum is Chrome's number serialization: up to six significant digits,
// no exponent, no trailing zeros.
func fmtNum(f float64) string {
	if f == 0 || math.Abs(f) < 1e-12 {
		return "0"
	}
	s := strconv.FormatFloat(f, 'g', 6, 64)
	if strings.ContainsAny(s, "eE") {
		s = strconv.FormatFloat(f, 'f', -1, 64)
		if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i > 7 {
			s = strconv.FormatFloat(f, 'f', 6, 64)
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
	}
	return s
}

// boxShorthands are the shorthands over four sides, serialized as the
// shortest 1–4 value form.
var boxShorthands = map[string]bool{
	"margin": true, "padding": true, "inset": true, "border-width": true,
	"border-style": true, "border-color": true, "scroll-margin": true, "scroll-padding": true,
}

// computedShorthand serializes a shorthand from its longhands' computed
// values: a four-side shorthand in its shortest form, any other when all
// longhands agree; otherwise the cascaded shorthand, normalized.
func (e *El) computedShorthand(cs *ComputedStyle, prop string, lhs []string) string {
	vals := make([]string, len(lhs))
	for i, lh := range lhs {
		vals[i] = e.ComputedValue(cs, lh)
	}
	if boxShorthands[prop] && len(vals) == 4 {
		t, r, b, l := vals[0], vals[1], vals[2], vals[3]
		switch {
		case t == r && t == b && t == l:
			return t
		case t == b && r == l:
			return t + " " + r
		case r == l:
			return t + " " + r + " " + b
		}
		return t + " " + r + " " + b + " " + l
	}
	if prop == "font-variant" {
		return fontVariantFromLonghands(vals)
	}
	same := true
	for _, v := range vals[1:] {
		if v != vals[0] {
			same = false
			break
		}
	}
	if same && len(vals) > 0 && vals[0] != "" && !boxShorthands[prop] && len(lhs) <= 2 {
		return vals[0]
	}
	if v, ok := cs.raw[prop]; ok && cssWideKeyword(v) == "" {
		var parent *ComputedStyle
		if pe := e.inheritParent(); pe != nil {
			parent = pe.lastCS
		}
		return computeValue(prop, v, cs, parent)
	}
	return ""
}

// InsetContainingBlock returns the element whose box an inset property of
// e (styled cs) resolves against, and which area of it: for absolute
// positioning the nearest positioned or transformed ancestor's padding box,
// for fixed the nearest transformed ancestor's (nil: the viewport), for
// relative and sticky the parent's content box (css-position-3 §2.1).
func (e *El) InsetContainingBlock(cs *ComputedStyle) (cb *El, padding bool) {
	if cs == nil {
		cs = e.lastCS
	}
	if cs == nil {
		return nil, false
	}
	switch cs.Position {
	case "absolute", "fixed":
		for p := e.inheritParent(); p != nil; p = p.inheritParent() {
			pcs := p.lastCS
			if pcs == nil {
				continue
			}
			if pcs.Transform != nil || pcs.Filter != nil {
				return p, true
			}
			if cs.Position == "absolute" && pcs.Position != "" && pcs.Position != "static" {
				return p, true
			}
		}
		return nil, true
	}
	return e.inheritParent(), false
}

// DisplayNone reports whether the element generates no box (display:
// none, its own or an ancestor's).
func (e *El) DisplayNone() bool {
	for p := e; p != nil; p = p.inheritParent() {
		if p.displayNone {
			return true
		}
	}
	return false
}

// ComputedPropertyNames lists the longhands a computed declaration block
// enumerates (cssom-1: every longhand the UA supports): the Chrome-supported
// longhands, standard names alphabetically, then the vendor-prefixed ones.
func ComputedPropertyNames() []string {
	computedNamesOnce.Do(func() {
		for _, n := range cssprops.AllLonghands() {
			if cssprops.Supported(n) && !strings.HasPrefix(n, "--") {
				computedNames = append(computedNames, n)
			}
		}
		sort.Slice(computedNames, func(i, j int) bool {
			a, b := computedNames[i], computedNames[j]
			if pa, pb := strings.HasPrefix(a, "-"), strings.HasPrefix(b, "-"); pa != pb {
				return !pa
			}
			return a < b
		})
	})
	return computedNames
}

var (
	computedNamesOnce sync.Once
	computedNames     []string
)

// fontVariantFromLonghands serializes font-variant from its longhands'
// values (in fontVariantLonghands order): normal when all are, none when
// only ligatures are off, else the non-normal values; "" when
// font-variant-ligatures: none combines with another value, which the
// shorthand cannot express (cssom-1 §serialize-a-css-value).
func fontVariantFromLonghands(vals []string) string {
	var parts []string
	none := false
	for i, v := range vals {
		switch v {
		case "normal", "":
			continue
		case "none":
			if i == 0 {
				none = true
				continue
			}
		}
		parts = append(parts, v)
	}
	switch {
	case none && len(parts) == 0:
		return "none"
	case none:
		return ""
	case len(parts) == 0:
		return "normal"
	}
	return strings.Join(parts, " ")
}
