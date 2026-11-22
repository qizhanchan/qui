package typeset

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"

	"golang.org/x/image/font/opentype"

	"github.com/qizhanchan/qui/internal/gfx"
)

// Font loading — lets apps replace the default font with one that
// covers the scripts they need.
//
// Default: on first Draw, qui probes the per-OS CJK font candidates
// (see cjkFontCandidates) and installs the first that parses, so
// Chinese / Japanese / Korean render out of the box. When no system
// CJK font is present it falls back to bundled goregular (Latin only).
//
// Override explicitly when bundling your own font:
//
//	err := qui.LoadFontFromFile("/System/Library/Fonts/PingFang.ttc")
//	err := qui.LoadFontFromBytes(myEmbeddedTTF)
//	_, _ = qui.LoadSystemCJKFont()  // force the CJK probe early
//
// Call before constructing widgets that draw text. Later calls swap
// the font atomically and invalidate the size-keyed face cache so the
// next draw re-rasterizes with the new font.

// SetAutoLoadSystemCJK toggles lazy system CJK probing on first font use.
//
// Enabled (default): first text measurement/draw tries known per-OS CJK
// system fonts before falling back to bundled goregular.
//
// Disabled: lazy init skips CJK probing and uses bundled goregular directly.
//
// If the current active font came from the default lazy-init path, changing
// this switch resets that default selection and re-initializes on next text
// access. Explicit app-installed fonts are not replaced.
func SetAutoLoadSystemCJK(enabled bool) {
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	if FontAutoLoadSystemCJK == enabled {
		return
	}
	FontAutoLoadSystemCJK = enabled
	if !FontInitialized || !FontUsingDefaultInit {
		return
	}
	// Re-run default lazy init with the new policy on next text access.
	FontInitialized = false
	FontUsingDefaultInit = false
	FontDefaultIsSystemCJK = false
	FontParsed = nil
	FontErr = nil
	ReplacePrimaryFontSourceUnlocked(nil)
	ClearFontFaceCachesUnlocked()
}

// AutoLoadSystemCJKEnabled reports whether lazy init currently probes
// system CJK fonts before falling back to bundled goregular.
func AutoLoadSystemCJKEnabled() bool {
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	return FontAutoLoadSystemCJK
}

// LoadFontFromFile replaces the default font with one loaded from the
// given path. Accepts single-font files (.ttf / .otf) and collections
// (.ttc / .otc — the first face of the collection is used, which for
// most system collections like PingFang.ttc is the primary/SC face).
func LoadFontFromFile(path string) error {
	f, src, err := ParseFirstFontFromFile(path, false)
	if err != nil {
		return fmt.Errorf("qui: load font %q: %w", path, err)
	}
	installFontWithSource(f, src)
	return nil
}

// LoadFontFromBytes replaces the default font with an in-memory font.
// Useful for embedding a font via go:embed so the app doesn't depend
// on system fonts being present.
func LoadFontFromBytes(data []byte) error {
	return loadFontBytes(data)
}

// loadFontBytes tries single-font Parse first (faster path for .ttf),
// falls back to ParseCollection on failure (for .ttc). On success it
// swaps the package-level font and clears the size cache under lock,
// so subsequent Draw calls use the new font even if cached faces
// existed.
func loadFontBytes(data []byte) error {
	f, err := parseFirstFont(data)
	if err != nil {
		return err
	}
	installFontWithSource(f, nil)
	return nil
}

func parseFirstFont(data []byte) (*opentype.Font, error) {
	if f, err := opentype.Parse(data); err == nil {
		// Retain the raw bytes so the PDF backend can embed/subset this
		// font even when sfnt.WriteSourceTo can't recover them.
		rememberRawFontBytes(f, data)
		return f, nil
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, fmt.Errorf("qui: font data is neither a TTF nor a TTC: %w", err)
	}
	if coll.NumFonts() == 0 {
		return nil, errors.New("qui: font collection is empty")
	}
	f, err := coll.Font(0)
	if err != nil {
		return nil, fmt.Errorf("qui: font collection face 0: %w", err)
	}
	// Retain the whole collection; the PDF subsetter extracts face 0 from it.
	rememberRawFontBytes(f, data)
	return f, nil
}

