package svg

import (
	"image"
	"math"
	"math/bits"
	"sync"

	"github.com/qizhanchan/qui/internal/vraster"
)

// fbuf is an image in filter space: premultiplied RGBA floats, w × h
// pixels, in linearRGB or sRGB.
type fbuf struct {
	w, h   int
	pix    []float32
	linear bool
}

// float buffers are pooled by size class for the length of a filter run
var floatPools [40]sync.Pool

func getFloats(n int) []float32 {
	c := bits.Len(uint(max(n, 1) - 1))
	if c >= len(floatPools) {
		return make([]float32, n)
	}
	if v := floatPools[c].Get(); v != nil {
		f := (*v.(*[]float32))[:n]
		clear(f)
		return f
	}
	return make([]float32, n, 1<<c)
}

func putFloats(f []float32) {
	c := bits.Len(uint(cap(f))) - 1
	if cap(f) == 0 || 1<<c != cap(f) || c >= len(floatPools) {
		return
	}
	f = f[:0]
	floatPools[c].Put(&f)
}

func newFbuf(w, h int, linear bool) *fbuf {
	return &fbuf{w: w, h: h, pix: getFloats(4 * w * h), linear: linear}
}

func (b *fbuf) release() {
	if b != nil && b.pix != nil {
		putFloats(b.pix)
		b.pix = nil
	}
}

func (b *fbuf) clone() *fbuf {
	c := &fbuf{w: b.w, h: b.h, linear: b.linear, pix: getFloats(len(b.pix))}
	copy(c.pix, b.pix)
	return c
}

// fspace maps user space to filter pixels: px = u·s + o.
type fspace struct {
	sx, sy, ox, oy float64
	w, h           int
}

func (fs *fspace) toPx(r vraster.Rect) (int, int, int, int) {
	x0 := int(math.Round(r.X0*fs.sx + fs.ox))
	y0 := int(math.Round(r.Y0*fs.sy + fs.oy))
	x1 := int(math.Round(r.X1*fs.sx + fs.ox))
	y1 := int(math.Round(r.Y1*fs.sy + fs.oy))
	return max(0, x0), max(0, y0), min(fs.w, x1), min(fs.h, y1)
}

// clipTo makes everything outside r transparent.
func (b *fbuf) clipTo(fs *fspace, r vraster.Rect) {
	x0, y0, x1, y1 := fs.toPx(r)
	for y := 0; y < b.h; y++ {
		for x := 0; x < b.w; x++ {
			if x >= x0 && x < x1 && y >= y0 && y < y1 {
				continue
			}
			i := 4 * (y*b.w + x)
			b.pix[i], b.pix[i+1], b.pix[i+2], b.pix[i+3] = 0, 0, 0, 0
		}
	}
}

// sRGB ↔ linear on straight components.
var toLinearLUT, toSRGBLUT [4097]float32

func init() {
	for i := range toLinearLUT {
		c := float64(i) / 4096
		if c <= 0.04045 {
			toLinearLUT[i] = float32(c / 12.92)
		} else {
			toLinearLUT[i] = float32(math.Pow((c+0.055)/1.055, 2.4))
		}
		if c <= 0.0031308 {
			toSRGBLUT[i] = float32(c * 12.92)
		} else {
			toSRGBLUT[i] = float32(1.055*math.Pow(c, 1/2.4) - 0.055)
		}
	}
}

func lut(t *[4097]float32, v float32) float32 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	f := v * 4096
	i := int(f)
	return t[i] + (t[i+1]-t[i])*(f-float32(i))
}

// toSpace returns b in the wanted color space (b itself when it is).
func (b *fbuf) toSpace(linear bool) *fbuf {
	if b.linear == linear {
		return b
	}
	c := b.clone()
	c.linear = linear
	t := &toSRGBLUT
	if linear {
		t = &toLinearLUT
	}
	for i := 0; i < len(c.pix); i += 4 {
		a := c.pix[i+3]
		if a <= 0 {
			continue
		}
		for k := 0; k < 3; k++ {
			c.pix[i+k] = lut(t, c.pix[i+k]/a) * a
		}
	}
	return c
}

func colorToSpace(c vraster.Color, linear bool) [4]float32 {
	r, g, b := c.R, c.G, c.B
	if linear {
		r, g, b = lut(&toLinearLUT, r), lut(&toLinearLUT, g), lut(&toLinearLUT, b)
	}
	a := clamp01(c.A)
	return [4]float32{r * a, g * a, b * a, a}
}

