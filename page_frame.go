package qui

import (
	"bytes"
	"image"
	"sync/atomic"
)

// The page compositor frame (RFC 0007 C3).
//
// A page commits its frame as resources, not as pixels to copy: the page
// window's frame is cut into 256-px tiles, each an immutable buffer from
// the pixel pool with a version, and a commit replaces only the tiles whose
// pixels changed. The host takes the frame by reference — the tile list,
// the scroll layers, the overlay draws — and composites from the tiles
// themselves; a tile goes back to the pool when neither the page nor a
// frame the host still holds refers to it. This is the shape of Chromium's
// CompositorFrame: quads that name resources, returned to the client when
// the display compositor is done with them (viz ReturnedResource), where
// the previous design copied every changed pixel twice more — into a
// commit store, then into the view's own copy of the frame.

// PageTile is one tile of a committed page frame. Pix (origin 0,0) holds
// the tile's part of the frame and is never written after the commit that
// made it; Ver names its content, unique among all tiles.
type PageTile struct {
	Pix *image.RGBA
	Ver uint64
	// Empty: every pixel is transparent (nothing of the page's frame is
	// there — the scrolled content shows through from its own layer). An
	// empty tile has no buffer: Pix is nil.
	Empty bool
	size  image.Point
	refs  atomic.Int32
	// free, when set, takes the buffer back instead of the pool (a remote
	// page's tile: shared memory of the page's process).
	free func()
}

var pageTileVer atomic.Uint64

// newPageTile copies r of img into a pooled buffer; the caller owns the
// one reference.
func newPageTile(img *image.RGBA, r image.Rectangle) *PageTile {
	w, h := r.Dx(), r.Dy()
	t := &PageTile{Ver: pageTileVer.Add(1), Empty: true, size: image.Pt(w, h)}
	t.refs.Store(1)
	for y := 0; y < h && t.Empty; y++ {
		t.Empty = allZero(img.Pix[img.PixOffset(r.Min.X, r.Min.Y+y):][:4*w])
	}
	if t.Empty {
		return t
	}
	t.Pix = GetPooledRGBA(image.Rect(0, 0, w, h), false)
	for y := 0; y < h; y++ {
		src := img.Pix[img.PixOffset(r.Min.X, r.Min.Y+y):][: 4*w : 4*w]
		copy(t.Pix.Pix[y*t.Pix.Stride:][:4*w:4*w], src)
	}
	return t
}

// allZero reports whether b is all zero bytes.
func allZero(b []byte) bool {
	for len(b) >= 8 {
		if b[0]|b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] != 0 {
			return false
		}
		b = b[8:]
	}
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// holds reports whether t's pixels equal r of img.
func (t *PageTile) holds(img *image.RGBA, r image.Rectangle) bool {
	w, h := r.Dx(), r.Dy()
	if t == nil || t.size != image.Pt(w, h) {
		return false
	}
	if t.Empty {
		for y := 0; y < h; y++ {
			if !allZero(img.Pix[img.PixOffset(r.Min.X, r.Min.Y+y):][:4*w]) {
				return false
			}
		}
		return true
	}
	if t.Pix == nil {
		return false
	}
	for y := 0; y < h; y++ {
		if !bytes.Equal(img.Pix[img.PixOffset(r.Min.X, r.Min.Y+y):][:4*w], t.Pix.Pix[y*t.Pix.Stride:][:4*w]) {
			return false
		}
	}
	return true
}

func (t *PageTile) retain() {
	if t != nil {
		t.refs.Add(1)
	}
}

// retained1 takes one more reference and returns t.
func (t *PageTile) retained1() *PageTile {
	t.retain()
	return t
}

// release drops one reference; the last returns the buffer to the pool.
func (t *PageTile) release() {
	if t == nil || t.refs.Add(-1) != 0 {
		return
	}
	if t.free != nil {
		t.Pix = nil
		t.free()
		return
	}
	if t.Pix != nil {
		PutPooledRGBA(t.Pix)
		t.Pix = nil
	}
}

