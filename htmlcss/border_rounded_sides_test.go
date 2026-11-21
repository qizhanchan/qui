package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// TestRoundedPerSideBorders (audit 05 H04): per-side borders follow the
// rounded corners the background is clipped to, instead of squaring them.
func TestRoundedPerSideBorders(t *testing.T) {
	for _, css := range []string{
		`#b{border:6px solid #c00;border-top:0;border-radius:20px}`,
		`#b{border:6px solid #c00;border-left-color:#00c;border-top:0;border-radius:20px}`,
		`#b{border:6px solid #c00;border-top:0;border-radius:20%/40%}`,
	} {
		res := RenderDoc(`<body><div id="b"></div></body>`, `body{margin:0}#b{width:88px;height:48px;background:#0c0}`+css, Options{})
		res.Root.Layout(qui.Rect{W: 120, H: 80})
		img := image.NewRGBA(image.Rect(0, 0, 120, 80))
		res.Root.Draw(qui.NewImageCanvas(img))
		// The box is 100×54 (no top border). Its bottom-left corner pixel
		// lies outside the curve; the border runs along the curve.
		if p := img.RGBAAt(0, 53); p.A != 0 {
			t.Errorf("%s: square corner painted at (0,53): %v", css, p)
		}
		if p := img.RGBAAt(2, 30); p.A < 200 || p.G > 100 {
			t.Errorf("%s: left border missing at (2,30): %v", css, p)
		}
		if p := img.RGBAAt(50, 51); p.R < 150 || p.G > 100 {
			t.Errorf("%s: bottom border missing at (50,51): %v", css, p)
		}
		if p := img.RGBAAt(50, 25); p.G < 150 {
			t.Errorf("%s: background missing at (50,25): %v", css, p)
		}
	}
}

// TestRoundedDashedBorder (audit 05 L17): a dashed or dotted border keeps
// its rounded corners: the corner pixel stays unpainted, the curve carries
// dashes, and the straight edges have gaps.
func TestRoundedDashedBorder(t *testing.T) {
	for _, css := range []string{
		`#b{border:4px dashed #c00;border-radius:24px}`,
		`#b{border:4px dotted #c00;border-radius:24px}`,
		`#b{border:4px dashed #c00;border-left-width:4px;border-radius:24px}`,
	} {
		res := RenderDoc(`<body><div id="b"></div></body>`, `body{margin:0}#b{width:112px;height:72px}`+css, Options{})
		res.Root.Layout(qui.Rect{W: 140, H: 100})
		img := image.NewRGBA(image.Rect(0, 0, 140, 100))
		res.Root.Draw(qui.NewImageCanvas(img))
		if p := img.RGBAAt(0, 0); p.A != 0 {
			t.Errorf("%s: square corner painted at (0,0): %v", css, p)
		}
		painted, gaps := 0, 0
		for x := 30; x < 90; x++ {
			if img.RGBAAt(x, 2).A > 128 {
				painted++
			} else {
				gaps++
			}
		}
		if painted == 0 || gaps == 0 {
			t.Errorf("%s: top edge painted %d, gaps %d; want both", css, painted, gaps)
		}
		curve := 0
		for d := 0; d < 12; d++ { // along the top-left corner's arc band
			if img.RGBAAt(5+d, 12-d).A > 0 || img.RGBAAt(4+d, 13-d).A > 0 {
				curve++
			}
		}
		if curve == 0 {
			t.Errorf("%s: nothing painted along the rounded corner", css)
		}
	}
}
