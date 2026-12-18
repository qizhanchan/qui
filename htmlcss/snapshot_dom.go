package htmlcss

import (
	"fmt"
	"strings"

	"github.com/qizhanchan/qui"
)

// The document view of Agent.snapshot (RFC 0008 §3.4): htmlcss content as
// elements, one row each, written so a row can be copied into a CSS
// selector —
//
//	- header.AppHeader [ref=@31]
//	  - div.AppHeader-globalBar@36 > nav[aria-label="Global"] [ref=@38]
//	    - a.HeaderMenu-link[href="/pricing"] "Pricing" [ref=@544]
//
// Rules, each keeping principle 1 of the RFC (nothing left out silently):
//   - every rendered element has a row, offscreen ones too ([offscreen]);
//     text nodes are not rows: an element's row carries its own text;
//   - a wrapper with no text of its own, no role, and exactly one rendered
//     element child shares its child's row, joined by " > ", each segment
//     still addressable (div.a@36);
//   - display:none and visibility:hidden subtrees are counted in the
//     footer, or shown in place marked [hidden] with All;
//   - <style>/<script>/<template> rows show their body's size, not it,
//     and an <svg> row counts its shapes (the svg as root shows them);
//   - with Viewport, a subtree entirely outside the window is one marker
//     row saying how many elements it holds.
// Native widgets around the documents keep their AX rows.

func init() {
	qui.RegisterSnapshotView("dom", domSnapshot)
}

// snapshotAttrs are the attributes a row shows: the ones agents select
// by and that say what an element is for.
var snapshotAttrs = []string{"href", "src", "type", "name", "role", "aria-label", "placeholder", "alt", "for", "data-testid"}

type domRenderer struct {
	opts      qui.SnapshotOptions
	maxText   int
	byID      map[qui.NodeID]*DOMNode
	viewport  qui.Rect
	hidden    int // hidden subtrees left out
	offscreen int // elements folded by Viewport
}

func domSnapshot(w *qui.Window, tree *qui.AccessibilityTree, opts qui.SnapshotOptions) (qui.SnapshotIsland, string, func() string, bool) {
	dom := projectTree(w, tree)
	r := &domRenderer{opts: opts, byID: map[qui.NodeID]*DOMNode{}, maxText: 80,
		viewport: qui.Rect{W: tree.WindowSize.W, H: tree.WindowSize.H}}
	var first *DOMNode
	for _, d := range dom.flatten() {
		r.byID[d.NodeID] = d
		if first == nil && !d.el.isTextSeg() && !d.el.IsComment() {
			first = d
		}
	}
	if first == nil {
		return nil, "", nil, false
	}
	var head strings.Builder
	head.WriteString("# view dom: rows are tag#id.class[attr] — copy one into a CSS selector; coords=window")
	if y, maxY, ok := scrollOf(first.el); ok {
		fmt.Fprintf(&head, "; scrollY=%.0f/%.0f", y, maxY)
	}
	head.WriteByte('\n')
	island := func(n *qui.AXNode, depth int, o *qui.OutlineBuilder) bool {
		d := r.byID[n.NodeID]
		if d == nil || d.el == nil {
			return false
		}
		r.render(d, depth, o, false)
		return true
	}
	footer := func() string {
		var b strings.Builder
		if r.hidden > 0 {
			fmt.Fprintf(&b, "# hidden: %d subtrees (display:none, visibility:hidden) — snapshot all=true shows them\n", r.hidden)
		}
		if r.offscreen > 0 {
			fmt.Fprintf(&b, "# offscreen: %d elements folded (viewport=true)\n", r.offscreen)
		}
		return b.String()
	}
	return island, head.String(), footer, true
}

// scrollOf reports the scroll position of the scroller holding el.
func scrollOf(el *El) (y, maxY float32, ok bool) {
	for p := el.Parent(); p != nil; p = p.Parent() {
		if s, is := p.(interface {
			ScrollY() float32
			MaxScroll() float32
		}); is {
			return s.ScrollY(), s.MaxScroll(), true
		}
	}
	return 0, 0, false
}

// rendered reports whether el draws: not display:none, not visibility:
// hidden (declared or inherited); and whether something under it does —
// an invisible element can hold a visibility:visible descendant, which
// still draws. (El.visibleDesc only hints at one: a stale mark costs a
// walk, so it is checked here.)
func rendered(el *El) (shown, descendantsShown bool) {
	if el.displayNone {
		return false, false
	}
	if el.VisibilityHidden() || el.inheritsVisibilityHidden() {
		return false, el.visibleDesc && hasRenderedDescendant(el)
	}
	return true, true
}

