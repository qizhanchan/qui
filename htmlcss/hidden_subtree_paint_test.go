package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// A visibility: hidden element with nothing visible below it paints
// nothing — no layer for its opacity, no mask — while one with a
// descendant that declares visibility: visible still paints that
// descendant, through however many hidden levels.
func TestHiddenSubtreePaintsNothing(t *testing.T) {
	const doc = `<!doctype html><html><head><style>
body { margin: 0; background: #fff }
.h { visibility: hidden; width: 200px; height: 40px; opacity: .5;
  -webkit-mask-image: linear-gradient(90deg, transparent, #000); mask-image: linear-gradient(90deg, transparent, #000) }
.v { visibility: visible; width: 30px; height: 30px; background: #f00 }
</style></head><body>
<div class=h id=gone><div><span>hidden text</span></div></div>
<div class=h id=part style="opacity:1; -webkit-mask-image:none; mask-image:none"><div><div class=v id=v></div></div></div>
</body></html>`
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	rd := RenderDoc(doc, "", Options{ViewportWidth: 300, ViewportHeight: 200, DocumentRoot: true})
	rd.Root.Layout(qui.Rect{W: 300, H: 200})
	gone, part := rd.ByID["gone"].(*El), rd.ByID["part"].(*El)
	if gone.hasVisibleDescendant() {
		t.Fatal("a hidden subtree with no visible descendant reports one")
	}
	if !part.hasVisibleDescendant() {
		t.Fatal("a visible descendant two hidden levels down was not found")
	}
	rc := &qui.RecordingCanvas{}
	gone.Draw(rc)
	if n := len(rc.Layers) + len(rc.Fills) + len(rc.Texts) + len(rc.Paths); n != 0 {
		t.Fatalf("a hidden subtree painted: %d layers, %d fills, %d texts, %d paths", len(rc.Layers), len(rc.Fills), len(rc.Texts), len(rc.Paths))
	}
	rc = &qui.RecordingCanvas{}
	part.Draw(rc)
	if len(rc.Fills) == 0 {
		t.Fatal("the visible descendant of a hidden element was not painted")
	}
}
