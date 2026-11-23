package qui

import (
	"image"
	"runtime"
	"testing"
)

// A commit whose damage is two far-apart rectangles reaches the view as
// those two, and only the tiles they touch are new resources — not every
// tile under their bounding box.
func TestPageHostDamageRects(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 400, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	h.commitPixels(img, image.Rectangle{}, nil) // the first commit is whole
	first, ok := h.TakeCompositorFrame()
	if !ok || first.Changed != first.Bounds() || len(first.Tiles) != 4 {
		t.Fatalf("first frame: ok=%v changed=%v tiles=%d, want all of 400x300 in 4 tiles", ok, first.Changed, len(first.Tiles))
	}
	defer first.Release()
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	a, b := image.Rect(10, 10, 20, 20), image.Rect(300, 200, 310, 210)
	h.commitPixels(img, a.Union(b), []image.Rectangle{a, b})
	u, ok := h.TakeCompositorFrame()
	if !ok {
		t.Fatal("no frame")
	}
	defer u.Release()
	if len(u.ChangedRects) != 2 || u.ChangedRects[0] != a || u.ChangedRects[1] != b || u.Changed != a.Union(b) {
		t.Fatalf("changed %v / %v, want [%v %v] bounded by %v", u.ChangedRects, u.Changed, a, b, a.Union(b))
	}
	// Tiles (0,0) and (1,0) hold the rectangles: new resources. The row
	// below was not damaged: the same tiles as before, by reference.
	if u.Tiles[0] == first.Tiles[0] || u.Tiles[1] == first.Tiles[1] {
		t.Fatal("a damaged tile was not replaced")
	}
	if u.Tiles[0].Ver == first.Tiles[0].Ver || u.Tiles[0].Empty {
		t.Fatalf("damaged tile: version %d (was %d), empty %v", u.Tiles[0].Ver, first.Tiles[0].Ver, u.Tiles[0].Empty)
	}
	if u.Tiles[2] != first.Tiles[2] || u.Tiles[3] != first.Tiles[3] {
		t.Fatal("a tile no rectangle touched was replaced")
	}
	flat := u.Flatten()
	if flat.RGBAAt(15, 15).A != 0xff || flat.RGBAAt(300, 200).A != 0xff {
		t.Fatal("a damaged rectangle is not in the frame")
	}
	if flat.RGBAAt(150, 280).A != 0 {
		t.Fatal("an undamaged tile shows the new pixels")
	}

	// A repaint that changes no pixel makes no new resource and reports
	// no change: nothing for the host to upload.
	h.commitPixels(img, a, []image.Rectangle{a})
	same, ok := h.TakeCompositorFrame()
	if !ok {
		t.Fatal("no frame")
	}
	defer same.Release()
	if len(same.ChangedRects) != 0 || same.Tiles[0] != u.Tiles[0] {
		t.Fatalf("an identical repaint: changed %v, tile replaced %v", same.ChangedRects, same.Tiles[0] != u.Tiles[0])
	}
}

// A tile goes back to the pixel pool when neither the page nor a frame the
// host holds refers to it — and not before.
func TestPageTilesReturnWhenUnreferenced(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 200, Height: 200, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	img.Pix[0] = 1
	h.commitPixels(img, image.Rectangle{}, nil)
	f1, _ := h.TakeCompositorFrame()
	tile := f1.Tiles[0]
	held := tile.retained1()
	img.Pix[0] = 2
	h.commitPixels(img, image.Rect(0, 0, 1, 1), nil)
	// The page replaced it, the host's frame still shows it.
	if tile.Pix == nil || tile.Pix.Pix[0] != 1 {
		t.Fatal("a tile a taken frame holds was released or written")
	}
	f1.Release()
	if tile.Pix == nil {
		t.Fatal("a tile a queued draw holds was released with the frame")
	}
	held.release()
	if tile.Pix != nil {
		t.Fatal("an unreferenced tile was not returned to the pool")
	}
}

func TestDamageRectsCap(t *testing.T) {
	var d damageRects
	d.add(image.Rect(0, 0, 10, 10))
	d.add(image.Rect(2, 2, 5, 5)) // covered
	if len(d.r) != 1 {
		t.Fatalf("a covered rectangle was added: %v", d.r)
	}
	for i := 1; i < maxDamageRects; i++ {
		d.add(image.Rect(i*20, 0, i*20+5, 5))
	}
	if len(d.r) != maxDamageRects {
		t.Fatalf("%d rectangles, want %d", len(d.r), maxDamageRects)
	}
	d.add(image.Rect(0, 100, 5, 105))
	if len(d.r) != 1 || d.r[0] != image.Rect(0, 0, (maxDamageRects-1)*20+5, 105) {
		t.Fatalf("past the cap: %v, want their bounds", d.r)
	}
}
