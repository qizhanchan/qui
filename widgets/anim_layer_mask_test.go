package widgets

import (
	"image"
	"testing"

	. "github.com/qizhanchan/qui"
)

// On a 2× display a compositor mask's bitmap has one pixel per CSS pixel:
// the compositor stretches it over the device rectangle. Its coverage is
// the same picture — here the left half of the box.
func TestCompositorMaskBitmapAtCSSScale(t *testing.T) {
	b := NewBox(FlowLayout{})
	b.Layout(Rect{W: 100, H: 50})
	b.Mask = func(c Canvas, r Rect) {
		c.FillRect(Rect{X: r.X, Y: r.Y, W: r.W / 2, H: r.H}, Color{A: 1})
	}
	gm := &gpuMask{box: b, rect: image.Rect(0, 0, 200, 100), toBitmap: ScaleMatrix(2, 2)}
	b.maskCompState()
	gm.render()
	if gm.img == nil {
		t.Fatal("no bitmap")
	}
	if got := gm.img.Rect; got.Dx() != 100 || got.Dy() != 50 {
		t.Fatalf("bitmap %v, want 100×50 (CSS pixels)", got)
	}
	if a, z := gm.img.AlphaAt(20, 25).A, gm.img.AlphaAt(80, 25).A; a < 250 || z > 5 {
		t.Fatalf("coverage left %d right %d, want the left half covered", a, z)
	}
}
