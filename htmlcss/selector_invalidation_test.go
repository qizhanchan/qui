package htmlcss

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
)

// Invalidation invariant: after any mutation, the incremental (scoped)
// restyle must leave every element with the style a full Restyle computes
// from scratch. The cases are ported from WPT
// css/selectors/invalidation/has-*.html; each step also asserts the WPT's
// expected value.

type invHarness struct {
	t   *testing.T
	rd  RenderResult
	eng *StyleEngine
}

func newInvHarness(t *testing.T, body, css string) *invHarness {
	t.Helper()
	win := qui.NewTestWindow(qui.Size{W: 800, H: 600})
	rd := RenderDoc("<!doctype html><html><body>"+body+"</body></html>", css,
		Options{Window: win, ViewportWidth: 800, DocumentRoot: true, ScriptDOM: true})
	win.SetRoot(rd.Root)
	return &invHarness{t: t, rd: rd, eng: rd.Engine}
}

func (h *invHarness) el(id string) *El {
	h.t.Helper()
	e, _ := h.rd.ByID[id].(*El)
	if e == nil {
		h.t.Fatalf("no element #%s", id)
	}
	return e
}

func (h *invHarness) newDiv(id, class string) *El {
	e := h.eng.NewEl("div")
	if id != "" {
		e.SetElementID(id)
	}
	if class != "" {
		e.SetClass(class)
	}
	return e
}

// styleSnapshot records, for every element under the root, the properties
// the ported tests observe.
func (h *invHarness) styleSnapshot() map[*El]string {
	out := map[*El]string{}
	root, _ := h.rd.Root.(*El)
	var walk func(e *El)
	walk = func(e *El) {
		if e == nil || e.isTextSeg() || e.IsComment() {
			return
		}
		cs := e.ComputedStyle()
		out[e] = cs.Property("color") + "|" + cs.Property("background-color")
		for _, k := range e.Kids() {
			if ke, ok := k.(*El); ok {
				walk(ke)
			}
		}
	}
	walk(root)
	return out
}

func elName(e *El) string {
	if id, ok := e.readAttr("id"); ok && id != "" {
		return "#" + id
	}
	return fmt.Sprintf("<%s %p>", e.tag, e)
}

// settle flushes the pending incremental restyle, then checks it against a
// full Restyle element by element.
func (h *invHarness) settle(step string) {
	h.t.Helper()
	h.eng.FlushPendingStyles()
	inc := h.styleSnapshot()
	h.eng.Restyle()
	full := h.styleSnapshot()
	var diffs []string
	for e, want := range full {
		if got := inc[e]; got != want {
			diffs = append(diffs, fmt.Sprintf("%s: incremental %q, full %q", elName(e), got, want))
		}
	}
	if len(diffs) > 0 {
		h.t.Errorf("%s: incremental restyle differs from full Restyle:\n  %s", step, strings.Join(diffs, "\n  "))
	}
}

// expect settles, then asserts the property of e (after the full Restyle,
// which the comparison already tied to the incremental result).
func (h *invHarness) expect(step string, e *El, prop, want string) {
	h.t.Helper()
	h.settle(step)
	if got := e.ComputedStyle().Property(prop); got != want {
		h.t.Errorf("%s: %s %s = %q, want %q", step, elName(e), prop, got, want)
	}
}

// DOM-shaped mutations over SetElementChildren.

func indexOfKid(p *El, e *El) int {
	for i, k := range p.elementKids {
		if k == qui.Widget(e) {
			return i
		}
	}
	return -1
}

func insertAt(p *El, i int, e *El) {
	kids := append([]qui.Widget(nil), p.elementKids...)
	kids = append(kids[:i], append([]qui.Widget{e}, kids[i:]...)...)
	p.SetElementChildren(kids)
}

func before(ref, e *El)        { insertAt(ref.elParent, indexOfKid(ref.elParent, ref), e) }
func after(ref, e *El)         { insertAt(ref.elParent, indexOfKid(ref.elParent, ref)+1, e) }
func appendChild(p *El, e *El) { insertAt(p, len(p.elementKids), e) }

func removeEl(e *El) {
	p := e.elParent
	if p == nil {
		return
	}
	i := indexOfKid(p, e)
	kids := append([]qui.Widget(nil), p.elementKids[:i]...)
	kids = append(kids, p.elementKids[i+1:]...)
	p.SetElementChildren(kids)
	e.elParent = nil
	e.node.Parent = nil
}

