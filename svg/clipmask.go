package svg

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// rclip is a clip path: the union of its children's fill geometry (each
// with its own clip-rule and clip-path), intersected with clip.
type rclip struct {
	m    affine // clip content space → the clipped element's user space
	kids []rclipKid
	clip *rclip
}

type rclipKid struct {
	path *vraster.Path
	m    affine
	rule vraster.FillRule
	clip *rclip
}

// rmask is a mask: content rendered to luminance (or alpha) inside
// region (user space of the masked element), times mask.
type rmask struct {
	region  vraster.Rect
	content *rgroup
	alpha   bool
	mask    *rmask
}

// clipPathRef resolves a clip-path value. render false means the element
// is not rendered at all.
func (b *builder) clipPathRef(v string, s *cstyle, bb vraster.Rect, hasBB bool, content rnode) (*rclip, bool) {
	if id, ok := urlFragment(v); ok {
		ref := b.d.ids[id]
		if ref == nil || ref.name != "clipPath" || !b.available(ref, true) {
			return nil, true // an invalid reference is ignored
		}
		return b.buildClip(ref, bb, hasBB)
	}
	if strings.HasPrefix(strings.ToLower(v), "url(") {
		return nil, true
	}
	return b.basicShapeClip(v, s, bb, hasBB, content)
}

// buildClip builds a <clipPath> for an element with object bbox bb.
func (b *builder) buildClip(ref *node, bb vraster.Rect, hasBB bool) (*rclip, bool) {
	if !b.enter(ref) {
		return nil, true // the reference that closes a cycle is dropped (as in Chrome)
	}
	defer b.leave(ref)
	cs := b.domStyle(ref)
	c := &rclip{m: identity}
	if v, ok := ref.attr("transform"); ok {
		if m, ok := parseTransform(v, false); ok {
			c.m = b.aroundOrigin(ref, m)
		}
	}
	if strings.TrimSpace(ref.attrOr("clipPathUnits", "")) == "objectBoundingBox" {
		if !hasBB || bb.X1-bb.X0 <= 0 || bb.Y1-bb.Y0 <= 0 {
			return nil, false
		}
		c.m = c.m.Mul(bboxMatrix(bb))
	}
	for _, k := range ref.elems() {
		kid, ok := b.clipKid(k, cs, bb, hasBB)
		if !ok {
			return nil, false
		}
		if kid != nil {
			c.kids = append(c.kids, *kid)
		}
	}
	if v := strings.TrimSpace(cs.clipPath); v != "" && !strings.EqualFold(v, "none") {
		if id, ok := urlFragment(v); ok {
			if r := b.d.ids[id]; r != nil && r.name == "clipPath" {
				inner, ok := b.buildClip(r, bb, hasBB)
				if !ok {
					return nil, false
				}
				c.clip = inner
			}
		}
	}
	return c, true
}

// clipKid is one child of a clip path: a shape, text, or a use of one.
func (b *builder) clipKid(k *node, parent *cstyle, bb vraster.Rect, hasBB bool) (*rclipKid, bool) {
	if k.name == "" || k.name[0] == '!' || !conditionsPass(k) {
		return nil, true
	}
	s := computeStyle(parent, k)
	if s.displayNone || !s.visible {
		return nil, true
	}
	m := b.transformOf(k, &s, nil)
	var path *vraster.Path
	switch k.name {
	case "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
		path, _ = b.shapePath(&s, k)
	case "text":
		path = b.textPath(k, &s)
	case "use":
		id, ok := hrefFragment(k.href())
		ref := b.d.ids[id]
		if !ok || ref == nil {
			return nil, true
		}
		rs := computeStyle(&s, ref)
		if rs.displayNone || !rs.visible {
			return nil, true
		}
		switch ref.name {
		case "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
			path, _ = b.shapePath(&rs, ref)
		case "text":
			path = b.textPath(ref, &rs)
		default:
			return nil, true
		}
		x, y := b.len(&s, k, "x", axisX, 0), b.len(&s, k, "y", axisY, 0)
		m = m.Mul(vraster.Translate(x, y)).Mul(b.transformOf(ref, &rs, nil))
		s.clipRule = rs.clipRule
		if rs.clipPath != "" {
			s.clipPath = rs.clipPath
		}
	default:
		return nil, true
	}
	if path == nil || path.Empty() {
		return nil, true
	}
	kid := &rclipKid{path: path, m: m, rule: s.clipRule}
	if v := strings.TrimSpace(s.clipPath); v != "" && !strings.EqualFold(v, "none") {
		if id, ok := urlFragment(v); ok {
			if r := b.d.ids[id]; r != nil && r.name == "clipPath" {
				inner, ok := b.buildClip(r, bb, hasBB)
				if !ok {
					return nil, false
				}
				kid.clip = inner
			}
		}
	}
	return kid, true
}

