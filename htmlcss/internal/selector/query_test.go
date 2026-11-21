package selector_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/qizhanchan/qui/htmlcss/internal/selector"
)

// A tiny reference matcher over a toy tree. It is test-only: it checks that
// the AST's shape (compound order, combinator direction, relative :has()
// arguments, forgiving placeholders) means what the spec says, by running
// WPT css/selectors/query/*.html.

type node struct {
	tag     string
	id      string
	classes []string
	parent  *node
	kids    []*node
}

func el(tag, id, class string, kids ...*node) *node {
	n := &node{tag: tag, id: id}
	if class != "" {
		n.classes = strings.Fields(class)
	}
	for _, k := range kids {
		k.parent = n
		n.kids = append(n.kids, k)
	}
	return n
}

func (n *node) index() int {
	if n.parent == nil {
		return 0
	}
	for i, k := range n.parent.kids {
		if k == n {
			return i
		}
	}
	return -1
}

func (n *node) prev() *node {
	if i := n.index(); i > 0 {
		return n.parent.kids[i-1]
	}
	return nil
}

func matchList(l *selector.List, n *node, scope *node) bool {
	for _, c := range l.Items {
		if matchComplex(c, len(c.Compounds)-1, n, scope) {
			return true
		}
	}
	return false
}

func matchComplex(c *selector.Complex, i int, n *node, scope *node) bool {
	if c.Unparsed || !matchCompound(c.Compounds[i], n, scope) {
		return false
	}
	if i == 0 {
		return true
	}
	switch c.Combinators[i-1] {
	case selector.CombDescendant:
		for a := n.parent; a != nil; a = a.parent {
			if matchComplex(c, i-1, a, scope) {
				return true
			}
		}
	case selector.CombChild:
		return n.parent != nil && matchComplex(c, i-1, n.parent, scope)
	case selector.CombNextSibling:
		p := n.prev()
		return p != nil && matchComplex(c, i-1, p, scope)
	case selector.CombSubsequentSibling:
		for p := n.prev(); p != nil; p = p.prev() {
			if matchComplex(c, i-1, p, scope) {
				return true
			}
		}
	}
	return false
}

// matchRelative matches a :has() argument item anchored at anchor: the
// leftmost compound must stand in relation c.Relative to the anchor, and the
// rest of the chain must follow forward from there.
func matchRelative(c *selector.Complex, anchor, scope *node) bool {
	for _, f := range related(anchor, c.Relative) {
		if pathFrom(c, 0, f, scope) {
			return true
		}
	}
	return false
}

func related(f *node, comb selector.Combinator) []*node {
	var out []*node
	switch comb {
	case selector.CombChild:
		out = f.kids
	case selector.CombDescendant:
		var walk func(*node)
		walk = func(y *node) {
			for _, k := range y.kids {
				out = append(out, k)
				walk(k)
			}
		}
		walk(f)
	case selector.CombNextSibling:
		if f.parent != nil && f.index()+1 < len(f.parent.kids) {
			out = []*node{f.parent.kids[f.index()+1]}
		}
	case selector.CombSubsequentSibling:
		if f.parent != nil {
			out = f.parent.kids[f.index()+1:]
		}
	}
	return out
}

// pathFrom reports whether compounds i.. match a forward chain from f.
func pathFrom(c *selector.Complex, i int, f, scope *node) bool {
	if !matchCompound(c.Compounds[i], f, scope) {
		return false
	}
	if i == len(c.Compounds)-1 {
		return true
	}
	for _, y := range related(f, c.Combinators[i]) {
		if pathFrom(c, i+1, y, scope) {
			return true
		}
	}
	return false
}

