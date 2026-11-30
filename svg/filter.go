package svg

import (
	"bytes"
	"encoding/xml"
	"image"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/srwiley/rasterx"
)

// Filters (Filter Effects 1), the part animation exporters lean on: a
// <filter> whose primitives are all feComponentTransfer over the source
// graphic. Lottie's SVG renderer inverts a mask's alpha that way —
// `<feFuncA type="table" tableValues="1.0 0.0">` over a group holding a
// transparent full-size rect — to cut a shape out of the masked content:
// Bilibili's muted-volume icon is the speaker with the slash cut out of
// it. The filter region matters as much as the function: inside it the
// transparent pixels become opaque, outside it nothing is drawn. A filter
// with any other primitive is not applied (the element draws as before).

// Filter is a parsed <filter> this package can apply.
type Filter struct {
	ID string
	// Region: x, y, width, height, in the element's bounding box units
	// (fractions) unless UserSpace.
	X, Y, W, H float64
	UserSpace  bool
	// Funcs are the feComponentTransfer steps in order, each R, G, B, A.
	Funcs [][4]transferFunc
}

// transferFunc is one feFuncX (identity when kind is "").
type transferFunc struct {
	kind                                         string
	table                                        []float64
	slope, intercept, amplitude, exponent, offst float64
}

func (f transferFunc) apply(c float64) float64 {
	switch f.kind {
	case "table":
		n := len(f.table) - 1
		if n < 0 {
			return c
		}
		if n == 0 {
			return f.table[0]
		}
		k := int(c * float64(n))
		if k >= n {
			return f.table[n]
		}
		v0, v1 := f.table[k], f.table[k+1]
		return v0 + (c*float64(n)-float64(k))*(v1-v0)
	case "discrete":
		n := len(f.table)
		if n == 0 {
			return c
		}
		k := int(c * float64(n))
		if k >= n {
			k = n - 1
		}
		return f.table[k]
	case "linear":
		return f.slope*c + f.intercept
	case "gamma":
		return f.amplitude*math.Pow(c, f.exponent) + f.offst
	}
	return c
}

// collectFilters parses every <filter id> this package can apply.
func collectFilters(data []byte) map[string]*Filter {
	if !bytes.Contains(bytes.ToLower(data), []byte("<filter")) {
		return nil
	}
	out := map[string]*Filter{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok || !strings.EqualFold(start.Name.Local, "filter") {
			continue
		}
		f := &Filter{X: -0.1, Y: -0.1, W: 1.2, H: 1.2}
		for _, a := range start.Attr {
			switch strings.ToLower(a.Name.Local) {
			case "id":
				f.ID = a.Value
			case "filterunits":
				f.UserSpace = strings.TrimSpace(a.Value) == "userSpaceOnUse" || strings.EqualFold(strings.TrimSpace(a.Value), "userspaceonuse")
			}
		}
		for _, a := range start.Attr {
			v, isPct := strings.TrimSpace(a.Value), false
			if strings.HasSuffix(v, "%") {
				v, isPct = strings.TrimSuffix(v, "%"), true
			}
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				continue
			}
			if isPct {
				n /= 100
			}
			switch strings.ToLower(a.Name.Local) {
			case "x":
				f.X = n
			case "y":
				f.Y = n
			case "width":
				f.W = n
			case "height":
				f.H = n
			}
		}
		if f.UserSpace && !hasAttr(start, "width") {
			f.UserSpace = false // no region given: the default box fractions
		}
		if parseFilterPrimitives(dec, f) && f.ID != "" && len(f.Funcs) > 0 {
			if _, dup := out[f.ID]; !dup {
				out[f.ID] = f
			}
		}
	}
	return out
}

func hasAttr(s xml.StartElement, name string) bool {
	for _, a := range s.Attr {
		if strings.EqualFold(a.Name.Local, name) {
			return true
		}
	}
	return false
}

// parseFilterPrimitives reads a <filter>'s children; false when one is a
// primitive this package does not apply (the token stream is still
// consumed to the filter's end).
func parseFilterPrimitives(dec *xml.Decoder, f *Filter) bool {
	ok := true
	depth := 1
	var cur *[4]transferFunc
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			name := strings.ToLower(t.Name.Local)
			switch {
			case depth == 2 && name == "fecomponenttransfer":
				for _, a := range t.Attr {
					if strings.EqualFold(a.Name.Local, "in") && a.Value != "SourceGraphic" && !strings.EqualFold(a.Value, "sourcegraphic") {
						ok = false
					}
				}
				f.Funcs = append(f.Funcs, [4]transferFunc{})
				cur = &f.Funcs[len(f.Funcs)-1]
			case depth == 3 && cur != nil && strings.HasPrefix(name, "fefunc") && len(name) == 7:
				ch := strings.IndexByte("rgba", name[6])
				if ch < 0 {
					continue
				}
				cur[ch] = parseTransferFunc(t)
			case depth == 2:
				ok = false // another primitive
			}
		case xml.EndElement:
			depth--
			if depth == 1 {
				cur = nil
			}
		}
	}
	return ok
}

