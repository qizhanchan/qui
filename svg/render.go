package svg

import (
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/math/fixed"
)

// rasterizeDocument is the inner rasterization pass shared by the
// public Rasterize entry. It produces a *image.RGBA with the given
// pixel dimensions; tinting / cache lookup happen one level up.
//
// The viewBox is fitted by the root's preserveAspectRatio
// (Document.Aspect); the default is xMidYMid meet: scale = min(w/vw,
// h/vh), then center-pad.
func rasterizeDocument(d *Document, width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	rasterizeDocumentInto(d, img)
	return img
}

// scanners keeps the rasterizers of large pictures for reuse: each owns
// coverage buffers of a float and a word per pixel (8 MB for a 1300×750
// picture), which a picture drawn anew every frame (Document.Once) would
// otherwise allocate every frame. A sync.Pool does not do: it is emptied
// by the collections that very garbage sets off. The kept ones are let go
// after scannerIdle without a large picture.
var scanners struct {
	sync.Mutex
	free  []*rasterx.ScannerGV
	timer *time.Timer
}

const (
	// pooledScannerPixels is the picture size from which a scanner is
	// reused.
	pooledScannerPixels = 128 * 128
	// maxKeptScanners covers the page thread and a raster worker drawing
	// large pictures at once.
	maxKeptScanners = 2
	scannerIdle     = 3 * time.Second
)

func getScanner() *rasterx.ScannerGV {
	scanners.Lock()
	defer scanners.Unlock()
	if n := len(scanners.free); n > 0 {
		s := scanners.free[n-1]
		scanners.free[n-1] = nil
		scanners.free = scanners.free[:n-1]
		return s
	}
	return nil
}

func putScanner(s *rasterx.ScannerGV) {
	s.Dest = nil
	scanners.Lock()
	defer scanners.Unlock()
	if len(scanners.free) < maxKeptScanners {
		scanners.free = append(scanners.free, s)
	}
	if scanners.timer == nil {
		scanners.timer = time.AfterFunc(scannerIdle, func() {
			scanners.Lock()
			clear(scanners.free)
			scanners.free = scanners.free[:0]
			scanners.Unlock()
		})
	} else {
		scanners.timer.Reset(scannerIdle)
	}
}

// rasterizeDocumentInto renders d into img, which is zeroed and has its
// origin at (0,0).
func rasterizeDocumentInto(d *Document, img *image.RGBA) {
	rasterizeDocumentAt(d, img, img.Bounds().Dx(), img.Bounds().Dy(), image.Point{})
}

// rasterizeDocumentAt renders into img the part at origin of the document
// drawn at fullW×fullH.
func rasterizeDocumentAt(d *Document, img *image.RGBA, fullW, fullH int, origin image.Point) {
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	if d == nil || width <= 0 || height <= 0 || fullW <= 0 || fullH <= 0 {
		return
	}

	vb := d.effectiveViewBox()
	if vb.W <= 0 || vb.H <= 0 {
		return
	}

	// The viewBox onto the image, by the root's preserveAspectRatio.
	m := d.Aspect.viewBoxMatrix(vb, float32(fullW), float32(fullH))

	var scanner *rasterx.ScannerGV
	if width*height >= pooledScannerPixels {
		if scanner = getScanner(); scanner != nil {
			scanner.SetBounds(width, height)
			scanner.Dest, scanner.Targ, scanner.Offset = img, img.Bounds(), image.Point{}
			scanner.Clear()
		}
		defer func() { putScanner(scanner) }()
	}
	if scanner == nil {
		scanner = rasterx.NewScannerGV(width, height, img, img.Bounds())
	}
	dasher := rasterx.NewDasher(width, height, scanner)

	// Root group's own style + transform participate in the cascade
	// before walking children. <svg> is conceptually <g transform=...>.
	root := d.Root
	toImg := m.toMatrix2D()
	if origin != (image.Point{}) {
		toImg = rasterx.Matrix2D{A: 1, D: 1, E: -float64(origin.X), F: -float64(origin.Y)}.Mult(toImg)
	}
	rootMatrix := applyElementMatrix(toImg, root.Transform)
	rootStyle := resolveStyle(defaultResolvedStyle(), root.Style)
	ctx := &renderCtx{vw: vb.W, vh: vb.H}
	rootStyle.ctx = ctx
	ctx.root = rootStyle
	rootOpacity := 1.0
	if root.Style.Opacity.Set {
		rootOpacity = float64(clampUnit(root.Style.Opacity.V))
	}

	for _, child := range root.Children {
		drawElement(child, dasher, rootMatrix, rootStyle, rootOpacity)
	}

}

