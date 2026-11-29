package svg

import (
	"image"
	"image/color"
	"os"
	"sync"

	"github.com/qizhanchan/qui"
)

// Document is the root of an SVG scene. It carries the viewBox /
// intrinsic dimensions, a root <g> equivalent, and an internal raster
// cache keyed by (width, height, tint). Both authored-by-hand documents
// (NewDocument + Add) and parsed-from-file documents (Parse*) end up
// as the same type, so callers can interchangeably rasterize, mutate,
// or serialize either.
type Document struct {
	ViewBox ViewBox
	Width   float32
	Height  float32
	Root    Group
	XMLNS   string
	// Aspect is the root's preserveAspectRatio (the zero value: xMidYMid
	// meet).
	Aspect PreserveAspect

	// viewportW/H size a document that has neither a viewBox nor a size
	// (SetViewport).
	viewportW, viewportH float32

	mu    sync.Mutex
	cache map[cacheKey]*image.RGBA
	// order is cache's keys oldest-first, for eviction past
	// maxRasterCache; gen counts invalidations so a raster started before
	// one is not stored after it.
	order []cacheKey
	gen   uint64
}

// maxRasterCache bounds one document's cached rasters. Icon documents are
// shared process-wide, so a tint tween or a resize sweep would otherwise
// add a bitmap per distinct color/size forever.
const maxRasterCache = 32

type cacheKey struct {
	w, h       int
	r, g, b, a uint8
}

// NewDocument starts an empty document with viewBox = (0,0,w,h) and
// Width/Height matching. Add children with Add or by appending to
// Root.Children directly.
func NewDocument(width, height float32) *Document {
	return &Document{
		ViewBox: ViewBox{W: width, H: height},
		Width:   width,
		Height:  height,
		XMLNS:   "http://www.w3.org/2000/svg",
	}
}

// Add appends one or more elements to the document's root group and
// returns the document so calls chain: doc.Add(r).Add(c).
func (d *Document) Add(els ...Element) *Document {
	d.Root.Children = append(d.Root.Children, els...)
	d.invalidateCache()
	return d
}

// invalidateCache clears the raster cache. Called whenever the
// document's shape mutates so subsequent Rasterize calls don't return
// pixels from the old tree.
func (d *Document) invalidateCache() {
	d.mu.Lock()
	d.cache, d.order = nil, nil
	d.gen++
	d.mu.Unlock()
}

// SetViewport sizes the viewport of a document that declares neither a
// viewBox nor a width and height — an inline <svg> sized by CSS: its user
// unit is then one CSS px and percentages resolve against w × h. It has
// no effect on a document that declares its own coordinate system.
func (d *Document) SetViewport(w, h float32) {
	if d.viewportW == w && d.viewportH == h {
		return
	}
	d.viewportW, d.viewportH = w, h
	if d.ViewBox.W <= 0 || d.ViewBox.H <= 0 {
		d.invalidateCache()
	}
}

// SetColor supplies the embedding element's inherited CSS color for currentColor.
// Authored colors on SVG descendants still override this inherited value.
// Instance is a new document drawing what d draws, for a caller that will
// set its own root paints (SetColor, SetRootPaints): the root group is
// copied, the elements below it are shared and must stay unmodified.
func (d *Document) Instance() *Document {
	n := &Document{ViewBox: d.ViewBox, Width: d.Width, Height: d.Height, Root: d.Root, XMLNS: d.XMLNS, Aspect: d.Aspect,
		viewportW: d.viewportW, viewportH: d.viewportH}
	n.Root.Children = n.Root.Children[:len(n.Root.Children):len(n.Root.Children)] // Add reallocates
	return n
}

func (d *Document) SetColor(c qui.Color) {
	if d.Root.Style.Color == SolidPaint(c) {
		return
	}
	d.Root.Style.Color = SolidPaint(c)
	d.invalidateCache()
}

