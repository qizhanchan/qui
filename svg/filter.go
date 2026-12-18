package svg

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// Filters (Filter Effects 1). build resolves a filter value into steps —
// one per url(#filter) or filter function — whose primitives carry their
// parameters in the filtered element's user space; filter_render.go runs
// them on premultiplied float buffers in filter space.

type rfilter struct {
	region vraster.Rect // union of the steps' regions, user space
	steps  []*fstep
}

type fstep struct {
	region vraster.Rect
	prims  []*fprim
}

type fkind uint8

const (
	fBlend fkind = iota
	fColorMatrix
	fComponentTransfer
	fComposite
	fConvolve
	fDiffuse
	fSpecular
	fDisplacement
	fDropShadow
	fFlood
	fBlur
	fImage
	fMerge
	fMorphology
	fOffset
	fTile
	fTurbulence
	fPassThrough // an invalid primitive: its input unchanged
	fEmpty       // a primitive that produces transparent black
)

// input names
const (
	inPrevious = -1
	inSource   = -2
	inAlpha    = -3
)

type fprim struct {
	kind   fkind
	in     []int // indexes of earlier primitives, or inPrevious/inSource/inAlpha
	sub    vraster.Rect
	linear bool // color-interpolation-filters: linearRGB

	// parameters (user space)
	mode       vraster.BlendMode
	matrix     []float64 // color matrix 20 values / convolution kernel
	funcs      [4]transferFn
	op         string
	k          [4]float64
	order      [2]int
	divisor    float64
	bias       float64
	target     [2]int
	edge       string
	preserveA  bool
	dx, dy     float64
	sdx, sdy   float64 // std deviation
	color      vraster.Color
	rx, ry     float64 // morphology radius
	scale      float64 // displacement
	chanX      int
	chanY      int
	light      *flight
	surface    float64
	constant   float64
	exponent   float64
	lightColor vraster.Color
	baseFX     float64
	baseFY     float64
	octaves    int
	seed       float64
	stitch     bool
	fractal    bool
	image      rnode         // feImage content, user space
	tileSrc    *vraster.Rect // feTile: the input's subregion
}

type transferFn struct {
	kind                string // identity, table, discrete, linear, gamma
	table               []float64
	slope, intercept    float64
	amplitude, exponent float64
	offset              float64
}

type flight struct {
	kind          string // distant, point, spot
	azimuth, elev float64
	x, y, z       float64
	px, py, pz    float64 // pointsAt
	spotExp       float64
	cone          float64
	hasCone       bool
}

// buildFilter resolves a filter value. render false means the element is
// not rendered; a nil filter with render true means draw it unfiltered.
func (b *builder) buildFilter(n *node, s *cstyle, v string, content rnode) (*rfilter, bool) {
	bb, hasBB := content.bbox()
	f := &rfilter{}
	for _, item := range splitFilterList(v) {
		var st *fstep
		var ok bool
		if strings.HasPrefix(strings.ToLower(item), "url(") {
			id, okID := urlFragment(item)
			ref := b.d.ids[id]
			if !okID || ref == nil || ref.name != "filter" || !b.available(ref, true) {
				continue // a reference to nothing is skipped
			}
			st, ok = b.filterElement(ref, s, bb, hasBB)
		} else {
			var valid bool
			st, valid = b.filterFunction(item, s, bb, hasBB, content)
			if !valid {
				return nil, true // an invalid filter value is dropped
			}
			ok = true
		}
		if !ok {
			return nil, false
		}
		if st == nil {
			continue
		}
		f.steps = append(f.steps, st)
		f.region = f.region.Union(st.region)
	}
	if len(f.steps) == 0 {
		return nil, true
	}
	return f, true
}

