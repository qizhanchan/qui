package htmlcss

import (
	"strings"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
)

// Fixes for a GitHub pull request page that took 20 s to settle: 3 MB of
// layered CSS, shadow roots, and stylesheets added by scripts. Each test
// checks the result stays what a full restyle gives.

// The ancestor filter rejects a descendant selector whose ancestor names
// are missing, and follows the tree as it changes.
func TestAncestorFilterFollowsDOM(t *testing.T) {
	eng, body, s1, _, p1, _, p3, _ := scopedFixture(t, `.hot p { color: #ff0000 } section#two p.x { color: #00ff00 }`)
	red := func(e *El) bool { return e.lastCS.Color.R > 0.9 && e.lastCS.Color.G < 0.1 }
	if red(p1) {
		t.Fatal("p1 red before .hot")
	}
	s1.SetClass("hot")
	eng.FlushPendingStyles()
	if !red(p1) || red(p3) {
		t.Fatalf("after s1.hot: p1 red=%v p3 red=%v, want true false", red(p1), red(p3))
	}
	s1.SetClass("")
	body.SetClass("hot")
	eng.FlushPendingStyles()
	if !red(p1) || !red(p3) {
		t.Fatal("body.hot: every p red")
	}
	body.SetClass("")
	eng.FlushPendingStyles()
	if red(p1) || red(p3) {
		t.Fatal("no .hot left: no p red")
	}
	// Moved under an ancestor with the names.
	s2 := p3.elParent
	s2.SetElementID("two")
	p3.SetClass("x")
	eng.FlushPendingStyles()
	if c := p3.lastCS.Color; c.G < 0.9 {
		t.Fatalf("p3 in section#two: %+v, want green", c)
	}
	if hs := ancestorHashes(eng.sheet.Rules[1].Selectors[0]); len(hs) != 2 {
		t.Fatalf("section#two p.x needs %d ancestor names, want 2 (section, #two)", len(hs))
	}
}

// Adding a document sheet to a document with shadow roots restyles only
// what the new rules match, and keeps the shadow trees' own rules.
func TestSetCSSSheetsWithShadowRoots(t *testing.T) {
	base := `p { color: #000000 }`
	SetWebCompat(true)
	defer SetWebCompat(false)
	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	rd := RenderDoc(`<div id=host></div><p id=p1>light</p><p id=p2 class=hot>hot</p>`, base, Options{Window: win, DocumentRoot: true, ScriptDOM: true, ViewportWidth: 400, ViewportHeight: 300})
	eng := rd.Engine
	win.SetRoot(rd.Root)
	host, p1, p2 := rd.ByID["host"].(*El), rd.ByID["p1"].(*El), rd.ByID["p2"].(*El)
	sr := host.AttachShadow("open")
	inner := eng.NewEl("p")
	inner.SetTextContent("inner")
	sr.SetElementChildren([]qui.Widget{inner})
	sr.SetShadowCSS(`p { color: #0000ff }`)
	eng.SetCSSSheets([]string{base})
	eng.FlushPendingStyles()
	win.LayoutForTest()
	eng.FlushPendingStyles()
	if inner.lastCS == nil {
		t.Fatal("the shadow tree was not styled")
	}
	if c := inner.lastCS.Color; c.B < 0.9 {
		t.Fatalf("shadow p = %+v, want blue", c)
	}
	full := eng.stats.FullRestyles
	eng.SetCSSSheets([]string{base, `.hot { color: #ff0000 }`})
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Error("a keyed rule added beside shadow roots restyled the whole document")
	}
	if c := p2.lastCS.Color; c.R < 0.9 {
		t.Errorf("p.hot = %+v, want red", c)
	}
	if c := inner.lastCS.Color; c.B < 0.9 {
		t.Errorf("shadow p after the change = %+v, want blue (its own sheet kept)", c)
	}
	if c := p1.lastCS.Color; c.R > 0.1 || c.B > 0.1 {
		t.Errorf("light p = %+v, want black", c)
	}
}

// The first SetCSSSheets after SetCSS finds the sheets the document was
// styled from among the new ones.
func TestJoinedSubsequence(t *testing.T) {
	for _, c := range []struct {
		texts []string
		src   string
		want  []int
	}{
		{[]string{"a{}", "b{}"}, "a{}\nb{}", []int{0, 1}},
		{[]string{"x{}", "a{}", "y{}", "b{}"}, "\na{}\nb{}", []int{1, 3}},
		{[]string{"a{}"}, "a{}\nb{}", nil},
		{[]string{"b{}", "a{}"}, "a{}\nb{}", nil},
	} {
		got := joinedSubsequence(c.texts, c.src)
		if len(got) != len(c.want) {
			t.Errorf("%q in %q: %v, want %v", c.src, c.texts, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q in %q: %v, want %v", c.src, c.texts, got, c.want)
			}
		}
	}
}

