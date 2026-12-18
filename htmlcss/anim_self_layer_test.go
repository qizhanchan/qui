package htmlcss

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Boxes whose transform animates inside a sticky box (Bilibili's bullet
// comments over a player in a sticky column) are painted straight into the
// frame, not over the content cache. They are still layers there: each is
// rasterized once, a frame of the animation is composite-only damage, and
// the frame matches a paint of the same moment without layers.
func TestSelfLayersInsideStickyBox(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><style>
@keyframes roll { 0% { transform: translateX(0) translateZ(0) } 100% { transform: translateX(var(--tx)) translateZ(0) } }
body { margin: 0; background: #fff }
.col { position: sticky; top: -2000px; width: 420px }
.player { position: relative; height: 240px; background: #223; overflow: hidden }
.wrap { position: absolute; inset: 0; overflow: hidden; contain: paint; z-index: 2 }
.dm { position: absolute; white-space: pre; will-change: transform, opacity, top, left; opacity: 0.8; color: #fff;
  font-size: 18px; text-shadow: 1px 0 1px #000, 0 1px 1px #000, 0 -1px 1px #000, -1px 0 1px #000;
  animation: roll linear 1000s forwards }
</style></head><body><div class=col><div class=player><div class=wrap>`)
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&sb, `<div id=dm%d class=dm style="--tx:-900px; left:%dpx; top:%dpx">comment number %d</div>`, i, 40+i*45, 6+i*34, i)
	}
	sb.WriteString(`</div></div><div style="height:1400px">text below the player</div></div></body></html>`)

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
	rd := RenderDoc(sb.String(), "", Options{Window: win, ViewportWidth: 500, ViewportHeight: 360, DocumentRoot: true})
	view.SetContentAuto(rd.Root)
	dm := rd.ByID["dm2"].(*El)
	step := func() { time.Sleep(20 * time.Millisecond); win.Step() }
	dm.SetAttr("data-x", "1") // built before it was attached: a restyle registers the animators
	for i := 0; i < 6; i++ {
		rd.ByID[fmt.Sprintf("dm%d", i)].(*El).SetAttr("data-x", "1")
	}
	rd.Engine.FlushPendingStyles()
	win.Invalidate()
	for i := 0; i < 5; i++ {
		step()
	}
	if dm.anim == nil || !dm.anim.layer {
		t.Fatalf("the comment is not marked as an animated layer (anim=%v)", dm.anim != nil)
	}
	if !dm.Box.CompositeLayerActive() {
		t.Fatalf("the comment inside a sticky box is not painted as a layer")
	}
	if n := dm.Box.ChildRastersForTest(); n == 0 {
		t.Fatalf("the layer keeps no bitmap of its children")
	}
	step() // a frame whose animator damage is composite-only
	if rects, all := win.ContentDirty(); all || len(rects) != 0 {
		t.Fatalf("an animation frame left content damage: all=%v %v", all, rects)
	}
	layered := r.Snapshot()

	// The same moment painted without layers. The animation runs 1000 s:
	// between the two frames the comments move a small fraction of a pixel.
	widgets.SetSelfLayersForTest(false)
	t.Cleanup(func() { widgets.SetSelfLayersForTest(true) })
	win.Invalidate()
	step()
	full := r.Snapshot()
	var big, total int
	for i := 0; i+3 < len(layered.Pix); i += 4 {
		d := 0
		for c := 0; c < 4; c++ {
			d = max(d, absInt(int(layered.Pix[i+c])-int(full.Pix[i+c])))
		}
		total++
		if d > 48 {
			big++
		}
	}
	// Whole-device-pixel snapping moves glyph edges by under a pixel.
	if big*100 > total {
		t.Fatalf("layered frame differs from a full repaint in %d of %d pixels", big, total)
	}
	// The text and its shadows are there at all (not an empty bitmap).
	dark := 0
	for i := 0; i+3 < len(layered.Pix); i += 4 {
		if layered.Pix[i] > 200 && layered.Pix[i+1] > 200 && layered.Pix[i+2] > 200 && i/4/layered.Rect.Dx() < 240 {
			dark++
		}
	}
	if dark < 200 {
		t.Fatalf("the comments' text is missing from the layered frame (%d light pixels in the player)", dark)
	}
}
