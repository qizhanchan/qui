package selector

// PseudoID identifies a pseudo-class or pseudo-element kind. Aliases share the
// canonical ID (Simple.Name keeps the spelling).
type PseudoID uint16

const (
	PseudoUnknown PseudoID = iota

	// Pseudo-classes.
	PseudoActive
	PseudoActiveViewTransition
	PseudoActiveViewTransitionType
	PseudoAnyLink // also :-webkit-any-link
	PseudoAutofill
	PseudoBuffering
	PseudoChecked
	PseudoCornerPresent
	PseudoCurrent
	PseudoDecrement
	PseudoDefault
	PseudoDefined
	PseudoDir
	PseudoDisabled
	PseudoDoubleButton
	PseudoDrag
	PseudoEmpty
	PseudoEnabled
	PseudoEnd
	PseudoFirstChild
	PseudoFirstOfType
	PseudoFocus
	PseudoFocusVisible
	PseudoFocusWithin
	PseudoFullscreen // also :-webkit-full-screen
	PseudoFuture
	PseudoHas
	PseudoHasSlotted
	PseudoHeading
	PseudoHorizontal
	PseudoHost
	PseudoHostContext
	PseudoHover
	PseudoInRange
	PseudoIncrement
	PseudoIndeterminate
	PseudoInvalid
	PseudoIs
	PseudoLang
	PseudoLastChild
	PseudoLastOfType
	PseudoLink
	PseudoModal
	PseudoMuted
	PseudoNoButton
	PseudoNot
	PseudoNthChild
	PseudoNthLastChild
	PseudoNthLastOfType
	PseudoNthOfType
	PseudoOnlyChild
	PseudoOnlyOfType
	PseudoOpen
	PseudoOptional
	PseudoOutOfRange
	PseudoPast
	PseudoPaused
	PseudoPictureInPicture
	PseudoPlaceholderShown
	PseudoPlaying
	PseudoPopoverOpen
	PseudoReadOnly
	PseudoReadWrite
	PseudoRequired
	PseudoRoot
	PseudoScope
	PseudoSeeking
	PseudoSingleButton
	PseudoStalled
	PseudoStart
	PseudoState
	PseudoTarget
	PseudoTargetAfter
	PseudoTargetBefore
	PseudoTargetCurrent
	PseudoUserInvalid
	PseudoUserValid
	PseudoValid
	PseudoVertical
	PseudoVisited
	PseudoVolumeLocked
	PseudoWebkitAny
	PseudoWhere
	PseudoWindowInactive
	PseudoXROverlay

	// Pseudo-elements.
	PseudoAfter
	PseudoBackdrop
	PseudoBefore
	PseudoCheckmark
	PseudoColumn
	PseudoCue
	PseudoDetailsContent
	PseudoFileSelectorButton // also ::-webkit-file-upload-button
	PseudoFirstLetter
	PseudoFirstLine
	PseudoGrammarError
	PseudoHighlight
	PseudoMarker
	PseudoPart
	PseudoPicker
	PseudoPickerIcon
	PseudoPlaceholder // also ::-webkit-input-placeholder
	PseudoResizer     // ::-webkit-resizer
	PseudoScrollButton
	PseudoScrollMarker
	PseudoScrollMarkerGroup
	PseudoScrollbar // ::-webkit-scrollbar
	PseudoScrollbarButton
	PseudoScrollbarCorner
	PseudoScrollbarThumb
	PseudoScrollbarTrack
	PseudoScrollbarTrackPiece
	PseudoSearchText
	PseudoSelection
	PseudoSlotted
	PseudoSpellingError
	PseudoTargetText
	PseudoViewTransition
	PseudoViewTransitionGroup
	PseudoViewTransitionGroupChildren
	PseudoViewTransitionImagePair
	PseudoViewTransitionNew
	PseudoViewTransitionOld
	// PseudoWebkitCustom is any other "::-webkit-*" pseudo-element: valid at
	// parse time, matches nothing unless the engine knows the UA part
	// (selectors-4 Appendix B "unknown -webkit- pseudo-elements"; Blink's
	// kPseudoWebKitCustomElement). WebkitUAPart reports the names Blink's
	// form controls expose.
	PseudoWebkitCustom

	pseudoCount
)

