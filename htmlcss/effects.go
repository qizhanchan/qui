package htmlcss

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/htmlcss/internal/csscolor"
)

// This file parses the "visual" CSS effects (Wave 1): box-shadow,
// opacity, transform, and linear-gradient backgrounds. They compile into
// qui.Style fields / widgets.Box fields at build time — see build.go.

// transformSpec is a parsed CSS `transform` (translate/rotate/scale),
// accumulated across the space-separated function list.
type transformSpec struct {
	tx, ty     float32
	rotate     float32 // radians
	sx, sy     float32 // scale (1 = identity)
	kx, ky     float32 // skew (radians)
	matrix     *qui.Matrix
	ox, oy     float32 // transform-origin fraction (0..1)
	oxPx, oyPx float32 // plus a length part (px)
	hasOrigin  bool
	// ops is the function list in source order; when set it is the
	// transform (the decomposed fields above stay identity). Percentages
	// in translate resolve against the border box at paint time.
	ops []transformOp
}

// transformOp is one transform function.
type transformOp struct {
	// 't' translate, 's' scale, 'r' rotate, 'k' skew, 'm' matrix; the 3D
	// functions: 'X' / 'Y' rotateX / rotateY (a), 'R' rotate3d (axis a b
	// c, angle d), 'Z' translateZ (a px), 'z' scaleZ (a), 'P' perspective()
	// (a px, 0 = none), 'M' matrix3d (m4).
	kind       byte
	a, b       float32
	c, d       float32
	m4         *mat4
	aPct, bPct float32 // translate percentages (fractions of the box)
	m          qui.Matrix
	// 'L': an interpolation between two op lists at lerpT (animations),
	// resolved per box size.
	lerpA, lerpB []transformOp
	lerpT        float32
}

// resolve composes ops for a w×h box into one matrix about the origin.
// A list with 3D functions is composed in 3D and flattened to its affine
// part (the orthographic projection; perspective is applied by the box's
// projection, see widgets.Box).
func resolveTransformOps(ops []transformOp, w, h float32) qui.Matrix {
	if has3DOps(ops) {
		m := resolveTransformOps4(ops, w, h)
		return qui.Matrix{A: float32(m[0]), C: float32(m[1]), B: float32(m[4]), D: float32(m[5]), TX: float32(m[12]), TY: float32(m[13])}
	}
	m := qui.IdentityMatrix()
	for _, op := range ops {
		var n qui.Matrix
		switch op.kind {
		case 't':
			n = qui.TranslateMatrix(op.a+op.aPct*w, op.b+op.bPct*h)
		case 's':
			n = qui.ScaleMatrix(op.a, op.b)
		case 'r':
			n = qui.RotateMatrix(op.a)
		case 'k':
			n = qui.Matrix{A: 1, B: float32(math.Tan(float64(op.a))), C: float32(math.Tan(float64(op.b))), D: 1}
		case 'm':
			n = op.m
		case 'L':
			a, b := resolveTransformOps(op.lerpA, w, h), resolveTransformOps(op.lerpB, w, h)
			n = interpolateMatrix2D(a, b, float64(op.lerpT))
		default:
			continue
		}
		m = m.Concat(n)
	}
	return m
}

// has3DOps reports a transform list with a 3D function.
func has3DOps(ops []transformOp) bool {
	for _, op := range ops {
		switch op.kind {
		case 'X', 'Y', 'R', 'Z', 'z', 'P', 'M':
			return true
		case 'L':
			if has3DOps(op.lerpA) || has3DOps(op.lerpB) {
				return true
			}
		}
	}
	return false
}

// resolveTransformOps4 composes ops for a w×h box into one 3D matrix
// about the origin.
func resolveTransformOps4(ops []transformOp, w, h float32) mat4 {
	m := identity4()
	for _, op := range ops {
		n := identity4()
		switch op.kind {
		case 't':
			n[12], n[13] = float64(op.a+op.aPct*w), float64(op.b+op.bPct*h)
		case 's':
			n[0], n[5] = float64(op.a), float64(op.b)
		case 'r':
			n = rotation4(0, 0, 1, float64(op.a))
		case 'k':
			n[4], n[1] = math.Tan(float64(op.a)), math.Tan(float64(op.b))
		case 'm':
			n[0], n[1], n[4], n[5], n[12], n[13] = float64(op.m.A), float64(op.m.C), float64(op.m.B), float64(op.m.D), float64(op.m.TX), float64(op.m.TY)
		case 'X':
			n = rotation4(1, 0, 0, float64(op.a))
		case 'Y':
			n = rotation4(0, 1, 0, float64(op.a))
		case 'R':
			n = rotation4(float64(op.a), float64(op.b), float64(op.c), float64(op.d))
		case 'Z':
			n[14] = float64(op.a)
		case 'z':
			n[10] = float64(op.a)
		case 'P':
			if op.a > 0 {
				n[11] = -1 / math.Max(float64(op.a), 1)
			}
		case 'M':
			if op.m4 != nil {
				n = *op.m4
			}
		case 'L':
			a, b := resolveTransformOps4(op.lerpA, w, h), resolveTransformOps4(op.lerpB, w, h)
			for i := range n {
				n[i] = a[i] + (b[i]-a[i])*float64(op.lerpT)
			}
		default:
			continue
		}
		m = m.mul(n)
	}
	return m
}

// lengthOrPct parses a translate argument: px (pct 0) or a percentage.
func lengthOrPct(tok string, fs float32) (px, pct float32, ok bool) {
	tok = strings.TrimSpace(tok)
	if value, fraction, _, valid := parseLengthPct(tok, fs); valid {
		return value, fraction, true
	}
	if strings.HasSuffix(tok, "%") {
		if f, o := parseFloat(strings.TrimSuffix(tok, "%")); o {
			return 0, f / 100, true
		}
		return 0, 0, false
	}
	if px, ok := parseLength(tok, fs, 0); ok {
		return px, 0, true
	}
	return 0, 0, false
}

