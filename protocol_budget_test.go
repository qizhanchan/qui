package qui

import (
	"fmt"
	"strings"
	"testing"
)

// budgetPlan keeps the top levels and each list's first children, and
// the omitted counts add up to the nodes left out.
func TestBudgetPlanBreadthFirst(t *testing.T) {
	// 0
	// ├─ 1
	// │  └─ 2
	// └─ 3
	//    └─ 4
	//       └─ 5
	parent := []int{-1, 0, 1, 0, 3, 4}
	own := []int{10, 10, 10, 10, 10, 10}
	marker := func(int) int { return 1 }
	kept, omitted, total := budgetPlan(parent, own, marker, 1000)
	if total != 60 || fmt.Sprint(kept) != "[true true true true true true]" {
		t.Fatalf("under budget: kept %v total %d", kept, total)
	}
	// 41 bytes: the root, then level 1 (1 and 3, each with a marker), then
	// 2 (1's last child: its marker goes); 4 no longer fits.
	kept, omitted, total = budgetPlan(parent, own, marker, 41)
	if fmt.Sprint(kept) != "[true true true true false false]" || total > 41 {
		t.Fatalf("budget 41: kept %v total %d", kept, total)
	}
	if omitted[3] != 2 || omitted[0] != 0 || omitted[1] != 0 {
		t.Fatalf("budget 41: omitted %v, want node 3 missing its 2 descendants", omitted)
	}
	sum, missing := 0, 0
	for i := range kept {
		sum += omitted[i]
		if !kept[i] {
			missing++
		}
	}
	if sum != missing {
		t.Fatalf("omitted counts add to %d, %d nodes missing", sum, missing)
	}
}

// The outline keeps its top rows, and every collapsed subtree leaves a
// marker that names its @ref and what it held.
func TestOutlineRenderMarkers(t *testing.T) {
	var o OutlineBuilder
	o.Add(0, 1, "main")
	for i := 0; i < 50; i++ {
		o.Add(1, NodeID(100+i), fmt.Sprintf("section %d", i))
		for j := 0; j < 5; j++ {
			o.Add(2, NodeID(1000+i*10+j), fmt.Sprintf("row %d.%d with some text", i, j))
		}
	}
	full := o.Render("# head\n", 0)
	if full.OmittedRows != 0 || full.Rows != 301 {
		t.Fatalf("unbudgeted: %+v", full)
	}
	cut := o.Render("# head\n", 2048)
	if len(cut.Text) > 2048 {
		t.Fatalf("budgeted outline is %d bytes, over 2048", len(cut.Text))
	}
	if cut.OmittedRows == 0 || !strings.Contains(cut.Text, "rows, ") || !strings.Contains(cut.Text, "snapshot root=@") {
		t.Fatalf("no markers in:\n%s", cut.Text)
	}
	if !strings.HasPrefix(cut.Text, "# head\n- main\n  - section 0\n    - row 0.0") {
		t.Fatalf("top rows not kept:\n%s", cut.Text)
	}
	// Every node is either printed or counted in a marker.
	printed := 0
	for _, line := range strings.Split(cut.Text, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "- ") {
			printed++
		}
	}
	if printed+cut.OmittedRows != full.Rows {
		t.Fatalf("printed %d + omitted %d != %d rows", printed, cut.OmittedRows, full.Rows)
	}
}

func TestTruncateTextMarksOriginalLength(t *testing.T) {
	if got := truncateText("héllo wörld", 5); got != "héllo…(+6 chars)" {
		t.Fatalf("truncateText = %q", got)
	}
	if got := truncateText("short", 5); got != "short" {
		t.Fatalf("truncateText kept = %q", got)
	}
}

// A budgeted outerHTML replaces style bodies by their size and collapses
// subtrees into comments naming the nodeId; unbudgeted it is the whole
// document, with raw-text elements unescaped.
func TestOuterHTMLBudget(t *testing.T) {
	doc := &DOMViewNode{NodeID: 1, NodeType: DOMDocumentNode}
	style := &DOMViewNode{NodeID: 2, NodeType: DOMElementNode, LocalName: "style",
		Children: []*DOMViewNode{{NodeID: 3, NodeType: DOMTextNode, NodeValue: strings.Repeat("a>b{color:red}", 500)}}}
	list := &DOMViewNode{NodeID: 4, NodeType: DOMElementNode, LocalName: "ul"}
	for i := 0; i < 200; i++ {
		list.Children = append(list.Children, &DOMViewNode{NodeID: NodeID(10 + 2*i), NodeType: DOMElementNode, LocalName: "li",
			Children: []*DOMViewNode{{NodeID: NodeID(11 + 2*i), NodeType: DOMTextNode, NodeValue: fmt.Sprintf("item %d", i)}}})
	}
	doc.Children = []*DOMViewNode{style, list}

	whole := doc.OuterHTML()
	if !strings.Contains(whole, "a>b{color:red}") {
		t.Fatal("style text was escaped in the unbudgeted serialization")
	}
	html, omitted := doc.outerHTMLBudget(1024, false)
	if len(html) > 1024 {
		t.Fatalf("budgeted html is %d bytes", len(html))
	}
	if !strings.Contains(html, `/* qui: 6.8 KB of style omitted`) {
		t.Logf("%s", html)
		t.Fatalf("style body not replaced:\n%s", html)
	}
	if omitted == 0 || !strings.Contains(html, `omitted, from nodeId `) {
		t.Fatalf("no collapsed subtree (omitted %d):\n%s", omitted, html)
	}
	raw, _ := doc.outerHTMLBudget(1<<20, true)
	if raw != whole {
		t.Fatal("rawText under a large budget differs from the whole serialization")
	}
}
