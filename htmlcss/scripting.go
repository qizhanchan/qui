package htmlcss

import (
	"sort"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
	"github.com/qizhanchan/qui/htmlcss/internal/selector"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The scripting surface: what a script engine (q-browser's DOM bindings)
// needs to treat the live El tree as a DOM — tree navigation, attribute
// listing, selector matching, fragment parsing. Mutations go through the
// existing setters (SetAttr, SetElementChildren, SetTextContent), which
// keep the node mirrors and the styling in step.

// ParentEl returns the element's parent element (nil at a root).
func (e *El) ParentEl() *El { return e.elParent }

// Kids returns a copy of the element's children (elements and text
// segments) in document order.
func (e *El) Kids() []qui.Widget { return append([]qui.Widget(nil), e.elementKids...) }

// KidCount is len(Kids()) without the copy.
func (e *El) KidCount() int { return len(e.elementKids) }

// KidAt is Kids()[i] without the copy.
func (e *El) KidAt(i int) qui.Widget { return e.elementKids[i] }

// KidIndex is c's index in Kids() (-1 when c is not a child), O(1) for a
// child whose position has not moved since it was last looked up.
func (e *El) KidIndex(c *El) int {
	if i := c.kidHint; i >= 0 && i < len(e.elementKids) && e.elementKids[i] == qui.Widget(c) {
		return i
	}
	for i, w := range e.elementKids {
		if w == qui.Widget(c) {
			c.kidHint = i
			return i
		}
	}
	return -1
}

// IsText reports whether e is an anonymous text segment (a DOM text node).
func (e *El) IsText() bool { return e.isTextSeg() }

// AttrNames lists the element's attribute names in DOM order (source
// order for parsed markup, then insertion order).
func (e *El) AttrNames() []string {
	e.attrMu.RLock()
	defer e.attrMu.RUnlock()
	if len(e.attrOrder) == len(e.attrs) {
		return append([]string(nil), e.attrOrder...)
	}
	out := make([]string, 0, len(e.attrs))
	for k := range e.attrs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Engine returns the style engine the element belongs to.
func (e *El) Engine() *StyleEngine { return e.engine }

// CompileSelectors parses a selector list for Matches; ok is false when it
// does not parse (DOM APIs then throw a SyntaxError). A <selector-list> is
// invalid as a whole when any of its complex selectors is (selectors-4
// §parse-selector, §invalid): `a, b>` or `a,,b` fail, they do not reduce
// to `a`. Only :is() / :where() arguments are forgiving, and they keep
// their own parse.
func CompileSelectors(sel string) (SelectorList, bool) {
	// Validity is the selectors-4 grammar (internal/selector, as for
	// style rules); the matcher reads the resolved text.
	parsed, err := selector.Parse(sel, selector.FromSyntax(csssyntax.ParseComponentValues(sel)), selector.Options{})
	if err != nil || parsed == nil || len(parsed.Items) == 0 {
		return nil, false
	}
	sel = parsed.ResolvedString()
	var list SelectorList
	for _, group := range splitTopLevel(sel, ',') {
		group = strings.TrimSpace(group)
		if group == "" {
			return nil, false
		}
		s, ok := parseComplexSelector(group)
		if !ok {
			return nil, false
		}
		list = append(list, s)
	}
	return list, len(list) > 0
}

// SelectorList is a compiled selector list.
type SelectorList []Selector

// Matches reports whether e (an element, not a text segment) matches any
// selector of the list, with its current interactive state. e is also the
// scoping root (Element.matches: `:scope` is e itself).
func (l SelectorList) Matches(e *El) bool {
	return l.MatchesForState(e, nil, nil)
}

// MatchesForState includes DOM pointer and focus targets, even when an inline
// element is folded into text and has no retained widget state. e is the
// scoping root, as for Element.matches.
func (l SelectorList) MatchesForState(e, hover, focus *El) bool {
	return l.MatchesInScope(e, e, hover, focus)
}

// MatchesInScope is MatchesForState with an explicit scoping root for
// `:scope` (selectors-4 §the-scope-pseudo): Element.closest passes the
// element it was called on while testing each ancestor. A nil scope, or
// one that is not an element (a shadow root), leaves :scope matching the
// document element only, as in Chrome.
func (l SelectorList) MatchesInScope(e, scope, hover, focus *El) bool {
	return l.matchesWith(e, queryState(scope, hover, focus))
}

// queryState is the part of a DOM query's selector state that is the same
// for every element tested: the scoping root and the hover / focus chains.
// querySelectorAll over a document built it again for each element.
func queryState(scope, hover, focus *El) selectorState {
	var st selectorState
	if scope != nil && scope.node != nil && scope.node.Tag != "#shadow-root" && !scope.isTextSeg() {
		st.scopeRoot = scope.node
	}
	for p := hover; p != nil; p = p.elParent {
		st.hoverNodes = append(st.hoverNodes, p.node)
	}
	if focus != nil {
		st.focusedNodes = append(st.focusedNodes, focus.node)
		for p := focus; p != nil; p = p.elParent {
			st.focusNodes = append(st.focusNodes, p.node)
		}
	}
	return st
}

// matchesWith tests e with the query-wide state st (queryState).
func (l SelectorList) matchesWith(e *El, st selectorState) bool {
	if e == nil || e.isTextSeg() || e.tag == "#comment" || e.node == nil {
		return false
	}
	st.hover, st.focus, st.active, st.focusVisible = e.Hovering(), e.Focused(), e.Pressed(), e.FocusVisibleNow()
	st.hover = st.hover || nodeIn(st.hoverNodes, e.node)
	st.focus = st.focus || nodeIn(st.focusedNodes, e.node)
	st.focusWithin = e.focusWithin() || nodeIn(st.focusNodes, e.node)
	for _, s := range l {
		if s.matches(e.node, st) {
			return true
		}
	}
	return false
}

// QueryAll returns the descendants of root (not root itself) that match,
// in document order; limit > 0 stops after that many.
func (l SelectorList) QueryAll(root *El, limit int) []*El {
	return l.QueryAllForState(root, limit, nil, nil)
}

// QueryAllForState queries with the host's current DOM interactive targets.
// root is the scoping root: `:scope > li` finds root's li children.
func (l SelectorList) QueryAllForState(root *El, limit int, hover, focus *El) []*El {
	var out []*El
	st := queryState(root, hover, focus)
	var walk func(e *El) bool
	walk = func(e *El) bool {
		for _, k := range e.elementKids {
			ke, ok := k.(*El)
			if !ok || ke.isTextSeg() {
				continue
			}
			if l.matchesWith(ke, st) {
				out = append(out, ke)
				if limit > 0 && len(out) >= limit {
					return false
				}
			}
			if !walk(ke) {
				return false
			}
		}
		return true
	}
	if root != nil {
		walk(root)
	}
	return out
}

// ParseFragment builds the nodes of an HTML fragment (innerHTML) as
// elements and text segments of this engine, not yet attached anywhere.
// Scripts are not built (a script inserted through innerHTML never runs).
func (eng *StyleEngine) ParseFragment(src string) []qui.Widget {
	doc := parseHTML("<body>"+src+"</body>", eng.opts.ScriptDOM)
	body := findTag(doc, "body")
	if body == nil {
		return nil
	}
	var out []qui.Widget
	for _, c := range body.Children {
		switch c.Type {
		case TextNode:
			out = append(out, newTextEl(c.Text, eng))
		case ElementNode:
			if k := eng.buildStaticEl(c, nil); k != nil {
				out = append(out, k)
			}
		case CommentNode:
			out = append(out, newCommentEl(c.Text, eng))
		}
	}
	return out
}

// ParseFragmentIn is ParseFragment for markup set into an element named
// context (innerHTML): the HTML fragment parsing algorithm starts in the
// insertion mode that element implies, so `<tr>` rows survive inside a
// <template>, <tbody> or <table> (GitHub's diff expander parses its rows
// through template.innerHTML). Other contexts parse as in <body>.
func (eng *StyleEngine) ParseFragmentIn(src, context string) []qui.Widget {
	switch context {
	case "template", "table", "tbody", "thead", "tfoot", "tr", "colgroup", "select":
	default:
		return eng.ParseFragment(src)
	}
	ctx := &xhtml.Node{Type: xhtml.ElementNode, Data: context, DataAtom: atom.Lookup([]byte(context))}
	nodes, err := xhtml.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		return eng.ParseFragment(src)
	}
	var out []qui.Widget
	for _, x := range nodes {
		c := adaptNode(x, eng.opts.ScriptDOM)
		if c == nil {
			continue
		}
		switch c.Type {
		case TextNode:
			out = append(out, newTextEl(c.Text, eng))
		case ElementNode:
			if k := eng.buildStaticEl(c, nil); k != nil {
				out = append(out, k)
			}
		case CommentNode:
			out = append(out, newCommentEl(c.Text, eng))
		}
	}
	return out
}

// NewCommentEl creates a detached comment node (document.createComment).
func (eng *StyleEngine) NewCommentEl(text string) *El { return newCommentEl(text, eng) }

// IsComment reports whether e is a comment node.
func (e *El) IsComment() bool { return e.tag == "#comment" }

// MediaMatches evaluates a media query list against the current viewport
// (window.matchMedia).
func MediaMatches(query string, viewportW float32) bool {
	return MediaMatchesSize(query, viewportW, defaultViewport()[1])
}

// MediaMatchesSize is MediaMatches for a document's whole viewport.
func MediaMatchesSize(query string, viewportW, viewportH float32) bool {
	return mediaMatchesSize(query, viewportW, viewportH)
}
