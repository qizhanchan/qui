package gfx

import (
	"image"
	"math"
	"runtime"
	"sync"
)

// ColorFilter transforms every pixel of a source buffer through a
// stateless per-pixel function. Applied by SaveLayer's composite step
// BEFORE Porter-Duff blending, so a shape drawn inside a
// ColorFilter-carrying layer looks as if every source color was
// pre-transformed. Grayscale, invert, hue-shift, saturation adjust
// all fit here.
//
// ApplyColor operates on STRAIGHT (non-premultiplied) RGBA and returns
// STRAIGHT — implementations write clean per-channel math without
// worrying about premul divisions. The caller unpacks / repacks
// premul at the boundary.
type ColorFilter interface {
	ApplyColor(c Color) Color
}

// MatrixColorFilter is a 4x5 color-matrix filter, the standard model
// used by CSS `filter: contrast(...)`, Android ColorMatrix, and Skia's
// SkColorMatrix. Each output channel is a linear combination of the
// four input channels plus a constant offset:
//
//	out.r = m[0]*r + m[1]*g + m[2]*b + m[3]*a + m[4]
//	out.g = m[5]*r + m[6]*g + m[7]*b + m[8]*a + m[9]
//	out.b = m[10]*r + m[11]*g + m[12]*b + m[13]*a + m[14]
//	out.a = m[15]*r + m[16]*g + m[17]*b + m[18]*a + m[19]
//
// Identity matrix leaves the color unchanged; helper constructors
// below cover common effects. Output channels are NOT clamped — the
// composite pass clamps to [0, 1] when writing back to bytes.
type MatrixColorFilter struct {
	M [20]float32
}

// ApplyColor implements ColorFilter.
func (f MatrixColorFilter) ApplyColor(c Color) Color {
	return Color{
		R: f.M[0]*c.R + f.M[1]*c.G + f.M[2]*c.B + f.M[3]*c.A + f.M[4],
		G: f.M[5]*c.R + f.M[6]*c.G + f.M[7]*c.B + f.M[8]*c.A + f.M[9],
		B: f.M[10]*c.R + f.M[11]*c.G + f.M[12]*c.B + f.M[13]*c.A + f.M[14],
		A: f.M[15]*c.R + f.M[16]*c.G + f.M[17]*c.B + f.M[18]*c.A + f.M[19],
	}
}

// IdentityMatrixColorFilter returns the no-op color matrix. Handy as a
// starting point for callers building a custom matrix, and as a
// sentinel value that produces no visual change.
func IdentityMatrixColorFilter() MatrixColorFilter {
	return MatrixColorFilter{M: [20]float32{
		1, 0, 0, 0, 0,
		0, 1, 0, 0, 0,
		0, 0, 1, 0, 0,
		0, 0, 0, 1, 0,
	}}
}

// GrayscaleColorFilter returns a matrix that maps every color to its
// luminance in the ITU-R BT.601 formula (Rec.601, which is what CSS
// `filter: grayscale(1)` uses). Alpha unchanged.
func GrayscaleColorFilter() MatrixColorFilter {
	const rW, gW, bW = 0.299, 0.587, 0.114
	return MatrixColorFilter{M: [20]float32{
		rW, gW, bW, 0, 0,
		rW, gW, bW, 0, 0,
		rW, gW, bW, 0, 0,
		0, 0, 0, 1, 0,
	}}
}

// InvertColorFilter returns a matrix that flips each color channel
// (1 - c) while leaving alpha untouched.
func InvertColorFilter() MatrixColorFilter {
	return MatrixColorFilter{M: [20]float32{
		-1, 0, 0, 0, 1,
		0, -1, 0, 0, 1,
		0, 0, -1, 0, 1,
		0, 0, 0, 1, 0,
	}}
}

// ImageFilter is applied to a WHOLE layer buffer at composite time —
// it returns a new (or same) image that replaces the source buffer
// before Porter-Duff blending. Blur, drop-shadow, offset, and other
// effects that need multi-pixel neighborhood access live here (a
// ColorFilter would only see one pixel at a time).
//
// The input `src` is a premultiplied RGBA whose Rect is aligned with
// the compositing target's device space. The returned image should
// also be premultiplied and aligned; implementations are free to
// return a NEW image with a LARGER rect (drop-shadow blurs past the
// content edge — the composite honors the returned Rect).
type ImageFilter interface {
	ApplyImage(src *image.RGBA) *image.RGBA
}

