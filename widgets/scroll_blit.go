package widgets

import (
	"image"
	"math"
	"time"

	. "github.com/qizhanchan/qui"
)

// Scroll blitting (ScrollView.PixelScroll).
//
// A scroll that only moves the content does not need the content painted
// again: the window shifts the pixels it painted last frame
// (Window.ScrollPixels) and the frame repaints the strip the move exposed.
// What does NOT move with the content is repainted on top: the scrollbars
// (they sit in the view's own space) and the viewport-positioned boxes —
// a fixed header stays where it was on screen, a sticky one may stay or
// move — at their old place, at the place their stale copy was moved to,
// and at their new place.

// scrolled re-places the viewport boxes after the offset moved by (dx, dy)
// content units and invalidates what the move changed on screen.
func (s *ScrollView) scrolled(dx, dy float32) {
	if s.hostScrolling {
		s.hostScrollAt = time.Now()
	} else {
		s.hostScrollAt = time.Time{} // scrolled by the page: its frame is whole
	}
	var before []Rect
	blit := s.PixelScroll && s.Window() != nil
	if blit {
		for _, w := range s.vpBoxes {
			before = append(before, PaintBoundsInWindow(w))
		}
	}
	// Re-placing the boxes moves them over unchanged content. In a frame
	// that leaves the content to the host they are over the same
	// transparent pixels wherever they stay put on screen — the layout of
	// a stuck sticky header changes by the scroll, its place in the window
	// does not — so nothing is invalidated for the re-placement itself:
	// holeScrolled repaints the boxes that did move.
	if win := s.Window(); win != nil && blit && s.holed {
		win.WithoutInvalidation(s.placeViewportBoxes)
	} else if win != nil {
		win.CompositeOnly(s.placeViewportBoxes)
	} else {
		s.placeViewportBoxes()
	}
	if blit && s.holed {
		// The content is not in the frame (scroll_hole.go): no pixel of it
		// moves there.
		s.holeScrolled(dx, dy, before)
		return
	}
	if !blit || !s.blitScroll(dx, dy, before) {
		s.Invalidate()
		return
	}
	if win := s.Window(); win != nil {
		// A fixed / local background is drawn against the scroll offset:
		// repaint the part of it on screen (the part the move brings in
		// is on screen now, so it is repainted as it arrives). Its whole
		// extent would be page-sized damage on every scroll.
		vp := RectInWindow(s, s.viewportRect())
		for w := range s.scrollPainted {
			if r := PaintBoundsInWindow(w).Intersect(vp); !r.IsEmpty() {
				win.InvalidateRect(r)
			}
		}
	}
}

// blitScroll asks the window to move the viewport's pixels for an offset
// change of (dx, dy) content units; false when it can't (the caller then
// repaints the whole view).
func (s *ScrollView) blitScroll(dx, dy float32, before []Rect) bool {
	win := s.Window()
	vp := s.viewportRect()
	vpWin := RectInWindow(s, vp)
	// Only a plain translation up to the window: a scaled, rotated or
	// clipped viewport does not map pixel for pixel.
	if !near(vpWin.W, vp.W) || !near(vpWin.H, vp.H) {
		return false
	}
	z := s.zoomFactor()
	mx, my := -dx*z, -dy*z
	if !win.ScrollPixels(vpWin, mx, my) {
		return false
	}
	s.shiftCache(mx, my)
	// What follows repaints the same content in new composition: the
	// scrollbars over it and the viewport boxes' old place, the place
	// their stale copy moved to and their new place. Composite-only, so
	// the content cache (scroll_cache.go) supplies the content there.
	//
	// The scrollbars: both strips along the inner edges (a hovered overlay
	// bar is wider than its resting width, so take a generous strip).
	const barStrip = 2 * scrollBarThickness
	in := s.innerBounds()
	win.InvalidateCompositeRect(RectInWindow(s, Rect{X: in.X + in.W - barStrip, Y: in.Y, W: barStrip, H: in.H}))
	win.InvalidateCompositeRect(RectInWindow(s, Rect{X: in.X, Y: in.Y + in.H - barStrip, W: in.W, H: barStrip}))
	for i, w := range s.vpBoxes {
		// A box painted into the content tiles changes the content there.
		inval := win.InvalidateCompositeRect
		if s.inTiles(w) {
			inval = win.InvalidateRect
		}
		if i < len(before) {
			old := before[i]
			inval(old)
			inval(Rect{X: old.X + mx, Y: old.Y + my, W: old.W, H: old.H}.Intersect(vpWin))
		}
		inval(PaintBoundsInWindow(w))
	}
	return true
}

// shiftCache is a no-op: the content cache's tiles are in content space
// (scroll_cache.go), so a scroll moves where they land, not their pixels.
func (s *ScrollView) shiftCache(mx, my float32) {}

// shiftRGBA moves img's pixels by (dx, dy) in place; what moves out is
// lost, what is exposed keeps stale pixels (the caller re-renders it).
func shiftRGBA(img *image.RGBA, dx, dy int) bool {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if dx <= -w || dx >= w || dy <= -h || dy >= h {
		return false
	}
	rowBytes := (w - iabs(dx)) * 4
	srcX, dstX := 0, dx
	if dx < 0 {
		srcX, dstX = -dx, 0
	}
	if dy <= 0 { // moving up: copy rows top to bottom
		for y := 0; y < h+dy; y++ {
			s := (y-dy)*img.Stride + srcX*4
			d := y*img.Stride + dstX*4
			copy(img.Pix[d:d+rowBytes], img.Pix[s:s+rowBytes])
		}
	} else {
		for y := h - 1; y >= dy; y-- {
			s := (y-dy)*img.Stride + srcX*4
			d := y*img.Stride + dstX*4
			copy(img.Pix[d:d+rowBytes], img.Pix[s:s+rowBytes])
		}
	}
	return true
}

func iabs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.01 }

// SetPaintsWithScroll records that w's painting depends on the scroll
// offset (a fixed or local background): a scroll repaints it rather than
// moving its pixels. on=false removes it.
func (s *ScrollView) SetPaintsWithScroll(w Widget, on bool) {
	if on {
		if s.scrollPainted == nil {
			s.scrollPainted = map[Widget]struct{}{}
		}
		s.scrollPainted[w] = struct{}{}
	} else {
		delete(s.scrollPainted, w)
	}
}

// ViewportInContent is the visible viewport in the coordinate space its
// content lays out and paints in (unscrolled): the viewport rect moved
// by the scroll offsets.
func (s *ScrollView) ViewportInContent() Rect {
	vp := s.viewportRect()
	z := s.zoomFactor()
	vp.W, vp.H = vp.W/z, vp.H/z
	if s.Orientation == ScrollHorizontal {
		vp.X += s.scrollOff
	} else {
		vp.Y += s.scrollOff
		vp.X += s.scrollX
	}
	return vp
}

// ContentScroll is the scroll offset (x, y) of the content.
func (s *ScrollView) ContentScroll() Point {
	if s.Orientation == ScrollHorizontal {
		return Point{X: s.scrollOff}
	}
	return Point{X: s.scrollX, Y: s.scrollOff}
}
