package htmlcss

import "testing"

// Tailwind v4's bg-linear-to-r writes `to right in oklab`: the direction
// must survive the interpolation method next to it, and the colors in
// between come from oklab, not sRGB (css-images-4 §3, css-color-4 §12).
func TestGradientColorInterpolationMethod(t *testing.T) {
	g, ok := parseGradient("linear-gradient(to right in oklab, rgb(255, 0, 0), rgb(0, 0, 255))")
	if !ok {
		t.Fatal("not parsed")
	}
	if g.angleDeg != 90 {
		t.Fatalf("angle %v, want 90 (to right)", g.angleDeg)
	}
	mid := g.stops[len(g.stops)/2]
	if mid.Offset != 0.5 {
		t.Fatalf("middle stop at %v", mid.Offset)
	}
	// sRGB interpolation would give (0.5, 0, 0.5); oklab is (~0.55, ~0.29, ~0.55).
	if mid.Color.G < 0.15 || mid.Color.R < 0.45 || mid.Color.B < 0.45 {
		t.Fatalf("oklab midpoint %+v", mid.Color)
	}

	// Non-legacy colors interpolate in oklab by default; legacy ones in sRGB.
	if g, _ := parseGradient("linear-gradient(90deg, oklch(0.6 0.2 30), oklch(0.6 0.2 250))"); !g.interpSet || len(g.stops) <= 2 {
		t.Fatalf("oklch stops: interp %v, %d stops", g.interpSet, len(g.stops))
	}
	if g, _ := parseGradient("linear-gradient(90deg, red, blue)"); g.interpSet || len(g.stops) != 2 {
		t.Fatalf("legacy stops: interp %v, %d stops", g.interpSet, len(g.stops))
	}
	if g, _ := parseGradient("linear-gradient(in srgb, red, blue)"); g == nil || g.interpSet || g.angleDeg != 180 {
		t.Fatalf("explicit srgb: %+v", g)
	}
	if g, _ := parseGradient("radial-gradient(circle in oklch longer hue, red, blue)"); g == nil || !g.interpSet || !g.circle {
		t.Fatalf("radial with interpolation: %+v", g)
	}
	if g, _ := parseGradient("conic-gradient(from 90deg in oklab, red, blue)"); g == nil || !g.interpSet || g.angleDeg != 90 {
		t.Fatalf("conic with interpolation: %+v", g)
	}
}
