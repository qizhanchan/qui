package htmlcss

import "testing"

// computeFor parses html+css, resolves styles, and returns the computed
// style of the node the locator picks.
func computeFor(html, css string, locate func(*Node) *Node) *ComputedStyle {
	dom := ParseHTML(html)
	sheet := ParseCSS(css)
	styles := resolveStyles(dom, sheet)
	return styles[locate(dom)]
}

func TestVarResolvesFromRoot(t *testing.T) {
	cs := computeFor(
		`<html><body><div class="x">hi</div></body></html>`,
		`:root { --brand: #2f6fed } .x { color: var(--brand) }`,
		func(r *Node) *Node { return nthOfTag(r, "div", 0) },
	)
	want, _ := parseColor("#2f6fed")
	if cs.Color != want {
		t.Errorf("color = %+v, want brand %+v (var(--brand) unresolved?)", cs.Color, want)
	}
}

func TestVarFallback(t *testing.T) {
	cs := computeFor(
		`<body><div class="x">hi</div></body>`,
		`.x { color: var(--missing, #ff0000) }`,
		func(r *Node) *Node { return nthOfTag(r, "div", 0) },
	)
	want, _ := parseColor("#ff0000")
	if cs.Color != want {
		t.Errorf("color = %+v, want fallback red %+v", cs.Color, want)
	}
}

func TestVarInherits(t *testing.T) {
	// --pad defined on the ancestor, consumed by a descendant.
	cs := computeFor(
		`<body><div class="outer" style="--pad: 12px"><div class="inner" style="padding: var(--pad)">hi</div></div></body>`,
		``,
		func(r *Node) *Node { return nthOfTag(r, "div", 1) },
	)
	if cs.Padding.Top != 12 || cs.Padding.Left != 12 {
		t.Errorf("padding = %+v, want 12 all sides from var(--pad)", cs.Padding)
	}
}

func TestVarNestedReference(t *testing.T) {
	// --a references --b.
	cs := computeFor(
		`<body><div class="x">hi</div></body>`,
		`:root { --b: #00aa00; --a: var(--b) } .x { color: var(--a) }`,
		func(r *Node) *Node { return nthOfTag(r, "div", 0) },
	)
	want, _ := parseColor("#00aa00")
	if cs.Color != want {
		t.Errorf("color = %+v, want green via --a→--b %+v", cs.Color, want)
	}
}

func TestRootPseudoMatchesHTML(t *testing.T) {
	dom := ParseHTML(`<html><body><div>x</div></body></html>`)
	sel := firstSelector(t, `:root { color: red }`)
	html := nthOfTag(dom, "html", 0)
	if html == nil || !sel.matches(html, selectorState{}) {
		t.Error(":root should match the <html> element")
	}
	if div := nthOfTag(dom, "div", 0); sel.matches(div, selectorState{}) {
		t.Error(":root must not match a non-root element")
	}
}

// var() substitution works on tokens (css-variables-1 §3): only real
// var() functions are replaced, names are ASCII case-insensitive, and a
// substituted value never glues onto the next token.
func TestVarSubstituteTokens(t *testing.T) {
	r := &varResolver{done: map[string]string{"--n": "10", "--c": "red", "--s": `"x"`}}
	for _, c := range []struct{ in, want string }{
		{`"var(--c)" var(--c)`, `"var(--c)" red`},
		{`VAR(--c)`, `red`},
		{`Var(--missing, blue)`, `blue`},
		{`var(--n)px`, `10 px`},
		{`calc(var(--n) * 2px)`, `calc(10 * 2px)`},
		{`url(var(--c)) var(--c)`, `url(var(--c)) red`},
		{`var(--missing, var(--c), x)`, `red, x`},
		{`a var(--s) b`, `a "x" b`},
	} {
		got, ok := r.substitute(c.in)
		if !ok || got != c.want {
			t.Errorf("substitute(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	for _, bad := range []string{`var(--missing)`, `var(--c junk)`, `var(c)`} {
		if got, ok := r.substitute(bad); ok {
			t.Errorf("substitute(%q) = %q, want failure", bad, got)
		}
	}
}

// A CSS-wide keyword left as a custom property's whole value by
// substitution acts as that keyword (css-variables-2 §2).
func TestVarWideKeywordAfterSubstitution(t *testing.T) {
	dom := ParseHTML(`<div id="parent"><div class="d revert">a</div><div class="s revert">b</div><div class="d rl">c</div><div class="s rl">d</div><div class="s inh">e</div></div>`)
	styles := resolveStyles(dom, ParseCSS(`#parent { --x: from-parent } #parent > div { --empty: ; }
	#parent > .d.revert { --x: revert; } #parent > .s.revert { --x: var(--empty) revert; }
	#parent > .d.rl { @layer a { --x: layer-a-value; } @layer b { & { --x: revert-layer; } } }
	#parent > .s.rl { @layer a { --x: layer-a-value; } @layer b { & { --x: var(--empty) revert-layer; } } }
	#parent > .s.inh { --x: var(--empty) inherit }`))
	want := []string{"from-parent", "from-parent", "layer-a-value", "layer-a-value", "from-parent"}
	for i, w := range want {
		cs := styles[nthOfTag(dom, "div", i+1)]
		if got := cpGet(cs.customProps, "--x"); got != w {
			t.Errorf("div %d: --x = %q, want %q", i+1, got, w)
		}
	}
}
