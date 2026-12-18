package htmlcss

import "testing"

// CSS.supports and @supports share one evaluator (css-conditional-3
// §the-css-namespace): every answer here must equal the @supports one.
func TestCSSSupportsMatchesAtSupports(t *testing.T) {
	two := []struct {
		prop, value string
		want        bool
	}{
		{"display", "grid", true},
		{"color", "red", true},
		{"--foo", "blah", true},
		{"-moz-appearance", "none", false},
		{"-webkit-touch-callout", "none", false},
	}
	for _, c := range two {
		got := CSSSupports(c.prop, c.value)
		if got != c.want {
			t.Errorf("CSSSupports(%q, %q) = %v, want %v", c.prop, c.value, got, c.want)
		}
		if at := supportsMatches("(" + c.prop + ": " + c.value + ")"); at != got {
			t.Errorf("CSSSupports(%q, %q) = %v but @supports says %v", c.prop, c.value, got, at)
		}
	}

	one := []struct {
		cond string
		want bool
	}{
		{"(color: red)", true},
		{"color: red", true}, // step 2: retried wrapped in parentheses
		{"(color: red) and (color: blue)", true},
		{"(-moz-appearance: none)", false},
		{"not (-moz-appearance: none)", true},
		{"(display: grid) or (-moz-appearance: none)", true},
	}
	for _, c := range one {
		if got := CSSSupportsCondition(c.cond); got != c.want {
			t.Errorf("CSSSupportsCondition(%q) = %v, want %v", c.cond, got, c.want)
		}
	}
	// A parenthesised condition is answered exactly as @supports answers it.
	for _, c := range []string{"(color: red)", "(-moz-appearance: none)", "not (-moz-appearance: none)"} {
		if CSSSupportsCondition(c) != supportsMatches(c) {
			t.Errorf("CSSSupportsCondition(%q) disagrees with @supports", c)
		}
	}
}

// The two-argument form names exactly one declaration: a property that is
// not an identifier, or a value that would close the test's parentheses,
// is not a declaration and does not hold.
func TestCSSSupportsRejectsNonDeclarations(t *testing.T) {
	for _, c := range [][2]string{
		{"", "red"},
		{"color: red", "x"},
		{"color", "red) or (x: y"},
		{"color", "red; x"},
		{"color", "rgb(1, 2"},
		{"color", "a]"},
	} {
		if CSSSupports(c[0], c[1]) {
			t.Errorf("CSSSupports(%q, %q) = true, want false", c[0], c[1])
		}
	}
	for _, c := range [][2]string{
		{"background", "url(\"a;b)\")"},
		{"grid-template-areas", "'a b' 'c d'"},
		{"--x", "{ a; b }"},
	} {
		if !CSSSupports(c[0], c[1]) {
			t.Errorf("CSSSupports(%q, %q) = false, want true", c[0], c[1])
		}
	}
}
