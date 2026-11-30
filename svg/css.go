package svg

import (
	"sort"
	"strconv"
	"strings"
)

// declValue is a cascaded declaration.
type declValue struct {
	value string
	prio  int // presentation 0 < author 1 < style attr 2 < author !important 3 < style !important 4
	spec  int
	order int
}

type decl struct {
	prop, value string
	important   bool
}

type rule struct {
	sel   *selector
	decls []decl
	order int
}

// selector is a complex selector: compounds joined by combinators, stored
// right to left for matching.
type selector struct {
	parts []compound // parts[0] is the subject
	combs []byte     // combs[i] joins parts[i] to parts[i+1]: ' ', '>', '+', '~'
	spec  int
}

type compound struct {
	tag     string // "" or "*" matches any
	ids     []string
	classes []string
	attrs   []attrSel
	pseudos []pseudo
}

type attrSel struct {
	name, op, value string
}

type pseudo struct {
	name string
	a, b int         // nth-*
	not  []*selector // :not()
}

// collectSheets parses every <style> element (type text/css or none).
func collectSheets(root *node, load func(string) ([]byte, bool)) []rule {
	var rules []rule
	var walk func(*node)
	walk = func(n *node) {
		if n.name == "style" {
			if t, ok := n.attr("type"); !ok || t == "" || strings.EqualFold(t, "text/css") {
				rules = append(rules, parseSheetImports(n.textContent(), load, 0)...)
			}
			return
		}
		for _, k := range n.kids {
			if k.name != "" {
				walk(k)
			}
		}
	}
	walk(root)
	for i := range rules {
		rules[i].order = i
	}
	return rules
}

func stripComments(s string) string {
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			return s
		}
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			return s[:i]
		}
		s = s[:i] + " " + s[i+2+j+2:]
	}
}

// parseSheetImports parses a sheet with its @import rules loaded first
// (depth-limited).
func parseSheetImports(css string, load func(string) ([]byte, bool), depth int) []rule {
	var rules []rule
	rest := stripComments(css)
	for {
		t := strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(strings.ToLower(t), "@import") {
			break
		}
		end := strings.IndexByte(t, ';')
		stmt := t[len("@import"):]
		if end >= 0 {
			stmt = t[len("@import"):end]
			rest = t[end+1:]
		} else {
			rest = ""
		}
		href := strings.TrimSpace(stmt)
		if strings.HasPrefix(strings.ToLower(href), "url(") {
			if i := strings.IndexByte(href, ')'); i > 0 {
				href = strings.TrimSpace(href[4:i])
			}
		} else if f := strings.Fields(href); len(f) > 0 {
			href = f[0]
		}
		href = strings.Trim(href, `"'`)
		if load != nil && depth < 4 {
			if data, ok := load(href); ok {
				rules = append(rules, parseSheetImports(string(data), load, depth+1)...)
			}
		}
		if end < 0 {
			break
		}
	}
	return append(rules, parseSheet(rest, 0)...)
}

// parseSheet parses a style sheet. At-rules are skipped, except @media
// blocks for all / screen, whose rules apply.
func parseSheet(css string, base int) []rule {
	css = stripComments(css)
	var rules []rule
	for len(css) > 0 {
		css = strings.TrimLeft(css, " \t\r\n")
		if css == "" {
			break
		}
		if css[0] == '@' {
			brace := strings.IndexByte(css, '{')
			semi := strings.IndexByte(css, ';')
			if semi >= 0 && (brace < 0 || semi < brace) {
				css = css[semi+1:]
				continue
			}
			if brace < 0 {
				break
			}
			end := matchBrace(css, brace)
			prelude := strings.TrimSpace(css[1:brace])
			if strings.HasPrefix(prelude, "media") {
				q := strings.ToLower(strings.TrimSpace(prelude[5:]))
				if q == "" || q == "all" || q == "screen" {
					rules = append(rules, parseSheet(css[brace+1:end], base+len(rules))...)
				}
			}
			css = css[min(end+1, len(css)):]
			continue
		}
		brace := strings.IndexByte(css, '{')
		if brace < 0 {
			break
		}
		end := matchBrace(css, brace)
		prelude := css[:brace]
		body := css[brace+1 : min(end, len(css))]
		css = css[min(end+1, len(css)):]
		decls := parseDecls(body)
		sels, ok := parseSelectorList(prelude)
		if !ok {
			continue // an invalid selector drops the whole rule
		}
		for _, s := range sels {
			rules = append(rules, rule{sel: s, decls: decls})
		}
	}
	return rules
}

