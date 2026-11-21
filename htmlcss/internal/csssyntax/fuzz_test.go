package csssyntax

import (
	"testing"
)

var fuzzSeeds = []string{
	"", "a{b:c}", "@media (min-width: 1px) { .a > b:hover { color: red !important } }",
	"url(a b) url( 'x' ) u+a?? 1e3px 1\\65 3 #1 #-a <!-- --> \\\n 'bad\nstring",
	".a{color:red; .b{x:y} color:blue; --v: { a ] }; @x; &:hover{}}",
	"1/**/px", "-\\31 x", "#\\0", "\x00\xed\xa0\x80\r\n\f", "a(b[c{d", "}}}]])))",
	"\\", "@\\", "u+1??4", "+.5e-3%", "--x:hover{} --y: a!important;",
	"1e999 -1e999 0.000000000000000000000001", "<!--<!", "1 . 5 +.5 /*/",
}

// FuzzTokenize: the tokenizer never panics, spans tile the source, and
// serialization round-trips (css-syntax-3 §9: re-tokenizing the
// serialization yields the same tokens, whitespace runs aside).
func FuzzTokenize(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		src := Preprocess(s)
		if Preprocess(src) != src {
			t.Fatalf("Preprocess not idempotent on %q", s)
		}
		toks := Tokenize(s)
		pos := int32(0)
		for _, tok := range toks {
			if tok.Start < pos || tok.End < tok.Start || int(tok.End) > len(src) {
				t.Fatalf("bad span %d-%d after %d in %q", tok.Start, tok.End, pos, src)
			}
			pos = tok.End
		}
		out := SerializeTokens(toks)
		again := Tokenize(out)
		if !sameTokens(toks, again) {
			t.Fatalf("round trip of %q via %q:\n%s\n%s", s, out, describe(toks), describe(again))
		}
		// The unicode-range mode must not panic either.
		tk := NewTokenizer(s)
		tk.UnicodeRanges = true
		for tk.Next().Type != EOF {
		}
	})
}

// FuzzParse: the parser entry points never panic, and a list of component
// values survives serialize + re-parse with the same tree shape.
func FuzzParse(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ParseStylesheet(s, nil)
		ParseDeclarationList(s, nil)
		ParseBlockContents(s, nil)
		_, _ = ParseRule(s, nil)
		_, _ = ParseDeclaration(s, nil)
		_, _ = ParseComponentValue(s)
		ParseCommaSeparatedComponentValues(s)
		vs := ParseComponentValues(s)
		out := SerializeComponentValues(vs)
		if !sameTree(vs, ParseComponentValues(out)) {
			t.Fatalf("component values of %q do not round-trip via %q", s, out)
		}
	})
}

func sameTree(a, b []ComponentValue) bool {
	a, b = collapseCVWS(a), collapseCVWS(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameTokens([]Token{a[i].Token}, []Token{b[i].Token}) {
			return false
		}
		if !sameTree(a[i].Children, b[i].Children) {
			return false
		}
	}
	return true
}

func collapseCVWS(vs []ComponentValue) []ComponentValue {
	out := vs[:0:0]
	for _, v := range vs {
		if v.Type == Whitespace && len(out) > 0 && out[len(out)-1].Type == Whitespace {
			continue
		}
		out = append(out, v)
	}
	return out
}
