package htmlcss

import (
	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"strings"
	"sync"
	"unsafe"

	"github.com/qizhanchan/qui"
)

// Extension points: custom elements backed by native widgets, custom CSS
// properties, a per-element style hook, and style-aware canvas painting.

// ElementDef defines a custom element tag. The element hosts the widget
// Create returns as its content — like <canvas> hosting a widget — so it
// takes classes, box styling, margins and flex/grid placement like any
// element and participates in selectors (:nth-child, +, ~).
type ElementDef struct {
	// Create builds the backing widget once per element.
	Create func(el *El) qui.Widget
	// Apply runs after every restyle with the element's computed style —
	// the place to map CSS (color, custom properties) onto the widget's
	// own setters. Optional.
	Apply func(el *El, w qui.Widget, cs *ComputedStyle)
	// NaturalSize, when set, makes the element a replaced element sized
	// like <img> (CSS 2.1 § 10.3.2 / 10.6.2): its intrinsic size and ratio
	// come from here (a <video>'s frame size), and a declared width or
	// height scales the other by that ratio. ok=false falls back to the
	// widget's own measure. Call El.NaturalSizeChanged when it changes.
	// Optional.
	NaturalSize func(el *El, w qui.Widget) (size qui.Size, ok bool)
	// AttrChanged runs after an attribute of the element changed (set or
	// removed) once its widget exists — a <video> reloading on a new src.
	// Optional.
	AttrChanged func(el *El, w qui.Widget, name string)
}

// NaturalSizeChanged tells the engine a custom element's NaturalSize
// answer changed (a video's metadata arrived): its box is re-measured.
func (e *El) NaturalSizeChanged() {
	if e == nil {
		return
	}
	e.InvalidateLayout()
	if e.engine != nil {
		e.engine.markReflow(e)
	}
}

// Resources returns the host's resource loader (Options.Resources), or
// nil. Element extensions type-assert it for loaders of their own kind
// (a media loader for <video>).
func (eng *StyleEngine) Resources() ResourceLoader {
	if eng == nil {
		return nil
	}
	return eng.opts.Resources
}

// attrChanged notifies a custom element's AttrChanged hook.
func (e *El) attrChanged(name string) {
	if e.isCanvas() && (name == "width" || name == "height") {
		e.markDirty() // the intrinsic size changed
	}
	if e.ctl().canvasUser == nil {
		return
	}
	if def, ok := lookupElement(e.tag); ok && def.AttrChanged != nil {
		def.AttrChanged(e, e.ctl().canvasUser, name)
	}
}

var (
	registryMu   sync.RWMutex
	elementDefs  = map[string]ElementDef{}
	propertyDefs = map[string]PropertyDef{}
)

// RegisterElement makes tag (lower-case, conventionally with a dash:
// "x-chart") a custom element. Register at init time; a later
// registration of the same tag replaces the earlier one.
func RegisterElement(tag string, def ElementDef) {
	registryMu.Lock()
	defer registryMu.Unlock()
	elementDefs[strings.ToLower(tag)] = def
}

func lookupElement(tag string) (ElementDef, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	d, ok := elementDefs[tag]
	return d, ok
}

// PropertyDef describes a custom CSS property registered with
// RegisterProperty.
type PropertyDef struct {
	// Inherited properties flow from parent to child like `color`.
	Inherited bool
	// Initial is the value when nothing declares it.
	Initial string
	// Syntax is the registered syntax (css-properties-values-api-1 §5),
	// "" or "*" for any value. A declared value that does not match it is
	// invalid at computed-value time.
	Syntax string
}

// RegisterProperty declares a custom CSS property (any name, e.g.
// "chart-line-width"; it needs no `--` prefix). Its declared, inherited or
// initial value is readable with ComputedStyle.Property — typically from an
// ElementDef.Apply or El.SetOnStyle hook that feeds a native setter.
// Register at init time.
func RegisterProperty(name string, def PropertyDef) {
	registryMu.Lock()
	defer registryMu.Unlock()
	propertyDefs[strings.ToLower(name)] = def
}

