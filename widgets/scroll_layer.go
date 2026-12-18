package widgets

import (
	"image"
	"log"
	"math"
	"os"
	"slices"

	. "github.com/qizhanchan/qui"
)

// Scroll layers (RFC 0005 P3): a ScrollView in a page window (PageHost)
// commits its content cache's tiles with every frame, so the host's UI
// thread can scroll it while the page thread is busy. See
// qui/page_scroll_layer.go.

var _ ScrollLayerSource = (*ScrollView)(nil)

// nestedLayerWanted reports whether a nested scroller gets a content cache:
// in a page window, opted in, with a solid background to fill under moved
// tiles.
func (s *ScrollView) nestedLayerWanted() bool {
	if !s.NestedLayer || s.LayerBackground == nil {
		return false
	}
	w := s.Window()
	if w == nil || !w.WantsScrollLayers() {
		return false
	}
	_, ok := s.LayerBackground()
	return ok
}

// enclosingLayer is the nearest ancestor ScrollView whose cache the last
// frame composited: the space a nested layer's tiles were recorded in.
func (s *ScrollView) enclosingLayer() *ScrollView {
	for p := s.Parent(); p != nil; p = p.Parent() {
		if sv, ok := p.(*ScrollView); ok {
			if sv.cache != nil && sv.cache.committed {
				return sv
			}
			return nil
		}
	}
	return nil
}

// registerScrollLayer enrols s with a page window. Layout calls it.
func (s *ScrollView) registerScrollLayer() {
	if w := s.Window(); w != nil && w.WantsScrollLayers() {
		w.RegisterScrollLayer(s)
	}
}

// noteCommit records where the cache composited this frame: the frame a
// page commits shows the tiles at exactly this origin.
func (c *scrollCache) noteCommit(phys image.Rectangle, off image.Point, scroll Point) {
	c.commitPhys, c.commitOff, c.commitScroll, c.committed = phys, off, scroll, true
}

func (s *ScrollView) layerOffsets() (off, max Point) {
	if s.Orientation == ScrollHorizontal {
		return Point{X: s.scrollOff}, Point{X: s.maxScroll()}
	}
	off = Point{X: s.scrollX, Y: s.scrollOff}
	max = Point{Y: s.maxScroll()}
	if s.crossScrolls() {
		max.X = s.maxScrollX()
	}
	return off, max
}

