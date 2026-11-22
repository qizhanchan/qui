package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// TestBackgroundAttachmentFixed (audit 05 M42): a fixed background is
// positioned in the scroller's viewport, so scrolling the page does not
// move it.
func TestBackgroundAttachmentFixed(t *testing.T) {
	res := RenderDoc(`<body><div id=tall></div></body>`,
		`body{margin:0;background:linear-gradient(#f00 0 50%,#00f 50% 100%) fixed}#tall{height:2000px}`,
		Options{Web: true, DocumentRoot: true, ViewportWidth: 100})
	sv := widgets.NewScrollView()
	sv.SetContent(res.Root, qui.Size{W: 100, H: 2000})
	win := qui.NewTestWindow(qui.Size{W: 100, H: 200})
	win.SetRoot(sv)
	sv.Measure(qui.Size{W: 100, H: 200})
	sv.Layout(qui.Rect{W: 100, H: 200})
	shot := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 100, 200))
		sv.Draw(qui.NewImageCanvas(img))
		return img
	}
	img := shot()
	if p := img.RGBAAt(10, 20); p.R < 200 || p.B > 50 {
		t.Fatalf("top of viewport = %v, want red", p)
	}
	sv.ScrollTo(1200)
	img = shot()
	if p := img.RGBAAt(10, 20); p.R < 200 || p.B > 50 {
		t.Errorf("after scrolling, top of viewport = %v, want red (fixed)", p)
	}
	if p := img.RGBAAt(10, 180); p.B < 200 || p.R > 50 {
		t.Errorf("after scrolling, bottom of viewport = %v, want blue (fixed)", p)
	}
}
