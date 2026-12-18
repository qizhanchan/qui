package qui

import (
	"slices"
	"sort"
	"time"
)

// ZIndexed is implemented by widgets carrying a CSS z-index. Containers paint
// children in ascending z-index (stable), so a higher z-index paints on top
// WITHOUT changing layout order. Absent → treated as 0.
type ZIndexed interface{ ZIndex() int }

func zIndexOf(w Widget) int {
	if z, ok := w.(ZIndexed); ok {
		return z.ZIndex()
	}
	return 0
}

// ChildrenInPaintOrder returns children reordered by ascending z-index
// (stable). When every z-index is 0 (the common case) the input slice is
// returned unchanged with no allocation.
func ChildrenInPaintOrder(children []Widget) []Widget {
	need := false
	for _, c := range children {
		if zIndexOf(c) != 0 {
			need = true
			break
		}
	}
	if !need {
		return children
	}
	out := make([]Widget, len(children))
	copy(out, children)
	sort.SliceStable(out, func(i, j int) bool { return zIndexOf(out[i]) < zIndexOf(out[j]) })
	return out
}

// Container holds child widgets and applies layout.
type Container struct {
	BaseWidget
	children     []Widget
	LayoutEngine Layout

	// OnHoverChange fires when the cursor enters or leaves this
	// container's bounds (i.e. any descendant in the hover path).
	// Useful for parent-driven reveal effects like a tab's close button
	// that should only appear while the tab is hovered. Optional.
	OnHoverChange func(hovering bool)
	hovering      bool

	// laidOut records the last completed Layout (see layoutCurrent).
	laidOut struct {
		rect    Rect
		version uint64
		epoch   measureEpoch
		win     *Window // laid out while attached to (Layout hooks act on attach)
		ok      bool
	}
}

// layoutCurrent reports whether laying the container out at rect would
// change nothing: the last Layout had the same rect, nothing in the subtree
// invalidated layout since (markLayoutDirty bumps the measure memo's
// version on every ancestor) and no global measure input changed. A
// relayout after a script edits one paragraph of a long page then walks
// the paragraph's ancestors and the boxes that moved, not every box.
func (c *Container) layoutCurrent(rect Rect) bool {
	l := &c.laidOut
	return l.ok && l.rect == rect && l.version == c.measureMemo.version &&
		l.win == c.window && l.epoch == currentMeasureEpoch() && !layoutCacheVerify.Load()
}

func NewContainer(layout Layout, children ...Widget) *Container {
	c := &Container{BaseWidget: NewBaseWidget(), LayoutEngine: layout}
	// Plain Containers should be correct by construction. Container
	// subclasses override this with SetSelf(outer) before adding children.
	c.SetSelf(c)
	c.SetChildren(children...)
	return c
}

// SetSelf updates the outer widget identity and repairs existing child parent
// links. This makes subclass construction order safe: children added before
// SetSelf(outer) no longer remain parented to the embedded Container.
func (c *Container) SetSelf(widget Widget) {
	if c == nil {
		return
	}
	c.assertUIThread("Container.SetSelf")
	oldParent := c.parentWidget()
	c.BaseWidget.SetSelf(widget)
	newParent := c.parentWidget()
	if oldParent == newParent {
		return
	}
	for _, child := range c.children {
		if child.Parent() == oldParent || child.Parent() == nil {
			child.SetParent(newParent)
		}
	}
}

// AddChild appends a child and wires its Parent() link back to this
// container. Uses Self() so subclassed containers (via SetSelf) are
// recorded as the parent rather than the embedded Container struct.
// Use this instead of mutating the child list directly so event
// dispatch can walk the tree upward.
//
// Also triggers InvalidateLayout — child count affects parent layout,
// so Window must re-Measure+Layout on the next frame. The child's own
// dirty flag is cleared because it's no longer its own root (the flag
// only matters on the topmost widget of a tree; mid-tree nodes never
// consulted it).
// AddChild appends child and reports whether it was accepted. A child
// already owned by an incompatible parent (or one that would create a
// cycle) is refused, which matters to callers that also keep a parallel
// index of the children (InlineBox.AddBox).
func (c *Container) AddChild(child Widget) bool {
	if child == nil {
		return false
	}
	c.assertUIThread("Container.AddChild")
	c.window.assertNotPainting("AddChild")
	if containsWidget(c.children, child) {
		return false
	}
	if !c.attachChild(child) {
		return false
	}
	c.children = append(c.children, child)
	c.InvalidateLayout()
	return true
}

