package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// The fragment tree (RFC 0006 §4.1, P4.0a): the immutable output of
// layout that geometry, painting, hit testing and accessibility read,
// as Blink's PhysicalBoxFragment and FragmentItems are. A box fragment
// stands for an element's box; inline content is a list of items (line
// boxes and, per line, the box of each inline element on it).
//
// For now the tree is produced from the widget layout (an adapter): the
// consumers move to it first, then the layout that produces it is
// replaced (4.0d) and the per-element widgets go (4.0e).

// BoxFragment is an element's box: its border box in window coordinates
// (before transforms), its border widths, its child box fragments and,
// when it holds inline content, the items of its lines.
type BoxFragment struct {
	Node     *El
	Rect     qui.Rect
	Border   qui.Insets
	Children []*BoxFragment
	Items    []FragmentItem
	parent   *BoxFragment
}

// FragmentItemKind is a FragmentItem's kind (Blink's kLine / kBox).
type FragmentItemKind uint8

const (
	// ItemLine is a line box.
	ItemLine FragmentItemKind = iota
	// ItemBox is an inline element's box on one line.
	ItemBox
)

// FragmentItem is one line box, or one inline element's box on a line,
// in window coordinates.
type FragmentItem struct {
	Kind FragmentItemKind
	Rect qui.Rect
	Node *El // the inline element (ItemBox)
	Line int // the line's index within its box
}

// FragmentTree is the fragment tree of one document (or El subtree) with
// an index from elements to their fragments.
type FragmentTree struct {
	Root  *BoxFragment
	boxes map[*El][]*BoxFragment
	items map[*El][]FragmentItem
	owner map[*El]*BoxFragment // the box an inline element's items belong to
}

// BuildFragmentTree produces the fragment tree of root's laid-out
// subtree.
func BuildFragmentTree(root *El) *FragmentTree {
	t := &FragmentTree{boxes: map[*El][]*BoxFragment{}, items: map[*El][]FragmentItem{}, owner: map[*El]*BoxFragment{}}
	t.Root = t.box(root, nil)
	t.walk(root, t.Root)
	return t
}

func (t *FragmentTree) box(e *El, parent *BoxFragment) *BoxFragment {
	f := &BoxFragment{Node: e, Rect: physicalBounds(e), parent: parent}
	if cs := e.lastCS; cs != nil {
		f.Border, _, _ = boxEdges(cs)
		f.Border = cs.physicalInsets(f.Border)
	}
	t.boxes[e] = append(t.boxes[e], f)
	if parent != nil {
		parent.Children = append(parent.Children, f)
	}
	return f
}

// walk visits w's widget children, attaching element boxes to the
// nearest enclosing fragment and inline content to it as items.
func (t *FragmentTree) walk(w qui.Widget, cur *BoxFragment) {
	for _, c := range childWidgets(w) {
		switch c := c.(type) {
		case *El:
			if c.DisplayNone() {
				continue
			}
			f := t.box(c, cur)
			t.walk(c, f)
		case *widgets.InlineBox:
			t.inlineItems(c, cur)
			t.walk(c, cur)
		default:
			t.walk(c, cur)
		}
	}
}

func (t *FragmentTree) inlineItems(ib *widgets.InlineBox, cur *BoxFragment) {
	toWindow := func(r qui.Rect) qui.Rect {
		p := qui.LocalPointToWindow(ib, qui.Point{X: ib.Bounds().X + r.X, Y: ib.Bounds().Y + r.Y})
		return qui.Rect{X: p.X, Y: p.Y, W: r.W, H: r.H}
	}
	base := 0
	for _, it := range cur.Items {
		if it.Kind == ItemLine {
			base++
		}
	}
	for li, line := range ib.LineFragments() {
		cur.Items = append(cur.Items, FragmentItem{Kind: ItemLine, Rect: toWindow(line.Rect), Line: base + li})
		for _, sp := range line.Spans {
			el, ok := sp.Source.(*El)
			if !ok || el == nil {
				continue
			}
			it := FragmentItem{Kind: ItemBox, Rect: toWindow(sp.Rect), Node: el, Line: base + li}
			cur.Items = append(cur.Items, it)
			t.items[el] = append(t.items[el], it)
			t.owner[el] = cur
		}
	}
}

// Boxes returns e's box fragments (none for an inline element laid out
// in a line, or an element without a box).
func (t *FragmentTree) Boxes(e *El) []*BoxFragment { return t.boxes[e] }

// ClientRects returns e's border boxes in window coordinates, one per
// fragment (cssom-view §getClientRects): an inline element's box on
// each line it spans; transforms are not applied.
func (t *FragmentTree) ClientRects(e *El) []qui.Rect {
	if bs := t.boxes[e]; len(bs) > 0 {
		out := make([]qui.Rect, len(bs))
		for i, b := range bs {
			out[i] = b.Rect
		}
		return out
	}
	var out []qui.Rect
	for _, it := range t.items[e] {
		out = append(out, it.Rect)
	}
	return out
}