func parseTransferFunc(t xml.StartElement) transferFunc {
	f := transferFunc{slope: 1, amplitude: 1, exponent: 1}
	num := func(v string) float64 {
		n, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return n
	}
	for _, a := range t.Attr {
		switch strings.ToLower(a.Name.Local) {
		case "type":
			f.kind = strings.ToLower(strings.TrimSpace(a.Value))
		case "tablevalues":
			for _, s := range strings.FieldsFunc(a.Value, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' }) {
				if n, err := strconv.ParseFloat(s, 64); err == nil {
					f.table = append(f.table, n)
				}
			}
		case "slope":
			f.slope = num(a.Value)
		case "intercept":
			f.intercept = num(a.Value)
		case "amplitude":
			f.amplitude = num(a.Value)
		case "exponent":
			f.exponent = num(a.Value)
		case "offset":
			f.offst = num(a.Value)
		}
	}
	if f.kind == "identity" {
		f.kind = ""
	}
	return f
}

// resolveFilters links every filter="url(#id)" — in the drawn tree and in
// the masks — to its <filter>.
func resolveFilters(root *Group, masks map[string]*Mask, filters map[string]*Filter) {
	var link func(Element)
	link = func(e Element) {
		if b := e.base(); b.FilterRef != "" {
			b.filter = filters[b.FilterRef]
		}
		for _, c := range childrenOf(e) {
			link(c)
		}
	}
	link(root)
	for _, m := range masks {
		for _, c := range m.Children {
			link(c)
		}
	}
}

// drawFiltered paints e into an offscreen layer, runs its filter over the
// filter region and composites the result onto d's image. False when d's
// destination is not an RGBA image.
func drawFiltered(e Element, f *Filter, d *rasterx.Dasher, m rasterx.Matrix2D, s resolvedStyle, opacity float64) bool {
	scanner, ok := d.Scanner.(*rasterx.ScannerGV)
	if !ok {
		return false
	}
	dst, ok := scanner.Dest.(*image.RGBA)
	if !ok {
		return false
	}
	b := dst.Bounds()
	src := image.NewRGBA(b)
	e.draw(rasterx.NewDasher(b.Dx(), b.Dy(), rasterx.NewScannerGV(b.Dx(), b.Dy(), src, b)), m, s, 1)
	// The filter region in user space, then on the device (its bounding
	// box under m).
	rx, ry, rw, rh := f.X, f.Y, f.W, f.H
	if !f.UserSpace {
		bb := e.Bounds()
		rx, ry = float64(bb.X)+f.X*float64(bb.W), float64(bb.Y)+f.Y*float64(bb.H)
		rw, rh = f.W*float64(bb.W), f.H*float64(bb.H)
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range [4][2]float64{{rx, ry}, {rx + rw, ry}, {rx, ry + rh}, {rx + rw, ry + rh}} {
		x, y := m.Transform(p[0], p[1])
		minX, minY, maxX, maxY = math.Min(minX, x), math.Min(minY, y), math.Max(maxX, x), math.Max(maxY, y)
	}
	region := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY))).Intersect(b)
	op := clamp01(opacity)
	for y := region.Min.Y; y < region.Max.Y; y++ {
		i := src.PixOffset(region.Min.X, y)
		for x := region.Min.X; x < region.Max.X; x, i = x+1, i+4 {
			// Unpremultiplied components (feComponentTransfer works on
			// non-premultiplied color values).
			a := float64(src.Pix[i+3]) / 255
			var c [4]float64
			if a > 0 {
				for k := 0; k < 3; k++ {
					c[k] = float64(src.Pix[i+k]) / 255 / a
				}
			}
			c[3] = a
			for _, fn := range f.Funcs {
				for k := 0; k < 4; k++ {
					c[k] = clamp01(fn[k].apply(c[k]))
				}
			}
			na := c[3] * op
			if na <= 0 {
				continue
			}
			inv := 1 - na
			for k := 0; k < 3; k++ {
				v := c[k]*na*255 + float64(dst.Pix[i+k])*inv
				dst.Pix[i+k] = uint8(math.Min(255, v+0.5))
			}
			dst.Pix[i+3] = uint8(math.Min(255, na*255+float64(dst.Pix[i+3])*inv+0.5))
		}
	}
	return true
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
