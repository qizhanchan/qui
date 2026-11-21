package qui

// GridTrackKind labels how a track's size is computed.
type GridTrackKind int

const (
	GridFixed    GridTrackKind = iota // Size is literal pixels
	GridFraction                      // Size is the weight for fraction distribution
	GridAuto                          // size = max child Measure on this track
)

// GridTrack specifies a column or row. Construct via GridFixedTrack /
// GridFractionTrack / GridAutoTrack helpers for readability.
type GridTrack struct {
	Kind GridTrackKind
	Size float32 // pixels for Fixed, weight for Fraction, unused for Auto
	Min  float32 // optional floor after fraction / auto resolution
	// Max caps an Auto track (CSS fit-content(L), minmax(auto, L)); 0 = none.
	Max float32
	// AutoMin gives a Fraction track CSS's automatic minimum: it never
	// shrinks below its items' min-content size (a bare `1fr` is
	// minmax(auto, 1fr); minmax(0, 1fr) has no such floor).
	AutoMin bool
	// Pct makes a Fixed track a percentage (0–1] of the grid's content
	// size on its axis (CSS `25%`); where that size is indefinite the
	// track sizes as Auto.
	Pct float32
	// NoStretch marks an Auto track whose maximum is not `auto` (CSS
	// min-content, max-content, fit-content()): free space does not
	// stretch it (css-grid-2 §algo-stretch). An Auto track with a Max is
	// never stretched either.
	NoStretch bool
	// MinMax marks a track with an explicit minimum. An Auto track shrinks
	// to Min instead of its items' min-content floor. A Fixed track grows from
	// Min only as far as the free space allows, so tracks that overflow the
	// grid shrink back toward Min (repeat(4, minmax(0, 25%)) with a gap).
	MinMax bool
}

// GridRepeat is CSS repeat(auto-fill | auto-fit, tracks): Tracks repeat,
// starting at column At of GridLayout.Columns, as many times as fit the
// available width (at least once). Fit (auto-fit) collapses repetitions no
// item occupies.
type GridRepeat struct {
	At     int
	Tracks []GridTrack
	Fit    bool
}

// Convenience constructors.
func GridFixedTrack(pixels float32) GridTrack { return GridTrack{Kind: GridFixed, Size: pixels} }

func GridFractionTrack(weight float32) GridTrack { return GridTrack{Kind: GridFraction, Size: weight} }

func GridAutoTrack() GridTrack { return GridTrack{Kind: GridAuto} }

// GridItem is per-child grid placement data. Zero value = auto-place
// in row-major order with span 1×1. Set Col/Row via SetCell for
// explicit placement (the Explicit flag tells auto-placement to skip
// this entry); zero Col/Row with Explicit=false auto-places.
type GridItem struct {
	Col      int
	Row      int
	ColSpan  int // 0 or 1 = single-cell
	RowSpan  int // 0 or 1 = single-cell
	Explicit bool
	// ColOnly: Col is definite but the row is auto (CSS grid-column set,
	// grid-row auto) — auto-placement finds the row in that column.
	ColOnly bool
}

// SetCell is the canonical way to place a widget at an explicit grid
// cell. Sets Col, Row, and the Explicit flag together so zero-value
// (0, 0) placements don't get confused with unplaced widgets.
func (g *GridItem) SetCell(col, row int) {
	g.Col = col
	g.Row = row
	g.Explicit = true
}

// GridLayout arranges widgets in a grid with explicitly-sized tracks.
//
// Columns / Rows are the explicit grid. As in CSS, items placed beyond it
// — explicitly, or by auto-placement running out of rows — extend it with
// implicit tracks sized by AutoColumns / AutoRows (grid-auto-columns /
// grid-auto-rows), repeated in order; empty means auto-sized.
type GridLayout struct {
	Columns     []GridTrack
	Rows        []GridTrack
	AutoColumns []GridTrack
	AutoRows    []GridTrack
	ColGap      float32
	RowGap      float32
	// AutoRepeat, when set, inserts repeat(auto-fill/auto-fit) columns.
	AutoRepeat *GridRepeat
	// SizedItemsKeepSize lays an item with a declared width / height at
	// that size instead of stretching it over its area (CSS grid's
	// align/justify-self: normal). Tables leave it off: a cell always fills
	// its row.
	SizedItemsKeepSize bool
	// AlignContent distributes the row tracks inside a definite grid height.
	// JustifyContent distributes the column tracks inside the grid width
	// (CSS justify-content); its zero value packs them at the start, and
	// AlignContentStretch (CSS `normal` on a grid) grows the auto tracks.
	AlignContent   AlignContent
	JustifyContent AlignContent
	// Grid item alignment; default stretches auto-sized items on both axes.
	AlignItems, JustifyItems AlignCross
}

