package htmlcss

import "testing"

// Siblings with the same tag and attributes share one computed style
// without matching (sibling_share.go) — except where a selector tells them
// apart by position or by a sibling combinator, keyed by the subject, by a
// parent compound (names, :is() arguments or attribute tests), or not at
// all.
func TestSiblingShareKeepsPositionalStyles(t *testing.T) {
	res := RenderDoc(`<body class="dark">
		<ul id=list><li class="i"></li><li class="i"></li><li class="i"></li></ul>
		<div id=sp class="sp"><p class="x"></p><p class="x"></p></div>
		<div id=spx class="cx space-x-2"><b class="y"></b><b class="y"></b></div>
		<div id=dk class="dk"><s class="z"></s><s class="z"></s></div>
		<section id=sec><em class="w"></em><em class="w"></em></section>
		<div id=plain><code class="t"></code><code class="t"></code><code class="t"></code></div>
	</body>`, `
		li:first-child { color: rgb(1,1,1) }
		li:nth-child(odd) { background: rgb(9,9,9) }
		.sp > :not([hidden]) ~ :not([hidden]) { color: rgb(2,2,2) }
		[class*="space-x-"] > :not([hidden]) ~ :not([hidden]) { color: rgb(3,3,3) }
		:is(.dark .dk) > * + * { color: rgb(4,4,4) }
		section > * + * { color: rgb(5,5,5) }
		.t { color: rgb(6,6,6) }`, Options{})
	kids := func(id string) []*El {
		var out []*El
		for _, w := range res.ByID[id].(*El).Kids() {
			if e, ok := w.(*El); ok && !e.isTextSeg() {
				out = append(out, e)
			}
		}
		return out
	}
	const black = "rgb(0, 0, 0)"
	check := func(id, prop string, want ...string) {
		t.Helper()
		ks := kids(id)
		if len(ks) != len(want) {
			t.Fatalf("#%s: %d children, want %d", id, len(ks), len(want))
		}
		for i, e := range ks {
			if got := e.ComputedValue(nil, prop); got != want[i] {
				t.Errorf("#%s child %d %s = %s, want %s", id, i+1, prop, got, want[i])
			}
		}
	}
	check("list", "color", "rgb(1, 1, 1)", black, black)
	check("list", "background-color", "rgb(9, 9, 9)", "rgba(0, 0, 0, 0)", "rgb(9, 9, 9)")
	check("sp", "color", black, "rgb(2, 2, 2)")
	check("spx", "color", black, "rgb(3, 3, 3)")
	check("dk", "color", black, "rgb(4, 4, 4)")
	check("sec", "color", black, "rgb(5, 5, 5)")
	check("plain", "color", "rgb(6, 6, 6)", "rgb(6, 6, 6)", "rgb(6, 6, 6)")
	if n := res.Engine.Stats().SiblingShares; n < 2 {
		t.Errorf("%d sibling shares; the plain <code> siblings should share", n)
	}
}

// A sheet with :has() still shares: only a :has() on the subject (or its
// sibling chain) tells siblings apart. A subject known by its type alone,
// or by nothing, is kept apart only below the named ancestor its rule
// needs.
func TestSiblingShareWithHasAndAncestorKeys(t *testing.T) {
	res := RenderDoc(`<body>
		<ul id=has><li class="a"><b></b></li><li class="a"></li></ul>
		<div id=box class="box"><div></div><div></div></div>
		<div id=prose class="prose"><span></span><span></span></div>
		<div id=plain><div></div><div></div><span></span><span></span></div>
		<div id=up class="g"><i></i></div>
	</body>`, `
		.a:has(b) { color: rgb(1,1,1) }
		.box > div:first-child { color: rgb(2,2,2) }
		.prose * + * { color: rgb(3,3,3) }
		.g:has(> i) em { color: rgb(4,4,4) }`, Options{})
	kids := func(id string) []*El {
		var out []*El
		for _, w := range res.ByID[id].(*El).Kids() {
			if e, ok := w.(*El); ok && !e.isTextSeg() {
				out = append(out, e)
			}
		}
		return out
	}
	const black = "rgb(0, 0, 0)"
	check := func(id string, want ...string) {
		t.Helper()
		ks := kids(id)
		if len(ks) != len(want) {
			t.Fatalf("#%s: %d children, want %d", id, len(ks), len(want))
		}
		for i, e := range ks {
			if got := e.ComputedValue(nil, "color"); got != want[i] {
				t.Errorf("#%s child %d color = %s, want %s", id, i+1, got, want[i])
			}
		}
	}
	check("has", "rgb(1, 1, 1)", black)
	check("box", "rgb(2, 2, 2)", black)
	check("prose", black, "rgb(3, 3, 3)")
	check("plain", black, black, black, black)
	if n := res.Engine.Stats().SiblingShares; n < 2 {
		t.Errorf("%d sibling shares; #plain's <div> and <span> pairs should share under a sheet with :has()", n)
	}
}

// `.cards ~ *` and @starting-style: siblings after a .cards are kept
// apart; a sheet with @starting-style still shares.
func TestSiblingShareSiblingKeyAndStarting(t *testing.T) {
	res := RenderDoc(`<body>
		<div id=c><p class="cards"></p><span></span><span></span></div>
		<div id=plain><span></span><span></span><span></span></div>
	</body>`, `
		.cards ~ * { color: rgb(1,1,1) }
		@starting-style { span { opacity: 0 } }`, Options{})
	var colors []string
	for _, w := range res.ByID["c"].(*El).Kids() {
		if e, ok := w.(*El); ok && !e.isTextSeg() {
			colors = append(colors, e.ComputedValue(nil, "color"))
		}
	}
	if len(colors) != 3 || colors[0] != "rgb(0, 0, 0)" || colors[1] != "rgb(1, 1, 1)" || colors[2] != "rgb(1, 1, 1)" {
		t.Fatalf("#c colors %v, want black then rgb(1, 1, 1) twice", colors)
	}
	if n := res.Engine.Stats().SiblingShares; n < 2 {
		t.Errorf("%d sibling shares; #plain's spans should share under a sheet with @starting-style", n)
	}
}