func parseFirstFontReaderAt(src io.ReaderAt) (*opentype.Font, error) {
	if f, err := opentype.ParseReaderAt(src); err == nil {
		return f, nil
	}
	coll, err := opentype.ParseCollectionReaderAt(src)
	if err != nil {
		return nil, fmt.Errorf("qui: font source is neither a TTF nor a TTC: %w", err)
	}
	if coll.NumFonts() == 0 {
		return nil, errors.New("qui: font collection is empty")
	}
	f, err := coll.Font(0)
	if err != nil {
		return nil, fmt.Errorf("qui: font collection face 0: %w", err)
	}
	return f, nil
}

// system marks a path from the OS font directories (the automatic probes),
// which may be memory-mapped; user-supplied paths are always read.
func ParseFirstFontFromFile(path string, system bool) (*opentype.Font, io.Closer, error) {
	// Probe through the file HANDLE first. A ReaderAt-backed parse pulls in
	// the table directory and the tables initialize() validates, and nothing
	// else — so a candidate sfnt cannot parse costs a few KB of reads
	// instead of its whole file. That is what makes the font-candidate scans
	// affordable: on a stock macOS install the CJK probe walks past STHeiti
	// Medium and STHeiti Light — 56 MB each, both rejected on their cmap —
	// before it reaches one that parses.
	probe, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	_, err = parseFirstFontReaderAt(probe)
	CloseCloser(probe)
	if err != nil {
		return nil, nil, err
	}

	// It parses, so the file is worth loading in full. System fonts are
	// mapped rather than read: the probes run for every app, and their
	// bytes would otherwise sit in the heap whether or not a glyph is ever
	// drawn from them. A mapped collection stays whole — untouched faces
	// cost nothing resident — so it skips the face-0 rewrite below.
	if system {
		if data, ok := mapFontFile(path); ok {
			if f, err := parseFirstFont(data); err == nil {
				return f, nil, nil
			}
			unmapFontFile(data)
		}
	}

	// Otherwise read the file. Keep the font backed by MEMORY rather than
	// by the handle: a ReaderAt-backed sfnt.Font does
	// a ReadAt per glyph load, and FaceForRune / GlyphAdvance sit on the
	// text-measurement path. The bytes double as the raw program the shaper
	// and the PDF embedder ask for later (see rememberRawFontBytes) — sfnt
	// retains them for the font's lifetime either way.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	// Prefer face 0 alone when this is a collection. sfnt keeps the bytes it
	// parsed for the font's lifetime, and qui only ever uses face 0, so a
	// collection otherwise charges the process for every weight it bundles:
	// Hiragino Sans GB is 23.5 MB on disk and 11.6 MB as face 0.
	if slim := ExtractFace0(data); len(slim) < len(data) {
		if f, err := parseFirstFont(slim); err == nil {
			return f, nil, nil
		}
		// The rewrite did not survive a re-parse. Fall through to the
		// original bytes rather than lose a font that does work.
	}
	f, err := parseFirstFont(data)
	if err != nil {
		return nil, nil, err
	}
	return f, nil, nil
}

// ExtractFace0 rewrites a .ttc/.otc collection down to a standalone font
// holding face 0's tables, and returns data unchanged for anything else
// (single fonts, collections it cannot rewrite, rewrites that did not come
// out smaller). GIDs are preserved — the tables are copied verbatim — so
// the result measures and rasterizes identically to face 0 of the original.
// ExtractFace rewrites face index of a .ttc/.otc collection into a
// standalone font (nil when it cannot); a single font is returned as is
// for index 0.
func ExtractFace(data []byte, index int) []byte {
	if len(data) < 4 || string(data[0:4]) != "ttcf" {
		if index == 0 {
			return data
		}
		return nil
	}
	version, tables, err := ParseSFNTTablesFace(data, index)
	if err != nil {
		return nil
	}
	return writeSFNT(version, tables)
}

func ExtractFace0(data []byte) []byte {
	if len(data) < 4 || string(data[0:4]) != "ttcf" {
		return data
	}
	version, tables, err := ParseSFNTTables(data)
	if err != nil {
		return data
	}
	out := writeSFNT(version, tables)
	if len(out) == 0 || len(out) >= len(data) {
		return data
	}
	return out
}

