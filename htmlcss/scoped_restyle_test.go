package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// scopedFixture builds body > (section1 > p1,p2) (section2 > p3,p4),
// mounted and fully styled — 7 elements total.
func scopedFixture(t *testing.T, css string) (eng *StyleEngine, body, s1, s2, p1, p2, p3, p4 *El) {
	t.Helper()
	eng = NewStyleEngine(css)
	body = eng.NewEl("div")
	s1, s2 = eng.NewEl("section"), eng.NewEl("section")
	p1, p2 = eng.NewEl("p"), eng.NewEl("p")
	p3, p4 = eng.NewEl("p"), eng.NewEl("p")
	p1.SetTextContent("one")
	p2.SetTextContent("two")
	p3.SetTextContent("three")
	p4.SetTextContent("four")
	s1.SetElementChildren([]qui.Widget{p1, p2})
	s2.SetElementChildren([]qui.Widget{p3, p4})
	body.SetElementChildren([]qui.Widget{s1, s2})
	eng.SetRoot(body)

	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	win.SetRoot(body)
	eng.Restyle()
	return
}

// A change to one element restyles only its parent's subtree — the exact
// impact scope of any single-element change (self + descendants +
// following-sibling subtrees) — instead of the whole document.
func TestScopedRestyleWalksOnlyParentSubtree(t *testing.T) {
	eng, _, _, _, p1, p2, _, p4 := scopedFixture(t,
		`.hot { color: #ff0000 } .hot ~ p { color: #00ff00 }`)

	before := eng.styled
	p1.SetClass("hot") // test-mode markDirty flushes inline
	if walked := eng.styled - before; walked != 3 {
		t.Fatalf("scoped restyle walked %d elements, want 3 (section1 + p1 + p2)", walked)
	}
	// The change itself and its sibling-combinator fallout both landed.
	if c := p1.lastCS.Color; c.R < 0.9 {
		t.Fatalf("p1 color = %+v, want red", c)
	}
	if c := p2.lastCS.Color; c.G < 0.9 {
		t.Fatalf("p1's following sibling p2 color = %+v, want green (.hot ~ p)", c)
	}
	// The untouched sibling section kept its default style.
	if c := p4.lastCS.Color; c.G > 0.5 {
		t.Fatalf("p4 (other section) color = %+v, must not pick up .hot ~ p", c)
	}
}

func TestUnusedInheritedVariableKeepsMeasuredWidgets(t *testing.T) {
	eng, body, _, _, p1, _, _, _ := scopedFixture(t, `:root{--unused:1px} .consumer{width:var(--unused)}`)
	before := eng.applied
	body.SetAttr("style", "--unused:20px")
	if applied := eng.applied - before; applied != 1 {
		t.Fatalf("unused inherited variable rebuilt %d widgets, want root only", applied)
	}
	// The skipped widgets still inherit the new value when they begin
	// consuming it after a later DOM mutation.
	p1.SetClass("consumer")
	if p1.lastCS.Width != 20 {
		t.Fatalf("skipped widget kept a stale variable table: width=%g", p1.lastCS.Width)
	}
}

func TestInheritedVariableCanCreateGeneratedContent(t *testing.T) {
	_, body, _, _, p1, _, _, _ := scopedFixture(t, `p::after{content:var(--suffix, none)}`)
	body.SetAttr("style", `--suffix:"visible"`)
	if p1.gen().paText != "visible" {
		t.Fatalf("variable change skipped a previously absent pseudo-element: %q", p1.gen().paText)
	}
}

// A descendant selector keyed off an ancestor class re-applies to the
// whole subtree when the ancestor's class changes.
func TestScopedRestyleDescendantCascade(t *testing.T) {
	_, _, s1, _, p1, p2, p3, _ := scopedFixture(t,
		`.dark p { color: #ffffff }`)

	s1.SetClass("dark")
	white := qui.Color{R: 1, G: 1, B: 1, A: 1}
	if p1.lastCS.Color != white || p2.lastCS.Color != white {
		t.Fatalf("descendants of .dark not restyled: p1=%+v p2=%+v", p1.lastCS.Color, p2.lastCS.Color)
	}
	if p3.lastCS.Color == white {
		t.Fatalf("p3 outside .dark subtree must stay default")
	}
}

// A dirty burst whose scopes nest (child's scope inside an ancestor's
// scope) collapses to the outermost scope — no element walked twice.
func TestScopedRestylePrunesNestedScopes(t *testing.T) {
	eng, _, s1, _, p1, _, _, _ := scopedFixture(t, ``)

	// Simulate a coalesced burst: p1 dirty (scope s1) AND s1 dirty
	// (scope body). s1's scope is inside body's ⇒ one walk of 7.
	eng.dirty = map[*El]dirtyKind{p1: dirtyParent, s1: dirtyParent}
	before := eng.styled
	eng.flush()
	if walked := eng.styled - before; walked != 7 {
		t.Fatalf("nested-scope burst walked %d elements, want 7 (one body walk)", walked)
	}
}

