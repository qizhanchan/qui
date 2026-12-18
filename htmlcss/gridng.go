package htmlcss

import (
	"math"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// CSS Grid Layout (css-grid-2), htmlcss's own engine (RFC 0006 P4 step 6,
// decision D1): the grid definition (§7), item placement (§8), the grid
// sizing and track sizing algorithms (§11-§12) and alignment (§10, css-
// align-3), read straight from the container's and items' computed styles.
// Blink's GridLayoutAlgorithm / GridTrackSizingAlgorithm (BSD) is the
// structural reference; the code follows the spec text.

// --- the grid definition (§7) ---

// gTrackFn is a track sizing function's min or max: a length-percentage,
// an intrinsic keyword, or a flex factor (max only).
type gTrackFn struct {
	kind    uint8 // gFixed, gMinContent, gMaxContent, gAuto, gFlex, gFitContent
	px, pct float32
	hasPct  bool
	flex    float32
	// expr is a math function of a percentage that is no px + pct*base
	// (min(100%, 284.5px), Stripe's card grid), resolved against the base
	// when it is known; fs is the font size its ems resolve with.
	expr string
	fs   float32
}

const (
	gFixed uint8 = iota
	gMinContent
	gMaxContent
	gAuto
	gFlex
	gFitContent // max only: fit-content(<length-percentage>), px/pct the argument
)

// gTrack is one track's sizing function.
type gTrack struct {
	min, max gTrackFn
}

// gTrackList is a parsed <track-list>: tracks, line names before each line,
// and an auto-repeat insertion.
type gTrackList struct {
	tracks []gTrack
	names  [][]string // names[i]: names of line i (0-based), len = len(tracks)+1
	// auto repeat: inserted before track autoAt
	autoAt     int
	autoTracks []gTrack
	autoNames  [][]string // len = len(autoTracks)+1
	autoPre    []string   // names on the line just before the repeat
	autoFit    bool
	hasAuto    bool
}

// fixedSize reports the length a track function resolves to without
// content (for auto-repeat counts): a fixed min or max.
func (f gTrackFn) definite(base float32, baseDefinite bool) (float32, bool) {
	switch f.kind {
	case gFixed:
		if f.hasPct {
			if !baseDefinite {
				return 0, false
			}
			if f.expr != "" {
				v, ok := parseLength(f.expr, f.fs, base)
				return max(v, 0), ok
			}
			return f.px + f.pct*base, true
		}
		return f.px, true
	}
	return 0, false
}

func parseTrackFn(t *csssyntax.ComponentValue, fs float32, allowFlex bool) (gTrackFn, bool) {
	switch t.Type {
	case csssyntax.Ident:
		switch strings.ToLower(t.Value) {
		case "auto":
			return gTrackFn{kind: gAuto}, true
		case "min-content":
			return gTrackFn{kind: gMinContent}, true
		case "max-content":
			return gTrackFn{kind: gMaxContent}, true
		}
	case csssyntax.Dimension:
		if strings.EqualFold(t.Unit(), "fr") {
			if !allowFlex || t.Num < 0 {
				return gTrackFn{}, false
			}
			return gTrackFn{kind: gFlex, flex: float32(t.Num)}, true
		}
		px, ok := parseLength(strconv.FormatFloat(t.Num, 'f', -1, 64)+t.Unit(), fs, 0)
		if !ok || px < 0 {
			return gTrackFn{}, false
		}
		return gTrackFn{kind: gFixed, px: px}, true
	case csssyntax.Percentage:
		if t.Num < 0 {
			return gTrackFn{}, false
		}
		return gTrackFn{kind: gFixed, pct: float32(t.Num / 100), hasPct: true}, true
	case csssyntax.Number:
		if t.Num == 0 {
			return gTrackFn{kind: gFixed}, true
		}
	case csssyntax.Function:
		if isMathFunction(t.Value) {
			src := csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{*t})
			px, frac, hasPct, ok := mathLengthPct(src, fs)
			if !ok {
				// Not linear in the percentage (min / max / clamp of one):
				// valid when it resolves against a base.
				if _, ok := parseLength(src, fs, 100); !ok || !strings.Contains(src, "%") {
					return gTrackFn{}, false
				}
				return gTrackFn{kind: gFixed, hasPct: true, expr: src, fs: fs}, true
			}
			return gTrackFn{kind: gFixed, px: px, pct: frac, hasPct: hasPct}, true
		}
	}
	return gTrackFn{}, false
}

// parseTrackSize parses one <track-size>.
func parseTrackSize(t *csssyntax.ComponentValue, fs float32) (gTrack, bool) {
	if t.Type == csssyntax.Function {
		args := splitTopCommas(t.Children)
		switch strings.ToLower(t.Value) {
		case "minmax":
			if len(args) != 2 {
				return gTrack{}, false
			}
			a, b := trimCalcTokens(args[0]), trimCalcTokens(args[1])
			if len(a) != 1 || len(b) != 1 {
				return gTrack{}, false
			}
			mn, ok1 := parseTrackFn(&a[0], fs, false)
			mx, ok2 := parseTrackFn(&b[0], fs, true)
			if !ok1 || !ok2 {
				return gTrack{}, false
			}
			return gTrack{min: mn, max: mx}, true
		case "fit-content":
			if len(args) != 1 {
				return gTrack{}, false
			}
			a := trimCalcTokens(args[0])
			if len(a) != 1 {
				return gTrack{}, false
			}
			arg, ok := parseTrackFn(&a[0], fs, false)
			if !ok || arg.kind != gFixed {
				return gTrack{}, false
			}
			arg.kind = gFitContent
			return gTrack{min: gTrackFn{kind: gAuto}, max: arg}, true
		}
	}
	fn, ok := parseTrackFn(t, fs, true)
	if !ok {
		return gTrack{}, false
	}
	if fn.kind == gFlex {
		// <flex> alone is minmax(auto, <flex>) (§7.2.4).
		return gTrack{min: gTrackFn{kind: gAuto}, max: fn}, true
	}
	return gTrack{min: fn, max: fn}, true
}

// parseTrackList parses grid-template-columns / -rows (none → empty). The
// parse is remembered by value (grid_memo.go): a grid builds for every
// measure and layout of its container, and re-parsing its templates each
// time was a third of what laying out a GitHub conversation allocated.
func parseTrackList(src string, fs float32) gTrackList {
	l := trackListMemo.get(trackListKey{src, fs}, func() gTrackList { return parseTrackListSrc(src, fs) })
	return l.clone() // callers append to what expand returns
}

func parseTrackListSrc(src string, fs float32) gTrackList {
	var l gTrackList
	src = strings.TrimSpace(src)
	if src == "" || strings.EqualFold(src, "none") || strings.HasPrefix(strings.ToLower(src), "subgrid") || strings.HasPrefix(strings.ToLower(src), "masonry") {
		return l
	}
	pending := []string{}
	flush := func() {
		l.names = append(l.names, pending)
		pending = []string{}
	}
	for _, t := range trimCalcTokens(csssyntax.ParseComponentValues(src)) {
		t := t
		switch {
		case t.Type == csssyntax.Whitespace:
		case t.Type == csssyntax.LeftBracket:
			for _, n := range t.Children {
				if n.Type == csssyntax.Ident {
					pending = append(pending, n.Value)
				}
			}
		case t.Type == csssyntax.Function && strings.EqualFold(t.Value, "repeat"):
			args := splitTopCommas(t.Children)
			if len(args) != 2 {
				return gTrackList{}
			}
			cnt := trimCalcTokens(args[0])
			if len(cnt) != 1 {
				return gTrackList{}
			}
			sub := parseTrackList(csssyntax.SerializeComponentValues(args[1]), fs)
			if len(sub.tracks) == 0 || sub.hasAuto {
				return gTrackList{}
			}
			if cnt[0].Type == csssyntax.Ident {
				kw := strings.ToLower(cnt[0].Value)
				if (kw != "auto-fill" && kw != "auto-fit") || l.hasAuto {
					return gTrackList{}
				}
				// The line before the repeat keeps the pending names; the
				// line after it is flushed with the next track (or at the
				// end) as names[autoAt].
				l.hasAuto, l.autoFit, l.autoAt = true, kw == "auto-fit", len(l.tracks)
				l.autoTracks, l.autoNames, l.autoPre = sub.tracks, sub.names, pending
				pending = []string{}
				continue
			}
			if cnt[0].Type != csssyntax.Number || cnt[0].Num < 1 {
				return gTrackList{}
			}
			n := int(cnt[0].Num)
			if n > 10000 {
				n = 10000
			}
			for k := 0; k < n; k++ {
				for i, tr := range sub.tracks {
					pending = append(pending, sub.names[i]...)
					flush()
					l.tracks = append(l.tracks, tr)
				}
				pending = append(pending, sub.names[len(sub.tracks)]...)
			}
		default:
			tr, ok := parseTrackSize(&t, fs)
			if !ok {
				return gTrackList{}
			}
			flush()
			l.tracks = append(l.tracks, tr)
		}
	}
	flush()
	return l
}

// expand resolves an auto repeat with count repetitions (count 0: none).
// It returns the tracks, the line names, and the [from, to) range of the
// repeated tracks (for auto-fit collapsing).
func (l gTrackList) expand(count int) (tracks []gTrack, names [][]string, from, to int) {
	if !l.hasAuto {
		return l.tracks, l.names, 0, 0
	}
	tracks = append(tracks, l.tracks[:l.autoAt]...)
	names = append(names, l.names[:l.autoAt]...)
	after := l.names[l.autoAt] // the line just after the repeat
	from = len(tracks)
	last := len(l.autoNames) - 1
	if count == 0 {
		names = append(names, dedupe(append(append([]string{}, l.autoPre...), after...)))
	} else {
		names = append(names, dedupe(append(append([]string{}, l.autoPre...), l.autoNames[0]...)))
		for r := 0; r < count; r++ {
			for i, tr := range l.autoTracks {
				tracks = append(tracks, tr)
				switch {
				case i < last-1:
					names = append(names, append([]string{}, l.autoNames[i+1]...))
				case r < count-1:
					names = append(names, dedupe(append(append([]string{}, l.autoNames[last]...), l.autoNames[0]...)))
				default:
					names = append(names, dedupe(append(append([]string{}, l.autoNames[last]...), after...)))
				}
			}
		}
	}
	to = len(tracks)
	names = append(names, l.names[l.autoAt+1:]...)
	tracks = append(tracks, l.tracks[l.autoAt:]...)
	for len(names) < len(tracks)+1 {
		names = append(names, nil)
	}
	return tracks, names, from, to
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// autoRepeatCount is §7.2.3.2: how many repetitions fit the container's
// definite size (or max size; or the fewest that reach its min size).
func (l gTrackList) autoRepeatCount(size float32, definite bool, minSize, maxSize float32, gap float32) int {
	if !l.hasAuto {
		return 0
	}
	avail := size
	switch {
	case definite:
	case maxSize > 0 && maxSize < 1e6:
		avail = maxSize
	case minSize > 0:
		avail = minSize
	default:
		return 1
	}
	fixedSum := func(ts []gTrack) (float32, bool) {
		var s float32
		for _, t := range ts {
			v, ok := t.max.definite(avail, true)
			if !ok || t.max.kind == gFixed && v == 0 && t.min.kind == gFixed {
				v, ok = t.min.definite(avail, true)
			}
			if !ok {
				v, ok = t.min.definite(avail, true)
			}
			if !ok {
				return 0, false
			}
			if mv, ok := t.min.definite(avail, true); ok && mv > v {
				v = mv
			}
			s += v
		}
		return s, true
	}
	other, ok1 := fixedSum(l.tracks)
	rep, ok2 := fixedSum(l.autoTracks)
	if !ok1 || !ok2 || rep <= 0 {
		return 1
	}
	nOther := len(l.tracks)
	nRep := len(l.autoTracks)
	// Total with n repetitions: other + n*rep + gaps between all tracks.
	n := 1
	for {
		total := other + float32(n+1)*rep + gap*float32(nOther+(n+1)*nRep-1)
		if total > avail+0.01 {
			break
		}
		n++
		if n > 10000 {
			break
		}
	}
	if !definite && maxSize <= 0 && minSize > 0 {
		// The fewest repetitions reaching the min size.
		n = 1
		for other+float32(n)*rep+gap*float32(nOther+n*nRep-1) < minSize-0.01 && n < 10000 {
			n++
		}
	}
	return n
}

// --- placement (§8) ---

// gLine is a grid-placement value (§8.3): auto, an integer and/or a name,
// or a span.
type gLine struct {
	auto bool
	span bool
	n    int
	name string
}

func parseGridLine(v string) gLine {
	return gridLineMemo.get(v, func() gLine { return parseGridLineSrc(v) })
}

func parseGridLineSrc(v string) gLine {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "auto") {
		return gLine{auto: true}
	}
	var l gLine
	for _, t := range csssyntax.ParseComponentValues(v) {
		switch t.Type {
		case csssyntax.Ident:
			if strings.EqualFold(t.Value, "span") {
				l.span = true
			} else {
				l.name = t.Value
			}
		case csssyntax.Number:
			l.n = int(t.Num)
		}
	}
	if l.span && l.n == 0 {
		l.n = 1
	}
	if !l.span && l.n == 0 && l.name == "" {
		return gLine{auto: true}
	}
	return l
}

