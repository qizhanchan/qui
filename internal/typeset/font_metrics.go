package typeset

import (
	"golang.org/x/image/math/fixed"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/image/font"

	"github.com/qizhanchan/qui/internal/gfx"
)

// SetWebFontMetrics enables Blink's platform metric compatibility adjustments.
// Native qui applications retain the font's authored metrics.
var webFontMetrics atomic.Bool

func SetWebFontMetrics(on bool) {
	if webFontMetrics.Swap(on) == on {
		return
	}
	FontCacheMu.Lock()
	ClearFontFaceCachesUnlocked()
	FontCacheMu.Unlock()
}

func browserFontMetrics(spec gfx.Font, m font.Metrics) font.Metrics {
	if runtime.GOOS != "darwin" || !webFontMetrics.Load() {
		return m
	}
	// Blink FontMetrics::AscentDescentWithHacks matches Safari's legacy
	// Times/Helvetica/Courier ascent adjustment on macOS (crbug.com/445830).
	switch strings.ToLower(spec.Family) {
	case "times", "helvetica", "courier":
		extra := fixed.I(int(math.Floor(float64(m.Ascent+m.Descent)/64*0.15 + 0.5)))
		m.Ascent += extra
		m.Height += extra
	}
	return m
}

// Font metrics cache.
//
// x/image's opentype.Face.Metrics() is not read-only: the first call
// fills the face's metrics fields (through its shared sfnt scratch
// buffer) without synchronisation. Faces are cached and shared process-
// wide (GetFontFacesFor), so two goroutines rendering offscreen at once —
// an export beside the UI thread, parallel snapshot renders — raced on a
// freshly built face (go test -race). FontMetricsFor serialises the
// underlying call and memoises the result per font spec.
//
// Entries are stamped with FontRegistryGeneration(), so a registry change
// (which swaps the faces) never serves metrics of the previous face, and
// ClearFontFaceCachesUnlocked drops the map outright.

type fontMetricsEntry struct {
	gen uint64
	m   font.Metrics
}

const fontMetricsCacheLimit = 1024

var (
	fontMetricsMu    sync.RWMutex
	fontMetricsCache = map[fontCacheKey]fontMetricsEntry{}
	// faceMetricsCallMu serialises Face.Metrics() calls made through
	// FontMetricsFor (cache misses).
	faceMetricsCallMu sync.Mutex
)

// FontMetricsFor returns GetFontFaceFor(spec).Metrics(), cached and safe
// for concurrent use.
func FontMetricsFor(spec gfx.Font) font.Metrics {
	if spec.Size <= 0 {
		spec.Size = 14
	}
	gen := FontRegistryGeneration()
	if m, ok := recentFontMetrics(&spec, gen); ok {
		return m
	}
	key := makeFontCacheKey(spec)
	fontMetricsMu.RLock()
	e, ok := fontMetricsCache[key]
	fontMetricsMu.RUnlock()
	if ok && e.gen == gen {
		rememberFontMetrics(spec, gen, e.m)
		return e.m
	}
	face := GetFontFaceFor(spec)
	faceMetricsCallMu.Lock()
	m := browserFontMetrics(spec, face.Metrics())
	faceMetricsCallMu.Unlock()
	fontMetricsMu.Lock()
	if len(fontMetricsCache) >= fontMetricsCacheLimit {
		fontMetricsCache = map[fontCacheKey]fontMetricsEntry{}
	}
	fontMetricsCache[key] = fontMetricsEntry{gen: gen, m: m}
	fontMetricsMu.Unlock()
	rememberFontMetrics(spec, gen, m)
	return m
}

func invalidateFontMetricsCache() {
	fontMetricsMu.Lock()
	fontMetricsCache = map[fontCacheKey]fontMetricsEntry{}
	fontMetricsMu.Unlock()
	for i := range recentMetrics {
		recentMetrics[i].Store(nil)
	}
}

// recentMetrics is a lock-free front for FontMetricsFor keyed by the
// spec's identity rather than its contents. Line-box metrics ask for the
// metrics of every token several times over (ascent, descent, leading,
// the CSS rounding) and the tokens of one span all carry copies of one
// gfx.Font — same family string, same Fallbacks / Features backing
// arrays — so comparing those pointers answers nearly every call without
// building and hashing the string key (react.dev's tutorial: ~15% of a
// page insertion's style + layout time was that hashing). A miss falls
// through to the keyed cache, which then fills a slot.
type recentFontMetricsEntry struct {
	spec gfx.Font
	gen  uint64
	m    font.Metrics
}

var (
	recentMetrics     [8]atomic.Pointer[recentFontMetricsEntry]
	recentMetricsNext atomic.Uint32
	recentMetricsHit  atomic.Uint32 // the slot that answered last
)

