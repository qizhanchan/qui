package htmlcss

import (
	"hash/maphash"
	"math/bits"
	"os"
)

// Sharing computed styles.
//
// What an element computes is a function of the declarations that apply
// to it and of what its parent's computed style lets a child see — plus a
// few facts about the node itself (nodeShareKey). The rows of a table, the
// items of a list, the tokens of highlighted code get the same
// declarations under equivalent parents hundreds of times; each used to
// fold its cascade into a map and parse every value again, 50 kB of
// garbage per element. Blink keeps a MatchedPropertiesCache for the same
// reason: matched declarations + inherited style → the computed style.
//
// "Equivalent parents" is not "the same parent style": one row with an id
// rule of its own, one cell with a width, and nothing below would be
// shared. Styles are therefore grouped into inheritance classes
// (inhClass): two styles are in one class when they were computed under
// parents of one class, for the same kind of node, and agree on every
// property a child can see (childVisibleProp — the criterion scoped
// restyles already skip subtrees by). A child's style is then keyed by
// its parent's class and its own declarations.
//
// A styleShare lives for one style pass (StyleEngine.computeMemo), during
// which the sheet, the viewport and the fonts stand still; the styles it
// hands out stay shared afterwards, which is safe because a ComputedStyle
// is never written to once computed.
type styleShare struct {
	seed     maphash.Seed
	inherits map[string]bool // invIndex.inherits
	visible  map[string]bool // childVisibleProp by property, as asked
	// byDecls: the style interpreted from a declaration list under a
	// parent class, without state variants.
	byDecls map[shareKey]*shareEntry
	// full: a byDecls style completed with its state variants.
	full map[fullKey]*ComputedStyle
	// class is the inheritance class of the styles of this pass; a style
	// from elsewhere (an earlier pass, an unshareable node) is a class of
	// its own.
	class   map[*ComputedStyle]*inhClass
	classes map[shareKey]*inhClass
	// QUI_DEBUG_STYLE counters.
	hits, misses, skipped, fullHits, nClasses int
}

type shareKey struct {
	parent *inhClass
	hash   uint64
}

// A declaration list is identified by 128 bits of hash over its strings
// and the cascade data the fold reads (declsID), not by a kept copy:
// copies were 9 kB per distinct style, a tenth of what sharing saved.
type shareEntry struct {
	node  nodeShare
	check uint64 // the second half of the list's hash
	n     int    // its length
	cs    *ComputedStyle
	next  *shareEntry
}

// inhClass is a set of styles no child can tell apart; rep is one of
// them, computed under repParent.
type inhClass struct {
	node           nodeShare
	rep, repParent *ComputedStyle
	next           *inhClass
}

// nodeShare is what a style reads of its node besides the declarations:
// the tag (the default display, table and list behavior), and for lists
// the type attribute and the nesting depth (the default marker).
type nodeShare struct {
	tag, listType string
	depth         int
}

// fullKey names a resting style with its variants in the order Hover,
// Focus, FocusVisible, Active, AncestorHover, AncestorFocus,
// AncestorActive (nil: none; restMark: the copy of the resting style).
type fullKey struct {
	base  *ComputedStyle
	v     [7]*ComputedStyle
	optIn bool
}

// restMark stands for "a copy of the resting style" among the variants of
// a style being assembled (computeNodeCascade).
var restMark = &ComputedStyle{}

// styleShareOff (QUI_STYLE_SHARE=0) computes every element's style on its
// own, to bisect a rendering difference.
var styleShareOff = os.Getenv("QUI_STYLE_SHARE") == "0"

func newStyleShare(inherits map[string]bool) *styleShare {
	if styleShareOff {
		return nil
	}
	return &styleShare{
		seed: maphash.MakeSeed(), inherits: inherits, visible: map[string]bool{},
		byDecls: map[shareKey]*shareEntry{}, full: map[fullKey]*ComputedStyle{},
		class: map[*ComputedStyle]*inhClass{}, classes: map[shareKey]*inhClass{},
	}
}

// nodeShareKey is n's part of a share key, or ok=false when n's style
// depends on more of n than that: the document root and <body> (viewport
// propagation), an element with its own direction or language, the shadow
// tree plumbing.
func nodeShareKey(n *Node, parent *ComputedStyle) (k nodeShare, ok bool) {
	if n == nil || parent == nil || n.Type != ElementNode {
		return k, false
	}
	k.tag = n.Tag
	switch n.Tag {
	case "html", "body", "slot", "#shadow-root":
		return k, false
	case "ul", "menu", "dir":
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Tag == "ul" || p.Tag == "ol" || p.Tag == "menu" || p.Tag == "dir" {
				k.depth++
			}
		}
		k.listType = n.Attrs["type"]
	case "ol", "li":
		k.listType = n.Attrs["type"]
	}
	if len(n.Attrs) > 0 {
		if _, has := n.Attrs["dir"]; has {
			return k, false
		}
		if _, has := n.Attrs["lang"]; has {
			return k, false
		}
	}
	return k, !documentRoot(n, parent)
}

const shareMix = 0x9E3779B97F4A7C15

func (sc *styleShare) hashNode(k nodeShare) uint64 {
	h := maphash.String(sc.seed, k.tag)
	if k.listType != "" || k.depth != 0 {
		h = h*shareMix ^ maphash.String(sc.seed, k.listType) + uint64(k.depth)
	}
	return h
}