// splitFilterList splits a filter value into url() and function items.
func splitFilterList(v string) []string {
	var out []string
	v = strings.TrimSpace(v)
	for v != "" {
		open := strings.IndexByte(v, '(')
		if open < 0 {
			out = append(out, v)
			break
		}
		end := matchParen(v, open)
		if end < 0 {
			out = append(out, v)
			break
		}
		out = append(out, strings.TrimSpace(v[:end+1]))
		v = strings.TrimSpace(v[end+1:])
	}
	return out
}

// filterElement resolves a <filter>; ok false means the element is not
// rendered.
func (b *builder) filterElement(ref *node, s *cstyle, bb vraster.Rect, hasBB bool) (*fstep, bool) {
	// Chrome does not follow href on <filter> (SVG 2 dropped it).
	chain := []*node{ref}
	fs := b.domStyle(ref)
	obb := unitsOBB(chain, "filterUnits", true)
	primOBB := unitsOBB(chain, "primitiveUnits", false)
	validBB := hasBB && bb.X1-bb.X0 > 0 && bb.Y1-bb.Y0 > 0
	if (obb || primOBB) && !validBB {
		return nil, false
	}
	x := b.coord(chain, "x", "-10%", obb, axisX, fs)
	y := b.coord(chain, "y", "-10%", obb, axisY, fs)
	w := b.coord(chain, "width", "120%", obb, axisX, fs)
	h := b.coord(chain, "height", "120%", obb, axisY, fs)
	if obb {
		bw, bh := bb.X1-bb.X0, bb.Y1-bb.Y0
		x, y, w, h = bb.X0+x*bw, bb.Y0+y*bh, w*bw, h*bh
	}
	if w <= 0 || h <= 0 {
		return nil, false
	}
	st := &fstep{region: vraster.Rect{X0: x, Y0: y, X1: x + w, Y1: y + h}}
	var owner *node
	for _, n := range chain {
		if len(n.elems()) > 0 {
			owner = n
			break
		}
	}
	if owner == nil {
		return nil, false // no primitives: the element is not rendered
	}
	names := map[string]int{}
	pc := &primCtx{b: b, bb: bb, obb: primOBB, region: st.region, names: names}
	for _, k := range owner.elems() {
		p, ok := pc.primitive(k, len(st.prims), st.prims)
		if !ok {
			continue // not a filter primitive
		}
		if r, has := k.attr("result"); has && strings.TrimSpace(r) != "" {
			names[strings.TrimSpace(r)] = len(st.prims)
		}
		st.prims = append(st.prims, p)
	}
	if len(st.prims) == 0 {
		return nil, false
	}
	return st, true
}

type primCtx struct {
	b      *builder
	bb     vraster.Rect
	obb    bool
	region vraster.Rect
	names  map[string]int
}

// num reads a number attribute in primitive units along axis (OBB:
// fraction of the box).
func (pc *primCtx) scaleX(v float64) float64 {
	if pc.obb {
		return v * (pc.bb.X1 - pc.bb.X0)
	}
	return v
}

func (pc *primCtx) scaleY(v float64) float64 {
	if pc.obb {
		return v * (pc.bb.Y1 - pc.bb.Y0)
	}
	return v
}

func (pc *primCtx) input(n *node, attr string, idx int) int {
	v, ok := n.attr(attr)
	v = strings.TrimSpace(v)
	if !ok || v == "" {
		if idx == 0 {
			return inSource
		}
		return inPrevious
	}
	switch v {
	case "SourceGraphic":
		return inSource
	case "SourceAlpha":
		return inAlpha
	}
	if i, ok := pc.names[v]; ok {
		return i
	}
	// unknown or unsupported (BackgroundImage, FillPaint…): the default
	if idx == 0 {
		return inSource
	}
	return inPrevious
}

func attrNum(n *node, name string, def float64) float64 {
	v, ok := n.attr(name)
	if !ok {
		return def
	}
	f, ok := parseNumber(v)
	if !ok {
		return def
	}
	return f
}

