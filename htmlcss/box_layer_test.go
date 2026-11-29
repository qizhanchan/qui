package htmlcss

import (
	"image"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// fxCompositor records the textures drawn with effects.
type fxCompositor struct {
	timedCompositor
	fx      []qui.PixelEffects
	fxDst   []qui.Rect
	maskSum int // the mask's coverage, summed
}

func (c *fxCompositor) DrawPixelsEffect(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst qui.Rect, fx qui.PixelEffects) bool {
	c.fx = append(c.fx, fx)
	c.fxDst = append(c.fxDst, dst)
	if fx.MaskPix != nil && c.maskSum == 0 {
		m := unsafe.Slice((*byte)(fx.MaskPix), fx.MaskStride*fx.MaskH)
		for _, v := range m {
			c.maskSum += int(v)
		}
	}
	return true
}

const boxLayerDoc = `<!doctype html><html><head><style>
@keyframes roll { from { transform: translateX(0) } to { transform: translateX(-300px) } }
body { margin: 0 }
.col { position: sticky; top: 0; width: 400px; height: 150px }
.wrap { position: absolute; left: 0; top: 0; width: 400px; height: 150px; overflow: hidden;
  -webkit-mask-image: linear-gradient(#000, #000); -webkit-mask-size: 200px 150px; -webkit-mask-repeat: no-repeat }
.dm { position: absolute; left: 320px; top: 20px; will-change: transform; opacity: 0.8; animation: roll 6s linear forwards }
.chip { display: inline-block; width: 60px; height: 20px; background: #c00 }
</style></head><body><div class=col><div id=wrap class=wrap>
<div id=dm class=dm><span class=chip></span></div></div><div id=bar style="position:absolute;left:0;top:130px;width:400px;height:20px;background:#333"></div></div>
<div style="height:2000px"></div></body></html>`

// An animated layer inside a sticky box, with an opacity of its own and
// under an ancestor's mask — a video site's scrolling comments — is
// composited as an overlay layer when the frame leaves the content to its
// host (RFC 0010): nothing of it is painted into the frame, the compositor
// is handed its bitmaps with the opacity and the mask, and a new mask
// image is a new mask bitmap, not a repaint.
func TestLayerInStickyBoxIsCompositedWithEffects(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })

	host, err := qui.NewHeadlessWindowForTest(500, 200)
	if err != nil {
		t.Skip(err)
	}
	defer host.Destroy()
	r := &compRenderer{overlayRenderer: &overlayRenderer{CPURenderer: qui.NewCPURenderer()}}
	host.SetRenderer(r)
	th := qui.NewPageThread("box-layer")
	defer th.Close()
	var dm, wrap *El
	var eng *StyleEngine
	var page *qui.Window
	h := th.NewPageHost(qui.PageHostConfig{Width: 500, Height: 200, Setup: func(w *qui.Window) {
		page = w
		view := widgets.NewScrollView()
		view.FixedViewport, view.PixelScroll = true, true
		view.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
		w.SetRoot(view)
		rd := RenderDoc(boxLayerDoc, "", Options{Window: w, ViewportWidth: 500, ViewportHeight: 200, DocumentRoot: true})
		view.SetContentAuto(rd.Root)
		dm, wrap, eng = rd.ByID["dm"].(*El), rd.ByID["wrap"].(*El), rd.Engine
		dm.SetAttr("style", "color: black") // restyle in the window: the animator registers
		rd.Engine.FlushPendingStyles()
		w.Invalidate()
	}})
	host.SetRoot(qui.NewPageView(h))
	on := func(fn func()) {
		done := make(chan struct{})
		h.Do(func(*qui.Window) { fn(); close(done) })
		<-done
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			var follows bool
			on(func() { follows = dm.Box.GPULayerFollows() })
			t.Fatalf("the host never received the layer's overlay (the layer follows on the GPU: %v)", follows)
		}
		host.Step()
		time.Sleep(10 * time.Millisecond)
		found := false
		_, ls := h.FrameAndLayersForTest()
		for _, l := range ls {
			if l.Depth == 0 && l.Hole && len(l.OverlayKeys) > 0 {
				found = true
			}
		}
		if found && r.CompositorWanted() {
			break
		}
	}
	host.Step()
	var follows bool
	on(func() { follows = dm.Box.GPULayerFollows() })
	if !follows {
		t.Fatal("the layer is not composited: its animation repaints the frame")
	}
	replay := func() *fxCompositor {
		r.mu.Lock()
		defer r.mu.Unlock()
		c := &fxCompositor{timedCompositor: timedCompositor{t: time.Now()}}
		r.fn(c)
		return c
	}
	c := replay()
	if len(c.fx) == 0 {
		t.Fatalf("no texture was drawn with effects (plain draws: %v)", c.dst)
	}
	fx := c.fx[0]
	if fx.Opacity < 0.79 || fx.Opacity > 0.81 {
		t.Fatalf("the layer's opacity given to the compositor is %v, want 0.8", fx.Opacity)
	}
	if fx.MaskPix == nil || fx.MaskRect.W < 399 || fx.MaskRect.H < 149 {
		t.Fatalf("the mask given to the compositor: pix=%v rect=%v, want the 400x150 box", fx.MaskPix != nil, fx.MaskRect)
	}
	// The mask image covers the left half of the box.
	px := int(fx.MaskRect.W) * int(fx.MaskRect.H)
	if cov := float64(c.maskSum) / 255 / float64(px); cov < 0.45 || cov > 0.55 {
		t.Fatalf("the mask bitmap covers %.2f of the box, want the left half", cov)
	}
	// Nothing of the layer is in the frame: the chip's red is nowhere in
	// the page's own pixels.
	red, dark := 0, 0
	if img, _ := h.FrameAndLayersForTest(); img != nil {
		for i := 0; i+3 < len(img.Pix); i += 4 {
			if img.Pix[i] > 150 && img.Pix[i+1] < 40 && img.Pix[i+2] < 40 && img.Pix[i+3] > 100 {
				red++
			}
			if img.Pix[i] < 70 && img.Pix[i] > 30 && img.Pix[i+1] == img.Pix[i] && img.Pix[i+3] == 255 {
				dark++
			}
		}
	}
	if dark == 0 {
		t.Fatal("the sticky box's own bar is not in the frame")
	}
	if red > 0 {
		t.Fatalf("%d pixels of the layer are painted into the frame", red)
	}

	// A new mask image: a new bitmap for the compositor, and no repaint.
	var before, after uint64
	on(func() {
		before = page.PaintSeq()
		wrap.SetAttr("style", "-webkit-mask-size: 100px 150px")
		eng.FlushPendingStyles()
	})
	for i := 0; i < 10; i++ {
		host.Step()
		time.Sleep(10 * time.Millisecond)
	}
	on(func() { after = page.PaintSeq() })
	c2 := replay()
	if len(c2.fx) == 0 {
		t.Fatal("the layer left the compositor when its mask changed")
	}
	if c2.fx[0].MaskVer == fx.MaskVer {
		t.Fatal("the compositor still has the old mask")
	}
	px = int(c2.fx[0].MaskRect.W) * int(c2.fx[0].MaskRect.H)
	if cov := float64(c2.maskSum) / 255 / float64(px); cov < 0.2 || cov > 0.3 {
		t.Fatalf("the new mask bitmap covers %.2f of the box, want a quarter", cov)
	}
	if after != before {
		t.Fatalf("the mask change repainted the page (%d paints)", after-before)
	}
}

