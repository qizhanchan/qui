package qui

import (
	"image"
	"math"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/render"
)

// Dirty rectangles and pixel scrolling.
//
// dirtyRegion (window.go) stays the one bounding rectangle every caller
// reads. Alongside it the window keeps up to maxDirtyRects of the
// rectangles that made it up, so a frame whose damage is a few separate
// strips — a scrolled editor's newly exposed rows, its sticky header and
// its scrollbar — repaints those strips instead of their bounding box.
// The list is a hint: it is used only when it still accounts for exactly
// dirtyRegion (a full Invalidate, or any path that sets dirtyRegion
// directly, makes it stale and the frame paints the bounding box).
//
// ScrollPixels moves pixels the previous frame left in the renderer's
// buffer, so content that only moved (a scrolled list or editor) is not
// rasterized again: the frame repaints just what the move exposed.

// maxDirtyRects bounds the rectangle list; past it the frame paints the
// bounding box.
const maxDirtyRects = 8

// unionDirty adds r to the dirty region and its rectangle list.
func (w *Window) unionDirty(r Rect) {
	if r.IsEmpty() {
		return
	}
	w.dirtyRegion = w.dirtyRegion.Union(r)
	if w.compositeOnlyInv == 0 {
		w.noteContentDirty(r)
	}
	if w.dirtyRectsOverflow {
		return
	}
	kept := w.dirtyRects[:0]
	for _, d := range w.dirtyRects {
		if rectContains(d, r) {
			return // already covered (and nothing was removed yet)
		}
		if !rectContains(r, d) {
			kept = append(kept, d)
		}
	}
	w.dirtyRects = append(kept, r)
	if len(w.dirtyRects) > maxDirtyRects {
		w.dirtyRects = w.dirtyRects[:0]
		w.dirtyRectsOverflow = true
	}
}

// resetDirty clears the dirty region and its rectangles.
func (w *Window) resetDirty() {
	// Content damage a frame did not paint (all of it outside the window:
	// a change just below the fold) still changed content a cache holds
	// (widgets/scroll_cache.go prepares tiles beyond the window): keep it
	// for the next painted frame.
	if !w.contentPainted && !w.contentDirtyAll {
		// Merged past maxContentDirty, like a frame's own list: counted as
		// "everything" instead, an animation below the fold (a few frames
		// of it fill the list) made the next painted frame rasterize every
		// content tile of the window again.
		for i, r := range w.contentDirty {
			w.contentCarry, w.contentCarryOwners = addContentDamage(w.contentCarry, w.contentCarryOwners, r, w.contentOwners[i])
		}
	} else if !w.contentPainted && w.contentDirtyAll {
		w.contentCarryAll = true
	}
	w.contentPainted = false
	w.dirtyRegion = Rect{}
	w.damageEpoch++ // the damage is consumed: InvalidateLayout damages anew
	w.dirtyRects = w.dirtyRects[:0]
	w.dirtyRectsOverflow = false
	w.contentDirty = w.contentDirty[:0]
	w.contentOwners = w.contentOwners[:0]
	w.contentDirtyAll = false
}

// maxContentDirty bounds the content-damage list. Past it rectangles are
// merged (Chromium unions damage into a region) rather than the whole
// content counting as damaged: a few antd spinners animate 26 small
// boxes per frame, and "all" re-rasterized every content tile each frame
// (modelscope.cn: ~4 GB/s of tile allocations, GC starving the page).
// Room for a few dozen sources: a rectangle merged from two sources loses
// its source, and every animated layer under it re-records its bitmaps —
// thirty scrolling comments changing in one frame overflowed 16.
const maxContentDirty = 64

func (w *Window) noteContentDirty(r Rect) { w.noteContentDirtyOwned(r, w.currentDamageOwner()) }

// damageOwner is the retained layer a content change belongs to: the
// nearest tile-caching ancestor (OffscreenContentKeeper) of the widget
// that changed. Chromium records a raster invalidation on the layer that
// paints the changed display item; a sibling layer — or a scroller whose
// content the change is not part of — never sees it. Without owners every
// cached scroll view took every content rectangle of the window as its
// own: modelscope.cn's header animation (outside the main scroller but
// overlapping its viewport) re-rendered and copied the main scroller's
// tiles every frame. known is false when the source is not known, which
// every keeper takes as its own.
type damageOwner struct {
	keeper Widget
	known  bool
	// src is the widget whose change it is; nil when not known or when
	// rectangles of several widgets were merged. A layer that keeps
	// bitmaps of its own subtree (an animated layer's children) takes only
	// damage from inside it (ContentDirtyWithin): the display item client
	// of Chromium's raster invalidation.
	src Widget
}