// argKind is the argument grammar of a functional pseudo.
type argKind uint8

const (
	argNone           argKind = iota
	argForgiving              // :is() :where(): <forgiving-selector-list>
	argList                   // :not(): <complex-real-selector-list>
	argRelative               // :has(): <relative-selector-list>
	argCompound               // :host() :host-context() ::slotted(): <compound-selector>
	argCompoundList           // :-webkit-any() ::cue(): <compound-selector-list>
	argNthOf                  // :nth-child() :nth-last-child(): <an+b> [of S]?
	argNth                    // :nth-of-type() :nth-last-of-type(): <an+b>
	argIdent                  // :dir() :state() ::highlight(): <ident>
	argIdentSeq               // ::part(): <ident>+
	argIdentCommaList         // :active-view-transition-type(): <ident>#
	argLang                   // :lang(): [<ident> | <string>]#
	argHeading                // :heading(): <integer>#
	argPicker                 // ::picker(select)
	argScrollButton           // ::scroll-button(<direction> | *)
	argViewTransition         // ::view-transition-*(<pt-name-selector>)
)

type pseudoFlags uint16

const (
	// Structural pseudo-classes (selectors-4 §14) and the other tree-based
	// ones; forbidden after ::part() (css-pseudo-4 §element-backed).
	flagStructural pseudoFlags = 1 << iota
	// Child-index pseudo-classes that depend on siblings.
	flagSiblingIndex
	flagUserAction  // :hover :active :focus :focus-visible :focus-within
	flagScrollbarPC // pseudo-classes valid after ::-webkit-scrollbar*
	flagNotAfterPart
	flagTreeAbiding   // tree-abiding pseudo-elements (css-pseudo-4 §4)
	flagElementBacked // element-backed pseudo-elements (css-pseudo-4 §12)
	flagScrollbarPE   // ::-webkit-scrollbar* and ::-webkit-resizer
	flagViewTransition
	flagLogical // :is :where :not :has
)

type pseudoInfo struct {
	id      PseudoID
	element bool
	// ident: the non-functional form is valid. args: the functional form's
	// grammar (argNone: no functional form).
	ident bool
	args  argKind
	flags pseudoFlags
}

var pseudoClassTable = map[string]pseudoInfo{}
var pseudoElementTable = map[string]pseudoInfo{}
var pseudoNames [pseudoCount]string

func pc(name string, id PseudoID, ident bool, args argKind, flags pseudoFlags) {
	pseudoClassTable[name] = pseudoInfo{id: id, ident: ident, args: args, flags: flags}
	if pseudoNames[id] == "" {
		pseudoNames[id] = name
	}
}

func pe(name string, id PseudoID, ident bool, args argKind, flags pseudoFlags) {
	pseudoElementTable[name] = pseudoInfo{id: id, element: true, ident: ident, args: args, flags: flags}
	if pseudoNames[id] == "" {
		pseudoNames[id] = name
	}
}

