package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui"
)

// Static compilation: the one-shot Render path builds a live *El tree
// from a parsed DOM and restyles it once through the same StyleEngine
// the reactive path uses. There is ONE widget-assembly implementation —
// El.applyComputed / El.buildFlow — for both paths; this file only maps
// DOM structure onto El structure (attributes, text segments, form
// content) and skips statically-dead nodes.

// nonRenderedTags never produce a widget.
var nonRenderedTags = map[string]bool{
	"script": true, "style": true, "head": true, "meta": true,
	"link": true, "title": true, "noscript": true, "#comment": true,
}

// buildStaticEl compiles element node n (and its subtree) into an El
// tree. styles is the resolved style map for the ORIGINAL DOM — used
// only to skip display:none subtrees at compile time (the Els carry
// their own node mirrors for live restyling afterwards).
func (eng *StyleEngine) buildStaticEl(n *Node, styles map[*Node]*ComputedStyle) *El {
	if n.Type != ElementNode || (nonRenderedTags[n.Tag] && !eng.opts.ScriptDOM) {
		return nil
	}
	// display:none subtrees are skipped at compile time — except <colgroup>/
	// <col>, whose UA display is none but whose width hints buildTable reads
	// off the DOM node mirror (they build as childless, non-rendering Els so
	// their nodes land in the table's node.Children).
	if cs := styles[n]; cs != nil && cs.Display == "none" && n.Tag != "colgroup" && n.Tag != "col" &&
		!hiddenByClosedDetails(n) { // a closed <details>' content is built: opening it shows it
		return nil
	}

	e := newEl(n.Tag, eng)
	if len(n.AttrOrder) == len(n.Attrs) {
		for _, k := range n.AttrOrder {
			v := n.Attrs[k]
			e.storeAttr(k, v)
			e.node.Attrs[k] = v
		}
	} else {
		for k, v := range n.Attrs {
			e.storeAttr(k, v)
			e.node.Attrs[k] = v
		}
	}
	if id := n.ID(); id != "" {
		e.SetID(id)
	}

	// Form content maps onto the El control model.
	switch n.Tag {
	case "textarea":
		if txt := strings.TrimSpace(textContent(n)); txt != "" {
			e.storeAttr("value", txt)
		}
		return e
	case "select":
		e.readOptions(n)
		if eng.opts.ScriptDOM {
			// The options are DOM for scripts (select.options); the
			// control renders through its backing widget, not these.
			var kids []qui.Widget
			for _, c := range n.Children {
				if c.Type == ElementNode {
					if k := eng.buildStaticEl(c, styles); k != nil {
						kids = append(kids, k)
					}
				}
			}
			e.SetElementChildren(kids)
		}
		return e
	case "input":
		if _, ok := n.Attr("checked"); ok {
			if e.ctl().checked != true {
				e.ctlMut().checked = true
			}
		}
		// Autocomplete list. Resolved from the ORIGINAL parsed DOM (not the
		// El's node mirror): the <datalist> is display:none, so compile-time
		// pruning keeps it out of the El tree entirely.
		e.ctlMut().suggestions = datalistSuggestions(n)
		return e
	case "img", "br", "hr":
		return e
	case "svg":
		if eng.opts.ScriptDOM {
			// A replaced box drawn from its own subtree; the subtree is
			// DOM for scripts (never laid out itself).
			e.buildInlineSVG(n)
			var kids []qui.Widget
			for _, c := range n.Children {
				switch c.Type {
				case ElementNode:
					k := newEl(c.Tag, eng)
					buildSVGSubtree(k, c, eng)
					kids = append(kids, k)
				case TextNode:
					kids = append(kids, newTextEl(c.Text, eng))
				}
			}
			e.SetElementChildren(kids)
			return e
		}
	case "script", "style", "noscript":
		// Raw text elements (ScriptDOM only): the source stays verbatim —
		// a JSON data block must still parse.
		e.text = textContent(n)
		return e
	}

	// Pure-text container → the cheap Label leaf path.
	elemKids := 0
	for _, c := range n.Children {
		if c.Type == ElementNode && (!nonRenderedTags[c.Tag] || eng.opts.ScriptDOM) || c.Type == CommentNode && eng.opts.ScriptDOM {
			elemKids++
		}
	}
	if elemKids == 0 {
		// Only direct text belongs to this leaf. Non-rendered children
		// (notably an inline <style>) must not leak their source into it.
		var text strings.Builder
		for _, c := range n.Children {
			if c.Type == TextNode {
				text.WriteString(c.Text)
			}
		}
		raw := text.String()
		e.text = collapseFor(raw, styles[n])
		if (eng.web || eng.opts.ScriptDOM) && raw != e.text {
			e.layMut().domText, e.layMut().domTextSet = raw, true
		}
		return e
	}

	// Mixed content: text nodes become anonymous text segments so they
	// keep their position among the element children (El.buildFlow folds
	// them into anonymous inline runs). Whitespace-only text nodes are
	// kept only when the element has inline-ish content at all — they
	// are the word gaps between adjacent inline pieces; between blocks
	// they'd only leak empty labels.
	hasInlineish := false
	for _, c := range n.Children {
		if c.Type == TextNode && collapseText(c.Text) != "" {
			hasInlineish = true
			break
		}
		// Any inline-level element counts — inline-block controls too
		// (`<button>A</button> <input>` keeps its word space).
		if c.Type == ElementNode && (textLikeInline[c.Tag] ||
			(styles[c] != nil && strings.HasPrefix(styles[c].Display, "inline"))) {
			hasInlineish = true
			break
		}
	}
	var kids []qui.Widget
	for _, c := range n.Children {
		switch c.Type {
		case TextNode:
			// Scripts see every text node (React hydrates against them);
			// otherwise inter-block whitespace is dropped up front.
			if !hasInlineish && collapseText(c.Text) == "" && !eng.opts.ScriptDOM && !eng.opts.DocumentRoot {
				continue
			}
			kids = append(kids, newTextEl(c.Text, eng))
		case ElementNode:
			if eng.allowDeclarative && c.Tag == "template" && (c.AttrOr("shadowrootmode", "") == "open" || c.AttrOr("shadowrootmode", "") == "closed") && e.sdom().shadowRoot == nil {
				r := e.AttachShadow(c.AttrOr("shadowrootmode", ""))
				var sk []qui.Widget
				script := eng.opts.ScriptDOM
				eng.opts.ScriptDOM = true
				for _, sc := range c.Children {
					if sc.Type == ElementNode {
						if k := eng.buildStaticEl(sc, nil); k != nil {
							sk = append(sk, k)
						}
					} else if sc.Type == TextNode {
						sk = append(sk, newTextEl(sc.Text, eng))
					} else if sc.Type == CommentNode && script {
						sk = append(sk, newCommentEl(sc.Text, eng))
					}
				}
				eng.opts.ScriptDOM = script
				r.SetElementChildren(sk)
				r.sdomMut().shadowCSS = collectShadowStyles(r)
				continue
			}
			if k := eng.buildStaticEl(c, styles); k != nil {
				kids = append(kids, k)
			}
		case CommentNode:
			if eng.opts.ScriptDOM {
				kids = append(kids, newCommentEl(c.Text, eng))
			}
		}
	}
	e.SetElementChildren(kids)
	return e
}

