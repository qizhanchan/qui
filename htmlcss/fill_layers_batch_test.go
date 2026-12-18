package htmlcss

import (
	"math"
	"testing"

	"github.com/qizhanchan/qui"
)

type stripeShader struct{ k float32 }

func (s stripeShader) ColorAt(x, y float32) qui.Color {
	a := float32(1)
	if int(x/s.k)%2 == 0 {
		a = 0.25 + 0.5*float32(math.Abs(math.Sin(float64(y))))
	}
	if int(y/s.k)%5 == 4 {
		a = 0
	}
	return qui.Color{R: float32(int(x)%9) / 9, G: float32(int(y)%7) / 7, B: 0.3, A: a}
}

// The background layers sampled a row at a time give exactly the colors
// they give point by point: clips, rounded corners, repeating and spaced
// tiles, blend modes.
func TestFillLayersBatchMatchesPerPixel(t *testing.T) {
	s := fillLayersShader{
		base: qui.Color{R: 0.1, G: 0.2, B: 0.3, A: 0.5},
		layers: []fillLayerPaint{
			{shader: stripeShader{3}, tile: qui.Rect{X: 2, Y: 3, W: 40, H: 30}, clip: qui.Rect{X: 0, Y: 0, W: 120, H: 90}, radius: 14},
			{shader: stripeShader{5}, tile: qui.Rect{X: 5, Y: 1, W: 16, H: 12}, stepX: 20, stepY: 15, repX: true, repY: true,
				clip: qui.Rect{X: 10, Y: 8, W: 90, H: 70}, radius: 6, blend: qui.BlendMultiply},
			{shader: stripeShader{2}, tile: qui.Rect{X: 30, Y: 20, W: 25, H: 500}, stepX: 25, repX: true, clip: qui.Rect{X: 20, Y: 15, W: 60, H: 50}},
			{shader: stripeShader{4}, tile: qui.Rect{}, clip: qui.Rect{X: 0, Y: 0, W: 120, H: 90}}, // no tile: paints nothing
		},
	}
	for _, y := range []float32{-3.5, 0.5, 4.5, 8.5, 13.25, 21.5, 44.5, 77.5, 85.5, 89.5, 93.5} {
		var pts []qui.Point
		for x := float32(-6.5); x < 130; x += 0.75 {
			pts = append(pts, qui.Point{X: x, Y: y})
		}
		want := make([]qui.Color, len(pts))
		for i, p := range pts {
			want[i] = s.ColorAt(p.X, p.Y)
		}
		got := make([]qui.Color, len(pts))
		s.ColorsAt(append([]qui.Point(nil), pts...), got)
		for i := range pts {
			if got[i] != want[i] {
				t.Fatalf("row y=%v, x=%v: batch %v, point by point %v", y, pts[i].X, got[i], want[i])
			}
		}
	}
	// Points that are not one row fall back to sampling each.
	pts := []qui.Point{{X: 12, Y: 10}, {X: 40, Y: 33}, {X: 70, Y: 60}}
	got := make([]qui.Color, len(pts))
	s.ColorsAt(append([]qui.Point(nil), pts...), got)
	for i, p := range pts {
		if w := s.ColorAt(p.X, p.Y); got[i] != w {
			t.Fatalf("scattered point %v: batch %v, single %v", p, got[i], w)
		}
	}
}
