package widgets

import (
	"fmt"
	"image"
	"math"
	"os"
	"slices"
	"sync/atomic"
	"time"

	. "github.com/qizhanchan/qui"
)

// Content cache (ScrollView with PixelScroll and fixed / sticky boxes).
//
// A pixel scroll moves what is on screen and repaints the exposed strip,
// but a box that stays on screen while the content moves under it — a
// sticky header, often translucent with a backdrop blur and a shadow —
// must be recomposited every step over the content beneath it. Without a
// copy of that content, the view re-renders the whole content stack in
// the box's band each frame (react.dev: a 160px band of gradients and
// shadows, most of every scroll frame).
//
// The cache is that copy: the viewport's content rendered without the
// fixed / sticky boxes, in device pixels, moved with every pixel scroll.
// A frame re-renders into it only what the window reports as content
// damage (Window.ContentDirty); damage marked composite-only (the boxes'
// old and new places, the scrollbars) is a copy from the cache, after
// which the boxes are drawn on top in the canvas.
//
// It stays off when the boxes cannot be drawn on their own exactly as in
// place (an ancestor clips, transforms or applies an effect) and for
// content that draws through the GPU (retained / GPU draws need the
// window's canvas).

// The cache is tiled (RFC 0004 R3): 256×256 device-pixel tiles in
// CONTENT device space — the content's own coordinates times the device
// scale, independent of the scroll offset — so a scroll moves where the
// tiles land, never what they hold. The UI thread records the content
// over an interest area (the viewport and a viewport's worth around it)
// as a Picture; raster workers play it into tiles. A frame composites the
// visible tiles; those missing are rasterized in parallel and waited for,
// the ones around the viewport are prepared in the background so a
// scroll finds them ready. Content damage repaints the damaged part of
// the tiles that hold it, on this thread (it is usually small).

const contentTileSize = 256

type contentTile struct {
	img     *image.RGBA // nil until its first raster lands
	pending *RasterTask // a raster on the worker pool
	stale   bool        // img predates content damage too large to repaint in place
	private bool        // img was copied for an in-place repaint this frame
	// captured: img was drawn into a recording (a Picture keeps it until
	// played), so it is never reused (retire).
	captured bool
	used     uint64 // paint seq it was last needed in
	// ver names img's pixels (a new one whenever they change). base and
	// dirty: img is version base with the tile rectangle dirty repainted —
	// what a host holding a texture of base has to upload (ScrollTile).
	ver, base uint64
	dirty     image.Rectangle
	// damaged is when content damage last reached the tile while it was
	// out of view: an off-screen animation keeps damaging it, and it is
	// rasterized again only once the damage settles (offscreenSettle) or
	// it comes into view.
	damaged time.Time
	// again: content damage reached the tile while a raster of it was
	// under way. The raster is left to finish and the tile is stale from
	// the moment it lands (repaintDamage).
	again bool
	// held: a host in another process holds version ver's pixels and this
	// side let its copy go (img is nil; scroll_held.go). For a hole layer,
	// whose content only the host draws, the tile is as good as one with
	// pixels; sent is the version the host confirmed, touched when the
	// pixels here last changed.
	held    bool
	sent    uint64
	touched time.Time
}

// has reports whether the tile has content: pixels here, or with the host.
func (t *contentTile) has() bool { return t.img != nil || t.held }

// bytes is what the tile's pixels take, here or with the host (the tile
// budget counts both: it bounds how many tiles there are).
func (t *contentTile) bytes() int {
	if t.img != nil {
		return len(t.img.Pix)
	}
	if t.held {
		return 4 * contentTileSize * contentTileSize
	}
	return 0
}

var contentTileVer atomic.Uint64

// offscreenSettle is how long an out-of-view tile's content must have been
// still before it is rasterized again ahead of a scroll. A page animating
// below the fold (a transition demo, a spinner) would otherwise cost a
// tile raster per frame for pixels nobody sees.
const offscreenSettle = 300 * time.Millisecond

type scrollCache struct {
	tiles   map[image.Point]*contentTile // by tile index in content device space
	scaleX  float32                      // content device scale
	scaleY  float32
	phase   Point // sub-pixel phase the tiles are rasterized at
	content Widget
	valid   bool
	seq     uint64 // window paint the damage was last applied for
	seqSet  bool
	layers  []Widget // animated layers and their covers, kept out of it (anim_layer.go)
	// pic is the content recorded over picRect (content device space);
	// nil once content damage made it stale.
	pic     *Picture
	picRect image.Rectangle
	// Where the last frame composited the tiles (scroll_layer.go): window
	// device viewport, content device origin, and the offsets it showed.
	commitPhys   image.Rectangle
	commitOff    image.Point
	commitScroll Point
	committed    bool
	// retired are tile buffers replaced or dropped that the UI thread may
	// still be drawing from a committed scroll layer (retire).
	retired []retiredTile
	// restHooked: a Window.AtRest release of retired is pending.
	restHooked bool
	// Held tiles (scroll_held.go): the view of the last hole paint, when
	// the delivered tiles were last swept, and whether a sweep at rest is
	// pending.
	lastView   image.Rectangle
	sweptAt    time.Time
	heldHooked bool
	// hist are the views of the last two frames (content device space) and
	// when they were painted: the scroll velocity the skewport extrapolates
	// (skewport). histSeq is the paint the newest was noted in.
	hist    [2]viewAt
	histN   int
	histSeq uint64
	skew    image.Rectangle
}

// viewAt is a view at a time.
type viewAt struct {
	r image.Rectangle
	t time.Time
}

// The skewport, after cc's PictureLayerTilingSet::ComputeSkewport: where
// the view will be skewportTime from now if it goes on moving as it did
// between the last frames, united with the view, and no farther from it
// than skewportReach view heights (cc: 1 s for software raster, capped at
// 2000 screen pixels). Its tiles are rasterized ahead of everything but
// the view's own, nearest first, so a scroll runs into finished tiles
// instead of the background: without it the cache kept one view height
// above and below alike, and a fling that covers a view height in less
// than a frame or two of a busy page outran it.
const (
	skewportTime  = time.Second
	skewportReach = 2
)

// QUI_SCROLL_SKEWPORT=0 keeps the ready area symmetric around the view,
// and QUI_SCROLL_LATE_TILES=0 makes every frame wait for the rasters of
// its visible tiles, as before — to A/B a scroll (q-browser
// tools/probe/fling.sh: blank).
// hostScrollWindow is how long after the host's last scroll step a frame
// still counts as painted during the scroll (wheel and momentum events are
// 8–16 ms apart).
const hostScrollWindow = 150 * time.Millisecond

var (
	skewportOff  = os.Getenv("QUI_SCROLL_SKEWPORT") == "0"
	lateTilesOff = os.Getenv("QUI_SCROLL_LATE_TILES") == "0"
)

// noteView records this frame's view and returns the skewport.
func (c *scrollCache) noteView(view image.Rectangle, seq uint64, now time.Time) image.Rectangle {
	if c.histN > 0 && c.histSeq == seq {
		return c.skew
	}
	c.histSeq = seq
	c.skew = view
	if c.histN > 0 && !skewportOff {
		// The older of the two: a steadier velocity than the last step.
		old := c.hist[0]
		if dt := now.Sub(old.t); dt > 0 && dt < time.Second && old.r.Size() == view.Size() {
			m := float64(skewportTime) / float64(dt)
			dx := int(float64(view.Min.X-old.r.Min.X) * m)
			dy := int(float64(view.Min.Y-old.r.Min.Y) * m)
			lx, ly := skewportReach*view.Dx(), skewportReach*view.Dy()
			clampInt := func(v, lim int) int {
				if v > lim {
					return lim
				}
				if v < -lim {
					return -lim
				}
				return v
			}
			dx, dy = clampInt(dx, lx), clampInt(dy, ly)
			c.skew = view.Union(view.Add(image.Pt(dx, dy)))
		}
	}
	if c.histN < 2 {
		c.hist[c.histN] = viewAt{view, now}
		c.histN++
	} else {
		c.hist[0], c.hist[1] = c.hist[1], viewAt{view, now}
	}
	return c.skew
}

