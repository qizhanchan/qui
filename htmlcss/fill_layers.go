package htmlcss

import (
	"image"
	"math"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Background layers (css-backgrounds-3 §3, RFC 0006 P7 / audit 05 S6):
// one fillLayer per comma-separated background-image entry, each with its
// own size, position, repeat, origin and clip — the shape of Blink's
// FillLayer chain. The longhand lists cycle to the number of images; the
// background color is painted inside the bottom layer's clip.

// fillRepeat is one axis of background-repeat.
type fillRepeat uint8

const (
	fillRepeatOn fillRepeat = iota
	fillRepeatOff
	fillRepeatSpace
	fillRepeatRound
)

type fillLayer struct {
	grad       *gradientSpec
	url        string
	size       maskSpec // size / sizeW / sizeH only
	posX, posY lenPct
	repX, repY fillRepeat
	origin     string // positioning area: border-box, padding-box, content-box
	clip       string // painting area: border-box, padding-box, content-box, text
	// blend is the layer's background-blend-mode: how it blends with the
	// layers and color below it.
	blend qui.BlendMode
	// attach is background-attachment: scroll (""), fixed or local.
	attach string
}

// fillLayers is an element's background image layers, first (top) first.
type fillLayers struct {
	layers []fillLayer
	// colorClip is the painting area of the background color: the bottom
	// layer's background-clip.
	colorClip string
}

// fillListProps are the background longhands that take one value per layer.
var fillListProps = []string{"image", "position", "position-x", "position-y", "size",
	"repeat", "origin", "clip", "attachment", "blend-mode"}

// parseFillLayers builds the layers from the background shorthand and
// longhands in m (a longhand surviving with the shorthand was declared
// after it, so it wins). nil when no layer has an image and the color
// clip is the default border box.
func parseFillLayers(m map[string]string, fs float32) *fillLayers {
	lists := map[string][]string{}
	if v, ok := m["background"]; ok && cssWideKeyword(v) == "" {
		for _, layer := range splitTopLevel(v, ',') {
			l := parseBackgroundLayer(layer)
			for _, p := range []string{"image", "position", "size", "repeat", "origin", "clip", "attachment"} {
				lists[p] = append(lists[p], l[p])
			}
		}
	}
	for _, p := range fillListProps {
		if v, ok := m["background-"+p]; ok && cssWideKeyword(v) == "" {
			var vals []string
			for _, part := range splitTopLevel(v, ',') {
				vals = append(vals, strings.TrimSpace(part))
			}
			lists[p] = vals
			if p == "position" {
				delete(lists, "position-x")
				delete(lists, "position-y")
			}
		}
	}
	images := lists["image"]
	if len(images) == 0 {
		images = []string{"none"}
	}
	at := func(prop string, i int, def string) string {
		l := lists[prop]
		if len(l) == 0 {
			return def
		}
		if v := l[i%len(l)]; v != "" {
			return v
		}
		return def
	}
	out := &fillLayers{}
	any := false
	for i, img := range images {
		var l fillLayer
		if g, ok := parseGradient(img); ok {
			l.grad, any = g, true
		} else if u, ok := imageSetURL(img, devicePixelRatio()); ok {
			l.url, any = u, true
		} else if u, ok := parseCSSURL(img); ok {
			l.url, any = u, true
		}
		l.size.setSize(at("size", i, "auto"), fs)
		pos := strings.Fields(strings.ToLower(at("position", i, "0% 0%")))
		if x, y, ok := parsePosition(pos, fs); ok {
			l.posX, l.posY = x, y
		}
		if v := at("position-x", i, ""); v != "" {
			if x, _, ok := parsePosition(append(strings.Fields(strings.ToLower(v)), "top"), fs); ok {
				l.posX = x
			}
		}
		if v := at("position-y", i, ""); v != "" {
			if _, y, ok := parsePosition(append([]string{"left"}, strings.Fields(strings.ToLower(v))...), fs); ok {
				l.posY = y
			}
		}
		l.repX, l.repY = parseFillRepeat(at("repeat", i, "repeat"))
		l.origin = fillBox(at("origin", i, "padding-box"), "padding-box")
		l.clip = fillBox(at("clip", i, "border-box"), "border-box")
		l.blend, _ = qui.BlendModeByName(strings.ToLower(at("blend-mode", i, "normal")))
		switch a := strings.ToLower(strings.TrimSpace(at("attachment", i, "scroll"))); a {
		case "fixed", "local":
			l.attach = a
		}
		out.layers = append(out.layers, l)
	}
	out.colorClip = out.layers[len(out.layers)-1].clip
	if !any && (out.colorClip == "border-box" || out.colorClip == "text") {
		return nil
	}
	return out
}

func fillBox(v, def string) string {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "border-box", "padding-box", "content-box", "text":
		return v
	}
	return def
}

