package htmlcss

import (
	"strings"
	"testing"
)

// TestUASheetParses: every rule of the UA stylesheets survives parsing
// (an invalid selector would silently drop its rule).
func TestUASheetParses(t *testing.T) {
	for name, css := range map[string]string{"base": uaBaseCSS, "web": uaWebCSS} {
		want := strings.Count(css, "{")
		if got := len(ParseCSS(css).Rules); got != want {
			t.Errorf("%s UA sheet: %d rules parsed, want %d", name, got, want)
		}
	}
}

// TestUASheetMatches spot-checks UA rules that used to be special cases.
func TestUASheetMatches(t *testing.T) {
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(false) })
	res := RenderDoc(`<body><a id=a1>x</a><a id=a2 href=#>y</a><input id=sub type=submit><input id=txt><ul><li><ul id=nested></ul></li></ul><p id=h hidden>z</p><input id=hid type=HIDDEN></body>`,
		`#h{}`, Options{})
	cs := func(id string) *ComputedStyle { return res.ByID[id].(*El).lastCS }
	if cs("a1").Underline || !cs("a2").Underline {
		t.Error("a[href] underline wrong")
	}
	if cs("sub").raw["padding"] != "1px 6px" || cs("txt").raw["padding"] != "1px 2px" {
		t.Errorf("control padding: submit %q text %q", cs("sub").raw["padding"], cs("txt").raw["padding"])
	}
	if cs("nested").raw["margin"] != "0" {
		t.Errorf("nested list margin = %q", cs("nested").raw["margin"])
	}
	for _, id := range []string{"h", "hid"} {
		if w, ok := res.ByID[id]; ok && w != nil && !w.(*El).displayNone {
			t.Errorf("#%s should be display:none", id)
		}
	}
}
