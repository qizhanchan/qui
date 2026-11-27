package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// A stylesheet change by whole rules (CSS-in-JS inserting a <style>)
// restyles only the elements those rules can match, like Blink's
// InvalidateForRuleSetChanges; rules that cannot be keyed restyle all.
func TestRuleSetInvalidationRestylesMatchesOnly(t *testing.T) {
	base := `p { color: #000000 }`
	eng, _, _, _, p1, p2, p3, _ := scopedFixture(t, base)
	p3.SetClass("hot")
	eng.FlushPendingStyles()

	full := eng.stats.FullRestyles
	before := eng.styled
	eng.SetCSS(base + "\n.hot { color: #ff0000 }")
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("an added class rule restyled the whole document")
	}
	if walked := eng.styled - before; walked > 2 {
		t.Errorf("added .hot rule restyled %d elements, want only the .hot one", walked)
	}
	if c := p3.lastCS.Color; c.R < 0.9 {
		t.Errorf("p3 (.hot) color = %+v, want red", c)
	}
	if c := p1.lastCS.Color; c.R > 0.1 {
		t.Errorf("p1 color = %+v, want black", c)
	}

	// Removing it restores the style (the removed rule's keys).
	eng.SetCSS(base)
	eng.FlushPendingStyles()
	if c := p3.lastCS.Color; c.R > 0.1 {
		t.Errorf("after removal p3 color = %+v, want black", c)
	}

	// Inserted before existing rules (antd's cssinjs prepends): the same.
	eng.SetCSS("section > .hot { color: #00ff00 }\n" + base)
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("a prepended keyed rule restyled the whole document")
	}
	if c := p3.lastCS.Color; c.G < 0.9 {
		t.Errorf("p3 color = %+v, want green", c)
	}

	// Keyless subjects need the whole document (a :root subject restyles
	// the document element: TestRootRuleRestylesByInheritance).
	for _, add := range []string{"* { color: #ff0000 }", "div:has(p) { color: red }"} {
		n := eng.stats.FullRestyles
		eng.SetCSS(base + "\n" + add)
		if eng.stats.FullRestyles == n {
			t.Errorf("%q did not restyle the whole document", add)
		}
		eng.SetCSS(base)
	}
	if c := p2.lastCS.Color; c.R > 0.1 || c.G > 0.1 {
		t.Errorf("p2 color = %+v, want black after the round trip", c)
	}
}

// @keyframes added or removed touch only the elements animating with them
// (Blink ScopedStyleResolver::KeyframesRulesAdded): an animation waiting
// for its keyframes starts, a running one takes the new frames, and an
// identical rule re-inserted changes nothing.
func TestRuleSetInvalidationKeyframes(t *testing.T) {
	base := `p { color: #000000 } .hot { animation: k 10s infinite }`
	eng, _, _, _, p1, _, p3, _ := scopedFixture(t, base)
	p3.SetClass("hot")
	eng.FlushPendingStyles()
	if n := len(p3.anim.animsOrNil()); n != 0 {
		t.Fatalf("animation running before its @keyframes exist: %d", n)
	}

	full := eng.stats.FullRestyles
	before := eng.styled
	withK := base + "\n@keyframes k { to { opacity: 0.5 } } .unused { color: red }"
	eng.SetCSS(withK)
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("adding @keyframes restyled the whole document")
	}
	if walked := eng.styled - before; walked > 2 {
		t.Errorf("adding @keyframes k restyled %d elements, want only the one animating with k", walked)
	}
	anims := p3.anim.animsOrNil()
	if len(anims) != 1 || len(anims[0].frames) != 1 {
		t.Fatalf("p3 animations after @keyframes k arrived = %+v, want k running", anims)
	}
	if p1.anim != nil && len(p1.anim.anims) > 0 {
		t.Error("p1 started an animation")
	}

	// @font-face changes no computed value.
	before = eng.styled
	eng.SetCSS(withK + "\n@font-face { font-family: X; src: url(x.woff2) }")
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full || eng.styled != before {
		t.Errorf("adding @font-face restyled (full %d→%d, %d elements)", full, eng.stats.FullRestyles, eng.styled-before)
	}

	// Changed keyframes reach the running animation.
	eng.SetCSS(base + "\n@keyframes k { from { opacity: 1 } to { opacity: 0.2 } } .unused { color: red }")
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("changing @keyframes restyled the whole document")
	}
	if a := p3.anim.animsOrNil(); len(a) != 1 || len(a[0].frames) != 2 {
		t.Fatalf("running animation kept its old keyframes: %+v", a)
	}

	// The same rule inserted again (a second <style> with it): nothing to
	// restyle.
	before = eng.styled
	same := base + "\n@keyframes k { from { opacity: 1 } to { opacity: 0.2 } } .unused { color: red }"
	eng.SetCSS(same + "\n@keyframes k { from { opacity: 1 } to { opacity: 0.2 } }")
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("re-inserting an unchanged @keyframes restyled the whole document")
	}
	if walked := eng.styled - before; walked != 0 {
		t.Errorf("re-inserting an unchanged @keyframes restyled %d elements", walked)
	}
}

