package csssyntax

import (
	"strings"
	"unicode/utf8"
)

// Preprocess filters code points (css-syntax-3 §3.3): CR, FF and CR LF
// become LF; NULL, surrogates and (since Go strings are UTF-8) every byte
// that is not part of a valid UTF-8 sequence become U+FFFD. The input is
// returned unchanged, without allocating, when nothing needs replacing.
func Preprocess(s string) string {
	i := 0
	for i < len(s) {
		c := s[i]
		if plainByte[c] {
			i++
			continue
		}
		if c < utf8.RuneSelf { // CR, FF or NULL
			break
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			break
		}
		i += n
	}
	if i == len(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	b.WriteString(s[:i])
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\r':
			b.WriteByte('\n')
			i++
			if i < len(s) && s[i] == '\n' {
				i++
			}
		case c == '\f':
			b.WriteByte('\n')
			i++
		case c == 0:
			b.WriteString("\uFFFD")
			i++
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			i++
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 {
				// Invalid UTF-8 filters to U+FFFD. A surrogate encoded as
				// three bytes (WTF-8: ED A0–BF 80–BF, how a lone UTF-16
				// surrogate from a DOMString arrives) is one code point, so
				// it becomes a single U+FFFD, as §3.3 requires.
				if c == 0xED && i+2 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2] >= 0x80 && s[i+2] <= 0xBF {
					n = 3
				}
				b.WriteString("\uFFFD")
			} else {
				b.WriteString(s[i : i+n])
			}
			i += n
		}
	}
	return b.String()
}

// plainByte marks the ASCII bytes Preprocess passes through unchanged.
var plainByte = func() (t [256]bool) {
	for c := 1; c < utf8.RuneSelf; c++ {
		t[c] = c != '\r' && c != '\f'
	}
	return
}()

// eofRune is the conceptual EOF code point.
const eofRune rune = -1

// Tokenizer turns preprocessed CSS source into tokens one at a time
// (css-syntax-3 §4.3.1 "consume a token"). The zero value is not usable; use
// NewTokenizer.
type Tokenizer struct {
	src string
	pos int
	// UnicodeRanges enables <unicode-range-token> production ("unicode ranges
	// allowed", css-syntax-3 §4.3.1). Only the unicode-range descriptor sets
	// it.
	UnicodeRanges bool
	buf           []byte // scratch for names and strings with escapes
}

// NewTokenizer preprocesses src and returns a tokenizer positioned at its
// start.
func NewTokenizer(src string) *Tokenizer {
	return &Tokenizer{src: Preprocess(src)}
}

// Source returns the preprocessed input; token offsets index into it.
func (t *Tokenizer) Source() string { return t.src }

// Tokenize preprocesses and tokenizes src completely. The EOF token is not
// included.
func Tokenize(src string) []Token {
	tk := Tokenizer{src: Preprocess(src)}
	return tk.appendAll(make([]Token, 0, len(src)/4+1))
}

// AppendTokens appends the tokens of src (preprocessed) to dst.
func AppendTokens(dst []Token, src string) []Token {
	tk := Tokenizer{src: Preprocess(src)}
	return tk.appendAll(dst)
}

func (t *Tokenizer) appendAll(dst []Token) []Token {
	for {
		tok := t.Next()
		if tok.Type == EOF {
			return dst
		}
		dst = append(dst, tok)
	}
}

// at returns the code point starting at byte offset i and its byte length;
// eofRune past the end. The input is preprocessed, so it is valid UTF-8.
func (t *Tokenizer) at(i int) (rune, int) {
	if i >= len(t.src) {
		return eofRune, 0
	}
	if c := t.src[i]; c < utf8.RuneSelf {
		return rune(c), 1
	}
	return utf8.DecodeRuneInString(t.src[i:])
}

// cp returns the code point at byte offset i.
func (t *Tokenizer) cp(i int) rune {
	r, _ := t.at(i)
	return r
}

// byteAt returns the byte at i, or 0 past the end. Only used where the
// caller compares against ASCII.
func (t *Tokenizer) byteAt(i int) byte {
	if i < len(t.src) {
		return t.src[i]
	}
	return 0
}

func isDigit(r rune) bool { return '0' <= r && r <= '9' }

func isHex(r rune) bool {
	return isDigit(r) || ('a' <= r && r <= 'f') || ('A' <= r && r <= 'F')
}

func hexVal(r rune) rune {
	switch {
	case isDigit(r):
		return r - '0'
	case 'a' <= r && r <= 'f':
		return r - 'a' + 10
	}
	return r - 'A' + 10
}

func isWS(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }

// isNonASCIIIdent: css-syntax-3 §4.2 "non-ASCII ident code point".
func isNonASCIIIdent(r rune) bool {
	switch {
	case r == 0xB7, 0xC0 <= r && r <= 0xD6, 0xD8 <= r && r <= 0xF6,
		0xF8 <= r && r <= 0x37D, 0x37F <= r && r <= 0x1FFF,
		r == 0x200C, r == 0x200D, r == 0x203F, r == 0x2040,
		0x2070 <= r && r <= 0x218F, 0x2C00 <= r && r <= 0x2FEF,
		0x3001 <= r && r <= 0xD7FF, 0xF900 <= r && r <= 0xFDCF,
		0xFDF0 <= r && r <= 0xFFFD, r >= 0x10000:
		return true
	}
	return false
}

// isIdentStart: css-syntax-3 §4.2 "ident-start code point".
func isIdentStart(r rune) bool {
	if r < utf8.RuneSelf {
		return ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || r == '_'
	}
	return isNonASCIIIdent(r)
}

// isIdentChar: css-syntax-3 §4.2 "ident code point".
func isIdentChar(r rune) bool {
	return isIdentStart(r) || isDigit(r) || r == '-'
}

// isNonPrintable: css-syntax-3 §4.2 "non-printable code point".
func isNonPrintable(r rune) bool {
	return (0 <= r && r <= 8) || r == 0xB || (0xE <= r && r <= 0x1F) || r == 0x7F
}

// identByte classifies ASCII bytes for the name fast path.
var identByte = func() (t [256]bool) {
	for c := 'a'; c <= 'z'; c++ {
		t[c] = true
		t[c-'a'+'A'] = true
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = true
	}
	t['_'] = true
	t['-'] = true
	return
}()

// validEscape: css-syntax-3 §4.3.8, for the two code points at byte offset i.
func (t *Tokenizer) validEscape(i int) bool {
	if t.byteAt(i) != '\\' || i >= len(t.src) {
		return false
	}
	return t.byteAt(i+1) != '\n' // EOF after "\" is a valid escape
}

// startsIdent: css-syntax-3 §4.3.9, for the three code points at byte offset i.
func (t *Tokenizer) startsIdent(i int) bool {
	r, n := t.at(i)
	switch {
	case r == '-':
		r2, n2 := t.at(i + n)
		return isIdentStart(r2) || r2 == '-' || (r2 == '\\' && n2 > 0 && t.validEscape(i+n))
	case isIdentStart(r):
		return true
	case r == '\\':
		return t.validEscape(i)
	}
	return false
}

// startsNumber: css-syntax-3 §4.3.10, for the three code points at byte offset i.
func (t *Tokenizer) startsNumber(i int) bool {
	c := t.byteAt(i)
	if i >= len(t.src) {
		return false
	}
	switch {
	case c == '+' || c == '-':
		c2 := t.byteAt(i + 1)
		if '0' <= c2 && c2 <= '9' && i+1 < len(t.src) {
			return true
		}
		c3 := t.byteAt(i + 2)
		return c2 == '.' && i+2 < len(t.src) && '0' <= c3 && c3 <= '9'
	case c == '.':
		c2 := t.byteAt(i + 1)
		return i+1 < len(t.src) && '0' <= c2 && c2 <= '9'
	}
	return '0' <= c && c <= '9'
}

// startsUnicodeRange: css-syntax-3 §4.3.11, for the code points at byte offset i.
func (t *Tokenizer) startsUnicodeRange(i int) bool {
	c := t.byteAt(i)
	if (c != 'u' && c != 'U') || t.byteAt(i+1) != '+' || i+2 >= len(t.src) {
		return false
	}
	c3 := rune(t.byteAt(i + 2))
	return c3 == '?' || isHex(c3)
}

// consumeComments: css-syntax-3 §4.3.2.
func (t *Tokenizer) consumeComments() {
	for t.pos+1 < len(t.src) && t.src[t.pos] == '/' && t.src[t.pos+1] == '*' {
		end := strings.Index(t.src[t.pos+2:], "*/")
		if end < 0 {
			t.pos = len(t.src) // unclosed comment at EOF: parse error
			return
		}
		t.pos += 2 + end + 2
	}
}

// Next consumes and returns one token (css-syntax-3 §4.3.1). At the end of
// the input it returns an EOF token, repeatedly.
func (t *Tokenizer) Next() Token {
	t.consumeComments()
	start := t.pos
	tok := t.consumeToken()
	tok.Start, tok.End = int32(start), int32(t.pos)
	return tok
}

