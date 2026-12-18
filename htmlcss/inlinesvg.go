package htmlcss

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"sync"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/svg"
)

// Inline <svg> (Options.ScriptDOM). A browser document keeps its <svg>
// elements as DOM — scripts walk and edit them, frameworks hydrate
// against them — while htmlcss renders the element as a replaced box:
// its subtree is serialized back to SVG markup and drawn through the svg
// package, like an <img> of that markup. RefreshInlineSVG re-reads the
// subtree after a script changed it.

// isImg reports an element rendered through the image path: <img>, or an
// inline <svg> drawn from its own subtree.
func (e *El) isImg() bool { return e.tag == "img" || e.media().inlineSVG != nil || e.isImageInput() }

// isImageInput reports an <input type=image>: an image button, rendered as
// its image (HTML § 4.10.5.1.20), not an editable field.
func (e *El) isImageInput() bool {
	return e.tag == "input" && strings.EqualFold(strings.TrimSpace(e.attrs["type"]), "image")
}

// buildInlineSVG makes e (an <svg> element node n) a replaced element.
func (e *El) buildInlineSVG(n *Node) {
	var b strings.Builder
	writeSVGNode(&b, n, true)
	e.setInlineSVGMarkup(b.String())
}

func (e *El) setInlineSVGMarkup(markup string) {
	if e.media().inlineSVGMarkup == markup {
		return
	}
	e.mediaMut().inlineSVGMarkup = markup
	doc := parseInlineSVG(markup)
	e.mediaMut().inlineSVG = doc
	// The svg package keeps the root's own fill / stroke; the cascade's
	// values (inlineSVGPaints) override them only when set.
	e.mediaMut().inlineSVGFill, e.mediaMut().inlineSVGStroke = svg.Paint{}, svg.Paint{}
	if e.media().imgSrc != "\x00reload" {
		e.mediaMut().imgSrc = "\x00reload"
	}
}

// RefreshInlineSVG redraws an inline <svg> from its current subtree
// (after a script changed it). No-op for other elements.
func (e *El) RefreshInlineSVG() {
	if e.media().inlineSVG == nil {
		return
	}
	var b strings.Builder
	writeSVGEl(&b, e, true)
	if b.String() == e.media().inlineSVGMarkup {
		return
	}
	old := e.media().inlineSVG
	e.setInlineSVGMarkup(b.String())
	if si, ok := e.media().imgWidget.(*svgImage); ok && e.lastCS != nil && si.src == qui.VectorSource(old) && old.ViewBox == e.media().inlineSVG.ViewBox {
		// The drawing changed, not its size (the svg element's own
		// attributes restyle it through the usual path): swap the
		// document in and repaint, as Chrome repaints an animated SVG
		// without laying the page out.
		e.inlineSVGPaints(e.lastCS)
		si.src = e.media().inlineSVG
		if e.media().imgSrc != "\x00svg" {
			e.mediaMut().imgSrc = "\x00svg"
		}
		si.Invalidate()
		return
	}
	if e.lastCS != nil {
		e.applyComputed(e.lastCS)
		e.syncChildren()
	}
	e.InvalidateLayout()
}

// inlineSVGPaints colors the inline drawing from its style: the text
// color for currentColor, and the root's fill / stroke.
func (e *El) inlineSVGPaints(cs *ComputedStyle) {
	e.media().inlineSVG.SetColor(cs.Color)
	fill, stroke := e.media().inlineSVGFill, e.media().inlineSVGStroke
	if value, ok := cs.raw["fill"]; ok {
		if paint, err := svg.ParsePaint(value); err == nil {
			fill = paint
		}
	}
	if value, ok := cs.raw["stroke"]; ok {
		if paint, err := svg.ParsePaint(value); err == nil {
			stroke = paint
		}
	}
	e.media().inlineSVG.SetRootPaints(fill, stroke)
}

// InlineSVGRoot returns the inline <svg> element e belongs to (e itself
// or an ancestor), or nil.
func (e *El) InlineSVGRoot() *El {
	for p := e; p != nil; p = p.elParent {
		if p.media().inlineSVG != nil {
			return p
		}
	}
	return nil
}

