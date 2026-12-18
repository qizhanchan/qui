package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
	"github.com/qizhanchan/qui/htmlcss/internal/selector"
)

// supportsResult is the outcome of evaluating a <supports-condition>
// (css-conditional-3 §6.1, css-conditional-4 §2): a parse failure makes an
// @supports rule invalid and CSS.supports() false; <general-enclosed>
// parses but is never supported. Modeled on Blink's CSSSupportsParser.
type supportsResult uint8

const (
	supportsParseFailure supportsResult = iota
	supportsUnsupported
	supportsSupported
)

// supportsMatches evaluates an @supports prelude / CSS.supports()
// condition text.
func supportsMatches(cond string) bool {
	return evalSupports(cond) == supportsSupported
}

func evalSupports(cond string) supportsResult {
	s := &supportsStream{src: cond, v: csssyntax.ParseComponentValues(cond)}
	s.skipWS()
	r := s.condition()
	s.skipWS()
	if !s.atEnd() {
		return supportsParseFailure
	}
	return r
}

type supportsStream struct {
	src string
	v   []csssyntax.ComponentValue
	i   int
}

func (s *supportsStream) atEnd() bool { return s.i >= len(s.v) }

func (s *supportsStream) peek() *csssyntax.ComponentValue {
	if s.atEnd() {
		return nil
	}
	return &s.v[s.i]
}

func (s *supportsStream) skipWS() {
	for !s.atEnd() && s.v[s.i].Type == csssyntax.Whitespace {
		s.i++
	}
}

// ident consumes the keyword name (and trailing whitespace) if next.
func (s *supportsStream) ident(name string) bool {
	if c := s.peek(); c != nil && c.Type == csssyntax.Ident && csssyntax.EqualFold(c.Value, name) {
		s.i++
		s.skipWS()
		return true
	}
	return false
}

// condition: not <in-parens> | <in-parens> [ and <in-parens> ]* |
// <in-parens> [ or <in-parens> ]*
func (s *supportsStream) condition() supportsResult {
	if s.ident("not") {
		return supportsNot(s.inParens())
	}
	r := s.inParens()
	switch {
	case s.atIdent("and"):
		for s.ident("and") {
			r = supportsAnd(r, s.inParens())
		}
	case s.atIdent("or"):
		for s.ident("or") {
			r = supportsOr(r, s.inParens())
		}
	}
	return r
}

func (s *supportsStream) atIdent(name string) bool {
	c := s.peek()
	return c != nil && c.Type == csssyntax.Ident && csssyntax.EqualFold(c.Value, name)
}

// inParens: ( <supports-condition> ) | <supports-feature> | <general-enclosed>
func (s *supportsStream) inParens() supportsResult {
	c := s.peek()
	if c == nil {
		return supportsParseFailure
	}
	defer s.skipWS()
	if c.Type == csssyntax.LeftParen {
		inner := &supportsStream{src: s.src, v: c.Children}
		inner.skipWS()
		r := inner.condition()
		inner.skipWS()
		if r == supportsSupported && inner.atEnd() {
			s.i++
			return r
		}
		// Not a supported nested condition: it may still be a declaration
		// or <general-enclosed>.
	}
	if s.feature(c) {
		s.i++
		return supportsSupported
	}
	if c.Type == csssyntax.LeftParen || c.Type == csssyntax.Function {
		// <general-enclosed> = [ <function-token> <any-value>? ) ] |
		// ( <any-value>? ): parses, never supported.
		s.i++
		return supportsUnsupported
	}
	return supportsParseFailure
}

// feature: <supports-selector-fn> | <supports-font-tech-fn> |
// <supports-font-format-fn> | <supports-at-rule-fn> | <supports-decl>.
func (s *supportsStream) feature(c *csssyntax.ComponentValue) bool {
	switch {
	case c.IsFunction("selector"):
		return supportsSelector(s.src, c.Children)
	case c.IsFunction("font-tech"):
		return singleIdentIn(c.Children, supportedFontTech)
	case c.IsFunction("font-format"):
		return singleIdentIn(c.Children, supportedFontFormat)
	case c.IsFunction("at-rule"):
		return supportsAtRule(c.Children)
	case c.Type == csssyntax.LeftParen:
		return supportsDecl(s.src, c)
	}
	return false
}

// supportsDecl: ( <declaration> ) whose property and value the engine
// accepts — the same check as a style rule's declarations.
func supportsDecl(src string, c *csssyntax.ComponentValue) bool {
	inner := src[c.Start:c.End]
	if len(inner) < 2 {
		return false
	}
	inner = inner[1 : len(inner)-1]
	if c.Flags&csssyntax.FlagUnclosed != 0 {
		inner = src[c.Start+1 : c.End]
	}
	d, err := csssyntax.ParseDeclaration(inner, nil)
	if err != nil {
		return false
	}
	name := d.Name
	if !strings.HasPrefix(name, "--") {
		name = strings.ToLower(name)
	}
	if isRegisteredProperty(name) {
		return true
	}
	return cssprops.Validate(name, cssprops.FromSyntax(d.Value)).Status != cssprops.Invalid ||
		validFontShorthand(name, csssyntax.SerializeComponentValues(d.Value))
}

