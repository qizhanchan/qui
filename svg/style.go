package svg

import (
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/internal/vraster"
)

// propDef describes a CSS property SVG content uses.
type propDef struct {
	inherited bool
	pres      bool // also a presentation attribute
	valid     func(string) bool
}

func vPaint(s string) bool { _, ok := parsePaintValue(s); return ok }
func vColor(s string) bool {
	if strings.EqualFold(s, "currentcolor") {
		return true
	}
	_, ok := parseColor(s)
	return ok
}
func vNumOrPct(s string) bool { _, ok := parseNumberOrPercent(s); return ok }
func vNum(s string) bool      { _, ok := parseNumber(s); return ok }
func vLength(s string) bool   { _, ok := parseLength(s); return ok }
func vNonNegLength(s string) bool {
	l, ok := parseLength(s)
	return ok && l.v >= 0
}
func vKeywords(words ...string) func(string) bool {
	return func(s string) bool {
		s = strings.ToLower(s)
		for _, w := range words {
			if s == w {
				return true
			}
		}
		return false
	}
}
func vURLOrNone(s string) bool {
	if strings.EqualFold(s, "none") {
		return true
	}
	_, ok := urlFragment(s)
	return ok || strings.HasPrefix(strings.ToLower(s), "url(")
}
func vAny(string) bool { return true }
func vDash(s string) bool {
	if strings.EqualFold(s, "none") {
		return true
	}
	for _, p := range splitList(s) {
		l, ok := parseLength(p)
		if !ok || l.v < 0 {
			return false
		}
	}
	return len(splitList(s)) > 0
}
func vLengthOrKeyword(words ...string) func(string) bool {
	kw := vKeywords(words...)
	return func(s string) bool { return kw(s) || vLength(s) }
}

var props = map[string]propDef{
	"fill":                         {true, true, vPaint},
	"fill-opacity":                 {true, true, vNumOrPct},
	"fill-rule":                    {true, true, vKeywords("nonzero", "evenodd")},
	"stroke":                       {true, true, vPaint},
	"stroke-width":                 {true, true, vNonNegLength},
	"stroke-opacity":               {true, true, vNumOrPct},
	"stroke-linecap":               {true, true, vKeywords("butt", "round", "square")},
	"stroke-linejoin":              {true, true, vKeywords("miter", "round", "bevel", "miter-clip", "arcs")},
	"stroke-miterlimit":            {true, true, func(s string) bool { v, ok := parseNumber(s); return ok && v >= 1 }},
	"stroke-dasharray":             {true, true, vDash},
	"stroke-dashoffset":            {true, true, vLength},
	"color":                        {true, true, vColor},
	"visibility":                   {true, true, vKeywords("visible", "hidden", "collapse")},
	"clip-rule":                    {true, true, vKeywords("nonzero", "evenodd")},
	"marker-start":                 {true, true, vURLOrNone},
	"marker-mid":                   {true, true, vURLOrNone},
	"marker-end":                   {true, true, vURLOrNone},
	"paint-order":                  {true, true, vPaintOrder},
	"font-family":                  {true, true, vAny},
	"font-size":                    {true, true, vFontSize},
	"font-style":                   {true, true, vKeywords("normal", "italic", "oblique")},
	"font-weight":                  {true, true, vFontWeight},
	"font-stretch":                 {true, true, vAny},
	"font-variant":                 {true, true, vAny},
	"font-size-adjust":             {true, true, vAny},
	"font-kerning":                 {true, false, vAny},
	"font-feature-settings":        {true, false, vAny},
	"font-variation-settings":      {true, false, vAny},
	"letter-spacing":               {true, true, vLengthOrKeyword("normal")},
	"word-spacing":                 {true, true, vLengthOrKeyword("normal")},
	"text-anchor":                  {true, true, vKeywords("start", "middle", "end")},
	"direction":                    {true, true, vKeywords("ltr", "rtl")},
	"writing-mode":                 {true, true, vAny},
	"glyph-orientation-vertical":   {true, true, vAny},
	"glyph-orientation-horizontal": {true, true, vAny},
	"dominant-baseline":            {true, true, vAny},
	"text-rendering":               {true, true, vAny},
	"white-space":                  {true, true, vAny},
	"color-interpolation":          {true, true, vKeywords("auto", "srgb", "linearrgb")},
	"color-interpolation-filters":  {true, true, vKeywords("auto", "srgb", "linearrgb")},
	"image-rendering":              {true, true, vAny},
	"shape-rendering":              {true, true, vKeywords("auto", "optimizespeed", "crispedges", "geometricprecision")},
	"pointer-events":               {true, true, vAny},
	"cursor":                       {true, true, vAny},
	"display":                      {false, true, vAny},
	"opacity":                      {false, true, vNumOrPct},
	"clip-path":                    {false, true, vAny},
	"clip":                         {false, true, vAny},
	"mask":                         {false, true, vAny},
	"filter":                       {false, true, vAny},
	"overflow":                     {false, true, vKeywords("visible", "hidden", "scroll", "auto", "clip")},
	"stop-color":                   {false, true, vColor},
	"stop-opacity":                 {false, true, vNumOrPct},
	"flood-color":                  {false, true, vColor},
	"flood-opacity":                {false, true, vNumOrPct},
	"lighting-color":               {false, true, vColor},
	"mask-type":                    {false, true, vKeywords("luminance", "alpha")},
	"mix-blend-mode":               {false, false, func(s string) bool { _, ok := vraster.BlendByName(strings.ToLower(s)); return ok }},
	"isolation":                    {false, false, vKeywords("auto", "isolate")},
	"transform":                    {false, false, vAny},
	"transform-origin":             {false, true, vAny},
	"transform-box":                {false, false, vKeywords("content-box", "border-box", "fill-box", "stroke-box", "view-box")},
	"baseline-shift":               {false, true, vAny},
	"alignment-baseline":           {false, true, vAny},
	"text-decoration":              {false, true, vAny},
	"text-decoration-line":         {false, false, vAny},
	"text-decoration-color":        {false, false, vAny},
	"unicode-bidi":                 {false, true, vAny},
	"vector-effect":                {false, true, vKeywords("none", "non-scaling-stroke", "non-scaling-size", "non-rotation", "fixed-position")},
	"text-overflow":                {false, true, vAny},
	"background-color":             {false, false, vAny},
}

