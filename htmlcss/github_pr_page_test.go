package htmlcss

import (
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"golang.org/x/image/font/gofont/goregular"
)

// Fixes found on GitHub's pull request page (github.com/golang/go/pull/83414,
// 2026-11-27); each test fails without its fix.

// A color transition on an inline element folded into its parent's run
// (GitHub's `.pl-k { transition: color .08s }` on highlighted code) must
// tick: the folded <span> is no widget, so the animator is registered with
// the window of an element above it. It froze at its start color before.
func TestFoldedSpanColorTransitionTicks(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
.k { color: rgb(255, 0, 0); transition: color 80ms linear }
.wait .k { color: rgb(0, 0, 0) }
</style></head><body><p id=p class=wait>x <span id=k class=k>if</span> y</p></body></html>`)
	p, k := res.ByID["p"].(*El), res.ByID["k"].(*El)
	if k.Window() != nil {
		t.Skip("the span is a widget here; the test needs it folded into the paragraph's run")
	}
	p.SetClass("")
	res.Engine.FlushPendingStyles()
	if k.anim == nil || k.anim.trans["color"] == nil {
		t.Fatal("no color transition started")
	}
	if !k.anim.registered {
		t.Fatal("transition of a folded span has no animator: it never ticks")
	}
	start := k.anim.trans["color"].start
	k.tickAnimations(start.Add(200 * time.Millisecond))
	res.Engine.FlushPendingStyles()
	if c := k.lastCS.Color; c != (qui.Color{R: 1, A: 1}) {
		t.Fatalf("color after the transition = %+v, want red", c)
	}
}

// input.value in the "default" and "default/on" modes reads the value
// attribute (GitHub batches commit badges from <input type=hidden>), and a
// text input that was never laid out still has its default value.
func TestInputValueModes(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><body>
<input id=h type=hidden value=hv><input id=s type=submit value=sv>
<input id=c type=checkbox><input id=c2 type=checkbox value=cv>
<input id=t value=tv style="display:none">
</body></html>`)
	for id, want := range map[string]string{"h": "hv", "s": "sv", "c": "on", "c2": "cv", "t": "tv"} {
		if got := res.ByID[id].(*El).InputValue(); got != want {
			t.Errorf("#%s value = %q, want %q", id, got, want)
		}
	}
}

// ui-monospace and the other platform generics match nothing where they
// are unmapped: the list goes on to the next family instead of ending in
// the default face.
func TestOptionalGenericFamilyFallsThrough(t *testing.T) {
	if err := qui.LoadFontVariantFromBytes("GoRegular", qui.FontWeightNormal, false, goregular.TTF); err != nil {
		t.Fatal(err)
	}
	fams := []string{"GoRegular"}
	prev := genericFontFamilies
	SetGenericFontFamilies(map[string]string{"ui-monospace": "No Such Mono"})
	t.Cleanup(func() { genericFontFamilies = prev })
	got, _ := firstFontFamilyGeneric(`ui-monospace, "No Such Font", "` + fams[0] + `", monospace`)
	if got != fams[0] {
		t.Fatalf("family = %q, want %q (the first available after ui-monospace)", got, fams[0])
	}
	if _, g := firstFontFamilyGeneric(`"No Such Font", serif, "` + fams[0] + `"`); g != "serif" {
		t.Fatalf("a core generic still ends the list (got generic %q)", g)
	}
}

// :defined matches everything but an autonomous custom element a scripting
// host marked undefined (GitHub's lazy element loader queries
// `:not(:defined)` to find what to load).
func TestDefinedPseudoClass(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
x-a:not(:defined) { color: rgb(255, 0, 0) }
</style></head><body><x-a id=a>a</x-a><div id=d>d</div></body></html>`)
	a := res.ByID["a"].(*El)
	if a.lastCS.Color == (qui.Color{R: 1, A: 1}) {
		t.Fatal("an element never marked undefined matched :not(:defined)")
	}
	a.SetCustomElementUndefined(true)
	res.Engine.FlushPendingStyles()
	if a.lastCS.Color != (qui.Color{R: 1, A: 1}) {
		t.Fatalf("undefined custom element did not match :not(:defined): %+v", a.lastCS.Color)
	}
	a.SetCustomElementUndefined(false)
	res.Engine.FlushPendingStyles()
	if a.lastCS.Color == (qui.Color{R: 1, A: 1}) {
		t.Fatal("upgraded element still matches :not(:defined)")
	}
}

// Markup set into a <template> or a table section keeps its rows
// (GitHub's diff expander parses <tr> rows through template.innerHTML).
func TestParseFragmentInTableContexts(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><body></body></html>`)
	for _, ctx := range []string{"template", "tbody", "table"} {
		var tags []string
		for _, w := range res.Engine.ParseFragmentIn(`<tr><td>1</td></tr><tr><td>2</td></tr>`, ctx) {
			if e, ok := w.(*El); ok && !e.isTextSeg() {
				tags = append(tags, e.Tag())
			}
		}
		want := []string{"tr", "tr"}
		if ctx == "table" {
			want = []string{"tbody"}
		}
		if len(tags) != len(want) || tags[0] != want[0] {
			t.Errorf("in <%s>: %v, want %v", ctx, tags, want)
		}
	}
	var tags []string
	for _, w := range res.Engine.ParseFragmentIn(`<tr><td>1</td></tr>`, "div") {
		if e, ok := w.(*El); ok && !e.isTextSeg() {
			tags = append(tags, e.Tag())
		}
	}
	if len(tags) != 0 {
		t.Errorf("in <div> the rows are dropped as in a browser, got %v", tags)
	}
}

// A sticky box's percentage insets resolve against the viewport (the
// sticky view rectangle, css-position-3 §3.4), negative ones included:
// GitHub's diff file tree is `position: sticky; top: -100%` under a
// compact header and was laid out as `top: 0`.
func TestStickyPercentInsets(t *testing.T) {
	SetWebCompat(true)
	defer SetWebCompat(false)
	res := RenderDoc(`<body style="margin:0"><div style="height:3000px"><div id=s style="position:sticky;top:-50%;height:400px"></div></div></body>`, "",
		Options{DocumentRoot: true, ScriptDOM: true, ViewportWidth: 800, ViewportHeight: 600})
	s, _ := res.ByID["s"].(*El)
	if s == nil {
		t.Fatal("no sticky box")
	}
	res.Root.Layout(qui.Rect{W: 800, H: 600})
	if pct := qui.AbsolutePositionOf(s).TopPct; pct != -0.5 {
		t.Fatalf("TopPct = %v, want -0.5", pct)
	}
	base := qui.Rect{W: 800, H: 400}
	// Scrolled by 1000: the box sticks 300px (50% of 600) above the view.
	if got := qui.StickyRect(s, base, qui.Rect{Y: 1000, W: 800, H: 600}).Y; got != 700 {
		t.Errorf("sticky top = %v, want 700", got)
	}
}
