package htmlcss

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
	"github.com/qizhanchan/qui/htmlcss/internal/selector"
)

// Per-property canonical forms (Chrome's CSS value serializers) applied
// after the generic normalization, for specified and computed values.

// transformFuncNames restores the camel case of transform functions.
var transformFuncNames = func() map[string]string {
	m := map[string]string{}
	// Chrome keeps the camel case of every transform function.
	for _, n := range []string{"translateX", "translateY", "translateZ", "translate3d",
		"rotateX", "rotateY", "rotateZ", "rotate3d", "matrix3d", "scaleX", "scaleY", "scaleZ",
		"scale3d", "skewX", "skewY"} {
		m[strings.ToLower(n)] = n
	}
	return m
}()

// canonicalForProp rewrites a normalized value of prop into Chrome's
// canonical form for that property.
func canonicalForProp(prop, v string, specified bool) string {
	v = lowerCurrentColor(v)
	if s, ok := canonicalFontProp(prop, v, specified); ok {
		return s
	}
	switch prop {
	case "text-decoration-line":
		return orderedKeywords(v, []string{"underline", "overline", "line-through", "blink", "spelling-error", "grammar-error"})
	case "scale":
		if !specified {
			// Computed math functions are their numbers (a percentage as
			// a fraction).
			f := topLevelFields(v)
			for i, t := range f {
				if strings.HasSuffix(t, ")") {
					if mv, ok := cssmath.EvalString(t, cssmath.Env{Em: -1, PctBase: 1, PercentNumber: true}); ok && mv.IsNumber() {
						f[i] = fmtNum(mv.A)
					}
				}
			}
			v = strings.Join(f, " ")
		}
		return canonicalScale(v)
	case "rotate":
		return canonicalRotate(v, specified)
	case "translate":
		return canonicalTranslate(v)
	case "-webkit-perspective":
		// The legacy unitless length is pixels.
		if _, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return strings.TrimSpace(v) + "px"
		}
	case "transform", "-webkit-transform":
		return canonicalTransform(v)
	case "transition-timing-function", "animation-timing-function":
		return canonicalEasingList(v, specified)
	case "text-justify":
		if strings.EqualFold(strings.TrimSpace(v), "distribute") {
			return "inter-character"
		}
	case "letter-spacing", "word-spacing":
		if strings.TrimSpace(v) == "0" {
			v = "0px"
		}
		if prop == "letter-spacing" && !specified && v == "0px" {
			return "normal" // Chrome reports a zero letter-spacing as normal
		}
		return v
	case "text-indent":
		// <length-percentage> first, then hanging, then each-line.
		var lp, kws []string
		for _, t := range topLevelFields(v) {
			switch strings.ToLower(t) {
			case "hanging", "each-line":
				kws = append(kws, strings.ToLower(t))
			default:
				lp = append(lp, t)
			}
		}
		slices.SortFunc(kws, func(a, b string) int { return strings.Compare(b, a) }) // hanging before each-line
		return strings.Join(append(lp, kws...), " ")
	case "hyphenate-limit-chars":
		// Trailing autos are implied; counts are integers.
		f := topLevelFields(v)
		for i, t := range f {
			if specified {
				continue
			}
			if strings.HasSuffix(t, ")") {
				if mv, ok := cssmath.EvalString(t, cssmath.Env{Em: -1, PctBase: -1}); ok && mv.IsNumber() {
					f[i] = fmtNum(math.Round(mv.A))
				}
			} else if n, err := strconv.ParseFloat(t, 64); err == nil {
				f[i] = fmtNum(math.Round(n))
			}
		}
		if !specified {
			for len(f) > 1 && strings.EqualFold(f[len(f)-1], "auto") {
				f = f[:len(f)-1]
			}
		}
		return strings.Join(f, " ")
	case "animation-name":
		// A string name serializes as an identifier, none in lowercase.
		f := splitTopLevel(v, ',')
		for i, t := range f {
			t = strings.TrimSpace(t)
			if vs := nonWS(csssyntax.ParseComponentValues(t)); len(vs) == 1 {
				switch {
				case vs[0].Type == csssyntax.String && vs[0].Value != "" && !reservedKeyframesName(vs[0].Value):
					t = selector.SerializeIdent(vs[0].Value)
				case vs[0].IsIdent("none"):
					t = "none"
				}
			}
			f[i] = t
		}
		return strings.Join(f, ", ")
	case "transition-property":
		f := splitTopLevel(v, ',')
		for i, t := range f {
			t = strings.TrimSpace(t)
			if l := strings.ToLower(t); l == "all" || l == "none" {
				t = l
			}
			f[i] = t
		}
		return strings.Join(f, ", ")
	case "animation-range-start", "animation-range-end":
		return canonicalRangeLonghand(v, prop == "animation-range-end")
	case "animation-duration", "animation-delay", "transition-duration", "transition-delay":
		if !specified {
			// Computed times are seconds.
			f := splitTopLevel(v, ',')
			for i, t := range f {
				t = strings.TrimSpace(t)
				switch {
				case strings.HasSuffix(strings.ToLower(t), "ms") && !strings.Contains(t, "("):
					if n, err := strconv.ParseFloat(t[:len(t)-2], 64); err == nil {
						t = fmtNum(n/1000) + "s"
					}
				}
				f[i] = t
			}
			return strings.Join(f, ", ")
		}
	case "object-position":
		if specified {
			return specifiedPosition(v)
		}
		return computedPosition(v)
	case "transform-origin", "perspective-origin":
		if specified {
			return canonicalOrigin(v, prop == "transform-origin")
		}
	case "border-image-slice", "mask-border-slice":
		// `fill` serializes after the numbers.
		f := strings.Fields(v)
		var nums []string
		fill := false
		for _, t := range f {
			if strings.EqualFold(t, "fill") {
				fill = true
			} else {
				nums = append(nums, t)
			}
		}
		nums = collapseSides(nums)
		if fill {
			nums = append(nums, "fill")
		}
		return strings.Join(nums, " ")
	case "border-image-width", "border-image-outset", "mask-border-width", "mask-border-outset":
		return strings.Join(collapseSides(strings.Fields(v)), " ")
	case "box-shadow", "text-shadow":
		return canonicalShadows(v)
	case "background-clip":
		return mapLayers(v, canonicalClip)
	case "background-repeat", "border-image-repeat", "mask-repeat":
		return mapLayers(v, canonicalRepeat)
	case "background-size", "mask-size":
		return mapLayers(v, func(l string) string {
			f := strings.Fields(l)
			switch {
			case len(f) == 2 && strings.EqualFold(f[0], "auto") && strings.EqualFold(f[1], "auto"):
				return "auto"
			case len(f) == 1 && !strings.EqualFold(f[0], "auto") && !strings.EqualFold(f[0], "cover") && !strings.EqualFold(f[0], "contain"):
				return f[0] + " auto"
			}
			return l
		})
	case "text-decoration-inset", "border-spacing":
		f := topLevelFields(v)
		for i := range f {
			if f[i] == "0" {
				f[i] = "0px"
			}
		}
		if len(f) == 2 && f[0] == f[1] {
			f = f[:1]
		}
		return strings.Join(f, " ")
	case "text-emphasis-position":
		// over | under first; the computed value leaves the default
		// right out.
		f := strings.Fields(strings.ToLower(v))
		if len(f) == 2 && (f[0] == "right" || f[0] == "left") {
			f[0], f[1] = f[1], f[0]
		}
		if !specified && len(f) == 2 && f[1] == "right" {
			f = f[:1]
		}
		return strings.Join(f, " ")
	case "text-underline-position":
		// [ from-font | under ] before [ left | right ].
		f := strings.Fields(strings.ToLower(v))
		if len(f) == 2 && (f[0] == "right" || f[0] == "left") {
			f[0], f[1] = f[1], f[0]
		}
		return strings.Join(f, " ")
	}
	return v
}

