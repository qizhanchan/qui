package qui

import (
	"fmt"
	"os"
	"reflect"
	"testing"
)

// BaseWidget.rare() hands out a shared zero value to every widget that set
// none of the rare fields: whatever the tests ran, it must still be zero.
func TestMain(m *testing.M) {
	code := m.Run()
	if !reflect.DeepEqual(zeroWidgetRare, widgetRare{}) {
		fmt.Fprintln(os.Stderr, "FAIL: zeroWidgetRare was written through BaseWidget.rare() (widget_rare.go)")
		code = 1
	}
	os.Exit(code)
}

// Setting a rare field to what it already is — a stylesheet's reset —
// allocates nothing; setting it to something else does, for that widget.
func TestRareFieldsAllocateOnFirstRealWrite(t *testing.T) {
	b := NewBaseWidget()
	b.SetTooltip("")
	b.SetID("")
	b.SetAccessibleName("")
	b.SetMinSize(0, 0)
	b.SetMaxSize(0, 0)
	b.SetPreferredSize(0, 0)
	b.SetGridItem(GridItem{})
	b.SetAbsolutePosition(AbsolutePosition{})
	if b.rarep != nil {
		t.Fatal("zero-valued setters allocated the rare struct")
	}
	if b.ID() != "" || b.MinSize() != (Size{}) || b.GridItemValue() != (GridItem{}) {
		t.Fatal("rare fields of a fresh widget do not read as zero")
	}
	b.SetID("x")
	b.SetMinSize(10, 20)
	if b.rarep == nil || b.ID() != "x" || b.MinSize() != (Size{W: 10, H: 20}) {
		t.Fatalf("rare fields did not keep what was set: id %q min %v", b.ID(), b.MinSize())
	}
	other := NewBaseWidget()
	if other.ID() != "" || other.MinSize() != (Size{}) {
		t.Fatal("one widget's rare fields leaked into another's")
	}
}
