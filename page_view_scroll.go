package qui

import (
	"image"
	"log"
	"math"
	"os"
	"sync/atomic"
)

// UI-thread scrolling (RFC 0005 §3.3, P3). A wheel over a composited scroll
// layer moves its committed tiles right away — no page thread involved —
// and tells the page the new offset; until a commit shows the page caught
// up, PageView draws the tiles moved by the difference. A wheel over a slow
// region (a scroller the page did not composite) goes to the page.

// viewLayer is one committed scroll layer and the offset the UI shows.
type viewLayer struct {
	f    ScrollLayerFrame
	ui   Point  // logical offset on screen
	sent uint64 // last SetScrollLayerOffset sequence number sent
}

// delta is how far, in whole device pixels, the screen is ahead of the
// committed frame.
func (l *viewLayer) delta() image.Point {
	s := l.f.Scale
	if s <= 0 {
		s = 1
	}
	return image.Pt(int(math.Round(float64((l.ui.X-l.f.Offset.X)*s))), int(math.Round(float64((l.ui.Y-l.f.Offset.Y)*s))))
}

// adoptLayers takes a commit's layers. A layer the page has caught up on
// shows the page's offset (a script may have scrolled since); one with
// UI scrolls still in flight keeps the UI offset. It returns the device
// areas whose picture changed because of that: moved, where a layer whose
// content is in the frame is (or was) shown ahead of it, and holes, where
// the content of a hole layer changed.
func (v *PageView) adoptLayers(fs []ScrollLayerFrame) (dirty, holes []image.Rectangle) {
	old := map[any]*viewLayer{}
	for _, l := range v.layers {
		old[l.f.Key] = l
	}
	v.layers = v.layers[:0]
	for _, f := range fs {
		l := &viewLayer{f: f, ui: f.Offset}
		o := old[f.Key]
		if o != nil {
			wasMoved := o.delta() != image.Point{}
			if o.sent > f.Applied {
				l.ui, l.sent = clampOffset(o.ui, f.Max), o.sent
			}
			if (wasMoved || l.delta() != (image.Point{})) && !f.Hole && !o.f.Hole {
				dirty = append(dirty, f.Viewport, o.f.Viewport)
			}
		}
		// A hole layer's content is not in the frame: its changes are not
		// in the frame's damage either.
		if f.Hole || o != nil && o.f.Hole {
			holes = append(holes, holeDirty(o, l)...)
		}
		delete(old, f.Key)
		v.layers = append(v.layers, l)
	}
	for _, o := range old {
		if o.f.Hole {
			holes = append(holes, o.f.Viewport)
		}
	}
	return dirty, holes
}

func clampOffset(p, max Point) Point {
	return Point{X: min(max.X, p.X*boolf(p.X > 0)), Y: min(max.Y, p.Y*boolf(p.Y > 0))}
}

