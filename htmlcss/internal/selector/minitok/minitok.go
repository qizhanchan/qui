// Package minitok is a minimal css-syntax-3 tokenizer that produces the
// component values package selector consumes. It exists so the selector
// parser can be tested on its own; the engine's css-syntax tokenizer replaces
// it by implementing selector.ComponentValue itself. It follows css-syntax-3
// §4 "Tokenization" and §5.4.8 "Consume a component value" closely enough
// for selectors (no source-map or error reporting).
package minitok

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/qizhanchan/qui/htmlcss/internal/selector"
)

// Value is a component value; it implements selector.ComponentValue.
type Value struct {
	T          selector.TokenType
	V          string
	Num        float64
	Int        bool
	Signed     bool
	ID         bool
	Kids       []selector.ComponentValue
	Start, End int
}

func (v *Value) Type() selector.TokenType            { return v.T }
func (v *Value) Value() string                       { return v.V }
func (v *Value) Numeric() (float64, bool, bool)      { return v.Num, v.Int, v.Signed }
func (v *Value) IsIDHash() bool                      { return v.ID }
func (v *Value) Children() []selector.ComponentValue { return v.Kids }
func (v *Value) Span() (int, int)                    { return v.Start, v.End }

// Parse tokenizes src and parses it as a selector list.
func Parse(src string, opt selector.Options) (*selector.List, error) {
	return selector.Parse(src, ComponentValues(src), opt)
}

// ComponentValues tokenizes src and groups the tokens into component values
// (css-syntax-3 §5.4.8): functions and {}, [], () blocks get children; a
// block left open at EOF ends there; unmatched closing tokens stay as
// preserved tokens.
func ComponentValues(src string) []selector.ComponentValue {
	toks := Tokenize(src)
	i := 0
	var group func(closer selector.TokenType) ([]selector.ComponentValue, int, bool)
	group = func(closer selector.TokenType) ([]selector.ComponentValue, int, bool) {
		var out []selector.ComponentValue
		for i < len(toks) {
			t := toks[i]
			i++
			if closer != 0xff && t.T == closer {
				return out, t.End, true
			}
			var want selector.TokenType = 0xff
			switch t.T {
			case selector.TokenFunction, selector.TokenOpenParen:
				want = selector.TokenCloseParen
			case selector.TokenOpenSquare:
				want = selector.TokenCloseSquare
			case selector.TokenOpenCurly:
				want = selector.TokenCloseCurly
			}
			if want != 0xff {
				kids, end, closed := group(want)
				t.Kids = kids
				if closed {
					t.End = end
				} else if len(kids) > 0 {
					_, t.End = kids[len(kids)-1].Span()
				}
			}
			out = append(out, t)
		}
		return out, len(src), false
	}
	vals, _, _ := group(0xff)
	return vals
}

// Tokenize returns the css-syntax-3 tokens of src, without comments.
func Tokenize(src string) []*Value {
	t := &tokenizer{s: src}
	var out []*Value
	for {
		v := t.next()
		if v == nil {
			return out
		}
		out = append(out, v)
	}
}

type tokenizer struct {
	s   string
	pos int
}

func (t *tokenizer) peekRune(off int) rune {
	p := t.pos
	for k := 0; k < off; k++ {
		if p >= len(t.s) {
			return -1
		}
		_, n := utf8.DecodeRuneInString(t.s[p:])
		p += n
	}
	if p >= len(t.s) {
		return -1
	}
	r, _ := utf8.DecodeRuneInString(t.s[p:])
	if r == 0 {
		return 0xFFFD
	}
	return r
}

func (t *tokenizer) advance() rune {
	if t.pos >= len(t.s) {
		return -1
	}
	r, n := utf8.DecodeRuneInString(t.s[t.pos:])
	t.pos += n
	if r == '\r' && t.pos < len(t.s) && t.s[t.pos] == '\n' {
		t.pos++
		return '\n'
	}
	if r == '\r' || r == '\f' {
		return '\n'
	}
	if r == 0 {
		return 0xFFFD
	}
	return r
}