// A custom property changed on the document element reaches every
// descendant's table, but only the elements that read it are styled again:
// the rest keep their computed style over the new table.
func TestCustomPropertyChangeRebasesNonReaders(t *testing.T) {
	SetWebCompat(true)
	defer SetWebCompat(false)
	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	css := `.reader { width: var(--w, 10px) } .own { --mine: 1px } .shadowing { --w: 77px } .shadowing b { width: var(--w) }
		.derived { --d: calc(var(--w) + 1px) } .derived b { width: var(--d) }`
	rd := RenderDoc(`<div id=a><p id=plain>plain</p><p id=reader class=reader>reader</p>
		<div id=own class=own><span id=deep>deep <i id=inl style="width: var(--w)">inline</i></span></div>
		<div id=sh class=shadowing><b id=shb>b</b></div><div id=dv class=derived><b id=dvb>b</b></div></div>`,
		css, Options{Window: win, DocumentRoot: true, ScriptDOM: true, ViewportWidth: 400, ViewportHeight: 300})
	eng := rd.Engine
	win.SetRoot(rd.Root)
	eng.FlushPendingStyles()
	win.LayoutForTest()
	eng.FlushPendingStyles()
	el := func(id string) *El { return rd.ByID[id].(*El) }
	html := el("a")
	for html.elParent != nil {
		html = html.elParent
	}
	plainCS := el("plain").lastCS
	if got := el("reader").lastCS.Width; got != 10 {
		t.Fatalf("reader width before = %v, want the 10px fallback", got)
	}
	full, cascades := eng.stats.FullRestyles, eng.stats.Cascades
	html.SetAttr("style", "--w: 42px")
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("a custom property on <html> restyled the whole document")
	}
	if got := el("reader").lastCS.Width; got != 42 {
		t.Errorf("reader width = %v, want 42 (reads --w)", got)
	}
	if got := el("inl").lastCS.Width; got != 42 {
		t.Errorf("inline-style reader width = %v, want 42", got)
	}
	if got := el("shb").lastCS.Width; got != 77 {
		t.Errorf("width under a shadowing declaration = %v, want 77", got)
	}
	if got := el("dvb").lastCS.Width; got != 43 {
		t.Errorf("width through a derived property = %v, want 43", got)
	}
	for _, id := range []string{"plain", "own", "deep", "sh"} {
		want := "42px"
		if id == "sh" {
			want = "77px"
		}
		if got := el(id).lastCS.Var("--w"); got != want {
			t.Errorf("#%s sees --w = %q, want %q", id, got, want)
		}
	}
	if got := el("deep").lastCS.Var("--mine"); got != "1px" {
		t.Errorf("#deep lost its parent's own property: --mine = %q", got)
	}
	if cs := el("plain").lastCS; cs == plainCS || cs.Color != plainCS.Color || cs.FontSize != plainCS.FontSize {
		t.Errorf("#plain: want its style re-based (a new table, same values)")
	}
	// html and the elements whose rules or style attribute name --w
	// (reader, inl, sh and shb, dv and dvb) — not the ones that never do.
	if n := eng.stats.Cascades - cascades; n > 10 {
		t.Errorf("%d cascades for one custom property, want only its readers", n)
	}
	// Changing it again, and a later ordinary change, still style right.
	html.SetAttr("style", "--w: 50px")
	eng.FlushPendingStyles()
	if got := el("reader").lastCS.Width; got != 50 {
		t.Errorf("reader width after the second change = %v, want 50", got)
	}
	el("plain").SetClass("reader")
	eng.FlushPendingStyles()
	if got := el("plain").lastCS.Width; got != 50 {
		t.Errorf("an element that starts reading --w gets %v, want 50", got)
	}
}

