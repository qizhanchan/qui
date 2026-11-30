package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// An absolute box earlier in the document paints under a later sibling's
// positioned descendant of the same z-index (CSS 2.1 Appendix E: tree
// order), however the children were arranged into lines. Two cases broke
// it: Vue's `<!---->` placeholders between blocks made the whitespace
// between them a word space and regrouped the children into runs
// (Bilibili's player placeholder then covered its video), and genuine runs
// moved the out-of-flow child behind the blocks after it.
func TestStackOrderSurvivesInlineRuns(t *testing.T) {
	for name, middle := range map[string]string{
		"comments": `<div><div id=v style="position:relative;width:300px;height:150px"></div></div> <!----> <!----> <!----> <!---->`,
		"text run": `Hello <div><div id=v style="position:relative;width:300px;height:150px"></div></div> world`,
	} {
		t.Run(name, func(t *testing.T) {
			html := `<!DOCTYPE html><html><body style="margin:0"><div id=wrap style="position:relative">
 <div id=ph style="position:absolute;left:0;top:0;width:300px;height:150px;background:#000"></div>
 ` + middle + `
</div></body></html>`
			win := qui.NewTestWindow(qui.Size{W: 800, H: 600})
			res := RenderDoc(html, "", Options{Window: win, ViewportWidth: 800, DocumentRoot: true, ScriptDOM: true, Web: true})
			root := res.Root.(*El)
			win.SetRoot(root)
			win.LayoutForTest()
			v := root.findByID("v")
			if v == nil {
				t.Fatal("no #v")
			}
			b := v.Bounds()
			hit, _ := win.WidgetAt(qui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}).(*El)
			if hit == nil {
				t.Fatal("hit nothing")
			}
			if id, _ := hit.Attr("id"); id != "v" {
				t.Fatalf("hit #%s at #v's center, want #v (painted over the earlier absolute #ph)", id)
			}
		})
	}
}

// A positioned box with a higher z-index is hit over a later positioned
// sibling with z-index auto (CSS 2.1 Appendix E): a transparent checkbox
// laid over its label (`opacity: 0; z-index: 2`) takes the click, as in
// Chrome — whatever the control and its opacity.
func TestZIndexOrdersHitsOfPositionedSiblings(t *testing.T) {
	for name, ctl := range map[string]string{
		"checkbox":     `<input type=checkbox id=v checked>`,
		"div":          `<div id=v></div>`,
		"opaque input": `<input type=checkbox id=v style="opacity:1">`,
	} {
		t.Run(name, func(t *testing.T) {
			html := `<!DOCTYPE html><html><head><style>
.sw { position: absolute; left: 100px; top: 100px; width: 24px; height: 24px }
#v { position: absolute; left: 0; top: 0; width: 100%; height: 100%; margin: 0; opacity: 0; z-index: 2 }
label { position: absolute; left: 0; top: 0; width: 100%; height: 100%; background: red }
</style></head><body style="margin:0"><div class=sw>` + ctl + `<label for=v id=l></label></div></body></html>`
			win := qui.NewTestWindow(qui.Size{W: 800, H: 600})
			res := RenderDoc(html, "", Options{Window: win, ViewportWidth: 800, DocumentRoot: true, ScriptDOM: true, Web: true})
			root := res.Root.(*El)
			win.SetRoot(root)
			win.LayoutForTest()
			w := win.WidgetAt(qui.Point{X: 112, Y: 112})
			var hit *El
			for ; w != nil && hit == nil; w = w.Parent() {
				hit, _ = w.(*El)
			}
			if hit == nil {
				t.Fatal("hit nothing")
			}
			if id, _ := hit.Attr("id"); id != "v" {
				t.Fatalf("hit <%s id=%s>, want #v (z-index 2 over the label)", hit.Tag(), id)
			}
		})
	}
}
