package htmlcss

// DOM inspection surface: an HTML/DevTools-shaped projection of a live
// htmlcss element tree, for the HTML-level agent debugging layer.
//
// The widget-level agent (root qui: accessibility tree + widget-selector
// grammar + actions) addresses the RENDERED widget tree — which, for an
// htmlcss/reactive app, diverges from the HTML the developer wrote:
// inline runs fold into InlineBox atoms, form controls render through
// backing widgets, overflow hosts a ScrollView, <li> becomes a
// [marker|content] row. Debugging business UI against that tree means
// re-deriving the DOM↔widget mapping by hand, and there is no way to see
// the class list or the computed CSS — the two things HTML debugging most
// needs.
//
// This file projects the same live tree back into a DOM the way a browser
// DevTools "Elements" panel shows it, addressable with real CSS selectors
// (class, tag, combinators — matched against each El's retained *Node
// mirror using the engine's own selector matcher) and enriched with the
// computed style + matched-rule provenance the engine already retains
// (El.lastCS + the StyleEngine stylesheet). It is additive: the widget
// layer is unchanged and remains the tool for low-level render debugging.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/qizhanchan/qui"
)

// DOMNode is one element in the projected DOM tree — the DevTools
// "Elements" view of a live El. Plumbing widgets (InlineBox, ScrollView,
// backing controls, marker labels) are collapsed away: a DOMNode maps
// 1:1 to an htmlcss element.
type DOMNode struct {
	// NodeID is the element's process-wide identity — its widget's NodeID,
	// so a DOM node and the AX node for the same element share it.
	NodeID  qui.NodeID        `json:"nodeId"`
	Path    string            `json:"path"`         // positional path, e.g. "div/ul/li[2]"
	Tag     string            `json:"tag"`          // element tag, or "#text" / "#document"
	ID      string            `json:"id,omitempty"` // id attribute
	Classes []string          `json:"classes,omitempty"`
	Attrs   map[string]string `json:"attrs,omitempty"` // remaining attrs (id/class/style excluded)
	Text    string            `json:"text,omitempty"`  // own text content (leaf / #text)
	Role    string            `json:"role,omitempty"`
	Display string            `json:"display,omitempty"` // computed display
	State   string            `json:"state,omitempty"`   // AX state bits (focused/disabled/checked/…)
	Bounds  qui.Rect          `json:"bounds"`
	Visible bool              `json:"visible"`
	Layer   string            `json:"layer,omitempty"` // "root" | "overlay[N]" | "modal[N]"
	// TextState is present for <input>/<textarea>: caret / selection / IME
	// preedit / undo availability, read from the backing edit widget — so
	// input behavior is debuggable at the HTML level.
	TextState *qui.TextState `json:"textState,omitempty"`
	// Options is present for <select>: the option set + current selection,
	// read from the backing choice widget — so the choices are inspectable
	// at the HTML level without opening the dropdown.
	Options  []qui.AXOption `json:"options,omitempty"`
	Children []*DOMNode     `json:"children,omitempty"`

	// el is the live element behind this node, used by Query matching,
	// Styles resolution and action targeting. Not serialized.
	el *El
	// ax is the AX node the projection read structure from.
	ax *qui.AXNode
}

// DOMTree is the projected DOM for a window: the main document plus one
// synthetic document fragment per overlay (dialog / portal).
type DOMTree struct {
	Root             *DOMNode   `json:"root"`
	Overlays         []*DOMNode `json:"overlays,omitempty"`
	DevicePixelRatio float32    `json:"devicePixelRatio"`
	WindowSize       qui.Rect   `json:"windowSize"`
}

// InspectWindow projects the window's live htmlcss element tree into a
// DOMTree. It walks the accessibility tree (the single source of truth
// for structure, bounds, state and overlays) and keeps only the El
// nodes, reparenting El descendants across any non-El plumbing to their
// nearest El ancestor. Windows with no htmlcss content yield a tree
// whose #document root simply has no children.
//
// The projection is built on the UI goroutine (it reads live elements), so
// the returned tree is a safe snapshot to serialize. Query, Styles and
// ResolveWidget read the live elements again: run those through
// InspectWindowDo instead when calling off the UI goroutine.
func InspectWindow(w *qui.Window) *DOMTree {
	var out *DOMTree
	_ = InspectWindowDo(w, func(t *DOMTree) error { out = t; return nil })
	if out == nil {
		return &DOMTree{} // the loop never answered (timeout)
	}
	return out
}

