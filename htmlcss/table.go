package htmlcss

import (
	"strconv"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Table layout. A <table> flattens into ONE qui.GridLayout: every
// <td>/<th> becomes a grid item placed at its (row, col) with col/row spans,
// so columns ALIGN across rows (the defining table property) and reuse the
// grid track solver for content-based auto column widths. Structural row /
// row-group elements (tr, thead/tbody/tfoot) produce no box of their own —
// their cells are hoisted onto the table's grid, while the cells keep their
// DOM parent (tr) for the cascade (the widget-parent / element-parent split
// the engine already uses for inline folding + scroll hosts).
//
// Cell placement is computed here with an occupancy grid (honoring colspan +
// rowspan) rather than relying on grid auto-placement, so a rowspan above
// correctly pushes later cells past the occupied columns.
//
// Column widths come from tableLayout (below), which runs the CSS 2.1
// table width algorithms at layout time over the cells' measured content:
// automatic layout (content-sized columns, a cell's width as its column's
// width, colspan excess spread over the spanned columns, a wider table's
// extra width shared in proportion to content) and table-layout: fixed
// (widths from <col> and the first row, the rest shared equally).
//
// Also: colspan and rowspan placement; <caption> as a full-width spanning
// grid row (caption-side top/bottom); <colgroup>/<col> widths (from the
// `width` attr or inline style); border-spacing between the cells and
// around them; border-collapse single-line merging; rowspan row-height
// contribution; per-cell padding/border (separate model); th
// bold+centered; row striping (a cell adopts its <tr>'s background when it
// has none).

// buildTable assembles the table El as a grid of its cells. cs is the
// table's own computed style (its border/background paint normally).
func (e *El) buildTable(cs *ComputedStyle) {
	rows := gatherTableRows(e, cs)
	topCaps, bottomCaps := gatherCaptions(e, cs)

	// Each caption occupies its own full-width grid row, above or below
	// the data rows (css-tables-3 §3.4: captions in document order on
	// their side).
	dataOffset := len(topCaps)
	e.layMut().captionRowOffset = dataOffset

	// Occupancy placement: walk rows top-to-bottom, cells left-to-right,
	// skipping columns still covered by a rowspan from an earlier row.
	type placed struct {
		cell                   *El
		col, row, cspan, rspan int
	}
	var places []placed
	occupied := map[[2]int]bool{}
	nCols := 0
	for r, tr := range rows {
		col := 0
		for _, k := range tr.elementKids {
			ke, ok := k.(*El)
			if !ok || !isTableCell(tr, ke, cs) {
				continue
			}
			for occupied[[2]int{r, col}] {
				col++
			}
			cspan := min(spanAttr(ke, "colspan"), maxColSpan)
			// A rowspan never reaches past the end of its row group
			// (thead / tbody / tfoot), and rowspan=0 spans to that end
			// (HTML §4.9.12.1, the table processing model); clamping here
			// also keeps a hostile value from filling `occupied`.
			groupEnd := r + 1
			for groupEnd < len(rows) && rows[groupEnd].elParent == tr.elParent {
				groupEnd++
			}
			rspan := rowSpanAttr(ke)
			if rspan == 0 || rspan > groupEnd-r {
				rspan = groupEnd - r
			}
			places = append(places, placed{ke, col, r, cspan, rspan})
			for rr := r; rr < r+rspan; rr++ {
				for cc := col; cc < col+cspan; cc++ {
					occupied[[2]int{rr, cc}] = true
				}
			}
			col += cspan
			if col > nCols {
				nCols = col
			}
		}
	}
	if nCols == 0 {
		nCols = 1
	}
	colWidths := gatherColWidths(e, cs)
	// table-layout: fixed applies only to a table with a width
	// (css-tables-3 §3.9.3.1: an auto width uses the auto algorithm).
	fixedLayout := strings.EqualFold(strings.TrimSpace(cs.raw["table-layout"]), "fixed") &&
		(!e.web() || cs.HasWidth || cs.WidthPct > 0 || cs.WidthKeyword != "")
	if e.web() && !fixedLayout { // fixed layout does not merge columns
		// Track merging (css-tables-3 §3.4.2 step 2): a column no cell
		// originates in and no <col> defines merges into the one before;
		// spanning cells span one track fewer, and no spacing sits there.
		keep := make([]bool, nCols)
		keep[0] = true
		for _, p := range places {
			keep[p.col] = true
		}
		for c := 0; c < nCols && c < len(colWidths); c++ {
			keep[c] = true
		}
		idx := make([]int, nCols+1)
		n := 0
		for c := 0; c < nCols; c++ {
			idx[c] = n
			if keep[c] {
				n++
			}
		}
		idx[nCols] = n
		if n < nCols {
			for i := range places {
				p := &places[i]
				end := idx[min(p.col+p.cspan, nCols)]
				p.col = idx[p.col]
				p.cspan = max(end-p.col, 1)
			}
			nCols = n
		}
	}

	// Column widths are resolved per layout pass by tableLayout; here we only
	// record the <col> widths. Rows are always auto (tallest cell).
	tl := &tableLayout{
		owner:     e,
		rows:      rows,
		rowOffset: dataOffset,
		cols:      make([]colWidth, nCols),
		fill:      cs.HasWidth || cs.WidthPct > 0,
		fixed:     fixedLayout,
	}
	copy(tl.cols, colWidths)

	nDataRows := len(rows)
	if nDataRows < 1 {
		nDataRows = 1
	}
	nRows := nDataRows + len(topCaps) + len(bottomCaps)
	rowTracks := make([]qui.GridTrack, nRows)
	for i := range rowTracks {
		rowTracks[i] = qui.GridAutoTrack()
	}
	// A <tr>'s height (CSS or the height attribute) is its row's minimum —
	// rows have no box of their own, so it lands on the row track. An empty
	// spacer row (`<tr style="height:10px">`) keeps its height this way.
	for r, tr := range rows {
		if h := rowMinHeight(e, tr, cs); h > 0 && r+dataOffset < len(rowTracks) {
			rowTracks[r+dataOffset].Min = h
		}
	}

	// border-collapse:collapse merges adjacent cell borders into single lines:
	// spacing is forced to 0 and cells share their adjacent edges — see
	// applyTableCollapse.
	e.layMut().borderCollapse = strings.EqualFold(strings.TrimSpace(cs.raw["border-collapse"]), "collapse")
	e.layMut().tableCols = nCols
	e.layMut().tableDataRows = nDataRows
	gapH, gapV := tableSpacing(cs)
	if e.lay().borderCollapse {
		gapH, gapV = 0, 0
	}
	tl.collapse = e.lay().borderCollapse
	tl.grid = qui.GridLayout{Columns: make([]qui.GridTrack, nCols), Rows: rowTracks, ColGap: gapH, RowGap: gapV}
	e.LayoutEngine = tl

	// Assign explicit grid placement to each cell and collect them as this
	// element's (grid) children. The cells' DOM/elParent stays the <tr>.
	cells := make([]qui.Widget, 0, len(places)+len(topCaps)+len(bottomCaps))
	addCaption := func(c *El, row int) {
		c.SetGridItem(qui.GridItem{Col: 0, Row: row, ColSpan: nCols, RowSpan: 1, Explicit: true})
		cells = append(cells, c)
		if tl.captions == nil {
			tl.captions = map[qui.Widget]bool{}
		}
		tl.captions[c] = true
	}
	for i, c := range topCaps {
		addCaption(c, i)
	}
	for i, c := range bottomCaps {
		addCaption(c, dataOffset+nDataRows+i)
	}
	for _, p := range places {
		tl.cells = append(tl.cells, tableCellPos{cell: p.cell, row: p.row, rspan: p.rspan})
		p.cell.SetGridItem(qui.GridItem{
			Col: p.col, Row: p.row + dataOffset, ColSpan: p.cspan, RowSpan: p.rspan, Explicit: true,
		})
		cells = append(cells, p.cell)
	}
	tl.items = cells
	// The table's box tree (css-tables-3 §2.2): row groups hold rows, rows
	// hold their cells; each lays its children out where the table
	// algorithm put them (tablePartLayout).
	parts := []qui.Widget{}
	for _, c := range topCaps {
		parts = append(parts, c)
	}
	if e.web() {
		tl.partKids = map[*El][]qui.Widget{}
		for _, p := range places {
			tr := p.cell.elParent
			tl.partKids[tr] = append(tl.partKids[tr], p.cell)
		}
		seen := map[*El]bool{}
		for _, tr := range rows {
			if _, ok := tl.partKids[tr]; !ok {
				tl.partKids[tr] = nil
			}
			child := tr
			for g := tr.elParent; g != nil && g != e; g = g.elParent {
				if !seen[child] {
					seen[child] = true
					tl.partKids[g] = append(tl.partKids[g], child)
				}
				child = g
			}
			if !seen[child] {
				seen[child] = true
				parts = append(parts, child)
			}
		}
		for _, c := range bottomCaps {
			parts = append(parts, c)
		}
		for part, kids := range tl.partKids {
			part.flowKids = nil
			part.setContainerChildren(kids)
			part.LayoutEngine = tablePartLayout{tl}
		}
	}

	e.flowKids = nil
	applyBox(&e.Box, cs, e.isStyleRoot()) // the table's own background / border / etc.
	// A table's specified height is a minimum; its rows may need more room.
	// In particular height:0 must not erase the table's content contribution
	// or clamp its laid-out box while the rows still extend underneath it.
	qui.UpdateStyle(e, func(st *qui.Style) {
		st.MinHeight = max(st.MinHeight, st.Height)
		st.Height, st.HeightSet = 0, false
	})
	if e.web() && e.lay().borderCollapse {
		st := e.Style()
		st.BorderSize /= 2
		st.BorderWidths = qui.Insets{Top: st.BorderWidths.Top / 2, Right: st.BorderWidths.Right / 2, Bottom: st.BorderWidths.Bottom / 2, Left: st.BorderWidths.Left / 2}
	}
	if gapH > 0 || gapV > 0 {
		// border-spacing also separates the outer cells from the table's
		// edge (the separated borders model): inset the grid by it.
		qui.UpdateStyle(&e.Box, func(st *qui.Style) {
			st.Padding.Top += gapV
			st.Padding.Right += gapH
			st.Padding.Bottom += gapV
			st.Padding.Left += gapH
		})
	}
	if e.web() {
		e.setContainerChildren(parts)
	} else {
		e.setContainerChildren(cells)
	}
}

// tablePartLayout is a table row group's or row's layout: the table
// algorithm placed its children (rows, cells) already; it lays each out
// where the table put it.
type tablePartLayout struct{ t *tableLayout }

func (p tablePartLayout) Apply(children []qui.Widget, bounds qui.Rect) {
	for _, ch := range children {
		if r, ok := p.t.placed[ch]; ok {
			ch.Layout(r)
		}
	}
}

func (p tablePartLayout) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	var u qui.Rect
	for i, ch := range children {
		r := p.t.placed[ch]
		if i == 0 {
			u = r
		} else {
			u = u.Union(r)
		}
	}
	return qui.Size{W: u.W, H: u.H}
}

