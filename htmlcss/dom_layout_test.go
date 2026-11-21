package htmlcss

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// Differential test: qui's htmlcss layout geometry against real Chrome.
//
// Each fixture in testdata/layout is an HTML page (<name>.html).
// widgets/scripts/web/dom-layout.mjs loads it in Chrome and records the
// border box (getBoundingClientRect, page coordinates) of every element with
// an id; the result is committed as <name>.golden.json, so this test never
// needs Chrome.
//
// Here the same page is rendered through htmlcss at the same viewport width,
// each id'd El's bounds are mapped to window coordinates and compared field
// by field (x, y, w, h) within a tolerance: domLayoutTolerance by default,
// or the element's data-tol attribute.
//
// Goldens recorded since RFC 0006 P0 also carry, where Chrome could measure
// them, each element's own text fragments per line ("text", from
// Range.getClientRects), the scroll extents of non-visible-overflow boxes
// ("scroll") and the first line's baseline ("baseline"); see
// dom-layout.mjs. Each is compared only where the golden has it, so older
// goldens keep their meaning. qui's side reads the fragments off the laid
// out InlineBox / Label that hosts the element's own text (domLayoutTexts). Fixtures use font-family GoRegular,
// which both sides load from the same Go Regular TTF, so text-driven sizes
// come from identical metrics.
//
// Refresh the goldens (needs Chrome + puppeteer-core, see the script):
//
//	REFRESH_REF=1 go test ./htmlcss -run DOMLayout
//
// A difference qui knowingly has goes in domLayoutAllowlist with its reason.
// An entry that matches no difference fails the test, so the list shrinks as
// fixes land instead of hiding them.

// domLayoutViewport must match VIEWPORT in dom-layout.mjs.
var domLayoutViewport = qui.Size{W: 640, H: 480}

// domLayoutTolerance is the default per-field slack in px: Chrome lays out
// in 1/64 px units and rounds text metrics differently from qui.
const domLayoutTolerance = 1

// domLayoutAllow excuses one cell — fields ("x", "y", "w", "h", "text",
// "scroll", "baseline", or "missing" when qui has no El for the id; "*" for
// any) of the ids matching `id` in the fixtures matching `fixture`
// (path.Match patterns).
//
// gap names what the difference is, so the list can be counted per gap as
// fixes land (TestDOMAllowlistGaps): "NN:ID" is a gap of the merged audit
// report docs/audit/merged/NN-*.md (01:H7, 03:5, 05:M24; 03 numbers its
// rows), "qui:<topic>" a deliberate or not yet audited qui behaviour.
type domLayoutAllow struct {
	fixture, id, field, gap, reason string
}

