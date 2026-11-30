package htmlcss

import (
	"fmt"
	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
	"weak"
)

// StyleEngine holds a parsed stylesheet and drives on-demand restyling of
// a live *El tree. It is the bridge that lets the reactive layer
// (reactive/html) run "web-like React" over the html-css engine: reactive
// mutates the El tree (class / attr / text / children); the engine
// recomputes CSS and re-applies it in place.
//
// Threading: qui runs on a single UI goroutine, so restyle scheduling uses
// the window's main-thread job queue (like reactive's signal binding).
//
// Restyle is SUBTREE-SCOPED: each mutation records its element and how
// far it can reach, and the coalesced flush recomputes only those scopes.
// A node's match depends only on itself, its ancestors and its PRECEDING
// siblings, so a change to X can affect X, X's descendants (descendant /
// child combinators + inheritance) and — only through "X + Y" / "X ~ Y" —
// its following siblings. Hence:
//
//   - an attribute / text / state change restyles X's own subtree, or X's
//     parent's when a structural rule (sibling combinator, :first-child,
//     :nth-*, :empty …) concerns X or its parent — "concerns" is keyed by
//     the classes / ids / tags those rules name, so one :first-child rule
//     for a tab strip does not widen every list's restyle;
//   - a children-list change styles only the children never styled under
//     that parent (removals and reorders change nothing), or the parent's
//     subtree when a structural rule concerns the parent or a child. Either
//     way the parent's inline-flow arrangement is rebuilt (reflow) without
//     recomputing its style;
//   - a stylesheet containing :has() promotes a dirty element to its
//     top-level root, because a descendant mutation can change any ancestor.
type StyleEngine struct {
	// applyOf / applyKidPol: the element restyleWalk is applying and the
	// policy of the walk below it (keptKidStyle)
	applyOf     *El
	applyKidPol *invPolicy
	// varRebased, during a scoped flush: the computed styles whose children
	// see only custom property changes (var_invalidation.go);
	// varChangeMemo shares their rule tables by changed names.
	varRebased map[*ComputedStyle]*varChange
	// selIdx: what attribute mutations ask of the selectors (selIndex).
	selIdx *selIndex
	// rebaseMemo: what rebaseVars made of a style this flush.
	rebaseMemo map[rebaseKey]*ComputedStyle
	// share: the computed styles of the current pass by parent style and
	// declarations (style_share.go); renewed with memo.
	share         *styleShare
	varChangeMemo map[string]*varChange
	propEqMemo    map[[2]*propTable]bool // propTablesEqualMemo, per pass and flush
	// inlineFlush: schedule is flushing inline (no window, or a headless
	// one); inlineAgain: something was dirtied meanwhile.
	inlineFlush, inlineAgain bool
	// stateSelBuf is linkAncestorState's scratch list of state selectors.
	stateSelBuf []stateSel
	// web is this document's web-compatibility mode (Chrome semantics:
	// CSS initial values, web metrics, blockified unknown tags…), fixed
	// when the engine is created from SetWebCompat's default (RFC 0006
	// §4 rule 6: per document, not per process).
	web                bool
	containerRestyling bool
	customEqual        map[customPropPair]bool
	// lazyImages: script-enabled loading=lazy images awaiting a nearby
	// viewport — weakly: one a script removed before it loaded must not
	// stay, with the page around it, for waiting here.
	lazyImages map[weak.Pointer[El]]struct{}
	animEvents AnimationEventHandler // CSS animation / transition events (anim.go)
	formReset  func(form *El) bool   // asked before a form reset; false cancels (el.go)
	// linkHandler, when set, decides what a link click does (events.go).
	linkHandler LinkHandler
	// tooltipStyled: the stylesheet set the window's tooltip colors.
	tooltipStyled bool

	distributionDirty bool
	// distributionChanged: some slot's assigned nodes changed since
	// prepareShadowTrees last looked (distributeSlots may run earlier, for
	// assignedSlot / assignedNodes).
	distributionChanged bool
	// shadowDirtyHosts are the hosts whose shadow tree changed (slot
	// distribution, style sheet) since the last style pass.
	shadowDirtyHosts map[*El]bool
	slotChange       func(*El)
	allowDeclarative bool
	shadowRoots      []*El
	shadowSheetDirty bool
	// shadowDocOnly: the combined sheet is dirty only because the document's
	// sheet parts changed, already invalidated rule by rule (SetCSSSheets).
	shadowDocOnly bool
	sheet         *Stylesheet
	// scriptProps are CSS.registerProperty() registrations, which outlive
	// stylesheet changes and win over @property (applyScriptProperties).
	scriptProps map[string]PropertyDef
	// scoped is set while flush restyles dirty scopes (vs. a full Restyle).
	scoped    bool
	viewportW float32 // @media evaluation width (0 = default), kept for SetCSS
	viewportH float32
	cssSrc    string // the stylesheet source, kept for SetViewport
	// Sheet parts (sheet_parts.go): set by SetCSSSheets, cleared by SetCSS.
	partsMode  bool
	partTexts  []string
	partSheets []*Stylesheet
	partCache  sheetPartCache
	partMerged *Stylesheet // the document's merged parts (eng.sheet without shadow trees)
	// The document sheet and the shadow trees' sheets as parsed for the
	// combined sheet (prepareShadowTrees): the document's own source when
	// not in parts mode, and each shadow tree's <style> text.
	docParse     *Stylesheet
	docParseSrc  string
	docParseVP   viewportSize
	shadowParses map[string]*Stylesheet
	shadowParsVP viewportSize
	cssJoined    bool         // cssSrc holds the joined part texts
	opts         Options      // BaseDir (img resolution) + Window (select backing)
	root         *El          // main-tree root (holds the window for invalidation)
	roots        map[*El]bool // every top-level element: main root + portal/dialog roots
	// scriptRoots are the roots of a script DOM, held weakly: there every
	// element a script creates starts as one, and an element it never
	// inserts — a scratch <div> to parse markup into — would live as long
	// as the page for being listed.
	scriptRoots map[weak.Pointer[El]]struct{}
	// detached: the subtrees removed since the last flush (script DOM;
	// detach_release.go).
	detached []*El
	// unfolded lists, during a buildFlow, the elements it stopped folding
	// (El.unfold); see buildFlow.
	unfolded       []*El
	releasePending bool            // a release is posted
	releasePost    func(fn func()) // tests: posts the release
	// pendingLoads: resource requests still in flight (document_status.go).
	pendingLoads map[*pendingRequest]struct{}
	// ownerWin is the window the engine's tree lives in, readable from any
	// goroutine: the document-status provider runs on every window's UI
	// goroutine and must not touch another window's engine (a page thread's).
	ownerWin atomic.Pointer[qui.Window]
	dirty    map[*El]dirtyKind // elements mutated since the last flush
	// reflow holds elements whose own style stands but whose arranged
	// children (inline flow runs) must be rebuilt: their children list
	// changed, or an inline child folded into their runs did.
	reflow  map[*El]bool
	pending bool
	// detachedPost schedules a coalesced flush while the root is in no
	// window (SetDetachedScheduler).
	detachedPost func(fn func())
	// hasChangeKnown: the attribute change being marked was checked against
	// :has() arguments with its old and new values (markAttributeDirty).
	hasChangeKnown bool
	// inHasAnchors guards markHasAnchors against marking anchors of anchors.
	inHasAnchors bool
	// hasMarkedFor is an element whose next markDirtyKind skips the :has()
	// anchor search: childrenChanged did it for the changed children.
	hasMarkedFor *El
	// mustApply, during a scoped flush, holds the elements that were
	// dirtied or need a reflow: they re-apply their style even when it
	// computes the same (restyleWalk).
	mustApply map[*El]bool

	// edit is the document's editing state (contenteditable; edit.go).
	edit *editState

	// styled counts the elements restyle walks reached, applied those
	// that re-applied their style (applyComputed), across the engine's
	// lifetime. Test-only observability for asserting restyle scope; no
	// runtime use.
	styled, applied int
	// stats are the restyle counters behind Stats (RFC 0006 P0): plain
	// increments on the invalidation and restyle paths, read by tests and
	// benchmarks. statsBase is the snapshot ResetStats took.
	stats, statsBase RestyleStats
	// styleGen counts style passes that are not a query container's own
	// width restyle: anything that can change a cascade result. Container
	// style caches are valid only within one generation.
	styleGen uint64
	// anchorIdx maps anchor-name to its elements (anchor_position.go),
	// valid for style generation anchorIdxGen.
	anchorIdx    map[string][]*El
	anchorIdxGen uint64
	// stateMemo caches ComputedStyleForState per element for one key
	// (extend.go); stateEpoch is bumped by the host per task.
	stateMemo    map[*El]*ComputedStyle
	stateMemoKey stateMemoKey
	stateEpoch   uint64
	// stateKept holds the answers across epochs and style generations,
	// each while its element is not restyled, for stateKeptSheet
	// (extend.go: keptStateStyle).
	stateKept      map[*El]keptStateStyle
	stateKeptSheet *Stylesheet
	fullGen      uint64 // styleGen of the last full Restyle
	// QUI_DEBUG_STYLE bookkeeping (logFlush).
	lastFlushScoped bool
	lastFlushWhy    string
	// pass counts restyle walks; El.styledPass records the last one that
	// reached an element.
	pass int
	// memo caches computeNode results within one style pass: a parent's
	// buildFlow styles its children (childStyle) before the walk reaches
	// them with the very same parent style. Reset whenever pass changes.
	memo     map[cascadeMemoKey]*ComputedStyle
	memoPass int
	// sibMemo shares a computed style between siblings that must match the
	// same rules (sibling_share.go); one style pass, like memo.
	sibMemo map[sibShareKey]sibShareEntry
	// sibKeyedMemo: siblingKeyed per parent, this pass.
	sibKeyedMemo map[*Node]bool

	// The elements whose ancestor-state styling (`.row:hover .del`,
	// `.a:active ~ .b`) a TRIGGER element's interactive state drives are
	// kept on the trigger (El.stateDependents), not in a table here: a
	// table keyed by elements pins every subtree a script removed with a
	// trigger in it — a page of a single-page app, after each route change.
	// focusDeps are the dependents with a focus-kind trigger. Focus can move
	// without any event reaching the trigger (an inner <input> gains focus),
	// so these are invalidated from a window focus-change listener instead.
	// Held weakly, for the same reason: a dependent a script removed is
	// not unmounted, and must not stay alive for being listed here.
	focusDeps   map[weak.Pointer[El]]struct{}
	focusHooked bool

	// Invalidation sets (invalidation_sets.go). changes records why each
	// element of the pending burst is dirty; flush moves it to
	// flushChanges and walks with walkPol / walkRoot.
	invIdx       *invIndex
	invIdxSheet  *Stylesheet
	invIdxKey    [3]int
	changes      map[*El]*elChange
	flushChanges map[*El]*elChange
	flushIdx     *invIndex
	parentEq     map[[2]*ComputedStyle]bool
	// starMemo: structStarFor per child list, this flush.
	starMemo map[*Node]*invSet
	// listChanged records, per element whose child list changed since the
	// last flush, the children added or removed (structStarFor: a removed
	// child is no longer in the list). Cleared by the flush.
	listChanged    map[*Node][]*Node
	recording      *El
	recordingFeats []string
	walkPol        *invPolicy
	walkRoot       *El
	dirtyBelow     map[*El]bool
	// countersChanged: a scoped walk changed an element's counter
	// operations or list-item-ness, so counter() content anywhere after it
	// may change (the walk is redone without invalidation sets).
	countersChanged bool
	// contentsFlips: elements a scoped walk turned into display:contents or
	// back. Their box parent laid out the old children (flatKids), and its
	// own style is unchanged, so the walk keeps its widgets: it is
	// re-applied once the walk is done.
	contentsFlips []*El
	// styleInputs maps a style computed this flush to the parent styles
	// its element inherited before and now (parentEquivalent).
	styleInputs map[*ComputedStyle][2]*ComputedStyle
	unhookFocus func() // removes the focus-change listener (Close)

	// unsubscribeLocale drops the engine's language-change hook when the
	// tree unmounts. A locale switch changes what every data-i18n
	// element renders, so unlike a class change it has no useful scope —
	// it triggers the full-document pass.
	unsubscribeLocale func()

	// radioGroups coordinates <input type=radio> single-selection: all
	// radios sharing a `name` attribute join one RadioGroup, so selecting
	// one clears its peers even when they were built by separate elements.
	radioGroups    map[string]*radioGroupState
	suppressToggle int // programmatic checked assignments do not activate controls
	// scriptActivation: a script host runs clicks' activation behavior
	// (SetScriptActivation).
	scriptActivation bool
}