// tablePartOf returns the table layout a row or row group belongs to.
func (e *El) tablePartOf() *tableLayout {
	for p := e.elParent; p != nil; p = p.elParent {
		if t, ok := p.LayoutEngine.(*tableLayout); ok {
			if _, mine := t.partKids[e]; mine {
				return t
			}
			return nil
		}
		if p.lastCS == nil || !strings.HasPrefix(p.lastCS.Display, "table-") {
			return nil
		}
	}
	return nil
}

// tableOfPart is the table element e is a row, a row group or a column
// group of — whose grid holds e's children — or nil. Unlike tablePartOf
// it does not need the table to know e yet (a group just inserted).
func (e *El) tableOfPart() *El {
	part := func(cs *ComputedStyle) bool {
		if cs == nil {
			return false
		}
		switch cs.Display {
		case "table-row", "table-row-group", "table-header-group", "table-footer-group", "table-column-group":
			return true
		}
		return false
	}
	if !part(e.lastCS) {
		return nil
	}
	for p := e.elParent; p != nil; p = p.elParent {
		if _, ok := p.LayoutEngine.(*tableLayout); ok {
			return p
		}
		if !part(p.lastCS) {
			return nil
		}
	}
	return nil
}

// applyCellVAlign places a table cell's content block-wise in its row
// (css-tables-3 §row-layout, CSS 2.1 §17.5.3): top, middle or bottom of
// the cell box; baseline and the inline-only values (which act as baseline
// in a cell) are shifted onto the row's baseline by the table. The UA
// sheet makes cells inherit vertical-align: middle from their row.
func (e *El) applyCellVAlign(cs *ComputedStyle) {
	if e.lay().cellBaseline != false {
		e.layMut().cellBaseline = false
	}
	fl, ok := e.LayoutEngine.(qui.FlowLayout)
	if !ok {
		return
	}
	fl.ContentAlign, fl.ContentShift, fl.ContentAlignUnsafe = 0, 0, false
	if cs.Display == "table-cell" {
		switch strings.ToLower(strings.TrimSpace(cs.raw["vertical-align"])) {
		case "top":
		case "middle":
			fl.ContentAlign = 0.5
		case "bottom":
			fl.ContentAlign = 1
		default:
			if e.lay().cellBaseline != true {
				e.layMut().cellBaseline = true
			}
		}
	} else if e.web() {
		// align-content on a block container (css-align-3 §5.1): its
		// content as a whole moves inside a taller box; overflow stays
		// safe (the start edge). The baselines fall back to start / end.
		v := strings.ToLower(strings.TrimSpace(cs.raw["align-content"]))
		if rest, ok := strings.CutPrefix(v, "unsafe "); ok {
			v, fl.ContentAlignUnsafe = strings.TrimSpace(rest), true
		}
		switch strings.TrimSpace(strings.TrimPrefix(v, "safe ")) {
		case "center", "space-around", "space-evenly":
			fl.ContentAlign = 0.5
		case "end", "flex-end", "last baseline":
			fl.ContentAlign = 1
		}
		// A <button>'s content is centered block-wise whatever it is (a
		// text run, inline boxes, blocks), and safely: Blink's UA sheet
		// gives buttons -internal-align-content-block: center, which the
		// block layout applies before align-content (block_layout_
		// algorithm_utils.cc AlignBlockContent, free space clamped at 0
		// for buttons). Without it a text-only button with a set height
		// drew its label at the top.
		if e.tag == "button" || e.isButtonInput() {
			fl.ContentAlign, fl.ContentAlignUnsafe = 0.5, false
		}
	}
	e.LayoutEngine = fl
}

