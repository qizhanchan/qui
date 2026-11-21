package csssyntax

import (
	"errors"
	"strings"
)

// ErrSyntax is returned by the single-construct entry points ("parse a
// rule", "parse a declaration", "parse a component value") when the input
// does not hold exactly one such construct.
var ErrSyntax = errors.New("csssyntax: syntax error")

// MaxNesting bounds how deeply rule blocks nest. css-syntax-3 sets no limit;
// this one only exists so hostile input cannot exhaust the goroutine stack.
// A rule whose block would exceed it is dropped (its block is skipped as a
// component value), exactly like a rule that is invalid in its context.
// Component values themselves are consumed iteratively and have no limit.
const MaxNesting = 512

// Options supplies the context-dependent validity checks that css-syntax-3
// leaves to its callers ("if |rule| is valid in the current context"). The
// parent argument is the rule whose block is being parsed, or nil at the top
// level and in declaration lists. A nil Options, or a nil field, uses the
// matching Default* function.
type Options struct {
	ValidDeclaration   func(parent Rule, d *Declaration) bool
	ValidQualifiedRule func(parent Rule, r *QualifiedRule) bool
	ValidAtRule        func(parent Rule, r *AtRule) bool
}

// DefaultValidDeclaration accepts every declaration except a custom property
// whose value is not a <declaration-value> (css-variables-2 §2: no bad
// tokens, no unmatched closing brackets). Property-name knowledge belongs to
// the caller.
func DefaultValidDeclaration(_ Rule, d *Declaration) bool {
	if strings.HasPrefix(d.Name, "--") {
		return ValidDeclarationValue(d.Value)
	}
	return true
}

// DefaultValidQualifiedRule accepts every qualified rule.
func DefaultValidQualifiedRule(Rule, *QualifiedRule) bool { return true }

// DefaultValidAtRule accepts every at-rule except @charset, which is not a
// rule at all (css-syntax-3 §8.2) and never reaches the object model.
func DefaultValidAtRule(_ Rule, r *AtRule) bool { return !EqualFold(r.Name, "charset") }

// ValidDeclarationValue reports whether vs matches <declaration-value>?
// apart from the top-level ";" and "!" restrictions that consume-a-
// declaration already enforces: it rejects bad-string and bad-url tokens
// and unmatched ")", "]" or "}" tokens anywhere in the tree.
func ValidDeclarationValue(vs []ComponentValue) bool {
	for i := range vs {
		switch vs[i].Type {
		case BadString, BadURL, RightParen, RightBracket, RightBrace:
			return false
		case Function, LeftBrace, LeftBracket, LeftParen:
			if !ValidDeclarationValue(vs[i].Children) {
				return false
			}
		}
	}
	return true
}

// Parser runs the css-syntax-3 parser algorithms over a token stream
// (css-syntax-3 §5.3 "token stream"). Construct one with NewParser or
// NewTokenParser and call exactly one entry point; each consumes the whole
// stream.
type Parser struct {
	src   string
	toks  []Token
	i     int
	depth int
	opts  Options
	stack []cvFrame // scratch for iterative component-value consumption
	skip  []TokenType
}

type cvFrame struct {
	cv     ComponentValue
	closer TokenType
}

// NewParser preprocesses and tokenizes src ("normalize into a token stream",
// css-syntax-3 §5.4).
func NewParser(src string, opts *Options) *Parser {
	src = Preprocess(src)
	tk := Tokenizer{src: src}
	return NewTokenParser(tk.appendAll(make([]Token, 0, len(src)/4+1)), src, opts)
}

// NewTokenParser parses an existing token list. src is the preprocessed
// source the tokens' offsets refer to; it may be empty, in which case
// custom-property original text and the unicode-range re-tokenization are
// unavailable.
func NewTokenParser(toks []Token, src string, opts *Options) *Parser {
	p := &Parser{src: src, toks: toks}
	if opts != nil {
		p.opts = *opts
	}
	if p.opts.ValidDeclaration == nil {
		p.opts.ValidDeclaration = DefaultValidDeclaration
	}
	if p.opts.ValidQualifiedRule == nil {
		p.opts.ValidQualifiedRule = DefaultValidQualifiedRule
	}
	if p.opts.ValidAtRule == nil {
		p.opts.ValidAtRule = DefaultValidAtRule
	}
	return p
}

