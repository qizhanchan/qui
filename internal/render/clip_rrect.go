package render

import (
	"image"
	"math"

	"github.com/qizhanchan/qui/internal/gfx"
)

// Antialiased clipping without layers, after Skia's SkAAClip.
//
// ClipPath has to push a layer the size of the clipped box, rasterize a
// mask over all of it and composite it back — three passes over every
// pixel of the box, every frame. Skia's raster canvas instead keeps an
// antialiased clip in the clip state (SkRasterClip → SkAAClip) and its
// blitter scales each draw's coverage by the clip's as it writes pixels;
// no layer is involved, and the interior of the clip, where coverage is
// full, costs nothing.
//
// qui keeps the same state — gfx.StateFrame.AA, the partially covered
// patches of the clip (a rounded rect's corners), intersected as clips
// nest — and applies it per draw the same way, at patch granularity
// instead of per span: a draw that reaches a patch has those pixels saved
// first and, once it has drawn, blended back toward them by the clip's
// coverage. A pixel the draw would set to d over D becomes D + c·(d − D) —
// exactly Skia's result for a draw whose coverage is multiplied by c, for
// every blend mode. Draws that miss the patches (nearly all of them) pay
// one rectangle test per patch.
//
// As in Skia, a layer starts with an open clip (SaveLayer clears AA in its
// frame) and the clip in force where it was saved applies when it
// composites back (PopLayer), so its content isn't clipped twice.

// ClipRoundRect implements gfx.RoundRectClipper: the clip becomes the
// current one ∩ path, a rounded rect over bounds with corner radii rx, ry
// (TL, TR, BR, BL). The CPU backend under a scale+translate matrix keeps
// it as an AA clip; anything else — a recording, the GPU rasterizer, a
// rotated or skewed box — takes ClipPath's layer.
func (c imageCanvas) ClipRoundRect(path *gfx.Path, bounds gfx.Rect, rx, ry [4]float32) {
	if !c.clipRoundRectAA(path, bounds, rx, ry) {
		c.ClipPath(path)
	}
}

func (c imageCanvas) clipRoundRectAA(path *gfx.Path, bounds gfx.Rect, rx, ry [4]float32) bool {
	if _, ok := c.Backend.(*CPUBackend); !ok || c.CanvasState == nil || path == nil || path.IsEmpty() {
		return false
	}
	top := c.TopCopy()
	m := top.Matrix
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return false
	}
	pb := m.TransformRect(bounds)
	outer := rectToPixelRectOut(pb)
	sx, sy := m.A, m.D
	right, bottom := pb.X+pb.W, pb.Y+pb.H
	box := func(x, y, w, h float32) image.Rectangle {
		if w <= 0 || h <= 0 {
			return image.Rectangle{}
		}
		return rectToPixelRectOut(gfx.Rect{X: x, Y: y, W: w, H: h}).Intersect(outer)
	}
	// Where the shape doesn't cover its pixel fully: the corner boxes, and
	// the whole length of an edge that falls mid-pixel.
	cand := []image.Rectangle{
		box(pb.X, pb.Y, rx[0]*sx, ry[0]*sy),
		box(right-rx[1]*sx, pb.Y, rx[1]*sx, ry[1]*sy),
		box(right-rx[2]*sx, bottom-ry[2]*sy, rx[2]*sx, ry[2]*sy),
		box(pb.X, bottom-ry[3]*sy, rx[3]*sx, ry[3]*sy),
	}
	frac := func(v float32) bool { return float64(v) != math.Floor(float64(v)) }
	if frac(pb.Y) {
		cand = append(cand, image.Rect(outer.Min.X, outer.Min.Y, outer.Max.X, outer.Min.Y+1))
	}
	if frac(bottom) {
		cand = append(cand, image.Rect(outer.Min.X, outer.Max.Y-1, outer.Max.X, outer.Max.Y))
	}
	if frac(pb.X) {
		cand = append(cand, image.Rect(outer.Min.X, outer.Min.Y, outer.Min.X+1, outer.Max.Y))
	}
	if frac(right) {
		cand = append(cand, image.Rect(outer.Max.X-1, outer.Min.Y, outer.Max.X, outer.Max.Y))
	}

	c.CanvasState.ClipRect(bounds)
	clipPx := rectToPixelRectOut(c.TopCopy().Clip)
	var patches []gfx.AAClipPatch
	var taken []image.Rectangle
	var subs [][]gfx.Point
	for _, r := range cand {
		if r = r.Intersect(clipPx); r.Empty() {
			continue
		}
		// Corner boxes of a pill overlap; keep the patches disjoint.
		for _, piece := range gfx.SubtractRects(r, taken) {
			if subs == nil {
				subs = path.Flatten(func(p gfx.Point) gfx.Point { return m.TransformPoint(p) })
			}
			patches = append(patches, gfx.AAClipPatch{R: piece, Mask: rasterizePathToAlpha(subs, piece)})
		}
		taken = append(taken, r)
	}
	c.CanvasState.SetAAClip(gfx.IntersectAAClip(top.AA, patches, clipPx))
	c.syncAAClip()
	return true
}