func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// parseDecls parses "prop: value; …" (a style attribute or rule body).
func parseDecls(s string) []decl {
	var out []decl
	for _, part := range splitTopLevel(stripComments(s), ';') {
		colon := strings.IndexByte(part, ':')
		if colon < 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(part[:colon]))
		val := strings.TrimSpace(part[colon+1:])
		imp := false
		if i := strings.LastIndexByte(val, '!'); i >= 0 && strings.EqualFold(strings.TrimSpace(val[i+1:]), "important") {
			imp = true
			val = strings.TrimSpace(val[:i])
		}
		if prop == "" || val == "" {
			continue
		}
		out = append(out, decl{prop, val, imp})
	}
	return out
}

// splitTopLevel splits on sep outside parentheses and quotes.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth := 0
	var q byte
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func parseSelectorList(s string) ([]*selector, bool) {
	var out []*selector
	for _, part := range splitTopLevel(s, ',') {
		sel, ok := parseSelector(strings.TrimSpace(part))
		if !ok {
			return nil, false
		}
		out = append(out, sel)
	}
	return out, len(out) > 0
}

func isIdentChar(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || c == '\\'
}

func readIdent(s string, i int) (string, int) {
	j := i
	for j < len(s) && isIdentChar(s[j]) {
		j++
	}
	return s[i:j], j
}

func parseSelector(s string) (*selector, bool) {
	if s == "" {
		return nil, false
	}
	var parts []compound
	var combs []byte
	i := 0
	for {
		// combinator
		ws := false
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
			ws = true
		}
		if i >= len(s) {
			break
		}
		if len(parts) > 0 {
			comb := byte(' ')
			if s[i] == '>' || s[i] == '+' || s[i] == '~' {
				comb = s[i]
				i++
				for i < len(s) && s[i] == ' ' {
					i++
				}
			} else if !ws {
				return nil, false
			}
			combs = append(combs, comb)
		}
		c, j, ok := parseCompound(s, i)
		if !ok || j == i {
			return nil, false
		}
		parts = append(parts, c)
		i = j
	}
	if len(parts) == 0 || len(combs) != len(parts)-1 {
		return nil, false
	}
	// reverse: subject first
	sel := &selector{}
	for k := len(parts) - 1; k >= 0; k-- {
		sel.parts = append(sel.parts, parts[k])
	}
	for k := len(combs) - 1; k >= 0; k-- {
		sel.combs = append(sel.combs, combs[k])
	}
	for _, p := range sel.parts {
		sel.spec += p.specificity()
	}
	return sel, true
}

func (c compound) specificity() int {
	s := len(c.ids)*10000 + (len(c.classes)+len(c.attrs))*100
	for _, p := range c.pseudos {
		if p.name == "not" {
			best := 0
			for _, n := range p.not {
				best = max(best, n.spec)
			}
			s += best
		} else {
			s += 100
		}
	}
	if c.tag != "" && c.tag != "*" {
		s++
	}
	return s
}

