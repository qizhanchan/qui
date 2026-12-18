package render

import (
	"image"
	"image/color"
	stddraw "image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/f64"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/typeset"
)

// cpuBackend is the reference RasterBackend implementation. It writes
// straight into an *image.RGBA framebuffer and reuses the top-level
// rasterizer primitives (fillRectBlend, drawCornerAA, DrawLineInto,
// fillPolygonAA, ...) that were the workhorses of the pre-refactor
// ImageCanvas.
//
// State:
//   - base:   the framebuffer target owned by GLRenderer. Resized in
//     Begin() when the window physical size changes.
//   - layers: CPU-side layer stack — each frame stores its offscreen
//     RGBA plus the paint to composite it back with. Owned here (not
//     on the frontend canvas) because layer buffers are backend-
//     specific: a future gpuBackend uses FBO IDs instead.
type CPUBackend struct {
	base   *image.RGBA
	layers *layerStack

	// aa is the antialiased clip every draw goes through (clip_rrect.go),
	// set by the canvas frontend from its current state frame; inAA marks
	// a draw already under it.
	aa   *gfx.AAClip
	inAA bool

	// Deferred opaque fills (backend_cpu_defer.go).
	deferFills bool
	pending    []pendingFill
	scratch    []pendingFill
}

// newCPUBackend constructs a fresh backend. The caller supplies the
// initial framebuffer (usually GLRenderer's *image.RGBA); Begin() will
// resize / reallocate as the physical framebuffer size changes.
func newCPUBackend(base *image.RGBA) *CPUBackend {
	return &CPUBackend{base: base, layers: newLayerStack()}
}

// SetBase swaps the framebuffer target. GLRenderer.Begin calls this
// on resize.
func (b *CPUBackend) SetBase(img *image.RGBA) {
	if img != b.base {
		b.flushAll()
	}
	b.base = img
}

func (b *CPUBackend) flushAll() {
	if b.base != nil {
		b.flushPending(b.base.Bounds())
	}
	b.pending = b.pending[:0]
}

// Begin resets the layer stack for a new frame. The framebuffer image
// itself is managed by GLRenderer (which owns the RGBA lifecycle and
// hands us a fresh pointer via SetBase on resize).
func (b *CPUBackend) Begin(_ gfx.Size) {
	b.flushAll()
	b.aa, b.inAA = nil, false
	if b.layers == nil {
		b.layers = newLayerStack()
		return
	}
	b.layers.frames = b.layers.frames[:0]
}

// End draws the fills still deferred; the framebuffer image then holds
// the final pixels.
func (b *CPUBackend) End() { b.flushAll() }

// CPUImage returns the framebuffer for GLRenderer's blit step.
func (b *CPUBackend) CPUImage() *image.RGBA {
	b.flushAll()
	return b.base
}

// activeImg returns the innermost layer's buffer, or the base
// framebuffer if no layer is active. Every rasterization method
// resolves the target through this helper — pushing a layer inside a
// widget's Draw() transparently redirects subsequent writes.
func (b *CPUBackend) activeImg() *image.RGBA {
	if b.layers == nil {
		return b.base
	}
	return b.layers.activeImg(b.base)
}

// PushLayer allocates an offscreen RGBA aligned with the current active
// target's device space. `physBounds` is expected to already be
// intersected with the outer clip (frontend does this).
func (b *CPUBackend) PushLayer(physBounds, clip image.Rectangle, paint gfx.Paint) {
	outer := b.activeImg()
	// Clamp allocation to the outer target's bounds so we never
	// allocate outside the parent — critical for nested SaveLayer chains.
	// Inside a degenerate (fully clipped) layer there is no target at all:
	// nothing nested can show, so nest another no-op frame. Without this a
	// clipped thumbnail (ClipPath layer) holding a translucent picture
	// (SaveLayer) panicked on the nil target while the filmstrip scrolled.
	if outer == nil {
		b.layers.push(layerFrame{paint: paint})
		return
	}
	physBounds = physBounds.Intersect(outer.Bounds())
	if physBounds.Empty() {
		// Degenerate — push a no-op frame so PopLayer still balances.
		b.layers.push(layerFrame{paint: paint})
		return
	}
	off := gfx.GetRGBA(physBounds, true)
	b.layers.push(layerFrame{outer: outer, img: off, paint: paint,
		clip: clip.Intersect(outer.Bounds())})
}

// PopLayer composites the innermost layer back onto its parent through
// the paint stored at PushLayer time. Applies ColorFilter first (per
// pixel), then ImageFilter (whole-image), then Porter-Duff blend with
// optional `mask` for ClipPath's DstIn semantics.
func (b *CPUBackend) PopLayer(mask *image.Alpha) {
	f, ok := b.layers.pop()
	if !ok {
		return
	}
	if f.outer == nil || f.img == nil {
		return
	}
	// The composite is a draw onto the parent, under the AA clip in force
	// where the layer was saved (the frontend set b.aa to it).
	if g := b.aaBeginOn(f.outer, f.clip); g != nil {
		defer b.aaEnd(g)
	}
	src := f.img
	// The layer image (and a filter's output) is per-frame scratch: back
	// to the pool once composited.
	defer gfx.PutRGBA(f.img)
	if f.paint.ColorFilter != nil {
		gfx.ApplyColorFilterInPlace(src, f.paint.ColorFilter)
	}
	if f.paint.ImageFilter != nil {
		src = f.paint.ImageFilter.ApplyImage(src)
		if src == nil {
			return
		}
		if src != f.img {
			defer gfx.PutRGBA(src)
		}
	}
	// Confine the composite to the clip the layer was pushed under. A
	// blur / drop-shadow ImageFilter returns an image GROWN past the
	// layer it was handed — legitimate (that halo is the effect), but
	// only inside the clip. Without this a partial repaint smears the
	// halo across the dirty region's border onto pixels the frame never
	// invalidated, so nothing repaints them: a menu hover left a blurred
	// rim around the row that survived until the next full repaint, and
	// darkened again on every hover.
	if f.outer == b.base {
		b.flushPending(f.clip)
	}
	if len(f.holes) > 0 {
		b.punchHoles(f, mask)
	}
	compositeLayerClipped(f.outer, src, mask, f.paint, f.clip)
}

