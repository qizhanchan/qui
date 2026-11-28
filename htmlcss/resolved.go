package htmlcss

import (
	"math"
	"slices"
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
		if a, ok := cssprops.Alias(prop); ok {
			if _, aset := cs.raw[a]; aset || !cssprops.Supported(prop) {
				prop = a
			}
		}
	}
	if prop == "background-position" || prop == "mask-position" {
		// The computed axes, layer by layer.
		xs := splitTopLevel(e.ComputedValue(cs, prop+"-x"), ',')
		ys := splitTopLevel(e.ComputedValue(cs, prop+"-y"), ',')
		if len(xs) == len(ys) {
			out := make([]string, len(xs))
			for i := range xs {
				out[i] = strings.TrimSpace(xs[i]) + " " + strings.TrimSpace(ys[i])
			}
			return strings.Join(out, ", ")
		}
	}
	switch prop {
	case "visibility":
		// Inherited: the computed field carries the ancestor's value even
		// when no rule here names visibility (cs.raw holds only this
		// element's cascade).
		if cs.Visibility == "" {
			return "visible"
		}
		return cs.Visibility
	case "animation":
		if s, ok := e.computedAnimation(cs); ok {
			return s
		}
	case "transition":
		if s, ok := e.computedTransition(cs); ok {
			return s
		}
	case "white-space", "text-wrap":
		// From the computed longhands, in the shorthand's own form.
		vals := map[string]string{}
		for _, lh := range cssprops.Longhands(prop) {
			vals[lh] = e.ComputedValue(cs, lh)
		}
		if s, ok := SerializeShorthand(prop, vals); ok {
			return s
		}
	}
	if lhs := shorthandLonghands[prop]; len(lhs) > 0 {
		return e.computedShorthand(cs, prop, lhs)
	}
	switch prop {
	case "text-emphasis-style", "text-emphasis-color":
		return e.computedEmphasis(cs, prop)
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
	if strings.Contains(v, "sibling-") {
		v = e.substituteTreeCounting(v)
	}
	out := computeValue(prop, v, cs, parent)
	if prop == "animation-duration" && strings.Contains(out, "auto") && e.ComputedValue(cs, "animation-timeline") == "auto" {
		// With the document timeline an auto duration resolves to 0s
		// (css-animations-2 §animation-duration); a scroll or view
		// timeline keeps it.
		out = strings.ReplaceAll(out, "auto", "0s")
	}
	return out
}

