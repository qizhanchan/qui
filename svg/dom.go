package svg

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strings"
)

const (
	nsSVG   = "http://www.w3.org/2000/svg"
	nsXLink = "http://www.w3.org/1999/xlink"
	nsXML   = "http://www.w3.org/XML/1998/namespace"
)

// node is a parsed XML element (or, with name == "", a text node). The DOM
// lives only while a document is built; rendering uses the tree build.go
// makes from it.
type node struct {
	name   string // local name; "" for text
	attrs  []attr
	kids   []*node
	parent *node
	text   string
	// pos is the element's 1-based position among its element siblings.
	pos int

	decl map[string]declValue // cascaded declarations (css.go)
}

type attr struct{ name, value string }

// attr returns an attribute value.
func (n *node) attr(name string) (string, bool) {
	for _, a := range n.attrs {
		if a.name == name {
			return a.value, true
		}
	}
	return "", false
}

func (n *node) attrOr(name, def string) string {
	if v, ok := n.attr(name); ok {
		return v
	}
	return def
}

// href is href, or xlink:href when there is no plain one (SVG 2).
func (n *node) href() string {
	if v, ok := n.attr("href"); ok {
		return v
	}
	v, _ := n.attr("xlink:href")
	return v
}

// elems are the element children.
func (n *node) elems() []*node {
	out := make([]*node, 0, len(n.kids))
	for _, k := range n.kids {
		if k.name != "" {
			out = append(out, k)
		}
	}
	return out
}

// textContent is the concatenated text of the subtree.
func (n *node) textContent() string {
	var b strings.Builder
	var walk func(*node)
	walk = func(m *node) {
		if m.name == "" {
			b.WriteString(m.text)
			return
		}
		for _, k := range m.kids {
			walk(k)
		}
	}
	walk(n)
	return b.String()
}

// dom is a parsed document.
type dom struct {
	root  *node
	ids   map[string]*node
	sheet []rule
	// extSheets are the hrefs of <?xml-stylesheet?> instructions.
	extSheets []string
}

var entityDecl = regexp.MustCompile(`<!ENTITY\s+([A-Za-z_:][-A-Za-z0-9._:]*)\s+(?:"([^"]*)"|'([^']*)')\s*>`)

// expandEntities substitutes the general entities declared in the
// internal DTD subset, which encoding/xml does not read — including ones
// whose value is markup.
func expandEntities(data []byte) []byte {
	i := bytes.Index(data, []byte("<!DOCTYPE"))
	if i < 0 {
		return data
	}
	open := bytes.IndexByte(data[i:], '[')
	gt := bytes.IndexByte(data[i:], '>')
	if open < 0 || (gt >= 0 && gt < open) {
		return data
	}
	end := bytes.Index(data[i+open:], []byte("]>"))
	if end < 0 {
		return data
	}
	subset := data[i+open : i+open+end]
	ents := map[string]string{}
	for _, m := range entityDecl.FindAllSubmatch(subset, -1) {
		v := string(m[2])
		if len(m[3]) > 0 {
			v = string(m[3])
		}
		if _, dup := ents[string(m[1])]; !dup { // the first declaration binds
			ents[string(m[1])] = v
		}
	}
	if len(ents) == 0 {
		return data
	}
	head := data[:i+open+end+2]
	body := string(data[i+open+end+2:])
	for range 4 { // entities may reference entities
		changed := false
		for k, v := range ents {
			ref := "&" + k + ";"
			if strings.Contains(body, ref) {
				body = strings.ReplaceAll(body, ref, v)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	out := append([]byte(nil), head...)
	return append(out, body...)
}

// parseDOM reads an XML document. Like a browser it keeps what parsed
// before an XML error. Elements outside the SVG namespace are kept (so
// ids resolve) but marked by name prefix "!" and never rendered; a
// document with no namespace at all is read as SVG (inline markup and
// hand-written icons often omit xmlns).
func parseDOM(data []byte) (*dom, error) {
	data = expandEntities(data)
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	d := &dom{ids: map[string]*node{}}
	var stack []*node
	var cur *node
	keepText := 0 // depth inside text content / style elements
	var perr error
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			perr = err
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, parent: cur}
			if t.Name.Space != "" && t.Name.Space != nsSVG {
				n.name = "!" + n.name
			}
			for _, a := range t.Attr {
				name := a.Name.Local
				switch a.Name.Space {
				case "":
				case nsXLink, "xlink":
					name = "xlink:" + name
				case nsXML, "xml":
					name = "xml:" + name
				case "xmlns":
					continue
				default:
					continue // attributes in other namespaces are not SVG's
				}
				if name == "xmlns" {
					continue
				}
				n.attrs = append(n.attrs, attr{name, a.Value})
			}
			if cur == nil {
				if d.root != nil {
					continue
				}
				d.root = n
			} else {
				n.pos = 1
				for _, k := range cur.kids {
					if k.name != "" {
						n.pos++
					}
				}
				cur.kids = append(cur.kids, n)
			}
			if id, ok := n.attr("id"); ok && id != "" {
				if _, dup := d.ids[id]; !dup {
					d.ids[id] = n
				}
			}
			stack = append(stack, n)
			cur = n
			if keepText > 0 || isTextKeeper(n.name) {
				keepText++
			}
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			if keepText > 0 {
				keepText--
			}
			stack = stack[:len(stack)-1]
			if len(stack) > 0 {
				cur = stack[len(stack)-1]
			} else {
				cur = nil
			}
		case xml.ProcInst:
			if t.Target == "xml-stylesheet" {
				pa := string(t.Inst)
				if typ, ok := procAttr(pa, "type"); !ok || typ == "text/css" {
					if href, ok := procAttr(pa, "href"); ok {
						d.extSheets = append(d.extSheets, href)
					}
				}
			}
		case xml.CharData:
			if cur != nil && keepText > 0 {
				cur.kids = append(cur.kids, &node{text: string(t), parent: cur})
			}
		}
	}
	if d.root == nil {
		return nil, perr
	}
	return d, nil
}

// style applies the style sheets: external ones (loaded by load), then
// the document's <style> elements.
func (d *dom) style(load func(string) ([]byte, bool)) {
	var rules []rule
	for _, href := range d.extSheets {
		if data, ok := load(href); ok {
			rules = append(rules, parseSheetImports(string(data), load, 1)...)
		}
	}
	rules = append(rules, collectSheets(d.root, load)...)
	for i := range rules {
		rules[i].order = i
	}
	d.sheet = rules
	cascade(d)
}

// procAttr reads a pseudo-attribute of a processing instruction.
func procAttr(inst, name string) (string, bool) {
	i := strings.Index(inst, name+"=")
	if i < 0 || len(inst) <= i+len(name)+1 {
		return "", false
	}
	rest := inst[i+len(name)+1:]
	q := rest[0]
	if q != '"' && q != '\'' {
		return "", false
	}
	end := strings.IndexByte(rest[1:], q)
	if end < 0 {
		return "", false
	}
	return rest[1 : 1+end], true
}

func isTextKeeper(name string) bool {
	switch name {
	case "text", "style":
		return true
	}
	return false
}
