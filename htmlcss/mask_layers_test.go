package htmlcss

import (
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/qizhanchan/qui"
)

// A mask with several layers shows the content where any of them covers
// it (CSS Masking 1 § 6, mask-composite: add). The shape is the one a
// video site puts over its scrolling comments: two hairline gradients at
// the top and the bottom edge, then an SVG that covers everything but a
// silhouette. Reading only the first layer left a hairline of the content.
func TestMaskImageLayersAdd(t *testing.T) {
	// The SVG covers the left 60 of 100 units; the right 40 are the hole.
	svgSrc := `<svg xmlns="http://www.w3.org/2000/svg" width="100px" height="50px" viewBox="0 0 100 50" preserveAspectRatio="xMidYMid meet"><path d="M0 0 L60 0 L60 50 L0 50 Z" fill="#000"/></svg>`
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svgSrc))
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#m{-webkit-mask-position:center;mask-position:center}
</style></head><body style="margin:0">
<div id=m style="width:100px;height:50px;background:#00f;-webkit-mask-image: linear-gradient(to bottom,
                rgba(0,0,0,1),
                rgba(0,0,0,1) 4%,
                rgba(0,0,0,0) 4%),
                linear-gradient(to bottom,
                rgba(0,0,0,0) 96%,
                rgba(0,0,0,1) 96%,
                rgba(0,0,0,1)),url(`+uri+`)"></div>
</body></html>`)
	img := paintWhite(res.Root)
	blue := func(x, y int) bool { c := img.RGBAAt(x, y); return c.B > 200 && c.R < 60 }
	white := func(x, y int) bool { c := img.RGBAAt(x, y); return c.R > 200 && c.G > 200 }
	if !blue(30, 25) {
		t.Errorf("under the SVG layer = %v, want the content (blue)", img.RGBAAt(30, 25))
	}
	if !white(80, 25) {
		t.Errorf("in the SVG layer's hole = %v, want masked away (white)", img.RGBAAt(80, 25))
	}
	// The gradient layers add their edge strips over the hole.
	if !blue(80, 0) || !blue(80, 49) {
		t.Errorf("edge strips = %v / %v, want the content (blue)", img.RGBAAt(80, 0), img.RGBAAt(80, 49))
	}
}

func TestParseMaskLayers(t *testing.T) {
	ms, ok := parseMask(map[string]string{
		"mask-image":    "linear-gradient(#000, transparent), none, url(a.svg)",
		"mask-repeat":   "no-repeat, repeat-x",
		"mask-position": "center",
		"mask-size":     "10px 20px, auto, contain",
	}, 16)
	if !ok || ms.grad == nil || len(ms.more) != 1 {
		t.Fatalf("layers = %+v ok=%v, want a gradient layer and one more (none is left out)", ms, ok)
	}
	if ms.repeatX || ms.sizeW == nil || ms.sizeW.px != 10 || ms.posX.pct != 0.5 {
		t.Errorf("first layer = %+v, want no-repeat, 10px wide, centered", ms)
	}
	// Third layer: lists repeat, so mask-repeat's entry is the first again.
	if l := ms.more[0]; l.url != "a.svg" || l.repeatX || l.size != "contain" || l.posX.pct != 0.5 {
		t.Errorf("third layer = %+v, want a.svg, no-repeat, contain, centered", l)
	}
	ms, ok = parseMask(map[string]string{"-webkit-mask": "url(a.svg) no-repeat, linear-gradient(#000, #000) center / 4px 4px"}, 16)
	if !ok || ms.url != "a.svg" || ms.repeatX || len(ms.more) != 1 || ms.more[0].grad == nil || ms.more[0].sizeW == nil || ms.more[0].sizeW.px != 4 {
		t.Errorf("shorthand layers = %+v ok=%v", ms, ok)
	}
	if _, ok := parseMask(map[string]string{"mask-image": "none, none"}, 16); ok {
		t.Error("a mask of none layers should not parse")
	}
	if _, ok := parseMask(map[string]string{"-webkit-mask-image": ""}, 16); ok {
		t.Error("an empty mask-image should not parse")
	}
}

// A gradient mask layer is filled only where it is not transparent
// (paintedBands); the pixels are the ones a fill of the whole box gives.
func TestMaskGradientBandsPaintTheSame(t *testing.T) {
	page := func(grad string) string {
		return `<!doctype html><html><body style="margin:0">
