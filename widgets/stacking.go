package widgets

import (
	"sort"

	. "github.com/qizhanchan/qui"
)

// CSS stacking (CSS 2.1 Appendix E, simplified): within a stacking
// context, positioned descendants paint after the in-flow content in
// z-index order (negative ones before it), whatever their depth in the
// tree. A Box marked Positioned is skipped where its parent paints its
// children; the nearest stacking root above it paints it as a layer.
//
// A stacking root is a Box that forms a stacking context, clips its
// children (an overflow: hidden box keeps its positioned descendants inside
// its clip), or whose parent is not a Box (the top of an htmlcss tree, the
// content of a scroll view, an atom inside an inline run) — every
// positioned Box is reached by exactly one root.

// stackOrdered is a box whose children's paint order for stacking differs
// from ChildList (htmlcss moves out-of-flow children behind its inline
// runs): StackChildren lists them in document order.
type stackOrdered interface {
	StackChildren() []Widget
}

// stackBox is implemented by Box and everything embedding it.
type stackBox interface {
	stackBox() *Box
}

func (b *Box) stackBox() *Box { return b }

func asStackBox(w Widget) *Box {
	if sb, ok := w.(stackBox); ok {
		return sb.stackBox()
	}
	return nil
}

// isPositionedBox reports a positioned Box child: its stacking root paints
// it, not its parent.
func isPositionedBox(w Widget) bool {
	b := asStackBox(w)
	return b != nil && b.Positioned
}

// stackRoot reports whether b paints (and hit-tests) the positioned
// descendants it reaches.
func (b *Box) stackRoot() bool {
	if b.StackingContext || b.ClipChildren || b.ChildMatrix != nil {
		return true
	}
	p := b.Parent()
	return p == nil || asStackBox(p) == nil
}

// stackLayers lists the positioned descendants b paints as layers, sorted
// by z-index (stable: tree order within one z-index). It descends through
// Boxes that are not stacking roots themselves; a positioned box that is
// not a stacking context (z-index: auto) is a layer, and its own positioned
// descendants join the same list.
func (b *Box) stackLayers() []Widget {
	// A fixed box escapes the overflow clip of an ancestor that is not
	// its containing block (css-overflow-3 §2: clipping applies to the
	// descendants whose containing block chain passes through the box): a
	// clipping box that is not a stacking context leaves its fixed
	// descendants to the stacking root above it, which collects them
	// through it.
	const (
		all = iota
		fixedOnly
		notFixed
	)
	var out []Widget
	var walk func(n *Box, mode int)
	walk = func(n *Box, mode int) {
		kids := n.ChildList()
		if so, ok := n.Self().(stackOrdered); ok {
			kids = so.StackChildren()
		}
		for _, c := range kids {
			cb := asStackBox(c)
			if cb == nil || boxChildHidden(c) {
				continue
			}
			fixed := ViewportPositioningOf(c) == ViewportFixed
			if cb.Positioned && (mode == all || mode == fixedOnly && fixed || mode == notFixed && !fixed) {
				out = append(out, c)
			}
			if cb.StackingContext {
				continue
			}
			switch {
			case !cb.ClipChildren:
				walk(cb, mode)
			case mode != notFixed:
				walk(cb, fixedOnly) // its other layers are its own
			}
		}
	}
	mode := all
	if b.fixedEscapes() {
		mode = notFixed
	}
	walk(b, mode)
	if len(out) > 1 {
		sort.SliceStable(out, func(i, j int) bool { return zIndexOf(out[i]) < zIndexOf(out[j]) })
	}
	return out
}

// fixedEscapes reports a clipping box whose fixed descendants a stacking
// root above it paints (see stackLayers).
func (b *Box) fixedEscapes() bool {
	if !b.ClipChildren || b.StackingContext {
		return false
	}
	p := b.Parent()
	return p != nil && asStackBox(p) != nil
}

func zIndexOf(w Widget) int {
	if z, ok := w.(ZIndexed); ok {
		return z.ZIndex()
	}
	return 0
}

// isWidgetHiddenForHit reports a box that takes no pointer input at all.
func isWidgetHiddenForHit(b *Box) bool {
	self := b.Self()
	if self == nil {
		self = b
	}
	return boxChildHidden(self)
}
