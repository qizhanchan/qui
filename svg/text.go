package svg

import (
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/internal/typeset"
	"github.com/qizhanchan/qui/internal/vraster"
)

// SVG text layout (SVG 2 § 11, with Chrome's choices): characters are
// collected from <text>, <tspan>, <tref>, <a> and <textPath> with their
// position lists (x, y, dx, dy, rotate — the innermost element's value
// wins, and a rotate list's last value carries on); runs sharing a font
// are shaped; glyphs are placed character by character, anchored per
// text chunk, stretched by textLength, set along a path for <textPath>,
// shifted by dominant-baseline / alignment-baseline / baseline-shift
// (Blink's arithmetic), and drawn as paths with the text's paints and
// decorations.

// tbox is a text content element as layout sees it.
type tbox struct {
	n                *node
	s                *cstyle
	parent           *tbox
	textLength       float64
	hasLength        bool
	spacingAndGlyphs bool
	first, last      int // its characters [first, last)
	path             *tpath
	decorated        bool // text-decoration declared on this element
}

// tpath is a text path: the segments of all its subpaths (the moveto
// jumps between them have no length), user space.
type tpath struct {
	segs   [][2]vraster.Point
	cum    []float64 // distance at each segment's start
	length float64
	start  float64
}

type tchar struct {
	r      rune
	box    *tbox
	x, y   float64
	hasX   bool
	hasY   bool
	dx, dy float64
	rot    float64
	hasRot bool
	// layout results
	glyphs        []typeset.ShapedGlyph
	advance       float64
	px, py        float64 // the glyph origin (user space) on the text position line
	angle         float64 // degrees: rotate plus a text path's tangent
	hidden        bool
	scaleX        float64 // lengthAdjust=spacingAndGlyphs
	vertical      bool
	upright       bool
	uprightAscent float64
	baseline      float64 // offset of the alphabetic baseline below the position
}

type textLayout struct {
	b       *builder
	chars   []tchar
	boxes   []*tbox
	metricC map[*cstyle]typeset.LineMetrics
}

func (b *builder) collectText(n *node, s *cstyle, parent *tbox, tl *textLayout, lastSpace *bool) *tbox {
	box := &tbox{n: n, s: s, parent: parent, first: len(tl.chars)}
	if v, ok := n.attr("textLength"); ok {
		if l, ok := parseLength(v); ok && l.v > 0 { // zero: Chrome leaves the text alone
			box.textLength, box.hasLength = b.lc(s).resolve(l, axisX), true
		}
	}
	box.spacingAndGlyphs = strings.TrimSpace(n.attrOr("lengthAdjust", "")) == "spacingAndGlyphs"
	box.decorated = decorationLines(n) != ""
	tl.boxes = append(tl.boxes, box)
	for _, k := range n.kids {
		if k.name == "" {
			text := k.text
			if s.preserveSpace {
				text = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(text)
			} else {
				text = strings.NewReplacer("\r\n", "", "\n", "", "\r", "", "\t", " ").Replace(text)
			}
			for _, r := range text {
				if !s.preserveSpace && r == ' ' {
					if *lastSpace {
						continue
					}
					*lastSpace = true
				} else {
					*lastSpace = false
				}
				tl.chars = append(tl.chars, tchar{r: r, box: box})
			}
			continue
		}
		if k.name[0] == '!' || !conditionsPass(k) {
			continue
		}
		switch k.name {
		case "tspan", "a":
			ks := computeStyle(s, k)
			if ks.displayNone {
				continue
			}
			b.collectText(k, &ks, box, tl, lastSpace)
		case "textPath":
			if inPath(box) != nil {
				continue // no nested text paths
			}
			ks := computeStyle(s, k)
			if ks.displayNone {
				continue
			}
			tp := b.textPathGeometry(k, &ks)
			if tp == nil {
				continue
			}
			kb := b.collectText(k, &ks, box, tl, lastSpace)
			kb.path = tp
		}
		// <tref> was dropped by SVG 2 and Chrome: it renders nothing.
	}
	box.last = len(tl.chars)
	// Position lists apply to the element's characters in order; values a
	// descendant already set win (it was collected first).
	xs := b.lengthList(n, "x", axisX, s)
	ys := b.lengthList(n, "y", axisY, s)
	dxs := b.lengthList(n, "dx", axisX, s)
	dys := b.lengthList(n, "dy", axisY, s)
	var rots []float64
	if v, ok := n.attr("rotate"); ok {
		if r, ok := parseNumbers(v); ok {
			rots = r // a list in error is ignored as a whole
		}
	}
	if n.name == "textPath" {
		xs, ys = nil, nil // a text path places its characters itself
	}
	chars := tl.chars[box.first:box.last]
	for i := range chars {
		c := &chars[i]
		if i < len(xs) && !c.hasX {
			c.x, c.hasX = xs[i], true
		}
		if i < len(ys) && !c.hasY {
			c.y, c.hasY = ys[i], true
		}
		if i < len(dxs) && c.dx == 0 {
			c.dx = dxs[i]
		}
		if i < len(dys) && c.dy == 0 {
			c.dy = dys[i]
		}
		if len(rots) > 0 && !c.hasRot {
			r := rots[len(rots)-1]
			if i < len(rots) {
				r = rots[i]
			}
			c.rot, c.hasRot = r, true
		}
	}
	return box
}

