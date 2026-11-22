package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Shorthand expansion and serialization for declaration blocks (cssom-1
// §set-a-css-declaration / §serialize-a-css-declaration-block, RFC 0006
// P6.4): setting a shorthand sets each of its longhands — the value the
// shorthand gives it, else its initial value — and a shorthand reads back
// from its longhands when they can be expressed by it.

// boxShorthandSides are the four-side shorthands and their longhands in
// top, right, bottom, left order.
var boxShorthandSides = map[string][4]string{
	"margin":         {"margin-top", "margin-right", "margin-bottom", "margin-left"},
	"padding":        {"padding-top", "padding-right", "padding-bottom", "padding-left"},
	"inset":          {"top", "right", "bottom", "left"},
	"border-width":   {"border-top-width", "border-right-width", "border-bottom-width", "border-left-width"},
	"border-style":   {"border-top-style", "border-right-style", "border-bottom-style", "border-left-style"},
	"border-color":   {"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"},
	"scroll-margin":  {"scroll-margin-top", "scroll-margin-right", "scroll-margin-bottom", "scroll-margin-left"},
	"scroll-padding": {"scroll-padding-top", "scroll-padding-right", "scroll-padding-bottom", "scroll-padding-left"},
}

// orShorthands are `a || b || c` shorthands, with the order their
// components are tried when expanding (most specific grammar first) and
// the order they serialize in.
var orShorthands = map[string]struct{ try, out []string }{
	"border-top":    {[]string{"border-top-width", "border-top-style", "border-top-color"}, nil},
	"border-right":  {[]string{"border-right-width", "border-right-style", "border-right-color"}, nil},
	"border-bottom": {[]string{"border-bottom-width", "border-bottom-style", "border-bottom-color"}, nil},
	"border-left":   {[]string{"border-left-width", "border-left-style", "border-left-color"}, nil},
	"outline":       {[]string{"outline-width", "outline-style", "outline-color"}, []string{"outline-color", "outline-style", "outline-width"}},
	"column-rule":   {[]string{"column-rule-width", "column-rule-style", "column-rule-color"}, nil},
	"text-decoration": {[]string{"text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness"},
		[]string{"text-decoration-line", "text-decoration-thickness", "text-decoration-style", "text-decoration-color"}},
	"list-style": {[]string{"list-style-position", "list-style-image", "list-style-type"}, nil},
	"columns":    {[]string{"column-width", "column-count"}, nil},
	"text-wrap":  {[]string{"text-wrap-mode", "text-wrap-style"}, nil},
}

// layerShorthands are comma-separated per-layer `||` shorthands.
var layerShorthands = map[string][]string{
	"animation": {"animation-duration", "animation-timing-function", "animation-delay", "animation-iteration-count",
		"animation-direction", "animation-fill-mode", "animation-play-state", "animation-name"},
	"transition": {"transition-duration", "transition-timing-function", "transition-delay", "transition-behavior", "transition-property"},
}

// layerOut is a layered shorthand's serialization order where it differs
// from the order its components are tried in.
var layerOut = map[string][]string{
	"transition": {"transition-property", "transition-duration", "transition-timing-function", "transition-delay", "transition-behavior"},
}

// allInitialRep is the component a layered shorthand serializes when every
// component of a layer is initial.
var allInitialRep = map[string]string{"animation": "animation-name", "transition": "transition-property"}

// whiteSpaceKeywords maps the white-space keywords to (white-space-collapse,
// text-wrap-mode) (css-text-4 §white-space).
var whiteSpaceKeywords = map[string][2]string{
	"normal":       {"collapse", "wrap"},
	"pre":          {"preserve", "nowrap"},
	"nowrap":       {"collapse", "nowrap"},
	"pre-wrap":     {"preserve", "wrap"},
	"break-spaces": {"break-spaces", "wrap"},
	"pre-line":     {"preserve-breaks", "wrap"},
}

// initialFor is a longhand's initial value as a declaration block reports
// it when a shorthand leaves the longhand unset.
// layerInitial is one layer's initial value of a layered longhand; an
// omitted animation duration is auto (css-animations-2).
func layerInitial(lh string) string {
	if lh == "animation-duration" {
		return "auto"
	}
	return strings.TrimSpace(splitTopLevel(initialFor(lh), ',')[0])
}

func initialFor(lh string) string {
	if v, ok := cssprops.InitialValue(lh); ok {
		return v
	}
	return "initial"
}

// tokenGroups splits a value into its top-level space-separated component
// values (a function or block is one group), keeping their text.
func tokenGroups(v string) []string {
	var out []string
	for _, c := range csssyntax.ParseComponentValues(v) {
		if c.Type == csssyntax.Whitespace {
			continue
		}
		out = append(out, strings.TrimSpace(csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{c})))
	}
	return out
}

