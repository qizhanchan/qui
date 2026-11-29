package qui

import (
	"image"
	"log"
	"math"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/render"
)

// Retained overlay draws across the page boundary (RFC 0005 P3).
//
// The page window's CPURenderer has the PageHost as its retained sink
// (renderer_cpu_sink.go) while the host can composite. Compositor-safe
// overlay draws — animated layers whose motion is a curve of time — are
// kept with the RetainedSet lifetime rules and committed with each frame;
// PageView re-queues them on the host window's canvas, offset to where it
// shows the page. The host's compositor thread then moves a CSS marquee
// while the page thread is busy, and while the host's UI thread is.

// PageRetainedDraw is one committed overlay draw. Bounds are page device
// pixels; Draw must only be run with the frame's Compositor.
type PageRetainedDraw struct {
	Key    any
	Bounds gfx.Rect
	Draw   func(Compositor)
	// Under: composited under the frame, through a hole the page cleared
	// (a video); otherwise an overlay over it.
	Under bool
	// Scene is the draw as data, for a host in another process
	// (PageHostConfig.OverlayScenes): what Draw would draw, by
	// OverlayScene.Draw.
	Scene *OverlayScene
	// Video (nonzero, with Under) is a video surface of a page in another
	// process: the host shows that surface's latest frame (its src part
	// at dst, page device pixels) — page_video.go.
	Video              uint64
	VideoSrc, VideoDst gfx.Rect
}

// retainedState is the page thread's side of the sink.
type retainedState struct {
	live   map[any]PageRetainedDraw
	queued map[any]PageRetainedDraw
	damage image.Rectangle
	// damageRects: the rectangles the frame repainted within damage (nil:
	// all of damage). A draw outside them was not painted again, so it is
	// not gone: two videos dirty in one frame span a third between them.
	damageRects []image.Rectangle
	changed     bool
	redraw      bool
	forget      []any
	// hostOK: the host canvas composites overlays (set by PageView).
	hostOK atomic.Bool
	// sinkOn: the renderer currently has the sink.
	sinkOn bool
}

// pageSink adapts PageHost to render.RetainedSink (page thread).
type pageSink struct{ h *PageHost }

func (s pageSink) RetainedBegin(damage image.Rectangle, rects []image.Rectangle) {
	st := &s.h.retained
	st.queued = map[any]PageRetainedDraw{}
	st.damage = damage
	st.damageRects = append(st.damageRects[:0], rects...)
}

func (s pageSink) QueueOverlay(key any, b gfx.Rect, fn func(render.Compositor)) {
	s.h.retained.queued[key] = PageRetainedDraw{Key: key, Bounds: b, Draw: fn}
}

func (s pageSink) QueueUnder(key any, b gfx.Rect, fn func(render.Compositor)) {
	s.h.retained.queued[key] = PageRetainedDraw{Key: key, Bounds: b, Draw: fn, Under: true}
}

func (s pageSink) QueueVideo(key any, b, src, dst gfx.Rect, id uint64) {
	s.h.retained.queued[key] = PageRetainedDraw{Key: key, Bounds: b, Under: true, Video: id, VideoSrc: src, VideoDst: dst}
}

func (s pageSink) RetainedEnd() {
	st := &s.h.retained
	for k, d := range st.live {
		if _, again := st.queued[k]; again {
			continue
		}
		if d.Under {
			// A draw under the frame (a video) lives until its owner
			// forgets it, as a video layer lives with its element in
			// Chromium (VideoFrameSubmitter submits frames apart from
			// paints): the page repaints its area without drawing it —
			// a composite-only frame from tiles, a damage rect over it —
			// and the picture vanished after a second (Bilibili). It
			// shows only through the hole its owner punches, so a stale
			// one is hidden by whatever paints there instead.
			continue
		}
		pb := image.Rect(int(d.Bounds.X), int(d.Bounds.Y), int(d.Bounds.X+d.Bounds.W+1), int(d.Bounds.Y+d.Bounds.H+1))
		if st.repainted(pb) {
			delete(st.live, k)
			st.changed = true
		}
	}
	if st.live == nil {
		st.live = map[any]PageRetainedDraw{}
	}
	for k, d := range st.queued {
		st.live[k] = d
		st.changed = true
	}
	st.queued = nil
}