// supportsSelector: selector( <complex-selector> ), parsed unforgivingly
// (Blink's in_supports_parsing_).
func supportsSelector(src string, vs []csssyntax.ComponentValue) bool {
	l, err := selector.Parse(src, selector.FromSyntax(vs), selector.Options{Supports: true})
	if err != nil || l == nil || len(l.Items) != 1 {
		return false
	}
	// An unknown ::-webkit-* pseudo-element parses (for compatibility) but
	// is not "supported" (Blink ContainsUnknownWebkitPseudoElements).
	var unknown unknownWebkitPart
	selector.Walk(l, &unknown)
	return !bool(unknown)
}

type unknownWebkitPart bool

func (u *unknownWebkitPart) Simple(s *selector.Simple, _ selector.VisitContext) bool {
	if s.Pseudo == selector.PseudoWebkitCustom && !selector.WebkitUAPart(s.Name) {
		*u = true
	}
	return true
}

func (*unknownWebkitPart) Combinator(selector.Combinator, selector.VisitContext) {}

// The font technologies and formats Chrome's stable build supports
// (Blink IsSupportedKeywordTech / IsSupportedKeywordFormat).
var supportedFontTech = map[string]bool{
	"features-opentype": true, "features-aat": true, "color-colrv0": true,
	"color-colrv1": true, "color-sbix": true, "color-cbdt": true,
	"variations": true, "palettes": true,
}

var supportedFontFormat = map[string]bool{
	"collection": true, "opentype": true, "truetype": true, "woff": true, "woff2": true,
}

func singleIdentIn(vs []csssyntax.ComponentValue, set map[string]bool) bool {
	var id *csssyntax.ComponentValue
	for i := range vs {
		switch vs[i].Type {
		case csssyntax.Whitespace:
		case csssyntax.Ident:
			if id != nil {
				return false
			}
			id = &vs[i]
		default:
			return false
		}
	}
	return id != nil && set[strings.ToLower(id.Value)]
}

// supportsAtRule: at-rule( <at-keyword-token> ) naming an at-rule the
// engine knows (@charset parses but is not a rule).
func supportsAtRule(vs []csssyntax.ComponentValue) bool {
	var kw *csssyntax.ComponentValue
	for i := range vs {
		switch vs[i].Type {
		case csssyntax.Whitespace:
		case csssyntax.AtKeyword:
			if kw != nil {
				return false
			}
			kw = &vs[i]
		default:
			return false
		}
	}
	return kw != nil && knownAtRules[strings.ToLower(kw.Value)]
}

// knownAtRules are the at-rules Blink parses (CssAtRuleID), minus
// @charset.
var knownAtRules = map[string]bool{
	"container": true, "counter-style": true, "font-face": true, "font-feature-values": true,
	"font-palette-values": true, "import": true, "keyframes": true, "layer": true,
	"media": true, "namespace": true, "page": true, "position-try": true, "property": true,
	"scope": true, "starting-style": true, "supports": true, "view-transition": true,
	"-webkit-keyframes": true, "function": true,
	// @font-feature-values block names.
	"annotation": true, "character-variant": true, "ornaments": true,
	"styleset": true, "stylistic": true, "swash": true,
	// @page margin boxes.
	"top-left-corner": true, "top-left": true, "top-center": true, "top-right": true,
	"top-right-corner": true, "bottom-left-corner": true, "bottom-left": true,
	"bottom-center": true, "bottom-right": true, "bottom-right-corner": true,
	"left-top": true, "left-middle": true, "left-bottom": true,
	"right-top": true, "right-middle": true, "right-bottom": true,
}

func supportsNot(r supportsResult) supportsResult {
	switch r {
	case supportsSupported:
		return supportsUnsupported
	case supportsUnsupported:
		return supportsSupported
	}
	return r
}

func supportsAnd(a, b supportsResult) supportsResult {
	if a == supportsParseFailure || b == supportsParseFailure {
		return supportsParseFailure
	}
	if a == supportsSupported && b == supportsSupported {
		return supportsSupported
	}
	return supportsUnsupported
}

func supportsOr(a, b supportsResult) supportsResult {
	if a == supportsParseFailure || b == supportsParseFailure {
		return supportsParseFailure
	}
	if a == supportsSupported || b == supportsSupported {
		return supportsSupported
	}
	return supportsUnsupported
}
