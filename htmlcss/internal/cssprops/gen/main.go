// Command gen regenerates the cssprops property metadata table.
//
// It scans the CSSWG editor's drafts (every <module>/Overview.bs) and the
// Houdini drafts for Bikeshed propdef / descdef / prod blocks, resolves
// duplicates across module levels, cross-checks the result against Blink's
// css_properties.json5 (BSD; names, inherited flags and longhand lists are
// facts), and writes props_gen.go plus the WPT parsing corpus
// testdata/wpt_parsing.json.
//
//	go run ./htmlcss/internal/cssprops/gen \
//	    -specs /opt/cpp_work/specs/csswg-drafts \
//	    -houdini /opt/cpp_work/specs/css-houdini-drafts \
//	    -chromium /opt/cpp_work/chromium/src \
//	    -out htmlcss/internal/cssprops
//
// The report of mismatches against Blink is written to stdout.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	specsDir    = flag.String("specs", "/opt/cpp_work/specs/csswg-drafts", "csswg-drafts checkout")
	houdiniDir  = flag.String("houdini", "/opt/cpp_work/specs/css-houdini-drafts", "css-houdini-drafts checkout")
	chromiumDir = flag.String("chromium", "/opt/cpp_work/chromium/src", "Chromium src checkout")
	outDir      = flag.String("out", "htmlcss/internal/cssprops", "output package directory")
	reportOnly  = flag.Bool("report", false, "print the report without writing files")
)

func main() {
	log.SetFlags(0)
	flag.Parse()

	var mods []*module
	for _, root := range []string{*specsDir, *houdiniDir} {
		ms, err := scanModules(root)
		if err != nil {
			log.Fatal(err)
		}
		mods = append(mods, ms...)
	}
	db := resolve(mods)

	blink, err := loadBlink(filepath.Join(*chromiumDir, "third_party/blink/renderer/core/css/css_properties.json5"),
		filepath.Join(*chromiumDir, "third_party/blink/renderer/platform/runtime_enabled_features.json5"))
	if err != nil {
		log.Fatal(err)
	}
	attachLonghands(db, blink)
	report := crossCheck(db, blink)

	wpt, err := scanWPT(filepath.Join(*chromiumDir, "third_party/blink/web_tests/external/wpt/css"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(report)
	if *reportOnly {
		return
	}
	src := emit(db, blink)
	if err := os.WriteFile(filepath.Join(*outDir, "props_gen.go"), src, 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(*outDir, "testdata"), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*outDir, "testdata", "wpt_parsing.json"), wpt, 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*outDir, "testdata", "blink_report.txt"), []byte(report), 0o644); err != nil {
		log.Fatal(err)
	}
}

// gitHead reads a checkout's HEAD commit without running git.
func gitHead(dir string) string {
	head, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		return "unknown"
	}
	h := strings.TrimSpace(string(head))
	if !strings.HasPrefix(h, "ref: ") {
		return short(h)
	}
	ref := strings.TrimPrefix(h, "ref: ")
	if b, err := os.ReadFile(filepath.Join(dir, ".git", ref)); err == nil {
		return short(strings.TrimSpace(string(b)))
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".git", "packed-refs")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if f := strings.Fields(line); len(f) == 2 && f[1] == ref {
				return short(f[0])
			}
		}
	}
	return "unknown"
}

func short(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// ---------------------------------------------------------------------------
// Spec scanning

type module struct {
	Dir        string // directory name, e.g. css-backgrounds-3
	Shortname  string // e.g. css-backgrounds
	Level      int
	WorkStatus string
	HasTR      bool
	Defs       []*def
	Prods      []*prod
	Aliases    [][2]string // legacy name aliases: {alias, standard}
}

type def struct {
	Kind   string // "propdef", "descdef"
	Class  string // full class attribute
	Fields map[string]string
	Raw    map[string]string // uncleaned Value / New values
	Names  []string
	Mod    *module
	Line   int
	Prose  string // section text following the block, for shorthand longhand heuristics
}

type prod struct {
	Name    string // e.g. "<bg-layer>" or "<rgb()>"
	Grammar string
	Mod     *module
}

var (
	reBlock    = regexp.MustCompile(`(?s)<(pre|xmp)\s+class=(?:"([^"]*)"|'([^']*)'|([^\s>]+))[^>]*>(.*?)</(?:pre|xmp)>`)
	reMetaLine = regexp.MustCompile(`(?m)^\s*([A-Za-z][A-Za-z ]*):\s*(.*)$`)
	reLevelDir = regexp.MustCompile(`^(.*?)-(\d+)$`)
)

func scanModules(root string) ([]*module, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var mods []*module
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(root, e.Name(), "Overview.bs")
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		m := parseModule(e.Name(), string(b))
		if m != nil {
			m.Dir = e.Name()
			mods = append(mods, m)
		}
	}
	return mods, nil
}

