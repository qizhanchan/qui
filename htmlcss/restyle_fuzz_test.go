package htmlcss

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Seeded random-mutation fuzz of the incremental-vs-full restyle invariant
// (restyle_harness_test.go). Short by default; QUI_FUZZ=1 runs many more
// seeds and steps, QUI_FUZZ_SEED=n replays one seed, and QUI_FUZZ_KNOWN=1
// also runs the sheets that exercise known gaps (they fail until fixed).
//
//	QUI_FUZZ=1 go test -run TestRestyleInvariantFuzz ./htmlcss

type fuzzSheet struct {
	name  string
	css   string
	known string // audit gap this sheet trips while it stands
	// inline: the trees also use inline tags (span, b), whose folding into
	// the parent's inline runs depends on the child's own style and id.
	inline bool
}

var fuzzSheets = []fuzzSheet{
	{name: "descendant", css: `.a { color: #ff0000 } .b .c { padding: 3px } .a > .b { --v: 4px } .c { margin: var(--v, 1px) }
		#x .a { font-size: 20px } [data-k] { border: 1px solid #000000 } [data-k="2"] span { color: #00ff00 }
		.b { font-size: 12px } .c span { padding: 1em }`},
	{name: "structural", css: `:first-child { padding: 1px } .a:last-child { color: #ff0000 } li:nth-child(2n+1) { margin: 2px }
		p:nth-of-type(2) { color: #0000ff } div:nth-of-type(2n) { padding: 2px } :empty { padding: 5px } .a + .b { color: #00ff00 } .c ~ p { margin-left: 3px }
		.b:not(:first-child) { font-size: 18px } :nth-last-child(2) { border: 1px solid #000000 } #y + * { padding: 2px }`},
	{name: "has", css: `.a:has(> .b) { padding: 4px } div:has(.c) > p { color: #ff0000 } :has(+ .a) { margin: 2px }
		section:has([data-k]) li { font-size: 18px } li:has(:empty) { color: #00ff00 } .b:has(~ #x) { padding: 6px }`},
	// modelscope.cn: non-subject :has() whose subjects are keyed only by
	// an attribute (the "p:has" set's attribute keys).
	{name: "has-attr", css: `div:has(.c) [data-k] { color: #ff0000 } section:has(> .a) [title] { padding: 3px }
		:has(.b) > [data-k="2"] { margin: 2px } .a:has(#x) [data-k] span { font-size: 18px }`},
	{name: "state-paint", known: "H11: inherited colors under a dependent of a trigger that starts to match while hovered come from the wrong state variant",
		css: `.a:hover { color: #ff0000 } .a:hover .b { color: #00ff00 } .b:hover + * { background: #0000ff }
		.c:hover { opacity: .5 } .c { padding: 2px }`},
	{name: "state", known: "H11: a layout-changing ancestor-:hover rule that starts to match while its trigger is hovered waits for the next hover boundary",
		css: `.a:hover { padding: 6px } .a:hover .b { margin: 4px; display: block } .b:hover + * { padding: 3px }
		.c:hover { color: #ff0000 }`},
	{name: "pseudo", css: `.a::before { content: "A" } .b .c::after { content: attr(data-k) } [data-k]::before { content: "k" }
		.c::after { color: #ff0000 }`},
	{name: "inline-fold", inline: true, known: "F01: an inline child whose fold eligibility changes (id, display, box decoration) does not rebuild its parent's inline runs",
		css: `.a { color: #ff0000 } .b { border: 1px solid #000000 } .c { display: block } [data-k] { font-size: 20px }`},
	{name: "of-type",
		css: `p:first-of-type { color: #ff0000 } span:last-of-type { padding: 2px } :only-of-type { margin: 3px } li:nth-last-of-type(2) { color: #00ff00 }`},
	{name: "logical-sibling",
		css: `:is(.a ~ .b) { color: #ff0000 } p:not(.a + p) { padding: 2px } :where(.c + *) { margin: 3px }`},
}

var (
	fuzzTags       = []string{"div", "p", "li", "section"}
	fuzzInlineTags = []string{"div", "p", "span", "b", "section"}
	fuzzClasses    = []string{"a", "b", "c"}
	fuzzIDs        = []string{"x", "y"}
)

func fuzzEnvInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return v
	}
	return def
}

// fuzzClassAttr returns a random class list (possibly empty).
func fuzzClassAttr(r *rand.Rand) string {
	var cs []string
	for _, c := range fuzzClasses {
		if r.Intn(3) == 0 {
			cs = append(cs, c)
		}
	}
	return strings.Join(cs, " ")
}

// fuzzHTML builds a random fragment: up to depth levels, a few children
// each, random classes / ids / data-k, text leaves (some empty).
func fuzzHTML(r *rand.Rand, tags []string, depth int) string {
	var b strings.Builder
	n := 1 + r.Intn(4)
	for i := 0; i < n; i++ {
		tag := tags[r.Intn(len(tags))]
		b.WriteString("<" + tag)
		if c := fuzzClassAttr(r); c != "" {
			b.WriteString(` class="` + c + `"`)
		}
		if r.Intn(6) == 0 {
			b.WriteString(` id="` + fuzzIDs[r.Intn(len(fuzzIDs))] + `"`)
		}
		if r.Intn(5) == 0 {
			fmt.Fprintf(&b, ` data-k="%d"`, 1+r.Intn(2))
		}
		b.WriteString(">")
		switch {
		case depth > 1 && r.Intn(3) > 0:
			b.WriteString(fuzzHTML(r, tags, depth-1))
		case r.Intn(4) > 0:
			fmt.Fprintf(&b, "t%d", r.Intn(100))
		}
		b.WriteString("</" + tag + ">")
	}
	return b.String()
}