// radioGroupState is one named radio group plus its member elements, so the
// group's OnChange can push the new selection back onto each member (clears
// e.checked + fires onToggle).
type radioGroupState struct {
	group   *widgets.RadioGroup
	members []*El
}

// radioGroup returns the RadioGroup for the given name, creating it (and
// its selection dispatcher) on first use, and registers member as belonging
// to it. An empty name groups all unnamed radios together (author error,
// but keeps single-selection sane).
func (eng *StyleEngine) radioGroup(name string, member *El) *widgets.RadioGroup {
	if eng.radioGroups == nil {
		eng.radioGroups = map[string]*radioGroupState{}
	}
	st := eng.radioGroups[name]
	if st == nil {
		st = &radioGroupState{group: widgets.NewRadioGroup()}
		st.group.OnChange = func(sel *widgets.RadioButton) {
			for _, m := range st.members {
				rb, _ := m.ctl().backing.(*widgets.RadioButton)
				on := rb != nil && rb == sel
				changed := m.ctl().checked != on
				// Sync the checked flag + `checked` attribute and relink
				// :checked (scoped restyle) for every member; the selected
				// one gains it, the rest lose it.
				if changed && on {
					if m.ctl().checkedDirty != true {
						m.ctlMut().checkedDirty = true
					} // the member the user or a script checked
				}
				m.setCheckedState(on)
				if changed && on && eng.suppressToggle == 0 && m.ev().onToggle != nil {
					m.ev().onToggle(on)
				}
			}
		}
		eng.radioGroups[name] = st
	}
	for _, m := range st.members {
		if m == member {
			return st.group
		}
	}
	st.members = append(st.members, member)
	return st.group
}

// NewStyleEngine parses css once into a reusable engine (default viewport).
func NewStyleEngine(css string) *StyleEngine {
	eng := &StyleEngine{web: webCompat, sheet: ParseCSS(css), viewportH: defaultViewport()[1], cssSrc: css, roots: map[*El]bool{}}
	registerEngine(eng)
	return eng
}

// NewStyleEngineViewport parses css evaluating @media against viewportW.
func NewStyleEngineViewport(css string, viewportW float32) *StyleEngine {
	return newStyleEngineSize(css, viewportSize{viewportW, 0})
}

func newStyleEngineSize(css string, vp viewportSize) *StyleEngine {
	if vp[1] <= 0 {
		vp[1] = defaultViewport()[1]
	}
	eng := &StyleEngine{web: webCompat, sheet: parseCSSIn(css, vp), viewportW: vp[0], viewportH: vp[1], cssSrc: css, roots: map[*El]bool{}}
	registerEngine(eng)
	return eng
}

// newStyleEngineParts is newStyleEngineSize for a document whose CSS text
// css is parts joined in order: the parts parse through the shared cache.
func newStyleEngineParts(css string, parts []string, vp viewportSize) *StyleEngine {
	if vp[1] <= 0 {
		vp[1] = defaultViewport()[1]
	}
	eng := &StyleEngine{web: webCompat, sheet: parseDocumentCSS(parts, vp), viewportW: vp[0], viewportH: vp[1], cssSrc: css, roots: map[*El]bool{}}
	registerEngine(eng)
	return eng
}

// viewport is the size this document's vw / vh units and @media resolve
// against. Each engine keeps its own, so documents styled concurrently
// (RFC 0005 page threads), or a subframe between its parent's jobs, never
// see another's.
func (eng *StyleEngine) viewport() viewportSize {
	vp := viewportSize{eng.viewportW, eng.viewportH}
	if vp[0] <= 0 {
		vp[0] = defaultViewportWidth
	}
	if vp[1] <= 0 {
		vp[1] = defaultViewport()[1]
	}
	return vp
}

// CSS returns the stylesheet source the engine was built with (or last
// given to SetCSS).
func (eng *StyleEngine) CSS() string { return eng.cssText() }

// SetViewport re-evaluates the stylesheet's @media queries and the
// viewport units for a new viewport size and restyles every mounted root
// in place — a browser window resized without rebuilding its document.
func (eng *StyleEngine) SetViewport(w, h float32) {
	changed := w != eng.viewportW || h > 0 && h != eng.viewportH
	eng.viewportW = w
	if h > 0 {
		eng.viewportH = h
	}
	if !changed {
		eng.Restyle()
		return
	}
	eng.viewportW = w
	eng.reparseForViewport()
	eng.sheet.FontFamilies = eng.opts.FontFamilies
	eng.applyScriptProperties()
	eng.shadowSheetDirty = true
	eng.Restyle()
}

// SetCSS replaces the engine's stylesheet (re-parsed with the same @media
// viewport the engine was built with) and recascades every mounted root.
// This is the runtime theming hook: regenerate a stylesheet — e.g. a new
// palette's :root variables — and swap it in place without remounting
// the element tree.
func (eng *StyleEngine) SetCSS(css string) {
	old, oldSheet := eng.cssText(), eng.sheet
	eng.partsMode, eng.partTexts, eng.partSheets, eng.cssJoined = false, nil, nil, false
	eng.partCache.reset()
	eng.cssSrc = css
	eng.sheet = parseCSSIn(css, eng.viewport())
	eng.sheet.FontFamilies = eng.opts.FontFamilies
	eng.applyScriptProperties()
	// Whole rules added or removed restyle only what they can match
	// (ruleset_invalidation.go); anything else restyles the document.
	if eng.invalidateForRuleSetChange(old, css, oldSheet, eng.sheet) {
		eng.stats.RuleSetInvalidations++
		if len(eng.dirty) > 0 {
			eng.schedule()
		}
		return
	}
	eng.shadowSheetDirty = true
	eng.Restyle()
}

// register marks e as a restyle root (called at construction). An element
// stops being a root once a parent adopts it via SetElementChildren.
func (eng *StyleEngine) register(e *El) {
	if eng.opts.ScriptDOM {
		if eng.scriptRoots == nil {
			eng.scriptRoots = map[weak.Pointer[El]]struct{}{}
		}
		eng.scriptRoots[weak.Make(e)] = struct{}{}
		return
	}
	if eng.roots == nil {
		eng.roots = map[*El]bool{}
	}
	eng.roots[e] = true
}

func (eng *StyleEngine) unregister(e *El) {
	delete(eng.roots, e)
	if eng.scriptRoots != nil {
		delete(eng.scriptRoots, weak.Make(e))
	}
}

// isRoot reports whether e is a registered root.
func (eng *StyleEngine) isRoot(e *El) bool {
	if eng.roots[e] {
		return true
	}
	_, ok := eng.scriptRoots[weak.Make(e)]
	return ok
}

// eachRoot calls fn for every registered root still alive; it stops when
// fn returns false.
func (eng *StyleEngine) eachRoot(fn func(*El) bool) {
	for r := range eng.roots {
		if !fn(r) {
			return
		}
	}
	for w := range eng.scriptRoots {
		r := w.Value()
		if r == nil {
			delete(eng.scriptRoots, w) // collected
			continue
		}
		if !fn(r) {
			return
		}
	}
}

// inDocument reports whether e is styled at all: always, except in a
// script DOM, where only the tree under the engine's root is (an element a
// script created and has not inserted, or removed, has no style — as in
// Chromium, getComputedStyle of a disconnected element is empty).
func (eng *StyleEngine) inDocument(e *El) bool {
	if !eng.opts.ScriptDOM || eng.root == nil {
		return true
	}
	top := e
	for p := e.inheritParent(); p != nil; p = p.inheritParent() {
		top = p
	}
	return top == eng.root
}

// addStateDep records that dep's ancestor-state styling is driven by
// trigger. focus marks a focus-kind dependency, which additionally hooks
// the window's focus-change listener (installed lazily — the window may
// not exist yet during the first pre-attach restyle; a later relink
// retries).
func (eng *StyleEngine) addStateDep(trigger, dep *El, focus bool) {
	if trigger.lay().stateDependents == nil {
		trigger.layMut().stateDependents = map[*El]bool{}
	}
	trigger.lay().stateDependents[dep] = true
	if focus {
		if eng.focusDeps == nil {
			eng.focusDeps = map[weak.Pointer[El]]struct{}{}
		}
		eng.focusDeps[weak.Make(dep)] = struct{}{}
		eng.ensureFocusHook()
	}
}

// focusDependent reports whether dep is listed as a focus dependent.
func (eng *StyleEngine) focusDependent(dep *El) bool {
	_, ok := eng.focusDeps[weak.Make(dep)]
	return ok
}

// removeStateDep detaches dep from every trigger it registered with (the
// dependent side keeps the authoritative trigger list in dep.stateTriggers).
func (eng *StyleEngine) removeStateDep(dep *El) {
	for _, t := range dep.lay().stateTriggers {
		if t.el != nil {
			delete(t.el.lay().stateDependents, dep)
		}
	}
	if eng.focusDeps != nil {
		delete(eng.focusDeps, weak.Make(dep))
	}
}

// ensureFocusHook subscribes once to the window's focus changes and
// invalidates every focus-kind dependent on each change — focus moves
// carry no event on the trigger element itself, so this is the only
// boundary an ancestor-:focus reveal can repaint on.
func (eng *StyleEngine) ensureFocusHook() {
	if eng.focusHooked {
		return
	}
	win := eng.opts.Window
	if win == nil && eng.root != nil {
		win = eng.root.Window()
	}
	if win == nil {
		return // pre-attach; a later addStateDep retries
	}
	eng.focusHooked = true
	eng.unhookFocus = win.AddFocusChangeListener(func() {
		for w := range eng.focusDeps {
			dep := w.Value()
			if dep == nil {
				delete(eng.focusDeps, w) // collected
				continue
			}
			dep.Invalidate()
			if dep.lay().stateLayout {
				eng.markDirtyKind(dep, dirtySelf)
			}
		}
	})
}

// NewEl creates a live element bound to this engine. The reactive host's
// Create hook calls this.
func (eng *StyleEngine) NewEl(tag string) *El { return newEl(tag, eng) }

// NewTextEl creates an anonymous text-segment element (a DOM text node)
// bound to this engine. The reactive host uses it for text that sits
// BETWEEN element children — `<p>Hello <b>world</b></p>` — where the text
// cannot live in the parent's own text content.
func (eng *StyleEngine) NewTextEl(text string) *El { return newTextEl(text, eng) }