func installFontWithSource(f *opentype.Font, src io.Closer) {
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	FontParsed = f
	FontErr = nil
	ReplacePrimaryFontSourceUnlocked(src)
	// Mark the once done so GetFontFace doesn't re-init with goregular.
	// (If LoadFontFromFile is called before any Draw, fontOnce hasn't
	// run yet — we need to short-circuit it.)
	markFontOnceDone()
	ClearFontFaceCachesUnlocked()
}

func CloseCloser(closer io.Closer) {
	if closer == nil {
		return
	}
	_ = closer.Close()
}

func ReplacePrimaryFontSourceUnlocked(src io.Closer) {
	if fontPrimarySource == src {
		return
	}
	CloseCloser(fontPrimarySource)
	fontPrimarySource = src
}

// fontRegistryGen changes whenever the font registry does. Layout results
// embed face metrics, so anything caching a shaped layout has to notice a
// registry swap — the global memo below is cleared outright, but per-widget
// caches (widgets.Label's rich-text layout, widgets.InlineBox's paragraph)
// live outside this package and can only watch a counter. Include
// FontRegistryGeneration() in such a cache's key.
var fontRegistryGen atomic.Uint64

// FontRegistryGeneration returns a counter that changes every time the font
// registry is mutated (SetDefaultFont, fallback registration, a GL renderer
// reset). Cheap enough to read on every cache lookup.
func FontRegistryGeneration() uint64 { return fontRegistryGen.Load() }

func ClearFontFaceCachesUnlocked() {
	fontRegistryGen.Add(1)
	for k := range FontCache {
		delete(FontCache, k)
	}
	for k := range fontChain {
		delete(fontChain, k)
	}
	// Layout results embed face metrics — a registry change invalidates
	// every memoized measurement.
	InvalidateTextLayoutCache()
	invalidateShapingFontCache()
	invalidateFontMetricsCache()
	invalidateShapeCaches()
	for _, fn := range fontCacheResetHooks {
		fn()
	}
}

// fontCacheResetHooks run whenever the registry drops its face caches.
// Renderers that key their own caches by face register here.
var fontCacheResetHooks []func()

// OnFontCachesReset registers fn to run after every font cache reset.
// Call it from an init function.
func OnFontCachesReset(fn func()) { fontCacheResetHooks = append(fontCacheResetHooks, fn) }

// FontFace bundles one weight/style of a font family for SetDefaultFont.
// Data is a single-font .ttf / .otf (not a collection).
type FontFace struct {
	Weight gfx.FontWeight // 0 is treated as FontWeightNormal
	Italic bool
	Data   []byte
}

