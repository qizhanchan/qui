package htmlcss

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

func TestTransitionOpacityAndEvents(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#b { opacity: 1; transition: opacity 100ms linear, width 50ms; width: 10px; height: 10px; }
#b.off { opacity: 0.2; width: 20px; }
</style></head><body><div id=b></div></body></html>`)
	b := res.ByID["b"].(*El)
	var events []string
	res.Engine.SetAnimationEventHandler(func(el *El, typ, name string, elapsed float64) {
		events = append(events, typ+":"+name)
	})
	b.SetClass("off")
	res.Engine.FlushPendingStyles()
	if b.anim == nil || b.anim.trans["opacity"] == nil {
		t.Fatal("no opacity transition started")
	}
	start := b.anim.trans["opacity"].start
	b.tickAnimations(start.Add(50 * time.Millisecond))
	if o := b.Style().Opacity; math.Abs(float64(o)-0.6) > 0.02 {
		t.Fatalf("opacity halfway = %v, want 0.6", o)
	}
	if done := b.tickAnimations(start.Add(150 * time.Millisecond)); !done {
		t.Fatal("transition still running after its duration")
	}
	if o := b.Style().Opacity; math.Abs(float64(o)-0.2) > 0.001 {
		t.Fatalf("final opacity = %v", o)
	}
	got := strings.Join(events, " ")
	for _, want := range []string{"transitionrun:opacity", "transitionstart:opacity", "transitionend:opacity", "transitionend:width"} {
		if !strings.Contains(got, want) {
			t.Errorf("events %q lack %q", got, want)
		}
	}
}

func TestKeyframesFillForwards(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
@keyframes fadeIn { from { opacity: 0; transform: translateY(20px) } to { opacity: 1; transform: none } }
#a { opacity: 0; animation: fadeIn 200ms ease-out 2 alternate forwards; width: 10px; height: 10px; }
</style></head><body><div id=a></div></body></html>`)
	a := res.ByID["a"].(*El)
	var events []string
	res.Engine.SetAnimationEventHandler(func(el *El, typ, name string, elapsed float64) {
		events = append(events, typ)
	})
	if a.anim == nil || len(a.anim.anims) != 1 {
		t.Fatalf("animation not started: %+v", a.anim)
	}
	start := a.anim.anims[0].start
	a.tickAnimations(start.Add(time.Millisecond))
	if o := a.Style().Opacity; o > 0.1 || o == 0 {
		t.Fatalf("opacity at start = %v, want ~0", o)
	}
	if a.Box.Transform == nil {
		t.Fatal("no transform at start")
	}
	a.tickAnimations(start.Add(210 * time.Millisecond)) // second, reversed iteration
	if o := a.Style().Opacity; o < 0.9 && o != 0 {
		t.Fatalf("opacity early in the reversed iteration = %v, want near 1", o)
	}
	if done := a.tickAnimations(start.Add(500 * time.Millisecond)); !done {
		t.Fatal("still running after 2 iterations")
	}
	// alternate ×2 ends on the "from" keyframe; forwards holds it.
	if o := a.Style().Opacity; o > 0.01 && o != 0.0001 {
		t.Fatalf("held opacity = %v, want 0 (from)", o)
	}
	if got := strings.Join(events, " "); got != "animationstart animationiteration animationend" {
		t.Fatalf("events %q", got)
	}
}

func TestParseEasingAndTime(t *testing.T) {
	if d := parseTime(".3s"); d != 300*time.Millisecond {
		t.Fatal(d)
	}
	if d := parseTime("150ms"); d != 150*time.Millisecond {
		t.Fatal(d)
	}
	e := parseEasing("ease-in-out")
	if v := e(0.5); math.Abs(v-0.5) > 0.01 {
		t.Fatalf("ease-in-out(0.5) = %v", v)
	}
	if v := parseEasing("steps(4, end)")(0.6); v != 0.5 {
		t.Fatalf("steps = %v", v)
	}
}

