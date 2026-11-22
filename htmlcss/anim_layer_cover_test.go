package htmlcss

import (
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// tailwindcss.com's dark-mode drag handle: a ping badge (scale + opacity,
// forever) inside a handle centred with `translate`, under an icon stacked
// above it with z-index. The badge is drawn as a layer over the content
// cache — its frames carry no content damage — and the icon, which paints
// after it, is drawn over it rather than buried in the cache under it.
func TestPingBadgeLayerUnderStackedIcon(t *testing.T) {
	const doc = `<!doctype html><html><head><style>
@keyframes ping { 75%, 100% { transform: scale(2); opacity: 0 } }
body { margin: 0; background: linear-gradient(135deg, #fde, #def) }
.wrap { position: relative; height: 300px }
.handle { position: absolute; left: 200px; top: 150px; width: 40px; height: 40px; translate: -50% -50%;
  display: flex; align-items: center; justify-content: center; border-radius: 9999px; background: #0ea5e9; z-index: 10 }
.icon { position: relative; z-index: 10; width: 24px; height: 24px; background: #fff }
.ping { position: absolute; inset: 4px; border-radius: 9999px; background: #e11; animation: ping 1000s infinite }
</style></head><body><div class=wrap><div><div id=handle class=handle><div id=icon class=icon></div><div id=ping class=ping></div></div></div>
<div style="height:200px;background:#eee"></div></div><div style="height:1200px">below</div></body></html>`

	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	win, err := qui.NewHeadlessWindowForTest(500, 360)
	if err != nil {
		t.Skip(err)
	}
	r := qui.NewCPURenderer()
	win.SetRenderer(r)
	view := widgets.NewScrollView()
	view.FixedViewport = true
	view.OverlayBar = true
	view.PixelScroll = true
	view.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
	win.SetRoot(view)
	rd := RenderDoc(doc, "", Options{Window: win, ViewportWidth: 500, ViewportHeight: 360, DocumentRoot: true})
	view.SetContentAuto(rd.Root)
	ping := rd.ByID["ping"].(*El)
	step := func() { time.Sleep(20 * time.Millisecond); win.Step() }
	ping.SetAttr("style", "color: black")
	rd.Engine.FlushPendingStyles()
	win.Invalidate()
	for i := 0; i < 4; i++ {
		step()
	}
	if !ping.Box.CompositeLayerActive() {
		t.Fatalf("the ping badge is not drawn as an animated layer (anim=%v layer=%v cached=%v)",
			ping.anim != nil, ping.anim != nil && ping.anim.layer, view.ContentCached())
	}
	step()
	if rects, all := win.ContentDirty(); all || len(rects) != 0 {
		t.Fatalf("animation frame left content damage all=%v %v", all, rects)
	}
	layered := r.Snapshot()

	view.PixelScroll = false
	win.Invalidate()
	step()
	full := r.Snapshot()
	scale := float64(full.Rect.Dx()) / 500
	// The icon's area: it paints over the badge in both. (The badge's own
	// edge may differ by a fraction of a pixel: the layer is snapped to
	// whole device pixels, as Chrome's is.)
	x0, y0, x1, y1 := int(189*scale), int(139*scale), int(211*scale), int(161*scale)
	big := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			a, b := layered.RGBAAt(x, y), full.RGBAAt(x, y)
			d := max(absInt(int(a.R)-int(b.R)), absInt(int(a.G)-int(b.G)), absInt(int(a.B)-int(b.B)))
			if d > 40 {
				big++
			}
		}
	}
	if big > 0 {
		t.Fatalf("%d pixels of the icon differ by more than 40 between the layered frame and a full repaint", big)
	}
	// The icon shows white at its centre (it paints over the badge).
	if c := layered.RGBAAt(int(200*scale), int(150*scale)); c.R < 240 || c.G < 240 || c.B < 240 {
		t.Fatalf("icon centre is %v, want white over the badge", c)
	}
}
