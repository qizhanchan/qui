package htmlcss

import (
	"regexp"
	"slices"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// expandShorthands rewrites a few CSS shorthands into the longhand
// properties the interpreter already understands, so the rest of interpret
// stays simple. Longhands the author set explicitly are never overwritten
// (setIfAbsent), matching CSS shorthand-then-longhand precedence within a
// single declaration block being source-ordered anyway.
func expandShorthands(m map[string]string) {
	// font-variant first: it survives in m only when it follows `font`
	// (mergedDecls drops what a later shorthand covers), and then its
	// longhands win.
	if v, ok := m["font-variant"]; ok {
		expandFontVariant(v, m)
	}
	if v, ok := m["font"]; ok {
		expandFont(v, m)
	}
	if v, ok := m["flex"]; ok {
		expandFlex(v, m)
	}
	if v, ok := m["flex-flow"]; ok {
		direction, wrap := "row", "nowrap"
		directions, wraps, valid := 0, 0, true
		for _, token := range strings.Fields(strings.ToLower(v)) {
			switch token {
			case "row", "row-reverse", "column", "column-reverse":
				direction = token
				directions++
			case "nowrap", "wrap", "wrap-reverse":
				wrap = token
				wraps++
			default:
				valid = false
			}
		}
		if valid && directions <= 1 && wraps <= 1 && directions+wraps > 0 {
			setIfAbsent(m, "flex-direction", direction)
			setIfAbsent(m, "flex-wrap", wrap)
		}
	}
	if v, ok := m["inset"]; ok {
		expandInset(v, m)
	}
	for _, p := range placeShorthands {
		if v, ok := m[p.name]; ok {
			expandPlace(v, p.align, p.justify, p.name == "place-content", m)
		}
	}
	if v, ok := m["grid-template"]; ok {
		expandGridTemplate(v, m)
	}
	if v, ok := m["grid"]; ok && !strings.Contains(strings.ToLower(v), "auto-flow") {
		expandGridTemplate(v, m)
	}
}

// placeShorthands are the css-align-3 place-* shorthands (§5.3, §6.3,
// §6.4): `<align> <justify>?`.
var placeShorthands = []struct{ name, align, justify string }{
	{"place-content", "align-content", "justify-content"},
	{"place-items", "align-items", "justify-items"},
	{"place-self", "align-self", "justify-self"},
}

// expandPlace expands a place-* shorthand: the first value sets the align
// longhand, the second the justify one; a lone value is copied — except
// that place-content's justify-content takes `start` when the value is a
// <baseline-position> (css-align-3 §5.3). A multi-word value (`first
// baseline`, `safe center`, `legacy left`) counts as one.
func expandPlace(v, align, justify string, content bool, m map[string]string) {
	var vals []string
	pending := ""
	for _, t := range strings.Fields(strings.ToLower(v)) {
		switch t {
		case "first", "last", "safe", "unsafe", "legacy":
			if pending != "" {
				return
			}
			pending = t
			continue
		}
		if pending != "" {
			t = pending + " " + t
			pending = ""
		}
		vals = append(vals, t)
	}
	if pending == "legacy" {
		vals, pending = append(vals, "legacy"), ""
	}
	if pending != "" || len(vals) == 0 || len(vals) > 2 {
		return // invalid: the longhands keep their values
	}
	a, j := vals[0], vals[0]
	if len(vals) == 2 {
		j = vals[1]
	} else if content && strings.HasSuffix(a, "baseline") {
		j = "start"
	}
	setIfAbsent(m, align, a)
	setIfAbsent(m, justify, j)
}

// expandGridTemplate expands `grid-template` (and the template form of
// `grid`): `none`, `<rows> / <columns>`, or area strings each optionally
// followed by a row size — `"a a" 40px "b c" / auto 1fr`.
func expandGridTemplate(v string, m map[string]string) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "none") {
		setIfAbsent(m, "grid-template-rows", "none")
		setIfAbsent(m, "grid-template-columns", "none")
		setIfAbsent(m, "grid-template-areas", "none")
		return
	}
	rowsPart, colsPart := v, ""
	if parts := splitTopLevel(v, '/'); len(parts) >= 2 {
		rowsPart, colsPart = parts[0], strings.Join(parts[1:], "/")
	}
	if !strings.ContainsAny(rowsPart, `"'`) {
		setIfAbsent(m, "grid-template-rows", strings.TrimSpace(rowsPart))
		setIfAbsent(m, "grid-template-columns", strings.TrimSpace(colsPart))
		return
	}
	// Area strings, each followed by an optional row size.
	var areas, rows []string
	rest := rowsPart
	for {
		i := strings.IndexAny(rest, `"'`)
		if i < 0 {
			break
		}
		if len(areas) > 0 {
			rows = append(rows, gridRowSize(rest[:i]))
		}
		q := rest[i]
		j := strings.IndexByte(rest[i+1:], q)
		if j < 0 {
			break
		}
		areas = append(areas, rest[i:i+2+j])
		rest = rest[i+2+j:]
	}
	if len(areas) > 0 {
		rows = append(rows, gridRowSize(rest))
	}
	setIfAbsent(m, "grid-template-areas", strings.Join(areas, " "))
	setIfAbsent(m, "grid-template-rows", strings.Join(rows, " "))
	setIfAbsent(m, "grid-template-columns", strings.TrimSpace(colsPart))
}

