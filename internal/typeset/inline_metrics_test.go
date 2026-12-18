package typeset

import (
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// MetricsOnly gives the full layout's sizes and line geometry for every
// kind of content placement handles: wrapping, justified and centred
// lines, styled spans that merge or not, atomic boxes and placeholders,
// tabs, preserved white space, right-to-left and mixed runs, padding.
// (BuildInlineLayout runs both under verifyInlineMetrics and panics on a
// difference; QUI_VERIFY_INLINE_METRICS=1 does the same for any test.)
func TestInlineMetricsOnlyMatchesFullLayout(t *testing.T) {
	was := verifyInlineMetrics
	verifyInlineMetrics = true
	defer func() { verifyInlineMetrics = was }()
	f := gfx.Font{Size: 14}
	bold := gfx.Font{Size: 14, Bold: true}
	big := gfx.Font{Size: 22}
	link := InlineItem{Text: "a link here", Font: f, Color: gfx.Color{B: 1, A: 1}, Href: "https://example.com/"}
	code := InlineItem{Text: "const nextSquares = squares.slice();", Font: gfx.Font{Size: 13, Family: "monospace"}, Color: gfx.ColorBlack, Background: gfx.Color{R: 0.9, G: 0.9, B: 0.9, A: 1}}
	box := InlineItem{Box: true, Size: gfx.Size{W: 30, H: 18}, BoxIndex: 0}
	hold := InlineItem{Box: true, Placeholder: true, BoxIndex: -1}
	runs := [][]InlineItem{
		{inlineText("The quick brown fox jumps over the lazy dog, again and again until the line wraps.", f)},
		{inlineText("Plain ", f), {Text: "bold", Font: bold, Color: gfx.ColorBlack}, inlineText(" then ", f), link, inlineText(", then ", f), code, inlineText(" end.", f)},
		{inlineText("Box", f), box, inlineText(" between words", f), hold, inlineText(" and a placeholder", f), {Text: "BIG", Font: big, Color: gfx.ColorBlack}},
		{inlineText("col\tcol2\tthird column\tx", f)},
		{inlineText("שלום עולם and English mixed مرحبا بالعالم text", f)},
		{inlineText("  leading and   inner   spaces\nsecond line\n", f)},
		{{Text: "padded", Font: f, Color: gfx.ColorBlack, Span: 1}, inlineText(" tail words to wrap around", f)},
	}
	for ri, items := range runs {
		for _, w := range []float32{0, 0.01, 40, 95, 180, 600} {
			for _, o := range []InlineLayoutOptions{
				{MaxWidth: w, Wrap: true},
				{MaxWidth: w, Wrap: true, Align: TextAlignJustify},
				{MaxWidth: w, Wrap: true, Align: TextAlignCenter},
				{MaxWidth: w, Wrap: true, PreserveWhitespace: true},
				{MaxWidth: w, Wrap: true, BreakLongWords: true},
				{MaxWidth: w, Wrap: true, Direction: TextDirectionRTL},
				{MaxWidth: w, Wrap: true, Balance: true},
				{MaxWidth: w},
			} {
				full := BuildInlineLayout(items, o) // panics on a difference
				m := o
				m.MetricsOnly = true
				if l := BuildInlineLayout(items, m); len(l.Lines) > 0 && l.Lines[0].Frags != nil {
					t.Fatalf("run %d: MetricsOnly built fragments", ri)
				}
				_ = full
			}
		}
	}
}
