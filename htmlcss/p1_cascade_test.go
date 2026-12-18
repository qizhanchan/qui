package htmlcss

import (
	"testing"
)

// RFC 0006 P1 fixes that the getComputedStyle goldens
// (testdata/style/p1-*) cannot observe; each case cites its spec rule.

// p1Style renders body and returns the computed style of #id.
func p1Style(t *testing.T, css, body, id string) *ComputedStyle {
	t.Helper()
	res := RenderDoc("<!doctype html><html><head><style>"+css+"</style></head><body>"+body+"</body></html>",
		"", Options{ViewportWidth: 640, DocumentRoot: true})
	el, _ := res.ByID[id].(*El)
	if el == nil || el.lastCS == nil {
		t.Fatalf("#%s: no styled El", id)
	}
	return el.lastCS
}

// css-cascade-5 §2.1: a legacy name alias is the same property, so the
// later declaration wins whichever name it uses.
func TestP1LegacyAliasOrder(t *testing.T) {
	cs := p1Style(t, `#a { display: grid; gap: 4px; grid-gap: 8px }
		#b { display: grid; grid-row-gap: 8px; row-gap: 4px }
		#c { word-wrap: break-word; overflow-wrap: normal }`,
		`<div id="a"></div><div id="b"></div><div id="c">x</div>`, "a")
	if cs.RowGap != 8 || cs.ColumnGap != 8 {
		t.Errorf("gap then grid-gap: gaps %v/%v, want 8/8", cs.RowGap, cs.ColumnGap)
	}
	cs = p1Style(t, `#b { display: grid; grid-row-gap: 8px; row-gap: 4px }`, `<div id="b"></div>`, "b")
	if cs.RowGap != 4 {
		t.Errorf("grid-row-gap then row-gap: row gap %v, want 4", cs.RowGap)
	}
	cs = p1Style(t, `#c { word-wrap: break-word; overflow-wrap: normal }`, `<div id="c">x</div>`, "c")
	if cs.BreakWord {
		t.Errorf("word-wrap then overflow-wrap: normal should win")
	}
}

// css-align-3 §8.3: one bad component invalidates the gap shorthand.
func TestP1GapShorthandInvalid(t *testing.T) {
	cs := p1Style(t, `#a { display: grid; gap: 6px bogus }`, `<div id="a"></div>`, "a")
	if cs.RowGap != 0 || cs.ColumnGap != 0 {
		t.Errorf("gap: 6px bogus → %v/%v, want 0/0 (invalid)", cs.RowGap, cs.ColumnGap)
	}
}