// gridRowSize is the row size between two area strings (auto when none).
func gridRowSize(s string) string {
	s = strings.TrimSpace(stripLineNames(s))
	if s == "" {
		return "auto"
	}
	return s
}

// shorthandLonghands lists, per shorthand, every property it resets —
// longhands and sub-shorthands alike (`border` covers `border-top`,
// `border-width` and `border-top-width`). mergedDecls uses it to keep
// cascade order between a shorthand and its longhands.
var shorthandLonghands = func() map[string][]string {
	sides := []string{"top", "right", "bottom", "left"}
	m := map[string][]string{
		"background": {"background-color", "background-image", "background-position",
			"background-position-x", "background-position-y", "background-size", "background-repeat", "background-attachment",
			"background-origin", "background-clip"},
		"font": append([]string{"font-style", "font-variant", "font-weight", "font-stretch",
			"font-size", "line-height", "font-family"}, fontResetOnly...),
		"font-variant":        fontVariantLonghands,
		"flex":                {"flex-grow", "flex-shrink", "flex-basis"},
		"flex-flow":           {"flex-direction", "flex-wrap"},
		"inset":               {"top", "right", "bottom", "left"},
		"grid-template":       {"grid-template-rows", "grid-template-columns", "grid-template-areas"},
		"grid":                {"grid-template-rows", "grid-template-columns", "grid-template-areas"},
		"outline":             {"outline-width", "outline-style", "outline-color"},
		"overflow":            {"overflow-x", "overflow-y"},
		"background-position": {"background-position-x", "background-position-y"},
		"mask-position":       {"mask-position-x", "mask-position-y"},
		"gap":                 {"row-gap", "column-gap"},
		"place-content":       {"align-content", "justify-content"},
		"place-items":         {"align-items", "justify-items"},
		"place-self":          {"align-self", "justify-self"},
		"text-decoration":     {"text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness"},
		"text-emphasis":       {"text-emphasis-style", "text-emphasis-color"},
		"animation-range":     {"animation-range-start", "animation-range-end"},
		"list-style":          {"list-style-type", "list-style-position", "list-style-image"},
		"border-radius": {"border-top-left-radius", "border-top-right-radius",
			"border-bottom-right-radius", "border-bottom-left-radius"},
	}
	var border []string
	for _, box := range []string{"margin", "padding"} {
		for _, s := range sides {
			m[box] = append(m[box], box+"-"+s)
		}
	}
	for _, part := range []string{"width", "style", "color"} {
		for _, s := range sides {
			m["border-"+part] = append(m["border-"+part], "border-"+s+"-"+part)
		}
		border = append(border, "border-"+part)
		border = append(border, m["border-"+part]...)
	}
	for _, s := range sides {
		side := "border-" + s
		m[side] = []string{side + "-width", side + "-style", side + "-color"}
		border = append(border, side)
	}
	m["border"] = border
	return m
}()