// A running animation reports its dirty rect in window space: inside a
// scrolled view that is the element's on-screen place, not its content
// coordinates (which would repaint the wrong band and leave it stale).
func TestAnimatorDirtyRectInWindowSpace(t *testing.T) {
	win, res := renderWeb(t, `<!doctype html><html><head><style>
body { margin: 0 }
#pad { height: 300px }
#b { opacity: 1; transition: opacity 100ms linear; width: 50px; height: 40px; }
#b.off { opacity: 0.2 }
</style></head><body><div id=pad></div><div id=b></div><div style="height:600px"></div></body></html>`)
	sv := widgets.NewScrollView()
	sv.SetContentAuto(res.Root)
	win.SetRoot(sv)
	sv.Measure(qui.Size{W: 400, H: 300})
	sv.Layout(qui.Rect{W: 400, H: 300})
	sv.ScrollTo(200)
	sv.Layout(qui.Rect{W: 400, H: 300})
	b := res.ByID["b"].(*El)
	b.SetClass("off")
	res.Engine.FlushPendingStyles()
	if b.anim == nil {
		t.Fatal("no transition started")
	}
	dirty, _ := (&elAnimator{e: b}).Tick(b.anim.trans["opacity"].start.Add(50 * time.Millisecond))
	want := qui.PaintBoundsInWindow(b)
	if dirty != want {
		t.Fatalf("animator dirty rect %+v, want window-space %+v", dirty, want)
	}
	if want.Y > 150 {
		t.Fatalf("element should sit near y=100 on screen after scrolling 200px, at %+v", want)
	}
}

// Toggling only animation-play-state (react.dev's marquee starts paused
// and a script sets it running when the section scrolls into view) must
// resume the animation, and pausing must hold the current frame.
func TestAnimationPlayStateToggle(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
@keyframes fade { from { opacity: 0 } to { opacity: 1 } }
#a { animation: fade 1000ms linear infinite; width: 10px; height: 10px; }
</style></head><body><div id=a style="animation-play-state:paused"></div></body></html>`)
	a := res.ByID["a"].(*El)
	if a.anim == nil || len(a.anim.anims) != 1 {
		t.Fatalf("animation not created: %+v", a.anim)
	}
	run := a.anim.anims[0]
	if !a.tickAnimations(time.Now().Add(400 * time.Millisecond)) {
		t.Fatal("a paused animation still asks for frames")
	}
	if o := a.Style().Opacity; o > 0.05 {
		t.Fatalf("paused animation advanced: opacity %v", o)
	}
	a.SetAttr("style", "animation-play-state: running;")
	res.Engine.FlushPendingStyles()
	if run.spec.paused {
		t.Fatal("play-state change did not reach the running animation")
	}
	resumed := time.Now()
	if a.tickAnimations(resumed.Add(500 * time.Millisecond)) {
		t.Fatal("a resumed infinite animation reports done")
	}
	if o := a.Style().Opacity; math.Abs(float64(o)-0.5) > 0.1 {
		t.Fatalf("opacity 500ms after resume = %v, want ~0.5", o)
	}
	a.SetAttr("style", "animation-play-state: paused;")
	res.Engine.FlushPendingStyles()
	held := a.Style().Opacity
	a.tickAnimations(time.Now().Add(300 * time.Millisecond))
	if o := a.Style().Opacity; math.Abs(float64(o-held)) > 0.02 {
		t.Fatalf("paused again but opacity moved %v -> %v", held, o)
	}
}

// TestTransitionsOnComputedValues (audit 05 H13): an inherited change
// starts a transition, a respelled value does not, and reversing a
// running transition shortens it (css-transitions-1 §3).
func TestTransitionsOnComputedValues(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#p { color: red; --o: 1 }
#p.blue { color: blue; --o: 0.5 }
#c { transition: color 100ms, opacity 1s linear; opacity: var(--o); width: 10px; height: 10px }
#c.same { opacity: 1.0 }
</style></head><body><div id=p><div id=c></div></div></body></html>`)
	p, c := res.ByID["p"].(*El), res.ByID["c"].(*El)
	var events []string
	res.Engine.SetAnimationEventHandler(func(el *El, typ, name string, elapsed float64) {
		if el == c {
			events = append(events, typ+":"+name)
		}
	})
	c.SetClass("same") // opacity: var(--o) = 1 → 1.0: no transition
	res.Engine.FlushPendingStyles()
	if c.anim != nil && c.anim.trans["opacity"] != nil {
		t.Fatal("a respelled equal value started a transition")
	}
	c.SetClass("")
	res.Engine.FlushPendingStyles()
	p.SetClass("blue") // inherited color and the var() behind opacity change
	res.Engine.FlushPendingStyles()
	got := strings.Join(events, " ")
	for _, want := range []string{"transitionrun:color", "transitionrun:opacity"} {
		if !strings.Contains(got, want) {
			t.Fatalf("events %q lack %q", got, want)
		}
	}
	// Reverse a quarter of the way through: the way back takes a quarter.
	tr := c.anim.trans["opacity"]
	tr.start = time.Now().Add(-250 * time.Millisecond)
	p.SetClass("")
	res.Engine.FlushPendingStyles()
	back := c.anim.trans["opacity"]
	if back == tr {
		t.Fatal("no reversed transition")
	}
	if d := back.spec.dur; d < 230*time.Millisecond || d > 280*time.Millisecond {
		t.Errorf("reversed duration = %v, want ≈250ms", d)
	}
}