// geometry properties: presentation attributes on these elements only
// (SVG 2 § 6.5); CSS may set them too.
var geometryProps = map[string]map[string]bool{
	"x":      {"rect": true, "image": true, "svg": true, "use": true, "foreignObject": true, "symbol": true},
	"y":      {"rect": true, "image": true, "svg": true, "use": true, "foreignObject": true, "symbol": true},
	"width":  {"rect": true, "image": true, "svg": true, "use": true, "foreignObject": true, "symbol": true},
	"height": {"rect": true, "image": true, "svg": true, "use": true, "foreignObject": true, "symbol": true},
	"cx":     {"circle": true, "ellipse": true},
	"cy":     {"circle": true, "ellipse": true},
	"r":      {"circle": true},
	"rx":     {"rect": true, "ellipse": true},
	"ry":     {"rect": true, "ellipse": true},
	"d":      {"path": true},
}

func isPresentationAttr(name, elem string) bool {
	if p, ok := props[name]; ok {
		return p.pres
	}
	if els, ok := geometryProps[name]; ok {
		return els[elem]
	}
	return false
}

// validDecl reports a declaration the cascade keeps.
func validDecl(prop, val string) bool {
	switch strings.ToLower(val) {
	case "inherit", "initial", "unset":
		return true
	}
	if p, ok := props[prop]; ok {
		return p.valid(val)
	}
	if _, ok := geometryProps[prop]; ok {
		return true
	}
	return true // unknown properties are harmless
}

func vPaintOrder(s string) bool {
	if strings.EqualFold(s, "normal") {
		return true
	}
	seen := map[string]bool{}
	for _, w := range strings.Fields(strings.ToLower(s)) {
		if w != "fill" && w != "stroke" && w != "markers" || seen[w] {
			return false
		}
		seen[w] = true
	}
	return len(seen) > 0
}

func vFontSize(s string) bool {
	if _, ok := fontSizeKeyword(strings.ToLower(s)); ok {
		return true
	}
	l, ok := parseLength(s)
	return ok && l.v >= 0
}

func fontSizeKeyword(s string) (float64, bool) {
	v, ok := map[string]float64{"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18,
		"x-large": 24, "xx-large": 32, "xxx-large": 48}[s]
	return v, ok
}

func vFontWeight(s string) bool {
	switch strings.ToLower(s) {
	case "normal", "bold", "bolder", "lighter":
		return true
	}
	v, ok := parseNumber(s)
	return ok && v >= 1 && v <= 1000
}