// gridLines reads an item's start / end lines on one axis: the longhands,
// or the grid-row / grid-column / grid-area shorthands.
func gridLines(cs *ComputedStyle, column bool) (gLine, gLine) {
	axis := "row"
	if column {
		axis = "column"
	}
	start, okS := cs.raw["grid-"+axis+"-start"]
	end, okE := cs.raw["grid-"+axis+"-end"]
	if !okS && !okE {
		if v, ok := cs.raw["grid-"+axis]; ok {
			parts := strings.SplitN(v, "/", 2)
			start = parts[0]
			if len(parts) == 2 {
				end = parts[1]
			} else if l := parseGridLine(start); !l.span && l.n == 0 && l.name != "" {
				end = start // a lone <custom-ident> fills both (§8.4)
			}
		} else if v, ok := cs.raw["grid-area"]; ok {
			parts := strings.Split(v, "/")
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			get := func(i int) (string, bool) {
				if i < len(parts) {
					return parts[i], true
				}
				return "", false
			}
			ident := func(s string) bool { l := parseGridLine(s); return !l.span && l.n == 0 && l.name != "" }
			// grid-area: row-start / column-start / row-end / column-end;
			// omitted ones copy a <custom-ident> from their counterpart.
			rs, _ := get(0)
			cs0, hasCS := get(1)
			if !hasCS && ident(rs) {
				cs0 = rs
			}
			re, hasRE := get(2)
			if !hasRE && ident(rs) {
				re = rs
			}
			ce, hasCE := get(3)
			if !hasCE && ident(cs0) {
				ce = cs0
			}
			if column {
				start, end = cs0, ce
			} else {
				start, end = rs, re
			}
		}
	}
	return parseGridLine(start), parseGridLine(end)
}

// gAxis is one axis of the explicit grid: its line names (including the
// implicit -start / -end names of template areas) and track count.
type gAxis struct {
	names    [][]string
	explicit int
}

// lineByName finds the nth line (1-based, negative from the end) named
// name, counting implicit lines past the explicit grid as named too
// (§8.3.1). Lines are 1-based explicit-grid lines.
func (a gAxis) lineByName(name string, n int, fallbackStart bool) int {
	var lines []int
	for i, ns := range a.names {
		for _, x := range ns {
			if x == name {
				lines = append(lines, i+1)
				break
			}
		}
	}
	if n == 0 {
		n = 1
	}
	if n > 0 {
		if n <= len(lines) {
			return lines[n-1]
		}
		return a.explicit + 1 + (n - len(lines))
	}
	if -n <= len(lines) {
		return lines[len(lines)+n]
	}
	return 1 - (-n - len(lines))
}

// resolveLine turns a non-span gLine into a 1-based line number, for a
// start (isStart) or end edge.
func (a gAxis) resolveLine(l gLine, isStart bool) int {
	if l.name != "" {
		if l.n == 0 {
			// A bare <custom-ident>: a named area's -start / -end line first.
			suffix := "-end"
			if isStart {
				suffix = "-start"
			}
			if a.hasName(l.name + suffix) {
				return a.lineByName(l.name+suffix, 1, isStart)
			}
			if a.hasName(l.name) {
				return a.lineByName(l.name, 1, isStart)
			}
			return a.explicit + 2 // no such line: the first implicit line
		}
		return a.lineByName(l.name, l.n, isStart)
	}
	if l.n > 0 {
		return l.n
	}
	return a.explicit + 2 + l.n // -1 is the last explicit line
}

func (a gAxis) hasName(n string) bool {
	for _, ns := range a.names {
		for _, x := range ns {
			if x == n {
				return true
			}
		}
	}
	return false
}

// placeAxis resolves an item's placement on one axis (§8.3.1 / grid
// placement conflict handling): start line (1-based) and span, or auto.
func (a gAxis) placeAxis(s, e gLine) (start, span int, auto bool) {
	switch {
	case s.auto && e.auto:
		return 0, 1, true
	case s.auto && e.span, s.span && e.auto:
		sp := s.n
		if e.span {
			sp = e.n
		}
		if s.name != "" && s.span || e.name != "" && e.span {
			sp = 1 // a named span with an auto partner counts as span 1
		}
		return 0, max(sp, 1), true
	case s.span && e.span:
		return 0, max(s.n, 1), true // both spans: end span ignored
	case s.auto:
		end := a.resolveLine(e, false)
		return end - 1, 1, false
	case e.auto:
		return a.resolveLine(s, true), 1, false
	case s.span:
		end := a.resolveLine(e, false)
		sp := s.n
		if s.name != "" {
			// Span back to the nth line named so.
			sp = 0
			cnt := 0
			for l := end - 1; l > end-10000; l-- {
				sp++
				if l >= 1 && l <= len(a.names) && contains(a.names[l-1], s.name) {
					cnt++
					if cnt == max(s.n, 1) {
						break
					}
				} else if l < 1 {
					cnt++ // implicit lines all have the name
					if cnt == max(s.n, 1) {
						break
					}
				}
			}
		}
		return end - sp, max(sp, 1), false
	case e.span:
		st := a.resolveLine(s, true)
		sp := e.n
		if e.name != "" {
			sp = 0
			cnt := 0
			for l := st + 1; l < st+10000; l++ {
				sp++
				if l >= 1 && l <= len(a.names) && contains(a.names[l-1], e.name) || l > len(a.names) {
					cnt++
					if cnt == max(e.n, 1) {
						break
					}
				}
			}
		}
		return st, max(sp, 1), false
	}
	st, en := a.resolveLine(s, true), a.resolveLine(e, false)
	if en < st {
		st, en = en, st
	}
	if en == st {
		en = st + 1
	}
	return st, en - st, false
}

func contains(s []string, x string) bool {
	for _, y := range s {
		if y == x {
			return true
		}
	}
	return false
}

// gItem is one grid item.
type gItem struct {
	w  qui.Widget
	cs *ComputedStyle
	// placement in 0-based track indexes of the final (implicit) grid
	col, row         int
	colSpan, rowSpan int
	colAuto, rowAuto bool
	// cached contributions per axis
	minC, maxC [2]float32
	haveC      [2]bool
	// edge is extra room an item of a subgrid needs per axis in its
	// parent's tracks: the subgrid's margin, border and padding on the
	// sides where the item sits at the subgrid's edge.
	edgeLead, edgeTrail [2]float32
}

// --- the layout engine ---

// cssGrid is a grid container's layout engine.
type cssGrid struct {
	el *El
	cs *ComputedStyle
	// placeOnly stops build after placement (a subgrid's items placed
	// for its parent's track sizing).
	placeOnly bool
	// subSpan is the number of parent tracks a subgrid spans per axis
	// (columns, rows) when the caller knows it; else the parent's
	// geometry says.
	subSpan [2]int
	// subNames are the parent's line names over that span, per axis.
	subNames [2][][]string
}

// gGrid is a grid laid out for one container size.
type gGrid struct {
	items       []*gItem
	sizing      [2][]*gItem // sizingItems per axis, memoized
	cols, rows  []gTrack
	colSize     []float32
	rowSize     []float32
	colGap      float32
	rowGap      float32
	colCollapse []bool // auto-fit tracks collapsed
	rowCollapse []bool
	// for out-of-flow items: line resolution and the implicit-grid shift
	colAxis, rowAxis gAxis
	shiftC, shiftR   int
}

// gridGeom is a grid container's last laid-out geometry: line positions
// (bounds coordinates; the last entry carries a trailing gap) for the
// containing blocks of its absolutely positioned children.
type gridGeom struct {
	gr             *gGrid
	colPos, rowPos []float32
	colGap, rowGap float32
	content        qui.Rect
	rtl            bool
}

func (g cssGrid) items(children []qui.Widget) []*gItem {
	var out []*gItem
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
				cs = g.cs
			} else {
				cs = e.lastCS
			}
		}
		if cs == nil {
			cs = &ComputedStyle{raw: map[string]string{}}
		}
		out = append(out, &gItem{w: w, cs: cs})
	}
	return out
}

func (g cssGrid) fs() float32 { return max(g.cs.FontSize, 0) }

// areas parses grid-template-areas: the named areas' rectangles.
// (The names map is shared between calls: read-only.)
func gridAreas(v string) (rows, cols int, names map[string][4]int) {
	a := gridAreasMemo.get(v, func() gridAreasParse {
		var a gridAreasParse
		a.rows, a.cols, a.names = gridAreasSrc(v)
		return a
	})
	return a.rows, a.cols, a.names
}

func gridAreasSrc(v string) (rows, cols int, names map[string][4]int) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return 0, 0, nil
	}
	names = map[string][4]int{}
	r := 0
	for _, t := range csssyntax.ParseComponentValues(v) {
		if t.Type != csssyntax.String {
			continue
		}
		cells := gridAreaCells(t.Value)
		if cols == 0 {
			cols = len(cells)
		}
		for c, n := range cells {
			if n == "." || n == "" {
				continue
			}
			a, ok := names[n]
			if !ok {
				a = [4]int{r, c, r + 1, c + 1}
			}
			a[0], a[1] = min(a[0], r), min(a[1], c)
			a[2], a[3] = max(a[2], r+1), max(a[3], c+1)
			names[n] = a
		}
		r++
	}
	return r, cols, names
}

