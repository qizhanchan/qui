package htmlcss

import (
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
)

// A sheet with a [style] selector somewhere does not make every inline
// style write restyle the parent's subtree: the write is a known change
// of one attribute, so the element is restyled, what the [style] rules
// can reach is re-matched, and the rest keeps its style. (A video
// player's sheet has such a rule; setting the mask over its comments
// every frame restyled every comment.)
func TestStyleAttrWriteWithStyleSelectorRestylesLittle(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
[style*="display: none"] + .after { color: rgb(255, 0, 0) }
.host [style*="outline"] .deep { color: rgb(0, 0, 255) }
.c { color: rgb(1, 2, 3) }
</style></head><body style="margin:0">
<div class=host id=host>
  <div id=m><div class=row id=row><span class=c><b class=deep id=deep>x</b></span>`+strings.Repeat(`<span class=c><b>x</b></span>`, 40)+`</div></div>
  <p class=after id=after>after</p>
</div>
</body></html>`)
	eng := res.Engine
	m, after := res.ByID["m"].(*El), res.ByID["after"].(*El)
	deep := res.ByID["deep"].(*El)
	eng.FlushPendingStyles()

	before := eng.styled
	m.SetAttr("style", "opacity: 0.5")
	eng.FlushPendingStyles()
	if n := eng.styled - before; n > 10 {
		t.Errorf("an inline style write restyled %d elements, want the element and little else (not its 80 descendants)", n)
	}
	if got := m.lastCS.Opacity; got != 0.5 {
		t.Errorf("the element's own style: opacity = %v, want 0.5", got)
	}

	// The [style] rules still apply as the attribute changes.
	m.SetAttr("style", "display: none")
	eng.FlushPendingStyles()
	if c := after.lastCS.Color; c != (qui.Color{R: 1, A: 1}) {
		t.Errorf("sibling after [style*=display: none] = %v, want red", c)
	}
	m.SetAttr("style", "outline: 1px solid")
	eng.FlushPendingStyles()
	if c := after.lastCS.Color; c == (qui.Color{R: 1, A: 1}) {
		t.Errorf("sibling stayed red after the attribute stopped matching")
	}
	if c := deep.lastCS.Color; c != (qui.Color{B: 1, A: 1}) {
		t.Errorf("descendant under [style*=outline] = %v, want blue", c)
	}
	m.SetAttr("style", "")
	eng.FlushPendingStyles()
	if c := deep.lastCS.Color; c == (qui.Color{B: 1, A: 1}) {
		t.Errorf("descendant stayed blue after the attribute stopped matching")
	}
}
