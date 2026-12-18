package htmlcss

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// TestBlendModes (audit 05 M52): mix-blend-mode blends the element's
// group with what is behind it; background-blend-mode blends each layer
// with the layers and color below.
func TestBlendModes(t *testing.T) {
	res := RenderDoc(`<body><div id="bg"><div id="m"></div></div><div id="l"></div></body>`,
		`body{margin:0}#bg{background:#fff;width:40px;height:40px}
		#m{width:20px;height:20px;background:rgb(255,0,0);mix-blend-mode:difference}
		#l{width:40px;height:40px;background:linear-gradient(rgb(0,255,0),rgb(0,255,0)) rgb(255,0,255);background-blend-mode:multiply}`,
		Options{})
	res.Root.Layout(qui.Rect{W: 60, H: 100})
	img := image.NewRGBA(image.Rect(0, 0, 60, 100))
	res.Root.Draw(qui.NewImageCanvas(img))
	// white − red = cyan.
	if p := img.RGBAAt(10, 10); p.R > 10 || p.G < 245 || p.B < 245 {
		t.Errorf("difference: got %v, want cyan", p)
	}
	// Outside the blended box the backdrop is untouched.
	if p := img.RGBAAt(30, 30); p.R < 245 || p.G < 245 || p.B < 245 {
		t.Errorf("backdrop: got %v, want white", p)
	}
	// green × magenta = black.
	if p := img.RGBAAt(20, 60); p.R > 10 || p.G > 10 || p.B > 10 || p.A < 245 {
		t.Errorf("background multiply: got %v, want black", p)
	}
}
