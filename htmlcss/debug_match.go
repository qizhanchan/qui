package htmlcss

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// QUI_DEBUG_MATCH=1 tallies author-rule matching per selector: how often a
// selector was tried, how often it matched, and the time spent. Read the
// tally with MatchReport (qb perfprobe prints it). Timing every attempt
// slows matching down several times: compare selectors with each other,
// not the totals with an untallied run.
var debugMatch = os.Getenv("QUI_DEBUG_MATCH") != ""

type matchTally struct {
	tries, hits int
	dur         time.Duration
	label       string
}

var (
	matchTallyMu sync.Mutex
	matchTallies = map[*Selector]*matchTally{}
)

func tallyMatch(sel *Selector, ok bool, d time.Duration) {
	matchTallyMu.Lock()
	t := matchTallies[sel]
	if t == nil {
		t = &matchTally{label: debugSelector(*sel)}
		matchTallies[sel] = t
	}
	t.tries++
	if ok {
		t.hits++
	}
	t.dur += d
	matchTallyMu.Unlock()
}

// MatchReport lists the top selectors by matching time since the last
// report (QUI_DEBUG_MATCH=1; empty otherwise) and resets the tally.
func MatchReport(top int) string {
	matchTallyMu.Lock()
	all := make([]*matchTally, 0, len(matchTallies))
	var total time.Duration
	tries := 0
	for _, t := range matchTallies {
		all = append(all, t)
		total += t.dur
		tries += t.tries
	}
	matchTallies = map[*Selector]*matchTally{}
	matchTallyMu.Unlock()
	if len(all) == 0 {
		return ""
	}
	sort.Slice(all, func(i, j int) bool { return all[i].dur > all[j].dur })
	var b strings.Builder
	fmt.Fprintf(&b, "match: %d selectors, %d tries, %v\n", len(all), tries, total.Round(time.Millisecond))
	for i, t := range all {
		if i == top {
			break
		}
		fmt.Fprintf(&b, "  %8v %7d tries %6d hits  %s\n", t.dur.Round(10*time.Microsecond), t.tries, t.hits, t.label)
	}
	return b.String()
}
