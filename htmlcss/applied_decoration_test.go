package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// TestAppliedDecorations (audit 05 M44, S8): decorations propagate with
// their decorating box's paint, also into block descendants, but not
// into atomic inlines or out-of-flow boxes.
func TestAppliedDecorations(t *testing.T) {
	html := `<body><div id=d><a id=a><span id=s>x</span></a><p id=p>y</p><span id=ib>z</span><em id=ab>w</em></div></body>`
	css := `#d{text-decoration:line-through}#a{color:blue;text-decoration:underline}#s{color:red;text-decoration:overline wavy}#ib{display:inline-block}#ab{position:absolute}`
	res := RenderDoc(html, css, Options{})
	cs := func(id string) *ComputedStyle { return res.ByID[id].(*El).lastCS }

	s := cs("s").decorationPaint()
	if s.Applied == nil || len(*s.Applied) != 3 {
		t.Fatalf("span: applied %v, want the div's, the link's and its own", s.Applied)
	}
	layers := *s.Applied
	if layers[0].Lines != qui.DecorationLineThrough || layers[1].Lines != qui.DecorationUnderline || layers[2].Lines != qui.DecorationOverline {
		t.Errorf("span layers in the wrong order: %+v", layers)
	}
	if c := layers[1].Paint.Color; c.B < 0.9 || c.R > 0.1 {
		t.Errorf("the link's underline takes the span's color: %v", c)
	}
	if layers[2].Paint.Style != qui.DecorationWavy || layers[1].Paint.Style != qui.DecorationSolid {
		t.Errorf("styles not kept per layer: %+v", layers)
	}
	if p := cs("p").decoration(); p != qui.DecorationLineThrough {
		t.Errorf("block descendant decoration = %v, want the div's line-through", p)
	}
	for _, id := range []string{"ib", "ab"} {
		if d := cs(id).decoration(); d != 0 {
			t.Errorf("#%s: decorations propagated into an atomic or out-of-flow box: %v", id, d)
		}
	}
}

// TestAppliedDecorationPaintColor: the underline under red text inside a
// blue underlined link is painted blue.
func TestAppliedDecorationPaintColor(t *testing.T) {
	res := RenderDoc(`<body><a id=a>__<span>____</span></a></body>`,
		`body{margin:0;font:20px sans-serif}a{color:#00f;text-decoration:underline;text-decoration-thickness:3px;text-decoration-skip-ink:none}span{color:#f00}`, Options{})
	res.Root.Layout(qui.Rect{W: 200, H: 40})
	img := image.NewRGBA(image.Rect(0, 0, 200, 40))
	res.Root.Draw(qui.NewImageCanvas(img))
	red := 0
	for y := 0; y < 40; y++ {
		for x := 0; x < 200; x++ {
			if p := img.RGBAAt(x, y); p.R > 200 && p.B < 60 && p.A > 200 {
				red++
			}
		}
	}
	// "____" underscores are red glyphs; the underline below must stay
	// blue, so count blue pixels under the span's text.
	blue := 0
	for y := 0; y < 40; y++ {
		for x := 40; x < 100; x++ {
			if p := img.RGBAAt(x, y); p.B > 200 && p.R < 60 && p.A > 200 {
				blue++
			}
		}
	}
	if blue == 0 {
		t.Errorf("no blue underline under the red span (red pixels %d)", red)
	}
}