// Source returns the preprocessed source the parser's offsets refer to.
func (p *Parser) Source() string { return p.src }

// ---- token stream operations (css-syntax-3 §5.3) ----

func (p *Parser) nextType() TokenType {
	if p.i < len(p.toks) {
		return p.toks[p.i].Type
	}
	return EOF
}

func (p *Parser) next() Token {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	n := int32(len(p.src))
	if len(p.toks) > 0 && p.toks[len(p.toks)-1].End > n {
		n = p.toks[len(p.toks)-1].End
	}
	return Token{Type: EOF, Start: n, End: n}
}

func (p *Parser) empty() bool { return p.i >= len(p.toks) }

func (p *Parser) discard() {
	if p.i < len(p.toks) {
		p.i++
	}
}

func (p *Parser) discardWhitespace() {
	for p.i < len(p.toks) && p.toks[p.i].Type == Whitespace {
		p.i++
	}
}

// lastEnd is the end offset of the last consumed token.
func (p *Parser) lastEnd() int32 {
	if p.i > 0 && p.i <= len(p.toks) {
		return p.toks[p.i-1].End
	}
	return p.next().Start
}

func mirror(t TokenType) TokenType {
	switch t {
	case LeftBrace:
		return RightBrace
	case LeftBracket:
		return RightBracket
	}
	return RightParen // LeftParen, Function
}

func isOpener(t TokenType) bool {
	return t == Function || t == LeftBrace || t == LeftBracket || t == LeftParen
}

// ---- entry points (css-syntax-3 §5.4) ----

// ParseStylesheet implements "parse a stylesheet" (css-syntax-3 §5.4.3).
func ParseStylesheet(src string, opts *Options) *Stylesheet {
	p := NewParser(src, opts)
	return &Stylesheet{Rules: p.ParseStylesheetContents(), Source: p.src}
}

// ParseStylesheetContents implements "parse a stylesheet's contents"
// (css-syntax-3 §5.4.4).
func (p *Parser) ParseStylesheetContents() []Rule { return p.consumeStylesheetContents() }

// ParseRule implements "parse a rule" (css-syntax-3 §5.4.6).
func ParseRule(src string, opts *Options) (Rule, error) { return NewParser(src, opts).ParseRule() }

// ParseRule implements "parse a rule" (css-syntax-3 §5.4.6).
func (p *Parser) ParseRule() (Rule, error) {
	p.discardWhitespace()
	if p.empty() {
		return nil, ErrSyntax
	}
	var rule Rule
	if p.nextType() == AtKeyword {
		r := p.consumeAtRule(false, nil)
		if r == nil {
			return nil, ErrSyntax
		}
		rule = r
	} else {
		r, st := p.consumeQualifiedRule(EOF, false, nil)
		if st != ruleOK {
			return nil, ErrSyntax
		}
		rule = r
	}
	p.discardWhitespace()
	if !p.empty() {
		return nil, ErrSyntax
	}
	return rule, nil
}

// ParseDeclarationList implements "parse a list of declarations"
// (css-syntax-3 §5.4.5), the entry point for style attributes and cssText:
// at-rules are consumed and dropped, nested rules are not recognised.
func ParseDeclarationList(src string, opts *Options) []Declaration {
	return NewParser(src, opts).ParseDeclarationList()
}

// ParseDeclarationList implements "parse a list of declarations".
func (p *Parser) ParseDeclarationList() []Declaration {
	var decls []Declaration
	for !p.empty() {
		p.discardWhitespace()
		switch p.nextType() {
		case EOF:
		case Semicolon:
			p.discard()
		case AtKeyword:
			p.consumeAtRule(false, nil)
		default:
			if d, ok := p.consumeDeclaration(false, nil); ok {
				decls = append(decls, d)
			}
		}
	}
	return decls
}