// substituteTreeCounting replaces sibling-index() and sibling-count()
// (css-values-5 §tree counting) with e's 1-based index among its parent's
// element children and their number.
func (e *El) substituteTreeCounting(v string) string {
	idx, count := 1, 1
	if p := e.ParentEl(); p != nil {
		count = 0
		for _, w := range p.elementKids {
			if c, ok := w.(*El); ok && !c.isTextSeg() && !strings.HasPrefix(c.tag, "#") {
				count++
				if c == e {
					idx = count
				}
			}
		}
	}
	r := strings.NewReplacer("sibling-index()", strconv.Itoa(idx), "sibling-count()", strconv.Itoa(count))
	return r.Replace(v)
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
	// The shorthands the cascade keeps whole.
	for _, sh := range []string{"animation", "transition", "text-wrap", "white-space"} {
		if !slices.Contains(cssprops.Longhands(sh), prop) {
			continue
		}
		if pv, ok := cs.raw[sh]; ok && cssWideKeyword(pv) == "" {
			if _, vals, ok := ExpandShorthand(sh, pv); ok {
				if v, ok := vals[prop]; ok {
					return v, true
				}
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
		var out []string
		for _, layer := range splitTopLevel(v, ',') {
			out = append(out, computedPositionAxis(layer, strings.HasSuffix(prop, "-y")))
		}
		v, low = strings.Join(out, ", "), strings.ToLower(strings.Join(out, ", "))
	case "background-position", "mask-position":
		var out []string
		for _, layer := range splitTopLevel(v, ',') {
			if x, y, ok := splitPositionXY(fieldsTopLevel(strings.TrimSpace(layer))); ok {
				out = append(out, computedPositionAxis(x, false)+" "+computedPositionAxis(y, true))
			} else {
				out = append(out, strings.TrimSpace(layer))
			}
		}
		v, low = strings.Join(out, ", "), strings.ToLower(strings.Join(out, ", "))
	case "font-family":
		return normalizeList(v)
	case "font-size-adjust":
		// from-font computes to the used font's own ratio for the metric
		// (css-fonts-5 §3.1); ex-height is the default metric.
		if f := strings.Fields(low); len(f) > 0 && f[len(f)-1] == "from-font" {
			metric := "ex-height"
			if len(f) == 2 {
				metric = f[0]
			}
			font := fontFrom(cs)
			var m fontUnitMetrics
			mm := m.of(font)
			size := font.Size
			ratio := float32(0)
			switch metric {
			case "ex-height":
				ratio = mm.ex / size
			case "cap-height":
				ratio = mm.capHt / size
			case "ch-width":
				ratio = mm.ch / size
			case "ic-width", "ic-height":
				ratio = mm.ic / size
			}
			n := fmtNum(float64(ratio))
			if metric == "ex-height" {
				return n
			}
			return metric + " " + n
		}
	case "word-spacing":
		if low == "normal" {
			return "0px" // css-text-4: normal computes to zero
		}
		if low == "0" {
			return "0px"
		}
	case "letter-spacing":
		if low == "0" {
			return "0px"
		}
	}
	n := &valueNormalizer{em: em, rem: cs.RootFontSize, color: cs.Color, colorish: colorish(prop), nonNeg: nonNegativeProp(prop)}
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
	out = canonicalForProp(prop, out, false)
	if prop == "box-shadow" || prop == "text-shadow" {
		out = n.computedShadows(out, prop == "box-shadow")
	}
	return out
}

// computedShadows completes each shadow layer as a computed value: the
// color (currentcolor when omitted) first, then every length (blur and
// spread default to 0px).
func (n *valueNormalizer) computedShadows(v string, box bool) string {
	if strings.EqualFold(v, "none") {
		return v
	}
	want := 3
	if box {
		want = 4
	}
	cur, _ := n.normalize("currentcolor")
	var layers []string
	for _, layer := range splitTopLevel(v, ',') {
		f := fieldsTopLevel(strings.TrimSpace(layer))
		inset := len(f) > 0 && strings.EqualFold(f[len(f)-1], "inset")
		if inset {
			f = f[:len(f)-1]
		}
		if len(f) == 0 {
			return v
		}
		if !isColorToken(f[0]) {
			f = append([]string{cur}, f...)
		}
		for len(f)-1 < want {
			f = append(f, "0px")
		}
		if inset {
			f = append(f, "inset")
		}
		layers = append(layers, strings.Join(f, " "))
	}
	return strings.Join(layers, ", ")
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
		if f, ok := parseFloat(out); ok && (f < 1 || f > 1000) {
			return fmtNum(float64(max(1, min(1000, f)))) // css-fonts-4 §2.2 range
		}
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
	// nonNeg clamps a computed math result at zero (properties whose
	// range is [0,∞]; css-values-4 §10.12).
	nonNeg bool
	// angleDeg writes computed angles in degrees (inside gradients).
	angleDeg bool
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
	case csssyntax.URL:
		b.WriteString("url(" + string(csssyntax.AppendString(nil, c.Value)) + ")")
		return
	case csssyntax.Dimension:
		if n.specified {
			b.WriteString(fmtNum(c.Num) + strings.ToLower(c.Unit()))
			return
		}
		if f, ok := n.unitPx(c.Unit()); ok {
			b.WriteString(fmtNum(c.Num*f) + "px")
			return
		}
		if n.angleDeg {
			if f, ok := angleDegFactor[strings.ToLower(c.Unit())]; ok {
				b.WriteString(fmtNum(c.Num*f) + "deg")
				return
			}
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
		if name == "calc" && n.specified {
			if s, ok := canonicalSpecifiedCalc(c.Children); ok {
				b.WriteString(s)
				return
			}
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
	if n.nonNeg && !v.Pct && v.A < 0 {
		v.A = 0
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
	if c.Type == csssyntax.Function && strings.EqualFold(c.Value, "color") {
		// color() keeps its space as a computed value (css-color-4 §15):
		// only the legacy sRGB forms become rgb().
		return "", false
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
	switch prop {
	case "animation-range":
		if s, ok := serializeAnimationRange(e.ComputedValue(cs, "animation-range-start"), e.ComputedValue(cs, "animation-range-end")); ok {
			return s
		}
	case "text-decoration":
		// Chrome's computed form: line, thickness, style, color, each
		// left out at its initial value (a currentcolor color included).
		var parts []string
		get := func(lh string) string { return e.ComputedValue(cs, lh) }
		if l := get("text-decoration-line"); l != "none" {
			parts = append(parts, l)
		}
		if t := get("text-decoration-thickness"); t != "auto" {
			parts = append(parts, t)
		}
		if st := get("text-decoration-style"); st != "solid" {
			parts = append(parts, st)
		}
		// The cascade stores currentcolor already resolved, so a color
		// equal to the element's own stands for it.
		if dc := get("text-decoration-color"); dc != get("color") {
			parts = append(parts, dc)
		}
		if len(parts) == 0 {
			return "none"
		}
		return strings.Join(parts, " ")
	case "text-emphasis":
		return e.ComputedValue(cs, "text-emphasis-style") + " " + e.ComputedValue(cs, "text-emphasis-color")
	}
	if prop == "font" {
		all := map[string]string{}
		for _, lh := range cssprops.Longhands("font") {
			all[lh] = ""
		}
		px := func(v float32) string { return strconv.FormatFloat(float64(v), 'f', -1, 32) + "px" }
		get := func(lh string) string {
			switch lh {
			case "font-size":
				return px(cs.FontSize)
			case "line-height":
				// The resolved line height, as getComputedStyle reads it.
				switch {
				case cs.LineHeightPx > 0:
					return px(cs.LineHeightPx)
				case cs.LineHeight > 0:
					return px(cs.LineHeight * cs.FontSize)
				case cs.LineHeight < 0:
					return "0px"
				}
				return "normal"
			}
			v := e.ComputedValue(cs, lh)
			if lh == "font-weight" && v == "400" {
				return "normal"
			}
			return v
		}
		if _, sys := cs.raw["font"]; sys && fontSystemKeywords[strings.ToLower(strings.TrimSpace(cs.raw["font"]))] {
			// fall through to the cascaded keyword below
		} else if s, ok := serializeFontShorthand(all, get); ok {
			return s
		}
	}
	if prop == "border-radius" && len(vals) == 4 {
		m := map[string]string{}
		for i, lh := range lhs {
			m[lh] = vals[i]
		}
		if s, ok := serializeBorderRadius(m); ok {
			return s
		}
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
// sticky the viewport (its scrollport), for relative the parent's content
// box (css-position-3 §2.1, §3.4).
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
	case "sticky":
		// Percentages are of the sticky view rectangle: the scrollport,
		// the viewport for a page (css-position-3 §3.4).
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

var angleDegFactor = map[string]float64{"deg": 1, "turn": 360, "rad": 180 / math.Pi, "grad": 0.9}

// nonNegativeProp reports a property whose lengths and numbers may not
// be negative, so a computed calc() clamps at zero.
func nonNegativeProp(prop string) bool {
	switch prop {
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
		"outline-width", "column-rule-width", "border-image-width", "border-image-outset",
		"background-size", "mask-size", "border-top-left-radius", "border-top-right-radius",
		"border-bottom-left-radius", "border-bottom-right-radius", "border-radius",
		"padding-top", "padding-right", "padding-bottom", "padding-left",
		"min-width", "min-height", "max-width", "max-height", "width", "height",
		"font-size", "line-height", "flex-grow", "flex-shrink", "column-gap", "row-gap",
		"column-width", "column-count", "tab-size", "shape-margin", "border-spacing",
		"perspective", "stroke-width", "r", "rx", "ry":
		return true
	}
	return false
}

// computedEmphasis is text-emphasis-style or -color, read from the
// longhand or the text-emphasis shorthand (both inherit): the style with
// its shape completed (filled circle → circle; a lone fill takes dot as
// Chrome does, or sesame in vertical writing), the color resolved (currentcolor is
// the element's color).
func (e *El) computedEmphasis(cs *ComputedStyle, prop string) string {
	var style, color string
	haveStyle, haveColor := false, false
	for c, ce := cs, e; c != nil && ce != nil; {
		if !haveStyle {
			if v, ok := c.raw["text-emphasis-style"]; ok && cssWideKeyword(v) == "" {
				style, haveStyle = v, true
			}
		}
		if !haveColor {
			if v, ok := c.raw["text-emphasis-color"]; ok && cssWideKeyword(v) == "" {
				color, haveColor = v, true
			}
		}
		if v, ok := c.raw["text-emphasis"]; ok && cssWideKeyword(v) == "" && (!haveStyle || !haveColor) {
			var st []string
			col := ""
			for _, t := range topLevelFields(v) {
				if emphasisStyleWord(t) {
					st = append(st, t)
				} else {
					col = t
				}
			}
			if !haveStyle {
				style, haveStyle = strings.Join(st, " "), true
				if style == "" {
					style = "none"
				}
			}
			if !haveColor && col != "" {
				color, haveColor = col, true
			}
		}
		if haveStyle && haveColor {
			break
		}
		pe := ce.inheritParent()
		if pe == nil {
			break
		}
		ce, c = pe, pe.lastCS
	}
	if prop == "text-emphasis-color" {
		if !haveColor || strings.EqualFold(strings.TrimSpace(color), "currentcolor") {
			return e.ComputedValue(cs, "color")
		}
		var parent *ComputedStyle
		if pe := e.inheritParent(); pe != nil {
			parent = pe.lastCS
		}
		return computeValue("color", color, cs, parent)
	}
	if !haveStyle {
		return "none"
	}
	f := strings.Fields(strings.ToLower(style))
	if len(f) == 0 || f[0] == "none" || strings.HasPrefix(strings.TrimSpace(style), "\"") || strings.HasPrefix(strings.TrimSpace(style), "'") {
		return SerializeSpecified("text-emphasis-style", style)
	}
	fill, shape := "filled", ""
	for _, t := range f {
		switch t {
		case "filled", "open":
			fill = t
		default:
			shape = t
		}
	}
	if shape == "" {
		shape = "dot"
		if wm := e.ComputedValue(cs, "writing-mode"); strings.HasPrefix(wm, "vertical") || strings.HasPrefix(wm, "sideways") {
			shape = "sesame"
		}
	}
	if fill == "filled" {
		return shape
	}
	return fill + " " + shape
}

func emphasisStyleWord(t string) bool {
	switch strings.ToLower(t) {
	case "none", "filled", "open", "dot", "circle", "double-circle", "triangle", "sesame":
		return true
	}
	return strings.HasPrefix(t, "\"") || strings.HasPrefix(t, "'")
}

// computedAnimation is the computed animation shorthand as Chrome writes
// it: per layer duration, timing function, delay, iteration count,
// direction, fill mode, play state and name, each left out at its
// initial value (the duration kept when a delay follows), a layer with
// nothing left written as none.
func (e *El) computedAnimation(cs *ComputedStyle) (string, bool) {
	order := []string{"animation-duration", "animation-timing-function", "animation-delay",
		"animation-iteration-count", "animation-direction", "animation-fill-mode",
		"animation-play-state", "animation-name"}
	initial := []string{"0s", "ease", "0s", "1", "normal", "none", "running", "none"}
	lists := make([][]string, len(order))
	n := 0
	for i, lh := range order {
		lists[i] = splitTopLevel(e.ComputedValue(cs, lh), ',')
		if lh == "animation-name" {
			n = len(lists[i])
		}
	}
	for _, lh := range []string{"animation-timeline", "animation-range-start", "animation-range-end"} {
		v := e.ComputedValue(cs, lh)
		if v != "" && v != "auto" && v != "normal" {
			return "", false // not expressible by the shorthand's reset
		}
	}
	layers := make([]string, n)
	for l := 0; l < n; l++ {
		var parts []string
		for i := range order {
			v := strings.TrimSpace(lists[i][l%len(lists[i])])
			keep := v != initial[i]
			if i == 0 {
				delay := strings.TrimSpace(lists[2][l%len(lists[2])])
				keep = keep || delay != "0s"
			}
			if keep {
				parts = append(parts, v)
			}
		}
		if len(parts) == 0 {
			parts = []string{"none"}
		}
		layers[l] = strings.Join(parts, " ")
	}
	return strings.Join(layers, ", "), true
}

// computedTransition is the computed transition shorthand as Chrome
// writes it: per layer property, duration, timing function, delay and
// behavior, each left out at its initial value (the duration kept when a
// delay follows), a layer with nothing left written as all.
func (e *El) computedTransition(cs *ComputedStyle) (string, bool) {
	order := []string{"transition-property", "transition-duration", "transition-timing-function",
		"transition-delay", "transition-behavior"}
	initial := []string{"all", "0s", "ease", "0s", "normal"}
	lists := make([][]string, len(order))
	n := 0
	for i, lh := range order {
		lists[i] = splitTopLevel(e.ComputedValue(cs, lh), ',')
		if len(lists[i]) == 0 {
			return "", false
		}
		if lh == "transition-property" {
			n = len(lists[i])
		}
	}
	layers := make([]string, n)
	for l := 0; l < n; l++ {
		var parts []string
		for i := range order {
			v := strings.TrimSpace(lists[i][l%len(lists[i])])
			keep := v != initial[i]
			if i == 1 {
				keep = keep || strings.TrimSpace(lists[3][l%len(lists[3])]) != "0s"
			}
			if keep {
				parts = append(parts, v)
			}
		}
		if len(parts) == 0 {
			parts = []string{"all"}
		}
		layers[l] = strings.Join(parts, " ")
	}
	return strings.Join(layers, ", "), true
}