// repainted reports whether the frame repainted any of pb.
func (st *retainedState) repainted(pb image.Rectangle) bool {
	if st.damage.Empty() {
		return true
	}
	if !st.damage.Overlaps(pb) {
		return false
	}
	if len(st.damageRects) == 0 {
		return true
	}
	for _, r := range st.damageRects {
		if r.Overlaps(pb) {
			return true
		}
	}
	return false
}

func (s pageSink) RetainedRedraw() { s.h.retained.redraw = true }
func (s pageSink) Forget(key any) {
	st := &s.h.retained
	st.forget = append(st.forget, key)
	if _, ok := st.live[key]; ok {
		delete(st.live, key)
		st.changed = true
	}
}

// syncRetainedSink gives the page renderer the sink exactly while the host
// can composite overlays. Page thread, before a Step.
func (h *PageHost) syncRetainedSink() {
	w := h.win
	if w == nil {
		return
	}
	want := h.retained.hostOK.Load()
	if want == h.retained.sinkOn {
		return
	}
	cr, ok := w.renderer.(*CPURenderer)
	if !ok {
		return
	}
	h.retained.sinkOn = want
	// With the sink the host replays the page's compositor-safe overlay
	// draws every refresh on its own (Window.driveCompositorOverlays).
	w.hostDrivesOverlays = want
	if want {
		cr.SetDescribedOverlays(h.overlayScenes)
		cr.SetRetainedSink(pageSink{h})
	} else {
		cr.SetRetainedSink(nil)
		h.retained.live = nil
		h.retained.changed = true
	}
	// Owners decide GPU or CPU at paint: repaint everything once.
	w.Invalidate()
}

// takeRetainedLocked moves the retained state into the commit. Page
// thread, frameMu held.
func (h *PageHost) takeRetainedLocked() {
	st := &h.retained
	if h.overlayScenes {
		// The draws as they are now: a bitmap that landed or a new curve
		// republishes the description without queueing the draw again.
		for k, d := range st.live {
			var sc *OverlayScene
			if od, ok := k.(OverlayDescriber); ok {
				sc = od.DescribeOverlay()
			}
			if sc != d.Scene {
				d.Scene = sc
				st.live[k] = d
				st.changed = true
			}
		}
	}
	if st.changed {
		draws := make([]PageRetainedDraw, 0, len(st.live))
		for _, d := range st.live {
			draws = append(draws, d)
		}
		h.draws = draws
		h.drawsSeq++
		st.changed = false
	}
	if st.redraw {
		h.redrawPending = true
		st.redraw = false
	}
	h.forgetPending = append(h.forgetPending, st.forget...)
	st.forget = nil
}

// SetHostCompositing tells the page whether the host canvas composites
// overlay draws (PageView sets it from what its canvas offers).
func (h *PageHost) SetHostCompositing(on bool) {
	if h.retained.hostOK.Swap(on) == on {
		return
	}
	if h.link != nil {
		// The page's process describes its overlay draws as data when the
		// host can composite them (OverlayScene).
		h.link.SetHostCompositing(on)
		return
	}
	h.thread.wake()
}

// pageDrawKey keys a page's draw on the host renderer.
type pageDrawKey struct {
	view *PageView
	key  any
}

// offsetCompositor runs a page draw on the host's Compositor, moved to
// where the PageView shows the page. It deliberately hides the host's
// TextureCompositor: page texture keys mean nothing to the host renderer.
type offsetCompositor struct {
	c      Compositor
	dx, dy float32
	// move: the draw shows content of a scroller the UI thread has
	// scrolled ahead of the committed frame (nil: it has not).
	move *overlayMove
}

