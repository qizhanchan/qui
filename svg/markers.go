package svg

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// mvertex is a marker position: point and the directions of the segments
// into and out of it (zero when there is none).
type mvertex struct {
	p       vraster.Point
	in, out vraster.Point
	// closeIn / closeOut: for the start and end of a closed subpath, the
	// directions across the closing point.
	closed bool
}

// markerVertices lists the vertices of a path: the start of each
// subpath, the end of each segment.
func markerVertices(cmds *Path) []mvertex {
	var vs []mvertex
	var cur, start vraster.Point
	startIdx := -1
	firstOut := vraster.Point{}
	for i, c := range cmds.Commands {
		a := c.Args
		switch c.Op {
		case OpMoveTo:
			cur = vraster.Point{X: float64(a[0]), Y: float64(a[1])}
			start = cur
			vs = append(vs, mvertex{p: cur})
			startIdx = len(vs) - 1
			firstOut = vraster.Point{}
			continue
		case OpClose:
			// the closing segment back to start
			d := start.Sub(cur)
			if len(vs) > 0 {
				setOut(&vs[len(vs)-1], d)
			}
			v := mvertex{p: start, in: d, closed: true}
			if v.in == (vraster.Point{}) && len(vs) > 0 {
				v.in = vs[len(vs)-1].in
			}
			v.out = firstOut
			vs = append(vs, v)
			if startIdx >= 0 {
				vs[startIdx].in = v.in
				vs[startIdx].closed = true
			}
			cur = start
			// a command after Z (other than M) starts at start
			if i+1 < len(cmds.Commands) && cmds.Commands[i+1].Op != OpMoveTo {
				vs = append(vs, mvertex{p: start})
				startIdx = len(vs) - 1
				firstOut = vraster.Point{}
			}
			continue
		}
		var d0, d1 vraster.Point
		var end vraster.Point
		switch c.Op {
		case OpLineTo:
			end = vraster.Point{X: float64(a[0]), Y: float64(a[1])}
			d0, d1 = end.Sub(cur), end.Sub(cur)
		case OpCurveTo:
			c1 := vraster.Point{X: float64(a[0]), Y: float64(a[1])}
			c2 := vraster.Point{X: float64(a[2]), Y: float64(a[3])}
			end = vraster.Point{X: float64(a[4]), Y: float64(a[5])}
			d0 = firstNonZero(c1.Sub(cur), c2.Sub(cur), end.Sub(cur))
			d1 = firstNonZero(end.Sub(c2), end.Sub(c1), end.Sub(cur))
		case OpQuadTo:
			c1 := vraster.Point{X: float64(a[0]), Y: float64(a[1])}
			end = vraster.Point{X: float64(a[2]), Y: float64(a[3])}
			d0 = firstNonZero(c1.Sub(cur), end.Sub(cur))
			d1 = firstNonZero(end.Sub(c1), end.Sub(cur))
		case OpArcTo:
			end = vraster.Point{X: float64(a[5]), Y: float64(a[6])}
			tmp := &vraster.Path{}
			tmp.MoveTo(cur.X, cur.Y)
			appendArc(tmp, cur, end, float64(a[0]), float64(a[1]), float64(a[2]), a[3] != 0, a[4] != 0)
			pts := tmp.Points
			if len(pts) >= 4 {
				d0 = firstNonZero(pts[1].Sub(cur), pts[2].Sub(cur))
				n := len(pts)
				d1 = firstNonZero(end.Sub(pts[n-2]), end.Sub(pts[n-3]))
			} else {
				d0, d1 = end.Sub(cur), end.Sub(cur)
			}
		}
		if len(vs) > 0 {
			setOut(&vs[len(vs)-1], d0)
		}
		if firstOut == (vraster.Point{}) {
			firstOut = d0
		}
		vs = append(vs, mvertex{p: end, in: d1})
		cur = end
	}
	return vs
}