// InputMargined is an ImageFilter that knows its reach: a pixel of its
// output depends on input pixels at most InputMargin() device pixels away
// (in either axis); negative when it cannot tell. A canvas then renders a
// filtered layer only around what its clip shows — the clip grown by the
// margin — instead of the whole layer: a small repaint over a large
// blurred backdrop costs what it covers, as in Chromium, where a filter
// effect maps its damage through the filter's bounds (cc's
// FilterOperations::MapRect) instead of re-rendering the render surface.
type InputMargined interface {
	InputMargin() int
}

// FilterGrid is the grid, anchored at a filtered layer's origin, that a
// partial render of the layer is aligned to: filters that work at reduced
// resolution (BlurImageFilter) average blocks of up to this size, and a
// partial render must cut the layer on the same block boundaries as a
// whole one to produce the same pixels.
const FilterGrid = 8

// InputMargin implements InputMargined.
func (f DropShadowImageFilter) InputMargin() int {
	if f.Color.A <= 0 {
		return 0
	}
	halo := int(math.Ceil(float64(max(f.Blur, 0) * 3)))
	dx := int(math.Ceil(math.Abs(float64(f.Offset.X))))
	dy := int(math.Ceil(math.Abs(float64(f.Offset.Y))))
	return halo + max(dx, dy) + 2*FilterGrid
}

// InputMargin implements InputMargined: three box passes of the radius,
// plus the blocks a reduced-resolution blur averages and interpolates.
func (f BlurImageFilter) InputMargin() int {
	if f.Radius < 0.5 {
		return 0
	}
	r := int(f.Radius + 0.5)
	return 3*r + 3*FilterGrid
}

// DropShadowImageFilter renders a Gaussian-ish drop shadow of the
// layer's alpha silhouette behind the original content. The shadow
// follows the layer's shape (not just a rect), so a rounded-rect
// button, a circular avatar, and an SVG heart all cast shadows that
// track their outlines — this is the value proposition over
// qui.DrawShadow, which stamps a rounded-rect coverage regardless of
// what content is on top.
//
// Offset: (dx, dy) in physical pixels from the layer's origin.
// Blur:   Gaussian σ (in physical pixels). 0 → sharp shadow.
// Color:  straight RGBA of the shadow. Alpha is respected.
type DropShadowImageFilter struct {
	Offset Point
	Blur   float32
	Color  Color
}

