package htmlcss

import (
	"github.com/qizhanchan/qui/htmlcss/internal/csscolor"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"

	"github.com/qizhanchan/qui"
)

// parseColor parses a CSS <color> (css-color-4/5, internal/csscolor) into
// a qui.Color in sRGB. ok is false when the value is not a color (the
// caller keeps the inherited / default color). A color that depends on
// currentcolor resolves against black here: callers substitute the
// element's color first (resolveCurrentColor).
func parseColor(s string) (qui.Color, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return qui.Color{}, false
	}
	v, ok := csscolor.ParseString(s)
	if !ok {
		return qui.Color{}, false
	}
	return sRGBColor(v.Resolve(csscolor.Context{CurrentColor: csscolor.Color{Space: csscolor.SRGB, Alpha: 1}})), true
}

// parseColorCurrent parses a <color> whose currentcolor is cur.
func parseColorCurrent(s string, cur qui.Color) (qui.Color, bool) {
	v, ok := csscolor.ParseString(strings.TrimSpace(s))
	if !ok {
		return qui.Color{}, false
	}
	cc := csscolor.Color{Space: csscolor.SRGB, C: [3]float64{float64(cur.R), float64(cur.G), float64(cur.B)}, Alpha: float64(cur.A)}
	return sRGBColor(v.Resolve(csscolor.Context{CurrentColor: cc})), true
}

// sRGBColor converts a resolved color to a qui.Color.
func sRGBColor(c csscolor.Color) qui.Color {
	r, g, b, a := c.SRGBA()
	return qui.Color{R: float32(r), G: float32(g), B: float32(b), A: float32(a)}
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// initialRemPx is what 1rem means where no document root applies: media
// queries, and values parsed outside a cascade. interpret rewrites rem to
// px against the document's root font size (resolveRemUnits) before
// anything parses a length, so no shared "current rem" exists — pages
// style concurrently on their own threads (RFC 0005).
const initialRemPx = 16

// resolveRemUnits rewrites rem lengths in a declared value to px (only
// <dimension-token>s: a string or url() is never touched).
func resolveRemUnits(v string, rem float32) string {
	return absolutizeLengths(v, unitsRem, &unitContext{rem: rem})
}

// parseLength converts a CSS length to logical pixels. em is relative to
// the supplied font size; rem to remPx; % returns a fraction of pct
// (caller passes the reference). Returns ok=false for unparseable/auto.
func parseLength(s string, fontSize, pctRef float32) (float32, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "auto" || s == "none" {
		return 0, false
	}
	if i := strings.IndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		if i == 0 {
			return mathLength("calc"+s, fontSize, pctRef)
		}
		if isMathFunction(s[:i]) {
			return mathLength(s, fontSize, pctRef)
		}
	}
	switch {
	case strings.HasSuffix(s, "px"):
		return parseFloat(strings.TrimSuffix(s, "px"))
	case strings.HasSuffix(s, "rem"):
		if v, ok := parseFloat(strings.TrimSuffix(s, "rem")); ok {
			return v * initialRemPx, true
		}
		return 0, false
	case strings.HasSuffix(s, "em"):
		if v, ok := parseFloat(strings.TrimSuffix(s, "em")); ok {
			// font-size: 0 is a real size (css-fonts-4 §2.5), so 1em of it
			// is 0. Only a caller with no font at all (negative) gets 16.
			if fontSize < 0 {
				fontSize = initialRemPx
			}
			return v * fontSize, true
		}
		return 0, false
	case strings.HasSuffix(s, "%"):
		if v, ok := parseFloat(strings.TrimSuffix(s, "%")); ok {
			return v / 100 * pctRef, true
		}
		return 0, false
	}
	for _, u := range cssPxPerUnit {
		if strings.HasSuffix(s, u.unit) {
			if v, ok := parseFloat(strings.TrimSuffix(s, u.unit)); ok {
				return v * u.px, true
			}
			return 0, false
		}
	}
	// A bare number is a <length> only when it is zero (css-values-4 §6:
	// "for zero lengths the unit identifier is optional"); the unitless
	// quirky length is quirks-mode only (§deprecated-quirky-length).
	if v, ok := parseFloat(s); ok && v == 0 {
		return 0, true
	}
	return 0, false
}

