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
	case "font-language-override":
		// The tag's trailing spaces are padding (css-fonts-4 §6.13).
		if s, ok := unquoteCSS(v); ok {
			return quoteCSS(strings.TrimRight(s, " ")), true
		}
	case "font-synthesis":
		return orderedKeywords(v, []string{"weight", "style", "small-caps", "position"}), true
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
		if len(f) == 2 && strings.EqualFold(f[0], "ex-height") {
			return f[1], true // ex-height is the default metric
		}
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
	if len(groups) != 2 && len(groups) != 3 {
		return "", false
	}
	method := ""
	if len(groups) == 3 {
		in := nonWS(groups[0])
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
		if space != "oklab" || hue != "" {
			method = "in " + space + hue
		}
		groups = groups[1:]
	}
	var names [2]string
	var pct [2]float64
	var has [2]bool
	var raw [2]string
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
					raw[i], has[i] = csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{t}), true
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
	pctText := func(i int) string {
		if raw[i] != "" {
			return raw[i]
		}
		return fmtNum(pct[i]) + "%"
	}
	switch {
	case raw[0] != "" || raw[1] != "":
	case has[0] && !has[1]:
		pct[1], has[1] = 100-pct[0], true
	case has[1] && !has[0]:
		pct[0], has[0] = 100-pct[1], true
	}
	if has[0] && has[1] && raw[0] == "" && raw[1] == "" && pct[0] == 50 && pct[1] == 50 {
		has = [2]bool{}
	}
	parts := []string{}
	if method != "" {
		parts = append(parts, method)
	}
	for i := range names {
		p := names[i]
		if has[i] {
			p += " " + pctText(i)
		}
		parts = append(parts, p)
	}
	return "palette-mix(" + strings.Join(parts, ", ") + ")", true
}