func writeSVGNode(b *strings.Builder, n *Node, root bool) {
	switch n.Type {
	case TextNode:
		b.WriteString(html.EscapeString(n.Text))
		return
	case CommentNode:
		return
	}
	b.WriteByte('<')
	b.WriteString(svgTag(n.Tag))
	keys := n.AttrOrder
	if len(keys) != len(n.Attrs) {
		keys = keys[:0:0]
		for k := range n.Attrs {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		writeSVGAttr(b, k, n.Attrs[k])
	}
	if _, ok := n.Attrs["xmlns"]; root && !ok {
		writeSVGAttr(b, "xmlns", "http://www.w3.org/2000/svg")
	}
	b.WriteByte('>')
	for _, c := range n.Children {
		writeSVGNode(b, c, false)
	}
	b.WriteString("</")
	b.WriteString(svgTag(n.Tag))
	b.WriteByte('>')
}

func writeSVGEl(b *strings.Builder, e *El, root bool) { writeSVGElIn(b, e, root, false, 0) }

// writeSVGElIn serializes e. clone marks a subtree copied in by a <use>:
// it inherits from the <use> (SVG 2 §5.6.2), so its elements carry only
// their own attributes, not the computed style of where they live (a
// hidden sprite <svg>). depth bounds <use> chains.
func writeSVGElIn(b *strings.Builder, e *El, root, clone bool, depth int) {
	switch {
	case e.isTextSeg():
		b.WriteString(html.EscapeString(e.text))
		return
	case e.tag == "#comment":
		return
	}
	if e.tag == "use" && depth < 8 && writeSVGUse(b, e, clone, depth) {
		return
	}
	b.WriteByte('<')
	b.WriteString(svgTag(e.tag))
	writeSVGAttrs(b, e, root, clone, nil)
	if _, ok := e.readAttr("xmlns"); root && !ok {
		writeSVGAttr(b, "xmlns", "http://www.w3.org/2000/svg")
	}
	b.WriteByte('>')
	if e.text != "" {
		b.WriteString(html.EscapeString(e.text))
	}
	for _, k := range e.elementKids {
		if c, ok := k.(*El); ok {
			writeSVGElIn(b, c, false, clone, depth)
		}
	}
	b.WriteString("</")
	b.WriteString(svgTag(e.tag))
	b.WriteByte('>')
}

// writeSVGAttrs writes e's attributes (but those skip names) and its
// style: the style attribute plus, outside a <use> copy, the computed
// paint the document's cascade gave it.
func writeSVGAttrs(b *strings.Builder, e *El, root, clone bool, skip func(string) bool) {
	for _, k := range e.AttrNames() {
		if k == "style" || skip != nil && skip(k) {
			continue
		}
		v, _ := e.readAttr(k)
		if strings.Contains(v, "var(") {
			// Presentation attributes are CSS declarations (SVG 2 §6.6):
			// `fill="var(--canvas)"` takes the element's custom property.
			// Unresolvable, the attribute is invalid and left out.
			var ok bool
			if v, ok = e.resolveAttrVars(v); !ok {
				continue
			}
		}
		writeSVGAttr(b, k, v)
	}
	style, _ := e.readAttr("style")
	if cs := e.lastCS; cs != nil && !clone {
		// Page selectors and custom properties belong to the document's
		// CSS engine. Pass their computed paint values to the SVG renderer.
		style += ";color:" + colorCSS(cs.Color)
		if root {
			// The font <text> inherits: the computed one of the <svg>.
			style += fmt.Sprintf(";font-size:%gpx;font-weight:%d", cs.FontSize, int(cs.FontWeight))
			if cs.FontFamily != "" && !strings.ContainsAny(cs.FontFamily, `";`) {
				style += `;font-family:"` + cs.FontFamily + `"`
			}
		}
		for _, property := range []string{"font-size", "font-family", "font-weight", "text-anchor", "dominant-baseline", "fill", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin", "stroke-dasharray", "stroke-dashoffset", "fill-rule", "clip-rule", "opacity", "fill-opacity", "stroke-opacity", "stop-color", "stop-opacity", "display", "visibility"} {
			if value, ok := cs.raw[property]; ok {
				if color, valid := parseColor(value); valid {
					value = colorCSS(color)
				}
				style += ";" + property + ":" + value
			}
		}
	}
	if style != "" {
		writeSVGAttr(b, "style", style)
	}
}

// writeSVGUse writes a <use href="#id"> as a <g> holding a copy of the
// element it references anywhere in the document (SVG 2 §5.6): icon
// sprites keep their <symbol>s in a separate hidden <svg>. The <g> takes
// the <use>'s attributes and style, translated by x / y; a <symbol> maps
// its viewBox onto the <use>'s width / height (else its own, else the
// whole viewport) as preserveAspectRatio xMidYMid meet. False when the
// reference does not resolve.
func writeSVGUse(b *strings.Builder, e *El, clone bool, depth int) bool {
	href, ok := e.readAttr("href")
	if !ok {
		href, ok = e.readAttr("xlink:href")
	}
	href = strings.TrimSpace(href)
	if !ok || !strings.HasPrefix(href, "#") || len(href) < 2 {
		return false
	}
	target := e.findByID(href[1:])
	if target == nil || target == e || svgContains(target, e) {
		return false
	}
	x, y := svgNumAttr(e, "x"), svgNumAttr(e, "y")
	transform, _ := e.readAttr("transform")
	if x != 0 || y != 0 {
		transform = strings.TrimSpace(transform + fmt.Sprintf(" translate(%g %g)", x, y))
	}
	if target.tag == "symbol" {
		if vb := parseViewBoxAttr(target); vb[2] > 0 && vb[3] > 0 {
			w, h := svgNumAttr(e, "width"), svgNumAttr(e, "height")
			if w <= 0 {
				w = svgNumAttr(target, "width")
			}
			if h <= 0 {
				h = svgNumAttr(target, "height")
			}
			if root := e.InlineSVGRoot(); root != nil && (w <= 0 || h <= 0) {
				rvb := parseViewBoxAttr(root)
				rw, rh := rvb[2], rvb[3]
				if rw <= 0 || rh <= 0 {
					rw, rh = svgNumAttr(root, "width"), svgNumAttr(root, "height")
				}
				if w <= 0 {
					w = rw
				}
				if h <= 0 {
					h = rh
				}
			}
			if w > 0 && h > 0 {
				s := min(w/vb[2], h/vb[3])
				tx, ty := (w-vb[2]*s)/2-vb[0]*s, (h-vb[3]*s)/2-vb[1]*s
				transform = strings.TrimSpace(transform + fmt.Sprintf(" translate(%g %g) scale(%g)", tx, ty, s))
			}
		}
	}
	b.WriteString("<g")
	if transform != "" {
		writeSVGAttr(b, "transform", transform)
	}
	writeSVGAttrs(b, e, false, clone, func(k string) bool {
		switch k {
		case "href", "xlink:href", "x", "y", "width", "height", "transform", "id":
			return true
		}
		return false
	})
	b.WriteByte('>')
	if target.tag == "symbol" {
		for _, k := range target.elementKids {
			if c, ok := k.(*El); ok {
				writeSVGElIn(b, c, false, true, depth+1)
			}
		}
	} else {
		writeSVGElIn(b, target, false, true, depth+1)
	}
	b.WriteString("</g>")
	return true
}

// resolveAttrVars substitutes var() in an attribute value from the
// element's computed custom properties.
func (e *El) resolveAttrVars(v string) (string, bool) {
	var props *propTable
	if e.lastCS != nil {
		props = e.lastCS.customProps
	}
	r := varResolver{done: map[string]string{}, base: props}
	return r.substitute(v)
}

// svgTagNames restores the camelCase SVG element names lowercased on the
// way in: by the HTML parser, and by script DOMs that store names
// lowercased. The list is the HTML spec's "adjust SVG tag name" table.
var svgTagNames = camelCaseMap(
	"altGlyph", "altGlyphDef", "altGlyphItem", "animateColor", "animateMotion", "animateTransform",
	"clipPath", "feBlend", "feColorMatrix", "feComponentTransfer", "feComposite", "feConvolveMatrix",
	"feDiffuseLighting", "feDisplacementMap", "feDistantLight", "feDropShadow", "feFlood", "feFuncA",
	"feFuncB", "feFuncG", "feFuncR", "feGaussianBlur", "feImage", "feMerge", "feMergeNode",
	"feMorphology", "feOffset", "fePointLight", "feSpecularLighting", "feSpotLight", "feTile",
	"feTurbulence", "foreignObject", "glyphRef", "linearGradient", "radialGradient", "textPath",
)

// camelCaseMap maps each name's lowercase form to the name.
func camelCaseMap(names ...string) map[string]string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[strings.ToLower(n)] = n
	}
	return m
}

