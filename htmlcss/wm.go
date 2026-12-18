package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui"
)

// Writing modes (css-writing-modes-4).
//
// Layout runs in the logical space of a box's writing mode, as LayoutNG's
// algorithms do: in that space the inline axis is horizontal and the
// block axis runs downwards, so the flow / flex / grid / inline engines
// need no notion of vertical text. A box whose children's writing mode
// differs from its own (a writing-mode boundary, §7.3 orthogonal flows,
// or a vertical box inside a horizontal one) lays its children out in
// their space and maps it into its own with widgets.Box.ChildMatrix, the
// counterpart of LayoutNG's WritingModeConverter. Every element's
// physical properties (width, margin-left, top…) are expressed in the
// space its box is laid out in — its parent's writing mode — when it is
// computed (ComputedStyle.intoSpace); logical properties land there
// directly.

// wmMode is a used writing mode.
type wmMode uint8

const (
	wmHorizontal wmMode = iota // horizontal-tb
	wmVerticalRL               // vertical-rl
	wmVerticalLR               // vertical-lr
	wmSidewaysRL               // sideways-rl
	wmSidewaysLR               // sideways-lr
)

func parseWritingMode(v string) (wmMode, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "horizontal-tb", "lr", "lr-tb", "rl", "rl-tb":
		return wmHorizontal, true
	case "vertical-rl", "tb", "tb-rl":
		return wmVerticalRL, true
	case "vertical-lr":
		return wmVerticalLR, true
	case "sideways-rl":
		return wmSidewaysRL, true
	case "sideways-lr":
		return wmSidewaysLR, true
	}
	return 0, false
}

func (m wmMode) String() string {
	return [...]string{"horizontal-tb", "vertical-rl", "vertical-lr", "sideways-rl", "sideways-lr"}[m]
}

// vertical reports a vertical writing mode (the inline axis is vertical).
func (m wmMode) vertical() bool { return m != wmHorizontal }

// Side indices: top, right, bottom, left (CSS order).
const (
	sideTop = iota
	sideRight
	sideBottom
	sideLeft
)

// physSide maps a side of the mode's logical space (top = block-start,
// left = line-left) to the physical side it lands on.
func (m wmMode) physSide(t int) int {
	switch m {
	case wmVerticalRL, wmSidewaysRL:
		return [4]int{sideRight, sideBottom, sideLeft, sideTop}[t]
	case wmVerticalLR:
		return [4]int{sideLeft, sideBottom, sideRight, sideTop}[t]
	case wmSidewaysLR:
		return [4]int{sideLeft, sideTop, sideRight, sideBottom}[t]
	}
	return t
}

// linear is the linear part of the map from the mode's space to physical
// space (y downwards).
func (m wmMode) linear() qui.Matrix {
	switch m {
	case wmVerticalRL, wmSidewaysRL:
		return qui.Matrix{B: -1, C: 1} // (x, y) → (−y, x): a quarter turn clockwise
	case wmVerticalLR:
		return qui.Matrix{B: 1, C: 1} // (x, y) → (y, x): a transposition
	case wmSidewaysLR:
		return qui.Matrix{B: 1, C: -1} // (x, y) → (y, −x): a quarter turn anticlockwise
	}
	return qui.IdentityMatrix()
}

// mirrorsGlyphs reports a mode whose map to physical space is a
// reflection: text laid out in it is drawn flipped per line so its glyphs
// read rotated, not mirrored (vertical-lr: lines run left to right while
// the glyphs turn clockwise, as in vertical-rl).
func (m wmMode) mirrorsGlyphs() bool { return m == wmVerticalLR }

// spaceMap is the linear map from space `inner` to space `outer`.
func spaceMap(inner, outer wmMode) qui.Matrix {
	inv, _ := outer.linear().Invert()
	return inv.Concat(inner.linear())
}

func swapsAxes(m qui.Matrix) bool { return m.A == 0 }

func sideGet(in qui.Insets, s int) float32 {
	return [4]float32{in.Top, in.Right, in.Bottom, in.Left}[s]
}

// insetsInto re-expresses physical edge values in mode m's space.
func (m wmMode) insetsInto(p qui.Insets) qui.Insets {
	if m == wmHorizontal {
		return p
	}
	return qui.Insets{
		Top:    sideGet(p, m.physSide(sideTop)),
		Right:  sideGet(p, m.physSide(sideRight)),
		Bottom: sideGet(p, m.physSide(sideBottom)),
		Left:   sideGet(p, m.physSide(sideLeft)),
	}
}