// expandRepeat resolves AutoRepeat against the available width.
func (l GridLayout) expandRepeat(children []Widget, availW float32) GridLayout {
	r := l.AutoRepeat
	if r == nil || len(r.Tracks) == 0 {
		return l
	}
	at := min(max(r.At, 0), len(l.Columns))
	var fixed float32
	for _, t := range l.Columns {
		fixed += gridTrackBase(t) + l.ColGap
	}
	var unit float32
	for _, t := range r.Tracks {
		unit += gridTrackBase(t) + l.ColGap
	}
	n := 1
	if unit > 0 && availW > 0 {
		n = max(1, int((availW-fixed+l.ColGap)/unit))
	}
	if r.Fit {
		// auto-fit: repetitions without items collapse; with every item
		// auto-placed in single cells that is simply the item count.
		items := 0
		for _, c := range children {
			gi := GridItemOf(c)
			if gi.Explicit || gi.ColSpan > 1 {
				items = -1
				break
			}
			items++
		}
		if items >= 0 {
			per := len(r.Tracks)
			n = max(1, min(n, (items+per-1)/per))
		}
	}
	n = min(n, gridMaxTracks/len(r.Tracks))
	cols := make([]GridTrack, 0, len(l.Columns)+n*len(r.Tracks))
	cols = append(cols, l.Columns[:at]...)
	for range n {
		cols = append(cols, r.Tracks...)
	}
	cols = append(cols, l.Columns[at:]...)
	g := l
	g.Columns = cols
	g.AutoRepeat = nil
	return g
}

// resolvePctTracks turns percentage tracks into pixels against avail, or
// into Auto tracks when avail is indefinite (0, or an intrinsic-size pass
// for columns). tracks is copied only when it holds one.
func resolvePctTracks(tracks []GridTrack, avail float32, columnAxis, pctDefinite bool) []GridTrack {
	var out []GridTrack
	for i, t := range tracks {
		if t.Pct <= 0 {
			continue
		}
		if out == nil {
			out = append([]GridTrack(nil), tracks...)
		}
		if avail > 0 && (!columnAxis || pctDefinite) {
			out[i].Kind, out[i].Size = GridFixed, t.Pct*avail
		} else {
			out[i].Kind, out[i].Size = GridAuto, 0
		}
		out[i].Pct = 0
	}
	if out == nil {
		return tracks
	}
	return out
}

// gridTrackBase is the size a track needs at least, for auto-repeat counts.
func gridTrackBase(t GridTrack) float32 {
	if t.Kind == GridFixed {
		return max(t.Size, t.Min)
	}
	return t.Min
}

// gridMaxTracks caps each axis of the implicit grid (CSS lets a UA clamp
// it): an item placed at line 1e6 is dropped rather than allocating a
// million tracks.
const gridMaxTracks = 10000

// implicitTrack is the i-th implicit track after the explicit ones.
func implicitTrack(pattern []GridTrack, i int) GridTrack {
	if len(pattern) == 0 {
		return GridAutoTrack()
	}
	return pattern[i%len(pattern)]
}

