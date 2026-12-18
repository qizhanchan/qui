package selector_test

import (
	"testing"

	"github.com/qizhanchan/qui/htmlcss/internal/selector"
	"github.com/qizhanchan/qui/htmlcss/internal/selector/minitok"
)

// Ported from WPT css/cssom/selectorSerialize.html (cssom-1 "serialize a
// selector"). The @namespace rules the test prepends become Options.Namespaces.
func TestCSSOMSelectorSerialize(t *testing.T) {
	escapedNS := &selector.Namespaces{Prefixes: map[string]string{"ns:odd": "ns"}}
	blahDefault := &selector.Namespaces{Default: "blah", HasDefault: true}
	elementEscapedNS := &selector.Namespaces{Prefixes: map[string]string{"x*": "blah"}}
	cases := []struct {
		src, want string
		ns        *selector.Namespaces
	}{
		{":nth-child(  3n - 0)", ":nth-child(3n)", nil},
		{":nth-child(  1n - 0)", ":nth-child(n)", nil},
		{"*", "*", nil},
		{" * ", "*", nil},
		{"div", "div", nil},
		{" div ", "div", nil},
		{".class", ".class", nil},
		{" .class    ", ".class", nil},
		{"#id", "#id", nil},
		{"     #id ", "#id", nil},
		{":hover", ":hover", nil},
		{"    :hover    ", ":hover", nil},
		{":lang(ja)", ":lang(ja)", nil},
		{":lang( ja )", ":lang(ja)", nil},
		{`:lang( j\ a )`, `:lang(j\ a)`, nil},
		{" :not( abc ) ", ":not(abc)", nil},
		{" :not(  .head ) ", ":not(.head)", nil},
		{" :not(  #head   ) ", ":not(#head)", nil},
		{" :not(  :hover   ) ", ":not(:hover)", nil},
		{`[ns\:foo]`, `[ns\:foo]`, nil},
		{`[\30zonk]`, `[\30 zonk]`, nil},
		{`[\@]`, `[\@]`, nil},
		{`[*|ns\:foo]`, `[*|ns\:foo]`, nil},
		{`[ns\:odd|foo]`, `[ns\:odd|foo]`, escapedNS},
		{`[ns\:odd|odd\:name]`, `[ns\:odd|odd\:name]`, escapedNS},
		{`\\`, `\\`, nil},
		{`*|\\`, `\\`, nil},
		{`*|\\`, `*|\\`, blahDefault},
		{`|\\`, `|\\`, nil},
		{`x\*|test`, `x\*|test`, elementEscapedNS},
	}
	for _, pseudo := range []string{":nth-child", ":nth-last-child", ":nth-of-type", ":nth-last-of-type"} {
		for _, c := range [][2]string{
			{"( even   )", "(2n)"}, {"(   odd )", "(2n+1)"}, {"( +10  )", "(10)"},
			{"(   -10 )", "(-10)"}, {"( +4n  )", "(4n)"}, {"( -3n   )", "(-3n)"},
			{"( 1n + 5  )", "(n+5)"}, {"( -1n +     5 )", "(-n+5)"}, {"( -1n     - 5 )", "(-n-5)"},
		} {
			cases = append(cases, struct {
				src, want string
				ns        *selector.Namespaces
			}{pseudo + c[0], pseudo + c[1], nil})
		}
	}
	for _, c := range cases {
		l, err := minitok.Parse(c.src, selector.Options{Namespaces: c.ns})
		if err != nil {
			t.Errorf("%q: %v", c.src, err)
			continue
		}
		if got := l.String(); got != c.want {
			t.Errorf("%q serialized as %q, want %q", c.src, got, c.want)
		}
	}
}

