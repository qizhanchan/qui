package htmlcss

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/qizhanchan/qui"
)

// Differential test: qui's computed styles against real Chrome.
//
// Each fixture in testdata/style is an HTML page (<name>.html).
// widgets/scripts/web/dom-style.mjs loads it in Chrome and records
// getComputedStyle for every element with an id over a fixed property list;
// the result is committed as <name>.golden.json, so this test never needs
// Chrome.
//
// Here the same page is styled through htmlcss and each id'd element's
// resolved ComputedStyle is serialized the way getComputedStyle formats it
// ("16px", "rgb(26, 102, 230)", "700", "normal"), then compared property by
// property — lengths within 0.05px, colors within 1 per channel. It checks
// the cascade, inheritance, var() and unit resolution; layout is
// TestDOMLayout's job.
//
// Refresh the goldens (needs Chrome + puppeteer-core, see the script):
//
//	REFRESH_REF=1 go test ./htmlcss -run DOMStyle
//
// A difference qui knowingly has goes in domStyleAllowlist with its gap and
// reason; an entry that matches no difference fails the test.
//
// Properties a golden was recorded without are not compared, so extending
// PROPS in dom-style.mjs leaves older goldens' meaning unchanged.

// domStyleAllow excuses the properties matching prop of the ids matching
// id in the fixtures matching fixture (path.Match patterns; prop may list
// several, comma-separated, for one difference that shows in more than one
// property, e.g. color and the border-top-color that follows it). gap is the
// merged-audit gap ID ("01:H7") or a "qui:<topic>", as for domLayoutAllow.
type domStyleAllow struct {
	fixture, id, prop, gap, reason string
}