// ParseBlockContents runs "consume a block's contents" (css-syntax-3 §5.5.5)
// over the whole input, as if it were the inside of a style rule's block:
// declarations and nested rules mix, and later declaration runs become
// NestedDeclarations (css-nesting-1 §3.2). A stray "}" at the top level,
// which would end a real block, is dropped as a parse error and parsing
// continues. (css-syntax-3 removed the old "parse a block's contents" entry
// point; this is its natural replacement for nesting-aware callers.)
func ParseBlockContents(src string, opts *Options) Block {
	return NewParser(src, opts).ParseBlockContents(nil)
}

// ParseBlockContents parses the whole stream as block contents of parent
// (which may be nil).
func (p *Parser) ParseBlockContents(parent Rule) Block {
	var b blockBuilder
	for {
		p.consumeBlockContents(parent, &b)
		if p.empty() {
			return b.finish()
		}
		p.discard() // stray "}"
	}
}

// ParseDeclaration implements "parse a declaration" (css-syntax-3 §5.4.7).
func ParseDeclaration(src string, opts *Options) (Declaration, error) {
	return NewParser(src, opts).ParseDeclaration()
}

// ParseDeclaration implements "parse a declaration".
func (p *Parser) ParseDeclaration() (Declaration, error) {
	p.discardWhitespace()
	if p.empty() {
		return Declaration{}, ErrSyntax
	}
	d, ok := p.consumeDeclaration(false, nil)
	if !ok {
		return Declaration{}, ErrSyntax
	}
	p.discardWhitespace()
	if !p.empty() {
		return Declaration{}, ErrSyntax
	}
	return d, nil
}

// ParseComponentValue implements "parse a component value" (css-syntax-3
// §5.4.8).
func ParseComponentValue(src string) (ComponentValue, error) {
	return NewParser(src, nil).ParseComponentValue()
}

// ParseComponentValue implements "parse a component value".
func (p *Parser) ParseComponentValue() (ComponentValue, error) {
	p.discardWhitespace()
	if p.empty() {
		return ComponentValue{}, ErrSyntax
	}
	v := p.consumeComponentValue()
	p.discardWhitespace()
	if !p.empty() {
		return ComponentValue{}, ErrSyntax
	}
	return v, nil
}

// ParseComponentValues implements "parse a list of component values"
// (css-syntax-3 §5.4.9).
func ParseComponentValues(src string) []ComponentValue {
	return NewParser(src, nil).ParseComponentValues()
}

// ParseComponentValues implements "parse a list of component values".
func (p *Parser) ParseComponentValues() []ComponentValue {
	return p.consumeComponentValues(EOF, false)
}

// ParseCommaSeparatedComponentValues implements "parse a comma-separated
// list of component values" (css-syntax-3 §5.4.10).
func ParseCommaSeparatedComponentValues(src string) [][]ComponentValue {
	return NewParser(src, nil).ParseCommaSeparatedComponentValues()
}

// ParseCommaSeparatedComponentValues implements "parse a comma-separated
// list of component values".
func (p *Parser) ParseCommaSeparatedComponentValues() [][]ComponentValue {
	var groups [][]ComponentValue
	for !p.empty() {
		groups = append(groups, p.consumeComponentValues(Comma, false))
		p.discard()
	}
	return groups
}

// ParseUnicodeRangeValue implements "consume the value of a unicode-range
// descriptor" (css-syntax-3 §5.5.12): src is re-tokenized with unicode
// ranges allowed.
func ParseUnicodeRangeValue(src string) []ComponentValue {
	src = Preprocess(src)
	tk := Tokenizer{src: src, UnicodeRanges: true}
	p := NewTokenParser(tk.appendAll(nil), src, nil)
	return p.consumeComponentValues(EOF, false)
}

// ---- parser algorithms (css-syntax-3 §5.5) ----

// consumeStylesheetContents: css-syntax-3 §5.5.1.
func (p *Parser) consumeStylesheetContents() []Rule {
	var rules []Rule
	for {
		switch p.nextType() {
		case Whitespace, CDO, CDC:
			p.discard()
		case EOF:
			return rules
		case AtKeyword:
			if r := p.consumeAtRule(false, nil); r != nil {
				rules = append(rules, r)
			}
		default:
			if r, st := p.consumeQualifiedRule(EOF, false, nil); st == ruleOK {
				rules = append(rules, r)
			}
		}
	}
}