// TestFilterInterpolation: filter lists interpolate function by function,
// none as identity, mismatched lists discretely.
func TestFilterInterpolation(t *testing.T) {
	cases := []struct {
		a, b string
		t    float64
		want string
	}{
		{"blur(0px)", "blur(10px)", 0.5, "blur(5px)"},
		{"", "grayscale(100%) blur(4px)", 0.25, "grayscale(0.25) blur(1px)"},
		{"brightness(2)", "", 0.5, "brightness(1.5)"},
		{"hue-rotate(0deg)", "hue-rotate(1turn)", 0.5, "hue-rotate(180deg)"},
		{"blur(2px)", "sepia(1)", 0.4, "blur(2px)"},
		{"blur(2px)", "sepia(1)", 0.6, "sepia(1)"},
		{"drop-shadow(0px 0px 0px rgb(0, 0, 0))", "drop-shadow(10px 20px 4px rgb(0, 0, 0))", 0.5,
			"drop-shadow(rgba(0, 0, 0, 1) 5px 10px 2px)"},
		{"", "drop-shadow(10px 10px 10px rgb(255, 0, 0))", 0.5, "drop-shadow(rgba(255, 0, 0, 0.5) 5px 5px 5px)"},
	}
	for _, c := range cases {
		if got := lerpFilter(c.a, c.b, c.t); got != c.want {
			t.Errorf("lerpFilter(%q, %q, %v) = %q, want %q", c.a, c.b, c.t, got, c.want)
		}
	}
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#f { transition: filter 100ms linear; width: 10px; height: 10px }
#f.on { filter: blur(10px) }
</style></head><body><div id=f></div></body></html>`)
	f := res.ByID["f"].(*El)
	f.SetClass("on")
	res.Engine.FlushPendingStyles()
	tr := f.anim.trans["filter"]
	if tr == nil {
		t.Fatal("no filter transition")
	}
	f.tickAnimations(tr.start.Add(50 * time.Millisecond))
	if b, ok := f.Box.Filter.(qui.BlurImageFilter); !ok || math.Abs(float64(b.Radius)-5) > 0.2 {
		t.Errorf("filter halfway = %#v, want blur(5px)", f.Box.Filter)
	}
}

// TestStartingStyle (css-transitions-2 §3.1): an element's first style
// transitions from its @starting-style style.
func TestStartingStyle(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#s { opacity: 1; transition: opacity 100ms linear; width: 10px; height: 10px }
@starting-style { #s { opacity: 0 } }
#n { opacity: 1; transition: opacity 100ms linear; width: 10px; height: 10px }
</style></head><body><div id=s></div><div id=n></div></body></html>`)
	s, n := res.ByID["s"].(*El), res.ByID["n"].(*El)
	if n.anim != nil && n.anim.trans["opacity"] != nil {
		t.Error("an element without a starting style transitioned in")
	}
	tr := s.anim.trans["opacity"]
	if s.anim == nil || tr == nil {
		t.Fatal("no transition from the starting style")
	}
	s.tickAnimations(tr.start.Add(50 * time.Millisecond))
	if o := s.Style().Opacity; math.Abs(float64(o)-0.5) > 0.02 {
		t.Errorf("opacity halfway = %v, want 0.5", o)
	}
	// The starting rule never applies at rest.
	if s.lastCS.HasOpacity && s.lastCS.Opacity != 1 {
		t.Errorf("resting opacity = %v", s.lastCS.Opacity)
	}
}

