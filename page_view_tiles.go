package qui

import (
	"image"
	"math"
	"os"
	"sync/atomic"
	"unsafe"
)

// GPU tiles of the committed page frame (RFC 0007 C1). On a GPU-presenting
// host the view no longer blends the page's pixels into the window's 2D
// layer on the CPU: it opens a hole there and composites the frame UNDER
// the 2D layer as 256-px tile textures, each tagged with a version that
// changes only when a commit touched that tile — the way viz draws a
// layer's TileDrawQuads from resources and re-uploads nothing that did not
// change. Browser UI painted over the page (menus, the omnibox popup)
// stays in the 2D layer above it. QUI_PAGE_GPU_TILES=0 keeps the CPU blend.

const pageTileSize = 256

var pageGPUTilesOff = os.Getenv("QUI_PAGE_GPU_TILES") == "0"

// QUI_DEBUG_UPLOADS=1 (also read by internal/render) logs each commit's
// changed rectangle, the tiles it re-uploads.
var pageDebugUploads = os.Getenv("QUI_DEBUG_UPLOADS") == "1"

// pageTileKey names one tile texture of a view's frame.
type pageTileKey struct {
	view *PageView
	x, y int // tile index
}

// pageTilesDrawKey names the retained draw that composites all of them.
type pageTilesDrawKey struct{ view *PageView }

// pageTiles is the view's bookkeeping for the frame's tile textures.
type pageTiles struct {
	size image.Point // the frame size the slices are for
	// dirty is the part of each tile (tile-local pixels) changed since the
	// last scene, and shown the tile version that scene showed: the next
	// one uploads only dirty onto a texture still at shown (cc's partial
	// raster).
	dirty  []image.Rectangle
	shown  []uint64
	cols   int
	forget []pageTileKey // textures of a previous size, released with the next scene
	// used: the view is composited by the GPU (its draws were queued on a
	// GPU host's canvas), with its top-left device pixel at origin.
	used   bool
	origin Point
	// stale: the frame, the layers or what the UI shows of them changed
	// since the scene was built.
	stale bool
}

// noteFrameChanged records that r (frame device pixels) changed in the
// frame just taken; a new frame size restarts the bookkeeping.
func (v *PageView) noteFrameChanged(r image.Rectangle) {
	t := &v.tiles
	if !v.hasFrame {
		return
	}
	sz := v.frame.Size
	if sz != t.size {
		for i := range t.shown {
			t.forget = append(t.forget, pageTileKey{view: v, x: i % t.cols, y: i / t.cols})
		}
		t.size = sz
		t.cols = v.frame.Cols
		t.dirty = make([]image.Rectangle, len(v.frame.Tiles))
		t.shown = make([]uint64, len(v.frame.Tiles))
		r = v.frame.Bounds()
	}
	t.stale = true
	eachTileIn(sz, t.cols, r, func(i int, part image.Rectangle, o image.Point) {
		t.dirty[i] = t.dirty[i].Union(part.Sub(o))
	})
}

// gpuTilesFor reports whether the frame goes to c as GPU tiles: c
// composites retained draws under its 2D layer (a WebGPU host; the CPU
// renderer and test canvases blend instead).
func (v *PageView) gpuTilesFor(c Canvas) bool {
	if pageGPUTilesOff || !v.hasFrame || v.frame.Size.X <= 0 || v.frame.Size.Y <= 0 {
		return false
	}
	_, ok := c.(RetainedCompositorCanvas)
	return ok
}

// The GPU scene.
//
// What a GPU host composites of the page is a scene: the quads of the hole
// layers' content (page_view_hole.go) and of the frame's own tiles, each
// naming the buffer its texture is uploaded from. The view's retained
// draws are queued once and read the current scene when they run; a commit
// or a UI-thread scroll builds a new scene and asks for a frame that
// replays the draws (Window.RequestGPURedraw). The window's 2D layer — a
// hole over the page — is not painted or uploaded again for it, the way a
// display compositor draws a new CompositorFrame of one client without
// touching the others' (before, every page commit repainted the host
// window's 2D layer under the page and uploaded it whole).

