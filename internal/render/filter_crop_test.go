package render

import (
	"image"
	"image/color"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// A filtered layer painted under a small clip renders only around the clip
// (filterLayerCrop), and the pixels inside the clip are the ones a paint of
// the whole layer produces — for a full-resolution blur, for blurs that run
// at half and at quarter resolution, and for a drop shadow.
func TestFilterLayerPartialRepaintMatchesFull(t *testing.T) {
	const w, h = 640, 400
	scene := func(c gfx.Canvas, f gfx.ImageFilter) {
		c.FillRect(gfx.Rect{W: w, H: h}, gfx.Color{R: 1, G: 1, B: 1, A: 1})
		layer := gfx.Rect{X: 13, Y: 7, W: 601, H: 371}
		d := c.SaveLayer(layer, gfx.Paint{ImageFilter: f})
		for i := 0; i < 40; i++ {
			x, y := float32(13+(i*37)%560), float32(7+(i*53)%330)
			c.FillRect(gfx.Rect{X: x, Y: y, W: 41, H: 29}, gfx.Color{R: float32(i%5) / 4, G: float32(i%3) / 2, B: float32(i%7) / 6, A: 1})
		}
		c.RestoreTo(d)
	}
	filters := map[string]gfx.ImageFilter{
		"blur r=3":    gfx.BlurImageFilter{Radius: 3},
		"blur r=8":    gfx.BlurImageFilter{Radius: 8},
		"blur r=30":   gfx.BlurImageFilter{Radius: 30},
		"drop shadow": gfx.DropShadowImageFilter{Offset: gfx.Point{X: 5, Y: 9}, Blur: 4, Color: gfx.Color{A: 0.8}},
	}
	clips := []gfx.Rect{{X: 300, Y: 190, W: 37, H: 11}, {X: 0, Y: 360, W: 640, H: 6}, {X: 590, Y: 3, W: 50, H: 40}, {X: 101, Y: 77, W: 3, H: 200}}
	for name, f := range filters {
		full := image.NewRGBA(image.Rect(0, 0, w, h))
		scene(NewImageCanvas(full), f)
		for _, clip := range clips {
			// The frame before the repaint is the full render with the clip's
			// pixels wiped: the repaint must put the same pixels back.
			part := image.NewRGBA(full.Rect)
			copy(part.Pix, full.Pix)
			cr := rectToPixelRectOut(clip)
			for y := cr.Min.Y; y < cr.Max.Y; y++ {
				for x := cr.Min.X; x < cr.Max.X; x++ {
					part.SetRGBA(x, y, color.RGBA{})
				}
			}
			c := NewImageCanvas(part)
			d := c.Save()
			c.ClipRect(clip)
			scene(c, f)
			c.RestoreTo(d)
			for i := range full.Pix {
				if full.Pix[i] != part.Pix[i] {
					p := i / 4
					t.Fatalf("%s, clip %v: pixel (%d,%d) differs from the full render: %v vs %v",
						name, clip, p%w, p/w, part.Pix[p*4:p*4+4], full.Pix[p*4:p*4+4])
				}
			}
		}
	}
}

// The crop is what the clip needs, not the layer.
func TestFilterLayerCropIsSmall(t *testing.T) {
	full := gfx.Rect{X: 0, Y: 100, W: 2560, H: 982}
	clip := gfx.Rect{X: 0, Y: 1000, W: 2560, H: 10}
	got := filterLayerCrop(full, clip, gfx.BlurImageFilter{Radius: 30})
	if got.H > 300 || got.W != 2560 {
		t.Fatalf("crop %v for a 10 px strip of a %v layer", got, full)
	}
	if all := filterLayerCrop(full, full, gfx.BlurImageFilter{Radius: 30}); all != full {
		t.Fatalf("a clip over the whole layer changed it: %v", all)
	}
}
