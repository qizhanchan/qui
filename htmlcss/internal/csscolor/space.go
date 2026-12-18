// Package csscolor parses CSS colors (css-color-4, css-color-5) on
// css-syntax tokens and converts between the CSS color spaces. A parsed
// color keeps what can only be resolved where it is used — currentcolor,
// light-dark(), system colors, and color-mix() / relative colors built on
// them — the way Blink's StyleColor does, so an inherited value follows
// the element that uses it.
package csscolor

import "math"

// Space is a CSS color space (css-color-4 §10, plus the hsl / hwb polar
// forms of sRGB).
type Space uint8

const (
	SRGB Space = iota
	SRGBLinear
	DisplayP3
	A98RGB
	ProPhotoRGB
	Rec2020
	XYZD50
	XYZD65
	Lab
	LCH
	OKLab
	OKLCH
	HSL
	HWB
)

var spaceNames = map[string]Space{
	"srgb": SRGB, "srgb-linear": SRGBLinear, "display-p3": DisplayP3,
	"a98-rgb": A98RGB, "prophoto-rgb": ProPhotoRGB, "rec2020": Rec2020,
	"xyz-d50": XYZD50, "xyz-d65": XYZD65, "xyz": XYZD65,
	"lab": Lab, "lch": LCH, "oklab": OKLab, "oklch": OKLCH,
	"hsl": HSL, "hwb": HWB,
}

// polar reports a space with a hue channel and its index.
func (s Space) polar() (int, bool) {
	switch s {
	case HSL, HWB:
		return 0, true
	case LCH, OKLCH:
		return 2, true
	}
	return 0, false
}

// Color is an absolute color: three channels in Space, alpha in [0, 1],
// and which components are `none` (missing, css-color-4 §4.4).
type Color struct {
	Space Space
	C     [3]float64
	Alpha float64
	None  [4]bool // C[0..2], alpha
}

// toXYZ converts a color to CIE XYZ D65.
func toXYZ(c Color) [3]float64 {
	v := c.C
	for i := range v {
		if c.None[i] {
			v[i] = 0
		}
	}
	switch c.Space {
	case SRGB:
		return mul(srgbToXYZ, lin3(v, srgbToLinear))
	case HSL:
		return mul(srgbToXYZ, lin3(hslToSRGB(v), srgbToLinear))
	case HWB:
		return mul(srgbToXYZ, lin3(hwbToSRGB(v), srgbToLinear))
	case SRGBLinear:
		return mul(srgbToXYZ, v)
	case DisplayP3:
		return mul(p3ToXYZ, lin3(v, srgbToLinear))
	case A98RGB:
		return mul(a98ToXYZ, lin3(v, a98ToLinear))
	case ProPhotoRGB:
		return mul(d50ToD65, mul(prophotoToXYZ, lin3(v, prophotoToLinear)))
	case Rec2020:
		return mul(rec2020ToXYZ, lin3(v, rec2020ToLinear))
	case XYZD50:
		return mul(d50ToD65, v)
	case XYZD65:
		return v
	case Lab:
		return mul(d50ToD65, labToXYZD50(v))
	case LCH:
		return mul(d50ToD65, labToXYZD50(polarToRect(v)))
	case OKLab:
		return oklabToXYZ(v)
	case OKLCH:
		return oklabToXYZ(polarToRect(v))
	}
	return v
}

// fromXYZ converts CIE XYZ D65 to channels in space s.
func fromXYZ(x [3]float64, s Space) [3]float64 {
	switch s {
	case SRGB:
		return lin3(mul(xyzToSRGB, x), srgbFromLinear)
	case HSL:
		return srgbToHSL(lin3(mul(xyzToSRGB, x), srgbFromLinear))
	case HWB:
		return srgbToHWB(lin3(mul(xyzToSRGB, x), srgbFromLinear))
	case SRGBLinear:
		return mul(xyzToSRGB, x)
	case DisplayP3:
		return lin3(mul(xyzToP3, x), srgbFromLinear)
	case A98RGB:
		return lin3(mul(xyzToA98, x), a98FromLinear)
	case ProPhotoRGB:
		return lin3(mul(xyzToProphoto, mul(d65ToD50, x)), prophotoFromLinear)
	case Rec2020:
		return lin3(mul(xyzToRec2020, x), rec2020FromLinear)
	case XYZD50:
		return mul(d65ToD50, x)
	case XYZD65:
		return x
	case Lab:
		return xyzD50ToLab(mul(d65ToD50, x))
	case LCH:
		return rectToPolar(xyzD50ToLab(mul(d65ToD50, x)))
	case OKLab:
		return xyzToOKLab(x)
	case OKLCH:
		return rectToPolar(xyzToOKLab(x))
	}
	return x
}

