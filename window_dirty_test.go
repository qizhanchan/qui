package qui

import (
	"bytes"
	"image"
	"testing"
)

// stripes is a widget whose content is horizontal bands scrolled by off:
// band n covers content y in [10n, 10n+10) and has a color derived from n,
// so any pixel that ends up in the wrong place shows.
type stripes struct {
	BaseWidget
	off float32
}

func (s *stripes) Draw(c Canvas) {
	b := s.Bounds()
	first := int(s.off / 10)
	for n := first; ; n++ {
		y := b.Y + float32(n)*10 - s.off
		if y >= b.Y+b.H {
			break
		}
		col := Color{R: float32(n%7) / 7, G: float32(n%5) / 5, B: float32(n%3) / 3, A: 1}
		c.FillRect(Rect{X: b.X, Y: y, W: b.W, H: 10}, col)
	}
}

func stripesWindow(t *testing.T) (*Window, *stripes, *CPURenderer) {
	t.Helper()
	f := newFakePlatformWindow() // 800x600 logical, 2x
	w := newWindowOnFake(f)
	w.initUIThreadOwnership()
	r := NewCPURenderer()
	w.SetRenderer(r)
	s := &stripes{}
	s.SetSelf(s)
	w.SetRoot(s)
	w.Invalidate()
	w.Step()
	return w, s, r
}

func TestScrollPixelsMatchesFullRepaint(t *testing.T) {
	for _, dy := range []float32{-30, 30, -7.5} { // 7.5 logical = 15 physical px
		w, s, r := stripesWindow(t)
		if !w.ScrollPixels(s.Bounds(), 0, dy) {
			t.Fatalf("dy=%v: ScrollPixels declined", dy)
		}
		s.off -= dy
		if s.off < 0 {
			// keep the content valid for the reference paint
			s.off += 1000
			w.Invalidate()
		}
		w.Step()
		got := r.Snapshot()
		fr := w.RecentFrames(1)
		if dy == -30 && (len(fr) != 1 || fr[0].Dirty >= fr[0].Full/4) {
			t.Fatalf("dy=%v: frame repainted %d of %d px; want only the exposed strip", dy, fr[0].Dirty, fr[0].Full)
		}

		// Reference: the same state painted from scratch.
		w2, s2, r2 := stripesWindow(t)
		s2.off = s.off
		w2.Invalidate()
		w2.Step()
		want := r2.Snapshot()
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("dy=%v: scrolled frame differs from a full repaint", dy)
		}
	}
}

func TestScrollPixelsDeclinesFractionalPixels(t *testing.T) {
	w, s, _ := stripesWindow(t)
	if w.ScrollPixels(s.Bounds(), 0, 0.3) { // 0.6 physical px
		t.Fatal("a sub-pixel move must be declined")
	}
	if w.ScrollPixels(s.Bounds(), 0, 600) {
		t.Fatal("a move past the whole rect must be declined")
	}
}

func TestScrollPixelsCarriesPendingDamage(t *testing.T) {
	w, s, r := stripesWindow(t)
	// Damage at content rows 100..110 that has not been painted yet.
	s.off = 0
	w.InvalidateRect(Rect{X: 0, Y: 100, W: 800, H: 10})
	if !w.ScrollPixels(s.Bounds(), 0, -40) {
		t.Fatal("declined")
	}
	s.off = 40
	w.Step()
	got := r.Snapshot()
	w2, s2, r2 := stripesWindow(t)
	s2.off = 40
	w2.Invalidate()
	w2.Step()
	if !bytes.Equal(got.Pix, r2.Snapshot().Pix) {
		t.Fatal("pending damage was not carried along with the move")
	}
}

func TestDirtyRectsPaintSeparately(t *testing.T) {
	w, _, _ := stripesWindow(t)
	w.InvalidateRect(Rect{X: 0, Y: 0, W: 800, H: 20})
	w.InvalidateRect(Rect{X: 0, Y: 580, W: 800, H: 20})
	w.Step()
	fr := w.RecentFrames(1)
	if len(fr) != 1 {
		t.Fatal("no frame recorded")
	}
	// Two 800x20 strips at 2x: 2*1600*40 px, not the 800x600 bounding box.
	if fr[0].Dirty > 2*1600*44 {
		t.Fatalf("repainted %d px, want only the two strips", fr[0].Dirty)
	}
}

