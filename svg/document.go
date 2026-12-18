package svg

import (
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/internal/vraster"
)

// ViewBox is a viewBox rectangle.
type ViewBox struct{ X, Y, W, H float32 }

// Document is a parsed SVG document. It is drawn at any size through
// Rasterize (cached per size and tint) or Once; both satisfy
// qui.VectorSource. A Document is safe for concurrent rasterization.
type Document struct {
	// ViewBox, Width, Height and Aspect describe the root <svg>: its
	// viewBox (zero when absent), its absolute width and height (zero
	// when absent, auto or a percentage) and its preserveAspectRatio.
	ViewBox ViewBox
	Width   float32
	Height  float32
	Aspect  PreserveAspect

	dom          *dom
	baseDir      string
	resourceRoot string

	mu         sync.Mutex
	viewportW  float32
	viewportH  float32
	colorSet   bool
	color      qui.Color
	rootFill   Paint
	rootStroke Paint
	tree       *rtree
	treeKey    treeKey
	cache      map[cacheKey]*image.RGBA
	order      []cacheKey
	gen        uint64
}

type treeKey struct {
	vw, vh       float64
	winW, winH   float64
	color        qui.Color
	colorSet     bool
	fill, stroke Paint
}

type cacheKey struct {
	w, h       int
	r, g, b, a uint8
}

const maxRasterCache = 32

// Options tune parsing.
type Options struct {
	// BaseDir resolves relative hrefs of <image> elements.
	BaseDir string
	// ResourceRoot bounds what they may read (default BaseDir): an href
	// resolving outside it loads nothing.
	ResourceRoot string
}

// Parse reads a document.
func Parse(r io.Reader) (*Document, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return ParseBytes(data)
}

// ParseBytes parses a document held in memory.
func ParseBytes(data []byte) (*Document, error) { return ParseWithOptions(data, Options{}) }

// ParseFile parses a file; relative image hrefs resolve next to it.
func ParseFile(path string) (*Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	return ParseWithOptions(data, Options{BaseDir: dir})
}

// MustParseBytes panics on a parse error (for embedded assets).
func MustParseBytes(data []byte) *Document {
	d, err := ParseBytes(data)
	if err != nil {
		panic(err)
	}
	return d
}

// ParseWithOptions parses data.
func ParseWithOptions(data []byte, o Options) (*Document, error) {
	dm, err := parseDOM(data)
	if dm == nil {
		if err == nil {
			err = errBadValue
		}
		return nil, err
	}
	d := &Document{dom: dm, baseDir: o.BaseDir, resourceRoot: o.ResourceRoot}
	dm.style(d.loadResource)
	root := dm.root
	if root.name != "svg" {
		return d, nil // renders nothing, like a browser
	}
	if vb, _, ok := parseViewBox(root.attrOr("viewBox", "")); ok {
		d.ViewBox = ViewBox{X: float32(vb.X0), Y: float32(vb.Y0), W: float32(vb.X1 - vb.X0), H: float32(vb.Y1 - vb.Y0)}
	}
	d.Width = rootLength(root, "width")
	d.Height = rootLength(root, "height")
	d.Aspect = parsePreserveAspect(root.attrOr("preserveAspectRatio", ""))
	return d, nil
}

// rootLength is an absolute root width / height (0 for auto, %, none).
func rootLength(root *node, name string) float32 {
	v, ok := root.attr(name)
	if d, has := root.decl[name]; has && d.prio > 0 {
		v, ok = d.value, true
	}
	if !ok {
		return 0
	}
	l, ok := parseLength(v)
	if !ok || l.u == uPercent || l.v <= 0 {
		return 0
	}
	c := lengthCtx{fontSize: 16, rootFont: 16}
	return float32(c.resolve(l, axisX))
}

