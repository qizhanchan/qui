package htmlcss

// WPT check-layout adapter (RFC 0006 P0, audit merged/03 §6 step 0 and
// merged/04 §6 step 0).
//
// WPT layout tests load resources/check-layout-th.js and call
// checkLayout(selector) once the page has loaded. That script walks every
// element the selector matches (plus its parent and its whole subtree) and
// compares data-expected-* / data-offset-* attributes with the element's
// real geometry (offsetWidth, offsetLeft, clientWidth, scrollWidth,
// getBoundingClientRect, getComputedStyle margins and paddings, …).
//
// This file re-implements that comparison in Go without a JS engine:
//
//   - wptPrepare reads the test, inlines its <link rel=stylesheet> sheets
//     (resolving WPT-absolute /resources, /fonts, /css paths against the WPT
//     root), registers @font-face fonts that point at local TTF/OTF files,
//     and classifies the inline script: a file whose script does anything
//     besides call checkLayout('<literal selector>') — possibly wrapped in
//     onload / document.fonts.ready / a named function — is "needs-js".
//   - wptRunCheckLayout renders the page with htmlcss at 800×600 and checks
//     every attribute the way check-layout-th.js does, including its < 1px
//     tolerance for numeric checks and string equality for computed
//     margins / paddings.
//
// The CSSOM geometry (offsetParent, offsetLeft, clientWidth, …) is derived
// from the El tree following cssom-view-1 §7 (HTMLElement offset*) and §6
// (Element client* / scroll*). Everything here is test-only code.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qizhanchan/qui"
)

// wptDefaultRoot is the pinned Chromium WPT checkout (RFC 0006 brief).
const wptDefaultRoot = "/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt"

// wptViewport is the WPT reference viewport.
var wptViewport = qui.Size{W: 800, H: 600}

// wptRoot returns the WPT root (QUI_WPT_ROOT overrides the default), or ""
// when it does not exist.
func wptRoot() string {
	root := os.Getenv("QUI_WPT_ROOT")
	if root == "" {
		root = wptDefaultRoot
	}
	if st, err := os.Stat(filepath.Join(root, "resources", "check-layout-th.js")); err != nil || st.IsDir() {
		return ""
	}
	return root
}

// Status values written to the baseline.
const (
	wptPass   = "pass"
	wptFail   = "fail"
	wptNeedJS = "needs-js"
)

type wptResult struct {
	Path   string // relative to the WPT root, e.g. css/css-flexbox/x.html
	Status string
	Detail string // first failing check, or why the file needs JS
}

// wptDoc is a prepared test file.
type wptDoc struct {
	html      string   // markup with stylesheets inlined
	selectors []string // checkLayout arguments, in call order
	needsJS   string   // non-empty: reason the file cannot run without JS
}