func setOut(v *mvertex, d vraster.Point) {
	if v.out == (vraster.Point{}) {
		v.out = d
	}
}

func firstNonZero(ds ...vraster.Point) vraster.Point {
	for _, d := range ds {
		if d.X != 0 || d.Y != 0 {
			return d
		}
	}
	return vraster.Point{}
}

func dirAngle(d vraster.Point) float64 { return math.Atan2(d.Y, d.X) * 180 / math.Pi }

// bisect is the angle halfway between the in and out directions.
func bisect(in, out vraster.Point) float64 {
	switch {
	case in == (vraster.Point{}) && out == (vraster.Point{}):
		return 0
	case in == (vraster.Point{}):
		return dirAngle(out)
	case out == (vraster.Point{}):
		return dirAngle(in)
	}
	a, b := dirAngle(in), dirAngle(out)
	if math.Abs(a-b) > 180 {
		if a < b {
			a += 360
		} else {
			b += 360
		}
	}
	return (a + b) / 2
}

// pathFromPolyPath turns a lines-only geometry into commands.
func pathFromVPath(p *vraster.Path) *Path {
	out := &Path{}
	i := 0
	for _, v := range p.Verbs {
		switch v {
		case vraster.MoveTo:
			out.MoveTo(float32(p.Points[i].X), float32(p.Points[i].Y))
			i++
		case vraster.LineTo:
			out.LineTo(float32(p.Points[i].X), float32(p.Points[i].Y))
			i++
		case vraster.QuadTo:
			out.QuadTo(float32(p.Points[i].X), float32(p.Points[i].Y), float32(p.Points[i+1].X), float32(p.Points[i+1].Y))
			i += 2
		case vraster.CubicTo:
			out.CurveTo(float32(p.Points[i].X), float32(p.Points[i].Y), float32(p.Points[i+1].X), float32(p.Points[i+1].Y),
				float32(p.Points[i+2].X), float32(p.Points[i+2].Y))
			i += 3
		case vraster.Close:
			out.Close()
		}
	}
	return out
}

// markers builds the markers of a shape as a group in its user space.
func (b *builder) markers(n *node, s *cstyle, path *vraster.Path, cmds *Path, p *rpath, ctx *paintCtx) *rgroup {
	if s.markers == [3]string{} {
		return nil
	}
	if cmds == nil {
		cmds = pathFromVPath(path)
	}
	vs := markerVertices(cmds)
	if len(vs) == 0 {
		return nil
	}
	sw := b.lc(s).resolve(s.strokeWidth, axisDiag)
	mctx := &paintCtx{
		fill:   &ctxPaint{spec: s.fill, s: s, outer: ctx, bb: p.bb, hasBB: true, fixedBB: true},
		stroke: &ctxPaint{spec: s.stroke, s: s, outer: ctx, bb: p.bb, hasBB: true, fixedBB: true},
	}
	g := &rgroup{m: identity, opacity: 1}
	for i, v := range vs {
		var which int
		switch {
		case i == 0:
			which = 0
		case i == len(vs)-1:
			which = 2
		default:
			which = 1
		}
		id := s.markers[which]
		if id == "" {
			continue
		}
		ref := b.d.ids[id]
		if ref == nil || ref.name != "marker" || !b.available(ref, false) {
			continue
		}
		angle := b.markerAngle(ref, v, which)
		if m := b.markerInstance(ref, v.p, angle, sw, mctx); m != nil {
			g.kids = append(g.kids, m)
		}
	}
	if len(g.kids) == 0 {
		return nil
	}
	return g.finish()
}

