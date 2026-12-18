package vraster

import (
	"image"
	"math"
	"testing"
)

func coverageSum(cov *Coverage) float64 {
	var s float64
	cov.ForEachRow(func(x0, y, n int, cv []uint8) {
		if cv == nil {
			s += float64(n)
			return
		}
		for _, v := range cv {
			s += float64(v) / 255
		}
	})
	return s
}

func rectPath(x0, y0, x1, y1 float64) *Path {
	p := &Path{}
	p.MoveTo(x0, y0)
	p.LineTo(x1, y0)
	p.LineTo(x1, y1)
	p.LineTo(x0, y1)
	p.Close()
	return p
}

func TestFillAreas(t *testing.T) {
	clip := image.Rect(0, 0, 100, 100)
	var z Rasterizer
	var cov Coverage
	cases := []struct {
		name string
		path *Path
		rule FillRule
		want float64
	}{
		{"rect", rectPath(10.5, 10.25, 20.75, 30), NonZero, 10.25 * 19.75},
		{"clipped", rectPath(-10, -10, 50, 150), NonZero, 50 * 100},
		{"past right", rectPath(90.5, 0, 140, 10), NonZero, 9.5 * 10},
	}
	circle := &Path{}
	const k = 0.5522847498
	cx, cy, r := 50.3, 50.7, 30.0
	circle.MoveTo(cx+r, cy)
	circle.CubicTo(cx+r, cy+k*r, cx+k*r, cy+r, cx, cy+r)
	circle.CubicTo(cx-k*r, cy+r, cx-r, cy+k*r, cx-r, cy)
	circle.CubicTo(cx-r, cy-k*r, cx-k*r, cy-r, cx, cy-r)
	circle.CubicTo(cx+k*r, cy-r, cx+r, cy-k*r, cx+r, cy)
	circle.Close()
	cases = append(cases, struct {
		name string
		path *Path
		rule FillRule
		want float64
	}{"circle", circle, NonZero, math.Pi * r * r})
	nested := rectPath(10, 10, 60, 60)
	nested.AppendPath(rectPath(20, 20, 40, 40))
	cases = append(cases, struct {
		name string
		path *Path
		rule FillRule
		want float64
	}{"nested nonzero", nested, NonZero, 2500}, struct {
		name string
		path *Path
		rule FillRule
		want float64
	}{"nested evenodd", nested, EvenOdd, 2500 - 400})
	for _, c := range cases {
		z.Fill(&cov, c.path, Identity, c.rule, clip, true)
		got := coverageSum(&cov)
		if math.Abs(got-c.want) > c.want*0.004+1 { // curves lose ~⅔·tol along their length
			t.Errorf("%s: area %.2f, want %.2f", c.name, got, c.want)
		}
	}
}

func TestContextSolidFill(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	c := NewContext(img)
	defer c.Release()
	p := Solid(Color{R: 1, A: 1})
	c.FillPath(rectPath(5, 5, 15, 15), Identity, NonZero, &p, true)
	if got := img.RGBAAt(10, 10); got.R != 255 || got.A != 255 {
		t.Fatalf("inside = %v", got)
	}
	if got := img.RGBAAt(2, 2); got.A != 0 {
		t.Fatalf("outside = %v", got)
	}
	// layer at half opacity
	c.PushLayer(LayerOpts{Bounds: img.Bounds(), Opacity: 0.5})
	q := Solid(Color{B: 1, A: 1})
	c.FillPath(rectPath(0, 0, 4, 4), Identity, NonZero, &q, true)
	c.PopLayer()
	if got := img.RGBAAt(1, 1); got.B < 126 || got.B > 129 || got.A < 126 || got.A > 129 {
		t.Fatalf("half layer = %v", got)
	}
}
