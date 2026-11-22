package cssprops

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Chrome is the reference for which declarations are valid (RFC 0006 §8:
// align with Chrome). testdata/chrome_supports.json records Chrome's
// CSS.supports(property, value) verdict for every candidate pair; the test
// below holds Validate to the same verdicts.
//
// Refresh (needs Chrome and the WPT / Blink / corpus checkouts):
//
//	CSSPROPS_CANDIDATES=/tmp/cand.json \
//	  CORPUS=…/q-browser/corpus go test ./htmlcss/internal/cssprops -run ChromeSupports
//	QUI_WEB_DIR=…/qui/widgets/scripts/web node gen/chrome-supports.mjs /tmp/cand.json testdata/chrome_supports.json

type chromeVerdict struct {
	P  string `json:"p"`
	V  string `json:"v"`
	OK bool   `json:"ok"`
	// Src names where the pair came from: wpt, blink-keyword or corpus.
	Src string `json:"src"`
}

// chromeDisagreements lists pairs whose verdict deliberately differs from
// Chrome's, each with the reason. Keep it short: a difference here is a
// behaviour difference on real pages.
var chromeDisagreements = map[[2]string]string{
	// Prose constraints the grammar engine does not model yet.
	{"clip-path", `path(" ")`}:                                                                                          "path() data is not parsed (SVG path grammar)",
	{"clip-path", `path(evenodd, "")`}:                                                                                  "path() data is not parsed (SVG path grammar)",
	{"offset-path", `path(" ")`}:                                                                                        "path() data is not parsed (SVG path grammar)",
	{"offset-path", `path("")`}:                                                                                         "path() data is not parsed (SVG path grammar)",
	{"offset-path", `path("M 20 30 A 60 70 80")`}:                                                                       "path() data is not parsed (SVG path grammar)",
	{"shape-outside", `path('')`}:                                                                                       "path() data is not parsed (SVG path grammar)",
	{"shape-outside", `path(evenodd, 'not-a-path')`}:                                                                    "path() data is not parsed (SVG path grammar)",
	{"offset-path", `path(evenodd, "M 0 0 H 100")`}:                                                                     "Chrome's offset-path path() takes no fill rule",
	{"offset-path", `path(nonzero, "M 0 0 H 100")`}:                                                                     "Chrome's offset-path path() takes no fill rule",
	{"clip-path", `polygon(round -1px, 1px 2px)`}:                                                                       "polygon(round …) radius sign is a prose constraint",
	{"offset-path", `polygon(round -1px, 1px 2px)`}:                                                                     "polygon(round …) radius sign is a prose constraint",
	{"list-style-type", `symbols(alphabetic "a")`}:                                                                      "symbols() arity per type is a prose constraint",
	{"list-style-type", `symbols(numeric "n")`}:                                                                         "symbols() arity per type is a prose constraint",
	{"list-style", `symbols(numeric "a")`}:                                                                              "symbols() arity per type is a prose constraint",
	{"list-style-type", `symbols(fixed url("https://example.com"))`}:                                                    "Chrome has no image symbols",
	{"mask", `margin-box`}:                                                                                              "Chrome's mask shorthand rejects margin-box",
	{"animation-name", `""`}:                                                                                            "an empty <string> keyframes name is a prose constraint",
	{"timeline-scope", `all`}:                                                                                           "Blink lists the keyword but does not parse it yet",
	{"window-drag", `no-drag`}:                                                                                          "Blink lists the property but it is off in stable",
	{"-webkit-transform", `perspective(1000)`}:                                                                          "-webkit-transform's unitless perspective() is legacy-only",
	{"-webkit-transform", `perspective(25)`}:                                                                            "-webkit-transform's unitless perspective() is legacy-only",
	{"font-palette", `palette-mix(          light 30%, dark)`}:                                                          "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in oklab, dark,     light,     --foo)`}:                                               "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark  0%)`}:                                                                 "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark  0%, light  0%, --foo 0%)`}:                                            "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark 100%)`}:                                                                "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark 30%, light 60%, --foo 90%)`}:                                           "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark 50%)`}:                                                                 "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark 50%, light 30%, --foo 20%)`}:                                           "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark 50%, light,     --foo)`}:                                               "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark)`}:                                                                     "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark,     light 25%, --foo 25%)`}:                                           "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark,     light,     --foo)`}:                                               "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(in srgb,  dark,     light,     --foo,     --bar)`}:                                    "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(palette-mix(in srgb, light 30%, normal) 20%, dark)`}:                                  "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"font-palette", `palette-mix(palette-mix(in srgb, light 30%, normal) 30%, palette-mix(in srgb, --foo 30%, dark))`}: "n-ary palette-mix(): Chromium tip passes these (-expected.txt); the recorded Chrome predates it",
	{"color", `rgb(sign(0% - 0px), 0, 0)`}:                                                                              "sign() of a mixed percentage/length type resolves to <number> in Chrome",
}