// A sticky box that paints under its layer (its background) does not keep
// the layer in the frame: the layer is composited all the same, and the
// box's pixels where it paints only under the layer are left out of the
// rectangles the host draws again above the overlay (Covers) — they stay
// under it, as a compositor's layer below. What the box paints after the
// layer (its bar) stays above. Painting the layer into the frame there
// instead left a stale copy the host never moved: a comment cut in two.
func TestLayerInStickyBoxOverItsBackgroundStaysUnderTheOverlay(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	host, err := qui.NewHeadlessWindowForTest(500, 200)
	if err != nil {
		t.Skip(err)
	}
	defer host.Destroy()
	r := &compRenderer{overlayRenderer: &overlayRenderer{CPURenderer: qui.NewCPURenderer()}}
	host.SetRenderer(r)
	th := qui.NewPageThread("box-layer-bg")
	defer th.Close()
	doc := strings.Replace(boxLayerDoc, ".col { ", ".col { background: #eef; ", 1)
	var dm *El
	h := th.NewPageHost(qui.PageHostConfig{Width: 500, Height: 200, Setup: func(w *qui.Window) {
		view := widgets.NewScrollView()
		view.FixedViewport, view.PixelScroll = true, true
		view.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
		w.SetRoot(view)
		rd := RenderDoc(doc, "", Options{Window: w, ViewportWidth: 500, ViewportHeight: 200, DocumentRoot: true})
		view.SetContentAuto(rd.Root)
		dm = rd.ByID["dm"].(*El)
		dm.SetAttr("style", "color: black")
		rd.Engine.FlushPendingStyles()
		w.Invalidate()
	}})
	host.SetRoot(qui.NewPageView(h))
	deadline := time.Now().Add(5 * time.Second)
	var covers []image.Rectangle
	for {
		if time.Now().After(deadline) {
			t.Fatal("the layer was never composited")
		}
		host.Step()
		time.Sleep(10 * time.Millisecond)
		_, ls := h.FrameAndLayersForTest()
		found := false
		for _, l := range ls {
			if l.Depth == 0 && l.Hole && len(l.OverlayKeys) > 0 {
				found, covers = true, l.Covers
			}
		}
		if found {
			break
		}
	}
	// The comment's row (device pixels, scale 1): under the overlay.
	row := image.Rect(0, 20, 400, 40)
	bar := image.Rect(0, 134, 400, 150)
	barCovered := false
	for _, c := range covers {
		if c.Overlaps(row) {
			t.Fatalf("the box's background under the layer is drawn above the overlay: covers %v", covers)
		}
		barCovered = barCovered || c.Overlaps(bar)
	}
	if !barCovered {
		t.Fatalf("the bar painted after the layer is not above the overlay: covers %v", covers)
	}
	img, _ := h.FrameAndLayersForTest()
	red := 0
	for i := 0; img != nil && i+3 < len(img.Pix); i += 4 {
		if img.Pix[i] > 150 && img.Pix[i+1] < 90 && img.Pix[i+2] < 90 && img.Pix[i+3] > 100 {
			red++
		}
	}
	if red > 0 {
		t.Fatalf("%d pixels of the layer are painted into the frame", red)
	}
}