// A sheet added with a :root rule restyles the document element and what
// inherits from it, not every element.
func TestRootRuleRestylesByInheritance(t *testing.T) {
	base := `p { color: #000000 } .v { width: var(--x, 5px) }`
	eng, _, _, _, p1, p2, _, _ := scopedFixture(t, base)
	p2.SetClass("v")
	eng.SetCSSSheets([]string{base})
	eng.FlushPendingStyles()
	if got := p2.lastCS.Width; got != 5 {
		t.Fatalf("p2 width before = %v, want 5", got)
	}
	full, cascades := eng.stats.FullRestyles, eng.stats.Cascades
	eng.SetCSSSheets([]string{base, `:root { --x: 9px }`})
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("a :root rule restyled the whole document")
	}
	if got := p2.lastCS.Width; got != 9 {
		t.Errorf("p2 width = %v, want 9 from :root's --x", got)
	}
	if got := p1.lastCS.Var("--x"); got != "9px" {
		t.Errorf("p1 sees --x = %q, want 9px", got)
	}
	if n := eng.stats.Cascades - cascades; n > 3 {
		t.Errorf("%d cascades for a :root custom property, want the root and its reader", n)
	}
	eng.SetCSSSheets([]string{base, `:root { color: #ff0000 }`})
	eng.FlushPendingStyles()
	if c := p1.lastCS.Color; c.R > 0.1 {
		t.Errorf("p1 color = %+v: its own rule beats the inherited one", c)
	}
}

// A child list change restyles below it only what a positional rule's
// ancestors name, and an upgraded custom element only what :defined rules
// name.
func TestStructuralAndDefinedInvalidationSets(t *testing.T) {
	css := `.list > :first-child * { color: #ff0000 } x-el:not(:defined) > b { color: #00ff00 } p { color: #000000 }`
	eng, body, s1, s2, p1, _, p3, _ := scopedFixture(t, css)
	s1.SetClass("list")
	eng.FlushPendingStyles()
	inner := eng.NewEl("b")
	inner.SetTextContent("x")
	p1.SetElementChildren([]qui.Widget{inner})
	eng.FlushPendingStyles()
	if c := inner.lastCS.Color; c.R < 0.9 {
		t.Fatalf("b under .list > :first-child = %+v, want red", c)
	}
	// A new first child: the old one's descendants lose the rule.
	first := eng.NewEl("p")
	first.SetTextContent("zero")
	before := eng.styled
	s1.SetElementChildren(append([]qui.Widget{first}, s1.elementKids...))
	eng.FlushPendingStyles()
	if c := inner.lastCS.Color; c.R > 0.1 {
		t.Errorf("b after its parent stopped being first = %+v, want black", c)
	}
	// A child list change elsewhere does not walk into unrelated subtrees.
	deep := eng.NewEl("b")
	deep.SetTextContent("y")
	p3.SetElementChildren([]qui.Widget{deep})
	eng.FlushPendingStyles()
	before = eng.styled
	extra := eng.NewEl("p")
	extra.SetTextContent("five")
	s2.SetElementChildren(append(append([]qui.Widget(nil), s2.elementKids...), extra))
	eng.FlushPendingStyles()
	if n := eng.styled - before; n > 8 {
		t.Errorf("appending to a list outside .list restyled %d elements", n)
	}
	// :defined.
	x := eng.NewEl("x-el")
	xb := eng.NewEl("b")
	xb.SetTextContent("z")
	x.SetElementChildren([]qui.Widget{xb})
	x.SetCustomElementUndefined(true)
	body.SetElementChildren(append(append([]qui.Widget(nil), body.elementKids...), x))
	eng.FlushPendingStyles()
	if c := xb.lastCS.Color; c.G < 0.9 {
		t.Fatalf("b in an undefined custom element = %+v, want green", c)
	}
	x.SetCustomElementUndefined(false)
	eng.FlushPendingStyles()
	if c := xb.lastCS.Color; c.G > 0.1 {
		t.Errorf("b after the upgrade = %+v, want black", c)
	}
}

// Trigger discovery for ancestor-state rules looks only at the rules whose
// subject can be the element.
func TestStateSelsForCandidates(t *testing.T) {
	css := `.row:hover .del { color: #ff0000 } .other:hover .x { color: #00ff00 } .a:hover ~ .b .c { color: #0000ff }`
	eng, _, s1, _, p1, _, _, _ := scopedFixture(t, css)
	s1.SetClass("row")
	p1.SetClass("del")
	eng.FlushPendingStyles()
	sels, sib := eng.sheet.stateSelsFor(p1.node, nil)
	if len(sels) != 1 || sib {
		t.Fatalf("state selectors for .del = %d (sibling %v), want 1 without sibling", len(sels), sib)
	}
	if h, _, _ := eng.sheet.stateTriggersFor(p1.node, s1.node, true, true, true); !h {
		t.Error(".row is not a hover trigger of .del")
	}
	if len(p1.lay().stateTriggers) != 1 || p1.lay().stateTriggers[0].el != s1 || !p1.lay().stateTriggers[0].hover {
		t.Errorf("p1 triggers = %+v, want .row on hover", p1.lay().stateTriggers)
	}
	p1.SetClass("c")
	eng.FlushPendingStyles()
	if _, sib := eng.sheet.stateSelsFor(p1.node, nil); !sib {
		t.Error("`.a:hover ~ .b .c` needs sibling candidates for .c")
	}
}

