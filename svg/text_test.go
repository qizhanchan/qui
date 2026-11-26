package svg

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// inkBox is the bounding box of pixels whose alpha passes min.
func inkBox(img *image.RGBA, keep func(a uint8) bool) image.Rectangle {
	var r image.Rectangle
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if keep(img.RGBAAt(x, y).A) {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// An inline <svg> without viewBox or size takes its viewport from CSS:
// one user unit per CSS px, percentages of the box.
func TestViewportPercentRect(t *testing.T) {
	doc, err := ParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect x="0" y="0" width="100%" height="50%" fill="red"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	doc.SetViewport(80, 40)
	img := doc.Rasterize(160, 80, qui.Color{}).(*image.RGBA)
	if got := inkBox(img, func(a uint8) bool { return a > 128 }); got != image.Rect(0, 0, 160, 40) {
		t.Fatalf("rect ink %v, want (0,0)-(160,40)", got)
	}
}

// text-anchor=middle + dominant-baseline=central center the label on
// (x, y).
func TestTextCentered(t *testing.T) {
	doc, err := ParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40"><text x="50%" y="50%" text-anchor="middle" dominant-baseline="central" font-size="20">Sign in</text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	img := doc.Rasterize(100, 40, qui.Color{}).(*image.RGBA)
	ink := inkBox(img, func(a uint8) bool { return a > 64 })
	if ink.Empty() {
		t.Fatal("text drew nothing")
	}
	if cx := (ink.Min.X + ink.Max.X) / 2; cx < 47 || cx > 53 {
		t.Errorf("ink %v not centered horizontally (cx %d)", ink, cx)
	}
	if ink.Dx() < 40 || ink.Dy() < 10 {
		t.Errorf("ink %v too small for 20px text", ink)
	}
	if cy := (ink.Min.Y + ink.Max.Y) / 2; cy < 15 || cy > 25 {
		t.Errorf("ink %v not centered vertically (cy %d)", ink, cy)
	}
}

// A luminance mask whose content is a white rect with black text cuts the
// text out of the masked shape (stripe.com's Sign in button).
func TestMaskCutsOutText(t *testing.T) {
	doc, err := ParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><defs><mask id="m"><rect width="100%" height="100%" fill="white"/><text x="50%" y="50%" dominant-baseline="central" text-anchor="middle" font-size="1em" fill="black">Sign in</text></mask></defs><rect width="100%" height="100%" fill="blue" mask="url(#m)"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	doc.SetViewport(80, 38)
	img := doc.Rasterize(80, 38, qui.Color{}).(*image.RGBA)
	if a := img.RGBAAt(2, 2).A; a != 255 {
		t.Errorf("corner alpha %d, want the rect opaque outside the text", a)
	}
	holes := inkBox(img, func(a uint8) bool { return a < 64 })
	if holes.Empty() {
		t.Fatal("mask cut nothing out")
	}
	if holes.Min.X < 10 || holes.Max.X > 70 || holes.Min.Y < 8 || holes.Max.Y > 30 {
		t.Errorf("cutout %v not around the centered label", holes)
	}
	if c := img.RGBAAt(2, 2); c.B != 255 || c.R != 0 {
		t.Errorf("corner color %v, want blue", c)
	}
}
