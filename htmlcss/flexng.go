package htmlcss

import (
	"sort"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui"
)

// CSS Flexible Box Layout (css-flexbox-1 §9), htmlcss's own engine (RFC
// 0006 P4 step 5, decision D1): one line solver for row / column, wrap /
// wrap-reverse, the reverse directions and RTL, read from the container's
// and items' computed styles. Blink's FlexLayoutAlgorithm and
// FlexibleBoxAlgorithm (BSD) are the structural reference; the code
// follows the spec text.

type cssFlex struct {
	el *El
	cs *ComputedStyle
	// the current layout's container cross size, for item percentages
	crossSize float32
	crossDef  bool
	// pctMain: percentages in the main axis resolve (the container's main
	// size is definite in the CSS sense, not just laid out)
	pctMain bool
}

// heightDefinite reports a container whose height does not depend on its
// content (a percentage height in the main axis of a column can resolve).
func (f cssFlex) heightDefinite() bool {
	st := f.el.Style()
	if st.Height > 0 || st.HeightSet || f.cs.HeightDefinite {
		return true
	}
	return (f.cs.Position == "absolute" || f.cs.Position == "fixed") && f.cs.HasTop && f.cs.HasBottom
}

type fItem struct {
	w  qui.Widget
	cs *ComputedStyle
	st *qui.Style

	grow, shrink float32
	order        int

	base, hypo, target float32 // border-box main sizes
	minMain, maxMain   float32
	frozen             bool

	cross float32 // border-box cross size

	// margins: main start / end, cross start / end (logical)
	m          [4]float32
	autoM      [4]bool
	mainPos    float32 // border-box main offset within the line's main axis
	crossPos   float32 // border-box cross offset within the line
	stretched  bool
	alignValue string
	// baseline is the item's first (or, for last-baseline alignment, last)
	// baseline offset from its border-box top; valid when baselineSet.
	baseline    float32
	baselineSet bool
	// baseEnd: its baseline-sharing group aligns at the line's cross end
	// (css-align-3 §9.2): a last baseline, or a first baseline whose block
	// flow starts at the cross end.
	baseEnd bool
}

type fLine struct {
	items      []*fItem
	cross      float32
	crossStart float32
}

func (f cssFlex) column() bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(f.cs.raw["flex-direction"])), "column")
}

func (f cssFlex) reverse() bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(f.cs.raw["flex-direction"])), "-reverse")
}

func (f cssFlex) wrapMode() string {
	v := strings.ToLower(strings.TrimSpace(f.cs.raw["flex-wrap"]))
	if v == "" {
		for _, p := range strings.Fields(strings.ToLower(f.cs.raw["flex-flow"])) {
			if p == "wrap" || p == "wrap-reverse" || p == "nowrap" {
				v = p
			}
		}
	}
	return v
}

func (f cssFlex) wraps() bool {
	w := f.wrapMode()
	return w == "wrap" || w == "wrap-reverse"
}

func (f cssFlex) fs() float32 { return max(f.cs.FontSize, 0) }

// gaps: the main-axis gap between items and the cross-axis gap between
// lines (column-gap / row-gap by direction; normal is 0).
func (f cssFlex) gaps(mainSize, crossSize float32, mainDef, crossDef bool) (mainGap, crossGap float32) {
	g := cssGrid{el: f.el, cs: f.cs}
	colGap := g.gap("column-gap", ifF(f.column(), crossSize, mainSize), ifB(f.column(), crossDef, mainDef))
	rowGap := g.gap("row-gap", ifF(f.column(), mainSize, crossSize), ifB(f.column(), mainDef, crossDef))
	if f.column() {
		return rowGap, colGap
	}
	return colGap, rowGap
}

func ifF(c bool, a, b float32) float32 {
	if c {
		return a
	}
	return b
}

func ifB(c bool, a, b bool) bool {
	if c {
		return a
	}
	return b
}

// items collects the in-flow flex items in order-modified document order.
func (f cssFlex) items(children []qui.Widget) []*fItem {
	var out []*fItem
	for _, w := range children {
		var cs *ComputedStyle
		if e, ok := w.(*El); ok {
			if e.displayNone {
				continue
			}
			if e.isTextSeg() {
				if strings.TrimSpace(e.text) == "" {
					continue
				}
				cs = f.cs
			} else {
				cs = e.lastCS
			}
		}
		if cs == nil {
			cs = &ComputedStyle{raw: map[string]string{}}
		}
		it := &fItem{w: w, cs: cs, st: w.Style(), grow: 0, shrink: 1}
		if it.st == nil {
			it.st = &qui.Style{}
		}
		if v, ok := cs.raw["flex-grow"]; ok {
			if g, err := strconv.ParseFloat(strings.TrimSpace(v), 32); err == nil && g >= 0 {
				it.grow = float32(g)
			}
		}
		if v, ok := cs.raw["flex-shrink"]; ok {
			if s, err := strconv.ParseFloat(strings.TrimSpace(v), 32); err == nil && s >= 0 {
				it.shrink = float32(s)
			}
		}
		if v, ok := cs.raw["order"]; ok {
			if o, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				it.order = o
			}
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].order < out[j].order })
	return out
}

// margins sets an item's logical margins (main start/end, cross start/end).
func (f cssFlex) margins(it *fItem, rtl bool) {
	m := it.st.Margin
	auto := [4]bool{it.st.MarginLeftAuto, it.st.MarginRightAuto, it.st.MarginTopAuto, it.st.MarginBottomAuto}
	l, r, t, b := m.Left, m.Right, m.Top, m.Bottom
	al, ar, at, ab := auto[0], auto[1], auto[2], auto[3]
	if rtl {
		l, r, al, ar = r, l, ar, al
	}
	if f.column() {
		it.m = [4]float32{t, b, l, r}
		it.autoM = [4]bool{at, ab, al, ar}
	} else {
		it.m = [4]float32{l, r, t, b}
		it.autoM = [4]bool{al, ar, at, ab}
	}
	if f.reverse() {
		it.m[0], it.m[1] = it.m[1], it.m[0]
		it.autoM[0], it.autoM[1] = it.autoM[1], it.autoM[0]
	}
}

