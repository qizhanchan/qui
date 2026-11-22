package typeset

import (
	"golang.org/x/image/font/gofont/goregular"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// TestFontWidthMatching: css-fonts-4 §5.2 picks the width first — a
// range holding it, then narrower faces for a narrow request and wider
// ones for a wide request.
func TestFontWidthMatching(t *testing.T) {
	cases := []struct {
		want, lo, hi float32
		worse        float32 // a single-width face that must rank worse
	}{
		{75, 50, 50, 125},   // narrower beats wider for a narrow request
		{125, 150, 150, 75}, // wider beats narrower for a wide request
		{110, 100, 120, 125},
	}
	for _, c := range cases {
		a := fontWidthRank(c.want, c.lo, c.hi)
		b := fontWidthRank(c.want, c.worse, c.worse)
		if a >= b {
			t.Errorf("want %v: face [%v,%v] rank %d, not better than %v (%d)", c.want, c.lo, c.hi, a, c.worse, b)
		}
	}
	if w := desiredWidth(gfx.Font{Variations: map[string]float32{"wdth": 75}}); w != 75 {
		t.Errorf("desiredWidth = %v", w)
	}
}

// TestSelectFontByWidth: a family with normal and condensed faces gives
// the condensed face for font-stretch: condensed and for semi-condensed
// (narrower first), the normal face otherwise.
func TestSelectFontByWidth(t *testing.T) {
	const fam = "qui-width-test"
	if err := LoadFontVariantsWidthFromBytes(fam, nil, false, 100, 100, goregular.TTF); err != nil {
		t.Fatal(err)
	}
	if err := LoadFontVariantsWidthFromBytes(fam, nil, false, 75, 75, goregular.TTF); err != nil {
		t.Fatal(err)
	}
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	normal := FontVariants[fontVariantKey{family: fam, weight: gfx.FontWeightNormal}]
	condensed := FontVariants[fontVariantKey{family: fam, weight: gfx.FontWeightNormal, width: 75}]
	if normal == nil || condensed == nil || normal == condensed {
		t.Fatal("faces not registered apart")
	}
	pick := func(w float32) any {
		return SelectPrimaryFontUnlocked(gfx.Font{Family: fam, Size: 12, Variations: map[string]float32{"wdth": w}})
	}
	if pick(75) != any(condensed) || pick(87.5) != any(condensed) {
		t.Error("condensed request did not pick the condensed face")
	}
	if pick(100) != any(normal) || pick(125) != any(normal) {
		t.Error("normal / expanded request did not pick the normal face")
	}
}
