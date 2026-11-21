package selector

import (
	"fmt"
	"strings"
)

// Namespaces is the @namespace map of a style sheet (css-namespaces-3).
// Prefixes are case-sensitive (css-namespaces-3 §2).
type Namespaces struct {
	// Default is the default namespace URI, valid when HasDefault.
	Default    string
	HasDefault bool
	Prefixes   map[string]string
}

// Options configures a parse.
type Options struct {
	// Namespaces resolves "ns|" prefixes and the default namespace. Nil means
	// no @namespace rule: every prefix other than "*" and "" is undeclared,
	// which makes the selector invalid (selectors-4 §3.9).
	Namespaces *Namespaces

	// Nest makes the input the prelude of a nested style rule: a
	// <relative-selector-list> whose relative items get an implicit '&'
	// anchor and whose '&' selectors resolve to Nest.List (css-nesting-1 §2).
	Nest *NestParent

	// Supports parses for @supports selector() / CSS.supports(): forgiving
	// lists become unforgiving, so any item :is()/:where() would drop makes
	// the selector unsupported (Blink's in_supports_parsing_).
	Supports bool

	// XML keeps type and attribute names as written. By default they are
	// ASCII-lowercased, as for an HTML document (selectors-4 §6.1 / Blink).
	XML bool

	// AllowColumn accepts the column combinator '||' (selectors-5). Off by
	// default: an unsupported combinator is invalid (selectors-4 §3.9).
	AllowColumn bool
}

// SyntaxError reports an invalid selector. Offset is a byte offset into the
// source, or -1 when unknown.
type SyntaxError struct {
	Offset int
	Msg    string
}

func (e *SyntaxError) Error() string {
	if e.Offset < 0 {
		return "invalid selector: " + e.Msg
	}
	return fmt.Sprintf("invalid selector at %d: %s", e.Offset, e.Msg)
}

// Parse parses a <selector-list> (or, with Options.Nest, a nested rule's
// <relative-selector-list>) from component values. src is the text the
// values' spans index into.
func Parse(src string, values []ComponentValue, opt Options) (*List, error) {
	p := &parser{src: src, opt: opt}
	s := &stream{v: values}
	s.skipWS()
	l, err := p.complexList(s, opt.Nest != nil)
	if err != nil {
		return nil, err
	}
	return l, nil
}

type parser struct {
	src string
	opt Options

	noPseudoElements     bool    // inside :is/:where/:not/:has/compound pseudos
	insideCompoundPseudo bool    // inside :host()/:host-context()/::slotted()/::cue()/:-webkit-any()
	insideHas            bool    // inside :has(): no nested :has()
	restrict             *Simple // pseudo-element restricting what may follow in this compound
	sawAmp               bool    // a '&' delim was encountered in the current complex selector
}

func (p *parser) errAt(c ComponentValue, format string, args ...any) error {
	off := -1
	if c != nil {
		off, _ = c.Span()
	}
	return &SyntaxError{Offset: off, Msg: fmt.Sprintf(format, args...)}
}

func atItemEnd(s *stream) bool { return s.atEnd() || isType(s.peek(), TokenComma) }

// complexList parses an unforgiving <complex-selector-list>.
func (p *parser) complexList(s *stream, nested bool) (*List, error) {
	l := &List{}
	for {
		c, err := p.complex(s, nested)
		if err != nil {
			return nil, err
		}
		if !atItemEnd(s) {
			return nil, p.errAt(s.peek(), "unexpected token")
		}
		l.Items = append(l.Items, c)
		if s.atEnd() {
			return l, nil
		}
		s.next()
		s.skipWS()
	}
}

// compoundList parses an unforgiving <compound-selector-list>.
func (p *parser) compoundList(s *stream) (*List, error) {
	l := &List{}
	for {
		cp, err := p.compound(s)
		if err != nil {
			return nil, err
		}
		if cp == nil {
			return nil, p.errAt(s.peek(), "expected a compound selector")
		}
		s.skipWS()
		if !atItemEnd(s) {
			return nil, p.errAt(s.peek(), "expected a compound selector")
		}
		l.Items = append(l.Items, &Complex{Compounds: []*Compound{cp}, ContainsNesting: compoundHasNesting(cp)})
		if s.atEnd() {
			return l, nil
		}
		s.next()
		s.skipWS()
	}
}

