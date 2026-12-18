package csssyntax

import (
	"strconv"
	"unicode/utf8"
)

// Serialization (css-syntax-3 §9): the only requirement is that output
// re-parses to the same tokens, apart from whitespace runs collapsing. Strings
// and identifiers use the CSSOM escaping rules (cssom-1 §2.1 "serialize an
// identifier" / "serialize a string"); token pairs that would merge get an
// empty comment between them (the §9 table, plus the "<" "!" pair that the
// table misses: "<!" followed by "--" would form a <CDO-token>).

// AppendIdent appends s serialized as a CSS identifier (cssom-1 §2.1
// "serialize an identifier"). One deliberate difference: a non-ASCII code
// point that is not a css-syntax-3 "non-ASCII ident code point" (U+00A0,
// U+2003, …) is backslash-escaped, since CSSOM predates that definition and
// emitting it raw would not re-tokenize as part of the identifier.
func AppendIdent(dst []byte, s string) []byte {
	if s == "-" {
		return append(dst, '\\', '-')
	}
	idx := 0
	for _, r := range s {
		switch {
		case r == 0:
			dst = append(dst, "\uFFFD"...)
		case (r >= 1 && r <= 0x1F) || r == 0x7F,
			idx == 0 && isDigit(r),
			idx == 1 && isDigit(r) && s[0] == '-':
			dst = appendHexEscape(dst, r)
		case isIdentChar(r):
			dst = utf8.AppendRune(dst, r)
		default:
			dst = append(dst, '\\')
			dst = utf8.AppendRune(dst, r)
		}
		idx++
	}
	return dst
}

// appendName appends s escaped so it re-tokenizes as the same ident
// sequence, without the identifier-start checks (for unrestricted hashes).
func appendName(dst []byte, s string) []byte {
	for _, r := range s {
		switch {
		case r == 0:
			dst = append(dst, "\uFFFD"...)
		case (r >= 1 && r <= 0x1F) || r == 0x7F:
			dst = appendHexEscape(dst, r)
		case isIdentChar(r):
			dst = utf8.AppendRune(dst, r)
		default:
			dst = append(dst, '\\')
			dst = utf8.AppendRune(dst, r)
		}
	}
	return dst
}

func appendHexEscape(dst []byte, r rune) []byte {
	dst = append(dst, '\\')
	dst = strconv.AppendInt(dst, int64(r), 16)
	return append(dst, ' ')
}

// AppendString appends s serialized as a CSS string (cssom-1 §2.1).
func AppendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	for _, r := range s {
		switch {
		case r == 0:
			dst = append(dst, "\uFFFD"...)
		case (r >= 1 && r <= 0x1F) || r == 0x7F:
			dst = appendHexEscape(dst, r)
		case r == '"' || r == '\\':
			dst = append(dst, '\\', byte(r))
		default:
			dst = utf8.AppendRune(dst, r)
		}
	}
	return append(dst, '"')
}

// appendURL appends a <url-token> that re-tokenizes to the same value.
func appendURL(dst []byte, s string) []byte {
	dst = append(dst, "url("...)
	for _, r := range s {
		switch {
		case isWS(r) || isNonPrintable(r):
			dst = appendHexEscape(dst, r)
		case r == '"' || r == '\'' || r == '(' || r == ')' || r == '\\':
			dst = append(dst, '\\', byte(r))
		default:
			dst = utf8.AppendRune(dst, r)
		}
	}
	return append(dst, ')')
}

// appendNumber appends a numeric token's number: its source representation
// when known, otherwise a formatting that keeps the type flag and sign.
func appendNumber(dst []byte, t Token) []byte {
	if s := t.NumberText(); s != "" {
		return append(dst, s...)
	}
	if t.Flags&FlagSignPlus != 0 && t.Num >= 0 {
		dst = append(dst, '+')
	}
	if t.IsInteger() && t.Type != Percentage {
		return strconv.AppendFloat(dst, t.Num, 'f', -1, 64)
	}
	n := len(dst)
	dst = strconv.AppendFloat(dst, t.Num, 'g', -1, 64)
	for _, c := range dst[n:] {
		if c == '.' || c == 'e' {
			return dst
		}
	}
	if t.Type == Percentage {
		return dst
	}
	return append(dst, '.', '0')
}

// appendUnit appends a dimension unit; a leading "e"/"E" that would read as
// an exponent ("1e3", "1e-3") is escaped.
func appendUnit(dst []byte, unit string) []byte {
	if len(unit) >= 2 && (unit[0] == 'e' || unit[0] == 'E') &&
		(isDigit(rune(unit[1])) || (unit[1] == '-' && len(unit) >= 3 && isDigit(rune(unit[2])))) {
		dst = appendHexEscape(dst, rune(unit[0]))
		return appendName(dst, unit[1:])
	}
	return AppendIdent(dst, unit)
}

