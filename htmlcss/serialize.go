package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csscolor"
	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Value serialization (cssom-1 §serializing-css-values, RFC 0006 P6.4):
// the canonical text a declaration block reports for a specified value,
// as Chrome writes it — whitespace and numbers normalized, legacy
// rgb()/hsl()/hex colors as rgb(), gradients in their canonical form.

// SerializeSpecified returns the specified-value serialization of value
// for property prop.
func SerializeSpecified(prop, value string) string {
	prop = strings.ToLower(strings.TrimSpace(prop))
	v := strings.TrimSpace(value)
	if strings.HasPrefix(prop, "--") || v == "" || cssWideKeyword(v) != "" {
		return v
	}
	if strings.Contains(strings.ToLower(v), "var(") {
		return v // a value with var() serializes as written
	}
	n := &valueNormalizer{specified: true, colorish: colorish(prop)}
	out, ok := n.normalize(v)
	if !ok {
		return v
	}
	return canonicalForProp(prop, out, true)
}

// legacyColor reports a color written in a legacy sRGB syntax (named, hex,
// rgb[a](), hsl[a](), currentcolor, transparent): a gradient whose stops
// are all legacy interpolates in sRGB by default, otherwise in Oklab.
func legacyColor(c *csssyntax.ComponentValue) bool {
	switch c.Type {
	case csssyntax.Hash:
		return true
	case csssyntax.Ident:
		_, ok := csscolor.ParseString(c.Value)
		return ok
	case csssyntax.Function:
		switch strings.ToLower(c.Value) {
		case "rgb", "rgba", "hsl", "hsla":
			// A relative color or a `none` component keeps its own
			// syntax (it is not a legacy color).
			for i := range c.Children {
				if c.Children[i].IsIdent("from") || c.Children[i].IsIdent("none") {
					return false
				}
			}
			return true
		}
	}
	return false
}

func isColorValue(c *csssyntax.ComponentValue) bool {
	if c.Type == csssyntax.Ident {
		_, ok := csscolor.ParseString(c.Value)
		return ok
	}
	if c.Type == csssyntax.Hash || c.Type == csssyntax.Function {
		_, ok := csscolor.Parse([]csssyntax.ComponentValue{*c})
		return ok
	}
	return false
}

// splitCommas splits component values at top-level commas, dropping
// surrounding whitespace.
func splitCommas(vs []csssyntax.ComponentValue) [][]csssyntax.ComponentValue {
	var out [][]csssyntax.ComponentValue
	var cur []csssyntax.ComponentValue
	for _, c := range vs {
		if c.Type == csssyntax.Comma {
			out = append(out, trimCalcTokens(cur))
			cur = nil
			continue
		}
		cur = append(cur, c)
	}
	return append(out, trimCalcTokens(cur))
}

// nonWS returns the non-whitespace component values.
func nonWS(vs []csssyntax.ComponentValue) []csssyntax.ComponentValue {
	var out []csssyntax.ComponentValue
	for _, c := range vs {
		if c.Type != csssyntax.Whitespace {
			out = append(out, c)
		}
	}
	return out
}

// gradient writes a gradient function in canonical form (css-images-4
// serialization as Chrome implements it): the shape / direction /
// position specifier first, then a non-default `in <color-space>`, then
// the stops; defaults (to bottom, 180deg, from 0deg, at center, ellipse
// with an explicit size, farthest-corner, shorter hue) omitted.
func (n *valueNormalizer) gradient(c *csssyntax.ComponentValue, b *strings.Builder) bool {
	name := strings.ToLower(c.Value)
	kind := strings.TrimPrefix(name, "repeating-")
	switch kind {
	case "linear-gradient", "radial-gradient", "conic-gradient":
	default:
		return false
	}
	groups := splitCommas(c.Children)
	if len(groups) < 2 {
		return false
	}
	pre := nonWS(groups[0])
	stops := groups
	var spec, interp []csssyntax.ComponentValue
	if len(pre) > 0 && !isColorValue(&pre[0]) {
		stops = groups[1:]
		for i := 0; i < len(pre); i++ {
			if pre[i].IsIdent("in") {
				j := i + 1
				for j < len(pre) && pre[j].Type == csssyntax.Ident && !pre[j].IsIdent("at") &&
					!pre[j].IsIdent("to") && !pre[j].IsIdent("from") && !isGradientShapeWord(pre[j].Value) {
					j++
				}
				interp = append(interp, pre[i+1:j]...)
				i = j - 1
				continue
			}
			spec = append(spec, pre[i])
		}
	}
	// The interpolation method, with its defaults dropped.
	legacy := true
	for _, g := range stops {
		for k := range g {
			if g[k].Type != csssyntax.Whitespace && isColorValue(&g[k]) && !legacyColor(&g[k]) {
				legacy = false
			}
		}
	}
	method := ""
	if len(interp) > 0 {
		space := strings.ToLower(interp[0].Value)
		if space == "xyz" {
			space = "xyz-d65"
		}
		hue := ""
		if len(interp) >= 3 && interp[len(interp)-1].IsIdent("hue") {
			hue = strings.ToLower(interp[1].Value)
		}
		def := "oklab"
		if legacy {
			def = "srgb"
		}
		if !(space == def && hue == "") {
			method = "in " + space
			if hue != "" && hue != "shorter" {
				method += " " + hue + " hue"
			}
		}
	}
	if !n.specified {
		saved := n.angleDeg
		n.angleDeg = true
		defer func() { n.angleDeg = saved }()
	}
	specText := n.gradientSpec(kind, spec)
	b.WriteString(name)
	b.WriteByte('(')
	head := strings.TrimSpace(specText + " " + method)
	if head != "" {
		b.WriteString(head)
		b.WriteString(", ")
	}
	for i, g := range stops {
		if i > 0 {
			b.WriteString(", ")
		}
		n.list(g, b)
	}
	b.WriteByte(')')
	return true
}

