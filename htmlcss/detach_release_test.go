package htmlcss

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"weak"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

const detachDoc = `<!doctype html><html><body>
<div id="keep"><p>kept <b>text</b></p></div>
<div id="page" class="page">
  <h2 id="h">Title <em>here</em></h2>
  <p id="p">Some <a href="#x">linked</a> text that <code>wraps</code> over a line or two when the column is narrow enough for it.</p>
  <ul><li>one</li><li>two <i>italic</i></li></ul>
  <div id="scroller" style="overflow:auto;height:40px"><p>a</p><p>b</p><p>c</p><p>d</p><p>e</p></div>
  <input id="in" value="typed">
  <pre id="pre">line one
line two</pre>
</div>
</body></html>`

const detachCSS = `.page p { color: #102030; margin: 4px 0 } .page:hover a { color: #ff0000 } em { font-style: italic } li:first-child { font-weight: bold }`

// boxesOf describes the laid-out subtree: every element's tag and bounds.
func boxesOf(e *El) string {
	var b strings.Builder
	var walk func(e *El, depth int)
	walk = func(e *El, depth int) {
		r := e.Bounds()
		fmt.Fprintf(&b, "%*s%s %.1f,%.1f %.1fx%.1f\n", depth*2, "", e.tag, r.X, r.Y, r.W, r.H)
		for _, k := range e.elementKids {
			if ke, ok := k.(*El); ok {
				walk(ke, depth+1)
			}
		}
	}
	walk(e, 0)
	return b.String()
}

func styledBelow(e *El) (styled, runs, labels int) {
	if e.lastCS != nil {
		styled++
	}
	runs += len(e.inlinePool)
	if e.textLabel != nil {
		labels++
	}
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok {
			s, r, l := styledBelow(ke)
			styled, runs, labels = styled+s, runs+r, labels+l
		}
	}
	return
}

func layoutNow(root qui.Widget) {
	root.Layout(qui.Rect{W: 420, H: 600})
}

// A subtree a script removed keeps its nodes and nothing of its rendering;
// put back, it renders as it did.
func TestRemovedSubtreeReleasesItsRendering(t *testing.T) {
	win := qui.NewTestWindow(qui.Size{W: 420, H: 600})
	rd := RenderDoc(detachDoc, detachCSS, Options{Window: win, ViewportWidth: 420, DocumentRoot: true, ScriptDOM: true})
	win.SetRoot(rd.Root)
	eng := rd.Engine
	eng.FlushPendingStyles()
	layoutNow(rd.Root)
	el := map[string]*El{}
	for id, w := range rd.ByID {
		if e, ok := w.(*El); ok {
			el[id] = e
		}
	}
	page, keep := el["page"], el["keep"]
	body := page.elParent
	before := boxesOf(page)
	if s, r, _ := styledBelow(page); s == 0 || r == 0 {
		t.Fatalf("fixture: styled=%d runs=%d, want both", s, r)
	}
	// The run of a paragraph, to see it go.
	var run weak.Pointer[widgets.InlineBox]
	if p := el["p"]; len(p.inlinePool) > 0 {
		run = weak.Make(p.inlinePool[0])
		if os.Getenv("QUI_TEST_HEAPDUMP") != "" {
			fmt.Printf("run at %p\n", p.inlinePool[0])
		}
	} else {
		t.Fatal("fixture: <p> has no inline run")
	}

	base := eng.Stats()
	body.RemoveElementChild(page)
	eng.FlushPendingStyles()
	layoutNow(rd.Root)
	if s, r, l := styledBelow(page); s != 0 || r != 0 {
		t.Fatalf("removed subtree still holds styled=%d runs=%d labels=%d", s, r, l)
	}
	if n := eng.Stats().Sub(base).Released; n == 0 {
		t.Fatal("nothing was released")
	}
	if keepS, _, _ := styledBelow(keep); keepS == 0 {
		t.Fatal("the subtree left in the document lost its style")
	}
	if in := el["in"]; in.ctl().backing == nil {
		t.Fatal("the removed <input> lost its widget (its value)")
	}
	runtime.GC()
	runtime.GC()
	if run.Value() != nil {
		if f := os.Getenv("QUI_TEST_HEAPDUMP"); f != "" {
			if out, err := os.Create(f); err == nil {
				debug.WriteHeapDump(out.Fd())
				out.Close()
			}
		}
		t.Fatal("the removed paragraph's inline run is still reachable")
	}

	body.InsertElementChild(page, nil)
	eng.FlushPendingStyles()
	layoutNow(rd.Root)
	if after := boxesOf(page); after != before {
		t.Fatalf("put back, the subtree lays out differently:\n--- before\n%s--- after\n%s", before, after)
	}
	if s, _, _ := styledBelow(page); s == 0 {
		t.Fatal("put back, the subtree is not styled")
	}
}

// A move — removed and inserted in one task — releases nothing.
func TestMovedSubtreeKeepsItsRendering(t *testing.T) {
	win := qui.NewTestWindow(qui.Size{W: 420, H: 600})
	rd := RenderDoc(detachDoc, detachCSS, Options{Window: win, ViewportWidth: 420, DocumentRoot: true, ScriptDOM: true})
	win.SetRoot(rd.Root)
	eng := rd.Engine
	eng.FlushPendingStyles()
	layoutNow(rd.Root)
	var page, keep *El
	for id, w := range rd.ByID {
		if e, ok := w.(*El); ok && id == "page" {
			page = e
		} else if ok && id == "keep" {
			keep = e
		}
	}
	body := page.elParent
	base := eng.Stats()
	// The release is a job of the document's window: it runs after the
	// task, whatever the task flushed meanwhile.
	var jobs []func()
	eng.releasePost = func(fn func()) { jobs = append(jobs, fn) }
	body.RemoveElementChild(page)
	eng.FlushPendingStyles()
	body.InsertElementChild(page, keep)
	eng.FlushPendingStyles()
	if len(jobs) != 1 {
		t.Fatalf("%d release jobs posted, want 1", len(jobs))
	}
	for _, fn := range jobs {
		fn()
	}
	layoutNow(rd.Root)
	if n := eng.Stats().Sub(base).Released; n != 0 {
		t.Fatalf("a move released %d elements", n)
	}
	if s, _, _ := styledBelow(page); s == 0 {
		t.Fatal("the moved subtree is not styled")
	}
}

// Outside a script DOM nothing is released: a removed element there has no
// script to hold it, and a host may mount it again as it is.
func TestReleaseIsScriptDOMOnly(t *testing.T) {
	win := qui.NewTestWindow(qui.Size{W: 420, H: 600})
	rd := RenderDoc(detachDoc, detachCSS, Options{Window: win, ViewportWidth: 420, DocumentRoot: true})
	win.SetRoot(rd.Root)
	eng := rd.Engine
	eng.FlushPendingStyles()
	var page *El
	for id, w := range rd.ByID {
		if e, ok := w.(*El); ok && id == "page" {
			page = e
		}
	}
	body := page.elParent
	body.RemoveElementChild(page)
	eng.FlushPendingStyles()
	if s, _, _ := styledBelow(page); s == 0 {
		t.Fatal("released outside a script DOM")
	}
}