// withImplicit normalizes the children's placements, auto-places the rest
// and returns the grid extended by whatever implicit tracks they need.
func (l GridLayout) withImplicit(children []Widget) (GridLayout, []GridItem) {
	placements := make([]GridItem, len(children))
	nCols, rowEnd, autoRows := len(l.Columns), len(l.Rows), 0
	for i, ch := range children {
		p := GridItemOf(ch)
		p.ColSpan, p.RowSpan = max(p.ColSpan, 1), max(p.RowSpan, 1)
		placements[i] = p
		switch {
		case p.Explicit:
			nCols = max(nCols, p.Col+p.ColSpan)
			rowEnd = max(rowEnd, p.Row+p.RowSpan)
		case p.ColOnly:
			nCols = max(nCols, p.Col+p.ColSpan)
			autoRows += p.RowSpan
		default:
			nCols = max(nCols, p.ColSpan)
			autoRows += p.RowSpan
		}
	}
	g := l
	extend := func(tracks, pattern []GridTrack, n int) []GridTrack {
		if n <= len(tracks) {
			return tracks
		}
		out := append(make([]GridTrack, 0, n), tracks...)
		for i := len(tracks); i < n; i++ {
			out = append(out, implicitTrack(pattern, i-len(tracks)))
		}
		return out
	}
	g.Columns = extend(l.Columns, l.AutoColumns, min(nCols, max(gridMaxTracks, len(l.Columns))))
	// Room for every auto item on a row of its own; trimmed below.
	g.Rows = extend(l.Rows, l.AutoRows, min(rowEnd+autoRows, max(gridMaxTracks, len(l.Rows))))
	g.autoPlace(placements)
	used := len(l.Rows)
	for _, p := range placements {
		if p.Explicit {
			used = max(used, p.Row+p.RowSpan)
		}
	}
	g.Rows = g.Rows[:min(used, len(g.Rows))]
	return g, placements
}

// Apply resolves track sizes, determines each child's cell placement,
// and calls child.Layout with the computed rect.
//
// The child's final cell rect spans [colStart..colStart+colSpan-1]
// columns and [rowStart..rowStart+rowSpan-1] rows, including any
// col/row gaps internal to that span.
func (l GridLayout) Apply(children []Widget, bounds Rect) {
	l.ApplyWithRows(children, bounds, nil)
}

// ApplyWithRows also reports the resolved row bands. Table layout uses
// these for DOM geometry of rows and groups whose cells are hoisted onto
// the grid, including empty rows and rows crossed by spanning cells.
func (l GridLayout) ApplyWithRows(children []Widget, bounds Rect, rows func([]Rect)) {
	if len(children) == 0 {
		return
	}
	// Place every child (auto-placing the rest), growing implicit tracks.
	l = l.expandRepeat(children, bounds.W)
	l, placements := l.withImplicit(children)
	if len(l.Columns) == 0 || len(l.Rows) == 0 {
		return
	}

	// Resolve track sizes — Fixed/Auto first, then Fraction. Columns first,
	// so auto ROW heights can measure each cell at its resolved column width
	// (wrapping content reports its true multi-line height, matching Measure).
	colWidths := l.resolveTracks(l.Columns, bounds.W, l.ColGap,
		children, placements, true, nil, 0)
	rowHeights := l.resolveTracks(l.Rows, bounds.H, l.RowGap,
		children, placements, false, colWidths, l.ColGap)
	// Grow auto rows so multi-row-spanning children (e.g. table rowspan) fit.
	growAutoRowsForRowSpans(rowHeights, l.Rows, l.RowGap, colWidths, l.ColGap,
		children, placements)
	colStart := distributeGridContent(l.JustifyContent, l.Columns, colWidths, &l.ColGap,
		bounds.W-trackSpan(colWidths, l.ColGap, 0, len(colWidths)))
	rowStart := distributeGridContent(l.AlignContent, l.Rows, rowHeights, &l.RowGap,
		bounds.H-trackSpan(rowHeights, l.RowGap, 0, len(rowHeights)))
	if rows != nil {
		bands := make([]Rect, len(rowHeights))
		width := trackSpan(colWidths, l.ColGap, 0, len(colWidths))
		for i, height := range rowHeights {
			bands[i] = Rect{X: bounds.X + colStart, Y: bounds.Y + rowStart + trackOffset(rowHeights, l.RowGap, i), W: width, H: height}
		}
		rows(bands)
	}

	// Walk children and lay each out into its spanning cell rect.
	for i, ch := range children {
		p := placements[i]
		if !p.Explicit || p.Col < 0 || p.Row < 0 || p.Col >= len(l.Columns) || p.Row >= len(l.Rows) {
			continue
		}
		cellX := bounds.X + colStart + trackOffset(colWidths, l.ColGap, p.Col)
		cellY := bounds.Y + rowStart + trackOffset(rowHeights, l.RowGap, p.Row)
		cellW := trackSpan(colWidths, l.ColGap, p.Col, p.ColSpan)
		cellH := trackSpan(rowHeights, l.RowGap, p.Row, p.RowSpan)
		ch.Layout(gridItemRect(ch, Rect{X: cellX, Y: cellY, W: cellW, H: cellH}, l.SizedItemsKeepSize, l.JustifyItems, l.AlignItems))
	}
}

