package htmlcss

import (
	"sort"

	"github.com/qizhanchan/qui"
)

// Column widths of an automatic-layout table (css-tables-3 §3.8 computing
// cell measures, §3.9 width distribution), modeled on Blink's
// table_layout_utils (BSD): each cell's outer min / max inline size, a
// percentage and whether a specified width constrains it, merged into
// per-column constraints; spanning cells distributed over their columns
// narrowest first; then the assignable width distributed by interpolating
// between the min, percentage, specified and max guesses.

// tColumn is one column's constraints.
type tColumn struct {
	min, max    float32
	has         bool    // some cell or <col> constrained it
	pct         float32 // percentage of the table's assignable width (0 = none)
	constrained bool    // a specified, non-percentage width
}

// tCell is a cell's inline constraint (outer, border-box sizes).
type tCell struct {
	min, max    float32
	pct         float32
	constrained bool
}

// encompass merges a single-column cell into its column (Blink's
// Column::Encompass): the larger minimum; a constrained column keeps its
// width unless a constrained cell asks for more.
func (c *tColumn) encompass(cell tCell) {
	if c.has {
		c.min = max(c.min, cell.min)
		switch {
		case c.constrained && cell.constrained:
			c.max = max(c.max, cell.max)
		case c.constrained:
			c.max = max(c.max, cell.min)
		default:
			c.max = max(c.max, cell.max)
		}
	} else {
		c.min, c.max, c.has = cell.min, cell.max, true
	}
	c.max = max(c.max, c.min)
	if cell.pct > c.pct {
		c.pct = cell.pct
	}
	c.constrained = c.constrained || cell.constrained
}

// resolvePct is a percentage column's width in an assignable width.
func (c tColumn) resolvePct(target float32) float32 {
	return max(c.min, target*c.pct/100)
}

// cellConstraint computes a cell's outer min / max inline size.
func cellConstraint(ch qui.Widget) tCell {
	// The content's own sizes: a specified width enters below.
	minC := qui.ContentMinWidth(ch)
	maxC := max(qui.ContentMaxWidth(ch), minC)
	var out tCell
	st := ch.Style()
	if cell, ok := ch.(*El); ok && cell.lastCS != nil {
		cs := cell.lastCS
		extra, _ := cs.boxSizingExtra()
		if cs.WidthPct > 0 {
			out.pct = cs.WidthPct * 100
		}
		minW := float32(0)
		if cs.MinWidth > 0 {
			minW = cs.MinWidth + extra
		}
		out.min = max(minC, minW)
		width, hasWidth := st.Width, st.Width > 0 || st.WidthSet
		contentMax := maxC
		if hasWidth {
			contentMax = width
		}
		if cs.MaxWidth > 0 {
			mw := cs.MaxWidth + extra
			contentMax = min(contentMax, mw)
			out.min = min(out.min, mw)
		}
		out.max = max(out.min, contentMax)
		out.constrained = hasWidth
		return out
	}
	return tCell{min: minC, max: maxC}
}