// inheritRegisteredProps resolves registered properties for one element:
// an inherited property nobody declared takes the parent's value, and the
// CSS-wide keywords on any registered property resolve the way they do on
// built-in ones — `inherit` to the parent's value (or Initial at the root),
// `initial` to the registered Initial, `unset` / `revert` to inherit for
// an inherited property and Initial otherwise.
func inheritRegisteredProps(m map[string]string, parent *ComputedStyle) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	parentValue := func(name string) (string, bool) {
		if parent == nil {
			return "", false
		}
		v, ok := parent.raw[name]
		return v, ok
	}
	for name, def := range propertyDefs {
		v, declared := m[name]
		if !declared {
			if def.Inherited {
				if pv, ok := parentValue(name); ok {
					m[name] = pv
				}
			}
			continue
		}
		kw := strings.ToLower(strings.TrimSpace(v))
		if kw == "unset" || kw == "revert" {
			kw = "initial"
			if def.Inherited {
				kw = "inherit"
			}
		}
		switch kw {
		case "inherit":
			if pv, ok := parentValue(name); ok {
				m[name] = pv
			} else {
				m[name] = def.Initial
			}
		case "initial":
			m[name] = def.Initial
		}
	}
}

// Property returns a property's computed value as written in CSS (after
// var() substitution): a declared value, an inherited one for a registered
// inherited property, or a registered property's Initial. Works for any
// property name, built-in ones included.
func (cs *ComputedStyle) Property(name string) string {
	if cs == nil {
		return ""
	}
	name = strings.ToLower(name)
	if v, ok := cs.raw[name]; ok {
		return v
	}
	registryMu.RLock()
	defer registryMu.RUnlock()
	return propertyDefs[name].Initial
}

// Var returns a custom property's value (`--accent`, or "accent").
func (cs *ComputedStyle) Var(name string) string {
	if cs == nil {
		return ""
	}
	if !strings.HasPrefix(name, "--") {
		name = "--" + name
	}
	v, _ := cs.customProps.get(name)
	return v
}

// ColorVar parses a custom property as a color (ok false when unset or
// not a color).
func (cs *ComputedStyle) ColorVar(name string) (qui.Color, bool) {
	v := cs.Var(name)
	if v == "" {
		return qui.Color{}, false
	}
	return parseColor(v)
}

// SetUserData attaches an arbitrary value to the element under key (nil
// removes it) — for host layers and apps that need per-element state
// without a side map.
func (e *El) SetUserData(key string, v any) {
	if v == nil {
		delete(e.ev().userData, key)
		return
	}
	if e.ev().userData == nil {
		e.evMut().userData = map[string]any{}
	}
	e.ev().userData[key] = v
}

// UserData returns the value stored by SetUserData.
func (e *El) UserData(key string) any { return e.ev().userData[key] }

// ComputedStyle returns the element's last computed style (nil before its
// first restyle).
func (e *El) ComputedStyle() *ComputedStyle { return e.lastCS }

// ComputedStyleForState resolves the current CSS cascade, combining the host's
// DOM hover/focus targets (including folded inline elements) with retained
// widget and ancestor/sibling trigger state. Pass nil targets for native-only
// state. ComputedStyle keeps the resting retained style used by layout.
func (e *El) ComputedStyleForState(hover, focus *El) *ComputedStyle {
	if e.lastCS == nil || e.engine == nil || e.engine.sheet == nil || e.node == nil {
		return e.lastCS
	}
	// Scripts ask for one ancestor after another (a positioning library
	// walking up for scroll parents), and each answer resolves the whole
	// chain above: remember the answers while nothing can change them —
	// the same style generation, hover / focus and state epoch (the host
	// starts an epoch per task; the elements' own pressed / hovered flags
	// change only between tasks).
	eng := e.engine
	if eng.stateEpoch == 0 {
		// The host does not mark its tasks: no memo.
		var resolve func(*El) *ComputedStyle
		resolve = func(el *El) *ComputedStyle {
			if el.engine == nil || el.engine.sheet == nil || el.node == nil {
				return el.lastCS
			}
			return resolveState(el, hover, focus, resolve)
		}
		return resolve(e)
	}
	key := stateMemoKey{gen: eng.styleGen, epoch: eng.stateEpoch, hover: hover, focus: focus}
	if eng.stateMemo == nil || eng.stateMemoKey != key {
		eng.stateMemo, eng.stateMemoKey = map[*El]*ComputedStyle{}, key
	}
	var resolve func(*El) *ComputedStyle
	resolve = func(el *El) *ComputedStyle {
		if el.engine == nil || el.engine.sheet == nil || el.node == nil {
			return el.lastCS
		}
		if el.engine != eng {
			return resolveState(el, hover, focus, resolve)
		}
		if cs, ok := eng.stateMemo[el]; ok {
			return cs
		}
		// A new task, the same styles: the answer of an earlier task holds
		// when the interaction state the cascade would see is the same and
		// the parent resolves to the same style (stateKept). A player's
		// timers ask for the computed style of the same elements task after
		// task; each answer used to run the cascade for the element and
		// every ancestor — 65 MB of declarations parsed per second on
		// Bilibili's bullet comments.
		var parent *ComputedStyle
		if p := el.inheritParent(); p != nil {
			parent = resolve(p)
		}
		sig := stateSig(el, hover, focus)
		if eng.stateKeptSheet != eng.sheet || len(eng.stateKept) > 4096 {
			eng.stateKept, eng.stateKeptSheet = map[*El]keptStateStyle{}, eng.sheet
		}
		var cs *ComputedStyle
		if k, ok := eng.stateKept[el]; ok && k.sig == sig && k.parent == parent && k.pass == el.styledPass {
			cs = k.cs
		} else {
			cs = resolveState(el, hover, focus, resolve)
			eng.stateKept[el] = keptStateStyle{sig: sig, parent: parent, pass: el.styledPass, cs: cs}
		}
		eng.stateMemo[el] = cs
		return cs
	}
	return resolve(e)
}