// sameLayer: a and b belong to the same retained layer.
func (o damageOwner) sameLayer(b damageOwner) bool { return o.keeper == b.keeper && o.known == b.known }

// currentDamageOwner is the owner of the damage being recorded now.
func (w *Window) currentDamageOwner() damageOwner {
	if w.damageSrc == nil {
		return damageOwner{}
	}
	// From the source itself: a keeper's own invalidation (new content,
	// a style change) is its own content damage.
	for p := w.damageSrc; p != nil; p = p.Parent() {
		if keepsOffscreen(p) {
			return damageOwner{keeper: p, known: true, src: w.damageSrc}
		}
	}
	return damageOwner{known: true, src: w.damageSrc}
}

// InvalidateRectFrom is InvalidateRect for damage src causes (it moved,
// changed its style, lost a child): a layer that keeps bitmaps of its own
// subtree re-records them only for damage from inside it — Chromium's
// raster invalidation names the display item client that changed. Damage
// recorded with no source counts as everybody's.
func (w *Window) InvalidateRectFrom(src Widget, r Rect) {
	if w == nil {
		return
	}
	if src == nil {
		w.InvalidateRect(r)
		return
	}
	w.withDamageSource(src, func() { w.InvalidateRect(r) })
}

// withDamageSource records the damage fn adds as src's.
func (w *Window) withDamageSource(src Widget, fn func()) {
	prev := w.damageSrc
	w.damageSrc = src
	fn()
	w.damageSrc = prev
}

func (w *Window) noteContentDirtyOwned(r Rect, o damageOwner) {
	if w.contentDirtyAll || r.IsEmpty() {
		return
	}
	if o.src == nil {
	}
	w.contentDirty, w.contentOwners = addContentDamage(w.contentDirty, w.contentOwners, r, o)
}

// addContentDamage adds r (owner o) to a content-damage list of at most
// maxContentDirty rectangles.
func addContentDamage(rects []Rect, owners []damageOwner, r Rect, o damageOwner) ([]Rect, []damageOwner) {
	for i, d := range rects {
		// Covered already — by damage of the same source, or of no known
		// one. A rectangle of another widget's is kept beside it while
		// there is room: a large one would otherwise take in every small
		// one inside it and stand for all their sources at once.
		if rectContains(d, r) && (owners[i].sameLayer(o) || !owners[i].known) &&
			(owners[i].src == o.src || owners[i].src == nil || len(rects) >= maxContentDirty) {
			if owners[i].src != o.src {
				owners[i].src = nil
			}
			return rects, owners
		}
	}
	if len(rects) < maxContentDirty {
		return append(rects, r), append(owners, o)
	}
	// Merge r into the rectangle of the same source whose union with it
	// grows least — it keeps its source — else of the same owner, else
	// into any, which then belongs to every layer. The list still covers
	// every damaged pixel.
	if o.src != nil {
		bi, bg := -1, float32(0)
		for i, d := range rects {
			if owners[i].src != o.src || !owners[i].sameLayer(o) {
				continue
			}
			u := d.Union(r)
			if g := u.W*u.H - d.W*d.H; bi < 0 || g < bg {
				bi, bg = i, g
			}
		}
		if bi >= 0 {
			rects[bi] = rects[bi].Union(r)
			return rects, owners
		}
	}
	best, bestGrow, same := 0, float32(-1), false
	for i, d := range rects {
		ownerMatch := owners[i].sameLayer(o)
		if same && !ownerMatch {
			continue
		}
		u := d.Union(r)
		grow := u.W*u.H - d.W*d.H
		if ownerMatch && !same || bestGrow < 0 || grow < bestGrow {
			best, bestGrow, same = i, grow, ownerMatch
		}
	}
	rects[best] = rects[best].Union(r)
	if !same {
		owners[best] = damageOwner{}
	} else if owners[best].src != o.src {
		owners[best].src = nil
	}
	return rects, owners
}

