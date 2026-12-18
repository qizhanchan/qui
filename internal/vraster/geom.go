package vraster

import "math"

// Point is a position in some coordinate space.
type Point struct{ X, Y float64 }

func (p Point) Add(q Point) Point     { return Point{p.X + q.X, p.Y + q.Y} }
func (p Point) Sub(q Point) Point     { return Point{p.X - q.X, p.Y - q.Y} }
func (p Point) Scale(k float64) Point { return Point{p.X * k, p.Y * k} }
func (p Point) Dot(q Point) float64   { return p.X*q.X + p.Y*q.Y }
func (p Point) Cross(q Point) float64 { return p.X*q.Y - p.Y*q.X }
func (p Point) Len() float64          { return math.Hypot(p.X, p.Y) }
func (p Point) Lerp(q Point, t float64) Point {
	return Point{p.X + (q.X-p.X)*t, p.Y + (q.Y-p.Y)*t}
}

// Affine is the matrix [A C E; B D F; 0 0 1]: x' = A·x + C·y + E,
// y' = B·x + D·y + F (the SVG / canvas order a b c d e f).
type Affine struct{ A, B, C, D, E, F float64 }

// Identity is the identity transform.
var Identity = Affine{A: 1, D: 1}

// Translate, Scale and Rotate build the elementary transforms.
func Translate(x, y float64) Affine { return Affine{A: 1, D: 1, E: x, F: y} }
func ScaleXY(sx, sy float64) Affine { return Affine{A: sx, D: sy} }
func Rotate(rad float64) Affine {
	s, c := math.Sincos(rad)
	return Affine{A: c, B: s, C: -s, D: c}
}

// Mul is m·n: n applied first, then m.
func (m Affine) Mul(n Affine) Affine {
	return Affine{
		A: m.A*n.A + m.C*n.B,
		B: m.B*n.A + m.D*n.B,
		C: m.A*n.C + m.C*n.D,
		D: m.B*n.C + m.D*n.D,
		E: m.A*n.E + m.C*n.F + m.E,
		F: m.B*n.E + m.D*n.F + m.F,
	}
}

// Apply maps p.
func (m Affine) Apply(p Point) Point {
	return Point{m.A*p.X + m.C*p.Y + m.E, m.B*p.X + m.D*p.Y + m.F}
}

// ApplyVec maps a direction (no translation).
func (m Affine) ApplyVec(p Point) Point { return Point{m.A*p.X + m.C*p.Y, m.B*p.X + m.D*p.Y} }

// Det is the determinant of the linear part.
func (m Affine) Det() float64 { return m.A*m.D - m.B*m.C }

// Invert returns the inverse and whether m is invertible.
func (m Affine) Invert() (Affine, bool) {
	det := m.Det()
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return Affine{}, false
	}
	id := 1 / det
	return Affine{
		A: m.D * id, B: -m.B * id, C: -m.C * id, D: m.A * id,
		E: (m.C*m.F - m.D*m.E) * id,
		F: (m.B*m.E - m.A*m.F) * id,
	}, true
}

// MaxScale is the largest factor m stretches any direction by (the larger
// singular value of its linear part).
func (m Affine) MaxScale() float64 {
	a, b, c, d := m.A, m.B, m.C, m.D
	s1 := a*a + b*b + c*c + d*d
	s2 := math.Sqrt(math.Max(0, (a*a+b*b-c*c-d*d)*(a*a+b*b-c*c-d*d)+4*(a*c+b*d)*(a*c+b*d)))
	return math.Sqrt((s1 + s2) / 2)
}

// Rect is an axis-aligned rectangle [X0,X1)×[Y0,Y1).
type Rect struct{ X0, Y0, X1, Y1 float64 }

// Empty reports a rectangle with no area.
func (r Rect) Empty() bool { return !(r.X1 > r.X0 && r.Y1 > r.Y0) }

// Union is the smallest rectangle containing both (an empty one is ignored).
func (r Rect) Union(s Rect) Rect {
	if r.Empty() {
		return s
	}
	if s.Empty() {
		return r
	}
	return Rect{math.Min(r.X0, s.X0), math.Min(r.Y0, s.Y0), math.Max(r.X1, s.X1), math.Max(r.Y1, s.Y1)}
}

// Intersect is the overlap of r and s.
func (r Rect) Intersect(s Rect) Rect {
	return Rect{math.Max(r.X0, s.X0), math.Max(r.Y0, s.Y0), math.Min(r.X1, s.X1), math.Min(r.Y1, s.Y1)}
}

