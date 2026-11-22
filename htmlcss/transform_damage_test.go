package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// A script changing an element's transform moves its paint without moving
// its layout box: the frame must repaint where it was and where it is now
// (also when the transform resolves at layout time: cq units, %). The
// Transitions demo on tailwindcss.com moves its squares this way.
func TestTransformChangeRepaintsOldAndNewPlace(t *testing.T) {
	w, err := qui.NewHeadlessWindowForTest(400, 120)
	if err != nil {
		t.Skip(err)
	}
	r := qui.NewCPURenderer()
	w.SetRenderer(r)
	rd := RenderDoc(`<!doctype html><body style="margin:0;background:#fff">
<div style="position:relative;container-type:inline-size;width:300px;height:8px;margin-top:40px">
<div id=sq style="position:absolute;top:0;width:20px;height:20px;background:#00f"></div></div>
<div style="height:40px"><div id=flow style="width:20px;height:20px;background:#00f"></div></div>`,
		"", Options{Window: w, ViewportWidth: 400, ViewportHeight: 120, DocumentRoot: true})
	w.SetRoot(rd.Root)
	w.Invalidate()
	w.Step()
	px := func(x, y int) [4]uint8 {
		img := r.Snapshot()
		s := img.Rect.Dx() / 400
		o := img.PixOffset(x*s, y*s)
		return [4]uint8{img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3]}
	}
	blue := func(p [4]uint8) bool { return p[2] > 200 && p[0] < 60 }
	if !blue(px(10, 50)) || !blue(px(10, 58)) {
		t.Fatalf("before: %v %v", px(10, 50), px(10, 58))
	}
	rd.ByID["sq"].(*El).SetAttr("style", "position:absolute;top:0;width:20px;height:20px;background:#00f;transform:translateX(50cqw)")
	rd.ByID["flow"].(*El).SetAttr("style", "width:20px;height:20px;background:#00f;transform:translateX(200px)")
	w.Step()
	if blue(px(10, 50)) || !blue(px(160, 50)) {
		t.Fatalf("abspos with cqw: old %v new %v", px(10, 50), px(160, 50))
	}
	if blue(px(10, 58)) || !blue(px(210, 58)) {
		t.Fatalf("in flow: old %v new %v", px(10, 58), px(210, 58))
	}
}