// filtered renders a group with a filter: content into a filter-space
// buffer, the filter, then the result into a layer of the current
// context (clip, mask, opacity and blend apply after the filter).
func (r *renderer) filtered(g *rgroup, mm affine, masks []*vraster.Mask) {
	f := g.filter
	sx, sy := math.Hypot(mm.A, mm.B), math.Hypot(mm.C, mm.D)
	if !(sx > 0) || !(sy > 0) || !finite(sx) || !finite(sy) {
		return
	}
	F := vraster.ScaleXY(sx, sy)
	finv, _ := F.Invert()
	R := mm.Mul(finv) // filter space → device
	axis := math.Abs(R.B) < 1e-9 && math.Abs(R.C) < 1e-9 && math.Abs(R.A-1) < 1e-9 && math.Abs(R.D-1) < 1e-9
	if axis {
		// align filter pixels with device pixels
		fx, fy := R.E-math.Floor(R.E), R.F-math.Floor(R.F)
		F = vraster.Translate(fx, fy).Mul(F)
		R = vraster.Translate(math.Floor(R.E), math.Floor(R.F))
	}
	region := f.region.Transform(F)
	x0, y0 := math.Floor(region.X0), math.Floor(region.Y0)
	x1, y1 := math.Ceil(region.X1), math.Ceil(region.Y1)
	// Keep a huge region to what can reach the visible part.
	if rinv, ok := R.Invert(); ok {
		cb := r.ctx.ClipBounds()
		vis := vraster.Rect{X0: float64(cb.Min.X), Y0: float64(cb.Min.Y), X1: float64(cb.Max.X), Y1: float64(cb.Max.Y)}.Transform(rinv).Inset(512)
		x0, y0 = math.Max(x0, math.Floor(vis.X0)), math.Max(y0, math.Floor(vis.Y0))
		x1, y1 = math.Min(x1, math.Ceil(vis.X1)), math.Min(y1, math.Ceil(vis.Y1))
	}
	const maxDim = 8192
	w, h := int(x1-x0), int(y1-y0)
	if w <= 0 || h <= 0 || w > maxDim || h > maxDim {
		return
	}
	fs := &fspace{sx: F.A, sy: F.D, ox: F.E - x0, oy: F.F - y0, w: w, h: h}
	toBuf := vraster.Translate(-x0, -y0).Mul(F) // user → buffer pixels

	src := vraster.GetRGBA(image.Rect(0, 0, w, h))
	sub := vraster.NewContext(src)
	sr := &renderer{ctx: sub, rootScale: r.rootScale}
	for _, k := range g.kids {
		sr.node(k, toBuf)
	}
	sub.Release()
	srcBuf := rgbaToFbuf(src)
	vraster.PutRGBA(src)
	out := r.runFilter(f, srcBuf, fs, toBuf)
	if out != srcBuf {
		srcBuf.release()
	}
	if out == nil {
		return
	}
	res := fbufToRGBA(out)
	out.release()
	dev := deviceRect(f.region, mm).Intersect(r.ctx.ClipBounds())
	r.ctx.PushLayer(vraster.LayerOpts{Bounds: dev, Opacity: float32(g.opacity), Blend: g.blend, Masks: masks})
	toDev := R.Mul(vraster.Translate(x0, y0))
	p := vraster.Paint{Kind: vraster.PaintImage, Opacity: 1, Transform: toDev,
		Image: &vraster.ImagePaint{Img: res, Transform: identity, Spread: vraster.SpreadNone, Smooth: !axis}}
	r.ctx.FillPath(rectPath(vraster.Rect{X1: float64(w), Y1: float64(h)}), toDev, vraster.NonZero, &p, true)
	r.ctx.PopLayer()
	vraster.PutRGBA(res)
}

func rgbaToFbuf(img *image.RGBA) *fbuf {
	b := img.Bounds()
	out := newFbuf(b.Dx(), b.Dy(), false)
	for i := range out.pix {
		out.pix[i] = float32(img.Pix[i]) / 255
	}
	return out
}