// Inset grows r by d on every side (shrinks it when d < 0).
func (r Rect) Inset(d float64) Rect { return Rect{r.X0 - d, r.Y0 - d, r.X1 + d, r.Y1 + d} }

// Transform is the bounding box of r mapped by m.
func (r Rect) Transform(m Affine) Rect {
	p := [4]Point{m.Apply(Point{r.X0, r.Y0}), m.Apply(Point{r.X1, r.Y0}), m.Apply(Point{r.X0, r.Y1}), m.Apply(Point{r.X1, r.Y1})}
	out := Rect{p[0].X, p[0].Y, p[0].X, p[0].Y}
	for _, q := range p[1:] {
		out.X0, out.Y0 = math.Min(out.X0, q.X), math.Min(out.Y0, q.Y)
		out.X1, out.Y1 = math.Max(out.X1, q.X), math.Max(out.Y1, q.Y)
	}
	return out
}

// Verb is one path command.
type Verb uint8

const (
	MoveTo Verb = iota
	LineTo
	QuadTo
	CubicTo
	Close
)

// Path is a sequence of subpaths made of lines, quadratic and cubic
// Béziers. Points holds each verb's points in order (MoveTo/LineTo 1,
// QuadTo 2, CubicTo 3, Close 0).
type Path struct {
	Verbs  []Verb
	Points []Point
}

func (p *Path) MoveTo(x, y float64) {
	p.Verbs = append(p.Verbs, MoveTo)
	p.Points = append(p.Points, Point{x, y})
}
func (p *Path) LineTo(x, y float64) {
	p.Verbs = append(p.Verbs, LineTo)
	p.Points = append(p.Points, Point{x, y})
}
func (p *Path) QuadTo(x1, y1, x, y float64) {
	p.Verbs = append(p.Verbs, QuadTo)
	p.Points = append(p.Points, Point{x1, y1}, Point{x, y})
}
func (p *Path) CubicTo(x1, y1, x2, y2, x, y float64) {
	p.Verbs = append(p.Verbs, CubicTo)
	p.Points = append(p.Points, Point{x1, y1}, Point{x2, y2}, Point{x, y})
}
func (p *Path) Close() { p.Verbs = append(p.Verbs, Close) }

// Empty reports a path with no drawing commands.
func (p *Path) Empty() bool { return p == nil || len(p.Verbs) == 0 }

// AppendPath appends q's commands.
func (p *Path) AppendPath(q *Path) {
	p.Verbs = append(p.Verbs, q.Verbs...)
	p.Points = append(p.Points, q.Points...)
}

// Transformed is p mapped by m.
func (p *Path) Transformed(m Affine) *Path {
	out := &Path{Verbs: append([]Verb(nil), p.Verbs...), Points: make([]Point, len(p.Points))}
	for i, q := range p.Points {
		out.Points[i] = m.Apply(q)
	}
	return out
}

// Bounds is the exact bounding box of the path's geometry (curve extrema
// included).
func (p *Path) Bounds() Rect {
	var r Rect
	first := true
	add := func(q Point) {
		if first {
			r = Rect{q.X, q.Y, q.X, q.Y}
			first = false
			return
		}
		r.X0, r.Y0 = math.Min(r.X0, q.X), math.Min(r.Y0, q.Y)
		r.X1, r.Y1 = math.Max(r.X1, q.X), math.Max(r.Y1, q.Y)
	}
	var cur Point
	i := 0
	for _, v := range p.Verbs {
		switch v {
		case MoveTo, LineTo:
			cur = p.Points[i]
			add(cur)
			i++
		case QuadTo:
			c, e := p.Points[i], p.Points[i+1]
			add(e)
			for _, t := range quadExtrema(cur, c, e) {
				add(quadAt(cur, c, e, t))
			}
			cur = e
			i += 2
		case CubicTo:
			c1, c2, e := p.Points[i], p.Points[i+1], p.Points[i+2]
			add(e)
			for _, t := range cubicExtrema(cur, c1, c2, e) {
				add(cubicAt(cur, c1, c2, e, t))
			}
			cur = e
			i += 3
		}
	}
	return r
}

func quadAt(p0, p1, p2 Point, t float64) Point {
	mt := 1 - t
	return Point{mt*mt*p0.X + 2*mt*t*p1.X + t*t*p2.X, mt*mt*p0.Y + 2*mt*t*p1.Y + t*t*p2.Y}
}