// PageCompositorFrame is a committed page frame as the host takes it
// (PageHost.TakeCompositorFrame). It holds a reference to each of its
// tiles until Release.
type PageCompositorFrame struct {
	// Seq numbers commits.
	Seq uint64
	// Size is the page window's frame in device pixels; Tiles its tiles,
	// PageTileSize square (smaller at the right and bottom edges), row by
	// row, Cols to a row.
	Size  image.Point
	Cols  int
	Tiles []*PageTile
	// ChangedRects are the device rectangles whose pixels differ from the
	// frame taken before this one (all of it after a resize); Changed
	// bounds them.
	ChangedRects []image.Rectangle
	Changed      image.Rectangle
	// Layers are the scroll layers of the commit.
	Layers []ScrollLayerFrame
	// Draws are the committed overlay draws (DrawsSeq changes with them);
	// Redraw asks the host to replay them; Forget lists keys whose host
	// textures can go (page_host_retained.go).
	Draws    []PageRetainedDraw
	DrawsSeq uint64
	Redraw   bool
	Forget   []any
	Meta     PageMeta
}

// PageTileSize is the edge of a page frame tile, in device pixels.
const PageTileSize = pageTileSize

// Release drops the frame's references to its tiles. The frame must not be
// drawn from afterwards.
func (f *PageCompositorFrame) Release() {
	for _, t := range f.Tiles {
		t.release()
	}
	f.Tiles = nil
}

// retained returns the frame's tiles with a reference of their own each,
// for a draw that outlives the frame (release them with releaseTiles).
func (f *PageCompositorFrame) retained() []*PageTile {
	out := make([]*PageTile, len(f.Tiles))
	for i, t := range f.Tiles {
		t.retain()
		out[i] = t
	}
	return out
}

func releaseTiles(ts []*PageTile) {
	for _, t := range ts {
		t.release()
	}
}

// Bounds is the frame's rectangle, origin (0, 0).
func (f *PageCompositorFrame) Bounds() image.Rectangle { return image.Rectangle{Max: f.Size} }

// TileRect is tile i's rectangle in the frame.
func (f *PageCompositorFrame) TileRect(i int) image.Rectangle {
	if f.Cols <= 0 {
		return image.Rectangle{}
	}
	return pageTileRect(i%f.Cols, i/f.Cols, f.Size)
}

func pageTileRect(x, y int, size image.Point) image.Rectangle {
	return image.Rect(x*pageTileSize, y*pageTileSize, (x+1)*pageTileSize, (y+1)*pageTileSize).Intersect(image.Rectangle{Max: size})
}

// eachTileIn calls fn with every tile that r touches: its index, the part
// of r inside it (frame coordinates) and the tile's origin.
func eachTileIn(size image.Point, cols int, r image.Rectangle, fn func(i int, part image.Rectangle, origin image.Point)) {
	r = r.Intersect(image.Rectangle{Max: size})
	if r.Empty() || cols <= 0 {
		return
	}
	for y := r.Min.Y / pageTileSize; y <= (r.Max.Y-1)/pageTileSize; y++ {
		for x := r.Min.X / pageTileSize; x <= (r.Max.X-1)/pageTileSize; x++ {
			o := image.Pt(x*pageTileSize, y*pageTileSize)
			fn(y*cols+x, r.Intersect(pageTileRect(x, y, size)), o)
		}
	}
}

// drawRect draws r of the frame through draw, one call per tile part:
// sub is the pixels, at the frame rectangle at. Empty tiles are skipped.
func (f *PageCompositorFrame) drawRect(r image.Rectangle, draw func(sub *image.RGBA, at image.Rectangle)) {
	eachTileIn(f.Size, f.Cols, r, func(i int, part image.Rectangle, o image.Point) {
		t := f.Tiles[i]
		if t == nil || t.Empty || t.Pix == nil {
			return
		}
		draw(t.Pix.SubImage(part.Sub(o)).(*image.RGBA), part)
	})
}

// Flatten returns the frame's own pixels as one image (transparent where
// its tiles are empty): tests, snapshots and the zoom preview. The scroll
// layers' content is not in it.
func (f *PageCompositorFrame) Flatten() *image.RGBA {
	out := image.NewRGBA(f.Bounds())
	f.drawRect(f.Bounds(), func(sub *image.RGBA, at image.Rectangle) {
		copyRGBARectAt(out, at.Min, sub)
	})
	return out
}

// copyRGBARectAt copies src (all of it) to dst at p.
func copyRGBARectAt(dst *image.RGBA, p image.Point, src *image.RGBA) {
	sb := src.Bounds()
	w := sb.Dx()
	for y := 0; y < sb.Dy(); y++ {
		copy(dst.Pix[dst.PixOffset(p.X, p.Y+y):][:4*w], src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y+y):][:4*w])
	}
}