var domLayoutAllowlist = []domLayoutAllow{
	// Documented limits (COVERAGE.md).

	// A non-replaced inline element (a <span> kept as its own widget, e.g.
	// because it has an id) is a line-height-tall box in qui; Chrome reports
	// its content area (the font's ascent + descent), which is shorter.
	{"inline-text", "[cr]-span", "h", "qui:inline-box-height", "an inline element's box is line-height tall, Chrome's is the font's content area"},
	{"controls", "l1", "h", "qui:inline-box-height", "an inline element's box is line-height tall, Chrome's is the font's content area"},
	// Native control metrics: qui's backing widgets size their own chrome.
	{"controls", "sel", "w", "qui:native-controls", "the native <select> trigger's padding and arrow are ~5px wider than Chrome's"},
	{"controls", "d5", "h", "qui:native-controls", "the native <select> box is 22px tall, Chrome's 19px — its line grows by 2px"},
	{"controls", "d6", "h", "qui:native-controls", "a <textarea>'s baseline sits on its last line in Chrome, at its bottom edge here"},

	// A table row is not a box of its own: its cells sit on the table's
	// grid, so a row element has no geometry (Chrome reports the row band).
	{"web-table", "dr[12]", "y", "qui:table-row-box", "a table row has no box; its cells sit on the table's grid"},
	{"web-table", "dr[12]", "w", "qui:table-row-box", "a table row has no box; its cells sit on the table's grid"},
	{"web-table", "dr[12]", "h", "qui:table-row-box", "a table row has no box; its cells sit on the table's grid"},

	// Undocumented differences — each a fix candidate.
	{"pre-wrap", "flex-short", "h", "04:G24", "flex items have no content-based automatic minimum (min-height: auto): qui shrinks text below its content in a too-short column"},
	{"pre-wrap", "trailing", "h", "qui:pre-wrap-final-newline", "a pre-wrap text's final newline adds an empty line in qui; Chrome ends the text there"},

	// RFC 0006 P0 baseline: percentages against the containing block
	// (percent.html). Each entry goes when its gap closes.
	{"percent", "ratio", "h", "03:5", "in-flow percentage padding resolves against 0 (padding-bottom: 56.25%)"},
	{"percent", "cb1", "h", "03:5", "in-flow percentage padding resolves against 0 (its children's padding: 5% 10%, 56.25%)"},
	{"percent", "pad", "y", "03:5", "the box sits where #ratio's lost percentage padding put it"},
	{"percent", "pad", "h", "03:5", "in-flow percentage padding resolves against 0 (padding: 5% 10%)"},
	{"percent", "pad", "text", "03:5", "its text sits inside percentage padding that resolves against 0 (padding: 5% 10%)"},
	{"percent", "pad", "baseline", "03:5", "its text sits inside percentage padding that resolves against 0 (padding: 5% 10%)"},
	{"percent", "m5", "x", "03:5", "in-flow percentage margin resolves against 0 (margin: 0 5%)"},
	{"percent", "m5", "w", "03:5", "in-flow percentage margin resolves against 0 (margin: 0 5%)"},
	{"percent", "mw*", "w", "03:1", "max-width: calc(%) / min(%) resolves against 0 at cascade time (and becomes the 1/1024 zero sentinel)"},
	{"percent", "lcalc", "x", "03:1", "inset calc(50% - 100px) resolves its percentage against 0"},
	{"percent", "tneg", "y", "03:1", "a negative percentage inset (top: -50%) is dropped"},
	{"percent", "rel*", "x", "03:15", "position: relative ignores percentage insets (left: 10%)"},
	{"percent", "relt", "y", "03:15", "position: relative ignores percentage insets (top: 10%)"},
}

type domLayoutGolden struct {
	Fixture  string                `json:"fixture"`
	Viewport [2]float32            `json:"viewport"`
	Boxes    map[string][4]float32 `json:"boxes"`
	// Since RFC 0006 P0; absent from older goldens (see dom-layout.mjs).
	Chromium *struct {
		Product  string `json:"product"`
		Revision string `json:"revision"`
	} `json:"chromium"`
	Text     map[string][][4]float32 `json:"text"`
	Scroll   map[string][2]float32   `json:"scroll"`
	Baseline map[string]float32      `json:"baseline"`
}

var domLayoutFields = [4]string{"x", "y", "w", "h"}

func TestDOMLayout(t *testing.T) {
	dir := filepath.Join("testdata", "layout")
	if os.Getenv("REFRESH_REF") == "1" {
		node := os.Getenv("NODE_BIN")
		if node == "" {
			node = "node"
		}
		cmd := exec.Command(node, filepath.Join("..", "widgets", "scripts", "web", "dom-layout.mjs"))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("regenerating goldens: %v (first run: npm ci --prefix widgets/scripts/web)", err)
		}
	}
	if err := qui.LoadFontVariantFromBytes("GoRegular", qui.FontWeightNormal, false, goregular.TTF); err != nil {
		t.Fatalf("register GoRegular: %v", err)
	}
	// The variable-face fixture exercises shaping order independently of OS fonts.
	variable, err := os.ReadFile("../internal/typeset/testdata/variable-shaping-fixture.ttf")
	if err != nil {
		t.Fatal(err)
	}
	if err := qui.LoadFontVariantsFromBytes("LayoutVariable", []qui.FontWeight{400, 700}, false, variable); err != nil {
		t.Fatal(err)
	}
	pages, err := filepath.Glob(filepath.Join(dir, "*.html"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("no fixtures in %s (%v)", dir, err)
	}
	used := make([]bool, len(domLayoutAllowlist))
	for _, p := range pages {
		name := strings.TrimSuffix(filepath.Base(p), ".html")
		t.Run(name, func(t *testing.T) { runDOMLayoutFixture(t, dir, name, used) })
	}
	if t.Failed() {
		return
	}
	for i, a := range domLayoutAllowlist {
		if !used[i] {
			t.Errorf("allowlist entry {%s / %s / %s} matches no difference any more — qui agrees with Chrome now, delete it",
				a.fixture, a.id, a.field)
		}
	}
}

