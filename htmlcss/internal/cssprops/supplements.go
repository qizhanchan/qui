package cssprops

// supplements define <type>s the specs give only in prose (no prod block),
// each written from the cited section.
var supplements = map[string]string{
	// css-transforms-1 §13 + css-transforms-2 §12: "<transform-function>"
	// is any of the transform functions.
	"transform-function": `<matrix()> | <translate()> | <translateX()> | <translateY()> | <scale()> |
		<scaleX()> | <scaleY()> | <rotate()> | <skew()> | <skewX()> | <skewY()> |
		<matrix3d()> | <translate3d()> | <translateZ()> | <scale3d()> | <scaleZ()> |
		<rotate3d()> | <rotateX()> | <rotateY()> | <rotateZ()> | <perspective()>`,
	// css-fonts-4 §2.1.
	"family-name": `<string> | <custom-ident>+`,
	// css-fonts-4 §2.5.
	"absolute-size": `xx-small | x-small | small | medium | large | x-large | xx-large | xxx-large`,
	"relative-size": `larger | smaller`,
	// css-fonts-4 §9.4 font-palette: palette identifiers are dashed idents.
	"palette-identifier": `<dashed-ident>`,
	// css-ui-4 §3.3: <outline-line-style> is <line-style> without hidden.
	"outline-line-style": `none | dotted | dashed | solid | double | groove | ridge | inset | outset`,
	// CSS 2 §11.1.2 clip: rect( <top>, <right>, <bottom>, <left> ).
	"top":    `<length> | auto`,
	"right":  `<length> | auto`,
	"bottom": `<length> | auto`,
	"left":   `<length> | auto`,
	// css-shapes-1 §3.1 (published grammar): circle() takes one radius,
	// ellipse() two or none; css-images-4 <radial-size> is wider.
	"shape-radius": `<length-percentage [0,∞]> | closest-side | farthest-side`,
	"circle()":     `circle( <shape-radius>? [ at <position> ]? )`,
	"ellipse()":    `ellipse( [ <shape-radius>{2} ]? [ at <position> ]? )`,
	// filter-effects-1 §13.1: "Negative values are not allowed" for these
	// filter functions.
	"blur()":       `blur( <length [0,∞]>? )`,
	"brightness()": `brightness( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	"contrast()":   `contrast( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	"grayscale()":  `grayscale( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	"invert()":     `invert( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	"opacity()":    `opacity( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	"saturate()":   `saturate( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	"sepia()":      `sepia( [ <number [0,∞]> | <percentage [0,∞]> ]? )`,
	// css-easing-1 §3.1: the step count must be positive, and at least 2
	// for jump-none.
	"steps()": `steps( <integer [1,∞]> [ , [ jump-start | jump-end | jump-both | start | end ] ]? ) |
		steps( <integer [2,∞]> , jump-none )`,
	// css-ui-4 §5.1.1: <url-set> is a limited image-set() of URLs.
	"url-set": `<image-set()>`,
	// css-transitions-1 §2.2: "A negative value for transition-duration
	// renders the declaration invalid"; the first <time> is the duration.
	"single-transition": `[ none | <single-transition-property> ] || <time [0,∞]> || <easing-function> || <time> || <transition-behavior-value>`,
	// scroll-animations-1 §4.1 named timeline ranges.
	"timeline-range-name": `cover | contain | entry | exit | entry-crossing | exit-crossing | scroll`,
}

// productionExtensions add alternatives that another module grafts onto a
// type: css-color-5 §8 light-dark() for images and css-paint-api-1 §5
// paint() are both <image>s.
var productionExtensions = map[string]string{
	"image": `<light-dark()> | <paint()>`,
}

// propertyOverrides replace a property grammar whose prose adds a
// constraint the value definition does not show.
var propertyOverrides = map[string]string{
	// css-tables-3 §11.3 / CSS 2 §17.6.1: "Negative values are not allowed."
	"border-spacing": `<length [0,∞]>{1,2}`,
	// css-masking-1 §7.1: clip's rect() takes <top>, <right>, <bottom>,
	// <left>; UAs must also accept them separated by whitespace only.
	"clip": `rect( <top> , <right> , <bottom> , <left> ) | rect( <top> <right> <bottom> <left> ) | auto`,
}

// extraExclusions are keywords a property's prose removes from its
// <custom-ident>s beyond the keywords of its own grammar.
var extraExclusions = map[string][]string{
	// css-will-change-1 §2.
	"will-change": {"will-change", "none", "all", "auto"},
	// css-view-transitions-1 §4.1: <custom-ident> excluding none and auto.
	"view-transition-name": {"auto"},
}
