package cssprops

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// NodeKind classifies a value-definition AST node (css-values-4 §2).
type NodeKind uint8

const (
	NodeKeyword  NodeKind = iota + 1 // an identifier matched literally (ASCII case-insensitive)
	NodeLiteral                      // a literal character: ',', '/', ':', ';', or a quoted one
	NodeType                         // <type>, <type [min,max]>, <'property'>
	NodeFunction                     // name( ... ); Children[0] is the argument grammar (may be nil)
	NodeBlock                        // '[' ... ']' or '(' ... ')' block literal; Children[0] is the content grammar
	NodeSeq                          // juxtaposition
	NodeAllOf                        // &&
	NodeAnyOf                        // ||
	NodeOneOf                        // |
)

// Node is one term of a parsed value definition. Min/Max/Comma/NonEmpty
// describe the multiplier applied to the term (css-values-4 §2.4); a term
// without a multiplier has Min = Max = 1.
type Node struct {
	Kind     NodeKind
	Name     string // keyword, literal, type or function name (types without brackets)
	Property bool   // <'name'> references a property's grammar
	Children []*Node

	Min, Max int  // Max < 0 means unbounded
	Comma    bool // '#': repetitions are comma-separated
	NonEmpty bool // '!': the group must match at least one value

	HasRange           bool
	RangeMin, RangeMax float64
}

func (n *Node) multiplied() bool {
	return n.Min != 1 || n.Max != 1 || n.Comma || n.NonEmpty
}

// String renders the node back in value-definition syntax.
func (n *Node) String() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

func (n *Node) write(b *strings.Builder) {
	group := func(sep string) {
		b.WriteString("[ ")
		for i, c := range n.Children {
			if i > 0 {
				b.WriteString(sep)
			}
			c.write(b)
		}
		b.WriteString(" ]")
	}
	switch n.Kind {
	case NodeKeyword:
		b.WriteString(n.Name)
	case NodeLiteral:
		if n.Name == "," || n.Name == "/" {
			b.WriteString(n.Name)
		} else {
			b.WriteString("'" + n.Name + "'")
		}
	case NodeType:
		b.WriteString("<")
		if n.Property {
			b.WriteString("'" + n.Name + "'")
		} else {
			b.WriteString(n.Name)
		}
		if n.HasRange {
			fmt.Fprintf(b, " [%s,%s]", fmtBound(n.RangeMin), fmtBound(n.RangeMax))
		}
		b.WriteString(">")
	case NodeFunction:
		b.WriteString(n.Name + "(")
		if len(n.Children) > 0 && n.Children[0] != nil {
			b.WriteString(" ")
			n.Children[0].write(b)
			b.WriteString(" ")
		}
		b.WriteString(")")
	case NodeBlock:
		open := n.Name
		close := map[string]string{"[": "]", "(": ")", "{": "}"}[open]
		b.WriteString("'" + open + "' ")
		if len(n.Children) > 0 && n.Children[0] != nil {
			n.Children[0].write(b)
		}
		b.WriteString(" '" + close + "'")
	case NodeSeq:
		group(" ")
	case NodeAllOf:
		group(" && ")
	case NodeAnyOf:
		group(" || ")
	case NodeOneOf:
		group(" | ")
	}
	switch {
	case n.Comma:
		b.WriteString("#")
		if n.Min != 1 || n.Max != -1 {
			writeRange(b, n.Min, n.Max)
		}
	case n.Min == 0 && n.Max == 1:
		b.WriteString("?")
	case n.Min == 0 && n.Max < 0:
		b.WriteString("*")
	case n.Min == 1 && n.Max < 0:
		b.WriteString("+")
	case n.Min != 1 || n.Max != 1:
		writeRange(b, n.Min, n.Max)
	}
	if n.NonEmpty {
		b.WriteString("!")
	}
}

func writeRange(b *strings.Builder, lo, hi int) {
	switch {
	case lo == hi:
		fmt.Fprintf(b, "{%d}", lo)
	case hi < 0:
		fmt.Fprintf(b, "{%d,}", lo)
	default:
		fmt.Fprintf(b, "{%d,%d}", lo, hi)
	}
}