// orderedKeywords reorders a set of keywords into canonical order.
func orderedKeywords(v string, order []string) string {
	have := map[string]bool{}
	for _, f := range strings.Fields(strings.ToLower(v)) {
		have[f] = true
	}
	var out []string
	for _, k := range order {
		if have[k] {
			out = append(out, k)
			delete(have, k)
		}
	}
	if len(have) > 0 || len(out) == 0 {
		return v
	}
	return strings.Join(out, " ")
}

// scaleNumber turns a scale component into a number (percentages divide
// by 100).
func scaleNumber(t string) string {
	if strings.HasSuffix(t, "%") {
		if f, err := strconv.ParseFloat(strings.TrimSuffix(t, "%"), 64); err == nil {
			return fmtNum(f / 100)
		}
	}
	return t
}

// canonicalTranslate drops a zero z, then a zero y when z is gone; a
// bare 0 is 0px.
func canonicalTranslate(v string) string {
	f := topLevelFields(v)
	if len(f) == 0 || len(f) > 3 || f[0] == "none" {
		return v
	}
	zero := func(t string) bool { return t == "0" || t == "0px" }
	if len(f) == 3 && zero(f[2]) {
		f = f[:2]
	}
	if len(f) == 2 && zero(f[1]) {
		f = f[:1]
	}
	for i := range f {
		if f[i] == "0" {
			f[i] = "0px"
		}
	}
	return strings.Join(f, " ")
}

