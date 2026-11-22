package htmlcss

import (
	"os"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Document painting (RFC 0006 P4.0b): an element that paints as a unit —
// a stacking context, a clip, a positioned or floated box, a writing-mode
// boundary — paints its in-flow descendants by paint phase, as CSS 2.1
// Appendix E (and Blink's BoxFragmentPainter phases) order them, instead
// of letting each descendant draw itself in tree order:
//
//  1. block-level descendants' backgrounds and borders, in tree order;
//  2. floats, each as a unit;
//  3. in-flow content: inline runs (text and atomic inlines), replaced
//     content and controls, and the clipped / boundary blocks that paint
//     as a unit;
//  4. stacking contexts with z-index auto / 0 that are not positioned
//     (opacity, transform, filter…), as units, in tree order;
//  5. outlines.
//
// Positioned descendants are layers the stacking root (widgets.Box) paints
// around this, by z-index. The descendants walked through do not draw
// themselves: their Draw only runs when something paints them alone (a
// scroll tile, an animated layer).

// oldPaint (QUI_OLD_PAINT=1) lets each element draw itself in tree order,
// as before the document painter, to bisect a paint difference.
var oldPaint = os.Getenv("QUI_OLD_PAINT") == "1"

const (
	phaseBlockBg = iota
	phaseFloat
	phaseContent
	phaseStacked
	phaseOutline
)

// paintPhases is the widgets.Box PaintChildren hook of a web element.
func (e *El) paintPhases(canvas qui.Canvas, clip qui.Rect, filter func(qui.Widget) bool) {
	kids := qui.ChildrenInPaintOrder(e.ChildList())
	for phase := phaseBlockBg; phase <= phaseOutline; phase++ {
		paintWalk(canvas, clip, kids, filter, phase)
	}
}

// paintUnit reports an element that paints as a unit through its own Draw.
func (e *El) paintUnit() bool {
	if e.Box.PaintsAsUnit() || e.Style().Float != qui.FloatNone || e.overflowScroll {
		return true
	}
	cs := e.lastCS
	return cs == nil || cs.Gradient != nil && textBackgroundClip(cs) || cs.HasOpacity && cs.Opacity == 0 ||
		e.Box.Display == qui.FlowInline
}

// unitPhase is the phase a unit paints in.
func unitPhase(w qui.Widget) int {
	e, ok := w.(*El)
	if !ok {
		return phaseContent // inline runs, labels, images, controls
	}
	switch {
	case e.Style().Float != qui.FloatNone:
		return phaseFloat
	case e.Box.StackingContext || e.Box.Transform != nil || e.Box.Filter != nil || e.Box.ClipPath != nil ||
		e.Box.Mask != nil || e.Box.BlendMode != qui.BlendSrcOver || e.Box.BackdropFilter != nil:
		return phaseStacked
	}
	if op := e.Style().Opacity; op > 0 && op < 1 {
		return phaseStacked
	}
	return phaseContent
}

func paintWalk(canvas qui.Canvas, clip qui.Rect, kids []qui.Widget, filter func(qui.Widget) bool, phase int) {
	for _, child := range kids {
		if widgets.SkippedInFlow(child) || filter != nil && !filter(child) {
			continue
		}
		if !clip.IsEmpty() && !qui.PaintBoundsOf(child).Intersects(clip) {
			continue
		}
		d, isEl := child.(*El)
		if !isEl || d.paintUnit() {
			if unitPhase(child) == phase {
				child.Draw(canvas)
			}
			continue
		}
		d.paintThrough(canvas, clip, phase)
	}
}

// paintThrough paints one phase of an element the painter walks through.
func (d *El) paintThrough(canvas qui.Canvas, clip qui.Rect, phase int) {
	if d.displayNone || qui.DrawSuppressed(d) {
		return
	}
	var v *ancestorVariant
	hidden := false
	if phase == phaseBlockBg {
		v = d.preparePaint()
		hidden = d.effectiveHidden(v)
		d.paintHidden = hidden
	} else {
		hidden = d.paintHidden
	}
	b := d.Bounds()
	if phase == phaseBlockBg && !hidden {
		d.Box.PaintOwnDecorations(canvas, b)
	}
	var filter func(qui.Widget) bool
	if hidden {
		// visibility: hidden hides the box's own paint and text; child
		// elements decide for themselves (css-display-3 §4.1).
		filter = isElWidget
	}
	paintWalk(canvas, clip, qui.ChildrenInPaintOrder(d.ChildList()), filter, phase)
	switch phase {
	case phaseContent:
		d.drawEditing(canvas)
	case phaseOutline:
		if !hidden {
			d.Box.PaintOwnOutline(canvas, b)
		}
	}
}

// preparePaint resolves the per-frame paint state Draw sets up: the
// ancestor-state variant, the box overlay and the state text colors.
func (e *El) preparePaint() *ancestorVariant {
	v := e.ancestorStateVariant()
	if v != nil {
		e.Box.AncestorHover = v.box
	}
	e.Box.SetAncestorHovered(v != nil && v.box != nil)
	if e.textStateActive {
		e.applyStateText(v)
	}
	return v
}

// hitPhases is the widgets.Box HitChildren hook of a web element: the
// in-flow descendants hit-tested in the reverse of paintPhases' order.
func (e *El) hitPhases(p qui.Point) qui.Widget {
	kids := qui.ChildrenInPaintOrder(e.ChildList())
	for phase := phaseStacked; phase >= phaseBlockBg; phase-- {
		if hit := hitWalk(kids, p, phase); hit != nil {
			return hit
		}
	}
	return nil
}

func hitWalk(kids []qui.Widget, p qui.Point, phase int) qui.Widget {
	for i := len(kids) - 1; i >= 0; i-- {
		child := kids[i]
		if widgets.SkippedInFlow(child) || qui.IsWidgetHidden(child) {
			continue
		}
		d, isEl := child.(*El)
		if !isEl || d.paintUnit() {
			if unitPhase(child) == phase {
				if hit := qui.AcceptHit(child.HitTest(p)); hit != nil {
					return hit
				}
			}
			continue
		}
		if d.displayNone {
			continue
		}
		if hit := hitWalk(qui.ChildrenInPaintOrder(d.ChildList()), p, phase); hit != nil {
			return hit
		}
		if phase == phaseBlockBg && d.Bounds().Contains(p) && !d.effectiveHidden(d.ancestorStateVariant()) {
			if hit := qui.AcceptHit(qui.Widget(d)); hit != nil {
				return hit
			}
		}
	}
	return nil
}