func fmtBound(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "∞"
	case math.IsInf(f, -1):
		return "-∞"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// ParseGrammar parses a value definition (css-values-4 §2).
func ParseGrammar(src string) (*Node, error) {
	p := &gparser{src: src}
	if err := p.lex(); err != nil {
		return nil, err
	}
	n, err := p.oneOf()
	if err != nil {
		return nil, err
	}
	if p.i < len(p.toks) {
		return nil, fmt.Errorf("unexpected %q", p.toks[p.i].text)
	}
	if n == nil {
		return nil, fmt.Errorf("empty grammar")
	}
	return n, nil
}

type gtokKind uint8

const (
	gKeyword gtokKind = iota + 1
	gLiteral
	gType
	gFunc // name(
	gOpen // [
	gClose
	gCloseParen
	gBar
	gBarBar
	gAndAnd
	gMult // *, +, ?, #, !, {A,B}
)

type gtok struct {
	kind gtokKind
	text string
	// type details
	prop     bool
	hasRange bool
	lo, hi   float64
	// multiplier details
	min, max int
	comma    bool
	nonEmpty bool
}

type gparser struct {
	src  string
	toks []gtok
	i    int
}

func (p *gparser) lex() error {
	s := p.src
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case c == '[':
			p.toks = append(p.toks, gtok{kind: gOpen, text: "["})
			i++
		case c == ']':
			p.toks = append(p.toks, gtok{kind: gClose, text: "]"})
			i++
		case c == ')':
			p.toks = append(p.toks, gtok{kind: gCloseParen, text: ")"})
			i++
		case c == '|':
			if strings.HasPrefix(s[i:], "||") {
				p.toks = append(p.toks, gtok{kind: gBarBar, text: "||"})
				i += 2
			} else {
				p.toks = append(p.toks, gtok{kind: gBar, text: "|"})
				i++
			}
		case c == '&':
			if !strings.HasPrefix(s[i:], "&&") {
				return fmt.Errorf("stray '&' at %d", i)
			}
			p.toks = append(p.toks, gtok{kind: gAndAnd, text: "&&"})
			i += 2
		case c == '*' || c == '+' || c == '?' || c == '!':
			t := gtok{kind: gMult, text: string(c), min: 1, max: 1}
			switch c {
			case '*':
				t.min, t.max = 0, -1
			case '+':
				t.min, t.max = 1, -1
			case '?':
				t.min, t.max = 0, 1
			case '!':
				t.nonEmpty = true
			}
			p.toks = append(p.toks, t)
			i++
		case c == '#':
			t := gtok{kind: gMult, text: "#", min: 1, max: -1, comma: true}
			i++
			if i < len(s) && s[i] == '{' {
				lo, hi, n, err := parseBraces(s[i:])
				if err != nil {
					return err
				}
				t.min, t.max = lo, hi
				i += n
			}
			p.toks = append(p.toks, t)
		case c == '{' && !bracesMultiplier(s[i+1:]):
			// A literal curly block ("{ <declaration-list> }") in at-rule
			// productions.
			p.toks = append(p.toks, gtok{kind: gLiteral, text: "{"})
			i++
		case c == '}':
			p.toks = append(p.toks, gtok{kind: gLiteral, text: "}"})
			i++
		case c == '{':
			lo, hi, n, err := parseBraces(s[i:])
			if err != nil {
				return err
			}
			p.toks = append(p.toks, gtok{kind: gMult, text: s[i : i+n], min: lo, max: hi})
			i += n
		case c == '<':
			end := strings.IndexByte(s[i:], '>')
			if end < 0 {
				return fmt.Errorf("unterminated type at %d", i)
			}
			t, err := parseTypeRef(s[i+1 : i+end])
			if err != nil {
				return err
			}
			p.toks = append(p.toks, t)
			i += end + 1
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return fmt.Errorf("unterminated quote at %d", i)
			}
			p.toks = append(p.toks, gtok{kind: gLiteral, text: s[i+1 : i+1+end]})
			i += end + 2
		case c == ',' || c == '/' || c == ':' || c == ';' || c == '=' || c == '%':
			p.toks = append(p.toks, gtok{kind: gLiteral, text: string(c)})
			i++
		case isGrammarName(rune(c)) || c >= 0x80:
			j := i
			for j < len(s) && (isGrammarName(rune(s[j])) || s[j] >= 0x80) {
				j++
			}
			word := s[i:j]
			if j < len(s) && s[j] == '(' {
				p.toks = append(p.toks, gtok{kind: gFunc, text: word})
				j++
			} else {
				p.toks = append(p.toks, gtok{kind: gKeyword, text: word})
			}
			i = j
		case c == '(':
			// A bare parenthesis is a literal block "( ... )" in some
			// grammars (media-query style); treat it as an anonymous
			// function whose name is empty.
			p.toks = append(p.toks, gtok{kind: gFunc, text: ""})
			i++
		default:
			return fmt.Errorf("unexpected %q at %d", c, i)
		}
	}
	return nil
}