func gridAreaCells(s string) []string {
	var out []string
	cur := strings.Builder{}
	dot := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
		if dot {
			out = append(out, ".")
			dot = false
		}
	}
	for _, r := range s {
		switch {
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		case r == '.':
			if cur.Len() > 0 {
				flush()
			}
			dot = true
		default:
			if dot {
				flush()
			}
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// definiteSizes reports the container's definite content size per axis,
// for percentage tracks, auto repeat and flex resolution.
func (g cssGrid) definite(bounds qui.Size, measuring bool) (w, h float32, wDef, hDef bool) {
	st := g.el.Style()
	w, wDef = bounds.W, bounds.W > 0
	h = bounds.H
	hDef = (st.Height > 0 || st.HeightSet) && !measuring && bounds.H >= 0
	return
}

// build places the items and sizes the tracks for a content box of size
// (w, h); wDef / hDef say which are definite. minContent / maxContent
// size the columns under that constraint instead.
func (g cssGrid) build(children []qui.Widget, w, h float32, wDef, hDef bool, constraint int, colsOnly ...bool) *gGrid {
	cs := g.cs
	fs := g.fs()
	items := g.items(children)
	colList := parseTrackList(cs.raw["grid-template-columns"], fs)
	rowList := parseTrackList(cs.raw["grid-template-rows"], fs)
	areaRows, areaCols, areas := gridAreas(cs.raw["grid-template-areas"])
	gr := &gGrid{items: items, colGap: g.gap("column-gap", w, wDef), rowGap: g.gap("row-gap", h, hDef)}
	st := g.el.Style()
	colN := colList.autoRepeatCount(w, wDef, st.MinWidth, st.MaxWidth, gr.colGap)
	rowN := rowList.autoRepeatCount(h, hDef, st.MinHeight, st.MaxHeight, gr.rowGap)
	cols, colNames, cFrom, cTo := colList.expand(colN)
	rows, rowNames, rFrom, rTo := rowList.expand(rowN)
	// A subgridded axis has exactly the tracks the subgrid spans in its
	// parent (css-grid-2 §9.2).
	if n, names := g.subgridSpan(true); n > 0 {
		cols, colNames, cFrom, cTo = subgridTrackList(n, names, cs.raw["grid-template-columns"])
	}
	if n, names := g.subgridSpan(false); n > 0 {
		rows, rowNames, rFrom, rTo = subgridTrackList(n, names, cs.raw["grid-template-rows"])
	}
	// Template areas extend the explicit grid and name lines (§7.3.2);
	// the tracks past the template are sized by grid-auto-* (§7.6).
	colTemplate, rowTemplate := len(cols), len(rows)
	explicitCols, explicitRows := max(len(cols), areaCols), max(len(rows), areaRows)
	for len(colNames) < explicitCols+1 {
		colNames = append(colNames, nil)
	}
	for len(rowNames) < explicitRows+1 {
		rowNames = append(rowNames, nil)
	}
	colNames = cloneNames(colNames)
	rowNames = cloneNames(rowNames)
	for n, a := range areas {
		rowNames[a[0]] = append(rowNames[a[0]], n+"-start")
		rowNames[a[2]] = append(rowNames[a[2]], n+"-end")
		colNames[a[1]] = append(colNames[a[1]], n+"-start")
		colNames[a[3]] = append(colNames[a[3]], n+"-end")
	}
	colAxis := gAxis{names: colNames, explicit: explicitCols}
	rowAxis := gAxis{names: rowNames, explicit: explicitRows}
	gr.colAxis, gr.rowAxis = colAxis, rowAxis

	// Resolve definite placements (1-based lines → indexes that may be
	// negative before the implicit grid's shift).
	type pl struct{ s, n int }
	minCol, minRow := 0, 0
	maxCol, maxRow := explicitCols, explicitRows
	for _, it := range items {
		cs1, ce1 := gridLines(it.cs, true)
		rs1, re1 := gridLines(it.cs, false)
		c, cspan, cauto := colAxis.placeAxis(cs1, ce1)
		r, rspan, rauto := rowAxis.placeAxis(rs1, re1)
		it.colSpan, it.rowSpan, it.colAuto, it.rowAuto = cspan, rspan, cauto, rauto
		if !cauto {
			it.col = c - 1
			minCol = min(minCol, it.col)
			maxCol = max(maxCol, it.col+cspan)
		}
		if !rauto {
			it.row = r - 1
			minRow = min(minRow, it.row)
			maxRow = max(maxRow, it.row+rspan)
		}
		// An auto-placed span needs that many tracks from line 1.
		if cauto {
			maxCol = max(maxCol, cspan)
		}
		if rauto {
			maxRow = max(maxRow, rspan)
		}
	}
	// Shift so the implicit grid starts at 0.
	shiftC, shiftR := -minCol, -minRow
	for _, it := range items {
		if !it.colAuto {
			it.col += shiftC
		}
		if !it.rowAuto {
			it.row += shiftR
		}
	}
	nCols := maxCol + shiftC
	nRows := maxRow + shiftR
	gr.shiftC, gr.shiftR = shiftC, shiftR

	// Auto-placement (§8.5).
	flow := strings.ToLower(cs.raw["grid-auto-flow"])
	columnFlow := strings.Contains(flow, "column")
	dense := strings.Contains(flow, "dense")
	occ := newOccupancy()
	for _, it := range items {
		if !it.colAuto && !it.rowAuto {
			occ.mark(it.col, it.row, it.colSpan, it.rowSpan)
		}
	}
	major := func(it *gItem) (auto bool) {
		if columnFlow {
			return it.colAuto
		}
		return it.rowAuto
	}
	// 1. Items locked to a major-axis track (definite major position, auto minor).
	cursors := map[int]int{}
	for _, it := range items {
		if columnFlow {
			if !it.colAuto && it.rowAuto {
				start := 0
				if !dense {
					start = cursors[it.col]
				}
				r := start
				for !occ.free(it.col, r, it.colSpan, it.rowSpan) {
					r++
				}
				it.row, it.rowAuto = r, false
				occ.mark(it.col, r, it.colSpan, it.rowSpan)
				cursors[it.col] = r + it.rowSpan
				nRows = max(nRows, r+it.rowSpan)
			}
		} else if !it.rowAuto && it.colAuto {
			start := 0
			if !dense {
				start = cursors[it.row]
			}
			c := start
			for !occ.free(c, it.row, it.colSpan, it.rowSpan) {
				c++
			}
			it.col, it.colAuto = c, false
			occ.mark(c, it.row, it.colSpan, it.rowSpan)
			cursors[it.row] = c + it.colSpan
			nCols = max(nCols, c+it.colSpan)
		}
	}
	// 2-4. The remaining items, with a cursor (sparse) or from the start
	// (dense), within the minor-axis extent.
	minorN := nCols
	if columnFlow {
		minorN = nRows
	}
	curMaj, curMin := 0, 0
	for _, it := range items {
		if !it.colAuto && !it.rowAuto {
			continue
		}
		_ = major(it)
		if dense {
			curMaj, curMin = 0, 0
		}
		if columnFlow {
			if !it.colAuto {
				// definite column (minor... in column flow the major axis is columns)
			}
		}
		if !columnFlow {
			if !it.colAuto { // definite column, auto row
				if !dense && it.col < curMin {
					curMaj++
				}
				curMin = it.col
				for !occ.free(it.col, curMaj, it.colSpan, it.rowSpan) {
					curMaj++
				}
				it.row, it.rowAuto = curMaj, false
			} else {
				for {
					if curMin+it.colSpan > max(minorN, it.colSpan) {
						curMaj++
						curMin = 0
						continue
					}
					if occ.free(curMin, curMaj, it.colSpan, it.rowSpan) {
						break
					}
					curMin++
				}
				it.col, it.row, it.colAuto, it.rowAuto = curMin, curMaj, false, false
			}
			occ.mark(it.col, it.row, it.colSpan, it.rowSpan)
			curMin = it.col + it.colSpan
			nRows = max(nRows, it.row+it.rowSpan)
			nCols = max(nCols, it.col+it.colSpan)
		} else {
			if !it.rowAuto { // definite row, auto column
				if !dense && it.row < curMin {
					curMaj++
				}
				curMin = it.row
				for !occ.free(curMaj, it.row, it.colSpan, it.rowSpan) {
					curMaj++
				}
				it.col, it.colAuto = curMaj, false
			} else {
				for {
					if curMin+it.rowSpan > max(minorN, it.rowSpan) {
						curMaj++
						curMin = 0
						continue
					}
					if occ.free(curMaj, curMin, it.colSpan, it.rowSpan) {
						break
					}
					curMin++
				}
				it.col, it.row, it.colAuto, it.rowAuto = curMaj, curMin, false, false
			}
			occ.mark(it.col, it.row, it.colSpan, it.rowSpan)
			curMin = it.row + it.rowSpan
			nRows = max(nRows, it.row+it.rowSpan)
			nCols = max(nCols, it.col+it.colSpan)
		}
	}

	// Implicit tracks (§7.6): grid-auto-columns / -rows patterns, which
	// repeat forward after the explicit grid and backward before it.
	autoCols := parseTrackList(cs.raw["grid-auto-columns"], fs).tracks
	autoRows := parseTrackList(cs.raw["grid-auto-rows"], fs).tracks
	gr.cols, gr.colCollapse = withImplicit(cols[:colTemplate], autoCols, shiftC, nCols, cFrom, cTo, colList.autoFit, items, true)
	gr.rows, gr.rowCollapse = withImplicit(rows[:rowTemplate], autoRows, shiftR, nRows, rFrom, rTo, rowList.autoFit, items, false)
	if g.placeOnly {
		return gr
	}

	// Size the tracks: columns, then rows at the columns' widths (§12.1).
	// A grid item's percentage margins and paddings refer to its grid
	// area's inline size (css-grid-2 §6.2): unknown while the columns are
	// sized (they contribute nothing then), the columns' once they are.
	pctItems := g.pctBoxItems(items, 0)
	gr.colSize = g.sizeTracks(gr, true, w, wDef, constraint)
	if sizes, gap, ok := g.subgridTracks(true); ok {
		gr.colSize, gr.colGap = fitTracks(gr.colSize, sizes), gap
		gr.colCollapse = make([]bool, len(gr.colSize))
	}
	if len(colsOnly) > 0 && colsOnly[0] && !hasOrthogonalItem(gr.items) {
		// An intrinsic width needs only the columns (§12.1 steps 1–2;
		// rows feed back into them only through orthogonal items). Sizing
		// the rows laid every item out at the columns' hypothetical
		// widths — a query container at 1px restyled its subtree for it.
		return gr
	}
	pctSet := map[*gItem]bool{}
	for _, it := range pctItems {
		pctSet[it] = true
	}
	for _, it := range gr.items {
		// Every item's percentages (a replaced item's max-width too)
		// refer to its grid area's width once the columns are sized.
		if _, ok := it.w.(*El); !ok {
			continue
		}
		if !pctSet[it] {
			end := min(it.col+it.colSpan, len(gr.colSize))
			var aw float32
			for c := it.col; c < end; c++ {
				aw += gr.colSize[c]
				if c > it.col {
					aw += gr.colGap
				}
			}
			it.w.(*El).cbWidth = aw
		}
	}
	for _, it := range pctItems {
		end := min(it.col+it.colSpan, len(gr.colSize))
		var aw float32
		for c := it.col; c < end; c++ {
			aw += gr.colSize[c]
			if c > it.col {
				aw += gr.colGap
			}
		}
		it.w.(*El).resolvePctBoxes(aw)
		it.haveC[1] = false
	}
	sizeRows := func() {
		gr.rowSize = g.sizeTracks(gr, false, h, hDef, 0)
		if sizes, gap, ok := g.subgridTracks(false); ok {
			gr.rowSize, gr.rowGap = fitTracks(gr.rowSize, sizes), gap
			gr.rowCollapse = make([]bool, len(gr.rowSize))
		}
	}
	g.baselineShims(gr)
	sizeRows()
	// An orthogonal item's width depends on its row area's height: once
	// the rows are known, its column contribution is recomputed at that
	// height and the columns, then the rows, are sized again (§12.1
	// steps 3 and 4).
	if g.orthogonalSecondPass(gr) {
		gr.colSize = g.sizeTracks(gr, true, w, wDef, constraint)
		if sizes, gap, ok := g.subgridTracks(true); ok {
			gr.colSize, gr.colGap = fitTracks(gr.colSize, sizes), gap
			gr.colCollapse = make([]bool, len(gr.colSize))
		}
		sizeRows()
	}
	return gr
}

// baselineShims adds the baseline shims of row-axis baseline-aligned
// items to their row contributions (css-align-3 §9.3, css-grid-2 §12.4:
// a baseline-sharing group's items contribute as if their shims were
// margins): items of a single row that share a baseline are laid out at
// their column area's width to read it.
func (g cssGrid) baselineShims(gr *gGrid) {
	type key struct {
		row int
		end bool
	}
	type member struct {
		it            *gItem
		asc, desc, sz float32
	}
	if isSubgridAxis(g.cs, false) {
		return // the parent grid sizes these rows
	}
	var cands []*gItem
	perRow := map[int]int{}
	for _, it := range gr.items {
		if it.rowSpan != 1 || it.edgeLead[1] != 0 || it.edgeTrail[1] != 0 {
			continue // spanning, or a subgrid's item sized through it
		}
		a := g.selfAlign(it, false)
		if a != "baseline" && a != "first baseline" && a != "last baseline" || baselineCyclic(gr, it, false) {
			continue
		}
		st := it.w.Style()
		if st.MarginTopAuto || st.MarginBottomAuto {
			continue
		}
		cands = append(cands, it)
		perRow[it.row]++
	}
	groups := map[key][]member{}
	for _, it := range cands {
		if perRow[it.row] < 2 {
			continue // a lone item has no shim
		}
		a := g.selfAlign(it, false)
		st := it.w.Style()
		aw := max(gr.areaSize(it, true)-it.margins(true), 0)
		w := g.itemWidth(it, aw)
		h := g.itemHeight(it, aw)
		if lo, _, ok := orthogonalInlineContributions(it.w); ok {
			h = lo
		}
		b := it.w.Bounds()
		if b.W != w || b.H != h {
			it.w.Layout(qui.Rect{X: b.X, Y: b.Y, W: w, H: h})
		}
		b0, end := alignmentBaseline(it.w, g.cs, false, false, a == "last baseline", h)
		m := st.Margin
		k := key{it.row, end}
		groups[k] = append(groups[k], member{it, m.Top + it.edgeLead[1] + b0, h - b0 + m.Bottom + it.edgeTrail[1], h + it.margins(false)})
	}
	for k, ms := range groups {
		if len(ms) < 2 {
			continue
		}
		var maxA, maxD float32
		for _, mb := range ms {
			maxA, maxD = max(maxA, mb.asc), max(maxD, mb.desc)
		}
		for _, mb := range ms {
			// The shim sits before the item in a start group, after it
			// in an end group.
			c := maxA - mb.asc + mb.sz
			if k.end {
				c = mb.sz + maxD - mb.desc
			}
			mb.it.minC[1], mb.it.maxC[1], mb.it.haveC[1] = c, c, true
		}
	}
}

// baselineCyclic reports an item whose size in the alignment axis is a
// percentage of an intrinsically sized track it spans: its size depends
// on the track the alignment would size, so it does not take part in
// baseline alignment and aligns as start (css-align-3 §9.3, Blink's
// grid baseline cyclic-dependency check).
func baselineCyclic(gr *gGrid, it *gItem, inline bool) bool {
	st := it.w.Style()
	pct := st.HeightPct > 0
	tracks := gr.rows
	if inline {
		pct, tracks = st.WidthPct > 0, gr.cols
	}
	if !pct {
		return false
	}
	s, n := it.span(inline)
	for i := s; i < s+n && i < len(tracks); i++ {
		if tracks[i].min.kind != gFixed || tracks[i].max.kind != gFixed {
			return true
		}
	}
	return false
}

// orthogonalBlockWidth is an orthogonal flow root's border-box width (its
// block size) laid out in an area of border-box height areaH; ok is false
// for other widgets and for a specified width.
// hasOrthogonalItem reports an item in a writing mode orthogonal to the
// grid's (its width depends on its row area's height).
func hasOrthogonalItem(items []*gItem) bool {
	for _, it := range items {
		if e, ok := it.w.(*El); ok {
			if wl, ok := e.LayoutEngine.(wmLayout); ok && swapsAxes(wl.lin) {
				return true
			}
		}
	}
	return false
}

func orthogonalBlockWidth(w qui.Widget, areaH float32) (float32, bool) {
	e, ok := w.(*El)
	if !ok || e.lastCS == nil || e.lastCS.HasWidth || e.lastCS.WidthPct > 0 {
		return 0, false
	}
	wl, ok := e.LayoutEngine.(wmLayout)
	if !ok || !swapsAxes(wl.lin) {
		return 0, false
	}
	m, ok := wl.inner.(qui.LayoutMeasurer)
	if !ok {
		return 0, false
	}
	st := e.Style()
	ins := st.ContentInsets()
	inline := max(areaH-ins.Vertical(), 0)
	if h, ok := wl.definiteInline(); ok {
		inline = h
	}
	return clampW(st, m.Measure(e.ChildList(), qui.Size{W: inline}).H+ins.Horizontal()), true
}

// orthogonalSecondPass resets the column contributions of orthogonal
// items without a specified width to their block size laid out at their
// row area's height; it reports whether any changed.
func (g cssGrid) orthogonalSecondPass(gr *gGrid) bool {
	changed := false
	for _, it := range gr.items {
		bw, ok := orthogonalBlockWidth(it.w, gr.areaSize(it, false)-it.margins(false))
		if !ok {
			continue
		}
		ext := bw + it.margins(true)
		if it.haveC[0] && it.minC[0] == ext && it.maxC[0] == ext {
			continue
		}
		it.minC[0], it.maxC[0], it.haveC[0] = ext, ext, true
		changed = true
	}
	return changed
}

// isSubgridAxis reports grid-template-columns (column) or -rows: subgrid.
func isSubgridAxis(cs *ComputedStyle, column bool) bool {
	if cs == nil || !isGridDisplay(cs.Display) {
		return false
	}
	p := "grid-template-rows"
	if column {
		p = "grid-template-columns"
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(cs.raw[p])), "subgrid")
}

// subgridTracks are a subgrid's tracks in a subgridded axis (css-grid-2
// §9): its parent grid's used track sizes over the span it occupies, the
// edge tracks less its own margin, border and padding on that side, and
// the parent's used gap (content distribution included: its tracks stay
// aligned with the parent's). ok is false outside a laid-out parent grid
// — while the parent sizes its tracks the subgrid contributes as an
// independent grid.
func (g cssGrid) subgridTracks(column bool) (sizes []float32, gap float32, ok bool) {
	if !isSubgridAxis(g.cs, column) {
		return nil, 0, false
	}
	p := g.el.ParentEl()
	if p == nil || p.lay().gridGeom == nil || p.lay().gridGeom.gr == nil {
		return nil, 0, false
	}
	geom := p.lay().gridGeom
	var it *gItem
	for _, x := range geom.gr.items {
		if x.w == qui.Widget(g.el) {
			it = x
			break
		}
	}
	if it == nil {
		return nil, 0, false
	}
	src, start, span, gap := geom.gr.colSize, it.col, it.colSpan, geom.colGap
	if !column {
		src, start, span, gap = geom.gr.rowSize, it.row, it.rowSpan, geom.rowGap
	}
	if start < 0 || start+span > len(src) || span <= 0 {
		return nil, 0, false
	}
	sizes = append([]float32(nil), src[start:start+span]...)
	st := g.el.Style()
	ins := st.ContentInsets()
	lead, trail := st.Margin.Left+ins.Left, st.Margin.Right+ins.Right
	if !column {
		lead, trail = st.Margin.Top+ins.Top, st.Margin.Bottom+ins.Bottom
	} else if geom.rtl {
		lead, trail = trail, lead
	}
	sizes[0] = max(sizes[0]-lead, 0)
	sizes[len(sizes)-1] = max(sizes[len(sizes)-1]-trail, 0)
	return sizes, gap, true
}

// fitTracks takes a subgrid's inherited track sizes for the tracks it
// placed its items in: the subgridded axis has exactly the inherited
// tracks (extra implicit ones collapse to nothing).
func fitTracks(own, inherited []float32) []float32 {
	out := make([]float32, max(len(own), len(inherited)))
	copy(out, inherited)
	return out
}

// pctBoxItems resolves the percentage margins and paddings of the items
// that have some against cbW and returns those items.
func (g cssGrid) pctBoxItems(items []*gItem, cbW float32) []*gItem {
	var out []*gItem
	for _, it := range items {
		if e, ok := it.w.(*El); ok && it.cs != nil && (it.cs.MarginPct || it.cs.PaddingPct) {
			e.resolvePctBoxes(cbW)
			it.haveC = [2]bool{}
			out = append(out, it)
		}
	}
	return out
}

func cloneNames(n [][]string) [][]string {
	out := make([][]string, len(n))
	for i := range n {
		out[i] = append([]string{}, n[i]...)
	}
	return out
}

// withImplicit lays out the final track list: shift implicit tracks before
// the explicit grid, the explicit tracks, then implicit ones after.
func withImplicit(explicit, auto []gTrack, shift, n, from, to int, autoFit bool, items []*gItem, column bool) ([]gTrack, []bool) {
	def := gTrack{min: gTrackFn{kind: gAuto}, max: gTrackFn{kind: gAuto}}
	pattern := func(i int) gTrack {
		if len(auto) == 0 {
			return def
		}
		k := i % len(auto)
		if k < 0 {
			k += len(auto)
		}
		return auto[k]
	}
	tracks := make([]gTrack, n)
	collapse := make([]bool, n)
	for i := 0; i < n; i++ {
		e := i - shift
		switch {
		case e < 0:
			tracks[i] = pattern(e) // implicit tracks before count back from the end
		case e < len(explicit):
			tracks[i] = explicit[e]
		default:
			tracks[i] = pattern(e - len(explicit))
		}
	}
	if autoFit {
		for e := from; e < to; e++ {
			i := e + shift
			used := false
			for _, it := range items {
				s, sp := it.row, it.rowSpan
				if column {
					s, sp = it.col, it.colSpan
				}
				if i >= s && i < s+sp {
					used = true
					break
				}
			}
			if !used && i < n {
				collapse[i] = true
			}
		}
	}
	return tracks, collapse
}

// occupancy is the grid's used cells.
type occupancy map[[2]int]bool

func newOccupancy() occupancy { return occupancy{} }
func (o occupancy) free(c, r, cs, rs int) bool {
	for y := r; y < r+rs; y++ {
		for x := c; x < c+cs; x++ {
			if o[[2]int{x, y}] {
				return false
			}
		}
	}
	return true
}
func (o occupancy) mark(c, r, cs, rs int) {
	for y := r; y < r+rs; y++ {
		for x := c; x < c+cs; x++ {
			o[[2]int{x, y}] = true
		}
	}
}

// --- item contributions ---

func (it *gItem) margins(column bool) float32 {
	m := it.w.Style().Margin
	if column {
		return m.Left + m.Right + it.edgeLead[0] + it.edgeTrail[0]
	}
	return m.Top + m.Bottom + it.edgeLead[1] + it.edgeTrail[1]
}

// span reports an item's start and span on an axis.
func (it *gItem) span(column bool) (int, int) {
	if column {
		return it.col, it.colSpan
	}
	return it.row, it.rowSpan
}

// areaWidth is the width of an item's column area (for row contributions).
func (gr *gGrid) areaSize(it *gItem, column bool) float32 {
	sizes, gap, collapse := gr.colSize, gr.colGap, gr.colCollapse
	if !column {
		sizes, gap, collapse = gr.rowSize, gr.rowGap, gr.rowCollapse
	}
	s, n := it.span(column)
	var sum float32
	cnt := 0
	for i := s; i < s+n && i < len(sizes); i++ {
		if collapse[i] {
			continue
		}
		sum += sizes[i]
		cnt++
	}
	if cnt > 1 {
		sum += gap * float32(cnt-1)
	}
	return sum
}

// contributions returns an item's min-content and max-content
// contributions on an axis (outer sizes). Rows read the item's height at
// its column area's width.
func (g cssGrid) contributions(gr *gGrid, it *gItem, column bool) (minC, maxC float32) {
	ax := 0
	if !column {
		ax = 1
	}
	if it.haveC[ax] {
		return it.minC[ax], it.maxC[ax]
	}
	m := it.margins(column)
	if column {
		minC = qui.MinContentWidth(it.w) + m
		maxC = qui.MaxContentWidth(it.w) + m
	} else {
		if lo, hi, ok := orthogonalInlineContributions(it.w); ok {
			// An orthogonal item's height is its inline size: its min-
			// and max-content inline sizes contribute (css-grid-2 §12.4
			// with css-writing-modes-4 §7.3).
			minC, maxC = lo+m, hi+m
		} else {
			aw := gr.areaSize(it, true) - it.margins(true)
			h := g.itemHeight(it, max(aw, 0))
			minC, maxC = h+m, h+m
		}
	}
	it.minC[ax], it.maxC[ax], it.haveC[ax] = minC, maxC, true
	return
}

// itemWidth is the width an item lays out at in an area of width aw
// (border box): its definite width, else stretch or fit-content.
func (g cssGrid) itemWidth(it *gItem, aw float32) float32 {
	st := it.w.Style()
	if st.Width > 0 || st.WidthSet {
		return clampW(st, st.Width)
	}
	if st.WidthPct > 0 {
		return clampW(st, st.WidthPct*aw+st.PctExtra.W)
	}
	if g.selfStretch(it, true) && !st.MarginLeftAuto && !st.MarginRightAuto {
		return clampW(st, aw)
	}
	return clampW(st, min(max(qui.MinContentWidth(it.w), aw), qui.MaxContentWidth(it.w)))
}

func clampW(st *qui.Style, w float32) float32 {
	if st.MaxWidth > 0 {
		w = min(w, st.MaxWidth)
	}
	return max(w, st.MinWidth, 0)
}

func clampH(st *qui.Style, h float32) float32 {
	if st.MaxHeight > 0 {
		h = min(h, st.MaxHeight)
	}
	return max(h, st.MinHeight, 0)
}

// itemHeight is an item's border-box height laid out at width aw.
func (g cssGrid) itemHeight(it *gItem, aw float32) float32 {
	st := it.w.Style()
	if st.Height > 0 || st.HeightSet {
		return clampH(st, st.Height)
	}
	w := g.itemWidth(it, aw)
	if cs := it.cs; cs != nil && cs.AspectRatio > 0 && w > 0 {
		// A preferred aspect ratio transfers the width (a percentage
		// height is auto while the rows are sized; css-sizing-4 §5.1).
		ins := st.ContentInsets()
		if cs.BoxSizing == "border-box" {
			return clampH(st, w/cs.AspectRatio)
		}
		return clampH(st, max(w-ins.Horizontal(), 0)/cs.AspectRatio+ins.Vertical())
	}
	return clampH(st, qui.MeasureChild(it.w, qui.Size{W: w}).H)
}

// minimumContribution is an item's minimum contribution (§6.6 automatic
// minimum size): its explicit min size, else for a non-scroll container
// the content-based minimum (capped by a definite preferred size).
func (g cssGrid) minimumContribution(gr *gGrid, it *gItem, column bool) float32 {
	st := it.w.Style()
	m := it.margins(column)
	explicitMin := column && st.MinWidth > 0 || !column && st.MinHeight > 0
	if !explicitMin && !gr.contentBasedMinimum(it, column) {
		return m
	}
	if column {
		if st.MinWidth > 0 {
			return st.MinWidth + m
		}
		if it.cs.OverflowScroll || it.cs.raw["overflow"] == "hidden" || it.cs.rawIn("overflow-x") == "hidden" {
			return m
		}
		// css-grid-2 §6.6: the specified size suggestion when the item
		// has a definite width, else the content size suggestion.
		if st.Width > 0 || st.WidthSet {
			return clampW(st, st.Width) + m
		}
		return qui.ContentMinWidth(it.w) + m
	}
	if st.MinHeight > 0 {
		return st.MinHeight + m
	}
	if it.cs.OverflowScroll {
		return m
	}
	mc, _ := g.contributions(gr, it, false)
	return mc
}

// contentBasedMinimum reports whether an item's automatic minimum size in
// an axis is content-based (css-grid-2 §6.6): only when it spans a track
// whose min sizing function is auto and, spanning several tracks, none of
// them flexible. Otherwise min-width:auto is 0 — GitHub's PR page header
// spans its description across `auto auto auto auto 1fr`; taking the
// description's content width there squeezed the title column.
func (gr *gGrid) contentBasedMinimum(it *gItem, column bool) bool {
	tracks := gr.cols
	if !column {
		tracks = gr.rows
	}
	s, n := it.span(column)
	autoMin := false
	for k := s; k < s+n && k < len(tracks); k++ {
		if n > 1 && tracks[k].max.kind == gFlex {
			return false
		}
		if tracks[k].min.kind == gAuto {
			autoMin = true
		}
	}
	return autoMin
}

// --- the track sizing algorithm (§12.3-§12.8) ---

const gInf = float32(math.MaxFloat32)

func (g cssGrid) sizeTracks(gr *gGrid, column bool, avail float32, definite bool, constraint int) []float32 {
	tracks, collapse, gap := gr.cols, gr.colCollapse, gr.colGap
	if !column {
		tracks, collapse, gap = gr.rows, gr.rowCollapse, gr.rowGap
	}
	n := len(tracks)
	base := make([]float32, n)
	growth := make([]float32, n)
	pctBase := avail
	resolve := func(f gTrackFn) (float32, bool) { return f.definite(pctBase, definite) }
	// Percentages against an indefinite size behave as auto (§7.2.1).
	norm := make([]gTrack, n)
	for i, t := range tracks {
		if t.min.kind == gFixed && t.min.hasPct && !definite {
			t.min = gTrackFn{kind: gAuto}
		}
		if t.max.kind == gFixed && t.max.hasPct && !definite {
			t.max = gTrackFn{kind: gAuto}
		}
		if t.max.kind == gFitContent && t.max.hasPct && !definite {
			t.max = gTrackFn{kind: gMaxContent}
		}
		norm[i] = t
	}
	tracks = norm
	// §12.4 initialize.
	for i, t := range tracks {
		if collapse[i] {
			continue
		}
		if v, ok := resolve(t.min); ok {
			base[i] = v
		}
		if v, ok := resolve(t.max); ok {
			growth[i] = v
		} else {
			growth[i] = gInf
		}
		if growth[i] < base[i] {
			growth[i] = base[i]
		}
	}
	isFlex := func(i int) bool { return tracks[i].max.kind == gFlex }
	intrinsicMin := func(i int) bool {
		k := tracks[i].min.kind
		return k == gAuto || k == gMinContent || k == gMaxContent
	}
	intrinsicMax := func(i int) bool {
		k := tracks[i].max.kind
		return k == gAuto || k == gMinContent || k == gMaxContent || k == gFitContent
	}
	// §12.5 resolve intrinsic track sizes: items by increasing span, the
	// ones crossing a flexible track last.
	type entry struct {
		it   *gItem
		s, n int
		flex bool
	}
	var entries []entry
	maxSpan := 1
	for _, it := range g.sizingItems(gr, column) {
		s, sp := it.span(column)
		if s+sp > n {
			continue
		}
		flex := false
		for k := s; k < s+sp; k++ {
			if isFlex(k) {
				flex = true
			}
		}
		entries = append(entries, entry{it, s, sp, flex})
		maxSpan = max(maxSpan, sp)
	}
	underMin := constraint < 0
	underMax := constraint > 0
	for span := 1; span <= maxSpan; span++ {
		for _, e := range entries {
			if e.n != span || e.flex && span > 1 {
				continue
			}
			minC, maxC := g.contributions(gr, e.it, column)
			minimum := g.minimumContribution(gr, e.it, column)
			if underMin || underMax {
				// Sizing under a min/max-content constraint: the limited
				// contributions (§12.5 2nd bullet) — the contribution
				// capped by a fixed max sizing function, floored by the
				// minimum contribution.
				lim := minC
				if underMax {
					lim = maxC
				}
				if span == 1 {
					if v, ok := tracks[e.s].max.definite(pctBase, definite); ok && tracks[e.s].max.kind == gFixed {
						lim = min(lim, v)
					}
				}
				minimum = max(lim, min(minimum, lim))
			}
			if span == 1 {
				i := e.s
				if collapse[i] {
					continue
				}
				t := tracks[i]
				switch t.min.kind {
				case gMinContent:
					base[i] = max(base[i], minC)
				case gMaxContent:
					base[i] = max(base[i], maxC)
				case gAuto:
					base[i] = max(base[i], minimum)
				}
				switch t.max.kind {
				case gMinContent:
					growth[i] = maxNotInf(growth[i], minC)
				case gMaxContent, gAuto:
					growth[i] = maxNotInf(growth[i], maxC)
				case gFitContent:
					arg := t.max
					arg.kind = gFixed
					lim, _ := arg.definite(pctBase, true)
					growth[i] = max(base[i], min(maxC, lim))
				}
				if growth[i] < base[i] {
					growth[i] = base[i]
				}
				continue
			}
			// Spanning items (§12.5.1): distribute the space the item needs
			// beyond its tracks' current sizes.
			span := func(sizes []float32) float32 {
				var s float32
				for k := e.s; k < e.s+e.n; k++ {
					if sizes[k] < gInf {
						s += sizes[k]
					}
				}
				return s + gap*float32(e.n-1)
			}
			grow := func(sizes []float32, need float32, pick func(int) bool, limits []float32) {
				extra := need - span(sizes)
				if extra <= 0 {
					return
				}
				var idx []int
				for k := e.s; k < e.s+e.n; k++ {
					if pick(k) && !collapse[k] {
						idx = append(idx, k)
					}
				}
				if len(idx) == 0 {
					return
				}
				// Equal shares, frozen at their limits, then the rest
				// equally beyond (§12.5.1 step 2.3).
				for extra > 0.001 {
					var open []int
					for _, k := range idx {
						if limits == nil || sizes[k] < limits[k] {
							open = append(open, k)
						}
					}
					if len(open) == 0 {
						share := extra / float32(len(idx))
						for _, k := range idx {
							sizes[k] += share
						}
						return
					}
					share := extra / float32(len(open))
					used := float32(0)
					for _, k := range open {
						add := share
						if limits != nil && limits[k] < gInf && sizes[k]+add > limits[k] {
							add = limits[k] - sizes[k]
						}
						sizes[k] += add
						used += add
					}
					if used <= 0.001 {
						limits = nil
						continue
					}
					extra -= used
				}
			}
			grow(base, minimum, intrinsicMin, growth)
			grow(base, minC, func(k int) bool {
				return tracks[k].min.kind == gMinContent || tracks[k].min.kind == gMaxContent
			}, growth)
			grow(base, maxC, func(k int) bool {
				return tracks[k].min.kind == gMaxContent || tracks[k].min.kind == gAuto && underMax
			}, growth)
			gl := make([]float32, n)
			for k := range gl {
				gl[k] = growth[k]
				if gl[k] >= gInf {
					gl[k] = base[k]
				}
			}
			grow(gl, minC, intrinsicMax, nil)
			grow(gl, maxC, func(k int) bool {
				return tracks[k].max.kind == gMaxContent || tracks[k].max.kind == gAuto
			}, nil)
			for k := e.s; k < e.s+e.n; k++ {
				if intrinsicMax(k) {
					growth[k] = max(gl[k], base[k])
				}
			}
		}
	}
	// Items crossing flexible tracks: their minimum contribution goes to
	// the flexible tracks in proportion to their flex factors.
	for _, e := range entries {
		if !e.flex || e.n == 1 {
			continue
		}
		minimum := g.minimumContribution(gr, e.it, column)
		var sum, flexSum float32
		for k := e.s; k < e.s+e.n; k++ {
			sum += base[k]
			if isFlex(k) {
				flexSum += tracks[k].max.flex
			}
		}
		extra := minimum - sum - gap*float32(e.n-1)
		if extra > 0 && flexSum > 0 {
			for k := e.s; k < e.s+e.n; k++ {
				if isFlex(k) {
					base[k] += extra * tracks[k].max.flex / flexSum
				}
			}
		}
	}
	for i := range growth {
		if growth[i] >= gInf {
			growth[i] = base[i]
		}
		if growth[i] < base[i] {
			growth[i] = base[i]
		}
	}
	gaps := func() float32 {
		c := 0
		for i := range tracks {
			if !collapse[i] {
				c++
			}
		}
		if c <= 1 {
			return 0
		}
		return gap * float32(c-1)
	}
	sum := func(s []float32) float32 {
		var t float32
		for i, v := range s {
			if !collapse[i] && !isFlex(i) {
				t += v
			}
		}
		return t
	}
	// §12.6 maximize tracks.
	if definite && !underMin {
		free := avail - gaps()
		var b float32
		for i := range base {
			if !collapse[i] {
				b += base[i]
			}
		}
		free -= b
		for free > 0.001 {
			var open []int
			for i := range base {
				if !collapse[i] && base[i] < growth[i]-0.001 && !isFlex(i) {
					open = append(open, i)
				}
			}
			if len(open) == 0 {
				break
			}
			share := free / float32(len(open))
			used := float32(0)
			for _, i := range open {
				add := min(share, growth[i]-base[i])
				base[i] += add
				used += add
			}
			free -= used
			if used <= 0.001 {
				break
			}
		}
	} else if !definite && !underMin {
		for i := range base {
			if !isFlex(i) {
				base[i] = growth[i]
			}
		}
	}
	// §12.7 expand flexible tracks.
	var flexSum float32
	hasFlex := false
	for i := range tracks {
		if isFlex(i) && !collapse[i] {
			hasFlex = true
			flexSum += tracks[i].max.flex
		}
	}
	if hasFlex && !underMin {
		var fr float32
		if definite {
			fr = findFrSize(tracks, base, collapse, avail-gaps(), isFlex)
		} else {
			for i := range tracks {
				if isFlex(i) && !collapse[i] {
					f := tracks[i].max.flex
					if f > 1 {
						fr = max(fr, base[i]/f)
					} else {
						fr = max(fr, base[i])
					}
				}
			}
			for _, e := range entries {
				if !e.flex {
					continue
				}
				_, maxC := g.contributions(gr, e.it, column)
				if underMin {
					maxC, _ = g.contributions(gr, e.it, column)
				}
				var fixed, fsum float32
				for k := e.s; k < e.s+e.n; k++ {
					if isFlex(k) {
						fsum += tracks[k].max.flex
					} else {
						fixed += base[k]
					}
				}
				fixed += gap * float32(e.n-1)
				if fsum > 0 {
					left := maxC - fixed
					if fsum < 1 {
						fr = max(fr, left)
					} else {
						fr = max(fr, left/fsum)
					}
				}
			}
		}
		for i := range tracks {
			if isFlex(i) && !collapse[i] {
				base[i] = max(base[i], fr*tracks[i].max.flex)
			}
		}
	}
	// §12.8 stretch auto tracks (content-distribution normal / stretch).
	prop := "justify-content"
	if !column {
		prop = "align-content"
	}
	jc := strings.ToLower(strings.TrimSpace(g.cs.raw[prop]))
	if definite && !underMin && (jc == "" || jc == "normal" || jc == "stretch") {
		free := avail - gaps() - sum(base)
		for i := range base {
			if isFlex(i) && !collapse[i] {
				free -= base[i]
			}
		}
		var autos []int
		for i, t := range tracks {
			if t.max.kind == gAuto && !collapse[i] {
				autos = append(autos, i)
			}
		}
		if free > 0 && len(autos) > 0 {
			for _, i := range autos {
				base[i] += free / float32(len(autos))
			}
		}
	}
	for i := range base {
		if collapse[i] {
			base[i] = 0
		}
	}
	return base
}

func maxNotInf(a, b float32) float32 {
	if a >= gInf {
		return b
	}
	return max(a, b)
}

// findFrSize is §12.7.1: the flex fraction that fills space, treating a
// flexible track whose base size exceeds its share as inflexible.
func findFrSize(tracks []gTrack, base []float32, collapse []bool, space float32, isFlex func(int) bool) float32 {
	inflexible := map[int]bool{}
	for iter := 0; iter < len(tracks)+1; iter++ {
		left := space
		var flexSum float32
		for i := range tracks {
			if collapse[i] {
				continue
			}
			if isFlex(i) && !inflexible[i] {
				flexSum += tracks[i].max.flex
			} else {
				left -= base[i]
			}
		}
		if flexSum < 1 {
			flexSum = max(flexSum, 1)
		}
		frac := max(left, 0) / flexSum
		again := false
		for i := range tracks {
			if isFlex(i) && !inflexible[i] && !collapse[i] && frac*tracks[i].max.flex < base[i] {
				inflexible[i] = true
				again = true
			}
		}
		if !again {
			return frac
		}
	}
	return 0
}

// --- alignment (§10) ---

// contentOffsets applies justify-content / align-content to one axis:
// the start offset and the gap between tracks.
func contentOffsets(value string, free float32, n int, gap float32) (start, gapOut float32) {
	v := strings.ToLower(strings.TrimSpace(value))
	v = strings.TrimPrefix(strings.TrimPrefix(v, "unsafe "), "safe ")
	if free <= 0 && !strings.HasPrefix(strings.TrimSpace(value), "unsafe") {
		switch v {
		case "center", "end", "flex-end", "right":
			if free < 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "safe") {
				return 0, gap
			}
		default:
			return 0, gap
		}
	}
	switch v {
	case "center":
		return free / 2, gap
	case "end", "flex-end", "right":
		return free, gap
	case "space-between":
		if n > 1 {
			return 0, gap + free/float32(n-1)
		}
		return 0, gap
	case "space-around":
		if n > 0 {
			s := free / float32(n)
			return s / 2, gap + s
		}
	case "space-evenly":
		s := free / float32(n+1)
		return s, gap + s
	}
	return 0, gap
}

