package htmlcss

import (
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// An animation under a display: none ancestor does not run: nothing ticks
// and nothing is damaged (YouTube's hidden buffering spinner repainted the
// player 60 times a second). It starts over when the ancestor shows again
// and is cancelled when it hides.
func TestAnimationsStopUnderDisplayNoneAncestor(t *testing.T) {
	const doc = `<!doctype html><html><head><style>
@keyframes spin { from { transform: rotate(0) } to { transform: rotate(360deg) } }
body { margin: 0 }
.spinner { width: 60px; height: 60px }
.dot { width: 20px; height: 20px; background: red; animation: spin 1s linear infinite }
</style></head><body><div id=wrap style="display:none"><div class=spinner><div id=dot class=dot></div></div></div>
<p>text</p></body></html>`
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	win, err := qui.NewHeadlessWindowForTest(300, 200)
	if err != nil {
		t.Skip(err)
	}
	win.SetRenderer(qui.NewCPURenderer())
	view := widgets.NewScrollView()
	view.FixedViewport = true
	win.SetRoot(view)
	rd := RenderDoc(doc, "", Options{Window: win, ViewportWidth: 300, ViewportHeight: 200, DocumentRoot: true})
	view.SetContentAuto(rd.Root)
	wrap, dot := rd.ByID["wrap"].(*El), rd.ByID["dot"].(*El)
	step := func() { time.Sleep(20 * time.Millisecond); win.Step() }
	settle := func() {
		rd.Engine.FlushPendingStyles()
		win.Invalidate()
		for i := 0; i < 3; i++ {
			step()
		}
	}
	damaged := func() bool {
		step()
		step()
		rects, all := win.ContentDirty()
		return all || len(rects) > 0
	}

	// Built hidden; a restyle of the dot itself must not start it either.
	dot.SetAttr("style", "color: black")
	settle()
	if dot.anim != nil {
		t.Fatalf("animation running under a display: none ancestor")
	}

	wrap.SetAttr("style", "display:block")
	settle()
	if dot.anim == nil || len(dot.anim.anims) != 1 || !dot.anim.registered {
		t.Fatalf("animation did not start when the ancestor was shown (anim=%v)", dot.anim != nil)
	}

	wrap.SetAttr("style", "display:none")
	settle()
	step() // the animator's next tick finds the subtree gone
	if dot.anim != nil {
		t.Fatalf("animation still running after its ancestor went display: none")
	}
	if damaged() {
		t.Fatalf("a hidden animation still damages the window")
	}

	wrap.SetAttr("style", "")
	settle()
	if dot.anim == nil || !dot.anim.registered {
		t.Fatalf("animation did not start over when the ancestor was shown again")
	}
}
