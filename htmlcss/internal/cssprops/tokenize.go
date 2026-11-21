package cssprops

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// ParseComponentList tokenizes s (css-syntax-3 §4) and consumes a list of
// component values (§5.4.9 "parse a list of component values"). It is a
// compact stand-in for the css-syntax package; only the parts the value
// matcher needs are modelled (no source positions, no representation).
func ParseComponentList(s string) []ComponentValue {
	t := &tokenizer{src: preprocess(s)}
	var toks []*Token
	for {
		tok := t.next()
		if tok == nil {
			break
		}
		toks = append(toks, tok)
	}
	p := &cvParser{toks: toks}
	return p.list(0)
}

// preprocess implements css-syntax-3 §3.3.
func preprocess(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\f", "\n")
	s = strings.ReplaceAll(s, "\x00", "�")
	return s
}

type tokenizer struct {
	src string
	pos int
}

func (t *tokenizer) peek(n int) rune {
	p := t.pos
	for i := 0; i < n; i++ {
		if p >= len(t.src) {
			return -1
		}
		_, sz := utf8.DecodeRuneInString(t.src[p:])
		p += sz
	}
	if p >= len(t.src) {
		return -1
	}
	r, _ := utf8.DecodeRuneInString(t.src[p:])
	return r
}

func (t *tokenizer) advance() rune {
	if t.pos >= len(t.src) {
		return -1
	}
	r, sz := utf8.DecodeRuneInString(t.src[t.pos:])
	t.pos += sz
	return r
}

func isWS(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }
func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}
func isHex(r rune) bool {
	return isDigit(r) || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
}
func isNameStart(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r >= 0x80
}
func isName(r rune) bool { return isNameStart(r) || isDigit(r) || r == '-' }

func validEscape(a, b rune) bool { return a == '\\' && b != '\n' && b != -1 }

func (t *tokenizer) startsIdent(a, b, c rune) bool {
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
		return isDigit(b) || b == '.' && isDigit(c)
	case a == '.':
		return isDigit(b)
	}
	return isDigit(a)
}

func (t *tokenizer) next() *Token {
	// Comments.
	for strings.HasPrefix(t.src[t.pos:], "/*") {
		end := strings.Index(t.src[t.pos+2:], "*/")
		if end < 0 {
			t.pos = len(t.src)
		} else {
			t.pos += end + 4
		}
	}
	if t.pos >= len(t.src) {
		return nil
	}
	r := t.peek(0)
	switch {
	case isWS(r):
		for isWS(t.peek(0)) {
			t.advance()
		}
		return &Token{K: KindWhitespace, S: " "}
	case r == '"' || r == '\'':
		t.advance()
		return t.string(r)
	case r == '#':
		if isName(t.peek(1)) || validEscape(t.peek(1), t.peek(2)) {
			t.advance()
			id := t.startsIdent(t.peek(0), t.peek(1), t.peek(2))
			return &Token{K: KindHash, S: t.name(), IDish: id}
		}
	case r == '(':
		t.advance()
		return &Token{K: KindBlock, S: "("}
	case r == ')':
		t.advance()
		return &Token{K: KindCloseParen, S: ")"}
	case r == '[':
		t.advance()
		return &Token{K: KindBlock, S: "["}
	case r == ']':
		t.advance()
		return &Token{K: KindCloseSquare, S: "]"}
	case r == '{':
		t.advance()
		return &Token{K: KindBlock, S: "{"}
	case r == '}':
		t.advance()
		return &Token{K: KindCloseCurly, S: "}"}
	case r == ',':
		t.advance()
		return &Token{K: KindComma, S: ","}
	case r == ':':
		t.advance()
		return &Token{K: KindColon, S: ":"}
	case r == ';':
		t.advance()
		return &Token{K: KindSemicolon, S: ";"}
	case r == '+' || r == '.':
		if startsNumber(r, t.peek(1), t.peek(2)) {
			return t.numeric()
		}
	case r == '-':
		if startsNumber(r, t.peek(1), t.peek(2)) {
			return t.numeric()
		}
		if t.peek(1) == '-' && t.peek(2) == '>' {
			t.pos += 3
			return &Token{K: KindCDC, S: "-->"}
		}
		if t.startsIdent(r, t.peek(1), t.peek(2)) {
			return t.identLike()
		}
	case r == '<':
		if strings.HasPrefix(t.src[t.pos:], "<!--") {
			t.pos += 4
			return &Token{K: KindCDO, S: "<!--"}
		}
	case r == '@':
		if t.startsIdent(t.peek(1), t.peek(2), t.peek(3)) {
			t.advance()
			return &Token{K: KindAtKeyword, S: t.name()}
		}
	case r == '\\':
		if validEscape(r, t.peek(1)) {
			return t.identLike()
		}
	case isDigit(r):
		return t.numeric()
	case isNameStart(r):
		return t.identLike()
	}
	t.advance()
	return &Token{K: KindDelim, S: string(r)}
}