// size helpers in the main / cross axes (border boxes).

func (f cssFlex) definiteMain(it *fItem, mainSize float32, mainDef bool) (float32, bool) {
	st := it.st
	if f.column() {
		if st.Height > 0 || st.HeightSet {
			return st.Height, true
		}
		if st.HeightPct > 0 && mainDef {
			return st.HeightPct*mainSize + st.PctExtra.H, true
		}
		return 0, false
	}
	if st.Width > 0 || st.WidthSet {
		return st.Width, true
	}
	if st.WidthPct > 0 && mainDef {
		return st.WidthPct*mainSize + st.PctExtra.W, true
	}
	return 0, false
}

func (f cssFlex) definiteCross(it *fItem, crossSize float32, crossDef bool) (float32, bool) {
	st := it.st
	if !f.column() {
		if st.Height > 0 || st.HeightSet {
			return st.Height, true
		}
		if st.HeightPct > 0 && crossDef {
			return st.HeightPct*crossSize + st.PctExtra.H, true
		}
		return 0, false
	}
	if st.Width > 0 || st.WidthSet {
		return st.Width, true
	}
	if st.WidthPct > 0 && crossDef {
		return st.WidthPct*crossSize + st.PctExtra.W, true
	}
	return 0, false
}

// minMaxMain resolves an item's min / max main sizes, percentages against
// a definite container main size (an indefinite one makes them auto /
// none).
func (f cssFlex) minMaxMain(it *fItem, mainSize float32, mainDef bool) (lo, hi float32) {
	st := it.st
	minP, maxP := "min-width", "max-width"
	lo, hi = st.MinWidth, st.MaxWidth
	extra := it.cs.Padding.Horizontal() + it.cs.borderExtentH()
	if f.column() {
		minP, maxP = "min-height", "max-height"
		lo, hi = st.MinHeight, st.MaxHeight
		extra = it.cs.Padding.Vertical() + it.cs.borderExtentV()
	}
	if it.cs.BoxSizing == "border-box" {
		extra = 0
	}
	pct := func(prop string) (float32, bool) {
		v, ok := it.cs.raw[prop]
		if !ok || !strings.Contains(v, "%") {
			return 0, false
		}
		px, frac, _, ok := parseLengthPct(v, it.cs.FontSize)
		if !ok {
			return 0, false
		}
		if !mainDef {
			return 0, true // against an indefinite size: min 0, max none
		}
		return px + frac*mainSize + extra, true
	}
	if v, ok := pct(minP); ok {
		lo = v
	}
	if v, ok := pct(maxP); ok && mainDef {
		hi = v
	}
	return
}

// autoMin reports a min main size of auto (absent or `auto`): only then
// does the automatic minimum apply (§4.5).
func (f cssFlex) autoMin(it *fItem) bool {
	p := "min-width"
	if f.column() {
		p = "min-height"
	}
	v, ok := it.cs.raw[p]
	return !ok || strings.EqualFold(strings.TrimSpace(v), "auto")
}

// pctMin reports a percentage min main size (which, resolved or not, is
// not auto: no automatic minimum applies).
func (f cssFlex) pctMin(it *fItem) bool {
	p := "min-width"
	if f.column() {
		p = "min-height"
	}
	return strings.Contains(it.cs.raw[p], "%")
}

func (f cssFlex) clampMain(it *fItem, v float32) float32 {
	if it.maxMain > 0 && v > it.maxMain {
		v = it.maxMain
	}
	// A border box is never smaller than its own padding + border.
	return max(v, it.minMain, f.mainInsets(it))
}

func (f cssFlex) clampCross(it *fItem, v float32) float32 {
	st := it.st
	if f.column() {
		v = clampW(st, v)
		if f.crossDef {
			if st.MaxWidthPct > 0 {
				v = min(v, st.MaxWidthPct*f.crossSize+st.PctExtra.W)
			}
			if st.MinWidthPct > 0 {
				v = max(v, st.MinWidthPct*f.crossSize+st.PctExtra.W)
			}
		}
		return v
	}
	v = clampH(st, v)
	if f.crossDef {
		if st.MaxHeightPct > 0 {
			v = min(v, st.MaxHeightPct*f.crossSize+st.PctExtra.H)
		}
		if st.MinHeightPct > 0 {
			v = max(v, st.MinHeightPct*f.crossSize+st.PctExtra.H)
		}
	}
	return v
}

// ratio is an item's preferred aspect ratio (width / height): its
// aspect-ratio, else a replaced element's natural ratio; 0 for none.
func (f cssFlex) ratio(it *fItem) float32 {
	if it.st.AspectRatio > 0 {
		return it.st.AspectRatio
	}
	if e, ok := it.w.(*El); ok && e.isImg() {
		if sz, ok := e.naturalImageSize(); ok && sz.W > 0 && sz.H > 0 {
			return sz.W / sz.H
		}
		if r, ok := e.naturalImageRatio(); ok {
			return r
		}
	}
	return 0
}

// transfer converts a border-box size on one axis to the other through
// the aspect ratio (applied to the content box).
func (f cssFlex) transfer(it *fItem, v float32, fromWidth bool) float32 {
	r := f.ratio(it)
	ins := it.st.ContentInsets()
	if fromWidth {
		return max(v-ins.Horizontal(), 0)/r + ins.Vertical()
	}
	return max(v-ins.Vertical(), 0)*r + ins.Horizontal()
}

