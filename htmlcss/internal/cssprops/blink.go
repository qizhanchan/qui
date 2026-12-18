package cssprops

import "strings"

// The Blink layer: RFC 0006 §8 aligns qui with Chrome, so a declaration is
// valid when Chrome would accept it. The spec grammar is the base; this
// file narrows it to the properties Chrome ships and widens it with the
// values Chrome accepts beyond the spec (legacy -webkit- keywords, SVG
// presentation properties, features ahead of the drafts).
// testdata/chrome_supports.json (Chrome's own CSS.supports verdicts) is
// the test oracle.

// resolveName lower-cases name and follows aliases (-webkit-box-shadow ->
// box-shadow, legacy spec names) to the property that defines it.
func resolveName(name string) string {
	r := defaultRegistry()
	name = strings.ToLower(name)
	for i := 0; i < 3; i++ { // -epub-text-combine -> -webkit-text-combine -> ...
		a, ok := r.alias[name]
		if !ok {
			break
		}
		name = a
	}
	return name
}

// Supported reports whether Chrome exposes name as a property: Blink has
// it, it is not a descriptor only, and it is not behind a runtime flag
// that is off in a stable build.
func Supported(name string) bool {
	r := defaultRegistry()
	low := strings.ToLower(name)
	if b, ok := r.blink[low]; ok && b.AliasFor != "" {
		// An alias is exposed only while its own flag (if any) is on.
		if !flagOn(b) {
			return false
		}
	}
	b, ok := r.blink[resolveName(name)]
	if !ok {
		// A spec legacy alias may rename a property Blink still ships
		// under the old name (font-stretch -> font-width).
		if b, ok = r.blink[low]; !ok {
			return false
		}
	}
	return !b.DescriptorOnly && flagOn(b)
}

func flagOn(b *BlinkProperty) bool {
	return b.RuntimeFlag == "" || b.FlagStatus == "stable"
}

// blinkValue returns the grammar Chrome accepts for a property (already
// resolved through aliases), or "" when there is none to give.
func blinkValue(name string) string {
	if g, ok := blinkGrammars[name]; ok {
		return g
	}
	if ext, ok := blinkExtensions[name]; ok {
		if _, own := defaultRegistry().props[name]; !own {
			// An alias with its own extension (-webkit-mask-clip: text):
			// the target's grammar plus the extension.
			if t := resolveName(name); t != name {
				return "[ " + blinkValue(t) + " ] | " + ext
			}
		}
	}
	r := defaultRegistry()
	v := ""
	if b, ok := r.blink[name]; ok && b.KeywordOnly {
		// Blink parses this longhand on its generic keyword fast path:
		// Chrome accepts exactly the listed keywords, whatever the draft
		// grammar adds or omits.
		v = strings.Join(b.Keywords, " | ")
	} else if p, ok := r.props[name]; ok {
		v = propertyValue(p)
	}
	if ext, ok := blinkExtensions[name]; ok {
		if v == "" {
			return ext
		}
		v = "[ " + v + " ] | " + ext
	}
	return v
}

// blinkExtensions add alternatives Chrome accepts on top of a property's
// base grammar (the spec's, or Blink's keyword list). The oracle is
// testdata/chrome_supports.json.
var blinkExtensions = map[string]string{
	"flex-wrap": `balance`,
	// Blink's extra absolute-size step.
	"font-size":      `-webkit-xxx-large`,
	"mix-blend-mode": `plus-lighter`,
	"text-align":     `-webkit-center | -webkit-left | -webkit-right | -webkit-match-parent`,
	"unicode-bidi":   `-webkit-isolate | -webkit-isolate-override | -webkit-plaintext`,
	// Chrome keeps the legacy overflow: overlay (it behaves as auto).
	"overflow-x":      `overlay`,
	"overflow-y":      `overlay`,
	"overflow-block":  `overlay`,
	"overflow-inline": `overlay`,
	// css-anchor-position-1 §2.2 / §3.1: anchor() is valid in the inset
	// properties and anchor-size() in the sizing properties.
	"top": `<anchor()>`, "right": `<anchor()>`, "bottom": `<anchor()>`, "left": `<anchor()>`,
	"inset-block-start": `<anchor()>`, "inset-block-end": `<anchor()>`,
	"inset-inline-start": `<anchor()>`, "inset-inline-end": `<anchor()>`,
}

// The sizing grammars Chrome ships.
const (
	chromeSizeValues = `<length-percentage [0,∞]> | min-content | max-content | fit-content | stretch | <calc-size()> | <anchor-size()> | -webkit-fill-available | -webkit-fit-content | -webkit-min-content | -webkit-max-content`
	chromeSize       = `auto | ` + chromeSizeValues
	chromeMaxSize    = `none | ` + chromeSizeValues
)