var domStyleAllowlist = []domStyleAllow{
	// qui models a list item as a block plus a hung marker (listmarker.go)
	// rather than a distinct display type.
	{"*", "li", "display", "qui:list-item-display", "list-item computes as block: qui lays a list item out as a block plus its marker"},

	// Native appearance: Chrome reports CSS values its native theme then
	// paints over; qui's backing widgets paint that chrome themselves.
	{"controls", "text", "*", "qui:native-controls", "a text field's border / padding / face are the backing Input's own chrome, not CSS"},
	{"controls", "area", "*", "qui:native-controls", "a textarea's border / padding / face are the backing TextArea's own chrome, not CSS"},
	{"controls", "select", "*", "qui:native-controls", "a select's border / face are the backing Select's own chrome, not CSS"},
	{"controls", "hr", "*", "qui:native-controls", "<hr> is drawn as a rule widget, not a CSS inset border"},
	{"controls", "button", "border-*", "qui:native-controls", "the push-button border is styled as Chrome paints it (1px #767676, rounded), not the 2px outset it reports"},
	{"controls", "submit", "border-*", "qui:native-controls", "the push-button border is styled as Chrome paints it (1px #767676, rounded), not the 2px outset it reports"},
	{"controls", "button", "padding-*", "qui:native-controls", "1px of the 2px border Chrome reports is padding here, beside the 1px painted hairline (same outer size)"},
	{"controls", "submit", "padding-*", "qui:native-controls", "1px of the 2px border Chrome reports is padding here, beside the 1px painted hairline (same outer size)"},
	{"controls", "submit", "white-space", "qui:native-controls", "an input button's value renders as a label: white-space isn't modeled"},
	{"controls", "fieldset", "border-top-color", "05:L16", "the fieldset's 2px groove border is painted solid (no groove style) in its dark tone"},

	// RFC 0006 P0 baseline: invalid declarations (invalid.html). Until parse-time validation lands (01 step 4), an invalid value still wins the cascade.
	{"invalid", "color", "color,border-top-color", "01:H7", "color: bogus overrides the earlier color: red instead of being dropped"},
	{"invalid", "bg-bogus", "background-color", "01:H7", "background-color: notacolor overrides the earlier valid color"},
	{"invalid", "margin", "margin-left", "01:H7", "an invalid margin shorthand evicts the earlier margin-left: 5px"},
	{"invalid", "border", "border-top-width,border-top-color", "01:H7", "an invalid border-top shorthand (7px bogus) applies its width and drops the color"},
	{"invalid", "padding", "padding-*", "01:M5", "padding: 10px bogus applies 10px and zeroes the bad component instead of dropping the declaration"},
	{"invalid", "width", "width", "01:M2", "the unitless width: 100 is taken as 100px instead of being dropped"},
	{"invalid", "height", "height", "01:M2", "the unitless height: 40 is taken as 40px instead of being dropped"},
	{"invalid", "ls", "letter-spacing", "01:M2", "the unitless letter-spacing: 3 is taken as 3px instead of being dropped"},
	{"invalid", "fs-neg", "font-size", "01:H7", "a negative font-size is applied instead of being dropped"},
	{"invalid", "fstyle", "font-style", "01:H7", "font-style: bogus resets italic instead of being dropped"},
	{"invalid", "lh", "line-height", "01:H7", "a negative line-height resets the earlier 24px instead of being dropped"},
	{"invalid", "op", "opacity", "01:H7", "opacity: bogus resets the earlier 0.5 instead of being dropped"},
	{"invalid", "ws", "white-space", "01:H7", "white-space: bogus resets nowrap instead of being dropped"},
	{"invalid", "ta", "text-align", "01:H7", "text-align: bogus resets center instead of being dropped"},
	{"invalid", "tt", "text-transform", "01:H7", "text-transform: bogus is kept as the computed value"},
	{"invalid", "mw", "max-width", "01:H7", "a negative max-width is applied (as the 1/1024 zero sentinel) instead of being dropped"},
	{"invalid", "display", "display", "01:H7", "display: bogus is kept as the computed value"},
	{"invalid", "position", "position", "01:H7", "position: bogus is kept as the computed value"},
	{"invalid", "visibility", "visibility", "01:H7", "visibility: bogus resets hidden instead of being dropped"},
	{"invalid", "flex", "flex-grow,flex-shrink", "01:H7", "a negative flex-grow and flex-shrink: bogus override the earlier valid values"},
	{"invalid", "radius", "border-top-left-radius", "01:H7", "a negative border radius is applied instead of being dropped"},
	{"invalid", "boxsizing", "box-sizing", "01:H7", "box-sizing: bogus is kept as the computed value"},
	{"invalid", "ws-sp", "word-spacing", "01:H7", "word-spacing: bogus resets the earlier 4px instead of being dropped"},
	{"invalid", "rgb-*", "color,border-top-color", "05:H01", "rgb() with a bad component, alpha or argument count parses leniently instead of being invalid"},
	{"invalid", "color-fn", "color,border-top-color", "05:H08", "an unknown color() function does not fall back to the earlier color"},
	{"invalid", "fw-*", "font-weight", "05:L02", "font-weight outside [1, 1000] is accepted"},
	{"invalid", "pe", "pointer-events", "05:L05", "pointer-events: bogus overrides the inherited none"},
	{"invalid", "tdl", "text-decoration-line", "05:L14", "text-decoration-line matches substrings (bogusunderline reads as underline)"},
	{"invalid", "ts-neg", "text-shadow", "05:M09", "a negative text-shadow blur is accepted (clamped) instead of invalidating the declaration"},

	// CSS-wide keywords and all (keywords.html).
	{"keywords", "all-initial", "color,border-top-color,display,font-size,font-weight,letter-spacing,line-height,text-align,text-transform,white-space", "01:H4", "the all shorthand is not implemented (all: initial)"},
	{"keywords", "all-then-color", "display,font-size,font-weight,letter-spacing,line-height,text-align,text-transform,white-space", "01:H4", "the all shorthand is not implemented (all: initial before color)"},
	{"keywords", "all-inherit", "background-color,border-top-color,border-top-width,margin-left,opacity,padding-left", "01:H4", "the all shorthand is not implemented (all: inherit)"},
	{"keywords", "all-unset", "display", "01:H4", "the all shorthand is not implemented (all: unset)"},
	{"keywords", "color-then-all", "color,border-top-color,display", "01:H4", "the all shorthand is not implemented (all: unset after color)"},
	{"keywords", "d-revert", "display", "01:H5", "revert acts as unset: display falls to inline instead of the UA block"},
	{"keywords", "m-revert", "margin-top,margin-bottom", "01:H5", "revert does not roll back to the UA margins"},
	{"keywords", "fw-revert", "font-weight", "01:H5", "revert does not roll back to the UA bold of <strong>"},
	{"keywords", "c-revert", "color,border-top-color", "01:H5", "revert does not roll back to the UA link color"},
	{"keywords", "pl-inherit", "padding-left", "01:M11", "inherit re-resolves the parent's specified 2em against the child's font size"},
	{"keywords", "rl", "color,border-top-color,padding-top", "01:H9", "revert-layer is not a CSS-wide keyword"},

	// Cascade layers (layers.html).
	{"layers", "imp-reversed", "color,border-top-color", "01:M6", "!important does not reverse layer order"},
	{"layers", "imp-layered", "color,border-top-color", "01:M6", "layered !important does not beat unlayered !important"},
	{"layers", "padding", "padding-left", "01:M6", "!important does not reverse layer order"},
	{"layers", "sub-after", "color,border-top-color", "01:M6", "a nested layer c.d sorts after its parent layer c's own rules"},

	// Units (units.html).
	{"units", "font-rem", "font-size", "01:H1", "rem in the font shorthand resolves against 16px, not the root font size"},
	{"units", "font-rem-quoted", "font-size", "01:H1", "rem in a value holding quotes is not rewritten and resolves against 16px"},
	{"units", "abs-*", "margin-*,padding-left,text-indent", "01:L4", "absolute units in/cm/mm/Q/pc are not parsed"},
	{"units", "rel-lh", "margin-*,padding-*", "01:M18", "lh, rlh, rex and rch are not parsed"},
	{"units", "rel-ric", "margin-*", "01:M18", "ric and rcap are not parsed"},
	{"units", "rel-font", "padding-left", "01:M18", "cap is approximated"},
	{"units", "fs-[ec][xh]", "font-size", "01:M18", "font-size's own ex / ch do not resolve against the parent's font"},
	{"units", "op-*", "opacity", "01:M1", "opacity takes no percentage or calc()"},

	// Custom properties, var() and env() (vars.html).
	{"vars", "cycle-self", "color,border-top-color", "01:M3", "a self-referencing custom property is rescued by its own fallback"},
	{"vars", "cycle-self-nofb", "color,border-top-color", "01:M3", "a self-referencing custom property is rescued by its own fallback"},
	{"vars", "cycle-two", "color,border-top-color,background-color", "01:M3", "a two-element cycle with fallbacks is not guaranteed-invalid"},
	{"vars", "env-*", "margin-*,padding-left", "01:H2", "env() is not implemented"},
	{"vars", "logical*", "margin-*,padding-top,padding-bottom", "01:M4", "var() in a logical shorthand is split before substitution"},
	{"vars", "token-px", "margin-left", "01:M15", "var(--n)px concatenates into a length instead of staying two tokens"},
}

