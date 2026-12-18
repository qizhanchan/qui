package qui

// AnchorSide is a bitmask for AbsolutePosition.Anchor.
type AnchorSide int

const (
	AnchorLeft AnchorSide = 1 << iota
	AnchorTop
	AnchorRight
	AnchorBottom
)

// AbsolutePosition stores per-child anchor constraints.
type AbsolutePosition struct {
	Left, Top, Right, Bottom float32
	// Explicit size used when the corresponding axis isn't pinned at
	// both ends. Ignored otherwise (axis derives from parent edges).
	Width, Height float32
	Anchor        AnchorSide
	// *Pct are fractions of the containing block (CSS `left: 50%`,
	// `width: 20%`), used in place of the px field on their side / axis
	// when non-zero. A percentage size also gets the child's
	// Style.PctExtra (content-box padding + border).
	LeftPct, TopPct, RightPct, BottomPct float32
	WidthPct, HeightPct                  float32
	// InlineStatic marks a box whose display before blockification was
	// inline-level: its static position is on the current line (after the
	// inline content before it) rather than below it.
	InlineStatic bool
	// JustifySelf / AlignSelf are the box's self-alignment in its
	// inset-modified containing block (css-align-3 §6, css-position-3 §4),
	// resolved to physical sides; they apply on an axis with both insets
	// set. *Overflow is the safe / unsafe overflow mode.
	JustifySelf, AlignSelf         SelfAlign
	JustifyOverflow, AlignOverflow OverflowAlign
	// RTL: the containing block's inline direction is right to left — a
	// box of definite width with normal alignment and no auto margins sits
	// at the right (CSS 2.1 §10.3.7 over-constrained case).
	RTL bool
}

// SelfAlign is a box's self-alignment along one axis in physical terms
// (css-align-3 §6): justify-self / align-self of an absolutely positioned
// box, justify-self of a block-level box in normal flow.
type SelfAlign uint8

const (
	SelfAlignNormal  SelfAlign = iota // stretch an auto size; else the CB's start
	SelfAlignStretch                 // stretch an auto size; else the CB's start
	SelfAlignStart                   // left / top
	SelfAlignCenter
	SelfAlignEnd // right / bottom
)

// OverflowAlign is the overflow alignment mode of a SelfAlign
// (css-align-3 §4.4).
type OverflowAlign uint8

const (
	// OverflowAlignDefault: an absolutely positioned box that overflows
	// its inset-modified containing block is shifted to stay inside the
	// containing block, start edge first; a block in flow aligns safely.
	OverflowAlignDefault OverflowAlign = iota
	OverflowAlignSafe                // overflowing: align to the start
	OverflowAlignUnsafe              // align as asked
)

// absAxis carries one axis's alignment inputs into resolveAnchorAxisStatic.
type absAxis struct {
	align              SelfAlign
	overflow           OverflowAlign
	endIsNormal        bool // normal / stretch alignment of a definite size goes to the end (rtl inline axis)
	autoStart, autoEnd bool
	mStart, mEnd       float32 // resolved margins (already inside the distances)
}

func (pos AbsolutePosition) axes(w Widget, cb Rect) (x, y absAxis) {
	m := absoluteMargin(w, cb)
	x = absAxis{align: pos.JustifySelf, overflow: pos.JustifyOverflow, endIsNormal: pos.RTL, mStart: m.Left, mEnd: m.Right}
	y = absAxis{align: pos.AlignSelf, overflow: pos.AlignOverflow, mStart: m.Top, mEnd: m.Bottom}
	if s := w.Style(); s != nil {
		x.autoStart, x.autoEnd = s.MarginLeftAuto, s.MarginRightAuto
		y.autoStart, y.autoEnd = s.MarginTopAuto, s.MarginBottomAuto
	}
	return x, y
}

// absoluteRect resolves an out-of-flow box's border-box rect in the
// containing block cb, with (sx, sy) as its static position.
func absoluteRect(ch Widget, cb Rect, sx, sy float32) Rect {
	return absoluteRectPos(ch, AbsolutePositionOf(ch), cb, sx, sy)
}

func absoluteRectPos(ch Widget, pos AbsolutePosition, cb Rect, sx, sy float32) Rect {
	if r, ok := ch.(AnchorPositionResolver); ok {
		pos = r.ResolveAnchorPosition(pos, cb, Point{X: sx, Y: sy})
	}
	return AbsoluteRectWith(ch, pos, cb, Point{X: sx, Y: sy})
}

// AnchorPositionResolver is implemented by an out-of-flow widget placed
// against other widgets (CSS anchor positioning, css-anchor-position-1):
// each time it is placed — its containing block's layout, and for a fixed
// box every document scroll (PlaceFixed) — it returns pos with its
// anchor-relative insets resolved in cb's coordinates, having tried its
// position fallbacks (AbsoluteRectWith computes a candidate's rect).
// static is the margin-box static position.
type AnchorPositionResolver interface {
	ResolveAnchorPosition(pos AbsolutePosition, cb Rect, static Point) AbsolutePosition
}