func matchCompound(cp *selector.Compound, n *node, scope *node) bool {
	for _, s := range cp.Simples {
		switch s.Kind {
		case selector.KindType:
			if s.Name != n.tag {
				return false
			}
		case selector.KindUniversal:
		case selector.KindID:
			if s.Name != n.id {
				return false
			}
		case selector.KindClass:
			found := false
			for _, c := range n.classes {
				found = found || c == s.Name
			}
			if !found {
				return false
			}
		case selector.KindNesting:
			if s.Parent == nil {
				if n != scope {
					return false
				}
			} else if !matchList(&selector.List{Items: s.Parent.Resolved()}, n, scope) {
				return false
			}
		case selector.KindPseudoClass:
			switch s.Pseudo {
			case selector.PseudoIs, selector.PseudoWhere:
				if !matchList(s.Args, n, scope) {
					return false
				}
			case selector.PseudoNot:
				if matchList(s.Args, n, scope) {
					return false
				}
			case selector.PseudoHas:
				ok := false
				for _, c := range s.Args.Items {
					ok = ok || matchRelative(c, n, scope)
				}
				if !ok {
					return false
				}
			case selector.PseudoScope:
				if n != scope {
					return false
				}
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

func query(root *node, l *selector.List) []string {
	var out []string
	var walk func(*node)
	walk = func(n *node) {
		if matchList(l, n, root) && n.id != "" {
			out = append(out, n.id)
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(root)
	return out
}

// The document of WPT css/selectors/query/query-is.html and query-where.html.
func queryDoc() *node {
	return el("html", "", "", el("body", "", "",
		el("div", "a1", "a",
			el("div", "b1", "b"),
			el("div", "c1", "c"),
			el("div", "d", "c"),
			el("div", "e1", "e"),
			el("div", "f1", "f"),
			el("div", "", "g",
				el("div", "b2", "b",
					el("div", "b3", "b"))),
			el("div", "h1", "h")),
		el("div", "c2", "c",
			el("div", "a2", "a"),
			el("div", "e2", "e"))))
}

func TestWPTSelectorsQuery(t *testing.T) {
	doc := queryDoc()
	cases := []struct {
		sel  string
		want []string
	}{
		{".a :is(.b, .c)", []string{"b1", "c1", "d", "b2", "b3"}},
		{".a :is(.c#d, .e)", []string{"d", "e1"}},
		{".a :is(.e+.f, .g>.b, .h)", []string{"f1", "b2", "h1"}},
		{".a+:is(.b+.f, :is(.c>.e, .g))", []string{"e2"}},
		{".a :is(:where(:where(.b ~ .c)))", []string{"c1", "d"}},
		{".b + :is(.c + .c + .c, .b + .c:not(span), .b + .c + .e) ~ .h", []string{"h1"}},
	}
	pass := 0
	for _, c := range cases {
		for _, pseudo := range []string{"is", "where"} {
			sel := c.sel
			if pseudo == "where" {
				// query-where.html is query-is.html with :is and :where swapped.
				sel = strings.NewReplacer(":is(", ":where(", ":where(", ":is(").Replace(sel)
			}
			l := mustParse(t, sel, selector.Options{})
			if got := query(doc, l); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%q matched %v, want %v", sel, got, c.want)
				continue
			}
			if got := l.String(); mustParse(t, got, selector.Options{}).String() != got {
				t.Errorf("%q does not round-trip", sel)
			}
			pass++
		}
	}
	t.Logf("WPT selectors/query: %d/%d", pass, 2*len(cases))
}

// WPT css/selectors/parsing/parse-has-disallow-nesting-has-inside-has.html:
// :has() nested in :is()/:where() inside :has() is dropped by the forgiving
// list, so the inner item never matches but its siblings still do.
func TestHasInsideHasNeverMatches(t *testing.T) {
	doc := el("html", "root", "", el("head", "", "", el("script", "", "")), el("body", "", "", el("div", "", "")))
	cases := []struct {
		sel  string
		want bool
	}{
		{":has(:is(:has(*)))", false},
		{":has(:where(:has(*)))", false},
		{":has(:is(:has(*), script))", true},
		{":has(:where(:has(*), script))", true},
	}
	for _, c := range cases {
		l := mustParse(t, c.sel, selector.Options{})
		if got := matchList(l, doc, doc); got != c.want {
			t.Errorf("documentElement.matches(%q) = %v, want %v", c.sel, got, c.want)
		}
	}
}

// css-nesting/top-level-is-scope.html: outside nesting '&' is :scope.
func TestTopLevelNestingIsScope(t *testing.T) {
	p := el("div", "p", "",
		el("div", "level1", "match", el("div", "level2", "match")))
	doc := el("html", "", "", p)
	_ = doc
	for _, c := range []struct {
		sel  string
		want []string
	}{
		{"& .match", []string{"level1", "level2"}},
		{"& > .match", []string{"level1"}},
	} {
		l := mustParse(t, c.sel, selector.Options{})
		var got []string
		var walk func(*node)
		walk = func(n *node) {
			for _, k := range n.kids {
				if matchList(l, k, p) {
					got = append(got, k.id)
				}
				walk(k)
			}
		}
		walk(p)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("p.querySelectorAll(%q) = %v, want %v", c.sel, got, c.want)
		}
	}
}
