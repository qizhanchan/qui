package htmlcss

import (
	"encoding/json"
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// A CSS filter described as data and rebuilt filters an image the same
// way: what a host in another process runs is what the page asked for.
func TestFilterSurvivesDescription(t *testing.T) {
	for _, css := range []string{"blur(6px)", "blur(4px) saturate(1.8) brightness(.9)", "drop-shadow(2px 3px 4px rgba(0,0,0,.5))", "hue-rotate(40deg) contrast(1.2)"} {
		f, ok := parseFilter(css, 16)
		if !ok {
			t.Fatalf("%s did not parse", css)
		}
		steps, ok := DescribeFilter(f)
		if !ok {
			t.Fatalf("%s: not described", css)
		}
		raw, err := json.Marshal(steps)
		if err != nil {
			t.Fatal(err)
		}
		var back []FilterStep
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatal(err)
		}
		g, ok := BuildFilter(back)
		if !ok {
			t.Fatalf("%s: %s not rebuilt", css, raw)
		}
		src := image.NewRGBA(image.Rect(0, 0, 32, 32))
		for i := 0; i < len(src.Pix); i += 4 {
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = uint8(i), uint8(i/7), uint8(i/3), 255
		}
		cp := func() *image.RGBA { c := image.NewRGBA(src.Rect); copy(c.Pix, src.Pix); return c }
		a, b := f.ApplyImage(cp()), g.ApplyImage(cp())
		if bad, ok := qui.FramesClose(a, b, 0); !ok {
			t.Errorf("%s: rebuilt filter differs in %d pixels", css, bad)
		}
	}
}

// Steps from a process that is not trusted are bounded.
func TestBuildFilterRejectsOutOfBounds(t *testing.T) {
	nan := float32(0)
	nan = nan / nan
	for name, steps := range map[string][]FilterStep{
		"none":       nil,
		"huge blur":  {{Kind: "blur", Radius: 1e6}},
		"zero blur":  {{Kind: "blur"}},
		"nan blur":   {{Kind: "blur", Radius: nan}},
		"unknown":    {{Kind: "script"}},
		"no matrix":  {{Kind: "matrix"}},
		"nan matrix": {{Kind: "matrix", Matrix: &[20]float32{nan}}},
		"far shadow": {{Kind: "shadow", Radius: 2, Offset: [2]float32{1e5, 0}}},
		"too many":   {{Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}, {Kind: "blur", Radius: 1}},
	} {
		if _, ok := BuildFilter(steps); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}
