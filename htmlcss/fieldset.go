package htmlcss

import (
	"github.com/qizhanchan/qui"
)

// The rendered legend (HTML §15.3.13 "The fieldset and legend elements"):
// a fieldset's first in-flow <legend> child is not laid out with the
// fieldset's content. It sits over the block-start border, at the inline
// start of the content box; the border band is as tall as the legend's
// margin box when that is taller than the border, the border is drawn
// centered on the legend with a gap behind it, and the content starts
// below the band.

// fieldsetLayout wraps a fieldset's own layout and places its rendered
// legend.
type fieldsetLayout struct {
	el     *El
	inner  qui.Layout
	legend *El // set by withLegend
}

// renderedLegend is the fieldset's first <legend> child that is neither
// floated nor absolutely positioned, or nil.
func (e *El) renderedLegend() *El {
	if e.tag != "fieldset" || !e.web() {
		return nil
	}
	for _, k := range e.elementKids { // the DOM children: ChildList syncs later
		ke, ok := k.(*El)
		if !ok || ke.tag != "legend" {
			continue
		}
		if ke.lastCS != nil && (ke.displayNone || ke.Style().Float != qui.FloatNone ||
			ke.lastCS.Position == "absolute" || ke.lastCS.Position == "fixed") {
			continue
		}
		return ke
	}
	return nil
}

// applyFieldset wraps (or unwraps) a fieldset's layout around its
// rendered legend.
func (e *El) applyFieldset() {
	if f, ok := e.LayoutEngine.(fieldsetLayout); ok {
		e.LayoutEngine = f.inner
	}
	if e.tag != "fieldset" || !e.web() || e.LayoutEngine == nil || e.overflowScroll || !e.hasLegendChild() {
		if e.Box.DecorationInset != (qui.Insets{}) || !e.Box.BorderGap.IsEmpty() {
			e.Box.DecorationInset, e.Box.BorderGap = qui.Insets{}, qui.Rect{}
			e.Invalidate()
		}
		return
	}
	e.LayoutEngine = fieldsetLayout{el: e, inner: e.LayoutEngine}
}

func (e *El) hasLegendChild() bool {
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok && ke.tag == "legend" {
			return true
		}
	}
	return false
}

// withLegend resolves the rendered legend once the children are styled;
// ok is false when there is none (the inner layout then does it all).
func (f fieldsetLayout) withLegend() (fieldsetLayout, bool) {
	f.legend = f.el.renderedLegend()
	return f, f.legend != nil && f.legend.lastCS != nil
}

func (f fieldsetLayout) others(children []qui.Widget) []qui.Widget {
	if f.legend == nil {
		return children
	}
	out := make([]qui.Widget, 0, len(children))
	for _, c := range children {
		if c != qui.Widget(f.legend) {
			out = append(out, c)
		}
	}
	return out
}

// borderTop is the fieldset's block-start border width.
func (f fieldsetLayout) borderTop() float32 {
	st := f.el.Style()
	if st.BorderWidths != (qui.Insets{}) {
		return st.BorderWidths.Top
	}
	return st.BorderSize
}

// legendBox is the legend's border-box size at the available width.
func (f fieldsetLayout) legendBox(availW float32) qui.Size {
	m := f.legend.Style().Margin
	w := qui.ShrinkToFit(f.legend, max(availW-m.Horizontal(), 0))
	if w <= 0 {
		w = qui.MaxContentWidth(f.legend)
	}
	h := qui.MeasureChild(f.legend, qui.Size{W: w}).H
	return qui.Size{W: w, H: h}
}

// extra is how far the band pushes the content down: the legend's
// margin-box height beyond the border.
func (f fieldsetLayout) extra(lb qui.Size) float32 {
	return max(lb.H+f.legend.Style().Margin.Vertical()-f.borderTop(), 0)
}

func (f fieldsetLayout) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	m, _ := f.inner.(qui.LayoutMeasurer)
	f, ok := f.withLegend()
	if !ok {
		if m == nil {
			return avail
		}
		return m.Measure(children, avail)
	}
	lb := f.legendBox(avail.W)
	var out qui.Size
	if m != nil {
		out = m.Measure(f.others(children), avail)
	}
	out.H += f.extra(lb)
	out.W = max(out.W, lb.W+f.legend.Style().Margin.Horizontal())
	return out
}

func (f fieldsetLayout) MinContentWidth(children []qui.Widget) float32 {
	f, has := f.withLegend()
	var w float32
	if m, ok := f.inner.(qui.MinContentLayout); ok {
		w = m.MinContentWidth(f.others(children))
	}
	if !has {
		return w
	}
	return max(w, qui.MinContentWidth(f.legend)+f.legend.Style().Margin.Horizontal())
}

func (f fieldsetLayout) MaxContentWidth(children []qui.Widget) float32 {
	f, has := f.withLegend()
	var w float32
	if m, ok := f.inner.(qui.MaxContentLayout); ok {
		w = m.MaxContentWidth(f.others(children))
	}
	if !has {
		return w
	}
	return max(w, qui.MaxContentWidth(f.legend)+f.legend.Style().Margin.Horizontal())
}

func (f fieldsetLayout) Apply(children []qui.Widget, bounds qui.Rect) {
	f, ok := f.withLegend()
	if !ok {
		f.inner.Apply(children, bounds)
		if f.el.Box.DecorationInset != (qui.Insets{}) || !f.el.Box.BorderGap.IsEmpty() {
			f.el.Box.DecorationInset, f.el.Box.BorderGap = qui.Insets{}, qui.Rect{}
			f.el.Invalidate()
		}
		return
	}
	lb := f.legendBox(bounds.W)
	m := f.legend.Style().Margin
	extra := f.extra(lb)
	f.inner.Apply(f.others(children), qui.Rect{X: bounds.X, Y: bounds.Y + extra, W: bounds.W, H: max(bounds.H-extra, 0)})

	st := f.el.Style()
	ins := st.ContentInsets() // padding + border
	bt := f.borderTop()
	top := bounds.Y - ins.Top // the border box's top
	marginH := lb.H + m.Vertical()
	band := max(bt, marginH)
	x := bounds.X + m.Left
	if cs := f.el.lastCS; cs != nil && cs.Direction == "rtl" {
		x = bounds.X + bounds.W - m.Right - lb.W
	}
	r := qui.Rect{X: x, Y: top + (band-marginH)/2 + m.Top, W: lb.W, H: lb.H}
	f.legend.Layout(r)

	// The border runs through the middle of a taller legend, with a gap
	// behind the legend's border box.
	var inset qui.Insets
	if marginH > bt {
		inset.Top = (marginH - bt) / 2
	}
	left := bounds.X - ins.Left
	gap := qui.Rect{X: r.X - left, Y: 0, W: r.W, H: band}
	if f.el.Box.DecorationInset != inset || f.el.Box.BorderGap != gap {
		f.el.Box.DecorationInset, f.el.Box.BorderGap = inset, gap
		f.el.Invalidate()
	}
}