func fbufToRGBA(b *fbuf) *image.RGBA {
	img := vraster.GetRGBA(image.Rect(0, 0, b.w, b.h))
	px := img.Pix[:len(b.pix)]
	for i := 0; i < len(b.pix); i += 4 {
		a := clamp01(b.pix[i+3])
		if a == 0 {
			continue // pooled pixels are cleared
		}
		px[i] = uint8(min(clamp01(b.pix[i]), a)*255 + 0.5)
		px[i+1] = uint8(min(clamp01(b.pix[i+1]), a)*255 + 0.5)
		px[i+2] = uint8(min(clamp01(b.pix[i+2]), a)*255 + 0.5)
		px[i+3] = uint8(a*255 + 0.5)
	}
	return img
}

// runFilter runs the steps on the source graphic.
func (r *renderer) runFilter(f *rfilter, src *fbuf, fs *fspace, toBuf affine) *fbuf {
	cur := src
	var temps []*fbuf // converted inputs, freed with the step
	for _, st := range f.steps {
		results := make([]*fbuf, len(st.prims))
		var last *fbuf
		var alphaBuf *fbuf
		alpha := func() *fbuf {
			if alphaBuf != nil {
				return alphaBuf
			}
			a := newFbuf(cur.w, cur.h, false)
			for i := 3; i < len(cur.pix); i += 4 {
				a.pix[i] = cur.pix[i]
			}
			alphaBuf = a
			temps = append(temps, a)
			return a
		}
		for i, p := range st.prims {
			get := func(k int) *fbuf {
				if k >= len(p.in) {
					return newFbuf(cur.w, cur.h, p.linear)
				}
				var in *fbuf
				switch idx := p.in[k]; {
				case idx == inSource:
					in = cur
				case idx == inAlpha:
					in = alpha()
				case idx == inPrevious:
					if last != nil {
						in = last
					} else {
						in = cur
					}
				default:
					in = results[idx]
				}
				conv := in.toSpace(p.linear)
				if conv != in {
					temps = append(temps, conv)
				}
				return conv
			}
			out := r.primitive(p, get, fs, toBuf)
			out.clipTo(fs, p.sub)
			results[i] = out
			last = out
		}
		last.clipTo(fs, st.region)
		next := last.toSpace(false)
		for _, b := range results {
			if b != next {
				b.release()
			}
		}
		for _, b := range temps {
			if b != next {
				b.release()
			}
		}
		temps = temps[:0]
		if cur != src && cur != next {
			cur.release()
		}
		cur = next
	}
	return cur
}

func (r *renderer) primitive(p *fprim, in func(int) *fbuf, fs *fspace, toBuf affine) *fbuf {
	w, h := fs.w, fs.h
	switch p.kind {
	case fEmpty:
		return newFbuf(w, h, p.linear)
	case fPassThrough:
		return in(0).clone()
	case fFlood:
		out := newFbuf(w, h, p.linear)
		c := colorToSpace(p.color, p.linear)
		for i := 0; i < len(out.pix); i += 4 {
			copy(out.pix[i:i+4], c[:])
		}
		return out
	case fOffset:
		return offsetBuf(in(0), p.dx*fs.sx, p.dy*fs.sy)
	case fBlur:
		return blurBuf(in(0), p.sdx*fs.sx, p.sdy*fs.sy, p.edge == "wrap")
	case fMerge:
		out := newFbuf(w, h, p.linear)
		for k := range p.in {
			overBuf(out, in(k))
		}
		return out
	case fBlend:
		a, b := in(0), in(1)
		out := newFbuf(w, h, p.linear)
		for i := 0; i < len(out.pix); i += 4 {
			o := vraster.BlendPixel(p.mode, [4]float32(a.pix[i:i+4]), [4]float32(b.pix[i:i+4]))
			copy(out.pix[i:i+4], o[:])
		}
		return out
	case fComposite:
		return compositeBuf(p, in(0), in(1))
	case fColorMatrix:
		return colorMatrixBuf(in(0), p.matrix)
	case fComponentTransfer:
		return transferBuf(in(0), &p.funcs)
	case fMorphology:
		return morphologyBuf(in(0), int(math.Round(p.rx*fs.sx)), int(math.Round(p.ry*fs.sy)), p.op == "dilate")
	case fTile:
		return tileBuf(in(0), fs, p)
	case fDisplacement:
		return displaceBuf(in(0), in(1), p.scale*fs.sx, p.scale*fs.sy, p.chanX, p.chanY)
	case fConvolve:
		return convolveBuf(in(0), p)
	case fDiffuse, fSpecular:
		return lightingBuf(in(0), p, fs)
	case fDropShadow:
		src := in(0)
		sh := newFbuf(w, h, p.linear)
		c := colorToSpace(p.color, p.linear)
		for i := 0; i < len(src.pix); i += 4 {
			a := src.pix[i+3]
			sh.pix[i], sh.pix[i+1], sh.pix[i+2], sh.pix[i+3] = c[0]*a, c[1]*a, c[2]*a, c[3]*a
		}
		sh = blurBuf(sh, p.sdx*fs.sx, p.sdy*fs.sy, false)
		sh = offsetBuf(sh, p.dx*fs.sx, p.dy*fs.sy)
		overBuf(sh, src)
		return sh
	case fTurbulence:
		return turbulenceBuf(p, fs)
	case fImage:
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		if p.image != nil {
			ctx := vraster.NewContext(img)
			(&renderer{ctx: ctx, rootScale: r.rootScale}).node(p.image, toBuf)
			ctx.Release()
		}
		return rgbaToFbuf(img).toSpace(p.linear)
	}
	return newFbuf(w, h, p.linear)
}

