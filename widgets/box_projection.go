package widgets

import (
	"image"
	"math"

	. "github.com/qizhanchan/qui"
)

// 3D transforms under perspective (css-transforms-2). A box whose own
// transform is three-dimensional (BoxTransform.Resolve3D) inside a parent
// with `perspective` paints through a projection: the plane it lies in
// maps to the screen by a homography, not an affine matrix. The box's
// subtree is drawn flat into a bitmap and that bitmap is sampled through
// the inverse homography — what a compositor does with a 3D layer.
// Without perspective a 3D transform flattens to its affine part (the
// orthographic projection), which the 2D path already draws.

// Mat4 is a 4×4 matrix in CSS matrix3d() order: column-major, m[c*4+r].
type Mat4 [16]float64

// IdentityMat4 is the identity transform.
func IdentityMat4() Mat4 { return Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} }

// Mul returns a·b: b applied to a point first.
func (a Mat4) Mul(b Mat4) Mat4 {
	var o Mat4
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			var s float64
			for k := 0; k < 4; k++ {
				s += a[k*4+r] * b[c*4+k]
			}
			o[c*4+r] = s
		}
	}
	return o
}

func translate4(x, y float64) Mat4 {
	m := IdentityMat4()
	m[12], m[13] = x, y
	return m
}

// Homography maps a plane point (x, y, 1) to homogeneous (X, Y, W),
// row-major.
type Homography [9]float64

// Apply maps p; false when the point lands behind the viewer (W ≤ 0).
func (h Homography) Apply(p Point) (Point, bool) {
	x, y := float64(p.X), float64(p.Y)
	w := h[6]*x + h[7]*y + h[8]
	if w <= 1e-9 {
		return Point{}, false
	}
	return Point{X: float32((h[0]*x + h[1]*y + h[2]) / w), Y: float32((h[3]*x + h[4]*y + h[5]) / w)}, true
}

// Affine reports a homography without a projective part.
func (h Homography) Affine() bool {
	return math.Abs(h[6]) < 1e-9 && math.Abs(h[7]) < 1e-9 && math.Abs(h[8]-1) < 1e-9
}

// Invert returns the inverse homography.
func (h Homography) Invert() (Homography, bool) {
	a, b, c, d, e, f, g, k, l := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], h[8]
	A := e*l - f*k
	B := -(d*l - f*g)
	C := d*k - e*g
	det := a*A + b*B + c*C
	if math.Abs(det) < 1e-12 {
		return Homography{}, false
	}
	inv := Homography{
		A, -(b*l - c*k), b*f - c*e,
		B, a*l - c*g, -(a*f - c*d),
		C, -(a*k - b*g), a*e - b*d,
	}
	for i := range inv {
		inv[i] /= det
	}
	return inv, true
}

// planeHomography is the map of the z = 0 plane under m.
func planeHomography(m Mat4) Homography {
	return Homography{
		m[0], m[4], m[12],
		m[1], m[5], m[13],
		m[3], m[7], m[15],
	}
}

// perspective is the box's `perspective` for its children: the distance
// and the perspective-origin, in the coordinate space of the box's bounds.
func (b *Box) perspective() (d float32, origin Point, ok bool) {
	if b.Perspective <= 0 {
		return 0, Point{}, false
	}
	bounds := b.Bounds()
	ox, oy := float32(0.5), float32(0.5)
	var px, py float32
	if b.HasPerspectiveOrigin {
		ox, oy, px, py = b.PerspectiveOX, b.PerspectiveOY, b.PerspectiveOXPx, b.PerspectiveOYPx
	}
	return b.Perspective, Point{X: bounds.X + ox*bounds.W + px, Y: bounds.Y + oy*bounds.H + py}, true
}

type perspectiveHost interface {
	perspective() (float32, Point, bool)
}

// projection is the homography the box paints through: its 3D transform
// about its transform-origin, under its parent's perspective. ok is false
// when the box draws with an affine transform (no 3D transform, or no
// perspective making it projective).
func (b *Box) projection() (Homography, bool) {
	t := b.Transform
	if t == nil || t.Resolve3D == nil {
		return Homography{}, false
	}
	bounds := b.Bounds()
	ox, oy := float32(0.5), float32(0.5)
	var oxPx, oyPx float32
	if t.HasOrigin {
		ox, oy, oxPx, oyPx = t.OX, t.OY, t.OXPx, t.OYPx
	}
	cx := float64(bounds.X + ox*bounds.W + oxPx)
	cy := float64(bounds.Y + oy*bounds.H + oyPx)
	m := translate4(cx, cy).Mul(t.Resolve3D(bounds.W, bounds.H)).Mul(translate4(-cx, -cy))
	// The parent's perspective (a transform list's own perspective() is
	// already in Resolve3D).
	if host, _ := b.Parent().(perspectiveHost); host != nil {
		if d, po, ok := host.perspective(); ok {
			p := IdentityMat4()
			p[11] = -1 / math.Max(float64(d), 1)
			m = translate4(float64(po.X), float64(po.Y)).Mul(p).Mul(translate4(-float64(po.X), -float64(po.Y))).Mul(m)
		}
	}
	h := planeHomography(m)
	if h.Affine() {
		return Homography{}, false
	}
	return h, true
}

