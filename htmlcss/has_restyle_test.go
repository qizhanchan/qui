package htmlcss

import "testing"

// :has() is parent-facing: a mutation on a deep descendant must restyle the
// matching ancestor, not only the changed element's immediate parent scope.
func TestScopedRestyleDeepHasInvalidatesRoot(t *testing.T) {
	eng, body, _, _, p1, _, _, _ := scopedFixture(t,
		`div:has(.hot) { background: #ff0000 }`)

	before := eng.styled
	p1.SetClass("hot")
	// The :has() anchors (each div above the change) restyle one by one
	// plus the changed element's own scope — about the document's size
	// here, never more.
	if walked := eng.styled - before; walked > 8 {
		t.Fatalf("deep :has restyle walked %d elements, want at most 8", walked)
	}
	if got := body.Style().Background; got.R < 0.9 {
		t.Fatalf("ancestor style after descendant mutation = %+v, want red", got)
	}
}

// A :has() rule only widens a restyle when its subject compound can match
// an ancestor of the change (or one of their siblings): with
// `.card:has(.hot)` and no .card around, a change deep in the tree keeps its
// local scope instead of restyling the whole document (GitHub's pages carry
// such rules and restyled 2.5k elements per mutation).
func TestHasRuleWidensOnlyThroughItsSubject(t *testing.T) {
	eng, _, s1, _, p1, p2, _, _ := scopedFixture(t,
		`.card:has(.hot) { color: #ff0000 } :is(.panel, .box):has(> .hot) { background: #00ff00 } .menu :has(> .hot) { opacity: .5 }`)

	before := eng.styled
	p1.SetTextContent("changed")
	if walked := eng.styled - before; walked > 3 {
		t.Fatalf("text change with no :has subject around walked %d elements, want its parent subtree", walked)
	}
	s1.SetClass("card")
	p2.SetClass("hot")
	if s1.lastCS.Color.R < 0.9 {
		t.Fatalf(".card:has(.hot) not applied: %+v", s1.lastCS.Color)
	}
	p2.SetClass("")
	if s1.lastCS.Color.R > 0.5 {
		t.Fatal(".card:has(.hot) kept after .hot went away")
	}
	// :is() subjects and keyless subjects under a context compound.
	s1.SetClass("box")
	p2.SetClass("hot")
	if s1.lastCS.Background.G < 0.9 {
		t.Fatalf(":is(.panel, .box):has(> .hot) not applied: %+v", s1.lastCS.Background)
	}
}

// A :has() whose arguments all start with > flips only an anchor whose
// child on the path to the change can match the argument's first compound:
// YouTube's `:has(>[role=dialog] .host) [dialog]` anchors on every element,
// and each change under a [role] restyled the whole page through <html>.
func TestChildHasPrunesAnchorsByPathChild(t *testing.T) {
	eng, body, s1, s2, p1, p2, p3, _ := scopedFixture(t,
		`:has(> [data-dialog] .host) p { color: #ff0000 } .box:has(> .hot) { background: #00ff00 }`)

	// No [data-dialog] child on the path: a change deep in s2 restyles its
	// own scope, not the document.
	before := eng.styled
	p3.SetClass("host")
	if walked := eng.styled - before; walked > 3 {
		t.Fatalf("change with no matching path child walked %d elements, want its local scope", walked)
	}
	if p1.lastCS.Color.R > 0.5 {
		t.Fatal("rule applied without a [data-dialog] child")
	}
	p3.SetClass("")

	// s1 becomes the [data-dialog] child of body: body is the anchor once
	// .host appears below s1, and every p under body turns red.
	s1.SetAttr("data-dialog", "")
	p2.SetClass("host")
	if p1.lastCS.Color.R < 0.9 || p3.lastCS.Color.R < 0.9 {
		t.Fatalf("`:has(> [data-dialog] .host) p` not applied: p1 %+v p3 %+v", p1.lastCS.Color, p3.lastCS.Color)
	}
	p2.SetClass("")
	if p1.lastCS.Color.R > 0.5 {
		t.Fatal("rule kept after .host went away")
	}
	// The path child's own attribute change still flips the anchor.
	p2.SetClass("host")
	s1.RemoveAttr("data-dialog")
	if p1.lastCS.Color.R > 0.5 {
		t.Fatal("rule kept after the path child lost [data-dialog]")
	}

	// `.box:has(> .hot)`: a grandchild does not count, a child does.
	s2.SetClass("box")
	p3.SetClass("hot")
	if s2.lastCS.Background.G < 0.9 {
		t.Fatalf(".box:has(> .hot) not applied: %+v", s2.lastCS.Background)
	}
	body.SetClass("box")
	if body.lastCS.Background.G > 0.5 {
		t.Fatal(".box:has(> .hot) matched through a grandchild")
	}
}

// The anchor must carry what the :has() compound requires, attribute
// names included: `[data-dialog]:not(:has(.host))` does not anchor on
// every ancestor of a change (YouTube's restyled <html> through it).
func TestHasSubjectAttributeLimitsAnchors(t *testing.T) {
	eng, _, s1, _, _, p2, p3, _ := scopedFixture(t,
		`[data-dialog]:not(:has(.host)) { color: #ff0000 }`)
	before := eng.styled
	p3.SetClass("host")
	if walked := eng.styled - before; walked > 3 {
		t.Fatalf("change with no [data-dialog] anchor walked %d elements, want its local scope", walked)
	}
	s1.SetAttr("data-dialog", "")
	if s1.lastCS.Color.R < 0.9 {
		t.Fatalf("[data-dialog]:not(:has(.host)) not applied: %+v", s1.lastCS.Color)
	}
	p2.SetClass("host")
	if s1.lastCS.Color.R > 0.5 {
		t.Fatal("rule kept once .host appeared below the anchor")
	}
	p2.SetClass("")
	if s1.lastCS.Color.R < 0.9 {
		t.Fatal("rule not back after .host went away")
	}
}

// Attribute values count too: a path child with role="main" cannot be the
// [role=dialog] of `:has(> [role=dialog] .host)` (YouTube's
// ytd-watch-flexy carries role="main").
func TestChildHasChecksAttributeValues(t *testing.T) {
	eng, _, s1, _, p1, p2, _, _ := scopedFixture(t,
		`:has(> [role=dialog] .host) p { color: #ff0000 }`)
	s1.SetAttr("role", "main")
	before := eng.styled
	p2.SetClass("host")
	if walked := eng.styled - before; walked > 3 {
		t.Fatalf("change under role=main walked %d elements, want its local scope", walked)
	}
	if p1.lastCS.Color.R > 0.5 {
		t.Fatal("rule applied under role=main")
	}
	s1.SetAttr("role", "dialog")
	if p1.lastCS.Color.R < 0.9 {
		t.Fatalf("rule not applied once role=dialog: %+v", p1.lastCS.Color)
	}
}
