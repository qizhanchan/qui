package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// A class change that turns an element into display:contents (and back)
// re-flattens its box parent's children in a scoped restyle: the parent's
// own style is unchanged, so the walk alone would keep laying out the old
// box.
func TestScopedRestyleDisplayContentsToggle(t *testing.T) {
	base := `section { display: flex; flex-direction: row } p { width: 50px; height: 10px; margin: 0 } .c { display: contents }`
	eng, _, s1, _, p1, p2, _, _ := scopedFixture(t, base)
	wrap := eng.NewEl("div")
	s1.SetElementChildren([]qui.Widget{wrap})
	wrap.SetElementChildren([]qui.Widget{p1, p2})
	eng.FlushPendingStyles()
	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	win.SetRoot(eng.root)
	win.LayoutForTest()
	stacked := func() bool { return p2.Bounds().X == p1.Bounds().X && p2.Bounds().Y > p1.Bounds().Y }
	if !stacked() {
		t.Fatalf("block wrapper: p1=%v p2=%v, want stacked", p1.Bounds(), p2.Bounds())
	}

	full := eng.stats.FullRestyles
	wrap.SetClass("c")
	eng.FlushPendingStyles()
	win.LayoutForTest()
	if p2.Bounds().X-p1.Bounds().X < 49 {
		t.Errorf("display:contents wrapper: p1=%v p2=%v, want side by side in the flex section", p1.Bounds(), p2.Bounds())
	}
	wrap.SetClass("")
	eng.FlushPendingStyles()
	win.LayoutForTest()
	if !stacked() {
		t.Errorf("block again: p1=%v p2=%v, want stacked", p1.Bounds(), p2.Bounds())
	}
	if eng.stats.FullRestyles != full {
		t.Error("the class toggles restyled the whole document")
	}
}