func runDOMLayoutFixture(t *testing.T, dir, name string, used []bool) {
	if name == "web-hyphens-auto" && runtime.GOOS != "darwin" {
		t.Skip("golden uses the macOS hyphenation dictionary")
	}
	html, err := os.ReadFile(filepath.Join(dir, name+".html"))
	if err != nil {
		t.Fatal(err)
	}
	var golden domLayoutGolden
	readJSON(t, filepath.Join(dir, name+".golden.json"), &golden)
	if golden.Viewport != [2]float32{domLayoutViewport.W, domLayoutViewport.H} {
		t.Fatalf("golden viewport %v, test viewport %v — regenerate with REFRESH_REF=1", golden.Viewport, domLayoutViewport)
	}

	// web-* fixtures (and p1-web-*) are pages as a browser lays them out
	// (SetWebCompat).
	web := strings.HasPrefix(name, "web-") || strings.HasPrefix(name, "p1-web-")
	if web {
		SetWebCompat(true)
		defer SetWebCompat(false)
	}
	obs := domLayoutObserve(string(html), web)
	got := obs.boxes

	ids := make([]string, 0, len(golden.Boxes))
	for id := range golden.Boxes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var diffs []string
	for _, id := range ids {
		want := golden.Boxes[id]
		box, ok := got[id]
		if !ok {
			if !domLayoutExcuse(name, id, "missing", used) {
				diffs = append(diffs, fmt.Sprintf("#%s: missing (htmlcss built no El for it)", id))
			}
			continue
		}
		var bad []string
		for i, f := range domLayoutFields {
			d := box.r[i] - want[i]
			if d < 0 {
				d = -d
			}
			if d > box.tol && !domLayoutExcuse(name, id, f, used) {
				bad = append(bad, fmt.Sprintf("%s chrome=%g qui=%g", f, want[i], box.r[i]))
			}
		}
		if len(bad) > 0 {
			diffs = append(diffs, fmt.Sprintf("#%s: %s", id, strings.Join(bad, ", ")))
		}
	}
	diffs = append(diffs, domLayoutCompareExtras(name, &golden, obs, used)...)
	if len(diffs) > 0 {
		t.Errorf("%d boxes differ from Chrome:\n  %s", len(diffs), strings.Join(diffs, "\n  "))
	}
}

