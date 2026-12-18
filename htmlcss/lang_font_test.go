package htmlcss

import "testing"

func TestLangScript(t *testing.T) {
	for lang, want := range map[string]string{
		"zh-CN": "Hans", "zh": "Hans", "zh-Hans-SG": "Hans", "zh-TW": "Hant", "zh-Hant": "Hant",
		"zh_HK": "Hant", "ja": "Jpan", "ja-JP": "Jpan", "ko-KR": "Kore", "en": "", "": "",
	} {
		if got := langScript(lang); got != want {
			t.Errorf("langScript(%q) = %q, want %q", lang, got, want)
		}
	}
}

// A generic family is remembered and inherited, so a descendant's lang
// can resolve it (firstFontFamilyGeneric reports the keyword).
func TestFirstFontFamilyGeneric(t *testing.T) {
	if _, g := firstFontFamilyGeneric(`"No Such Font", serif`); g != "serif" {
		t.Errorf("generic = %q, want serif", g)
	}
	if _, g := firstFontFamilyGeneric(`"No Such Font"`); g != "" {
		t.Errorf("generic = %q, want none", g)
	}
}

// <input type=image> is an image button: replaced content, no text field
// and none of the text field's UA padding / border.
func TestImageInputIsReplaced(t *testing.T) {
	g := wptRender(`<!DOCTYPE html><input type=image id=i width=29 height=24 alt=go>`, "", false)
	for _, e := range g.all() {
		if e.attrs["id"] == "i" {
			if !e.isImg() || e.isControl() {
				t.Fatalf("isImg %v isControl %v, want an image", e.isImg(), e.isControl())
			}
			if r := e.Bounds(); r.W != 29 || r.H != 24 {
				t.Fatalf("size %vx%v, want 29x24", r.W, r.H)
			}
			return
		}
	}
	t.Fatal("input not found")
}