// effectiveViewBox returns the document's coordinate system: explicit
// viewBox when both W and H are positive; otherwise the intrinsic
// Width×Height; otherwise a sensible 1×1 fallback so we don't divide
// by zero.
func (d *Document) effectiveViewBox() ViewBox {
	if d.ViewBox.W > 0 && d.ViewBox.H > 0 {
		return d.ViewBox
	}
	if d.Width > 0 && d.Height > 0 {
		return ViewBox{X: 0, Y: 0, W: d.Width, H: d.Height}
	}
	if d.viewportW > 0 && d.viewportH > 0 {
		return ViewBox{W: d.viewportW, H: d.viewportH}
	}
	return ViewBox{X: 0, Y: 0, W: 1, H: 1}
}

// drawShape is the per-element entry point used by every leaf shape's
// draw method. It handles the fill pass and the stroke pass, threading
// the resolved style and final composite opacity through. addPath is
// the closure that issues the shape's geometry into an Adder — the
// same closure is invoked twice (once for fill, once for stroke) so
// it must not depend on outer mutable state.
func drawShape(d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64, addPath func(rasterx.Adder)) {
	if s.Fill.Kind == PaintCurrentColor {
		s.Fill = SolidPaint(s.Color)
	}
	if s.Stroke.Kind == PaintCurrentColor {
		s.Stroke = SolidPaint(s.Color)
	}
	if s.Fill.Kind == PaintGradient && s.Fill.gradient != nil && s.FillOpacity > 0 {
		if scanner, ok := d.Scanner.(*rasterx.ScannerGV); ok {
			if img, ok := scanner.Dest.(*image.RGBA); ok {
				ad := &fillPathAdder{path: qui.NewPath()}
				addPath(newMatrixAdder(ad, m))
				rule := qui.FillNonZero
				if s.FillRule == FillRuleEvenOdd {
					rule = qui.FillEvenOdd
				}
				qui.NewImageCanvas(img).DrawShape(qui.ShapePath{Path: ad.path}, qui.Paint{Shader: s.Fill.gradient.shader(s.bounds, m, s.FillOpacity*float32(opacity)), FillRule: rule, AntiAlias: true})
			}
		}
	}
	if s.Fill.Kind == PaintGradient && s.Fill.pattern != nil && s.FillOpacity > 0 {
		if scanner, ok := d.Scanner.(*rasterx.ScannerGV); ok {
			if img, ok := scanner.Dest.(*image.RGBA); ok {
				if shader := s.Fill.pattern.shader(s.bounds, m, s.FillOpacity*float32(opacity)); shader != nil {
					ad := &fillPathAdder{path: qui.NewPath()}
					addPath(newMatrixAdder(ad, m))
					rule := qui.FillNonZero
					if s.FillRule == FillRuleEvenOdd {
						rule = qui.FillEvenOdd
					}
					qui.NewImageCanvas(img).DrawShape(qui.ShapePath{Path: ad.path}, qui.Paint{Shader: shader, FillRule: rule, AntiAlias: true})
				}
			}
		}
	}
	if s.Fill.Kind == PaintSolid && s.FillOpacity > 0 && s.Fill.Color.A > 0 {
		fillPass(d, m, s, opacity, addPath)
	}
	if s.Stroke.Kind == PaintSolid && s.StrokeOpacity > 0 && s.Stroke.Color.A > 0 && s.StrokeWidth > 0 {
		strokePass(d, m, s, opacity, addPath)
	}
}

