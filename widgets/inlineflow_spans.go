package widgets

import . "github.com/qizhanchan/qui"

// Inline elements inside an InlineBox (CSS 2.1 § 9.2.2 inline boxes): a
// span groups the runs and atomic boxes added between OpenSpan and
// CloseSpan. Its horizontal margin + border + padding take inline space at
// its first and last fragment (glued to the content, never a break of
// their own); its background and border paint behind every line fragment
// it covers, extending vertically past the text's content area by the
// vertical padding + border without affecting line height; and it can
// restyle its text while the pointer is over it (CSS :hover on a link).

// InlineSpanStyle is an inline element's box decoration.
type InlineSpanStyle struct {
	Hyphenate bool
	NoWrap    bool // white-space: nowrap; descendants share one unbreakable group
	// BackgroundImage paints the sliced background of a wrapping inline.
	// Its positioning area is the unbroken strip of all line fragments.
	BackgroundImage func(Rect) Shader
	Background      Color
	Border          Insets // widths
	BorderColor     Color
	Radius          float32
	Padding         Insets
	Margin          Insets // only Left / Right take effect
	// LineHeightScale is the span's CSS line-height (a multiple of the
	// font size) for its runs; 0 inherits the enclosing one, < 0 is
	// normal.
	LineHeightScale float32
	Font            Font // font of the inline box, including when it only contains replaced content
	// BaselineShift raises (+) or lowers (-) the span's content (CSS
	// vertical-align: super / sub / <length>); nested shifts add up.
	BaselineShift float32
	// Source identifies the element (comparable; a pointer).
	Source any
	// Hover, when set, restyles the span's text while the pointer is over
	// any of its fragments.
	Hover *InlineSpanHover
	// State supplies retained focus/press styling without changing inline geometry.
	State func() *InlineSpanHover
}

// InlineSpanHover is the text restyle of a hovered span.
type InlineSpanHover struct {
	HasColor      bool
	Color         Color
	HasDeco       bool
	Decoration    TextDecoration
	DecoPaint     DecorationPaint
	Background    Color // replaces the span background when authored
	HasBackground bool
}

type inlineSpanRec struct {
	style  InlineSpanStyle
	parent int32
	shift  float32 // cumulative baseline shift
	lh     float32 // effective line-height scale (0 = the box's)
	parts  int     // len(parts) when it opened, start edge included
}

// Reserve makes room for about parts more runs / edges and spans more
// inline elements, so a box filled from a long run of elements (a code
// block's thousand token spans) does not regrow its slices as it goes.
func (b *InlineBox) Reserve(parts, spans int) {
	if n := len(b.parts) + parts; n > cap(b.parts) {
		b.parts = append(make([]inlinePart, 0, n), b.parts...)
	}
	if n := len(b.spans) + spans; n > cap(b.spans) {
		b.spans = append(make([]inlineSpanRec, 0, n), b.spans...)
	}
}

// Compact gives back the room a filled box did not use, when that is a
// good part of it (a part is 300 bytes: a code block's run reserved for
// two parts an element and used one kept megabytes of nothing).
func (b *InlineBox) Compact() {
	if n := len(b.parts); cap(b.parts)-n > 16 && cap(b.parts) > n+n/4 {
		b.parts = append(make([]inlinePart, 0, n), b.parts...)
	}
	if n := len(b.spans); cap(b.spans)-n > 16 && cap(b.spans) > n+n/4 {
		b.spans = append(make([]inlineSpanRec, 0, n), b.spans...)
	}
}

// OpenSpan starts an inline element; content added until the matching
// CloseSpan belongs to it. It returns the span's id (> 0).
func (b *InlineBox) OpenSpan(st InlineSpanStyle) int32 {
	parent := b.curSpan()
	shift, lh := st.BaselineShift, st.LineHeightScale
	if parent > 0 {
		shift += b.spans[parent-1].shift
		if lh == 0 {
			lh = b.spans[parent-1].lh
		}
	}
	b.spans = append(b.spans, inlineSpanRec{style: st, parent: parent, shift: shift, lh: lh})
	id := int32(len(b.spans))
	b.spanStack = append(b.spanStack, id)
	if w := st.Margin.Left + st.Border.Left + st.Padding.Left; w > 0 {
		b.parts = append(b.parts, inlinePart{inset: w, span: id})
	}
	b.spans[id-1].parts = len(b.parts)
	b.haveLay, b.haveFit = false, false
	b.resetRunCache()
	b.InvalidateLayout()
	return id
}