// domLayoutCompareExtras compares the fields newer goldens carry beyond
// border boxes (text fragments, scroll extents, baselines), each only for
// the ids the golden recorded it for.
func domLayoutCompareExtras(name string, golden *domLayoutGolden, obs domLayoutObservation, used []bool) []string {
	var diffs []string
	tolOf := func(id string) float32 {
		if b, ok := obs.boxes[id]; ok {
			return b.tol
		}
		return domLayoutTolerance
	}
	near := func(a, b, tol float32) bool { return a-b <= tol && b-a <= tol }
	for _, id := range sortedKeys(golden.Text) {
		want, got, tol := golden.Text[id], obs.text[id], tolOf(id)
		var bad string
		if len(got) != len(want) {
			bad = fmt.Sprintf("text lines chrome=%d %v qui=%d %v", len(want), want, len(got), got)
		} else {
		lines:
			for i := range want {
				for j := range 4 {
					if !near(got[i][j], want[i][j], tol) {
						bad = fmt.Sprintf("text line %d chrome=%v qui=%v", i, want[i], got[i])
						break lines
					}
				}
			}
		}
		if bad != "" && !domLayoutExcuse(name, id, "text", used) {
			diffs = append(diffs, fmt.Sprintf("#%s: %s", id, bad))
		}
	}
	for _, id := range sortedKeys(golden.Scroll) {
		want, tol := golden.Scroll[id], tolOf(id)
		got, ok := obs.scroll[id]
		if ok && near(got[0], want[0], tol) && near(got[1], want[1], tol) || domLayoutExcuse(name, id, "scroll", used) {
			continue
		}
		if ok {
			diffs = append(diffs, fmt.Sprintf("#%s: scroll chrome=%v qui=%v", id, want, got))
		} else {
			diffs = append(diffs, fmt.Sprintf("#%s: scroll chrome=%v qui=none", id, want))
		}
	}
	for _, id := range sortedKeys(golden.Baseline) {
		want, tol := golden.Baseline[id], tolOf(id)
		got, ok := obs.baseline[id]
		if ok && near(got, want, tol) || domLayoutExcuse(name, id, "baseline", used) {
			continue
		}
		if ok {
			diffs = append(diffs, fmt.Sprintf("#%s: baseline chrome=%g qui=%g", id, want, got))
		} else {
			diffs = append(diffs, fmt.Sprintf("#%s: baseline chrome=%g qui=none", id, want))
		}
	}
	return diffs
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// domLayoutExcuse reports whether an allowlist entry covers the cell,
// marking every entry that does as used.
func domLayoutExcuse(fixture, id, field string, used []bool) bool {
	excused := false
	for i, a := range domLayoutAllowlist {
		fixOK, _ := path.Match(a.fixture, fixture)
		idOK, _ := path.Match(a.id, id)
		if fixOK && idOK && (a.field == "*" || a.field == field) {
			used[i] = true
			excused = true
		}
	}
	return excused
}

type domLayoutBox struct {
	r   [4]float32
	tol float32
}

// domLayoutBoxes renders html through htmlcss at the fixture viewport and
// returns every id'd El's border box in window coordinates.
func domLayoutBoxes(html string, document bool) map[string]domLayoutBox {
	return domLayoutObserve(html, document).boxes
}

// domLayoutObservation is what TestDOMLayout reads off a laid-out page, by
// element id, in window coordinates.
type domLayoutObservation struct {
	boxes    map[string]domLayoutBox
	text     map[string][][4]float32 // own text fragments, one per line
	scroll   map[string][2]float32   // scrollWidth, scrollHeight
	baseline map[string]float32      // first own-text line's baseline
}

// domLayoutObserve renders html through htmlcss at the fixture viewport and
// observes every id'd El: its border box, the text fragments of its own
// text, its first baseline, and its scroll extents.
func domLayoutObserve(html string, document bool) domLayoutObservation {
	win := qui.NewTestWindow(domLayoutViewport)
	res := RenderDoc(html, "", Options{ViewportWidth: domLayoutViewport.W, ViewportHeight: domLayoutViewport.H,
		Window: win, DocumentRoot: document, ScriptDOM: strings.Contains(html, "<!-- ScriptDOM -->")})
	win.SetRoot(res.Root)
	sz := res.Root.Measure(qui.Size{W: domLayoutViewport.W, H: 0})
	res.Root.Layout(qui.Rect{W: domLayoutViewport.W, H: max(sz.H, domLayoutViewport.H)})

	out := map[string]domLayoutBox{}
	for id, w := range res.ByID {
		el, ok := w.(*El)
		if !ok {
			continue
		}
		b := el.Bounds()
		p := qui.LocalPointToWindow(el, qui.Point{X: b.X, Y: b.Y})
		tol := float32(domLayoutTolerance)
		if v, ok := el.Attr("data-tol"); ok {
			if f, err := strconv.ParseFloat(v, 32); err == nil {
				tol = float32(f)
			}
		}
		out[id] = domLayoutBox{r: [4]float32{p.X, p.Y, b.W, b.H}, tol: tol}
	}
	obs := domLayoutObservation{boxes: out, text: map[string][][4]float32{},
		scroll: map[string][2]float32{}, baseline: map[string]float32{}}
	frags := domLayoutTexts(res.Root)
	byOwner := map[*El][]domTextFrag{}
	for _, f := range frags {
		byOwner[f.owner] = append(byOwner[f.owner], f)
	}
	for id, w := range res.ByID {
		el, ok := w.(*El)
		if !ok {
			continue
		}
		if own := byOwner[el]; len(own) > 0 {
			obs.text[id] = domMergeLines(own)
			// The first line the element's own text sits on: its earliest
			// fragment in line order.
			first := own[0]
			for _, f := range own[1:] {
				if f.r.Y < first.r.Y-0.5 || (absf(f.r.Y-first.r.Y) <= 0.5 && f.r.X < first.r.X) {
					first = f
				}
			}
			obs.baseline[id] = first.baseline
		}
		if sz, ok := domLayoutScrollExtent(el, frags); ok {
			obs.scroll[id] = sz
		}
	}
	return obs
}

// domTextFrag is one laid-out fragment of an element's own text (its text
// node children, in DOM terms), in window coordinates: its content-area
// rect, as Range.getClientRects reports it, and its baseline.
type domTextFrag struct {
	owner    *El
	host     qui.Widget // the InlineBox / Label that laid it out
	r        qui.Rect
	baseline float32
}

// domLayoutTexts collects every text fragment under root, attributed to the
// element whose own text it is: an InlineBox fragment to the folded inline
// element (span) it sits in, else to the element hosting the run; a Label's
// lines to the element hosting the Label. Whitespace-only fragments are
// skipped, as dom-layout.mjs skips them.
func domLayoutTexts(root qui.Widget) []domTextFrag {
	var out []domTextFrag
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		switch t := w.(type) {
		case *widgets.InlineBox:
			out = append(out, domInlineBoxFrags(t)...)
		case *widgets.Label:
			out = append(out, domLabelFrags(t)...)
		}
		if c, ok := w.(interface{ ChildList() []qui.Widget }); ok {
			for _, k := range c.ChildList() {
				if k != nil {
					walk(k)
				}
			}
		}
	}
	walk(root)
	return out
}