// ApplyImage implements ImageFilter.
func (f DropShadowImageFilter) ApplyImage(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	if f.Color.A <= 0 {
		return src
	}
	// Result buffer is the union of the src's rect and the offset+blur
	// halo. Blur radius in pixels ≈ ceil(σ*3) safely covers 99.7% of
	// the Gaussian; the box-blur approximation is close enough that
	// σ*3 catches the visible tail.
	blur := f.Blur
	if blur < 0 {
		blur = 0
	}
	halo := int(math.Ceil(float64(blur * 3)))
	if halo < 0 {
		halo = 0
	}
	dxInt := int(math.Round(float64(f.Offset.X)))
	dyInt := int(math.Round(float64(f.Offset.Y)))
	srcRect := src.Bounds()
	shadowRect := image.Rect(
		srcRect.Min.X+dxInt-halo,
		srcRect.Min.Y+dyInt-halo,
		srcRect.Max.X+dxInt+halo,
		srcRect.Max.Y+dyInt+halo,
	)
	outRect := srcRect.Union(shadowRect)
	out := image.NewRGBA(outRect)

	// Extract src's alpha channel into a compact []uint8 sized to
	// (srcW + 2*halo) × (srcH + 2*halo) so blur has room to spread.
	bufW := srcRect.Dx() + 2*halo
	bufH := srcRect.Dy() + 2*halo
	alphaBuf := make([]uint8, bufW*bufH)
	// Copy src's alpha into the center of the buffer at (halo, halo).
	for y := 0; y < srcRect.Dy(); y++ {
		srcRow := (y)*src.Stride + 3 // start at alpha byte of column 0
		bufRow := (y + halo) * bufW
		for x := 0; x < srcRect.Dx(); x++ {
			alphaBuf[bufRow+halo+x] = src.Pix[srcRow+x*4]
		}
	}
	// Two-pass box blur ≈ Gaussian with σ ≈ blur.
	if blur > 0 {
		sigma := float64(blur)
		boxR := int(math.Round((math.Sqrt(1+3*sigma*sigma) - 1) / 2))
		if boxR < 1 {
			boxR = 1
		}
		tmp := make([]uint8, bufW*bufH)
		BoxBlurH(alphaBuf, tmp, bufW, bufH, boxR)
		BoxBlurV(tmp, alphaBuf, bufW, bufH, boxR)
		BoxBlurH(alphaBuf, tmp, bufW, bufH, boxR)
		BoxBlurV(tmp, alphaBuf, bufW, bufH, boxR)
	}
	// Composite the shadow layer into `out` at (dxInt-halo, dyInt-halo)
	// offset from src's origin. Shadow is a tinted alpha at each pixel.
	sr := f.Color.R
	sg := f.Color.G
	sb := f.Color.B
	sa := f.Color.A
	shadowOriginX := srcRect.Min.X + dxInt - halo
	shadowOriginY := srcRect.Min.Y + dyInt - halo
	for by := 0; by < bufH; by++ {
		for bx := 0; bx < bufW; bx++ {
			a := alphaBuf[by*bufW+bx]
			if a == 0 {
				continue
			}
			px := shadowOriginX + bx
			py := shadowOriginY + by
			if px < outRect.Min.X || px >= outRect.Max.X ||
				py < outRect.Min.Y || py >= outRect.Max.Y {
				continue
			}
			// Premul RGBA of shadow at this pixel.
			cov := float32(a) / 255
			effA := sa * cov
			outIdx := out.PixOffset(px, py)
			out.Pix[outIdx+0] = uint8(sr * effA * 255)
			out.Pix[outIdx+1] = uint8(sg * effA * 255)
			out.Pix[outIdx+2] = uint8(sb * effA * 255)
			out.Pix[outIdx+3] = uint8(effA * 255)
		}
	}
	// Composite the original src ON TOP of the shadow via premul SrcOver.
	for y := srcRect.Min.Y; y < srcRect.Max.Y; y++ {
		for x := srcRect.Min.X; x < srcRect.Max.X; x++ {
			si := src.PixOffset(x, y)
			outIdx := out.PixOffset(x, y)
			srR := float32(src.Pix[si+0]) / 255
			srG := float32(src.Pix[si+1]) / 255
			srB := float32(src.Pix[si+2]) / 255
			srA := float32(src.Pix[si+3]) / 255
			if srA <= 0 {
				continue
			}
			ia := 1 - srA
			dR := float32(out.Pix[outIdx+0]) / 255
			dG := float32(out.Pix[outIdx+1]) / 255
			dB := float32(out.Pix[outIdx+2]) / 255
			dA := float32(out.Pix[outIdx+3]) / 255
			out.Pix[outIdx+0] = Clamp255((srR + dR*ia) * 255)
			out.Pix[outIdx+1] = Clamp255((srG + dG*ia) * 255)
			out.Pix[outIdx+2] = Clamp255((srB + dB*ia) * 255)
			out.Pix[outIdx+3] = Clamp255((srA + dA*ia) * 255)
		}
	}
	return out
}

// ApplyColorFilterInPlace runs `filter` over every pixel of `img`,
// premul-aware. Reads premul → converts to straight → applies filter
// → converts back to premul → writes. Skipped for a==0 pixels because
// their color is undefined (all zeros).
//
// Consumed by SaveLayer's Restore step when paint.ColorFilter != nil.
func ApplyColorFilterInPlace(img *image.RGBA, filter ColorFilter) {
	if img == nil || filter == nil {
		return
	}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			i := img.PixOffset(x, y)
			a := float32(img.Pix[i+3]) / 255
			if a <= 0 {
				continue
			}
			// premul → straight
			sc := Color{
				R: float32(img.Pix[i+0]) / 255 / a,
				G: float32(img.Pix[i+1]) / 255 / a,
				B: float32(img.Pix[i+2]) / 255 / a,
				A: a,
			}
			out := filter.ApplyColor(sc)
			// clamp then repack premul
			img.Pix[i+0] = Clamp255(clampFloat(out.R, 0, 1) * clampFloat(out.A, 0, 1) * 255)
			img.Pix[i+1] = Clamp255(clampFloat(out.G, 0, 1) * clampFloat(out.A, 0, 1) * 255)
			img.Pix[i+2] = Clamp255(clampFloat(out.B, 0, 1) * clampFloat(out.A, 0, 1) * 255)
			img.Pix[i+3] = Clamp255(clampFloat(out.A, 0, 1) * 255)
		}
	}
}

