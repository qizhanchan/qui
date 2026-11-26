package qui

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Output budgets for the inspection protocol (RFC 0008 §3.6).
//
// An agent pays for every byte a read returns, and a page's full DOM or
// AX tree runs to megabytes. A budgeted read (ProtocolContext.MaxBytes >
// 0: the transport's default for one-shot calls, or the caller's
// maxBytes) never truncates silently: it collapses whole subtrees,
// deepest and last first, into one marker each that says what was left
// out and how to get it — so the agent always tells "not there" from
// "not shown" (principle 1). Which subtrees collapse depends only on the
// tree, never on timing, so the same state gives the same output.

// budgetPlan picks the nodes of a tree to keep so its output fits budget
// bytes.
//
// The tree is given in pre-order: parent[i] is i's parent index (-1 for a
// root; parents come before their children), own[i] the bytes node i
// costs by itself, marker(i) the bytes of the one marker that stands in
// for whatever of i's subtree is left out. Roots are always kept.
//
// Nodes are kept breadth first — every level before the next, and within
// a parent its children in order, stopping at the first child that does
// not fit — so the output keeps the tree's top levels and each list's
// first rows, which is where an agent looks, and what is left out of a
// node is always a tail of its children: one marker per node says how
// many nodes are missing and where they start. Which nodes are kept
// depends only on the tree, never on timing.
//
// kept[i] reports node i kept; omitted[i] counts the nodes cut from a
// kept node i's tail — its children not kept and their subtrees, whose
// marker is due when > 0 (a cut deeper down is its own node's marker, so
// the omitted counts add up to the nodes left out); total is the
// resulting size.
func budgetPlan(parent []int, own []int, marker func(i int) int, budget int) (kept []bool, omitted []int, total int) {
	n := len(parent)
	kept = make([]bool, n)
	omitted = make([]int, n)
	count := descendantCounts(parent)
	for _, s := range own {
		total += s
	}
	if budget <= 0 || total <= budget {
		for i := range kept {
			kept[i] = true
		}
		return kept, omitted, total
	}
	children := make([][]int, n)
	var queue []int
	used := 0
	for i, p := range parent {
		if p >= 0 {
			children[p] = append(children[p], i)
			continue
		}
		kept[i] = true
		used += own[i]
	}
	for i, p := range parent {
		if p < 0 {
			if len(children[i]) > 0 {
				used += marker(i)
			}
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for k, c := range children[p] {
			cost := own[c]
			if len(children[c]) > 0 {
				cost += marker(c)
			}
			if k == len(children[p])-1 {
				cost -= marker(p) // the last child: p's marker is no longer due
			}
			if used+cost > budget {
				break // the rest of p's children stay out: one tail marker
			}
			used += cost
			kept[c] = true
			queue = append(queue, c)
		}
	}
	for c, p := range parent {
		if p >= 0 && kept[p] && !kept[c] {
			omitted[p] += 1 + count[c] // c and its subtree: p's tail
		}
	}
	return kept, omitted, used
}

// firstOmittedChild returns the first child of p not kept, or -1.
func firstOmittedChild(parent []int, kept []bool, p int) int {
	for i := p + 1; i < len(parent); i++ {
		if parent[i] == p && !kept[i] {
			return i
		}
	}
	return -1
}

// descendantCounts returns, per node of a pre-order tree, how many
// descendants it has.
func descendantCounts(parent []int) []int {
	count := make([]int, len(parent))
	for i := len(parent) - 1; i >= 0; i-- {
		if p := parent[i]; p >= 0 {
			count[p] += 1 + count[i]
		}
	}
	return count
}

// truncateText shortens s to at most max runes, marking the cut with the
// original length so the reader knows it is not the whole value. max <= 0
// keeps s whole.
func truncateText(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i] + fmt.Sprintf("…(+%d chars)", utf8.RuneCountInString(s[i:]))
		}
		n++
	}
	return s
}

