package selector_test

import (
	"testing"

	"github.com/qizhanchan/qui/htmlcss/internal/selector"
	"github.com/qizhanchan/qui/htmlcss/internal/selector/minitok"
)

func mustParse(t *testing.T, src string, opt selector.Options) *selector.List {
	t.Helper()
	l, err := minitok.Parse(src, opt)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	return l
}

func nested(t *testing.T, parent, child string) (*selector.List, *selector.NestParent, error) {
	t.Helper()
	np := &selector.NestParent{List: mustParse(t, parent, selector.Options{})}
	l, err := minitok.Parse(child, selector.Options{Nest: np})
	return l, np, err
}

// Ported from WPT css/css-nesting/parsing.html: the inner rule's selectorText
// for `${parent} { ${sel} { color: green; }}`.
func TestNestingParsingWPT(t *testing.T) {
	cases := []struct{ sel, want, parent string }{
		// basic usage
		{"&", "&", ""},
		{"&.bar", "&.bar", ""},
		{"& .bar", "& .bar", ""},
		{"& > .bar", "& > .bar", ""},
		// relative selector
		{"> .bar", "& > .bar", ""},
		{"> & .bar", "& > & .bar", ""},
		{"+ .bar &", "& + .bar &", ""},
		{"+ .bar, .foo, > .baz", "& + .bar, & .foo, & > .baz", ""},
		// implicit relative (and not)
		{".foo", "& .foo", ""},
		{".test > & .bar", ".test > & .bar", ""},
		{".foo, .foo &", "& .foo, .foo &", ""},
		{".foo, .bar", "& .foo, & .bar", ""},
		{":is(.bar, .baz)", "& :is(.bar, .baz)", ""},
		{"&:is(.bar, .baz)", "&:is(.bar, .baz)", ""},
		{":is(.bar, &.baz)", ":is(.bar, &.baz)", ""},
		{"&:is(.bar, &.baz)", "&:is(.bar, &.baz)", ""},
		// mixing the nesting selector with other simple selectors
		{"div&", "div&", ""},
		{".class&", ".class&", ""},
		{"&.class", "&.class", ""},
		{"[attr]&", "[attr]&", ""},
		{"&[attr]", "&[attr]", ""},
		{"#id&", "#id&", ""},
		{"&#id", "&#id", ""},
		{":hover&", ":hover&", ""},
		{"&:hover", "&:hover", ""},
		{":is(div)&", ":is(div)&", ""},
		{"&:is(div)", "&:is(div)", ""},
		// multiple nesting selectors
		{"& .bar & .baz & .qux", "& .bar & .baz & .qux", ""},
		{"&&", "&&", ""},
		// selector lists
		{"& > section, & > article", "& > section, & > article", ""},
		{"& + .baz, &.qux", "& + .baz, &.qux", ".foo, .bar"},
		// css-nesting/cssom.html: selectorText setter and insertRule cases.
		{"div.b .c &", "div.b .c &", ".a"},
		{".c div.b &, div &", ".c div.b &, div &", ".a"},
		{"div &", "div &", ".a"},
		// cssom.html: an invalid item containing & is kept and suppresses
		// the implicit '& '.
		{":is(!& .foo, .b)", ":is(!& .foo, .b)", ".a"},
		// nesting-type-selector.html: a nested type selector is "& div".
		{"div", "& div", ":root"},
		// has-nesting.html
		{":has(> &)", ":has(> &)", "li:has(strong)"},
	}
	for _, c := range cases {
		parent := c.parent
		if parent == "" {
			parent = ".foo"
		}
		l, _, err := nested(t, parent, c.sel)
		if err != nil {
			t.Errorf("%s { %s }: %v", parent, c.sel, err)
			continue
		}
		if got := l.String(); got != c.want {
			t.Errorf("%s { %s }: selectorText %q, want %q", parent, c.sel, got, c.want)
		}
	}
	// testInvalidNestingSelector("&div"): a type selector must come first.
	if _, _, err := nested(t, ".foo", "&div"); err == nil {
		t.Errorf(".foo { &div }: parsed, want invalid")
	}
	// cssom.html: "% {}" inserted into a nested context is invalid.
	if _, _, err := nested(t, ".a", "%"); err == nil {
		t.Errorf(".a { %% }: parsed, want invalid")
	}
}

