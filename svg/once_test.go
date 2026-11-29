package svg

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// Document.Once draws the same pixels as the document itself, through a
// pooled bitmap and a reused rasterizer, and leaves no raster on the
// document.
func TestOnceDrawsTheSameAndKeepsNothing(t *testing.T) {
	doc := MustParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="200px" height="100px" viewBox="0 0 320 180">
<g transform="translate(0,180) scale(0.1,-0.1)" fill="#000" stroke="none">
<path d="M0 905 l0 -895 600 0 600 0 0 28 c0 15 -14 65 -31 112 -17 47 -35 101 -41 120 -5 19 -18 44 -29 56 -27 29 -24 64 15 141 l-32 64 23 115 0 1154 -1105 0 0 -895z"/>
</g></svg>`))
	draw := func(src qui.VectorSource) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 420, 220))
		qui.NewImageCanvas(img).DrawVector(src, qui.Rect{X: 10, Y: 10, W: 400, H: 200}, qui.Color{})
		return img
	}
	want := draw(doc)
	cached := len(doc.cache)
	if cached == 0 {
		t.Fatal("the plain document should keep its raster (the test's premise)")
	}
	other := MustParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`))
	for i := 0; i < 3; i++ {
		got := draw(doc.Once())
		for j := range want.Pix {
			if want.Pix[j] != got.Pix[j] {
				t.Fatalf("draw %d: byte %d = %d, want %d", i, j, got.Pix[j], want.Pix[j])
			}
		}
		draw(other.Once()) // another picture through the same pooled rasterizer
	}
	if len(doc.cache) != cached || len(other.cache) != 0 {
		t.Errorf("rasters kept: %d on the document (was %d), %d on the one only drawn once", len(doc.cache), cached, len(other.cache))
	}
}
