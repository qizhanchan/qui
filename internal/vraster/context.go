package vraster

import (
	"image"
	"math"
)

// MaskKind is how a mask layer's content becomes coverage.
type MaskKind uint8

const (
	// MaskAlpha takes the content's alpha (a clip path drawn in white).
	MaskAlpha MaskKind = iota
	// MaskLuminance takes the luminance of the content's sRGB color times
	// its alpha (an SVG <mask> with mask-type: luminance).
	MaskLuminance
)

// Mask is coverage in device space; pixels outside A's bounds are 0.
type Mask struct{ A *image.Alpha }

// LayerOpts describes a compositing layer: what is drawn between
// PushLayer and PopLayer is composited back with Opacity and Blend,
// multiplied by every Mask (clip paths, masks).
type LayerOpts struct {
	Bounds  image.Rectangle // device space; intersected with the current clip
	Opacity float32
	Blend   BlendMode
	Masks   []*Mask
}

type layer struct {
	img     *image.RGBA
	opts    LayerOpts
	clip    image.Rectangle // current clip rectangle inside the layer
	clips   []image.Rectangle
	isMask  bool
	discard bool
}

// Context draws into an *image.RGBA (premultiplied) through a layer
// stack. Its operations are the ones a GPU scene encodes.
type Context struct {
	stack []*layer
	z     *Rasterizer
	cov   Coverage
	row   []uint8
}

// NewContext draws onto dst (its pixels are kept and drawn over).
func NewContext(dst *image.RGBA) *Context {
	return &Context{stack: []*layer{{img: dst, clip: dst.Bounds(), opts: LayerOpts{Opacity: 1}}}, z: GetRasterizer()}
}

// Release returns pooled buffers; the Context must not be used after.
func (c *Context) Release() {
	if c.z != nil {
		PutRasterizer(c.z)
		c.z = nil
	}
}

func (c *Context) top() *layer { return c.stack[len(c.stack)-1] }

// ClipBounds is the current clip rectangle in device space.
func (c *Context) ClipBounds() image.Rectangle { return c.top().clip }

// Target is the current layer's pixels (for filters, which work on a
// whole layer before it is composited).
func (c *Context) Target() *image.RGBA { return c.top().img }

// PushClipRect narrows the clip to r (device pixels) until PopClipRect.
func (c *Context) PushClipRect(r image.Rectangle) {
	l := c.top()
	l.clips = append(l.clips, l.clip)
	l.clip = l.clip.Intersect(r)
}

// PopClipRect undoes the last PushClipRect.
func (c *Context) PopClipRect() {
	l := c.top()
	if n := len(l.clips); n > 0 {
		l.clip = l.clips[n-1]
		l.clips = l.clips[:n-1]
	}
}

// PushLayer starts a layer.
func (c *Context) PushLayer(o LayerOpts) {
	b := o.Bounds.Intersect(c.top().clip)
	for _, m := range o.Masks {
		if m == nil || m.A == nil {
			b = image.Rectangle{}
			continue
		}
		b = b.Intersect(m.A.Bounds())
	}
	l := &layer{opts: o, clip: b}
	if b.Empty() {
		l.discard = true
		l.img = &image.RGBA{}
	} else {
		l.img = getRGBA(b)
	}
	c.stack = append(c.stack, l)
}

// PopLayer composites the top layer into the one below.
func (c *Context) PopLayer() {
	l := c.top()
	c.stack = c.stack[:len(c.stack)-1]
	if l.isMask {
		panic("vraster: PopLayer on a mask layer (use EndMask)")
	}
	if !l.discard {
		c.composite(l)
	}
	putRGBA(l.img)
}

// BeginMask starts a layer whose content becomes a Mask (EndMask).
func (c *Context) BeginMask(bounds image.Rectangle) {
	c.PushLayer(LayerOpts{Bounds: bounds, Opacity: 1})
	c.top().isMask = true
}

// EndMask ends the BeginMask layer and returns its coverage.
func (c *Context) EndMask(kind MaskKind) *Mask {
	l := c.top()
	c.stack = c.stack[:len(c.stack)-1]
	b := l.img.Bounds()
	a := GetAlpha(b)
	if !l.discard {
		src := l.img
		for y := b.Min.Y; y < b.Max.Y; y++ {
			so := (y-b.Min.Y)*src.Stride - 0
			do := (y - b.Min.Y) * a.Stride
			for x := 0; x < b.Dx(); x++ {
				p := src.Pix[so+4*x : so+4*x+4]
				if kind == MaskAlpha {
					a.Pix[do+x] = p[3]
				} else {
					// premultiplied components already carry alpha
					v := 0.2125*float32(p[0]) + 0.7154*float32(p[1]) + 0.0721*float32(p[2])
					a.Pix[do+x] = uint8(min(255, v+0.5))
				}
			}
		}
	}
	putRGBA(l.img)
	return &Mask{A: a}
}

// IntersectMasks multiplies masks into one (nil inputs are skipped).
func IntersectMasks(ms ...*Mask) *Mask {
	var out *Mask
	for _, m := range ms {
		if m == nil {
			continue
		}
		if out == nil {
			cp := GetAlpha(m.A.Bounds())
			copy(cp.Pix, m.A.Pix)
			out = &Mask{A: cp}
			continue
		}
		b := out.A.Bounds().Intersect(m.A.Bounds())
		n := GetAlpha(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				n.Pix[n.PixOffset(x, y)] = mul8(out.A.Pix[out.A.PixOffset(x, y)], m.A.Pix[m.A.PixOffset(x, y)])
			}
		}
		out.Release()
		out = &Mask{A: n}
	}
	return out
}

func mul8(a, b uint8) uint8 {
	t := uint32(a)*uint32(b) + 128
	return uint8((t + t>>8) >> 8)
}

