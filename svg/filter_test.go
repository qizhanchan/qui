package svg

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// Lottie's cut-out: a mask of type alpha whose content goes through an
// feComponentTransfer that inverts alpha. Inside the filter region (the
// group's bounding box, a transparent full-size rect included) the
// transparent pixels become opaque and the shape's become transparent, so
// the masked content shows everywhere but under the shape. Tag and
// attribute names may come lowercased from an HTML DOM.
func TestAlphaMaskThroughInvertingFilter(t *testing.T) {
	for name, src := range map[string]string{
		"camelCase": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" width="40" height="40">
<defs><filter id="inv" filterUnits="objectBoundingBox" x="0%" y="0%" width="100%" height="100%">
<feComponentTransfer in="SourceGraphic"><feFuncA type="table" tableValues="1.0 0.0"/></feComponentTransfer></filter>
<mask id="m" mask-type="alpha"><g filter="url(#inv)"><rect width="40" height="40" fill="#fff" opacity="0"/>
<rect x="0" y="15" width="40" height="10" fill="#fff"/></g></mask></defs>
<g mask="url(#m)"><rect width="40" height="40" fill="rgb(255,0,0)"/></g></svg>`,
		"lowercase": `<svg xmlns="http://www.w3.org/2000/svg" viewbox="0 0 40 40" width="40" height="40">
<defs><filter id="inv" filterunits="objectBoundingBox" x="0%" y="0%" width="100%" height="100%">
<fecomponenttransfer in="SourceGraphic"><fefunca type="table" tablevalues="1.0 0.0"></fefunca></fecomponenttransfer></filter>
<mask id="m" mask-type="alpha"><g filter="url(#inv)"><rect width="40" height="40" fill="#fff" opacity="0"></rect>
<rect x="0" y="15" width="40" height="10" fill="#fff"></rect></g></mask></defs>
<g mask="url(#m)"><rect width="40" height="40" fill="rgb(255,0,0)"></rect></g></svg>`,
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := ParseBytes([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			img := doc.Rasterize(40, 40, qui.Color{})
			alpha := func(x, y int) uint32 { _, _, _, a := img.At(x, y).RGBA(); return a >> 8 }
			if a := alpha(20, 5); a < 250 {
				t.Errorf("above the cut: alpha %d, want opaque", a)
			}
			if a := alpha(20, 20); a > 5 {
				t.Errorf("in the cut: alpha %d, want transparent", a)
			}
			if a := alpha(20, 35); a < 250 {
				t.Errorf("below the cut: alpha %d, want opaque", a)
			}
		})
	}
}

// mask-type: alpha takes the mask's alpha: a black opaque mask shows the
// content, where a luminance mask would hide it.
func TestMaskTypeAlpha(t *testing.T) {
	for _, c := range []struct {
		typ  string
		want bool
	}{{"alpha", true}, {"luminance", false}} {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" width="10" height="10">
<mask id="m" mask-type="` + c.typ + `"><rect width="10" height="10" fill="#000"/></mask>
<rect width="10" height="10" fill="#00f" mask="url(#m)"/></svg>`
		doc, err := ParseBytes([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		var rgba image.Image = doc.Rasterize(10, 10, qui.Color{})
		_, _, _, a := rgba.At(5, 5).RGBA()
		if shown := a>>8 > 250; shown != c.want {
			t.Errorf("mask-type %s: alpha %d, want shown=%v", c.typ, a>>8, c.want)
		}
	}
}

// display: none hides a group and its subtree (Lottie switches its
// play / pause layers that way; the hidden one is often fully opaque),
// and visibility: hidden hides an element unless a child says visible.
func TestDisplayNoneAndVisibility(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 30 10" width="30" height="10">
<g style="display: none;" opacity="1"><rect x="0" width="10" height="10" fill="#fff"/></g>
<g visibility="hidden"><rect x="10" width="10" height="10" fill="#fff"/></g>
<g style="visibility:hidden"><rect x="20" width="10" height="10" fill="#fff" visibility="visible"/></g></svg>`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	img := doc.Rasterize(30, 10, qui.Color{})
	for _, c := range []struct {
		x    int
		want bool
	}{{5, false}, {15, false}, {25, true}} {
		_, _, _, a := img.At(c.x, 5).RGBA()
		if shown := a>>8 > 250; shown != c.want {
			t.Errorf("x=%d: alpha %d, want shown=%v", c.x, a>>8, c.want)
		}
	}
	// A display: none child adds nothing to its group's bounding box.
	g := &Group{Children: []Element{&Rect{X: 0, Y: 0, W: 10, H: 10}, &Rect{elementBase: elementBase{Style: Style{DisplayNone: true}}, X: 50, Y: 50, W: 10, H: 10}}}
	if b := g.Bounds(); b.W != 10 || b.H != 10 {
		t.Errorf("bounds %+v, want the visible rect only", b)
	}
}