// distributeAuto distributes target over cols (Blink's
// DistributeInlineSizeToComputedInlineSizeAuto, css-tables-3 §3.9.3).
func distributeAuto(target float32, cols []tColumn, targetConstrained bool) []float32 {
	const (
		minGuess = iota
		pctGuess
		specGuess
		maxGuess
		aboveMax
	)
	var guess, incr [aboveMax]float32
	var totalPct, autoMax, fixedMax float32
	nPct, nFixed, nAuto := 0, 0, 0
	for _, c := range cols {
		switch {
		case c.pct > 0:
			nPct++
			totalPct += c.pct
			p := c.resolvePct(target)
			guess[minGuess] += c.min
			guess[pctGuess] += p
			guess[specGuess] += p
			guess[maxGuess] += p
			incr[pctGuess] += p - c.min
		case c.constrained:
			nFixed++
			fixedMax += c.max
			guess[minGuess] += c.min
			guess[pctGuess] += c.min
			guess[specGuess] += c.max
			guess[maxGuess] += c.max
			incr[specGuess] += c.max - c.min
		default:
			nAuto++
			autoMax += c.max
			guess[minGuess] += c.min
			guess[pctGuess] += c.min
			guess[specGuess] += c.min
			guess[maxGuess] += c.max
			incr[maxGuess] += c.max - c.min
		}
	}
	out := make([]float32, len(cols))
	target = max(target, guess[minGuess])
	start := aboveMax
	for i := minGuess; i < aboveMax; i++ {
		if guess[i] >= target {
			start = i
			break
		}
	}
	last := -1
	deficit := float32(0)
	// grow distributes `dist` over the columns `pick` selects, in
	// proportion to weight (evenly when the weights sum to 0).
	grow := func(dist float32, pick func(c tColumn) bool, base, weight func(c tColumn) float32, count int, wsum float32) {
		deficit = dist
		for i, c := range cols {
			if !pick(c) {
				continue
			}
			last = i
			var d float32
			if wsum > 0 {
				d = dist * weight(c) / wsum
			} else if count > 0 {
				d = dist / float32(count)
			}
			deficit -= d
			out[i] = base(c) + d
		}
	}
	minOf := func(c tColumn) float32 { return c.min }
	maxOf := func(c tColumn) float32 { return c.max }
	isPct := func(c tColumn) bool { return c.pct > 0 }
	isFixed := func(c tColumn) bool { return c.pct == 0 && c.constrained }
	isAuto := func(c tColumn) bool { return c.pct == 0 && !c.constrained }
	switch start {
	case minGuess:
		for i, c := range cols {
			out[i] = c.min
		}
	case pctGuess:
		for i, c := range cols {
			out[i] = c.min
		}
		grow(target-guess[minGuess], isPct, minOf, func(c tColumn) float32 { return c.resolvePct(target) - c.min }, nPct, incr[pctGuess])
	case specGuess:
		for i, c := range cols {
			if isPct(c) {
				out[i] = c.resolvePct(target)
			} else {
				out[i] = c.min
			}
		}
		grow(target-guess[pctGuess], isFixed, minOf, func(c tColumn) float32 { return c.max - c.min }, nFixed, incr[specGuess])
	case maxGuess:
		exact := target == guess[maxGuess]
		for i, c := range cols {
			switch {
			case isPct(c):
				out[i] = c.resolvePct(target)
			case c.constrained || exact:
				out[i] = c.max
			default:
				out[i] = c.min
			}
		}
		if !exact {
			grow(target-guess[specGuess], isAuto, minOf, func(c tColumn) float32 { return c.max - c.min }, nAuto, incr[maxGuess])
		}
	case aboveMax:
		dist := target - guess[maxGuess]
		for i, c := range cols {
			if isPct(c) {
				out[i] = c.resolvePct(target)
			} else {
				out[i] = c.max
			}
		}
		switch {
		case nAuto > 0:
			grow(dist, isAuto, maxOf, maxOf, nAuto, autoMax)
		case nFixed > 0 && targetConstrained:
			grow(dist, isFixed, maxOf, maxOf, nFixed, fixedMax)
		case nPct > 0:
			grow(dist, isPct, func(c tColumn) float32 { return c.resolvePct(target) }, func(c tColumn) float32 { return c.pct }, nPct, totalPct)
		}
	}
	if last >= 0 && deficit != 0 {
		out[last] += deficit // rounding remainder
	}
	return out
}

// distributeColspan spreads a spanning cell's constraint over its columns
// (Blink's DistributeColspanCellToColumnsAuto).
func distributeColspan(cell tCell, cols []tColumn, spacing float32) {
	inner := spacing * float32(len(cols)-1)
	cmin := max(cell.min-inner, 0)
	cmax := max(cell.max-inner, 0)
	if cell.pct > 0 {
		var colsPct, nonPctMax float32
		nPct, nNon := 0, 0
		for _, c := range cols {
			if c.pct > 0 {
				nPct++
				colsPct += c.pct
			} else {
				nNon++
				nonPctMax += c.max
			}
		}
		if surplus := cell.pct - colsPct; surplus > 0 && nNon > 0 {
			for i := range cols {
				if cols[i].pct > 0 {
					continue
				}
				if nonPctMax > 0 {
					cols[i].pct = surplus * cols[i].max / nonPctMax
				} else {
					cols[i].pct = surplus / float32(nNon)
				}
			}
		}
	}
	sizes := distributeAuto(cmin, cols, true)
	for i := range cols {
		cols[i].min = max(cols[i].min, sizes[i])
		cols[i].has = true
	}
	sizes = distributeAuto(cmax, cols, cell.constrained)
	for i := range cols {
		cols[i].max = max(cols[i].min, cols[i].max, sizes[i])
	}
}