// expandFont splits the font shorthand into its longhands (enough of CSS
// Fonts' grammar for SVG content: style, variant, weight, stretch, size,
// line-height, family).
func expandFont(v string) []decl {
	parts := strings.Fields(v)
	// the shorthand resets every font longhand it does not set
	out := []decl{{prop: "font-style", value: "normal"}, {prop: "font-variant", value: "normal"},
		{prop: "font-weight", value: "normal"}, {prop: "font-stretch", value: "normal"},
		{prop: "font-kerning", value: "auto"}, {prop: "font-feature-settings", value: "normal"},
		{prop: "font-variation-settings", value: "normal"}, {prop: "font-size-adjust", value: "none"}}
	for i, p := range parts {
		lp := strings.ToLower(p)
		switch {
		case lp == "italic" || lp == "oblique":
			out[0].value = lp
		case lp == "small-caps":
			out[1].value = lp
		case vFontWeight(lp) && lp != "normal":
			out[2].value = lp
		case strings.HasSuffix(lp, "condensed") || strings.HasSuffix(lp, "expanded"):
			out[3].value = lp
		case lp == "normal":
		default:
			size := p
			if j := strings.IndexByte(size, '/'); j >= 0 {
				size = size[:j]
			}
			if !vFontSize(size) {
				return nil
			}
			fam := strings.Join(parts[i+1:], " ")
			if fam == "" {
				return nil
			}
			return append(out[:4:4], append([]decl{{prop: "font-size", value: size}, {prop: "font-family", value: fam}}, out[4:]...)...)
		}
	}
	return nil
}

// cstyle is a computed style.
type cstyle struct {
	// inherited
	fill, stroke          paintSpec
	fillOpacity           float64
	strokeOpacity         float64
	fillRule, clipRule    vraster.FillRule
	strokeWidth           length
	lineCap               vraster.Cap
	lineJoin              vraster.Join
	miterLimit            float64
	dash                  []length
	dashOffset            length
	color                 color
	visible               bool
	markers               [3]string // start, mid, end (ids; "" none)
	paintOrder            [3]byte   // 'f' 's' 'm'
	fontFamily            string
	fontSize              float64
	fontStyle             string
	fontWeight            int
	fontStretch           string
	fontVariant           string
	letterSpacing         length
	wordSpacing           length
	textAnchor            string
	direction             string
	writingMode           string
	dominantBaseline      string
	linearRGB             bool // color-interpolation
	filtersLinearRGB      bool // color-interpolation-filters
	pixelated             bool // image-rendering
	crisp                 bool // shape-rendering without anti-aliasing
	preserveSpace         bool // xml:space / white-space
	fontKerning           string
	fontVariationSettings string
	fontFeatureSettings   string

	// not inherited
	displayNone      bool
	opacity          float64
	clipPath         string
	clip             string
	mask             string
	filter           string
	overflow         string
	stopColor        color
	stopCurrent      bool
	stopOpacity      float64
	floodColor       color
	floodCurrent     bool
	floodOpacity     float64
	lightingColor    color
	lightingCurrent  bool
	maskAlpha        bool
	blend            vraster.BlendMode
	isolate          bool
	transform        string // CSS transform; "" none
	transformOrigin  string
	transformBox     string
	baselineShift    string
	alignBaseline    string
	textDecoration   string
	unicodeBidi      string
	nonScalingStroke bool
	geom             map[string]string // geometry properties from CSS / attributes
}

func initialStyle() cstyle {
	return cstyle{
		fill:          paintSpec{kind: paintColor, color: color{A: 1}},
		stroke:        paintSpec{kind: paintNone},
		fillOpacity:   1,
		strokeOpacity: 1,
		strokeWidth:   length{1, uNone},
		miterLimit:    4,
		color:         color{A: 1},
		visible:       true,
		paintOrder:    [3]byte{'f', 's', 'm'},
		fontFamily:    "",
		fontSize:      16,
		fontStyle:     "normal",
		fontWeight:    400,
		textAnchor:    "start",
		direction:     "ltr",
		opacity:       1,
		stopColor:     color{A: 1},
		stopOpacity:   1,
		floodColor:    color{A: 1},
		floodOpacity:  1,
		lightingColor: color{R: 1, G: 1, B: 1, A: 1},
		overflow:      "visible",
		// color-interpolation-filters: auto, which means linearRGB
		filtersLinearRGB: true,
	}
}