// parseFillRepeat reads background-repeat's one- or two-keyword form.
func parseFillRepeat(v string) (fillRepeat, fillRepeat) {
	kw := func(s string) fillRepeat {
		switch s {
		case "no-repeat":
			return fillRepeatOff
		case "space":
			return fillRepeatSpace
		case "round":
			return fillRepeatRound
		}
		return fillRepeatOn
	}
	f := strings.Fields(strings.ToLower(v))
	switch {
	case len(f) == 2:
		return kw(f[0]), kw(f[1])
	case len(f) == 1 && f[0] == "repeat-x":
		return fillRepeatOn, fillRepeatOff
	case len(f) == 1 && f[0] == "repeat-y":
		return fillRepeatOff, fillRepeatOn
	case len(f) == 1:
		return kw(f[0]), kw(f[0])
	}
	return fillRepeatOn, fillRepeatOn
}

// parseBackgroundLayer splits one layer of the background shorthand into
// its longhand values ("" for an omitted one). A single <box> sets both
// origin and clip; two set origin then clip.
func parseBackgroundLayer(layer string) map[string]string {
	out := map[string]string{}
	layer = strings.Join(splitTopLevel(strings.TrimSpace(layer), '/'), " / ")
	var pos, size, repeat, boxes, clipOnly []string
	afterSlash := false
	for _, tok := range fieldsTopLevel(layer) {
		lt := strings.ToLower(tok)
		switch {
		case lt == "none" && out["image"] == "":
			out["image"] = "none"
		case strings.Contains(lt, "(") && out["image"] == "" && isFillImage(tok):
			out["image"] = tok
		case lt == "/":
			afterSlash = true
		case lt == "repeat" || lt == "no-repeat" || lt == "repeat-x" || lt == "repeat-y" || lt == "space" || lt == "round":
			repeat = append(repeat, lt)
		case lt == "scroll" || lt == "fixed" || lt == "local":
			out["attachment"] = lt
		case lt == "border-box" || lt == "padding-box" || lt == "content-box":
			boxes = append(boxes, lt)
		case lt == "text" || lt == "border-area":
			clipOnly = append(clipOnly, lt)
		case isColorToken(tok):
			// The final layer's color: painted separately.
			out["color"] = tok
		case afterSlash:
			size = append(size, lt)
		default:
			pos = append(pos, lt)
		}
	}
	out["position"] = strings.Join(pos, " ")
	out["size"] = strings.Join(size, " ")
	out["repeat"] = strings.Join(repeat, " ")
	switch {
	case len(clipOnly) > 0:
		// text / border-area set background-clip only; the origin is then
		// the given box, else the border box (css-backgrounds-4).
		out["clip"] = canonicalClip(strings.Join(clipOnly, " "))
		out["origin"] = "border-box"
		if len(boxes) == 1 {
			out["origin"] = boxes[0]
		}
	case len(boxes) == 1:
		out["origin"], out["clip"] = boxes[0], boxes[0]
	case len(boxes) == 2:
		out["origin"], out["clip"] = boxes[0], boxes[1]
	}
	return out
}