// A moved rect whose edges fall inside a physical pixel only moves the
// whole pixels inside it; the partly covered edge pixels must be
// repainted, or they keep the old content (go-code: a sliver of a git
// change stripe left behind at the editor's left edge while scrolling).
func TestScrollPixelsRepaintsFractionalEdges(t *testing.T) {
	w, s, r := stripesWindow(t)
	rect := Rect{X: 0.25, Y: 0.25, W: 799.5, H: 599.5} // 0.5 px in from each side at 2x
	if !w.ScrollPixels(rect, 0, -30) {
		t.Fatal("declined")
	}
	s.off = 30
	w.Step()
	got := r.Snapshot()
	w2, s2, r2 := stripesWindow(t)
	s2.off = 30
	w2.Invalidate()
	w2.Step()
	if !bytes.Equal(got.Pix, r2.Snapshot().Pix) {
		t.Fatal("edge pixels the move snapped away kept their old content")
	}
}

// Past maxContentDirty, content damage is merged (Chromium's
// InvalidationRegion simplifies to bounds) instead of counting the whole
// content as damaged: five antd spinners animate 26 small boxes a frame,
// and "all" re-rasterized every content tile every frame.
func TestContentDirtyMergesPastLimit(t *testing.T) {
	w := NewTestWindow(Size{W: 800, H: 600})
	var want []Rect
	for i := 0; i < 26; i++ {
		r := Rect{X: float32(30 * i), Y: float32(10 * (i % 3)), W: 12, H: 12}
		want = append(want, r)
		w.noteContentDirty(r)
	}
	rects, all := w.ContentDirty()
	if all {
		t.Fatal("26 small rects escalated to all-content damage")
	}
	if len(rects) > maxContentDirty {
		t.Fatalf("%d rects kept, cap %d", len(rects), maxContentDirty)
	}
	for _, r := range want {
		covered := false
		for _, d := range rects {
			if rectContains(d, r) {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("damage %v not covered by %v", r, rects)
		}
	}
	// A rect inside an earlier one adds nothing.
	n := len(rects)
	w.noteContentDirty(Rect{X: 1, Y: 1, W: 2, H: 2})
	if rects, _ := w.ContentDirty(); len(rects) != n {
		t.Errorf("contained rect grew the list to %d", len(rects))
	}
}

// The damage rectangles a CPU frame reports (and a page host copies) cover
// every pixel that changed — including what a ScrollPixels moved between
// two separate paint clips, which lies inside their bounding box but in
// neither clip (react.dev showed stale content there).
func TestFrameDamageRectsCoverScrollPixels(t *testing.T) {
	w, s, r := stripesWindow(t)
	before := r.Snapshot()
	if !w.ScrollPixels(Rect{X: 0, Y: 200, W: 800, H: 200}, 0, -30) {
		t.Fatal("ScrollPixels declined")
	}
	w.InvalidateRect(Rect{X: 10, Y: 10, W: 20, H: 20})
	w.InvalidateRect(Rect{X: 700, Y: 550, W: 20, H: 20})
	s.off = 3 // repaints change the two small areas too
	w.Step()
	after := r.Snapshot()
	rects := r.FrameDamageRects()
	if rects == nil {
		rects = []image.Rectangle{r.FrameDamage()}
	}
	b := after.Bounds()
	missed := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if before.RGBAAt(x, y) == after.RGBAAt(x, y) {
				continue
			}
			in := false
			for _, d := range rects {
				if image.Pt(x, y).In(d) {
					in = true
					break
				}
			}
			if !in {
				missed++
			}
		}
	}
	if missed > 0 {
		t.Fatalf("%d changed pixels outside the damage rectangles %v", missed, rects)
	}
}
