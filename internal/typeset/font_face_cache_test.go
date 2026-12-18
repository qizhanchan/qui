package typeset

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A collection face is written to the face cache once and mapped from it
// afterwards; both loads parse to the same font.
func TestCollectionFaceCache(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses a macOS system collection")
	}
	src := "/System/Library/Fonts/AppleSDGothicNeo.ttc"
	if _, err := os.Stat(src); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	t.Setenv("QUI_FONT_CACHE", dir)

	first := loadSystemFace(src, 1)
	if first == nil {
		t.Fatal("face 1 did not load")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.otf"))
	if len(files) != 1 {
		t.Fatalf("cache holds %v, want one face", files)
	}
	info, _ := os.Stat(files[0])
	second := loadSystemFace(src, 1)
	if second == nil {
		t.Fatal("cached face did not load")
	}
	if again, _ := os.Stat(files[0]); !again.ModTime().Equal(info.ModTime()) {
		t.Error("the cached face was rewritten")
	}
	if first.NumGlyphs() != second.NumGlyphs() {
		t.Errorf("glyphs %d from the collection, %d from the cache", first.NumGlyphs(), second.NumGlyphs())
	}
	t.Setenv("QUI_FONT_CACHE", "off")
	if f := loadSystemFace(src, 1); f == nil || f.NumGlyphs() != first.NumGlyphs() {
		t.Error("without the cache the face does not load the same")
	}
}