// numberPair reads "a [b]".
func numberPair(n *node, name string, def float64) (float64, float64, bool) {
	v, ok := n.attr(name)
	if !ok {
		return def, def, true
	}
	nums, ok := parseNumbers(v)
	if !ok || len(nums) == 0 || len(nums) > 2 {
		return def, def, false
	}
	if len(nums) == 1 {
		return nums[0], nums[0], true
	}
	return nums[0], nums[1], true
}

// subregion resolves x / y / width / height of a primitive; defaults come
// from the union of its inputs' subregions (or the filter region).
func (pc *primCtx) subregion(n *node, def vraster.Rect, s *cstyle) vraster.Rect {
	r := def
	get := func(name string, ax axis) (float64, bool) {
		v, ok := n.attr(name)
		if !ok {
			return 0, false
		}
		l, ok := parseLength(v)
		if !ok {
			return 0, false
		}
		if pc.obb {
			f := l.v
			if l.u == uPercent {
				f /= 100
			}
			if ax == axisX {
				return f * (pc.bb.X1 - pc.bb.X0), true
			}
			return f * (pc.bb.Y1 - pc.bb.Y0), true
		}
		return pc.b.lc(s).resolve(l, ax), true
	}
	if x, ok := get("x", axisX); ok {
		if pc.obb {
			x += pc.bb.X0
		}
		w := r.X1 - r.X0
		r.X0, r.X1 = x, x+w
	}
	if y, ok := get("y", axisY); ok {
		if pc.obb {
			y += pc.bb.Y0
		}
		h := r.Y1 - r.Y0
		r.Y0, r.Y1 = y, y+h
	}
	if w, ok := get("width", axisX); ok {
		r.X1 = r.X0 + w
	}
	if h, ok := get("height", axisY); ok {
		r.Y1 = r.Y0 + h
	}
	return r
}