// SetDefaultFont swaps the entire global default font family in one call.
//
// It installs `regular` as the primary face (same effect as
// LoadFontFromBytes) AND registers every face in `weights` so that the
// theme text roles — which request weight 500 (Medium) and 700 (Bold)
// with an empty Family — resolve to THIS family's own weights instead of
// silently falling back to the bundled Go font's gomedium / gobold. That
// mixed-family fallback is the trap callers hit when they only swap the
// regular face: body text changes but every bold heading stays Go-font.
//
// Pass the Regular bytes as `regular`, and the Medium / Bold (+ italics)
// faces in `weights`. Faces with Italic == true don't feed the default-
// weight table (the empty-Family typescales are all upright); they're
// still registered as named variants so a Style with Italic set picks
// them up. The family is also registered under `family` so callers can
// target it explicitly via Font{Family: family}.
//
// CJK still renders: the system CJK font (PingFang / Noto / YaHei) stays
// in the per-glyph fallback chain, so swapping in a Latin-only family
// like JetBrains Mono does NOT turn Chinese/Japanese/Korean into tofu —
// Latin draws in the new family, CJK falls back automatically. (Apps
// that called SetAutoLoadSystemCJK(false) opt out of that probe and must
// register their own CJK fallback via LoadFallbackFontFromFile.)
//
// Call once at startup before constructing widgets. Example with the
// bundled JetBrains Mono lives in the fonts/jetbrainsmono subpackage:
//
//	fonts.UseJetBrainsMono() // one-liner wrapping SetDefaultFont
func SetDefaultFont(family string, regular []byte, weights ...FontFace) error {
	reg, err := parseFirstFont(regular)
	if err != nil {
		return fmt.Errorf("qui: SetDefaultFont regular face: %w", err)
	}
	family = strings.TrimSpace(family)
	famKey := strings.ToLower(family)

	// Parse every weighted face up front so a bad byte slice fails the
	// whole call atomically rather than half-installing.
	type parsedFace struct {
		key fontVariantKey
		f   *opentype.Font
	}
	parsed := make([]parsedFace, 0, len(weights)+1)
	if famKey != "" {
		parsed = append(parsed, parsedFace{
			key: fontVariantKey{family: famKey, weight: gfx.FontWeightNormal, italic: false},
			f:   reg,
		})
	}
	for _, w := range weights {
		if len(w.Data) == 0 {
			continue
		}
		f, err := parseFirstFont(w.Data)
		if err != nil {
			return fmt.Errorf("qui: SetDefaultFont weight %d (italic=%v): %w", w.Weight, w.Italic, err)
		}
		wt := w.Weight
		if wt == 0 {
			wt = gfx.FontWeightNormal
		}
		if famKey != "" {
			parsed = append(parsed, parsedFace{
				key: fontVariantKey{family: famKey, weight: wt, italic: w.Italic},
				f:   f,
			})
		}
		// Upright faces drive the empty-Family typescale weight table.
		if !w.Italic {
			parsed = append(parsed, parsedFace{
				key: fontVariantKey{family: "", weight: wt, italic: false},
				f:   f,
			})
		}
	}

	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	// Primary face.
	FontParsed = reg
	FontErr = nil
	ReplacePrimaryFontSourceUnlocked(nil)
	markFontOnceDone()
	// Make the new regular the empty-Family normal weight too, so a plain
	// Font{} (no weight) and a weight-400 request both land on it.
	setDefaultWeightFontUnlocked(gfx.FontWeightNormal, reg)
	if famKey != "" {
		if _, ok := fontFamilyNames[famKey]; !ok {
			fontFamilyNames[famKey] = family
		}
	}
	for _, p := range parsed {
		if p.key.family == "" {
			setDefaultWeightFontUnlocked(p.key.weight, p.f)
		} else {
			if old := fontVariantSources[p.key]; old != nil {
				CloseCloser(old)
				delete(fontVariantSources, p.key)
			}
			FontVariants[p.key] = p.f
		}
	}
	ClearFontFaceCachesUnlocked()
	return nil
}

// LoadFontVariantFromBytes registers a variant from in-memory font data.
func LoadFontVariantFromBytes(family string, weight gfx.FontWeight, italic bool, data []byte) error {
	display := strings.TrimSpace(family)
	famKey := strings.ToLower(display)
	if famKey == "" {
		return errors.New("qui: variant family must not be empty")
	}
	f, err := parseFirstFont(data)
	if err != nil {
		return err
	}
	if weight == 0 {
		weight = gfx.FontWeightNormal
	}
	key := fontVariantKey{family: famKey, weight: weight, italic: italic}
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	if old := fontVariantSources[key]; old != nil {
		CloseCloser(old)
		delete(fontVariantSources, key)
	}
	FontVariants[key] = f
	if _, ok := fontFamilyNames[famKey]; !ok {
		fontFamilyNames[famKey] = display
	}
	ClearFontFaceCachesUnlocked()
	return nil
}

// LoadFontVariantsFromBytes registers one font under several weights of a
// family (a variable font serving a CSS font-weight range), parsing it
// once. The weight axis then follows each requested weight.
func LoadFontVariantsFromBytes(family string, weights []gfx.FontWeight, italic bool, data []byte) error {
	display := strings.TrimSpace(family)
	famKey := strings.ToLower(display)
	if famKey == "" {
		return errors.New("qui: variant family must not be empty")
	}
	if len(weights) == 0 {
		weights = []gfx.FontWeight{gfx.FontWeightNormal}
	}
	f, err := parseFirstFont(data)
	if err != nil {
		return err
	}
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	for _, w := range weights {
		if w == 0 {
			w = gfx.FontWeightNormal
		}
		key := fontVariantKey{family: famKey, weight: w, italic: italic}
		if old := fontVariantSources[key]; old != nil {
			CloseCloser(old)
			delete(fontVariantSources, key)
		}
		FontVariants[key] = f
	}
	if _, ok := fontFamilyNames[famKey]; !ok {
		fontFamilyNames[famKey] = display
	}
	ClearFontFaceCachesUnlocked()
	return nil
}

