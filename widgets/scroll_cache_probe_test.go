package widgets

import (
	"bytes"
	"image"
	"testing"

	. "github.com/qizhanchan/qui"
)

// backdropCanvas records BackdropFilter calls.
type backdropCanvas struct {
	Canvas
	calls int
}

func (c *backdropCanvas) BackdropFilter(Rect, *Path, ImageFilter) { c.calls++ }
func (c *backdropCanvas) ClipBounds() Rect                        { return Rect{W: 1, H: 1} }
func (c *backdropCanvas) ClipBoundsLogical() Rect                 { return Rect{W: 2, H: 2} }

// The probe wrappers around a recording canvas (content tiles, retained
// and cross-thread layers) must forward the optional canvas capabilities:
// an embedded Canvas interface hides them, and backdrop-filter silently
// stopped painting in page windows.
func TestProbeCanvasesForwardCapabilities(t *testing.T) {
	inner := &backdropCanvas{}
	for name, c := range map[string]Canvas{
		"gpu":         gpuProbeCanvas{Canvas: inner},
		"retained":    retainedProbeCanvas{Canvas: inner},
		"crossThread": crossThreadProbeCanvas{Canvas: inner},
	} {
		bf, ok := c.(BackdropFilterCanvas)
		if !ok {
			t.Fatalf("%s probe hides BackdropFilterCanvas", name)
		}
		before := inner.calls
		bf.BackdropFilter(Rect{}, nil, nil)
		if inner.calls != before+1 {
			t.Errorf("%s probe did not forward BackdropFilter", name)
		}
		ca, ok := c.(ClipAware)
		if !ok {
			t.Fatalf("%s probe hides ClipAware", name)
		}
		if ca.ClipBounds().W != 1 || ca.ClipBoundsLogical().W != 2 {
			t.Errorf("%s probe clip bounds not forwarded", name)
		}
	}
}

// Text drawn through a probe wrapper must land where it lands on the bare
// canvas: the probes hid the canvas's baseline-anchored shaped-line route,
// and CSS text whose line-height is smaller than its glyph box (stripe.com's
// nav, 20px/12px) fell back to a placement ~3px higher in page windows.
func TestProbeCanvasesKeepCSSTextBaseline(t *testing.T) {
	draw := func(wrap func(Canvas) Canvas) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 120, 40))
		c := wrap(NewImageCanvas(img))
		font := Font{Size: 20}
		opts := TextLayoutOptions{LineHeightScale: 0.6, CSSBaseline: true}
		DrawTextBlock(c, "Products", Rect{X: 4, Y: 14, W: 110, H: 12}, Color{A: 255}, font, opts)
		return img
	}
	want := draw(func(c Canvas) Canvas { return c })
	for name, wrap := range map[string]func(Canvas) Canvas{
		"gpu":         func(c Canvas) Canvas { return gpuProbeCanvas{Canvas: c} },
		"retained":    func(c Canvas) Canvas { return retainedProbeCanvas{Canvas: c} },
		"crossThread": func(c Canvas) Canvas { return crossThreadProbeCanvas{Canvas: c} },
	} {
		if got := draw(wrap); !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s probe moved the text: ink top %d, want %d", name, inkTop(got), inkTop(want))
		}
	}
}

func inkTop(img *image.RGBA) int {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y).A > 0 {
				return y
			}
		}
	}
	return -1
}
