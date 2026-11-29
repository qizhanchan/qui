package svg

import (
	"image"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/internal/gfx"
)

// A part of a picture rendered on its own is that part of the whole
// picture — solid, even-odd, gradient fills and a clip path alike (each
// goes through its own rasterizer). Exact but for rasterx's solid fills,
// whose float32 coverage sums round a little differently once the path is
// moved by the region's origin: a few levels on anti-aliased edges.
func TestRasterizeRegionIsACropOfTheWhole(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100" preserveAspectRatio="none">
<defs><linearGradient id="g"><stop offset="0" stop-color="#f00"/><stop offset="1" stop-color="#00f"/></linearGradient>
<clipPath id="c"><circle cx="150" cy="50" r="40"/></clipPath></defs>
<path d="M10 10 L90 20 L60 90 Z" fill="#0a0"/>
<path d="M20 20 h60 v60 h-60 Z M35 35 h30 v30 h-30 Z" fill-rule="evenodd" fill="#000" fill-opacity="0.6"/>
<rect x="100" y="5" width="95" height="40" fill="url(#g)"/>
<rect x="100" y="0" width="100" height="100" fill="#fa0" clip-path="url(#c)"/>
</svg>`
	d, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	rs, ok := d.Once().(gfx.RegionVectorSource)
	if !ok {
		t.Fatal("a Once document cannot render a region")
	}
	const w, h = 403, 211
	whole := image.NewRGBA(image.Rect(0, 0, w, h))
	rs.RasterizeInto(whole, qui.Color{})
	for _, r := range []image.Rectangle{image.Rect(0, 0, w, h), image.Rect(37, 21, 190, 160), image.Rect(250, 40, 403, 211), image.Rect(5, 100, 6, 101)} {
		part := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		rs.RasterizeRegion(part, w, h, r.Min, qui.Color{})
		bad := 0
		for y := 0; y < r.Dy(); y++ {
			for x := 0; x < r.Dx(); x++ {
				a := part.RGBAAt(x, y)
				b := whole.RGBAAt(r.Min.X+x, r.Min.Y+y)
				if absDiff(a.R, b.R) > 6 || absDiff(a.G, b.G) > 6 || absDiff(a.B, b.B) > 6 || absDiff(a.A, b.A) > 6 {
					bad++
				}
			}
		}
		if bad > 0 {
			t.Errorf("region %v: %d pixels differ from the whole picture", r, bad)
		}
	}
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