// LoadFontVariantFromFile registers a family variant straight from a font
// file on disk (TTF/OTF/TTC — the first font of a collection is used).
// Use it to expose system-installed families to Font{Family: ...} without
// embedding them:
//
//	qui.LoadFontVariantFromFile("Georgia", qui.FontWeightNormal, false,
//	    "/System/Library/Fonts/Supplemental/Georgia.ttf")
func LoadFontVariantFromFile(family string, weight gfx.FontWeight, italic bool, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("qui: load font variant %q: %w", path, err)
	}
	return LoadFontVariantFromBytes(family, weight, italic, data)
}

// RegisteredFontFamilies lists the display names of every font family
// registered via SetDefaultFont / LoadFontVariant*, sorted alphabetically.
// Font pickers build their choices from this; the empty default family is
// not included.
func RegisteredFontFamilies() []string {
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	out := make([]string, 0, len(fontFamilyNames))
	for _, name := range fontFamilyNames {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// FontFamilyRegistered reports whether name resolves to a registered
// family (case-insensitive). Importers use it to decide whether a family
// recorded in a document can be honored or should fall back to the
// default — an unknown name would silently render as the default anyway.
func FontFamilyRegistered(name string) bool {
	if name == "" {
		return false
	}
	if SystemFontsEnabled() {
		loadSystemFontIndex()
	}
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	if _, ok := fontFamilyNames[strings.ToLower(name)]; ok {
		return true
	}
	return ensureSystemFamilyUnlocked(name)
}

// ClearFontVariants removes all registered style variants.
func ClearFontVariants() {
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	for k, src := range fontVariantSources {
		CloseCloser(src)
		delete(fontVariantSources, k)
	}
	for k := range FontVariants {
		delete(FontVariants, k)
	}
	for k := range fontFamilyNames {
		delete(fontFamilyNames, k)
	}
	ClearFontFaceCachesUnlocked()
}

// LoadFallbackFontFromFile appends a fallback font to the face chain.
// Fallbacks are consulted only when the primary font has no glyph.
func LoadFallbackFontFromFile(path string) error {
	f, src, err := ParseFirstFontFromFile(path, false)
	if err != nil {
		return fmt.Errorf("qui: load fallback font %q: %w", path, err)
	}
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	FontFallbacks = append(FontFallbacks, f)
	FontFallbackSources = append(FontFallbackSources, src)
	ClearFontFaceCachesUnlocked()
	return nil
}

// tryLoadCJKUnlocked scans cjkFontCandidates and returns the first
// successfully parsed font, or nil if none are readable / parseable.
// Caller must hold FontCacheMu — used by the lazy init path in
// GetFontFace where we're already under the lock and can't re-enter
// via installFont.
func tryLoadCJKUnlocked() (*opentype.Font, io.Closer) {
	if f := loadPlatformCJKFont(); f != nil {
		return f, nil
	}
	for _, path := range CJKFontCandidates() {
		f, src, err := ParseFirstFontFromFile(path, true)
		if err == nil {
			return f, src
		}
	}
	return nil, nil
}

// tryLoadSymbolFontUnlocked scans symbolFontCandidates for a font that
// covers common UI symbol glyphs (chevrons, arrows, mathematical symbols
// like ⟳ U+27F3). Used by the lazy init to seed an automatic fallback
// chain so widgets can use symbol characters without every app having
// to ship its own fallback font. Caller must hold FontCacheMu.
func tryLoadSymbolFontUnlocked() (*opentype.Font, io.Closer) {
	for _, path := range symbolFontCandidates() {
		f, src, err := ParseFirstFontFromFile(path, true)
		if err == nil {
			return f, src
		}
	}
	return nil, nil
}

// dingbatFontCandidates returns per-OS fonts covering the Dingbats block
// (U+2700–27BF: ✓ ✗ ➜ ✔ …), which the general symbol font may lack —
// Apple Symbols has none of ✓ ✗ ➜. These are text-presentation symbols
// (shell prompts, status marks) that must render in the foreground colour
// through the text path rather than as colour emoji.
func dingbatFontCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/System/Library/Fonts/ZapfDingbats.ttf",
			"/System/Library/Fonts/Supplemental/ZapfDingbats.ttf",
		}
	case "linux":
		return []string{
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/dejavu/DejaVuSans.ttf",
		}
	}
	return nil
}

