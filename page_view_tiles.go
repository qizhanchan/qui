package qui

import (
	"image"
	"math"
	"os"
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

// pageTiles is the view's tile bookkeeping: content versions per tile of
// front, bumped by noteFrontChanged.
type pageTiles struct {
	size image.Point // front's size the versions are for
	ver  []uint64    // [y*cols+x]
	// dirty is the part of each tile (tile-local pixels) changed since the
	// last queued draw, and shown the version that draw showed: the next
	// draw uploads only dirty onto a texture still at shown (cc's partial
	// raster).
	dirty  []image.Rectangle
	shown  []uint64
	cols   int
	next   uint64
	forget []pageTileKey // textures of a previous size, released on the UI thread
	used   bool          // a tile draw was queued since the last reset
}

// noteFrontChanged bumps the version of every tile r (front device pixels)
// touches; a new front size (or r covering the frame) restarts them all.
func (v *PageView) noteFrontChanged(r image.Rectangle) {
	t := &v.tiles
	if v.front == nil {
		return
	}
	sz := v.front.Bounds().Size()
	if sz != t.size {
		for y := 0; t.cols > 0 && y < len(t.ver)/t.cols; y++ {
			for x := 0; x < t.cols; x++ {
				t.forget = append(t.forget, pageTileKey{view: v, x: x, y: y})
			}
		}
		t.size = sz
		t.cols = (sz.X + pageTileSize - 1) / pageTileSize
		rows := (sz.Y + pageTileSize - 1) / pageTileSize
		t.ver = make([]uint64, t.cols*rows)
		t.dirty = make([]image.Rectangle, t.cols*rows)
		t.shown = make([]uint64, t.cols*rows)
		r = v.front.Bounds()
	}
	r = r.Intersect(image.Rectangle{Max: sz})
	if r.Empty() {
		return
	}
	t.next++
	for y := r.Min.Y / pageTileSize; y <= (r.Max.Y-1)/pageTileSize; y++ {
		for x := r.Min.X / pageTileSize; x <= (r.Max.X-1)/pageTileSize; x++ {
			i := y*t.cols + x
			t.ver[i] = t.next
			o := image.Pt(x*pageTileSize, y*pageTileSize)
			tile := image.Rectangle{Min: o, Max: o.Add(image.Pt(pageTileSize, pageTileSize))}
			t.dirty[i] = t.dirty[i].Union(r.Intersect(tile).Sub(o))
		}
	}
}

// gpuTilesFor reports whether the frame goes to c as GPU tiles: c
// composites retained draws under its 2D layer (a WebGPU host; the CPU
// renderer and test canvases blend instead).
func (v *PageView) gpuTilesFor(c Canvas) bool {
	if pageGPUTilesOff || v.front == nil || v.front.Bounds().Empty() {
		return false
	}
	_, ok := c.(RetainedCompositorCanvas)
	return ok
}

// drawFrontGPU queues the frame's tiles as a retained draw under the 2D
// layer and opens the page area in the 2D layer (gpuTilesFor(c) holds).
func (v *PageView) drawFrontGPU(c Canvas) {
	rc := c.(RetainedCompositorCanvas)
	w := v.Window()
	for _, k := range v.tiles.forget {
		if w != nil {
			w.ForgetRetainedDraw(k)
		}
	}
	v.tiles.forget = v.tiles.forget[:0]
	if v.tiles.size != v.front.Bounds().Size() {
		v.noteFrontChanged(v.front.Bounds())
	}
	b := v.Bounds()
	m := c.CurrentMatrix()
	ox := float32(math.Round(float64(m.A*b.X + m.TX)))
	oy := float32(math.Round(float64(m.D*b.Y + m.TY)))
	front, t := v.front, &v.tiles
	fb := front.Bounds()
	phys := Rect{X: ox, Y: oy, W: float32(fb.Dx()), H: float32(fb.Dy())}
	c.ClearRect(b)
	ver := append([]uint64(nil), t.ver...) // the versions this draw shows
	base := append([]uint64(nil), t.shown...)
	dirty := append([]image.Rectangle(nil), t.dirty...)
	copy(t.shown, ver)
	clear(t.dirty)
	cols := t.cols
	rc.QueueRetainedDraw(pageTilesDrawKey{view: v}, phys, func(comp Compositor) {
		for i, vr := range ver {
			x, y := i%cols, i/cols
			r := image.Rect(x*pageTileSize, y*pageTileSize, (x+1)*pageTileSize, (y+1)*pageTileSize).Intersect(fb)
			if r.Empty() {
				continue
			}
			pix := unsafe.Pointer(&front.Pix[front.PixOffset(r.Min.X, r.Min.Y)])
			tw, th := r.Dx(), r.Dy()
			key := pageTileKey{view: v, x: x, y: y}
			src := Rect{W: float32(tw), H: float32(th)}
			dst := Rect{X: ox + float32(r.Min.X), Y: oy + float32(r.Min.Y), W: float32(tw), H: float32(th)}
			if pc, ok := comp.(PartialPixelsCompositor); ok && base[i] != 0 && base[i] != vr {
				pc.DrawPixelsPartial(key, vr, base[i], dirty[i], pix, front.Stride, tw, th, false, src, dst)
				continue
			}
			comp.DrawPixels(key, vr, pix, front.Stride, tw, th, false, src, dst)
		}
	})
	t.used = true
}

// forgetGPUTiles releases the view's tile textures (the view left its
// window, or the frame size changed under a CPU host).
func (v *PageView) forgetGPUTiles(w *Window) {
	t := &v.tiles
	if w == nil || !t.used {
		return
	}
	for i := range t.ver {
		w.ForgetRetainedDraw(pageTileKey{view: v, x: i % max(t.cols, 1), y: i / max(t.cols, 1)})
	}
	for _, k := range t.forget {
		w.ForgetRetainedDraw(k)
	}
	t.forget = t.forget[:0]
	w.ForgetRetainedDraw(pageTilesDrawKey{view: v})
	t.used = false
}

// SetWindow releases the tile textures when the view leaves its window.
func (v *PageView) SetWindow(w *Window) {
	if old := v.Window(); old != nil && old != w {
		v.forgetGPUTiles(old)
	}
	v.BaseWidget.SetWindow(w)
}