func TestChangedCSSRegions(t *testing.T) {
	for _, c := range []struct{ old, next, removed, added string }{
		{".a{color:red}", ".a{color:red}.b{color:blue}", "", ".b{color:blue}"},
		{".a{color:red}.b{x:y}", ".a{color:red}", ".b{x:y}", ""},
		// The character diff ends inside the next rule's selector: that rule is
		// taken whole on both sides (a superset is still correct).
		{".a{color:red}.c{z:w}", ".a{color:red}.b{x:y}.c{z:w}", ".c{z:w}", ".b{x:y}.c{z:w}"},
		// A change inside a rule widens to the whole rule.
		{".a{color:red}.b{x:1}", ".a{color:red}.b{x:2}", ".b{x:1}", ".b{x:2}"},
		{"@media (min-width:1px){.a{x:1}}", "@media (min-width:1px){.a{x:2}}", "@media (min-width:1px){.a{x:1}}", "@media (min-width:1px){.a{x:2}}"},
	} {
		r, a := changedCSSRegions(c.old, c.next)
		if r != c.removed || a != c.added {
			t.Errorf("%q → %q: removed %q added %q, want %q / %q", c.old, c.next, r, a, c.removed, c.added)
		}
	}
}

// A keyed rule turning an element into display:contents, when the sheet
// already has display:contents rules (so flatKids already looks through
// such children), restyles only that element and still lifts its children
// into the parent's layout.
func TestRuleSetInvalidationDisplayContents(t *testing.T) {
	base := `section { display: flex; flex-direction: row } p { width: 50px; height: 10px; margin: 0 } .never { display: contents }`
	eng, _, s1, _, p1, p2, _, _ := scopedFixture(t, base)
	wrap := eng.NewEl("div")
	wrap.SetClass("wrap")
	s1.SetElementChildren([]qui.Widget{wrap})
	wrap.SetElementChildren([]qui.Widget{p1, p2})
	eng.FlushPendingStyles()
	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	win.SetRoot(eng.root)
	win.LayoutForTest()
	if p2.Bounds().X != p1.Bounds().X {
		t.Fatalf("before: p2 x=%v, want stacked under p1 (x=%v) inside the block .wrap", p2.Bounds().X, p1.Bounds().X)
	}

	full := eng.stats.FullRestyles
	eng.SetCSS(base + "\n.wrap { display: contents }")
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("a keyed display:contents rule restyled the whole document")
	}
	win.LayoutForTest()
	if p2.Bounds().X-p1.Bounds().X < 49 {
		t.Errorf("after .wrap became display:contents: p1 x=%v p2 x=%v, want them side by side in the flex section",
			p1.Bounds().X, p2.Bounds().X)
	}
}