// Two dirty elements in independent subtrees restyle both scopes and
// nothing else.
func TestScopedRestyleIndependentScopes(t *testing.T) {
	eng, _, _, _, p1, _, p3, _ := scopedFixture(t, ``)

	eng.dirty = map[*El]dirtyKind{p1: dirtyParent, p3: dirtyParent}
	before := eng.styled
	eng.flush()
	if walked := eng.styled - before; walked != 6 {
		t.Fatalf("independent burst walked %d elements, want 6 (both sections, no body)", walked)
	}
}

// A change on the root element (no parent) restyles from the root itself,
// re-matching only what its class can restyle (the descendant
// invalidation set of .x names p): the root and the four paragraphs, not
// the sections.
func TestScopedRestyleRootScope(t *testing.T) {
	eng, body, _, _, p1, _, _, p4 := scopedFixture(t, `.x p { color: #ff0000 }`)

	before := eng.styled
	body.SetClass("x")
	if walked := eng.styled - before; walked != 5 {
		t.Fatalf("root change walked %d elements, want 5 (root + 4 p)", walked)
	}
	for _, p := range []*El{p1, p4} {
		if c := p.lastCS.Color; c.R < 0.9 {
			t.Errorf("p color = %+v, want red after .x on the root", c)
		}
	}
	body.SetClass("")
	if c := p1.lastCS.Color; c.R > 0.5 {
		t.Errorf("p color = %+v after removing .x, want not red", c)
	}
}

// An unadopted top-level element (a portal/dialog root) is its own scope:
// mutating it restyles just its subtree, not the main document.
func TestScopedRestylePortalRootScope(t *testing.T) {
	eng, _, _, _, _, _, _, _ := scopedFixture(t, `.pop { background: #0000ff }`)

	portal := eng.NewEl("div") // never adopted ⇒ stays a restyle root
	before := eng.styled
	portal.SetClass("pop")
	if walked := eng.styled - before; walked != 1 {
		t.Fatalf("portal-root change walked %d elements, want 1", walked)
	}
	if got := portal.Style().Background; got.B < 0.9 {
		t.Fatalf("portal background = %+v, want blue", got)
	}
}

// Resizing an element through its style attribute (a dragged panel
// border) re-applies that element only: its descendants compute the very
// style they had, so they keep their widgets, inline runs and cached
// measurements. Re-applying them rebuilt every text run below and
// re-shaped all of it on each frame of the drag.
func TestScopedRestyleKeepsUnchangedDescendants(t *testing.T) {
	eng, body, s1, _, p1, p2, _, _ := scopedFixture(t, `p { color: #ff0000 }`)
	qui.MeasureChild(body, qui.Size{W: 400})
	if p1.IsLayoutDirty() {
		t.Fatal("fixture left p1 dirty")
	}
	kids := p1.ChildList()

	before := eng.applied
	s1.SetAttr("style", "height: 120px")
	if got := eng.applied - before; got != 1 {
		t.Fatalf("style change re-applied %d elements, want 1 (section1 only)", got)
	}
	if s1.lastCS.Height != 120 {
		t.Fatalf("section1 height = %v, want 120", s1.lastCS.Height)
	}
	// p1 kept its widgets (its inline run was not rebuilt).
	if k := p1.ChildList(); len(k) != len(kids) || (len(k) > 0 && k[0] != kids[0]) {
		t.Fatal("p1's children were rebuilt")
	}
	// A change that does reach the descendants still applies to them.
	s1.SetAttr("style", "height: 120px; color: #0000ff")
	if c := p1.lastCS.Color; c.B > 0.9 {
		t.Fatalf("p overrides color, got %+v", c)
	}
	s1.SetAttr("style", "height: 120px; font-size: 20px")
	if p2.lastCS.FontSize != 20 {
		t.Fatalf("p2 font size = %v, want inherited 20", p2.lastCS.FontSize)
	}
}

// A style attribute change restyles the element alone unless it changes
// something its subtree inherits — or the sheet selects on [style].
func TestStyleAttrRestyleScope(t *testing.T) {
	eng, _, s1, _, p1, _, _, _ := scopedFixture(t, `p { margin: 2px }`)
	before := eng.styled
	s1.SetAttr("style", "height: 90px")
	if walked := eng.styled - before; walked != 1 {
		t.Fatalf("height change walked %d elements, want 1", walked)
	}
	before = eng.styled
	s1.SetAttr("style", "height: 90px; color: #00ff00")
	if walked := eng.styled - before; walked != 3 {
		t.Fatalf("inherited color change walked %d elements, want 3 (section + 2 p)", walked)
	}
	if c := p1.lastCS.Color; c.G < 0.9 {
		t.Fatalf("p1 color %+v, want inherited green", c)
	}

	// State variants (an :active rule) carry the size too.
	eng3, _, s3, _, _, _, _, _ := scopedFixture(t, `section:active { background: #111111 } section:hover { color: #222222 }`)
	before = eng3.styled
	s3.SetAttr("style", "height: 70px")
	if walked := eng3.styled - before; walked != 1 {
		t.Fatalf("height change with state variants walked %d elements, want 1", walked)
	}

	eng2, _, s, _, q1, _, _, _ := scopedFixture(t, `section[style] p { color: #0000ff }`)
	s.SetAttr("style", "height: 50px")
	if c := q1.lastCS.Color; c.B < 0.9 {
		t.Fatalf("[style] selector not re-matched: p color %+v", c)
	}
	_ = eng2
}

