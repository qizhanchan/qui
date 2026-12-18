package htmlcss

import (
	"math"
	"strings"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Element scroll positions (cssom-view §scrollLeft / §scrollTo) and the
// snap positions of CSS Scroll Snap 1 they settle on.
//
// A scroll container is backed by a widgets.ScrollView: its main-axis
// offset is X for a horizontal view (overflow-x scrolls) and Y for a
// vertical one, whose CrossScroll offset is X.

// ScrollPosition is the element's scroll offset — scrollLeft, scrollTop.
// Zero for an element that is not a scroll container.
func (e *El) ScrollPosition() (x, y float32) {
	sv := e.scrollViewIfScrolls()
	if sv == nil {
		return 0, 0
	}
	if sv.Orientation == widgets.ScrollHorizontal {
		return sv.ScrollOffset(), 0
	}
	return sv.ScrollX(), sv.ScrollOffset()
}

// ScrollMax is the largest scroll offset on each axis (scrollWidth −
// clientWidth once laid out).
func (e *El) ScrollMax() (x, y float32) {
	sv := e.scrollViewIfScrolls()
	if sv == nil {
		return 0, 0
	}
	if sv.Orientation == widgets.ScrollHorizontal {
		return sv.MaxScroll(), 0
	}
	return sv.MaxScrollX(), sv.MaxScroll()
}

// ScrollBehaviorSmooth reports `scroll-behavior: smooth` on the element:
// what a script's scroll with behavior "auto" does.
func (e *El) ScrollBehaviorSmooth() bool {
	return e.lastCS != nil && strings.TrimSpace(strings.ToLower(e.lastCS.raw["scroll-behavior"])) == "smooth"
}

// SetScrollPosition scrolls the element to (x, y) — Element.scrollTo. The
// position is clamped and, in a snap container, moved to the snap
// position the scroll settles on (css-scroll-snap-1 §6.2). With smooth
// the offset animates there over a few hundred milliseconds; any earlier
// smooth scroll of this element is replaced.
func (e *El) SetScrollPosition(x, y float32, smooth bool) {
	sv := e.scrollViewIfScrolls()
	if sv == nil {
		return
	}
	mx, my := e.ScrollMax()
	x = clampScroll(x, mx)
	y = clampScroll(y, my)
	x, y = e.snapScrollPosition(x, y)
	e.stopSmoothScroll()
	cx, cy := e.ScrollPosition()
	if cx == x && cy == y {
		return
	}
	win := e.Window()
	if !smooth || win == nil {
		e.applyScrollPosition(x, y)
		return
	}
	a := &smoothScroll{e: e, fx: cx, fy: cy, tx: x, ty: y, dur: smoothScrollDuration(x-cx, y-cy)}
	e.scrMut().smoothScroll = a
	win.RegisterAnimator(a)
}

// SetOnScroll registers fn to run whenever the element's scroll offset
// changes — by script, by the user or by a smooth scroll's step (the
// DOM's scroll event source).
func (e *El) SetOnScroll(fn func()) {
	e.onScroll = fn
}

func (e *El) wireScrollHook() {
	e.scr().scrollView.OnScroll = func() {
		if e.onScroll != nil {
			e.onScroll()
		}
		if !e.scr().applyingScroll {
			e.scheduleSnap()
		}
	}
}

// snapSettle is how long a user scroll must have been still before a snap
// container settles on a snap position (the wheel / trackpad gesture has
// ended; Chrome snaps at scroll end).
const snapSettle = 150 * time.Millisecond

// scheduleSnap arranges for a user-scrolled snap container to settle on
// its snap position once the scrolling stops.
func (e *El) scheduleSnap() {
	cs := e.lastCS
	if cs == nil {
		return
	}
	if t := strings.TrimSpace(cs.raw["scroll-snap-type"]); t == "" || t == "none" {
		return
	}
	e.scrMut().lastUserScroll = time.Now()
	if e.scr().snapPending {
		return
	}
	win := e.Window()
	if win == nil {
		return
	}
	if e.scr().snapPending != true {
		e.scrMut().snapPending = true
	}
	win.RegisterAnimator(&snapSettler{e: e})
}

type snapSettler struct {
	e       *El
	stopped bool
}

func (a *snapSettler) Tick(now time.Time) (qui.Rect, bool) {
	e := a.e
	if a.stopped {
		if e.scr().snapPending != false {
			e.scrMut().snapPending = false
		}
		return qui.Rect{}, true
	}
	if now.Sub(e.scr().lastUserScroll) < snapSettle {
		return qui.Rect{}, false
	}
	if e.scr().snapPending != false {
		e.scrMut().snapPending = false
	}
	if e.scr().smoothScroll == nil && e.scrollViewIfScrolls() != nil {
		x, y := e.ScrollPosition()
		e.SetScrollPosition(x, y, true)
	}
	return qui.Rect{}, true
}

func (a *snapSettler) Stop() { a.stopped = true }

func (e *El) scrollViewIfScrolls() *widgets.ScrollView {
	if e == nil || !e.overflowScroll || e.scr().scrollView == nil {
		return nil
	}
	return e.scr().scrollView
}

func (e *El) applyScrollPosition(x, y float32) {
	if e.scr().applyingScroll != true {
		e.scrMut().applyingScroll = true
	}
	defer func() {
		if e.scr().applyingScroll != false {
			e.scrMut().applyingScroll = false
		}
	}()
	sv := e.scr().scrollView
	if sv.Orientation == widgets.ScrollHorizontal {
		sv.ScrollTo(x)
		return
	}
	sv.ScrollToX(x)
	sv.ScrollTo(y)
}

func clampScroll(v, maxV float32) float32 {
	if v != v || v < 0 { // NaN → 0, as the DOM's unrestricted double conversion
		return 0
	}
	return min(v, maxV)
}

// smoothScrollDuration follows the shape of Chrome's programmatic smooth
// scroll curve: longer for longer distances, within [150ms, 500ms].
func smoothScrollDuration(dx, dy float32) time.Duration {
	d := math.Hypot(float64(dx), float64(dy))
	ms := math.Sqrt(d) * 15
	return time.Duration(min(max(ms, 150), 500) * float64(time.Millisecond))
}

type smoothScroll struct {
	e              *El
	fx, fy, tx, ty float32
	dur            time.Duration
	start          time.Time
	stopped        bool
}

func (a *smoothScroll) Tick(now time.Time) (qui.Rect, bool) {
	if a.stopped {
		return qui.Rect{}, true
	}
	if a.start.IsZero() {
		a.start = now
	}
	t := float32(1)
	if a.dur > 0 {
		t = float32(now.Sub(a.start)) / float32(a.dur)
	}
	done := t >= 1
	if done {
		t = 1
	}
	// ease-in-out
	k := t * t * (3 - 2*t)
	a.e.applyScrollPosition(a.fx+(a.tx-a.fx)*k, a.fy+(a.ty-a.fy)*k)
	if done && a.e.scr().smoothScroll == a {
		if a.e.scr().smoothScroll != nil {
			a.e.scrMut().smoothScroll = nil
		}
	}
	return qui.PaintBoundsInWindow(a.e), done
}

func (a *smoothScroll) Stop() { a.stopped = true }

func (e *El) stopSmoothScroll() {
	if a := e.scr().smoothScroll; a != nil {
		a.stopped = true
		if e.scr().smoothScroll != nil {
			e.scrMut().smoothScroll = nil
		}
		if win := e.Window(); win != nil {
			win.UnregisterAnimator(a)
		}
	}
}

// --- scroll snap ---

// snapScrollPosition moves (x, y) to the snap position a scroll ending
// there settles on: per axis the closest snap position, always under
// `mandatory`, under `proximity` only when it is near (css-scroll-snap-1
// §6.2; Chrome's proximity range is a third of the scrollport).
func (e *El) snapScrollPosition(x, y float32) (float32, float32) {
	cs := e.lastCS
	if cs == nil {
		return x, y
	}
	typ := strings.Fields(strings.ToLower(cs.raw["scroll-snap-type"]))
	if len(typ) == 0 || typ[0] == "none" {
		return x, y
	}
	axis, strict := typ[0], len(typ) > 1 && typ[1] == "mandatory"
	snapX := axis == "x" || axis == "both" || axis == "inline"
	snapY := axis == "y" || axis == "both" || axis == "block"
	if !snapX && !snapY {
		return x, y
	}
	sv := e.scr().scrollView
	port := sv.Bounds()
	mx, my := e.ScrollMax()
	var candX, candY []float32
	var visit func(w qui.Widget)
	visit = func(w qui.Widget) {
		for _, c := range childWidgets(w) {
			el, ok := c.(*El)
			if !ok {
				visit(c)
				continue
			}
			if el.DisplayNone() {
				continue
			}
			if ccs := el.lastCS; ccs != nil {
				if al := strings.Fields(strings.ToLower(ccs.raw["scroll-snap-align"])); len(al) > 0 {
					block, inline := al[0], al[0]
					if len(al) > 1 {
						inline = al[1]
					}
					b := el.Bounds()
					if v, ok := snapOffset(inline, b.X-port.X, b.W, port.W); ok && snapX {
						candX = append(candX, min(max(v, 0), mx))
					}
					if v, ok := snapOffset(block, b.Y-port.Y, b.H, port.H); ok && snapY {
						candY = append(candY, min(max(v, 0), my))
					}
				}
			}
			if !el.overflowScroll { // a nested scroll container snaps its own content
				visit(el)
			}
		}
	}
	if e.scr().scrollInner != nil {
		visit(e.scr().scrollInner)
	}
	pick := func(v float32, cands []float32, port float32) float32 {
		best, bestD := v, float32(math.MaxFloat32)
		for _, c := range cands {
			if d := abs32(c - v); d < bestD {
				best, bestD = c, d
			}
		}
		if bestD == math.MaxFloat32 || !strict && bestD > port/3 {
			return v
		}
		return best
	}
	if snapX {
		x = pick(x, candX, port.W)
	}
	if snapY {
		y = pick(y, candY, port.H)
	}
	return x, y
}

// snapOffset is the scroll offset that aligns a box at rel (from the
// unscrolled scrollport's start) of length size with a scrollport of
// length port.
func snapOffset(align string, rel, size, port float32) (float32, bool) {
	switch align {
	case "start":
		return rel, true
	case "end":
		return rel + size - port, true
	case "center":
		return rel + size/2 - port/2, true
	}
	return 0, false
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