// InsertChild inserts child at index, clamping index to the valid range.
// Existing children are moved instead of duplicated.
func (c *Container) InsertChild(index int, child Widget) {
	if child == nil {
		return
	}
	c.assertUIThread("Container.InsertChild")
	if existing := indexOfWidget(c.children, child); existing >= 0 {
		c.children = append(c.children[:existing], c.children[existing+1:]...)
		if existing < index {
			index--
		}
	} else {
		if !c.attachChild(child) {
			return
		}
	}
	if index < 0 {
		index = 0
	}
	if index > len(c.children) {
		index = len(c.children)
	}
	c.children = append(c.children, nil)
	copy(c.children[index+1:], c.children[index:])
	c.children[index] = child
	c.InvalidateLayout()
}

// SetChildren replaces the ordered child list while preserving children that
// remain present. Only removed subtrees are detached from their window; newly
// added subtrees receive parent/window wiring exactly once.
func (c *Container) SetChildren(children ...Widget) {
	if c == nil {
		return
	}
	c.assertUIThread("Container.SetChildren")
	if c.appendChildren(children) {
		return
	}
	// Membership goes through a set: a linear scan per child made this
	// O(n²), ~13 ms for a 1,350-row list on every append.
	next := make([]Widget, 0, len(children))
	inNext := make(map[Widget]struct{}, len(children))
	for _, child := range children {
		if child == nil {
			continue
		}
		if _, dup := inNext[child]; dup {
			continue
		}
		inNext[child] = struct{}{}
		next = append(next, child)
	}

	unchanged := len(next) == len(c.children)
	if unchanged {
		for i := range next {
			if next[i] != c.children[i] {
				unchanged = false
				break
			}
		}
	}

	oldChildren := append([]Widget(nil), c.children...)
	for _, old := range oldChildren {
		if _, kept := inNext[old]; !kept {
			c.detachChild(old)
		}
	}
	current := make(map[Widget]struct{}, len(c.children))
	for _, child := range c.children {
		current[child] = struct{}{}
	}
	for _, child := range next {
		if _, ok := current[child]; !ok {
			if !c.attachChild(child) {
				continue
			}
			continue
		}
		// Repair legacy/manual mutations without detaching a retained subtree.
		c.repairChild(child)
	}

	switch {
	case len(next) == 0:
		c.children = nil
	case cap(c.children) < len(next):
		c.children = make([]Widget, len(next))
	default:
		// A dropped child must not stay reachable through the array's
		// tail: a script DOM's removed subtree lived as long as the parent
		// it had left.
		if n := len(c.children); n > len(next) {
			clear(c.children[len(next):n])
		}
		c.children = c.children[:len(next)]
	}
	copy(c.children, next)
	if !unchanged {
		c.InvalidateLayout()
	}
}

// appendChildren is SetChildren's fast path for an unchanged list and an
// append (a DOM appendChild): children is the current list, possibly
// followed by new widgets not yet children here. Only those are attached —
// no sets. false when children is anything else.
func (c *Container) appendChildren(children []Widget) bool {
	n := len(c.children)
	if len(children) == n {
		// The same list again (a re-sync): keep it, only repairing
		// parent / window links as the slow path would.
		for i := 0; i < n; i++ {
			if children[i] != c.children[i] || children[i] == nil {
				return false
			}
		}
		for _, w := range c.children {
			c.repairChild(w)
		}
		return true
	}
	if len(children) < n {
		return false
	}
	for i := 0; i < n; i++ {
		if children[i] != c.children[i] {
			return false
		}
	}
	extra := children[n:]
	for i, w := range extra {
		if w == nil || w.Parent() == c.parentWidget() {
			return false
		}
		for _, v := range extra[:i] {
			if v == w {
				return false
			}
		}
	}
	for _, w := range extra {
		c.attachChild(w) // the list keeps it either way, as SetChildren does
		c.children = append(c.children, w)
	}
	c.InvalidateLayout()
	return true
}