func boolf(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// containerShift is how far the screen has moved layer i's committed
// viewport: the delta of the innermost composited layer around it.
func (v *PageView) containerShift(i int) image.Point {
	l := v.layers[i]
	for j := i - 1; j >= 0; j-- {
		p := v.layers[j]
		if p.f.Composited && p.f.Depth < l.f.Depth && l.f.Viewport.In(p.f.Viewport) {
			return p.delta().Add(v.containerShift(j))
		}
	}
	return image.Point{}
}

// scrollLayer handles a wheel at page-logical (x, y): it scrolls the
// innermost layer under the pointer that can move in that direction and
// reports true, or false when the page must handle the wheel (a slow
// region, or nothing composited can scroll).
func (v *PageView) scrollLayer(e MouseEvent, x, y float64) bool {
	if debugPageView {
		for _, l := range v.layers {
			log.Printf("qui/pageview: wheel at %.0f,%.0f layer vp=%v off=%v max=%v comp=%v tiles=%d", x, y, l.f.Viewport, l.ui, l.f.Max, l.f.Composited, len(l.f.Tiles))
		}
	}
	if len(v.layers) == 0 {
		return false
	}
	s := v.pageScale()
	p := image.Pt(int(x*float64(s)), int(y*float64(s)))
	precise := e.PreciseScroll || e.ScrollPhase != GesturePhaseNone
	for i := len(v.layers) - 1; i >= 0; i-- {
		l := v.layers[i]
		vp := l.f.Viewport.Sub(v.containerShift(i))
		if !p.In(vp) {
			continue
		}
		step := l.f.WheelStep
		if precise {
			step = l.f.PreciseScale
		}
		d := Point{X: -e.DeltaX * step, Y: -e.DeltaY * step}
		if l.f.Max.X <= 0 {
			d.X = 0
		}
		if l.f.Max.Y <= 0 {
			d.Y = 0
		}
		next := clampOffset(Point{X: l.ui.X + d.X, Y: l.ui.Y + d.Y}, l.f.Max)
		if next == l.ui {
			continue // at its end on this axis: the wheel chains outward
		}
		if !l.f.Composited {
			return false // only the page can scroll it
		}
		l.ui = next
		fpsNoteWheel()
		v.layerSeq++
		l.sent = v.layerSeq
		v.host.SetScrollLayerOffset(l.f.Key, next.X, next.Y, l.sent)
		v.syncOverlayMoves()
		if l.f.Hole && v.gpuActive() && !v.anyMovedInFrame() {
			// The same tiles at a new place: a new scene, nothing
			// painted.
			v.sceneChanged()
			return true
		}
		v.tiles.stale = true
		v.invalidateDevice(vp)
		return true
	}
	return false
}

// anyMovedInFrame reports whether a layer whose content is in the frame
// (or in a hole layer's tiles) is shown ahead of it: the 2D layer draws it
// (drawMovedLayers).
func (v *PageView) anyMovedInFrame() bool {
	for _, l := range v.layers {
		if l.f.Composited && !l.f.Hole && l.delta() != (image.Point{}) {
			return true
		}
	}
	return false
}

// overlayMoveOf is the holder of key's move: the page's overlay draw of
// that key reads it every time it runs.
func (v *PageView) overlayMoveOf(key any) *atomic.Pointer[overlayMove] {
	p := v.overlayMoves[key]
	if p == nil {
		if v.overlayMoves == nil {
			v.overlayMoves = map[any]*atomic.Pointer[overlayMove]{}
		}
		p = &atomic.Pointer[overlayMove]{}
		v.overlayMoves[key] = p
	}
	return p
}

// syncOverlayMoves publishes, for the overlay draws that show scrolled
// content (ScrollLayerFrame.OverlayKeys), how far the UI thread shows
// their scroller ahead of the committed frame — so an animated layer
// composited over the 2D layer moves with the tiles under it instead of
// staying where the page last drew it. After a commit or a UI scroll.
func (v *PageView) syncOverlayMoves() {
	moved := map[any]bool{}
	for i, l := range v.layers {
		if !l.f.Composited || len(l.f.OverlayKeys) == 0 {
			continue
		}
		cs := v.containerShift(i)
		total := l.delta().Add(cs)
		if total == (image.Point{}) {
			continue
		}
		mv := &overlayMove{shift: total, clip: l.f.Viewport.Sub(cs)}
		if !l.f.Hole {
			// The fixed boxes are in the 2D layer under the overlay: it
			// is cut around them. (Over a hole layer the view draws them
			// again above the overlay: page_view_hole.go.)
			for _, cl := range l.f.CoverLayers {
				mv.holes = append(mv.holes, cl.Rect.Sub(cs))
			}
			for _, cv := range l.f.Covers {
				mv.holes = append(mv.holes, cv.Sub(cs))
			}
		}
		for _, k := range l.f.OverlayKeys {
			v.overlayMoveOf(k).Store(mv)
			moved[k] = true
		}
	}
	for k, p := range v.overlayMoves {
		if moved[k] {
			continue
		}
		p.Store(nil)
		live := false
		for _, d := range v.draws {
			if d.Key == k {
				live = true
				break
			}
		}
		if !live {
			delete(v.overlayMoves, k)
		}
	}
}

// toLogical maps page device rectangles to the view's canvas.
func (v *PageView) toLogical(r image.Rectangle) Rect {
	s := v.pageScale()
	b := v.Bounds()
	return Rect{X: b.X + float32(r.Min.X)/s, Y: b.Y + float32(r.Min.Y)/s, W: float32(r.Dx()) / s, H: float32(r.Dy()) / s}
}

// drawMovedLayers draws the composited layers whose content is in the
// frame (or in the tiles of a hole layer around them) and which the UI has
// scrolled ahead of it: background, tiles at the UI offset, then what
// paints over the content — the fixed / sticky boxes from their own
// layers, and the rectangles that have none (scrollbars) copied from where
// they were. Hole layers are not drawn here: they are composited on every
// frame (page_view_hole.go).
func (v *PageView) drawMovedLayers(c Canvas) {
	if !v.hasFrame {
		return
	}
	toLogical := v.toLogical
	for i, l := range v.layers {
		if !l.f.Composited || l.f.Hole {
			continue
		}
		d := l.delta()
		shift := v.containerShift(i)
		nested := v.inHole(i)
		if d == (image.Point{}) && (shift == (image.Point{}) || nested) {
			// Where the commit showed it — or moved with the hole layer
			// whose tiles hold it.
			continue
		}
		p := v.place(i)
		vp := p.vp
		if debugRemotePage {
			if n := p.missingTiles(vp); n > 0 {
				logRemote("moved layer %v delta=%v shift=%v vp=%v: %d tiles missing (of %d held), background shows", l.f.Key, d, shift, vp, n, len(l.f.Tiles))
			}
		}
		depth := c.Save()
		c.ClipRect(toLogical(vp))
		p.drawContent(c, toLogical, vp)
		for _, cl := range l.f.CoverLayers {
			if bf, ok := c.(backdropCanvas); ok {
				for _, bd := range cl.Backdrops {
					var shape *Path
					if bd.Shape != nil {
						shape = logicalPath(movedDevicePath(bd.Shape, shift), toLogical)
					}
					bf.BackdropFilter(toLogical(bd.Rect.Sub(shift)), shape, bd.Filter)
				}
			}
			c.DrawImage(cl.Image, toLogical(cl.Rect.Sub(shift)))
		}
		for _, cv := range l.f.Covers {
			if nested {
				// In the tiles of the layer around it.
				for j := i - 1; j >= 0; j-- {
					if o := v.layers[j]; o.f.Hole && o.f.Composited && l.f.Viewport.In(o.f.Viewport) {
						v.place(j).drawContent(c, toLogical, cv.Sub(shift))
						break
					}
				}
				continue
			}
			v.frame.drawRect(cv, func(sub *image.RGBA, at image.Rectangle) {
				c.DrawImage(sub, toLogical(at.Sub(shift)))
			})
		}
		if nested {
			// What the frame paints over the hole layer is over this too.
			v.frame.drawRect(vp, func(sub *image.RGBA, at image.Rectangle) {
				c.DrawImage(sub, toLogical(at))
			})
		}
		c.RestoreTo(depth)
	}
}

// movedDevicePath is p moved by -shift.
func movedDevicePath(p *Path, shift image.Point) *Path {
	if shift == (image.Point{}) {
		return p
	}
	out := NewPath()
	for _, poly := range p.Flatten(func(q Point) Point { return Point{X: q.X - float32(shift.X), Y: q.Y - float32(shift.Y)} }) {
		for i, q := range poly {
			if i == 0 {
				out.MoveTo(q.X, q.Y)
			} else {
				out.LineTo(q.X, q.Y)
			}
		}
		out.Close()
	}
	return out
}

// debugPageView (QUI_DEBUG_PAGEVIEW=1) logs PageView's UI-thread scrolling.
var debugPageView = os.Getenv("QUI_DEBUG_PAGEVIEW") != ""