func parseModule(dir, src string) *module {
	m := &module{Dir: dir}
	// Metadata.
	if loc := reBlock.FindAllStringSubmatchIndex(src, -1); loc != nil {
		for _, l := range loc {
			class := firstNonEmpty(src, l, 4, 6, 8)
			if strings.TrimSpace(class) != "metadata" {
				continue
			}
			body := src[l[10]:l[11]]
			for _, mm := range reMetaLine.FindAllStringSubmatch(body, -1) {
				switch strings.ToLower(strings.TrimSpace(mm[1])) {
				case "shortname":
					if m.Shortname == "" {
						m.Shortname = strings.TrimSpace(mm[2])
					}
				case "level":
					if m.Level == 0 {
						m.Level, _ = strconv.Atoi(strings.TrimSpace(mm[2]))
					}
				case "work status":
					if m.WorkStatus == "" {
						m.WorkStatus = strings.ToLower(strings.TrimSpace(mm[2]))
					}
				case "tr":
					m.HasTR = true
				}
			}
			break
		}
	}
	if m.Shortname == "" {
		m.Shortname = dir
	}
	if dm := reLevelDir.FindStringSubmatch(dir); dm != nil {
		// The directory name is the reliable level: css-spatial-1 claims
		// Level 3 in its metadata.
		m.Level, _ = strconv.Atoi(dm[2])
		m.Shortname = dm[1]
	} else if dir == "css2" {
		m.Level = 2
		m.Shortname = "css"
	}
	locs := reBlock.FindAllStringSubmatchIndex(src, -1)
	for i, l := range locs {
		class := strings.TrimSpace(firstNonEmpty(src, l, 4, 6, 8))
		body := src[l[10]:l[11]]
		classes := strings.Fields(class)
		has := func(c string) bool {
			for _, x := range classes {
				if x == c {
					return true
				}
			}
			return false
		}
		line := strings.Count(src[:l[0]], "\n") + 1
		switch {
		case has("propdef") || has("descdef"):
			d := &def{Kind: "propdef", Class: class, Mod: m, Line: line, Fields: map[string]string{}, Raw: map[string]string{}}
			if has("descdef") {
				d.Kind = "descdef"
			}
			parseDefBody(d, body)
			// Prose: until the next block-level heading or the next propdef.
			end := len(src)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			prose := src[l[1]:end]
			if h := regexp.MustCompile(`(?m)^\s*<h[1-6]`).FindStringIndex(prose); h != nil {
				prose = prose[:h[0]]
			}
			if len(prose) > 6000 {
				prose = prose[:6000]
			}
			d.Prose = prose
			m.Defs = append(m.Defs, d)
		case has("prod"):
			m.Prods = append(m.Prods, parseProds(body, m)...)
		}
	}
	// Productions outside <pre class=prod>: inline <span class=prod> and
	// friends, then any "<dfn>name</dfn> = grammar" line (transform
	// functions are defined in <dl>s this way).
	for _, mm := range reInlineProd.FindAllStringSubmatch(src, -1) {
		m.Prods = append(m.Prods, parseProds(mm[1], m)...)
	}
	for _, mm := range reDfnLine.FindAllStringSubmatch(src, -1) {
		m.Prods = append(m.Prods, parseProds(mm[1], m)...)
	}
	// Legacy name aliases (css-cascade-5 §3.1), stated in prose or in a
	// table following "[=legacy name aliases=]:".
	for _, mm := range reAliasProse.FindAllStringSubmatch(src, -1) {
		m.Aliases = append(m.Aliases, [2]string{mm[1], mm[2]})
	}
	for _, mm := range reAliasExists.FindAllStringSubmatch(src, -1) {
		m.Aliases = append(m.Aliases, [2]string{mm[1], mm[2]})
	}
	for _, loc := range reAliasTable.FindAllStringIndex(src, -1) {
		rest := src[loc[1]:]
		if end := strings.Index(rest, "</table>"); end >= 0 {
			for _, row := range reAliasRow.FindAllStringSubmatch(rest[:end], -1) {
				m.Aliases = append(m.Aliases, [2]string{row[1], row[2]})
			}
		}
	}
	return m
}