// gpuScene is one immutable scene.
type gpuScene struct {
	holes []holeQuad
	tiles []frameQuad
	// covers are the parts of the frame's tiles drawn again above the
	// page's GPU overlays (PageView.overlaid).
	covers []coverQuad
	// owned and backs are the scene's references to its frame tiles and
	// backdrop images. pending are the references of the scenes it
	// replaced, released when this one first runs: a draw running an older
	// scene — on the compositor thread — may still be uploading from those
	// buffers until then.
	owned   []*PageTile
	backs   []*backdropImage
	pending atomic.Pointer[sceneRefs]
	// pinSeq is the commit whose scroll layer buffers the hole quads read
	// (PageHost.pinLayers), unpinned when the scene first runs.
	pinSeq uint64
	ran    atomic.Bool
}

// sceneRefs are references a scene holds.
type sceneRefs struct {
	tiles []*PageTile
	backs []*backdropImage
}

func (r *sceneRefs) release() {
	if r == nil {
		return
	}
	releaseTiles(r.tiles)
	for _, b := range r.backs {
		b.release()
	}
}

// frameQuad is one tile of the frame, or the part of it at src (tile
// pixels) where the tile is not all drawn.
type frameQuad struct {
	tile     *PageTile
	key      pageTileKey
	base     uint64
	dirty    image.Rectangle
	src, dst Rect
}

// coverQuad is part of a frame tile: src in the tile, dst on the host.
type coverQuad struct {
	tile     *PageTile
	key      pageTileKey
	src, dst Rect
}

// pageCoversDrawKey names the overlay draw that composites them.
type pageCoversDrawKey struct{ view *PageView }

// drawSceneCovers is the view's overlay draw: after the page's own.
func (v *PageView) drawSceneCovers(comp Compositor) {
	sc := v.scene.Load()
	if sc == nil {
		return
	}
	for i := range sc.covers {
		q := &sc.covers[i]
		pix := q.tile.Pix
		if pix == nil {
			continue
		}
		comp.DrawPixels(q.key, q.tile.Ver, unsafe.Pointer(&pix.Pix[0]), pix.Stride, pix.Rect.Dx(), pix.Rect.Dy(), false, q.src, q.dst)
	}
}

// firstRun settles what the scene took over: from here on no draw reads
// the scenes before it.
func (sc *gpuScene) firstRun(host *PageHost) {
	sc.pending.Swap(nil).release()
	if sc.ran.CompareAndSwap(false, true) {
		host.unpinLayers(sc.pinSeq)
	}
}

// drawSceneHoles and drawSceneTiles are the view's retained draws: the
// scrolled content, then — after the page's own under draws — the frame.
func (v *PageView) drawSceneHoles(comp Compositor) {
	sc := v.scene.Load()
	if sc == nil {
		return
	}
	sc.firstRun(v.host)
	pc, partial := comp.(PartialPixelsCompositor)
	for i := range sc.holes {
		q := &sc.holes[i]
		if partial && q.base != 0 {
			pc.DrawPixelsPartial(q.key, q.ver, q.base, q.dirty, q.pix, q.stride, q.w, q.h, false, q.src, q.dst)
			continue
		}
		comp.DrawPixels(q.key, q.ver, q.pix, q.stride, q.w, q.h, false, q.src, q.dst)
	}
}

func (v *PageView) drawSceneTiles(comp Compositor) {
	sc := v.scene.Load()
	if sc == nil {
		return
	}
	sc.firstRun(v.host)
	pc, partial := comp.(PartialPixelsCompositor)
	for i := range sc.tiles {
		q := &sc.tiles[i]
		pix := q.tile.Pix
		if pix == nil {
			continue
		}
		tw, th := pix.Rect.Dx(), pix.Rect.Dy()
		if partial && q.base != 0 && q.base != q.tile.Ver {
			pc.DrawPixelsPartial(q.key, q.tile.Ver, q.base, q.dirty, unsafe.Pointer(&pix.Pix[0]), pix.Stride, tw, th, false, q.src, q.dst)
			continue
		}
		comp.DrawPixels(q.key, q.tile.Ver, unsafe.Pointer(&pix.Pix[0]), pix.Stride, tw, th, false, q.src, q.dst)
	}
}