// consumeAtRule: css-syntax-3 §5.5.2. It returns nil for "nothing".
func (p *Parser) consumeAtRule(nested bool, parent Rule) *AtRule {
	t := p.next()
	p.discard()
	r := &AtRule{Name: t.Value, Start: t.Start}
	for {
		switch p.nextType() {
		case Semicolon, EOF:
			p.discard()
			r.End = p.lastEnd()
			if p.opts.ValidAtRule(parent, r) {
				return r
			}
			return nil
		case RightBrace:
			if nested {
				r.End = p.lastEnd()
				if p.opts.ValidAtRule(parent, r) {
					return r
				}
				return nil
			}
			r.Prelude = append(r.Prelude, ComponentValue{Token: p.next()})
			p.discard()
		case LeftBrace:
			if p.depth >= MaxNesting {
				p.skipComponentValue()
				return nil
			}
			r.Block = new(Block)
			*r.Block = p.consumeBlock(r)
			r.End = p.lastEnd()
			if p.opts.ValidAtRule(parent, r) {
				return r
			}
			return nil
		default:
			r.Prelude = append(r.Prelude, p.consumeComponentValue())
		}
	}
}

type ruleStatus uint8

const (
	ruleNothing ruleStatus = iota
	ruleInvalid            // css-syntax-3 "invalid rule error"
	ruleOK
)

// consumeQualifiedRule: css-syntax-3 §5.5.3. stop is the stop token, or EOF
// for none.
func (p *Parser) consumeQualifiedRule(stop TokenType, nested bool, parent Rule) (*QualifiedRule, ruleStatus) {
	r := &QualifiedRule{Start: p.next().Start}
	for {
		switch tt := p.nextType(); {
		case tt == EOF || tt == stop:
			return nil, ruleNothing // parse error
		case tt == RightBrace:
			if nested {
				return nil, ruleNothing // parse error
			}
			r.Prelude = append(r.Prelude, ComponentValue{Token: p.next()})
			p.discard()
		case tt == LeftBrace:
			if looksLikeCustomProperty(r.Prelude) {
				if nested {
					p.consumeBadDeclarationRemnants(true)
				} else {
					p.skipComponentValue() // consume a block, discard it
				}
				return nil, ruleNothing
			}
			if p.depth >= MaxNesting {
				p.skipComponentValue()
				return nil, ruleInvalid
			}
			r.Block = p.consumeBlock(r)
			r.End = p.lastEnd()
			if p.opts.ValidQualifiedRule(parent, r) {
				return r, ruleOK
			}
			return nil, ruleInvalid
		default:
			r.Prelude = append(r.Prelude, p.consumeComponentValue())
		}
	}
}

// looksLikeCustomProperty: the first two non-whitespace prelude values are
// an ident starting with "--" and a colon (css-syntax-3 §5.5.3).
func looksLikeCustomProperty(prelude []ComponentValue) bool {
	n := 0
	for i := range prelude {
		if prelude[i].Type == Whitespace {
			continue
		}
		switch n {
		case 0:
			if prelude[i].Type != Ident || !strings.HasPrefix(prelude[i].Value, "--") {
				return false
			}
		case 1:
			return prelude[i].Type == Colon
		}
		n++
	}
	return false
}

// consumeBlock: css-syntax-3 §5.5.4. The next token is "{".
func (p *Parser) consumeBlock(parent Rule) Block {
	p.discard()
	p.depth++
	var b blockBuilder
	p.consumeBlockContents(parent, &b)
	p.depth--
	p.discard()
	return b.finish()
}

// blockBuilder materialises "consume a block's contents" output: a list of
// rules and declaration lists, the first declaration list (when it is the
// first item) becoming the rule's declarations and every other one a nested
// declarations rule (css-syntax-3 §5.5.3, css-nesting-1 §3.2).
type blockBuilder struct {
	b        Block
	haveItem bool // something (rule or declaration list) was emitted
	decls    []Declaration
}

func (bb *blockBuilder) flush() {
	if len(bb.decls) == 0 {
		return
	}
	if !bb.haveItem {
		bb.b.Decls = bb.decls
	} else {
		bb.b.Rules = append(bb.b.Rules, &NestedDeclarations{Decls: bb.decls})
	}
	bb.haveItem = true
	bb.decls = nil
}