// Toggling only pointer-events (sites do it on every scroll to suppress
// hover) retargets hit testing without re-applying any element, so the
// subtree keeps its measurements and nothing repaints.
func TestPointerEventsToggleSkipsApply(t *testing.T) {
	eng, _, s1, _, p1, p2, _, _ := scopedFixture(t, `p { color: #333 }`)
	before := eng.applied
	s1.SetAttr("style", "pointer-events: none;")
	if n := eng.applied - before; n != 0 {
		t.Fatalf("pointer-events toggle re-applied %d elements, want 0", n)
	}
	for _, e := range []*El{s1, p1, p2} {
		if !e.PointerTransparent() || !e.lastCS.PointerNone {
			t.Fatalf("%s not pointer-transparent after pointer-events:none", e.tag)
		}
	}
	s1.SetAttr("style", "")
	if n := eng.applied - before; n != 0 {
		t.Fatalf("pointer-events reset re-applied %d elements, want 0", n)
	}
	if p1.PointerTransparent() || p1.lastCS.PointerNone {
		t.Fatal("p1 still pointer-transparent after pointer-events reset")
	}
	// A visual change in the same attribute still applies.
	s1.SetAttr("style", "pointer-events: none; color: #f00")
	if eng.applied == before {
		t.Fatal("a color change alongside pointer-events was not applied")
	}
}

// A pointer-events toggle reaches inheriting descendants without
// recomputing their cascade, and stops at a descendant that declares its
// own value.
func TestPointerEventsToggleSkipsDescendantCascade(t *testing.T) {
	eng, _, s1, _, p1, p2, _, _ := scopedFixture(t, `p { color: #333 } .own { pointer-events: auto }`)
	p2.SetClass("own")
	s1.SetAttr("style", "pointer-events: none;")
	if !p1.PointerTransparent() || p2.PointerTransparent() {
		t.Fatalf("p1 transparent=%v (want true), p2 with own auto transparent=%v (want false)",
			p1.PointerTransparent(), p2.PointerTransparent())
	}
	if p1.lastCS.Color != p2.lastCS.Color {
		t.Fatal("descendant style lost its cascade values")
	}
	_ = eng
}

func TestHasRuleDoesNotWidenUnselectedAttributes(t *testing.T) {
	eng, _, section, _, p, _, _, _ := scopedFixture(t, `div:has(.selected){color:red}`)
	before := eng.styled
	section.SetAttr("style", "height:90px")
	if got := eng.styled - before; got != 1 {
		t.Fatalf("unselected style attribute walked %d elements", got)
	}
	before = eng.styled
	p.SetAttr("aria-expanded", "true")
	if got := eng.styled - before; got != 1 {
		t.Fatalf("unselected ARIA attribute walked %d elements", got)
	}
	p.RemoveAttr("aria-expanded")
	eng.SetCSS(`div:has([aria-expanded=true]){color:red}`)
	p.SetAttr("aria-expanded", "true")
	if section.lastCS.Color.R < .9 {
		t.Fatal("attribute selected inside :has did not restyle ancestor")
	}
}

func TestHasRuleDoesNotWidenOtherSelectedAttributes(t *testing.T) {
	eng, _, section, _, p, _, _, _ := scopedFixture(t, `div:has([data-other]){color:red}p[data-active]{color:blue}`)
	before := eng.styled
	p.SetAttr("data-active", "")
	if walked := eng.styled - before; walked > 3 {
		// At most the local parent's walk (invalidation sets keep the
		// siblings no rule names off it).
		t.Fatalf("unrelated :has widened local attribute to %d elements", walked)
	}
	if p.lastCS.Color.B < .9 {
		t.Fatal("local attribute selector did not update")
	}
	p.SetAttr("data-other", "")
	if section.lastCS.Color.R < .9 {
		t.Fatal("attribute used by :has did not restyle ancestors")
	}
}

func TestHasRuleClassIdentityInvalidation(t *testing.T) {
	eng, _, section, _, p, _, _, _ := scopedFixture(t, `div:has(.selected){color:red}.local{background:blue}`)
	before := eng.styled
	p.SetClass("local")
	if got := eng.styled - before; got > 3 {
		t.Fatalf("unrelated class walked %d elements", got)
	}
	p.SetClass("local selected")
	if section.lastCS.Color.R < .9 {
		t.Fatal("new class did not invalidate :has ancestor")
	}
	p.SetClass("local")
	if section.lastCS.Color.R > .9 {
		t.Fatal("removed class did not invalidate :has ancestor")
	}
}
