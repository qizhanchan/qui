package cssprops

import (
	"errors"
	"strings"
)

// maxSteps bounds the backtracking search; a grammar that needs more is
// reported as ErrTooComplex rather than hanging.
const maxSteps = 2_000_000

// ErrTooComplex is returned when matching exceeded maxSteps.
var ErrTooComplex = errors.New("cssprops: grammar match exceeded the step budget")

// matcher matches component values against a grammar AST
// (css-values-4 §2). It is a backtracking matcher written in
// continuation-passing style: every term calls k with each position it
// can end at, so juxtaposition, && and || explore all splits.
type matcher struct {
	reg   *registry
	steps int
	// channelKW is set inside a relative color function (css-color-5 §4):
	// its channel keywords stand for numbers there.
	channelKW map[string]bool
	// excluded are keywords a <custom-ident> may not take in the property
	// being validated (css-values-4 §4.2).
	excluded map[string]bool
	// unresolved collects type names with no definition.
	unresolved map[string]bool
}

// MatchGrammar reports whether vals (whitespace allowed) match g exactly.
func MatchGrammar(g *Node, vals []ComponentValue) (bool, error) {
	m := &matcher{reg: defaultRegistry()}
	in := stripWS(vals)
	ok := m.node(g, in, 0, func(j int) bool { return j == len(in) })
	if m.steps > maxSteps {
		return false, ErrTooComplex
	}
	return ok, nil
}

func (m *matcher) node(n *Node, in []ComponentValue, i int, k func(int) bool) bool {
	m.steps++
	if m.steps > maxSteps {
		return false
	}
	if !n.multiplied() {
		return m.single(n, in, i, k)
	}
	if n.NonEmpty && n.Min == 1 && n.Max == 1 && !n.Comma {
		return m.single(n, in, i, func(j int) bool { return j > i && k(j) })
	}
	if n.NonEmpty {
		return m.repeat(n, in, i, i, 0, func(j int) bool { return j > i && k(j) })
	}
	return m.repeat(n, in, i, i, 0, k)
}

// repeat matches n's term between n.Min and n.Max times, greedily.
func (m *matcher) repeat(n *Node, in []ComponentValue, start, i, count int, k func(int) bool) bool {
	if n.Max < 0 || count < n.Max {
		at := i
		ok := true
		if count > 0 && n.Comma {
			if i < len(in) && in[i].Kind() == KindComma {
				at = i + 1
			} else {
				ok = false
			}
		}
		if ok && m.single(n, in, at, func(j int) bool {
			if j == at && count >= n.Min {
				return false // no progress
			}
			if j == at && n.Comma {
				return false // an empty list item
			}
			return m.repeat(n, in, start, j, count+1, k)
		}) {
			return true
		}
	}
	if count >= n.Min {
		return k(i)
	}
	return false
}

func (m *matcher) single(n *Node, in []ComponentValue, i int, k func(int) bool) bool {
	switch n.Kind {
	case NodeKeyword:
		if i < len(in) && keywordMatches(n.Name, in[i]) {
			return k(i + 1)
		}
		return false
	case NodeLiteral:
		if i < len(in) && literalMatches(n.Name, in[i]) {
			return k(i + 1)
		}
		return false
	case NodeType:
		return m.typ(n, in, i, k)
	case NodeFunction:
		if i >= len(in) || in[i].Kind() != KindFunction || !strings.EqualFold(in[i].Text(), n.Name) {
			return false
		}
		if !m.args(n.Children[0], in[i], isColorFunction(n.Name)) {
			return false
		}
		return k(i + 1)
	case NodeBlock:
		if i >= len(in) || in[i].Kind() != KindBlock || in[i].Text() != n.Name {
			return false
		}
		if !m.args(n.Children[0], in[i], false) {
			return false
		}
		return k(i + 1)
	case NodeSeq:
		return m.seq(n.Children, in, i, k)
	case NodeOneOf:
		for _, c := range n.Children {
			if m.node(c, in, i, k) {
				return true
			}
		}
		return false
	case NodeAnyOf:
		return m.someOf(n, 0, in, i, k, false)
	case NodeAllOf:
		return m.someOf(n, 0, in, i, k, true)
	}
	return false
}

// args matches a function's or block's contents against g.
func (m *matcher) args(g *Node, fn ComponentValue, color bool) bool {
	args := stripWS(fn.Children())
	if g == nil {
		return len(args) == 0
	}
	saved := m.channelKW
	if color && len(args) > 0 && args[0].Kind() == KindIdent && strings.EqualFold(args[0].Text(), "from") {
		m.channelKW = channelKeywordsFor(fn.Text(), args)
	}
	ok := m.node(g, args, 0, func(j int) bool { return j == len(args) })
	m.channelKW = saved
	return ok
}

func isColorFunction(name string) bool {
	switch strings.ToLower(name) {
	case "rgb", "rgba", "hsl", "hsla", "hwb", "lab", "lch", "oklab", "oklch", "color", "alpha":
		return true
	}
	return false
}