// SetRoot records the tree root the engine restyles from, and hooks the
// engine to language changes.
//
// A locale switch is the one mutation with no meaningful scope: every
// data-i18n element in the document resolves to different text, and
// those strings measure differently, so this runs the full pass rather
// than the usual parent-scoped one. Language switches are user-initiated
// and rare — paying for a whole-document restyle is the right trade
// against tracking which elements carry a message key.
func (eng *StyleEngine) SetRoot(root *El) {
	eng.root = root
	if eng.unsubscribeLocale == nil {
		eng.unsubscribeLocale = qui.SubscribeLocale(func() { eng.Restyle() })
	}
}

// AdoptRoot makes root the engine's tree root and styles it, if the engine
// has no root yet and root is an *El; otherwise it does nothing. The
// reactive runtime calls it in the pass that first produces the tree,
// before that pass's effects run, so h.Mount's initial effects already see
// computed styles and the widgets custom elements host.
func (eng *StyleEngine) AdoptRoot(root qui.Widget) {
	if eng == nil || eng.root != nil {
		return
	}
	el, ok := root.(*El)
	if !ok {
		return
	}
	eng.SetRoot(el)
	eng.dirty = nil
	eng.pending = false
	eng.sheet.FontFamilies = eng.opts.FontFamilies
	eng.shadowSheetDirty = true
	eng.Restyle()
}

// Close releases the engine's global subscriptions — the locale
// subscriber list and its window's focus listeners. Multi-window apps and
// browsers (a tab navigating away) must call it when a tree goes away, or
// its style engine, and every element it styled, stays reachable forever.
func (eng *StyleEngine) Close() {
	if eng.unsubscribeLocale != nil {
		eng.unsubscribeLocale()
		eng.unsubscribeLocale = nil
	}
	if eng.unhookFocus != nil {
		eng.unhookFocus()
		eng.unhookFocus = nil
	}
	eng.focusDeps = nil
}

// Root returns the current root element (nil before mount).
func (eng *StyleEngine) Root() *El { return eng.root }

// dirtyKind is how far a mutation can reach.
type dirtyKind uint8

const (
	// dirtyStyleAttr: only the element's style attribute changed. No
	// selector reads it (unless the sheet has a [style] clause — then the
	// change is dirtySelf), so the element alone is restyled, and its
	// descendants only when it changed something they inherit.
	dirtyStyleAttr   dirtyKind = iota
	dirtyLocalParent           // selector-relevant attribute, absent from every :has argument
	// dirtySelf: the element's own subtree (its attributes or text changed
	// and nothing in the sheet lets that affect a sibling or an ancestor).
	dirtySelf
	// dirtyParent: the parent's subtree — the element and every sibling.
	dirtyParent
)

// sheetFlags reports which reach-widening features the author and
// framework sheets use (see Stylesheet).
func (eng *StyleEngine) sheetFlags() (has, siblingComb, structural bool) {
	if eng.sheet != nil {
		has, siblingComb, structural = eng.sheet.HasHas, eng.sheet.HasSiblingCombinator, eng.sheet.HasStructural
	}
	frameworkCSS.mu.RLock()
	has = has || frameworkCSS.has
	siblingComb = siblingComb || frameworkCSS.siblingComb
	structural = structural || frameworkCSS.structural
	frameworkCSS.mu.RUnlock()
	return
}

// hasHasRule reports whether the author sheet or a framework sheet uses
// :has(), which makes a mutation able to restyle any ancestor.
func (eng *StyleEngine) hasHasRule() bool {
	has, _, _ := eng.sheetFlags()
	return has
}

// structRelevant reports whether a structural or sibling-combinator rule
// (author or framework) can concern n.
func (eng *StyleEngine) structRelevant(n *Node) bool {
	if eng.sheet.StructuralRelevant(n) {
		return true
	}
	frameworkCSS.mu.RLock()
	defer frameworkCSS.mu.RUnlock()
	return frameworkCSS.structural && frameworkCSS.structKeys.relevant(n)
}

// markDirty records an element whose attributes, state or text changed.
// Its own subtree is restyled — or its parent's, when a structural rule
// concerns it (now or at its last style: a sibling combinator lets its
// attributes reach the following siblings) or its parent (:empty).
func (eng *StyleEngine) markDirty(e *El) {
	// A child folded into its parent's inline runs shows in the parent:
	// rebuild those after restyling the child. Record the reflow before
	// marking the child dirty, since without a window the mark flushes at
	// once. The structural case needs it too: a scoped walk from the parent
	// skips re-applying a parent whose own style is unchanged unless it is
	// marked for reflow, so its run would keep the child's old text.
	if p := e.elParent; p != nil && (p.flowKids != nil || e.isTextSeg()) {
		eng.addReflow(p)
	}
	eng.reflowRunOwner(e.elParent)
	if _, _, structural := eng.sheetFlags(); structural &&
		(e.structRel || eng.structRelevant(e.node) || e.elParent != nil && eng.structRelevant(e.elParent.node)) {
		eng.markDirtyKind(e, dirtyParent)
		return
	}
	eng.markDirtyKind(e, dirtySelf)
}

// reflowRunOwner records for a rebuild the element whose inline run shows
// e's content when e is folded into an ancestor's run (a <b> inside a
// paragraph): e's own arrangement is not where its text renders.
func (eng *StyleEngine) reflowRunOwner(e *El) {
	for p := e; p != nil && p.folded; p = p.elParent {
		if p.elParent != nil {
			eng.addReflow(p.elParent)
		}
	}
}

// markStyleAttr records an element whose style attribute changed (see
// dirtyStyleAttr): a resize through it (a dragged panel border) restyles
// that element, not everything inside it.
func (eng *StyleEngine) markStyleAttr(e *El) {
	if eng.mentionsAttr("style") {
		// A selector reads the attribute (`[style*="display: none"]`): it
		// is then a selector-relevant attribute like any other mentioned
		// one (markAttributeDirty) — a known change, so the walk from the
		// parent re-matches only what the [style] rules can reach, and
		// below e only what inherits something that changed. One such
		// rule anywhere in a site's sheets used to turn every inline
		// style write into a restyle of the parent's whole subtree: a
		// video player setting its comments' mask every frame restyled
		// all the comments, and its progress bar the whole control bar.
		if eng.recording == nil {
			eng.recording, eng.recordingFeats = e, styleAttrFeats
			defer func() { eng.recording, eng.recordingFeats = nil, nil }()
		}
		if eng.hasAttrInHas("style") {
			eng.hasChangeKnown = true
			eng.markDirty(e)
			eng.hasChangeKnown = false
			return
		}
		if p := e.elParent; p != nil && p.flowKids != nil {
			eng.addReflow(p)
		}
		eng.markDirtyKind(e, dirtyLocalParent)
		return
	}
	if p := e.elParent; p != nil && p.flowKids != nil {
		eng.addReflow(p)
	}
	// No selector reads the style attribute: no descendant's matching
	// changes (a known change with no invalidation set), only what they
	// inherit — when e is also dirty for another reason (a :has() anchor),
	// the walk below it still cuts off where inheritance stands.
	if eng.recording == nil {
		eng.recording, eng.recordingFeats = e, styleAttrFeats
		defer func() { eng.recording, eng.recordingFeats = nil, nil }()
	}
	eng.markDirtyKind(e, dirtyStyleAttr)
}

// siblingHasAnchorsBelow reports whether a :has() over siblings
// (`h2:has(+ h3)`) may anchor at one of e's children: its child list then
// reaches those anchors' :has() state, which the "p:struct" sets do not
// describe.
func (eng *StyleEngine) siblingHasAnchorsBelow(e *El) bool {
	has, _, _ := eng.sheetFlags()
	if !has {
		return false
	}
	keys, _, _, _, sib, thenSib := eng.hasSets()
	if !sib && !thenSib {
		return false
	}
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok && matchKeys(keys, ke) {
			return true
		}
	}
	return false
}

var (
	structFeats    = []string{"p:struct"}
	emptyFeats     = []string{"p:struct", "p:empty"}
	styleAttrFeats = []string{"a:style"}
	definedFeats   = []string{"p:defined"}
)

// markAttributeDirty avoids widening an unrelated diagnostic/ARIA attribute
// to the whole document merely because some other selector uses :has().
func (e *El) markAttributeDirty(name string, previous ...string) {
	eng := e.engine
	if eng == nil {
		e.markDirty()
		return
	}
	prev := ""
	if len(previous) > 0 {
		prev = previous[0]
	}
	if feats, ok := changeFeatures(name, prev, e.attrs[name]); ok && eng.recording == nil {
		eng.recording, eng.recordingFeats = e, feats
		defer func() { eng.recording, eng.recordingFeats = nil, nil }()
	}
	if formStateAttr(name) {
		defer e.formStateChanged()
	}
	if !eng.hasHasRule() && name != "style" {
		e.markDirty()
		return
	}
	switch name {
	case "type", "checked", "selected", "disabled", "required", "readonly", "contenteditable", "placeholder", "value", "open", "dir", "lang", "href",
		"min", "max", "step", "multiple", "size", "form":
		e.markDirty()
		return
	}
	if name == "class" || name == "id" || eng.mentionsAttr(name) {
		if eng.hasAttrInHas(name) || eng.hasIdentityInHas(e, name, previous) {
			// Checked against the old and new values: the :has() anchors
			// above e flip whatever e carries now.
			eng.hasChangeKnown = true
			e.markDirty()
			eng.hasChangeKnown = false
		} else {
			if p := e.elParent; p != nil {
				eng.addReflow(p)
			}
			eng.markDirtyKind(e, dirtyLocalParent)
		}
		return
	}
	eng.markStyleAttr(e)
}

func (eng *StyleEngine) hasAttrInHas(name string) bool {
	return eng.selIndex().hasAttrs[name]
}

// mentionsAttr reports whether any author or framework selector has an
// attribute clause on name.
func (eng *StyleEngine) mentionsAttr(name string) bool {
	return eng.selIndex().attrs[name]
}

// markReflow records e for an arrangement rebuild (see reflow) and
// schedules a flush.
func (eng *StyleEngine) markReflow(e *El) {
	if eng.root == nil {
		return
	}
	eng.addReflow(e)
	eng.schedule()
}

// addReflow records e for an arrangement rebuild without scheduling.
func (eng *StyleEngine) addReflow(e *El) {
	if eng.reflow == nil {
		eng.reflow = map[*El]bool{}
	}
	eng.reflow[e] = true
}

