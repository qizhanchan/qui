package typeset

import (
	"os"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// TestFontWeightMatchingOrder: a missing weight resolves by the
// css-fonts-4 §5.2 order, not by the nearest distance.
func TestFontWeightMatchingOrder(t *testing.T) {
	data, err := os.ReadFile("../../fonts/jetbrainsmono/ttf/JetBrainsMono-Regular.ttf")
	if err != nil {
		t.Skip(err)
	}
	const fam = "QUI Weight Match Test"
	for _, w := range []gfx.FontWeight{200, 450, 750} {
		if err := LoadFontVariantFromBytes(fam, w, false, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := LoadFontVariantFromBytes(fam, 300, true, data); err != nil {
		t.Fatal(err)
	}
	weightOf := func(spec gfx.Font) (gfx.FontWeight, bool) {
		FontCacheMu.Lock()
		defer FontCacheMu.Unlock()
		f := SelectPrimaryFontUnlocked(spec)
		for k, v := range FontVariants {
			if v == f && k.family == "qui weight match test" {
				return k.weight, k.italic
			}
		}
		return 0, false
	}
	cases := []struct {
		want   gfx.FontWeight
		italic bool
		got    gfx.FontWeight
		gotIt  bool
	}{
		{400, false, 450, false}, // 400–500: up to 500 first
		{500, false, 450, false}, // then below, descending
		{600, false, 750, false}, // > 500: heavier first (450 is nearer)
		{350, false, 200, false}, // < 400: lighter first (450 is nearer)
		{100, false, 200, false}, // nothing lighter: heavier ascending
		{800, false, 750, false}, // nothing heavier: lighter descending
		{700, true, 300, true},   // style before weight
	}
	for _, c := range cases {
		w, it := weightOf(gfx.Font{Family: fam, Size: 12, Weight: c.want, Italic: c.italic})
		if w != c.got || it != c.gotIt {
			t.Errorf("weight %d italic %v -> %d italic %v, want %d %v", c.want, c.italic, w, it, c.got, c.gotIt)
		}
	}
}
