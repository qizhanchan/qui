package htmlcss

// The rarely-set fields of El, in side structs an element allocates on
// its first write to one of them.
//
// A page's elements are mostly inline spans and text nodes that have no
// handlers, are no form control, show no image, host no shadow tree, have
// no generated content and do not scroll. Inline in El these fields were
// 1.75 KB of every element (El was 3712 bytes: a 4 KB allocation); on
// react.dev's tutorial under 1% of 17,000 elements set any of a group.
//
// Reading: e.ev().onClick — the accessor returns the element's struct, or
// a shared all-zero one. Writing: e.evMut().onClick = fn — it allocates.
// NEVER write through the read accessor (it would write the shared zero
// value, for every element at once; TestMain checks that it stayed zero),
// and do not reset a field through the write accessor without looking
// first, or every element allocates the struct to hold a zero:
//
//	if e.gen().pbText != "" {
//		e.genMut().pbText = ""
//	}
//
// or, for several fields, `if g := e.genp; g != nil { g.a, g.b = … }`.

import (
	"image"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/svg"
	"github.com/qizhanchan/qui/widgets"
)

type elEv struct {
	// earlyPress is a press this element's pointerdown listener already
	// heard ahead of its bubble phase (bubblePressFromControl), so the real
	// bubble, if the control lets it through, doesn't fire it twice.
	earlyPress qui.MouseEvent
	// earlyEvent is a key or wheel event this element's listener already
	// heard ahead of its bubble phase (bubbleFromControl), for the same
	// reason as earlyPress.
	earlyEvent qui.Event
	// spaceArmed: Space went down on this push button; its keyup presses.
	spaceArmed bool
	onStyle    func(cs *ComputedStyle)
	userData   map[string]any
	// onLayout runs after every layout of the element (SetOnLayout).
	onLayout func(*El)
	// Drag & drop reorder: an El marked draggable becomes the drag source
	// (identified by dragKey); an El with an onDrop handler becomes a drop
	// target and receives the dragged source's key.
	draggable   bool
	dragKey     string
	dragHandle  bool     // this element is a handle; its drag ghost applies to its parent row
	dragAxis    DragAxis // which axis the ghost follows + which midpoint decides `after`
	onDrop      func(sourceKey string)
	onDragOver  func(sourceKey string, after bool) // drag hovering; after = cursor past this element's midpoint (axis per dragAxis)
	onDragEnd   func()                             // this element's own drag finished
	onDragMove  func(x, y float32)                 // this element's own drag moved (window coordinates)
	onDragEndAt func(DragEnd)                      // same, with where it ended and whether a target took it
	// Live drag feedback: while this element is the drag source it follows
	// the cursor via a PAINT-ONLY VisualTransform (not PosOffset) so the source's
	// hit-test bounds stay put — otherwise the dragged row's hit area would
	// track the cursor and the drag-over target would always resolve to the
	// source itself. We deliberately DON'T dim via Style().Opacity: opacity
	// wraps the paint in a SaveLayer sized to the row's ORIGINAL bounds, and
	// the transform then translates content out of that layer → the row gets
	// clipped ("horizontally erased") as it moves. VisualTransform stays
	// separate from authored CSS Transform state.
	dragging  bool
	dragStart qui.Point
	// dragLift counts in-flight drags happening INSIDE this element. A
	// container paints its children in z-order, so raising only the dragged
	// element lifts it above its own siblings — but not above a later
	// sibling of its WRAPPER. Any element between the ghost and the root
	// therefore rides the lift too, which is what keeps a row wrapped in a
	// "row + drop indicators" box from sliding under the next wrapper.
	dragLift             int
	savedVisualTransform *widgets.BoxTransform
	onClick              func()
	// stopClicks makes the element a click-propagation barrier: click,
	// double-click and context-menu events that reach it go no further
	// up (the DOM's stopPropagation, declared). See click_propagation.go.
	stopClicks bool
	// hearsNested marks a click handler meant to hear its descendants'
	// clicks too (a pane focusing on any click inside): AuditClickNesting
	// doesn't report pairs with it as the outer element.
	hearsNested bool
	// clickSite is where the click handlers were installed (file:line),
	// recorded only while QUI_DEBUG_CLICKS is on — for AuditClickNesting.
	clickSite string
	// onClickMods is the modifier-aware form of onClick, for elements whose
	// click means something different with Shift / Cmd held — a
	// multi-selectable list row being the canonical case. Both fire when
	// both are set.
	onClickMods   func(mods qui.Modifiers)
	onContextMenu func(x, y float32)
	onInput       func(string)            // input / textarea
	onSubmit      func(string)            // input Enter
	onCommit      func(string)            // input Enter / blur-after-edit
	onToggle      func(bool)              // checkbox / radio
	onSelect      func(int, string)       // select
	onFormSubmit  func(map[string]string) // <form> submit (name → value)
	// --- DOM-shaped extras -------------------------------------------
	//
	// These mirror the browser events an app reaches for once the basics
	// (click / input / submit) are wired: pointer transitions, the
	// double-click gesture, wheel, keyboard, and focus changes.
	onMouseEnter  func()
	onMouseLeave  func()
	onDoubleClick func()
	// onWheel receives the scroll deltas in pixels (MouseEvent.WheelPixels); returning true consumes the event
	// so an enclosing ScrollView does NOT also scroll (the effect of calling
	// preventDefault on a DOM wheel handler).
	onWheel func(dx, dy float32) bool
	// onPinch receives a pinch-zoom step (trackpad pinch, or ⌘/Ctrl+wheel
	// which the window turns into one): zoom *= 1+dScale around (x, y).
	onPinch func(dScale, x, y float32) bool
	// onKeyDown / onKeyUp receive the raw key event; returning true consumes
	// it. Keys reach an element two ways: it holds focus itself (declaring a
	// handler makes it focusable — see El.Focusable), or the event bubbles up
	// from a focused descendant, which is how container-level shortcuts work.
	onKeyDown func(qui.KeyEvent) bool
	onKeyUp   func(qui.KeyEvent) bool
	onFocus   func()
	onBlur    func()
	// Pointer / positional click / file drop / paste handlers (events.go).
	onPointerDown   func(PointerEvent) bool
	onPointerMove   func(PointerEvent) bool
	onPointerUp     func(PointerEvent) bool
	onClickEvent    func(PointerEvent)
	onFileDrop      func(paths []string)
	fileDropRelease func()
	onPaste         func(text string) bool
	// autofocused latches the one-shot `autofocus` attribute: the first
	// layout with a window posts the focus move, later layouts don't.
	autofocused bool
	// lastClickAt times the previous left release for double-click
	// synthesis (root reports no click count).
	lastClickAt time.Time
	lastClickX  float32
	lastClickY  float32
}