// laidOutFirstBaseline is the baseline of w's first in-flow line box after
// layout, in the coordinate space of w's bounds; ok is false when w has no
// line box (CSS 2.1 §17.5.3 takes a cell's baseline from its first one).
func laidOutFirstBaseline(w qui.Widget, depth int) (float32, bool) {
	return boxBaseline(w, depth, baseReq{})
}

// laidOutLastBaseline is the baseline of w's last in-flow line box after
// layout (css-align-3 §9.1 last baseline set), like laidOutFirstBaseline.
func laidOutLastBaseline(w qui.Widget, depth int) (float32, bool) {
	return boxBaseline(w, depth, baseReq{last: true})
}

// baseReq asks boxBaseline for a first or last baseline across an axis of
// the box's layout space: a horizontal line's y (alongX false), or a
// vertical line's x (alongX true), which only a box whose lines run
// vertically there — a writing-mode boundary turning them — has. central
// takes the line's middle (the central baseline, dominant in vertical
// writing modes with mixed text orientation, css-inline-3
// §dominant-baseline) instead of its alphabetic baseline.
type baseReq struct {
	last, alongX, central bool
	// flipped mirrors the alphabetic baseline within its line (vertical-lr
	// sideways text, see ComputedStyle.flippedLines).
	flipped bool
}

// boxBaseline is w's first or last baseline after layout (css-align-3
// §9.1), in the coordinate space of w's bounds.
func boxBaseline(w qui.Widget, depth int, q baseReq) (float32, bool) {
	switch v := w.(type) {
	case *widgets.InlineBox:
		if q.alongX {
			return 0, false
		}
		if lines := v.LaidOut().Lines; len(lines) > 0 {
			ln := lines[0]
			if q.last {
				ln = lines[len(lines)-1]
			}
			if q.central {
				return v.Bounds().Y + ln.Y + ln.Height/2, true
			}
			if q.flipped {
				return v.Bounds().Y + 2*ln.Y + ln.Height - ln.Baseline, true
			}
			return v.Bounds().Y + ln.Baseline, true
		}
	case *El:
		cs := v.lastCS
		if cs == nil || v.displayNone || depth > 32 {
			return 0, false
		}
		if m := v.Box.ChildMatrix; m != nil {
			// A writing-mode boundary: the children's lines, in their
			// space, turned into this box's.
			in := q
			in.alongX = false
			in.central, in.flipped = cs.centralBaseline(), cs.flippedLines()
			b, ok := elBaseline(v, depth, in)
			if !ok || swapsAxes(*m) != q.alongX {
				return 0, false
			}
			p := m.TransformPoint(qui.Point{Y: b})
			if q.alongX {
				return p.X, true
			}
			return p.Y, true
		}
		if q.alongX {
			return 0, false
		}
		return elBaseline(v, depth, q)
	}
	return 0, false
}

// elBaseline is boxBaseline for an element, in the space its children are
// laid out in.
func elBaseline(v *El, depth int, q baseReq) (float32, bool) {
	cs := v.lastCS
	if v.textLabel != nil && v.flowKids == nil && v.text != "" {
		// A text leaf: its label sits at the top of the content box.
		if q.central {
			return v.Bounds().Y + v.Bounds().H/2, true
		}
		return v.Bounds().Y + v.textTopBaseline(cs), true
	}
	if depth > 0 && v.Box.Display == qui.FlowInline {
		// An atomic inline on a line of its own: its baseline, or its
		// bottom edge when it has none.
		if b := v.InlineBaseline(); b > 0 {
			return v.Bounds().Y + b, true
		}
		return v.Bounds().Y + v.Bounds().H, true
	}
	if v.ctl().backing != nil { // a block-level scroll container still has its content baselines
		return 0, false
	}
	if t, ok := v.LayoutEngine.(*tableLayout); ok {
		return t.baseline(depth, q)
	}
	if b, ok, done := containerItemBaseline(v, depth, q); done {
		return b, ok
	}
	kids := v.ChildList()
	for i := range kids {
		k := kids[i]
		if q.last {
			k = kids[len(kids)-1-i]
		}
		if ke, ok := k.(*El); ok && (ke.displayNone || ke.lastCS == nil || ke.lastCS.Position == "absolute" ||
			ke.lastCS.Position == "fixed" || ke.Style().Float != qui.FloatNone) {
			continue
		}
		if f, ok := v.LayoutEngine.(fieldsetLayout); ok && k == qui.Widget(f.el.renderedLegend()) {
			continue // a rendered legend is not part of the content
		}
		if b, ok := boxBaseline(k, depth+1, q); ok {
			return b, true
		}
	}
	return 0, false
}