var (
	wptScriptRE   = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	wptSrcRE      = regexp.MustCompile(`(?is)\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	wptLinkRE     = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	wptRootSrcRE  = regexp.MustCompile(`(?i)(\ssrc=["'])(/[^/"'][^"']*)(["'])`)
	wptRelSheetRE = regexp.MustCompile(`(?is)\brel\s*=\s*(?:"[^"]*stylesheet[^"]*"|'[^']*stylesheet[^']*'|stylesheet\b)`)
	wptHrefRE     = regexp.MustCompile(`(?is)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	wptOnAttrRE   = regexp.MustCompile(`(?is)<(?:body|html)\b[^>]*?\bonload\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	wptImportRE   = regexp.MustCompile(`(?is)@import\s+(?:url\(\s*)?["']?([^"')\s;]+)["']?\s*\)?[^;]*;`)
	wptFontFaceRE = regexp.MustCompile(`(?is)@font-face\s*\{([^}]*)\}`)
	wptURLRE      = regexp.MustCompile(`(?is)url\(\s*["']?([^"')]+)["']?\s*\)`)

	// checkLayout('<selector>'[, true|false]) with a literal selector.
	wptCheckCallRE = regexp.MustCompile("(?s)checkLayout\\(\\s*(?:'([^']*)'|\"([^\"]*)\"|`([^`$]*)`)\\s*(?:,\\s*(?:true|false)\\s*)?\\)")
	wptFuncDeclRE  = regexp.MustCompile(`(?s)\bfunction\s+([A-Za-z_$][\w$]*)\s*\(\s*\)`)
	// Script fragments that do not touch layout: the testharness plumbing
	// check-layout-th.js needs, load / font-ready wrappers, and bare forced
	// layout reads.
	wptBenignRE = []*regexp.Regexp{
		regexp.MustCompile(`(?s)setup\(\s*\{\s*explicit_done\s*:\s*true\s*,?\s*\}\s*\)`),
		regexp.MustCompile(`(?s)\bdone\(\s*\)`),
		regexp.MustCompile(`(?s)document\.fonts\.ready\.then\(`),
		regexp.MustCompile(`(?s)(?:\bwindow\.)?\bonload\s*=`),
		regexp.MustCompile(`(?s)\b(?:window|document)\.addEventListener\(\s*['"](?:load|DOMContentLoaded)['"]\s*,`),
		regexp.MustCompile(`(?s)\bfunction\s*\(\s*\)`),
		regexp.MustCompile(`(?s)\(\s*\)\s*=>`),
		regexp.MustCompile(`(?s)['"]use strict['"]`),
		regexp.MustCompile(`(?s)\bdocument\.body\.offset(?:Top|Left|Width|Height)\b`),
	}
)

// wptKnownScripts are the external scripts a plain check-layout test loads.
var wptKnownScripts = map[string]bool{
	"testharness.js": true, "testharnessreport.js": true, "check-layout-th.js": true,
}

// wptResolve maps a URL referenced from file `from` to a path on disk:
// "/x" is WPT-root absolute, anything else is relative to from's directory.
func wptResolve(root, from, ref string) string {
	ref = strings.TrimSpace(ref)
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		ref = ref[:i]
	}
	if ref == "" || strings.Contains(ref, "://") || strings.HasPrefix(ref, "data:") {
		return ""
	}
	var p string
	if strings.HasPrefix(ref, "/") {
		p = filepath.Join(root, filepath.FromSlash(ref))
	} else {
		p = filepath.Join(filepath.Dir(from), filepath.FromSlash(ref))
	}
	p = filepath.Clean(p)
	// Never leave the WPT tree.
	if rel, err := filepath.Rel(root, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return p
}

func firstGroup(m []string) string {
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

// wptLoadCSS reads a stylesheet, inlining its @imports (depth-limited) and
// registering its local @font-face fonts.
func wptLoadCSS(root, path string, depth int) string {
	b, err := os.ReadFile(path)
	if err != nil || depth > 4 {
		return ""
	}
	css := string(b)
	css = wptImportRE.ReplaceAllStringFunc(css, func(m string) string {
		sub := wptImportRE.FindStringSubmatch(m)
		if p := wptResolve(root, path, sub[1]); p != "" {
			return wptLoadCSS(root, p, depth+1)
		}
		return ""
	})
	wptRegisterFontFaces(root, path, css)
	return css
}

var (
	wptFontMu     sync.Mutex
	wptFontLoaded = map[string]bool{} // family|weight|italic → loaded
)

// wptRegisterFontFaces loads every @font-face whose src is a local TTF/OTF
// file (htmlcss skips @font-face; the DOM layout goldens preload fonts the
// same way).
func wptRegisterFontFaces(root, from, css string) {
	for _, m := range wptFontFaceRE.FindAllStringSubmatch(css, -1) {
		decls := parseDeclarations(m[1])
		var family, src, weight, style string
		for _, d := range decls {
			switch d.Property {
			case "font-family":
				family = strings.Trim(strings.TrimSpace(d.Value), `"'`)
			case "src":
				src = d.Value
			case "font-weight":
				weight = strings.TrimSpace(d.Value)
			case "font-style":
				style = strings.TrimSpace(d.Value)
			}
		}
		if family == "" || src == "" {
			continue
		}
		w := qui.FontWeightNormal
		if n, err := strconv.Atoi(weight); err == nil {
			w = qui.FontWeight(n)
		} else if weight == "bold" {
			w = qui.FontWeight(700)
		}
		italic := style == "italic" || style == "oblique"
		for _, u := range wptURLRE.FindAllStringSubmatch(src, -1) {
			p := wptResolve(root, from, u[1])
			ext := strings.ToLower(filepath.Ext(p))
			if p == "" || (ext != ".ttf" && ext != ".otf") {
				continue
			}
			key := fmt.Sprintf("%s|%d|%v", strings.ToLower(family), w, italic)
			wptFontMu.Lock()
			if !wptFontLoaded[key] {
				if data, err := os.ReadFile(p); err == nil {
					if qui.LoadFontVariantFromBytes(family, w, italic, data) == nil {
						wptFontLoaded[key] = true
					}
				}
			}
			wptFontMu.Unlock()
			break
		}
	}
}

// wptStripComments removes // and /* */ comments outside string literals.
func wptStripComments(js string) string {
	var sb strings.Builder
	for i := 0; i < len(js); i++ {
		c := js[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < len(js) && js[j] != c {
				if js[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(js) {
				j = len(js) - 1
			}
			sb.WriteString(js[i : j+1])
			i = j
		case c == '/' && i+1 < len(js) && js[i+1] == '/':
			for i < len(js) && js[i] != '\n' {
				i++
			}
			sb.WriteByte('\n')
		case c == '/' && i+1 < len(js) && js[i+1] == '*':
			end := strings.Index(js[i+2:], "*/")
			if end < 0 {
				i = len(js)
			} else {
				i += end + 3
			}
			sb.WriteByte(' ')
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// wptClassifyScript returns the checkLayout selectors of a script, or a
// non-empty reason when the script does more than call checkLayout.
func wptClassifyScript(js string) (selectors []string, needsJS string) {
	js = wptStripComments(js)
	for _, m := range wptCheckCallRE.FindAllStringSubmatch(js, -1) {
		selectors = append(selectors, firstGroup(m))
	}
	rest := wptCheckCallRE.ReplaceAllString(js, " ")
	if strings.Contains(rest, "checkLayout") {
		return nil, "checkLayout called with a computed selector"
	}
	for _, re := range wptBenignRE {
		rest = re.ReplaceAllString(rest, " ")
	}
	// Named no-argument functions that are only declared and then called
	// (or installed as the load handler) are wrappers, not logic.
	for _, m := range wptFuncDeclRE.FindAllStringSubmatch(rest, -1) {
		name := regexp.QuoteMeta(m[1])
		rest = regexp.MustCompile(`\bfunction\s+`+name+`\s*\(\s*\)`).ReplaceAllString(rest, " ")
		rest = regexp.MustCompile(`\b`+name+`\b(?:\s*\(\s*\))?`).ReplaceAllString(rest, " ")
	}
	leftover := strings.Map(func(r rune) rune {
		switch r {
		case '{', '}', '(', ')', ';', ',', ' ', '\t', '\n', '\r':
			return -1
		}
		return r
	}, rest)
	if leftover != "" {
		snippet := strings.Join(strings.Fields(rest), " ")
		if len(snippet) > 60 {
			snippet = snippet[:60] + "…"
		}
		return nil, "script logic: " + snippet
	}
	if len(selectors) == 0 {
		return nil, "no checkLayout call in inline script"
	}
	return selectors, ""
}

// wptPrepare reads a WPT file and inlines its stylesheets.
func wptPrepare(root, path string) (*wptDoc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	src := string(b)
	doc := &wptDoc{}

	var js strings.Builder
	for _, m := range wptScriptRE.FindAllStringSubmatch(src, -1) {
		if sm := wptSrcRE.FindStringSubmatch(m[1]); sm != nil {
			ref := firstGroup(sm)
			if base := ref[strings.LastIndexByte(ref, '/')+1:]; !wptKnownScripts[base] {
				doc.needsJS = "external script " + ref
			}
			continue
		}
		js.WriteString(m[2])
		js.WriteString(";\n")
	}
	for _, m := range wptOnAttrRE.FindAllStringSubmatch(src, -1) {
		js.WriteString(firstGroup(m))
		js.WriteString(";\n")
	}
	if doc.needsJS == "" {
		doc.selectors, doc.needsJS = wptClassifyScript(js.String())
	}

	// Inline every <link rel=stylesheet> in place so cascade order holds.
	src = wptLinkRE.ReplaceAllStringFunc(src, func(tag string) string {
		if !wptRelSheetRE.MatchString(tag) {
			return tag
		}
		hm := wptHrefRE.FindStringSubmatch(tag)
		if hm == nil {
			return ""
		}
		p := wptResolve(root, path, firstGroup(hm))
		if p == "" {
			return ""
		}
		return "<style>" + wptLoadCSS(root, p, 0) + "</style>"
	})
	// Root-relative image sources refer to the WPT server root.
	src = wptRootSrcRE.ReplaceAllStringFunc(src, func(a string) string {
		m := wptRootSrcRE.FindStringSubmatch(a)
		return m[1] + filepath.ToSlash(filepath.Join(root, filepath.FromSlash(m[2]))) + m[3]
	})
	// Fonts declared inline in the page.
	for _, m := range regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style\s*>`).FindAllStringSubmatch(src, -1) {
		wptRegisterFontFaces(root, path, m[1])
	}
	doc.html = src
	return doc, nil
}

// --- CSSOM geometry over the El tree -----------------------------------

// wptGeom is one laid-out document.
type wptGeom struct {
	root *El // the <html> element (Options.DocumentRoot)
	body *El
}

// wptParent is the element-tree parent (nil at the root).
func wptParent(e *El) *El {
	if e.elParent != nil {
		return e.elParent
	}
	for p := e.Parent(); p != nil; p = p.Parent() {
		if pe, ok := p.(*El); ok {
			return pe
		}
	}
	return nil
}

func wptElementKids(e *El) []*El {
	var out []*El
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok && !strings.HasPrefix(ke.tag, "#") {
			out = append(out, ke)
		}
	}
	return out
}

// wptRect is the element's border box in window (= page, scroll 0)
// coordinates — the same mapping TestDOMLayout validates against Chrome.
func wptRect(e *El) qui.Rect {
	b := e.Bounds()
	if _, ok := wmToPhysical(e); ok {
		return qui.InteractionMatrixOf(e).TransformRect(b)
	}
	p := qui.LocalPointToWindow(e, qui.Point{X: b.X, Y: b.Y})
	return qui.Rect{X: p.X, Y: p.Y, W: b.W, H: b.H}
}

func wptBorders(e *El) qui.Insets {
	cs := e.lastCS
	if cs == nil {
		return qui.Insets{}
	}
	if cs.HasSideBorders {
		return cs.physicalInsets(cs.SideWidths)
	}
	if cs.BorderWidth > 0 {
		w := cs.BorderWidth
		return qui.Insets{Top: w, Right: w, Bottom: w, Left: w}
	}
	return qui.Insets{}
}

func wptPosition(e *El) string {
	if e.lastCS == nil || e.lastCS.Position == "" {
		return "static"
	}
	return e.lastCS.Position
}

// wptHasBox: display:none elements (and their subtrees) have no box.
func wptHasBox(e *El) bool {
	for a := e; a != nil; a = wptParent(a) {
		if a.displayNone {
			return false
		}
	}
	return true
}

func (g *wptGeom) isBody(e *El) bool { return e == g.body }

// offsetParent per cssom-view-1 §7: the nearest positioned ancestor, the
// nearest td/th/table for a static element, or body; null for body,
// fixed-position and box-less elements.
func (g *wptGeom) offsetParent(e *El) *El {
	if e == g.root || g.isBody(e) || !wptHasBox(e) || wptPosition(e) == "fixed" {
		return nil
	}
	static := wptPosition(e) == "static"
	for a := wptParent(e); a != nil; a = wptParent(a) {
		if g.isBody(a) || wptPosition(a) != "static" {
			return a
		}
		if static && (a.tag == "td" || a.tag == "th" || a.tag == "table") {
			return a
		}
	}
	return nil
}

// offsetLeft/Top: border edge relative to the offsetParent's padding edge,
// or to the initial containing block when the offsetParent is body/null.
func (g *wptGeom) offset(e *El) (x, y float32) {
	if e == g.root || g.isBody(e) || !wptHasBox(e) {
		return 0, 0
	}
	r := wptRect(e)
	p := g.offsetParent(e)
	if p == nil || g.isBody(p) {
		return r.X, r.Y
	}
	pr, pb := wptRect(p), wptBorders(p)
	return r.X - pr.X - pb.Left, r.Y - pr.Y - pb.Top
}

func wptIsInlineBox(e *El) bool {
	return e.lastCS != nil && e.lastCS.Display == "inline" && e.tag != "img" && e.tag != "canvas" && e.tag != "input"
}

// client size: the padding box (qui's scrollbars overlay, no gutter).
func (g *wptGeom) client(e *El) (w, h float32) {
	if !wptHasBox(e) || wptIsInlineBox(e) {
		return 0, 0
	}
	r, b := wptRect(e), wptBorders(e)
	return max(0, r.W-b.Left-b.Right), max(0, r.H-b.Top-b.Bottom)
}

// scroll size: the padding box unioned with the descendants' border boxes
// (cssom-view-1 §6 scrollable overflow, simplified).
func (g *wptGeom) scroll(e *El) (w, h float32) {
	cw, ch := g.client(e)
	if !wptHasBox(e) || wptIsInlineBox(e) {
		return 0, 0
	}
	r, b := wptRect(e), wptBorders(e)
	left, top := r.X+b.Left, r.Y+b.Top
	w, h = cw, ch
	if e.scr().scrollInner != nil && e.overflowScroll {
		ib := e.scr().scrollInner.Bounds()
		w, h = max(w, ib.W), max(h, ib.H)
		return w, h
	}
	var walk func(*El)
	walk = func(p *El) {
		for _, k := range wptElementKids(p) {
			if k.displayNone {
				continue
			}
			kr := wptRect(k)
			if kr.W > 0 || kr.H > 0 {
				w = max(w, kr.X+kr.W-left)
				h = max(h, kr.Y+kr.H-top)
			}
			walk(k)
		}
	}
	walk(e)
	return w, h
}

// wptPx serializes a computed length the way getComputedStyle does, minus
// the "px" suffix check-layout-th.js strips.
func wptPx(v float32) string {
	f := float64(v)
	if math.Abs(f) < 1e-6 {
		return "0"
	}
	s := strconv.FormatFloat(f, 'f', 6, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	// Chrome prints at most 6 significant digits.
	if g := strconv.FormatFloat(f, 'g', 6, 64); !strings.ContainsAny(g, "e") && len(g) < len(s) {
		s = g
	}
	return s
}

// usedMargins replaces auto horizontal margins with their used values for
// a block-level box in a block container (CSS2 §10.3.3); getComputedStyle
// resolves margins to used values (cssom-1 §resolved values).
func (g *wptGeom) usedMargins(e *El, m qui.Insets) qui.Insets {
	cs, p := e.lastCS, wptParent(e)
	if cs == nil || p == nil || p.lastCS == nil || !(cs.MarginLeftAuto || cs.MarginRightAuto) {
		return m
	}
	switch p.lastCS.Display {
	case "block", "list-item", "flow-root":
	default:
		return m
	}
	if wptPosition(e) == "absolute" || wptPosition(e) == "fixed" {
		return m
	}
	r, pr, pb, pp := wptRect(e), wptRect(p), wptBorders(p), p.lastCS.Padding
	left := pr.X + pb.Left + pp.Left
	right := pr.X + pr.W - pb.Right - pp.Right
	if cs.MarginLeftAuto {
		m.Left = r.X - left
	}
	if cs.MarginRightAuto {
		m.Right = right - (r.X + r.W)
	}
	return m
}

// --- checkLayout -----------------------------------------------------

// wptValidData mirrors checkDataKeys in check-layout-th.js.
var wptValidData = map[string]bool{
	"data-anchor-polyfill": true, "data-expected-width": true, "data-expected-height": true,
	"data-offset-x": true, "data-offset-y": true,
	"data-expected-client-width": true, "data-expected-client-height": true,
	"data-expected-scroll-width": true, "data-expected-scroll-height": true,
	"data-expected-bounding-client-rect-width": true, "data-expected-bounding-client-rect-height": true,
	"data-total-x": true, "data-total-y": true, "data-expected-display": true,
	"data-expected-padding-top": true, "data-expected-padding-bottom": true,
	"data-expected-padding-left": true, "data-expected-padding-right": true,
	"data-expected-margin-top": true, "data-expected-margin-bottom": true,
	"data-expected-margin-left": true, "data-expected-margin-right": true,
}

// wptIsChecked reports whether an attribute name is a check (used for the
// "every element with data-expected-*" fallback).
func wptIsChecked(name string) bool {
	return wptValidData[name] && name != "data-anchor-polyfill"
}

func wptDescribe(e *El) string {
	var sb strings.Builder
	sb.WriteString(e.tag)
	if e.node != nil {
		if id := e.node.ID(); id != "" {
			sb.WriteString("#" + id)
		}
		for _, c := range e.node.Classes() {
			sb.WriteString("." + c)
		}
	}
	return sb.String()
}

// assert_tolerance: pass when |actual - expected| < 1; a non-numeric
// expectation falls through to strict equality, which then fails.
func wptTol(actual float64, expected, what string) string {
	exp, err := strconv.ParseFloat(strings.TrimSpace(expected), 64)
	if err == nil && !math.IsNaN(exp) && math.Abs(actual-exp) < 1 {
		return ""
	}
	if err == nil && actual == exp {
		return ""
	}
	return fmt.Sprintf("%s: got %s want %s", what, strconv.FormatFloat(actual, 'g', 6, 64), expected)
}

// snap rounds an integer CSSOM value (offsetWidth & co. are snapped to
// whole pixels).
func snap(v float32) float64 { return math.Round(float64(v)) }

// wptCheckElement runs checkExpectedValues on one element; it returns the
// first failure ("" when all pass) and whether any check attribute exists.
func (g *wptGeom) checkElement(e *El) (fail string, checked bool) {
	if e == nil || e.node == nil {
		return "", false
	}
	attrs := e.node.Attrs
	names := make([]string, 0, len(attrs))
	for k := range attrs {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, n := range names {
		if strings.HasPrefix(n, "data-") && !strings.HasPrefix(n, "data-test") && !wptValidData[n] {
			return n + " is not a valid data attribute", true
		}
	}
	get := func(name string) (string, bool) {
		v, ok := attrs[name]
		if ok && v != "" {
			checked = true
			return v, true
		}
		return "", false
	}
	r := wptRect(e)
	if !wptHasBox(e) {
		r = qui.Rect{}
	}
	cs := e.lastCS
	var pad, mar qui.Insets
	if cs != nil {
		// getComputedStyle resolves percentages to the used px.
		pad, mar = cs.Padding, cs.Margin
		if cs.PaddingPct {
			pad = e.pctPadding
		}
		if cs.MarginPct {
			mar = e.Style().Margin
		}
		pad, mar = cs.physicalInsets(pad), cs.physicalInsets(mar)
	}
	mar = g.usedMargins(e, mar)
	ox, oy := g.offset(e)
	cw, ch := g.client(e)
	b := wptBorders(e)

	type check struct {
		attr string
		run  func(v string) string
	}
	num := func(what string, val func() float64) func(string) string {
		return func(v string) string { return wptTol(val(), v, what) }
	}
	str := func(what string, val func() string) func(string) string {
		return func(v string) string {
			if got := val(); got != v {
				return fmt.Sprintf("%s: got %q want %q", what, got, v)
			}
			return ""
		}
	}
	checks := []check{
		{"data-expected-width", num("width", func() float64 { return snap(r.W) })},
		{"data-expected-height", num("height", func() float64 { return snap(r.H) })},
		{"data-offset-x", num("offsetLeft", func() float64 { return snap(ox) })},
		{"data-offset-y", num("offsetTop", func() float64 { return snap(oy) })},
		{"data-expected-client-width", num("clientWidth", func() float64 { return snap(cw) })},
		{"data-expected-client-height", num("clientHeight", func() float64 { return snap(ch) })},
		{"data-expected-scroll-width", num("scrollWidth", func() float64 { w, _ := g.scroll(e); return snap(w) })},
		{"data-expected-scroll-height", num("scrollHeight", func() float64 { _, h := g.scroll(e); return snap(h) })},
		{"data-expected-bounding-client-rect-width", num("getBoundingClientRect().width", func() float64 { return float64(r.W) })},
		{"data-expected-bounding-client-rect-height", num("getBoundingClientRect().height", func() float64 { return float64(r.H) })},
		{"data-total-x", num("clientLeft+offsetLeft", func() float64 { return snap(b.Left) + snap(ox) })},
		{"data-total-y", num("clientTop+offsetTop", func() float64 { return snap(b.Top) + snap(oy) })},
		{"data-expected-display", str("display", func() string {
			if e.displayNone || cs == nil {
				return "none"
			}
			return cs.Display
		})},
		{"data-expected-padding-top", str("padding-top", func() string { return wptPx(pad.Top) })},
		{"data-expected-padding-bottom", str("padding-bottom", func() string { return wptPx(pad.Bottom) })},
		{"data-expected-padding-left", str("padding-left", func() string { return wptPx(pad.Left) })},
		{"data-expected-padding-right", str("padding-right", func() string { return wptPx(pad.Right) })},
		{"data-expected-margin-top", str("margin-top", func() string { return wptPx(mar.Top) })},
		{"data-expected-margin-bottom", str("margin-bottom", func() string { return wptPx(mar.Bottom) })},
		{"data-expected-margin-left", str("margin-left", func() string { return wptPx(mar.Left) })},
		{"data-expected-margin-right", str("margin-right", func() string { return wptPx(mar.Right) })},
	}
	for _, c := range checks {
		v, ok := get(c.attr)
		if !ok {
			continue
		}
		if f := c.run(v); f != "" && fail == "" {
			fail = wptDescribe(e) + " " + f
		}
	}
	return fail, checked
}

// checkSubtree: the element then every descendant, in tree order.
func (g *wptGeom) checkSubtree(e *El) (fail string, checked bool) {
	fail, checked = g.checkElement(e)
	for _, k := range wptElementKids(e) {
		f, c := g.checkSubtree(k)
		checked = checked || c
		if fail == "" {
			fail = f
		}
	}
	return fail, checked
}

func (g *wptGeom) all() []*El {
	var out []*El
	var walk func(*El)
	walk = func(e *El) {
		out = append(out, e)
		for _, k := range wptElementKids(e) {
			walk(k)
		}
	}
	walk(g.root)
	return out
}

var wptDoctypeRE = regexp.MustCompile(`(?is)^\s*(?:<\?xml[^>]*>\s*)?(?:<!--.*?-->\s*)*<!doctype\s+html\s*>`)

// wptRender lays the page out at the WPT viewport as a whole document:
// <html> is the root, body an ordinary block with its UA margin, and the
// non-rendering elements (<head>, <script>, …) exist so structural
// selectors count them the way the real DOM does.
func wptRender(html, baseDir string, xhtml bool) *wptGeom {
	win := qui.NewTestWindow(wptViewport)
	quirks := QuirksModeFull
	if xhtml || wptDoctypeRE.MatchString(html) {
		quirks = NoQuirksMode
	}
	res := RenderDoc(html, "", Options{
		ViewportWidth: wptViewport.W, ViewportHeight: wptViewport.H,
		Window: win, BaseDir: baseDir,
		DocumentRoot: true, ScriptDOM: true, Quirks: quirks, Web: true,
	})
	win.SetRoot(res.Root)
	sz := res.Root.Measure(qui.Size{W: wptViewport.W, H: 0})
	res.Root.Layout(qui.Rect{W: wptViewport.W, H: max(sz.H, wptViewport.H)})
	root, _ := res.Root.(*El)
	g := &wptGeom{root: root}
	if root != nil {
		for _, k := range wptElementKids(root) {
			if k.tag == "body" {
				g.body = k
			}
		}
	}
	return g
}

// wptCheckLayout runs checkLayout(selector) for each selector against the
// rendered page and returns the first failure.
func wptCheckLayout(g *wptGeom, selectors []string) string {
	if g.root == nil {
		return "htmlcss built no root element"
	}
	elems := g.all()
	for _, selector := range selectors {
		sels := parseSelectorList(selector)
		var nodes []*El
		if len(sels) == 0 {
			// Selector htmlcss cannot parse: check every element that
			// carries an expectation instead.
			for _, e := range elems {
				if e.node == nil {
					continue
				}
				for k := range e.node.Attrs {
					if wptIsChecked(k) {
						nodes = append(nodes, e)
						break
					}
				}
			}
		} else {
			for _, e := range elems {
				if e.node == nil {
					continue
				}
				for _, s := range sels {
					if s.matches(e.node, selectorState{}) {
						nodes = append(nodes, e)
						break
					}
				}
			}
		}
		if len(nodes) == 0 {
			// Chrome would run zero subtests; here it almost always means
			// htmlcss's selector matching disagrees, so count it as a fail.
			return fmt.Sprintf("checkLayout(%q) matched no element", selector)
		}
		for _, e := range nodes {
			if p := wptParent(e); p != nil {
				if f, _ := g.checkElement(p); f != "" {
					return f
				}
			}
			if f, _ := g.checkSubtree(e); f != "" {
				return f
			}
		}
	}
	return ""
}

// wptRunFile classifies and (when runnable) checks one test. rel is the
// path relative to the WPT root.
func wptRunFile(root, rel string) (res wptResult) {
	res.Path = rel
	path := filepath.Join(root, filepath.FromSlash(rel))
	doc, err := wptPrepare(root, path)
	if err != nil {
		return wptResult{Path: rel, Status: wptFail, Detail: err.Error()}
	}
	if doc.needsJS != "" {
		return wptResult{Path: rel, Status: wptNeedJS, Detail: doc.needsJS}
	}
	type out struct{ fail string }
	ch := make(chan out, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				msg := fmt.Sprint(r)
				if len(msg) > 120 {
					msg = msg[:120]
				}
				ch <- out{"panic: " + msg}
			}
		}()
		g := wptRender(doc.html, filepath.Dir(path), wptIsXHTML(path))
		ch <- out{wptCheckLayout(g, doc.selectors)}
	}()
	select {
	case o := <-ch:
		if o.fail != "" {
			return wptResult{Path: rel, Status: wptFail, Detail: o.fail}
		}
		return wptResult{Path: rel, Status: wptPass}
	case <-time.After(20 * time.Second):
		return wptResult{Path: rel, Status: wptFail, Detail: "timeout (20s)"}
	}
}

// wptBaselineDirs are the directories the baseline covers (relative to the
// WPT root). css-align/blocks is inside css-align; it is also reported on
// its own because merged/03 §5 counts it.
var wptBaselineDirs = []string{
	"css/css-flexbox",
	"css/css-grid",
	"css/css-align",
	"css/css-position",
	"css/css-sizing",
	"css/CSS2/normal-flow",
	"css/CSS2/margin-padding-clear",
	"css/css-tables",
	// The rest of the merged/03 §5 check-layout set (255 files with the
	// directories above and css-align/blocks).
	"css/CSS2/floats",
	"css/CSS2/positioning",
	"css/CSS2/linebox",
	"css/css-box",
	"css/css-overflow",
	"css/css-inline",
	"css/css-text",
	"css/css-logical",
}

// wptMerged03Dirs are the merged/03 §5 directories whose check-layout files
// make up its 255-file set.
var wptMerged03Dirs = []string{
	"css/CSS2/normal-flow", "css/CSS2/floats", "css/CSS2/positioning", "css/CSS2/linebox",
	"css/css-sizing", "css/css-box", "css/css-position", "css/css-overflow", "css/css-inline",
	"css/css-text", "css/css-tables", "css/css-logical", "css/css-align/blocks",
}

// wptCollect lists the check-layout tests under dir (relative to root),
// using the merged/03 §5 counting rules: .html/.htm/.xht/.xhtml files, no
// reference/support/resources directories, no -ref / -notref files.
func wptCollect(root, dir string) []string {
	var out []string
	base := filepath.Join(root, filepath.FromSlash(dir))
	_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != base && (name == "reference" || name == "support" || name == "resources") {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".html", ".htm", ".xht", ".xhtml":
		default:
			return nil
		}
		if strings.Contains(name, "-ref") || strings.Contains(name, "-notref") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), "check-layout-th.js") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

// wptBaselinePath is the committed baseline, relative to the htmlcss dir.
var wptBaselinePath = filepath.Join("testdata", "wpt", "layout-baseline.txt")

// wptReadBaseline parses the baseline: "path<TAB>status[<TAB>detail]".
func wptReadBaseline(path string) (map[string]wptResult, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	m := map[string]wptResult{}
	var order []string
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 2 {
			continue
		}
		r := wptResult{Path: f[0], Status: f[1]}
		if len(f) == 3 {
			r.Detail = f[2]
		}
		m[r.Path] = r
		order = append(order, r.Path)
	}
	return m, order, nil
}

// wptOneLine keeps a detail on a single baseline line.
func wptOneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// wptIsXHTML: XML documents never render in quirks mode.
func wptIsXHTML(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".xht" || ext == ".xhtml"
}