// gradientSpec is a parsed `linear-gradient(...)`: a direction angle
// (CSS convention: 0deg = to top, growing clockwise) plus color stops.
type gradientSpec struct {
	angleDeg         float32
	stops            []qui.GradientStop
	stopTokens       []string
	radial           bool // radial-gradient (angleDeg unused)
	conic            bool // conic-gradient (angleDeg = start angle)
	centerX, centerY lenPct
	hasCenter        bool
	conicLUT         *qui.ConicLUT // built on first paint (UI thread)
	repeating        bool
	// cornerX/Y (±1) mark a linear gradient toward a corner (`to top
	// right`): its angle follows the box's aspect ratio (css-images-3
	// "magic corners"), resolved in shaderFor.
	cornerX, cornerY int8
	// Radial shape and size: circle or ellipse; a size keyword
	// (closest-side … farthest-corner) or explicit radii.
	circle           bool
	sizeKeyword      string
	radiusX, radiusY *lenPct
	// The <color-interpolation-method> (css-images-4 §3): `in oklab`, or
	// oklab by default when a stop is not a legacy sRGB color. Stops are
	// interpolated in sRGB by the rasterizer, so another space is drawn
	// as extra stops computed in it (interpolateStops).
	interpSet bool
	space     csscolor.Space
	hue       csscolor.HueMethod
}

// splitColorInterp takes the <color-interpolation-method> out of a
// gradient's leading argument ("to right in oklab", "in oklch longer hue",
// "circle at center in srgb-linear").
func splitColorInterp(part string) (rest string, space csscolor.Space, hue csscolor.HueMethod, ok bool) {
	f := strings.Fields(part)
	for i := range f {
		if !strings.EqualFold(f[i], "in") || i+1 >= len(f) {
			continue
		}
		n := 2
		if i+3 < len(f) && strings.EqualFold(f[i+3], "hue") {
			n = 4
		}
		if sp, h, good := csscolor.ParseInterpolationMethod(strings.Join(f[i:i+n], " ")); good {
			restF := append(append([]string{}, f[:i]...), f[i+n:]...)
			return strings.Join(restF, " "), sp, h, true
		}
	}
	return part, 0, 0, false
}

// nonLegacyStops reports a stop list with a color outside the legacy sRGB
// syntaxes (lab(), oklch(), color(), …): such a gradient interpolates in
// oklab unless it says otherwise (css-color-4 §12.1).
func nonLegacyStops(toks []string) bool {
	for _, t := range toks {
		low := strings.ToLower(strings.TrimSpace(t))
		for _, fn := range []string{"lab(", "lch(", "oklab(", "oklch(", "color("} {
			if strings.HasPrefix(low, fn) {
				return true
			}
		}
	}
	return false
}

// setInterp records the interpolation of a gradient whose stops are toks.
func (g *gradientSpec) setInterp(explicit bool, space csscolor.Space, hue csscolor.HueMethod, toks []string) {
	switch {
	case explicit:
		g.interpSet, g.space, g.hue = space != csscolor.SRGB, space, hue
	case nonLegacyStops(toks):
		g.interpSet, g.space, g.hue = true, csscolor.OKLab, csscolor.HueShorter
	}
}

// gradientInterpSteps is how many pieces a stop pair is cut into when the
// gradient interpolates outside sRGB.
const gradientInterpSteps = 8

// interpolateStops draws a non-sRGB interpolation with sRGB stops: each
// pair of stops gets intermediate stops whose colors are interpolated in
// the gradient's space.
func (g *gradientSpec) interpolateStops(stops []qui.GradientStop) []qui.GradientStop {
	if !g.interpSet || len(stops) < 2 {
		return stops
	}
	out := make([]qui.GradientStop, 0, (len(stops)-1)*gradientInterpSteps+1)
	for i := 0; i+1 < len(stops); i++ {
		a, b := stops[i], stops[i+1]
		out = append(out, a)
		if b.Offset <= a.Offset || a.Color == b.Color {
			continue // a hard stop, or nothing to interpolate
		}
		ca, cb := csscolorOf(a.Color), csscolorOf(b.Color)
		for k := 1; k < gradientInterpSteps; k++ {
			t := float64(k) / gradientInterpSteps
			r, gg, bb, al := csscolor.Interpolate(g.space, g.hue, ca, cb, t).SRGBA()
			out = append(out, qui.GradientStop{
				Offset: a.Offset + (b.Offset-a.Offset)*float32(t),
				Color:  qui.Color{R: float32(r), G: float32(gg), B: float32(bb), A: float32(al)},
			})
		}
	}
	return append(out, stops[len(stops)-1])
}

// shaderFor builds a qui.LinearGradient whose endpoints span the box
// `bounds` along the gradient's angle. The line passes through the box
// center; its half-length is the projection of the box half-extents onto
// the direction (the common browser approximation).
func (g *gradientSpec) shaderFor(bounds qui.Rect) qui.Shader {
	if g == nil || len(g.stops) == 0 {
		return nil
	}
	if g.radial {
		cx := bounds.X + bounds.W/2
		cy := bounds.Y + bounds.H/2
		if g.hasCenter {
			cx = bounds.X + g.centerX.resolve(bounds.W)
			cy = bounds.Y + g.centerY.resolve(bounds.H)
		}
		rx, ry := g.radialSize(bounds, cx, cy)
		stops := g.stops
		if len(g.stopTokens) > 0 {
			stops = g.interpolateStops(gradientStopsAt(g.stopTokens, rx))
		}
		return ellipseRadialShader{gradient: qui.RadialGradient{Center: qui.Point{X: cx, Y: cy}, Radius: rx, Stops: stops},
			yScale: rx / max(ry, 1e-6), repeating: g.repeating && len(stops) >= 2}
	}
	if g.conic {
		cx := bounds.X + bounds.W/2
		cy := bounds.Y + bounds.H/2
		if g.hasCenter {
			cx = bounds.X + g.centerX.resolve(bounds.W)
			cy = bounds.Y + g.centerY.resolve(bounds.H)
		}
		if g.conicLUT == nil {
			g.conicLUT = qui.NewConicLUT(g.stops)
		}
		return qui.ConicGradient{Center: qui.Point{X: cx, Y: cy}, Angle: g.angleDeg * float32(math.Pi) / 180, Stops: g.stops, LUT: g.conicLUT}
	}
	gradient := g.linearFor(bounds)
	if g.repeating && len(gradient.Stops) >= 2 {
		return repeatingLinearShader{gradient, gradient.Stops[0].Offset, gradient.Stops[len(gradient.Stops)-1].Offset}
	}
	return gradient
}