// TestWidthTransition: a px width interpolates and lays out each frame.
func TestWidthTransition(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#w { width: 100px; height: 10px; transition: width 100ms linear }
#w.wide { width: 200px }
</style></head><body><div id=w></div></body></html>`)
	w := res.ByID["w"].(*El)
	w.SetClass("wide")
	res.Engine.FlushPendingStyles()
	tr := w.anim.trans["width"]
	if tr == nil {
		t.Fatal("no width transition")
	}
	w.tickAnimations(tr.start.Add(50 * time.Millisecond))
	if got := w.Style().Width; math.Abs(float64(got)-150) > 1 {
		t.Errorf("width halfway = %v, want 150", got)
	}
	w.tickAnimations(tr.start.Add(200 * time.Millisecond))
	if got := w.Style().Width; got != 200 {
		t.Errorf("final width = %v, want 200", got)
	}
}

// TestMarginInsetTransition: margins and insets interpolate as px lengths
// and settle on the styled value.
func TestMarginInsetTransition(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#m { position: relative; left: 0px; margin-top: 0px; width: 10px; height: 10px; transition: left 100ms linear, margin-top 100ms linear }
#m.on { left: 100px; margin-top: 40px }
</style></head><body><div id=m></div></body></html>`)
	m := res.ByID["m"].(*El)
	m.SetClass("on")
	res.Engine.FlushPendingStyles()
	tr := m.anim.trans["left"]
	if tr == nil || m.anim.trans["margin-top"] == nil {
		t.Fatal("no left / margin-top transition")
	}
	m.tickAnimations(tr.start.Add(50 * time.Millisecond))
	if got := m.Box.PosOffset.X; math.Abs(float64(got)-50) > 1 {
		t.Errorf("left halfway = %v, want 50", got)
	}
	if got := m.Style().Margin.Top; math.Abs(float64(got)-20) > 1 {
		t.Errorf("margin-top halfway = %v, want 20", got)
	}
	m.tickAnimations(tr.start.Add(200 * time.Millisecond))
	if got := m.Box.PosOffset.X; got != 100 {
		t.Errorf("final left = %v, want 100", got)
	}
	if got := m.Style().Margin.Top; got != 40 {
		t.Errorf("final margin-top = %v, want 40", got)
	}
}

// A tick that changes nothing drawn damages nothing (Blink invalidates
// paint only for a visual style difference): a steps() animation between
// its steps, and an animation of a property qui does not animate (a
// sprite sheet's background-position on modelscope.cn, ticking a
// 1708×28 strip 20 times a second for nothing).
func TestAnimationTickDamagesOnlyOnChange(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
@keyframes sprite { to { background-position: -1000px 0 } }
@keyframes blink { to { opacity: 0.2 } }
#s { animation: sprite 5s steps(60) infinite; width: 100px; height: 20px }
#b { animation: blink 1s steps(2) infinite; width: 10px; height: 10px }
</style></head><body><div id=s></div><div id=b></div></body></html>`)
	s, b := res.ByID["s"].(*El), res.ByID["b"].(*El)
	if s.anim == nil || b.anim == nil {
		t.Fatal("animations not started")
	}
	tick := func(e *El, at time.Duration) qui.Rect {
		r, _ := (&elAnimator{e: e}).Tick(e.anim.anims[0].start.Add(at))
		return r
	}
	for _, at := range []time.Duration{10, 50, 90} {
		if r := tick(s, at*time.Millisecond); !r.IsEmpty() {
			t.Errorf("background-position sprite at %v damaged %v", at, r)
		}
	}
	tick(b, 10*time.Millisecond) // first value on the box
	if r := tick(b, 100*time.Millisecond); !r.IsEmpty() {
		t.Errorf("steps(2) within its first step damaged %v", r)
	}
	if r := tick(b, 600*time.Millisecond); r.IsEmpty() {
		t.Error("steps(2) at its second step did not damage")
	}
}

// color animates, and inherits while it does: the animated value enters the
// cascade, so a child's text follows (Apple's ribbon animates a <div>'s
// color; its text is in a <span>).
func TestKeyframesColorInherits(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
:root { --from: rgb(240, 240, 240); --to: rgb(0, 0, 0) }
@keyframes tc { 0% { color: var(--from) } 100% { color: var(--to) } }
#p { color: var(--from); animation: 100ms linear 0s 1 normal forwards running tc; }
</style></head><body><div id=p><span id=s>text</span></div></body></html>`)
	p, s := res.ByID["p"].(*El), res.ByID["s"].(*El)
	if p.anim == nil || len(p.anim.anims) != 1 {
		t.Fatalf("animation not started: %+v", p.anim)
	}
	start := p.anim.anims[0].start
	p.tickAnimations(start.Add(50 * time.Millisecond))
	res.Engine.FlushPendingStyles()
	if c := s.ComputedStyle().Color; math.Abs(float64(c.R)-120.0/255) > 0.03 {
		t.Fatalf("child color halfway = %+v, want ~rgb(120,120,120)", c)
	}
	p.tickAnimations(start.Add(200 * time.Millisecond))
	res.Engine.FlushPendingStyles()
	if c := s.ComputedStyle().Color; c.R > 0.01 {
		t.Fatalf("child color after forwards = %+v, want black", c)
	}
	if c := p.ComputedStyle().Color; c.R > 0.01 {
		t.Fatalf("own color after forwards = %+v, want black", c)
	}
}