// crossForMain lays an item out at a main size and returns its cross size
// (a row item's height at its width; a column item's width is its own).
func (f cssFlex) crossForMain(it *fItem, main, crossSize float32, crossDef bool) float32 {
	if v, ok := f.definiteCross(it, crossSize, crossDef); ok {
		return f.clampCross(it, v)
	}
	if f.ratio(it) > 0 && !(f.alignSelf(it) == "stretch" && crossDef && !f.wraps()) {
		// The cross size follows the used main size through the ratio.
		return f.clampCross(it, f.transfer(it, main, !f.column()))
	}
	if f.column() {
		return f.clampCross(it, f.columnItemWidth(it, crossSize, crossDef))
	}
	return f.clampCross(it, qui.MeasureChild(it.w, qui.Size{W: main}).H)
}

// columnItemWidth is a column item's width before stretching: its
// definite width, else fit-content in the container's width.
func (f cssFlex) columnItemWidth(it *fItem, crossSize float32, crossDef bool) float32 {
	if v, ok := f.definiteCross(it, crossSize, crossDef); ok {
		return v
	}
	avail := crossSize - it.m[2] - it.m[3]
	if f.alignSelf(it) == "stretch" && crossDef && !it.autoM[2] && !it.autoM[3] && !f.wraps() {
		return f.clampCross(it, avail)
	}
	mx := qui.MaxContentWidth(it.w)
	if !crossDef {
		return mx
	}
	return min(max(qui.MinContentWidth(it.w), avail), mx)
}

// contentMain is an item's max-content main size.
func (f cssFlex) contentMain(it *fItem, crossSize float32, crossDef bool) float32 {
	if f.ratio(it) > 0 {
		// A definite cross size transfers through the ratio (§9.2 3B); a
		// stretched item in a single-line container with a definite cross
		// size has one too.
		if v, ok := f.definiteCross(it, crossSize, crossDef); ok {
			return f.transfer(it, f.clampCross(it, v), f.column())
		}
		if f.alignSelf(it) == "stretch" && crossDef && !f.wraps() && !it.autoM[2] && !it.autoM[3] {
			return f.transfer(it, f.clampCross(it, crossSize-it.m[2]-it.m[3]), f.column())
		}
		// Otherwise the natural size, clamped by the cross min / max sizes
		// transferred through the ratio.
		var natural float32
		if f.column() {
			natural = qui.MeasureChild(it.w, qui.Size{}).H
		} else {
			natural = qui.MaxContentWidth(it.w)
		}
		st := it.st
		lo, hi := st.MinHeight, st.MaxHeight
		if f.column() {
			lo, hi = st.MinWidth, st.MaxWidth
		}
		if hi > 0 {
			natural = min(natural, f.transfer(it, hi, f.column()))
		}
		if lo > 0 {
			natural = max(natural, f.transfer(it, lo, f.column()))
		}
		return natural
	}
	if f.column() {
		w := f.columnItemWidth(it, crossSize, crossDef)
		return qui.MeasureChild(it.w, qui.Size{W: w}).H
	}
	return qui.MaxContentWidth(it.w)
}

// minContentMain is an item's min-content main size.
func (f cssFlex) minContentMain(it *fItem, crossSize float32, crossDef bool) float32 {
	if f.column() {
		return f.contentMain(it, crossSize, crossDef)
	}
	// The content's min-content size, not the specified width (that
	// caps it separately as the specified size suggestion).
	return qui.ContentMinWidth(it.w)
}

// alignSelf resolves align-self (auto → align-items; normal → stretch).
func (f cssFlex) alignSelf(it *fItem) string {
	if it.alignValue != "" {
		return it.alignValue
	}
	v := strings.ToLower(strings.TrimSpace(it.cs.raw["align-self"]))
	if it.cs == f.cs || v == "" || v == "auto" {
		v = strings.ToLower(strings.TrimSpace(f.cs.raw["align-items"]))
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "unsafe "), "safe ")
	if v == "" || v == "normal" {
		v = "stretch"
	}
	it.alignValue = v
	return v
}

