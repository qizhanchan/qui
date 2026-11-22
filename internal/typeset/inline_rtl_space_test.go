package typeset

import (
	"strings"
	"testing"

	"github.com/qizhanchan/qui/internal/gfx"
)

// The space between two right-to-left words is a fragment of its own: in
// an RTL fragment's text it would be shaped to the far side of the word,
// gluing the words together (tailwindcss.com's Arabic names).
func TestInlineRTLWordSpaceIsItsOwnFragment(t *testing.T) {
	f := gfx.Font{Size: 14}
	for _, dir := range []TextDirection{TextDirectionLTR, TextDirectionRTL} {
		l := BuildInlineLayout([]InlineItem{{Text: "مديرة مشاريع", Font: f}}, InlineLayoutOptions{MaxWidth: 300, Wrap: true, BaseFont: f, Direction: dir})
		frags := l.Lines[0].Frags
		if len(frags) != 3 || frags[1].Text != " " {
			t.Fatalf("dir %v: fragments %+v", dir, frags)
		}
		for _, fr := range frags {
			if fr.Text != " " && strings.Contains(fr.Text, " ") {
				t.Fatalf("dir %v: a word fragment carries a space: %q", dir, fr.Text)
			}
		}
		if frags[0].Rect.X+frags[0].Rect.W > frags[2].Rect.X+0.5 {
			t.Fatalf("dir %v: words overlap: %+v", dir, frags)
		}
	}
}

// Tokens are ordered by where their own characters are drawn: the start
// of "English" is also the end offset of the Arabic run before it, and
// must not borrow that run's left edge.
func TestInlineMixedDirectionTokenOrder(t *testing.T) {
	f := gfx.Font{Size: 14}
	l := BuildInlineLayout([]InlineItem{{Text: "سارة أحمد English", Font: f}}, InlineLayoutOptions{MaxWidth: 300, Wrap: true, BaseFont: f, Direction: TextDirectionLTR})
	var ar, en float32 = -1, -1
	for _, fr := range l.Lines[0].Frags {
		switch {
		case strings.Contains(fr.Text, "English"):
			en = fr.Rect.X
		case strings.Contains(fr.Text, "سارة"):
			ar = fr.Rect.X
		}
	}
	if !(ar >= 0 && en > ar) {
		t.Fatalf("Arabic at %v, English at %v: English must follow the Arabic run", ar, en)
	}
}
