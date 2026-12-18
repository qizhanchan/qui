package htmlcss

// User-agent (default) stylesheet. Kept intentionally small — just the
// defaults that make unstyled HTML look like HTML. Author CSS overrides
// all of these via the normal cascade (UA is tier 0).

import (
	"github.com/qizhanchan/qui"
	"sync"
)

// Framework stylesheet: class-keyed defaults for components a framework
// layer assembles from plain elements (reactive/html's Dialog shell). It
// joins the UA origin (tier 0), so ANY author rule overrides it whatever
// its specificity — a bare `h2 { … }` in the app beats the shell's
// `.q-dialog-title` — while among themselves its rules cascade normally
// over the tag defaults. Interactive-state pseudos on the subject
// (:hover, :focus, :focus-visible, :active) work too: a node a framework
// state rule can match gets its state variants computed even when the
// author sheet has no state rules of its own (see frameworkStateWants).
var frameworkCSS struct {
	mu    sync.RWMutex
	rules []Rule
	// stateSels are the framework selectors gated on a subject state;
	// hover / focus / focusVisible / active summarize them.
	stateSels                          []Selector
	hover, focus, focusVisible, active bool
	// has / siblingComb / structural mirror Stylesheet.HasHas,
	// HasSiblingCombinator and HasStructural for the framework rules.
	has, siblingComb, structural bool
	formState                    bool
	structKeys                   structKeys
	hasKeys                      structKeys
	hasCtxKeys                   structKeys
	hasArgKeys                   structKeys
	hasNonSubject, hasSiblingArg bool
	hasThenSibling               bool
	hasEntries                   []hasEntry
	// sib keys the elements framework selectors can tell apart from a
	// like sibling (sibling_share.go).
	sib sibRelevance
}

// RegisterFrameworkCSS appends css to the framework stylesheet. Call it
// from a package init: rules registered after an engine has styled its
// tree only take effect on the next restyle.
func RegisterFrameworkCSS(css string) {
	sheet := ParseCSS(css)
	frameworkCSS.mu.Lock()
	frameworkCSS.rules = append(frameworkCSS.rules, sheet.Rules...)
	frameworkCSS.has = frameworkCSS.has || sheet.HasHas
	frameworkCSS.formState = frameworkCSS.formState || sheet.HasFormState
	frameworkCSS.siblingComb = frameworkCSS.siblingComb || sheet.HasSiblingCombinator
	frameworkCSS.structural = frameworkCSS.structural || sheet.HasStructural
	frameworkCSS.structKeys.merge(sheet.structKeys)
	frameworkCSS.hasKeys.merge(sheet.hasKeys)
	frameworkCSS.hasCtxKeys.merge(sheet.hasCtxKeys)
	frameworkCSS.hasArgKeys.merge(sheet.hasArgKeys)
	frameworkCSS.hasNonSubject = frameworkCSS.hasNonSubject || sheet.hasNonSubject
	frameworkCSS.hasSiblingArg = frameworkCSS.hasSiblingArg || sheet.hasSiblingArg
	frameworkCSS.hasThenSibling = frameworkCSS.hasThenSibling || sheet.hasThenSibling
	frameworkCSS.hasEntries = append(frameworkCSS.hasEntries, sheet.hasEntries...)
	for _, rule := range sheet.Rules {
		for _, sel := range rule.Selectors {
			sel.addSibRelevance(&frameworkCSS.sib)
			h, f, a := sel.stateGates()
			fv := sel.usesFocusVisible()
			if h || f || a || fv {
				frameworkCSS.stateSels = append(frameworkCSS.stateSels, sel)
				frameworkCSS.hover = frameworkCSS.hover || h
				frameworkCSS.focus = frameworkCSS.focus || f
				frameworkCSS.focusVisible = frameworkCSS.focusVisible || fv
				frameworkCSS.active = frameworkCSS.active || a
			}
		}
	}
	frameworkCSS.mu.Unlock()
}

// frameworkStateWants reports which state variants n needs for the
// framework's own state rules: for each state, whether some framework
// state selector matches n in that state. Cheap — only the (few) state
// selectors are tried — so nodes no framework state rule targets pay
// nothing extra.
func frameworkStateWants(n *Node) (hover, focus, focusVisible, active bool) {
	frameworkCSS.mu.RLock()
	defer frameworkCSS.mu.RUnlock()
	if len(frameworkCSS.stateSels) == 0 {
		return
	}
	try := func(want bool, st selectorState) bool {
		if !want {
			return false
		}
		for _, sel := range frameworkCSS.stateSels {
			if sel.matches(n, st) {
				return true
			}
		}
		return false
	}
	hover = try(frameworkCSS.hover, selectorState{hover: true})
	focus = try(frameworkCSS.focus, selectorState{focus: true})
	focusVisible = try(frameworkCSS.focusVisible, selectorState{focus: true, focusVisible: true})
	active = try(frameworkCSS.active, selectorState{hover: true, active: true})
	return
}