// formatBytes renders a byte count for a marker: "812 B", "9.8 KB",
// "1.4 MB".
func formatBytes(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// Budgeted text limits: a text field (an accessible name, a value, a text
// node) longer than this is cut in budgeted output. The text snapshot is
// read line by line, so its limit is tight; JSON readers usually want
// the value, so theirs is looser.
const (
	budgetTextOutline = 200
	budgetTextJSON    = 2000
)

// ErrTooLarge reports a result over the caller's byte budget from a
// command that cannot collapse its output structurally.
type ErrTooLarge struct {
	Method   string
	Bytes    int
	MaxBytes int
}

func (e *ErrTooLarge) Error() string {
	return fmt.Sprintf("qui: %s result is %s, over maxBytes %d", e.Method, formatBytes(e.Bytes), e.MaxBytes)
}

// OutlineBuilder collects an indented, one-node-per-line outline (the
// Agent.snapshot text views) and renders it within a byte budget.
// Subpackages that add a snapshot view (htmlcss's document view) use it
// so every view folds the same way.
type OutlineBuilder struct {
	// MaxText caps a text field on a line when the output is budgeted;
	// views pass it to their line formatter (0 = no cap).
	MaxText int
	lines   []outlineLine
}

type outlineLine struct {
	depth int
	ref   NodeID
	text  string
}

// Add appends a line at depth (0 = top level; one more than the previous
// line's at most) for node ref (0 for a line that is not a node).
func (o *OutlineBuilder) Add(depth int, ref NodeID, text string) {
	o.lines = append(o.lines, outlineLine{depth: depth, ref: ref, text: text})
}

// Len is the number of lines added.
func (o *OutlineBuilder) Len() int { return len(o.lines) }

// Size is the rendered size of the lines, unbudgeted.
func (o *OutlineBuilder) Size() int {
	n := 0
	for _, l := range o.lines {
		n += l.bytes()
	}
	return n
}

// SnapshotOutline is a rendered outline.
type SnapshotOutline struct {
	Text string
	// Rows is the number of node lines; OmittedRows how many of them were
	// collapsed into markers to fit the budget.
	Rows, OmittedRows int
	// View is the snapshot view that produced it (dom | ax).
	View string
}

func (l outlineLine) bytes() int { return 2*l.depth + 2 + len(l.text) + 1 }

// Render writes head, then the lines within maxBytes (0 = no limit),
// keeping the top levels and each list's first rows (budgetPlan). Where
// a node's subtree is cut, one marker row says how many rows are missing,
// their size, and how to read them: the node's @ref as a snapshot root.
func (o *OutlineBuilder) Render(head string, maxBytes int) SnapshotOutline {
	n := len(o.lines) + 1 // index 0: the header, parent of the top level
	parent := make([]int, n)
	own := make([]int, n)
	parent[0], own[0] = -1, len(head)
	stack := []int{0} // stack[d+1] = the last line at depth d
	for i, l := range o.lines {
		idx := i + 1
		d := l.depth
		if d+1 > len(stack) {
			d = len(stack) - 1 // a skipped level: attach to the deepest open line
		}
		stack = stack[:d+1]
		parent[idx] = stack[d]
		own[idx] = l.bytes()
		stack = append(stack, idx)
	}
	depthOf := func(i int) int {
		if i == 0 {
			return 0
		}
		return o.lines[i-1].depth + 1
	}
	refOf := func(i int) NodeID {
		if i == 0 {
			return 0
		}
		return o.lines[i-1].ref
	}
	// Sized for the plan with worst-case numbers; written with the real.
	markerText := func(i, rows, bytes, next int) string {
		var b strings.Builder
		b.WriteString(strings.Repeat("  ", depthOf(i)))
		more := ""
		if next >= 0 && next != i+1 {
			more = " more"
		}
		fmt.Fprintf(&b, "… %d%s rows, %s", rows, more, formatBytes(bytes))
		if next >= 0 {
			if ref := refOf(next); ref != 0 {
				fmt.Fprintf(&b, ", from %s", ref)
			}
		}
		if ref := refOf(i); ref != 0 {
			fmt.Fprintf(&b, " — snapshot root=%s", ref)
		} else {
			b.WriteString(" — raise maxBytes")
		}
		b.WriteByte('\n')
		return b.String()
	}
	kept, omitted, _ := budgetPlan(parent, own, func(i int) int {
		return len(markerText(i, 999999, 1<<30, i+1)) + 24 // + room for a "from @N"
	}, maxBytes)
	allBytes := make([]int, n) // bytes of i's descendants
	for i := n - 1; i >= 1; i-- {
		allBytes[parent[i]] += own[i] + allBytes[i]
	}
	tailBytes := make([]int, n) // bytes cut from i's tail
	for c := 1; c < n; c++ {
		if p := parent[c]; kept[p] && !kept[c] {
			tailBytes[p] += own[c] + allBytes[c]
		}
	}

	var b strings.Builder
	b.WriteString(head)
	out := SnapshotOutline{Rows: len(o.lines)}
	// Emit in pre-order; a node's marker follows its last kept child.
	children := make([][]int, n)
	for i := 1; i < n; i++ {
		children[parent[i]] = append(children[parent[i]], i)
	}
	var emit func(i int)
	emit = func(i int) {
		if i > 0 {
			l := o.lines[i-1]
			b.WriteString(strings.Repeat("  ", l.depth))
			b.WriteString("- ")
			b.WriteString(l.text)
			b.WriteByte('\n')
		}
		for _, c := range children[i] {
			if kept[c] {
				emit(c)
			}
		}
		if omitted[i] > 0 {
			out.OmittedRows += omitted[i]
			b.WriteString(markerText(i, omitted[i], tailBytes[i], firstOmittedChild(parent, kept, i)))
		}
	}
	emit(0)
	out.Text = b.String()
	return out
}

// foldAXTrees copies the AX subtrees at roots so their JSON fits maxBytes:
// text fields are capped, and the deepest, last subtrees are cut, their
// node keeping OmittedNodes. The live tree is not touched. It returns the
// copies and how many nodes were left out.
func foldAXTrees(roots []*AXNode, maxBytes int) ([]*AXNode, int) {
	if b, err := json.Marshal(roots); err == nil && len(b) <= maxBytes {
		return roots, 0 // fits whole: nothing is cut, not even long text
	}
	type entry struct {
		node   *AXNode // the copy
		parent int
	}
	entries := []entry{{parent: -1}} // 0: the result wrapper
	var flatten func(n *AXNode, parent int)
	flatten = func(n *AXNode, parent int) {
		c := *n
		c.Children = nil
		c.Name = truncateText(c.Name, budgetTextJSON)
		c.Value = truncateText(c.Value, budgetTextJSON)
		idx := len(entries)
		entries = append(entries, entry{node: &c, parent: parent})
		for _, ch := range n.Children {
			flatten(ch, idx)
		}
	}
	for _, r := range roots {
		if r != nil {
			flatten(r, 0)
		}
	}
	parent := make([]int, len(entries))
	own := make([]int, len(entries))
	own[0] = 256 // the wrapper's own fields (window size, hash, …)
	parent[0] = -1
	for i := 1; i < len(entries); i++ {
		parent[i] = entries[i].parent
		b, _ := json.Marshal(entries[i].node)
		own[i] = len(b) + len(`,"children":[]`)
	}
	marker := func(int) int { return len(`,"omittedNodes":100000`) }
	kept, omitted, _ := budgetPlan(parent, own, marker, maxBytes)
	total := 0
	var out []*AXNode
	for i := 1; i < len(entries); i++ {
		if !kept[i] {
			total++
			continue
		}
		n := entries[i].node
		n.OmittedNodes = omitted[i]
		if p := parent[i]; p == 0 {
			out = append(out, n)
		} else {
			entries[p].node.Children = append(entries[p].node.Children, n)
		}
	}
	omittedTotal := total
	return out, omittedTotal
}

// foldDOMJSON fits a freshly built DOM.Node tree into maxBytes (0 = no
// limit) with budgetPlan: a node keeps childNodeCount and loses the tail
// of its children, saying how many nodes went in omittedNodes. Text
// values are capped only when the tree does not fit whole. It returns
// how many nodes were left out.
func foldDOMJSON(root *DOMNodeJSON, maxBytes int) int {
	if root == nil || maxBytes <= 0 {
		return 0
	}
	if b, err := json.Marshal(root); err == nil && len(b) <= maxBytes {
		return 0 // fits whole: nothing is cut, not even long text
	}
	var nodes []*DOMNodeJSON
	var parent []int
	var flatten func(n *DOMNodeJSON, p int)
	flatten = func(n *DOMNodeJSON, p int) {
		n.NodeValue = truncateText(n.NodeValue, budgetTextJSON)
		idx := len(nodes)
		nodes = append(nodes, n)
		parent = append(parent, p)
		for _, c := range n.Children {
			flatten(c, idx)
		}
	}
	flatten(root, -1)
	own := make([]int, len(nodes))
	for i, n := range nodes {
		c := *n
		c.Children = nil
		b, _ := json.Marshal(&c)
		own[i] = len(b) + len(`,"children":[]`)
	}
	kept, omitted, _ := budgetPlan(parent, own, func(int) int { return len(`,"omittedNodes":100000`) }, maxBytes)
	total := 0
	index := make(map[*DOMNodeJSON]int, len(nodes))
	for i, n := range nodes {
		index[n] = i
	}
	for i, n := range nodes {
		if !kept[i] {
			total++
			continue
		}
		k := n.Children[:0]
		for _, c := range n.Children {
			if kept[index[c]] {
				k = append(k, c)
			}
		}
		if len(k) == 0 {
			k = nil
		}
		n.Children = k
		n.OmittedNodes = omitted[i]
	}
	return total
}

// TruncateText is truncateText for the views subpackages add: s cut to
// max runes, the cut marked with the original length.
func TruncateText(s string, max int) string { return truncateText(s, max) }

// FormatBytes renders a byte count the way budget markers do.
func FormatBytes(n int) string { return formatBytes(n) }