// ClearChildren detaches every child subtree.
func (c *Container) ClearChildren() { c.SetChildren() }

// RemoveChild removes child from the container (by pointer identity),
// unwires its Parent() link, detaches the window subtree, and
// InvalidateLayout()s. No-op if child is nil or not found.
//
// Mirror of AddChild — the right primitive when callers were reaching
// directly into c.children to splice an item out. Does not call
// SetSelf or otherwise reset the child; it remains valid and can be
// AddChild'd elsewhere.
func (c *Container) RemoveChild(child Widget) {
	if child == nil {
		return
	}
	c.assertUIThread("Container.RemoveChild")
	if index := indexOfWidget(c.children, child); index >= 0 {
		c.RemoveChildAt(index)
	}
}

// RemoveChildAt removes and returns the child at index. Invalid indices
// return nil.
func (c *Container) RemoveChildAt(index int) Widget {
	if c == nil {
		return nil
	}
	c.assertUIThread("Container.RemoveChildAt")
	if index < 0 || index >= len(c.children) {
		return nil
	}
	child := c.children[index]
	c.ReleaseChildForTransfer(child)
	DetachWidgetTree(child)
	return child
}

// Children returns a snapshot of the current child order. Mutating the
// returned slice cannot bypass parent/window/invalidation wiring.
func (c *Container) Children() []Widget {
	if c == nil {
		return nil
	}
	c.assertUIThread("Container.Children")
	if len(c.children) == 0 {
		return nil
	}
	return append([]Widget(nil), c.children...)
}

func (c *Container) ChildCount() int {
	if c == nil {
		return 0
	}
	c.assertUIThread("Container.ChildCount")
	return len(c.children)
}

func (c *Container) ChildAt(index int) Widget {
	if c == nil {
		return nil
	}
	c.assertUIThread("Container.ChildAt")
	if index < 0 || index >= len(c.children) {
		return nil
	}
	return c.children[index]
}

// ChildList exposes children for framework tree walks (broadcastEvent,
// etc.). Returns the underlying slice, not a copy — callers must not
// mutate the result.
func (c *Container) ChildList() []Widget {
	c.assertUIThread("Container.ChildList")
	return c.children
}

func (c *Container) attachChild(child Widget) bool {
	return AdoptWidgetTree(child, c.parentWidget(), c.Window())
}

func (c *Container) repairChild(child Widget) {
	if child.Parent() != c.parentWidget() {
		child.SetParent(c.parentWidget())
	}
	if owner, ok := child.(interface{ Window() *Window }); !ok || owner.Window() != c.Window() {
		AttachWindowTree(child, c.Window())
	}
}

func (c *Container) detachChild(child Widget) {
	if child == nil {
		return
	}
	if child.Parent() == c.parentWidget() {
		c.ReleaseChildForTransfer(child)
	}
	DetachWidgetTree(child)
}

// ReleaseChildForTransfer removes child ownership without changing its window.
// AdoptWidgetTree uses this to make same-window reparenting atomic.
func (c *Container) ReleaseChildForTransfer(child Widget) bool {
	c.assertUIThread("Container.ReleaseChildForTransfer")
	index := indexOfWidget(c.children, child)
	if index < 0 {
		return false
	}
	c.children = slices.Delete(c.children, index, index+1) // zeroes the vacated slot
	if child.Parent() == c.parentWidget() {
		child.SetParent(nil)
	}
	c.InvalidateLayout()
	return true
}

func (c *Container) parentWidget() Widget {
	if self := c.Self(); self != nil {
		return self
	}
	return c
}

func containsWidget(children []Widget, target Widget) bool {
	return indexOfWidget(children, target) >= 0
}

func indexOfWidget(children []Widget, target Widget) int {
	for i, child := range children {
		if child == target {
			return i
		}
	}
	return -1
}