// distributeGridContent applies align-content / justify-content to one
// axis's resolved tracks given the free space left in the grid container
// (css-align-3 §align-justify-content, css-grid-2 §grid-align): stretch
// grows the tracks whose maximum is auto equally (§algo-stretch), the
// others offset the tracks (returned) or widen the gap. Without positive
// free space nothing moves.
func distributeGridContent(mode AlignContent, tracks []GridTrack, sizes []float32, gap *float32, free float32) (start float32) {
	if free <= 0 || len(sizes) == 0 {
		return 0
	}
	switch mode {
	case AlignContentStretch:
		var grow []int
		for i, tr := range tracks {
			if i < len(sizes) && tr.Kind == GridAuto && !tr.NoStretch && tr.Max <= 0 {
				grow = append(grow, i)
			}
		}
		for _, i := range grow {
			sizes[i] += free / float32(len(grow))
		}
	case AlignContentCenter:
		start = free / 2
	case AlignContentEnd:
		start = free
	case AlignContentSpaceBetween:
		if len(sizes) > 1 {
			*gap += free / float32(len(sizes)-1)
		}
	case AlignContentSpaceAround:
		extra := free / float32(len(sizes))
		start, *gap = extra/2, *gap+extra
	case AlignContentSpaceEvenly:
		extra := free / float32(len(sizes)+1)
		start, *gap = extra, *gap+extra
	}
	return start
}

// gridItemRect places a grid item in its cell: inside its margins, and
// stretched to fill what is left unless an auto margin on that axis sizes
// it to its content and takes the free space (margin: auto centres it).
// Min / max sizes still clamp it.
func gridItemRect(ch Widget, cell Rect, keepSize bool, justify, align AlignCross) Rect {
	s := ch.Style()
	if s == nil {
		return cell
	}
	m := s.Margin
	in := Rect{X: cell.X + m.Left, Y: cell.Y + m.Top, W: max(cell.W-m.Horizontal(), 0), H: max(cell.H-m.Vertical(), 0)}
	// With keepSize only an auto size stretches over the area (CSS grid's
	// align/justify-self: normal); a declared one — a percentage resolves
	// against the area — stays. Table cells (keepSize off) always fill.
	w, h := in.W, in.H
	var p Size
	if keepSize {
		if s.AlignSelf != AlignDefault {
			align = s.AlignSelf
		}
		if s.JustifySelf != AlignDefault {
			justify = s.JustifySelf
		}
		p = widgetPreferredSize(ch)
		if p.W == 0 && s.WidthPct > 0 && widthPctDefinite(ch) {
			p.W = s.pctWidth(s.WidthPct, in.W)
		}
		if p.H == 0 && s.HeightPct > 0 {
			p.H = s.pctHeight(s.HeightPct, in.H)
		}
	}
	if p.W > 0 || keepSize && explicitZeroWidth(ch) {
		w = p.W
	}
	if p.H > 0 || keepSize && explicitZeroHeight(ch) {
		h = p.H
	}
	if keepSize {
		if p.W == 0 && justify != AlignDefault && justify != AlignStretch {
			w = min(in.W, MaxContentWidth(ch))
		}
		if p.H == 0 && align != AlignDefault && align != AlignStretch {
			h = measureWithConstraints(ch, Size{W: w}).H
		}
	}
	autoX := s.MarginLeftAuto || s.MarginRightAuto
	autoY := s.MarginTopAuto || s.MarginBottomAuto
	if autoX || autoY {
		nat := measureWithConstraints(ch, Size{W: in.W})
		if autoX && p.W == 0 {
			w = min(nat.W, in.W)
		}
		if autoY && p.H == 0 {
			if autoX {
				nat = measureWithConstraints(ch, Size{W: w})
			}
			h = min(nat.H, in.H)
		}
	}
	sz := applyConstraints(Size{W: w, H: h}, widgetMinSize(ch), widgetMaxSize(ch))
	x, y := in.X, in.Y
	if keepSize && !autoX {
		switch justify {
		case AlignCenter:
			x += (in.W - sz.W) / 2
		case AlignEnd:
			x += in.W - sz.W
		}
	}
	if keepSize && !autoY {
		switch align {
		case AlignCenter:
			y += (in.H - sz.H) / 2
		case AlignEnd:
			y += in.H - sz.H
		}
	}
	if free := in.W - sz.W; autoX && free > 0 {
		switch {
		case s.MarginLeftAuto && s.MarginRightAuto:
			x += free / 2
		case s.MarginLeftAuto:
			x += free
		}
	}
	if free := in.H - sz.H; autoY && free > 0 {
		switch {
		case s.MarginTopAuto && s.MarginBottomAuto:
			y += free / 2
		case s.MarginTopAuto:
			y += free
		}
	}
	return Rect{X: x, Y: y, W: sz.W, H: sz.H}
}