// linearFor resolves a linear gradient's line and stops in bounds.
func (g *gradientSpec) linearFor(bounds qui.Rect) qui.LinearGradient {
	angle := g.angleDeg
	if g.cornerX != 0 && bounds.W > 0 && bounds.H > 0 {
		// The gradient line is perpendicular to the diagonal joining the
		// two other corners, so they share the 50% color.
		angle = float32(math.Atan2(float64(g.cornerX)*float64(bounds.H), -float64(g.cornerY)*float64(bounds.W)) * 180 / math.Pi)
	}
	rad := float64(angle) * math.Pi / 180
	// CSS: 0deg points up, clockwise-positive → dir = (sin, -cos).
	dx := float32(math.Sin(rad))
	dy := float32(-math.Cos(rad))
	cx := bounds.X + bounds.W/2
	cy := bounds.Y + bounds.H/2
	half := (absf(dx)*bounds.W + absf(dy)*bounds.H) / 2
	stops := g.stops
	if len(g.stopTokens) > 0 {
		stops = g.interpolateStops(gradientStopsAt(g.stopTokens, 2*half))
	}
	return qui.LinearGradient{
		Start: qui.Point{X: cx - dx*half, Y: cy - dy*half},
		End:   qui.Point{X: cx + dx*half, Y: cy + dy*half},
		Stops: stops,
	}
}

// paintedBands lists the parts of bounds where the gradient is not fully
// transparent, each grown by a pixel so the shader still decides every
// edge pixel: a fill clipped to them paints what a fill of all of bounds
// would. nil means all of bounds (any gradient but a plain linear one
// along an axis, or one with nothing transparent to skip). A mask that is
// two hairlines at the box's edges — hard stops to transparent a fraction
// of a pixel in — was shaded pixel by pixel over the whole box every time
// it was drawn.
func (g *gradientSpec) paintedBands(bounds qui.Rect) []qui.Rect {
	if g == nil || g.radial || g.conic || g.repeating || g.cornerX != 0 || g.cornerY != 0 || bounds.W <= 0 || bounds.H <= 0 {
		return nil
	}
	lg := g.linearFor(bounds)
	horizontal := lg.Start.Y == lg.End.Y
	if !horizontal && lg.Start.X != lg.End.X {
		return nil // not along an axis
	}
	stops := lg.Stops
	if len(stops) == 0 {
		return nil
	}
	clear := func(i int) bool { return stops[i].Color.A <= 0 }
	// Opaque runs of the gradient's parameter t, over [0,1] of the line;
	// before the first stop and after the last the end colors hold.
	type run struct{ a, b float32 }
	var runs []run
	add := func(a, b float32) {
		a, b = max(a, 0), min(b, 1)
		if b < a {
			return
		}
		if n := len(runs); n > 0 && a <= runs[n-1].b {
			runs[n-1].b = max(runs[n-1].b, b)
			return
		}
		runs = append(runs, run{a, b})
	}
	if !clear(0) {
		add(0, stops[0].Offset)
	}
	for i := 0; i+1 < len(stops); i++ {
		if stops[i+1].Offset < stops[i].Offset {
			return nil // unsorted stops: leave it to the shader
		}
		if !clear(i) || !clear(i+1) {
			add(stops[i].Offset, stops[i+1].Offset)
		}
	}
	if last := len(stops) - 1; !clear(last) {
		add(stops[last].Offset, 1)
	}
	if len(runs) == 1 && runs[0].a <= 0 && runs[0].b >= 1 {
		return nil
	}
	out := make([]qui.Rect, 0, len(runs))
	for _, r := range runs {
		if horizontal {
			x0 := lg.Start.X + (lg.End.X-lg.Start.X)*r.a
			x1 := lg.Start.X + (lg.End.X-lg.Start.X)*r.b
			if x1 < x0 {
				x0, x1 = x1, x0
			}
			band := qui.Rect{X: x0 - 1, Y: bounds.Y, W: x1 - x0 + 2, H: bounds.H}.Intersect(bounds)
			if band.W > 0 {
				out = append(out, band)
			}
			continue
		}
		y0 := lg.Start.Y + (lg.End.Y-lg.Start.Y)*r.a
		y1 := lg.Start.Y + (lg.End.Y-lg.Start.Y)*r.b
		if y1 < y0 {
			y0, y1 = y1, y0
		}
		band := qui.Rect{X: bounds.X, Y: y0 - 1, W: bounds.W, H: y1 - y0 + 2}.Intersect(bounds)
		if band.H > 0 {
			out = append(out, band)
		}
	}
	if out == nil {
		out = []qui.Rect{} // nothing to paint at all
	}
	return out
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// parseBoxShadow parses a single-layer `box-shadow` value:
// `<offX> <offY> [blur] [spread] <color>`. `inset` selects an inner
// shadow. Returns ok=false when the value has no drawable layer.
func parseBoxShadow(v string, fs float32) (qui.ShadowStyle, bool) {
	shadows := parseBoxShadows(v, fs)
	if len(shadows) == 0 {
		return qui.ShadowStyle{}, false
	}
	return shadows[0], true
}

// parseBoxShadows parses a possibly-multi-layer `box-shadow` value into its
// layers (in source order), including inset shadows. A layer without a
// color takes the initial `color` (black); interpret uses
// parseBoxShadowsColor with the element's own.
func parseBoxShadows(v string, fs float32) []qui.ShadowStyle {
	return parseBoxShadowsColor(v, fs, qui.Color{A: 1})
}

// parseBoxShadowsColor is parseBoxShadows where a layer that omits its
// color uses current: css-backgrounds-3 §7.1, "if the color is absent, it
// defaults to currentcolor".
func parseBoxShadowsColor(v string, fs float32, current qui.Color) []qui.ShadowStyle {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return nil
	}
	var out []qui.ShadowStyle
	for _, layer := range splitTopLevel(v, ',') {
		layer = strings.TrimSpace(layer)
		if layer == "" {
			continue
		}
		var sh qui.ShadowStyle
		var lens []float32
		haveColor := false
		for _, tok := range fieldsTopLevel(layer) {
			if strings.EqualFold(tok, "inset") {
				sh.Inset = true
				continue
			}
			if c, ok := parseColor(tok); ok {
				sh.Color, haveColor = c, true
				continue
			}
			if px, ok := parseLength(tok, fs, 0); ok {
				lens = append(lens, px)
			}
		}
		if len(lens) < 2 {
			continue
		}
		sh.X, sh.Y = lens[0], lens[1]
		if len(lens) >= 3 {
			sh.Blur = lens[2]
		}
		if len(lens) >= 4 {
			sh.Spread = lens[3]
		}
		if !haveColor {
			sh.Color = current
		}
		if sh.Color.A <= 0 {
			continue
		}
		out = append(out, sh)
	}
	return out
}