// layout runs the flex layout algorithm for a content box of mainSize ×
// crossSize; the definite flags say which are known.
func (f cssFlex) layout(children []qui.Widget, mainSize, crossSize float32, mainDef, crossDef bool, rtl bool) ([]*fLine, float32, float32) {
	f.crossSize, f.crossDef = crossSize, crossDef
	pctMainDef := mainDef && (!f.column() || f.heightDefinite())
	items := f.items(children)
	mainGap, crossGap := f.gaps(mainSize, crossSize, mainDef, crossDef)
	// §9.2 line length; §9.3 base and hypothetical main sizes.
	for _, it := range items {
		f.margins(it, rtl)
		f.baseSizes(it, mainSize, crossSize, pctMainDef, crossDef)
	}
	// §9.3 step 5: the container's main size when indefinite.
	if !mainDef {
		var sum float32
		for i, it := range items {
			sum += it.hypo + it.m[0] + it.m[1]
			if i > 0 {
				sum += mainGap
			}
		}
		// The container's own min / max main size clamps it (§9.2).
		st := f.el.Style()
		lo, hi := st.MinWidth, st.MaxWidth
		ins := st.ContentInsets().Horizontal()
		if f.column() {
			lo, hi = st.MinHeight, st.MaxHeight
			ins = st.ContentInsets().Vertical()
		}
		// qui's 0 max means none; the computed value tells an explicit 0.
		maxProp := "max-width"
		if f.column() {
			maxProp = "max-height"
		}
		if v, ok := f.cs.raw[maxProp]; ok && hi == 0 {
			if px, ok := parseLength(v, f.fs(), 0); ok && px == 0 && !strings.Contains(v, "%") {
				hi, sum = 0, 0
			}
		}
		if hi > 0 {
			sum = min(sum, max(hi-ins, 0))
		}
		if lo > 0 {
			sum = max(sum, lo-ins)
		}
		mainSize = sum
	}
	// §9.3 step 5: collect lines.
	var lines []*fLine
	wrap := f.wrapMode() == "wrap" || f.wrapMode() == "wrap-reverse"
	cur := &fLine{}
	var used float32
	for _, it := range items {
		outer := it.hypo + it.m[0] + it.m[1]
		if wrap && len(cur.items) > 0 && used+mainGap+outer > mainSize+0.01 {
			lines = append(lines, cur)
			cur, used = &fLine{}, 0
		}
		if len(cur.items) > 0 {
			used += mainGap
		}
		used += outer
		cur.items = append(cur.items, it)
	}
	if len(cur.items) > 0 || len(lines) == 0 {
		lines = append(lines, cur)
	}
	// §9.7 resolve flexible lengths, per line.
	for _, ln := range lines {
		f.resolveFlexible(ln, mainSize, mainGap)
	}
	// §9.4 cross sizes.
	for _, ln := range lines {
		for _, it := range ln.items {
			it.cross = f.crossForMain(it, it.target, crossSize, crossDef)
		}
	}
	// §9.4 step 8: baseline-aligned items of a row share their line's
	// baselines; their extents above / below them size the line.
	for _, ln := range lines {
		for _, it := range ln.items {
			if f.baselineAligned(it) {
				f.itemBaseline(it, it.target)
			}
		}
	}
	single := !wrap
	for _, ln := range lines {
		if single && crossDef {
			ln.cross = crossSize
			continue
		}
		var firstA, firstD, lastA, lastD float32
		for _, it := range ln.items {
			ln.cross = max(ln.cross, it.cross+it.m[2]+it.m[3])
			if !it.baselineSet {
				continue
			}
			above := it.m[2] + it.baseline
			below := it.cross + it.m[3] - it.baseline
			if it.baseEnd {
				lastA, lastD = max(lastA, above), max(lastD, below)
			} else {
				firstA, firstD = max(firstA, above), max(firstD, below)
			}
		}
		ln.cross = max(ln.cross, firstA+firstD, lastA+lastD)
	}
	if single && !crossDef {
		// A single line clamps to the container's min / max cross size.
		st := f.el.Style()
		lo, hi := st.MinHeight, st.MaxHeight
		if f.column() {
			lo, hi = st.MinWidth, st.MaxWidth
		}
		lo = max(lo-f.crossInsets(), 0)
		if hi > 0 {
			hi = max(hi-f.crossInsets(), 0)
			lines[0].cross = min(lines[0].cross, hi)
		}
		lines[0].cross = max(lines[0].cross, lo)
	}
	// §9.6 align-content: stretch lines, then offsets.
	var total float32
	for i, ln := range lines {
		total += ln.cross
		if i > 0 {
			total += crossGap
		}
	}
	containerCross := crossSize
	if !crossDef {
		containerCross = total
	}
	start, gapOut := float32(0), crossGap
	if wrap {
		ac := strings.ToLower(strings.TrimSpace(f.cs.raw["align-content"]))
		free := containerCross - total
		if (ac == "" || ac == "normal" || ac == "stretch") && free > 0 {
			for _, ln := range lines {
				ln.cross += free / float32(len(lines))
			}
		} else {
			start, gapOut = contentOffsets(flexContentValue(ac, f.wrapMode() == "wrap-reverse"), free, len(lines), crossGap)
		}
	}
	pos := start
	for _, ln := range lines {
		ln.crossStart = pos
		pos += ln.cross + gapOut
	}
	// §9.4 step 11 stretch; §9.5 main-axis alignment; §9.6 cross-axis.
	for _, ln := range lines {
		for _, it := range ln.items {
			if f.alignSelf(it) == "stretch" && !it.autoM[2] && !it.autoM[3] {
				if _, ok := f.definiteCross(it, crossSize, crossDef); !ok {
					it.cross = f.clampCross(it, ln.cross-it.m[2]-it.m[3])
					it.stretched = true
				}
			}
		}
		f.alignMain(ln, mainSize, mainGap)
		f.alignCross(ln)
	}
	return lines, mainSize, containerCross
}

// mainInsets is an item's border + padding in the main axis.
// baseSizes sets an item's min / max main sizes, flex base size and
// hypothetical main size (§9.3 steps 3–4). False: the used flex basis is
// indefinite (content-sized: auto with no definite size, content, or a
// percentage against an indefinite main size).
func (f cssFlex) baseSizes(it *fItem, mainSize, crossSize float32, pctMainDef, crossDef bool) bool {
	// min / max main sizes; the automatic minimum (§4.5).
	it.minMain, it.maxMain = f.minMaxMain(it, mainSize, pctMainDef)
	basis := strings.ToLower(strings.TrimSpace(it.cs.raw["flex-basis"]))
	var base float32
	resolved := false
	switch basis {
	case "", "auto":
		if v, ok := f.definiteMain(it, mainSize, pctMainDef); ok {
			base, resolved = v, true
		}
	case "content", "max-content", "min-content", "fit-content":
	default:
		px, frac, hasPct, ok := parseLengthPct(basis, it.cs.FontSize)
		if ok && (!hasPct || pctMainDef) {
			base, resolved = px+frac*mainSize, true
			// flex-basis follows box-sizing like width.
			if it.cs.BoxSizing != "border-box" {
				if f.column() {
					base += it.cs.Padding.Vertical() + it.cs.borderExtentV()
				} else {
					base += it.cs.Padding.Horizontal() + it.cs.borderExtentH()
				}
			}
		}
	}
	if !resolved {
		base = f.contentMain(it, crossSize, crossDef)
	}
	it.base = base
	if it.minMain == 0 && f.autoMin(it) && !it.cs.OverflowScroll && !strings.Contains(it.cs.raw["overflow"], "hidden") && it.cs.rawIn("overflow-x") != "hidden" {
		// Content-based minimum: the min-content size, capped by a
		// definite specified size and the max size.
		auto := f.minContentMain(it, crossSize, crossDef)
		if v, ok := f.definiteMain(it, mainSize, pctMainDef); ok {
			auto = min(auto, v)
		}
		if it.maxMain > 0 {
			auto = min(auto, it.maxMain)
		}
		it.minMain = auto
	}
	it.hypo = f.clampMain(it, base)
	return resolved
}