// forgivingList parses a <forgiving-selector-list> (selectors-4 §4.1): items
// that fail are kept as Unparsed placeholders, so they still serialize and
// still count for "contains the nesting selector".
func (p *parser) forgivingList(s *stream, compound bool) (*List, error) {
	if p.opt.Supports {
		if compound {
			return p.compoundList(s)
		}
		return p.complexList(s, false)
	}
	l := &List{}
	trailingEmpty := true // ":is()" and ":is(.a,)" end with an empty argument
	for !s.atEnd() {
		start := s.i
		var item *Complex
		var err error
		if compound {
			var cp *Compound
			cp, err = p.compound(s)
			s.skipWS()
			if err == nil && cp == nil {
				err = p.errAt(s.peek(), "expected a compound selector")
			}
			if err == nil {
				item = &Complex{Compounds: []*Compound{cp}, ContainsNesting: compoundHasNesting(cp)}
			}
		} else {
			item, err = p.complex(s, false)
		}
		if err == nil && !atItemEnd(s) {
			err = p.errAt(s.peek(), "unexpected token")
		}
		if err != nil {
			s.i = start
			for !atItemEnd(s) {
				s.next()
			}
			vals := s.v[start:s.i]
			item = &Complex{Unparsed: true, Raw: p.text(vals), ContainsNesting: containsAmp(vals)}
			if item.ContainsNesting {
				p.sawAmp = true
			}
		}
		l.Items = append(l.Items, item)
		if s.atEnd() {
			trailingEmpty = false
			break
		}
		s.next() // ','
		s.skipWS()
	}
	if trailingEmpty {
		l.Items = append(l.Items, &Complex{Unparsed: true})
	}
	return l, nil
}

// text returns the source text of vals with surrounding whitespace trimmed.
func (p *parser) text(vals []ComponentValue) string {
	if len(vals) == 0 {
		return ""
	}
	start, _ := vals[0].Span()
	_, end := vals[len(vals)-1].Span()
	if start < 0 || end > len(p.src) || start > end {
		return ""
	}
	return strings.Trim(p.src[start:end], " \t\n\r\f")
}

// containsAmp reports a '&' delim anywhere in vals (css-nesting-1 "contain
// the nesting selector": also inside unknown or dropped arguments).
func containsAmp(vals []ComponentValue) bool {
	for _, v := range vals {
		if isDelim(v, '&') || containsAmp(v.Children()) {
			return true
		}
	}
	return false
}

// anyValueOK reports whether vals is a valid <any-value> (css-syntax-3): no
// bad-string or bad-url token, and no unmatched closing bracket at any depth.
// A functional pseudo-class's argument must be one (selectors-4 §17), so this
// holds even where the argument is a forgiving list.
func anyValueOK(vals []ComponentValue) bool {
	for _, v := range vals {
		switch v.Type() {
		case TokenBadString, TokenBadURL, TokenCloseParen, TokenCloseSquare, TokenCloseCurly:
			return false
		}
		if !anyValueOK(v.Children()) {
			return false
		}
	}
	return true
}

func compoundHasNesting(cp *Compound) bool {
	for _, s := range cp.Simples {
		if s.Kind == KindNesting {
			return true
		}
		if s.Args != nil {
			for _, c := range s.Args.Items {
				if c.ContainsNesting {
					return true
				}
			}
		}
	}
	return false
}

