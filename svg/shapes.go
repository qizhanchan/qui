package svg

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// kappa is the cubic control distance for a quarter circle.
const kappa = 0.5522847498307936

func (b *builder) len(s *cstyle, n *node, name string, ax axis, def float64) float64 {
	v, ok := s.geomAttr(n, name)
	if !ok {
		return def
	}
	l, ok := parseLength(v)
	if !ok {
		return def
	}
	return b.lc(s).resolve(l, ax)
}

// lenAuto is a length that may be "auto" (ok false).
func (b *builder) lenAuto(s *cstyle, n *node, name string, ax axis) (float64, bool) {
	v, ok := s.geomAttr(n, name)
	if !ok || strings.EqualFold(strings.TrimSpace(v), "auto") {
		return 0, false
	}
	l, ok := parseLength(v)
	if !ok {
		return 0, false
	}
	return b.lc(s).resolve(l, ax), true
}

// shapePath is the geometry of a basic shape or path, nil when the
// element renders nothing (zero size, bad data). For <path> the parsed
// commands come too: markers sit on its segments, not on the cubics arcs
// become.
func (b *builder) shapePath(s *cstyle, n *node) (*vraster.Path, *Path) {
	p := &vraster.Path{}
	switch n.name {
	case "rect":
		x, y := b.len(s, n, "x", axisX, 0), b.len(s, n, "y", axisY, 0)
		w, h := b.len(s, n, "width", axisX, 0), b.len(s, n, "height", axisY, 0)
		if w <= 0 || h <= 0 {
			return nil, nil
		}
		rx, okx := b.lenAuto(s, n, "rx", axisX)
		ry, oky := b.lenAuto(s, n, "ry", axisY)
		if okx && rx < 0 {
			okx = false
		}
		if oky && ry < 0 {
			oky = false
		}
		switch {
		case !okx && !oky:
			rx, ry = 0, 0
		case !okx:
			rx = ry
		case !oky:
			ry = rx
		}
		rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
		if rx <= 0 || ry <= 0 {
			p.MoveTo(x, y)
			p.LineTo(x+w, y)
			p.LineTo(x+w, y+h)
			p.LineTo(x, y+h)
			p.Close()
			return p, nil
		}
		kx, ky := rx*kappa, ry*kappa
		p.MoveTo(x+rx, y)
		p.LineTo(x+w-rx, y)
		p.CubicTo(x+w-rx+kx, y, x+w, y+ry-ky, x+w, y+ry)
		p.LineTo(x+w, y+h-ry)
		p.CubicTo(x+w, y+h-ry+ky, x+w-rx+kx, y+h, x+w-rx, y+h)
		p.LineTo(x+rx, y+h)
		p.CubicTo(x+rx-kx, y+h, x, y+h-ry+ky, x, y+h-ry)
		p.LineTo(x, y+ry)
		p.CubicTo(x, y+ry-ky, x+rx-kx, y, x+rx, y)
		p.Close()
		return p, nil
	case "circle":
		r := b.len(s, n, "r", axisDiag, 0)
		if r <= 0 {
			return nil, nil
		}
		ellipse(p, b.len(s, n, "cx", axisX, 0), b.len(s, n, "cy", axisY, 0), r, r)
		return p, nil
	case "ellipse":
		rx, okx := b.lenAuto(s, n, "rx", axisX)
		ry, oky := b.lenAuto(s, n, "ry", axisY)
		if okx && rx < 0 {
			okx = false // an invalid radius is auto
		}
		if oky && ry < 0 {
			oky = false
		}
		switch {
		case !okx && !oky:
			return nil, nil
		case !okx:
			rx = ry
		case !oky:
			ry = rx
		}
		if rx <= 0 || ry <= 0 {
			return nil, nil
		}
		ellipse(p, b.len(s, n, "cx", axisX, 0), b.len(s, n, "cy", axisY, 0), rx, ry)
		return p, nil
	case "line":
		p.MoveTo(b.len(s, n, "x1", axisX, 0), b.len(s, n, "y1", axisY, 0))
		p.LineTo(b.len(s, n, "x2", axisX, 0), b.len(s, n, "y2", axisY, 0))
		return p, nil
	case "polyline", "polygon":
		nums, _ := parseNumbers(n.attrOr("points", ""))
		if len(nums)%2 == 1 {
			nums = nums[:len(nums)-1] // an odd coordinate is in error: render up to it
		}
		if len(nums) < 4 {
			return nil, nil
		}
		p.MoveTo(nums[0], nums[1])
		for i := 2; i+1 < len(nums); i += 2 {
			p.LineTo(nums[i], nums[i+1])
		}
		if n.name == "polygon" {
			p.Close()
		}
		return p, nil
	case "path":
		d, _ := s.geomAttr(n, "d")
		if v := strings.TrimSpace(d); strings.HasPrefix(v, "path(") && strings.HasSuffix(v, ")") {
			d = strings.Trim(strings.TrimSpace(v[5:len(v)-1]), `"'`)
		}
		sp, _ := ParsePath(d)
		if sp == nil || len(sp.Commands) < 2 {
			return nil, nil
		}
		return sp.toVPath(), sp
	}
	return nil, nil
}

func ellipse(p *vraster.Path, cx, cy, rx, ry float64) {
	kx, ky := rx*kappa, ry*kappa
	p.MoveTo(cx+rx, cy)
	p.CubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	p.CubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	p.CubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	p.CubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	p.Close()
}

// pathLength is the length of a path's flattened geometry.
func pathLength(p *vraster.Path) float64 {
	var total float64
	for _, pl := range p.Flatten(identity, 0.01) {
		pts := pl.Pts
		for i := 1; i < len(pts); i++ {
			total += pts[i].Sub(pts[i-1]).Len()
		}
		if pl.Closed && len(pts) > 1 {
			total += pts[0].Sub(pts[len(pts)-1]).Len()
		}
	}
	return total
}