// selfAlign is an item's justify-self / align-self, resolving auto to the
// container's justify-items / align-items and normal to stretch (start
// for an item with an aspect ratio or a replaced element).
func (g cssGrid) selfAlign(it *gItem, column bool) string {
	if isSubgridAxis(it.cs, column) {
		// A subgrid always fills its area in its subgridded axes
		// (css-grid-2 §9: its self-alignment is ignored there).
		return "stretch"
	}
	self, items := "justify-self", "justify-items"
	if !column {
		self, items = "align-self", "align-items"
	}
	v := strings.ToLower(strings.TrimSpace(it.cs.raw[self]))
	if v == "" || v == "auto" {
		v = strings.ToLower(strings.TrimSpace(g.cs.raw[items]))
		v = strings.TrimPrefix(v, "legacy ")
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "unsafe "), "safe ")
	v = strings.TrimSuffix(strings.TrimSuffix(v, " unsafe"), " safe")
	if v == "" || v == "normal" {
		if e, ok := it.w.(*El); ok && (e.isImg() || e.hasNaturalSize() || e.plainCanvas()) {
			return "start"
		}
		return "stretch"
	}
	return v
}

// selfSafe reports safe overflow alignment on an item's self-alignment
// (css-align-3 §4.4): an item that overflows its area aligns as start.
func (g cssGrid) selfSafe(it *gItem, column bool) bool {
	self, items := "justify-self", "justify-items"
	if !column {
		self, items = "align-self", "align-items"
	}
	v := strings.ToLower(strings.TrimSpace(it.cs.raw[self]))
	if v == "" || v == "auto" {
		v = strings.ToLower(strings.TrimSpace(g.cs.raw[items]))
	}
	return strings.HasPrefix(v, "safe ") || strings.HasSuffix(v, " safe")
}

