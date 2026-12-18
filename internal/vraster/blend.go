package vraster

import "math"

// BlendMode is a separable or non-separable blend mode of Compositing and
// Blending 1, composited source-over.
type BlendMode uint8

const (
	BlendNormal BlendMode = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
	BlendPlusLighter
)

// BlendByName maps a CSS mix-blend-mode keyword.
func BlendByName(name string) (BlendMode, bool) {
	m, ok := map[string]BlendMode{"normal": BlendNormal, "multiply": BlendMultiply, "screen": BlendScreen,
		"overlay": BlendOverlay, "darken": BlendDarken, "lighten": BlendLighten, "color-dodge": BlendColorDodge,
		"color-burn": BlendColorBurn, "hard-light": BlendHardLight, "soft-light": BlendSoftLight,
		"difference": BlendDifference, "exclusion": BlendExclusion, "hue": BlendHue, "saturation": BlendSaturation,
		"color": BlendColor, "luminosity": BlendLuminosity, "plus-lighter": BlendPlusLighter}[name]
	return m, ok
}

// BlendPixel composites premultiplied source s over premultiplied backdrop
// d with mode, all components in [0,1].
func BlendPixel(mode BlendMode, s, d [4]float32) [4]float32 { return blendPixel(mode, s, d) }

func blendPixel(mode BlendMode, s, d [4]float32) [4]float32 {
	as, ab := s[3], d[3]
	if mode == BlendPlusLighter {
		return [4]float32{min(1, s[0]+d[0]), min(1, s[1]+d[1]), min(1, s[2]+d[2]), min(1, as+ab)}
	}
	var cs, cb [3]float32
	for i := 0; i < 3; i++ {
		if as > 0 {
			cs[i] = s[i] / as
		}
		if ab > 0 {
			cb[i] = d[i] / ab
		}
	}
	b := blendColors(mode, cs, cb)
	var out [4]float32
	for i := 0; i < 3; i++ {
		out[i] = (1-ab)*s[i] + (1-as)*d[i] + as*ab*b[i]
	}
	out[3] = as + ab - as*ab
	return out
}

func blendColors(mode BlendMode, s, b [3]float32) [3]float32 {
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
		if cs > cb {
			return cs - cb
		}
		return cb - cs
	case BlendExclusion:
		return cs + cb - 2*cs*cb
	}
	return cs
}

func lum(c [3]float32) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func clipColor(c [3]float32) [3]float32 {
	l := lum(c)
	n := min(c[0], c[1], c[2])
	x := max(c[0], c[1], c[2])
	for i := range c {
		if n < 0 {
			c[i] = l + (c[i]-l)*l/(l-n)
		}
		if x > 1 {
			c[i] = l + (c[i]-l)*(1-l)/(x-l)
		}
	}
	return c
}

func setLum(c [3]float32, l float32) [3]float32 {
	d := l - lum(c)
	return clipColor([3]float32{c[0] + d, c[1] + d, c[2] + d})
}

func sat(c [3]float32) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func setSat(c [3]float32, s float32) [3]float32 {
	imax, imin := 0, 0
	for i := 1; i < 3; i++ {
		if c[i] > c[imax] {
			imax = i
		}
		if c[i] < c[imin] {
			imin = i
		}
	}
	if imax == imin {
		return [3]float32{}
	}
	imid := 3 - imax - imin
	var out [3]float32
	out[imid] = (c[imid] - c[imin]) * s / (c[imax] - c[imin])
	out[imax] = s
	return out
}