func isFillImage(tok string) bool {
	if _, ok := parseGradient(tok); ok {
		return true
	}
	_, ok := parseCSSURL(tok)
	return ok
}

func isColorToken(tok string) bool {
	_, ok := parseColor(tok)
	return ok
}

// bgImage is a loaded background-image url().
type bgImage struct {
	img     image.Image
	natural qui.Size
	ratio   float32
}

// loadBackgroundImage loads (once per URL) a layer's image, rasterizing
// SVG; the first URL also fills the legacy bgImg fields.
func (e *El) loadBackgroundImage(u string) *bgImage {
	if e.media().bgImgs == nil {
		e.mediaMut().bgImgs = map[string]*bgImage{}
	}
	if b, ok := e.media().bgImgs[u]; ok {
		return b
	}
	src := e.loadMaskSource(u)
	w, h, ratio := src.intrinsic()
	b := &bgImage{natural: qui.Size{W: w, H: h}, ratio: ratio}
	if src.raster != nil {
		b.img = src.raster
	}
	if src.vector != nil {
		b.img = rasterizeBackgroundSVG(src.vector)
	}
	if b.img == nil {
		return nil // not loaded (yet): resourceReady retries
	}
	e.media().bgImgs[u] = b
	return b
}

// fillLayerPaint is one layer resolved against the box's bounds.
type fillLayerPaint struct {
	shader       qui.Shader
	tile         qui.Rect // the first tile
	stepX, stepY float32  // tile period along a repeated axis
	repX, repY   bool
	clip         qui.Rect
	radius       float32
	blend        qui.BlendMode
}

// fillLayersShader composites the resolved layers, bottom first. With
// a background-blend-mode in play, base is the background color the
// layers blend with (compositing-1 §7).
type fillLayersShader struct {
	layers []fillLayerPaint
	base   qui.Color
}

func (s fillLayersShader) ColorAt(x, y float32) qui.Color {
	out := s.base
	covered := false
	for i := len(s.layers) - 1; i >= 0; i-- {
		c, ok := s.layers[i].colorAt(x, y)
		if !ok || c.A <= 0 {
			continue
		}
		covered = true
		out = layerOver(out, c, s.layers[i].blend)
	}
	if !covered {
		return qui.Color{} // the background color paints there itself
	}
	return out
}

func (l *fillLayerPaint) colorAt(x, y float32) (qui.Color, bool) {
	a := l.clip
	if x < a.X || x >= a.X+a.W || y < a.Y || y >= a.Y+a.H {
		return qui.Color{}, false
	}
	if r := min(l.radius, min(a.W, a.H)/2); r > 0 {
		cx := max(a.X+r, min(x, a.X+a.W-r))
		cy := max(a.Y+r, min(y, a.Y+a.H-r))
		if (cx != x || cy != y) && outsideCorner(x, y, cx, cy, r) {
			return qui.Color{}, false
		}
	}
	t := l.tile
	if t.W <= 0 || t.H <= 0 {
		return qui.Color{}, false
	}
	var ok bool
	if x, ok = wrapAxis(x, t.X, t.W, l.stepX, l.repX); !ok {
		return qui.Color{}, false
	}
	if y, ok = wrapAxis(y, t.Y, t.H, l.stepY, l.repY); !ok {
		return qui.Color{}, false
	}
	return l.shader.ColorAt(x, y), true
}

// layerOver composites layer color c (straight alpha, with blend mode m)
// over out. One function, not inlined, for the point and the row samplers:
// the compiler may fuse a multiply and an add differently at each place an
// expression is inlined, and the two must give the same bits.
//
//go:noinline
func layerOver(out, c qui.Color, m qui.BlendMode) qui.Color {
	if m != qui.BlendSrcOver && out.A > 0 {
		// Cs' = (1 − αb)·Cs + αb·B(Cb, Cs), then source-over.
		bl := qui.BlendColors(m, [3]float32{c.R, c.G, c.B}, [3]float32{out.R, out.G, out.B})
		c.R = (1-out.A)*c.R + out.A*bl[0]
		c.G = (1-out.A)*c.G + out.A*bl[1]
		c.B = (1-out.A)*c.B + out.A*bl[2]
	}
	alpha := c.A + out.A*(1-c.A)
	return qui.Color{R: (c.R*c.A + out.R*out.A*(1-c.A)) / alpha, G: (c.G*c.A + out.G*out.A*(1-c.A)) / alpha, B: (c.B*c.A + out.B*out.A*(1-c.A)) / alpha, A: alpha}
}

