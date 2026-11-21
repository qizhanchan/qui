package htmlcss

// WPT check-layout tests (see wpt_layout_helper_test.go for the adapter
// and testdata/wpt/README.md for how to run them).
//
//   - TestWPTLayoutAdapter: the adapter on known-simple WPT files that must
//     pass, plus the script classifier on synthetic inputs.
//   - TestWPTLayoutRegression: every file the baseline lists as pass must
//     still pass (runs whenever the WPT root exists; QUI_WPT=0 skips it).
//   - TestWPTLayoutBaseline: runs every check-layout file in the baseline
//     directories and reports counts; QUI_WPT_UPDATE=1 rewrites the
//     baseline. Gated on QUI_WPT=1 (or QUI_WPT_UPDATE=1) because it lays
//     out ~1100 pages.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func wptRootOrSkip(t *testing.T) string {
	t.Helper()
	if os.Getenv("QUI_WPT") == "0" {
		t.Skip("QUI_WPT=0")
	}
	root := wptRoot()
	if root == "" {
		t.Skip("WPT root not found (set QUI_WPT_ROOT)")
	}
	return root
}

// wptSelfTestFiles are simple check-layout tests the adapter must pass,
// each exercising a different part of it.
var wptSelfTestFiles = []string{
	// block flow: offsetLeft/Top and getComputedStyle used auto margins
	"css/CSS2/normal-flow/auto-margins-used-values.html",
	// flexbox main-axis distribution: offsets relative to a positioned parent
	"css/css-flexbox/justify-content-007.html",
	// table columns with colspan: offsetWidth
	"css/css-tables/colspan-001.html",
}

func TestWPTLayoutAdapter(t *testing.T) {
	t.Run("classify", func(t *testing.T) {
		cases := []struct {
			js      string
			sels    []string
			needsJS bool
		}{
			{`checkLayout('.flexbox')`, []string{".flexbox"}, false},
			{`setup({ explicit_done: true });
			  document.fonts.ready.then(() => { checkLayout(".grid, .x"); })`, []string{".grid, .x"}, false},
			{`function runTests() { checkLayout('#c > div'); } // later
			  window.onload = runTests;`, []string{"#c > div"}, false},
			{`document.body.offsetTop; document.getElementById('x').style.width = '5px'; checkLayout('.t');`, nil, true},
			{`var s = '.a'; checkLayout(s);`, nil, true},
			{``, nil, true},
		}
		for _, c := range cases {
			sels, why := wptClassifyScript(c.js)
			if (why != "") != c.needsJS {
				t.Errorf("%q: needsJS=%q, want needsJS=%v", c.js, why, c.needsJS)
				continue
			}
			if fmt.Sprint(sels) != fmt.Sprint(c.sels) {
				t.Errorf("%q: selectors %q, want %q", c.js, sels, c.sels)
			}
		}
	})
	t.Run("files", func(t *testing.T) {
		root := wptRootOrSkip(t)
		for _, rel := range wptSelfTestFiles {
			r := wptRunFile(root, rel)
			if r.Status != wptPass {
				t.Errorf("%s: %s %s", rel, r.Status, r.Detail)
			}
		}
	})
	t.Run("detects-failure", func(t *testing.T) {
		// A deliberately wrong expectation must fail, so a pass means the
		// checks really ran.
		g := wptRender(`<!doctype html><style>body{margin:0}</style>
<div id=a style="width:100px;height:50px;padding:5px;margin-left:7px" data-expected-width="110" data-expected-height="60"
 data-offset-x="7" data-offset-y="0" data-expected-client-width="110" data-expected-padding-left="5" data-expected-margin-left="7"></div>
<div id=b style="width:30px;height:30px" data-expected-width="31"></div>`, "", false)
		if f := wptCheckLayout(g, []string{"#a"}); f != "" {
			t.Errorf("#a should pass: %s", f)
		}
		if f := wptCheckLayout(g, []string{"#b"}); !strings.Contains(f, "width: got 30 want 31") {
			t.Errorf("#b should fail on width, got %q", f)
		}
	})
}

func TestWPTLayoutRegression(t *testing.T) {
	root := wptRootOrSkip(t)
	base, order, err := wptReadBaseline(wptBaselinePath)
	if err != nil {
		t.Skipf("no baseline: %v", err)
	}
	var broke []string
	n := 0
	for _, p := range order {
		if base[p].Status != wptPass {
			continue
		}
		n++
		if r := wptRunFile(root, p); r.Status != wptPass {
			broke = append(broke, fmt.Sprintf("%s: %s %s", p, r.Status, r.Detail))
		}
	}
	if len(broke) > 0 {
		t.Errorf("%d of %d baseline-passing WPT check-layout tests now fail:\n  %s",
			len(broke), n, strings.Join(broke, "\n  "))
	}
}

