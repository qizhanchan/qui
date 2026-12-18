package htmlcss

import (
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

func domSnapshotFor(t *testing.T, w *qui.Window, opts qui.SnapshotOptions) string {
	t.Helper()
	text, err := w.SnapshotText(opts)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// The document view: rows a CSS selector can be copied from, wrappers
// sharing their child's row, hidden subtrees counted, offscreen rows
// marked, style bodies sized — and nothing silently missing.
func TestDOMSnapshotRows(t *testing.T) {
	res := RenderDoc(`<html><head></head><body><style>p{color:red}</style>
	  <div class="shell"><nav aria-label="Global"><a class="nav-link item extra" href="/pricing">Pricing</a>
	    <button id="go" type="button"><span>Products</span></button></nav></div>
	  <p id="lead">  Hello   <b>world</b> </p>
	  <svg id="icon" width="10" height="10"><g><path d="M0 0h10v10z"/></g></svg>
	  <div id="gone" style="display:none"><p>secret</p></div>
	  <div id="far" style="margin-top:3000px"><p>below the fold</p></div>
	</body></html>`, "", Options{DocumentRoot: true, ScriptDOM: true})
	win := qui.NewTestWindow(qui.Size{W: 400, H: 300})
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 400, H: 300})

	text := domSnapshotFor(t, win, qui.SnapshotOptions{})
	for _, want := range []string{
		"# view dom",
		`div.shell@`,                        // a wrapper sharing its child's row…
		` > nav[aria-label="Global"] [ref=`, // …joined by " > ", the name not repeating aria-label
		`a.nav-link.item+1[href="/pricing"] "Pricing" [ref=`,
		`button#go[type="button"] name="Products" [ref=`,
		`span "Products" [ref=`,
		`p#lead "Hello" [ref=`,
		`b "world" [ref=`,
		`div#far@`, // offscreen wrapper sharing its paragraph's row
		"[offscreen]",
		"# hidden: ",
		`svg#icon [ref=`,
		"{2 svg elements — snapshot root=@",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret") || strings.Contains(text, "color:red") {
		t.Errorf("hidden content or a style body leaked into the default view:\n%s", text)
	}

	all := domSnapshotFor(t, win, qui.SnapshotOptions{All: true})
	if strings.Contains(all, "hidden, hidden") {
		t.Errorf("duplicate flags:\n%s", all)
	}
	for _, want := range []string{`div#gone [ref=`, "[hidden]", `p "secret"`, "style (12 B)"} {
		if !strings.Contains(all, want) {
			t.Errorf("all=true: missing %q in:\n%s", want, all)
		}
	}

	vp := domSnapshotFor(t, win, qui.SnapshotOptions{Viewport: true})
	if !strings.Contains(vp, "… div#far @") || !strings.Contains(vp, "elements offscreen") || strings.Contains(vp, "below the fold") {
		t.Errorf("viewport=true did not fold the offscreen subtree:\n%s", vp)
	}

	ax := domSnapshotFor(t, win, qui.SnapshotOptions{View: "ax"})
	if strings.Contains(ax, "# view dom") {
		t.Errorf("view ax rendered the document view:\n%s", ax)
	}
}

// A window mixing native widgets and an htmlcss panel shows both: the
// native parts as AX rows, the panel as element rows.
func TestDOMSnapshotMixedWindow(t *testing.T) {
	res := RenderDoc(`<div class="panel"><a href="#x">Open</a></div>`, "", Options{})
	btn := widgets.NewButton("Native", func() {})
	btn.SetID("native")
	root := qui.NewContainer(qui.FlexLayout{Direction: qui.Vertical})
	root.SetSelf(root)
	root.AddChild(btn)
	root.AddChild(res.Root)
	win := qui.NewTestWindow(qui.Size{W: 300, H: 200})
	win.SetRoot(root)
	root.Layout(qui.Rect{W: 300, H: 200})

	text := domSnapshotFor(t, win, qui.SnapshotOptions{})
	if !strings.Contains(text, `button "Native" [ref=`) || !strings.Contains(text, `#native`) {
		t.Errorf("native button missing:\n%s", text)
	}
	if !strings.Contains(text, `a[href="#x"] "Open" [ref=`) {
		t.Errorf("htmlcss panel missing:\n%s", text)
	}
}

// :has-text matches what a user sees: hidden descendants, scripts and
// comments neither match nor shadow the visible element.
func TestHasTextIgnoresUnrenderedText(t *testing.T) {
	res := RenderDoc(`<body><button id="save">Save<span style="display:none">Save changes</span></button>
	  <div id="d"><script>var price = 1</script><!-- price --></div></body>`, "", Options{ScriptDOM: true})
	win := qui.NewTestWindow(qui.Size{W: 300, H: 200})
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 300, H: 200})
	err := InspectWindowDo(win, func(tr *DOMTree) error {
		got, err := tr.Query(`:has-text("Save")`)
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].ID != "save" {
			t.Errorf(":has-text(Save) = %v, want the button", got)
		}
		if got, _ := tr.Query(`div:has-text("price")`); len(got) != 0 {
			t.Errorf("script/comment text matched :has-text: %v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// maxDepth holds in the dom view; hidden children beside a merged
// wrapper's child are counted in the footer.
func TestDOMSnapshotDepthAndMergedHidden(t *testing.T) {
	res := RenderDoc(`<body><div class="wrap"><span style="display:none">x</span><nav><a href="/a">A</a><ul><li><a href="/deep">Deep</a></li><li>2</li></ul></nav></div></body>`, "", Options{ScriptDOM: true, DocumentRoot: true})
	win := qui.NewTestWindow(qui.Size{W: 300, H: 200})
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 300, H: 200})
	full := domSnapshotFor(t, win, qui.SnapshotOptions{})
	if !strings.Contains(full, "div.wrap@") || !strings.Contains(full, "# hidden: 2 subtrees") || strings.Contains(full, `nav name=`) {
		t.Errorf("merged wrapper's hidden child (with <head>) not counted, or a container repeats its children's text as a name:\n%s", full)
	}
	shallow := domSnapshotFor(t, win, qui.SnapshotOptions{MaxDepth: 3})
	if !strings.Contains(shallow, `a[href="/a"]`) || strings.Contains(shallow, `a[href="/deep"]`) {
		t.Errorf("maxDepth 1 printed a deeper row:\n%s", shallow)
	}
}