// Measure returns the grid's intrinsic size for `avail`: columns are
// resolved against avail.W, then each Auto/Fraction row's height is the max
// natural height of the single-row-span children in it (measured at their
// resolved column width so wrapping content reports its true height), and
// Fixed rows keep their size. Without this, a grid measured with H<=0 (the
// ScrollView / FlowLayout content-measure path) reported `available` verbatim
// and every sibling laid out after the grid overflowed the measured content
// and became unreachable.
func (l GridLayout) Measure(children []Widget, avail Size) Size {
	if len(children) == 0 {
		return Size{}
	}
	if l.SizedItemsKeepSize && !widthPctDefinite(children[0]) {
		// A grid measured as an auto-basis flex item has an indefinite
		// inline size. Fraction tracks use its content, not the flex row's
		// offered width, before flexing assigns the final width.
		avail.W = l.MaxContentWidth(children)
	}
	gl, placements := l.expandRepeat(children, avail.W).withImplicit(children)
	if len(gl.Columns) == 0 || len(gl.Rows) == 0 {
		return Size{}
	}

	colWidths := gl.resolveTracks(gl.Columns, avail.W, gl.ColGap, children, placements, true, nil, 0)

	rowHeights := make([]float32, len(gl.Rows))
	for i, tr := range gl.Rows {
		if tr.Kind == GridFixed {
			rowHeights[i] = tr.Size
		}
	}
	// Content rows: measure single-row children at their real cell width.
	for ci, ch := range children {
		p := placements[ci]
		if !p.Explicit || p.Row < 0 || p.Row >= len(gl.Rows) || p.RowSpan != 1 {
			continue
		}
		if gl.Rows[p.Row].Kind == GridFixed {
			continue
		}
		cw := trackSpan(colWidths, gl.ColGap, p.Col, p.ColSpan)
		m := ch.Style().Margin
		nat := measureWithConstraints(ch, Size{W: max(cw-m.Horizontal(), 0), H: 0})
		nat.H += m.Vertical()
		if nat.H > rowHeights[p.Row] {
			rowHeights[p.Row] = nat.H
		}
	}
	// Grow auto rows so multi-row-spanning children fit (mirrors Apply).
	growAutoRowsForRowSpans(rowHeights, gl.Rows, gl.RowGap, colWidths, gl.ColGap,
		children, placements)
	for i, tr := range gl.Rows {
		if tr.Min > 0 && rowHeights[i] < tr.Min {
			rowHeights[i] = tr.Min
		}
	}

	var w float32
	for _, cw := range colWidths {
		w += cw
	}
	if len(colWidths) > 1 {
		w += gl.ColGap * float32(len(colWidths)-1)
	}
	var h float32
	for _, rh := range rowHeights {
		h += rh
	}
	if len(rowHeights) > 1 {
		h += gl.RowGap * float32(len(rowHeights)-1)
	}
	return Size{W: w, H: h}
}

