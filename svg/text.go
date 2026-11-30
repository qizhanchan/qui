package svg

import (
	"bytes"
	"encoding/xml"
	"image"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/math/fixed"
)

// text.go — <text>, <mask>, and what they need: percentage lengths
// against the viewport, and the font properties' cascade.
//
// A document drawn without a viewBox or a size (an inline <svg> sized by
// CSS) gets its viewport from SetViewport, so its user unit is a CSS px
// and `width="100%"` is the box's width. stripe.com's Sign in button is
// such an SVG: a rect masked by a <mask> holding <text>, which cuts the
// label out of the button.

// renderCtx is per-rasterization state the cascade carries down.
type renderCtx struct {
	vw, vh float32       // viewport, for percentage lengths
	root   resolvedStyle // the document root's style (mask content inherits it)
}

// pctLen is a length that may be a percentage of a viewport dimension.
type pctLen struct {
	v   float32
	pct bool
}

func (l pctLen) resolve(ref float32) float32 {
	if l.pct {
		return l.v * ref / 100
	}
	return l.v
}

// parseLen parses an SVG <length> (px or unitless, or a percentage); a
// list keeps its first value.
func parseLen(s string) pctLen {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " ,"); i > 0 {
		s = s[:i]
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "%")), 32)
		if err != nil {
			return pctLen{}
		}
		return pctLen{v: float32(v), pct: true}
	}
	return pctLen{v: parseDimension(s)}
}

// rectPct holds a rect's percentage geometry (nil when it has none).
type rectPct struct {
	x, y, w, h pctLen
}

// geom is the rect's geometry with percentages resolved.
func (r *Rect) geom(ctx *renderCtx) (x, y, w, h float32) {
	x, y, w, h = r.X, r.Y, r.W, r.H
	if r.pct != nil && ctx != nil {
		if r.pct.x.pct {
			x = r.pct.x.resolve(ctx.vw)
		}
		if r.pct.y.pct {
			y = r.pct.y.resolve(ctx.vh)
		}
		if r.pct.w.pct {
			w = r.pct.w.resolve(ctx.vw)
		}
		if r.pct.h.pct {
			h = r.pct.h.resolve(ctx.vh)
		}
	}
	return
}

// TextAnchor mirrors text-anchor; zero inherits.
type TextAnchor uint8

const (
	TextAnchorInherit TextAnchor = iota
	TextAnchorStart
	TextAnchorMiddle
	TextAnchorEnd
)

// DominantBaseline mirrors the dominant-baseline values the renderer
// tells apart; zero inherits.
type DominantBaseline uint8

const (
	BaselineInherit DominantBaseline = iota
	BaselineAlphabetic
	BaselineCentral // central, middle
	BaselineHanging // hanging, text-before-edge, text-top
	BaselineBottom  // text-after-edge, ideographic, text-bottom
)

func parseTextAnchor(v string) TextAnchor {
	switch strings.TrimSpace(v) {
	case "start":
		return TextAnchorStart
	case "middle":
		return TextAnchorMiddle
	case "end":
		return TextAnchorEnd
	}
	return TextAnchorInherit
}

func parseDominantBaseline(v string) DominantBaseline {
	switch strings.TrimSpace(v) {
	case "auto", "alphabetic":
		return BaselineAlphabetic
	case "central", "middle":
		return BaselineCentral
	case "hanging", "text-before-edge", "text-top":
		return BaselineHanging
	case "text-after-edge", "ideographic", "text-bottom":
		return BaselineBottom
	}
	return BaselineInherit
}

// applyFontSize parses font-size: px / unitless, em (of the inherited
// size) or a percentage of it.
func applyFontSize(s *Style, v string) {
	v = strings.TrimSpace(v)
	scale := float32(0)
	switch {
	case strings.HasSuffix(v, "em") && !strings.HasSuffix(v, "rem"):
		scale = 1
		v = strings.TrimSuffix(v, "em")
	case strings.HasSuffix(v, "%"):
		scale = 0.01
		v = strings.TrimSuffix(v, "%")
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "px")), 32)
	if err != nil || f < 0 {
		return
	}
	if scale != 0 {
		s.FontSize, s.fontSizeRel = Length{}, float32(f)*scale
		return
	}
	s.FontSize, s.fontSizeRel = SetLength(float32(f)), 0
}

// firstFamily is a font-family list's first family, unquoted.
func firstFamily(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.Trim(strings.TrimSpace(v), `"'`)
}

