package csssyntax

import (
	"fmt"
	"strings"
	"testing"
)

// Ports of WPT css/css-syntax/ testharness tests, restated at the token and
// rule-tree level (the originals observe the same facts through the CSSOM).
// Parser-level ports (cdc-vs-ident-tokens, charset-is-not-a-rule,
// custom-property-rule-ambiguity, invalid-nested-rules,
// at-rule-in-declaration-list, declarations-trim-whitespace,
// parse-invalid-input, var-with-blocks, escaped-eof's declarations) live
// in parser_test.go next to the algorithm they exercise.

// input-preprocessing.html: NULL and surrogates become U+FFFD.
func TestWPTInputPreprocessing(t *testing.T) {
	const s = "\xed\xa0\x80" // U+D800 as it arrives from a DOMString
	cases := []struct{ in, want string }{
		{"foo\x00", "foo�"},
		{"f\x00oo", "f�oo"},
		{"\x00foo", "�foo"},
		{"\x00", "�"},
		{"\x00\x00\x00", "���"},
		{"foo" + s, "foo�"},
		{"f" + s + "oo", "f�oo"},
		{s + "foo", "�foo"},
		{s, "�"},
		{s + s + s, "���"},
	}
	for _, c := range cases {
		checkTokens(t, "input-preprocessing", []tokCase{{c.in, []Token{tIdent(c.want)}}}, false)
	}
}

// escaped-eof.html (token half): an escaped EOF is U+FFFD in names and
// urls, makes a hash "id", and is dropped in strings.
func TestWPTEscapedEOF(t *testing.T) {
	checkTokens(t, "escaped-eof", []tokCase{
		{"#123", []Token{tHash("123")}}, // not "id": invalid as a selector
		{"#foo\\", []Token{tHashID("foo�")}},
		{"foo\\", []Token{tIdent("foo�")}},
		{"1foo\\", []Token{tDim(intT, 1, "foo�")}},
		{"url(foo\\", []Token{tURL("foo�")}},
		{"\"foo\\", []Token{tStr("foo")}},
	}, false)
}

// ident-three-code-points.html: which hashes are ID selectors.
func TestWPTIdentThreeCodePoints(t *testing.T) {
	checkTokens(t, "ident-three-code-points", []tokCase{
		{"#1", []Token{tHash("1")}},
		{"#-2", []Token{tHash("-2")}},
		{"#--3", []Token{tHashID("--3")}},
		{"#---4", []Token{tHashID("---4")}},
		{"#a", []Token{tHashID("a")}},
		{"#-b", []Token{tHashID("-b")}},
		{"#--c", []Token{tHashID("--c")}},
		{"#---d", []Token{tHashID("---d")}},
	}, false)
}

// inclusive-ranges.html: digits are 0–9; non-printables 1–8, B, E–1F and 7F
// are not ident code points.
func TestWPTInclusiveRanges(t *testing.T) {
	for i := 0; i <= 9; i++ {
		checkTokens(t, "digit", []tokCase{{fmt.Sprint(i), []Token{tNum(intT, float64(i), 0)}}}, false)
	}
	var np []rune
	for r := rune(1); r <= 8; r++ {
		np = append(np, r)
	}
	np = append(np, 0xb)
	for r := rune(0xe); r <= 0x1f; r++ {
		np = append(np, r)
	}
	np = append(np, 0x7f)
	for _, r := range np {
		checkTokens(t, "non-printable", []tokCase{{"foo" + string(r), []Token{tIdent("foo"), tDelim(r)}}}, false)
	}
}

// whitespace.html: CSS whitespace is exactly TAB, LF, FF, CR and SPACE.
func TestWPTWhitespace(t *testing.T) {
	for _, r := range []rune{0x9, 0xa, 0xc, 0xd, 0x20} {
		checkTokens(t, "whitespace", []tokCase{{".a" + string(r) + "b", []Token{tDelim('.'), tIdent("a"), tWS, tIdent("b")}}}, false)
	}
	for _, r := range []rune{0xb, 0x85, 0xa0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004,
		0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200a, 0x2928, 0x2029, 0x202f, 0x205f,
		0x3000, 0x180e, 0x200b, 0x200c, 0x200d, 0x2060, 0xfeff} {
		for _, tok := range Tokenize(".a" + string(r) + "b") {
			if tok.Type == Whitespace {
				t.Errorf("U+%04X tokenized as whitespace", r)
			}
		}
	}
}

