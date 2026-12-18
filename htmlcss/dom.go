// Package htmlcss is a lightweight HTML5 + CSS engine for qui: it parses
// real HTML markup and CSS text, resolves computed styles (cascade +
// inheritance), and builds a retained qui widget tree that lays out and
// paints through the framework's normal Measure/Layout/Draw path.
//
// Scope: a practical subset aimed at rendering real-looking
// pages, not full spec compliance. Layout maps CSS `display` onto qui's
// engines — block → FlowLayout (normal flow), flex → FlexLayout, inline
// runs of text are folded into a single rich-text Label. See the package
// files for the exact property + selector coverage.
//
// Import direction: depends on root qui + widgets only.
package htmlcss

import "strings"

// NodeType distinguishes element nodes from text nodes.
type NodeType uint8

const (
	ElementNode NodeType = iota
	TextNode
	// CommentNode is a comment, kept only for script engines
	// (Options.ScriptDOM); it never renders or matches a selector.
	CommentNode
)

// Node is a single DOM node. Elements carry a Tag, Attrs, and Children;
// text nodes carry Text. The tree is built by ParseHTML.
type Node struct {
	Type  NodeType
	Tag   string // lowercase tag name for elements ("" for text)
	Attrs map[string]string
	// AttrOrder lists Attrs' keys in source order (parsed markup only;
	// nil elsewhere).
	AttrOrder []string
	Text      string // text content for TextNode
	Children  []*Node
	Parent    *Node
	// sibHint is n's last known index in its parent's Children: sibling
	// lookups try it before scanning (an append leaves every hint valid).
	sibHint int
	// StyleOnlyParent marks a Parent link that exists for the cascade only:
	// n is NOT among Parent.Children. A portal's content (mounted into the
	// overlay stack, outside the tree) links to the element that declared
	// it this way, so it inherits from it and matches ancestor selectors
	// (`.app.dark .q-dialog`) through it, while having no siblings — it
	// is the only child for :first-child / `+` / `~` purposes.
	StyleOnlyParent bool
	live            *El
	// inline: the style attribute's declarations as last parsed
	// (inlineDeclsOf), kept while the attribute and viewport stand.
	inline *inlineDecls

	// ancBloom holds the type, id and class names of n's ancestors (the
	// Parent chain) as a Bloom filter (ancestor_filter.go), valid while
	// ancGen-1 is the DOM generation.
	ancBloom ancestorBloom
	ancGen   uint64

	// classSrc / classList cache the split class attribute for selector
	// matching (hasClass runs for every class selector against every
	// element on a restyle); re-split when the attribute changes.
	classSrc  string
	classList []string

	// designMode marks a document root in design mode (edit.go): every
	// element below it is :read-write.
	designMode     bool
	queryContainer bool
	containerNames string
	containerWidth float32
	// containerSize: container-type size — the block axis answers queries
	// too, with containerHeight, the content height size containment
	// gives it (its definite height, else 0).
	containerSize   bool
	containerHeight float32
	// containerUnitsUsed: a descendant's declaration resolved cq* units
	// against this container (a width change must restyle).
	containerUnitsUsed bool
	// containerStyleCache: see updateContainerWidth.
	containerStyleCache *containerStyleCache
	containerLaidOut    bool
	// scopeGen / descGen: the StyleEngine.styleGen of the last flush that
	// restyled from this element as a scope root / restyled this element
	// or one of its descendants (containerCacheValid).
	scopeGen, descGen uint64
}

// siblingParent is the parent whose Children hold n's siblings — nil for
// a root, and for a style-only link (see StyleOnlyParent).
func siblingParent(n *Node) *Node {
	if n == nil || n.StyleOnlyParent {
		return nil
	}
	return n.Parent
}

// Attr returns the attribute value and whether it was present.
func (n *Node) Attr(name string) (string, bool) {
	if n.Attrs == nil {
		return "", false
	}
	v, ok := n.Attrs[name]
	return v, ok
}

// AttrOr returns the attribute value or a default.
func (n *Node) AttrOr(name, def string) string {
	if v, ok := n.Attr(name); ok {
		return v
	}
	return def
}

// Classes returns the whitespace-split class list.
func (n *Node) Classes() []string {
	c, ok := n.Attr("class")
	if !ok {
		return nil
	}
	return strings.Fields(c)
}

// ID returns the element id attribute.
func (n *Node) ID() string { return n.AttrOr("id", "") }