// bracesMultiplier reports whether the text after '{' is a {A,B}
// multiplier rather than a literal block.
func bracesMultiplier(s string) bool {
	s = strings.TrimLeft(s, " ")
	return s != "" && s[0] >= '0' && s[0] <= '9'
}

func isGrammarName(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '@' || r == '.' || r == '\\'
}

func parseBraces(s string) (lo, hi, n int, err error) {
	end := strings.IndexByte(s, '}')
	if end < 0 {
		return 0, 0, 0, fmt.Errorf("unterminated {")
	}
	body := strings.TrimSpace(s[1:end])
	a, b, hasComma := strings.Cut(body, ",")
	lo, err = strconv.Atoi(strings.TrimSpace(a))
	if err != nil {
		return 0, 0, 0, fmt.Errorf("bad multiplier {%s}", body)
	}
	hi = lo
	if hasComma {
		b = strings.TrimSpace(b)
		if b == "" || b == "∞" {
			hi = -1
		} else if hi, err = strconv.Atoi(b); err != nil {
			return 0, 0, 0, fmt.Errorf("bad multiplier {%s}", body)
		}
	}
	return lo, hi, end + 1, nil
}

// parseTypeRef parses the inside of <...>: a type name with an optional
// [min,max] range, or a quoted property name.
func parseTypeRef(s string) (gtok, error) {
	s = strings.TrimSpace(s)
	t := gtok{kind: gType}
	if strings.HasPrefix(s, "'") {
		end := strings.LastIndexByte(s, '\'')
		if end <= 0 {
			return t, fmt.Errorf("bad property reference <%s>", s)
		}
		t.prop = true
		t.text = s[1:end]
		return t, nil
	}
	name, rest, _ := strings.Cut(s, " ")
	t.text = name
	rest = strings.TrimSpace(rest)
	if rest != "" && strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
		a, b, ok := strings.Cut(rest[1:len(rest)-1], ",")
		if ok {
			lo, err1 := parseBound(a)
			hi, err2 := parseBound(b)
			if err1 == nil && err2 == nil {
				t.hasRange, t.lo, t.hi = true, lo, hi
			}
		}
	}
	return t, nil
}

func parseBound(s string) (float64, error) {
	s = strings.TrimSpace(s)
	switch s {
	case "∞", "+∞", "inf":
		return math.Inf(1), nil
	case "-∞", "−∞":
		return math.Inf(-1), nil
	}
	// Strip a unit (e.g. 0deg, 1px): only the number matters for literal
	// range checks of zero bounds.
	j := 0
	for j < len(s) && (s[j] == '-' || s[j] == '+' || s[j] == '.' || s[j] >= '0' && s[j] <= '9') {
		j++
	}
	return strconv.ParseFloat(s[:j], 64)
}

func (p *gparser) peek() *gtok {
	if p.i < len(p.toks) {
		return &p.toks[p.i]
	}
	return nil
}

func (p *gparser) oneOf() (*Node, error) {
	return p.binary(gBar, NodeOneOf, p.anyOf)
}

func (p *gparser) anyOf() (*Node, error) {
	return p.binary(gBarBar, NodeAnyOf, p.allOf)
}

func (p *gparser) allOf() (*Node, error) {
	return p.binary(gAndAnd, NodeAllOf, p.seq)
}