// complex parses a complex selector. nested: the selector is an item of a
// nested style rule's prelude.
func (p *parser) complex(s *stream, nested bool) (c *Complex, err error) {
	outerAmp := p.sawAmp
	p.sawAmp = false
	defer func() {
		if c != nil {
			c.ContainsNesting = c.ContainsNesting || p.sawAmp
		}
		p.sawAmp = outerAmp || p.sawAmp
	}()

	c = &Complex{}
	var comb Combinator
	if nested && peekCombinator(s) {
		// "> .a" in a nested rule is "& > .a" (css-nesting-1 §2).
		c.Compounds = []*Compound{p.implicitNest()}
		comb, err = p.combinator(s)
		if err != nil {
			return nil, err
		}
		p.sawAmp = true
	} else {
		cp, err := p.compound(s)
		if err != nil {
			return nil, err
		}
		if cp == nil {
			return nil, p.errAt(s.peek(), "expected a selector")
		}
		c.Compounds = []*Compound{cp}
		comb, err = p.combinator(s)
		if err != nil {
			return nil, err
		}
	}
	for comb != CombNone {
		cp, err := p.compound(s)
		if err != nil {
			return nil, err
		}
		if cp == nil {
			if comb == CombDescendant { // trailing whitespace
				break
			}
			return nil, p.errAt(s.peek(), "expected a selector after the combinator")
		}
		if c.Rightmost().PseudoElement() != nil {
			// A pseudo-element must be in the last compound (selectors-4 §3.6).
			return nil, p.errAt(s.peek(), "selector after a pseudo-element")
		}
		c.Compounds = append(c.Compounds, cp)
		c.Combinators = append(c.Combinators, comb)
		comb, err = p.combinator(s)
		if err != nil {
			return nil, err
		}
	}
	if nested && !p.sawAmp && !c.ContainsNesting {
		// A nested selector that does not contain '&' is relative to it with
		// the descendant combinator (css-nesting-1 §2).
		c.Compounds = append([]*Compound{p.implicitNest()}, c.Compounds...)
		c.Combinators = append([]Combinator{CombDescendant}, c.Combinators...)
	}
	return c, nil
}

func (p *parser) implicitNest() *Compound {
	return &Compound{Simples: []*Simple{{Kind: KindNesting, Parent: p.opt.Nest, Implicit: true}}}
}

func peekCombinator(s *stream) bool {
	s.skipWS()
	c := s.peek()
	return isDelim(c, '>') || isDelim(c, '+') || isDelim(c, '~')
}

// combinator consumes a combinator, returning CombNone when there is none.
func (p *parser) combinator(s *stream) (Combinator, error) {
	ws := s.skipWS()
	c := s.peek()
	switch {
	case isDelim(c, '>'):
		s.next()
		s.skipWS()
		return CombChild, nil
	case isDelim(c, '+'):
		s.next()
		s.skipWS()
		return CombNextSibling, nil
	case isDelim(c, '~'):
		s.next()
		s.skipWS()
		return CombSubsequentSibling, nil
	case isDelim(c, '|') && isDelim(s.peekAt(1), '|'):
		if !p.opt.AllowColumn {
			return CombNone, p.errAt(c, "the column combinator is not supported")
		}
		s.next()
		s.next()
		s.skipWS()
		return CombColumn, nil
	}
	if ws {
		return CombDescendant, nil
	}
	return CombNone, nil
}

// compound parses a compound selector with its pseudo-element compounds. It
// returns (nil, nil) when the input does not start one.
func (p *parser) compound(s *stream) (*Compound, error) {
	savedRestrict := p.restrict
	defer func() { p.restrict = savedRestrict }()

	cp := &Compound{}
	first := s.peek()
	typ, ok, err := p.typeSelector(s)
	if err != nil {
		return nil, err
	}
	if ok {
		if p.restrict != nil {
			// A type selector cannot follow a pseudo-element, e.g.
			// "::part(x):is(div)".
			return nil, p.errAt(first, "type selector after a pseudo-element")
		}
		cp.Simples = append(cp.Simples, typ)
	}
	for {
		c := s.peek()
		if !(isType(c, TokenHash) || isDelim(c, '.') || isType(c, TokenOpenSquare) || isType(c, TokenColon) || isDelim(c, '&')) {
			break
		}
		sim, err := p.simple(s)
		if err != nil {
			return nil, err
		}
		if !validAfterPseudoElement(sim, p.restrict) {
			return nil, p.errAt(c, "%s is not allowed after ::%s", describe(sim), p.restrict.Name)
		}
		if sim.Kind == KindPseudoElement {
			p.restrict = sim
		}
		cp.Simples = append(cp.Simples, sim)
	}
	if len(cp.Simples) == 0 {
		return nil, nil
	}
	return cp, nil
}

func describe(s *Simple) string {
	switch s.Kind {
	case KindPseudoClass:
		return ":" + s.Name
	case KindPseudoElement:
		return "::" + s.Name
	case KindNesting:
		return "&"
	}
	return "a simple selector"
}

