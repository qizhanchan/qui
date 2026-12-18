package selector_test

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/qizhanchan/qui/htmlcss/internal/selector"
	"github.com/qizhanchan/qui/htmlcss/internal/selector/minitok"
)

// wptCase is one test_valid_selector / test_invalid_selector /
// test_valid_forgiving_selector call (or a file-local equivalent) from WPT
// css/selectors/parsing/*.html (all 24 files) and
// css/css-syntax/anb-{parsing,serialization}.html, extracted by
// testdata/extract-wpt.js, which runs each file's inline scripts against stub
// harness functions:
//
//	node testdata/extract-wpt.js $WPT/css/selectors/parsing/*.html \
//	    $WPT/css/css-syntax/anb-parsing.html $WPT/css/css-syntax/anb-serialization.html
type wptCase struct {
	File string   `json:"file"`
	Kind string   `json:"kind"` // valid | forgiving | invalid
	Sel  string   `json:"sel"`
	Exp  []string `json:"exp"` // permitted serializations
}

// The harness semantics (css/support/parsing-testcommon.js):
//   - valid: parses, serializes to one of Exp, the serialization re-parses to
//     itself, and CSS.supports(selector(...)) is true;
//   - forgiving: the same, except CSS.supports is false (an :is()/:where()
//     item was dropped);
//   - invalid: querySelector and insertRule throw.
func runWPTCase(c wptCase) error {
	l, err := minitok.Parse(c.Sel, selector.Options{})
	_, supErr := minitok.Parse(c.Sel, selector.Options{Supports: true})
	if c.Kind == "invalid" {
		if err == nil {
			return fmt.Errorf("parsed, serialized as %q; want invalid", l.String())
		}
		return nil
	}
	if err != nil {
		return err
	}
	got := l.String()
	ok := false
	for _, e := range c.Exp {
		ok = ok || got == e
	}
	if !ok {
		return fmt.Errorf("serialized as %q, want %q", got, c.Exp)
	}
	l2, err := minitok.Parse(got, selector.Options{})
	if err != nil {
		return fmt.Errorf("serialization %q does not re-parse: %v", got, err)
	}
	if l2.String() != got {
		return fmt.Errorf("round trip %q -> %q", got, l2.String())
	}
	if supported := supErr == nil; supported != (c.Kind == "valid") {
		return fmt.Errorf("supports=%v, want %v (%v)", supported, c.Kind == "valid", supErr)
	}
	return nil
}

// tentativeNotInSpec are WPT files for proposals no specification in
// /opt/cpp_work/specs defines: the class prefix selector ".foo-*" and
// :has-slotted() with an argument (css-shadow-1 defines only the
// non-functional :has-slotted). Chrome fails them too (see the
// *-expected.txt files next to them). Their failures are reported, not fatal.
var tentativeNotInSpec = map[string]bool{
	"parsing/parse-class-prefix.tentative.html":     true,
	"parsing/parse-has-class-prefix.tentative.html": true,
	"parsing/parse-has-slotted.tentative.html":      true,
}

func TestWPTSelectorsParsing(t *testing.T) {
	data, err := os.ReadFile("testdata/wpt-parsing.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []wptCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	type tally struct{ pass, total int }
	per := map[string]*tally{}
	var pass, total, tentFail int
	for _, c := range cases {
		tl := per[c.File]
		if tl == nil {
			tl = &tally{}
			per[c.File] = tl
		}
		tl.total++
		total++
		if err := runWPTCase(c); err != nil {
			if tentativeNotInSpec[c.File] {
				tentFail++
				t.Logf("tentative (not in spec) %s %s %q: %v", c.File, c.Kind, c.Sel, err)
				continue
			}
			t.Errorf("%s %s %q: %v", c.File, c.Kind, c.Sel, err)
			continue
		}
		tl.pass++
		pass++
	}
	files := make([]string, 0, len(per))
	for f := range per {
		files = append(files, f)
	}
	sort.Strings(files)
	var b strings.Builder
	filesPassing := 0
	for _, f := range files {
		tl := per[f]
		if tl.pass == tl.total {
			filesPassing++
		}
		fmt.Fprintf(&b, "  %-50s %3d/%3d\n", f, tl.pass, tl.total)
	}
	t.Logf("WPT selector parsing: %d/%d cases, %d/%d files fully passing (%d tentative not-in-spec failures)\n%s",
		pass, total, filesPassing, len(files), tentFail, b.String())
}
