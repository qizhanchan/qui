package htmlcss

import (
	"fmt"
	"testing"

	"github.com/qizhanchan/qui"
)

const foldDoc = `<!doctype html><html><body>
<p id="p">Some <span id="s">spanned words</span> and <code id="c">code</code> tail</p>
<pre id="pre"><span id="t1">let</span> <span id="t2">x</span> = <span id="t3">1</span>;</pre>
</body></html>`

func foldFixture(t *testing.T) (*StyleEngine, qui.Widget, map[string]*El) {
	t.Helper()
	win := qui.NewTestWindow(qui.Size{W: 420, H: 600})
	rd := RenderDoc(foldDoc, `code { color: #123456 }`, Options{Window: win, ViewportWidth: 420, DocumentRoot: true, ScriptDOM: true, Web: true})
	win.SetRoot(rd.Root)
	rd.Engine.FlushPendingStyles()
	layoutNow(rd.Root)
	el := map[string]*El{}
	for id, w := range rd.ByID {
		if e, ok := w.(*El); ok {
			el[id] = e
		}
	}
	return rd.Engine, rd.Root, el
}

func ownRendering(e *El) int {
	n := len(e.flowKids) + len(e.inlinePool) + len(e.Children())
	if e.textLabel != nil {
		n++
	}
	return n
}

// An inline element whose text rides in its paragraph's run, and the text
// nodes beside it, arrange nothing of their own: a page of highlighted
// code is mostly such spans.
func TestFoldedInlinesKeepNoRunOfTheirOwn(t *testing.T) {
	_, _, el := foldFixture(t)
	for _, id := range []string{"s", "c", "t1", "t2", "t3"} {
		e := el[id]
		if !e.folded {
			t.Fatalf("#%s is not folded into its block's run", id)
		}
		if n := ownRendering(e); n != 0 {
			t.Errorf("#%s is folded and still holds %d runs/labels/children of its own", id, n)
		}
	}
	for _, id := range []string{"p", "pre"} {
		for _, k := range el[id].elementKids {
			ke := k.(*El)
			if ke.isTextSeg() && ke.folded && ownRendering(ke) != 0 {
				t.Errorf("a text node of #%s rides in the run and still holds a label", id)
			}
		}
		if len(el[id].liveRuns()) == 0 {
			t.Errorf("#%s lost its own run", id)
		}
	}
}

// What stops folding gets its box back: the paragraph turned into a flex
// container makes items of its span and text nodes; a span turned into a
// block arranges its own text again; and both fold again when undone.
func TestUnfoldedInlinesRenderAgain(t *testing.T) {
	eng, root, el := foldFixture(t)
	p, s := el["p"], el["s"]
	runsOf := func() string {
		out := fmt.Sprint(p.Bounds())
		for _, ib := range p.liveRuns() {
			out += fmt.Sprint(" run ", ib.Bounds(), ib.PartCount())
		}
		return out
	}
	before := runsOf()

	p.SetAttr("style", "display:flex")
	eng.FlushPendingStyles()
	layoutNow(root)
	if s.folded {
		t.Fatal("a flex item is still marked folded")
	}
	if r := s.Bounds(); r.W <= 0 || r.H <= 0 || ownRendering(s) == 0 {
		t.Fatalf("the span became a flex item and renders nothing: bounds %v, own rendering %d", r, ownRendering(s))
	}
	texts := 0
	for _, k := range p.elementKids {
		if ke := k.(*El); ke.isTextSeg() {
			if ke.folded {
				t.Fatal("a flex container's text node is still marked folded")
			}
			if r := ke.Bounds(); r.W > 0 && r.H > 0 {
				texts++
			}
		}
	}
	if texts == 0 {
		t.Fatal("the flex container's text nodes render nothing")
	}

	p.SetAttr("style", "")
	eng.FlushPendingStyles()
	layoutNow(root)
	if !s.folded || ownRendering(s) != 0 {
		t.Fatalf("back in the paragraph's run the span is folded=%v with own rendering %d", s.folded, ownRendering(s))
	}
	if after := runsOf(); after != before {
		t.Fatalf("the paragraph lays out differently after the round trip:\n%s\nwas:\n%s", after, before)
	}

	s.SetAttr("style", "display:block")
	eng.FlushPendingStyles()
	layoutNow(root)
	if s.folded {
		t.Fatal("a block child is still marked folded")
	}
	if r := s.Bounds(); r.W <= 0 || r.H <= 0 || ownRendering(s) == 0 {
		t.Fatalf("the span became a block and renders nothing: bounds %v, own rendering %d", r, ownRendering(s))
	}
	s.SetAttr("style", "")
	eng.FlushPendingStyles()
	layoutNow(root)
	if !s.folded || ownRendering(s) != 0 {
		t.Fatalf("inline again, the span is folded=%v with own rendering %d", s.folded, ownRendering(s))
	}
	if after := runsOf(); after != before {
		t.Fatalf("the paragraph lays out differently after the second round trip:\n%s\nwas:\n%s", after, before)
	}
}
