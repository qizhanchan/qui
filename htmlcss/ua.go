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
	for _, rule := range sheet.Rules {
		for _, sel := range rule.Selectors {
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

// uaTagFor is the UA-sheet key for a node: its tag, except that push-button
// input types borrow <button>'s chrome and checkbox / radio inputs get
// their own rule.
func uaTagFor(n *Node) string {
	web := nodeWeb(n)
	if web && (n.Tag == "ul" || n.Tag == "ol" || n.Tag == "menu") {
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Tag == "ul" || p.Tag == "ol" || p.Tag == "menu" {
				return "nested-list"
			}
		}
	}
	if web && n.Tag == "abbr" {
		if _, ok := n.Attr("title"); ok {
			return "abbr-titled"
		}
	}
	if n.Tag != "input" {
		return n.Tag
	}
	switch n.AttrOr("type", "") {
	case "submit", "reset", "button", "file", "color":
		return "button"
	case "checkbox", "radio":
		return "input-checkable"
	case "image":
		// html.css: `input[type=image i]` resets appearance, padding,
		// background and border — the image is the whole box.
		return "input-image"
	}
	return n.Tag
}

// uaDeclarations returns the default declarations for a tag.
func uaDeclarations(tag string, web bool) []Declaration {
	if web {
		switch tag {
		case "abbr-titled":
			return decls("text-decoration", "underline dotted")
		case "button":
			return decls("padding", "1px 6px", "background-color", "#efefef", "border", "2px solid #767676", "border-radius", "3px", "text-align", "center", "box-sizing", "border-box", "font-family", "Arial", "font-size", "13.3333px", "line-height", "normal")
		case "input":
			return decls("font-family", "Arial", "font-size", "13.3333px", "line-height", "normal", "padding", "1px 2px", "border", "2px solid #767676")
		case "select":
			return decls("font-family", "Arial", "font-size", "13.3333px", "line-height", "normal", "box-sizing", "border-box", "border", "1px solid #767676", "padding", "0")
		case "input-image":
			return decls("cursor", "pointer")
		}
	}
	switch tag {
	// Headings, paragraphs and lists follow Chrome's UA stylesheet
	// (html.css): font sizes in em of the parent, margins in em of the
	// element's own size.
	case "h1":
		return decls("font-size", "2em", "font-weight", "bold", "margin", "0.67em 0")
	case "h2":
		return decls("font-size", "1.5em", "font-weight", "bold", "margin", "0.83em 0")
	case "h3":
		return decls("font-size", "1.17em", "font-weight", "bold", "margin", "1em 0")
	case "h4":
		return decls("font-weight", "bold", "margin", "1.33em 0")
	case "h5":
		return decls("font-size", "0.83em", "font-weight", "bold", "margin", "1.67em 0")
	case "h6":
		return decls("font-size", "0.67em", "font-weight", "bold", "margin", "2.33em 0")
	case "p":
		return decls("margin", "1em 0")
	case "strong", "b":
		// HTML §15.3.4: `b, strong { font-weight: bolder; }` — relative to
		// the parent, so <b> inside a 300-weight paragraph is 400.
		return decls("font-weight", "bolder")
	case "mark":
		// HTML §15.3.4: `mark { background: yellow; color: black; }`.
		return decls("background-color", "yellow", "color", "black")
	case "table":
		// A table's width is its border box, as in Chrome's UA sheet.
		return decls("border-spacing", "2px", "box-sizing", "border-box")
	// HTML §15.3.9 (tables), as Chrome's html.css: row groups are
	// vertical-align: middle, rows and cells inherit it, so a cell's
	// content is centered in its row unless the author says otherwise.
	// (Chrome's `table > tr { middle }` needs no rule: the HTML parser
	// always wraps such a row in a <tbody>.)
	case "thead", "tbody", "tfoot":
		return decls("vertical-align", "middle")
	case "tr":
		return decls("vertical-align", "inherit")
	case "td":
		return decls("padding", "1px", "vertical-align", "inherit")
	case "th":
		// Header cells: bold + centered by default (browser UA).
		return decls("font-weight", "bold", "text-align", "center", "padding", "1px", "vertical-align", "inherit")
	case "caption":
		// Table caption: centered (Chrome's html.css has no padding).
		return decls("text-align", "center")
	case "em", "i", "cite", "dfn", "var", "address":
		return decls("font-style", "italic")
	case "kbd", "samp", "tt":
		return decls("font-family", "monospace")
	case "big":
		return decls("font-size", "1.2em")
	case "sup":
		return decls("vertical-align", "super", "font-size", "smaller")
	case "sub":
		return decls("vertical-align", "sub", "font-size", "smaller")
	case "nobr":
		return decls("white-space", "nowrap")
	case "small":
		return decls("font-size", "0.8333em") // Chrome's `smaller`: 1/1.2
	case "a":
		// `cursor: pointer` matches the UA sheet. (<button> deliberately does
		// NOT get it — browsers leave buttons on `cursor: default`.)
		return decls("color", "#0000ee", "text-decoration", "underline",
			"cursor", "pointer")
	case "s", "del", "strike":
		return decls("text-decoration", "line-through")
	case "ins", "u":
		return decls("text-decoration", "underline")
	case "code":
		return decls("font-family", "monospace")
	case "pre":
		return decls("font-family", "monospace", "margin", "1em 0", "white-space", "pre")
	case "nested-list":
		return decls("margin", "0", "padding-left", "40px")
	case "ul", "ol", "menu":
		return decls("margin", "1em 0", "padding-left", "40px")
	case "dl":
		return decls("margin", "1em 0")
	case "dd":
		return decls("margin-left", "40px")
	case "figure":
		return decls("margin", "1em 40px")
	case "fieldset":
		// Chrome: margin 0 2px, padding .35em .75em .625em, a 2px groove
		// border (painted solid here — qui has no groove style).
		return decls("border", "2px solid #c0c0c0",
			"padding", "0.35em 0.75em 0.625em", "margin", "0 2px")
	case "legend":
		return decls("padding", "0 2px")
	case "blockquote":
		return decls("margin", "1em 40px")
	case "hr":
		return decls("margin", "0.5em 0")
	case "button":
		// Chrome's push button: its UA values (padding 1px 6px, the #efefef
		// face, centered text, border-box, the 13.33px control font), with
		// the border drawn the way its native theme paints it — a 1px
		// #767676 hairline with slightly rounded corners — rather than the
		// 2px outset border it reports. Hover / press darken the face
		// (defaultButtonStates).
		// The 1px hairline sits in Chrome's 2px border box, so the padding
		// takes the other pixel per side: same outer size as Chrome's.
		return decls("padding", "2px 7px", "background-color", "#efefef",
			"border", "1px solid #767676", "border-radius", "3px",
			"text-align", "center", "box-sizing", "border-box",
			"font-size", "13.3333px", "line-height", "normal")
	case "input", "textarea":
		// Form controls use the small control font (Chrome's
		// `font: -webkit-small-control`, which also resets line-height).
		return decls("font-size", "13.3333px", "line-height", "normal")
	case "select":
		return decls("font-size", "13.3333px", "line-height", "normal", "box-sizing", "border-box")
	case "input-checkable":
		// <input type=checkbox|radio> (see uaTagFor).
		return decls("font-size", "13.3333px", "line-height", "normal",
			"margin", "3px 3px 3px 4px", "box-sizing", "border-box")
	case "body":
		return decls("margin", "8px")
	default:
		return nil
	}
}

// decls builds a declaration slice from alternating prop, value strings.
func decls(pairs ...string) []Declaration {
	var out []Declaration
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, Declaration{Property: pairs[i], Value: pairs[i+1]})
	}
	return out
}