// topLevelFields splits v at whitespace outside parentheses.
func topLevelFields(v string) []string {
	var out []string
	for _, c := range nonWS(csssyntax.ParseComponentValues(v)) {
		out = append(out, csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{c}))
	}
	return out
}

// canonicalScale: numbers, the z component dropped when 1, y when it
// repeats x.
func canonicalScale(v string) string {
	f := topLevelFields(v)
	if len(f) == 0 || len(f) > 3 || f[0] == "none" {
		return v
	}
	for i := range f {
		f[i] = scaleNumber(f[i])
	}
	if len(f) == 3 && f[2] == "1" {
		f = f[:2]
	}
	if len(f) == 2 && f[0] == f[1] {
		f = f[:1]
	}
	return strings.Join(f, " ")
}

// canonicalRotate: the axis before the angle, a unit axis as its
// keyword, z implied; computed angles in degrees.
func canonicalRotate(v string, specified bool) string {
	f := strings.Fields(v)
	if len(f) == 0 || f[0] == "none" {
		return v
	}
	angle, axis := "", []string{}
	for _, t := range f {
		if isAngleToken(t) {
			angle = t
		} else {
			axis = append(axis, t)
		}
	}
	if angle == "" {
		return v
	}
	if !specified {
		if d, ok := angleDegrees(angle); ok {
			angle = fmtNum(d) + "deg"
		}
	}
	if len(axis) == 3 {
		x, ex := strconv.ParseFloat(axis[0], 64)
		y, ey := strconv.ParseFloat(axis[1], 64)
		z, ez := strconv.ParseFloat(axis[2], 64)
		if ex == nil && ey == nil && ez == nil {
			// A negative unit axis is the positive one with the angle
			// negated (Chrome's RotateTransformOperation canonical form).
			flip := func() {
				if strings.HasPrefix(angle, "-") {
					angle = angle[1:]
				} else {
					angle = "-" + angle
				}
			}
			switch {
			case y == 0 && z == 0 && x != 0:
				if x < 0 {
					flip()
				}
				axis = []string{"x"}
			case x == 0 && z == 0 && y != 0:
				if y < 0 {
					flip()
				}
				axis = []string{"y"}
			case x == 0 && y == 0 && z != 0:
				if z < 0 {
					flip()
				}
				axis = nil
			}
		}
	}
	if len(axis) == 1 && axis[0] == "z" {
		axis = nil
	}
	return strings.TrimSpace(strings.Join(append(axis, angle), " "))
}

func isAngleToken(t string) bool {
	for _, u := range []string{"deg", "grad", "rad", "turn"} {
		if strings.HasSuffix(strings.ToLower(t), u) {
			if _, err := strconv.ParseFloat(t[:len(t)-len(u)], 64); err == nil {
				return true
			}
		}
	}
	return false
}

