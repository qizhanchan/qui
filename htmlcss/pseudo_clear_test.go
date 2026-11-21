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