// InspectWindowDo builds the window's DOMTree and calls fn with it, both on
// the UI goroutine, so fn may Query / Styles / ResolveWidget safely from an
// HTTP handler. Returns fn's error, or the window's if the job never ran.
func InspectWindowDo(w *qui.Window, fn func(*DOMTree) error) error {
	if w == nil {
		return fn(&DOMTree{})
	}
	return w.RunSynced(func() error { return fn(inspectWindow(w)) })
}

func inspectWindow(w *qui.Window) *DOMTree {
	return projectTree(w, w.AccessibilityTree())
}

// projectTree builds the DOMTree from an already-captured AX tree (UI
// goroutine: it reads live elements).
//
// Structure comes from the element tree itself (RFC 0008 decision 5): the
// AX tree only locates each document in the window — the first element on
// an AX path is a document's root, and an element found below a non-El
// widget inside another element (an <iframe>'s content document) is a
// nested one — and lends each element its role, state, bounds and
// visibility. So the DOM shows what the AX tree leaves out: <head> and
// its <style>/<script>/<link>, comments, display:none and
// visibility:hidden subtrees, and text as the source (scripts) has it.
func projectTree(w *qui.Window, ax *qui.AccessibilityTree) *DOMTree {
	out := &DOMTree{
		DevicePixelRatio: ax.DevicePixelRatio,
		WindowSize:       qui.Rect{X: ax.WindowSize.X, Y: ax.WindowSize.Y, W: ax.WindowSize.W, H: ax.WindowSize.H},
	}
	idx := map[qui.NodeID]*qui.AXNode{}
	var index func(n *qui.AXNode)
	index = func(n *qui.AXNode) {
		if n == nil {
			return
		}
		idx[n.NodeID] = n
		for _, c := range n.Children {
			index(c)
		}
	}
	index(ax.Root)
	for _, ov := range ax.Overlays {
		index(ov)
	}
	built := map[*El]*DOMNode{}
	out.Root = &DOMNode{NodeID: w.DocumentNodeID(), Tag: "#document", Layer: "root", Visible: true}
	out.Root.Children = domForest(ax.Root, "root", idx, built)
	assignPaths(out.Root, "")
	for _, ov := range ax.Overlays {
		layer := ov.Layer
		frag := &DOMNode{NodeID: qui.WidgetSyntheticNodeID(ov.Widget(), "#document-fragment"), Tag: "#document-fragment", Layer: layer, Visible: true}
		frag.Children = domForest(ov, layer, idx, built)
		assignPaths(frag, "")
		out.Overlays = append(out.Overlays, frag)
	}
	return out
}

// domForest walks an AX subtree for the documents in it: each element not
// yet projected starts one (projectElTree), attached under the element
// whose subtree the walk is in — or returned as a root.
func domForest(ax *qui.AXNode, layer string, idx map[qui.NodeID]*qui.AXNode, built map[*El]*DOMNode) []*DOMNode {
	var roots []*DOMNode
	var walk func(n *qui.AXNode, parent *DOMNode)
	walk = func(n *qui.AXNode, parent *DOMNode) {
		if n == nil {
			return
		}
		cur := parent
		if el, ok := n.Widget().(*El); ok {
			if d, done := built[el]; done {
				cur = d // inside a projected document: keep our place in it
			} else {
				d := projectElTree(el, layer, idx, built)
				if parent != nil {
					parent.Children = append(parent.Children, d)
				} else {
					roots = append(roots, d)
				}
				cur = d
			}
		}
		for _, c := range n.Children {
			walk(c, cur)
		}
	}
	walk(ax, nil)
	return roots
}