// overlayMove is how the UI thread shows an overlay draw of scrolled
// content — an animated layer composited on the GPU — while its scroller
// is ahead of the page's commit: moved with the content by shift, and cut
// to where that content shows (the scroller's viewport, less the fixed
// boxes over it, which are in the 2D layer under the overlay). All in page
// device pixels; immutable once published (the draw may run on the
// compositor thread).
type overlayMove struct {
	shift image.Point
	clip  image.Rectangle
	holes []image.Rectangle
}

func (o offsetCompositor) mv(r gfx.Rect) gfx.Rect { r.X += o.dx; r.Y += o.dy; return r }

// each calls fn with the parts of a draw from src to dst (page device
// pixels) that show, placed on the host: all of it, or — moved — what is
// left of it inside the scroller's viewport and outside the fixed boxes.
func (o offsetCompositor) each(src, dst gfx.Rect, fn func(src, dst gfx.Rect) bool) bool {
	mv := o.move
	if mv == nil {
		return fn(src, o.mv(dst))
	}
	if dst.W <= 0 || dst.H <= 0 {
		return true
	}
	moved := gfx.Rect{X: dst.X - float32(mv.shift.X), Y: dst.Y - float32(mv.shift.Y), W: dst.W, H: dst.H}
	sx, sy := src.W/dst.W, src.H/dst.H
	parts := []gfx.Rect{moved.Intersect(pixelRect(mv.clip))}
	for _, h := range mv.holes {
		parts = subtractRect(parts, pixelRect(h))
	}
	ok := true
	for _, p := range parts {
		if p.W <= 0 || p.H <= 0 {
			continue
		}
		ps := gfx.Rect{X: src.X + (p.X-moved.X)*sx, Y: src.Y + (p.Y-moved.Y)*sy, W: p.W * sx, H: p.H * sy}
		ok = fn(ps, o.mv(p)) && ok
	}
	return ok
}

func pixelRect(r image.Rectangle) gfx.Rect {
	return gfx.Rect{X: float32(r.Min.X), Y: float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}
}

// subtractRect is every rectangle of parts less hole, as disjoint
// rectangles.
func subtractRect(parts []gfx.Rect, hole gfx.Rect) []gfx.Rect {
	var out []gfx.Rect
	for _, p := range parts {
		in := p.Intersect(hole)
		if in.W <= 0 || in.H <= 0 {
			out = append(out, p)
			continue
		}
		if in.Y > p.Y {
			out = append(out, gfx.Rect{X: p.X, Y: p.Y, W: p.W, H: in.Y - p.Y})
		}
		if b := in.Y + in.H; b < p.Y+p.H {
			out = append(out, gfx.Rect{X: p.X, Y: b, W: p.W, H: p.Y + p.H - b})
		}
		if in.X > p.X {
			out = append(out, gfx.Rect{X: p.X, Y: in.Y, W: in.X - p.X, H: in.H})
		}
		if r := in.X + in.W; r < p.X+p.W {
			out = append(out, gfx.Rect{X: r, Y: in.Y, W: p.X + p.W - r, H: in.H})
		}
	}
	return out
}

func (o offsetCompositor) DrawPixelBuffer(pb unsafe.Pointer, src, dst gfx.Rect) bool {
	return o.each(src, dst, func(s, d gfx.Rect) bool { return o.c.DrawPixelBuffer(pb, s, d) })
}

func (o offsetCompositor) DrawPixels(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst gfx.Rect) bool {
	return o.each(src, dst, func(s, d gfx.Rect) bool {
		return o.c.DrawPixels(key, version, pix, stride, w, h, bgra, s, d)
	})
}

// DrawPixelsEffect implements EffectCompositor when the host's compositor
// does: the mask moves with the draw.
func (o offsetCompositor) DrawPixelsEffect(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst gfx.Rect, fx render.PixelEffects) bool {
	ec, ok := o.c.(render.EffectCompositor)
	if !ok {
		return false
	}
	if fx.MaskPix != nil {
		if mv := o.move; mv != nil {
			fx.MaskRect.X -= float32(mv.shift.X)
			fx.MaskRect.Y -= float32(mv.shift.Y)
		}
		fx.MaskRect = o.mv(fx.MaskRect)
	}
	return o.each(src, dst, func(s, d gfx.Rect) bool {
		return ec.DrawPixelsEffect(key, version, pix, stride, w, h, bgra, s, d, fx)
	})
}