// CloseSpan ends the innermost open span.
func (b *InlineBox) CloseSpan() {
	n := len(b.spanStack)
	if n == 0 {
		return
	}
	id := b.spanStack[n-1]
	b.spanStack = b.spanStack[:n-1]
	rec := b.spans[id-1]
	st := rec.style
	if len(b.parts) == rec.parts && st.Font.Size > 0 {
		// An empty inline element still has an inline box: its strut
		// (font, line-height, baseline shift) takes part in the line's
		// height (CSS 2.1 §10.8), as a zero-width placeholder.
		b.parts = append(b.parts, inlinePart{strut: true, span: id, font: st.Font, lh: rec.lh, shift: rec.shift})
	}
	if w := st.Margin.Right + st.Border.Right + st.Padding.Right; w > 0 {
		b.parts = append(b.parts, inlinePart{inset: w, insetEnd: true, span: id})
	}
	b.haveLay, b.haveFit = false, false
	b.resetRunCache()
	b.InvalidateLayout()
}

func (b *InlineBox) curSpan() int32 {
	if n := len(b.spanStack); n > 0 {
		return b.spanStack[n-1]
	}
	return 0
}

func (b *InlineBox) curLineHeight() float32 {
	if id := b.curSpan(); id > 0 {
		return b.spans[id-1].lh
	}
	return 0
}

func (b *InlineBox) curShift() float32 {
	if id := b.curSpan(); id > 0 {
		return b.spans[id-1].shift
	}
	return 0
}

// SpanSourceAt returns the Source of the innermost span under window
// point p (nil, false when p is on no span).
func (b *InlineBox) SpanSourceAt(p Point) (any, bool) {
	id := b.spanAt(p)
	if id == 0 {
		return nil, false
	}
	return b.spans[id-1].style.Source, true
}

// SpanRects returns the border boxes of the span with this Source, one per
// line fragment, in the same coordinate space as Bounds (an element's
// client rects).
func (b *InlineBox) SpanRects(source any) []Rect {
	for i := range b.spans {
		if b.spans[i].style.Source == source {
			rects := b.spanLineRects()
			origin := b.Bounds()
			var out []Rect
			for _, lr := range rects {
				if r, ok := lr[int32(i+1)]; ok {
					r.X += origin.X
					r.Y += origin.Y
					out = append(out, r)
				}
			}
			return out
		}
	}
	return nil
}

func (b *InlineBox) spanAt(p Point) int32 {
	if len(b.spans) == 0 {
		return 0
	}
	origin := b.Bounds()
	lp := Point{X: p.X - origin.X, Y: p.Y - origin.Y}
	for _, line := range b.layout.Lines {
		if lp.Y < line.Y || lp.Y >= line.Y+line.Height {
			continue
		}
		for _, f := range line.Frags {
			if f.Span != 0 && lp.X >= f.Rect.X && lp.X < f.Rect.X+f.Rect.W {
				return f.Span
			}
		}
	}
	return 0
}

// inSpan reports whether span id lies inside (or is) span anc.
func (b *InlineBox) inSpan(id, anc int32) bool {
	for id > 0 {
		if id == anc {
			return true
		}
		id = b.spans[id-1].parent
	}
	return false
}

// hoverSpanFor returns the outermost span with a Hover style containing
// id (CSS: every hovered ancestor matches :hover; the outermost link is
// the one that restyles).
func (b *InlineBox) hoverSpanFor(id int32) int32 {
	var found int32
	for id > 0 {
		if b.spans[id-1].style.Hover != nil {
			found = id
		}
		id = b.spans[id-1].parent
	}
	return found
}

// Handle tracks the hovered span (for InlineSpanHover); it never consumes
// the event.
func (b *InlineBox) Handle(event Event) bool {
	if me, ok := event.(MouseEvent); ok && len(b.spans) > 0 {
		var h int32
		switch me.Type() {
		case EventMouseMove, EventMouseEnter:
			h = b.hoverSpanFor(b.spanAt(Point{X: me.X, Y: me.Y}))
		}
		if h != b.hoverSpan {
			b.hoverSpan = h
			b.Invalidate()
		}
	}
	return b.Container.Handle(event)
}