// inFlowChildren returns the children that participate in normal flow —
// dropping any marked OutOfFlow (CSS position:absolute/fixed), which the
// containing-block ancestor positions separately, and any Collapsed
// (CSS display:none), which generate no box at all. Returns c.children
// unchanged (no allocation) in the common case of no skipped children.
func (c *Container) inFlowChildren() []Widget {
	n := 0
	for _, ch := range c.children {
		if isOutOfFlow(ch) || isCollapsed(ch) {
			n++
		}
	}
	if n == 0 {
		return c.children
	}
	out := make([]Widget, 0, len(c.children)-n)
	for _, ch := range c.children {
		if !isOutOfFlow(ch) && !isCollapsed(ch) {
			out = append(out, ch)
		}
	}
	return out
}

// isOutOfFlow reports whether w is removed from normal flow.
func isOutOfFlow(w Widget) bool {
	f, ok := w.(interface{ OutOfFlow() bool })
	return ok && f.OutOfFlow()
}

// isCollapsed reports whether w generates no box (CSS display:none).
func isCollapsed(w Widget) bool {
	f, ok := w.(interface{ Collapsed() bool })
	return ok && f.Collapsed()
}

// establishesAbsCB reports whether w is a containing block for out-of-flow
// descendants (a positioned element).
func establishesAbsCB(w Widget) bool {
	e, ok := w.(interface{ EstablishesAbsContainingBlock() bool })
	return ok && e.EstablishesAbsContainingBlock()
}

// Measure returns the container's natural size, based on its children
// and LayoutEngine plus padding. Engines implementing LayoutMeasurer
// (all the built-in ones, and any custom engine that opts in) report a
// real intrinsic size; others fall back to `available` because we can't
// reason about them without more info.
//
// This intrinsic-size reporting is what makes Popup / ContextMenu /
// Select dropdowns size themselves correctly instead of ballooning
// to the full window.
func (c *Container) Measure(available Size) Size {
	c.assertUIThread("Container.Measure")
	padding := c.style.ContentInsets()
	// A max-width caps the width the content is laid out in, not just the
	// reported size: a wrapping row (flex-wrap) or wrapping text measured at
	// the full offer would report one line's height and then wrap into more
	// lines than that once clamped (CSS: max-width bounds the used width
	// BEFORE the content flows).
	if mw := widgetMaxSize(c).W; mw > 0 && available.W > mw {
		available.W = mw
	}
	// Out-of-flow (position:absolute/fixed) children don't contribute to the
	// container's intrinsic size — measure only in-flow children.
	children := c.inFlowChildren()
	if em, ok := c.LayoutEngine.(EmptyMeasurer); len(children) == 0 && !(ok && em.MeasuresEmpty()) {
		return Size{
			W: padding.Horizontal(),
			H: padding.Vertical(),
		}
	}
	padded := Size{
		W: available.W - padding.Horizontal(),
		H: available.H - padding.Vertical(),
	}
	if padded.W < 0 {
		padded.W = 0
	}
	if padded.H < 0 {
		padded.H = 0
	}
	if m, ok := c.LayoutEngine.(LayoutMeasurer); ok {
		// Built-in engines (Flex / Grid / Flow, by value or pointer) and any
		// custom engine implementing LayoutMeasurer report a real intrinsic
		// content size.
		content := m.Measure(children, padded)
		return Size{
			W: content.W + padding.Horizontal(),
			H: content.H + padding.Vertical(),
		}
	}
	// Engines that can't report a size keep the old "take all offered"
	// behavior.
	for _, child := range children {
		MeasureChild(child, padded)
	}
	return available
}