// insetsOut is insetsInto's inverse: values in m's space to physical.
func (m wmMode) insetsOut(t qui.Insets) qui.Insets {
	if m == wmHorizontal {
		return t
	}
	var p [4]float32
	for s, v := range [4]float32{t.Top, t.Right, t.Bottom, t.Left} {
		p[m.physSide(s)] = v
	}
	return qui.Insets{Top: p[0], Right: p[1], Bottom: p[2], Left: p[3]}
}

func permute4[T any](m wmMode, v [4]T) [4]T {
	var out [4]T
	for t := range 4 {
		out[t] = v[m.physSide(t)]
	}
	return out
}

// cornerOf is the corner (TL, TR, BR, BL = 0..3) where physical sides a
// and b meet.
func cornerOf(a, b int) int {
	if a > b {
		a, b = b, a
	}
	switch {
	case a == sideTop && b == sideLeft:
		return 0
	case a == sideTop && b == sideRight:
		return 1
	case a == sideRight && b == sideBottom:
		return 2
	}
	return 3 // bottom, left
}

// permuteCorners maps physical corner values into m's space.
func permuteCorners[T any](m wmMode, v [4]T) [4]T {
	tCorner := [4][2]int{{sideTop, sideLeft}, {sideTop, sideRight}, {sideRight, sideBottom}, {sideBottom, sideLeft}}
	var out [4]T
	for c, sides := range tCorner {
		out[c] = v[cornerOf(m.physSide(sides[0]), m.physSide(sides[1]))]
	}
	return out
}

// vecInto maps a physical offset (a shadow's) into m's space.
func (m wmMode) vecInto(x, y float32) (float32, float32) {
	inv, _ := m.linear().Invert()
	p := inv.TransformPoint(qui.Point{X: x, Y: y})
	return p.X, p.Y
}

// intoSpace re-expresses the physical box properties of cs in the space of
// writing mode m: the space the box is laid out in. Logical properties
// were already mapped to physical ones for horizontal-tb at cascade time,
// so mapping the physical result maps them too. Idempotent per space.
func (cs *ComputedStyle) intoSpace(m wmMode) {
	if cs.space == m {
		return
	}
	if cs.space != wmHorizontal {
		cs.outOfSpace()
	}
	cs.space = m
	if m == wmHorizontal {
		return
	}
	cs.transpose(m, false)
}

// outOfSpace undoes intoSpace (back to physical).
func (cs *ComputedStyle) outOfSpace() {
	if cs.space == wmHorizontal {
		return
	}
	cs.transpose(cs.space, true)
	cs.space = wmHorizontal
}