func parseCompound(s string, i int) (compound, int, bool) {
	var c compound
	if i < len(s) && s[i] == '*' {
		c.tag = "*"
		i++
	} else if i < len(s) && isIdentChar(s[i]) {
		c.tag, i = readIdent(s, i)
	}
	for i < len(s) {
		switch s[i] {
		case '#':
			id, j := readIdent(s, i+1)
			if id == "" {
				return c, i, false
			}
			c.ids = append(c.ids, id)
			i = j
		case '.':
			cl, j := readIdent(s, i+1)
			if cl == "" {
				return c, i, false
			}
			c.classes = append(c.classes, cl)
			i = j
		case '[':
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				return c, i, false
			}
			a, ok := parseAttrSel(s[i+1 : i+end])
			if !ok {
				return c, i, false
			}
			c.attrs = append(c.attrs, a)
			i += end + 1
		case ':':
			if i+1 < len(s) && s[i+1] == ':' {
				return c, i, false // pseudo-elements never match an SVG element
			}
			name, j := readIdent(s, i+1)
			name = strings.ToLower(name)
			p := pseudo{name: name}
			if j < len(s) && s[j] == '(' {
				end := matchParen(s, j)
				if end < 0 {
					return c, i, false
				}
				arg := strings.TrimSpace(s[j+1 : end])
				j = end + 1
				switch name {
				case "not":
					sels, ok := parseSelectorList(arg)
					if !ok {
						return c, i, false
					}
					p.not = sels
				case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
					a, b, ok := parseNth(arg)
					if !ok {
						return c, i, false
					}
					p.a, p.b = a, b
				default:
					return c, i, false
				}
			} else {
				switch name {
				case "first-child", "last-child", "only-child", "first-of-type", "last-of-type", "only-of-type", "root", "empty":
				default:
					return c, i, false // dynamic or unknown: never matches → rule invalid as a browser drops it
				}
			}
			c.pseudos = append(c.pseudos, p)
			i = j
		default:
			return c, i, true
		}
	}
	return c, i, true
}

func matchParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func parseAttrSel(s string) (attrSel, bool) {
	s = strings.TrimSpace(s)
	for _, op := range []string{"~=", "|=", "^=", "$=", "*=", "="} {
		if i := strings.Index(s, op); i >= 0 {
			v := strings.TrimSpace(s[i+len(op):])
			if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
				v = v[1 : len(v)-1]
			}
			return attrSel{name: strings.TrimSpace(s[:i]), op: op, value: v}, true
		}
	}
	if s == "" {
		return attrSel{}, false
	}
	return attrSel{name: s}, true
}

func parseNth(s string) (int, int, bool) {
	s = strings.ToLower(strings.ReplaceAll(s, " ", ""))
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	n := strings.IndexByte(s, 'n')
	if n < 0 {
		b, err := strconv.Atoi(s)
		return 0, b, err == nil
	}
	a := 1
	switch as := s[:n]; as {
	case "", "+":
	case "-":
		a = -1
	default:
		v, err := strconv.Atoi(as)
		if err != nil {
			return 0, 0, false
		}
		a = v
	}
	b := 0
	if rest := s[n+1:]; rest != "" {
		v, err := strconv.Atoi(rest)
		if err != nil {
			return 0, 0, false
		}
		b = v
	}
	return a, b, true
}

func nthMatch(a, b, pos int) bool {
	if a == 0 {
		return pos == b
	}
	k := pos - b
	return k%a == 0 && k/a >= 0
}

func (s *selector) matches(n *node) bool { return s.matchFrom(0, n) }

func (s *selector) matchFrom(i int, n *node) bool {
	if !s.parts[i].matches(n) {
		return false
	}
	if i == len(s.parts)-1 {
		return true
	}
	switch s.combs[i] {
	case '>':
		return n.parent != nil && s.matchFrom(i+1, n.parent)
	case ' ':
		for p := n.parent; p != nil; p = p.parent {
			if s.matchFrom(i+1, p) {
				return true
			}
		}
	case '+':
		if p := prevElem(n); p != nil {
			return s.matchFrom(i+1, p)
		}
	case '~':
		for p := prevElem(n); p != nil; p = prevElem(p) {
			if s.matchFrom(i+1, p) {
				return true
			}
		}
	}
	return false
}

func prevElem(n *node) *node {
	if n.parent == nil {
		return nil
	}
	var prev *node
	for _, k := range n.parent.kids {
		if k == n {
			return prev
		}
		if k.name != "" {
			prev = k
		}
	}
	return nil
}

func siblings(n *node) []*node {
	if n.parent == nil {
		return []*node{n}
	}
	return n.parent.elems()
}

