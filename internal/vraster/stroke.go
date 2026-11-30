package vraster

import "math"

// Cap is the shape at the ends of open subpaths.
type Cap uint8

const (
	CapButt Cap = iota
	CapRound
	CapSquare
)

// Join is the shape where segments meet.
type Join uint8

const (
	JoinMiter Join = iota
	JoinRound
	JoinBevel
)

// Stroke describes a stroke in the path's own coordinate space.
type Stroke struct {
	Width      float64
	Cap        Cap
	Join       Join
	MiterLimit float64
	Dash       []float64 // already validated: even length, positive sum
	DashOffset float64
}

// StrokePolylines outlines the stroke of flattened subpaths as polygons to
// fill with NonZero. tol is the flattening tolerance in the same space
// (round joins and caps use it).
func StrokePolylines(subs []Polyline, s Stroke, tol float64) []Polyline {
	if s.Width <= 0 || !finite(s.Width) {
		return nil
	}
	if len(s.Dash) > 0 {
		subs = DashPolylines(subs, s.Dash, s.DashOffset)
	}
	st := stroker{hw: s.Width / 2, s: s, tol: tol}
	for _, sub := range subs {
		st.subpath(sub)
	}
	return st.out
}

type stroker struct {
	hw  float64
	s   Stroke
	tol float64
	out []Polyline
}

// add appends a polygon oriented positively (so NonZero unions pieces).
func (st *stroker) add(pts ...Point) {
	if len(pts) < 3 {
		return
	}
	var a float64
	for i := range pts {
		p, q := pts[i], pts[(i+1)%len(pts)]
		a += p.Cross(q)
	}
	if a == 0 {
		return
	}
	if a < 0 {
		for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
			pts[i], pts[j] = pts[j], pts[i]
		}
	}
	st.out = append(st.out, Polyline{Pts: pts, Closed: true})
}

func (st *stroker) circle(c Point) {
	r := st.hw
	n := 8
	if r > st.tol {
		n = int(math.Ceil(math.Pi / math.Acos(1-st.tol/r)))
	}
	n = max(8, min(n, 720))
	pts := make([]Point, n)
	for i := range pts {
		s, co := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		pts[i] = Point{c.X + r*co, c.Y + r*s}
	}
	st.add(pts...)
}

func (st *stroker) subpath(sub Polyline) {
	pts := dedupe(sub.Pts)
	closed := sub.Closed
	if closed && len(pts) > 1 && pts[0] == pts[len(pts)-1] {
		pts = pts[:len(pts)-1]
	}
	if len(pts) == 1 {
		// A zero-length subpath: dots for round and square caps, aligned
		// with the x axis for square (SVG 2 § 13.5.6). A lone moveto is
		// not a subpath.
		if !closed && len(sub.Pts) < 2 {
			return
		}
		p := pts[0]
		switch st.s.Cap {
		case CapRound:
			st.circle(p)
		case CapSquare:
			h := st.hw
			st.add(Point{p.X - h, p.Y - h}, Point{p.X + h, p.Y - h}, Point{p.X + h, p.Y + h}, Point{p.X - h, p.Y + h})
		}
		return
	}
	n := len(pts)
	segs := n - 1
	if closed {
		segs = n
	}
	for i := 0; i < segs; i++ {
		a, b := pts[i], pts[(i+1)%n]
		nv := normal(a, b).Scale(st.hw)
		st.add(a.Add(nv), b.Add(nv), b.Sub(nv), a.Sub(nv))
	}
	// joins
	for i := 0; i < n; i++ {
		if !closed && (i == 0 || i == n-1) {
			continue
		}
		prev, v, next := pts[(i-1+n)%n], pts[i], pts[(i+1)%n]
		st.join(prev, v, next)
	}
	if closed && n == 2 {
		return
	}
	if !closed {
		st.cap(pts[0], pts[1])
		st.cap(pts[n-1], pts[n-2])
	}
}

// cap draws the cap at end point p of a segment coming from q.
func (st *stroker) cap(p, q Point) {
	switch st.s.Cap {
	case CapRound:
		st.circle(p)
	case CapSquare:
		d := p.Sub(q)
		d = d.Scale(1 / d.Len())
		nv := Point{-d.Y, d.X}.Scale(st.hw)
		e := d.Scale(st.hw)
		st.add(p.Add(nv), p.Add(nv).Add(e), p.Sub(nv).Add(e), p.Sub(nv))
	}
}