func isWS(r rune) bool    { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }
func isDigit(r rune) bool { return r >= '0' && r <= '9' }
func isHex(r rune) bool   { return isDigit(r) || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') }
func isNameStart(r rune) bool {
	return r >= 0x80 || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}
func isName(r rune) bool { return isNameStart(r) || isDigit(r) || r == '-' }

func validEscape(a, b rune) bool { return a == '\\' && b != '\n' && b != '\r' && b != '\f' }

func startsIdent(a, b, c rune) bool {
	switch {
	case a == '-':
		return isNameStart(b) || b == '-' || validEscape(b, c)
	case isNameStart(a):
		return true
	case a == '\\':
		return validEscape(a, b)
	}
	return false
}

func startsNumber(a, b, c rune) bool {
	switch {
	case a == '+' || a == '-':
		return isDigit(b) || (b == '.' && isDigit(c))
	case a == '.':
		return isDigit(b)
	}
	return isDigit(a)
}

func (t *tokenizer) tok(typ selector.TokenType, start int, v string) *Value {
	return &Value{T: typ, V: v, Start: start, End: t.pos}
}

func (t *tokenizer) next() *Value {
	// Comments (§4.3.2).
	for strings.HasPrefix(t.s[t.pos:], "/*") {
		end := strings.Index(t.s[t.pos+2:], "*/")
		if end < 0 {
			t.pos = len(t.s)
		} else {
			t.pos += end + 4
		}
	}
	start := t.pos
	r := t.advance()
	switch {
	case r == -1:
		return nil
	case isWS(r):
		for isWS(t.peekRune(0)) {
			t.advance()
		}
		return t.tok(selector.TokenWhitespace, start, " ")
	case r == '"' || r == '\'':
		return t.string(r, start)
	case r == '#':
		if isName(t.peekRune(0)) || validEscape(t.peekRune(0), t.peekRune(1)) {
			id := startsIdent(t.peekRune(0), t.peekRune(1), t.peekRune(2))
			v := t.tok(selector.TokenHash, start, "")
			v.V = t.name()
			v.ID = id
			v.End = t.pos
			return v
		}
		return t.tok(selector.TokenDelim, start, "#")
	case r == '(':
		return t.tok(selector.TokenOpenParen, start, "(")
	case r == ')':
		return t.tok(selector.TokenCloseParen, start, ")")
	case r == '[':
		return t.tok(selector.TokenOpenSquare, start, "[")
	case r == ']':
		return t.tok(selector.TokenCloseSquare, start, "]")
	case r == '{':
		return t.tok(selector.TokenOpenCurly, start, "{")
	case r == '}':
		return t.tok(selector.TokenCloseCurly, start, "}")
	case r == ',':
		return t.tok(selector.TokenComma, start, ",")
	case r == ':':
		return t.tok(selector.TokenColon, start, ":")
	case r == ';':
		return t.tok(selector.TokenSemicolon, start, ";")
	case r == '+' || r == '.':
		if startsNumber(r, t.peekRune(0), t.peekRune(1)) {
			t.pos = start
			return t.numeric()
		}
		return t.tok(selector.TokenDelim, start, string(r))
	case r == '-':
		if startsNumber(r, t.peekRune(0), t.peekRune(1)) {
			t.pos = start
			return t.numeric()
		}
		if t.peekRune(0) == '-' && t.peekRune(1) == '>' {
			t.advance()
			t.advance()
			return t.tok(selector.TokenCDC, start, "-->")
		}
		if startsIdent(r, t.peekRune(0), t.peekRune(1)) {
			t.pos = start
			return t.identLike()
		}
		return t.tok(selector.TokenDelim, start, "-")
	case r == '<':
		if strings.HasPrefix(t.s[t.pos:], "!--") {
			t.pos += 3
			return t.tok(selector.TokenCDO, start, "<!--")
		}
		return t.tok(selector.TokenDelim, start, "<")
	case r == '@':
		if startsIdent(t.peekRune(0), t.peekRune(1), t.peekRune(2)) {
			v := t.tok(selector.TokenAtKeyword, start, "")
			v.V = t.name()
			v.End = t.pos
			return v
		}
		return t.tok(selector.TokenDelim, start, "@")
	case r == '\\':
		if validEscape(r, t.peekRune(0)) {
			t.pos = start
			return t.identLike()
		}
		return t.tok(selector.TokenDelim, start, "\\")
	case isDigit(r):
		t.pos = start
		return t.numeric()
	case isNameStart(r):
		t.pos = start
		return t.identLike()
	}
	return t.tok(selector.TokenDelim, start, string(r))
}

// escape consumes an escaped code point; the '\' is already consumed (§4.3.7).
func (t *tokenizer) escape() rune {
	r := t.advance()
	if r == -1 {
		return 0xFFFD
	}
	if !isHex(r) {
		return r
	}
	hex := string(r)
	for len(hex) < 6 && isHex(t.peekRune(0)) {
		hex += string(t.advance())
	}
	if isWS(t.peekRune(0)) {
		t.advance()
	}
	n, _ := strconv.ParseUint(hex, 16, 32)
	if n == 0 || (n >= 0xD800 && n <= 0xDFFF) || n > 0x10FFFF {
		return 0xFFFD
	}
	return rune(n)
}

// name consumes an ident sequence (§4.3.11).
func (t *tokenizer) name() string {
	var b strings.Builder
	for {
		r := t.peekRune(0)
		switch {
		case isName(r):
			b.WriteRune(t.advance())
		case validEscape(r, t.peekRune(1)):
			t.advance()
			b.WriteRune(t.escape())
		default:
			return b.String()
		}
	}
}

func (t *tokenizer) identLike() *Value {
	start := t.pos
	n := t.name()
	if strings.EqualFold(n, "url") && t.peekRune(0) == '(' {
		t.advance()
		for isWS(t.peekRune(0)) && isWS(t.peekRune(1)) {
			t.advance()
		}
		q := t.peekRune(0)
		if q == '"' || q == '\'' || (isWS(q) && (t.peekRune(1) == '"' || t.peekRune(1) == '\'')) {
			v := t.tok(selector.TokenFunction, start, n)
			return v
		}
		return t.url(start)
	}
	if t.peekRune(0) == '(' {
		t.advance()
		return t.tok(selector.TokenFunction, start, n)
	}
	return t.tok(selector.TokenIdent, start, n)
}

func (t *tokenizer) url(start int) *Value {
	var b strings.Builder
	for isWS(t.peekRune(0)) {
		t.advance()
	}
	for {
		r := t.advance()
		switch {
		case r == ')' || r == -1:
			return t.tok(selector.TokenURL, start, b.String())
		case isWS(r):
			for isWS(t.peekRune(0)) {
				t.advance()
			}
			if t.peekRune(0) == ')' || t.peekRune(0) == -1 {
				t.advance()
				return t.tok(selector.TokenURL, start, b.String())
			}
			return t.badURL(start)
		case r == '"' || r == '\'' || r == '(' || (r >= 0 && r <= 8) || r == 0xb || (r >= 0xe && r <= 0x1f) || r == 0x7f:
			return t.badURL(start)
		case r == '\\':
			if validEscape(r, t.peekRune(0)) {
				b.WriteRune(t.escape())
			} else {
				return t.badURL(start)
			}
		default:
			b.WriteRune(r)
		}
	}
}

func (t *tokenizer) badURL(start int) *Value {
	for {
		r := t.advance()
		if r == ')' || r == -1 {
			return t.tok(selector.TokenBadURL, start, "")
		}
		if validEscape(r, t.peekRune(0)) {
			t.escape()
		}
	}
}

func (t *tokenizer) string(quote rune, start int) *Value {
	var b strings.Builder
	for {
		at := t.pos
		r := t.advance()
		switch {
		case r == quote || r == -1:
			return t.tok(selector.TokenString, start, b.String())
		case r == '\n':
			t.pos = at // reconsume the newline
			return t.tok(selector.TokenBadString, start, "")
		case r == '\\':
			n := t.peekRune(0)
			if n == -1 {
				continue
			}
			if n == '\n' || n == '\r' || n == '\f' {
				t.advance()
				continue
			}
			b.WriteRune(t.escape())
		default:
			b.WriteRune(r)
		}
	}
}

// numeric consumes a number, percentage or dimension (§4.3.3, §4.3.12).
func (t *tokenizer) numeric() *Value {
	start := t.pos
	integer := true
	signed := false
	if r := t.peekRune(0); r == '+' || r == '-' {
		signed = true
		t.advance()
	}
	for isDigit(t.peekRune(0)) {
		t.advance()
	}
	if t.peekRune(0) == '.' && isDigit(t.peekRune(1)) {
		integer = false
		t.advance()
		for isDigit(t.peekRune(0)) {
			t.advance()
		}
	}
	if r := t.peekRune(0); r == 'e' || r == 'E' {
		n1, n2 := t.peekRune(1), t.peekRune(2)
		if isDigit(n1) || ((n1 == '+' || n1 == '-') && isDigit(n2)) {
			integer = false
			t.advance()
			if !isDigit(n1) {
				t.advance()
			}
			for isDigit(t.peekRune(0)) {
				t.advance()
			}
		}
	}
	num, _ := strconv.ParseFloat(t.s[start:t.pos], 64)
	v := &Value{Num: num, Int: integer, Signed: signed, Start: start}
	switch {
	case startsIdent(t.peekRune(0), t.peekRune(1), t.peekRune(2)):
		v.T = selector.TokenDimension
		v.V = t.name()
	case t.peekRune(0) == '%':
		t.advance()
		v.T = selector.TokenPercentage
	default:
		v.T = selector.TokenNumber
	}
	v.End = t.pos
	return v
}