func (bb *blockBuilder) addRule(r Rule) {
	bb.b.Rules = append(bb.b.Rules, r)
	bb.haveItem = true
}

func (bb *blockBuilder) finish() Block {
	bb.flush()
	return bb.b
}

// consumeBlockContents: css-syntax-3 §5.5.5.
func (p *Parser) consumeBlockContents(parent Rule, b *blockBuilder) {
	for {
		switch p.nextType() {
		case Whitespace, Semicolon:
			p.discard()
		case EOF, RightBrace:
			return
		case AtKeyword:
			b.flush()
			if r := p.consumeAtRule(true, parent); r != nil {
				b.addRule(r)
			}
		default:
			mark := p.i
			if d, ok := p.consumeDeclaration(true, parent); ok {
				b.decls = append(b.decls, d)
				continue
			}
			p.i = mark
			r, st := p.consumeQualifiedRule(Semicolon, true, parent)
			switch st {
			case ruleInvalid:
				b.flush()
			case ruleOK:
				b.flush()
				b.addRule(r)
			}
		}
	}
}

// consumeDeclaration: css-syntax-3 §5.5.6.
//
// With nested set the only caller is consume-a-block's-contents, which
// restores its mark whenever nothing is returned, so the tokens consumed on
// a failure path do not matter. Skipping "consume the remnants of a bad
// declaration" there is the implementation note's first early exit and
// keeps deeply nested rules linear.
func (p *Parser) consumeDeclaration(nested bool, parent Rule) (Declaration, bool) {
	start := p.next()
	if start.Type != Ident {
		if !nested {
			p.consumeBadDeclarationRemnants(false)
		}
		return Declaration{}, false
	}
	p.discard()
	d := Declaration{Name: start.Value, Start: start.Start}
	p.discardWhitespace()
	if p.nextType() != Colon {
		if !nested {
			p.consumeBadDeclarationRemnants(false)
		}
		return Declaration{}, false
	}
	p.discard()
	p.discardWhitespace()
	custom := strings.HasPrefix(d.Name, "--")
	value, ok := p.consumeDeclarationValue(nested, nested && !custom)
	d.End = p.lastEnd()
	if !ok {
		return Declaration{}, false
	}
	value, d.Important = stripImportant(value)
	for len(value) > 0 && value[len(value)-1].Type == Whitespace {
		value = value[:len(value)-1]
	}
	d.Value = value
	if len(value) > 0 {
		d.End = value[len(value)-1].End
	}
	switch {
	case custom:
		if len(value) > 0 && p.src != "" {
			d.OriginalText = p.src[value[0].Start:value[len(value)-1].End]
		}
	case hasBlockAndMore(value):
		return Declaration{}, false
	case EqualFold(d.Name, "unicode-range"):
		if len(value) > 0 && p.src != "" {
			d.Value = ParseUnicodeRangeValue(p.src[value[0].Start:value[len(value)-1].End])
		}
	}
	if !p.opts.ValidDeclaration(parent, &d) {
		return Declaration{}, false
	}
	return d, true
}

// consumeDeclarationValue is "consume a list of component values" with ";"
// as the stop token (consume-a-declaration step 5). With earlyExit set
// (nested, non-custom declarations whose failure is followed by a reparse as
// a rule), it gives up as soon as the value can no longer satisfy step 8 —
// a {}-block next to any other non-whitespace value — which is the
// implementation note's early exit and keeps "a:b{…}" nesting linear. The
// tokens consumed before giving up are irrelevant: the caller restores its
// mark.
func (p *Parser) consumeDeclarationValue(nested, earlyExit bool) ([]ComponentValue, bool) {
	var vs []ComponentValue
	sawOther, sawBlock := false, false
	for {
		switch tt := p.nextType(); {
		case tt == EOF || tt == Semicolon:
			return vs, true
		case tt == RightBrace:
			if nested {
				return vs, true
			}
			vs = append(vs, ComponentValue{Token: p.next()}) // parse error
			p.discard()
			sawOther = true
		default:
			if earlyExit && tt != Whitespace {
				if tt == LeftBrace {
					if sawOther || sawBlock {
						return nil, false
					}
					sawBlock = true
				} else if sawBlock && tt != Delim && tt != Ident {
					// After a whole-value {}-block only "!important" may
					// follow; let anything delim/ident-shaped fall through
					// to the exact check after !important removal.
					return nil, false
				} else {
					sawOther = true
				}
			}
			vs = append(vs, p.consumeComponentValue())
		}
	}
}