// basicShapeClip builds a CSS basic shape (inset(), circle(), ellipse(),
// polygon(), path()) against the reference box (fill-box by default).
func (b *builder) basicShapeClip(v string, s *cstyle, bb vraster.Rect, hasBB bool, content rnode) (*rclip, bool) {
	v = strings.TrimSpace(v)
	box := bb
	fields := v
	for _, kw := range []string{"fill-box", "stroke-box", "view-box", "border-box", "padding-box", "content-box", "margin-box"} {
		if strings.Contains(fields, kw) {
			fields = strings.TrimSpace(strings.Replace(fields, kw, "", 1))
			switch kw {
			case "stroke-box":
				if content != nil {
					box = content.vbox()
				}
			case "view-box":
				box = vraster.Rect{X1: b.vpW, Y1: b.vpH}
			}
		}
	}
	if fields == "" {
		return nil, true
	}
	if !hasBB && box == bb {
		return nil, true
	}
	open := strings.IndexByte(fields, '(')
	if open < 0 || !strings.HasSuffix(fields, ")") {
		return nil, true
	}
	fn := strings.ToLower(strings.TrimSpace(fields[:open]))
	args := fields[open+1 : len(fields)-1]
	bw, bh := box.X1-box.X0, box.Y1-box.Y0
	lc := b.lc(s)
	res := func(p string, ref float64) (float64, bool) {
		l, ok := parseLength(p)
		if !ok {
			return 0, false
		}
		if l.u == uPercent {
			return ref * l.v / 100, true
		}
		return lc.resolve(l, axisX), true
	}
	p := &vraster.Path{}
	switch fn {
	case "circle", "ellipse":
		parts := strings.SplitN(args, " at ", 2)
		cx, cy := box.X0+bw/2, box.Y0+bh/2
		if len(parts) == 2 {
			pos := strings.Fields(parts[1])
			if len(pos) == 2 {
				if x, ok := res(pos[0], bw); ok {
					cx = box.X0 + x
				}
				if y, ok := res(pos[1], bh); ok {
					cy = box.Y0 + y
				}
			}
		}
		radii := strings.Fields(parts[0])
		rad := func(i int, ref float64, horiz bool) float64 {
			if i >= len(radii) || radii[i] == "closest-side" {
				if fn == "circle" {
					return math.Min(math.Min(cx-box.X0, box.X1-cx), math.Min(cy-box.Y0, box.Y1-cy))
				}
				if horiz {
					return math.Min(cx-box.X0, box.X1-cx)
				}
				return math.Min(cy-box.Y0, box.Y1-cy)
			}
			if radii[i] == "farthest-side" {
				if horiz {
					return math.Max(cx-box.X0, box.X1-cx)
				}
				return math.Max(cy-box.Y0, box.Y1-cy)
			}
			r, _ := res(radii[i], ref)
			return r
		}
		var rx, ry float64
		if fn == "circle" {
			rx = rad(0, math.Sqrt((bw*bw+bh*bh)/2), true)
			ry = rx
		} else {
			rx, ry = rad(0, bw, true), rad(1, bh, false)
		}
		if rx <= 0 || ry <= 0 {
			return &rclip{m: identity}, true
		}
		ellipse(p, cx, cy, rx, ry)
	case "inset":
		vals := strings.Fields(strings.SplitN(args, "round", 2)[0])
		var d [4]float64
		for i := 0; i < 4; i++ {
			src := i
			switch len(vals) {
			case 1:
				src = 0
			case 2:
				src = i % 2
			case 3:
				if i == 3 {
					src = 1
				}
			}
			if src < len(vals) {
				ref := bh
				if i%2 == 1 {
					ref = bw
				}
				d[i], _ = res(vals[src], ref)
			}
		}
		x0, y0, x1, y1 := box.X0+d[3], box.Y0+d[0], box.X1-d[1], box.Y1-d[2]
		if x1 <= x0 || y1 <= y0 {
			return &rclip{m: identity}, true
		}
		p.MoveTo(x0, y0)
		p.LineTo(x1, y0)
		p.LineTo(x1, y1)
		p.LineTo(x0, y1)
		p.Close()
	case "polygon":
		rule := vraster.NonZero
		pts := splitTopLevel(args, ',')
		if len(pts) > 0 {
			first := strings.TrimSpace(pts[0])
			if first == "evenodd" || first == "nonzero" {
				if first == "evenodd" {
					rule = vraster.EvenOdd
				}
				pts = pts[1:]
			}
		}
		for i, pt := range pts {
			xy := strings.Fields(pt)
			if len(xy) != 2 {
				return nil, true
			}
			x, ok1 := res(xy[0], bw)
			y, ok2 := res(xy[1], bh)
			if !ok1 || !ok2 {
				return nil, true
			}
			if i == 0 {
				p.MoveTo(box.X0+x, box.Y0+y)
			} else {
				p.LineTo(box.X0+x, box.Y0+y)
			}
		}
		p.Close()
		return &rclip{m: identity, kids: []rclipKid{{path: p, m: identity, rule: rule}}}, true
	case "path":
		d := strings.Trim(strings.TrimSpace(args), `"'`)
		sp, _ := ParsePath(d)
		if sp == nil {
			return nil, true
		}
		p = sp.toVPath().Transformed(vraster.Translate(box.X0, box.Y0))
	default:
		return nil, true
	}
	return &rclip{m: identity, kids: []rclipKid{{path: p, m: identity}}}, true
}