// Tile buffers come from the pixel pool and go back to it, after cc's
// ResourcePool: a tile is never written while something may read it — a
// damaged tile shown since its last repaint is copied into a fresh buffer
// first (copy-on-write) — and the buffer it replaces is reused once nothing
// reads it any more. In a page window the UI thread composites the tiles of
// the last scroll layers it adopted; a buffer replaced while frame n was
// the latest commit is free once the host adopted a later frame
// (Window.LayerFrameSeqs). A buffer drawn into a recording is left to the
// collector: the Picture may be played later, on a raster worker. Without
// the pool, every damaged tile cost a new 256 KB allocation (modelscope.cn
// at rest: 2.8 MB/s under repaintDamage).
type retiredTile struct {
	img *image.RGBA
	seq uint64 // frames committed when it was replaced
}

// maxRetiredTiles bounds the buffers waiting for the host (a host that
// stops adopting frames — a hidden tab — leaves the rest to the collector).
const maxRetiredTiles = 64

// retire hands t's buffer back once nothing reads it, and clears it.
func (c *scrollCache) retire(win *Window, t *contentTile) {
	img, captured := t.img, t.captured
	t.img, t.captured, t.held = nil, false, false
	if img == nil || captured || len(img.Pix) != 4*contentTileSize*contentTileSize {
		return
	}
	committed, _, page := win.LayerFrameSeqs()
	if !page {
		PutPooledRGBA(img)
		return
	}
	if len(c.retired) == maxRetiredTiles {
		c.retired[0] = retiredTile{}
		c.retired = c.retired[1:]
	}
	c.retired = append(c.retired, retiredTile{img: img, seq: committed})
	if !c.restHooked {
		// Nothing may paint here again for a long time: without this the
		// buffers wait for the next damage (up to maxRetiredTiles, 16 MB).
		c.restHooked = true
		win.AtRest(func() {
			c.restHooked = false
			c.releaseRetired(win)
			// What the host still has not adopted, it may yet read: those
			// are left to the collector rather than to the pool.
			clear(c.retired)
			c.retired = nil
		})
	}
}

// releaseRetired returns to the pool the buffers no adopted frame shows.
func (c *scrollCache) releaseRetired(win *Window) {
	if len(c.retired) == 0 {
		return
	}
	_, adopted, page := win.LayerFrameSeqs()
	keep := c.retired[:0]
	for _, r := range c.retired {
		if !page || adopted > r.seq {
			PutPooledRGBA(r.img)
		} else {
			keep = append(keep, r)
		}
	}
	clear(c.retired[len(keep):])
	c.retired = keep
}

// tileRect is tile k's rectangle in content device space.
func tileRect(k image.Point) image.Rectangle {
	return image.Rect(k.X*contentTileSize, k.Y*contentTileSize, (k.X+1)*contentTileSize, (k.Y+1)*contentTileSize)
}

// tilesIn lists the tiles r touches.
func tilesIn(r image.Rectangle) []image.Point {
	if r.Empty() {
		return nil
	}
	x0, y0 := floorDiv(r.Min.X, contentTileSize), floorDiv(r.Min.Y, contentTileSize)
	x1, y1 := floorDiv(r.Max.X-1, contentTileSize), floorDiv(r.Max.Y-1, contentTileSize)
	out := make([]image.Point, 0, (x1-x0+1)*(y1-y0+1))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			out = append(out, image.Pt(x, y))
		}
	}
	return out
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// cacheWanted reports whether the content cache applies to this view now.
func (s *ScrollView) cacheWanted(layers []cacheLayer) bool {
	if s.Content == nil || tiledCacheOff && len(s.vpBoxes) == 0 && len(layers) == 0 {
		return false
	}
	if !(s.PixelScroll && s.FixedViewport) && !s.nestedLayerWanted() {
		return false
	}
	if s.cacheOffFor != nil && s.cacheOffFor == s.Content {
		// The content queued a draw on the window's compositor (a
		// video): the tiles cannot stand in for it. Remembered past
		// dropCache: a fresh cache rasterized the video into a tile again
		// through the probe, its retained draw went nowhere and the page
		// lost the picture after its first second.
		//
		// Until what queued it is no longer part of the tiles: a player
		// that painted once before its column became sticky (the column
		// is then a box over the tiles, painted straight into the frame)
		// otherwise kept the whole page out of the cache for good — no
		// tiles, no hole for the host to scroll, no composited layers.
		if !s.cacheOffReasonGone() {
			return false
		}
		s.cacheOffFor, s.cacheOffBy = nil, nil
	}
	// A box that cannot be drawn on its own exactly as in place (an
	// ancestor transforms, clips or applies an effect — a fixed box under a
	// transform is not even fixed in CSS) is painted into the tiles like
	// the rest of the content; its moves are content damage (blitScroll).
	s.tileBoxes = s.tileBoxes[:0]
	for _, w := range s.vpBoxes {
		if !plainPathToContent(w, s.Content) {
			if debugTiles {
				noteTileBypass(fmt.Sprintf("viewport box %T pos=%v in tiles: %s", w, ViewportPositioningOf(w), whyNotPlain(w, s.Content)))
			}
			s.tileBoxes = append(s.tileBoxes, w)
		}
	}
	return true
}

// inTiles reports whether viewport box w is painted into the tiles.
func (s *ScrollView) inTiles(w Widget) bool { return slices.Contains(s.tileBoxes, w) }

// cacheOffReasonGone reports whether the widget whose compositor draw
// turned the cache off (cacheOffBy) is no longer painted with the content:
// it left the content, or it is now inside a fixed / sticky box that is
// drawn over the tiles.
func (s *ScrollView) cacheOffReasonGone() bool {
	by := s.cacheOffBy
	if by == nil {
		return false
	}
	for cur := by; cur != nil; cur = cur.Parent() {
		if cur == s.Content {
			return false
		}
		if slices.Contains(s.vpBoxes, cur) && plainPathToContent(cur, s.Content) {
			return true
		}
	}
	return true // not under the content any more
}

// inCoverBox reports whether w is, or is inside, one of the fixed / sticky
// boxes drawn over the tiles: nothing of it is in a tile.
func (s *ScrollView) inCoverBox(w Widget) bool {
	if len(s.vpBoxes) == 0 {
		return false
	}
	for cur := w; cur != nil && cur != s.Content; cur = cur.Parent() {
		if slices.Contains(s.vpBoxes, cur) {
			return !s.inTiles(cur)
		}
	}
	return false
}

// coverBoxes are the viewport boxes drawn over the tiles.
func (s *ScrollView) coverBoxes() []Widget {
	if len(s.tileBoxes) == 0 {
		return s.vpBoxes
	}
	out := make([]Widget, 0, len(s.vpBoxes))
	for _, w := range s.vpBoxes {
		if !s.inTiles(w) {
			out = append(out, w)
		}
	}
	return out
}