// Instance is a new Document sharing d's parsed content, for a caller
// that sets its own context (SetColor, SetRootPaints, SetViewport).
func (d *Document) Instance() *Document {
	d.mu.Lock()
	defer d.mu.Unlock()
	return &Document{ViewBox: d.ViewBox, Width: d.Width, Height: d.Height, Aspect: d.Aspect, dom: d.dom,
		baseDir: d.baseDir, resourceRoot: d.resourceRoot, viewportW: d.viewportW, viewportH: d.viewportH,
		colorSet: d.colorSet, color: d.color, rootFill: d.rootFill, rootStroke: d.rootStroke}
}

func (d *Document) invalidate() {
	d.cache, d.order = nil, nil
	d.gen++
}

// SetViewport sizes the viewport of a document without a viewBox or size
// (an inline <svg> sized by CSS): percentages resolve against it.
func (d *Document) SetViewport(w, h float32) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.viewportW == w && d.viewportH == h {
		return
	}
	d.viewportW, d.viewportH = w, h
	if d.ViewBox.W <= 0 || d.ViewBox.H <= 0 {
		d.invalidate()
	}
}

// SetColor is the color the root inherits (currentColor) from the
// embedding element.
func (d *Document) SetColor(c qui.Color) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.colorSet && d.color == c {
		return
	}
	d.color, d.colorSet = c, true
	d.invalidate()
}

// SetRootPaints gives the root element fill and stroke declarations from
// the embedding CSS cascade (a zero Paint leaves that property alone).
func (d *Document) SetRootPaints(fill, stroke Paint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.rootFill == fill && d.rootStroke == stroke {
		return
	}
	d.rootFill, d.rootStroke = fill, stroke
	d.invalidate()
}

// coordinateSystem is the root user space: the viewBox, else the root's
// size, else the viewport.
func (d *Document) coordinateSystem(w, h float64) (vraster.Rect, bool) {
	if d.ViewBox.W > 0 && d.ViewBox.H > 0 {
		return vraster.Rect{X0: float64(d.ViewBox.X), Y0: float64(d.ViewBox.Y), X1: float64(d.ViewBox.X + d.ViewBox.W), Y1: float64(d.ViewBox.Y + d.ViewBox.H)}, true
	}
	vw, vh := w, h
	if d.viewportW > 0 && d.viewportH > 0 {
		vw, vh = float64(d.viewportW), float64(d.viewportH)
	}
	if d.Width > 0 {
		vw = float64(d.Width)
	}
	if d.Height > 0 {
		vh = float64(d.Height)
	}
	return vraster.Rect{X1: vw, Y1: vh}, vw > 0 && vh > 0
}

// rtree is a built document: the root's content in root user space, and
// what the outermost <svg> does as a CSS box — its transform (in CSS px
// of the viewport, around its transform-origin) and its background.
type rtree struct {
	g          *rgroup
	transform  affine
	background vraster.Color
}

// treeFor returns the render tree for a root user space of vw × vh in a
// CSS viewport of winW × winH. The caller holds d.mu.
func (d *Document) treeFor(vw, vh, winW, winH float64) *rtree {
	key := treeKey{vw, vh, winW, winH, d.color, d.colorSet, d.rootFill, d.rootStroke}
	if d.tree != nil && d.treeKey == key {
		return d.tree
	}
	var ctx *rootContext
	if d.colorSet || d.rootFill != (Paint{}) || d.rootStroke != (Paint{}) {
		ctx = &rootContext{color: d.color, colorSet: d.colorSet, fill: d.rootFill, stroke: d.rootStroke}
	}
	d.tree = d.buildTree(vw, vh, winW, winH, ctx)
	d.treeKey = key
	return d.tree
}

type rootContext struct {
	color        qui.Color
	colorSet     bool
	fill, stroke Paint
}