// inheritFrom starts a child's style: inherited properties from p, the
// rest initial.
func inheritFrom(p *cstyle) cstyle {
	s := initialStyle()
	s.fill, s.stroke = p.fill, p.stroke
	s.fillOpacity, s.strokeOpacity = p.fillOpacity, p.strokeOpacity
	s.fillRule, s.clipRule = p.fillRule, p.clipRule
	s.strokeWidth, s.lineCap, s.lineJoin, s.miterLimit = p.strokeWidth, p.lineCap, p.lineJoin, p.miterLimit
	s.dash, s.dashOffset = p.dash, p.dashOffset
	s.color, s.visible, s.markers, s.paintOrder = p.color, p.visible, p.markers, p.paintOrder
	s.fontFamily, s.fontSize, s.fontStyle, s.fontWeight = p.fontFamily, p.fontSize, p.fontStyle, p.fontWeight
	s.fontStretch, s.fontVariant = p.fontStretch, p.fontVariant
	s.letterSpacing, s.wordSpacing = p.letterSpacing, p.wordSpacing
	s.textAnchor, s.direction, s.writingMode, s.dominantBaseline = p.textAnchor, p.direction, p.writingMode, p.dominantBaseline
	s.linearRGB, s.filtersLinearRGB, s.pixelated, s.crisp = p.linearRGB, p.filtersLinearRGB, p.pixelated, p.crisp
	s.preserveSpace = p.preserveSpace
	s.fontKerning, s.fontVariationSettings, s.fontFeatureSettings = p.fontKerning, p.fontVariationSettings, p.fontFeatureSettings
	return s
}

// computeStyle applies n's cascaded declarations over the style its
// parent (in the rendering tree: a <use> for its instance) passes down.
func computeStyle(parent *cstyle, n *node) cstyle {
	s := inheritFrom(parent)
	if v, ok := n.attr("xml:space"); ok {
		s.preserveSpace = v == "preserve"
	}
	decl := n.decl
	// font-size first: em lengths need it.
	if d, ok := decl["font-size"]; ok {
		s.fontSize = computeFontSize(d.value, parent.fontSize)
	}
	for prop, d := range decl {
		if prop == "font-size" {
			continue
		}
		v := d.value
		switch strings.ToLower(v) {
		case "inherit":
			applyInherit(&s, parent, prop)
			continue
		case "initial":
			applyInherit(&s, &initialPtr, prop)
			continue
		case "unset":
			if p, ok := props[prop]; ok && p.inherited {
				applyInherit(&s, parent, prop)
			} else {
				applyInherit(&s, &initialPtr, prop)
			}
			continue
		}
		applyProp(&s, prop, v)
	}
	return s
}

var initialPtr = initialStyle()

func computeFontSize(v string, parent float64) float64 {
	lv := strings.ToLower(strings.TrimSpace(v))
	switch lv {
	case "inherit", "unset":
		return parent
	case "initial":
		return 16
	case "larger":
		return parent * 1.2
	case "smaller":
		return parent / 1.2
	}
	if k, ok := fontSizeKeyword(lv); ok {
		return k
	}
	l, ok := parseLength(v)
	if !ok {
		return parent
	}
	switch l.u {
	case uPercent:
		return parent * l.v / 100
	case uEm:
		return parent * l.v
	case uEx, uCh:
		return parent * l.v / 2
	}
	c := lengthCtx{fontSize: parent, rootFont: 16}
	return c.resolve(l, axisX)
}

