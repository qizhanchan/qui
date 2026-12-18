package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// CSS 2.1 Appendix E: in-flow block backgrounds paint before any inline
// content of the stacking context, so a later block pulled up over an
// earlier block's text (negative margin) paints its background UNDER
// that text (Chrome; tree-order painting would cover it).
func TestPaintPhasesBlockBackgroundUnderEarlierText(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><body style="margin:0">
<div style="height:40px;font:40px/40px sans-serif;color:#f00">&#x2588;&#x2588;&#x2588;</div>
<div id=late style="height:40px;margin-top:-40px;background:#00f"></div>
</body></html>`)
	c := pixelAt(t, res.Root, 10, 20)
	if c.R < 200 || c.B > 80 {
		t.Fatalf("pixel over the first block's text = %v, want the red text over the later blue background", c)
	}
	// Hit testing follows paint order: the text on top takes the pointer.
	if hit := res.Root.HitTest(qui.Point{X: 10, Y: 20}); hit == res.ByID["late"] {
		t.Fatal("the later block's background took a click on the earlier block's text")
	}
}