// autoPlace fills in cells for non-Explicit placements via row-major
// scanning, respecting span sizes and already-occupied cells.
func (l GridLayout) autoPlace(placements []GridItem) {
	nCols, nRows := len(l.Columns), len(l.Rows)
	occupied := make([]bool, nCols*nRows)
	mark := func(col, row, colSpan, rowSpan int) {
		for r := row; r < row+rowSpan && r < nRows; r++ {
			for c := col; c < col+colSpan && c < nCols; c++ {
				if c >= 0 && r >= 0 {
					occupied[r*nCols+c] = true
				}
			}
		}
	}
	// First pass: mark all explicit placements.
	for _, p := range placements {
		if p.Explicit {
			mark(p.Col, p.Row, p.ColSpan, p.RowSpan)
		}
	}
	free := func(c, r, cs, rs int) bool {
		if c < 0 || c+cs > nCols || r+rs > nRows {
			return false
		}
		for rr := r; rr < r+rs; rr++ {
			for cc := c; cc < c+cs; cc++ {
				if occupied[rr*nCols+cc] {
					return false
				}
			}
		}
		return true
	}
	// Second pass (CSS Grid § 8.5, sparse): one cursor walks the grid in
	// row-major order. An item with a definite column moves the cursor to
	// that column (to the next row if the column is behind it) and down
	// until the item fits; a fully auto item takes the first free slot from
	// the cursor on.
	curR, curC := 0, 0
	for i := range placements {
		p := placements[i]
		if p.Explicit {
			continue
		}
		if p.ColOnly {
			if p.Col < curC {
				curR++
			}
			curC = p.Col
			for curR < nRows && !free(curC, curR, p.ColSpan, p.RowSpan) {
				curR++
			}
			if curR >= nRows {
				continue
			}
			placements[i].Row, placements[i].Explicit = curR, true
			mark(curC, curR, p.ColSpan, p.RowSpan)
			continue
		}
		for curR < nRows {
			if free(curC, curR, p.ColSpan, p.RowSpan) {
				placements[i].Col, placements[i].Row, placements[i].Explicit = curC, curR, true
				mark(curC, curR, p.ColSpan, p.RowSpan)
				curC += p.ColSpan
				break
			}
			curC++
			if curC+p.ColSpan > nCols {
				curC = 0
				curR++
			}
		}
	}
}