// channelKeywordsFor returns the channel keywords of a relative color
// function (css-color-5 §4.1-§4.7).
func channelKeywordsFor(fn string, args []ComponentValue) map[string]bool {
	switch strings.ToLower(fn) {
	case "rgb", "rgba":
		return lowerSet("r g b alpha")
	case "hsl", "hsla":
		return lowerSet("h s l alpha")
	case "hwb":
		return lowerSet("h w b alpha")
	case "lab", "oklab":
		return lowerSet("l a b alpha")
	case "lch", "oklch":
		return lowerSet("l c h alpha")
	case "alpha":
		return lowerSet("alpha")
	case "color":
		// color(from <color> <colorspace> ...): xyz spaces use x y z.
		for _, a := range args {
			if a.Kind() == KindIdent {
				switch strings.ToLower(a.Text()) {
				case "xyz", "xyz-d50", "xyz-d65":
					return lowerSet("x y z alpha")
				}
			}
		}
		return lowerSet("r g b alpha")
	}
	return nil
}

func keywordMatches(kw string, v ComponentValue) bool {
	switch v.Kind() {
	case KindIdent:
		return strings.EqualFold(kw, v.Text())
	case KindNumber:
		// Numeric keywords in grammars ("0", "1").
		if f, ok := parseNumberKeyword(kw); ok {
			return v.Number() == f
		}
	}
	return false
}

func literalMatches(lit string, v ComponentValue) bool {
	switch lit {
	case ",":
		return v.Kind() == KindComma
	case ":":
		return v.Kind() == KindColon
	case ";":
		return v.Kind() == KindSemicolon
	}
	return v.Kind() == KindDelim && v.Text() == lit
}

// seq matches a juxtaposition, applying the comma omission rules of
// css-values-4 §2.6: a comma written in the grammar is omitted when the
// terms on either side of it are omitted, so only commas between
// non-empty comma-separated segments are consumed.
func (m *matcher) seq(items []*Node, in []ComponentValue, i int, k func(int) bool) bool {
	segs := splitCommas(items)
	if len(segs) == 1 {
		return m.items(items, in, i, k)
	}
	return m.segs(segs, false, in, i, k)
}

// splitCommas splits a juxtaposition at its commas. A comma that starts or
// ends the sequence ("[ <cursor-image> , ]*") separates no terms, so the
// omission rule cannot apply to it; it stays a plain literal.
func splitCommas(items []*Node) [][]*Node {
	var segs [][]*Node
	cur := []*Node{}
	for idx, it := range items {
		if it.Kind == NodeLiteral && it.Name == "," && !it.multiplied() && idx > 0 && idx < len(items)-1 {
			segs = append(segs, cur)
			cur = []*Node{}
			continue
		}
		cur = append(cur, it)
	}
	return append(segs, cur)
}

func (m *matcher) segs(segs [][]*Node, nonEmptyBefore bool, in []ComponentValue, i int, k func(int) bool) bool {
	if len(segs) == 0 {
		return k(i)
	}
	seg, rest := segs[0], segs[1:]
	if !nonEmptyBefore {
		return m.items(seg, in, i, func(j int) bool { return m.segs(rest, j > i, in, j, k) })
	}
	if i < len(in) && in[i].Kind() == KindComma {
		if m.items(seg, in, i+1, func(j int) bool { return j > i+1 && m.segs(rest, true, in, j, k) }) {
			return true
		}
	}
	return m.items(seg, in, i, func(j int) bool { return j == i && m.segs(rest, true, in, j, k) })
}

func (m *matcher) items(items []*Node, in []ComponentValue, i int, k func(int) bool) bool {
	if len(items) == 0 {
		return k(i)
	}
	return m.node(items[0], in, i, func(j int) bool { return m.items(items[1:], in, j, k) })
}

// someOf matches "a || b || c" (at least one, any order) and, with all,
// "a && b && c" (every term, any order; terms that can match nothing may
// be left out).
func (m *matcher) someOf(n *Node, used uint64, in []ComponentValue, i int, k func(int) bool, all bool) bool {
	for ci, c := range n.Children {
		bit := uint64(1) << uint(ci)
		if used&bit != 0 {
			continue
		}
		if m.node(c, in, i, func(j int) bool {
			return j > i && m.someOf(n, used|bit, in, j, k, all)
		}) {
			return true
		}
	}
	if all {
		for ci, c := range n.Children {
			if used&(uint64(1)<<uint(ci)) != 0 {
				continue
			}
			if !m.node(c, in, i, func(j int) bool { return j == i }) {
				return false
			}
		}
		return k(i)
	}
	if used == 0 {
		return false
	}
	return k(i)
}

// typ matches a <type> or <'property'> reference.
func (m *matcher) typ(n *Node, in []ComponentValue, i int, k func(int) bool) bool {
	if n.Property {
		g := m.reg.propertyGrammar(n.Name)
		if g == nil {
			m.unresolve("'" + n.Name + "'")
			return false
		}
		return m.node(g, in, i, k)
	}
	name := strings.ToLower(n.Name)
	if p := primitives[name]; p != nil {
		return p(m, n, in, i, k)
	}
	if g := m.reg.production(n.Name); g != nil {
		return m.node(g, in, i, k)
	}
	m.unresolve(n.Name)
	return false
}

func (m *matcher) unresolve(name string) {
	if m.unresolved == nil {
		m.unresolved = map[string]bool{}
	}
	m.unresolved[name] = true
}