// syncAAClip hands the current frame's AA clip to the CPU backend, which
// applies it to every draw. Called wherever the frame can change it.
func (c imageCanvas) syncAAClip() {
	if b, ok := c.Backend.(*CPUBackend); ok && c.CanvasState != nil {
		b.aa = c.TopCopy().AA
	}
}

// aaOp is one draw in flight under an AA clip: the target pixels it may
// change inside the clip's patches, saved before it ran.
type aaOp struct {
	img     *image.RGBA
	patches []aaSaved
}

type aaSaved struct {
	r     image.Rectangle
	saved *image.RGBA
	mask  *image.Alpha
}

// aaBegin starts a draw on the active target that changes at most region.
// nil (the common case) when no AA clip patch is in reach.
func (b *CPUBackend) aaBegin(region image.Rectangle) *aaOp {
	if b.aa == nil || b.inAA {
		return nil
	}
	return b.aaBeginOn(b.activeImg(), region)
}

func (b *CPUBackend) aaBeginOn(img *image.RGBA, region image.Rectangle) *aaOp {
	if b.aa == nil || b.inAA || img == nil {
		return nil
	}
	region = region.Intersect(img.Bounds())
	if region.Empty() {
		return nil
	}
	var op *aaOp
	for _, p := range b.aa.Patches {
		r := p.R.Intersect(region)
		if r.Empty() {
			continue
		}
		if op == nil {
			op = &aaOp{img: img}
		}
		if img == b.base {
			b.flushPending(r) // deferred fills under the patch land first
		}
		saved := gfx.GetRGBA(r, false)
		copyRGBARect(saved, img, r)
		op.patches = append(op.patches, aaSaved{r: r, saved: saved, mask: p.Mask})
	}
	// A draw entry point that calls another must not apply the clip twice.
	b.inAA = op != nil
	return op
}

// aaEnd blends the saved patches back by the clip's coverage.
func (b *CPUBackend) aaEnd(op *aaOp) {
	b.inAA = false
	for _, p := range op.patches {
		if op.img == b.base {
			b.flushPending(p.r) // a fill the draw deferred lands before the blend
		}
		blendBackRect(op.img, p.saved, p.mask, p.r)
		gfx.PutRGBA(p.saved)
	}
}

// activeBounds is the whole active target (Clear ignores the clip rect).
func (b *CPUBackend) activeBounds() image.Rectangle {
	if img := b.activeImg(); img != nil {
		return img.Bounds()
	}
	return image.Rectangle{}
}

// transformedImageBounds is the device extent of img drawn through m.
func transformedImageBounds(img image.Image, m gfx.Matrix) image.Rectangle {
	if img == nil {
		return image.Rectangle{}
	}
	r := img.Bounds()
	return outPix(m.TransformRect(gfx.Rect{X: float32(r.Min.X), Y: float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}))
}

func copyRGBARect(dst, src *image.RGBA, r image.Rectangle) {
	n := r.Dx() * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		so := src.PixOffset(r.Min.X, y)
		do := dst.PixOffset(r.Min.X, y)
		copy(dst.Pix[do:do+n], src.Pix[so:so+n])
	}
}

// blendBackRect sets img = saved + (img − saved)·mask over r (premultiplied
// channels, so a plain per-channel lerp).
func blendBackRect(img, saved *image.RGBA, mask *image.Alpha, r image.Rectangle) {
	w := r.Dx()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		io := img.PixOffset(r.Min.X, y)
		so := saved.PixOffset(r.Min.X, y)
		mo := mask.PixOffset(r.Min.X, y)
		ip := img.Pix[io : io+w*4]
		sp := saved.Pix[so : so+w*4]
		mp := mask.Pix[mo : mo+w]
		for x, a := range mp {
			switch a {
			case 255:
				continue
			case 0:
				copy(ip[x*4:x*4+4], sp[x*4:x*4+4])
				continue
			}
			k := uint32(a)
			for i := x * 4; i < x*4+4; i++ {
				ip[i] = uint8((uint32(sp[i])*(255-k) + uint32(ip[i])*k + 127) / 255)
			}
		}
	}
}