// InvalidateCompositeRect marks r for repainting without marking its
// content changed: what is drawn there is the same, only its composition
// differs (a sticky header's old and new place while the view under it
// scrolls). Retained layers may reuse their pixels there; everything else
// repaints r as for InvalidateRect.
func (w *Window) InvalidateCompositeRect(r Rect) {
	if w == nil {
		return
	}
	w.compositeOnlyInv++
	w.InvalidateRect(r)
	w.compositeOnlyInv--
}

// CompositeAnimator is an Animator whose damage may be composite-only: it
// moves pixels a retained layer already holds (a translated layer drawn
// over a content cache) without changing any content. The window asks
// after each Tick.
// WidgetAnimator is an Animator that animates one widget: its Tick damage
// is that widget's (damageOwner), so only the retained layers holding the
// widget re-render it.
type WidgetAnimator interface {
	Animator
	AnimatedWidget() Widget
}

type CompositeAnimator interface {
	Animator
	CompositeOnlyDamage() bool
}

// CompositeOnly runs fn with every invalidation it makes counted as
// composite-only (see InvalidateCompositeRect): re-placing fixed / sticky
// boxes for a new scroll offset moves them without changing any content.
func (w *Window) CompositeOnly(fn func()) {
	if w == nil {
		fn()
		return
	}
	w.compositeOnlyInv++
	defer func() { w.compositeOnlyInv-- }()
	fn()
}

// WithoutInvalidation runs fn with the invalidations it makes dropped. For
// a caller that moves widgets in their own coordinate space without moving
// them on screen and invalidates what really changed itself: a scroller
// re-placing its fixed boxes for a new offset, in a frame that does not
// hold the scrolled content (their layout rectangles change by the scroll,
// their pixels not at all).
func (w *Window) WithoutInvalidation(fn func()) {
	if w == nil {
		fn()
		return
	}
	w.noInvalidation++
	defer func() { w.noInvalidation-- }()
	fn()
}

// PaintSeq is the number of frames painted so far: constant while a frame
// paints, so a widget drawn once per clip rectangle can tell the calls of
// one frame apart from the next frame's.
func (w *Window) PaintSeq() uint64 {
	if w == nil {
		return 0
	}
	return w.frameSeq
}

// ContentDirty reports the current frame's content damage in window
// coordinates (see InvalidateCompositeRect); all is true when all of the
// frame's damage counts as content (a full repaint, an overflowing list).
// Valid while the frame paints; the slice must not be retained.
// takeContentCarry merges the damage of unpainted frames into this
// painted frame's.
func (w *Window) takeContentCarry() {
	w.contentPainted = true
	if w.contentCarryAll {
		w.contentDirty, w.contentDirtyAll = w.contentDirty[:0], true
	}
	for i, r := range w.contentCarry {
		w.noteContentDirtyOwned(r, w.contentCarryOwners[i])
	}
	w.contentCarry, w.contentCarryAll = w.contentCarry[:0], false
	w.contentCarryOwners = w.contentCarryOwners[:0]
}

func (w *Window) ContentDirty() (rects []Rect, all bool) {
	if w == nil {
		return nil, true
	}
	return w.contentDirty, w.contentDirtyAll
}

// ContentDirtyWithin reports whether content damage that may come from
// root's subtree (root included) touches r, in window coordinates: damage
// whose source is not known counts, damage from a widget outside the
// subtree — an ancestor repainting for a change of its own, something
// that merely overlaps — does not.
func (w *Window) ContentDirtyWithin(root Widget, r Rect) bool {
	_, hit := w.ContentDirtySourceWithin(root, r)
	return hit
}

// ContentDirtySourceWithin is ContentDirtyWithin with the widget the
// damage came from (nil: not known), for diagnostics.
func (w *Window) ContentDirtySourceWithin(root Widget, r Rect) (Widget, bool) {
	if w == nil || w.contentDirtyAll {
		return nil, true
	}
	for i, d := range w.contentDirty {
		if !d.Intersects(r) {
			continue
		}
		if src := w.contentOwners[i].src; src == nil || src == root || isAncestorWidget(root, src) {
			return src, true
		}
	}
	return nil, false
}

