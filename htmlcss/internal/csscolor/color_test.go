package csscolor

import (
	"math"
	"testing"
)

func rgba255(t *testing.T, s string) [4]float64 {
	t.Helper()
	v, ok := ParseString(s)
	if !ok {
		t.Fatalf("%q did not parse", s)
	}
	r, g, b, a := v.Resolve(Context{CurrentColor: Color{Space: SRGB, C: [3]float64{0, 0, 1}, Alpha: 1}}).SRGBA()
	return [4]float64{math.Round(r * 255), math.Round(g * 255), math.Round(b * 255), math.Round(a*1000) / 1000}
}

func TestParseColors(t *testing.T) {
	for _, c := range []struct {
		in   string
		want [4]float64
	}{
		{"#f00", [4]float64{255, 0, 0, 1}},
		{"#00ff0080", [4]float64{0, 255, 0, 0.502}},
		{"rebeccapurple", [4]float64{102, 51, 153, 1}},
		{"rgb(255, 0, 0)", [4]float64{255, 0, 0, 1}},
		{"rgba(100%, 0%, 0%, .5)", [4]float64{255, 0, 0, 0.5}},
		{"rgb(255 0 0 / 50%)", [4]float64{255, 0, 0, 0.5}},
		{"rgb(300 -5 0)", [4]float64{255, 0, 0, 1}},
		{"rgb(none 128 0)", [4]float64{0, 128, 0, 1}},
		{"hsl(120, 100%, 50%)", [4]float64{0, 255, 0, 1}},
		{"hsl(120deg 100 50)", [4]float64{0, 255, 0, 1}},
		{"hwb(0 0% 0%)", [4]float64{255, 0, 0, 1}},
		{"lab(54.29 80.82 69.88)", [4]float64{255, 0, 0, 1}},
		{"oklch(62.8% 0.2577 29.23)", [4]float64{255, 0, 0, 1}},
		{"color(srgb 1 0 0)", [4]float64{255, 0, 0, 1}},
		{"color(display-p3 1 0 0)", [4]float64{255, 0, 0, 1}}, // clipped
		{"color-mix(in srgb, red, blue)", [4]float64{128, 0, 128, 1}},
		{"color-mix(in srgb, red 25%, blue)", [4]float64{64, 0, 191, 1}},
		{"color-mix(in srgb, red 20%, blue 20%)", [4]float64{128, 0, 128, 0.4}},
		{"color-mix(in srgb, transparent, red)", [4]float64{255, 0, 0, 0.5}},
		{"rgb(from red r g b / 50%)", [4]float64{255, 0, 0, 0.5}},
		{"rgb(from red b g r)", [4]float64{0, 0, 255, 1}},
		{"rgb(from #102030 calc(r * 2) g b)", [4]float64{32, 32, 48, 1}},
		{"hsl(from red calc(h + 120) s l)", [4]float64{0, 255, 0, 1}},
		{"currentcolor", [4]float64{0, 0, 255, 1}},
		{"color-mix(in srgb, currentcolor, red)", [4]float64{128, 0, 128, 1}},
		{"light-dark(red, blue)", [4]float64{255, 0, 0, 1}},
		{"Canvas", [4]float64{255, 255, 255, 1}},
		{"rgb(calc(255 / 2) 0 0)", [4]float64{128, 0, 0, 1}},
		{"contrast-color(navy)", [4]float64{255, 255, 255, 1}},
		{"contrast-color(yellow)", [4]float64{0, 0, 0, 1}},
		{"color-mix(red, blue)", [4]float64{140, 83, 162, 1}}, // oklab by default
	} {
		if got := rgba255(t, c.in); got != c.want {
			t.Errorf("%s = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestInvalidColors(t *testing.T) {
	for _, s := range []string{
		"rgb(255, 0 0)", "rgb(255, 0%, 0)", "rgb(none, 0, 0)", "hsl(120, 100, 50)",
		"#ff", "notacolor", "rgb(1 2)", "rgb(1 2 3 4)", "color(foo 1 2 3)",
		"color-mix(in srgb, red 0%, blue 0%)", "color-mix(in foo, red, blue)",
		"rgb(from red r g)", "hwb(0, 0%, 0%)", "lab(50 1 2 / )",
	} {
		if _, ok := ParseString(s); ok {
			t.Errorf("%q parsed, want invalid", s)
		}
	}
}