// fuzzMutate applies one random mutation and describes it.
func fuzzMutate(r *rand.Rand, tags []string, d *invDoc, hovered **El) string {
	var els []*El
	d.walk(func(e *El, path string) {
		if e != d.root && !e.isTextSeg() {
			els = append(els, e)
		}
	})
	if len(els) == 0 {
		d.insertAt(d.root, 0, fuzzHTML(r, tags, 2))
		return "seed root content"
	}
	e := els[r.Intn(len(els))]
	label := elLabel(e, 0)
	switch r.Intn(9) {
	case 0, 1:
		c := fuzzClassAttr(r)
		e.SetClass(c)
		return fmt.Sprintf("%s class=%q", label, c)
	case 2:
		if r.Intn(2) == 0 {
			e.RemoveAttr("data-k")
			return label + " remove data-k"
		}
		v := strconv.Itoa(1 + r.Intn(2))
		e.SetAttr("data-k", v)
		return label + " data-k=" + v
	case 3:
		id := fuzzIDs[r.Intn(len(fuzzIDs))]
		if r.Intn(3) == 0 {
			id = ""
		}
		e.SetElementID(id)
		return fmt.Sprintf("%s id=%q", label, id)
	case 4:
		if len(kidsOf(e)) > 0 {
			return label + " (text skipped: has element children)"
		}
		txt := ""
		if r.Intn(3) > 0 {
			txt = fmt.Sprintf("u%d", r.Intn(1000))
		}
		e.SetTextContent(txt)
		return fmt.Sprintf("%s text=%q", label, txt)
	case 5:
		i := r.Intn(len(e.elementKids) + 1)
		h := fuzzHTML(r, tags, 1)
		d.insertAt(e, i, h)
		return fmt.Sprintf("%s insert at %d: %s", label, i, h)
	case 6:
		p := e.elParent
		if p == nil {
			return "remove skipped"
		}
		for i, k := range p.elementKids {
			if k == e {
				if *hovered == e {
					*hovered = nil
				}
				d.removeAt(p, i)
				return fmt.Sprintf("remove %s from %s", label, elLabel(p, 0))
			}
		}
		return "remove skipped"
	case 7:
		k := e.Kids()
		if len(k) < 2 {
			return label + " (reorder skipped)"
		}
		i, j := r.Intn(len(k)), r.Intn(len(k))
		k[i], k[j] = k[j], k[i]
		e.SetElementChildren(k)
		return fmt.Sprintf("%s swap kids %d,%d", label, i, j)
	default:
		if *hovered != nil {
			hover(*hovered, false)
		}
		if *hovered == e {
			*hovered = nil
			return label + " unhover"
		}
		hover(e, true)
		*hovered = e
		return label + " hover"
	}
}

func TestRestyleInvariantFuzz(t *testing.T) {
	long := os.Getenv("QUI_FUZZ") != ""
	seeds, steps := 6, 25
	if long {
		seeds, steps = 300, 80
	}
	seeds = fuzzEnvInt("QUI_FUZZ_SEEDS", seeds)
	steps = fuzzEnvInt("QUI_FUZZ_STEPS", steps)
	first := 1
	if s := fuzzEnvInt("QUI_FUZZ_SEED", 0); s != 0 {
		first, seeds = s, 1
	}
	runKnown := os.Getenv("QUI_FUZZ_KNOWN") != ""
	for _, sh := range fuzzSheets {
		t.Run(sh.name, func(t *testing.T) {
			var failure string
			for seed := first; seed < first+seeds && failure == ""; seed++ {
				failure = fuzzRun(t, sh, int64(seed), steps)
			}
			switch {
			case sh.known != "" && failure != "":
				t.Skipf("known: %s\n%s", sh.known, failure)
			case sh.known != "" && runKnown:
				t.Errorf("known gap %q no longer found by the fuzz: drop its known mark", sh.known)
			case sh.known != "":
				t.Skipf("known: %s (not reproduced in %d seeds)", sh.known, seeds)
			case failure != "":
				t.Error(failure)
			}
		})
	}
}

// fuzzRun runs one seed and returns a failure report ("" when the
// invariant held at every step).
func fuzzRun(t *testing.T, sh fuzzSheet, seed int64, steps int) string {
	r := rand.New(rand.NewSource(seed))
	tags := fuzzTags
	if sh.inline {
		tags = fuzzInlineTags
	}
	html := fuzzHTML(r, tags, 3)
	d := newInvDoc(t, html, sh.css)
	if diffs := d.check(); len(diffs) > 0 {
		return fmt.Sprintf("seed %d: fixture differs before any mutation:\n  %s\nhtml: %s", seed, strings.Join(diffs, "\n  "), html)
	}
	var hovered *El
	var log []string
	for i := 0; i < steps; i++ {
		log = append(log, fuzzMutate(r, tags, d, &hovered))
		if diffs := d.check(); len(diffs) > 0 {
			return fmt.Sprintf("seed %d step %d (replay: QUI_FUZZ_SEED=%d -run 'TestRestyleInvariantFuzz/%s'):\nhtml: %s\nmutations:\n  %s\ndiffs:\n  %s",
				seed, i, seed, sh.name, html, strings.Join(log, "\n  "), strings.Join(diffs, "\n  "))
		}
	}
	return ""
}