func clampFloat(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// BlurImageFilter blurs a whole layer with a separable box blur run three
// times (a close Gaussian approximation). Radius is the box-blur radius in
// physical pixels; 0 is a no-op. Used for CSS filter: blur().
type BlurImageFilter struct {
	Radius float32
}

// ApplyImage implements ImageFilter.
func (f BlurImageFilter) ApplyImage(src *image.RGBA) *image.RGBA {
	if src == nil || f.Radius < 0.5 {
		return src
	}
	r := int(f.Radius + 0.5)
	b := src.Bounds()
	// A wide blur loses nothing to running at reduced resolution: average
	// k×k blocks, blur with r/k, and upsample bilinearly. A 16px CSS
	// backdrop blur at 2× (a sticky header's frosted glass, repainted on
	// every scroll step) costs a sixteenth of the full-resolution passes.
	if k := blurDownsample(r); k > 1 && b.Dx() >= 2*k && b.Dy() >= 2*k {
		small := downsampleRGBA(src, k)
		blurred := BlurImageFilter{Radius: float32(r) / float32(k)}.ApplyImage(small)
		out := upsampleRGBA(blurred, b, k)
		if blurred != small {
			PutRGBA(blurred)
		}
		PutRGBA(small)
		return out
	}
	// Ping-pong between two scratch images; src itself is never written.
	// Both are fully written by the first passes; a is scratch only.
	a, c := GetRGBA(b, false), GetRGBA(b, false)
	defer PutRGBA(a)
	boxBlurPass(src, a, r, true)
	boxBlurPass(a, c, r, false)
	for pass := 1; pass < 3; pass++ {
		boxBlurPass(c, a, r, true)
		boxBlurPass(a, c, r, false)
	}
	return c
}

// boxBlurPass averages each pixel over a [-r, r] window along one axis,
// clamping at the edges, with a running sum so the cost is O(1) per
// pixel whatever the radius. Channels are premultiplied on both sides,
// so they are averaged as-is: weighting by alpha again (or
// un-premultiplying the result) made blurred edges keep full colour.
// src and dst must share the same bounds.
func boxBlurPass(src, dst *image.RGBA, r int, horizontal bool) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return
	}
	lines, n := h, w
	if !horizontal {
		lines, n = w, h
	}
	win := 2*r + 1
	at := func(line, k int) int {
		if horizontal {
			return src.PixOffset(b.Min.X+k, b.Min.Y+line)
		}
		return src.PixOffset(b.Min.X+line, b.Min.Y+k)
	}
	for line := 0; line < lines; line++ {
		var sum [4]int
		for k := -r; k <= r; k++ {
			i := at(line, clampInt(k, 0, n-1))
			for ch := 0; ch < 4; ch++ {
				sum[ch] += int(src.Pix[i+ch])
			}
		}
		for k := 0; k < n; k++ {
			di := at(line, k)
			for ch := 0; ch < 4; ch++ {
				dst.Pix[di+ch] = uint8(sum[ch] / win)
			}
			out := at(line, clampInt(k-r, 0, n-1))
			in := at(line, clampInt(k+r+1, 0, n-1))
			for ch := 0; ch < 4; ch++ {
				sum[ch] += int(src.Pix[in+ch]) - int(src.Pix[out+ch])
			}
		}
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// BoxBlurH runs one horizontal box-blur pass with kernel radius r.
// Uses a running sum so per-pixel cost is O(1) regardless of r.
func BoxBlurH(src, dst []uint8, w, h, r int) {
	if r <= 0 {
		copy(dst, src)
		return
	}
	k := 2*r + 1
	for y := 0; y < h; y++ {
		rowOff := y * w
		var sum int
		sum += int(src[rowOff]) * (r + 1)
		for i := 1; i <= r && i < w; i++ {
			sum += int(src[rowOff+i])
		}
		for x := 0; x < w; x++ {
			dst[rowOff+x] = uint8(sum / k)
			outIdx := x - r
			if outIdx < 0 {
				outIdx = 0
			}
			inIdx := x + r + 1
			if inIdx >= w {
				inIdx = w - 1
			}
			sum += int(src[rowOff+inIdx]) - int(src[rowOff+outIdx])
		}
	}
}

// BoxBlurV is the vertical analogue. Same running-sum trick.
func BoxBlurV(src, dst []uint8, w, h, r int) {
	if r <= 0 {
		copy(dst, src)
		return
	}
	k := 2*r + 1
	for x := 0; x < w; x++ {
		var sum int
		sum += int(src[x]) * (r + 1)
		for i := 1; i <= r && i < h; i++ {
			sum += int(src[i*w+x])
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = uint8(sum / k)
			outIdx := y - r
			if outIdx < 0 {
				outIdx = 0
			}
			inIdx := y + r + 1
			if inIdx >= h {
				inIdx = h - 1
			}
			sum += int(src[inIdx*w+x]) - int(src[outIdx*w+x])
		}
	}
}

func Clamp255(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

// blurDownsample is the reduction factor for a box-blur radius r.
func blurDownsample(r int) int {
	switch {
	case r >= 16:
		return 4
	case r >= 6:
		return 2
	}
	return 1
}

// downsampleRGBA averages k×k blocks of src (premultiplied, so a plain
// mean is correct); a partial block at the right / bottom edge averages
// the pixels it has. The result's origin is (0, 0).
func downsampleRGBA(src *image.RGBA, k int) *image.RGBA {
	b := src.Bounds()
	w, h := (b.Dx()+k-1)/k, (b.Dy()+k-1)/k
	dst := GetRGBA(image.Rect(0, 0, w, h), false) // every pixel written
	for y := 0; y < h; y++ {
		y0, y1 := b.Min.Y+y*k, min(b.Min.Y+(y+1)*k, b.Max.Y)
		for x := 0; x < w; x++ {
			x0, x1 := b.Min.X+x*k, min(b.Min.X+(x+1)*k, b.Max.X)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				i := src.PixOffset(x0, sy)
				for sx := x0; sx < x1; sx++ {
					sum[0] += int(src.Pix[i])
					sum[1] += int(src.Pix[i+1])
					sum[2] += int(src.Pix[i+2])
					sum[3] += int(src.Pix[i+3])
					i += 4
				}
			}
			n := (y1 - y0) * (x1 - x0)
			o := dst.PixOffset(x, y)
			for ch := 0; ch < 4; ch++ {
				dst.Pix[o+ch] = uint8((sum[ch] + n/2) / n)
			}
		}
	}
	return dst
}

// upsampleRGBA scales small (origin 0,0, one pixel per k×k block of the
// target) back up to bounds with bilinear filtering between block centers,
// clamping at the edges.
func upsampleRGBA(small *image.RGBA, bounds image.Rectangle, k int) *image.RGBA {
	if k == 2 || k == 4 || k == 8 {
		return upsampleRGBAFixed(small, bounds, k)
	}
	return upsampleRGBAFloat(small, bounds, k)
}

// upsampleRGBAFixed is upsampleRGBA for a power-of-two k in 8.8 fixed
// point. The bilinear weights are then multiples of 1/(2k) — exact in 8
// bits — so every output byte equals the float version's (which a test
// pins); it runs several times faster, which matters to a backdrop blur
// repainted on every scroll frame.
func upsampleRGBAFixed(small *image.RGBA, bounds image.Rectangle, k int) *image.RGBA {
	dst := GetRGBA(bounds, false) // every pixel written
	sw, sh := small.Bounds().Dx(), small.Bounds().Dy()
	w, h := bounds.Dx(), bounds.Dy()
	// Per target column / row: the two source indexes and the weight of
	// the second, in 1/256.
	axis := func(n, sn int) (a, b []int32, t []uint32) {
		a, b, t = make([]int32, n), make([]int32, n), make([]uint32, n)
		for i := 0; i < n; i++ {
			// f = (i + 0.5)/k - 0.5, in units of 1/(2k).
			f2 := 2*i + 1 - k
			i0 := f2 / (2 * k)
			if f2 < 0 {
				i0 = -1
			}
			t[i] = uint32((f2 - i0*2*k) * 256 / (2 * k))
			a[i], b[i] = int32(clampInt(i0, 0, sn-1)), int32(clampInt(i0+1, 0, sn-1))
		}
		return
	}
	xa, xb, tx := axis(w, sw)
	ya, yb, ty := axis(h, sh)
	sp := small.Pix
	base := small.PixOffset(small.Rect.Min.X, small.Rect.Min.Y)
	rows := func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			ra := sp[base+int(ya[y])*small.Stride:]
			rb := sp[base+int(yb[y])*small.Stride:]
			wy := ty[y]
			vy := 256 - wy
			o := dst.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			out := dst.Pix[o : o+w*4 : o+w*4]
			for x := 0; x < w; x++ {
				pa, pb := int(xa[x])*4, int(xb[x])*4
				wx := tx[x]
				vx := 256 - wx
				a0, a1 := ra[pa:pa+4:pa+4], ra[pb:pb+4:pb+4]
				b0, b1 := rb[pa:pa+4:pa+4], rb[pb:pb+4:pb+4]
				d := out[x*4 : x*4+4 : x*4+4]
				d[0] = uint8(((uint32(a0[0])*vx+uint32(a1[0])*wx)*vy + (uint32(b0[0])*vx+uint32(b1[0])*wx)*wy + 32768) >> 16)
				d[1] = uint8(((uint32(a0[1])*vx+uint32(a1[1])*wx)*vy + (uint32(b0[1])*vx+uint32(b1[1])*wx)*wy + 32768) >> 16)
				d[2] = uint8(((uint32(a0[2])*vx+uint32(a1[2])*wx)*vy + (uint32(b0[2])*vx+uint32(b1[2])*wx)*wy + 32768) >> 16)
				d[3] = uint8(((uint32(a0[3])*vx+uint32(a1[3])*wx)*vy + (uint32(b0[3])*vx+uint32(b1[3])*wx)*wy + 32768) >> 16)
			}
		}
	}
	// Rows are independent: a large target is filled in parallel bands.
	ParallelRows(w, h, rows)
	return dst
}