func (g cssGrid) selfStretch(it *gItem, column bool) bool {
	return g.selfAlign(it, column) == "stretch"
}

// --- qui.Layout ---

func (g cssGrid) Apply(children []qui.Widget, bounds qui.Rect) {
	w, h, wDef, hDef := g.definite(qui.Size{W: bounds.W, H: bounds.H}, false)
	// Once the container's size is known, percentage tracks resolve
	// against it and the tracks are sized again (§12.1 last step).
	hDef = hDef || bounds.H > 0
	gr := g.build(children, w, h, wDef, hDef, 0)
	// Content distribution.
	colsUsed, rowsUsed := 0, 0
	for i := range gr.colSize {
		if !gr.colCollapse[i] {
			colsUsed++
		}
	}
	for i := range gr.rowSize {
		if !gr.rowCollapse[i] {
			rowsUsed++
		}
	}
	totalW := sumTracks(gr.colSize, gr.colCollapse, gr.colGap)
	totalH := sumTracks(gr.rowSize, gr.rowCollapse, gr.rowGap)
	rtl := g.cs.Direction == "rtl"
	cx, cgap := contentOffsets(physicalToLogical(g.cs.raw["justify-content"], rtl), bounds.W-totalW, colsUsed, gr.colGap)
	ry, rgap := contentOffsets(g.cs.raw["align-content"], bounds.H-totalH, rowsUsed, gr.rowGap)
	// A subgrid's own content distribution is ignored in its subgridded
	// axes (css-grid-2 §9.5): its tracks follow the parent's.
	if isSubgridAxis(g.cs, true) {
		cx, cgap = 0, gr.colGap
	}
	if isSubgridAxis(g.cs, false) {
		ry, rgap = 0, gr.rowGap
	}
	colPos := trackPositions(gr.colSize, gr.colCollapse, cgap, bounds.X+cx)
	rowPos := trackPositions(gr.rowSize, gr.rowCollapse, rgap, bounds.Y+ry)
	g.el.layMut().gridGeom = &gridGeom{gr: gr, colPos: colPos, rowPos: rowPos, colGap: cgap, rowGap: rgap, content: bounds, rtl: rtl}
	type placed struct {
		it   *gItem
		r    qui.Rect
		area qui.Rect
	}
	var all []placed
	for _, it := range gr.items {
		if it.col+it.colSpan > len(colPos)-1 || it.row+it.rowSpan > len(rowPos)-1 {
			continue
		}
		ax, ay := colPos[it.col], rowPos[it.row]
		aw := colPos[it.col+it.colSpan] - ax - gapAfter(it.col+it.colSpan, len(gr.colSize), cgap, gr.colCollapse)
		ah := rowPos[it.row+it.rowSpan] - ay - gapAfter(it.row+it.rowSpan, len(gr.rowSize), rgap, gr.rowCollapse)
		area := qui.Rect{X: ax, Y: ay, W: max(aw, 0), H: max(ah, 0)}
		if e, ok := it.w.(*El); ok {
			// A grid item's percentage margins and paddings refer to its
			// grid area (css-grid-2 §6.2).
			e.resolvePctBoxes(area.W)
		}
		r := g.itemRect(it, area, rtl)
		if rtl {
			// Columns run right to left (css-grid-2 §5.1: the inline axis
			// follows direction): lay out logically, then mirror.
			r.X = bounds.X + bounds.W - (r.X - bounds.X) - r.W
		}
		all = append(all, placed{it, r, area})
	}
	// Baseline self-alignment (css-align-3 §9.3), in both axes: the items
	// of a row (column) whose baseline-sharing group aligns at its start
	// edge share a baseline per start line, those aligning at the end one
	// per end line (alignmentBaseline picks the group).
	for _, inline := range []bool{false, true} {
		type key struct {
			line int
			end  bool
		}
		type entry struct {
			b0, size, mStart, mEnd float32
			end                    bool
			k                      key
			ok                     bool
		}
		groups := map[key]float32{}
		ents := make([]entry, len(all))
		for i := range all {
			p := &all[i]
			a := g.selfAlign(p.it, inline)
			if a != "baseline" && a != "first baseline" && a != "last baseline" || baselineCyclic(gr, p.it, inline) {
				continue
			}
			st := p.it.w.Style()
			m := st.Margin
			var ms, me float32
			if inline {
				if st.MarginLeftAuto || st.MarginRightAuto {
					continue
				}
				ms, me = m.Left, m.Right
				if rtl {
					ms, me = me, ms
				}
			} else {
				if st.MarginTopAuto || st.MarginBottomAuto {
					continue
				}
				ms, me = m.Top, m.Bottom
			}
			p.it.w.Layout(p.r)
			size := p.r.H
			if inline {
				size = p.r.W
			}
			b0, end := alignmentBaseline(p.it.w, g.cs, inline, inline && rtl, a == "last baseline", size)
			line, span := p.it.row, p.it.rowSpan
			if inline {
				line, span = p.it.col, p.it.colSpan
			}
			k := key{line, end}
			asc := ms + b0
			if end {
				k.line += span
				asc = me + size - b0
			}
			groups[k] = max(groups[k], asc)
			ents[i] = entry{b0: b0, size: size, mStart: ms, mEnd: me, end: end, k: k, ok: true}
		}
		for i := range all {
			e := ents[i]
			if !e.ok {
				continue
			}
			p := &all[i]
			gp := groups[e.k]
			// The border box's start in the area, along the axis.
			start := gp - e.b0
			areaLen := p.area.H
			if inline {
				areaLen = p.area.W
			}
			if e.end {
				start = areaLen - gp - e.b0 // the shared baseline sits gp before the end
			}
			if !inline {
				p.r.Y = p.area.Y + start
				continue
			}
			if rtl {
				ax := bounds.X + bounds.W - (p.area.X - bounds.X) - p.area.W
				p.r.X = ax + p.area.W - start - p.r.W
			} else {
				p.r.X = p.area.X + start
			}
		}
	}
	for _, p := range all {
		p.it.w.Layout(p.r)
	}
	g.el.layMut().baseItems = g.baselineItems(gr)
	g.el.layMut().baseItemLast = [2]bool{false, true}
}