// cssPxPerUnit is the px size of the absolute length units (css-values-4
// §6.2.1: 1in = 2.54cm = 96px, 1pt = 1/72in, 1pc = 12pt, 1Q = 1/4mm).
var cssPxPerUnit = [...]struct {
	unit string
	px   float32
}{
	{"cm", 96 / 2.54}, {"mm", 96 / 25.4}, {"q", 96 / 101.6},
	{"in", 96}, {"pt", 96.0 / 72}, {"pc", 16},
}

// parseLengthPct parses a length that may depend on a percentage: a plain
// length (frac 0), a percentage, or a calc() mixing them — `calc(100% -
// 2rem)` is frac 1 with px -32. calc() is linear in its percentages, so
// evaluating it against references 0 and 1 separates the two parts.
// hasPct reports a percentage part.
func parseLengthPct(v string, fs float32) (px, frac float32, hasPct, ok bool) {
	s := strings.TrimSpace(strings.ToLower(v))
	if !strings.Contains(s, "%") {
		px, ok = parseLength(s, fs, 0)
		return px, 0, false, ok
	}
	if strings.HasSuffix(s, "%") && !strings.Contains(s, "(") {
		f, ok := parseFloat(strings.TrimSuffix(s, "%"))
		return 0, f / 100, true, ok
	}
	// A math function is px + a fraction of the basis while it is linear
	// in its percentages (calc.go); min() / max() / … over a percentage
	// need the basis.
	return mathLengthPct(s, fs)
}

// pctInsideMathFn reports whether a percentage sits inside a min() / max()
// / clamp() argument, which makes the value nonlinear in the percentage
// basis. `calc(100% - 2 * clamp(20px, 5vw, 128px))` is linear (the clamp
// does not involve the %) and resolves like calc(100% - 2rem).
func pctInsideMathFn(v string) bool {
	if !strings.Contains(v, "%") {
		return false
	}
	low := strings.ToLower(v)
	var stack []bool // per open paren: inside a min/max/clamp
	inside := func() bool { return len(stack) > 0 && stack[len(stack)-1] }
	for i := 0; i < len(low); i++ {
		switch low[i] {
		case '(':
			j := i
			for j > 0 && (low[j-1] >= 'a' && low[j-1] <= 'z' || low[j-1] == '-') {
				j--
			}
			fn := low[j:i]
			stack = append(stack, inside() || fn == "min" || fn == "max" || fn == "clamp")
		case ')':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case '%':
			if inside() {
				return true
			}
		}
	}
	return false
}

// splitTopLevelCommas splits on commas that are not nested inside parentheses,
// so nested calc()/min()/… arguments stay intact.
func splitTopLevelCommas(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// parseNumber also accepts arithmetic whose operands are all numbers.
// A calculated line-height such as calc(1 / .75) is a multiplier, whereas
// calc(1rem + 4px) is an inherited absolute length.
func parseNumber(s string) (float32, bool) {
	s = strings.TrimSpace(s)
	if v, ok := parseFloat(s); ok {
		return v, true
	}
	if i := strings.IndexByte(s, '('); i <= 0 || !isMathFunction(s[:i]) {
		return 0, false
	}
	v, ok := evalMathValue(s, cssmath.Env{Em: -1, PctBase: -1})
	if !ok || !v.IsNumber() {
		return 0, false
	}
	return finiteCalc(v.A), true
}

// parseCSSURL extracts the target of a CSS `url(...)` value, stripping optional
// single/double quotes. Returns ok=false when v isn't a url() token.
func parseCSSURL(v string) (string, bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	i := strings.Index(low, "url(")
	if i < 0 {
		return "", false
	}
	rest := v[i+len("url("):]
	j := -1
	var quote byte
	for k := 0; k < len(rest); k++ {
		c := rest[k]
		if c == '\\' {
			k++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == ')' {
			j = k
			break
		}
	}
	if j < 0 {
		return "", false
	}
	u := strings.TrimSpace(rest[:j])
	u = strings.Trim(u, `"'`)
	if u == "" {
		return "", false
	}
	return UnescapeCSS(u), true
}

// parseFloatOr parses s as a float, returning def when empty/unparseable.
func parseFloatOr(s string, def float32) float32 {
	if v, ok := parseFloat(s); ok {
		return v
	}
	return def
}

func parseFloat(s string) (float32, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 32)
	if err != nil {
		return 0, false
	}
	return float32(v), true
}
