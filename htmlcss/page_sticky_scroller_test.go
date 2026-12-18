package htmlcss

import (
	"fmt"
	"image/color"
	"runtime"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// A sticky box that is itself a scroll container (overflow: auto) keeps
// drawing its content where it is stuck. Its tiles hold the content at
// content coordinates, and a stuck box moves through them as the page
// scrolls: drawn as they were, they showed the box's content where it used
// to be — GitHub's diff file tree slid up under the header and out of view
// while its box stayed put.
func TestStickyScrollerRedrawsWhereItSticks(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	const W, H = 300, 200
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><body style="margin:0;background:#fff">
<div style="height:100px;background:#ccc"></div>
<div style="display:flex">
<div id=side style="position:sticky;top:20px;height:150px;width:100px;overflow-y:auto;background:#fff">
<div style="height:30px;background:#f00"></div><div style="height:60px;background:#0f0"></div><div style="height:60px;background:#00f"></div>
</div><div style="flex:1">`)
	for i := 0; i < 40; i++ {
		sb.WriteString(`<div style="height:50px;border-bottom:1px solid #888"></div>`)
	}
	sb.WriteString(`</div></div></body></html>`)
	th := qui.NewSyncPageThread("sticky-scroller")
	defer th.Close()
	var sv *widgets.ScrollView
	var side *El
	h := th.NewPageHost(qui.PageHostConfig{Width: W, Height: H, Scale: 1, Setup: func(w *qui.Window) {
		sv = widgets.NewScrollView()
		sv.FixedViewport, sv.PixelScroll = true, true
		sv.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
		w.SetRoot(sv)
		rd := RenderDoc(sb.String(), "", Options{Window: w, ViewportWidth: W, ViewportHeight: H, DocumentRoot: true})
		sv.SetContentAuto(rd.Root)
		side = rd.ByID["side"].(*El)
	}})
	th.RunUntilIdle(50)
	h.Do(func(*qui.Window) { sv.ScrollTo(150) })
	th.RunUntilIdle(50)
	var nested *widgets.ScrollView
	h.Do(func(*qui.Window) {
		var walk func(w qui.Widget)
		walk = func(w qui.Widget) {
			if n, ok := w.(*widgets.ScrollView); ok && n != sv && nested == nil {
				nested = n
			}
			if cl, ok := w.(qui.ChildLister); ok {
				for _, k := range cl.ChildList() {
					walk(k)
				}
			}
		}
		walk(sv)
	})
	th.RunUntilIdle(50)
	if nested == nil {
		t.Fatal("the overflow:auto box has no scroll view")
	}
	// Stuck, the box moves through the document on every scroll: none of
	// its scroller's tiles may be drawn again as they are.
	h.Do(func(*qui.Window) {
		if _, ready, _ := nested.ContentTilesForTest(); ready == 0 {
			t.Fatal("the sticky scroller drew without tiles")
		}
		sv.ScrollTo(190)
		if _, ready, _ := nested.ContentTilesForTest(); ready != 0 {
			t.Fatalf("after the box moved, %d of its scroller's tiles are still ready at the old coordinates", ready)
		}
	})
	th.RunUntilIdle(50)
	h.Do(func(*qui.Window) { sv.ScrollTo(0) })
	th.RunUntilIdle(50)
	red := color.RGBA{R: 255, A: 255}
	for _, y := range []float32{40, 80, 120, 200, 260, 330, 400} {
		// As GitHub's diff layout does on scroll: the box grows to the
		// bottom of the viewport, a relayout while it is stuck.
		h.Do(func(*qui.Window) { sv.ScrollTo(y) })
		th.RunUntilIdle(50)
		h.Do(func(*qui.Window) {
			side.SetAttr("style", fmt.Sprintf("position:sticky;top:20px;height:%dpx;width:100px;overflow-y:auto;background:#fff", 150+int(y)/10))
		})
		th.RunUntilIdle(50)
		frame, _ := h.FrameAndLayersForTest()
		if frame == nil {
			t.Fatalf("scroll %v: no frame", y)
		}
		// Stuck at top: 20px from scroll 80 on; before, it sits at 100-y.
		top := max(20, 100-int(y))
		r, g, b, a := frame.At(50, top+10).RGBA()
		got := color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
		if !colorsNear(got, red, 3) {
			t.Fatalf("scroll %v: the sticky scroller's first row at y=%d is %v, want red", y, top+10, got)
		}
	}
}

// The first scroll that moves a sticky box repaints where the box was on
// screen, not only where its old place is seen through the new offset: a
// strip of the box the height of the scroll stayed in the frame over the
// content below it.
func TestHoleFirstScrollClearsStickyBoxOldPlace(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	const W, H = 300, 200
	doc := holeTestDoc(`<div style="height:100px"></div><div style="position:sticky;top:20px;height:60px;width:100px;background:#ffcc00"></div>`)
	th := qui.NewSyncPageThread("sticky-first-scroll")
	defer th.Close()
	var sv *widgets.ScrollView
	h := th.NewPageHost(qui.PageHostConfig{Width: W, Height: H, Scale: 1, Setup: func(w *qui.Window) {
		sv = holeTestView(w, doc, W, H)
	}})
	th.RunUntilIdle(50)
	h.Do(func(*qui.Window) { sv.ScrollTo(40) })
	th.RunUntilIdle(50)
	frame, ls := h.FrameAndLayersForTest()
	if frame == nil {
		t.Fatal("no frame")
	}
	hole := false
	for _, l := range ls {
		hole = hole || l.Depth == 0 && l.Hole
	}
	if !hole {
		t.Skip("the frame holds the content: no hole to check")
	}
	// The box: 100..160 before, 60..120 now.
	for _, y := range []int{70, 110} {
		if r, g, _, _ := frame.At(50, y).RGBA(); r>>8 < 240 || g>>8 < 190 {
			t.Fatalf("y=%d: the box is not drawn where it is (%v)", y, frame.At(50, y))
		}
	}
	for _, y := range []int{125, 140, 155} {
		if _, _, _, a := frame.At(50, y).RGBA(); a != 0 {
			t.Fatalf("y=%d: the frame still holds the box where it was (%v)", y, frame.At(50, y))
		}
	}
}
