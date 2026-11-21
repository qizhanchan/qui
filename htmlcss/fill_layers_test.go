package htmlcss

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/qizhanchan/qui"
)

// solidPNG is a w×h data: URI image of one color.
func solidPNG(t *testing.T, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func renderBox(t *testing.T, css string, w, h int) *image.RGBA {
	t.Helper()
	res := RenderDoc(`<body><div id="b"></div></body>`, `body{margin:0}`+css, Options{})
	res.Root.Layout(qui.Rect{W: float32(w), H: float32(h)})
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	res.Root.Draw(qui.NewImageCanvas(img))
	return img
}

// TestBackgroundLayers (audit 05 H11, M40, M41): every layer of a mixed
// url() + gradient background paints with its own size, position,
// repeat and clip; the color fills the bottom layer's clip.
func TestBackgroundLayers(t *testing.T) {
	red := solidPNG(t, 10, 10, color.RGBA{R: 255, A: 255})
	type probe struct {
		x, y    int
		r, g, b uint8
		a       uint8
	}
	cases := []struct {
		name   string
		css    string
		probes []probe
	}{
		{"url over gradient", `#b{width:100px;height:40px;background:url(` + red + `) no-repeat 10px 10px, linear-gradient(#00f,#00f)}`,
			[]probe{{15, 15, 255, 0, 0, 255}, {50, 20, 0, 0, 255, 255}, {5, 5, 0, 0, 255, 255}}},
		{"per-layer size and position", `#b{width:100px;height:40px;background-image:linear-gradient(#0f0,#0f0),url(` + red + `);background-size:20px 20px,auto;background-position:right bottom,0 0;background-repeat:no-repeat,repeat-x}`,
			[]probe{{90, 30, 0, 255, 0, 255}, {50, 5, 255, 0, 0, 255}, {50, 25, 0, 0, 0, 0}}},
		{"color clipped to padding box", `#b{width:60px;height:30px;border:10px solid transparent;padding:5px;background:#0f0 padding-box}`,
			[]probe{{5, 5, 0, 0, 0, 0}, {12, 12, 0, 255, 0, 255}}},
		{"color clipped to content box", `#b{width:60px;height:30px;border:10px solid transparent;padding:5px;background-color:#0f0;background-clip:content-box}`,
			[]probe{{12, 12, 0, 0, 0, 0}, {20, 20, 0, 255, 0, 255}}},
		// space: 3 tiles of 10px in 35px leave 2 gaps of 2.5px.
		{"space", `#b{width:35px;height:10px;background:url(` + red + `) space}`,
			[]probe{{2, 5, 255, 0, 0, 255}, {11, 5, 0, 0, 0, 0}, {14, 5, 255, 0, 0, 255}, {33, 5, 255, 0, 0, 255}}},
		// round: 10px tiles in 25px round to 2 tiles of 12.5px.
		{"round", `#b{width:25px;height:10px;background:url(` + red + `) round;background-size:10px 10px}`,
			[]probe{{1, 5, 255, 0, 0, 255}, {24, 5, 255, 0, 0, 255}}},
	}
	for _, c := range cases {
		img := renderBox(t, c.css, 140, 70)
		for _, p := range c.probes {
			got := img.RGBAAt(p.x, p.y)
			if absDiff(got.R, p.r) > 8 || absDiff(got.G, p.g) > 8 || absDiff(got.B, p.b) > 8 || absDiff(got.A, p.a) > 8 {
				t.Errorf("%s: (%d,%d) = %v, want %v", c.name, p.x, p.y, got, color.RGBA{p.r, p.g, p.b, p.a})
			}
		}
	}
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// TestRadialGradientGeometry (audit 05 H05): shape, size and position.
func TestRadialGradientGeometry(t *testing.T) {
	b := qui.Rect{W: 200, H: 100}
	cases := []struct {
		v      string
		rx, ry float32
		cx, cy float32
	}{
		{"radial-gradient(red, blue)", 141.42, 70.71, 100, 50},                       // ellipse farthest-corner
		{"radial-gradient(circle, red, blue)", 111.80, 111.80, 100, 50},              // circle farthest-corner
		{"radial-gradient(circle closest-side, red, blue)", 50, 50, 100, 50},         //
		{"radial-gradient(ellipse farthest-side at 20% 30%, red, blue)", 160, 70, 40, 30},
		{"radial-gradient(40px, red, blue)", 40, 40, 100, 50},
		{"radial-gradient(50% 25%, red, blue)", 100, 25, 100, 50},
		{"radial-gradient(circle closest-corner at 10px 20px, red, blue)", 22.36, 22.36, 10, 20},
	}
	for _, c := range cases {
		g, ok := parseGradient(c.v)
		if !ok {
			t.Errorf("%s: not parsed", c.v)
			continue
		}
		cx, cy := b.W/2, b.H/2
		if g.hasCenter {
			cx, cy = g.centerX.resolve(b.W), g.centerY.resolve(b.H)
		}
		rx, ry := g.radialSize(b, cx, cy)
		if absf(rx-c.rx) > 0.05 || absf(ry-c.ry) > 0.05 || absf(cx-c.cx) > 0.01 || absf(cy-c.cy) > 0.01 {
			t.Errorf("%s: center (%v,%v) radii (%v,%v), want (%v,%v) (%v,%v)", c.v, cx, cy, rx, ry, c.cx, c.cy, c.rx, c.ry)
		}
	}
	for _, bad := range []string{"radial-gradient(circle 10px 20px, red, blue)", "radial-gradient(10%, red, blue)", "radial-gradient(ellipse 10px, red, blue)"} {
		if _, ok := parseGradient(bad); ok {
			t.Errorf("%s: should be invalid", bad)
		}
	}
}

// TestLinearGradientMagicCorners (audit 05 M43): toward a corner, the
// other two corners share the 50% color whatever the aspect ratio.
func TestLinearGradientMagicCorners(t *testing.T) {
	g, _ := parseGradient("linear-gradient(to top right, #000, #fff)")
	b := qui.Rect{W: 300, H: 60}
	s := g.shaderFor(b)
	tl, br := s.ColorAt(0.01, 0.01), s.ColorAt(299.99, 59.99)
	if absf(tl.R-br.R) > 0.01 || absf(tl.R-0.5) > 0.03 {
		t.Errorf("top-left %v and bottom-right %v should both be the 50%% color", tl, br)
	}
}