// tryLoadDingbatFontUnlocked scans dingbatFontCandidates. Caller must hold
// FontCacheMu.
func tryLoadDingbatFontUnlocked() (*opentype.Font, io.Closer) {
	for _, path := range dingbatFontCandidates() {
		f, src, err := ParseFirstFontFromFile(path, true)
		if err == nil {
			return f, src
		}
	}
	return nil, nil
}

// complexScriptFontCandidates returns per-OS fonts covering the scripts
// that neither the bundled Latin face nor a CJK face provides: Arabic,
// Hebrew, Thai and the Indic family.
//
// Why this exists as a separate probe from cjkFontCandidates: a CJK font
// gives you Latin + Han + Kana + Hangul and nothing else. Without an
// entry here, an app whose locale switches to Arabic or Hebrew renders
// an entire screen of tofu boxes — bidi, shaping and RTL alignment all
// working perfectly on glyphs that do not exist. That failure mode is
// invisible until someone actually runs the app in one of those
// languages, which is exactly the sort of bug i18n support is supposed
// to prevent.
//
// Ordered widest-coverage first. Each path is tried until one parses;
// the result joins the per-glyph fallback chain, so it is only consulted
// for runes the primary face lacks.
func complexScriptFontCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/System/Library/Fonts/GeezaPro.ttc",              // Arabic (+ Persian, Urdu)
			"/System/Library/Fonts/SFArabic.ttf",              // Arabic, modern UI face
			"/System/Library/Fonts/SFHebrew.ttf",              // Hebrew
			"/System/Library/Fonts/Supplemental/Thonburi.ttc", // Thai
			"/System/Library/Fonts/Supplemental/Kohinoor.ttc", // Devanagari
		}
	case "linux":
		return []string{
			"/usr/share/fonts/truetype/noto/NotoSansArabic-Regular.ttf",
			"/usr/share/fonts/google-noto/NotoSansArabic-Regular.ttf",
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", // Arabic + Hebrew, partial
			"/usr/share/fonts/truetype/noto/NotoSansHebrew-Regular.ttf",
			"/usr/share/fonts/truetype/noto/NotoSansThai-Regular.ttf",
			"/usr/share/fonts/truetype/noto/NotoSansDevanagari-Regular.ttf",
		}
	case "windows":
		return []string{
			`C:\Windows\Fonts\arial.ttf`,   // Arabic + Hebrew coverage
			`C:\Windows\Fonts\tahoma.ttf`,  // Arabic + Hebrew + Thai
			`C:\Windows\Fonts\segoeui.ttf`, // broad UI coverage
			`C:\Windows\Fonts\nirmala.ttf`, // Indic
		}
	}
	return nil
}

// tryLoadComplexScriptFontUnlocked scans complexScriptFontCandidates and
// returns the first font that parses. Caller must hold FontCacheMu.
func tryLoadComplexScriptFontUnlocked() (*opentype.Font, io.Closer) {
	for _, path := range complexScriptFontCandidates() {
		f, src, err := ParseFirstFontFromFile(path, true)
		if err == nil {
			return f, src
		}
	}
	return nil, nil
}

// LoadSystemCJKFont tries a handful of well-known system font paths,
// in priority order per OS, and installs the first one that parses.
// Returns the path used, or an error if nothing worked. Safe to call
// after some widgets have been drawn — the cache is invalidated.
//
// macOS: PingFang → STHeiti → Hiragino Sans GB
// Linux: Noto Sans CJK (various distros)
// Windows: Microsoft YaHei → SimHei
func LoadSystemCJKFont() (string, error) {
	candidates := CJKFontCandidates()
	var lastErr error
	for _, path := range candidates {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := LoadFontFromFile(path); err != nil {
			lastErr = err
			continue
		}
		return path, nil
	}
	if lastErr != nil {
		return "", fmt.Errorf("qui: all CJK font candidates failed; last error: %w", lastErr)
	}
	return "", errors.New("qui: no CJK font found at known system paths")
}