func (f cssFlex) mainInsets(it *fItem) float32 {
	ins := it.st.ContentInsets()
	if f.column() {
		return ins.Vertical()
	}
	return ins.Horizontal()
}

func (f cssFlex) crossInsets() float32 {
	ins := f.el.Style().ContentInsets()
	if f.column() {
		return ins.Horizontal()
	}
	return ins.Vertical()
}

// flexContentValue maps align-content values to offsets along the line
// stacking order. Lines are laid out from the cross-start edge — the far
// (bottom / right) edge under wrap-reverse, which Apply mirrors — so
// flex-start / flex-end keep their sense and start / end (the writing
// mode's edges) swap when reversed.
func flexContentValue(v string, reversed bool) string {
	v = strings.TrimPrefix(strings.TrimPrefix(v, "unsafe "), "safe ")
	switch v {
	case "flex-start", "normal", "stretch":
		return "start"
	case "flex-end":
		return "end"
	case "start":
		if reversed {
			return "end"
		}
	case "end":
		if reversed {
			return "start"
		}
	}
	return v
}

// resolveFlexible is §9.7.
func (f cssFlex) resolveFlexible(ln *fLine, mainSize, gap float32) {
	items := ln.items
	var sumHypo float32
	for i, it := range items {
		sumHypo += it.hypo + it.m[0] + it.m[1]
		if i > 0 {
			sumHypo += gap
		}
	}
	gaps := gap * float32(max(len(items)-1, 0))
	grow := sumHypo < mainSize
	for _, it := range items {
		it.frozen = false
		it.target = it.base
		factor := it.shrink
		if grow {
			factor = it.grow
		}
		if factor == 0 || grow && it.base > it.hypo || !grow && it.base < it.hypo {
			it.target, it.frozen = it.hypo, true
		}
	}
	free := func() float32 {
		s := mainSize - gaps
		for _, it := range items {
			if it.frozen {
				s -= it.target + it.m[0] + it.m[1]
			} else {
				s -= it.base + it.m[0] + it.m[1]
			}
		}
		return s
	}
	initial := free()
	for iter := 0; iter <= len(items); iter++ {
		var open []*fItem
		var factorSum float32
		for _, it := range items {
			if !it.frozen {
				open = append(open, it)
				if grow {
					factorSum += it.grow
				} else {
					factorSum += it.shrink
				}
			}
		}
		if len(open) == 0 {
			break
		}
		rem := free()
		if factorSum < 1 {
			if v := initial * factorSum; flexAbs(v) < flexAbs(rem) {
				rem = v
			}
		}
		if grow {
			for _, it := range open {
				it.target = it.base
				if factorSum > 0 {
					it.target += rem * it.grow / factorSum
				}
			}
		} else {
			// The scaled shrink factor uses the inner (content-box) base
			// size (§9.7 step 4).
			var scaled float32
			inner := func(it *fItem) float32 { return max(it.base-f.mainInsets(it), 0) }
			for _, it := range open {
				scaled += it.shrink * inner(it)
			}
			for _, it := range open {
				it.target = it.base
				if scaled > 0 {
					it.target += rem * (it.shrink * inner(it) / scaled)
				}
			}
		}
		// Fix min / max violations.
		var violation float32
		adj := map[*fItem]float32{}
		for _, it := range open {
			c := f.clampMain(it, it.target)
			adj[it] = c - it.target
			violation += c - it.target
		}
		for _, it := range open {
			d := adj[it]
			switch {
			case flexAbs(violation) < 0.001:
				it.target += d
				it.frozen = true
			case violation > 0 && d > 0, violation < 0 && d < 0:
				it.target += d
				it.frozen = true
			default:
				it.target += d
			}
		}
		if flexAbs(violation) < 0.001 {
			break
		}
	}
	for _, it := range items {
		it.target = max(it.target, f.mainInsets(it))
	}
}

func flexAbs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// justifyValue maps justify-content to start / end measured from the
// main-start edge: flex-start / flex-end follow the flex direction, start
// / end the writing mode (so a reversed direction swaps them), left /
// right the physical sides (row only; a column treats them as start).
func (f cssFlex) justifyValue() string {
	v := strings.ToLower(strings.TrimSpace(f.cs.raw["justify-content"]))
	v = strings.TrimPrefix(strings.TrimPrefix(v, "unsafe "), "safe ")
	rtl := f.cs.Direction == "rtl"
	switch v {
	case "", "normal", "stretch", "flex-start":
		return "start"
	case "flex-end":
		return "end"
	case "left", "right":
		if f.column() {
			v = "start"
		} else {
			v = physicalToLogical(v, rtl)
		}
	}
	if (v == "start" || v == "end") && f.reverse() {
		if v == "start" {
			return "end"
		}
		return "start"
	}
	return v
}