// childrenChanged records that e's children list was replaced. Without
// structural selectors only the children that were never styled under e
// need a style (removals and reorders change nothing); with them, e's
// subtree is restyled (positions changed for every child).
func (eng *StyleEngine) childrenChanged(e *El, changed []*El) {
	eng.distributionDirty = true
	// Its widget list is rebuilt after the flush in every case
	// (SetElementChildren defers it here).
	eng.addReflow(e)
	// The rows of a row group and the cells of a row are placed by their
	// table's grid: it is the table that takes the new list in.
	if t := e.tableOfPart(); t != nil {
		eng.addReflow(t)
	}
	if e.tag == "slot" && len(e.sdom().assigned) == 0 && shadowScope(e.node) != nil && eng.slotChange != nil {
		eng.slotChange(e)
	}
	eng.reflowRunOwner(e)
	if eng.root != nil && e.node != nil {
		if eng.listChanged == nil {
			eng.listChanged = map[*Node][]*Node{}
		}
		for _, ke := range changed {
			if ke.node != nil {
				eng.listChanged[e.node] = append(eng.listChanged[e.node], ke.node)
			}
		}
	}
	var adopted []*El
	for _, ke := range changed {
		if ke.elParent == e && ke.orphan {
			ke.orphan = false
			adopted = append(adopted, ke)
		}
	}
	if eng.root == nil {
		// Before the mount nothing is styled and nothing can be marked
		// (markDirtyKind): the first Restyle styles the whole tree.
		// Looking for the :has() anchors and positional rules each new
		// child list concerns was a fifth of building a large document.
		return
	}
	// A subtree that was out of the tree comes in unstyled, or with a
	// style from before it left that changes inside it may have outdated
	// (a script DOM does not restyle a disconnected subtree): it is styled
	// whole, an unknown change at its root (Chromium recalculates an
	// inserted subtree in full too).
	for _, ke := range adopted {
		eng.markDirtyKind(ke, dirtySelf)
	}
	has, _, structural := eng.sheetFlags()
	if structural {
		// Only matters when a structural rule concerns e or a child.
		structural = eng.structRelevant(e.node)
		for _, k := range e.elementKids {
			if structural {
				break
			}
			if ke, ok := k.(*El); ok {
				structural = ke.structRel || eng.structRelevant(ke.node)
			}
		}
	}
	if has {
		// Formal :has() invalidation (P5.3): an inserted or removed
		// subtree carrying a feature some :has() argument names flips
		// at most the anchors above it (and their preceding siblings).
		for _, ke := range changed {
			if eng.hasArgRelevant(ke.node) {
				eng.markHasAnchorsFor(e, ke, true)
			}
		}
	}
	switch {
	case structural:
		// The :has() a change of e's list can flip were marked above from
		// the changed subtrees; e's own state for a :has() above changes
		// with them only when its list empties or fills (:empty). Without
		// this, marking e scanned e's whole subtree for :has() features
		// once per removed child: React dropping a long list item by item
		// (github's branch picker on select) froze the page, quadratic.
		if has && len(e.elementKids) > len(changed) {
			eng.hasMarkedFor = e // consumed by the markDirtyKind below
		}
		// A known change: below e only what positional pseudo-classes or
		// sibling combinators select can restyle (Blink's sibling
		// invalidation), not every descendant of e.
		// Its list emptied or filled: `.a:empty + .b` reads that from
		// e's siblings, so the scope is its parent's.
		feats, kind := structFeats, dirtySelf
		if len(e.elementKids) <= len(changed) {
			if ix := eng.invIndex(); ix != nil && ix.emptyOf(e.node) {
				feats, kind = emptyFeats, dirtyParent
			}
		}
		if eng.recording == nil && !eng.siblingHasAnchorsBelow(e) {
			// (A :has() over siblings — `.a:has(+ .b)` — reads the child
			// list from the anchors' side; that stays a full scope.)
			eng.recording, eng.recordingFeats = e, feats
			eng.markDirtyKind(e, kind)
			eng.recording, eng.recordingFeats = nil, nil
		} else {
			eng.markDirtyKind(e, kind)
		}
	default:
		// e's own style stands; its arrangement of the new list doesn't
		// (recorded first: without a window each mark flushes at once).
		for _, ke := range changed {
			if ke.elParent == e && (ke.lastCS == nil || ke.styledIn != e) {
				eng.markDirtyKind(ke, dirtySelf)
			}
		}
		eng.markReflow(e)
	}
}

