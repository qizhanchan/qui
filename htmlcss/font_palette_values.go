package htmlcss

import (
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// FontPaletteValues is an @font-palette-values rule as CSSOM reads it
// (css-fonts-4 §9.1, CSSFontPaletteValuesRule): each descriptor its last
// valid declaration, the others dropped.
type FontPaletteValues struct {
	Name, FontFamily, BasePalette, OverrideColors string
	CSSText                                       string
}

// ParseFontPaletteValues parses one @font-palette-values rule's text;
// false when it is not one (or its name is not a <dashed-ident>).
func ParseFontPaletteValues(text string) (FontPaletteValues, bool) {
	var out FontPaletteValues
	r, err := csssyntax.ParseRule(text, nil)
	if err != nil {
		return out, false
	}
	at, ok := r.(*csssyntax.AtRule)
	if !ok || !strings.EqualFold(at.Name, "font-palette-values") || at.Block == nil {
		return out, false
	}
	pre := nonWS(at.Prelude)
	if len(pre) != 1 || pre[0].Type != csssyntax.Ident || !strings.HasPrefix(pre[0].Value, "--") {
		return out, false
	}
	out.Name = pre[0].Value
	decls := append([]csssyntax.Declaration(nil), at.Block.Decls...)
	for _, nr := range at.Block.Rules {
		if nd, ok := nr.(*csssyntax.NestedDeclarations); ok {
			decls = append(decls, nd.Decls...)
		}
	}
	for _, d := range decls {
		vs := nonWS(d.Value)
		switch strings.ToLower(d.Name) {
		case "font-family":
			if s, ok := paletteFamilies(d.Value); ok {
				out.FontFamily = s
			}
		case "base-palette":
			if len(vs) != 1 {
				continue
			}
			switch {
			case vs[0].IsIdent("light") || vs[0].IsIdent("dark"):
				out.BasePalette = strings.ToLower(vs[0].Value)
			case vs[0].Type == csssyntax.Number && vs[0].IsInteger() && vs[0].Num >= 0:
				out.BasePalette = strconv.Itoa(int(vs[0].Num))
			}
		case "override-colors":
			if s, ok := paletteOverrides(d.Value); ok {
				out.OverrideColors = s
			}
		}
	}
	var b strings.Builder
	b.WriteString("@font-palette-values " + serializeIdent(out.Name) + " {")
	for _, d := range [][2]string{{"font-family", out.FontFamily}, {"base-palette", out.BasePalette},
		{"override-colors", out.OverrideColors}} {
		if d[1] != "" {
			b.WriteString(" " + d[0] + ": " + d[1] + ";")
		}
	}
	b.WriteString(" }")
	out.CSSText = b.String()
	return out, true
}

// paletteFamilies validates a <family-name># (no generic families).
func paletteFamilies(vs []csssyntax.ComponentValue) (string, bool) {
	var names []string
	for _, g := range splitCommas(vs) {
		g = nonWS(g)
		if !validLocalFamily(g) {
			return "", false
		}
		if len(g) == 1 && g[0].Type == csssyntax.Ident && genericFamilyKeywords[strings.ToLower(g[0].Value)] {
			return "", false
		}
		names = append(names, csssyntax.SerializeComponentValues(g))
	}
	return canonicalFontFamily(strings.Join(names, ", ")), len(names) > 0
}

// paletteOverrides validates `[ <integer [0,∞]> <absolute-color-base> ]#`.
func paletteOverrides(vs []csssyntax.ComponentValue) (string, bool) {
	var out []string
	for _, g := range splitCommas(vs) {
		g = nonWS(g)
		if len(g) != 2 || g[0].Type != csssyntax.Number || !g[0].IsInteger() || g[0].Num < 0 {
			return "", false
		}
		ct := csssyntax.SerializeComponentValues(g[1:])
		low := strings.ToLower(ct)
		if strings.Contains(low, "currentcolor") || strings.Contains(low, "light-dark(") || hasSystemColor(g[1:]) || !CSSSupports("color", ct) {
			return "", false
		}
		out = append(out, strconv.Itoa(int(g[0].Num))+" "+SerializeSpecified("color", ct))
	}
	return strings.Join(out, ", "), len(out) > 0
}

// serializeIdent writes an identifier, escaping what cannot appear bare.
func serializeIdent(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 0x80:
			b.WriteRune(r)
		case r >= '0' && r <= '9' && i > 1:
			b.WriteRune(r)
		default:
			b.WriteByte('\\')
			b.WriteRune(r)
		}
	}
	return b.String()
}

// systemColors are the CSS system color keywords (css-color-4 §6.2),
// which an absolute color may not use.
var systemColors = map[string]bool{"accentcolor": true, "accentcolortext": true, "activetext": true,
	"buttonborder": true, "buttonface": true, "buttontext": true, "canvas": true, "canvastext": true,
	"field": true, "fieldtext": true, "graytext": true, "highlight": true, "highlighttext": true,
	"linktext": true, "mark": true, "marktext": true, "selecteditem": true, "selecteditemtext": true,
	"visitedtext": true}

func hasSystemColor(vs []csssyntax.ComponentValue) bool {
	for i := range vs {
		if vs[i].Type == csssyntax.Ident && systemColors[strings.ToLower(vs[i].Value)] {
			return true
		}
		if hasSystemColor(vs[i].Children) {
			return true
		}
	}
	return false
}
