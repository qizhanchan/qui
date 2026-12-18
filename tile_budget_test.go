package qui

import "testing"

// The budget hands memory out by bin: what every owner draws now comes
// first, then the "soon" tiles, then the "far" ones — and a hidden
// window's budget is nothing at all.
func TestTileBudgetBins(t *testing.T) {
	w := &Window{}
	b := w.TileBudget()
	defer w.closeTileBudget()
	b.SetLimit(100)
	a, c := new(int), new(int)

	// Alone: everything asked for fits.
	if soon, far := b.Reserve(a, 20, 30, 40); soon != 30 || far != 40 {
		t.Fatalf("alone: soon %d far %d, want 30 40", soon, far)
	}
	// A second owner's "now" is not negotiable; its "soon" gets what is
	// left after every owner's now and the first one's soon — and nothing
	// is left for its far tiles.
	if soon, far := b.Reserve(c, 30, 40, 10); soon != 20 || far != 0 {
		t.Fatalf("second owner: soon %d far %d, want 20 0 (100 - 20 - 30 now, - 30 soon)", soon, far)
	}
	// The first owner asks again: its far tiles now come after the other's
	// soon tiles.
	if soon, far := b.Reserve(a, 20, 30, 40); soon != 30 || far != 0 {
		t.Fatalf("first owner, again: soon %d far %d, want 30 0", soon, far)
	}
	// What is drawn now may exceed the budget: nothing else is held then.
	if soon, far := b.Reserve(c, 200, 40, 10); soon != 0 || far != 0 {
		t.Fatalf("over budget: soon %d far %d, want 0 0", soon, far)
	}
	b.Release(c)
	if soon, far := b.Reserve(a, 20, 30, 40); soon != 30 || far != 40 {
		t.Fatalf("after the other owner left: soon %d far %d, want 30 40", soon, far)
	}
	if s := b.Stats(); s.Limit != 100 || s.Now != 20 || s.Soon != 30 || s.Far != 40 || s.Owners != 1 {
		t.Fatalf("stats %+v", s)
	}

	// Hidden: nothing, for anyone.
	b.mu.Lock()
	b.evicted = true
	b.mu.Unlock()
	if soon, far := b.Reserve(a, 20, 30, 40); soon != 0 || far != 0 {
		t.Fatalf("evicted: soon %d far %d, want 0 0", soon, far)
	}
	if s := b.Stats(); s.Limit != 0 || s.Now+s.Soon+s.Far != 0 || !s.Evicted {
		t.Fatalf("evicted stats %+v, want an empty budget of 0", s)
	}
}