// collectStaticIndexes walks the ELEMENT tree filling the id / class
// lookup maps (first-in-document-order wins for duplicate ids). Every
// element appears — including inline pieces that fold into a text run;
// those are addressable El objects even though they don't materialize
// as standalone boxes.
func collectStaticIndexes(e *El, byID map[string]qui.Widget, byClass map[string][]qui.Widget) {
	if e == nil || e.isTextSeg() {
		return
	}
	if id := e.attrs["id"]; id != "" {
		if _, dup := byID[id]; !dup {
			byID[id] = e
		}
	}
	for _, c := range strings.Fields(e.attrs["class"]) {
		byClass[c] = append(byClass[c], e)
	}
	if e.sdom().shadowRoot != nil {
		collectStaticIndexes(e.sdom().shadowRoot, byID, byClass)
	}
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok {
			collectStaticIndexes(ke, byID, byClass)
		}
	}
}

// --- structural predicates, shared with other builders ---
//
// The reactive/html template compiler maps markup onto El trees the same
// way buildStaticEl does. These three predicates are the rules it has to
// agree on; exporting them keeps ONE table per rule rather than a copy
// that silently drifts.

// CollapseText collapses runs of whitespace to single spaces and trims,
// the CSS `white-space: normal` rule. A text node is insignificant
// exactly when this returns "".
func CollapseText(s string) string { return collapseText(s) }

// IsInlineTag reports whether tag is one of the text-like inline elements
// (span, b, em, a, …) that share a line and a baseline with surrounding
// text rather than stacking as blocks.
func IsInlineTag(tag string) bool { return textLikeInline[tag] }

// IsNonRenderedTag reports whether tag never produces a widget (script,
// style, head, meta, link, title).
func IsNonRenderedTag(tag string) bool { return nonRenderedTags[tag] }

// buildSVGSubtree mirrors an SVG node's subtree as plain elements (DOM
// only: the <svg> draws itself from them).
func buildSVGSubtree(e *El, n *Node, eng *StyleEngine) {
	keys := n.AttrOrder
	if len(keys) != len(n.Attrs) {
		keys = nil
		for k := range n.Attrs {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		e.storeAttr(k, n.Attrs[k])
		e.node.Attrs[k] = n.Attrs[k]
	}
	var kids []qui.Widget
	for _, c := range n.Children {
		switch c.Type {
		case ElementNode:
			k := newEl(c.Tag, eng)
			buildSVGSubtree(k, c, eng)
			kids = append(kids, k)
		case TextNode:
			kids = append(kids, newTextEl(c.Text, eng))
		}
	}
	if len(kids) > 0 {
		e.SetElementChildren(kids)
	}
}
