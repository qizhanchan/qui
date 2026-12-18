package htmlcss

import (
	"slices"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Canonical forms of the font longhands, as Chrome's serializers write
// them (specified and computed).

var genericFamilyKeywords = map[string]bool{"serif": true, "sans-serif": true, "cursive": true,
	"fantasy": true, "monospace": true, "system-ui": true, "math": true, "emoji": true,
	"fangsong": true, "ui-serif": true, "ui-sans-serif": true, "ui-monospace": true,
	"ui-rounded": true, "-webkit-body": true}

// canonicalFontProp rewrites a font longhand's value; false when prop is
// not one it knows.
func canonicalFontProp(prop, v string, specified bool) (string, bool) {
	switch prop {
	case "font-family":
		return canonicalFontFamily(v), true
	case "font-feature-settings":
		return canonicalFeatureSettings(v, !specified), true
	case "font-variation-settings":
		if !specified {
			return canonicalVariationSettings(v), true
		}
	case "font-weight":
		if !specified {
			if f, ok := parseFloat(v); ok && (f < 1 || f > 1000) {
				return fmtNum(float64(max(1, min(1000, f)))), true
			}
		}
	case "font-language-override":
		// The tag's trailing spaces are padding (css-fonts-4 §6.13).
		if s, ok := unquoteCSS(v); ok {
			return quoteCSS(strings.TrimRight(s, " ")), true
		}
	case "font-synthesis":
		return orderedKeywords(v, []string{"weight", "style", "small-caps", "position"}), true
	case "font-variant-alternates":
		return canonicalAlternates(v), true
	case "font-variant-east-asian":
		return orderedKeywords(v, []string{"jis78", "jis83", "jis90", "jis04", "simplified", "traditional",
			"full-width", "proportional-width", "ruby"}), true
	case "font-style":
		return canonicalFontStyle(v, specified), true
	case "font-stretch":
		if !specified {
			if p := fontWidthCSS3[strings.ToLower(v)]; p != "" {
				return p, true
			}
			if strings.EqualFold(v, "normal") {
				return "100%", true
			}
			if strings.HasPrefix(v, "-") && strings.HasSuffix(v, "%") {
				return "0%", true
			}
		}
	case "font-palette":
		return canonicalFontPalette(v, !specified), true
	case "font-size-adjust":
		f := strings.Fields(v)
		if !specified && len(f) > 0 {
			if n, ok := parseFloat(f[len(f)-1]); ok && n < 0 {
				f[len(f)-1] = "0"
				v = strings.Join(f, " ")
			}
		}
		if len(f) == 2 && strings.EqualFold(f[0], "ex-height") {
			return f[1], true // ex-height is the default metric
		}
		return v, true
	}
	return v, false
}

// canonicalFontFamily lower-cases the generic families and writes a
// quoted name that is a valid sequence of identifiers without its quotes.
func canonicalFontFamily(v string) string {
	parts := splitTopLevel(v, ',')
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if genericFamilyKeywords[strings.ToLower(p)] {
			p = strings.ToLower(p)
		} else if s, ok := unquoteCSS(p); ok && familyNeedsNoQuotes(s) {
			p = s
		}
		parts[i] = p
	}
	return strings.Join(parts, ", ")
}

// familyNeedsNoQuotes reports a family name that reads back unchanged as
// unquoted identifiers: every word an identifier, none a keyword the
// unquoted form would mean instead.
func familyNeedsNoQuotes(s string) bool {
	words := strings.Split(s, " ")
	for _, w := range words {
		if w == "" || !isPlainIdent(w) {
			return false
		}
	}
	if len(words) == 1 {
		lw := strings.ToLower(words[0])
		if genericFamilyKeywords[lw] || cssWideKeyword(lw) != "" || lw == "default" {
			return false
		}
	}
	return true
}