func cubicAt(p0, p1, p2, p3 Point, t float64) Point {
	mt := 1 - t
	a, b, c, d := mt*mt*mt, 3*mt*mt*t, 3*mt*t*t, t*t*t
	return Point{a*p0.X + b*p1.X + c*p2.X + d*p3.X, a*p0.Y + b*p1.Y + c*p2.Y + d*p3.Y}
}

func quadExtrema(p0, p1, p2 Point) []float64 {
	var ts []float64
	for _, k := range [2][3]float64{{p0.X, p1.X, p2.X}, {p0.Y, p1.Y, p2.Y}} {
		den := k[0] - 2*k[1] + k[2]
		if den != 0 {
			if t := (k[0] - k[1]) / den; t > 0 && t < 1 {
				ts = append(ts, t)
			}
		}
	}
	return ts
}

func cubicExtrema(p0, p1, p2, p3 Point) []float64 {
	var ts []float64
	for _, k := range [2][4]float64{{p0.X, p1.X, p2.X, p3.X}, {p0.Y, p1.Y, p2.Y, p3.Y}} {
		// derivative: 3[(a)t² + (b)t + c]
		a := -k[0] + 3*k[1] - 3*k[2] + k[3]
		b := 2 * (k[0] - 2*k[1] + k[2])
		c := k[1] - k[0]
		if math.Abs(a) < 1e-12 {
			if b != 0 {
				if t := -c / b; t > 0 && t < 1 {
					ts = append(ts, t)
				}
			}
			continue
		}
		disc := b*b - 4*a*c
		if disc < 0 {
			continue
		}
		sq := math.Sqrt(disc)
		for _, t := range [2]float64{(-b + sq) / (2 * a), (-b - sq) / (2 * a)} {
			if t > 0 && t < 1 {
				ts = append(ts, t)
			}
		}
	}
	return ts
}

// Polyline is one flattened subpath.
type Polyline struct {
	Pts    []Point
	Closed bool
}

// Flatten turns the path, mapped by m, into polylines whose distance from
// the curves is at most tol. Curves are split into uniform parameter steps
// by Wang's formula — the bound a GPU flattener uses too, so both sides cut
// the same segments.
func (p *Path) Flatten(m Affine, tol float64) []Polyline {
	var out []Polyline
	var cur []Point
	var start, pen Point
	flush := func(closed bool) {
		if len(cur) > 0 {
			out = append(out, Polyline{Pts: cur, Closed: closed})
		}
		cur = nil
	}
	if tol <= 0 {
		tol = 0.1
	}
	i := 0
	for _, v := range p.Verbs {
		switch v {
		case MoveTo:
			flush(false)
			pen = m.Apply(p.Points[i])
			start = pen
			cur = []Point{pen}
			i++
		case LineTo:
			if cur == nil {
				cur = []Point{pen}
			}
			pen = m.Apply(p.Points[i])
			cur = append(cur, pen)
			i++
		case QuadTo:
			if cur == nil {
				cur = []Point{pen}
			}
			c, e := m.Apply(p.Points[i]), m.Apply(p.Points[i+1])
			dd := pen.Sub(c.Scale(2)).Add(e).Len()
			n := int(math.Ceil(math.Sqrt(0.25 * dd / tol)))
			n = clampSteps(n)
			for k := 1; k <= n; k++ {
				cur = append(cur, quadAt(pen, c, e, float64(k)/float64(n)))
			}
			pen = e
			i += 2
		case CubicTo:
			if cur == nil {
				cur = []Point{pen}
			}
			c1, c2, e := m.Apply(p.Points[i]), m.Apply(p.Points[i+1]), m.Apply(p.Points[i+2])
			d1 := pen.Sub(c1.Scale(2)).Add(c2).Len()
			d2 := c1.Sub(c2.Scale(2)).Add(e).Len()
			n := int(math.Ceil(math.Sqrt(0.75 * math.Max(d1, d2) / tol)))
			n = clampSteps(n)
			for k := 1; k <= n; k++ {
				cur = append(cur, cubicAt(pen, c1, c2, e, float64(k)/float64(n)))
			}
			pen = e
			i += 3
		case Close:
			if cur != nil {
				flush(true)
			}
			pen = start
		}
	}
	flush(false)
	return out
}

func clampSteps(n int) int {
	if n < 1 {
		return 1
	}
	if n > 1000 {
		return 1000
	}
	return n
}

// finite reports a usable coordinate.
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