func (c *Container) Layout(rect Rect) {
	c.assertUIThread("Container.Layout")
	if c.layoutCurrent(rect) {
		return
	}
	// The version as the pass starts: an invalidation during it (a child
	// adjusting itself) leaves the record stale, so the next pass runs.
	version, epoch := c.measureMemo.version, currentMeasureEpoch()
	c.BaseWidget.Layout(rect)
	if c.LayoutEngine == nil {
		return
	}
	defer func() {
		c.laidOut.rect, c.laidOut.version, c.laidOut.epoch = rect, version, epoch
		c.laidOut.win, c.laidOut.ok = c.window, true
	}()
	// Border + padding: a border is part of the box, so children start
	// inside it (CSS) instead of under it.
	content := rect.Inset(c.style.ContentInsets())
	c.LayoutEngine.Apply(c.inFlowChildren(), content)
	c.recordStaticPositions(content)
	// If this container is a containing block (a positioned element, or the
	// root), position the out-of-flow descendants anchored to it now that its
	// box is known. The descendants were skipped by the flow above.
	if establishesAbsCB(c.selfOrContainer()) {
		// The containing block is the padding box: inside the border.
		c.layoutAbsoluteDescendants(rect.Inset(c.style.BorderInsets()))
	}
}

// selfOrContainer returns the subclass pointer (via SetSelf) when set, so
// flag checks read the outer widget's BaseWidget (El/Box embed Container).
func (c *Container) selfOrContainer() Widget {
	if s := c.Self(); s != nil {
		return s
	}
	return c
}

// layoutAbsoluteDescendants positions every out-of-flow descendant whose
// containing block is this container — its nearest positioned ancestor.
// The containing block is this container's padding box (cb, inside its
// border), against which percentage insets and sizes resolve too. Each
// descendant's AbsolutePosition anchors + explicit size drive placement,
// reusing the same axis solver AbsoluteLayout uses.
func (c *Container) layoutAbsoluteDescendants(cb Rect) {
	if m, ok := c.LayoutEngine.(AbsoluteSpaceMapper); ok {
		cb = m.AbsoluteSpace(cb)
	}
	prov, _ := c.LayoutEngine.(AbsoluteCBProvider)
	for _, ch := range c.collectAbsoluteDescendants(c.selfOrContainer()) {
		if prov != nil && ch.Parent() == c.selfOrContainer() {
			if r, ok := prov.AbsoluteContainingBlock(ch, cb); ok {
				// Auto insets place it at the area's start corner.
				if sp, ok := ch.(interface{ SetStaticPosition(Point) }); ok {
					sp.SetStaticPosition(Point{X: r.X, Y: r.Y})
				}
				placeAbsoluteInArea(ch, r)
				continue
			}
		}
		placeAbsolute(ch, cb)
	}
}

// StaticPositioner is implemented by a layout engine that decides its
// container's absolutely positioned children's static positions (a CSS
// flex container aligns one as its sole item). The point is the child's
// margin-box start corner; content is the container's content box.
type StaticPositioner interface {
	StaticPosition(child Widget, content Rect) (Point, bool)
}

// EmptyMeasurer is implemented by a layout engine whose content has a
// size without any children (a CSS grid's explicit tracks): Measure is
// asked even when the container has no in-flow children.
type EmptyMeasurer interface {
	MeasuresEmpty() bool
}

// AbsoluteSpaceMapper is implemented by a layout engine that lays its
// children out in a coordinate space other than its container's own (a
// writing-mode boundary, see widgets.Box.ChildMatrix): AbsoluteSpace maps
// the container's padding box into that space, where its out-of-flow
// descendants are placed.
type AbsoluteSpaceMapper interface {
	AbsoluteSpace(padding Rect) Rect
}

// AbsoluteCBProvider is implemented by a layout engine that gives its
// container's absolutely positioned children a containing block other than
// the padding box — a CSS grid's grid area (css-grid-2 §9.1). padding is
// the container's padding box.
type AbsoluteCBProvider interface {
	AbsoluteContainingBlock(child Widget, padding Rect) (Rect, bool)
}

