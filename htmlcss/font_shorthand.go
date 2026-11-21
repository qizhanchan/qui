package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
)

// The font shorthand as a declaration block sets and reads it
// (css-fonts-4 §2.8), in the forms Chrome serializes:
//
//	[ <font-style> || <font-variant-css2> || <font-weight> || <font-width-css3> ]?
//	<font-size> [ / <line-height> ]? <font-family>
//
// A system font keyword (caption, menu, …) is kept as written.

var fontSystemKeywords = map[string]bool{"caption": true, "icon": true, "menu": true,
	"message-box": true, "small-caption": true, "status-bar": true}

// fontWidthCSS3 are the font-width keywords the shorthand accepts, with
// the percentage each one is.
var fontWidthCSS3 = map[string]string{"ultra-condensed": "50%", "extra-condensed": "62.5%",
	"condensed": "75%", "semi-condensed": "87.5%", "semi-expanded": "112.5%", "expanded": "125%",
	"extra-expanded": "150%", "ultra-expanded": "200%"}

// expandFontShorthand splits a font shorthand into every longhand it sets
// (the reset-only ones initial); false when it does not parse.
func expandFontShorthand(v string) (map[string]string, bool) {
	lhs := cssprops.Longhands("font")
	out := map[string]string{}
	for _, lh := range lhs {
		out[lh] = initialFor(lh)
	}
	out["font-stretch"] = "normal" // font-width's legacy name has no table entry
	toks := fieldsTopLevel(strings.Join(splitTopLevel(v, '/'), " / "))
	if len(toks) == 0 {
		return nil, false
	}
	set := map[string]bool{}
	normals := 0
	i := 0
	for ; i < len(toks); i++ {
		t := toks[i]
		lt := strings.ToLower(t)
		switch {
		case lt == "normal":
			normals++
		case (lt == "italic" || lt == "oblique") && !set["font-style"]:
			set["font-style"] = true
			out["font-style"] = lt
			if lt == "oblique" && i+1 < len(toks) && isAngleToken(toks[i+1]) {
				out["font-style"] = "oblique " + strings.ToLower(toks[i+1])
				i++
			}
		case lt == "small-caps" && !set["font-variant-caps"]:
			set["font-variant-caps"] = true
			out["font-variant-caps"] = lt
		case (lt == "bold" || lt == "bolder" || lt == "lighter") && !set["font-weight"]:
			set["font-weight"] = true
			out["font-weight"] = lt
		case fontWidthCSS3[lt] != "" && !set["font-stretch"]:
			set["font-stretch"] = true
			out["font-stretch"] = lt
		case isFontWeightNumber(t) && !set["font-weight"]:
			set["font-weight"] = true
			out["font-weight"] = SerializeSpecified("font-weight", t)
		default:
			goto size
		}
		if normals+len(set) > 4 {
			return nil, false
		}
	}
size:
	if i >= len(toks) || !CSSSupports("font-size", toks[i]) {
		return nil, false
	}
	out["font-size"] = toks[i]
	i++
	if i < len(toks) && toks[i] == "/" {
		if i+1 >= len(toks) || !CSSSupports("line-height", toks[i+1]) {
			return nil, false
		}
		out["line-height"] = toks[i+1]
		i += 2
	}
	if i >= len(toks) {
		return nil, false
	}
	family := strings.TrimSpace(strings.Join(toks[i:], " "))
	if !CSSSupports("font-family", family) {
		return nil, false
	}
	out["font-family"] = family
	return out, true
}

// isFontWeightNumber reports a <number [1,1000]> (or a math function)
// standing as a font weight.
func isFontWeightNumber(t string) bool {
	if f, ok := parseFloat(t); ok {
		return f >= 1 && f <= 1000
	}
	if strings.HasSuffix(t, ")") && !strings.Contains(t, "px") {
		return CSSSupports("font-weight", t) && !CSSSupports("font-size", t)
	}
	return false
}

// serializeFontShorthand writes font from its longhands: "" when a
// longhand holds a value the shorthand cannot express.
func serializeFontShorthand(vals map[string]string, get func(lh string) string) (string, bool) {
	for _, lh := range cssprops.Longhands("font") {
		switch lh {
		case "font-style", "font-variant-caps", "font-weight", "font-stretch", "font-size",
			"line-height", "font-family":
			continue
		}
		if _, ok := vals[lh]; !ok {
			continue
		}
		if !strings.EqualFold(get(lh), SerializeSpecified(lh, initialFor(lh))) {
			return "", false
		}
	}
	var parts []string
	if s := get("font-style"); !strings.EqualFold(s, "normal") {
		parts = append(parts, s)
	}
	switch c := strings.ToLower(get("font-variant-caps")); c {
	case "normal":
	case "small-caps":
		parts = append(parts, c)
	default:
		return "", false
	}
	if w := get("font-weight"); !strings.EqualFold(w, "normal") {
		parts = append(parts, w)
	}
	if st := strings.ToLower(get("font-stretch")); st != "normal" && st != "100%" {
		if fontWidthCSS3[st] == "" {
			kw := ""
			for k, p := range fontWidthCSS3 {
				if p == st {
					kw = k
				}
			}
			if kw == "" {
				return "", false
			}
			st = kw
		}
		parts = append(parts, st)
	}
	size := get("font-size")
	if lh := get("line-height"); !strings.EqualFold(lh, "normal") {
		size += " / " + lh
	}
	parts = append(parts, size, get("font-family"))
	return strings.Join(parts, " "), true
}

// validFontShorthand accepts a font shorthand the grammar matcher turns
// down only because `normal` may fill whichever of the four prefix slots
// is left (its ordered || does not backtrack into that).
func validFontShorthand(property, value string) bool {
	if property != "font" || strings.Contains(strings.ToLower(value), "var(") {
		return false
	}
	_, ok := expandFontShorthand(strings.TrimSpace(value))
	return ok
}