// blinkGrammars replace the grammar of a property outright: Blink-only
// properties Blink parses with its own code (no keyword fast path), and
// spec properties whose Chrome grammar differs from the draft.
var blinkGrammars = map[string]string{
	// Chrome parses the legacy distribute as inter-character.
	"text-justify": `auto | none | inter-word | inter-character | distribute`,
	// Chrome has no discard-* white-space collapsing.
	"white-space-collapse": `collapse | preserve | preserve-breaks | break-spaces`,
	"white-space":          `normal | pre | pre-wrap | pre-line | [ <'white-space-collapse'> || <'text-wrap-mode'> ]`,
	// The prefixed alias keeps the legacy unitless perspective() length
	// (Blink's kUseLegacyPerspective for -webkit-transform).
	"-webkit-transform": `none | [ <transform-function> | perspective( <number [0,∞]> ) ]+`,
	// SVG 2 §13.2 painting (Chrome's <paint>; fill-stroke-3 is not shipped).
	"fill":              svgPaint,
	"stroke":            svgPaint,
	"stroke-width":      `<length-percentage [0,∞]> | <number [0,∞]>`,
	"stroke-dashoffset": `<length-percentage> | <number>`,
	"stroke-dasharray":  `none | [ [ <length-percentage [0,∞]> | <number [0,∞]> ]+ ]#`,
	"stop-color":        `<color>`,
	"flood-color":       `<color>`,
	"lighting-color":    `<color>`,
	"marker-start":      `none | <url>`,
	"marker-mid":        `none | <url>`,
	"marker-end":        `none | <url>`,
	"marker":            `none | <url>`,
	"paint-order":       `normal | [ fill || stroke || markers ]`,
	"d":                 `none | path( <string> )`,
	"rx":                `auto | <length-percentage [0,∞]>`,
	"ry":                `auto | <length-percentage [0,∞]>`,
	"baseline-shift":    `baseline | sub | super | <length-percentage> | <number>`,
	// Pointer Events 3 §9.1.
	"touch-action": `auto | none | [ [ pan-x | pan-left | pan-right ] || [ pan-y | pan-up | pan-down ] || pinch-zoom ] | manipulation`,
	// Chrome's vertical-align is CSS 2's, not the css-inline shorthand.
	"vertical-align":           `baseline | sub | super | text-top | text-bottom | middle | top | bottom | -webkit-baseline-middle | <length-percentage>`,
	"overflow":                 `[ visible | hidden | clip | scroll | auto | overlay ]{1,2}`,
	"outline-style":            `auto | none | inset | groove | outset | ridge | dotted | dashed | solid | double`,
	"text-decoration-skip-ink": `auto | none | all`,
	"animation-duration":       `[ auto | <time [0,∞]> ]#`,
	"container-type":           `normal | [ [ size | inline-size ] || scroll-state || anchored ]`,
	"position-visibility":      `always | [ [ anchors-valid | anchor-valid ] || [ anchors-visible | anchor-visible ] || no-overflow ]`,
	"resize":                   `none | both | horizontal | vertical | block | inline | auto`,
	"ruby-overhang":            `auto | none | spaces`,
	"text-spacing-trim":        `normal | space-all | space-first | trim-start`,
	"page-orientation":         `upright | rotate-left | rotate-right`,
	// css-page-3 size, which Chrome also exposes as a property.
	"size":       `<length [0,∞]>{1,2} | auto | [ a5 | a4 | a3 | b5 | b4 | jis-b5 | jis-b4 | letter | legal | ledger ] || [ portrait | landscape ]`,
	"app-region": `none | drag | no-drag`,
	// Values from drafts Chrome does not ship: Chrome's grammar is the
	// shipped level's (each checked against the oracle).
	// css-display-3 plus legacy flexbox (-webkit-box) and MathML Core.
	"display": `[ <display-outside> || <display-inside> ] | <display-listitem> | <display-internal> | <display-box> | <display-legacy> | -webkit-box | -webkit-inline-box | -webkit-flex | -webkit-inline-flex | math`,
	// css-flexbox-1: content | <'width'>, without anchor-size().
	"flex-basis": `content | auto | <length-percentage [0,∞]> | min-content | max-content | fit-content | stretch | <calc-size()> | -webkit-fill-available | -webkit-fit-content | -webkit-min-content | -webkit-max-content`,
	// The -webkit- mask boxes take the CSS 2.1-era set plus text.
	"-webkit-mask-clip":     `[ border-box | padding-box | content-box | text ]#`,
	"-webkit-mask-origin":   `[ border-box | padding-box | content-box ]#`,
	"align-self":            `auto | normal | stretch | <baseline-position> | <overflow-position>? <self-position> | anchor-center`,
	"justify-self":          `auto | normal | stretch | <baseline-position> | <overflow-position>? [ <self-position> | left | right ] | anchor-center`,
	"align-content":         `normal | [ first ]? baseline | <content-distribution> | <overflow-position>? <content-position>`,
	"background-position-x": `[ center | [ [ left | right ]? <length-percentage>? ]! ]#`,
	"background-position-y": `[ center | [ [ top | bottom ]? <length-percentage>? ]! ]#`,
	"column-width":          `auto | <length [0,∞]>`,
	"scrollbar-gutter":      `auto | stable && both-edges?`,
	"outline-color":         `<color>`,
	"outline-offset":        `<length>`,
	"line-break":            `auto | loose | normal | strict | anywhere`,
	"ruby-position":         `[ alternate || [ over | under ] ]`,
	"view-transition-name":  `none | match-element | <custom-ident>`,
	"scroll-marker-group":   `none | before | after`,
	"text-transform":        `none | [ capitalize | uppercase | lowercase ] | math-auto`,
	"font-synthesis":        `none | [ weight || style || small-caps ]`,
	"counter-reset":         `[ <counter-name> <integer>? ]+ | none`,
	"caret-color":           `auto | <color>`,
	"image-orientation":     `from-image | none`,
	// css-sizing-3 plus what Chrome adds (stretch keyword, calc-size(),
	// anchor-size(), the -webkit- keywords); no fit-content(<length>).
	"width": chromeSize, "height": chromeSize,
	"min-width": chromeSize, "min-height": chromeSize,
	"inline-size": chromeSize, "block-size": chromeSize,
	"min-inline-size": chromeSize, "min-block-size": chromeSize,
	"max-width": chromeMaxSize, "max-height": chromeMaxSize,
	"max-inline-size": chromeMaxSize, "max-block-size": chromeMaxSize,
	// Legacy -webkit- properties Blink parses with its own code.
	"-webkit-text-decorations-in-effect": `none | [ underline || overline || line-through || blink || spelling-error || grammar-error ]`,
	"-webkit-border-image":               `<'border-image'>`,
	"-webkit-mask-box-image":             `<'border-image'>`,
	"-webkit-mask-box-image-repeat":      `<'border-image-repeat'>`,
	"-webkit-mask-box-image-source":      `none | <image>`,
	"-webkit-mask-box-image-width":       `<'border-image-width'>`,
	"-webkit-mask-box-image-outset":      `<'border-image-outset'>`,
	"-webkit-mask-box-image-slice":       `<'border-image-slice'>`,
	"-webkit-mask-composite":             `[ clear | copy | source-over | source-in | source-out | source-atop | destination-over | destination-in | destination-out | destination-atop | xor | plus-lighter ]#`,
	"-webkit-perspective":                `none | <length [0,∞]> | <number [0,∞]>`,
	"-webkit-tap-highlight-color":        `<color>`,
	"-webkit-text-fill-color":            `<color>`,
	"-webkit-text-stroke-color":          `<color>`,
	"-webkit-text-stroke-width":          `<line-width>`,
	"-webkit-text-stroke":                `<line-width> || <color>`,
	"-webkit-border-horizontal-spacing":  `<length [0,∞]>`,
	"-webkit-border-vertical-spacing":    `<length [0,∞]>`,
	"-webkit-locale":                     `auto | <string>`,
	"-webkit-column-break-inside":        `auto | avoid`,
	"-webkit-column-break-before":        `auto | always | avoid`,
	"-webkit-column-break-after":         `auto | always | avoid`,
	"-webkit-text-orientation":           `sideways | sideways-right | upright | vertical-right | mixed`,
	"-webkit-writing-mode":               `horizontal-tb | vertical-rl | vertical-lr`,
	"-webkit-font-smoothing":             `auto | none | antialiased | subpixel-antialiased`,
	"-webkit-line-break":                 `auto | loose | normal | strict | after-white-space`,
	"-webkit-ruby-position":              `before | after`,
	"-webkit-text-combine":               `none | horizontal`,
	"-webkit-box-decoration-break":       `slice | clone`,
	"-webkit-box-flex":                   `<number>`,
	"-webkit-box-flex-group":             `<integer [0,∞]>`,
	"-webkit-box-ordinal-group":          `<integer [1,∞]>`,
}

