package cssprops

import "testing"

type vcase struct {
	prop, value string
	want        Status
}

func runCases(t *testing.T, cases []vcase) {
	t.Helper()
	for _, c := range cases {
		r := ValidateString(c.prop, c.value)
		if r.Status != c.want {
			t.Errorf("%s: %s -> %v (err %v), want %v", c.prop, c.value, r.Status, r.Err, c.want)
		}
	}
}

// TestTrickyGrammars exercises the grammars the RFC names: layered lists
// with a distinct final layer, || with optional slash groups, ASCII-art
// templates, and multi-value shorthands.
func TestTrickyGrammars(t *testing.T) {
	runCases(t, []vcase{
		// background: <bg-layer>#? , <final-bg-layer>; only the last layer
		// may carry a color; position / size order.
		{"background", "red", Valid},
		{"background", "url(a.png) no-repeat center / cover, red", Valid},
		{"background", "red, url(a.png)", Invalid},
		{"background", "center / 50% auto padding-box content-box fixed", Valid},
		{"background", "/ cover", Invalid},
		{"background", "url(a.png) url(b.png)", Invalid},
		{"background", "linear-gradient(to right, red 10%, blue), none", Valid},
		{"background", "", Invalid},

		// font: optional style/variant/weight/width in any order, then
		// size [/ line-height] family; or a system font keyword.
		{"font", "12px serif", Valid},
		{"font", "italic small-caps bold condensed 12px/1.5 \"Helvetica Neue\", Arial, sans-serif", Valid},
		{"font", "bold italic 1em/normal Georgia", Valid},
		{"font", "caption", Valid},
		{"font", "12px", Invalid},
		{"font", "serif 12px", Invalid},
		{"font", "12px/ serif", Invalid},
		{"font", "bold bold 12px serif", Invalid},

		// grid-template: none | rows / columns | ASCII art.
		{"grid-template", "none", Valid},
		{"grid-template", "auto 1fr / 100px repeat(2, 1fr)", Valid},
		{"grid-template", "[header-top] \"a a a\" [header-bottom] [main-top] \"b b b\" 1fr [main-bottom] / auto 1fr auto", Valid},
		{"grid-template", "\"a\" \"b\" / repeat(auto-fill, 10px)", Invalid}, // no auto-repeat after ASCII art
		{"grid-template", "\"a\" 10px 20px", Invalid},
		{"grid-template", "/ 10px", Invalid},

		// transition: <single-transition>#; "none" only alone in a layer.
		{"transition", "opacity 1s ease-in 0.5s, transform 2s", Valid},
		{"transition", "all 0s", Valid},
		{"transition", "none", Valid},
		{"transition", "1s 2s 3s", Invalid},
		{"transition", "opacity 1s, none 2s", Valid},
		{"transition", "-1s", Invalid},
		{"transition", "opacity 1s,", Invalid},

		// box-shadow: <shadow>#: color and inset anywhere, 2-4 lengths
		// with a non-negative blur.
		{"box-shadow", "1px 2px", Valid},
		{"box-shadow", "inset 1px 2px 3px 4px red, 0 0 blue", Valid},
		{"box-shadow", "red 1px 2px inset", Valid},
		{"box-shadow", "1px 2px -3px", Invalid},
		{"box-shadow", "1px", Invalid},
		{"box-shadow", "none", Valid},
		{"box-shadow", "none, 1px 1px", Invalid},
		{"box-shadow", "1px 2px 3px 4px 5px", Invalid},

		// border-radius: 1-4 non-negative radii, optionally / 1-4 more.
		{"border-radius", "10px", Valid},
		{"border-radius", "10px 5% / 20px 30px 40px", Valid},
		{"border-radius", "1px 2px 3px 4px 5px", Invalid},
		{"border-radius", "-1px", Invalid},
		{"border-radius", "10px /", Invalid},

		// place-items: <'align-items'> <'justify-items'>?
		{"place-items", "center", Valid},
		{"place-items", "first baseline legacy left", Valid},
		{"place-items", "start end", Valid},
		{"place-items", "center center center", Invalid},
		{"place-items", "legacy", Invalid}, // legacy is justify-items only
	})
}