// containerItemBaseline is a laid-out flex or grid container's first or
// last baseline from the item its engine picked (css-flexbox-1 §8.5,
// css-grid-2 §11.8); an item without one synthesizes it from its border
// box's bottom edge. done is false when no engine recorded an item.
func containerItemBaseline(v *El, depth int, q baseReq) (b float32, ok, done bool) {
	i := 0
	if q.last {
		i = 1
	}
	item := v.lay().baseItems[i]
	if item == nil || item.Parent() != qui.Widget(v) {
		return 0, false, false
	}
	iq := q
	iq.last = v.lay().baseItemLast[i]
	b, ok = boxBaseline(item, depth+1, iq)
	if !ok {
		r := item.Bounds()
		b, ok = r.Y+r.H, true
	}
	return b, ok, true
}

// alignCellBaselines moves each baseline-aligned single-row cell's content
// down so its first baseline sits on its row's: the lowest first baseline
// among the row's baseline-aligned cells that have one. It runs after the
// cells are laid out and re-lays out only a cell whose shift changed.
// (A row does not yet grow to fit the shifted content.)
func (t *tableLayout) alignCellBaselines() {
	type cellBase struct {
		rel float32 // the unshifted baseline, from the cell's top
		ok  bool
	}
	rowBase := map[int]float32{}
	bases := make([]cellBase, len(t.cells))
	for i, c := range t.cells {
		if c.rspan != 1 || !c.cell.lay().cellBaseline {
			continue
		}
		fl, ok := c.cell.LayoutEngine.(qui.FlowLayout)
		if !ok {
			continue
		}
		b, ok := laidOutFirstBaseline(c.cell, 0)
		if !ok {
			continue
		}
		rel := b - c.cell.Bounds().Y - fl.ContentShift
		bases[i] = cellBase{rel, true}
		rowBase[c.row] = max(rowBase[c.row], rel)
	}
	for i, c := range t.cells {
		fl, ok := c.cell.LayoutEngine.(qui.FlowLayout)
		if !ok {
			continue
		}
		shift := float32(0)
		if bases[i].ok {
			shift = rowBase[c.row] - bases[i].rel
		}
		if d := shift - fl.ContentShift; d > 0.01 || d < -0.01 {
			fl.ContentShift = shift
			c.cell.LayoutEngine = fl
			c.cell.InvalidateLayout()
			c.cell.Layout(c.cell.Bounds())
		}
	}
}

// rowMinHeight is a <tr>'s specified height in px (0 when auto or a
// percentage).
func rowMinHeight(table, tr *El, tableCS *ComputedStyle) float32 {
	if table.engine == nil || table.engine.sheet == nil || tr.node == nil {
		return 0
	}
	parentCS := tableCS
	if g := tr.elParent; g != nil && g != table && g.node != nil {
		parentCS = computeNode(g.node, table.engine.sheet, tableCS)
	}
	rcs := computeNode(tr.node, table.engine.sheet, parentCS)
	if rcs != nil && rcs.HasHeight {
		return rcs.Height
	}
	return 0
}

// tableLayout lays a table's cells out on its grid after resolving the
// column widths from the cells themselves (CSS 2.1 §17.5.2):
//
//   - Automatic layout: each column is as wide as its widest single-span
//     cell's max-content width, or the cell's explicit width; a spanning
//     cell wider than its columns spreads the excess over them in
//     proportion to their widths. A table with a width (fill) that is wider
//     than that shares the extra in proportion to the auto columns' widths;
//     a table narrower than its content shrinks the columns toward their
//     min-content widths.
//   - table-layout: fixed: columns take <col> widths, else the first row's
//     explicit cell widths; the remaining width is shared equally by the
//     rest, whatever their content.
type tableLayout struct {
	owner     *El
	rows      []*El
	rowOffset int
	partRects map[*El]qui.Rect
	grid      qui.GridLayout
	cols      []colWidth // <col> widths; len = column count
	fill      bool       // the table has a width: columns fill it
	fixed     bool       // table-layout: fixed
	// collapse: border-collapse: collapse. applyTableCollapse gives a
	// last-column cell its right edge on top of its left one, so its
	// measured width is one border wider than its column's share.
	collapse bool
	// captions span all columns and play no part in column widths.
	captions map[qui.Widget]bool
	cells    []tableCellPos
	// items are the caption and the cells: the grid's items, whatever
	// box (row, row group) holds them.
	items []qui.Widget
	// partKids: each row's cells and each row group's rows (web mode).
	partKids map[*El][]qui.Widget
	// placed: where the last layout put each row group, row and cell.
	placed map[qui.Widget]qui.Rect
}

// tableCellPos is a cell and the data rows it occupies.
type tableCellPos struct {
	cell       *El
	row, rspan int
}

// MaxContentWidth implements qui.MaxContentLayout: the columns at their
// max-content widths, plus the gaps.
func (t *tableLayout) MaxContentWidth(children []qui.Widget) float32 {
	children = t.gridItems(children)
	if t.fixed && t.owner.web() {
		return t.fixedGridWidth(children)
	}
	if !t.fixed && t.owner.web() {
		cols := t.autoColumns(children, t.grid.ColGap)
		_, mx := gridMinMax(cols, t.allowColumnPercentages(false))
		return mx + t.grid.ColGap*float32(max(len(cols)-1, 0))
	}
	g := t.resolved(children, tableMaxContent)
	var sum float32
	for _, c := range g.Columns {
		sum += c.Size
	}
	if t.fill {
		// resolved() spread the unbounded width over the columns; undo
		// that by resolving against the content's own total.
		g = t.resolvedNoFill(children)
		sum = 0
		for _, c := range g.Columns {
			sum += c.Size
		}
	}
	return sum + g.ColGap*float32(max(len(g.Columns)-1, 0))
}

// fixedGridWidth is a fixed-layout table's intrinsic width: its fixed
// columns' widths and the gaps (percent and auto columns add nothing).
func (t *tableLayout) fixedGridWidth(children []qui.Widget) float32 {
	cols := t.fixedColumns(children, t.grid.ColGap)
	var sum float32
	for _, c := range cols {
		if c.pct == 0 && c.constrained {
			sum += c.max
		}
	}
	return sum + t.grid.ColGap*float32(max(len(cols)-1, 0))
}

