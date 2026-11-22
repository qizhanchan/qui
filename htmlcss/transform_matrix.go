package htmlcss

import (
	"math"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// The resolved value of transform (cssom-1 §resolved values,
// css-transforms-2 §serialization): the transform list multiplied into one
// matrix, written as matrix() when it is 2D and matrix3d() otherwise.

// mat4 is a column-major 4×4 matrix as CSS writes matrix3d(): m[c*4+r].
type mat4 [16]float64

func identity4() mat4 { return mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} }

// mul returns a·b (b applied first to a point).
func (a mat4) mul(b mat4) mat4 {
	var o mat4
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			var s float64
			for k := 0; k < 4; k++ {
				s += a[k*4+r] * b[c*4+k]
			}
			o[c*4+r] = s
		}
	}
	return o
}

func (m mat4) is2D() bool {
	return m[2] == 0 && m[3] == 0 && m[6] == 0 && m[7] == 0 && m[8] == 0 && m[9] == 0 &&
		m[10] == 1 && m[11] == 0 && m[14] == 0 && m[15] == 1
}

// ResolvedTransform is transform's resolved value for a box of size w×h
// with font size em: "none", matrix(...) or matrix3d(...); false when the
// list holds something this does not model.
func ResolvedTransform(v string, w, h, em float64) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return "none", true
	}
	m := identity4()
	for _, c := range nonWS(csssyntax.ParseComponentValues(v)) {
		if c.Type != csssyntax.Function {
			return "", false
		}
		f, ok := transformFunctionMatrix(&c, w, h, em)
		if !ok {
			return "", false
		}
		m = m.mul(f)
	}
	num := func(f float64) string {
		if math.Abs(f) < 1e-12 {
			f = 0
		}
		return fmtNum(math.Round(f*1e6) / 1e6)
	}
	var parts []string
	if m.is2D() {
		for _, i := range []int{0, 1, 4, 5, 12, 13} {
			parts = append(parts, num(m[i]))
		}
		return "matrix(" + strings.Join(parts, ", ") + ")", true
	}
	for _, f := range m {
		parts = append(parts, num(f))
	}
	return "matrix3d(" + strings.Join(parts, ", ") + ")", true
}

func transformFunctionMatrix(c *csssyntax.ComponentValue, w, h, em float64) (mat4, bool) {
	var args [][]csssyntax.ComponentValue
	for _, g := range splitCommas(c.Children) {
		args = append(args, nonWS(g))
	}
	if len(args) == 1 && len(args[0]) == 0 {
		args = nil
	}
	// A space-separated argument list (none) is one argument.
	val := func(i int, base float64, kind string) (float64, bool) {
		if i >= len(args) || len(args[i]) != 1 {
			return 0, false
		}
		return transformArg(&args[i][0], base, kind, em)
	}
	opt := func(i int, base float64, kind string, def float64) (float64, bool) {
		if i >= len(args) {
			return def, true
		}
		return val(i, base, kind)
	}
	m := identity4()
	name := strings.ToLower(c.Value)
	switch name {
	case "matrix":
		if len(args) != 6 {
			return m, false
		}
		var n [6]float64
		for i := range n {
			f, ok := val(i, 0, "number")
			if !ok {
				return m, false
			}
			n[i] = f
		}
		m[0], m[1], m[4], m[5], m[12], m[13] = n[0], n[1], n[2], n[3], n[4], n[5]
	case "matrix3d":
		if len(args) != 16 {
			return m, false
		}
		for i := range m {
			f, ok := val(i, 0, "number")
			if !ok {
				return m, false
			}
			m[i] = f
		}
	case "translate", "translatex", "translatey", "translatez", "translate3d":
		var x, y, z float64
		var ok1, ok2, ok3 = true, true, true
		switch name {
		case "translate":
			x, ok1 = val(0, w, "length")
			y, ok2 = opt(1, h, "length", 0)
		case "translatex":
			x, ok1 = val(0, w, "length")
		case "translatey":
			y, ok1 = val(0, h, "length")
		case "translatez":
			z, ok1 = val(0, -1, "length")
		case "translate3d":
			x, ok1 = val(0, w, "length")
			y, ok2 = val(1, h, "length")
			z, ok3 = val(2, -1, "length")
		}
		if !ok1 || !ok2 || !ok3 {
			return m, false
		}
		m[12], m[13], m[14] = x, y, z
	case "scale", "scalex", "scaley", "scalez", "scale3d":
		x, y, z := 1.0, 1.0, 1.0
		var ok1, ok2, ok3 = true, true, true
		switch name {
		case "scale":
			x, ok1 = val(0, 0, "number")
			y, ok2 = opt(1, 0, "number", x)
		case "scalex":
			x, ok1 = val(0, 0, "number")
		case "scaley":
			y, ok1 = val(0, 0, "number")
		case "scalez":
			z, ok1 = val(0, 0, "number")
		case "scale3d":
			x, ok1 = val(0, 0, "number")
			y, ok2 = val(1, 0, "number")
			z, ok3 = val(2, 0, "number")
		}
		if !ok1 || !ok2 || !ok3 {
			return m, false
		}
		m[0], m[5], m[10] = x, y, z
	case "rotate", "rotatez", "rotatex", "rotatey", "rotate3d":
		ax, ay, az := 0.0, 0.0, 1.0
		ai := 0
		switch name {
		case "rotatex":
			ax, az = 1, 0
		case "rotatey":
			ay, az = 1, 0
		case "rotate3d":
			var ok [3]bool
			ax, ok[0] = val(0, 0, "number")
			ay, ok[1] = val(1, 0, "number")
			az, ok[2] = val(2, 0, "number")
			if !ok[0] || !ok[1] || !ok[2] {
				return m, false
			}
			ai = 3
		}
		a, ok := val(ai, 0, "angle")
		if !ok {
			return m, false
		}
		return rotation4(ax, ay, az, a), true
	case "skew", "skewx", "skewy":
		var ax, ay float64
		var ok1, ok2 = true, true
		switch name {
		case "skew":
			ax, ok1 = val(0, 0, "angle")
			ay, ok2 = opt(1, 0, "angle", 0)
		case "skewx":
			ax, ok1 = val(0, 0, "angle")
		case "skewy":
			ay, ok1 = val(0, 0, "angle")
		}
		if !ok1 || !ok2 {
			return m, false
		}
		m[4], m[1] = math.Tan(ax), math.Tan(ay)
	case "perspective":
		if len(args) == 1 && len(args[0]) == 1 && args[0][0].IsIdent("none") {
			return m, true
		}
		d, ok := val(0, -1, "length")
		if !ok || d < 0 {
			return m, false
		}
		if d < 1 {
			d = 1 // css-transforms-2: clamped to 1px
		}
		m[11] = -1 / d
	default:
		return m, false
	}
	return m, true
}