func (cs *ComputedStyle) transpose(m wmMode, out bool) {
	ins := m.insetsInto
	if out {
		ins = m.insetsOut
	}
	cs.Padding = ins(cs.Padding)
	cs.Margin = ins(cs.Margin)
	cs.SideWidths = ins(cs.SideWidths)
	sc := [4]qui.Color{cs.SideColors.Top, cs.SideColors.Right, cs.SideColors.Bottom, cs.SideColors.Left}
	auto := [4]bool{cs.MarginTopAuto, cs.MarginRightAuto, cs.MarginBottomAuto, cs.MarginLeftAuto}
	inset := [4]float32{cs.Top, cs.Right, cs.Bottom, cs.Left}
	has := [4]bool{cs.HasTop, cs.HasRight, cs.HasBottom, cs.HasLeft}
	corners := [4]float32{cs.Corners.TL, cs.Corners.TR, cs.Corners.BR, cs.Corners.BL}
	if out {
		sc, auto, inset, has, cs.InsetPct = unpermute4(m, sc), unpermute4(m, auto), unpermute4(m, inset), unpermute4(m, has), unpermute4(m, cs.InsetPct)
		corners = unpermuteCorners(m, corners)
	} else {
		sc, auto, inset, has, cs.InsetPct = permute4(m, sc), permute4(m, auto), permute4(m, inset), permute4(m, has), permute4(m, cs.InsetPct)
		corners = permuteCorners(m, corners)
	}
	cs.SideColors = qui.SideColors{Top: sc[0], Right: sc[1], Bottom: sc[2], Left: sc[3]}
	cs.MarginTopAuto, cs.MarginRightAuto, cs.MarginBottomAuto, cs.MarginLeftAuto = auto[0], auto[1], auto[2], auto[3]
	cs.Top, cs.Right, cs.Bottom, cs.Left = inset[0], inset[1], inset[2], inset[3]
	cs.HasTop, cs.HasRight, cs.HasBottom, cs.HasLeft = has[0], has[1], has[2], has[3]
	cs.Corners = qui.CornerRadii{TL: corners[0], TR: corners[1], BR: corners[2], BL: corners[3]}
	if r := cs.borderRadii; r != nil {
		// Each corner's horizontal / vertical radius trade places too.
		x, y := r.x, r.y
		if out {
			x, y = unpermuteCorners(m, x), unpermuteCorners(m, y)
		} else {
			x, y = permuteCorners(m, x), permuteCorners(m, y)
		}
		cs.borderRadii = &borderRadiiSpec{x: y, y: x}
	}

	// The axes trade places (every mode but horizontal-tb is a quarter
	// turn or a transposition).
	cs.Width, cs.Height = cs.Height, cs.Width
	cs.HasWidth, cs.HasHeight = cs.HasHeight, cs.HasWidth
	cs.WidthPct, cs.HeightPct = cs.HeightPct, cs.WidthPct
	cs.WidthPctOffset, cs.HeightPctOffset = cs.HeightPctOffset, cs.WidthPctOffset
	cs.widthExpr, cs.heightExpr = cs.heightExpr, cs.widthExpr
	cs.MinWidth, cs.MinHeight = cs.MinHeight, cs.MinWidth
	cs.MaxWidth, cs.MaxHeight = cs.MaxHeight, cs.MaxWidth
	cs.MinWidthPct, cs.MinHeightPct = cs.MinHeightPct, cs.MinWidthPct
	cs.MaxWidthPct, cs.MaxHeightPct = cs.MaxHeightPct, cs.MaxWidthPct
	// Height has no keyword / calc-offset fields of its own: the width's
	// park on the height side while the box is in a vertical space.
	cs.WidthKeyword, cs.heightKeyword = cs.heightKeyword, cs.WidthKeyword
	cs.MinWidthKeyword, cs.minHeightKeyword = cs.minHeightKeyword, cs.MinWidthKeyword
	cs.MaxWidthKeyword, cs.maxHeightKeyword = cs.maxHeightKeyword, cs.MaxWidthKeyword
	cs.MinWidthPctOffset, cs.minHeightPctOffset = cs.minHeightPctOffset, cs.MinWidthPctOffset
	cs.MaxWidthPctOffset, cs.maxHeightPctOffset = cs.maxHeightPctOffset, cs.MaxWidthPctOffset
	if cs.AspectRatio > 0 {
		cs.AspectRatio = 1 / cs.AspectRatio
	}
	cs.OverflowClipX, cs.OverflowClipY = cs.OverflowClipY, cs.OverflowClipX

	vec := m.vecInto
	if out {
		vec = func(x, y float32) (float32, float32) {
			p := m.linear().TransformPoint(qui.Point{X: x, Y: y})
			return p.X, p.Y
		}
	}
	sh := func(s qui.ShadowStyle) qui.ShadowStyle {
		s.X, s.Y = vec(s.X, s.Y)
		return s
	}
	cs.Shadow = sh(cs.Shadow)
	cs.ExtraShadows = mapShadows(cs.ExtraShadows, sh)
	cs.TextShadows = mapShadows(cs.TextShadows, sh)
}

func mapShadows(in []qui.ShadowStyle, f func(qui.ShadowStyle) qui.ShadowStyle) []qui.ShadowStyle {
	if len(in) == 0 {
		return in
	}
	out := make([]qui.ShadowStyle, len(in))
	for i, s := range in {
		out[i] = f(s)
	}
	return out
}

func unpermute4[T any](m wmMode, v [4]T) [4]T {
	var out [4]T
	for t := range 4 {
		out[m.physSide(t)] = v[t]
	}
	return out
}

func unpermuteCorners[T any](m wmMode, v [4]T) [4]T {
	tCorner := [4][2]int{{sideTop, sideLeft}, {sideTop, sideRight}, {sideRight, sideBottom}, {sideBottom, sideLeft}}
	var out [4]T
	for c, sides := range tCorner {
		out[cornerOf(m.physSide(sides[0]), m.physSide(sides[1]))] = v[c]
	}
	return out
}