func (t *Tokenizer) consumeToken() Token {
	if t.pos >= len(t.src) {
		return Token{Type: EOF}
	}
	c := t.src[t.pos]
	switch c {
	case ' ', '\t', '\n':
		t.pos++
		for t.pos < len(t.src) {
			if c := t.src[t.pos]; c != ' ' && c != '\t' && c != '\n' {
				break
			}
			t.pos++
		}
		return Token{Type: Whitespace}
	case '"', '\'':
		t.pos++
		return t.consumeString(c)
	case '#':
		if r := t.cp(t.pos + 1); isIdentChar(r) || t.validEscape(t.pos+1) {
			t.pos++
			tok := Token{Type: Hash}
			if t.startsIdent(t.pos) {
				tok.Flags |= FlagID
			}
			tok.Value = t.consumeName()
			return tok
		}
		t.pos++
		return Token{Type: Delim, Delim: '#'}
	case '(':
		t.pos++
		return Token{Type: LeftParen}
	case ')':
		t.pos++
		return Token{Type: RightParen}
	case '+', '.':
		if t.startsNumber(t.pos) {
			return t.consumeNumeric()
		}
		t.pos++
		return Token{Type: Delim, Delim: rune(c)}
	case ',':
		t.pos++
		return Token{Type: Comma}
	case '-':
		if t.startsNumber(t.pos) {
			return t.consumeNumeric()
		}
		if t.byteAt(t.pos+1) == '-' && t.byteAt(t.pos+2) == '>' {
			t.pos += 3
			return Token{Type: CDC}
		}
		if t.startsIdent(t.pos) {
			return t.consumeIdentLike()
		}
		t.pos++
		return Token{Type: Delim, Delim: '-'}
	case ':':
		t.pos++
		return Token{Type: Colon}
	case ';':
		t.pos++
		return Token{Type: Semicolon}
	case '<':
		if strings.HasPrefix(t.src[t.pos+1:], "!--") {
			t.pos += 4
			return Token{Type: CDO}
		}
		t.pos++
		return Token{Type: Delim, Delim: '<'}
	case '@':
		if t.startsIdent(t.pos + 1) {
			t.pos++
			return Token{Type: AtKeyword, Value: t.consumeName()}
		}
		t.pos++
		return Token{Type: Delim, Delim: '@'}
	case '[':
		t.pos++
		return Token{Type: LeftBracket}
	case '\\':
		if t.validEscape(t.pos) {
			return t.consumeIdentLike()
		}
		t.pos++ // parse error
		return Token{Type: Delim, Delim: '\\'}
	case ']':
		t.pos++
		return Token{Type: RightBracket}
	case '{':
		t.pos++
		return Token{Type: LeftBrace}
	case '}':
		t.pos++
		return Token{Type: RightBrace}
	case 'u', 'U':
		if t.UnicodeRanges && t.startsUnicodeRange(t.pos) {
			return t.consumeUnicodeRange()
		}
		return t.consumeIdentLike()
	}
	if '0' <= c && c <= '9' {
		return t.consumeNumeric()
	}
	r, n := t.at(t.pos)
	if isIdentStart(r) {
		return t.consumeIdentLike()
	}
	t.pos += n
	return Token{Type: Delim, Delim: r}
}

// consumeEscape consumes an escaped code point (css-syntax-3 §4.3.7); the
// "\" has already been consumed.
func (t *Tokenizer) consumeEscape() rune {
	r, n := t.at(t.pos)
	if r == eofRune {
		return utf8.RuneError // parse error
	}
	t.pos += n
	if !isHex(r) {
		return r
	}
	v := hexVal(r)
	for k := 0; k < 5; k++ {
		h := rune(t.byteAt(t.pos))
		if t.pos >= len(t.src) || !isHex(h) {
			break
		}
		v = v*16 + hexVal(h)
		t.pos++
	}
	if isWS(rune(t.byteAt(t.pos))) && t.pos < len(t.src) {
		t.pos++
	}
	if v == 0 || (0xD800 <= v && v <= 0xDFFF) || v > utf8.MaxRune {
		return utf8.RuneError
	}
	return v
}

// consumeName consumes an ident sequence (css-syntax-3 §4.3.12). Without
// escapes the result is a substring of the source.
func (t *Tokenizer) consumeName() string {
	src, start := t.src, t.pos
	i := start
	for i < len(src) {
		c := src[i]
		if identByte[c] {
			i++
			continue
		}
		if c < utf8.RuneSelf {
			if c == '\\' && t.validEscape(i) {
				t.pos = i
				return t.consumeNameSlow(start)
			}
			break
		}
		r, n := utf8.DecodeRuneInString(src[i:])
		if !isNonASCIIIdent(r) {
			break
		}
		i += n
	}
	t.pos = i
	return src[start:i]
}