// baselineItems picks the items the grid container's first and last
// baselines come from (css-grid-2 §11.8): in the first (last) row that
// holds an item, one taking part in that row's baseline-sharing group,
// else the first (last) such item in grid order.
func (g cssGrid) baselineItems(gr *gGrid) [2]qui.Widget {
	var out [2]qui.Widget
	minRow, maxRow := -1, -1
	for _, it := range gr.items {
		if minRow < 0 || it.row < minRow {
			minRow = it.row
		}
		if end := it.row + it.rowSpan; end > maxRow {
			maxRow = end
		}
	}
	if minRow < 0 {
		return out
	}
	order := func(a, b *gItem) bool { // grid order: row-major
		if a.row != b.row {
			return a.row < b.row
		}
		return a.col < b.col
	}
	// Prefer an item of the matching baseline-sharing group, then one of
	// the other group in that row (Chrome takes the row's major baseline),
	// then grid order.
	var firstAny, firstBase, firstOther, lastAny, lastBase, lastOther *gItem
	for _, it := range gr.items {
		a := g.selfAlign(it, false)
		isFirst := a == "baseline" || a == "first baseline"
		isLast := a == "last baseline"
		if it.row == minRow {
			if isFirst && (firstBase == nil || order(it, firstBase)) {
				firstBase = it
			}
			// A last-baseline item shares its end row's baseline.
			if isLast && it.rowSpan == 1 && (firstOther == nil || order(it, firstOther)) {
				firstOther = it
			}
			if firstAny == nil || order(it, firstAny) {
				firstAny = it
			}
		}
		if it.row+it.rowSpan == maxRow {
			if isLast && (lastBase == nil || order(lastBase, it)) {
				lastBase = it
			}
			if isFirst && it.rowSpan == 1 && (lastOther == nil || order(lastOther, it)) {
				lastOther = it
			}
			if lastAny == nil || order(lastAny, it) {
				lastAny = it
			}
		}
	}
	for _, c := range []*gItem{firstOther, firstBase} {
		if c != nil {
			firstAny = c
		}
	}
	for _, c := range []*gItem{lastOther, lastBase} {
		if c != nil {
			lastAny = c
		}
	}
	if firstAny != nil {
		out[0] = firstAny.w
	}
	if lastAny != nil {
		out[1] = lastAny.w
	}
	return out
}