// whyNotPlain names the first ancestor property that makes plainPathToContent
// false (QUI_DEBUG_TILES).
func whyNotPlain(w, content Widget) string {
	for cur := w.Parent(); cur != nil && cur != content; cur = cur.Parent() {
		if t, ok := cur.(ChildPaintTransformer); ok && t.ChildPaintTransform() != IdentityMatrix() {
			return fmt.Sprintf("%T child transform", cur)
		}
		if t, ok := cur.(PaintTransformer); ok && t.PaintTransform() != IdentityMatrix() {
			return fmt.Sprintf("%T transform", cur)
		}
		if c, ok := cur.(PaintClipper); ok && !c.PaintClip().IsEmpty() {
			return fmt.Sprintf("%T clip", cur)
		}
		if b := asStackBox(cur); b != nil {
			op := b.Style().Opacity
			if (op > 0 && op < 1) || b.Filter != nil || b.ClipPath != nil || b.Mask != nil || b.BackdropFilter != nil || clipsBox(b, w) {
				return fmt.Sprintf("box opacity=%v filter=%v clipPath=%v mask=%v backdrop=%v clipChildren=%v", op, b.Filter != nil, b.ClipPath != nil, b.Mask != nil, b.BackdropFilter != nil, b.ClipChildren)
			}
		}
	}
	return "?"
}

// clipsBox reports whether ancestor b's overflow clip applies to w: not
// to a fixed box when b is not a stacking context (it escapes, see
// Box.stackLayers).
func clipsBox(b *Box, w Widget) bool {
	return b.ClipChildren && !(ViewportPositioningOf(w) == ViewportFixed && b.fixedEscapes())
}

// tiledCacheOff (QUI_CONTENT_TILES=0) keeps the cache to views with
// viewport boxes or animated layers, as before tiling, to bisect.
var tiledCacheOff = os.Getenv("QUI_CONTENT_TILES") == "0"

// plainPathToContent reports whether every ancestor of w up to and
// including content paints w untouched: no clip, transform, opacity or
// effect, so drawing w alone (under the content transform) matches its
// in-place paint.
func plainPathToContent(w, content Widget) bool {
	for cur := w.Parent(); cur != nil; cur = cur.Parent() {
		if t, ok := cur.(ChildPaintTransformer); ok && t.ChildPaintTransform() != IdentityMatrix() {
			return false
		}
		if t, ok := cur.(PaintTransformer); ok && t.PaintTransform() != IdentityMatrix() {
			return false
		}
		if c, ok := cur.(PaintClipper); ok && !c.PaintClip().IsEmpty() {
			return false
		}
		if b := asStackBox(cur); b != nil {
			op := b.Style().Opacity
			if (op > 0 && op < 1) || b.Filter != nil || b.ClipPath != nil || b.Mask != nil ||
				b.BackdropFilter != nil || clipsBox(b, w) {
				return false
			}
		}
		if cur == content {
			return true
		}
	}
	return false // w is not under content
}

// contentDeviceMatrix is the canvas matrix content draws under, the
// whole-pixel offset from device space to content device space (content
// device = device + off), and the sub-pixel phase the content sits at
// (tiles are rasterized at it: a scroll that changes it re-rasterizes
// them); false when the content is not a plain scale + translation.
func (s *ScrollView) contentDeviceMatrix(m Matrix) (Matrix, image.Point, Point, bool) {
	geo := &RecordingCanvas{}
	geo.Concat(m)
	s.applyContentTransform(geo)
	mc := geo.CurrentMatrix()
	if mc.B != 0 || mc.C != 0 || mc.A <= 0 || mc.D <= 0 {
		return mc, image.Point{}, Point{}, false
	}
	tx, ty := math.Round(float64(mc.TX)), math.Round(float64(mc.TY))
	phase := Point{X: float32(math.Round((float64(mc.TX)-tx)*256) / 256), Y: float32(math.Round((float64(mc.TY)-ty)*256) / 256)}
	return mc, image.Pt(-int(tx), -int(ty)), phase, true
}