// legacyNameAliases maps a legacy name to the property it is an alias of
// (css-cascade-5 §2.1, css-align-3 §8.1 for the grid-*-gap names; the
// -webkit- set follows the alias_for entries of Blink's
// css_properties.json5). The cascade folds an alias under the standard
// name, so `gap: 4px; grid-gap: 8px` and `grid-gap: 8px; gap: 4px` both let
// the later one win.
var legacyNameAliases = map[string]string{
	"grid-gap": "gap", "grid-row-gap": "row-gap", "grid-column-gap": "column-gap",
	"word-wrap":                     "overflow-wrap",
	"-webkit-user-select":           "user-select",
	"-webkit-app-region":            "app-region",
	"-webkit-appearance":            "appearance",
	"-webkit-clip-path":             "clip-path",
	"-webkit-transform":             "transform",
	"-webkit-transform-origin":      "transform-origin",
	"-webkit-box-shadow":            "box-shadow",
	"-webkit-filter":                "filter",
	"-webkit-opacity":               "opacity",
	"-webkit-box-sizing":            "box-sizing",
	"-webkit-border-radius":         "border-radius",
	"-webkit-flex":                  "flex",
	"-webkit-flex-basis":            "flex-basis",
	"-webkit-flex-direction":        "flex-direction",
	"-webkit-flex-flow":             "flex-flow",
	"-webkit-flex-grow":             "flex-grow",
	"-webkit-flex-shrink":           "flex-shrink",
	"-webkit-flex-wrap":             "flex-wrap",
	"-webkit-order":                 "order",
	"-webkit-justify-content":       "justify-content",
	"-webkit-align-content":         "align-content",
	"-webkit-align-items":           "align-items",
	"-webkit-align-self":            "align-self",
	"-webkit-font-feature-settings": "font-feature-settings",
}

func setIfAbsent(m map[string]string, key, val string) {
	if val == "" {
		return
	}
	if _, has := m[key]; !has {
		m[key] = val
	}
}

var reFontSlash = regexp.MustCompile(`\s*/\s*`)

var fontSizeKeywords = map[string]bool{"xx-small": true, "x-small": true, "small": true, "medium": true, "large": true,
	"x-large": true, "xx-large": true, "xxx-large": true, "smaller": true, "larger": true}

// expandFont expands `font: [style] [weight] size[/line-height] family`.
// The size token is the first field that parses as a length; fields before
// it are style/weight, fields after it are the family.
func expandFont(v string, m map[string]string) {
	// `600 1rem / 1.5 "Mona Sans"` (GitHub's Primer tokens) spaces the
	// slash: glue size and line-height back into one field.
	fields := fieldsTopLevel(reFontSlash.ReplaceAllString(strings.TrimSpace(v), "/"))
	sizeIdx := -1
	for i, f := range fields {
		base := f
		if idx := strings.IndexByte(f, '/'); idx >= 0 {
			base = f[:idx]
		}
		if fontSizeKeywords[strings.ToLower(base)] {
			sizeIdx = i
			break
		}
		// A bare number is a weight (`600`), never the size: the size
		// is a length (or 0), a percentage or a math function.
		if _, bare := parseFloat(base); bare && base != "0" {
			continue
		}
		if _, ok := parseLength(base, 16, 0); ok && strings.ContainsAny(base, "0123456789") {
			sizeIdx = i
			break
		}
	}
	if sizeIdx < 0 {
		return // not a valid font shorthand (e.g. a keyword like `inherit`)
	}
	for _, pre := range fields[:sizeIdx] {
		low := strings.ToLower(pre)
		switch low {
		case "italic", "oblique":
			setIfAbsent(m, "font-style", "italic")
		case "normal":
			// fills whichever of style / variant / weight / width is left
		case "bold", "bolder", "lighter":
			setIfAbsent(m, "font-weight", low)
		case "small-caps":
			setIfAbsent(m, "font-variant-caps", low)
		default:
			if _, ok := fontStretchKeywords[low]; ok {
				setIfAbsent(m, "font-stretch", low)
				continue
			}
			if _, ok := parseFloat(pre); ok {
				setIfAbsent(m, "font-weight", pre) // numeric weight
			}
		}
	}
	sizeField := fields[sizeIdx]
	size, lh := sizeField, ""
	if idx := strings.IndexByte(sizeField, '/'); idx >= 0 {
		size, lh = sizeField[:idx], sizeField[idx+1:]
	}
	setIfAbsent(m, "font-size", size)
	// Omitted parts reset to their initial values, as for any shorthand:
	// `font: bold 14px Roboto` under a `line-height: 1.4` parent has a
	// normal line height (and an upright, non-bold face unless named).
	if lh == "" {
		lh = "normal"
	}
	setIfAbsent(m, "line-height", lh)
	setIfAbsent(m, "font-weight", "normal")
	setIfAbsent(m, "font-style", "normal")
	setIfAbsent(m, "font-stretch", "normal")
	for _, p := range fontResetOnly {
		v, _ := initialValue(p)
		setIfAbsent(m, p, v)
	}
	if sizeIdx+1 < len(fields) {
		setIfAbsent(m, "font-family", strings.Join(fields[sizeIdx+1:], " "))
	}
}