func svgTag(t string) string {
	if n, ok := svgTagNames[t]; ok {
		return n
	}
	return t
}

// svgAttrNames restores the camelCase SVG attributes lowercased on the
// way in (viewBox, tableValues …; a script DOM such as q-browser's stores
// every attribute name lowercased); the svg package reads them by their
// SVG names. The list is the HTML spec's "adjust SVG attributes" table
// (Blink: the camelCase names in svg_attribute_names.json5).
var svgAttrNames = camelCaseMap(
	"attributeName", "attributeType", "baseFrequency", "baseProfile", "calcMode", "clipPathUnits",
	"diffuseConstant", "edgeMode", "filterUnits", "glyphRef", "gradientTransform", "gradientUnits",
	"kernelMatrix", "kernelUnitLength", "keyPoints", "keySplines", "keyTimes", "lengthAdjust",
	"limitingConeAngle", "markerHeight", "markerUnits", "markerWidth", "maskContentUnits",
	"maskUnits", "numOctaves", "pathLength", "patternContentUnits", "patternTransform",
	"patternUnits", "pointsAtX", "pointsAtY", "pointsAtZ", "preserveAlpha", "preserveAspectRatio",
	"primitiveUnits", "refX", "refY", "repeatCount", "repeatDur", "requiredExtensions",
	"requiredFeatures", "specularConstant", "specularExponent", "spreadMethod", "startOffset",
	"stdDeviation", "stitchTiles", "surfaceScale", "systemLanguage", "tableValues", "targetX",
	"targetY", "textLength", "viewBox", "xChannelSelector", "yChannelSelector", "zoomAndPan",
)