// drawCached draws the content through the cache. effClip is the logical
// part of the viewport this frame paints (already clipped on canvas), vp
// the viewport. False means the caller draws the content directly.
func (s *ScrollView) drawCached(canvas Canvas, effClip, vp Rect) bool {
	layers := s.cacheLayers()
	s.rememberLayers(layers, s.Window().PaintSeq())
	if !s.cacheWanted(layers) {
		noteTileBypass("not wanted")
		s.dropCache()
		s.dropGPULayers()
		s.leaveHole()
		return false
	}
	win := s.Window()
	ca, ok := canvas.(ClipAware)
	if win == nil || !ok || !win.InPaintPass() {
		noteTileBypass("outside paint")
		return false
	}
	if win.TileBudget().Evicted() {
		return s.drawEvicted(canvas, effClip, vp)
	}
	if s.cache != nil {
		s.cache.releaseRetired(win)
	}
	s.evicted = false
	m := canvas.CurrentMatrix()
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		noteTileBypass("transformed")
		s.dropGPULayers()
		s.leaveHole()
		return false
	}
	phys, ok := wholeDeviceRect(m.TransformRect(vp))
	mc, off, phase, ok2 := s.contentDeviceMatrix(m)
	if !ok || !ok2 || phys.Empty() {
		noteTileBypass(fmt.Sprintf("off-pixel vp=%v content=%v", ok, ok2))
		s.dropGPULayers()
		s.leaveHole()
		return false
	}
	c := s.cache
	if c == nil || c.content != s.Content || c.scaleX != mc.A || c.scaleY != mc.D {
		s.dropCache()
		c = &scrollCache{content: s.Content, scaleX: mc.A, scaleY: mc.D, phase: phase, tiles: map[image.Point]*contentTile{}}
		s.cache = c
	}
	if c.phase != phase {
		// A scroll by a fraction of a device pixel: the tiles hold the
		// content at another phase.
		c.phase = phase
		noteTileInvalid("phase")
		c.invalidateAll()
	}
	if sig := layerSignature(layers); !slices.Equal(sig, c.layers) {
		// A box that joined or left the layers is missing from (or still
		// in) the cached pixels.
		c.layers = sig
		noteTileInvalid("layers")
		c.invalidateAll()
	}
	// What this frame can need: the viewport as far as it is visible in
	// the window, plus whatever the canvas is drawing now (an outer cache
	// recording an area around its own view). A nested scroller taller
	// than the window (modelscope.cn's sidebar, 1924px inside a 657px
	// main view) otherwise counts content far below the window as "in
	// view" and re-rasterizes it on every frame an animation there ticks
	// (cc rasterizes against the visible layer rect computed through the
	// clip tree, not a layer's own bounds).
	need := phys
	if vis, ok := s.visibleDevice(win, m, vp, ca); ok {
		if n := phys.Intersect(vis); !n.Empty() {
			need = n
		}
	}
	seq := win.PaintSeq()
	// The damage is the frame's: a frame paints its clip rectangles one by
	// one, so apply it once.
	if !c.seqSet || c.seq != seq {
		c.seq, c.seqSet = seq, true
		// What changed inside a box drawn over the tiles changed no tile: a
		// player in a sticky column repaints for every video frame, and
		// each such frame invalidated the tiles behind the column.
		rects, all := win.ContentDirtyForExcept(s, s.inCoverBox)
		if !c.valid || all {
			if debugTiles {
				noteTileInvalid(fmt.Sprintf("all(valid=%v)", c.valid))
			}
			c.invalidateAll()
		} else if len(rects) > 0 {
			vpWin := RectInWindow(s, vp)
			woff := Point{X: vpWin.X - vp.X, Y: vpWin.Y - vp.Y}
			var dev []image.Rectangle
			for _, r := range rects {
				// Not clipped to the viewport: tiles are kept ready around it.
				lr := Rect{X: r.X - woff.X, Y: r.Y - woff.Y, W: r.W, H: r.H}
				if lr.IsEmpty() {
					continue
				}
				dr := m.TransformRect(lr)
				d := image.Rect(int(math.Floor(float64(dr.X))), int(math.Floor(float64(dr.Y))),
					int(math.Ceil(float64(dr.X+dr.W))), int(math.Ceil(float64(dr.Y+dr.H)))).Add(off)
				dev = append(dev, d)
			}
			if s.repaintDamage(canvas, m, off, need.Add(off), dev, layers) {
				s.dropCache()
				s.cacheOffFor = s.Content
				s.dropGPULayers()
				s.leaveHole()
				return false
			}
		}
		c.valid = true
	}

	// The tiles this frame shows, and the ones kept ready around them.
	view := need.Add(off)
	skew := c.noteView(view, seq, time.Now())
	ready, farOK := s.readyArea(view, skew, mc, off)
	// The host is scrolling the view and composites the content itself: it
	// shows offsets this frame has yet to reach, with its background where
	// a tile is missing and a tile's old pixels where its content changed.
	// Waiting for rasters here would only keep the finished tiles from it,
	// and keep this thread from scheduling the ones the scroll is heading
	// for (cc never waits for raster while scrolling: a missing tile is a
	// checkerboard, an invalidated one keeps its active-tree pixels). Once
	// the scroll has stopped a frame is whole again: every visible tile is
	// current before it is committed.
	holeWanted := win.WantsScrollLayers() && s.holeWanted(canvas, win, vp, phys)
	if !holeWanted {
		// This paint draws the tiles itself: those of the view the host
		// holds are rasterized again for it.
		s.reclaimHeld(view)
	}
	if !holeWanted && !c.heldHooked && !heldTilesOff {
		// Looked at again when the window comes to rest: off the window,
		// these tiles are not needed until this is drawn again.
		c.heldHooked = true
		win.AtRest(func() {
			c.heldHooked = false
			if s.cache == c {
				s.dropDelivered(c.lastView, true)
			}
		})
	}
	late := !lateTilesOff && s.holed && time.Since(s.hostScrollAt) < hostScrollWindow && holeWanted
	if s.prepareTiles(canvas, m, off, view, skew, ready, farOK, late, layers, seq) {
		s.dropCache()
		s.cacheOffFor = s.Content
		s.dropGPULayers()
		s.leaveHole()
		return false
	}

	cb := ca.ClipBounds()
	painted := image.Rect(int(math.Floor(float64(cb.X))), int(math.Floor(float64(cb.Y))),
		int(math.Ceil(float64(cb.X+cb.W))), int(math.Ceil(float64(cb.Y+cb.H))))
	hole := false
	if win.WantsScrollLayers() {
		so, _ := s.layerOffsets()
		c.noteCommit(phys, off, so)
		hole = s.frameHole(win, holeWanted, phys, painted)
		if hole {
			s.sweepDelivered(view)
		}
		s.updateCoverRasters(canvas, win, phys, hole)
	}

	// Composite the visible tiles for this frame's clip, 1:1 in device
	// pixels — or, in a page window whose host composites them
	// (scroll_hole.go), leave the viewport transparent for it.
	clip := painted.Intersect(phys)
	ic, isIC := canvas.(ImmediateCanvas)
	recording := !isIC || !ic.RastersImmediately()
	if hole {
		canvas.ClearRect(vp)
		clip = image.Rectangle{}
	}
	for _, k := range tilesIn(clip.Add(off)) {
		t := c.tiles[k]
		if t == nil || t.img == nil {
			continue
		}
		dst := tileRect(k).Sub(off).Intersect(clip)
		if dst.Empty() {
			continue
		}
		t.private = false // shown from here on: shared with whatever records this frame
		t.captured = t.captured || recording
		sub := t.img.SubImage(dst.Add(off).Sub(tileRect(k).Min)).(*image.RGBA)
		canvas.DrawImage(sub, Rect{
			X: (float32(dst.Min.X) - m.TX) / m.A, Y: (float32(dst.Min.Y) - m.TY) / m.D,
			W: float32(dst.Dx()) / m.A, H: float32(dst.Dy()) / m.D,
		})
	}

	// The animated layers, then the fixed / sticky boxes on top, as the
	// content would paint them.
	if !s.drawGPULayers(canvas, effClip, vp, layers, seq, hole) {
		s.drawLayers(canvas, effClip, layers, seq)
	}
	depth := canvas.Save()
	canvas.ClipRect(effClip)
	s.applyContentTransform(canvas)
	for _, w := range s.coverBoxes() {
		if !isWidgetHiddenOrCollapsed(w) {
			w.Draw(canvas)
		}
	}
	canvas.RestoreTo(depth)
	if debugTiles {
		tileDbg.frames++
		tileDbg.tiles = len(c.tiles)
		flushTileDebug()
	}
	if debugMem {
		s.noteCacheMem()
	}
	return true
}

// visibleDevice is the device rectangle (in canvas device space, like
// phys) of the viewport vp that is visible in the window through every
// ancestor clip, united with the canvas's current clip. A viewport no part
// of which is in the window is needed only where the canvas draws (an
// outer cache recording around its own view): a 2000px code block below
// the fold otherwise rasterizes all of itself to be recorded into the one
// screen of it the outer cache keeps ready.
func (s *ScrollView) visibleDevice(win *Window, m Matrix, vp Rect, ca ClipAware) (image.Rectangle, bool) {
	cb := ca.ClipBounds()
	clip := image.Rect(int(math.Floor(float64(cb.X))), int(math.Floor(float64(cb.Y))),
		int(math.Ceil(float64(cb.X+cb.W))), int(math.Ceil(float64(cb.Y+cb.H))))
	vpWin := RectInWindow(s, vp)
	if vpWin.IsEmpty() {
		return clip, !clip.Empty()
	}
	b := win.Bounds()
	visWin := vpWin.Intersect(Rect{W: b.W, H: b.H})
	if visWin.IsEmpty() {
		return clip, !clip.Empty()
	}
	full := UnclippedRectInWindow(s, vp)
	local := Rect{X: vp.X + (visWin.X - full.X), Y: vp.Y + (visWin.Y - full.Y), W: visWin.W, H: visWin.H}
	toDev := func(r Rect) image.Rectangle {
		d := m.TransformRect(r)
		return image.Rect(int(math.Floor(float64(d.X))), int(math.Floor(float64(d.Y))),
			int(math.Ceil(float64(d.X+d.W))), int(math.Ceil(float64(d.Y+d.H))))
	}
	return toDev(local).Union(clip), true
}

// noteCacheMem publishes the cache's bytes to the QUI_DEBUG_MEM report.
func (s *ScrollView) noteCacheMem() {
	c := s.cache
	if c == nil {
		memNote("content-tiles", s, 0, 0)
		memNote("content-recording", s, 0, 0)
		return
	}
	n, b, hn := 0, 0, 0
	for _, t := range c.tiles {
		if t.img != nil {
			n++
			b += len(t.img.Pix)
		} else if t.held {
			hn++
		}
	}
	memNote("content-tiles", s, b, n)
	memNote("content-tiles-held", s, 0, hn)
	memNote("content-recording", s, c.pic.Bytes(), c.pic.Len())
}