// gapAfter is the gap included before line i in a positions array (none
// after the last track).
func gapAfter(line, n int, gap float32, collapse []bool) float32 {
	return gap // positions[n] carries a trailing gap too (trackPositions)
}

func trackPositions(sizes []float32, collapse []bool, gap, start float32) []float32 {
	pos := make([]float32, len(sizes)+1)
	x := start
	for i, s := range sizes {
		pos[i] = x
		if collapse[i] {
			continue
		}
		x += s
		if i < len(sizes)-1 {
			x += gap
		}
	}
	pos[len(sizes)] = x + gap // so area end = next start - gap
	return pos
}

func sumTracks(sizes []float32, collapse []bool, gap float32) float32 {
	var s float32
	c := 0
	for i, v := range sizes {
		if collapse[i] {
			continue
		}
		s += v
		c++
	}
	if c > 1 {
		s += gap * float32(c-1)
	}
	return s
}

// itemRect places an item in its grid area: size from its own size or
// stretch, then self-alignment and auto margins (§10.3-§10.5).
func (g cssGrid) itemRect(it *gItem, area qui.Rect, rtl bool) qui.Rect {
	st := it.w.Style()
	m := st.Margin
	// An auto margin's used value comes from the free space only.
	if st.MarginLeftAuto {
		m.Left = 0
	}
	if st.MarginRightAuto {
		m.Right = 0
	}
	if st.MarginTopAuto {
		m.Top = 0
	}
	if st.MarginBottomAuto {
		m.Bottom = 0
	}
	in := qui.Rect{X: area.X + m.Left, Y: area.Y + m.Top, W: max(area.W-m.Horizontal(), 0), H: max(area.H-m.Vertical(), 0)}
	w := g.itemWidth(it, in.W)
	if !g.selfStretch(it, true) {
		if bw, ok := orthogonalBlockWidth(it.w, in.H); ok {
			w = bw // its block size, laid out at the area's height
		}
	}
	if cs := it.cs; cs != nil && cs.AspectRatio > 0 && !(st.Width > 0 || st.WidthSet || st.WidthPct > 0) && g.selfAlign(it, true) != "stretch" {
		// A definite height transfers through the preferred aspect
		// ratio (css-sizing-4 §5.1), the area resolving percentages.
		bh, ok := float32(0), false
		switch {
		case st.Height > 0 || st.HeightSet:
			bh, ok = st.Height, true
		case st.HeightPct > 0:
			bh, ok = st.HeightPct*in.H+st.PctExtra.H, true
		}
		if ok {
			ins := st.ContentInsets()
			if cs.BoxSizing == "border-box" {
				w = clampW(st, clampH(st, bh)*cs.AspectRatio)
			} else {
				w = clampW(st, max(clampH(st, bh)-ins.Vertical(), 0)*cs.AspectRatio+ins.Horizontal())
			}
		}
	}
	var rep qui.Size
	if e, ok := it.w.(*El); ok && e.ratioReplaced() && !(st.Width > 0 || st.WidthSet || st.WidthPct > 0) && !g.selfStretch(it, true) {
		// A replaced item keeps its ratio under min / max constraints
		// that resolve against its grid area (CSS 2.1 §10.4 table).
		if sz, ok := e.replacedSize(qui.Size{W: in.W, H: in.H}); ok {
			w, rep = sz.W, sz
		}
	}
	var h float32
	switch {
	case rep.H > 0 && !(st.Height > 0 || st.HeightSet || st.HeightPct > 0) && !g.selfStretch(it, false):
		h = rep.H
	case st.Height > 0 || st.HeightSet:
		h = clampH(st, st.Height)
	case st.HeightPct > 0:
		h = clampH(st, st.HeightPct*in.H+st.PctExtra.H)
	case g.selfStretch(it, false) && !st.MarginTopAuto && !st.MarginBottomAuto:
		h = clampH(st, in.H)
	default:
		h = clampH(st, qui.MeasureChild(it.w, qui.Size{W: w}).H)
	}
	autoS, autoE := st.MarginLeftAuto, st.MarginRightAuto
	if rtl {
		autoS, autoE = autoE, autoS
		in.X = area.X + m.Right
	}
	var flipX, flipY bool
	if it.cs != nil {
		// self-start / self-end follow the item's own writing mode and
		// direction (css-align-3 §4.1); x is laid out logically here
		// (mirrored afterwards for rtl), so an rtl grid flips it back.
		flipX, flipY = it.cs.selfStartFlips()
		flipX = flipX != rtl
	}
	ja := selfSideIn(physicalToLogical(g.selfAlign(it, true), rtl), flipX)
	aa := selfSideIn(g.selfAlign(it, false), flipY)
	if in.W-w < 0 && g.selfSafe(it, true) {
		ja = "start"
	}
	if in.H-h < 0 && g.selfSafe(it, false) {
		aa = "start"
	}
	x := in.X + alignOffset(ja, in.W-w, autoS, autoE)
	y := in.Y + alignOffset(aa, in.H-h, st.MarginTopAuto, st.MarginBottomAuto)
	return qui.Rect{X: x, Y: y, W: w, H: h}
}

// selfSideIn resolves self-start / self-end to start / end of the axis
// they are laid out in; flip says the item's own start is that axis' end.
func selfSideIn(v string, flip bool) string {
	switch v {
	case "self-start":
		if flip {
			return "end"
		}
		return "start"
	case "self-end":
		if flip {
			return "start"
		}
		return "end"
	}
	return v
}

func alignOffset(v string, free float32, autoStart, autoEnd bool) float32 {
	if autoStart || autoEnd {
		if free <= 0 {
			return 0
		}
		switch {
		case autoStart && autoEnd:
			return free / 2
		case autoStart:
			return free
		}
		return 0
	}
	safe := false
	if free < 0 && safe {
		return 0
	}
	switch v {
	case "center":
		return free / 2
	case "end", "self-end", "flex-end", "right":
		return free
	}
	return 0
}

// Measure reports the grid's content size for avail (§12.1 with the
// container's available inline size; rows sized from content).
// MeasuresEmpty: explicit tracks size an empty grid (qui.EmptyMeasurer).
func (g cssGrid) MeasuresEmpty() bool { return true }

func (g cssGrid) Measure(children []qui.Widget, avail qui.Size) qui.Size {
	w := avail.W
	wDef := w > 0
	st := g.el.Style()
	hDef := st.Height > 0 || st.HeightSet
	h := avail.H
	if !hDef {
		h = 0
	}
	gr := g.build(children, w, h, wDef, hDef, 0)
	// qui's Measure reports the content size the children need: the
	// width shrinks to fit (a block-level container still fills, which its
	// parent's flow decides), the height is the rows laid out at avail.
	cw := sumTracks(gr.colSize, gr.colCollapse, gr.colGap)
	if wDef {
		cw = min(max(g.MinContentWidth(children), w), g.MaxContentWidth(children))
	}
	return qui.Size{W: cw, H: sumTracks(gr.rowSize, gr.rowCollapse, gr.rowGap)}
}

// MinContentWidth / MaxContentWidth size the columns under a min- or
// max-content constraint (§12.1, the grid container's intrinsic sizes).
func (g cssGrid) MinContentWidth(children []qui.Widget) float32 {
	gr := g.build(children, 0, 0, false, false, -1, true)
	return sumTracks(gr.colSize, gr.colCollapse, gr.colGap)
}

func (g cssGrid) MaxContentWidth(children []qui.Widget) float32 {
	gr := g.build(children, 0, 0, false, false, 1, true)
	return sumTracks(gr.colSize, gr.colCollapse, gr.colGap)
}

