package htmlcss

import (
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Sticky boxes paint over the content in stacking order: BBC's sticky
// header (z-index 4000) covers the sticky nav after it (z-index 3000) that
// slides up behind it once the page scrolls.
func TestStickySiblingsPaintByZIndex(t *testing.T) {
	const doc = `<!doctype html><html><head><style>
body { margin: 0 }
header { position: sticky; top: 0; z-index: 4000; height: 60px; background: #fff }
nav { position: sticky; top: 60px; z-index: 3000; height: 70px; background: #ff0; transform: translateY(-100px) }
.c { height: 2000px; background: #ddd }
</style></head><body><header></header><nav></nav><div class=c></div></body></html>`
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	win, err := qui.NewHeadlessWindowForTest(300, 300)
	if err != nil {
		t.Skip(err)
	}
	r := qui.NewCPURenderer()
	win.SetRenderer(r)
	view := widgets.NewScrollView()
	view.FixedViewport = true
	view.OverlayBar = true
	view.PixelScroll = true
	win.SetRoot(view)
	rd := RenderDoc(doc, "", Options{Window: win, ViewportWidth: 300, ViewportHeight: 300, DocumentRoot: true})
	view.SetContentAuto(rd.Root)
	view.ScrollTo(400)
	for i := 0; i < 3; i++ {
		time.Sleep(10 * time.Millisecond)
		win.Step()
	}
	// The nav sits at 60 - 100 = -40 … 30: its bottom 30px are under the
	// header.
	img := r.Snapshot()
	scale := float32(img.Bounds().Dx()) / 300
	if c := img.RGBAAt(int(150*scale), int(10*scale)); c.B < 200 {
		t.Fatalf("pixel at y=10 is %v: the nav (z-index 3000) paints over the header (z-index 4000)", c)
	}
}
