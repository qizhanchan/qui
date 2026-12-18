package widgets

import (
	"fmt"
	"strings"
	"testing"

	. "github.com/qizhanchan/qui"
)

// InlineBox.buildLayout caches the shaped paragraph. These tests pin the
// cache-key logic: every input that changes the shaped result must still
// force a rebuild, or text silently renders with a stale layout.

func inlineWithText(text string) *InlineBox {
	b := NewInlineBox()
	b.AddText(text, Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	return b
}

// Re-measuring at the same width must be stable (this is the case the cache
// short-circuits — the result has to stay correct, not just fast).
func TestInlineLayoutCacheStableAcrossMeasures(t *testing.T) {
	b := inlineWithText("the quick brown fox jumps over the lazy dog")
	first := b.Measure(Size{W: 200})
	for i := 0; i < 5; i++ {
		if got := b.Measure(Size{W: 200}); got != first {
			t.Fatalf("measure %d = %+v, want the stable %+v", i, got, first)
		}
	}
}

// A different width must re-wrap.
func TestInlineLayoutCacheWidthChangeRebuilds(t *testing.T) {
	b := inlineWithText("the quick brown fox jumps over the lazy dog")
	narrow := b.Measure(Size{W: 80})
	wide := b.Measure(Size{W: 600})
	if narrow.H <= wide.H {
		t.Errorf("narrow height %v should exceed wide height %v (no re-wrap?)", narrow.H, wide.H)
	}
	// Back to the original width reproduces the original result.
	if again := b.Measure(Size{W: 80}); again != narrow {
		t.Errorf("re-measuring at 80 = %+v, want %+v", again, narrow)
	}
}

// New content must rebuild, at the same width.
func TestInlineLayoutCacheContentChangeRebuilds(t *testing.T) {
	b := inlineWithText("short")
	before := b.Measure(Size{W: 300})
	b.AddText(" plus considerably more text appended after the fact",
		Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	after := b.Measure(Size{W: 300})
	if after.W <= before.W {
		t.Errorf("appending text did not widen the layout: %v → %v", before.W, after.W)
	}

	b.Clear()
	b.AddText("short", Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	if cleared := b.Measure(Size{W: 300}); cleared != before {
		t.Errorf("after Clear + re-add, measure = %+v, want %+v", cleared, before)
	}
}

// Option and font changes are part of the key: they must rebuild even though
// content and width are untouched.
func TestInlineLayoutCacheOptionChangesRebuild(t *testing.T) {
	text := "the quick brown fox jumps over the lazy dog"

	// Wrap off → single line, so taller-when-wrapped must collapse.
	b := inlineWithText(text)
	wrapped := b.Measure(Size{W: 80})
	b.Wrap = false
	if unwrapped := b.Measure(Size{W: 80}); unwrapped.H >= wrapped.H {
		t.Errorf("turning Wrap off did not rebuild: H %v → %v", wrapped.H, unwrapped.H)
	}

	// Base font size. It sizes EMPTY lines (see InlineLayoutOptions.BaseFont),
	// so a box of blank lines is what exercises it — a text-bearing line takes
	// its height from the run's own font.
	b2 := NewInlineBox()
	b2.AddBreak()
	b2.AddBreak()
	b2.Style().Font = Font{Size: 12}
	small := b2.Measure(Size{W: 400})
	b2.Style().Font = Font{Size: 40}
	if big := b2.Measure(Size{W: 400}); big.H <= small.H {
		t.Errorf("growing the base font did not rebuild: H %v → %v", small.H, big.H)
	}

	// line-height multiplier.
	b3 := inlineWithText(text)
	normal := b3.Measure(Size{W: 400})
	b3.LineHeightScale = 3
	if loose := b3.Measure(Size{W: 400}); loose.H <= normal.H {
		t.Errorf("line-height change did not rebuild: H %v → %v", normal.H, loose.H)
	}

	// Long-word breaking changes the wrapped width of an unbreakable run.
	b4 := NewInlineBox()
	b4.AddText(strings.Repeat("x", 120), Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	overflowing := b4.Measure(Size{W: 60})
	b4.BreakLongWords = true
	if broken := b4.Measure(Size{W: 60}); broken.W >= overflowing.W {
		t.Errorf("BreakLongWords did not rebuild: W %v → %v", overflowing.W, broken.W)
	}
}

// BenchmarkInlineRemeasure is the scroll-path cost: layout engines call
// Measure on every child of every relayout, and a ScrollView re-lays out its
// whole content on each scroll event. Before the cache this re-ran harfbuzz
// shaping every time (~175 µs per paragraph); it should now be a key compare.
func BenchmarkInlineRemeasure(b *testing.B) {
	box := NewInlineBox()
	for i := 0; i < 8; i++ {
		box.AddText(fmt.Sprintf("fragment %d with a few words of prose ", i),
			Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	}
	box.Measure(Size{W: 400})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		box.Measure(Size{W: 400})
	}
}

// Measured at widths it fits in, a run answers its max-content size
// without shaping again — and the answer is the one a full layout gives,
// whatever the alignment: the run's content width, never the offset a
// centred or end-aligned line gets inside a wider slot.
func TestInlineMeasureFitMatchesLayout(t *testing.T) {
	for _, align := range []TextAlign{TextAlignStart, TextAlignCenter, TextAlignEnd} {
		b := inlineWithText("short run")
		b.Wrap = true
		b.Align = align
		ref := inlineWithText("short run")
		ref.Wrap = true
		ref.Align = align
		for _, w := range []float32{1000, 400, 999, 30, 250, 1000, 61} {
			got := b.Measure(Size{W: w, H: 17})
			ref.buildLayout(w)
			want := Size{W: ref.layout.ContentWidth, H: ref.layout.Height}
			if got != want {
				t.Fatalf("align %v width %v: measured %+v, want %+v", align, w, got, want)
			}
		}
	}
	// An unwrapped run measured narrower than itself: the unbounded size.
	for _, align := range []TextAlign{TextAlignStart, TextAlignCenter, TextAlignEnd} {
		b := inlineWithText("a long unwrapped line of code")
		b.Align = align
		ref := inlineWithText("a long unwrapped line of code")
		ref.Align = align
		for _, w := range []float32{40, 90, 2000, 60} {
			got := b.Measure(Size{W: w})
			ref.buildLayout(w)
			if want := (Size{W: ref.layout.ContentWidth, H: ref.layout.Height}); got != want {
				t.Fatalf("nowrap align %v width %v: measured %+v, want %+v", align, w, got, want)
			}
		}
	}
	// A run holding an atomic box of a fixed size qualifies too.
	{
		mk := func() *InlineBox {
			b := inlineWithText("before ")
			lbl := NewLabel("boxed")
			b.AddBox(lbl, 0)
			b.AddText(" after", Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
			return b
		}
		b, ref := mk(), mk()
		for _, w := range []float32{30, 500, 70, 900} {
			got := b.Measure(Size{W: w})
			ref.buildLayout(w)
			if want := (Size{W: ref.layout.ContentWidth, H: ref.layout.Height}); got != want {
				t.Fatalf("boxed run width %v: measured %+v, want %+v", w, got, want)
			}
		}
	}
	// New content drops the memo.
	b := inlineWithText("short run")
	before := b.Measure(Size{W: 1000})
	b.AddText(" and a good deal more text", Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	if after := b.Measure(Size{W: 1000}); after.W <= before.W {
		t.Fatalf("width after AddText %v, want more than %v", after.W, before.W)
	}
}

func TestInlineIntrinsicProbePreservesPaintedLines(t *testing.T) {
	b := inlineWithText("alpha beta gamma delta epsilon zeta eta theta iota")
	b.Wrap = true
	b.Layout(Rect{W: 100, H: 200})
	before := b.LaidOut()
	b.Measure(Size{W: 1000})
	after := b.LaidOut()
	if len(before.Lines) != len(after.Lines) || before.Width != after.Width || before.Height != after.Height {
		t.Fatalf("intrinsic probe replaced painted lines: %d -> %d (height %.2f -> %.2f)", len(before.Lines), len(after.Lines), before.Height, after.Height)
	}
}

// The run's tokenization is kept across widths (InlineBox.tokens): every
// width lays out exactly as a fresh box does, long words split by the
// line loop included (its pieces must not land in the shared tokens), and
// a content change is seen at once.
func TestInlineTokenCacheMatchesFreshLayout(t *testing.T) {
	text := "useState(0); const nextSquares = squares.slice(); supercalifragilisticexpialidocious end"
	mk := func(pre bool) *InlineBox {
		b := inlineWithText(text)
		b.Wrap, b.BreakLongWords, b.PreserveWhitespace = true, true, pre
		return b
	}
	for _, pre := range []bool{false, true} {
		cached := mk(pre)
		for round := 0; round < 2; round++ {
			for _, w := range []float32{40, 75, 120, 300, 900, 40} {
				cached.haveLay, cached.haveFit = false, false // force a layout; tokens stay
				cached.probes = [len(cached.probes)]inlineProbe{}
				got := cached.Measure(Size{W: w})
				fresh := mk(pre)
				want := fresh.Measure(Size{W: w})
				if got != want {
					t.Fatalf("pre=%v round %d width %v: cached %+v, fresh %+v", pre, round, w, got, want)
				}
				cached.buildLayout(w) // Measure probes without fragments
				fresh.buildLayout(w)
				if a, b := cached.layout.Lines, fresh.layout.Lines; len(a) != len(b) {
					t.Fatalf("pre=%v width %v: %d lines, fresh %d", pre, w, len(a), len(b))
				}
			}
		}
		if mc := cached.MinContentWidth(); mc != mk(pre).MinContentWidth() {
			t.Fatalf("pre=%v: min-content %v differs", pre, mc)
		}
		// New content: the tokens are rebuilt.
		before := cached.Measure(Size{W: 2000})
		cached.AddText(" and a much longer tail that needs room", Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
		if after := cached.Measure(Size{W: 2000}); after.W <= before.W {
			t.Fatalf("pre=%v: width %v after appending text, was %v (stale tokens?)", pre, after.W, before.W)
		}
	}
}

// Measure, LastLineEnd and the intrinsic widths answer from memos across
// the widths a layout pass revisits; every answer matches a fresh box's,
// and a content change drops them.
func TestInlineProbeMemosMatchFreshBox(t *testing.T) {
	text := "Lift state up: the board passes squares and onSquareClick to each Square"
	mk := func() *InlineBox {
		b := inlineWithText(text)
		b.Wrap = true
		return b
	}
	b := mk()
	for round := 0; round < 3; round++ {
		for _, w := range []float32{844, 270, 720, 844, 120, 876, 270} {
			fresh := mk()
			if got, want := b.Measure(Size{W: w}), fresh.Measure(Size{W: w}); got != want {
				t.Fatalf("width %v: Measure %+v, fresh %+v", w, got, want)
			}
			gt, gr, gok := b.LastLineEnd(w)
			wt, wr, wok := mk().LastLineEnd(w)
			if gt != wt || gr != wr || gok != wok {
				t.Fatalf("width %v: LastLineEnd %v %v %v, fresh %v %v %v", w, gt, gr, gok, wt, wr, wok)
			}
		}
		if got, want := b.MinContentWidth(), mk().MinContentWidth(); got != want {
			t.Fatalf("min-content %v, fresh %v", got, want)
		}
		if got, want := b.MaxContentWidth(), mk().MaxContentWidth(); got != want {
			t.Fatalf("max-content %v, fresh %v", got, want)
		}
	}
	minW, maxW, h := b.MinContentWidth(), b.MaxContentWidth(), b.Measure(Size{W: 270}).H
	b.AddText(" supercalifragilisticexpialidocious and more words after it", Font{Size: 14}, Color{A: 1}, TextDecoration(0), "")
	if b.MinContentWidth() <= minW || b.MaxContentWidth() <= maxW || b.Measure(Size{W: 270}).H <= h {
		t.Fatalf("memos survived a content change: min %v max %v h %v", b.MinContentWidth(), b.MaxContentWidth(), b.Measure(Size{W: 270}).H)
	}
}