// fontVariantLonghands are font-variant's longhands.
var fontVariantLonghands = []string{"font-variant-ligatures", "font-variant-caps",
	"font-variant-alternates", "font-variant-numeric", "font-variant-east-asian",
	"font-variant-position", "font-variant-emoji"}

// fontResetOnly are the longhands `font` resets to their initial values
// without being able to set them (css-fonts-4 §2.8; font-palette and
// font-synthesis-* are deliberately not among them).
var fontResetOnly = append(append([]string(nil), fontVariantLonghands...),
	"font-kerning", "font-feature-settings", "font-variation-settings",
	"font-optical-sizing", "font-language-override", "font-size-adjust")

// fontVariantLonghandOf sorts font-variant's keywords by longhand.
var fontVariantLonghandOf = func() map[string]string {
	m := map[string]string{}
	for kw := range ligatureKeywords {
		m[kw] = "font-variant-ligatures"
	}
	for _, kw := range []string{"small-caps", "all-small-caps", "petite-caps", "all-petite-caps", "unicase", "titling-caps"} {
		m[kw] = "font-variant-caps"
	}
	for prop, table := range variantKeywordFeatures {
		for kw := range table {
			m[kw] = prop
		}
	}
	for _, kw := range []string{"text", "emoji", "unicode"} {
		m[kw] = "font-variant-emoji"
	}
	m["historical-forms"] = "font-variant-alternates"
	return m
}()

// expandFontVariant expands `font-variant: normal | none | <keywords>`:
// every longhand is set, the ones the value names to those keywords and
// the rest to normal (`none` turns ligatures off). An unknown keyword
// leaves the declaration unexpanded (invalid).
func expandFontVariant(v string, m map[string]string) {
	low := strings.ToLower(strings.TrimSpace(v))
	vals := map[string][]string{}
	switch low {
	case "normal":
	case "none":
		vals["font-variant-ligatures"] = []string{"none"}
	default:
		for _, c := range nonWS(csssyntax.ParseComponentValues(strings.TrimSpace(v))) {
			tok := csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{c})
			prop, ok := "", false
			switch c.Type {
			case csssyntax.Ident:
				tok = strings.ToLower(tok)
				prop, ok = fontVariantLonghandOf[tok]
			case csssyntax.Function:
				// stylistic() swash() ornaments() annotation() styleset()
				// character-variant() belong to font-variant-alternates.
				if slices.Contains(alternatesOrder, strings.ToLower(c.Value)) {
					prop, ok = "font-variant-alternates", true
				}
			}
			if !ok {
				return
			}
			vals[prop] = append(vals[prop], tok)
		}
	}
	for _, p := range fontVariantLonghands {
		if kws := vals[p]; len(kws) > 0 {
			setIfAbsent(m, p, strings.Join(kws, " "))
		} else {
			setIfAbsent(m, p, "normal")
		}
	}
}