// non-ascii-codepoints.html: the "non-ASCII ident code point" ranges, their
// midpoints and the code points just outside them.
func TestWPTNonASCIICodepoints(t *testing.T) {
	ranges := [][2]rune{
		{0xb7, 0xb7}, {0xc0, 0xd6}, {0xd8, 0xf6}, {0xf8, 0x37d}, {0x37f, 0x1fff},
		{0x200c, 0x200d}, {0x203f, 0x2040}, {0x2070, 0x218f}, {0x2c00, 0x2fef},
		{0x3001, 0xd7ff}, {0xf900, 0xfdcf}, {0xfdf0, 0xfffd}, {0x10000, 0x1ffff},
	}
	valid := func(r rune) bool {
		ts := Tokenize("f" + string(r) + "oo")
		return len(ts) == 1 && ts[0].Type == Ident
	}
	// Surrogates cannot be written into a Go string as code points; the
	// WPT skips everything above U+1FFFF.
	invalid := func(r rune) {
		if r >= 0xd800 && r <= 0xdfff || r > 0x1ffff {
			return
		}
		if valid(r) {
			t.Errorf("U+%X accepted", r)
		}
	}
	invalid(0x80)
	for _, rg := range ranges {
		for _, r := range []rune{rg[0], (rg[0] + rg[1]) / 2, rg[1]} {
			if !valid(r) {
				t.Errorf("U+%X rejected", r)
			}
		}
		invalid(rg[0] - 1)
		invalid(rg[1] + 1)
	}
}

// decimal-points-in-numbers.html.
func TestWPTDecimalPoints(t *testing.T) {
	checkTokens(t, "decimal-points", []tokCase{
		{"1.0", []Token{tNum(numT, 1, 0)}},
		{".1", []Token{tNum(numT, 0.1, 0)}},
		{"1.", []Token{tNum(intT, 1, 0), tDelim('.')}},
		{"1.0px", []Token{tDim(numT, 1, "px")}},
		{".1px", []Token{tDim(numT, 0.1, "px")}},
		{"1.px", []Token{tNum(intT, 1, 0), tDelim('.'), tIdent("px")}},
	}, false)
}

// url-whitespace-consumption.html and unclosed-url-at-eof.html.
func TestWPTURLs(t *testing.T) {
	checkTokens(t, "url-whitespace-consumption", []tokCase{
		{`url("foo")`, []Token{tFunc("url"), tStr("foo"), tRParen}},
		{`url( "foo")`, []Token{tFunc("url"), tWS, tStr("foo"), tRParen}},
		{`url("foo" )`, []Token{tFunc("url"), tStr("foo"), tWS, tRParen}},
	}, false)
	for _, in := range []string{`url("foo")`, `url( "foo")`, `url("foo" )`} {
		v, err := ParseComponentValue(in)
		if err != nil || !v.IsFunction("url") {
			t.Fatalf("%s: %v", in, err)
		}
		var args []ComponentValue
		for _, c := range v.Children {
			if c.Type != Whitespace {
				args = append(args, c)
			}
		}
		if len(args) != 1 || args[0].Type != String || args[0].Value != "foo" {
			t.Errorf("%s: args %s", in, describe(tokensOf(v.Children)))
		}
	}
	// unclosed-url-at-eof: same token as the closed form.
	for _, pair := range [][2]string{{"url(foo)", "url(foo"}, {"url()", "url("}} {
		a, b := Tokenize(pair[0]), Tokenize(pair[1])
		if len(a) != 1 || len(b) != 1 || a[0].Type != URL || !sameToken(a[0], b[0]) {
			t.Errorf("%s vs %s: %v / %v", pair[0], pair[1], a, b)
		}
	}
}

// unicode-range-selector.html: without the descriptor flag "u+a" is
// IDENT DELIM IDENT, a valid selector.
func TestWPTUnicodeRangeSelector(t *testing.T) {
	checkTokens(t, "unicode-range-selector", []tokCase{
		{"u+a", []Token{tIdent("u"), tDelim('+'), tIdent("a")}},
	}, false)
}