// readyArea is the content device area whose tiles are kept rasterized:
// the view, a view height above and below, half a width either side, and
// the skewport (where a scroll under way is taking the view), within the
// content — narrowed (sides first, the skewport last) to what the window's tile
// budget grants it as "soon" tiles after the view's own, as Chromium's
// tile manager shrinks its interest area to its memory budget. The view
// itself is always kept. farOK is how many bytes of tiles outside that
// area the cache may go on holding.
func (s *ScrollView) readyArea(view, skew image.Rectangle, mc Matrix, off image.Point) (ready image.Rectangle, farOK int64) {
	within := func(r image.Rectangle) image.Rectangle {
		if ext := s.contentExtent(mc, off); !ext.Empty() {
			return r.Intersect(ext.Union(view))
		}
		return r
	}
	mx, my := view.Dx()/2, view.Dy()
	r := within(image.Rect(view.Min.X-mx, view.Min.Y-my, view.Max.X+mx, view.Max.Y+my).Union(skew))
	now := tileBytes(view)
	// What is held outside the area asked for: kept, if there is room.
	held := 0
	for k, t := range s.cache.tiles {
		if t.has() && !tileRect(k).Overlaps(r) {
			held += t.bytes()
		}
	}
	soonOK, farOK := s.Window().TileBudget().Reserve(s, int64(now), int64(tileBytes(r)-now), int64(held))
	limit := now + int(soonOK)
	if tileBytes(r) <= limit {
		return r, farOK
	}
	// Over the budget: the margin around the view goes first (sides, then
	// above and below), the skewport — where the view is heading — last.
	for tileBytes(r) > limit && my > 0 {
		my = my * 3 / 4
		if my < contentTileSize {
			my = 0
		}
		r = within(image.Rect(view.Min.X, view.Min.Y-my, view.Max.X, view.Max.Y+my).Union(skew))
	}
	for tileBytes(r) > limit && skew != view {
		// Three quarters of the way, until it fits.
		skew = image.Rect(view.Min.X+(skew.Min.X-view.Min.X)*3/4, view.Min.Y+(skew.Min.Y-view.Min.Y)*3/4,
			view.Max.X+(skew.Max.X-view.Max.X)*3/4, view.Max.Y+(skew.Max.Y-view.Max.Y)*3/4)
		if skew.Dy()-view.Dy() < contentTileSize && skew.Dx()-view.Dx() < contentTileSize {
			skew = view
		}
		r = within(skew)
	}
	return r, farOK
}

// farTileReach is how far from the view, in view heights, a tile past the
// prepaint area is still worth keeping (cc keeps tiles inside the tiling's
// eventually rect).
const farTileReach = 3

// tileBytes is what the tiles r touches hold.
func tileBytes(r image.Rectangle) int {
	return len(tilesIn(r)) * contentTileSize * contentTileSize * 4
}

// contentExtent is the content's paint bounds in content device space.
func (s *ScrollView) contentExtent(mc Matrix, off image.Point) image.Rectangle {
	pb := PaintBoundsOf(s.Content)
	if pb.IsEmpty() {
		return image.Rectangle{}
	}
	d := mc.TransformRect(pb)
	return image.Rect(int(math.Floor(float64(d.X))), int(math.Floor(float64(d.Y))),
		int(math.Ceil(float64(d.X+d.W))), int(math.Ceil(float64(d.Y+d.H)))).Add(off)
}

// prepareTiles makes sure every tile of view has current pixels (waiting
// for the rasters of those that do not — unless late: the host is
// scrolling, see drawCached) and that those of ready are on their way,
// the skewport's first; it drops tiles far outside ready. True means the
// content needed the window's GPU canvas.
func (s *ScrollView) prepareTiles(canvas Canvas, m Matrix, off image.Point, view, skew, ready image.Rectangle, farOK int64, late bool, layers []cacheLayer, seq uint64) bool {
	c := s.cache
	win := s.Window()
	// Raster order, after cc's tile priorities (bin, then distance to the
	// visible rect): the view's tiles, then the skewport's nearest first,
	// then the rest of the ready area nearest first.
	prioOf := func(k image.Point, visible bool) int {
		if visible {
			return 0
		}
		tr := tileRect(k)
		p := 1 + rectDistance(tr, view)/contentTileSize
		if !tr.Overlaps(skew) {
			p += 1 << 10
		}
		return p
	}
	visible := tilesIn(view)
	around := tilesIn(ready)
	// What is recorded when a tile needs a raster the picture does not
	// cover: the tiles that need one now, not the whole ready area — a
	// scroll adds a row at its far edge every few frames, and the content
	// of five view heights was recorded again for it each time.
	var want image.Rectangle
	rasterDue := func(k image.Point, visible bool) bool {
		t := c.tiles[k]
		if t == nil {
			return true
		}
		if t.pending != nil || t.has() && !t.stale {
			return false
		}
		return visible || !t.has() || t.damaged.IsZero() || time.Since(t.damaged) >= offscreenSettle
	}
	for _, k := range visible {
		if rasterDue(k, true) {
			want = want.Union(tileRect(k))
		}
	}
	for _, k := range around {
		if rasterDue(k, false) {
			want = want.Union(tileRect(k))
		}
	}
	need := func(k image.Point, visible bool) (*contentTile, bool) {
		t := c.tiles[k]
		if t == nil {
			t = &contentTile{}
			c.tiles[k] = t
		}
		t.used = seq
		if t.pending != nil {
			// Queued when it was farther away.
			t.pending.SetPriority(prioOf(k, visible))
			return t, true
		}
		if t.has() && !t.stale {
			return t, true
		}
		if !visible && t.has() && !t.damaged.IsZero() {
			if wait := offscreenSettle - time.Since(t.damaged); wait > 0 {
				// Still being damaged off screen: its pixels (stale, and
				// shown as they are if a scroll gets there first) are
				// rasterized again once it settles. A tile with no pixels
				// at all does not wait: under an animation that never
				// settles it would have none when it scrolls into view.
				s.paintAfter(wait)
				return t, true
			}
		}
		t.damaged = time.Time{}
		tr := tileRect(k)
		if c.pic == nil || !tr.In(c.picRect) {
			if s.recordInterest(canvas, m, off, want.Union(tr), layers) {
				return nil, false
			}
		}
		var task *RasterTask
		task = ScheduleRaster(c.pic, tileRasterRect(c.pic, tr), prioOf(k, visible), func(*RasterTask) {
			win.PostJob(func() { s.adoptTile(c, t, task, k) })
		})
		t.pending = task
		if task.Done() {
			s.adoptTile(c, t, task, k)
		}
		return t, true
	}
	for _, k := range visible {
		if _, ok := need(k, true); !ok {
			return true
		}
	}
	for _, k := range around {
		if _, ok := need(k, false); !ok {
			return true
		}
	}
	// Visible tiles with nothing current to show wait for their rasters,
	// which were all scheduled above and so run in parallel: a frame never
	// mixes old and new content (Chromium likewise activates a tree only
	// once its visible tiles are ready).
	for _, k := range visible {
		t := c.tiles[k]
		// Twice at most: a raster that was under way when damage reached
		// the tile lands stale (adoptTile), and the frame waits for the one
		// that holds the damage too.
		for pass := 0; pass < 2 && (!t.has() || t.stale); pass++ {
			if late {
				// It comes with the commit its raster lands in (adoptTile);
				// until then the host shows the background there, or the
				// tile's old pixels.
				break
			}
			if t.pending == nil {
				if _, ok := need(k, true); !ok {
					return true
				}
			}
			task := t.pending
			if task == nil {
				break
			}
			t0 := time.Now()
			task.Wait()
			if debugTiles {
				tileDbg.waits++
				tileDbg.waitTime += time.Since(t0)
			}
			s.adoptTile(c, t, task, k)
		}
	}
	// Tiles outside the ready area: those with current pixels stay while
	// the budget has room for them (farOK), nearest first — a scroll that
	// turns back, or runs ahead of the rasters, finds them. The rest go.
	// The stale pixels of tiles inside it stay: until their raster lands
	// they are what a scroll that gets there first shows (cc's active tree
	// goes on drawing a tile the pending tree is rasterizing again) — they
	// used to be dropped, and a page that animates content in as it nears
	// the viewport scrolled into its background.
	keep := ready
	type farTile struct {
		k    image.Point
		dist int
	}
	var far []farTile
	reach := farTileReach * view.Dy()
	if view.Dy() < contentTileSize {
		reach = farTileReach * contentTileSize
	}
	for k, t := range c.tiles {
		if t.used != seq && !tileRect(k).Overlaps(keep) {
			if d := rectDistance(tileRect(k), view); t.has() && !t.stale && t.pending == nil && farOK > 0 && d <= reach {
				far = append(far, farTile{k, d})
				continue
			}
			t.pending.Cancel()
			c.retire(s.Window(), t)
			delete(c.tiles, k)
		}
	}
	if len(far) > 0 {
		slices.SortFunc(far, func(a, b farTile) int {
			if a.dist != b.dist {
				return a.dist - b.dist
			}
			if a.k.Y != b.k.Y {
				return a.k.Y - b.k.Y
			}
			return a.k.X - b.k.X
		})
		kept := int64(0)
		for _, f := range far {
			t := c.tiles[f.k]
			if n := int64(t.bytes()); kept+n <= farOK {
				kept += n
				continue
			}
			c.retire(s.Window(), t)
			delete(c.tiles, f.k)
		}
	}
	return false
}