// primitive builds one filter primitive (ok false: not a primitive).
func (pc *primCtx) primitive(n *node, idx int, prev []*fprim) (*fprim, bool) {
	s := pc.b.domStyle(n)
	p := &fprim{linear: s.filtersLinearRGB}
	inputs := 1
	switch n.name {
	case "feBlend":
		p.kind = fBlend
		inputs = 2
		mode := strings.TrimSpace(n.attrOr("mode", "normal"))
		if mode != "plus-lighter" { // a CSS blend mode, not a composite one
			p.mode, _ = vraster.BlendByName(mode)
		}
	case "feColorMatrix":
		p.kind = fColorMatrix
		p.matrix = colorMatrix(n)
	case "feComponentTransfer":
		p.kind = fComponentTransfer
		for i := range p.funcs {
			p.funcs[i].kind = "identity"
		}
		for _, k := range n.elems() {
			ch := map[string]int{"feFuncR": 0, "feFuncG": 1, "feFuncB": 2, "feFuncA": 3}
			if c, ok := ch[k.name]; ok {
				p.funcs[c] = parseTransfer(k)
			}
		}
	case "feComposite":
		p.kind = fComposite
		inputs = 2
		p.op = strings.TrimSpace(n.attrOr("operator", "over"))
		for i, name := range []string{"k1", "k2", "k3", "k4"} {
			p.k[i] = attrNum(n, name, 0)
		}
	case "feConvolveMatrix":
		p.kind = fConvolve
		if !pc.convolve(n, p) {
			p.kind = fEmpty
		}
	case "feDiffuseLighting", "feSpecularLighting":
		p.kind = fDiffuse
		if n.name == "feSpecularLighting" {
			p.kind = fSpecular
			p.constant = attrNum(n, "specularConstant", 1)
			// Skia pins the shininess to [1, 128]
			p.exponent = math.Max(1, math.Min(128, attrNum(n, "specularExponent", 1)))
		} else {
			p.constant = attrNum(n, "diffuseConstant", 1)
		}
		p.surface = attrNum(n, "surfaceScale", 1)
		p.lightColor = s.lightingColor
		if s.lightingCurrent {
			p.lightColor = s.color
		}
		for _, k := range n.elems() {
			if l := pc.light(k); l != nil {
				p.light = l
				break
			}
		}
		if p.light == nil {
			p.kind = fEmpty
		}
	case "feDisplacementMap":
		p.kind = fDisplacement
		inputs = 2
		sc := attrNum(n, "scale", 0)
		p.scale = sc
		ch := map[string]int{"R": 0, "G": 1, "B": 2, "A": 3}
		p.chanX, p.chanY = 3, 3
		if c, ok := ch[strings.TrimSpace(n.attrOr("xChannelSelector", "A"))]; ok {
			p.chanX = c
		}
		if c, ok := ch[strings.TrimSpace(n.attrOr("yChannelSelector", "A"))]; ok {
			p.chanY = c
		}
	case "feDropShadow":
		p.kind = fDropShadow
		p.dx, p.dy = pc.scaleX(attrNum(n, "dx", 2)), pc.scaleY(attrNum(n, "dy", 2))
		sx, sy, ok := numberPair(n, "stdDeviation", 2)
		if !ok || sx < 0 || sy < 0 {
			p.kind = fPassThrough
		}
		p.sdx, p.sdy = pc.scaleX(sx), pc.scaleY(sy)
		p.color = s.floodColor
		if s.floodCurrent {
			p.color = s.color
		}
		p.color.A *= float32(s.floodOpacity)
	case "feFlood":
		p.kind = fFlood
		inputs = 0
		p.color = s.floodColor
		if s.floodCurrent {
			p.color = s.color
		}
		p.color.A *= float32(s.floodOpacity)
	case "feGaussianBlur":
		p.kind = fBlur
		sx, sy, ok := numberPair(n, "stdDeviation", 0)
		if !ok || sx < 0 || sy < 0 {
			p.kind = fPassThrough
		}
		p.sdx, p.sdy = pc.scaleX(sx), pc.scaleY(sy)
		p.edge = strings.TrimSpace(n.attrOr("edgeMode", "none"))
	case "feImage":
		p.kind = fImage
		inputs = 0
		p.image = pc.feImage(n, s)
	case "feMerge":
		p.kind = fMerge
		inputs = 0
		for _, k := range n.elems() {
			if k.name == "feMergeNode" {
				p.in = append(p.in, pc.input(k, "in", idx))
			}
		}
		if len(p.in) == 0 {
			p.kind = fEmpty
		}
	case "feMorphology":
		p.kind = fMorphology
		p.op = strings.TrimSpace(n.attrOr("operator", "erode"))
		rx, ry, ok := numberPair(n, "radius", 0)
		if v, has := n.attr("radius"); has && strings.TrimSpace(v) == "" {
			ok = false
		}
		if !ok || rx <= 0 || ry <= 0 {
			p.kind = fPassThrough // a negative, zero or bad radius disables it
		}
		p.rx, p.ry = pc.scaleX(rx), pc.scaleY(ry)
	case "feOffset":
		p.kind = fOffset
		p.dx, p.dy = pc.scaleX(attrNum(n, "dx", 0)), pc.scaleY(attrNum(n, "dy", 0))
	case "feTile":
		p.kind = fTile
	case "feTurbulence":
		p.kind = fTurbulence
		inputs = 0
		fx, fy, ok := numberPair(n, "baseFrequency", 0)
		if !ok || fx < 0 || fy < 0 {
			p.kind = fEmpty
		}
		p.baseFX, p.baseFY = fx, fy
		if pc.obb {
			// baseFrequency is per user unit; in bbox units it scales by
			// the box.
			if w := pc.bb.X1 - pc.bb.X0; w > 0 {
				p.baseFX /= w
			}
			if h := pc.bb.Y1 - pc.bb.Y0; h > 0 {
				p.baseFY /= h
			}
		}
		p.octaves = int(attrNum(n, "numOctaves", 1))
		p.seed = attrNum(n, "seed", 0)
		p.stitch = strings.TrimSpace(n.attrOr("stitchTiles", "noStitch")) == "stitch"
		p.fractal = strings.TrimSpace(n.attrOr("type", "turbulence")) == "fractalNoise"
	default:
		return nil, false
	}
	if p.kind != fMerge {
		if inputs >= 1 {
			p.in = append(p.in, pc.input(n, "in", idx))
		}
		if inputs == 2 {
			p.in = append(p.in, pc.input(n, "in2", idx))
		}
	}
	// default subregion: union of the inputs' subregions, the filter
	// region for none / the standard inputs
	def := vraster.Rect{}
	for _, in := range p.in {
		r := pc.region
		switch {
		case in >= 0:
			r = prev[in].sub
		case in == inPrevious && idx > 0:
			r = prev[idx-1].sub
		}
		def = def.Union(r)
	}
	if def.Empty() || n.name == "feTile" {
		def = pc.region
	}
	if p.kind == fTile && len(p.in) == 1 {
		r := pc.region
		switch in := p.in[0]; {
		case in >= 0:
			r = prev[in].sub
		case in == inPrevious && idx > 0:
			r = prev[idx-1].sub
		}
		p.tileSrc = &r
	}
	p.sub = pc.subregion(n, def, s)
	if p.sub.X1 <= p.sub.X0 || p.sub.Y1 <= p.sub.Y0 {
		p.kind = fEmpty
	}
	return p, true
}

