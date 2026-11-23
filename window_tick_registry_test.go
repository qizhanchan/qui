package qui

import (
	"testing"
	"time"
)

// walkTicker is a Tickable that only the tree walk reaches.
type walkTicker struct {
	BaseWidget
	ticks int
}

func (w *walkTicker) Tick(time.Time) Rect { w.ticks++; return Rect{} }

// selfTicker declares itself: painted frames tick it without a walk.
type selfTicker struct {
	walkTicker
}

func (*selfTicker) TicksSelf() {}

// A frame that only paints ticks the SelfTicker registry and skips the
// tree walk; input-free layout changes still walk.
func TestSelfTickerRegistry(t *testing.T) {
	f := newFakePlatformWindow()
	w := newWindowOnFake(f)
	w.initUIThreadOwnership()
	w.SetRenderer(NewCPURenderer())
	plain := &walkTicker{}
	plain.SetSelf(plain)
	self := &selfTicker{}
	self.SetSelf(self)
	inner := NewContainer(FlexLayout{}, plain, self)
	root := NewContainer(FlexLayout{}, inner)
	w.SetRoot(root)
	w.Invalidate()
	w.Step()
	if _, ok := w.selfTickers[self]; !ok || len(w.selfTickers) != 1 {
		t.Fatalf("registry = %v; want only the SelfTicker", w.selfTickers)
	}
	plain.ticks, self.ticks = 0, 0
	w.lastTreeTick = time.Now() // keep the safety net away
	w.Invalidate()              // paint only
	w.Step()
	if self.ticks != 1 || plain.ticks != 0 {
		t.Fatalf("paint-only frame: self ticks %d, walk ticks %d; want 1, 0", self.ticks, plain.ticks)
	}
	plain.ticks, self.ticks = 0, 0
	root.InvalidateLayout()
	w.Step()
	if plain.ticks != 1 || self.ticks != 1 {
		t.Fatalf("layout frame: self ticks %d, walk ticks %d; want a full walk", self.ticks, plain.ticks)
	}
	inner.RemoveChild(self)
	if len(w.selfTickers) != 0 {
		t.Fatalf("a removed SelfTicker stays registered: %v", w.selfTickers)
	}
}
