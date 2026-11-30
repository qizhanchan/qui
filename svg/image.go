package svg

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
	_ "golang.org/x/image/webp"
)

// loadResource reads what an href names: a data: URL, or a file relative
// to the document's directory that stays inside the resource root.
// Documents parsed from bytes have no directory and load data: URLs only.
func (d *Document) loadResource(href string) ([]byte, bool) {
	href = strings.TrimSpace(href)
	if strings.HasPrefix(href, "data:") {
		return decodeDataURL(href)
	}
	if d.baseDir == "" || href == "" || strings.Contains(href, "://") || strings.HasPrefix(href, "#") {
		return nil, false
	}
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	if filepath.IsAbs(href) {
		return nil, false
	}
	p := filepath.Clean(filepath.Join(d.baseDir, filepath.FromSlash(href)))
	root := d.resourceRoot
	if root == "" {
		root = d.baseDir
	}
	if rel, err := filepath.Rel(root, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, false
	}
	data, err := os.ReadFile(p)
	if err != nil || len(data) > 64<<20 {
		return nil, false
	}
	return data, true
}

func decodeDataURL(s string) ([]byte, bool) {
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return nil, false
	}
	meta, payload := s[5:comma], s[comma+1:]
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		clean := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, payload)
		data, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(clean, "="))
			if err != nil {
				return nil, false
			}
		}
		return data, true
	}
	u, err := url.PathUnescape(payload)
	if err != nil {
		return nil, false
	}
	return []byte(u), true
}

// isSVGResource reports an href whose content is an SVG document: a
// data: URL of type image/svg+xml, or a .svg file. Like Chrome, content
// is not sniffed as SVG, and .svgz files (gzip without a
// Content-Encoding) are not read.
func isSVGResource(href string) bool {
	href = strings.TrimSpace(href)
	if strings.HasPrefix(href, "data:") {
		meta := strings.ToLower(strings.SplitN(href[5:], ",", 2)[0])
		return strings.HasPrefix(meta, "image/svg+xml")
	}
	p := strings.ToLower(href)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return strings.HasSuffix(p, ".svg")
}

func isSVGZResource(href string) bool {
	p := strings.ToLower(strings.TrimSpace(href))
	return strings.HasSuffix(p, ".svgz")
}

// image builds an <image>: a raster picture or an SVG document.
func (b *builder) image(n *node, s *cstyle) rnode {
	if !s.visible {
		return nil
	}
	data, ok := b.doc.loadResource(n.href())
	if !ok {
		return nil
	}
	if isSVGZResource(n.href()) {
		return nil
	}
	x, y := b.len(s, n, "x", axisX, 0), b.len(s, n, "y", axisY, 0)
	// Chrome takes width / height "auto" only from CSS; the attribute
	// value is invalid there, which makes the image empty.
	for _, a := range []string{"width", "height"} {
		if v, ok := n.attr(a); ok && strings.EqualFold(strings.TrimSpace(v), "auto") {
			if d, ok := n.decl[a]; !ok || d.prio == 0 {
				return nil
			}
		}
	}
	w, okw := b.lenAuto(s, n, "width", axisX)
	h, okh := b.lenAuto(s, n, "height", axisY)
	if okw && w <= 0 || okh && h <= 0 {
		return nil
	}
	pa := parsePreserveAspect(n.attrOr("preserveAspectRatio", ""))
	if svgData, isSVG := data, isSVGResource(n.href()); isSVG {
		// An SVG image is its own document: no resources of its own load,
		// and its preserveAspectRatio (not the <image>'s) places it.
		sub, err := ParseBytes(svgData)
		if err != nil || sub == nil {
			return nil
		}
		iw, ih := svgIntrinsicSize(sub)
		w, h = autoSize(w, okw, h, okh, iw, ih)
		if w <= 0 || h <= 0 {
			return nil
		}
		vb, ok := sub.coordinateSystem(w, h)
		if !ok {
			return nil
		}
		tree := sub.buildTree(vb.X1-vb.X0, vb.Y1-vb.Y0, w, h, nil)
		if tree == nil || tree.g == nil {
			return nil
		}
		m := vraster.Translate(x, y).Mul(tree.transform).Mul(viewBoxTransform(vb, sub.Aspect, 0, 0, w, h))
		inner := (&rgroup{m: m, opacity: 1, kids: []rnode{tree.g}}).finish()
		r := vraster.Rect{X0: x, Y0: y, X1: x + w, Y1: y + h}
		g := &rgroup{m: identity, opacity: 1, clipRect: &r, kids: []rnode{inner}}
		g.finish()
		g.bb, g.hasBB = r, true
		return g
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	sb := src.Bounds()
	if sb.Empty() {
		return nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, sb.Dx(), sb.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, sb.Min, draw.Src)
	iw, ih := float64(sb.Dx()), float64(sb.Dy())
	w, h = autoSize(w, okw, h, okh, iw, ih)
	if w <= 0 || h <= 0 {
		return nil
	}
	m := viewBoxTransform(vraster.Rect{X1: iw, Y1: ih}, pa, x, y, w, h)
	view := vraster.Rect{X0: x, Y0: y, X1: x + w, Y1: y + h}
	if !clipsOverflow(n, s) {
		view = vraster.Rect{X1: iw, Y1: ih}.Transform(m)
	} else {
		view = view.Intersect(vraster.Rect{X1: iw, Y1: ih}.Transform(m))
	}
	return &rimage{img: rgba, m: m, view: view, smooth: !s.pixelated}
}

// svgIntrinsicSize is an SVG image's natural size (CSS Images 3 § 4.3
// with the default object size 300×150): its width and height, one of
// them and its viewBox ratio, or the ratio contained in 300×150.
func svgIntrinsicSize(d *Document) (float64, float64) {
	w, h := float64(d.Width), float64(d.Height)
	ratio := 0.0
	if d.ViewBox.W > 0 && d.ViewBox.H > 0 {
		ratio = float64(d.ViewBox.W / d.ViewBox.H)
	}
	switch {
	case w > 0 && h > 0:
		return w, h
	case w > 0 && ratio > 0:
		return w, w / ratio
	case h > 0 && ratio > 0:
		return h * ratio, h
	case w > 0:
		return w, 150
	case h > 0:
		return 300, h
	case ratio > 0:
		if ratio >= 2 {
			return 300, 300 / ratio
		}
		return 150 * ratio, 150
	}
	return 300, 150
}

// autoSize fills in auto width / height from the intrinsic size.
func autoSize(w float64, okw bool, h float64, okh bool, iw, ih float64) (float64, float64) {
	switch {
	case !okw && !okh:
		return iw, ih
	case !okw:
		return h * iw / ih, h
	case !okh:
		return w, w * ih / iw
	}
	return w, h
}
