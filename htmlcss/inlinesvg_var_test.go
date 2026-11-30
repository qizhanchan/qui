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
