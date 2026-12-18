package widgets

import (
	"image"
	"os"
	"runtime"
	"testing"
	"time"

	. "github.com/qizhanchan/qui"
)

// The skewport is the view united with where it will be a second from now
// at the speed of the last frames, no farther than skewportReach views.
func TestSkewportFollowsTheScroll(t *testing.T) {
	if skewportOff {
		t.Skip("QUI_SCROLL_SKEWPORT=0")
	}
	view := image.Rect(0, 1000, 800, 1600) // 600 high
	t0 := time.Unix(100, 0)
	c := &scrollCache{}
	if got := c.noteView(view, 1, t0); got != view {
		t.Fatalf("first frame: skewport %v, want the view", got)
	}
	// 16 ms later, 8 px down: 500 px/s, so 500 px ahead.
	v2 := view.Add(image.Pt(0, 8))
	got := c.noteView(v2, 2, t0.Add(16*time.Millisecond))
	if got.Min != v2.Min || got.Max.Y != v2.Max.Y+500 || got.Dx() != 800 {
		t.Fatalf("slow scroll down: skewport %v, want the view and 500 px below it", got)
	}
	// The same paint asks again: the same answer, the history untouched.
	if again := c.noteView(v2, 2, t0.Add(17*time.Millisecond)); again != got {
		t.Fatalf("second call in a frame: %v, want %v", again, got)
	}
	// A fling: far more than the reach in a second — capped at two views.
	v3 := v2.Add(image.Pt(0, 200))
	got = c.noteView(v3, 3, t0.Add(32*time.Millisecond))
	if got.Min != v3.Min || got.Max.Y != v3.Max.Y+skewportReach*600 {
		t.Fatalf("fling down: skewport %v, want the view and %d px below it", got, skewportReach*600)
	}
	// Turning back: the speed is taken over two frames (the older of the
	// two views kept, as cc does, for a steadier skewport), so it reaches
	// up once both are on the way back.
	v4 := v3.Add(image.Pt(0, -40))
	c.noteView(v4, 4, t0.Add(48*time.Millisecond))
	v4 = v4.Add(image.Pt(0, -40))
	got = c.noteView(v4, 5, t0.Add(64*time.Millisecond))
	if got.Max != v4.Max || got.Min.Y >= v4.Min.Y {
		t.Fatalf("scroll up: skewport %v, want it above the view %v", got, v4)
	}
	// At rest (the next paint is long after): the view.
	if got = c.noteView(v4, 6, t0.Add(5*time.Second)); got != v4 {
		t.Fatalf("at rest: skewport %v, want the view", got)
	}
}

// holeStripes is a document scroller that leaves its viewport to the host
// (an opaque viewport fill, as a browser tab's has).
func holeStripes(w *Window) *ScrollView {
	sv := NewScrollView()
	sv.PixelScroll, sv.FixedViewport = true, true
	sv.Style().Background = Color{R: 1, G: 1, B: 1, A: 1}
	sv.SetContentAuto(newStripes())
	w.SetRoot(sv)
	return sv
}

// viewTiles counts the tiles of l its viewport needs at its committed
// offset, and how many of them it holds.
func viewTiles(l ScrollLayerFrame) (held, needed int) {
	c := l.Viewport.Add(l.Origin)
	for ty := c.Min.Y / l.TileSize; ty*l.TileSize < c.Max.Y; ty++ {
		for tx := c.Min.X / l.TileSize; tx*l.TileSize < c.Max.X; tx++ {
			needed++
			if _, ok := l.Tiles[image.Pt(tx, ty)]; ok {
				held++
			}
		}
	}
	return held, needed
}