// overBuf composites src over dst in place.
func overBuf(dst, src *fbuf) {
	for i := 0; i < len(dst.pix); i += 4 {
		sa := src.pix[i+3]
		if sa == 0 {
			continue
		}
		k := 1 - sa
		dst.pix[i] = src.pix[i] + dst.pix[i]*k
		dst.pix[i+1] = src.pix[i+1] + dst.pix[i+1]*k
		dst.pix[i+2] = src.pix[i+2] + dst.pix[i+2]*k
		dst.pix[i+3] = sa + dst.pix[i+3]*k
	}
}

func offsetBuf(src *fbuf, dx, dy float64) *fbuf {
	out := newFbuf(src.w, src.h, src.linear)
	ix, iy := int(math.Round(dx)), int(math.Round(dy))
	for y := 0; y < src.h; y++ {
		sy := y - iy
		if sy < 0 || sy >= src.h {
			continue
		}
		for x := 0; x < src.w; x++ {
			sx := x - ix
			if sx < 0 || sx >= src.w {
				continue
			}
			copy(out.pix[4*(y*src.w+x):4*(y*src.w+x)+4], src.pix[4*(sy*src.w+sx):4*(sy*src.w+sx)+4])
		}
	}
	return out
}

// blurBuf is feGaussianBlur: for σ ≥ 2 the spec's three box blurs, below
// a sampled Gaussian kernel.
func blurBuf(src *fbuf, sx, sy float64, wrap bool) *fbuf {
	out := src.clone()
	n := 4 * max(src.w, src.h)
	scratch := getFloats(3 * n)
	defer putFloats(scratch)
	tmp, line, c2 := scratch[:n], scratch[n:2*n], scratch[2*n:]
	if sx > 0 {
		for y := 0; y < src.h; y++ {
			row := out.pix[4*y*src.w : 4*(y+1)*src.w]
			blurLine(row, src.w, 1, sx, tmp, line, wrap)
		}
	}
	if sy > 0 {
		for x := 0; x < src.w; x++ {
			// gather the column
			col := line[:4*src.h]
			for y := 0; y < src.h; y++ {
				copy(col[4*y:4*y+4], out.pix[4*(y*src.w+x):4*(y*src.w+x)+4])
			}
			c2 := c2[:len(col)]
			copy(c2, col)
			blurLine(c2, src.h, 1, sy, tmp, col, wrap)
			for y := 0; y < src.h; y++ {
				copy(out.pix[4*(y*src.w+x):4*(y*src.w+x)+4], c2[4*y:4*y+4])
			}
		}
	}
	return out
}

// blurLine blurs n pixels in place.
func blurLine(px []float32, n, _ int, sigma float64, tmp, scratch []float32, wrap bool) {
	if sigma < 2 {
		r := int(math.Ceil(sigma * 3))
		k := make([]float32, 2*r+1)
		var sum float32
		for i := -r; i <= r; i++ {
			v := float32(math.Exp(-float64(i*i) / (2 * sigma * sigma)))
			k[i+r] = v
			sum += v
		}
		for i := range k {
			k[i] /= sum
		}
		src := tmp[:4*n]
		copy(src, px[:4*n])
		for x := 0; x < n; x++ {
			var acc [4]float32
			for i := -r; i <= r; i++ {
				sx := x + i
				if sx < 0 || sx >= n {
					if !wrap {
						continue
					}
					sx = ((sx % n) + n) % n
				}
				for c := 0; c < 4; c++ {
					acc[c] += src[4*sx+c] * k[i+r]
				}
			}
			copy(px[4*x:4*x+4], acc[:])
		}
		return
	}
	d := int(math.Floor(sigma*3*math.Sqrt(2*math.Pi)/4 + 0.5))
	if d%2 == 1 {
		box(px, n, d, d/2, tmp, wrap)
		box(px, n, d, d/2, tmp, wrap)
		box(px, n, d, d/2, tmp, wrap)
	} else {
		box(px, n, d, d/2, tmp, wrap)
		box(px, n, d, d/2-1, tmp, wrap)
		box(px, n, d+1, d/2, tmp, wrap)
	}
}

