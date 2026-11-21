package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// css-values-4 §6: a bare number is a <length> only when it is 0;
// §6.2.1: the absolute units; §10.3: clamp() = max(MIN, min(VAL, MAX)).
func TestP1LengthParsing(t *testing.T) {
	for _, c := range []struct {
		in   string
		want float32
		ok   bool
	}{
		{"0", 0, true}, {"-0", 0, true}, {"0.0", 0, true},
		{"20", 0, false}, {"1.5", 0, false},
		{"1in", 96, true}, {"2.54cm", 96, true}, {"25.4mm", 96, true},
		{"101.6q", 96, true}, {"72pt", 96, true}, {"6pc", 96, true},
		{"calc(2 * 8px)", 16, true}, // a number operand inside calc() still works
		{"clamp(30px, 10px, 20px)", 30, true},
		{"clamp(5px, 50px, 20px)", 20, true},
		{"2em", 0, true}, // em of font-size 0 (css-fonts-4 §2.5) is 0
	} {
		got, ok := parseLength(c.in, 0, 0)
		if ok != c.ok || ok && absf(got-c.want) > 0.01 {
			t.Errorf("parseLength(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// css-values-4 §6.1.1: rem is the root font size wherever it appears;
// only strings and url() are opaque.
func TestP1RemOutsideStrings(t *testing.T) {
	for in, want := range map[string]string{
		`1rem "Inter", serif`:         `20px "Inter", serif`,
		`url(a-2rem.png) 1rem`:        `url(a-2rem.png) 20px`,
		`'x 3rem' 2rem`:               `'x 3rem' 40px`,
		`italic 2rem/1.5 "A\"1rem"`:   `italic 40px/1.5 "A\"1rem"`,
		`calc(1rem + url-like-ident)`: `calc(20px + url-like-ident)`,
	} {
		if got := resolveRemUnits(in, 20); got != want {
			t.Errorf("resolveRemUnits(%q) = %q, want %q", in, got, want)
		}
	}
}

// css-align-3 §5.3, §6.3, §6.4: place-* set align then justify; a lone
// value is copied, except place-content's baseline (justify: start).
func TestP1PlaceShorthands(t *testing.T) {
	for _, c := range []struct {
		decl, align, justify, alignWant, justifyWant string
	}{
		{"place-items: center", "align-items", "justify-items", "center", "center"},
		{"place-items: start end", "align-items", "justify-items", "start", "end"},
		{"place-items: first baseline legacy left", "align-items", "justify-items", "first baseline", "legacy left"},
		{"place-self: end safe center", "align-self", "justify-self", "end", "safe center"},
		{"place-content: space-between", "align-content", "justify-content", "space-between", "space-between"},
		{"place-content: baseline", "align-content", "justify-content", "baseline", "start"},
		{"place-items: center; align-items: end", "align-items", "justify-items", "end", "center"},
	} {
		cs := p1Style(t, "#a { display: grid; "+c.decl+" }", `<div id="a"></div>`, "a")
		if got := cs.raw[c.align]; got != c.alignWant {
			t.Errorf("%s: %s = %q, want %q", c.decl, c.align, got, c.alignWant)
		}
		if got := cs.raw[c.justify]; got != c.justifyWant {
			t.Errorf("%s: %s = %q, want %q", c.decl, c.justify, got, c.justifyWant)
		}
	}
	// The shorthand evicts an earlier longhand.
	cs := p1Style(t, "#a { display: grid; align-items: end; place-items: center }", `<div id="a"></div>`, "a")
	if cs.AlignItems != qui.AlignCenter {
		t.Errorf("align-items then place-items: AlignItems %v, want center", cs.AlignItems)
	}
	// Invalid: three values.
	cs = p1Style(t, "#a { display: grid; place-items: start end center }", `<div id="a"></div>`, "a")
	if _, ok := cs.raw["align-items"]; ok {
		t.Errorf("place-items with three values must be invalid, got align-items %q", cs.raw["align-items"])
	}
}

// css-text-3 §8.1: a percentage text-indent refers to the containing
// block's width, resolved at layout.
func TestP1TextIndentPercent(t *testing.T) {
	cs := p1Style(t, `#a { text-indent: calc(10% + 4px); width: 300px }`, `<div id="a">some text</div>`, "a")
	if cs.TextIndent != 4 || absf(cs.TextIndentPct-0.1) > 1e-6 {
		t.Errorf("text-indent = %vpx + %v, want 4px + 0.1", cs.TextIndent, cs.TextIndentPct)
	}
	p := qui.ParagraphStyle{FirstIndent: 4, FirstIndentPercent: 0.1}
	if got := p.LayoutOptions(300).FirstIndent; got != 34 {
		t.Errorf("FirstIndent at 300px = %v, want 34", got)
	}
	if got := p.LayoutOptions(0).FirstIndent; got != 4 {
		t.Errorf("FirstIndent unbounded = %v, want 4 (the percentage is 0)", got)
	}
}

// css-fonts-4 §2.5: font-size 0 is a real size, not the text layer's
// "unspecified" default.
func TestP1FontSizeZeroText(t *testing.T) {
	cs := p1Style(t, `#a { font-size: 0 }`, `<div id="a">some text</div>`, "a")
	f := fontFrom(cs)
	if f.Size <= 0 || f.Size > 0.01 {
		t.Fatalf("font for font-size 0 has size %v, want a positive size far below a pixel", f.Size)
	}
	l := qui.BuildTextLayout("some text", f, qui.TextLayoutOptions{})
	if l.Width > 0.1 || l.Height > 0.1 {
		t.Errorf("text at font-size 0 lays out %vx%vpx, want ~0", l.Width, l.Height)
	}
}
