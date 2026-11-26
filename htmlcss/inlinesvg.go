package htmlcss

import (
	"fmt"
	"html"
	"strings"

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
func (e *El) isImg() bool { return e.tag == "img" || e.inlineSVG != nil || e.isImageInput() }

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
	if e.inlineSVGMarkup == markup {
		return
	}
	e.inlineSVGMarkup = markup
	doc, err := svg.ParseBytes([]byte(markup))
	if err != nil || doc == nil {
		doc = &svg.Document{}
	}
	e.inlineSVG = doc
	e.inlineSVGFill, e.inlineSVGStroke = doc.Root.Style.Fill, doc.Root.Style.Stroke
	e.imgSrc = "\x00reload"
}

// RefreshInlineSVG redraws an inline <svg> from its current subtree
// (after a script changed it). No-op for other elements.
func (e *El) RefreshInlineSVG() {
	if e.inlineSVG == nil {
		return
	}
	var b strings.Builder
	writeSVGEl(&b, e, true)
	if b.String() == e.inlineSVGMarkup {
		return
	}
	old := e.inlineSVG
	e.setInlineSVGMarkup(b.String())
	if si, ok := e.imgWidget.(*svgImage); ok && e.lastCS != nil && si.src == qui.VectorSource(old) && old.ViewBox == e.inlineSVG.ViewBox {
		// The drawing changed, not its size (the svg element's own
		// attributes restyle it through the usual path): swap the
		// document in and repaint, as Chrome repaints an animated SVG
		// without laying the page out.
		e.inlineSVGPaints(e.lastCS)
		si.src = e.inlineSVG
		e.imgSrc = "\x00svg"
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
	e.inlineSVG.SetColor(cs.Color)
	fill, stroke := e.inlineSVGFill, e.inlineSVGStroke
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
	e.inlineSVG.SetRootPaints(fill, stroke)
}

// InlineSVGRoot returns the inline <svg> element e belongs to (e itself
// or an ancestor), or nil.
func (e *El) InlineSVGRoot() *El {
	for p := e; p != nil; p = p.elParent {
		if p.inlineSVG != nil {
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

func writeSVGEl(b *strings.Builder, e *El, root bool) {
	switch {
	case e.isTextSeg():
		b.WriteString(html.EscapeString(e.text))
		return
	case e.tag == "#comment":
		return
	}
	b.WriteByte('<')
	b.WriteString(svgTag(e.tag))
	for _, k := range e.AttrNames() {
		if k == "style" {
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
	if cs := e.lastCS; cs != nil {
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
	if _, ok := e.readAttr("xmlns"); root && !ok {
		writeSVGAttr(b, "xmlns", "http://www.w3.org/2000/svg")
	}
	b.WriteByte('>')
	if e.text != "" {
		b.WriteString(html.EscapeString(e.text))
	}
	for _, k := range e.elementKids {
		if c, ok := k.(*El); ok {
			writeSVGEl(b, c, false)
		}
	}
	b.WriteString("</")
	b.WriteString(svgTag(e.tag))
	b.WriteByte('>')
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

// svgTagNames restores the camelCase SVG element names the HTML parser
// lowercased.
var svgTagNames = map[string]string{
	"lineargradient": "linearGradient", "radialgradient": "radialGradient", "clippath": "clipPath",
	"foreignobject": "foreignObject", "textpath": "textPath", "fegaussianblur": "feGaussianBlur",
	"feoffset": "feOffset", "feblend": "feBlend", "fecolormatrix": "feColorMatrix", "feflood": "feFlood",
	"fecomposite": "feComposite", "femerge": "feMerge", "femergenode": "feMergeNode", "animatetransform": "animateTransform",
}

func svgTag(t string) string {
	if n, ok := svgTagNames[t]; ok {
		return n
	}
	return t
}

// svgAttrNames restores the camelCase SVG attributes the HTML parser
// lowercased (viewBox …); the svg package reads them by their SVG names.
var svgAttrNames = map[string]string{
	"viewbox": "viewBox", "preserveaspectratio": "preserveAspectRatio", "gradientunits": "gradientUnits",
	"gradienttransform": "gradientTransform", "patternunits": "patternUnits", "patterntransform": "patternTransform",
	"clippathunits": "clipPathUnits", "maskunits": "maskUnits", "maskcontentunits": "maskContentUnits",
	"stddeviation": "stdDeviation", "spreadmethod": "spreadMethod", "textlength": "textLength",
	"lengthadjust": "lengthAdjust", "markerwidth": "markerWidth", "markerheight": "markerHeight",
	"markerunits": "markerUnits", "refx": "refX", "refy": "refY", "pathlength": "pathLength",
	"xlink:href": "xlink:href",
}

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
	if e.inlineSVG == nil || e.lastCS == nil {
		return
	}
	var b strings.Builder
	writeSVGEl(&b, e, true)
	markup := b.String()
	if markup == e.inlineStyledMarkup {
		return
	}
	e.inlineStyledMarkup = markup
	e.setInlineSVGMarkup(markup)
	e.ensureImg(e.lastCS)
	e.syncChildren()
}
