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
	// disabled: the content needed the window canvas (GPU draws).
	disabled bool
	seq      uint64 // window paint the damage was last applied for
	seqSet   bool
	layers   []Widget // animated layers and their covers, kept out of it (anim_layer.go)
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
	t.img, t.captured = nil, false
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
	if s.cache != nil && s.cache.disabled && s.cache.content == s.Content {
		return false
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
		rects, all := win.ContentDirtyFor(s)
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
				c.disabled = true
				s.dropCache()
				s.dropGPULayers()
				s.leaveHole()
				return false
			}
		}
		c.valid = true
	}

	// The tiles this frame shows, and the ones kept ready around them.
	view := need.Add(off)
	ready, farOK := s.readyArea(view, mc, off)
	if s.prepareTiles(canvas, m, off, view, ready, farOK, layers, seq) {
		c.disabled = true
		s.dropCache()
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
		hole = s.frameHole(win, s.holeWanted(canvas, win, vp, phys), phys, painted)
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
	if !s.drawGPULayers(canvas, effClip, vp, layers, seq) {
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
// ancestor clip, united with the canvas's current clip. False when it
// cannot be worked out.
func (s *ScrollView) visibleDevice(win *Window, m Matrix, vp Rect, ca ClipAware) (image.Rectangle, bool) {
	vpWin := RectInWindow(s, vp)
	if vpWin.IsEmpty() {
		return image.Rectangle{}, false
	}
	b := win.Bounds()
	visWin := vpWin.Intersect(Rect{W: b.W, H: b.H})
	if visWin.IsEmpty() {
		return image.Rectangle{}, false
	}
	full := UnclippedRectInWindow(s, vp)
	local := Rect{X: vp.X + (visWin.X - full.X), Y: vp.Y + (visWin.Y - full.Y), W: visWin.W, H: visWin.H}
	toDev := func(r Rect) image.Rectangle {
		d := m.TransformRect(r)
		return image.Rect(int(math.Floor(float64(d.X))), int(math.Floor(float64(d.Y))),
			int(math.Ceil(float64(d.X+d.W))), int(math.Ceil(float64(d.Y+d.H))))
	}
	vis := toDev(local)
	cb := ca.ClipBounds()
	clip := image.Rect(int(math.Floor(float64(cb.X))), int(math.Floor(float64(cb.Y))),
		int(math.Ceil(float64(cb.X+cb.W))), int(math.Ceil(float64(cb.Y+cb.H))))
	return vis.Union(clip), true
}

// noteCacheMem publishes the cache's bytes to the QUI_DEBUG_MEM report.
func (s *ScrollView) noteCacheMem() {
	c := s.cache
	if c == nil {
		memNote("content-tiles", s, 0, 0)
		memNote("content-recording", s, 0, 0)
		return
	}
	n, b := 0, 0
	for _, t := range c.tiles {
		if t.img != nil {
			n++
			b += len(t.img.Pix)
		}
	}
	memNote("content-tiles", s, b, n)
	memNote("content-recording", s, c.pic.Bytes(), c.pic.Len())
}

// readyArea is the content device area whose tiles are kept rasterized:
// the view, a view height above and below, half a width either side,
// within the content — narrowed (sides first) to what the window's tile
// budget grants it as "soon" tiles after the view's own, as Chromium's
// tile manager shrinks its interest area to its memory budget. The view
// itself is always kept. farOK is how many bytes of tiles outside that
// area the cache may go on holding.
func (s *ScrollView) readyArea(view image.Rectangle, mc Matrix, off image.Point) (ready image.Rectangle, farOK int64) {
	within := func(r image.Rectangle) image.Rectangle {
		if ext := s.contentExtent(mc, off); !ext.Empty() {
			return r.Intersect(ext.Union(view))
		}
		return r
	}
	mx, my := view.Dx()/2, view.Dy()
	r := within(image.Rect(view.Min.X-mx, view.Min.Y-my, view.Max.X+mx, view.Max.Y+my))
	now := tileBytes(view)
	// What is held outside the area asked for: kept, if there is room.
	held := 0
	for k, t := range s.cache.tiles {
		if t.img != nil && !tileRect(k).Overlaps(r) {
			held += len(t.img.Pix)
		}
	}
	soonOK, farOK := s.Window().TileBudget().Reserve(s, int64(now), int64(tileBytes(r)-now), int64(held))
	limit := now + int(soonOK)
	if tileBytes(r) <= limit {
		return r, farOK
	}
	r = within(image.Rect(view.Min.X, view.Min.Y-my, view.Max.X, view.Max.Y+my))
	for tileBytes(r) > limit && my > 0 {
		my = my * 3 / 4
		if my < contentTileSize {
			my = 0
		}
		r = within(image.Rect(view.Min.X, view.Min.Y-my, view.Max.X, view.Max.Y+my))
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

// prepareTiles makes sure every tile of view has pixels (waiting for the
// rasters of those that have none) and that those of ready are on their
// way; it drops tiles far outside ready. True means the content needed
// the window's GPU canvas.
func (s *ScrollView) prepareTiles(canvas Canvas, m Matrix, off image.Point, view, ready image.Rectangle, farOK int64, layers []cacheLayer, seq uint64) bool {
	c := s.cache
	win := s.Window()
	need := func(k image.Point, visible bool) (*contentTile, bool) {
		t := c.tiles[k]
		if t == nil {
			t = &contentTile{}
			c.tiles[k] = t
		}
		t.used = seq
		if (t.img != nil && !t.stale) || t.pending != nil {
			return t, true
		}
		if !visible && !t.damaged.IsZero() {
			if wait := offscreenSettle - time.Since(t.damaged); wait > 0 {
				// Still being damaged off screen: come back once it settles.
				win.RequestTickAt(time.Now().Add(wait))
				return t, true
			}
			t.damaged = time.Time{}
		}
		tr := tileRect(k)
		if c.pic == nil || !tr.In(c.picRect) {
			if s.recordInterest(canvas, m, off, ready.Union(tr), layers) {
				return nil, false
			}
		}
		prio := 2
		if visible {
			prio = 0
		}
		var task *RasterTask
		task = ScheduleRaster(c.pic, tileRasterRect(c.pic, tr), prio, func(*RasterTask) {
			win.PostJob(func() { s.adoptTile(c, t, task, k) })
		})
		t.pending = task
		if task.Done() {
			s.adoptTile(c, t, task, k)
		}
		return t, true
	}
	visible := tilesIn(view)
	for _, k := range visible {
		if _, ok := need(k, true); !ok {
			return true
		}
	}
	for _, k := range tilesIn(ready) {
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
		if (t.img == nil || t.stale) && t.pending != nil {
			task := t.pending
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
	// So do the stale pixels of tiles out of view: they are being
	// rasterized again, and until then nothing shows them (a scroll that
	// reaches one first waits for its raster, like a tile never
	// rasterized).
	keep := ready
	inView := view.Inset(-contentTileSize)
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
			if d := rectDistance(tileRect(k), view); t.img != nil && !t.stale && t.pending == nil && farOK > 0 && d <= reach {
				far = append(far, farTile{k, d})
				continue
			}
			t.pending.Cancel()
			c.retire(s.Window(), t)
			delete(c.tiles, k)
		} else if t.stale && !tileRect(k).Overlaps(inView) {
			c.retire(s.Window(), t)
			t.stale, t.private = false, false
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
			if n := int64(len(t.img.Pix)); kept+n <= farOK {
				kept += n
				continue
			}
			c.retire(s.Window(), t)
			delete(c.tiles, f.k)
		}
	}
	return false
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
	out := image.NewRGBA(image.Rect(0, 0, contentTileSize, contentTileSize))
	for y := 0; y < contentTileSize; y++ {
		copy(out.Pix[y*out.Stride:(y+1)*out.Stride], img.Pix[img.PixOffset(filterPad, filterPad+y):])
	}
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
	wasStale := t.stale && t.img != nil
	c.retire(s.Window(), t)
	t.img, t.stale, t.private = img, false, false
	t.ver, t.base, t.dirty = contentTileVer.Add(1), 0, image.Rectangle{}
	if wasStale {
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
	now := time.Now()
	for k, area := range share {
		t := c.tiles[k]
		if !tileRect(k).Overlaps(view) {
			// Out of view: no pixels are drawn for it now — it is stale
			// until the damage settles or a scroll shows it.
			t.damaged = now
			if t.pending != nil {
				t.pending.Cancel()
				t.pending = nil
			}
			t.stale = t.img != nil
			continue
		}
		switch {
		case t.pending != nil:
			// Its raster predates the damage: raster it again.
			t.pending.Cancel()
			t.pending = nil
			t.stale = t.img != nil
		case t.img == nil || t.stale:
		case area*2 > contentTileSize*contentTileSize:
			noteTileInvalid("large damage")
			t.stale = true
		default:
			inPlace[k] = true
		}
	}
	if len(inPlace) == 0 {
		return false
	}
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
		t.pending = nil
		if t.img == nil {
			delete(c.tiles, k)
			continue
		}
		t.stale = true
	}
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
type gpuProbe struct{ used bool }

type gpuProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p gpuProbeCanvas) QueueGPUDraw(func(*GPUFrame)) { p.probe.used = true }
func (p gpuProbeCanvas) QueueRetainedGPUDraw(any, Rect, func(*GPUFrame)) {
	p.probe.used = true
}
func (p gpuProbeCanvas) QueueRetainedDraw(any, Rect, func(Compositor)) { p.probe.used = true }
func (p gpuProbeCanvas) ClipBounds() Rect                              { return p.Canvas.ClipBounds() }

type retainedProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p retainedProbeCanvas) QueueRetainedDraw(any, Rect, func(Compositor)) { p.probe.used = true }

// crossThreadProbeCanvas: a page window's canvas (RFC 0005).
type crossThreadProbeCanvas struct {
	Canvas
	probe *gpuProbe
}

func (p crossThreadProbeCanvas) QueueCrossThreadRetainedDraw(any, Rect, func(Compositor)) {
	p.probe.used = true
}

// ContentCached reports whether the last paint drew the content through
// the content cache (diagnostics and tests).
func (s *ScrollView) ContentCached() bool {
	return s.cache != nil && s.cache.valid && !s.cache.disabled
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