// TestCommaRules checks css-values-4 §2.6 comma omission.
func TestCommaRules(t *testing.T) {
	g, err := ParseGrammar("f( <number>#{3} , <number>? )")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"f(1, 2, 3)", true},
		{"f(1, 2, 3, 4)", true},
		{"f(1, 2, 3,)", false}, // trailing comma: the omitted term takes its comma
		{"f(1, 2)", false},
	} {
		ok, err := MatchGrammar(g, ParseComponentList(tc.in))
		if err != nil || ok != tc.want {
			t.Errorf("%s: got %v (%v), want %v", tc.in, ok, err, tc.want)
		}
	}
	// Leading optional term: "a? , b" matches "b" with no comma.
	g, _ = ParseGrammar("[ <ident>? , <number> ]")
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"x, 1", true}, {"1", true}, {", 1", false}, {"x 1", false},
	} {
		if ok, _ := MatchGrammar(g, ParseComponentList(tc.in)); ok != tc.want {
			t.Errorf("%s: got %v, want %v", tc.in, ok, tc.want)
		}
	}
}

// TestMathTypes checks css-values-4 §10.7 type checking.
func TestMathTypes(t *testing.T) {
	runCases(t, []vcase{
		{"width", "calc(100% - 10px)", Valid},
		{"width", "calc(10px * 2)", Valid},
		{"width", "calc(10px * 2px)", Invalid},     // length²
		{"width", "calc(10px + 2)", Invalid},       // length + number
		{"width", "calc(10px+2px)", Invalid},       // '+' needs whitespace
		{"width", "calc(10px / 2px * 3em)", Valid}, // typed division
		{"width", "min(10px, 5%, 2em)", Valid},
		{"width", "clamp(10px, 50%, 100px)", Valid},
		{"width", "max(10px, 1s)", Invalid},
		{"width", "calc((1px + 2px) * 3)", Valid},
		{"width", "round(up, 15px, 10px)", Valid},
		{"width", "calc(1px * sin(30deg))", Valid},
		{"width", "calc(1px * sin(30px))", Invalid},
		{"width", "calc(pi * 1px)", Valid},
		{"opacity", "calc(0.5 + 0.1)", Valid},
		{"opacity", "calc(50%)", Valid},
		{"opacity", "calc(0.5 + 10%)", Invalid}, // percentages do not resolve against numbers here
		{"z-index", "calc(1 + 2)", Valid},
		{"z-index", "calc(1px)", Invalid},
		{"border-top-width", "calc(10%)", Invalid}, // <length> without percentages
		{"transform", "rotate(calc(1turn / 4))", Valid},
		{"transform", "rotate(atan2(1px, 2px))", Valid},
		{"transition-duration", "calc(1s + 200ms)", Valid},
		{"line-height", "calc(1 + 1)", Valid},
		{"line-height", "calc(1px + 1)", Invalid},
		{"width", "calc(sibling-index() * 10px)", Valid},
	})
}

func TestSubstitutionAndKeywords(t *testing.T) {
	runCases(t, []vcase{
		{"color", "var(--x)", Pending},
		{"margin", "var(--a) 10px", Pending},
		{"color", "rgb(var(--r), 0, 0)", Pending},
		{"color", "var(x)", Invalid},
		{"color", "var(--x) )", Invalid},
		{"width", "env(safe-area-inset-left)", Pending},
		{"color", "inherit", CSSWide},
		{"color", "REVERT-LAYER", CSSWide},
		{"color", "inherit red", Invalid},
		{"--my-prop", " anything { goes } ", Valid},
		{"--my-prop", "a ) b", Invalid},
		{"no-such-property", "1px", Invalid},
		{"-webkit-box-shadow", "1px 1px red", Valid}, // alias
		{"animation-name", "none", Valid},
		{"animation-name", "default", Invalid}, // reserved <custom-ident>
		{"animation-name", "foo, bar", Valid},
		{"will-change", "all", Invalid},
		{"color", "rgb(from red r g b)", Valid},
		{"color", "rgb(from red h s l)", Invalid},
		{"color", "hsl(from red h s l / alpha)", Valid},
		{"color", "color-mix(in srgb, red 40%, blue)", Valid},
		{"color", "#abcd", Valid},
		{"color", "#abcde", Invalid},
		{"color", "ButtonFace", Valid},
		{"background-image", "light-dark(url(a.png), none)", Valid},
		{"background-image", "light-dark(red, blue)", Invalid},
		{"background-image", "light-dark(url(a.png), url(b.png))", Valid},
		{"clip", "rect(1px, 2px, auto, 4px)", Valid},
		{"clip-path", "circle(10% 20%)", Invalid},
		{"border-spacing", "-1px", Invalid},
	})
}