// keptStateStyle is an element's ComputedStyleForState answer: valid for
// the same interaction state (sig) under the same resolved parent style
// while the element is not restyled (pass: its styledPass then) and the
// sheet stands. Not per style generation: a page that restyles something
// every frame (a video player's comments and mask) made every answer
// stale every frame, and its timers read the computed style of the same
// cards again and again — the cascade for each and every ancestor, half a
// gigabyte of declarations parsed a minute on Bilibili.
type keptStateStyle struct {
	sig    uint64
	parent *ComputedStyle
	pass   int
	cs     *ComputedStyle
}

// stateSig hashes the interaction state resolveState would hand the
// cascade for el: the hover and focus chains, and the hovered / focused /
// pressed flags of el, its ancestors and its state triggers — in the order
// resolveState collects them.
func stateSig(el *El, hover, focus *El) uint64 {
	h := uint64(14695981039346656037)
	mix := func(v uint64) { h = (h ^ v) * 1099511628211 }
	ptr := func(n *Node) { mix(uint64(uintptr(unsafe.Pointer(n)))) }
	for p := hover; p != nil; p = p.inheritParent() {
		ptr(p.node)
	}
	mix(1)
	for p := focus; p != nil; p = p.inheritParent() {
		ptr(p.node)
	}
	mix(2)
	flags := func(p *El) {
		var f uint64
		if p.Hovering() {
			f |= 1
		}
		if p.focusWithin() {
			f |= 2
		}
		if p.Focused() {
			f |= 4
		}
		if p.Pressed() {
			f |= 8
		}
		if f != 0 {
			ptr(p.node)
			mix(f)
		}
	}
	for p := el; p != nil; p = p.inheritParent() {
		flags(p)
	}
	mix(3)
	for _, trigger := range el.lay().stateTriggers {
		flags(trigger.el)
	}
	if el.FocusVisibleNow() {
		mix(4)
	}
	return h
}

// InvalidateStateStyles starts a new epoch for ComputedStyleForState's
// memo, and turns the memo on: a host that calls it must call it whenever
// elements' interaction states may have changed without a restyle — at
// the start of every task.
func (eng *StyleEngine) InvalidateStateStyles() { eng.stateEpoch++ }

type stateMemoKey struct {
	gen, epoch   uint64
	hover, focus *El
}

