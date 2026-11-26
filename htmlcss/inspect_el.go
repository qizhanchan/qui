package htmlcss

import (
	"fmt"
	"strings"
)

// Per-element inspection for in-app DevTools: the same Styles + box model
// view the agent's DOMTree.Styles serves, for one live element without
// projecting the whole window through the accessibility tree.

// InspectElement returns el's DevTools styles view: the cascade's winning
// declarations, every matched rule (inline, author by specificity, then
// user-agent) and the box model. BoxModel.Content is left zero: the
// caller knows where the element sits on screen. UI goroutine only.
func InspectElement(el *El) *ElementStyles {
	if el == nil {
		return &ElementStyles{Computed: map[string]string{}}
	}
	d := &DOMNode{Tag: el.tag, el: el}
	if el.node != nil {
		d.ID = el.node.ID()
		d.Classes = el.node.Classes()
	}
	return d.styles()
}

// InspectDesc implements qui.InspectDescriber: the element as a CSS
// selector fragment — tag, #id and up to two classes ("+N" more) —
// the form agent errors and the document-view snapshot use.
func (e *El) InspectDesc() string {
	if e == nil {
		return ""
	}
	if e.isTextSeg() {
		return "#text"
	}
	if e.IsComment() {
		return "#comment"
	}
	attrs := e.attrSnapshot()
	return selectorDesc(e.tag, attrs["id"], strings.Fields(attrs["class"]), 2)
}

// selectorDesc writes tag#id.c1.c2 with at most maxClasses classes; the
// rest are counted as "+N".
func selectorDesc(tag, id string, classes []string, maxClasses int) string {
	var b strings.Builder
	b.WriteString(tag)
	if id != "" {
		b.WriteString("#" + cssIdent(id))
	}
	for i, c := range classes {
		if maxClasses >= 0 && i >= maxClasses {
			fmt.Fprintf(&b, "+%d", len(classes)-i)
			break
		}
		b.WriteString("." + cssIdent(c))
	}
	return b.String()
}

// cssIdent escapes s for use as an identifier in a selector, so a desc
// can be pasted into a CSS selector even when the class holds ':' or '/'
// (Tailwind's "md:flex", "w-1/2").
func cssIdent(s string) string {
	var b strings.Builder
	for i, r := range s {
		ok := r == '-' || r == '_' || r >= 0x80 ||
			r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9'
		if i == 0 && r == '-' && len(s) > 1 && s[1] >= '0' && s[1] <= '9' {
			ok = false
		}
		if ok {
			b.WriteRune(r)
			continue
		}
		if r >= '0' && r <= '9' {
			fmt.Fprintf(&b, `\%x `, r)
			continue
		}
		b.WriteByte('\\')
		b.WriteRune(r)
	}
	return b.String()
}