// classFields is Classes without the allocation: the split list is cached
// against the attribute's current value. Callers must not modify it.
func (n *Node) classFields() []string {
	c, ok := n.Attr("class")
	if !ok || c == "" {
		return nil
	}
	if c != n.classSrc || n.classList == nil {
		n.classSrc, n.classList = c, strings.Fields(c)
	}
	return n.classList
}

// hasClass reports whether the node carries the given class.
// Iterates the attribute in place: selector matching calls this per
// element per rule, so a []string per call adds up.
func (n *Node) hasClass(name string) bool {
	for _, x := range n.classFields() {
		if x == name {
			return true
		}
	}
	return false
}

// isElement reports whether n is an element with the given tag.
func (n *Node) isElement(tag string) bool {
	return n.Type == ElementNode && n.Tag == tag
}

// appendChild links a child and sets its parent pointer.
func (n *Node) appendChild(c *Node) {
	c.Parent = n
	c.StyleOnlyParent = false
	n.Children = append(n.Children, c)
}

// nextElementSibling returns the nearest following element sibling, or nil.
func nextElementSibling(n *Node) *Node {
	p := siblingParent(n)
	if p == nil {
		return nil
	}
	sibs := p.Children
	i := nodeChildIndex(p, n)
	if i < 0 {
		return nil
	}
	for _, s := range sibs[i+1:] {
		if s.Type == ElementNode {
			return s
		}
	}
	return nil
}

// nodeChildIndex is n's index in p.Children (-1 when absent), through n's
// index hint when it still holds.
func nodeChildIndex(p, n *Node) int {
	if i := n.sibHint; i >= 0 && i < len(p.Children) && p.Children[i] == n {
		return i
	}
	for i, c := range p.Children {
		if c == n {
			n.sibHint = i
			return i
		}
	}
	return -1
}

// prevElementSibling returns the nearest preceding sibling that is an
// element (text nodes are skipped, matching CSS sibling combinators
// `+`/`~`). Returns nil when n has no parent or no element precedes it.
func prevElementSibling(n *Node) *Node {
	p := siblingParent(n)
	if p == nil {
		return nil
	}
	sibs := p.Children
	idx := nodeChildIndex(p, n)
	for i := idx - 1; i >= 0; i-- {
		if sibs[i].Type == ElementNode {
			return sibs[i]
		}
	}
	return nil
}

// elementIndex returns n's 0-based position among its element siblings
// (text nodes don't count), or 0 when it has no parent. Used by
// :first-child / :nth-child evaluation.
func elementIndex(n *Node) int {
	p := siblingParent(n)
	if p == nil {
		return 0
	}
	idx := 0
	for _, c := range p.Children {
		if c.Type != ElementNode {
			continue
		}
		if c == n {
			return idx
		}
		idx++
	}
	return idx
}

// elementIndexOfType returns n's 0-based position among its element siblings
// that share its tag (text nodes and other tags don't count), or 0 when it
// has no parent. Used by :nth-of-type evaluation.
func elementIndexOfType(n *Node) int {
	p := siblingParent(n)
	if p == nil {
		return 0
	}
	idx := 0
	for _, c := range p.Children {
		if c.Type != ElementNode || c.Tag != n.Tag {
			continue
		}
		if c == n {
			return idx
		}
		idx++
	}
	return idx
}

// elementIndexFromEnd returns n's 0-based position among its element siblings
// counting from the last (used by :nth-last-child).
func elementIndexFromEnd(n *Node) int {
	p := siblingParent(n)
	if p == nil {
		return 0
	}
	idx := 0
	sibs := p.Children
	for i := len(sibs) - 1; i >= 0; i-- {
		if sibs[i].Type != ElementNode {
			continue
		}
		if sibs[i] == n {
			return idx
		}
		idx++
	}
	return idx
}

// isFormControlNode reports whether n is a form control — the element set
// that :enabled / :disabled / :required / :optional apply to. <button> and
// <fieldset> can be disabled too, so they count; a <div> never does.
func isFormControlNode(n *Node) bool {
	if n == nil || n.Type != ElementNode {
		return false
	}
	switch n.Tag {
	case "input", "select", "textarea", "button", "fieldset", "optgroup", "option":
		return true
	}
	return false
}

