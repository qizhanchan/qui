package cssprops

import (
	"strconv"
	"strings"
)

// primitive matches a built-in type at in[i] and calls k with each end
// position.
type primitive func(m *matcher, n *Node, in []ComponentValue, i int, k func(int) bool) bool

var primitives map[string]primitive

func init() {
	num := func(base baseType, pct bool) primitive {
		return func(m *matcher, n *Node, in []ComponentValue, i int, k func(int) bool) bool {
			if i < len(in) && m.numeric(numTarget{base: base, percent: pct}, n, in[i]) {
				return k(i + 1)
			}
			return false
		}
	}
	single := func(f func(m *matcher, n *Node, v ComponentValue) bool) primitive {
		return func(m *matcher, n *Node, in []ComponentValue, i int, k func(int) bool) bool {
			if i < len(in) && f(m, n, in[i]) {
				return k(i + 1)
			}
			return false
		}
	}
	primitives = map[string]primitive{
		// css-values-4 §5-§7 numeric types.
		"number":               num(baseNumber, false),
		"integer":              num(baseInteger, false),
		"percentage":           num(basePercent, false),
		"length":               num(baseLength, false),
		"angle":                num(baseAngle, false),
		"time":                 num(baseTime, false),
		"frequency":            num(baseFrequency, false),
		"resolution":           num(baseResolution, false),
		"flex":                 num(baseFlex, false),
		"length-percentage":    num(baseLength, true),
		"angle-percentage":     num(baseAngle, true),
		"time-percentage":      num(baseTime, true),
		"frequency-percentage": num(baseFrequency, true),
		"number-percentage":    num(baseNumber, true),
		"zero": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindNumber && v.Number() == 0
		}),
		"dimension": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindDimension
		}),
		"number-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindNumber
		}),
		"dimension-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindDimension
		}),
		"percentage-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindPercentage
		}),

		// css-values-4 §4 textual types.
		"ident": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindIdent
		}),
		"ident-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindIdent
		}),
		"custom-ident": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return isCustomIdent(v) && !m.excluded[strings.ToLower(v.Text())]
		}),
		"dashed-ident": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindIdent && strings.HasPrefix(v.Text(), "--")
		}),
		"custom-property-name": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindIdent && strings.HasPrefix(v.Text(), "--") && len(v.Text()) > 2
		}),
		// css-lists-3 §4 <counter-name> and css-counter-styles-3 §2
		// <counter-style-name>: a <custom-ident> other than "none".
		"counter-name": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return isCustomIdent(v) && !strings.EqualFold(v.Text(), "none") && !m.excluded[strings.ToLower(v.Text())]
		}),
		"counter-style-name": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return isCustomIdent(v) && !strings.EqualFold(v.Text(), "none")
		}),
		// css-fonts-4 §6.12: an OpenType tag is a <string> of exactly four
		// characters in U+20-7E.
		"opentype-tag": single(func(m *matcher, n *Node, v ComponentValue) bool {
			if v.Kind() != KindString || len(v.Text()) != 4 {
				return false
			}
			for _, r := range v.Text() {
				if r < 0x20 || r > 0x7E {
					return false
				}
			}
			return true
		}),
		"string": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindString
		}),
		"string-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindString
		}),
		"url": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return isURL(v)
		}),
		"url-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindURL
		}),
		"hash-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindHash
		}),
		"function-token": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindFunction
		}),

		// css-syntax-3 §8 / css-values-4 §2.2 generic productions.
		"declaration-value": anyValue(false),
		"any-value":         anyValue(true),

		// css-color-4 §5-§6: keyword sets and the hex notation.
		"hex-color": single(func(m *matcher, n *Node, v ComponentValue) bool {
			if v.Kind() != KindHash {
				return false
			}
			h := v.Text()
			switch len(h) {
			case 3, 4, 6, 8:
			default:
				return false
			}
			for _, r := range h {
				if !isHex(r) {
					return false
				}
			}
			return true
		}),
		"named-color": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindIdent && namedColors[strings.ToLower(v.Text())]
		}),
		"system-color": single(func(m *matcher, n *Node, v ComponentValue) bool {
			// css-color-4 §6.2 system colors, plus the §19.1 deprecated
			// system colors, which UAs must still accept.
			if v.Kind() != KindIdent {
				return false
			}
			t := strings.ToLower(v.Text())
			return systemColors[t] || deprecatedSystemColors[t]
		}),
		"deprecated-color": single(func(m *matcher, n *Node, v ComponentValue) bool {
			return v.Kind() == KindIdent && deprecatedSystemColors[strings.ToLower(v.Text())]
		}),
	}
}

// cssWideKeywords are css-values-4 §7.3 (plus revert-layer, css-cascade-5).
var cssWideKeywords = map[string]bool{
	"initial": true, "inherit": true, "unset": true, "revert": true, "revert-layer": true,
	// css-cascade-6 revert-rule, shipped in Chrome.
	"revert-rule": true,
}

