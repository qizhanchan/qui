package htmlcss

import (
	"fmt"
	"image"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// RFC 0007 C2: content tile buffers follow cc's ResourcePool. A damaged
// tile the host may still show from a committed scroll layer is written
// into a fresh buffer; the old one waits until the host adopts a later
// frame, then goes back to the pool. A buffer drawn into a recording is
// never reused.
func TestContentTileBuffersReturnAfterAdoption(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><body style="margin:0;font:14px sans-serif">`)
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&sb, `<div id=r%d style="margin:4px;padding:6px;background:#%02x%02x%02x">row %d</div>`, i, i*37%256, i*91%256, i*53%256, i)
	}
	sb.WriteString(`</body></html>`)
	th := qui.NewSyncPageThread("pool")
	defer th.Close()
	var view *widgets.ScrollView
	var rd RenderResult
	h := th.NewPageHost(qui.PageHostConfig{Width: 400, Height: 300, Scale: 1, Setup: func(w *qui.Window) {
		view = widgets.NewScrollView()
		view.FixedViewport, view.PixelScroll = true, true
		w.SetRoot(view)
		rd = RenderDoc(sb.String(), "", Options{Window: w, ViewportWidth: 400, ViewportHeight: 300, DocumentRoot: true})
		view.SetContentAuto(rd.Root)
	}})
	th.RunUntilIdle(100)
	if !view.ContentCached() {
		t.Skip("the page is not cached as tiles")
	}
	recolor := func(id, bg string) {
		t.Helper()
		h.Do(func(w *qui.Window) { rd.ByID[id].(*El).SetAttr("style", "margin:4px;padding:6px;background:"+bg) })
		th.RunUntilIdle(100)
	}
	tile := image.Pt(0, 0) // row 1 lies in the first tile
	before, _ := view.TileBuffersForTest()
	if before[tile] == nil {
		t.Fatal("no first tile")
	}

	waiting := func(img *image.RGBA) bool {
		_, retired := view.TileBuffersForTest()
		return slices.Contains(retired, img)
	}

	// The host has not adopted the frames that showed the tile: a repaint
	// writes into a copy and keeps the old buffer out of the pool.
	recolor("r1", "#ff0000")
	after, _ := view.TileBuffersForTest()
	if after[tile] == before[tile] {
		t.Fatal("a tile the host may show was written in place")
	}
	if !waiting(before[tile]) {
		t.Fatal("the replaced buffer was reused before the host adopted a later frame")
	}

	// Once the host adopts a later frame, the next repaint returns it.
	if _, ok := h.TakeCompositorFrame(); !ok {
		t.Fatal("no frame to adopt")
	}
	recolor("r2", "#00ff00")
	if waiting(before[tile]) {
		t.Fatal("the buffer still waits after the host adopted a later frame")
	}

}

// A nested scroller's tiles are drawn into the outer scroller's recording:
// a buffer replaced after that is left to the collector — the picture may
// be played on a raster worker later — not queued for reuse.
func TestContentTileBuffersInRecordingsAreNotReused(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><body style="margin:0;background:#fff">
<div style="height:40px"></div>
<div id=box style="margin-left:20px;width:200px;height:120px;overflow:auto;background:#eee">`)
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&sb, `<div id=b%d style="height:40px;background:#%02x%02x%02x"></div>`, i, i*37%256, i*91%256, i*53%256)
	}
	sb.WriteString(`</div><div style="height:2000px"></div></body></html>`)
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	th := qui.NewSyncPageThread("pool-nested")
	defer th.Close()
	var rd RenderResult
	h := th.NewPageHost(qui.PageHostConfig{Width: 400, Height: 300, Scale: 1, Setup: func(w *qui.Window) {
		view := widgets.NewScrollView()
		view.FixedViewport, view.PixelScroll = true, true
		w.SetRoot(view)
		rd = RenderDoc(sb.String(), "", Options{Window: w, ViewportWidth: 400, ViewportHeight: 300, DocumentRoot: true})
		view.SetContentAuto(rd.Root)
	}})
	th.RunUntilIdle(100)
	inner, ok := rd.ByID["box"].(*El).Box.ChildList()[0].(*widgets.ScrollView)
	if !ok || !inner.ContentCached() {
		t.Skip("the nested scroller is not cached as tiles")
	}
	before, _ := inner.TileBuffersForTest()
	tile := image.Pt(0, 0)
	if before[tile] == nil {
		t.Fatal("no first tile")
	}
	h.Do(func(w *qui.Window) { rd.ByID["b1"].(*El).SetAttr("style", "height:40px;background:#ff0000") })
	th.RunUntilIdle(100)
	after, retired := inner.TileBuffersForTest()
	if after[tile] == before[tile] {
		t.Fatal("a tile drawn into a recording was written in place")
	}
	if slices.Contains(retired, before[tile]) {
		t.Fatal("a buffer drawn into a recording was queued for reuse")
	}
}