// ContentDirtyFor is ContentDirty restricted to what keeper's content
// holds: damage from widgets inside it (or inside a keeper nested in it)
// and damage of unknown origin. The slice is fresh.
func (w *Window) ContentDirtyFor(keeper Widget) (rects []Rect, all bool) {
	if w == nil {
		return nil, true
	}
	if w.contentDirtyAll {
		return nil, true
	}
	for i, r := range w.contentDirty {
		if o := w.contentOwners[i]; !o.known || o.keeper != nil && (o.keeper == keeper || isAncestorWidget(keeper, o.keeper)) {
			rects = append(rects, r)
		}
	}
	return rects, false
}

// ContentDirtyForExcept is ContentDirtyFor without the damage whose source
// widget is known and for which drop reports true: what the keeper does
// not paint into its retained pixels although it is inside it (a box it
// draws over them).
func (w *Window) ContentDirtyForExcept(keeper Widget, drop func(src Widget) bool) (rects []Rect, all bool) {
	if w == nil {
		return nil, true
	}
	if w.contentDirtyAll {
		return nil, true
	}
	for i, r := range w.contentDirty {
		o := w.contentOwners[i]
		if o.known && !(o.keeper != nil && (o.keeper == keeper || isAncestorWidget(keeper, o.keeper))) {
			continue
		}
		if o.src != nil && drop != nil && drop(o.src) {
			continue
		}
		rects = append(rects, r)
	}
	return rects, false
}

// isAncestorWidget reports whether a is a proper ancestor of b.
func isAncestorWidget(a, b Widget) bool {
	for p := b.Parent(); p != nil; p = p.Parent() {
		if p == a {
			return true
		}
	}
	return false
}