// expandFlex expands `flex: <grow> [shrink] [basis]` into its longhands.
// Keyword forms: `none` = 0 0 auto; `auto` = 1 1 auto; `initial` = 0 1 auto.
// Omitted parts take the shorthand's defaults, not the longhands'
// initial values: grow and shrink 1, basis 0 — so `flex: 1` is `1 1 0`
// and `flex: 200px` is `1 1 200px`. The basis may sit in any position.
func expandFlex(v string, m map[string]string) {
	v = strings.ToLower(strings.TrimSpace(v))
	grow, shrink, basis := "", "", ""
	switch v {
	case "none":
		grow, shrink, basis = "0", "0", "auto"
	case "auto":
		grow, shrink, basis = "1", "1", "auto"
	case "initial":
		grow, shrink, basis = "0", "1", "auto"
	default:
		for _, f := range fieldsTopLevel(v) {
			if _, ok := parseFloat(f); ok && (grow == "" || shrink == "") {
				if grow == "" {
					grow = f
				} else {
					shrink = f
				}
				continue
			}
			if basis != "" {
				return // two bases: invalid, ignore the declaration
			}
			basis = f
		}
		if grow == "" && basis == "" {
			return
		}
		if grow == "" {
			grow = "1"
		}
		if shrink == "" {
			shrink = "1"
		}
		if basis == "" {
			basis = "0%" // css-flexbox-1 §7.1.1: an omitted basis is 0 — Chrome's 0%
		}
	}
	setIfAbsent(m, "flex-grow", grow)
	setIfAbsent(m, "flex-shrink", shrink)
	setIfAbsent(m, "flex-basis", basis)
}

// expandInset expands `inset: <t> [r] [b] [l]` (CSS logical shorthand for
// top/right/bottom/left) using the standard 1–4 value rule.
func expandInset(v string, m map[string]string) {
	f := fieldsTopLevel(v)
	var t, r, b, l string
	switch len(f) {
	case 1:
		t, r, b, l = f[0], f[0], f[0], f[0]
	case 2:
		t, b, r, l = f[0], f[0], f[1], f[1]
	case 3:
		t, r, l, b = f[0], f[1], f[1], f[2]
	case 4:
		t, r, b, l = f[0], f[1], f[2], f[3]
	default:
		return
	}
	setIfAbsent(m, "top", t)
	setIfAbsent(m, "right", r)
	setIfAbsent(m, "bottom", b)
	setIfAbsent(m, "left", l)
}

// transformText applies CSS text-transform to a string.
func transformText(s, transform string) string {
	switch transform {
	case "uppercase":
		return strings.ToUpper(s)
	case "lowercase":
		return strings.ToLower(s)
	case "capitalize":
		return capitalizeWords(s)
	}
	return s
}

func capitalizeWords(s string) string {
	out := []rune(s)
	atStart := true
	for i, r := range out {
		if r == ' ' || r == '\t' || r == '\n' {
			atStart = true
			continue
		}
		if atStart {
			out[i] = []rune(strings.ToUpper(string(r)))[0]
			atStart = false
		}
	}
	return string(out)
}

// logicalFlow is what maps flow-relative properties to physical ones: the
// element's own writing mode and direction (css-logical-1 §2).
type logicalFlow struct {
	rtl bool
	wm  wmMode
}

// sides names the physical sides of the block-start / -end and inline-start
// / -end edges, and whether the inline axis is horizontal.
func (f logicalFlow) sides() (bs, be, is, ie string, inlineX bool) {
	bs, be, is, ie, inlineX = "top", "bottom", "left", "right", true
	switch f.wm {
	case wmVerticalRL, wmSidewaysRL:
		bs, be, is, ie, inlineX = "right", "left", "top", "bottom", false
	case wmVerticalLR:
		bs, be, is, ie, inlineX = "left", "right", "top", "bottom", false
	case wmSidewaysLR:
		bs, be, is, ie, inlineX = "left", "right", "bottom", "top", false
	}
	if f.rtl {
		is, ie = ie, is
	}
	return
}