// outsideCorner reports whether (x, y) lies outside the circle of radius r
// around (cx, cy). Not inlined, like layerOver.
//
//go:noinline
func outsideCorner(x, y, cx, cy, r float32) bool {
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) > r*r
}

// wrapAxis maps a coordinate into the first tile along one axis: v as it
// is when the tile does not repeat, otherwise its place in the tile it
// falls in; false when v is in no tile (past a single one, or in the gap
// between spaced ones). Not inlined, like layerOver.
//
//go:noinline
func wrapAxis(v, start, size, step float32, repeat bool) (float32, bool) {
	if repeat {
		off := v - start - float32(math.Floor(float64((v-start)/step)))*step
		return start + off, off < size
	}
	return v, v >= start && v < start+size
}

// ColorsAt implements qui.BatchShader. A rasterizer samples a row at a
// time: what depends only on the row — whether it crosses a layer's clip
// at all, which row of the layer's tile it is — is worked out once per
// layer instead of once per pixel, and the layers are composited pixel by
// pixel with the arithmetic of ColorAt, so the colors are the same.
func (s fillLayersShader) ColorsAt(pts []qui.Point, out []qui.Color) {
	n := len(pts)
	if n == 0 {
		return
	}
	y := pts[0].Y
	for _, p := range pts[1:] {
		if p.Y != y { // not a row (a rotated fill)
			for i, p := range pts {
				out[i] = s.ColorAt(p.X, p.Y)
			}
			return
		}
	}
	var stack [512]bool
	covered := stack[:0]
	if n <= len(stack) {
		covered = stack[:n]
	} else {
		covered = make([]bool, n)
	}
	for i := 0; i < n; i++ {
		out[i] = s.base
	}
	for li := len(s.layers) - 1; li >= 0; li-- {
		l := &s.layers[li]
		a := l.clip
		if y < a.Y || y >= a.Y+a.H {
			continue
		}
		t := l.tile
		if t.W <= 0 || t.H <= 0 {
			continue
		}
		ty, ok := wrapAxis(y, t.Y, t.H, l.stepY, l.repY)
		if !ok {
			continue
		}
		r := min(l.radius, min(a.W, a.H)/2)
		var cy float32
		if r > 0 {
			cy = max(a.Y+r, min(y, a.Y+a.H-r))
		}
		for i := 0; i < n; i++ {
			x := pts[i].X
			if x < a.X || x >= a.X+a.W {
				continue
			}
			if r > 0 {
				cx := max(a.X+r, min(x, a.X+a.W-r))
				if (cx != x || cy != y) && outsideCorner(x, y, cx, cy, r) {
					continue
				}
			}
			tx, ok := wrapAxis(x, t.X, t.W, l.stepX, l.repX)
			if !ok {
				continue
			}
			c := l.shader.ColorAt(tx, ty)
			if c.A <= 0 {
				continue
			}
			covered[i] = true
			out[i] = layerOver(out[i], c, l.blend)
		}
	}
	for i, ok := range covered {
		if !ok {
			out[i] = qui.Color{} // the background color paints there itself
		}
	}
}

