package render

import (
	"bytes"
	"image"
	"math"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// plainShader hides a shader's BatchShader side.
type plainShader struct{ s gfx.Shader }

func (p plainShader) ColorAt(x, y float32) gfx.Color { return p.s.ColorAt(x, y) }

// waveShader is opaque in places, translucent in others, with color
// varying along both axes.
type waveShader struct{}

func (waveShader) ColorAt(x, y float32) gfx.Color {
	a := float32(1)
	if int(x/7)%3 == 1 {
		a = 0.5 + 0.4*float32(math.Sin(float64(y/5)))
	}
	return gfx.Color{R: 0.5 + 0.5*float32(math.Sin(float64(x/11))), G: 0.5 + 0.5*float32(math.Cos(float64(y/13))), B: float32(int(x+y)%17) / 17, A: a}
}

// A shader fill samples a row at a time and looks an axis-aligned
// rectangle's coverage up instead of scan-converting it. Neither changes a
// pixel: the same fill through the per-pixel shader path, and the same
// rectangle given as a polygon the scan converter has to walk, come out
// byte for byte the same.
func TestFillPolygonBatchAndRectPathsMatch(t *testing.T) {
	bg := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 96, 80))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(i), uint8(i/3), 90, 255
		}
		return img
	}
	inv := gfx.Matrix{A: 0.5, D: 0.5, TX: 3, TY: -2}
	moved := movedShader{s: waveShader{}, inv: gfx.Matrix{A: 1, D: 1, TX: 10.25, TY: 4.5}}
	rects := [][4]float32{
		{10, 8, 70, 60},          // on pixel edges
		{10.3, 8.6, 70.2, 60.45}, // fractional edges on every side
		{-5, -5, 200, 200},       // clipped by the image
		{40.2, 30.1, 40.9, 30.8}, // inside one pixel
		{12, 20.25, 60, 20.5},    // thinner than a subscan step
	}
	for _, r := range rects {
		x0, y0, x1, y1 := r[0], r[1], r[2], r[3]
		rect := [][]gfx.Point{{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}, {X: x0, Y: y0}}}
		// The same rectangle with a vertex in the middle of its top edge:
		// not recognized as one, so scan-converted.
		poly := [][]gfx.Point{{{X: x0, Y: y0}, {X: (x0 + x1) / 2, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}, {X: x0, Y: y0}}}
		if _, _, _, _, ok := axisAlignedRect(rect); !ok {
			t.Fatalf("%v is not seen as a rectangle", r)
		}
		if _, _, _, _, ok := axisAlignedRect(poly); ok {
			t.Fatalf("the polygon form of %v is seen as a rectangle", r)
		}
		for _, aa := range []bool{true, false} {
			fill := func(subs [][]gfx.Point, sh gfx.Shader) *image.RGBA {
				img := bg()
				fillPolygon(img, img.Rect, subs, gfx.Color{}, sh, inv, gfx.FillNonZero, aa)
				return img
			}
			want := fill(poly, plainShader{moved})
			for name, got := range map[string]*image.RGBA{
				"rectangle path, batch shader":     fill(rect, moved),
				"rectangle path, per-pixel shader": fill(rect, plainShader{moved}),
				"scan conversion, batch shader":    fill(poly, moved),
			} {
				if !bytes.Equal(got.Pix, want.Pix) {
					t.Fatalf("rect %v aa=%v: %s differs from the scan-converted per-pixel fill", r, aa, name)
				}
			}
			// And a solid fill, which has its own pixel loop.
			solid := func(subs [][]gfx.Point) *image.RGBA {
				img := bg()
				fillPolygon(img, img.Rect, subs, gfx.Color{R: 0.2, G: 0.6, B: 0.9, A: 0.7}, nil, gfx.IdentityMatrix(), gfx.FillNonZero, aa)
				return img
			}
			if !bytes.Equal(solid(rect).Pix, solid(poly).Pix) {
				t.Fatalf("rect %v aa=%v: the solid rectangle path differs from scan conversion", r, aa)
			}
		}
	}
}
