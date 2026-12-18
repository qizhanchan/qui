package htmlcss

// Ancestor filter: Blink's SelectorFilter fast reject. Matching a
// descendant selector (`.Box-row .octicon`) walks up from every candidate
// element; on GitHub's pull request page — 3 MB of CSS — that walk was most
// of a restyle. Each rule selector carries hashes of the names its
// ancestor compounds require, and each element a Bloom filter of the names
// on its ancestors: one missing bit and the selector cannot match. A Bloom
// filter answers "maybe" for names that are not there, never "no" for
// names that are, so the check only skips work.
//
// Blink keeps the filter as a stack during the style recalc walk; here it
// is cached on each node, computed from the parent's along the same Parent
// chain the matcher walks, and recomputed after any tree or attribute
// change (DOMGeneration), so every caller of the matcher can use it.

// ancestorBloom is a 256-bit Bloom filter with two bits per name.
type ancestorBloom [4]uint64

func (b *ancestorBloom) add(h uint32) {
	b[(h&255)>>6] |= 1 << (h & 63)
	g := h >> 8
	b[(g&255)>>6] |= 1 << (g & 63)
}

func (b *ancestorBloom) has(h uint32) bool {
	g := h >> 8
	return b[(h&255)>>6]&(1<<(h&63)) != 0 && b[(g&255)>>6]&(1<<(g&63)) != 0
}

// nameHash hashes a type, id or class name; kind keeps `.a` and `#a` apart.
func nameHash(kind byte, name string) uint32 {
	const prime = 16777619
	h := (2166136261 ^ uint32(kind)) * prime // FNV-1a
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(name[i])) * prime
	}
	return h
}

// ancestorHashes collects what s needs on the subject's ancestors: the
// type, id and classes of each compound reached from the subject through
// child and descendant combinators only. It stops at a sibling combinator
// (its compound is not an ancestor) and at what the matcher does not reach
// through the Parent chain: :host compounds, ::slotted() and ::part(). An
// `svg` type also matches an <img> standing in for one (svgStandIn), so
// types are left out for it.
func ancestorHashes(s Selector) []uint32 {
	var out []uint32
	for i := len(s.parts) - 1; i >= 1; i-- {
		if c := s.parts[i].comb; c != combDescendant && c != combChild {
			break
		}
		prev := s.parts[i-1].sel
		if prev.isHost() || len(prev.slotArgs) > 0 || prev.partName != "" {
			break
		}
		if prev.tag != "" && prev.tag != "*" && prev.tag != "svg" {
			out = append(out, nameHash('t', prev.tag))
		}
		if prev.id != "" {
			out = append(out, nameHash('#', prev.id))
		}
		for _, c := range prev.classes {
			out = append(out, nameHash('.', c))
		}
	}
	return out
}

// ancestorsMayHave reports whether every hash in need may be among the
// names on n's ancestors (false: certainly not).
func (n *Node) ancestorsMayHave(need []uint32) bool {
	b := n.ancestors()
	for _, h := range need {
		if !b.has(h) {
			return false
		}
	}
	return true
}

// ancestors returns n's ancestor filter, computing it (and its ancestors')
// when the DOM changed since.
func (n *Node) ancestors() *ancestorBloom {
	gen := domGen.Load() + 1
	if n.ancGen == gen {
		return &n.ancBloom
	}
	// Up to the nearest ancestor still current, then down again.
	var chain []*Node
	p := n.Parent
	for p != nil && p.ancGen != gen {
		chain = append(chain, p)
		p = p.Parent
	}
	var b ancestorBloom
	if p != nil {
		b = p.ancBloom
		p.addNames(&b)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		c := chain[i]
		c.ancBloom, c.ancGen = b, gen
		c.addNames(&b)
	}
	n.ancBloom, n.ancGen = b, gen
	return &n.ancBloom
}

// addNames adds n's own type, id and classes to b.
func (n *Node) addNames(b *ancestorBloom) {
	if n.Type != ElementNode {
		return
	}
	b.add(nameHash('t', n.Tag))
	if id := n.ID(); id != "" {
		b.add(nameHash('#', id))
	}
	for _, c := range n.classFields() {
		b.add(nameHash('.', c))
	}
}
