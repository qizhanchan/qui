package csssyntax

import (
	"strings"
	"testing"
)

// Unit tests per tokenizer rule; each group cites its css-syntax-3 section.

// §3.3 Preprocessing the input stream.
func TestPreprocess(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a\r\nb", "a\nb"},
		{"a\rb", "a\nb"},
		{"a\fb", "a\nb"},
		{"a\r\r\nb", "a\n\nb"},
		{"a\x00b", "a\uFFFDb"},
		{"\xed\xa0\x80", "\uFFFD"},     // WTF-8 lone surrogate: one code point
		{"\xff", "\uFFFD"},             // invalid byte
		{"\xe2\x82", "\uFFFD\uFFFD"},   // truncated sequence
		{"plain ascii", "plain ascii"}, // untouched
		{"caf\u00e9 \U0001F600", "caf\u00e9 \U0001F600"},
	}
	for _, c := range cases {
		if got := Preprocess(c.in); got != c.want {
			t.Errorf("Preprocess(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// Clean input is returned as is, without allocating.
	src := strings.Repeat("a { color: red }\n", 100)
	if n := testing.AllocsPerRun(10, func() { _ = Preprocess(src) }); n != 0 {
		t.Errorf("Preprocess of clean input allocates %v times", n)
	}
}

func TestTokenizerRules(t *testing.T) {
	groups := map[string][]tokCase{
		// §4.3.1 consume a token: whitespace runs collapse into one token.
		"4.3.1 whitespace": {
			{" \t\n ", []Token{tWS}},
			{"a \n\tb", []Token{tIdent("a"), tWS, tIdent("b")}},
		},
		// §4.3.1: "#" starts a hash only before an ident code point or escape.
		"4.3.1 hash": {
			{"#a", []Token{tHashID("a")}},
			{"#0", []Token{tHash("0")}},
			{"#-", []Token{tHash("-")}},
			{"#--", []Token{tHashID("--")}},
			{"#-0", []Token{tHash("-0")}},
			{"#\\31", []Token{tHashID("1")}},
			{"#", []Token{tDelim('#')}},
		},
		// §4.3.1: "+", "-", "." start numbers only when §4.3.10 says so.
		"4.3.1 sign and dot": {
			{"+.5", []Token{tNum(numT, 0.5, '+')}},
			{"-.5", []Token{tNum(numT, -0.5, '-')}},
			{"+.", []Token{tDelim('+'), tDelim('.')}},
			{"-", []Token{tDelim('-')}},
			{"-a", []Token{tIdent("-a")}},
			{"-\\61", []Token{tIdent("-a")}},
			{"-->a", []Token{tCDC, tIdent("a")}},
			{"--a", []Token{tIdent("--a")}},
		},
		// §4.3.1: "<!--" is CDO, otherwise "<" is a delim.
		"4.3.1 CDO": {
			{"<!--", []Token{tCDO}},
			{"<!-", []Token{tDelim('<'), tDelim('!'), tDelim('-')}},
			{"<", []Token{tDelim('<')}},
		},
		// §4.3.1: "@" needs an ident sequence after it.
		"4.3.1 at-keyword": {
			{"@media", []Token{tAt("media")}},
			{"@-x", []Token{tAt("-x")}},
			{"@-", []Token{tDelim('@'), tDelim('-')}},
			{"@\\40", []Token{tAt("@")}},
		},
		// §4.3.1: "\" starts an ident only as a valid escape.
		"4.3.1 reverse solidus": {
			{"\\41", []Token{tIdent("A")}},
			{"\\\n", []Token{tDelim('\\'), tWS}},
		},
		// §4.3.2 consume comments: comments vanish, also unterminated ones,
		// and they separate tokens (M28: "1/**/px" is not "1px").
		"4.3.2 comments": {
			{"1/**/px", []Token{tNum(intT, 1, 0), tIdent("px")}},
			{"a/* x */b", []Token{tIdent("a"), tIdent("b")}},
			{"a/* unterminated", []Token{tIdent("a")}},
			{"'/* not */'", []Token{tStr("/* not */")}},
			{"/**//**/a", []Token{tIdent("a")}},
		},
		// §4.3.3 consume a numeric token.
		"4.3.3 numeric": {
			{"1px", []Token{tDim(intT, 1, "px")}},
			{"1%", []Token{tPct(1)}},
			{"1.5", []Token{tNum(numT, 1.5, 0)}},
			{"1e-3px", []Token{tDim(numT, 0.001, "px")}}, // L15
			{"1E3", []Token{tNum(numT, 1000, 0)}},
			{"1--x", []Token{tDim(intT, 1, "--x")}},
			{"1-x", []Token{tDim(intT, 1, "-x")}},
			{"1-", []Token{tNum(intT, 1, 0), tDelim('-')}},
			{"1\\%", []Token{tDim(intT, 1, "%")}},
		},
		// §4.3.4 consume an ident-like token.
		"4.3.4 ident-like": {
			{"url(a)", []Token{tURL("a")}},
			{"URL(a)", []Token{tURL("a")}},
			{"u\\72l(a)", []Token{tURL("a")}},
			{"url( 'a')", []Token{tFunc("url"), tWS, tStr("a"), tRParen}},
			{"url(  \"a\")", []Token{tFunc("url"), tWS, tStr("a"), tRParen}},
			{"url(\"a\")", []Token{tFunc("url"), tStr("a"), tRParen}},
			{"urlx(a)", []Token{tFunc("urlx"), tIdent("a"), tRParen}},
			{"url (a)", []Token{tIdent("url"), tWS, tLParen, tIdent("a"), tRParen}},
			{"calc(", []Token{tFunc("calc")}},
		},
		// §4.3.5 consume a string token.
		"4.3.5 string": {
			{`"a\"b"`, []Token{tStr(`a"b`)}},
			{`'a\'b'`, []Token{tStr("a'b")}},
			{"'a\\\nb'", []Token{tStr("ab")}},
			{"'a\nb'", []Token{tBadString, tWS, tIdent("b"), tStr("")}},
			{`"a\`, []Token{tStr("a")}}, // escaped EOF ignored
			{`"unterminated`, []Token{tStr("unterminated")}},
			{`"\41 B"`, []Token{tStr("AB")}},
		},
		// §4.3.6 consume a url token.
		"4.3.6 url": {
			{"url(  a  )", []Token{tURL("a")}},
			{"url(a b)", []Token{tBadURL}},
			{"url(a\"b)c", []Token{tBadURL, tIdent("c")}},
			{"url(a\x01b)", []Token{tBadURL}},
			{"url(a\\)b)", []Token{tURL("a)b")}},
			{"url(a\\\nb) c", []Token{tBadURL, tWS, tIdent("c")}},
			{"url(a\\", []Token{tURL("a\uFFFD")}},
			{"url(a(b)", []Token{tBadURL}},
			{"url(bad\\)still)x", []Token{tURL("bad)still"), tIdent("x")}},
			{"url(b c\\)d)x", []Token{tBadURL, tIdent("x")}},
		},
		// §4.3.7 consume an escaped code point.
		"4.3.7 escapes": {
			{"\\0", []Token{tIdent("\uFFFD")}},
			{"\\D800", []Token{tIdent("\uFFFD")}},
			{"\\110000", []Token{tIdent("\uFFFD")}},
			{"\\41\tB", []Token{tIdent("AB")}},
			{"\\41\n\nB", []Token{tIdent("A"), tWS, tIdent("B")}},
			{"\\10abcd7", []Token{tIdent("\U0010ABCD" + "7")}},
		},
		// §4.3.9 would start an ident sequence.
		"4.3.9 ident start": {
			{"-_", []Token{tIdent("-_")}},
			{"-\u00e9", []Token{tIdent("-\u00e9")}},
			{"-1", []Token{tNum(intT, -1, '-')}},
			{"-\\\n", []Token{tDelim('-'), tDelim('\\'), tWS}},
		},
		// §4.3.13 consume a number: exponent needs a digit after the sign.
		"4.3.13 number": {
			{"1e", []Token{tDim(intT, 1, "e")}},
			{"1e+", []Token{tDim(intT, 1, "e"), tDelim('+')}},
			{"1e+2", []Token{tNum(numT, 100, 0)}},
			{"1.2.3", []Token{tNum(numT, 1.2, 0), tNum(numT, 0.3, 0)}},
			{"0.", []Token{tNum(intT, 0, 0), tDelim('.')}},
		},
	}
	for name, cases := range groups {
		checkTokens(t, name, cases, false)
	}

	// §4.3.13: integer-typed numbers keep the type flag; huge values clamp
	// to the double range instead of becoming infinite.
	tk := Tokenize("1e999 -1e999")
	if tk[0].Num <= 1e308 || tk[2].Num >= -1e308 {
		t.Errorf("overflow clamping: %v %v", tk[0].Num, tk[2].Num)
	}

	// §4.3.11 / §4.3.15 unicode-range tokens only with the flag set.
	checkTokens(t, "4.3.15 unicode-range", []tokCase{
		{"U+26", []Token{tUR(0x26, 0x26)}},
		{"u+0-7F", []Token{tUR(0, 0x7f)}},
		{"u+4??", []Token{tUR(0x400, 0x4ff)}},
		{"U+?", []Token{tUR(0, 0xf)}},
		{"u+0025-00FF, u+4??", []Token{tUR(0x25, 0xff), tComma, tWS, tUR(0x400, 0x4ff)}},
		{"ux", []Token{tIdent("ux")}},
		{"u+-1", []Token{tIdent("u"), tDelim('+'), tNum(intT, -1, '-')}},
	}, true)
}

// Token offsets point at the token's text in the preprocessed source.
func TestTokenOffsets(t *testing.T) {
	src := "a { b: url(x) 1.5em; } /* c */ 'd'"
	tk := NewTokenizer(src)
	var got []string
	for {
		tok := tk.Next()
		if tok.Type == EOF {
			if int(tok.Start) != len(src) {
				t.Errorf("EOF at %d", tok.Start)
			}
			break
		}
		got = append(got, src[tok.Start:tok.End])
	}
	want := []string{"a", " ", "{", " ", "b", ":", " ", "url(x)", " ", "1.5em", ";", " ", "}", " ", " ", "'d'"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("spans\n got %q\nwant %q", got, want)
	}
}

// Value strings share the source when no escape forced a copy; tokenizing
// allocates only the token slice.
func TestTokenizeAllocations(t *testing.T) {
	src := strings.Repeat(".a > b:hover { color: #fff; margin: 0 1.5em calc(100% - 2px); background: url(x.png) } ", 50)
	dst := make([]Token, 0, 4096)
	n := testing.AllocsPerRun(20, func() { dst = AppendTokens(dst[:0], src) })
	if n != 0 {
		t.Errorf("AppendTokens allocates %v times per run, want 0", n)
	}
	d := Tokenize("x\\:y 1\\70 x")
	if d[0].Value != "x:y" || d[2].Unit() != "px" || d[2].NumberText() != "1" {
		t.Errorf("escaped values: %v", d)
	}
}