// mergeLogicalBox maps flow-relative box edges and sizes to physical ones
// while folding the cascade, so logical and physical properties compete in
// cascade order.
func mergeLogicalBox(m map[string]string, d Declaration, flow logicalFlow) {
	// Every flow-relative property names its axis or edge ("inline",
	// "block"): the rest — nearly every declaration — map to themselves.
	if !strings.Contains(d.Property, "inline") && !strings.Contains(d.Property, "block") {
		return
	}
	bs, be, is, ie, inlineX := flow.sides()
	inlineDim, blockDim := "width", "height"
	if !inlineX {
		inlineDim, blockDim = blockDim, inlineDim
	}
	switch d.Property {
	case "inline-size", "min-inline-size", "max-inline-size":
		m[strings.Replace(d.Property, "inline-size", inlineDim, 1)] = d.Value
		return
	case "block-size", "min-block-size", "max-block-size":
		m[strings.Replace(d.Property, "block-size", blockDim, 1)] = d.Value
		return
	}
	edges := map[string]string{"inline-start": is, "inline-end": ie, "block-start": bs, "block-end": be}
	if edge, ok := strings.CutPrefix(d.Property, "inset-"); ok {
		if side, ok := edges[edge]; ok {
			m[side] = d.Value
			return
		}
		if edge == "inline" || edge == "block" {
			start, end := is, ie
			if edge == "block" {
				start, end = bs, be
			}
			if a, b, ok := logicalPair(d.Value); ok {
				m[start], m[end] = a, b
			}
		}
		return
	}
	if strings.HasPrefix(d.Property, "border-") {
		edge := strings.TrimPrefix(d.Property, "border-")
		set := func(property, value string) {
			for _, lh := range shorthandLonghands[property] {
				delete(m, lh)
			}
			m[property] = value
		}
		for logical, physical := range edges {
			if edge == logical {
				set("border-"+physical, d.Value)
				return
			}
			for _, part := range []string{"width", "style", "color"} {
				if edge == logical+"-"+part {
					set("border-"+physical+"-"+part, d.Value)
					return
				}
			}
		}
		for _, axis := range []string{"inline", "block"} {
			first, last := is, ie
			if axis == "block" {
				first, last = bs, be
			}
			if edge == axis {
				set("border-"+first, d.Value)
				set("border-"+last, d.Value)
				return
			}
			for _, part := range []string{"width", "style", "color"} {
				if edge == axis+"-"+part {
					if a, b, ok := logicalPair(d.Value); ok {
						set("border-"+first+"-"+part, a)
						set("border-"+last+"-"+part, b)
					}
					return
				}
			}
		}
	}
	for _, box := range []string{"margin", "padding"} {
		if !strings.HasPrefix(d.Property, box+"-") {
			continue
		}
		edge := strings.TrimPrefix(d.Property, box+"-")
		if side, ok := edges[edge]; ok {
			m[box+"-"+side] = d.Value
			continue
		}
		if edge == "inline" || edge == "block" {
			a, b, ok := logicalPair(d.Value)
			if !ok {
				continue
			}
			start, end := is, ie
			if edge == "block" {
				start, end = bs, be
			}
			m[box+"-"+start] = a
			m[box+"-"+end] = b
		}
	}
}

// logicalPair splits a `<start> <end>?` logical axis shorthand value into
// its two sides. A value holding var() cannot be split before
// substitution: each side gets a pending-substitution value naming its
// position, resolved by resolveMapVars once the whole value is known
// (css-values-5 §substitution-in-shorthands; Blink's
// CSSPendingSubstitutionValue).
func logicalPair(v string) (start, end string, ok bool) {
	if hasSubstitution(v) {
		return pendingSide + "0\x00" + v, pendingSide + "1\x00" + v, true
	}
	vals := fieldsTopLevel(v)
	if len(vals) < 1 || len(vals) > 2 {
		return "", "", false
	}
	return vals[0], vals[len(vals)-1], true
}

// pendingSide prefixes a pending-substitution side value: the side index,
// a NUL, then the shorthand's whole value.
const pendingSide = "\x00pair\x00"

// resolvePendingSide substitutes a pending side value and picks its side,
// or reports false when the substituted value is not one or two values.
func resolvePendingSide(v string, r *varResolver) (string, bool) {
	rest := strings.TrimPrefix(v, pendingSide)
	if len(rest) < 2 || rest[1] != 0 {
		return "", false
	}
	side, whole := rest[0], rest[2:]
	sub, ok := r.substitute(whole)
	if !ok {
		return "", false
	}
	vals := fieldsTopLevel(sub)
	if len(vals) < 1 || len(vals) > 2 {
		return "", false
	}
	if side == '1' {
		return vals[len(vals)-1], true
	}
	return vals[0], true
}
