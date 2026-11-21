package htmlcss

import (
	"math"

	"github.com/qizhanchan/qui/htmlcss/internal/cssmath"
)

// The math functions are evaluated by internal/cssmath; these wrappers
// read them as the engine's lengths and numbers.

func isMathFunction(name string) bool { return cssmath.IsMathFunction(name) }

func evalMathValue(s string, env cssmath.Env) (cssmath.Value, bool) {
	return cssmath.EvalString(s, env)
}

// mathLength evaluates a math function as a <length-percentage> in px,
// percentages against pctRef.
func mathLength(s string, fontSize, pctRef float32) (float32, bool) {
	v, ok := evalMathValue(s, cssmath.Env{Em: float64(fontSize), PctBase: float64(pctRef)})
	if !ok {
		return 0, false
	}
	switch v.T {
	case cssmath.Length:
		px := v.A + v.B/100*float64(pctRef)
		return finiteCalc(px), true
	case cssmath.Number:
		// A bare number: calc(0) is a zero length; callers reading a
		// <number> use parseNumber.
		return finiteCalc(v.A), true
	}
	return 0, false
}

// finiteCalc clamps a math result to the range a used value can take
// (css-values-4 §10.9: infinity clamps to the largest value, NaN is 0).
func finiteCalc(f float64) float32 {
	switch {
	case math.IsNaN(f):
		return 0
	case f > math.MaxFloat32/2:
		return math.MaxFloat32 / 2
	case f < -math.MaxFloat32/2:
		return -math.MaxFloat32 / 2
	}
	return float32(f)
}

// mathLengthPct evaluates a math function as px + a fraction of an
// unknown percentage basis.
func mathLengthPct(s string, fontSize float32) (px, frac float32, hasPct, ok bool) {
	v, ok := evalMathValue(s, cssmath.Env{Em: float64(fontSize), PctBase: -1})
	if !ok || v.T != cssmath.Length && !(v.IsNumber() && v.A == 0) {
		return 0, 0, false, false
	}
	return finiteCalc(v.A), float32(v.B / 100), v.Pct, true
}
