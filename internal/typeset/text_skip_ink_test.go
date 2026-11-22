package typeset

import (
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// TestInkGaps: a descender crosses the underline band, an x-height
// glyph does not.
func TestInkGaps(t *testing.T) {
	spec := gfx.Font{Size: 32}
	_, desc := FontVerticalMetrics(spec)
	y0, y1 := 100+desc*0.3, 100+desc*0.5
	if g := InkGaps("a", spec, 0, 100, y0, y1, 1); len(g) != 0 {
		t.Errorf("'a' gaps = %v, want none", g)
	}
	if g := InkGaps("y", spec, 0, 100, y0, y1, 1); len(g) == 0 {
		t.Error("'y' has no gap under its descender")
	}
	if got := splitByGaps(0, 10, [][2]float32{{2, 4}, {6, 7}}); len(got) != 3 || got[1] != [2]float32{4, 6} {
		t.Errorf("splitByGaps = %v", got)
	}
}