type domStyleGolden struct {
	Fixture string                       `json:"fixture"`
	Styles  map[string]map[string]string `json:"styles"`
}

func TestDOMStyle(t *testing.T) {
	dir := filepath.Join("testdata", "style")
	// Fixtures measuring font-relative units load GoRegular (as the layout
	// fixtures do); register the same face.
	if err := qui.LoadFontVariantFromBytes("GoRegular", qui.FontWeightNormal, false, goregular.TTF); err != nil {
		t.Fatalf("register GoRegular: %v", err)
	}
	if os.Getenv("REFRESH_REF") == "1" {
		node := os.Getenv("NODE_BIN")
		if node == "" {
			node = "node"
		}
		cmd := exec.Command(node, filepath.Join("..", "widgets", "scripts", "web", "dom-style.mjs"))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("regenerating goldens: %v (first run: npm ci --prefix widgets/scripts/web)", err)
		}
	}
	pages, err := filepath.Glob(filepath.Join(dir, "*.html"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("no fixtures in %s (%v)", dir, err)
	}
	used := make([]bool, len(domStyleAllowlist))
	for _, p := range pages {
		name := strings.TrimSuffix(filepath.Base(p), ".html")
		t.Run(name, func(t *testing.T) { runDOMStyleFixture(t, dir, name, used) })
	}
	if t.Failed() {
		return
	}
	for i, a := range domStyleAllowlist {
		if !used[i] {
			t.Errorf("allowlist entry {%s / %s / %s} matches no difference any more — qui agrees with Chrome now, delete it",
				a.fixture, a.id, a.prop)
		}
	}
}