// buildMask builds a <mask> for an element with object bbox bb.
func (b *builder) buildMask(ref *node, bb vraster.Rect, hasBB bool) (*rmask, bool) {
	if !b.enter(ref) {
		return nil, true // the reference that closes a cycle is dropped
	}
	defer b.leave(ref)
	s := b.domStyle(ref)
	chain := []*node{ref}
	obb := unitsOBB(chain, "maskUnits", true)
	contentOBB := unitsOBB(chain, "maskContentUnits", false)
	validBB := hasBB && bb.X1-bb.X0 > 0 && bb.Y1-bb.Y0 > 0
	if (obb || contentOBB) && !validBB {
		return nil, false
	}
	x := b.coord(chain, "x", "-10%", obb, axisX, s)
	y := b.coord(chain, "y", "-10%", obb, axisY, s)
	w := b.coord(chain, "width", "120%", obb, axisX, s)
	h := b.coord(chain, "height", "120%", obb, axisY, s)
	if obb {
		bw, bh := bb.X1-bb.X0, bb.Y1-bb.Y0
		x, y, w, h = bb.X0+x*bw, bb.Y0+y*bh, w*bw, h*bh
	}
	if w <= 0 || h <= 0 {
		return nil, false
	}
	m := &rmask{region: vraster.Rect{X0: x, Y0: y, X1: x + w, Y1: y + h}, alpha: s.maskAlpha}
	cm := identity
	if contentOBB {
		cm = bboxMatrix(bb)
	}
	// Chrome does not apply a mask property on the <mask> element itself.
	m.content = (&rgroup{m: cm, opacity: 1, kids: b.buildKids(ref, s, nil)}).finish()
	return m, true
}
