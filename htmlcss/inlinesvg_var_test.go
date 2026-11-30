package htmlcss

import (
	"image"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
)

// SVG presentation attributes are CSS: var() in them resolves against the
// element's custom properties (GitHub's hero grid fills its rects with
// fill="var(--brand-color-canvas-subtle)"; left verbatim it painted black).
func TestInlineSVGAttrVar(t *testing.T) {
	SetWebCompat(true)
	defer SetWebCompat(false)
	res := RenderDoc(`<body style="--canvas: #f6f8fa"><svg id="s" width="10" height="10"><rect id="r" fill="var(--canvas)" stroke="var(--missing)" width="10" height="10"></rect></svg></body>`, "", Options{DocumentRoot: true, ScriptDOM: true, ViewportWidth: 100, ViewportHeight: 100})
	s, _ := res.ByID["s"].(*El)
	if s == nil {
		t.Fatal("no svg")
	}
	var b strings.Builder
	writeSVGEl(&b, s, true)
	got := b.String()
	if !strings.Contains(got, `fill="#f6f8fa"`) {
		t.Fatalf("fill var not resolved: %s", got)
	}
	if strings.Contains(got, `stroke=`) {
		t.Fatalf("unresolvable stroke kept: %s", got)
	}
}

// <use href="#id"> draws the referenced element, also from another <svg>
// (GitHub's file tree takes its folder/file icons from a hidden sprite of
// <symbol>s): the symbol's viewBox maps onto the viewport, and the copy
// inherits the <use>'s paint, not the sprite's.
func TestInlineSVGUseSymbol(t *testing.T) {
	SetWebCompat(true)
	defer SetWebCompat(false)
	res := RenderDoc(`<body style="color:#0000ff"><svg id="s" width="32" height="32" viewBox="0 0 16 16" fill="currentColor"><use href="#ic"></use></svg>`+
		`<svg style="display:none;color:red"><symbol id="ic" viewBox="0 0 8 8"><rect width="8" height="8"></rect></symbol></svg></body>`, "", Options{DocumentRoot: true, ScriptDOM: true, ViewportWidth: 100, ViewportHeight: 100})
	s, _ := res.ByID["s"].(*El)
	if s == nil {
		t.Fatal("no svg")
	}
	var b strings.Builder
	writeSVGEl(&b, s, true)
	got := b.String()
	if !strings.Contains(got, `<g transform="translate(0 0) scale(2)"`) || !strings.Contains(got, `<rect width="8" height="8"></rect>`) {
		t.Fatalf("use not expanded: %s", got)
	}
	if strings.Contains(got, "#ff0000") {
		t.Fatalf("copy took the sprite's style: %s", got)
	}
	img := s.media().inlineSVG
	if img == nil {
		t.Fatal("no drawing")
	}
	px := img.Rasterize(32, 32, qui.Color{}).(*image.RGBA)
	if c := px.RGBAAt(16, 16); c.B < 200 || c.A < 200 {
		t.Fatalf("drawing is not the use's blue: %v", c)
	}
}

// Attribute and element names reach the renderer in their SVG camelCase
// even when the DOM stored them lowercased (HTML parser, q-browser's script
// DOM). Bilibili's lottie volume icon cuts the speaker with a mask whose
// filter inverts alpha through <feFuncA tableValues>; lowercased, the
// filter did nothing and only the mute slash's shape of the speaker showed.
func TestInlineSVGCamelCaseNames(t *testing.T) {
	SetWebCompat(true)
	defer SetWebCompat(false)
	res := RenderDoc(`<body><svg id="s" viewbox="0 0 88 88" width="88" height="88"><defs>`+
		`<filter id="f" filterunits="objectBoundingBox" x="0%" y="0%" width="100%" height="100%"><fecomponenttransfer in="SourceGraphic"><fefunca type="table" tablevalues="1 0"></fefunca></fecomponenttransfer></filter>`+
		`<mask id="m" mask-type="alpha"><g filter="url(#f)"><rect width="88" height="88" fill="#fff" opacity="0"></rect><path d="M0,0 L10,0 L10,10z" fill="#fff"></path></g></mask></defs>`+
		`<rect x="20" y="20" width="48" height="48" fill="#0000ff" mask="url(#m)"></rect></svg></body>`, "", Options{DocumentRoot: true, ScriptDOM: true, ViewportWidth: 100, ViewportHeight: 100})
	s, _ := res.ByID["s"].(*El)
	if s == nil {
		t.Fatal("no svg")
	}
	var b strings.Builder
	writeSVGEl(&b, s, true)
	got := b.String()
	for _, want := range []string{`viewBox=`, `filterUnits=`, `<feComponentTransfer`, `<feFuncA`, `tableValues=`} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s not restored: %s", want, got)
		}
	}
	px := s.media().inlineSVG.Rasterize(88, 88, qui.Color{}).(*image.RGBA)
	if c := px.RGBAAt(44, 44); c.B < 200 || c.A < 200 {
		t.Fatalf("speaker masked out: center = %v", c)
	}
}
