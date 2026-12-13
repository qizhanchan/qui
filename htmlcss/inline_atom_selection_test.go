package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/fonts/jetbrainsmono"
	"github.com/qizhanchan/qui/widgets"
)

// An inline <code> chip with padding and a radius is an atomic child of
// its paragraph's InlineBox and paints its own background. Selecting
// across it must tint the chip too (Chrome paints the highlight above
// inline backgrounds), not leave it untouched inside the highlighted run.
func TestInlineAtomSelectionOverBackground(t *testing.T) {
	win := qui.NewTestWindow(qui.Size{W: 400, H: 100})
	res := RenderDoc(`<body><p><code class="c">gu</code> 命令行，和 <code class="c">carbon</code> 驱动</p></body>`,
		`body{margin:0;background:#202020;color:#ddd;font:16px/24px sans-serif}code.c{font-family:Menlo;font-size:13px;background:#ff0000;padding:1px 4px;border-radius:4px}`, Options{Window: win})
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 400, H: 100})
	var box *widgets.InlineBox
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		if ib, ok := w.(*widgets.InlineBox); ok && box == nil {
			box = ib
		}
		if c, ok := w.(interface{ ChildList() []qui.Widget }); ok {
			for _, ch := range c.ChildList() {
				walk(ch)
			}
		}
	}
	walk(res.Root)
	if box == nil {
		t.Fatal("no InlineBox")
	}
	pure := func() int {
		img := image.NewRGBA(image.Rect(0, 0, 400, 100))
		res.Root.Draw(qui.NewImageCanvas(img))
		n := 0
		for y := 0; y < 100; y++ {
			for x := 0; x < 400; x++ {
				if c := img.RGBAAt(x, y); c.R == 255 && c.G == 0 && c.B == 0 {
					n++
				}
			}
		}
		return n
	}
	if pure() == 0 {
		t.Fatal("chip background not painted")
	}
	box.SetSelectionRange(0, box.SelectableLength())
	if n := pure(); n != 0 {
		t.Fatalf("%d chip pixels left untinted by the selection", n)
	}
}

// The space before an atomic chip collapses into the gap before it and
// has no fragment of its own, and a full-width "：" measures narrower on
// its own than laid out; a selection running across both must still
// paint one unbroken band (Chrome highlights the whole run).
func TestInlineSelectionCoversSpaceBeforeAtom(t *testing.T) {
	const fam = "QUI Test Selection Mono"
	if err := qui.LoadFontVariantFromBytes(fam, qui.FontWeightNormal, false, jetbrainsmono.Regular()); err != nil {
		t.Fatalf("register: %v", err)
	}
	win := qui.NewTestWindow(qui.Size{W: 900, H: 60})
	res := RenderDoc(`<body><p>ab <code class="c">gu</code> 驱动： <code class="c">gu build</code>、x</p></body>`,
		`body{margin:0;background:#202020;color:#ddd;font-size:14px;line-height:24px;font-family:'`+fam+`'}p{margin:0}code.c{font-size:13px;background:#ff0000;padding:1px 4px;border-radius:4px}`, Options{Window: win})
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 900, H: 60})
	var box *widgets.InlineBox
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		if ib, ok := w.(*widgets.InlineBox); ok && box == nil {
			box = ib
		}
		if c, ok := w.(interface{ ChildList() []qui.Widget }); ok {
			for _, ch := range c.ChildList() {
				walk(ch)
			}
		}
	}
	walk(res.Root)
	box.SetSelectionRange(0, box.SelectableLength())
	img := image.NewRGBA(image.Rect(0, 0, 900, 60))
	res.Root.Draw(qui.NewImageCanvas(img))
	bg := func(x, y int) bool { c := img.RGBAAt(x, y); return c.R == 0x20 && c.G == 0x20 && c.B == 0x20 }
	y := 2 // through the line box, above the chips' backgrounds
	first, last := -1, -1
	for x := 0; x < 900; x++ {
		if !bg(x, y) {
			if first < 0 {
				first = x
			}
			last = x
		}
	}
	if first < 0 {
		t.Fatal("no highlight")
	}
	for x := first; x <= last; x++ {
		if bg(x, y) {
			t.Fatalf("unhighlighted gap at x=%d (band %d–%d)", x, first, last)
		}
	}
}