// Convert converts a color to space s. Components missing in the source
// stay missing when the destination has an analogous component (§4.4.1).
func (c Color) Convert(s Space) Color {
	if c.Space == s {
		return c
	}
	out := Color{Space: s, C: fromXYZ(toXYZ(c), s), Alpha: c.Alpha, None: [4]bool{3: c.None[3]}}
	for i := 0; i < 3; i++ {
		if c.None[i] {
			if j, ok := analogous(c.Space, i, s); ok {
				out.None[j] = true
			}
		}
	}
	// An achromatic color has a powerless hue (§4.4.1 / §9.3).
	if h, ok := s.polar(); ok {
		chroma := out.C[1]
		if s == HWB {
			chroma = 1 - out.C[1]/100 - out.C[2]/100
		}
		if math.Abs(chroma) < 1e-6 || s == LCH && chroma < 0.0015 || s == OKLCH && chroma < 0.000004 {
			out.None[h] = true
		}
	}
	return out
}

// analogous maps component i of space a to the analogous component of b
// (css-color-4 §12.2: reds, greens, blues, lightness, colorfulness, hue,
// opponent a / b).
func analogous(a Space, i int, b Space) (int, bool) {
	cat := func(s Space, i int) string {
		switch s {
		case SRGB, SRGBLinear, DisplayP3, A98RGB, ProPhotoRGB, Rec2020:
			return [...]string{"r", "g", "b"}[i]
		case XYZD50, XYZD65:
			return [...]string{"x", "y", "z"}[i]
		case Lab, OKLab:
			return [...]string{"L", "a", "b2"}[i]
		case LCH, OKLCH:
			return [...]string{"L", "C", "H"}[i]
		case HSL:
			return [...]string{"H", "C", "L"}[i]
		case HWB:
			return [...]string{"H", "w", "bk"}[i]
		}
		return ""
	}
	want := cat(a, i)
	for j := 0; j < 3; j++ {
		if cat(b, j) == want {
			return j, true
		}
	}
	return 0, false
}

// SRGBA returns the color in sRGB, components clipped to [0, 1] (Chrome
// draws an out-of-gamut color clipped to the destination gamut).
func (c Color) SRGBA() (r, g, b, a float64) {
	s := c
	if s.Space != SRGB {
		s = c.Convert(SRGB)
	}
	for i := range s.C {
		if s.None[i] {
			s.C[i] = 0
		}
	}
	a = c.Alpha
	if c.None[3] {
		a = 0
	}
	return clip01(s.C[0]), clip01(s.C[1]), clip01(s.C[2]), clip01(a)
}

func clip01(v float64) float64 {
	switch {
	case math.IsNaN(v), v < 0:
		return 0
	case v > 1:
		return 1
	}
	return v
}

// --- transfer functions ---

func lin3(v [3]float64, f func(float64) float64) [3]float64 {
	return [3]float64{f(v[0]), f(v[1]), f(v[2])}
}

func srgbToLinear(c float64) float64 {
	a := math.Abs(c)
	if a <= 0.04045 {
		return c / 12.92
	}
	return math.Copysign(math.Pow((a+0.055)/1.055, 2.4), c)
}

func srgbFromLinear(c float64) float64 {
	a := math.Abs(c)
	if a > 0.0031308 {
		return math.Copysign(1.055*math.Pow(a, 1/2.4)-0.055, c)
	}
	return 12.92 * c
}

func a98ToLinear(c float64) float64   { return math.Copysign(math.Pow(math.Abs(c), 563.0/256), c) }
func a98FromLinear(c float64) float64 { return math.Copysign(math.Pow(math.Abs(c), 256.0/563), c) }

func prophotoToLinear(c float64) float64 {
	a := math.Abs(c)
	if a <= 16.0/512 {
		return c / 16
	}
	return math.Copysign(math.Pow(a, 1.8), c)
}

func prophotoFromLinear(c float64) float64 {
	a := math.Abs(c)
	if a >= 1.0/512 {
		return math.Copysign(math.Pow(a, 1/1.8), c)
	}
	return 16 * c
}

const rec2020Alpha, rec2020Beta = 1.09929682680944, 0.018053968510807

func rec2020ToLinear(c float64) float64 {
	a := math.Abs(c)
	if a < rec2020Beta*4.5 {
		return c / 4.5
	}
	return math.Copysign(math.Pow((a+rec2020Alpha-1)/rec2020Alpha, 1/0.45), c)
}

func rec2020FromLinear(c float64) float64 {
	a := math.Abs(c)
	if a > rec2020Beta {
		return math.Copysign(rec2020Alpha*math.Pow(a, 0.45)-(rec2020Alpha-1), c)
	}
	return 4.5 * c
}