var zeroEv elEv

func (e *El) ev() *elEv {
	if e.evp != nil {
		return e.evp
	}
	return &zeroEv
}

func (e *El) evMut() *elEv {
	if e.evp == nil {
		e.evp = new(elEv)
	}
	return e.evp
}

type elCtl struct {
	// <canvas> leaf: a replaced element whose pixels come from user code.
	// canvasDraw is a paint callback (wrapped in a canvasLeaf); canvasUser
	// is an arbitrary widget the caller plugs in for events/animation.
	// canvasWidget is the effective backing actually attached (one of the
	// two, or a light placeholder when neither is wired).
	canvasDraw   func(cv qui.Canvas, bounds qui.Rect)
	canvasUser   qui.Widget
	canvasWidget qui.Widget
	// hostsWidget: any element hosting a widget like a canvas
	// (SetHostedWidget); onStyle runs after each restyle (SetOnStyle).
	hostsWidget bool
	// Control backing: leaf form tags (input / textarea / checkbox via
	// <input type=checkbox> / select) render through a real editing widget
	// held here, styled via the shared applyCommon. Non-control elements
	// leave backing nil and use the box/text path.
	backing qui.Widget
	// nativeStates snapshots the backing control's own state styles (the
	// UA focus ring, disabled look) as built, before any CSS touched them,
	// so each restyle re-derives :hover / :focus / :active chrome from the
	// native look rather than from whatever the previous restyle left.
	nativeStates *qui.StateStyle
	// <select> option model. selectItems is what the dropdown DISPLAYS;
	// selectValues is what the form SUBMITS, parallel to it (an option's
	// `value` attribute, falling back to its text — the HTML rule).
	// selectDisabled marks `<option disabled>` rows plus the inert heading
	// rows synthesized for `<optgroup label=…>`. defaultSelectedIdx
	// remembers the `selected` option so a form reset can restore it.
	// selectedSet: the selection was chosen (a `selected` option, or
	// SetSelectedIndex) — until then the first enabled option is current,
	// as in a browser.
	selectItems        []string
	selectValues       []string
	selectDisabled     []bool
	selectItemColors   []qui.Color
	defaultSelectedIdx int
	checked            bool
	checkedDirty       bool // checkedness set by the user or a script: the attribute no longer drives it
	ceUndefined        bool // an un-upgraded custom element (custom element state "undefined"): not :defined
	selectedIdx        int
	selectedSet        bool
	// Autocomplete state for `<input list=…>` (see datalist.go).
	suggestions     []string
	suggestMatches  []string
	suggestIdx      int
	suggestPopup    *widgets.Popup
	suggestOff      float32 // the popup's scroll offset, kept across rebuilds
	suggestApplying bool
	radioGrp        *widgets.RadioGroup // set for <input type=radio>, keyed by name
	// nativeDeco snapshots the backing control's own box decorations
	// before any CSS reached it (nativeFor is the backing it describes):
	// a restyle starts from them, so a border or background a rule no
	// longer sets goes back to the native chrome instead of lingering.
	nativeDeco *qui.Style
	nativeFor  qui.Widget
	// fileValue holds the absolute path chosen through the native file
	// dialog for <input type=file> (empty = nothing picked yet). The
	// element renders as a push button whose label is the base filename.
	fileValue  string
	colorValue string // current <input type=color> value, e.g. "#3366ff"
}

