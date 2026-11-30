package htmlcss

import (
	"reflect"
	"testing"
)

// styleEqual under each rule answers what building the view and running
// reflect.DeepEqual over it answered, for every pair of styles of a page
// with state variants, masks, custom properties and box sizes.
func TestStyleEqualMatchesViews(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
:root { --c: red }
div { color: var(--c); padding: 2px }
.a { width: 10px; height: 4px; mask-image: linear-gradient(red, transparent) }
.b { width: 20px; mask-image: linear-gradient(blue, transparent); cursor: pointer }
.c { pointer-events: none; border: 1px solid red; outline: 1px solid blue }
.d:hover { color: blue; width: 30px }
.e { --c: green; user-select: none; opacity: .5 }
.f { inherit-me: 1; border-color: inherit }
.m1 { width: 9px; mask-image: linear-gradient(red, transparent) }
.m2 { width: 9px; mask-image: linear-gradient(green, transparent) }
.i1 { cursor: pointer } .i2 { cursor: move; user-select: none }
.p1 { pointer-events: none }
.v1 { --unused: 1 } .v2 { --unused: 2 }
</style></head><body>
<div class=a>a</div><div class=b>b</div><div class="a c">ac</div><div class="b c">bc</div>
<div class=d>d</div><div class="d a">da</div><div class=e>e</div><div class="e a">ea</div>
<div class=f>f</div><div class="f c">fc</div><div style="width: 7px">s</div><div style="mask-image: none">m</div>
<div class=m1>m</div><div class=m2>m</div><div class=i1>i</div><div class=i2>i</div><div class=p1>p</div><div>p</div>
<div class=v1>v</div><div class=v2>v</div><div style="width: 8px">s</div><div style="height: 8px">s</div>
</body></html>`)
	var styles []*ComputedStyle
	var walk func(e *El)
	walk = func(e *El) {
		if e.lastCS != nil {
			styles = append(styles, e.lastCS)
		}
		for _, k := range e.Children() {
			if c, ok := k.(*El); ok {
				walk(c)
			}
		}
	}
	walk(res.Root.(*El))
	if len(styles) < 10 {
		t.Fatalf("only %d styles", len(styles))
	}
	view := func(f func(*ComputedStyle)) func(*ComputedStyle) *ComputedStyle {
		return func(cs *ComputedStyle) *ComputedStyle { v := widgetStyleView(cs); f(v); return v }
	}
	ix := res.Engine.flushIdx
	if ix == nil {
		ix = res.Engine.invIndex()
	}
	cases := []struct {
		name string
		q    *styleEq
		v    func(*ComputedStyle) *ComputedStyle
	}{
		{"widget", eqWidget, widgetStyleView},
		{"mask", eqButMask, view(stripMask)},
		{"interaction", eqButInteraction, view(stripInteraction)},
		{"pointer-events", eqButPointerEvents, view(stripPointerEvents)},
		{"inherit", eqInherit, inheritView},
		{"parent", ix.parentEq(), ix.parentView},
	}
	for _, c := range cases {
		hits := 0
		for _, a := range styles {
			for _, b := range styles {
				va, vb := c.v(a), c.v(b)
				// the views' declaration maps: nil and empty are equal for styleEqual
				if va.raw == nil {
					va.raw = map[string]string{}
				}
				if vb.raw == nil {
					vb.raw = map[string]string{}
				}
				want := reflect.DeepEqual(va, vb)
				if got := styleEqual(a, b, c.q); got != want {
					t.Errorf("%s: styleEqual=%v, views DeepEqual=%v", c.name, got, want)
				}
				if want && a != b {
					hits++
				}
			}
		}
		t.Logf("%s: %d equal pairs of distinct styles", c.name, hits)
	}
}

// HasBox answers what the fragment tree answers, for every element of a
// page with inline elements in text, display: none subtrees and boxes.
func TestHasBoxMatchesFragmentTree(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><body>
<div id=a>text <span id=s>inline <b id=bb>bold</b></span> more <span id=ib style="display:inline-block">ib</span></div>
<div style="display:none"><p id=hidden>x</p></div>
<ul><li>one<li>two</ul><table><tr><td id=td>cell</td></tr></table>
<div style="position:absolute"></div><br id=br><img id=img alt=x>
</body></html>`)
	root := res.Root.(*El)
	tree := BuildFragmentTree(root)
	n, boxes := 0, 0
	var walk func(e *El)
	walk = func(e *El) {
		n++
		want := len(tree.Boxes(e)) > 0
		if want {
			boxes++
		}
		if got := HasBox(root, e); got != want {
			id, _ := e.Attr("id")
			t.Errorf("<%s id=%q>: HasBox=%v, fragment tree %v", e.Tag(), id, got, want)
		}
		for _, k := range e.Kids() {
			if c, ok := k.(*El); ok {
				walk(c)
			}
		}
	}
	walk(root)
	t.Logf("%d elements, %d with boxes", n, boxes)
	if boxes == 0 || boxes == n {
		t.Fatal("the page did not exercise both answers")
	}
}

// An inline style write under a sheet with a [style] rule re-arranges the
// parent without cascading its other children again — unless a rule
// reaches them from the changed one.
func TestStyleAttrWriteKeepsSiblingStyles(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
[style*="display: none"] { color: red }
.m + .b { color: rgb(0, 0, 255) }
div { padding: 1px }
span { position: absolute }
</style></head><body><div id=p>x
<div id=m class=m>m</div><div id=b class=b>b</div><span>c</span><span>d</span><span>e</span><span>f</span><i>g</i><b>h</b>
</div></body></html>`)
	if res.ByID["p"].(*El).flowKids == nil {
		t.Fatal("the parent has no inline flow: the test does not reach the re-arrangement")
	}
	eng := res.Engine
	m, b := res.ByID["m"].(*El), res.ByID["b"].(*El)
	eng.ResetStats()
	m.SetAttr("style", "mask-image: linear-gradient(red, transparent)")
	eng.FlushPendingStyles()
	st := eng.Stats()
	if st.Cascades > 3 {
		t.Fatalf("an inline style write cascaded %d elements (the changed one, maybe its parent and the sibling a rule reaches)", st.Cascades)
	}
	// The sibling rule still sees the change.
	m.SetAttr("class", "")
	eng.FlushPendingStyles()
	if c := b.lastCS.Color; c.B > 0.01 {
		t.Fatalf("after .m went away its sibling kept the .m + .b color %+v", c)
	}
	m.SetAttr("class", "m")
	eng.FlushPendingStyles()
	if c := b.lastCS.Color; c.B < 0.99 {
		t.Fatalf("with .m back the sibling has %+v, want blue", c)
	}
}