// --- matrices (css-color-4 §18, sample code) ---

type mat [3][3]float64

func mul(m mat, v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

var (
	srgbToXYZ = mat{
		{506752.0 / 1228815, 87881.0 / 245763, 12673.0 / 70218},
		{87098.0 / 409605, 175762.0 / 245763, 12673.0 / 175545},
		{7918.0 / 409605, 87881.0 / 737289, 1001167.0 / 1053270},
	}
	xyzToSRGB = mat{
		{12831.0 / 3959, -329.0 / 214, -1974.0 / 3959},
		{-851781.0 / 878810, 1648619.0 / 878810, 36519.0 / 878810},
		{705.0 / 12673, -2585.0 / 12673, 705.0 / 667},
	}
	p3ToXYZ = mat{
		{608311.0 / 1250200, 189793.0 / 714400, 198249.0 / 1000160},
		{35783.0 / 156275, 247089.0 / 357200, 198249.0 / 2500400},
		{0, 32229.0 / 714400, 5220557.0 / 5000800},
	}
	xyzToP3 = mat{
		{446124.0 / 178915, -333277.0 / 357830, -72051.0 / 178915},
		{-14852.0 / 17905, 63121.0 / 35810, 423.0 / 17905},
		{11844.0 / 330415, -50337.0 / 660830, 316169.0 / 330415},
	}
	a98ToXYZ = mat{
		{573536.0 / 994567, 263643.0 / 1420810, 187206.0 / 994567},
		{591459.0 / 1989134, 6239551.0 / 9945670, 374412.0 / 4972835},
		{53769.0 / 1989134, 351524.0 / 4972835, 4929758.0 / 4972835},
	}
	xyzToA98 = mat{
		{1829569.0 / 896150, -506331.0 / 896150, -308931.0 / 896150},
		{-851781.0 / 878810, 1648619.0 / 878810, 36519.0 / 878810},
		{16779.0 / 1248040, -147721.0 / 1248040, 1266979.0 / 1248040},
	}
	prophotoToXYZ = mat{
		{0.79776664490064230, 0.13518129740053308, 0.03134773412839220},
		{0.28807482881940130, 0.71183523424187300, 0.00008993693872564},
		{0, 0, 0.82510460251046020},
	}
	xyzToProphoto = mat{
		{1.34578688164715830, -0.25557208737979464, -0.05110186497554526},
		{-0.54463070512490190, 1.50824774284514680, 0.02052744743642139},
		{0, 0, 1.21196754563894520},
	}
	rec2020ToXYZ = mat{
		{63426534.0 / 99577255, 20160776.0 / 139408157, 47086771.0 / 278816314},
		{26158966.0 / 99577255, 472592308.0 / 697040785, 8267143.0 / 139408157},
		{0, 19567812.0 / 697040785, 295819943.0 / 278816314},
	}
	xyzToRec2020 = mat{
		{30757411.0 / 17917100, -6372589.0 / 17917100, -4539589.0 / 17917100},
		{-19765991.0 / 29648200, 47925759.0 / 29648200, 467509.0 / 29648200},
		{792561.0 / 44930125, -1921689.0 / 44930125, 42328811.0 / 44930125},
	}
	// Bradford chromatic adaptation.
	d65ToD50 = mat{
		{1.0479297925449969, 0.022946870601609652, -0.05019226628920524},
		{0.02962780877005599, 0.9904344267538799, -0.017073799063418826},
		{-0.009243040646204504, 0.015055191490298152, 0.7518742814281371},
	}
	d50ToD65 = mat{
		{0.955473421488075, -0.02309845494876471, 0.06325924320057072},
		{-0.0283697093338637, 1.0099953980813041, 0.021041441191917323},
		{0.012314014864481998, -0.020507649298898964, 1.330365926242124},
	}
)

// --- Lab / LCH / OKLab ---

var d50White = [3]float64{0.3457 / 0.3585, 1, (1 - 0.3457 - 0.3585) / 0.3585}

const labE, labK = 216.0 / 24389, 24389.0 / 27

func labToXYZD50(lab [3]float64) [3]float64 {
	f1 := (lab[0] + 16) / 116
	f0 := lab[1]/500 + f1
	f2 := f1 - lab[2]/200
	var x, y, z float64
	if math.Pow(f0, 3) > labE {
		x = math.Pow(f0, 3)
	} else {
		x = (116*f0 - 16) / labK
	}
	if lab[0] > labK*labE {
		y = math.Pow((lab[0]+16)/116, 3)
	} else {
		y = lab[0] / labK
	}
	if math.Pow(f2, 3) > labE {
		z = math.Pow(f2, 3)
	} else {
		z = (116*f2 - 16) / labK
	}
	return [3]float64{x * d50White[0], y * d50White[1], z * d50White[2]}
}

func xyzD50ToLab(xyz [3]float64) [3]float64 {
	var f [3]float64
	for i := range f {
		v := xyz[i] / d50White[i]
		if v > labE {
			f[i] = math.Cbrt(v)
		} else {
			f[i] = (labK*v + 16) / 116
		}
	}
	return [3]float64{116*f[1] - 16, 500 * (f[0] - f[1]), 200 * (f[1] - f[2])}
}

var (
	xyzToLMS = mat{
		{0.8190224379967030, 0.3619062600528904, -0.1288737815209879},
		{0.0329836539323885, 0.9292868615863434, 0.0361446663506424},
		{0.0481771893596242, 0.2642395317527308, 0.6335478284694309},
	}
	lmsToOKLab = mat{
		{0.2104542683093140, 0.7936177747023054, -0.0040720430116193},
		{1.9779985324311684, -2.4285922420485799, 0.4505937096174110},
		{0.0259040424655478, 0.7827717124575296, -0.8086757549230774},
	}
	okLabToLMS = mat{
		{1.0, 0.3963377773761749, 0.2158037573099136},
		{1.0, -0.1055613458156586, -0.0638541728258133},
		{1.0, -0.0894841775298119, -1.2914855480194092},
	}
	lmsToXYZ = mat{
		{1.2268798758459243, -0.5578149944602171, 0.2813910456659647},
		{-0.0405757452148008, 1.1122868032803170, -0.0717110580655164},
		{-0.0763729366746601, -0.4214933324022432, 1.5869240198367816},
	}
)

func xyzToOKLab(x [3]float64) [3]float64 {
	lms := mul(xyzToLMS, x)
	return mul(lmsToOKLab, lin3(lms, math.Cbrt))
}

func oklabToXYZ(l [3]float64) [3]float64 {
	lms := mul(okLabToLMS, l)
	return mul(lmsToXYZ, lin3(lms, func(v float64) float64 { return v * v * v }))
}

func polarToRect(v [3]float64) [3]float64 {
	h := v[2] * math.Pi / 180
	return [3]float64{v[0], v[1] * math.Cos(h), v[1] * math.Sin(h)}
}

func rectToPolar(v [3]float64) [3]float64 {
	h := math.Atan2(v[2], v[1]) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return [3]float64{v[0], math.Hypot(v[1], v[2]), h}
}

// --- HSL / HWB (channels: hue in degrees, the others 0–100) ---

func hslToSRGB(v [3]float64) [3]float64 {
	h := math.Mod(v[0], 360)
	if h < 0 {
		h += 360
	}
	s, l := v[1]/100, v[2]/100
	f := func(n float64) float64 {
		k := math.Mod(n+h/30, 12)
		a := s * math.Min(l, 1-l)
		return l - a*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1))
	}
	return [3]float64{f(0), f(8), f(4)}
}