// parseOpacity parses an `opacity` value clamped to [0,1]: a number, a
// percentage, or a calc() of numbers (css-color-4 §11.2, <opacity-value> =
// <number> | <percentage>; out-of-range values clamp at computed time).
func parseOpacity(v string) (float32, bool) {
	v = strings.TrimSpace(v)
	if p, ok := strings.CutSuffix(v, "%"); ok && !strings.Contains(p, "(") {
		f, ok := parseFloat(p)
		if !ok {
			return 0, false
		}
		return clamp01(f / 100), true
	}
	f, ok := parseNumber(strings.ToLower(v))
	if !ok {
		return 0, false
	}
	return clamp01(f), true
}

// parseTransform parses a `transform` function list into a transformSpec
// whose ops keep the source order (CSS Transforms 1: `translate(…)
// rotate(…)` differs from `rotate(…) translate(…)`). 3D functions keep
// their 2D part (translate3d's x/y, rotateZ, scale3d's x/y, matrix3d's 2D
// coefficients); rotateX / rotateY project as a scale by the cosine.
func parseTransform(v string, fs float32) (*transformSpec, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return nil, false
	}
	t := &transformSpec{sx: 1, sy: 1}
	add := func(op transformOp) { t.ops = append(t.ops, op) }
	num := func(args []string, i int, def float32) float32 {
		if i < len(args) {
			if f, ok := parseFloat(strings.TrimSpace(args[i])); ok {
				return f
			}
		}
		return def
	}
	for _, fn := range splitFunctions(v) {
		name, args := strings.ToLower(fn.name), fn.args
		switch name {
		case "translate", "translate3d":
			var op transformOp
			op.kind = 't'
			if len(args) >= 1 {
				op.a, op.aPct, _ = lengthOrPct(args[0], fs)
			}
			if len(args) >= 2 {
				op.b, op.bPct, _ = lengthOrPct(args[1], fs)
			}
			add(op)
			if name == "translate3d" && len(args) >= 3 {
				if z, _, _ := lengthOrPct(args[2], fs); z != 0 {
					add(transformOp{kind: 'Z', a: z})
				}
			}
		case "translatex":
			if len(args) >= 1 {
				op := transformOp{kind: 't'}
				op.a, op.aPct, _ = lengthOrPct(args[0], fs)
				add(op)
			}
		case "translatey":
			if len(args) >= 1 {
				op := transformOp{kind: 't'}
				op.b, op.bPct, _ = lengthOrPct(args[0], fs)
				add(op)
			}
		case "translatez":
			op := transformOp{kind: 'Z'}
			if len(args) >= 1 {
				op.a, _, _ = lengthOrPct(args[0], fs)
			}
			add(op)
		case "perspective":
			op := transformOp{kind: 'P'}
			if len(args) >= 1 && !strings.EqualFold(strings.TrimSpace(args[0]), "none") {
				op.a, _, _ = lengthOrPct(args[0], fs)
			}
			add(op)
		case "rotate", "rotatez":
			if len(args) >= 1 {
				add(transformOp{kind: 'r', a: parseAngle(args[0])})
			}
		case "rotate3d":
			if len(args) == 4 && num(args, 0, 0) == 0 && num(args, 1, 0) == 0 {
				a := parseAngle(args[3])
				if num(args, 2, 1) < 0 {
					a = -a
				}
				add(transformOp{kind: 'r', a: a})
			} else if len(args) == 4 {
				add(transformOp{kind: 'R', a: num(args, 0, 0), b: num(args, 1, 0), c: num(args, 2, 0), d: parseAngle(args[3])})
			}
		case "rotatex":
			if len(args) >= 1 {
				add(transformOp{kind: 'X', a: parseAngle(args[0])})
			}
		case "rotatey":
			if len(args) >= 1 {
				add(transformOp{kind: 'Y', a: parseAngle(args[0])})
			}
		case "scale", "scale3d":
			if len(args) >= 1 {
				sx := num(args, 0, 1)
				add(transformOp{kind: 's', a: sx, b: num(args, 1, sx)})
				if name == "scale3d" && len(args) >= 3 && num(args, 2, 1) != 1 {
					add(transformOp{kind: 'z', a: num(args, 2, 1)})
				}
			}
		case "scalex":
			add(transformOp{kind: 's', a: num(args, 0, 1), b: 1})
		case "scaley":
			add(transformOp{kind: 's', a: 1, b: num(args, 0, 1)})
		case "scalez":
			add(transformOp{kind: 'z', a: num(args, 0, 1)})
		case "skew":
			op := transformOp{kind: 'k'}
			if len(args) >= 1 {
				op.a = parseAngle(args[0])
			}
			if len(args) >= 2 {
				op.b = parseAngle(args[1])
			}
			add(op)
		case "skewx":
			if len(args) >= 1 {
				add(transformOp{kind: 'k', a: parseAngle(args[0])})
			}
		case "skewy":
			if len(args) >= 1 {
				add(transformOp{kind: 'k', b: parseAngle(args[0])})
			}
		case "matrix":
			if len(args) == 6 {
				var m [6]float32
				ok := true
				for i := 0; i < 6; i++ {
					if v, o := parseFloat(strings.TrimSpace(args[i])); o {
						m[i] = v
					} else {
						ok = false
					}
				}
				if ok {
					// CSS matrix(a,b,c,d,e,f) = [a c e; b d f].
					add(transformOp{kind: 'm', m: qui.Matrix{A: m[0], C: m[1], B: m[2], D: m[3], TX: m[4], TY: m[5]}})
				}
			}
		case "matrix3d":
			if len(args) == 16 {
				var m4 mat4
				for i := range m4 {
					m4[i] = float64(num(args, i, 0))
				}
				if m4.is2D() {
					// Column-major 4×4: the 2D part is m11 m12 m21 m22 m41 m42.
					add(transformOp{kind: 'm', m: qui.Matrix{A: float32(m4[0]), C: float32(m4[1]), B: float32(m4[4]), D: float32(m4[5]), TX: float32(m4[12]), TY: float32(m4[13])}})
				} else {
					add(transformOp{kind: 'M', m4: &m4})
				}
			}
		}
	}
	if len(t.ops) == 0 {
		return nil, false
	}
	// The decomposed fields mirror the ops for code that reads a simple
	// transform (pixel translations summed, rotations summed, scales
	// multiplied); painting uses the ordered ops.
	for _, op := range t.ops {
		switch op.kind {
		case 't':
			t.tx += op.a
			t.ty += op.b
		case 'r':
			t.rotate += op.a
		case 's':
			t.sx *= op.a
			t.sy *= op.b
		case 'k':
			t.kx += op.a
			t.ky += op.b
		case 'm':
			m := op.m
			t.matrix = &m
		}
	}
	return t, true
}