// resolveState is el's style with the interaction state of hover / focus
// and the elements' own pressed / hovered / focused flags applied.
func resolveState(el *El, hover, focus *El, resolve func(*El) *ComputedStyle) *ComputedStyle {
	{
		var parent *ComputedStyle
		if p := el.inheritParent(); p != nil {
			parent = resolve(p)
		}
		var st selectorState
		for p := hover; p != nil; p = p.inheritParent() {
			st.hoverNodes = append(st.hoverNodes, p.node)
		}
		if focus != nil {
			st.focusedNodes = append(st.focusedNodes, focus.node)
		}
		for p := focus; p != nil; p = p.inheritParent() {
			st.focusNodes = append(st.focusNodes, p.node)
		}
		addState := func(p *El) {
			if p.Hovering() {
				st.hoverNodes = append(st.hoverNodes, p.node)
			}
			if p.focusWithin() {
				st.focusNodes = append(st.focusNodes, p.node)
			}
			if p.Focused() {
				st.focusedNodes = append(st.focusedNodes, p.node)
			}
			if p.Pressed() {
				st.activeNodes = append(st.activeNodes, p.node)
			}
		}
		for p := el; p != nil; p = p.inheritParent() {
			addState(p)
		}
		for _, trigger := range el.lay().stateTriggers {
			addState(trigger.el)
		}
		st.hover = nodeIn(st.hoverNodes, el.node)
		st.focus = nodeIn(st.focusedNodes, el.node)
		st.focusWithin = nodeIn(st.focusNodes, el.node)
		st.active = nodeIn(st.activeNodes, el.node)
		st.focusVisible = el.FocusVisibleNow()
		return interpret(el.node, mergedDeclsRest(el.node, el.engine.sheet, st, nil, false, parent), parent, el.engine.sheet.FontFamilies)
	}
}

// SetOnStyle registers fn to run after every restyle of the element with
// its computed style — map CSS onto native setters, read a --var.
func (e *El) SetOnStyle(fn func(cs *ComputedStyle)) { e.evMut().onStyle = fn }

// SetOnLayout installs fn to run after every layout of the element, once its
// own Bounds() and those of all its descendants — including out-of-flow
// (position:absolute) ones laid out inside it — are final. It is the hook
// for decisions that depend on measured geometry (how many toolbar groups
// fit). fn runs inside the layout pass, so it must not mutate the tree
// synchronously: defer any change with Window().AfterLayout, which lays out
// again before the frame paints. nil removes it.
func (e *El) SetOnLayout(fn func(*El)) { e.evMut().onLayout = fn }

func (e *El) runStyleHooks(cs *ComputedStyle) {
	if cs == nil {
		return
	}
	e.applyPopupColors()
	e.applyScrollbarColors(cs)
	if e.engine != nil && e.engine.root == e {
		e.engine.applyTooltipStyle()
	}
	if def, ok := lookupElement(e.tag); ok && def.Apply != nil && e.ctl().canvasUser != nil {
		def.Apply(e, e.ctl().canvasUser, cs)
	}
	if e.ev().onStyle != nil {
		e.ev().onStyle(cs)
	}
}

// SetHostedWidget makes any element host w as its content, the way
// <canvas> does with SetCanvas: the element keeps its tag, classes and box
// styling, sizes from CSS width/height (or w's own measure), and w paints
// and handles events inside it. reactive/html's Leaf uses it.
func (e *El) SetHostedWidget(w qui.Widget) {
	e.ctlMut().hostsWidget = w != nil
	e.ctlMut().canvasUser = w
	if e.ctl().canvasDraw != nil {
		e.ctlMut().canvasDraw = nil
	}
	e.markDirty()
}

// HostedWidget returns the widget set by SetHostedWidget / SetCanvas or a
// custom element's backing widget.
func (e *El) HostedWidget() qui.Widget { return e.ctl().canvasUser }

// CanvasContext is what a style-aware canvas paint callback receives.
type CanvasContext struct {
	// Bounds is the canvas region.
	Bounds qui.Rect
	// Style is the element's computed style: Color, FontSize, Var(...).
	Style *ComputedStyle
	// Color and Font are the element's text color and font, ready to use.
	Color qui.Color
	Font  qui.Font
}

// SetCanvasPaint is SetCanvasDraw with the element's computed style handed
// to the callback, so drawing follows the stylesheet (and a dark theme):
// stroke in ctx.Color, read ctx.Style.Var("series-1").
func (e *El) SetCanvasPaint(fn func(cv qui.Canvas, ctx CanvasContext)) {
	if fn == nil {
		e.SetCanvasDraw(nil)
		return
	}
	e.SetCanvasDraw(func(cv qui.Canvas, b qui.Rect) {
		ctx := CanvasContext{Bounds: b, Style: e.lastCS}
		if e.lastCS != nil {
			ctx.Color = e.lastCS.Color
			ctx.Font = fontFrom(e.lastCS)
		}
		fn(cv, ctx)
	})
}