// changedKids lists the elements that differ between two child lists:
// those between their common prefix and suffix (an append is the tail).
func changedKids(old, cur []qui.Widget) []*El {
	pre := 0
	for pre < len(old) && pre < len(cur) && old[pre] == cur[pre] {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(cur)-pre && old[len(old)-1-suf] == cur[len(cur)-1-suf] {
		suf++
	}
	var out []*El
	for _, list := range [][]qui.Widget{old[pre : len(old)-suf], cur[pre : len(cur)-suf]} {
		for _, k := range list {
			if ke, ok := k.(*El); ok {
				out = append(out, ke)
			}
		}
	}
	return out
}

// markDirtyKind records e with reach k and coalesces a scoped restyle onto
// the next frame via the window's job queue, or runs it inline when there
// is no live window (initial mount before attach, or test mode).
func (eng *StyleEngine) markDirtyKind(e *El, k dirtyKind) {
	skipHas := eng.hasMarkedFor == e
	eng.hasMarkedFor = nil
	if eng.root == nil {
		return // pre-mount: h.Mount does an explicit Restyle after attach
	}
	eng.stats.Invalidations++
	if eng.recording == e {
		eng.noteChange(e, eng.recordingFeats)
	} else {
		eng.noteUnknownChange(e)
	}
	eng.recordDirty(e, k)
	if k >= dirtySelf && !eng.inHasAnchors && !skipHas && eng.hasHasRule() {
		// A change at e can flip a :has() on an ancestor (or one's
		// preceding sibling): those anchors restyle, not a whole scope.
		// Only the :has() whose argument e's subtree can match, unless an
		// attribute change was already found to concern one (its old value
		// is gone from e).
		eng.markHasAnchorsFor(e.elParent, e, !eng.hasChangeKnown)
	}
	eng.schedule()
}

// withHasMemo turns on the sheet's :has() cache for a style pass and
// returns its release. Nested passes share the outer cache.
func (eng *StyleEngine) withHasMemo() func() {
	sheet := eng.sheet
	if sheet == nil || !sheet.HasHas || sheet.hasMemo != nil {
		return func() {}
	}
	sheet.hasMemo = map[hasMemoKey]bool{}
	return func() { sheet.hasMemo = nil }
}

// recordDirty records e with reach k without scheduling a flush.
func (eng *StyleEngine) recordDirty(e *El, k dirtyKind) {
	if eng.dirty == nil {
		eng.dirty = map[*El]dirtyKind{}
	}
	if old, ok := eng.dirty[e]; !ok || k > old {
		eng.dirty[e] = k
	}
}

// schedule coalesces a flush onto the next frame via the window's job
// queue, or runs it inline when there is no live window (initial mount
// before attach, or test mode).
func (eng *StyleEngine) schedule() {
	win := eng.root.Window()
	if win == nil && eng.detachedPost != nil {
		// A document whose root is not in a window but lives in a browsing
		// context (a hidden iframe): coalesce like a live one. Flushing on
		// every mutation made a script writing styles into it quadratic
		// (modelscope.cn: thousands of whole-document restyles at startup).
		// Chromium likewise restyles such a document in its lifecycle
		// update, or when a script forces it — never per mutation.
		if !eng.pending {
			eng.pending = true
			eng.detachedPost(func() {
				if eng.pending {
					eng.pending = false
					eng.flush()
				}
			})
		}
		return
	}
	if win == nil || win.IsHeadless() {
		// No frame to wait for: flush now. A flush can dirty what it styles
		// — an animated color enters the cascade, and the restyle samples
		// the animation again (applyAnimated) — so a schedule from inside
		// it must not flush again on the spot: with no frame clock every
		// sample is a later instant, and a document out of its window (the
		// page a navigation just replaced) recursed until the stack ran
		// out. It runs again after the flush instead, a bounded number of
		// times; what is still dirty then waits for the next mutation.
		if eng.inlineFlush {
			eng.inlineAgain = true
			return
		}
		eng.inlineFlush = true
		for round := 0; ; round++ {
			eng.inlineAgain = false
			eng.flush()
			if !eng.inlineAgain || round >= 3 {
				break
			}
		}
		eng.inlineFlush, eng.inlineAgain = false, false
		return
	}
	if eng.pending {
		return
	}
	eng.pending = true
	run := func() {
		if !eng.pending {
			return // the other path ran it
		}
		eng.pending = false
		eng.flush()
	}
	// Before this frame's layout, so mutations made by a job (a script
	// timer) are styled in the frame they happen in; the job is the
	// fallback for windows that are not stepping (tests drain jobs).
	win.BeforeLayout(run)
	win.PostJob(run)
}

// SetDetachedScheduler gives a document that may be out of any window (a
// browsing context's document whose frame is hidden) a way to coalesce
// restyles: post runs fn later on the document's thread. Without it such a
// document restyles on every mutation (the test / pre-attach behavior).
func (eng *StyleEngine) SetDetachedScheduler(post func(fn func())) {
	eng.detachedPost = post
}

// FlushPendingStyles applies any coalesced restyle synchronously, now.
//
// markDirty normally defers the flush to the next frame's job queue, which
// batches a burst of mutations into one restyle. But when the reactive layer
// mounts a fresh subtree (a filtered list growing back, a dialog opening) it
// creates brand-new Els whose deferred restyle would land a frame AFTER the
// structural change invalidates the window — so the new elements paint one
// frame unstyled (a visible flash). The reactive runtime calls this at the
// end of a reconcile / bound-sync pass, before invalidating, so those
// elements are styled in the same job they were created. No-op when nothing
// is dirty.
func (eng *StyleEngine) FlushPendingStyles() {
	if eng == nil || len(eng.dirty) == 0 && len(eng.reflow) == 0 {
		return
	}
	// A pending PostJob may still be queued; drop the flag so it becomes a
	// harmless no-op (dirty is cleared by flush) and future mutations can
	// reschedule.
	eng.pending = false
	eng.flush()
}

// flush restyles the accumulated dirty burst, scoped: each dirty element
// contributes its parent (or itself, for a top-level root) as a restyle
// scope; scopes nested inside another scope are pruned; each surviving
// scope is walked with its parent's cached ComputedStyle so inheritance
// is seamless. Falls back to a full Restyle when a scope's inherited
// style isn't known yet (first style pass still pending).
func (eng *StyleEngine) flush() {
	eng.styleGen++
	defer func() { // last: after the reflows below
		if !eng.releasePending && len(eng.detached) > 0 {
			eng.releaseDetached()
		}
		if censusOn {
			eng.census()
		}
	}()
	defer eng.withHasMemo()()
	if debugStyle {
		defer eng.logFlush(len(eng.dirty), time.Now(), eng.styled, eng.applied, eng.pass)()
	}
	if eng.prepareShadowTrees() {
		if debugStyle {
			eng.lastFlushWhy = "shadow trees changed"
		}
		eng.Restyle()
		return
	}
	dirty := eng.dirty
	eng.dirty = nil
	changes := eng.changes
	eng.changes = nil
	defer func() {
		roots := map[*El]bool{}
		for e := range dirty {
			if root := e.InlineSVGRoot(); root != nil {
				roots[root] = true
			}
		}
		for root := range roots {
			root.RefreshInlineSVG()
		}
	}()
	reflow := eng.reflow
	eng.reflow = nil
	startPass := eng.pass
	// After the walks: rebuild the arrangement of elements whose style
	// stands (their new or changed children are styled by now). An element
	// a walk of this flush restyled has been rebuilt already.
	defer func() {
		for e := range reflow {
			if e.lastCS != nil && e.styledPass <= startPass && e.engine == eng {
				eng.stats.Applied++
				e.applyComputed(e.lastCS)
				e.invalidateStyledLayout()
			}
		}
	}()
	if len(dirty) == 0 {
		return
	}
	scopes := map[*El]bool{}
	// attrOnly are scopes reached only by a style-attribute change: the
	// element is restyled, its subtree only as far as it changed what the
	// subtree inherits (restyleAttrScope).
	attrOnly := map[*El]bool{}
	if debugStyle {
		var b strings.Builder
		kinds := map[string]int{}
		for e := range dirty {
			ch := "?"
			if c := changes[e]; c != nil {
				ch = "unknown"
				if !c.unknown {
					ch = strings.Join(c.feats, "|")
				}
			}
			kinds[ch]++
		}
		for ch, n := range kinds {
			if n >= 3 {
				fmt.Fprintf(&b, "%d×%s ", n, ch)
			}
		}
		for e, k := range dirty {
			if b.Len() > 400 {
				break
			}
			ch := "?"
			if c := changes[e]; c != nil {
				if c.unknown {
					ch = "unknown"
				} else {
					ch = strings.Join(c.feats, "|")
				}
			}
			scope := "-"
			if r := e.restyleScope(); r != nil {
				scope = r.tag
			}
			fmt.Fprintf(&b, "%s.%.30s[k%d %s → %s] ", e.tag, e.attrs["class"], k, ch, scope)
		}
		fmt.Fprintf(os.Stderr, "style: dirty %s\n", b.String())
	}
	for e, k := range dirty {
		s := e.restyleScope()
		switch k {
		case dirtyLocalParent:
			s = e.elParent
			if s == nil {
				s = e.selfScope(true)
			}
		case dirtySelf:
			s = e.selfScope()
		case dirtyStyleAttr:
			s = e.selfScope(true)
			if s == e {
				attrOnly[e] = true
			}
		}
		// A shadow root is never styled itself: its children inherit
		// from the host, whose walk renders them.
		if s != nil && s.sdom().shadowHost != nil {
			s = s.sdom().shadowHost
		}
		if s != nil {
			scopes[s] = true
		}
		// nil scope: detached element — styled when (re)adopted.
	}
	// A script DOM styles only what is in the document: a subtree a script
	// assembles out of it (React renders the next page off-document, a few
	// milliseconds per task) would otherwise be restyled whole after every
	// task. It is styled when adopted (childrenChanged: orphan).
	for s := range scopes {
		if !eng.inDocument(s) {
			delete(scopes, s)
			delete(attrOnly, s)
		}
	}
	for s := range attrOnly {
		if k, ok := dirty[s]; ok && k != dirtyStyleAttr {
			delete(attrOnly, s)
		}
	}
	// Prune scopes nested inside another full scope, so a burst that
	// builds a whole new subtree (every new element dirty) collapses to the
	// one scope around the adoption point. An attribute-only scope may not
	// reach its subtree, so it prunes nothing.
	for s := range scopes {
		for p := s.inheritParent(); p != nil; p = p.inheritParent() {
			if scopes[p] && !attrOnly[p] {
				delete(scopes, s)
				break
			}
		}
	}
	// The container query caches (updateContainerWidth) learn what this
	// flush restyled from the walk itself (stampRestyled): only elements
	// that were dirty or whose style changed — a scope rooted at <html>
	// that re-matches three elements leaves every other container's cache
	// valid.
	for s := range scopes {
		if p := s.inheritParent(); p != nil && p.lastCS == nil {
			// The scope's inheritance source hasn't been computed yet —
			// only before the first full pass reaches it. Play safe.
			if debugStyle {
				eng.lastFlushWhy = "scope <" + s.tag + "> under an unstyled <" + p.tag + ">"
			}
			eng.Restyle()
			return
		}
	}
	eng.pass++
	eng.scoped = true
	eng.lastFlushScoped = true
	eng.stats.ScopedFlushes++
	eng.stats.Scopes += len(scopes)
	if debugStyle {
		for sc := range scopes {
			eng.lastFlushWhy += sc.tag + "#" + sc.attrs["id"] + "." + sc.attrs["class"] + " "
			if len(eng.lastFlushWhy) > 200 {
				break
			}
		}
	}
	eng.mustApply = make(map[*El]bool, len(dirty)+len(reflow))
	for e := range dirty {
		eng.mustApply[e] = true
	}
	for e := range reflow {
		eng.mustApply[e] = true
	}
	// Invalidation sets: the walk below a known change re-matches only
	// what that change can restyle (invalidation_sets.go).
	eng.flushIdx = eng.invIndex()
	if eng.flushIdx != nil && eng.flushIdx.off {
		eng.flushIdx = nil
	}
	eng.flushChanges = make(map[*El]*elChange, len(dirty))
	eng.dirtyBelow = map[*El]bool{}
	for e := range dirty {
		eng.flushChanges[e] = changes[e]
		for p := e.inheritParent(); p != nil && !eng.dirtyBelow[p]; p = p.inheritParent() {
			eng.dirtyBelow[p] = true
		}
	}
	eng.parentEq = nil
	defer func() {
		eng.scoped, eng.mustApply = false, nil
		eng.flushChanges, eng.flushIdx, eng.dirtyBelow, eng.parentEq = nil, nil, nil, nil
		eng.starMemo, eng.listChanged = nil, nil
		eng.styleInputs = nil
		eng.varRebased, eng.varChangeMemo, eng.rebaseMemo = nil, nil, nil
		eng.propEqMemo = nil
		eng.walkPol, eng.walkRoot = nil, nil
	}()
	eng.countersChanged = false
	eng.contentsFlips = eng.contentsFlips[:0]
	for s := range scopes {
		var parentCS *ComputedStyle
		if p := s.inheritParent(); p != nil {
			parentCS = p.lastCS
		}
		if attrOnly[s] {
			eng.restyleAttrScope(s, parentCS)
			continue
		}
		eng.walkPol, eng.walkRoot = nil, s
		before, t0 := eng.styled, time.Time{}
		if debugStyle {
			t0 = time.Now()
		}
		eng.restyleWalk(s, parentCS)
		if debugStyle && eng.styled-before >= 100 {
			// Which scope a large flush is: its root, and what is known
			// about the root's own change (none: widened from a child).
			why := "not dirty itself; dirty children:"
			if c, ok := eng.flushChanges[s]; ok {
				why = "unknown change"
				if c != nil && !c.unknown {
					why = strings.Join(c.feats, "|")
				}
			} else {
				for _, k := range s.elementKids {
					ke, ok := k.(*El)
					if !ok {
						continue
					}
					if c, ok := eng.flushChanges[ke]; ok && len(why) < 400 {
						ch := "unknown"
						if c != nil && !c.unknown {
							ch = strings.Join(c.feats, "|")
						}
						why += fmt.Sprintf(" <%s.%.30s k%d %s>", ke.tag, ke.attrs["class"], dirty[ke], ch)
					}
				}
			}
			fmt.Fprintf(os.Stderr, "style:   scope <%s#%s.%.40s> styled=%d in %v (%s)\n", s.tag, s.attrs["id"], s.attrs["class"],
				eng.styled-before, time.Since(t0).Round(10*time.Microsecond), why)
		}
	}
	if eng.countersChanged && eng.flushIdx != nil {
		// Counter values depend on every element before the asker in
		// document order: re-walk the scopes matching everything, so each
		// counter() rebuilds against the changed operations.
		if debugStyle {
			fmt.Fprintf(os.Stderr, "style:   counters changed: every scope walked again, matching everything\n")
		}
		eng.flushIdx = nil
		for s := range scopes {
			if attrOnly[s] {
				continue
			}
			var parentCS *ComputedStyle
			if p := s.inheritParent(); p != nil {
				parentCS = p.lastCS
			}
			eng.walkPol, eng.walkRoot = nil, s
			eng.restyleWalk(s, parentCS)
		}
	}
	eng.rebuildContentsParents()
	eng.walkPol, eng.walkRoot = nil, nil
}

// debugStyle (QUI_DEBUG_STYLE=1) logs every style flush: how many
// elements were dirty, how many the walks styled and re-applied, whether
// it fell back to a full Restyle, and how long it took. A page that keeps
// restyling whole documents shows up as styled≈document size per flush.
var debugStyle = os.Getenv("QUI_DEBUG_STYLE") != ""

func (eng *StyleEngine) logFlush(dirty int, t0 time.Time, styled, applied, pass int) func() {
	return func() {
		kind := "scoped"
		if !eng.lastFlushScoped {
			kind = "FULL"
		}
		eng.lastFlushScoped = false
		if eng.pass == pass {
			return // nothing dirty
		}
		fmt.Fprintf(os.Stderr, "style: flush %s dirty=%d styled=%d applied=%d in %v (%s)\n",
			kind, dirty, eng.styled-styled, eng.applied-applied, time.Since(t0).Round(10*time.Microsecond), eng.lastFlushWhy)
		eng.lastFlushWhy = ""
	}
}

type cascadeMemoKey struct {
	n      *Node
	parent *ComputedStyle
}

// computeMemo is computeNode through the per-pass memo.
func (eng *StyleEngine) computeMemo(n *Node, parent *ComputedStyle) *ComputedStyle {
	if eng.memoPass != eng.pass || eng.memo == nil {
		eng.memo = map[cascadeMemoKey]*ComputedStyle{}
		eng.sibMemo, eng.sibKeyedMemo = nil, nil
		eng.memoPass = eng.pass
		eng.customEqual, eng.propEqMemo = nil, nil
		if debugStyle && eng.share != nil && eng.share.hits+eng.share.misses > 50 {
			fmt.Fprintf(os.Stderr, "style: share hits=%d misses=%d unshareable=%d classes=%d full=%d fullhits=%d\n",
				eng.share.hits, eng.share.misses, eng.share.skipped, eng.share.nClasses, len(eng.share.full), eng.share.fullHits)
		}
		var inherits map[string]bool
		if ix := eng.invIndex(); ix != nil {
			inherits = ix.inherits
		}
		eng.share = newStyleShare(inherits)
	}
	k := cascadeMemoKey{n, parent}
	if cs, ok := eng.memo[k]; ok {
		return cs
	}
	sk, sib := eng.sibShareKeyOf(n, parent)
	if sib {
		if e, ok := eng.sibMemo[sk]; ok && sameAttrs(e.n, n) {
			eng.stats.SiblingShares++
			eng.memo[k] = e.cs
			return e.cs
		}
	}
	eng.stats.Cascades++
	cs := computeNode(n, eng.sheet, parent, eng.share)
	eng.memo[k] = cs
	if sib {
		if eng.sibMemo == nil {
			eng.sibMemo = map[sibShareKey]sibShareEntry{}
		}
		eng.sibMemo[sk] = sibShareEntry{n, cs}
	}
	return cs
}

// restyleAttrScope restyles e after a change to its style attribute alone,
// and walks its subtree only when the change reaches what the subtree
// inherits: resizing an element leaves everything inside it as it was.
func (eng *StyleEngine) restyleAttrScope(e *El, parent *ComputedStyle) {
	prev := e.lastCS
	cs := computeNode(e.node, eng.sheet, parent)
	eng.styled++
	eng.stats.Cascades++
	eng.stats.Restyled++
	e.styledPass = eng.pass
	e.styledIn = e.elParent
	e.structRel = eng.structRelevant(e.node)
	eng.stampRestyled(e)
	if eng.pointerEventsOnly(e, prev, cs) {
		return
	}
	if !eng.maskOnly(e, prev, cs) {
		eng.applied++
		eng.stats.Applied++
		if eng.scoped && prev != nil && prev != cs && (!reflect.DeepEqual(prev.Counters, cs.Counters) ||
			isListItemDisplay(prev.Display) != isListItemDisplay(cs.Display)) {
			eng.countersChanged = true
		}
		eng.noteContentsFlip(e, prev, cs)
		e.applyComputed(cs)
		if prev != nil && prev != cs && !layoutEqual(prev, cs, true) {
			e.invalidateStyledLayout()
		}
	}
	if prev != nil && (eng.childrenUnaffected(prev, cs) || styleEqual(prev, cs, eqInherit)) {
		return
	}
	// No selector reads the style attribute (markStyleAttr): below e no
	// match changes, only what is inherited — an empty policy, under which
	// a descendant recomputes only when its parent's style is not
	// equivalent to the one it was styled against, and is re-based when
	// that is a custom property it does not read (noteVarChange).
	savedPol, savedRoot := eng.walkPol, eng.walkRoot
	eng.walkPol, eng.walkRoot = nil, e
	if eng.flushIdx != nil {
		eng.walkPol = &invPolicy{}
		eng.noteVarChange(e, parent, parent, prev, cs)
	}
	for _, kid := range e.renderKids() {
		if ke, ok := kid.(*El); ok {
			eng.restyleWalk(ke, cs)
		}
	}
	for k := range e.styleKids {
		eng.restyleWalk(k, cs)
	}
	eng.walkPol, eng.walkRoot = savedPol, savedRoot
	if e.media().inlineSVG != nil {
		e.RefreshInlineSVG()
	}
}

// stampRestyled records, for the container query caches, that e's style
// (and so possibly its subtree's) changed in this flush, and that each
// ancestor holds such a descendant. Container restyling during layout
// manages its own cache and stamps nothing.
func (eng *StyleEngine) stampRestyled(e *El) {
	if eng.containerRestyling || e.node == nil {
		return
	}
	e.node.scopeGen = eng.styleGen
	for p := e; p != nil; p = p.elParent {
		if p.node == nil || p.node.descGen == eng.styleGen {
			break
		}
		p.node.descGen = eng.styleGen
	}
}

// childrenUnaffected reports a style change no child's cascade can see:
// only properties that do not inherit changed, none of which a child
// reads from its parent anyway (its display for blockification and
// flex / grid item-ness, its height for percentage heights, its item
// alignment defaults, its container) or names with `inherit`, and the
// custom properties stand. Blink stops a style recalc at such an element
// the same way (StyleRecalcChange: no inherited difference). A modal's
// `<html style="overflow:hidden; padding-right:15px">` scroll lock must
// not restyle the page.
func (eng *StyleEngine) childrenUnaffected(prev, cs *ComputedStyle) bool {
	if !propTablesEqual(prev.customProps, cs.customProps) {
		return false
	}
	return eng.childrenUnaffectedProps(prev, cs)
}

// childrenUnaffectedProps is childrenUnaffected leaving the custom
// properties aside.
func (eng *StyleEngine) childrenUnaffectedProps(prev, cs *ComputedStyle) bool {
	// An animated color is no declaration (raw holds the cascade's): the
	// children inherit the value it puts in Color.
	if (prev.colorAnimated || cs.colorAnimated) && prev.Color != cs.Color {
		return false
	}
	var inherits map[string]bool
	if ix := eng.invIndex(); ix != nil {
		inherits = ix.inherits
	}
	changed := func(k string) bool { return childVisibleProp(inherits, k) }
	for k, v := range cs.raw {
		if pv, ok := prev.raw[k]; (!ok || pv != v) && changed(k) {
			return false
		}
	}
	for k := range prev.raw {
		if _, ok := cs.raw[k]; !ok && changed(k) {
			return false
		}
	}
	return true
}

// childVisibleProp reports whether a child's computed style can depend on
// its parent's value of property k: inherited, read by the child's
// cascade (childReadsParentProp), a custom property, or the target of an
// `inherit` somewhere in the sheet (inherits, invIndex).
func childVisibleProp(inherits map[string]bool, k string) bool {
	if inherits["all"] || inherits[k] || childReadsParentProp[k] || cssprops.Inherited(k) || strings.HasPrefix(k, "--") {
		return true
	}
	for _, sh := range [...]string{"padding", "margin", "border", "inset", "overflow"} {
		if strings.HasPrefix(k, sh) && inherits[sh] {
			return true
		}
	}
	return false
}

// childReadsParentProp are the non-inherited properties whose parent value
// a child's computed style depends on (compute.go reads parent.Display,
// HeightDefinite, AlignItems, FlexDirection, justify-items, the container).
var childReadsParentProp = map[string]bool{
	"display": true, "height": true, "min-height": true, "max-height": true,
	"block-size": true, "min-block-size": true, "max-block-size": true,
	"align-items": true, "place-items": true, "justify-items": true,
	"flex-direction": true, "flex-flow": true, "-webkit-box-orient": true, "-webkit-box-align": true,
	"container": true, "container-type": true, "container-name": true,
	"writing-mode": true, "direction": true, "all": true,
}

// inheritView returns cs with the element's own box sizes cleared — the
// properties a style attribute most often changes and no descendant
// inherits or resolves against at style time (percentages resolve at
// layout). Two styles equal under it style the subtree alike.
func inheritView(cs *ComputedStyle) *ComputedStyle {
	if cs == nil {
		return nil
	}
	v := *cs
	v.customPropsID, v.restOf = nil, nil
	// The state variants carry the element's sizes as well.
	v.Hover, v.Focus, v.Active, v.FocusVisible = inheritView(cs.Hover), inheritView(cs.Focus), inheritView(cs.Active), inheritView(cs.FocusVisible)
	v.AncestorHover, v.AncestorFocus, v.AncestorActive = inheritView(cs.AncestorHover), inheritView(cs.AncestorFocus), inheritView(cs.AncestorActive)
	v.Width, v.HasWidth, v.Height, v.HasHeight = 0, false, 0, false
	v.WidthPct, v.HeightPct = 0, 0
	v.MinWidth, v.MinHeight, v.MaxWidth, v.MaxHeight = 0, 0, 0, 0
	v.MinWidthPct, v.MinHeightPct, v.MaxWidthPct, v.MaxHeightPct = 0, 0, 0, 0
	// The merged declarations carry them too (children read the parent's
	// only for inherited extension properties, never these).
	v.raw = make(map[string]string, len(cs.raw))
	for k, val := range cs.raw {
		if !boxSizeProp[k] {
			v.raw[k] = val
		}
	}
	return &v
}

var boxSizeProp = map[string]bool{
	"width": true, "height": true, "min-width": true, "min-height": true,
	"max-width": true, "max-height": true,
}

// restyleWalk recomputes and re-applies CSS for e's subtree, top-down so
// inheritance sees resolved parent values. Reuses computeNode — the exact
// cascade + selector matching + inheritance the one-shot Render path uses
// — against each element's backing *Node mirror.
// keptKidStyle is the style child c of the element being applied keeps
// in this walk — the walk below it (restyleWalk) will leave it as it is —
// or nil. Re-arranging an element whose child's inline style changed
// (markStyleAttr) cascaded all its other children again only to build
// the arrangement, though the walk then kept their styles: a video
// player's mask, new every frame, re-cascaded the comment layers beside
// it twenty-five times a second.
func (eng *StyleEngine) keptKidStyle(parentEl, c *El, parent *ComputedStyle) *ComputedStyle {
	pol := eng.applyKidPol
	if pol == nil || eng.applyOf != parentEl || !eng.scoped || eng.mustApply[c] || c.lastCS == nil ||
		c.isTextSeg() || c == eng.walkRoot || pol.hits(c.node) {
		return nil
	}
	if vc := eng.varRebased[parent]; vc != nil && parent != nil && eng.sameInput(c.cascadeParent, vc.old) {
		return nil // the walk rebases it on the new custom properties
	}
	if !eng.parentEquivalent(c.cascadeParent, parent) {
		return nil
	}
	return c.lastCS
}

func (eng *StyleEngine) restyleWalk(e *El, parent *ComputedStyle) {
	// Below a known change (invalidation sets), an element the change
	// cannot restyle keeps its style when what it inherits stands.
	pol := eng.walkPol
	if pol != nil && eng.scoped && e != eng.walkRoot && !eng.mustApply[e] && e.lastCS != nil {
		if e.isTextSeg() {
			if parent == e.lastCS {
				return
			}
			if vc := eng.varRebased[parent]; vc != nil && parent != nil && eng.sameInput(e.lastCS, vc.old) {
				// Its parent changed in custom properties only: text shows none.
				e.cascadeParent, e.lastCS = parent, parent
				e.styledPass, e.styledIn = eng.pass, e.elParent
				return
			}
		} else if !pol.hits(e.node) {
			if vc := eng.varRebased[parent]; vc != nil && parent != nil && eng.sameInput(e.cascadeParent, vc.old) {
				// The parent's custom properties changed and nothing else a
				// child reads: an element that reads none of them keeps its
				// style over the new table.
				if cs := eng.rebaseVars(e, parent, vc); cs != nil {
					eng.stats.Skipped++
					next := *vc
					next.old = e.lastCS
					eng.varRebased[cs] = &next
					e.cascadeParent, e.lastCS = parent, cs
					e.styledPass, e.styledIn = eng.pass, e.elParent
					eng.walkKids(e, cs, eng.childPolicy(e, pol, false))
					return
				}
			} else if eng.parentEquivalent(e.cascadeParent, parent) {
				eng.stats.Skipped++
				if len(pol.sets) == 0 && !eng.dirtyBelow[e] && !slices.Contains(pol.kidsOf, e.node) &&
					(e.node == nil || !slices.Contains(pol.kidsOf, e.node.Parent)) {
					// (A child of a changed list keeps its own style here, but
					// positional rules may select below it: childPolicy.)
					return // nothing below can change
				}
				eng.walkKids(e, e.lastCS, eng.childPolicy(e, pol, false))
				return
			}
		}
	}
	oldParent := e.cascadeParent
	if e == eng.walkRoot {
		oldParent = parent
	}
	e.cascadeParent = parent
	var cs *ComputedStyle
	if e.isTextSeg() {
		cs = parent // text segments match no selectors; pure inheritance
	} else {
		cs = eng.computeMemo(e.node, parent)
		// An active trigger of a layout-changing ancestor-state rule (an
		// open hover menu) styles the element through that rule.
		if e.lay().stateBase != nil {
			e.layMut().stateBase = nil
		}
		if v := e.layoutStateVariant(cs, parent); v != nil {
			e.layMut().stateBase, cs = cs, v
		}
	}
	eng.styled++
	eng.stats.Restyled++
	if eng.mustApply[e] || e.lastCS == nil {
		eng.stampRestyled(e)
	}
	if cs != nil && oldParent != nil {
		// What e inherited before and now: parentEquivalent judges e's
		// children by which of e's own declarations changed only when
		// these are equivalent (childrenUnaffected).
		if eng.styleInputs == nil {
			eng.styleInputs = map[*ComputedStyle][2]*ComputedStyle{}
		}
		in := [2]*ComputedStyle{oldParent, parent}
		if prev, ok := eng.styleInputs[cs]; ok && prev != in {
			in[0] = nil // shared by elements with different inputs: unknown
		}
		eng.styleInputs[cs] = in
	}
	e.styledPass = eng.pass
	e.styledIn = e.elParent
	e.structRel = !e.isTextSeg() && eng.structRelevant(e.node)
	prev := e.lastCS
	if !e.isTextSeg() && e.lay().stateBase == nil {
		eng.noteVarChange(e, oldParent, parent, prev, cs)
	}
	// A scoped walk reaches the whole subtree of what changed, but an
	// element that is not itself dirty and computes the very style it has
	// keeps its widgets as they are (Chrome restyles only what the change
	// invalidates): re-applying rebuilds its inline flow and drops every
	// cached measurement below it, so resizing a panel through its style
	// re-shaped all the text inside, every frame of the drag.
	if eng.scoped && prev != nil && !eng.mustApply[e] && e.ev().onStyle == nil && e.ctl().canvasUser == nil &&
		(eng.stylesEqual(prev, cs) || styleEqual(prev, cs, eqWidget)) &&
		eng.pseudoBoxesUnchanged(e, cs) {
		// An inherited custom-property table may change without changing any
		// resolved declaration here. Keep that table for descendants and
		// future mutations, while preserving this element's measured widgets.
		e.lastCS = cs
		eng.walkKids(e, cs, eng.childPolicy(e, pol, e == eng.walkRoot))
		return
	}
	if prev != cs {
		eng.stampRestyled(e) // its style changed (the equal case kept it above)
	}
	if eng.pointerEventsOnly(e, prev, cs) {
		return
	}
	if eng.interactionOnly(e, prev, cs) || eng.maskOnly(e, prev, cs) {
		eng.walkKids(e, cs, eng.childPolicy(e, pol, e == eng.walkRoot))
		return
	}
	eng.applied++
	eng.stats.Applied++
	eng.noteContentsFlip(e, prev, cs)
	// The policy the walk takes below e: applyComputed asks its children's
	// styles (childStyle), and those the walk will keep it answers with
	// the style they have (keptKidStyle).
	kidPol := eng.childPolicy(e, pol, e == eng.walkRoot)
	savedOf, savedPol := eng.applyOf, eng.applyKidPol
	eng.applyOf, eng.applyKidPol = e, kidPol
	e.applyComputed(cs)
	eng.applyOf, eng.applyKidPol = savedOf, savedPol
	// applyComputed rebuilds widget state straight from cs, partly through
	// plain fields (layout engines, paragraph flags) that don't invalidate
	// on their own. A full Restyle re-measures everything anyway; a scoped
	// one must drop the cached measurements of what it really changed —
	// but only for a change that can move something: a hover color swap
	// stays a repaint.
	if eng.scoped && prev != nil && prev != cs && !layoutEqual(prev, cs, true) {
		e.invalidateStyledLayout()
	}
	eng.walkRender(e, cs, kidPol)
	e.refreshSVGStyles()
	// Portal content declared under this element inherits from it.
	eng.walkStyleKids(e, cs, kidPol)
	if e.media().inlineSVG != nil {
		e.RefreshInlineSVG()
	}
}

// noteContentsFlip records e when a scoped restyle turns it into
// display:contents or back (see contentsFlips).
func (eng *StyleEngine) noteContentsFlip(e *El, prev, cs *ComputedStyle) {
	if eng.scoped && prev != nil && cs != nil && (prev.Display == "contents") != (cs.Display == "contents") {
		eng.contentsFlips = append(eng.contentsFlips, e)
	}
}

// rebuildContentsParents re-applies the box parent of each element in
// contentsFlips, so its layout takes the children flatKids now yields.
func (eng *StyleEngine) rebuildContentsParents() {
	done := map[*El]bool{}
	for _, e := range eng.contentsFlips {
		bp := e.boxParent()
		if bp == nil || bp.lastCS == nil || done[bp] {
			continue
		}
		done[bp] = true
		eng.applied++
		eng.stats.Applied++
		bp.applyComputed(bp.lastCS)
		bp.invalidateStyledLayout()
	}
	eng.contentsFlips = eng.contentsFlips[:0]
}

// pseudoBoxesUnchanged reports whether e's ::before / ::after would come
// out as they are now under cs. An element whose own style stands keeps its
// widgets only if its generated boxes stand too: an ancestor's class can
// switch a descendant's `::after { content }` without touching the
// descendant's own style. Rules that match a pseudo-element but generate
// nothing (`*, ::before, ::after { box-sizing: border-box }`, on most
// sites) leave it alone; generated content built from counters depends on
// the elements before it, so it is always rebuilt.
func (eng *StyleEngine) pseudoBoxesUnchanged(e *El, cs *ComputedStyle) bool {
	if eng.sheet == nil || e.node == nil || e.isTextSeg() {
		return true
	}
	for _, which := range [...]string{"before", "after"} {
		pcs, content, has := pseudoStyleContent(e.node, eng.sheet, which, cs)
		curText, curCS := e.gen().pbText, e.gen().pbCS
		if which == "after" {
			curText, curCS = e.gen().paText, e.gen().paCS
		}
		c := strings.TrimSpace(content)
		if pcs == nil || !has || c == "none" || c == "normal" || pcs.Display == "none" {
			if curCS != nil {
				return false
			}
			continue
		}
		if curCS == nil || strings.Contains(content, "counter") {
			return false
		}
		if unquoteContent(content, e.node) != curText || !eng.stylesEqual(curCS, pcs) {
			return false
		}
	}
	return true
}

// pointerEventsOnly handles a restyle whose only change is pointer-events
// (sites disable hover while scrolling): it moves and paints nothing, so
// hit testing is retargeted and the widgets are kept, instead of
// rebuilding and repainting the subtree on every scroll step. Reports
// whether it handled e (and walked its subtree). Elements with
// pseudo-element rules qualify too: pointer-events cannot change what
// ::before / ::after generate or how they paint.
func (eng *StyleEngine) pointerEventsOnly(e *El, prev, cs *ComputedStyle) bool {
	if !eng.scoped || prev == nil || prev == cs || e.ev().onStyle != nil ||
		e.ctl().canvasUser != nil ||
		(prev.PointerNone == cs.PointerNone && prev.raw["pointer-events"] == cs.raw["pointer-events"]) ||
		!onlyPointerEventsDiffer(prev, cs) {
		return false
	}
	e.lastCS = cs
	applyPointerEvents(e, cs)
	if e.ctl().backing != nil {
		applyPointerEvents(e.ctl().backing, cs)
	}
	if e.media().imgWidget != nil {
		applyPointerEvents(e.media().imgWidget, cs)
	}
	for _, kid := range e.elementKids {
		if ke, ok := kid.(*El); ok {
			eng.inheritPointerEvents(ke, cs)
		}
	}
	for k := range e.styleKids {
		eng.restyleWalk(k, cs)
	}
	return true
}

// maskOnly applies a style that differs from the element's only in its
// mask image — a video site's player cuts the people in the picture out of
// its scrolling comments with a new mask-image for every video frame —
// without rebuilding the element's widgets. The box takes the new mask
// (Box.MaskChanged): when the compositor applies it to layers and the
// frame holds nothing painted through it, nothing is repainted either
// (RFC 0010; cc: only the mask layer is invalidated). The mask does not
// inherit: the caller goes on below as for any change.
func (eng *StyleEngine) maskOnly(e *El, prev, cs *ComputedStyle) bool {
	if !eng.scoped || prev == nil || prev == cs || prev.Mask == nil || cs.Mask == nil ||
		e.ev().onStyle != nil || e.ctl().canvasUser != nil || reflect.DeepEqual(prev.Mask, cs.Mask) {
		return false
	}
	if !styleEqual(prev, cs, eqButMask) {
		return false
	}
	e.lastCS = cs
	if !e.applyMasking(cs) {
		e.Invalidate()
	}
	return true
}

func stripMask(v *ComputedStyle) {
	if v == nil {
		return
	}
	v.Mask = nil
	if len(v.raw) > 0 {
		raw := make(map[string]string, len(v.raw))
		for k, val := range v.raw {
			if !strings.HasPrefix(k, "mask") && !strings.HasPrefix(k, "-webkit-mask") {
				raw[k] = val
			}
		}
		v.raw = raw
	}
	for _, st := range []**ComputedStyle{&v.Hover, &v.Focus, &v.Active, &v.FocusVisible, &v.AncestorHover, &v.AncestorFocus, &v.AncestorActive} {
		if *st != nil {
			c := **st
			*st = &c
			stripMask(*st)
		}
	}
}

// inheritPointerEvents updates a descendant of an element whose only change
// was pointer-events. pointer-events is inherited and feeds no selector, so
// the descendant's cascade is what it was with the inherited flag swapped:
// no need to recompute the subtree's styles on every scroll-time toggle.
// Elements that are dirty for other reasons, declare pointer-events
// themselves or were never styled take the full walk.
func (eng *StyleEngine) inheritPointerEvents(e *El, parent *ComputedStyle) {
	prev := e.lastCS
	if prev == nil || eng.mustApply[e] || e.isTextSeg() || len(e.styleKids) > 0 || e.ev().onStyle != nil || e.ctl().canvasUser != nil {
		eng.restyleWalk(e, parent)
		return
	}
	if _, own := prev.raw["pointer-events"]; own || prev.PointerNone == parent.PointerNone {
		// Its value, and so its whole subtree's, does not follow the
		// change: nothing below here moves.
		return
	}
	eng.styled++
	eng.stats.Restyled++
	e.styledPass = eng.pass
	e.styledIn = e.elParent
	cp := *prev
	cp.PointerNone = parent.PointerNone
	e.lastCS = &cp
	applyPointerEvents(e, &cp)
	if e.ctl().backing != nil {
		applyPointerEvents(e.ctl().backing, &cp)
	}
	if e.media().imgWidget != nil {
		applyPointerEvents(e.media().imgWidget, &cp)
	}
	for _, kid := range e.elementKids {
		if ke, ok := kid.(*El); ok {
			eng.inheritPointerEvents(ke, &cp)
		}
	}
}

// onlyPointerEventsDiffer reports whether a and b differ in nothing but
// pointer-events (computed flag and declaration), ignoring custom-property
// tables like widgetStyleView.
// interactionOnly applies a style that differs from the element's only in
// cursor and user-select — what drag libraries toggle on <html> for the
// whole page (`select-none`, `**:cursor-ew-resize`) at every drag start
// and end — without rebuilding the element's widgets. Both inherit, so
// the walk goes on below.
func (eng *StyleEngine) interactionOnly(e *El, prev, cs *ComputedStyle) bool {
	if !eng.scoped || prev == nil || prev == cs || e.ev().onStyle != nil || e.ctl().canvasUser != nil ||
		prev.Cursor == cs.Cursor && prev.HasCursor == cs.HasCursor && prev.NoSelect == cs.NoSelect {
		return false
	}
	if !styleEqual(prev, cs, eqButInteraction) {
		return false
	}
	e.lastCS = cs
	for _, w := range []qui.Widget{e, e.ctl().backing, e.media().imgWidget} {
		if w != nil && !reflect.ValueOf(w).IsNil() {
			applyCursor(w, cs)
		}
	}
	if prev.NoSelect != cs.NoSelect {
		selectable := !cs.NoSelect && !e.isControlSurface() && e.editableState() == 0
		if e.textLabel != nil {
			e.textLabel.Selectable = selectable
		}
		for _, ib := range e.inlinePool {
			ib.Selectable = selectable
		}
	}
	return true
}

func stripInteraction(v *ComputedStyle) {
	if v == nil {
		return
	}
	v.Cursor, v.HasCursor, v.NoSelect = 0, false, false
	if len(v.raw) > 0 {
		raw := make(map[string]string, len(v.raw))
		for k, val := range v.raw {
			if k != "cursor" && k != "user-select" && k != "-webkit-user-select" {
				raw[k] = val
			}
		}
		v.raw = raw
	}
	for _, st := range []**ComputedStyle{&v.Hover, &v.Focus, &v.Active, &v.FocusVisible, &v.AncestorHover, &v.AncestorFocus, &v.AncestorActive} {
		if *st != nil {
			c := **st
			*st = &c
			stripInteraction(*st)
		}
	}
}

func onlyPointerEventsDiffer(a, b *ComputedStyle) bool {
	return styleEqual(a, b, eqButPointerEvents)
}

func stripPointerEvents(v *ComputedStyle) {
	if v == nil {
		return
	}
	v.PointerNone = false
	if _, ok := v.raw["pointer-events"]; ok {
		raw := make(map[string]string, len(v.raw))
		for k, val := range v.raw {
			if k != "pointer-events" {
				raw[k] = val
			}
		}
		v.raw = raw
	}
	for _, s := range []**ComputedStyle{&v.Hover, &v.Focus, &v.Active, &v.FocusVisible, &v.AncestorHover, &v.AncestorFocus, &v.AncestorActive} {
		stripPointerEvents(*s)
	}
}

// Custom properties only affect widget state through the declarations that
// consume them. Pseudo-element owners still reapply to resolve their content.
func widgetStyleView(cs *ComputedStyle) *ComputedStyle {
	if cs == nil {
		return nil
	}
	v := *cs
	v.customProps, v.restOf = nil, nil
	v.Hover, v.Focus, v.Active, v.FocusVisible = widgetStyleView(cs.Hover), widgetStyleView(cs.Focus), widgetStyleView(cs.Active), widgetStyleView(cs.FocusVisible)
	v.AncestorHover, v.AncestorFocus, v.AncestorActive = widgetStyleView(cs.AncestorHover), widgetStyleView(cs.AncestorFocus), widgetStyleView(cs.AncestorActive)
	return &v
}

// RestyleStats counts the work the style engine did since the last
// ResetStats (RFC 0006 P0; the three counter families of the selectors /
// invalidation audit, step 0):
//
//   - invalidation: Invalidations (dirty marks recorded by a mutation),
//     ScopedFlushes and Scopes (the subtrees those flushes walked), and
//     FullRestyles (whole-document passes);
//   - selector matching / cascade: Restyled (elements a restyle walk
//     reached) and Cascades (selector match + cascade computations; the
//     per-pass memo makes this ≤ Restyled plus the parents' inline-flow
//     lookups);
//   - widgets: Applied (elements whose widgets re-applied a style,
//     including inline-flow rebuilds) and Relayouts (elements whose cached
//     layout a style change dropped).
//
// The counters are plain increments on the hot paths; reading them costs a
// struct copy.
type RestyleStats struct {
	Invalidations int
	ScopedFlushes int
	Scopes        int
	FullRestyles  int
	Restyled      int
	// Skipped counts elements a scoped walk passed over without
	// re-matching (invalidation sets).
	Skipped   int
	Cascades  int
	Applied   int
	Relayouts int
	// SiblingShares counts elements that took an earlier sibling's
	// computed style without a cascade (sibling_share.go).
	SiblingShares int
	// RuleSetInvalidations counts stylesheet changes handled by
	// restyling only what the changed rules can match.
	RuleSetInvalidations int
	// Released counts the elements of removed subtrees returned to the
	// unstyled state (detach_release.go).
	Released int
}

// Sub returns s - o, field by field.
func (s RestyleStats) Sub(o RestyleStats) RestyleStats {
	return RestyleStats{
		Invalidations: s.Invalidations - o.Invalidations,
		ScopedFlushes: s.ScopedFlushes - o.ScopedFlushes,
		Scopes:        s.Scopes - o.Scopes,
		FullRestyles:  s.FullRestyles - o.FullRestyles,
		Restyled:      s.Restyled - o.Restyled,
		Cascades:      s.Cascades - o.Cascades,
		SiblingShares: s.SiblingShares - o.SiblingShares,
		Applied:       s.Applied - o.Applied,
		Relayouts:     s.Relayouts - o.Relayouts,
		Released:      s.Released - o.Released,
	}
}

// Stats returns the restyle counters accumulated since the last ResetStats
// (or since the engine was created).
func (eng *StyleEngine) Stats() RestyleStats { return eng.stats.Sub(eng.statsBase) }

// ResetStats zeroes what Stats reports.
func (eng *StyleEngine) ResetStats() { eng.statsBase = eng.stats }

// Restyle recomputes and re-applies CSS for EVERY element in the tree.
// Every top-level element is its own restyle root: the main body plus any
// portal/dialog subtree mounted into the overlay stack (which the body
// walk can't reach). A portal root linked with SetStyleParent is styled
// by its style parent's walk, inheriting from it; any other root starts
// a fresh inheritance chain (nil parent).
//
// h.Mount calls this once after attach; incremental updates go through
// the scoped flush instead.
func (eng *StyleEngine) Restyle() {
	eng.styleGen++
	eng.fullGen = eng.styleGen
	defer eng.withHasMemo()()
	eng.stats.FullRestyles++
	eng.prepareShadowTrees()
	eng.dirty = nil // a full pass satisfies any pending scoped work
	eng.reflow = nil
	eng.pass++
	eng.eachRoot(func(r *El) bool {
		if r.styleParent == nil {
			if !eng.inDocument(r) {
				// A script's element not (yet) in the document: styled
				// whole when inserted (orphan).
				r.orphan = true
				return true
			}
			eng.restyleWalk(r, nil)
		}
		return true
	})
	// A style-linked root whose parent no walk reached (its declaring
	// subtree detached) still gets styled, from the parent's last style.
	eng.eachRoot(func(r *El) bool {
		if r.styleParent != nil && r.styledPass != eng.pass {
			eng.restyleWalk(r, r.styleParent.lastCS)
		}
		return true
	})
	if eng.root != nil {
		if win := eng.root.Window(); win != nil {
			win.InvalidateLayout()
			win.Invalidate()
		}
	}
}

// invalidateStyledLayout drops the cached layout of an element whose
// computed style changed, and of the internal widgets it built for itself
// (text label, list marker, li content box) — everything up to the next
// child element, which a restyle checks on its own.
func (e *El) invalidateStyledLayout() {
	if e.engine != nil {
		e.engine.stats.Relayouts++
	}
	e.InvalidateLayout()
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		if _, isEl := w.(*El); isEl {
			return
		}
		w.InvalidateLayout()
		if l, ok := w.(interface{ ChildList() []qui.Widget }); ok {
			for _, c := range l.ChildList() {
				walk(c)
			}
		}
	}
	for _, c := range e.ChildList() {
		walk(c)
	}
}

