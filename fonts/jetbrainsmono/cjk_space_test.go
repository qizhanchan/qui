package jetbrainsmono

import (
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/internal/typeset"
)

// A space next to CJK text is drawn from the primary (Latin) font, as in
// Chrome, so a line's shaped width equals the sum of its per-rune
// advances. Glued to the CJK run, each space took the CJK font's narrow
// space and an editor caret (positioned by summed advances) drifted right
// of the glyphs after every "中文 " on the line.
func TestSpaceAfterCJKUsesPrimaryFace(t *testing.T) {
	Use()
	if typeset.CJKFallback.Load() == nil {
		t.Skip("no system CJK font")
	}
	f := qui.Font{Size: 13}
	for _, s := range []string{"在 PR 描述里说明即可。", "中 文", "a 中 b", "中 文"} {
		var sum float32
		for _, r := range s {
			sum += qui.RuneAdvance(r, f)
		}
		w, _ := qui.TextMetrics(s, f)
		if d := w - sum; d > 0.05 || d < -0.05 {
			t.Errorf("%q: shaped width %.2f, summed advances %.2f", s, w, sum)
		}
	}
}