<div style="width:120px;height:60px;background:#00f;mask-image:` + grad + `"></div>
</body></html>`
	}
	for _, grad := range []string{
		// hairlines at two edges (the video site's shape)
		"linear-gradient(to bottom, #000, #000 3.3%, transparent 3.3%), linear-gradient(to bottom, transparent 96.7%, #000 96.7%, #000)",
		// a soft edge that ends inside the box, and one from the right
		"linear-gradient(to right, transparent 30%, #000 60%, transparent 60%)",
		"linear-gradient(to left, #000 10px, transparent 40px)",
		"linear-gradient(to top, rgba(0,0,0,.5) 20%, transparent 20%)",
		// nothing transparent to skip; a diagonal; all transparent
		"linear-gradient(to right, #000, rgba(0,0,0,.2))",
		"linear-gradient(45deg, #000 20%, transparent 20%)",
		"linear-gradient(to bottom, transparent, transparent)",
	} {
		maskGradientBands = false
		_, res := renderWeb(t, page(grad))
		want := paintWhite(res.Root)
		maskGradientBands = true
		_, res = renderWeb(t, page(grad))
		got := paintWhite(res.Root)
		b := want.Bounds()
		diff := 0
		for y := b.Min.Y; y < b.Max.Y && y < 70; y++ {
			for x := b.Min.X; x < b.Max.X && x < 130; x++ {
				if want.RGBAAt(x, y) != got.RGBAAt(x, y) {
					if diff == 0 {
						t.Errorf("%s: pixel (%d,%d) = %v, want %v", grad, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
					}
					diff++
				}
			}
		}
		if diff > 0 {
			t.Errorf("%s: %d pixels differ", grad, diff)
		}
	}
}

func TestGradientPaintedBands(t *testing.T) {
	g, ok := parseGradient("linear-gradient(to bottom, #000, #000 5%, transparent 5%)")
	if !ok {
		t.Fatal("gradient should parse")
	}
	bands := g.paintedBands(qui.Rect{X: 10, Y: 20, W: 100, H: 200})
	if len(bands) != 1 || bands[0].Y != 20 || bands[0].H != 11 || bands[0].X != 10 || bands[0].W != 100 {
		t.Errorf("bands = %+v, want the top 10px and one more", bands)
	}
	g, _ = parseGradient("linear-gradient(to right, #000, #fff)")
	if b := g.paintedBands(qui.Rect{W: 100, H: 100}); b != nil {
		t.Errorf("an opaque gradient has no bands, got %+v", b)
	}
	g, _ = parseGradient("linear-gradient(to right, transparent, transparent)")
	if b := g.paintedBands(qui.Rect{W: 100, H: 100}); b == nil || len(b) != 0 {
		t.Errorf("a transparent gradient paints nothing: bands = %#v, want empty", b)
	}
}

// A mask-image a script replaces with another data: URL is one it
// animates — a new picture per frame. Its SVG is drawn without a kept
// raster (the box's size per picture otherwise), and shows the same.
func TestAnimatedDataURLMaskDrawnOnce(t *testing.T) {
	svgURI := func(w int) string {
		src := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="100px" height="50px" viewBox="0 0 100 50"><path d="M0 0 L%d 0 L%d 50 L0 50 Z" fill="#000"/></svg>`, w, w)
		return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(src))
	}
	_, res := renderWeb(t, `<!doctype html><html><body style="margin:0">
<div id=m style="width:100px;height:50px;background:#00f;mask-image:url(`+svgURI(60)+`)"></div>
</body></html>`)
	m := res.ByID["m"].(*El)
	if src := m.media().maskSrcs; len(src) != 1 || src[0].vector == nil || src[0].once {
		t.Fatalf("first mask source = %+v, want a kept vector", src)
	}
	m.SetAttr("style", "width:100px;height:50px;background:#00f;mask-image:url("+svgURI(30)+")")
	res.Engine.FlushPendingStyles()
	if src := m.media().maskSrcs; len(src) != 1 || src[0].vector == nil || !src[0].once {
		t.Fatalf("replaced mask source = %+v, want a vector drawn once", src)
	}
	for i := 0; i < 2; i++ { // twice: the pooled rasterizer is reused
		img := paintWhite(res.Root)
		if c := img.RGBAAt(15, 25); !(c.B > 200 && c.R < 60) {
			t.Errorf("paint %d: under the new mask = %v, want blue", i, c)
		}
		if c := img.RGBAAt(45, 25); !(c.R > 200 && c.G > 200) {
			t.Errorf("paint %d: where only the old mask covered = %v, want white", i, c)
		}
	}
}