func (b *builder) lengthList(n *node, name string, ax axis, s *cstyle) []float64 {
	v, ok := n.attr(name)
	if !ok {
		return nil
	}
	var out []float64
	for _, p := range splitList(v) {
		l, ok := parseLength(p)
		if !ok {
			return out
		}
		out = append(out, b.lc(s).resolve(l, ax))
	}
	return out
}

// textPathGeometry flattens what a <textPath> follows: its path
// attribute, else the referenced <path> or basic shape (with its
// transform).
func (b *builder) textPathGeometry(n *node, s *cstyle) *tpath {
	var vp *vraster.Path
	m := identity
	authorLen := 0.0 // the path's pathLength: startOffset is in its units
	if d, ok := n.attr("path"); ok {
		sp, _ := ParsePath(d)
		if sp != nil && len(sp.Commands) > 0 {
			vp = sp.toVPath()
		}
	} else if id, ok := hrefFragment(n.href()); ok {
		ref := b.d.ids[id]
		if ref == nil {
			return nil
		}
		if ref.name != "path" { // Chrome follows <path> elements only
			return nil
		}
		rs := b.domStyle(ref)
		vp, _ = b.shapePath(rs, ref)
		m = b.transformOf(ref, rs, nil)
		if v, ok := ref.attr("pathLength"); ok {
			if pl, ok := parseNumber(v); ok && pl > 0 {
				authorLen = pl
			}
		}
	}
	if vp == nil || vp.Empty() {
		return nil
	}
	if strings.TrimSpace(n.attrOr("side", "left")) == "right" {
		vp = reversePath(vp)
	}
	t := &tpath{}
	for _, pl := range vp.Flatten(m, 0.01) {
		pts := pl.Pts
		if pl.Closed && len(pts) > 0 {
			pts = append(pts, pts[0])
		}
		for i := 1; i < len(pts); i++ {
			if l := pts[i].Sub(pts[i-1]).Len(); l > 0 {
				t.segs = append(t.segs, [2]vraster.Point{pts[i-1], pts[i]})
				t.cum = append(t.cum, t.length)
				t.length += l
			}
		}
	}
	if len(t.segs) == 0 {
		return nil
	}
	if v, ok := n.attr("startOffset"); ok {
		if l, ok := parseLength(v); ok {
			if l.u == uPercent {
				t.start = t.length * l.v / 100
			} else {
				t.start = b.lc(s).resolve(l, axisX)
				if authorLen > 0 {
					t.start *= t.length / authorLen
				}
			}
		}
	}
	return t
}

// at is the point and tangent angle (radians) at distance d.
func (t *tpath) at(d float64) (vraster.Point, float64) {
	i := 0
	for i < len(t.segs)-1 && t.cum[i+1] <= d {
		i++
	}
	a, b := t.segs[i][0], t.segs[i][1]
	seg := b.Sub(a).Len()
	f := 0.0
	if seg > 0 {
		f = (d - t.cum[i]) / seg
	}
	return a.Lerp(b, f), math.Atan2(b.Y-a.Y, b.X-a.X)
}

func reversePath(p *vraster.Path) *vraster.Path {
	out := &vraster.Path{}
	for _, pl := range p.Flatten(identity, 0.01) {
		pts := pl.Pts
		if len(pts) == 0 {
			continue
		}
		out.MoveTo(pts[len(pts)-1].X, pts[len(pts)-1].Y)
		for i := len(pts) - 2; i >= 0; i-- {
			out.LineTo(pts[i].X, pts[i].Y)
		}
		if pl.Closed {
			out.Close()
		}
	}
	return out
}

var genericFamilies sync.Map // keyword → family