func hasRenderedDescendant(el *El) bool {
	for _, k := range el.elementKids {
		ke, ok := k.(*El)
		if !ok || ke.isTextSeg() || ke.IsComment() || ke.displayNone {
			continue
		}
		if !ke.VisibilityHidden() && !ke.inheritsVisibilityHidden() {
			return true
		}
		if ke.visibleDesc && hasRenderedDescendant(ke) {
			return true
		}
	}
	return false
}

func (r *domRenderer) render(d *DOMNode, depth int, o *qui.OutlineBuilder, parentOff bool) {
	if r.opts.MaxDepth > 0 && depth >= r.opts.MaxDepth {
		return // the caller asked for this depth, as in the ax view
	}
	el := d.el
	if el.isTextSeg() {
		return // its text is on the parent's row
	}
	if el.IsComment() {
		if r.opts.All {
			o.Add(depth, d.NodeID, fmt.Sprintf("#comment %q", qui.TruncateText(collapseText(d.Text), r.maxText)))
		}
		return
	}
	shown, kidsShown := rendered(el)
	if !shown && !kidsShown && !r.opts.All {
		r.hidden++
		return
	}
	off := shown && !parentOff && r.isOffscreen(d)
	if off && r.opts.Viewport {
		n := elementCount(d)
		r.offscreen += n
		o.Add(depth, d.NodeID, fmt.Sprintf("… %s %s: %d elements offscreen", r.desc(d), d.NodeID, n))
		return
	}
	var segs []string
	cur := d
	for {
		next := r.mergeInto(cur, shown, off)
		if next == nil {
			break
		}
		segs = append(segs, r.desc(cur)+cur.NodeID.String())
		r.hidden += hiddenChildren(cur) // left out beside the child it merges into
		cur = next
	}
	line := r.row(cur, !shown, off)
	if len(segs) > 0 {
		line = strings.Join(segs, " > ") + " > " + line
	}
	if cur.Tag == "svg" && cur.NodeID != r.opts.Root {
		// An icon's shapes are graphics, not UI: counted on its row, read
		// with the svg as the snapshot root.
		if n := elementCount(cur) - 1; n > 0 {
			line += fmt.Sprintf(" {%d svg elements — snapshot root=%s}", n, cur.NodeID)
		}
		o.Add(depth, cur.NodeID, line)
		return
	}
	o.Add(depth, cur.NodeID, line)
	if budgetedBody(cur.Tag) {
		return
	}
	for _, c := range cur.Children {
		r.render(c, depth+1, o, off || parentOff)
	}
}

// mergeInto returns the only child d shares a row with, or nil: d has no
// text of its own, no role, is not focused, and has exactly one child to
// show (an element, rendered like d, on the same side of the viewport).
func (r *domRenderer) mergeInto(d *DOMNode, shown, off bool) *DOMNode {
	if !shown || ownText(d) != "" || budgetedBody(d.Tag) || d.Tag == "svg" || qui.IsSnapshotSemanticRole(d.Role) ||
		strings.Contains(d.State, "focused") || d.TextState != nil || len(d.Options) > 0 {
		return nil
	}
	var only *DOMNode
	for _, c := range d.Children {
		switch {
		case c.el.isTextSeg():
			if strings.TrimSpace(c.Text) != "" {
				return nil
			}
		case c.el.IsComment():
			if r.opts.All {
				return nil
			}
		default:
			cs, ck := rendered(c.el)
			if !cs && !ck {
				if r.opts.All {
					return nil // its [hidden] row would need a place
				}
				continue
			}
			if only != nil || !cs || r.isOffscreen(c) != off {
				return nil
			}
			only = c
		}
	}
	return only
}

// desc is the element as a selector: tag#id.c1.c2+N[attr="v"]….
func (r *domRenderer) desc(d *DOMNode) string {
	var b strings.Builder
	b.WriteString(selectorDesc(d.Tag, d.ID, d.Classes, 2))
	for _, k := range snapshotAttrs {
		if v, ok := d.Attrs[k]; ok {
			fmt.Fprintf(&b, "[%s=%q]", k, qui.TruncateText(v, 60))
		}
	}
	return b.String()
}