func (t *tokenizer) escape() rune {
	r := t.advance()
	if isHex(r) {
		v := hexDigit(r)
		for i := 0; i < 5 && isHex(t.peek(0)); i++ {
			v = v*16 + hexDigit(t.advance())
		}
		if isWS(t.peek(0)) {
			t.advance()
		}
		if v == 0 || v > 0x10FFFF || v >= 0xD800 && v <= 0xDFFF {
			return 0xFFFD
		}
		return rune(v)
	}
	if r == -1 {
		return 0xFFFD
	}
	return r
}

func hexDigit(r rune) int {
	switch {
	case isDigit(r):
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	default:
		return int(r-'A') + 10
	}
}

func (t *tokenizer) name() string {
	var b strings.Builder
	for {
		r := t.peek(0)
		switch {
		case isName(r):
			b.WriteRune(t.advance())
		case validEscape(r, t.peek(1)):
			t.advance()
			b.WriteRune(t.escape())
		default:
			return b.String()
		}
	}
}

func (t *tokenizer) string(q rune) *Token {
	var b strings.Builder
	for {
		r := t.advance()
		switch {
		case r == q || r == -1:
			return &Token{K: KindString, S: b.String()}
		case r == '\n':
			t.pos--
			return &Token{K: KindBadString}
		case r == '\\':
			n := t.peek(0)
			if n == -1 {
				continue
			}
			if n == '\n' {
				t.advance()
				continue
			}
			b.WriteRune(t.escape())
		default:
			b.WriteRune(r)
		}
	}
}

func (t *tokenizer) numeric() *Token {
	start := t.pos
	isInt := true
	if r := t.peek(0); r == '+' || r == '-' {
		t.advance()
	}
	for isDigit(t.peek(0)) {
		t.advance()
	}
	if t.peek(0) == '.' && isDigit(t.peek(1)) {
		isInt = false
		t.advance()
		for isDigit(t.peek(0)) {
			t.advance()
		}
	}
	if r := t.peek(0); r == 'e' || r == 'E' {
		n1, n2 := t.peek(1), t.peek(2)
		if isDigit(n1) || (n1 == '+' || n1 == '-') && isDigit(n2) {
			isInt = false
			t.advance()
			if n1 == '+' || n1 == '-' {
				t.advance()
			}
			for isDigit(t.peek(0)) {
				t.advance()
			}
		}
	}
	v, _ := strconv.ParseFloat(t.src[start:t.pos], 64)
	if t.startsIdent(t.peek(0), t.peek(1), t.peek(2)) {
		return &Token{K: KindDimension, N: v, Int: isInt, U: t.name()}
	}
	if t.peek(0) == '%' {
		t.advance()
		return &Token{K: KindPercentage, N: v}
	}
	return &Token{K: KindNumber, N: v, Int: isInt}
}

func (t *tokenizer) identLike() *Token {
	name := t.name()
	if t.peek(0) == '(' {
		t.advance()
		if strings.EqualFold(name, "url") {
			// url( followed by a quote is a function token.
			p := t.pos
			for isWS(t.peek(0)) {
				t.advance()
			}
			if r := t.peek(0); r == '"' || r == '\'' {
				t.pos = p
				return &Token{K: KindFunction, S: name}
			}
			return t.url()
		}
		return &Token{K: KindFunction, S: name}
	}
	return &Token{K: KindIdent, S: name}
}

func (t *tokenizer) url() *Token {
	var b strings.Builder
	for isWS(t.peek(0)) {
		t.advance()
	}
	for {
		r := t.advance()
		switch {
		case r == ')' || r == -1:
			return &Token{K: KindURL, S: b.String()}
		case isWS(r):
			for isWS(t.peek(0)) {
				t.advance()
			}
			if n := t.peek(0); n == ')' || n == -1 {
				t.advance()
				return &Token{K: KindURL, S: b.String()}
			}
			t.badURL()
			return &Token{K: KindBadURL}
		case r == '"' || r == '\'' || r == '(' || r < 0x20 && r != '\t' || r == 0x7F:
			t.badURL()
			return &Token{K: KindBadURL}
		case r == '\\':
			if validEscape(r, t.peek(0)) {
				b.WriteRune(t.escape())
			} else {
				t.badURL()
				return &Token{K: KindBadURL}
			}
		default:
			b.WriteRune(r)
		}
	}
}

func (t *tokenizer) badURL() {
	for {
		r := t.advance()
		if r == ')' || r == -1 {
			return
		}
		if validEscape(r, t.peek(0)) {
			t.escape()
		}
	}
}

type cvParser struct {
	toks []*Token
	i    int
}

// list consumes component values until the closing token matching opener
// (0 = top level).
func (p *cvParser) list(closer Kind) []ComponentValue {
	var out []ComponentValue
	for p.i < len(p.toks) {
		tok := p.toks[p.i]
		p.i++
		if closer != 0 && tok.K == closer {
			return out
		}
		switch tok.K {
		case KindFunction:
			tok.Sub = p.list(KindCloseParen)
		case KindBlock:
			tok.Sub = p.list(map[string]Kind{"(": KindCloseParen, "[": KindCloseSquare, "{": KindCloseCurly}[tok.S])
		}
		out = append(out, tok)
	}
	return out
}
