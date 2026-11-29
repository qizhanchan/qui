package htmlcss

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// CSS Transitions and CSS Animations (@keyframes) for the paint-only
// properties: opacity, transform and background-color. A changed value of
// a transitioned property eases from what is on screen to the new value;
// a running animation interpolates its keyframes. Each frame the animated
// values override the computed ones on the element's box (layout is
// untouched), and the lifecycle events — transitionrun / transitionstart /
// transitionend / transitioncancel, animationstart / animationiteration /
// animationend / animationcancel — reach the engine's AnimationEventHandler,
// which a script engine turns into DOM events. Other properties change
// instantly, but their transitions still report transitionend so scripts
// waiting on it carry on.

// keyframe is one @keyframes step.
type keyframe struct {
	offset float32 // 0..1
	decls  map[string]string
}

// --- timing functions ---

type easing func(t float64) float64

func cubicBezier(x1, y1, x2, y2 float64) easing {
	return func(t float64) float64 {
		if t <= 0 || t >= 1 {
			return t
		}
		// Solve x(u) = t by Newton then bisection, return y(u).
		bx := func(u float64) float64 { return 3*x1*u*(1-u)*(1-u) + 3*x2*u*u*(1-u) + u*u*u }
		by := func(u float64) float64 { return 3*y1*u*(1-u)*(1-u) + 3*y2*u*u*(1-u) + u*u*u }
		lo, hi, u := 0.0, 1.0, t
		for i := 0; i < 24; i++ {
			x := bx(u)
			if math.Abs(x-t) < 1e-5 {
				break
			}
			if x < t {
				lo = u
			} else {
				hi = u
			}
			u = (lo + hi) / 2
		}
		return by(u)
	}
}

func parseEasing(v string) easing {
	v = strings.TrimSpace(strings.ToLower(v))
	switch v {
	case "linear":
		return func(t float64) float64 { return t }
	case "", "ease":
		return cubicBezier(0.25, 0.1, 0.25, 1)
	case "ease-in":
		return cubicBezier(0.42, 0, 1, 1)
	case "ease-out":
		return cubicBezier(0, 0, 0.58, 1)
	case "ease-in-out":
		return cubicBezier(0.42, 0, 0.58, 1)
	case "step-start":
		return func(t float64) float64 { return math.Ceil(t) }
	case "step-end":
		return func(t float64) float64 { return math.Floor(t) }
	}
	if strings.HasPrefix(v, "cubic-bezier(") && strings.HasSuffix(v, ")") {
		parts := strings.Split(v[len("cubic-bezier("):len(v)-1], ",")
		if len(parts) == 4 {
			var f [4]float64
			for i, p := range parts {
				x, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
				if err != nil {
					return cubicBezier(0.25, 0.1, 0.25, 1)
				}
				f[i] = x
			}
			return cubicBezier(f[0], f[1], f[2], f[3])
		}
	}
	if strings.HasPrefix(v, "steps(") && strings.HasSuffix(v, ")") {
		parts := strings.Split(v[len("steps("):len(v)-1], ",")
		n, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
		if n < 1 {
			n = 1
		}
		start := len(parts) > 1 && strings.Contains(parts[1], "start")
		return func(t float64) float64 {
			if start {
				return math.Min(1, math.Ceil(t*float64(n))/float64(n))
			}
			return math.Floor(t*float64(n)) / float64(n)
		}
	}
	return cubicBezier(0.25, 0.1, 0.25, 1)
}