func angleDegrees(t string) (float64, bool) {
	t = strings.ToLower(t)
	for u, k := range map[string]float64{"deg": 1, "grad": 0.9, "rad": 180 / math.Pi, "turn": 360} {
		if strings.HasSuffix(t, u) && !(u == "rad" && strings.HasSuffix(t, "grad")) {
			if f, err := strconv.ParseFloat(strings.TrimSuffix(t, u), 64); err == nil {
				return f * k, true
			}
		}
	}
	return 0, false
}

// canonicalTransform restores function name case and writes scale
// functions' percentages as numbers.
func canonicalTransform(v string) string {
	var b strings.Builder
	i := 0
	for i < len(v) {
		j := strings.IndexByte(v[i:], '(')
		if j < 0 {
			b.WriteString(v[i:])
			break
		}
		start := i + j
		k := start
		for k > i && (v[k-1] >= 'a' && v[k-1] <= 'z' || v[k-1] >= '0' && v[k-1] <= '9' || v[k-1] >= 'A' && v[k-1] <= 'Z') {
			k--
		}
		name := v[k:start]
		b.WriteString(v[i:k])
		if c, ok := transformFuncNames[strings.ToLower(name)]; ok {
			name = c
		}
		end := strings.IndexByte(v[start:], ')')
		if end < 0 {
			b.WriteString(name + v[start:])
			break
		}
		args := v[start+1 : start+end]
		if ln := strings.ToLower(name); strings.HasPrefix(ln, "skew") || strings.HasPrefix(ln, "rotate") && ln != "rotate3d" {
			// A unitless zero angle serializes as 0deg.
			parts := strings.Split(args, ",")
			for p := range parts {
				parts[p] = strings.TrimSpace(parts[p])
				if parts[p] == "0" {
					parts[p] = "0deg"
				}
			}
			args = strings.Join(parts, ", ")
		}
		if strings.EqualFold(name, "perspective") {
			// The legacy unitless length (-webkit-transform) is pixels.
			if _, err := strconv.ParseFloat(strings.TrimSpace(args), 64); err == nil && strings.TrimSpace(args) != "0" {
				args = strings.TrimSpace(args) + "px"
			}
		}
		if strings.HasPrefix(strings.ToLower(name), "scale") {
			parts := strings.Split(args, ",")
			for p := range parts {
				parts[p] = scaleNumber(strings.TrimSpace(parts[p]))
			}
			args = strings.Join(parts, ", ")
		}
		b.WriteString(name + "(" + args + ")")
		i = start + end + 1
	}
	return b.String()
}

// canonicalOrigin completes a specified transform/perspective-origin to
// its horizontal-then-vertical form.
func canonicalOrigin(v string, threeD bool) string {
	f := topLevelFields(v)
	isV := func(t string) bool { return t == "top" || t == "bottom" }
	isH := func(t string) bool { return t == "left" || t == "right" }
	switch len(f) {
	case 1:
		if isV(f[0]) {
			return "center " + f[0]
		}
		return f[0] + " center"
	case 2:
		if isV(f[0]) || isH(f[1]) {
			f[0], f[1] = f[1], f[0]
		}
		return f[0] + " " + f[1]
	case 3:
		if isV(f[0]) || isH(f[1]) {
			f[0], f[1] = f[1], f[0]
		}
		if f[2] == "0px" || f[2] == "0" {
			return f[0] + " " + f[1]
		}
		return strings.Join(f, " ")
	case 4:
		if isV(f[0]) {
			f = []string{f[2], f[3], f[0], f[1]}
		}
		return strings.Join(f, " ")
	}
	return v
}

// canonicalShadows writes each shadow layer in Chrome's order: the color
// first, then the lengths (a bare 0 as 0px), then inset.
func canonicalShadows(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), "none") {
		return "none"
	}
	var layers []string
	for _, layer := range splitTopLevel(v, ',') {
		var color, lens []string
		inset := false
		for _, t := range fieldsTopLevel(strings.TrimSpace(layer)) {
			switch {
			case strings.EqualFold(t, "inset"):
				inset = true
			case t == "0":
				lens = append(lens, "0px")
			case isColorToken(t):
				color = append(color, t)
			default:
				lens = append(lens, t)
			}
		}
		if len(color) > 1 {
			return v
		}
		parts := append(color, lens...)
		if inset {
			parts = append(parts, "inset")
		}
		layers = append(layers, strings.Join(parts, " "))
	}
	return strings.Join(layers, ", ")
}