func (c compound) matches(n *node) bool {
	if c.tag != "" && c.tag != "*" && c.tag != n.name {
		return false
	}
	for _, id := range c.ids {
		if v, _ := n.attr("id"); v != id {
			return false
		}
	}
	if len(c.classes) > 0 {
		cls := strings.Fields(n.attrOr("class", ""))
		for _, want := range c.classes {
			found := false
			for _, have := range cls {
				if have == want {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	for _, a := range c.attrs {
		v, ok := n.attr(a.name)
		if !ok {
			return false
		}
		switch a.op {
		case "=":
			ok = v == a.value
		case "~=":
			ok = false
			for _, f := range strings.Fields(v) {
				if f == a.value {
					ok = true
				}
			}
		case "|=":
			ok = v == a.value || strings.HasPrefix(v, a.value+"-")
		case "^=":
			ok = a.value != "" && strings.HasPrefix(v, a.value)
		case "$=":
			ok = a.value != "" && strings.HasSuffix(v, a.value)
		case "*=":
			ok = a.value != "" && strings.Contains(v, a.value)
		}
		if !ok {
			return false
		}
	}
	for _, p := range c.pseudos {
		if !p.matches(n) {
			return false
		}
	}
	return true
}

func (p pseudo) matches(n *node) bool {
	switch p.name {
	case "root":
		return n.parent == nil
	case "empty":
		for _, k := range n.kids {
			if k.name != "" || k.text != "" {
				return false
			}
		}
		return true
	case "not":
		for _, s := range p.not {
			if s.matches(n) {
				return false
			}
		}
		return true
	}
	sib := siblings(n)
	var idx, idxType, nType int
	for i, k := range sib {
		if k == n {
			idx = i + 1
		}
		if k.name == n.name {
			nType++
			if k == n {
				idxType = nType
			}
		}
	}
	switch p.name {
	case "first-child":
		return idx == 1
	case "last-child":
		return idx == len(sib)
	case "only-child":
		return len(sib) == 1
	case "first-of-type":
		return idxType == 1
	case "last-of-type":
		return idxType == nType
	case "only-of-type":
		return nType == 1
	case "nth-child":
		return nthMatch(p.a, p.b, idx)
	case "nth-last-child":
		return nthMatch(p.a, p.b, len(sib)-idx+1)
	case "nth-of-type":
		return nthMatch(p.a, p.b, idxType)
	case "nth-last-of-type":
		return nthMatch(p.a, p.b, nType-idxType+1)
	}
	return false
}

// cascade fills every element's decl with its winning declarations:
// presentation attributes, then the style sheets by specificity and
// order, then the style attribute, then !important ones.
func cascade(d *dom) {
	var walk func(*node)
	walk = func(n *node) {
		if n.name == "" {
			return
		}
		m := make(map[string]declValue, len(n.attrs))
		set := func(prop, val string, prio, spec, order int) {
			if !validDecl(prop, val) {
				return
			}
			old, ok := m[prop]
			if ok && (old.prio > prio || old.prio == prio && (old.spec > spec || old.spec == spec && old.order > order)) {
				return
			}
			m[prop] = declValue{value: val, prio: prio, spec: spec, order: order}
		}
		for _, a := range n.attrs {
			if isPresentationAttr(a.name, n.name) {
				set(a.name, strings.TrimSpace(a.value), 0, 0, 0)
			}
		}
		type hit struct {
			r *rule
		}
		var hits []hit
		for i := range d.sheet {
			if d.sheet[i].sel.matches(n) {
				hits = append(hits, hit{&d.sheet[i]})
			}
		}
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].r.order < hits[j].r.order })
		for _, h := range hits {
			for k, dc := range h.r.decls {
				prio := 1
				if dc.important {
					prio = 3
				}
				for _, ex := range expandShorthand(dc.prop, dc.value) {
					set(ex.prop, ex.value, prio, h.r.sel.spec, h.r.order*1000+k)
				}
			}
		}
		if st, ok := n.attr("style"); ok {
			for k, dc := range parseDecls(st) {
				prio := 2
				if dc.important {
					prio = 4
				}
				for _, ex := range expandShorthand(dc.prop, dc.value) {
					set(ex.prop, ex.value, prio, 0, k)
				}
			}
		}
		n.decl = m
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(d.root)
}

// expandShorthand splits the few shorthands SVG content uses.
func expandShorthand(prop, val string) []decl {
	switch prop {
	case "marker":
		return []decl{{prop: "marker-start", value: val}, {prop: "marker-mid", value: val}, {prop: "marker-end", value: val}}
	case "font":
		return expandFont(val)
	}
	return []decl{{prop: prop, value: val}}
}