// box averages a window of size d, the output pixel at offset off within
// it (from the left).
func box(px []float32, n, d, off int, tmp []float32, wrap bool) {
	src := tmp[:4*n]
	copy(src, px[:4*n])
	if !wrap {
		boxClamped(px[:4*n], src, n, d, off)
		return
	}
	var acc [4]float32
	at := func(i int) []float32 {
		if i < 0 || i >= n {
			if !wrap {
				return nil
			}
			i = ((i % n) + n) % n
		}
		return src[4*i : 4*i+4]
	}
	// window for x covers [x-off, x-off+d)
	for i := -off; i < d-off; i++ {
		if p := at(i); p != nil {
			for c := 0; c < 4; c++ {
				acc[c] += p[c]
			}
		}
	}
	inv := 1 / float32(d)
	for x := 0; x < n; x++ {
		for c := 0; c < 4; c++ {
			px[4*x+c] = acc[c] * inv
		}
		if p := at(x - off); p != nil {
			for c := 0; c < 4; c++ {
				acc[c] -= p[c]
			}
		}
		if p := at(x - off + d); p != nil {
			for c := 0; c < 4; c++ {
				acc[c] += p[c]
			}
		}
	}
}

// boxClamped is box without wrapping: pixels outside the line are 0.
func boxClamped(px, src []float32, n, d, off int) {
	var a0, a1, a2, a3 float32
	for i := max(0, -off); i < min(n, d-off); i++ {
		a0 += src[4*i]
		a1 += src[4*i+1]
		a2 += src[4*i+2]
		a3 += src[4*i+3]
	}
	inv := 1 / float32(d)
	for x := 0; x < n; x++ {
		px[4*x] = a0 * inv
		px[4*x+1] = a1 * inv
		px[4*x+2] = a2 * inv
		px[4*x+3] = a3 * inv
		if i := x - off; i >= 0 && i < n {
			a0 -= src[4*i]
			a1 -= src[4*i+1]
			a2 -= src[4*i+2]
			a3 -= src[4*i+3]
		}
		if i := x - off + d; i >= 0 && i < n {
			a0 += src[4*i]
			a1 += src[4*i+1]
			a2 += src[4*i+2]
			a3 += src[4*i+3]
		}
	}
}

func compositeBuf(p *fprim, a, b *fbuf) *fbuf {
	out := newFbuf(a.w, a.h, a.linear)
	for i := 0; i < len(out.pix); i += 4 {
		as, ab := a.pix[i+3], b.pix[i+3]
		var fa, fb float32
		switch p.op {
		case "in":
			fa, fb = ab, 0
		case "out":
			fa, fb = 1-ab, 0
		case "atop":
			fa, fb = ab, 1-as
		case "xor":
			fa, fb = 1-ab, 1-as
		case "lighter":
			fa, fb = 1, 1
		case "arithmetic":
			k1, k2, k3, k4 := float32(p.k[0]), float32(p.k[1]), float32(p.k[2]), float32(p.k[3])
			var o [4]float32
			for c := 0; c < 4; c++ {
				o[c] = clamp01(k1*a.pix[i+c]*b.pix[i+c] + k2*a.pix[i+c] + k3*b.pix[i+c] + k4)
			}
			for c := 0; c < 3; c++ {
				o[c] = min(o[c], o[3])
			}
			copy(out.pix[i:i+4], o[:])
			continue
		default: // over
			fa, fb = 1, 1-as
		}
		for c := 0; c < 4; c++ {
			out.pix[i+c] = min(1, a.pix[i+c]*fa+b.pix[i+c]*fb)
		}
	}
	return out
}