func (t *tableLayout) resolvedNoFill(children []qui.Widget) qui.GridLayout {
	children = t.gridItems(children)
	saved := t.fill
	t.fill = false
	defer func() { t.fill = saved }()
	return t.resolved(children, tableMaxContent)
}

// MinContentWidth implements qui.MinContentLayout: the columns at their
// min-content widths, plus the gaps.
func (t *tableLayout) MinContentWidth(children []qui.Widget) float32 {
	children = t.gridItems(children)
	if t.fixed && t.owner.web() {
		return t.fixedGridWidth(children)
	}
	if !t.fixed && t.owner.web() {
		cols := t.autoColumns(children, t.grid.ColGap)
		mn, _ := gridMinMax(cols, t.allowColumnPercentages(false))
		return mn + t.grid.ColGap*float32(max(len(cols)-1, 0))
	}
	g := t.resolved(children, 0)
	var sum float32
	for _, c := range g.Columns {
		sum += c.Size
	}
	return sum + g.ColGap*float32(max(len(g.Columns)-1, 0))
}

func (t *tableLayout) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	children = t.gridItems(children)
	w := avail.W
	if !t.fixed && t.owner.web() && !t.fill {
		// An auto-width table is as wide as its grid wants within the
		// available width: min(max(GRIDMIN, avail), GRIDMAX).
		gaps := t.grid.ColGap * float32(max(len(t.cols)-1, 0))
		mn, mx := gridMinMax(t.autoColumns(children, t.grid.ColGap), t.allowColumnPercentages(true))
		if w <= 0 || w > mx+gaps {
			w = mx + gaps
		}
		w = max(w, mn+gaps)
	}
	return t.resolved(children, w).Measure(children, qui.Size{W: w, H: avail.H})
}

func (t *tableLayout) Apply(children []qui.Widget, bounds qui.Rect) {
	children = t.gridItems(children)
	g := t.resolved(children, bounds.W)
	if t.owner.web() && len(t.rows) > 0 {
		// A table taller than its rows gives the rows the extra height
		// (css-tables-3 §3.10 height distribution).
		if nat := g.Measure(children, qui.Size{W: bounds.W}).H; bounds.H > nat+0.5 {
			var heights []float32
			g.ApplyWithRows(children, bounds, func(bands []qui.Rect) {
				for _, b := range bands {
					heights = append(heights, b.H)
				}
			})
			g = t.distributeExtraHeight(g, heights, bounds.H-nat)
		}
	}
	g.ApplyWithRows(children, bounds, func(bands []qui.Rect) {
		t.partRects = make(map[*El]qui.Rect)
		for i, row := range t.rows {
			if i+t.rowOffset >= len(bands) {
				break
			}
			r := bands[i+t.rowOffset]
			t.partRects[row] = r
			for p := row.elParent; p != nil && p != t.owner; p = p.elParent {
				if prev, ok := t.partRects[p]; ok {
					// Empty rows count too: a group spans all its rows.
					x0, y0 := min(prev.X, r.X), min(prev.Y, r.Y)
					x1, y1 := max(prev.X+prev.W, r.X+r.W), max(prev.Y+prev.H, r.Y+r.H)
					t.partRects[p] = qui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
				} else {
					t.partRects[p] = r
				}
			}
		}
	})
	t.alignCellBaselines()
	if cs := t.owner.lastCS; t.owner.web() && cs != nil && cs.Direction == "rtl" {
		// Columns run from the right in an rtl table (css-tables-3 §3.1:
		// the table's direction orders them).
		for _, ch := range children {
			if t.captions[ch] {
				continue
			}
			r := ch.Bounds()
			r.X = bounds.X + bounds.W - (r.X - bounds.X) - r.W
			ch.Layout(r)
		}
	}
	if t.partKids != nil {
		t.placed = make(map[qui.Widget]qui.Rect, len(children)+len(t.partRects))
		for _, ch := range children {
			t.placed[ch] = ch.Bounds()
		}
		for part, r := range t.partRects {
			t.placed[part] = r
		}
		for _, ch := range t.owner.ChildList() {
			if r, ok := t.placed[ch]; ok && !t.captions[ch] {
				ch.Layout(r)
			}
		}
	}
}

// gridItems is what the table's grid lays out: the caption and the cells
// (the container's own children are its row groups in web mode).
func (t *tableLayout) gridItems(children []qui.Widget) []qui.Widget {
	if t.partKids == nil {
		return children
	}
	return t.items
}

// TablePartBounds returns a structural row/group's border box in window
// coordinates. These DOM elements have no widget box: the table owns their
// cells and transforms, so map the resolved row band through that table.
func (e *El) TablePartBounds() (qui.Rect, bool) {
	for p := e.elParent; p != nil; p = p.elParent {
		if t, ok := p.LayoutEngine.(*tableLayout); ok {
			r, found := t.partRects[e]
			if !found {
				return qui.Rect{}, false
			}
			return qui.InteractionRectFor(p, r), true
		}
	}
	return qui.Rect{}, false
}

// tableMaxContent is the measuring width for a cell's max-content size.
const tableMaxContent = 1 << 20

