package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// TestFragmentTree (RFC 0006 P4.0a): block boxes become box fragments,
// an inline element its box on each line; offsetParent and offset
// rects read the tree.
func TestFragmentTree(t *testing.T) {
	res := RenderDoc(`<body><div id=rel><p id=p>aaaa <span id=s>bbbb cccc dddd eeee</span> ffff</p><div id=abs></div></div></body>`,
		`body{margin:8px;font:20px sans-serif}#rel{position:relative;padding:5px;border:3px solid}#p{width:120px;margin:0}#abs{position:absolute;left:10px;top:20px;width:5px;height:5px}`, Options{Web: true, DocumentRoot: true, ViewportWidth: 400})
	res.Root.Measure(qui.Size{W: 400, H: 400})
	res.Root.Layout(qui.Rect{W: 400, H: 400})
	tree := BuildFragmentTree(res.Root.(*El))
	el := func(id string) *El { return res.ByID[id].(*El) }
	if rs := tree.ClientRects(el("p")); len(rs) != 1 || rs[0].W != 120 {
		t.Errorf("p rects = %v, want one 120px box", rs)
	}
	rs := tree.ClientRects(el("s"))
	if len(rs) < 2 {
		t.Fatalf("span rects = %v, want one per line (>= 2)", rs)
	}
	if rs[1].Y <= rs[0].Y {
		t.Errorf("span line rects not stacked: %v", rs)
	}
	if p := tree.OffsetParent(el("p")); p != el("rel") {
		t.Errorf("offsetParent(p) = %v, want #rel", p)
	}
	if r := tree.OffsetRect(el("abs"), qui.Point{}); r.X != 10 || r.Y != 20 {
		t.Errorf("offset of #abs = %v, want (10,20) from #rel's padding edge", r)
	}
	if r := tree.OffsetRect(el("rel"), qui.Point{}); r.X != 8 || r.Y != 8 {
		t.Errorf("offset of #rel = %v, want (8,8) from the document", r)
	}
	if tree.OffsetParent(el("rel")) == nil || lowerTag(tree.OffsetParent(el("rel"))) != "body" {
		t.Errorf("offsetParent(#rel) = %v, want body", tree.OffsetParent(el("rel")))
	}
}
