package svg

import (
	"math"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
	"golang.org/x/image/colornames"
)

// Paint is a validated fill or stroke value (none, a color, currentColor,
// context-fill / context-stroke, url(#id) [fallback]). The zero Paint is
// "not set".
type Paint struct{ value string }

// ParsePaint validates an SVG fill or stroke value.
func ParsePaint(value string) (Paint, error) {
	value = strings.TrimSpace(value)
	if _, ok := parsePaintValue(value); !ok {
		return Paint{}, errBadValue
	}
	return Paint{value: value}, nil
}

type valueError struct{}

func (valueError) Error() string { return "svg: invalid value" }

var errBadValue error = valueError{}

// color is straight sRGB in [0,1].
type color = vraster.Color

// parseColor parses a CSS color (CSS Color 4 sRGB forms); currentColor
// is the caller's.
func parseColor(s string) (color, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return color{}, false
	}
	if s[0] == '#' {
		return parseHex(s[1:])
	}
	low := strings.ToLower(s)
	if low == "transparent" {
		return color{}, true
	}
	if open := strings.IndexByte(low, '('); open > 0 && strings.HasSuffix(low, ")") {
		fn := strings.TrimSpace(low[:open])
		args := low[open+1 : len(low)-1]
		switch fn {
		case "rgb", "rgba":
			return parseRGBFunc(args)
		case "hsl", "hsla":
			return parseHSLFunc(args)
		}
		return color{}, false
	}
	if c, ok := colornames.Map[low]; ok {
		return color{R: float32(c.R) / 255, G: float32(c.G) / 255, B: float32(c.B) / 255, A: 1}, true
	}
	return color{}, false
}

func parseHex(h string) (color, bool) {
	nib := func(b byte) (int, bool) {
		switch {
		case b >= '0' && b <= '9':
			return int(b - '0'), true
		case b >= 'a' && b <= 'f':
			return int(b-'a') + 10, true
		case b >= 'A' && b <= 'F':
			return int(b-'A') + 10, true
		}
		return 0, false
	}
	var v [4]int
	v[3] = 255
	switch len(h) {
	case 3, 4:
		for i := 0; i < len(h); i++ {
			n, ok := nib(h[i])
			if !ok {
				return color{}, false
			}
			v[i] = n * 17
		}
	case 6, 8:
		for i := 0; i < len(h); i += 2 {
			a, ok1 := nib(h[i])
			b, ok2 := nib(h[i+1])
			if !ok1 || !ok2 {
				return color{}, false
			}
			v[i/2] = a*16 + b
		}
	default:
		return color{}, false
	}
	return color{R: float32(v[0]) / 255, G: float32(v[1]) / 255, B: float32(v[2]) / 255, A: float32(v[3]) / 255}, true
}

// colorArgs splits rgb()/hsl() arguments: legacy commas or the space
// syntax with an optional "/ alpha".
func colorArgs(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
			if parts[i] == "" {
				return nil, false
			}
		}
		return parts, len(parts) == 3 || len(parts) == 4
	}
	var alpha string
	if i := strings.IndexByte(s, '/'); i >= 0 {
		alpha = strings.TrimSpace(s[i+1:])
		s = s[:i]
	}
	parts := strings.Fields(s)
	if len(parts) != 3 {
		return nil, false
	}
	if alpha != "" {
		parts = append(parts, alpha)
	}
	return parts, true
}

func parseAlpha(s string) (float32, bool) {
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(s[:len(s)-1], 64)
		return clamp01(float32(v / 100)), err == nil
	}
	v, err := strconv.ParseFloat(s, 64)
	return clamp01(float32(v)), err == nil
}

