package render

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

type rrectSpec struct {
	bounds gfx.Rect
	r      [4]float32
}

func (s rrectSpec) path() *gfx.Path {
	return gfx.NewPath().AddRRectCorners(s.bounds, s.r[0], s.r[1], s.r[2], s.r[3])
}

// TestClipRoundRectIsPerDrawAAClip checks ClipRoundRect against the
// definition of an AA clip (Skia's): every draw lands as
// lerp(before, after, coverage), coverage being the product of the nested
// clip shapes' coverages; a layer's content is unclipped and its
// composite is the clipped draw.
func TestClipRoundRectIsPerDrawAAClip(t *testing.T) {
	type op func(c imageCanvas)
	fill := func(r gfx.Rect, col gfx.Color) op { return func(c imageCanvas) { c.FillRect(r, col) } }
	white, red50 := gfx.Color{R: 1, G: 1, B: 1, A: 1}, gfx.Color{R: 1, A: 0.5}
	green40 := gfx.Color{G: 1, A: 0.4}

	cases := []struct {
		name   string
		scale  float32
		clips  []rrectSpec
		outer  gfx.Rect // a partial repaint's clip; zero = none
		ops    []op
		layerA float32 // >0: draw ops inside a SaveLayer with this alpha
	}{
		{name: "uniform 2x", scale: 2, clips: []rrectSpec{{gfx.Rect{X: 10, Y: 8, W: 120, H: 70}, [4]float32{8, 8, 8, 8}}},
			ops: []op{fill(gfx.Rect{W: 200, H: 150}, white), fill(gfx.Rect{X: 5, Y: 28, W: 60, H: 200}, red50)}},
		{name: "per-corner 1x, overlapping translucent", scale: 1, clips: []rrectSpec{{gfx.Rect{X: 5, Y: 6, W: 150, H: 90}, [4]float32{0, 12, 4, 20}}},
			ops: []op{fill(gfx.Rect{W: 300, H: 200}, red50), fill(gfx.Rect{W: 300, H: 200}, green40)}},
		{name: "fractional edges", scale: 1, clips: []rrectSpec{{gfx.Rect{X: 5.5, Y: 6.25, W: 140.5, H: 80.4}, [4]float32{10, 10, 10, 10}}},
			ops: []op{fill(gfx.Rect{W: 300, H: 200}, white), fill(gfx.Rect{X: 0, Y: 30, W: 300, H: 20}, red50)}},
		{name: "fractional 2x", scale: 2, clips: []rrectSpec{{gfx.Rect{X: 3.3, Y: 4.7, W: 100.1, H: 60.6}, [4]float32{6, 9, 6, 9}}},
			ops: []op{fill(gfx.Rect{W: 300, H: 200}, white)}},
		{name: "partial repaint", scale: 2, clips: []rrectSpec{{gfx.Rect{X: 10, Y: 8, W: 120, H: 70}, [4]float32{12, 12, 12, 12}}},
			outer: gfx.Rect{W: 40, H: 30}, ops: []op{fill(gfx.Rect{W: 200, H: 150}, white)}},
		{name: "pill", scale: 1, clips: []rrectSpec{{gfx.Rect{X: 10, Y: 10, W: 100, H: 30}, [4]float32{15, 15, 15, 15}}},
			ops: []op{fill(gfx.Rect{W: 300, H: 200}, white)}},
		{name: "clear is clipped too", scale: 2, clips: []rrectSpec{{gfx.Rect{X: 10, Y: 8, W: 120, H: 70}, [4]float32{10, 10, 10, 10}}},
			ops: []op{func(c imageCanvas) { c.ClearRect(gfx.Rect{W: 200, H: 150}) }}},
		{name: "nested", scale: 2, clips: []rrectSpec{
			{gfx.Rect{X: 10, Y: 8, W: 120, H: 70}, [4]float32{10, 10, 10, 10}},
			{gfx.Rect{X: 4, Y: 20, W: 80, H: 70}, [4]float32{14, 6, 14, 6}},
		}, ops: []op{fill(gfx.Rect{W: 200, H: 150}, white), fill(gfx.Rect{X: 0, Y: 0, W: 50, H: 150}, red50)}},
		{name: "layer inside", scale: 2, layerA: 0.6, clips: []rrectSpec{{gfx.Rect{X: 10, Y: 8, W: 120, H: 70}, [4]float32{10, 10, 10, 10}}},
			ops: []op{fill(gfx.Rect{W: 200, H: 150}, white), fill(gfx.Rect{X: 0, Y: 20, W: 60, H: 150}, red50)}},
	}
	bg := gfx.Color{R: 0.2, G: 0.4, B: 0.9, A: 1}
	size := image.Rect(0, 0, 340, 220)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Under test.
			got := image.NewRGBA(size)
			{
				c := NewImageCanvasForTest(got)
				c.FillRect(gfx.Rect{W: 340, H: 220}, bg)
				base := c.Save()
				c.Scale(tc.scale, tc.scale)
				if !tc.outer.IsEmpty() {
					c.ClipRect(tc.outer)
				}
				for _, s := range tc.clips {
					c.Save()
					c.ClipRoundRect(s.path(), s.bounds, s.r, s.r)
				}
				if tc.layerA > 0 {
					c.SaveLayer(gfx.Rect{W: 340, H: 220}, gfx.Paint{Alpha: tc.layerA})
				}
				for _, o := range tc.ops {
					o(c)
				}
				c.RestoreTo(base)
				c.Backend.End()
			}
			// Reference: rect clips only, each draw lerped by the coverage.
			want := image.NewRGBA(size)
			{
				c := NewImageCanvasForTest(want)
				c.FillRect(gfx.Rect{W: 340, H: 220}, bg)
				c.Backend.End()
				m := gfx.ScaleMatrix(tc.scale, tc.scale)
				cov := image.NewAlpha(size)
				for i := range cov.Pix {
					cov.Pix[i] = 255
				}
				for _, s := range tc.clips {
					subs := s.path().Flatten(func(p gfx.Point) gfx.Point { return m.TransformPoint(p) })
					mk := rasterizePathToAlpha(subs, size)
					for i := range cov.Pix {
						cov.Pix[i] = uint8((uint32(cov.Pix[i])*uint32(mk.Pix[i]) + 127) / 255)
					}
				}
				clipped := func(draw func(c imageCanvas)) {
					before := image.NewRGBA(size)
					copy(before.Pix, want.Pix)
					c := NewImageCanvasForTest(want)
					c.Scale(tc.scale, tc.scale)
					if !tc.outer.IsEmpty() {
						c.ClipRect(tc.outer)
					}
					for _, s := range tc.clips {
						c.ClipRect(s.bounds)
					}
					draw(c)
					c.Backend.End()
					blendBackRect(want, before, cov, size)
				}
				if tc.layerA > 0 {
					clipped(func(c imageCanvas) {
						d := c.SaveLayer(gfx.Rect{W: 340, H: 220}, gfx.Paint{Alpha: tc.layerA})
						for _, o := range tc.ops {
							o(c)
						}
						c.RestoreTo(d)
					})
				} else {
					for _, o := range tc.ops {
						clipped(o)
					}
				}
			}
			worst, at := 0, 0
			for i := range want.Pix {
				d := int(want.Pix[i]) - int(got.Pix[i])
				if d < 0 {
					d = -d
				}
				if d > worst {
					worst, at = d, i
				}
			}
			if worst > 1 {
				x, y := (at/4)%size.Dx(), (at/4)/size.Dx()
				t.Fatalf("max channel difference %d at (%d,%d): want %v got %v", worst, x, y,
					want.Pix[at&^3:at&^3+4], got.Pix[at&^3:at&^3+4])
			}
		})
	}
}

// Draws that miss the corner patches must not touch the AA machinery.
func TestAAClipInteriorDrawIsFree(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	c := NewImageCanvasForTest(img)
	s := rrectSpec{gfx.Rect{X: 10, Y: 10, W: 300, H: 200}, [4]float32{8, 8, 8, 8}}
	c.Save()
	c.ClipRoundRect(s.path(), s.bounds, s.r, s.r)
	b := c.Backend.(*CPUBackend)
	if b.aa == nil || len(b.aa.Patches) != 4 {
		t.Fatalf("want 4 corner patches, got %+v", b.aa)
	}
	if g := b.aaBegin(image.Rect(50, 50, 200, 150)); g != nil {
		t.Fatal("interior draw reached a patch")
	}
	c.Restore()
	if b.aa != nil {
		t.Fatal("restore left the AA clip on the backend")
	}
}