// rotation4 is the rotation by a radians around (x, y, z)
// (css-transforms-2 §rotate3d).
func rotation4(x, y, z, a float64) mat4 {
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 {
		return identity4()
	}
	x, y, z = x/l, y/l, z/l
	s, c := math.Sin(a), math.Cos(a)
	t := 1 - c
	return mat4{
		t*x*x + c, t*x*y + s*z, t*x*z - s*y, 0,
		t*x*y - s*z, t*y*y + c, t*y*z + s*x, 0,
		t*x*z + s*y, t*y*z - s*x, t*z*z + c, 0,
		0, 0, 0, 1,
	}
}

// transformArg reads one argument: a number (a percentage as its
// fraction), an angle in radians, or a length in px (a percentage of
// base when base >= 0).
func transformArg(c *csssyntax.ComponentValue, base float64, kind string, em float64) (float64, bool) {
	switch c.Type {
	case csssyntax.Number:
		if kind == "number" || c.Num == 0 {
			return c.Num, true
		}
	case csssyntax.Percentage:
		switch {
		case kind == "number":
			return c.Num / 100, true
		case kind == "length" && base >= 0:
			return c.Num / 100 * base, true
		}
	case csssyntax.Dimension:
		u := strings.ToLower(c.Unit())
		switch kind {
		case "angle":
			if d, ok := angleDegrees(fmtNum(c.Num) + u); ok {
				return d * math.Pi / 180, true
			}
		case "length":
			switch u {
			case "px":
				return c.Num, true
			case "em":
				return c.Num * em, true
			}
			if px, ok := absoluteLengthPx(c.Num, u); ok {
				return px, true
			}
		}
	case csssyntax.Function:
		if !cssmath.IsMathFunction(strings.ToLower(c.Value)) {
			return 0, false
		}
		v, ok := cssmath.Eval(c, cssmath.Env{Em: em, PctBase: base})
		if !ok {
			return 0, false
		}
		switch kind {
		case "number":
			if v.IsNumber() {
				return v.A, true
			}
		case "angle":
			if v.T == cssmath.Angle {
				return v.A * math.Pi / 180, true
			}
		case "length":
			if v.T == cssmath.Length {
				r := v.A
				if v.B != 0 && base >= 0 {
					r += v.B / 100 * base
				}
				return r, true
			}
		}
	}
	return 0, false
}

func absoluteLengthPx(n float64, unit string) (float64, bool) {
	switch unit {
	case "in":
		return n * 96, true
	case "cm":
		return n * 96 / 2.54, true
	case "mm":
		return n * 96 / 25.4, true
	case "q":
		return n * 96 / 101.6, true
	case "pt":
		return n * 4 / 3, true
	case "pc":
		return n * 16, true
	}
	return 0, false
}