// individualTransformOps parses the CSS Transforms 2 `translate`, `rotate`
// and `scale` properties, which apply in that order before `transform`.
func individualTransformOps(m map[string]string, fs float32) []transformOp {
	var ops []transformOp
	if v := strings.TrimSpace(m["translate"]); v != "" && v != "none" {
		f := fieldsTopLevel(v)
		op := transformOp{kind: 't'}
		op.a, op.aPct, _ = lengthOrPct(f[0], fs)
		if len(f) > 1 {
			op.b, op.bPct, _ = lengthOrPct(f[1], fs)
		}
		ops = append(ops, op)
	}
	if v := strings.TrimSpace(m["rotate"]); v != "" && v != "none" {
		f := strings.Fields(v)
		ops = append(ops, transformOp{kind: 'r', a: parseAngle(f[len(f)-1])})
	}
	if v := strings.TrimSpace(m["scale"]); v != "" && v != "none" {
		f := strings.Fields(v)
		if sx, ok := parseFloat(f[0]); ok {
			sy := sx
			if len(f) > 1 {
				if y, ok := parseFloat(f[1]); ok {
					sy = y
				}
			}
			ops = append(ops, transformOp{kind: 's', a: sx, b: sy})
		}
	}
	return ops
}

// transformOrigin is a resolved transform-origin: per axis a fraction of
// the reference box plus a length in px (`calc(50% + 4px)` is .5 and 4).
type transformOrigin struct {
	fx, fy float32
	px, py float32
}

// parseTransformOrigin parses transform-origin (css-transforms-1 §6):
//
//	[ left | center | right | top | bottom | <length-percentage> ]
//	| [ left | center | right | <length-percentage> ]
//	  [ top | center | bottom | <length-percentage> ] <length>?
//	| [ [ center | left | right ] && [ center | top | bottom ] ] <length>?
//
// A lone vertical keyword sets y (`top` is 50% 0); a keyword pair may come
// in either order; the optional z <length> is accepted and ignored (2D).
// Anything else is invalid.
func parseTransformOrigin(v string, fs float32) (o transformOrigin, ok bool) {
	fields := fieldsTopLevel(strings.ToLower(strings.TrimSpace(v)))
	if len(fields) == 0 || len(fields) > 3 {
		return o, false
	}
	if len(fields) == 3 {
		if strings.Contains(fields[2], "%") {
			return o, false
		}
		if _, ok := parseLength(fields[2], fs, 0); !ok {
			return o, false
		}
		fields = fields[:2]
	}
	// kw classifies a keyword: 'x' horizontal, 'y' vertical, 'c' center.
	kw := func(f string) (byte, float32) {
		switch f {
		case "left":
			return 'x', 0
		case "right":
			return 'x', 1
		case "top":
			return 'y', 0
		case "bottom":
			return 'y', 1
		case "center":
			return 'c', 0.5
		}
		return 0, 0
	}
	length := func(f string) (frac, px float32, ok bool) {
		px, frac, _, ok = parseLengthPct(f, fs)
		return frac, px, ok
	}
	o = transformOrigin{fx: 0.5, fy: 0.5}
	if len(fields) == 1 {
		switch k, f := kw(fields[0]); k {
		case 'x', 'c':
			o.fx = f
		case 'y':
			o.fy = f
		default:
			if o.fx, o.px, ok = length(fields[0]); !ok {
				return o, false
			}
		}
		return o, true
	}
	k0, f0 := kw(fields[0])
	k1, f1 := kw(fields[1])
	if k0 != 0 && k1 != 0 {
		// Two keywords, either order; at most one per axis.
		if k0 == 'y' || k1 == 'x' {
			k0, f0, k1, f1 = k1, f1, k0, f0
		}
		if k0 == 'y' || k1 == 'x' {
			return o, false
		}
		o.fx, o.fy = f0, f1
		return o, true
	}
	// With a length the order is x then y.
	switch k0 {
	case 'x', 'c':
		o.fx = f0
	case 'y':
		return o, false
	default:
		if o.fx, o.px, ok = length(fields[0]); !ok {
			return o, false
		}
	}
	switch k1 {
	case 'y', 'c':
		o.fy = f1
	case 'x':
		return o, false
	default:
		if o.fy, o.py, ok = length(fields[1]); !ok {
			return o, false
		}
	}
	return o, true
}

// parseLinearGradient parses `linear-gradient(<dir>?, <stop>, <stop>...)`.
// Radial and repeating gradients are not supported (ok=false).
func parseLinearGradient(v string) (*gradientSpec, bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	if !strings.HasPrefix(low, "linear-gradient(") || !strings.HasSuffix(v, ")") {
		return nil, false
	}
	inner := v[len("linear-gradient(") : len(v)-1]
	parts := splitTopLevel(inner, ',')
	if len(parts) < 2 {
		return nil, false
	}
	g := &gradientSpec{angleDeg: 180} // CSS default direction: to bottom
	idx := 0
	lead, space, hue, hasInterp := splitColorInterp(strings.TrimSpace(parts[0]))
	if hasInterp {
		idx = 1
	}
	if lead == "" {
		// Only the interpolation method.
	} else if dir, ok := parseGradientDirection(lead); ok {
		g.angleDeg = dir
		idx = 1
		if f := strings.Fields(strings.ToLower(lead)); len(f) == 3 && f[0] == "to" {
			for _, w := range f[1:] {
				switch w {
				case "left":
					g.cornerX = -1
				case "right":
					g.cornerX = 1
				case "top":
					g.cornerY = -1
				case "bottom":
					g.cornerY = 1
				}
			}
		}
	} else if hasInterp {
		return nil, false // `in <space>` with something that is not a direction
	}
	g.stopTokens = parts[idx:]
	g.setInterp(hasInterp, space, hue, parts[idx:])
	g.stops = g.interpolateStops(parseGradientStops(parts[idx:]))
	if len(g.stops) < 2 {
		return nil, false
	}
	return g, true
}