// applyInherit copies one property from src.
func applyInherit(s, src *cstyle, prop string) {
	switch prop {
	case "fill":
		s.fill = src.fill
	case "stroke":
		s.stroke = src.stroke
	case "fill-opacity":
		s.fillOpacity = src.fillOpacity
	case "stroke-opacity":
		s.strokeOpacity = src.strokeOpacity
	case "fill-rule":
		s.fillRule = src.fillRule
	case "clip-rule":
		s.clipRule = src.clipRule
	case "stroke-width":
		s.strokeWidth = src.strokeWidth
	case "stroke-linecap":
		s.lineCap = src.lineCap
	case "stroke-linejoin":
		s.lineJoin = src.lineJoin
	case "stroke-miterlimit":
		s.miterLimit = src.miterLimit
	case "stroke-dasharray":
		s.dash = src.dash
	case "stroke-dashoffset":
		s.dashOffset = src.dashOffset
	case "color":
		s.color = src.color
	case "visibility":
		s.visible = src.visible
	case "marker-start":
		s.markers[0] = src.markers[0]
	case "marker-mid":
		s.markers[1] = src.markers[1]
	case "marker-end":
		s.markers[2] = src.markers[2]
	case "paint-order":
		s.paintOrder = src.paintOrder
	case "font-family":
		s.fontFamily = src.fontFamily
	case "font-style":
		s.fontStyle = src.fontStyle
	case "font-weight":
		s.fontWeight = src.fontWeight
	case "letter-spacing":
		s.letterSpacing = src.letterSpacing
	case "word-spacing":
		s.wordSpacing = src.wordSpacing
	case "text-anchor":
		s.textAnchor = src.textAnchor
	case "opacity":
		s.opacity = src.opacity
	case "display":
		s.displayNone = src.displayNone
	case "overflow":
		s.overflow = src.overflow
	case "stop-color":
		s.stopColor, s.stopCurrent = src.stopColor, src.stopCurrent
	case "stop-opacity":
		s.stopOpacity = src.stopOpacity
	case "flood-color":
		s.floodColor, s.floodCurrent = src.floodColor, src.floodCurrent
	case "flood-opacity":
		s.floodOpacity = src.floodOpacity
	case "clip-path":
		s.clipPath = src.clipPath
	case "mask":
		s.mask = src.mask
	case "filter":
		s.filter = src.filter
	case "mix-blend-mode":
		s.blend = src.blend
	case "transform":
		s.transform = src.transform
	case "dominant-baseline":
		s.dominantBaseline = src.dominantBaseline
	case "baseline-shift":
		s.baselineShift = src.baselineShift
	case "writing-mode":
		s.writingMode = src.writingMode
	case "direction":
		s.direction = src.direction
	case "shape-rendering":
		s.crisp = src.crisp
	case "image-rendering":
		s.pixelated = src.pixelated
	case "color-interpolation-filters":
		s.filtersLinearRGB = src.filtersLinearRGB
	case "text-decoration":
		s.textDecoration = src.textDecoration
	}
}

