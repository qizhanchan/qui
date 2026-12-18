package selector_test

import (
	"reflect"
	"testing"

	"github.com/qizhanchan/qui/htmlcss/internal/selector"
	"github.com/qizhanchan/qui/htmlcss/internal/selector/minitok"
)

// selectors-4 §15 examples, plus the rules for :is/:not/:has/:where,
// :nth-child(of S), :host()/::slotted() (css-shadow-1) and forgiving items.
func TestSpecificity(t *testing.T) {
	type sp = selector.Specificity
	cases := []struct {
		sel  string
		want sp
	}{
		{"*", sp{}},
		{"LI", sp{C: 1}},
		{"UL LI", sp{C: 2}},
		{"UL OL+LI", sp{C: 3}},
		{"H1 + *[REL=up]", sp{B: 1, C: 1}},
		{"UL OL LI.red", sp{B: 1, C: 3}},
		{"LI.red.level", sp{B: 2, C: 1}},
		{"#x34y", sp{A: 1}},
		{"#s12:not(FOO)", sp{A: 1, C: 1}},
		{".foo :is(.bar, #baz)", sp{A: 1, B: 1}},
		{":is(em, #foo)", sp{A: 1}},
		{".qux:where(em, #foo#bar#baz)", sp{B: 1}},
		{":nth-child(even of li, .item)", sp{B: 2}},
		{":not(em, strong#foo)", sp{A: 1, C: 1}},
		// Repeated simple selectors count each time (selectors-4 §15 note;
		// audit L01: "#a#b" is (2,0,0)).
		{"#a#b", sp{A: 2}},
		{".a.a", sp{B: 2}},
		{"a::before", sp{C: 2}},
		{"a:before", sp{C: 2}},
		{":has(> .a #b)", sp{A: 1, B: 1}},
		{":host", sp{B: 1}},
		{":host(.a)", sp{B: 2}},
		{":host-context(#x)", sp{A: 1, B: 1}},
		{"::slotted(span.a)", sp{B: 1, C: 2}},
		{"::part(x)", sp{C: 1}},
		{":nth-child(2n)", sp{B: 1}},
		// Dropped forgiving items count zero (selectors-4 §4.1).
		{":is(:bogus, .a)", sp{B: 1}},
		{":is(#a:bogus)", sp{}},
	}
	for _, c := range cases {
		l, err := minitok.Parse(c.sel, selector.Options{})
		if err != nil {
			t.Errorf("%q: %v", c.sel, err)
			continue
		}
		if got := l.Items[0].Specificity(); got != c.want {
			t.Errorf("%q: specificity %v, want %v", c.sel, got, c.want)
		}
	}
}

// Failure policies: a selector list fails as a whole, :is()/:where() forgive,
// :not()/:has() do not, :has() cannot contain :has() or pseudo-elements, and
// unknown pseudo-classes/pseudo-elements invalidate (selectors-4 §3.9, §4).
// Audit H04: "div[]" and ":not(:unknown)" must be invalid.
func TestValidity(t *testing.T) {
	invalid := []string{
		"", " ", ",", "a,", ",a", "a,,b", "a, :unknown", ":unknown", "::unknown",
		"div[]", ":not(:unknown)", ":not(.a, ::before)", ":has(:has(a))", ":has(::before)",
		":has(:is(.a), :bogus)", "a >", "> a", "a + + b", "a::before b", "a::before > b",
		"::before::after", ":before()", "::-webkit-jkl()", ":-webkit-unknown", "#1a", ".1a",
		"[a=]", "[a b]", "[a=b c]", "[a=b i s]", "[*]", "[a=1]", ":nth-child(2 of)",
		":nth-of-type(2 of a)", ":nth-child(2 of ::before)", ":host(a b)", "::slotted(a b)",
		":host(a, b)", "ns|a", ":dir()", ":dir(1)", ":lang()", ":lang(en,)", "::part()",
		"a || b", "&div", "a|", ":scope:hover::part(x)::part(y)", "::highlight(*)",
		"::scroll-button(sideways)", "::picker(option)", "::view-transition-group(default)",
		":is(\"a\nb\")", ":is(.a, url(b c))", ":is(.a, ])",
	}
	for _, s := range invalid {
		if l, err := minitok.Parse(s, selector.Options{}); err == nil {
			t.Errorf("%q parsed as %q, want invalid", s, l.String())
		}
	}
	valid := map[string]string{
		":is(:unknown)":                ":is(:unknown)",
		":is(, .a, :bogus, ::before)":  ":is(, .a, :bogus, ::before)",
		":where()":                     ":where()",
		":is(.a,)":                     ":is(.a, )",
		"a:not(.b):not(:is(:bogus))":   "a:not(.b):not(:is(:bogus))",
		"::-webkit-Unknown-Thing":      "::-webkit-unknown-thing",
		"::BEFORE":                     "::before",
		":HOVER":                       ":hover",
		"DIV.Foo":                      "div.Foo",
		"[DATA-X=Y]":                   `[data-x="Y"]`,
		`[a="b"i]`:                     `[a="b" i]`,
		`[a=b S]`:                      `[a="b" s]`,
		"::before::marker":             "::before::marker",
		"::slotted(a)::before":         "::slotted(a)::before",
		"::-webkit-scrollbar:vertical": "::-webkit-scrollbar:vertical",
		"::selection:window-inactive":  "::selection:window-inactive",
		":nth-child(2n+1 OF .a, .b)":   ":nth-child(2n+1 of .a, .b)",
		":heading(1, 2)":               ":heading(1, 2)",
	}
	for s, want := range valid {
		l, err := minitok.Parse(s, selector.Options{})
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		if got := l.String(); got != want {
			t.Errorf("%q serialized as %q, want %q", s, got, want)
		}
	}
	// XML documents keep the case of type and attribute names.
	if l, err := minitok.Parse("DIV[DATA-X]", selector.Options{XML: true}); err != nil || l.String() != "DIV[DATA-X]" {
		t.Errorf("XML mode: %v %v", l, err)
	}
}

