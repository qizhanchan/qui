package htmlcss

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/svg"
	"github.com/qizhanchan/qui/widgets"
	"weak"
)

// El is the retained, restyleable HTML element widget — the ONE widget
// assembly of the html-css engine. The reactive layer (reactive/html)
// mounts Els directly; the one-shot Render path compiles a parsed DOM
// into a static El tree (static.go). An El persists for the lifetime of
// its element and recomputes + re-applies its CSS in place when its
// tag/class/attrs/text/children change — fine-grained reconcile, keyed
// lists, and signal binding all ride on this.
//
// El embeds widgets.Box, so it already paints CSS box decorations from
// Style and supports Hover/Focus/Active/Transform/gradient/ClipChildren/
// relative-position offsets. On top of that El owns:
//   - a backing *Node mirror kept in sync with the live tree, so the
//     existing selector cascade (computeNode) matches against it verbatim;
//   - an internally-managed text Label (for text leaves) or widgets.Input
//     (for <input>), so a text/editable leaf never collides with the
//     reactive-managed element-child list.
type El struct {
	widgets.Box

	// What few elements ever set lives in side structs allocated on the
	// first write (el_rare.go): event handlers, form-control state,
	// images, shadow trees, generated content, scrolling, and the rarer
	// layout state. Read through e.ev() … e.lay(), write through
	// e.evMut() … e.layMut(). A page is mostly inline spans and text
	// nodes that use none of it: inline, these fields were over half of
	// an element.
	evp    *elEv
	ctlp   *elCtl
	mediap *elMedia
	sdomp  *elSdom
	genp   *elGen
	scrp   *elScr
	layp   *elLay

	// scriptData: ScriptData.
	scriptData any

	// inPrefKW guards PreferredSize against re-entry while it measures the
	// content for a width sizing keyword.
	inPrefKW bool
	// paintHidden carries visibility: hidden from the first paint phase of
	// a walked-through element to its later ones (paint.go).
	paintHidden bool
	// pctPadding is the padding its parent last resolved from percentages.
	pctPadding qui.Insets
	// cbWidth is its containing block's width as its parent last laid it
	// out (0 before that): what an inline replaced element's percentage
	// max-width refers to, not the room left on its line.
	cbWidth float32

	tag   string
	attrs map[string]string // id, class, style, href, type, placeholder, value…
	// attrOrder is attrs' keys in insertion order (the DOM's attribute
	// order: getAttributeNames, outerHTML).
	attrOrder []string
	// attrMu guards the attrs MAP ONLY, and only against the one reader
	// that is not on the main goroutine: the AX / DOM introspection surface
	// (Role, AccessibleName, inspect.go), which an agent HTTP handler walks
	// while the app keeps rendering. A re-render rewrites attributes
	// (SetManagedAttrs) on every frame, so an unguarded walk hit "concurrent
	// map read and map write" — a fatal error, not a data race Go recovers
	// from. Everything else touching attrs runs on the main goroutine and
	// stays lock-free; only writers take the write lock.
	attrMu sync.RWMutex
	text   string
	engine *StyleEngine
	// folded: this inline element is folded into an ancestor's inline run
	// (appendInlineChild), which owns its content — atomic children such as
	// a <label>'s checkbox are boxes in that run, so this element must not
	// adopt them into a run of its own.
	folded bool
	// blockInInline: this display:inline element contains block-level
	// children, so (CSS 2.1 § 9.2.1.1) it splits its line around them. It
	// is laid out as a block in its parent's flow — the anonymous line
	// boxes around a lone block hold nothing and take no height.
	blockInInline bool
	// staticLayer: the box is a static layer with a standing compositor
	// curve (syncStaticLayer).
	staticLayer bool
	// floats is the float bookkeeping of this element's flow layout.
	floats *qui.FloatState
	node   *Node // mirror used for selector matching / cascade

	// elParent is the adopting parent element (set by the parent's
	// SetElementChildren, cleared on Unmount). It is the ELEMENT-tree
	// parent, which the widget Parent() chain cannot stand in for: an
	// inline-flowed or scroll-hosted child's widget parent is the
	// InlineBox / scroll inner box, not the parent El. The engine's
	// scoped restyle resolves each dirty element's impact scope from it.
	elParent *El
	// styleParent is the element a top-level (portal) element inherits
	// from and matches ancestor selectors through — set by SetStyleParent;
	// styleKids is the reverse set, restyled along with this element.
	styleParent *El
	styleKids   map[*El]bool
	// styledPass is the StyleEngine pass that last styled this element
	// (Restyle uses it to find style-linked roots no walk reached).
	styledPass int
	// styledIn is the parent element at that styling: a child adopted by
	// a different parent needs restyling even though it has a style.
	styledIn *El
	// orphan: the element has been out of any parent (created, or removed)
	// since it was last adopted. A script DOM does not style a subtree out
	// of the document (Chromium computes no style for a disconnected
	// node), so whatever changed in it meanwhile went unrecorded: adopting
	// an orphan restyles its whole subtree.
	orphan bool
	// structRel: a structural rule concerned this element at that styling
	// (see StyleEngine.markDirty).
	structRel bool

	elementKids []qui.Widget // element children set by the reactive layer
	textLabel   *widgets.Label

	// Inline formatting contexts: when the content mixes text with inline
	// element children (see buildFlow), consecutive inline-level children
	// are grouped into anonymous runs — each run an InlineBox where
	// foldable inline elements become styled text spans (word-level wrap,
	// shared baselines) and everything else rides along as an atomic
	// inline box — while block-level children stack between the runs.
	// flowKids is the arranged child list (nil = plain block path);
	// inlinePool reuses InlineBox instances across restyles so their tree
	// position stays stable.
	flowKids   []qui.Widget
	inlinePool []*widgets.InlineBox
	// anim holds the running CSS transitions / animations (anim.go).
	anim *elAnimations

	// cascadeParent is the parent style the last cascade of this element
	// inherited from (invalidation sets compare it with the next one).
	cascadeParent *ComputedStyle

	// onScroll / smoothScroll: scroll_position.go.
	onScroll       func()
	overflowScroll bool

	// textStateActive is set when a :hover/:focus/:active variant changes
	// the text color or decoration, so Draw swaps the label/marker/icon
	// typography to match the box's current interactive state.
	textStateActive bool
	// focusWithinOnly: the focused variant comes only from :focus-within
	// rules, which never make the element itself focusable.
	focusWithinOnly bool
	// visibleDesc marks a visibility: hidden element with a visible
	// descendant, which it must still draw.
	visibleDesc bool
	// kidHint is the element's last known index in its parent's
	// elementKids (KidIndex).
	kidHint int
	// hidden is set when computed visibility is hidden — the element keeps its
	// layout box (unlike display:none) but paints nothing (self + subtree).
	// This is the RESTING value; Draw resolves the effective visibility per
	// frame (effectiveHidden) so a :hover / ancestor-:hover variant can flip
	// it — e.g. `.row:hover .del { visibility: visible }` reveals the delete
	// icon while the row is hovered, and hides it again on leave.
	hidden bool
	// displayNone is set when the computed `display` is none — the element
	// renders nothing and measures to zero (runtime toggle; the static
	// Render path also prunes display:none subtrees at compile time).
	displayNone bool

	lastCS *ComputedStyle
}

// stateTrigger is one element whose interactive state drives another
// element's ancestor-state styling, with the states that apply.
type stateTrigger struct {
	el                   *El
	hover, focus, active bool
}

// maxStateTriggers caps recorded triggers per element so the triggerMask
// (4 bits per trigger: hover, focus-within, active, focus) fits its
// uint32. Real selectors name one or two.
const maxStateTriggers = 8

// Trigger mask bits, per trigger i at shift i*triggerBits.
const (
	triggerBits        = 4
	trigHover   uint32 = 1 << 0
	trigWithin  uint32 = 1 << 1 // focus rests on or inside the trigger
	trigActive  uint32 = 1 << 2
	trigFocused uint32 = 1 << 3 // the trigger itself has focus
)

// ancestorVariant is one cached ancestor-state style: the computed variant
// for a specific set of active triggers plus its box-decoration override
// (nil when the variant changes no decoration).
type ancestorVariant struct {
	cs  *ComputedStyle
	box *qui.Style
}

// newEl constructs a live element for the given tag, wired to an engine.
// ScriptData is what a script engine keeps for the element (SetScriptData):
// its JS object, its event listeners. Kept on the element rather than in a
// table of the engine's, the two live and die together — a table keyed by
// elements holds every element a script ever touched, attached or not, for
// as long as the page lives.
func (e *El) ScriptData() any { return e.scriptData }

// SetScriptData sets the element's script data.
func (e *El) SetScriptData(v any) { e.scriptData = v }

func newEl(tag string, engine *StyleEngine) *El {
	e := &El{
		tag:    tag,
		attrs:  map[string]string{},
		engine: engine,
		node:   &Node{Type: ElementNode, Tag: tag, Attrs: map[string]string{}},
	}
	e.node.live = e
	e.BaseWidget = qui.NewBaseWidget()
	e.LayoutEngine = qui.FlowLayout{}
	e.SetSelf(e)
	e.orphan = true
	if tag == "svg" && engine.opts.ScriptDOM {
		// Script-created SVGs acquire their drawing as attributes and children
		// arrive, just like SVGs built from the initial document.
		e.setInlineSVGMarkup(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	}
	engine.register(e)
	return e
}

// newTextEl constructs an anonymous text-segment element — the live
// counterpart of a DOM text node between element children (static
// render path). It matches no selectors and inherits all typography
// from its parent.
func newTextEl(text string, engine *StyleEngine) *El {
	e := newEl("#text", engine)
	e.text = text
	e.node.Type = TextNode
	e.node.Text = text
	return e
}

// newCommentEl creates a comment node (ScriptDOM): an element-shaped
// leaf that never renders and that selectors never see.
func newCommentEl(text string, engine *StyleEngine) *El {
	e := newEl("#comment", engine)
	e.text = text
	e.node.Type = CommentNode
	e.node.Text = text
	return e
}

// isTextSeg reports whether this element is an anonymous text segment.
func (e *El) isTextSeg() bool { return e.tag == "#text" }

// Tag returns the element's tag name.
func (e *El) Tag() string { return e.tag }

// ShrinkToFitWidth reports that an auto-width <table> is only as wide as its
// content (CSS table shrink-to-fit) rather than filling its flow band like a
// normal block. A table with a declared width fills/uses that width instead.
func (e *El) ShrinkToFitWidth() bool {
	if cs := e.lastCS; e.web() && cs != nil && !cs.HasWidth && cs.WidthPct == 0 && e.orthogonalRoot() {
		return true // its width is its content's block size (css-writing-modes-4 §7.3)
	}
	if cs := e.lastCS; e.web() && cs != nil && cs.WidthKeyword == "fit-content" {
		return true // css-sizing-3: min(max-content, max(min-content, avail))
	}
	if cs := e.lastCS; e.web() && cs != nil && !cs.HasWidth && cs.WidthPct == 0 && (cs.Position == "absolute" || cs.Position == "fixed") {
		return true
	}
	if e.lastCS != nil && e.web() && e.isImg() && e.media().iconSrc == nil {
		return true // a replaced element is its own size, never the line's
	}
	return e.lastCS != nil && e.lastCS.Display == "table" && !e.lastCS.HasWidth
}

// PreferredSize resolves `width: min-content | max-content` to the
// element's content-based intrinsic width (css-sizing-3 §sizing-values);
// fit-content depends on the available width and goes through
// ShrinkToFitWidth instead.
func (e *El) PreferredSize() qui.Size {
	p := e.Box.PreferredSize()
	if p.W == 0 && e.lastCS != nil {
		if kw := e.lastCS.WidthKeyword; kw != "fit-content" {
			p.W = e.keywordWidth(kw)
		}
	}
	return p
}

// MinSize / MaxSize resolve min-width / max-width sizing keywords the same
// way; fit-content there needs the available width, so it is bounded by
// min-content (min-width) or max-content (max-width).
func (e *El) MinSize() qui.Size {
	p := e.Box.MinSize()
	if p.W == 0 && e.lastCS != nil {
		kw := e.lastCS.MinWidthKeyword
		if kw == "fit-content" {
			// min(max-content, max(min-content, avail)): the available
			// width is the box's own auto width here, so only the
			// min-content floor binds.
			kw = "min-content"
		}
		p.W = e.keywordWidth(kw)
	}
	if _, isTable := e.LayoutEngine.(*tableLayout); isTable && e.web() {
		// A table is never narrower than its grid's minimum
		// (css-tables-3 §3.9.2: used width = max(width, GRIDMIN)).
		p.W = max(p.W, e.keywordWidth("min-content"))
	}
	return p
}

func (e *El) MaxSize() qui.Size {
	p := e.Box.MaxSize()
	if p.W == 0 && e.lastCS != nil {
		p.W = e.keywordWidth(e.lastCS.MaxWidthKeyword)
	}
	return p
}

// keywordWidth is the content-based width a sizing keyword names (0 for
// none, outside web mode, or while it is already being computed).
func (e *El) keywordWidth(kw string) float32 {
	if kw == "" || !e.web() || e.inPrefKW {
		return 0
	}
	e.inPrefKW = true
	defer func() { e.inPrefKW = false }()
	if kw == "min-content" {
		return qui.ContentMinWidth(e)
	}
	return qui.ContentMaxWidth(e)
}

// resolveChildPctMargins resolves the percentage margins and paddings of
// the element children this box lays out against its content width
// (borderW is its border-box width): CSS percentages of both refer to the
// containing block's inline size (css-box-4 §3.1, §4.1), which only layout
// knows.
func (e *El) resolveChildPctMargins(border qui.Size) {
	if !e.web() || border.W <= 0 {
		return
	}
	gridItems := false
	if cs := e.lastCS; cs != nil && isGridDisplay(cs.Display) {
		// Grid items' margins and paddings resolve against their grid
		// areas (cssGrid); until the tracks are sized their other
		// percentages see the grid's width.
		gridItems = true
	}
	ins := e.Style().ContentInsets()
	cbW := max(border.W-ins.Horizontal(), 0)
	if e.orthogonalRoot() {
		// The children's inline axis is this box's vertical one.
		cbW = max(border.H-ins.Vertical(), 0)
		if border.H <= 0 {
			if wl, ok := e.LayoutEngine.(wmLayout); ok {
				if h, ok := wl.definiteInline(); ok {
					cbW = h
				} else {
					cbW = wl.fallbackInline()
				}
			} else {
				cbW = defaultViewport()[1]
				if e.engine != nil {
					cbW = e.engine.viewport()[1]
				}
			}
		}
	}
	var visit func(kids []qui.Widget)
	visit = func(kids []qui.Widget) {
		for _, k := range kids {
			ke, ok := k.(*El)
			if !ok {
				// An inline run's atoms (inline-blocks, images) are this
				// box's children in CSS terms.
				if ib, isRun := k.(*widgets.InlineBox); isRun {
					visit(ib.ChildList())
				}
				continue
			}
			if gridItems {
				ke.cbWidth = cbW
				continue
			}
			ke.resolvePctBoxes(cbW)
		}
	}
	kids := e.ChildList()
	if e.scr().scrollInner != nil {
		kids = e.scr().scrollInner.ChildList()
	}
	visit(kids)
}

// resolvePctBoxes resolves e's percentage margins and paddings against
// its containing block's inline size cbW.
func (e *El) resolvePctBoxes(cbW float32) {
	e.cbWidth = cbW
	cs := e.lastCS
	if cs == nil || !cs.MarginPct && !cs.PaddingPct || cs.Position == "absolute" || cs.Position == "fixed" {
		return
	}
	if cs.PaddingPct {
		// Only where the box's own style carries its padding.
		if st := e.Style(); st.Padding == cs.Padding || st.Padding == e.pctPadding {
			p := cs.boxRelativeIn("padding", cbW)
			e.pctPadding = p
			if st.Padding != p {
				st.Padding = p
			}
		}
	}
	if !cs.MarginPct {
		return
	}
	m := cs.boxRelativeIn("margin", cbW)
	if cs.MarginLeftAuto {
		m.Left = 0
	}
	if cs.MarginRightAuto {
		m.Right = 0
	}
	if cs.MarginTopAuto {
		m.Top = 0
	}
	if cs.MarginBottomAuto {
		m.Bottom = 0
	}
	if st := e.Style(); st.Margin != m {
		st.Margin = m
	}
}

// hasGeneratedContent reports an inline-level ::before / ::after box on e
// with cs as its style (resolved here: the element's own pass may not have
// run yet).
func (e *El) hasGeneratedContent(cs *ComputedStyle) bool {
	inlineLevel := func(pcs *ComputedStyle) bool {
		return pcs != nil && (pcs.Display == "" || strings.HasPrefix(pcs.Display, "inline"))
	}
	if inlineLevel(e.gen().pbCS) || inlineLevel(e.gen().paCS) {
		return true
	}
	if cs == nil || e.engine == nil || e.engine.sheet == nil || e.node == nil || e.isTextSeg() {
		return false
	}
	for _, which := range [...]string{"before", "after"} {
		pcs, content, has := pseudoStyleContent(e.node, e.engine.sheet, which, cs)
		// A block-level one is a block inside the inline, not line content.
		if pcs == nil || !has || !inlineLevel(pcs) {
			continue
		}
		if c := strings.TrimSpace(content); c != "none" && c != "normal" {
			return true
		}
	}
	return false
}

// foldedOutOfFlow collects the absolutely positioned and fixed descendants
// of a folded inline element (one whose content became runs of an
// InlineBox), looking through further folded inline elements only.
func (e *El) foldedOutOfFlow(ke *El, kcs *ComputedStyle, depth int) []qui.Widget {
	if kcs == nil || depth > 32 {
		return nil
	}
	var out []qui.Widget
	for _, k := range ke.renderKids() {
		kke, ok := k.(*El)
		if !ok || kke.isTextSeg() {
			continue
		}
		kkcs := e.childStyle(kke, kcs)
		switch {
		case kkcs == nil || kkcs.Display == "none":
		case kkcs.Position == "absolute" || kkcs.Position == "fixed":
			out = append(out, kke)
		case kkcs.Display == "inline" && foldableInline(kke, kkcs):
			out = append(out, e.foldedOutOfFlow(kke, kkcs, depth+1)...)
		}
	}
	return out
}

// lineClamp is the legacy -webkit-line-clamp of a `display: -webkit-box;
// -webkit-box-orient: vertical` box (css-overflow-4 §webkit-line-clamp):
// its text keeps that many lines, the last ending in an ellipsis. 0 for
// none.
func lineClamp(cs *ComputedStyle) int {
	if cs == nil || (cs.Display != "-webkit-box" && cs.Display != "-webkit-inline-box") ||
		strings.TrimSpace(strings.ToLower(cs.raw["-webkit-box-orient"])) != "vertical" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(cs.raw["-webkit-line-clamp"]))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// FlowJustify is a block-level box's justify-self in a block container
// (qui.FlowJustifier, css-align-3 §6.1); start / end follow the parent's
// direction, which also puts a definite-width normal block at the right in
// an rtl parent.
func (e *El) FlowJustify() qui.FlowJustify {
	cs := e.lastCS
	if cs == nil || !e.web() {
		return qui.FlowJustify{}
	}
	rtl := cs.ParentDirection == "rtl"
	flip, _ := cs.selfStartFlips()
	a, ov := absSelfAlign(cs.JustifySelfValue, true, rtl, flip)
	return qui.FlowJustify{Align: a, Overflow: ov, RTL: rtl}
}

// ContributesMinContent: a table caption adds only its min-content width
// to its table's max-content width (qui.MinContentContributor).
func (e *El) ContributesMinContent() bool {
	return e.lastCS != nil && e.lastCS.Display == "table-caption"
}

// --- mutators used by the reactive host contract ---

// domGen counts element-tree and attribute mutations made through El, in
// every document of the process.
var domGen atomic.Uint64

// DOMGeneration changes whenever an element is inserted, removed or
// reparented or an attribute changes (through El): a host caching a live
// query (a DOM HTMLCollection) re-runs it when this moves.
func DOMGeneration() uint64 { return domGen.Load() }

// SetElementChildren replaces the element-child list (called by the
// reconciler's SetChildren hook), mirrors them into the backing node tree
// for selector matching, attaches the widgets, then marks a restyle.
func (e *El) SetElementChildren(kids []qui.Widget) {
	domGen.Add(1)
	old := e.elementKids
	e.elementKids = kids
	e.flowKids = nil // stale runs may reference removed children; restyle rebuilds
	oldNodes := len(e.node.Children)
	e.node.Children = e.node.Children[:0]
	for _, k := range kids {
		if ke, ok := k.(*El); ok {
			ke.node.sibHint = len(e.node.Children)
			e.node.Children = append(e.node.Children, ke.node)
			if ke.elParent == e && ke.node.Parent == e.node {
				continue // kept: already adopted
			}
			ke.node.Parent = e.node
			ke.elParent = e
			// This El is now a child of e, so it's no longer a restyle
			// root — its style comes from e's subtree walk.
			if e.engine != nil {
				e.engine.unregister(ke)
			}
		}
	}
	// A shorter list leaves dropped nodes in the array's tail, and through
	// them their elements and handlers: a closed browser tab (page, scroll
	// tiles) lived on behind its node in the tab strip's array.
	if n := len(e.node.Children); oldNodes > n {
		clear(e.node.Children[n:oldNodes])
	}
	// A styled element in a live engine re-syncs its widgets in the
	// reflow childrenChanged records (once per flush, not per append:
	// 25,000 appends would each rebuild the list); otherwise now.
	changed := changedKids(old, kids)
	if len(changed) > 0 {
		// A child the new list dropped (and no other parent has adopted
		// meanwhile) is out of the tree, as RemoveElementChild leaves it.
		var cur map[*El]bool
		for _, ke := range changed {
			if ke.elParent != e {
				continue
			}
			if cur == nil {
				cur = make(map[*El]bool, len(kids))
				for _, k := range kids {
					if c, ok := k.(*El); ok {
						cur[c] = true
					}
				}
			}
			if !cur[ke] {
				ke.elParent = nil
				if ke.node.Parent == e.node {
					ke.node.Parent = nil
				}
				ke.orphan = true
				e.engine.noteDetached(ke)
			}
		}
	}
	if e.engine == nil || e.lastCS == nil || e.engine.root == nil {
		e.syncChildren()
	}
	if e.engine != nil {
		e.engine.childrenChanged(e, changed)
	}
}

// InsertElementChild inserts child before ref (nil: appends) — the DOM's
// insertBefore / appendChild without rebuilding the child list: O(1) for
// an append. child must not already be a child of e.
func (e *El) InsertElementChild(child *El, ref *El) {
	domGen.Add(1)
	at := len(e.elementKids)
	nodeAt := len(e.node.Children)
	if ref != nil && ref.elParent == e {
		if i := nodeChildIndex(e.node, ref.node); i >= 0 {
			nodeAt = i
		}
		for i := len(e.elementKids) - 1; i >= 0; i-- { // usually near the end
			if e.elementKids[i] == qui.Widget(ref) {
				at = i
				break
			}
		}
	}
	e.elementKids = slices.Insert(e.elementKids, at, qui.Widget(child))
	child.kidHint = at
	e.node.Children = slices.Insert(e.node.Children, nodeAt, child.node)
	child.node.sibHint = nodeAt
	child.node.Parent = e.node
	child.elParent = e
	e.flowKids = nil
	if e.engine != nil {
		e.engine.unregister(child)
	}
	if e.engine == nil {
		e.syncChildren() // a styled element re-syncs in the reflow, an unstyled one when styled
	}
	if e.engine != nil {
		e.engine.childrenChanged(e, []*El{child})
	}
}

// RemoveElementChild removes child (a child of e) without rebuilding the
// child list.
func (e *El) RemoveElementChild(child *El) {
	if child == nil || child.elParent != e {
		return
	}
	domGen.Add(1)
	if i := nodeChildIndex(e.node, child.node); i >= 0 {
		e.node.Children = slices.Delete(e.node.Children, i, i+1)
	}
	for i := len(e.elementKids) - 1; i >= 0; i-- {
		if e.elementKids[i] == qui.Widget(child) {
			e.elementKids = slices.Delete(e.elementKids, i, i+1)
			break
		}
	}
	e.flowKids = nil
	// The child is out of the tree: parentNode is null, it is no longer
	// connected, and a change inside it no longer reaches e's scope.
	child.elParent = nil
	if child.node.Parent == e.node {
		child.node.Parent = nil
	}
	child.orphan = true
	e.engine.noteDetached(child)
	if e.engine == nil {
		e.syncChildren()
	}
	if e.engine != nil {
		e.engine.childrenChanged(e, []*El{child})
	}
}

// SetClass sets the class attribute (drives .class selectors).
func (e *El) SetClass(class string) { e.setAttr("class", class) }

// SetElementID sets the id attribute and the widget's AX id.
func (e *El) SetElementID(id string) {
	e.SetID(id) // BaseWidget AX id + Window.Find("#id")
	e.setAttr("id", id)
}

// SetAttr sets an arbitrary attribute (href, type, data-*, …).
func (e *El) SetAttr(k, v string) { e.setAttr(k, v) }

func (e *El) setAttr(k, v string) {
	if e.engine != nil && (k == "slot" || k == "name") {
		e.engine.distributionDirty = true
	}
	// Presence-aware equality: a missing key and an empty value must NOT
	// compare equal, or boolean attributes (disabled, switch, checked)
	// could never be set to their canonical "" value.
	old, present := e.attrs[k]
	if present && old == v {
		return
	}
	domGen.Add(1)
	e.storeAttr(k, v)
	e.node.Attrs[k] = v
	// An <input>'s control depends on its type. An input styled before its
	// type arrived (inserted into a live tree, its id set first restyles it
	// at once) was built as a text field: rebuild it as what it now is.
	if k == "type" && e.tag == "input" && e.ctl().backing != nil {
		// Leaving value mode "value" for "default" or "default/on" (HTML
		// type change steps): a non-empty value becomes the value
		// attribute, which the next text control starts from.
		if in, ok := e.ctl().backing.(*widgets.Input); ok && in.GetText() != "" {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "hidden", "submit", "reset", "button", "image", "checkbox", "radio":
				e.storeAttr("value", in.GetText())
				e.node.Attrs["value"] = in.GetText()
			}
		}
		if e.ctl().backing != nil {
			e.ctlMut().backing = nil
		}
		e.ensureBacking()
		e.syncChildren()
	}
	if k == "type" {
		e.checkedAttrChanged()
	}
	// The `disabled` attribute is state that both the backing control and the
	// :disabled selector must see. markDirty (below) relinks :disabled;
	// propagate to the widget here so the control also enables/disables.
	if k == "disabled" {
		e.applyDisabledState(true)
	}
	if k == "placeholder" {
		e.applyPlaceholder(v)
	}
	if k == "checked" {
		e.checkedAttrChanged()
	}
	if k == "style" && e.engine != nil {
		e.engine.markStyleAttr(e)
		e.attrChanged(k)
		return
	}
	e.markAttributeDirty(k, old)
	e.attrChanged(k)
}

// applyPlaceholder pushes a changed placeholder attribute to an existing
// text control: the backing is built with the placeholder it had then,
// so a later change (a re-render showing "Multiple") must reach it.
func (e *El) applyPlaceholder(v string) {
	switch w := e.ctl().backing.(type) {
	case *widgets.Input:
		if v == "" && e.tag == "input" {
			v = typeFormatHint(e.attrs["type"])
		}
		if w.Placeholder != v {
			w.Placeholder = v
			w.Invalidate()
		}
	case *widgets.TextArea:
		if w.Placeholder != v {
			w.Placeholder = v
			w.Invalidate()
		}
	}
}

// Attr returns an attribute's current value and whether it is present.
// Presence matters for boolean attributes (`disabled`), whose canonical
// value is the empty string.
func (e *El) Attr(k string) (string, bool) { return e.readAttr(k) }

// storeAttr / dropAttr / readAttr are the guarded accessors for the attrs
// map (see attrMu). The lock is held around the map operation ONLY — the
// callbacks a write triggers (applyDisabledState, markDirty) read
// attributes themselves and would deadlock inside it.

func (e *El) storeAttr(k, v string) {
	e.attrMu.Lock()
	if _, ok := e.attrs[k]; !ok {
		e.attrOrder = append(e.attrOrder, k)
	}
	e.attrs[k] = v
	e.attrMu.Unlock()
}

func (e *El) dropAttr(k string) {
	e.attrMu.Lock()
	if _, ok := e.attrs[k]; ok {
		for i, n := range e.attrOrder {
			if n == k {
				e.attrOrder = append(e.attrOrder[:i:i], e.attrOrder[i+1:]...)
				break
			}
		}
	}
	delete(e.attrs, k)
	e.attrMu.Unlock()
}

func (e *El) readAttr(k string) (string, bool) {
	e.attrMu.RLock()
	v, ok := e.attrs[k]
	e.attrMu.RUnlock()
	return v, ok
}

// attrSnapshot copies the attributes for a reader on another goroutine (the
// DOM inspector), which must not iterate the live map.
func (e *El) attrSnapshot() map[string]string {
	e.attrMu.RLock()
	defer e.attrMu.RUnlock()
	out := make(map[string]string, len(e.attrs))
	for k, v := range e.attrs {
		out[k] = v
	}
	return out
}

// RemoveAttr deletes an attribute, relinking attribute-gated CSS (and the
// backing control's enabled state for `disabled`).
func (e *El) RemoveAttr(k string) {
	if e.engine != nil && (k == "slot" || k == "name") {
		e.engine.distributionDirty = true
	}
	old, present := e.attrs[k]
	if !present {
		return
	}
	domGen.Add(1)
	e.dropAttr(k)
	if e.node != nil {
		delete(e.node.Attrs, k)
	}
	if k == "disabled" {
		e.applyDisabledState(true)
	}
	if k == "placeholder" {
		e.applyPlaceholder("")
	}
	if k == "checked" {
		e.checkedAttrChanged()
	}
	e.markAttributeDirty(k, old)
	e.attrChanged(k)
}

// SetManagedAttrs replaces the set of attributes owned by a DECLARATIVE
// caller (the reactive/html DSL): keys present in attrs are set, and keys
// this element previously received from the same caller but that are now
// absent are removed.
//
// Plain SetAttr can only add. A declarative layer that re-renders
// `disabled` (or any conditional aria-*) with SetAttr alone would set the
// attribute on the first render that needs it and never take it off again —
// a toolbar button greys out once and stays grey for the process lifetime.
// Attributes set through other paths (parsed markup, SetAttr, internal
// `checked`) are untouched.
func (e *El) SetManagedAttrs(attrs map[string]string) {
	for _, k := range e.lay().managedAttrs {
		if _, still := attrs[k]; !still {
			e.RemoveAttr(k)
		}
	}
	if l := e.layp; l != nil {
		l.managedAttrs = l.managedAttrs[:0]
	}
	for k, v := range attrs {
		e.layMut().managedAttrs = append(e.lay().managedAttrs, k)
		e.setAttr(k, v)
	}
}

// setCheckedState sets the element's checkedness — state of its own,
// apart from the `checked` content attribute, which only supplies the
// default (HTML "dirty checkedness"): a click or a script's .checked never
// rewrites the attribute, so `[checked]` and getAttribute keep the author's
// markup. :checked reads the checkedness (isCheckedNode). Requests a
// scoped restyle; does NOT fire onToggle (callers do).
func (e *El) setCheckedState(on bool) {
	e.ctlMut().checked = on
	e.markDirty()
	e.formStateChanged()
}

// SetCustomElementUndefined records the element's custom element state
// for :defined (HTML §4.13.4): a scripting host marks an autonomous custom
// element undefined when it is created without a definition and defined
// once upgraded. Elements never marked are defined.
func (e *El) SetCustomElementUndefined(undefined bool) {
	if e.ctl().ceUndefined == undefined {
		return
	}
	e.ctlMut().ceUndefined = undefined
	// A known change: below the element only what a `:defined` rule names
	// restyles (invalidation sets), not the whole subtree — a page upgrades
	// its custom elements in one burst after load.
	if eng := e.engine; eng != nil && eng.recording == nil {
		eng.recording, eng.recordingFeats = e, definedFeats
		defer func() { eng.recording, eng.recordingFeats = nil, nil }()
	}
	e.markDirty()
}

// Checked is a checkbox or radio's current checkedness.
func (e *El) Checked() bool { return e.checkedNow() }

// checkedAttrChanged applies a `checked` attribute change to the
// checkedness while no user or script change made it dirty.
func (e *El) checkedAttrChanged() {
	if e.tag != "input" || e.ctl().checkedDirty {
		return
	}
	switch strings.ToLower(strings.TrimSpace(e.attrs["type"])) {
	case "checkbox", "radio":
		_, on := e.attrs["checked"]
		e.SetChecked(on)
		if e.ctl().checkedDirty != false {
			e.ctlMut().checkedDirty = false
		}
	}
}

// SetDisabled toggles the HTML `disabled` attribute at runtime: it disables
// the backing control and relinks :disabled-gated CSS via a scoped restyle.
func (e *El) SetDisabled(v bool) {
	if _, has := e.attrs["disabled"]; has == v {
		return
	}
	if v {
		e.storeAttr("disabled", "")
		if e.node != nil {
			e.node.Attrs["disabled"] = ""
		}
	} else {
		e.dropAttr("disabled")
		if e.node != nil {
			delete(e.node.Attrs, "disabled")
		}
	}
	e.applyDisabledState(false)
	e.markDirty()
	e.formStateChanged()
}

// applyDisabledState pushes the current `disabled` attribute onto the
// element itself AND onto its backing control, if it has one. When ensure is
// true the backing is created first (used from setAttr on an already-built
// element).
//
// The element's own Enabled flag matters for tags that have no backing
// control — a `<button>` is just the El. Without it `disabled` would be
// purely cosmetic: the CSS greys the button out while its click handler
// still fires, and the AX tree reports it as perfectly actionable.
func (e *El) applyDisabledState(ensure bool) {
	_, off := e.attrs["disabled"]
	e.SetEnabled(!off)
	if ensure {
		e.ensureBacking()
	}
	if e.ctl().backing == nil {
		return
	}
	if en, ok := e.ctl().backing.(interface{ SetEnabled(bool) }); ok {
		en.SetEnabled(!off)
	}
}

// TextContent returns the element's own text content (DOM textContent for
// a text-leaf element), excluding descendants' text. In a ScriptDOM
// document that is the source text, before white-space collapsing.
func (e *El) TextContent() string {
	if e.lay().domTextSet {
		return e.lay().domText
	}
	return e.text
}

// SetTextContent sets the element's text content (for text-leaf elements),
// the DOM `textContent` setter. The label updates immediately for
// responsiveness; a restyle re-applies typography (and any text-transform)
// on the next pass.
//
// Deliberately NOT named SetText: that name would make every element
// structurally satisfy qui.TextSink, and the agent layer's Type action
// would then "type" into any div by replacing its markup content —
// injecting a phantom text line that shifts the page it was meant to
// inspect. Text actions reach controls through TextTarget instead.
func (e *El) SetTextContent(s string) {
	if e.sdom().shadowRoot != nil {
		e.text = ""
		if e.lay().domTextSet != false {
			e.layMut().domTextSet = false
		}
		var kids []qui.Widget
		if s != "" {
			kids = []qui.Widget{newTextEl(s, e.engine)}
		}
		e.SetElementChildren(kids)
		return
	}
	if l := e.layp; l != nil {
		l.domTextSet, l.domText = false, ""
	}
	if e.text == s {
		return
	}
	e.text = s
	if e.node.Type == TextNode {
		e.node.Text = s
	}
	if e.textLabel != nil {
		e.textLabel.SetText(s)
	}
	e.syncChildren()
	e.markDirty()
}

// SetOnClick installs (or clears) the click handler.
func (e *El) SetOnClick(fn func()) { e.evMut().onClick = fn }

// SetOnClickMods installs (or clears) a click handler that receives the
// keyboard modifiers held at click time. Use it for rows that support
// Shift-extend / Cmd-toggle selection; SetOnClick stays the right choice
// when the gesture has one meaning.
func (e *El) SetOnClickMods(fn func(mods qui.Modifiers)) { e.evMut().onClickMods = fn }

// SetOnContextMenu installs (or clears) the right-click handler; it
// receives the window-space cursor position for anchoring a menu.
func (e *El) SetOnContextMenu(fn func(x, y float32)) { e.evMut().onContextMenu = fn }

// SetOnMouseEnter / SetOnMouseLeave install pointer-transition handlers.
// They fire once per crossing (the window synthesizes them from hit-path
// diffs, DOM mouseenter/mouseleave semantics — no bubbling), so they are the
// right hook for hover logic that has to DO something rather than restyle;
// pure appearance changes belong in a `:hover` rule.
func (e *El) SetOnMouseEnter(fn func()) { e.evMut().onMouseEnter = fn }

// SetOnMouseLeave installs the leave counterpart of SetOnMouseEnter.
func (e *El) SetOnMouseLeave(fn func()) { e.evMut().onMouseLeave = fn }

// SetOnDoubleClick installs the double-click handler. Like the DOM, the
// single-click handler still fires for each of the two clicks; the second
// release also fires this one.
func (e *El) SetOnDoubleClick(fn func()) { e.evMut().onDoubleClick = fn }

// SetOnWheel installs a scroll-wheel handler receiving the deltas in pixels
// (a wheel notch is qui.WheelLinePixels; trackpads report the finger travel). Return
// true to consume the event so an enclosing ScrollView does not also scroll.
func (e *El) SetOnWheel(fn func(dx, dy float32) bool) { e.evMut().onWheel = fn }

// SetOnPinch installs a pinch-zoom handler: a trackpad pinch, or a
// ⌘ / Ctrl + wheel notch (the window synthesizes a pinch for it). It gets
// the step as a fraction — apply zoom *= 1 + dScale — and the anchor in
// window coordinates, the point that should stay put. Return true to
// consume it; otherwise the window's own zoom (if enabled) handles it and
// a ⌘+wheel falls back to an ordinary scroll.
func (e *El) SetOnPinch(fn func(dScale, x, y float32) bool) { e.evMut().onPinch = fn }

// SetOnKeyDown installs a key-press handler; return true to consume the key.
// Declaring one makes the element focusable, so it can receive keys directly
// once clicked or tabbed to. Keys from a focused DESCENDANT also bubble
// through here — that is how a dialog installs Esc / Cmd+Enter shortcuts
// without stealing focus from its own text fields.
func (e *El) SetOnKeyDown(fn func(qui.KeyEvent) bool) { e.evMut().onKeyDown = fn }

// SetOnKeyUp is the release counterpart of SetOnKeyDown.
func (e *El) SetOnKeyUp(fn func(qui.KeyEvent) bool) { e.evMut().onKeyUp = fn }

// SetOnFocus / SetOnBlur fire when this element gains or loses keyboard
// focus. For a form element the focus lives on the backing control, so the
// callbacks track that control; for a plain box they track the box (which
// needs to be focusable — a `:focus` rule or a key handler).
func (e *El) SetOnFocus(fn func()) { e.evMut().onFocus = fn }

// SetOnBlur installs the blur counterpart of SetOnFocus.
func (e *El) SetOnBlur(fn func()) { e.evMut().onBlur = fn }

// Focusable reports whether the element can take keyboard focus. On top of
// Box's rule (a `:focus` style opts in) an element with a key handler is
// focusable — otherwise installing SetOnKeyDown on a div would silently
// never fire.
//
// A push button (<button>, <input type=submit|reset|button>) is always
// focusable, so a keyboard user can Tab to it and press it with Enter or
// Space — but see FocusOnClick.
func (e *El) Focusable() bool {
	// A form control's focus lives on its backing control: the element's
	// key handlers hear the control's keys as they bubble through it
	// (ownsControlTarget), so the element itself must not become a second,
	// dead Tab stop in front of the control.
	if e.ctl().backing != nil {
		return false
	}
	if e.ev().onKeyDown != nil || e.ev().onKeyUp != nil || e.isPushButton() {
		return e.Enabled()
	}
	// tabindex makes any element focusable (any value: -1 is click /
	// script focus only). A form control's focus lives on its backing
	// control instead, which the index orders via TabIndexFor.
	if e.tabFocusable() {
		return e.Enabled()
	}
	// A :focus-within style is for the focused descendant's sake: it must
	// not turn the container into a Tab stop that swallows typing.
	if e.focusWithinOnly && e.Box.FocusVisible == nil {
		return false
	}
	return e.Box.Focusable()
}

// TabIndex implements qui.TabIndexer: the element's `tabindex` attribute.
// A value that isn't an integer is ignored, as in HTML.
func (e *El) TabIndex() (int, bool) {
	v, ok := e.readAttr("tabindex")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, false
	}
	return i, true
}

// ClaimsTextFocus implements qui.TextFocusClaimer: a click on text inside
// a tabindex element focuses the element (as in a browser), not the
// selectable label — checked at click time, so rows added later count too.
func (e *El) ClaimsTextFocus() bool { return e.tabFocusable() }

// tabFocusable reports a non-control element made focusable by tabindex —
// the element itself is the focus target (a form control's focus stays on
// its backing control).
func (e *El) tabFocusable() bool {
	_, ok := e.TabIndex()
	return ok && !e.isControl() || e.isEditingHost()
}

// TabIndexFor implements qui.TabIndexHost: a form element's tabindex
// orders its backing control, where the focus actually lands.
func (e *El) TabIndexFor(child qui.Widget) (int, bool) {
	if child == nil || child != e.ctl().backing {
		return 0, false
	}
	return e.TabIndex()
}

// FocusOnClick implements qui.ClickFocusPolicy. A push button without an
// author `:focus` rule is Tab-reachable but a click leaves focus where it
// was — the platform button convention, which keeps a text field focused
// while a toolbar button acts on it. An author `:focus` rule opts back
// into click focus.
func (e *El) FocusOnClick() bool {
	return !e.isPushButton() || e.Box.Focus != nil
}

// isPushButton reports a <button> or a push-button <input>.
func (e *El) isPushButton() bool { return e.tag == "button" || e.isButtonInput() }

// RequestFocus is the DOM's focus(), named to stay clear of the embedded
// Box.Focus style field. It moves keyboard focus to the control that owns
// the editing for a form element (input, textarea, select, checkbox,
// range), otherwise to the element itself, and reports whether focus
// landed — false when the element is detached or not focusable.
func (e *El) RequestFocus() bool {
	// Focusing is a synchronous rendering boundary in the browser: resolve
	// pending styles before choosing the native editor. A newly inserted input
	// may not have its backing yet while a mount effect calls focus().
	if e.engine != nil {
		e.engine.FlushPendingStyles()
	}
	win := e.Window()
	if win == nil {
		return false
	}
	var target qui.Widget = e
	if f, ok := e.ctl().backing.(interface{ Focusable() bool }); ok && f.Focusable() {
		target = e.ctl().backing
	}
	win.SetFocus(target)
	return win.Focused() == target
}

// SelectText is the DOM's select() for a text control (input, textarea):
// it selects the control's whole value, so the next keystroke replaces it —
// what a dialog pre-filled with the last search wants. It reports whether
// the element has a text backing to select in.
func (e *El) SelectText() bool {
	s, ok := e.ctl().backing.(interface{ SelectRange(start, end int) })
	if !ok {
		return false
	}
	s.SelectRange(0, math.MaxInt32) // SelectRange clamps to the value
	return true
}

// SetFocused fires the focus / blur callbacks around Box's bookkeeping.
// Called by the window's focus machinery.
func (e *El) SetFocused(focused bool) {
	changed := e.Focused() != focused
	e.Box.SetFocused(focused)
	if !changed {
		return
	}
	e.editFocusChanged(focused) // contenteditable caret (edit_input.go)
	if focused {
		if e.ev().onFocus != nil {
			e.ev().onFocus()
		}
		return
	}
	if e.ev().onBlur != nil {
		e.ev().onBlur()
	}
}

// SetIcon renders src as this element's content (an svgImage leaf). No-op
// when the source is unchanged so a re-render doesn't force a restyle.
func (e *El) SetIcon(src qui.VectorSource) {
	if e.media().iconSrc == src && !e.media().iconUntinted {
		return
	}
	e.mediaMut().iconSrc = src
	if e.media().iconUntinted != false {
		e.mediaMut().iconUntinted = false
	}
	e.markDirty()
}

// SetIconUntinted is SetIcon for a multi-colour vector (a product logo):
// it draws in its own colours rather than tinted with the text color.
func (e *El) SetIconUntinted(src qui.VectorSource) {
	if e.media().iconSrc == src && e.media().iconUntinted {
		return
	}
	e.mediaMut().iconSrc = src
	if e.media().iconUntinted != true {
		e.mediaMut().iconUntinted = true
	}
	e.markDirty()
}

// SetImage gives an <img> its picture as an already-decoded bitmap instead
// of a src path: the host decodes (off the UI thread, from bytes it already
// has, or again after the file changed) and the element just shows it. It
// takes precedence over src; nil goes back to src. A no-op when the image
// is unchanged, and on a non-<img> element.
func (e *El) SetImage(img image.Image) {
	if !e.isImg() || e.media().imgData == img {
		return
	}
	e.mediaMut().imgData = img
	e.markDirty()
}

// SetCanvasDraw wires a paint callback as the content of a <canvas>
// element — the "draw it yourself" hook the engine offers in place of a
// browser's 2D context. The callback receives the frame canvas and the
// canvas element's layout bounds each time it paints. The canvas sizes to
// its CSS width/height (HTML's 300×150 default otherwise); call
// Invalidate() on the element to request a repaint for animated content.
// A no-op on a non-<canvas> element.
func (e *El) SetCanvasDraw(fn func(cv qui.Canvas, bounds qui.Rect)) {
	if !e.isCanvas() {
		return
	}
	e.ctlMut().canvasDraw = fn
	if e.ctl().canvasUser != nil {
		e.ctlMut().canvasUser = nil
	}
	// The restyle reuses the leaf and computes the same box, which damages
	// nothing: repaint it here, or the old callback's picture stays.
	if cl, ok := e.ctl().canvasWidget.(*canvasLeaf); ok && !cl.placeholder && fn != nil {
		cl.draw = fn
		cl.Invalidate()
	}
	e.markDirty()
}

// SetCanvas plugs an arbitrary widget in as a <canvas> element's content —
// use it when the drawing needs its own event handling or animation (a
// custom BaseWidget, a scene3d.Viewport, a graphs chart, …). The widget is
// sized to the canvas element's CSS width/height. A no-op on a
// non-<canvas> element.
func (e *El) SetCanvas(w qui.Widget) {
	if !e.isCanvas() {
		return
	}
	e.ctlMut().canvasUser = w
	if e.ctl().canvasDraw != nil {
		e.ctlMut().canvasDraw = nil
	}
	e.markDirty()
}

// SetDraggable marks (or unmarks) the element as a drag source.
func (e *El) SetDraggable(b bool) { e.evMut().draggable = b }

// SetDragHandle marks the element as a drag handle: only pressing it starts
// the drag (make the row itself non-draggable), and the drag ghost (dim +
// follow) applies to the handle's PARENT row rather than the small handle.
func (e *El) SetDragHandle(b bool) { e.evMut().dragHandle = b }

// SetDragKey sets the opaque identifier a drop target reads from this
// element when it is the drag source.
func (e *El) SetDragKey(k string) { e.evMut().dragKey = k }

// DragAxis picks the axis drag feedback follows: how the ghost moves under
// the cursor, and which midpoint decides OnDragOver's `after`.
type DragAxis int

const (
	// DragAxisVertical is the default: a stacked list. The ghost follows Y
	// and `after` means "below this element's middle".
	DragAxisVertical DragAxis = iota
	// DragAxisHorizontal is a left-to-right strip (sheet tabs). The ghost
	// follows X and `after` means "past this element's right half".
	DragAxisHorizontal
	// DragAxisFree is a WRAPPED grid (a wall of thumbnails). The ghost
	// follows the cursor on both axes, because the drag genuinely moves in
	// two dimensions, while `after` still reads the horizontal midpoint:
	// a wrapped grid is one linear sequence laid out in reading order, so
	// the insertion point is always "before or after the cell under the
	// cursor". Rows are crossed by moving onto a cell in another row, not
	// by a separate vertical test.
	DragAxisFree
)

// SetDragAxis picks which axis this element's drag feedback follows. Set it
// on both the drag source (ghost follow) and the drop targets (`after`).
func (e *El) SetDragAxis(a DragAxis) { e.evMut().dragAxis = a }

// DragAxis reports the element's drag axis.
func (e *El) DragAxis() DragAxis { return e.ev().dragAxis }

// SetDragAxisHorizontal switches the drag ghost + drop-side test to the
// horizontal axis (for left-to-right strips such as tabs). Default is
// vertical. Shorthand for SetDragAxis.
func (e *El) SetDragAxisHorizontal(b bool) {
	if b {
		e.evMut().dragAxis = DragAxisHorizontal
		return
	}
	e.evMut().dragAxis = DragAxisVertical
}

// SetOnDrop installs a drop handler; a non-nil handler makes the element a
// drop target. The handler receives the dragged source's DragKey.
func (e *El) SetOnDrop(fn func(sourceKey string)) { e.evMut().onDrop = fn }

// SetOnDragOver installs a drag-over handler (fires while a drag hovers
// this element); a non-nil handler also makes the element a drop target.
// Use it to show a drop indicator. Receives the dragged source's DragKey
// and whether the cursor is past this element's vertical midpoint (after),
// so a list can decide insert-before vs insert-after.
func (e *El) SetOnDragOver(fn func(sourceKey string, after bool)) { e.evMut().onDragOver = fn }

// SetOnDragEnd installs a handler fired when THIS element's own drag ends
// (dropped or cancelled) — the place to clear any drop indicator.
func (e *El) SetOnDragEnd(fn func()) { e.evMut().onDragEnd = fn }

// SetOnDragMove installs a handler fired as THIS element's own drag moves,
// with the pointer in window coordinates (past the window's edge while the
// drag is outside it) — a tab that follows the pointer out of its strip
// into a window of its own.
func (e *El) SetOnDragMove(fn func(x, y float32)) {
	if fn == nil && e.ev().onDragMove == nil {
		return
	}
	e.evMut().onDragMove = fn
}

// DragEnd is how an element's own drag finished.
type DragEnd struct {
	// X / Y are the pointer in window coordinates; past the window's edge
	// when the drag was released outside it.
	X, Y float32
	// Accepted reports whether a drop target took the drop.
	Accepted bool
}

// SetOnDragEndAt is SetOnDragEnd with the drag's end point and outcome —
// for a source that acts on a drop nobody took (a tab dragged out of its
// strip, or out of the window, becomes a window of its own).
func (e *El) SetOnDragEndAt(fn func(DragEnd)) {
	if fn == nil && e.ev().onDragEndAt == nil {
		return
	}
	e.evMut().onDragEndAt = fn
}

// SetOnSubmit installs the Enter handler for an <input>, or the
// Cmd/Ctrl+Enter handler for a <textarea> (plain Enter stays a newline
// in a multi-line control).
func (e *El) SetOnSubmit(fn func(string)) { e.evMut().onSubmit = fn }

// SetOnCommit installs the "value finished" handler for an <input>: Enter, or
// focus leaving the field after an edit (widgets.Input.OnCommit). Use it
// instead of SetOnInput for a field whose value is expensive to apply per
// keystroke — a size in cm, a count, anything that pushes an undo step.
func (e *El) SetOnCommit(fn func(string)) {
	e.evMut().onCommit = fn
	switch w := e.ctl().backing.(type) {
	case *widgets.Input:
		w.OnCommit = fn
	case *widgets.TextArea:
		w.OnCommit = fn
	}
}

// Draggable reports whether this element is a drag source (qui.Draggable).
func (e *El) Draggable() bool { return e.ev().draggable }

// Droppable reports whether this element accepts drops (qui.Droppable) —
// true when it has a drop or a drag-over handler.
func (e *El) Droppable() bool {
	return e.ev().onDrop != nil || e.ev().onDragOver != nil || e.ev().onFileDrop != nil
}

// DragKey returns the element's drag identifier.
func (e *El) DragKey() string { return e.ev().dragKey }

// Unmount deregisters the element from its engine's restyle roots and
// detaches it from its element parent. The reactive host's Destroy hook
// calls this so a removed portal/dialog root stops being walked and a
// removed child stops resolving a restyle scope through a stale parent.
func (e *El) Unmount() {
	e.unlinkStyleParent()
	if e.ev().fileDropRelease != nil {
		e.ev().fileDropRelease()
		if e.ev().fileDropRelease != nil {
			e.evMut().fileDropRelease = nil
		}
	}
	if e.engine != nil {
		e.engine.unregister(e)
		// Drop state-dependency links in both roles: as a dependent (its
		// triggers stop invalidating it) and as a trigger (its dependents'
		// entries are relinked on their next restyle; the reverse map entry
		// must not pin the unmounted element).
		e.engine.removeStateDep(e)
		if e.lay().stateDependents != nil {
			e.layMut().stateDependents = nil
		}
	}
	e.elParent = nil
}

// SetStyleParent makes this top-level element — a portal's content,
// mounted into the overlay stack outside the tree — inherit from, and
// match ancestor selectors through, the nearest element at or above w:
// `.app.dark .q-dialog` reaches a dialog opened inside .app, and the
// dialog inherits .app's custom properties, color and font. Sibling
// selectors still see it as an only child. The reactive reconciler calls
// it with the host the portal was declared under. Nil, or an element of
// another style engine, unlinks. No-op for an element with a real parent.
func (e *El) SetStyleParent(w qui.Widget) {
	var p *El
	for cur := w; cur != nil; cur = cur.Parent() {
		if el, ok := cur.(*El); ok {
			p = el
			break
		}
	}
	if p == e || (p != nil && p.engine != e.engine) {
		p = nil
	}
	if p == e.styleParent || e.elParent != nil {
		return
	}
	e.unlinkStyleParent()
	if p != nil {
		e.styleParent = p
		e.node.Parent = p.node
		e.node.StyleOnlyParent = true
		if p.styleKids == nil {
			p.styleKids = map[*El]bool{}
		}
		p.styleKids[e] = true
	}
	e.markDirty()
}

// unlinkStyleParent drops the SetStyleParent link in both directions.
func (e *El) unlinkStyleParent() {
	if e.styleParent == nil {
		return
	}
	delete(e.styleParent.styleKids, e)
	e.styleParent = nil
	if e.node.StyleOnlyParent {
		e.node.Parent = nil
		e.node.StyleOnlyParent = false
	}
}

// inheritParent is the element this one inherits computed style from: its
// tree parent, or for a portal root its style parent.
func (e *El) inheritParent() *El {
	if e.sdom().assignedSlot != nil {
		return e.sdom().assignedSlot
	}
	if e.sdom().shadowHost != nil {
		return e.sdom().shadowHost
	}
	if e.elParent != nil {
		return e.elParent
	}
	return e.styleParent
}

// selfScope resolves the subtree root for a change confined to this
// element's own subtree: the element itself — or, while the ancestors it
// would inherit from have no style yet (a subtree still being assembled),
// the topmost of those, so it is styled from a known parent. :has() widens
// it like restyleScope. Detached elements return nil.
func (e *El) selfScope(local ...bool) *El {
	s := e
	for {
		p := s.inheritParent()
		if p == nil || p.lastCS != nil {
			break
		}
		s = p
	}
	if s.inheritParent() == nil && (e.engine == nil || !e.engine.isRoot(s)) {
		return nil
	}
	return s
}

// restyleScope resolves the subtree root a change to this element can
// affect: its parent element (covers self, descendants, and following-
// sibling subtrees — see StyleEngine), or itself when it is a top-level
// restyle root (main root, portal/dialog root, or a freshly created
// element not yet adopted). Detached elements return nil — they get
// styled when adoption walks them.
func (e *El) restyleScope() *El {
	// :has() is a parent-facing selector: a class/attribute/child mutation in
	// this subtree may change the computed style of ANY ancestor. Rewalk the
	// isolated document/portal root so all of those ancestors (and inherited
	// descendants) are recomputed correctly. The common case, without :has,
	// retains the narrower parent scope below.
	if e.elParent != nil {
		return e.elParent
	}
	if e.engine != nil && e.engine.isRoot(e) {
		return e
	}
	return nil
}

// isControl reports whether the tag renders through a backing editing
// widget (leaf form control) rather than the box/text path.
func (e *El) isControl() bool {
	switch e.tag {
	case "textarea", "select":
		return true
	case "input":
		// Push-button input types (submit/reset/button), the file picker, and
		// the color swatch render like <button> through the box/text path,
		// not an editable field.
		return !e.isButtonInput() && !e.isFileInput() && !e.isColorInput() && !e.isImageInput()
	}
	return false
}

// isControlSurface reports whether the element acts as a clickable control
// face rather than prose: a <label for=…> that toggles/focuses its target,
// a push-button / file-picker input, or anything inside a <button>. Their
// captions stay out of drag-selection even without `user-select: none` —
// and, being unselectable, claim no I-beam, so the pointer stays an arrow
// over a button's text as in Chrome.
func (e *El) isControlSurface() bool {
	if e.tag == "label" && strings.TrimSpace(e.attrs["for"]) != "" {
		return true
	}
	if e.isButtonInput() || e.isFileInput() {
		return true
	}
	// Chrome never starts a selection inside a <button>, including text in
	// nested spans (<button><span>OK</span></button>).
	for p := e; p != nil; p = p.elParent {
		if p.tag == "button" {
			return true
		}
	}
	return false
}

// isFileInput reports whether this is an <input type=file>, which renders
// as a push button that opens the native file dialog on click.
func (e *El) isFileInput() bool {
	return e.tag == "input" && e.attrs["type"] == "file"
}

// colorBarH is the height of the picked-colour bar under an icon
// <input type=color> (Docs / Sheets text and fill colour buttons).
const colorBarH = 3

// isColorInput reports whether this is an <input type=color>, rendered as a
// filled swatch button that opens an in-app color palette popup on click.
func (e *El) isColorInput() bool {
	return e.tag == "input" && e.attrs["type"] == "color"
}

// currentColor returns the swatch's current value, defaulting to CSS black
// (the HTML default for a color input with no value).
func (e *El) currentColor() string {
	if e.ctl().colorValue != "" {
		return e.ctl().colorValue
	}
	if v := strings.TrimSpace(e.attrs["value"]); v != "" {
		return v
	}
	return "#000000"
}

// fileInputLabel is the visible label for a file picker: the chosen file's
// base name, or a "no file" placeholder.
func (e *El) fileInputLabel() string {
	if e.ctl().fileValue == "" {
		return "Choose File…"
	}
	if strings.Contains(e.ctl().fileValue, string(filepath.ListSeparator)) {
		parts := strings.Split(e.ctl().fileValue, string(filepath.ListSeparator))
		return filepath.Base(parts[0]) + " (+" + strconv.Itoa(len(parts)-1) + ")"
	}
	return filepath.Base(e.ctl().fileValue)
}

// openFileDialog spins the native OS file panel and, on a successful pick,
// stores the path(s), updates the button label (via restyle), and fires
// the onInput callback with the chosen path. Blocking is fine — it runs
// inside the click handler on the main thread, the same as the filedialog
// example, and the OS panel is modal. On platforms without a dialog
// backend (qui.ErrDialogNotSupported) or on cancel it is a no-op.
func (e *El) openFileDialog() {
	opts := qui.OpenFileOptions{AllowedExtensions: acceptExtensions(e.attrs["accept"])}
	var value string
	if _, multiple := e.attrs["multiple"]; multiple {
		paths, err := qui.OpenFiles(opts)
		if err != nil || len(paths) == 0 {
			return
		}
		value = strings.Join(paths, string(filepath.ListSeparator))
	} else {
		path, err := qui.OpenFile(opts)
		if err != nil || path == "" {
			return
		}
		value = path
	}
	e.ctlMut().fileValue = value
	e.markDirty()
	if e.ev().onInput != nil {
		e.ev().onInput(value)
	}
}

// colorHueBases are the vivid "standard colors" row of the palette — one
// base per column. Each column's tint/shade ramp is derived from its base
// (mix toward white for tints, toward black for shades), mirroring the
// Google Docs color matrix.
var colorHueBases = []string{
	"#980000", "#ff0000", "#ff9900", "#ffff00", "#00ff00",
	"#00ffff", "#4a86e8", "#0000ff", "#9900ff", "#ff00ff",
}

// colorTintMix / colorShadeMix are the per-row blend fractions applied to
// each column base: tints lerp toward white (light rows, top), shades lerp
// toward black (dark rows, bottom).
var (
	colorTintMix  = []float32{0.80, 0.60, 0.40, 0.20}
	colorShadeMix = []float32{0.25, 0.50, 0.70}
)

// colorGridRows builds the palette matrix as rows of hex strings: a
// grayscale ramp, the vivid base row, then light→dark tint/shade rows.
func colorGridRows() [][]string {
	cols := len(colorHueBases)
	rows := make([][]string, 0, 1+1+len(colorTintMix)+len(colorShadeMix))

	// Grayscale ramp black → white, one cell per column.
	gray := make([]string, cols)
	for i := 0; i < cols; i++ {
		v := float32(i) / float32(cols-1)
		gray[i] = colorToHex(qui.Color{R: v, G: v, B: v, A: 1})
	}
	rows = append(rows, gray)

	// Vivid base row.
	rows = append(rows, append([]string(nil), colorHueBases...))

	white := qui.Color{R: 1, G: 1, B: 1, A: 1}
	black := qui.Color{A: 1}
	for _, mix := range colorTintMix {
		row := make([]string, cols)
		for i, base := range colorHueBases {
			c, _ := parseColor(base)
			row[i] = colorToHex(lerpColor(c, white, mix))
		}
		rows = append(rows, row)
	}
	for _, mix := range colorShadeMix {
		row := make([]string, cols)
		for i, base := range colorHueBases {
			c, _ := parseColor(base)
			row[i] = colorToHex(lerpColor(c, black, mix))
		}
		rows = append(rows, row)
	}
	return rows
}

// lerpColor blends a toward b by t (0 = a, 1 = b), keeping a's alpha.
func lerpColor(a, b qui.Color, t float32) qui.Color {
	return qui.Color{
		R: a.R + (b.R-a.R)*t,
		G: a.G + (b.G-a.G)*t,
		B: a.B + (b.B-a.B)*t,
		A: a.A,
	}
}

// colorToHex formats an opaque color as "#rrggbb".
func colorToHex(c qui.Color) string {
	to := func(f float32) int {
		if f < 0 {
			f = 0
		}
		if f > 1 {
			f = 1
		}
		return int(f*255 + 0.5)
	}
	return fmt.Sprintf("#%02x%02x%02x", to(c.R), to(c.G), to(c.B))
}

// openColorPopup shows a Google-Docs-style palette overlay under the
// swatch: a "None" option, a grayscale row, the vivid hue matrix, and a
// hand-written hex field with a live preview. Picking (a swatch, or Enter
// in the hex field) sets the value and closes the popup. Needs a live
// window (the overlay host); a no-op without one.
func (e *El) openColorPopup() {
	win := e.Window()
	if win == nil && e.engine != nil {
		win = e.engine.opts.Window
	}
	if win == nil {
		return
	}
	var popup *widgets.Popup
	pick := func(hex string) {
		e.setColorValue(hex)
		if popup != nil {
			popup.Close()
		}
	}
	content := colorPaletteContent(e.currentColor(), pick)
	popup = widgets.NewPopup(content)
	x, y := anchoredPopupPos(win.Size(), qui.MeasureConstrained(content, win.Size()), qui.InteractionBoundsOf(e))
	popup.ShowAt(win, x, y)
}

// anchoredPopupPos places a popup of size sz relative to the anchor rect
// within a window of winSize: below the anchor by default, flipped above
// when it would overflow the bottom and there's room above, else pinned
// to the viewport edge so the whole popup stays visible. X is clamped to
// the window width. Mirrors widgets.showAnchoredPopup (unexported).
func anchoredPopupPos(winSize, sz qui.Size, anchor qui.Rect) (x, y float32) {
	const gap = 4
	y = anchor.Y + anchor.H + gap
	switch {
	case y+sz.H <= winSize.H:
		// fits below — keep it.
	case anchor.Y-sz.H-gap >= 0:
		y = anchor.Y - sz.H - gap // flip above
	default:
		// Fits neither side fully: pin so the bottom is visible, then
		// clamp the top on-screen (tall popup in a short window).
		y = winSize.H - sz.H
		if y < 0 {
			y = 0
		}
	}
	x = anchor.X
	if x+sz.W > winSize.W {
		x = winSize.W - sz.W
	}
	if x < 0 {
		x = 0
	}
	return x, y
}

// colorPaletteContent builds the Google-Docs-style palette body: a "None"
// row, a grayscale row, the vivid hue matrix, and a hand-written hex field
// with a live preview swatch. pick(hex) is invoked on a swatch click or on
// Enter in the hex field; current seeds the hex field + preview. Kept
// window-free so it is unit-testable and renderable on its own.
func colorPaletteContent(current string, pick func(hex string)) *widgets.Box {
	// scale shrinks the whole picker uniformly (30% smaller than the base
	// geometry). All sizes — cells, gaps, padding, corner radius, and the
	// two text rows' font — derive from it.
	const (
		scale    = 0.7
		cell     = 24 * scale
		gap      = 6 * scale
		pad      = 12 * scale
		fontSize = 14 * scale
		boxRad   = 8 * scale
	)
	cols := len(colorHueBases)
	theme := qui.CurrentTheme()

	// A circular swatch button. The fill IS the color, so hover/press/focus
	// must NOT recolor it (widgets.NewButton's default states darken the
	// background — that would misrepresent the swatch). Rebuild every state
	// from the same base fill, differing only by a stronger border ring.
	swatch := func(c qui.Color, hex string) *widgets.Button {
		btn := widgets.NewButton("", nil)
		btn.Elevation, btn.HoverElevation = 0, 0
		btn.StateLayerColor = qui.Color{} // no hover/focus tint overlay
		base := *btn.Style()
		base.Background = c
		base.Width, base.Height = cell, cell
		base.Radius = cell / 2
		base.Border, base.BorderSize = qui.Color{A: 0.22}, 1
		btn.States.Base = base
		btn.States.Hover = qui.StyleWith(base, qui.Border(qui.Color{A: 0.6}, 2))
		btn.States.Pressed = qui.StyleWith(base, qui.Border(qui.Color{A: 0.85}, 2))
		btn.States.Focused = qui.StyleWith(base, qui.Border(qui.Color{A: 0.6}, 2))
		btn.States.Disabled = nil
		h := hex
		btn.OnClick = func() { pick(h) }
		return btn
	}
	rowBox := func(children ...qui.Widget) *widgets.Box {
		return widgets.NewBox(qui.FlexLayout{Direction: qui.Horizontal, Gap: gap, AlignItems: qui.AlignCenter}, children...)
	}

	var sections []qui.Widget

	// "None" row: a bordered white circle + label, clears the color.
	none := swatch(qui.Color{R: 1, G: 1, B: 1, A: 1}, "transparent")
	noneLabel := widgets.NewLabel("None")
	noneLabel.Style().Foreground = theme.Text
	noneLabel.Style().Font.Size = fontSize
	sections = append(sections, rowBox(none, noneLabel))

	// Palette matrix (grayscale row + vivid row + tint/shade rows).
	for _, row := range colorGridRows() {
		cells := make([]qui.Widget, 0, len(row))
		for _, hex := range row {
			c, ok := parseColor(hex)
			if !ok {
				continue
			}
			cells = append(cells, swatch(c, hex))
		}
		sections = append(sections, rowBox(cells...))
	}

	// Hand-written hex row: an input with a live preview swatch. Typing
	// updates the preview; Enter applies the value.
	preview := widgets.NewBox(qui.FlowLayout{})
	preview.Style().Width, preview.Style().Height = cell, cell
	preview.Style().Radius = cell / 2
	preview.Style().Border = qui.Color{A: 0.22}
	preview.Style().BorderSize = 1
	if c, ok := parseColor(current); ok {
		preview.Style().Background = c
	}
	hexInput := widgets.NewInput("#RRGGBB")
	hexInput.SetText(current)
	hexInput.Style().Font.Size = fontSize
	hexInput.Style().Width = float32(cols)*cell + float32(cols-1)*gap - cell - gap
	hexInput.OnChange = func(s string) {
		if c, ok := parseColor(strings.TrimSpace(s)); ok {
			preview.Style().Background = c
			preview.Invalidate()
		}
	}
	hexInput.OnSubmit = func(s string) {
		if _, ok := parseColor(strings.TrimSpace(s)); ok {
			pick(strings.TrimSpace(s))
		}
	}
	sections = append(sections, rowBox(hexInput, preview))

	content := widgets.NewBox(qui.FlexLayout{Direction: qui.Vertical, Gap: gap, AlignItems: qui.AlignStart}, sections...)
	content.Style().Padding = qui.Insets{Top: pad, Right: pad, Bottom: pad, Left: pad}
	content.Style().Background = theme.SurfaceRaised
	content.Style().Radius = boxRad
	return content
}

// setColorValue records a newly picked color, repaints the swatch (via
// restyle), and fires the onInput callback.
func (e *El) setColorValue(hex string) {
	if e.ctl().colorValue == hex {
		return
	}
	e.ctlMut().colorValue = hex
	e.markDirty()
	if e.ev().onInput != nil {
		e.ev().onInput(hex)
	}
}

// stepNumber applies one spinner click to an <input type=number>, following
// the HTML stepping rules: move by `step` (default 1), clamp into
// [`min`, `max`], and start from `min` (or 0) when the field is empty or
// unparseable. Fires onInput like a keystroke would, since the value changed.
//
// Kept in htmlcss rather than the widget because step / min / max are HTML
// attribute semantics; widgets.Input only reports which arrow was clicked.
func (e *El) stepNumber(dir int) {
	in, ok := e.ctl().backing.(*widgets.Input)
	if !ok {
		return
	}
	step := parseFloatOr(e.attrs["step"], 1)
	if step <= 0 {
		step = 1
	}
	min, hasMin := parseFloatAttr(e.attrs["min"])
	max, hasMax := parseFloatAttr(e.attrs["max"])

	cur, err := strconv.ParseFloat(strings.TrimSpace(in.Text), 64)
	if err != nil {
		// Empty / non-numeric: the first click lands on the range's floor.
		cur = 0
		if hasMin {
			cur = float64(min)
		}
		if dir > 0 {
			cur -= float64(step) // so the += below arrives exactly at the floor
		}
	}
	next := cur + float64(dir)*float64(step)
	if hasMin && next < float64(min) {
		next = float64(min)
	}
	if hasMax && next > float64(max) {
		next = float64(max)
	}
	text := strconv.FormatFloat(next, 'f', -1, 64)
	if text == in.Text {
		return
	}
	in.SetText(text)
	// A stepper click is a user edit; SetText itself is silent.
	in.NotifyTextChanged()
}

// parseFloatAttr parses an optional numeric attribute, reporting whether it
// was present and valid.
func parseFloatAttr(v string) (float32, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 32)
	if err != nil {
		return 0, false
	}
	return float32(f), true
}

// setColorValueSilently records a color without firing onInput — for
// programmatic changes (a form reset), where a browser fires no input event.
func (e *El) setColorValueSilently(hex string) {
	if e.ctl().colorValue == hex {
		return
	}
	e.ctlMut().colorValue = hex
	e.markDirty()
}

// acceptExtensions turns an HTML `accept` attribute into a bare extension
// filter for the native dialog. It keeps extension tokens (".png" → "png")
// and drops MIME types / wildcards (`image/*`), which the OS panel can't
// express through AllowedExtensions.
func acceptExtensions(accept string) []string {
	accept = strings.TrimSpace(accept)
	if accept == "" {
		return nil
	}
	var exts []string
	for _, tok := range strings.Split(accept, ",") {
		tok = strings.TrimSpace(tok)
		if strings.HasPrefix(tok, ".") {
			if ext := strings.TrimPrefix(tok, "."); ext != "" {
				exts = append(exts, strings.ToLower(ext))
			}
		}
	}
	return exts
}

// isButtonInput reports whether this is an <input type=submit|reset|button>,
// which renders as a push button (label = value attribute) rather than an
// editable text field.
func (e *El) isButtonInput() bool {
	if e.tag != "input" {
		return false
	}
	switch e.attrs["type"] {
	case "submit", "reset", "button":
		return true
	}
	return false
}

// buttonInputLabel returns the visible label for a push-button input: the
// `value` attribute, or a type-appropriate default ("Submit"/"Reset").
func buttonInputLabel(attrs map[string]string) string {
	if v, present := attrs["value"]; present {
		return collapseText(v)
	}
	switch attrs["type"] {
	case "submit":
		return qui.TOr("qui.submit", "Submit")
	case "reset":
		return qui.TOr("qui.reset", "Reset")
	}
	return ""
}

// typeFormatHint returns a placeholder that documents the expected text
// format for input types the engine renders as a plain field but that
// have a canonical shape (no native date/time picker). Empty for types
// with no obvious format.
func typeFormatHint(inputType string) string {
	switch inputType {
	case "date":
		return "YYYY-MM-DD"
	case "time":
		return "HH:MM"
	case "datetime-local":
		return "YYYY-MM-DDTHH:MM"
	case "month":
		return "YYYY-MM"
	case "week":
		return "YYYY-Www"
	}
	return ""
}

// SetWindow records the owning window. A <select> that was styled before
// it had one (a dialog mounted after the first frame: the portal attaches
// its subtree only after building it) is showing the placeholder label;
// attaching it restyles it so its widget exists now, not on whatever frame
// next touches it — a headless test window never runs one.
func (e *El) SetWindow(w *qui.Window) {
	e.Box.SetWindow(w)
	if w != nil && e.elParent == nil && e.engine != nil {
		e.engine.ownerWin.Store(w) // a document root attached: its window owns it
	}
	if w != nil && e.tag == "select" && e.ctl().backing == nil {
		e.markDirty()
	}
}

// ensureBacking lazily creates the control widget for a form tag, wiring
// the stored callbacks/state. <select> needs a live *Window (its dropdown
// is an overlay); it is created once the element is window-attached.
func (e *El) ensureBacking() {
	if e.ctl().backing != nil || !e.isControl() {
		return
	}
	switch e.tag {
	case "textarea":
		ta := widgets.NewTextArea(e.attrs["placeholder"])
		ta.BoxModel = true // CSS padding sits inside the border
		ta.Cols = intAttr(e.attrs["cols"], 20)
		ta.OnChange = e.textEdited
		ta.OnCommit = func(s string) {
			if e.ev().onCommit != nil {
				e.ev().onCommit(s)
			}
		}
		ta.OnSubmit = func(s string) {
			if e.ev().onSubmit != nil {
				e.ev().onSubmit(s)
			}
		}
		if v, ok := e.attrs["value"]; ok {
			ta.SetText(v)
			// A <textarea>'s initial content is its default value, which
			// leaves the caret at the start (unlike assigning .value later,
			// which SetText models by moving it to the end).
			ta.SetCursorPos(0)
		}
		e.ctlMut().backing = ta
	case "select":
		win := e.Window()
		if win == nil && e.engine != nil {
			win = e.engine.opts.Window
		}
		if win == nil {
			return // created on the next restyle once attached
		}
		sel := widgets.NewSelect(win, e.ctl().selectItems, e.ev().onSelect)
		sel.WebMetrics = e.web()
		e.syncSelectBacking(sel)
		sel.SelectedIdx = e.ctl().selectedIdx
		// Chrome on macOS opens a <select> as a native pop-up menu: the
		// selected option over the field.
		sel.AlignSelected = runtime.GOOS == "darwin"
		e.ctlMut().backing = sel
	case "input":
		switch e.attrs["type"] {
		case "checkbox":
			// The change handler stays an engine wrapper so a user toggle both
			// relinks :checked (setCheckedState → scoped restyle) and fires the
			// author's onToggle, which may be attached later via SetOnToggle.
			onChange := func(on bool) {
				if e.ctl().checkedDirty != true {
					e.ctlMut().checkedDirty = true
				}
				e.setCheckedState(on)
				if e.ev().onToggle != nil {
					e.ev().onToggle(on)
				}
			}
			if _, isSwitch := e.attrs["switch"]; isSwitch {
				// Safari-style `switch` attribute: same checkbox semantics
				// (checked / :checked / form serialization), toggle-switch look.
				sw := widgets.NewSwitch("", onChange)
				sw.On = e.ctl().checked
				sw.OnKeyActivate = e.keyClick
				e.ctlMut().backing = sw
			} else {
				cb := widgets.NewCheckBox("", nil)
				cb.OnChange = onChange
				cb.Checked = e.ctl().checked
				cb.OnKeyActivate = e.keyClick
				cb.NoPressToggle = e.engine != nil && e.engine.scriptActivation
				e.ctlMut().backing = cb
			}
		case "radio":
			// Radios sharing a `name` form one group (single selection). The
			// engine owns the per-name RadioGroup so members created by
			// separate elements still coordinate. The `value` attribute is
			// the visible label (mirrors how a checkbox uses its value).
			if e.engine != nil {
				e.ctlMut().radioGrp = e.engine.radioGroup(e.attrs["name"], e)
			} else {
				e.ctlMut().radioGrp = widgets.NewRadioGroup()
			}
			rb := widgets.NewRadioButton(e.ctl().radioGrp, collapseText(e.attrs["value"]))
			rb.Checked = e.ctl().checked
			rb.OnKeyActivate = e.keyClick
			rb.NoPressToggle = e.engine != nil && e.engine.scriptActivation
			e.ctlMut().backing = rb
			if e.ctl().checked {
				e.ctl().radioGrp.Select(rb)
			}
		case "range":
			min, max := parseFloatOr(e.attrs["min"], 0), parseFloatOr(e.attrs["max"], 100)
			val := parseFloatOr(e.attrs["value"], (min+max)/2)
			sl := widgets.NewSlider(min, max, val, func(v float32) {
				if e.ev().onInput != nil {
					e.ev().onInput(strconv.FormatFloat(float64(v), 'g', -1, 32))
				}
			})
			if step := parseFloatOr(e.attrs["step"], 0); step > 0 {
				sl.Step = step
			}
			e.ctlMut().backing = sl
		default:
			// text (default) + text-like types (email/search/tel/url/number/
			// date) render as a text field; password masks its display.
			// A type with a well-known format (date/time) gets a format-hint
			// placeholder when the author didn't supply one.
			placeholder := e.attrs["placeholder"]
			if placeholder == "" {
				placeholder = typeFormatHint(e.attrs["type"])
			}
			in := widgets.NewInput(placeholder)
			in.WebMetrics = e.web()
			in.OnChange = e.textEdited
			in.Chars = intAttr(e.attrs["size"], 20)
			// Enter fires the input's own onSubmit, then submits the enclosing
			// <form> (if any) so form-level handlers see the field values.
			in.OnSubmit = func(s string) {
				if e.ev().onSubmit != nil {
					e.ev().onSubmit(s)
				}
				e.implicitSubmit()
			}
			// With neither an onSubmit nor a <form>, the Enter is not
			// this field's: it bubbles to a dialog's default action.
			in.SubmitBubbles = func() bool {
				return e.ev().onSubmit == nil && e.enclosingForm() == nil
			}
			in.OnCommit = func(s string) {
				if e.ev().onCommit != nil {
					e.ev().onCommit(s)
				}
			}
			if e.attrs["type"] == "password" {
				in.Password = true
			}
			switch e.attrs["type"] {
			case "search":
				// Browsers put a UA clear button inside a search field once
				// it has content; clearing fires input, not submit.
				in.TrailingButton = widgets.InputTrailingClear
			case "number":
				// UA spinner. The widget reports the direction; min / max /
				// step are HTML semantics, so they stay here.
				in.TrailingButton = widgets.InputTrailingStepper
				in.OnStep = func(dir int) { e.stepNumber(dir) }
			}
			if v, ok := e.attrs["value"]; ok {
				in.SetText(v)
			}
			e.ctlMut().backing = in
			e.applySearchCancelButton()
		}
	}
	// HTML `disabled` attribute → disable the backing control.
	if e.ctl().backing != nil {
		if _, off := e.attrs["disabled"]; off {
			if en, ok := e.ctl().backing.(interface{ SetEnabled(bool) }); ok {
				en.SetEnabled(false)
			}
		}
	}
	e.installEditGuards()
	e.bindInputChange()
	e.bindBackingFocus()
}

// bindBackingFocus forwards the backing control's focus and blur to the
// element's OnFocus / OnBlur: a form element's focus lives on the control,
// so El.SetFocused never runs for it. The callbacks are read at call time,
// so a later SetOnFocus applies without rebinding.
func (e *El) bindBackingFocus() {
	hooks, ok := e.ctl().backing.(interface {
		OnFocus(func()) func()
		OnBlur(func()) func()
	})
	if !ok {
		return
	}
	hooks.OnFocus(func() {
		if e.ev().onFocus != nil {
			e.ev().onFocus()
		}
	})
	hooks.OnBlur(func() {
		if e.ev().onBlur != nil {
			e.ev().onBlur()
		}
	})
}

// installEditGuards enforces the HTML `readonly` and `maxlength` attributes
// on a text-entry control.
//
// Both ride on the widgets' BeforeInput veto, which every mutating path
// funnels through (type / delete / cut / paste / IME commit / InsertText /
// Enter) — so this needs no widget-side support, and selection, caret
// movement and copy keep working on a readonly field exactly as in a
// browser. The closure reads e.attrs at event time, so setting or clearing
// the attribute at runtime takes effect immediately.
func (e *El) installEditGuards() {
	guard := func(ev widgets.BeforeInputEvent) bool {
		if _, ro := e.attrs["readonly"]; ro {
			return false // no mutation of any kind
		}
		max, err := strconv.Atoi(strings.TrimSpace(e.attrs["maxlength"]))
		if err != nil || max < 0 {
			return true // absent or invalid → no cap (per HTML)
		}
		switch ev.Kind {
		case "delete", "cut":
			return true // shortening is always allowed
		}
		// The cap counts UTF-16-ish "characters"; runes are the closest
		// meaningful unit here. Replacing a selection frees up its length.
		grown := utf8.RuneCountInString(ev.Value) + utf8.RuneCountInString(ev.Text)
		if a, b := ev.SelStart, ev.SelEnd; a >= 0 && b >= 0 && a != b {
			if a > b {
				a, b = b, a
			}
			grown -= b - a
		}
		return grown <= max
	}
	switch w := e.ctl().backing.(type) {
	case *widgets.Input:
		w.BeforeInput = guard
	case *widgets.TextArea:
		w.BeforeInput = guard
	}
}

// SetInputValue sets the value of an <input>/<textarea> without
// re-triggering an edit loop (skips when unchanged).
func (e *El) SetInputValue(s string) {
	// Value mode "default" (hidden, submit, reset, button, image): the
	// value IDL attribute reflects the content attribute.
	if e.tag == "input" {
		switch strings.ToLower(strings.TrimSpace(e.attrs["type"])) {
		case "hidden", "submit", "reset", "button", "image":
			e.SetAttr("value", s)
			return
		}
	}
	// Color inputs store their value on the element, not a backing
	// text widget. Programmatic sets update the swatch silently —
	// onInput fires only for user picks (setColorValue).
	if e.isColorInput() {
		if e.ctl().colorValue != s {
			e.ctlMut().colorValue = s
			e.markDirty()
		}
		return
	}
	e.ensureBacking()
	switch w := e.ctl().backing.(type) {
	case *widgets.Input:
		if w.GetText() != s {
			w.SetText(s)
			e.valueChanged()
		}
	case *widgets.TextArea:
		if w.GetText() != s {
			w.SetText(s)
			e.valueChanged()
		}
	case *widgets.Slider:
		// A range input's value is its slider position. Programmatic sets
		// (a bound scrubber following playback) move the thumb silently.
		if v, err := strconv.ParseFloat(strings.TrimSpace(s), 32); err == nil {
			if float32(v) != w.Value {
				w.Value = float32(v)
				w.Invalidate()
			}
		}
	}
}

// InputValue returns the current value of an <input>/<textarea> element,
// read from the backing control (or the stored swatch for a color input).
// Empty for elements that carry no text value.
func (e *El) InputValue() string {
	if e.isColorInput() {
		return e.ctl().colorValue
	}
	if e.tag == "input" {
		// Value modes "default" and "default/on" (HTML §4.10.5.4): the
		// value IDL attribute reads the content attribute. GitHub batches
		// commit badges / check rollups from <input type=hidden> values.
		switch strings.ToLower(strings.TrimSpace(e.attrs["type"])) {
		case "hidden", "submit", "reset", "button", "image":
			return e.attrs["value"]
		case "checkbox", "radio":
			if v, ok := e.attrs["value"]; ok {
				return v
			}
			return "on"
		}
	}
	switch w := e.ctl().backing.(type) {
	case *widgets.Input:
		return w.GetText()
	case *widgets.TextArea:
		return w.GetText()
	case *widgets.Slider:
		return strconv.FormatFloat(float64(w.Value), 'g', -1, 32)
	}
	// No live control yet (display:none, never laid out): the value is
	// still the default value.
	return e.attrs["value"]
}

// TextTarget implements qui.TextTargetProvider: a form element delegates
// text actions (Type / Focus / key input) to the control that owns the
// editing — the element itself only owns styling, layout and identity. Nil
// for elements with no such control, which is what makes `type` on a plain
// <div> an error instead of a content rewrite.
func (e *El) TextTarget() qui.Widget {
	if e.ctl().backing == nil {
		return nil
	}
	switch e.ctl().backing.(type) {
	case qui.TextEditable, qui.Optioned:
		// Input / TextArea (text state) and Select (option set) — the same
		// pairing the Type action requires of a TextSink.
		return e.ctl().backing
	}
	return nil
}

// SetOnInput sets the input/textarea change handler.
//
// The backing widget keeps the ENGINE's wrapper as its OnChange — never the
// author's function directly — because the engine has its own work to do on
// every value change (re-filtering `<datalist>` autocompletion). Binding fn
// straight onto the widget silently disabled that.
func (e *El) SetOnInput(fn func(string)) {
	e.evMut().onInput = fn
	e.bindInputChange()
}

// bindInputChange installs the engine's change wrapper on the backing text
// widget: author handler first (so it sees the value like a DOM input event),
// then the engine's autocomplete refresh.
func (e *El) bindInputChange() {
	switch w := e.ctl().backing.(type) {
	case *widgets.Input:
		w.OnChange = e.textEdited
	case *widgets.TextArea:
		w.OnChange = e.textEdited
	}
}

// SetChecked sets a checkbox / radio state (no-op if unchanged). For a
// radio, selecting it goes through the group so the previously-selected
// peer clears.
func (e *El) SetChecked(v bool) {
	if e.ctl().checkedDirty != true {
		e.ctlMut().checkedDirty = true
	}
	switch w := e.ctl().backing.(type) {
	case *widgets.CheckBox:
		if w.Checked != v {
			w.Checked = v
			w.Invalidate()
		}
		e.setCheckedState(v) // sync `checked` attr + relink :checked
		return
	case *widgets.Switch:
		if w.On != v {
			w.On = v
			w.Invalidate()
		}
		e.setCheckedState(v)
		return
	case *widgets.RadioButton:
		if w.Checked == v {
			e.ctlMut().checked = v
			return
		}
		if v && e.ctl().radioGrp != nil {
			if e.engine != nil {
				e.engine.suppressToggle++
				defer func() { e.engine.suppressToggle-- }()
			}
			e.ctl().radioGrp.Select(w) // group OnChange relinks every member
		} else {
			w.Checked = v
			w.Invalidate()
			e.setCheckedState(v)
		}
		return
	}
	e.setCheckedState(v) // no backing yet (pre-mount): record + attr
}

// SetOnToggle sets the checkbox change handler. The backing widget's
// OnChange stays the engine wrapper (which relinks :checked, then invokes
// this callback), so there is nothing to rebind on the widget itself.
func (e *El) SetOnToggle(fn func(bool)) {
	e.evMut().onToggle = fn
}

// readOptions builds the <select> option model from its `<option>` /
// `<optgroup>` children, honoring the HTML semantics the flat list used to
// drop on the floor:
//
//   - `value` is what the form submits; the option's text is only the LABEL.
//     Missing value falls back to the text (the HTML rule).
//   - `selected` sets the initial selection (last one wins, as in a browser),
//     and is remembered as the default a form reset restores.
//   - `disabled` options render greyed and inert.
//   - `<optgroup label=…>` contributes an inert heading row before its
//     options, then its options at the same (flat) level. That is an
//     approximation of real nesting, but it puts the group names back on
//     screen instead of silently flattening them away.
func (e *El) readOptions(n *Node) {
	var items, values []string
	var disabled []bool
	selected := -1

	add := func(label, value string, off bool) {
		items = append(items, label)
		values = append(values, value)
		disabled = append(disabled, off)
	}
	var collect func(*Node, bool)
	collect = func(p *Node, groupOff bool) {
		for _, c := range p.Children {
			switch {
			case c.isElement("option"):
				label := collapseText(textContent(c))
				value := label
				if v, ok := c.Attr("value"); ok {
					value = v
				}
				_, off := c.Attr("disabled")
				if _, sel := c.Attr("selected"); sel {
					selected = len(items)
				}
				add(label, value, off || groupOff)
			case c.isElement("optgroup"):
				// A disabled group disables everything inside it (HTML).
				_, off := c.Attr("disabled")
				if label := strings.TrimSpace(c.AttrOr("label", "")); label != "" {
					add(label, "", true) // inert heading row
				}
				collect(c, groupOff || off)
			}
		}
	}
	collect(n, false)

	e.ctlMut().selectItems, e.ctlMut().selectValues, e.ctlMut().selectDisabled = items, values, disabled
	e.ctlMut().selectedIdx, e.ctlMut().defaultSelectedIdx = selected, selected
	e.ctlMut().selectedSet = selected >= 0
	e.defaultSelection()
}

// defaultSelection makes the first enabled option current while no
// selection was chosen: a <select> without a `selected` option shows its
// first option, not a blank box. A selection the user has made (the widget
// no longer blank) is left alone; an explicit one (SetSelectedIndex,
// including -1 for "nothing") is never replaced.
func (e *El) defaultSelection() {
	if e.ctl().selectedSet {
		return
	}
	first := -1
	for i := range e.ctl().selectItems {
		if i >= len(e.ctl().selectDisabled) || !e.ctl().selectDisabled[i] {
			first = i
			break
		}
	}
	e.ctlMut().selectedIdx, e.ctlMut().defaultSelectedIdx = first, first
	if sel, ok := e.ctl().backing.(*widgets.Select); ok && sel.SelectedIdx < 0 && first >= 0 {
		sel.SelectedIdx = first
		sel.Invalidate()
	}
}

// SetSelectOptions sets a <select>'s option list. Submitted values default to
// the visible labels; use SetSelectValues for a separate value list.
func (e *El) SetSelectOptions(items []string) {
	e.ctlMut().selectItems = items
	if e.ctl().selectValues != nil {
		e.ctlMut().selectValues = nil
	} // labels double as values until told otherwise
	if sel, ok := e.ctl().backing.(*widgets.Select); ok {
		e.syncSelectBacking(sel)
	}
	e.defaultSelection()
}

// SelectOptions returns a <select>'s current option labels.
func (e *El) SelectOptions() []string { return e.ctl().selectItems }

// SetSelectValues sets the values a <select> submits, parallel to the option
// labels (HTML `<option value>`). A nil / short slice falls back to the label
// at that index.
func (e *El) SetSelectValues(values []string) {
	e.ctlMut().selectValues = values
	if sel, ok := e.ctl().backing.(*widgets.Select); ok {
		e.syncSelectBacking(sel)
	}
}

// Keep the native choice widget's accessible values in sync with the DOM
// model too: agent actions resolve submitted values through its AX tree.
func (e *El) syncSelectBacking(sel *widgets.Select) {
	opts := make([]widgets.SelectOption, len(e.ctl().selectItems))
	old := sel.Options()
	changed := len(old) != len(opts)
	for i, label := range e.ctl().selectItems {
		opts[i] = widgets.SelectOption{Label: label, Value: e.selectValueAt(i), Disabled: i < len(e.ctl().selectDisabled) && e.ctl().selectDisabled[i]}
		if i >= len(old) || old[i].Label != opts[i].Label || old[i].Value != opts[i].Value || old[i].Disabled != opts[i].Disabled {
			changed = true
		}
	}
	if changed {
		idx := sel.SelectedIdx
		sel.SetOptions(opts)
		sel.SelectedIdx = idx
	}
	sel.ItemColors = e.ctl().selectItemColors
}

// SetSelectDisabled marks options as unselectable, parallel to the labels
// (HTML `<option disabled>`).
func (e *El) SetSelectDisabled(disabled []bool) {
	e.ctlMut().selectDisabled = disabled
	if sel, ok := e.ctl().backing.(*widgets.Select); ok {
		e.syncSelectBacking(sel)
	}
	e.defaultSelection()
}

// SetSelectItemColors tints the dropdown rows, parallel to the option labels
// (a zero-alpha entry keeps the dropdown's default foreground). This is the
// CSS-layer equivalent of a per-option `color`, used by colour-coded selectors
// such as an HTTP-method picker.
func (e *El) SetSelectItemColors(colors []qui.Color) {
	e.ctlMut().selectItemColors = colors
	if sel, ok := e.ctl().backing.(*widgets.Select); ok {
		sel.ItemColors = colors
		sel.Invalidate()
	}
}

// selectValueAt returns the value option i submits — its `value` attribute
// when present, else its visible label.
func (e *El) selectValueAt(i int) string {
	if i < 0 || i >= len(e.ctl().selectItems) {
		return ""
	}
	if i < len(e.ctl().selectValues) && e.ctl().selectValues[i] != "" {
		return e.ctl().selectValues[i]
	}
	return e.ctl().selectItems[i]
}

// SelectedIndex is a <select>'s current selection (an index into its
// option rows, -1 for none).
func (e *El) SelectedIndex() int {
	if sel, ok := e.ctl().backing.(*widgets.Select); ok {
		return sel.SelectedIdx
	}
	return e.ctl().selectedIdx
}

// SyncOptions rebuilds a <select>'s rows from its <option> / <optgroup>
// child elements (after a script changed them), keeping the selected
// option when it is still there (else the last `selected` option, else
// the first enabled one). It returns the option element behind
// each row (nil for an optgroup's heading row).
func (e *El) SyncOptions(selected *El) []*El {
	var items, values []string
	var disabled []bool
	var rows []*El
	sel, attrSel := -1, -1
	var collect func(p *El, groupOff bool)
	collect = func(p *El, groupOff bool) {
		for _, k := range p.elementKids {
			c, ok := k.(*El)
			if !ok || c.isTextSeg() {
				continue
			}
			switch c.tag {
			case "option":
				label := collapseText(c.TextContent())
				value := label
				if v, ok := c.attrs["value"]; ok {
					value = v
				}
				_, off := c.attrs["disabled"]
				if c == selected {
					sel = len(items)
				}
				if _, ok := c.attrs["selected"]; ok {
					attrSel = len(items)
				}
				items, values, disabled = append(items, label), append(values, value), append(disabled, off || groupOff)
				rows = append(rows, c)
			case "optgroup":
				_, off := c.attrs["disabled"]
				if label := strings.TrimSpace(c.attrs["label"]); label != "" {
					items, values, disabled = append(items, label), append(values, ""), append(disabled, true)
					rows = append(rows, nil)
				}
				collect(c, groupOff || off)
			}
		}
	}
	collect(e, false)
	if sel < 0 {
		sel = attrSel // the previous selection is gone: the `selected` option
	}
	e.ctlMut().selectItems, e.ctlMut().selectValues, e.ctlMut().selectDisabled = items, values, disabled
	if w, ok := e.ctl().backing.(*widgets.Select); ok {
		e.syncSelectBacking(w)
		w.SelectedIdx = -1
	}
	if e.ctl().selectedSet != false {
		e.ctlMut().selectedSet = false
	}
	if e.ctl().selectedIdx != -1 {
		e.ctlMut().selectedIdx = -1
	}
	if sel >= 0 {
		e.SetSelectedIndex(sel)
	} else {
		e.defaultSelection()
	}
	return rows
}

// SetSelectedIndex sets a <select>'s current selection.
func (e *El) SetSelectedIndex(i int) {
	if e.ctl().selectedIdx != i {
		defer e.valueChanged()
	}
	e.ctlMut().selectedIdx = i
	if e.ctl().selectedSet != true {
		e.ctlMut().selectedSet = true
	}
	if sel, ok := e.ctl().backing.(*widgets.Select); ok && sel.SelectedIdx != i {
		sel.SelectedIdx = i
		sel.Invalidate()
	}
}

// SetOnSelect sets the <select> change handler.
func (e *El) SetOnSelect(fn func(int, string)) {
	e.evMut().onSelect = fn
	if sel, ok := e.ctl().backing.(*widgets.Select); ok {
		sel.OnChange = fn
	}
}

// SetOnFormSubmit attaches a submit handler to a <form> element. It fires
// with a name→value map of the form's named descendant controls whenever a
// submit is triggered inside the form (Enter in a text field, or a click on
// a default/submit <button>). Unchecked checkboxes/radios and unnamed
// controls are omitted, matching HTML form serialization.
func (e *El) SetOnFormSubmit(fn func(map[string]string)) { e.evMut().onFormSubmit = fn }

// enclosingForm returns the nearest ancestor <form> element, or nil.
func (e *El) enclosingForm() *El {
	for p := e.elParent; p != nil; p = p.elParent {
		if p.tag == "form" {
			return p
		}
	}
	return nil
}

// implicitSubmit is Enter in a text field (HTML implicit submission): it
// clicks the enclosing form's default button — its first submit button in
// tree order — so that button's click listeners run and the
// click submits, as in a browser; a form without one submits directly.
func (e *El) implicitSubmit() {
	f := e.enclosingForm()
	if f == nil {
		return
	}
	if b := f.defaultButton(); b != nil {
		b.Click()
		return
	}
	f.submitForm()
}

// defaultButton is a form's first submit button in tree order, or nil. A
// disabled one is still returned: its Click does nothing, which is how a
// disabled default button blocks implicit submission in a browser.
func (e *El) defaultButton() *El {
	var found *El
	var walk func(*El) bool
	walk = func(n *El) bool {
		for _, k := range n.elementKids {
			ke, ok := k.(*El)
			if !ok {
				continue
			}
			t := ke.attrs["type"]
			if (ke.tag == "button" && (t == "submit" || t == "")) || (ke.tag == "input" && t == "submit") {
				found = ke
				return true
			}
			if walk(ke) {
				return true
			}
		}
		return false
	}
	walk(e)
	return found
}

// maybeSubmitForm submits the enclosing <form>, if any.
func (e *El) maybeSubmitForm() {
	if f := e.enclosingForm(); f != nil {
		f.submitForm()
	}
}

// submitForm gathers the named descendant controls' current values and fires
// the form's onFormSubmit. A no-op when no handler is attached.
func (e *El) submitForm() {
	if e.ev().onFormSubmit == nil {
		return
	}
	data := map[string]string{}
	var gather func(el *El)
	gather = func(el *El) {
		if name, val, ok := el.controlNameValue(); ok {
			data[name] = val
		}
		for _, k := range el.elementKids {
			if ke, ok := k.(*El); ok {
				gather(ke)
			}
		}
	}
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok {
			gather(ke)
		}
	}
	e.ev().onFormSubmit(data)
}

// ScrollContainer reports whether the element is a CSS scroll container
// (overflow auto / scroll / hidden on an axis), the scrollport of its
// sticky descendants even while nothing overflows (qui.ScrollContainerer).
func (e *El) ScrollContainer() bool {
	cs := e.lastCS
	if cs == nil || e.tag == "html" || e.tag == "body" {
		return false // their overflow propagates to the viewport
	}
	if cs.OverflowScroll {
		return true
	}
	return cs.OverflowClip && !strings.Contains(cs.raw["overflow"]+" "+cs.raw["overflow-x"]+" "+cs.raw["overflow-y"], "clip")
}

// ViewportScrollLocked reports, for the document's root <html>, whether the
// overflow propagated to the viewport is hidden / clip on the block axis:
// <html>'s own when not visible, else <body>'s (CSS Overflow 3 §3.3). A
// browser then ignores the user's wheel and keys on the page (modals lock
// the page this way) while scripts can still scroll it.
func (e *El) ViewportScrollLocked() bool {
	if e.tag != "html" || e.lastCS == nil {
		return false
	}
	src := e.lastCS
	if !src.OverflowClip && !src.OverflowScroll {
		src = nil
		for _, k := range e.elementKids {
			if b, ok := k.(*El); ok && b.tag == "body" {
				src = b.lastCS
				break
			}
		}
	}
	return src != nil && src.OverflowClipY && !src.OverflowScroll
}

// SetFormResetHandler installs fn, asked before a reset button resets its
// form: it fires the form's cancelable reset event, and false (a listener
// called preventDefault) leaves the controls alone. nil removes it.
func (eng *StyleEngine) SetFormResetHandler(fn func(form *El) bool) { eng.formReset = fn }

// resetForm restores the enclosing <form>'s controls to their initial
// (default) values — the behavior of a reset button — unless the form's
// reset event is canceled.
func (e *El) resetForm() {
	if f := e.enclosingForm(); f != nil {
		if f.engine != nil && f.engine.formReset != nil && !f.engine.formReset(f) {
			return
		}
		var walk func(el *El)
		walk = func(el *El) {
			el.resetControl()
			for _, k := range el.elementKids {
				if ke, ok := k.(*El); ok {
					walk(ke)
				}
			}
		}
		for _, k := range f.elementKids {
			if ke, ok := k.(*El); ok {
				walk(ke)
			}
		}
	}
}

// applySearchCancelButton shows a search field's UA clear button (a number
// field's spinner) unless the page hides it with
// ::-webkit-search-cancel-button (::-webkit-inner-spin-button)
// { display: none }, as DocSearch does — it draws its own reset button.
func (e *El) applySearchCancelButton() {
	in, ok := e.ctl().backing.(*widgets.Input)
	if !ok || e.tag != "input" || e.engine == nil || e.engine.sheet == nil {
		return
	}
	var want widgets.InputTrailingButton
	var pseudo string
	switch e.attrs["type"] {
	case "search":
		want, pseudo = widgets.InputTrailingClear, "-webkit-search-cancel-button"
	case "number":
		want, pseudo = widgets.InputTrailingStepper, "-webkit-inner-spin-button"
	default:
		return
	}
	if d := pseudoDecls(e.node, e.engine.sheet, pseudo); d != nil &&
		strings.EqualFold(strings.TrimSpace(d["display"]), "none") {
		want = widgets.InputTrailingNone
	}
	if in.TrailingButton != want {
		in.TrailingButton = want
		in.Invalidate()
	}
}

// resetControl restores a single control element to its HTML default: text
// fields to their `value` attribute, checkbox/radio to their `checked`
// attribute, ranges/textarea/select likewise. Non-controls are ignored.
func (e *El) resetControl() {
	switch e.tag {
	case "input":
		switch e.attrs["type"] {
		case "checkbox", "radio":
			_, def := e.attrs["checked"]
			e.SetChecked(def)
			if e.ctl().checkedDirty != false {
				e.ctlMut().checkedDirty = false
			}
		case "range":
			if sl, ok := e.ctl().backing.(*widgets.Slider); ok {
				sl.Value = parseFloatOr(e.attrs["value"], (sl.Min+sl.Max)/2)
				sl.Invalidate()
			}
		case "submit", "reset", "button":
			// nothing to reset
		case "color":
			// The swatch keeps its value on the element, not in a text
			// widget, so SetInputValue would not reach it.
			e.setColorValueSilently(strings.TrimSpace(e.attrs["value"]))
		case "file":
			if e.ctl().fileValue != "" {
				e.ctlMut().fileValue = ""
			}
			e.markDirty()
		default:
			e.SetInputValue(e.attrs["value"])
		}
	case "textarea":
		e.SetInputValue(e.attrs["value"])
	case "select":
		// Back to the `selected` option (or "nothing selected").
		e.SetSelectedIndex(e.ctl().defaultSelectedIdx)
	}
}

// controlNameValue returns the form field name + current value for a named
// control, or ok=false when the element is not a submittable named control
// (unnamed, not a control, or an unchecked checkbox/radio).
func (e *El) controlNameValue() (name, value string, ok bool) {
	name = e.attrs["name"]
	if name == "" {
		return "", "", false
	}
	switch e.tag {
	case "input":
		switch e.attrs["type"] {
		case "checkbox", "radio":
			if !e.checkedNow() {
				return "", "", false
			}
			v := e.attrs["value"]
			if v == "" && e.attrs["type"] == "checkbox" {
				v = "on"
			}
			return name, v, true
		case "range":
			if sl, ok := e.ctl().backing.(*widgets.Slider); ok {
				return name, strconv.FormatFloat(float64(sl.Value), 'g', -1, 32), true
			}
			return name, e.attrs["value"], true
		case "submit", "reset", "button":
			// Push buttons aren't successful controls in form serialization.
			return "", "", false
		case "file":
			// A file picker submits its chosen path (empty if nothing picked).
			return name, e.ctl().fileValue, true
		case "color":
			// The swatch's value lives on the element (there is no backing
			// text widget), so read it from there — reading `value` would
			// submit the INITIAL color no matter what the user picked.
			return name, e.currentColor(), true
		default:
			if in, ok := e.ctl().backing.(*widgets.Input); ok {
				return name, in.Text, true
			}
			return name, e.attrs["value"], true
		}
	case "textarea":
		if ta, ok := e.ctl().backing.(*widgets.TextArea); ok {
			return name, ta.GetText(), true
		}
		return name, e.text, true
	case "select":
		// HTML submits the selected option's `value`, which is NOT its
		// visible text whenever the author supplied one.
		if sel, ok := e.ctl().backing.(*widgets.Select); ok {
			return name, e.selectValueAt(sel.SelectedIdx), true
		}
		return name, e.selectValueAt(e.ctl().selectedIdx), true
	}
	return "", "", false
}

// checkedNow reports the live checked state of a checkbox/radio, preferring
// the backing widget over the stored flag.
func (e *El) checkedNow() bool {
	switch w := e.ctl().backing.(type) {
	case *widgets.CheckBox:
		return w.Checked
	case *widgets.Switch:
		return w.On
	case *widgets.RadioButton:
		return w.Checked
	}
	return e.ctl().checked
}

func (e *El) markDirty() {
	if e.engine != nil {
		e.engine.markDirty(e)
	}
}

func (e *El) isStyleRoot() bool {
	return e != nil && e.engine != nil && e.engine.isRoot(e)
}

// --- styling ---

// floatState returns the element's flow float state, refreshed for cs:
// whether the element contains its floats (a new formatting context, the
// document root, or a clearfix ::after).
func (e *El) floatState(cs *ComputedStyle) *qui.FloatState {
	if e.floats == nil {
		e.floats = &qui.FloatState{}
	}
	contains := cs.newFormattingContext() || e.elParent == nil
	if !contains && e.engine != nil && e.engine.sheet != nil && e.node != nil {
		contains = pseudoAfterClears(e.node, e.engine.sheet)
	}
	e.floats.ContainsFloats = contains
	if contains {
		e.floats.Inherited = nil
	}
	return e.floats
}

// ResolveRelativeSize evaluates nonlinear percentage math when layout knows
// the containing block. Evaluating min(50px,70%) against zero loses its size.
func (e *El) ResolveRelativeSize(cb qui.Size) (size qui.Size, width, height bool) {
	// Replaced elements transfer the containing-block percentage through
	// their intrinsic ratio. Measuring again at the resolved used width
	// would apply that percentage twice when determining the auto height.
	if cs := e.lastCS; cs != nil && cs.widthExpr == "" && cs.heightExpr == "" &&
		e.ratioReplaced() {
		if sz, ok := e.replacedSize(cb); ok {
			return sz, true, true
		}
	}
	if cs := e.lastCS; cs != nil {
		x, y := cs.boxSizingExtra()
		if cs.widthExpr != "" {
			size.W, width = parseLength(cs.widthExpr, cs.FontSize, cb.W)
			size.W += x
		}
		if cs.heightExpr != "" {
			size.H, height = parseLength(cs.heightExpr, cs.FontSize, cb.H)
			size.H += y
		}
	}
	return
}

func (e *El) ResolveRelativeMargin(cb qui.Size) qui.Insets {
	if cs := e.lastCS; cs != nil {
		return cs.boxRelativeIn("margin", cb.W)
	}
	return e.Style().Margin
}

// SetFloatExclusions passes ancestor floats through a list item's anonymous
// content host. Its marker row is an implementation detail, not a CSS flex
// formatting context that isolates the item from surrounding floats.
func (e *El) SetFloatExclusions(ex []qui.FloatExclusion) {
	if e.gen().marker != "" && e.gen().liContent != nil {
		in := e.Style().ContentInsets()
		moved := make([]qui.FloatExclusion, len(ex))
		for i, f := range ex {
			f.Rect.X -= in.Left
			f.Rect.Y -= in.Top
			moved[i] = f
		}
		e.gen().liContent.SetFloatExclusions(moved)
		return
	}
	e.Container.SetFloatExclusions(ex)
}

// isDetailsSummary reports whether e is the summary of a <details>: its
// first <summary> child, the one that toggles it.
func (e *El) isDetailsSummary() bool {
	if e.tag != "summary" || e.elParent == nil || e.elParent.tag != "details" || e.node == nil {
		return false
	}
	return firstSummary(e.elParent.node) == e.node
}

// viewportPropagated applies CSS overflow propagation for a browser
// document (Options.DocumentRoot): the overflow of <html> — or of <body>
// when html's is visible — belongs to the viewport, not to the element, so
// neither becomes a scroll container or clips its content (the page itself
// scrolls). Returns cs unchanged elsewhere.
func (e *El) viewportPropagated(cs *ComputedStyle) *ComputedStyle {
	if e.engine == nil || !e.engine.opts.DocumentRoot || (e.tag != "html" && e.tag != "body") {
		return cs
	}
	if !cs.OverflowScroll && !cs.OverflowClip {
		return cs
	}
	if e.tag == "body" {
		// css-overflow-3 §overflow-propagation: body's overflow goes to the
		// viewport only when the root's is visible. A root with any other
		// value (scroll, auto, hidden or clip) took the viewport's, and
		// body keeps its own.
		if p := e.elParent; p != nil && p.lastCS != nil && (p.lastCS.OverflowScroll || p.lastCS.OverflowClip) {
			return cs
		}
	}
	c := *cs
	c.OverflowScroll, c.OverflowScrollX, c.OverflowScrollXY = false, false, false
	c.OverflowClip, c.OverflowClipX, c.OverflowClipY = false, false, false
	return &c
}

// applyComputed pushes a freshly-computed style onto this element, reusing
// the one-shot builder's appliers. Called top-down by StyleEngine.restyle.
func (e *El) applyComputed(cs *ComputedStyle) {
	// Browser documents defer their cascade until after the static tree is
	// built. Reapply whitespace processing to the retained DOM source now
	// that white-space (including inherited pre/pre-wrap) is known.
	if e.lay().domTextSet {
		e.text = collapseFor(e.lay().domText, cs)
	}
	defer func() {
		if e.gen().inlinePseudo != nil {
			e.Positioned = false
			e.SetOutOfFlow(false)
		}
	}()
	e.applySearchCancelButton()
	prev := e.lastCS
	// A new transform moves what the element paints without a layout
	// change to report it: damage where it painted before and where it
	// paints now (the layout pass only compares layout bounds).
	if prev != nil && cs != nil && transformChanged(prev, cs) {
		if b := e.Bounds(); (b.W > 0 || b.H > 0) && e.Window() != nil {
			w := e.Window()
			w.InvalidateRectFrom(e, qui.DamageBoundsInWindow(e))
			// Where it paints now is known once laid out: container query
			// units and percentages in the transform resolve there.
			w.AfterLayout(func() {
				if w := e.Window(); w != nil {
					w.InvalidateRectFrom(e, qui.DamageBoundsInWindow(e))
				}
			})
		}
	}
	e.lastCS = cs
	if cs != prev {
		e.syncStaticLayer()
	}
	if cs != nil && (prev == nil || prev.displayNoneFlag()) && cs.Display != "none" {
		// First style (or back from display: none): transitions start
		// from the @starting-style style, when one applies.
		if start := e.startingStyle(cs); start != nil {
			prev = start
		}
	}
	if cs != nil {
		if prev != nil && prev.displayNoneFlag() && cs.Display != "none" {
			defer e.restartSubtreeAnimations()
		}
		defer e.updateAnimations(prev, cs)
	} else {
		e.cancelAnimations()
	}
	if cs == nil {
		return
	}
	if e.lay().domTextSet {
		// Document-root builds do not know inherited white-space yet.
		// Recompute the render text from its retained DOM source once CSS
		// is available, including when white-space changes dynamically.
		e.text = collapseFor(e.lay().domText, cs)
	}
	e.node.queryContainer, e.node.containerSize, e.node.containerNames = queryContainerStyle(cs)
	if e.node.containerSize {
		e.node.containerHeight = containerContentHeight(cs)
	}
	cs = e.viewportPropagated(cs)
	defer e.runStyleHooks(cs)

	// Resolve data-i18n / data-i18n-placeholder / … before any branch
	// below reads e.text or the attribute map, so the whole apply pass
	// sees translated content and nothing downstream needs to know i18n
	// exists. Cheap no-op for elements without the attributes.
	e.applyI18n()

	// display:none — render nothing, measure to zero (see Measure/Draw).
	// Handles a runtime toggle (SetClass/SetAttr flipping display); the
	// static Render path additionally prunes such subtrees at compile time.
	e.displayNone = cs.Display == "none"
	// Mirror onto the root Collapsed flag so parent layouts drop the box
	// entirely (no leftover flex/grid gap slot) and skip it when painting.
	e.SetCollapsed(e.displayNone)
	if e.displayNone {
		e.flowKids = nil
		e.textStateActive = false
		// A hidden element can't show an ancestor-state paint swap, but
		// a state rule may give it a box (a hover menu's display: flex):
		// linkAncestorState keeps only such layout triggers.
		e.linkAncestorState(cs)
		if !e.lay().stateLayout {
			if len(e.lay().stateTriggers) > 0 && e.engine != nil {
				e.engine.removeStateDep(e)
			}
			if l := e.layp; l != nil {
				l.stateTriggers = l.stateTriggers[:0]
			}
		}
		if e.lay().ancestorVariants != nil {
			e.layMut().ancestorVariants = nil
		}
		e.setContainerChildren(nil)
		e.SetStyle(qui.Style{})
		e.LayoutEngine = qui.FlowLayout{}
		return
	}
	// display:contents — no box of its own: the nearest box ancestor lays
	// out this element's children (flatKids) in its place.
	if cs.Display == "contents" {
		e.flowKids = nil
		e.SetStyle(qui.Style{})
		e.LayoutEngine = qui.FlowLayout{}
		e.setContainerChildren(nil)
		return
	}
	// visibility:hidden — keeps the layout box but paints nothing (El.Draw
	// resolves the effective value per frame via effectiveHidden).
	e.hidden = cs.Hidden
	if !cs.Hidden {
		// Visible under a hidden ancestor: those ancestors must still
		// draw down to it (a stale mark only costs a walk).
		for p := e.elParent; p != nil && p.lastCS != nil && p.lastCS.Hidden && !p.visibleDesc; p = p.elParent {
			p.visibleDesc = true
		}
	}
	e.applyOutline(cs)

	// HTML `title` attribute → hover tooltip (window-level TooltipProvider).
	// Elements folded into an inline text run don't materialize as widgets,
	// so a title there has no hover surface — use an atomic element.
	e.SetTooltip(e.attrs["title"])

	// Whether interactive-state variants change the element's text (as
	// opposed to box decoration) — drives the draw-time text-color swap.
	e.textStateActive = !e.isControl() && cs.textStateDiffers()

	// If any ancestor-state variant changes this element (box, text or
	// visibility), resolve which specific elements trigger it and register
	// them so their state boundaries repaint this element.
	e.linkAncestorState(cs)

	// Grid cell placement: when this element is a child of a display:grid box,
	// resolve its grid-column / grid-row / grid-area into explicit placement.
	if bp := e.boxParent(); bp != nil && bp.lastCS != nil && isGridDisplay(bp.lastCS.Display) {
		e.applyGridItem(cs, bp.lastCS)
	}

	// Anonymous text segment (static DOM text node): pure inherited
	// typography on the internal label, no box of its own.
	if e.isTextSeg() {
		e.flowKids = nil
		// An anonymous box: no padding, border or background of its own
		// (the widget default would pad a text flex item by 4×6).
		e.SetStyle(qui.Style{})
		if e.folded {
			e.textLabel = nil // its parent's inline run shows the text
			return
		}
		e.ensureLabel()
		applyTextStyle(e.textLabel, collapseFor(e.segText(), cs), cs, textLabelOpts{boxless: true})
		e.syncChildren()
		return
	}

	// <hr>: a thin Rule leaf. CSS border-* on an hr styles the LINE
	// (browser semantics), not a box outline — move it onto the Rule and
	// keep only the margin/sizing on the element.
	if e.tag == "hr" {
		e.flowKids = nil
		if e.media().imgWidget == nil {
			e.mediaMut().imgWidget = widgets.NewRule()
		}
		applyBox(&e.Box, cs, e.isStyleRoot())
		base := qui.StyleValue(e)
		qui.UpdateStyle(e.media().imgWidget, func(rst *qui.Style) {
			rst.BorderSize = base.BorderSize
			rst.Border = base.Border
		})
		qui.UpdateStyle(e, func(bst *qui.Style) {
			bst.BorderSize = 0
			bst.Border = qui.Color{}
			bst.Background = qui.Color{}
			bst.Radius = 0
		})
		e.LayoutEngine = qui.FlowLayout{}
		e.syncChildren()
		return
	}

	// <canvas>: a replaced element whose pixels are produced by a caller-
	// supplied widget or paint callback (the engine's "draw it yourself"
	// hook in place of a JS 2D context). CSS width/height size the region
	// (HTML's 300×150 default otherwise); box decorations paint behind it.
	if e.isCanvas() {
		e.flowKids = nil
		applyBox(&e.Box, cs, e.isStyleRoot())
		e.ensureCanvas(cs)
		e.applyHostedControlStyle(cs)
		e.LayoutEngine = qui.FlowLayout{}
		if e.ctl().hostsWidget {
			e.LayoutEngine = hostFillLayout{}
			e.adoptHostedFlex(cs)
		} else if e.hasNaturalSize() {
			// A replaced custom element (<video>): replacedSize sizes the
			// element, and the widget fills its content box.
			e.LayoutEngine = hostFillLayout{}
		} else if _, drawn := e.ctl().canvasWidget.(*canvasLeaf); drawn {
			// The paint region is the element's box, as in a browser: a
			// canvas stretched by flex-grow / align stretch / a % size
			// draws over all of it, while 300×150 (or CSS width / height)
			// stays its intrinsic size.
			e.LayoutEngine = hostFillLayout{}
		}
		e.syncChildren()
		return
	}

	// Form controls are backed by a real editing widget; CSS goes on it.
	if e.isControl() {
		e.flowKids = nil
		e.ensureBacking()
		if e.ctl().backing != nil {
			e.restoreNativeDecorations()
			applyCommon(e.ctl().backing, cs)
			// A control's own line-height sizes its text line (padded
			// raw-HTML fields grow to border + padding + line); an
			// inherited one does not apply (UA: line-height normal).
			qui.UpdateStyle(e.ctl().backing, func(st *qui.Style) {
				st.LineHeight = 0
				if cs.LineHeightOwn {
					st.LineHeight = cs.LineHeight
				}
			})
			applyControlColors(e.ctl().backing, cs, &e.ctlMut().nativeStates)
			e.applyPlaceholderStyle(cs)
			if selectControl, ok := e.ctl().backing.(*widgets.Select); ok {
				// The backing control paints its own surface. Its CSS image
				// must be composited there, between that surface and its text.
				e.applyBackgroundImage(cs)
				selectControl.BackgroundShader = e.Box.BackgroundShader
				e.Box.BackgroundShader = nil
			}
			// The El — not the backing — is the flex item in the parent's
			// layout, so flex-grow / width / margin must sit on the El; the
			// backing then fills the El's width as a flow block. Without this
			// a form control ignores flex-grow (staying at its intrinsic width).
			e.hoistControlLayout(cs)
			// position: absolute / relative applies to the control's El
			// (it is what sits in the parent's flow), and so does its
			// stacking: a z-index on a control laid over its label (a
			// transparent checkbox, `opacity: 0; z-index: 2`) puts it on
			// top for painting and for hits, as for any positioned box.
			applyPositioning(&e.Box, cs, false)
			applyStacking(&e.Box, cs)
		} else if e.tag == "select" {
			// No window yet (static render without opts.Window): show the
			// option list as a plain placeholder label.
			e.ensureLabel()
			applyTextStyle(e.textLabel, strings.Join(e.ctl().selectItems, " / "), cs, textLabelOpts{})
		}
		e.LayoutEngine = qui.FlowLayout{}
		if e.tag == "input" && e.attrs["type"] == "checkbox" && e.attrs["value"] != "" {
			// checkbox with a visible value label: centered row (the label
			// is a separate widget so it stays text-selectable).
			e.ensureLabel()
			applyTextStyle(e.textLabel, collapseText(e.attrs["value"]), cs, textLabelOpts{boxless: true})
			e.LayoutEngine = qui.FlexLayout{Direction: qui.Horizontal, AlignItems: qui.AlignCenter, Gap: 6}
		}
		e.syncChildren()
		return
	}

	// <input type=submit|reset|button>: a push button, not an editable field.
	// The label comes from the `value` attribute (or a type default). It then
	// renders through the box/text path below (like <button>).
	if e.isButtonInput() {
		e.text = buttonInputLabel(e.attrs)
	} else if e.isFileInput() {
		e.text = e.fileInputLabel()
	} else if e.isColorInput() {
		// The swatch itself carries the color; no text label.
		e.text = ""
	}

	// Table box types. A <table> builds a grid of its cells (table.go);
	// structural row / row-group elements render no box (their cells are
	// hoisted onto the table's grid).
	if cs.Display == "table" && (!e.web() || hasTableStructure(e, cs)) {
		e.buildTable(cs)
		return
	}
	if cs.Display == "table-row" || cs.Display == "table-row-group" ||
		cs.Display == "table-header-group" || cs.Display == "table-footer-group" ||
		cs.Display == "table-column" || cs.Display == "table-column-group" {
		e.flowKids = nil
		if t := e.tablePartOf(); t != nil {
			// A row or row group box of a table (its table placed it).
			e.setContainerChildren(t.partKids[e])
			e.LayoutEngine = tablePartLayout{t}
			return
		}
		e.setContainerChildren(nil)
		return
	}

	// Content layout from computed display.
	var contentLayout qui.Layout
	if isGridDisplay(cs.Display) {
		if e.web() && os.Getenv("QUI_OLD_GRID") != "1" {
			contentLayout = cssGrid{el: e, cs: cs}
		} else {
			contentLayout = gridLayout(cs, len(e.renderKids()))
		}
	} else if isFlexDisplay(cs.Display) && e.web() && os.Getenv("QUI_OLD_FLEX") != "1" {
		contentLayout = cssFlex{el: e, cs: cs}
	} else {
		contentLayout = chooseLayout(cs)
	}
	if fl, ok := contentLayout.(qui.FlowLayout); ok {
		fl.Floats = e.floatState(cs)
		contentLayout = fl
	}

	// Box decorations (background / border / radius / shadow / gradient /
	// transform / overflow-clip / relative offset / hover-focus-active).
	applyBox(&e.Box, cs, e.isStyleRoot())
	// Replaced image content is clipped by border-radius even when overflow
	// is visible; ordinary descendants only clip for authored overflow.
	if e.isImg() && (cs.Radius > 0 || !cs.Corners.IsZero() || cs.borderRadii != nil) {
		e.Box.ClipChildren = true
	}
	if e.blockInInline {
		e.Box.Display = qui.FlowBlock
	}
	e.focusWithinOnly = cs.Focus != nil && !cs.FocusOptIn

	// A text-only state change (e.g. `a:hover{color}`) carries no box
	// decoration, so applyBox left the matching Box.Hover/Focus/Active nil
	// and Box.Handle wouldn't repaint on the transition. Install an empty
	// sentinel style: it overlays nothing (paintDecorations no-ops on zero
	// fields) but makes Box invalidate on the state change so El.Draw can
	// re-run applyStateText with the new color.
	if e.textStateActive {
		if cs.Hover != nil && e.Box.Hover == nil {
			e.Box.Hover = &qui.Style{}
		}
		if cs.Focus != nil && e.Box.Focus == nil {
			e.Box.Focus = &qui.Style{}
		}
		if cs.FocusVisible != nil && e.Box.FocusVisible == nil {
			e.Box.FocusVisible = &qui.Style{}
		}
		if cs.Active != nil && e.Box.Active == nil {
			e.Box.Active = &qui.Style{}
		}
	}

	// Table row striping: a cell with no background of its own adopts its
	// <tr>'s background (the restyle walk styles the tr before its cells, so
	// its computed style is ready). This is how `tr:nth-child(even){...}`
	// paints a continuous row band under the flattened grid.
	if (e.tag == "td" || e.tag == "th") && !cs.HasBackground && !e.web() &&
		e.elParent != nil && e.elParent.lastCS != nil && e.elParent.lastCS.HasBackground {
		qui.UpdateStyle(e, func(style *qui.Style) {
			style.Background = e.elParent.lastCS.Background
		})
	}

	// border-collapse: rewrite a cell's borders to single shared lines.
	e.applyTableCollapse(cs)

	// background-image: url(...) — a stretched bitmap fill (gradient wins).
	e.applyBackgroundImage(cs)

	// clip-path / mask-image (masking.go).
	e.applyMasking(cs)

	// <input type=color>: reflect the picked color. Two looks:
	//   - plain swatch (no icon): the whole background IS the color, the
	//     classic color-well.
	//   - Google-Docs/Sheets style (an icon set via SetIcon): the icon keeps
	//     its own neutral box and the picked color shows as a thick bottom
	//     bar under it, so the control reads as "text color" / "fill color"
	//     without hovering for the tooltip.
	// A default swatch size is applied only when CSS didn't size it.
	if e.isColorInput() {
		c, ok := parseColor(e.currentColor())
		if e.media().iconSrc != nil {
			// Icon variant: neutral box, color as a bottom bar. Clear any
			// swatch fill a prior (icon-less) pass may have written so the
			// look is idempotent across restyles.
			qui.UpdateStyle(e, func(st *qui.Style) {
				st.Background = qui.Color{}
				st.BorderSize = 0
				st.Border = qui.Color{}
				if ok {
					st.BorderWidths = qui.Insets{Bottom: colorBarH}
					st.BorderColors = qui.SideColors{Bottom: c}
					// The bar is drawn inside the authored box, over the
					// bottom padding: borders now inset the content, so give
					// the bar's height back or the icon would shrink by it.
					st.Padding.Bottom = max(0, cs.Padding.Bottom-colorBarH)
				}
			})
		} else {
			qui.UpdateStyle(e, func(st *qui.Style) {
				if ok {
					st.Background = c
				}
				if !cs.HasWidth && cs.WidthPct == 0 {
					st.Width = 48
				}
				if !cs.HasHeight && cs.HeightPct == 0 {
					st.Height = 26
				}
			})
		}
	}

	// ::before / ::after generated content (resolved from pseudo-element rules).
	if g := e.genp; g != nil {
		g.pbText, g.pbCS, g.paText, g.paCS = "", nil, "", nil
	}
	if e.gen().pseudoRules != false {
		e.genMut().pseudoRules = false
	}
	if e.engine != nil && e.engine.sheet != nil && e.node != nil && !e.isTextSeg() {
		for _, which := range [...]string{"before", "after"} {
			pcs, content, has := pseudoStyleContent(e.node, e.engine.sheet, which, cs)
			if pcs != nil && !e.gen().pseudoRules {
				e.genMut().pseudoRules = true
			}
			if pcs == nil || !has {
				continue
			}
			txt := unquoteContentWith(content, e.node, func(fn cssFunction) string {
				return e.counterContent(fn, which, cs, pcs)
			})
			if strings.TrimSpace(content) == "none" || strings.TrimSpace(content) == "normal" || pcs.Display == "none" {
				continue
			}
			if which == "before" {
				e.genMut().pbText, e.genMut().pbCS = txt, pcs
			} else {
				e.genMut().paText, e.genMut().paCS = txt, pcs
			}
		}
	}

	// <label for=…>: clicking the label focuses/toggles the referenced control.
	if e.tag == "label" {
		if target := strings.TrimSpace(e.attrs["for"]); target != "" {
			e.evMut().onClick = func() {
				if e.engine != nil && e.engine.scriptActivation {
					return // the script host clicks the control (LabelControl)
				}
				if t := e.findByID(target); t != nil {
					t.activateFromLabel()
				}
			}
		}
	}

	// A <button> (or push-button <input> / file picker) without author-
	// supplied :hover / :active shows the native darken-under-cursor / press
	// feedback (parity with the widget default it used to be backed by).
	// EXCLUDES the color swatch: its background IS the picked value, so a
	// hover/active darken (or focus overlay) would misrepresent the color —
	// only its border may react (below).
	if e.tag == "button" || e.isButtonInput() || e.isFileInput() {
		h, a := defaultButtonStates(cs)
		if e.Box.Hover == nil {
			e.Box.Hover = h
		}
		if e.Box.Active == nil {
			e.Box.Active = a
		}
	}
	// <input type=color>: hover/press feedback is BORDER-ONLY (background
	// stays the picked color; the overlay helper leaves bg untouched when a
	// state's Background.A == 0). The click ACTION (open palette) is handled
	// in runBuiltinClick at dispatch, NOT wired into e.onClick — see there.
	if e.isColorInput() {
		if e.Box.Hover == nil {
			e.Box.Hover = &qui.Style{Border: qui.Color{A: 0.55}, BorderSize: 2}
		}
		if e.Box.Active == nil {
			e.Box.Active = &qui.Style{Border: qui.Color{A: 0.75}, BorderSize: 2}
		}
	}

	// overflow:auto/scroll on an element-child container turns it into a
	// scroll host: a ScrollView (grown to fill) holds an inner box carrying
	// the real layout + children, while this element keeps its decorations
	// and fixed/max height and clips. Text leaves never scroll.
	e.overflowScroll = cs.OverflowScroll && e.text == ""
	if e.overflowScroll {
		// The scrolled content box lays out the same inline runs a plain
		// block would (a <pre style="overflow:auto"> keeps its lines).
		e.flowKids = e.buildFlow(cs)
		if e.flowKids == nil && !e.folded && e.web() && e.text != "" && len(e.renderKids()) == 0 &&
			e.media().iconSrc == nil && !e.isImg() && !e.isControl() && e.ctl().backing == nil {
			e.flowKids = e.buildPseudoLeaf(cs)
		}
		if e.flowKids != nil {
			contentLayout = qui.FlowLayout{Floats: e.floatState(cs)}
		}
		e.ensureScroll()
		// The element paints its CSS background and shadows once. A second
		// opaque scroll viewport would cover inset shadows and gradients.
		qui.UpdateStyle(e.scr().scrollView, func(style *qui.Style) { style.Background = qui.Color{} })

		e.scr().scrollInner.LayoutEngine = contentLayout
		// With a tabindex the element itself is the focus target; its
		// ScrollView steps aside and gets the scrolling keys forwarded.
		e.scr().scrollView.FocusDelegated = e.tabFocusable()
		if cs.OverflowScrollX {
			e.scr().scrollView.Orientation = widgets.ScrollHorizontal
		} else {
			e.scr().scrollView.Orientation = widgets.ScrollVertical
		}
		// Both axes: the vertical view also scrolls X over the content's
		// overflow to the right.
		e.scr().scrollView.CrossScroll = cs.OverflowScrollXY
		// Move padding from the outer element to the inner content box so the
		// ScrollView (and its scrollbar) reaches the element's edge — web
		// behaviour: the page scrollbar hugs the window, padding insets the
		// content, not the bar. applyBox set the element's padding above.
		outerPadding := qui.StyleValue(e).Padding
		qui.UpdateStyle(e.scr().scrollInner, func(style *qui.Style) { style.Padding = outerPadding })
		qui.UpdateStyle(e, func(style *qui.Style) { style.Padding = qui.Insets{} })
		e.Box.ClipChildren = true
		e.LayoutEngine = qui.FlexLayout{Direction: qui.Vertical}
	} else {
		e.LayoutEngine = contentLayout
		e.flowKids = e.buildFlow(cs)
		// ::before/::after on a leaf/inline element: fold [before][text][after]
		// into one inline run. (Elements with block children only get the
		// generated content when buildFlow already produced inline runs.)
		if e.gen().pseudoKids != false {
			e.genMut().pseudoKids = false
		}
		if e.flowKids == nil && (e.gen().pbText != "" || e.gen().paText != "" || (isFlexDisplay(cs.Display) || isGridDisplay(cs.Display)) && (e.gen().pbCS != nil || e.gen().paCS != nil)) &&
			e.media().iconSrc == nil && !e.isImg() {
			if len(renderableKids(e.renderKids())) > 0 || isFlexDisplay(cs.Display) || isGridDisplay(cs.Display) ||
				e.web() && cs.Ellipsis && cs.NoWrap && (blockLevelPseudo(e.gen().pbCS) || blockLevelPseudo(e.gen().paCS)) {
				// Element children: the generated content is a box beside
				// them (a flex / grid item, or a block / inline box in the
				// flow), never a replacement for them.
				if e.gen().pseudoKids != true {
					e.genMut().pseudoKids = true
				}
				e.buildPseudoBoxes()
			} else if !e.folded {
				e.flowKids = e.buildPseudoLeaf(cs)
			}
		}
		// Web-compat: a text-only block flows as an inline run (not a
		// Label), so its lines can wrap around floats.
		textOnly := false
		if e.web() && !e.folded && !e.gen().pseudoKids && e.flowKids == nil && e.text != "" && len(e.renderKids()) == 0 &&
			e.media().iconSrc == nil && !e.isImg() && !e.isControl() && e.ctl().backing == nil &&
			(!strings.HasPrefix(cs.Display, "table") || cs.Display == "table-caption") && !(cs.Ellipsis && cs.NoWrap) {
			// A table caption is a block container too (css-tables-3 §2.1).
			e.flowKids = e.buildPseudoLeaf(cs)
			textOnly = true
		}
		switch {
		case textOnly && (isFlexDisplay(cs.Display) || isGridDisplay(cs.Display)):
			// A text-only flex / grid container: its run is the one
			// anonymous item, placed by the container's own layout
			// (align-items: center on a link's text, justify-content).
		case e.flowKids != nil:
			// Mixed inline content: anonymous inline runs (InlineBoxes)
			// interleaved with block children (see syncChildren).
			e.LayoutEngine = qui.FlowLayout{Floats: e.floatState(cs)}
		case e.isImg() && e.media().iconSrc == nil:
			e.ensureImg(cs)
			if e.media().imgWidget != nil {
				applyCommon(e.media().imgWidget, cs)
				if e.web() {
					// The picture fills the element's content box, which
					// replaced-element sizing (replacedSize) decides.
					e.LayoutEngine = fillLayout{}
				}
			}
		case e.media().iconSrc != nil:
			// Icon leaf: an svgImage sized from CSS width/height (default 20px
			// square) tinted with the computed text color (icon glyphs are
			// monochrome and should adopt the surrounding color).
			w, h := float32(20), float32(20)
			if cs.HasWidth {
				w = cs.Width
			}
			if cs.HasHeight {
				h = cs.Height
			}
			tint := cs.Color
			if e.media().iconUntinted {
				tint = qui.Color{} // zero tint = the vector's own colours
			}
			if e.media().iconImg == nil {
				e.mediaMut().iconImg = newSVGImage(e.media().iconSrc, w, h, tint)
			} else if im := e.media().iconImg; im.src != e.media().iconSrc || im.w != w || im.h != h || im.tint != tint {
				im.src = e.media().iconSrc
				im.w, im.h = w, h
				im.tint = tint
				// A new vector of the same size (go-code's SVG preview
				// switching between two 128×128 files) restyles to the
				// same box: nothing else damages it, so the old picture
				// would stay on screen.
				im.Invalidate()
			}
		case e.folded:
			// Its text rides in an ancestor's run: no label, no run of
			// its own (fold dropped them; unfolding rebuilds them).
			e.inlinePool, e.textLabel = nil, nil
		case e.text != "":
			// Text content (leaf, or leading text next to element children):
			// typography on the internal label; box model stays on the box
			// (mirror of build.go's visual-box path so padding isn't doubled).
			e.ensureLabel()
			applyTextStyle(e.textLabel, collapseFor(e.TextContent(), cs), cs, textLabelOpts{boxless: true})
		}

		// Browser parity: a push-button control centers its single-leaf
		// content (a text label OR an icon) on both axes. The default
		// FlowLayout would flow it to the top-left, so any padding (e.g. the
		// UA button padding) visibly shifts it — and two buttons with
		// different padding then fail to share a baseline. Applies to icon
		// buttons too (no display:flex needed on the class). Author CSS that
		// opts into display:flex/grid keeps its own alignment.
		if e.flowKids == nil &&
			(e.tag == "button" || e.isButtonInput() || e.isFileInput()) &&
			!isFlexDisplay(cs.Display) && !isGridDisplay(cs.Display) {
			// Vertically the content is always centered; on the inline
			// axis it follows text-align — center by the UA sheet, but a
			// menu item styled `text-align: left` (GitHub's "Edit file"
			// in a diff's ⋯ menu) starts at the padding edge.
			justify := qui.JustifyCenter
			switch cs.physicalTextAlign() {
			case qui.TextAlignStart, qui.TextAlignJustify:
				justify = qui.JustifyStart
			case qui.TextAlignEnd:
				justify = qui.JustifyEnd
			}
			e.LayoutEngine = qui.FlexLayout{
				Direction:  qui.Horizontal,
				Justify:    justify,
				AlignItems: qui.AlignCenter,
			}
		}
	}

	e.applyCellVAlign(cs)

	// Text selectability. Two sources make text unselectable:
	//
	//   - CSS `user-select: none` (inherited) — the author's call.
	//   - Control surfaces: a <label for=…> whose click toggles/focuses the
	//     target, and push-button inputs. A drag on those must not turn the
	//     caption into selectable prose right after it toggled a checkbox.
	//     The click still bubbles to onClick.
	//
	// Assigned in BOTH directions: Els are reused across restyles, so a
	// class change that drops `user-select: none` has to hand selection back.
	selectable := !cs.NoSelect && !e.isControlSurface() && e.editableState() == 0
	if e.textLabel != nil {
		e.textLabel.Selectable = selectable
	}
	for _, ib := range e.inlinePool {
		ib.Selectable = selectable
	}

	// Empty generated content may still paint an icon or an absolute
	// decoration; it must get a box even when there is no generated text.
	if !e.gen().pseudoKids && ((e.gen().pbCS != nil && (e.gen().pbCS.Position == "absolute" || e.gen().pbCS.Position == "fixed" || e.gen().pbCS.Float != "")) ||
		(e.gen().paCS != nil && (e.gen().paCS.Position == "absolute" || e.gen().paCS.Position == "fixed" || e.gen().paCS.Float != "")) ||
		(e.text == "" && len(e.renderKids()) == 0 && ((e.gen().pbCS != nil && e.gen().pbCS.isVisualBox()) || (e.gen().paCS != nil && e.gen().paCS.isVisualBox())))) {
		if e.gen().pseudoKids != true {
			e.genMut().pseudoKids = true
		}
		e.buildPseudoBoxes()
	}

	// List-item marker: an li directly inside a ul/ol renders as a
	// hanging marker unless list-style-type says none. Web content stays
	// in normal flow so child paragraph margins can collapse. Legacy
	// layouts use the liContent host (see syncChildren).
	if e.gen().marker != "" {
		e.genMut().marker = ""
	}
	if e.gen().listTag != "" {
		e.genMut().listTag = ""
	}
	if e.gen().markerOwnColor != false {
		e.genMut().markerOwnColor = false
	}
	// Only display: list-item generates a marker: an <li> made
	// inline-block or flex by the page shows none, as in a browser.
	if cs.ListItem && !e.overflowScroll {
		m, mcs := e.listMarker(cs)
		if m != "" {
			e.genMut().marker = m
			if e.elParent != nil {
				e.genMut().listTag = e.elParent.tag // "ol" / "ul" for clipboard rebuild
			}
			e.genMut().markerOwnColor = mcs != cs && mcs.Color != cs.Color
			if shape, ok := markerShapeFor(m); ok {
				// disc / circle / square draw as geometry — the bullet
				// codepoints are full-width in a CJK primary font, which is
				// qui's default. See listmarker.go.
				if e.gen().markerShape == nil {
					e.genMut().markerShape = newListMarker(shape, fontFrom(mcs), mcs.Color)
				} else {
					e.gen().markerShape.set(shape, fontFrom(mcs), mcs.Color)
				}
				e.gen().markerShape.web = e.web()
				e.gen().markerShape.lineHeight = mcs.LineHeight * mcs.FontSize
			} else {
				if e.gen().markerLabel == nil {
					e.genMut().markerLabel = widgets.NewLabel(m)
				}
				applyTextStyle(e.gen().markerLabel, m, mcs, textLabelOpts{boxless: true, noWrap: true})
				// A list marker isn't user-selectable (browser behavior) — keep
				// it out of drag-selection and clipboard; the real <ol>/<ul>
				// regenerates its own markers on paste.
				e.gen().markerLabel.Selectable = false
			}
			if !e.web() {
				if e.gen().liContent == nil {
					e.genMut().liContent = widgets.NewBox(qui.FlowLayout{})
				}
				e.gen().liContent.LayoutEngine = e.LayoutEngine
				cst := e.gen().liContent.Style()
				cst.Grow = 1
				cst.Basis = 0
				// The content host is an ANONYMOUS box — it must contribute no
				// box of its own. widgets.DefaultStyle() ships Padding{4,6,4,6},
				// which otherwise pushed the content 4px below the marker
				// baseline and 6px past the row gap.
				cst.Padding = qui.Insets{}
				cst.Margin = qui.Insets{}
				cst.Background = qui.Color{}
			}
			if e.gen().liMarker == nil {
				e.genMut().liMarker = widgets.NewBox(outsideMarkerLayout{})
				mst := e.gen().liMarker.Style()
				mst.Padding, mst.Margin, mst.Background = qui.Insets{}, qui.Insets{}, qui.Color{}
				mst.Shrink = 0 // (zero wide anyway)
			}
			if e.web() {
				e.gen().liMarker.SetOutOfFlow(true)
			} else {
				e.gen().liMarker.SetOutOfFlow(false)
				e.LayoutEngine = qui.FlexLayout{Direction: qui.Horizontal, AlignItems: qui.AlignStart}
			}
		}
	}

	e.applyFieldset()
	e.applyWritingModeBoundary(cs)
	if e.web() && !oldPaint {
		e.Box.PaintChildren, e.Box.HitChildren = e.paintPhases, e.hitPhases
	}
	e.syncChildren()

	// A focusable element (:focus styling) is an interactive control —
	// its text must not grab click-focus away from the element itself.
	// This must run AFTER syncChildren so the label is reachable (applyBox
	// runs before the child list exists on the live path).
	if e.Focus != nil || e.Box.FocusVisible != nil {
		disableTextSelection(e)
	}
}

// hoistControlLayout moves the CSS that governs how a form control
// participates in its PARENT's layout from the backing widget (where
// applyCommon put it) onto the El, which is the actual flex/flow child.
// Width, min/max-width, horizontal flex (grow/shrink/basis/order/align-self)
// and margins become the El's; the backing keeps only its own field chrome
// (padding/border/background/font/height) and fills the El's width as a flow
// block. This makes `flex-grow`, `width`, and `margin` on an <input>/<select>/
// <textarea> behave like they do on any block — previously they were inert
// because the backing's parent is the El's own (non-flex) flow layout.
func (e *El) hoistControlLayout(cs *ComputedStyle) {
	// The El is what sits in the parent's flow: an inline-block control
	// (the UA default) packs onto the line at its own width instead of
	// filling the band like a block.
	e.Box.Display = qui.FlowBlock
	if strings.HasPrefix(cs.Display, "inline") {
		e.Box.Display = qui.FlowInline
	}
	est := e.Style()
	bst := e.ctl().backing.Style()
	extraH, _ := cs.boxSizingExtra()

	// The El is an anonymous wrapper here: the control's padding, border
	// and height are the backing's. widgets.DefaultStyle()'s Padding
	// {4,6,4,6} used to stay on the El, an inset CSS could not remove
	// (a `height: 28px` toolbar <select> measured 36).
	est.Padding = qui.Insets{}

	// --- outer width: El owns it; backing fills it (clear on backing) ---
	est.Width = 0
	if cs.HasWidth {
		est.Width = cs.Width + extraH
	}
	est.WidthPct = cs.WidthPct
	est.PctExtra = qui.Size{W: extraH}
	est.MinWidth, est.MaxWidth = 0, 0
	if cs.MinWidth > 0 {
		est.MinWidth = cs.MinWidth + extraH
	}
	if cs.MaxWidth > 0 {
		est.MaxWidth = cs.MaxWidth + extraH
	}
	est.MinWidthPct, est.MaxWidthPct = cs.MinWidthPct, cs.MaxWidthPct
	bst.Width, bst.WidthPct = 0, 0
	bst.WidthSet = false
	bst.PctExtra = qui.Size{}
	bst.MinWidth, bst.MaxWidth = 0, 0
	bst.MinWidthPct, bst.MaxWidthPct = 0, 0

	// --- a declared height is the El's too: the backing keeps it (its
	// field chrome sizes from it), and the El, the box in its parent's
	// layout, carries it so a flex row sees a definite cross size and does
	// not stretch it (a `height: 30px` <input> in a 30px-content row is
	// 32px tall with its padding, overflowing, as in Chrome). ---
	est.Height, est.HeightSet = 0, false
	if cs.HasHeight && bst.Height > 0 {
		est.Height, est.HeightSet = bst.Height, true
	}
	// A percentage height resolves against the El's containing block, so
	// it is the El's alone; the backing fills the El (fillBackingHeight).
	est.HeightPct = 0
	if cs.HeightPct > 0 {
		_, extraV := cs.boxSizingExtra()
		est.HeightPct = cs.HeightPct
		est.PctExtra.H = extraV + cs.HeightPctOffset
		bst.HeightPct = 0
	}

	// --- margins are outer box → El (clear on backing) ---
	est.Margin = cs.Margin
	est.MarginLeftAuto, est.MarginRightAuto = cs.MarginLeftAuto, cs.MarginRightAuto
	est.MarginTopAuto, est.MarginBottomAuto = cs.MarginTopAuto, cs.MarginBottomAuto
	bst.Margin = qui.Insets{}
	bst.MarginLeftAuto, bst.MarginRightAuto = false, false
	bst.MarginTopAuto, bst.MarginBottomAuto = false, false

	// --- flex participation → El (backing no longer grows on its own) ---
	est.Grow, est.Basis = 0, 0
	if cs.FlexGrow > 0 {
		est.Grow = cs.FlexGrow
		est.Basis = 0
	}
	if cs.HasFlexBasis {
		est.Basis = cs.FlexBasis
	}
	est.BasisAuto = cs.FlexBasisAuto
	est.AlignSelf = cs.AlignSelf
	qui.UpdateFlexItem(e, func(f *qui.FlexItem) {
		f.Order = cs.Order
		f.NoShrink = cs.HasFlexShrink && cs.FlexShrink == 0
		if cs.HasFlexShrink && cs.FlexShrink > 0 {
			f.Shrink = cs.FlexShrink
		} else {
			f.Shrink = 0
		}
	})
	bst.Grow, bst.Shrink, bst.Basis = 0, 0, 0
	bst.AlignSelf = qui.AlignDefault
	qui.UpdateFlexItem(e.ctl().backing, func(f *qui.FlexItem) {
		f.Order, f.NoShrink, f.Shrink = 0, false, 0
	})
}

// textMatters reports whether a text run puts something on a line: any
// text at all where white space is preserved (a lone tab advances to its
// stop), else only text that survives white-space collapsing.
func textMatters(s string, cs *ComputedStyle) bool {
	if cs != nil && cs.PreserveWS {
		return s != ""
	}
	if cs != nil && cs.PreserveNL && strings.Contains(s, "\n") {
		return true // a preserved newline is a forced break
	}
	return collapseText(s) != ""
}

// configureInlineBox sets an inline run's paragraph-level typography from
// its block container's computed style. first reports that the run starts
// the block, so its first line is the block's first formatted line and
// takes text-indent (css-text-3 §text-indent-property).
func configureInlineBox(ib *widgets.InlineBox, cs *ComputedStyle, first bool) {
	ib.Wrap = !cs.NoWrap
	ib.Balance = cs.TextBalance
	ib.Align = cs.resolvedTextAlign()
	ib.Direction = cs.paragraphDirection()
	ib.PreserveWhitespace = cs.PreserveWS
	ib.TrimTrailingEmptyLine = cs.web
	ib.MaxLines = 0
	if cs.web {
		ib.MaxLines = lineClamp(cs)
	}
	ib.BreakLongWords = cs.BreakWord
	ib.Hyphenate = cs.HyphensAuto
	ib.Language = cs.Language
	ib.RoundNormalMetrics = cs.web
	ib.LineHeightScale = 0
	if cs.LineHeight != 0 {
		ib.LineHeightScale = cs.LineHeight
		if cs.LineHeight < 0 {
			ib.LineHeightScale = -2
		}
	}
	ib.FirstIndent, ib.FirstIndentPercent = 0, 0
	if first {
		ib.FirstIndent, ib.FirstIndentPercent = cs.TextIndent, cs.TextIndentPct
	}
	ib.TabInterval, ib.TabMinGap = 0, 0
	if cs.PreserveWS {
		ib.TabInterval = tabInterval(cs)
		// A tab stop nearer than 0.5ch is skipped for the next one.
		zero, _ := qui.TextMetrics("0", fontFrom(cs))
		ib.TabMinGap = zero / 2
	}
}

// tabInterval is the distance between tab stops in px: css-text-3
// §tab-size-property counts in advances of the space character, letter-
// and word-spacing included.
func tabInterval(cs *ComputedStyle) float32 {
	if cs.TabSizePx {
		return cs.TabSize
	}
	if cs.TabSize <= 0 {
		return 0
	}
	space, _ := qui.TextMetrics(" ", fontFrom(cs))
	return cs.TabSize * (space + cs.WordSpacing)
}

// buildPseudoLeaf assembles a leaf element's ::before / text / ::after into a
// single inline run (one InlineBox), reusing the inline pool for restyle
// stability. Used when the element has generated content but no element children.
func (e *El) buildPseudoLeaf(cs *ComputedStyle) []qui.Widget {
	var ib *widgets.InlineBox
	if len(e.inlinePool) > 0 {
		ib = e.inlinePool[0]
		ib.Clear()
	} else {
		ib = widgets.NewInlineBox()
		e.inlinePool = append(e.inlinePool, ib)
	}
	configureInlineBox(ib, cs, true)
	st := ib.Style()
	st.Font = fontFrom(cs)
	st.Margin = qui.Insets{}
	st.Padding = qui.Insets{}
	st.Background = qui.Color{}
	if e.gen().pbText != "" {
		if e.web() {
			e.appendInlinePseudo(ib, e, cs, "before", "", nil)
		} else {
			ib.AddTextPaint(transformText(e.gen().pbText, e.gen().pbCS.TextTransform), fontFrom(e.gen().pbCS), e.gen().pbCS.Color, e.gen().pbCS.decoration(), e.gen().pbCS.decorationPaint(), "")
			ib.ShadowLastText(e.gen().pbCS.TextShadows)
		}
	}
	if collapseText(e.text) != "" {
		n0 := ib.PartCount()
		text := e.text
		if e.web() && (e.gen().pbCS != nil || e.gen().paCS != nil) {
			// With generated siblings, leading/trailing DOM whitespace is
			// between inline components rather than at the paragraph edge.
			text = collapseInlineFor(e.TextContent(), cs)
		}
		text = transformText(text, cs.TextTransform)
		if pcs, _, _ := pseudoStyleContent(e.node, e.engine.sheet, "first-letter", cs); pcs != nil {
			if end := firstLetterEnd(text); end > 0 {
				ib.AddTextPaint(text[:end], fontFrom(pcs), pcs.Color, pcs.decoration(), pcs.decorationPaint(), "")
				text = text[end:]
			}
		}
		ib.AddTextPaint(text, fontFrom(cs), cs.Color, cs.decoration(), cs.decorationPaint(), "")
		tagAdded(ib, n0, e, tagText)
		ib.ShadowLastText(cs.TextShadows)
	}
	if e.gen().paText != "" {
		if e.web() {
			e.appendInlinePseudo(ib, e, cs, "after", "", nil)
		} else {
			ib.AddTextPaint(transformText(e.gen().paText, e.gen().paCS.TextTransform), fontFrom(e.gen().paCS), e.gen().paCS.Color, e.gen().paCS.decoration(), e.gen().paCS.decorationPaint(), "")
			ib.ShadowLastText(e.gen().paCS.TextShadows)
		}
	}
	return []qui.Widget{ib}
}

// buildPseudoBoxes styles the ::before / ::after boxes from their computed
// styles (pbCS / paCS); syncChildren places them around the children.
func (e *El) buildPseudoBoxes() {
	mk := func(slot **El, tag, text string, pcs *ComputedStyle) {
		if pcs == nil {
			return
		}
		if *slot == nil {
			*slot = newEl(tag, e.engine)
			(*slot).elParent = e
			// Styled by its element's pass, never restyled on its own.
			e.engine.unregister(*slot)
		}
		pe := *slot
		if e.web() && !strings.HasPrefix(pcs.Display, "inline") && !pcs.PreserveWS && !pcs.PreserveNL &&
			collapseText(text) == "" {
			// A block-level box whose only content is collapsible white
			// space has no line box: the clearfix `::after { content: " ";
			// display: table }` is 0 tall, not a line (Apple's footer).
			text = ""
		}
		pe.text = text
		pe.node.Text = ""
		pe.applyComputed(pcs)
	}
	mk(&e.genMut().pseudoBefore, "::before", e.gen().pbText, e.gen().pbCS)
	mk(&e.genMut().pseudoAfter, "::after", e.gen().paText, e.gen().paCS)
}

func (e *El) ensureLabel() {
	if e.textLabel == nil {
		e.textLabel = widgets.NewLabel(e.text)
	}
}

// --- inline formatting contexts (live path) ---

// buildFlow arranges this element's content when it mixes inline-level
// and block-level children: consecutive inline-level children (leading
// text, anonymous text segments, foldable text-like elements, atomic
// inline boxes) group into anonymous runs — each an InlineBox with
// word-level wrap and shared baselines — and block children stack
// between the runs. Returns the arranged child list, or nil when the
// plain block path should be used (no text folding anywhere, or a
// flex/grid container whose children must stay separate items).
//
// Restyle re-runs this per pass, so the decision must be cheap for the
// common all-block container: the tag pre-filter rejects it without
// computing any child style.
func (e *El) buildFlow(cs *ComputedStyle) []qui.Widget {
	eng := e.engine
	if eng == nil {
		return e.arrangeFlow(cs)
	}
	// A child this arrangement stopped folding has no run or label of
	// its own (fold dropped them): build them from its standing style. A
	// walk that restyles the child afterwards does the same again; this
	// covers the rebuild that leaves the child's style alone.
	mark := len(eng.unfolded)
	out := e.arrangeFlow(cs)
	for i := mark; i < len(eng.unfolded); i++ {
		ke := eng.unfolded[i]
		if ke.folded || ke.lastCS == nil || ke.engine != eng {
			continue
		}
		ke.applyComputed(ke.lastCS)
		ke.invalidateStyledLayout()
	}
	clear(eng.unfolded[mark:])
	eng.unfolded = eng.unfolded[:mark]
	return out
}

func (e *El) arrangeFlow(cs *ComputedStyle) []qui.Widget {
	// Replaced SVG content is drawn as one image. Its title/desc text stays
	// in the DOM for accessibility, without creating inline formatting runs.
	if e.isImg() {
		return nil
	}
	if e.folded {
		return nil // a folded element's content rides in its ancestor's run
	}
	if isFlexDisplay(cs.Display) || isGridDisplay(cs.Display) {
		// Every child is an item with a box of its own: what an inline
		// arrangement of this element folded before stands again.
		for _, k := range e.renderKids() {
			if ke, ok := k.(*El); ok {
				ke.unfold()
			}
		}
		return nil
	}
	if len(e.renderKids()) == 0 && !e.textBesideBlockPseudo(cs) {
		return nil
	}
	elementKids, kidParents := e.flatKids(cs)
	// Generated children also participate in a mixed inline/block formatting
	// context. Previously they were only assembled for leaf or flex boxes.
	if e.web() && (e.gen().pbCS != nil || e.gen().paCS != nil) {
		e.buildPseudoBoxes()
		kids := make([]qui.Widget, 0, len(elementKids)+2)
		parents := make([]*ComputedStyle, 0, len(elementKids)+2)
		if e.gen().pbCS != nil {
			kids, parents = append(kids, e.gen().pseudoBefore), append(parents, cs)
		}
		kids, parents = append(kids, elementKids...), append(parents, kidParents...)
		if e.gen().paCS != nil {
			kids, parents = append(kids, e.gen().pseudoAfter), append(parents, cs)
		}
		elementKids, kidParents = kids, parents
	}
	hasFoldCandidate := e.text != "" || e.web()
	for _, k := range elementKids {
		if ke, ok := k.(*El); ok {
			if ke.isTextSeg() || foldableTag(ke.tag, e.web()) {
				hasFoldCandidate = true
				break
			}
			// CSS can turn a block tag (e.g. a list wrapper) into an
			// ordinary inline box. Its children share the enclosing IFC.
			if e.web() {
				if kcs := e.childStyle(ke, cs); kcs != nil && kcs.Display == "inline" && !ke.isImg() && !ke.hasNaturalSize() {
					hasFoldCandidate = true
					break
				}
			}
		}
	}
	if !hasFoldCandidate {
		return nil
	}

	// One style computation per child; classify each as foldable text,
	// atomic inline, or block.
	const (
		kindFold = iota
		kindAtomic
		kindBlock
		kindAside // display:none / out of flow: kept, but never splits a run
	)
	kinds := make([]int, len(elementKids))
	styles := make([]*ComputedStyle, len(elementKids))
	for _, k := range elementKids {
		if ke, ok := k.(*El); ok {
			ke.unfold() // appendInlineChild re-marks what still folds
		}
	}
	anyFold := e.text != ""
	for i, k := range elementKids {
		ke, ok := k.(*El)
		if !ok {
			kinds[i] = kindAtomic // non-El widget rides on the line
			continue
		}
		if ke.tag == "#comment" {
			kinds[i] = kindAside // no box at all (a script DOM keeps it)
			continue
		}
		kcs := e.childStyle(ke, kidParents[i])
		styles[i] = kcs
		switch {
		case ke.isTextSeg():
			kinds[i] = kindFold
			if textMatters(ke.text, kcs) {
				anyFold = true
			}
		case e.web() && kcs != nil && (kcs.Display == "none" || kcs.Position == "absolute" || kcs.Position == "fixed"):
			kinds[i] = kindAside
		case kcs != nil && kcs.Display == "inline" && ke.hasBlockLevelChild(kcs):
			ke.blockInInline = true
			kinds[i] = kindBlock
		case kcs != nil && strings.HasPrefix(kcs.Display, "inline"):
			ke.blockInInline = false
			if foldableInline(ke, kcs) {
				kinds[i] = kindFold
				anyFold = true
			} else {
				kinds[i] = kindAtomic
				anyFold = anyFold || e.web()
			}
		default:
			kinds[i] = kindBlock
		}
	}
	// Whitespace between two inline-level siblings is a word space on their
	// line (`<button>A</button> <button>B</button>`), so even a run of only
	// atomic boxes needs an inline run to keep it.
	// The neighbours that count are the in-flow boxes: out-of-flow boxes,
	// display:none, comments and other collapsible whitespace generate
	// nothing on the line (Chromium's Text::TextLayoutObjectIsNeeded looks
	// at the previous in-flow layout object, and whitespace after
	// whitespace makes none). Vue's `<!---->` placeholders between blocks
	// once made the whitespace between them a "word space": the children
	// were regrouped into runs and an earlier absolute box moved behind a
	// later block, painting Bilibili's player placeholder over its video.
	inFlow := func(i, step int) int {
		for i += step; i >= 0 && i < len(elementKids); i += step {
			if kinds[i] == kindAside {
				continue
			}
			if ke, ok := elementKids[i].(*El); ok && ke.isTextSeg() && !textMatters(ke.text, styles[i]) {
				continue
			}
			return i
		}
		return -1
	}
	for i, k := range elementKids {
		if anyFold {
			break
		}
		ke, ok := k.(*El)
		if !ok || !ke.isTextSeg() {
			continue
		}
		prev, next := inFlow(i, -1), inFlow(i, 1)
		if prev < 0 || next < 0 {
			continue
		}
		if kinds[prev] != kindBlock && kinds[next] != kindBlock {
			anyFold = true
		}
	}
	if !anyFold {
		if e.web() && (e.gen().pbCS != nil || e.gen().paCS != nil) {
			// All block-level, generated boxes included: they stack like
			// any block child (a `::before { clear: both; display: block }`
			// clearfix has to be in the flow to clear). Collapsible
			// whitespace between blocks generates nothing.
			out := make([]qui.Widget, 0, len(elementKids))
			for _, k := range elementKids {
				if ke, ok := k.(*El); ok && ke.isTextSeg() {
					continue
				}
				out = append(out, k)
			}
			return out
		}
		return nil
	}

	// Assemble: runs of fold/atomic children become InlineBoxes (reused
	// from the pool so their tree position is stable across restyles);
	// block children pass through between the runs.
	var out []qui.Widget
	poolUsed := 0
	var run []int
	pendingLead := e.text != "" // element's own text precedes all children
	flushRun := func() {
		leading := pendingLead
		if len(run) == 0 && (!leading || !textMatters(e.text, cs)) {
			return
		}
		pendingLead = false
		defer func() { run = run[:0] }()
		// Meaningful-content check mirrors the one-shot path: a run of
		// only inter-block whitespace produces nothing; a run whose only
		// content is one atomic box is that box directly (no wrapper).
		// Foldable ELEMENTS always count (their text may be nested).
		meaningfulText := leading && textMatters(e.text, cs)
		var atomics []int
		for _, i := range run {
			ke, _ := elementKids[i].(*El)
			if kinds[i] == kindAside {
				continue
			}
			if kinds[i] == kindAtomic {
				atomics = append(atomics, i)
				continue
			}
			if ke != nil && (!ke.isTextSeg() || textMatters(ke.text, styles[i])) {
				if e.web() && !ke.isTextSeg() && !inlineHasContent(ke, styles[i]) {
					continue // an empty inline (`<a id=top></a>`) makes no line
				}
				meaningfulText = true
			}
		}
		if !meaningfulText && len(atomics) == 0 {
			// No line box: its empty inline elements have no box of their
			// own either, so their out-of-flow descendants stay this
			// box's asides rather than reattaching to them.
			for _, i := range run {
				if ke, ok := elementKids[i].(*El); ok && kinds[i] == kindFold && !ke.isTextSeg() &&
					len(e.foldedOutOfFlow(ke, styles[i], 0)) > 0 {
					ke.fold()
				}
			}
			return
		}
		if !e.web() && !meaningfulText && len(atomics) == 1 {
			out = append(out, elementKids[atomics[0]])
			return
		}
		var ib *widgets.InlineBox
		if poolUsed < len(e.inlinePool) {
			ib = e.inlinePool[poolUsed]
			keepFocusAcross(ib)
			ib.Clear()
		} else {
			ib = widgets.NewInlineBox()
			e.inlinePool = append(e.inlinePool, ib)
		}
		poolUsed++
		configureInlineBox(ib, cs, len(out) == 0)
		ib.Strut = e.web()
		ib.StrutNeedsText = e.engine != nil && e.engine.opts.Quirks != NoQuirksMode
		// Box model stays on the element's Box (applyBox already ran);
		// the InlineBox carries only typography.
		st := ib.Style()
		st.Font = fontFrom(cs)
		st.Margin = qui.Insets{}
		st.Padding = qui.Insets{}
		st.Background = qui.Color{}
		// A text node is a part; an element is about a span and a text
		// part (more when nested): reserve for that, and give back what
		// the run did not use (Compact).
		spans := 0
		for _, i := range run {
			if ke, ok := elementKids[i].(*El); ok && !ke.isTextSeg() {
				spans++
			}
		}
		ib.Reserve(len(run)+spans/4+1, spans)
		if leading {
			n0 := ib.PartCount()
			ib.AddTextPaint(transformText(e.text, cs.TextTransform), fontFrom(cs), cs.Color, cs.decoration(), cs.decorationPaint(), "")
			tagAdded(ib, n0, e, tagText)
			ib.ShadowLastText(cs.TextShadows)
		}
		for _, i := range run {
			ke, ok := elementKids[i].(*El)
			if !ok {
				ib.AddBox(elementKids[i], qui.InlineBaseline)
				continue
			}
			if kinds[i] == kindAside {
				if ke.gen().staticMarker == nil {
					ke.genMut().staticMarker = newStaticMarker()
				}
				ib.AddBox(ke.gen().staticMarker, qui.InlineTop)
				continue
			}
			e.appendInlineChild(ib, ke, styles[i], cs, "", nil)
		}
		ib.Compact()
		out = append(out, ib)
	}
	var aside []qui.Widget
	if e.web() {
		// Out-of-flow boxes inside folded inline elements have no widget
		// of their own parent to hang from: they ride along as this box's
		// asides and their containing block positions them.
		for i, k := range elementKids {
			if ke, ok := k.(*El); ok && kinds[i] == kindFold && !ke.isTextSeg() {
				aside = append(aside, e.foldedOutOfFlow(ke, styles[i], 0)...)
			}
		}
	}
	for i := range elementKids {
		switch kinds[i] {
		case kindBlock:
			if i == 0 && pendingLead && elementKids[0] == qui.Widget(e.gen().pseudoBefore) {
				// A block ::before comes before the element's own text,
				// which then starts the first run after it.
				out = append(out, elementKids[i])
				continue
			}
			flushRun()
			out = append(out, elementKids[i])
			continue
		case kindAside:
			aside = append(aside, elementKids[i])
			if ke, ok := elementKids[i].(*El); ok && styles[i] != nil && styles[i].InlineStatic && (!(styles[i].HasLeft || styles[i].HasRight) || !(styles[i].HasTop || styles[i].HasBottom)) {
				// Mark its place in the line for its static position.
				run = append(run, i)
			} else if ok && styles[i] != nil && (styles[i].Position == "absolute" || styles[i].Position == "fixed") {
				// A block-level out-of-flow box also needs its original place when
				// inline runs cause the actual absolute children to be collected last.
				flushRun()
				if ke.gen().staticMarker == nil {
					ke.genMut().staticMarker = newStaticMarker()
				}
				out = append(out, ke.gen().staticMarker)
			} else if ok {
				if ke.gen().staticMarker != nil {
					ke.genMut().staticMarker = nil
				}
			}
			continue
		}
		run = append(run, i)
	}
	flushRun()
	return append(out, aside...)
}

// textBesideBlockPseudo reports a text-only element with an in-flow
// block-level ::before / ::after: the generated box is a block of its own
// above or below the text's line box (`::before{display:block}`), not a
// part of the text's run — buildFlow arranges it. A nowrap ellipsis text
// keeps its Label (pseudoKids stack the boxes): runs have no ellipsis.
func (e *El) textBesideBlockPseudo(cs *ComputedStyle) bool {
	if !e.web() || e.text == "" || (cs.Ellipsis && cs.NoWrap) || e.media().iconSrc != nil || e.isControl() || e.ctl().backing != nil {
		return false
	}
	return blockLevelPseudo(e.gen().pbCS) || blockLevelPseudo(e.gen().paCS)
}

// blockLevelPseudo: a generated box that is block-level and in flow.
func blockLevelPseudo(pcs *ComputedStyle) bool {
	return pcs != nil && pcs.Display != "none" && pcs.Display != "contents" && pcs.Display != "" &&
		!strings.HasPrefix(pcs.Display, "inline") && pcs.Position != "absolute" &&
		pcs.Position != "fixed" && pcs.Float == ""
}

// flatKids is the element's children as its layout sees them: a
// display:contents child generates no box, so its own children (flattened
// the same way) take its place. parents[i] is the style each child
// inherits from (this element's, or a contents child's).
func (e *El) flatKids(cs *ComputedStyle) (kids []qui.Widget, parents []*ComputedStyle) {
	// Before the mount nothing is styled (cs is nil): the first Restyle
	// applies every element and flattens its display:contents children
	// then. Styling each child here to look for one ran the whole
	// document's cascade a first time against no parent, for nothing.
	unstyled := cs == nil && e.engine != nil && e.engine.root == nil
	if unstyled || e.engine == nil || e.engine.sheet == nil || !e.engine.sheet.HasDisplayContents && len(e.engine.shadowRoots) == 0 {
		parents = make([]*ComputedStyle, len(e.renderKids()))
		for i := range parents {
			parents[i] = cs
		}
		return e.renderKids(), parents
	}
	var walk func(owner *El, ocs *ComputedStyle, depth int)
	walk = func(owner *El, ocs *ComputedStyle, depth int) {
		for _, k := range owner.renderKids() {
			if ke, ok := k.(*El); ok && !ke.isTextSeg() && depth < 32 {
				if kcs := owner.childStyle(ke, ocs); kcs != nil && kcs.Display == "contents" {
					walk(ke, kcs, depth+1)
					continue
				}
			}
			kids = append(kids, k)
			parents = append(parents, ocs)
		}
	}
	walk(e, cs, 0)
	return kids, parents
}

// boxParent is the nearest ancestor that generates a box (skipping
// display:contents ones) — the element whose layout places this one.
func (e *El) boxParent() *El {
	p := e.inheritParent()
	for p != nil && (p.sdom().shadowHost != nil || p.lastCS != nil && p.lastCS.Display == "contents") {
		p = p.inheritParent()
	}
	return p
}

// renderableKids filters out anonymous whitespace-only text segments —
// meaningful only as word gaps inside an inline run, never as standalone
// children.
func renderableKids(kids []qui.Widget) []qui.Widget {
	// Contiguous text — adjacent text nodes, also across comments and
	// display:none elements, which generate no box — is ONE anonymous item
	// (CSS Flexbox § 4, CSS 2.1 § 9.2.2.1): the first segment renders the
	// run's text and the rest render nothing. Scripts split text into
	// separate nodes all the time (`v{version}`).
	var lead *El
	var run strings.Builder
	finish := func() {
		if lead == nil {
			return
		}
		if t := run.String(); t != lead.text {
			lead.layMut().mergedText, lead.layMut().mergeLead = t, true
		}
		lead.refreshSegLabel()
		lead = nil
	}
	out := make([]qui.Widget, 0, len(kids))
	for _, k := range kids {
		ke, ok := k.(*El)
		if !ok {
			finish()
			out = append(out, k)
			continue
		}
		switch {
		case ke.isTextSeg():
			wasLead := ke.lay().mergeLead
			if l := ke.layp; l != nil {
				l.mergeLead, l.mergedText = false, ""
			}
			if lead != nil {
				run.WriteString(ke.text)
				if ke.lay().mergedAway != true {
					ke.layMut().mergedAway = true
				}
				continue
			}
			if ke.lay().mergedAway != false {
				ke.layMut().mergedAway = false
			}
			lead = ke
			run.Reset()
			run.WriteString(ke.text)
			if wasLead {
				lead.refreshSegLabel()
			}
			out = append(out, k)
		case ke.tag == "#comment" || ke.displayNone:
			out = append(out, k) // no box: the text run goes on
		default:
			finish()
			out = append(out, k)
		}
	}
	finish()
	// Whitespace-only runs render nothing — but they'd still consume flex
	// gaps as phantom items. Drop them.
	kept := out[:0]
	for _, k := range out {
		if ke, ok := k.(*El); ok && ke.isTextSeg() && collapseText(ke.segText()) == "" {
			continue
		}
		kept = append(kept, k)
	}
	return kept
}

// segText is what a text segment renders: its own text, or the whole
// run of adjacent text it heads (renderableKids).
func (e *El) segText() string {
	if e.lay().mergeLead {
		return e.lay().mergedText
	}
	return e.text
}

// refreshSegLabel re-applies a text segment's label after its run changed.
func (e *El) refreshSegLabel() {
	if e.textLabel == nil || e.lastCS == nil {
		return
	}
	applyTextStyle(e.textLabel, collapseFor(e.segText(), e.lastCS), e.lastCS, textLabelOpts{boxless: true})
}

// foldableInline reports whether a child element can fold into the parent's
// inline run as styled text spans. Anything that needs to stay a REAL
// widget — its own hit-testing (handlers, drag), addressability (#id),
// painted box decorations (badge backgrounds/borders), controls, icons,
// or a non-inline computed display — is kept as an atomic inline box
// instead, so behavior never silently degrades.
func foldableInline(c *El, cs *ComputedStyle) bool {
	if c.isTextSeg() {
		return true // anonymous text always folds
	}
	if (!foldableTag(c.tag, c.web()) && !(c.web() && cs != nil && cs.Display == "inline" && !c.isImg() && !c.hasNaturalSize())) || c.isControl() || c.isButtonInput() || c.isFileInput() || c.media().iconSrc != nil {
		return false
	}
	// A <label for=…> stays a real widget so its click can focus/toggle the
	// associated control (the onClick is wired in the label's own applyComputed,
	// which runs after this fold decision).
	if c.tag == "label" && strings.TrimSpace(c.attrs["for"]) != "" {
		return false
	}
	// Anything that needs to receive events on its own must stay a real
	// widget: folded text has no widget to dispatch to.
	if c.ev().onClick != nil || c.ev().onClickMods != nil || c.ev().onContextMenu != nil ||
		c.ev().draggable || c.ev().dragHandle || c.ev().onDrop != nil || c.ev().onDragOver != nil ||
		c.ev().onMouseEnter != nil || c.ev().onMouseLeave != nil || c.ev().onDoubleClick != nil ||
		c.ev().onWheel != nil || c.ev().onKeyDown != nil || c.ev().onKeyUp != nil ||
		c.ev().onFocus != nil || c.ev().onBlur != nil {
		return false
	}
	if c.ev().onPinch != nil {
		return false
	}
	if c.web() {
		// A web page's inline elements are CSS inline boxes: they fold
		// into the run as spans (InlineBox.OpenSpan) that carry their
		// own box decoration and :hover text style, so links and code
		// wrap across lines like they do in a browser.
		return cs == nil || ((cs.Display == "" || cs.Display == "inline") && spanFoldable(cs))
	}
	if c.attrs["id"] != "" {
		return false
	}
	if cs != nil {
		if cs.Display != "" && cs.Display != "inline" {
			return false
		}
		if cs.isVisualBox() {
			return false
		}
		// A text-only :hover/:focus/:active variant (e.g. `a:hover{color}`)
		// needs the element to stay a real widget so El.Draw can recolor it
		// per interactive state — a folded text span can't track hover.
		if cs.textStateDiffers() {
			return false
		}
	}
	return true
}

// childStyle computes a child's style against this element's stylesheet.
// The engine walk recomputes the same values when it descends into the
// child — deterministic, slightly redundant; subtree-scoped restyle can
// remove the recompute later.
// hasBlockLevelChild reports whether an inline element (styled cs) has an
// in-flow block-level child — directly, or through a nested inline that
// itself does.
func (e *El) hasBlockLevelChild(cs *ComputedStyle) bool {
	for _, k := range e.renderKids() {
		ke, ok := k.(*El)
		if !ok || ke.isTextSeg() {
			continue
		}
		kcs := e.childStyle(ke, cs)
		if kcs == nil || kcs.Display == "none" || kcs.Position == "absolute" || kcs.Position == "fixed" {
			continue
		}
		if !strings.HasPrefix(kcs.Display, "inline") && kcs.Display != "contents" {
			return true
		}
		if kcs.Display == "inline" && ke.hasBlockLevelChild(kcs) {
			return true
		}
	}
	return false
}

func (e *El) childStyle(c *El, parent *ComputedStyle) *ComputedStyle {
	if c == e.gen().pseudoBefore {
		return e.gen().pbCS
	}
	if c == e.gen().pseudoAfter {
		return e.gen().paCS
	}
	if c.isTextSeg() {
		return parent // text segments match no selectors; pure inheritance
	}
	if e.engine == nil || e.engine.sheet == nil {
		return parent
	}
	if cs := e.engine.keptKidStyle(e, c, parent); cs != nil {
		return cs
	}
	return e.engine.computeMemo(c.node, parent)
}

// appendInlineChild folds one child into the inline box: spans for a
// foldable inline element (recursing into nested inline markup,
// inheriting an enclosing <a>'s href, and the <a> itself as the run's link
// source), an atomic box otherwise. Block-level descendants are
// break-wrapped onto their own lines (anonymous-block approximation).
func (e *El) appendInlineChild(ib *widgets.InlineBox, ke *El, kcs, parent *ComputedStyle, href string, link *El) {
	if kcs != nil && kcs.Display == "contents" {
		for _, w := range ke.renderKids() {
			if child, ok := w.(*El); ok {
				ccs := e.childStyle(child, kcs)
				if ccs != nil && ccs.Display != "none" {
					e.appendInlineChild(ib, child, ccs, kcs, href, link)
				}
			} else {
				ib.AddBox(w, qui.InlineBaseline)
			}
		}
		return
	}

	// Text decorations reach inline descendants through their computed
	// applied decorations (appliedDecorations), each line in its
	// decorating box's own paint.
	if ke.tag == "br" {
		n0 := ib.PartCount()
		ib.AddBreak()
		tagAdded(ib, n0, ke, tagBreak)
		return
	}
	if ke.isTextSeg() {
		ke.fold() // the run shows its text: no label of its own
		if kcs == nil {
			kcs = parent
		}
		t := collapseInlineFor(ke.text, kcs)
		if t != "" {
			n0 := ib.PartCount()
			ib.AddLinkText(transformText(t, kcs.TextTransform), fontFrom(kcs), kcs.Color, kcs.decoration(), kcs.decorationPaint(), href, linkSource(link))
			tagAdded(ib, n0, ke, tagText)
			ib.ShadowLastText(kcs.TextShadows)
		}
		return
	}
	if !foldableInline(ke, kcs) {
		if kcs != nil && (kcs.Display == "block" || kcs.Display == "flex" || kcs.Display == "grid") {
			ib.AddBreak()
			n0 := ib.PartCount()
			ib.AddBox(ke, inlineVAlignOf(kcs))
			tagAdded(ib, n0, ke, tagBox)
			ib.AddBreak()
		} else {
			n0 := ib.PartCount()
			ib.AddBox(ke, inlineVAlignOf(kcs))
			tagAdded(ib, n0, ke, tagBox)
		}
		return
	}
	ke.fold()
	if ke.tag == "a" {
		if v := ke.attrs["href"]; v != "" {
			href, link = v, ke
		}
	}
	if kcs == nil {
		kcs = parent
	}
	if e.web() {
		ib.OpenSpan(inlineSpanStyle(ke, kcs, parent))
		defer ib.CloseSpan()
	} else if kcs.HasBackground {
		// An app's folded span keeps its line metrics, but its background
		// is painted behind its text on every line it runs across, as in
		// Chrome — not dropped (a highlighted word in wrapped text).
		ib.OpenSpan(widgets.InlineSpanStyle{Background: kcs.Background, Source: ke})
		defer ib.CloseSpan()
	}
	e.appendInlinePseudo(ib, ke, kcs, "before", href, link)
	text := ke.text
	if e.web() {
		text = collapseInlineFor(ke.TextContent(), kcs)
	}
	if text != "" {
		n0 := ib.PartCount()
		ib.AddLinkText(transformText(text, kcs.TextTransform), fontFrom(kcs), kcs.Color, kcs.decoration(), kcs.decorationPaint(), href, linkSource(link))
		tagAdded(ib, n0, ke, tagText)
		ib.ShadowLastText(kcs.TextShadows)
	}
	for _, k := range ke.renderKids() {
		if kke, ok := k.(*El); ok {
			kkcs := e.childStyle(kke, kcs)
			if e.web() && kkcs != nil && (kkcs.Display == "none" || kkcs.Position == "absolute" || kkcs.Position == "fixed") {
				continue // out of the run (an absolute one is not drawn yet)
			}
			e.appendInlineChild(ib, kke, kkcs, kcs, href, link)
		} else {
			ib.AddBox(k, qui.InlineBaseline)
		}
	}
	e.appendInlinePseudo(ib, ke, kcs, "after", href, link)
}

// Generated content belongs inside the inline box even when that element
// was folded into an ancestor's text run rather than materialized as a widget.
func (e *El) appendInlinePseudo(ib *widgets.InlineBox, owner *El, parent *ComputedStyle, which, href string, link *El) {
	if !e.web() || e.engine == nil || e.engine.sheet == nil {
		return
	}
	cs, content, has := pseudoStyleContent(owner.node, e.engine.sheet, which, parent)
	if !has || cs == nil || cs.Display == "none" || content == "none" || content == "normal" || cs.Position == "fixed" {
		return
	}
	txt := unquoteContentWith(content, owner.node, func(fn cssFunction) string { return owner.counterContent(fn, which, parent, cs) })
	if cs.Position != "absolute" && cs.Display == "inline" && !cs.isVisualBox() && !cs.HasBackground &&
		cs.Padding.Horizontal() == 0 && cs.Margin.Horizontal() == 0 {
		ib.AddLinkText(transformText(txt, cs.TextTransform), fontFrom(cs), cs.Color, cs.decoration(), cs.decorationPaint(), href, linkSource(link))
		return
	}
	slot := &owner.genMut().pseudoBefore
	if which == "after" {
		slot = &owner.genMut().pseudoAfter
	}
	if *slot == nil {
		*slot = newEl("::"+which, e.engine)
		(*slot).elParent = owner
		e.engine.unregister(*slot)
	}
	pe := *slot
	pe.text = txt
	pe.applyComputed(cs)
	if cs.Position == "absolute" {
		// Auto insets use the static position immediately after this text. The
		// zero-width anchor paints inside the inline's existing trailing padding.
		if cs.HasLeft || cs.HasRight || cs.HasTop || cs.HasBottom {
			return
		}
		if pe.gen().inlinePseudo == nil {
			a := &inlinePseudoAnchor{Box: *widgets.NewBox(nil)}
			a.SetSelf(a)
			pe.genMut().inlinePseudo = a
		}
		pe.Positioned = false
		pe.SetOutOfFlow(false)
		a := pe.gen().inlinePseudo
		a.child = pe
		a.SetChildren(pe)
		a.size = qui.MeasureConstrained(pe, qui.Size{})
		a.margin = cs.Margin.Left
		ib.AddBox(a, qui.InlineBaseline)
		return
	}
	ib.AddBox(pe, inlineVAlignOf(cs))
}

// spanLineHeight is a span's line-height scale: < 0 for normal.
func spanLineHeight(cs *ComputedStyle) float32 {
	if cs.LineHeight < 0 {
		return -2
	}
	if cs.LineHeight > 0 {
		return cs.LineHeight
	}
	return -1
}

// inlineHasContent reports whether a folded inline element contributes
// anything to a line: text, a forced break, an atomic box, or a
// horizontal edge (CSS 2.1 § 9.4.2: a line box with none of these is
// treated as zero-height).
func inlineHasContent(e *El, styles ...*ComputedStyle) bool {
	cs := e.lastCS
	if len(styles) > 0 {
		cs = styles[0]
	}
	if e.IsComment() || cs != nil && cs.Display == "none" {
		return false
	}
	if collapseText(e.text) != "" || e.tag == "br" {
		return true
	}
	if e.hasGeneratedContent(cs) {
		return true // generated content (an icon font's ::before glyph)
	}
	if cs != nil && cs.Padding.Left+cs.Padding.Right+cs.Margin.Left+cs.Margin.Right+cs.BorderWidth > 0 {
		return true
	}
	for _, w := range e.renderKids() {
		ke, ok := w.(*El)
		if !ok {
			return true
		}
		kcs := e.childStyle(ke, cs)
		if ke.IsComment() || kcs != nil && kcs.Display == "none" {
			continue
		}
		if kcs != nil && (kcs.Position == "absolute" || kcs.Position == "fixed") {
			continue // out of flow: puts nothing on a line (CSS 2.1 §9.4.2)
		}
		if ke.isTextSeg() {
			if collapseText(ke.text) != "" {
				return true
			}
			continue
		}
		if !foldableTag(ke.tag, e.web()) || inlineHasContent(ke, kcs) {
			return true
		}
	}
	return false
}

// spanFoldable reports whether an inline element's style can be painted
// as an InlineBox span (web-compat): backgrounds, borders, padding, radius
// and text-only :hover changes can; shadows, gradients, opacity,
// filters and box-changing :hover variants still need a widget of their
// own. Width / height do not apply to inline boxes at all.
func spanFoldable(cs *ComputedStyle) bool {
	// opacity: 1 (`all: unset` declares it) changes nothing a span can't
	// draw: Apple's empty `#globalheader { all: unset }` became an atomic
	// box and a 25px line above the page.
	if cs.HasShadow || cs.Gradient != nil || textBackgroundClip(cs) || cs.HasOpacity && cs.Opacity < 1 || cs.Transform != nil ||
		cs.Filter != nil || cs.ClipPath != nil || cs.Mask != nil || cs.BackdropFilter != nil {
		return false
	}
	// Inline spans already paint background changes without becoming atomic
	// boxes (whose border would incorrectly include the entire line height).
	if (cs.AncestorHover != nil && boxDecorationsDiffer(cs, cs.AncestorHover)) || (cs.AncestorFocus != nil && boxDecorationsDiffer(cs, cs.AncestorFocus)) || (cs.AncestorActive != nil && boxDecorationsDiffer(cs, cs.AncestorActive)) {
		return false
	}
	for _, v := range []*ComputedStyle{cs.Hover, cs.Focus, cs.FocusVisible, cs.Active} {
		if v == nil {
			continue
		}
		// Background is handled by the span's retained paint state. Use the
		// shared comparison for borders so an unpainted currentColor border
		// does not make a text-color-only variant atomic.
		paint := *v
		paint.HasBackground, paint.Background = cs.HasBackground, cs.Background
		if boxDecorationsDiffer(cs, &paint) {
			return false
		}
	}
	return true
}

// inlineSpanStyle is a folded inline element's span decoration.
func inlineSpanStyle(e *El, cs, parent *ComputedStyle) widgets.InlineSpanStyle {
	st := widgets.InlineSpanStyle{
		NoWrap:          cs.NoWrap,
		Hyphenate:       cs.HyphensAuto,
		LineHeightScale: spanLineHeight(cs),
		Font:            fontFrom(cs),
		Padding:         cs.Padding,
		Margin:          qui.Insets{Left: cs.Margin.Left, Right: cs.Margin.Right},
		Radius:          cs.Radius,
		Source:          e,
	}
	if cs.BackgroundImageURL != "" {
		e.applyBackgroundImage(cs)
		st.BackgroundImage = func(r qui.Rect) qui.Shader {
			if e.Box.BackgroundShader != nil {
				return e.Box.BackgroundShader(r)
			}
			return nil
		}
	}
	if cs.HasBackground {
		st.Background = cs.Background
	}
	if cs.BorderStyle != qui.BorderNone {
		if cs.HasSideBorders {
			st.Border = cs.SideWidths
			st.BorderColor = cs.SideColors.Top
			if st.Border.Top == 0 {
				st.BorderColor = cs.SideColors.Left
			}
		} else if cs.BorderWidth > 0 {
			w := cs.BorderWidth
			st.Border = qui.Insets{Top: w, Right: w, Bottom: w, Left: w}
			st.BorderColor = cs.BorderColor
		}
	}
	pfs := cs.FontSize
	if parent != nil {
		pfs = parent.FontSize
	}
	switch v := strings.ToLower(strings.TrimSpace(cs.raw["vertical-align"])); v {
	case "super": // Blink: the parent's font size / 3 + 1
		st.BaselineShift = pfs/3 + 1
	case "sub": // Blink: the parent's font size / 5 + 1
		st.BaselineShift = -(pfs/5 + 1)
	case "middle":
		if e.web() && parent != nil {
			scale := cs.LineHeight
			if scale < 0 {
				scale = -2
			}
			ascent, descent := qui.CSSInlineMetrics(fontFrom(cs), scale)
			metrics := qui.FontMetricsFor(fontFrom(parent))
			st.BaselineShift = float32(metrics.XHeight)/128 - (ascent-descent)/2
		}
	case "", "baseline", "top", "bottom", "text-top", "text-bottom":
	default:
		if px, ok := parseLength(v, cs.FontSize, cs.LineHeight*cs.FontSize); ok {
			st.BaselineShift = px
		}
	}
	if h := cs.Hover; h != nil && (h.Color != cs.Color || h.decoration() != cs.decoration() ||
		(h.HasBackground && h.Background != cs.Background)) {
		st.Hover = &widgets.InlineSpanHover{
			HasColor: h.Color != cs.Color, Color: h.Color,
			HasDeco: h.decoration() != cs.decoration(), Decoration: h.decoration(), DecoPaint: h.decorationPaint(),
		}
		if h.HasBackground && h.Background != cs.Background {
			st.Hover.Background = h.Background
			st.Hover.HasBackground = true
		}
	}
	if cs.Focus != nil || cs.FocusVisible != nil || cs.Active != nil {
		st.State = func() *widgets.InlineSpanHover {
			v := cs
			if e.Focused() && cs.Focus != nil {
				v = cs.Focus
			}
			if e.FocusVisibleNow() && cs.FocusVisible != nil {
				v = cs.FocusVisible
			}
			if e.Pressed() && cs.Active != nil {
				v = cs.Active
			}
			if v == cs {
				return nil
			}
			return &widgets.InlineSpanHover{HasColor: v.Color != cs.Color, Color: v.Color, HasDeco: v.decoration() != cs.decoration(), Decoration: v.decoration(), DecoPaint: v.decorationPaint(), HasBackground: v.HasBackground != cs.HasBackground || v.Background != cs.Background, Background: v.Background}
		}
	}
	return st
}

// intAttr parses a positive integer attribute, or returns def.
func intAttr(v string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return n
	}
	return def
}

// fold marks e as riding in an ancestor's inline run. It has no box of
// its own while it does, so the run, label and children it arranged for
// itself go: a page of highlighted code is mostly such spans, and each
// one's unused run cost more than the element. buildFlow rebuilds them
// for an element that stops folding.
func (e *El) fold() {
	e.folded = true
	if e.flowKids == nil && e.inlinePool == nil && e.textLabel == nil {
		return
	}
	e.flowKids, e.inlinePool, e.textLabel = nil, nil, nil
	if !e.isControl() && !e.isCanvas() && !e.isImg() && !e.ctl().hostsWidget && e.media().iconSrc == nil && !e.overflowScroll {
		e.setContainerChildren(nil)
	}
}

// unfold clears the folded mark on e and its folded descendants, so a
// restyle that stops folding them lets them own their children again.
func (e *El) unfold() {
	if !e.folded {
		return
	}
	e.folded = false
	if e.engine != nil {
		e.engine.unfolded = append(e.engine.unfolded, e)
	}
	for _, k := range e.renderKids() {
		if ke, ok := k.(*El); ok {
			ke.unfold()
		}
	}
}

// linkSource is the LinkSource a folded run carries: the <a> element, or
// nil (a typed nil *El would not compare equal to a plain nil).
func linkSource(a *El) any {
	if a == nil {
		return nil
	}
	return a
}

// hasNaturalSize reports a custom element sized as a replaced element
// (ElementDef.NaturalSize).
func (e *El) hasNaturalSize() bool {
	if e.ctl().canvasUser == nil || e.ctl().hostsWidget {
		return false
	}
	def, ok := lookupElement(e.tag)
	return ok && def.NaturalSize != nil
}

// isCanvas reports whether this is a <canvas> element — a replaced leaf
// whose content is supplied by the caller (SetCanvasDraw / SetCanvas).
func (e *El) isCanvas() bool {
	if e.tag == "canvas" || e.ctl().hostsWidget {
		return true
	}
	_, custom := lookupElement(e.tag)
	return custom
}

// canvasSize resolves the canvas region's pixel size from CSS. The
// intrinsic size is the width / height attributes (HTML's 300×150 when
// absent or invalid); one CSS dimension alone keeps that aspect ratio.
func (e *El) canvasSize(cs *ComputedStyle) (w, h float32) {
	iw, ih := canvasAttrDim(e, "width", 300), canvasAttrDim(e, "height", 150)
	w, h = iw, ih
	switch {
	case cs.HasWidth && cs.HasHeight:
		w, h = cs.Width, cs.Height
	case cs.HasWidth:
		w = cs.Width
		if iw > 0 {
			h = w * ih / iw
		}
	case cs.HasHeight:
		h = cs.Height
		if ih > 0 {
			w = h * iw / ih
		}
	}
	return w, h
}

// canvasAttrDim is a canvas width / height attribute: a non-negative
// integer, else def (HTML's "rules for parsing non-negative integers").
func canvasAttrDim(e *El, name string, def float32) float32 {
	v, ok := e.Attr(name)
	if !ok {
		return def
	}
	v = strings.TrimSpace(v)
	n, digits := 0, 0
	for _, r := range v {
		if r < '0' || r > '9' {
			break
		}
		if n < 1<<24 {
			n = n*10 + int(r-'0')
		}
		digits++
	}
	if digits == 0 {
		return def
	}
	return float32(n)
}

// ensureCanvas (re)builds the widget backing a <canvas> leaf: the caller's
// widget (SetCanvas), a canvasLeaf wrapping the caller's paint callback
// (SetCanvasDraw), or a light placeholder when neither is wired. Reuses an
// existing canvasLeaf across restyles so its tree position stays stable.
func (e *El) ensureCanvas(cs *ComputedStyle) {
	if e.ctl().canvasUser == nil && e.ctl().canvasDraw == nil {
		if def, ok := lookupElement(e.tag); ok && def.Create != nil {
			e.ctlMut().canvasUser = def.Create(e)
		}
	}
	w, h := e.canvasSize(cs)
	switch {
	case e.ctl().canvasUser != nil:
		e.ctlMut().canvasWidget = e.ctl().canvasUser
		if st := e.ctl().canvasWidget.Style(); st != nil {
			if cs.HasWidth {
				st.Width = w
			}
			if cs.HasHeight {
				st.Height = h
			}
		}
	case e.ctl().canvasDraw != nil:
		if cl, ok := e.ctl().canvasWidget.(*canvasLeaf); ok && !cl.placeholder {
			cl.draw, cl.w, cl.h = e.ctl().canvasDraw, w, h
		} else {
			e.ctlMut().canvasWidget = newCanvasLeaf(e.ctl().canvasDraw, w, h)
		}
	default:
		if cl, ok := e.ctl().canvasWidget.(*canvasLeaf); ok && cl.placeholder {
			cl.w, cl.h = w, h
		} else {
			cl := newCanvasLeaf(canvasPlaceholderDraw, w, h)
			cl.placeholder = true
			e.ctlMut().canvasWidget = cl
		}
	}
}

// ensureImg loads (or reloads on src change) the widget backing an <img>
// element: an svgImage for .svg sources (tinted with the text color), a
// raster widgets.Image otherwise, or a light placeholder box when the
// source can't be loaded. Relative paths resolve against the engine's
// BaseDir option.
func (e *El) ensureImg(cs *ComputedStyle) {
	if e.media().imgData != nil {
		iw, ok := e.media().imgWidget.(*widgets.Image)
		if !ok || iw.Image != e.media().imgData {
			iw = widgets.NewImage(e.media().imgData)
			e.mediaMut().imgWidget = iw
		}
		if e.media().imgSrc != "\x00data" {
			e.mediaMut().imgSrc = "\x00data"
		} // never equal to a src: dropping the image reloads
		iw.Fit = objectFit(cs)
		return
	}
	if e.media().inlineSVG != nil {
		e.inlineSVGPaints(cs)
		// Intrinsic size: numeric width / height attributes; ratio: the
		// viewBox (else that size); CSS sizes win (an <svg> with neither
		// is 300×150, the replaced-element default).
		attrPx := func(k string) float32 {
			if l := svgLength(e.attrs[k]); strings.HasSuffix(l, "px") {
				if f, err := strconv.ParseFloat(strings.TrimSuffix(l, "px"), 32); err == nil {
					return float32(f)
				}
			}
			return 0
		}
		w, h := attrPx("width"), attrPx("height")
		ratio := float32(0)
		if vb := e.media().inlineSVG.ViewBox; vb.W > 0 && vb.H > 0 {
			ratio = float32(vb.W / vb.H)
		} else if w > 0 && h > 0 {
			ratio = w / h
		}
		switch {
		case w == 0 && h == 0 && ratio > 0:
			w, h = 300, 300/ratio
		case w == 0 && h == 0:
			w, h = 300, 150
		case w == 0:
			w = h * max(ratio, 1)
		case h == 0:
			h = w / max(ratio, 1e-6)
		}
		if cs.HasWidth {
			if !cs.HasHeight && ratio > 0 {
				h = cs.Width / ratio
			}
			w = cs.Width
		}
		if cs.HasHeight {
			if !cs.HasWidth && ratio > 0 {
				w = cs.Height * ratio
			}
			h = cs.Height
		}
		if si, ok := e.media().imgWidget.(*svgImage); ok && e.media().imgSrc == "\x00svg" && si.src == qui.VectorSource(e.media().inlineSVG) {
			si.w, si.h, si.tint = w, h, cs.Color
			return
		}
		si := newSVGImage(e.media().inlineSVG, w, h, cs.Color)
		si.untinted = true
		e.mediaMut().imgWidget = si
		if e.media().imgSrc != "\x00svg" {
			e.mediaMut().imgSrc = "\x00svg"
		}
		return
	}
	if e.engine != nil && e.engine.opts.ScriptDOM && !e.media().imgLazyStarted && strings.EqualFold(e.attrs["loading"], "lazy") {
		if e.engine.lazyImages == nil {
			e.engine.lazyImages = map[weak.Pointer[El]]struct{}{}
		}
		e.engine.lazyImages[weak.Make(e)] = struct{}{}
		if e.media().imgWidget == nil {
			e.mediaMut().imgWidget = widgets.NewBox(qui.FlowLayout{})
		}
		return
	}
	src := e.attrs["src"]
	if iw, ok := e.media().imgWidget.(*widgets.Image); ok && e.media().imgSrc == src && iw.Image != nil && src != "" {
		iw.Fit = objectFit(cs)
		return
	}
	if e.media().imgWidget != nil && e.media().imgSrc == src {
		if si, ok := e.media().imgWidget.(*svgImage); ok {
			si.setObjectStyle(cs)
			// Keep the tint tracking the computed color.
			si.tint = cs.Color
			if cs.HasWidth {
				si.w = cs.Width
			}
			if cs.HasHeight {
				si.h = cs.Height
			}
		}
		return
	}
	e.mediaMut().imgSrc = src
	if e.media().imgWidget != nil {
		e.mediaMut().imgWidget = nil
	}
	baseDir := ""
	if e.engine != nil {
		baseDir = e.engine.opts.BaseDir
	}
	if res, ok := e.loadExternal(src); ok {
		e.mediaMut().imageComplete = !res.Pending
		if !res.Pending && (!e.media().imageResultSet || e.media().imageResultSrc != src) {
			e.mediaMut().imageResultSet, e.mediaMut().imageResultSrc = true, src
			if e.media().imageEvent != nil {
				e.media().imageEvent(res.Raster != nil || res.Vector != nil)
			}
		}
		switch {
		case res.Vector != nil:
			w, h := float32(20), float32(20)
			if vw, vh := res.Vector.Width, res.Vector.Height; vw > 0 && vh > 0 {
				w, h = float32(vw), float32(vh)
			}
			if cs.HasWidth {
				w = cs.Width
			}
			if cs.HasHeight {
				h = cs.Height
			}
			si := newSVGImage(res.Vector, w, h, cs.Color)
			si.untinted = true
			si.setObjectStyle(cs)
			e.mediaMut().imgWidget = si
			return
		case res.Raster != nil:
			iw := widgets.NewImage(res.Raster)
			iw.Fit = objectFit(cs)
			e.mediaMut().imgWidget = iw
			return
		case res.Pending:
			// Nothing to show yet: an empty box that keeps the CSS size.
			e.mediaMut().imgWidget = widgets.NewBox(qui.FlowLayout{})
			return
		}
	}
	if strings.HasSuffix(strings.ToLower(src), ".svg") {
		path := src
		if !filepath.IsAbs(path) {
			path = filepath.Join(baseDir, src)
		}
		if doc, err := svg.ParseFile(path); err == nil {
			w, h := float32(20), float32(20)
			if cs.HasWidth {
				w = cs.Width
			}
			if cs.HasHeight {
				h = cs.Height
			}
			si := newSVGImage(doc, w, h, cs.Color)
			si.setObjectStyle(cs)
			e.mediaMut().imgWidget = si
			return
		}
	}
	if img := loadRasterImage(src, baseDir); img != nil {
		iw := widgets.NewImage(img)
		iw.Fit = objectFit(cs)
		e.mediaMut().imgWidget = iw
		return
	}
	ph := widgets.NewBox(qui.FlowLayout{})
	ph.Style().Background = qui.Color{R: 0.9, G: 0.9, B: 0.9, A: 1}
	e.mediaMut().imgWidget = ph
}

// objectFit maps CSS object-fit onto the raster Image's fit (fill — the
// CSS default — stretches).
func objectFit(cs *ComputedStyle) qui.ImageFit {
	switch strings.ToLower(strings.TrimSpace(cs.raw["object-fit"])) {
	case "cover":
		return qui.ImageCover
	case "contain":
		return qui.ImageContain
	case "none":
		return qui.ImageNone
	case "scale-down":
		return qui.ImageScaleDown
	}
	return qui.ImageStretch
}

// markerWidget returns the widget that renders this li's marker — the
// geometry bullet for disc/circle/square, the Label for numeric markers — or
// nil when the item has no marker at all.
func (e *El) markerWidget() qui.Widget {
	if e.gen().marker == "" {
		return nil
	}
	if _, isBullet := markerShapeFor(e.gen().marker); isBullet {
		if e.gen().markerShape == nil {
			return nil
		}
		return e.gen().markerShape
	}
	if e.gen().markerLabel == nil {
		return nil
	}
	return e.gen().markerLabel
}

// listMarker returns the marker string for this list item and the style it
// is drawn with (the ::marker style, else the item's own). Empty means no
// marker (list-style-type none, or ::marker content none).
//
// The marker is the list-item counter in the inherited list-style-type
// ("3." for decimal, "c." for lower-alpha, a bullet for disc / circle /
// square), or the ::marker `content` when a rule sets one. The string
// stays the marker's semantic value (clipboard rebuild, AX) even when a
// bullet is DRAWN rather than typeset — see markerWidget.
func (e *El) listMarker(cs *ComputedStyle) (string, *ComputedStyle) {
	mcs := cs
	content, hasContent := "", false
	if e.engine != nil && e.engine.sheet != nil && e.node != nil {
		if pcs, c, has := pseudoStyleContent(e.node, e.engine.sheet, "marker", cs); pcs != nil {
			mcs, content, hasContent = pcs, c, has
		}
	}
	if hasContent && !strings.EqualFold(strings.TrimSpace(content), "normal") {
		txt := unquoteContentWith(content, e.node, func(fn cssFunction) string {
			return e.counterContent(fn, "marker", cs, mcs)
		})
		return txt, mcs
	}
	lst := cs.ListStyleType
	if lst == "none" {
		return "", mcs
	}
	if isBulletStyle(lst) {
		return formatCounter(0, firstNonEmpty(lst, "disc")), mcs
	}
	if lst[0] == '"' || lst[0] == '\'' {
		return formatCounter(0, lst), mcs
	}
	return formatCounter(e.listItemOrdinal(cs), lst) + ".", mcs
}

func (e *El) ensureScroll() {
	if e.scr().scrollView != nil {
		return
	}
	e.scrMut().scrollInner = widgets.NewBox(qui.FlowLayout{})
	sv := widgets.NewScrollView()
	// Padding lives on scrollInner below (the CSS content box), so the
	// ScrollView itself must not inset by its own style.
	sv.BoxModel = false
	sv.OverlayBar = true                // a browser's (macOS) overlay scrollbar: no gutter
	sv.FitContent = true                // auto height = content height, capped by max-height
	sv.StickyScrollport = true          // position: sticky descendants stick to this box
	sv.Style().Background = qui.Color{} // transparent viewport
	// In a page window the host's UI thread may scroll it (RFC 0005).
	sv.NestedLayer = true
	sv.LayerBackground = e.layerBackground
	st := sv.Style()
	st.Grow = 1
	st.Basis = 0
	e.scrMut().scrollView = sv
	e.wireScrollHook()
}

// layerBackground is the solid colour behind this scroll container's
// content: its own background, else the nearest ancestor's, else the
// canvas white. A gradient or image on the way means there is none (the
// UI thread could not repaint it under moved tiles).
func (e *El) layerBackground() (qui.Color, bool) {
	for el := e; el != nil; el = el.elParent {
		cs := el.lastCS
		if cs == nil {
			continue
		}
		if cs.Gradient != nil || cs.BackgroundImageURL != "" {
			return qui.Color{}, false
		}
		if cs.HasBackground && cs.Background.A > 0 {
			if cs.Background.A < 1 {
				return qui.Color{}, false
			}
			return cs.Background, true
		}
	}
	return qui.ColorWhite, true
}

// attachInto wires kids as children of an arbitrary container box (used for
// the scroll host's inner box), mirroring setContainerChildren.
func (e *El) attachInto(box *widgets.Box, kids []qui.Widget) {
	box.SetChildren(kids...)
}

// syncChildren rebuilds the Container child list from the current content:
// the control widget, the arranged inline runs, the element children, or
// the text label — whichever applies. The pre-restyle fallback for
// text+children (leading label) covers the frame between a mutation and
// the coalesced restyle that assembles the inline runs.
func (e *El) syncChildren() {
	if e.folded {
		return // the ancestor's inline run holds this element's content
	}
	var kids []qui.Widget
	switch {
	case e.isControl() && e.ctl().backing != nil:
		kids = []qui.Widget{e.ctl().backing}
		if e.tag == "input" && e.attrs["type"] == "checkbox" && e.attrs["value"] != "" && e.textLabel != nil {
			kids = append(kids, e.textLabel)
		}
	case e.isControl() && e.tag == "select" && e.textLabel != nil:
		kids = []qui.Widget{e.textLabel} // windowless placeholder
	case e.overflowScroll && e.scr().scrollView != nil:
		// Element children live in the inner box; the ScrollView (this
		// element's only child) scrolls it.
		if len(e.flowKids) > 0 {
			e.attachInto(e.scr().scrollInner, e.flowKids)
		} else {
			flat, _ := e.flatKids(e.lastCS)
			e.attachInto(e.scr().scrollInner, renderableKids(flat))
		}
		e.updateScrollContent()
		kids = []qui.Widget{e.scr().scrollView}
	case len(e.flowKids) > 0:
		kids = e.flowKids
	case e.isCanvas() && e.ctl().canvasWidget != nil:
		kids = []qui.Widget{e.ctl().canvasWidget}
	case (e.tag == "hr" || e.isImg()) && e.media().imgWidget != nil && e.media().iconSrc == nil:
		kids = []qui.Widget{e.media().imgWidget}
	case e.lastCS != nil && e.lastCS.Display == "contents":
		// No box: the children belong to the nearest box ancestor's layout.
	case len(e.renderKids()) > 0:
		// Outside an inline run (flex / grid / block stacking), anonymous
		// whitespace-only text segments render nothing — but they'd still
		// consume flex gaps as phantom items. Drop them.
		flat, _ := e.flatKids(e.lastCS)
		kids = renderableKids(flat)
		if e.text != "" {
			e.ensureLabel()
			kids = append([]qui.Widget{e.textLabel}, kids...)
		}
	case e.media().iconSrc != nil && e.media().iconImg != nil:
		kids = []qui.Widget{e.media().iconImg}
	case e.text != "":
		e.ensureLabel()
		kids = []qui.Widget{e.textLabel}
	}
	if e.gen().pseudoKids {
		if e.gen().pbCS != nil && e.gen().pseudoBefore != nil {
			kids = append([]qui.Widget{e.gen().pseudoBefore}, kids...)
		}
		if e.gen().paCS != nil && e.gen().pseudoAfter != nil {
			kids = append(append([]qui.Widget(nil), kids...), e.gen().pseudoAfter)
		}
	}
	// Hang the marker outside the content; legacy layouts use a row host.
	if mw := e.markerWidget(); mw != nil && e.gen().liMarker != nil {
		e.attachInto(e.gen().liMarker, []qui.Widget{mw})
		if e.web() {
			kids = append([]qui.Widget{e.gen().liMarker}, kids...)
		} else if e.gen().liContent != nil {
			e.attachInto(e.gen().liContent, kids)
			kids = []qui.Widget{e.gen().liMarker, e.gen().liContent}
		}
	}
	e.setContainerChildren(kids)
}

// setContainerChildren attaches kids as this element's children, wiring
// parent pointers + window tree (mirror of reactive.SetContainerChildren,
// duplicated here to keep htmlcss free of a reactive import).
func (e *El) setContainerChildren(kids []qui.Widget) {
	e.SetChildren(kids...)
}

// --- events + accessibility ---

// contentWidth returns this element's inner content width (bounds minus
// border and padding), or 0 when the element hasn't been laid out yet.
func (e *El) contentWidth() float32 {
	// The scroll host's padding lives on the inner box (see applyComputed),
	// so the ScrollView fills the element's full width; the inner box's own
	// padding then insets its children.
	cw := e.Bounds().W - e.Style().ContentInsets().Horizontal()
	if cw < 0 {
		return 0
	}
	return cw
}

// updateScrollContent (re)measures the inner box at the real content width
// and hands the ScrollView an EXPLICIT content size — its zero-size
// auto-measure passes H:0, which collapses a flex column to just its gaps.
// Called on content changes (syncChildren) and from every Layout pass.
// Before the first layout, width is 0; a zero content size wires the
// content and Layout fills in the real size on the same frame.
func (e *El) updateScrollContent() {
	e.updateScrollContentAt(e.contentWidth(), e.Bounds().H-e.Style().ContentInsets().Vertical())
}

// updateScrollContentAt is updateScrollContent against an explicit content
// width and viewport height — Layout passes the rect it is being GIVEN, so
// a resize refreshes the scroll range in the same pass rather than one
// frame later.
//
// The content is measured against an effectively unbounded height so it
// reports its natural size. Content whose height depends on the space it
// is offered — a flex-grow child, which would grow into all of it — is
// measured against the viewport instead: in CSS a scroll container's
// content box is the viewport, so such a child fills the visible area
// (and only overflows when it cannot fit), rather than growing to the
// measuring sentinel and making the scroll range thousands of px tall.
// scrollMeasureH is the "unbounded" height a scroll container's content
// is measured against: ~1M px, far past any real content (40k list rows).
const scrollMeasureH = 1 << 20

func (e *El) updateScrollContentAt(cw, viewH float32) {
	if cw <= 0 {
		if e.scr().scrollView.Content != e.scr().scrollInner {
			e.scr().scrollView.SetContent(e.scr().scrollInner, qui.Size{})
		}
		return
	}
	e.scrMut().lastScrollW = cw
	// Two offered heights far beyond any real content: content that does
	// not depend on the offer measures the same at both, while a grow
	// child fills each. (Both must exceed the content — a measure is
	// capped at what it is offered, so with 16384 vs 8192 a plain 9000 px
	// file tree read as "grows" and collapsed to the viewport, resetting
	// the scroll position to the top.)
	nat := qui.MeasureChild(e.scr().scrollInner, qui.Size{W: cw, H: scrollMeasureH})
	if viewH > 0 && nat.H > viewH {
		if alt := qui.MeasureChild(e.scr().scrollInner, qui.Size{W: cw, H: 2 * scrollMeasureH}); alt.H != nat.H {
			nat.H = e.scrollOverflowAt(cw, viewH)
		}
	}
	// The content box is at least the viewport (CSS: a scroll container's
	// content area is its padding box), so a flex-grow child — which a
	// measure no longer grows into the offered height — still fills the
	// visible area when the content is shorter.
	if viewH > 0 && nat.H < viewH {
		nat.H = viewH
	}
	switch {
	case e.scr().scrollView.Content != e.scr().scrollInner:
		e.scr().scrollView.SetContent(e.scr().scrollInner, nat)
	case nat != e.scr().scrollView.ContentSize:
		// Mostly from Layout: only the ScrollView re-lays out unless its
		// ancestors measured it on the old size (SetContentExtent).
		e.scr().scrollView.SetContentExtent(nat)
	}
}

// scrollOverflowAt lays the inner box out in the viewport (cw × viewH) and
// returns how tall the result really is: the viewport, or more when laid-out
// content reaches past it — CSS's scrollable overflow. Measuring cannot
// tell: a flex-grow child is sized from the space it is offered, so its
// content may spill out of it without the measure reporting it.
func (e *El) scrollOverflowAt(cw, viewH float32) float32 {
	inner := e.scr().scrollInner
	inner.Layout(qui.Rect{X: 0, Y: 0, W: cw, H: viewH})
	top := inner.Bounds().Y
	bottom := top + viewH
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		c, ok := w.(interface{ Children() []qui.Widget })
		if !ok {
			return
		}
		for _, ch := range c.Children() {
			if el, ok := ch.(*El); ok && el.displayNone {
				continue
			}
			b := ch.Bounds()
			if y := b.Y + b.H + ch.Style().Margin.Bottom; y > bottom {
				bottom = y
			}
			if !clipsContent(ch) {
				walk(ch)
			}
		}
	}
	walk(inner)
	if bottom > top+viewH {
		// Overflowing content keeps the box's bottom padding below it, as
		// a browser's scroll range does.
		bottom += inner.Style().Padding.Bottom
	}
	return bottom - top
}

// clipsContent reports whether w hides content outside its box, so what is
// inside it cannot extend the scroll range.
func clipsContent(w qui.Widget) bool {
	switch v := w.(type) {
	case *El:
		return v.Box.ClipChildren || v.scr().scrollView != nil && v.overflowScroll
	case *widgets.Box:
		return v.ClipChildren
	case *widgets.ScrollView:
		return true
	}
	return false
}

// Measure reports zero size for a display:none element so it neither
// paints nor reserves flow space; everything else measures as a Box.
func (e *El) Measure(available qui.Size) qui.Size {
	if g := e.rootScrollbarGutter(); g > 0 {
		available.W = max(0, available.W-g)
	}
	if e.displayNone {
		return qui.Size{}
	}
	e.updateContainerWidth(available.W)
	e.resolveChildPctMargins(available)
	if h, ok := e.rootPercentHeight(); ok {
		// The root's percentage height refers to the initial containing
		// block — the viewport — whatever its host offers.
		available.H = h
		m := e.Box.Measure(available)
		m.H = h
		return m
	}
	if e.ratioReplaced() {
		if sz, ok := e.replacedSize(available); ok {
			return sz
		}
	}
	if e.web() && e.lastCS != nil && (!e.lastCS.HeightDefinite || e.lastCS.HeightIntrinsicAuto) {
		// An offer from an ancestor is not a CSS auto height. Measure the
		// content without shrinking its flex columns to that ancestor's slot.
		available.H = 0
	}
	m := e.Box.Measure(available)
	if e.web() && e.markerWidget() != nil && m.H == 0 && e.lastCS != nil && !e.lastCS.HasHeight {
		a, d := qui.CSSInlineMetrics(fontFrom(e.lastCS), e.lastCS.LineHeight)
		m.H = a + d + e.Style().ContentInsets().Vertical()
	}
	if cs := e.lastCS; cs != nil && cs.AspectRatio > 0 {
		m = e.aspectSize(cs, available, m)
	}
	if e.overflowScroll && e.scr().scrollView != nil {
		// The ScrollView grows into the element's box, so the flex column
		// holding it reports the offer (or 0 when unconstrained) on the
		// scroll axis. CSS sizes an auto-height scroll box to its content
		// instead; max-height then caps it like any box.
		ins := e.Style().ContentInsets()
		sv := e.scr().scrollView.Measure(qui.Size{
			W: max(0, available.W-ins.Horizontal()),
			H: max(0, available.H-ins.Vertical()),
		})
		if e.scr().scrollView.Orientation == widgets.ScrollHorizontal {
			m.W = sv.W + ins.Horizontal()
		}
		// CSS auto height is the content's intrinsic height, including for
		// horizontal overflow. A ScrollView's offered viewport height (or
		// its last laid-out ContentSize) is not a content measurement: using
		// it here makes nested auto-height flex boxes grow on every layout.
		content := qui.MeasureChild(e.scr().scrollInner, qui.Size{W: max(0, available.W-ins.Horizontal())})
		m.H = content.H + ins.Vertical()
	}
	if h, ok := e.zeroHeight(); ok {
		m.H = h
	}
	return m
}

// A declared zero height is definite. The underlying widget style uses
// zero for auto, so retain CSS's distinction at the element boundary.
func (e *El) zeroHeight() (float32, bool) {
	cs := e.lastCS
	if !e.web() || cs == nil || !e.Style().HeightSet || cs.Height != 0 {
		return 0, false
	}
	_, extra := cs.boxSizingExtra()
	h := e.Style().ContentInsets().Vertical()
	if cs.MaxHeight > 0 {
		h = min(h, cs.MaxHeight+extra)
	}
	if cs.MinHeight > 0 {
		h = max(h, cs.MinHeight+extra)
	}
	return h, true
}

// fillLayout stretches an element's single child over its content box.
type fillLayout struct{}

func (fillLayout) Apply(children []qui.Widget, bounds qui.Rect) {
	for _, c := range children {
		c.Layout(bounds)
	}
}

func (fillLayout) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	var out qui.Size
	for _, c := range children {
		m := c.Measure(avail)
		out.W, out.H = max(out.W, m.W), max(out.H, m.H)
	}
	return out
}

// ratioReplaced reports a replaced element sized by CSS replaced-element
// rules (replacedSize): a picture, a custom element with a natural size,
// or a plain <canvas> (its width / height attributes are its natural size).
func (e *El) ratioReplaced() bool {
	return e.web() && e.isImg() && e.media().iconSrc == nil || e.hasNaturalSize() || e.plainCanvas()
}

// plainCanvas is a web <canvas> drawn by the page (no hosted widget).
func (e *El) plainCanvas() bool {
	return e.web() && e.tag == "canvas" && e.ctl().canvasUser == nil && !e.ctl().hostsWidget
}

// naturalImageSize is the loaded picture's intrinsic size.
func (e *El) naturalImageSize() (qui.Size, bool) {
	if e.plainCanvas() {
		return qui.Size{W: canvasAttrDim(e, "width", 300), H: canvasAttrDim(e, "height", 150)}, true
	}
	if def, ok := lookupElement(e.tag); ok && def.NaturalSize != nil {
		if e.ctl().canvasUser == nil {
			return qui.Size{}, false
		}
		sz, ok := def.NaturalSize(e, e.ctl().canvasUser)
		if !ok || sz.W <= 0 || sz.H <= 0 {
			return qui.Size{}, false
		}
		return sz, true
	}
	switch w := e.media().imgWidget.(type) {
	case *widgets.Image:
		if w.Image != nil {
			b := w.Image.Bounds()
			if b.Dx() > 0 && b.Dy() > 0 {
				return qui.Size{W: float32(b.Dx()), H: float32(b.Dy())}, true
			}
		}
	case *svgImage:
		if d, ok := w.src.(*svg.Document); ok && d.Width > 0 && d.Height > 0 {
			return qui.Size{W: float32(d.Width), H: float32(d.Height)}, true
		}
	}
	return qui.Size{}, false
}

// compressibleReplaced reports a replaced element whose percentage width
// is compressible for min-content (img, video, canvas, iframe, embed,
// object, inline SVG stand-ins).
func (e *El) compressibleReplaced() bool {
	switch e.tag {
	case "video", "canvas", "iframe", "embed", "object":
		return true
	}
	return e.isImg()
}

// MinContentOverride implements qui.MinContentOverrider: an auto-width
// picture with a ratio but no natural size (an SVG with only a viewBox)
// fills whatever width it is given, so it asks for none — Chrome lays a
// row of such logos into narrow cells without widening them.
func (e *El) MinContentOverride() (float32, bool) {
	if e.web() && e.overflowScroll && e.scr().scrollInner != nil {
		return qui.MinContentWidth(e.scr().scrollInner) + e.Style().ContentInsets().Horizontal(), true
	}
	cs := e.lastCS
	if e.node.queryContainer {
		return e.Style().ContentInsets().Horizontal(), true
	}
	if e.web() && cs != nil && e.tag == "img" && e.attrs["data-svg-inline"] == "" && e.media().iconSrc == nil && cs.MaxWidthPct > 0 && !cs.HasHeight {
		// A cyclic percentage maximum is zero for the min-content
		// contribution of a replaced element (CSS Sizing 3 §5.2.1).
		return e.Style().ContentInsets().Horizontal(), true
	}
	if e.web() && cs != nil && e.media().iconSrc == nil && cs.WidthPct > 0 && e.compressibleReplaced() {
		// A replaced element's cyclic percentage width contributes zero to
		// its ancestor's min-content size (CSS Sizing 3 §5.2.2): a
		// `video { width: 100% }` card shrinks in a flex row like its
		// text neighbours, whatever the video's natural width.
		return e.Style().ContentInsets().Horizontal(), true
	}
	if w, ok := e.replacedIntrinsicWidth(); ok {
		return w, true
	}
	if !e.web() || cs == nil || !e.isImg() || e.media().iconSrc != nil || cs.HasWidth || cs.WidthPct > 0 {
		return 0, false
	}
	if _, ok := e.naturalImageSize(); ok {
		return 0, false
	}
	if _, ok := e.naturalImageRatio(); !ok {
		return 0, false
	}
	return e.Style().ContentInsets().Horizontal(), true
}

// MaxContentOverride measures CSS content through the internal scrolling
// viewport, and keeps replaced boxes intrinsic despite their filling layout.
func (e *El) MaxContentOverride() (float32, bool) {
	if e.node.queryContainer {
		return e.Style().ContentInsets().Horizontal(), true
	}
	if e.web() && e.overflowScroll && e.scr().scrollInner != nil {
		return qui.MaxContentWidth(e.scr().scrollInner) + e.Style().ContentInsets().Horizontal(), true
	}
	if w, ok := e.replacedPctMaxContent(); ok {
		return w, true
	}
	return e.replacedIntrinsicWidth()
}

// replacedPctMaxContent is the max-content contribution of a replaced
// element whose width or max-width is a percentage (Blink
// ComputeMinAndMaxContentContributionForReplaced, length_utils.cc): while
// the containing block's width is being computed the percentage has no
// basis, so it behaves as auto — the width comes from a definite height
// through the ratio, else the natural size (300px for a ratio-only
// picture) — and a percentage max-width does not clamp it. Without this a
// shrink-to-fit ancestor (a justify-center flex item, a float) of a
// `width: 100%` picture collapsed to 0 (react.dev's community marquee).
func (e *El) replacedPctMaxContent() (float32, bool) {
	cs := e.lastCS
	if !e.web() || cs == nil || e.media().iconSrc != nil || cs.HasWidth || cs.WidthPct <= 0 && cs.MaxWidthPct <= 0 {
		return 0, false
	}
	if cs.space.vertical() {
		// Width / max-width are logical here (the inline axis runs along
		// y); the physical max-content width is the block size.
		return 0, false
	}
	if !e.ratioReplaced() || !e.compressibleReplaced() && !e.plainCanvas() {
		return 0, false
	}
	saved := e.cbWidth
	e.cbWidth = 0
	sz, ok := e.replacedSize(qui.Size{})
	e.cbWidth = saved
	return sz.W, ok
}

func (e *El) replacedIntrinsicWidth() (float32, bool) {
	cs := e.lastCS
	if !e.web() || cs == nil || !e.isImg() || e.media().iconSrc != nil || cs.WidthPct > 0 {
		return 0, false
	}
	if _, ok := e.naturalImageSize(); ok {
		return 0, false
	}
	// A definite height transfers through the intrinsic aspect ratio.
	if cs.HasHeight || cs.HeightPct > 0 && e.elParent != nil && e.elParent.lastCS != nil && e.elParent.lastCS.HasHeight {
		sz, ok := e.replacedSize(qui.Size{})
		return sz.W, ok
	}
	return 0, false
}

// naturalImageRatio is the width / height ratio of a picture that has one
// but no natural size — an SVG with only a viewBox.
func (e *El) naturalImageRatio() (float32, bool) {
	if w, ok := e.media().imgWidget.(*svgImage); ok {
		if d, ok := w.src.(*svg.Document); ok && d.ViewBox.W > 0 && d.ViewBox.H > 0 {
			return d.ViewBox.W / d.ViewBox.H, true
		}
	}
	if e.tag == "img" {
		// HTML dimensions supply an auto aspect ratio before a lazy or
		// pending image loads; author height:auto must not collapse it.
		w, wok := parseFloat(e.attrs["width"])
		h, hok := parseFloat(e.attrs["height"])
		if wok && hok && w > 0 && h > 0 {
			return w / h, true
		}
	}
	return 0, false
}

// rootPercentHeight is the document root's percentage height resolved
// against the viewport height (CSS 2.1 §10.5: the initial containing
// block), border box.
func (e *El) rootPercentHeight() (float32, bool) {
	cs := e.lastCS
	if !e.web() || cs == nil || e.engine == nil || !e.engine.opts.DocumentRoot || e != e.engine.root ||
		cs.HeightPct <= 0 || cs.HasHeight || e.engine.viewportH <= 0 {
		return 0, false
	}
	h := cs.HeightPct*e.engine.viewportH + cs.HeightPctOffset
	if cs.BoxSizing != "border-box" {
		h += e.Style().ContentInsets().Vertical()
	}
	return max(h, 0), true
}

// pctReference is the width a replaced element's percentages refer to:
// its containing block's, once its parent laid it out, else avail.
func (e *El) pctReference(avail float32) float32 {
	if e.cbWidth > 0 {
		return e.cbWidth
	}
	return avail
}

// replacedSize is CSS replaced-element sizing for an <img> (CSS 2.1
// § 10.3.2 / 10.6.2): a specified width or height scales the other by the
// picture's intrinsic ratio, and min / max-width clamps keep that ratio
// when the height is auto. Returns the border-box size.
func (e *El) replacedSize(avail qui.Size) (qui.Size, bool) {
	cs := e.lastCS
	nat, ok := e.naturalImageSize()
	// An SVG with a viewBox but no width / height has a natural ratio and
	// no natural size: an auto-sized one fills its containing block's
	// width (300px when that is unknown), the height following the ratio.
	ratioOnly := false
	if !ok {
		if r, rok := e.naturalImageRatio(); rok {
			nat, ok, ratioOnly = qui.Size{W: r, H: 1}, true, true
		}
	}
	if cs == nil || !ok {
		return qui.Size{}, false
	}
	if cs.space.vertical() {
		// Laid out in a vertical writing mode's space: the natural
		// width runs along y there.
		nat.W, nat.H = nat.H, nat.W
	}
	ins := e.Style().ContentInsets()
	box := func(px float32) float32 { // a declared border-box size → content
		if cs.BoxSizing == "border-box" {
			return max(px-ins.Horizontal(), 0)
		}
		return px
	}
	boxH := func(px float32) float32 {
		if cs.BoxSizing == "border-box" {
			return max(px-ins.Vertical(), 0)
		}
		return px
	}
	cbW := max(avail.W-ins.Horizontal(), 0)
	var w, h float32
	hasW, hasH := false, false
	switch {
	case cs.HasWidth:
		w, hasW = box(cs.Width), true
	case cs.WidthPct > 0 && avail.W > 0:
		w, hasW = box(cs.WidthPct*avail.W), true
	}
	if cs.HasHeight {
		h, hasH = boxH(cs.Height), true
	} else if cs.HeightPct > 0 {
		cbH := avail.H
		if p := e.elParent; p != nil && p.lastCS != nil && p.lastCS.HasHeight {
			cbH = p.lastCS.Height
			if p.lastCS.BoxSizing == "border-box" {
				cbH = max(0, cbH-p.Style().ContentInsets().Vertical())
			}
		}
		if cbH > 0 {
			h, hasH = boxH(cs.HeightPct*cbH), true
		}
	}
	ratio := nat.W / nat.H
	if cs.AspectRatio > 0 {
		ratio = cs.AspectRatio
	}
	switch {
	case hasW && hasH:
	case hasW:
		h = w / ratio
	case hasH:
		w = h * ratio
	case ratioOnly:
		w = cbW
		if avail.W <= 0 || avail.W >= 1e6 {
			w = 300
		}
		h = w / ratio
	default:
		w, h = nat.W, nat.H
		if cs.AspectRatio > 0 && !strings.HasPrefix(strings.TrimSpace(cs.raw["aspect-ratio"]), "auto") {
			// A preferred ratio without auto overrides the natural one
			// (css-sizing-4 §aspect-ratio): the natural width transfers.
			h = w / ratio
		}
	}
	maxW := float32(0)
	if cs.MaxWidth > 0 {
		maxW = box(cs.MaxWidth)
	} else if ref := e.pctReference(avail.W); cs.MaxWidthPct > 0 && ref > 0 && ref < 1e6 {
		maxW = max(box(cs.MaxWidthPct*ref+cs.MaxWidthPctOffset), 0.001)
	}
	if maxW > 0 && w > maxW {
		w = maxW
		if !hasH {
			h = w / ratio
		}
	}
	if cs.MinWidth > 0 && w < box(cs.MinWidth) {
		w = box(cs.MinWidth)
		if !hasH {
			h = w / ratio
		}
	}
	maxH := float32(0)
	if cs.MaxHeight > 0 {
		maxH = boxH(cs.MaxHeight)
	} else if cs.MaxHeightPct > 0 && avail.H > 0 && avail.H < 1e6 {
		maxH = max(boxH(cs.MaxHeightPct*avail.H+cs.maxHeightPctOffset), 0.001)
	}
	if maxH > 0 && h > maxH {
		h = maxH
		if !hasW {
			w = h * ratio
		}
	}
	_ = cbW
	return qui.Size{W: w + ins.Horizontal(), H: h + ins.Vertical()}, true
}

// triggerMask returns one bit per (trigger, state) pair that is currently
// active — 3 bits per trigger: hover, focus-within, press. The mask keys
// the ancestorVariants cache.
func (e *El) triggerMask() uint32 {
	var m uint32
	for i, t := range e.lay().stateTriggers {
		sh := uint(i) * triggerBits
		if t.hover && t.el.Hovering() {
			m |= trigHover << sh
		}
		if t.focus && t.el.focusWithin() {
			m |= trigWithin << sh
			if t.el.Focused() {
				m |= trigFocused << sh
			}
		}
		if t.active && t.el.Pressed() {
			m |= trigActive << sh
		}
	}
	return m
}

// focusWithin reports whether keyboard focus rests on this element or any
// widget inside its subtree. qui normalizes :focus-within to :focus, so an
// ancestor-:focus trigger fires when e.g. an <input> inside the row is
// focused — the canonical `.row:focus-within .del` reveal.
func (e *El) focusWithin() bool {
	if e.Focused() {
		return true
	}
	win := e.Window()
	if win == nil {
		return false
	}
	for w := win.Focused(); w != nil; w = w.Parent() {
		if w == qui.Widget(e) {
			return true
		}
	}
	return false
}

// ancestorStateVariant resolves the computed variant for the CURRENT set of
// active triggers, or nil when none is active. Each distinct combination
// runs the cascade once with exactly those elements' state pseudos enabled
// (selectorState.hoverNodes/…), so the applied style is precisely the rules
// those triggers activate — hovering `.outer` never applies a `.row:hover`
// payload. Cached per mask until the next restyle.
func (e *El) ancestorStateVariant() *ancestorVariant {
	if len(e.lay().stateTriggers) == 0 || e.lastCS == nil || e.engine == nil || e.engine.sheet == nil {
		return nil
	}
	mask := e.triggerMask()
	if mask == 0 {
		return nil
	}
	if v, ok := e.lay().ancestorVariants[mask]; ok {
		return v
	}
	var st selectorState
	for i, t := range e.lay().stateTriggers {
		sh := uint(i) * triggerBits
		if mask&(trigHover<<sh) != 0 {
			st.hoverNodes = append(st.hoverNodes, t.el.node)
		}
		if mask&(trigWithin<<sh) != 0 {
			st.focusNodes = append(st.focusNodes, t.el.node)
		}
		if mask&(trigFocused<<sh) != 0 {
			st.focusedNodes = append(st.focusedNodes, t.el.node)
		}
		if mask&(trigActive<<sh) != 0 {
			st.activeNodes = append(st.activeNodes, t.el.node)
		}
	}
	var parentCS *ComputedStyle
	if e.elParent != nil {
		parentCS = e.elParent.lastCS
	}
	cs := interpret(e.node, mergedDecls(e.node, e.engine.sheet, st), parentCS, e.engine.sheet.FontFamilies)
	v := &ancestorVariant{cs: cs, box: stateBoxStyle(e.lastCS, cs)}
	if e.lay().ancestorVariants == nil {
		e.layMut().ancestorVariants = map[uint32]*ancestorVariant{}
	}
	e.lay().ancestorVariants[mask] = v
	return v
}

// effectiveHidden resolves visibility for the current interactive state: the
// resting cs.Hidden, overridden by the ancestor-state variant while one of
// its triggers is active and by the self-:hover variant while this element
// is hovered. Each override applies only when it actually differs from the
// resting value, so a no-op variant never re-hides an element another state
// just revealed. v is the caller's ancestorStateVariant() (Draw resolves it
// once per frame).
func (e *El) effectiveHidden(v *ancestorVariant) bool {
	hidden := e.hidden
	cs := e.lastCS
	if cs == nil {
		return hidden
	}
	if v != nil && v.cs.Hidden != cs.Hidden {
		hidden = v.cs.Hidden
	}
	if cs.Hover != nil && cs.Hover.Hidden != cs.Hidden && e.Hovering() {
		hidden = cs.Hover.Hidden
	}
	return hidden
}

// paintsHidden reports whether e paints as visibility: hidden this frame:
// declared on e (effectiveHidden), or inherited from an ancestor that
// declares it — the computed value inherits, so the text of a <div> inside
// a hidden one is hidden too, not only the hidden element's own text.
// (react.dev's code tabs keep an invisible copy of the tab list under the
// visible one to measure it; its label showed through as a ghost.)
func (e *El) paintsHidden(v *ancestorVariant) bool {
	return e.effectiveHidden(v) || e.inheritsVisibilityHidden()
}

// VisibilityHidden exposes the element's current CSS visibility state to
// qui's shared hit-test, focus, and accessibility walks. Unlike display:none
// this preserves the layout box while removing the subtree from interaction.
func (e *El) VisibilityHidden() bool {
	if e == nil {
		return true
	}
	return e.effectiveHidden(e.ancestorStateVariant())
}

// PointerTransparent implements qui.PointerTransparency: CSS
// pointer-events:none, and — because visibility inherits — an element
// whose computed visibility is hidden (CSS 2 §11.2: an invisible box
// "is not a target of pointer events"). Only the element itself declines:
// hit testing still descends, so a descendant that declares
// visibility:visible stays a target, as in browsers.
//
// Hit testing prunes the subtree of the element that DECLARES hidden
// (VisibilityHidden), but a positioned descendant is hit-tested as a
// layer of its stacking root, not through that ancestor — github's
// closed nav dropdown (visibility:hidden, absolute) has position:relative
// cells whose images used to take clicks meant for the page under them.
func (e *El) PointerTransparent() bool {
	if e.Box.PointerTransparent() {
		return true
	}
	return e.inheritsVisibilityHidden()
}

// inheritsVisibilityHidden reports a computed visibility of hidden that
// comes from an ancestor (the element's own declaration is
// VisibilityHidden). It walks up to the nearest element that declares
// visibility, resolving each one's hover / ancestor-state variants the
// way paint does, so an open :hover dropdown is visible here too.
func (e *El) inheritsVisibilityHidden() bool {
	if e == nil || e.lastCS == nil || e.lastCS.Visibility == "" {
		return false // computed visible (the common case: no walk)
	}
	if e.effectiveHidden(e.ancestorStateVariant()) {
		return true // declared here; reached directly as a stacking layer
	}
	for p := e.elParent; p != nil && p.lastCS != nil; p = p.elParent {
		if p.effectiveHidden(p.ancestorStateVariant()) {
			return true
		}
		if p.lastCS.Visibility == "" {
			return false // p (or an ancestor) declares visible
		}
	}
	return false
}

// ancestorStateSensitive reports whether an ancestor-state UNION variant
// changes anything the draw path can apply — visibility, text color /
// decoration, or a box decoration.
func ancestorStateSensitive(base, v *ComputedStyle) bool {
	return v != nil && v.restOf != base && (v.Hidden != base.Hidden ||
		v.Color != base.Color || v.Underline != base.Underline || v.LineThrough != base.LineThrough ||
		boxDecorationsDiffer(base, v))
}

// linkAncestorState rebuilds this element's trigger set: the specific
// elements whose :hover / :focus(-within) / :active activates one of its
// ancestor-state rules. Candidates are the ancestors plus — when the sheet
// has sibling-combinator state rules — the preceding siblings of the element
// and of each ancestor. Each trigger is registered with the engine so its
// state boundaries (El.Handle, the window focus listener) invalidate this
// element; without that the swap has nothing to repaint on and would only
// surface on the next unrelated repaint.
func (e *El) linkAncestorState(cs *ComputedStyle) {
	if len(e.lay().stateTriggers) > 0 && e.engine != nil {
		e.engine.removeStateDep(e)
	}
	if l := e.layp; l != nil {
		l.stateTriggers = l.stateTriggers[:0]
	}
	if e.lay().ancestorVariants != nil {
		e.layMut().ancestorVariants = nil
	}
	// While a layout variant is applied, cs is that variant: sensitivity
	// is a property of the resting style.
	if e.lay().stateBase != nil {
		cs = e.lay().stateBase
	}
	// A paint swap recolors only this element's own text; a color its
	// element children inherit (a menu link's icon) needs the restyle too.
	inheritKids := false
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok && !ke.isTextSeg() {
			inheritKids = true
			break
		}
	}
	restyles := func(v *ComputedStyle) bool {
		return stateRestyleDiffers(cs, v) || inheritKids && v != nil && v.Color != cs.Color
	}
	layH := restyles(cs.AncestorHover)
	layF := restyles(cs.AncestorFocus)
	layA := restyles(cs.AncestorActive)
	// The element's own :hover / :focus / :active rules restyle it the same
	// way when the paint swap cannot show them (`.btn:hover { transform:
	// scale(1.05) }`): the element is then its own trigger.
	selfH := paintSwapMisses(cs, cs.Hover)
	selfF := paintSwapMisses(cs, cs.Focus)
	selfA := paintSwapMisses(cs, cs.Active)
	if v := layH || layF || layA || selfH || selfF || selfA; v != e.lay().stateLayout {
		e.layMut().stateLayout = v
	}
	sensH := layH || ancestorStateSensitive(cs, cs.AncestorHover)
	sensF := layF || ancestorStateSensitive(cs, cs.AncestorFocus)
	sensA := layA || ancestorStateSensitive(cs, cs.AncestorActive)
	if (!sensH && !sensF && !sensA && !selfH && !selfF && !selfA) || e.engine == nil || e.engine.sheet == nil || e.node == nil {
		return
	}
	if selfH || selfF || selfA {
		e.layMut().stateTriggers = append(e.lay().stateTriggers, stateTrigger{el: e, hover: selfH, focus: selfF, active: selfA})
		e.engine.addStateDep(e, e, selfF)
	}
	if !sensH && !sensF && !sensA {
		return
	}
	// Only the state selectors whose subject can be this element are tried,
	// and preceding siblings only when one of them has a sibling combinator:
	// a diff table's thousandth row has a thousand of those.
	sheet := e.engine.sheet
	sels, sib := sheet.stateSelsFor(e.node, e.engine.stateSelBuf)
	e.engine.stateSelBuf = sels[:0]
	if len(sels) == 0 {
		return
	}
	for _, cand := range e.stateTriggerCandidates(sib) {
		if cand.node == nil {
			continue
		}
		h, f, a := stateTriggersAmong(sels, e.node, cand.node, sensH, sensF, sensA)
		if !h && !f && !a {
			continue
		}
		e.layMut().stateTriggers = append(e.lay().stateTriggers, stateTrigger{el: cand, hover: h, focus: f, active: a})
		e.engine.addStateDep(cand, e, f)
		if len(e.lay().stateTriggers) == maxStateTriggers {
			break
		}
	}
}

// stateTriggerCandidates lists the elements that could trigger an
// ancestor-state rule on e: every ancestor and — when the sheet has
// sibling-combinator state selectors — the preceding element siblings of e
// and of each ancestor (a `.a:hover ~ .b .c` trigger is a sibling of an
// ancestor). Following siblings can slip in when the element list is in an
// unexpected state; they are harmless (no selector can be triggered by one,
// so stateTriggersFor filters them out).
func (e *El) stateTriggerCandidates(includeSiblings bool) []*El {
	var out []*El
	for x := e; x != nil; x = x.elParent {
		if x != e {
			out = append(out, x)
		}
		if includeSiblings && x.elParent != nil {
			for _, k := range x.elParent.elementKids {
				ke, ok := k.(*El)
				if !ok {
					continue
				}
				if ke == x {
					break
				}
				if !ke.isTextSeg() {
					out = append(out, ke)
				}
			}
		}
	}
	return out
}

// notifyStateDeps invalidates the elements whose ancestor-state styling
// depends on THIS element, so a hover / press boundary on a trigger
// repaints its dependents even when they lie outside the trigger's own
// rect (sibling reveals). Focus changes are handled by the engine's window
// focus listener instead (focus moves without any event on the trigger).
func (e *El) notifyStateDeps() {
	if e.engine == nil {
		return
	}
	for dep := range e.lay().stateDependents {
		dep.Invalidate()
		if dep.lay().stateLayout {
			e.engine.markDirtyKind(dep, dirtySelf)
		}
	}
}

// stateRestyleDiffers reports whether the state variant v changes
// something only a restyle can show: the layout, a property the paint swap
// does not carry (transform, opacity, filter, clipping, masking), or a
// property the resting style transitions — a browser restyles on the state
// boundary and so starts the transition (react.dev's cards scale and tilt
// on `.group:hover` over 300ms).
func stateRestyleDiffers(base, v *ComputedStyle) bool {
	if base == nil || v == nil || v.restOf == base {
		return false
	}
	return stateLayoutDiffers(base, v) || paintSwapMisses(base, v)
}

// paintSwapMisses reports whether the state variant v changes a property
// the draw-time state swap does not carry, or one the resting style
// transitions (the swap would jump instead of transitioning).
func paintSwapMisses(base, v *ComputedStyle) bool {
	if base == nil || v == nil || v.restOf == base {
		return false
	}
	for _, p := range [...]string{"transform", "translate", "rotate", "scale", "opacity", "filter",
		"clip-path", "mask", "mask-image", "backdrop-filter"} {
		if rawValue(base, p) != rawValue(v, p) {
			return true
		}
	}
	if len(base.transitions()) > 0 {
		for _, p := range transitionProps {
			if rawValue(base, p) != rawValue(v, p) {
				return true
			}
		}
	}
	return false
}

// stateLayoutDiffers reports whether the state variant v lays out
// differently from the resting style base (paint-only changes excluded).
func stateLayoutDiffers(base, v *ComputedStyle) bool {
	if base == nil || v == nil || v.restOf == base {
		return false
	}
	return !layoutEqual(base, v, false)
}

// layoutStateVariant is the style a restyle applies to an element whose
// ancestor-state variants change its layout: cs with the rules of its
// currently active triggers, or nil when none is active. The variant keeps
// cs's own state variants, so hover / focus styling still works on it.
func (e *El) layoutStateVariant(cs, parent *ComputedStyle) *ComputedStyle {
	if !e.lay().stateLayout || e.engine == nil || e.engine.sheet == nil || e.node == nil {
		return nil
	}
	mask := e.triggerMask()
	if mask == 0 {
		return nil
	}
	var st selectorState
	for i, t := range e.lay().stateTriggers {
		// The element as its own trigger: the subject compound matches
		// under its own state flags, not the node-scoped sets.
		self := t.el == e
		sh := uint(i) * triggerBits
		if mask&(trigHover<<sh) != 0 {
			if self {
				st.hover = true
			} else {
				st.hoverNodes = append(st.hoverNodes, t.el.node)
			}
		}
		if mask&(trigWithin<<sh) != 0 {
			if self {
				st.focusWithin = true
			} else {
				st.focusNodes = append(st.focusNodes, t.el.node)
			}
		}
		if mask&(trigFocused<<sh) != 0 {
			if self {
				st.focus = true
			} else {
				st.focusedNodes = append(st.focusedNodes, t.el.node)
			}
		}
		if mask&(trigActive<<sh) != 0 {
			if self {
				st.active = true
			} else {
				st.activeNodes = append(st.activeNodes, t.el.node)
			}
		}
	}
	v := *interpret(e.node, mergedDecls(e.node, e.engine.sheet, st), parent, e.engine.sheet.FontFamilies)
	v.Hover, v.Focus, v.Active, v.FocusVisible = cs.Hover, cs.Focus, cs.Active, cs.FocusVisible
	v.AncestorHover, v.AncestorFocus, v.AncestorActive = cs.AncestorHover, cs.AncestorFocus, cs.AncestorActive
	return &v
}

// Draw skips a display:none element entirely, and — for an element whose
// text appearance changes under :hover/:focus/:active — swaps the child
// label/marker/icon color+decoration to the current state before painting.
func (e *El) Draw(canvas qui.Canvas) {
	if e.displayNone || qui.DrawSuppressed(e) {
		return
	}
	// Style's zero opacity is the native-widget "unspecified" sentinel.
	// CSS zero is explicit: skip the entire painted subtree while retaining
	// its layout and hit region (transparent form controls remain clickable).
	if e.lastCS != nil && e.lastCS.HasOpacity && e.lastCS.Opacity == 0 && e.Style().Opacity <= 0 {
		return
	}
	// Resolve the ancestor-state variant for the current trigger set once
	// per frame; it drives visibility, the box overlay and the text swap.
	v := e.preparePaint()
	if e.web() && !oldPaint {
		e.Box.PaintChildren, e.Box.HitChildren = e.paintPhases, e.hitPhases
	} else {
		e.Box.PaintChildren, e.Box.HitChildren = nil, nil
	}
	if e.paintsHidden(v) {
		// Nothing below computes visible: nothing of the subtree paints, and
		// the effects of the box — an opacity, filter or mask layer — have
		// nothing to apply to. (Bilibili's player keeps a hidden marquee
		// with a gradient mask over its video: every frame of the bullet
		// comments crossing it pushed two layers and filled the mask.)
		if !e.hasVisibleDescendant() {
			return
		}
		// visibility: hidden hides the box's own paint and text, not its
		// descendants: one with visibility: visible still shows
		// (css-display-3 §4.1). Only child elements draw, each deciding
		// for itself.
		e.Box.SkipOwnPaint, e.Box.ChildFilter = true, isElWidget
		e.Box.Draw(canvas)
		e.Box.SkipOwnPaint, e.Box.ChildFilter = false, nil
		return
	}
	if cs := e.lastCS; cs != nil && cs.Gradient != nil && textBackgroundClip(cs) {
		// Paint the gradient into a layer, then retain only glyph coverage.
		b := e.Bounds()
		layer := canvas.SaveLayer(b, qui.Paint{})
		canvas.DrawShape(qui.ShapeRect(b), qui.Paint{Shader: cs.Gradient.shaderFor(b)})
		mask := canvas.SaveLayer(b, qui.Paint{BlendMode: qui.BlendDstIn})
		shader, bg := e.Box.BackgroundShader, e.Style().Background
		e.Box.BackgroundShader = nil
		e.Style().Background = qui.Color{}
		e.Box.Draw(canvas)
		e.Box.BackgroundShader = shader
		e.Style().Background = bg
		canvas.RestoreTo(mask)
		canvas.RestoreTo(layer)
	} else {
		e.Box.Draw(canvas)
	}
	e.drawEditing(canvas) // contenteditable caret (edit_view.go)
}

// applyStateText resolves the text color + decoration for the box's current
// interactive state (layering resting → ancestor-state → hover → focus →
// active, each overriding only the fields it actually changes, mirroring
// Box's box-decoration overlay) and pushes it onto the child label / list
// marker / icon. Cheap per-frame field writes; no relayout (color/decoration
// don't affect metrics). Font-weight/size state changes are intentionally
// not applied here — they would reflow and need a restyle instead. av is the
// caller's ancestorStateVariant() (Draw resolves it once per frame).
func (e *El) applyStateText(av *ancestorVariant) {
	cs := e.lastCS
	if cs == nil {
		return
	}
	color, under, strike := cs.Color, cs.Underline, cs.LineThrough
	pick := func(v *ComputedStyle) {
		if v == nil {
			return
		}
		if v.Color != cs.Color {
			color = v.Color
		}
		if v.Underline != cs.Underline {
			under = v.Underline
		}
		if v.LineThrough != cs.LineThrough {
			strike = v.LineThrough
		}
	}
	if av != nil {
		pick(av.cs)
	}
	if e.Hovering() {
		pick(cs.Hover)
	}
	if e.Focused() {
		if e.FocusVisibleNow() && cs.FocusVisible != nil {
			pick(cs.FocusVisible)
		} else {
			pick(cs.Focus)
		}
	}
	if e.Pressed() {
		pick(cs.Active)
	}
	var dec qui.TextDecoration
	if under {
		dec |= qui.DecorationUnderline
	}
	if strike {
		dec |= qui.DecorationLineThrough
	}
	if e.textLabel != nil {
		e.textLabel.Style().Foreground = color
		e.textLabel.Paragraph.Decoration = dec
	}
	if e.gen().markerLabel != nil && !e.gen().markerOwnColor {
		e.gen().markerLabel.Style().Foreground = color
	}
	if e.gen().markerShape != nil && !e.gen().markerOwnColor {
		e.gen().markerShape.color = color
	}
	if e.media().iconImg != nil && !e.media().iconUntinted {
		e.media().iconImg.tint = color
	}
	if si, ok := e.media().imgWidget.(*svgImage); ok {
		si.tint = color
		if e.media().inlineSVG != nil {
			e.media().inlineSVG.SetColor(color)
		}
	}
}

// Layout lays out the element. For a scroll host it first re-measures the
// inner content at the width it is being given, so the ScrollView's scroll
// range tracks the real, wrap-resolved content size — a descendant can
// change size WITHOUT a width change or a child-list change (a restyled
// height, longer text, a swapped image), and nothing else would notice.
// updateScrollContent only calls SetContent when the natural size actually
// differs, so the resulting InvalidateLayout can't loop.
func (e *El) Layout(rect qui.Rect) {
	if g := e.rootScrollbarGutter(); g > 0 {
		rect.W = max(0, rect.W-g)
		if strings.Contains(e.lastCS.raw["scrollbar-gutter"], "both-edges") {
			rect.X += g / 2
		}
	}
	e.updateContainerWidth(rect.W, true)
	e.resolveChildPctMargins(qui.Size{W: rect.W, H: rect.H})
	if h, ok := e.zeroHeight(); ok {
		rect.H = h
	}
	if e.overflowScroll && e.scr().scrollView != nil {
		ins := e.Style().ContentInsets()
		e.updateScrollContentAt(rect.W-ins.Horizontal(), rect.H-ins.Vertical())
	}
	e.Box.Layout(rect)
	e.fillBackingHeight()
	if e.web() && e.markerWidget() != nil && e.gen().liMarker != nil {
		ins := e.Style().ContentInsets()
		sz := qui.MeasureChild(e.gen().liMarker, qui.Size{W: rect.W - ins.Horizontal()})
		e.gen().liMarker.Layout(qui.Rect{X: rect.X + ins.Left, Y: rect.Y + ins.Top, H: sz.H})
	}
	if e.ev().onLayout != nil {
		e.ev().onLayout(e)
	}
	e.maybeAutofocus()
	if e.ev().onFileDrop != nil && e.ev().fileDropRelease == nil {
		e.syncFileDropRetain()
	}
}

// fillBackingHeight gives a text control the height its El was laid out
// at. The El is the control's box in its parent's layout (hoistControl-
// Layout), and a flex container may stretch it (align-items: stretch, the
// default) past the backing's own height: the field must fill it, its text
// centered in the taller box, as Chrome draws GitHub's branch filter (an
// <input> stretched in an inline-flex wrapper).
func (e *El) fillBackingHeight() {
	switch e.ctl().backing.(type) {
	case *widgets.Input, *widgets.Select, *widgets.TextArea:
	default:
		return
	}
	kb := e.ctl().backing.Bounds()
	b := e.Bounds()
	ins := e.Style().ContentInsets()
	want := b.H - ins.Vertical()
	if want <= kb.H+0.5 || kb.Y > b.Y+ins.Top+0.5 {
		return
	}
	kb.H = want
	e.ctl().backing.Layout(kb)
}

// maybeAutofocus honors the `autofocus` attribute once: the first layout
// with a window (the element is mounted — in a portal that is the mount
// itself) posts the focus move, so it runs after the mount's own focus
// handling instead of fighting it mid-layout.
func (e *El) maybeAutofocus() {
	if e.ev().autofocused {
		return
	}
	if _, ok := e.Attr("autofocus"); !ok {
		return
	}
	win := e.Window()
	if win == nil {
		return
	}
	if e.ev().autofocused != true {
		e.evMut().autofocused = true
	}
	win.PostJob(func() { e.RequestFocus() })
}

// beginDrag lifts the element: it dims and starts following the cursor, and
// the window cursor switches to a hand so the gesture reads as a drag.
// dragGhost is the element the drag feedback (dim + follow) is applied to.
// Normally the drag source itself; for a drag handle it's the handle's
// parent row, so grabbing a small handle still lifts the whole row.
func (e *El) dragGhost() *El {
	if e.ev().dragHandle {
		if p, ok := e.Parent().(*El); ok && p != nil {
			return p
		}
	}
	return e
}

func (e *El) beginDrag(de qui.DragEvent) {
	if e.ev().dragging != true {
		e.evMut().dragging = true
	}
	e.evMut().dragStart = qui.Point{X: de.X, Y: de.Y}
	e.evMut().savedVisualTransform = e.dragGhost().VisualTransform
	e.liftAncestors(1)
	if w := e.Window(); w != nil {
		w.SetCursor(qui.CursorHand)
		w.Invalidate()
	}
}

// liftAncestors adds delta to the drag-lift count of every El above the drag
// ghost, so the whole chain from the ghost to the root paints last at its own
// level. Without it a ghost nested one box deep (a row wrapped with its drop
// indicators, a cell in a grid item) disappears UNDER the next wrapper as
// soon as it is dragged over it: z-index only ever orders siblings.
func (e *El) liftAncestors(delta int) {
	for p := e.dragGhost().Parent(); p != nil; p = p.Parent() {
		if pe, ok := p.(*El); ok {
			pe.evMut().dragLift += delta
		}
	}
}

// updateDrag moves the lifted element with the pointer via a paint-only
// VisualTransform — no relayout and, crucially, no shift of the hit-test
// bounds, so the element under the cursor (the real drop target) resolves
// correctly instead of the dragged source. A horizontal drag tracks the X
// delta (tabs), the default vertical drag tracks Y (lists), and a free drag
// tracks both (wrapped grids).
func (e *El) updateDrag(de qui.DragEvent) {
	if !e.ev().dragging {
		return
	}
	t := &widgets.BoxTransform{SX: 1, SY: 1}
	switch e.ev().dragAxis {
	case DragAxisHorizontal:
		t.TX = de.X - e.ev().dragStart.X
	case DragAxisFree:
		t.TX = de.X - e.ev().dragStart.X
		t.TY = de.Y - e.ev().dragStart.Y
	default:
		t.TY = de.Y - e.ev().dragStart.Y
	}
	e.dragGhost().VisualTransform = t
	if w := e.Window(); w != nil {
		w.Invalidate() // the element moved; repaint the whole window for this frame
	}
}

// endDrag restores the ghost row's pre-drag transform/opacity and cursor.
// Fires before the drop is dispatched, so the source is back to normal by
// the time the list reorders.
func (e *El) endDrag() {
	if !e.ev().dragging {
		return
	}
	if e.ev().dragging != false {
		e.evMut().dragging = false
	}
	e.dragGhost().VisualTransform = e.ev().savedVisualTransform
	if e.ev().savedVisualTransform != nil {
		e.evMut().savedVisualTransform = nil
	}
	e.liftAncestors(-1)
	if w := e.Window(); w != nil {
		w.SetCursor(qui.CursorDefault)
		w.Invalidate()
	}
	if e.ev().onDragEnd != nil {
		e.ev().onDragEnd()
	}
}

// dragSourceKey returns the DragKey of the element being dragged, or "".
func dragSourceKey(de qui.DragEvent) string {
	if src, ok := de.Source.(*El); ok {
		return src.ev().dragKey
	}
	return ""
}

// appRegionFor resolves the app-region that governs a press whose target is
// t, from this element's point of view.
//
// The value on the DEEPEST element wins, not this one's: app-region inherits
// during the cascade, so a `no-drag` tab inside a `drag` strip already
// reports no-drag on itself and on its own children. Walking down from the
// event target means the strip (which receives the press by bubbling) honors
// that carve-out without having to know which of its descendants declared
// it. Returns "" when nothing in the chain is a drag region.
func (e *El) appRegionFor(t qui.Widget) string {
	for w := t; w != nil && w != qui.Widget(e); w = w.Parent() {
		if el, ok := w.(*El); ok && el.lastCS != nil && el.lastCS.AppRegion != "" {
			return el.lastCS.AppRegion
		}
	}
	if e.lastCS != nil {
		return e.lastCS.AppRegion
	}
	return ""
}

// Handle adds click + drop dispatch on top of Box's hover/press tracking.
func (e *El) Handle(event qui.Event) bool {
	if ge, ok := event.(qui.GestureEvent); ok {
		if ge.Type() == qui.EventGesturePinch && e.ev().onPinch != nil && ge.Phase() != qui.PhaseCapture && ge.DScale != 0 {
			return e.ev().onPinch(ge.DScale, ge.X, ge.Y)
		}
		return false
	}
	if de, ok := event.(qui.DragEvent); ok {
		switch de.Type() {
		case qui.EventDragStart:
			e.beginDrag(de)
			return true
		case qui.EventDragMove:
			e.updateDrag(de)
			if e.ev().dragging && e.ev().onDragMove != nil {
				e.ev().onDragMove(de.WindowX, de.WindowY)
			}
			return true
		case qui.EventDragOver:
			if e.ev().onDragOver != nil {
				b := e.Bounds()
				var after bool
				if e.ev().dragAxis == DragAxisVertical {
					after = b.H > 0 && de.Y > b.Y+b.H/2
				} else {
					// Horizontal strips AND wrapped grids both insert in
					// reading order, so the side is the horizontal midpoint.
					after = b.W > 0 && de.X > b.X+b.W/2
				}
				e.ev().onDragOver(dragSourceKey(de), after)
				return true
			}
		case qui.EventDragEnd:
			was := e.ev().dragging
			e.endDrag()
			if was && e.ev().onDragEndAt != nil {
				e.ev().onDragEndAt(DragEnd{X: de.WindowX, Y: de.WindowY, Accepted: de.Accepted})
			}
			return true
		case qui.EventDrop:
			if de.Data != nil && len(de.Data.Files) > 0 {
				if e.ev().onFileDrop != nil {
					e.ev().onFileDrop(append([]string(nil), de.Data.Files...))
					return true
				}
				return false
			}
			if e.ev().onDrop != nil {
				e.ev().onDrop(dragSourceKey(de))
				return true
			}
		}
		return false
	}
	handled := e.Box.Handle(event)
	if ke, ok := event.(qui.KeyEvent); ok {
		// A paste hook beats the focused field to Cmd/Ctrl+V, so it runs
		// in the capture phase.
		if e.Enabled() && e.handlePaste(ke) {
			return true
		}
		// The autocomplete popup gets first refusal — during CAPTURE too, so
		// an Enter meant for the suggestion list never reaches the field and
		// becomes a form submit (see El.handleSuggestKey).
		if e.handleSuggestKey(ke) {
			return true
		}
		// Keys arrive on the focused element and bubble to its ancestors, so
		// both "this element has focus" and "a descendant does" land here.
		// A disabled element eats its keys without acting, like its clicks.
		if !e.Enabled() {
			return handled
		}
		// A form control's keys target its backing widget, which sits
		// below the element. In the DOM the element IS the target, and its
		// listeners run before the control's default action — so an
		// <input>'s keydown sees Esc before the field spends it dropping a
		// selection. Run the element's own handlers here, ahead of the
		// backing control, and not again while bubbling.
		ownControl := e.ownsControlTarget(ke.Target())
		if ownControl && ke.Phase() == qui.PhaseCapture {
			switch ke.Type() {
			case qui.EventKeyDown:
				if e.ev().onKeyDown != nil && e.ev().onKeyDown(ke) {
					return true
				}
				if e.bubbleFromControl(ke, func(a *El) bool { return a.ev().onKeyDown != nil && a.ev().onKeyDown(ke) }) {
					return true
				}
			case qui.EventKeyUp:
				if e.ev().onKeyUp != nil && e.ev().onKeyUp(ke) {
					return true
				}
				if e.bubbleFromControl(ke, func(a *El) bool { return a.ev().onKeyUp != nil && a.ev().onKeyUp(ke) }) {
					return true
				}
			}
			return handled
		}
		// Author key handlers act on target / bubble only — DOM semantics,
		// as for clicks below. Run during capture, an ancestor's handler
		// would beat the focused element to its own keys: a dialog's
		// Enter-to-confirm firing before the focused <textarea> inserts
		// its newline.
		if ke.Phase() == qui.PhaseCapture {
			return handled
		}
		if e.heardEarly(ke) {
			return handled
		}
		switch ke.Type() {
		case qui.EventKeyDown:
			if !ownControl && e.ev().onKeyDown != nil && e.ev().onKeyDown(ke) {
				return true
			}
			// An editing host's default action (edit_input.go).
			if e.editKeyDown(ke) {
				return true
			}
			// A focused tabindex scroll container scrolls with the arrow
			// keys (its default action, after the author's handler).
			if sv := e.scr().scrollView; sv != nil && sv.FocusDelegated && e.overflowScroll &&
				ke.Target() == qui.Widget(e) && sv.ScrollKey(ke) {
				return true
			}
			// A focused push button presses on Enter's keydown, after the
			// author's keydown handler had its chance (DOM order); Space
			// only arms it — it presses on the keyup, as in a browser.
			if e.isPushButton() && ke.Target() == qui.Widget(e) {
				switch ke.Key {
				case qui.KeyEnter:
					return e.pressFromKeyboard(ke.Mods)
				case qui.KeySpace:
					if e.ev().spaceArmed != true {
						e.evMut().spaceArmed = true
					}
					return true
				}
			}
		case qui.EventKeyUp:
			if !ownControl && e.ev().onKeyUp != nil && e.ev().onKeyUp(ke) {
				return true
			}
			if ke.Key == qui.KeySpace && e.ev().spaceArmed && e.isPushButton() && ke.Target() == qui.Widget(e) {
				if e.ev().spaceArmed != false {
					e.evMut().spaceArmed = false
				}
				e.pressFromKeyboard(ke.Mods)
				return true
			}
		}
		return handled
	}
	if ce, ok := event.(qui.CharEvent); ok && ce.Phase() != qui.PhaseCapture && e.editChar(ce) {
		return true
	}
	me, ok := event.(qui.MouseEvent)
	if !ok {
		return handled
	}
	// State boundaries on a trigger element repaint its dependents (the
	// elements whose ancestor-state styling this element's hover / press
	// drives) — see notifyStateDeps. Box.Handle above already updated the
	// hover / pressed flags for this event.
	switch me.Type() {
	case qui.EventMouseEnter, qui.EventMouseLeave, qui.EventMouseDown, qui.EventMouseUp:
		e.notifyStateDeps()
	}
	// A disabled element consumes its pointer events without acting: no
	// author handler, no built-in control behavior. Hover/press bookkeeping
	// above still ran, so :hover styling is unaffected.
	if !e.Enabled() {
		return handled
	}
	// A form control's pointer events target its backing widget, as its
	// keys do (see the key path above), and the control consumes most of
	// them: the press that places the caret / toggles / opens, the release
	// that ends a text drag, the wheel that scrolls a <textarea>. Run the
	// element's own handlers ahead of it, in the capture phase, so they fire
	// at all, see the control's state from before its default action, and
	// can suppress that action by consuming the event — and not again while
	// bubbling.
	if e.ownsControlTarget(me.Target()) {
		if me.Phase() == qui.PhaseCapture {
			return e.handleControlPointer(me, handled)
		}
		return handled
	}
	// Pointer transitions are synthesized per widget with no bubbling, so
	// they fire regardless of phase and never compete with a descendant.
	switch me.Type() {
	case qui.EventMouseEnter:
		if e.ev().onMouseEnter != nil {
			e.ev().onMouseEnter()
		}
	case qui.EventMouseLeave:
		if e.ev().onMouseLeave != nil {
			e.ev().onMouseLeave()
		}
	case qui.EventScroll:
		// Wheel handlers run innermost-first (bubble phase) and only consume
		// the event when they say so — otherwise the enclosing ScrollView
		// keeps scrolling, matching a DOM handler that skips preventDefault.
		if e.ev().onWheel != nil && me.Phase() != qui.PhaseCapture && !e.heardEarly(me) {
			if e.ev().onWheel(me.WheelPixels()) {
				return true
			}
		}
	}
	// Everything below is an ACTION (click, context menu, window drag, link
	// navigation), and actions belong to the innermost element that wants
	// them — DOM semantics. Dispatch reaches ancestors during the capture
	// phase too, and acting there would both fire the outer handler first
	// and swallow the release on the way down: a clickable row containing a
	// ✕ button would activate the row and never close it. The hover / press
	// bookkeeping above still runs in every phase, so `.row:active` styling
	// from a press on a child is unaffected.
	if me.Phase() == qui.PhaseCapture {
		return handled
	}
	if e.editMouse(me) { // caret placement / selection in an editing host
		handled = true
	}
	switch me.Type() {
	case qui.EventMouseDown:
		if e.ev().earlyPress.SameDispatch(me) {
			if v := e.evp; v != nil {
				v.earlyPress = qui.MouseEvent{}
			}
		} else {
			if e.ev().onPointerDown != nil && e.ev().onPointerDown(e.pointerEvent(me, nil)) {
				return true
			}
			// A right press: every pointerdown up the path, then every
			// contextmenu — the DOM's order (click_propagation.go).
			if me.Button == qui.MouseButtonRight && e.bubblePressFromControl(me) {
				return true
			}
		}
		if me.Button == qui.MouseButtonRight && !e.heardEarly(me) {
			e.dispatchContextMenu(me)
		}
	case qui.EventMouseMove:
		if e.ev().onPointerMove != nil && e.ev().onPointerMove(e.pointerEvent(me, nil)) {
			return true
		}
	case qui.EventMouseUp:
		if e.heardEarly(me) {
			// A descendant dispatched this release for the whole path.
			return handled
		}
		// The innermost element runs the release for the path: every
		// pointerup, then — a left click — every click (Chrome semantics,
		// click_propagation.go). Returning `handled` lets the event go on
		// to non-element widgets above.
		if e.dispatchRelease(me, me.ReleasedOver(e)) {
			return true
		}
		return handled
	}
	// A press inside an `app-region: drag` area moves the OS window (the
	// browser title-bar gesture). Checked here — after the capture phase and
	// after backing controls have had the press — so a button or text field
	// in the strip still wins; see appRegionFor for the no-drag carve-out.
	if me.Type() == qui.EventMouseDown && me.Button == qui.MouseButtonLeft &&
		me.Phase() != qui.PhaseCapture && e.appRegionFor(me.Target()) == "drag" {
		if win := e.Window(); win != nil && win.BeginWindowDrag() {
			return true
		}
	}
	return handled
}

// fireClick runs the element's click handlers for a left release that
// completes a click — none once the click was stopped below — and reports
// whether any ran and whether the release completes a double click (the
// dblclick handlers run in a second pass, after every click handler: the
// DOM order is click, click, dblclick). PreventDefault / StopPropagation
// land in cs.
//
// Double click: two releases close together in time and space. Timed off
// the event's own timestamp (not the wall clock) so tests and replayed
// recordings behave like live input. Recorded on every release, stopped
// or not, so the next one can be compared.
func (e *El) fireClick(me qui.MouseEvent, cs *clickDispatch) (acted, isDouble bool) {
	isDouble = e.isDoubleClick(me)
	if cs.stopped {
		return false, isDouble
	}
	if e.ev().onClickEvent != nil {
		pe := e.pointerEvent(me, &cs.prevented)
		pe.stopped = &cs.stopped
		e.ev().onClickEvent(pe)
		acted = true
	}
	if e.ev().onClick != nil {
		e.ev().onClick()
		acted = true
	}
	if e.ev().onClickMods != nil {
		e.ev().onClickMods(me.Mods)
		acted = true
	}
	return acted, isDouble
}

// ownsControlTarget reports whether t is this element's backing control or
// inside it — an event the DOM would target at the element itself.
func (e *El) ownsControlTarget(t qui.Widget) bool {
	if e.ctl().backing == nil {
		return false
	}
	for w := t; w != nil && w != qui.Widget(e); w = w.Parent() {
		if w == e.ctl().backing {
			return true
		}
	}
	return false
}

// handleControlPointer runs the element's own pointer handlers for an event
// targeting its backing control, during the capture phase — ahead of the
// control's default action. Returning true (a consuming handler) stops the
// event before the control sees it.
//
// The click fires on the release here too, before the control's own
// release: the controls consume it (Input / TextArea end a drag-selection
// there), so a click waiting for the bubble would never come. No control
// acts on a click — checkbox, radio, select and range activate on the
// press — so the release still reaches the control after a PreventDefault,
// which keeps its gesture from being left half-finished.
func (e *El) handleControlPointer(me qui.MouseEvent, handled bool) bool {
	switch me.Type() {
	case qui.EventScroll:
		if e.ev().onWheel != nil && e.ev().onWheel(me.WheelPixels()) {
			return true
		}
		if e.bubbleFromControl(me, func(a *El) bool { return a.ev().onWheel != nil && a.ev().onWheel(me.WheelPixels()) }) {
			return true
		}
	case qui.EventMouseDown:
		if e.ev().onPointerDown != nil && e.ev().onPointerDown(e.pointerEvent(me, nil)) {
			return true
		}
		if e.bubblePressFromControl(me) {
			return true
		}
		if me.Button == qui.MouseButtonRight && e.dispatchContextMenu(me) {
			// A context-menu handler owns the right press: the control
			// doesn't also act on it.
			return true
		}
	case qui.EventMouseMove:
		if e.ev().onPointerMove != nil && e.ev().onPointerMove(e.pointerEvent(me, nil)) {
			return true
		}
	case qui.EventMouseUp:
		// Released over the element ends the click. A <select> press opens
		// its dropdown, whose popup layer then lies under the release, so
		// the element's own box counts too — the press began on it (the
		// release is captured here), and sliding off it still cancels.
		over := me.ReleasedOver(e) || e.Bounds().Contains(qui.Point{X: me.X, Y: me.Y})
		if e.dispatchRelease(me, over) {
			return true
		}
	}
	return handled
}

// bubblePressFromControl runs the ancestors' pointerdown listeners for a
// press on this element's backing control, innermost first, before the
// control acts: the control consumes the press, so its real bubble would
// never reach them, and in the DOM they hear pointerdown before the press's
// default action. Each ancestor remembers the press so a bubble the control
// does let through doesn't fire it again. A consuming listener stops the
// press there, control included.
func (e *El) bubblePressFromControl(me qui.MouseEvent) bool {
	win := qui.LocalPointToWindow(e, qui.Point{X: me.X, Y: me.Y})
	for a := e.elParent; a != nil; a = a.elParent {
		if a.ev().onPointerDown == nil || !a.Enabled() {
			continue
		}
		local := me
		p := qui.WindowPointToLocal(a, win)
		local.X, local.Y = p.X, p.Y
		a.evMut().earlyPress = me
		if a.ev().onPointerDown(a.pointerEvent(local, nil)) {
			return true
		}
	}
	return false
}

// bubbleFromControl runs the ancestors' listeners (run) for a key or wheel
// event on this element's backing control, innermost first, before the
// control acts — the keydown / wheel counterpart of bubblePressFromControl:
// the control consumes the event (a <textarea>'s Enter, its scroll), so its
// real bubble never reaches them, and in the DOM they hear it before its
// default action. Each ancestor remembers the event (heardEarly) so a
// bubble the control does let through doesn't fire it again. A consuming
// listener stops the event there, control included.
func (e *El) bubbleFromControl(ev qui.Event, run func(a *El) bool) bool {
	for a := e.elParent; a != nil; a = a.elParent {
		if !a.Enabled() {
			continue
		}
		a.evMut().earlyEvent = ev
		if run(a) {
			return true
		}
	}
	return false
}

// heardEarly reports (and forgets) whether this element's listener already
// ran for ev ahead of its bubble phase.
func (e *El) heardEarly(ev qui.Event) bool {
	if e.ev().earlyEvent == nil {
		return false
	}
	d, ok := ev.(interface{ SameDispatch(qui.Event) bool })
	if !ok || !d.SameDispatch(e.ev().earlyEvent) {
		return false
	}
	if e.ev().earlyEvent != nil {
		e.evMut().earlyEvent = nil
	}
	return true
}

// doubleClickWindow / doubleClickSlop are the gesture thresholds: the
// platform double-click interval most systems ship, and a few pixels of
// hand tremor.
const (
	doubleClickWindow = 400 * time.Millisecond
	doubleClickSlop   = 5
)

// isDoubleClick reports whether this left release completes a double click,
// and records the release either way so the next one can be compared. A
// release outside the time or distance window starts a fresh gesture.
func (e *El) isDoubleClick(me qui.MouseEvent) bool {
	prevAt, prevX, prevY := e.ev().lastClickAt, e.ev().lastClickX, e.ev().lastClickY
	e.evMut().lastClickAt, e.evMut().lastClickX, e.evMut().lastClickY = me.When, me.X, me.Y
	if prevAt.IsZero() || me.When.Sub(prevAt) > doubleClickWindow {
		return false
	}
	if absf(me.X-prevX) > doubleClickSlop || absf(me.Y-prevY) > doubleClickSlop {
		return false
	}
	// Consume the pair so a third click starts over rather than reading as
	// a second double click.
	if v := e.evp; v != nil {
		v.lastClickAt = time.Time{}
	}
	return true
}

// InlineBaseline reports this element's first-line text baseline (distance
// from its top) so that when it rides in an inline run as an atomic box — a
// styled link kept as its own box for :hover recoloring, say — the IFC aligns
// its text baseline with the surrounding text instead of dropping its bottom
// edge onto the baseline (which left it sitting visibly high). Returns 0 for
// elements without a resolved style, letting the IFC fall back to bottom-on-
// baseline (correct for image / block-ish boxes). Satisfies
// qui.InlineBaselineProvider.
func (e *El) InlineBaseline() float32 {
	if b, ok := e.ctl().backing.(qui.InlineBaselineProvider); ok {
		if baseline := b.InlineBaseline(); baseline > 0 {
			return baseline
		}
	}
	cs := e.lastCS
	if cs == nil {
		return 0
	}
	// A checkbox / radio / switch sits with its border-box bottom on the
	// baseline (its bottom margin hangs into the descent), as in Chrome.
	switch e.ctl().backing.(type) {
	case *widgets.CheckBox, *widgets.RadioButton, *widgets.Switch:
		return qui.MeasureChild(e, qui.Size{}).H
	}
	if b, ok := e.gridInlineBaseline(cs); ok {
		return b
	}
	if b, ok := e.flexRowBaseline(cs); ok {
		return b
	}
	// A block child can supply an inline-block's last line baseline (for
	// example a closed details element's summary). Hidden and floated children
	// do not supply in-flow lines.
	if !cs.OverflowClip && !e.overflowScroll && e.text == "" && e.flowKids == nil && e.textLabel == nil {
		kids := e.ChildList()
		for i := len(kids) - 1; i >= 0; i-- {
			child, ok := kids[i].(*El)
			if !ok || child.displayNone || child.lastCS == nil || child.Style().Float != qui.FloatNone || child.lastCS.Position == "absolute" || child.lastCS.Position == "fixed" {
				continue
			}
			if baseline := child.InlineBaseline(); baseline > 0 {
				height := qui.MeasureConstrained(e, qui.Size{}).H
				childHeight := qui.MeasureConstrained(child, qui.Size{}).H
				return height - e.Style().ContentInsets().Bottom - child.Style().Margin.Bottom - childHeight + baseline
			}
		}
	}
	// CSS: an inline-block with no in-flow line boxes, or whose overflow is
	// not visible, takes its bottom margin edge as its baseline — 0 here
	// (bottom on the line's baseline).
	if cs.OverflowClip || e.overflowScroll || (e.text == "" && e.flowKids == nil && e.textLabel == nil) {
		return 0
	}
	return e.textTopBaseline(cs)
}

// gridInlineBaseline is an inline grid's first baseline (css-grid-2
// §11.8): from the item its layout picked, which needs the grid laid out
// at its own size first.
func (e *El) gridInlineBaseline(cs *ComputedStyle) (float32, bool) {
	if !isGridDisplay(cs.Display) || cs.WritingMode != wmHorizontal || cs.OverflowClip || e.overflowScroll {
		return 0, false
	}
	if _, ok := e.LayoutEngine.(cssGrid); !ok {
		return 0, false
	}
	sz := qui.MeasureConstrained(e, qui.Size{})
	b := e.Bounds()
	if b.W != sz.W || b.H != sz.H || e.lay().baseItems[0] == nil {
		e.Layout(qui.Rect{X: b.X, Y: b.Y, W: sz.W, H: sz.H})
		b = e.Bounds()
	}
	y, ok, done := containerItemBaseline(e, 0, baseReq{})
	if !done || !ok {
		return 0, false
	}
	return max(y-b.Y, 0.001), true
}

// flexRowBaseline is a row flex container's baseline (CSS Flexbox § 8.5):
// its first item's baseline where that item sits in the container — an
// `align-items: center` button's text is centered, not at its top, so a
// row of inline-flex buttons beside text lines up on the text.
func (e *El) flexRowBaseline(cs *ComputedStyle) (float32, bool) {
	if !isFlexDisplay(cs.Display) || cs.FlexDirection != qui.Horizontal {
		return 0, false
	}
	var item qui.Widget
	for _, k := range e.ChildList() {
		if k == nil {
			continue
		}
		if ke, ok := k.(*El); ok && (ke.displayNone || ke.lastCS != nil &&
			(ke.lastCS.Position == "absolute" || ke.lastCS.Position == "fixed")) {
			continue
		}
		item = k
		break
	}
	if item == nil {
		return 0, false
	}
	var itemBase float32
	if ke, ok := item.(*El); ok {
		itemBase = ke.InlineBaseline()
		if itemBase == 0 && ke.lastCS != nil && ke.lastCS.OverflowClip && !ke.overflowScroll &&
			(ke.text != "" || ke.flowKids != nil || ke.textLabel != nil) {
			// A flex item's baseline is its first line's even when it
			// clips (css-flexbox-1 §8.5): the bottom-edge baseline of an
			// overflow:hidden box is the inline-block rule. GitHub's
			// `.Truncate-text { overflow: hidden }` file name made every
			// diff file header 12px taller.
			itemBase = ke.textTopBaseline(ke.lastCS)
		}
		if itemBase == 0 {
			itemBase = qui.MeasureConstrained(item, qui.Size{}).H // synthesize at the item's border-box bottom
		}
	} else {
		itemBase = e.textHalfLeadingAscent(cs) // the container's own text run
	}
	st := e.Style()
	ins := st.ContentInsets()
	// Unconstrained text measurement may use its min-content width. That
	// would wrap a multiword item and invent extra cross-axis centering in
	// an otherwise single-line inline-flex. Use its intrinsic row width.
	contentH := qui.MeasureConstrained(e, qui.Size{W: qui.MaxContentWidth(e)}).H - ins.Vertical()
	itemH := qui.MeasureConstrained(item, qui.Size{W: qui.MaxContentWidth(item)}).H
	m := item.Style().Margin
	align := qui.FlexItemOf(item).Align
	if align == qui.AlignDefault {
		align = cs.AlignItems
	}
	var off float32
	switch align {
	case qui.AlignCenter:
		off = (contentH - itemH - m.Vertical()) / 2
	case qui.AlignEnd:
		off = contentH - itemH - m.Vertical()
	}
	return ins.Top + max(off, 0) + m.Top + itemBase, true
}

// textTopBaseline is the baseline of text set at the top of the content
// box: padding + border + half-leading + ascent.
func (e *El) textTopBaseline(cs *ComputedStyle) float32 {
	st := e.Style()
	borderTop := st.BorderSize
	if st.BorderWidths.Top > borderTop {
		borderTop = st.BorderWidths.Top
	}
	return st.Padding.Top + borderTop + e.textHalfLeadingAscent(cs)
}

// textHalfLeadingAscent is the first text line's baseline from the top of
// its line box: half the leading plus the font's ascent.
func (e *El) textHalfLeadingAscent(cs *ComputedStyle) float32 {
	f := fontFrom(cs)
	if e.web() {
		scale := cs.LineHeight
		if scale < 0 {
			scale = -2
		}
		above, _ := qui.CSSInlineMetrics(f, scale)
		return above
	}
	ascent, descent := qui.FontVerticalMetrics(f)
	// Un-Ceil'd, matching the layout engine's inline metrics — rounding each
	// half up here would predict a baseline the engine no longer paints at.
	// Half-leading above the first line, matching the internal Label's
	// top-aligned text layout (line height distributes leading symmetrically).
	// The line-box height is asked of the engine (memoized) with the same
	// LineHeightScale applyTextStyle hands the Label, rather than re-derived
	// here — a local copy of the formula is exactly what drifted when the
	// engine's line-height semantics changed.
	lineH := qui.BuildTextLayout("", f, qui.TextLayoutOptions{LineHeightScale: cs.LineHeight}).LineHeight
	half := (lineH - (ascent + descent)) / 2
	if half < 0 {
		half = 0
	}
	return half + ascent
}

// ClipboardTableCell reports this cell's table membership so the window's
// copy path can rebuild a real <table> (qui.ClipboardTableCell) — pasting
// into Google Docs / Word / Sheets as a genuine table. The table identity
// is the enclosing <table> El; grid coordinates come from the placement
// buildTable assigned. Non-cells return a nil table.
func (e *El) ClipboardTableCell() (table interface{}, row, col, colSpan, rowSpan int, header bool) {
	if e.tag != "td" && e.tag != "th" {
		return nil, 0, 0, 0, 0, false
	}
	t := e.enclosingTable()
	if t == nil {
		return nil, 0, 0, 0, 0, false
	}
	gi := e.GridItemValue()
	cs, rs := gi.ColSpan, gi.RowSpan
	if cs < 1 {
		cs = 1
	}
	if rs < 1 {
		rs = 1
	}
	// A top <caption> occupies grid row 0 and shifts data cells down; report
	// the data-relative row so clipboard table reconstruction stays correct.
	row = gi.Row - t.lay().captionRowOffset
	if row < 0 {
		row = 0
	}
	return t, row, gi.Col, cs, rs, e.tag == "th"
}

// dragZIndex lifts a dragging element above all normal siblings so its
// content isn't occluded by the elements it's dragged over.
const dragZIndex = 1 << 30

// ZIndex reports the element's CSS z-index so the container paints siblings in
// stacking order (qui.ZIndexed). While this element is the drag source — or
// merely CONTAINS one — it reports dragZIndex so the lifted element paints on
// top of its siblings and of the subtrees it is dragged over. 0 when unset.
func (e *El) ZIndex() int {
	if e.ev().dragging || e.ev().dragLift > 0 {
		return dragZIndex
	}
	if e.lastCS == nil {
		return 0
	}
	return e.lastCS.ZIndex
}

// findByID walks the engine's element tree for the first element with the given
// id (used by <label for=…>). Returns nil when absent or no engine root.
func (e *El) findByID(id string) *El {
	if e.engine == nil || e.engine.root == nil {
		return nil
	}
	var found *El
	var walk func(*El)
	walk = func(x *El) {
		if found != nil {
			return
		}
		if x.attrs["id"] == id {
			found = x
			return
		}
		for _, k := range x.elementKids {
			if ke, ok := k.(*El); ok {
				walk(ke)
			}
		}
	}
	walk(e.engine.root)
	return found
}

// activateFromLabel is invoked when an associated <label> is clicked: it
// toggles a checkbox, selects a radio, or focuses a text control.
// pressFromKeyboard runs a push button's click behavior for an Enter /
// Space press: the author handlers, then the built-in form behavior —
// what a mouse click on it runs. Reports whether anything acted.
func (e *El) pressFromKeyboard(mods qui.Modifiers) bool {
	acted := false
	if e.ev().onClick != nil {
		e.ev().onClick()
		acted = true
	}
	if e.ev().onClickMods != nil {
		e.ev().onClickMods(mods)
		acted = true
	}
	// The synthetic click bubbles to the ancestors' handlers, as a
	// browser's does; the default action follows the whole dispatch.
	e.bubbleSyntheticClick(mods, syntheticClick(e))
	if e.runBuiltinClick() {
		acted = true
	}
	return acted
}

// keyClick fires the element's click listeners for a keyboard activation
// its backing checkable already performed (Space on a checkbox / radio /
// switch) — the browser's synthetic click after the control changed.
func (e *El) keyClick() {
	if e.ev().onClick != nil {
		e.ev().onClick()
	}
	if e.ev().onClickMods != nil {
		e.ev().onClickMods(0)
	}
	e.bubbleSyntheticClick(0, syntheticClick(e))
}

// Click runs the element's click behavior as if it had been clicked —
// the author OnClick handlers, then the built-in control behavior — and
// reports whether anything acted. A disabled element does nothing.
func (e *El) Click() bool {
	if e == nil {
		return false
	}
	if _, disabled := e.attrs["disabled"]; disabled {
		return false
	}
	return e.pressFromKeyboard(0)
}

// runBuiltinClick performs the built-in click behavior of a form control —
// opening the color palette, opening the file dialog, or submitting/resetting
// the enclosing form — and reports whether it acted. It is invoked DIRECTLY
// from event dispatch rather than wired into e.onClick, because the reactive
// reconciler resets e.onClick to the author handler on every prop update: a
// behavior wrapped into onClick would be silently dropped after the first
// re-render (the bug where the color picker went dead once the selection — and
// thus the swatch's value prop — changed).
func (e *El) runBuiltinClick() bool {
	switch {
	case e.isDetailsSummary():
		// <summary> toggles its <details> (HTML § 4.11.1).
		d := e.elParent
		if _, open := d.attrs["open"]; open {
			d.RemoveAttr("open")
		} else {
			d.SetAttr("open", "")
		}
		return true
	case e.isColorInput():
		e.openColorPopup()
		return true
	case e.isFileInput():
		e.openFileDialog()
		return true
	case e.tag == "button" || e.isButtonInput():
		t := e.attrs["type"]
		isSubmit := (e.tag == "button" && (t == "submit" || t == "")) ||
			(e.tag == "input" && t == "submit")
		isReset := t == "reset"
		if (isSubmit || isReset) && e.enclosingForm() != nil {
			if isReset {
				e.resetForm()
			} else {
				e.maybeSubmitForm()
			}
			return true
		}
	}
	return false
}

// activateLabeledControl is a click on a <label> without for=: like the
// browser, it activates the control the label wraps — unless the click
// landed on that control, which already acted on it — and reports whether
// it did. A disabled control stays inert.
func (e *El) activateLabeledControl(target qui.Widget) bool {
	if e.engine != nil && e.engine.scriptActivation {
		return false // the script host clicks the control (LabelControl)
	}
	ctl := e.labeledControl()
	if ctl == nil || target == qui.Widget(ctl) || ctl.ownsControlTarget(target) {
		return false
	}
	if _, disabled := ctl.attrs["disabled"]; disabled {
		return false
	}
	ctl.activateFromLabel()
	return true
}

// labeledControl is the control a <label> without for= is associated with:
// its first labelable descendant (HTML's implicit label association).
func (e *El) labeledControl() *El {
	if e.tag != "label" || strings.TrimSpace(e.attrs["for"]) != "" {
		return nil
	}
	var found *El
	var walk func(*El)
	walk = func(x *El) {
		for _, k := range x.elementKids {
			ke, ok := k.(*El)
			if !ok || found != nil {
				continue
			}
			switch {
			case ke.tag == "input" && ke.attrs["type"] != "hidden",
				ke.tag == "select", ke.tag == "textarea":
				found = ke
			default:
				walk(ke)
			}
		}
	}
	walk(e)
	return found
}

func (e *El) activateFromLabel() {
	e.ensureBacking()
	switch w := e.ctl().backing.(type) {
	case *widgets.CheckBox:
		w.Checked = !w.Checked
		if w.OnChange != nil {
			w.OnChange(w.Checked)
		}
		w.Invalidate()
	case *widgets.RadioButton:
		if e.ctl().radioGrp != nil {
			e.ctl().radioGrp.Select(w)
		}
		w.Invalidate()
	case interface{ SetFocused(bool) }:
		w.SetFocused(true)
	}
}

// enclosingTable walks the element-parent chain to the nearest <table>.
func (e *El) enclosingTable() *El {
	for p := e.elParent; p != nil; p = p.elParent {
		if p.tag == "table" {
			return p
		}
	}
	return nil
}

// ClipboardListItem reports this element's list context so the window's
// copy path can rebuild a real <ol>/<ul> (qui.ClipboardListItem). Only a
// marked <li> qualifies; everything else returns an empty list tag.
func (e *El) ClipboardListItem() (listTag, marker string) {
	if e.tag == "li" && e.gen().marker != "" {
		return e.gen().listTag, e.gen().marker
	}
	return "", ""
}

// clipboardBlockTags is the set of semantic block tags worth preserving
// in a clipboard copy — a pasted heading stays a heading, a quote a
// quote. div/section/… stay generic (the window wraps them in <div>).
var clipboardBlockTags = map[string]bool{
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"p": true, "blockquote": true, "pre": true, "figcaption": true,
}

// ClipboardBlockTag reports this element's semantic block tag so the
// window's copy path wraps its text in the real tag instead of a <div>
// (qui.ClipboardBlock).
func (e *El) ClipboardBlockTag() string {
	if clipboardBlockTags[e.tag] {
		return e.tag
	}
	return ""
}

// InlineAtom lets this element contribute its content to an enclosing
// InlineBox's selection + clipboard copy when it rides the line as an
// atomic inline box (inline-block badge, inline <img>). Implements
// widgets.InlineAtomContent. Elements with no copyable content return "".
func (e *El) InlineAtom() (plain string, spans []qui.TextSpan) {
	if e.isImg() {
		src := e.attrs["src"]
		if src == "" {
			return "", nil
		}
		alt := e.attrs["alt"]
		// Occupy one selectable slot; a plain-text paste shows the alt (or a
		// single space), the HTML flavor carries the picture as <img src>.
		p := alt
		if p == "" {
			p = " "
		}
		return p, []qui.TextSpan{{Text: alt, Image: e.clipboardImageSrc(src)}}
	}
	t := collapseText(e.text)
	if t == "" {
		t = strings.TrimSpace(e.AccessibleName())
	}
	if t == "" {
		return "", nil
	}
	span := qui.TextSpan{Text: t}
	if e.lastCS != nil {
		f := fontFrom(e.lastCS)
		c := e.lastCS.Color
		span.Font = &f
		span.Color = &c
	}
	return t, []qui.TextSpan{span}
}

// clipboardImageSrc resolves an <img> src into a form that survives being
// pasted into another app. A remote (http/https) or already-inline (data:)
// src is kept verbatim. A LOCAL src (relative to BaseDir, or absolute) is
// inlined as a base64 data URI, so the picture travels with the clipboard
// instead of pointing at a path only this app can find. SVG is rasterized
// to PNG first — editors like Google Docs reject image/svg+xml — using the
// element's displayed size + tint. On any error the original src is
// returned unchanged.
func (e *El) clipboardImageSrc(src string) string {
	low := strings.ToLower(src)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:") {
		return src
	}
	path := src
	if !filepath.IsAbs(path) {
		baseDir := ""
		if e.engine != nil {
			baseDir = e.engine.opts.BaseDir
		}
		path = filepath.Join(baseDir, src)
	}
	if strings.HasSuffix(low, ".svg") {
		if doc, err := svg.ParseFile(path); err == nil {
			w, h, tint := e.imgClipboardSizeTint()
			if uri := svgToPNGDataURI(doc, w, h, tint); uri != "" {
				return uri
			}
		}
		return src
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return src
	}
	mime := imageMIME(path)
	if mime == "" {
		return src
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// imgClipboardSizeTint returns the pixel size + tint to rasterize an <img>
// SVG at for the clipboard — the element's CSS width/height (default 20)
// at 2× for crispness, tinted with the computed text color (matching how
// qui paints monochrome icons on screen).
func (e *El) imgClipboardSizeTint() (w, h int, tint qui.Color) {
	fw, fh := float32(20), float32(20)
	if e.lastCS != nil {
		if e.lastCS.HasWidth && e.lastCS.Width > 0 {
			fw = e.lastCS.Width
		}
		if e.lastCS.HasHeight && e.lastCS.Height > 0 {
			fh = e.lastCS.Height
		}
		tint = e.lastCS.Color
	}
	const scale = 2
	return int(fw * scale), int(fh * scale), tint
}

// svgToPNGDataURI rasterizes an SVG to a PNG data URI. Rasterize returns a
// premultiplied-alpha image; PNG uses straight alpha, so un-premultiply
// first or anti-aliased edges darken.
func svgToPNGDataURI(doc *svg.Document, w, h int, tint qui.Color) string {
	img := doc.Rasterize(w, h, tint)
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, unpremultiplyRGBA(rgba)); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// unpremultiplyRGBA converts a premultiplied-alpha image to straight alpha
// (what PNG expects), leaving fully-opaque / fully-transparent pixels
// untouched.
func unpremultiplyRGBA(src *image.RGBA) *image.RGBA {
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	for i := 0; i+3 < len(out.Pix); i += 4 {
		a := out.Pix[i+3]
		if a == 0 || a == 255 {
			continue
		}
		out.Pix[i] = uint8(uint16(out.Pix[i]) * 255 / uint16(a))
		out.Pix[i+1] = uint8(uint16(out.Pix[i+1]) * 255 / uint16(a))
		out.Pix[i+2] = uint8(uint16(out.Pix[i+2]) * 255 / uint16(a))
	}
	return out
}

// imageMIME maps a file extension to an image MIME type for data URIs.
// (SVG is intentionally excluded — it's rasterized to PNG instead.)
func imageMIME(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

// Role reports the accessibility role, so the agent / AX surface addresses
// live elements the same way it does one-shot ones. An explicit ARIA `role`
// attribute wins over the tag's implicit role, as in the browser — a
// `<div role="tab">` is a tab, a `<div role="treeitem">` a tree item.
func (e *El) Role() string {
	if r, _ := e.readAttr("role"); strings.TrimSpace(r) != "" {
		// ARIA allows a fallback list ("switch checkbox"); take the first.
		return strings.Fields(r)[0]
	}
	switch e.tag {
	case "button":
		return qui.RoleButton
	case "a":
		return qui.RoleLink
	case "textarea":
		return qui.RoleTextbox
	case "input":
		// The input TYPE is the role: a checkbox that reports "textbox" is
		// unaddressable as one ([role=checkbox] matches nothing) and lies
		// about what a click will do.
		inputType, _ := e.readAttr("type")
		switch inputType {
		case "checkbox":
			return qui.RoleCheckbox
		case "radio":
			return qui.RoleRadio
		case "range":
			return qui.RoleSlider
		}
		return qui.RoleTextbox
	case "img", "canvas":
		return qui.RoleImage
	case "ul", "ol":
		return qui.RoleListbox
	case "li":
		return qui.RoleListitem
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return qui.RoleHeading
	default:
		return e.tag
	}
}

// AccessibleName returns the element's accessible name, following the
// HTML/ARIA precedence an agent expects:
//
//  1. `aria-label` — the only option for icon-only controls, which have no
//     text content at all. Without this an icon toolbar is invisible to
//     selectors: every button reports name "" and can only be reached by
//     positional index, which silently breaks when the toolbar is reordered.
//  2. text content (including spans folded into an inline run)
//  3. `title` — already used for the hover tooltip, so it is a reasonable
//     last resort rather than a separate concept.
func (e *El) AccessibleName() string {
	if label, _ := e.readAttr("aria-label"); strings.TrimSpace(label) != "" {
		return strings.TrimSpace(label)
	}
	if n := e.textualName(); n != "" {
		return n
	}
	title, _ := e.readAttr("title")
	return strings.TrimSpace(title)
}

// AccessibleState maps the ARIA state attributes onto qui's state bitmask.
//
// Toggle buttons in a CSS-driven UI usually carry their "on" look in a class
// (`.active`), which is invisible to an agent: it can click the button but
// not read back whether the thing is now on. `aria-pressed` / `aria-checked`
// make that assertable. `disabled` is included because a button El has no
// backing control to receive SetEnabled — without this a greyed-out toolbar
// button reports as perfectly clickable.
func (e *El) AccessibleState() qui.AccessibleState {
	var s qui.AccessibleState
	attrs := e.attrSnapshot()
	if attrs["aria-pressed"] == "true" {
		s |= qui.AXStatePressed
	}
	if attrs["aria-checked"] == "true" {
		s |= qui.AXStateChecked
	}
	if attrs["aria-expanded"] == "true" {
		s |= qui.AXStateExpanded
	}
	if attrs["aria-selected"] == "true" {
		s |= qui.AXStateSelected
	}
	if _, off := attrs["disabled"]; off {
		s |= qui.AXStateDisabled
	}
	return s
}

// AccessibleShortcut exposes `aria-keyshortcuts` so keyboard accelerators
// declared in markup reach the AX tree (qui.Shortcutted).
func (e *El) AccessibleShortcut() string {
	v, _ := e.readAttr("aria-keyshortcuts")
	return strings.TrimSpace(v)
}

// AccessibleHasPopup exposes `aria-haspopup` (qui.PopupOwner): a control
// that opens a menu / dropdown when activated. Any value other than the
// explicit "false" counts, matching ARIA.
func (e *El) AccessibleHasPopup() bool {
	if v, _ := e.readAttr("aria-haspopup"); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v) != "false"
	}
	// A <select> always opens a list; the flag belongs on the element an
	// agent addresses, not only on the backing widget buried inside it.
	return e.tag == "select"
}

func (e *El) textualName() string {
	if len(e.flowKids) > 0 {
		var sb strings.Builder
		for _, k := range e.flowKids {
			if ib, ok := k.(*widgets.InlineBox); ok {
				sb.WriteString(ib.Text())
			}
		}
		return sb.String()
	}
	if e.isTextSeg() {
		return collapseText(e.text)
	}
	return e.text
}

// ControlStyleTarget is the CSS hook for a natively built form control —
// a widgets.Input / widgets.Select / widgets.TextArea constructed in Go
// and hosted in a styled tree (h.Leaf, El.SetHostedWidget). A hosted
// widget implementing it hands back the control that should be styled
// like an <input>'s backing: the hosting element's font, color,
// background, border, radius and padding move onto the control, and its
// :hover / :focus / :focus-visible / :active rules (and :disabled color /
// border) become the control's state styles. The element itself then
// paints no box of its own. Return nil to opt out for this restyle.
//
//	func (fb *FormulaBar) ControlStyleTarget() qui.Widget { return fb.input }
//
//	.formulabar-field { border: 1px solid transparent; padding: 2px 6px; }
//	.formulabar-field:hover { border-color: #747775; }
//	.formulabar-field:focus { border-color: #0b57d0; }
type ControlStyleTarget interface {
	ControlStyleTarget() qui.Widget
}

// applyHostedControlStyle runs the ControlStyleTarget hook for a hosted
// widget (see there).
func (e *El) applyHostedControlStyle(cs *ComputedStyle) {
	host, ok := e.ctl().canvasWidget.(ControlStyleTarget)
	if !ok {
		return
	}
	target := host.ControlStyleTarget()
	if target == nil {
		return
	}
	qui.UpdateStyle(target, func(st *qui.Style) {
		st.Font = fontFrom(cs)
		if cs.HasColor {
			st.Foreground = cs.Color
		}
		if cs.HasBackground {
			st.Background = cs.Background
		}
		if cs.HasSideBorders {
			st.BorderWidths = cs.SideWidths
			st.BorderColors = cs.SideColors
			st.BorderStyle = cs.BorderStyle
			st.BorderSize, st.Border = 0, qui.Color{}
		} else if cs.HasBorder {
			st.BorderSize = cs.BorderWidth
			st.Border = cs.BorderColor
			st.BorderStyle = cs.BorderStyle
		}
		if cs.Radius > 0 {
			st.Radius = cs.Radius
		}
		if !cs.Corners.IsZero() {
			st.Corners = cs.Corners
		}
		st.Padding = cs.Padding
		st.LineHeight = 0
		if cs.LineHeightOwn {
			st.LineHeight = cs.LineHeight
		}
	})
	applyControlColors(target, cs, &e.ctlMut().nativeStates)
	// The chrome now lives on the control; the element is its frame only.
	qui.UpdateStyle(e, func(st *qui.Style) {
		st.Padding = qui.Insets{}
		st.BorderSize = 0
		st.Border = qui.Color{}
		st.BorderWidths = qui.Insets{}
		st.Background = qui.Color{}
		st.Radius = 0
		st.Corners = qui.CornerRadii{}
	})
}

// ConsumesTab lets an element keep Tab / Shift+Tab for its own key handlers
// instead of the window moving focus (qui.TabConsumer): set the
// data-keep-tab attribute on it or an ancestor of the focused control (a
// switcher list that walks with Ctrl+Tab, a cell editor).
func (e *El) ConsumesTab(shift bool) bool {
	_, ok := e.readAttr("data-keep-tab")
	return ok
}

// MarginsCollapseWithChildren implements qui.MarginCollapser: a plain
// block box's top / bottom margin collapses with its first / last child's,
// as in CSS. Anything that establishes a block formatting context does not
// — overflow other than visible (incl. scroll hosts), display: flow-root /
// flex / grid / table parts / list items, and elements backed by a control
// or replaced content.
func (e *El) MarginsCollapseWithChildren() bool {
	cs := e.lastCS
	if cs == nil || (cs.Display != "block" && !e.blockInInline) || cs.newFormattingContext() || cs.ZIndexItem || e.overflowScroll {
		return false
	}
	if e.ctl().backing != nil || e.isImg() || e.tag == "button" || e.isButtonInput() {
		return false
	}
	return true
}

// The hidden details-content slot keeps its preceding summary's bottom
// margin inside the details box; the summary's top margin may collapse.
func (e *El) MarginsCollapseWithLastChild() bool { return e.tag != "details" }

// staticMarker is the zero-size inline atom holding an inline-level
// out-of-flow element's place in a line.
type staticMarker struct{ qui.BaseWidget }

func newStaticMarker() *staticMarker {
	m := &staticMarker{BaseWidget: qui.NewBaseWidget()}
	m.SetSelf(m)
	return m
}

func (m *staticMarker) Measure(qui.Size) qui.Size { return qui.Size{} }
func (m *staticMarker) InlinePlaceholder() bool   { return true }
func (m *staticMarker) Draw(qui.Canvas)           {}
func (m *staticMarker) HitTest(qui.Point) qui.Widget {
	return nil
}

// StaticAnchor is the widget whose origin is this out-of-flow element's
// static position (an inline-level one inside a line), or nil.
func (e *El) StaticAnchor() qui.Widget {
	if e.gen().staticMarker == nil || e.gen().staticMarker.Parent() == nil {
		return nil
	}
	return e.gen().staticMarker
}

// aspectSize applies CSS aspect-ratio to a measured size: an auto height
// follows the width (the declared one, else the width the box is offered —
// a block fills it), an auto width follows a declared height. The ratio
// sizes the content box, or the border box under box-sizing: border-box;
// content taller than the ratio still grows the box (min-height: auto).
func (e *El) aspectSize(cs *ComputedStyle, avail, m qui.Size) qui.Size {
	ins := e.Style().ContentInsets()
	border := cs.BoxSizing == "border-box"
	toContent := func(v float32, horizontal bool) float32 {
		if border {
			return v
		}
		if horizontal {
			return max(v-ins.Horizontal(), 0)
		}
		return max(v-ins.Vertical(), 0)
	}
	fromContent := func(v float32, horizontal bool) float32 {
		if border {
			return v
		}
		if horizontal {
			return v + ins.Horizontal()
		}
		return v + ins.Vertical()
	}
	autoH := !cs.HasHeight && cs.HeightPct == 0
	autoW := !cs.HasWidth && cs.WidthPct == 0
	switch {
	case autoH:
		w := m.W
		if st := e.Style(); st.Width > 0 {
			w = st.Width
		} else if avail.W > 0 && (!autoW || e.Box.Display != qui.FlowInline) {
			w = avail.W
			if mw := e.Style().MaxWidth; mw > 0 && w > mw {
				w = mw
			}
		}
		h := fromContent(toContent(w, true)/cs.AspectRatio, false)
		m.H = max(m.H, h)
	case autoW:
		h := m.H
		if st := e.Style(); st.Height > 0 {
			h = st.Height
		}
		m.W = max(m.W, fromContent(toContent(h, false)*cs.AspectRatio, true))
	}
	return m
}

// InlineMargin is the margin used when this element rides an inline line.
// CSS 2.1: top/bottom margins do not apply to non-replaced inline elements.
func (e *El) InlineMargin() qui.Insets {
	m := e.Style().Margin
	if e.web() && e.lastCS != nil && e.lastCS.Display == "inline" && !e.isImg() && !e.hasNaturalSize() {
		m.Top, m.Bottom = 0, 0
	}
	return m
}

func textBackgroundClip(cs *ComputedStyle) bool {
	return cs.raw["background-clip"] == "text" || cs.raw["-webkit-background-clip"] == "text"
}

// Leading whitespace is excluded; punctuation adjoining the first letter
// belongs to ::first-letter as in CSS Pseudo-Elements.
func firstLetterEnd(text string) int {
	end, letter := 0, false
	for i, r := range text {
		if unicode.IsSpace(r) && !letter {
			continue
		}
		if letter && !unicode.IsPunct(r) {
			break
		}
		end = i + utf8.RuneLen(r)
		if !unicode.IsPunct(r) {
			letter = true
		}
	}
	return end
}

func (e *El) rootScrollbarGutter() float32 {
	if e.engine == nil || !e.engine.opts.DocumentRoot || e != e.engine.root || e.lastCS == nil {
		return 0
	}
	if !strings.Contains(e.lastCS.raw["scrollbar-gutter"], "stable") || e.lastCS.raw["overflow"] == "clip" {
		return 0
	}
	g := e.engine.opts.ClassicScrollbarWidth
	if strings.Contains(e.lastCS.raw["scrollbar-gutter"], "both-edges") {
		g *= 2
	}
	return g
}

// inlinePseudoAnchor retains an absolutely positioned generated box at its
// static inline position without consuming the text's advance width.
type inlinePseudoAnchor struct {
	widgets.Box
	child  *El
	size   qui.Size
	margin float32
}

func (a *inlinePseudoAnchor) Measure(qui.Size) qui.Size { return qui.Size{} }
func (a *inlinePseudoAnchor) Layout(r qui.Rect) {
	a.BaseWidget.Layout(r)
	a.child.Layout(qui.Rect{X: r.X + a.margin, Y: r.Y - a.size.H, W: a.size.W, H: a.size.H})
}
func (a *inlinePseudoAnchor) PaintBounds() qui.Rect { return qui.PaintBoundsOf(a.child) }

// applyPlaceholderStyle gives a text control's placeholder its
// ::placeholder color and opacity, at rest and focused (GitHub's sign-up
// field hides it with `::placeholder { opacity: 0 }` until `:focus`, a
// floating label standing in for it). No rule leaves the control's own.
func (e *El) applyPlaceholderStyle(cs *ComputedStyle) {
	var rest, focus **qui.Color
	switch c := e.ctl().backing.(type) {
	case *widgets.Input:
		rest, focus = &c.PlaceholderColor, &c.PlaceholderFocusColor
	case *widgets.TextArea:
		rest, focus = &c.PlaceholderColor, &c.PlaceholderFocusColor
	default:
		return
	}
	*rest, *focus = nil, nil
	if e.engine == nil || e.engine.sheet == nil || e.node == nil {
		return
	}
	ink := func(st selectorState) *qui.Color {
		m := pseudoDeclsState(e.node, e.engine.sheet, "placeholder", st)
		if m == nil {
			return nil
		}
		_, hasColor := m["color"]
		_, hasOpacity := m["opacity"]
		if !hasColor && !hasOpacity {
			return nil
		}
		pcs := interpret(e.node, m, cs, e.engine.sheet.FontFamilies)
		c := qui.Color{R: 0.46, G: 0.46, B: 0.46, A: 1} // Chrome's darkgray-ish #757575
		if hasColor {
			c = pcs.Color
		}
		if pcs.HasOpacity {
			c.A *= pcs.Opacity
		}
		return &c
	}
	*rest = ink(selectorState{})
	*focus = ink(selectorState{focus: true, focusVisible: true})
	if *focus == nil {
		*focus = *rest
	}
}

// restoreNativeDecorations resets the backing control's box decorations
// to what it had before CSS (see nativeDeco), recording that on first use.
func (e *El) restoreNativeDecorations() {
	if e.ctl().nativeFor != e.ctl().backing || e.ctl().nativeDeco == nil {
		snap := *e.ctl().backing.Style()
		e.ctlMut().nativeDeco, e.ctlMut().nativeFor = &snap, e.ctl().backing
		return
	}
	n := e.ctl().nativeDeco
	qui.UpdateStyle(e.ctl().backing, func(st *qui.Style) {
		st.Background = n.Background
		st.Border, st.BorderSize, st.BorderStyle = n.Border, n.BorderSize, n.BorderStyle
		st.BorderWidths, st.BorderColors = n.BorderWidths, n.BorderColors
		st.Radius, st.Corners = n.Radius, n.Corners
	})
}

func isElWidget(w qui.Widget) bool {
	_, ok := w.(*El)
	return ok
}

// applyOutline installs the element's outline painter on its box: a ring
// outline-offset outside the border box, outline-width wide, in the
// outline's style, following the corner radius when the offset is not
// negative (css-ui-4 §3). It paints in the box's effect group, so a
// transform, opacity or clip-path applies to it as to the rest of the box.
func (e *El) applyOutline(cs *ComputedStyle) {
	if !cs.HasOutline || cs.OutlineWidth <= 0 {
		e.Box.Outline, e.Box.OutlineExtent = nil, 0
		return
	}
	w, off, color, style := cs.OutlineWidth, cs.OutlineOffset, cs.OutlineColor, cs.OutlineStyle
	e.Box.OutlineExtent = max(0, w+off)
	e.Box.Outline = func(canvas qui.Canvas, b qui.Rect) {
		st := e.Style()
		paintOutlineRing(canvas, b, w, off, st.Corners.Resolved(st.Radius), color, style)
	}
}

// paintOutlineRing paints an outline ring around border box b. Each
// corner with a radius is rounded by that radius grown by the distance
// from the border edge; a square corner stays square (Chrome).
func paintOutlineRing(canvas qui.Canvas, b qui.Rect, w, off float32, radii qui.CornerRadii, color qui.Color, style string) {
	grow := func(r qui.Rect, d float32) qui.Rect {
		return qui.Rect{X: r.X - d, Y: r.Y - d, W: max(0, r.W+2*d), H: max(0, r.H+2*d)}
	}
	cr := func(r, d float32) float32 {
		if r <= 0 {
			return 0
		}
		return max(0, r+d)
	}
	ring := func(in, out float32) {
		outer, inner := grow(b, out), grow(b, in)
		p := qui.NewPath()
		if !radii.IsZero() && off >= 0 {
			p.AddRRectCorners(outer, cr(radii.TL, out), cr(radii.TR, out), cr(radii.BR, out), cr(radii.BL, out))
			p.AddRRectCorners(inner, cr(radii.TL, in), cr(radii.TR, in), cr(radii.BR, in), cr(radii.BL, in))
		} else {
			p.AddRect(outer)
			p.AddRect(inner)
		}
		canvas.DrawShape(qui.ShapePath{Path: p}, qui.Paint{Style: qui.PaintFill, Color: color, AntiAlias: true, FillRule: qui.FillEvenOdd})
	}
	switch style {
	case "double":
		third := w / 3
		ring(off, off+third)
		ring(off+w-third, off+w)
	case "dashed", "dotted":
		// Dashes along each side of the ring (square corners).
		r := grow(b, off+w)
		dash, gap := w*3, w*2
		if style == "dotted" {
			dash, gap = w, w
		}
		dash = max(dash, 1)
		for x := r.X; x < r.X+r.W; x += dash + gap {
			seg := min(dash, r.X+r.W-x)
			canvas.FillRect(qui.Rect{X: x, Y: r.Y, W: seg, H: w}, color)
			canvas.FillRect(qui.Rect{X: x, Y: r.Y + r.H - w, W: seg, H: w}, color)
		}
		for y := r.Y + w; y < r.Y+r.H-w; y += dash + gap {
			seg := min(dash, r.Y+r.H-w-y)
			canvas.FillRect(qui.Rect{X: r.X, Y: y, W: w, H: seg}, color)
			canvas.FillRect(qui.Rect{X: r.X + r.W - w, Y: y, W: w, H: seg}, color)
		}
	default: // solid, auto, groove, ridge, inset, outset
		ring(off, off+w)
	}
}

// hasVisibleDescendant reports whether an element below e computes
// visibility: visible (the value inherits, so under a hidden e only a
// descendant that declares it does) and generates a box. A walk of the
// subtree: the paint it stands in for walks it too.
func (e *El) hasVisibleDescendant() bool {
	for _, k := range e.elementKids {
		d, ok := k.(*El)
		if !ok || d.displayNone {
			continue
		}
		if cs := d.lastCS; cs != nil && cs.Visibility == "" {
			return true
		}
		if d.hasVisibleDescendant() {
			return true
		}
	}
	return false
}

// HasVisibleDescendants reports a hidden element that still has to draw a
// visible descendant (widgets.boxChildHidden).
func (e *El) HasVisibleDescendants() bool { return e.visibleDesc }

// startingStyle is the element's starting style (css-transitions-2 §3.1):
// its style with the @starting-style rules applied, or nil when the sheet
// has none or the element has no transitions to run from it.
func (e *El) startingStyle(cs *ComputedStyle) *ComputedStyle {
	if e.engine == nil || e.engine.sheet == nil || !e.engine.sheet.HasStarting || e.node == nil || len(cs.transitions()) == 0 {
		return nil
	}
	sheet := e.engine.sheet
	var parent *ComputedStyle
	if p := e.inheritParent(); p != nil {
		parent = p.lastCS
	}
	return interpret(e.node, mergedDecls(e.node, sheet, selectorState{starting: true}), parent, sheet.FontFamilies)
}

// transformProps are the properties that move an element's painting
// without changing its layout box.
var transformProps = [...]string{"transform", "translate", "rotate", "scale", "transform-origin", "perspective", "perspective-origin", "offset-path", "offset-distance"}

// transformChanged reports a change to what transforms the element.
func transformChanged(a, b *ComputedStyle) bool {
	for _, p := range transformProps {
		if a.raw[p] != b.raw[p] {
			return true
		}
	}
	return false
}

// DamageLabel names the element in QUI_DEBUG_DAMAGE output: tag.class#id.
func (e *El) DamageLabel() string {
	s := e.tag
	if c := e.attrs["class"]; c != "" {
		if len(c) > 40 {
			c = c[:40]
		}
		s += "." + strings.ReplaceAll(strings.TrimSpace(c), " ", ".")
	}
	if id := e.attrs["id"]; id != "" {
		s += "#" + id
	}
	return s
}

// keepFocusAcross is called before ib's children are detached to be laid
// out again — a restyle rebuilding an inline run re-adds the same
// controls. Detaching drops the window's keyboard focus from a control in
// the run (the <input> a script just focused: GitHub's branch filter took
// no keys until clicked); hand it back once the run is rebuilt, unless
// something else took the focus meanwhile.
func keepFocusAcross(ib qui.Widget) {
	win := widgetWindowOf(ib)
	if win == nil {
		return
	}
	f := win.Focused()
	if f == nil {
		return
	}
	inside := false
	for w := f; w != nil; w = w.Parent() {
		if w == ib {
			inside = true
			break
		}
	}
	if !inside {
		return
	}
	win.PostJob(func() {
		if win.Focused() == nil {
			win.SetFocus(f) // refused if f did not come back
		}
	})
}

func widgetWindowOf(w qui.Widget) *qui.Window {
	if ww, ok := w.(interface{ Window() *qui.Window }); ok {
		return ww.Window()
	}
	return nil
}

// StackChildren is ChildList in document order for CSS stacking (Appendix
// E paints positioned descendants of one z-index in tree order). When the
// children were regrouped into inline runs, out-of-flow ones were moved to
// the end and left a staticMarker at their place: each goes back where its
// marker stands, so an absolute box earlier in the document still paints
// under a later sibling's positioned descendants.
func (e *El) StackChildren() []qui.Widget {
	kids := e.ChildList()
	var owner map[*staticMarker]qui.Widget
	for _, k := range kids {
		if _, ok := k.(*staticMarker); ok {
			owner = map[*staticMarker]qui.Widget{}
			break
		}
	}
	if owner == nil {
		return kids
	}
	for _, rk := range e.renderKids() {
		if ke, ok := rk.(*El); ok && ke.genp != nil && ke.genp.staticMarker != nil {
			owner[ke.genp.staticMarker] = ke
		}
	}
	placed := map[qui.Widget]bool{}
	out := make([]qui.Widget, 0, len(kids))
	for _, k := range kids {
		if m, ok := k.(*staticMarker); ok {
			if w := owner[m]; w != nil {
				out = append(out, w)
				placed[w] = true
			}
			continue
		}
		if !placed[k] {
			out = append(out, k)
		}
	}
	return out
}
