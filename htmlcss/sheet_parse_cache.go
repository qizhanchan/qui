package htmlcss

import (
	"strings"
	"sync"
)

// A process-wide cache of parsed style sheets, after Blink's
// StyleSheetContents cache (a sheet fetched for one document is not parsed
// again for the next). A site's pages share their sheets: every GitHub
// page links the same 3 MB of Primer CSS, and each navigation — a pull
// request's Conversation tab to its Files tab — parsed all of it again,
// twice (once as the document's whole text, once sheet by sheet when its
// scripts took over the sheet list).
//
// A parse depends on its text and on what @media and viewport units
// resolve against: the viewport and the device pixel ratio. The parsed
// sheet is only ever read (mergeSheets copies its rules into the engine's
// own Stylesheet), so documents on different page threads share it.

// sharedParseMinBytes: smaller texts (a CSS-in-JS library's one-rule
// <style> elements) are cheap to parse and would only churn the cache.
const sharedParseMinBytes = 4 << 10

// sharedParseBudget bounds the cache by source size, least recently used
// out first.
const sharedParseBudget = 24 << 20

type sharedParseKey struct {
	vp   viewportSize
	dpr  float32
	text string
}

type sharedParse struct {
	sheet *Stylesheet
	used  uint64
}

var sharedParses struct {
	mu    sync.Mutex
	m     map[sharedParseKey]*sharedParse
	bytes int
	tick  uint64
}

// parseCSSShared is parseCSSIn through the process-wide cache. The result
// must not be modified: use it as a part for mergeSheets.
func parseCSSShared(text string, vp viewportSize) *Stylesheet {
	if len(text) < sharedParseMinBytes {
		return parseCSSIn(text, vp)
	}
	if vp[0] <= 0 {
		vp[0] = defaultViewportWidth
	}
	if vp[1] <= 0 {
		vp[1] = defaultViewport()[1]
	}
	key := sharedParseKey{vp: vp, dpr: devicePixelRatio(), text: text}
	c := &sharedParses
	c.mu.Lock()
	c.tick++
	if e := c.m[key]; e != nil {
		e.used = c.tick
		c.mu.Unlock()
		return e.sheet
	}
	c.mu.Unlock()
	sheet := parseCSSIn(text, vp)
	sheet.ruleIndex() // built once, before other threads share the sheet
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.m[key]; e != nil {
		return e.sheet // another thread parsed it meanwhile
	}
	if c.m == nil {
		c.m = map[sharedParseKey]*sharedParse{}
	}
	c.m[key] = &sharedParse{sheet: sheet, used: c.tick}
	c.bytes += len(text)
	for c.bytes > sharedParseBudget && len(c.m) > 1 {
		var oldest sharedParseKey
		var at uint64
		first := true
		for k, e := range c.m {
			if k != key && (first || e.used < at) {
				oldest, at, first = k, e.used, false
			}
		}
		if first {
			break
		}
		delete(c.m, oldest)
		c.bytes -= len(oldest.text)
	}
	return sheet
}

// parseDocumentCSS parses a document's style sheets — parts, in cascade
// order — into one Stylesheet. A large document's sheets go through the
// shared cache part by part; the merge equals parsing their concatenation
// (TestMergeSheetsEqualsParse).
func parseDocumentCSS(parts []string, vp viewportSize) *Stylesheet {
	total, shared := 0, false
	for _, p := range parts {
		total += len(p)
		shared = shared || len(p) >= sharedParseMinBytes
	}
	if !shared || len(parts) < 2 {
		return parseCSSIn(strings.Join(parts, "\n"), vp)
	}
	parsed := make([]*Stylesheet, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			continue
		}
		parsed = append(parsed, parseCSSShared(p, vp))
	}
	return mergeSheets(parsed)
}
