package svg

import (
	"bytes"
	"encoding/xml"
	"image"
	"io"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/srwiley/rasterx"
)

// clip.go — <clipPath> and preserveAspectRatio.
//
// A video site draws the curve over its player's progress bar this way:
// an <svg viewBox="0 0 1000 100" preserveAspectRatio="none"> stretched
// over the bar, holding full-size rectangles cut to the curve by
// clip-path="url(#curve)", the played part again by a second clip.
// Without the clip the rectangles show whole, and without the aspect
// ratio the picture is a centered strip.

// ClipPath is the SVG <clipPath> element: the union of its children's
// shapes (filled, whatever their paint) is where an element whose
// clip-path names it shows. Like masks, clip paths are collected from the
// whole document, outside the drawn tree.
type ClipPath struct {
	ID       string
	Children []Element
	// ObjectBBox: clipPathUnits="objectBoundingBox" — the children are in
	// fractions of the clipped element's bounding box.
	ObjectBBox bool
}

// PreserveAspect is the root's preserveAspectRatio: how the viewBox is
// fitted into the viewport. The zero value is the default, xMidYMid meet.
type PreserveAspect struct {
	// None stretches the viewBox over the viewport, each axis by itself.
	None bool
	// Slice scales to cover the viewport (the default, meet, to fit in it).
	Slice bool
	// AlignX, AlignY place the scaled viewBox in the room left over (or
	// cut off): -1 the min edge, 0 the middle, 1 the max edge.
	AlignX, AlignY int8
}

// FillsViewport reports whether the picture must be given its whole
// viewport to draw in: anything but the default, which a caller may fit
// into the viewport itself by the viewBox's ratio.
func (p PreserveAspect) FillsViewport() bool { return p != PreserveAspect{} }

// parsePreserveAspect reads a preserveAspectRatio attribute; anything not
// understood is the default.
func parsePreserveAspect(v string) PreserveAspect {
	var p PreserveAspect
	for _, f := range strings.Fields(v) {
		switch f {
		case "none":
			return PreserveAspect{None: true}
		case "slice":
			p.Slice = true
		case "meet", "defer":
		default:
			if len(f) != 8 || f[0] != 'x' || f[4] != 'Y' {
				return PreserveAspect{}
			}
			al := func(s string) (int8, bool) {
				switch s {
				case "Min":
					return -1, true
				case "Mid":
					return 0, true
				case "Max":
					return 1, true
				}
				return 0, false
			}
			x, okx := al(f[1:4])
			y, oky := al(f[5:8])
			if !okx || !oky {
				return PreserveAspect{}
			}
			p.AlignX, p.AlignY = x, y
		}
	}
	return p
}

// viewBoxMatrix maps the viewBox onto a width×height image.
func (p PreserveAspect) viewBoxMatrix(vb ViewBox, width, height float32) *Transform {
	sx, sy := width/vb.W, height/vb.H
	if p.None {
		return Translate(-vb.X, -vb.Y).Then(Scale(sx, sy))
	}
	s := sx
	if (sy < s) != p.Slice {
		s = sy
	}
	at := func(room float32, align int8) float32 { return room * float32(align+1) / 2 }
	tx, ty := at(width-vb.W*s, p.AlignX), at(height-vb.H*s, p.AlignY)
	// A point is moved by (-vb.X, -vb.Y), then scaled by s, then moved by
	// (tx, ty) (Then applies its receiver first).
	return Translate(-vb.X, -vb.Y).Then(Scale(s, s)).Then(Translate(tx, ty))
}

// collectClipPaths parses every <clipPath id> in the document, wherever
// it sits (usually in <defs>, which the drawn tree skips).
func collectClipPaths(data []byte) map[string]*ClipPath {
	if !bytes.Contains(data, []byte("<clipPath")) {
		return nil
	}
	out := map[string]*ClipPath{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "clipPath" {
			continue
		}
		cp := &ClipPath{}
		for _, a := range start.Attr {
			switch a.Name.Local {
			case "id":
				cp.ID = a.Value
			case "clipPathUnits":
				cp.ObjectBBox = strings.TrimSpace(a.Value) == "objectBoundingBox"
			}
		}
		kids, err := parseChildren(dec, start.End())
		if err != nil {
			break
		}
		cp.Children = kids
		if _, dup := out[cp.ID]; cp.ID != "" && !dup {
			out[cp.ID] = cp
		}
	}
	return out
}

// resolveClipPaths links every clip-path="url(#id)" in the tree to its
// <clipPath>. A reference to none clips nothing (the element is drawn
// whole, as browsers draw one whose reference is broken).
func resolveClipPaths(root *Group, clips map[string]*ClipPath) {
	var link func(Element)
	link = func(e Element) {
		if b := e.base(); b.ClipRef != "" {
			b.clip = clips[b.ClipRef]
		}
		for _, c := range childrenOf(e) {
			link(c)
		}
	}
	link(root)
}

// clipRefInStyle reads clip-path: url(#id) out of a style attribute.
func clipRefInStyle(style string) (string, bool) {
	for _, decl := range strings.Split(style, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if ok && strings.TrimSpace(k) == "clip-path" {
			return parseMaskRef(v), true
		}
	}
	return "", false
}

// drawClipped paints e into an offscreen layer, its clip path's shapes
// into another, and composites the first onto d's image where the second
// is covered. Reports false when d's destination is not an RGBA image.
func drawClipped(e Element, clip *ClipPath, d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64) bool {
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
	drawUnclipped(e, cd, m, s, opacity)
	cov, ld := layer()
	cm := m
	if clip.ObjectBBox {
		bb := s.bounds
		if bb.W <= 0 || bb.H <= 0 {
			return true // an empty box: nothing shows
		}
		cm = applyElementMatrix(m, Scale(bb.W, bb.H).Then(Translate(bb.X, bb.Y)))
	}
	// Every shape counts as filled, whatever it says of its own paint;
	// strokes are not part of a clip.
	solid := defaultResolvedStyle()
	solid.ctx = s.ctx
	solid.Fill = SolidPaint(qui.Color{R: 1, G: 1, B: 1, A: 1})
	var shapes func(Element, rasterx.Matrix2D)
	shapes = func(c Element, pm rasterx.Matrix2D) {
		base := c.base()
		em := applyElementMatrix(pm, base.Transform)
		if g, ok := c.(*Group); ok {
			for _, k := range g.Children {
				shapes(k, em)
			}
			return
		}
		st := solid
		st.bounds = c.Bounds()
		if base.Style.FillRule != FillRuleInherit {
			st.FillRule = base.Style.FillRule
		}
		c.draw(ld, em, st, 1)
	}
	for _, c := range clip.Children {
		shapes(c, cm)
	}
	for i := 0; i+3 < len(dst.Pix); i += 4 {
		if content.Pix[i+3] == 0 || cov.Pix[i+3] == 0 {
			continue
		}
		k := float32(cov.Pix[i+3]) / 255
		inv := 1 - float32(content.Pix[i+3])*k/255
		for c := 0; c < 4; c++ {
			v := float32(content.Pix[i+c])*k + float32(dst.Pix[i+c])*inv
			if v > 255 {
				v = 255
			}
			dst.Pix[i+c] = uint8(v + 0.5)
		}
	}
	return true
}