// RectBetween maps r — a rect in from's coordinate space, the one its
// Bounds live in — into to's, through the window and unclipped: every
// scroll offset and transform between them (as a bounding rect, scale
// kept). An anchor's border box in a positioned box's containing block.
func RectBetween(from, to Widget, r Rect) Rect {
	if from == nil || to == nil {
		return r
	}
	a := mapToWindowClip(from, r, false, false)
	o := mapToWindowClip(to, Rect{W: 1, H: 1}, false, false)
	sx, sy := o.W, o.H
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	return Rect{X: (a.X - o.X) / sx, Y: (a.Y - o.Y) / sy, W: a.W / sx, H: a.H / sy}
}

// AbsoluteRectWith is the border-box rect an out-of-flow child gets in
// containing block cb with position pos and margin-box static position
// static — absolute placement without asking the child's
// AnchorPositionResolver.
func AbsoluteRectWith(ch Widget, pos AbsolutePosition, cb Rect, static Point) Rect {
	sx, sy := static.X, static.Y
	pos = pos.resolvedIn(cb, ch)
	ax, ay := pos.axes(ch, cb)
	minS, maxS := widgetMinSize(ch), widgetMaxSize(ch)
	x, w := resolveAnchorAxisStatic(pos.Anchor, AnchorLeft, AnchorRight,
		pos.Left, pos.Right, pos.Width, cb.X, cb.W, ch, true, sx, 0, ax)
	y, h := resolveAnchorAxisStatic(pos.Anchor, AnchorTop, AnchorBottom,
		pos.Top, pos.Bottom, pos.Height, cb.Y, cb.H, ch, false, sy,
		applyConstraints(Size{W: w}, minS, maxS).W, ay)
	clamped := applyConstraints(Size{W: w, H: h}, minS, maxS)
	return Rect{X: x, Y: y, W: clamped.W, H: clamped.H}
}

// RelativeSizeResolver defers percentage-dependent math until the containing
// block dimensions are available. Flags distinguish auto from explicit zero.
type RelativeSizeResolver interface {
	ResolveRelativeSize(Size) (size Size, width, height bool)
}

// RelativeMarginResolver resolves CSS margins against the containing block's
// width, including vertical percentage margins.
type RelativeMarginResolver interface {
	ResolveRelativeMargin(Size) Insets
}

func absoluteMargin(w Widget, cb Rect) Insets {
	if r, ok := w.(RelativeMarginResolver); ok {
		return r.ResolveRelativeMargin(Size{W: cb.W, H: cb.H})
	}
	if s := w.Style(); s != nil {
		return s.Margin
	}
	return Insets{}
}

// resolvedIn returns pos with its percentages resolved against the
// containing block cb, for child w.
func (pos AbsolutePosition) resolvedIn(cb Rect, w Widget) AbsolutePosition {
	pct := func(px *float32, frac, base float32) {
		if frac != 0 {
			*px = frac * base
		}
	}
	pct(&pos.Left, pos.LeftPct, cb.W)
	pct(&pos.Right, pos.RightPct, cb.W)
	pct(&pos.Top, pos.TopPct, cb.H)
	pct(&pos.Bottom, pos.BottomPct, cb.H)
	var extra Size
	if s := w.Style(); s != nil {
		extra = s.PctExtra
	}
	if pos.WidthPct != 0 {
		pos.Width = pos.WidthPct*cb.W + extra.W
	}
	if pos.HeightPct != 0 {
		pos.Height = pos.HeightPct*cb.H + extra.H
	}
	if r, ok := w.(RelativeSizeResolver); ok {
		s, hasW, hasH := r.ResolveRelativeSize(Size{W: cb.W, H: cb.H})
		if hasW {
			pos.Width = s.W
		}
		if hasH {
			pos.Height = s.H
		}
	}
	if s := w.Style(); s != nil && s.AspectRatio > 0 {
		in := s.ContentInsets()
		h, v := in.Horizontal(), in.Vertical()
		if s.AspectBorderBox {
			h, v = 0, 0
		}
		if pos.Width <= 0 && pos.Height > 0 && pos.Anchor&(AnchorLeft|AnchorRight) != (AnchorLeft|AnchorRight) {
			pos.Width = max(0, pos.Height-v)*s.AspectRatio + h
		}
		if pos.Height <= 0 && pos.Width > 0 && pos.Anchor&(AnchorTop|AnchorBottom) != (AnchorTop|AnchorBottom) {
			pos.Height = max(0, pos.Width-h)/s.AspectRatio + v
		}
	}
	m := absoluteMargin(w, cb)
	pos.Left += m.Left
	pos.Right += m.Right
	pos.Top += m.Top
	pos.Bottom += m.Bottom
	return pos
}

