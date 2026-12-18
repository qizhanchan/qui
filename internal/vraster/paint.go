package vraster

import (
	"image"
	"math"
	"sync"
)

// Color is a straight (not premultiplied) sRGB color, components in [0,1].
type Color struct{ R, G, B, A float32 }

// premul8 is c premultiplied and scaled by opacity, as 8-bit RGBA.
func (c Color) premul8(opacity float32) [4]uint8 {
	a := clamp01(c.A * opacity)
	return [4]uint8{to8(clamp01(c.R) * a), to8(clamp01(c.G) * a), to8(clamp01(c.B) * a), to8(a)}
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func to8(v float32) uint8 { return uint8(v*255 + 0.5) }

// PaintKind selects what a Paint fills with.
type PaintKind uint8

const (
	PaintSolid PaintKind = iota
	PaintLinear
	PaintRadial
	PaintImage
)

// Spread is what a gradient (or an image) does past its ends.
type Spread uint8

const (
	SpreadPad Spread = iota
	SpreadReflect
	SpreadRepeat
	// SpreadNone leaves an image transparent outside itself.
	SpreadNone
)

// Stop is a gradient color stop.
type Stop struct {
	Offset float64
	Color  Color
}

// Gradient is a linear gradient from P0 to P1, or a two-point conical
// gradient from the circle (P0, R0) to the circle (P1, R1) (SVG 2's focal
// circle → end circle), in gradient space; Transform maps gradient space
// to paint space. Colors interpolate in straight sRGB. A Gradient is
// immutable once used and may be shared between paints and goroutines.
type Gradient struct {
	P0, P1    Point
	R0, R1    float64
	Stops     []Stop
	Spread    Spread
	Transform Affine

	lutOnce sync.Once
	lut     *[256][4]uint8
}

// ImagePaint samples a premultiplied image; Transform maps image pixel
// space to paint space.
type ImagePaint struct {
	Img       *image.RGBA
	Transform Affine
	Spread    Spread
	Smooth    bool
}

// Paint is what FillPath fills with, times Opacity. Transform maps paint
// space (where gradients and images are placed) to device space; the zero
// value is the identity.
type Paint struct {
	Kind      PaintKind
	Color     Color
	Opacity   float32
	Gradient  *Gradient
	Image     *ImagePaint
	Transform Affine
}

func (p *Paint) toDevice() Affine {
	if p.Transform == (Affine{}) {
		return Identity
	}
	return p.Transform
}

// Solid is an opaque-opacity paint of color c.
func Solid(c Color) Paint { return Paint{Kind: PaintSolid, Color: c, Opacity: 1} }

// shader shades device pixel rows.
type shader struct {
	kind  PaintKind
	solid [4]uint8
	op    float32
	g     *Gradient
	inv   Affine
	img   *ImagePaint
	ok    bool
	// radial constants
	cd     Point
	dr, a  float64
	linLen float64
}

func newShader(p *Paint) shader {
	s := shader{kind: p.Kind, op: clamp01(p.Opacity)}
	switch p.Kind {
	case PaintSolid:
		s.solid = p.Color.premul8(s.op)
		s.ok = s.solid[3] > 0
	case PaintLinear, PaintRadial:
		g := p.Gradient
		if g == nil || len(g.Stops) == 0 {
			return s
		}
		inv, ok := p.toDevice().Mul(g.Transform).Invert()
		if !ok {
			return s
		}
		s.g, s.inv, s.ok = g, inv, true
		g.buildLUT()
		if p.Kind == PaintLinear {
			d := g.P1.Sub(g.P0)
			s.linLen = d.Dot(d)
			if s.linLen == 0 {
				s.ok = false
			}
		} else {
			s.cd = g.P1.Sub(g.P0)
			s.dr = g.R1 - g.R0
			s.a = s.cd.Dot(s.cd) - s.dr*s.dr
		}
	case PaintImage:
		ip := p.Image
		if ip == nil || ip.Img == nil || ip.Img.Bounds().Empty() {
			return s
		}
		inv, ok := p.toDevice().Mul(ip.Transform).Invert()
		if !ok {
			return s
		}
		s.img, s.inv, s.ok = ip, inv, true
	}
	return s
}

// opaqueSolid reports a solid paint at full alpha.
func (s *shader) opaqueSolid() bool { return s.kind == PaintSolid && s.solid[3] == 255 }

// row fills out (4 bytes per pixel) with the premultiplied paint at the
// centers of pixels x0..x0+n-1 of row y.
func (s *shader) row(x0, y, n int, out []uint8) {
	switch s.kind {
	case PaintSolid:
		c := s.solid
		for i := 0; i < n; i++ {
			copy(out[4*i:4*i+4], c[:])
		}
	case PaintLinear, PaintRadial:
		s.gradientRow(x0, y, n, out)
	case PaintImage:
		s.imageRow(x0, y, n, out)
	}
}

func (s *shader) gradientRow(x0, y, n int, out []uint8) {
	g := s.g
	p := s.inv.Apply(Point{float64(x0) + 0.5, float64(y) + 0.5})
	dx := Point{s.inv.A, s.inv.B}
	opScale := uint32(s.op*256 + 0.5)
	for i := 0; i < n; i++ {
		var t float64
		ok := true
		if s.kind == PaintLinear {
			d := g.P1.Sub(g.P0)
			t = p.Sub(g.P0).Dot(d) / s.linLen
		} else {
			t, ok = s.conicalT(p)
		}
		o := out[4*i : 4*i+4]
		if !ok {
			o[0], o[1], o[2], o[3] = 0, 0, 0, 0
		} else {
			c := g.lut[lutIndex(spreadT(t, g.Spread))]
			if opScale >= 256 {
				copy(o, c[:])
			} else {
				o[0], o[1], o[2], o[3] = uint8(uint32(c[0])*opScale>>8), uint8(uint32(c[1])*opScale>>8), uint8(uint32(c[2])*opScale>>8), uint8(uint32(c[3])*opScale>>8)
			}
		}
		p = p.Add(dx)
	}
}

// conicalT solves |p − c(t)| = r(t) for the largest t with r(t) ≥ 0,
// c(t) = P0 + t·(P1−P0), r(t) = R0 + t·(R1−R0).
func (s *shader) conicalT(p Point) (float64, bool) {
	g := s.g
	pd := p.Sub(g.P0)
	if s.cd == (Point{}) && s.dr == 0 {
		// two identical circles: the start color inside, the end outside
		if pd.Len() <= g.R0 {
			return 0, true
		}
		return 1, true
	}
	b := pd.Dot(s.cd) + g.R0*s.dr
	c := pd.Dot(pd) - g.R0*g.R0
	if math.Abs(s.a) < 1e-9 {
		if b == 0 {
			return 0, false
		}
		t := c / (2 * b)
		if g.R0+t*s.dr < 0 {
			return 0, false
		}
		return t, true
	}
	disc := b*b - s.a*c
	if disc < 0 {
		return 0, false
	}
	sq := math.Sqrt(disc)
	t1, t2 := (b+sq)/s.a, (b-sq)/s.a
	if t1 < t2 {
		t1, t2 = t2, t1
	}
	if g.R0+t1*s.dr >= 0 {
		return t1, true
	}
	if g.R0+t2*s.dr >= 0 {
		return t2, true
	}
	return 0, false
}

func spreadT(t float64, sp Spread) float64 {
	switch sp {
	case SpreadRepeat:
		t -= math.Floor(t)
	case SpreadReflect:
		t = math.Mod(math.Abs(t), 2)
		if t > 1 {
			t = 2 - t
		}
	}
	if t < 0 {
		return 0
	}
	if t > 1 {
		return 1
	}
	return t
}

func lutIndex(t float64) int { return int(t*255 + 0.5) }

// buildLUT samples the stops into 256 premultiplied colors.
func (g *Gradient) buildLUT() { g.lutOnce.Do(g.fillLUT) }

func (g *Gradient) fillLUT() {
	var lut [256][4]uint8
	stops := g.Stops
	for i := range lut {
		t := float64(i) / 255
		var c Color
		switch {
		case t <= stops[0].Offset:
			c = stops[0].Color
		case t >= stops[len(stops)-1].Offset:
			c = stops[len(stops)-1].Color
		default:
			for k := 1; k < len(stops); k++ {
				if t <= stops[k].Offset {
					a, b := stops[k-1], stops[k]
					f := float32(0)
					if b.Offset > a.Offset {
						f = float32((t - a.Offset) / (b.Offset - a.Offset))
					}
					c = Color{a.Color.R + (b.Color.R-a.Color.R)*f, a.Color.G + (b.Color.G-a.Color.G)*f,
						a.Color.B + (b.Color.B-a.Color.B)*f, a.Color.A + (b.Color.A-a.Color.A)*f}
					break
				}
			}
		}
		lut[i] = c.premul8(1)
	}
	g.lut = &lut
}

func (s *shader) imageRow(x0, y, n int, out []uint8) {
	ip := s.img
	src := ip.Img
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	p := s.inv.Apply(Point{float64(x0) + 0.5, float64(y) + 0.5})
	dx := Point{s.inv.A, s.inv.B}
	opScale := uint32(s.op*256 + 0.5)
	for i := 0; i < n; i++ {
		o := out[4*i : 4*i+4]
		var c [4]uint32
		if ip.Smooth {
			c = sampleBilinear(src, w, h, p.X-0.5, p.Y-0.5, ip.Spread)
		} else {
			c = sampleNearest(src, w, h, p.X, p.Y, ip.Spread)
		}
		if opScale < 256 {
			for k := range c {
				c[k] = c[k] * opScale >> 8
			}
		}
		o[0], o[1], o[2], o[3] = uint8(c[0]), uint8(c[1]), uint8(c[2]), uint8(c[3])
		p = p.Add(dx)
	}
}

// wrap maps an integer texel coordinate by the spread; ok false means
// transparent.
func wrap(i, n int, sp Spread) (int, bool) {
	switch sp {
	case SpreadRepeat:
		i %= n
		if i < 0 {
			i += n
		}
	case SpreadReflect:
		p := 2 * n
		i %= p
		if i < 0 {
			i += p
		}
		if i >= n {
			i = p - 1 - i
		}
	case SpreadNone:
		if i < 0 || i >= n {
			return 0, false
		}
	default:
		if i < 0 {
			i = 0
		} else if i >= n {
			i = n - 1
		}
	}
	return i, true
}

func texel(src *image.RGBA, x, y int) [4]uint32 {
	o := y*src.Stride + x*4 // x, y relative to Bounds().Min
	p := src.Pix[o : o+4 : o+4]
	return [4]uint32{uint32(p[0]), uint32(p[1]), uint32(p[2]), uint32(p[3])}
}

func sampleNearest(src *image.RGBA, w, h int, x, y float64, sp Spread) [4]uint32 {
	ix, okx := wrap(int(math.Floor(x)), w, sp)
	iy, oky := wrap(int(math.Floor(y)), h, sp)
	if !okx || !oky {
		return [4]uint32{}
	}
	return texel(src, ix, iy)
}

func sampleBilinear(src *image.RGBA, w, h int, x, y float64, sp Spread) [4]uint32 {
	fx, fy := math.Floor(x), math.Floor(y)
	wx, wy := uint32((x-fx)*256), uint32((y-fy)*256)
	x0, y0 := int(fx), int(fy)
	var acc [4]uint32
	for k := 0; k < 4; k++ {
		xi, yi := x0+(k&1), y0+(k>>1)
		ix, okx := wrap(xi, w, sp)
		iy, oky := wrap(yi, h, sp)
		if !okx || !oky {
			continue
		}
		wgt := (map01(k&1, wx)) * (map01(k>>1, wy))
		t := texel(src, ix, iy)
		for c := range acc {
			acc[c] += t[c] * wgt
		}
	}
	for c := range acc {
		acc[c] = (acc[c] + 1<<15) >> 16
	}
	return acc
}

func map01(bit int, w uint32) uint32 {
	if bit == 1 {
		return w
	}
	return 256 - w
}