// paintAfter asks for a paint of this view d from now: the tiles kept out
// of the rasters until their damage settled are due then, and nothing else
// may be painting (a wake-up alone runs no paint, and the stale tiles
// stayed stale until something else changed).
func (s *ScrollView) paintAfter(d time.Duration) {
	win := s.Window()
	if win == nil || s.settlePending {
		return
	}
	s.settlePending = true
	time.AfterFunc(d+time.Millisecond, func() {
		win.PostJob(func() {
			s.settlePending = false
			if s.Window() != win {
				return
			}
			in := s.innerBounds()
			win.InvalidateCompositeRect(RectInWindow(s, Rect{X: in.X, Y: in.Y, W: 1, H: 1}))
		})
	})
}

// rectDistance is how far apart a and b are (0 when they touch or
// overlap), along the axis where they are farther.
func rectDistance(a, b image.Rectangle) int {
	d := 0
	for _, v := range []int{a.Min.X - b.Max.X, b.Min.X - a.Max.X, a.Min.Y - b.Max.Y, b.Min.Y - a.Max.Y} {
		if v > d {
			d = v
		}
	}
	return d
}

// filterPad is the margin a tile is rasterized with when the content
// runs image filters (blur, drop shadow, backdrop-filter): a filter reads
// pixels around the ones it writes, and a tile cut at its own edge would
// show seams. Chromium sidesteps this with separate render surfaces.
const filterPad = 128

// tileRasterRect is what to rasterize for tile rectangle tr.
func tileRasterRect(pic *Picture, tr image.Rectangle) image.Rectangle {
	if pic.FiltersNear(tr, filterPad) {
		return tr.Inset(-filterPad)
	}
	return tr
}

// tileImage is a tile's pixels out of its raster (cropping the filter
// margin), with its rectangle at (0,0). A raster with the margin is
// copied out: a sub-image would keep the whole padded raster — four
// times the tile — alive as long as the tile.
func tileImage(img *image.RGBA) *image.RGBA {
	if img == nil || img.Rect.Dx() == contentTileSize && img.Rect.Dy() == contentTileSize {
		return img
	}
	out := GetPooledRGBA(image.Rect(0, 0, contentTileSize, contentTileSize), false)
	for y := 0; y < contentTileSize; y++ {
		copy(out.Pix[y*out.Stride:(y+1)*out.Stride], img.Pix[img.PixOffset(filterPad, filterPad+y):])
	}
	PutPooledRGBA(img) // the padded raster: the task that made it is done with it
	return out
}

// adoptTile makes a finished raster tile t's pixels; a tile that was
// showing stale pixels is recomposited.
func (s *ScrollView) adoptTile(c *scrollCache, t *contentTile, task *RasterTask, k image.Point) {
	if t.pending != task || s.cache != c {
		return
	}
	t.pending = nil
	img := tileImage(task.Image())
	if img == nil {
		return
	}
	if debugTiles {
		tileDbg.rasters++
		tileDbg.rasterTime += task.Duration()
		if t.stale {
			tileDbg.staleRasters++
		}
	}
	wasStale := t.stale && t.has()
	c.retire(s.Window(), t)
	t.img, t.stale, t.private = img, false, false
	t.touched = time.Now()
	t.ver, t.base, t.dirty = contentTileVer.Add(1), 0, image.Rectangle{}
	if t.again {
		// Damaged while it was rasterized: shown, and rasterized again
		// (in view: with the frame this asks for).
		t.again, t.stale = false, true
		s.invalidateTile(k)
	} else if wasStale {
		s.invalidateTile(k)
	}
}

// invalidateTile recomposites tile k's area of the view, if it shows.
func (s *ScrollView) invalidateTile(k image.Point) {
	win := s.Window()
	c := s.cache
	if win == nil || c == nil {
		return
	}
	r := tileRect(k)
	// content device → content logical → view → window
	cr := Rect{X: float32(r.Min.X) / c.scaleX, Y: float32(r.Min.Y) / c.scaleY,
		W: float32(r.Dx()) / c.scaleX, H: float32(r.Dy()) / c.scaleY}
	m := s.ChildPaintTransform()
	win.InvalidateCompositeRect(RectInWindow(s, m.TransformRect(cr)).Intersect(RectInWindow(s, s.viewportRect())))
}

// recordInterest records the content over area (content device space),
// grown to the interest margin, as the cache's picture. True means the
// content needed the window's GPU canvas.
func (s *ScrollView) recordInterest(window Canvas, m Matrix, off image.Point, area image.Rectangle, layers []cacheLayer) bool {
	c := s.cache
	rect := area.Inset(-contentTileSize)
	cc, rec := NewPictureCanvas(rect)
	t0 := time.Now()
	if s.drawContentInto(window, cc, m, off, layers) {
		return true
	}
	c.pic, c.picRect = rec.Finish(), rect
	if debugTiles {
		tileDbg.records++
		tileDbg.recordTime += time.Since(t0)
	}
	return false
}