// frameworkDecls returns the framework rules' declarations matching n,
// with their specificity, for the tier-0 cascade.
func frameworkDecls(n *Node, st selectorState) []matchedDecl {
	frameworkCSS.mu.RLock()
	defer frameworkCSS.mu.RUnlock()
	var out []matchedDecl
	for _, rule := range frameworkCSS.rules {
		best := -1
		var ba, bb, bc int
		for _, sel := range rule.Selectors {
			if sel.matches(n, st) {
				a, b, c := sel.specificity()
				if score := a*10000 + b*100 + c; score > best {
					best, ba, bb, bc = score, a, b, c
				}
			}
		}
		if best >= 0 {
			for _, d := range rule.Declarations {
				out = append(out, matchedDecl{decl: d, a: ba, b: bb, c: bc, tier: 0})
			}
		}
	}
	return out
}

// inlineTags are the elements whose default `display` is inline.
var inlineTags = map[string]bool{
	"a": true, "span": true, "strong": true, "b": true, "em": true,
	"i": true, "small": true, "code": true, "label": true, "u": true,
	"abbr": true, "mark": true, "sub": true, "sup": true, "img": true,
	"input": true, "button": true, "select": true, "textarea": true, "br": true,
	"s": true, "del": true, "strike": true, "ins": true,
	"canvas": true, "svg": true, "video": true, "audio": true,
	// Phrasing elements with no UA styling of their own beyond inline.
	"time": true, "cite": true, "q": true, "dfn": true, "kbd": true,
	"samp": true, "var": true, "bdi": true, "bdo": true, "data": true,
	"font": true, "big": true, "tt": true, "nobr": true, "acronym": true,
	"wbr": true, "output": true, "ruby": true, "rt": true, "rp": true,
	"picture": true, "slot": true,
}

// blockTags are the HTML elements whose UA display is block-level (HTML
// § 15.3). With SetWebCompat on, every other element —
// including unknown and custom elements — is inline, as in a browser.
var blockTags = map[string]bool{
	"html": true, "body": true, "address": true, "article": true, "aside": true,
	"blockquote": true, "center": true, "dd": true, "details": true, "dialog": true,
	"dir": true, "div": true, "dl": true, "dt": true, "fieldset": true,
	"figcaption": true, "figure": true, "footer": true, "form": true, "h1": true,
	"h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "header": true,
	"hgroup": true, "hr": true, "legend": true, "li": true, "listing": true,
	"main": true, "menu": true, "nav": true, "ol": true, "optgroup": true,
	"option": true, "p": true, "plaintext": true, "pre": true, "search": true,
	"section": true, "summary": true, "ul": true, "xmp": true, "frameset": true,
	"frame": true, "noframes": true, "caption": true,
}

// webCompat is web-compatibility mode (SetWebCompat).
var webCompat bool

// SetWebCompat switches htmlcss to the behaviors a web browser needs
// where they differ from what qui apps were written against:
//
//   - elements without a UA rule — unknown tags and custom elements
//     (<my-widget>) — are inline, as HTML specifies (apps' own tags are
//     blocks otherwise);
//   - flex items get CSS's automatic minimum size (min-width/min-height:
//     auto never lets them shrink below their content; see
//     qui.Style.FlexAutoMinWidth).
//
// Off by default. Process-wide: a browser turns it on at startup.
func SetWebCompat(on bool) { webCompat = on; qui.SetWebFontMetrics(on) }

// foldableTag reports whether an inline element of this tag may fold into
// its parent's text run like a <span>: the phrasing tags, plus unknown /
// custom elements once those are inline.
func foldableTag(tag string, web bool) bool {
	if textLikeInline[tag] {
		return true
	}
	return web && !blockTags[tag] && !inlineTags[tag] && !nonRenderedTags[tag]
}

// defaultDisplay returns the initial CSS display for a tag.
func defaultDisplay(tag string, web bool) string {
	switch tag {
	case "none", "head", "title", "meta", "link", "script", "style", "noscript", "#comment":
		return "none"
	// <datalist> is a data holder, not a box: its options feed the linked
	// input's autocomplete (see htmlcss/datalist.go).
	case "datalist":
		return "none"
	// Table box types (see table.go). colgroup/col render no box of their own
	// — their width hints are read directly by buildTable; caption falls back
	// to block and is placed as a full-width spanning grid row.
	case "table":
		return "table"
	case "thead", "tbody", "tfoot":
		return "table-row-group"
	case "tr":
		return "table-row"
	case "td", "th":
		return "table-cell"
	case "colgroup", "col":
		return "none"
	}
	if inlineTags[tag] {
		if tag == "img" || tag == "input" || tag == "button" || tag == "select" || tag == "textarea" || tag == "canvas" || tag == "video" || tag == "audio" {
			return "inline-block"
		}
		return "inline"
	}
	if web && !blockTags[tag] {
		return "inline"
	}
	return "block"
}