func (b *builder) markerAngle(ref *node, v mvertex, which int) float64 {
	orient := strings.TrimSpace(ref.attrOr("orient", "0"))
	switch orient {
	case "auto", "auto-start-reverse":
		var a float64
		switch {
		case which == 0 && !v.closed:
			a = dirAngle(firstNonZero(v.out, v.in))
		case which == 2 && !v.closed:
			a = dirAngle(firstNonZero(v.in, v.out))
		default:
			a = bisect(v.in, v.out)
		}
		if orient == "auto-start-reverse" && which == 0 {
			a += 180
		}
		return a
	}
	i := numberPrefix(orient)
	if i == 0 {
		return 0
	}
	val, _ := parseNumber(orient[:i])
	switch strings.ToLower(orient[i:]) {
	case "", "deg":
		return val
	case "rad":
		return val * 180 / math.Pi
	case "grad":
		return val * 0.9
	case "turn":
		return val * 360
	}
	return 0
}

// markerInstance places one marker.
func (b *builder) markerInstance(ref *node, at vraster.Point, angle, strokeWidth float64, ctx *paintCtx) rnode {
	if !b.enter(ref) {
		return nil
	}
	defer b.leave(ref)
	s := b.domStyle(ref)
	mw := b.len(s, ref, "markerWidth", axisX, 3)
	mh := b.len(s, ref, "markerHeight", axisY, 3)
	if v, ok := ref.attr("markerWidth"); ok {
		if l, ok := parseLength(v); ok {
			mw = b.lc(s).resolve(l, axisX)
		}
	}
	if v, ok := ref.attr("markerHeight"); ok {
		if l, ok := parseLength(v); ok {
			mh = b.lc(s).resolve(l, axisY)
		}
	}
	if mw <= 0 || mh <= 0 {
		return nil
	}
	scale := 1.0
	if strings.TrimSpace(ref.attrOr("markerUnits", "")) != "userSpaceOnUse" {
		scale = strokeWidth
	}
	vbT := identity
	vb, hasVB, okVB := parseViewBox(ref.attrOr("viewBox", ""))
	if hasVB && !okVB {
		return nil
	}
	restore := b.setViewport(mw, mh)
	defer restore()
	if okVB {
		vbT = viewBoxTransform(vb, parsePreserveAspect(ref.attrOr("preserveAspectRatio", "")), 0, 0, mw, mh)
		b.vpW, b.vpH = vb.X1-vb.X0, vb.Y1-vb.Y0
	}
	refX := markerRef(ref.attrOr("refX", "0"), vb, okVB, true, b.lc(s))
	refY := markerRef(ref.attrOr("refY", "0"), vb, okVB, false, b.lc(s))
	rp := vbT.Apply(vraster.Point{X: refX, Y: refY})
	outer := vraster.Translate(at.X, at.Y).Mul(vraster.Rotate(angle * math.Pi / 180)).Mul(vraster.ScaleXY(scale, scale)).Mul(vraster.Translate(-rp.X, -rp.Y))
	inner := &rgroup{m: vbT, opacity: 1, kids: b.buildKids(ref, s, ctx)}
	inner.finish()
	g := &rgroup{m: outer, opacity: 1, kids: []rnode{inner}}
	if clipsOverflow(ref, s) {
		r := vraster.Rect{X0: 0, Y0: 0, X1: mw, Y1: mh}
		g.kids = []rnode{(&rgroup{m: identity, opacity: 1, clipRect: &r, kids: []rnode{inner}}).finish()}
	}
	return g.finish()
}

// markerRef reads refX / refY: a length in viewBox units, or (SVG 2) a
// keyword relative to the viewBox.
func markerRef(v string, vb vraster.Rect, hasVB, horiz bool, lc *lengthCtx) float64 {
	v = strings.TrimSpace(v)
	org, size := vb.X0, vb.X1-vb.X0
	if !horiz {
		org, size = vb.Y0, vb.Y1-vb.Y0
	}
	switch v {
	case "left", "top":
		return org
	case "center":
		return org + size/2
	case "right", "bottom":
		return org + size
	}
	l, ok := parseLength(v)
	if !ok {
		return 0
	}
	ax := axisX
	if !horiz {
		ax = axisY
	}
	return lc.resolve(l, ax)
}