// drawContentInto draws the content (without the viewport boxes and
// animated layers) into cc, whose coordinates are content device space.
// True means the content asked for the window's GPU canvas, which the
// cache cannot stand in for.
func (s *ScrollView) drawContentInto(window, cc Canvas, m Matrix, off image.Point, layers []cacheLayer) bool {
	probe := &gpuProbe{}
	if _, isGPU := window.(GPUCanvas); isGPU {
		cc = gpuProbeCanvas{Canvas: cc, probe: probe}
	} else if _, isRetained := window.(RetainedCompositorCanvas); isRetained {
		cc = retainedProbeCanvas{Canvas: cc, probe: probe}
	} else if _, isPage := window.(CrossThreadRetainedCanvas); isPage {
		cc = crossThreadProbeCanvas{Canvas: cc, probe: probe}
	} else if _, isVideo := window.(VideoSurfaceCanvas); isVideo {
		cc = videoProbeCanvas{Canvas: cc, probe: probe}
	}
	cc.Translate(float32(off.X), float32(off.Y))
	cc.Concat(m)
	s.applyContentTransform(cc)
	suppressed := s.coverBoxes()
	if len(layers) > 0 {
		suppressed = append(slices.Clone(suppressed), layerSuppressed(layers)...)
	}
	restore := s.Window().SuppressDraw(suppressed)
	if !boxChildHidden(s.Content) {
		s.Content.Draw(cc)
	}
	restore()
	if probe.used {
		s.cacheOffBy, _ = probe.by.(Widget)
		if debugTiles {
			who := "something that named no widget"
			if s.cacheOffBy != nil {
				who = describeForDebug(s.cacheOffBy)
			}
			noteTileBypass("the content needs the compositor: " + who)
		}
	}
	return probe.used
}

// repaintDamage brings the tiles up to date with content damage dev
// (content device rectangles). Small damage is repainted into the tiles
// on this thread; tiles whose damaged share is large are re-rasterized
// instead. True means the content needed the window's GPU canvas.
func (s *ScrollView) repaintDamage(window Canvas, m Matrix, off image.Point, view image.Rectangle, dev []image.Rectangle, layers []cacheLayer) bool {
	c := s.cache
	c.pic = nil // recorded before the damage
	win := s.Window()
	c.releaseRetired(win)
	// Overlapping damage is rasterized once (cc unions a tile's
	// invalidations into one rect before its partial raster): an antd
	// spinner reports its box and four dots inside it, each padded for
	// filters — five rasters of the same pixels.
	dev = coalesceDamage(dev, filterPad)
	share := map[image.Point]int{}
	for _, d := range dev {
		for _, k := range tilesIn(d) {
			if t := c.tiles[k]; t != nil {
				r := d.Intersect(tileRect(k))
				share[k] += r.Dx() * r.Dy()
			}
		}
	}
	inPlace := map[image.Point]bool{}
	var whole []image.Rectangle
	now := time.Now()
	for k, area := range share {
		t := c.tiles[k]
		if t.pending != nil {
			// Its raster predates the damage. It is left to finish —
			// canceled on every frame of an animation it never would, and
			// the workers would spend the scroll on rasters nobody adopts —
			// and the tile is stale again from the moment it lands
			// (adoptTile): cc's pending tree likewise finishes the raster of
			// one commit before the next one's starts.
			t.again = true
			if !tileRect(k).Overlaps(view) {
				t.damaged = now
			}
			continue
		}
		if !tileRect(k).Overlaps(view) {
			// Out of view: no pixels are drawn for it now — it is stale
			// until the damage settles or a scroll shows it.
			t.damaged = now
			t.stale = t.has()
			continue
		}
		switch {
		case !t.has() || t.stale:
		case area*2 > contentTileSize*contentTileSize:
			noteTileInvalid("large damage")
			t.stale = true
		default:
			inPlace[k] = true
			if t.held {
				// Its pixels are with the host: there is nothing to
				// repaint a part of, so all of the tile is painted.
				whole = append(whole, tileRect(k))
			}
		}
	}
	if len(inPlace) == 0 {
		return false
	}
	dev = append(whole, dev...)
	// Each damage rectangle is drawn once, with a margin for filters
	// reading around it, and copied into the tiles it touches.
	for _, d := range dev {
		var ks []image.Point
		for _, k := range tilesIn(d) {
			if inPlace[k] {
				ks = append(ks, k)
			}
		}
		if len(ks) == 0 {
			continue
		}
		// Only the part over the tiles repainted here: a damage rectangle
		// can cover a whole page-long subtree (React replacing the page)
		// while only the tiles near the view are kept in place — it was
		// rasterized whole, 50 MB scratch buffers on react.dev's tutorial.
		var over image.Rectangle
		for _, k := range ks {
			over = over.Union(tileRect(k))
		}
		if d = d.Intersect(over); d.Empty() {
			continue
		}
		cc, rec := NewPictureCanvas(d.Inset(-filterPad))
		if s.drawContentInto(window, cc, m, off, layers) {
			return true
		}
		pic := rec.Finish()
		area := d
		if pic.FiltersNear(d, filterPad) {
			area = d.Inset(-filterPad)
		}
		scratch := GetPooledRGBA(image.Rect(0, 0, area.Dx(), area.Dy()), true)
		pic.RasterizeInto(scratch, area.Min)
		if debugTiles {
			tileDbg.inPlace += len(ks)
		}
		for _, k := range ks {
			t := c.tiles[k]
			t.touched = now
			if t.img == nil {
				// Held by the host (the tile's whole rectangle is in dev,
				// first): a fresh buffer, sent whole.
				t.img, t.private, t.held = GetPooledRGBA(image.Rect(0, 0, contentTileSize, contentTileSize), true), true, false
				t.base, t.dirty = 0, image.Rectangle{}
			}
			if !t.private {
				// Shown since its last repaint: the host's scroll layer or
				// a recording may still read the buffer. Write into a copy
				// from the pool and retire the old one (see retiredTile).
				cp := GetPooledRGBA(t.img.Rect, false)
				for y := 0; y < cp.Rect.Dy(); y++ {
					copy(cp.Pix[y*cp.Stride:(y+1)*cp.Stride], t.img.Pix[y*t.img.Stride:])
				}
				c.retire(win, t)
				t.img, t.private = cp, true
				// The version shown is what this one is a repaint of.
				t.base, t.dirty = t.ver, image.Rectangle{}
			}
			tr := tileRect(k)
			r := d.Intersect(tr)
			t.ver = contentTileVer.Add(1)
			t.dirty = t.dirty.Union(r.Sub(tr.Min))
			for y := r.Min.Y; y < r.Max.Y; y++ {
				src := scratch.Pix[scratch.PixOffset(r.Min.X-area.Min.X, y-area.Min.Y):]
				dst := t.img.Pix[t.img.PixOffset(r.Min.X-tr.Min.X, y-tr.Min.Y):]
				copy(dst[:r.Dx()*4], src[:r.Dx()*4])
			}
		}
		PutPooledRGBA(scratch)
	}
	return false
}

// coalesceDamage merges rectangles that overlap or lie within pad of each
// other (each is drawn grown by pad) until none do.
func coalesceDamage(dev []image.Rectangle, pad int) []image.Rectangle {
	out := append([]image.Rectangle(nil), dev...)
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				if out[i].Inset(-pad).Overlaps(out[j]) {
					out[i] = out[i].Union(out[j])
					out = append(out[:j], out[j+1:]...)
					merged = true
					j--
				}
			}
		}
	}
	return out
}

// invalidateAll marks every tile stale (kept on screen until re-rastered
// — invisible tiles are simply dropped) and the recording outdated.
func (c *scrollCache) invalidateAll() {
	c.pic = nil
	for k, t := range c.tiles {
		t.pending.Cancel()
		t.pending, t.again = nil, false
		if !t.has() {
			delete(c.tiles, k)
			continue
		}
		t.stale = true
	}
}