// FillPath fills path (mapped by m) with paint on the current layer.
func (c *Context) FillPath(path *Path, m Affine, rule FillRule, paint *Paint, aa bool) {
	l := c.top()
	if l.discard || l.clip.Empty() {
		return
	}
	c.z.Fill(&c.cov, path, m, rule, l.clip, aa)
	c.FillCoverage(&c.cov, paint)
}

// FillPolylines fills device-space polygons with paint.
func (c *Context) FillPolylines(polys []Polyline, rule FillRule, paint *Paint, aa bool) {
	l := c.top()
	if l.discard || l.clip.Empty() {
		return
	}
	c.z.FillPolylines(&c.cov, polys, rule, l.clip, aa)
	c.FillCoverage(&c.cov, paint)
}

// FillCoverage paints coverage produced by a Rasterizer.
func (c *Context) FillCoverage(cov *Coverage, paint *Paint) {
	l := c.top()
	if l.discard || cov.Empty() {
		return
	}
	sh := newShader(paint)
	if !sh.ok {
		return
	}
	dst := l.img
	db := dst.Bounds()
	cov.ForEachRow(func(x0, y, n int, cv []uint8) {
		// Rows come from the clip at rasterization time, which lies in the
		// layer; guard anyway.
		if y < db.Min.Y || y >= db.Max.Y {
			return
		}
		lo, hi := max(x0, db.Min.X), min(x0+n, db.Max.X)
		if lo >= hi {
			return
		}
		if cv != nil {
			cv = cv[lo-x0 : hi-x0]
		}
		n = hi - lo
		off := dst.PixOffset(lo, y)
		px := dst.Pix[off : off+4*n]
		if sh.opaqueSolid() && cv == nil {
			col := sh.solid
			for i := 0; i < n; i++ {
				copy(px[4*i:4*i+4], col[:])
			}
			return
		}
		if cap(c.row) < 4*n {
			c.row = make([]uint8, 4*n)
		}
		src := c.row[:4*n]
		sh.row(lo, y, n, src)
		srcOverRow(px, src, cv)
	})
}

// srcOverRow composites premultiplied src (times coverage cv, nil = full)
// over dst.
func srcOverRow(dst, src, cv []uint8) {
	n := len(dst) / 4
	for i := 0; i < n; i++ {
		s := src[4*i : 4*i+4 : 4*i+4]
		sa := uint32(s[3])
		var k uint32 = 255
		if cv != nil {
			k = uint32(cv[i])
			if k == 0 {
				continue
			}
		}
		if sa == 0 {
			continue
		}
		d := dst[4*i : 4*i+4 : 4*i+4]
		if k == 255 {
			if sa == 255 {
				copy(d, s)
				continue
			}
			inv := 255 - sa
			d[0] = uint8(uint32(s[0]) + div255(uint32(d[0])*inv))
			d[1] = uint8(uint32(s[1]) + div255(uint32(d[1])*inv))
			d[2] = uint8(uint32(s[2]) + div255(uint32(d[2])*inv))
			d[3] = uint8(sa + div255(uint32(d[3])*inv))
			continue
		}
		r, g, b, a := div255(uint32(s[0])*k), div255(uint32(s[1])*k), div255(uint32(s[2])*k), div255(sa*k)
		inv := 255 - a
		d[0] = uint8(r + div255(uint32(d[0])*inv))
		d[1] = uint8(g + div255(uint32(d[1])*inv))
		d[2] = uint8(b + div255(uint32(d[2])*inv))
		d[3] = uint8(a + div255(uint32(d[3])*inv))
	}
}

func div255(v uint32) uint32 { v += 128; return (v + v>>8) >> 8 }

// composite draws layer l onto the layer below.
func (c *Context) composite(l *layer) {
	parent := c.top()
	src := l.img
	b := src.Bounds().Intersect(parent.clip)
	if b.Empty() {
		return
	}
	op := uint32(clamp01(l.opts.Opacity)*255 + 0.5)
	if op == 0 {
		return
	}
	dst := parent.img
	mrow := GetBytes(b.Dx())
	defer PutBytes(mrow)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for i := range mrow {
			mrow[i] = uint8(op)
		}
		for _, m := range l.opts.Masks {
			mo := m.A.PixOffset(b.Min.X, y)
			mp := m.A.Pix[mo : mo+b.Dx()]
			for i := range mrow {
				mrow[i] = mul8(mrow[i], mp[i])
			}
		}
		so := src.PixOffset(b.Min.X, y)
		do := dst.PixOffset(b.Min.X, y)
		sp := src.Pix[so : so+4*b.Dx()]
		dp := dst.Pix[do : do+4*b.Dx()]
		if l.opts.Blend == BlendNormal {
			srcOverRow(dp, sp, mrow)
			continue
		}
		for i := 0; i < b.Dx(); i++ {
			k := float32(mrow[i]) / 255
			s := [4]float32{float32(sp[4*i]) / 255 * k, float32(sp[4*i+1]) / 255 * k, float32(sp[4*i+2]) / 255 * k, float32(sp[4*i+3]) / 255 * k}
			if s[3] == 0 {
				continue
			}
			d := [4]float32{float32(dp[4*i]) / 255, float32(dp[4*i+1]) / 255, float32(dp[4*i+2]) / 255, float32(dp[4*i+3]) / 255}
			o := blendPixel(l.opts.Blend, s, d)
			for ch := 0; ch < 4; ch++ {
				dp[4*i+ch] = uint8(math.Round(float64(clamp01(o[ch]) * 255)))
			}
		}
	}
}

func getRGBA(b image.Rectangle) *image.RGBA { return GetRGBA(b) }

func putRGBA(img *image.RGBA) { PutRGBA(img) }
