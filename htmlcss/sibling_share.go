package htmlcss

import (
	"hash/maphash"
	"os"
)

// sibShareOff (QUI_SIBLING_SHARE=0) matches every element on its own, to
// bisect a rendering difference.
var sibShareOff = os.Getenv("QUI_SIBLING_SHARE") == "0"

// Sharing a computed style between siblings before matching.
//
// The style share (style_share.go) reuses a computed style once two
// elements are found to have the same declarations — after each has been
// matched against the sheet and its declarations folded. Siblings that
// must match the same rules can skip that too: under one parent they have
// the same ancestors, so descendant and child selectors treat them alike,
// and with the same tag and attributes (class and style included) every
// compound tests the same. What else could tell them apart is excluded:
// position among siblings, sibling combinators or :has() on the subject
// or its sibling chain (sibRelevance), an id (:target), live state that
// is not an attribute (form controls, popovers), animations,
// @starting-style, shadow hosts and roots. A code
// block's thousands of token spans, a list's items, a table's cells then
// cascade once per distinct class under each parent. (Blink's old style
// sharing made the same bet with the same exclusions.)

type sibShareKey struct {
	parent *Node
	pcs    *ComputedStyle
	tag    string
	attrs  uint64
}

type sibShareEntry struct {
	n  *Node
	cs *ComputedStyle
}

var sibSeed = maphash.MakeSeed()

// sibShareTags are elements whose matching reads live state beyond their
// attributes (:checked, :valid, :placeholder-shown, :open, …).
var sibShareTags = map[string]bool{
	"input": true, "select": true, "textarea": true, "option": true, "optgroup": true,
	"button": true, "form": true, "fieldset": true, "output": true, "meter": true,
	"progress": true, "details": true, "summary": true, "dialog": true, "label": true,
	"slot": true, "template": true, "html": true, "body": true, "head": true,
}

// sibShareKeyOf returns n's sibling-share key, or false when n must be
// matched on its own.
func (eng *StyleEngine) sibShareKeyOf(n *Node, parent *ComputedStyle) (sibShareKey, bool) {
	if sibShareOff || n == nil || n.Type != ElementNode || n.Parent == nil || n.StyleOnlyParent || parent == nil {
		return sibShareKey{}, false
	}
	sheet := eng.sheet
	// (@starting-style rules do not take part: the starting style is
	// matched per element, El.startingStyle.)
	if sheet == nil || sibShareTags[n.Tag] {
		return sibShareKey{}, false
	}
	// A shadow host matches its own shadow tree's :host rules, and a
	// shadow root is styled from its host: those match on their own.
	// Elements inside a shadow tree, or slotted into one, share as any:
	// siblings are in one tree scope and, with the same attributes, go to
	// the same slot.
	if n.live != nil && (n.live.anim != nil || n.live.sdom().shadowHost != nil || n.live.sdom().shadowRoot != nil) {
		return sibShareKey{}, false
	}
	var h uint64
	for k, v := range n.Attrs {
		switch k {
		case "id", "popover", "dir", "lang", "contenteditable", "tabindex", "autofocus":
			return sibShareKey{}, false
		}
		// Order-independent: the attribute map has no order.
		h += maphash.String(sibSeed, k)*0x9E3779B97F4A7C15 ^ maphash.String(sibSeed, v)
	}
	ix := sheet.ruleIndex()
	if documentRoot(n, parent) || ix.sib.relevant(n) || frameworkSibRelevant(n) || eng.siblingKeyed(&ix.sib, n.Parent) {
		return sibShareKey{}, false
	}
	return sibShareKey{parent: n.Parent, pcs: parent, tag: n.Tag, attrs: h}, true
}

