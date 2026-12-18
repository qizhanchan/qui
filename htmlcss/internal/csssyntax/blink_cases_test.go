package csssyntax

import (
	"strings"
	"testing"
)

// Test cases from Blink's core/css/parser/css_tokenizer_test.cc, kept as data
// (the input/output pairs are facts about CSS tokenization). Where Blink
// deviates from the current css-syntax-3 the expectation follows the spec
// and the case says so:
//
//   - Blink still emits the CSS2 match tokens ("~=", "|=", "^=", "$=",
//     "*=", "||"); css-syntax-3 tokenizes them as two delims.
//   - Blink drops the whitespace between "url(" and a quoted string; the
//     spec keeps one whitespace token after the function token (§4.3.4).
//   - Blink treats every non-ASCII code point as an ident code point;
//     css-syntax-3 §4.2 restricts that set, so U+00A0, U+2003 and U+2026
//     are delims.

const fffd = "\uFFFD"

func TestBlinkTokenizerCases(t *testing.T) {
	groups := map[string][]tokCase{
		"SingleCharacterTokens": {
			{"(", []Token{tLParen}},
			{")", []Token{tRParen}},
			{"[", []Token{tLBracket}},
			{"]", []Token{tRBracket}},
			{",", []Token{tComma}},
			{":", []Token{tColon}},
			{";", []Token{tSemi}},
			{")[", []Token{tRParen, tLBracket}},
			{"[)", []Token{tLBracket, tRParen}},
			{"{}", []Token{tLBrace, tRBrace}},
			{",,", []Token{tComma, tComma}},
		},
		"MultipleCharacterTokens": {
			{"~=", []Token{tDelim('~'), tDelim('=')}}, // spec: no match tokens
			{"|=", []Token{tDelim('|'), tDelim('=')}},
			{"^=", []Token{tDelim('^'), tDelim('=')}},
			{"$=", []Token{tDelim('$'), tDelim('=')}},
			{"*=", []Token{tDelim('*'), tDelim('=')}},
			{"||", []Token{tDelim('|'), tDelim('|')}},
			{"|||", []Token{tDelim('|'), tDelim('|'), tDelim('|')}},
			{"<!--", []Token{tCDO}},
			{"<!---", []Token{tCDO, tDelim('-')}},
			{"-->", []Token{tCDC}},
		},
		"DelimiterToken": {
			{"^", []Token{tDelim('^')}},
			{"*", []Token{tDelim('*')}},
			{"%", []Token{tDelim('%')}},
			{"~", []Token{tDelim('~')}},
			{"|", []Token{tDelim('|')}},
			{"&", []Token{tDelim('&')}},
			{"\x7f", []Token{tDelim(0x7f)}},
			{"\x01", []Token{tDelim(1)}},
			{"~-", []Token{tDelim('~'), tDelim('-')}},
			{"^|", []Token{tDelim('^'), tDelim('|')}},
			{"$~", []Token{tDelim('$'), tDelim('~')}},
			{"*^", []Token{tDelim('*'), tDelim('^')}},
		},
		"WhitespaceTokens": {
			{"   ", []Token{tWS}},
			{"\n\rS", []Token{tWS, tIdent("S")}},
			{"   *", []Token{tWS, tDelim('*')}},
			{"\r\n\f\t2", []Token{tWS, tNum(intT, 2, 0)}},
		},
		"Escapes": {
			{"hel\\6Co", []Token{tIdent("hello")}},
			{"\\26 B", []Token{tIdent("&B")}},
			{"'hel\\6c o'", []Token{tStr("hello")}},
			{"'spac\\65\r\ns'", []Token{tStr("spaces")}},
			{"spac\\65\r\ns", []Token{tIdent("spaces")}},
			{"spac\\65\n\rs", []Token{tIdent("space"), tWS, tIdent("s")}},
			{"sp\\61\tc\\65\fs", []Token{tIdent("spaces")}},
			{"hel\\6c  o", []Token{tIdent("hell"), tWS, tIdent("o")}},
			{"test\\\n", []Token{tIdent("test"), tDelim('\\'), tWS}},
			{"test\\D799", []Token{tIdent("test\uD799")}},
			{"\\E000", []Token{tIdent("\uE000")}},
			{"te\\s\\t", []Token{tIdent("test")}},
			{"spaces\\ in\\\tident", []Token{tIdent("spaces in\tident")}},
			{"\\.\\,\\:\\!", []Token{tIdent(".,:!")}},
			{"\\\r", []Token{tDelim('\\'), tWS}},
			{"\\\f", []Token{tDelim('\\'), tWS}},
			{"\\\r\n", []Token{tDelim('\\'), tWS}},
			{"null\\\x00", []Token{tIdent("null" + fffd)}},
			{"null\\\x00\x00", []Token{tIdent("null" + fffd + fffd)}},
			{"null\\0", []Token{tIdent("null" + fffd)}},
			{"null\\0000", []Token{tIdent("null" + fffd)}},
			{"large\\110000", []Token{tIdent("large" + fffd)}},
			{"large\\23456a", []Token{tIdent("large" + fffd)}},
			{"surrogate\\D800", []Token{tIdent("surrogate" + fffd)}},
			{"surrogate\\0DABC", []Token{tIdent("surrogate" + fffd)}},
			{"\\00DFFFsurrogate", []Token{tIdent(fffd + "surrogate")}},
			{"\\10fFfF", []Token{tIdent("\U0010FFFF")}},
			{"\\10fFfF0", []Token{tIdent("\U0010FFFF0")}},
			{"\\10000000", []Token{tIdent("\U0010000000")}},
			{"eof\\", []Token{tIdent("eof" + fffd)}},
			{strings.Repeat("segment\\:", 400), []Token{tIdent(strings.Repeat("segment:", 400))}},
			{strings.Repeat("abcdefghijklmnop\\.", 2000), []Token{tIdent(strings.Repeat("abcdefghijklmnop.", 2000))}},
			{"abcdefghijklmnop\\:x", []Token{tIdent("abcdefghijklmnop:x")}},
			{"abcdefghijklmno\\:x", []Token{tIdent("abcdefghijklmno:x")}},
			{"abcdefghijklmnopq\\:x", []Token{tIdent("abcdefghijklmnopq:x")}},
			{"\\:abcdefghijklmnopqrstuvwxyz", []Token{tIdent(":abcdefghijklmnopqrstuvwxyz")}},
			{"caf\u00e9\\:x", []Token{tIdent("caf\u00e9:x")}},
			{"na\\:\u00efve", []Token{tIdent("na:\u00efve")}},
			// Blink: one ident each; U+2026 is not an ident code point (§4.2).
			{"a\\:\u2026b", []Token{tIdent("a:"), tDelim(0x2026), tIdent("b")}},
			{"a\\:\U0001F600b", []Token{tIdent("a:\U0001F600b")}},
			{"\u2026\\:a", []Token{tDelim(0x2026), tIdent(":a")}},
			{"a\\e9 b", []Token{tIdent("a\u00e9b")}},
			{"a\\2026 b", []Token{tIdent("a\u2026b")}},
			{"a\\:\\", []Token{tIdent("a:" + fffd)}},
			{"a\\:\\\n", []Token{tIdent("a:"), tDelim('\\'), tWS}},
			{"a\\:\x00b", []Token{tIdent("a:" + fffd + "b")}},
			{"a\\:b\\\x00", []Token{tIdent("a:b" + fffd)}},
		},
		"IdentToken": {
			{"simple-ident", []Token{tIdent("simple-ident")}},
			{"testing123", []Token{tIdent("testing123")}},
			{"hello!", []Token{tIdent("hello"), tDelim('!')}},
			{"world\x05", []Token{tIdent("world"), tDelim(5)}},
			{"_under score", []Token{tIdent("_under"), tWS, tIdent("score")}},
			{"-_underscore", []Token{tIdent("-_underscore")}},
			{"-text", []Token{tIdent("-text")}},
			{"-\\6d", []Token{tIdent("-m")}},
			{"--abc", []Token{tIdent("--abc")}},
			{"--", []Token{tIdent("--")}},
			{"--11", []Token{tIdent("--11")}},
			{"---", []Token{tIdent("---")}},
			{"\u2003", []Token{tDelim(0x2003)}}, // Blink: ident; spec §4.2: not an ident code point
			{"\u00A0", []Token{tDelim(0xA0)}},   // Blink: ident; spec §4.2: not an ident code point
			{"\u1234", []Token{tIdent("\u1234")}},
			{"\U00012345", []Token{tIdent("\U00012345")}},
			{"\x00", []Token{tIdent(fffd)}},
			{"-\x00", []Token{tIdent("-" + fffd)}},
			{"ab\x00c", []Token{tIdent("ab" + fffd + "c")}},
			// Lone surrogates (invalid UTF-8 in Go) filter to U+FFFD.
			{"\xed\xa0\x80", []Token{tIdent(fffd)}},
			{"foo\xed\xa0\x80", []Token{tIdent("foo" + fffd)}},
			{"\xed\xa0\x80foo", []Token{tIdent(fffd + "foo")}},
			{"\U00010000", []Token{tIdent("\U00010000")}},
			{"\U0001F600", []Token{tIdent("\U0001F600")}},
			{"foo\U0001F600", []Token{tIdent("foo\U0001F600")}},
			{"\U0010FFFF", []Token{tIdent("\U0010FFFF")}},
			{"abcdefghijklmnopqr\xed\xb0\x80suffix", []Token{tIdent("abcdefghijklmnopqr" + fffd + "suffix")}},
		},
		"FunctionToken": {
			{"scale(2)", []Token{tFunc("scale"), tNum(intT, 2, 0), tRParen}},
			{"foo-bar\\ baz(", []Token{tFunc("foo-bar baz")}},
			{"fun\\(ction(", []Token{tFunc("fun(ction")}},
			{"-foo(", []Token{tFunc("-foo")}},
			{"url(\"foo.gif\"", []Token{tFunc("url"), tStr("foo.gif")}},
			{"foo(  'bar.gif'", []Token{tFunc("foo"), tWS, tStr("bar.gif")}},
			{"url(  'bar.gif'", []Token{tFunc("url"), tWS, tStr("bar.gif")}}, // Blink drops the whitespace
		},
		"AtKeywordToken": {
			{"@at-keyword", []Token{tAt("at-keyword")}},
			{"@testing123", []Token{tAt("testing123")}},
			{"@hello!", []Token{tAt("hello"), tDelim('!')}},
			{"@-text", []Token{tAt("-text")}},
			{"@--abc", []Token{tAt("--abc")}},
			{"@--", []Token{tAt("--")}},
			{"@--11", []Token{tAt("--11")}},
			{"@---", []Token{tAt("---")}},
			{"@\\ ", []Token{tAt(" ")}},
			{"@-\\ ", []Token{tAt("- ")}},
			{"@-\x00", []Token{tAt("-" + fffd)}},
			{"@@", []Token{tDelim('@'), tDelim('@')}},
			{"@2", []Token{tDelim('@'), tNum(intT, 2, 0)}},
			{"@-1", []Token{tDelim('@'), tNum(intT, -1, '-')}},
		},
		"UrlToken": {
			{"url(foo.gif)", []Token{tURL("foo.gif")}},
			{"urL(https://example.com/cats.png)", []Token{tURL("https://example.com/cats.png")}},
			{"uRl(what-a.crazy^URL~this\\ is!)", []Token{tURL("what-a.crazy^URL~this is!")}},
			{"uRL(123#test)", []Token{tURL("123#test")}},
			{"Url(escapes\\ \\\"\\'\\)\\()", []Token{tURL("escapes \"')(")}},
			{"UrL(   whitespace   )", []Token{tURL("whitespace")}},
			{"URl( whitespace-eof ", []Token{tURL("whitespace-eof")}},
			{"URL(eof", []Token{tURL("eof")}},
			{"url(not/*a*/comment)", []Token{tURL("not/*a*/comment")}},
			{"urL()", []Token{tURL("")}},
			{"uRl(white space),", []Token{tBadURL, tComma}},
			{"Url(b(ad),", []Token{tBadURL, tComma}},
			{"uRl(ba'd):", []Token{tBadURL, tColon}},
			{"urL(b\"ad):", []Token{tBadURL, tColon}},
			{"uRl(b\"ad):", []Token{tBadURL, tColon}},
			{"Url(b\\\rad):", []Token{tBadURL, tColon}},
			{"url(b\\\nad):", []Token{tBadURL, tColon}},
			{"url(/*'bad')*/", []Token{tBadURL, tDelim('*'), tDelim('/')}},
			{"url(ba'd\\\\))", []Token{tBadURL, tRParen}},
		},
		"StringToken": {
			{"'text'", []Token{tStr("text")}},
			{"\"text\"", []Token{tStr("text")}},
			{"'testing, 123!'", []Token{tStr("testing, 123!")}},
			{"'es\\'ca\\\"pe'", []Token{tStr("es'ca\"pe")}},
			{"'\"quotes\"'", []Token{tStr("\"quotes\"")}},
			{"\"'quotes'\"", []Token{tStr("'quotes'")}},
			{"\"mismatch'", []Token{tStr("mismatch'")}},
			{"'text\x05\t\x0b'", []Token{tStr("text\x05\t\x0b")}},
			{"\"end on eof", []Token{tStr("end on eof")}},
			{"'esca\\\nped'", []Token{tStr("escaped")}},
			{"\"esc\\\faped\"", []Token{tStr("escaped")}},
			{"'new\\\rline'", []Token{tStr("newline")}},
			{"\"new\\\r\nline\"", []Token{tStr("newline")}},
			{"'bad\nstring", []Token{tBadString, tWS, tIdent("string")}},
			{"'bad\rstring", []Token{tBadString, tWS, tIdent("string")}},
			{"'bad\r\nstring", []Token{tBadString, tWS, tIdent("string")}},
			{"'bad\fstring", []Token{tBadString, tWS, tIdent("string")}},
			{"'\x00'", []Token{tStr(fffd)}},
			{"'hel\x00lo'", []Token{tStr("hel" + fffd + "lo")}},
			{"'h\\65l\x00lo'", []Token{tStr("hel" + fffd + "lo")}},
		},
		"HashToken": {
			{"#id-selector", []Token{tHashID("id-selector")}},
			{"#FF7700", []Token{tHashID("FF7700")}},
			{"#3377FF", []Token{tHash("3377FF")}},
			{"#\\ ", []Token{tHashID(" ")}},
			{"#\x00", []Token{tHashID(fffd)}},
			{"#-\x00", []Token{tHashID("-" + fffd)}},
			{"# ", []Token{tDelim('#'), tWS}},
			{"#\\\n", []Token{tDelim('#'), tDelim('\\'), tWS}},
			{"#\\\r\n", []Token{tDelim('#'), tDelim('\\'), tWS}},
			{"#!", []Token{tDelim('#'), tDelim('!')}},
		},
		"NumberToken": {
			{"10", []Token{tNum(intT, 10, 0)}},
			{"12.0", []Token{tNum(numT, 12, 0)}},
			{"+45.6", []Token{tNum(numT, 45.6, '+')}},
			{"-7", []Token{tNum(intT, -7, '-')}},
			{"010", []Token{tNum(intT, 10, 0)}},
			{"10e0", []Token{tNum(numT, 10, 0)}},
			{"12e3", []Token{tNum(numT, 12000, 0)}},
			{"3e+1", []Token{tNum(numT, 30, 0)}},
			{"12E-1", []Token{tNum(numT, 1.2, 0)}},
			{".7", []Token{tNum(numT, 0.7, 0)}},
			{"-.3", []Token{tNum(numT, -0.3, '-')}},
			{"+637.54e-2", []Token{tNum(numT, 6.3754, '+')}},
			{"-12.34E+2", []Token{tNum(numT, -1234, '-')}},
			{"+ 5", []Token{tDelim('+'), tWS, tNum(intT, 5, 0)}},
			{"-+12", []Token{tDelim('-'), tNum(intT, 12, '+')}},
			{"+-21", []Token{tDelim('+'), tNum(intT, -21, '-')}},
			{"++22", []Token{tDelim('+'), tNum(intT, 22, '+')}},
			{"13.", []Token{tNum(intT, 13, 0), tDelim('.')}},
			{"1.e2", []Token{tNum(intT, 1, 0), tDelim('.'), tIdent("e2")}},
			{"2e3.5", []Token{tNum(numT, 2000, 0), tNum(numT, 0.5, 0)}},
			{"2e3.", []Token{tNum(numT, 2000, 0), tDelim('.')}},
			{"1000000000000000000000000", []Token{tNum(intT, 1e24, 0)}},
		},
		"DimensionToken": {
			{"10px", []Token{tDim(intT, 10, "px")}},
			{"12.0em", []Token{tDim(numT, 12, "em")}},
			{"-12.0em", []Token{tDim(numT, -12, "em")}},
			{"+45.6__qem", []Token{tDim(numT, 45.6, "__qem")}},
			{"5e", []Token{tDim(intT, 5, "e")}},
			{"5px-2px", []Token{tDim(intT, 5, "px-2px")}},
			{"5e-", []Token{tDim(intT, 5, "e-")}},
			{"5\\ ", []Token{tDim(intT, 5, " ")}},
			{"40\\70\\78", []Token{tDim(intT, 40, "px")}},
			{"4e3e2", []Token{tDim(numT, 4000, "e2")}},
			{"0x10px", []Token{tDim(intT, 0, "x10px")}},
			{"4unit ", []Token{tDim(intT, 4, "unit"), tWS}},
			{"1-\x00", []Token{tDim(intT, 1, "-"+fffd)}},
			{"5e+", []Token{tDim(intT, 5, "e"), tDelim('+')}},
			{"2e.5", []Token{tDim(intT, 2, "e"), tNum(numT, 0.5, 0)}},
			{"2e+.5", []Token{tDim(intT, 2, "e"), tNum(numT, 0.5, '+')}},
		},
		"PercentageToken": {
			{"10%", []Token{tPct(10)}},
			{"+12.0%", []Token{tPct(12)}},
			{"-48.99%", []Token{tPct(-48.99)}},
			{"6e-1%", []Token{tPct(0.6)}},
			{"5%%", []Token{tPct(5), tDelim('%')}},
		},
		"UnicodeRangeTokenDisabled": {
			{"u+z", []Token{tIdent("u"), tDelim('+'), tIdent("z")}},
			{"u+", []Token{tIdent("u"), tDelim('+')}},
			{"u+-543", []Token{tIdent("u"), tDelim('+'), tNum(intT, -543, '-')}},
			{"u+012345", []Token{tIdent("u"), tNum(intT, 12345, '+')}},
			{"u+a", []Token{tIdent("u"), tDelim('+'), tIdent("a")}},
		},
		"CommentToken": {
			{"/*comment*/a", []Token{tIdent("a")}},
			{"/**\\2f**//", []Token{tDelim('/')}},
			{"/**y*a*y**/ ", []Token{tWS}},
			{",/* \n :) \n */)", []Token{tComma, tRParen}},
			{":/*/*/", []Token{tColon}},
			{"/**/*", []Token{tDelim('*')}},
			{";/******", []Token{tSemi}},
		},
	}
	for name, cases := range groups {
		checkTokens(t, name, cases, false)
	}

	checkTokens(t, "UnicodeRangeToken", []tokCase{
		{"u+012345-123456", []Token{tUR(0x012345, 0x123456)}},
		{"U+1234-2345", []Token{tUR(0x1234, 0x2345)}},
		{"u+222-111", []Token{tUR(0x222, 0x111)}},
		{"U+CafE-d00D", []Token{tUR(0xcafe, 0xd00d)}},
		{"U+2??", []Token{tUR(0x200, 0x2ff)}},
		{"U+ab12??", []Token{tUR(0xab1200, 0xab12ff)}},
		{"u+??????", []Token{tUR(0, 0xffffff)}},
		{"u+??", []Token{tUR(0, 0xff)}},
		{"u+222+111", []Token{tUR(0x222, 0x222), tNum(intT, 111, '+')}},
		{"u+12345678", []Token{tUR(0x123456, 0x123456), tNum(intT, 78, 0)}},
		{"u+123-12345678", []Token{tUR(0x123, 0x123456), tNum(intT, 78, 0)}},
		{"u+cake", []Token{tUR(0xca, 0xca), tIdent("ke")}},
		{"u+1234-gggg", []Token{tUR(0x1234, 0x1234), tIdent("-gggg")}},
		{"U+ab12???", []Token{tUR(0xab1200, 0xab12ff), tDelim('?')}},
		{"u+a1?-123", []Token{tUR(0xa10, 0xa1f), tNum(intT, -123, '-')}},
		{"u+1??4", []Token{tUR(0x100, 0x1ff), tNum(intT, 4, 0)}},
		{"u+z", []Token{tIdent("u"), tDelim('+'), tIdent("z")}},
		{"u+", []Token{tIdent("u"), tDelim('+')}},
		{"u+-543", []Token{tIdent("u"), tDelim('+'), tNum(intT, -543, '-')}},
		{"u+a", []Token{tUR(0xa, 0xa)}},
	}, true)

	// Blink: many escaped names in one stream.
	n := 0
	for _, tok := range Tokenize(strings.Repeat(".w-\\[24px\\] ", 3000)) {
		if tok.Type == Ident {
			if tok.Value != "w-[24px]" {
				t.Fatalf("escaped name = %q", tok.Value)
			}
			n++
		}
	}
	if n != 3000 {
		t.Fatalf("escaped names: %d, want 3000", n)
	}
}