func parseRGBFunc(args string) (color, bool) {
	parts, ok := colorArgs(args)
	if !ok {
		return color{}, false
	}
	// The legacy comma syntax takes all numbers or all percentages.
	if strings.Contains(args, ",") {
		pct := strings.HasSuffix(parts[0], "%")
		for i := 1; i < 3; i++ {
			if strings.HasSuffix(parts[i], "%") != pct {
				return color{}, false
			}
		}
	}
	var c [3]float32
	for i := 0; i < 3; i++ {
		p := parts[i]
		if strings.HasSuffix(p, "%") {
			v, err := strconv.ParseFloat(p[:len(p)-1], 64)
			if err != nil {
				return color{}, false
			}
			c[i] = clamp01(float32(v / 100))
		} else {
			v, err := strconv.ParseFloat(p, 64)
			if err != nil {
				return color{}, false
			}
			c[i] = clamp01(float32(math.Round(v) / 255))
		}
	}
	a := float32(1)
	if len(parts) == 4 {
		if a, ok = parseAlpha(parts[3]); !ok {
			return color{}, false
		}
	}
	return color{R: c[0], G: c[1], B: c[2], A: a}, true
}

func parseHSLFunc(args string) (color, bool) {
	parts, ok := colorArgs(args)
	if !ok {
		return color{}, false
	}
	hs := strings.TrimSuffix(parts[0], "deg")
	h, err := strconv.ParseFloat(hs, 64)
	if err != nil {
		return color{}, false
	}
	pct := func(s string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return math.Max(0, math.Min(100, v)) / 100, err == nil
	}
	sat, ok1 := pct(parts[1])
	l, ok2 := pct(parts[2])
	if !ok1 || !ok2 {
		return color{}, false
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	f := func(n float64) float32 {
		k := math.Mod(n+h/30, 12)
		a := sat * math.Min(l, 1-l)
		return float32(l - a*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1)))
	}
	a := float32(1)
	if len(parts) == 4 {
		if a, ok = parseAlpha(parts[3]); !ok {
			return color{}, false
		}
	}
	return color{R: f(0), G: f(8), B: f(4), A: a}, true
}

func clamp01(v float32) float32 {
	if v < 0 || v != v {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// paintKind is a fill/stroke value's form.
type paintKind uint8

const (
	paintNone paintKind = iota
	paintColor
	paintCurrentColor
	paintURL
	paintContextFill
	paintContextStroke
)

// paintSpec is a parsed fill/stroke value.
type paintSpec struct {
	kind     paintKind
	color    color
	url      string     // fragment id for paintURL
	fallback *paintSpec // after url(): none, a color or currentColor
}

func parsePaintValue(s string) (paintSpec, bool) {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	switch low {
	case "none":
		return paintSpec{kind: paintNone}, true
	case "currentcolor":
		return paintSpec{kind: paintCurrentColor}, true
	case "context-fill":
		return paintSpec{kind: paintContextFill}, true
	case "context-stroke":
		return paintSpec{kind: paintContextStroke}, true
	}
	if strings.HasPrefix(low, "url(") {
		end := strings.IndexByte(s, ')')
		if end < 0 {
			return paintSpec{}, false
		}
		id, ok := urlFragment(s[:end+1])
		if !ok {
			return paintSpec{}, false
		}
		p := paintSpec{kind: paintURL, url: id}
		if rest := strings.TrimSpace(s[end+1:]); rest != "" {
			fb, ok := parsePaintValue(rest)
			if !ok || fb.kind == paintURL {
				return paintSpec{}, false
			}
			p.fallback = &fb
		}
		return p, true
	}
	if c, ok := parseColor(s); ok {
		return paintSpec{kind: paintColor, color: c}, true
	}
	return paintSpec{}, false
}

// urlFragment reads url(#id) / url("#id"); an external URL gives the
// fragment of it too ("file.svg#id" → id) with ok only for local refs.
func urlFragment(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(strings.ToLower(s), "url(") || !strings.HasSuffix(s, ")") {
		return "", false
	}
	in := strings.TrimSpace(s[4 : len(s)-1])
	if len(in) >= 2 && (in[0] == '"' || in[0] == '\'') && in[len(in)-1] == in[0] {
		in = in[1 : len(in)-1]
	}
	if !strings.HasPrefix(in, "#") {
		return "", false
	}
	return in[1:], len(in) > 1
}

// hrefFragment reads an href that names an element of this document.
func hrefFragment(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") && len(s) > 1 {
		return s[1:], true
	}
	return "", false
}

// unit of a length.
type unit uint8

const (
	uNone unit = iota // user units (px)
	uPx
	uEm
	uEx
	uPercent
	uIn
	uCm
	uMm
	uPt
	uPc
	uQ
	uVw
	uVh
	uVmin
	uVmax
	uRem
	uCh
	uIc
	uLh
	uRlh
	uCap
	uVi
	uVb
)

// length is a CSS length or percentage.
type length struct {
	v float64
	u unit
}

var unitNames = map[string]unit{"": uNone, "px": uPx, "em": uEm, "ex": uEx, "%": uPercent, "in": uIn, "cm": uCm,
	"mm": uMm, "pt": uPt, "pc": uPc, "q": uQ, "vw": uVw, "vh": uVh, "vmin": uVmin, "vmax": uVmax, "rem": uRem, "ch": uCh,
	"ic": uIc, "lh": uLh, "rlh": uRlh, "cap": uCap, "vi": uVi, "vb": uVb}

// parseLength parses "<number><unit>?".
func parseLength(s string) (length, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return length{}, false
	}
	i := numberPrefix(s)
	if i == 0 {
		return length{}, false
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return length{}, false
	}
	u, ok := unitNames[strings.ToLower(s[i:])]
	if !ok {
		return length{}, false
	}
	return length{v, u}, true
}