// Clear sets the entire active target to `color`. Ignores clip —
// matches the old Canvas.Clear semantics (the ENTIRE current target).
func (b *CPUBackend) Clear(color gfx.Color) {
	if g := b.aaBegin(b.activeBounds()); g != nil {
		defer b.aaEnd(g)
	}
	if b.replaceTarget() {
		if c, ok := opaqueRGBA(color); ok {
			b.deferReplace(b.base.Bounds(), c)
			return
		} else if color.A <= 0 {
			b.deferReplace(b.base.Bounds(), colorTransparent)
			return
		}
	}
	img := b.activeImg()
	if img == nil {
		return
	}
	b.flushAll()
	replaceRect(img, img.Bounds(), color)
}

// ClearRect makes dst transparent.
func (b *CPUBackend) ClearRect(dst image.Rectangle) {
	if g := b.aaBegin(dst); g != nil {
		defer b.aaEnd(g)
	}
	if b.replaceTarget() {
		b.deferReplace(dst, colorTransparent)
		return
	}
	img := b.target(dst)
	if img == nil {
		return
	}
	if dst = dst.Intersect(img.Bounds()); !dst.Empty() {
		clearPixels(img, dst)
		if b.layers != nil {
			if f := b.layers.peek(); f != nil && f.img == img {
				f.holes = append(f.holes, dst)
			}
		}
	}
}

// punchHoles carries a popped layer's ClearRect holes into its parent:
// cleared where the layer's clip (and mask) let the layer show, and
// recorded on the parent layer so they reach the base.
func (b *CPUBackend) punchHoles(f layerFrame, mask *image.Alpha) {
	for _, h := range f.holes {
		h = h.Intersect(f.clip).Intersect(f.outer.Bounds())
		if h.Empty() {
			continue
		}
		if f.outer == b.base {
			b.flushPending(h)
		}
		if mask == nil {
			clearPixels(f.outer, h)
		} else {
			eraseUnderMask(f.outer, h, mask)
		}
		if b.layers != nil {
			if p := b.layers.peek(); p != nil && p.img == f.outer {
				p.holes = append(p.holes, h)
			}
		}
	}
}

// eraseUnderMask scales dst's premultiplied pixels in r by 1 - coverage:
// gone where the mask covers fully, kept outside it, faded on its edge.
func eraseUnderMask(dst *image.RGBA, r image.Rectangle, mask *image.Alpha) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if !(image.Point{X: x, Y: y}.In(mask.Rect)) {
				continue
			}
			m := uint32(mask.Pix[mask.PixOffset(x, y)])
			if m == 0 {
				continue
			}
			i := dst.PixOffset(x, y)
			keep := 255 - m
			for k := 0; k < 4; k++ {
				dst.Pix[i+k] = uint8(uint32(dst.Pix[i+k]) * keep / 255)
			}
		}
	}
}

// FillRect writes color into dst (already clipped by the frontend to
// the intersection of physical rect, physical clip, and target bounds).
func (b *CPUBackend) FillRect(dst image.Rectangle, color gfx.Color) {
	if g := b.aaBegin(dst); g != nil {
		defer b.aaEnd(g)
	}
	if dst.Empty() {
		return
	}
	if b.replaceTarget() {
		if c, ok := opaqueRGBA(color); ok {
			b.deferReplace(dst, c)
			return
		}
	}
	img := b.target(dst)
	if img == nil {
		return
	}
	dst = dst.Intersect(img.Bounds())
	if dst.Empty() {
		return
	}
	fillRectBlend(img, dst, color)
}