func colorMatrix(n *node) []float64 {
	id := []float64{1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0}
	typ := strings.TrimSpace(n.attrOr("type", "matrix"))
	vals, okv := n.attr("values")
	nums, okn := parseNumbers(vals)
	switch typ {
	case "matrix":
		if okv && okn && len(nums) == 20 {
			return nums
		}
		return id
	case "saturate":
		sv := 1.0
		if okv {
			if !okn || len(nums) != 1 {
				return id
			}
			sv = nums[0]
		}
		return saturateMatrix(sv)
	case "hueRotate":
		a := 0.0
		if okv && okn && len(nums) == 1 {
			a = nums[0]
		}
		return hueRotateMatrix(a)
	case "luminanceToAlpha":
		return []float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0.2125, 0.7154, 0.0721, 0, 0}
	}
	// an unknown type is the default, matrix
	if okv && okn && len(nums) == 20 {
		return nums
	}
	return id
}

func saturateMatrix(s float64) []float64 {
	return []float64{
		0.213 + 0.787*s, 0.715 - 0.715*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 + 0.285*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 - 0.715*s, 0.072 + 0.928*s, 0, 0,
		0, 0, 0, 1, 0}
}

func hueRotateMatrix(deg float64) []float64 {
	r := deg * math.Pi / 180
	c, s := math.Cos(r), math.Sin(r)
	return []float64{
		0.213 + c*0.787 - s*0.213, 0.715 - c*0.715 - s*0.715, 0.072 - c*0.072 + s*0.928, 0, 0,
		0.213 - c*0.213 + s*0.143, 0.715 + c*0.285 + s*0.140, 0.072 - c*0.072 - s*0.283, 0, 0,
		0.213 - c*0.213 - s*0.787, 0.715 - c*0.715 + s*0.715, 0.072 + c*0.928 + s*0.072, 0, 0,
		0, 0, 0, 1, 0}
}

func parseTransfer(n *node) transferFn {
	f := transferFn{kind: strings.TrimSpace(n.attrOr("type", "identity")), slope: 1, amplitude: 1, exponent: 1}
	if v, ok := n.attr("tableValues"); ok {
		f.table, _ = parseNumbers(v)
	}
	f.slope = attrNum(n, "slope", 1)
	f.intercept = attrNum(n, "intercept", 0)
	f.amplitude = attrNum(n, "amplitude", 1)
	f.exponent = attrNum(n, "exponent", 1)
	f.offset = attrNum(n, "offset", 0)
	switch f.kind {
	case "table", "discrete":
		if len(f.table) == 0 {
			f.kind = "identity"
		}
	case "linear", "gamma":
	default:
		f.kind = "identity"
	}
	return f
}