// rawIn reads a physical property from the declared values as it applies
// in the box's layout space: in a vertical space overflow-x names the
// physical overflow-y, min-width the physical min-height.
func (cs *ComputedStyle) rawIn(prop string) string {
	if cs.space.vertical() {
		if p, ok := axisSwapped[prop]; ok {
			prop = p
		}
	}
	return cs.raw[prop]
}

var axisSwapped = map[string]string{
	"overflow-x": "overflow-y", "overflow-y": "overflow-x",
	"min-width": "min-height", "min-height": "min-width",
	"max-width": "max-height", "max-height": "max-width",
	"width": "height", "height": "width",
}

// boxRelativeIn is parseBoxRelative in the box's layout space.
func (cs *ComputedStyle) boxRelativeIn(prop string, cbW float32) qui.Insets {
	return cs.space.insetsInto(parseBoxRelative(cs.raw, prop, cs.FontSize, cbW))
}

// wmLayout is the layout of a writing-mode boundary: it lays the
// children out with inner in their writing mode's space and maps that
// space into the box's own with the box's ChildMatrix.
type wmLayout struct {
	el    *El
	inner qui.Layout
	lin   qui.Matrix // children's space → the box's space (linear part)
}

func newWMLayout(e *El, inner qui.Layout, children, own wmMode) wmLayout {
	return wmLayout{el: e, inner: inner, lin: spaceMap(children, own)}
}

// inner rect: the content box in the children's space, at the same
// origin, its axes traded when the map is a quarter turn.
func (w wmLayout) innerRect(r qui.Rect) qui.Rect {
	if swapsAxes(w.lin) {
		r.W, r.H = r.H, r.W
	}
	return r
}

func (w wmLayout) innerSize(s qui.Size) qui.Size {
	if swapsAxes(w.lin) {
		s.W, s.H = s.H, s.W
	}
	return s
}

// matrix maps the children's space onto the content box c.
func (w wmLayout) matrix(c qui.Rect) qui.Matrix {
	t := w.innerRect(c)
	b := w.lin.TransformRect(t)
	m := w.lin
	m.TX, m.TY = c.X-b.X, c.Y-b.Y
	return m
}

func (w wmLayout) Apply(children []qui.Widget, bounds qui.Rect) {
	w.inner.Apply(children, w.innerRect(bounds))
	m := w.matrix(bounds)
	if cur := w.el.Box.ChildMatrix; cur == nil || *cur != m {
		w.el.Box.ChildMatrix = &m
		w.el.Invalidate()
	}
}

// fallbackInline is the available inline size of an orthogonal flow whose
// containing block leaves it indefinite: the initial containing block's
// size in that axis (css-writing-modes-4 §7.3).
func (w wmLayout) fallbackInline() float32 {
	vp := defaultViewport()
	if eng := w.el.engine; eng != nil {
		vp = eng.viewport()
	}
	if swapsAxes(w.lin) {
		return vp[1]
	}
	return vp[0]
}

// definiteInline is an orthogonal flow's specified inline size: its
// content-box height in the parent's space.
func (w wmLayout) definiteInline() (float32, bool) {
	cs := w.el.lastCS
	if cs == nil || !cs.HasHeight {
		return 0, false
	}
	if cs.BoxSizing == "border-box" {
		return max(cs.Height-w.el.Style().ContentInsets().Vertical(), 0), true
	}
	return cs.Height, true
}

func (w wmLayout) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	in := w.innerSize(avail)
	m, ok := w.inner.(qui.LayoutMeasurer)
	if !ok {
		return avail
	}
	if !swapsAxes(w.lin) {
		return w.innerSize(m.Measure(children, in))
	}
	// An orthogonal flow's inline size is fit-content within the available
	// inline space, the initial containing block's when indefinite
	// (css-writing-modes-4 §7.3).
	if h, ok := w.definiteInline(); ok && in.W <= 0 && !w.el.isFlexItem() {
		// A definite height in the parent's space is the flow's inline
		// size when the parent offers none (a flex container sizes its
		// items' main size itself, probing content sizes this way).
		out := m.Measure(children, qui.Size{W: h})
		out.W = h
		return w.innerSize(out)
	}
	if in.W <= 0 {
		in.W = w.fallbackInline()
	}
	inline := in.W
	if mx, ok := w.inner.(qui.MaxContentLayout); ok {
		maxC := mx.MaxContentWidth(children)
		minC := float32(0)
		if mn, ok := w.inner.(qui.MinContentLayout); ok {
			minC = mn.MinContentWidth(children)
		}
		inline = min(maxC, max(minC, in.W))
	}
	// The block size is the content's: the parent's inline space does not
	// bound it (a block container stretches only in its own inline axis).
	out := m.Measure(children, qui.Size{W: inline})
	out.W = inline
	return w.innerSize(out)
}