// spanLineRects computes, per line, the border box of every span present
// on it (local coordinates relative to the box's content origin).
func (b *InlineBox) spanLineRects() []map[int32]Rect {
	n := int32(len(b.spans))
	first := make([]int, n+1)
	last := make([]int, n+1)
	for i := range first {
		first[i] = -1
	}
	out := make([]map[int32]Rect, len(b.layout.Lines))
	for li, line := range b.layout.Lines {
		var m map[int32]Rect
		for _, f := range line.Frags {
			if f.Span == 0 {
				continue
			}
			r := f.Rect
			if r.H <= 0 {
				r.Y = line.Baseline - line.InkAscent
				r.H = line.InkAscent + line.InkDescent
			}
			for id := f.Span; id > 0; id = b.spans[id-1].parent {
				if m == nil {
					m = map[int32]Rect{}
				}
				if cur, ok := m[id]; ok {
					m[id] = cur.Union(r)
				} else {
					m[id] = r
				}
				if first[id] < 0 {
					first[id] = li
				}
				last[id] = li
			}
		}
		out[li] = m
	}
	// Extend each span by its padding + border; children (higher ids)
	// first so a parent's box covers its children's.
	for li := range out {
		m := out[li]
		for id := n; id >= 1; id-- {
			r, ok := m[id]
			if !ok {
				continue
			}
			st := b.spans[id-1].style
			r.Y -= st.Padding.Top + st.Border.Top
			r.H += st.Padding.Vertical() + st.Border.Vertical()
			if first[id] == li {
				d := st.Padding.Left + st.Border.Left
				r.X -= d
				r.W += d
			}
			if last[id] == li {
				r.W += st.Padding.Right + st.Border.Right
			}
			m[id] = r
			if p := b.spans[id-1].parent; p > 0 {
				if pr, ok := m[p]; ok {
					m[p] = pr.Union(r)
				}
			}
		}
	}
	// Remember which edges each line fragment owns, for borders.
	b.spanFirst, b.spanLast = first, last
	return out
}

// drawSpans paints span backgrounds and borders (outer spans first).
func (b *InlineBox) drawSpans(canvas Canvas, origin Rect) {
	if len(b.spans) == 0 {
		return
	}
	decorated := false
	for i := range b.spans {
		st := &b.spans[i].style
		if st.BackgroundImage != nil || st.Background.A > 0 || (st.BorderColor.A > 0 && st.Border != (Insets{})) ||
			(st.Hover != nil && (st.Hover.HasBackground || st.Hover.Background.A > 0)) || st.State != nil {
			decorated = true
			break
		}
	}
	if !decorated {
		return
	}
	lines := b.spanLineRects()
	images := map[int32]Shader{}
	imageOffset := map[int32]float32{}
	for i, span := range b.spans {
		if span.style.BackgroundImage == nil {
			continue
		}
		id := int32(i + 1)
		var strip Rect
		for _, line := range lines {
			if r, ok := line[id]; ok {
				strip.W += r.W
				strip.H = max(strip.H, r.H)
			}
		}
		images[id] = span.style.BackgroundImage(strip)
	}
	for li, m := range lines {
		for id := int32(1); id <= int32(len(b.spans)); id++ {
			r, ok := m[id]
			if !ok {
				continue
			}
			st := b.spans[id-1].style
			r.X += origin.X
			r.Y += origin.Y
			bg := st.Background
			if hv := b.spanState(id); hv != nil && (hv.HasBackground || hv.Background.A > 0) {
				bg = hv.Background
			}
			if bg.A > 0 {
				if st.Radius > 0 {
					canvas.FillRoundedRect(r, st.Radius, bg)
				} else {
					canvas.FillRect(r, bg)
				}
			}
			if image := images[id]; image != nil {
				var shape Shape = ShapeRect(r)
				if st.Radius > 0 {
					shape = ShapeRRect{Rect: r, Radius: st.Radius}
				}
				canvas.DrawShape(shape, Paint{Shader: inlineImageSlice{image, r.X - imageOffset[id], r.Y}, AntiAlias: true})
				imageOffset[id] += r.W
			}
			if st.BorderColor.A == 0 || st.Border == (Insets{}) {
				continue
			}
			bc := st.BorderColor
			if w := st.Border.Top; st.Radius > 0 && w > 0 && st.Border.Bottom == w && st.Border.Left == w && st.Border.Right == w && b.spanFirst[id] == li && b.spanLast[id] == li {
				canvas.StrokeRoundedRect(Rect{X: r.X + w/2, Y: r.Y + w/2, W: max(0, r.W-w), H: max(0, r.H-w)}, max(0, st.Radius-w/2), bc, w)
				continue
			}
			if w := st.Border.Top; w > 0 {
				canvas.FillRect(Rect{X: r.X, Y: r.Y, W: r.W, H: w}, bc)
			}
			if w := st.Border.Bottom; w > 0 {
				canvas.FillRect(Rect{X: r.X, Y: r.Y + r.H - w, W: r.W, H: w}, bc)
			}
			if w := st.Border.Left; w > 0 && b.spanFirst[id] == li {
				canvas.FillRect(Rect{X: r.X, Y: r.Y, W: w, H: r.H}, bc)
			}
			if w := st.Border.Right; w > 0 && b.spanLast[id] == li {
				canvas.FillRect(Rect{X: r.X + r.W - w, Y: r.Y, W: w, H: r.H}, bc)
			}
		}
	}
}