// domOwnerEl is the nearest El at or above w in the widget tree.
func domOwnerEl(w qui.Widget) *El {
	for w != nil {
		if el, ok := w.(*El); ok {
			return el
		}
		w = w.Parent()
	}
	return nil
}

func domInlineBoxFrags(ib *widgets.InlineBox) []domTextFrag {
	host := domOwnerEl(ib.Parent())
	lay, ok := ib.EditLayout()
	if !ok || host == nil || host.displayNone {
		return nil
	}
	b := ib.Bounds()
	var out []domTextFrag
	for _, line := range lay.Lines {
		for _, f := range line.Frags {
			if f.Box || f.Tab || strings.TrimSpace(f.Text) == "" || f.Rect.W <= 0 {
				continue
			}
			owner := host
			if f.Span != 0 {
				// The span's Source is the folded element; SpanSourceAt maps
				// a point (in the box's Bounds space) on its fragment to it.
				src, ok := ib.SpanSourceAt(qui.Point{X: b.X + f.Rect.X + f.Rect.W/2, Y: b.Y + line.Y + line.Height/2})
				if el, isEl := src.(*El); ok && isEl {
					owner = el
				}
			}
			p := qui.LocalPointToWindow(ib, qui.Point{X: b.X + f.Rect.X, Y: b.Y + f.Rect.Y})
			base := qui.LocalPointToWindow(ib, qui.Point{Y: b.Y + line.Baseline}).Y - f.BaselineShift
			out = append(out, domTextFrag{owner: owner, host: ib, r: qui.Rect{X: p.X, Y: p.Y, W: f.Rect.W, H: f.Rect.H}, baseline: base})
		}
	}
	return out
}