// SetWindow gives back what the view holds for its window when it leaves
// it: its content tiles, its share of the window's tile budget, its GPU
// layers. A scroller a page removed is never drawn again to drop them
// itself (dropCache needs the window it no longer has), and the budget
// counted it — and kept it and the subtree it scrolls alive — until a
// later sweep happened by: on a page nobody scrolls, for as long as it
// stays open.
func (s *ScrollView) SetWindow(w *Window) {
	if old := s.Window(); old != nil && old != w {
		s.dropGPULayers()
		s.dropCache()
		old.TileBudget().Release(s)
		s.coverRasters = nil
	}
	s.BaseWidget.SetWindow(w)
}

// dropCache forgets the cache.
func (s *ScrollView) dropCache() {
	if c := s.cache; c != nil {
		for _, t := range c.tiles {
			t.pending.Cancel()
		}
		if win := s.Window(); win != nil {
			win.TileBudget().Release(s)
		}
	}
	s.cache = nil
	if debugMem {
		s.noteCacheMem()
	}
}

// wholeDeviceRect converts r to whole device pixels, or reports false
// when it does not sit on them.
func wholeDeviceRect(r Rect) (image.Rectangle, bool) {
	x0, y0 := math.Round(float64(r.X)), math.Round(float64(r.Y))
	x1, y1 := math.Round(float64(r.X+r.W)), math.Round(float64(r.Y+r.H))
	ok := math.Abs(float64(r.X)-x0) < 0.01 && math.Abs(float64(r.Y)-y0) < 0.01 &&
		math.Abs(float64(r.X+r.W)-x1) < 0.01 && math.Abs(float64(r.Y+r.H)-y1) < 0.01
	return image.Rect(int(x0), int(y0), int(x1), int(y1)), ok
}

// isWidgetHiddenOrCollapsed mirrors the draw guards a box's own Draw
// applies, for skipping the call entirely.
func isWidgetHiddenOrCollapsed(w Widget) bool {
	if c, ok := w.(interface{ Collapsed() bool }); ok && c.Collapsed() {
		return true
	}
	if h, ok := w.(VisibilityHider); ok && h.VisibilityHidden() {
		return true
	}
	return false
}

// gpuProbe records that content tried to queue a GPU / retained draw
// while rendering into the cache.
// gpuProbe notes that something drawn into a recording asked for the
// window's compositor, and what: by, the key of the first draw queued
// (the widget that draws it, for a video), when it gave one.
type gpuProbe struct {
	used bool
	by   any
}

func (p *gpuProbe) note(key any) {
	if !p.used {
		p.by = key
	}
	p.used = true
}

type gpuProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p gpuProbeCanvas) QueueGPUDraw(func(*GPUFrame)) { p.probe.note(nil) }
func (p gpuProbeCanvas) QueueRetainedGPUDraw(key any, _ Rect, _ func(*GPUFrame)) {
	p.probe.note(key)
}
func (p gpuProbeCanvas) QueueRetainedDraw(key any, _ Rect, _ func(Compositor)) { p.probe.note(key) }
func (p gpuProbeCanvas) ClipBounds() Rect                                      { return p.Canvas.ClipBounds() }

type retainedProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p retainedProbeCanvas) QueueRetainedDraw(key any, _ Rect, _ func(Compositor)) {
	p.probe.note(key)
}

// crossThreadProbeCanvas: a page window's canvas (RFC 0005).
type crossThreadProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p crossThreadProbeCanvas) QueueCrossThreadRetainedDraw(key any, _ Rect, _ func(Compositor)) {
	p.probe.note(key)
}

// videoProbeCanvas: the canvas of a page whose host is in another process
// (a video surface names itself on the window's canvas, not the cache's).
type videoProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p videoProbeCanvas) QueueVideoSurface(key any, _, _, _ Rect, _ uint64) { p.probe.note(key) }
func (p videoProbeCanvas) BackdropFilter(b Rect, s *Path, f ImageFilter) {
	probeBackdrop(p.Canvas, b, s, f)
}
func (p videoProbeCanvas) ClipBounds() Rect        { return probeClip(p.Canvas, false) }
func (p videoProbeCanvas) ClipBoundsLogical() Rect { return probeClip(p.Canvas, true) }

// ContentCached reports whether the last paint drew the content through
// the content cache (diagnostics and tests).
func (s *ScrollView) ContentCached() bool {
	return s.cache != nil && s.cache.valid
}

// TileBuffersForTest returns the content tiles' buffers by tile index and
// the replaced buffers waiting for the host to adopt a later frame.
func (s *ScrollView) TileBuffersForTest() (bufs map[image.Point]*image.RGBA, retired []*image.RGBA) {
	c := s.cache
	if c == nil {
		return nil, nil
	}
	bufs = map[image.Point]*image.RGBA{}
	for k, t := range c.tiles {
		if t.img != nil {
			bufs[k] = t.img
		}
	}
	for _, r := range c.retired {
		retired = append(retired, r.img)
	}
	return bufs, retired
}

// ContentTilesForTest reports the cache's tiles: how many, how many have
// pixels, and how many are still rasterizing.
func (s *ScrollView) ContentTilesForTest() (tiles, ready, pending int) {
	if s.cache == nil {
		return
	}
	for _, t := range s.cache.tiles {
		tiles++
		if t.img != nil && !t.stale {
			ready++
		}
		if t.pending != nil {
			pending++
		}
	}
	return
}

// The probe canvases wrap the recording canvas; an embedded interface
// hides the optional interfaces the recording canvas implements, so they
// forward them: without BackdropFilter a page window's content tiles lost
// every backdrop-filter (tailwindcss.com's blur cards), without ClipAware
// the recording could not cull children outside the clip.

func probeBackdrop(c Canvas, bounds Rect, shape *Path, filter ImageFilter) {
	if bf, ok := c.(BackdropFilterCanvas); ok {
		bf.BackdropFilter(bounds, shape, filter)
	}
}

func probeClip(c Canvas, logical bool) Rect {
	if ca, ok := c.(ClipAware); ok {
		if logical {
			return ca.ClipBoundsLogical()
		}
		return ca.ClipBounds()
	}
	return Rect{X: -1e9, Y: -1e9, W: 2e9, H: 2e9}
}

func (p gpuProbeCanvas) BackdropFilter(b Rect, s *Path, f ImageFilter) {
	probeBackdrop(p.Canvas, b, s, f)
}
func (p gpuProbeCanvas) ClipBoundsLogical() Rect { return probeClip(p.Canvas, true) }

func (p retainedProbeCanvas) BackdropFilter(b Rect, s *Path, f ImageFilter) {
	probeBackdrop(p.Canvas, b, s, f)
}
func (p retainedProbeCanvas) ClipBounds() Rect        { return probeClip(p.Canvas, false) }
func (p retainedProbeCanvas) ClipBoundsLogical() Rect { return probeClip(p.Canvas, true) }

func (p crossThreadProbeCanvas) BackdropFilter(b Rect, s *Path, f ImageFilter) {
	probeBackdrop(p.Canvas, b, s, f)
}
func (p crossThreadProbeCanvas) ClipBounds() Rect        { return probeClip(p.Canvas, false) }
func (p crossThreadProbeCanvas) ClipBoundsLogical() Rect { return probeClip(p.Canvas, true) }

// The probes intercept only their Queue* methods; text drawing looks
// through them for the inner canvas's shaped-line routes.
func (p gpuProbeCanvas) UnwrapCanvas() Canvas         { return p.Canvas }
func (p retainedProbeCanvas) UnwrapCanvas() Canvas    { return p.Canvas }
func (p crossThreadProbeCanvas) UnwrapCanvas() Canvas { return p.Canvas }
