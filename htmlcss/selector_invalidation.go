package htmlcss

import "strings"

// Identity changes only invalidate ancestors if a :has() argument actually
// refers to an old or new class/id. Other selectors keep a local parent walk.
func (eng *StyleEngine) hasIdentityInHas(e *El, name string, previous []string) bool {
	if name != "class" && name != "id" {
		return false
	}
	old := ""
	if len(previous) > 0 {
		old = previous[0]
	}
	value, _ := e.readAttr(name)
	mentions := func(key string) bool {
		if name == "id" {
			return key == old || key == value
		}
		for _, v := range strings.Fields(old + " " + value) {
			if v == key {
				return true
			}
		}
		return false
	}
	var args func([]Selector) bool
	args = func(sels []Selector) bool {
		for _, sel := range sels {
			for _, part := range sel.parts {
				if name == "id" && part.sel.id != "" && mentions(part.sel.id) {
					return true
				}
				if name == "class" {
					for _, class := range part.sel.classes {
						if mentions(class) {
							return true
						}
					}
				}
				for _, pseudo := range part.sel.pseudos {
					if args(pseudo.args) {
						return true
					}
				}
			}
		}
		return false
	}
	var has func([]Selector) bool
	has = func(sels []Selector) bool {
		for _, sel := range sels {
			for _, part := range sel.parts {
				for _, pseudo := range part.sel.pseudos {
					if pseudo.kind == pseudoHas && args(pseudo.args) || has(pseudo.args) {
						return true
					}
				}
			}
		}
		return false
	}
	if eng.sheet != nil {
		for _, rule := range eng.sheet.Rules {
			if has(rule.Selectors) {
				return true
			}
		}
	}
	frameworkCSS.mu.RLock()
	defer frameworkCSS.mu.RUnlock()
	for _, rule := range frameworkCSS.rules {
		if has(rule.Selectors) {
			return true
		}
	}
	return false
}

// hasSets gathers the :has() bookkeeping of the author and framework
// sheets: the anchor compounds' keys (and context keys), the argument
// compounds' keys, and whether a :has() is non-subject or reaches
// siblings.
func (eng *StyleEngine) hasSets() (keys, ctx, args []*structKeys, nonSubject, sibling, thenSibling bool) {
	if eng.sheet != nil && eng.sheet.HasHas {
		keys = append(keys, &eng.sheet.hasKeys)
		ctx = append(ctx, &eng.sheet.hasCtxKeys)
		args = append(args, &eng.sheet.hasArgKeys)
		nonSubject, sibling, thenSibling = eng.sheet.hasNonSubject, eng.sheet.hasSiblingArg, eng.sheet.hasThenSibling
	}
	frameworkCSS.mu.RLock()
	if frameworkCSS.has {
		k, c, a := frameworkCSS.hasKeys, frameworkCSS.hasCtxKeys, frameworkCSS.hasArgKeys
		keys = append(keys, &k)
		ctx = append(ctx, &c)
		args = append(args, &a)
		nonSubject = nonSubject || frameworkCSS.hasNonSubject
		sibling = sibling || frameworkCSS.hasSiblingArg
		thenSibling = thenSibling || frameworkCSS.hasThenSibling
	}
	frameworkCSS.mu.RUnlock()
	return
}

func matchKeys(ks []*structKeys, n *El) bool {
	if n == nil || n.node == nil {
		return false
	}
	for _, k := range ks {
		if k.relevant(n.node) {
			return true
		}
	}
	return false
}

// hasArgRelevant reports whether n's subtree holds an element carrying a
// feature some :has() argument names: only then can inserting or removing
// it flip a :has().
func (eng *StyleEngine) hasArgRelevant(n *Node) bool {
	_, _, args, _, _, _ := eng.hasSets()
	var walk func(n *Node) bool
	walk = func(n *Node) bool {
		if n == nil {
			return false
		}
		for _, k := range args {
			if k.relevant(n) {
				return true
			}
		}
		for _, c := range n.Children {
			if walk(c) {
				return true
			}
		}
		return false
	}
	return walk(n)
}