// layoutEqual reports whether a and b lay out the same: equal once every
// property that only affects painting is cleared (layoutViewInto), and
// likewise for each pair of state variants. The list names paint-only
// properties rather than layout ones: a property missing from it costs a
// needless relayout, never a stale size.
//
// It runs for every restyled element and for each ancestor-state variant,
// so it compares in two reused scratch styles instead of copying: the
// recursive copy it replaced allocated 4.6 GB while modelscope.cn booted
// (23% of all allocation), most of it variant copies thrown away unread.
func layoutEqual(a, b *ComputedStyle, variants bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a == b {
		return true
	}
	sc := layoutScratch.Get().(*[2]ComputedStyle)
	layoutViewInto(&sc[0], a)
	layoutViewInto(&sc[1], b)
	eq := reflect.DeepEqual(&sc[0], &sc[1])
	sc[0], sc[1] = ComputedStyle{}, ComputedStyle{} // drop references
	layoutScratch.Put(sc)
	if !eq || !variants {
		return eq
	}
	return layoutEqual(a.Hover, b.Hover, true) && layoutEqual(a.Focus, b.Focus, true) &&
		layoutEqual(a.Active, b.Active, true) && layoutEqual(a.FocusVisible, b.FocusVisible, true) &&
		layoutEqual(a.AncestorHover, b.AncestorHover, true) && layoutEqual(a.AncestorFocus, b.AncestorFocus, true) &&
		layoutEqual(a.AncestorActive, b.AncestorActive, true)
}

