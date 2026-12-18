package htmlcss

import (
	"maps"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/fonts/jetbrainsmono"
)

// TestFontFamilyListPicksFirstInstalled: a fallback list resolves to the
// first family that is registered, not blindly to the first entry.
func TestFontFamilyListPicksFirstInstalled(t *testing.T) {
	const fam = "QUI Test Fallback Family"
	if err := qui.LoadFontVariantFromBytes(fam, qui.FontWeightNormal, false, jetbrainsmono.Regular()); err != nil {
		t.Fatalf("register: %v", err)
	}
	cases := []struct{ decl, want string }{
		{`"Not Installed Sans", '` + fam + `', Arial, sans-serif`, fam},
		{`'` + fam + `', Arial`, fam},
		// Nothing installed: keep the author's first choice (renders with
		// the default face).
		{`"Not Installed Sans", Nope, sans-serif`, "Not Installed Sans"},
		// A generic keyword ends the search: families after it are not
		// consulted (it already means "the default face").
		{`Nope, sans-serif, '` + fam + `'`, "Nope"},
	}
	for _, c := range cases {
		cs := computeFor(`<body><p class="x">hi</p></body>`, `.x { font-family: `+c.decl+` }`,
			func(r *Node) *Node { return nthOfTag(r, "p", 0) })
		if cs.FontFamily != c.want {
			t.Errorf("font-family: %s -> %q, want %q", c.decl, cs.FontFamily, c.want)
		}
	}
	// The font shorthand goes through the same resolution.
	cs := computeFor(`<body><p class="x">hi</p></body>`, `.x { font: 14px "Nope Sans", '`+fam+`', sans-serif }`,
		func(r *Node) *Node { return nthOfTag(r, "p", 0) })
	if cs.FontFamily != fam {
		t.Errorf("font shorthand family = %q, want %q", cs.FontFamily, fam)
	}
}

// TestFontFamilyListFallbacks: the registered families after the primary
// in the author's list become per-character fallbacks, ahead of the user
// and system fallbacks in the font's face chain (css-fonts-4 §5.2).
func TestFontFamilyListFallbacks(t *testing.T) {
	const a, b = "QUI Test Fallback A", "QUI Test Fallback B"
	if err := qui.LoadFontVariantFromBytes(a, qui.FontWeightNormal, false, jetbrainsmono.Regular()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := qui.LoadFontVariantFromBytes(b, qui.FontWeightNormal, false, jetbrainsmono.Bold()); err != nil {
		t.Fatalf("register: %v", err)
	}
	cs := computeFor(`<body><p class="x">hi <b>x</b></p></body>`,
		`.x { font-family: Nope, '`+a+`', Missing, "`+b+`", sans-serif }`,
		func(r *Node) *Node { return nthOfTag(r, "b", 0) })
	if cs.FontFamily != a || cs.FontFallbacks != b {
		t.Fatalf("family %q fallbacks %q, want %q / %q", cs.FontFamily, cs.FontFallbacks, a, b)
	}
	plain := qui.GetFontFacesFor(qui.Font{Family: a, Size: 13})
	chain := qui.GetFontFacesFor(fontFrom(cs))
	if len(chain) != len(plain)+1 {
		t.Fatalf("chain has %d faces, want %d (one author fallback)", len(chain), len(plain)+1)
	}
}

// TestFontDescriptionFields: font-variant-*, font-kerning,
// font-variation-settings and font-stretch reach qui.Font, the
// font-variant shorthand expands, and `font` resets them (P7 5a).
func TestFontDescriptionFields(t *testing.T) {
	pick := func(r *Node) *Node { return nthOfTag(r, "b", 0) }
	html := `<body><p class="x">a <b class="y">b</b></p></body>`
	cases := []struct {
		css      string
		features string
		caps     bool
		vars     map[string]float32
	}{
		{`.y { font-variant-numeric: tabular-nums slashed-zero; font-kerning: none }`, "tnum zero -kern", false, nil},
		{`.y { font-variant: small-caps oldstyle-nums no-common-ligatures }`, "-liga -clig onum", true, nil},
		{`.x { font-variant-caps: all-small-caps; font-feature-settings: "ss01" }`, "c2sc ss01=1", true, nil},
		{`.x { font-variant-numeric: tabular-nums } .y { font-variant-position: super }`, "tnum sups", false, nil},
		{`.y { font-variation-settings: "wght" 650, 'GRAD' -20; font-stretch: condensed }`, "", false, map[string]float32{"wght": 650, "GRAD": -20, "wdth": 75}},
		{`.y { font-stretch: 112.5%; font-variation-settings: "wdth" 90 }`, "", false, map[string]float32{"wdth": 90}},
		// `font` resets the variant longhands set before it.
		{`.y { font-variant-numeric: tabular-nums; font-variant-caps: small-caps; font: 12px serif }`, "", false, nil},
		{`.y { font: small-caps condensed 12px serif }`, "", true, map[string]float32{"wdth": 75}},
		// Invalid values leave the inherited switches alone.
		{`.x { font-variant-numeric: tabular-nums } .y { font-variant-numeric: tabular-nums proportional-nums }`, "tnum", false, nil},
	}
	for _, c := range cases {
		cs := computeFor(html, c.css, pick)
		f := fontFrom(cs)
		got := strings.Join(f.Features, " ")
		if got != c.features || f.SmallCaps != c.caps || !maps.Equal(f.Variations, c.vars) {
			t.Errorf("%s:\n  features %q caps %v vars %v\n  want     %q caps %v vars %v", c.css, got, f.SmallCaps, f.Variations, c.features, c.caps, c.vars)
		}
	}
}