func runDOMStyleFixture(t *testing.T, dir, name string, used []bool) {
	html, err := os.ReadFile(filepath.Join(dir, name+".html"))
	if err != nil {
		t.Fatal(err)
	}
	var golden domStyleGolden
	readJSON(t, filepath.Join(dir, name+".golden.json"), &golden)
	// Styled as a document, as Chrome loads the page: :root and rem then
	// mean the <html> element, and vh the 480px viewport (VIEWPORT in
	// dom-style.mjs).
	res := RenderDoc(string(html), "", Options{ViewportWidth: 640, ViewportHeight: 480, DocumentRoot: true})

	ids := make([]string, 0, len(golden.Styles))
	for id := range golden.Styles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var diffs []string
	for _, id := range ids {
		el, _ := res.ByID[id].(*El)
		if el == nil || el.lastCS == nil {
			diffs = append(diffs, fmt.Sprintf("#%s: no styled El", id))
			continue
		}
		props := make([]string, 0, len(golden.Styles[id]))
		for p := range golden.Styles[id] {
			props = append(props, p)
		}
		sort.Strings(props)
		var bad []string
		for _, p := range props {
			want := golden.Styles[id][p]
			got, ok := cssValue(el.lastCS, p)
			if !ok || sameCSSValue(p, want, got) {
				continue
			}
			if domStyleExcuse(name, id, p, used) {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s chrome=%q qui=%q", p, want, got))
		}
		if len(bad) > 0 {
			diffs = append(diffs, fmt.Sprintf("#%s: %s", id, strings.Join(bad, ", ")))
		}
	}
	if len(diffs) > 0 {
		t.Errorf("%d elements differ from Chrome:\n  %s", len(diffs), strings.Join(diffs, "\n  "))
	}
}

func domStyleExcuse(fixture, id, prop string, used []bool) bool {
	excused := false
	for i, a := range domStyleAllowlist {
		f, _ := path.Match(a.fixture, fixture)
		d, _ := path.Match(a.id, id)
		p := false
		for _, pat := range strings.Split(a.prop, ",") {
			if ok, _ := path.Match(pat, prop); ok {
				p = true
			}
		}
		if f && d && p {
			used[i] = true
			excused = true
		}
	}
	return excused
}

func cssPx(v float32) string { return strconv.FormatFloat(float64(v), 'f', -1, 32) + "px" }

func cssColor(c qui.Color) string {
	r, g, b := math.Round(float64(c.R)*255), math.Round(float64(c.G)*255), math.Round(float64(c.B)*255)
	if c.A >= 1 {
		return fmt.Sprintf("rgb(%d, %d, %d)", int(r), int(g), int(b))
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %s)", int(r), int(g), int(b),
		strconv.FormatFloat(float64(c.A), 'f', -1, 32))
}