// resolveAxis places a tile of size along an axis of the positioning area
// (start, length): its first position, size, period and whether it
// repeats, for each background-repeat keyword (css-backgrounds-3 §3.4).
func resolveAxis(start, length, size float32, pos lenPct, rep fillRepeat) (at, sz, step float32, repeat bool) {
	switch rep {
	case fillRepeatRound:
		if size > 0 && length > 0 {
			n := float32(math.Max(1, math.Round(float64(length/size))))
			size = length / n
		}
		return start + pos.resolve(length-size), size, size, true
	case fillRepeatSpace:
		if size > 0 {
			if n := float32(math.Floor(float64(length / size))); n >= 2 {
				return start, size, size + (length-n*size)/(n-1), true
			}
		}
		return start + pos.resolve(length-size), size, size, false
	case fillRepeatOff:
		return start + pos.resolve(length-size), size, size, false
	}
	return start + pos.resolve(length-size), size, size, true
}

// applyBackgroundImage installs the element's background layers as the
// box's background shader, and the background color's painting area.
func (e *El) applyBackgroundImage(cs *ComputedStyle) {
	e.applyBorderImage(cs)
	if e.media().bgImgSrc == "\x00reload" {
		if e.media().bgImgs != nil {
			e.mediaMut().bgImgs = nil
		}
	}
	fl := cs.bgLayers
	e.Box.BackgroundColorBox = nil
	if fl == nil {
		e.Box.BackgroundShader = nil
		if m := e.mediap; m != nil {
			m.bgImg, m.bgImgSrc = nil, ""
		}
		return
	}
	border, padding, margin := boxEdges(cs)
	if fl.colorClip == "padding-box" || fl.colorClip == "content-box" {
		clip := fl.colorClip
		e.Box.BackgroundColorBox = func(b qui.Rect) qui.Rect { return referenceBox(b, clip, border, padding, margin) }
	}
	type resolved struct {
		l   fillLayer
		img *bgImage
	}
	var layers []resolved
	if m := e.mediap; m != nil {
		m.bgImg, m.bgImgSrc = nil, ""
	}
	for _, l := range fl.layers {
		if l.clip == "text" {
			continue // painted through the glyphs (el.go)
		}
		r := resolved{l: l}
		if l.url != "" {
			r.img = e.loadBackgroundImage(l.url)
			if r.img == nil {
				continue
			}
			if e.media().bgImg == nil {
				e.mediaMut().bgImg, e.mediaMut().bgImgSrc, e.mediaMut().bgImgNatural, e.mediaMut().bgImgRatio = r.img.img, l.url, r.img.natural, r.img.ratio
			}
		} else if l.grad == nil {
			continue
		}
		layers = append(layers, r)
	}
	if len(layers) == 0 {
		e.Box.BackgroundShader = nil
		return
	}
	radius := cs.Radius
	// One default gradient layer filling the border box (no border): the
	// gradient itself is the shader.
	if l := layers[0].l; len(layers) == 1 && l.grad != nil && l.clip == "border-box" && l.size.size == "" && l.blend == qui.BlendSrcOver && l.attach == "" &&
		l.posX == (lenPct{}) && l.posY == (lenPct{}) && border == (qui.Insets{}) && l.origin != "content-box" {
		g := l.grad
		e.Box.BackgroundShader = func(b qui.Rect) qui.Shader { return g.shaderFor(b) }
		return
	}
	scrollDependent := false
	for _, r := range layers {
		if r.l.attach != "" {
			scrollDependent = true
		}
	}
	if !scrollDependent {
		e.setPaintsWithScroll(nil)
	}
	e.Box.BackgroundShader = func(b qui.Rect) qui.Shader {
		out := fillLayersShader{}
		for _, r := range layers {
			l := r.l
			area := referenceBox(b, l.origin, border, padding, margin)
			area = e.attachmentArea(l.attach, area)
			clip := referenceBox(b, l.clip, border, padding, margin)
			var iw, ih, ratio float32
			if r.img != nil {
				iw, ih, ratio = r.img.natural.W, r.img.natural.H, r.img.ratio
			}
			w, h := l.size.tileSize(area, iw, ih, ratio)
			x, w, sx, rx := resolveAxis(area.X, area.W, w, l.posX, l.repX)
			y, h, sy, ry := resolveAxis(area.Y, area.H, h, l.posY, l.repY)
			tile := qui.Rect{X: x, Y: y, W: w, H: h}
			p := fillLayerPaint{tile: tile, stepX: sx, stepY: sy, repX: rx, repY: ry, clip: clip,
				radius: max(radius-(clip.X-b.X), 0), blend: l.blend}
			if l.blend != qui.BlendSrcOver {
				out.base = cs.Background
			}
			if r.img != nil {
				p.shader = qui.ImageShader(e.backgroundSample(r.img.img, tile), tile, qui.ImageStretch)
			} else {
				p.shader = l.grad.shaderFor(tile)
			}
			out.layers = append(out.layers, p)
		}
		return out
	}
}