func (p *gparser) binary(op gtokKind, kind NodeKind, next func() (*Node, error)) (*Node, error) {
	first, err := next()
	if err != nil {
		return nil, err
	}
	items := []*Node{first}
	for t := p.peek(); t != nil && t.kind == op; t = p.peek() {
		p.i++
		n, err := next()
		if err != nil {
			return nil, err
		}
		if n == nil {
			return nil, fmt.Errorf("missing operand after %s", t.text)
		}
		items = append(items, n)
	}
	if len(items) == 1 {
		return first, nil
	}
	for _, it := range items {
		if it == nil {
			return nil, fmt.Errorf("missing operand")
		}
	}
	return &Node{Kind: kind, Children: items, Min: 1, Max: 1}, nil
}

func (p *gparser) seq() (*Node, error) {
	var items []*Node
	for {
		t := p.peek()
		if t == nil {
			break
		}
		if t.kind == gBar || t.kind == gBarBar || t.kind == gAndAnd || t.kind == gClose || t.kind == gCloseParen {
			break
		}
		n, err := p.term()
		if err != nil {
			return nil, err
		}
		items = append(items, n)
	}
	switch len(items) {
	case 0:
		return nil, nil
	case 1:
		return items[0], nil
	}
	return &Node{Kind: NodeSeq, Children: items, Min: 1, Max: 1}, nil
}

func (p *gparser) term() (*Node, error) {
	t := p.peek()
	p.i++
	var n *Node
	switch t.kind {
	case gKeyword:
		n = &Node{Kind: NodeKeyword, Name: t.text}
	case gLiteral:
		n = &Node{Kind: NodeLiteral, Name: t.text}
		if t.text == "[" || t.text == "(" || t.text == "{" {
			// '[' ... ']' : a literal simple block (grid line names).
			close := map[string]string{"[": "]", "(": ")", "{": "}"}[t.text]
			start := p.i
			depth := 0
			for p.i < len(p.toks) {
				x := p.toks[p.i]
				if x.kind == gLiteral && x.text == t.text {
					depth++
				}
				if x.kind == gLiteral && x.text == close {
					if depth == 0 {
						break
					}
					depth--
				}
				p.i++
			}
			if p.i >= len(p.toks) {
				return nil, fmt.Errorf("unterminated '%s' block", t.text)
			}
			sub := &gparser{src: p.src, toks: p.toks[start:p.i]}
			p.i++
			inner, err := sub.oneOf()
			if err != nil {
				return nil, err
			}
			if sub.i < len(sub.toks) {
				return nil, fmt.Errorf("unexpected %q in block", sub.toks[sub.i].text)
			}
			n = &Node{Kind: NodeBlock, Name: t.text, Children: []*Node{inner}}
		}
	case gType:
		n = &Node{Kind: NodeType, Name: t.text, Property: t.prop, HasRange: t.hasRange, RangeMin: t.lo, RangeMax: t.hi}
	case gFunc:
		inner, err := p.oneOf()
		if err != nil {
			return nil, err
		}
		if c := p.peek(); c == nil || c.kind != gCloseParen {
			return nil, fmt.Errorf("unterminated function %s(", t.text)
		}
		p.i++
		n = &Node{Kind: NodeFunction, Name: t.text, Children: []*Node{inner}}
		if t.text == "" {
			n.Kind = NodeBlock
			n.Name = "("
		}
	case gOpen:
		inner, err := p.oneOf()
		if err != nil {
			return nil, err
		}
		if c := p.peek(); c == nil || c.kind != gClose {
			return nil, fmt.Errorf("unterminated [")
		}
		p.i++
		if inner == nil {
			return nil, fmt.Errorf("empty [ ]")
		}
		if inner.multiplied() {
			inner = &Node{Kind: NodeSeq, Children: []*Node{inner}}
		}
		n = inner
	default:
		return nil, fmt.Errorf("unexpected %q", t.text)
	}
	n.Min, n.Max = 1, 1
	if t.kind == gOpen {
		// A bracketed group keeps its operator kind; reset its multiplier.
		n.Min, n.Max = 1, 1
	}
	for m := p.peek(); m != nil && m.kind == gMult; m = p.peek() {
		p.i++
		if m.nonEmpty {
			n.NonEmpty = true
			continue
		}
		if n.multiplied() {
			n = &Node{Kind: NodeSeq, Children: []*Node{n}}
		}
		n.Min, n.Max, n.Comma = m.min, m.max, m.comma
	}
	return n, nil
}