// recordStaticPositions gives each out-of-flow child the position its
// hypothetical in-flow box would have (CSS 2.1 § 10.3.7): below the
// previous in-flow sibling at the content's start edge — or, for a box
// that was inline-level, on the line right after an inline-level previous
// sibling. Only flow layouts stack; in a flex / grid container the static
// position is the content box's start corner.
func (c *Container) recordStaticPositions(content Rect) {
	_, flow := c.LayoutEngine.(FlowLayout)
	if !flow {
		if fl, ok := c.LayoutEngine.(*FlowLayout); ok && fl != nil {
			flow = true
		}
	}
	var prev Widget
	for _, ch := range c.children {
		if isCollapsed(ch) {
			continue
		}
		if !isOutOfFlow(ch) {
			prev = ch
			continue
		}
		sp, ok := ch.(interface{ SetStaticPosition(Point) })
		if !ok {
			continue
		}
		if spr, ok := c.LayoutEngine.(StaticPositioner); ok {
			if p, ok := spr.StaticPosition(ch, content); ok {
				sp.SetStaticPosition(p)
				continue
			}
		}
		p := Point{X: content.X, Y: content.Y}
		if a, ok := ch.(interface{ StaticAnchor() Widget }); ok {
			if w := a.StaticAnchor(); w != nil {
				ab := w.Bounds()
				sp.SetStaticPosition(Point{X: ab.X, Y: ab.Y})
				continue
			}
		}
		if flow && prev != nil {
			pb := prev.Bounds()
			ie, hasEnd := prev.(interface{ InlineEnd() (Point, bool) })
			var end Point
			if hasEnd {
				end, hasEnd = ie.InlineEnd()
			}
			switch {
			case AbsolutePositionOf(ch).InlineStatic && hasEnd:
				p = end
			case AbsolutePositionOf(ch).InlineStatic && flowLevelOf(prev) == FlowInline:
				p = Point{X: pb.X + pb.W, Y: pb.Y}
			default:
				p.Y = pb.Y + pb.H
				if st := prev.Style(); st != nil {
					p.Y += st.Margin.Bottom
				}
			}
		}
		// The absolute placer adds margins to this static border position.
		sp.SetStaticPosition(p)
	}
}

// collectAbsoluteDescendants gathers out-of-flow widgets in root's subtree
// for which root is the containing block: it descends through in-flow
// children but stops at any nested containing block (which positions its own
// out-of-flow descendants) and at each out-of-flow widget it finds (which,
// being positioned, is itself a containing block for anything deeper).
func (c *Container) collectAbsoluteDescendants(root Widget) []Widget {
	var out []Widget
	var walk func(w Widget, isRoot bool)
	walk = func(w Widget, isRoot bool) {
		if !isRoot {
			if isCollapsed(w) {
				return // display:none — generates no box, even when positioned
			}
			if isOutOfFlow(w) {
				out = append(out, w)
				return // positioned → its own containing block for deeper abs
			}
			if establishesAbsCB(w) {
				return // nested containing block handles its own descendants
			}
		}
		cl, ok := w.(interface{ ChildList() []Widget })
		if !ok {
			return
		}
		for _, ch := range cl.ChildList() {
			walk(ch, false)
		}
	}
	walk(root, true)
	return out
}

func (c *Container) Draw(canvas Canvas) {
	c.assertUIThread("Container.Draw")
	self := Widget(c)
	if c.Self() != nil {
		self = c.Self()
	}
	if isWidgetEffectivelyHidden(self) || DrawSuppressed(self) {
		return
	}
	// Ask the canvas for its clip bounds. If we're in a dirty-region paint
	// (clipCanvas is the common case), skip our own background draw and
	// any child whose bounds don't intersect the clip — they can't
	// contribute visible pixels to this frame.
	var clip Rect
	if ca, ok := canvas.(ClipAware); ok {
		clip = ca.ClipBoundsLogical()
	}
	bounds := c.Bounds()
	drawSelf := clip.IsEmpty() || bounds.Intersects(clip)
	if drawSelf && c.style.Background.A > 0 {
		if c.style.Radius > 0 {
			canvas.FillRoundedRect(bounds, c.style.Radius, c.style.Background)
		} else {
			canvas.FillRect(bounds, c.style.Background)
		}
	}
	for _, child := range ChildrenInPaintOrder(c.children) {
		// PaintBounds (not Bounds) is what matters here — a child with
		// a shadow halo paints pixels OUTSIDE its layout rect, so
		// using Bounds() would skip the child whenever the dirty
		// region only intersects its halo. That cleared the menu's
		// right-edge shadow whenever a neighboring Button's hover
		// halo overlapped it, with no follow-up redraw.
		if isWidgetHidden(child) {
			continue // no painted subtree; bounds may intentionally be retained
		}
		if !clip.IsEmpty() && !PaintBoundsOf(child).Intersects(clip) {
			continue
		}
		child.Draw(canvas)
	}
}

