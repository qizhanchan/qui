// Package selector is a token-based parser for CSS selectors (selectors-4,
// css-nesting-1, css-shadow-1, css-pseudo-4) producing a typed AST, plus the
// AST's specificity, cssom-1 serialization and one visitor that yields the
// feature metadata matching and invalidation both need.
//
// Validity is a first-class result: an unknown pseudo-class, pseudo-element or
// namespace prefix, or any grammar violation, makes the selector invalid
// (selectors-4 §3.9 "Invalid Selectors and Error Handling"). Three failure
// policies apply: a plain selector list fails as a whole when one item is
// invalid, :is()/:where() take a <forgiving-selector-list> (§4.1), and
// :not()/:has()/:nth-child(... of S) are unforgiving.
//
// The parser's structure follows Blink's CSSSelectorParser
// (core/css/parser/css_selector_parser.cc, BSD); the pseudo-class and
// pseudo-element names follow Blink's css_selector.cc tables (LGPL: names
// only, no code).
package selector

// Combinator joins two compound selectors (selectors-4 §16).
type Combinator uint8

const (
	// CombNone marks "no combinator": the leading slot of a non-relative
	// complex selector.
	CombNone Combinator = iota
	// CombDescendant is whitespace (selectors-4 §16.1).
	CombDescendant
	// CombChild is '>' (§16.2).
	CombChild
	// CombNextSibling is '+' (§16.3).
	CombNextSibling
	// CombSubsequentSibling is '~' (§16.4).
	CombSubsequentSibling
	// CombColumn is '||' (selectors-5 §column combinator). It is in the AST so
	// the grammar is complete, but it parses only with Options.AllowColumn:
	// selectors-4 §3.9 requires unsupported combinators to be invalid, and
	// Chrome does not support it.
	CombColumn
)

func (c Combinator) String() string {
	switch c {
	case CombDescendant:
		return " "
	case CombChild:
		return ">"
	case CombNextSibling:
		return "+"
	case CombSubsequentSibling:
		return "~"
	case CombColumn:
		return "||"
	}
	return ""
}

// IsSibling reports whether c relates siblings.
func (c Combinator) IsSibling() bool { return c == CombNextSibling || c == CombSubsequentSibling }

// List is a selector list: <selector-list>, <forgiving-selector-list>,
// <relative-selector-list> or <compound-selector-list> depending on where it
// appears.
type List struct {
	Items []*Complex
}

// Complex is a complex (or relative) selector: compounds joined by
// combinators, left to right.
type Complex struct {
	// Compounds holds the compound selectors in source order. Combinators[i]
	// joins Compounds[i] and Compounds[i+1], so len(Combinators) ==
	// len(Compounds)-1.
	Compounds   []*Compound
	Combinators []Combinator

	// Relative is the leading combinator of a relative selector in :has()
	// (selectors-4 §3.6): CombDescendant when the item had none. CombNone for
	// every other selector. A relative selector in a nested style rule is not
	// marked here: it is absolutized at parse time with an implicit '&'
	// compound (css-nesting-1 §2, Blink's implicit anchor).
	Relative Combinator

	// Unparsed marks an item a forgiving list dropped (selectors-4 §4.1). It
	// matches nothing and has zero specificity, but keeps its original text
	// (trimmed) so serialization round-trips, as Chrome does.
	Unparsed bool
	Raw      string

	// ContainsNesting reports that a '&' delim was encountered while this
	// item was parsed, including inside dropped forgiving-list items
	// (css-nesting-1 "contain the nesting selector").
	ContainsNesting bool
}

// Rightmost returns the subject compound, or nil for an unparsed item.
func (c *Complex) Rightmost() *Compound {
	if len(c.Compounds) == 0 {
		return nil
	}
	return c.Compounds[len(c.Compounds)-1]
}

// Compound is a compound selector, optionally followed by pseudo-element
// compounds (selectors-4 <complex-selector-unit>). Simples are kept in source
// order: an optional type or universal selector first, then subclass
// selectors, then each pseudo-element followed by the pseudo-classes and
// pseudo-elements that qualify it.
type Compound struct {
	Simples []*Simple
}

// PseudoElement returns the first pseudo-element of c, or nil.
func (c *Compound) PseudoElement() *Simple {
	for _, s := range c.Simples {
		if s.Kind == KindPseudoElement {
			return s
		}
	}
	return nil
}

// SimpleKind discriminates Simple.
type SimpleKind uint8

const (
	KindType SimpleKind = iota
	KindUniversal
	KindID
	KindClass
	KindAttribute
	KindPseudoClass
	KindPseudoElement
	// KindNesting is '&' (css-nesting-1 §3). Semantically it is
	// :is(<parent rule's selector list>), see Simple.Parent.
	KindNesting
)