// numberPrefix is the length of the CSS number at the start of s.
func numberPrefix(s string) int {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	return i
}

func parseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if i := numberPrefix(s); i == 0 || i != len(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsInf(v, 0)
}

// parseNumberOrPercent parses "0.5" or "50%" to a fraction.
func parseNumberOrPercent(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "%") {
		v, ok := parseNumber(s[:len(s)-1])
		return v / 100, ok
	}
	return parseNumber(s)
}

// lengthCtx resolves relative lengths.
type lengthCtx struct {
	// font measures ex, ch, ic, cap and lh (nil: fractions of fontSize).
	font       *cstyle
	fontSize   float64
	vw, vh     float64 // the nearest viewport, for percentages
	rootFont   float64
	winW, winH float64 // the outermost viewport, for vw/vh
}

type axis uint8

const (
	axisX axis = iota
	axisY
	axisDiag
)

func (c *lengthCtx) resolve(l length, ax axis) float64 {
	switch l.u {
	case uNone, uPx:
		return l.v
	case uEm:
		return l.v * c.fontSize
	case uEx, uCh, uIc, uCap, uLh:
		return l.v * fontUnit(c.font, c.fontSize, l.u)
	case uRlh:
		return l.v * c.rootFont * 1.2
	case uRem:
		return l.v * c.rootFont
	case uIn:
		return l.v * 96
	case uCm:
		return l.v * 96 / 2.54
	case uMm:
		return l.v * 96 / 25.4
	case uQ:
		return l.v * 96 / 101.6
	case uPt:
		return l.v * 4 / 3
	case uPc:
		return l.v * 16
	case uVw, uVi:
		return l.v * c.winW / 100
	case uVh, uVb:
		return l.v * c.winH / 100
	case uVmin:
		return l.v * math.Min(c.winW, c.winH) / 100
	case uVmax:
		return l.v * math.Max(c.winW, c.winH) / 100
	case uPercent:
		switch ax {
		case axisX:
			return l.v * c.vw / 100
		case axisY:
			return l.v * c.vh / 100
		}
		return l.v * math.Sqrt((c.vw*c.vw+c.vh*c.vh)/2) / 100
	}
	return l.v
}

// splitList splits a whitespace/comma separated list.
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
}

// parseNumberList parses an SVG number list ("1,2 3"), stopping at the
// first error (and reporting it).
func parseNumbers(s string) ([]float64, bool) {
	var out []float64
	i := 0
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == ',' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) {
			return out, true
		}
		n := numberPrefix(s[i:])
		if n == 0 {
			return out, false
		}
		v, err := strconv.ParseFloat(s[i:i+n], 64)
		if err != nil {
			return out, false
		}
		out = append(out, v)
		i += n
	}
}