// gap resolves column-gap / row-gap (normal is 0 in a grid; a percentage
// resolves against the content box when definite, else 0).
func (g cssGrid) gap(prop string, base float32, definite bool) float32 {
	v, ok := g.cs.raw[prop]
	if !ok {
		for _, sh := range []string{"gap", "grid-gap"} {
			if gv, ok2 := g.cs.raw[sh]; ok2 {
				parts := topLevelValues(gv)
				if len(parts) > 0 {
					v = parts[0]
					if prop == "column-gap" && len(parts) > 1 {
						v = parts[1]
					}
				}
				break
			}
		}
	}
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "normal") {
		return 0
	}
	px, frac, _, ok := parseLengthPct(v, g.fs())
	if !ok {
		return 0
	}
	if definite {
		px += frac * base
	}
	return max(px, 0)
}

// topLevelValues splits a value into its top-level component values.
func topLevelValues(v string) []string {
	var out []string
	for _, c := range csssyntax.ParseComponentValues(v) {
		if c.Type != csssyntax.Whitespace {
			out = append(out, csssyntax.SerializeComponentValues([]csssyntax.ComponentValue{c}))
		}
	}
	return out
}

// physicalToLogical maps left / right in an inline-axis alignment value to
// start / end for the direction (css-align-3 §4.1).
func physicalToLogical(v string, rtl bool) string {
	l := strings.ToLower(strings.TrimSpace(v))
	switch {
	case strings.HasSuffix(l, "left"):
		if rtl {
			return strings.TrimSuffix(l, "left") + "end"
		}
		return strings.TrimSuffix(l, "left") + "start"
	case strings.HasSuffix(l, "right"):
		if rtl {
			return strings.TrimSuffix(l, "right") + "start"
		}
		return strings.TrimSuffix(l, "right") + "end"
	}
	return l
}

// AbsoluteContainingBlock is the grid area of an absolutely positioned
// child (css-grid-2 §9.1): its lines resolve against the grid; an auto
// line, or one outside the implicit grid, is the padding edge.
func (g cssGrid) AbsoluteContainingBlock(child qui.Widget, padding qui.Rect) (qui.Rect, bool) {
	geo := g.el.lay().gridGeom
	e, ok := child.(*El)
	if geo == nil || !ok || e.lastCS == nil {
		return qui.Rect{}, false
	}
	gr := geo.gr
	padLo := func(column bool) float32 {
		if column {
			return padding.X
		}
		return padding.Y
	}
	padHi := func(column bool) float32 {
		if column {
			return padding.X + padding.W
		}
		return padding.Y + padding.H
	}
	edges := func(column bool) (lo, hi float32) {
		ax, shift, pos, gap := gr.rowAxis, gr.shiftR, geo.rowPos, geo.rowGap
		lo, hi = padding.Y, padding.Y+padding.H
		if column {
			ax, shift, pos, gap = gr.colAxis, gr.shiftC, geo.colPos, geo.colGap
			lo, hi = padding.X, padding.X+padding.W
		}
		s, en := gridLines(e.lastCS, column)
		n := len(pos) - 1 // lines 0..n in the implicit grid
		line := func(l gLine, start bool) (int, bool) {
			if l.auto || l.span {
				return 0, false
			}
			k := ax.resolveLine(l, start) - 1 + shift
			if k < 0 || k > n {
				return 0, false
			}
			return k, true
		}
		// A named line past either end of the grid (an unknown name
		// resolves to the first implicit line after it, as Blink does) is
		// that padding edge; start and end then swap if crossed.
		outside := func(l gLine, start bool) (float32, bool) {
			if l.auto || l.span || l.name == "" {
				return 0, false // a numbered line past the grid acts as auto
			}
			k := ax.resolveLine(l, start) - 1 + shift
			switch {
			case k > n:
				return padHi(column), true
			case k < 0:
				return padLo(column), true
			}
			return 0, false
		}
		_, sOut := outside(s, true)
		_, eOut := outside(en, false)
		both := sOut && eOut // both unknown: auto / auto
		if k, ok := line(s, true); ok {
			lo = pos[k]
		} else if v, ok := outside(s, true); ok && !both {
			lo = v
		}
		if v, ok := outside(en, false); ok && !both {
			hi = v
		}
		if k, ok := line(en, false); ok {
			hi = pos[k]
			if k > 0 {
				hi -= gap // the end line sits before the gap
			}
			if k == n {
				hi = pos[k] - gap
			}
		}
		if s.span && !en.auto && !en.span {
			if k, ok := line(en, false); ok {
				if st := k - max(s.n, 1); st >= 0 {
					lo = pos[st]
				}
			}
		}
		if en.span && !s.auto && !s.span {
			if k, ok := line(s, true); ok {
				if ek := k + max(en.n, 1); ek <= n {
					hi = pos[ek] - gap
				}
			}
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		return lo, hi
	}
	x0, x1 := edges(true)
	y0, y1 := edges(false)
	r := qui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	if geo.rtl {
		// Columns run right to left: a grid line mirrors within the
		// content box, as the in-flow items do; a padding edge (auto or
		// an outside line) becomes the opposite padding edge.
		c := geo.content
		mirror := func(v float32) float32 {
			switch v {
			case padding.X:
				return padding.X + padding.W
			case padding.X + padding.W:
				return padding.X
			}
			return 2*c.X + c.W - v
		}
		a, b := mirror(x1), mirror(x0)
		if a > b {
			a, b = b, a
		}
		r.X, r.W = a, b-a
	}
	return r, true
}

// sizingItems are the items whose contributions size the tracks of one
// axis: the grid's items, except that a subgrid in that axis gives way to
// its own items, placed in the parent's tracks it spans (css-grid-2 §9.1,
// "the subgrid's items participate in the parent's track sizing").
func (g cssGrid) sizingItems(gr *gGrid, column bool) []*gItem {
	ax := 0
	if !column {
		ax = 1
	}
	if gr.sizing[ax] != nil {
		return gr.sizing[ax]
	}
	out := make([]*gItem, 0, len(gr.items))
	for _, it := range gr.items {
		sub, ok := it.w.(*El)
		if !ok || !isSubgridAxis(it.cs, column) {
			out = append(out, it)
			continue
		}
		subs := subgridItems(sub, it, column, [2][][]string{lineNamesOver(gr.colAxis.names, it.col, it.colSpan), lineNamesOver(gr.rowAxis.names, it.row, it.rowSpan)})
		if subs == nil {
			out = append(out, it)
			continue
		}
		out = append(out, subs...)
	}
	gr.sizing[ax] = out
	return out
}

// subgridItems places a subgrid's in-flow children and translates them
// into the parent's tracks along one axis (nil when it has none). A child
// that is a subgrid in that axis too gives way to its own items, and so
// on down.
func subgridItems(sub *El, parent *gItem, column bool, parentNames [2][][]string) []*gItem {
	cs := sub.lastCS
	if cs == nil {
		return nil
	}
	var kids []qui.Widget
	for _, k := range sub.ChildList() {
		if ke, ok := k.(*El); ok && (ke.displayNone || ke.lastCS == nil || ke.lastCS.Position == "absolute" || ke.lastCS.Position == "fixed") {
			continue
		}
		kids = append(kids, k)
	}
	if len(kids) == 0 {
		return nil
	}
	pStart, pSpan := parent.span(column)
	sg := cssGrid{el: sub, cs: cs, placeOnly: true}
	sg.subSpan = [2]int{parent.colSpan, parent.rowSpan}
	sg.subNames = parentNames
	sgr := sg.build(kids, 0, 0, false, false, -1)
	st := sub.Style()
	ins := st.ContentInsets()
	lead, trail := st.Margin.Left+ins.Left, st.Margin.Right+ins.Right
	if !column {
		lead, trail = st.Margin.Top+ins.Top, st.Margin.Bottom+ins.Bottom
	}
	ax := 0
	if !column {
		ax = 1
	}
	var out []*gItem
	for _, it := range sgr.items {
		c := *it
		c.haveC = [2]bool{}
		c.edgeLead, c.edgeTrail = [2]float32{}, [2]float32{}
		s, n := c.span(column)
		s = min(max(s, 0), pSpan-1)
		n = max(min(n, pSpan-s), 1)
		if s == 0 {
			c.edgeLead[ax] = parent.edgeLead[ax] + lead
		}
		if s+n == pSpan {
			c.edgeTrail[ax] = parent.edgeTrail[ax] + trail
		}
		// The other axis is the subgrid's own: the item spans the whole
		// subgrid there as far as the parent's sizing is concerned.
		if column {
			c.col, c.colSpan = pStart+s, n
			c.row, c.rowSpan = parent.row, parent.rowSpan
		} else {
			c.row, c.rowSpan = pStart+s, n
			c.col, c.colSpan = parent.col, parent.colSpan
		}
		if ce, ok := c.w.(*El); ok && isSubgridAxis(c.cs, column) {
			nn := [2][][]string{lineNamesOver(sgr.colAxis.names, it.col, it.colSpan), lineNamesOver(sgr.rowAxis.names, it.row, it.rowSpan)}
			if nested := subgridItems(ce, &c, column, nn); nested != nil {
				out = append(out, nested...)
				continue
			}
		}
		out = append(out, &c)
	}
	return out
}

// subgridSpan is how many parent tracks this grid spans in a subgridded
// axis, and the parent's line names over them (0 when the axis is not
// subgridded or the parent is unknown).
func (g cssGrid) subgridSpan(column bool) (int, [][]string) {
	if !isSubgridAxis(g.cs, column) {
		return 0, nil
	}
	ax := 0
	if !column {
		ax = 1
	}
	if g.subSpan[ax] > 0 {
		return g.subSpan[ax], g.subNames[ax]
	}
	p := g.el.ParentEl()
	if p == nil || p.lay().gridGeom == nil || p.lay().gridGeom.gr == nil {
		return 0, nil
	}
	pg := p.lay().gridGeom.gr
	for _, x := range pg.items {
		if x.w == qui.Widget(g.el) {
			if column {
				return x.colSpan, lineNamesOver(pg.colAxis.names, x.col, x.colSpan)
			}
			return x.rowSpan, lineNamesOver(pg.rowAxis.names, x.row, x.rowSpan)
		}
	}
	return 0, nil
}

// lineNamesOver copies the names of lines start..start+n.
func lineNamesOver(names [][]string, start, n int) [][]string {
	out := make([][]string, n+1)
	for i := range out {
		if j := start + i; j >= 0 && j < len(names) {
			out[i] = append([]string(nil), names[j]...)
		}
	}
	return out
}

// subgridTrackList is the explicit track list of a subgridded axis: n
// tracks, sized by the parent (auto stands in while placing), with the
// parent's line names plus the subgrid's own <line-name-list> (css-grid-2
// §9.3).
func subgridTrackList(n int, inherited [][]string, src string) (tracks []gTrack, names [][]string, from, to int) {
	tracks = make([]gTrack, n)
	for i := range tracks {
		tracks[i] = gTrack{min: gTrackFn{kind: gAuto}, max: gTrackFn{kind: gAuto}}
	}
	names = make([][]string, n+1)
	for i := range names {
		if i < len(inherited) {
			names[i] = append(names[i], inherited[i]...)
		}
	}
	rest := strings.TrimSpace(src)
	if len(rest) >= 7 {
		rest = strings.TrimSpace(rest[7:]) // after "subgrid"
	}
	line := 0
	for line <= n {
		open := strings.IndexByte(rest, '[')
		if open < 0 {
			break
		}
		cl := strings.IndexByte(rest[open:], ']')
		if cl < 0 {
			break
		}
		names[line] = append(names[line], strings.Fields(rest[open+1:open+cl])...)
		rest = rest[open+cl+1:]
		line++
	}
	return tracks, names, 0, 0
}