// sameAttrs reports equal attribute maps (the key's hash can collide).
func sameAttrs(a, b *Node) bool {
	if len(a.Attrs) != len(b.Attrs) || a.Tag != b.Tag {
		return false
	}
	for k, v := range a.Attrs {
		if w, ok := b.Attrs[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// sibRelevance keys the elements a selector can tell apart from a sibling
// of the same tag and attributes. Siblings share their ancestors, so only
// the subject compound and the "+" / "~" chain ending at it can: a
// structural pseudo there (:first-child, :nth-*, …, also inside :not()
// or :is()) or a sibling combinator. Such a chain is keyed by the
// subject's type, id or classes (self) — or, when the subject has none
// and the chain hangs from a keyed compound by ">" (Tailwind's
// `.space-y-4 > :not([hidden]) ~ :not([hidden])`), by that parent's
// (parent). A compound keyed only inside :is() / :where() counts by
// those arguments' keys. Anything else could concern every element (any).
// StructuralRelevant answers a different question (which elements a
// children-list change can restyle) and keys every compound involved.
type sibRelevance struct {
	any          bool
	self, parent structKeys
	// selfAttrs / parentAttrs key compounds that have no names but
	// attribute tests (`[class*="space-x-"] > … ~ …`): a node is relevant
	// when it passes every test of one group.
	selfAttrs, parentAttrs [][]attrSelector
	// anc keys an ancestor below which a nameless chain can match: a node
	// is relevant when any ancestor is (ancRelevant).
	anc structKeys
	// tagAnc keys a subject known by its type alone that a named ancestor
	// must hold: relevant when n has the type and an ancestor the keys.
	tagAnc map[string]*structKeys
	// sibOf keys a compound of a sibling chain ending at a nameless
	// subject: elements whose parent has a child with one are relevant
	// (StyleEngine.siblingKeyed, memoized per parent).
	sibOf structKeys
}

func (r *sibRelevance) relevant(n *Node) bool {
	if r.any {
		return true
	}
	if r.self.relevant(n) || attrGroupsMatch(r.selfAttrs, n) {
		return true
	}
	if n.Parent != nil && (r.parent.relevant(n.Parent) || attrGroupsMatch(r.parentAttrs, n.Parent)) {
		return true
	}
	ta := r.tagAnc[n.Tag]
	if r.anc.empty() && ta == nil {
		return false
	}
	for a := n.Parent; a != nil; a = a.Parent {
		if r.anc.relevant(a) || ta != nil && ta.relevant(a) {
			return true
		}
	}
	return false
}

func attrGroupsMatch(groups [][]attrSelector, n *Node) bool {
	for _, g := range groups {
		all := true
		for _, a := range g {
			if !a.matches(n) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

func (s Selector) addSibRelevance(r *sibRelevance) {
	m := len(s.parts) - 1
	if m < 0 {
		return
	}
	j := m
	for j > 0 && isSiblingComb(s.parts[j].comb) {
		j--
	}
	concern := j < m
	for _, part := range s.parts[j:] {
		// A :has() here reads the element's own subtree (or that of a
		// sibling in its chain), which siblings do not share. On an
		// ancestor compound it reads an ancestor, which they do.
		if simpleHasPseudoFunc(part.sel, isStructuralPseudo) || simpleHasPseudo(part.sel, pseudoHas) {
			concern = true
		}
		for _, ps := range part.sel.pseudos {
			for _, a := range ps.args {
				if a.hasStructuralPseudo() || a.hasSiblingCombinator() ||
					ps.kind == pseudoHas && len(a.parts) > 0 && isSiblingComb(a.parts[0].comb) {
					concern = true
				}
			}
		}
	}
	if !concern {
		return
	}
	// addSubject keys a compound by its own names or, failing those, by
	// the tails of its :is() / :where() arguments (Tailwind's dark variant
	// `:is(.dark .dark\:divide-…) > …`).
	// A compound with neither names nor attribute tests of its own falls
	// back to the parent's; with attribute tests alone it is keyed by them
	// (its other conditions only narrow the match).
	var self structKeys
	self.addSubject(s.parts[m].sel)
	switch {
	case !self.any && len(self.classes) == 0 && len(self.ids) == 0:
		// A type alone (`.bento > div:first-child`, `.card path:hover`)
		// would rule out every <div> of the page: with a named ancestor,
		// only the ones below such an ancestor.
		if anc, ok := s.sibAncestorKeys(j); ok {
			if r.tagAnc == nil {
				r.tagAnc = map[string]*structKeys{}
			}
			for t := range self.tags {
				if r.tagAnc[t] == nil {
					r.tagAnc[t] = &structKeys{}
				}
				r.tagAnc[t].merge(anc)
			}
			return
		}
		r.self.merge(self)
		return
	case !self.any:
		r.self.merge(self)
		return
	case len(s.parts[m].sel.attrs) > 0:
		r.selfAttrs = append(r.selfAttrs, s.parts[m].sel.attrs)
		return
	}
	if j > 0 && s.parts[j].comb == combChild {
		ps := s.parts[j-1].sel
		var parent structKeys
		parent.addSubject(ps)
		switch {
		case !parent.any:
			r.parent.merge(parent)
			return
		case len(ps.attrs) > 0:
			r.parentAttrs = append(r.parentAttrs, ps.attrs)
			return
		}
	}
	// Still nameless: an ancestor's names (`.map :first-child`,
	// `.prose * + *`, `.tree :has(.item)`) — the rule can match only below
	// such an ancestor.
	if anc, ok := s.sibAncestorKeys(j); ok {
		r.anc.merge(anc)
		return
	}
	// Or a sibling's (`.cards ~ *`): a named compound of the sibling chain
	// is a child of the subject's parent.
	for k := j; k < m; k++ {
		var sib structKeys
		sib.addSubject(s.parts[k].sel)
		if !sib.any {
			r.sibOf.merge(sib)
			return
		}
	}
	r.any = true
}

// sibAncestorKeys are the names of the nearest compound left of j (the
// start of the subject's sibling chain) that is certainly an ancestor of
// the subject: a compound followed by a descendant or child combinator
// is the ancestor of the element after it, which is an ancestor of the
// subject or a sibling of one — whose parent is an ancestor too.
func (s Selector) sibAncestorKeys(j int) (structKeys, bool) {
	for k := j - 1; k >= 0; k-- {
		if isSiblingComb(s.parts[k+1].comb) {
			continue
		}
		var anc structKeys
		anc.addSubject(s.parts[k].sel)
		if !anc.any {
			return anc, true
		}
	}
	return structKeys{}, false
}

// frameworkSibRelevant is sibRelevance.relevant for the framework style
// sheets (ua.go).
func frameworkSibRelevant(n *Node) bool {
	frameworkCSS.mu.RLock()
	defer frameworkCSS.mu.RUnlock()
	return frameworkCSS.sib.relevant(n)
}

// empty reports that k keys nothing.
func (k *structKeys) empty() bool {
	return !k.any && len(k.classes) == 0 && len(k.ids) == 0 && len(k.tags) == 0
}

// siblingKeyed reports whether a child of p carries one of r.sibOf's
// keys, once per parent per style pass.
func (eng *StyleEngine) siblingKeyed(r *sibRelevance, p *Node) bool {
	if r.sibOf.empty() || p == nil {
		return false
	}
	if v, ok := eng.sibKeyedMemo[p]; ok {
		return v
	}
	v := false
	for _, k := range p.Children {
		if r.sibOf.relevant(k) {
			v = true
			break
		}
	}
	if eng.sibKeyedMemo == nil {
		eng.sibKeyedMemo = map[*Node]bool{}
	}
	eng.sibKeyedMemo[p] = v
	return v
}