// blockExtent is the children's block size at the available inline size:
// an orthogonal flow's min- and max-content contribution in the box's own
// inline axis (css-writing-modes-4 §7.3).
func (w wmLayout) blockExtent(children []qui.Widget) float32 {
	m, ok := w.inner.(qui.LayoutMeasurer)
	if !ok {
		return 0
	}
	inline := w.fallbackInline()
	if h, ok := w.definiteInline(); ok {
		inline = h
	}
	return m.Measure(children, qui.Size{W: inline}).H
}

func (w wmLayout) MinContentWidth(children []qui.Widget) float32 {
	if swapsAxes(w.lin) {
		return w.blockExtent(children)
	}
	if m, ok := w.inner.(qui.MinContentLayout); ok {
		return m.MinContentWidth(children)
	}
	return 0
}

func (w wmLayout) MaxContentWidth(children []qui.Widget) float32 {
	if swapsAxes(w.lin) {
		return w.blockExtent(children)
	}
	if m, ok := w.inner.(qui.MaxContentLayout); ok {
		return m.MaxContentWidth(children)
	}
	return 0
}

func (w wmLayout) MeasuresEmpty() bool {
	em, ok := w.inner.(qui.EmptyMeasurer)
	return ok && em.MeasuresEmpty()
}

func (w wmLayout) StaticPosition(child qui.Widget, content qui.Rect) (qui.Point, bool) {
	t := w.innerRect(content)
	if sp, ok := w.inner.(qui.StaticPositioner); ok {
		if p, ok := sp.StaticPosition(child, t); ok {
			return p, true
		}
	}
	return qui.Point{X: t.X, Y: t.Y}, true
}

func (w wmLayout) AbsoluteSpace(padding qui.Rect) qui.Rect {
	if m := w.el.Box.ChildMatrix; m != nil {
		if inv, ok := m.Invert(); ok {
			return inv.TransformRect(padding)
		}
	}
	return w.innerRect(padding)
}

func (w wmLayout) AbsoluteContainingBlock(child qui.Widget, padding qui.Rect) (qui.Rect, bool) {
	if p, ok := w.inner.(qui.AbsoluteCBProvider); ok {
		return p.AbsoluteContainingBlock(child, padding)
	}
	return qui.Rect{}, false
}

// wmBoundary reports whether e's children are laid out in another
// writing mode's space than e's own box.
func (e *El) wmBoundary() bool {
	cs := e.lastCS
	return cs != nil && cs.WritingMode != cs.space
}

// applyWritingModeBoundary wraps e's layout engine in a wmLayout when e is
// a writing-mode boundary (and unwraps it when it no longer is). Engines
// that read the container's own style get it in the children's space.
func (e *El) applyWritingModeBoundary(cs *ComputedStyle) {
	if w, ok := e.LayoutEngine.(wmLayout); ok {
		e.LayoutEngine = w.inner
	}
	if cs == nil || cs.WritingMode == cs.space || e.LayoutEngine == nil || e.overflowScroll {
		if e.Box.ChildMatrix != nil {
			e.Box.ChildMatrix = nil
			e.Invalidate()
		}
		return
	}
	in := *cs
	in.intoSpace(cs.WritingMode)
	inner := e.LayoutEngine
	switch l := inner.(type) {
	case cssFlex:
		l.cs = &in
		inner = l
	case cssGrid:
		l.cs = &in
		inner = l
	}
	e.LayoutEngine = newWMLayout(e, inner, cs.WritingMode, cs.space)
	// Its positioned descendants live in the children's space: they are
	// placed and painted inside it.
	e.Box.StackingContext = true
	e.SetEstablishesAbsContainingBlock(true)
}