func (t *Tokenizer) consumeNameSlow(start int) string {
	b := append(t.buf[:0], t.src[start:t.pos]...)
	for t.pos < len(t.src) {
		r, n := t.at(t.pos)
		if isIdentChar(r) {
			b = append(b, t.src[t.pos:t.pos+n]...)
			t.pos += n
			continue
		}
		if r == '\\' && t.validEscape(t.pos) {
			t.pos++
			b = utf8.AppendRune(b, t.consumeEscape())
			continue
		}
		break
	}
	t.buf = b
	return string(b)
}

// consumeNumber consumes a number (css-syntax-3 §4.3.13) and returns its
// representation, value and flags.
func (t *Tokenizer) consumeNumber() (repr string, v float64, f Flags) {
	start := t.pos
	switch t.src[t.pos] {
	case '+':
		f |= FlagSignPlus
		t.pos++
	case '-':
		f |= FlagSignMinus
		t.pos++
	}
	for t.pos < len(t.src) && '0' <= t.src[t.pos] && t.src[t.pos] <= '9' {
		t.pos++
	}
	if t.byteAt(t.pos) == '.' && t.pos+1 < len(t.src) && isDigit(rune(t.src[t.pos+1])) {
		t.pos += 2
		for t.pos < len(t.src) && '0' <= t.src[t.pos] && t.src[t.pos] <= '9' {
			t.pos++
		}
		f |= FlagNumber
	}
	if c := t.byteAt(t.pos); c == 'e' || c == 'E' {
		k := t.pos + 1
		if s := t.byteAt(k); s == '+' || s == '-' {
			k++
		}
		if k < len(t.src) && isDigit(rune(t.src[k])) {
			t.pos = k + 1
			for t.pos < len(t.src) && '0' <= t.src[t.pos] && t.src[t.pos] <= '9' {
				t.pos++
			}
			f |= FlagNumber
		}
	}
	repr = t.src[start:t.pos]
	return repr, parseNumber(repr), f
}

// consumeNumeric consumes a numeric token (css-syntax-3 §4.3.3).
func (t *Tokenizer) consumeNumeric() Token {
	start := t.pos
	repr, v, f := t.consumeNumber()
	if t.startsIdent(t.pos) {
		unitStart := t.pos
		unit := t.consumeName()
		tok := Token{Type: Dimension, Flags: f, Num: v, Delim: rune(len(repr))}
		if len(unit) == t.pos-unitStart && t.src[unitStart:t.pos] == unit {
			tok.Value = t.src[start:t.pos] // no escapes: one substring
		} else {
			tok.Value = repr + unit
		}
		return tok
	}
	if t.byteAt(t.pos) == '%' && t.pos < len(t.src) {
		t.pos++
		return Token{Type: Percentage, Flags: f, Num: v, Value: repr}
	}
	return Token{Type: Number, Flags: f, Num: v, Value: repr}
}

// consumeIdentLike consumes an ident-like token (css-syntax-3 §4.3.4).
func (t *Tokenizer) consumeIdentLike() Token {
	name := t.consumeName()
	if t.byteAt(t.pos) == '(' && t.pos < len(t.src) {
		t.pos++
		if EqualFold(name, "url") {
			// While the next two code points are whitespace, consume one.
			for isWS(rune(t.byteAt(t.pos))) && isWS(rune(t.byteAt(t.pos+1))) && t.pos+1 < len(t.src) {
				t.pos++
			}
			c := t.byteAt(t.pos)
			if isWS(rune(c)) && t.pos < len(t.src) {
				c = t.byteAt(t.pos + 1)
			}
			if c == '"' || c == '\'' {
				return Token{Type: Function, Value: name}
			}
			return t.consumeURL()
		}
		return Token{Type: Function, Value: name}
	}
	return Token{Type: Ident, Value: name}
}

// consumeString consumes a string token (css-syntax-3 §4.3.5); the opening
// quote has been consumed.
func (t *Tokenizer) consumeString(quote byte) Token {
	start := t.pos
	for t.pos < len(t.src) {
		c := t.src[t.pos]
		switch c {
		case quote:
			s := t.src[start:t.pos]
			t.pos++
			return Token{Type: String, Value: s}
		case '\n':
			return Token{Type: BadString} // parse error; newline reconsumed
		case '\\':
			return t.consumeStringSlow(quote, start)
		}
		t.pos++
	}
	return Token{Type: String, Value: t.src[start:], Flags: FlagUnclosed} // EOF: parse error
}

