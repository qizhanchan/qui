package htmlcss

import (
	"testing"
)

// Directed invariant cases: one mutation family each, against sheets that
// make that mutation reach beyond the element (see restyle_harness_test.go).
// Cases marked known reproduce a gap of docs/audit/merged/02-selectors-
// invalidation.md; they skip while the gap stands and fail once it is
// fixed, so the fix drops the mark. Known today:
//
//   - H01: *-of-type pseudo-classes, and `+` / `~` inside :is() / :not() /
//     :where(), are missing from the structural extraction (P1);
//   - H11: a layout-changing ancestor-:hover rule that starts to match while
//     its trigger is hovered (class change on trigger or dependent) waits
//     for the next hover boundary, and the dependent's descendants inherit
//     from the wrong state variant (P6, live state matching);
//   - F01 (found by this harness, not in the audit): an inline child that
//     becomes foldable into its parent's inline runs (its id removed) does
//     not rebuild a parent that had no runs.

const invList = `<ul id="list"><li id="l1" class="a">one</li><li id="l2">two</li><li id="l3">three</li></ul>`

const invMixed = `<div id="box"><p id="p1">one</p><span id="s1">x</span><p id="p2">two</p><span id="s2">y</span><p id="p3">three</p></div>`

func TestRestyleInvariantAttributes(t *testing.T) {
	runInvCases(t, []invCase{
		{name: "class/self", html: invList, css: `.on { color: #ff0000; padding: 4px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetClass("on")
				step("add .on")
				d.el(t, "l2").SetClass("")
				step("remove .on")
			}},
		{name: "class/descendant", html: invList, css: `.dark li { color: #ff0000 } .dark { --c: 3px } li { padding: var(--c, 1px) }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "list").SetClass("dark")
				step("container .dark")
				d.el(t, "list").SetClass("")
				step("container un-.dark")
			}},
		{name: "class/adjacent", html: invList, css: `.a + li { color: #ff0000 } .a ~ li { padding: 3px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l1").SetClass("")
				step("drop .a from first")
				d.el(t, "l2").SetClass("a")
				step("add .a to second")
			}},
		{name: "class/sibling-in-is", known: "H01: `~` inside :is() does not mark the sheet structural",
			html: invList, css: `li:is(.a ~ li) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l1").SetClass("")
				step("drop .a from the first li")
			}},
		{name: "class/adjacent-in-not", known: "H01: `+` inside :not() does not mark the sheet structural",
			html: invList, css: `li:not(.a + li) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l1").SetClass("")
				step("drop .a from the first li")
			}},
		{name: "class/sibling-in-where", known: "H01: `~` inside :where() does not mark the sheet structural",
			html: invList, css: `:where(.a ~ .x) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l3").SetClass("x")
				step("add .x to the third li")
				d.el(t, "l1").SetClass("")
				step("drop .a from the first li")
			}},
		{name: "id/sibling", html: invList, css: `#l1 + li { color: #ff0000 } #l2 ~ li { padding: 2px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l1").SetElementID("zz")
				step("rename #l1")
				d.el(t, "zz").SetElementID("l1")
				step("restore #l1")
			}},
		{name: "attr/selector", html: invList, css: `[data-x] { color: #ff0000 } [data-x="2"] + li { padding: 5px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l1").SetAttr("data-x", "1")
				step("data-x=1")
				d.el(t, "l1").SetAttr("data-x", "2")
				step("data-x=2")
				d.el(t, "l1").RemoveAttr("data-x")
				step("remove data-x")
			}},
		{name: "attr/unmentioned", html: invList, css: `li { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetAttr("data-y", "1")
				step("data-y")
			}},
		{name: "attr/content-attr", html: invList, css: `li::after { content: attr(data-n) }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetAttr("data-n", "7")
				step("data-n=7")
			}},
		{name: "attr/content-attr-with-has", html: invList, css: `li::after { content: attr(data-n) } .zz:has(.yy) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetAttr("data-n", "7")
				step("data-n=7")
			}},
		{name: "attr/style", html: invList, css: `li { color: #ff0000 } ul { font-size: 10px } li { padding: 1em }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "list").SetAttr("style", "font-size: 20px")
				step("style font-size")
				d.el(t, "list").SetAttr("style", "width: 100px")
				step("style width")
			}},
		{name: "attr/presentational-hidden", html: invList, css: `li { padding: 2px } .zz:has(.yy) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetAttr("hidden", "")
				step("hidden")
				d.el(t, "l2").RemoveAttr("hidden")
				step("unhidden")
			}},
		{name: "fold/id-removed", known: "F01: an inline child that becomes foldable (id removed) does not rebuild its parent's inline runs",
			html: `<span id="y">t11</span><span><p>x</p></span>`, css: `p { margin: 0 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "y").SetElementID("")
				step("remove the inline span's id")
			}},
		{name: "fold/box-class", html: `<div id="w"><span id="s" class="box">a</span><span>b</span></div>`, css: `.box { border: 1px solid #000000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "s").SetClass("")
				step("drop the box decoration")
				d.el(t, "s").SetClass("box")
				step("restore it")
			}},
		{name: "fold/display-class", html: `<div id="w"><span id="s" class="blk">a</span><span>b</span></div>`, css: `.blk { display: block }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "s").SetClass("")
				step("display block → inline")
				d.el(t, "s").SetClass("blk")
				step("display inline → block")
			}},
		{name: "attr/before-from-ancestor", html: invList, css: `.on li::before { content: "*" }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "list").SetClass("on")
				step("ancestor .on")
			}},
	})
}

func TestRestyleInvariantText(t *testing.T) {
	runInvCases(t, []invCase{
		{name: "text/plain", html: invList, css: `li { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetTextContent("a much longer text than before")
				step("longer text")
			}},
		{name: "text/empty", html: invList, css: `li:empty { padding: 9px } li:empty + li { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l2").SetTextContent("")
				step("empty #l2")
				d.el(t, "l2").SetTextContent("back")
				step("refill #l2")
			}},
		{name: "text/has-empty", html: invList, css: `ul:has(li:empty) { padding: 9px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "l3").SetTextContent("")
				step("empty #l3")
			}},
	})
}