func (pc *primCtx) convolve(n *node, p *fprim) bool {
	ox, oy := 3, 3
	if v, ok := n.attr("order"); ok {
		nums, ok := parseNumbers(v)
		if !ok || len(nums) == 0 || len(nums) > 2 {
			return false
		}
		ox = int(nums[0])
		oy = ox
		if len(nums) == 2 {
			oy = int(nums[1])
		}
		if float64(ox) != nums[0] || ox < 1 || oy < 1 || (len(nums) == 2 && float64(oy) != nums[1]) {
			return false
		}
	}
	km, ok := n.attr("kernelMatrix")
	if !ok {
		return false
	}
	k, ok := parseNumbers(km)
	if !ok || len(k) != ox*oy {
		return false
	}
	p.order = [2]int{ox, oy}
	p.matrix = k
	sum := 0.0
	for _, v := range k {
		sum += v
	}
	p.divisor = sum
	if v, ok := n.attr("divisor"); ok {
		if d, ok := parseNumber(v); ok && d != 0 {
			p.divisor = d // zero is an error: the default stays
		}
	}
	if p.divisor == 0 {
		p.divisor = 1
	}
	p.bias = attrNum(n, "bias", 0)
	p.target = [2]int{ox / 2, oy / 2}
	if v, ok := n.attr("targetX"); ok {
		t, ok := parseNumber(v)
		if !ok || t < 0 || int(t) >= ox {
			return false
		}
		p.target[0] = int(t)
	}
	if v, ok := n.attr("targetY"); ok {
		t, ok := parseNumber(v)
		if !ok || t < 0 || int(t) >= oy {
			return false
		}
		p.target[1] = int(t)
	}
	p.edge = strings.TrimSpace(n.attrOr("edgeMode", "duplicate"))
	p.preserveA = strings.TrimSpace(n.attrOr("preserveAlpha", "false")) == "true"
	return true
}

func (pc *primCtx) light(k *node) *flight {
	l := &flight{}
	switch k.name {
	case "feDistantLight":
		l.kind = "distant"
		l.azimuth = attrNum(k, "azimuth", 0)
		l.elev = attrNum(k, "elevation", 0)
	case "fePointLight", "feSpotLight":
		l.kind = "point"
		x, y, z := attrNum(k, "x", 0), attrNum(k, "y", 0), attrNum(k, "z", 0)
		if pc.obb {
			bw, bh := pc.bb.X1-pc.bb.X0, pc.bb.Y1-pc.bb.Y0
			x, y = pc.bb.X0+x*bw, pc.bb.Y0+y*bh
			z *= math.Sqrt((bw*bw + bh*bh) / 2)
		}
		l.x, l.y, l.z = x, y, z
		if k.name == "feSpotLight" {
			l.kind = "spot"
			px, py, pz := attrNum(k, "pointsAtX", 0), attrNum(k, "pointsAtY", 0), attrNum(k, "pointsAtZ", 0)
			if pc.obb {
				bw, bh := pc.bb.X1-pc.bb.X0, pc.bb.Y1-pc.bb.Y0
				px, py = pc.bb.X0+px*bw, pc.bb.Y0+py*bh
				pz *= math.Sqrt((bw*bw + bh*bh) / 2)
			}
			l.px, l.py, l.pz = px, py, pz
			l.spotExp = math.Max(1, math.Min(128, attrNum(k, "specularExponent", 1)))
			if v, ok := k.attr("limitingConeAngle"); ok {
				if a, ok := parseNumber(v); ok && a != 0 {
					l.cone, l.hasCone = math.Abs(a), true // 0: no cone
				}
			}
		}
	default:
		return nil
	}
	return l
}

