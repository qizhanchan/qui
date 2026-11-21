package htmlcss

import "testing"

// HTML § 15.4.3: align / hspace / vspace / border on embedded content.
func TestPresentationalHintsEmbeddedContent(t *testing.T) {
	doc := ParseHTML(`<img src=a.gif align=left hspace=3 vspace=4 border=2><iframe frameborder=0 align=middle></iframe>`)
	got := func(tag string) map[string]string {
		m := map[string]string{}
		for _, d := range presentationalHints(findTag(doc, tag)) {
			m[d.Property] = d.Value
		}
		return m
	}
	img := got("img")
	for p, want := range map[string]string{
		"float": "left", "margin-left": "3px", "margin-right": "3px", "margin-top": "4px",
		"margin-bottom": "4px", "border-width": "2px", "border-style": "solid",
	} {
		if img[p] != want {
			t.Errorf("img %s = %q, want %q", p, img[p], want)
		}
	}
	ifr := got("iframe")
	if ifr["vertical-align"] != "-webkit-baseline-middle" || ifr["border-width"] != "0" {
		t.Errorf("iframe hints = %v", ifr)
	}
}
