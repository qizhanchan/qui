package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// The descendant invalidation sets restyle exactly what a class change can
// reach, and the cutoff never keeps a stale style.
func TestInvalidationSetsCutoff(t *testing.T) {
	red := func(e *El) bool { return e.lastCS.Color.R > 0.9 && e.lastCS.Color.B < 0.1 }
	blue := func(e *El) bool { return e.lastCS.Color.B > 0.9 && e.lastCS.Color.R < 0.1 }

	// A rule naming a descendant: only it is re-matched.
	eng, body, s1, _, p1, _, _, _ := scopedFixture(t, `.dark section { color: #ff0000 } .other { color: #0000ff }`)
	body.SetClass("dark")
	if !red(s1) || !red(p1) {
		t.Fatalf(".dark section: section red %v, p inherits red %v", red(s1), red(p1))
	}
	body.SetClass("")
	if red(s1) || red(p1) {
		t.Fatal("removing .dark kept the section / p red")
	}
	_ = eng

	// An inherited property on the changed element itself reaches every
	// descendant through inheritance.
	_, body, s1, _, p1, _, _, _ = scopedFixture(t, `.blue { color: #0000ff }`)
	body.SetClass("blue")
	if !blue(s1) || !blue(p1) {
		t.Fatal("inherited color did not reach the descendants")
	}

	// A paint-only change on the parent skips its children, unless a
	// rule reads it through `inherit`.
	eng, body, _, _, _, _, _, _ = scopedFixture(t, `.bg { background: #ff0000 }`)
	before := eng.stats.Skipped
	body.SetClass("bg")
	if eng.stats.Skipped == before {
		t.Error("a background-only class change re-matched the subtree")
	}
	eng, body, _, _, _, _, _, _ = scopedFixture(t, `.bg { background: #ff0000 } section { background: inherit }`)
	before = eng.stats.Skipped
	body.SetClass("bg")
	if eng.stats.Skipped != before {
		t.Error("children skipped although a rule inherits the background")
	}
	if s1 := body.elementKids[0].(*El); !s1.lastCS.HasBackground || s1.lastCS.Background.R < 0.9 {
		t.Errorf("section { background: inherit } = %+v, want the parent's red", s1.lastCS.Background)
	}

	// :is() / :not() arguments in the subject depend on ancestors too.
	_, body, _, _, p1, _, _, _ = scopedFixture(t, `p:not(.on *) { color: #0000ff }`)
	if !blue(p1) {
		t.Fatal("p:not(.on *) should match initially")
	}
	body.SetClass("on")
	if blue(p1) {
		t.Error("p:not(.on *) still matches after .on on an ancestor")
	}
}

// A container class used only by a descendant rule re-matches only the
// elements that rule names (stripe-style theme toggles), not the whole
// subtree.
func TestInvalidationSetsContainerToggle(t *testing.T) {
	eng := NewStyleEngine(`.dark .card { background: #222222 }`)
	body := eng.NewEl("div")
	var rows []qui.Widget
	for i := 0; i < 50; i++ {
		row := eng.NewEl("div")
		card := eng.NewEl("div")
		card.SetClass("card")
		label := eng.NewEl("span")
		label.SetTextContent("x")
		card.SetElementChildren([]qui.Widget{label})
		row.SetElementChildren([]qui.Widget{card})
		rows = append(rows, row)
	}
	body.SetElementChildren(rows)
	eng.SetRoot(body)
	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	win.SetRoot(body)
	eng.Restyle()

	before := eng.styled
	body.SetClass("dark")
	if walked := eng.styled - before; walked > 51 {
		t.Errorf("theme toggle re-matched %d elements, want ≤ 51 (root + 50 cards)", walked)
	}
	card := rows[0].(*El).elementKids[0].(*El)
	if !card.lastCS.HasBackground {
		t.Error(".dark .card did not apply")
	}
}