// orthogonalRoot reports a boundary whose children's inline axis is e's
// block axis: e's own width (or height) is its content's block size.
func (e *El) orthogonalRoot() bool {
	cs := e.lastCS
	return cs != nil && cs.WritingMode.vertical() != cs.space.vertical()
}

// wmToPhysical is the map from the space e's box is laid out in to
// physical (window) coordinates: the ChildMatrix of every writing-mode
// boundary above it. Scroll offsets and CSS transforms are not included.
func wmToPhysical(e *El) (qui.Matrix, bool) {
	m := qui.IdentityMatrix()
	found := false
	for w := e.Parent(); w != nil; w = w.Parent() {
		if p, ok := w.(*El); ok && p.Box.ChildMatrix != nil {
			m = p.Box.ChildMatrix.Concat(m)
			found = true
		}
	}
	return m, found
}

// physicalBounds is e's border box in physical coordinates (no scroll
// offsets or transforms).
func physicalBounds(e *El) qui.Rect {
	b := e.Bounds()
	if m, ok := wmToPhysical(e); ok {
		return m.TransformRect(b)
	}
	return b
}

// physicalInsets maps edge values of e's layout space to physical sides.
func (cs *ComputedStyle) physicalInsets(in qui.Insets) qui.Insets {
	return cs.space.insetsOut(in)
}

// selfStartFlips reports, per axis of the space the box is laid out in
// (x, y), whether the box's own start side in that axis (self-start,
// css-align-3 §4.1) is the far (right / bottom) edge: its own writing
// mode and direction decide, not its containing block's.
func (cs *ComputedStyle) selfStartFlips() (x, y bool) {
	r := spaceMap(cs.WritingMode, cs.space)
	inlineStart := qui.Point{X: -1}
	if cs.Direction == "rtl" {
		inlineStart.X = 1
	}
	blockStart := qui.Point{Y: -1}
	ix := r.TransformPoint(inlineStart) // linear: no translation
	bx := r.TransformPoint(blockStart)
	if swapsAxes(r) {
		return bx.X > 0, ix.Y > 0
	}
	return ix.X > 0, bx.Y > 0
}

// centralBaseline reports a box whose dominant baseline is central: a
// vertical writing mode with mixed or upright text orientation
// (css-inline-3 §dominant-baseline auto); sideways text keeps alphabetic.
func (cs *ComputedStyle) centralBaseline() bool {
	return cs != nil && (cs.WritingMode == wmVerticalRL || cs.WritingMode == wmVerticalLR) && !cs.SidewaysText
}

// flippedLines reports vertical-lr text on the alphabetic baseline: its
// line-over side is the block-end one, so in the box's logical space the
// baseline sits mirrored within each line (Blink IsFlippedLinesWritingMode).
func (cs *ComputedStyle) flippedLines() bool {
	return cs != nil && cs.WritingMode == wmVerticalLR && cs.SidewaysText
}

// isFlexItem reports an element whose parent is a flex container.
func (e *El) isFlexItem() bool {
	p := e.elParent
	if p == nil || p.lastCS == nil {
		return false
	}
	_, ok := p.LayoutEngine.(cssFlex)
	return ok || strings.HasSuffix(p.lastCS.Display, "flex")
}

// orthogonalInlineContributions is an orthogonal flow root's min- and
// max-content inline sizes as border-box heights in its parent's space;
// ok is false for other widgets and for a specified height.
func orthogonalInlineContributions(w qui.Widget) (lo, hi float32, ok bool) {
	e, isEl := w.(*El)
	if !isEl || e.lastCS == nil || e.lastCS.HasHeight || e.lastCS.HeightPct > 0 {
		return 0, 0, false
	}
	wl, isWM := e.LayoutEngine.(wmLayout)
	if !isWM || !swapsAxes(wl.lin) {
		return 0, 0, false
	}
	mx, ok1 := wl.inner.(qui.MaxContentLayout)
	mn, ok2 := wl.inner.(qui.MinContentLayout)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	kids := e.ChildList()
	ins := e.Style().ContentInsets().Vertical()
	lo, hi = mn.MinContentWidth(kids)+ins, mx.MaxContentWidth(kids)+ins
	st := e.Style()
	lo, hi = clampH(st, lo), clampH(st, max(hi, lo))
	return lo, hi, true
}