func init() {
	const (
		st  = flagStructural | flagNotAfterPart
		sib = flagSiblingIndex
		ua  = flagUserAction
		sb  = flagScrollbarPC
		nap = flagNotAfterPart
	)
	// Pseudo-classes: selectors-4/5, css-shadow-1, html "Pseudo-classes",
	// filtered to what Chrome exposes to authors. Chrome-internal
	// (-internal-*) names, @page pseudo-classes and the prefixed names WPT
	// selectors/parsing/invalid-pseudos.html requires to be invalid
	// (:-webkit-full-page-media, :-webkit-full-screen-ancestor, :-khtml-drag)
	// are absent, so they are unknown and therefore invalid.
	pc("active", PseudoActive, true, argNone, ua|sb)
	pc("active-view-transition", PseudoActiveViewTransition, true, argNone, 0)
	pc("active-view-transition-type", PseudoActiveViewTransitionType, false, argIdentCommaList, 0)
	pc("any-link", PseudoAnyLink, true, argNone, 0)
	pc("-webkit-any-link", PseudoAnyLink, true, argNone, 0)
	pc("autofill", PseudoAutofill, true, argNone, 0)
	pc("-webkit-autofill", PseudoAutofill, true, argNone, 0) // selectors-4 Appendix B legacy alias
	pc("buffering", PseudoBuffering, true, argNone, 0)
	pc("checked", PseudoChecked, true, argNone, 0)
	pc("corner-present", PseudoCornerPresent, true, argNone, sb|nap)
	pc("current", PseudoCurrent, true, argNone, nap)
	pc("decrement", PseudoDecrement, true, argNone, sb|nap)
	pc("default", PseudoDefault, true, argNone, 0)
	pc("defined", PseudoDefined, true, argNone, 0)
	pc("dir", PseudoDir, false, argIdent, 0)
	pc("disabled", PseudoDisabled, true, argNone, sb)
	pc("double-button", PseudoDoubleButton, true, argNone, sb|nap)
	pc("-webkit-drag", PseudoDrag, true, argNone, 0)
	pc("empty", PseudoEmpty, true, argNone, st)
	pc("enabled", PseudoEnabled, true, argNone, sb)
	pc("end", PseudoEnd, true, argNone, sb|nap)
	pc("first-child", PseudoFirstChild, true, argNone, st|sib)
	pc("first-of-type", PseudoFirstOfType, true, argNone, st|sib)
	pc("focus", PseudoFocus, true, argNone, ua)
	pc("focus-visible", PseudoFocusVisible, true, argNone, ua)
	pc("focus-within", PseudoFocusWithin, true, argNone, ua)
	pc("fullscreen", PseudoFullscreen, true, argNone, 0)
	pc("-webkit-full-screen", PseudoFullscreen, true, argNone, 0)
	pc("future", PseudoFuture, true, argNone, 0)
	pc("has", PseudoHas, false, argRelative, nap|flagLogical)
	pc("has-slotted", PseudoHasSlotted, true, argNone, 0)
	pc("heading", PseudoHeading, true, argHeading, 0) // selectors-5 §heading
	pc("horizontal", PseudoHorizontal, true, argNone, sb|nap)
	pc("host", PseudoHost, true, argCompound, nap)
	pc("host-context", PseudoHostContext, false, argCompound, nap)
	pc("hover", PseudoHover, true, argNone, ua|sb)
	pc("in-range", PseudoInRange, true, argNone, 0)
	pc("increment", PseudoIncrement, true, argNone, sb|nap)
	pc("indeterminate", PseudoIndeterminate, true, argNone, 0)
	pc("invalid", PseudoInvalid, true, argNone, 0)
	pc("is", PseudoIs, false, argForgiving, flagLogical)
	pc("lang", PseudoLang, false, argLang, 0)
	pc("last-child", PseudoLastChild, true, argNone, st|sib)
	pc("last-of-type", PseudoLastOfType, true, argNone, st|sib)
	pc("link", PseudoLink, true, argNone, 0)
	pc("modal", PseudoModal, true, argNone, 0)
	pc("muted", PseudoMuted, true, argNone, 0)
	pc("no-button", PseudoNoButton, true, argNone, sb|nap)
	pc("not", PseudoNot, false, argList, flagLogical)
	pc("nth-child", PseudoNthChild, false, argNthOf, st|sib)
	pc("nth-last-child", PseudoNthLastChild, false, argNthOf, st|sib)
	pc("nth-last-of-type", PseudoNthLastOfType, false, argNth, st|sib)
	pc("nth-of-type", PseudoNthOfType, false, argNth, st|sib)
	pc("only-child", PseudoOnlyChild, true, argNone, st|sib)
	pc("only-of-type", PseudoOnlyOfType, true, argNone, st|sib)
	pc("open", PseudoOpen, true, argNone, 0)
	pc("optional", PseudoOptional, true, argNone, 0)
	pc("out-of-range", PseudoOutOfRange, true, argNone, 0)
	pc("past", PseudoPast, true, argNone, 0)
	pc("paused", PseudoPaused, true, argNone, 0)
	pc("picture-in-picture", PseudoPictureInPicture, true, argNone, 0)
	pc("placeholder-shown", PseudoPlaceholderShown, true, argNone, 0)
	pc("playing", PseudoPlaying, true, argNone, 0)
	pc("popover-open", PseudoPopoverOpen, true, argNone, 0)
	pc("read-only", PseudoReadOnly, true, argNone, 0)
	pc("read-write", PseudoReadWrite, true, argNone, 0)
	pc("required", PseudoRequired, true, argNone, 0)
	pc("root", PseudoRoot, true, argNone, st)
	pc("scope", PseudoScope, true, argNone, nap)
	pc("seeking", PseudoSeeking, true, argNone, 0)
	pc("single-button", PseudoSingleButton, true, argNone, sb|nap)
	pc("stalled", PseudoStalled, true, argNone, 0)
	pc("start", PseudoStart, true, argNone, sb|nap)
	pc("state", PseudoState, false, argIdent, 0)
	pc("target", PseudoTarget, true, argNone, 0)
	pc("target-after", PseudoTargetAfter, true, argNone, 0)
	pc("target-before", PseudoTargetBefore, true, argNone, 0)
	pc("target-current", PseudoTargetCurrent, true, argNone, 0)
	pc("user-invalid", PseudoUserInvalid, true, argNone, 0)
	pc("user-valid", PseudoUserValid, true, argNone, 0)
	pc("valid", PseudoValid, true, argNone, 0)
	pc("vertical", PseudoVertical, true, argNone, sb|nap)
	pc("visited", PseudoVisited, true, argNone, 0)
	pc("volume-locked", PseudoVolumeLocked, true, argNone, 0)
	pc("-webkit-any", PseudoWebkitAny, false, argCompoundList, nap)
	pc("where", PseudoWhere, false, argForgiving, flagLogical)
	pc("window-inactive", PseudoWindowInactive, true, argNone, sb)
	pc("xr-overlay", PseudoXROverlay, true, argNone, 0)

	// Pseudo-elements: css-pseudo-4, css-shadow-1, css-view-transitions,
	// css-overflow-5, css-forms, plus Blink's prefixed scrollbar parts and
	// the two -webkit- names that alias standard pseudo-elements.
	const (
		ta = flagTreeAbiding
		eb = flagElementBacked | flagTreeAbiding
		sp = flagScrollbarPE
		vt = flagViewTransition | flagTreeAbiding
	)
	pe("after", PseudoAfter, true, argNone, ta)
	pe("backdrop", PseudoBackdrop, true, argNone, ta)
	pe("before", PseudoBefore, true, argNone, ta)
	pe("checkmark", PseudoCheckmark, true, argNone, ta)
	pe("column", PseudoColumn, true, argNone, 0)
	pe("cue", PseudoCue, true, argCompoundList, 0)
	pe("details-content", PseudoDetailsContent, true, argNone, eb)
	pe("file-selector-button", PseudoFileSelectorButton, true, argNone, ta)
	pe("-webkit-file-upload-button", PseudoFileSelectorButton, true, argNone, ta)
	pe("first-letter", PseudoFirstLetter, true, argNone, 0)
	pe("first-line", PseudoFirstLine, true, argNone, 0)
	pe("grammar-error", PseudoGrammarError, true, argNone, 0)
	pe("highlight", PseudoHighlight, false, argIdent, 0)
	pe("marker", PseudoMarker, true, argNone, ta)
	pe("part", PseudoPart, false, argIdentSeq, 0)
	pe("picker", PseudoPicker, false, argPicker, eb)
	pe("picker-icon", PseudoPickerIcon, true, argNone, ta)
	pe("placeholder", PseudoPlaceholder, true, argNone, ta)
	pe("-webkit-input-placeholder", PseudoPlaceholder, true, argNone, ta)
	pe("-webkit-resizer", PseudoResizer, true, argNone, sp)
	pe("scroll-button", PseudoScrollButton, false, argScrollButton, ta)
	pe("scroll-marker", PseudoScrollMarker, true, argNone, ta)
	pe("scroll-marker-group", PseudoScrollMarkerGroup, true, argNone, ta)
	pe("-webkit-scrollbar", PseudoScrollbar, true, argNone, sp)
	pe("-webkit-scrollbar-button", PseudoScrollbarButton, true, argNone, sp)
	pe("-webkit-scrollbar-corner", PseudoScrollbarCorner, true, argNone, sp)
	pe("-webkit-scrollbar-thumb", PseudoScrollbarThumb, true, argNone, sp)
	pe("-webkit-scrollbar-track", PseudoScrollbarTrack, true, argNone, sp)
	pe("-webkit-scrollbar-track-piece", PseudoScrollbarTrackPiece, true, argNone, sp)
	pe("search-text", PseudoSearchText, true, argNone, 0)
	pe("selection", PseudoSelection, true, argNone, 0)
	pe("slotted", PseudoSlotted, false, argCompound, 0)
	pe("spelling-error", PseudoSpellingError, true, argNone, 0)
	pe("target-text", PseudoTargetText, true, argNone, 0)
	pe("view-transition", PseudoViewTransition, true, argNone, vt)
	pe("view-transition-group", PseudoViewTransitionGroup, false, argViewTransition, vt)
	pe("view-transition-group-children", PseudoViewTransitionGroupChildren, false, argViewTransition, vt)
	pe("view-transition-image-pair", PseudoViewTransitionImagePair, false, argViewTransition, vt)
	pe("view-transition-new", PseudoViewTransitionNew, false, argViewTransition, vt)
	pe("view-transition-old", PseudoViewTransitionOld, false, argViewTransition, vt)
	pseudoNames[PseudoWebkitCustom] = "-webkit-"
}