// Once returns the document as a source that is drawn once and not kept
// (gfx.OnceVectorSource): a canvas renders it through a pooled bitmap,
// and the document keeps no raster of it. For a picture that is replaced
// before it is drawn again — Rasterize would keep one bitmap per
// picture, each the size of what it covers.
func (d *Document) Once() qui.VectorSource {
	if d == nil {
		return nil
	}
	return onceDocument{d}
}

type onceDocument struct{ d *Document }

func (o onceDocument) Rasterize(width, height int, tint qui.Color) image.Image {
	if width <= 0 || height <= 0 {
		return nil
	}
	img := rasterizeDocument(o.d, width, height)
	if a := byteFrom(tint.A); a != 0 {
		applyTint(img, color.RGBA{R: byteFrom(tint.R), G: byteFrom(tint.G), B: byteFrom(tint.B), A: a})
	}
	return img
}

func (o onceDocument) RasterizeRegion(dst *image.RGBA, w, h int, origin image.Point, tint qui.Color) {
	rasterizeDocumentAt(o.d, dst, w, h, origin)
	if a := byteFrom(tint.A); a != 0 {
		applyTint(dst, color.RGBA{R: byteFrom(tint.R), G: byteFrom(tint.G), B: byteFrom(tint.B), A: a})
	}
}

func (o onceDocument) RasterizeInto(dst *image.RGBA, tint qui.Color) {
	rasterizeDocumentInto(o.d, dst)
	if a := byteFrom(tint.A); a != 0 {
		applyTint(dst, color.RGBA{R: byteFrom(tint.R), G: byteFrom(tint.G), B: byteFrom(tint.B), A: a})
	}
}

// Rasterize renders the document at the requested pixel size and tint.
// Repeat calls with the same arguments return the same cached
// *image.RGBA — callers must not mutate the returned image.
//
// width or height <= 0 returns nil. This matches the predecessor
// Icon.Rasterize behavior so existing callsites (Button.IconVector,
// toolbars) stay no-op safe when computing size from an empty
// rect.
func (d *Document) Rasterize(width, height int, tint qui.Color) image.Image {
	if d == nil || width <= 0 || height <= 0 {
		return nil
	}
	key := cacheKey{
		w: width, h: height,
		r: byteFrom(tint.R), g: byteFrom(tint.G),
		b: byteFrom(tint.B), a: byteFrom(tint.A),
	}
	d.mu.Lock()
	if img, ok := d.cache[key]; ok {
		d.mu.Unlock()
		return img
	}
	gen := d.gen
	d.mu.Unlock()

	// Render without the lock: other sizes/tints of a shared icon need
	// not wait on this one. Two callers racing on the same key both
	// render; the first to store wins.
	img := rasterizeDocument(d, width, height)
	// Both rasterizers produce premultiplied image.RGBA. Multiplying a
	// second time darkens translucent authored colors and antialiased edges.
	if key.a != 0 {
		applyTint(img, color.RGBA{R: key.r, G: key.g, B: key.b, A: key.a})
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gen != gen {
		return img // the document changed mid-render; don't cache stale pixels
	}
	if prev, ok := d.cache[key]; ok {
		return prev
	}
	if d.cache == nil {
		d.cache = make(map[cacheKey]*image.RGBA)
	}
	if len(d.order) >= maxRasterCache {
		delete(d.cache, d.order[0])
		d.order = d.order[1:]
	}
	d.cache[key] = img
	d.order = append(d.order, key)
	return img
}

// ParseFile opens path and parses its contents. Mirrors the previous
// signature so existing callers don't need to change.
func ParseFile(path string) (*Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Parse(f)
}

// MustParseBytes panics on parse failure. Appropriate for go:embed
// constants whose validity is asserted at build time.
func MustParseBytes(data []byte) *Document {
	doc, err := ParseBytes(data)
	if err != nil {
		panic(err)
	}
	return doc
}

// SetRootPaints supplies the embedding CSS cascade's fill and stroke.
func (d *Document) SetRootPaints(fill, stroke Paint) {
	if d.Root.Style.Fill == fill && d.Root.Style.Stroke == stroke {
		return
	}
	d.Root.Style.Fill, d.Root.Style.Stroke = fill, stroke
	d.invalidateCache()
}
