package csscolor

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// HueMethod is a <hue-interpolation-method> (css-color-4 §12.4).
type HueMethod uint8

const (
	HueShorter HueMethod = iota
	HueLonger
	HueIncreasing
	HueDecreasing
)

// mixSpec is color-mix()'s interpolation: the space, the hue method and
// the two percentages (-1 when omitted).
type mixSpec struct {
	space  Space
	hue    HueMethod
	p1, p2 float64
}

// parseColorMix parses color-mix( [in <colorspace> [<hue> hue]?]? ,
// <color> && <percentage>? , <color> && <percentage>? ) (css-color-5 §2).
func parseColorMix(c *csssyntax.ComponentValue) (*Value, bool) {
	parts := splitCommas(c.Children)
	// The interpolation method is optional (oklab), as in Chrome.
	spec := mixSpec{space: OKLab, p1: -1, p2: -1}
	if len(parts) == 3 {
		var ok bool
		if spec.space, spec.hue, ok = parseInterpolation(trimWS(parts[0])); !ok {
			return nil, false
		}
		parts = parts[1:]
	}
	if len(parts) != 2 {
		return nil, false
	}
	a, p1, ok1 := mixArg(parts[0])
	b, p2, ok2 := mixArg(parts[1])
	if !ok1 || !ok2 {
		return nil, false
	}
	spec.p1, spec.p2 = p1, p2
	if p1 >= 0 && p2 >= 0 && p1+p2 == 0 {
		return nil, false // both 0%: invalid (§2.1)
	}
	if a.Kind == Absolute && b.Kind == Absolute {
		col, ok := mixColors(spec, a.Color, b.Color)
		return abs(col), ok
	}
	return &Value{Kind: Mix, A: a, B: b, mix: spec}, true
}

// parseInterpolation parses `in <space> [<hue-method> hue]?`.
func parseInterpolation(vs []csssyntax.ComponentValue) (Space, HueMethod, bool) {
	var ids []string
	for i := range vs {
		switch vs[i].Type {
		case csssyntax.Whitespace:
		case csssyntax.Ident:
			ids = append(ids, strings.ToLower(vs[i].Value))
		default:
			return 0, 0, false
		}
	}
	if len(ids) < 2 || ids[0] != "in" {
		return 0, 0, false
	}
	s, ok := spaceNames[ids[1]]
	if !ok {
		return 0, 0, false
	}
	switch len(ids) {
	case 2:
		return s, HueShorter, true
	case 4:
		if _, polar := s.polar(); !polar || ids[3] != "hue" {
			return 0, 0, false
		}
		m, ok := map[string]HueMethod{"shorter": HueShorter, "longer": HueLonger, "increasing": HueIncreasing, "decreasing": HueDecreasing}[ids[2]]
		return s, m, ok
	}
	return 0, 0, false
}

// mixArg parses `<color> && <percentage [0,100]>?`.
func mixArg(vs []csssyntax.ComponentValue) (*Value, float64, bool) {
	var col *Value
	p := -1.0
	for i := range vs {
		t := &vs[i]
		switch {
		case t.Type == csssyntax.Whitespace:
		case t.Type == csssyntax.Percentage && p < 0:
			if t.Num < 0 || t.Num > 100 {
				return nil, 0, false
			}
			p = t.Num
		case col == nil:
			v, ok := parseOne(t)
			if !ok {
				return nil, 0, false
			}
			col = v
		default:
			return nil, 0, false
		}
	}
	return col, p, col != nil
}

// mixColors interpolates two colors (css-color-5 §2.1, css-color-4 §12):
// percentages normalized, premultiplied interpolation in the space, a
// missing component taking the other color's.
func mixColors(spec mixSpec, a, b Color) (Color, bool) {
	p1, p2 := spec.p1, spec.p2
	switch {
	case p1 < 0 && p2 < 0:
		p1, p2 = 50, 50
	case p1 < 0:
		p1 = 100 - p2
	case p2 < 0:
		p2 = 100 - p1
	}
	sum := p1 + p2
	if sum == 0 {
		return Color{}, false
	}
	alphaMul := 1.0
	if sum < 100 {
		alphaMul = sum / 100
	}
	t := p2 / sum
	x, y := a.Convert(spec.space), b.Convert(spec.space)
	hueIdx, polar := spec.space.polar()
	out := Color{Space: spec.space}
	// Missing components take the other color's value (§12.2).
	for i := 0; i < 4; i++ {
		xi, yi := comp(x, i), comp(y, i)
		switch {
		case x.None[i] && y.None[i]:
			out.None[i] = true
		case x.None[i]:
			setComp(&x, i, yi)
		case y.None[i]:
			setComp(&y, i, xi)
		}
	}
	ax, ay := x.Alpha, y.Alpha
	alpha := ax*(1-t) + ay*t
	for i := 0; i < 3; i++ {
		if out.None[i] {
			continue
		}
		if polar && i == hueIdx {
			out.C[i] = mixHue(x.C[i], y.C[i], t, spec.hue)
			continue
		}
		v := x.C[i]*ax*(1-t) + y.C[i]*ay*t
		if alpha != 0 {
			v /= alpha
		}
		out.C[i] = v
	}
	out.Alpha = alpha * alphaMul
	return out, true
}

func comp(c Color, i int) float64 {
	if i == 3 {
		return c.Alpha
	}
	return c.C[i]
}

func setComp(c *Color, i int, v float64) {
	if i == 3 {
		c.Alpha = v
	} else {
		c.C[i] = v
	}
	c.None[i] = false
}

// mixHue interpolates hue angles by method (css-color-4 §12.4).
func mixHue(h1, h2, t float64, m HueMethod) float64 {
	h1, h2 = math.Mod(h1, 360), math.Mod(h2, 360)
	if h1 < 0 {
		h1 += 360
	}
	if h2 < 0 {
		h2 += 360
	}
	d := h2 - h1
	switch m {
	case HueShorter:
		if d > 180 {
			h1 += 360
		} else if d < -180 {
			h2 += 360
		}
	case HueLonger:
		if 0 < d && d < 180 {
			h1 += 360
		} else if -180 < d && d <= 0 {
			h2 += 360
		}
	case HueIncreasing:
		if d < 0 {
			h2 += 360
		}
	case HueDecreasing:
		if d > 0 {
			h1 += 360
		}
	}
	h := h1*(1-t) + h2*t
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	return h
}

// ParseInterpolationMethod parses a <color-interpolation-method> written
// as text — "in oklab", "in oklch longer hue" — as gradients carry it.
func ParseInterpolationMethod(s string) (Space, HueMethod, bool) {
	f := strings.Fields(strings.ToLower(s))
	if len(f) < 2 || f[0] != "in" {
		return 0, 0, false
	}
	sp, ok := spaceNames[f[1]]
	if !ok {
		return 0, 0, false
	}
	switch len(f) {
	case 2:
		return sp, HueShorter, true
	case 4:
		if _, polar := sp.polar(); !polar || f[3] != "hue" {
			return 0, 0, false
		}
		m, ok := map[string]HueMethod{"shorter": HueShorter, "longer": HueLonger, "increasing": HueIncreasing, "decreasing": HueDecreasing}[f[2]]
		return sp, m, ok
	}
	return 0, 0, false
}

// Interpolate is the color a fraction t of the way from a to b,
// interpolated in space (premultiplied, css-color-4 §12) — what a
// gradient shows between two stops.
func Interpolate(space Space, hue HueMethod, a, b Color, t float64) Color {
	c, _ := mixColors(mixSpec{space: space, hue: hue, p1: (1 - t) * 100, p2: t * 100}, a, b)
	return c
}