// canonicalClip orders a background-clip value's `border-area` before
// `text`.
func canonicalClip(v string) string {
	f := strings.Fields(strings.ToLower(v))
	has := map[string]bool{}
	for _, t := range f {
		has[t] = true
	}
	if has["border-area"] && has["text"] && len(f) == 2 {
		return "border-area text"
	}
	return strings.Join(f, " ")
}

// attachmentArea is a layer's positioning area for its
// background-attachment (css-backgrounds-3 §3.5): fixed positions it in
// the viewport of the nearest scroller (or the window), local in an
// element scroller's scrolled content; either way a scroll repaints the
// element.
func (e *El) attachmentArea(attach string, area qui.Rect) qui.Rect {
	switch attach {
	case "fixed":
		if sv := enclosingScrollView(e); sv != nil {
			e.setPaintsWithScroll(sv)
			return sv.ViewportInContent()
		}
		if win := e.Window(); win != nil {
			sz := win.Size()
			return qui.Rect{W: sz.W, H: sz.H}
		}
	case "local":
		if sv := e.scr().scrollView; sv != nil {
			e.setPaintsWithScroll(sv)
			off := sv.ContentScroll()
			return qui.Rect{X: area.X - off.X, Y: area.Y - off.Y,
				W: max(area.W, sv.ContentSize.W), H: max(area.H, sv.ContentSize.H)}
		}
	}
	return area
}

// enclosingScrollView is the nearest ScrollView above e (its own
// scroller excluded).
func enclosingScrollView(e *El) *widgets.ScrollView {
	for p := e.Parent(); p != nil; p = p.Parent() {
		if sv, ok := p.(*widgets.ScrollView); ok && sv != e.scr().scrollView {
			return sv
		}
	}
	return nil
}

// setPaintsWithScroll registers e with the scroller whose offset its
// background depends on (nil unregisters).
func (e *El) setPaintsWithScroll(sv *widgets.ScrollView) {
	if e.scr().bgScroller == sv {
		return
	}
	if e.scr().bgScroller != nil {
		e.scr().bgScroller.SetPaintsWithScroll(e, false)
	}
	e.scrMut().bgScroller = sv
	if sv != nil {
		sv.SetPaintsWithScroll(e, true)
	}
}

// backgroundSample is the image a background layer samples for a tile:
// the image decode cache's copy near the tile's device scale when the
// image is much larger than the tile or decoded on demand
// (qui.DeferredImage), so a 5000×5000 decoration drawn at 94×74 is neither
// sampled nor kept at full size (Chromium decodes to the scale a raster
// needs). An image drawn near its size is sampled as is.
func (e *El) backgroundSample(img image.Image, tile qui.Rect) image.Image {
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || tile.W <= 0 || tile.H <= 0 {
		return img
	}
	ds := float32(1)
	if w := e.Window(); w != nil {
		if cs := w.ContentScale(); cs.X > 0 {
			ds = max(cs.X, cs.Y)
		}
	}
	scale := max(tile.W*ds/float32(b.Dx()), tile.H*ds/float32(b.Dy()))
	if _, deferred := img.(qui.DeferredImage); !deferred && scale >= 0.5 {
		return img
	}
	return qui.ScaledImage(img, min(scale, 1))
}