// legacyPseudoElements may be written with a single colon (selectors-4 §17).
var legacyPseudoElements = map[string]bool{
	"before": true, "after": true, "first-line": true, "first-letter": true,
}

// webkitUAParts are the ::-webkit-* names Blink's UA shadow trees expose
// (css_selector_parser.cc FeatureForWebKitCustomPseudoElement, names only).
// They parse like every other ::-webkit-* name; the set lets the engine tell
// a UA part it may style from an unknown one.
var webkitUAParts = map[string]bool{}

func init() {
	for _, n := range []string{
		"calendar-picker-indicator", "color-swatch", "color-swatch-wrapper",
		"date-and-time-value", "datetime-edit", "datetime-edit-ampm-field",
		"datetime-edit-day-field", "datetime-edit-fields-wrapper",
		"datetime-edit-hour-field", "datetime-edit-millisecond-field",
		"datetime-edit-minute-field", "datetime-edit-month-field",
		"datetime-edit-second-field", "datetime-edit-text",
		"datetime-edit-week-field", "datetime-edit-year-field",
		"inner-spin-button", "media-controls",
		"media-controls-current-time-display", "media-controls-enclosure",
		"media-controls-fullscreen-button", "media-controls-mute-button",
		"media-controls-overlay-enclosure", "media-controls-overlay-play-button",
		"media-controls-panel", "media-controls-play-button",
		"media-controls-timeline", "media-controls-timeline-container",
		"media-controls-time-remaining-display",
		"media-controls-toggle-closed-captions-button",
		"media-controls-volume-slider", "media-slider-container",
		"media-slider-thumb", "media-text-track-container",
		"media-text-track-display", "media-text-track-region",
		"media-text-track-region-container", "meter-bar",
		"meter-even-less-good-value", "meter-inner-element",
		"meter-optimum-value", "meter-suboptimum-value", "progress-bar",
		"progress-inner-element", "progress-value", "search-cancel-button",
		"slider-container", "slider-runnable-track", "slider-thumb",
		"textfield-decoration-container",
	} {
		webkitUAParts["-webkit-"+n] = true
	}
}