type inlineImageSlice struct {
	image Shader
	x, y  float32
}

func (s inlineImageSlice) ColorAt(x, y float32) Color { return s.image.ColorAt(x-s.x, y-s.y) }

// hoverLayout returns the layout with the hovered span's text restyled.
func (b *InlineBox) spanState(id int32) *InlineSpanHover {
	st := b.spans[id-1].style
	if st.State != nil {
		if v := st.State(); v != nil {
			return v
		}
	}
	if b.hoverSpan != 0 && b.inSpan(id, b.hoverSpan) {
		return b.spans[b.hoverSpan-1].style.Hover
	}
	return nil
}

func (b *InlineBox) hoverLayout() InlineLayout {
	l := b.layout
	copied := false
	for li, line := range l.Lines {
		var frags []InlineFrag
		for i, f := range line.Frags {
			if f.Span == 0 {
				continue
			}
			hv := b.spanState(f.Span)
			if hv == nil || (!hv.HasColor && !hv.HasDeco) {
				continue
			}
			if !copied {
				l.Lines = append([]InlineLine(nil), l.Lines...)
				copied = true
			}
			if frags == nil {
				frags = append([]InlineFrag(nil), line.Frags...)
				l.Lines[li].Frags = frags
			}
			if hv.HasColor {
				frags[i].Color = hv.Color
			}
			if hv.HasDeco {
				frags[i].Decoration = hv.Decoration
				frags[i].DecorationPaint = hv.DecoPaint
			}
		}
	}
	return l
}

func (b *InlineBox) currentHyphenation() bool {
	if id := b.curSpan(); id > 0 {
		return b.spans[id-1].style.Hyphenate
	}
	return b.Hyphenate
}

// InlineLineFragment is one line of an InlineBox as fragments: the line
// box and each inline element's box on it (css-inline-3 §2.1), relative
// to the InlineBox's origin.
type InlineLineFragment struct {
	Rect  Rect
	Spans []InlineSpanFragment
}

// InlineSpanFragment is an inline element's box on one line, its
// padding and border included.
type InlineSpanFragment struct {
	Source any
	Rect   Rect
}

// LineFragments returns the laid-out lines with the inline element boxes
// on each, in source order of the elements.
func (b *InlineBox) LineFragments() []InlineLineFragment {
	rects := b.spanLineRects()
	out := make([]InlineLineFragment, len(b.layout.Lines))
	for li, line := range b.layout.Lines {
		x0, x1 := float32(0), float32(0)
		for i, f := range line.Frags {
			if i == 0 || f.Rect.X < x0 {
				x0 = f.Rect.X
			}
			x1 = max(x1, f.Rect.X+f.Rect.W)
		}
		lf := InlineLineFragment{Rect: Rect{X: x0, Y: line.Y, W: max(0, x1-x0), H: line.Height}}
		if li < len(rects) {
			for id := int32(1); id <= int32(len(b.spans)); id++ {
				if r, ok := rects[li][id]; ok {
					lf.Spans = append(lf.Spans, InlineSpanFragment{Source: b.spans[id-1].style.Source, Rect: r})
				}
			}
		}
		out[li] = lf
	}
	return out
}
