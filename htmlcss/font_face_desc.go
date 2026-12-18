package htmlcss

import (
	"slices"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// @font-face descriptor validation (css-fonts-4 §4, css-fonts-5 §4), as
// Chrome's font-face parser applies it: an invalid descriptor is dropped,
// and src keeps only its components that parse.

var fontFormatKeywords = map[string]bool{"collection": true, "embedded-opentype": true, "opentype": true,
	"svg": true, "truetype": true, "woff": true, "woff2": true}

var fontTechKeywords = map[string]bool{"features-opentype": true, "features-aat": true, "features-graphite": true,
	"color-colrv0": true, "color-colrv1": true, "color-svg": true, "color-sbix": true, "color-cbdt": true,
	"variations": true, "palettes": true, "incremental": true}

// fontFaceDescriptor returns a descriptor's value as kept, false when the
// descriptor is dropped.
func fontFaceDescriptor(name, value string) (string, bool) {
	switch strings.ToLower(name) {
	case "src":
		return fontFaceSrc(value)
	case "ascent-override", "descent-override", "line-gap-override":
		v := strings.TrimSpace(value)
		if strings.EqualFold(v, "normal") {
			return v, true
		}
		return v, nonNegativePercentage(v)
	case "size-adjust":
		v := strings.TrimSpace(value)
		return v, nonNegativePercentage(v)
	case "font-stretch", "font-width":
		v := strings.TrimSpace(value)
		return v, validFontFaceWidth(v)
	}
	return value, true
}

// validFontFaceWidth is the @font-face width grammar: `auto |
// <'font-width'>{1,2}` with each a keyword or a non-negative percentage.
func validFontFaceWidth(v string) bool {
	vs := nonWS(csssyntax.ParseComponentValues(v))
	if len(vs) == 1 && vs[0].IsIdent("auto") {
		return true
	}
	if len(vs) == 0 || len(vs) > 2 {
		return false
	}
	for _, c := range vs {
		switch c.Type {
		case csssyntax.Ident:
			if !fontWidthKeywords[strings.ToLower(c.Value)] {
				return false
			}
		case csssyntax.Percentage:
			if c.Num < 0 {
				return false
			}
		case csssyntax.Function:
			if !strings.Contains(csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{c}), "%") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

var fontWidthKeywords = map[string]bool{"normal": true, "ultra-condensed": true, "extra-condensed": true,
	"condensed": true, "semi-condensed": true, "semi-expanded": true, "expanded": true,
	"extra-expanded": true, "ultra-expanded": true}

func nonNegativePercentage(v string) bool {
	vs := nonWS(csssyntax.ParseComponentValues(v))
	if len(vs) != 1 {
		return false
	}
	if vs[0].Type == csssyntax.Percentage {
		return vs[0].Num >= 0
	}
	return vs[0].Type == csssyntax.Function && strings.Contains(v, "%") // a math function
}

// fontFaceSrc keeps the src components that parse: `url() [format()]?
// [tech()]?` or `local(<family-name>)`.
func fontFaceSrc(value string) (string, bool) {
	var kept []string
	for _, comp := range splitCommas(csssyntax.ParseComponentValues(value)) {
		vs := nonWS(comp)
		if validFontSrcComponent(vs) {
			comp = trimWS(comp)
			for i := range comp {
				if comp[i].Type == csssyntax.Function && strings.EqualFold(comp[i].Value, "tech") {
					// Tech keywords serialize lowercased, as Chrome keeps them.
					kids := slices.Clone(comp[i].Children)
					for j := range kids {
						if kids[j].Type == csssyntax.Ident {
							kids[j].Value = strings.ToLower(kids[j].Value)
						}
					}
					comp[i].Children = kids
				}
			}
			kept = append(kept, csssyntax.SerializeComponentValues(comp))
		}
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, ", "), true
}

func trimWS(vs []csssyntax.ComponentValue) []csssyntax.ComponentValue {
	for len(vs) > 0 && vs[0].Type == csssyntax.Whitespace {
		vs = vs[1:]
	}
	for len(vs) > 0 && vs[len(vs)-1].Type == csssyntax.Whitespace {
		vs = vs[:len(vs)-1]
	}
	return vs
}

func validFontSrcComponent(vs []csssyntax.ComponentValue) bool {
	if len(vs) == 0 {
		return false
	}
	head := vs[0]
	isFn := func(c csssyntax.ComponentValue, name string) bool {
		return c.Type == csssyntax.Function && strings.EqualFold(c.Value, name)
	}
	if isFn(head, "local") {
		return len(vs) == 1 && validLocalFamily(nonWS(head.Children))
	}
	if head.Type != csssyntax.URL && !isFn(head, "url") {
		return false
	}
	rest := vs[1:]
	if len(rest) > 0 && isFn(rest[0], "format") {
		args := nonWS(rest[0].Children)
		if len(args) != 1 {
			return false
		}
		switch args[0].Type {
		case csssyntax.String:
		case csssyntax.Ident:
			if !fontFormatKeywords[strings.ToLower(args[0].Value)] {
				return false
			}
		default:
			return false
		}
		rest = rest[1:]
	}
	if len(rest) > 0 && isFn(rest[0], "tech") {
		groups := splitCommas(rest[0].Children)
		for _, g := range groups {
			g = nonWS(g)
			if len(g) != 1 || g[0].Type != csssyntax.Ident || !fontTechKeywords[strings.ToLower(g[0].Value)] {
				return false
			}
		}
		rest = rest[1:]
	}
	return len(rest) == 0
}

// validLocalFamily accepts a <family-name>: one string, or identifiers
// where a lone one is not a CSS-wide keyword or `default`.
func validLocalFamily(vs []csssyntax.ComponentValue) bool {
	if len(vs) == 0 {
		return false
	}
	if len(vs) == 1 && vs[0].Type == csssyntax.String {
		return true
	}
	for _, c := range vs {
		if c.Type != csssyntax.Ident {
			return false
		}
	}
	if len(vs) == 1 {
		lw := strings.ToLower(vs[0].Value)
		return cssWideKeyword(lw) == "" && lw != "default"
	}
	return true
}

// FontFaceDescriptor is an @font-face descriptor's value as Chrome keeps
// it, "" when the descriptor is invalid and dropped (CSSFontFaceRule.style).
func FontFaceDescriptor(name, value string) string {
	if v, ok := fontFaceDescriptor(name, value); ok {
		return v
	}
	return ""
}