// parallelBandPixels is the least work worth a goroutine of its own: a
// band of this many pixels takes a few hundred microseconds, well over
// what starting a goroutine and waking a thread for it costs. Bands of 32
// rows — 0.1 ms each on a sticky header's backdrop, filtered on every
// scroll frame — spent more in the scheduler than in the filter.
const parallelBandPixels = 1 << 18

// ParallelRows calls rows(y0, y1) over [0, h) for an image w wide: once
// when it is small, otherwise in bands run in parallel — as many as there
// are processors, each at least parallelBandPixels. The bands must be
// independent.
func ParallelRows(w, h int, rows func(y0, y1 int)) {
	n := w * h / parallelBandPixels
	if p := runtime.GOMAXPROCS(0); n > p {
		n = p
	}
	if n < 2 || h < 2*n {
		rows(0, h)
		return
	}
	band := (h + n - 1) / n
	var wg sync.WaitGroup
	for y := band; y < h; y += band {
		y0, y1 := y, min(y+band, h)
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows(y0, y1)
		}()
	}
	rows(0, min(band, h)) // the first band on this goroutine
	wg.Wait()
}

func upsampleRGBAFloat(small *image.RGBA, bounds image.Rectangle, k int) *image.RGBA {
	dst := GetRGBA(bounds, false) // every pixel written
	sw, sh := small.Bounds().Dx(), small.Bounds().Dy()
	inv := 1 / float32(k)
	for y := 0; y < bounds.Dy(); y++ {
		fy := (float32(y)+0.5)*inv - 0.5
		y0 := int(fy)
		if fy < 0 {
			y0 = -1
		}
		ty := fy - float32(y0)
		ya, yb := clampInt(y0, 0, sh-1), clampInt(y0+1, 0, sh-1)
		o := dst.PixOffset(bounds.Min.X, bounds.Min.Y+y)
		for x := 0; x < bounds.Dx(); x++ {
			fx := (float32(x)+0.5)*inv - 0.5
			x0 := int(fx)
			if fx < 0 {
				x0 = -1
			}
			tx := fx - float32(x0)
			xa, xb := clampInt(x0, 0, sw-1), clampInt(x0+1, 0, sw-1)
			p00, p01 := small.PixOffset(xa, ya), small.PixOffset(xb, ya)
			p10, p11 := small.PixOffset(xa, yb), small.PixOffset(xb, yb)
			for ch := 0; ch < 4; ch++ {
				top := float32(small.Pix[p00+ch])*(1-tx) + float32(small.Pix[p01+ch])*tx
				bot := float32(small.Pix[p10+ch])*(1-tx) + float32(small.Pix[p11+ch])*tx
				dst.Pix[o+ch] = uint8(top*(1-ty) + bot*ty + 0.5)
			}
			o += 4
		}
	}
	return dst
}