// gpuActive reports whether a GPU host composites the view from its scene.
func (v *PageView) gpuActive() bool {
	return v.tiles.used && v.Window() != nil && len(v.previews) == 0
}

// sceneChanged tells the view that the frame, the layers or what the UI
// shows of them changed: on a GPU host the scene is rebuilt and the draws
// replayed, with no repaint of the window.
func (v *PageView) sceneChanged() {
	v.tiles.stale = true
	if v.gpuActive() {
		v.rebuildScene()
		v.Window().RequestGPURedraw()
	}
}

// rebuildScene makes the scene of the frame and layers the view holds.
// UI thread.
func (v *PageView) rebuildScene() {
	t := &v.tiles
	if !v.hasFrame {
		return
	}
	if t.size != v.frame.Size {
		v.noteFrameChanged(v.frame.Bounds())
	}
	w := v.Window()
	var forget []any
	for _, k := range t.forget {
		forget = append(forget, k)
	}
	t.forget = t.forget[:0]
	ox, oy := t.origin.X, t.origin.Y
	sc := &gpuScene{pinSeq: v.frontSeq}
	size, cols := v.frame.Size, t.cols
	// Where the frame is drawn above a GPU overlay instead of under it.
	var over []image.Rectangle
	for _, p := range v.holePlaces() {
		over = append(over, v.overlaid(p)...)
	}
	for i, tl := range v.frame.Tiles {
		key := pageTileKey{view: v, x: i % cols, y: i / cols}
		if tl == nil || tl.Empty || tl.Pix == nil {
			// Nothing of the frame there (a hole for scrolled content):
			// no texture either.
			if t.shown[i] != 0 {
				forget = append(forget, key)
			}
			t.shown[i], t.dirty[i] = 0, image.Rectangle{}
			continue
		}
		r := pageTileRect(i%cols, i/cols, size)
		tl.retain()
		sc.owned = append(sc.owned, tl)
		parts := []image.Rectangle{r}
		if len(over) > 0 {
			parts = subtractDevice(parts, over)
		}
		for _, part := range parts {
			sr := part.Sub(r.Min)
			sc.tiles = append(sc.tiles, frameQuad{tile: tl, key: key, base: t.shown[i], dirty: t.dirty[i],
				src: Rect{X: float32(sr.Min.X), Y: float32(sr.Min.Y), W: float32(sr.Dx()), H: float32(sr.Dy())},
				dst: Rect{X: ox + float32(part.Min.X), Y: oy + float32(part.Min.Y), W: float32(part.Dx()), H: float32(part.Dy())}})
		}
		t.shown[i], t.dirty[i] = tl.Ver, image.Rectangle{}
	}
	sc.holes, forget = v.holeQuads(ox, oy, forget)
	var backs []holeQuad
	backs, sc.backs, forget = v.backdropQuads(ox, oy, forget)
	sc.holes = append(sc.holes, backs...)
	for _, r := range over {
		eachTileIn(size, cols, r, func(i int, part image.Rectangle, o image.Point) {
			tl := v.frame.Tiles[i]
			if tl == nil || tl.Empty || tl.Pix == nil {
				return
			}
			sr := part.Sub(o)
			sc.covers = append(sc.covers, coverQuad{tile: tl, key: pageTileKey{view: v, x: i % cols, y: i / cols},
				src: Rect{X: float32(sr.Min.X), Y: float32(sr.Min.Y), W: float32(sr.Dx()), H: float32(sr.Dy())},
				dst: Rect{X: ox + float32(part.Min.X), Y: oy + float32(part.Min.Y), W: float32(part.Dx()), H: float32(part.Dy())}})
		})
	}
	if old := v.scene.Load(); old != nil {
		refs := &sceneRefs{tiles: append([]*PageTile(nil), old.owned...), backs: append([]*backdropImage(nil), old.backs...)}
		if op := old.pending.Swap(nil); op != nil {
			refs.tiles = append(refs.tiles, op.tiles...)
			refs.backs = append(refs.backs, op.backs...)
		}
		sc.pending.Store(refs)
	}
	// The hole quads read the layers' tile buffers when the scene first
	// runs: the page keeps them until then.
	v.host.pinLayers(sc.pinSeq)
	v.scene.Store(sc)
	v.fpsNoteScene()
	t.stale = false
	// After the scene: a draw still running the old one has finished by
	// the time a texture is forgotten (the renderer serializes the two),
	// and the new one does not use these.
	if w != nil {
		for _, k := range forget {
			w.ForgetRetainedDraw(k)
		}
	}
}

