package qui

import "testing"

// Content damage of frames that painted nothing (all of it below the fold)
// is kept for the next painted frame as rectangles, however many frames
// that takes: past the list's bound they are merged, not replaced by
// "everything" — which made that next frame rasterize every content tile.
func TestCarriedContentDamageIsMergedNotEverything(t *testing.T) {
	w := NewTestWindow(Size{W: 300, H: 200})
	w.resetDirty()
	w.contentCarry, w.contentCarryOwners, w.contentCarryAll = nil, nil, false
	var all []Rect
	for i := 0; i < 3*maxContentDirty; i++ {
		r := Rect{X: 10, Y: 1000 + float32(i*30), W: 20, H: 20}
		all = append(all, r)
		w.noteContentDirty(r)
		w.resetDirty() // a frame that painted nothing
	}
	if w.contentCarryAll {
		t.Fatal("damage below the fold over many frames became 'all content is dirty'")
	}
	if n := len(w.contentCarry); n == 0 || n > maxContentDirty {
		t.Fatalf("%d carried rectangles, want 1..%d", n, maxContentDirty)
	}
	for _, r := range all {
		covered := false
		for _, c := range w.contentCarry {
			if rectContains(c, r) {
				covered = true
			}
		}
		if !covered {
			t.Fatalf("damage %v is not covered by the carried rectangles %v", r, w.contentCarry)
		}
	}
	for _, c := range w.contentCarry {
		if c.Y < 1000 {
			t.Fatalf("carried rectangle %v reaches above the damage: merged too widely", c)
		}
	}
}