// canonicalFeatureSettings writes each feature's value only when it is
// not 1 (`on` drops, `off` is 0); a computed list is sorted by tag with
// the last setting of a tag winning.
func canonicalFeatureSettings(v string, computed bool) string {
	if strings.EqualFold(strings.TrimSpace(v), "normal") {
		return "normal"
	}
	type feat struct{ tag, val string }
	var feats []feat
	for _, p := range splitTopLevel(v, ',') {
		f := fieldsTopLevel(strings.TrimSpace(p))
		if len(f) == 0 || len(f) > 2 {
			return v
		}
		val := "1"
		if len(f) == 2 {
			switch strings.ToLower(f[1]) {
			case "on":
			case "off":
				val = "0"
			default:
				val = f[1]
			}
		}
		feats = append(feats, feat{f[0], val})
	}
	if computed {
		last := map[string]int{}
		for i, f := range feats {
			last[f.tag] = i
		}
		var kept []feat
		for i, f := range feats {
			if last[f.tag] == i {
				kept = append(kept, f)
			}
		}
		slices.SortStableFunc(kept, func(a, b feat) int { return strings.Compare(a.tag, b.tag) })
		feats = kept
	}
	out := make([]string, len(feats))
	for i, f := range feats {
		out[i] = f.tag
		if f.val != "1" {
			out[i] += " " + f.val
		}
	}
	return strings.Join(out, ", ")
}

// canonicalFontStyle writes `oblique 0deg` as normal; a computed oblique
// angle is in degrees, clamped to ±90.
func canonicalFontStyle(v string, specified bool) string {
	f := strings.Fields(v)
	if len(f) != 2 || !strings.EqualFold(f[0], "oblique") {
		return v
	}
	if specified {
		if d, ok := angleDegrees(f[1]); ok && d == 0 {
			return "normal"
		}
		return v
	}
	d, ok := angleDegrees(f[1])
	if !ok {
		return v
	}
	d = max(-90, min(90, d))
	if d == 0 {
		return "normal"
	}
	return "oblique " + fmtNum(d) + "deg"
}

// unquoteCSS returns the text of a CSS string token.
func unquoteCSS(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || (s[0] != '"' && s[0] != '\'') || s[len(s)-1] != s[0] {
		return "", false
	}
	inner := s[1 : len(s)-1]
	if strings.ContainsAny(inner, "\\\"'") {
		return "", false
	}
	return inner, true
}

func quoteCSS(s string) string { return strconv.Quote(s) }

// canonicalFontPalette writes palette-mix() as Chrome serializes it: the
// default `in oklab` and a `shorter hue` dropped, `xyz` as xyz-d65, each
// percentage after its palette, a missing one completed to 100%, and
// both dropped when both are 50%.
func canonicalFontPalette(v string, computed bool) string {
	vs := nonWS(csssyntax.ParseComponentValues(v))
	if len(vs) != 1 || vs[0].Type != csssyntax.Function || !strings.EqualFold(vs[0].Value, "palette-mix") {
		return v
	}
	if s, ok := paletteMixText(&vs[0], computed); ok {
		return s
	}
	return v
}