// NSKind is how a type, universal or attribute selector constrains the
// namespace (selectors-4 §5.3, §6.4).
type NSKind uint8

const (
	// NSDefault: no prefix was written. For type/universal selectors the
	// default namespace (NS.URI, "" when none is declared) applies; attribute
	// selectors without a prefix match only attributes in no namespace.
	NSDefault NSKind = iota
	// NSAny: "*|".
	NSAny
	// NSNone: "|" (no namespace).
	NSNone
	// NSPrefix: "prefix|", resolved to NS.URI through the @namespace map.
	NSPrefix
)

// Namespace is the namespace part of a type, universal or attribute selector.
type Namespace struct {
	Kind   NSKind
	Prefix string
	URI    string
}

// AttrOp is an attribute selector's matcher (selectors-4 §6).
type AttrOp uint8

const (
	AttrExists    AttrOp = iota // [a]
	AttrEquals                  // [a=v]
	AttrIncludes                // [a~=v]
	AttrDashMatch               // [a|=v]
	AttrPrefix                  // [a^=v]
	AttrSuffix                  // [a$=v]
	AttrSubstring               // [a*=v]
)

func (o AttrOp) String() string {
	return [...]string{"", "=", "~=", "|=", "^=", "$=", "*="}[o]
}

// AttrCase is an attribute selector's case-sensitivity modifier
// (selectors-4 §6.3).
type AttrCase uint8

const (
	// AttrCaseDefault: no modifier; the document language decides (HTML
	// compares some attribute values ASCII case-insensitively).
	AttrCaseDefault AttrCase = iota
	// AttrCaseInsensitive: the "i" modifier (ASCII case-insensitive).
	AttrCaseInsensitive
	// AttrCaseSensitive: the "s" modifier (identical comparison).
	AttrCaseSensitive
)

// Simple is one simple selector (or pseudo-element). Which fields are set
// depends on Kind.
type Simple struct {
	Kind SimpleKind

	// Name: the element local name (type), id, class, attribute local name,
	// or the pseudo name in ASCII lowercase as written (legacy and -webkit-
	// aliases keep their spelling; Pseudo holds the canonical kind).
	Name string
	// NS: type, universal and attribute selectors.
	NS Namespace

	// Attribute selectors.
	Op    AttrOp
	Value string
	Case  AttrCase

	// Pseudo-classes and pseudo-elements.
	Pseudo PseudoID
	// Legacy is set for ::before/::after/::first-line/::first-letter written
	// with a single colon (selectors-4 §17 note); they serialize with two.
	Legacy bool
	// Args is the selector-list argument of :is() :where() :not() :has()
	// :host() :host-context() ::slotted() ::cue() :-webkit-any() and the
	// "of S" part of :nth-child()/:nth-last-child(); nil when there is none.
	Args *List
	// Nth: the An+B argument of the :nth-* pseudo-classes.
	Nth *Nth
	// Idents holds identifier arguments: ::part() names, :state(), :dir(),
	// ::highlight(), ::picker(), ::scroll-button(),
	// :active-view-transition-type(), the view-transition name and classes
	// (a "*" name is the universal one), and :lang() ranges (with Strings
	// marking which were written as <string>).
	Idents  []string
	Strings []bool
	// Ints holds the :heading() levels.
	Ints []int
	// HasArgs records the functional form (":host(...)" vs ":host").
	HasArgs bool

	// Nesting selector.
	//
	// Parent is the enclosing style rule's selector-list holder; nil for a
	// '&' outside any nested rule, where it means :scope (css-nesting-1 §3).
	// Implicit marks the '&' the parser inserted for a relative nested
	// selector (css-nesting-1 §2); it still serializes as "&" (cssom
	// absolutizes nested relative selectors).
	Parent   *NestParent
	Implicit bool
}

// Nth is an An+B value with an optional "of S" list (in Simple.Args).
type Nth struct {
	A, B int
}

// NestParent links '&' selectors to the selector list of the style rule they
// are nested in. The rule owns it: replacing List (a selectorText setter)
// re-resolves every '&' that points here, as Blink's parent-rule pointer does.
type NestParent struct {
	List *List
}

// Resolved returns the parent list items '&' represents: the complex
// selectors without pseudo-elements (css-nesting-1 §3: the nesting selector
// cannot represent pseudo-elements, like :is()).
func (p *NestParent) Resolved() []*Complex {
	if p == nil || p.List == nil {
		return nil
	}
	var out []*Complex
	for _, c := range p.List.Items {
		if !c.Unparsed && !c.hasPseudoElement() {
			out = append(out, c)
		}
	}
	return out
}

func (c *Complex) hasPseudoElement() bool {
	for _, cp := range c.Compounds {
		if cp.PseudoElement() != nil {
			return true
		}
	}
	return false
}
