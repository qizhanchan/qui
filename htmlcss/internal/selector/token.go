package selector

// The parser consumes css-syntax-3 component values (§5 "Parsing"): preserved
// tokens, functions and simple blocks. It does not tokenize. Any tokenizer can
// feed it by implementing ComponentValue; minitok (a sibling package used by
// the tests) is a minimal adapter that is meant to be replaced by the engine's
// css-syntax tokenizer.

// TokenType is the css-syntax-3 §4 token type of a component value. A function
// is TokenFunction; a simple block is the type of its opening token
// (TokenOpenSquare, TokenOpenParen or TokenOpenCurly).
type TokenType uint8

const (
	TokenIdent TokenType = iota
	TokenFunction
	TokenAtKeyword
	TokenHash
	TokenString
	TokenBadString
	TokenURL
	TokenBadURL
	TokenDelim
	TokenNumber
	TokenPercentage
	TokenDimension
	TokenWhitespace
	TokenCDO
	TokenCDC
	TokenColon
	TokenSemicolon
	TokenComma
	TokenOpenSquare
	TokenCloseSquare
	TokenOpenParen
	TokenCloseParen
	TokenOpenCurly
	TokenCloseCurly
)

// ComponentValue is one css-syntax-3 component value.
//
// Value returns the token's value: the (unescaped) name of an ident, function,
// at-keyword or hash; the contents of a string or url; the code point of a
// delim; the unit of a dimension. Numeric reports a number, percentage or
// dimension: its value, whether its type flag is "integer", and whether its
// representation started with a sign character ('+' or '-'), which the An+B
// microsyntax needs (css-syntax-3 §6.2 <signed-integer>/<signless-integer>).
// IsIDHash reports a hash token whose type flag is "id". Children returns the
// contents of a function or simple block (nil otherwise); a block that is
// closed by EOF simply has no closing token. Span returns the byte range of
// the whole component value (for a function or block: through its closing
// token) in the source string handed to Parse, which the parser uses to keep
// the original text of forgiving-list items it drops.
type ComponentValue interface {
	Type() TokenType
	Value() string
	Numeric() (value float64, integer bool, signed bool)
	IsIDHash() bool
	Children() []ComponentValue
	Span() (start, end int)
}

// isBlock reports whether t opens a simple block or a function.
func isBlock(t TokenType) bool {
	return t == TokenFunction || t == TokenOpenSquare || t == TokenOpenParen || t == TokenOpenCurly
}

// stream walks a component value list. Children of blocks are walked with a
// fresh stream, so "at end" always means "at the end of the enclosing block".
type stream struct {
	v []ComponentValue
	i int
}

func (s *stream) atEnd() bool { return s.i >= len(s.v) }

func (s *stream) peek() ComponentValue {
	if s.i >= len(s.v) {
		return nil
	}
	return s.v[s.i]
}

func (s *stream) peekAt(off int) ComponentValue {
	if s.i+off >= len(s.v) {
		return nil
	}
	return s.v[s.i+off]
}

func (s *stream) next() ComponentValue {
	c := s.peek()
	if c != nil {
		s.i++
	}
	return c
}

// skipWS consumes whitespace and reports whether any was consumed.
func (s *stream) skipWS() bool {
	n := s.i
	for s.i < len(s.v) && s.v[s.i].Type() == TokenWhitespace {
		s.i++
	}
	return s.i > n
}

func isType(c ComponentValue, t TokenType) bool { return c != nil && c.Type() == t }

func isDelim(c ComponentValue, d byte) bool {
	if c == nil || c.Type() != TokenDelim {
		return false
	}
	v := c.Value()
	return len(v) == 1 && v[0] == d
}