// A compositor curve moves the box as the UI thread's own sampling does
// when the keyframes take var(): the values are the element's, resolved
// against its custom properties (Blink snapshots a composited animation's
// keyframes against the element's style). Bilibili's scrolling comments
// are translateX(var(--translateX)) with a negative length; read raw, the
// curve moved them right, off the player, and none showed on the GPU.
func TestCompositorCurveResolvesKeyframeVars(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
@keyframes roll { from { transform: translateX(0) } to { transform: translateX(var(--translateX)) } }
#d { --translateX: -900px; width: 50px; height: 10px; will-change: transform; animation: roll 8s linear forwards }
</style></head><body><div id=d></div></body></html>`)
	d := res.ByID["d"].(*El)
	if d.anim == nil || len(d.anim.anims) != 1 {
		t.Fatal("no running animation")
	}
	a := d.anim.anims[0]
	curve, tm := d.compositorCurve(a)
	if curve == nil || tm.Period != 8*time.Second {
		t.Fatalf("no curve (timing %+v)", tm)
	}
	at := a.start.Add(2 * time.Second)
	bt, ok := curve(at)
	if !ok || bt == nil || bt.Resolve == nil {
		t.Fatalf("curve at 2s: %v %v", bt, ok)
	}
	got := bt.Resolve(50, 10).TX
	out := map[string]animVal{}
	d.sampleAnimation(a, at, d.lastCS.FontSize, out)
	want := resolveTransformOps(out["transform"].ops, 50, 10).TX
	if math.Abs(float64(got+225)) > 0.5 || math.Abs(float64(got-want)) > 0.01 {
		t.Fatalf("curve at a quarter: tx=%v, want -225 (the UI thread samples %v)", got, want)
	}
}

// A computed style asked for in state (getComputedStyle) is kept across
// restyles of other elements — a page restyling something every frame
// made every answer stale — and answered anew once the element itself is
// restyled, even when its resting style is the same and only a :hover
// rule tells the two classes apart.
func TestComputedStyleForStateKeptAcrossOtherRestyles(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
.a:hover { color: rgb(255, 0, 0) }
</style></head><body><div id=x class=b>x</div><div id=o>o</div></body></html>`)
	x, o := res.ByID["x"].(*El), res.ByID["o"].(*El)
	eng := res.Engine
	eng.InvalidateStateStyles()
	first := x.ComputedStyleForState(x, nil)
	if first == nil {
		t.Fatal("no style")
	}
	o.SetAttr("style", "width: 10px")
	eng.FlushPendingStyles()
	eng.InvalidateStateStyles()
	if again := x.ComputedStyleForState(x, nil); again != first {
		t.Fatal("the answer was computed anew after a restyle of another element")
	}
	x.SetClass("a")
	eng.FlushPendingStyles()
	eng.InvalidateStateStyles()
	cs := x.ComputedStyleForState(x, nil)
	if c := cs.Color; c.R < 0.99 || c.G > 0.01 {
		t.Fatalf("after the class change the hovered color is %+v, want red", c)
	}
}

// will-change: transform with no animation makes the box a static layer
// with a curve that stands at its computed transform; dropping it (or an
// animation taking over) unmarks it.
func TestWillChangeTransformIsStaticLayer(t *testing.T) {
	_, res := renderWeb(t, `<!doctype html><html><head><style>
#d { width: 50px; height: 10px; will-change: opacity, transform; transform: translateX(30px) }
</style></head><body><div id=d></div></body></html>`)
	d := res.ByID["d"].(*El)
	if !d.staticLayer {
		t.Fatal("will-change: transform did not make a static layer")
	}
	cs := d.lastCS
	bt := boxTransformOf(cs)
	if bt == nil || bt.TX != 30 && (bt.Resolve == nil || bt.Resolve(50, 10).TX != 30) {
		t.Fatalf("transform %+v", bt)
	}
	d.SetAttr("style", "will-change: auto")
	res.Engine.FlushPendingStyles()
	if d.staticLayer {
		t.Fatal("still a static layer after will-change: auto")
	}
}
