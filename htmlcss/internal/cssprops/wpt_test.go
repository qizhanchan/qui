package cssprops

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

var updateBaseline = flag.Bool("update-wpt-baseline", false, "rewrite testdata/wpt_baseline.json")

// wptCase mirrors gen/wpt.go: one test_valid_value / test_invalid_value
// call from WPT css/*/parsing/*valid*.html (Go port; not a WPT PASS).
type wptCase struct {
	Module     string `json:"m"`
	File       string `json:"f"`
	Valid      bool   `json:"ok"`
	Property   string `json:"p"`
	Value      string `json:"v"`
	BlinkFails bool   `json:"bf,omitempty"`
}

type wptCount struct {
	Total, Pass           int
	Valid, ValidPass      int
	Invalid, InvalidPass  int
	BlinkAgree, BlinkCase int // cases where our verdict matches Chrome's baseline
}

func loadWPT(t *testing.T) []wptCase {
	t.Helper()
	b, err := os.ReadFile("testdata/wpt_parsing.json")
	if err != nil {
		t.Fatal(err)
	}
	var cs []wptCase
	if err := json.Unmarshal(b, &cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

func runWPT(cs []wptCase) (map[string]*wptCount, []string) {
	counts := map[string]*wptCount{}
	var fails []string
	for _, c := range cs {
		r := ValidateString(c.Property, c.Value)
		got := r.Status != Invalid
		pass := got == c.Valid
		wc := counts[c.Module]
		if wc == nil {
			wc = &wptCount{}
			counts[c.Module] = wc
		}
		wc.Total++
		if c.Valid {
			wc.Valid++
		} else {
			wc.Invalid++
		}
		if pass {
			wc.Pass++
			if c.Valid {
				wc.ValidPass++
			} else {
				wc.InvalidPass++
			}
		} else {
			kind := "valid"
			if !c.Valid {
				kind = "invalid"
			}
			note := ""
			if r.Err != nil {
				note = " (" + r.Err.Error() + ")"
			}
			if c.BlinkFails {
				note += " [Chrome fails too]"
			}
			fails = append(fails, fmt.Sprintf("%s %s: %s: %q%s", c.File, kind, c.Property, c.Value, note))
		}
		// Chrome's verdict: the expectation, flipped where its baseline
		// lists the case as FAIL.
		chrome := c.Valid != c.BlinkFails
		wc.BlinkCase++
		if got == chrome {
			wc.BlinkAgree++
		}
	}
	return counts, fails
}

// TestWPTParsing runs the ported WPT parsing cases and guards the
// per-module pass counts against regressions (testdata/wpt_baseline.json;
// rewrite with -update-wpt-baseline after an improvement).
func TestWPTParsing(t *testing.T) {
	cs := loadWPT(t)
	counts, fails := runWPT(cs)
	mods := make([]string, 0, len(counts))
	for m := range counts {
		mods = append(mods, m)
	}
	sort.Strings(mods)
	var tot wptCount
	var lines []string
	for _, m := range mods {
		c := counts[m]
		tot.Total += c.Total
		tot.Pass += c.Pass
		tot.Valid += c.Valid
		tot.ValidPass += c.ValidPass
		tot.Invalid += c.Invalid
		tot.InvalidPass += c.InvalidPass
		tot.BlinkAgree += c.BlinkAgree
		tot.BlinkCase += c.BlinkCase
		lines = append(lines, fmt.Sprintf("%-28s %5d/%-5d valid %4d/%-4d invalid %4d/%-4d agree-with-Chrome %d/%d",
			m, c.Pass, c.Total, c.ValidPass, c.Valid, c.InvalidPass, c.Invalid, c.BlinkAgree, c.BlinkCase))
	}
	lines = append(lines, fmt.Sprintf("%-28s %5d/%-5d valid %4d/%-4d invalid %4d/%-4d agree-with-Chrome %d/%d",
		"TOTAL", tot.Pass, tot.Total, tot.ValidPass, tot.Valid, tot.InvalidPass, tot.Invalid, tot.BlinkAgree, tot.BlinkCase))
	t.Log("WPT parsing (Go port):\n" + strings.Join(lines, "\n"))
	if os.Getenv("CSSPROPS_WPT_FAILS") != "" {
		_ = os.WriteFile(os.Getenv("CSSPROPS_WPT_FAILS"), []byte(strings.Join(fails, "\n")+"\n"), 0o644)
	}

	base := map[string]int{}
	if b, err := os.ReadFile("testdata/wpt_baseline.json"); err == nil {
		_ = json.Unmarshal(b, &base)
	}
	if *updateBaseline {
		out := map[string]int{}
		for m, c := range counts {
			out[m] = c.Pass
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		if err := os.WriteFile("testdata/wpt_baseline.json", append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, m := range mods {
		if want, ok := base[m]; ok && counts[m].Pass < want {
			t.Errorf("%s: %d cases pass, baseline %d", m, counts[m].Pass, want)
		}
	}
}