// SetGenericFontFamilies maps the CSS generic family keywords (serif,
// sans-serif, monospace, cursive, fantasy, …) to font families, like a
// browser's font settings; an unmapped generic draws with the default
// face.
func SetGenericFontFamilies(m map[string]string) {
	genericFamilies.Clear()
	for k, v := range m {
		genericFamilies.Store(strings.ToLower(k), v)
	}
}

func fontOf(s *cstyle) qui.Font {
	f := qui.Font{Size: float32(s.fontSize), Weight: qui.FontWeight(s.fontWeight), Italic: s.fontStyle == "italic" || s.fontStyle == "oblique"}
	for i, fam := range splitTopLevel(s.fontFamily, ',') {
		fam = strings.Trim(strings.TrimSpace(fam), `"'`)
		if g, ok := genericFamilies.Load(strings.ToLower(fam)); ok {
			fam = g.(string)
		}
		if i == 0 {
			f.Family = fam
		} else if fam != "" {
			f.Fallbacks = append(f.Fallbacks, fam)
		}
	}
	if s.fontVariant == "small-caps" {
		f.Features = append(f.Features, "smcp")
	}
	if s.fontKerning == "none" {
		f.Features = append(f.Features, "kern=0")
	}
	for _, ft := range splitTopLevel(s.fontFeatureSettings, ',') {
		parts := strings.Fields(strings.TrimSpace(ft))
		if len(parts) == 0 || parts[0] == "normal" {
			continue
		}
		val := "1"
		if len(parts) > 1 {
			switch parts[1] {
			case "on":
				val = "1"
			case "off":
				val = "0"
			default:
				val = parts[1]
			}
		}
		f.Features = append(f.Features, strings.Trim(parts[0], `"'`)+"="+val)
	}
	for _, v := range splitTopLevel(s.fontVariationSettings, ',') {
		parts := strings.Fields(strings.TrimSpace(v))
		if len(parts) != 2 {
			continue
		}
		val, ok := parseNumber(parts[1])
		if !ok {
			continue
		}
		if f.Variations == nil {
			f.Variations = map[string]float32{}
		}
		f.Variations[strings.Trim(parts[0], `"'`)] = float32(val)
	}
	return f
}

// fontKey groups characters that shape together.
func fontKey(f qui.Font, ls, ws float32) string {
	var b strings.Builder
	b.WriteString(f.Family)
	for _, fb := range f.Fallbacks {
		b.WriteString("," + fb)
	}
	b.WriteString("|" + fmtNum(f.Size) + "|" + fmtNum(float32(f.Weight)))
	if f.Italic {
		b.WriteString("|i")
	}
	b.WriteString("|" + strings.Join(f.Features, ","))
	for k, v := range f.Variations {
		b.WriteString("|" + k + "=" + fmtNum(v))
	}
	b.WriteString("|" + fmtNum(ls) + "|" + fmtNum(ws))
	return b.String()
}

func isVertical(s *cstyle) bool {
	switch s.writingMode {
	case "tb", "tb-rl", "vertical-rl", "vertical-lr":
		return true
	}
	return false
}

// uprightInVertical reports characters set upright in vertical text
// (text-orientation: mixed): wide East Asian scripts.
func uprightInVertical(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		(r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef)
}

// baselineAscent is Blink's FontMetrics::FixedAscent: how far below the
// top of the em box a baseline lies.
func baselineAscent(m typeset.LineMetrics, baseline string) float64 {
	asc, h := float64(m.Ascent), float64(m.Ascent+m.Descent)
	switch baseline {
	case "central":
		return h / 2
	case "middle":
		xh := float64(m.XHeight)
		if !m.HasXHeight {
			xh = asc * 0.5
		}
		return asc - xh/2
	case "mathematical":
		return asc * 0.5
	case "hanging":
		return asc * 0.2
	case "text-before-edge", "before-edge", "text-top":
		return 0
	case "text-after-edge", "after-edge", "ideographic", "text-bottom":
		return h
	}
	return asc // alphabetic
}

// dominantOf is the dominant baseline keyword in effect.
func dominantOf(s *cstyle) string {
	switch s.dominantBaseline {
	case "", "auto", "use-script", "no-change", "reset-size":
		if isVertical(s) {
			return "central"
		}
		return "alphabetic"
	}
	return s.dominantBaseline
}

func alignmentOf(s *cstyle) string {
	switch s.alignBaseline {
	case "", "auto", "baseline":
		return dominantOf(s)
	}
	return s.alignBaseline
}