func recentFontMetrics(spec *gfx.Font, gen uint64) (font.Metrics, bool) {
	last := recentMetricsHit.Load() % uint32(len(recentMetrics))
	if e := recentMetrics[last].Load(); e != nil && e.gen == gen && sameFontIdentity(&e.spec, spec) {
		return e.m, true
	}
	for i := range recentMetrics {
		if e := recentMetrics[i].Load(); i != int(last) && e != nil && e.gen == gen && sameFontIdentity(&e.spec, spec) {
			recentMetricsHit.Store(uint32(i))
			return e.m, true
		}
	}
	return font.Metrics{}, false
}

func rememberFontMetrics(spec gfx.Font, gen uint64, m font.Metrics) {
	i := recentMetricsNext.Add(1) % uint32(len(recentMetrics))
	recentMetricsHit.Store(i)
	recentMetrics[i].Store(&recentFontMetricsEntry{spec: spec, gen: gen, m: m})
}

// sameFontIdentity reports that a and b certainly make the same
// fontCacheKey: equal scalars, equal family, and the very same
// Fallbacks / Features / Variations (by identity — equal contents in
// different arrays answer false, which only costs a keyed lookup).
// Spacing, small-caps and synthesis are not part of the key.
func sameFontIdentity(a, b *gfx.Font) bool {
	return a.Size == b.Size && a.Weight == b.Weight && a.Bold == b.Bold && a.Italic == b.Italic &&
		sameStrings(a.Fallbacks, b.Fallbacks) && sameStrings(a.Features, b.Features) &&
		sameVariations(a.Variations, b.Variations) &&
		len(a.Family) == len(b.Family) && (unsafe.StringData(a.Family) == unsafe.StringData(b.Family) || a.Family == b.Family)
}

func sameStrings(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || unsafe.SliceData(a) == unsafe.SliceData(b))
}

func sameVariations(a, b map[string]float32) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	return *(*unsafe.Pointer)(unsafe.Pointer(&a)) == *(*unsafe.Pointer)(unsafe.Pointer(&b))
}

// usedFontKey keys the fallback face that draws one rune for a spec.
type usedFontKey struct {
	spec fontCacheKey
	r    rune
}

type usedFontEntry struct {
	gen          uint64
	idx          int     // index in the spec's face chain; 0 = the primary
	above, below float32 // its rounded normal line-height extents
}

var usedFontCache sync.Map // usedFontKey → usedFontEntry

// FallbackNormalExtents is the largest normal line-height extent above and
// below the baseline among the fallback faces that draw runes of text the
// primary face lacks — Blink's InlineBoxState::AccumulateUsedFonts for
// 'line-height: normal': a CJK run set in a Latin font grows its line box
// to the CJK font's ascent, descent and line gap. ok is false when every
// rune comes from the primary face.
func FallbackNormalExtents(spec gfx.Font, text string) (above, below float32, ok bool) {
	ascii := true
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return 0, 0, false
	}
	if spec.Size <= 0 {
		spec.Size = 14
	}
	key := makeFontCacheKey(spec)
	gen := FontRegistryGeneration()
	var faces []font.Face
	emojiDone := false
	for _, r := range text {
		if r < 0x80 || r == 0x3000 || r == 0xa0 {
			continue
		}
		if !emojiDone && runtime.GOOS == "darwin" && IsEmojiRune(r) && CurrentEmojiProvider() != nil {
			// Colour emoji come from Apple Color Emoji, whose CoreText
			// ascent / descent (what Chrome reads) are 1.25× its hhea
			// values: 1.25 em above, 0.390625 em below, no line gap.
			emojiDone = true
			a := float32(math.Round(float64(spec.Size) * 1.25))
			d := float32(math.Round(float64(spec.Size) * 0.390625))
			above, below, ok = max(above, a), max(below, d), true
			continue
		}
		e, have := usedFontCache.Load(usedFontKey{key, r})
		ent, _ := e.(usedFontEntry)
		if !have || ent.gen != gen {
			if faces == nil {
				faces = GetFontFacesFor(spec)
			}
			ent = usedFontEntry{gen: gen}
			faceMetricsCallMu.Lock()
			for i, f := range faces {
				if _, has := f.GlyphAdvance(r); has {
					ent.idx = i
					if i > 0 {
						m := f.Metrics()
						asc, desc := float64(m.Ascent)/64, float64(m.Descent)/64
						a, d := math.Round(asc), math.Round(desc)
						gap := math.Round(max(0, float64(m.Height)/64-asc-desc))
						lead := math.Floor(gap / 2)
						ent.above, ent.below = float32(a+lead), float32(d+gap-lead)
					}
					break
				}
			}
			faceMetricsCallMu.Unlock()
			usedFontCache.Store(usedFontKey{key, r}, ent)
		}
		if ent.idx > 0 {
			above, below, ok = max(above, ent.above), max(below, ent.below), true
		}
	}
	return above, below, ok
}
