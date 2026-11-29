package svg

import (
	"image"
	"image/color"
	"testing"

	"github.com/qizhanchan/qui"
)

// The curve a video player draws over its progress bar: full-size
// rectangles cut to a shape by clip-path, the played part by a second
// clip, in a viewBox stretched over the bar (preserveAspectRatio="none").
const clipChart = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 100" preserveAspectRatio="none" width="100%" height="100%">
<defs>
 <clipPath id="curve" clipPathUnits="userSpaceOnUse"><path d="M 0 100 L 1000 100 L 1000 0 Z"/></clipPath>
 <clipPath id="played"><rect x="0" y="0" width="500" height="100"/></clipPath>
</defs>
<g clip-path="url(#curve)">
 <rect x="0" y="0" width="100%" height="100%" fill="#ffffff"/>
 <rect x="0" y="0" width="100%" height="100%" fill="#0000ff" clip-path="url(#played)"/>
</g></svg>`

func TestClipPathAndStretchedViewBox(t *testing.T) {
	doc, err := ParseBytes([]byte(clipChart))
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Aspect.None {
		t.Fatalf("preserveAspectRatio=none was read as %+v", doc.Aspect)
	}
	// Twice as tall as the viewBox's ratio: "meet" would leave the top
	// and bottom quarters empty.
	img := doc.Rasterize(400, 80, qui.Color{}).(*image.RGBA)
	at := func(x, y int) color.RGBA { return img.RGBAAt(x, y) }
	// viewBox (375, 97): under the curve, in the played half — blue.
	if c := at(150, 78); c.A < 250 || c.B < 250 || c.R > 5 {
		t.Fatalf("under the curve, played: %v, want blue (the picture is stretched over the box and the second clip cuts the blue rectangle)", c)
	}
	// viewBox (900, 87): under the curve, not played — white.
	if c := at(360, 70); c.A < 250 || c.R < 250 || c.B < 250 {
		t.Fatalf("under the curve, not played: %v, want white", c)
	}
	// viewBox (100, 12): above the curve — nothing.
	if c := at(40, 10); c.A != 0 {
		t.Fatalf("above the curve: %v, want transparent (the rectangles are clipped to the curve)", c)
	}
	// viewBox (950, 12): under the curve near its top, far outside the
	// middle strip a fitted picture would keep to.
	if c := at(380, 10); c.A < 250 {
		t.Fatalf("under the curve at the top right: %v, want covered", c)
	}
}

func TestClipPathObjectBoundingBox(t *testing.T) {
	doc, err := ParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
<defs><clipPath id="half" clipPathUnits="objectBoundingBox"><rect x="0" y="0" width="0.5" height="1"/></clipPath></defs>
<rect x="20" y="20" width="60" height="60" fill="#ff0000" style="clip-path: url(#half)"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	img := doc.Rasterize(100, 100, qui.Color{}).(*image.RGBA)
	if c := img.RGBAAt(35, 50); c.A < 250 || c.R < 250 {
		t.Fatalf("left half of the box: %v, want red", c)
	}
	if c := img.RGBAAt(65, 50); c.A != 0 {
		t.Fatalf("right half of the box: %v, want clipped away", c)
	}
}

func TestPreserveAspectRatio(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want PreserveAspect
	}{
		{"", PreserveAspect{}},
		{"xMidYMid meet", PreserveAspect{}},
		{"none", PreserveAspect{None: true}},
		{"xMinYMax slice", PreserveAspect{Slice: true, AlignX: -1, AlignY: 1}},
		{"xMaxYMin", PreserveAspect{AlignX: 1, AlignY: -1}},
		{"bogus", PreserveAspect{}},
	} {
		if got := parsePreserveAspect(tc.in); got != tc.want {
			t.Errorf("parsePreserveAspect(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
	// A 100×100 viewBox in a 200×100 image: meet leaves it 100 wide, at
	// the left with xMin; slice makes it 200 wide, its top cut with YMin.
	box := func(aspect string) (minX, maxX, rows int) {
		doc, err := ParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" preserveAspectRatio="` + aspect + `"><rect x="0" y="0" width="100" height="50" fill="#000"/></svg>`))
		if err != nil {
			t.Fatal(err)
		}
		img := doc.Rasterize(200, 100, qui.Color{}).(*image.RGBA)
		minX, maxX = 200, -1
		for y := 0; y < 100; y++ {
			row := false
			for x := 0; x < 200; x++ {
				if img.RGBAAt(x, y).A > 128 {
					minX, maxX, row = min(minX, x), max(maxX, x), true
				}
			}
			if row {
				rows++
			}
		}
		return
	}
	if a, b, rows := box("xMinYMid meet"); a != 0 || b != 99 || rows != 50 {
		t.Errorf("xMinYMid meet: x %d..%d, %d rows; want 0..99, 50", a, b, rows)
	}
	if a, b, rows := box("xMidYMid"); a != 50 || b != 149 || rows != 50 {
		t.Errorf("xMidYMid: x %d..%d, %d rows; want 50..149, 50", a, b, rows)
	}
	if a, b, rows := box("xMidYMin slice"); a != 0 || b != 199 || rows != 100 {
		t.Errorf("xMidYMin slice: x %d..%d, %d rows; want 0..199, 100", a, b, rows)
	}
	if a, b, rows := box("none"); a != 0 || b != 199 || rows != 50 {
		t.Errorf("none: x %d..%d, %d rows; want 0..199, 50", a, b, rows)
	}
}