// The column combinator (selectors-5) is in the AST but only parses when
// enabled; Chrome does not support it.
func TestColumnCombinator(t *testing.T) {
	if _, err := minitok.Parse("col.selected || td", selector.Options{}); err == nil {
		t.Error("'||' parsed without AllowColumn")
	}
	l, err := minitok.Parse("col.selected||td", selector.Options{AllowColumn: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.String(); got != "col.selected || td" {
		t.Errorf("serialized %q", got)
	}
	if l.Items[0].Combinators[0] != selector.CombColumn {
		t.Errorf("combinator %v", l.Items[0].Combinators[0])
	}
}

// Aliases keep their spelling and share the canonical pseudo kind; the
// registry knows Blink's UA-part names.
func TestPseudoRegistry(t *testing.T) {
	cases := map[string]selector.PseudoID{
		"::-webkit-input-placeholder":  selector.PseudoPlaceholder,
		"::-webkit-file-upload-button": selector.PseudoFileSelectorButton,
		"::file-selector-button":       selector.PseudoFileSelectorButton,
		":-webkit-autofill":            selector.PseudoAutofill,
		":-webkit-any-link":            selector.PseudoAnyLink,
		":-webkit-full-screen":         selector.PseudoFullscreen,
		"::-webkit-scrollbar-thumb":    selector.PseudoScrollbarThumb,
		"::-webkit-slider-thumb":       selector.PseudoWebkitCustom,
		"::-webkit-whatever":           selector.PseudoWebkitCustom,
		":before":                      selector.PseudoBefore,
	}
	for src, want := range cases {
		l, err := minitok.Parse(src, selector.Options{})
		if err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		s := l.Items[0].Compounds[0].Simples[0]
		if s.Pseudo != want {
			t.Errorf("%q: pseudo %v, want %v", src, s.Pseudo, want)
		}
	}
	if !selector.WebkitUAPart("-webkit-slider-thumb") || selector.WebkitUAPart("-webkit-whatever") {
		t.Error("WebkitUAPart")
	}
	if !selector.PseudoBefore.IsElement() || selector.PseudoHover.IsElement() {
		t.Error("IsElement")
	}
}

// One visitor yields matching and invalidation metadata. Audit H01: the
// *-of-type pseudo-classes are structural and a sibling combinator inside
// :is() must be seen.
func TestAnalyze(t *testing.T) {
	m := selector.Analyze(mustParse(t, "div.card#main > p:is(.a ~ .b):last-of-type", selector.Options{}).Items[0])
	if !m.Sibling || !m.Ancestor || !m.Structural || !m.SiblingIndex {
		t.Errorf("flags: sibling=%v ancestor=%v structural=%v index=%v", m.Sibling, m.Ancestor, m.Structural, m.SiblingIndex)
	}
	if !reflect.DeepEqual(m.All.Classes, []string{"card", "a", "b"}) || !reflect.DeepEqual(m.All.IDs, []string{"main"}) ||
		!reflect.DeepEqual(m.All.Tags, []string{"div", "p"}) {
		t.Errorf("all features: %+v", m.All)
	}
	// Subject: p, plus the rightmost compound of the :is() argument (.b).
	if !reflect.DeepEqual(m.Subject.Classes, []string{"b"}) || !reflect.DeepEqual(m.Subject.Tags, []string{"p"}) {
		t.Errorf("subject features: %+v", m.Subject)
	}
	if !m.Subject.Pseudos.Has(selector.PseudoLastOfType) || !m.Subject.Pseudos.Has(selector.PseudoIs) {
		t.Errorf("subject pseudos missing")
	}
	if m.Bucket != (selector.Bucket{Kind: selector.BucketTag, Name: "p"}) {
		t.Errorf("bucket %+v", m.Bucket)
	}

	m = selector.Analyze(mustParse(t, "html:has(.open, > [data-x]) .y:hover", selector.Options{}).Items[0])
	if len(m.Has) != 1 || len(m.Has[0].Args.Items) != 2 {
		t.Fatalf("has: %+v", m.Has)
	}
	if !reflect.DeepEqual(m.All.Attributes, []string{"data-x"}) || !m.UserAction {
		t.Errorf("attrs %v useraction %v", m.All.Attributes, m.UserAction)
	}
	if m.Bucket != (selector.Bucket{Kind: selector.BucketClass, Name: "y"}) {
		t.Errorf("bucket %+v", m.Bucket)
	}
	// :has() nested in :not() and a sibling combinator inside :has().
	m = selector.Analyze(mustParse(t, ".a:not(:has(+ .b))", selector.Options{}).Items[0])
	if len(m.Has) != 1 || !m.Sibling {
		t.Errorf("nested has: %d sibling=%v", len(m.Has), m.Sibling)
	}
	if m.Bucket.Name != "a" || len(m.Subject.Classes) != 1 {
		t.Errorf("subject %+v bucket %+v", m.Subject, m.Bucket)
	}
	m = selector.Analyze(mustParse(t, "#x::before", selector.Options{}).Items[0])
	if m.PseudoElement != selector.PseudoBefore || m.Bucket.Kind != selector.BucketID {
		t.Errorf("pseudo-element %v bucket %+v", m.PseudoElement, m.Bucket)
	}

	// A custom visitor sees every simple selector and combinator in order.
	var seen []string
	selector.Walk(mustParse(t, "a > b:not(.c)", selector.Options{}), visitFunc{
		simple: func(s *selector.Simple, ctx selector.VisitContext) bool {
			tag := s.String()
			if ctx.Negated {
				tag = "!" + tag
			}
			seen = append(seen, tag)
			return true
		},
		comb: func(c selector.Combinator, _ selector.VisitContext) { seen = append(seen, c.String()) },
	})
	if want := []string{"a", ">", "b", ":not(.c)", "!.c"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("walk order %v, want %v", seen, want)
	}
}

type visitFunc struct {
	simple func(*selector.Simple, selector.VisitContext) bool
	comb   func(selector.Combinator, selector.VisitContext)
}

func (v visitFunc) Simple(s *selector.Simple, ctx selector.VisitContext) bool {
	return v.simple(s, ctx)
}
func (v visitFunc) Combinator(c selector.Combinator, ctx selector.VisitContext) {
	v.comb(c, ctx)
}

// Attribute selectors keep their flag, operator and namespace (audit L02,
// L13).
func TestAttributeAndNamespace(t *testing.T) {
	ns := &selector.Namespaces{Prefixes: map[string]string{"svg": "http://www.w3.org/2000/svg", "xl": "http://www.w3.org/1999/xlink"}}
	l := mustParse(t, `svg|a[xl|href$=".png" i]`, selector.Options{Namespaces: ns})
	ty, at := l.Items[0].Compounds[0].Simples[0], l.Items[0].Compounds[0].Simples[1]
	if ty.Kind != selector.KindType || ty.NS.Kind != selector.NSPrefix || ty.NS.URI != "http://www.w3.org/2000/svg" {
		t.Errorf("type %+v", ty)
	}
	if at.Op != selector.AttrSuffix || at.Case != selector.AttrCaseInsensitive || at.NS.URI != "http://www.w3.org/1999/xlink" || at.Value != ".png" {
		t.Errorf("attr %+v", at)
	}
	ops := map[string]selector.AttrOp{"[a]": selector.AttrExists, "[a=b]": selector.AttrEquals, "[a~=b]": selector.AttrIncludes,
		"[a|=b]": selector.AttrDashMatch, "[a^=b]": selector.AttrPrefix, "[a$=b]": selector.AttrSuffix, "[a*=b]": selector.AttrSubstring}
	for src, op := range ops {
		if got := mustParse(t, src, selector.Options{}).Items[0].Compounds[0].Simples[0].Op; got != op {
			t.Errorf("%s: op %v", src, got)
		}
	}
	if _, err := minitok.Parse("[a| =b]", selector.Options{}); err == nil {
		t.Error("whitespace inside an attribute matcher parsed")
	}
}