// TestWPTLayoutFile runs one file and dumps every element's geometry:
//
//	QUI_WPT_FILE=css/css-flexbox/x.html go test ./htmlcss -run TestWPTLayoutFile -v
func TestWPTLayoutFile(t *testing.T) {
	rel := os.Getenv("QUI_WPT_FILE")
	if rel == "" {
		t.Skip("set QUI_WPT_FILE=<path under the WPT root>")
	}
	root := wptRootOrSkip(t)
	r := wptRunFile(root, rel)
	t.Logf("%s: %s %s", rel, r.Status, r.Detail)
	path := filepath.Join(root, filepath.FromSlash(rel))
	doc, err := wptPrepare(root, path)
	if err != nil || doc.needsJS != "" {
		return
	}
	g := wptRender(doc.html, filepath.Dir(path), wptIsXHTML(path))
	t.Logf("selectors %q", doc.selectors)
	var dump func(e *El, depth int)
	dump = func(e *El, depth int) {
		rc := wptRect(e)
		ox, oy := g.offset(e)
		cw, ch := g.client(e)
		f, _ := g.checkElement(e)
		disp := ""
		if e.lastCS != nil {
			disp = e.lastCS.Display + "/" + wptPosition(e)
		}
		t.Logf("%s%s [%s] rect=(%g,%g %gx%g) offset=(%g,%g) client=%gx%g %s",
			strings.Repeat("  ", depth), wptDescribe(e), disp, rc.X, rc.Y, rc.W, rc.H, ox, oy, cw, ch, f)
		for _, k := range wptElementKids(e) {
			dump(k, depth+1)
		}
	}
	if g.root != nil {
		dump(g.root, 0)
	}
}

type wptCount struct{ files, pass, fail, needJS int }

func (c *wptCount) add(r wptResult) {
	c.files++
	switch r.Status {
	case wptPass:
		c.pass++
	case wptNeedJS:
		c.needJS++
	default:
		c.fail++
	}
}

func (c wptCount) String() string {
	run := c.pass + c.fail
	return fmt.Sprintf("files %4d  pass %4d  fail %4d  needs-js %4d  (pass %d/%d runnable)",
		c.files, c.pass, c.fail, c.needJS, c.pass, run)
}

func TestWPTLayoutBaseline(t *testing.T) {
	update := os.Getenv("QUI_WPT_UPDATE") == "1"
	if os.Getenv("QUI_WPT") != "1" && !update {
		t.Skip("set QUI_WPT=1 to run the full WPT check-layout baseline (QUI_WPT_UPDATE=1 rewrites it)")
	}
	root := wptRootOrSkip(t)

	seen := map[string]bool{}
	var results []wptResult
	dirsToRun := wptBaselineDirs
	if d := os.Getenv("QUI_WPT_DIRS"); d != "" {
		// Iterate on a subset: QUI_WPT_DIRS=css/css-grid (comma-separated);
		// the baseline file is never rewritten for a subset.
		dirsToRun = strings.Split(d, ",")
		update = false
	}
	for _, dir := range dirsToRun {
		for _, rel := range wptCollect(root, dir) {
			if seen[rel] {
				continue
			}
			seen[rel] = true
			results = append(results, wptRunFile(root, rel))
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Path < results[j].Path })

	under := func(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }
	var report strings.Builder
	report.WriteString("# WPT check-layout baseline for htmlcss (see README.md).\n")
	report.WriteString("# Regenerate: QUI_WPT_UPDATE=1 go test ./htmlcss -run TestWPTLayoutBaseline\n#\n")
	dirs := append(append([]string{}, wptBaselineDirs...), "css/css-align/blocks")
	var total, m03 wptCount
	for _, r := range results {
		total.add(r)
		for _, d := range wptMerged03Dirs {
			if under(r.Path, d) {
				m03.add(r)
				break
			}
		}
	}
	for _, d := range dirs {
		var c wptCount
		for _, r := range results {
			if under(r.Path, d) {
				c.add(r)
			}
		}
		fmt.Fprintf(&report, "# %-32s %s\n", d, c)
	}
	fmt.Fprintf(&report, "# %-32s %s\n", "merged/03 §5 set", m03)
	fmt.Fprintf(&report, "# %-32s %s\n#\n", "total", total)
	t.Log("\n" + report.String())

	if prev, _, err := wptReadBaseline(wptBaselinePath); err == nil {
		var fixed, broke []string
		for _, r := range results {
			p, ok := prev[r.Path]
			switch {
			case ok && p.Status == wptPass && r.Status != wptPass:
				broke = append(broke, r.Path+": "+r.Detail)
			case ok && p.Status != wptPass && r.Status == wptPass:
				fixed = append(fixed, r.Path)
			}
		}
		if len(fixed) > 0 {
			t.Logf("%d newly passing (rewrite the baseline with QUI_WPT_UPDATE=1):\n  %s", len(fixed), strings.Join(fixed, "\n  "))
		}
		if len(broke) > 0 && !update {
			t.Errorf("%d regressions:\n  %s", len(broke), strings.Join(broke, "\n  "))
		}
	}

	if update {
		var sb strings.Builder
		sb.WriteString(report.String())
		for _, r := range results {
			sb.WriteString(r.Path + "\t" + r.Status)
			if r.Detail != "" {
				sb.WriteString("\t" + wptOneLine(r.Detail))
			}
			sb.WriteByte('\n')
		}
		if err := os.MkdirAll(filepath.Dir(wptBaselinePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wptBaselinePath, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
