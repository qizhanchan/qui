package render

import (
	"image"
	"image/color"
	"testing"
)

type countingDeferred struct {
	*image.NRGBA
	decodes, ats int
}

func (c *countingDeferred) DecodeFull() image.Image { c.decodes++; return c.NRGBA }
func (c *countingDeferred) At(x, y int) color.Color { c.ats++; return c.NRGBA.At(x, y) }

// The decode cache makes its copy of a deferred image from DecodeFull and
// never samples the original through At (which would keep a full decode).
func TestScaledImageDecodesDeferredOnDemand(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	for i := range src.Pix {
		src.Pix[i] = 200
	}
	d := &countingDeferred{NRGBA: src}
	out := ScaledImage(d, 0.1)
	if out == nil || out.Bounds().Dx() > 60 {
		t.Fatalf("scaled copy %v, want about 40 px", out.Bounds())
	}
	if d.decodes != 1 || d.ats != 0 {
		t.Errorf("decodes=%d ats=%d, want one DecodeFull and no At", d.decodes, d.ats)
	}
	ScaledImage(d, 0.1)
	if d.decodes != 1 {
		t.Errorf("the cached copy was not reused (%d decodes)", d.decodes)
	}
}