func fillPass(d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64, addPath func(rasterx.Adder)) {
	if s.FillRule == FillRuleEvenOdd {
		// ScannerGV's SetWinding is a no-op. Use qui's winding-aware path
		// rasterizer for even-odd fills, retaining rasterx for SVG strokes.
		if scanner, ok := d.Scanner.(*rasterx.ScannerGV); ok {
			if img, ok := scanner.Dest.(*image.RGBA); ok {
				ad := &fillPathAdder{path: qui.NewPath()}
				addPath(newMatrixAdder(ad, m))
				color := s.Fill.Color
				color.A *= s.FillOpacity * float32(opacity)
				qui.NewImageCanvas(img).DrawShape(qui.ShapePath{Path: ad.path}, qui.Paint{Color: color, FillRule: qui.FillEvenOdd, AntiAlias: true})
				return
			}
		}
	}

	d.Clear()
	f := &d.Filler
	f.SetWinding(s.FillRule != FillRuleEvenOdd)
	ad := newMatrixAdder(f, m)
	addPath(ad)
	f.SetColor(svgPaintColor(s.Fill.Color, float64(s.FillOpacity)*opacity))
	f.Draw()
	// rasterx leaves winding sticky on the scanner; reset to default
	// nonzero so the next fill on a different element starts clean.
	f.SetWinding(true)
}

// fillPathAdder collects transformed rasterx path commands for a fill.
type fillPathAdder struct{ path *qui.Path }

func (a *fillPathAdder) Start(p fixed.Point26_6) { a.path.MoveTo(float32(p.X)/64, float32(p.Y)/64) }
func (a *fillPathAdder) Line(p fixed.Point26_6)  { a.path.LineTo(float32(p.X)/64, float32(p.Y)/64) }
func (a *fillPathAdder) QuadBezier(p, q fixed.Point26_6) {
	a.path.QuadTo(float32(p.X)/64, float32(p.Y)/64, float32(q.X)/64, float32(q.Y)/64)
}
func (a *fillPathAdder) CubeBezier(p, q, r fixed.Point26_6) {
	a.path.CubicTo(float32(p.X)/64, float32(p.Y)/64, float32(q.X)/64, float32(q.Y)/64, float32(r.X)/64, float32(r.Y)/64)
}
func (a *fillPathAdder) Stop(bool) { a.path.Close() }

func strokePass(d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64, addPath func(rasterx.Adder)) {
	d.Clear()
	// Stroke width should scale with the user-space transform. The
	// simplest correct approximation is to multiply by the average of
	// the matrix's two scale factors (|column0| and |column1| lengths).
	// For uniform scale + rotation this is exact; for non-uniform it's
	// the same heuristic browsers fall back on for vector-effect=
	// "non-scaling-stroke" off.
	scale := matrixScale(m)
	width := fixed.Int26_6(float64(s.StrokeWidth) * scale * 64)
	if width < 1 {
		// At < 1/64 of a logical pixel rasterx silently draws nothing;
		// floor to one fixed-point unit so very thin strokes still show.
		width = 1
	}
	miter := fixed.Int26_6(s.MiterLimit * 64)
	capL := capFunc(s.LineCap)
	join := joinMode(s.LineJoin)
	var dashes []float64
	if len(s.Dash) > 0 {
		dashes = make([]float64, len(s.Dash))
		for i, v := range s.Dash {
			dashes[i] = float64(v) * scale
		}
	}
	d.SetStroke(width, miter, capL, capL, rasterx.RoundGap, join, dashes, float64(s.DashOffset)*scale)

	ad := newMatrixAdder(d, m)
	addPath(ad)
	d.SetColor(svgPaintColor(s.Stroke.Color, float64(s.StrokeOpacity)*opacity))
	d.Draw()
}

// matrixScale returns the average linear scaling implied by m.
// For uniform scale this is the scale factor; for the typical
// "translate + scale + small rotation" cases this is within a few
// percent of the right answer.
func matrixScale(m rasterx.Matrix2D) float64 {
	xLen := length2(m.A, m.B)
	yLen := length2(m.C, m.D)
	return (xLen + yLen) / 2
}

