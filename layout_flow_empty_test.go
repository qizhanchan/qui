package qui

import "testing"

// edgeMargin asks whether a block is empty (its margins collapse through
// it). flowSurelyHasContent answers from structure where it can — a child
// with vertical padding or border, at any depth — and leaves boxes with a
// set height, or nothing to go on, to a measurement.
func TestFlowSurelyHasContent(t *testing.T) {
	box := func(l Layout, kids ...Widget) *Container {
		c := NewContainer(l, kids...)
		c.Style().Padding = Insets{} // the theme pads plain containers
		return c
	}
	padded := box(FlowLayout{})
	padded.Style().Padding = Insets{Top: 4}
	deep := box(FlowLayout{}, box(FlowLayout{}, box(FlowLayout{}, padded)))
	if !flowSurelyHasContent(deep, 0) {
		t.Fatal("a padded block three levels down is content")
	}
	empty := box(FlowLayout{}, box(FlowLayout{}))
	if flowSurelyHasContent(empty, 0) {
		t.Fatal("nested empty blocks are not known to have content")
	}
	clipped := box(FlowLayout{}, padded)
	clipped.Style().HeightSet = true // height: 0 holds the content to nothing
	if flowSurelyHasContent(clipped, 0) {
		t.Fatal("a box with a set height is left to measurement")
	}
	flex := box(FlexLayout{}, box(FlowLayout{}, padded))
	if !flowSurelyHasContent(box(FlowLayout{}, flex), 0) {
		t.Fatal("a flex container's items count")
	}
}