func TestChromeSupports(t *testing.T) {
	if out := os.Getenv("CSSPROPS_CANDIDATES"); out != "" {
		writeCandidates(t, out)
		return
	}
	b, err := os.ReadFile("testdata/chrome_supports.json")
	if err != nil {
		t.Skip("no Chrome verdicts recorded")
	}
	var vs []chromeVerdict
	if err := json.Unmarshal(b, &vs); err != nil {
		t.Fatal(err)
	}
	bySrc := map[string][2]int{}
	var bad []string
	for _, v := range vs {
		got := Validate(v.P, FromSyntax(csssyntax.ParseComponentValues(v.V))).Status != Invalid
		c := bySrc[v.Src]
		c[0]++
		if got == v.OK {
			c[1]++
		} else if _, ok := chromeDisagreements[[2]string{v.P, v.V}]; !ok {
			want := "invalid"
			if v.OK {
				want = "valid"
			}
			bad = append(bad, v.Src+"  "+v.P+": "+v.V+"  (Chrome: "+want+")")
		}
		bySrc[v.Src] = c
	}
	for src, c := range bySrc {
		t.Logf("%-14s %d/%d agree with Chrome", src, c[1], c[0])
	}
	sort.Strings(bad)
	for _, s := range bad {
		t.Error(s)
	}
}

// writeCandidates gathers (property, value) pairs: the WPT parsing cases,
// every keyword Blink's css_properties.json5 lists for a property, and every
// declaration in the frozen q-browser corpus ($CORPUS).
func writeCandidates(t *testing.T, out string) {
	seen := map[[2]string]bool{}
	var cand []chromeVerdict
	add := func(p, v, src string) {
		k := [2]string{p, v}
		if p == "" || v == "" || seen[k] {
			return
		}
		seen[k] = true
		cand = append(cand, chromeVerdict{P: p, V: v, Src: src})
	}
	for _, c := range loadWPT(t) {
		add(c.Property, c.Value, "wpt")
	}
	json5 := "/opt/cpp_work/chromium/src/third_party/blink/renderer/core/css/css_properties.json5"
	if b, err := os.ReadFile(json5); err == nil {
		entry := regexp.MustCompile(`(?s)\{\s*name: "([^"]+)",(.*?)\n\s{4}\}`)
		kws := regexp.MustCompile(`keywords: \[([^\]]*)\]`)
		for _, m := range entry.FindAllStringSubmatch(string(b), -1) {
			k := kws.FindStringSubmatch(m[2])
			if k == nil {
				continue
			}
			for _, kw := range strings.Split(k[1], ",") {
				kw = strings.Trim(strings.TrimSpace(kw), `"`)
				add(m[1], kw, "blink-keyword")
			}
		}
	}
	if root := os.Getenv("CORPUS"); root != "" {
		filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.Contains(p, "/res/") || info.Size() > 8<<20 {
				return nil
			}
			b, _ := os.ReadFile(p)
			s := string(b)
			addDecls := func(ds []csssyntax.Declaration) {
				for _, d := range ds {
					if !strings.HasPrefix(d.Name, "--") {
						add(strings.ToLower(d.Name), csssyntax.SerializeComponentValues(d.Value), "corpus")
					}
				}
			}
			var sheets []string
			if looksLikeCSS(s) {
				sheets = append(sheets, s)
			} else if strings.Contains(strings.ToLower(s[:min(len(s), 400)]), "<html") || strings.HasSuffix(p, ".html") {
				// A document: its <style> elements and style attributes.
				for _, m := range styleElement.FindAllStringSubmatch(s, -1) {
					sheets = append(sheets, m[1])
				}
				for _, m := range styleAttr.FindAllStringSubmatch(s, -1) {
					addDecls(csssyntax.ParseDeclarationList(html.UnescapeString(m[2]+m[3]), nil))
				}
			}
			for _, sh := range sheets {
				walkSyntaxDecls(csssyntax.ParseStylesheet(sh, nil).Rules, func(d csssyntax.Declaration) {
					addDecls([]csssyntax.Declaration{d})
				})
			}
			return nil
		})
	}
	b, _ := json.MarshalIndent(cand, "", " ")
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d candidates", len(cand))
}

var (
	styleElement = regexp.MustCompile(`(?is)<style[^>]*>(.*?)</style>`)
	styleAttr    = regexp.MustCompile(`(?is)\sstyle=("([^"]*)"|'([^']*)')`)
)

func looksLikeCSS(s string) bool {
	head := strings.ToLower(s[:min(len(s), 400)])
	for _, bad := range []string{"<html", "<!doctype", "<svg", "<?xml", "function", "import ", "var ", "\x00"} {
		if strings.Contains(head, bad) {
			return false
		}
	}
	return strings.Contains(s, "{") && strings.Count(s, ":") >= 3
}

// walkSyntaxDecls visits the property declarations of style rules,
// including those nested in conditional group rules and keyframes.
func walkSyntaxDecls(rs []csssyntax.Rule, f func(csssyntax.Declaration)) {
	each := func(ds []csssyntax.Declaration) {
		for _, d := range ds {
			f(d)
		}
	}
	for _, r := range rs {
		switch r := r.(type) {
		case *csssyntax.QualifiedRule:
			each(r.Decls)
			walkSyntaxDecls(r.Rules, f)
		case *csssyntax.NestedDeclarations:
			each(r.Decls)
		case *csssyntax.AtRule:
			if r.Block == nil {
				continue
			}
			switch strings.ToLower(r.Name) {
			case "font-face", "page", "property", "counter-style", "font-feature-values", "font-palette-values", "view-transition":
				continue // descriptors, not properties
			}
			each(r.Block.Decls)
			walkSyntaxDecls(r.Block.Rules, f)
		}
	}
}