func (o offsetCompositor) DrawYUV420(key any, version uint64, planes [3]render.YUVPlane, m [9]float32, off, scale [3]float32, src, dst gfx.Rect) bool {
	return o.each(src, dst, func(s, d gfx.Rect) bool {
		return o.c.DrawYUV420(key, version, planes, m, off, scale, s, d)
	})
}

func (o offsetCompositor) FramebufferSize() gfx.Size { return o.c.FramebufferSize() }

func (o offsetCompositor) FrameTime() time.Time {
	if ft, ok := o.c.(render.FrameTimer); ok {
		return ft.FrameTime()
	}
	return time.Now()
}

// adoptDraws takes a commit's overlay draws. UI thread.
func (v *PageView) adoptDraws(u *PageCompositorFrame) {
	w := v.Window()
	if u.DrawsSeq != v.drawsSeq {
		for _, d := range v.draws {
			v.invalidateDevice(drawRect(d.Bounds))
		}
		v.draws, v.drawsSeq = u.Draws, u.DrawsSeq
		for _, d := range v.draws {
			v.invalidateDevice(drawRect(d.Bounds))
		}
	}
	if w == nil {
		return
	}
	for _, k := range u.Forget {
		w.ForgetRetainedDraw(k)
		w.ForgetRetainedDraw(pageDrawKey{view: v, key: k})
	}
	if u.Redraw && len(v.draws) > 0 {
		w.RequestGPURedraw()
	}
}

func drawRect(b gfx.Rect) image.Rectangle {
	return image.Rect(int(b.X), int(b.Y), int(b.X+b.W+1), int(b.Y+b.H+1))
}

// queueDraws re-queues the page's overlay draws on the host canvas, moved
// to where this view shows the page. A host canvas without compositor
// overlays tells the page to draw everything itself.
func (v *PageView) queueDraws(c Canvas) {
	cc, ok := c.(CompositorOverlayCanvas)
	rc, rok := c.(RetainedCompositorCanvas)
	// Every GPU-presenting canvas offers both; a canvas with overlays
	// only (tests) leaves the page's under draws out.
	if debugPageView && v.host.retained.hostOK.Load() != ok {
		log.Printf("qui/pageview: host canvas %T composites overlays: %v, under draws: %v", c, ok, rok)
	}
	v.host.SetHostCompositing(ok)
	if !ok || len(v.draws) == 0 {
		return
	}
	b := v.Bounds()
	m := c.CurrentMatrix()
	dx := float32(math.Round(float64(m.A*b.X + m.TX)))
	dy := float32(math.Round(float64(m.D*b.Y + m.TY)))
	s := v.pageScale()
	for _, d := range v.draws {
		fn := d.Draw
		bounds := d.Bounds
		bounds.X += dx
		bounds.Y += dy
		// The move is read when the draw runs: the UI thread scrolls
		// between two paints of this view.
		move := v.overlayMoveOf(d.Key)
		draw := func(c Compositor) { fn(offsetCompositor{c: c, dx: dx, dy: dy, move: move.Load()}) }
		key := pageDrawKey{view: v, key: d.Key}
		if !d.Under {
			cc.QueueCompositorOverlayDraw(key, bounds, draw)
			continue
		}
		if !rok {
			continue
		}
		// The page punched a hole for it, but the host painted the
		// frame over white: punch it again here.
		hole := Rect{X: b.X + d.Bounds.X/s, Y: b.Y + d.Bounds.Y/s, W: d.Bounds.W / s, H: d.Bounds.H / s}.Intersect(b)
		if hole.IsEmpty() {
			continue
		}
		c.ClearRect(hole)
		rc.QueueRetainedDraw(key, bounds, draw)
	}
}
