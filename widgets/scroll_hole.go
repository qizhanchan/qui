package widgets

import (
	"image"
	"os"
	"slices"

	. "github.com/qizhanchan/qui"
)

// Holes for composited content (RFC 0007 C3).
//
// A ScrollView drawn straight into a page window's frame does not blit its
// content tiles there. It leaves its viewport transparent — a hole — and
// commits the tiles as a scroll layer the host composites under the frame,
// every frame (ScrollLayerFrame.Hole). The frame then holds only what does
// not scroll: the fixed and sticky boxes, the scrollbars, each with its own
// alpha. This is the shape of a compositor frame: the scrolled content is
// one layer, drawn from its tile resources at the current offset, and
// scrolling changes a transform instead of repainting — where the flat
// frame moved every visible pixel through the frame, a tile copy and a
// texture upload on each scroll step (Chromium: PictureLayerImpl appends
// TileDrawQuads under the scroll node's transform; nothing is rastered or
// uploaded for a scroll over ready tiles).
//
// QUI_SCROLL_HOLES=0 keeps the content in the frame.

var scrollHolesOff = os.Getenv("QUI_SCROLL_HOLES") == "0"

// holeWanted reports whether the frame canvas is painting can leave the
// viewport vp (device rectangle phys) to the host: a page window's own
// frame — not a recording, not an offscreen layer, where the hole would
// not reach the frame — in window space, and under an opaque rectangular
// fill, so that nothing painted before the content shows through it.
func (s *ScrollView) holeWanted(canvas Canvas, win *Window, vp Rect, phys image.Rectangle) bool {
	if scrollHolesOff || !win.WantsScrollLayers() {
		return false
	}
	// Only a view that commits a scroll layer (ScrollLayer: one that
	// scrolls) has its content composited under the frame: a hole in one
	// that does not leaves the host nothing to fill it with, and the page
	// showed black (a new tab, an error page, lite.cnn.com's root view,
	// whose page scrolls in a box inside it).
	if _, mx := s.layerOffsets(); mx.X <= 0 && mx.Y <= 0 {
		return false
	}
	ic, ok := canvas.(ImmediateCanvas)
	if !ok || !ic.RastersImmediately() {
		return false
	}
	ld, ok := canvas.(interface{ LayerDepth() int })
	if !ok || ld.LayerDepth() != 0 {
		return false
	}
	if bg, ok := s.viewportFill(); !ok || bg.A < 1 || s.Style().Radius > 0 {
		return false
	}
	return nearRect(phys, deviceRectOf(RectInWindow(s, vp), win.DevicePixelRatio()), 1)
}

// frameHole settles whether the frame this paint makes has a hole at phys.
// The frame is painted in parts (painted is this paint's clip, in device
// pixels): where it changes between holding the content and leaving a hole
// for it, a paint that does not cover the viewport would leave the two
// mixed, so that frame is kept from the host and all of it painted again
// (Window.HoldCommit).
func (s *ScrollView) frameHole(win *Window, want bool, phys, painted image.Rectangle) bool {
	if want == s.holed && (!want || phys == s.holePhys) {
		return want
	}
	if !phys.In(painted) || s.holed && !s.holePhys.In(painted) {
		win.HoldCommit()
	}
	s.holed, s.holePhys = want, phys
	if !want {
		s.holePhys = image.Rectangle{}
	}
	return want
}

// leaveHole is frameHole for a paint that draws the content directly.
func (s *ScrollView) leaveHole() {
	if !s.holed {
		return
	}
	s.holed, s.holePhys = false, image.Rectangle{}
	if win := s.Window(); win != nil {
		win.HoldCommit()
	}
}

// drawEvicted is drawCached for a window whose tiles are evicted (a hidden
// page: Window.TileBudget): the cache, the animated layers' bitmaps and the
// cover records are given back and nothing is rasterized. A frame that left
// the viewport to the host keeps that shape — the hole, and what paints
// over it — with a layer that has no tiles (ScrollLayer), so that a host
// still showing the page draws its background; otherwise the caller draws
// the content directly, as without a cache.
func (s *ScrollView) drawEvicted(canvas Canvas, effClip, vp Rect) bool {
	if s.cache != nil || s.gpuSet != nil || !s.evicted {
		// Tile buffers go to the collector, not the pool: the host may
		// still be drawing from the last commit's.
		s.dropCache()
		s.dropGPULayers()
		s.coverRasters = nil
		for _, l := range s.cacheLayers() {
			l.box.dropChildRasters()
		}
	}
	s.evicted = true
	if !s.holed {
		return false
	}
	canvas.ClearRect(vp)
	depth := canvas.Save()
	canvas.ClipRect(effClip)
	s.applyContentTransform(canvas)
	for _, w := range s.coverBoxes() {
		if !isWidgetHiddenOrCollapsed(w) {
			w.Draw(canvas)
		}
	}
	canvas.RestoreTo(depth)
	return true
}

// sameOnScreen reports whether two window rectangles cover the same
// pixels: a stuck box's place is its content position minus the scroll
// offset, equal before and after a scroll only up to float rounding.
func sameOnScreen(a, b Rect) bool {
	const eps = 1.0 / 64
	d := func(x, y float32) bool { return x-y <= eps && y-x <= eps }
	return d(a.X, b.X) && d(a.Y, b.Y) && d(a.X+a.W, b.X+b.W) && d(a.Y+a.H, b.Y+b.H)
}