func (tl *textLayout) metrics(s *cstyle) typeset.LineMetrics {
	if m, ok := tl.metricC[s]; ok {
		return m
	}
	if tl.metricC == nil {
		tl.metricC = map[*cstyle]typeset.LineMetrics{}
	}
	m := typeset.FontLineMetrics(fontOf(s))
	tl.metricC[s] = m
	return m
}

// baselineShiftProp is a box's own baseline-shift, downward positive.
func (tl *textLayout) baselineShiftProp(bx *tbox) float64 {
	v := strings.TrimSpace(bx.s.baselineShift)
	switch v {
	case "", "baseline", "0":
		return 0
	case "sub":
		m := tl.metrics(bx.s)
		return float64(m.Ascent+m.Descent) / 2
	case "super":
		m := tl.metrics(bx.s)
		return -float64(m.Ascent+m.Descent) / 2
	}
	l, ok := parseLength(v)
	if !ok {
		return 0
	}
	if l.u == uPercent {
		return -bx.s.fontSize * l.v / 100
	}
	return -tl.b.lc(bx.s).resolve(l, axisY)
}

// baselineOffset is how far below the text position the alphabetic
// baseline of a character in box bx lies (Blink's inline box alignment
// for SVG text).
func (tl *textLayout) baselineOffset(bx *tbox, root *tbox) float64 {
	mb := tl.metrics(bx.s)
	off := float64(mb.Ascent) - baselineAscent(mb, dominantOf(root.s))
	alignShift := func(x *tbox, m typeset.LineMetrics) float64 {
		return baselineAscent(m, dominantOf(x.s)) - baselineAscent(m, alignmentOf(x.s))
	}
	for x := bx; x != nil; x = x.parent {
		off += tl.baselineShiftProp(x)
	}
	// the shifts telescope down the box stack; the root's own shift stays
	return off + alignShift(bx, mb)
}

// shapedRun is a run of characters shaped together, with its characters
// in visual order.
type shapedRun struct {
	start, end int
	visual     []int
}