func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// qname parses <wq-name> / <ns-prefix>? '*' (selectors-4 §17). prefix is nil
// when no '|' was written; name is "*" for the universal selector. For
// attribute names (attr) a '|' followed by '=' is the |= matcher, not a
// namespace separator.
func (p *parser) qname(s *stream, attr bool) (prefix *string, name string, ok bool, err error) {
	c := s.peek()
	switch {
	case isType(c, TokenIdent):
		name = c.Value()
	case isDelim(c, '*'):
		name = "*"
	case isDelim(c, '|'):
		// "|name": empty prefix; the '|' itself is the separator below.
		if attr && isDelim(s.peekAt(1), '=') {
			return nil, "", false, nil
		}
		empty := ""
		s.next()
		return p.qnameAfterBar(s, &empty, c)
	default:
		return nil, "", false, nil
	}
	bar := s.peekAt(1)
	if !isDelim(bar, '|') || (isDelim(s.peekAt(2), '=') && attr) {
		s.next()
		return nil, name, true, nil
	}
	if !attr && isDelim(s.peekAt(2), '|') {
		// "a||b": the column combinator, not a namespace.
		s.next()
		return nil, name, true, nil
	}
	s.next()
	s.next()
	pre := name
	return p.qnameAfterBar(s, &pre, bar)
}

func (p *parser) qnameAfterBar(s *stream, prefix *string, at ComponentValue) (*string, string, bool, error) {
	c := s.peek()
	switch {
	case isType(c, TokenIdent):
		s.next()
		return prefix, c.Value(), true, nil
	case isDelim(c, '*'):
		s.next()
		return prefix, "*", true, nil
	}
	return nil, "", false, p.errAt(at, "expected a name after '|'")
}

// resolveNS maps a written prefix to a Namespace (selectors-4 §5.3).
// forAttr: an unprefixed attribute name is in no namespace (§6.4).
func (p *parser) resolveNS(prefix *string, at ComponentValue) (Namespace, error) {
	ns := p.opt.Namespaces
	if prefix == nil {
		if ns != nil && ns.HasDefault {
			return Namespace{Kind: NSDefault, URI: ns.Default}, nil
		}
		return Namespace{Kind: NSDefault}, nil
	}
	switch *prefix {
	case "":
		return Namespace{Kind: NSNone}, nil
	case "*":
		if ns == nil || !ns.HasDefault {
			// "*|x" without a default namespace is just "x" (Blink folds the
			// prefix when it equals the default; cssom-1 then omits it).
			return Namespace{Kind: NSDefault}, nil
		}
		return Namespace{Kind: NSAny}, nil
	}
	if ns != nil {
		if uri, ok := ns.Prefixes[*prefix]; ok {
			if ns.HasDefault && uri == ns.Default {
				return Namespace{Kind: NSDefault, URI: uri}, nil
			}
			return Namespace{Kind: NSPrefix, Prefix: *prefix, URI: uri}, nil
		}
	}
	return Namespace{}, p.errAt(at, "undeclared namespace prefix %q", *prefix)
}

func (p *parser) typeSelector(s *stream) (*Simple, bool, error) {
	first := s.peek()
	prefix, name, ok, err := p.qname(s, false)
	if err != nil || !ok {
		return nil, false, err
	}
	ns, err := p.resolveNS(prefix, first)
	if err != nil {
		return nil, false, err
	}
	if name == "*" {
		return &Simple{Kind: KindUniversal, Name: "*", NS: ns}, true, nil
	}
	if !p.opt.XML {
		name = asciiLower(name)
	}
	return &Simple{Kind: KindType, Name: name, NS: ns}, true, nil
}

// simple parses one subclass selector, pseudo-class, pseudo-element or '&'.
func (p *parser) simple(s *stream) (*Simple, error) {
	c := s.next()
	switch {
	case isType(c, TokenHash):
		if !c.IsIDHash() {
			return nil, p.errAt(c, "an id selector must be an identifier")
		}
		return &Simple{Kind: KindID, Name: c.Value()}, nil
	case isDelim(c, '.'):
		n := s.peek()
		if !isType(n, TokenIdent) {
			return nil, p.errAt(c, "expected a class name")
		}
		s.next()
		return &Simple{Kind: KindClass, Name: n.Value()}, nil
	case isType(c, TokenOpenSquare):
		return p.attribute(c)
	case isType(c, TokenColon):
		return p.pseudo(s, c)
	case isDelim(c, '&'):
		p.sawAmp = true
		return &Simple{Kind: KindNesting, Parent: p.opt.Nest}, nil
	}
	return nil, p.errAt(c, "unexpected token")
}