// parseTime reads a CSS <time> ("200ms", ".3s").
func parseTime(v string) time.Duration {
	v = strings.TrimSpace(strings.ToLower(v))
	unit, num := time.Second, strings.TrimSuffix(v, "s")
	if strings.HasSuffix(v, "ms") {
		unit, num = time.Millisecond, strings.TrimSuffix(v, "ms")
	} else if !strings.HasSuffix(v, "s") {
		return 0
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	return time.Duration(math.Round(f * float64(unit)))
}

// --- specs from computed style ---

type transitionSpec struct {
	prop       string // "all" or a property name
	dur, delay time.Duration
	ease       easing
	easeSrc    string
}

type animSpec struct {
	name       string
	dur, delay time.Duration
	ease       easing
	easeSrc    string
	iterations float64 // math.Inf(1) for infinite
	direction  string  // normal reverse alternate alternate-reverse
	fill       string  // none forwards backwards both
	paused     bool
}

// splitList splits a comma-separated list at the top level.
func splitList(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := splitTopLevel(v, ',')
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isTimeToken(t string) bool {
	t = strings.ToLower(t)
	return (strings.HasSuffix(t, "ms") || strings.HasSuffix(t, "s")) && len(t) > 1 &&
		(t[0] >= '0' && t[0] <= '9' || t[0] == '.' || t[0] == '-')
}

func isEasingToken(t string) bool {
	t = strings.ToLower(t)
	switch t {
	case "linear", "ease", "ease-in", "ease-out", "ease-in-out", "step-start", "step-end":
		return true
	}
	return strings.HasPrefix(t, "cubic-bezier(") || strings.HasPrefix(t, "steps(")
}

// transitions reads transition / transition-* from the raw declarations.
func (cs *ComputedStyle) transitions() []transitionSpec {
	var out []transitionSpec
	for _, item := range splitList(cs.raw["transition"]) {
		ts := transitionSpec{prop: "all"}
		times := 0
		for _, tok := range fieldsTopLevel(item) {
			switch {
			case isTimeToken(tok):
				if times == 0 {
					ts.dur = parseTime(tok)
				} else {
					ts.delay = parseTime(tok)
				}
				times++
			case isEasingToken(tok):
				ts.easeSrc = tok
			default:
				ts.prop = strings.ToLower(tok)
			}
		}
		out = append(out, ts)
	}
	longhand := func(name string, set func(i int, v string)) {
		vals := splitList(cs.raw[name])
		if len(vals) == 0 {
			return
		}
		if len(out) == 0 {
			out = make([]transitionSpec, len(vals))
			for i := range out {
				out[i].prop = "all"
			}
		}
		for i := range out {
			set(i, vals[i%len(vals)])
		}
	}
	longhand("transition-property", func(i int, v string) { out[i].prop = strings.ToLower(v) })
	longhand("transition-duration", func(i int, v string) { out[i].dur = parseTime(v) })
	longhand("transition-delay", func(i int, v string) { out[i].delay = parseTime(v) })
	longhand("transition-timing-function", func(i int, v string) { out[i].easeSrc = v })
	for i := range out {
		out[i].ease = parseEasing(out[i].easeSrc)
	}
	return out
}

// transitionFor returns the transition covering prop, if any (the last
// matching entry wins, as in CSS).
func transitionFor(specs []transitionSpec, prop string) (transitionSpec, bool) {
	for i := len(specs) - 1; i >= 0; i-- {
		s := specs[i]
		if (s.prop == prop || s.prop == "all") && s.dur+s.delay > 0 {
			return s, true
		}
		if s.prop == "none" {
			return transitionSpec{}, false
		}
	}
	return transitionSpec{}, false
}

// animations reads animation / animation-* from the raw declarations.
func (cs *ComputedStyle) animations() []animSpec {
	var out []animSpec
	for _, item := range splitList(cs.raw["animation"]) {
		as := animSpec{iterations: 1, direction: "normal", fill: "none"}
		times := 0
		for _, tok := range fieldsTopLevel(item) {
			low := strings.ToLower(tok)
			switch {
			case isTimeToken(tok):
				if times == 0 {
					as.dur = parseTime(tok)
				} else {
					as.delay = parseTime(tok)
				}
				times++
			case isEasingToken(tok):
				as.easeSrc = tok
			case low == "infinite":
				as.iterations = math.Inf(1)
			case low == "normal" || low == "reverse" || low == "alternate" || low == "alternate-reverse":
				as.direction = low
			case low == "none" && as.name != "":
				as.fill = "none"
			case low == "forwards" || low == "backwards" || low == "both":
				as.fill = low
			case low == "running":
			case low == "paused":
				as.paused = true
			default:
				if f, ok := parseFloat(tok); ok {
					as.iterations = float64(f)
				} else {
					as.name = tok
				}
			}
		}
		out = append(out, as)
	}
	longhand := func(name string, set func(i int, v string)) {
		vals := splitList(cs.raw[name])
		if len(vals) == 0 {
			return
		}
		if len(out) == 0 {
			out = make([]animSpec, len(vals))
			for i := range out {
				out[i] = animSpec{iterations: 1, direction: "normal", fill: "none"}
			}
		}
		for i := range out {
			set(i, vals[i%len(vals)])
		}
	}
	longhand("animation-name", func(i int, v string) { out[i].name = v })
	longhand("animation-duration", func(i int, v string) { out[i].dur = parseTime(v) })
	longhand("animation-delay", func(i int, v string) { out[i].delay = parseTime(v) })
	longhand("animation-timing-function", func(i int, v string) { out[i].easeSrc = v })
	longhand("animation-iteration-count", func(i int, v string) {
		if strings.EqualFold(v, "infinite") {
			out[i].iterations = math.Inf(1)
		} else if f, ok := parseFloat(v); ok {
			out[i].iterations = float64(f)
		}
	})
	longhand("animation-direction", func(i int, v string) { out[i].direction = strings.ToLower(v) })
	longhand("animation-fill-mode", func(i int, v string) { out[i].fill = strings.ToLower(v) })
	longhand("animation-play-state", func(i int, v string) { out[i].paused = strings.EqualFold(v, "paused") })
	for i := range out {
		out[i].ease = parseEasing(out[i].easeSrc)
	}
	var live []animSpec
	for _, a := range out {
		if a.name != "" && !strings.EqualFold(a.name, "none") {
			live = append(live, a)
		}
	}
	return live
}

// --- animated values ---

// animatedProps are the properties animations drive frame by frame.
var animatedProps = []string{"opacity", "transform", "background-color", "border-color", "color", "box-shadow", "filter", "width", "height",
	"margin-top", "margin-right", "margin-bottom", "margin-left", "top", "right", "bottom", "left"}

// insetProps are the inset longhands, in InsetPct order.
var insetProps = [4]string{"top", "right", "bottom", "left"}

// isLengthAnimated reports the animated properties that interpolate as a
// px length and switch discretely otherwise.
func isLengthAnimated(prop string) bool {
	switch prop {
	case "width", "height", "margin-top", "margin-right", "margin-bottom", "margin-left",
		"top", "right", "bottom", "left":
		return true
	}
	return false
}

// transitionProps are the properties whose change is detected to start a
// transition (and, for the non-animated ones, to report transitionend).
var transitionProps = []string{"opacity", "transform", "background-color", "color",
	"width", "height", "max-height", "top", "left", "right", "bottom", "margin-top",
	"margin-left", "visibility", "border-color", "box-shadow", "filter"}

func isAnimated(prop string) bool {
	for _, p := range animatedProps {
		if p == prop {
			return true
		}
	}
	return false
}

// animVal is one property's value: a number (opacity), a color, or a
// transform (resolved per box size).
type animVal struct {
	f   float32
	c   qui.Color
	ops []transformOp     // nil = none (identity)
	sh  []qui.ShadowStyle // box-shadow layers; nil = none
	// filter is a filter value as text ("" = none), parsed when applied.
	filter string
	// length marks f as a px length (width / height); false for auto or
	// a percentage, which switch discretely.
	length bool
}

// lerpColorPremul interpolates in premultiplied sRGB (css-color-4
// §interpolation-alpha), so fading to transparent does not darken.
func lerpColorPremul(a, b qui.Color, t float64) qui.Color {
	al := lerp32(a.A, b.A, t)
	if al <= 0 {
		return qui.Color{}
	}
	ch := func(x, y float32) float32 { return lerp32(x*a.A, y*b.A, t) / al }
	return qui.Color{R: ch(a.R, b.R), G: ch(a.G, b.G), B: ch(a.B, b.B), A: al}
}

// lerpShadows interpolates shadow lists (css-backgrounds-3
// §box-shadow animation): the shorter list is padded with transparent
// zero shadows; lists whose inset keywords differ switch discretely.
func lerpShadows(a, b []qui.ShadowStyle, t float64) []qui.ShadowStyle {
	n := max(len(a), len(b))
	pad := func(l []qui.ShadowStyle, other []qui.ShadowStyle) []qui.ShadowStyle {
		out := append([]qui.ShadowStyle(nil), l...)
		for i := len(l); i < n; i++ {
			out = append(out, qui.ShadowStyle{Inset: other[i].Inset})
		}
		return out
	}
	a, b = pad(a, b), pad(b, a)
	out := make([]qui.ShadowStyle, n)
	for i := range out {
		x, y := a[i], b[i]
		if x.Inset != y.Inset {
			if t < 0.5 {
				return a
			}
			return b
		}
		out[i] = qui.ShadowStyle{X: lerp32(x.X, y.X, t), Y: lerp32(x.Y, y.Y, t), Blur: max(0, lerp32(x.Blur, y.Blur, t)),
			Spread: lerp32(x.Spread, y.Spread, t), Inset: x.Inset, Color: lerpColorPremul(x.Color, y.Color, t)}
	}
	return out
}

func lerp32(a, b float32, t float64) float32 { return a + (b-a)*float32(t) }

func lerpVal(prop string, a, b animVal, t float64) animVal {
	switch prop {
	case "opacity":
		return animVal{f: lerp32(a.f, b.f, t)}
	case "background-color", "border-color", "color":
		return animVal{c: lerpColorPremul(a.c, b.c, t)}
	case "box-shadow":
		return animVal{sh: lerpShadows(a.sh, b.sh, t)}
	case "transform":
		return animVal{ops: interpTransformOps(a.ops, b.ops, t)}
	case "filter":
		return animVal{filter: lerpFilter(a.filter, b.filter, t)}
	default:
		if !isLengthAnimated(prop) {
			break
		}
		if a.length && b.length {
			return animVal{f: lerp32(a.f, b.f, t), length: true}
		}
		if t < 0.5 {
			return a
		}
	}
	return b
}

// filterFn is one single-argument filter function: its value in the
// function's canonical unit (px for blur, deg for hue-rotate, else a
// number).
type filterFn struct {
	name string
	v    float64
	// sh is drop-shadow()'s offset, blur and color.
	sh *dropShadowVal
}

type dropShadowVal struct {
	x, y, blur float64
	c          qui.Color
}

// filterIdentity is each function's identity value (filter-effects-1
// §interpolation-of-filters, the initial values for interpolation).
var filterIdentity = map[string]float64{"blur": 0, "brightness": 1, "contrast": 1, "grayscale": 0,
	"hue-rotate": 0, "invert": 0, "opacity": 1, "saturate": 1, "sepia": 0}

// parseFilterFns reads a filter list of single-argument functions and
// drop-shadow(); false for url() or anything unparsable (interpolated
// discretely).
func parseFilterFns(v string) ([]filterFn, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return nil, true
	}
	var out []filterFn
	for _, fn := range splitFunctions(v) {
		if fn.name == "drop-shadow" {
			sh, ok := parseDropShadowVal(fn.args)
			if !ok {
				return nil, false
			}
			out = append(out, filterFn{name: fn.name, sh: sh})
			continue
		}
		def, ok := filterIdentity[fn.name]
		if !ok || len(fn.args) > 1 {
			return nil, false
		}
		f := filterFn{name: fn.name, v: def}
		if fn.name == "grayscale" || fn.name == "invert" || fn.name == "sepia" || fn.name == "opacity" ||
			fn.name == "brightness" || fn.name == "contrast" || fn.name == "saturate" {
			f.v = 1 // an omitted amount is 1 (100%)
		}
		if len(fn.args) == 1 {
			a := strings.ToLower(strings.TrimSpace(fn.args[0]))
			switch {
			case fn.name == "blur":
				px, ok := parseLength(a, 16, 0)
				if !ok {
					return nil, false
				}
				f.v = float64(px)
			case fn.name == "hue-rotate":
				f.v = float64(parseAngle(a)) * 180 / math.Pi
			case strings.HasSuffix(a, "%"):
				n, ok := parseFloat(strings.TrimSuffix(a, "%"))
				if !ok {
					return nil, false
				}
				f.v = float64(n) / 100
			default:
				n, ok := parseFloat(a)
				if !ok {
					return nil, false
				}
				f.v = float64(n)
			}
		}
		out = append(out, f)
	}
	return out, true
}

// lerpFilter interpolates two filter values: lists of the same functions
// argument by argument, `none` as the other list's identity functions,
// anything else discretely (flipping at the midpoint).
func lerpFilter(a, b string, t float64) string {
	fa, okA := parseFilterFns(a)
	fb, okB := parseFilterFns(b)
	discrete := func() string {
		if t < 0.5 {
			return a
		}
		return b
	}
	if !okA || !okB {
		return discrete()
	}
	identity := func(l []filterFn) []filterFn {
		out := make([]filterFn, len(l))
		for i, f := range l {
			out[i] = filterFn{name: f.name, v: filterIdentity[f.name]}
			if f.sh != nil {
				out[i].sh = &dropShadowVal{} // 0 lengths, transparent
			}
		}
		return out
	}
	switch {
	case len(fa) == 0 && len(fb) == 0:
		return ""
	case len(fa) == 0:
		fa = identity(fb)
	case len(fb) == 0:
		fb = identity(fa)
	}
	if len(fa) != len(fb) {
		return discrete()
	}
	var parts []string
	for i := range fa {
		if fa[i].name != fb[i].name {
			return discrete()
		}
		if fa[i].sh != nil && fb[i].sh != nil {
			x, y := fa[i].sh, fb[i].sh
			l := func(p, q float64) float64 {
				v, _ := strconv.ParseFloat(strconv.FormatFloat(p+(q-p)*t, 'g', 6, 64), 64)
				return v
			}
			c := lerpColorPremul(x.c, y.c, t)
			parts = append(parts, fmt.Sprintf("drop-shadow(rgba(%d, %d, %d, %g) %gpx %gpx %gpx)",
				int(c.R*255+0.5), int(c.G*255+0.5), int(c.B*255+0.5), math.Round(float64(c.A)*1000)/1000,
				l(x.x, y.x), l(x.y, y.y), math.Max(0, l(x.blur, y.blur))))
			continue
		}
		v := fa[i].v + (fb[i].v-fa[i].v)*t
		v, _ = strconv.ParseFloat(strconv.FormatFloat(v, 'g', 6, 64), 64) // drop float noise
		switch fa[i].name {
		case "blur":
			parts = append(parts, fmt.Sprintf("blur(%gpx)", math.Max(0, v)))
		case "hue-rotate":
			parts = append(parts, fmt.Sprintf("hue-rotate(%gdeg)", v))
		default:
			parts = append(parts, fmt.Sprintf("%s(%g)", fa[i].name, math.Max(0, v)))
		}
	}
	return strings.Join(parts, " ")
}

// interpTransformOps interpolates two transform lists (css-transforms-1
// §interpolation-of-transforms): `none` stands for the identity functions
// of the other list; lists whose functions pair up by type interpolate
// argument by argument (rotate(0) → rotate(360deg) passes 90deg at 25%);
// anything else interpolates the decomposed matrices, resolved per box
// size (the 'L' op).
func interpTransformOps(a, b []transformOp, t float64) []transformOp {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	if len(a) == 0 {
		a = identityOps(b)
	}
	if len(b) == 0 {
		b = identityOps(a)
	}
	if len(a) == len(b) {
		out := make([]transformOp, len(a))
		for i := range a {
			x, y := a[i], b[i]
			if x.kind != y.kind || x.kind == 'm' || x.kind == 'L' || x.kind == 'M' ||
				x.kind == 'R' && (x.a != y.a || x.b != y.b || x.c != y.c) {
				out = nil
				break
			}
			out[i] = transformOp{kind: x.kind, a: lerp32(x.a, y.a, t), b: lerp32(x.b, y.b, t),
				c: lerp32(x.c, y.c, t), d: lerp32(x.d, y.d, t),
				aPct: lerp32(x.aPct, y.aPct, t), bPct: lerp32(x.bPct, y.bPct, t)}
		}
		if out != nil {
			return out
		}
	}
	return []transformOp{{kind: 'L', lerpA: a, lerpB: b, lerpT: float32(t)}}
}

// identityOps is the identity transform with the shape of ops.
func identityOps(ops []transformOp) []transformOp {
	out := make([]transformOp, len(ops))
	for i, op := range ops {
		switch op.kind {
		case 's':
			out[i] = transformOp{kind: 's', a: 1, b: 1}
		case 'z':
			out[i] = transformOp{kind: 'z', a: 1}
		case 'R':
			out[i] = transformOp{kind: 'R', a: op.a, b: op.b, c: op.c} // angle 0 about the same axis
		case 'm', 'L', 'M':
			out[i] = transformOp{kind: 'm', m: qui.IdentityMatrix()}
		default:
			out[i] = transformOp{kind: op.kind}
		}
	}
	return out
}

// valueOf reads prop from a computed style.
func valueOf(prop string, cs *ComputedStyle) animVal {
	switch prop {
	case "opacity":
		if cs.HasOpacity {
			return animVal{f: cs.Opacity}
		}
		return animVal{f: 1}
	case "background-color":
		return animVal{c: cs.Background}
	case "border-color":
		return animVal{c: cs.BorderColor}
	case "color":
		if cs.colorAnimated {
			return animVal{c: cs.colorCascaded}
		}
		return animVal{c: cs.Color}
	case "box-shadow":
		if cs.HasShadow {
			return animVal{sh: append([]qui.ShadowStyle{cs.Shadow}, cs.ExtraShadows...)}
		}
	case "transform":
		if cs.Transform != nil {
			return animVal{ops: cs.Transform.ops}
		}
	case "width":
		if cs.HasWidth && cs.WidthPct == 0 {
			return animVal{f: cs.Width, length: true}
		}
	case "height":
		if cs.HasHeight && cs.HeightPct == 0 {
			return animVal{f: cs.Height, length: true}
		}
	case "margin-top", "margin-right", "margin-bottom", "margin-left":
		if raw, _ := specifiedValue(cs, prop); !cs.MarginPct && !strings.Contains(strings.ToLower(raw), "auto") {
			return animVal{f: insetSide(cs.Margin, prop), length: true}
		}
	case "top", "right", "bottom", "left":
		i := slices.Index(insetProps[:], prop)
		has := [4]bool{cs.HasTop, cs.HasRight, cs.HasBottom, cs.HasLeft}[i]
		if has && cs.InsetPct[i] == 0 {
			return animVal{f: [4]float32{cs.Top, cs.Right, cs.Bottom, cs.Left}[i], length: true}
		}
	case "filter":
		if cs.Filter != nil {
			return animVal{filter: absolutizeLengths(strings.TrimSpace(cs.raw["filter"]), unitsEm, &unitContext{em: cs.FontSize})}
		}
	}
	return animVal{}
}

// valueFromDecl parses a keyframe declaration; ok=false when absent.
func valueFromDecl(prop string, decls map[string]string, fs float32) (animVal, bool) {
	v, ok := decls[prop]
	if !ok {
		return animVal{}, false
	}
	switch prop {
	case "opacity":
		if o, ok := parseOpacity(v); ok {
			return animVal{f: o}, true
		}
	case "background-color", "border-color", "color":
		if c, ok := parseColor(v); ok {
			return animVal{c: c}, true
		}
	case "box-shadow":
		if strings.EqualFold(strings.TrimSpace(v), "none") {
			return animVal{}, true
		}
		if sh := parseBoxShadowsColor(v, fs, qui.Color{A: 1}); len(sh) > 0 {
			return animVal{sh: sh}, true
		}
	case "transform":
		if t, ok := parseTransform(v, fs); ok {
			return animVal{ops: t.ops}, true
		}
		return animVal{}, true // none
	case "width", "height", "margin-top", "margin-right", "margin-bottom", "margin-left", "top", "right", "bottom", "left":
		if px, ok := parseLength(v, fs, 0); ok && !strings.Contains(v, "%") {
			return animVal{f: px, length: true}, true
		}
		return animVal{}, true // auto, a percentage: discrete
	case "filter":
		if strings.EqualFold(strings.TrimSpace(v), "none") {
			return animVal{}, true
		}
		if _, ok := parseFilter(v, fs); ok {
			return animVal{filter: absolutizeLengths(strings.TrimSpace(v), unitsEm, &unitContext{em: fs})}, true
		}
	}
	return animVal{}, false
}

// transitionKey is prop's computed value as a comparison key: typed for
// the animated properties and the inherited ones (whose serialization
// would read the current parent), else the serialized computed value.
func (e *El) transitionKey(cs *ComputedStyle, prop string) string {
	if cs == nil {
		return ""
	}
	switch {
	case isAnimated(prop):
		return fmt.Sprintf("%v", valueOf(prop, cs))
	case prop == "color":
		return fmt.Sprintf("%v", cs.Color)
	case prop == "visibility":
		return fmt.Sprint(cs.Hidden)
	}
	if _, own := cs.raw[prop]; !own {
		return ""
	}
	return e.ComputedValue(cs, prop)
}

// rawValue is a property's specified value for change detection.
func rawValue(cs *ComputedStyle, prop string) string {
	if cs == nil {
		return ""
	}
	return strings.TrimSpace(cs.raw[prop])
}

// --- runtime state ---

type runTransition struct {
	prop        string
	from, to    animVal
	start       time.Time
	spec        transitionSpec
	startedSent bool
	// reversingStart is the start value as seen by reversing (the
	// original start of a chain of reversed transitions) and shorten the
	// reversing shortening factor (css-transitions-1 §3, step 4).
	reversingStart animVal
	shorten        float64
	// key is the end value's comparison key.
	key string
}

// progress is the transition's output progress (eased) at now.
func (tr *runTransition) progress(now time.Time) float64 {
	el := now.Sub(tr.start) - tr.spec.delay
	if el <= 0 {
		return 0
	}
	t := 1.0
	if tr.spec.dur > 0 {
		t = math.Min(1, float64(el)/float64(tr.spec.dur))
	}
	return tr.spec.ease(t)
}

type runAnimation struct {
	spec      animSpec
	frames    []keyframe
	start     time.Time
	pausedAt  time.Time // when animation-play-state became paused (spec.paused)
	iterSent  int
	startSent bool
	ended     bool
	// compiled holds the keyframes' parsed values (compileFrames).
	compiled *compiledFrames
}

// compiledFrames is a keyframe list parsed once for sampling, the way
// Blink keeps a KeyframeEffect's PropertySpecificKeyframes with parsed
// interpolable values instead of re-reading declaration text every frame:
// the properties the frames set, each frame's value per property, and
// each frame's own timing function. Valid for one frames slice and font
// size; UI thread only.
type compiledFrames struct {
	first *keyframe
	n     int
	fs    float32
	vars  *propTable // the element's custom properties var() resolved against
	props []string
	vals  [][]animVal // [frame][prop]
	has   [][]bool    // [frame][prop]: the frame declares prop
	eases []easing    // [frame]: animation-timing-function inside it, or nil
}

// compileFrames returns a's compiled keyframes, rebuilding them when the
// frames (a keyframes rule change) or the font size changed.
func (a *runAnimation) compileFrames(fs float32, cs *ComputedStyle) *compiledFrames {
	fr := a.frames
	var vars *propTable
	if cs != nil {
		vars = cs.customProps
	}
	if c := a.compiled; c != nil && c.fs == fs && c.vars == vars && c.n == len(fr) && (len(fr) == 0 || c.first == &fr[0]) {
		return c
	}
	c := &compiledFrames{n: len(fr), fs: fs, vars: vars}
	if len(fr) > 0 {
		c.first = &fr[0]
	}
	for _, prop := range animatedProps {
		for i := range fr {
			if _, ok := fr[i].decls[prop]; ok {
				c.props = append(c.props, prop)
				break
			}
		}
	}
	c.vals = make([][]animVal, len(fr))
	c.has = make([][]bool, len(fr))
	c.eases = make([]easing, len(fr))
	for i := range fr {
		c.vals[i] = make([]animVal, len(c.props))
		c.has[i] = make([]bool, len(c.props))
		decls := fr[i].decls
		for _, v := range decls {
			if strings.Contains(v, "var(") {
				// Keyframe values take the animated element's custom
				// properties (css-animations-1 §3: computed per element):
				// Apple's ribbon fades its color between var()s.
				decls = resolveMapVars(decls, vars)
				break
			}
		}
		for j, prop := range c.props {
			if _, ok := decls[prop]; ok {
				c.vals[i][j], _ = valueFromDecl(prop, decls, fs)
				c.has[i][j] = true
			}
		}
		if v, ok := fr[i].decls["animation-timing-function"]; ok {
			c.eases[i] = parseEasing(v)
		}
	}
	a.compiled = c
	return c
}

// sample interpolates the compiled frames at progress p, like
// valueAt for every property the frames set.
// sampleInto writes the values of the animation's properties at progress
// p into out (over what an earlier animation put there).
func (c *compiledFrames) sampleInto(out map[string]animVal, frames []keyframe, p float64, sp animSpec, cs *ComputedStyle) {
	for j, prop := range c.props {
		lo, hi := -1, -1
		for i := range frames {
			if !c.has[i][j] {
				continue
			}
			if float64(frames[i].offset) <= p {
				lo = i
			}
			if float64(frames[i].offset) >= p && hi < 0 {
				hi = i
			}
		}
		if lo < 0 && hi < 0 {
			continue
		}
		var loV, hiV animVal
		loOff, hiOff := float32(0), float32(1)
		if lo < 0 || hi < 0 {
			base := valueOf(prop, cs)
			loV, hiV = base, base
		}
		if lo >= 0 {
			loV, loOff = c.vals[lo][j], frames[lo].offset
		}
		if hi >= 0 {
			hiV, hiOff = c.vals[hi][j], frames[hi].offset
		}
		t := 1.0
		if hiOff > loOff {
			t = (p - float64(loOff)) / float64(hiOff-loOff)
		}
		ease := sp.ease
		if lo >= 0 && c.eases[lo] != nil {
			ease = c.eases[lo]
		}
		out[prop] = lerpVal(prop, loV, hiV, ease(t))
	}
}

// setSpec takes a restyled spec for a running animation. A play-state
// change keeps the animation where it is: pausing freezes its elapsed
// time, resuming continues from there (CSS Animations 1 §3.2).
func (a *runAnimation) setSpec(sp animSpec, now time.Time) {
	switch {
	case sp.paused && !a.spec.paused:
		a.pausedAt = now
	case !sp.paused && a.spec.paused:
		a.start = a.start.Add(now.Sub(a.pausedAt))
	}
	a.spec = sp
}

type elAnimations struct {
	trans      map[string]*runTransition
	anims      []*runAnimation
	registered bool
	cur        map[string]animVal // what is on screen for animated props
	// over is the tick's merged animated values, kept between ticks so a
	// running animation samples without allocating (tickAnimations).
	over    map[string]animVal
	changed bool // the last tick changed cur (Tick damages only then)
	// sized marks width / height the animations have written a length
	// to (and must put back when they let go).
	sized     map[string]bool
	quiet     bool      // sampling without events or state changes
	layer     bool      // marked as an animated layer (widgets)
	lastDirty qui.Rect  // the animator's last damage, window space
	lastTick  time.Time // the frame time of the last tick
	sameFrame bool      // this tick is at the last tick's frame time
	// The animation whose compositor curve the box has (syncCompositorCurve),
	// and what the curve captured.
	curveOf    *runAnimation
	curveStart time.Time
	curveSpec  animSpec
	curveCS    *ComputedStyle
}

// layerMinDuration: an animation shorter than this is not worth a layer
// (joining and leaving one re-renders the content cache).
const layerMinDuration = 2 * time.Second

// isLayerAnimation reports a long-running, playing animation that moves
// the element's transform: the element is drawn as an animated layer.
func isLayerAnimation(a *runAnimation) bool {
	if a.ended || a.spec.paused {
		return false
	}
	if !math.IsInf(a.spec.iterations, 1) && float64(a.spec.dur)*a.spec.iterations < float64(layerMinDuration) {
		return false
	}
	for _, f := range a.frames {
		if _, ok := f.decls["transform"]; ok {
			return true
		}
	}
	return false
}

// setLayer marks or unmarks the element as an animated layer.
func (e *El) setLayer(on bool) {
	if e.anim == nil || e.anim.layer == on {
		return
	}
	e.anim.layer = on
	e.Box.SetAnimatedLayer(on)
}

func (st *elAnimations) animsOrNil() []*runAnimation {
	if st == nil {
		return nil
	}
	return st.anims
}

// AnimationEventHandler receives the element's animation and transition
// lifecycle events: typ is "transitionend", "animationstart", …; name is
// the property (transitions) or the animation name; elapsed is the
// event's elapsedTime in seconds.
type AnimationEventHandler func(el *El, typ, name string, elapsed float64)

// SetAnimationEventHandler installs the engine's animation event hook.
func (eng *StyleEngine) SetAnimationEventHandler(fn AnimationEventHandler) {
	eng.animEvents = fn
}

func (e *El) animEvent(typ, name string, elapsed float64) {
	if e.engine != nil && e.engine.animEvents != nil {
		e.engine.animEvents(e, typ, name, elapsed)
	}
}

// keyframesFor finds an @keyframes rule by name.
func (e *El) keyframesFor(name string) []keyframe {
	if e.engine == nil || e.engine.sheet == nil {
		return nil
	}
	return e.engine.sheet.Keyframes[name]
}

// updateAnimations runs after a restyle: it starts transitions for changed
// properties and starts / stops animations whose names changed.
func (e *El) updateAnimations(prev, cs *ComputedStyle) {
	if cs == nil || e.displayNone {
		e.cancelAnimations()
		return
	}
	// Under a display: none ancestor the element generates no box, and
	// nothing animates on it (css-animations-1 §3: "Setting the display
	// property to none will terminate any running animation applied to the
	// element and its descendants"; Blink: Element::DetachLayoutTree cancels
	// the CSS animations of every element of the detached subtree). They
	// start over when the subtree is rendered again
	// (restartSubtreeAnimations).
	if (e.anim != nil || cs.raw["animation"] != "" || cs.raw["transition"] != "") && e.DisplayNone() {
		e.cancelAnimations()
		return
	}
	now := time.Now()
	started := false
	st := e.anim
	// Transitions: a property whose specified value changed.
	if prev != nil && !prev.displayNoneFlag() {
		specs := cs.transitions()
		if len(specs) > 0 {
			for _, prop := range transitionProps {
				// Compare computed values (css-transitions-1 §3): an
				// inherited or var() change starts a transition, a
				// respelling of the same value does not.
				before, after := e.transitionKey(prev, prop), e.transitionKey(cs, prop)
				var old *runTransition
				if st != nil {
					old = st.trans[prop]
				}
				if old != nil && old.key == after {
					continue // already heading there
				}
				if old == nil && before == after {
					continue
				}
				spec, ok := transitionFor(specs, prop)
				if !ok {
					continue
				}
				if st == nil {
					st = &elAnimations{trans: map[string]*runTransition{}, cur: map[string]animVal{}}
					e.anim = st
				}
				from := valueOf(prop, prev)
				if c, ok := st.cur[prop]; ok {
					from = c
				}
				to := valueOf(prop, cs)
				tr := &runTransition{prop: prop, from: from, to: to, start: now, spec: spec, reversingStart: from, shorten: 1, key: after}
				if old != nil {
					e.animEvent("transitioncancel", prop, 0)
					// Reversing back toward where the running transition
					// started: shorten it by how far that one got.
					if isAnimated(prop) && reflect.DeepEqual(to, old.reversingStart) {
						f := old.progress(now)*old.shorten + (1 - old.shorten)
						f = math.Max(0, math.Min(1, f))
						tr.reversingStart, tr.shorten = old.to, f
						tr.spec.dur = time.Duration(float64(spec.dur) * f)
						if spec.delay < 0 {
							tr.spec.delay = time.Duration(float64(spec.delay) * f)
						}
					}
				}
				st.trans[prop] = tr
				started = true
				e.animEvent("transitionrun", prop, 0)
			}
		}
	}
	// A running transition whose property transition-property no longer
	// covers is cancelled (css-transitions-1 §3): the new value applies
	// at once.
	if st != nil && len(st.trans) > 0 {
		specs := cs.transitions()
		for prop := range st.trans {
			if _, ok := transitionFor(specs, prop); !ok {
				delete(st.trans, prop)
				e.animEvent("transitioncancel", prop, 0)
				if isAnimated(prop) {
					e.applyAnimated(map[string]animVal{})
				}
			}
		}
	}
	// Animations: compare the name lists.
	specs := cs.animations()
	var names []string
	for _, a := range specs {
		names = append(names, a.name)
	}
	var have []string
	if st != nil {
		for _, a := range st.anims {
			have = append(have, a.spec.name)
		}
	}
	if strings.Join(names, ",") == strings.Join(have, ",") {
		// Same animations: a longhand such as animation-play-state may
		// still have changed.
		for i, a := range st.animsOrNil() {
			a.setSpec(specs[i], now)
		}
	} else {
		if st == nil {
			st = &elAnimations{trans: map[string]*runTransition{}, cur: map[string]animVal{}}
			e.anim = st
		}
		old := map[string]*runAnimation{}
		for _, a := range st.anims {
			old[a.spec.name] = a
		}
		st.anims = nil
		for _, sp := range specs {
			if a := old[sp.name]; a != nil {
				a.setSpec(sp, now)
				st.anims = append(st.anims, a)
				started = true
				delete(old, sp.name)
				continue
			}
			frames := e.keyframesFor(sp.name)
			if len(frames) == 0 {
				continue
			}
			st.anims = append(st.anims, &runAnimation{spec: sp, frames: frames, start: now, pausedAt: now})
			started = true
		}
		for name := range old {
			e.animEvent("animationcancel", name, 0)
		}
	}
	if st != nil && (len(st.trans) > 0 || len(st.anims) > 0) {
		e.ensureAnimator()
		// Put the first frame's values on now, quietly: the lifecycle
		// events wait for the first animation frame, as in a browser,
		// so a script that adds its listener right after sees them.
		st.quiet = true
		// A restyle of a running animation samples it at the frame's time,
		// as the document timeline does, not the wall clock: values that
		// enter the cascade (color) must not run ahead of the frame that
		// restyled them.
		at := now
		if !started && !st.lastTick.IsZero() {
			at = st.lastTick
		}
		e.tickAnimations(at)
		st.quiet = false
	}
}

func (cs *ComputedStyle) displayNoneFlag() bool { return cs.Display == "none" }

// restartSubtreeAnimations starts the animations of e's descendants again
// after e came back from display: none: they were cancelled while the
// subtree generated no boxes (updateAnimations), and their own styles did
// not change, so no restyle of theirs would start them.
func (e *El) restartSubtreeAnimations() {
	for _, k := range e.elementKids {
		d, ok := k.(*El)
		if !ok || d.displayNone {
			continue
		}
		if cs := d.lastCS; cs != nil && d.anim == nil && cs.raw["animation"] != "" {
			d.updateAnimations(cs, cs)
		}
		d.restartSubtreeAnimations()
	}
}

func (e *El) cancelAnimations() {
	st := e.anim
	if st == nil {
		return
	}
	for prop := range st.trans {
		e.animEvent("transitioncancel", prop, 0)
	}
	for _, a := range st.anims {
		if !a.ended {
			e.animEvent("animationcancel", a.spec.name, 0)
		}
	}
	e.setLayer(false)
	e.anim = nil
}

// elAnimator ticks one element's animations on its window.
type elAnimator struct {
	e *El
	// inLayer: this tick's change was inside an active animated layer's
	// subtree and was handed to that layer (see Tick).
	inLayer bool
}

// Perpetual implements qui.PerpetualAnimator: every animation running on
// the element repeats forever (or is paused) and no transition is in
// flight — nothing here will finish by itself.
func (a *elAnimator) Perpetual() bool {
	an := a.e.anim
	if an == nil || len(an.trans) > 0 || len(an.anims) == 0 {
		return false
	}
	for _, r := range an.anims {
		if !r.ended && !r.spec.paused && !math.IsInf(r.spec.iterations, 1) {
			return false
		}
	}
	return true
}

func (a *elAnimator) Tick(now time.Time) (qui.Rect, bool) {
	e := a.e
	if e.anim == nil {
		return qui.Rect{}, true
	}
	if e.DisplayNone() {
		// An ancestor went display: none since the animation started (a
		// player hiding its buffering spinner): see updateAnimations.
		// YouTube's hidden spinner otherwise damaged the page — and with it
		// the blurred backdrop it sits on — every frame of playback.
		e.cancelAnimations()
		return qui.Rect{}, true
	}
	done := e.tickAnimations(now)
	if done {
		e.anim.registered = false
	}
	if !e.anim.changed {
		return qui.Rect{}, done // nothing drawn differs this tick
	}
	// The window wants the dirty rect in window space: inside a scrolled
	// view the element's own bounds are content coordinates, and repainting
	// there leaves the animated element stale on screen. The old place is
	// damaged too: a moving transform leaves it.
	r := qui.DamageBoundsInWindow(e)
	if e.anim.layer && e.Box.GPULayerFollows() {
		// The GPU draw follows the box (applyAnimated asked for it).
		e.anim.lastDirty = r
		return qui.Rect{}, done
	}
	dirty := r.Union(e.anim.lastDirty)
	e.anim.lastDirty = r
	// Inside an animated layer (an antd spinner's dots fading inside the
	// rotating dot box): the change is the layer's own raster
	// invalidation, as in Chromium, where it never touches the content
	// layer under it. The layer redraws the changed child; the content
	// cache only recomposites.
	a.inLayer = false
	if owner := e.layerOwner(); owner != nil {
		a.inLayer = owner.Box.InvalidateLayerDescendant(e)
	}
	return dirty, done
}

// layerOwner is the nearest ancestor drawn as an active animated layer.
func (e *El) layerOwner() *El {
	for p := e.Parent(); p != nil; p = p.Parent() {
		if pe, ok := p.(*El); ok && pe.anim != nil && pe.anim.layer && pe.Box.CompositeLayerActive() {
			return pe
		}
	}
	return nil
}

// CompositeOnlyDamage: drawn as an animated layer over a content cache,
// the element's movement is a recomposition (qui.CompositeAnimator).
func (a *elAnimator) CompositeOnlyDamage() bool {
	return a.inLayer || a.e.anim != nil && a.e.anim.layer && a.e.Box.CompositeLayerActive()
}

func (a *elAnimator) Stop() {}

// AnimatedWidget is the element (qui.WidgetAnimator).
func (a *elAnimator) AnimatedWidget() qui.Widget { return a.e }

func (e *El) ensureAnimator() {
	if e.anim == nil || e.anim.registered {
		return
	}
	win := e.Window()
	// An inline element folded into an ancestor's run (a <span> of
	// highlighted code) is no widget in the tree; its transitions tick in
	// the window of the element whose run shows it. Without that, GitHub's
	// `.pl-k { transition: color .08s }` froze at its start color.
	for p := e.elParent; win == nil && p != nil; p = p.elParent {
		win = p.Window()
	}
	if win == nil {
		return
	}
	e.anim.registered = true
	win.RegisterAnimator(&elAnimator{e: e})
}

// tickAnimations advances everything to now and applies the values;
// done reports nothing is left running.
func (e *El) tickAnimations(now time.Time) bool {
	st := e.anim
	cs := e.lastCS
	if st == nil || cs == nil {
		return true
	}
	st.sameFrame = now.Equal(st.lastTick)
	st.lastTick = now
	fs := cs.FontSize
	if st.over == nil {
		st.over = map[string]animVal{}
	}
	over := st.over
	clear(over)
	// Animations first; transitions override them.
	running := false
	for _, a := range st.anims {
		if a.ended && a.spec.fill != "forwards" && a.spec.fill != "both" {
			continue
		}
		active, ended := e.sampleAnimation(a, now, fs, over)
		// A paused animation holds its sampled values and needs no frames
		// until animation-play-state resumes it (updateAnimations then
		// registers the animator again), as in a browser.
		if (active || (!a.ended && !ended)) && !a.spec.paused {
			running = true
		}
	}
	type endedTransition struct {
		prop    string
		elapsed float64
	}
	var ended []endedTransition
	for prop, tr := range st.trans {
		el := now.Sub(tr.start) - tr.spec.delay
		if el < 0 {
			running = true
			continue
		}
		if !tr.startedSent && !st.quiet {
			tr.startedSent = true
			e.animEvent("transitionstart", prop, 0)
		}
		t := 1.0
		if tr.spec.dur > 0 {
			t = math.Min(1, float64(el)/float64(tr.spec.dur))
		}
		if isAnimated(prop) {
			over[prop] = lerpVal(prop, tr.from, tr.to, tr.spec.ease(t))
		}
		if t >= 1 && !st.quiet {
			delete(st.trans, prop)
			delete(st.cur, prop)
			ended = append(ended, endedTransition{prop, tr.spec.dur.Seconds()})
			if isAnimated(prop) {
				over[prop] = tr.to
			}
			continue
		}
		running = true
	}
	e.applyAnimated(over)
	// transitionend goes out once the final values are on the box, so a
	// listener reading the property sees the end value.
	for _, x := range ended {
		e.animEvent("transitionend", x.prop, x.elapsed)
	}
	layer := false
	for _, a := range st.anims {
		layer = layer || isLayerAnimation(a)
	}
	e.setLayer(layer && running)
	e.syncCompositorCurve(layer && running)
	return !running
}

// sampleAnimation writes an animation's property values at now into out,
// firing its start / iteration / end events.
func (e *El) sampleAnimation(a *runAnimation, now time.Time, fs float32, out map[string]animVal) (active, ended bool) {
	sp := a.spec
	el := now.Sub(a.start) - sp.delay
	if sp.paused {
		el = a.pausedAt.Sub(a.start) - sp.delay
	}
	if el < 0 {
		if sp.fill == "backwards" || sp.fill == "both" {
			a.compileFrames(fs, e.lastCS).sampleInto(out, a.frames, 0, sp, e.lastCS)
		}
		return false, false
	}
	quiet := e.anim != nil && e.anim.quiet
	if !a.startSent && !quiet {
		a.startSent = true
		e.animEvent("animationstart", sp.name, 0)
	}
	dur := sp.dur
	total := math.Inf(1)
	if !math.IsInf(sp.iterations, 1) {
		total = float64(dur) * sp.iterations
	}
	if dur <= 0 || float64(el) >= total {
		if !a.ended && !quiet {
			a.ended = true
			e.animEvent("animationend", sp.name, total/float64(time.Second))
		}
		if sp.fill == "forwards" || sp.fill == "both" {
			iter := math.Max(sp.iterations, 1)
			a.compileFrames(fs, e.lastCS).sampleInto(out, a.frames, progressAt(1, iter-1, sp.direction), sp, e.lastCS)
		}
		return false, true
	}
	iterF := float64(el) / float64(dur)
	iter := math.Floor(iterF)
	if int(iter) > a.iterSent && !quiet {
		a.iterSent = int(iter)
		e.animEvent("animationiteration", sp.name, iter*dur.Seconds())
	}
	p := progressAt(iterF-iter, iter, sp.direction)
	a.compileFrames(fs, e.lastCS).sampleInto(out, a.frames, p, sp, e.lastCS)
	return true, false
}

// progressAt maps an iteration's local progress through the direction.
func progressAt(p, iter float64, dir string) float64 {
	odd := int(iter)%2 == 1
	switch dir {
	case "reverse":
		return 1 - p
	case "alternate":
		if odd {
			return 1 - p
		}
	case "alternate-reverse":
		if !odd {
			return 1 - p
		}
	}
	return p
}

// valueAt interpolates the compiled frames' prop at progress p; base (the
// computed value) stands in for a missing 0% / 100%. Pure — it reads only
// the compiled values, which are never changed once built — so the
// compositor curve (compositorCurve) calls it off the UI thread.
func (c *compiledFrames) valueAt(prop string, frames []keyframe, p float64, sp animSpec, base animVal) (animVal, bool) {
	j := slices.Index(c.props, prop)
	if j < 0 || len(frames) != c.n {
		return animVal{}, false
	}
	lo, hi := -1, -1
	for i := range frames {
		if !c.has[i][j] {
			continue
		}
		if float64(frames[i].offset) <= p {
			lo = i
		}
		if float64(frames[i].offset) >= p && hi < 0 {
			hi = i
		}
	}
	if lo < 0 && hi < 0 {
		return animVal{}, false
	}
	loV, loOff := base, float32(0)
	if lo >= 0 {
		loV, loOff = c.vals[lo][j], frames[lo].offset
	}
	hiV, hiOff := base, float32(1)
	if hi >= 0 {
		hiV, hiOff = c.vals[hi][j], frames[hi].offset
	}
	t := 1.0
	if hiOff > loOff {
		t = (p - float64(loOff)) / float64(hiOff-loOff)
	}
	// css-animations-1 §3: an animation-timing-function inside a keyframe
	// eases the interval from that keyframe to the next one, in place of
	// the element's.
	ease := sp.ease
	if lo >= 0 && c.eases[lo] != nil {
		ease = c.eases[lo]
	}
	return lerpVal(prop, loV, hiV, ease(t)), true
}

// compositorCurve captures a playing transform animation as a pure
// function of time (widgets.Box.SetCompositorCurve): the keyframes,
// timing and the base transform as they are now. It answers only while
// the animation is in its active phase; outside it the UI thread decides.
func (e *El) compositorCurve(a *runAnimation) (func(time.Time) (*widgets.BoxTransform, bool), widgets.CurveTiming) {
	cs := e.lastCS
	if cs == nil || a.spec.dur <= 0 || a.spec.paused {
		return nil, widgets.CurveTiming{}
	}
	sp, frames, start := a.spec, a.frames, a.start
	fs := cs.FontSize
	base := valueOf("transform", cs)
	// The keyframes as the element computes them — var() resolved against
	// its custom properties — as Blink snapshots a composited animation's
	// keyframes against the element's style
	// (KeyframeEffectModelBase::SnapshotCompositableProperties). Read raw,
	// Bilibili's translateX(var(--translateX)) came out with the wrong
	// sign and every comment slid off to the right on the GPU.
	cf := a.compileFrames(fs, cs)
	var ox, oy, oxPx, oyPx float32
	hasOrigin := false
	if t := cs.Transform; t != nil {
		ox, oy, oxPx, oyPx, hasOrigin = t.ox, t.oy, t.oxPx, t.oyPx, t.hasOrigin
	}
	total := math.Inf(1)
	// The curve repeats every iteration — every two, when the direction
	// alternates.
	tm := widgets.CurveTiming{Start: start.Add(sp.delay), Period: sp.dur}
	if sp.direction == "alternate" || sp.direction == "alternate-reverse" {
		tm.Period = 2 * sp.dur
	}
	if !math.IsInf(sp.iterations, 1) {
		total = float64(sp.dur) * sp.iterations
		tm.Total = time.Duration(total)
	}
	return func(now time.Time) (*widgets.BoxTransform, bool) {
		el := now.Sub(start) - sp.delay
		if el < 0 || float64(el) >= total {
			return nil, false
		}
		iterF := float64(el) / float64(sp.dur)
		iter := math.Floor(iterF)
		v, ok := cf.valueAt("transform", frames, progressAt(iterF-iter, iter, sp.direction), sp, base)
		if !ok {
			return nil, false
		}
		if len(v.ops) == 0 {
			return nil, true
		}
		ops := v.ops
		return &widgets.BoxTransform{SX: 1, SY: 1, OX: ox, OY: oy, OXPx: oxPx, OYPx: oyPx, HasOrigin: hasOrigin,
			Resolve: func(w, h float32) qui.Matrix { return resolveTransformOps(ops, w, h) }}, true
	}, tm
}

// sameTiming compares two specs but for the easing function (its source
// text stands for it).
func sameTiming(a, b animSpec) bool {
	a.ease, b.ease = nil, nil
	return a.name == b.name && a.dur == b.dur && a.delay == b.delay && a.easeSrc == b.easeSrc &&
		a.iterations == b.iterations && a.direction == b.direction && a.fill == b.fill && a.paused == b.paused
}

// syncCompositorCurve gives the box the curve of its layer animation when
// one alone moves it: a single playing transform animation, no transform
// transition over it.
func (e *El) syncCompositorCurve(layer bool) {
	st := e.anim
	var pick *runAnimation
	if layer && st != nil && st.trans["transform"] == nil {
		for _, a := range st.anims {
			if a.ended || a.spec.paused {
				continue
			}
			has := false
			for _, f := range a.frames {
				if _, ok := f.decls["transform"]; ok {
					has = true
					break
				}
			}
			if !has {
				continue
			}
			if pick != nil {
				pick = nil // two animations compose: leave it to the UI thread
				break
			}
			pick = a
		}
	}
	if st == nil {
		return
	}
	if pick == st.curveOf && pick != nil && pick.start.Equal(st.curveStart) && sameTiming(pick.spec, st.curveSpec) && e.lastCS == st.curveCS {
		return
	}
	if pick == nil {
		if st != nil && st.curveOf != nil {
			st.curveOf = nil
			e.Box.SetCompositorCurve(nil, widgets.CurveTiming{})
			e.syncStaticLayer() // will-change: transform keeps it a layer
		}
		return
	}
	if e.staticLayer {
		e.staticLayer = false
		e.Box.SetStaticLayer(false)
	}
	st.curveOf, st.curveStart, st.curveSpec, st.curveCS = pick, pick.start, pick.spec, e.lastCS
	e.Box.SetCompositorCurve(e.compositorCurve(pick))
}

// syncStaticLayer makes the box a static layer when its style says
// will-change: transform and no layer animation moves it (Blink's
// kWillChangeTransform compositing reason, CompositingReasonFinder::
// CompositingReasonsForWillChange): the box gets a curve that always
// gives its computed transform, so inside a fixed / sticky box it is
// composited as a layer that stands still (widgets.Box.SetStaticLayer).
func (e *El) syncStaticLayer() {
	cs := e.lastCS
	want := cs != nil && cs.Display != "none" && willChangeTransform(cs.raw["will-change"])
	if st := e.anim; st != nil && st.curveOf != nil {
		want = false // the animation's curve moves it
	}
	if !want {
		if e.staticLayer {
			e.staticLayer = false
			e.Box.SetStaticLayer(false)
			if st := e.anim; st == nil || st.curveOf == nil {
				e.Box.SetCompositorCurve(nil, widgets.CurveTiming{})
			}
		}
		return
	}
	bt := boxTransformOf(cs)
	e.staticLayer = true
	e.Box.SetStaticLayer(true)
	e.Box.SetCompositorCurve(func(time.Time) (*widgets.BoxTransform, bool) { return bt, true },
		widgets.CurveTiming{Start: time.Now(), Period: time.Hour})
}

// willChangeTransform reports whether a will-change value lists transform
// (css-will-change-1 §2: a comma-separated list of <custom-ident>s).
func willChangeTransform(v string) bool {
	for _, part := range strings.Split(v, ",") {
		if strings.EqualFold(strings.TrimSpace(part), "transform") {
			return true
		}
	}
	return false
}

// applyAnimated puts the animated values on the box (and restores the
// computed ones for properties no longer animated).
func (e *El) applyAnimated(over map[string]animVal) {
	st := e.anim
	cs := e.lastCS
	if st == nil || cs == nil {
		return
	}
	changed := false
	insetsTouched := false
	for _, prop := range animatedProps {
		v, animated := over[prop]
		old, was := st.cur[prop]
		if !animated && !was {
			continue
		}
		if !animated {
			v = valueOf(prop, cs)
			delete(st.cur, prop)
			changed = true
		} else {
			if !was || !reflect.DeepEqual(old, v) {
				changed = true
			}
			st.cur[prop] = v
		}
		switch prop {
		case "opacity":
			o := v.f
			if o <= 0 {
				o = 0.0001 // Style.Opacity 0 means unspecified
			}
			if o >= 1 {
				o = 0
			}
			e.Style().Opacity = o
		case "background-color":
			if e.Box.BackgroundShader == nil {
				e.Style().Background = v.c
			}
		case "color":
			// Text color is inherited: the animated value enters the
			// cascade (animatedColor, from computeNode) and the subtree is
			// restyled, so descendants' text follows — Apple's ribbon
			// animates the color of a <div> whose text is in a <span>.
			// Judge by the color in the applied style, not st.cur: the
			// restyle samples the animation again (updateAnimations) and
			// may have written cur already.
			if e.engine != nil && (cs.colorAnimated != animated || animated && cs.Color != v.c) {
				e.engine.markDirty(e)
			}
		case "border-color":
			st := e.Style()
			st.Border = v.c
			if cs.HasSideBorders {
				st.BorderColors = qui.SideColors{Top: v.c, Right: v.c, Bottom: v.c, Left: v.c}
			}
		case "box-shadow":
			st := e.Style()
			st.Shadow, st.ExtraShadows = qui.ShadowStyle{}, nil
			if len(v.sh) > 0 {
				st.Shadow, st.ExtraShadows = v.sh[0], v.sh[1:]
			}
		case "width", "height":
			// A px length interpolates. Anything else (auto, a percentage,
			// revert) leaves the box as its style sized it; a length the
			// animation wrote is put back when it lets go.
			extraH, extraV := cs.boxSizingExtra()
			box := e.Style()
			if v.length && animated {
				if st.sized == nil {
					st.sized = map[string]bool{}
				}
				st.sized[prop] = true
				if prop == "width" {
					box.Width, box.WidthSet, box.WidthPct = v.f+extraH, true, 0
				} else {
					box.Height, box.HeightSet, box.HeightPct = v.f+extraV, true, 0
				}
				e.InvalidateLayout()
				continue
			}
			if !st.sized[prop] {
				continue
			}
			delete(st.sized, prop)
			if prop == "width" {
				box.Width, box.WidthSet, box.WidthPct = 0, cs.HasWidth, cs.WidthPct
				if cs.HasWidth {
					box.Width = cs.Width + extraH
				}
			} else {
				box.Height, box.HeightSet, box.HeightPct = 0, cs.HasHeight, cs.HeightPct
				if cs.HasHeight {
					box.Height = cs.Height + extraV
				}
			}
			e.InvalidateLayout()
		case "margin-top", "margin-right", "margin-bottom", "margin-left":
			// A px margin interpolates; letting go (or a discrete value)
			// puts the styled margin back.
			f := insetSide(cs.Margin, prop)
			if v.length && animated {
				f = v.f
			}
			m := &e.Style().Margin
			switch prop {
			case "margin-top":
				m.Top = f
			case "margin-right":
				m.Right = f
			case "margin-bottom":
				m.Bottom = f
			default:
				m.Left = f
			}
			e.InvalidateLayout()
		case "top", "right", "bottom", "left":
			insetsTouched = true
		case "filter":
			if v.filter == "" {
				e.Box.Filter = nil
			} else if f, ok := parseFilter(v.filter, cs.FontSize); ok {
				e.Box.Filter = f
			}
		case "transform":
			if len(v.ops) == 0 {
				if cs.Transform == nil || !animated {
					e.Box.Transform = boxTransformOf(cs)
				} else {
					e.Box.Transform = nil
				}
			} else {
				ops := v.ops
				t := &widgets.BoxTransform{SX: 1, SY: 1}
				if cs.Transform != nil {
					t.OX, t.OY, t.OXPx, t.OYPx, t.HasOrigin = cs.Transform.ox, cs.Transform.oy, cs.Transform.oxPx, cs.Transform.oyPx, cs.Transform.hasOrigin
				}
				t.Resolve = func(w, h float32) qui.Matrix { return resolveTransformOps(ops, w, h) }
				setResolve3D(t, ops)
				e.Box.Transform = t
			}
		}
	}
	if insetsTouched {
		// Re-position from a copy of the style with the animated insets.
		pos := *cs
		for i, p := range insetProps {
			v, ok := st.cur[p]
			if !ok || !v.length {
				continue
			}
			pos.InsetPct[i] = 0
			switch i {
			case 0:
				pos.Top, pos.HasTop = v.f, true
			case 1:
				pos.Right, pos.HasRight = v.f, true
			case 2:
				pos.Bottom, pos.HasBottom = v.f, true
			default:
				pos.Left, pos.HasLeft = v.f, true
			}
		}
		applyPositioning(&e.Box, &pos, e.isStyleRoot())
		e.InvalidateLayout()
	}
	// Only a change of what is drawn damages the element (Blink invalidates
	// paint when the animated ComputedStyle differs visually): a steps()
	// animation holds each value for many frames, and one of a property
	// qui does not animate (a sprite's background-position) changes
	// nothing at all.
	st.changed = changed
	if !st.changed {
		return
	}
	// Composited on the GPU, the element moves by replaying its overlay
	// draw at the new offset: no repaint at all (widgets/anim_layer_gpu.go).
	if st.layer && e.Box.GPULayerFollows() {
		if w := e.Window(); w != nil {
			// An extra Step within the same frame (a timer woke the loop)
			// moved nothing: a redraw would only take a drawable the next
			// frame needs.
			// The compositor thread moves a layer with a curve on its own.
			if !st.sameFrame {
				if !(w.CompositorDriving() && st.curveOf != nil) {
					w.RequestGPURedraw()
				}
				// Where something covers the layer (a sticky header, the
				// status bubble), the 2D frame draws it: repaint just those.
				for _, r := range e.Box.GPULayerCovered() {
					w.InvalidateCompositeRect(r)
				}
			}
			return
		}
	}
	// Drawn as an animated layer, the element only moves: its pixels are
	// kept (widgets/anim_layer.go), so the repaint is a recomposition.
	if st.layer && e.Box.CompositeLayerActive() {
		if w := e.Window(); w != nil {
			w.CompositeOnly(e.Invalidate)
			return
		}
	}
	e.Invalidate()
}

// boxTransformOf builds the box transform for a computed style (nil for
// none), as applyBox does.
func boxTransformOf(cs *ComputedStyle) *widgets.BoxTransform {
	t := cs.Transform
	if t == nil {
		return nil
	}
	bt := &widgets.BoxTransform{
		TX: t.tx, TY: t.ty, Rotate: t.rotate, SX: t.sx, SY: t.sy,
		KX: t.kx, KY: t.ky, Matrix: t.matrix,
		OX: t.ox, OY: t.oy, OXPx: t.oxPx, OYPx: t.oyPx, HasOrigin: t.hasOrigin,
	}
	if ops := t.ops; len(ops) > 0 {
		bt.Resolve = func(w, h float32) qui.Matrix { return resolveTransformOps(ops, w, h) }
		setResolve3D(bt, ops)
	}
	return bt
}

// setResolve3D gives a box transform its 3D matrix when ops have 3D
// functions: under perspective the box paints through its projection.
func setResolve3D(bt *widgets.BoxTransform, ops []transformOp) {
	if !has3DOps(ops) {
		return
	}
	bt.Resolve3D = func(w, h float32) widgets.Mat4 { return widgets.Mat4(resolveTransformOps4(ops, w, h)) }
}

// reapplyAnimated re-puts the on-screen animated values after a restyle
// rewrote the box from the computed style.
func (e *El) reapplyAnimated() {
	if e.anim == nil || len(e.anim.cur) == 0 {
		return
	}
	cur := map[string]animVal{}
	for k, v := range e.anim.cur {
		cur[k] = v
	}
	e.applyAnimated(cur)
}

// parseDropShadowVal reads drop-shadow()'s arguments (lengths already
// absolute): two or three lengths and an optional color.
func parseDropShadowVal(args []string) (*dropShadowVal, bool) {
	var lens []float64
	sh := &dropShadowVal{c: qui.Color{A: 0.5}}
	for _, tok := range args {
		for _, f := range fieldsTopLevel(tok) {
			if c, ok := parseColor(f); ok {
				sh.c = c
			} else if px, ok := parseLength(f, 16, 0); ok {
				lens = append(lens, float64(px))
			} else if f == "0" {
				lens = append(lens, 0)
			} else {
				return nil, false
			}
		}
	}
	if len(lens) < 2 || len(lens) > 3 {
		return nil, false
	}
	sh.x, sh.y = lens[0], lens[1]
	if len(lens) == 3 {
		sh.blur = lens[2]
	}
	return sh, true
}

// insetSide picks the side of in that a *-top / *-right / *-bottom /
// *-left name ends with.
func insetSide(in qui.Insets, name string) float32 {
	switch {
	case strings.HasSuffix(name, "-top"):
		return in.Top
	case strings.HasSuffix(name, "-right"):
		return in.Right
	case strings.HasSuffix(name, "-bottom"):
		return in.Bottom
	}
	return in.Left
}