func paletteMixText(c *csssyntax.ComponentValue, computed bool) (string, bool) {
	groups := splitCommas(c.Children)
	if len(groups) == 0 {
		return "", false
	}
	method := ""
	if in := nonWS(groups[0]); len(in) > 0 && in[0].IsIdent("in") {
		if len(in) < 2 || !in[0].IsIdent("in") || in[1].Type != csssyntax.Ident {
			return "", false
		}
		space := strings.ToLower(in[1].Value)
		if space == "xyz" {
			space = "xyz-d65"
		}
		hue := ""
		if len(in) == 4 && in[3].IsIdent("hue") && in[2].Type == csssyntax.Ident {
			if h := strings.ToLower(in[2].Value); h != "shorter" {
				hue = " " + h + " hue"
			}
		} else if len(in) != 2 {
			return "", false
		}
		// Chrome writes the method even when it is the default oklab.
		method = "in " + space + hue
		groups = groups[1:]
	}
	n := len(groups)
	names := make([]string, n)
	pct := make([]float64, n)
	has := make([]bool, n)
	raw := make([]string, n)
	anyRaw := false
	for i, g := range groups {
		for _, t := range nonWS(g) {
			switch {
			case t.Type == csssyntax.Percentage && !has[i]:
				pct[i], has[i] = t.Num, true
			case t.Type == csssyntax.Function && cssmath.IsMathFunction(strings.ToLower(t.Value)) && !has[i]:
				if computed {
					mv, ok := cssmath.Eval(&t, cssmath.Env{PctBase: -1})
					if !ok || !mv.Pct || mv.A != 0 {
						return "", false
					}
					pct[i], has[i] = mv.B, true
				} else {
					raw[i], has[i], anyRaw = csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{t}), true, true
				}
			case t.Type == csssyntax.Function && strings.EqualFold(t.Value, "palette-mix") && names[i] == "":
				s, ok := paletteMixText(&t, computed)
				if !ok {
					return "", false
				}
				names[i] = s
			case t.Type == csssyntax.Ident && names[i] == "":
				names[i] = t.Value
				if !strings.HasPrefix(t.Value, "--") {
					names[i] = strings.ToLower(t.Value)
				}
			default:
				return "", false
			}
		}
		if names[i] == "" {
			return "", false
		}
	}
	if n == 2 && names[0] == names[1] && !anyRaw {
		return names[0], true // Chrome: a palette mixed with itself
	}
	if !anyRaw {
		// Missing percentages share what the given ones leave of 100%.
		missing, sum := 0, 0.0
		for i := range pct {
			if has[i] {
				sum += pct[i]
			} else {
				missing++
			}
		}
		if missing > 0 && missing < n {
			share := max(0, 100-sum) / float64(missing)
			for i := range pct {
				if !has[i] {
					pct[i], has[i] = share, true
				}
			}
		}
		// All equal to an even split of 100%: none is written.
		even := true
		for i := range pct {
			if !has[i] || pct[i] != 100/float64(n) {
				even = false
			}
		}
		if even || missing == n {
			for i := range has {
				has[i] = false
			}
		}
	}
	parts := []string{}
	if method != "" {
		parts = append(parts, method)
	}
	for i := range names {
		p := names[i]
		if has[i] {
			if raw[i] != "" {
				p += " " + raw[i]
			} else {
				p += " " + fmtNum(pct[i]) + "%"
			}
		}
		parts = append(parts, p)
	}
	return "palette-mix(" + strings.Join(parts, ", ") + ")", true
}

// canonicalVariationSettings is a computed font-variation-settings: one
// value per axis (the rightmost wins), sorted by tag.
func canonicalVariationSettings(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), "normal") {
		return "normal"
	}
	vals := map[string]string{}
	var tags []string
	for _, p := range splitTopLevel(v, ',') {
		f := fieldsTopLevel(strings.TrimSpace(p))
		if len(f) != 2 {
			return v
		}
		if _, seen := vals[f[0]]; !seen {
			tags = append(tags, f[0])
		}
		vals[f[0]] = f[1]
	}
	slices.Sort(tags)
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = t + " " + vals[t]
	}
	return strings.Join(out, ", ")
}

// alternatesOrder is font-variant-alternates' serialization order (Chrome
// writes the grammar's order).
var alternatesOrder = []string{"stylistic", "historical-forms", "styleset", "character-variant",
	"swash", "ornaments", "annotation"}

// canonicalAlternates writes font-variant-alternates' items in grammar
// order; v unchanged when it holds anything else.
func canonicalAlternates(v string) string {
	items := map[string]string{}
	for _, c := range nonWS(csssyntax.ParseComponentValues(v)) {
		var name string
		switch c.Type {
		case csssyntax.Ident:
			name = strings.ToLower(c.Value)
		case csssyntax.Function:
			name = strings.ToLower(c.Value)
		default:
			return v
		}
		if _, dup := items[name]; dup || !slices.Contains(alternatesOrder, name) {
			return v
		}
		items[name] = csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{c})
	}
	var out []string
	for _, k := range alternatesOrder {
		if s, ok := items[k]; ok {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return v
	}
	return strings.Join(out, " ")
}