func isGradientShapeWord(s string) bool {
	switch strings.ToLower(s) {
	case "circle", "ellipse", "closest-side", "closest-corner", "farthest-side", "farthest-corner":
		return true
	}
	return false
}

// gradientSpec serializes a gradient's specifier without its defaults.
func (n *valueNormalizer) gradientSpec(kind string, spec []csssyntax.ComponentValue) string {
	if len(spec) == 0 {
		return ""
	}
	// Split off the position (`at …`).
	var shape, pos []csssyntax.ComponentValue
	for i := range spec {
		if spec[i].IsIdent("at") {
			shape, pos = spec[:i], spec[i+1:]
			break
		}
	}
	if pos == nil {
		shape = spec
	}
	var parts []string
	text := func(vs []csssyntax.ComponentValue) string {
		var b strings.Builder
		for i := range vs {
			if i > 0 {
				b.WriteByte(' ')
			}
			n.item(&vs[i], &b)
		}
		return b.String()
	}
	switch kind {
	case "linear-gradient":
		t := strings.ToLower(text(shape))
		if t != "to bottom" && t != "180deg" {
			parts = append(parts, text(shape))
		}
	case "radial-gradient":
		var kept []csssyntax.ComponentValue
		sizes := 0
		for i := range shape {
			if shape[i].Type == csssyntax.Dimension || shape[i].Type == csssyntax.Percentage || shape[i].Type == csssyntax.Number ||
				shape[i].Type == csssyntax.Function && cssmath.IsMathFunction(strings.ToLower(shape[i].Value)) {
				sizes++
			}
		}

		for i := range shape {
			switch {
			case shape[i].IsIdent("farthest-corner"):
				continue
			case shape[i].IsIdent("ellipse") && (sizes == 2 || len(shape) == 1 || len(shape) == 2 && shape[1-i].IsIdent("farthest-corner")):
				continue
			case shape[i].IsIdent("circle") && sizes == 1 && !n.specified:
				continue // one length implies a circle
			}
			kept = append(kept, shape[i])
		}
		if len(kept) > 0 {
			saved := n.nonNeg
			n.nonNeg = !n.specified // radial sizes are non-negative
			parts = append(parts, text(kept))
			n.nonNeg = saved
		}
	case "conic-gradient":
		t := strings.ToLower(text(shape))
		if t != "" && t != "from 0deg" && t != "from 0" {
			parts = append(parts, text(shape))
		}
	}
	if pos != nil {
		p := text(pos)
		if n.specified {
			if l := strings.ToLower(p); l != "center" && l != "center center" {
				if len(topLevelFields(p)) > 1 {
					p = specifiedPosition(p)
				}
				parts = append(parts, "at "+p)
			}
		} else if cp := computedPosition(p); cp != "50% 50%" {
			parts = append(parts, "at "+cp)
		}
	}
	return strings.Join(parts, " ")
}

// computedPosition turns a <position> into its computed two-value form:
// keywords to percentages, `right 10px` to calc(100% - 10px).
func computedPosition(p string) string {
	x, y, ok := positionAxes(p)
	if !ok {
		return p
	}
	return computedPositionAxis(x, false) + " " + computedPositionAxis(y, true)
}

// positionAxes splits a <position> into its horizontal and vertical
// parts, each a keyword, a length-percentage, or a keyword and its offset
// (`right 20px`), the horizontal first.
func positionAxes(p string) (x, y string, ok bool) {
	f := topLevelFields(p)
	low := func(t string) string { return strings.ToLower(t) }
	isH := func(t string) bool { t = low(t); return t == "left" || t == "right" }
	isV := func(t string) bool { t = low(t); return t == "top" || t == "bottom" }
	isKw := func(t string) bool { return isH(t) || isV(t) || low(t) == "center" }
	var g []string // the axis groups, in source order
	switch len(f) {
	case 1:
		if isV(f[0]) {
			return "center", f[0], true
		}
		return f[0], "center", true
	case 2:
		g = []string{f[0], f[1]}
	case 3:
		if isKw(f[1]) {
			g = []string{f[0], f[1] + " " + f[2]}
		} else {
			g = []string{f[0] + " " + f[1], f[2]}
		}
	case 4:
		g = []string{f[0] + " " + f[1], f[2] + " " + f[3]}
	default:
		return "", "", false
	}
	head := func(s string) string { return strings.Fields(s)[0] }
	if isV(head(g[0])) || isH(head(g[1])) {
		g[0], g[1] = g[1], g[0]
	}
	return g[0], g[1], true
}

// specifiedPosition writes a <position> horizontal part first, a lone
// value completed with center (Chrome's CSSValuePair).
func specifiedPosition(p string) string {
	x, y, ok := positionAxes(p)
	if !ok {
		return p
	}
	return x + " " + y
}
