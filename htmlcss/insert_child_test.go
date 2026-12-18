package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// TestInsertRemoveElementChild: the incremental child APIs keep the
// element and node lists in step, and :has() anchors restyle as a full
// pass would (P5.3).
func TestInsertRemoveElementChild(t *testing.T) {
	eng := NewStyleEngine(`main { color: #808080 } main:has(span + span) .s { color: #008000 } main:has(b) { background: #ff0000 }`)
	root := eng.NewEl("main")
	subject := eng.NewEl("div")
	subject.SetClass("s")
	root.SetElementChildren([]qui.Widget{subject})
	eng.SetRoot(root)
	win := qui.NewTestWindow(qui.Size{W: 200, H: 200})
	win.SetRoot(root)
	eng.FlushPendingStyles()

	a, b := eng.NewEl("span"), eng.NewEl("span")
	root.InsertElementChild(a, nil)
	root.InsertElementChild(b, a) // before a: span + span
	eng.FlushPendingStyles()
	order := func() string {
		s := ""
		for i := 0; i < root.KidCount(); i++ {
			s += root.KidAt(i).(*El).tag + " "
		}
		for _, n := range root.node.Children {
			s += n.Tag + " "
		}
		return s
	}
	if got := order(); got != "div span span div span span " {
		t.Fatalf("child order %q", got)
	}
	if root.KidIndex(subject) != 0 || root.KidIndex(a) != 2 {
		t.Errorf("KidIndex: subject %d, a %d", root.KidIndex(subject), root.KidIndex(a))
	}
	if c := subject.lastCS.Color; c.G < 0.4 || c.R > 0.1 {
		t.Errorf("span + span not seen after inserts: %v", c)
	}
	bold := eng.NewEl("b")
	root.InsertElementChild(bold, nil)
	eng.FlushPendingStyles()
	if bg := root.lastCS.Background; bg.R < 0.9 {
		t.Errorf("main:has(b) after append: %v", bg)
	}
	root.RemoveElementChild(bold)
	root.RemoveElementChild(b)
	eng.FlushPendingStyles()
	if bg := root.lastCS.Background; bg.A > 0 {
		t.Errorf("main:has(b) after removal: %v", bg)
	}
	if c := subject.lastCS.Color; c.G > 0.45 && c.R < 0.1 {
		t.Errorf("span + span still matching after removal: %v", c)
	}
	inc := subject.lastCS.Color
	eng.Restyle()
	if subject.lastCS.Color != inc {
		t.Errorf("incremental %v differs from full %v", inc, subject.lastCS.Color)
	}
}