// domLabelFrags rebuilds a plain Label's lines the way Label.Draw lays them
// out (DrawTextLayout: line i's box starts LineHeight*i below the content
// top), placing each line's content area (the font's rounded ascent +
// descent, as Blink sizes a text fragment) on its CSS baseline.
func domLabelFrags(l *widgets.Label) []domTextFrag {
	owner := domOwnerEl(l.Parent())
	if owner == nil || owner.displayNone || l == owner.markerLabel || len(l.Spans()) > 0 {
		return nil
	}
	font := l.Style().Font
	if font.Size <= 0 {
		return nil
	}
	content := l.Bounds().Inset(l.Style().Padding)
	lay := qui.BuildTextLayout(l.Text(), font, l.Paragraph.LayoutOptions(content.W))
	asc, desc := qui.FontVerticalMetrics(font)
	asc, desc = float32(math.Round(float64(asc))), float32(math.Round(float64(desc)))
	above, _ := qui.CSSInlineMetrics(font, lay.LineHeight/font.Size)
	var out []domTextFrag
	for i, line := range lay.Lines {
		if strings.TrimSpace(line.Text) == "" || line.Width <= 0 {
			continue
		}
		top := content.Y + float32(i)*lay.LineHeight
		p := qui.LocalPointToWindow(l, qui.Point{X: content.X + line.Offset, Y: top + above - asc})
		base := qui.LocalPointToWindow(l, qui.Point{Y: top + above}).Y
		out = append(out, domTextFrag{owner: owner, host: l, r: qui.Rect{X: p.X, Y: p.Y, W: line.Width, H: asc + desc}, baseline: base})
	}
	return out
}

// domMergeLines merges an element's fragments into one rect per line
// (fragments with the same top and bottom, within 0.5px), sorted top to
// bottom, exactly as dom-layout.mjs merges Chrome's client rects.
func domMergeLines(frags []domTextFrag) [][4]float32 {
	var lines []qui.Rect
	for _, f := range frags {
		merged := false
		for i, l := range lines {
			if absf(l.Y-f.r.Y) < 0.5 && absf(l.Y+l.H-(f.r.Y+f.r.H)) < 0.5 {
				lines[i] = l.Union(f.r)
				merged = true
				break
			}
		}
		if !merged {
			lines = append(lines, f.r)
		}
	}
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].Y != lines[j].Y {
			return lines[i].Y < lines[j].Y
		}
		return lines[i].X < lines[j].X
	})
	out := make([][4]float32, len(lines))
	for i, l := range lines {
		out[i] = [4]float32{l.X, l.Y, l.W, l.H}
	}
	return out
}

// domLayoutScrollExtent is scrollWidth / scrollHeight of an element whose
// overflow is not visible: a scroll host's viewport plus its scroll range;
// otherwise the padding box grown to the border boxes and text of
// everything inside it (plus the end padding, as Chrome counts it).
func domLayoutScrollExtent(el *El, frags []domTextFrag) ([2]float32, bool) {
	cs := el.lastCS
	if cs == nil || el.displayNone || !(cs.OverflowClip || cs.OverflowScroll || el.overflowScroll) {
		return [2]float32{}, false
	}
	if sv := el.scrollView; sv != nil && el.overflowScroll {
		vb := sv.Bounds()
		return [2]float32{vb.W + sv.MaxScrollX(), vb.H + sv.MaxScroll()}, true
	}
	st := el.Style()
	border, pad := st.BorderInsets(), st.Padding
	b := el.Bounds()
	origin := qui.LocalPointToWindow(el, qui.Point{X: b.X + border.Left, Y: b.Y + border.Top})
	clientW, clientH := b.W-border.Left-border.Right, b.H-border.Top-border.Bottom
	right, bottom := float32(0), float32(0)
	grow := func(r qui.Rect) {
		right = max(right, r.X+r.W-origin.X)
		bottom = max(bottom, r.Y+r.H-origin.Y)
	}
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		c, ok := w.(interface{ ChildList() []qui.Widget })
		if !ok {
			return
		}
		for _, k := range c.ChildList() {
			if k == nil {
				continue
			}
			if ke, isEl := k.(*El); isEl && !ke.displayNone {
				kb := ke.Bounds()
				p := qui.LocalPointToWindow(ke, qui.Point{X: kb.X, Y: kb.Y})
				grow(qui.Rect{X: p.X, Y: p.Y, W: kb.W, H: kb.H})
			}
			walk(k)
		}
	}
	walk(el)
	for _, f := range frags {
		for w := f.host; w != nil; w = w.Parent() {
			if w == qui.Widget(el) {
				grow(f.r)
				break
			}
		}
	}
	return [2]float32{max(clientW, right+pad.Right), max(clientH, bottom+pad.Bottom)}, true
}