func addClass(e *El, c string) {
	cur, _ := e.readAttr("class")
	for _, f := range strings.Fields(cur) {
		if f == c {
			return
		}
	}
	e.SetClass(strings.TrimSpace(cur + " " + c))
}

func removeClass(e *El, c string) {
	cur, _ := e.readAttr("class")
	var keep []string
	for _, f := range strings.Fields(cur) {
		if f != c {
			keep = append(keep, f)
		}
	}
	e.SetClass(strings.Join(keep, " "))
}

// WPT has-with-not.html
func TestInvalidationHasWithNot(t *testing.T) {
	const css = `div, main { color: grey }
#subject:has(:not(.test)) { color: green }
#subject:has(.test :not(.test)) { color: red }`
	const body = `<main id=main><div id=subject><div id=subject_child class=test><div id=subject_descendant class=test></div></div></div></main>`
	h := newInvHarness(t, body, css)
	subject := h.el("subject")
	h.expect("initial", subject, "color", "grey")
	classChange := func(id, want string) {
		e := h.el(id)
		removeClass(e, "test")
		h.expect("remove .test from "+id, subject, "color", want)
		addClass(e, "test")
		h.expect("add .test to "+id, subject, "color", "grey")
	}
	classChange("subject_child", "green")
	classChange("subject_descendant", "red")
	insert := func(name string, ref *El, place func(ref, e *El), tree bool, want string) {
		e := h.newDiv("", "")
		if tree {
			appendChild(e, h.newDiv("", ""))
		}
		place(ref, e)
		h.expect("insert "+name, subject, "color", want)
		removeEl(e)
		h.expect("remove "+name, subject, "color", "grey")
	}
	child, desc := h.el("subject_child"), h.el("subject_descendant")
	insert("div before subject_child", child, before, false, "green")
	insert("div before subject_descendant", desc, before, false, "red")
	insert("div after subject_child", child, after, false, "green")
	insert("div after subject_descendant", desc, after, false, "red")
	insert("tree before subject_child", child, before, true, "green")
	insert("tree before subject_descendant", desc, before, true, "red")
	insert("tree after subject_child", child, after, true, "green")
	insert("tree after subject_descendant", desc, after, true, "red")
}