// resolveTracks returns resolved pixel sizes for each track on one axis.
// Fixed tracks keep their Size. Auto tracks measure single-cell (span=1)
// children that land in them and take the max. Fraction tracks then
// split whatever remains by weight.
// crossSizes/crossGap carry the already-resolved cross-axis track sizes so
// that auto ROW heights (columnAxis == false) measure each cell at its true
// column-span width — wrapping content then reports its real multi-line
// height. They are nil/0 for the column pass (max-content width is measured
// against avail).
func (l GridLayout) resolveTracks(tracks []GridTrack, avail, gap float32,
	children []Widget, placements []GridItem, columnAxis bool,
	crossSizes []float32, crossGap float32) []float32 {
	tracks = resolvePctTracks(tracks, avail, columnAxis, len(children) == 0 || widthPctDefinite(children[0]))
	sizes := make([]float32, len(tracks))
	used := gap * float32(len(tracks)-1) // total inter-track gaps
	var fractionSum float32
	// Flexible tracks start at their minimum before non-flexible tracks
	// grow toward their limits. Otherwise minmax(0, length) consumes space
	// that a neighbouring minmax(length, 1fr) already needs for its base.
	floors := make([]float32, len(tracks))
	var reserved float32
	for i, tr := range tracks {
		if tr.Kind == GridFraction {
			floors[i] = tr.Min
			if tr.AutoMin {
				floors[i] = max(floors[i], l.itemFloor(i, columnAxis, children, placements, crossSizes, crossGap))
			}
			reserved += floors[i]
		}
	}
	nonFlexAvail := max(avail-reserved, 0)

	// Pass 1: Fixed and Auto.
	for i, tr := range tracks {
		switch tr.Kind {
		case GridFixed:
			sizes[i] = tr.Size
			used += tr.Size
		case GridAuto:
			var max float32
			for ci, ch := range children {
				p := placements[ci]
				if columnAxis && (p.Col != i || p.ColSpan != 1) {
					continue
				}
				if !columnAxis && (p.Row != i || p.RowSpan != 1) {
					continue
				}
				if columnAxis {
					// An auto column is as wide as its widest item's
					// max-content size (shrunk below when space runs out).
					m := ch.Style().Margin
					if w := MaxContentWidth(ch) + m.Left + m.Right; w > max {
						max = w
					}
				} else {
					// Measure at the cell's resolved column-span width so
					// wrapping text contributes its true height.
					cw := trackSpan(crossSizes, crossGap, p.Col, p.ColSpan)
					m := ch.Style().Margin
					nat := measureWithConstraints(ch, Size{W: cw - m.Horizontal(), H: 0})
					nat.H += m.Vertical()
					if nat.H > max {
						max = nat.H
					}
				}
			}
			if tr.Max > 0 && max > tr.Max {
				max = tr.Max
			}
			sizes[i] = max
			used += max
		case GridFraction:
			fractionSum += tr.Size
		}
	}

	// Auto columns that overflow the available width shrink toward their
	// items' min-content widths (CSS: auto tracks only grow to max-content
	// with free space left over).
	if columnAxis && avail > 0 && used > nonFlexAvail {
		l.shrinkAutoColumns(tracks, sizes, used-nonFlexAvail, children, placements)
		used = gap * float32(len(tracks)-1)
		for i, tr := range tracks {
			if tr.Kind != GridFraction {
				used += sizes[i]
			}
		}
	}

	// minmax(min, length) tracks give back what overflows, down to min.
	if avail > 0 && used > nonFlexAvail {
		over := used - nonFlexAvail
		for range len(tracks) {
			n := 0
			for i, tr := range tracks {
				if tr.Kind == GridFixed && tr.MinMax && sizes[i] > tr.Min {
					n++
				}
			}
			if n == 0 || over <= 0.01 {
				break
			}
			per := over / float32(n)
			for i, tr := range tracks {
				if tr.Kind == GridFixed && tr.MinMax && sizes[i] > tr.Min {
					d := min(per, sizes[i]-tr.Min)
					sizes[i] -= d
					used -= d
					over -= d
				}
			}
		}
	}

	// Pass 2: Fraction. A track whose floor exceeds its share is frozen
	// at the floor and the rest is shared again (CSS "find the size of
	// an fr").
	if fractionSum > 0 {
		remaining := max(avail-used, 0)
		frozen := make([]bool, len(tracks))
		// css-grid-2 §algo-find-fr-size: a flex factor sum below 1 counts
		// as 1, so `.5fr` alone takes half the leftover space, not all.
		for range len(tracks) + 1 {
			if fractionSum <= 0 {
				break
			}
			per := remaining / max(fractionSum, 1)
			changed := false
			for i, tr := range tracks {
				if tr.Kind == GridFraction && !frozen[i] && floors[i] > per*tr.Size {
					frozen[i], changed = true, true
					sizes[i] = floors[i]
					remaining = max(remaining-floors[i], 0)
					fractionSum -= tr.Size
				}
			}
			if !changed {
				break
			}
		}
		for i, tr := range tracks {
			if tr.Kind == GridFraction && !frozen[i] && fractionSum > 0 {
				sizes[i] = remaining * tr.Size / max(fractionSum, 1)
			}
		}
	}

	// Apply per-track Min after resolution.
	for i, tr := range tracks {
		if tr.Min > 0 && sizes[i] < tr.Min {
			sizes[i] = tr.Min
		}
	}
	return sizes
}