// AbsoluteLayout positions children by their AbsolutePosition anchors.
// Children without an Anchor bitmask set fall back to Measure at the
// parent origin — useful for mixing a few unconstrained widgets with
// anchored peers in the same container.
type AbsoluteLayout struct{}

func (AbsoluteLayout) Apply(children []Widget, bounds Rect) {
	for _, ch := range children {
		placeAbsolute(ch, bounds)
	}
}

// placeAbsolute lays out one out-of-flow child against containing block
// cb: insets anchor it, an axis without insets goes to the child's static
// position when one was recorded.
// placeAbsoluteInArea places an absolutely positioned box whose
// containing block is a grid area (css-grid-2 §10.1). In an axis whose
// insets are both auto its static-position rectangle is the area itself
// (css-align-3 §6.1): a start / center / end self-alignment places it
// there as if both insets were zero; normal puts it at the area's start
// edge (the end edge of an rtl inline axis).
func placeAbsoluteInArea(ch Widget, area Rect) {
	pos := AbsolutePositionOf(ch)
	fit := func(a SelfAlign) bool { return a == SelfAlignStart || a == SelfAlignCenter || a == SelfAlignEnd }
	if pos.Anchor&(AnchorLeft|AnchorRight) == 0 {
		if pos.RTL && pos.JustifySelf == SelfAlignNormal {
			pos.JustifySelf = SelfAlignEnd
		}
		if fit(pos.JustifySelf) {
			pos.Anchor |= AnchorLeft | AnchorRight
			pos.Left, pos.Right, pos.LeftPct, pos.RightPct = 0, 0, 0, 0
		}
	}
	if pos.Anchor&(AnchorTop|AnchorBottom) == 0 && fit(pos.AlignSelf) {
		pos.Anchor |= AnchorTop | AnchorBottom
		pos.Top, pos.Bottom, pos.TopPct, pos.BottomPct = 0, 0, 0, 0
	}
	sx, sy := area.X, area.Y
	m := absoluteMargin(ch, area)
	ch.Layout(absoluteRectPos(ch, pos, area, sx+m.Left, sy+m.Top))
}

func placeAbsolute(ch Widget, cb Rect) {
	sx, sy := cb.X, cb.Y
	if sp, ok := staticPositionOf(ch); ok {
		sx, sy = sp.X, sp.Y
	}
	m := absoluteMargin(ch, cb)
	ch.Layout(absoluteRect(ch, cb, sx+m.Left, sy+m.Top))
}

// resolveAnchorAxis computes position + size for one axis. When both
// anchors are pinned, the widget stretches between them. When only
// one is pinned, the explicit size (or Measure) is placed flush with
// that edge. When neither is pinned, the widget sits at the parent
// origin at its natural size.
func resolveAnchorAxis(anchor, startBit, endBit AnchorSide,
	startDist, endDist, explicit, parentStart, parentExtent float32,
	child Widget, widthAxis bool) (pos, size float32) {
	return resolveAnchorAxisStatic(anchor, startBit, endBit, startDist, endDist, explicit,
		parentStart, parentExtent, child, widthAxis, parentStart, 0, absAxis{})
}

// resolveAnchorAxisStatic is resolveAnchorAxis with the axis's static
// position: where the box goes when neither inset is set. usedW is the
// box's resolved width when sizing the height axis (its content is laid
// out at that width); 0 measures at the containing block's extent.
func resolveAnchorAxisStatic(anchor, startBit, endBit AnchorSide,
	startDist, endDist, explicit, parentStart, parentExtent float32,
	child Widget, widthAxis bool, static, usedW float32, al absAxis) (pos, size float32) {

	start := anchor&startBit != 0
	end := anchor&endBit != 0
	// An explicit 0 (width: 0 / height: 0) is a size, not auto: it is used
	// as is instead of measuring the content (css-position-3
	// §abspos-layout).
	zero := explicit <= 0 && (widthAxis && explicitZeroWidth(child) || !widthAxis && explicitZeroHeight(child))
	min := widgetMinSize(child)
	minAxis := min.H
	if widthAxis {
		minAxis = min.W
	}
	// max-width / max-height bound a single-anchored or unanchored box's
	// size BEFORE an end anchor places it: right: 0 with width: 85% and
	// max-width: 27rem sits flush right at 27rem, not at 85%'s left edge.
	if mx := widgetMaxSize(child); !(start && end) {
		maxAxis := mx.H
		if widthAxis {
			maxAxis = mx.W
		}
		if maxAxis > 0 && explicit > maxAxis {
			explicit = maxAxis
		}
	}

	switch {
	case start && end:
		return resolveInsetModified(startDist, endDist, explicit, zero, parentStart, parentExtent,
			child, widthAxis, usedW, al)
	case start:
		pos = parentStart + startDist
		size = explicit
		if size <= 0 && !zero {
			size = anchorMeasure(child, parentExtent, widthAxis, usedW)
		}
		if size < minAxis {
			size = minAxis
		}
	case end:
		size = explicit
		if size <= 0 && !zero {
			size = anchorMeasure(child, parentExtent, widthAxis, usedW)
		}
		if size < minAxis {
			size = minAxis
		}
		pos = parentStart + parentExtent - endDist - size
	default:
		// Neither anchor — the static position (the parent origin when
		// none was recorded) at the natural size.
		pos = static
		size = explicit
		if size <= 0 && !zero {
			size = anchorMeasure(child, parentExtent, widthAxis, usedW)
		}
		if size < minAxis {
			size = minAxis
		}
	}
	return pos, size
}