// HasFragments reports whether e produced any fragment.
func (t *FragmentTree) HasFragments(e *El) bool {
	return len(t.boxes[e]) > 0 || len(t.items[e]) > 0
}

// OffsetParent is e's offsetParent (cssom-view §offsetParent): the
// nearest ancestor that is positioned, or (for a static element) a td,
// th or table, else the body; nil for the root, the body, a fixed
// element or an element without a box.
func (t *FragmentTree) OffsetParent(e *El) *El {
	if !t.HasFragments(e) || e.ParentEl() == nil || isDocumentBody(e) {
		return nil
	}
	cs := e.lastCS
	if cs != nil && cs.Position == "fixed" {
		return nil
	}
	static := cs == nil || cs.Position == "" || cs.Position == "static"
	var body *El
	for p := e.ParentEl(); p != nil; p = p.ParentEl() {
		pcs := p.lastCS
		if pcs != nil && pcs.Position != "" && pcs.Position != "static" {
			return p
		}
		if pcs != nil && (pcs.Transform != nil || pcs.Filter != nil) {
			return p // a containing block for positioned descendants
		}
		switch lowerTag(p) {
		case "td", "th", "table":
			if static {
				return p
			}
		case "body":
			if isDocumentBody(p) {
				body = p
			}
		}
	}
	return body
}

// OffsetRect is e's border box relative to its offsetParent's padding
// edge (cssom-view §offsetTop), or to the document when the offsetParent
// is the body or absent; the document origin is docOrigin in window
// coordinates.
func (t *FragmentTree) OffsetRect(e *El, docOrigin qui.Point) qui.Rect {
	rs := t.ClientRects(e)
	if len(rs) == 0 {
		return qui.Rect{}
	}
	r := rs[0]
	if cs := e.lastCS; cs != nil && cs.Position == "sticky" && len(t.boxes[e]) > 0 {
		// The sticky offset moves the box itself (cssom-view uses the
		// stuck position).
		ib := qui.InteractionBoundsOf(e)
		r.X, r.Y = ib.X, ib.Y
	}
	if len(t.boxes[e]) == 0 {
		// An inline element: the first fragment's position, the union's
		// size.
		u := rs[0]
		for _, x := range rs[1:] {
			u = u.Union(x)
		}
		r.W, r.H = u.W, u.H
	}
	p := t.OffsetParent(e)
	if p == nil || isDocumentBody(p) {
		r.X -= docOrigin.X
		r.Y -= docOrigin.Y
		return r
	}
	if bs := t.boxes[p]; len(bs) > 0 {
		pb := bs[0]
		r.X -= pb.Rect.X + pb.Border.Left
		r.Y -= pb.Rect.Y + pb.Border.Top
	} else if prs := t.ClientRects(p); len(prs) > 0 {
		r.X -= prs[0].X
		r.Y -= prs[0].Y
	}
	return r
}

// childWidgets lists a widget's children (none for a leaf) — including
// a scroll container's content (widgets.ScrollView lists it through
// ChildList), so boxes inside overflow:auto elements get fragments.
func childWidgets(w qui.Widget) []qui.Widget {
	if c, ok := w.(interface{ Children() []qui.Widget }); ok {
		return c.Children()
	}
	if c, ok := w.(interface{ ChildList() []qui.Widget }); ok {
		return c.ChildList()
	}
	return nil
}

func lowerTag(e *El) string { return strings.ToLower(e.Tag()) }

// isDocumentBody reports the document's body: a body child of the root.
func isDocumentBody(e *El) bool {
	p := e.ParentEl()
	return lowerTag(e) == "body" && p != nil && p.ParentEl() == nil
}

// HasBox reports whether e has a box fragment in root's fragment tree —
// len(BuildFragmentTree(root).Boxes(e)) > 0 — without building the tree:
// e is reached from root through widget parents and neither it nor an
// element between them is display: none. A script reading the geometry
// of an element with a box of its own (getBoundingClientRect) needs no
// fragment tree, and building one of the whole document on each read —
// a video page's comment script reads a rect for every comment it lays
// out, between frames that moved others — was a twentieth of a video
// page's allocations. Chromium likewise reads the box's geometry from
// its LayoutObject (Element::GetBoundingClientRect).
func HasBox(root, e *El) bool {
	if e == nil || root == nil {
		return false
	}
	for w := qui.Widget(e); w != nil; w = w.Parent() {
		if w == qui.Widget(root) {
			return true
		}
		if el, ok := w.(*El); ok && el.DisplayNone() {
			return false
		}
		if p := w.Parent(); p != nil && !hasChild(p, w) {
			return false
		}
	}
	return false
}

func hasChild(p, c qui.Widget) bool {
	for _, k := range childWidgets(p) {
		if k == c {
			return true
		}
	}
	return false
}
