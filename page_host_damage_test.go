package qui

import (
	"image"
	"runtime"
	"testing"
)

// A commit whose damage is two far-apart rectangles reaches the view as
// those two, and only they are copied — not their bounding box.
func TestPageHostDamageRects(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 400, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	h.commitPixels(img, image.Rectangle{}, nil) // the first commit is whole
	front, _ := h.TakeFrame(nil)
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	a, b := image.Rect(10, 10, 20, 20), image.Rect(300, 200, 310, 210)
	h.commitPixels(img, a.Union(b), []image.Rectangle{a, b})
	u, ok := h.TakeFrame(front.Image)
	if !ok {
		t.Fatal("no frame")
	}
	if len(u.ChangedRects) != 2 || u.ChangedRects[0] != a || u.ChangedRects[1] != b || u.Changed != a.Union(b) {
		t.Fatalf("changed %v / %v, want [%v %v] bounded by %v", u.ChangedRects, u.Changed, a, b, a.Union(b))
	}
	if u.Image.RGBAAt(15, 15).A != 0xff || u.Image.RGBAAt(300, 200).A != 0xff {
		t.Fatal("a damaged rectangle was not copied")
	}
	if u.Image.RGBAAt(150, 100).A != 0 {
		t.Fatal("pixels between the rectangles were copied")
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