// urange-parsing.html: the cases without comments. The current
// css-syntax-3 re-tokenizes the unicode-range descriptor with unicode ranges
// allowed (§5.5.12), so a valid value is exactly one <unicode-range-token>
// whose range lies within U+0–U+10FFFF with start <= end (css-fonts-4
// §4.5). The comment-separated cases ("u/**/+/**/a/**/?") belonged to the
// old token-level <urange> grammar and do not produce a unicode-range token
// any more; they are not ported.
func TestWPTURangeParsing(t *testing.T) {
	parse := func(s string) (lo, hi rune, ok bool) {
		var tok []ComponentValue
		for _, v := range ParseUnicodeRangeValue(s) {
			if v.Type != Whitespace {
				tok = append(tok, v)
			}
		}
		if len(tok) != 1 || tok[0].Type != UnicodeRange {
			return 0, 0, false
		}
		lo, hi = tok[0].Range()
		return lo, hi, hi <= 0x10FFFF && lo <= hi
	}
	valid := map[string]string{
		"u+abc": "U+ABC", "U+abc": "U+ABC", "u+ABC": "U+ABC", "U+ABC": "U+ABC", "u+AbC": "U+ABC",
		"u+a": "U+A", "u+aa": "U+AA", "u+aaa": "U+AAA", "u+aaaa": "U+AAAA", "u+aaaaa": "U+AAAAA",
		"u+a?": "U+A0-AF", "u+a??": "U+A00-AFF", "u+a???": "U+A000-AFFF", "u+a????": "U+A0000-AFFFF",
		"u+0a": "U+A", "U+0a0": "U+A0", "u+0aaaaa": "U+AAAAA", "u+0a0000": "U+A0000",
		"u+00000a": "U+A", "u+0a????": "U+A0000-AFFFF", "u+1e9a": "U+1E9A",
		"u+0": "U+0", "u+00": "U+0", "u+000": "U+0", "u+0000": "U+0", "u+00000": "U+0", "u+000000": "U+0",
		"u+00000?": "U+0-F", "u+0?????": "U+0-FFFFF", "u+1e3": "U+1E3", "u+1e-20": "U+1E-20",
		"u+0-0a": "U+0-A", "u+000000-0aaaaa": "U+0-AAAAA", "u+0-1": "U+0-1",
		"u+000000-000001": "U+0-1", "u+0-10ffff": "U+0-10FFFF",
		"u+?": "U+0-F", "u+?????": "U+0-FFFFF",
	}
	for in, want := range valid {
		lo, hi, ok := parse(in)
		var wlo, whi rune
		w := strings.TrimPrefix(strings.ToUpper(want), "U+")
		if i := strings.IndexByte(w, '-'); i >= 0 {
			fmt.Sscanf(w[:i], "%X", &wlo)
			fmt.Sscanf(w[i+1:], "%X", &whi)
		} else {
			fmt.Sscanf(w, "%X", &wlo)
			whi = wlo
		}
		if !ok || lo != wlo || hi != whi {
			t.Errorf("%q => %X-%X ok=%v, want %s", in, lo, hi, ok, want)
		}
	}
	invalid := []string{
		"u+efg", "u+ abc", "u +abc", "u + abc", "U + a b c", "u+aaaaaaa",
		"u+aaaaaa?", "u+aaaaa??", "u+aaaa???", "u+aaa????", "u+aa?????", "u+a??????",
		"u+a?a", "u+aaaaaa", "u+a?????",
		"u+0aaaaaa", "u+0a00000", "u+0aaaaa0", "u+00000aa", "u+00000a0", "u+000000a",
		"u+0a?????", "u+00a????", "u+22222a",
		"u+0000000", "u+0?a", "u+000000?", "u+00000??", "u+0??????", "u+222222", "u+2?????",
		"u+0000000-0a", "u+0-0aaaaaa", "u+0-000000a", "u+0+0a", "u+0?-0a", "u+0-0a?",
		"u+222222-22222a", "u-0-1", "u-0+1", "u+0+1", "u+0000000-1", "u+0-0000001",
		"u+0-110000", "u+0-222222", "u+???????", "u+?a", "u+??????", "()U+123",
	}
	for _, in := range invalid {
		if lo, hi, ok := parse(in); ok {
			t.Errorf("%q accepted as %X-%X", in, lo, hi)
		}
	}
}

