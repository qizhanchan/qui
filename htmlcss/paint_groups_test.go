package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

func renderDoc(t *testing.T, html, css string, w, h int) *image.RGBA {
	t.Helper()
	res := RenderDoc(html, css, Options{})
	res.Root.Layout(qui.Rect{W: float32(w), H: float32(h)})
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	res.Root.Draw(qui.NewImageCanvas(img))
	return img
}

// TestVisibilityVisibleDescendant (audit 05 S7): a visible child of a
// hidden box paints; the hidden box's own background does not.
func TestVisibilityVisibleDescendant(t *testing.T) {
	img := renderDoc(t, `<body><div id=h><div id=v></div></div></body>`,
		`body{margin:0}#h{visibility:hidden;background:#f00;padding:10px;width:60px}#v{visibility:visible;background:#0f0;height:20px}`, 100, 60)
	if p := img.RGBAAt(2, 2); p.A != 0 {
		t.Errorf("hidden box painted its background: %v", p)
	}
	if p := img.RGBAAt(20, 15); p.G < 200 || p.R > 50 {
		t.Errorf("visible descendant not painted: %v", p)
	}
}

// visibility: hidden inherits: a grandchild that declares nothing paints
// nothing either — neither its background nor its text. (react.dev's code
// tabs keep an invisible copy of the tab list, <div class=invisible><div>
// <div><button>App.js</button>…, under the visible tab: its label showed
// through as a ghost.) A descendant that declares visible still paints.
func TestVisibilityHiddenInheritsToGrandchildren(t *testing.T) {
	const css = `body{margin:0;font-size:20px}#h{visibility:hidden}` +
		`#g{background:#f00;height:20px;color:#00f}#v{visibility:visible;background:#0f0;height:20px}`
	for _, web := range []bool{false, true} {
		res := RenderDoc(`<body><div id=h><div><div id=g>App.js</div></div><div><div id=v></div></div></div></body>`, css, Options{Web: web})
		res.Root.Layout(qui.Rect{W: 100, H: 60})
		img := image.NewRGBA(image.Rect(0, 0, 100, 60))
		res.Root.Draw(qui.NewImageCanvas(img))
		for y := 0; y < 20; y++ {
			for x := 0; x < 100; x++ {
				if p := img.RGBAAt(x, y); p.A != 0 {
					t.Fatalf("web=%v: hidden grandchild painted at %d,%d: %v", web, x, y, p)
				}
			}
		}
		if p := img.RGBAAt(20, 30); p.G < 200 || p.R > 50 {
			t.Errorf("web=%v: visible descendant not painted: %v", web, p)
		}
	}
}

// TestOutlineOffsetStyleAndEffects (audit 05 S7): outline-offset moves the
// ring off the border box, and the box's opacity applies to it.
func TestOutlineOffsetStyleAndEffects(t *testing.T) {
	img := renderDoc(t, `<body><div id=o></div></body>`,
		`body{margin:0}#o{margin:20px;width:40px;height:20px;outline:4px solid #00f;outline-offset:6px}`, 100, 70)
	// Border box 20..60 × 20..40; ring from 6 to 10 px outside it.
	if p := img.RGBAAt(12, 30); p.B < 200 {
		t.Errorf("ring missing at offset: %v", p)
	}
	if p := img.RGBAAt(16, 30); p.A != 0 {
		t.Errorf("gap between box and ring painted: %v", p)
	}
	img = renderDoc(t, `<body><div id=o></div></body>`,
		`body{margin:0}#o{margin:20px;width:40px;height:20px;outline:4px solid #00f;opacity:.5}`, 100, 70)
	if p := img.RGBAAt(18, 30); p.A < 100 || p.A > 160 {
		t.Errorf("outline outside the opacity group: alpha %d", p.A)
	}
}
