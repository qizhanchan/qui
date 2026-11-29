package htmlcss

import (
	"github.com/qizhanchan/qui"
	"testing"
)

func TestRegisteredPropertyInitialPaintAndInheritance(t *testing.T) {
	r := RenderDoc(`<body><div id="parent"><div id="child"></div><div id="inherit"></div></div></body>`, `
 @property --ring-size {syntax:"<length>";inherits:false;initial-value:1px}
 @property --tint {syntax:"<color>";inherits:true;initial-value:blue}
 #parent{--ring-size:4px;--tint:red}
 #child,#inherit{box-shadow:0 0 0 var(--ring-size) var(--tint)}
 #inherit{--ring-size:inherit}
 `, Options{})
	child := r.ByID["child"].(*El).lastCS
	inherited := r.ByID["inherit"].(*El).lastCS
	if !child.HasShadow || child.Shadow.Spread != 1 {
		t.Fatalf("initial ring missing: %+v", child.Shadow)
	}
	if inherited.Shadow.Spread != 4 {
		t.Fatalf("explicit inherit failed: %+v", inherited.Shadow)
	}
	if child.Shadow.Color.R != 1 {
		t.Fatal("inheriting registered property lost parent color")
	}
}

func TestInlineSVGDescendantStyles(t *testing.T) {
	r := RenderDoc(`<body><svg id="icon" width="20" height="20" viewBox="0 0 20 20" fill="none"><path id="path" class="shape" d="M0 0h20v20H0z"/></svg></body>`, `:root{--paint:lab(60% -10 -30)}.shape{fill:var(--paint)}`, Options{ScriptDOM: true})
	e := r.ByID["icon"].(*El)
	img := e.media().inlineSVG.Rasterize(20, 20, qui.Color{})
	_, _, _, a := img.At(10, 10).RGBA()
	if a < 65000 {
		t.Fatal("class-styled SVG descendant is transparent")
	}
	r.ByID["path"].(*El).SetAttr("style", "fill:red")
	r.Engine.FlushPendingStyles()
	img = e.media().inlineSVG.Rasterize(20, 20, qui.Color{})
	red, green, _, a := img.At(10, 10).RGBA()
	if a < 65000 || red < 65000 || green > 100 {
		t.Fatal("SVG descendant style mutation did not repaint")
	}
}

func TestRepeatedGradientTilePaint(t *testing.T) {
	r := RenderDoc(`<div id="x"></div>`, `#x{background-image:repeating-linear-gradient(90deg,red 0 1px,transparent 0 50%);background-size:8px 8px}`, Options{})
	e := r.ByID["x"].(*El)
	if e.Box.BackgroundShader == nil {
		t.Fatal("repeating gradient missing")
	}
	sh := e.Box.BackgroundShader(qui.Rect{W: 40, H: 20})
	for _, x := range []float32{.5, 4.5, 8.5, 12.5} {
		if sh.ColorAt(x, 2).A < .9 {
			t.Errorf("stripe missing at %v", x)
		}
	}
	for _, x := range []float32{2, 6, 10, 14} {
		if sh.ColorAt(x, 2).A > .1 {
			t.Errorf("transparent stripe painted at %v", x)
		}
	}
}

// Tailwind v4's ring: `calc(1px + var(--tw-ring-offset-width))` with the
// offset registered as <length> with `initial-value: 0`. A registered
// length's zero computes to 0px; left as a number the calc() — and the
// whole box-shadow — was invalid.
func TestRegisteredLengthZeroComputesToPx(t *testing.T) {
	r := RenderDoc(`<body><div id="init"></div><div id="decl"></div><div id="num"></div></body>`, `
 @property --off {syntax:"<length>";inherits:false;initial-value:0}
 @property --n {syntax:"<number>";inherits:false;initial-value:0}
 #init{box-shadow:0 0 0 calc(1px + var(--off)) red}
 #decl{--off:0;box-shadow:0 0 0 calc(2px + var(--off)) red}
 #num{width:calc(10px * (1 + var(--n)))}
 `, Options{Web: true})
	for id, want := range map[string]float32{"init": 1, "decl": 2} {
		cs := r.ByID[id].(*El).lastCS
		if !cs.HasShadow || cs.Shadow.Spread != want {
			t.Errorf("#%s: ring spread = %+v, want %v", id, cs.Shadow, want)
		}
	}
	if v, _ := r.ByID["num"].(*El).lastCS.customProps.get("--n"); v != "0" {
		t.Errorf("<number> zero computed to %q, want 0", v)
	}
}