// AppendToken appends one token's serialization (without separating
// comments; see Serializer for sequences).
func AppendToken(dst []byte, t Token) []byte {
	switch t.Type {
	case Ident:
		return AppendIdent(dst, t.Value)
	case Function:
		return append(AppendIdent(dst, t.Value), '(')
	case AtKeyword:
		return AppendIdent(append(dst, '@'), t.Value)
	case Hash:
		if t.IsID() {
			return AppendIdent(append(dst, '#'), t.Value)
		}
		return appendName(append(dst, '#'), t.Value)
	case String:
		return AppendString(dst, t.Value)
	case BadString:
		// A bad string is "an unclosed quote then a newline"; the newline
		// re-tokenizes as whitespace, which the following whitespace token
		// (the tokenizer always emits one) merges with.
		return append(dst, '"', '\n')
	case URL:
		return appendURL(dst, t.Value)
	case BadURL:
		return append(dst, "url(()"...)
	case Delim:
		if t.Delim == '\\' {
			return append(dst, '\\', '\n')
		}
		return utf8.AppendRune(dst, t.Delim)
	case Number:
		return appendNumber(dst, t)
	case Percentage:
		return append(appendNumber(dst, t), '%')
	case Dimension:
		return appendUnit(appendNumber(dst, t), t.Unit())
	case UnicodeRange:
		lo, hi := t.Range()
		dst = append(dst, 'U', '+')
		dst = strconv.AppendInt(dst, int64(lo), 16)
		if hi != lo {
			dst = append(dst, '-')
			dst = strconv.AppendInt(dst, int64(hi), 16)
		}
		return dst
	case Whitespace:
		return append(dst, ' ')
	case CDO:
		return append(dst, "<!--"...)
	case CDC:
		return append(dst, "-->"...)
	case Colon:
		return append(dst, ':')
	case Semicolon:
		return append(dst, ';')
	case Comma:
		return append(dst, ',')
	case LeftBracket:
		return append(dst, '[')
	case RightBracket:
		return append(dst, ']')
	case LeftParen:
		return append(dst, '(')
	case RightParen:
		return append(dst, ')')
	case LeftBrace:
		return append(dst, '{')
	case RightBrace:
		return append(dst, '}')
	}
	return dst
}

// pairClass buckets tokens for the §9 comment-insertion table.
type pairClass uint8

const (
	pcOther pairClass = iota
	pcIdent
	pcFunction
	pcURL // url and bad-url
	pcAtKeyword
	pcHash
	pcNumber
	pcPercentage
	pcDimension
	pcCDC
	pcParen   // "(" token
	pcHashD   // delim "#"
	pcMinus   // delim "-"
	pcAt      // delim "@"
	pcDot     // delim "."
	pcPlus    // delim "+"
	pcSlash   // delim "/"
	pcStar    // delim "*"
	pcPercent // delim "%"
	pcLess    // delim "<"
	pcBang    // delim "!"
)

func classify(t Token) pairClass {
	switch t.Type {
	case Ident:
		return pcIdent
	case Function:
		return pcFunction
	case URL, BadURL:
		return pcURL
	case AtKeyword:
		return pcAtKeyword
	case Hash:
		return pcHash
	case Number:
		return pcNumber
	case Percentage:
		return pcPercentage
	case Dimension:
		return pcDimension
	case CDC:
		return pcCDC
	case LeftParen:
		return pcParen
	case Delim:
		switch t.Delim {
		case '#':
			return pcHashD
		case '-':
			return pcMinus
		case '@':
			return pcAt
		case '.':
			return pcDot
		case '+':
			return pcPlus
		case '/':
			return pcSlash
		case '*':
			return pcStar
		case '%':
			return pcPercent
		case '<':
			return pcLess
		case '!':
			return pcBang
		}
	}
	return pcOther
}

// needsComment reports whether a and b, serialized back to back, would
// re-tokenize differently (css-syntax-3 §9 table).
func needsComment(a, b pairClass) bool {
	identish := b == pcIdent || b == pcFunction || b == pcURL || b == pcMinus ||
		b == pcNumber || b == pcPercentage || b == pcDimension || b == pcCDC
	switch a {
	case pcIdent:
		return identish || b == pcParen
	case pcAtKeyword, pcHash, pcDimension, pcHashD, pcMinus:
		return identish
	case pcNumber:
		return identish && b != pcMinus || b == pcPercent
	case pcAt:
		return b == pcIdent || b == pcFunction || b == pcURL || b == pcMinus || b == pcCDC
	case pcDot, pcPlus:
		return b == pcNumber || b == pcPercentage || b == pcDimension
	case pcSlash:
		return b == pcStar
	case pcLess:
		return b == pcBang
	}
	return false
}

// Serializer appends tokens and component values, inserting "/**/" between
// pairs that would otherwise merge. The zero value is ready to use.
type Serializer struct {
	Buf  []byte
	prev pairClass
}

// Token appends one token.
func (s *Serializer) Token(t Token) {
	c := classify(t)
	if needsComment(s.prev, c) {
		s.Buf = append(s.Buf, "/**/"...)
	}
	s.Buf = AppendToken(s.Buf, t)
	s.prev = c
	if t.Type == Function {
		s.prev = pcOther // "name(" ends in "("
	}
}

// ComponentValues appends a list of component values; functions and blocks
// are closed even when the source left them unclosed.
func (s *Serializer) ComponentValues(vs []ComponentValue) {
	for i := range vs {
		s.ComponentValue(&vs[i])
	}
}

// ComponentValue appends one component value.
func (s *Serializer) ComponentValue(v *ComponentValue) {
	if !isOpener(v.Type) {
		s.Token(v.Token)
		return
	}
	s.Token(v.Token)
	s.ComponentValues(v.Children)
	s.Token(Token{Type: mirror(v.Type)})
}

// SerializeTokens returns ts serialized so that it re-tokenizes to ts
// (modulo whitespace runs).
func SerializeTokens(ts []Token) string {
	var s Serializer
	for _, t := range ts {
		s.Token(t)
	}
	return string(s.Buf)
}

// SerializeComponentValues returns vs serialized.
func SerializeComponentValues(vs []ComponentValue) string {
	var s Serializer
	s.ComponentValues(vs)
	return string(s.Buf)
}