// layout shapes and positions the characters.
func (tl *textLayout) layout(root *tbox) {
	chars := tl.chars
	var runs []shapedRun
	for i := 0; i < len(chars); {
		s := chars[i].box.s
		f := fontOf(s)
		ls := float32(tl.b.lc(s).resolve(s.letterSpacing, axisX))
		ws := float32(tl.b.lc(s).resolve(s.wordSpacing, axisX))
		key := fontKey(f, ls, ws)
		rtl := s.direction == "rtl"
		// Chrome shapes each element's text on its own: kerning and
		// ligatures do not cross a <tspan> boundary.
		j := i + 1
		for j < len(chars) && chars[j].box == chars[i].box && !chars[j].hasX && !chars[j].hasY {
			t := chars[j].box.s
			if t != s {
				tf := fontOf(t)
				if fontKey(tf, float32(tl.b.lc(t).resolve(t.letterSpacing, axisX)), float32(tl.b.lc(t).resolve(t.wordSpacing, axisX))) != key || (t.direction == "rtl") != rtl {
					break
				}
			}
			j++
		}
		runes := make([]rune, j-i)
		for k := range runes {
			runes[k] = chars[i+k].r
		}
		f.LetterSpacing, f.WordSpacing = ls, ws
		run := shapedRun{start: i, end: j}
		seen := map[int]bool{}
		for _, g := range typeset.ShapeGlyphs(runes, f, rtl) {
			k := i + g.Cluster
			if k >= j {
				continue
			}
			chars[k].glyphs = append(chars[k].glyphs, g)
			chars[k].advance += float64(g.Advance)
			if !seen[k] {
				seen[k] = true
				run.visual = append(run.visual, k)
			}
		}
		runs = append(runs, run)
		i = j
	}
	for i := range chars {
		c := &chars[i]
		c.scaleX = 1
		c.vertical = isVertical(c.box.s)
		c.angle = c.rot
		c.baseline = tl.baselineOffset(c.box, root)
		if c.vertical {
			c.upright = uprightInVertical(c.r)
			if c.upright {
				m := tl.metrics(c.box.s)
				c.advance = float64(m.Ascent + m.Descent)
				c.uprightAscent = float64(m.Ascent)
			}
		}
	}
	// The pen walks each segment — a shaping run cut where an absolute
	// position starts a new chunk — in the shaper's visual order, so
	// right-to-left text runs leftwards from where it starts.
	// dx / dy accumulate in logical order; the advance walks visual order.
	var penX, penY float64
	chunkStart := 0
	var chunks []textChunk
	anchorX, anchorY := 0.0, 0.0
	for _, run := range runs {
		for a := run.start; a < run.end; {
			z := a + 1
			for z < run.end && !chars[z].hasX && !chars[z].hasY {
				z++
			}
			if c := &chars[a]; c.hasX || c.hasY {
				if c.hasX {
					penX = c.x
				}
				if c.hasY {
					penY = c.y
				}
				// an anchored chunk starts at an absolute position in the
				// inline direction (SVG 2 § 11.8.3)
				if c.vertical && c.hasY || !c.vertical && c.hasX || a == 0 {
					if a > chunkStart {
						chunks = append(chunks, textChunk{chunkStart, a, anchorX, anchorY})
					}
					chunkStart = a
					anchorX, anchorY = penX+c.dx, penY+c.dy
				}
			} else if a == 0 {
				anchorX, anchorY = penX+c.dx, penY+c.dy
			}
			var sdx, sdy float64
			offX := make([]float64, z-a)
			offY := make([]float64, z-a)
			for k := a; k < z; k++ {
				sdx += chars[k].dx
				sdy += chars[k].dy
				offX[k-a], offY[k-a] = sdx, sdy
			}
			walk := 0.0
			placed := make([]bool, z-a)
			for _, k := range run.visual {
				if k < a || k >= z {
					continue
				}
				c := &chars[k]
				if c.vertical {
					c.px, c.py = penX+offX[k-a], penY+walk+offY[k-a]
				} else {
					c.px, c.py = penX+walk+offX[k-a], penY+offY[k-a]
				}
				walk += c.advance
				placed[k-a] = true
			}
			for k := a; k < z; k++ { // characters without a glyph of their own
				if !placed[k-a] {
					chars[k].px, chars[k].py = penX+offX[k-a], penY+offY[k-a]
				}
			}
			if chars[a].vertical {
				penX, penY = penX+sdx, penY+walk+sdy
			} else {
				penX, penY = penX+walk+sdx, penY+sdy
			}
			a = z
		}
	}
	chunks = append(chunks, textChunk{chunkStart, len(chars), anchorX, anchorY})
	for _, bx := range tl.boxes {
		if bx.hasLength && bx.path == nil {
			tl.applyTextLength(bx)
		}
	}
	for _, ch := range chunks {
		tl.anchor(ch)
	}
	for _, bx := range tl.boxes {
		if bx.path != nil {
			tl.placeOnPath(bx)
		}
	}
}

func (tl *textLayout) applyTextLength(bx *tbox) {
	chars := tl.chars[bx.first:bx.last]
	if len(chars) == 0 {
		return
	}
	first, last := chars[0], chars[len(chars)-1]
	vert := first.vertical
	start, end := first.px, last.px+last.advance
	if vert {
		start, end = first.py, last.py+last.advance
	}
	actual := end - start
	delta := bx.textLength - actual
	if bx.spacingAndGlyphs {
		if actual <= 0 {
			return
		}
		k := bx.textLength / actual
		for i := range chars {
			c := &chars[i]
			if vert {
				c.py = start + (c.py-start)*k
			} else {
				c.px = start + (c.px-start)*k
				c.scaleX *= k
			}
			c.advance *= k
		}
	} else if n := len(chars); n > 1 {
		step := delta / float64(n-1)
		for i := range chars {
			if vert {
				chars[i].py += step * float64(i)
			} else {
				chars[i].px += step * float64(i)
			}
		}
	} else {
		return
	}
	// what follows in the same chunk moves too
	for i := bx.last; i < len(tl.chars); i++ {
		c := &tl.chars[i]
		if c.hasX && !vert || c.hasY && vert {
			break
		}
		if vert {
			c.py += delta
		} else {
			c.px += delta
		}
	}
}

// textChunk is a run of characters anchored together, and its anchor
// point: where the pen stood when the chunk began.
type textChunk struct {
	a, z   int
	ax, ay float64
}

