package widgets

import (
	"image"
	"math"
	"testing"

	. "github.com/qizhanchan/qui"
)

// rotateY(45deg) under a parent's perspective: a trapezoid, the near
// (left) edge taller than the far one — drawn through the projection,
// not the flattened affine part (which would be a plain, narrower box).
func TestBoxPerspectiveProjectsRotatedChild(t *testing.T) {
	child := NewBox(nil)
	child.Style().Background = Color{G: 1, A: 1}
	parent := NewBox(nil, child)
	parent.Perspective = 300
	parent.Layout(Rect{X: 0, Y: 0, W: 200, H: 200})
	child.Layout(Rect{X: 0, Y: 0, W: 200, H: 200})
	a := math.Pi / 4
	child.Transform = &BoxTransform{SX: 1, SY: 1, Resolve3D: func(w, h float32) Mat4 {
		m := IdentityMat4()
		m[0], m[2], m[8], m[10] = math.Cos(a), -math.Sin(a), math.Sin(a), math.Cos(a)
		return m
	}}
	h, ok := child.projection()
	if !ok {
		t.Fatal("no projection under perspective")
	}
	if inv, ok := h.Invert(); !ok {
		t.Fatal("homography not invertible")
	} else if p, _ := h.Apply(Point{X: 30, Y: 40}); true {
		q, _ := inv.Apply(p)
		if math.Abs(float64(q.X-30)) > 1e-3 || math.Abs(float64(q.Y-40)) > 1e-3 {
			t.Fatalf("inverse maps back to %v", q)
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, 260, 260))
	c := NewImageCanvas(img)
	parent.Draw(c)
	column := func(x int) (top, bottom int) {
		top, bottom = -1, -1
		for y := 0; y < 260; y++ {
			if img.RGBAAt(x, y).G > 200 {
				if top < 0 {
					top = y
				}
				bottom = y
			}
		}
		return
	}
	lt, lb := column(40)
	rt, rb := column(150)
	if lt < 0 || rt < 0 || lb-lt <= rb-rt+10 {
		t.Fatalf("not a trapezoid: left column %d..%d, right column %d..%d", lt, lb, rt, rb)
	}
}
