package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// css-backgrounds-3 §7.1: a shadow without a color uses currentcolor.
func TestP1BoxShadowCurrentColor(t *testing.T) {
	cs := p1Style(t, `#a { color: rgb(0, 0, 255); box-shadow: 2px 3px 4px }`, `<div id="a">x</div>`, "a")
	if !cs.HasShadow || cs.Shadow.Color != (qui.Color{B: 1, A: 1}) {
		t.Errorf("shadow color %+v, want the element's color (blue)", cs.Shadow.Color)
	}
}

// css-transforms-1 §6: transform-origin keywords by axis, lengths, z.
func TestP1TransformOrigin(t *testing.T) {
	for _, c := range []struct {
		in             string
		ok             bool
		fx, fy, px, py float32
	}{
		{"top", true, 0.5, 0, 0, 0},
		{"right", true, 1, 0.5, 0, 0},
		{"10px", true, 0, 0.5, 10, 0},
		{"top left", true, 0, 0, 0, 0},
		{"bottom right 5px", true, 1, 1, 0, 0},
		{"10px 20%", true, 0, 0.2, 10, 0},
		{"left 2em", true, 0, 0, 0, 32},
		{"calc(50% + 4px) center", true, 0.5, 0.5, 4, 0},
		{"top 10px", false, 0, 0, 0, 0},  // a length after a vertical keyword
		{"10px left", false, 0, 0, 0, 0}, // a horizontal keyword second
		{"left right", false, 0, 0, 0, 0},
		{"left top 10%", false, 0, 0, 0, 0}, // z is a <length>, not a percentage
		{"a b c d", false, 0, 0, 0, 0},
	} {
		o, ok := parseTransformOrigin(c.in, 16)
		if ok != c.ok {
			t.Errorf("transform-origin %q: ok %v, want %v", c.in, ok, c.ok)
			continue
		}
		if ok && (o.fx != c.fx || o.fy != c.fy || o.px != c.px || o.py != c.py) {
			t.Errorf("transform-origin %q = %+v, want fx %v fy %v px %v py %v", c.in, o, c.fx, c.fy, c.px, c.py)
		}
	}
	// The length part reaches the painted transform.
	cs := p1Style(t, `#a { transform: rotate(10deg); transform-origin: 10px 20px }`, `<div id="a">x</div>`, "a")
	if bt := boxTransformOf(cs); bt == nil || bt.OXPx != 10 || bt.OYPx != 20 || bt.OX != 0 || bt.OY != 0 {
		t.Errorf("BoxTransform origin = %+v, want 0+10px, 0+20px", bt)
	}
}

// css-images-3 §5.5: object-fit none is the natural size, scale-down the
// smaller of none and contain.
func TestP1ObjectFit(t *testing.T) {
	for v, want := range map[string]qui.ImageFit{
		"fill": qui.ImageStretch, "cover": qui.ImageCover, "contain": qui.ImageContain,
		"none": qui.ImageNone, "scale-down": qui.ImageScaleDown,
	} {
		if got := objectFit(&ComputedStyle{raw: map[string]string{"object-fit": v}}); got != want {
			t.Errorf("object-fit %s → %v, want %v", v, got, want)
		}
	}
	for _, c := range []struct {
		fit        qui.ImageFit
		iw, ih     float32
		w, h, want float32
		crop       bool
	}{
		{qui.ImageNone, 50, 50, 200, 100, 1, true},
		{qui.ImageScaleDown, 50, 50, 200, 100, 1, false},      // small image: natural size
		{qui.ImageScaleDown, 400, 400, 200, 100, 0.25, false}, // big image: contain
		{qui.ImageContain, 50, 50, 200, 100, 2, false},
		{qui.ImageCover, 50, 50, 200, 100, 4, true},
	} {
		if sc, crop := qui.FitScale(c.fit, c.iw, c.ih, c.w, c.h); sc != c.want || crop != c.crop {
			t.Errorf("FitScale(%v, %vx%v in %vx%v) = %v, %v; want %v, %v", c.fit, c.iw, c.ih, c.w, c.h, sc, crop, c.want, c.crop)
		}
	}
}

// css-ui-4 §5.2: cursor: none renders no cursor.
func TestP1CursorNone(t *testing.T) {
	if shape, declared, _ := parseCursor("none"); shape != qui.CursorHidden || !declared {
		t.Errorf("cursor: none → %v (declared %v), want CursorHidden", shape, declared)
	}
	if shape, declared, _ := parseCursor("url(x.cur), none"); shape != qui.CursorHidden || !declared {
		t.Errorf("cursor: url(), none → %v, want the none fallback", shape)
	}
}

// css-fonts-4 §2.4: oblique (with an angle in [-90deg, 90deg]) is a slant;
// oblique 0deg is normal; anything else is invalid.
func TestP1FontStyleOblique(t *testing.T) {
	for _, c := range []struct {
		in         string
		italic, ok bool
	}{
		{"normal", false, true}, {"italic", true, true}, {"oblique", true, true},
		{"oblique 14deg", true, true}, {"oblique -0.2rad", true, true},
		{"oblique 0deg", false, true}, {"oblique 100deg", false, false},
		{"oblique 10px", false, false}, {"italic bold", false, false},
	} {
		italic, ok := parseFontStyle(c.in)
		if italic != c.italic || ok != c.ok {
			t.Errorf("font-style %q = %v, %v; want %v, %v", c.in, italic, ok, c.italic, c.ok)
		}
	}
	cs := p1Style(t, `#a { font-style: italic } #b { font-style: oblique 10deg } #c { font-style: oblique 0deg }`,
		`<div id="a"><span id="b">x</span><span id="c">y</span></div>`, "b")
	if !cs.Italic {
		t.Errorf("oblique 10deg should slant")
	}
}

// css-color-4 §11.2: any opacity below 1 — 0 included — makes a stacking
// context.
func TestP1OpacityZeroStacking(t *testing.T) {
	box := widgets.NewBox(qui.FlowLayout{})
	applyStacking(box, &ComputedStyle{Opacity: 0, HasOpacity: true})
	if !box.StackingContext {
		t.Errorf("opacity: 0 should establish a stacking context")
	}
	box = widgets.NewBox(qui.FlowLayout{})
	applyStacking(box, &ComputedStyle{})
	if box.StackingContext {
		t.Errorf("no opacity declared: no stacking context")
	}
}

// css-animations-1 §3: a keyframe's own animation-timing-function eases
// the interval that starts at it, replacing the element's.
func TestP1KeyframeTimingFunction(t *testing.T) {
	frames := []keyframe{
		{offset: 0, decls: map[string]string{"opacity": "0", "animation-timing-function": "linear"}},
		{offset: 0.5, decls: map[string]string{"opacity": "0.5"}},
		{offset: 1, decls: map[string]string{"opacity": "1"}},
	}
	sp := animSpec{ease: parseEasing("steps(1, end)")}
	cf := (&runAnimation{frames: frames}).compileFrames(16, nil)
	if v, ok := cf.valueAt("opacity", frames, 0.25, sp, animVal{}); !ok || absf(v.f-0.25) > 1e-3 {
		t.Errorf("first interval (linear keyframe easing) at 25%%: %v, want 0.25", v.f)
	}
	if v, ok := cf.valueAt("opacity", frames, 0.75, sp, animVal{}); !ok || absf(v.f-0.5) > 1e-3 {
		t.Errorf("second interval (element's steps(1)) at 75%%: %v, want 0.5", v.f)
	}
}