func applyProp(s *cstyle, prop, v string) {
	lv := strings.ToLower(v)
	switch prop {
	case "fill":
		s.fill, _ = parsePaintValue(v)
	case "stroke":
		s.stroke, _ = parsePaintValue(v)
	case "fill-opacity":
		s.fillOpacity = opacityValue(v)
	case "stroke-opacity":
		s.strokeOpacity = opacityValue(v)
	case "opacity":
		s.opacity = opacityValue(v)
	case "stop-opacity":
		s.stopOpacity = opacityValue(v)
	case "flood-opacity":
		s.floodOpacity = opacityValue(v)
	case "fill-rule":
		s.fillRule = ruleOf(lv)
	case "clip-rule":
		s.clipRule = ruleOf(lv)
	case "stroke-width":
		s.strokeWidth, _ = parseLength(v)
	case "stroke-linecap":
		s.lineCap = map[string]vraster.Cap{"butt": vraster.CapButt, "round": vraster.CapRound, "square": vraster.CapSquare}[lv]
	case "stroke-linejoin":
		s.lineJoin = map[string]vraster.Join{"miter": vraster.JoinMiter, "miter-clip": vraster.JoinMiter, "arcs": vraster.JoinMiter,
			"round": vraster.JoinRound, "bevel": vraster.JoinBevel}[lv]
	case "stroke-miterlimit":
		s.miterLimit, _ = parseNumber(v)
	case "stroke-dasharray":
		s.dash = nil
		if lv != "none" {
			for _, p := range splitList(v) {
				l, _ := parseLength(p)
				s.dash = append(s.dash, l)
			}
		}
	case "stroke-dashoffset":
		s.dashOffset, _ = parseLength(v)
	case "color":
		if lv != "currentcolor" {
			s.color, _ = parseColor(v)
		}
	case "visibility":
		s.visible = lv == "visible"
	case "marker-start", "marker-mid", "marker-end":
		id, _ := urlFragment(v)
		i := map[string]int{"marker-start": 0, "marker-mid": 1, "marker-end": 2}[prop]
		s.markers[i] = id
	case "paint-order":
		s.paintOrder = parsePaintOrder(lv)
	case "font-family":
		s.fontFamily = v
	case "font-style":
		s.fontStyle = lv
	case "font-weight":
		s.fontWeight = fontWeightValue(lv, s.fontWeight)
	case "font-stretch":
		s.fontStretch = lv
	case "font-variant":
		s.fontVariant = lv
	case "font-kerning":
		s.fontKerning = lv
	case "font-variation-settings":
		s.fontVariationSettings = v
	case "font-feature-settings":
		s.fontFeatureSettings = v
	case "letter-spacing":
		s.letterSpacing = length{}
		if lv != "normal" {
			s.letterSpacing, _ = parseLength(v)
		}
	case "word-spacing":
		s.wordSpacing = length{}
		if lv != "normal" {
			s.wordSpacing, _ = parseLength(v)
		}
	case "text-anchor":
		s.textAnchor = lv
	case "direction":
		s.direction = lv
	case "writing-mode":
		s.writingMode = lv
	case "dominant-baseline":
		s.dominantBaseline = lv
	case "color-interpolation":
		s.linearRGB = lv == "linearrgb"
	case "color-interpolation-filters":
		s.filtersLinearRGB = lv != "srgb"
	case "image-rendering":
		s.pixelated = lv == "optimizespeed" || lv == "pixelated" || lv == "crisp-edges"
	case "shape-rendering":
		s.crisp = lv == "crispedges" || lv == "optimizespeed"
	case "white-space":
		s.preserveSpace = lv == "pre" || lv == "pre-wrap" || lv == "break-spaces"
	case "display":
		s.displayNone = lv == "none"
	case "clip-path":
		s.clipPath = v
	case "clip":
		s.clip = v
	case "mask":
		s.mask = v
	case "filter":
		s.filter = v
	case "overflow":
		s.overflow = lv
	case "stop-color":
		s.stopCurrent = lv == "currentcolor"
		s.stopColor, _ = parseColor(v)
	case "flood-color":
		s.floodCurrent = lv == "currentcolor"
		s.floodColor, _ = parseColor(v)
	case "lighting-color":
		s.lightingCurrent = lv == "currentcolor"
		s.lightingColor, _ = parseColor(v)
	case "mask-type":
		s.maskAlpha = lv == "alpha"
	case "mix-blend-mode":
		s.blend, _ = vraster.BlendByName(lv)
	case "isolation":
		s.isolate = lv == "isolate"
	case "transform":
		s.transform = v
	case "transform-origin":
		s.transformOrigin = v
	case "transform-box":
		s.transformBox = lv
	case "baseline-shift":
		s.baselineShift = lv
	case "alignment-baseline":
		s.alignBaseline = lv
	case "text-decoration", "text-decoration-line":
		s.textDecoration = lv
	case "unicode-bidi":
		s.unicodeBidi = lv
	case "vector-effect":
		s.nonScalingStroke = lv == "non-scaling-stroke"
	default:
		if _, ok := geometryProps[prop]; ok {
			if s.geom == nil {
				s.geom = map[string]string{}
			}
			s.geom[prop] = v
		}
	}
}

func opacityValue(v string) float64 {
	f, _ := parseNumberOrPercent(v)
	return float64(clamp01(float32(f)))
}

func ruleOf(v string) vraster.FillRule {
	if v == "evenodd" {
		return vraster.EvenOdd
	}
	return vraster.NonZero
}

func parsePaintOrder(v string) [3]byte {
	out := [3]byte{'f', 's', 'm'}
	if v == "normal" {
		return out
	}
	var seen []byte
	for _, w := range strings.Fields(v) {
		seen = append(seen, w[0])
	}
	for _, c := range []byte{'f', 's', 'm'} {
		found := false
		for _, s := range seen {
			if s == c {
				found = true
			}
		}
		if !found {
			seen = append(seen, c)
		}
	}
	copy(out[:], seen)
	return out
}

func fontWeightValue(v string, parent int) int {
	switch v {
	case "normal":
		return 400
	case "bold":
		return 700
	case "bolder":
		switch {
		case parent < 350:
			return 400
		case parent < 550:
			return 700
		}
		return 900
	case "lighter":
		switch {
		case parent < 550:
			return 100
		case parent < 750:
			return 400
		}
		return 700
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return parent
	}
	return int(n)
}

// geomAttr is a geometry property: from CSS or the attribute.
func (s *cstyle) geomAttr(n *node, name string) (string, bool) {
	if v, ok := s.geom[name]; ok {
		return v, true
	}
	return n.attr(name)
}