// While the host scrolls a page itself, the page's frames do not wait for
// the rasters of the tiles the scroll exposes: the host shows that offset
// already, and the commit that tells it the page caught up comes at once,
// with the tiles following as they land. A scroll the page makes itself
// (a script, a key) is committed whole, as before.
func TestHostScrollDoesNotWaitForExposedTiles(t *testing.T) {
	if lateTilesOff || os.Getenv("QUI_RASTER_THREADS") == "0" {
		t.Skip("late tiles or raster workers are off")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("late")
	defer th.Close()
	var sv *ScrollView
	h := th.NewPageHost(PageHostConfig{Width: 300, Height: 200, Scale: 1, Setup: func(w *Window) { sv = holeStripes(w) }})
	layer := func() ScrollLayerFrame {
		ls, _ := h.TakeFrameLayersForTest()
		if len(ls) != 1 {
			return ScrollLayerFrame{}
		}
		return ls[0]
	}
	settle := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			th.RunUntilIdle(20)
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	whole := func() bool {
		l := layer()
		held, needed := viewTiles(l)
		return l.Hole && l.Composited && needed > 0 && held == needed
	}
	settle("the first whole frame", whole)

	// The page scrolls itself, far from every tile it has: the commit that
	// shows the new offset has all of its view.
	h.Do(func(*Window) { sv.ScrollTo(1500) })
	th.Pump()
	th.Pump()
	if l := layer(); l.Offset.Y != 1500 {
		t.Fatalf("after the page's own scroll the commit shows offset %v, want 1500", l.Offset.Y)
	} else if held, needed := viewTiles(l); held != needed {
		t.Fatalf("the page's own scroll committed %d of the %d tiles of its view: a frame must be whole", held, needed)
	}

	// The host scrolls, as far again: the offset is committed without the
	// tiles, which follow.
	key := layer().Key
	h.SetScrollLayerOffset(key, 0, 3200, 1)
	th.Pump()
	th.Pump()
	l := layer()
	if l.Offset.Y != 3200 || l.Applied != 1 {
		t.Fatalf("after the host's scroll the commit shows offset %v applied %d, want 3200 and 1", l.Offset.Y, l.Applied)
	}
	if held, needed := viewTiles(l); held == needed {
		t.Fatalf("the frame after the host's scroll already holds all %d tiles of its view: it waited for their rasters", needed)
	}
	if !l.Hole {
		t.Fatal("the frame stopped leaving its viewport to the host")
	}
	settle("the exposed tiles", whole)
}

// Content damage out of view leaves a tile's pixels in the commits until
// its raster lands (the host shows them if it scrolls there first); they
// used to be dropped at once.
func TestStaleTilesStayUntilRasterized(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("stale")
	defer th.Close()
	var sv *ScrollView
	var win *Window
	h := th.NewPageHost(PageHostConfig{Width: 300, Height: 200, Scale: 1, Setup: func(w *Window) { win, sv = w, holeStripes(w) }})
	_ = sv
	below := image.Pt(0, 1) // the tile under the view (content y 256–512)
	tile := func() (ScrollTile, bool) {
		ls, _ := h.TakeFrameLayersForTest()
		if len(ls) != 1 {
			return ScrollTile{}, false
		}
		tl, ok := ls[0].Tiles[below]
		return tl, ok
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		th.RunUntilIdle(20)
		if _, ok := tile(); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the tile below the view was never prepared")
		}
		time.Sleep(2 * time.Millisecond)
	}
	before, _ := tile()
	// Damage inside that tile, and a paint (something in view) to apply it.
	h.Do(func(*Window) {
		win.InvalidateRect(Rect{X: 0, Y: 300, W: 300, H: 150})
		win.InvalidateCompositeRect(Rect{X: 0, Y: 0, W: 10, H: 10})
	})
	th.Pump()
	th.Pump()
	now, ok := tile()
	if !ok {
		t.Fatal("the damaged tile left the commit before its raster landed: a scroll there shows the background")
	}
	if now.Ver != before.Ver {
		t.Fatalf("the damaged tile changed at once (version %d -> %d): out of view it waits for the damage to settle", before.Ver, now.Ver)
	}
	// Once the damage has settled it is rasterized again.
	deadline = time.Now().Add(5 * time.Second)
	for {
		th.RunUntilIdle(20)
		if cur, ok := tile(); ok && cur.Ver != before.Ver {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stale tile was never rasterized again")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