// resolved returns the grid with fixed column tracks for a table whose
// content box is availW wide.
func (t *tableLayout) resolved(children []qui.Widget, availW float32) qui.GridLayout {
	n := len(t.cols)
	g := t.grid
	g.Columns = make([]qui.GridTrack, n)
	gaps := g.ColGap * float32(n-1)
	space := availW - gaps
	if space < 0 {
		space = 0
	}
	maxc := make([]float32, n)
	minc := make([]float32, n)
	explicit := make([]bool, n)
	for i, c := range t.cols {
		if c.has {
			maxc[i], minc[i], explicit[i] = c.px, c.px, true
		}
	}
	type span struct {
		col, n   int
		max, min float32
	}
	var spans []span
	first := t.firstRow(children)
	for _, ch := range children {
		if t.captions[ch] {
			continue
		}
		gi := qui.GridItemOf(ch)
		cs := max(gi.ColSpan, 1)
		if gi.Col < 0 || gi.Col+cs > n {
			continue
		}
		if t.fixed && gi.Row != first {
			continue // fixed layout reads the first row only
		}
		w := ch.Style().Width // explicit cell width, border-box
		// max-width constrains the cell's intrinsic column contribution,
		// rather than shrinking its used border box inside an assigned track.
		var maxCellW float32
		if cell, ok := ch.(*El); ok && t.owner.web() && cell.lastCS != nil && cell.lastCS.MaxWidth > 0 {
			extra, _ := cell.lastCS.boxSizingExtra()
			maxCellW = max(cell.lastCS.MaxWidth+extra, ch.Style().MinWidth)
			if w > maxCellW {
				w = maxCellW
			}
		}
		if t.fixed {
			if w > 0 && cs == 1 && !explicit[gi.Col] {
				maxc[gi.Col], explicit[gi.Col] = w, true
			}
			continue
		}
		mx, mn := w, w
		if w == 0 {
			mx = qui.MaxContentWidth(ch)
			mn = qui.MinContentWidth(ch)
			mx = max(mx, mn)
			if t.collapse && !t.owner.web() {
				r := ch.Style().BorderWidths.Right
				mx, mn = mx-r, mn-r
			}
		}
		if maxCellW > 0 {
			mx, mn = min(mx, maxCellW), min(mn, maxCellW)
		}
		if cs > 1 {
			spans = append(spans, span{gi.Col, cs, mx, mn})
			continue
		}
		if explicit[gi.Col] && w == 0 {
			continue // a <col> or cell width already fixed this column
		}
		if w > 0 && !explicit[gi.Col] {
			// A specified width is the column's width — unless the content
			// cannot fit in it (CSS 2.1 § 17.5.2.2: the column's minimum is
			// the larger of the two).
			cw := max(w, qui.ContentMinWidth(ch))
			maxc[gi.Col], minc[gi.Col], explicit[gi.Col] = cw, cw, true
			continue
		}
		maxc[gi.Col] = max(maxc[gi.Col], mx)
		minc[gi.Col] = max(minc[gi.Col], mn)
	}

	if t.fixed && t.owner.web() {
		for i, w := range distributeFixed(space, t.fixedColumns(children, g.ColGap)) {
			g.Columns[i] = qui.GridFixedTrack(w)
		}
		return g
	}
	if t.fixed {
		var used float32
		rest := 0
		for i := range maxc {
			if explicit[i] {
				used += maxc[i]
			} else {
				rest++
			}
		}
		share := float32(0)
		if rest > 0 && space > used {
			share = (space - used) / float32(rest)
		}
		for i := range g.Columns {
			w := share
			if explicit[i] {
				w = maxc[i]
			}
			g.Columns[i] = qui.GridFixedTrack(w)
		}
		return g
	}

	if t.owner.web() {
		// css-tables-3 §3.9 width distribution over the assignable width.
		cols := t.autoColumns(children, g.ColGap)
		target := space
		if availW >= tableMaxContent {
			_, mx := gridMinMax(cols, t.allowColumnPercentages(false))
			target = mx
		}
		for i, w := range distributeAuto(target, cols, true) {
			g.Columns[i] = qui.GridFixedTrack(w)
		}
		return g
	}

	// A spanning cell wider than its columns (plus the gaps between them)
	// spreads the excess over them, in proportion to their widths.
	for _, s := range spans {
		inner := g.ColGap * float32(s.n-1)
		spread := func(widths []float32, need float32) {
			var sum float32
			for i := s.col; i < s.col+s.n; i++ {
				sum += widths[i]
			}
			if excess := need - inner - sum; excess > 0 {
				for i := s.col; i < s.col+s.n; i++ {
					if sum > 0 {
						widths[i] += excess * widths[i] / sum
					} else {
						widths[i] += excess / float32(s.n)
					}
				}
			}
		}
		spread(maxc, s.max)
		spread(minc, s.min)
	}

	widths := append([]float32(nil), maxc...)
	var total float32
	for _, w := range maxc {
		total += w
	}
	switch {
	case total > space:
		// Too narrow for max-content: start from min-content and share what
		// is left in proportion to how much more each column wants.
		var minTotal, wantTotal float32
		for i := range minc {
			minTotal += minc[i]
			wantTotal += maxc[i] - minc[i]
		}
		left := max(space-minTotal, 0)
		for i := range widths {
			widths[i] = minc[i]
			if wantTotal > 0 {
				widths[i] += left * (maxc[i] - minc[i]) / wantTotal
			}
		}
	case t.fill && total < space:
		// A table with a width wider than its content: the extra goes to the
		// auto columns in proportion to their widths (all columns when every
		// one has an explicit width).
		var autoSum float32
		autoN := 0
		for i := range maxc {
			if !explicit[i] {
				autoSum += maxc[i]
				autoN++
			}
		}
		extra := space - total
		for i := range widths {
			switch {
			case autoN == 0:
				widths[i] += extra * maxc[i] / total
			case explicit[i]:
			case autoSum > 0:
				widths[i] += extra * maxc[i] / autoSum
			default:
				widths[i] += extra / float32(autoN)
			}
		}
	}
	for i, w := range widths {
		g.Columns[i] = qui.GridFixedTrack(w)
	}
	return g
}

// firstRow is the grid row of the table's first data row (below a top
// caption).
func (t *tableLayout) firstRow(children []qui.Widget) int {
	first := -1
	for _, ch := range children {
		if t.captions[ch] {
			continue
		}
		if r := qui.GridItemOf(ch).Row; first < 0 || r < first {
			first = r
		}
	}
	return first
}

// applyTableCollapse rewrites a cell's borders for border-collapse:collapse.
// Web cells own half of every shared edge, preserving the content-box width.
// Legacy cells keep only TOP and LEFT edges; the RIGHT edge is kept only for
// last-column cells and the BOTTOM edge only for last-row cells. Interior edges
// are thus each drawn exactly once (by the lower/right neighbour's top/left),
// and the outer frame by the edge cells — single hairlines with no doubling
// and no dependence on a separate table border. No-op unless this El is a cell
// of a collapsed table with a border to collapse.
func (e *El) applyTableCollapse(cs *ComputedStyle) {
	if e.tag != "td" && e.tag != "th" {
		return
	}
	t := e.enclosingTable()
	if t == nil || !t.lay().borderCollapse {
		return
	}
	w, col, ok := cellBorderSource(cs)
	if !ok {
		return
	}
	gi := e.GridItemValue()
	cspan, rspan := gi.ColSpan, gi.RowSpan
	if cspan < 1 {
		cspan = 1
	}
	if rspan < 1 {
		rspan = 1
	}
	lastCol := gi.Col+cspan >= t.lay().tableCols
	dataRow := gi.Row - t.lay().captionRowOffset
	lastRow := dataRow+rspan >= t.lay().tableDataRows

	right, bottom := float32(0), float32(0)
	if lastCol {
		right = w
	}
	if lastRow {
		bottom = w
	}
	st := e.Style()
	st.BorderSize = 0
	st.Border = qui.Color{}
	st.BorderWidths = qui.Insets{Top: w, Left: w, Right: right, Bottom: bottom}
	if e.web() {
		st.BorderWidths = qui.Insets{Top: w / 2, Right: w / 2, Bottom: w / 2, Left: w / 2}
	}
	st.BorderColors = qui.SideColors{Top: col, Right: col, Bottom: col, Left: col}
	st.BorderStyle = cs.BorderStyle
}