// parseGradient dispatches to the linear or radial parser (background-image).
func parseGradient(v string) (*gradientSpec, bool) {
	low := strings.ToLower(strings.TrimSpace(v))
	if strings.HasPrefix(low, "-webkit-linear-gradient(") {
		g, ok := parseLinearGradient(strings.TrimSpace(v)[8:])
		if ok {
			g.angleDeg = 90 - g.angleDeg
		}
		return g, ok
	}
	switch {
	case strings.HasPrefix(low, "repeating-linear-gradient("):
		g, ok := parseLinearGradient(strings.TrimSpace(v)[len("repeating-"):])
		if ok {
			g.repeating = true
		}
		return g, ok
	case strings.HasPrefix(low, "linear-gradient("):
		return parseLinearGradient(v)
	case strings.HasPrefix(low, "radial-gradient("):
		return parseRadialGradient(v)
	case strings.HasPrefix(low, "repeating-radial-gradient("):
		g, ok := parseRadialGradient(strings.TrimSpace(v)[len("repeating-"):])
		if ok {
			g.repeating = true
		}
		return g, ok
	case strings.HasPrefix(low, "conic-gradient("):
		return parseConicGradient(v)
	}
	return nil, false
}

// parseConicGradient parses `conic-gradient([from <angle>]? [at …]?, stops…)`.
// Position percentages are relative to the background positioning area.
func parseConicGradient(v string) (*gradientSpec, bool) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(strings.ToLower(v), "conic-gradient(") || !strings.HasSuffix(v, ")") {
		return nil, false
	}
	inner := v[len("conic-gradient(") : len(v)-1]
	parts := splitTopLevel(inner, ',')
	if len(parts) < 2 {
		return nil, false
	}
	g := &gradientSpec{conic: true}
	idx := 0
	lead, space, hue, hasInterp := splitColorInterp(strings.TrimSpace(parts[0]))
	first := strings.ToLower(lead)
	if hasInterp {
		idx = 1
	}
	if first == "" {
		// Only the interpolation method.
	} else if strings.HasPrefix(first, "from") || strings.HasPrefix(first, "at") {
		fields := strings.Fields(first)
		for i, f := range fields {
			if f == "from" && i+1 < len(fields) {
				g.angleDeg = parseAngle(fields[i+1]) * 180 / float32(math.Pi)
			}
			if f == "at" {
				x, y, ok := parsePosition(fields[i+1:], 16)
				if !ok {
					return nil, false
				}
				g.centerX, g.centerY, g.hasCenter = x, y, true
				break
			}
		}
		idx = 1
	} else if _, ok := parseColor(fieldsTopLevel(parts[0])[0]); !ok {
		idx = 1 // unrecognized non-color prefix
	}
	g.setInterp(hasInterp, space, hue, parts[idx:])
	g.stops = g.interpolateStops(parseGradientStopsMode(parts[idx:], true))
	if len(g.stops) < 2 {
		return nil, false
	}
	return g, true
}

// parseRadialGradient parses `radial-gradient([<shape> || <size>] [at
// <position>]? , <stop>…)` (css-images-3 §3.2).
func parseRadialGradient(v string) (*gradientSpec, bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	if !strings.HasPrefix(low, "radial-gradient(") || !strings.HasSuffix(v, ")") {
		return nil, false
	}
	inner := v[len("radial-gradient(") : len(v)-1]
	parts := splitTopLevel(inner, ',')
	if len(parts) < 2 {
		return nil, false
	}
	idx := 0
	g := &gradientSpec{radial: true}
	lead, space, hue, hasInterp := splitColorInterp(strings.TrimSpace(parts[0]))
	if hasInterp {
		idx = 1
	}
	// If the first part isn't a color stop, it is the shape/size/position.
	if fields := fieldsTopLevel(lead); len(fields) > 0 {
		if _, ok := parseColor(fields[0]); !ok || hasInterp {
			idx = 1
			if !g.parseRadialPrefix(fields) {
				return nil, false
			}
		}
	}
	g.stopTokens = parts[idx:]
	g.setInterp(hasInterp, space, hue, parts[idx:])
	g.stops = g.interpolateStops(parseGradientStops(parts[idx:]))
	if len(g.stops) < 2 {
		return nil, false
	}
	return g, true
}

// parseGradientStops parses a list of `<color> [<pos%>]` stop tokens into
// evenly-spaced stops (overridden by any explicit percentage).
func parseGradientStops(stopToks []string) []qui.GradientStop {
	return parseGradientStopsMode(stopToks, false)
}

func parseGradientStopsMode(stopToks []string, angular bool) []qui.GradientStop {
	var stops []qui.GradientStop
	n := len(stopToks)
	for i, tok := range stopToks {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		fields := fieldsTopLevel(tok)
		if len(fields) == 0 {
			continue
		}
		col, ok := parseColor(fields[0])
		if !ok {
			continue
		}
		offset := float32(i)
		if n > 1 {
			offset = float32(i) / float32(n-1)
		}
		if len(fields) >= 2 && strings.HasSuffix(fields[1], "%") {
			if p, ok := parseFloat(strings.TrimSuffix(fields[1], "%")); ok {
				offset = clamp01(p / 100)
			}
		}
		if angular && len(fields) >= 2 {
			v := fields[1]
			if strings.HasSuffix(v, "deg") || strings.HasSuffix(v, "turn") || strings.HasSuffix(v, "rad") || strings.HasSuffix(v, "grad") || v == "0" {
				offset = parseAngle(v) / (2 * float32(math.Pi))
			}
		}
		if len(stops) > 0 {
			offset = max(offset, stops[len(stops)-1].Offset)
		}
		stops = append(stops, qui.GradientStop{Offset: offset, Color: col})
	}
	return stops
}

// parseGradientDirection parses "<angle>deg" or "to <side(s)>" into a CSS
// angle (0deg = up, clockwise-positive). ok=false when the token is a
// color stop rather than a direction.
func parseGradientDirection(tok string) (float32, bool) {
	low := strings.ToLower(strings.TrimSpace(tok))
	if strings.HasSuffix(low, "deg") {
		if f, ok := parseFloat(strings.TrimSuffix(low, "deg")); ok {
			return f, true
		}
		return 0, false
	}
	if strings.HasPrefix(low, "to ") {
		switch strings.TrimSpace(strings.TrimPrefix(low, "to ")) {
		case "top":
			return 0, true
		case "right":
			return 90, true
		case "bottom":
			return 180, true
		case "left":
			return 270, true
		case "top right", "right top":
			return 45, true
		case "bottom right", "right bottom":
			return 135, true
		case "bottom left", "left bottom":
			return 225, true
		case "top left", "left top":
			return 315, true
		}
	}
	return 0, false
}