func colorMatrixBuf(src *fbuf, m []float64) *fbuf {
	out := newFbuf(src.w, src.h, src.linear)
	for i := 0; i < len(src.pix); i += 4 {
		a := src.pix[i+3]
		var c [4]float64
		if a > 0 {
			for k := 0; k < 3; k++ {
				c[k] = float64(src.pix[i+k] / a)
			}
		}
		c[3] = float64(a)
		var o [4]float64
		for row := 0; row < 4; row++ {
			o[row] = m[row*5]*c[0] + m[row*5+1]*c[1] + m[row*5+2]*c[2] + m[row*5+3]*c[3] + m[row*5+4]
		}
		oa := clamp01(float32(o[3]))
		for k := 0; k < 3; k++ {
			out.pix[i+k] = clamp01(float32(o[k])) * oa
		}
		out.pix[i+3] = oa
	}
	return out
}

func (f *transferFn) apply(c float64) float64 {
	switch f.kind {
	case "table":
		n := len(f.table) - 1
		if n == 0 {
			return f.table[0]
		}
		k := int(math.Floor(c * float64(n)))
		if k >= n {
			return f.table[n]
		}
		k = max(k, 0)
		return f.table[k] + (c*float64(n)-float64(k))*(f.table[k+1]-f.table[k])
	case "discrete":
		n := len(f.table)
		k := int(math.Floor(c * float64(n)))
		if k >= n {
			k = n - 1
		}
		return f.table[max(k, 0)]
	case "linear":
		return f.slope*c + f.intercept
	case "gamma":
		return f.amplitude*math.Pow(c, f.exponent) + f.offset
	}
	return c
}

func transferBuf(src *fbuf, fns *[4]transferFn) *fbuf {
	out := newFbuf(src.w, src.h, src.linear)
	for i := 0; i < len(src.pix); i += 4 {
		a := src.pix[i+3]
		var c [4]float64
		if a > 0 {
			for k := 0; k < 3; k++ {
				c[k] = float64(src.pix[i+k] / a)
			}
		}
		c[3] = float64(a)
		for k := 0; k < 4; k++ {
			c[k] = float64(clamp01(float32(fns[k].apply(c[k]))))
		}
		oa := float32(c[3])
		for k := 0; k < 3; k++ {
			out.pix[i+k] = float32(c[k]) * oa
		}
		out.pix[i+3] = oa
	}
	return out
}

// morphologyBuf erodes (min) or dilates (max) over a (2rx+1)×(2ry+1)
// window, separably, outside the image counting as transparent.
func morphologyBuf(src *fbuf, rx, ry int, dilate bool) *fbuf {
	tmp := src.clone()
	n := max(src.w, src.h)
	line := make([]float32, n)
	res := make([]float32, n)
	pre := make([]float32, n+2*max(rx, ry)+2)
	suf := make([]float32, len(pre))
	for y := 0; y < src.h; y++ {
		for c := 0; c < 4; c++ {
			for x := 0; x < src.w; x++ {
				line[x] = tmp.pix[4*(y*src.w+x)+c]
			}
			minMaxWindow(line[:src.w], res[:src.w], rx, dilate, pre, suf)
			for x := 0; x < src.w; x++ {
				tmp.pix[4*(y*src.w+x)+c] = res[x]
			}
		}
	}
	out := tmp.clone()
	for x := 0; x < src.w; x++ {
		for c := 0; c < 4; c++ {
			for y := 0; y < src.h; y++ {
				line[y] = tmp.pix[4*(y*src.w+x)+c]
			}
			minMaxWindow(line[:src.h], res[:src.h], ry, dilate, pre, suf)
			for y := 0; y < src.h; y++ {
				out.pix[4*(y*src.w+x)+c] = res[y]
			}
		}
	}
	return out
}

// minMaxWindow is the van Herk / Gil-Werman sliding min (max) of radius r
// with zero padding: O(n) whatever the radius.
func minMaxWindow(in, out []float32, r int, dilate bool, pre, suf []float32) {
	n := len(in)
	if r >= n {
		r = n // the window covers everything plus padding
	}
	k := 2*r + 1
	m := n + 2*r
	if cap(pre) < m {
		pre, suf = make([]float32, m), make([]float32, m)
	}
	pre, suf = pre[:m], suf[:m]
	at := func(i int) float32 {
		if i < r || i >= r+n {
			return 0
		}
		return in[i-r]
	}
	pick := func(a, b float32) float32 {
		if dilate {
			return max(a, b)
		}
		return min(a, b)
	}
	for i := 0; i < m; i++ {
		if i%k == 0 {
			pre[i] = at(i)
		} else {
			pre[i] = pick(pre[i-1], at(i))
		}
	}
	for i := m - 1; i >= 0; i-- {
		if i == m-1 || (i+1)%k == 0 {
			suf[i] = at(i)
		} else {
			suf[i] = pick(suf[i+1], at(i))
		}
	}
	for x := 0; x < n; x++ {
		// window [x, x+2r] in padded coordinates
		out[x] = pick(suf[x], pre[x+2*r])
	}
}