// isEditableNode reports whether the user can alter n's value — the CSS
// :read-write condition. That means a text-entry control that is neither
// `readonly` nor `disabled`, or any element with `contenteditable`.
//
// Note the asymmetry with :read-only, which per spec matches everything
// ELSE, ordinary elements included: a <p> is read-only, not read-write.
func isEditableNode(n *Node) bool {
	if n == nil || n.Type != ElementNode {
		return false
	}
	// contenteditable is inherited: the editing host and everything in it
	// is read-write (until a contenteditable=false island), as is the
	// whole document in design mode.
	for a := n; a != nil; a = a.Parent {
		if ce, ok := a.Attr("contenteditable"); ok {
			if strings.ToLower(strings.TrimSpace(ce)) != "false" {
				return true
			}
			break
		}
		if a.Parent == nil && a.designMode {
			return true
		}
	}
	switch n.Tag {
	case "textarea":
	case "input":
		// Only text-entry types are read-write; a checkbox or a button is
		// altered by activation, not by typing.
		switch strings.ToLower(n.AttrOr("type", "text")) {
		case "", "text", "password", "email", "search", "tel", "url", "number",
			"date", "time", "datetime-local", "month", "week":
		default:
			return false
		}
	default:
		return false
	}
	if _, ro := n.Attr("readonly"); ro {
		return false
	}
	if _, dis := n.Attr("disabled"); dis {
		return false
	}
	return true
}

// isEmptyElement reports whether n has no element children and no text,
// whitespace included (matches CSS :empty, as Chrome does).
func isEmptyElement(n *Node) bool {
	if n == nil {
		return false
	}
	// A live element whose only content is text keeps it on its own node
	// (El.text) rather than in a child text node: `<span>5k+</span>`
	// is not empty (GitHub's counters hide with :empty).
	if n.Text != "" || n.live != nil && (n.live.text != "" || n.live.lay().domTextSet && n.live.lay().domText != "") {
		return false
	}
	for _, c := range n.Children {
		if c.Type == ElementNode {
			return false
		}
		// Any text, whitespace included, is content (Chrome: `<p> </p>`
		// does not match :empty); comments are not.
		if c.Type == TextNode && c.Text != "" {
			return false
		}
	}
	return true
}

// hasRelativeMatch reports whether some element related to anchor n
// matches the relative selector rel (one :has() argument). Candidates are
// n's descendants for a descendant/child lead, and n's following siblings
// plus their descendants for a sibling lead (`:has(+ .x .y)`).
func hasRelativeMatch(n *Node, rel Selector, st selectorState) bool {
	var walk func(*Node) bool
	walk = func(p *Node) bool {
		for _, c := range p.Children {
			if c.Type != ElementNode {
				continue
			}
			if rel.matchesAnchored(c, st, n) || walk(c) {
				return true
			}
		}
		return false
	}
	switch rel.parts[0].comb {
	case combAdjacent, combSibling:
		for sib := nextElementSibling(n); sib != nil; sib = nextElementSibling(sib) {
			if rel.matchesAnchored(sib, st, n) || walk(sib) {
				return true
			}
		}
		return false
	default:
		return walk(n)
	}
}

// relatedTo reports whether cur stands in relation comb to anchor:
// a descendant, a child, the next element sibling, or a later sibling.
func relatedTo(cur, anchor *Node, comb combinator) bool {
	switch comb {
	case combChild:
		return cur.Parent == anchor
	case combAdjacent:
		return prevElementSibling(cur) == anchor
	case combSibling:
		for sib := prevElementSibling(cur); sib != nil; sib = prevElementSibling(sib) {
			if sib == anchor {
				return true
			}
		}
		return false
	default:
		for p := cur.Parent; p != nil; p = p.Parent {
			if p == anchor {
				return true
			}
		}
		return false
	}
}

// isRootElement reports whether n is the document element, which `:root`
// matches (selectors-4 §the-root-pseudo: "the root of the document"). In a
// parsed document that is the child of the synthetic #document node; in a
// live tree it is the engine's main root (StyleEngine.SetRoot). Detached
// subtrees, fragment children, shadow-tree children and the qui
// portal/dialog roots are not the document element. A bare Node tree with
// no #document and no live element is its own document.
func isRootElement(n *Node) bool {
	if n == nil || n.Type != ElementNode || n.Tag == "#document" || n.Tag == "#shadow-root" {
		return false
	}
	if p := n.Parent; p != nil {
		return p.Tag == "#document" && !n.StyleOnlyParent
	}
	if e := n.live; e != nil {
		return e.engine != nil && e.engine.root == e
	}
	return true
}

// isLastElementChild reports whether n is the final element child of its
// parent (trailing text/whitespace nodes don't count). True for an
// orphan node (no parent).
func isLastElementChild(n *Node) bool {
	p := siblingParent(n)
	if p == nil {
		return true
	}
	sibs := p.Children
	for i := len(sibs) - 1; i >= 0; i-- {
		if sibs[i].Type == ElementNode {
			return sibs[i] == n
		}
	}
	return false
}