// attribute parses '[' <wq-name> [<attr-matcher> [<string>|<ident>] <attr-modifier>?]? ']'
// (selectors-4 §6, §17).
func (p *parser) attribute(block ComponentValue) (*Simple, error) {
	s := &stream{v: block.Children()}
	s.skipWS()
	first := s.peek()
	prefix, name, ok, err := p.qname(s, true)
	if err != nil {
		return nil, err
	}
	if !ok || name == "*" {
		return nil, p.errAt(block, "expected an attribute name")
	}
	var ns Namespace
	if prefix != nil {
		if ns, err = p.resolveNS(prefix, first); err != nil {
			return nil, err
		}
		if ns.Kind == NSDefault && *prefix != "*" {
			// A prefix mapping to the default namespace still names that
			// namespace: the default does not apply to attributes.
			ns = Namespace{Kind: NSPrefix, Prefix: *prefix, URI: ns.URI}
		}
		if *prefix == "*" {
			ns = Namespace{Kind: NSAny}
		}
	}
	if !p.opt.XML {
		name = asciiLower(name)
	}
	sim := &Simple{Kind: KindAttribute, Name: name, NS: ns}
	s.skipWS()
	if s.atEnd() {
		return sim, nil
	}
	m := s.next()
	switch {
	case isDelim(m, '='):
		sim.Op = AttrEquals
	case m.Type() == TokenDelim && isDelim(s.peek(), '='):
		switch m.Value() {
		case "~":
			sim.Op = AttrIncludes
		case "|":
			sim.Op = AttrDashMatch
		case "^":
			sim.Op = AttrPrefix
		case "$":
			sim.Op = AttrSuffix
		case "*":
			sim.Op = AttrSubstring
		default:
			return nil, p.errAt(m, "unknown attribute matcher")
		}
		s.next()
	default:
		return nil, p.errAt(m, "expected an attribute matcher")
	}
	s.skipWS()
	v := s.next()
	if !isType(v, TokenIdent) && !isType(v, TokenString) {
		return nil, p.errAt(block, "expected an attribute value")
	}
	sim.Value = v.Value()
	s.skipWS()
	if f := s.peek(); isType(f, TokenIdent) {
		switch asciiLower(f.Value()) {
		case "i":
			sim.Case = AttrCaseInsensitive
		case "s":
			sim.Case = AttrCaseSensitive
		default:
			return nil, p.errAt(f, "unknown attribute modifier")
		}
		s.next()
		s.skipWS()
	}
	if !s.atEnd() {
		return nil, p.errAt(s.peek(), "unexpected token in attribute selector")
	}
	return sim, nil
}