// alignMain is §9.5: auto margins, then justify-content.
func (f cssFlex) alignMain(ln *fLine, mainSize, gap float32) {
	var used float32
	autos := 0
	for i, it := range ln.items {
		used += it.target + it.m[0] + it.m[1]
		if i > 0 {
			used += gap
		}
		if it.autoM[0] {
			autos++
		}
		if it.autoM[1] {
			autos++
		}
	}
	free := mainSize - used
	start, between := float32(0), gap
	autoShare := float32(0)
	if autos > 0 && free > 0 {
		autoShare = free / float32(autos)
	} else {
		start, between = contentOffsets(f.justifyValue(), free, len(ln.items), gap)
	}
	pos := start
	for i, it := range ln.items {
		if i > 0 {
			pos += between
		}
		if it.autoM[0] {
			pos += autoShare
		}
		pos += it.m[0]
		it.mainPos = pos
		pos += it.target + it.m[1]
		if it.autoM[1] {
			pos += autoShare
		}
	}
}

// alignCross is §9.6 for one line: auto margins, then align-self.
func (f cssFlex) alignCross(ln *fLine) {
	wrapRev := f.wrapMode() == "wrap-reverse"
	// The shared baselines: the largest margin-box ascent among first-
	// baseline items, and the largest descent below the last baseline
	// among last-baseline items.
	var firstA, lastD float32
	for _, it := range ln.items {
		if it.baselineSet && !it.autoM[2] && !it.autoM[3] {
			if it.baseEnd {
				lastD = max(lastD, it.cross+it.m[3]-it.baseline)
			} else {
				firstA = max(firstA, it.m[2]+it.baseline)
			}
		}
	}
	for _, it := range ln.items {
		if it.baselineSet && !it.autoM[2] && !it.autoM[3] {
			if it.baseEnd {
				it.crossPos = ln.cross - lastD - it.baseline
			} else {
				it.crossPos = firstA - it.baseline
			}
			continue
		}
		free := ln.cross - it.cross - it.m[2] - it.m[3]
		var off float32
		switch {
		case it.autoM[2] && it.autoM[3]:
			off = max(free, 0) / 2
		case it.autoM[2]:
			off = max(free, 0)
		case it.autoM[3]:
			off = 0
		default:
			off = crossAlignOffset(f.selfCrossAlign(it), free, wrapRev)
		}
		it.crossPos = off + it.m[2]
	}
}

// baselineAligned reports align-self: [first | last] baseline on an item
// that participates in baseline alignment (a row's item whose cross-axis
// margins are not auto).
func (f cssFlex) baselineAligned(it *fItem) bool {
	switch f.alignSelf(it) {
	case "baseline", "first baseline", "last baseline":
		return !it.autoM[2] && !it.autoM[3]
	}
	return false
}

func (f cssFlex) lastBaseline(it *fItem) bool { return f.alignSelf(it) == "last baseline" }

// itemBaseline lays the item out at its used size and reads its first (or
// last) baseline across the cross axis, as an offset from its border box's
// cross-start edge; an item without one in that axis gets a baseline
// synthesized from its border box (css-align-3 §9.1). The baseline's
// writing mode and sharing group follow css-align-3 §9.2 (Blink's
// baseline_utils): the item's own mode when its block axis is the cross
// axis, else an orthogonal one whose block flow starts at the cross start.
func (f cssFlex) itemBaseline(it *fItem, main float32) {
	col := f.column()
	r := qui.Rect{W: main, H: it.cross}
	if col {
		r = qui.Rect{W: it.cross, H: main}
	}
	it.w.Layout(r)
	// wrap-reverse puts the cross-start edge at the bottom (right) of the
	// line: baselines group against that edge.
	reversed := col && f.cs.Direction == "rtl"
	if f.wrapMode() == "wrap-reverse" {
		reversed = !reversed
	}
	it.baseline, it.baseEnd = alignmentBaseline(it.w, f.cs, col, reversed, f.lastBaseline(it), it.cross)
	it.baselineSet = true
}

// alignmentBaseline is a laid-out item's first (or last) baseline across
// an axis of its container's space — the y axis, or the x axis when
// alongX — as an offset from its border box's start edge in that axis
// (the right edge when reversed), and whether its baseline-sharing group
// aligns at the end edge. An item without a baseline in that axis gets
// one synthesized from its border box (css-align-3 §9.1). The baseline's
// writing mode and group follow css-align-3 §9.2 as Blink's
// baseline_utils does: the item's own mode when its block axis is that
// axis, else an orthogonal one whose block flow starts at the start edge.
func alignmentBaseline(w qui.Widget, containerCS *ComputedStyle, alongX, reversed, last bool, size float32) (b0 float32, endGroup bool) {
	container := containerCS.WritingMode
	own := container
	var ownCS *ComputedStyle
	if e, ok := w.(*El); ok && e.lastCS != nil {
		ownCS = e.lastCS
		own = ownCS.WritingMode
	}
	ownCentral, ownFlipped := ownCS.centralBaseline(), ownCS.flippedLines()
	bs := spaceMap(own, container).TransformPoint(qui.Point{Y: -1})
	along := bs.Y
	if alongX {
		along = bs.X
	}
	if reversed {
		along = -along
	}
	natural := along != 0
	startAtStart := !natural || along < 0
	found := false
	if natural {
		q := baseReq{last: last, alongX: alongX, central: ownCentral, flipped: ownFlipped}
		if b, ok := boxBaseline(w, 0, q); ok {
			bb := w.Bounds()
			if alongX {
				b0 = b - bb.X
				if reversed {
					b0 = bb.W - b0
				}
			} else {
				b0 = b - bb.Y
			}
			if e, isEl := w.(*El); isEl && e.lastCS != nil && (e.lastCS.OverflowClip || e.overflowScroll) {
				b0 = min(max(b0, 0), size) // a scroll container's baseline stays within its border box
			}
			found = true
		}
	}
	if !found {
		// Synthesized: the alphabetic baseline is the line-under edge (the
		// block-end, or the block-start of flipped lines: vertical-lr); a
		// vertical container's central baseline is the middle.
		flipped := natural && own == wmVerticalLR || !natural && alongX && !reversed && !container.vertical()
		fromStart := size
		switch {
		case containerCS.centralBaseline():
			fromStart = size / 2
		case flipped:
			fromStart = 0
		}
		b0 = fromStart
		if !startAtStart {
			b0 = size - fromStart
		}
	}
	return b0, startAtStart == last
}