// hostFillLayout lays a hosted widget over the element's whole content box
// and measures the element by the widget — a replaced element at 100%.
type hostFillLayout struct{}

func (hostFillLayout) Apply(children []qui.Widget, b qui.Rect) {
	for _, c := range children {
		c.Layout(b)
	}
}

func (hostFillLayout) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	var out qui.Size
	for _, c := range children {
		s := qui.MeasureConstrained(c, avail)
		out.W = max(out.W, s.W)
		out.H = max(out.H, s.H)
	}
	return out
}

// adoptHostedFlex lets a hosted widget that sizes itself with flex grow
// (SetFlex on the widget, the native-tree idiom) keep doing so through its
// host element, unless the stylesheet sets the element's flex.
func (e *El) adoptHostedFlex(cs *ComputedStyle) {
	w := e.ctl().canvasUser
	if w == nil {
		return
	}
	for _, p := range []string{"flex", "flex-grow"} {
		if _, ok := cs.raw[p]; ok {
			return
		}
	}
	grow := qui.FlexItemOf(w).Grow
	if st := w.Style(); st != nil && st.Grow > grow {
		grow = st.Grow
	}
	if grow > 0 {
		e.Style().Grow = grow
	}
}

// cssWideKeyword reports the CSS-wide keyword a value is, or "".
func cssWideKeyword(v string) string {
	switch kw := strings.ToLower(strings.TrimSpace(v)); kw {
	case "inherit", "initial", "unset", "revert", "revert-layer", "revert-rule":
		return kw
	}
	return ""
}

// inheritedBuiltins are the inherited properties interpret copies from
// the parent's computed style when they are absent (an engine fact, not
// metadata: cssprops.Inherited is the property table).
var inheritedBuiltins = map[string]bool{
	"color": true, "font-size": true, "font-weight": true, "font-style": true,
	"font-family": true, "line-height": true, "text-align": true,
	"letter-spacing": true, "word-spacing": true, "text-indent": true,
	"white-space": true, "text-transform": true, "visibility": true,
	"text-wrap": true, "text-wrap-mode": true, "text-wrap-style": true,
	"cursor": true, "list-style-type": true, "accent-color": true,
	"direction": true, "user-select": true,
	"font-variant-ligatures": true, "font-feature-settings": true,
	"font-variant-caps": true, "font-variant-numeric": true, "font-variant-east-asian": true,
	"font-variant-position": true, "font-kerning": true, "font-variation-settings": true, "font-stretch": true,
}

// initialValue is a property's initial value as declaration text: the
// engine's own spelling where it has one (builtinInitial), else the
// spec's (cssprops.InitialValue).
func initialValue(prop string) (string, bool) {
	if v, ok := builtinInitial[prop]; ok {
		return v, true
	}
	return cssprops.InitialValue(prop)
}

// builtinInitial is the initial value of the built-in properties whose
// initial value differs from what interpret assumes when the property is
// simply absent (an inherited property would otherwise keep the parent's
// value; display would fall back to the tag's UA default).
var builtinInitial = map[string]string{
	"color": "#000000", "font-size": "16px", "font-weight": "400",
	"font-style": "normal", "line-height": "normal", "text-align": "start",
	"letter-spacing": "normal", "word-spacing": "normal", "text-indent": "0",
	"white-space": "normal", "text-transform": "none", "visibility": "visible",
	"text-wrap": "wrap", "text-wrap-mode": "wrap", "text-wrap-style": "auto",
	"list-style-type": "disc", "display": "inline",
	"background": "transparent", "background-color": "transparent",
	"font-variant-ligatures": "normal", "font-feature-settings": "normal",
	"font-variant-caps": "normal", "font-variant-numeric": "normal", "font-variant-east-asian": "normal",
	"font-variant-position": "normal", "font-kerning": "auto", "font-variation-settings": "normal", "font-stretch": "normal",
}

