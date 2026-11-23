package htmlcss

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unsafe"
)

// fixtureCSS is the <style> text of every layout fixture (a varied corpus:
// :has, nesting, @container, @keyframes, @property, @font-face, …).
func fixtureCSS(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("testdata/layout/*.html")
	re := regexp.MustCompile(`(?s)<style[^>]*>(.*?)</style>`)
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			out = append(out, m[1])
		}
	}
	if len(out) < 50 {
		t.Fatalf("only %d fixture stylesheets", len(out))
	}
	return out
}

// Merging separately parsed parts gives the Stylesheet the concatenated
// text parses to — every field, so a field added to Stylesheet that
// mergeSheets does not merge fails here.
func TestMergeSheetsEqualsParse(t *testing.T) {
	css := fixtureCSS(t)
	vp := viewportSize{1280, 800}
	checked := 0
	for i := 0; i+5 <= len(css); i += 5 {
		group := css[i : i+5]
		parts := make([]*Stylesheet, len(group))
		layered := false
		for j, text := range group {
			parts[j] = parseCSSIn(text, vp)
			layered = layered || parts[j].layered
		}
		if layered {
			continue // layer ranks are document-wide: SetCSSSheets parses the join
		}
		got := mergeSheets(parts)
		want := parseCSSIn(strings.Join(group, "\n"), vp)
		if !reflect.DeepEqual(got, want) {
			gv, wv := reflect.ValueOf(got).Elem(), reflect.ValueOf(want).Elem()
			field := func(v reflect.Value) any { // unexported fields too
				return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem().Interface()
			}
			for f := 0; f < gv.NumField(); f++ {
				if !reflect.DeepEqual(field(gv.Field(f)), field(wv.Field(f))) {
					t.Errorf("parts %d..%d: field %s differs", i, i+4, gv.Type().Field(f).Name)
				}
			}
		}
		checked++
	}
	if checked < 10 {
		t.Fatalf("only %d groups checked", checked)
	}
}

// SetCSSSheets styles like SetCSS of the joined text, parses each sheet
// text once, and restyles only what added or removed sheets can match.
func TestSetCSSSheets(t *testing.T) {
	base := `p { color: #000000 }`
	eng, _, _, _, p1, _, p3, _ := scopedFixture(t, base)
	p3.SetClass("hot")
	eng.SetCSSSheets([]string{base})
	eng.FlushPendingStyles()
	if eng.CSS() != base {
		t.Fatalf("CSS() = %q", eng.CSS())
	}

	full := eng.stats.FullRestyles
	before := eng.styled
	hot := ".hot { color: #ff0000 }"
	eng.SetCSSSheets([]string{base, hot})
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("an added sheet with a class rule restyled the whole document")
	}
	if walked := eng.styled - before; walked > 2 {
		t.Errorf("added sheet restyled %d elements, want only the .hot one", walked)
	}
	if c := p3.lastCS.Color; c.R < 0.9 {
		t.Errorf("p3 (.hot) color = %+v, want red", c)
	}
	if c := p1.lastCS.Color; c.R > 0.1 {
		t.Errorf("p1 color = %+v, want black", c)
	}
	parsedHot := eng.partCache.get(hot)

	// Inserted before (antd prepends): keyed, and the parse is reused.
	green := ".hot { color: #00ff00 }"
	eng.SetCSSSheets([]string{green, base, hot})
	eng.FlushPendingStyles()
	if eng.stats.FullRestyles != full {
		t.Fatal("a prepended keyed sheet restyled the whole document")
	}
	if eng.partSheets[2] != parsedHot {
		t.Error("an unchanged sheet was parsed again")
	}
	if c := p3.lastCS.Color; c.R < 0.9 {
		t.Errorf("p3 color = %+v, want red (the later .hot rule wins)", c)
	}

	// Removing a sheet restores the cascade.
	eng.SetCSSSheets([]string{green, base})
	eng.FlushPendingStyles()
	if c := p3.lastCS.Color; c.G < 0.9 || c.R > 0.1 {
		t.Errorf("after removing .hot p3 color = %+v, want green", c)
	}

	// Reordering kept sheets changes the cascade: the whole document.
	n := eng.stats.FullRestyles
	eng.SetCSSSheets([]string{base, green})
	if eng.stats.FullRestyles == n {
		t.Error("reordered sheets did not restyle the whole document")
	}

	// A sheet with cascade layers is parsed with the rest (layer ranks
	// are document-wide).
	eng.SetCSSSheets([]string{"@layer a { p { color: #0000ff } }", base})
	eng.FlushPendingStyles()
	if eng.partsMode {
		t.Error("layered sheets stayed in parts mode")
	}
	if c := p1.lastCS.Color; c.R > 0.1 || c.B > 0.1 {
		t.Errorf("p1 color = %+v, want black (unlayered beats layered)", c)
	}

	// SetCSS leaves parts mode.
	eng.SetCSSSheets([]string{base})
	eng.SetCSS(base + "\n" + hot)
	if eng.partsMode || eng.CSS() != base+"\n"+hot {
		t.Errorf("SetCSS after SetCSSSheets: partsMode=%v CSS=%q", eng.partsMode, eng.CSS())
	}
}

// Media queries in parts follow the viewport.
func TestSetCSSSheetsViewport(t *testing.T) {
	base := `p { color: #000000 }`
	eng, _, _, _, p1, _, _, _ := scopedFixture(t, base)
	eng.SetCSSSheets([]string{base, "@media (max-width: 600px) { p { color: #ff0000 } }"})
	eng.SetViewport(1200, 800)
	eng.FlushPendingStyles()
	if c := p1.lastCS.Color; c.R > 0.1 {
		t.Fatalf("wide viewport: p1 color = %+v, want black", c)
	}
	eng.SetViewport(500, 800)
	eng.FlushPendingStyles()
	if c := p1.lastCS.Color; c.R < 0.9 {
		t.Fatalf("narrow viewport: p1 color = %+v, want red", c)
	}
}