// stripImportant implements consume-a-declaration step 6.
func stripImportant(vs []ComponentValue) ([]ComponentValue, bool) {
	j := len(vs) - 1
	for j >= 0 && vs[j].Type == Whitespace {
		j--
	}
	k := j - 1
	for k >= 0 && vs[k].Type == Whitespace {
		k--
	}
	if k < 0 || !vs[k].IsDelim('!') || !vs[j].IsIdent("important") {
		return vs, false
	}
	out := append(vs[:k], vs[k+1:j]...)
	return append(out, vs[j+1:]...), true
}

// hasBlockAndMore: a top-level {}-block plus any other non-whitespace value
// (consume-a-declaration step 8).
func hasBlockAndMore(vs []ComponentValue) bool {
	blocks, other := 0, 0
	for i := range vs {
		switch vs[i].Type {
		case Whitespace:
		case LeftBrace:
			blocks++
		default:
			other++
		}
	}
	return blocks > 0 && blocks+other > 1
}

// consumeBadDeclarationRemnants: css-syntax-3 §5.5.6.
func (p *Parser) consumeBadDeclarationRemnants(nested bool) {
	for {
		switch p.nextType() {
		case EOF:
			return
		case Semicolon:
			p.discard()
			return
		case RightBrace:
			if nested {
				return
			}
			p.discard()
		default:
			p.skipComponentValue()
		}
	}
}

// consumeComponentValues: css-syntax-3 §5.5.7. stop is the stop token, or
// EOF for none.
func (p *Parser) consumeComponentValues(stop TokenType, nested bool) []ComponentValue {
	var vs []ComponentValue
	for {
		switch tt := p.nextType(); {
		case tt == EOF || tt == stop:
			return vs
		case tt == RightBrace:
			if nested {
				return vs
			}
			vs = append(vs, ComponentValue{Token: p.next()}) // parse error
			p.discard()
		default:
			vs = append(vs, p.consumeComponentValue())
		}
	}
}

// consumeComponentValue: css-syntax-3 §5.5.8–§5.5.10, iteratively, so
// nesting depth costs heap rather than stack.
func (p *Parser) consumeComponentValue() ComponentValue {
	t := p.next()
	p.discard()
	if !isOpener(t.Type) {
		return ComponentValue{Token: t}
	}
	stack := append(p.stack[:0], cvFrame{cv: ComponentValue{Token: t}, closer: mirror(t.Type)})
	defer func() { p.stack = stack[:0] }()
	for {
		top := &stack[len(stack)-1]
		n := p.next()
		var done ComponentValue
		switch {
		case n.Type == EOF:
			top.cv.Flags |= FlagUnclosed // parse error
			top.cv.End = p.lastEnd()
			done = top.cv
		case n.Type == top.closer:
			p.discard()
			top.cv.End = n.End
			done = top.cv
		case isOpener(n.Type):
			p.discard()
			stack = append(stack, cvFrame{cv: ComponentValue{Token: n}, closer: mirror(n.Type)})
			continue
		default:
			p.discard()
			top.cv.Children = append(top.cv.Children, ComponentValue{Token: n})
			continue
		}
		stack[len(stack)-1] = cvFrame{}
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			return done
		}
		parent := &stack[len(stack)-1]
		parent.cv.Children = append(parent.cv.Children, done)
	}
}

// skipComponentValue consumes one component value without building it.
func (p *Parser) skipComponentValue() {
	t := p.next()
	p.discard()
	if !isOpener(t.Type) {
		return
	}
	stack := append(p.skip[:0], mirror(t.Type))
	for len(stack) > 0 {
		n := p.nextType()
		switch {
		case n == EOF:
			stack = stack[:0]
		case n == stack[len(stack)-1]:
			p.discard()
			stack = stack[:len(stack)-1]
		case isOpener(n):
			p.discard()
			stack = append(stack, mirror(n))
		default:
			p.discard()
		}
	}
	p.skip = stack
}