func parseFontWeight(v string) int {
	switch v = strings.TrimSpace(v); v {
	case "normal":
		return 400
	case "bold", "bolder":
		return 700
	case "lighter":
		return 300
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 1000 {
		return n
	}
	return 0
}

// Text is the SVG <text> element: one line of text, its <tspan>s'
// content concatenated (their own positioning is not supported).
type Text struct {
	elementBase
	X, Y, DX, DY float32
	Content      string
	xPct, yPct   pctLen
}

func (t *Text) Bounds() ViewBox { return ViewBox{X: t.X, Y: t.Y} }

func (t *Text) font(s resolvedStyle) qui.Font {
	return qui.Font{Family: s.FontFamily, Size: s.FontSize, Weight: qui.FontWeight(s.FontWeight)}
}

func (t *Text) draw(d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64) {
	text := collapseSVGSpace(t.Content)
	if text == "" || s.FontSize <= 0 {
		return
	}
	x, y := t.X, t.Y
	if ctx := s.ctx; ctx != nil {
		if t.xPct.pct {
			x = t.xPct.resolve(ctx.vw)
		}
		if t.yPct.pct {
			y = t.yPct.resolve(ctx.vh)
		}
	}
	x, y = x+t.DX, y+t.DY
	font := t.font(s)
	_, advance := qui.TextOutline(text, font, 0, 0)
	switch s.TextAnchor {
	case TextAnchorMiddle:
		x -= advance / 2
	case TextAnchorEnd:
		x -= advance
	}
	ascent, descent := qui.FontVerticalMetrics(font)
	switch s.DominantBaseline {
	case BaselineCentral:
		y += (ascent - descent) / 2
	case BaselineHanging:
		y += ascent
	case BaselineBottom:
		y -= descent
	}
	path, _ := qui.TextOutline(text, font, x, y)
	if path == nil || path.IsEmpty() {
		return
	}
	// Flatten at device density, then hand user-space points to the
	// shape pipeline (which applies m).
	k := float32(matrixScale(m))
	if k <= 0 {
		k = 1
	}
	subs := path.Flatten(func(p qui.Point) qui.Point { return qui.Point{X: p.X * k, Y: p.Y * k} })
	fx := func(p qui.Point) fixed.Point26_6 {
		return fixed.Point26_6{X: fixed.Int26_6(math.Round(float64(p.X / k * 64))), Y: fixed.Int26_6(math.Round(float64(p.Y / k * 64)))}
	}
	add := func(a rasterx.Adder) {
		for _, sub := range subs {
			if len(sub) < 2 {
				continue
			}
			a.Start(fx(sub[0]))
			for _, p := range sub[1:] {
				a.Line(fx(p))
			}
			a.Stop(true)
		}
	}
	drawShape(d, m, s, opacity, add)
}

// collapseSVGSpace applies xml:space="default": newlines dropped, tabs
// to spaces, runs of spaces collapsed, ends trimmed.
func collapseSVGSpace(s string) string {
	s = strings.NewReplacer("\r", "", "\n", "", "\t", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func (t *Text) encode(enc *xml.Encoder) error {
	start := xml.StartElement{Name: xml.Name{Local: "text"}}
	emitBaseAttrs(&start, &t.elementBase)
	emitFloatAttr(&start, "x", t.X, false)
	emitFloatAttr(&start, "y", t.Y, false)
	emitFloatAttr(&start, "dx", t.DX, false)
	emitFloatAttr(&start, "dy", t.DY, false)
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	if err := enc.EncodeToken(xml.CharData(t.Content)); err != nil {
		return err
	}
	return enc.EncodeToken(start.End())
}

// parseText reads a <text> element and its character content (tspan
// content included).
func parseText(dec *xml.Decoder, start xml.StartElement) (*Text, error) {
	t := &Text{}
	if err := applyBaseAttrs(&t.elementBase, start.Attr); err != nil {
		return nil, err
	}
	for _, a := range start.Attr {
		switch a.Name.Local {
		case "x":
			t.xPct = parseLen(a.Value)
			t.X = t.xPct.v
		case "y":
			t.yPct = parseLen(a.Value)
			t.Y = t.yPct.v
		case "dx":
			t.DX = parseLen(a.Value).v
		case "dy":
			t.DY = parseLen(a.Value).v
		}
	}
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			b.Write(v)
		}
	}
	t.Content = b.String()
	return t, nil
}

// Mask is the SVG <mask> element (luminance masking, user-space content;
// the mask region is not clipped). Masks are collected from the whole
// document (collectMasks), outside the drawn tree; an element whose mask
// attribute names one paints through it.
type Mask struct {
	ID       string
	Children []Element
	// Alpha: mask-type: alpha — the mask's alpha, not its luminance,
	// scales what it masks (CSS Masking 1 §7.1).
	Alpha bool
}

// parseMaskRef reads `url(#id)`.
func parseMaskRef(v string) string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "url(") || !strings.HasSuffix(v, ")") {
		return ""
	}
	v = strings.Trim(strings.TrimSpace(v[4:len(v)-1]), `"'`)
	return strings.TrimPrefix(v, "#")
}