func (tl *textLayout) anchor(ch textChunk) {
	if ch.a >= ch.z {
		return
	}
	chars := tl.chars[ch.a:ch.z]
	first := chars[0]
	if inPath(first.box) != nil {
		return // a text path anchors along the path
	}
	vert := first.vertical
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, c := range chars {
		p := c.px
		if vert {
			p = c.py
		}
		lo, hi = math.Min(lo, p), math.Max(hi, p+c.advance)
	}
	// Chrome aligns the chunk's extent — not its first character — with
	// the anchor point (it matters when dx moves glyphs backwards).
	at := ch.ax
	if vert {
		at = ch.ay
	}
	s := first.box.s
	rtl := s.direction == "rtl"
	var shift float64
	switch {
	case s.textAnchor == "middle":
		shift = at - (lo+hi)/2
	case s.textAnchor == "end" && !rtl, s.textAnchor == "start" && rtl:
		shift = at - hi
	default:
		shift = at - lo
	}
	for i := range chars {
		if vert {
			chars[i].py += shift
		} else {
			chars[i].px += shift
		}
	}
}

func inPath(bx *tbox) *tbox {
	for x := bx; x != nil; x = x.parent {
		if x.path != nil {
			return x
		}
	}
	return nil
}

// placeOnPath sets a text path's characters along it: the glyph's middle
// at its advance position, rotated to the tangent; characters whose
// middle falls off the path are hidden.
func (tl *textLayout) placeOnPath(bx *tbox) {
	chars := tl.chars[bx.first:bx.last]
	if len(chars) == 0 {
		return
	}
	t := bx.path
	origin := chars[0].px - chars[0].dx
	width := 0.0
	for _, c := range chars {
		width = math.Max(width, c.px-origin+c.advance)
	}
	start := t.start
	switch bx.s.textAnchor {
	case "middle":
		start -= width / 2
	case "end":
		start -= width
	}
	baseY := chars[0].py - chars[0].dy
	for i := range chars {
		c := &chars[i]
		along := start + (c.px - origin)
		mid := along + c.advance/2
		if mid < 0 || mid > t.length {
			c.hidden = true
			continue
		}
		p, ang := t.at(mid)
		perp := c.py - baseY
		ca, sa := math.Cos(ang), math.Sin(ang)
		c.px = p.X - ca*c.advance/2 - sa*perp
		c.py = p.Y - sa*c.advance/2 + ca*perp
		c.angle = c.rot + ang*180/math.Pi
	}
}

// glyphTransform maps glyph space (origin on the alphabetic baseline at
// the pen, y down) to user space.
func (c *tchar) glyphTransform() affine {
	m := vraster.Translate(c.px, c.py)
	if c.angle != 0 {
		m = m.Mul(vraster.Rotate(c.angle * math.Pi / 180))
	}
	if c.vertical {
		if c.upright {
			// upright: centered on the vertical line, the em box from
			// the pen down (its alphabetic baseline an ascent below)
			adv := 0.0
			for _, g := range c.glyphs {
				adv += float64(g.Advance)
			}
			return m.Mul(vraster.Translate(-adv/2, c.uprightAscent))
		}
		m = m.Mul(vraster.Rotate(math.Pi / 2))
	}
	if c.scaleX != 1 && c.scaleX != 0 {
		m = m.Mul(vraster.ScaleXY(c.scaleX, 1))
	}
	return m.Mul(vraster.Translate(0, c.baseline))
}

// appendGlyphs appends a character's glyph outlines.
func (c *tchar) appendGlyphs(out *vraster.Path) {
	if c.hidden {
		return
	}
	m := c.glyphTransform()
	x := 0.0
	for gi := range c.glyphs {
		g := &c.glyphs[gi]
		gm := m.Mul(vraster.Translate(x, 0))
		g.Outline(func(op typeset.OutlineOp, pts []float32) {
			p := func(i int) vraster.Point {
				return gm.Apply(vraster.Point{X: float64(pts[2*i]), Y: float64(pts[2*i+1])})
			}
			switch op {
			case typeset.OutlineMove:
				q := p(0)
				out.MoveTo(q.X, q.Y)
			case typeset.OutlineLine:
				q := p(0)
				out.LineTo(q.X, q.Y)
			case typeset.OutlineQuad:
				a, b := p(0), p(1)
				out.QuadTo(a.X, a.Y, b.X, b.Y)
			case typeset.OutlineCubic:
				a, b, d := p(0), p(1), p(2)
				out.CubicTo(a.X, a.Y, b.X, b.Y, d.X, d.Y)
			case typeset.OutlineClose:
				out.Close()
			}
		})
		x += float64(g.Advance)
	}
}

