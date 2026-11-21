package htmlcss

import (
	"sort"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
)

// :scope (H02), :root (M01) and selector-list validity, ported from WPT
// css/selectors/scope-selector.html, scope-without-scoping.html and
// has-argument-with-explicit-scope.html.

func mustCompile(t *testing.T, sel string) SelectorList {
	t.Helper()
	l, ok := CompileSelectors(sel)
	if !ok {
		t.Fatalf("CompileSelectors(%q) failed", sel)
	}
	return l
}

func ids(els []*El) string {
	var out []string
	for _, e := range els {
		id, _ := e.readAttr("id")
		out = append(out, id)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func scopeDoc(t *testing.T, body, css string) RenderResult {
	t.Helper()
	win := qui.NewTestWindow(qui.Size{W: 800, H: 600})
	rd := RenderDoc("<!doctype html><html><body>"+body+"</body></html>", css,
		Options{Window: win, ViewportWidth: 800, DocumentRoot: true, ScriptDOM: true})
	win.SetRoot(rd.Root)
	return rd
}

func byID(t *testing.T, rd RenderResult, id string) *El {
	t.Helper()
	e, _ := rd.ByID[id].(*El)
	if e == nil {
		t.Fatalf("no #%s", id)
	}
	return e
}

// querySelectorAll's scoping root is the element it is called on.
func TestScopeQueryScopingRoot(t *testing.T) {
	rd := scopeDoc(t, `<ul id=outer><li id=a><ul id=inner><li id=b></li></ul></li><li id=c></li></ul>`, ``)
	outer := byID(t, rd, "outer")
	if got := ids(mustCompile(t, ":scope > li").QueryAll(outer, 0)); got != "a,c" {
		t.Errorf(":scope > li on #outer = %q, want a,c", got)
	}
	if got := ids(mustCompile(t, ":scope li").QueryAll(byID(t, rd, "inner"), 0)); got != "b" {
		t.Errorf(":scope li on #inner = %q, want b", got)
	}
	// The scoping root is not its own descendant.
	if got := mustCompile(t, ":scope").QueryAll(outer, 0); len(got) != 0 {
		t.Errorf(":scope on #outer found %q, want nothing", ids(got))
	}
	// Element.matches: the element is the scoping root.
	if !mustCompile(t, ":scope").Matches(outer) {
		t.Error("#outer.matches(':scope') = false")
	}
	if mustCompile(t, ":scope > li").Matches(byID(t, rd, "a")) {
		t.Error("#a.matches(':scope > li') = true; #a is its own scope, not its parent")
	}
	// Element.closest: the scoping root stays the starting element.
	sel := mustCompile(t, "ul:has(> :scope)")
	start := byID(t, rd, "b")
	var found *El
	for p := start; p != nil; p = p.ParentEl() {
		if sel.MatchesInScope(p, start, nil, nil) {
			found = p
			break
		}
	}
	if found == nil || found != byID(t, rd, "inner") {
		t.Errorf("#b.closest('ul:has(> :scope)') = %v, want #inner", found)
	}
}

// scope-selector.html: a shadow root (a virtual scoping root) is not an
// element: `:scope` then means the document element, as in Chrome.
func TestScopeShadowRootAndDocument(t *testing.T) {
	rd := scopeDoc(t, `<div id=shadowHost></div>`, ``)
	host := byID(t, rd, "shadowHost")
	sr := host.AttachShadow("open")
	inner := rd.Engine.NewEl("div")
	sr.SetElementChildren([]qui.Widget{inner})
	if got := mustCompile(t, ":scope > div").QueryAll(sr, 0); len(got) != 0 {
		t.Errorf("shadowRoot.querySelectorAll(':scope > div') = %d, want 0", len(got))
	}
	if got := mustCompile(t, ":scope").QueryAll(sr, 0); len(got) != 0 {
		t.Errorf("shadowRoot.querySelectorAll(':scope') = %d, want 0", len(got))
	}
	if got := mustCompile(t, ":scope").QueryAll(inner, 0); len(got) != 0 {
		t.Errorf("shadowRoot.firstChild.querySelectorAll(':scope') = %d, want 0", len(got))
	}
	// document.querySelector(':scope') is the document element; q-browser
	// queries the document as its root element.
	root, _ := rd.Root.(*El)
	if root == nil || !mustCompile(t, ":scope").Matches(root) {
		t.Error("document element does not match :scope")
	}
}

// has-argument-with-explicit-scope.html
func TestScopeInsideHasArgument(t *testing.T) {
	rd := scopeDoc(t, `<main>
 <div id=d01 class="a"><div id=scope1 class="b"><div id=d02 class="c"><div id=d03 class="c"><div id=d04 class="d"></div></div></div><div id=d05 class="e"></div></div></div>
 <div id=d06><div id=scope2 class="b"><div id=d07 class="c"><div id=d08 class="c"><div id=d09></div></div></div></div></div>
</main>`, ``)
	scope1, scope2 := byID(t, rd, "scope1"), byID(t, rd, "scope2")
	for _, c := range []struct {
		scope *El
		sel   string
		want  string
	}{
		{scope1, ":has(:scope)", ""},
		{scope1, ":has(:scope .c)", ""},
		{scope1, ":has(.a :scope)", ""},
		{scope1, ".a:has(:scope) .c", "d02,d03"},
		{scope1, ":is(.a :scope .c)", "d02,d03"},
		{scope2, ".a:has(:scope) .c", ""},
		{scope2, ":is(.a :scope .c)", ""},
		{scope1, ".c:has(:is(:scope .d))", "d02,d03"},
		{scope1, ":scope .c:has(.d)", "d02,d03"},
		{scope2, ".c:has(:is(:scope .d))", ""},
		{scope2, ":scope .c:has(.d)", ""},
	} {
		if got := ids(mustCompile(t, c.sel).QueryAll(c.scope, 0)); got != c.want {
			id, _ := c.scope.readAttr("id")
			t.Errorf("%s.querySelectorAll(%q) = %q, want %q", id, c.sel, got, c.want)
		}
	}
}

// scope-without-scoping.html: in a style rule there is no scoping root and
// :scope is the document element.
func TestScopeWithoutScopingRoot(t *testing.T) {
	rd := scopeDoc(t, `<div id=box></div>`, `div { color: red } :scope > body > div { color: green }`)
	if got := byID(t, rd, "box").ComputedStyle().Property("color"); got != "green" {
		t.Errorf(":scope > body > div color = %q, want green", got)
	}
	h := newInvHarness(t, `<div id=box></div><section><div id=deep></div></section>`,
		`div { color: red } :scope > body > div { color: green }`)
	if got := h.el("deep").ComputedStyle().Property("color"); got != "red" {
		t.Errorf("#deep color = %q, want red", got)
	}
}

// M01: :root matches the document element alone — not a detached element,
// a fragment's top-level element, or a portal-style top-level root.
func TestRootMatchesDocumentElementOnly(t *testing.T) {
	rd := scopeDoc(t, `<div id=box></div>`, `:root { --x: 1 } div { color: grey } div:root { color: red }`)
	root := mustCompile(t, ":root")
	doc, _ := rd.Root.(*El)
	if doc == nil || !root.Matches(doc) {
		t.Fatal("document element does not match :root")
	}
	if root.Matches(byID(t, rd, "box")) {
		t.Error("#box matches :root")
	}
	detached := rd.Engine.NewEl("div")
	if root.Matches(detached) {
		t.Error("a detached element matches :root")
	}
	frag := rd.Engine.ParseFragment(`<p id=f>x</p>`)
	if len(frag) == 0 {
		t.Fatal("empty fragment")
	}
	if fe, _ := frag[0].(*El); fe == nil || root.Matches(fe) {
		t.Error("a fragment's top-level element matches :root")
	}
	// A second top-level root of the engine (a portal or dialog root).
	portal := rd.Engine.NewEl("div")
	rd.Engine.register(portal)
	if root.Matches(portal) {
		t.Error("a portal root matches :root")
	}
	if got := doc.ComputedStyle().Var("--x"); got != "1" {
		t.Errorf(":root custom property = %q, want 1", got)
	}
	// Parsed documents: the child of #document.
	pd := ParseHTML(`<html><body><p>x</p></body></html>`)
	html := findTag(pd, "html")
	if html == nil || !isRootElement(html) || isRootElement(findTag(pd, "p")) {
		t.Error("parsed document: :root is not exactly <html>")
	}
}

// selectors-4 §parse-selector: one invalid complex selector invalidates the
// whole list; :is() / :where() stay forgiving.
func TestCompileSelectorsWholeListValidity(t *testing.T) {
	for _, sel := range []string{"a, b >", "a,,b", "a,", ",a", "> a, b", "a, b + + c", ""} {
		if _, ok := CompileSelectors(sel); ok {
			t.Errorf("CompileSelectors(%q) ok, want SyntaxError", sel)
		}
	}
	rd := scopeDoc(t, `<a id=x></a>`, ``)
	x := byID(t, rd, "x")
	for _, sel := range []string{"a, b", ":is(a, b >)", ":where(> b, a)", "b, :is(a)"} {
		l, ok := CompileSelectors(sel)
		if !ok {
			t.Errorf("CompileSelectors(%q) failed", sel)
			continue
		}
		if !l.Matches(x) {
			t.Errorf("%q does not match <a>", sel)
		}
	}
}
