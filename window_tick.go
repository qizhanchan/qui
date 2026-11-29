package qui

import "time"

// Tickable is implemented by widgets that need per-frame state updates
// (cursor blink, ongoing animations, hover timers). Tick returns the
// region of the WINDOW that should be redrawn this frame, in window
// coordinates — map a widget-space rect with RectInWindow (a bare Bounds()
// is off by the scroll offset inside a ScrollView). An empty Rect means no
// change. A non-empty Rect is unioned into the window's dirty region and
// only those pixels are re-rasterized.
//
// Ticks are not on a fixed clock: an idle window is not Stepped at all
// (see window_idle.go). Returning a dirty rect keeps frames coming, so an
// animation needs nothing more. A Tickable that changes after a quiet
// stretch — a blink, a delayed reveal — must call Window.RequestTickAt
// with the moment it next needs a Tick, or it waits for the next event.
//
// Widgets that do not animate simply do not implement this interface.
type Tickable interface {
	Tick(now time.Time) Rect
}

// TickWidget invokes Tick on a widget. If the widget implements
// Tickable it is responsible for its own subtree (Container does this).
// Otherwise we walk ChildList() and recurse — that way any
// container-like widget (ScrollView, Frame, TabView, Dialog body, etc.)
// gets per-frame propagation by default, without each one having to
// remember to implement Tick + dispatch.
//
// Returns the union of dirty rects reported by the widget (or its
// children, in the fallback path). Zero Rect means nothing to repaint.
//
// A container that implements Tickable for its own animation owns its
// subtree's ticks, and should forward to each child through TickWidget
// rather than a bare Tickable assertion — the assertion skips a child
// that isn't Tickable itself (a ScrollView, a third-party container)
// along with everything under it.
func TickWidget(w Widget, now time.Time) Rect { return tickWidget(w, now) }

func tickWidget(w Widget, now time.Time) Rect {
	if w == nil {
		return Rect{}
	}
	if t, ok := w.(Tickable); ok {
		r := t.Tick(now)
		if debugDamage && !r.IsEmpty() {
			if _, isC := w.(*Container); !isC {
				if ww, ok := w.(interface{ Window() *Window }); ok && ww.Window() != nil {
					ww.Window().noteTickDamage("tick", nil, w, r)
				}
			}
		}
		if debugIdle && !r.IsEmpty() {
			if _, isC := w.(*Container); !isC {
				idleDebugTicker(w)
			}
		}
		return r
	}
	if l, ok := w.(childLister); ok {
		var dirty Rect
		for _, child := range l.ChildList() {
			dirty = dirty.Union(tickWidget(child, now))
		}
		return dirty
	}
	return Rect{}
}

// SelfTicker marks a Tickable whose own Tick does work (a caret blink, a
// hover fade, a smooth scroll) rather than only forwarding to children
// the way Container's does. A window keeps the SelfTickers mounted in it
// in a registry (like Blink's AnimationTimeline, which services only the
// animations that need an update and never walks the DOM): a Step that
// only painted — an animation frame of a web page with tens of thousands
// of boxes — ticks the registry instead of walking the whole tree. The
// full walk still runs for input, jobs that set tickWanted, layout,
// RequestTickAt deadlines and the one-second safety net, so a Tickable
// that does not declare itself keeps working, only less often.
type SelfTicker interface {
	Tickable
	TicksSelf()
}

// noteSelfTicker moves a mounted widget's registry entry from old to w.
func noteSelfTicker(widget Widget, old, w *Window) {
	st, ok := widget.(SelfTicker)
	if !ok || old == w {
		return
	}
	if old != nil {
		delete(old.selfTickers, st)
	}
	if w != nil {
		if w.selfTickers == nil {
			w.selfTickers = map[SelfTicker]struct{}{}
		}
		w.selfTickers[st] = struct{}{}
	}
}

// tickSelfTickers ticks the registered SelfTickers (skipping collapsed
// ones) and reports the union of their dirty rects.
func (w *Window) tickSelfTickers(now time.Time) Rect {
	var dirty Rect
	for st := range w.selfTickers {
		if wd, ok := st.(Widget); ok && isCollapsed(wd) {
			continue
		}
		r := st.Tick(now)
		if debugDamage && !r.IsEmpty() {
			wd, _ := st.(Widget)
			w.noteTickDamage("selftick", st, wd, r)
		}
		dirty = dirty.Union(r)
	}
	return dirty
}

// treeTickSafetyNet bounds how long the tree walk may be skipped, for
// Tickables that poll state without asking for a tick (see Tickable).
const treeTickSafetyNet = time.Second

// treeTickDue reports whether this Step walks the widget tree's
// Tickables. The walk visits every widget, which on a large document
// (a web page of tens of thousands of boxes) costs far more than the
// job that woke the loop — a page's setInterval that changes nothing
// would pay a full tree walk sixty times a second. Like a browser that
// runs its animation/lifecycle steps only when a frame was requested,
// the walk runs when something could have started or continued an
// animation: the last walk reported a change, a RequestTickAt deadline
// arrived, input was dispatched (tickWanted), or layout is dirty.
// Otherwise only the safety net keeps it going. Steps that merely paint
// (the last one rasterized, or this one has dirty paint) tick the
// SelfTicker registry instead.
func (w *Window) treeTickDue(now time.Time, frameWanted bool) bool {
	due := frameWanted || w.tickWanted ||
		w.root.IsLayoutDirty() || now.Sub(w.lastTreeTick) >= treeTickSafetyNet
	if due {
		w.tickWanted = false
		w.lastTreeTick = now
	}
	return due
}