// drawGPU queues the view's retained draws under the 2D layer and opens
// the page area in it (gpuTilesFor(c) holds): bottom up, the scrolled
// content of the hole layers, the page's own under draws (video), then the
// frame's tiles — the page's pixels, transparent where it left a hole for
// the content or punched one for a video, cover them as in the CPU blend.
func (v *PageView) drawGPU(c Canvas) {
	rc := c.(RetainedCompositorCanvas)
	b := v.Bounds()
	m := c.CurrentMatrix()
	o := Point{X: float32(math.Round(float64(m.A*b.X + m.TX))), Y: float32(math.Round(float64(m.D*b.Y + m.TY)))}
	t := &v.tiles
	if !t.used || t.origin != o || t.stale || t.size != v.frame.Size || v.scene.Load() == nil {
		t.used, t.origin = true, o
		v.rebuildScene()
	}
	size := v.frame.Size
	phys := Rect{X: o.X, Y: o.Y, W: float32(size.X), H: float32(size.Y)}
	rc.QueueRetainedDraw(pageHolesDrawKey{view: v}, phys, v.drawSceneHoles)
	v.queueDraws(c)
	c.ClearRect(b)
	rc.QueueRetainedDraw(pageTilesDrawKey{view: v}, phys, v.drawSceneTiles)
	// Above the page's overlays (queueDraws queued them): what the frame
	// paints over them.
	for _, d := range v.draws {
		if d.Under {
			continue
		}
		// (Queued whenever the page has overlays: which parts of the frame
		// lie over them changes with every scroll, without a paint.)
		if cc, ok := c.(CompositorOverlayCanvas); ok {
			cc.QueueCompositorOverlayDraw(pageCoversDrawKey{view: v}, phys, v.drawSceneCovers)
		}
		break
	}
}

// flattened is what the view shows as one image (zoom preview, tests).
func (v *PageView) flattened() *image.RGBA {
	if !v.hasFrame {
		return nil
	}
	return v.frame.composeWith(v.holePlaces())
}

// forgetGPUTiles releases the view's scene and its textures (the view
// left its window).
func (v *PageView) forgetGPUTiles(w *Window) {
	t := &v.tiles
	sc := v.scene.Swap(nil)
	if w != nil && t.used {
		for i := range t.shown {
			w.ForgetRetainedDraw(pageTileKey{view: v, x: i % max(t.cols, 1), y: i / max(t.cols, 1)})
		}
		for _, k := range t.forget {
			w.ForgetRetainedDraw(k)
		}
		for k := range v.holes.tiles {
			w.ForgetRetainedDraw(k)
		}
		for k := range v.holes.bgs {
			w.ForgetRetainedDraw(k)
		}
		for k := range v.holes.backs {
			w.ForgetRetainedDraw(k)
		}
		w.ForgetRetainedDraw(pageHolesDrawKey{view: v})
		w.ForgetRetainedDraw(pageTilesDrawKey{view: v})
		w.ForgetRetainedDraw(pageCoversDrawKey{view: v})
	}
	// No draw runs the scene any more.
	if sc != nil {
		(&sceneRefs{tiles: sc.owned, backs: sc.backs}).release()
		sc.pending.Swap(nil).release()
		if sc.ran.CompareAndSwap(false, true) {
			v.host.unpinLayers(sc.pinSeq)
		}
	}
	for _, b := range v.holes.backs {
		b.release()
	}
	t.forget = t.forget[:0]
	v.holes.tiles, v.holes.bgs, v.holes.backs = nil, nil, nil
	clear(t.shown) // the textures are gone: the next scene uploads whole tiles
	t.used, t.stale = false, true
}

// SetWindow releases the tile textures when the view leaves its window.
func (v *PageView) SetWindow(w *Window) {
	if old := v.Window(); old != nil && old != w {
		v.forgetGPUTiles(old)
	}
	v.BaseWidget.SetWindow(w)
}
