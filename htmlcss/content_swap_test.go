package htmlcss

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/svg"
	"github.com/qizhanchan/qui/widgets"
)

// Every way of swapping what an element shows while its CSS and box stay
// the same must damage it: a restyle that computes the same style
// invalidates nothing on its own, so a setter that only stores the new
// content leaves the old pixels on screen (go-code's SVG preview kept the
// previous file's drawing after a tab switch).
func TestContentSwapSameBoxRepaints(t *testing.T) {
	dir := t.TempDir()
	svgDoc := func(fill string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="` + fill + `"/></svg>`
	}
	writeFile := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	solid := func(c color.RGBA) *image.RGBA {
		m := image.NewRGBA(image.Rect(0, 0, 10, 10))
		for i := 0; i < len(m.Pix); i += 4 {
			m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		return m
	}
	writePNG := func(name string, c color.RGBA) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, solid(c))
		f.Close()
		return p
	}
	parse := func(fill string) *svg.Document {
		d, err := svg.ParseBytes([]byte(svgDoc(fill)))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	redSVG, blueSVG := writeFile("r.svg", svgDoc("#ff0000")), writeFile("b.svg", svgDoc("#0000ff"))
	redPNG, bluePNG := writePNG("r.png", red), writePNG("b.png", blue)
	redImg, blueImg := solid(red), solid(blue)
	redDoc, blueDoc := parse("#ff0000"), parse("#0000ff")
	drawFill := func(c qui.Color) func(cv qui.Canvas, b qui.Rect) {
		return func(cv qui.Canvas, b qui.Rect) { cv.FillRect(b, c) }
	}

	cases := []struct {
		name  string
		tag   string
		setup func(e *El)
		swap  func(e *El)
	}{
		{"icon", "img", func(e *El) { e.SetIcon(redDoc) }, func(e *El) { e.SetIcon(blueDoc) }},
		{"icon untinted", "img", func(e *El) { e.SetIconUntinted(redDoc) }, func(e *El) { e.SetIconUntinted(blueDoc) }},
		{"img data", "img", func(e *El) { e.SetImage(redImg) }, func(e *El) { e.SetImage(blueImg) }},
		{"img src svg", "img", func(e *El) { e.SetAttr("src", redSVG) }, func(e *El) { e.SetAttr("src", blueSVG) }},
		{"img src png", "img", func(e *El) { e.SetAttr("src", redPNG) }, func(e *El) { e.SetAttr("src", bluePNG) }},
		{"canvas draw", "canvas", func(e *El) { e.SetCanvasDraw(drawFill(qui.Color{R: 1, A: 1})) }, func(e *El) { e.SetCanvasDraw(drawFill(qui.Color{B: 1, A: 1})) }},
		{"canvas widget", "canvas", func(e *El) { e.SetCanvas(widgets.NewBox(qui.FlowLayout{})) }, func(e *El) { e.SetCanvas(widgets.NewBox(qui.FlowLayout{})) }},
		{"hosted widget", "div", func(e *El) { e.SetHostedWidget(widgets.NewBox(qui.FlowLayout{})) }, func(e *El) { e.SetHostedWidget(widgets.NewBox(qui.FlowLayout{})) }},
		{"text", "div", func(e *El) { e.SetTextContent("ab") }, func(e *El) { e.SetTextContent("cd") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := NewStyleEngine(`img, canvas, div.x { display: block; width: 40px; height: 40px }`)
			root := eng.NewEl("div")
			el := eng.NewEl(tc.tag)
			el.SetClass("x")
			root.InsertElementChild(el, nil)
			tc.setup(el)
			eng.SetRoot(root)
			win := qui.NewTestWindow(qui.Size{W: 200, H: 100})
			win.SetRoot(root)
			eng.Restyle()
			root.Layout(qui.Rect{W: 200, H: 100})
			root.ClearLayoutDirty()
			win.ClearDirtyRegion()

			tc.swap(el) // markDirty → inline restyle in test mode
			if root.IsLayoutDirty() {
				root.Layout(qui.Rect{W: 200, H: 100})
			}
			d, b := win.DirtyRegion(), el.Bounds()
			if tc.tag == "div" && tc.name == "text" {
				// Text damages its line box, not the whole 40px element.
				b.H = min(b.H, 16)
			}
			if d.IsEmpty() || d.X > b.X || d.Y > b.Y || d.X+d.W < b.X+b.W || d.Y+d.H < b.Y+b.H {
				t.Errorf("dirty region after swap = %+v, want it to cover the element %+v", d, b)
			}
		})
	}
}
