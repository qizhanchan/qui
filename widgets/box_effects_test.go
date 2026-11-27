package widgets

import (
	"image"
	"testing"

	. "github.com/qizhanchan/qui"
)

func whiteCanvas(w, h int) (*image.RGBA, Canvas) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	return img, NewImageCanvas(img)
}

func TestTransparentBorderArrowHasDiagonalJoins(t *testing.T) {
	img, canvas := whiteCanvas(30, 30)
	style := Style{BorderStyle: BorderSolid, BorderWidths: Insets{Top: 10, Bottom: 10, Left: 10}, BorderColors: SideColors{Left: Color{R: 1, A: 1}}}
	paintPerSideBorders(canvas, Rect{X: 5, Y: 5, W: 10, H: 20}, &style)
	if p := img.RGBAAt(12, 6); p.G != 255 {
		t.Errorf("transparent corner painted as a rectangle: %v", p)
	}
	if p := img.RGBAAt(7, 15); p.R < 240 || p.G > 20 {
		t.Errorf("arrow body missing: %v", p)
	}
}

func TestBoxClipPathClipsPaintAndHits(t *testing.T) {
	box := NewBox(nil)
	box.Style().Background = Color{B: 1, A: 1}
	box.Layout(Rect{W: 40, H: 40})
	box.ClipPath = func(b Rect) *Path { return NewPath().AddOval(b) }
	if hit := box.HitTest(Point{X: 1, Y: 1}); hit != nil {
		t.Errorf("corner outside the clip hit %v", hit)
	}
	if hit := box.HitTest(Point{X: 20, Y: 20}); hit != box {
		t.Errorf("center hit %v, want box", hit)
	}
	img, c := whiteCanvas(40, 40)
	box.Draw(c)
	if p := img.RGBAAt(1, 1); p.B != 255 || p.R != 255 {
		t.Errorf("clipped corner = %v, want white", p)
	}
	if p := img.RGBAAt(20, 20); p.R != 0 || p.B != 255 {
		t.Errorf("center = %v, want blue", p)
	}
}

func TestBoxMaskKeepsCoverageOnly(t *testing.T) {
	box := NewBox(nil)
	box.Style().Background = Color{R: 1, A: 1}
	box.Layout(Rect{W: 40, H: 20})
	box.Mask = func(c Canvas, b Rect) { c.FillRect(Rect{X: b.X, Y: b.Y, W: b.W / 2, H: b.H}, Color{A: 1}) }
	img, c := whiteCanvas(40, 20)
	box.Draw(c)
	if p := img.RGBAAt(5, 10); p.G != 0 {
		t.Errorf("masked-in = %v, want red", p)
	}
	if p := img.RGBAAt(35, 10); p.G != 255 {
		t.Errorf("masked-out = %v, want white", p)
	}
}

func TestLabelTextShadowPaints(t *testing.T) {
	l := NewLabel("WWWW")
	l.Style().Foreground = Color{R: 1, G: 1, B: 1, A: 1}
	l.Style().Font.Size = 30
	l.TextShadows = []ShadowStyle{{X: 3, Y: 3, Color: Color{R: 1, A: 1}}}
	l.Layout(Rect{W: 120, H: 50})
	img, c := whiteCanvas(160, 60)
	l.Draw(c)
	red := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 200 && img.Pix[i+1] < 80 {
			red++
		}
	}
	if red == 0 {
		t.Error("text-shadow painted no red pixels")
	}
	if pb := l.PaintBounds(); pb.W <= 120 {
		t.Errorf("PaintBounds %v should cover the shadow offset", pb)
	}
}

// An outset box-shadow follows percentage corner radii: a 1px spread ring
// around a `border-radius: 50%` avatar stays a circle, not a square.
func TestBoxShadowFollowsPercentRadii(t *testing.T) {
	box := NewBox(nil)
	box.Style().Background = Color{G: 1, A: 1}
	box.Style().Shadow = ShadowStyle{Spread: 2, Color: Color{R: 1, A: 1}}
	box.BorderPath = func(b Rect, inset float32) *Path {
		return NewPath().AddOval(b.Inset(Insets{Top: inset, Right: inset, Bottom: inset, Left: inset}))
	}
	box.BorderRadii = func(b Rect) (x, y [4]float32) {
		r := b.W / 2
		return [4]float32{r, r, r, r}, [4]float32{r, r, r, r}
	}
	box.Layout(Rect{X: 10, Y: 10, W: 40, H: 40})
	img, c := whiteCanvas(60, 60)
	box.Draw(c)
	if p := img.RGBAAt(9, 9); p.G != 255 || p.B != 255 {
		t.Errorf("corner outside the ring = %v, want white", p)
	}
	if p := img.RGBAAt(30, 9); p.R < 200 || p.G > 60 {
		t.Errorf("ring above the top edge = %v, want red", p)
	}
}