// feImage content: an image file, or (SVG 2) an element rendered like a
// use, in the filtered element's user space.
func (pc *primCtx) feImage(n *node, s *cstyle) rnode {
	href := n.href()
	if id, ok := hrefFragment(href); ok {
		ref := pc.b.d.ids[id]
		if ref == nil || !pc.b.enter(ref) {
			return nil
		}
		defer pc.b.leave(ref)
		parent := &pc.b.root
		if ref.parent != nil {
			parent = pc.b.domStyle(ref.parent)
		}
		content := pc.b.buildNode(ref, parent, nil)
		if content == nil {
			return nil
		}
		// drawn at the subregion's origin (Blink's FEImage)
		sub := pc.subregion(n, pc.region, s)
		return (&rgroup{m: vraster.Translate(sub.X0, sub.Y0), opacity: 1, kids: []rnode{content}}).finish()
	}
	// an image file placed into the subregion by preserveAspectRatio:
	// built as an <image> with the subregion's geometry
	sub := pc.subregion(n, pc.region, s)
	img := &node{name: "image", attrs: []attr{
		{"x", fmtNum(float32(sub.X0))}, {"y", fmtNum(float32(sub.Y0))},
		{"width", fmtNum(float32(sub.X1 - sub.X0))}, {"height", fmtNum(float32(sub.Y1 - sub.Y0))},
		{"href", href}, {"preserveAspectRatio", n.attrOr("preserveAspectRatio", "")},
	}, decl: map[string]declValue{}}
	is := *s
	return pc.b.image(img, &is)
}