// buildTree builds the document.
func (d *Document) buildTree(vw, vh, winW, winH float64, rc *rootContext) *rtree {
	if d.dom == nil || d.dom.root.name != "svg" {
		return nil
	}
	root := d.dom.root
	b := &builder{d: d.dom, doc: d, winW: winW, winH: winH, vpW: vw, vpH: vh, rootFont: 16,
		active: map[*node]bool{}, styles: map[*node]*cstyle{}, root: initialStyle(), rootNode: root}
	if rc != nil {
		if rc.colorSet {
			b.root.color = vraster.Color{R: rc.color.R, G: rc.color.G, B: rc.color.B, A: rc.color.A}
		}
		// The embedding cascade's fill / stroke sit at author level on the
		// root: above its presentation attributes, below its style
		// attribute.
		for prop, p := range map[string]Paint{"fill": rc.fill, "stroke": rc.stroke} {
			if p == (Paint{}) {
				continue
			}
			if old, ok := root.decl[prop]; !ok || old.prio <= 1 {
				defer func(prop string, old declValue, had bool) {
					if had {
						root.decl[prop] = old
					} else {
						delete(root.decl, prop)
					}
				}(prop, old, ok)
				root.decl[prop] = declValue{value: p.value, prio: 1}
			}
		}
	}
	s := computeStyle(&b.root, root)
	s.displayNone = false // Chrome draws a standalone root regardless
	b.styles[root] = &s
	b.rootFont = s.fontSize
	t := &rtree{transform: identity}
	if d, ok := root.decl["background-color"]; ok && d.prio > 0 {
		if c, ok := parseColor(d.value); ok {
			t.background = c
		} else if strings.EqualFold(strings.TrimSpace(d.value), "currentcolor") {
			t.background = s.color
		}
	}
	// The outermost svg is a CSS box: its transform applies in the CSS
	// pixels of the viewport, around transform-origin (default 50% 50%).
	tm, ok := identity, false
	if dv, has := root.decl["transform"]; has && dv.prio > 0 {
		tm, ok = parseTransform(s.transform, true)
	} else if v, has := root.attr("transform"); has {
		tm, ok = parseTransform(v, false)
	}
	if ok && tm != identity {
		org := s.transformOrigin
		if org == "" {
			org = "50% 50%"
		}
		ss := s
		ss.transformOrigin, ss.transformBox = org, "view-box"
		ow, oh := b.vpW, b.vpH
		b.vpW, b.vpH = winW, winH
		ox, oy := b.transformOrigin(&ss, nil)
		b.vpW, b.vpH = ow, oh
		t.transform = vraster.Translate(ox, oy).Mul(tm).Mul(vraster.Translate(-ox, -oy))
	}
	g := (&rgroup{m: identity, opacity: 1, kids: b.buildKids(root, &s, nil)}).finish()
	w := b.wrap(root, &s, g)
	if w == nil {
		return t
	}
	if wg, ok := w.(*rgroup); ok {
		t.g = wg
	} else {
		t.g = (&rgroup{m: identity, opacity: 1, kids: []rnode{w}}).finish()
	}
	return t
}

// The DOM's decl maps are shared by Instances; building with root
// paints edits the root's map, so builds are serialized.
var buildMu sync.Mutex

// render draws the document at fullW × fullH into img, which holds the
// part of that picture at origin.
func (d *Document) render(img *image.RGBA, fullW, fullH int, origin image.Point) {
	if d == nil || fullW <= 0 || fullH <= 0 {
		return
	}
	vb, ok := d.coordinateSystem(float64(fullW), float64(fullH))
	if !ok {
		return
	}
	// The root's CSS size: its width and height, else the picture's.
	cssW, cssH := float64(d.Width), float64(d.Height)
	if cssW <= 0 {
		cssW = float64(fullW)
	}
	if cssH <= 0 {
		cssH = float64(fullH)
	}
	d.mu.Lock()
	buildMu.Lock()
	tree := d.treeFor(vb.X1-vb.X0, vb.Y1-vb.Y0, cssW, cssH)
	buildMu.Unlock()
	d.mu.Unlock()
	if tree == nil {
		return
	}
	toPx := vraster.ScaleXY(float64(fullW)/cssW, float64(fullH)/cssH)
	if origin != (image.Point{}) {
		toPx = vraster.Translate(-float64(origin.X), -float64(origin.Y)).Mul(toPx)
	}
	ctx := vraster.NewContext(img)
	defer ctx.Release()
	if tree.background.A > 0 {
		bg := vraster.Solid(tree.background)
		ctx.FillPath(rectPath(vraster.Rect{X1: cssW, Y1: cssH}), toPx, vraster.NonZero, &bg, true)
	}
	if tree.g == nil {
		return
	}
	m := toPx.Mul(tree.transform).Mul(viewBoxTransform(vb, d.Aspect, 0, 0, cssW, cssH))
	r := &renderer{ctx: ctx, rootScale: math.Sqrt(math.Abs(toPx.Det()))}
	r.node(tree.g, m)
}