// WPT has-in-adjacent-position.html
func TestInvalidationHasInAdjacentPosition(t *testing.T) {
	const css = `div, main { color: grey }
div:has(.test) + #subject { color: red }
div:has([test_attr]) + #subject { color: orangered }
div:has(> .test) + #subject { color: green }
div:has(> [test_attr]) + #subject { color: lightgreen }
div:has(~ .test) + #subject { color: yellow }
div:has(~ [test_attr]) + #subject { color: ivory }
div:has(+ .test) + #subject { color: blue }
div:has(+ [test_attr]) + #subject { color: skyblue }
div:has(~ div .test) + #subject { color: purple }
div:has(~ div [test_attr]) + #subject { color: violet }
div:has(+ div .test) + #subject { color: pink }
div:has(+ div [test_attr]) + #subject { color: lightpink }`
	const body = `<main id=main>
<div id=previous_sibling><div id=previous_sibling_child><div id=previous_sibling_descendant></div></div></div>
<div id=subject></div>
<div id=next_sibling><div id=next_sibling_child><div id=next_sibling_descendant></div></div></div>
</main>`
	attrColor := map[string]string{"grey": "grey", "red": "orangered", "green": "lightgreen", "blue": "skyblue",
		"yellow": "ivory", "purple": "violet", "pink": "lightpink"}
	h := newInvHarness(t, body, css)
	subject := h.el("subject")
	h.expect("initial", subject, "color", "grey")

	classChange := func(id, want string) {
		e := h.el(id)
		addClass(e, "test")
		h.expect("add .test to "+id, subject, "color", want)
		removeClass(e, "test")
		h.expect("remove .test from "+id, subject, "color", "grey")
	}
	// target is the element whose class toggles (the inserted one, or its
	// child for a tree); e is what gets inserted.
	insertion := func(label string, place func(ref, e *El), ref *El, tree bool, want string) {
		e := h.newDiv("", "")
		target := e
		if tree {
			target = h.newDiv("", "")
			appendChild(e, target)
		}
		name := label + " " + elName(ref)
		addClass(target, "test")
		place(ref, e)
		h.expect("insert .test "+name, subject, "color", want)
		removeClass(target, "test")
		h.expect("remove class of inserted "+name, subject, "color", "grey")
		addClass(target, "test")
		h.expect("re-add class of inserted "+name, subject, "color", want)
		removeEl(e)
		h.expect("remove inserted .test "+name, subject, "color", "grey")
		removeClass(target, "test")
		place(ref, e)
		h.expect("insert plain "+name, subject, "color", "grey")
		addClass(target, "test")
		h.expect("add class to reinserted "+name, subject, "color", want)
		removeClass(target, "test")
		h.expect("remove class from reinserted "+name, subject, "color", "grey")
		removeEl(e)
		h.expect("remove plain "+name, subject, "color", "grey")
		target.SetAttr("test_attr", "")
		place(ref, e)
		h.expect("insert [test_attr] "+name, subject, "color", attrColor[want])
		removeEl(e)
		h.expect("remove [test_attr] "+name, subject, "color", "grey")
	}
	for _, c := range [][2]string{{"previous_sibling", "grey"}, {"previous_sibling_child", "green"},
		{"previous_sibling_descendant", "red"}, {"subject", "blue"}, {"next_sibling", "yellow"},
		{"next_sibling_child", "purple"}, {"next_sibling_descendant", "purple"}} {
		classChange(c[0], c[1])
	}
	type ins struct {
		id   string
		want string
	}
	run := func(label string, place func(ref, e *El), tree bool, cases []ins) {
		for _, c := range cases {
			insertion(label, place, h.el(c.id), tree, c.want)
		}
	}
	run("element before", before, false, []ins{{"previous_sibling", "grey"}, {"previous_sibling_child", "green"},
		{"previous_sibling_descendant", "red"}, {"subject", "grey"}, {"next_sibling", "yellow"},
		{"next_sibling_child", "purple"}, {"next_sibling_descendant", "purple"}})
	run("element after", after, false, []ins{{"previous_sibling", "grey"}, {"previous_sibling_child", "green"},
		{"previous_sibling_descendant", "red"}, {"subject", "yellow"}, {"next_sibling", "yellow"},
		{"next_sibling_child", "purple"}, {"next_sibling_descendant", "purple"}})
	run("tree before", before, true, []ins{{"previous_sibling", "grey"}, {"previous_sibling_child", "red"},
		{"previous_sibling_descendant", "red"}, {"subject", "green"}, {"next_sibling", "purple"},
		{"next_sibling_child", "purple"}, {"next_sibling_descendant", "purple"}})
	run("tree after", after, true, []ins{{"previous_sibling", "green"}, {"previous_sibling_child", "red"},
		{"previous_sibling_descendant", "red"}, {"subject", "purple"}, {"next_sibling", "purple"},
		{"next_sibling_child", "purple"}, {"next_sibling_descendant", "purple"}})
}

// WPT has-with-nth-child.html
func TestInvalidationHasWithNthChild(t *testing.T) {
	const css = `#test-container > div { background-color: green; }
#target1:has(.item:nth-child(3)) { background-color: red; }
#target2:has(.item:nth-last-child(3)) { background-color: red; }
#target3:has(.item:nth-child(3) > .child) { background-color: red; }
#target4:has(.item:nth-last-child(3) > .child) { background-color: red; }`
	const body = `<div id="test-container">
<div id="target1"><div class="item" id="item1">x</div><div class="item"></div><div class="item">y</div></div>
<div id="target2"><div class="item">y</div><div class="item"></div><div class="item" id="item2">x</div></div>
<div id="target3"><div class="item" id="item3">x</div><div class="item"></div><div class="item"><span class="child">y</span></div></div>
<div id="target4"><div class="item"><span class="child">y</span></div><div class="item"></div><div class="item" id="item4">x</div></div>
</div>`
	h := newInvHarness(t, body, css)
	for i := 1; i <= 4; i++ {
		h.expect("initially red", h.el(fmt.Sprintf("target%d", i)), "background-color", "red")
	}
	for i := 1; i <= 4; i++ {
		removeEl(h.el(fmt.Sprintf("item%d", i)))
		h.expect(fmt.Sprintf("remove item%d", i), h.el(fmt.Sprintf("target%d", i)), "background-color", "green")
	}
}

