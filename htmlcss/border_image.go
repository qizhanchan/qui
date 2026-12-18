package htmlcss

import (
	"image"
	"image/draw"
	"math"
	"strings"

	"github.com/qizhanchan/qui"
)

// border-image (css-backgrounds-3 §6): the source image is sliced into
// nine regions by border-image-slice and drawn into the border image
// area (the border box grown by border-image-outset), its edge regions
// sized by border-image-width and tiled by border-image-repeat. When the
// image draws, it replaces the border styles.

// biEdge is one side's border-image-width or -outset: a multiple of the
// border width (num), a length, a percentage of the area (width only),
// or auto (the slice's intrinsic size).
type biEdge struct {
	v    float32
	kind byte // 'n' number, 'l' length, 'p' percentage, 'a' auto
}

var borderImageLonghands = []string{"border-image-source", "border-image-slice", "border-image-width",
	"border-image-outset", "border-image-repeat"}

type borderImageSpec struct {
	url        string
	grad       *gradientSpec
	slice      [4]biEdge // 'n' image pixels or 'p' percentage of the image
	fill       bool
	width      [4]biEdge
	outset     [4]biEdge
	repX, repY string // stretch, repeat, round, space
}

// parseBorderImage reads the border-image longhands (from the shorthand
// or the longhands in m); nil when there is no image.
func parseBorderImage(m map[string]string, fs float32) *borderImageSpec {
	vals := map[string]string{}
	if v, ok := m["border-image"]; ok && cssWideKeyword(v) == "" {
		if got, ok := expandBorderImage(v); ok {
			vals = got
		}
	}
	for _, lh := range []string{"border-image-source", "border-image-slice", "border-image-width",
		"border-image-outset", "border-image-repeat"} {
		if v, ok := m[lh]; ok && cssWideKeyword(v) == "" {
			vals[lh] = v
		}
	}
	src := strings.TrimSpace(vals["border-image-source"])
	if src == "" || strings.EqualFold(src, "none") {
		return nil
	}
	b := &borderImageSpec{repX: "stretch", repY: "stretch"}
	if g, ok := parseGradient(src); ok {
		b.grad = g
	} else if u, ok := imageSetURL(src, devicePixelRatio()); ok {
		b.url = u
	} else if u, ok := parseCSSURL(src); ok {
		b.url = u
	} else {
		return nil
	}
	slice := strings.Fields(strings.ToLower(orDefault(vals["border-image-slice"], "100%")))
	var sl []string
	for _, t := range slice {
		if t == "fill" {
			b.fill = true
		} else {
			sl = append(sl, t)
		}
	}
	b.slice = fourEdges(sl, func(t string) (biEdge, bool) {
		if strings.HasSuffix(t, "%") {
			f, ok := parseFloat(strings.TrimSuffix(t, "%"))
			return biEdge{f, 'p'}, ok && f >= 0
		}
		f, ok := parseFloat(t)
		return biEdge{f, 'n'}, ok && f >= 0
	}, biEdge{100, 'p'})
	b.width = fourEdges(strings.Fields(strings.ToLower(orDefault(vals["border-image-width"], "1"))), func(t string) (biEdge, bool) {
		return parseBIEdge(t, fs, true)
	}, biEdge{1, 'n'})
	b.outset = fourEdges(strings.Fields(strings.ToLower(orDefault(vals["border-image-outset"], "0"))), func(t string) (biEdge, bool) {
		return parseBIEdge(t, fs, false)
	}, biEdge{0, 'n'})
	rep := strings.Fields(strings.ToLower(orDefault(vals["border-image-repeat"], "stretch")))
	if len(rep) > 0 {
		b.repX, b.repY = rep[0], rep[0]
		if len(rep) > 1 {
			b.repY = rep[1]
		}
	}
	return b
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func parseBIEdge(t string, fs float32, width bool) (biEdge, bool) {
	switch {
	case width && t == "auto":
		return biEdge{kind: 'a'}, true
	case width && strings.HasSuffix(t, "%"):
		f, ok := parseFloat(strings.TrimSuffix(t, "%"))
		return biEdge{f, 'p'}, ok && f >= 0
	}
	if f, ok := parseFloat(t); ok {
		return biEdge{f, 'n'}, f >= 0
	}
	if px, ok := parseLength(t, fs, 0); ok {
		return biEdge{px, 'l'}, px >= 0
	}
	return biEdge{}, false
}

// fourEdges spreads 1–4 values over top, right, bottom, left.
func fourEdges(toks []string, parse func(string) (biEdge, bool), def biEdge) [4]biEdge {
	var vals []biEdge
	for _, t := range toks {
		e, ok := parse(t)
		if !ok {
			return [4]biEdge{def, def, def, def}
		}
		vals = append(vals, e)
	}
	idx := [5][4]int{{}, {0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}
	if len(vals) == 0 || len(vals) > 4 {
		return [4]biEdge{def, def, def, def}
	}
	var out [4]biEdge
	for i := range out {
		out[i] = vals[idx[len(vals)][i]]
	}
	return out
}

// paintBorderImage draws the nine-slice into the border image area of
// the border box b with border widths bw; false when the source image is
// not available (the border styles paint instead).
func paintBorderImage(canvas qui.Canvas, spec *borderImageSpec, src image.Image, b qui.Rect, bw qui.Insets) bool {
	sides := [4]float32{bw.Top, bw.Right, bw.Bottom, bw.Left}
	// The border image area: the border box grown by the outsets.
	var out [4]float32
	for i, o := range spec.outset {
		if o.kind == 'n' {
			out[i] = o.v * sides[i]
		} else {
			out[i] = o.v
		}
	}
	area := qui.Rect{X: b.X - out[3], Y: b.Y - out[0], W: b.W + out[1] + out[3], H: b.H + out[0] + out[2]}
	if src == nil && spec.grad != nil {
		w, h := int(math.Ceil(float64(area.W))), int(math.Ceil(float64(area.H)))
		if w <= 0 || h <= 0 || w*h > 16<<20 {
			return false
		}
		rgba := image.NewRGBA(image.Rect(0, 0, w, h))
		sh := spec.grad.shaderFor(qui.Rect{W: area.W, H: area.H})
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := sh.ColorAt(float32(x)+0.5, float32(y)+0.5)
				i := rgba.PixOffset(x, y)
				rgba.Pix[i+0], rgba.Pix[i+1], rgba.Pix[i+2], rgba.Pix[i+3] =
					uint8(c.R*c.A*255+0.5), uint8(c.G*c.A*255+0.5), uint8(c.B*c.A*255+0.5), uint8(c.A*255+0.5)
			}
		}
		src = rgba
	}
	if src == nil || area.W <= 0 || area.H <= 0 {
		return false
	}
	ib := src.Bounds()
	iw, ih := float32(ib.Dx()), float32(ib.Dy())
	// Slice offsets into the image (top, right, bottom, left), clamped so
	// opposite slices do not cross.
	var s [4]float32
	for i, e := range spec.slice {
		dim := ih
		if i == 1 || i == 3 {
			dim = iw
		}
		if e.kind == 'p' {
			s[i] = e.v / 100 * dim
		} else {
			s[i] = e.v
		}
		s[i] = min(s[i], dim)
	}
	// Border image widths, scaled down together if they overlap.
	var w [4]float32
	for i, e := range spec.width {
		dim := area.H
		if i == 1 || i == 3 {
			dim = area.W
		}
		switch e.kind {
		case 'n':
			w[i] = e.v * sides[i]
		case 'l':
			w[i] = e.v
		case 'p':
			w[i] = e.v / 100 * dim
		case 'a':
			w[i] = s[i]
		}
	}
	f := float32(1)
	if t := w[0] + w[2]; t > area.H && t > 0 {
		f = min(f, area.H/t)
	}
	if t := w[1] + w[3]; t > area.W && t > 0 {
		f = min(f, area.W/t)
	}
	for i := range w {
		w[i] *= f
	}
	sx := [4]float32{0, s[3], iw - s[1], iw}
	sy := [4]float32{0, s[0], ih - s[2], ih}
	dx := [4]float32{area.X, area.X + w[3], area.X + area.W - w[1], area.X + area.W}
	dy := [4]float32{area.Y, area.Y + w[0], area.Y + area.H - w[2], area.Y + area.H}
	for row := 0; row < 3; row++ {
		for col := 0; col < 3; col++ {
			if row == 1 && col == 1 && !spec.fill {
				continue
			}
			srcR := image.Rect(ib.Min.X+int(sx[col]+0.5), ib.Min.Y+int(sy[row]+0.5), ib.Min.X+int(sx[col+1]+0.5), ib.Min.Y+int(sy[row+1]+0.5))
			dst := qui.Rect{X: dx[col], Y: dy[row], W: dx[col+1] - dx[col], H: dy[row+1] - dy[row]}
			if srcR.Empty() || dst.W <= 0 || dst.H <= 0 {
				continue
			}
			piece := subImage(src, srcR)
			pw, ph := float32(srcR.Dx()), float32(srcR.Dy())
			// Tile size: corners stretch; edges scale to the border width
			// across and keep the aspect along (css-backgrounds-3 §6.5).
			tw, th := dst.W, dst.H
			repX, repY := "stretch", "stretch"
			switch {
			case row == 1 && col != 1: // left / right edge: tiles vertically
				th = ph * dst.W / pw
				repY = spec.repY
			case col == 1 && row != 1: // top / bottom edge: tiles horizontally
				tw = pw * dst.H / ph
				repX = spec.repX
			case row == 1 && col == 1: // middle
				tw, th = pw*w[0]/max(s[0], 1e-3), ph*w[3]/max(s[3], 1e-3)
				if s[0] == 0 || w[0] == 0 {
					tw = dst.W
				}
				if s[3] == 0 || w[3] == 0 {
					th = dst.H
				}
				repX, repY = spec.repX, spec.repY
			}
			drawTiled(canvas, piece, dst, tw, th, repX, repY)
		}
	}
	return true
}

