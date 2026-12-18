package typeset

import (
	"os"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// TestFontFamilySegmentsFollowFamily: a family's unicode-range segments
// come right after its face in the chain, for the primary family and for
// an author fallback alike.
func TestFontFamilySegmentsFollowFamily(t *testing.T) {
	data, err := os.ReadFile("../../fonts/jetbrainsmono/ttf/JetBrainsMono-Regular.ttf")
	if err != nil {
		t.Skip(err)
	}
	for _, fam := range []string{"QUI Seg Main", "QUI Seg Main~1", "QUI Seg Other", "QUI Seg Other~1"} {
		if err := LoadFontVariantFromBytes(fam, gfx.FontWeightNormal, false, data); err != nil {
			t.Fatal(err)
		}
	}
	SetFontFamilySegments("QUI Seg Main", []string{"QUI Seg Main~1"})
	SetFontFamilySegments("QUI Seg Other", []string{"QUI Seg Other~1"})
	t.Cleanup(func() {
		SetFontFamilySegments("QUI Seg Main", nil)
		SetFontFamilySegments("QUI Seg Other", nil)
	})
	face := func(fam string) any {
		FontCacheMu.Lock()
		defer FontCacheMu.Unlock()
		return SelectPrimaryFontUnlocked(gfx.Font{Family: fam, Size: 12})
	}
	chain := FontChainForSpec(gfx.Font{Family: "QUI Seg Main", Fallbacks: []string{"QUI Seg Other"}, Size: 12})
	want := []string{"QUI Seg Main", "QUI Seg Main~1", "QUI Seg Other", "QUI Seg Other~1"}
	if len(chain) < len(want) {
		t.Fatalf("chain has %d fonts", len(chain))
	}
	for i, fam := range want {
		if any(chain[i]) != face(fam) {
			t.Errorf("chain[%d] is not %s", i, fam)
		}
	}
}