// projectElTree projects el and its element subtree — every child the
// element tree holds, rendered or not.
func projectElTree(el *El, layer string, idx map[qui.NodeID]*qui.AXNode, built map[*El]*DOMNode) *DOMNode {
	d := projectEl(el, idx[qui.WidgetNodeID(el)], layer)
	built[el] = d
	for _, k := range el.elementKids {
		if ke, ok := k.(*El); ok {
			d.Children = append(d.Children, projectElTree(ke, layer, idx, built))
		}
	}
	return d
}

// projectEl builds a DOMNode from a live El: DOM facts (tag, classes,
// attributes, text, computed display) from the element, rendered facts
// (role, state, bounds, visibility) from its AX node — nil for an element
// that renders nothing (display:none, <head>, a hidden subtree), which is
// then not visible and has no bounds.
func projectEl(el *El, ax *qui.AXNode, layer string) *DOMNode {
	d := &DOMNode{
		NodeID: qui.WidgetNodeID(el),
		Tag:    el.tag,
		Layer:  layer,
		el:     el,
		ax:     ax,
	}
	if ax != nil {
		d.Role, d.State, d.Visible = ax.Role, ax.State, ax.Visible
		d.Bounds = qui.Rect{X: ax.Bounds.X, Y: ax.Bounds.Y, W: ax.Bounds.W, H: ax.Bounds.H}
	}
	if el.node != nil && !el.isTextSeg() && !el.IsComment() {
		d.ID = el.node.ID()
		d.Classes = el.node.Classes()
		// A snapshot, not the live map: this walk runs on the agent's
		// goroutine while the app keeps re-rendering (see El.attrMu).
		for k, v := range el.attrSnapshot() {
			if k == "id" || k == "class" || k == "style" {
				continue
			}
			if d.Attrs == nil {
				d.Attrs = map[string]string{}
			}
			d.Attrs[k] = v
		}
	}
	switch {
	case el.isTextSeg():
		// The text as the document (and its scripts) have it, not the
		// collapsed run it renders.
		d.Text = el.text
		if el.lay().domTextSet {
			d.Text = el.lay().domText
		}
	case el.IsComment():
		d.Text = el.text
	case len(el.elementKids) == 0 && el.text != "":
		d.Text = el.text
	}
	if el.lastCS != nil {
		d.Display = el.lastCS.Display
	}
	if ax != nil {
		// Form controls render through a backing edit widget that the
		// projection collapses away; surface its editing state on the
		// element's own DOM node, from the AX subtree (populated however
		// the control was built) so the DOM and AX views agree.
		d.TextState = backingTextState(ax)
		d.Options = backingOptions(ax)
	}
	// The backing Select only knows display labels; the submitted
	// <option value> lives on the element.
	if len(d.Options) == len(el.ctl().selectValues) {
		opts := append([]qui.AXOption(nil), d.Options...)
		for i := range opts {
			if v := el.ctl().selectValues[i]; v != opts[i].Label {
				opts[i].Value = v
			}
		}
		d.Options = opts
	}
	if el.displayNone {
		d.Visible = false
		d.Display = "none"
	}
	return d
}

// backingTextState finds this element's own backing edit widget's
// TextState by scanning the AX subtree, stopping at any nested element
// so a child <input>'s state is never pulled onto an ancestor.
func backingTextState(ax *qui.AXNode) *qui.TextState {
	for _, c := range ax.Children {
		if _, isEl := c.Widget().(*El); isEl {
			continue // a nested element owns its own backing
		}
		if c.TextState != nil {
			return c.TextState
		}
		if ts := backingTextState(c); ts != nil {
			return ts
		}
	}
	return nil
}

// backingOptions finds this element's own backing choice widget's option
// set by scanning the AX subtree, stopping at any nested element so a
// child <select>'s options are never pulled onto an ancestor. Mirrors
// backingTextState.
func backingOptions(ax *qui.AXNode) []qui.AXOption {
	for _, c := range ax.Children {
		if _, isEl := c.Widget().(*El); isEl {
			continue // a nested element owns its own backing
		}
		if len(c.Options) > 0 {
			return c.Options
		}
		if o := backingOptions(c); len(o) > 0 {
			return o
		}
	}
	return nil
}