// markHasAnchors records for restyle the elements whose :has() a change
// at x (a child of parent, or one just removed from it) can flip
// (selectors-4 :has(), Blink's :has invalidation): parent and its
// ancestors whose compound could carry the :has(), and — when an argument
// reaches siblings — the preceding siblings of x and of each ancestor.
// An anchor restyles alone (its descendants only as far as they inherit a
// change) unless a :has() sits in a non-subject compound, which styles
// its subtree.
var hasStateFeats = []string{"p:has"}

func (eng *StyleEngine) markHasAnchors(parent, x *El) { eng.markHasAnchorsFor(parent, x, false) }

// markHasAnchorsFor is markHasAnchors; inserted marks x as a subtree just
// inserted or removed, whose features are what it carries now: then only
// the :has() whose argument it can match flip (Blink checks the inserted
// element against each :has()'s features). An attribute change was already
// checked against its old and new values (hasIdentityInHas).
func (eng *StyleEngine) markHasAnchorsFor(parent, x *El, inserted bool) {
	if parent == nil {
		return
	}
	var entries []*hasEntry
	for _, en := range eng.hasEntryList() {
		if !inserted || x == nil || x.node == nil || subtreeRelevant(&en.args, x.node) {
			entries = append(entries, en)
		}
	}
	if len(entries) == 0 {
		return
	}
	eng.inHasAnchors = true
	defer func() { eng.inHasAnchors = false }()
	// reach is how far a's flip restyles. A + / ~ after the :has() reaches
	// the anchor's following siblings only for the anchors of such a
	// :has(); a non-subject :has() anywhere keeps every anchor's subtree
	// (the "p:has" set below it is not yet precise enough per rule).
	base := dirtyStyleAttr
	for _, en := range eng.hasEntryList() {
		if en.nonSubject {
			base = dirtySelf
			break
		}
	}
	reach := func(a *El, sib bool) (dirtyKind, bool) {
		kind, ok := base, false
		for _, en := range entries {
			if sib && !en.siblingArg {
				continue
			}
			if matchKeys([]*structKeys{&en.subject}, a) || matchKeys([]*structKeys{&en.ctx}, a.elParent) {
				ok = true
				if en.thenSibling {
					kind = max(kind, dirtyParent)
				}
			}
		}
		return kind, ok
	}
	mark := func(a *El, kind dirtyKind) {
		if a.lastCS != nil {
			// A known change: a's :has() state may flip. Below a, only the
			// subjects of selectors with a non-subject :has() can restyle
			// (the "p:has" invalidation set), as in Blink.
			eng.noteChange(a, hasStateFeats)
			eng.recordDirty(a, kind)
		}
	}
	child := x
	for a := parent; a != nil; child, a = a, a.elParent {
		if kind, ok := reach(a, false); ok {
			mark(a, kind)
		}
		if child == nil {
			continue
		}
		removed := child.elParent != a // any sibling may have preceded it
		for _, w := range a.elementKids {
			s, ok := w.(*El)
			if !ok {
				continue
			}
			if s == child && !removed {
				break // only preceding siblings look forward
			}
			if kind, ok := reach(s, true); ok {
				mark(s, kind)
			}
		}
	}
}

// hasEntryList is the author and framework :has() entries.
func (eng *StyleEngine) hasEntryList() []*hasEntry {
	var out []*hasEntry
	if eng.sheet != nil {
		for i := range eng.sheet.hasEntries {
			out = append(out, &eng.sheet.hasEntries[i])
		}
	}
	frameworkCSS.mu.RLock()
	for i := range frameworkCSS.hasEntries {
		out = append(out, &frameworkCSS.hasEntries[i])
	}
	frameworkCSS.mu.RUnlock()
	return out
}

// subtreeRelevant reports whether n's subtree holds an element carrying
// one of k's features.
func subtreeRelevant(k *structKeys, n *Node) bool {
	if n == nil {
		return false
	}
	if k.relevant(n) {
		return true
	}
	for _, c := range n.Children {
		if subtreeRelevant(k, c) {
			return true
		}
	}
	return false
}