// ScrollLayer implements ScrollLayerSource.
func (s *ScrollView) ScrollLayer() (ScrollLayerFrame, bool) {
	win := s.Window()
	if win == nil || s.Content == nil {
		return ScrollLayerFrame{}, false
	}
	scale := win.DevicePixelRatio()
	f := ScrollLayerFrame{Scale: scale, TileSize: contentTileSize}
	f.Offset, f.Max = s.layerOffsets()
	if f.Max.X <= 0 && f.Max.Y <= 0 {
		return f, false
	}
	f.Viewport = deviceRectOf(RectInWindow(s, s.viewportRect()), scale)
	if f.Viewport.Empty() {
		return f, false
	}
	z := s.zoomFactor()
	f.WheelStep = s.wheelStep() / z
	f.PreciseScale = preciseDeltaScale / z
	if bg, ok := s.viewportFill(); ok {
		f.Background = bg
	}
	if s.evicted && s.holed && s.cache == nil {
		// The window's tiles are evicted (a hidden page): the frame still
		// has its hole, and there is nothing to show in it but the
		// background.
		f.Composited, f.Hole = true, true
		f.Viewport = s.holePhys
		f.Tiles = map[image.Point]ScrollTile{}
		return f, true
	}
	c := s.cache
	// Composited only when the frame being committed showed the tiles at
	// the current offset. Drawn straight to the window, the tiles are in
	// window device space; drawn into an enclosing scroller's recording (a
	// nested layer), they are in that scroller's content device space and
	// map to the window through its origin.
	phys, origin := image.Rectangle{}, image.Point{}
	if c != nil {
		phys, origin = c.commitPhys, c.commitOff
		if !nearRect(phys, f.Viewport, 1) && s.NestedLayer {
			if p := s.enclosingLayer(); p != nil {
				phys = phys.Sub(p.cache.commitOff)
				origin = origin.Add(p.cache.commitOff)
				if bg, ok := s.LayerBackground(); ok {
					f.Background = bg
				}
			}
		}
	}
	if c == nil || !c.committed || c.content != s.Content || c.commitScroll != f.Offset ||
		!nearRect(phys, f.Viewport, 1) {
		if debugScrollLayers {
			if c == nil {
				log.Printf("qui/scroll-layer: %p not composited: no cache", s)
			} else {
				log.Printf("qui/scroll-layer: %p not composited: committed=%v content=%v scroll=%v/%v phys=%v/%v",
					s, c.committed, c.content == s.Content, c.commitScroll, f.Offset, c.commitPhys, f.Viewport)
			}
		}
		return f, true
	}
	f.Composited = true
	f.Viewport = phys
	f.Origin = origin
	f.Hole = s.holed && s.holePhys == c.commitPhys
	f.Tiles = make(map[image.Point]ScrollTile, len(c.tiles))
	for k, t := range c.tiles {
		// Stale tiles too: their pixels are what the host shows until the
		// raster lands. Out of a scroll the frame waited for the rasters of
		// the ones in view, so a stale one is out of view here.
		if t.img == nil {
			if t.held {
				// The host has these pixels and this side no longer does.
				f.Tiles[k] = ScrollTile{Ver: t.ver}
			}
			continue
		}
		// Shared with the host from here on: an in-place repaint copies.
		t.private = false
		f.Tiles[k] = ScrollTile{Pix: t.img, Ver: t.ver, Base: t.base, Dirty: t.dirty}
	}
	cover := func(r Rect) {
		if d := deviceRectOf(r, scale).Intersect(f.Viewport); !d.Empty() {
			f.Covers = append(f.Covers, d)
		}
	}
	// Fixed / sticky boxes: layers with pixels of their own where they can
	// be drawn alone (scroll_cover.go).
	s.coverLayers(&f, scale, c.commitPhys.Min.Sub(phys.Min))
	if set := s.gpuSet; set != nil && slices.ContainsFunc(set.layers, func(gl *gpuLayer) bool { return gl.inBox != nil }) {
		// Layers inside the fixed / sticky boxes are in the overlay draw:
		// the host draws those boxes' pixels again above it.
		f.OverlayKeys = []any{s}
	}
	for _, l := range s.paintedLayers() {
		if gl := l.box.gpuLayer; gl != nil && s.gpuSet != nil && gl.set == s.gpuSet {
			// Composited on the GPU: nothing of it is in the frame. Its
			// overlay draw (keyed by s) shows content of this scroller, so
			// the host moves it with the content.
			if len(f.OverlayKeys) == 0 {
				f.OverlayKeys = []any{s}
			}
			continue
		}
		cover(PaintBoundsInWindow(l.box))
		for _, c := range l.covers {
			cover(PaintBoundsInWindow(c.w))
		}
	}
	if s.hasBar() {
		cover(RectInWindow(s, s.barTrack()))
	}
	if s.hasXBar() {
		cover(RectInWindow(s, s.barX().Track))
	}
	return f, true
}

// ScrollLayerTo implements ScrollLayerSource: the UI thread already shows
// these offsets.
func (s *ScrollView) ScrollLayerTo(x, y float32) {
	s.hostScrolling = true
	defer func() { s.hostScrolling = false }()
	if s.Orientation == ScrollHorizontal {
		s.ScrollTo(x)
		return
	}
	if s.crossScrolls() {
		s.ScrollToX(x)
	}
	s.ScrollTo(y)
}

// deviceRectOf is r (logical) in whole device pixels, outward.
func deviceRectOf(r Rect, scale float32) image.Rectangle {
	return image.Rect(
		int(math.Floor(float64(r.X*scale))), int(math.Floor(float64(r.Y*scale))),
		int(math.Ceil(float64((r.X+r.W)*scale))), int(math.Ceil(float64((r.Y+r.H)*scale))))
}

func nearRect(a, b image.Rectangle, tol int) bool {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(a.Min.X-b.Min.X) <= tol && abs(a.Min.Y-b.Min.Y) <= tol &&
		abs(a.Max.X-b.Max.X) <= tol && abs(a.Max.Y-b.Max.Y) <= tol
}

// debugScrollLayers (QUI_DEBUG_PAGEVIEW=1) logs why a scroller is not
// composited.
var debugScrollLayers = os.Getenv("QUI_DEBUG_PAGEVIEW") != ""