func (st *stroker) join(prev, v, next Point) {
	d0 := v.Sub(prev)
	d1 := next.Sub(v)
	cross := d0.Cross(d1)
	if cross == 0 && d0.Dot(d1) > 0 {
		return // straight on
	}
	if st.s.Join == JoinRound {
		st.circle(v)
		return
	}
	n0 := normal(prev, v).Scale(st.hw)
	n1 := normal(v, next).Scale(st.hw)
	// The outer side is opposite to the turn.
	if cross > 0 {
		n0, n1 = n0.Scale(-1), n1.Scale(-1)
	}
	a, b := v.Add(n0), v.Add(n1)
	if st.s.Join == JoinMiter {
		// miter length / stroke width = 1 / sin(θ/2), θ the angle between
		// the segments.
		u0, u1 := d0.Scale(1/d0.Len()), d1.Scale(1/d1.Len())
		cosT := -u0.Dot(u1)
		cosT = math.Max(-1, math.Min(1, cosT))
		theta := math.Acos(cosT)
		if s := math.Sin(theta / 2); s > 0 && 1/s <= st.s.MiterLimit {
			// tip: intersection of the two offset lines
			if tip, ok := intersect(a, u0, b, u1); ok {
				st.add(v, a, tip, b)
				return
			}
		}
	}
	st.add(v, a, b)
}

func intersect(p Point, d Point, q Point, e Point) (Point, bool) {
	den := d.Cross(e)
	if math.Abs(den) < 1e-12 {
		return Point{}, false
	}
	t := q.Sub(p).Cross(e) / den
	return p.Add(d.Scale(t)), true
}

func normal(a, b Point) Point {
	d := b.Sub(a)
	l := d.Len()
	if l == 0 {
		return Point{}
	}
	return Point{-d.Y / l, d.X / l}
}

func dedupe(pts []Point) []Point {
	out := make([]Point, 0, len(pts))
	for _, p := range pts {
		if len(out) > 0 && out[len(out)-1] == p {
			continue
		}
		out = append(out, p)
	}
	return out
}

// DashPolylines cuts subpaths into dashes: dash[0] on, dash[1] off, …
// starting offset into the pattern. A zero-length dash becomes a
// zero-length subpath along the path's direction (round and square caps
// still draw it).
func DashPolylines(subs []Polyline, dash []float64, offset float64) []Polyline {
	var total float64
	for _, d := range dash {
		total += d
	}
	if total <= 0 || !finite(total) {
		return subs
	}
	var out []Polyline
	for _, sub := range subs {
		pts := sub.Pts
		if sub.Closed && len(pts) > 1 {
			pts = append(append([]Point(nil), pts...), pts[0])
		}
		if len(pts) < 2 {
			continue
		}
		// position in the pattern
		off := math.Mod(offset, total)
		if off < 0 {
			off += total
		}
		idx := 0
		for off >= dash[idx] {
			off -= dash[idx]
			idx = (idx + 1) % len(dash)
		}
		remain := dash[idx] - off // what is left of the current dash/gap
		on := idx%2 == 0
		var cur []Point
		if on {
			cur = []Point{pts[0]}
		}
		for i := 0; i+1 < len(pts); i++ {
			a, b := pts[i], pts[i+1]
			segLen := b.Sub(a).Len()
			pos := 0.0
			for segLen-pos > remain {
				pos += remain
				p := a.Lerp(b, pos/segLen)
				if on {
					cur = append(cur, p)
					if len(cur) == 1 || (len(cur) == 2 && cur[0] == cur[1]) {
						dir := b.Sub(a).Scale(1e-6 / segLen)
						cur = []Point{p.Sub(dir), p}
					}
					out = append(out, Polyline{Pts: cur})
					cur = nil
				} else {
					cur = []Point{p}
				}
				on = !on
				idx = (idx + 1) % len(dash)
				remain = dash[idx]
			}
			remain -= segLen - pos
			if on {
				cur = append(cur, b)
			}
		}
		if on && len(cur) > 1 {
			out = append(out, Polyline{Pts: cur})
		}
	}
	return out
}