var (
	reAliasProse  = regexp.MustCompile(`<dfn[^>]*>([a-z-]+)</dfn>\s+as\s+a\s+\[=legacy name alias=\]\s+of\s+(?:the\s+)?'([a-z-]+)'`)
	reAliasExists = regexp.MustCompile(`(?s)<dfn[^>]*>([a-z-]+)</dfn> property exists\s+which is a \[=legacy name alias=\].{0,200}?'([a-z-]+)(?:!!property)?'`)
	reAliasTable  = regexp.MustCompile(`\[=legacy name aliases=\]:\s*<table`)
	reAliasRow    = regexp.MustCompile(`<tr><td>([a-z-]+)\s*<td>([a-z-]+)`)
	reInlineProd  = regexp.MustCompile(`(?s)<(?:span|code|div|dt|dd|p)\s+class=(?:"[^"]*\bprod\b[^"]*"|'[^']*\bprod\b[^']*'|prod)[^>]*>(.*?)</(?:span|code|div|dt|dd|p)>`)
	reDfnLine     = regexp.MustCompile(`(?m)^[\s:]*(<dfn(?:[^>"]|"[^"]*")*>(?:&lt;[^<>]+>|<<[^<>]+>>|[A-Za-z][A-Za-z0-9-]*\(\))</dfn>\s*=[^=].*)$`)
)

func firstNonEmpty(src string, l []int, idx ...int) string {
	for _, i := range idx {
		if l[i] >= 0 {
			return src[l[i]:l[i+1]]
		}
	}
	return ""
}

var reFieldStart = regexp.MustCompile(`^\s*([A-Za-z][A-Za-z ]*?)\s*:\s*(.*)$`)

func parseDefBody(d *def, body string) {
	var key string
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := reFieldStart.FindStringSubmatch(line); m != nil && knownField(m[1]) {
			key = strings.ToLower(m[1])
			if prev, ok := d.Raw[key]; ok {
				// Bikeshed lets a field repeat ("Value: a |" / "Value: b").
				d.Raw[key] = prev + " " + m[2]
			} else {
				d.Raw[key] = m[2]
			}
			continue
		}
		if key != "" {
			d.Raw[key] += " " + strings.TrimSpace(line)
		}
	}
	for k, v := range d.Raw {
		if k == "value" || k == "new values" {
			d.Fields[k] = cleanGrammar(v)
		} else {
			d.Fields[k] = cleanProse(v)
		}
	}
	for _, n := range strings.Split(d.Fields["name"], ",") {
		n = strings.TrimSpace(n)
		if n != "" {
			d.Names = append(d.Names, n)
		}
	}
}

func knownField(k string) bool {
	switch strings.ToLower(k) {
	case "name", "value", "new values", "initial", "applies to", "inherited", "percentages",
		"computed value", "animation type", "animatable", "canonical order", "logical property group",
		"media", "for", "type", "ordering", "computed  value":
		return true
	}
	return false
}

var (
	reTag       = regexp.MustCompile(`<[/!]?[A-Za-z][^<>"']*(?:(?:"[^"]*"|'[^']*')[^<>"']*)*>`)
	reTypeLink  = regexp.MustCompile(`<<(.*?)>>`)
	reAutoValue = regexp.MustCompile(`''([^']*?)''`)
	reAutoProp  = regexp.MustCompile(`\{\{([^}]*)\}\}|\[=([^=\]]*)=\]|\[\[([^\]]*)\]\]`)
	reSpaces    = regexp.MustCompile(`\s+`)
	reComment   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reEntity    = regexp.MustCompile(`&(#?[A-Za-z0-9]+);`)
)

var entities = map[string]string{
	"lt": "<", "gt": ">", "amp": "&", "quot": `"`, "apos": "'", "nbsp": " ",
	"infin": "∞", "minus": "-", "mdash": "—", "ndash": "–", "plusmn": "±",
	"Ccedil": "Ç", "aring": "å", "hellip": "…", "times": "×",
}