// resolveInsetModified solves an axis with both insets set (css-position-3
// §4.1 with css-align-3 §6): the inset-modified containing block runs from
// startDist to parentExtent-endDist (the distances include the margins).
// An auto size stretches under normal / stretch alignment and is
// fit-content otherwise; auto margins absorb any free space; otherwise the
// self-alignment places the box, with the overflow mode deciding what
// happens when it does not fit.
func resolveInsetModified(startDist, endDist, explicit float32, zero bool, parentStart, parentExtent float32,
	child Widget, widthAxis bool, usedW float32, al absAxis) (pos, size float32) {
	avail := max(parentExtent-startDist-endDist, 0)
	lo, hi := widgetMinSize(child).H, widgetMaxSize(child).H
	if widthAxis {
		lo, hi = widgetMinSize(child).W, widgetMaxSize(child).W
	}
	stretch := al.align == SelfAlignNormal || al.align == SelfAlignStretch
	autoSize := explicit <= 0 && !zero
	switch {
	case !autoSize:
		size = explicit
	case stretch:
		// An auto size takes the space; auto margins are then zero
		// (CSS 2.1 §10.3.7, §10.6.4).
		size = avail
	default:
		// fit-content: shrink-to-fit in the available space.
		if widthAxis {
			size = ShrinkToFit(child, avail)
		} else {
			size = anchorMeasure(child, avail, false, usedW)
		}
	}
	size = clampAxis(size, lo, hi)
	free := avail - size
	start := parentStart + startDist
	switch {
	case al.autoStart && al.autoEnd:
		if free >= 0 {
			return start + free/2, size
		}
		if widthAxis && al.endIsNormal {
			return start + free, size // CSS 2.1 §10.3.7: rtl keeps the right margin
		}
		return start, size
	case al.autoStart:
		return start + free, size
	case al.autoEnd:
		return start, size
	}
	var off float32
	switch al.align {
	case SelfAlignCenter:
		off = free / 2
	case SelfAlignEnd:
		off = free
	case SelfAlignNormal, SelfAlignStretch:
		if al.endIsNormal {
			off = free
		}
	}
	if free < 0 {
		switch al.overflow {
		case OverflowAlignSafe:
			off = 0 // the start edge: left / top, right in an rtl inline axis
			if al.endIsNormal {
				off = free
			}
		case OverflowAlignDefault:
			// Keep the margin box inside the containing block, its start
			// edge winning (css-align-3 §4.4 for absolutely positioned
			// boxes).
			// The box may still use an inset-modified containing block
			// that reaches outside the containing block.
			lo := min(parentStart, start-al.mStart)
			hiEdge := max(parentStart+parentExtent, start+avail+al.mEnd)
			p := start + off
			clampEnd := func() {
				if p+size+al.mEnd > hiEdge {
					p = hiEdge - size - al.mEnd
				}
			}
			clampStart := func() {
				if p-al.mStart < lo {
					p = lo + al.mStart
				}
			}
			if al.endIsNormal { // rtl: the right edge is the start edge
				clampStart()
				clampEnd()
			} else {
				clampEnd()
				clampStart()
			}
			return p, size
		}
	}
	return start + off, size
}

func anchorMeasure(child Widget, parentExtent float32, widthAxis bool, usedW float32) float32 {
	if widthAxis && shrinkToFitWidth(child) {
		return ShrinkToFit(child, parentExtent)
	}
	avail := Size{W: parentExtent, H: parentExtent}
	if !widthAxis && usedW > 0 {
		// The height of content laid out at the box's own width — not at
		// the containing block's HEIGHT taken as a width (a menu hung off
		// a 56px header item would wrap its text into a 56px column).
		avail.W = usedW
	}
	sz := MeasureChild(child, avail)
	if widthAxis {
		return sz.W
	}
	return sz.H
}