func length2(a, b float64) float64 { return math.Sqrt(a*a + b*b) }

// svgPaintColor multiplies paint alpha by element/fill/stroke opacity.
// rasterx.ApplyOpacity replaces alpha and converts through premultiplied
// RGBA, which darkens translucent colors and discards their original alpha.
func svgPaintColor(c qui.Color, opacity float64) color.NRGBA {
	c.A *= clampUnit(float32(opacity))
	return toNRGBA(c)
}

// toNRGBA converts a qui.Color (float32, premultiplied-agnostic) into
// the straight-alpha NRGBA form rasterx expects.
func toNRGBA(c qui.Color) color.NRGBA {
	return color.NRGBA{
		R: byteFrom(c.R),
		G: byteFrom(c.G),
		B: byteFrom(c.B),
		A: byteFrom(c.A),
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

func capFunc(c LineCap) rasterx.CapFunc {
	switch c {
	case LineCapRound:
		return rasterx.RoundCap
	case LineCapSquare:
		return rasterx.SquareCap
	default:
		return rasterx.ButtCap
	}
}

func joinMode(j LineJoin) rasterx.JoinMode {
	switch j {
	case LineJoinRound:
		return rasterx.Round
	case LineJoinBevel:
		return rasterx.Bevel
	default:
		return rasterx.Miter
	}
}

// --- matrix adapter Adder -----------------------------------------

// matrixAdder wraps an underlying rasterx.Adder and transforms every
// point it receives through m before forwarding. This is how we get
// per-element transforms to compose with the document-level scale:
// the path geometry stays in user coordinates and the matrix bakes
// in transforms + the viewBox→pixel mapping.
type matrixAdder struct {
	dst rasterx.Adder
	m   rasterx.Matrix2D
}

func newMatrixAdder(dst rasterx.Adder, m rasterx.Matrix2D) *matrixAdder {
	return &matrixAdder{dst: dst, m: m}
}

func (a *matrixAdder) Start(p fixed.Point26_6) { a.dst.Start(a.m.TFixed(p)) }
func (a *matrixAdder) Line(p fixed.Point26_6)  { a.dst.Line(a.m.TFixed(p)) }
func (a *matrixAdder) QuadBezier(b, c fixed.Point26_6) {
	a.dst.QuadBezier(a.m.TFixed(b), a.m.TFixed(c))
}
func (a *matrixAdder) CubeBezier(b, c, d fixed.Point26_6) {
	a.dst.CubeBezier(a.m.TFixed(b), a.m.TFixed(c), a.m.TFixed(d))
}
func (a *matrixAdder) Stop(closeLoop bool) { a.dst.Stop(closeLoop) }

// --- tint ---

// applyTint rewrites every output pixel as (tint.RGB, tint.A * coverage)
// in premultiplied form. The input is the rasterizer's premultiplied
// output; we collapse RGB to "covered or not" via the alpha
// channel since the SVG is single-color. This is the same routine the
// old svg.go shipped with — kept identical so existing icon palettes
// produce byte-identical bitmaps.
func applyTint(img *image.RGBA, tint color.RGBA) {
	pix := img.Pix
	tr16 := uint16(tint.R)
	tg16 := uint16(tint.G)
	tb16 := uint16(tint.B)
	ta16 := uint16(tint.A)
	for i := 0; i+3 < len(pix); i += 4 {
		a := pix[i+3]
		if a == 0 {
			pix[i+0] = 0
			pix[i+1] = 0
			pix[i+2] = 0
			continue
		}
		outA := (uint16(a) * ta16) / 255
		pix[i+3] = uint8(outA)
		pix[i+0] = uint8((tr16 * outA) / 255)
		pix[i+1] = uint8((tg16 * outA) / 255)
		pix[i+2] = uint8((tb16 * outA) / 255)
	}
}

func tintToColor(t qui.Color) color.RGBA {
	return color.RGBA{
		R: byteFrom(t.R),
		G: byteFrom(t.G),
		B: byteFrom(t.B),
		A: byteFrom(t.A),
	}
}