// resolveCSSWideKeywords applies inherit / initial / unset / revert on
// built-in properties (registered ones are handled by
// inheritRegisteredProps): inherit takes the parent's value, initial the
// property's initial value, and unset / revert inherit an inherited
// property and reset any other (revert approximated as unset). A keyword
// mixed with other tokens (`border-top: 3px solid inherit`) makes the
// declaration invalid, so it is dropped — the browser behavior.
func resolveCSSWideKeywords(m map[string]string, parent *ComputedStyle) {
	for prop, v := range m {
		if cssWideKeyword(v) == "inherit" && parent != nil {
			// The parent set this very shorthand: inherit its value (and
			// any longhand it set on top) rather than splitting it, which
			// only some shorthands support (background does not).
			if pv, ok := parent.raw[prop]; ok && cssWideKeyword(pv) == "" && len(shorthandLonghands[prop]) > 0 {
				m[prop] = absolutizeLengths(pv, unitsEm, &unitContext{em: parent.FontSize})
				for _, lh := range shorthandLonghands[prop] {
					if lv, ok := parent.raw[lh]; ok && cssWideKeyword(lv) == "" {
						if cur, set := m[lh]; !set || cur == v {
							m[lh] = absolutizeLengths(lv, unitsEm, &unitContext{em: parent.FontSize})
						}
					}
				}
				continue
			}
		}
		if cssWideKeyword(v) != "" {
			if lhs := shorthandLonghands[prop]; len(lhs) > 0 {
				for _, lh := range lhs {
					setIfAbsent(m, lh, v)
				}
				// The longhands carry it now; a shorthand left in place
				// would resolve on its own (`background: inherit` → the
				// initial background when the parent set longhands) and
				// override them.
				delete(m, prop)
			}
		}
	}
	for prop, v := range m {
		if strings.HasPrefix(prop, "--") {
			continue
		}
		kw := cssWideKeyword(v)
		if kw == "" {
			if fields := strings.Fields(v); len(fields) > 1 {
				for _, f := range fields {
					if cssWideKeyword(f) != "" {
						delete(m, prop)
						break
					}
				}
			}
			continue
		}
		if kw == "unset" || kw == "revert" || kw == "revert-layer" || kw == "revert-rule" {
			// The cascade already rolled the revert keywords back; one that
			// reached here reverted past every origin, which is unset
			// (css-cascade-5 §7.3.3).
			kw = "initial"
			if inheritedBuiltins[prop] || cssprops.Inherited(prop) {
				kw = "inherit"
			}
		}
		switch kw {
		case "inherit":
			if inheritedBuiltins[prop] {
				// interpret copies the computed value, not the parent's raw
				// relative expression (which would resolve a second time).
				delete(m, prop)
				continue
			}
			if parent != nil {
				// inherit takes the parent's computed value (css-cascade-5
				// §7.3.1): its lengths are absolute — the parent's raw
				// value already has every other relative unit resolved,
				// em is the parent's font size — so a child never
				// re-resolves them against its own font.
				if pv, ok := parent.raw[prop]; ok && cssWideKeyword(pv) == "" {
					if cv, ok := parent.rawCurrent[prop]; ok {
						pv = cv // currentcolor inherits as the keyword
					}
					m[prop] = absolutizeLengths(pv, unitsEm, &unitContext{em: parent.FontSize})
					continue
				}
				// The parent may have set it through a shorthand.
				if v, ok := parentLonghand(parent, prop); ok {
					m[prop] = absolutizeLengths(v, unitsEm, &unitContext{em: parent.FontSize})
					continue
				}
				// The parent's display came from its tag's defaults, not
				// a declaration: inherit its computed value.
				if prop == "display" && parent.Display != "" {
					m[prop] = parent.Display
					continue
				}
			}
			if iv, ok := initialValue(prop); ok {
				// The parent's (absent) value is its initial value
				// computed for the parent: currentColor is its color.
				if parent != nil && strings.EqualFold(iv, "currentcolor") {
					iv = colorCSS(parent.Color)
				}
				m[prop] = iv
			} else {
				delete(m, prop)
			}
		case "initial":
			if iv, ok := initialValue(prop); ok {
				m[prop] = iv
			} else {
				delete(m, prop) // absent is the initial value
			}
		}
	}
}

// parentLonghand reads a longhand the parent set through a shorthand.
func parentLonghand(parent *ComputedStyle, prop string) (string, bool) {
	for _, sh := range shorthandsOf[prop] {
		if pv, ok := parent.raw[sh]; ok && cssWideKeyword(pv) == "" {
			if v, ok := longhandFromShorthand(sh, pv, prop); ok {
				return v, true
			}
		}
	}
	return "", false
}