// filterFunction maps a CSS filter function onto primitives (sRGB, the
// region is the bbox grown by what the function can spread).
func (b *builder) filterFunction(item string, s *cstyle, bb vraster.Rect, hasBB bool, content rnode) (*fstep, bool) {
	open := strings.IndexByte(item, '(')
	if open < 0 || !strings.HasSuffix(item, ")") {
		return nil, false
	}
	name := strings.ToLower(strings.TrimSpace(item[:open]))
	arg := strings.TrimSpace(item[open+1 : len(item)-1])
	region := content.vbox()
	if region.Empty() {
		return nil, true
	}
	amount := func(def float64) (float64, bool) {
		if arg == "" {
			return def, true
		}
		v, ok := parseNumberOrPercent(arg)
		return v, ok && v >= 0
	}
	p := &fprim{in: []int{inSource}, linear: false}
	st := &fstep{}
	switch name {
	case "blur":
		sd := 0.0
		if arg != "" {
			l, ok := parseLength(arg)
			if !ok || l.v < 0 || l.u == uPercent || (l.u == uNone && l.v != 0) {
				return nil, false
			}
			sd = b.lc(s).resolve(l, axisX)
		}
		p.kind, p.sdx, p.sdy, p.edge = fBlur, sd, sd, "none"
		region = region.Inset(3 * sd)
	case "drop-shadow":
		dx, dy, sd, c, ok := b.parseDropShadow(arg, s)
		if !ok {
			return nil, false
		}
		p.kind, p.dx, p.dy, p.sdx, p.sdy, p.color = fDropShadow, dx, dy, sd, sd, c
		grown := region.Inset(3 * sd)
		grown.X0, grown.X1 = grown.X0+math.Min(0, dx), grown.X1+math.Max(0, dx)
		grown.Y0, grown.Y1 = grown.Y0+math.Min(0, dy), grown.Y1+math.Max(0, dy)
		region = region.Union(grown)
	case "grayscale", "sepia", "saturate", "hue-rotate", "invert", "opacity", "brightness", "contrast":
		var v float64
		ok := true
		if name == "hue-rotate" {
			v = 0
			if arg != "" {
				v, ok = parseAngle(arg)
			}
		} else {
			def := 1.0
			v, ok = amount(def)
			if name == "grayscale" || name == "sepia" || name == "invert" || name == "opacity" {
				v = math.Min(v, 1)
			}
		}
		if !ok {
			return nil, false
		}
		switch name {
		case "grayscale":
			p.kind = fColorMatrix
			p.matrix = []float64{
				0.2126 + 0.7874*(1-v), 0.7152 - 0.7152*(1-v), 0.0722 - 0.0722*(1-v), 0, 0,
				0.2126 - 0.2126*(1-v), 0.7152 + 0.2848*(1-v), 0.0722 - 0.0722*(1-v), 0, 0,
				0.2126 - 0.2126*(1-v), 0.7152 - 0.7152*(1-v), 0.0722 + 0.9278*(1-v), 0, 0,
				0, 0, 0, 1, 0}
		case "sepia":
			p.kind = fColorMatrix
			p.matrix = []float64{
				0.393 + 0.607*(1-v), 0.769 - 0.769*(1-v), 0.189 - 0.189*(1-v), 0, 0,
				0.349 - 0.349*(1-v), 0.686 + 0.314*(1-v), 0.168 - 0.168*(1-v), 0, 0,
				0.272 - 0.272*(1-v), 0.534 - 0.534*(1-v), 0.131 + 0.869*(1-v), 0, 0,
				0, 0, 0, 1, 0}
		case "saturate":
			p.kind, p.matrix = fColorMatrix, saturateMatrix(v)
		case "hue-rotate":
			p.kind, p.matrix = fColorMatrix, hueRotateMatrix(v)
		default:
			p.kind = fComponentTransfer
			for i := range p.funcs {
				p.funcs[i].kind = "identity"
			}
			switch name {
			case "invert":
				for i := 0; i < 3; i++ {
					p.funcs[i] = transferFn{kind: "table", table: []float64{v, 1 - v}}
				}
			case "opacity":
				p.funcs[3] = transferFn{kind: "table", table: []float64{0, v}}
			case "brightness":
				for i := 0; i < 3; i++ {
					p.funcs[i] = transferFn{kind: "linear", slope: v}
				}
			case "contrast":
				for i := 0; i < 3; i++ {
					p.funcs[i] = transferFn{kind: "linear", slope: v, intercept: -0.5*v + 0.5}
				}
			}
		}
	default:
		return nil, false
	}
	st.region = region
	p.sub = region
	st.prims = []*fprim{p}
	return st, true
}

func parseAngle(s string) (float64, bool) {
	i := numberPrefix(s)
	if i == 0 {
		return 0, false
	}
	v, ok := parseNumber(s[:i])
	if !ok {
		return 0, false
	}
	switch strings.ToLower(s[i:]) {
	case "deg":
		return v, true
	case "rad":
		return v * 180 / math.Pi, true
	case "grad":
		return v * 0.9, true
	case "turn":
		return v * 360, true
	case "":
		return v, v == 0
	}
	return 0, false
}

// parseDropShadow reads "[color] dx dy [blur] [color]".
func (b *builder) parseDropShadow(arg string, s *cstyle) (dx, dy, sd float64, c vraster.Color, ok bool) {
	c = s.color
	var lens []float64
	for _, tok := range splitTopLevel(arg, ' ') {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if l, ok := parseLength(tok); ok && l.u != uPercent {
			lens = append(lens, b.lc(s).resolve(l, axisX))
			continue
		}
		if strings.EqualFold(tok, "currentcolor") {
			c = s.color
			continue
		}
		cc, okc := parseColor(tok)
		if !okc {
			return 0, 0, 0, c, false
		}
		c = cc
	}
	if len(lens) < 2 || len(lens) > 3 {
		return 0, 0, 0, c, false
	}
	dx, dy = lens[0], lens[1]
	if len(lens) == 3 {
		if lens[2] < 0 {
			return 0, 0, 0, c, false
		}
		sd = lens[2] / 2
	}
	return dx, dy, sd, c, true
}