func unescape(s string) string {
	return reEntity.ReplaceAllStringFunc(s, func(e string) string {
		name := e[1 : len(e)-1]
		if strings.HasPrefix(name, "#") {
			var n int64
			var err error
			if strings.HasPrefix(name, "#x") || strings.HasPrefix(name, "#X") {
				n, err = strconv.ParseInt(name[2:], 16, 32)
			} else {
				n, err = strconv.ParseInt(name[1:], 10, 32)
			}
			if err == nil {
				return string(rune(n))
			}
			return e
		}
		if r, ok := entities[name]; ok {
			return r
		}
		return e
	})
}

// cleanGrammar turns Bikeshed source into a plain value-definition string:
// <<foo>> links become <foo>, markup is dropped, entities decoded.
func cleanGrammar(s string) string {
	// Protect the <<type>> links from the tag stripper.
	s = reComment.ReplaceAllString(s, "")
	s = reTypeLink.ReplaceAllStringFunc(s, func(m string) string {
		inner := m[2 : len(m)-2]
		// Drop a Bikeshed link-for prefix: <<clip/rect()>>, <<filter/url>>.
		if i := strings.LastIndex(inner, "/"); i >= 0 && !strings.ContainsAny(inner[:i], "[") && i+1 < len(inner) {
			inner = inner[i+1:]
		}
		// <<foo>> may carry a link-for prefix: <<'foo'/bar>> or <<foo [0,∞]>>.
		return "\x01" + inner + "\x02"
	})
	s = reTag.ReplaceAllString(s, "")
	s = unescape(s)
	s = strings.ReplaceAll(s, "\x01", "<")
	s = strings.ReplaceAll(s, "\x02", ">")
	s = reAutoValue.ReplaceAllStringFunc(s, stripLinkFor)
	s = reSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// stripLinkFor turns a Bikeshed value autolink ”for/value” into value.
func stripLinkFor(m string) string {
	v := m[2 : len(m)-2]
	if i := strings.LastIndex(v, "/"); i >= 0 && i+1 < len(v) {
		v = v[i+1:]
	}
	return v
}

func cleanProse(s string) string {
	s = reTypeLink.ReplaceAllString(s, "\x01$1\x02")
	s = reTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\x01", "<")
	s = strings.ReplaceAll(s, "\x02", ">")
	s = reAutoValue.ReplaceAllStringFunc(s, stripLinkFor)
	s = reAutoProp.ReplaceAllStringFunc(s, func(m string) string {
		v := strings.Trim(m, "{}[]=")
		if i := strings.Index(v, "|"); i >= 0 {
			v = v[i+1:]
		}
		return v
	})
	s = unescape(s)
	s = reSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

var reProdStart = regexp.MustCompile(`(?m)^\s*(<[^<>=]+>|[A-Za-z][A-Za-z0-9-]*\(\))\s*=(?:[^=]|$)`)

func parseProds(body string, m *module) []*prod {
	text := cleanGrammar(strings.ReplaceAll(body, "\n", "\x03"))
	text = strings.ReplaceAll(text, "\x03", "\n")
	// cleanGrammar collapsed whitespace except our newline marker; rebuild
	// line starts so each "<name> =" begins a definition.
	locs := reProdStart.FindAllStringSubmatchIndex(text, -1)
	var out []*prod
	for i, l := range locs {
		name := strings.TrimSpace(text[l[2]:l[3]])
		if !strings.HasPrefix(name, "<") {
			name = "<" + name + ">"
		}
		start := l[0] + strings.LastIndex(text[l[0]:l[1]], "=")
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		g := strings.TrimSpace(reSpaces.ReplaceAllString(text[start+1:end], " "))
		if g == "" {
			continue
		}
		out = append(out, &prod{Name: name, Grammar: g, Mod: m})
	}
	return out
}

// ---------------------------------------------------------------------------
// Resolution

type propRec struct {
	Name           string
	Value          string
	Initial        string
	AppliesTo      string
	Inherited      string
	Percentages    string
	ComputedValue  string
	AnimationType  string
	CanonicalOrder string
	LogicalGroup   string
	Shorthand      bool
	Module         string
	Level          int
	Line           int
	Extensions     []string // "module: new values"
	OtherDefs      []string // other modules that define it fully
	SpecLonghands  []string // heuristic, from grammar references and prose
	Longhands      []string // final (Blink's list when Blink has the shorthand)
	LonghandSource string
	prose          string
	partialNew     []string
}

type descRec struct {
	Name, For, Value, Initial, Module string
}

type prodRec struct {
	Name, Grammar, Module string
	Others                []string
}

type specDB struct {
	aliases     map[string]string // legacy name alias -> standard
	aliasModule map[string]string
	props       map[string]*propRec
	descs       []*descRec
	prods       map[string]*prodRec
}

// preferModule overrides the ranking where the level that browsers ship
// lives in a module the ranking considers exploratory.
var preferModule = map[string]string{
	"content": "css-content-3", // alt text, <image>; CSS 2 grammar is obsolete
	"quotes":  "css-content-3", // auto / match-parent
	// Shipped in Chrome from the level-4/5 grammars.
	"font-size-adjust":        "css-fonts-5",       // <font-size-adjust> metrics keywords, from-font
	"columns":                 "css-multicol-2",    // [ ... ] [ / <'column-height'> ]?
	"background-clip":         "css-backgrounds-4", // text, border-area
	"text-decoration":         "css-text-decor-4",  // + text-decoration-thickness
	"text-decoration-line":    "css-text-decor-4",  // spelling-error, grammar-error
	"text-underline-position": "css-text-decor-4",  // from-font
	"text-emphasis-position":  "css-text-decor-4",  // auto
}

// preferProd is preferModule for productions. <rect()> is defined twice
// with different meanings: css-masking-1's clip rect (the clip property
// spells it out instead, see the runtime overrides) and css-shapes-1's
// basic shape.
var preferProd = map[string]string{
	"<rect()>":           "css-shapes-1",
	"<contrast-color()>": "css-color-5", // css-color-6 is a placeholder grammar (tbd-fg)
}

// templateNames are placeholder propdefs in spec templates and examples.
var templateNames = map[string]bool{"foo": true, "shorthand-foo": true, "property-name": true}

var excludedModules = map[string]bool{
	"css-module": true, // template
	"css-egg-1":  true, // April-fools draft
}

// rank orders candidate definitions: published modules beat unpublished
// ones, settled modules beat exploratory ones, then the higher level wins.
func rank(m *module) [3]int {
	tr := 0
	if m.HasTR {
		tr = 1
	}
	return [3]int{tr, statusTier(m.WorkStatus), m.Level}
}

func statusTier(ws string) int {
	switch ws {
	case "completed", "stable", "testing", "refining", "revising":
		return 1
	}
	return 0 // exploring, abandoned, unknown
}

func better(a, b *module) bool {
	ra, rb := rank(a), rank(b)
	// Published-ness first.
	if ra[0] != rb[0] {
		return ra[0] > rb[0]
	}
	// Same module family: the higher level supersedes, unless it is only
	// exploratory and the lower level is settled.
	if a.Shortname == b.Shortname {
		if ra[1] != rb[1] {
			return ra[1] > rb[1]
		}
		return ra[2] > rb[2]
	}
	// Different families: a settled module beats an exploratory one, then
	// any CSS3+ module supersedes CSS 2.
	if ra[1] != rb[1] {
		return ra[1] > rb[1]
	}
	if (a.Dir == "css2") != (b.Dir == "css2") {
		return b.Dir == "css2"
	}
	if ra[2] != rb[2] {
		return ra[2] > rb[2]
	}
	return a.Dir < b.Dir
}

// betterProd ranks production definitions. Types grow across levels
// (css-color-5 adds color-mix() and relative colors to <color-base>,
// css-images-4 adds conic gradients to <gradient>), so the highest level of
// a published module wins regardless of work status.
func betterProd(a, b *module) bool {
	ra, rb := rank(a), rank(b)
	if ra[0] != rb[0] {
		return ra[0] > rb[0]
	}
	if a.Shortname == b.Shortname || (a.Dir == "css2") == (b.Dir == "css2") {
		if ra[2] != rb[2] {
			return ra[2] > rb[2]
		}
		return ra[1] > rb[1]
	}
	return b.Dir == "css2"
}

func resolve(mods []*module) *specDB {
	db := &specDB{props: map[string]*propRec{}, prods: map[string]*prodRec{}, aliases: map[string]string{}, aliasModule: map[string]string{}}
	for _, m := range mods {
		if excludedModules[m.Dir] || !m.HasTR {
			continue
		}
		for _, a := range m.Aliases {
			db.aliases[a[0]] = a[1]
			db.aliasModule[a[0]] = m.Dir
		}
	}
	type cand struct {
		d    *def
		name string
	}
	full := map[string][]cand{}
	partial := map[string][]cand{}
	prodCands := map[string][]*prod{}
	for _, m := range mods {
		if excludedModules[m.Dir] {
			continue
		}
		for _, d := range m.Defs {
			for _, n := range d.Names {
				if d.Kind == "descdef" {
					if strings.Contains(d.Class, "mq") {
						continue
					}
					db.descs = append(db.descs, &descRec{
						Name: n, For: d.Fields["for"], Value: d.Fields["value"],
						Initial: d.Fields["initial"], Module: m.Dir,
					})
					continue
				}
				if !validName(n) || templateNames[n] {
					continue
				}
				if strings.Contains(d.Class, "partial") || d.Fields["value"] == "" && d.Fields["new values"] != "" {
					partial[n] = append(partial[n], cand{d, n})
				} else if d.Fields["value"] != "" {
					full[n] = append(full[n], cand{d, n})
				}
			}
		}
		for _, p := range m.Prods {
			prodCands[p.Name] = append(prodCands[p.Name], p)
		}
	}
	for n, cs := range full {
		best := cs[0]
		for _, c := range cs[1:] {
			if better(c.d.Mod, best.d.Mod) || c.d.Mod == best.d.Mod && c.d.Line > best.d.Line {
				best = c
			}
		}
		for _, c := range cs {
			if c.d.Mod.Dir == preferModule[n] {
				best = c
			}
		}
		d := best.d
		r := &propRec{
			Name:           n,
			Value:          d.Fields["value"],
			Initial:        d.Fields["initial"],
			AppliesTo:      d.Fields["applies to"],
			Inherited:      d.Fields["inherited"],
			Percentages:    d.Fields["percentages"],
			ComputedValue:  d.Fields["computed value"],
			AnimationType:  firstOf(d.Fields["animation type"], d.Fields["animatable"]),
			CanonicalOrder: d.Fields["canonical order"],
			LogicalGroup:   d.Fields["logical property group"],
			Shorthand:      isShorthand(d),
			Module:         d.Mod.Dir,
			Level:          d.Mod.Level,
			Line:           d.Line,
			prose:          d.Prose,
		}
		if r.Module == "css2" {
			// CSS 2 lists 'inherit' in every grammar; CSS-wide keywords are
			// handled globally.
			r.Value = strings.TrimSpace(strings.TrimSuffix(r.Value, "| inherit"))
		}
		seen := map[string]bool{d.Mod.Dir: true}
		for _, c := range cs {
			if !seen[c.d.Mod.Dir] {
				seen[c.d.Mod.Dir] = true
				r.OtherDefs = append(r.OtherDefs, c.d.Mod.Dir)
			}
		}
		sort.Strings(r.OtherDefs)
		db.props[n] = r
	}
	// Partial definitions extend the winning grammar when they come from
	// another module family, or from a higher level of the same family.
	for n, cs := range partial {
		r := db.props[n]
		if r == nil {
			continue
		}
		var winner *module
		for _, m := range mods {
			if m.Dir == r.Module {
				winner = m
			}
		}
		sort.Slice(cs, func(i, j int) bool { return cs[i].d.Mod.Dir < cs[j].d.Mod.Dir })
		for _, c := range cs {
			nv := c.d.Fields["new values"]
			if nv == "" {
				continue
			}
			m := c.d.Mod
			if m.Shortname == winner.Shortname && m.Level <= winner.Level {
				continue
			}
			if !m.HasTR || statusTier(m.WorkStatus) == 0 {
				continue // unpublished or exploratory drafts do not extend grammars
			}
			dup := false
			for _, e := range r.partialNew {
				if e == nv {
					dup = true
				}
			}
			if dup {
				continue
			}
			r.partialNew = append(r.partialNew, nv)
			r.Extensions = append(r.Extensions, m.Dir+": "+nv)
		}
		if len(r.partialNew) > 0 {
			r.Value = "[ " + r.Value + " ] | " + strings.Join(r.partialNew, " | ")
		}
	}
	for n, ps := range prodCands {
		best := ps[0]
		for _, p := range ps[1:] {
			if betterProd(p.Mod, best.Mod) {
				best = p
			}
		}
		for _, p := range ps {
			if p.Mod.Dir == preferProd[n] {
				best = p
			}
		}
		pr := &prodRec{Name: n, Grammar: best.Grammar, Module: best.Mod.Dir}
		seen := map[string]bool{best.Mod.Dir: true}
		for _, p := range ps {
			if !seen[p.Mod.Dir] {
				seen[p.Mod.Dir] = true
				pr.Others = append(pr.Others, p.Mod.Dir)
			}
		}
		sort.Strings(pr.Others)
		db.prods[n] = pr
	}
	// Spec-derived longhands (heuristic).
	for _, r := range db.props {
		if !r.Shorthand {
			continue
		}
		// Grammar references (<'foo'>) plus prose mentions of properties
		// named after the shorthand ("margin" -> "margin-top"); other prose
		// mentions only when neither finds anything.
		set := map[string]bool{}
		for _, m := range regexp.MustCompile(`<'([a-z-]+)'>`).FindAllStringSubmatch(r.Value, -1) {
			set[m[1]] = true
		}
		var others []string
		for _, m := range regexp.MustCompile(`'([a-z][a-z-]*)'`).FindAllStringSubmatch(r.prose, -1) {
			if _, ok := db.props[m[1]]; !ok {
				continue
			}
			if strings.HasPrefix(m[1], r.Name+"-") {
				set[m[1]] = true
			} else {
				others = append(others, m[1])
			}
		}
		if len(set) == 0 {
			for _, o := range others {
				set[o] = true
			}
		}
		delete(set, r.Name)
		for k := range set {
			r.SpecLonghands = append(r.SpecLonghands, k)
		}
		sort.Strings(r.SpecLonghands)
	}
	return db
}

// isShorthand reports whether a propdef defines a shorthand. Newer specs
// mark it with class "shorthand"; older ones only say "see individual
// properties" in the per-longhand fields.
func isShorthand(d *def) bool {
	if strings.Contains(d.Class, "shorthand") {
		return true
	}
	for _, k := range []string{"applies to", "inherited", "computed value", "animation type"} {
		if strings.HasPrefix(strings.ToLower(d.Fields[k]), "see individual propert") {
			return true
		}
	}
	return false
}

func validName(n string) bool {
	return regexp.MustCompile(`^-?[a-z][a-z0-9-]*$`).MatchString(n)
}

func firstOf(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Output

func emit(db *specDB, blink *blinkDB) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by htmlcss/internal/cssprops/gen; DO NOT EDIT.\n")
	fmt.Fprintf(&b, "//\n// Sources:\n")
	fmt.Fprintf(&b, "//   csswg-drafts %s (propdef/descdef/prod blocks of every <module>/Overview.bs)\n", gitHead(*specsDir))
	fmt.Fprintf(&b, "//   css-houdini-drafts %s\n", gitHead(*houdiniDir))
	fmt.Fprintf(&b, "//   Chromium %s third_party/blink/renderer/core/css/css_properties.json5 (BSD; names, flags, longhands)\n", blink.version)
	fmt.Fprintf(&b, "\npackage cssprops\n\n")
	fmt.Fprintf(&b, "// SpecCommit is the csswg-drafts commit the table was generated from.\nconst SpecCommit = %q\n\n", gitHead(*specsDir))

	names := make([]string, 0, len(db.props))
	for n := range db.props {
		names = append(names, n)
	}
	sort.Strings(names)
	b.WriteString("var specProperties = []Property{\n")
	for _, n := range names {
		r := db.props[n]
		b.WriteString("\t{")
		fmt.Fprintf(&b, "Name: %q, Value: %q", r.Name, r.Value)
		w := func(k, v string) {
			if v != "" {
				fmt.Fprintf(&b, ", %s: %q", k, v)
			}
		}
		w("Initial", r.Initial)
		w("AppliesTo", r.AppliesTo)
		w("InheritedText", r.Inherited)
		if strings.HasPrefix(strings.ToLower(r.Inherited), "yes") {
			b.WriteString(", Inherited: true")
		}
		w("Percentages", r.Percentages)
		w("ComputedValue", r.ComputedValue)
		w("AnimationType", r.AnimationType)
		w("CanonicalOrder", r.CanonicalOrder)
		w("LogicalGroup", r.LogicalGroup)
		if r.Shorthand {
			b.WriteString(", Shorthand: true")
		}
		fmt.Fprintf(&b, ", Module: %q, Level: %d", r.Module, r.Level)
		ws := func(k string, v []string) {
			if len(v) > 0 {
				fmt.Fprintf(&b, ", %s: %#v", k, v)
			}
		}
		ws("Extensions", r.Extensions)
		ws("OtherModules", r.OtherDefs)
		ws("SpecLonghands", r.SpecLonghands)
		ws("Longhands", r.Longhands)
		w("LonghandSource", r.LonghandSource)
		b.WriteString("},\n")
	}
	b.WriteString("}\n\n")

	b.WriteString("// specLegacyAliases are the legacy name aliases the specs define\n// (css-cascade-5 §3.1), alias -> standard property.\n")
	b.WriteString("var specLegacyAliases = map[string]LegacyAlias{\n")
	for _, a := range sortedKeys(db.aliases) {
		fmt.Fprintf(&b, "\t%q: {Standard: %q, Module: %q},\n", a, db.aliases[a], db.aliasModule[a])
	}
	b.WriteString("}\n\n")

	pn := make([]string, 0, len(db.prods))
	for n := range db.prods {
		pn = append(pn, n)
	}
	sort.Strings(pn)
	b.WriteString("var specProductions = map[string]Production{\n")
	for _, n := range pn {
		p := db.prods[n]
		fmt.Fprintf(&b, "\t%q: {Grammar: %q, Module: %q", n, p.Grammar, p.Module)
		if len(p.Others) > 0 {
			fmt.Fprintf(&b, ", OtherModules: %#v", p.Others)
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n\n")

	sort.Slice(db.descs, func(i, j int) bool {
		a, c := db.descs[i], db.descs[j]
		if a.For != c.For {
			return a.For < c.For
		}
		if a.Name != c.Name {
			return a.Name < c.Name
		}
		return a.Module < c.Module
	})
	b.WriteString("var specDescriptors = []Descriptor{\n")
	for _, d := range db.descs {
		fmt.Fprintf(&b, "\t{Name: %q, For: %q, Value: %q, Initial: %q, Module: %q},\n", d.Name, d.For, d.Value, d.Initial, d.Module)
	}
	b.WriteString("}\n\n")

	bn := make([]string, 0, len(blink.props))
	for n := range blink.props {
		bn = append(bn, n)
	}
	sort.Strings(bn)
	b.WriteString("var blinkProperties = []BlinkProperty{\n")
	for _, n := range bn {
		p := blink.props[n]
		fmt.Fprintf(&b, "\t{Name: %q", p.Name)
		if p.Inherited {
			b.WriteString(", Inherited: true")
		}
		if len(p.Longhands) > 0 {
			fmt.Fprintf(&b, ", Longhands: %#v", p.Longhands)
		}
		if p.AliasFor != "" {
			fmt.Fprintf(&b, ", AliasFor: %q", p.AliasFor)
		}
		if p.RuntimeFlag != "" {
			fmt.Fprintf(&b, ", RuntimeFlag: %q, FlagStatus: %q", p.RuntimeFlag, p.FlagStatus)
		}
		if p.Descriptor && !p.Property {
			b.WriteString(", DescriptorOnly: true")
		}
		if !p.AffectedByAll {
			b.WriteString(", NotAffectedByAll: true")
		}
		if p.LogicalGroup != "" {
			fmt.Fprintf(&b, ", LogicalGroup: %q", p.LogicalGroup)
		}
		if len(p.Keywords) > 0 {
			fmt.Fprintf(&b, ", Keywords: %#v", p.Keywords)
		}
		if p.CustomParse {
			b.WriteString(", CustomParse: true")
		}
		if p.KeywordOnly {
			b.WriteString(", KeywordOnly: true")
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n")
	src, err := format.Source(b.Bytes())
	if err != nil {
		log.Fatalf("format: %v", err)
	}
	return src
}