// collectMasks parses every <mask id> in the document, wherever it sits
// (usually in <defs>, which the drawn tree skips).
func collectMasks(data []byte) map[string]*Mask {
	if !bytes.Contains(data, []byte("<mask")) {
		return nil
	}
	out := map[string]*Mask{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "mask" {
			continue
		}
		id, alpha := "", false
		for _, a := range start.Attr {
			switch strings.ToLower(a.Name.Local) {
			case "id":
				id = a.Value
			case "mask-type":
				alpha = strings.EqualFold(strings.TrimSpace(a.Value), "alpha")
			case "style":
				for _, decl := range strings.Split(a.Value, ";") {
					if k, v, ok := strings.Cut(decl, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "mask-type") {
						alpha = strings.EqualFold(strings.TrimSpace(v), "alpha")
					}
				}
			}
		}
		kids, err := parseChildren(dec, start.End())
		if err != nil {
			break
		}
		if _, dup := out[id]; id != "" && !dup {
			out[id] = &Mask{ID: id, Children: kids, Alpha: alpha}
		}
	}
	return out
}

// childrenOf lists a container element's children.
func childrenOf(e Element) []Element {
	if g, ok := e.(*Group); ok {
		return g.Children
	}
	return nil
}

// resolveMasks links every mask="url(#id)" in the tree to its <mask>.
func resolveMasks(root *Group, masks map[string]*Mask) {
	var link func(Element)
	link = func(e Element) {
		if b := e.base(); b.MaskRef != "" {
			b.mask = masks[b.MaskRef]
		}
		for _, c := range childrenOf(e) {
			link(c)
		}
	}
	link(root)
}

// drawMasked paints e into an offscreen layer, its mask's content into
// another, and composites the first onto d's image scaled by the second's
// luminance. Reports false when d's destination is not an RGBA image.
func drawMasked(e Element, mask *Mask, d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64) bool {
	scanner, ok := d.Scanner.(*rasterx.ScannerGV)
	if !ok {
		return false
	}
	dst, ok := scanner.Dest.(*image.RGBA)
	if !ok {
		return false
	}
	b := dst.Bounds()
	layer := func() (*image.RGBA, *rasterx.Dasher) {
		img := image.NewRGBA(b)
		return img, rasterx.NewDasher(b.Dx(), b.Dy(), rasterx.NewScannerGV(b.Dx(), b.Dy(), img, b))
	}
	content, cd := layer()
	drawContent(e, cd, m, s, opacity)
	lum, ld := layer()
	ms := defaultResolvedStyle()
	if s.ctx != nil {
		ms = s.ctx.root
	}
	ms.ctx = s.ctx
	for _, c := range mask.Children {
		drawElement(c, ld, m, ms, 1)
	}
	for i := 0; i+3 < len(dst.Pix); i += 4 {
		sa := content.Pix[i+3]
		if sa == 0 {
			continue
		}
		// Luminance of the (premultiplied) mask pixel: alpha folded in;
		// or, for mask-type: alpha, the alpha alone.
		l := (0.2125*float32(lum.Pix[i]) + 0.7154*float32(lum.Pix[i+1]) + 0.0721*float32(lum.Pix[i+2])) / 255
		if mask.Alpha {
			l = float32(lum.Pix[i+3]) / 255
		}
		if l <= 0 {
			continue
		}
		a := float32(sa) * l
		inv := 1 - a/255
		for c := 0; c < 4; c++ {
			v := float32(content.Pix[i+c])*l + float32(dst.Pix[i+c])*inv
			if v > 255 {
				v = 255
			}
			dst.Pix[i+c] = uint8(v + 0.5)
		}
	}
	return true
}