// row is the full line for d: desc, its text (or accessible name), ref,
// states, value and options.
func (r *domRenderer) row(d *DOMNode, hidden, off bool) string {
	var b strings.Builder
	b.WriteString(r.desc(d))
	switch t := ownText(d); {
	case budgetedBody(d.Tag):
		// The body's size, not the body: read it with DOM.getOuterHTML
		// {rawText: true}.
		size := len(d.Text)
		for _, c := range d.Children {
			size += len(c.Text)
		}
		fmt.Fprintf(&b, " (%s)", qui.FormatBytes(size))
	case t != "":
		fmt.Fprintf(&b, " %q", qui.TruncateText(t, r.maxText))
	case d.ax != nil && d.ax.Name != "" && namedRoles[d.Role] && !attrShown(d, d.ax.Name):
		fmt.Fprintf(&b, " name=%q", qui.TruncateText(collapseText(d.ax.Name), r.maxText))
	}
	fmt.Fprintf(&b, " [ref=%s]", d.NodeID)
	var flags []string
	add := func(f string) {
		for _, x := range flags {
			if x == f {
				return
			}
		}
		flags = append(flags, f)
	}
	for _, s := range strings.Split(d.State, "|") {
		// The AX "hidden" (no interaction bounds) is not this view's: here
		// [hidden] means not rendered, decided above.
		if s != "" && s != "hovered" && s != "hidden" {
			add(s)
		}
	}
	if d.ax != nil && d.ax.HasPopup {
		add("haspopup")
	}
	if hidden {
		add("hidden")
	}
	if off {
		add("offscreen")
	}
	if len(flags) > 0 {
		b.WriteString(" [" + strings.Join(flags, ", ") + "]")
	}
	if d.ax != nil && d.ax.Value != "" {
		b.WriteString(": " + strings.ReplaceAll(qui.TruncateText(d.ax.Value, r.maxText), "\n", `\n`))
	}
	if len(d.Options) > 0 {
		labels := make([]string, 0, len(d.Options))
		for _, o := range d.Options {
			l := o.Label
			if o.Selected {
				l += "*"
			}
			labels = append(labels, l)
		}
		b.WriteString(" options=[" + strings.Join(labels, ", ") + "]")
	}
	return b.String()
}

// ownText is d's own text: its text-node children (and a leaf's text),
// whitespace collapsed as CSS renders it.
func ownText(d *DOMNode) string {
	var parts []string
	if d.Text != "" && !d.el.isTextSeg() {
		parts = append(parts, d.Text)
	}
	for _, c := range d.Children {
		if c.el.isTextSeg() && c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return collapseText(strings.Join(parts, " "))
}

// isOffscreen reports an element whose box lies entirely outside the
// window. An element without a box of its own (folded into an inline
// run) is judged by its parent.
func (r *domRenderer) isOffscreen(d *DOMNode) bool {
	if d.ax == nil || (d.Bounds.W == 0 && d.Bounds.H == 0) {
		return false
	}
	return d.Bounds.Intersect(r.viewport).IsEmpty()
}

// elementCount counts d and its element descendants.
func elementCount(d *DOMNode) int {
	n := 1
	for _, c := range d.Children {
		if !c.el.isTextSeg() && !c.el.IsComment() {
			n += elementCount(c)
		}
	}
	return n
}

func budgetedBody(tag string) bool { return tag == "style" || tag == "script" || tag == "template" }

// attrShown reports whether name is already on the row as a shown
// attribute (aria-label, alt, placeholder): the accessible name would
// only repeat it.
func attrShown(d *DOMNode, name string) bool {
	for _, k := range []string{"aria-label", "alt", "placeholder"} {
		if v, ok := d.Attrs[k]; ok && collapseText(v) == collapseText(name) {
			return true
		}
	}
	return false
}

// hiddenChildren counts d's element children that render nothing (not
// even a visible descendant): the subtrees a merged row leaves out.
func hiddenChildren(d *DOMNode) int {
	n := 0
	for _, c := range d.Children {
		if c.el.isTextSeg() || c.el.IsComment() {
			continue
		}
		if shown, kids := rendered(c.el); !shown && !kids {
			n++
		}
	}
	return n
}

// namedRoles are the roles whose accessible name the row shows when the
// element has no text of its own: controls and labelled things, where the
// name is what an agent looks for. A container's name is computed from
// the text of the rows under it and would only repeat them.
var namedRoles = map[string]bool{
	qui.RoleButton: true, qui.RoleLink: true, qui.RoleTextbox: true, qui.RoleTextarea: true,
	qui.RoleCheckbox: true, qui.RoleRadio: true, qui.RoleCombobox: true, qui.RoleSlider: true,
	qui.RoleTab: true, qui.RoleMenuitem: true, qui.RoleImage: true, qui.RoleHeading: true,
	qui.RoleDialog: true, "switch": true,
}