func rectContains(outer, inner Rect) bool {
	return inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

// paintClips is the list of clip rectangles a frame paints: the dirty
// rectangles, clamped to the window and snapped outward to physical
// pixels, when they are a valid and worthwhile split of bounds (the
// clamped, snapped dirty region); otherwise just bounds.
func (w *Window) paintClips(bounds Rect, win Rect, scaleX, scaleY float32) []Rect {
	if w.dirtyRectsOverflow || len(w.dirtyRects) < 2 {
		return []Rect{bounds}
	}
	var union Rect
	for _, d := range w.dirtyRects {
		union = union.Union(d)
	}
	if union != w.dirtyRegion {
		return []Rect{bounds} // something set dirtyRegion directly
	}
	clips := make([]Rect, 0, len(w.dirtyRects))
	var area float32
	for _, d := range w.dirtyRects {
		c := d.Intersect(win)
		if c.IsEmpty() {
			continue
		}
		c = gfx.SnapRectOutward(c, scaleX, scaleY)
		clips = append(clips, c)
		area += c.W * c.H
	}
	// Overlapping or nearly-covering rectangles: one pass is cheaper than
	// several traversals of the tree.
	if len(clips) < 2 || area > 0.7*bounds.W*bounds.H {
		return []Rect{bounds}
	}
	return clips
}

// pixelScroll is a pending ScrollPixels move, in physical pixels.
type pixelScroll struct {
	rect   image.Rectangle
	dx, dy int
}

// ScrollPixels moves the pixels the window last painted inside r (logical
// window coordinates) by (dx, dy) logical pixels, so content that merely
// moved does not have to be rasterized again. It reports whether the move
// will happen; when it returns false nothing changed and the caller must
// repaint r as usual.
//
// On success the window repaints what the move exposed (the part of r the
// moved pixels no longer cover) and carries already-pending damage inside
// r along with the move. Everything else inside r that does not simply
// move with the content — a sticky header, a scrollbar, a caret drawn
// relative to the viewport — the caller must invalidate itself.
//
// A move needs a renderer that keeps its frame in memory (CPU, Metal and
// the GL renderer's CPU path do) and a delta that is a whole number of
// physical pixels; anything else is declined.
func (w *Window) ScrollPixels(r Rect, dx, dy float32) bool {
	if w == nil || (dx == 0 && dy == 0) || r.IsEmpty() {
		return false
	}
	w.assertUIThread("Window.ScrollPixels")
	ps, ok := w.renderer.(render.PixelScroller)
	if !ok || !ps.CanScrollPixels() || w.plat == nil {
		return false
	}
	fbW, fbH := w.plat.framebufferSize()
	if w.lastSize.W <= 0 || w.lastSize.H <= 0 || fbW <= 0 || fbH <= 0 {
		return false
	}
	sx, sy := float32(fbW)/w.lastSize.W, float32(fbH)/w.lastSize.H
	pdx, okx := wholePixels(dx * sx)
	pdy, oky := wholePixels(dy * sy)
	if !okx || !oky {
		return false
	}
	r = r.Intersect(Rect{W: w.lastSize.W, H: w.lastSize.H})
	// Pixels painted over r by something above the caller (an in-window
	// overlay, a drag image, the debug layers) would move with it.
	if w.debugOverlayEnabled || w.highlight != nil || w.coveredByOverlay(r) {
		return false
	}
	if r.IsEmpty() || math.Abs(float64(dx)) >= float64(r.W) || math.Abs(float64(dy)) >= float64(r.H) {
		return false
	}
	// The physical rectangle must be whole pixels too, or the move would
	// smear edge pixels; r is snapped inward so nothing outside it moves.
	x0, y0 := int(math.Ceil(float64(r.X*sx))), int(math.Ceil(float64(r.Y*sy)))
	x1, y1 := int(math.Floor(float64((r.X+r.W)*sx))), int(math.Floor(float64((r.Y+r.H)*sy)))
	if x1-x0 <= intAbs(pdx) || y1-y0 <= intAbs(pdy) {
		return false
	}
	phys := image.Rect(x0, y0, x1, y1)
	inner := Rect{X: float32(x0) / sx, Y: float32(y0) / sy, W: float32(x1-x0) / sx, H: float32(y1-y0) / sy}

	// Damage already pending inside the moved area moves with it: those
	// pixels are stale wherever they end up.
	pending := append([]Rect(nil), w.dirtyRects...)
	if w.dirtyRectsOverflow || len(pending) == 0 {
		pending = []Rect{w.dirtyRegion}
	}
	// Shifted damage keeps its kind: what was composite-only moves as
	// composite-only (the content cache moves with the pixels too), the
	// content damage among it moves as content damage.
	content := append([]Rect(nil), w.contentDirty...)
	owners := append([]damageOwner(nil), w.contentOwners...)
	w.compositeOnlyInv++
	for _, d := range pending {
		if m := d.Intersect(inner); !m.IsEmpty() {
			w.unionDirty(Rect{X: m.X + dx, Y: m.Y + dy, W: m.W, H: m.H}.Intersect(inner))
		}
	}
	w.compositeOnlyInv--
	for i, d := range content {
		if m := d.Intersect(inner); !m.IsEmpty() {
			if sh := (Rect{X: m.X + dx, Y: m.Y + dy, W: m.W, H: m.H}).Intersect(inner); !sh.IsEmpty() {
				w.noteContentDirtyOwned(sh, owners[i])
			}
		}
	}
	// The partly covered pixels at r's edges did not move but hold part
	// of r's old content: repaint them (the dirty clip snaps outward to
	// whole pixels, so the neighbor's share is repainted too).
	if inner.X > r.X {
		w.unionDirty(Rect{X: r.X, Y: r.Y, W: inner.X - r.X, H: r.H})
	}
	if e, ie := r.X+r.W, inner.X+inner.W; e > ie {
		w.unionDirty(Rect{X: ie, Y: r.Y, W: e - ie, H: r.H})
	}
	if inner.Y > r.Y {
		w.unionDirty(Rect{X: r.X, Y: r.Y, W: r.W, H: inner.Y - r.Y})
	}
	if e, ie := r.Y+r.H, inner.Y+inner.H; e > ie {
		w.unionDirty(Rect{X: r.X, Y: ie, W: r.W, H: e - ie})
	}
	// What the move exposes: the strips of inner the shifted pixels leave.
	// Composite-only: the content did not change, only where it shows —
	// a content cache (widgets/scroll_cache.go) already holds it.
	w.compositeOnlyInv++
	defer func() { w.compositeOnlyInv-- }()
	ldx, ldy := float32(pdx)/sx, float32(pdy)/sy
	if ldy > 0 {
		w.unionDirty(Rect{X: inner.X, Y: inner.Y, W: inner.W, H: ldy})
	} else if ldy < 0 {
		w.unionDirty(Rect{X: inner.X, Y: inner.Y + inner.H + ldy, W: inner.W, H: -ldy})
	}
	if ldx > 0 {
		w.unionDirty(Rect{X: inner.X, Y: inner.Y, W: ldx, H: inner.H})
	} else if ldx < 0 {
		w.unionDirty(Rect{X: inner.X + inner.W + ldx, Y: inner.Y, W: -ldx, H: inner.H})
	}
	w.pixelScrolls = append(w.pixelScrolls, pixelScroll{rect: phys, dx: pdx, dy: pdy})
	return true
}

// applyPixelScrolls performs the pending moves in the renderer's buffer,
// before the frame paints, and returns the physical area they touched.
func (w *Window) applyPixelScrolls() image.Rectangle {
	if len(w.pixelScrolls) == 0 {
		return image.Rectangle{}
	}
	var moved image.Rectangle
	if ps, ok := w.renderer.(render.PixelScroller); ok {
		for _, s := range w.pixelScrolls {
			if ps.ScrollPixels(s.rect, s.dx, s.dy) {
				moved = moved.Union(s.rect)
			} else {
				w.Invalidate()
			}
		}
	} else {
		w.Invalidate()
	}
	w.pixelScrolls = w.pixelScrolls[:0]
	return moved
}

func wholePixels(v float32) (int, bool) {
	r := math.Round(float64(v))
	return int(r), math.Abs(float64(v)-r) < 0.01
}

func intAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// paintClip paints the window's content inside clip (logical, already
// snapped to physical pixels): background, tree, overlays and the debug
// layers, all scoped to clip so untouched pixels survive.
func (w *Window) paintClip(canvas Canvas, clip Rect) {
	id := canvas.Save()
	defer canvas.RestoreTo(id)
	canvas.ClipRect(clip)
	// An overlay panel has no background of its own: it draws a rounded
	// card and lets the corners composite through to whatever is behind
	// the window. Clearing to Surface there would paint an opaque
	// rectangle over exactly the pixels the transparency exists for.
	//
	// A window with a GPU pre-render hook (SetPreRender) has its background
	// drawn by the hook, under the 2D layer: clear transparent there too.
	if w.kind == WindowOverlayPanel || w.kind == WindowPopup || w.gpuPre != nil {
		canvas.Clear(ColorTransparent)
	} else {
		canvas.Clear(CurrentTheme().Surface)
	}
	if w.root != nil {
		w.root.Draw(canvas)
	}
	// Overlays paint after the main tree, bottom-of-stack first so a
	// later-pushed overlay sits on top.
	for _, ov := range w.overlays {
		if PaintBoundsOf(ov).Intersects(clip) {
			ov.Draw(canvas)
		}
	}
	for _, ov := range w.exitingOverlays {
		if PaintBoundsOf(ov).Intersects(clip) {
			ov.Draw(canvas)
		}
	}
	if img := w.drag.image; img != nil && PaintBoundsOf(img).Intersects(clip) {
		img.Draw(canvas)
	}
	if w.onRender != nil {
		w.onRender(canvas)
	}
	if w.debugOverlayEnabled {
		w.drawDebugOverlay(canvas)
	}
	w.drawHighlight(canvas)
}

// dirtyArea is the physical area the frame's clips cover (bounds when the
// frame painted one clip).
func dirtyArea(clips []Rect, bounds Rect, sx, sy float32) int {
	if len(clips) == 0 {
		clips = []Rect{bounds}
	}
	var a float32
	for _, c := range clips {
		a += c.W * sx * c.H * sy
	}
	return int(a)
}

// coveredByOverlay reports whether an overlay or the drag image paints
// inside r.
func (w *Window) coveredByOverlay(r Rect) bool {
	for _, ov := range w.overlays {
		if PaintBoundsOf(ov).Intersects(r) {
			return true
		}
	}
	for _, ov := range w.exitingOverlays {
		if PaintBoundsOf(ov).Intersects(r) {
			return true
		}
	}
	if img := w.drag.image; img != nil && PaintBoundsOf(img).Intersects(r) {
		return true
	}
	return false
}
