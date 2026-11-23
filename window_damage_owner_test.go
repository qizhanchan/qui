package qui

import "testing"

type keeperBox struct{ *Container }

func (keeperBox) KeepsOffscreenContent() bool { return true }

func newKeeper(kids ...Widget) keeperBox {
	k := keeperBox{NewContainer(AbsoluteLayout{}, kids...)}
	k.SetSelf(k)
	for _, c := range kids {
		c.SetParent(k)
	}
	return k
}

// Content damage belongs to the retained layers that hold its source
// (Chromium records raster invalidations on the painting layer): a
// sibling keeper does not take it, an outer keeper holding the inner one
// does, and damage of unknown origin goes to every keeper.
func TestContentDirtyForOwners(t *testing.T) {
	inA, inB, outside := NewContainer(AbsoluteLayout{}), NewContainer(AbsoluteLayout{}), NewContainer(AbsoluteLayout{})
	a := newKeeper(inA)
	b := newKeeper(inB)
	outer := newKeeper(a)
	root := NewContainer(AbsoluteLayout{}, outer, b, outside)
	for _, c := range []Widget{outer, b, outside} {
		c.SetParent(root)
	}
	w := NewTestWindow(Size{W: 400, H: 300})
	w.SetRoot(root)
	w.resetDirty()

	ra, rb, ro, ru := Rect{X: 1, Y: 1, W: 5, H: 5}, Rect{X: 20, Y: 1, W: 5, H: 5}, Rect{X: 40, Y: 1, W: 5, H: 5}, Rect{X: 60, Y: 1, W: 5, H: 5}
	w.withDamageSource(inA, func() { w.InvalidateRect(ra) })
	w.withDamageSource(inB, func() { w.InvalidateRect(rb) })
	w.withDamageSource(outside, func() { w.InvalidateRect(ro) })
	w.InvalidateRect(ru) // unknown source

	has := func(rects []Rect, r Rect) bool {
		for _, d := range rects {
			if d == r {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		name   string
		keeper Widget
		want   map[Rect]bool
	}{
		{"a", a, map[Rect]bool{ra: true, ru: true}},
		{"b", b, map[Rect]bool{rb: true, ru: true}},
		{"outer", outer, map[Rect]bool{ra: true, ru: true}},
	} {
		got, all := w.ContentDirtyFor(c.keeper)
		if all {
			t.Fatalf("%s: all", c.name)
		}
		for _, r := range []Rect{ra, rb, ro, ru} {
			if has(got, r) != c.want[r] {
				t.Errorf("%s: has %v = %v, want %v (got %v)", c.name, r, has(got, r), c.want[r], got)
			}
		}
	}
}