func (t *Tokenizer) consumeStringSlow(quote byte, start int) Token {
	b := append(t.buf[:0], t.src[start:t.pos]...)
	defer func() { t.buf = b }()
	for t.pos < len(t.src) {
		c := t.src[t.pos]
		switch c {
		case quote:
			t.pos++
			return Token{Type: String, Value: string(b)}
		case '\n':
			return Token{Type: BadString}
		case '\\':
			t.pos++
			switch {
			case t.pos >= len(t.src):
				// Escaped EOF in a string: do nothing.
			case t.src[t.pos] == '\n':
				t.pos++ // escaped newline: line continuation
			default:
				b = utf8.AppendRune(b, t.consumeEscape())
			}
			continue
		}
		b = append(b, c)
		t.pos++
	}
	return Token{Type: String, Value: string(b), Flags: FlagUnclosed}
}

// consumeURL consumes a url token (css-syntax-3 §4.3.6); "url(" has been
// consumed.
func (t *Tokenizer) consumeURL() Token {
	for t.pos < len(t.src) && isWS(rune(t.src[t.pos])) {
		t.pos++
	}
	start := t.pos
	var b []byte
	slow := false
	value := func() string {
		if slow {
			return string(b)
		}
		return t.src[start:t.pos]
	}
	for {
		r, n := t.at(t.pos)
		switch {
		case r == ')':
			v := value()
			t.pos++
			return Token{Type: URL, Value: v}
		case r == eofRune:
			return Token{Type: URL, Value: value(), Flags: FlagUnclosed} // parse error
		case isWS(r):
			v := value()
			for t.pos < len(t.src) && isWS(rune(t.src[t.pos])) {
				t.pos++
			}
			if t.pos >= len(t.src) {
				return Token{Type: URL, Value: v, Flags: FlagUnclosed}
			}
			if t.src[t.pos] == ')' {
				t.pos++
				return Token{Type: URL, Value: v}
			}
			t.consumeBadURLRemnants()
			return Token{Type: BadURL}
		case r == '"' || r == '\'' || r == '(' || isNonPrintable(r):
			t.consumeBadURLRemnants() // parse error
			return Token{Type: BadURL}
		case r == '\\':
			if !t.validEscape(t.pos) {
				t.consumeBadURLRemnants() // parse error
				return Token{Type: BadURL}
			}
			if !slow {
				slow = true
				b = append(t.buf[:0], t.src[start:t.pos]...)
			}
			t.pos++
			b = utf8.AppendRune(b, t.consumeEscape())
			t.buf = b
		default:
			if slow {
				b = append(b, t.src[t.pos:t.pos+n]...)
				t.buf = b
			}
			t.pos += n
		}
	}
}

// consumeBadURLRemnants: css-syntax-3 §4.3.14.
func (t *Tokenizer) consumeBadURLRemnants() {
	for t.pos < len(t.src) {
		c := t.src[t.pos]
		if c == ')' {
			t.pos++
			return
		}
		if c == '\\' && t.validEscape(t.pos) {
			t.pos++
			t.consumeEscape()
			continue
		}
		_, n := t.at(t.pos)
		t.pos += n
	}
}

// consumeUnicodeRange consumes a unicode-range token (css-syntax-3 §4.3.15).
func (t *Tokenizer) consumeUnicodeRange() Token {
	t.pos += 2 // "u+"
	var lo, hi rune
	digits, qs := 0, 0
	for digits < 6 && t.pos < len(t.src) && isHex(rune(t.src[t.pos])) {
		lo = lo*16 + hexVal(rune(t.src[t.pos]))
		digits++
		t.pos++
	}
	hi = lo
	for digits+qs < 6 && t.byteAt(t.pos) == '?' && t.pos < len(t.src) {
		lo *= 16
		hi = hi*16 + 15
		qs++
		t.pos++
	}
	if qs > 0 {
		return Token{Type: UnicodeRange, Delim: lo, Num: float64(hi)}
	}
	if t.byteAt(t.pos) == '-' && t.pos+1 < len(t.src) && isHex(rune(t.src[t.pos+1])) {
		t.pos++
		hi = 0
		for k := 0; k < 6 && t.pos < len(t.src) && isHex(rune(t.src[t.pos])); k++ {
			hi = hi*16 + hexVal(rune(t.src[t.pos]))
			t.pos++
		}
		return Token{Type: UnicodeRange, Delim: lo, Num: float64(hi)}
	}
	return Token{Type: UnicodeRange, Delim: lo, Num: float64(lo)}
}