// cell is a character's em box in user space (for bounding boxes).
func (tl *textLayout) cell(c *tchar) vraster.Rect {
	m := tl.metrics(c.box.s)
	adv := c.advance
	if c.scaleX != 1 && c.scaleX != 0 {
		adv /= c.scaleX
	}
	r := vraster.Rect{X0: 0, Y0: -float64(m.Ascent), X1: adv, Y1: float64(m.Descent)}
	if c.vertical && c.upright {
		r = vraster.Rect{X0: 0, Y0: -float64(m.Ascent), X1: adv, Y1: float64(m.Descent)}
	}
	return r.Transform(c.glyphTransform())
}

// buildLayout collects and lays out a <text>.
func (b *builder) buildLayout(n *node, s *cstyle) *textLayout {
	tl := &textLayout{b: b}
	last := true // leading spaces are dropped
	root := b.collectText(n, s, nil, tl, &last)
	if !s.preserveSpace {
		for len(tl.chars) > 0 && tl.chars[len(tl.chars)-1].r == ' ' {
			tl.chars = tl.chars[:len(tl.chars)-1]
		}
		for _, bx := range tl.boxes {
			bx.last = min(bx.last, len(tl.chars))
			bx.first = min(bx.first, bx.last)
		}
	}
	if len(tl.chars) == 0 {
		return nil
	}
	// text-decoration propagates from ancestors outside the text too,
	// drawn with their paints
	for p := n.parent; p != nil; p = p.parent {
		if decorationLines(p) != "" {
			tl.boxes = append(tl.boxes, &tbox{n: p, s: b.domStyle(p), first: 0, last: len(tl.chars), decorated: true})
		}
	}
	tl.layout(root)
	return tl
}

// text builds a <text> element as painted glyph paths.
func (b *builder) text(n *node, s *cstyle, ctx *paintCtx) rnode {
	tl := b.buildLayout(n, s)
	if tl == nil {
		return nil
	}
	var bb vraster.Rect
	has := false
	for i := range tl.chars {
		c := &tl.chars[i]
		if c.hidden {
			continue
		}
		r := tl.cell(c)
		if !has {
			bb, has = r, true
		} else {
			bb = unionRect(bb, r)
		}
	}
	if !has {
		return nil
	}
	g := &rgroup{m: identity, opacity: 1}
	deco := tl.decorations()
	for _, d := range deco {
		if d.kind != "line-through" {
			g.kids = append(g.kids, b.decorationPath(d, bb, ctx))
		}
	}
	for i := 0; i < len(tl.chars); {
		st := tl.chars[i].box.s
		j := i + 1
		for j < len(tl.chars) && tl.chars[j].box.s == st {
			j++
		}
		if st.visible {
			path := &vraster.Path{}
			for k := i; k < j; k++ {
				tl.chars[k].appendGlyphs(path)
			}
			if !path.Empty() {
				p := &rpath{path: path, rule: st.fillRule, order: st.paintOrder, bb: bb, vb: path.Bounds()}
				p.fill = b.resolvePaint(st.fill, st, 0, bb, true, ctx, true)
				if p.fill != nil {
					p.fill.paint.Opacity *= float32(st.fillOpacity)
				}
				if sk := b.strokeOf(st, n, path, bb, ctx); sk != nil {
					p.stroke = sk
					p.vb = strokeBounds(p.vb, sk)
				}
				g.kids = append(g.kids, p)
			}
		}
		i = j
	}
	for _, d := range deco {
		if d.kind == "line-through" {
			g.kids = append(g.kids, b.decorationPath(d, bb, ctx))
		}
	}
	g.finish()
	g.bb, g.hasBB = bb, true
	return g
}

// decorationLines is the valid text-decoration lines an element declares
// ("" for none or an invalid value): space-separated keywords, with the
// shorthand's style and color parts allowed.
func decorationLines(n *node) string {
	d, ok := n.decl["text-decoration"]
	if !ok {
		d, ok = n.decl["text-decoration-line"]
	}
	if !ok {
		return ""
	}
	var lines []string
	for _, w := range strings.Fields(strings.ToLower(d.value)) {
		switch w {
		case "underline", "overline", "line-through":
			lines = append(lines, w)
		case "none", "blink", "solid", "double", "dotted", "dashed", "wavy":
		default:
			if _, ok := parseColor(w); !ok && w != "currentcolor" {
				return ""
			}
		}
	}
	return strings.Join(lines, " ")
}

type decoLine struct {
	kind string
	box  *tbox // the element that declared it: its paints
	path *vraster.Path
}