// Ported from WPT css/cssom/serialize-namespaced-type-selectors.html.
func TestCSSOMSerializeNamespacedTypeSelectors(t *testing.T) {
	nsRule := &selector.Namespaces{Prefixes: map[string]string{"ns": "ns"}}
	defaultRules := &selector.Namespaces{Default: "default_ns", HasDefault: true,
		Prefixes: map[string]string{"nsdefault": "default_ns", "ns": "ns"}}
	// {source, with ns rule only, with default namespace rules}
	cases := [][3]string{
		{"e", "e", "e"},
		{"|e", "|e", "|e"},
		{"*|e", "e", "*|e"},
		{"*", "*", "*"},
		{"|*", "|*", "|*"},
		{"*|*", "*", "*|*"},
		{"ns|e", "ns|e", "ns|e"},
		{"ns|*", "ns|*", "ns|*"},
		{"e.c", "e.c", "e.c"},
		{"e#i", "e#i", "e#i"},
		{"e:hover", "e:hover", "e:hover"},
		{"e::before", "e::before", "e::before"},
		{"e[attr]", "e[attr]", "e[attr]"},
		{"|e.c", "|e.c", "|e.c"},
		{"|e#i", "|e#i", "|e#i"},
		{"|e:hover", "|e:hover", "|e:hover"},
		{"|e::before", "|e::before", "|e::before"},
		{"|e[attr]", "|e[attr]", "|e[attr]"},
		{"*|e.c", "e.c", "*|e.c"},
		{"*|e#id", "e#id", "*|e#id"},
		{"*|e:hover", "e:hover", "*|e:hover"},
		{"*|e::before", "e::before", "*|e::before"},
		{"*|e[attr]", "e[attr]", "*|e[attr]"},
		{"*.c", ".c", ".c"},
		{"*#i", "#i", "#i"},
		{"*:hover", ":hover", ":hover"},
		{"*::before", "::before", "::before"},
		{"*[attr]", "[attr]", "[attr]"},
		{"|*.c", "|*.c", "|*.c"},
		{"|*#i", "|*#i", "|*#i"},
		{"|*:hover", "|*:hover", "|*:hover"},
		{"|*::before", "|*::before", "|*::before"},
		{"|*[attr]", "|*[attr]", "|*[attr]"},
		{"ns|e.c", "ns|e.c", "ns|e.c"},
		{"ns|*.c", "ns|*.c", "ns|*.c"},
	}
	for _, c := range cases {
		for i, ns := range []*selector.Namespaces{nsRule, defaultRules} {
			l, err := minitok.Parse(c[0], selector.Options{Namespaces: ns})
			if err != nil {
				t.Errorf("%q: %v", c[0], err)
				continue
			}
			if got := l.String(); got != c[i+1] {
				t.Errorf("%q (rules %d) serialized as %q, want %q", c[0], i, got, c[i+1])
			}
		}
	}
	// An undeclared prefix is invalid (selectors-4 §3.9).
	if _, err := minitok.Parse("foo|e", selector.Options{Namespaces: nsRule}); err == nil {
		t.Error("undeclared prefix parsed")
	}
	if _, err := minitok.Parse("[foo|a]", selector.Options{}); err == nil {
		t.Error("undeclared attribute prefix parsed")
	}
}

// Serialization round trip over a spread of selectors the WPT files do not
// cover: parse → serialize → parse → serialize must be stable.
func TestSerializationRoundTrip(t *testing.T) {
	for _, src := range []string{
		`a[href^="http" i] > b[lang|=en s] ~ c[x~="y z"]`,
		`:is(a, b) :where(.x, #y) :not(.z):has(> img, + p ~ q)`,
		`li:nth-child(2n+1 of .item, #x) span:nth-last-of-type(-n+3)`,
		`:host(.dark) ::slotted(span.x)::before`,
		`x-foo::part(label icon):hover::before`,
		`:dir(rtl) :lang(en, "de-*", fr) :state(--busy)`,
		`input::-webkit-input-placeholder, ::-webkit-slider-thumb:hover, ::-webkit-unknown-thing`,
		`::view-transition-group(*.card), ::view-transition-old(hero):only-child`,
		`::highlight(search), ::scroll-button(inline-start):hover, select::picker(select):open`,
		`:heading(1, 2) :active-view-transition-type(slide, fade)`,
		`.a\:b #\31 23 [data-\@]`,
		`:is(, .a, :bogus, ::before)`,
	} {
		l, err := minitok.Parse(src, selector.Options{})
		if err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		s1 := l.String()
		l2, err := minitok.Parse(s1, selector.Options{})
		if err != nil {
			t.Errorf("%q → %q does not re-parse: %v", src, s1, err)
			continue
		}
		if s2 := l2.String(); s2 != s1 {
			t.Errorf("%q: %q → %q", src, s1, s2)
		}
	}
}