// autoColumns computes the column constraints of an automatic-layout
// table from its <col> widths and cells (the caption excluded).
func (t *tableLayout) autoColumns(children []qui.Widget, spacing float32) []tColumn {
	n := len(t.cols)
	cols := make([]tColumn, n)
	for i, c := range t.cols {
		if c.has {
			cols[i] = tColumn{max: c.px, has: true, constrained: true}
		}
	}
	type span struct {
		col, n int
		cell   tCell
	}
	var spans []span
	for _, ch := range children {
		if t.captions[ch] {
			continue
		}
		gi := qui.GridItemOf(ch)
		cs := max(gi.ColSpan, 1)
		if gi.Col < 0 || gi.Col+cs > n {
			continue
		}
		cell := cellConstraint(ch)
		if cs > 1 {
			spans = append(spans, span{gi.Col, cs, cell})
			continue
		}
		cols[gi.Col].encompass(cell)
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].n != spans[j].n {
			return spans[i].n < spans[j].n
		}
		return spans[i].col < spans[j].col
	})
	for _, s := range spans {
		distributeColspan(s.cell, cols[s.col:s.col+s.n], spacing)
	}
	// The percentages add up to 100% at most: later columns lose the
	// excess (css-tables-3 §3.8.2).
	var total float32
	for i := range cols {
		if cols[i].pct > 0 {
			if cols[i].pct+total > 100 {
				cols[i].pct = max(100-total, 0)
			}
			total += cols[i].pct
		}
	}
	return cols
}

// gridMinMax is the table grid's min- and max-content inline size
// (Blink's ComputeGridInlineMinMax, css-tables-3 §3.9.1), without
// spacing: percentages of the content's own size bound GRIDMAX from below.
func gridMinMax(cols []tColumn, allowPct bool) (minW, maxW float32) {
	var pctEstimate, nonPctMax, pctSum float32
	for _, c := range cols {
		minW += c.min
		maxW += c.max
		if c.pct > 0 {
			pctSum += c.pct
			if c.max > 0 {
				pctEstimate = max(pctEstimate, 100/c.pct*c.max)
			}
		} else {
			nonPctMax += c.max
		}
	}
	pctSum = min(pctSum, 100)
	if pctSum > 0 && allowPct {
		if nonPctMax > 0 {
			if pctSum == 100 {
				maxW = max(maxW, tableMaxContent)
			} else {
				maxW = max(maxW, 100/(100-pctSum)*nonPctMax)
			}
		}
		maxW = max(maxW, pctEstimate)
	}
	return minW, max(minW, maxW)
}

// fixedColumns computes a fixed-layout table's column constraints
// (css-tables-3 §3.9.3.1, Blink's fixed-layout column constraints):
// <col> widths, then the first row's cells — a length is a fixed width,
// a percentage a percent column; a spanning cell's width is shared
// evenly by the columns it spans.
func (t *tableLayout) fixedColumns(children []qui.Widget, spacing float32) []tColumn {
	n := len(t.cols)
	cols := make([]tColumn, n)
	for i, c := range t.cols {
		if c.has {
			cols[i] = tColumn{max: c.px, min: c.px, has: true, constrained: true}
		}
	}
	first := t.firstRow(children)
	for _, ch := range children {
		if t.captions[ch] {
			continue
		}
		gi := qui.GridItemOf(ch)
		span := max(gi.ColSpan, 1)
		if gi.Row != first || gi.Col < 0 || gi.Col+span > n {
			continue
		}
		var cell tCell
		st := ch.Style()
		if e, ok := ch.(*El); ok && e.lastCS != nil && e.lastCS.WidthPct > 0 {
			cell.pct = e.lastCS.WidthPct * 100
		} else if st.Width > 0 || st.WidthSet {
			cell.max, cell.min, cell.constrained = st.Width, st.Width, true
		} else {
			continue
		}
		inner := spacing * float32(span-1)
		for c := gi.Col; c < gi.Col+span; c++ {
			if cols[c].has {
				continue // a <col> (or an earlier cell) fixed it
			}
			cols[c].has = true
			if cell.pct > 0 {
				cols[c].pct = cell.pct / float32(span)
			} else {
				w := max(cell.max-inner, 0) / float32(span)
				cols[c].max, cols[c].min, cols[c].constrained = w, w, true
			}
		}
	}
	return cols
}