// cssValue serializes one property of a resolved ComputedStyle the way
// getComputedStyle does. ok is false for a property it doesn't model.
func cssValue(cs *ComputedStyle, prop string) (string, bool) {
	side := func(in qui.Insets, s string) float32 {
		switch s {
		case "top":
			return in.Top
		case "right":
			return in.Right
		case "bottom":
			return in.Bottom
		}
		return in.Left
	}
	switch prop {
	case "display":
		if cs.Display == "" {
			return "inline", true
		}
		return cs.Display, true
	case "visibility":
		if cs.Hidden {
			return "hidden", true
		}
		return "visible", true
	case "position":
		if cs.Position == "" {
			return "static", true
		}
		return cs.Position, true
	case "opacity":
		if !cs.HasOpacity {
			return "1", true
		}
		return strconv.FormatFloat(float64(cs.Opacity), 'f', -1, 32), true
	case "color":
		return cssColor(cs.Color), true
	case "background-color":
		if !cs.HasBackground {
			return "rgba(0, 0, 0, 0)", true
		}
		return cssColor(cs.Background), true
	case "font-size":
		return cssPx(cs.FontSize), true
	case "font-weight":
		return strconv.Itoa(int(cs.FontWeight)), true
	case "font-style":
		if cs.Italic {
			return "italic", true
		}
		return "normal", true
	case "line-height":
		switch {
		case cs.LineHeightPx > 0:
			return cssPx(cs.LineHeightPx), true
		case cs.LineHeight <= 0:
			return "normal", true
		}
		return cssPx(cs.LineHeight * cs.FontSize), true
	case "text-align":
		switch cs.TextAlign {
		case qui.TextAlignCenter:
			return "center", true
		case qui.TextAlignEnd:
			return "end", true
		case qui.TextAlignJustify:
			return "justify", true
		}
		return "start", true
	case "text-transform":
		if cs.TextTransform == "" {
			return "none", true
		}
		return cs.TextTransform, true
	case "letter-spacing":
		if cs.LetterSpacing == 0 {
			return "normal", true
		}
		return cssPx(cs.LetterSpacing), true
	case "text-decoration-line":
		var parts []string
		if cs.Underline {
			parts = append(parts, "underline")
		}
		if cs.Overline {
			parts = append(parts, "overline")
		}
		if cs.LineThrough {
			parts = append(parts, "line-through")
		}
		if len(parts) == 0 {
			return "none", true
		}
		return strings.Join(parts, " "), true
	case "white-space":
		switch {
		case cs.PreserveWS && cs.NoWrap:
			return "pre", true
		case cs.PreserveWS:
			return "pre-wrap", true
		case cs.PreserveNL:
			return "pre-line", true
		case cs.NoWrap:
			return "nowrap", true
		}
		return "normal", true
	case "box-sizing":
		if cs.BoxSizing == "" {
			return "content-box", true
		}
		return cs.BoxSizing, true
	case "flex-grow":
		return strconv.FormatFloat(float64(cs.FlexGrow), 'f', -1, 32), true
	case "flex-shrink":
		if !cs.HasFlexShrink {
			return "1", true
		}
		return strconv.FormatFloat(float64(cs.FlexShrink), 'f', -1, 32), true
	case "border-top-color":
		c := cs.BorderColor
		if cs.HasSideBorders && cs.SideColors.Top.A > 0 {
			c = cs.SideColors.Top
		}
		if !cs.HasBorder && !cs.HasSideBorders {
			c = cs.Color // initial: currentColor
		}
		return cssColor(c), true
	case "width", "height":
		// A percentage or auto size is a used value (layout's job):
		// compared only where qui holds a fixed length.
		has, v, pct, expr := cs.HasWidth, cs.Width, cs.WidthPct, cs.widthExpr
		if prop == "height" {
			has, v, pct, expr = cs.HasHeight, cs.Height, cs.HeightPct, cs.heightExpr
		}
		if !has || pct != 0 || expr != "" {
			return "", false
		}
		return cssPx(v), true
	case "max-width":
		if cs.MaxWidthPct != 0 {
			return "", false
		}
		if cs.MaxWidth == 0 {
			return "none", true
		}
		return cssPx(cs.MaxWidth), true
	case "text-indent":
		return cssPx(cs.TextIndent), true
	case "word-spacing":
		return cssPx(cs.WordSpacing), true
	case "pointer-events":
		if cs.PointerNone {
			return "none", true
		}
		return "auto", true
	case "text-shadow":
		if len(cs.TextShadows) == 0 {
			return "none", true
		}
		parts := make([]string, len(cs.TextShadows))
		for i, sh := range cs.TextShadows {
			parts[i] = cssColor(sh.Color) + " " + cssPx(sh.X) + " " + cssPx(sh.Y) + " " + cssPx(sh.Blur)
		}
		return strings.Join(parts, ", "), true
	case "border-top-left-radius":
		r := cs.Radius
		if cs.Corners != (qui.CornerRadii{}) {
			r = cs.Corners.TL
		}
		return cssPx(r), true
	}
	for _, s := range []string{"top", "right", "bottom", "left"} {
		switch prop {
		case "margin-" + s:
			return cssPx(side(cs.Margin, s)), true
		case "padding-" + s:
			return cssPx(side(cs.Padding, s)), true
		case "border-" + s + "-width":
			if cs.HasSideBorders {
				return cssPx(side(cs.SideWidths, s)), true
			}
			return cssPx(cs.BorderWidth), true
		}
	}
	return "", false
}

// sameCSSValue compares a Chrome computed value with qui's serialization:
// lengths within 0.05px, colors within 1 per channel, `left` / `right`
// text-align against qui's start / end, the rest exactly.
func sameCSSValue(prop, want, got string) bool {
	if want == got {
		return true
	}
	if prop == "text-align" {
		return (want == "left" && got == "start") || (want == "right" && got == "end")
	}
	if strings.HasSuffix(want, "px") && strings.HasSuffix(got, "px") {
		w, e1 := strconv.ParseFloat(strings.TrimSuffix(want, "px"), 64)
		g, e2 := strconv.ParseFloat(strings.TrimSuffix(got, "px"), 64)
		return e1 == nil && e2 == nil && math.Abs(w-g) <= 0.05
	}
	if strings.HasPrefix(want, "rgb") && strings.HasPrefix(got, "rgb") {
		wv, gv := colorNums(want), colorNums(got)
		if len(wv) != 4 || len(gv) != 4 {
			return false
		}
		for i := range wv {
			tol := 1.0
			if i == 3 {
				tol = 0.01
			}
			if math.Abs(wv[i]-gv[i]) > tol {
				return false
			}
		}
		return true
	}
	return false
}

// colorNums parses rgb(...) / rgba(...) into r, g, b, a.
func colorNums(s string) []float64 {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "rgba("), "rgb("), ")")
	var out []float64
	for _, f := range strings.Split(s, ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(f), 64)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	if len(out) == 3 {
		out = append(out, 1)
	}
	return out
}
