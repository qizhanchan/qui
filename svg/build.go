package svg

import (
	"image"
	"math"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// The render tree: what build makes from the DOM, immutable once built and
// shared by concurrent rasterizations. Coordinates of a node are its
// parent's user space; a group's m maps its own user space into that.

type rnode interface {
	// bbox is the object bounding box (fill geometry) in the parent's
	// space; ok false when the node has none.
	bbox() (vraster.Rect, bool)
	// vbox bounds everything the node paints, in the parent's space.
	vbox() vraster.Rect
}

type rgroup struct {
	m       affine
	opacity float64
	blend   vraster.BlendMode
	isolate bool
	clip    *rclip
	mask    *rmask
	filter  *rfilter
	// clipRect clips to a rectangle of the group's own space (a viewport's
	// overflow), applied before clip and mask.
	clipRect *vraster.Rect
	kids     []rnode

	bb    vraster.Rect
	hasBB bool
	vb    vraster.Rect
}

type rpath struct {
	path    *vraster.Path
	fill    *rpaint
	stroke  *rstroke
	markers *rgroup
	rule    vraster.FillRule
	order   [3]byte
	crisp   bool
	bb      vraster.Rect
	vb      vraster.Rect
}

// rpaint is a resolved paint; its Paint.Transform maps paint space into
// the shape's user space.
type rpaint struct {
	paint   vraster.Paint
	pattern *rpattern
}

type rstroke struct {
	paint      rpaint
	st         vraster.Stroke
	nonScaling bool
}

type rimage struct {
	img    *image.RGBA
	m      affine // image pixels → user space
	view   vraster.Rect
	smooth bool
}

func (g *rgroup) bbox() (vraster.Rect, bool) {
	if !g.hasBB {
		return vraster.Rect{}, false
	}
	return g.bb.Transform(g.m), true
}

func (g *rgroup) vbox() vraster.Rect {
	r := g.vb
	if g.clipRect != nil {
		r = r.Intersect(*g.clipRect)
	}
	if g.filter != nil {
		r = g.filter.region
	}
	if r.Empty() {
		return vraster.Rect{}
	}
	return r.Transform(g.m)
}

func (p *rpath) bbox() (vraster.Rect, bool) { return p.bb, true }
func (p *rpath) vbox() vraster.Rect         { return p.vb }

// rbounds is geometry that paints nothing (opacity 0) but still counts
// toward its parent's object bounding box.
type rbounds struct{ bb vraster.Rect }

func (b *rbounds) bbox() (vraster.Rect, bool) { return b.bb, true }
func (b *rbounds) vbox() vraster.Rect         { return vraster.Rect{} }

func (im *rimage) bbox() (vraster.Rect, bool) { return im.view, true }
func (im *rimage) vbox() vraster.Rect         { return im.view }

// finish computes a group's boxes from its children.
func (g *rgroup) finish() *rgroup {
	g.hasBB = false
	g.vb = vraster.Rect{}
	for _, k := range g.kids {
		if r, ok := k.bbox(); ok {
			if !g.hasBB {
				g.bb, g.hasBB = r, true
			} else {
				g.bb = unionRect(g.bb, r)
			}
		}
		g.vb = g.vb.Union(k.vbox())
	}
	return g
}

// unionRect is Union that keeps zero-area boxes (a horizontal line).
func unionRect(a, b vraster.Rect) vraster.Rect {
	return vraster.Rect{X0: math.Min(a.X0, b.X0), Y0: math.Min(a.Y0, b.Y0), X1: math.Max(a.X1, b.X1), Y1: math.Max(a.Y1, b.Y1)}
}

// paintCtx carries context-fill / context-stroke for a subtree: the
// context element's paint values, resolved where they are used — against
// the painted shape's box (a use's instance), or against the context
// element's own box (a marker's path) when fixed.
type paintCtx struct {
	fill, stroke *ctxPaint
}

type ctxPaint struct {
	spec    paintSpec
	s       *cstyle
	outer   *paintCtx
	bb      vraster.Rect
	hasBB   bool
	fixedBB bool
}

type builder struct {
	d        *dom
	doc      *Document
	winW     float64
	winH     float64
	vpW, vpH float64
	rootFont float64
	active   map[*node]bool
	styles   map[*node]*cstyle
	root     cstyle // what the root element inherits
	rootNode *node
	depth    int
}

func (b *builder) lc(s *cstyle) *lengthCtx {
	return &lengthCtx{font: s, fontSize: s.fontSize, vw: b.vpW, vh: b.vpH, rootFont: b.rootFont, winW: b.winW, winH: b.winH}
}

// domStyle is n's computed style along its document ancestors — for
// elements used by reference (gradient stops, pattern, marker, clip and
// mask contents).
func (b *builder) domStyle(n *node) *cstyle {
	if s, ok := b.styles[n]; ok {
		return s
	}
	parent := &b.root
	if n.parent != nil {
		parent = b.domStyle(n.parent)
	}
	s := computeStyle(parent, n)
	b.styles[n] = &s
	return &s
}

// available reports whether a referenced resource exists for rendering:
// Chrome has no layout object — so no resource — for an element under a
// display:none ancestor or one failing a conditional attribute, nor
// (self) for a resource that is display:none itself (markers ignore
// their own display). Conditional attributes on the resource itself do
// not apply. The root <svg>'s display is ignored.
func (b *builder) available(ref *node, self bool) bool {
	if self && ref.parent != nil && b.domStyle(ref).displayNone {
		return false
	}
	for p := ref.parent; p != nil && p.parent != nil; p = p.parent {
		if !conditionsPass(p) || b.domStyle(p).displayNone {
			return false
		}
	}
	return true
}

// enter marks n as being instantiated; false means a reference cycle.
func (b *builder) enter(n *node) bool {
	if b.active[n] || b.depth > 64 {
		return false
	}
	b.active[n] = true
	b.depth++
	return true
}

func (b *builder) leave(n *node) {
	delete(b.active, n)
	b.depth--
}

func (b *builder) setViewport(w, h float64) func() {
	ow, oh := b.vpW, b.vpH
	b.vpW, b.vpH = w, h
	return func() { b.vpW, b.vpH = ow, oh }
}

var renderable = map[string]bool{"g": true, "a": true, "svg": true, "use": true, "switch": true, "rect": true,
	"circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true, "path": true,
	"text": true, "image": true}

// conditionsPass evaluates the conditional processing attributes.
func conditionsPass(n *node) bool {
	if v, ok := n.attr("requiredExtensions"); ok {
		if strings.TrimSpace(v) == "" {
			return false
		}
		return false // no extensions are supported
	}
	if v, ok := n.attr("systemLanguage"); ok {
		match := false
		for _, l := range strings.Split(v, ",") {
			l = strings.ToLower(strings.TrimSpace(l))
			if l == "en" || strings.HasPrefix(l, "en-") {
				match = true
			}
		}
		if !match {
			return false
		}
	}
	return true
}

func (b *builder) buildKids(n *node, s *cstyle, ctx *paintCtx) []rnode {
	var out []rnode
	for _, k := range n.kids {
		if r := b.buildNode(k, s, ctx); r != nil {
			out = append(out, r)
		}
	}
	return out
}

// buildNode builds a renderable element (nil when it renders nothing).
func (b *builder) buildNode(n *node, ps *cstyle, ctx *paintCtx) rnode {
	if n.name == "" || !renderable[n.name] || !conditionsPass(n) {
		return nil
	}
	s := computeStyle(ps, n)
	if s.displayNone {
		return nil
	}
	var content rnode
	switch n.name {
	case "g", "a":
		content = (&rgroup{m: identity, opacity: 1, kids: b.buildKids(n, &s, ctx)}).finish()
	case "switch":
		for _, k := range n.kids {
			if k.name == "" || !conditionsPass(k) {
				continue
			}
			if renderable[k.name] {
				if r := b.buildNode(k, &s, ctx); r != nil {
					content = (&rgroup{m: identity, opacity: 1, kids: []rnode{r}}).finish()
				}
			}
			break
		}
	case "svg":
		content = b.nestedSVG(n, &s, ctx, 0, 0, false)
	case "use":
		content = b.use(n, &s, ctx)
	case "text":
		content = b.text(n, &s, ctx)
	case "image":
		content = b.image(n, &s)
	default:
		content = b.shape(n, &s, ctx)
	}
	if content == nil {
		return nil
	}
	return b.wrap(n, &s, content)
}

// transformOf is the element's transform (attribute, or the CSS property)
// around its transform-origin.
func (b *builder) transformOf(n *node, s *cstyle, content rnode) affine {
	m := identity
	ok := false
	css := false
	if n == b.rootNode {
		return identity // the outermost svg's transform is the document's (rtree)
	}
	if d, has := n.decl["transform"]; has && d.prio > 0 {
		m, ok = parseTransform(s.transform, true)
		css = true
	} else if v, has := n.attr("transform"); has {
		m, ok = parseTransform(v, false)
	}
	if !ok {
		return identity
	}
	_ = css
	if s.transformOrigin != "" {
		ox, oy := b.transformOrigin(s, content)
		if ox != 0 || oy != 0 {
			m = vraster.Translate(ox, oy).Mul(m).Mul(vraster.Translate(-ox, -oy))
		}
	}
	return m
}

// aroundOrigin applies a resource's transform-origin to its transform
// (gradientTransform, patternTransform, a clipPath's transform).
func (b *builder) aroundOrigin(ref *node, m affine) affine {
	s := b.domStyle(ref)
	if s.transformOrigin == "" || m == identity {
		return m
	}
	ox, oy := b.transformOrigin(s, nil)
	return vraster.Translate(ox, oy).Mul(m).Mul(vraster.Translate(-ox, -oy))
}

// transformOrigin resolves transform-origin against the reference box
// (view-box by default for SVG elements; fill-box when asked).
func (b *builder) transformOrigin(s *cstyle, content rnode) (float64, float64) {
	box := vraster.Rect{X1: b.vpW, Y1: b.vpH}
	if s.transformBox == "fill-box" || s.transformBox == "content-box" {
		if content != nil {
			if r, ok := content.bbox(); ok {
				box = r
			}
		}
	} else if s.transformBox == "stroke-box" || s.transformBox == "border-box" {
		if content != nil {
			box = content.vbox()
		}
	}
	parts := strings.Fields(s.transformOrigin)
	pos := [2]float64{box.X0 + (box.X1-box.X0)/2, box.Y0 + (box.Y1-box.Y0)/2}
	if len(parts) == 0 {
		return 0, 0
	}
	resolve := func(p string, ax int) (float64, bool) {
		size := box.X1 - box.X0
		org := box.X0
		if ax == 1 {
			size, org = box.Y1-box.Y0, box.Y0
		}
		switch strings.ToLower(p) {
		case "left", "top":
			return org, true
		case "center":
			return org + size/2, true
		case "right", "bottom":
			return org + size, true
		}
		l, ok := parseLength(p)
		if !ok {
			return 0, false
		}
		if l.u == uPercent {
			return org + size*l.v/100, true
		}
		return org + b.lc(s).resolve(l, axis(ax)), true
	}
	// keywords may come in either order
	if len(parts) >= 1 {
		w0 := strings.ToLower(parts[0])
		if (w0 == "top" || w0 == "bottom") && len(parts) >= 2 {
			parts[0], parts[1] = parts[1], parts[0]
		}
	}
	for i := 0; i < len(parts) && i < 2; i++ {
		v, ok := resolve(parts[i], i)
		if !ok {
			return 0, 0
		}
		pos[i] = v
	}
	if len(parts) == 1 {
		w := strings.ToLower(parts[0])
		if w == "top" || w == "bottom" {
			pos[0] = box.X0 + (box.X1-box.X0)/2
			pos[1], _ = resolve(w, 1)
		}
	}
	return pos[0], pos[1]
}

// wrap puts content in a group carrying the element's transform and
// effects; content alone when there are none.
func (b *builder) wrap(n *node, s *cstyle, content rnode) rnode {
	g := &rgroup{m: b.transformOf(n, s, content), opacity: s.opacity, blend: s.blend, isolate: s.isolate}
	bb, hasBB := content.bbox()
	if cp := strings.TrimSpace(s.clipPath); cp != "" && !strings.EqualFold(cp, "none") {
		clip, render := b.clipPathRef(cp, s, bb, hasBB, content)
		if !render {
			return nil
		}
		g.clip = clip
	}
	if mk := strings.TrimSpace(s.mask); mk != "" && !strings.EqualFold(mk, "none") {
		if id, ok := urlFragment(mk); ok {
			ref := b.d.ids[id]
			if ref != nil && ref.name == "mask" && b.available(ref, true) {
				m, render := b.buildMask(ref, bb, hasBB)
				if !render {
					return nil
				}
				g.mask = m
			}
		}
	}
	if f := strings.TrimSpace(s.filter); f != "" && !strings.EqualFold(f, "none") {
		flt, render := b.buildFilter(n, s, f, content)
		if !render {
			return nil
		}
		g.filter = flt
	}
	if g.m == identity && g.opacity >= 1 && g.blend == vraster.BlendNormal && !g.isolate && g.clip == nil && g.mask == nil && g.filter == nil {
		return content
	}
	if g.opacity <= 0 && g.filter == nil {
		// Nothing is painted, but the geometry still counts toward the
		// parent's object bounding box (Blink's container bbox ignores
		// opacity): lottie sizes an objectBoundingBox filter in a mask by
		// an opacity="0" rect.
		if bb, ok := content.bbox(); ok {
			return &rbounds{bb: bb.Transform(g.m)}
		}
		return nil
	}
	g.kids = []rnode{content}
	return g.finish()
}

// viewBox parses a viewBox attribute.
func parseViewBox(v string) (vraster.Rect, bool, bool) {
	nums, ok := parseNumbers(v)
	if !ok || len(nums) != 4 {
		return vraster.Rect{}, false, false
	}
	if nums[2] <= 0 || nums[3] <= 0 {
		return vraster.Rect{}, true, false // present but disables rendering
	}
	return vraster.Rect{X0: nums[0], Y0: nums[1], X1: nums[0] + nums[2], Y1: nums[1] + nums[3]}, true, true
}

// viewBoxTransform maps vb into the viewport (x, y, w, h) by the aspect.
func viewBoxTransform(vb vraster.Rect, pa PreserveAspect, x, y, w, h float64) affine {
	vw, vh := vb.X1-vb.X0, vb.Y1-vb.Y0
	sx, sy := w/vw, h/vh
	if pa.Align != AlignNone {
		s := math.Min(sx, sy)
		if pa.Slice {
			s = math.Max(sx, sy)
		}
		sx, sy = s, s
	}
	tx, ty := x-vb.X0*sx, y-vb.Y0*sy
	ax, ay := pa.Align.factors()
	tx += (w - vw*sx) * ax
	ty += (h - vh*sy) * ay
	return affine{A: sx, D: sy, E: tx, F: ty}
}

// clipsOverflow reports whether a viewport element clips to its
// viewport: overflow hidden/scroll/clip, which the UA style sheet makes
// the default for inner svg, symbol, image, marker and pattern.
func clipsOverflow(n *node, s *cstyle) bool {
	if _, set := n.decl["overflow"]; !set {
		return true
	}
	switch s.overflow {
	case "hidden", "scroll", "clip":
		return true
	}
	return false
}

// nestedSVG builds an inner <svg> viewport (or one a <use> sizes).
func (b *builder) nestedSVG(n *node, s *cstyle, ctx *paintCtx, useW, useH float64, useSized bool) rnode {
	x, y := b.len(s, n, "x", axisX, 0), b.len(s, n, "y", axisY, 0)
	w, okw := b.lenAuto(s, n, "width", axisX)
	h, okh := b.lenAuto(s, n, "height", axisY)
	if !okw {
		w = b.vpW
	}
	if !okh {
		h = b.vpH
	}
	if useSized {
		if useW >= 0 {
			w = useW
		}
		if useH >= 0 {
			h = useH
		}
	}
	return b.viewportGroup(n, s, ctx, x, y, w, h, n)
}

// viewportGroup builds a viewport element's children inside (x, y, w, h)
// with its viewBox and preserveAspectRatio.
func (b *builder) viewportGroup(n *node, s *cstyle, ctx *paintCtx, x, y, w, h float64, kidsOf *node) rnode {
	if w <= 0 || h <= 0 {
		return nil
	}
	vb, hasVB, okVB := parseViewBox(n.attrOr("viewBox", ""))
	if hasVB && !okVB {
		return nil
	}
	inner := &rgroup{m: vraster.Translate(x, y), opacity: 1}
	restore := b.setViewport(w, h)
	if okVB {
		inner.m = viewBoxTransform(vb, parsePreserveAspect(n.attrOr("preserveAspectRatio", "")), x, y, w, h)
		b.vpW, b.vpH = vb.X1-vb.X0, vb.Y1-vb.Y0
	}
	inner.kids = b.buildKids(kidsOf, s, ctx)
	restore()
	inner.finish()
	outer := &rgroup{m: identity, opacity: 1, kids: []rnode{inner}}
	if clipsOverflow(n, s) {
		r := vraster.Rect{X0: x, Y0: y, X1: x + w, Y1: y + h}
		outer.clipRect = &r
	}
	return outer.finish()
}

// use instantiates the referenced element.
func (b *builder) use(n *node, s *cstyle, ctx *paintCtx) rnode {
	id, ok := hrefFragment(n.href())
	if !ok {
		return nil
	}
	ref := b.d.ids[id]
	if ref == nil || ref.name == "" || ref.name[0] == '!' {
		return nil
	}
	for p := n; p != nil; p = p.parent { // a use inside what it references
		if p == ref {
			return nil
		}
	}
	if !b.enter(ref) {
		return nil
	}
	defer b.leave(ref)
	x, y := b.len(s, n, "x", axisX, 0), b.len(s, n, "y", axisY, 0)
	uw, okw := b.lenAuto(s, n, "width", axisX)
	uh, okh := b.lenAuto(s, n, "height", axisY)
	if okw && uw < 0 || okh && uh < 0 {
		return nil
	}
	// The instance tree's context element is the use.
	uctx := &paintCtx{fill: &ctxPaint{spec: s.fill, s: s, outer: ctx}, stroke: &ctxPaint{spec: s.stroke, s: s, outer: ctx}}
	var content rnode
	switch ref.name {
	case "symbol":
		if !conditionsPass(ref) {
			return nil
		}
		rs := computeStyle(s, ref)
		w, h := b.vpW, b.vpH
		if v, ok := b.lenAuto(&rs, ref, "width", axisX); ok {
			w = v
		}
		if v, ok := b.lenAuto(&rs, ref, "height", axisY); ok {
			h = v
		}
		if okw {
			w = uw
		}
		if okh {
			h = uh
		}
		sx, sy := b.len(&rs, ref, "x", axisX, 0), b.len(&rs, ref, "y", axisY, 0)
		if rs.displayNone {
			return nil
		}
		content = b.viewportGroup(ref, &rs, uctx, sx, sy, w, h, ref)
		if content != nil {
			content = b.wrap(ref, &rs, content)
		}
	case "svg":
		if !conditionsPass(ref) {
			return nil
		}
		rs := computeStyle(s, ref)
		if rs.displayNone {
			return nil
		}
		ww, hh := -1.0, -1.0
		if okw {
			ww = uw
		}
		if okh {
			hh = uh
		}
		content = b.nestedSVG(ref, &rs, uctx, ww, hh, true)
		if content != nil {
			content = b.wrap(ref, &rs, content)
		}
	default:
		content = b.buildNode(ref, s, uctx)
	}
	if content == nil {
		return nil
	}
	if x == 0 && y == 0 {
		return content
	}
	return (&rgroup{m: vraster.Translate(x, y), opacity: 1, kids: []rnode{content}}).finish()
}

// shape builds a basic shape or path with its paints and markers.
func (b *builder) shape(n *node, s *cstyle, ctx *paintCtx) rnode {
	path, cmds := b.shapePath(s, n)
	if path == nil || path.Empty() {
		return nil
	}
	bb := path.Bounds()
	p := &rpath{path: path, rule: s.fillRule, order: s.paintOrder, crisp: s.crisp, bb: bb, vb: bb}
	if !s.visible {
		// Invisible shapes paint nothing but keep their box for their
		// parents' objectBoundingBox units.
		p.order = [3]byte{}
		return p
	}
	p.fill = b.resolvePaint(s.fill, s, s.fillOpacity, bb, true, ctx, true)
	if p.fill != nil {
		p.fill.paint.Opacity = float32(s.fillOpacity) * p.fill.paint.Opacity
	}
	if st := b.strokeOf(s, n, path, bb, ctx); st != nil {
		p.stroke = st
		p.vb = strokeBounds(bb, st)
	}
	if markable(n.name) {
		if m := b.markers(n, s, path, cmds, p, ctx); m != nil {
			p.markers = m
			p.vb = p.vb.Union(m.vbox())
		}
	}
	return p
}

func markable(name string) bool {
	switch name {
	case "path", "line", "polyline", "polygon":
		return true
	}
	return false
}

func strokeBounds(bb vraster.Rect, st *rstroke) vraster.Rect {
	d := st.st.Width / 2 * math.Max(math.Sqrt2, st.st.MiterLimit)
	if st.st.Join != vraster.JoinMiter {
		d = st.st.Width / 2 * math.Sqrt2
	}
	return bb.Inset(d + 1)
}

// strokeOf resolves the stroke (nil for none / zero width).
func (b *builder) strokeOf(s *cstyle, n *node, path *vraster.Path, bb vraster.Rect, ctx *paintCtx) *rstroke {
	if s.stroke.kind == paintNone {
		return nil
	}
	lc := b.lc(s)
	w := lc.resolve(s.strokeWidth, axisDiag)
	if w <= 0 {
		return nil
	}
	paint := b.resolvePaint(s.stroke, s, s.strokeOpacity, bb, true, ctx, false)
	if paint == nil {
		return nil
	}
	paint.paint.Opacity *= float32(s.strokeOpacity)
	st := &rstroke{paint: *paint, nonScaling: s.nonScalingStroke}
	st.st = vraster.Stroke{Width: w, Cap: s.lineCap, Join: s.lineJoin, MiterLimit: s.miterLimit}
	if len(s.dash) > 0 {
		dash := make([]float64, 0, len(s.dash)*2)
		var sum float64
		valid := true
		for _, l := range s.dash {
			v := lc.resolve(l, axisDiag)
			if v < 0 {
				valid = false
			}
			dash = append(dash, v)
			sum += v
		}
		if len(dash)%2 == 1 {
			dash = append(dash, dash...)
		}
		if valid && sum > 0 {
			scale := 1.0
			if pl, ok := n.attr("pathLength"); ok {
				if v, ok := parseNumber(pl); ok && v > 0 {
					scale = pathLength(path) / v
				}
			}
			if scale != 1 {
				for i := range dash {
					dash[i] *= scale
				}
			}
			st.st.Dash = dash
			st.st.DashOffset = lc.resolve(s.dashOffset, axisDiag) * scale
		}
	}
	return st
}