// css-nesting/nest-containing-forgiving.html: an :is() item dropped by the
// forgiving parser still makes the selector contain '&', so no implicit
// descendant '&' is prepended and ":is(.test-1, !&)" matches .test-1 itself.
func TestNestContainingForgiving(t *testing.T) {
	for _, sel := range []string{":is(.test-1, !&)", ":is(.test-2, :unknown(div,&))"} {
		l, _, err := nested(t, ".does-not-exist", sel)
		if err != nil {
			t.Fatalf("%s: %v", sel, err)
		}
		c := l.Items[0]
		if !c.ContainsNesting {
			t.Errorf("%s: ContainsNesting = false", sel)
		}
		if len(c.Compounds) != 1 {
			t.Errorf("%s: got %d compounds (%q); want no implicit '&' prefix", sel, len(c.Compounds), c.String())
		}
		if got := l.String(); got != sel {
			t.Errorf("serialized %q, want %q", got, sel)
		}
	}
}

// css-nesting-1 §3: '&' is :is(<parent list>), so it takes the parent list's
// maximum specificity, also when implicit (§2), and it cannot represent
// pseudo-elements.
func TestNestingSpecificity(t *testing.T) {
	cases := []struct {
		parent, sel string
		want        selector.Specificity
	}{
		// css-nesting-1 §3 example: "#a, b { & c { } }" → [1,0,1].
		{"#a, b", "& c", selector.Specificity{A: 1, C: 1}},
		// §2: ".foo { > .bar }" equals ".foo { & > .bar }".
		{".foo", "> .bar", selector.Specificity{B: 2}},
		{".foo", "& > .bar", selector.Specificity{B: 2}},
		{".foo", ".bar", selector.Specificity{B: 2}},
		// css-nesting/nested-declarations-matching.html:
		// ":is(&, div.nomatch2)" under ".trailing_specificity" is (0,1,1).
		{".trailing_specificity", ":is(&, div.nomatch2)", selector.Specificity{B: 1, C: 1}},
		{"#nomatch, .x", ":where(&)", selector.Specificity{}},
		// contextually-invalid-selectors-001.html: "*, ::before { & * }" —
		// '&' represents only '*' (pseudo-element items are dropped).
		{"*, ::before", "& *", selector.Specificity{}},
		{"div::before, .a", "&", selector.Specificity{B: 1}},
		{"a, b", "&&", selector.Specificity{C: 2}},
	}
	for _, c := range cases {
		l, _, err := nested(t, c.parent, c.sel)
		if err != nil {
			t.Errorf("%s { %s }: %v", c.parent, c.sel, err)
			continue
		}
		if got := l.Items[0].Specificity(); got != c.want {
			t.Errorf("%s { %s }: specificity %v, want %v", c.parent, c.sel, got, c.want)
		}
	}

	// top-level-parent-pseudo-specificity.html: a top-level '&' matches like
	// :scope/:root and has zero specificity, also inside :where().
	for _, sel := range []string{"&", ":where(&)"} {
		l := mustParse(t, sel, selector.Options{})
		if got := l.Items[0].Specificity(); got != (selector.Specificity{}) {
			t.Errorf("top-level %q: specificity %v, want 0", sel, got)
		}
		if l.Items[0].Compounds[0].Simples[0].Kind == selector.KindNesting && l.Items[0].Compounds[0].Simples[0].Parent != nil {
			t.Errorf("top-level %q: & has a parent", sel)
		}
	}
	// supports-is-consistent.html: "@supports selector(&)" is true.
	if _, err := minitok.Parse("&", selector.Options{Supports: true}); err != nil {
		t.Errorf("selector(&) unsupported: %v", err)
	}
}

// contextually-invalid-selectors-003.html: "div::before { & { } }" — '&'
// cannot represent the pseudo-element, so it resolves to nothing.
func TestNestingResolvesWithoutPseudoElements(t *testing.T) {
	np := &selector.NestParent{List: mustParse(t, "div::before", selector.Options{})}
	if got := np.Resolved(); len(got) != 0 {
		t.Errorf("& under div::before resolves to %d selectors, want 0", len(got))
	}
}

// css-nesting/set-selector-text.html and cssom.html "Mutating the
// selectorText of outer rule invalidates inner rules": '&' points at the
// parent's list holder, so replacing the parent's selector re-resolves it.
func TestNestingFollowsParentMutation(t *testing.T) {
	l, np, err := nested(t, ".a", "& .x")
	if err != nil {
		t.Fatal(err)
	}
	m := selector.Analyze(l.Items[0])
	if len(m.All.Classes) != 2 || m.All.Classes[0] != "a" {
		t.Fatalf("classes before mutation: %v", m.All.Classes)
	}
	np.List = mustParse(t, ".b", selector.Options{})
	m = selector.Analyze(l.Items[0])
	if len(m.All.Classes) != 2 || m.All.Classes[0] != "b" || m.All.Classes[1] != "x" {
		t.Errorf("classes after mutation: %v, want [b x]", m.All.Classes)
	}
	if got := l.String(); got != "& .x" {
		t.Errorf("serialization %q changed", got)
	}
}
