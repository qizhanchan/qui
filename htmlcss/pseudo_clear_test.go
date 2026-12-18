package htmlcss

import "testing"

// A block ::before that clears (the `.menu::before { content: ""; clear:
// both; display: block }` clearfix) is in the flow even when every other
// child is block-level, and the whitespace between blocks adds nothing.
func TestBlockPseudoBeforeClearsFloats(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><style>
body { margin: 0 }
.logo { float: left; width: 50px; height: 100px }
.menu::before { content: ""; clear: both; display: block }
</style><div class="logo"></div>
<div class="menu">
  <ul id="u" style="margin: 0; height: 10px"></ul>
</div>`, "", false)
	for _, e := range g.all() {
		if e.attrs["id"] == "u" {
			if y := e.Bounds().Y; y != 100 {
				t.Fatalf("menu list y = %v, want 100 (below the cleared float)", y)
			}
			return
		}
	}
	t.Fatal("ul not found")
}

// Percentage margins (and calc() mixing them) resolve against the
// containing block's width at layout: the full-bleed idiom
// `width: 100vw; margin-inline: calc(50% - 50vw)` lines up with the
// viewport.
func TestPercentMarginsResolveAtLayout(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><style>
body { margin: 0 }
#w { width: 400px; margin-left: 100px }
#b { width: 200px; margin-left: calc(50% - 100px); height: 10px }
#p { margin: 0 10%; height: 10px }
#r { padding-top: 25%; height: 0 }
</style><div id="w"><div id="b"></div><div id="p"></div><div id="r"></div></div>`, "", false)
	for _, e := range g.all() {
		switch e.attrs["id"] {
		case "b":
			if x := e.Bounds().X; x != 200 {
				t.Errorf("#b x = %v, want 200 (100 + 50%% of 400 - 100)", x)
			}
		case "p":
			if r := e.Bounds(); r.X != 140 || r.W != 320 {
				t.Errorf("#p = %v, want x 140 width 320", r)
			}
		case "r":
			if h := e.Bounds().H; h != 100 {
				t.Errorf("#r height = %v, want 100 (padding-top 25%% of 400)", h)
			}
		}
	}
}

// A line holding only an inline element whose content is out of flow is
// a phantom line (CSS 2.1 §9.4.2), and the absolutely positioned box
// still renders against its containing block.
func TestOutOfFlowInsideInlineMakesNoLine(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><style>body { margin: 0 }</style>
<div id="c" style="position: relative"><div style="height: 50px"></div><span><div id="a" style="position: absolute; top: 0; right: 0; width: 60px; height: 100%"></div></span></div>`, "", false)
	var c, a *El
	for _, e := range g.all() {
		switch e.attrs["id"] {
		case "c":
			c = e
		case "a":
			a = e
		}
	}
	if c == nil || a == nil {
		t.Fatal("elements not found")
	}
	if h := c.Bounds().H; h != 50 {
		t.Errorf("container height = %v, want 50 (no line for the span)", h)
	}
	if r := a.Bounds(); r.W != 60 || r.H != 50 {
		t.Errorf("abspos box = %v, want 60x50 at the right", r)
	}
}

// calc() mixing a percentage in max-width keeps its percentage, and an
// inline image resolves it against its containing block, not the room on
// its line: `max-width: calc(100% - 8px)` leaves a 250px image alone in a
// wide block.
func TestReplacedCalcPercentMaxWidth(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><style>body { margin: 0 }</style>
<div><img id=i width=250 height=150 style="width: 250px; height: auto; max-width: calc(100% - 8px)"></div>
<div style="width: 200px"><img id=j width=250 height=150 style="width: 250px; height: auto; max-width: calc(100% - 8px)"></div>`, "", false)
	for _, e := range g.all() {
		switch e.attrs["id"] {
		case "i":
			if r := e.Bounds(); r.W != 250 || r.H != 150 {
				t.Errorf("#i = %vx%v, want 250x150", r.W, r.H)
			}
		case "j":
			if r := e.Bounds(); r.W != 192 {
				t.Errorf("#j width = %v, want 192 (200 - 8)", r.W)
			}
		}
	}
}

// The root's percentage height refers to the initial containing block
// (CSS 2.1 §10.5), so `html, body { height: 100% }` is viewport-tall even
// when the content is longer.
func TestRootPercentHeightIsViewport(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><style>html, body { height: 100%; margin: 0 } #t { height: 3000px }</style><div id=t></div>`, "", false)
	if h := g.root.Bounds().H; h != wptViewport.H {
		t.Errorf("html height = %v, want the viewport's %v", h, wptViewport.H)
	}
	if g.body == nil || g.body.Bounds().H != wptViewport.H {
		t.Errorf("body height = %v, want %v", g.body.Bounds().H, wptViewport.H)
	}
}

// A table caption is a block container: its text flows as an inline run
// and wraps around a float (a floated ::before icon) instead of being a
// single label beside it.
func TestTableCaptionTextFlowsAroundFloat(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><style>body { margin: 0 }
figure { display: table; margin: 0; width: 100px }
figcaption { display: table-caption; font: 10px/10px monospace }
figcaption::before { content: ""; float: right; width: 40px; height: 5px }
</style><figure><figcaption id=c>aaaa bbbb cccc</figcaption></figure>`, "", false)
	for _, e := range g.all() {
		if e.attrs["id"] == "c" {
			if h := e.Bounds().H; h < 20 {
				t.Errorf("caption height = %v, want its text wrapped beside the float", h)
			}
			return
		}
	}
	t.Fatal("caption not found")
}