// tileBuf repeats the input's subregion over the output.
func tileBuf(src *fbuf, fs *fspace, p *fprim) *fbuf {
	out := newFbuf(src.w, src.h, src.linear)
	// the input tile is the input's subregion: what the default subregion
	// of the referenced result was; approximated by its non-empty bounds
	x0, y0, x1, y1 := src.w, src.h, 0, 0
	for y := 0; y < src.h; y++ {
		for x := 0; x < src.w; x++ {
			if src.pix[4*(y*src.w+x)+3] > 0 {
				x0, y0 = min(x0, x), min(y0, y)
				x1, y1 = max(x1, x+1), max(y1, y+1)
			}
		}
	}
	if p.tileSrc != nil {
		x0, y0, x1, y1 = fs.toPx(*p.tileSrc)
	}
	tw, th := x1-x0, y1-y0
	if tw <= 0 || th <= 0 {
		return out
	}
	for y := 0; y < src.h; y++ {
		sy := y0 + ((y-y0)%th+th)%th
		for x := 0; x < src.w; x++ {
			sx := x0 + ((x-x0)%tw+tw)%tw
			copy(out.pix[4*(y*src.w+x):4*(y*src.w+x)+4], src.pix[4*(sy*src.w+sx):4*(sy*src.w+sx)+4])
		}
	}
	return out
}

func displaceBuf(src, mp *fbuf, scx, scy float64, cx, cy int) *fbuf {
	out := newFbuf(src.w, src.h, src.linear)
	for y := 0; y < src.h; y++ {
		for x := 0; x < src.w; x++ {
			i := 4 * (y*src.w + x)
			a := mp.pix[i+3]
			ch := func(c int) float64 {
				if c == 3 {
					return float64(a)
				}
				if a <= 0 {
					return 0
				}
				return float64(mp.pix[i+c] / a)
			}
			sx := int(math.Floor(float64(x) + 0.5 + scx*(ch(cx)-0.5)))
			sy := int(math.Floor(float64(y) + 0.5 + scy*(ch(cy)-0.5)))
			if sx < 0 || sy < 0 || sx >= src.w || sy >= src.h {
				continue
			}
			copy(out.pix[i:i+4], src.pix[4*(sy*src.w+sx):4*(sy*src.w+sx)+4])
		}
	}
	return out
}

func convolveBuf(src *fbuf, p *fprim) *fbuf {
	out := newFbuf(src.w, src.h, src.linear)
	ox, oy := p.order[0], p.order[1]
	tx, ty := p.target[0], p.target[1]
	sample := func(x, y int) []float32 {
		if x < 0 || y < 0 || x >= src.w || y >= src.h {
			switch p.edge {
			case "wrap":
				x, y = ((x%src.w)+src.w)%src.w, ((y%src.h)+src.h)%src.h
			case "none":
				return nil
			default: // duplicate
				x, y = min(max(x, 0), src.w-1), min(max(y, 0), src.h-1)
			}
		}
		return src.pix[4*(y*src.w+x) : 4*(y*src.w+x)+4]
	}
	div := float32(p.divisor)
	bias := float32(p.bias)
	for y := 0; y < src.h; y++ {
		for x := 0; x < src.w; x++ {
			var acc [4]float32
			for i := 0; i < oy; i++ {
				for j := 0; j < ox; j++ {
					s := sample(x-tx+j, y-ty+i)
					if s == nil {
						continue
					}
					k := float32(p.matrix[(oy-1-i)*ox+(ox-1-j)])
					if p.preserveA {
						a := s[3]
						if a > 0 {
							for c := 0; c < 3; c++ {
								acc[c] += s[c] / a * k
							}
						}
					} else {
						for c := 0; c < 4; c++ {
							acc[c] += s[c] * k
						}
					}
				}
			}
			i := 4 * (y*src.w + x)
			if p.preserveA {
				a := src.pix[i+3]
				for c := 0; c < 3; c++ {
					out.pix[i+c] = clamp01(acc[c]/div+bias) * a
				}
				out.pix[i+3] = a
			} else {
				oa := clamp01(acc[3]/div + bias)
				for c := 0; c < 3; c++ {
					out.pix[i+c] = min(clamp01(acc[c]/div+bias*oa), oa)
				}
				out.pix[i+3] = oa
			}
		}
	}
	return out
}

