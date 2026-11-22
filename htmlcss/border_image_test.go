package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// TestBorderImageGradient (audit 05 M55): a gradient border-image is
// sliced into the border area and replaces the border style; the middle
// paints only with `fill`.
func TestBorderImageGradient(t *testing.T) {
	for _, c := range []struct {
		css  string
		fill bool
	}{
		{`#b{border:10px solid #00f;border-image:linear-gradient(#f00,#f00) 10}`, false},
		{`#b{border:10px solid #00f;border-image:linear-gradient(#f00,#f00) 10 fill}`, true},
		{`#b{border:10px solid #00f;border-image-source:linear-gradient(#f00,#f00);border-image-slice:30%;border-image-repeat:round}`, false},
	} {
		res := RenderDoc(`<body><div id="b"></div></body>`, `body{margin:0}#b{width:40px;height:40px}`+c.css, Options{})
		res.Root.Layout(qui.Rect{W: 100, H: 100})
		img := image.NewRGBA(image.Rect(0, 0, 100, 100))
		res.Root.Draw(qui.NewImageCanvas(img))
		for _, pt := range [][2]int{{5, 5}, {30, 3}, {3, 30}, {55, 30}, {30, 55}} {
			if p := img.RGBAAt(pt[0], pt[1]); p.R < 200 || p.B > 50 {
				t.Errorf("%s: border at %v = %v, want red", c.css, pt, p)
			}
		}
		mid := img.RGBAAt(30, 30)
		if c.fill && mid.R < 200 {
			t.Errorf("%s: middle = %v, want red (fill)", c.css, mid)
		}
		if !c.fill && mid.A != 0 {
			t.Errorf("%s: middle = %v, want empty", c.css, mid)
		}
	}
}