// WebkitUAPart reports whether name (lowercase, with its "-webkit-" prefix)
// is a UA shadow part Blink exposes as a ::-webkit-* pseudo-element.
func WebkitUAPart(name string) bool { return webkitUAParts[name] }

// Name returns the canonical name of p ("" for PseudoUnknown).
func (p PseudoID) Name() string {
	if p >= pseudoCount {
		return ""
	}
	return pseudoNames[p]
}

// IsElement reports whether p is a pseudo-element.
func (p PseudoID) IsElement() bool { return p >= PseudoAfter && p < pseudoCount }

func lookupPseudo(name string, element bool) (pseudoInfo, bool) {
	if element {
		info, ok := pseudoElementTable[name]
		return info, ok
	}
	info, ok := pseudoClassTable[name]
	return info, ok
}

func infoOf(s *Simple) pseudoInfo {
	if s.Kind == KindPseudoElement {
		if s.Pseudo == PseudoWebkitCustom {
			return pseudoInfo{id: PseudoWebkitCustom, element: true, ident: true}
		}
		return pseudoElementTable[s.Name]
	}
	return pseudoClassTable[s.Name]
}

// IsStructural reports a structural pseudo-class (selectors-4 §14) or another
// pseudo-class that depends on the element's position among its siblings.
func (p PseudoID) IsStructural() bool {
	if info, ok := pseudoClassTable[p.Name()]; ok {
		return info.flags&flagStructural != 0
	}
	return false
}