// FillRoundedRect emits an AA rounded fill. Physical coordinates.
func (b *CPUBackend) FillRoundedRect(rect gfx.Rect, radius float32, clip gfx.Rect, color gfx.Color) {
	if g := b.aaBegin(outPix(rect).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(outPix(rect).Intersect(outPix(clip)))
	if img == nil {
		return
	}
	imgBounds := img.Bounds()
	clipPix := rectToPixelRect(clip).Intersect(imgBounds)
	if clipPix.Empty() {
		return
	}
	if radius <= 0 {
		dst := rectToPixelRect(rect).Intersect(imgBounds).Intersect(clipPix)
		if !dst.Empty() {
			b.fillRectOn(img, dst, color)
		}
		return
	}
	maxR := rect.W / 2
	if rect.H/2 < maxR {
		maxR = rect.H / 2
	}
	if radius > maxR {
		radius = maxR
	}
	if radius <= 0.5 {
		dst := rectToPixelRect(rect).Intersect(imgBounds).Intersect(clipPix)
		if !dst.Empty() {
			b.fillRectOn(img, dst, color)
		}
		return
	}

	rgba := toRGBA(color)
	rInt := int(radius + 0.5)
	left := int(rect.X)
	top := int(rect.Y)
	right := int(rect.X + rect.W)
	bottom := int(rect.Y + rect.H)

	center := image.Rect(left, top+rInt, right, bottom-rInt).Intersect(clipPix)
	if !center.Empty() {
		b.fillRectOn(img, center, color)
	}
	topStrip := image.Rect(left+rInt, top, right-rInt, top+rInt).Intersect(clipPix)
	if !topStrip.Empty() {
		b.fillRectOn(img, topStrip, color)
	}
	botStrip := image.Rect(left+rInt, bottom-rInt, right-rInt, bottom).Intersect(clipPix)
	if !botStrip.Empty() {
		b.fillRectOn(img, botStrip, color)
	}

	tl := image.Rect(left, top, left+rInt, top+rInt).Intersect(clipPix)
	tr := image.Rect(right-rInt, top, right, top+rInt).Intersect(clipPix)
	bl := image.Rect(left, bottom-rInt, left+rInt, bottom).Intersect(clipPix)
	br := image.Rect(right-rInt, bottom-rInt, right, bottom).Intersect(clipPix)
	if !tl.Empty() {
		b.target(tl)
		drawCornerAA(img, float32(left)+radius, float32(top)+radius, radius, tl.Min.X, tl.Min.Y, tl.Max.X, tl.Max.Y, rgba)
	}
	if !tr.Empty() {
		b.target(tr)
		drawCornerAA(img, float32(right)-radius, float32(top)+radius, radius, tr.Min.X, tr.Min.Y, tr.Max.X, tr.Max.Y, rgba)
	}
	if !bl.Empty() {
		b.target(bl)
		drawCornerAA(img, float32(left)+radius, float32(bottom)-radius, radius, bl.Min.X, bl.Min.Y, bl.Max.X, bl.Max.Y, rgba)
	}
	if !br.Empty() {
		b.target(br)
		drawCornerAA(img, float32(right)-radius, float32(bottom)-radius, radius, br.Min.X, br.Min.Y, br.Max.X, br.Max.Y, rgba)
	}
}

// StrokeRect paints a hollow rectangle outline.
func (b *CPUBackend) StrokeRect(rect gfx.Rect, clip gfx.Rect, color gfx.Color, width float32) {
	if g := b.aaBegin(outPix(gfx.Rect{X: rect.X - width, Y: rect.Y - width, W: rect.W + 2*width, H: rect.H + 2*width}).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(outPix(gfx.Rect{X: rect.X - width, Y: rect.Y - width, W: rect.W + 2*width, H: rect.H + 2*width}).Intersect(outPix(clip)))
	if img == nil || width <= 0 {
		return
	}
	w := float32(int(width))
	clipInt := rectToPixelRect(clip)
	imgBounds := img.Bounds()
	paintEdge := func(r gfx.Rect) {
		dst := rectToPixelRect(r).Intersect(clipInt).Intersect(imgBounds)
		if !dst.Empty() {
			b.fillRectOn(img, dst, color)
		}
	}
	paintEdge(gfx.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: w})
	paintEdge(gfx.Rect{X: rect.X, Y: rect.Y + rect.H - w, W: rect.W, H: w})
	paintEdge(gfx.Rect{X: rect.X, Y: rect.Y, W: w, H: rect.H})
	paintEdge(gfx.Rect{X: rect.X + rect.W - w, Y: rect.Y, W: w, H: rect.H})
}

// StrokeRoundedRect paints an outlined rounded rectangle.
func (b *CPUBackend) StrokeRoundedRect(rect gfx.Rect, radius float32, clip gfx.Rect, color gfx.Color, width float32) {
	if g := b.aaBegin(outPix(gfx.Rect{X: rect.X - width, Y: rect.Y - width, W: rect.W + 2*width, H: rect.H + 2*width}).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(outPix(gfx.Rect{X: rect.X - width, Y: rect.Y - width, W: rect.W + 2*width, H: rect.H + 2*width}).Intersect(outPix(clip)))
	if img == nil || width <= 0 {
		return
	}
	imgBounds := img.Bounds()
	clipPix := rectToPixelRect(clip).Intersect(imgBounds)
	if clipPix.Empty() {
		return
	}
	if radius <= 0 {
		b.StrokeRect(rect, clip, color, width)
		return
	}
	maxR := rect.W / 2
	if rect.H/2 < maxR {
		maxR = rect.H / 2
	}
	if radius > maxR {
		radius = maxR
	}
	if width > radius {
		// The inner contour has max(0, radius-width) = 0 corners: a square
		// hole inset by width. Painted as four non-overlapping bands of the
		// outer rounded fill (the corner ring formula below needs an inner
		// arc).
		b.strokeThickRoundedRect(rect, radius, clipPix, color, width)
		return
	}

	rOuter := radius
	rInner := radius - width
	rInt := int(rOuter + 0.5)
	left := int(rect.X)
	top := int(rect.Y)
	right := int(rect.X + rect.W)
	bottom := int(rect.Y + rect.H)
	w := width
	rgba := toRGBA(color)

	clipEdge := func(r gfx.Rect) {
		dst := rectToPixelRect(r).Intersect(clipPix)
		if !dst.Empty() {
			fillRectBlend(img, dst, color)
		}
	}
	clipEdge(gfx.Rect{X: rect.X + radius, Y: rect.Y, W: rect.W - 2*radius, H: w})
	clipEdge(gfx.Rect{X: rect.X + radius, Y: rect.Y + rect.H - w, W: rect.W - 2*radius, H: w})
	clipEdge(gfx.Rect{X: rect.X, Y: rect.Y + radius, W: w, H: rect.H - 2*radius})
	clipEdge(gfx.Rect{X: rect.X + rect.W - w, Y: rect.Y + radius, W: w, H: rect.H - 2*radius})

	tl := image.Rect(left, top, left+rInt, top+rInt).Intersect(clipPix)
	tr := image.Rect(right-rInt, top, right, top+rInt).Intersect(clipPix)
	bl := image.Rect(left, bottom-rInt, left+rInt, bottom).Intersect(clipPix)
	br := image.Rect(right-rInt, bottom-rInt, right, bottom).Intersect(clipPix)
	if !tl.Empty() {
		drawCornerRingAA(img, float32(left)+radius, float32(top)+radius, rOuter, rInner, tl.Min.X, tl.Min.Y, tl.Max.X, tl.Max.Y, rgba)
	}
	if !tr.Empty() {
		drawCornerRingAA(img, float32(right)-radius, float32(top)+radius, rOuter, rInner, tr.Min.X, tr.Min.Y, tr.Max.X, tr.Max.Y, rgba)
	}
	if !bl.Empty() {
		drawCornerRingAA(img, float32(left)+radius, float32(bottom)-radius, rOuter, rInner, bl.Min.X, bl.Min.Y, bl.Max.X, bl.Max.Y, rgba)
	}
	if !br.Empty() {
		drawCornerRingAA(img, float32(right)-radius, float32(bottom)-radius, rOuter, rInner, br.Min.X, br.Min.Y, br.Max.X, br.Max.Y, rgba)
	}
}

// strokeThickRoundedRect paints a rounded-rect outline whose width exceeds
// its corner radius: the outer rounded rect minus the rect inset by width
// (square inner corners). It is the top, bottom, left and right bands of
// the outer rounded fill, cut on whole pixels so they never overlap — a
// translucent stroke would otherwise double up where they meet. A box too
// small to have a hole is just filled.
func (b *CPUBackend) strokeThickRoundedRect(rect gfx.Rect, radius float32, clipPix image.Rectangle, color gfx.Color, width float32) {
	left, top := int(rect.X), int(rect.Y)
	right, bottom := int(rect.X+rect.W), int(rect.Y+rect.H)
	w := max(int(width+0.5), 1)
	if 2*w >= right-left || 2*w >= bottom-top {
		b.FillRoundedRect(rect, radius, pixelRectToRect(clipPix), color)
		return
	}
	for _, band := range []image.Rectangle{
		image.Rect(left, top, right, top+w),
		image.Rect(left, bottom-w, right, bottom),
		image.Rect(left, top+w, left+w, bottom-w),
		image.Rect(right-w, top+w, right, bottom-w),
	} {
		if band = band.Intersect(clipPix); !band.Empty() {
			b.FillRoundedRect(rect, radius, pixelRectToRect(band), color)
		}
	}
}

// FillPath fills the interior of the flattened subpaths through
// fillPolygonAA (solid color or per-pixel shader). `invMatrix` maps
// physical → logical so shader sampling stays in the original coord
// space; consumed only when paint.Shader != nil.
func (b *CPUBackend) FillPath(subs [][]gfx.Point, clip image.Rectangle, paint gfx.Paint, invMatrix gfx.Matrix) {
	if g := b.aaBegin(pointsBounds(subs, 1).Intersect(clip)); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(pointsBounds(subs, 0).Intersect(clip))
	if img == nil {
		return
	}
	pxClip := clip.Intersect(img.Bounds())
	if pxClip.Empty() {
		return
	}
	fillPolygon(img, pxClip, subs, paint.Color, paint.Shader, invMatrix, paint.FillRule, paint.AntiAlias)
}

// StrokePath rasterizes each subpath as a stroked polyline. Points are
// already in physical coords, so the transform passed to StrokePolyline
// is identity.
func (b *CPUBackend) StrokePath(subs [][]gfx.Point, closedFlags []bool, clip image.Rectangle, width float32, paint gfx.Paint) {
	if g := b.aaBegin(pointsBounds(subs, width*2+paint.MiterLimit*width).Intersect(clip)); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(pointsBounds(subs, width*2+paint.MiterLimit*width).Intersect(clip))
	if img == nil {
		return
	}
	pxClip := clip.Intersect(img.Bounds())
	if pxClip.Empty() {
		return
	}
	rgba := toRGBA(paint.Color)
	for i, sub := range subs {
		if len(sub) < 2 {
			continue
		}
		closed := false
		if i < len(closedFlags) {
			closed = closedFlags[i]
		}
		strokePolyline(img, pxClip, sub, gfx.IdentityMatrix(), width, rgba,
			paint.Cap, paint.Join, paint.MiterLimit, closed)
	}
}

// DrawLine paints a single straight-line segment.
func (b *CPUBackend) DrawLine(p1, p2 gfx.Point, clip gfx.Rect, color gfx.Color, width float32, cap gfx.StrokeCap) {
	if g := b.aaBegin(pointsBounds([][]gfx.Point{{p1, p2}}, width*2).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(pointsBounds([][]gfx.Point{{p1, p2}}, width*2).Intersect(outPix(clip)))
	if img == nil {
		return
	}
	drawLineInto(img, rectToPixelRect(clip).Intersect(img.Bounds()), p1, p2, width, toRGBA(color), cap)
}

// DrawPolyline paints an open polyline using round caps by default.
func (b *CPUBackend) DrawPolyline(pts []gfx.Point, clip gfx.Rect, color gfx.Color, width float32) {
	if g := b.aaBegin(pointsBounds([][]gfx.Point{pts}, width*2).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(pointsBounds([][]gfx.Point{pts}, width*2).Intersect(outPix(clip)))
	if img == nil || len(pts) < 2 {
		return
	}
	pxClip := rectToPixelRect(clip).Intersect(img.Bounds())
	if pxClip.Empty() {
		return
	}
	rgba := toRGBA(color)
	for i := 1; i < len(pts); i++ {
		drawLineInto(img, pxClip, pts[i-1], pts[i], width, rgba, gfx.CapRound)
	}
}

// DrawShadow projects elevation drop shadows via
// separable box blur on an alpha buffer, then composites tinted.
func (b *CPUBackend) DrawShadow(rect gfx.Rect, radius float32, spec gfx.ElevationSpec, shadowColor gfx.Color, clip gfx.Rect) {
	if g := b.aaBegin(outPix(clip)); g != nil {
		defer b.aaEnd(g)
	}
	// Reuse the existing implementation attached to ImageCanvas. The
	// image target argument is our active buffer.
	img := b.target(outPix(clip))
	if img == nil {
		return
	}
	drawShadowImplRaw(img, rect, radius, spec, shadowColor, rectToPixelRectOut(clip))
}

// DrawText renders `text` inside `rect`, clipped to `clip`. Uses the
// same clip-then-SubImage trick the pre-refactor drawTextClipped did.
func (b *CPUBackend) DrawText(text string, rect gfx.Rect, clip gfx.Rect, color gfx.Color, fontSpec gfx.Font) {
	if g := b.aaBegin(outPix(gfx.Rect{X: rect.X - rect.H, Y: rect.Y - rect.H, W: rect.W + 2*rect.H, H: 3 * rect.H}).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	img := b.target(outPix(clip))
	if img == nil || text == "" {
		return
	}
	imgRect := img.Bounds()
	clipInt := image.Rect(int(clip.X), int(clip.Y),
		int(clip.X+clip.W+0.999), int(clip.Y+clip.H+0.999)).Intersect(imgRect)
	if clipInt.Empty() {
		return
	}
	sub, ok := img.SubImage(clipInt).(*image.RGBA)
	if !ok {
		drawTextIntoRaw(img, text, rect, color, fontSpec)
		return
	}
	drawTextIntoRaw(sub, text, rect, color, fontSpec)
}

// DrawImage blits `img` into `dst` with bilinear resample.
func (b *CPUBackend) DrawImage(img image.Image, dst gfx.Rect, clip gfx.Rect) {
	if g := b.aaBegin(outPix(dst).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	target := b.target(outPix(dst).Intersect(outPix(clip)))
	if target == nil || img == nil || dst.W <= 0 || dst.H <= 0 {
		return
	}
	// Clip to the target and the clip rect, but scale by the FULL dst: a
	// picture that runs off the canvas (zoomed in, scrolled) is cropped,
	// not squeezed into its visible part.
	clipped := rectToPixelRect(dst).Intersect(rectToPixelRect(clip)).Intersect(target.Bounds())
	if clipped.Empty() {
		return
	}
	src := img.Bounds()
	if src.Empty() {
		return
	}
	// Decoded on demand: sample the decode cache's copy near the drawing
	// scale, never the original (image_scale_cache.go).
	if _, deferred := img.(gfx.DeferredImage); deferred {
		if scaled, _ := scaledForDraw(img, gfx.ScaleMatrix(dst.W/float32(src.Dx()), dst.H/float32(src.Dy()))); scaled != nil {
			img = scaled
			src = img.Bounds()
		}
	}
	// An image that lands pixel for pixel (a retained layer composited at
	// device scale) is a plain source-over copy, not a resample.
	if ix, iy, ok := wholePixelOrigin(dst); ok && src.Dx() == int(math.Round(float64(dst.W))) &&
		src.Dy() == int(math.Round(float64(dst.H))) && near1(float64(dst.W), float64(src.Dx())) && near1(float64(dst.H), float64(src.Dy())) {
		sp := image.Point{X: src.Min.X + clipped.Min.X - ix, Y: src.Min.Y + clipped.Min.Y - iy}
		if rgba, ok := img.(*image.RGBA); ok {
			drawOverRGBA(target, clipped, rgba, sp) // blit_over.go
			return
		}
		stddraw.Draw(target, clipped, img, sp, stddraw.Over)
		return
	}
	sx := float64(dst.W) / float64(src.Dx())
	sy := float64(dst.H) / float64(src.Dy())
	s2d := f64.Aff3{
		sx, 0, float64(dst.X) - float64(src.Min.X)*sx,
		0, sy, float64(dst.Y) - float64(src.Min.Y)*sy,
	}
	xdraw.ApproxBiLinear.Transform(target.SubImage(clipped).(*image.RGBA), s2d, img, src, xdraw.Over, nil)
}

// DrawImageTransformed draws `img` through the affine `m` (image pixel
// space → physical device space), clipped to `clip`.
//
// Destination-driven inverse map: walk the device-space AABB of the
// transformed source rect, push each pixel center back through m⁻¹ and
// bilinearly sample. Two coverage classes keep quality and cost sane:
//
//   - interior pixels (the whole pixel footprint lands inside the source)
//     take ONE bilinear sample, so a 0°/90° blit stays as sharp as the
//     axis-aligned DrawImage path;
//   - pixels straddling the source edge take a subsampled coverage mask,
//     which is what antialiases the diagonal silhouette of rotated
//     content. Those are O(perimeter), not O(area).
//
// The classification is exact and costs nothing per pixel: because the
// inverse is affine, one destination pixel always maps to the same
// parallelogram in source space, so its half-extent is a constant.
func (b *CPUBackend) DrawImageTransformed(img image.Image, m gfx.Matrix, clip gfx.Rect) {
	if g := b.aaBegin(transformedImageBounds(img, m).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	target := b.target(outPix(clip))
	if target == nil || img == nil {
		return
	}
	img, m = scaledForDraw(img, m) // image_scale_cache.go
	src := img.Bounds()
	sw, sh := float32(src.Dx()), float32(src.Dy())
	if sw <= 0 || sh <= 0 {
		return
	}
	inv, ok := m.Invert()
	if !ok {
		// Degenerate transform (zero scale / collapsed axis) — nothing
		// with area to draw.
		return
	}
	area := rectToPixelRectOut(m.TransformRect(gfx.Rect{W: sw, H: sh})).
		Intersect(rectToPixelRectOut(clip)).
		Intersect(target.Bounds())
	if area.Empty() {
		return
	}
	// Half-extent, in source space, of one destination pixel: the inverse
	// maps the pixel's ±0.5 square to a parallelogram spanned by the
	// matrix columns.
	rx := 0.5 * (absf(inv.A) + absf(inv.B))
	ry := 0.5 * (absf(inv.C) + absf(inv.D))

	smp := newPremulSampler(img)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			p := inv.TransformPoint(gfx.Point{X: float32(x) + 0.5, Y: float32(y) + 0.5})
			// Trivially outside — the pixel's whole footprint misses the source.
			if p.X+rx <= 0 || p.Y+ry <= 0 || p.X-rx >= sw || p.Y-ry >= sh {
				continue
			}
			cov := float32(1)
			if p.X-rx < 0 || p.Y-ry < 0 || p.X+rx > sw || p.Y+ry > sh {
				cov = transformedEdgeCoverage(inv, x, y, sw, sh)
				if cov <= 0 {
					continue
				}
			}
			cr, cg, cb, ca := smp.bilinear(p.X, p.Y)
			if ca == 0 {
				continue
			}
			if cov < 1 {
				cr, cg, cb, ca = cr*cov, cg*cov, cb*cov, ca*cov
			}
			blendPremulOver(target, x, y, cr, cg, cb, ca)
		}
	}
}

// transformedEdgeCoverage estimates what fraction of destination pixel
// (x, y) lands inside the source rect, by subsampling the pixel on an
// N×N grid. Only called for boundary pixels.
func transformedEdgeCoverage(inv gfx.Matrix, x, y int, sw, sh float32) float32 {
	const n = 4
	inside := 0
	for sy := 0; sy < n; sy++ {
		for sx := 0; sx < n; sx++ {
			p := inv.TransformPoint(gfx.Point{
				X: float32(x) + (float32(sx)+0.5)/n,
				Y: float32(y) + (float32(sy)+0.5)/n,
			})
			if p.X >= 0 && p.Y >= 0 && p.X < sw && p.Y < sh {
				inside++
			}
		}
	}
	return float32(inside) / (n * n)
}

// premulSampler reads an image as premultiplied 0–255 float channels.
// *image.RGBA (what every qui offscreen buffer is) takes a direct
// stride-indexed fast path; anything else falls back to the At/RGBA
// interface. Sampling coordinates are clamped to the edge, so bilinear
// taps near the silhouette never blend in transparent out-of-range
// texels — the silhouette itself comes from the coverage mask instead.
type premulSampler struct {
	rgba    *image.RGBA
	ycc     *image.YCbCr // decoded JPEGs: opaque, read without boxing a color per texel
	generic image.Image
	b       image.Rectangle
}

func newPremulSampler(img image.Image) premulSampler {
	s := premulSampler{generic: img, b: img.Bounds()}
	switch t := img.(type) {
	case *image.RGBA:
		s.rgba = t
	case *image.YCbCr:
		s.ycc = t
	}
	return s
}

// texel returns the premultiplied RGBA at integer source coordinates
// (relative to the image's Min), clamped to bounds.
func (s premulSampler) texel(ix, iy int) (r, g, b, a float32) {
	if ix < 0 {
		ix = 0
	}
	if iy < 0 {
		iy = 0
	}
	if w := s.b.Dx(); ix >= w {
		ix = w - 1
	}
	if h := s.b.Dy(); iy >= h {
		iy = h - 1
	}
	if s.rgba != nil {
		o := s.rgba.PixOffset(s.b.Min.X+ix, s.b.Min.Y+iy)
		p := s.rgba.Pix[o : o+4 : o+4]
		return float32(p[0]), float32(p[1]), float32(p[2]), float32(p[3])
	}
	if s.ycc != nil {
		x, y := s.b.Min.X+ix, s.b.Min.Y+iy
		yy := s.ycc.Y[s.ycc.YOffset(x, y)]
		co := s.ycc.COffset(x, y)
		r, g, b := color.YCbCrToRGB(yy, s.ycc.Cb[co], s.ycc.Cr[co])
		return float32(r), float32(g), float32(b), 255
	}
	cr, cg, cb, ca := s.generic.At(s.b.Min.X+ix, s.b.Min.Y+iy).RGBA()
	// RGBA() yields premultiplied 16-bit; scale to 0–255.
	return float32(cr) / 257, float32(cg) / 257, float32(cb) / 257, float32(ca) / 257
}

// bilinear samples at continuous source coordinates (u, v) measured in
// texels from the image's top-left, with texel centers at +0.5.
func (s premulSampler) bilinear(u, v float32) (r, g, b, a float32) {
	fu, fv := u-0.5, v-0.5
	x0 := int(mathFloor(fu))
	y0 := int(mathFloor(fv))
	tx := fu - float32(x0)
	ty := fv - float32(y0)

	r00, g00, b00, a00 := s.texel(x0, y0)
	r10, g10, b10, a10 := s.texel(x0+1, y0)
	r01, g01, b01, a01 := s.texel(x0, y0+1)
	r11, g11, b11, a11 := s.texel(x0+1, y0+1)

	lerp := func(p, q, t float32) float32 { return p + (q-p)*t }
	top := func(p, q float32) float32 { return lerp(p, q, tx) }
	return lerp(top(r00, r10), top(r01, r11), ty),
		lerp(top(g00, g10), top(g01, g11), ty),
		lerp(top(b00, b10), top(b01, b11), ty),
		lerp(top(a00, a10), top(a01, a11), ty)
}

// blendPremulOver composites a premultiplied source sample onto an
// *image.RGBA (also premultiplied) with the Porter-Duff Over operator.
func blendPremulOver(dst *image.RGBA, x, y int, sr, sg, sb, sa float32) {
	o := dst.PixOffset(x, y)
	p := dst.Pix[o : o+4 : o+4]
	ia := 1 - sa/255
	p[0] = clampChannel(sr + float32(p[0])*ia)
	p[1] = clampChannel(sg + float32(p[1])*ia)
	p[2] = clampChannel(sb + float32(p[2])*ia)
	p[3] = clampChannel(sa + float32(p[3])*ia)
}

func clampChannel(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func mathFloor(v float32) float32 { return float32(math.Floor(float64(v))) }

// rectToPixelRectOut is rectToPixelRect's outward-snapping sibling. A
// rotated footprint rarely lands on pixel boundaries, and truncating the
// max edge would shave the last row/column of a rotated blit.
func rectToPixelRectOut(r gfx.Rect) image.Rectangle {
	return image.Rect(
		int(math.Floor(float64(r.X))),
		int(math.Floor(float64(r.Y))),
		int(math.Ceil(float64(r.X+r.W))),
		int(math.Ceil(float64(r.Y+r.H))),
	)
}

// DrawVector rasterizes `src` at `dst`'s physical size then blits.
func (b *CPUBackend) DrawVector(src gfx.VectorSource, dst gfx.Rect, clip gfx.Rect, tint gfx.Color) {
	if g := b.aaBegin(outPix(dst).Intersect(outPix(clip))); g != nil {
		defer b.aaEnd(g)
	}
	target := b.target(outPix(dst).Intersect(outPix(clip)))
	if target == nil || src == nil {
		return
	}
	// Rasterize at the whole destination size and copy the visible part: a
	// vector partly off the target (scrolled half into view, or painted
	// into a strip of a cache) must not be squeezed into what shows.
	dstPix := rectToPixelRect(dst)
	if dstPix.Empty() {
		return
	}
	pxClip := rectToPixelRect(clip).Intersect(target.Bounds())
	clipped := dstPix.Intersect(pxClip)
	if clipped.Empty() {
		return
	}
	if rs, ok := src.(gfx.RegionVectorSource); ok && clipped != dstPix {
		// Drawn once, and only partly shown: just that part.
		img := gfx.GetRGBA(image.Rect(0, 0, clipped.Dx(), clipped.Dy()), true)
		rs.RasterizeRegion(img, dstPix.Dx(), dstPix.Dy(), clipped.Min.Sub(dstPix.Min), tint)
		xdraw.Draw(target, clipped, img, image.Point{}, xdraw.Over)
		gfx.PutRGBA(img)
		return
	}
	if once, ok := src.(gfx.OnceVectorSource); ok {
		// Drawn once: through a pooled bitmap, nothing kept.
		img := gfx.GetRGBA(image.Rect(0, 0, dstPix.Dx(), dstPix.Dy()), true)
		once.RasterizeInto(img, tint)
		xdraw.Draw(target, clipped, img, clipped.Min.Sub(dstPix.Min), xdraw.Over)
		gfx.PutRGBA(img)
		return
	}
	raster := src.Rasterize(dstPix.Dx(), dstPix.Dy(), tint)
	if raster == nil {
		return
	}
	offset := image.Point{
		X: raster.Bounds().Min.X + (clipped.Min.X - dstPix.Min.X),
		Y: raster.Bounds().Min.Y + (clipped.Min.Y - dstPix.Min.Y),
	}
	xdraw.Draw(target, clipped, raster, offset, xdraw.Over)
}

// rectToPixelRect quantizes a floating-point physical Rect into an
// image.Rectangle. Snaps outward at both ends so partial-coverage edge
// pixels aren't discarded.
func rectToPixelRect(r gfx.Rect) image.Rectangle {
	return image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
}

// pixelRectToRect is the exact float Rect of a whole-pixel rectangle.
func pixelRectToRect(r image.Rectangle) gfx.Rect {
	return gfx.Rect{X: float32(r.Min.X), Y: float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}
}

// drawShadowImplRaw is the extracted body of the pre-refactor
// ImageCanvas.drawShadowImpl — pulled out so the CPU backend can call
// it without going through the old ImageCanvas receiver.
func drawShadowImplRaw(img *image.RGBA, rect gfx.Rect, radius float32, spec gfx.ElevationSpec, shadowColor gfx.Color, clipPix image.Rectangle) {
	if spec.Inset {
		drawInsetShadowRaw(img, rect, radius, spec, shadowColor, clipPix)
		return
	}
	if img == nil || spec.Opacity <= 0 {
		return
	}
	alpha := shadowColor.A * spec.Opacity
	if alpha <= 0 {
		return
	}
	blur := spec.Blur
	if blur < 0 {
		blur = 0
	}
	shadowRect := gfx.Rect{
		X: rect.X + spec.X - spec.Spread,
		Y: rect.Y + spec.Y - spec.Spread,
		W: rect.W + 2*spec.Spread,
		H: rect.H + 2*spec.Spread,
	}
	shadowRadius := radius + spec.Spread
	if shadowRadius < 0 {
		shadowRadius = 0
	}
	if shadowRect.W <= 0 || shadowRect.H <= 0 {
		return
	}

	margin := int(math.Ceil(float64(blur))) + 2
	bufW := int(math.Ceil(float64(shadowRect.W))) + 2*margin
	bufH := int(math.Ceil(float64(shadowRect.H))) + 2*margin
	if bufW <= 0 || bufH <= 0 {
		return
	}

	imgBounds := img.Bounds()
	effBounds := imgBounds.Intersect(clipPix)
	if effBounds.Empty() {
		return
	}
	dstX0 := int(math.Round(float64(shadowRect.X) - float64(margin)))
	dstY0 := int(math.Round(float64(shadowRect.Y) - float64(margin)))

	// Only the part of the shadow that can reach the visible pixels is
	// rasterized: a window onto the full buffer, padded by the blur's
	// reach so the blur sees the same neighborhood it would in the full
	// buffer. A tall page box (a whole document's card) would otherwise
	// allocate and blur its entire height every frame.
	boxR := 0
	if blur > 0 {
		sigma := float64(blur) / 2.0
		boxR = int(math.Round((math.Sqrt(1+3*sigma*sigma) - 1) / 2))
		if boxR < 1 {
			boxR = 1
		}
	}
	// A shadow small enough to keep is blurred once, whole, and reused
	// (a sticky header's shadow is recomposited every scroll frame, a
	// card's shadow by every tile it reaches): shadowMaskCache.
	if m, ok := cachedShadowMask(shadowRect, shadowRadius, rect, radius, spec.Knockout, blur, boxR, margin, dstX0, dstY0, bufW, bufH); ok {
		blendShadowMask(img, m, dstX0, dstY0, effBounds, shadowColor, alpha)
		return
	}
	pad := 2*boxR + 2
	wx0 := max(effBounds.Min.X-dstX0-pad, 0)
	wy0 := max(effBounds.Min.Y-dstY0-pad, 0)
	wx1 := min(effBounds.Max.X-dstX0+pad, bufW)
	wy1 := min(effBounds.Max.Y-dstY0+pad, bufH)
	if wx1 <= wx0 || wy1 <= wy0 {
		return
	}
	bufW, bufH = wx1-wx0, wy1-wy0
	dstX0 += wx0
	dstY0 += wy0

	srcAlpha := gfx.GetPix(bufW*bufH, false) // stampShadowAlpha clears it
	defer gfx.PutPix(srcAlpha)
	stampShadowAlpha(srcAlpha, bufW, bufH, dstX0, dstY0, shadowRect, shadowRadius)

	dstAlpha := gfx.GetPix(bufW*bufH, false) // blur scratch, fully written
	defer gfx.PutPix(dstAlpha)
	if blur > 0 {
		gfx.BoxBlurH(srcAlpha, dstAlpha, bufW, bufH, boxR)
		gfx.BoxBlurV(dstAlpha, srcAlpha, bufW, bufH, boxR)
		gfx.BoxBlurH(srcAlpha, dstAlpha, bufW, bufH, boxR)
		gfx.BoxBlurV(dstAlpha, srcAlpha, bufW, bufH, boxR)
	}

	// CSS outset shadows are clipped to the outside of the original border
	// box even when its background is transparent. Apply after blurring.
	if spec.Knockout {
		hole := gfx.GetPix(bufW*bufH, false)
		defer gfx.PutPix(hole)
		stampShadowAlpha(hole, bufW, bufH, dstX0, dstY0, rect, radius)
		for i, coverage := range hole {
			srcAlpha[i] = uint8(uint32(srcAlpha[i]) * uint32(255-coverage) / 255)
		}
	}
	r := uint32(shadowColor.R * 255)
	g := uint32(shadowColor.G * 255)
	bch := uint32(shadowColor.B * 255)

	for by := 0; by < bufH; by++ {
		dy := dstY0 + by
		if dy < effBounds.Min.Y || dy >= effBounds.Max.Y {
			continue
		}
		row := srcAlpha[by*bufW : (by+1)*bufW]
		for bx := 0; bx < bufW; bx++ {
			a := row[bx]
			if a == 0 {
				continue
			}
			dx := dstX0 + bx
			if dx < effBounds.Min.X || dx >= effBounds.Max.X {
				continue
			}
			pixA := uint32(float32(a) * alpha)
			if pixA == 0 {
				continue
			}
			idx := img.PixOffset(dx, dy)
			pix := img.Pix[idx : idx+4 : idx+4]
			invA := 255 - pixA
			pix[0] = uint8((r*pixA + uint32(pix[0])*invA) / 255)
			pix[1] = uint8((g*pixA + uint32(pix[1])*invA) / 255)
			pix[2] = uint8((bch*pixA + uint32(pix[2])*invA) / 255)
			outA := pixA + uint32(pix[3])*invA/255
			if outA > 255 {
				outA = 255
			}
			pix[3] = uint8(outA)
		}
	}
}

// drawTextIntoRaw is the extracted body of ImageCanvas.drawTextInto.
// Uses the shared font stack / emoji fallback / weight resolution.
func drawTextIntoRaw(dst *image.RGBA, text string, rect gfx.Rect, col gfx.Color, fontSpec gfx.Font) {
	if dst == nil || text == "" {
		return
	}
	face := typeset.GetFontFaceFor(fontSpec)
	faces := typeset.GetFontFacesFor(fontSpec)
	metrics := typeset.FontMetricsFor(fontSpec)
	drawer := font.Drawer{
		Dst:  dst,
		Src:  cachedUniform(toPremultipliedRGBA(col)),
		Face: face,
	}
	lineHeight := metrics.Height.Ceil()
	ascent := metrics.Ascent.Ceil()
	descent := metrics.Descent.Ceil()
	capHeight := metrics.CapHeight.Ceil()
	if capHeight <= 0 {
		capHeight = ascent - descent
	}
	lines := splitLines(text)
	x0 := int(rect.X)

	// Single-line: optically center on the CAP-HEIGHT box (baseline up to
	// cap height) instead of the ascent+descent ink block. Fonts reserve
	// internal leading above cap height, so ink-block centering — baseline
	// at rect.Y+ascent — drifts toward the box bottom in short/tight boxes
	// (buttons, inputs), and glyphs that don't use the full box (symbols
	// like × + −, digits, capitals) read as sitting low. Cap-height
	// centering is metric-independent and matches the emoji path
	// (drawTextLineRaw's capCenter).
	if len(lines) == 1 {
		baseline := int(rect.Y + (rect.H+float32(capHeight))/2)
		drawTextLineRaw(dst, trimTrailingCR(lines[0]), &drawer, fontSpec, faces, x0, baseline, ascent, capHeight, lineHeight)
		return
	}

	// Multi-line: center the whole ink block (or top-flow when it overflows).
	totalInk := (len(lines)-1)*lineHeight + ascent + descent
	extraY := int(rect.H) - totalInk
	if extraY < 0 {
		extraY = 0
	} else {
		extraY /= 2
	}
	y := int(rect.Y) + ascent + extraY
	for _, line := range lines {
		line = trimTrailingCR(line)
		drawTextLineRaw(dst, line, &drawer, fontSpec, faces, x0, y, ascent, capHeight, lineHeight)
		y += lineHeight
	}
}

func splitLines(s string) []string {
	// Same logic as the previous ImageCanvas.drawTextInto — strings.Split
	// on "\n" then strip \r suffix in the caller.
	if len(s) == 0 {
		return []string{s}
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func trimTrailingCR(s string) string {
	if n := len(s); n > 0 && s[n-1] == '\r' {
		return s[:n-1]
	}
	return s
}

// Ensure the imports we use survive godoc-tools' unused-import checks.
var (
	_ = color.RGBA{}
	_ = stddraw.Src
)

// drawInsetShadowRaw blurs the complement of the offset, spread-inset
// shape, then clips it to the original rounded border box.
func drawInsetShadowRaw(img *image.RGBA, rect gfx.Rect, radius float32, spec gfx.ElevationSpec, color gfx.Color, clip image.Rectangle) {
	if img == nil || spec.Opacity <= 0 || color.A <= 0 {
		return
	}
	bounds := img.Bounds().Intersect(clip).Intersect(rectToPixelRectOut(rect))
	if bounds.Empty() {
		return
	}
	blur := max(spec.Blur, 0)
	boxR := 0
	if blur > 0 {
		sigma := float64(blur) / 2
		boxR = max(1, int(math.Round((math.Sqrt(1+3*sigma*sigma)-1)/2)))
	}
	pad := 2*boxR + 2
	area := bounds.Inset(-pad)
	w, h := area.Dx(), area.Dy()
	mask := make([]uint8, w*h)
	inner := gfx.Rect{X: rect.X + spec.X + spec.Spread, Y: rect.Y + spec.Y + spec.Spread, W: rect.W - 2*spec.Spread, H: rect.H - 2*spec.Spread}
	if inner.W > 0 && inner.H > 0 {
		stampShadowAlpha(mask, w, h, area.Min.X, area.Min.Y, inner, max(0, radius-spec.Spread))
	}
	for i := range mask {
		mask[i] = 255 - mask[i]
	}
	if boxR > 0 {
		tmp := make([]uint8, len(mask))
		gfx.BoxBlurH(mask, tmp, w, h, boxR)
		gfx.BoxBlurV(tmp, mask, w, h, boxR)
		gfx.BoxBlurH(mask, tmp, w, h, boxR)
		gfx.BoxBlurV(tmp, mask, w, h, boxR)
	}
	inside := make([]uint8, len(mask))
	stampShadowAlpha(inside, w, h, area.Min.X, area.Min.Y, rect, radius)
	alpha := color.A * spec.Opacity
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			i := (y-area.Min.Y)*w + x - area.Min.X
			a := uint32(float32(uint32(mask[i])*uint32(inside[i])) / 255 * alpha)
			if a == 0 {
				continue
			}
			inv := 255 - a
			idx := img.PixOffset(x, y)
			p := img.Pix[idx : idx+4]
			p[0] = uint8((uint32(color.R*255)*a + uint32(p[0])*inv) / 255)
			p[1] = uint8((uint32(color.G*255)*a + uint32(p[1])*inv) / 255)
			p[2] = uint8((uint32(color.B*255)*a + uint32(p[2])*inv) / 255)
			p[3] = uint8(a + uint32(p[3])*inv/255)
		}
	}
}

// wholePixelOrigin reports r's origin when it sits on whole device pixels.
func wholePixelOrigin(r gfx.Rect) (int, int, bool) {
	x, y := math.Round(float64(r.X)), math.Round(float64(r.Y))
	return int(x), int(y), near1(float64(r.X), x) && near1(float64(r.Y), y)
}

func near1(a, b float64) bool { return math.Abs(a-b) < 0.01 }