// Handle is called by Window.dispatch during capture/target/bubble phases.
// Containers no longer cascade to children themselves — Window owns the
// tree traversal. The default implementation only translates the per-
// frame hover-path Enter/Leave events (which Window dispatches to every
// widget on the hit path, not just the leaf) into an OnHoverChange
// callback — enough to power "show controls on parent hover" patterns
// like Postman's per-tab close button without writing a custom widget.
func (c *Container) Handle(event Event) bool {
	c.assertUIThread("Container.Handle")
	me, ok := event.(MouseEvent)
	if !ok {
		return false
	}
	switch me.Type() {
	case EventMouseEnter:
		if !c.hovering {
			c.hovering = true
			if c.OnHoverChange != nil {
				c.OnHoverChange(true)
			}
		}
	case EventMouseLeave:
		if c.hovering {
			c.hovering = false
			if c.OnHoverChange != nil {
				c.OnHoverChange(false)
			}
		}
	}
	return false
}

// Hovering reports whether the cursor is currently inside this
// container's bounds (including any descendant). Read-only — toggled
// by qui's hover dispatch as Enter/Leave events arrive.
func (c *Container) Hovering() bool {
	c.assertUIThread("Container.Hovering")
	return c.hovering
}

func (c *Container) HitTest(p Point) Widget {
	c.assertUIThread("Container.HitTest")
	self := Widget(c)
	if c.Self() != nil {
		self = c.Self()
	}
	if isWidgetEffectivelyHidden(self) {
		return nil
	}
	if !c.Bounds().Contains(p) {
		return nil
	}
	children := ChildrenInPaintOrder(c.children)
	for i := len(children) - 1; i >= 0; i-- {
		// Hidden/collapsed children are not painted and must not intercept
		// pointer input. Leaf widgets override HitTest with a plain bounds
		// check, so filtering here (rather than relying on each override)
		// is what keeps a display:none Button from eating clicks at its
		// stale rect.
		if isWidgetHidden(children[i]) {
			continue
		}
		// A pointer-transparent target is discarded so the search continues
		// with the next sibling below in z-order and then with us — CSS
		// `pointer-events: none` letting the click through. Each nesting
		// level applies the same filter, so an opaque box containing a
		// transparent child still ends up the target itself.
		if hit := acceptHit(children[i].HitTest(p)); hit != nil {
			return hit
		}
	}
	// No child matched — we're the target. Return the outer widget
	// (if subclassed via SetSelf) so callers see the subclass pointer.
	if isWidgetPointerTransparent(self) {
		return nil // pass through to whatever is behind us
	}
	return self
}

// Tick propagates frame ticks to children. Returns the union of all
// dirty regions reported by descendants (empty if none).
func (c *Container) Tick(now time.Time) Rect {
	c.assertUIThread("Container.Tick")
	var dirty Rect
	for _, child := range c.children {
		if isCollapsed(child) {
			continue
		}
		dirty = dirty.Union(tickWidget(child, now))
	}
	return dirty
}

// flowLayout reports the container's layout engine when it is a FlowLayout
// (see flowHost / margin collapsing in layout_flow.go).
func (c *Container) flowLayout() (FlowLayout, bool) {
	switch l := c.LayoutEngine.(type) {
	case FlowLayout:
		return l, true
	case *FlowLayout:
		if l != nil {
			return *l, true
		}
	}
	return FlowLayout{}, false
}

func (c *Container) columnsLayout() bool {
	switch l := c.LayoutEngine.(type) {
	case ColumnsLayout:
		return true
	case *ColumnsLayout:
		return l != nil
	}
	return false
}