// parseAngle parses "<n>deg" / "<n>rad" / "<n>turn" into radians.
func parseAngle(tok string) float32 {
	low := strings.ToLower(strings.TrimSpace(tok))
	switch {
	case strings.HasSuffix(low, "deg"):
		if f, ok := parseFloat(strings.TrimSuffix(low, "deg")); ok {
			return f * float32(math.Pi) / 180
		}
	case strings.HasSuffix(low, "grad"):
		if f, ok := parseFloat(strings.TrimSuffix(low, "grad")); ok {
			return f * float32(math.Pi) / 200
		}
	case strings.HasSuffix(low, "rad"):
		if f, ok := parseFloat(strings.TrimSuffix(low, "rad")); ok {
			return f
		}
	case strings.HasSuffix(low, "turn"):
		if f, ok := parseFloat(strings.TrimSuffix(low, "turn")); ok {
			return f * 2 * float32(math.Pi)
		}
	}
	return 0
}

// fieldsTopLevel splits on whitespace, keeping `(...)`-parenthesized runs
// (e.g. rgba(0,0,0,.2)) intact.
func fieldsTopLevel(s string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '(':
			depth++
			cur.WriteByte(c)
		case c == ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(c)
		case depth == 0 && isSpace(c):
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return out
}

type cssFunction struct {
	name string
	args []string
}

// splitFunctions parses a space-separated list of `name(args)` calls
// (e.g. "translate(1px,2px) rotate(10deg)"), lowercasing names and
// comma-splitting each call's arguments.
func splitFunctions(s string) []cssFunction {
	var out []cssFunction
	i := 0
	for i < len(s) {
		for i < len(s) && (isSpace(s[i]) || s[i] == ',') {
			i++
		}
		start := i
		for i < len(s) && s[i] != '(' {
			i++
		}
		if i >= len(s) {
			break
		}
		name := strings.ToLower(strings.TrimSpace(s[start:i]))
		i++ // consume '('
		argStart := i
		depth := 1
		for i < len(s) && depth > 0 {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				depth--
				if depth == 0 {
					break
				}
			}
			i++
		}
		argStr := s[argStart:i]
		if i < len(s) {
			i++ // consume ')'
		}
		var args []string
		for _, a := range splitTopLevel(argStr, ',') {
			if a = strings.TrimSpace(a); a != "" {
				args = append(args, a)
			}
		}
		if name != "" {
			out = append(out, cssFunction{name: name, args: args})
		}
	}
	return out
}

// Resolve length-percentage stop positions against the actual gradient line,
// including double-position hard stops. Missing positions interpolate between
// their specified neighbors (CSS Images 3 color stop fixup).
func gradientStopsAt(tokens []string, ref float32) []qui.GradientStop {
	var stops []qui.GradientStop
	var specified []bool
	for _, tok := range tokens {
		fields := fieldsTopLevel(tok)
		if len(fields) == 0 {
			continue
		}
		c, ok := parseColor(fields[0])
		if !ok {
			continue
		}
		positions := fields[1:]
		if len(positions) == 0 {
			stops = append(stops, qui.GradientStop{Color: c})
			specified = append(specified, false)
			continue
		}
		for _, p := range positions[:min(2, len(positions))] {
			v, ok := parseLength(p, 16, ref)
			if !ok {
				continue
			}
			stops = append(stops, qui.GradientStop{Color: c, Offset: v / max(ref, 0.001)})
			specified = append(specified, true)
		}
	}
	if len(stops) < 2 {
		return stops
	}
	last := len(stops) - 1
	if !specified[0] {
		specified[0] = true
		stops[0].Offset = 0
	}
	if !specified[last] {
		specified[last] = true
		stops[last].Offset = 1
	}
	prev := 0
	for i := 1; i < len(stops); i++ {
		if !specified[i] {
			continue
		}
		stops[i].Offset = max(stops[i].Offset, stops[prev].Offset)
		for j := prev + 1; j < i; j++ {
			stops[j].Offset = stops[prev].Offset + (stops[i].Offset-stops[prev].Offset)*float32(j-prev)/float32(i-prev)
		}
		prev = i
	}
	return stops
}

// decomposed2D is a 2D matrix decomposed per css-transforms-1 §2D matrix
// decomposition (unmatrix): translate, scale, rotation angle (degrees) and
// the remaining 2×2 matrix.
type decomposed2D struct {
	tx, ty, sx, sy, angle float64
	m11, m12, m21, m22    float64
}

func decompose2D(m qui.Matrix) decomposed2D {
	// qui matrices are row-major (x' = A·x + B·y + TX): the CSS matrix(a,
	// b, c, d) the algorithm reads is a = A, b = C, c = B, d = D.
	r0 := [2]float64{float64(m.A), float64(m.C)}
	r1 := [2]float64{float64(m.B), float64(m.D)}
	d := decomposed2D{tx: float64(m.TX), ty: float64(m.TY)}
	d.sx = math.Hypot(r0[0], r0[1])
	d.sy = math.Hypot(r1[0], r1[1])
	if r0[0]*r1[1]-r0[1]*r1[0] < 0 {
		if r0[0] < r1[1] {
			d.sx = -d.sx
		} else {
			d.sy = -d.sy
		}
	}
	if d.sx != 0 {
		r0[0], r0[1] = r0[0]/d.sx, r0[1]/d.sx
	}
	if d.sy != 0 {
		r1[0], r1[1] = r1[0]/d.sy, r1[1]/d.sy
	}
	angle := math.Atan2(r0[1], r0[0])
	if angle != 0 {
		sn, cs := -r0[1], r0[0]
		m11, m12, m21, m22 := r0[0], r0[1], r1[0], r1[1]
		r0[0] = cs*m11 + sn*m21
		r0[1] = cs*m12 + sn*m22
		r1[0] = -sn*m11 + cs*m21
		r1[1] = -sn*m12 + cs*m22
	}
	d.m11, d.m12, d.m21, d.m22 = r0[0], r0[1], r1[0], r1[1]
	d.angle = angle * 180 / math.Pi
	return d
}

