package qui

// Min-content width: the narrowest a widget can be laid out without its
// content overflowing — every soft wrap opportunity taken, no word broken
// (CSS min-content inline size). Table column sizing needs it to shrink a
// table narrower than its content the way a browser does: columns keep
// their longest word, the slack goes to the columns that can wrap.

// MinContentWidther is implemented by widgets that know their min-content
// width (text: the widest unbreakable segment, plus padding).
type MinContentWidther interface {
	MinContentWidth() float32
}

// MinContentLayout is implemented by layout engines that can derive a
// container's min-content content width from its in-flow children.
type MinContentLayout interface {
	MinContentWidth(children []Widget) float32
}

type layoutHost interface {
	inFlowChildren() []Widget
	layoutEngine() Layout
}

func (c *Container) layoutEngine() Layout { return c.LayoutEngine }

// MinContentWidth returns w's min-content border-box width: its explicit
// width when it has one, else what the widget (MinContentWidther) or its
// layout engine (MinContentLayout) reports, else its max-content width —
// never narrower than it can really get. Min / max widths clamp it.
func MinContentWidth(w Widget) float32 {
	if s := w.Style(); s != nil && s.MaxWidthPct > 0 {
		if o, ok := w.(MinContentOverrider); ok {
			if v, ok := o.MinContentOverride(); ok {
				return max(v, s.MinWidth)
			}
		}
	}
	if p := widgetPreferredSize(w); p.W > 0 || explicitZeroWidth(w) {
		return p.W
	}
	return max(contentMinWidth(w), aspectWidth(w.Style()))
}

// ContentMinWidth is w's min-content width from its CONTENT, ignoring an
// explicit width (table cells: a column is as wide as the larger of a
// cell's specified width and what its content needs). Min / max widths
// still clamp it.
func ContentMinWidth(w Widget) float32 { return contentMinWidth(w) }

// ContentMaxWidth is w's max-content width from its CONTENT, ignoring an
// explicit width — what `width: max-content` resolves to (css-sizing-3
// §intrinsic-sizes). Min / max widths do not apply.
func ContentMaxWidth(w Widget) float32 {
	return cachedIntrinsic(w, true, func() float32 { return contentMaxWidth(w) })
}

func contentMinWidth(w Widget) float32 {
	s := w.Style()
	v := cachedIntrinsic(w, false, func() float32 { return contentMinWidthUncached(w) })
	if s != nil {
		if s.MaxWidth > 0 && v > s.MaxWidth {
			v = s.MaxWidth
		}
		if s.MinWidth > 0 && v < s.MinWidth {
			v = s.MinWidth
		}
	}
	return v
}

// MinContentOverrider lets a widget answer its min-content width itself
// in some states (ok=false falls back to the usual measurement) — an
// image with a natural ratio but no natural width, whose min-content
// contribution is zero, while Measure(0) still means "unconstrained".
type MinContentOverrider interface {
	MinContentOverride() (float32, bool)
}

func contentMinWidthUncached(w Widget) float32 {
	if o, ok := w.(MinContentOverrider); ok {
		if v, ok := o.MinContentOverride(); ok {
			return v
		}
	}
	s := w.Style()
	var v float32
	switch {
	case func() bool { _, ok := w.(MinContentWidther); return ok }():
		v = w.(MinContentWidther).MinContentWidth()
	case func() bool {
		h, ok := w.(layoutHost)
		if !ok {
			return false
		}
		_, ok = h.layoutEngine().(MinContentLayout)
		return ok
	}():
		h := w.(layoutHost)
		v = h.layoutEngine().(MinContentLayout).MinContentWidth(h.inFlowChildren())
		if s != nil {
			v += s.ContentInsets().Horizontal()
		}
	default:
		v = MeasureChild(w, Size{}).W
	}
	return v
}

// minContentMargined is a child's min-content width plus its horizontal
// margins.
func minContentMargined(w Widget) float32 {
	m := w.Style().Margin
	return MinContentWidth(w) + m.Left + m.Right
}

// MinContentWidth: every flow child, block or inline, can sit on a band
// of its own, so the flow is as narrow as its widest child.
func (f FlowLayout) MinContentWidth(children []Widget) float32 {
	var v float32
	for _, c := range children {
		v = max(v, minContentMargined(c))
	}
	return v
}

// MinContentWidth: a single-line row needs every item side by side; a
// wrapping row or a column only its widest item.
func (l FlexLayout) MinContentWidth(children []Widget) float32 {
	var sum, widest float32
	for _, c := range children {
		w := minContentMargined(c)
		sum += w
		widest = max(widest, w)
	}
	if l.Direction == Horizontal && !l.Wrap {
		if n := len(children); n > 1 {
			sum += l.Gap * float32(n-1)
		}
		return sum
	}
	return widest
}

// MinContentWidth: the items are placed first (auto-placed ones land in
// their real column, css-grid-2 §intrinsic-sizes), then fixed columns count
// as their size and other columns as their widest item's min-content
// contribution, spanning items included (gridIntrinsicColumns).
func (l GridLayout) MinContentWidth(children []Widget) float32 {
	l = l.expandRepeat(children, 0)
	var placements []GridItem
	l, placements = l.withImplicit(children)
	if len(l.Columns) == 0 {
		return 0
	}
	cols := l.gridIntrinsicColumns(children, placements, minContentMargined)
	sum := l.ColGap * float32(len(cols)-1)
	for _, w := range cols {
		sum += w
	}
	return sum
}

// gridIntrinsicColumns sizes the columns of a placed grid for an
// intrinsic (min- or max-content) width: a fixed column is its size, any
// other column its widest single-span item's contribution, and then each
// spanning item's contribution beyond the columns and gaps it spans is
// shared equally by the non-fixed columns it crosses (a simplified
// css-grid-2 §algo-spanning-items).
func (l GridLayout) gridIntrinsicColumns(children []Widget, placements []GridItem, contrib func(Widget) float32) []float32 {
	n := len(l.Columns)
	cols := make([]float32, n)
	for i, t := range l.Columns {
		if t.Kind == GridFixed {
			cols[i] = t.Size
		}
	}
	for ci, c := range children {
		gi := placements[ci]
		if gi.ColSpan > 1 || gi.Col < 0 || gi.Col >= n || l.Columns[gi.Col].Kind == GridFixed {
			continue
		}
		cols[gi.Col] = max(cols[gi.Col], contrib(c))
	}
	for ci, c := range children {
		gi := placements[ci]
		if gi.ColSpan <= 1 || gi.Col < 0 || gi.Col >= n {
			continue
		}
		end := min(gi.Col+gi.ColSpan, n)
		have := l.ColGap * float32(end-gi.Col-1)
		var flexible []int
		for i := gi.Col; i < end; i++ {
			have += cols[i]
			if l.Columns[i].Kind != GridFixed {
				flexible = append(flexible, i)
			}
		}
		if extra := contrib(c) - have; extra > 0 && len(flexible) > 0 {
			per := extra / float32(len(flexible))
			for _, i := range flexible {
				cols[i] += per
			}
		}
	}
	return cols
}