// No option is selected until one is: -1, as newEl used to set.
var zeroCtl = elCtl{selectedIdx: -1, defaultSelectedIdx: -1}

func (e *El) ctl() *elCtl {
	if e.ctlp != nil {
		return e.ctlp
	}
	return &zeroCtl
}

func (e *El) ctlMut() *elCtl {
	if e.ctlp == nil {
		e.ctlp = &elCtl{selectedIdx: -1, defaultSelectedIdx: -1}
	}
	return e.ctlp
}

type elMedia struct {
	// inlineSVG is an inline <svg> element's drawing (inlinesvg.go).
	inlineSVG                      *svg.Document
	inlineStyledMarkup             string
	inlineSVGMarkup                string
	inlineSVGFill, inlineSVGStroke svg.Paint
	// img leaf: raster/svg loaded from the src attribute (static path), or
	// the in-memory bitmap given to SetImage (imgData, which wins over src).
	// h.Icon's VectorSource path uses iconSrc below instead.
	imgWidget      qui.Widget
	imageComplete  bool
	imageResultSrc string
	imageResultSet bool
	imageEvent     func(bool)
	imgLazyStarted bool
	imgSrc         string
	imgData        image.Image
	// Icon leaf: an element carrying a vector source renders it as an
	// svgImage child sized from CSS width/height and tinted with the
	// computed text color. Composes with element children via nesting
	// (an icon <span> next to a text <span> inside a button).
	iconSrc qui.VectorSource
	// iconUntinted keeps iconSrc's own colours (SetIconUntinted).
	iconUntinted bool
	iconImg      *svgImage
	// Background-image: url() bitmap, cached by source URL (applyBackgroundImage).
	bgImg        image.Image
	bgImgSrc     string
	bgImgNatural qui.Size
	bgImgRatio   float32
	bgImgs       map[string]*bgImage // loaded background-image layers by URL
	// mask-image: each layer's url() source and the URL it was loaded
	// from, by layer (applyMasking).
	maskSrcs    []maskSource
	maskSrcURLs []string
}

var zeroMedia elMedia

func (e *El) media() *elMedia {
	if e.mediap != nil {
		return e.mediap
	}
	return &zeroMedia
}

func (e *El) mediaMut() *elMedia {
	if e.mediap == nil {
		e.mediap = new(elMedia)
	}
	return e.mediap
}

type elSdom struct {
	shadowRoot        *El
	shadowHost        *El
	shadowMode        string
	shadowCSS         string
	assignedSlot      *El
	assigned          []*El
	shadowSlots       []*El
	shadowCSSOverride bool
}

var zeroSdom elSdom

func (e *El) sdom() *elSdom {
	if e.sdomp != nil {
		return e.sdomp
	}
	return &zeroSdom
}

func (e *El) sdomMut() *elSdom {
	if e.sdomp == nil {
		e.sdomp = new(elSdom)
	}
	return e.sdomp
}

type elGen struct {
	// staticMarker is a zero-size atom an inline-level absolutely
	// positioned element leaves in its parent's inline run: its laid-out
	// origin is the element's static position (StaticAnchor).
	staticMarker *staticMarker
	inlinePseudo *inlinePseudoAnchor
	// List item marker (li inside ul/ol): when non-empty the element lays
	// out in normal flow in web mode, or in liContent for legacy layouts.
	marker  string
	listTag string // parent list tag ("ol"/"ul") when this El is a marked <li>
	// Bullet markers (disc/circle/square) draw as geometry via markerShape;
	// numeric markers ("1.") are real text and use markerLabel. Exactly one
	// is non-nil at a time — see listmarker.go for why bullets can't be text.
	markerLabel *widgets.Label
	markerShape *listMarkerWidget
	liContent   *widgets.Box
	liMarker    *widgets.Box // zero-width host hanging the marker outside (outsideMarkerLayout)
	// markerOwnColor: a ::marker rule sets the marker's color, so the
	// li's interactive text color must not override it.
	markerOwnColor bool
	// counterCS is the style being applied while counters are evaluated
	// for this element (counters.go); nil otherwise.
	counterCS *ComputedStyle
	// ::before / ::after generated content (text + computed style), resolved
	// each restyle from the stylesheet's pseudo-element rules.
	pbText, paText string
	pbCS, paCS     *ComputedStyle
	pseudoRules    bool
	// pseudoBefore / pseudoAfter are ::before / ::after as boxes of their
	// own, used when the element has element children (generated content
	// then sits beside them instead of folding into a text leaf).
	pseudoBefore, pseudoAfter *El
	pseudoKids                bool
}

