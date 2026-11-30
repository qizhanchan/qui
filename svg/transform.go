package svg

import (
	"math"
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

type affine = vraster.Affine

var identity = vraster.Identity

// fmtNum prints a number the way SVG markup writes it.
func fmtNum(v float32) string { return strconv.FormatFloat(float64(v), 'f', -1, 32) }

// parseTransform parses a transform list. css selects the CSS grammar
// (units on lengths and angles, commas between arguments) over the SVG
// attribute one (unitless numbers, rotate(a cx cy)). A list in error is
// ignored as a whole (ok false).
func parseTransform(s string, css bool) (affine, bool) {
	s = strings.TrimSpace(s)
	m := identity
	if s == "" || s == "none" {
		return m, s != "" || !css
	}
	for len(s) > 0 {
		s = strings.TrimLeft(s, " \t\r\n,")
		if s == "" {
			break
		}
		open := strings.IndexByte(s, '(')
		if open < 0 {
			return identity, false
		}
		name := strings.TrimSpace(s[:open])
		end := strings.IndexByte(s[open:], ')')
		if end < 0 {
			return identity, false
		}
		args := s[open+1 : open+end]
		s = s[open+end+1:]
		t, ok := transformFunc(strings.ToLower(name), args, css)
		if !ok {
			return identity, false
		}
		m = m.Mul(t)
	}
	return m, true
}

func transformFunc(name, args string, css bool) (affine, bool) {
	parts := splitList(args)
	nums := make([]float64, len(parts))
	for i, p := range parts {
		v, ok := transformArg(p, name, css)
		if !ok {
			return identity, false
		}
		nums[i] = v
	}
	n := len(nums)
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	switch name {
	case "matrix":
		if n != 6 {
			return identity, false
		}
		return affine{A: nums[0], B: nums[1], C: nums[2], D: nums[3], E: nums[4], F: nums[5]}, true
	case "translate":
		switch n {
		case 1:
			return vraster.Translate(nums[0], 0), true
		case 2:
			return vraster.Translate(nums[0], nums[1]), true
		}
	case "translatex":
		if n == 1 && css {
			return vraster.Translate(nums[0], 0), true
		}
	case "translatey":
		if n == 1 && css {
			return vraster.Translate(0, nums[0]), true
		}
	case "scale":
		switch n {
		case 1:
			return vraster.ScaleXY(nums[0], nums[0]), true
		case 2:
			return vraster.ScaleXY(nums[0], nums[1]), true
		}
	case "scalex":
		if n == 1 && css {
			return vraster.ScaleXY(nums[0], 1), true
		}
	case "scaley":
		if n == 1 && css {
			return vraster.ScaleXY(1, nums[0]), true
		}
	case "rotate":
		switch n {
		case 1:
			return vraster.Rotate(rad(nums[0])), true
		case 3:
			if css {
				return identity, false
			}
			return vraster.Translate(nums[1], nums[2]).Mul(vraster.Rotate(rad(nums[0]))).Mul(vraster.Translate(-nums[1], -nums[2])), true
		}
	case "skewx":
		if n == 1 {
			return affine{A: 1, D: 1, C: math.Tan(rad(nums[0]))}, true
		}
	case "skewy":
		if n == 1 {
			return affine{A: 1, D: 1, B: math.Tan(rad(nums[0]))}, true
		}
	case "skew":
		if css && (n == 1 || n == 2) {
			ty := 0.0
			if n == 2 {
				ty = nums[1]
			}
			return affine{A: 1, D: 1, C: math.Tan(rad(nums[0])), B: math.Tan(rad(ty))}, true
		}
	}
	return identity, false
}

// transformArg reads one argument: in CSS, angles take deg/rad/grad/turn
// and lengths px (unitless 0 allowed); in the attribute, plain numbers.
func transformArg(p, fn string, css bool) (float64, bool) {
	if !css {
		return parseNumber(p)
	}
	i := numberPrefix(p)
	if i == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(p[:i], 64)
	if err != nil {
		return 0, false
	}
	u := strings.ToLower(p[i:])
	switch fn {
	case "rotate", "skew", "skewx", "skewy":
		switch u {
		case "deg":
			return v, true
		case "rad":
			return v * 180 / math.Pi, true
		case "grad":
			return v * 0.9, true
		case "turn":
			return v * 360, true
		case "":
			return v, v == 0
		}
		return 0, false
	case "translate", "translatex", "translatey":
		switch u {
		case "px", "":
			return v, u == "px" || v == 0
		}
		if l, ok := parseLength(p); ok && l.u != uPercent && l.u != uEm && l.u != uEx {
			c := lengthCtx{}
			return c.resolve(l, axisX), true
		}
		return 0, false
	}
	if u != "" {
		if u == "%" && (fn == "scale" || fn == "scalex" || fn == "scaley") {
			return v / 100, true
		}
		return 0, false
	}
	return v, true
}

// toAffine32 converts for qui APIs.
func affineIsIdentity(m affine) bool { return m == identity }