// interpolateMatrix2D interpolates two matrices through their
// decompositions (css-transforms-1 §interpolation of decomposed 2D
// matrix values).
func interpolateMatrix2D(a, b qui.Matrix, t float64) qui.Matrix {
	da, db := decompose2D(a), decompose2D(b)
	if da.sx < 0 && db.sy < 0 || da.sy < 0 && db.sx < 0 {
		da.sx, da.sy = -da.sx, -da.sy
		if da.angle < 0 {
			da.angle += 180
		} else {
			da.angle -= 180
		}
	}
	if da.angle == 0 {
		da.angle = 360
	}
	if db.angle == 0 {
		db.angle = 360
	}
	if math.Abs(da.angle-db.angle) > 180 {
		if da.angle > db.angle {
			da.angle -= 360
		} else {
			db.angle -= 360
		}
	}
	l := func(x, y float64) float64 { return x + (y-x)*t }
	r := decomposed2D{tx: l(da.tx, db.tx), ty: l(da.ty, db.ty), sx: l(da.sx, db.sx), sy: l(da.sy, db.sy),
		angle: l(da.angle, db.angle), m11: l(da.m11, db.m11), m12: l(da.m12, db.m12), m21: l(da.m21, db.m21), m22: l(da.m22, db.m22)}
	// Recompose: translate · rotate · m · scale.
	rad := r.angle * math.Pi / 180
	cs, sn := math.Cos(rad), math.Sin(rad)
	m11 := cs*r.m11 + sn*r.m21
	m12 := cs*r.m12 + sn*r.m22
	m21 := -sn*r.m11 + cs*r.m21
	m22 := -sn*r.m12 + cs*r.m22
	// Back from CSS (a, b, c, d) to qui's row-major layout.
	return qui.Matrix{
		A: float32(m11 * r.sx), C: float32(m12 * r.sx),
		B: float32(m21 * r.sy), D: float32(m22 * r.sy),
		TX: float32(r.tx), TY: float32(r.ty),
	}
}

// parseRadialPrefix reads a radial gradient's ending shape, size and
// position.
func (g *gradientSpec) parseRadialPrefix(fields []string) bool {
	shape := ""
	var lens []lenPct
	for i := 0; i < len(fields); i++ {
		f := strings.ToLower(fields[i])
		switch f {
		case "circle", "ellipse":
			if shape != "" {
				return false
			}
			shape = f
		case "closest-side", "closest-corner", "farthest-side", "farthest-corner":
			if g.sizeKeyword != "" || len(lens) > 0 {
				return false
			}
			g.sizeKeyword = f
		case "at":
			x, y, ok := parsePosition(lowerAll(fields[i+1:]), 16)
			if !ok {
				return false
			}
			g.centerX, g.centerY, g.hasCenter = x, y, true
			i = len(fields)
		default:
			l, ok := parseLenPct(f, 16)
			if !ok || g.sizeKeyword != "" {
				return false
			}
			lens = append(lens, l)
		}
	}
	switch len(lens) {
	case 0:
	case 1:
		if shape == "ellipse" || lens[0].pct != 0 {
			return false // one radius: a circle, never a percentage
		}
		shape = "circle"
		g.radiusX, g.radiusY = &lens[0], &lens[0]
	case 2:
		if shape == "circle" {
			return false
		}
		g.radiusX, g.radiusY = &lens[0], &lens[1]
	default:
		return false
	}
	g.circle = shape == "circle"
	return true
}

func lowerAll(fs []string) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = strings.ToLower(f)
	}
	return out
}

// radialSize resolves the ending shape's radii for a gradient centered at
// (cx, cy) in bounds (css-images-3 §3.2.2).
func (g *gradientSpec) radialSize(b qui.Rect, cx, cy float32) (float32, float32) {
	if g.radiusX != nil {
		return max(g.radiusX.resolve(b.W), 0), max(g.radiusY.resolve(b.H), 0)
	}
	l, r := absf(cx-b.X), absf(b.X+b.W-cx)
	t, bt := absf(cy-b.Y), absf(b.Y+b.H-cy)
	kw := g.sizeKeyword
	if kw == "" {
		kw = "farthest-corner"
	}
	sideX, sideY := min(l, r), min(t, bt)
	if kw == "farthest-side" || kw == "farthest-corner" {
		sideX, sideY = max(l, r), max(t, bt)
	}
	switch kw {
	case "closest-side", "farthest-side":
		if g.circle {
			if kw == "closest-side" {
				s := min(sideX, sideY)
				return s, s
			}
			s := max(sideX, sideY)
			return s, s
		}
		return sideX, sideY
	}
	// A corner: the nearest or farthest one.
	cornerX, cornerY := sideX, sideY
	if g.circle {
		d := float32(math.Hypot(float64(cornerX), float64(cornerY)))
		if kw == "closest-corner" {
			// The closest corner may not pair the closest sides.
			d = float32(math.Inf(1))
			for _, x := range []float32{l, r} {
				for _, y := range []float32{t, bt} {
					d = min(d, float32(math.Hypot(float64(x), float64(y))))
				}
			}
		} else {
			d = float32(math.Hypot(float64(max(l, r)), float64(max(t, bt))))
		}
		return d, d
	}
	// An ellipse through the corner with the closest-/farthest-side ratio.
	if sideY <= 0 {
		return cornerX, 0
	}
	ratio := sideX / sideY
	rx := float32(math.Sqrt(float64(cornerX*cornerX + ratio*ratio*cornerY*cornerY)))
	return rx, rx / max(ratio, 1e-6)
}

// ellipseRadialShader samples a circular gradient of radius rx with y
// stretched to an ellipse of vertical radius rx/yScale; repeating wraps
// the stop range.
type ellipseRadialShader struct {
	gradient  qui.RadialGradient
	yScale    float32
	repeating bool
}

func (s ellipseRadialShader) ColorAt(x, y float32) qui.Color {
	g := s.gradient
	c := g.Center
	y = c.Y + (y-c.Y)*s.yScale
	if !s.repeating || g.Radius <= 0 {
		return g.ColorAt(x, y)
	}
	first, last := g.Stops[0].Offset, g.Stops[len(g.Stops)-1].Offset
	period := last - first
	if period <= 0 {
		return g.Stops[len(g.Stops)-1].Color
	}
	d := float32(math.Hypot(float64(x-c.X), float64(y-c.Y))) / g.Radius
	d = first + float32(math.Mod(float64(d-first), float64(period)))
	if d < first {
		d += period
	}
	return g.ColorAt(c.X+d*g.Radius, c.Y)
}