// itemFloor is the automatic minimum of track i: the largest min-content
// width (columns) or content height (rows) of its single-span items.
func (l GridLayout) itemFloor(i int, columnAxis bool, children []Widget, placements []GridItem,
	crossSizes []float32, crossGap float32) float32 {
	var floor float32
	for ci, ch := range children {
		p := placements[ci]
		if columnAxis {
			if p.Col != i || p.ColSpan != 1 {
				continue
			}
			m := ch.Style().Margin
			floor = max(floor, MinContentWidth(ch)+m.Left+m.Right)
		} else {
			if p.Row != i || p.RowSpan != 1 {
				continue
			}
			cw := trackSpan(crossSizes, crossGap, p.Col, p.ColSpan)
			floor = max(floor, measureWithConstraints(ch, Size{W: cw, H: 0}).H)
		}
	}
	return floor
}

// shrinkAutoColumns takes overflow back from auto columns, proportionally
// to how far each sits above its items' min-content floor.
func (l GridLayout) shrinkAutoColumns(tracks []GridTrack, sizes []float32, overflow float32,
	children []Widget, placements []GridItem) {
	floors := make([]float32, len(tracks))
	var slack float32
	for i, tr := range tracks {
		if tr.Kind != GridAuto {
			continue
		}
		floors[i] = min(l.itemFloor(i, true, children, placements, nil, 0), sizes[i])
		if tr.MinMax {
			floors[i] = min(tr.Min, sizes[i])
		}
		slack += sizes[i] - floors[i]
	}
	if slack <= 0 {
		return
	}
	take := min(overflow, slack)
	for i, tr := range tracks {
		if tr.Kind == GridAuto {
			sizes[i] -= take * (sizes[i] - floors[i]) / slack
		}
	}
}

// growAutoRowsForRowSpans grows Auto rows so a multi-row-spanning child fits
// within its spanned rows (CSS grid span distribution). resolveTracks sizes
// tracks only from single-span children, so a rowspan cell taller than the sum
// of its spanned rows would otherwise overflow. For each such cell, measured at
// its resolved column-span width, any deficit over the current spanned-row
// extent (+ internal gaps) is split equally across the spanned Auto rows.
// Fixed/Fraction rows are left untouched.
func growAutoRowsForRowSpans(rowHeights []float32, rowTracks []GridTrack, rowGap float32,
	colWidths []float32, colGap float32, children []Widget, placements []GridItem) {
	for ci, ch := range children {
		p := placements[ci]
		if p.RowSpan < 2 || p.Row < 0 || p.Row >= len(rowTracks) {
			continue
		}
		end := p.Row + p.RowSpan
		if end > len(rowTracks) {
			end = len(rowTracks)
		}
		cur := rowGap * float32(end-p.Row-1)
		var autoRows []int
		for i := p.Row; i < end; i++ {
			cur += rowHeights[i]
			if rowTracks[i].Kind == GridAuto {
				autoRows = append(autoRows, i)
			}
		}
		if len(autoRows) == 0 {
			continue // no flexible row to absorb the overflow
		}
		cw := trackSpan(colWidths, colGap, p.Col, p.ColSpan)
		nat := measureWithConstraints(ch, Size{W: cw, H: 0})
		if nat.H <= cur {
			continue
		}
		share := (nat.H - cur) / float32(len(autoRows))
		for _, i := range autoRows {
			rowHeights[i] += share
		}
	}
}

// trackOffset sums track sizes + gaps up to (but not including) idx.
func trackOffset(sizes []float32, gap float32, idx int) float32 {
	var off float32
	for i := 0; i < idx; i++ {
		off += sizes[i] + gap
	}
	return off
}

// trackSpan returns the total extent of `span` tracks starting at idx,
// including internal gaps between those tracks.
func trackSpan(sizes []float32, gap float32, idx, span int) float32 {
	if idx < 0 || idx >= len(sizes) {
		return 0
	}
	end := idx + span
	if end > len(sizes) {
		end = len(sizes)
	}
	var total float32
	for i := idx; i < end; i++ {
		total += sizes[i]
	}
	total += gap * float32(end-idx-1)
	return total
}
