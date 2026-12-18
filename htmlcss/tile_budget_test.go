package htmlcss

import (
	"image"
	"image/color"
	"runtime"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// A scroller's tiles come out of its window's budget (RFC 0007 C4): with
// room it keeps a prepaint area around the view and the tiles it scrolled
// past; with a budget that only covers the view it keeps the view.
func TestContentTilesFollowWindowBudget(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	const W, H = 520, 380
	w, err := qui.NewHeadlessWindowForTest(W, H)
	if err != nil {
		t.Skip(err)
	}
	defer w.Destroy()
	view := holeTestView(w, holeTestDoc(""), W, H)
	settle := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			// Composition only: content damage would raster every tile again.
			w.InvalidateCompositeRect(qui.Rect{W: W, H: H})
			w.Step()
			if _, _, pending := view.ContentTilesForTest(); pending == 0 {
				w.InvalidateCompositeRect(qui.Rect{W: W, H: H})
				w.Step()
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("tile rasters did not settle")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	settle()
	const tile = 256 * 256 * 4
	have := func(key image.Point) bool {
		bufs, _ := view.TileBuffersForTest()
		_, ok := bufs[key]
		return ok
	}

	// Room for everything: the view and its prepaint area.
	budget := w.TileBudget()
	st := budget.Stats()
	visible := int(st.Now / tile)
	if visible == 0 || st.Soon == 0 {
		t.Fatalf("budget %+v: want the view's tiles as now and a prepaint area as soon", st)
	}
	if n, _, _ := view.ContentTilesForTest(); n != visible+int(st.Soon/tile) {
		t.Fatalf("%d tiles with the default budget, want the view's %d and %d prepainted", n, visible, st.Soon/tile)
	}

	// Scrolled three view heights down: the top is past the prepaint
	// area, and stays — there is room.
	view.ScrollTo(3 * H)
	settle()
	if !have(image.Pt(0, 0)) {
		t.Fatal("with room in the budget, the tiles scrolled past were dropped")
	}
	if s := budget.Stats(); s.Far == 0 {
		t.Fatalf("budget %+v: the tiles kept past the prepaint area are not accounted as far", s)
	}

	// Room for the view only: nothing else is kept.
	now := budget.Stats().Now
	budget.SetLimit(now)
	settle()
	if n, _, _ := view.ContentTilesForTest(); n != int(now/tile) {
		t.Fatalf("%d tiles under a budget for the view's %d", n, now/tile)
	}
	if have(image.Pt(0, 0)) {
		t.Fatal("a tile three view heights away survived a budget with no room for it")
	}
	if s := budget.Stats(); s.Soon != 0 || s.Far != 0 {
		t.Fatalf("budget %+v: want nothing beyond now", s)
	}
}

// A hidden page gives its tiles back (after a grace period) and rasters
// them again when it shows: a background tab holds no tile memory.
func TestHiddenPageGivesUpItsTiles(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	t.Cleanup(qui.SetHiddenTileGraceForTest(10 * time.Millisecond))
	const W, H = 300, 200
	host, err := qui.NewHeadlessWindowForTest(W, H)
	if err != nil {
		t.Skip(err)
	}
	defer host.Destroy()
	th := qui.NewPageThread("hidden")
	defer th.Close()
	var sv *widgets.ScrollView
	var page *qui.Window
	doc := holeTestDoc(`<div style="position:sticky;top:0;height:40px;background:#204060"></div>`)
	h := th.NewPageHost(qui.PageHostConfig{Width: W, Height: H, Setup: func(w *qui.Window) {
		page = w
		sv = holeTestView(w, doc, W, H)
	}})
	host.SetRoot(qui.NewPageView(h))
	layerTiles := func() (n int, hole bool) {
		_, ls := h.FrameAndLayersForTest()
		for _, l := range ls {
			if l.Depth == 0 && l.Composited {
				return len(l.Tiles), l.Hole
			}
		}
		return -1, false
	}
	step := func(cond func() bool, what string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			host.Step()
			time.Sleep(5 * time.Millisecond)
		}
		host.Step()
	}
	shot := func() *image.RGBA {
		host.Invalidate()
		host.Step()
		return host.Snapshot()
	}
	step(func() bool { n, hole := layerTiles(); return hole && n > 0 }, "the page's content layer")
	before := shot()
	k := before.Bounds().Dx() / W
	band := before.RGBAAt(150*k, 120*k)
	if !colorsNear(band, holeTestBandColor(1), 3) && !colorsNear(band, holeTestBandColor(2), 3) {
		t.Fatalf("setup: content pixel %v is not a band", band)
	}

	h.SetHidden(true)
	step(func() bool { n, hole := layerTiles(); return hole && n == 0 }, "the hidden page to commit a layer without tiles")
	cached := make(chan int, 1)
	h.Do(func(*qui.Window) { n, _, _ := sv.ContentTilesForTest(); cached <- n })
	if n := <-cached; n != 0 {
		t.Fatalf("the hidden page still holds %d content tiles", n)
	}
	if s := page.TileBudget().Stats(); !s.Evicted || s.Limit != 0 || s.Now+s.Soon+s.Far != 0 {
		t.Fatalf("hidden page's budget %+v, want evicted and empty", s)
	}
	// A host still showing it draws the page's background under the
	// frame — the header stays.
	hidden := shot()
	if got := hidden.RGBAAt(150*k, 120*k); !colorsNear(got, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 2) {
		t.Fatalf("content of an evicted page: %v, want the viewport background", got)
	}
	if got := hidden.RGBAAt(150*k, 20*k); !colorsNear(got, before.RGBAAt(150*k, 20*k), 2) {
		t.Fatalf("header of an evicted page: %v, want %v", got, before.RGBAAt(150*k, 20*k))
	}

	h.SetHidden(false)
	step(func() bool { n, hole := layerTiles(); return hole && n > 0 }, "the page to raster its tiles again when shown")
	after := shot()
	if got := after.RGBAAt(150*k, 120*k); !colorsNear(got, band, 2) {
		t.Fatalf("content after showing again: %v, want %v", got, band)
	}
	if s := page.TileBudget().Stats(); s.Evicted || s.Now == 0 {
		t.Fatalf("shown page's budget %+v, want tiles accounted again", s)
	}
}