func TestRestyleInvariantChildren(t *testing.T) {
	prepend := func(t *testing.T, d *invDoc, step func(string)) {
		d.insertAt(d.el(t, "list"), 0, `<li id="new">new</li>`)
		step("prepend li")
		d.removeAt(d.el(t, "list"), 0)
		step("remove first li")
	}
	appendLi := func(t *testing.T, d *invDoc, step func(string)) {
		list := d.el(t, "list")
		d.insertAt(list, len(list.elementKids), `<li id="new">new</li>`)
		step("append li")
		d.removeAt(list, len(list.elementKids)-1)
		step("remove last li")
	}
	middleP := func(t *testing.T, d *invDoc, step func(string)) {
		d.insertAt(d.el(t, "box"), 0, `<p id="p0">zero</p>`)
		step("prepend p")
		d.removeAt(d.el(t, "box"), 1)
		step("remove first original p")
		d.insertAt(d.el(t, "box"), 99, `<p id="p9">nine</p>`)
		step("append p")
	}
	runInvCases(t, []invCase{
		{name: "plain", html: invList, css: `li { color: #ff0000 }`, mutate: prepend},
		{name: "first-child", html: invList, css: `li:first-child { color: #ff0000 }`, mutate: prepend},
		{name: "last-child", html: invList, css: `li:last-child { color: #ff0000 }`, mutate: appendLi},
		{name: "nth-child", html: invList, css: `li:nth-child(2n) { color: #ff0000 }`, mutate: prepend},
		{name: "nth-last-child", html: invList, css: `li:nth-last-child(2) { color: #ff0000 }`, mutate: appendLi},
		{name: "only-child", html: `<ul id="list"><li id="l1">one</li></ul>`, css: `li:only-child { color: #ff0000 }`, mutate: appendLi},
		{name: "adjacent", html: invList, css: `li + li { color: #ff0000 }`, mutate: prepend},
		{name: "empty-parent", html: `<ul id="list"></ul>`, css: `ul:empty { padding: 9px } ul { color: #ff0000 }`, mutate: appendLi},
		{name: "first-of-type", known: "H01: :first-of-type is missing from the structural pseudo lists",
			html: invMixed, css: `p:first-of-type { color: #ff0000 }`, mutate: middleP},
		{name: "last-of-type", known: "H01: :last-of-type is missing from the structural pseudo lists",
			html: invMixed, css: `p:last-of-type { color: #ff0000 }`, mutate: middleP},
		{name: "only-of-type", known: "H01: :only-of-type is missing from the structural pseudo lists",
			html: `<div id="box"><p id="p1">one</p><span>x</span></div>`, css: `p:only-of-type { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.insertAt(d.el(t, "box"), 99, `<p id="p9">nine</p>`)
				step("append a second p")
			}},
		{name: "nth-of-type", html: invMixed, css: `p:nth-of-type(2) { color: #ff0000 }`, mutate: middleP},
		{name: "nth-last-of-type", known: "H01: :nth-last-of-type is missing from the structural pseudo lists",
			html: invMixed, css: `p:nth-last-of-type(1) { color: #ff0000 }`, mutate: middleP},
		{name: "of-type-in-not", known: "H01: :first-of-type inside :not() is missing from the structural pseudo lists",
			html: invMixed, css: `p:not(:first-of-type) { color: #ff0000 }`, mutate: middleP},
		{name: "reorder/nth-child", html: invList, css: `li:nth-child(odd) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				list := d.el(t, "list")
				k := list.Kids()
				k[0], k[2] = k[2], k[0]
				list.SetElementChildren(k)
				step("swap first and last")
			}},
		{name: "has/child", html: invList, css: `ul:has(> .hot) { padding: 7px } ul:has(> .hot) li { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.insertAt(d.el(t, "list"), 1, `<li class="hot">hot</li>`)
				step("insert .hot")
				d.removeAt(d.el(t, "list"), 1)
				step("remove .hot")
			}},
		{name: "has/adjacent-arg", html: invList, css: `li:has(+ .hot) { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.insertAt(d.el(t, "list"), 2, `<li class="hot">hot</li>`)
				step("insert .hot before #l3")
				d.removeAt(d.el(t, "list"), 2)
				step("remove it")
			}},
		{name: "has/nth-in-arg", html: invList, css: `ul:has(> li:nth-child(4)) { padding: 7px }`, mutate: appendLi},
		{name: "has/keyless-insert", html: invList, css: `li:has(+ li + li) { color: #ff0000 }`, mutate: prepend},
	})
}

func TestRestyleInvariantState(t *testing.T) {
	html := `<div id="card" class="card"><span id="t" class="t">title</span><a id="a" href="#x">link</a><input id="in"><button id="b">go</button></div><div id="after" class="after">after</div>`
	runInvCases(t, []invCase{
		{name: "hover/color", html: html, css: `a:hover { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "a"), true)
				step("hover a")
				hover(d.el(t, "a"), false)
				step("leave a")
			}},
		{name: "hover/ancestor-layout", html: html, css: `.card:hover .t { padding: 10px; display: block }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "card"), true)
				step("hover .card")
				hover(d.el(t, "card"), false)
				step("leave .card")
			}},
		{name: "hover/sibling-layout", html: html, css: `.card:hover + .after { padding: 10px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "card"), true)
				step("hover .card")
				hover(d.el(t, "card"), false)
				step("leave .card")
			}},
		{name: "hover/trigger-gains-class", known: "H11: a layout-changing ancestor-:hover rule that starts to match while its trigger is already hovered is not applied until the next hover boundary (state variants, not live state)",
			html: html, css: `.on:hover .t { padding: 10px; display: block }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "card"), true)
				step("hover the card")
				d.el(t, "card").SetClass("card on")
				step("hovered card gains .on")
				d.el(t, "card").SetClass("card")
				step("hovered card loses .on")
			}},
		{name: "hover/dependent-gains-class", known: "H11: a layout-changing ancestor-:hover rule that starts to match while its trigger is already hovered is not applied until the next hover boundary (state variants, not live state)",
			html: html, css: `.card:hover .x { padding: 10px; display: block }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "card"), true)
				step("hover the card")
				d.el(t, "t").SetClass("t x")
				step("dependent gains .x under the hovered card")
			}},
		{name: "hover/sibling-dependent-gains-class",
			html: `<div id="s1" class="b">one</div><div id="s2">two</div>`,
			css:  `.b:hover + * { background: #0000ff } .c { padding: 2px } .c:hover { opacity: .5 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "s1"), true)
				step("hover .b")
				d.el(t, "s2").SetClass("c")
				step("following sibling gains .c")
			}},
		{name: "hover/inherited-color-trigger-gains-class",
			known: "H11: when a hovered element starts to match `.a:hover` rules, its dependents' descendants inherit the trigger's variant instead of the dependent's (state variants, not live state)",
			html:  `<section id="s" class="b c"><li id="l" class="b"><div id="d">t</div><li class="a b c">u</li></li></section>`,
			css:   `.a:hover { color: #ff0000 } .a:hover .b { color: #00ff00 } .b:hover + * { background: #0000ff } .c:hover { opacity: .5 } .c { padding: 2px }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				hover(d.el(t, "s"), true)
				step("hover the section")
				d.el(t, "s").SetClass("a b c")
				step("hovered section gains .a")
			}},
		{name: "focus/within-layout", html: html, css: `.card:focus-within .t { padding: 10px; display: block } input:focus { color: #ff0000 }`,
			mutate: func(t *testing.T, d *invDoc, step func(string)) {
				d.el(t, "in").RequestFocus()
				step("focus input")
				d.el(t, "b").RequestFocus()
				step("focus button")
			}},
	})
}

// The restyle counters (RestyleStats) count what a mutation cost and reset.
func TestRestyleStats(t *testing.T) {
	d := newInvDoc(t, invList, `.on { color: #ff0000 }`)
	d.eng.ResetStats()
	if s := d.eng.Stats(); s != (RestyleStats{}) {
		t.Fatalf("after ResetStats: %+v, want zero", s)
	}
	d.el(t, "l2").SetClass("on")
	s := d.eng.Stats()
	if s.Invalidations != 1 || s.ScopedFlushes != 1 || s.Scopes != 1 || s.Restyled != 1 ||
		s.Cascades < 1 || s.Applied < 1 || s.FullRestyles != 0 {
		t.Fatalf("leaf class change: %+v, want 1 invalidation, 1 scoped flush of 1 scope, 1 restyled", s)
	}
	d.eng.ResetStats()
	d.eng.Restyle()
	if s := d.eng.Stats(); s.FullRestyles != 1 || s.Restyled < 5 {
		t.Fatalf("full restyle: %+v, want 1 full pass over ≥ 5 elements", s)
	}
}