// projectedBounds is the bounding box of r under h; false when part of it
// falls behind the viewer.
func projectedBounds(h Homography, r Rect) (Rect, bool) {
	x0, y0 := float32(math.Inf(1)), float32(math.Inf(1))
	x1, y1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, p := range []Point{{X: r.X, Y: r.Y}, {X: r.X + r.W, Y: r.Y}, {X: r.X + r.W, Y: r.Y + r.H}, {X: r.X, Y: r.Y + r.H}} {
		q, ok := h.Apply(p)
		if !ok {
			return Rect{}, false
		}
		x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
	}
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

// maxProjectedSide bounds the flat bitmap a projected box is drawn into.
const maxProjectedSide = 2048

// drawProjected paints the box flat into a bitmap at the canvas's device
// scale, then fills its projected quad with that bitmap sampled through
// the inverse homography.
func (b *Box) drawProjected(canvas Canvas, h Homography) bool {
	pb := b.untransformedPaintBounds()
	inv, ok := h.Invert()
	if pb.W <= 0 || pb.H <= 0 || !ok {
		return false
	}
	quad := make([]Point, 0, 4)
	for _, p := range []Point{{X: pb.X, Y: pb.Y}, {X: pb.X + pb.W, Y: pb.Y}, {X: pb.X + pb.W, Y: pb.Y + pb.H}, {X: pb.X, Y: pb.Y + pb.H}} {
		q, ok := h.Apply(p)
		if !ok {
			return false // partly behind the viewer: the affine path draws it
		}
		quad = append(quad, q)
	}
	m := canvas.CurrentMatrix()
	s := float32(math.Sqrt(math.Abs(float64(m.A*m.D - m.B*m.C))))
	if s <= 0 || s != s {
		s = 1
	}
	// The projection can magnify the near edge: sample at up to twice the
	// device scale, within the bitmap budget.
	s *= 1.5
	s = min(min(s, maxProjectedSide/pb.W), maxProjectedSide/pb.H)
	w, hh := int(math.Ceil(float64(pb.W*s))), int(math.Ceil(float64(pb.H*s)))
	img := image.NewRGBA(image.Rect(0, 0, w, hh))
	ic := NewImageCanvas(img)
	ic.Concat(ScaleMatrix(s, s))
	ic.Concat(TranslateMatrix(-pb.X, -pb.Y))
	t := b.Transform
	b.Transform = nil
	b.Draw(ic)
	b.Transform = t
	path := NewPath().MoveTo(quad[0].X, quad[0].Y)
	for _, q := range quad[1:] {
		path.LineTo(q.X, q.Y)
	}
	path.Close()
	canvas.DrawShape(ShapePath{Path: path}, Paint{Style: PaintFill, AntiAlias: true, Shader: projectedImage{img: img, inv: inv, ox: float64(pb.X), oy: float64(pb.Y), s: float64(s)}})
	return true
}

// projectedImage samples a flat bitmap of a box (origin (ox, oy), scale s)
// at the plane point a screen point maps back to.
type projectedImage struct {
	img    *image.RGBA
	inv    Homography
	ox, oy float64
	s      float64
}

func (p projectedImage) ColorAt(x, y float32) Color {
	q, ok := p.inv.Apply(Point{X: x, Y: y})
	if !ok {
		return Color{}
	}
	fx := (float64(q.X)-p.ox)*p.s - 0.5
	fy := (float64(q.Y)-p.oy)*p.s - 0.5
	x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
	tx, ty := fx-float64(x0), fy-float64(y0)
	var acc [4]float64
	for j := 0; j < 2; j++ {
		for i := 0; i < 2; i++ {
			wgt := (1 - math.Abs(float64(i)-tx)) * (1 - math.Abs(float64(j)-ty))
			if wgt <= 0 {
				continue
			}
			xx, yy := x0+i, y0+j
			if xx < 0 || yy < 0 || xx >= p.img.Rect.Dx() || yy >= p.img.Rect.Dy() {
				continue
			}
			o := p.img.PixOffset(xx, yy)
			for c := 0; c < 4; c++ {
				acc[c] += wgt * float64(p.img.Pix[o+c])
			}
		}
	}
	a := acc[3] / 255
	if a <= 0 {
		return Color{}
	}
	// The bitmap is premultiplied; a Color is not.
	return Color{R: float32(acc[0] / 255 / a), G: float32(acc[1] / 255 / a), B: float32(acc[2] / 255 / a), A: float32(a)}
}