// serialize-consecutive-tokens.html: every pair in the §9 table needs a
// comment, and the result re-tokenizes to the two inputs' tokens.
func TestWPTSerializeConsecutiveTokens(t *testing.T) {
	pairs := [][2]string{
		{"foo", "bar"}, {"foo", "bar()"}, {"foo", "url(bar)"}, {"foo", "-"}, {"foo", "123"},
		{"foo", "123%"}, {"foo", "123em"}, {"foo", "-->"}, {"foo", "()"},
		{"@foo", "bar"}, {"@foo", "bar()"}, {"@foo", "url(bar)"}, {"@foo", "-"}, {"@foo", "123"},
		{"@foo", "123%"}, {"@foo", "123em"}, {"@foo", "-->"},
		{"#foo", "bar"}, {"#foo", "bar()"}, {"#foo", "url(bar)"}, {"#foo", "-"}, {"#foo", "123"},
		{"#foo", "123%"}, {"#foo", "123em"}, {"#foo", "-->"},
		{"123foo", "bar"}, {"123foo", "bar()"}, {"123foo", "url(bar)"}, {"123foo", "-"},
		{"123foo", "123"}, {"123foo", "123%"}, {"123foo", "123em"}, {"123foo", "-->"},
		{"#", "bar"}, {"#", "bar()"}, {"#", "url(bar)"}, {"#", "-"}, {"#", "123"}, {"#", "123%"}, {"#", "123em"},
		{"-", "bar"}, {"-", "bar()"}, {"-", "url(bar)"}, {"-", "-"}, {"-", "123"}, {"-", "123%"}, {"-", "123em"},
		{"123", "bar"}, {"123", "bar()"}, {"123", "url(bar)"}, {"123", "123"}, {"123", "123%"},
		{"123", "123em"}, {"123", "%"},
		{"@", "bar"}, {"@", "bar()"}, {"@", "url(bar)"}, {"@", "-"},
		{".", "123"}, {".", "123%"}, {".", "123em"},
		{"+", "123"}, {"+", "123%"}, {"+", "123em"},
		{"/", "*"},
	}
	for _, pr := range pairs {
		a, b := Tokenize(pr[0]), Tokenize(pr[1])
		all := append(append([]Token(nil), a...), b...)
		out := SerializeTokens(all)
		if !strings.HasPrefix(out, pr[0]) || !strings.HasSuffix(out, pr[1]) || out == pr[0]+pr[1] {
			t.Errorf("%q + %q serialized as %q", pr[0], pr[1], out)
		}
		if !sameTokens(Tokenize(out), all) {
			t.Errorf("%q + %q: %q re-tokenizes as %s", pr[0], pr[1], out, describe(Tokenize(out)))
		}
	}
}

// serialize-escape-identifiers.html (token half): names that need escapes
// survive a serialize/tokenize round trip.
func TestWPTSerializeEscapeIdentifiers(t *testing.T) {
	src := `@import 'abc' layer(\{\}); @counter-style abc\{\}oops {} @layer abc\;oops\!; @media \( {} @namespace abc\{\}oops "test"; @page abc\{\}def {}`
	a := Tokenize(src)
	out := SerializeTokens(a)
	if !sameTokens(Tokenize(out), a) {
		t.Errorf("round trip %q", out)
	}
	if got := dump(ParseStylesheet(out, nil).Rules); got != dump(ParseStylesheet(src, nil).Rules) {
		t.Errorf("rule trees differ:\n%s\n%s", got, dump(ParseStylesheet(src, nil).Rules))
	}
}

// sameTokens compares two token lists exactly (values, flags, numbers),
// treating runs of whitespace tokens as one.
func sameTokens(a, b []Token) bool {
	a, b = collapseWS(a), collapseWS(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Type != y.Type {
			return false
		}
		switch x.Type {
		case Number, Percentage, Dimension:
			if x.Num != y.Num || x.Flags&^FlagUnclosed != y.Flags&^FlagUnclosed || x.Unit() != y.Unit() {
				return false
			}
		case UnicodeRange:
			if x.Delim != y.Delim || x.Num != y.Num {
				return false
			}
		case Delim:
			if x.Delim != y.Delim {
				return false
			}
		case Hash:
			if x.Value != y.Value || x.IsID() != y.IsID() {
				return false
			}
		default:
			if x.Value != y.Value {
				return false
			}
		}
	}
	return true
}

func collapseWS(ts []Token) []Token {
	out := ts[:0:0]
	for _, t := range ts {
		if t.Type == Whitespace && len(out) > 0 && out[len(out)-1].Type == Whitespace {
			continue
		}
		out = append(out, t)
	}
	return out
}