func writeSVGAttr(b *strings.Builder, k, v string) {
	if n, ok := svgAttrNames[k]; ok {
		k = n
	}
	b.WriteByte(' ')
	b.WriteString(k)
	b.WriteString(`="`)
	b.WriteString(html.EscapeString(v))
	b.WriteByte('"')
}

// SVGTagName is an SVG element's name as the DOM reports it (camelCase
// restored: clipPath, linearGradient …).
func SVGTagName(tag string) string { return svgTag(tag) }

// The SVG renderer owns geometry, while CSS ownership and custom properties
// come from the same scoped cascade as the surrounding HTML.
func (e *El) refreshSVGStyles() {
	if e.media().inlineSVG == nil || e.lastCS == nil {
		return
	}
	var b strings.Builder
	writeSVGEl(&b, e, true)
	markup := b.String()
	if markup == e.media().inlineStyledMarkup {
		return
	}
	e.mediaMut().inlineStyledMarkup = markup
	e.setInlineSVGMarkup(markup)
	e.ensureImg(e.lastCS)
	e.syncChildren()
}

// svgNumAttr reads a plain number (or px length) attribute; 0 when absent
// or not a number (percentages included).
func svgNumAttr(e *El, name string) float64 {
	v, ok := e.readAttr(name)
	if !ok {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "px"), 64)
	if err != nil {
		return 0
	}
	return f
}

// parseViewBoxAttr reads e's viewBox as min-x, min-y, width, height
// (zeros when absent or malformed).
func parseViewBoxAttr(e *El) [4]float64 {
	var vb [4]float64
	v, ok := e.readAttr("viewBox")
	if !ok {
		v, ok = e.readAttr("viewbox")
	}
	if !ok {
		return vb
	}
	f := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
	if len(f) != 4 {
		return [4]float64{}
	}
	for i, p := range f {
		n, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return [4]float64{}
		}
		vb[i] = n
	}
	return vb
}

// svgContains reports whether a is d or one of its ancestors.
func svgContains(a, d *El) bool {
	for p := d; p != nil; p = p.elParent {
		if p == a {
			return true
		}
	}
	return false
}

// inlineSVGParsed remembers parsed inline drawings by markup. A page
// repeats the same icon markup many times (react.dev's tutorial: every
// sidebar chevron, every code block's buttons), and each element parses
// its markup twice on insertion (setInlineSVGMarkup, then
// refreshSVGStyles). The parsed tree below the root is read-only once
// built — only the root's style changes per element (SetColor,
// SetRootPaints) — so an element gets its own Document whose root is a
// copy and whose children are shared.
var (
	inlineSVGParsedMu sync.Mutex
	inlineSVGParsed   = map[string]*svg.Document{}
)

const inlineSVGParsedMax = 512

func parseInlineSVG(markup string) *svg.Document {
	inlineSVGParsedMu.Lock()
	t := inlineSVGParsed[markup]
	inlineSVGParsedMu.Unlock()
	if t == nil {
		var err error
		t, err = svg.ParseBytes([]byte(markup))
		if err != nil || t == nil {
			t = &svg.Document{}
		}
		inlineSVGParsedMu.Lock()
		if len(inlineSVGParsed) >= inlineSVGParsedMax {
			clear(inlineSVGParsed)
		}
		inlineSVGParsed[markup] = t
		inlineSVGParsedMu.Unlock()
	}
	return t.Instance()
}