// domAllowGapPattern is the shape of an allowlist gap: a merged-audit gap
// ("01:H7", "05:M24", "03:5", "04:G24") or a qui topic ("qui:native-controls").
var domAllowGapPattern = regexp.MustCompile(`^(0[1-6]:[A-Z]?[0-9]+|qui:[a-z0-9-]+)$`)

// domAllowBudget caps the allowlist entries (TestDOMLayout's and
// TestDOMStyle's together) per gap. A fix deletes the entries its gap
// covered — the unused-entry check in each test insists — and should lower
// the gap's number here (to 0: delete the line), so `git diff` of this map
// counts the entries removed. A new entry needs a deliberate budget raise;
// an allowlist that grows silently hides regressions.
var domAllowBudget = map[string]int{
	"qui:native-border": 1,
	"01:H1":             0,
	"01:H2":             0,
	"01:H4":             5,
	"01:H5":             4,
	"01:H9":             1,
	"01:L4":             0,
	"01:M1":             0,
	"01:M11":            1,
	"01:M15":            1,
	"01:M18":            4,
	"01:M2":             0,
	"01:M3":             0,
	"01:M4":             1,
	"01:M5":             0,
	"01:M6":             0,
	"03:1":              3,
	"03:15":             2,
	"03:5":              8,
	"04:G24":            1,
	"05:H01":            0,
	"05:H08":            0,
	"05:L02":            0,
	"05:L05":            0,
	"05:L14":            0,
	"05:L16":            1,
	"05:M09":            0,

	"qui:inline-box-height":      2,
	"qui:list-item-display":      1,
	"qui:native-controls":        12,
	"qui:pre-wrap-final-newline": 1,
	"qui:table-row-box":          3,
}

// TestDOMAllowlistGaps counts the Chrome-golden allowlists per gap, checks
// every entry names a well-formed gap, and holds each gap to its budget.
// `go test ./htmlcss -run DOMAllowlistGaps -v` prints the table.
func TestDOMAllowlistGaps(t *testing.T) {
	counts := map[string]int{}
	check := func(list, gap, fixture, id string) {
		if !domAllowGapPattern.MatchString(gap) {
			t.Errorf("%s entry {%s / %s}: gap %q is not NN:ID (a docs/audit/merged gap) or qui:<topic>", list, fixture, id, gap)
		}
		counts[gap]++
	}
	for _, a := range domLayoutAllowlist {
		check("domLayoutAllowlist", a.gap, a.fixture, a.id)
	}
	for _, a := range domStyleAllowlist {
		check("domStyleAllowlist", a.gap, a.fixture, a.id)
	}
	total := 0
	var rows []string
	for _, gap := range sortedKeys(counts) {
		n := counts[gap]
		total += n
		rows = append(rows, fmt.Sprintf("%-28s %3d / %3d", gap, n, domAllowBudget[gap]))
		if n > domAllowBudget[gap] {
			t.Errorf("gap %s has %d allowlist entries, budget %d: fix the difference, or raise domAllowBudget deliberately", gap, n, domAllowBudget[gap])
		}
	}
	for _, gap := range sortedKeys(domAllowBudget) {
		if counts[gap] < domAllowBudget[gap] {
			t.Errorf("gap %s: %d allowlist entries removed (%d left) — lower domAllowBudget[%q] to %d",
				gap, domAllowBudget[gap]-counts[gap], counts[gap], gap, counts[gap])
		}
	}
	t.Logf("allowlist entries per gap (entries / budget), %d in all:\n  %s", total, strings.Join(rows, "\n  "))
}
