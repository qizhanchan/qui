package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// Turbo inserts its progress bar into <html>, before <body>. A structural
// rule (any :first-child / :last-child / sibling combinator) makes that a
// structural change of <html>: <html>'s children restyle, and below each
// only what its new position can select — not the whole document.
func TestInsertIntoHTMLDoesNotRestyleDocument(t *testing.T) {
	css := longPageCSS + ` li:first-child { color: red } .x + .y { color: blue } body > div:last-child { color: green }`
	const w = 1000
	win := qui.NewTestWindow(qui.Size{W: w, H: 800})
	rd := RenderDoc(longPage(200), css, Options{Window: win, ViewportWidth: w, DocumentRoot: true, ScriptDOM: true})
	win.SetRoot(rd.Root)
	eng := rd.Engine
	html := eng.root
	if html == nil || html.tag != "html" {
		t.Fatalf("engine root %v, want <html>", html)
	}
	var body *El
	for _, k := range html.elementKids {
		if e, ok := k.(*El); ok && e.tag == "body" {
			body = e
		}
	}
	if body == nil {
		t.Fatal("no body")
	}
	eng.FlushPendingStyles()
	before := eng.Stats()
	bar := newEl("div", eng)
	bar.SetAttr("class", "turbo-progress-bar")
	html.InsertElementChild(bar, body)
	eng.FlushPendingStyles()
	d := eng.Stats().Sub(before)
	t.Logf("restyled %d, cascades %d", d.Restyled, d.Cascades)
	if d.Restyled > 20 {
		t.Fatalf("inserting a div into <html> restyled %d elements, want a handful", d.Restyled)
	}
}

func structFixture(t *testing.T, markup, css string) (*StyleEngine, map[string]*El) {
	t.Helper()
	win := qui.NewTestWindow(qui.Size{W: 600, H: 400})
	rd := RenderDoc(markup, css, Options{Window: win, ViewportWidth: 600, DocumentRoot: true, ScriptDOM: true})
	win.SetRoot(rd.Root)
	byID := map[string]*El{}
	for id, w := range rd.ByID {
		if e, ok := w.(*El); ok {
			byID[id] = e
		}
	}
	rd.Engine.FlushPendingStyles()
	return rd.Engine, byID
}

func isRed(e *El) bool { return e.lastCS != nil && e.lastCS.Color.R > 0.9 && e.lastCS.Color.G < 0.1 }

// A sibling chain with a universal step (`.trigger ~ * .d`): removing the
// chain's start must restyle what it matched, though the start is gone
// from the list the requirement is checked against.
func TestStructStarSiblingChainRemoveAndInsert(t *testing.T) {
	eng, el := structFixture(t, `<!doctype html><html><body><div id="p"><i id="t" class="trigger"></i><div id="w"><span id="d" class="d">x</span></div></div></body></html>`,
		`.trigger ~ * .d { color: #ff0000 }`)
	if !isRed(el["d"]) {
		t.Fatal("initially .d must match .trigger ~ * .d")
	}
	el["p"].RemoveElementChild(el["t"])
	eng.FlushPendingStyles()
	if isRed(el["d"]) {
		t.Fatal(".d still red after its .trigger sibling was removed")
	}
	el["p"].InsertElementChild(el["t"], el["w"])
	eng.FlushPendingStyles()
	if !isRed(el["d"]) {
		t.Fatal(".d not red after .trigger was inserted back")
	}
}

// A position read inside :has(): the anchor is the list's parent.
func TestStructStarHasAnchor(t *testing.T) {
	eng, el := structFixture(t, `<!doctype html><html><body><div id="g" class="g"><div id="first"></div><span><a id="a">x</a></span></div></body></html>`,
		`.g:has(div:first-child) a { color: #ff0000 }`)
	if !isRed(el["a"]) {
		t.Fatal("initially a must match .g:has(div:first-child) a")
	}
	p := eng.NewEl("p")
	el["g"].InsertElementChild(p, el["first"])
	eng.FlushPendingStyles()
	if isRed(el["a"]) {
		t.Fatal("a still red after the div stopped being :first-child")
	}
	el["g"].RemoveElementChild(p)
	eng.FlushPendingStyles()
	if !isRed(el["a"]) {
		t.Fatal("a not red after the div is :first-child again")
	}
}