var layoutScratch = sync.Pool{New: func() any { return new([2]ComputedStyle) }}

// layoutViewInto writes into v the layout-relevant part of cs: cs with the
// paint-only properties and the state variants cleared.
func layoutViewInto(v, cs *ComputedStyle) {
	*v = *cs
	v.Hidden = false // visibility:hidden keeps its box
	v.Color, v.HasColor, v.ColorOwn = qui.Color{}, false, false
	v.AccentColor, v.HasAccentColor = qui.Color{}, false
	v.ScrollbarThumb, v.ScrollbarTrack, v.HasScrollbarColor = qui.Color{}, qui.Color{}, false
	v.Underline, v.LineThrough, v.Overline = false, false, false
	v.DecorationColor, v.HasDecorationColor = qui.Color{}, false
	v.DecorationStyle, v.DecorationThickness = 0, 0
	v.UnderlineOffset, v.HasUnderlineOffset = 0, false
	v.Background, v.HasBackground, v.BackgroundImageURL = qui.Color{}, false, ""
	v.Gradient = nil
	v.BorderColor, v.SideColors = qui.Color{}, qui.SideColors{}
	v.Radius, v.Corners = 0, qui.CornerRadii{}
	v.OutlineWidth, v.OutlineColor, v.HasOutline = 0, qui.Color{}, false
	v.Shadow, v.HasShadow, v.ExtraShadows = qui.ShadowStyle{}, false, nil
	v.Opacity, v.HasOpacity = 0, false
	v.Transform = nil // transforms move pixels, not boxes
	v.Filter = nil
	v.TextShadows, v.ClipPath, v.Mask, v.BackdropFilter = nil, nil, nil, nil // paint-only
	v.MixBlend = qui.BlendSrcOver
	v.Cursor, v.HasCursor = 0, false
	v.NoSelect, v.PointerNone = false, false
	v.AppRegion = ""
	// The declarations and custom properties are already resolved into the
	// fields above.
	v.raw, v.customProps, v.customPropsID, v.restOf = nil, nil, nil, nil
	v.Hover, v.Focus, v.Active, v.FocusVisible = nil, nil, nil, nil
	v.AncestorHover, v.AncestorFocus, v.AncestorActive = nil, nil, nil
}