// Rasterize draws the document at width × height, recolored by tint
// when its alpha is not zero (every painted pixel takes the tint's
// color, keeping its coverage). Results are cached per size and tint;
// callers must not modify the returned image.
func (d *Document) Rasterize(width, height int, tint qui.Color) image.Image {
	if d == nil || width <= 0 || height <= 0 {
		return nil
	}
	key := cacheKey{w: width, h: height, r: byteFrom(tint.R), g: byteFrom(tint.G), b: byteFrom(tint.B), a: byteFrom(tint.A)}
	d.mu.Lock()
	if img, ok := d.cache[key]; ok {
		d.mu.Unlock()
		return img
	}
	gen := d.gen
	d.mu.Unlock()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	d.render(img, width, height, image.Point{})
	if key.a != 0 {
		applyTint(img, key.r, key.g, key.b, key.a)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gen != gen {
		return img
	}
	if prev, ok := d.cache[key]; ok {
		return prev
	}
	if d.cache == nil {
		d.cache = map[cacheKey]*image.RGBA{}
	}
	if len(d.order) >= maxRasterCache {
		delete(d.cache, d.order[0])
		d.order = d.order[1:]
	}
	d.cache[key] = img
	d.order = append(d.order, key)
	return img
}

// Once is the document as a source drawn once and not cached.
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
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	o.d.render(img, width, height, image.Point{})
	if a := byteFrom(tint.A); a != 0 {
		applyTint(img, byteFrom(tint.R), byteFrom(tint.G), byteFrom(tint.B), a)
	}
	return img
}

func (o onceDocument) RasterizeRegion(dst *image.RGBA, w, h int, origin image.Point, tint qui.Color) {
	o.d.render(dst, w, h, origin)
	if a := byteFrom(tint.A); a != 0 {
		applyTint(dst, byteFrom(tint.R), byteFrom(tint.G), byteFrom(tint.B), a)
	}
}

func (o onceDocument) RasterizeInto(dst *image.RGBA, tint qui.Color) {
	b := dst.Bounds()
	o.d.render(dst, b.Dx(), b.Dy(), image.Point{})
	if a := byteFrom(tint.A); a != 0 {
		applyTint(dst, byteFrom(tint.R), byteFrom(tint.G), byteFrom(tint.B), a)
	}
}

func byteFrom(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

// applyTint rewrites every pixel as the tint color with the pixel's
// coverage times the tint's alpha (premultiplied).
func applyTint(img *image.RGBA, r, g, b, a uint8) {
	pix := img.Pix
	tr, tg, tb, ta := uint16(r), uint16(g), uint16(b), uint16(a)
	for i := 0; i+3 < len(pix); i += 4 {
		pa := pix[i+3]
		if pa == 0 {
			pix[i], pix[i+1], pix[i+2] = 0, 0, 0
			continue
		}
		outA := uint16(pa) * ta / 255
		pix[i+3] = uint8(outA)
		pix[i] = uint8(tr * outA / 255)
		pix[i+1] = uint8(tg * outA / 255)
		pix[i+2] = uint8(tb * outA / 255)
	}
}
