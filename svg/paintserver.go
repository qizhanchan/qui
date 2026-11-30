package svg

import (
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// resolvePaint turns a fill/stroke value into a paint (nil: nothing is
// painted). bb is the shape's object bounding box for
// objectBoundingBox units. Opacity is applied by the caller.
func (b *builder) resolvePaint(spec paintSpec, s *cstyle, _ float64, bb vraster.Rect, hasBB bool, ctx *paintCtx, fill bool) *rpaint {
	switch spec.kind {
	case paintNone:
		return nil
	case paintColor:
		return &rpaint{paint: vraster.Solid(spec.color)}
	case paintCurrentColor:
		return &rpaint{paint: vraster.Solid(s.color)}
	case paintContextFill, paintContextStroke:
		if ctx == nil {
			return nil
		}
		src := ctx.fill
		if spec.kind == paintContextStroke {
			src = ctx.stroke
		}
		if src == nil {
			return nil
		}
		if src.fixedBB {
			bb, hasBB = src.bb, src.hasBB
		}
		return b.resolvePaint(src.spec, src.s, 0, bb, hasBB, src.outer, fill)
	case paintURL:
		ref := b.d.ids[spec.url]
		var p *rpaint
		valid := false
		if ref != nil && b.available(ref, true) {
			switch ref.name {
			case "linearGradient", "radialGradient":
				p, valid = b.gradient(ref, bb, hasBB)
			case "pattern":
				p, valid = b.pattern(ref, bb, hasBB)
			}
		}
		if !valid && spec.fallback != nil {
			return b.resolvePaint(*spec.fallback, s, 0, bb, hasBB, ctx, fill)
		}
		return p
	}
	return nil
}

// hrefChain is n followed by the elements its href inherits from, while
// they are of an allowed kind and do not loop.
func (b *builder) hrefChain(n *node, kinds ...string) []*node {
	chain := []*node{n}
	seen := map[*node]bool{n: true}
	for cur := n; ; {
		id, ok := hrefFragment(cur.href())
		if !ok {
			break
		}
		next := b.d.ids[id]
		if next == nil || seen[next] {
			break
		}
		allowed := false
		for _, k := range kinds {
			if next.name == k {
				allowed = true
			}
		}
		if !allowed {
			break
		}
		chain = append(chain, next)
		seen[next] = true
		cur = next
	}
	return chain
}

// chainTransform is the first valid transform attribute along the chain.
func chainTransform(chain []*node, name string) (affine, *node, bool) {
	for _, n := range chain {
		if v, ok := n.attr(name); ok {
			if m, ok := parseTransform(v, false); ok && strings.TrimSpace(v) != "" {
				return m, n, true
			}
		}
	}
	return identity, nil, false
}

func chainAttr(chain []*node, name string) (string, bool) {
	for _, n := range chain {
		if v, ok := n.attr(name); ok {
			return v, true
		}
	}
	return "", false
}

// unitsOBB reads a *Units attribute (objectBoundingBox unless
// userSpaceOnUse; def when absent).
func unitsOBB(chain []*node, name string, def bool) bool {
	v, ok := chainAttr(chain, name)
	if !ok {
		return def
	}
	switch strings.TrimSpace(v) {
	case "userSpaceOnUse":
		return false
	case "objectBoundingBox":
		return true
	}
	return def
}

// coord resolves a coordinate attribute: in objectBoundingBox units a
// number or a fraction, otherwise a length against the viewport.
func (b *builder) coord(chain []*node, name, def string, obb bool, ax axis, s *cstyle) float64 {
	v, ok := chainAttr(chain, name)
	l, okl := parseLength(v)
	if !ok || !okl {
		l, _ = parseLength(def)
	}
	if obb {
		if l.u == uPercent {
			return l.v / 100
		}
		return b.lc(s).resolve(l, ax)
	}
	return b.lc(s).resolve(l, ax)
}

func bboxMatrix(bb vraster.Rect) affine {
	return affine{A: bb.X1 - bb.X0, D: bb.Y1 - bb.Y0, E: bb.X0, F: bb.Y0}
}

// gradient resolves a gradient; valid false means the reference is not
// usable (the fallback applies).
func (b *builder) gradient(ref *node, bb vraster.Rect, hasBB bool) (*rpaint, bool) {
	chain := b.hrefChain(ref, "linearGradient", "radialGradient")
	s := b.domStyle(ref)
	var stops []vraster.Stop
	for _, n := range chain {
		has := false
		for _, k := range n.elems() {
			if k.name == "stop" {
				has = true
			}
		}
		if !has {
			continue
		}
		last := 0.0
		for _, k := range n.elems() {
			if k.name != "stop" {
				continue
			}
			ks := b.domStyle(k)
			off := 0.0
			if v, ok := k.attr("offset"); ok {
				off, _ = parseNumberOrPercent(v)
			}
			off = float64(clamp01(float32(off)))
			if off < last {
				off = last
			}
			last = off
			c := ks.stopColor
			if ks.stopCurrent {
				c = ks.color
			}
			c.A *= float32(ks.stopOpacity)
			stops = append(stops, vraster.Stop{Offset: off, Color: c})
		}
		break
	}
	if len(stops) == 0 {
		return nil, true
	}
	if len(stops) == 1 {
		return &rpaint{paint: vraster.Solid(stops[0].Color)}, true
	}
	obb := unitsOBB(chain, "gradientUnits", true)
	if obb && (!hasBB || bb.X1-bb.X0 <= 0 || bb.Y1-bb.Y0 <= 0) {
		return nil, true
	}
	gt := identity
	if m, owner, ok := chainTransform(chain, "gradientTransform"); ok {
		gt = b.aroundOrigin(owner, m)
	}
	spread := vraster.SpreadPad
	if v, ok := chainAttr(chain, "spreadMethod"); ok {
		switch strings.TrimSpace(v) {
		case "reflect":
			spread = vraster.SpreadReflect
		case "repeat":
			spread = vraster.SpreadRepeat
		}
	}
	m := gt
	if obb {
		m = bboxMatrix(bb).Mul(gt)
	}
	lastColor := stops[len(stops)-1].Color
	g := &vraster.Gradient{Stops: stops, Spread: spread, Transform: m}
	kind := vraster.PaintLinear
	// Geometry attributes inherit only from gradients of the same kind.
	all := chain
	chain = chain[:0:0]
	for _, n := range all {
		if n.name == ref.name {
			chain = append(chain, n)
		}
	}
	if ref.name == "linearGradient" {
		g.P0 = vraster.Point{X: b.coord(chain, "x1", "0%", obb, axisX, s), Y: b.coord(chain, "y1", "0%", obb, axisY, s)}
		g.P1 = vraster.Point{X: b.coord(chain, "x2", "100%", obb, axisX, s), Y: b.coord(chain, "y2", "0%", obb, axisY, s)}
		if g.P0 == g.P1 {
			return &rpaint{paint: vraster.Solid(lastColor)}, true
		}
	} else {
		kind = vraster.PaintRadial
		cx := b.coord(chain, "cx", "50%", obb, axisX, s)
		cy := b.coord(chain, "cy", "50%", obb, axisY, s)
		r := b.coord(chain, "r", "50%", obb, axisDiag, s)
		fx, fy := cx, cy
		if _, ok := chainAttr(chain, "fx"); ok {
			fx = b.coord(chain, "fx", "50%", obb, axisX, s)
		}
		if _, ok := chainAttr(chain, "fy"); ok {
			fy = b.coord(chain, "fy", "50%", obb, axisY, s)
		}
		fr := b.coord(chain, "fr", "0%", obb, axisDiag, s)
		if fr < 0 {
			fr = 0
		}
		if r <= 0 {
			return &rpaint{paint: vraster.Solid(lastColor)}, true
		}
		g.P0, g.R0 = vraster.Point{X: fx, Y: fy}, fr
		g.P1, g.R1 = vraster.Point{X: cx, Y: cy}, r
	}
	return &rpaint{paint: vraster.Paint{Kind: kind, Opacity: 1, Gradient: g, Transform: identity}}, true
}

// rpattern is a resolved pattern: tile in pattern space, m pattern space
// → user space, content drawn in pattern space.
type rpattern struct {
	tile    vraster.Rect
	m       affine
	content *rgroup
}

func (b *builder) pattern(ref *node, bb vraster.Rect, hasBB bool) (*rpaint, bool) {
	chain := b.hrefChain(ref, "pattern")
	s := b.domStyle(ref)
	obb := unitsOBB(chain, "patternUnits", true)
	contentOBB := unitsOBB(chain, "patternContentUnits", false)
	if (obb || contentOBB) && (!hasBB || bb.X1-bb.X0 <= 0 || bb.Y1-bb.Y0 <= 0) {
		return nil, true
	}
	x := b.coord(chain, "x", "0", obb, axisX, s)
	y := b.coord(chain, "y", "0", obb, axisY, s)
	w := b.coord(chain, "width", "0", obb, axisX, s)
	h := b.coord(chain, "height", "0", obb, axisY, s)
	if obb {
		bw, bh := bb.X1-bb.X0, bb.Y1-bb.Y0
		x, y, w, h = bb.X0+x*bw, bb.Y0+y*bh, w*bw, h*bh
	}
	if w <= 0 || h <= 0 {
		return nil, true
	}
	pt := identity
	if m, owner, ok := chainTransform(chain, "patternTransform"); ok {
		pt = b.aroundOrigin(owner, m)
	}
	// content: the first element of the chain with children
	var owner *node
	for _, n := range chain {
		if len(n.elems()) > 0 {
			owner = n
			break
		}
	}
	if owner == nil {
		return nil, true
	}
	if !b.enter(ref) {
		return nil, true
	}
	defer b.leave(ref)
	cm := vraster.Translate(x, y)
	restore := b.setViewport(w, h)
	if vbs, ok := chainAttr(chain, "viewBox"); ok {
		vb, has, okVB := parseViewBox(vbs)
		if has && !okVB {
			restore()
			return nil, true
		}
		if okVB {
			pa, _ := chainAttr(chain, "preserveAspectRatio")
			cm = cm.Mul(viewBoxTransform(vb, parsePreserveAspect(pa), 0, 0, w, h))
			b.vpW, b.vpH = vb.X1-vb.X0, vb.Y1-vb.Y0
		}
	} else if contentOBB {
		cm = cm.Mul(vraster.ScaleXY(bb.X1-bb.X0, bb.Y1-bb.Y0))
	}
	kids := b.buildKids(owner, b.domStyle(owner), nil)
	restore()
	content := (&rgroup{m: cm, opacity: 1, kids: kids}).finish()
	return &rpaint{pattern: &rpattern{tile: vraster.Rect{X0: x, Y0: y, X1: x + w, Y1: y + h}, m: pt, content: content},
		paint: vraster.Paint{Kind: vraster.PaintImage, Opacity: 1, Transform: identity}}, true
}
