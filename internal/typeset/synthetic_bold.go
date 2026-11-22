package typeset

import (
	"sync"

	gtfont "github.com/qizhanchan/qui/third_party/typesetting/font"
	"golang.org/x/image/font/opentype"

	"github.com/qizhanchan/qui/internal/gfx"
)

// Synthetic bold for fallback glyphs: a bold run whose glyphs come from a
// fallback face (CJK, symbols — the chain's faces are regular weights)
// would otherwise draw thin next to its bold primary-face neighbors.
// Browsers embolden such glyphs; the renderers draw them a second time one
// logical pixel to the right, as they do for gfx.Font.Bold.

var fallbackFaceMemo sync.Map // *gtfont.Face -> bool

// RunNeedsSyntheticBold reports whether glyphs shaped with face, for a
// run styled spec, should be emboldened: spec asks for semibold or more
// and face is one of the fallback chain's faces.
func RunNeedsSyntheticBold(face *gtfont.Face, spec gfx.Font) bool {
	if face == nil || spec.Bold || effectiveWeight(spec) < gfx.FontWeightSemiBold || spec.NoSynthesis&gfx.SynthesisWeight != 0 {
		return false
	}
	// A face lighter than semi-bold that cannot reach the weight on its
	// own (no wght axis) is emboldened, as Blink does.
	if face.Font != nil && !face.Font.HasAxis("wght") && face.Font.WeightClass() < 600 {
		if _, varied := spec.Variations["wght"]; !varied {
			return true
		}
	}
	if v, ok := fallbackFaceMemo.Load(face); ok {
		return v.(bool)
	}
	src := SourceFontForShapingFace(face)
	fb := src != nil && isFallbackSource(src)
	fallbackFaceMemo.Store(face, fb)
	return fb
}

func effectiveWeight(spec gfx.Font) gfx.FontWeight {
	if spec.Weight != 0 {
		return spec.Weight
	}
	if spec.Bold {
		return gfx.FontWeightBold
	}
	return gfx.FontWeightNormal
}

func isFallbackSource(src *opentype.Font) bool {
	FontCacheMu.RLock()
	defer FontCacheMu.RUnlock()
	for _, f := range FontFallbacks {
		if f == src {
			return true
		}
	}
	for _, f := range AutoFallbacks {
		if f == src {
			return true
		}
	}
	return false
}

// SyntheticItalic reports whether a run's glyphs are slanted by the
// renderer: italic requested, the face not italic itself (nor variable
// along slnt / ital), and font-synthesis-style not none.
func SyntheticItalic(face *gtfont.Face, spec gfx.Font) bool {
	if !spec.Italic || spec.NoSynthesis&gfx.SynthesisStyle != 0 {
		return false
	}
	if face != nil && face.Font != nil && (face.Font.IsItalic() || face.Font.HasAxis("slnt") || face.Font.HasAxis("ital")) {
		return false
	}
	return true
}
