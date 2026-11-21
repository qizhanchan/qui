package selector

import (
	"strconv"
	"strings"
)

// Serialization follows cssom-1 §6.7.2 "Serializing Selectors", with the
// details Chrome settles where cssom-1 is silent: forgiving-list items that
// were dropped keep their text, relative selectors in :has() keep their
// leading combinator, and '&' (explicit or implicit) serializes as "&"
// (css-nesting-1 §6: nested relative selectors are absolutized).

// sbuf is the serializer's output buffer; resolveNesting writes '&' as
// the :is() of its parent selectors instead of "&".
type sbuf struct {
	strings.Builder
	resolveNesting bool
}

// ResolvedString serializes the list with every '&' replaced by what it
// stands for: :is(<parent selectors>), recursively, or :scope at the top
// level. The engine's matcher reads this form.
func (l *List) ResolvedString() string {
	b := sbuf{resolveNesting: true}
	l.write(&b)
	return b.String()
}

// String serializes the list ("serialize a group of selectors").
func (l *List) String() string {
	var b sbuf
	l.write(&b)
	return b.String()
}

func (l *List) write(b *sbuf) {
	for i, c := range l.Items {
		if i > 0 {
			b.WriteString(", ")
		}
		c.write(b)
	}
}

// String serializes one complex selector ("serialize a selector").
func (c *Complex) String() string {
	var b sbuf
	c.write(&b)
	return b.String()
}

func (c *Complex) write(b *sbuf) {
	if c.Unparsed {
		b.WriteString(c.Raw)
		return
	}
	switch c.Relative {
	case CombChild, CombNextSibling, CombSubsequentSibling, CombColumn:
		b.WriteString(c.Relative.String())
		b.WriteByte(' ')
	}
	for i, cp := range c.Compounds {
		if i > 0 {
			comb := c.Combinators[i-1]
			if comb == CombDescendant {
				b.WriteByte(' ')
			} else {
				b.WriteByte(' ')
				b.WriteString(comb.String())
				b.WriteByte(' ')
			}
		}
		cp.write(b)
	}
}

// String serializes the compound selector.
func (cp *Compound) String() string {
	var b sbuf
	cp.write(&b)
	return b.String()
}

func (cp *Compound) write(b *sbuf) {
	for i, s := range cp.Simples {
		// cssom-1: a universal selector is written only when it is the only
		// simple selector or its namespace must be shown.
		if s.Kind == KindUniversal && len(cp.Simples) > 1 && i == 0 && s.NS.Kind == NSDefault {
			continue
		}
		s.write(b)
	}
}

// String serializes the simple selector ("serialize a simple selector").
func (s *Simple) String() string {
	var b sbuf
	s.write(&b)
	return b.String()
}

func writeNS(b *sbuf, ns Namespace) {
	switch ns.Kind {
	case NSAny:
		b.WriteString("*|")
	case NSNone:
		b.WriteByte('|')
	case NSPrefix:
		b.WriteString(SerializeIdent(ns.Prefix))
		b.WriteByte('|')
	}
}

func (s *Simple) write(b *sbuf) {
	switch s.Kind {
	case KindType:
		writeNS(b, s.NS)
		b.WriteString(SerializeIdent(s.Name))
	case KindUniversal:
		writeNS(b, s.NS)
		b.WriteByte('*')
	case KindID:
		b.WriteByte('#')
		b.WriteString(SerializeIdent(s.Name))
	case KindClass:
		b.WriteByte('.')
		b.WriteString(SerializeIdent(s.Name))
	case KindAttribute:
		b.WriteByte('[')
		if s.NS.Kind != NSNone {
			writeNS(b, s.NS)
		}
		b.WriteString(SerializeIdent(s.Name))
		if s.Op != AttrExists {
			b.WriteString(s.Op.String())
			b.WriteString(SerializeString(s.Value))
			switch s.Case {
			case AttrCaseInsensitive:
				b.WriteString(" i")
			case AttrCaseSensitive:
				b.WriteString(" s")
			}
		}
		b.WriteByte(']')
	case KindNesting:
		if !b.resolveNesting {
			b.WriteByte('&')
			break
		}
		// '&' matches what :is(<parent list>) matches (css-nesting-1 §3);
		// outside a nested rule it is :scope.
		items := s.Parent.Resolved()
		if s.Parent == nil || s.Parent.List == nil {
			b.WriteString(":scope")
			break
		}
		b.WriteString(":is(")
		for i, c := range items {
			if i > 0 {
				b.WriteString(", ")
			}
			c.write(b)
		}
		b.WriteByte(')')
	case KindPseudoClass, KindPseudoElement:
		b.WriteByte(':')
		if s.Kind == KindPseudoElement {
			b.WriteByte(':')
		}
		b.WriteString(s.Name)
		if s.HasArgs {
			b.WriteByte('(')
			s.writeArgs(b)
			b.WriteByte(')')
		}
	}
}

func (s *Simple) writeArgs(b *sbuf) {
	if s.Nth != nil {
		b.WriteString(serializeANB(s.Nth.A, s.Nth.B))
		if s.Args != nil {
			b.WriteString(" of ")
			s.Args.write(b)
		}
		return
	}
	if s.Args != nil {
		s.Args.write(b)
		return
	}
	if len(s.Ints) > 0 {
		for i, v := range s.Ints {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strconv.Itoa(v))
		}
		return
	}
	switch s.Pseudo {
	case PseudoPart:
		for i, id := range s.Idents {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(SerializeIdent(id))
		}
		return
	case PseudoViewTransitionGroup, PseudoViewTransitionGroupChildren, PseudoViewTransitionImagePair,
		PseudoViewTransitionNew, PseudoViewTransitionOld:
		for i, id := range s.Idents {
			switch {
			case i == 0 && id == "*" && len(s.Idents) > 1:
				// "*.cls" serializes as ".cls"
			case i == 0 && id == "*":
				b.WriteByte('*')
			case i == 0:
				b.WriteString(SerializeIdent(id))
			default:
				b.WriteByte('.')
				b.WriteString(SerializeIdent(id))
			}
		}
		return
	case PseudoScrollButton:
		b.WriteString(s.Idents[0]) // a keyword or "*"
		return
	}
	for i, id := range s.Idents {
		if i > 0 {
			b.WriteString(", ")
		}
		if i < len(s.Strings) && s.Strings[i] {
			b.WriteString(SerializeString(id))
		} else {
			b.WriteString(SerializeIdent(id))
		}
	}
}

// SerializeIdent implements cssom-1 "serialize an identifier".
func SerializeIdent(s string) string {
	var b sbuf
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case r == 0:
			b.WriteRune('�')
		case (r >= 1 && r <= 0x1f) || r == 0x7f,
			i == 0 && r >= '0' && r <= '9',
			i == 1 && r >= '0' && r <= '9' && rs[0] == '-':
			b.WriteString(hexEscape(r))
		case i == 0 && r == '-' && len(rs) == 1:
			b.WriteString(`\-`)
		case r >= 0x80 || r == '-' || r == '_' || (r >= '0' && r <= '9') ||
			(r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
			b.WriteRune(r)
		default:
			b.WriteByte('\\')
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SerializeString implements cssom-1 "serialize a string".
func SerializeString(s string) string {
	var b sbuf
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == 0:
			b.WriteRune('�')
		case (r >= 1 && r <= 0x1f) || r == 0x7f:
			b.WriteString(hexEscape(r))
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func hexEscape(r rune) string {
	return `\` + strconv.FormatInt(int64(r), 16) + " "
}
