package widgets

import (
	"image"
	"os"
	"time"

	. "github.com/qizhanchan/qui"
)

// Tiles a host in another process holds.
//
// A page in its own process rasterizes its scrollers' tiles and sends them
// to the browser, which composites them: for a hole layer (scroll_hole.go)
// nothing on the page's side ever draws those pixels again. Kept on both
// sides they were the largest thing in a renderer — a third of an ordinary
// page's heap (react.dev/learn, 2026-11-29: 40 of 156 MB). Chromium's
// renderer keeps no raster output at all; its tiles live in the GPU
// process.
//
// So once the host confirms a tile's version (ScrollTilesDelivered), the
// page lets its copy go and the tile is "held": listed to the host by
// version alone. Tiles outside the view go at once; those in view after
// heldAfter without a change, or when the window comes to rest — a tile
// that is being repainted in place every frame keeps its pixels, since a
// held one has to be painted whole. What still needs pixels here gets
// them back by raster: content damage (repaintDamage paints the whole
// tile), a paint that composites the tiles itself (reclaimHeld), a host
// that lost them (ScrollTilesLost).
//
// Only a host that copies the pixels out acknowledges: a host on a thread
// of this process draws from these buffers and never does.
// QUI_HELD_TILES=0 keeps every tile's pixels (to compare).

var heldTilesOff = os.Getenv("QUI_HELD_TILES") == "0"

// heldAfter is how long a tile in view keeps its pixels after they last
// changed, for the next in-place repaint.
var heldAfter = 2 * time.Second // var for tests

const heldSweepEvery = 500 * time.Millisecond

// ScrollTilesDelivered records that the host holds these versions of the
// view's tiles (by tile index, as ScrollLayerFrame.Tiles lists them), and
// lets go of the pixels nothing here needs. UI thread.
func (s *ScrollView) ScrollTilesDelivered(vers map[image.Point]uint64) {
	c := s.cache
	if c == nil || heldTilesOff {
		return
	}
	for k, v := range vers {
		if t := c.tiles[k]; t != nil && t.ver == v {
			t.sent = v
		}
	}
	s.dropDelivered(c.lastView, false)
}

// ScrollTilesLost tells the view that the host no longer has the tiles it
// was believed to hold: they are rasterized again. UI thread.
func (s *ScrollView) ScrollTilesLost() {
	c := s.cache
	if c == nil {
		return
	}
	lost := false
	for _, t := range c.tiles {
		t.sent = 0
		if t.held {
			t.held, lost = false, true
		}
	}
	if win := s.Window(); lost && win != nil {
		win.InvalidateCompositeRect(RectInWindow(s, s.viewportRect()))
	}
}

// reclaimHeld makes the held tiles of view (content device space) missing
// again, for a paint that draws the tiles itself.
func (s *ScrollView) reclaimHeld(view image.Rectangle) {
	c := s.cache
	for _, k := range tilesIn(view) {
		if t := c.tiles[k]; t != nil && t.held {
			t.held = false
		}
	}
}

// sweepDelivered is dropDelivered for a paint of the hole layer, now and
// then.
func (s *ScrollView) sweepDelivered(view image.Rectangle) {
	c := s.cache
	c.lastView = view
	if heldTilesOff || time.Since(c.sweptAt) < heldSweepEvery {
		return
	}
	s.dropDelivered(view, false)
}

// dropDelivered lets go of the pixels of tiles the host holds. In a hole
// layer: those outside view, and those in it that have not changed for
// heldAfter (all of them when rest: the window has painted nothing for a
// while). A layer whose tiles this side composites itself (a scroller
// nested in another's content, a view under a translucent fill) reads
// them whenever what it is drawn into is painted, so it keeps them — but
// for one that lies wholly outside the window, at rest: a code block below
// the fold, rasterized because the page's own tiles around it were, is
// read again only if those are rasterized again (reclaimHeld then). On
// react.dev's tutorial five such blocks held 33 MB.
func (s *ScrollView) dropDelivered(view image.Rectangle, rest bool) {
	c := s.cache
	win := s.Window()
	if c == nil || win == nil || heldTilesOff {
		return
	}
	now := time.Now()
	c.sweptAt = now
	hole := s.holed
	offWindow := false
	if !hole && rest {
		b := win.Bounds()
		offWindow = RectInWindow(s, s.viewportRect()).Intersect(Rect{W: b.W, H: b.H}).IsEmpty()
	}
	waiting := false
	for k, t := range c.tiles {
		if t.img == nil || t.pending != nil {
			continue
		}
		if t.sent != t.ver {
			// Nobody else has these pixels. Off the window they are a
			// cache of what was drawn into the tiles around the view,
			// and go like any cache; anywhere else they are needed.
			if offWindow && !t.captured {
				c.retire(win, t)
				delete(c.tiles, k)
			}
			continue
		}
		switch {
		case hole && !t.captured:
			if !rest && tileRect(k).Overlaps(view) && now.Sub(t.touched) < heldAfter {
				waiting = true
				continue
			}
		case offWindow:
			// Drawn into a recording (captured): the picture keeps the
			// buffer for as long as it needs it.
		default:
			waiting = waiting || !hole
			continue
		}
		c.retire(win, t)
		t.held = true
	}
	if debugMem {
		s.noteCacheMem()
	}
	if waiting && !rest && !c.heldHooked {
		c.heldHooked = true
		win.AtRest(func() {
			c.heldHooked = false
			if s.cache == c {
				s.dropDelivered(c.lastView, true)
			}
		})
	}
}

// HeldTilesForTest counts the tiles whose pixels the host holds.
func (s *ScrollView) HeldTilesForTest() (held, withPixels int) {
	if s.cache == nil {
		return 0, 0
	}
	for _, t := range s.cache.tiles {
		switch {
		case t.held:
			held++
		case t.img != nil:
			withPixels++
		}
	}
	return held, withPixels
}