// cellBorderSource returns a representative (width, color) for a cell's border:
// the uniform border pair, or the widest non-zero side for per-side borders.
// ok is false when the cell declares no border.
func cellBorderSource(cs *ComputedStyle) (float32, qui.Color, bool) {
	if cs.BorderWidth > 0 {
		return cs.BorderWidth, cs.BorderColor, true
	}
	if cs.HasSideBorders {
		sides := []struct {
			w float32
			c qui.Color
		}{
			{cs.SideWidths.Top, cs.SideColors.Top},
			{cs.SideWidths.Right, cs.SideColors.Right},
			{cs.SideWidths.Bottom, cs.SideColors.Bottom},
			{cs.SideWidths.Left, cs.SideColors.Left},
		}
		best := float32(0)
		var bc qui.Color
		for _, s := range sides {
			if s.w > best {
				best, bc = s.w, s.c
			}
		}
		if best > 0 {
			if bc.A == 0 {
				bc = cs.BorderColor
			}
			return best, bc, true
		}
	}
	return 0, qui.Color{}, false
}

// gatherCaptions returns the table's <caption> children above and below
// it, in document order: their computed caption-side, which the cascade
// gives them from any rule or from an ancestor (the property is
// inherited; css-tables-3 §caption-side-property).
func gatherCaptions(table *El, tableCS *ComputedStyle) (top, bottom []*El) {
	for _, k := range table.elementKids {
		if ke, ok := k.(*El); ok && ke.tag == "caption" {
			if ccs := table.childStyle(ke, tableCS); ccs != nil && ccs.CaptionBottom {
				bottom = append(bottom, ke)
			} else {
				top = append(top, ke)
			}
		}
	}
	return top, bottom
}

// colWidth is a resolved <col> width: px is meaningful only when has is true.
type colWidth struct {
	px  float32
	has bool
}

// gatherColWidths flattens <colgroup>/<col> (and bare <col>) into a per-column
// width list, honoring the `span` attribute. It reads the DOM Node mirror (not
// elementKids): <col> has display:none, so the static Render path prunes its
// El, but the parsed Node tree always retains it. Widths come from the `width`
// attribute or an inline `style` width — class-based CSS on <col> is not
// consulted (columns are resolved before their own cascade runs).
func gatherColWidths(table *El, tableCS *ComputedStyle) []colWidth {
	var out []colWidth
	add := func(n *Node) {
		span := min(spanAttrNode(n, "span"), maxColSpan)
		px, has := colWidthOfNode(n, tableCS)
		for i := 0; i < span; i++ {
			out = append(out, colWidth{px, has})
		}
	}
	if table.node == nil {
		return out
	}
	for _, c := range table.node.Children {
		if c.Type != ElementNode {
			continue
		}
		switch c.Tag {
		case "col":
			add(c)
		case "colgroup":
			hadCol := false
			for _, cc := range c.Children {
				if cc.Type == ElementNode && cc.Tag == "col" {
					add(cc)
					hadCol = true
				}
			}
			if !hadCol {
				add(c) // colgroup carrying its own span + width
			}
		}
	}
	return out
}

// spanAttrNode reads a span attribute off a DOM node, clamped to >= 1.
func spanAttrNode(n *Node, name string) int {
	if v, err := strconv.Atoi(strings.TrimSpace(n.AttrOr(name, ""))); err == nil && v > 1 {
		return v
	}
	return 1
}

// colWidthOfNode resolves a column's width from its `width` attribute or inline
// style. Percentages resolve against the table's declared width.
func colWidthOfNode(n *Node, tableCS *ComputedStyle) (float32, bool) {
	// The attribute is an HTML dimension (a bare number is px), not CSS.
	if w := htmlLength(n.AttrOr("width", ""), true); w != "" {
		if px, ok := resolveColLen(w, tableCS); ok {
			return px, true
		}
	}
	if st := n.AttrOr("style", ""); st != "" {
		if w := inlineDeclValue(st, "width"); w != "" {
			if px, ok := resolveColLen(w, tableCS); ok {
				return px, true
			}
		}
	}
	return 0, false
}

// resolveColLen parses a column length (px/em/%/bare number). Percentages use
// the table's declared content width as the reference.
func resolveColLen(s string, tableCS *ComputedStyle) (float32, bool) {
	if l := strings.ToLower(s); strings.Contains(l, "(") && strings.Contains(l, "%") {
		// A math function mixing in a percentage is auto for a column
		// (css-tables-3 §3.8.1, as Blink treats it).
		return 0, false
	}
	fs, ref := float32(16), float32(0)
	if tableCS != nil {
		if tableCS.FontSize > 0 {
			fs = tableCS.FontSize
		}
		if tableCS.HasWidth {
			ref = tableCS.Width
		}
	}
	return parseLength(s, fs, ref)
}

// inlineDeclValue returns the value of prop in an inline style string, or "".
func inlineDeclValue(style, prop string) string {
	for _, d := range parseDeclarations(style) {
		if strings.EqualFold(d.Property, prop) {
			return d.Value
		}
	}
	return ""
}

// gatherTableRows returns the <tr> elements of a table in document order,
// descending through thead/tbody/tfoot row groups.
func gatherTableRows(table *El, tableCS *ComputedStyle) []*El {
	var rows []*El
	var walk func(el *El, elCS *ComputedStyle)
	walk = func(el *El, elCS *ComputedStyle) {
		for _, k := range el.elementKids {
			ke, ok := k.(*El)
			if !ok || ke.isTextSeg() {
				continue
			}
			switch tableRole(el, ke, elCS) {
			case "table-row":
				rows = append(rows, ke)
			case "table-row-group":
				walk(ke, el.childStyle(ke, elCS))
			}
		}
	}
	walk(table, tableCS)
	return rows
}