func srgbToHSL(rgb [3]float64) [3]float64 {
	r, g, b := rgb[0], rgb[1], rgb[2]
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	h, s, l := math.NaN(), 0.0, (mn+mx)/2
	d := mx - mn
	if d != 0 {
		if l == 0 || l == 1 {
			s = 0
		} else {
			s = (mx - l) / math.Min(l, 1-l)
		}
		switch mx {
		case r:
			h = (g-b)/d + 0
			if g < b {
				h += 6
			}
		case g:
			h = (b-r)/d + 2
		default:
			h = (r-g)/d + 4
		}
		h *= 60
	}
	if s < 0 {
		h += 180
		s = -s
	}
	if math.IsNaN(h) {
		h = 0
	}
	h = math.Mod(h, 360)
	return [3]float64{h, s * 100, l * 100}
}

func hwbToSRGB(v [3]float64) [3]float64 {
	w, bl := v[1]/100, v[2]/100
	if w+bl >= 1 {
		g := w / (w + bl)
		return [3]float64{g, g, g}
	}
	rgb := hslToSRGB([3]float64{v[0], 100, 50})
	for i := range rgb {
		rgb[i] = rgb[i]*(1-w-bl) + w
	}
	return rgb
}

func srgbToHWB(rgb [3]float64) [3]float64 {
	hsl := srgbToHSL(rgb)
	w := math.Min(rgb[0], math.Min(rgb[1], rgb[2]))
	b := 1 - math.Max(rgb[0], math.Max(rgb[1], rgb[2]))
	return [3]float64{hsl[0], w * 100, b * 100}
}