// pseudo parses a pseudo-class or pseudo-element; colon is the first ':'.
func (p *parser) pseudo(s *stream, colon ComponentValue) (*Simple, error) {
	element := false
	if isType(s.peek(), TokenColon) {
		s.next()
		element = true
	}
	tok := s.next()
	if !isType(tok, TokenIdent) && !isType(tok, TokenFunction) {
		return nil, p.errAt(colon, "expected a pseudo-class or pseudo-element name")
	}
	fn := tok.Type() == TokenFunction
	name := asciiLower(tok.Value())
	sim := &Simple{Kind: KindPseudoClass, Name: name, HasArgs: fn}
	if !element && !fn && legacyPseudoElements[name] {
		element, sim.Legacy = true, true
	}
	if element {
		sim.Kind = KindPseudoElement
		if p.noPseudoElements {
			return nil, p.errAt(colon, "pseudo-elements are not allowed here")
		}
	}
	info, ok := lookupPseudo(name, element)
	if !ok {
		if element && !fn && strings.HasPrefix(name, "-webkit-") {
			// selectors-4 Appendix B: unknown -webkit- pseudo-elements are
			// valid and match nothing; they serialize in ASCII lowercase.
			sim.Pseudo = PseudoWebkitCustom
			return sim, nil
		}
		if element {
			return nil, p.errAt(colon, "unknown pseudo-element ::%s", name)
		}
		return nil, p.errAt(colon, "unknown pseudo-class :%s", name)
	}
	sim.Pseudo = info.id
	if p.insideHas && info.id == PseudoHas {
		return nil, p.errAt(colon, ":has() cannot be nested in :has()")
	}
	if !fn {
		if !info.ident {
			return nil, p.errAt(colon, "%s requires arguments", describe(sim))
		}
		return sim, nil
	}
	if info.args == argNone {
		return nil, p.errAt(colon, "%s takes no arguments", describe(sim))
	}
	args := tok.Children()
	if !anyValueOK(args) {
		return nil, p.errAt(tok, "invalid tokens in %s", describe(sim))
	}
	as := &stream{v: args}
	as.skipWS()
	if err := p.pseudoArgs(sim, info, as, tok); err != nil {
		return nil, err
	}
	as.skipWS()
	if !as.atEnd() {
		return nil, p.errAt(as.peek(), "unexpected token in %s", describe(sim))
	}
	return sim, nil
}

func (p *parser) pseudoArgs(sim *Simple, info pseudoInfo, s *stream, tok ComponentValue) error {
	saved := *p
	defer func() {
		p.noPseudoElements = saved.noPseudoElements
		p.insideCompoundPseudo = saved.insideCompoundPseudo
		p.insideHas = saved.insideHas
	}()
	var err error
	switch info.args {
	case argForgiving:
		p.noPseudoElements = true
		sim.Args, err = p.forgivingList(s, p.insideCompoundPseudo)
	case argList:
		p.noPseudoElements = true
		if p.insideCompoundPseudo {
			sim.Args, err = p.compoundList(s)
		} else {
			sim.Args, err = p.complexList(s, false)
		}
	case argRelative:
		if p.restrict != nil {
			return p.errAt(tok, ":has() is not allowed after a pseudo-element")
		}
		p.noPseudoElements, p.insideHas, p.insideCompoundPseudo = true, true, false
		sim.Args, err = p.relativeList(s)
	case argCompound:
		p.noPseudoElements, p.insideCompoundPseudo = true, true
		var cp *Compound
		if cp, err = p.compound(s); err == nil && cp == nil {
			err = p.errAt(tok, "%s requires a compound selector", describe(sim))
		}
		if err == nil {
			sim.Args = &List{Items: []*Complex{{Compounds: []*Compound{cp}, ContainsNesting: compoundHasNesting(cp)}}}
		}
	case argCompoundList:
		p.noPseudoElements, p.insideCompoundPseudo = true, true
		sim.Args, err = p.compoundList(s)
	case argNthOf, argNth:
		var a, b int
		if a, b, err = parseANB(s); err != nil {
			return p.errAt(tok, "%s: %v", describe(sim), err)
		}
		sim.Nth = &Nth{A: a, B: b}
		s.skipWS()
		if s.atEnd() {
			return nil
		}
		of := s.next()
		if info.args != argNthOf || !isType(of, TokenIdent) || asciiLower(of.Value()) != "of" {
			return p.errAt(of, "unexpected token in %s", describe(sim))
		}
		s.skipWS()
		p.noPseudoElements, p.insideCompoundPseudo = true, false
		sim.Args, err = p.complexList(s, false)
	case argIdent:
		c := s.next()
		if !isType(c, TokenIdent) {
			return p.errAt(tok, "%s requires an identifier", describe(sim))
		}
		sim.Idents = []string{c.Value()}
	case argIdentSeq:
		for !s.atEnd() {
			c := s.next()
			if !isType(c, TokenIdent) {
				return p.errAt(tok, "%s requires identifiers", describe(sim))
			}
			sim.Idents = append(sim.Idents, c.Value())
			s.skipWS()
		}
		if len(sim.Idents) == 0 {
			return p.errAt(tok, "%s requires identifiers", describe(sim))
		}
	case argIdentCommaList, argLang, argHeading:
		for {
			c := s.next()
			switch {
			case isType(c, TokenIdent) && info.args != argHeading:
				sim.Idents = append(sim.Idents, c.Value())
				sim.Strings = append(sim.Strings, false)
			case isType(c, TokenString) && info.args == argLang:
				sim.Idents = append(sim.Idents, c.Value())
				sim.Strings = append(sim.Strings, true)
			case isType(c, TokenNumber) && info.args == argHeading:
				v, integer, _ := c.Numeric()
				if !integer {
					return p.errAt(c, "%s levels must be integers", describe(sim))
				}
				sim.Ints = append(sim.Ints, clampInt(v))
			default:
				return p.errAt(tok, "invalid argument to %s", describe(sim))
			}
			s.skipWS()
			if s.atEnd() {
				break
			}
			if !isType(s.next(), TokenComma) {
				return p.errAt(tok, "invalid argument to %s", describe(sim))
			}
			s.skipWS()
		}
		if info.args != argLang {
			sim.Strings = nil // only :lang() mixes idents and strings
		}
	case argPicker:
		c := s.next()
		if !isType(c, TokenIdent) || asciiLower(c.Value()) != "select" {
			return p.errAt(tok, "::picker() takes 'select'")
		}
		sim.Idents = []string{"select"}
	case argScrollButton:
		c := s.next()
		switch {
		case isDelim(c, '*'):
			sim.Idents = []string{"*"}
		case isType(c, TokenIdent) && scrollButtonDirections[asciiLower(c.Value())]:
			sim.Idents = []string{asciiLower(c.Value())}
		default:
			return p.errAt(tok, "invalid ::scroll-button() direction")
		}
	case argViewTransition:
		err = p.viewTransitionName(sim, s, tok)
	}
	return err
}