// baselineItems picks the items the container's first and last baselines
// come from, and whether each is read as its last baseline (css-flexbox-1
// §8.5, as Blink's BaselineAccumulator does): the first line's start
// baseline-sharing group, else its end group, else the line's first item
// (its first baseline); the last line's end group, else its start group,
// else its last item (its last baseline). Lines are in cross order
// (wrap-reverse puts the last line first).
func (f cssFlex) baselineItems(lines []*fLine, wrapRev, rtl bool) (out [2]qui.Widget, last [2]bool) {
	if len(lines) == 0 {
		return
	}
	first, lastLn := lines[0], lines[len(lines)-1]
	if wrapRev {
		first, lastLn = lastLn, first
	}
	group := func(ln *fLine, end bool) *fItem {
		for _, it := range ln.items {
			if it.baselineSet && !it.autoM[2] && !it.autoM[3] && it.baseEnd == end {
				return it
			}
		}
		return nil
	}
	// The fallback item is the visually first (last) one on the line.
	startOf := func(it *fItem) float32 {
		if f.reverse() != (rtl && !f.column()) {
			return -it.mainPos
		}
		return it.mainPos
	}
	edge := func(ln *fLine, last bool) *fItem {
		var best *fItem
		for _, it := range ln.items {
			if best == nil || (startOf(it) < startOf(best)) != last && startOf(it) != startOf(best) {
				best = it
			}
		}
		return best
	}
	if it := group(first, false); it != nil {
		out[0], last[0] = it.w, f.lastBaseline(it)
	} else if it := group(first, true); it != nil {
		out[0], last[0] = it.w, f.lastBaseline(it)
	} else if it := edge(first, false); it != nil {
		out[0] = it.w
	}
	if it := group(lastLn, true); it != nil {
		out[1], last[1] = it.w, f.lastBaseline(it)
	} else if it := group(lastLn, false); it != nil {
		out[1], last[1] = it.w, f.lastBaseline(it)
	} else if it := edge(lastLn, true); it != nil {
		out[1], last[1] = it.w, true
	}
	return
}

// selfCrossAlign is the item's align-self with self-start / self-end
// resolved by its own writing mode and direction (css-align-3 §4.1)
// against the container's cross-start side.
func (f cssFlex) selfCrossAlign(it *fItem) string {
	a := f.alignSelf(it)
	if it.cs == nil || !strings.Contains(a, "self-") {
		return a
	}
	fx, fy := it.cs.selfStartFlips()
	flip := fy
	if f.column() {
		flip = fx != (f.cs.Direction == "rtl")
	}
	return selfSideIn(strings.TrimPrefix(strings.TrimPrefix(a, "unsafe "), "safe "), flip)
}

// crossAlignOffset is an item's cross-axis offset for an align-self value
// in a line with free space (css-align-3 §6.1 with the flexbox mappings):
// stretch / normal fall back to flex-start; flex-start / flex-end follow
// the cross direction (flipped by wrap-reverse); start / end, self-start /
// self-end follow the writing mode; baselines that cannot be shared (a
// column's items) fall back to start / end.
func crossAlignOffset(a string, free float32, wrapRev bool) float32 {
	a = strings.TrimPrefix(strings.TrimPrefix(a, "unsafe "), "safe ")
	switch a {
	case "center":
		return free / 2
	case "end", "self-end", "last baseline":
		return free
	case "start", "self-start", "baseline", "first baseline":
		return 0
	case "flex-end":
		if wrapRev {
			return 0
		}
		return free
	}
	// flex-start, stretch, normal
	if wrapRev {
		return free
	}
	return 0
}

// --- qui.Layout ---

func (f cssFlex) Apply(children []qui.Widget, bounds qui.Rect) {
	rtl := f.cs.Direction == "rtl"
	mainSize, crossSize := bounds.W, bounds.H
	if f.column() {
		mainSize, crossSize = bounds.H, bounds.W
	}
	lines, _, containerCross := f.layout(children, mainSize, crossSize, true, true, rtl)
	wrapRev := f.wrapMode() == "wrap-reverse"
	if items, last := f.baselineItems(lines, wrapRev, rtl); items != f.el.lay().baseItems || last != f.el.lay().baseItemLast {
		f.el.layMut().baseItems, f.el.layMut().baseItemLast = items, last
	}
	for _, ln := range lines {
		for _, it := range ln.items {
			main := it.mainPos
			if f.reverse() {
				main = mainSize - it.mainPos - it.target
			}
			cross := ln.crossStart + it.crossPos
			if wrapRev {
				cross = containerCross - ln.crossStart - ln.cross + it.crossPos
			}
			var r qui.Rect
			if f.column() {
				x := cross
				if rtl {
					x = crossSize - cross - it.cross
				}
				r = qui.Rect{X: bounds.X + x, Y: bounds.Y + main, W: it.cross, H: it.target}
			} else {
				x := main
				if rtl {
					x = mainSize - main - it.target
				}
				r = qui.Rect{X: bounds.X + x, Y: bounds.Y + cross, W: it.target, H: it.cross}
			}
			it.w.Layout(r)
		}
	}
}