// collapseSides drops the values a 1–4 value box list repeats (top right
// bottom left), as margin serializes.
func collapseSides(f []string) []string {
	if len(f) != 4 && len(f) != 3 && len(f) != 2 {
		return f
	}
	for len(f) > 1 {
		switch len(f) {
		case 4:
			if f[3] != f[1] {
				return f
			}
		case 3:
			if f[2] != f[0] {
				return f
			}
		case 2:
			if f[1] != f[0] {
				return f
			}
		}
		f = f[:len(f)-1]
	}
	return f
}

// mapLayers applies fn to each comma-separated layer of v.
func mapLayers(v string, fn func(string) string) string {
	parts := splitTopLevel(v, ',')
	for i, p := range parts {
		parts[i] = fn(strings.TrimSpace(p))
	}
	return strings.Join(parts, ", ")
}

// lowerCurrentColor writes the currentcolor keyword in lower case, as
// Chrome serializes it.
func lowerCurrentColor(v string) string {
	if !strings.Contains(strings.ToLower(v), "currentcolor") || strings.Contains(v, "currentcolor") && !strings.Contains(strings.ToLower(strings.ReplaceAll(v, "currentcolor", "")), "currentcolor") {
		return v
	}
	var b strings.Builder
	low := strings.ToLower(v)
	for i := 0; i < len(v); {
		if strings.HasPrefix(low[i:], "currentcolor") {
			b.WriteString("currentcolor")
			i += len("currentcolor")
			continue
		}
		b.WriteByte(v[i])
		i++
	}
	return b.String()
}

// canonicalEasingList writes steps() as Chrome does: the default end
// position (end, jump-end) left out; computed, the step keywords become
// steps() and a math step count is evaluated and clamped (at least 2 for
// jump-none, 1 otherwise).
func canonicalEasingList(v string, specified bool) string {
	var out []string
	for _, item := range splitTopLevel(v, ',') {
		t := strings.TrimSpace(item)
		low := strings.ToLower(t)
		if !specified {
			switch low {
			case "step-start":
				t, low = "steps(1, start)", "steps(1, start)"
			case "step-end":
				t, low = "steps(1)", "steps(1)"
			}
		}
		if strings.HasPrefix(low, "steps(") && strings.HasSuffix(t, ")") {
			args := splitTopLevel(t[len("steps("):len(t)-1], ',')
			n := strings.TrimSpace(args[0])
			pos := ""
			if len(args) > 1 {
				pos = strings.ToLower(strings.TrimSpace(args[1]))
			}
			if pos == "end" || pos == "jump-end" {
				pos = ""
			}
			if !specified {
				k, ok := 0.0, false
				if strings.HasSuffix(n, ")") {
					if mv, mok := cssmath.EvalString(n, cssmath.Env{Em: -1, PctBase: -1}); mok && mv.IsNumber() {
						k, ok = math.Round(mv.A), true
					}
				} else if f, err := strconv.ParseFloat(n, 64); err == nil {
					k, ok = f, true
				}
				if ok {
					lo := 1.0
					if pos == "jump-none" {
						lo = 2
					}
					n = fmtNum(max(k, lo))
				}
			}
			t = "steps(" + n
			if pos != "" {
				t += ", " + pos
			}
			t += ")"
		}
		out = append(out, t)
	}
	return strings.Join(out, ", ")
}

// reservedKeyframesName reports a name a <custom-ident> cannot spell,
// which a string keeps quoted.
func reservedKeyframesName(s string) bool {
	switch strings.ToLower(s) {
	case "none", "default", "initial", "inherit", "unset", "revert", "revert-layer":
		return true
	}
	return false
}