// assignOr distributes a `||` value's tokens over longhands (tried in
// order, each taking the longest run of tokens it accepts once).
func assignOr(v string, try []string) (map[string]string, bool) {
	toks := tokenGroups(v)
	got := map[string]string{}
	for i := 0; i < len(toks); {
		matched := false
		for _, lh := range try {
			if _, done := got[lh]; done {
				continue
			}
			for j := len(toks); j > i; j-- {
				cand := strings.Join(toks[i:j], " ")
				if CSSSupports(lh, cand) {
					got[lh] = cand
					i, matched = j, true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return nil, false
		}
	}
	return got, len(toks) > 0
}

// ExpandShorthand returns the longhands a shorthand declaration sets, in
// the shorthand's longhand order, or ok=false when prop is not a
// shorthand this layer expands or value does not parse for it.
func ExpandShorthand(prop, value string) (names []string, vals map[string]string, ok bool) {
	prop = strings.ToLower(strings.TrimSpace(prop))
	if std, ok := legacyNameAliases[prop]; ok {
		prop = std
	}
	v := strings.TrimSpace(value)
	lhs := cssprops.Longhands(prop)
	if len(lhs) == 0 || v == "" {
		return nil, nil, false
	}
	vals = map[string]string{}
	if cssWideKeyword(v) != "" || strings.Contains(strings.ToLower(v), "var(") {
		// A CSS-wide keyword sets every longhand to it; a value with var()
		// leaves them pending substitution (they read as "").
		fill := v
		if cssWideKeyword(v) == "" {
			fill = ""
		}
		for _, lh := range lhs {
			vals[lh] = fill
		}
		return lhs, vals, true
	}
	switch {
	case prop == "animation-range":
		st, en, ok := expandAnimationRange(v)
		if !ok {
			return nil, nil, false
		}
		vals["animation-range-start"], vals["animation-range-end"] = st, en
		return lhs, vals, true
	case prop == "border-image":
		got, ok := expandBorderImage(v)
		if !ok {
			return nil, nil, false
		}
		return lhs, got, true
	case prop == "background":
		got, ok := expandBackground(v)
		if !ok {
			return nil, nil, false
		}
		return lhs, got, true
	case prop == "background-position" || prop == "mask-position":
		var xs, ys []string
		for _, layer := range splitTopLevel(v, ',') {
			x, y, ok := splitPositionXY(fieldsTopLevel(strings.TrimSpace(layer)))
			if !ok {
				return nil, nil, false
			}
			xs, ys = append(xs, x), append(ys, y)
		}
		vals[lhs[0]], vals[lhs[1]] = strings.Join(xs, ", "), strings.Join(ys, ", ")
		return lhs, vals, true
	case prop == "font-variant":
		m := map[string]string{}
		expandFontVariant(v, m)
		if len(m) == 0 {
			return nil, nil, false
		}
		return fontVariantLonghands, m, true
	case prop == "font":
		if fontSystemKeywords[strings.ToLower(v)] {
			return nil, nil, false // a system font stays as written
		}
		got, ok := expandFontShorthand(v)
		if !ok {
			return nil, nil, false
		}
		return lhs, got, true
	case prop == "border-radius":
		corners, ok := expandBorderRadius(v)
		if !ok {
			return nil, nil, false
		}
		for i, lh := range borderRadiusCorners {
			vals[lh] = corners[i]
		}
		return borderRadiusCorners[:], vals, true
	case boxShorthandSides[prop] != [4]string{}:
		f := tokenGroups(v)
		if len(f) == 0 || len(f) > 4 {
			return nil, nil, false
		}
		sides := boxShorthandSides[prop]
		idx := [5][4]int{{}, {0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}[len(f)]
		for i, lh := range sides {
			if !CSSSupports(lh, f[idx[i]]) {
				return nil, nil, false
			}
			vals[lh] = f[idx[i]]
		}
		return sides[:], vals, true
	case prop == "border":
		side, ok := assignOr(v, orShorthands["border-top"].try)
		if !ok {
			return nil, nil, false
		}
		for _, lh := range lhs {
			part := lh[strings.LastIndexByte(lh, '-')+1:]
			if strings.HasPrefix(lh, "border-image") {
				vals[lh] = initialFor(lh)
				continue
			}
			if s, ok := side["border-top-"+part]; ok {
				vals[lh] = s
			} else {
				vals[lh] = initialFor(lh)
			}
		}
		return lhs, vals, true
	case prop == "white-space":
		if kw, ok := whiteSpaceKeywords[strings.ToLower(v)]; ok {
			vals["white-space-collapse"], vals["text-wrap-mode"] = kw[0], kw[1]
			return lhs, vals, true
		}
		got, ok := assignOr(v, []string{"white-space-collapse", "text-wrap-mode"})
		if !ok {
			return nil, nil, false
		}
		for _, lh := range lhs {
			if s, ok := got[lh]; ok {
				vals[lh] = s
			} else {
				vals[lh] = initialFor(lh)
			}
		}
		return lhs, vals, true
	}
	if or, ok := orShorthands[prop]; ok {
		got, ok := assignOr(v, or.try)
		if !ok {
			return nil, nil, false
		}
		for _, lh := range lhs {
			if s, ok := got[lh]; ok {
				vals[lh] = s
			} else {
				vals[lh] = initialFor(lh)
			}
		}
		return lhs, vals, true
	}
	if try, ok := layerShorthands[prop]; ok {
		layers := splitTopLevel(v, ',')
		per := map[string][]string{}
		for _, layer := range layers {
			got, ok := assignOr(strings.TrimSpace(layer), try)
			if !ok {
				return nil, nil, false
			}
			for _, lh := range try {
				s, ok := got[lh]
				if !ok {
					s = layerInitial(lh)
				}
				per[lh] = append(per[lh], strings.TrimSpace(s))
			}
		}
		for _, lh := range lhs {
			if p, ok := per[lh]; ok {
				vals[lh] = strings.Join(p, ", ")
			} else {
				vals[lh] = initialFor(lh) // reset-only: one value, not per layer
			}
		}
		return lhs, vals, true
	}
	return nil, nil, false
}

// SerializeShorthand reads a shorthand back from its longhands' values
// (cssom-1 §serialize-a-css-value for a shorthand), or ok=false when some
// longhand is missing or the shorthand cannot express them.
func SerializeShorthand(prop string, vals map[string]string) (string, bool) {
	prop = strings.ToLower(strings.TrimSpace(prop))
	if std, ok := legacyNameAliases[prop]; ok {
		prop = std
	}
	lhs := cssprops.Longhands(prop)
	if len(lhs) == 0 {
		return "", false
	}
	first, ok := vals[lhs[0]]
	if !ok {
		return "", false
	}
	important := func(v string) bool { return strings.HasSuffix(strings.TrimSpace(v), "!important") }
	for _, lh := range lhs {
		if important(vals[lh]) != important(first) {
			return "", false // cssom-1: longhands of mixed importance
		}
	}
	if important(first) {
		plain := make(map[string]string, len(lhs))
		for _, lh := range lhs {
			plain[lh] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(vals[lh]), "!important"))
		}
		vals, first = plain, plain[lhs[0]]
	}
	same := true
	for _, lh := range lhs {
		v, ok := vals[lh]
		if !ok {
			return "", false
		}
		if v != first {
			same = false
		}
	}
	if cssWideKeyword(first) != "" {
		if same {
			return first, true
		}
		return "", false
	}
	for _, lh := range lhs {
		if cssWideKeyword(vals[lh]) != "" || vals[lh] == "" {
			return "", false
		}
	}
	if prop == "animation-range" {
		return serializeAnimationRange(vals["animation-range-start"], vals["animation-range-end"])
	}
	isInitial := func(lh string) bool {
		return strings.EqualFold(SerializeSpecified(lh, vals[lh]), SerializeSpecified(lh, initialFor(lh)))
	}
	orText := func(order []string) string {
		var parts []string
		for _, lh := range order {
			if !isInitial(lh) {
				parts = append(parts, SerializeSpecified(lh, vals[lh]))
			}
		}
		if len(parts) == 0 {
			return SerializeSpecified(order[0], vals[order[0]])
		}
		return strings.Join(parts, " ")
	}
	if sides, ok := boxShorthandSides[prop]; ok {
		var s [4]string
		for i, lh := range sides {
			s[i] = SerializeSpecified(lh, vals[lh])
		}
		t, r, b, l := s[0], s[1], s[2], s[3]
		switch {
		case t == r && t == b && t == l:
			return t, true
		case t == b && r == l:
			return t + " " + r, true
		case r == l:
			return t + " " + r + " " + b, true
		}
		return t + " " + r + " " + b + " " + l, true
	}
	switch prop {
	case "border-radius":
		return serializeBorderRadius(vals)
	case "font":
		return serializeFontShorthand(vals, func(lh string) string { return SerializeSpecified(lh, vals[lh]) })
	case "font-variant":
		parts := make([]string, len(fontVariantLonghands))
		for i, lh := range fontVariantLonghands {
			parts[i] = SerializeSpecified(lh, vals[lh])
		}
		s := fontVariantFromLonghands(parts)
		return s, s != ""
	case "background":
		return serializeBackground(vals)
	case "border-image":
		return serializeBorderImage(vals)
	case "background-position", "mask-position":
		xs, ys := splitTopLevel(vals[lhs[0]], ','), splitTopLevel(vals[lhs[1]], ',')
		if len(xs) != len(ys) {
			return "", false
		}
		var out []string
		for i := range xs {
			out = append(out, joinPositionXY(SerializeSpecified(lhs[0], strings.TrimSpace(xs[i])), SerializeSpecified(lhs[1], strings.TrimSpace(ys[i]))))
		}
		return strings.Join(out, ", "), true
	case "border":
		for _, lh := range lhs {
			if strings.HasPrefix(lh, "border-image") && !isInitial(lh) {
				return "", false
			}
		}
		var side [3]string
		for i, part := range []string{"width", "style", "color"} {
			side[i] = vals["border-top-"+part]
			for _, s := range []string{"right", "bottom", "left"} {
				if vals["border-"+s+"-"+part] != side[i] {
					return "", false
				}
			}
		}
		return orText([]string{"border-top-width", "border-top-style", "border-top-color"}), true
	case "white-space":
		c, w := strings.ToLower(vals["white-space-collapse"]), strings.ToLower(vals["text-wrap-mode"])
		for kw, pair := range whiteSpaceKeywords {
			if pair[0] == c && pair[1] == w {
				return kw, true
			}
		}
		return orText(lhs), true
	}
	if or, ok := orShorthands[prop]; ok {
		order := or.out
		if order == nil {
			order = or.try
		}
		// Longhands outside try/out (reset-only) must be initial.
		in := map[string]bool{}
		for _, lh := range order {
			in[lh] = true
		}
		for _, lh := range lhs {
			if !in[lh] && !isInitial(lh) {
				return "", false
			}
		}
		return orText(order), true
	}
	if try, ok := layerShorthands[prop]; ok {
		if out, ok := layerOut[prop]; ok {
			try = out
		}
		in := map[string]bool{}
		for _, lh := range try {
			in[lh] = true
		}
		split := map[string][]string{}
		n := -1
		for _, lh := range lhs {
			parts := splitTopLevel(vals[lh], ',')
			if !in[lh] {
				if !isInitial(lh) {
					return "", false
				}
				continue
			}
			if n >= 0 && len(parts) != n {
				return "", false
			}
			n = len(parts)
			split[lh] = parts
		}
		layers := make([]string, n)
		for i := 0; i < n; i++ {
			var parts []string
			for _, lh := range try {
				v := strings.TrimSpace(split[lh][i])
				init := layerInitial(lh)
				if !strings.EqualFold(SerializeSpecified(lh, v), SerializeSpecified(lh, init)) {
					parts = append(parts, SerializeSpecified(lh, v))
				}
			}
			if len(parts) == 0 {
				// All initial: the component that stands for the layer
				// (animation: none, transition: all).
				rep := try[0]
				if r, ok := allInitialRep[prop]; ok {
					rep = r
				}
				parts = []string{SerializeSpecified(rep, strings.TrimSpace(split[rep][i]))}
			}
			layers[i] = strings.Join(parts, " ")
		}
		return strings.Join(layers, ", "), true
	}
	return "", false
}