// svgPaint is SVG 2's <paint> as Chrome parses it.
const svgPaint = `none | <color> | <url> [ none | <color> ]? | context-fill | context-stroke`

func init() {
	for k, v := range blinkTypes {
		supplements[k] = v
	}
	// The draft's image extensions (paint(), light-dark()) are folded
	// into Chrome's own <image> above.
	delete(productionExtensions, "image")
	for k, v := range blinkTypeExtensions {
		if old, ok := productionExtensions[k]; ok {
			v = old + " | " + v
		}
		productionExtensions[k] = v
	}
}

// blinkTypes define or redefine <type>s as Chrome parses them.
var blinkTypes = map[string]string{
	// css-fonts-4 §2.1 / Blink ConsumeFamilyName: only the first identifier
	// of an unquoted family name is checked against the keywords
	// ("Reith Serif" is a family; "serif" alone is the generic family).
	"family-name":      `<string> | <custom-ident> <ident>*`,
	"font-family-name": `<string> | <custom-ident> <ident>*`,
	// css-lists-3 §4.1: counter() / counters() accept "none" as the style.
	"counter()":  `counter( <counter-name> , [ <counter-style> | none ]? )`,
	"counters()": `counters( <counter-name> , <string> , [ <counter-style> | none ]? )`,
	// Chrome takes a light-dark() pair of URL images as a cursor image.
	"url-set": `<image-set()> | light-dark( [ <url> | <image-set()> ] , [ <url> | <image-set()> ] )`,
	// Chrome's <image>: no cross-fade() (only -webkit-cross-fade()),
	// element() or paint(); image() takes a color only.
	// Chrome's light-dark() image takes an image or none on each side.
	"image":                "<url> | <image-set()> | <gradient> | image( <color> ) | light-dark( [ <image> | none ] , [ <image> | none ] ) | <-webkit-cross-fade()> | -webkit-image-set( <image-set-option># )",
	"-webkit-cross-fade()": `-webkit-cross-fade( <image> , <image> , [ <percentage [0,100]> | <number [0,1]> ] )`,
	// css-grid-2: auto repetitions take fixed sizes only.
	"auto-repeat": `repeat( [ auto-fill | auto-fit ] , [ <line-names>? <fixed-size> ]+ <line-names>? )`,
	// No run-in, no ruby-base.
	"display-outside":   `block | inline`,
	"display-internal":  `table-row-group | table-header-group | table-footer-group | table-row | table-cell | table-column-group | table-column | table-caption | ruby-text`,
	"baseline-position": `[ first | last ]? baseline`,
	// Chrome mixes exactly two colors / palettes; palette-mix() needs its
	// interpolation method.
	"color-mix()":   `color-mix( <color-interpolation-method>? , [ <color> && <percentage [0,100]>? ] , [ <color> && <percentage [0,100]>? ] )`,
	"palette-mix()": `palette-mix( <color-interpolation-method> , [ <'font-palette'> && <percentage [0,100]>? ] , [ <'font-palette'> && <percentage [0,100]>? ] )`,
	// Legacy prefixed gradients (Chrome parses the pre-standard syntax:
	// the direction names the start side, no "to").
	"-webkit-linear-gradient()":           `-webkit-linear-gradient( [ [ <angle> | [ left | right ] || [ top | bottom ] ] , ]? <color-stop-list> )`,
	"-webkit-repeating-linear-gradient()": `-webkit-repeating-linear-gradient( [ [ <angle> | [ left | right ] || [ top | bottom ] ] , ]? <color-stop-list> )`,
	"-webkit-radial-gradient()":           `-webkit-radial-gradient( [ <position> , ]? [ [ <radial-shape> || <radial-extent> | contain | cover ] , ]? <color-stop-list> )`,
	"-webkit-repeating-radial-gradient()": `-webkit-repeating-radial-gradient( [ <position> , ]? [ [ <radial-shape> || <radial-extent> | contain | cover ] , ]? <color-stop-list> )`,
	"-webkit-gradient()":                  `-webkit-gradient( [ linear | radial ] , <declaration-value> )`,
}

// blinkTypeExtensions add alternatives to existing <type>s.
var blinkTypeExtensions = map[string]string{
	"gradient": `<-webkit-linear-gradient()> | <-webkit-repeating-linear-gradient()> | <-webkit-radial-gradient()> | <-webkit-repeating-radial-gradient()> | <-webkit-gradient()>`,
	"color":    `-webkit-focus-ring-color`,
}
