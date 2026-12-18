package htmlcss

import "testing"

// ComputedStyleForState answers of one task are reused by the next while
// the styles and the interaction state are the same, and computed anew
// when the hover target changes or a restyle happens.
func TestComputedStyleForStateKeptAcrossTasks(t *testing.T) {
	const doc = `<!doctype html><html><head><style>
.box { color: rgb(1, 2, 3) }
.box:hover { color: rgb(9, 9, 9) }
.wrap:hover .box { background: rgb(4, 5, 6) }
</style></head><body><div class=wrap id=wrap><p class=box id=box>x</p></div><p id=other>y</p></body></html>`
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	rd := RenderDoc(doc, "", Options{ViewportWidth: 300, ViewportHeight: 200, DocumentRoot: true})
	eng := rd.Engine
	box, wrap, other := rd.ByID["box"].(*El), rd.ByID["wrap"].(*El), rd.ByID["other"].(*El)
	eng.InvalidateStateStyles()
	a := box.ComputedStyleForState(nil, nil)
	eng.InvalidateStateStyles() // a new task
	if b := box.ComputedStyleForState(nil, nil); b != a {
		t.Fatal("the same styles and state in a new task resolved the cascade again")
	}
	eng.InvalidateStateStyles()
	// A hover target elsewhere is part of the state the cascade sees (a
	// sibling selector may look at it): resolved again, to the same values.
	if b := box.ComputedStyleForState(other, nil); b.Color != a.Color {
		t.Fatalf("a hover target elsewhere changed the color to %v", b.Color)
	}
	eng.InvalidateStateStyles()
	h := box.ComputedStyleForState(box, nil)
	if h == a || h.Color == a.Color {
		t.Fatalf("hovering the element kept the resting style (color %v)", h.Color)
	}
	eng.InvalidateStateStyles()
	w := box.ComputedStyleForState(wrap, nil)
	if w == a || w == h || w.Color != a.Color {
		t.Fatalf("hovering the ancestor: got color %v, want the resting color with the ancestor rule's background", w.Color)
	}
	eng.InvalidateStateStyles()
	if b := box.ComputedStyleForState(nil, nil); b.Color != a.Color {
		t.Fatalf("back at rest: color %v, want %v", b.Color, a.Color)
	}
	// A restyle starts over.
	box.SetAttr("style", "color: rgb(7, 7, 7)")
	eng.FlushPendingStyles()
	eng.InvalidateStateStyles()
	if b := box.ComputedStyleForState(nil, nil); b == a || b.Color == a.Color {
		t.Fatalf("after a restyle the kept answer was returned (color %v)", b.Color)
	}
}
