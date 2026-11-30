package svg

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// PathOp identifies one path command. Relative commands and the H/V/S/T
// shorthands are normalized to these absolute forms by ParsePath.
type PathOp uint8

const (
	OpMoveTo PathOp = iota + 1
	OpLineTo
	OpCurveTo // cubic Bézier (C)
	OpQuadTo  // quadratic Bézier (Q)
	OpArcTo
	OpClose
)

// PathCommand is one command. Args per op:
//
//	OpMoveTo / OpLineTo:  Args[0]=x, Args[1]=y
//	OpCurveTo:            Args[0..1]=cp1, Args[2..3]=cp2, Args[4..5]=end
//	OpQuadTo:             Args[0..1]=cp,  Args[2..3]=end
//	OpArcTo:              Args[0]=rx, [1]=ry, [2]=xAxisDeg,
//	                       [3]=largeArc(0/1), [4]=sweep(0/1),
//	                       [5]=x, [6]=y
//	OpClose:              (no args)
type PathCommand struct {
	Op   PathOp
	Args [7]float32
}

// Path is SVG path data with absolute commands.
type Path struct {
	Commands []PathCommand
}

// NewPath returns an empty path.
func NewPath() *Path { return &Path{} }

func (p *Path) MoveTo(x, y float32) *Path { return p.add(OpMoveTo, x, y) }
func (p *Path) LineTo(x, y float32) *Path { return p.add(OpLineTo, x, y) }
func (p *Path) CurveTo(x1, y1, x2, y2, x, y float32) *Path {
	return p.add(OpCurveTo, x1, y1, x2, y2, x, y)
}
func (p *Path) QuadTo(x1, y1, x, y float32) *Path { return p.add(OpQuadTo, x1, y1, x, y) }
func (p *Path) ArcTo(rx, ry, xAxisDeg float32, largeArc, sweep bool, x, y float32) *Path {
	return p.add(OpArcTo, rx, ry, xAxisDeg, b2f(largeArc), b2f(sweep), x, y)
}
func (p *Path) Close() *Path { return p.add(OpClose) }

func (p *Path) add(op PathOp, args ...float32) *Path {
	c := PathCommand{Op: op}
	copy(c.Args[:], args)
	p.Commands = append(p.Commands, c)
	return p
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// D is the path as an SVG d attribute (absolute commands).
func (p *Path) D() string {
	var b strings.Builder
	nums := func(v []float32) {
		for _, n := range v {
			b.WriteByte(' ')
			b.WriteString(fmtNum(n))
		}
	}
	for i, c := range p.Commands {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch c.Op {
		case OpMoveTo:
			b.WriteByte('M')
			nums(c.Args[:2])
		case OpLineTo:
			b.WriteByte('L')
			nums(c.Args[:2])
		case OpCurveTo:
			b.WriteByte('C')
			nums(c.Args[:6])
		case OpQuadTo:
			b.WriteByte('Q')
			nums(c.Args[:4])
		case OpArcTo:
			b.WriteByte('A')
			nums(c.Args[:7])
		case OpClose:
			b.WriteByte('Z')
		}
	}
	return b.String()
}

// toVPath converts to rasterizer geometry: arcs become cubics (SVG 2
// § 9.5 implementation notes, with out-of-range radii scaled up and zero
// radii drawn as lines).
func (p *Path) toVPath() *vraster.Path {
	out := &vraster.Path{}
	var cur, start vraster.Point
	open := false
	for _, c := range p.Commands {
		a := c.Args
		switch c.Op {
		case OpMoveTo:
			cur = vraster.Point{X: float64(a[0]), Y: float64(a[1])}
			start = cur
			out.MoveTo(cur.X, cur.Y)
			open = true
			continue
		case OpClose:
			if open {
				out.Close()
			}
			cur = start
			// a command after Z starts a new subpath at the start point
			open = false
			continue
		}
		if !open {
			out.MoveTo(cur.X, cur.Y)
			open = true
		}
		switch c.Op {
		case OpLineTo:
			cur = vraster.Point{X: float64(a[0]), Y: float64(a[1])}
			out.LineTo(cur.X, cur.Y)
		case OpCurveTo:
			out.CubicTo(float64(a[0]), float64(a[1]), float64(a[2]), float64(a[3]), float64(a[4]), float64(a[5]))
			cur = vraster.Point{X: float64(a[4]), Y: float64(a[5])}
		case OpQuadTo:
			out.QuadTo(float64(a[0]), float64(a[1]), float64(a[2]), float64(a[3]))
			cur = vraster.Point{X: float64(a[2]), Y: float64(a[3])}
		case OpArcTo:
			end := vraster.Point{X: float64(a[5]), Y: float64(a[6])}
			appendArc(out, cur, end, float64(a[0]), float64(a[1]), float64(a[2]), a[3] != 0, a[4] != 0)
			cur = end
		}
	}
	return out
}

// appendArc appends the elliptical arc from p0 to p1 as cubics.
func appendArc(out *vraster.Path, p0, p1 vraster.Point, rx, ry, phiDeg float64, large, sweep bool) {
	if p0 == p1 {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		out.LineTo(p1.X, p1.Y)
		return
	}
	phi := phiDeg * math.Pi / 180
	sinP, cosP := math.Sincos(phi)
	dx, dy := (p0.X-p1.X)/2, (p0.Y-p1.Y)/2
	x1p := cosP*dx + sinP*dy
	y1p := -sinP*dx + cosP*dy
	lambda := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry)
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	coef := 0.0
	if den != 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if large == sweep {
		coef = -coef
	}
	cxp := coef * rx * y1p / ry
	cyp := -coef * ry * x1p / rx
	cx := cosP*cxp - sinP*cyp + (p0.X+p1.X)/2
	cy := sinP*cxp + cosP*cyp + (p0.Y+p1.Y)/2
	ang := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	t1 := ang(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	dt := ang((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dt) / (math.Pi / 2)))
	n = max(n, 1)
	step := dt / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	pt := func(t float64) (vraster.Point, vraster.Point) { // point, derivative direction
		s, c := math.Sincos(t)
		x, y := rx*c, ry*s
		dx, dy := -rx*s, ry*c
		return vraster.Point{X: cosP*x - sinP*y + cx, Y: sinP*x + cosP*y + cy},
			vraster.Point{X: cosP*dx - sinP*dy, Y: sinP*dx + cosP*dy}
	}
	t := t1
	a, da := pt(t)
	for i := 0; i < n; i++ {
		b, db := pt(t + step)
		if i == n-1 {
			b = p1
		}
		out.CubicTo(a.X+k*da.X, a.Y+k*da.Y, b.X-k*db.X, b.Y-k*db.Y, b.X, b.Y)
		a, da = b, db
		t += step
	}
}