// A document outside any window flushes its styles on the spot. An
// animated color re-enters the cascade and the restyle samples the
// animation again — a later instant each time, with no frame clock — so a
// flush that flushed again from inside itself never came back (the page a
// navigation had just replaced overflowed the stack).
func TestInlineFlushDoesNotRecurse(t *testing.T) {
	eng := NewStyleEngine(`@keyframes k { from { color: #ff0000 } to { color: #0000ff } }
		.a { animation: k 50ms infinite linear }`)
	root, kid, inner := eng.NewEl("div"), eng.NewEl("p"), eng.NewEl("b")
	inner.SetTextContent("x")
	kid.SetElementChildren([]qui.Widget{inner})
	kid.SetClass("a")
	root.SetElementChildren([]qui.Widget{kid})
	eng.SetRoot(root)
	eng.Restyle()
	for i := 0; i < 20; i++ {
		time.Sleep(time.Millisecond)
		kid.SetAttr("data-n", "x") // a mutation with no window: flushed inline
		kid.markDirty()
		eng.FlushPendingStyles()
	}
	if kid.lastCS == nil || inner.lastCS == nil {
		t.Fatal("the animated element lost its style")
	}
}

// A child list change re-matches, below each child of the list, only the
// subjects of positional rules that child can be the positional element of.
func TestStructuralSetsKeyedByPositionalElement(t *testing.T) {
	for _, css := range []string{
		`.marker:first-child b { color: #ff0000 } b { color: #000000 }`,
		`.marker:first-child b { color: #ff0000 } .hd:empty + .tl b { color: #00ff00 } b { color: #000000 }`,
	} {
		structuralKeyed(t, css, strings.Contains(css, ":empty"))
	}
}

func structuralKeyed(t *testing.T, css string, empty bool) {
	eng, body, s1, s2, p1, _, p3, _ := scopedFixture(t, css)
	bs := map[*El]*El{}
	for _, p := range []*El{p1, p3} {
		b := eng.NewEl("b")
		b.SetTextContent("x")
		p.SetElementChildren([]qui.Widget{b})
		bs[p] = b
	}
	p3.SetClass("marker")
	s1.SetClass("hd")
	s2.SetClass("tl")
	eng.FlushPendingStyles()
	if c := bs[p3].lastCS.Color; c.R < 0.9 {
		t.Fatalf("b under .marker:first-child = %+v, want red", c)
	}
	// <body> gets another child: no <b> is below a child that carries a
	// positional compound's name.
	before := eng.styled
	extra := eng.NewEl("p")
	extra.SetTextContent("tail")
	body.SetElementChildren(append(append([]qui.Widget(nil), body.elementKids...), extra))
	eng.FlushPendingStyles()
	if n := eng.styled - before; n > 5 && !empty {
		t.Errorf("appending to <body> restyled %d elements, want its children only", n)
	}
	// The positional element itself moves: its subjects follow.
	first := eng.NewEl("p")
	first.SetTextContent("zero")
	rest := append([]qui.Widget(nil), s2.elementKids...)
	s2.SetElementChildren(append([]qui.Widget{first}, rest...))
	eng.FlushPendingStyles()
	if c := bs[p3].lastCS.Color; c.R > 0.1 {
		t.Errorf("b after .marker stopped being first = %+v, want black", c)
	}
	s2.SetElementChildren(rest)
	eng.FlushPendingStyles()
	if c := bs[p3].lastCS.Color; c.R < 0.9 {
		t.Errorf("b after .marker is first again = %+v, want red", c)
	}
	if !empty {
		return
	}
	// Emptiness reaches subjects outside the changed element, through a
	// sibling combinator.
	s1.SetElementChildren(nil)
	eng.FlushPendingStyles()
	if c := bs[p3].lastCS.Color; c.G < 0.9 {
		t.Errorf("b under .hd:empty + .tl = %+v, want green", c)
	}
	s1.SetElementChildren([]qui.Widget{p1})
	eng.FlushPendingStyles()
	if c := bs[p3].lastCS.Color; c.G > 0.1 {
		t.Errorf("b after .hd filled again = %+v, want red", c)
	}
}

