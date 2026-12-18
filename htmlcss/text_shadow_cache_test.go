package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Blurred text-shadow passes are kept as bitmaps: a repaint draws the same
// pixels as painting the shadows anew, and makes no new bitmap while the
// text stays the same.
func TestBlurredTextShadowKeptAcrossRepaints(t *testing.T) {
	const doc = `<!doctype html><html><head><style>
body { margin: 0; background: #456 }
p { margin: 7px 11px; font-size: 19px; color: #fff }
.a { text-shadow: 1px 0 1px #000, 0 1px 1px #000, 0 -1px 1px #000, -1px 0 1px #000 }
.b { text-shadow: 3px 4px 6px rgba(255,0,0,.8) }
.c { text-shadow: 2px 2px 0 #000 }
</style></head><body><p class=a id=a>Never gonna give you up</p><p class=b>a soft red shadow, wrapped over more than one line of this narrow page</p>
<p class=c>a hard shadow</p></body></html>`
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	render := func(kept bool) (*qui.Window, *qui.CPURenderer, *El) {
		widgets.SetTextShadowCacheForTest(kept)
		win, err := qui.NewHeadlessWindowForTest(300, 220)
		if err != nil {
			t.Skip(err)
		}
		r := qui.NewCPURenderer()
		win.SetRenderer(r)
		rd := RenderDoc(doc, "", Options{Window: win, ViewportWidth: 300, ViewportHeight: 220, DocumentRoot: true})
		win.SetRoot(rd.Root)
		win.Invalidate()
		win.Step()
		win.Step()
		return win, r, rd.ByID["a"].(*El)
	}
	t.Cleanup(func() { widgets.SetTextShadowCacheForTest(true) })
	_, plainR, _ := render(false)
	plain := plainR.Snapshot()
	win, keptR, _ := render(true)
	kept := keptR.Snapshot()
	diff := 0
	for i := range plain.Pix {
		// Each pass goes through an 8-bit bitmap once more than a fresh
		// paint: a level of rounding per pass, four passes stacked.
		if d := int(plain.Pix[i]) - int(kept.Pix[i]); d > 4 || d < -4 {
			if diff < 12 {
				p := i / 4
				t.Logf("pixel (%d,%d) ch %d: fresh %d kept %d", p%plain.Rect.Dx(), p/plain.Rect.Dx(), i%4, plain.Pix[i], kept.Pix[i])
			}
			diff++
		}
	}
	if diff > 0 {
		t.Fatalf("%d channel values differ between kept and freshly painted shadows", diff)
	}
	made := widgets.TextShadowRastersMadeForTest()
	if made == 0 {
		t.Fatal("no shadow pass was kept")
	}
	for i := 0; i < 3; i++ {
		win.Invalidate()
		win.Step()
	}
	if now := widgets.TextShadowRastersMadeForTest(); now != made {
		t.Fatalf("repaints of unchanged text made %d new shadow bitmaps", now-made)
	}
	again := keptR.Snapshot()
	for i := range kept.Pix {
		if kept.Pix[i] != again.Pix[i] {
			t.Fatal("a repaint from the kept shadows changed the frame")
		}
	}
}