var scrollButtonDirections = map[string]bool{
	"up": true, "down": true, "left": true, "right": true,
	"block-start": true, "block-end": true, "inline-start": true, "inline-end": true,
}

// viewTransitionName parses <pt-name-selector> <pt-class-selector>? |
// <pt-class-selector> (css-view-transitions-2): Idents[0] is the name ("*"
// for the universal one), the rest are classes.
func (p *parser) viewTransitionName(sim *Simple, s *stream, tok ComponentValue) error {
	c := s.peek()
	switch {
	case isDelim(c, '.'):
		sim.Idents = []string{"*"}
	case isDelim(c, '*'):
		s.next()
		sim.Idents = []string{"*"}
	case isType(c, TokenIdent) && isCustomIdent(c.Value()):
		s.next()
		sim.Idents = []string{c.Value()}
	default:
		return p.errAt(tok, "invalid view-transition name")
	}
	for !s.atEnd() && !isType(s.peek(), TokenWhitespace) {
		if !isDelim(s.next(), '.') {
			return p.errAt(tok, "invalid view-transition class")
		}
		c := s.next()
		if !isType(c, TokenIdent) || !isCustomIdent(c.Value()) {
			return p.errAt(tok, "invalid view-transition class")
		}
		sim.Idents = append(sim.Idents, c.Value())
	}
	return nil
}

// isCustomIdent excludes the CSS-wide keywords and "default"
// (css-values-4 §<custom-ident>).
func isCustomIdent(v string) bool {
	switch asciiLower(v) {
	case "initial", "inherit", "unset", "revert", "revert-layer", "default":
		return false
	}
	return true
}

// relativeList parses :has()'s unforgiving <relative-selector-list>.
func (p *parser) relativeList(s *stream) (*List, error) {
	l := &List{}
	for {
		lead := CombDescendant
		if peekCombinator(s) {
			var err error
			if lead, err = p.combinator(s); err != nil {
				return nil, err
			}
		}
		c, err := p.complex(s, false)
		if err != nil {
			return nil, err
		}
		c.Relative = lead
		if !atItemEnd(s) {
			return nil, p.errAt(s.peek(), "unexpected token")
		}
		l.Items = append(l.Items, c)
		if s.atEnd() {
			return l, nil
		}
		s.next()
		s.skipWS()
	}
}

func clampInt(v float64) int {
	const max, min = 1<<31 - 1, -1 << 31
	switch {
	case v > max:
		return max
	case v < min:
		return min
	}
	return int(v)
}