// A child list change re-matches a child only where a positional rule's
// subject can be that child, and a nameless positional element is found
// through its parent (`.group > :first-child b`).
func TestChildListChangeRestylesOnlyPositionalChildren(t *testing.T) {
	css := `.group > :first-child b { color: #ff0000 } li:first-child { color: #00ff00 } b { color: #000000 }
		.a[data-x] ~ .z { color: #0000ff } .wrap:has(.q) { color: #000000 }`
	eng, _, s1, s2, p1, _, _, _ := scopedFixture(t, css)
	b := eng.NewEl("b")
	b.SetTextContent("x")
	p1.SetElementChildren([]qui.Widget{b})
	s1.SetClass("group")
	eng.FlushPendingStyles()
	if c := b.lastCS.Color; c.R < 0.9 {
		t.Fatalf("b under .group > :first-child = %+v, want red", c)
	}
	// No positional rule's subject can be a <p>: its siblings keep their
	// styles when the list grows.
	before := eng.styled
	extra := eng.NewEl("p")
	extra.SetTextContent("five")
	s2.SetElementChildren(append(append([]qui.Widget(nil), s2.elementKids...), extra))
	eng.FlushPendingStyles()
	if n := eng.styled - before; n > 3 {
		t.Errorf("appending a <p> restyled %d elements, want the new one (and its list)", n)
	}
	// The nameless first child of .group changes: what is below the old
	// one follows.
	first := eng.NewEl("p")
	first.SetTextContent("zero")
	s1.SetElementChildren(append([]qui.Widget{first}, s1.elementKids...))
	eng.FlushPendingStyles()
	if c := b.lastCS.Color; c.R > 0.1 {
		t.Errorf("b after its parent stopped being the first child = %+v, want black", c)
	}
	// What attribute mutations ask of the selectors.
	ix := eng.selIndex()
	if !ix.attrs["data-x"] || ix.attrs["data-y"] || !ix.hasClasses["q"] || ix.hasClasses["wrap"] {
		t.Errorf("selIndex: attrs=%v hasClasses=%v", ix.attrs, ix.hasClasses)
	}
	if !eng.mentionsAttr("data-x") || eng.hasAttrInHas("data-x") {
		t.Errorf("mentionsAttr / hasAttrInHas disagree with the sheet")
	}
}

// `P > B ~ C` and `P > B + C`: P must be C's parent (parentGate checks it
// before walking C's preceding siblings). The gate only rejects: what it
// lets through still matches as before, nested sibling chains included.
func TestSiblingChainUnderParentCompound(t *testing.T) {
	res := RenderDoc(`<body>
		<div class="sp"><p id=a1></p><p id=a2></p><p id=a3 hidden></p><p id=a4></p></div>
		<div class="other"><p id=b1></p><p id=b2></p></div>
		<ul class="sp"><li id=c1></li><li id=c2><i id=x1></i><i id=x2></i></li></ul>
	</body>`, `
		.sp > :not([hidden]) ~ :not([hidden]) { color: rgb(1,1,1) }
		.sp > p + p { background: rgb(2,2,2) }
		.sp > li ~ li > i ~ i { color: rgb(3,3,3) }`, Options{})
	color := func(id string) string {
		return res.ByID[id].(*El).ComputedValue(nil, "color")
	}
	bg := func(id string) string {
		return res.ByID[id].(*El).ComputedValue(nil, "background-color")
	}
	const one, black = "rgb(1, 1, 1)", "rgb(0, 0, 0)"
	for id, want := range map[string]string{"a1": black, "a2": one, "a4": one, "b1": black, "b2": black, "c2": one, "x1": one /* inherited from #c2 */, "x2": "rgb(3, 3, 3)"} {
		if got := color(id); got != want {
			t.Errorf("#%s color %s, want %s", id, got, want)
		}
	}
	if got := bg("a2"); got != "rgb(2, 2, 2)" {
		t.Errorf("#a2 background %s", got)
	}
	if got := bg("b2"); got == "rgb(2, 2, 2)" {
		t.Errorf("#b2 under .other took .sp > p + p")
	}
}