// tableRole classifies a table descendant: "table-row", "table-row-group",
// "table-cell", "table-caption" or "". Tags decide (<tr>, <tbody>, <td>,
// <caption>); in web-compat mode so does the computed display, so CSS
// tables of <div>s build like HTML ones.
func tableRole(parent, ke *El, parentCS *ComputedStyle) string {
	if cs := parent.childStyle(ke, parentCS); cs != nil && (cs.Display == "none" ||
		parent.web() && (cs.Position == "absolute" || cs.Position == "fixed")) {
		// An absolutely positioned part is blockified out of the table
		// (CSS 2.1 §9.7): GitHub's diff tables carry a screen-reader-only
		// <thead class="sr-only"> that must not become a header row.
		return ""
	}
	switch ke.tag {
	case "tr":
		return "table-row"
	case "thead", "tbody", "tfoot":
		return "table-row-group"
	case "td", "th":
		return "table-cell"
	case "caption":
		return "table-caption"
	}
	if !parent.web() {
		return ""
	}
	kcs := parent.childStyle(ke, parentCS)
	if kcs == nil {
		return ""
	}
	switch kcs.Display {
	case "table-row":
		return "table-row"
	case "table-row-group", "table-header-group", "table-footer-group":
		return "table-row-group"
	case "table-cell":
		return "table-cell"
	case "table-caption":
		return "table-caption"
	}
	return ""
}

// isTableCell reports whether ke, a child of row tr, is a cell. The row's
// own style is approximated by the table's as the parent style: display
// is not inherited, so the classification does not depend on it.
func isTableCell(tr, ke *El, tableCS *ComputedStyle) bool {
	return !ke.isTextSeg() && tableRole(tr, ke, tableCS) == "table-cell"
}

// hasTableStructure reports whether a display:table element has rows or
// cells to lay out as a grid. One without (Wikipedia's thumbnail
// <figure>: an image link and a caption) is a single anonymous cell: it
// lays out as a shrink-to-fit block.
func hasTableStructure(e *El, cs *ComputedStyle) bool {
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok && !ke.isTextSeg() {
			switch tableRole(e, ke, cs) {
			case "table-row", "table-row-group", "table-cell":
				return true
			}
		}
	}
	return false
}

// maxColSpan is HTML's cap on colspan and <col span>: one malformed
// attribute must not allocate a billion grid tracks.
const maxColSpan = 1000

// spanAttr reads a colspan/rowspan attribute, clamped to a minimum of 1.
func spanAttr(e *El, name string) int {
	if v, err := strconv.Atoi(strings.TrimSpace(e.attrs[name])); err == nil && v > 1 {
		return v
	}
	return 1
}

// rowSpanAttr reads rowspan: 0 means "to the end of the row group", a
// missing or invalid value 1, and HTML caps it at 65534.
func rowSpanAttr(e *El) int {
	v, err := strconv.Atoi(strings.TrimSpace(e.attrs["rowspan"]))
	switch {
	case err != nil || v < 0:
		return 1
	case v > 65534:
		return 65534
	}
	return v
}

// tableSpacing maps CSS border-spacing to the gaps between cells: the
// horizontal (column) and vertical (row) spacing. One length sets both,
// two set them in that order (css-tables-3 §border-spacing-property).
// Defaults to 0 (author borders provide separation).
func tableSpacing(cs *ComputedStyle) (h, v float32) {
	val, ok := cs.raw["border-spacing"]
	if !ok {
		return 0, 0
	}
	f := strings.Fields(val)
	if len(f) == 0 || len(f) > 2 {
		return 0, 0
	}
	h, ok = parseLength(f[0], cs.FontSize, 0)
	if !ok || h < 0 {
		return 0, 0
	}
	v = h
	if len(f) == 2 {
		if v, ok = parseLength(f[1], cs.FontSize, 0); !ok || v < 0 {
			return 0, 0
		}
	}
	return h, v
}

// distributeExtraHeight raises the data rows' minimum heights so they
// share extra in proportion to their heights (evenly when they have
// none), whatever group they are in (css-tables-3 §3.10; WPT
// extra-height-given-to-all-row-groups).
func (t *tableLayout) distributeExtraHeight(g qui.GridLayout, heights []float32, extra float32) qui.GridLayout {
	g.Rows = append([]qui.GridTrack(nil), g.Rows...)
	var idx []int
	for i := range t.rows {
		if k := i + t.rowOffset; k < len(heights) && k < len(g.Rows) {
			idx = append(idx, k)
		}
	}
	var total float32
	for _, k := range idx {
		total += heights[k]
	}
	for _, k := range idx {
		add := extra / float32(len(idx))
		if total > 0 {
			add = extra * heights[k] / total
		}
		g.Rows[k].Min = max(g.Rows[k].Min, heights[k]+add)
	}
	return g
}

// HitTest: a table row or row group is never the hit target itself — only
// its cells are (Blink hit-tests table cells and the table, not the
// structural boxes between them).
func (e *El) HitTest(p qui.Point) qui.Widget {
	hit := e.Box.HitTest(p)
	if hit != nil && hit == qui.Widget(e) {
		if _, part := e.LayoutEngine.(tablePartLayout); part {
			return nil
		}
	}
	return hit
}

// baseline is a table's first (last) baseline: its first (last) row's,
// which its cells share (css-tables-3 §3.6: the table's baselines are its
// first and last rows'; Blink's RowBaselineTabulator). A row without a
// cell baseline uses its first cell's content-box bottom.
func (t *tableLayout) baseline(depth int, q baseReq) (float32, bool) {
	if len(t.rows) == 0 {
		return 0, false
	}
	row := 0
	if q.last {
		row = len(t.rows) - 1
	}
	var first *El
	for _, c := range t.cells {
		if c.row != row {
			continue
		}
		if first == nil {
			first = c.cell
		}
		if b, ok := boxBaseline(c.cell, depth+1, baseReq{central: q.central}); ok {
			return b, true
		}
	}
	if first == nil {
		return 0, false
	}
	// No cell has a baseline: the row's is the lowest content-box bottom
	// among its cells (css-tables-3 §3.10, as Blink synthesizes it).
	var low float32
	found := false
	for _, c := range t.cells {
		if c.row != row || c.rspan != 1 {
			continue
		}
		r := c.cell.Bounds().Inset(c.cell.Style().ContentInsets())
		if !found || r.Y+r.H > low {
			low, found = r.Y+r.H, true
		}
	}
	if !found {
		r := first.Bounds().Inset(first.Style().ContentInsets())
		low = r.Y + r.H
	}
	return low, true
}