// decorations builds the lines of every text-decoration: under each
// character of the declaring element, in its glyph frame (so rotated and
// path-placed text gets per-glyph segments), from the font's metrics.
func (tl *textLayout) decorations() []decoLine {
	var out []decoLine
	for _, bx := range tl.boxes {
		if !bx.decorated {
			continue
		}
		for _, kind := range []string{"underline", "overline", "line-through"} {
			if !strings.Contains(" "+decorationLines(bx.n)+" ", " "+kind+" ") {
				continue
			}
			m := tl.metrics(bx.s)
			thick := float64(m.UnderlineThickness)
			if !m.HasUnderline || thick <= 0 {
				thick = bx.s.fontSize / 12
			}
			var top float64 // glyph space, y down from the baseline
			switch kind {
			case "underline":
				pos := float64(m.UnderlinePosition)
				if !m.HasUnderline {
					pos = -float64(m.Descent) / 2
				}
				top = -pos
			case "overline":
				top = -float64(m.Ascent)
			case "line-through":
				if m.HasStrikeLine {
					thick = float64(m.StrikethroughThickness)
					top = -float64(m.StrikethroughPosition)
				} else {
					xh := float64(m.XHeight)
					if !m.HasXHeight {
						xh = float64(m.Ascent) / 2
					}
					top = -xh/2 - thick/2
				}
			}
			p := &vraster.Path{}
			for i := bx.first; i < bx.last; i++ {
				c := &tl.chars[i]
				if c.hidden || !c.box.s.visible {
					continue
				}
				adv := c.advance
				if c.scaleX != 1 && c.scaleX != 0 {
					adv /= c.scaleX
				}
				gm := c.glyphTransform()
				q := [4]vraster.Point{gm.Apply(vraster.Point{X: 0, Y: top}), gm.Apply(vraster.Point{X: adv, Y: top}),
					gm.Apply(vraster.Point{X: adv, Y: top + thick}), gm.Apply(vraster.Point{X: 0, Y: top + thick})}
				p.MoveTo(q[0].X, q[0].Y)
				p.LineTo(q[1].X, q[1].Y)
				p.LineTo(q[2].X, q[2].Y)
				p.LineTo(q[3].X, q[3].Y)
				p.Close()
			}
			if !p.Empty() {
				out = append(out, decoLine{kind: kind, box: bx, path: p})
			}
		}
	}
	return out
}

func (b *builder) decorationPath(d decoLine, bb vraster.Rect, ctx *paintCtx) rnode {
	st := d.box.s
	p := &rpath{path: d.path, order: st.paintOrder, bb: bb, vb: d.path.Bounds()}
	p.fill = b.resolvePaint(st.fill, st, 0, bb, true, ctx, true)
	if p.fill != nil {
		p.fill.paint.Opacity *= float32(st.fillOpacity)
	}
	if sk := b.strokeOf(st, d.box.n, d.path, bb, ctx); sk != nil {
		p.stroke = sk
		p.vb = strokeBounds(p.vb, sk)
	}
	return p
}

// textPath is a text element's glyphs as one path (for clip paths).
func (b *builder) textPath(n *node, s *cstyle) *vraster.Path {
	tl := b.buildLayout(n, s)
	out := &vraster.Path{}
	if tl == nil {
		return out
	}
	for i := range tl.chars {
		if tl.chars[i].box.s.visible {
			tl.chars[i].appendGlyphs(out)
		}
	}
	return out
}

// fontUnit is the size of a font-relative unit of s's font: the x-height
// (ex), the advance of "0" (ch) and of "水" (ic), the cap height (cap) and
// the normal line height (lh).
func fontUnit(s *cstyle, size float64, u unit) float64 {
	if s == nil || size <= 0 {
		switch u {
		case uEx, uCh:
			return size / 2
		case uLh:
			return size * 1.2
		case uCap:
			return size * 0.7
		}
		return size
	}
	f := fontOf(s)
	f.Size = float32(size)
	m := typeset.FontLineMetrics(f)
	switch u {
	case uEx:
		if m.HasXHeight {
			return float64(m.XHeight)
		}
		return size / 2
	case uCap:
		if m.HasCapHeight {
			return float64(m.CapHeight)
		}
		return size * 0.7
	case uCh:
		if _, adv := qui.TextOutline("0", f, 0, 0); adv > 0 {
			return float64(adv)
		}
		return size / 2
	case uIc:
		if _, adv := qui.TextOutline("水", f, 0, 0); adv > 0 {
			return float64(adv)
		}
		return size
	case uLh:
		if m.Ascent+m.Descent > 0 {
			return float64(m.Ascent + m.Descent)
		}
		return size * 1.2
	}
	return size
}