// isCustomIdent implements css-values-4 §4.2: any identifier except the
// CSS-wide keywords (including css-cascade-6's revert-rule) and "default".
func isCustomIdent(v ComponentValue) bool {
	if v.Kind() != KindIdent {
		return false
	}
	t := strings.ToLower(v.Text())
	return !cssWideKeywords[t] && t != "default" && t != "revert-rule"
}

// isURL implements css-values-4 §4.5: url() as a <url-token> or as a
// function with a string and modifiers, and src().
func isURL(v ComponentValue) bool {
	switch v.Kind() {
	case KindURL:
		return true
	case KindFunction:
		name := strings.ToLower(v.Text())
		if name != "url" && name != "src" {
			return false
		}
		args := stripWS(v.Children())
		if len(args) == 0 || args[0].Kind() != KindString {
			return false
		}
		for _, a := range args[1:] {
			if a.Kind() != KindIdent && a.Kind() != KindFunction {
				return false
			}
		}
		return true
	}
	return false
}

// anyValue matches <declaration-value> / <any-value>: one or more component
// values containing no bad tokens or unmatched closers (and, for
// <declaration-value>, no top-level semicolon or "!"). It offers every end
// position, longest first.
func anyValue(semicolonOK bool) primitive {
	return func(m *matcher, n *Node, in []ComponentValue, i int, k func(int) bool) bool {
		end := i
		for end < len(in) {
			switch in[end].Kind() {
			case KindBadString, KindBadURL, KindCloseParen, KindCloseSquare, KindCloseCurly:
				goto done
			case KindSemicolon:
				if !semicolonOK {
					goto done
				}
			case KindDelim:
				if !semicolonOK && in[end].Text() == "!" {
					goto done
				}
			}
			end++
		}
	done:
		for j := end; j > i; j-- {
			if k(j) {
				return true
			}
		}
		return false
	}
}

func parseNumberKeyword(s string) (float64, bool) {
	if s == "" || !(s[0] >= '0' && s[0] <= '9' || s[0] == '-' || s[0] == '.') {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// namedColors is css-color-4 §6.1 <named-color>.
var namedColors = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`aliceblue antiquewhite aqua aquamarine azure beige bisque black
		blanchedalmond blue blueviolet brown burlywood cadetblue chartreuse chocolate coral
		cornflowerblue cornsilk crimson cyan darkblue darkcyan darkgoldenrod darkgray darkgreen
		darkgrey darkkhaki darkmagenta darkolivegreen darkorange darkorchid darkred darksalmon
		darkseagreen darkslateblue darkslategray darkslategrey darkturquoise darkviolet deeppink
		deepskyblue dimgray dimgrey dodgerblue firebrick floralwhite forestgreen fuchsia gainsboro
		ghostwhite gold goldenrod gray green greenyellow grey honeydew hotpink indianred indigo
		ivory khaki lavender lavenderblush lawngreen lemonchiffon lightblue lightcoral lightcyan
		lightgoldenrodyellow lightgray lightgreen lightgrey lightpink lightsalmon lightseagreen
		lightskyblue lightslategray lightslategrey lightsteelblue lightyellow lime limegreen linen
		magenta maroon mediumaquamarine mediumblue mediumorchid mediumpurple mediumseagreen
		mediumslateblue mediumspringgreen mediumturquoise mediumvioletred midnightblue mintcream
		mistyrose moccasin navajowhite navy oldlace olive olivedrab orange orangered orchid
		palegoldenrod palegreen paleturquoise palevioletred papayawhip peachpuff peru pink plum
		powderblue purple rebeccapurple red rosybrown royalblue saddlebrown salmon sandybrown
		seagreen seashell sienna silver skyblue slateblue slategray slategrey snow springgreen
		steelblue tan teal thistle tomato turquoise violet wheat white whitesmoke yellow
		yellowgreen`) {
		m[n] = true
	}
	return m
}()

// systemColors is css-color-4 §6.2 <system-color>.
var systemColors = lowerSet(`AccentColor AccentColorText ActiveText ButtonBorder ButtonFace
	ButtonText Canvas CanvasText Field FieldText GrayText Highlight HighlightText LinkText Mark
	MarkText SelectedItem SelectedItemText VisitedText`)

// deprecatedSystemColors is css-color-4 §19.1 <deprecated-color>.
var deprecatedSystemColors = lowerSet(`ActiveBorder ActiveCaption AppWorkspace Background
	ButtonHighlight ButtonShadow CaptionText InactiveBorder InactiveCaption InactiveCaptionText
	InfoBackground InfoText Menu MenuText Scrollbar ThreeDDarkShadow ThreeDFace ThreeDHighlight
	ThreeDLightShadow ThreeDShadow Window WindowFrame WindowText`)

func lowerSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[strings.ToLower(f)] = true
	}
	return m
}