// DependsOnSiblings reports a child-index pseudo-class, whose result changes
// when siblings are inserted or removed.
func (p PseudoID) DependsOnSiblings() bool {
	if info, ok := pseudoClassTable[p.Name()]; ok {
		return info.flags&flagSiblingIndex != 0
	}
	return false
}

// IsUserAction reports :hover :active :focus :focus-visible :focus-within.
func (p PseudoID) IsUserAction() bool {
	if info, ok := pseudoClassTable[p.Name()]; ok {
		return info.flags&flagUserAction != 0
	}
	return false
}

// validAfterPseudoElement reports whether s may follow the pseudo-element pe
// in the same compound. The rules are css-pseudo-4 §12 (element-backed
// pseudo-elements and ::part() accept anything but structural and tree
// pseudo-classes and ::part()/::slotted()), css-shadow-1 §slotted (tree-abiding
// pseudo-elements after ::slotted()), and Blink's
// IsSimpleSelectorValidAfterPseudoElement for the rest, which the WPT
// selectors/parsing tests pin.
func validAfterPseudoElement(s *Simple, pe *Simple) bool {
	if pe == nil {
		return true
	}
	peInfo := infoOf(pe)
	switch pe.Pseudo {
	case PseudoColumn:
		return s.Kind == KindPseudoElement && s.Pseudo == PseudoScrollMarker
	case PseudoBefore, PseudoAfter:
		if s.Kind == KindPseudoElement && s.Pseudo == PseudoMarker {
			return true // css-pseudo-4 §marker-pseudo: ::before::marker
		}
	case PseudoSlotted:
		if s.Kind == KindPseudoElement && infoOf(s).flags&flagTreeAbiding != 0 {
			return true
		}
	}
	if pe.Pseudo == PseudoPart || peInfo.flags&flagElementBacked != 0 {
		switch s.Kind {
		case KindPseudoElement:
			if s.Pseudo != PseudoPart && s.Pseudo != PseudoSlotted {
				return true
			}
		case KindPseudoClass:
			if infoOf(s).flags&flagNotAfterPart == 0 {
				return true
			}
		}
	}
	if s.Kind != KindPseudoClass {
		return false
	}
	switch s.Pseudo {
	case PseudoIs, PseudoWhere, PseudoNot:
		// Their arguments are checked against pe recursively.
		return true
	}
	sInfo := infoOf(s)
	userAction := sInfo.flags&flagUserAction != 0
	switch pe.Pseudo {
	case PseudoScrollButton:
		return userAction || s.Pseudo == PseudoDisabled || s.Pseudo == PseudoEnabled
	case PseudoScrollMarker:
		return userAction || s.Pseudo == PseudoTargetCurrent || s.Pseudo == PseudoTargetBefore || s.Pseudo == PseudoTargetAfter
	case PseudoScrollMarkerGroup:
		return s.Pseudo == PseudoFocusWithin || s.Pseudo == PseudoHover
	case PseudoSelection:
		return s.Pseudo == PseudoWindowInactive
	case PseudoWebkitCustom, PseudoFileSelectorButton:
		return userAction
	case PseudoPlaceholder:
		// ::-webkit-input-placeholder is a custom element in Blink.
		return pe.Name != "placeholder" && userAction
	case PseudoSearchText:
		return s.Pseudo == PseudoCurrent
	}
	if peInfo.flags&flagScrollbarPE != 0 {
		return sInfo.flags&flagScrollbarPC != 0
	}
	if peInfo.flags&flagViewTransition != 0 {
		return s.Pseudo == PseudoOnlyChild
	}
	return false
}