// WPT has-sibling-insertion-removal.html
func TestInvalidationHasSiblingInsertionRemoval(t *testing.T) {
	const css = `div, main { color: grey }
#subject1:has(+ #sibling1_1 + #sibling1_2) { color: red }
#subject2:has(+ #sibling2_2) { color: green }
#subject3:has(+ #sibling3_1 + #sibling3_2 > #siblingchild3_2_1) { color: blue }
#subject4:has(+ #sibling4_2 > #siblingchild4_2_1) { color: yellow }
#subject5:has(+ #sibling5_1 + #sibling5_2) { color: red }
#subject6:has(+ #sibling6_2) { color: green }
#subject7:has(+ #sibling7_1 + #sibling7_2 > #siblingchild7_2_1) { color: blue }
#subject8:has(+ #sibling8_2 > #siblingchild8_2_1) { color: yellow }
#subject9:has(+ #sibling9_1 + #sibling9_2 ~ #sibling9_3) { color: red }
#subject10:has(+ #sibling10_2 ~ #sibling10_3) { color: green }
#subject11:has(+ #sibling11_1 + #sibling11_2 ~ #sibling11_3 > #siblingchild11_3_1) { color: blue }
#subject12:has(+ #sibling12_2 ~ #sibling12_3 > #siblingchild12_3_1) { color: yellow }
.sibling13:has(~ .sibling13) { color: green }
#subject14:has(~ #sibling14_1 ~ #sibling14_2 ~ #sibling14_3) { color: green }`
	const body = `<main id="main">
<div id="parent1"><div id="subject1"></div><div id="sibling1_2"></div><div id="sibling1_3"></div></div>
<div id="parent2"><div id="subject2"></div><div id="sibling2_1"></div><div id="sibling2_2"></div><div id="sibling2_3"></div></div>
<div id="parent3"><div id="subject3"></div><div id="sibling3_2"><div id="siblingchild3_2_1"></div></div><div id="sibling3_3"></div></div>
<div id="parent4"><div id="subject4"></div><div id="sibling4_1"></div><div id="sibling4_2"><div id="siblingchild4_2_1"></div></div><div id="sibling4_3"></div></div>
<div id="parent5"><div id="subject5"></div><div id="sibling5_1"></div><div id="sibling5_2"></div><div id="sibling5_3"></div></div>
<div id="parent6"><div id="subject6"></div><div id="sibling6_2"></div><div id="sibling6_3"></div></div>
<div id="parent7"><div id="subject7"></div><div id="sibling7_1"></div><div id="sibling7_2"><div id="siblingchild7_2_1"></div></div><div id="sibling7_3"></div></div>
<div id="parent8"><div id="subject8"></div><div id="sibling8_2"><div id="siblingchild8_2_1"></div></div><div id="sibling8_3"></div></div>
<div id="parent9"><div id="subject9"></div><div id="sibling9_2"></div><div id="sibling9_3"></div><div id="sibling9_4"></div></div>
<div id="parent10"><div id="subject10"></div><div id="sibling10_1"></div><div id="sibling10_2"></div><div id="sibling10_3"></div><div id="sibling10_4"></div></div>
<div id="parent11"><div id="subject11"></div><div id="sibling11_2"></div><div id="sibling11_3"><div id="siblingchild11_3_1"></div></div><div id="sibling11_4"></div></div>
<div id="parent12"><div id="subject12"></div><div id="sibling12_1"></div><div id="sibling12_2"></div><div id="sibling12_3"><div id="siblingchild12_3_1"></div></div><div id="sibling12_4"></div></div>
<div id="parent13"><div class="sibling13"></div><div id="subject13" class="sibling13"></div></div>
<div id="parent14"><div id="subject14"></div><div id="sibling14_1"></div><div id="sibling14_2"></div><div id="sibling14_3"></div></div>
</main>`
	h := newInvHarness(t, body, css)
	insertBefore := func(n int, ref, id string) {
		before(h.el(ref), h.newDiv(id, ""))
	}
	type step struct {
		n             int
		initial, want string
		mutate        func()
	}
	steps := []step{
		{1, "grey", "red", func() { insertBefore(1, "sibling1_2", "sibling1_1") }},
		{2, "grey", "green", func() { removeEl(h.el("sibling2_1")) }},
		{3, "grey", "blue", func() { insertBefore(3, "sibling3_2", "sibling3_1") }},
		{4, "grey", "yellow", func() { removeEl(h.el("sibling4_1")) }},
		{5, "red", "grey", func() { removeEl(h.el("sibling5_1")) }},
		{6, "green", "grey", func() { insertBefore(6, "sibling6_2", "sibling6_1") }},
		{7, "blue", "grey", func() { removeEl(h.el("sibling7_1")) }},
		{8, "yellow", "grey", func() { insertBefore(8, "sibling8_2", "sibling8_1") }},
		{9, "grey", "red", func() { insertBefore(9, "sibling9_2", "sibling9_1") }},
		{10, "grey", "green", func() { removeEl(h.el("sibling10_1")) }},
		{11, "grey", "blue", func() { insertBefore(11, "sibling11_2", "sibling11_1") }},
		{12, "grey", "yellow", func() { removeEl(h.el("sibling12_1")) }},
		{13, "grey", "green", func() { appendChild(h.el("parent13"), h.newDiv("", "sibling13")) }},
		{14, "green", "grey", func() { removeEl(h.el("sibling14_2")) }},
	}
	for _, s := range steps {
		subject := h.el(fmt.Sprintf("subject%d", s.n))
		h.expect(fmt.Sprintf("subject%d initial", s.n), subject, "color", s.initial)
		s.mutate()
		h.expect(fmt.Sprintf("subject%d after mutation", s.n), subject, "color", s.want)
	}
}

