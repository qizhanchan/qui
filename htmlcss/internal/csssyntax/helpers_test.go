package csssyntax

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// Expected-token constructors. Only the fields that matter for the type are
// compared (see sameToken), like Blink's CompareTokens.

func tIdent(s string) Token  { return Token{Type: Ident, Value: s} }
func tFunc(s string) Token   { return Token{Type: Function, Value: s} }
func tAt(s string) Token     { return Token{Type: AtKeyword, Value: s} }
func tStr(s string) Token    { return Token{Type: String, Value: s} }
func tURL(s string) Token    { return Token{Type: URL, Value: s} }
func tDelim(c rune) Token    { return Token{Type: Delim, Delim: c} }
func tHashID(s string) Token { return Token{Type: Hash, Value: s, Flags: FlagID} }
func tHash(s string) Token   { return Token{Type: Hash, Value: s} }
func tUR(lo, hi rune) Token  { return Token{Type: UnicodeRange, Delim: lo, Num: float64(hi)} }

const (
	intT = true
	numT = false
)

func numFlags(integer bool, sign rune) Flags {
	var f Flags
	if !integer {
		f |= FlagNumber
	}
	switch sign {
	case '+':
		f |= FlagSignPlus
	case '-':
		f |= FlagSignMinus
	}
	return f
}

func tNum(integer bool, v float64, sign rune) Token {
	return Token{Type: Number, Num: v, Flags: numFlags(integer, sign)}
}

func tDim(integer bool, v float64, unit string) Token {
	return Token{Type: Dimension, Num: v, Flags: numFlags(integer, 0), Value: unit, Delim: 0}
}

func tPct(v float64) Token { return Token{Type: Percentage, Num: v} }

var (
	tWS        = Token{Type: Whitespace}
	tColon     = Token{Type: Colon}
	tSemi      = Token{Type: Semicolon}
	tComma     = Token{Type: Comma}
	tCDO       = Token{Type: CDO}
	tCDC       = Token{Type: CDC}
	tLParen    = Token{Type: LeftParen}
	tRParen    = Token{Type: RightParen}
	tLBracket  = Token{Type: LeftBracket}
	tRBracket  = Token{Type: RightBracket}
	tLBrace    = Token{Type: LeftBrace}
	tRBrace    = Token{Type: RightBrace}
	tBadString = Token{Type: BadString}
	tBadURL    = Token{Type: BadURL}
)

func approx(a, b float64) bool {
	if a == b {
		return true
	}
	return math.Abs(a-b) <= 1e-9*math.Max(math.Abs(a), math.Abs(b))
}

// sameToken compares got against an expected token built by the helpers.
func sameToken(want, got Token) bool {
	if want.Type != got.Type {
		return false
	}
	switch want.Type {
	case Ident, Function, AtKeyword, String, URL:
		return want.Value == got.Value
	case Hash:
		return want.Value == got.Value && want.IsID() == got.IsID()
	case Delim:
		return want.Delim == got.Delim
	case Number:
		return approx(want.Num, got.Num) && want.IsInteger() == got.IsInteger() && want.Sign() == got.Sign()
	case Percentage:
		return approx(want.Num, got.Num)
	case Dimension:
		return approx(want.Num, got.Num) && want.IsInteger() == got.IsInteger() && want.Value == got.Unit()
	case UnicodeRange:
		wl, wh := want.Range()
		gl, gh := got.Range()
		return wl == gl && wh == gh
	}
	return true
}

func describe(ts []Token) string {
	var b strings.Builder
	for i, t := range ts {
		if i > 0 {
			b.WriteByte(' ')
		}
		if t.Type == Dimension && t.Delim == 0 && t.Value != "" && t.NumberText() == "" {
			// expected dimension (unit only in Value)
			fmt.Fprintf(&b, "dimension(%g %q)", t.Num, t.Value)
			continue
		}
		b.WriteString(t.String())
	}
	return b.String()
}

type tokCase struct {
	in   string
	want []Token
}

func checkTokens(t *testing.T, name string, cases []tokCase, unicodeRanges bool) {
	t.Helper()
	for _, c := range cases {
		tk := NewTokenizer(c.in)
		tk.UnicodeRanges = unicodeRanges
		got := tk.appendAll(nil)
		ok := len(got) == len(c.want)
		for i := 0; ok && i < len(got); i++ {
			ok = sameToken(c.want[i], got[i])
		}
		if !ok {
			t.Errorf("%s: tokenize(%q)\n got: %s\nwant: %s", name, c.in, describe(got), describe(c.want))
		}
	}
}