// symbolFontCandidates returns per-OS paths to fonts with broad UI
// symbol coverage (chevrons, arrows, geometric shapes, miscellaneous
// mathematical symbols). These are tried in priority order during lazy
// init and the first one that parses is registered as an automatic
// fallback. Missing fonts are silently skipped — the bundled goregular
// always catches Latin/punctuation as a last resort.
func symbolFontCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			// Covers ‹ › « » ⟳ ↻ ↺ ⟲ plus the entire Misc Symbols /
			// Arrows / Geometric Shapes blocks. Ships on every macOS.
			"/System/Library/Fonts/Apple Symbols.ttf",
			// Broad Unicode coverage if Apple Symbols is missing on a
			// stripped install.
			"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
		}
	case "linux":
		return []string{
			"/usr/share/fonts/truetype/noto/NotoSansSymbols2-Regular.ttf",
			"/usr/share/fonts/opentype/noto/NotoSansSymbols2-Regular.ttf",
			"/usr/share/fonts/google-noto/NotoSansSymbols2-Regular.ttf",
			"/usr/share/fonts/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		}
	case "windows":
		return []string{
			`C:\Windows\Fonts\seguisym.ttf`, // Segoe UI Symbol
			`C:\Windows\Fonts\arialuni.ttf`, // Arial Unicode MS
		}
	}
	return nil
}

// cjkFontCandidates returns per-OS candidate paths in priority order.
// Paths are tried with os.Stat first, then LoadFontFromFile, so
// ordering captures preference (better-rendering first) and
// availability tolerance (missing file is not an error, next candidate
// tried).
func CJKFontCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/System/Library/Fonts/PingFang.ttc", // preferred — modern SC/TC/HK
			"/System/Library/Fonts/STHeiti Medium.ttc",
			"/System/Library/Fonts/STHeiti Light.ttc",
			"/System/Library/Fonts/Hiragino Sans GB.ttc",
			"/Library/Fonts/Songti.ttc",
		}
	case "linux":
		return []string{
			"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/wqy-microhei/wqy-microhei.ttc",
			"/usr/share/fonts/wqy-zenhei/wqy-zenhei.ttc",
		}
	case "windows":
		return []string{
			`C:\Windows\Fonts\msyh.ttc`, // Microsoft YaHei
			`C:\Windows\Fonts\msyh.ttf`,
			`C:\Windows\Fonts\simhei.ttf`, // SimHei
			`C:\Windows\Fonts\simsun.ttc`,
		}
	}
	return nil
}

// LoadFontVariantsWidthFromBytes registers one font under several weights
// of a family at a font-stretch width range in percent (lo == hi for a
// single width; 100 is normal), as an @font-face with a font-stretch
// descriptor does. Matching then prefers the width closest to the
// requested one (css-fonts-4 §5.2).
func LoadFontVariantsWidthFromBytes(family string, weights []gfx.FontWeight, italic bool, lo, hi float32, data []byte) error {
	if lo <= 0 {
		lo = 100
	}
	if hi < lo {
		hi = lo
	}
	display := strings.TrimSpace(family)
	famKey := strings.ToLower(display)
	if famKey == "" {
		return errors.New("qui: variant family must not be empty")
	}
	if len(weights) == 0 {
		weights = []gfx.FontWeight{gfx.FontWeightNormal}
	}
	f, err := parseFirstFont(data)
	if err != nil {
		return err
	}
	w := lo
	if lo == 100 {
		w = 0 // normal: the key the width-unaware registrations use
	}
	FontCacheMu.Lock()
	defer FontCacheMu.Unlock()
	for _, wt := range weights {
		if wt == 0 {
			wt = gfx.FontWeightNormal
		}
		key := fontVariantKey{family: famKey, weight: wt, italic: italic, width: w}
		if old := fontVariantSources[key]; old != nil {
			CloseCloser(old)
			delete(fontVariantSources, key)
		}
		FontVariants[key] = f
		if hi > lo {
			fontWidthHigh[key] = hi
		} else {
			delete(fontWidthHigh, key)
		}
	}
	if _, ok := fontFamilyNames[famKey]; !ok {
		fontFamilyNames[famKey] = display
	}
	ClearFontFaceCachesUnlocked()
	return nil
}