// assignPaths fills each node's positional Path: the parent path plus the
// node's tag, suffixed with [n] when it isn't the only element of that
// tag among its siblings (DevTools-style, 1-indexed among same-tag peers).
func assignPaths(n *DOMNode, prefix string) {
	byTag := map[string]int{}
	total := map[string]int{}
	for _, c := range n.Children {
		total[c.Tag]++
	}
	for _, c := range n.Children {
		seg := c.Tag
		if total[c.Tag] > 1 {
			byTag[c.Tag]++
			seg = fmt.Sprintf("%s[%d]", c.Tag, byTag[c.Tag])
		}
		if prefix == "" {
			c.Path = seg
		} else {
			c.Path = prefix + "/" + seg
		}
		assignPaths(c, c.Path)
	}
}

// flatten returns every DOMNode in the tree (main document then each
// overlay fragment) in document order, skipping the synthetic #document
// wrapper nodes.
func (t *DOMTree) flatten() []*DOMNode {
	var out []*DOMNode
	var walk func(n *DOMNode)
	walk = func(n *DOMNode) {
		if n.el != nil {
			out = append(out, n)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	if t.Root != nil {
		walk(t.Root)
	}
	for _, ov := range t.Overlays {
		walk(ov)
	}
	return out
}

// Query returns the DOMNodes matching a CSS selector, in document order.
// The full engine selector grammar applies (tag, #id, .class, [attr],
// :nth-child, combinators > + ~, descendant), matched against each
// element's retained *Node mirror — i.e. the exact structure the cascade
// sees. Interactive-state pseudos (:hover/:focus/:active) are evaluated
// at the resting state and so match nothing here; query the state via the
// State field instead.
//
// Additionally supports the Playwright-style text locator :has-text("…"):
// the matched (subject) element is kept only when its text content — its
// own text plus every descendant's, whitespace-normalized — contains the
// given string (case-insensitive substring). Multiple :has-text clauses
// AND together. So `button:has-text("Save")` finds the Save button
// regardless of class/id. NOTE: :has-text filters the SUBJECT element; it
// is not (yet) a per-compound constraint, so prefer putting it on the
// element you want to match.
func (t *DOMTree) Query(selector string) ([]*DOMNode, error) {
	cleaned, needles := extractHasText(selector)
	sels := parseSelectorList(cleaned)
	if len(sels) == 0 {
		return nil, fmt.Errorf("htmlcss: empty or unparseable selector %q", selector)
	}
	var out []*DOMNode
	for _, d := range t.flatten() {
		if d.el == nil || d.el.node == nil {
			continue
		}
		matched := false
		for _, s := range sels {
			if s.matches(d.el.node, selectorState{}) {
				matched = true
				break
			}
		}
		if !matched || !matchesText(d, needles) {
			continue
		}
		if len(needles) > 0 {
			// A text locator finds what a user can see: an element that
			// does not render is no candidate (nor the innermost match
			// that would shadow its visible ancestor).
			if shown, _ := rendered(d.el); !shown {
				continue
			}
		}
		out = append(out, d)
	}
	// With a text locator, keep only the innermost matches — an ancestor's
	// text content includes its descendants', so a bare or loosely-qualified
	// :has-text would otherwise also match every enclosing container and an
	// action would resolve to the outermost one. This mirrors Playwright's
	// text-engine "smallest enclosing element" behavior.
	if len(needles) > 0 && len(out) > 1 {
		set := make(map[*Node]bool, len(out))
		for _, d := range out {
			set[d.el.node] = true
		}
		inner := out[:0:0]
		for _, d := range out {
			if !nodeHasMatchedDescendant(d.el.node, set) {
				inner = append(inner, d)
			}
		}
		out = inner
	}
	return out, nil
}

// nodeHasMatchedDescendant reports whether any strict descendant of n is
// present in set.
func nodeHasMatchedDescendant(n *Node, set map[*Node]bool) bool {
	for _, c := range n.Children {
		if set[c] || nodeHasMatchedDescendant(c, set) {
			return true
		}
	}
	return false
}

// extractHasText pulls every :has-text("…") / :has-text('…') / :has-text(…)
// clause out of a selector, returning the selector with those clauses
// removed and the list of required substrings. An empty remainder means
// the selector was ONLY text locators, which we treat as "any element"
// (*), so `:has-text("Save")` alone matches any element containing "Save".
func extractHasText(sel string) (string, []string) {
	const tok = ":has-text("
	var needles []string
	var out strings.Builder
	i := 0
	for i < len(sel) {
		if i+len(tok) <= len(sel) && strings.EqualFold(sel[i:i+len(tok)], tok) {
			j := i + len(tok)
			for j < len(sel) && sel[j] == ' ' {
				j++
			}
			if j < len(sel) && (sel[j] == '"' || sel[j] == '\'') {
				q := sel[j]
				j++
				start := j
				for j < len(sel) && sel[j] != q {
					j++
				}
				needles = append(needles, sel[start:j])
				if j < len(sel) {
					j++ // closing quote
				}
			} else {
				start := j
				for j < len(sel) && sel[j] != ')' {
					j++
				}
				needles = append(needles, strings.TrimSpace(sel[start:j]))
			}
			for j < len(sel) && sel[j] != ')' {
				j++
			}
			if j < len(sel) {
				j++ // closing paren
			}
			i = j
			continue
		}
		out.WriteByte(sel[i])
		i++
	}
	cleaned := strings.TrimSpace(out.String())
	if cleaned == "" {
		cleaned = "*"
	}
	return cleaned, needles
}

// matchesText reports whether d's normalized text content contains every
// needle (case-insensitive). No needles → always true.
func matchesText(d *DOMNode, needles []string) bool {
	if len(needles) == 0 {
		return true
	}
	hay := strings.ToLower(normalizeWS(d.textContent()))
	for _, n := range needles {
		if !strings.Contains(hay, strings.ToLower(normalizeWS(n))) {
			return false
		}
	}
	return true
}

// textContent concatenates the element's own text and all descendants',
// space-separated (DOM textContent, modulo whitespace normalization by
// the caller).
//
// It is the text a user sees, for :has-text: comments, <script>/<style>/
// <template> bodies and subtrees that do not render (display:none,
// visibility:hidden) contribute nothing — the projection holds them all
// since it reads the element tree, not the rendered one.
func (d *DOMNode) textContent() string {
	var sb strings.Builder
	var walk func(n *DOMNode)
	walk = func(n *DOMNode) {
		if n.el != nil {
			if n.el.IsComment() || budgetedBody(n.Tag) {
				return
			}
			if !n.el.isTextSeg() {
				if shown, kids := rendered(n.el); !shown && !kids {
					return
				}
			}
		}
		if n.Text != "" {
			sb.WriteString(n.Text)
			sb.WriteByte(' ')
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(d)
	return sb.String()
}

// normalizeWS collapses runs of whitespace to single spaces and trims,
// so text matching ignores markup indentation / line breaks.
func normalizeWS(s string) string { return strings.Join(strings.Fields(s), " ") }

// ResolveWidget maps a CSS selector to a single live widget for action
// targeting, preferring the first visible match (falling back to the
// first match of any). Returns qui.ErrNoMatch when nothing matches.
func (t *DOMTree) ResolveWidget(selector string) (qui.Widget, *DOMNode, error) {
	nodes, err := t.Query(selector)
	if err != nil {
		return nil, nil, err
	}
	for _, n := range nodes {
		if n.Visible {
			return n.el, n, nil
		}
	}
	if len(nodes) > 0 {
		return nodes[0].el, nodes[0], nil
	}
	return nil, nil, qui.ErrNoMatch
}

// EditableTarget unwraps a form-control element to the backing widget that
// should receive text actions (type / focus / key input): a text
// <input>/<textarea> edits through an Input/TextArea, a <select> picks
// through a Select. The element itself only owns styling and identity, so
// addressing it for a text action has to hop to the control — see
// El.TextTarget, which the root action layer applies on its own; this is
// the same hop for callers that need the resolved widget up front (focus
// before a key chord). Returns w unchanged for elements with no such
// control (buttons, checkboxes, plain elements).
func EditableTarget(w qui.Widget) qui.Widget {
	if el, ok := w.(*El); ok {
		if inner := el.TextTarget(); inner != nil {
			return inner
		}
	}
	return w
}

// DeclInfo is one CSS declaration within a matched rule. Active is false
// when a higher-cascade declaration overrides this property (DevTools
// renders these struck-through).
type DeclInfo struct {
	Property  string `json:"property"`
	Value     string `json:"value"`
	Important bool   `json:"important,omitempty"`
	Active    bool   `json:"active"`
}

// MatchedRule is a stylesheet rule that matched the element, with its
// origin and specificity so the cascade winner is explainable.
type MatchedRule struct {
	Selector     string     `json:"selector"`
	Origin       string     `json:"origin"` // "user-agent" | "author" | "inline"
	Specificity  [3]int     `json:"specificity,omitempty"`
	Declarations []DeclInfo `json:"declarations"`
}

// BoxModel is the resolved CSS box model in logical pixels, mirroring the
// DevTools box-model diagram.
type BoxModel struct {
	Content qui.Rect   `json:"content"` // border-box bounds (window coords)
	Padding qui.Insets `json:"padding"`
	Border  qui.Insets `json:"border"`
	Margin  qui.Insets `json:"margin"`
}

// ElementStyles is the "Styles" + "Computed" DevTools view for one
// element: the winning declaration map, every rule that matched (most
// specific first, inline highest), and the box model.
type ElementStyles struct {
	Path         string            `json:"path"`
	Selector     string            `json:"selector"` // tag#id.class descriptor of the element
	Computed     map[string]string `json:"computed"` // final cascade: property → winning value
	MatchedRules []MatchedRule     `json:"matchedRules"`
	BoxModel     BoxModel          `json:"boxModel"`
}

// Styles resolves the cascade for every element matching selector and
// returns the DevTools-style styles view for each.
func (t *DOMTree) Styles(selector string) ([]*ElementStyles, error) {
	nodes, err := t.Query(selector)
	if err != nil {
		return nil, err
	}
	out := make([]*ElementStyles, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.styles())
	}
	return out, nil
}

func (d *DOMNode) styles() *ElementStyles {
	es := &ElementStyles{
		Path:     d.Path,
		Selector: d.descriptor(),
		Computed: map[string]string{},
	}
	el := d.el
	if el == nil || el.node == nil {
		return es
	}
	var sheet *Stylesheet
	if el.engine != nil {
		sheet = el.engine.sheet
	}
	if sheet != nil {
		es.Computed, _ = takeCustomReverts(mergedDecls(el.node, sheet, selectorState{}))
		es.MatchedRules = matchedRulesFor(el.node, sheet, es.Computed)
	}
	es.BoxModel = boxModelFor(d)
	return es
}

// Selector renders a compact CSS-ish identity for the element, e.g.
// "button#save.primary" — a human/agent-readable label, not guaranteed
// unique. Exported for the agent layer's action-result reporting.
func (d *DOMNode) Selector() string { return d.descriptor() }

// descriptor renders a compact CSS-ish identity for the element, e.g.
// "button#save.primary".
func (d *DOMNode) descriptor() string {
	var sb strings.Builder
	sb.WriteString(d.Tag)
	if d.ID != "" {
		sb.WriteString("#" + d.ID)
	}
	for _, c := range d.Classes {
		sb.WriteString("." + c)
	}
	return sb.String()
}

// matchedRulesFor collects the UA + author + inline rules that apply to n,
// ordered the way DevTools stacks them (inline first, then author by
// descending specificity/order, then user-agent). Each declaration is
// flagged Active when its value equals the cascade winner for that
// property.
func matchedRulesFor(n *Node, sheet *Stylesheet, winning map[string]string) []MatchedRule {
	var author []MatchedRule
	for _, rule := range sheet.Rules {
		best := -1
		var bestSel Selector
		var ba, bb, bc int
		for _, sel := range rule.Selectors {
			if sel.matches(n, selectorState{}) {
				a, b, c := sel.specificity()
				if score := a*10000 + b*100 + c; score > best {
					best, bestSel, ba, bb, bc = score, sel, a, b, c
				}
			}
		}
		if best < 0 {
			continue
		}
		author = append(author, MatchedRule{
			Selector:     selectorText(bestSel),
			Origin:       "author",
			Specificity:  [3]int{ba, bb, bc},
			Declarations: declInfos(rule.Declarations, winning),
		})
	}
	// Most specific author rules first; stable so source order breaks ties.
	sort.SliceStable(author, func(i, j int) bool {
		si := author[i].Specificity
		sj := author[j].Specificity
		return si[0]*10000+si[1]*100+si[2] > sj[0]*10000+sj[1]*100+sj[2]
	})

	var out []MatchedRule
	if inline, ok := n.Attr("style"); ok {
		if decls := parseDeclarations(inline); len(decls) > 0 {
			out = append(out, MatchedRule{
				Selector:     "element.style",
				Origin:       "inline",
				Declarations: declInfos(decls, winning),
			})
		}
	}
	out = append(out, author...)

	var ua []Declaration
	for _, d := range uaDecls(n, nodeWeb(n)) {
		ua = append(ua, d.decl)
	}
	if len(ua) > 0 {
		out = append(out, MatchedRule{
			Selector:     n.Tag,
			Origin:       "user-agent",
			Declarations: declInfos(ua, winning),
		})
	}
	return out
}

func declInfos(decls []Declaration, winning map[string]string) []DeclInfo {
	out := make([]DeclInfo, 0, len(decls))
	for _, d := range decls {
		out = append(out, DeclInfo{
			Property:  d.Property,
			Value:     d.Value,
			Important: d.Important,
			Active:    winning[d.Property] == d.Value,
		})
	}
	return out
}

func boxModelFor(d *DOMNode) BoxModel {
	bm := BoxModel{Content: d.Bounds}
	if d.el != nil && d.el.lastCS != nil {
		cs := d.el.lastCS
		bm.Padding = cs.Padding
		bm.Margin = cs.Margin
		if cs.HasSideBorders {
			bm.Border = cs.SideWidths
		} else if cs.BorderWidth > 0 {
			bm.Border = qui.Insets{Top: cs.BorderWidth, Right: cs.BorderWidth, Bottom: cs.BorderWidth, Left: cs.BorderWidth}
		}
	}
	return bm
}

// selectorText renders a parsed Selector back to readable CSS. Used for
// matched-rule provenance in the styles view.
func selectorText(s Selector) string {
	var sb strings.Builder
	for i, part := range s.parts {
		if i > 0 {
			switch part.comb {
			case combChild:
				sb.WriteString(" > ")
			case combAdjacent:
				sb.WriteString(" + ")
			case combSibling:
				sb.WriteString(" ~ ")
			default:
				sb.WriteString(" ")
			}
		}
		sb.WriteString(simpleSelectorText(part.sel))
	}
	return sb.String()
}

func simpleSelectorText(ss simpleSelector) string {
	var sb strings.Builder
	if ss.tag != "" && ss.tag != "*" {
		sb.WriteString(ss.tag)
	} else if ss.id == "" && len(ss.classes) == 0 && len(ss.attrs) == 0 && len(ss.pseudos) == 0 && ss.pseudoElem == "" {
		sb.WriteString("*")
	}
	if ss.id != "" {
		sb.WriteString("#" + ss.id)
	}
	for _, c := range ss.classes {
		sb.WriteString("." + c)
	}
	for _, a := range ss.attrs {
		sb.WriteString(attrSelectorText(a))
	}
	for _, p := range ss.pseudos {
		if p.raw != "" {
			sb.WriteString(":" + p.raw)
		}
	}
	if ss.pseudoElem != "" {
		sb.WriteString("::" + ss.pseudoElem)
	}
	return sb.String()
}

func attrSelectorText(a attrSelector) string {
	op := ""
	switch a.op {
	case attrEquals:
		op = "="
	case attrPrefix:
		op = "^="
	case attrSuffix:
		op = "$="
	case attrSubstr:
		op = "*="
	case attrWord:
		op = "~="
	case attrDashHyph:
		op = "|="
	}
	if a.op == attrExists {
		return "[" + a.name + "]"
	}
	suffix := ""
	if a.ci {
		suffix = " i"
	}
	return fmt.Sprintf("[%s%s%q%s]", a.name, op, a.val, suffix)
}