// H01: structural pseudos the dependency tables used to miss (*-of-type),
// and sibling combinators nested in logical-combinator arguments.
func TestInvalidationStructuralAndNestedSiblings(t *testing.T) {
	cases := []struct {
		name, css, body string
		mutate          func(h *invHarness)
		target          string
		want            string
	}{
		{"first-of-type insert", `p { color: grey } p:first-of-type { color: green }`,
			`<div id=box><p id=a>a</p><p id=b>b</p></div>`,
			func(h *invHarness) { before(h.el("a"), h.eng.NewEl("p")) }, "a", "grey"},
		{"last-of-type remove", `p { color: grey } p:last-of-type { color: green }`,
			`<div id=box><p id=a>a</p><p id=b>b</p></div>`,
			func(h *invHarness) { removeEl(h.el("b")) }, "a", "green"},
		{"only-of-type insert", `p { color: grey } p:only-of-type { color: green }`,
			`<div id=box><p id=a>a</p><span></span></div>`,
			func(h *invHarness) { appendChild(h.el("box"), h.eng.NewEl("p")) }, "a", "grey"},
		{"nth-last-of-type insert", `p { color: grey } p:nth-last-of-type(2) { color: green }`,
			`<div id=box><p id=a>a</p><p id=b>b</p></div>`,
			func(h *invHarness) { appendChild(h.el("box"), h.eng.NewEl("p")) }, "a", "grey"},
		{":is(.a ~ .b) class toggle", `div { color: grey } :is(.a ~ .b) { color: green }`,
			`<div id=box><div id=x></div><div id=y class=b></div></div>`,
			func(h *invHarness) { h.el("x").SetClass("a") }, "y", "green"},
		{":where(.a + .b) class toggle", `div { color: grey } div:where(.a + .b) { color: green }`,
			`<div id=box><div id=x></div><div id=y class=b></div></div>`,
			func(h *invHarness) { h.el("x").SetClass("a") }, "y", "green"},
		{":not(.a + *) class toggle", `div { color: grey } .b:not(.a + *) { color: green }`,
			`<div id=box><div id=x></div><div id=y class=b></div></div>`,
			func(h *invHarness) { h.el("x").SetClass("a") }, "y", "grey"},
		{":is(:first-of-type) insert", `p { color: grey } :is(p:first-of-type) { color: green }`,
			`<div id=box><p id=a>a</p></div>`,
			func(h *invHarness) { before(h.el("a"), h.eng.NewEl("p")) }, "a", "grey"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newInvHarness(t, c.body, c.css)
			h.settle("initial")
			c.mutate(h)
			h.expect(c.name, h.el(c.target), "color", c.want)
		})
	}
}