// declsID hashes what the fold reads of a declaration list in cascade
// order — the declarations, and for the revert keywords their origin,
// layer and block — into two independent 64-bit values, the first seeded
// with h.
func (sc *styleShare) declsID(h uint64, decls []matchedDecl) (uint64, uint64) {
	g := h ^ 0x6A09E667F3BCC908
	for i := range decls {
		d := &decls[i]
		p, v := maphash.String(sc.seed, d.decl.Property), maphash.String(sc.seed, d.decl.Value)
		meta := uint64(d.tier)<<1 | uint64(uint32(d.layer))<<8 | uint64(uint32(d.context))<<32 ^ uint64(d.rule)<<48
		if d.decl.Important {
			meta |= 1
		}
		h = (h*shareMix ^ p) * shareMix
		h = (h ^ v) + meta
		g = bits.RotateLeft64(g, 23) + p*0xC2B2AE3D27D4EB4F
		g = bits.RotateLeft64(g^v, 31)*0x165667B19E3779F9 + meta
	}
	return h, g
}

// classOf is cs's inheritance class: the one it was sorted into when this
// pass computed it, else a class of its own.
func (sc *styleShare) classOf(cs *ComputedStyle) *inhClass {
	c := sc.class[cs]
	if c == nil {
		c = &inhClass{rep: cs}
		sc.class[cs] = c
		sc.nClasses++
	}
	return c
}

func (sc *styleShare) childVisible(k string) bool {
	v, ok := sc.visible[k]
	if !ok {
		v = childVisibleProp(sc.inherits, k) || shareVisibleProp[k]
		sc.visible[k] = v
	}
	return v
}

// shareVisibleProp are properties a child sees through its parent's
// height definiteness (resolveHeightDefiniteness), on top of
// childVisibleProp.
var shareVisibleProp = map[string]bool{
	"position": true, "top": true, "bottom": true, "inset": true, "inset-block": true,
	"inset-block-start": true, "inset-block-end": true, "align-self": true, "place-self": true,
}

// classify sorts cs — just interpreted for a node of kind node under
// parent, of class pc — into its inheritance class.
func (sc *styleShare) classify(cs, parent *ComputedStyle, pc *inhClass, node nodeShare) {
	h := sc.hashNode(node)
	for k, v := range cs.raw {
		if sc.childVisible(k) {
			// Order-free: a map has none.
			h += (maphash.String(sc.seed, k)*shareMix ^ maphash.String(sc.seed, v)) * shareMix
		}
	}
	key := shareKey{pc, h}
	for c := sc.classes[key]; c != nil; c = c.next {
		if c.node == node && sc.sameForChildren(c.rep, c.repParent, cs, parent) {
			sc.class[cs] = c
			return
		}
	}
	c := &inhClass{node: node, rep: cs, repParent: parent, next: sc.classes[key]}
	sc.classes[key] = c
	sc.class[cs] = c
	sc.nClasses++
}

// sameForChildren reports whether a (computed under ap) and b (under bp,
// a parent of ap's class, for the same kind of node) look the same to a
// child's cascade.
func (sc *styleShare) sameForChildren(a, ap, b, bp *ComputedStyle) bool {
	if a.Display != b.Display || a.HeightDefinite != b.HeightDefinite || a.HeightIntrinsicAuto != b.HeightIntrinsicAuto ||
		a.CenterBlocks != b.CenterBlocks || a.AlignItems != b.AlignItems || a.FlexDirection != b.FlexDirection ||
		a.WritingMode != b.WritingMode || a.Direction != b.Direction || a.cqUnits || b.cqUnits {
		return false
	}
	for k, v := range a.raw {
		if w, ok := b.raw[k]; (!ok || w != v) && sc.childVisible(k) {
			return false
		}
	}
	for k := range b.raw {
		if _, ok := a.raw[k]; !ok && sc.childVisible(k) {
			return false
		}
	}
	// The custom properties: each inherits its parent's table as it is
	// (equal, the parents being of one class), or the tables are compared.
	if a.customProps == ap.customProps && b.customProps == bp.customProps {
		return true
	}
	return propTablesEqual(a.customProps, b.customProps)
}

// cascadeStyle is n's style in state st under parent, without state
// variants: its cascade interpreted, or the style another element of the
// pass got from the same declarations under an equivalent parent. shared
// reports that the style is the cache's: read-only for the caller.
func cascadeStyle(n *Node, sheet *Stylesheet, st selectorState, rest *restMatches, record bool, parent *ComputedStyle, sc *styleShare) (cs *ComputedStyle, shared bool) {
	var node nodeShare
	ok := sc != nil
	if ok {
		if node, ok = nodeShareKey(n, parent); !ok {
			sc.skipped++
		}
	}
	if !ok {
		return interpret(n, mergedDeclsRest(n, sheet, st, rest, record, parent), parent, sheet.FontFamilies), false
	}
	bufp := declBufPool.Get().(*[]matchedDecl)
	decls := collectDecls(n, sheet, st, rest, record, (*bufp)[:0])
	defer func() { putDeclBuf(bufp, decls) }()
	pc := sc.classOf(parent)
	h, check := sc.declsID(sc.hashNode(node), decls)
	key := shareKey{pc, h}
	for e := sc.byDecls[key]; e != nil; e = e.next {
		if e.check == check && e.n == len(decls) && e.node == node {
			sc.hits++
			return e.cs, true
		}
	}
	sc.misses++
	nDecls := len(decls) // (the fold renames legacy aliases in decls)
	cs = interpret(n, foldDecls(n, sheet, decls, parent), parent, sheet.FontFamilies)
	if cs.cqUnits {
		return cs, false // resolved against n's own query containers
	}
	sc.byDecls[key] = &shareEntry{node: node, check: check, n: nDecls, cs: cs, next: sc.byDecls[key]}
	sc.classify(cs, parent, pc, node)
	return cs, true
}