var zeroGen elGen

func (e *El) gen() *elGen {
	if e.genp != nil {
		return e.genp
	}
	return &zeroGen
}

func (e *El) genMut() *elGen {
	if e.genp == nil {
		e.genp = new(elGen)
	}
	return e.genp
}

type elScr struct {
	// Overflow scroll (CSS overflow:auto/scroll): the element hosts a
	// ScrollView whose inner box carries the real layout + children, while
	// the element itself keeps its box decorations + fixed/max height.
	scrollView   *widgets.ScrollView
	smoothScroll *smoothScroll
	// applyingScroll marks a script / smooth scroll in progress (no snap
	// settle); lastUserScroll and snapPending drive the settle.
	applyingScroll bool
	snapPending    bool
	lastUserScroll time.Time
	// bgScroller is the scroller a fixed / local background repaints with.
	bgScroller  *widgets.ScrollView
	scrollInner *widgets.Box
	lastScrollW float32
}

var zeroScr elScr

func (e *El) scr() *elScr {
	if e.scrp != nil {
		return e.scrp
	}
	return &zeroScr
}

func (e *El) scrMut() *elScr {
	if e.scrp == nil {
		e.scrp = new(elScr)
	}
	return e.scrp
}

type elLay struct {
	// stateDependents: the elements whose ancestor-state styling the
	// interactive state of this element drives (StyleEngine.addStateDep).
	stateDependents map[*El]bool
	// mergeLead / mergedText / mergedAway: a text segment heading (or
	// merged into) a run of adjacent text outside an inline run
	// (renderableKids).
	mergeLead  bool
	mergedText string
	mergedAway bool
	// domText is a text-leaf's source text when it differs from the
	// collapsed text it renders (ScriptDOM: scripts see the source).
	domText    string
	domTextSet bool
	// managedAttrs are the keys last supplied by a declarative caller via
	// SetManagedAttrs, so a re-render can remove the ones that went away.
	managedAttrs []string
	// captionRowOffset (table El only): grid rows the <caption> pushes data
	// cells down by (1 for a top caption, 0 otherwise). Subtracted when a
	// cell reports its data-relative row for clipboard reconstruction.
	captionRowOffset int
	// cellBaseline: a table cell with vertical-align: baseline (or a value
	// that acts as baseline in a cell); its table shifts its content onto
	// the row's baseline.
	cellBaseline bool
	// Table geometry (table El only), set by buildTable: column count, data
	// row count, and whether border-collapse:collapse is in effect. Cells read
	// these off their enclosing table to place collapsed single-line borders.
	tableCols      int
	tableDataRows  int
	borderCollapse bool
	// stateTriggers are the specific elements whose interactive state
	// (hover / focus-within / press) activates this element's ancestor-state
	// styling — `.row:hover .del` → the .row, `.a:hover ~ .b` → the .a.
	// Scoping to the elements the selector names — instead of "any hovered
	// ancestor" — keeps a shared container (`.list`, the window root) that
	// carries no `:hover` from revealing every sibling at once. Rebuilt each
	// restyle by linkAncestorState.
	stateTriggers []stateTrigger
	// ancestorVariants caches the computed style for each combination of
	// currently-active triggers (keyed by triggerMask), so hovering trigger A
	// applies exactly the rules A activates — not the union of every
	// ancestor-state rule. Lazily filled at draw time (one cascade per
	// distinct combination, usually one); reset each restyle.
	ancestorVariants map[uint32]*ancestorVariant
	// stateLayout: an ancestor-state variant changes how this element lays
	// out (`.item:hover > a ~ .submenu { display: flex }`), which no paint
	// swap can show. Its triggers' state boundaries then restyle it, and
	// the restyle applies the variant of the active triggers (stateBase
	// keeps the resting style the variant replaced, nil when none did).
	stateLayout bool
	stateBase   *ComputedStyle
	// gridGeom: a grid container's last laid-out lines (gridng.go).
	gridGeom *gridGeom
	// baseItems: the items a flex or grid container's first / last
	// baselines come from after its last layout (css-flexbox-1 §8.5,
	// css-grid-2 §11.8; flexng.go, gridng.go).
	baseItems [2]qui.Widget
	// baseItemLast: read that item's last baseline (not its first).
	baseItemLast [2]bool
}

var zeroLay elLay

func (e *El) lay() *elLay {
	if e.layp != nil {
		return e.layp
	}
	return &zeroLay
}

func (e *El) layMut() *elLay {
	if e.layp == nil {
		e.layp = new(elLay)
	}
	return e.layp
}
