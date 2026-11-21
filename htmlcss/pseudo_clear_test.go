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