// FrameHoleForTest reports whether the last paint left the viewport to the
// host.
func (s *ScrollView) FrameHoleForTest() bool { return s.holed }

// holeScrolled invalidates what a scroll by (dx, dy) content units changes
// in a frame that leaves the viewport to the host: nothing of the content
// is in it, so nothing moves — only what the frame itself draws there and
// which the scroll changes. before are the viewport boxes' paint bounds
// before they were re-placed.
//
// The flat frame moved every pixel of the viewport (Window.ScrollPixels)
// and repainted each fixed box over its new background; here a fixed box
// that stayed where it was is over the same transparent pixels as before,
// and is left alone — a scroll costs the page the scrollbar.
func (s *ScrollView) holeScrolled(dx, dy float32, before []Rect) {
	win := s.Window()
	z := s.zoomFactor()
	mx, my := -dx*z, -dy*z
	vpWin := RectInWindow(s, s.viewportRect())
	// The scrollbar thumbs, where they were and where they are — and with
	// them a paint of this view, which prepares the tiles for the new
	// offset and commits it. (Not the whole track: a strip down the
	// viewport's edge crosses every fixed header, which would then be
	// painted again on each scroll step for nothing.)
	const barStrip = 2 * scrollBarThickness
	const pad = 4
	in := s.innerBounds()
	painted := false
	thumbs := func(b ScrollBar, d float32) {
		now := b.Thumb()
		b.Offset -= d
		u := now.Union(b.Thumb())
		r := Rect{X: in.X + in.W - barStrip, Y: u.Y - pad, W: barStrip, H: u.H + 2*pad}
		if b.Horizontal {
			r = Rect{X: u.X - pad, Y: in.Y + in.H - barStrip, W: u.W + 2*pad, H: barStrip}
		}
		if r = r.Intersect(in); !r.IsEmpty() {
			win.InvalidateCompositeRect(RectInWindow(s, r))
			painted = true
		}
	}
	if s.hasBar() {
		if s.Orientation == ScrollHorizontal {
			thumbs(s.bar(), dx)
		} else {
			thumbs(s.bar(), dy)
		}
	}
	if s.hasXBar() {
		thumbs(s.barX(), dx)
	}
	if !painted {
		win.InvalidateCompositeRect(RectInWindow(s, Rect{X: in.X, Y: in.Y, W: 1, H: 1}))
	}
	moved := func(r Rect) Rect { return Rect{X: r.X - mx, Y: r.Y - my, W: r.W, H: r.H} }
	for i, w := range s.vpBoxes {
		now := PaintBoundsInWindow(w)
		if s.inTiles(w) {
			// Painted into the content tiles: it changes the content there.
			if i < len(before) {
				win.InvalidateRect(before[i])
				win.InvalidateRect(Rect{X: before[i].X + mx, Y: before[i].Y + my, W: before[i].W, H: before[i].H}.Intersect(vpWin))
			}
			win.InvalidateRect(now)
			continue
		}
		// Where it was on screen is what the last scroll found — not
		// before[i], which is the old placement seen through the new
		// offset (moved by the scroll, and clipped).
		was, known := s.holeBoxAt[w]
		if !known || !sameOnScreen(was, now) {
			// A sticky box that moved (or one not seen before).
			if known {
				win.InvalidateCompositeRect(was)
			} else if i < len(before) {
				// Not seen by a scroll yet: the frame holds it where it
				// was before this one — before[i] taken back by the
				// scroll — and the content under the old placement
				// through the new offset is new to the frame too.
				win.InvalidateCompositeRect(before[i])
				win.InvalidateCompositeRect(moved(before[i]).Intersect(vpWin))
			}
			win.InvalidateCompositeRect(now)
		}
		if s.holeBoxAt == nil {
			s.holeBoxAt = map[Widget]Rect{}
		}
		s.holeBoxAt[w] = now
	}
	if len(s.holeBoxAt) > len(s.vpBoxes) {
		for w := range s.holeBoxAt {
			if !slices.Contains(s.vpBoxes, w) {
				delete(s.holeBoxAt, w)
			}
		}
	}
	// What the frame draws of the content: the animated layers not
	// composited on the GPU, and those that are where something covers
	// them (anim_layer_gpu.go) — at the place they left and the one they
	// came to.
	for _, l := range s.cacheLayers() {
		now := PaintBoundsInWindow(l.box)
		was := moved(now)
		if gl := l.box.gpuLayer; gl != nil && s.gpuSet != nil && gl.set == s.gpuSet {
			for _, c := range s.gpuSet.coversWin {
				if c.Intersects(now) || c.Intersects(was) {
					win.InvalidateCompositeRect(c.Intersect(vpWin))
				}
			}
			continue
		}
		win.InvalidateCompositeRect(now.Intersect(vpWin))
		win.InvalidateCompositeRect(was.Intersect(vpWin))
	}
	// A fixed / local background is drawn against the scroll offset.
	for w := range s.scrollPainted {
		if r := PaintBoundsInWindow(w).Intersect(vpWin); !r.IsEmpty() {
			win.InvalidateRect(r)
		}
	}
}
