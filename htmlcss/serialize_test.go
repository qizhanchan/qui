package htmlcss

import "testing"

func TestSerializeSpecified(t *testing.T) {
	for _, c := range []struct{ prop, in, want string }{
		{"background-image", "linear-gradient(in srgb to right bottom, red, blue)", "linear-gradient(to right bottom, red, blue)"},
		{"background-image", "linear-gradient(to bottom, red, blue)", "linear-gradient(red, blue)"},
		{"background-image", "radial-gradient(in lch shorter hue ellipse 50% 40em, red, blue)", "radial-gradient(50% 40em in lch, red, blue)"},
		{"background-image", "conic-gradient(in xyz at left 10px top 50em, color(srgb 1 0 0), blue)", "conic-gradient(at left 10px top 50em in xyz-d65, color(srgb 1 0 0), blue)"},
		{"background-image", "conic-gradient(in oklab, color(srgb 1 0 0), blue)", "conic-gradient(color(srgb 1 0 0), blue)"},
		{"color", "#FF0000", "rgb(255, 0, 0)"},
		{"color", "rgb(from red r g b)", "rgb(from red r g b)"},
		{"color", "red", "red"},
		{"margin", "1.50em  2PX", "1.5em 2px"},
		{"content", "attr( |bar )", "attr( |bar )"},
	} {
		if got := SerializeSpecified(c.prop, c.in); got != c.want {
			t.Errorf("%s: %q → %q, want %q", c.prop, c.in, got, c.want)
		}
	}
}