// Web reports the engine's web-compatibility mode.
func (eng *StyleEngine) Web() bool { return eng.web }

// SetWeb switches the engine's web-compatibility mode; call it before
// the first styling (it does not restyle).
func (eng *StyleEngine) SetWeb(on bool) { eng.web = on }

// web reports the web-compatibility mode of the element's document.
func (e *El) web() bool {
	if e != nil && e.engine != nil {
		return e.engine.web
	}
	return webCompat
}

// nodeWeb reports the web-compatibility mode of n's document: its live
// element's engine, else (a one-shot render) the process default.
func nodeWeb(n *Node) bool {
	for p := n; p != nil; p = p.Parent {
		if p.live != nil && p.live.engine != nil {
			return p.live.engine.web
		}
	}
	return webCompat
}

// walkKids restyles e's children (render kids, then portal content) under
// policy pol; the previous policy is restored afterwards.
func (eng *StyleEngine) walkKids(e *El, cs *ComputedStyle, pol *invPolicy) {
	eng.walkRender(e, cs, pol)
	eng.walkStyleKids(e, cs, pol)
}

func (eng *StyleEngine) walkRender(e *El, cs *ComputedStyle, pol *invPolicy) {
	saved := eng.walkPol
	eng.walkPol = pol
	for _, kid := range e.renderKids() {
		if ke, ok := kid.(*El); ok {
			eng.restyleWalk(ke, cs)
		}
	}
	eng.walkPol = saved
}

func (eng *StyleEngine) walkStyleKids(e *El, cs *ComputedStyle, pol *invPolicy) {
	saved := eng.walkPol
	eng.walkPol = pol
	for k := range e.styleKids {
		eng.restyleWalk(k, cs)
	}
	eng.walkPol = saved
}
