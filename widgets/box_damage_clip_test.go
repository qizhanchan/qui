package widgets

import (
	"testing"

	. "github.com/qizhanchan/qui"
)

// Damage from inside an overflow: hidden box is cut to the box (Blink maps
// visual rects through ancestor overflow clips); geometry is not.
func TestBoxClipsChildDamage(t *testing.T) {
	strip := NewBox(AbsoluteLayout{})
	clip := NewBox(AbsoluteLayout{}, strip)
	clip.ClipChildren = true
	root := NewBox(AbsoluteLayout{}, clip)
	w := NewTestWindow(Size{W: 400, H: 300})
	w.SetRoot(root)
	root.BaseWidget.Layout(Rect{W: 400, H: 300})
	clip.BaseWidget.Layout(Rect{X: 10, Y: 10, W: 20, H: 20})
	strip.BaseWidget.Layout(Rect{X: -200, Y: 10, W: 1000, H: 20})

	if got, want := DamageBoundsInWindow(strip), (Rect{X: 10, Y: 10, W: 20, H: 20}); got != want {
		t.Errorf("damage %v, want the clip %v", got, want)
	}
	if got := RectInWindow(strip, strip.Bounds()); got.W < 390 {
		t.Errorf("geometry %v was cut by the damage clip", got)
	}
	clip.ClipChildren = false
	if got := DamageBoundsInWindow(strip); got.W < 390 {
		t.Errorf("unclipped box cut the damage to %v", got)
	}
}
