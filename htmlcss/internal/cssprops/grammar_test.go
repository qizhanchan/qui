package cssprops

import "testing"

// TestParseGrammar checks precedence and multipliers (css-values-4 §2.3,
// §2.4) through the canonical rendering of the AST.
func TestParseGrammar(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		// Juxtaposition binds tighter than &&, && than ||, || than |.
		{"a b | c || d && e f", "[ [ a b ] | [ c || [ d && [ e f ] ] ] ]"},
		{"[ a | b ] c", "[ [ a | b ] c ]"},
		{"a?", "a?"},
		{"a*", "a*"},
		{"a+", "a+"},
		{"a#", "a#"},
		{"a{2}", "a{2}"},
		{"a{1,4}", "a{1,4}"},
		{"a{2,}", "a{2,}"},
		{"a#{3}", "a#{3}"},
		{"a#{1,4}", "a#{1,4}"},
		{"[ a b ]!", "[ a b ]!"},
		// Stacked multipliers wrap: "+#" is a comma list of space lists.
		{"<length>+#", "[ <length>+ ]#"},
		{"<length>#?", "[ <length># ]?"},
		{"<length [0,∞]>", "<length [0,∞]>"},
		{"<integer [-∞,-1]>", "<integer [-∞,-1]>"},
		{"<'margin-top'>{1,4}", "<'margin-top'>{1,4}"},
		{"rgb( <number>#{3} , <alpha-value>? )", "rgb( [ <number>#{3} , <alpha-value>? ] )"},
		{"'[' <custom-ident>* ']'", "'[' <custom-ident>* ']'"},
		{"a / b", "[ a / b ]"},
	} {
		g, err := ParseGrammar(tc.in)
		if err != nil {
			t.Errorf("ParseGrammar(%q): %v", tc.in, err)
			continue
		}
		if got := g.String(); got != tc.want {
			t.Errorf("ParseGrammar(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"[ a", "a ]", "a |", "f( a", "<length", "a{1,x}", "'{' a"} {
		if _, err := ParseGrammar(bad); err == nil {
			t.Errorf("ParseGrammar(%q) succeeded", bad)
		}
	}
}

func TestTokenize(t *testing.T) {
	vals := ParseComponentList(`url(a.png) "s" 10px 50% -.5e1 #fff calc(1px + 2%) [a b] /* c */ u\+ 1px/2px`)
	var kinds []Kind
	for _, v := range stripWS(vals) {
		kinds = append(kinds, v.Kind())
	}
	want := []Kind{KindURL, KindString, KindDimension, KindPercentage, KindNumber, KindHash,
		KindFunction, KindBlock, KindIdent, KindDimension, KindDelim, KindDimension}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("token %d kind %d, want %d", i, kinds[i], want[i])
		}
	}
	if n := stripWS(vals)[4].Number(); n != -5 {
		t.Errorf("-.5e1 = %v", n)
	}
	if v := stripWS(vals)[8].Text(); v != "u+" {
		t.Errorf("escaped ident = %q", v)
	}
}