// subImage returns the r part of img (copied when img cannot slice).
func subImage(img image.Image, r image.Rectangle) image.Image {
	if s, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return s.SubImage(r)
	}
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

// tileAxis lays tiles of size along an area of length: their start,
// size and period for stretch / repeat / round / space.
func tileAxis(start, length, size float32, mode string) (first, sz, step float32, n int) {
	if size <= 0 || length <= 0 {
		return start, length, length, 1
	}
	switch mode {
	case "repeat":
		// Centered: the middle tile sits at the center of the area.
		k := int(math.Ceil(float64(length/size)/2))*2 + 1
		first = start + (length-float32(k)*size)/2
		return first, size, size, k
	case "round":
		k := max(1, int(math.Round(float64(length/size))))
		sz = length / float32(k)
		return start, sz, sz, k
	case "space":
		k := int(math.Floor(float64(length / size)))
		if k <= 0 {
			return start, 0, 0, 0
		}
		if k == 1 {
			return start + (length-size)/2, size, size, 1
		}
		gap := (length - float32(k)*size) / float32(k+1)
		return start + gap, size, size + gap, k
	}
	return start, length, length, 1 // stretch
}

func drawTiled(canvas qui.Canvas, img image.Image, dst qui.Rect, tw, th float32, repX, repY string) {
	x0, w, stepX, nx := tileAxis(dst.X, dst.W, tw, repX)
	y0, h, stepY, ny := tileAxis(dst.Y, dst.H, th, repY)
	if nx == 0 || ny == 0 || w <= 0 || h <= 0 {
		return
	}
	save := canvas.Save()
	canvas.ClipRect(dst)
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			canvas.DrawImage(img, qui.Rect{X: x0 + float32(i)*stepX, Y: y0 + float32(j)*stepY, W: w, H: h})
		}
	}
	canvas.RestoreTo(save)
}

// applyBorderImage installs the element's border-image painter.
func (e *El) applyBorderImage(cs *ComputedStyle) {
	spec := cs.borderImage
	if spec == nil {
		e.Box.BorderImage = nil
		return
	}
	var src image.Image
	if spec.url != "" {
		b := e.loadBackgroundImage(spec.url)
		if b == nil {
			e.Box.BorderImage = nil // not loaded yet: resourceReady retries
			return
		}
		src = b.img
	}
	border, _, _ := boxEdges(cs)
	e.Box.BorderImage = func(canvas qui.Canvas, bounds qui.Rect) bool {
		return paintBorderImage(canvas, spec, src, bounds, border)
	}
}