// lightingBuf is feDiffuseLighting / feSpecularLighting (Filter Effects 1
// § 9.13, 9.20): normals from the alpha surface by the Sobel kernels.
func lightingBuf(src *fbuf, p *fprim, fs *fspace) *fbuf {
	w, h := src.w, src.h
	out := newFbuf(w, h, p.linear)
	alpha := func(x, y int) float64 {
		x, y = min(max(x, 0), w-1), min(max(y, 0), h-1)
		return float64(src.pix[4*(y*w+x)+3])
	}
	ss := p.surface
	lc := colorToSpace(vraster.Color{R: p.lightColor.R, G: p.lightColor.G, B: p.lightColor.B, A: 1}, p.linear)
	l := p.light
	zScale := math.Sqrt(fs.sx * fs.sy)
	lx, ly, lz := l.x*fs.sx+fs.ox, l.y*fs.sy+fs.oy, l.z*zScale
	px, py, pz := l.px*fs.sx+fs.ox, l.py*fs.sy+fs.oy, l.pz*zScale
	var S [3]float64
	if l.kind == "spot" {
		S = norm3(px-lx, py-ly, pz-lz)
	}
	// Skia's spot light: a cone edge anti-aliased over 0.016 of cosine
	cosCone := math.Cos(l.cone * math.Pi / 180)
	const coneAA = 0.016
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Sobel (the interior kernels; edges clamp)
			nx := -ss / 4 * ((alpha(x+1, y-1) + 2*alpha(x+1, y) + alpha(x+1, y+1)) - (alpha(x-1, y-1) + 2*alpha(x-1, y) + alpha(x-1, y+1)))
			ny := -ss / 4 * ((alpha(x-1, y+1) + 2*alpha(x, y+1) + alpha(x+1, y+1)) - (alpha(x-1, y-1) + 2*alpha(x, y-1) + alpha(x+1, y-1)))
			N := norm3(nx, ny, 1)
			var L [3]float64
			col := [3]float64{float64(lc[0]), float64(lc[1]), float64(lc[2])}
			switch l.kind {
			case "distant":
				az, el := l.azimuth*math.Pi/180, l.elev*math.Pi/180
				L = [3]float64{math.Cos(az) * math.Cos(el), math.Sin(az) * math.Cos(el), math.Sin(el)}
			default:
				z := ss * alpha(x, y)
				L = norm3(lx-float64(x), ly-float64(y), lz-z)
				if l.kind == "spot" {
					minusLS := -(L[0]*S[0] + L[1]*S[1] + L[2]*S[2])
					if minusLS <= 0 || (l.hasCone && minusLS < cosCone) {
						col = [3]float64{}
					} else {
						f := math.Pow(minusLS, l.spotExp)
						if l.hasCone && minusLS < cosCone+coneAA {
							f *= (minusLS - cosCone) / coneAA
						}
						for c := range col {
							col[c] *= f
						}
					}
				}
			}
			i := 4 * (y*w + x)
			if p.kind == fDiffuse {
				d := p.constant * (N[0]*L[0] + N[1]*L[1] + N[2]*L[2])
				d = math.Max(0, d)
				for c := 0; c < 3; c++ {
					out.pix[i+c] = clamp01(float32(d * col[c]))
				}
				out.pix[i+3] = 1
			} else {
				H := norm3(L[0], L[1], L[2]+1)
				d := N[0]*H[0] + N[1]*H[1] + N[2]*H[2]
				s := p.constant * math.Pow(math.Max(0, d), p.exponent)
				var o [3]float32
				for c := 0; c < 3; c++ {
					o[c] = clamp01(float32(s * col[c]))
				}
				// alpha is the largest channel; the colors, all at most
				// that, are taken as premultiplied (as Skia does)
				a := max(o[0], o[1], o[2])
				copy(out.pix[i:i+3], o[:])
				out.pix[i+3] = a
			}
		}
	}
	return out
}

func norm3(x, y, z float64) [3]float64 {
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 {
		return [3]float64{}
	}
	return [3]float64{x / l, y / l, z / l}
}