// distributeFixed distributes target over a fixed-layout table's columns
// (Blink's SynchronizeAssignableTableInlineSizeAndColumnsFixed): fixed
// columns first (scaled to fill when no auto column takes the excess, or
// down when too wide), then percentages, then auto columns share the rest.
func distributeFixed(target float32, cols []tColumn) []float32 {
	out := make([]float32, len(cols))
	if len(cols) == 0 {
		return out
	}
	treatFixed := func(c tColumn) bool { return c.pct == 0 && c.constrained && c.max != 0 }
	zeroConstrained := func(c tColumn) bool { return c.pct == 0 && c.constrained && c.max == 0 }
	var totalPct, totalFixed, assigned float32
	nPct, nFixed, nAuto, nZero := 0, 0, 0, 0
	for _, c := range cols {
		switch {
		case c.pct > 0:
			nPct++
			totalPct += target * c.pct / 100
		case treatFixed(c):
			nFixed++
			totalFixed += c.max
		case zeroConstrained(c):
			nZero++
		default:
			nAuto++
		}
	}
	last := -1
	if nFixed > 0 {
		scale, scaleOK := float32(1), true
		targetFixed := max(target-totalPct, 0)
		up := totalFixed < targetFixed && nAuto == 0
		down := totalFixed > target
		if up || down {
			if totalFixed != 0 {
				scale = targetFixed / totalFixed
			} else {
				scaleOK = false
			}
		}
		for i, c := range cols {
			if !treatFixed(c) {
				continue
			}
			last = i
			if scaleOK {
				out[i] = scale * c.max
			} else {
				out[i] = target / float32(nFixed)
			}
			assigned += out[i]
		}
	}
	if assigned >= target {
		return out
	}
	if nPct > 0 {
		scale, scaleOK := float32(1), true
		rest := target - assigned
		up := totalPct < rest && nAuto == 0
		down := totalPct > rest
		if up || down {
			if totalPct != 0 {
				scale = rest / totalPct
			} else {
				scaleOK = false
			}
		}
		for i, c := range cols {
			if c.pct == 0 {
				continue
			}
			last = i
			if scaleOK {
				out[i] = scale * target * c.pct / 100
			} else {
				out[i] = rest / float32(nPct)
			}
			assigned += out[i]
		}
	}
	dist := target - assigned
	allZero := nZero == len(cols)
	for i, c := range cols {
		if c.pct > 0 || treatFixed(c) {
			continue
		}
		if zeroConstrained(c) && !allZero {
			continue // zero-width columns grow only when all are
		}
		last = i
		k := nAuto
		if allZero {
			k = nZero
		}
		out[i] = dist / float32(k)
		assigned += out[i]
	}
	if last >= 0 {
		out[last] += target - assigned
	}
	return out
}

// allowColumnPercentages reports whether percentage columns bound the
// table's max-content width from below (Blink's AllowColumnPercentages):
// not for a max-content table, and — outside layout — not inside a table
// cell, flex or grid container, whose own sizing would feed it back.
func (t *tableLayout) allowColumnPercentages(layoutPass bool) bool {
	if cs := t.owner.lastCS; cs != nil && cs.WidthKeyword == "max-content" {
		return false
	}
	if layoutPass {
		return true
	}
	for p := t.owner.elParent; p != nil; p = p.elParent {
		cs := p.lastCS
		if cs == nil {
			continue
		}
		if cs.Display == "table-cell" || isFlexDisplay(cs.Display) || isGridDisplay(cs.Display) {
			return false
		}
	}
	return true
}
