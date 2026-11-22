package typeset

import (
	"bytes"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"

	gtfont "github.com/qizhanchan/qui/third_party/typesetting/font"

	"github.com/qizhanchan/qui/internal/gfx"
)

// TestFontSynthesis (css-fonts-4 §8.2): a regular face is slanted for
// italic unless font-synthesis-style is none;
// a regular face is emboldened for bold text, a bold face is not, and
// font-synthesis-weight: none turns it off.
func TestFontSynthesis(t *testing.T) {
	face := func(data []byte) *gtfont.Face {
		f, err := gtfont.ParseTTF(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	regular, bold := face(goregular.TTF), face(gobold.TTF)
	it := gfx.Font{Italic: true}
	if !SyntheticItalic(regular, it) {
		t.Error("regular face not slanted for italic")
	}
	if SyntheticItalic(regular, gfx.Font{Italic: true, NoSynthesis: gfx.SynthesisStyle}) {
		t.Error("font-synthesis-style: none still slants")
	}
	b := gfx.Font{Weight: gfx.FontWeightBold}
	if !RunNeedsSyntheticBold(regular, b) {
		t.Error("regular face not emboldened for bold")
	}
	if RunNeedsSyntheticBold(bold, b) {
		t.Error("bold face emboldened again")
	}
	if RunNeedsSyntheticBold(regular, gfx.Font{Weight: gfx.FontWeightBold, NoSynthesis: gfx.SynthesisWeight}) {
		t.Error("font-synthesis-weight: none still emboldens")
	}
}
