package typeset

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// A face of a system font collection (.ttc — PingFang, Hiragino, Songti)
// is rewritten into a standalone font for the shaper (loadSystemFace).
// Kept on the Go heap those copies were the bulk of the font memory —
// 126 MB on modelscope.cn for a few CJK weights — and stayed dirty
// memory for the life of the process. Like the single-font files, which
// are mmapped, the rewritten faces are written once to a cache directory
// and mapped from there: clean pages the OS can drop and share between
// processes. Any failure falls back to the heap copy.

// faceCacheDir is where rewritten faces live (QUI_FONT_CACHE overrides;
// "off" disables the cache).
func faceCacheDir() string {
	if v := os.Getenv("QUI_FONT_CACHE"); v != "" {
		if v == "off" {
			return ""
		}
		return v
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "qui", "font-faces")
}

// mappedCollectionFace returns face index of the collection at path as a
// standalone font, mapped from the face cache (written on first use).
// ok is false when the cache cannot serve it; the caller extracts the face
// onto the heap instead.
func mappedCollectionFace(path string, data []byte, index int) ([]byte, bool) {
	dir := faceCacheDir()
	if dir == "" {
		return nil, false
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%d", path, st.Size(), st.ModTime().UnixNano(), index))
	cached := filepath.Join(dir, hex.EncodeToString(h[:12])+".otf")
	if m, ok := mapFontFile(cached); ok {
		return m, true
	}
	face := ExtractFace(data, index)
	if len(face) == 0 {
		return nil, false
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, false
	}
	tmp, err := os.CreateTemp(dir, "face-*.tmp")
	if err != nil {
		return nil, false
	}
	_, werr := tmp.Write(face)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), cached) != nil {
		os.Remove(tmp.Name())
		return nil, false
	}
	return mapFontFile(cached)
}