// Measure reports the content size: a row's width shrinks to its items'
// max-content sum within avail, its height is the lines' cross size laid
// out at that width; a column's height is its items' sum.
func (f cssFlex) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	rtl := f.cs.Direction == "rtl"
	st := f.el.Style()
	if f.column() {
		hDef := st.Height > 0 || st.HeightSet
		h := avail.H
		if !hDef {
			h = 0
		}
		w := avail.W
		_, mainSize, cross := f.layout(children, h, w, hDef, w > 0, rtl)
		width := cross
		if w > 0 {
			width = w // a flex container fills its available width (scroll hosts size their content box from it)
		}
		return qui.Size{W: width, H: mainSize}
	}
	w := avail.W
	if w <= 0 {
		w = f.MaxContentWidth(children)
	}
	_, _, cross := f.layout(children, w, 0, true, false, rtl)
	// Width: the available width (a flex container is block-level filling,
	// and a scroll host sizes its content box from it); shrink-to-fit
	// parents read MaxContentWidth instead.
	return qui.Size{W: w, H: cross}
}

// MinContentWidth / MaxContentWidth are the container's intrinsic inline
// sizes (css-flexbox-1 §9.9.1, as Chrome computes them): a row sums its
// items' contributions (a wrapping row takes the largest min-content
// one), a column takes the largest.
func (f cssFlex) MinContentWidth(children []qui.Widget) float32 {
	return f.intrinsic(children, false)
}

func (f cssFlex) MaxContentWidth(children []qui.Widget) float32 {
	return f.intrinsic(children, true)
}

func (f cssFlex) intrinsic(children []qui.Widget, maxContent bool) float32 {
	if f.column() && f.wraps() && f.heightDefinite() {
		// A wrapping column with a definite height: lay the lines out and
		// sum their cross sizes (Chrome's column-wrap intrinsic size).
		h := f.el.Style().Height - f.el.Style().ContentInsets().Vertical()
		lines, _, _ := f.layout(children, max(h, 0), 0, true, false, f.cs.Direction == "rtl")
		_, crossGap := f.gaps(h, 0, true, false)
		var sum float32
		for i, ln := range lines {
			var w float32
			for _, it := range ln.items {
				c := float32(0)
				if !(it.st.WidthPct > 0 && it.st.Width == 0) { // a percentage width doesn't contribute
					if maxContent {
						c = qui.MaxContentWidth(it.w)
					} else {
						c = qui.MinContentWidth(it.w)
					}
				}
				w = max(w, c+it.st.Margin.Horizontal())
			}
			sum += w
			if i > 0 {
				sum += crossGap
			}
		}
		return sum
	}
	items := f.items(children)
	mainGap, _ := f.gaps(0, 0, false, false)
	wrap := f.wrapMode() == "wrap" || f.wrapMode() == "wrap-reverse"
	var sum, biggest float32
	for i, it := range items {
		m := it.st.Margin.Horizontal()
		var c float32
		if maxContent {
			c = qui.MaxContentWidth(it.w)
		} else {
			c = qui.MinContentWidth(it.w)
		}
		if !f.column() && (maxContent || !wrap) && f.baseSizes(it, 0, 0, false, false) {
			// Chromium's row intrinsic sizes (FlexLayoutAlgorithm::
			// ComputeMinMaxSizesRow): an item with a definite flex basis
			// whose content contribution lies where flexing cannot take it
			// — past its base without flex-grow, short of it without
			// flex-shrink — contributes its hypothetical main size instead.
			// Tabs `flex: 0 1 220px` with long nowrap titles size their
			// row at 220px each, not at the titles' widths (a min-content
			// contribution only counts on a single line).
			if c > it.base && it.grow == 0 || c < it.base && it.shrink == 0 {
				c = it.hypo
			}
		}
		c += m
		biggest = max(biggest, c)
		sum += c
		if i > 0 {
			sum += mainGap
		}
	}
	if f.column() || wrap && !maxContent {
		return biggest
	}
	return sum
}

// StaticPosition is an absolutely positioned child's static position
// (css-flexbox-1 §4.1): placed as the sole flex item, so justify-content
// and its align-self align its margin box in the content box.
func (f cssFlex) StaticPosition(child qui.Widget, content qui.Rect) (qui.Point, bool) {
	e, ok := child.(*El)
	if !ok || e.lastCS == nil {
		return qui.Point{}, false
	}
	st := child.Style()
	sz := qui.MeasureChild(child, qui.Size{W: content.W})
	if st.Width > 0 || st.WidthSet {
		sz.W = st.Width
	}
	if st.Height > 0 || st.HeightSet {
		sz.H = st.Height
	}
	outerW, outerH := sz.W+st.Margin.Horizontal(), sz.H+st.Margin.Vertical()
	rtl := f.cs.Direction == "rtl"
	mainFree, crossFree := content.W-outerW, content.H-outerH
	if f.column() {
		mainFree, crossFree = content.H-outerH, content.W-outerW
	}
	var mainOff float32
	switch f.justifyValue() {
	case "center", "space-around", "space-evenly":
		mainOff = mainFree / 2
	case "end":
		mainOff = mainFree
	}
	if f.reverse() {
		mainOff = mainFree - mainOff // measured from main-start
	}
	it := &fItem{w: child, cs: e.lastCS, st: st}
	crossOff := crossAlignOffset(f.selfCrossAlign(it), crossFree, f.wrapMode() == "wrap-reverse")
	var x, y float32
	if f.column() {
		x, y = crossOff, mainOff
		if rtl {
			x = crossFree - crossOff
		}
	} else {
		x, y = mainOff, crossOff
		if rtl {
			x = mainFree - mainOff
		}
	}
	return qui.Point{X: content.X + x, Y: content.Y + y}, true
}
