package gfx

import "math"

// BlendModeByName maps a CSS <blend-mode> keyword to its BlendMode;
// false for an unknown name.
func BlendModeByName(name string) (BlendMode, bool) {
	m, ok := map[string]BlendMode{"normal": BlendSrcOver, "multiply": BlendMultiply, "screen": BlendScreen,
		"overlay": BlendOverlay, "darken": BlendDarken, "lighten": BlendLighten, "color-dodge": BlendColorDodge,
		"color-burn": BlendColorBurn, "hard-light": BlendHardLight, "soft-light": BlendSoftLight,
		"difference": BlendDifference, "exclusion": BlendExclusion, "hue": BlendHue, "saturation": BlendSaturation,
		"color": BlendColor, "luminosity": BlendLuminosity, "plus-lighter": BlendPlus}[name]
	return m, ok
}

// BlendColors blends unpremultiplied source color s over backdrop b with
// the CSS blend function of mode (compositing-1 §5.3), the result before
// compositing; SrcOver returns s.
func BlendColors(mode BlendMode, s, b [3]float32) [3]float32 {
	switch mode {
	case BlendHue:
		return setLum(setSat(s, sat(b)), lum(b))
	case BlendSaturation:
		return setLum(setSat(b, sat(s)), lum(b))
	case BlendColor:
		return setLum(s, lum(b))
	case BlendLuminosity:
		return setLum(b, lum(s))
	}
	var out [3]float32
	for i := range out {
		out[i] = blendChannel(mode, s[i], b[i])
	}
	return out
}

func blendChannel(mode BlendMode, cs, cb float32) float32 {
	switch mode {
	case BlendMultiply:
		return cs * cb
	case BlendScreen:
		return cs + cb - cs*cb
	case BlendOverlay:
		return blendChannel(BlendHardLight, cb, cs)
	case BlendDarken:
		return min(cs, cb)
	case BlendLighten:
		return max(cs, cb)
	case BlendColorDodge:
		switch {
		case cb == 0:
			return 0
		case cs >= 1:
			return 1
		}
		return min(1, cb/(1-cs))
	case BlendColorBurn:
		switch {
		case cb >= 1:
			return 1
		case cs <= 0:
			return 0
		}
		return 1 - min(1, (1-cb)/cs)
	case BlendHardLight:
		if cs <= 0.5 {
			return cb * 2 * cs
		}
		return blendChannel(BlendScreen, 2*cs-1, cb)
	case BlendSoftLight:
		if cs <= 0.5 {
			return cb - (1-2*cs)*cb*(1-cb)
		}
		var d float32
		if cb <= 0.25 {
			d = ((16*cb-12)*cb + 4) * cb
		} else {
			d = float32(math.Sqrt(float64(cb)))
		}
		return cb + (2*cs-1)*(d-cb)
	case BlendDifference:
		return float32(math.Abs(float64(cs - cb)))
	case BlendExclusion:
		return cs + cb - 2*cs*cb
	case BlendPlus:
		return min(1, cs+cb)
	}
	return cs
}

func lum(c [3]float32) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func clipColor(c [3]float32) [3]float32 {
	l := lum(c)
	n := min(c[0], min(c[1], c[2]))
	x := max(c[0], max(c[1], c[2]))
	for i := range c {
		if n < 0 && l-n != 0 {
			c[i] = l + (c[i]-l)*l/(l-n)
		}
		if x > 1 && x-l != 0 {
			c[i] = l + (c[i]-l)*(1-l)/(x-l)
		}
	}
	return c
}

func setLum(c [3]float32, l float32) [3]float32 {
	d := l - lum(c)
	return clipColor([3]float32{c[0] + d, c[1] + d, c[2] + d})
}

func sat(c [3]float32) float32 {
	return max(c[0], max(c[1], c[2])) - min(c[0], min(c[1], c[2]))
}

func setSat(c [3]float32, s float32) [3]float32 {
	mx := max(c[0], max(c[1], c[2]))
	mn := min(c[0], min(c[1], c[2]))
	var out [3]float32
	if mx > mn {
		for i := range c {
			out[i] = (c[i] - mn) * s / (mx - mn)
		}
	}
	return out
}
