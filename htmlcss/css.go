package htmlcss

import (
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Declaration is a single CSS property/value pair, plus its !important flag.
type Declaration struct {
	Property  string
	Value     string
	Important bool
}

// combinator links one compound selector to the compound on its left.
type combinator uint8

const (
	combDescendant combinator = iota // "a b"   (whitespace)
	combChild                        // "a > b"
	combAdjacent                     // "a + b"
	combSibling                      // "a ~ b"
)

// attrMatch is the operator of an attribute selector.
type attrMatch uint8

const (
	attrExists   attrMatch = iota // [attr]
	attrEquals                    // [attr=val]
	attrPrefix                    // [attr^=val]
	attrSuffix                    // [attr$=val]
	attrSubstr                    // [attr*=val]
	attrWord                      // [attr~=val]  (space-separated word list)
	attrDashHyph                  // [attr|=val]  (val or val-...)
)

// attrSelector is one `[name op val]` clause.
type attrSelector struct {
	name string
	op   attrMatch
	val  string
	ci   bool // trailing `i` flag — match values case-insensitively
}

// pseudoKind classifies a parsed pseudo-class.
type pseudoKind uint8

const (
	pseudoHover            pseudoKind = iota // :hover        (state variant)
	pseudoFocus                              // :focus        (state variant)
	pseudoActive                             // :active       (state variant)
	pseudoFocusVisible                       // :focus-visible (keyboard focus only)
	pseudoRoot                               // :root (document root element)
	pseudoFirstChild                         // :first-child
	pseudoLastChild                          // :last-child
	pseudoOnlyChild                          // :only-child
	pseudoNthChild                           // :nth-child(An+B) — uses a, b
	pseudoNthOfType                          // :nth-of-type(An+B) — uses a, b (per-tag)
	pseudoChecked                            // :checked  (attribute-driven)
	pseudoDisabled                           // :disabled (attribute-driven)
	pseudoEnabled                            // :enabled   (a control without `disabled`)
	pseudoRequired                           // :required  (control with `required`)
	pseudoOptional                           // :optional  (control without `required`)
	pseudoReadOnly                           // :read-only (not user-alterable)
	pseudoReadWrite                          // :read-write (editable control)
	pseudoNthLastChild                       // :nth-last-child(An+B) — from the end
	pseudoEmpty                              // :empty (no element/text children)
	pseudoHas                                // :has(rel, …) — relative selectors in args
	pseudoNot                                // :not(sel, …)  — uses args
	pseudoIs                                 // :is() / :matches() / :-webkit-any() — uses args
	pseudoWhere                              // :where() — like :is, zero specificity
	pseudoLink                               // :link / :any-link (a / area with href)
	pseudoFirstOfType                        // :first-of-type
	pseudoLastOfType                         // :last-of-type
	pseudoOnlyOfType                         // :only-of-type
	pseudoNthLastOfType                      // :nth-last-of-type(An+B)
	pseudoPlaceholderShown                   // :placeholder-shown
	pseudoLang                               // :lang(xx) — uses raw arg (lang)
	pseudoAlways                             // pseudo-classes that always hold here (:defined, :valid, :dir(ltr))
	pseudoHost
	pseudoHostContext
	pseudoScope       // :scope — the scoping root, else the document element
	pseudoUnsupported // parsed but not evaluable → never matches
)

// pseudoSelector is a parsed pseudo-class. Structural pseudos evaluate at
// match time; state pseudos (hover/focus/active) participate only when the
// corresponding state flag is set during resolution.
type pseudoSelector struct {
	kind pseudoKind
	a, b int // :nth-child An+B coefficients
	// args is the selector list of :not() / :has(). For :has each entry is
	// a RELATIVE selector: parts[0].comb is its relation to the anchor
	// element (descendant unless written `> x`, `+ x`, `~ x`).
	args []Selector
	raw  string // original name, for diagnostics
}

// simpleSelector is one compound selector part (e.g. "div.card#main[type=x]:hover"):
// an optional tag plus any number of classes, ids, attribute clauses and
// pseudo-classes.
type simpleSelector struct {
	tag        string // "" or "*" means any
	id         string
	classes    []string
	attrs      []attrSelector
	pseudos    []pseudoSelector
	slotArgs   []Selector
	partName   string
	pseudoElem string // "before" / "after" (empty = none); targets a pseudo-element
}

// compound is one compound selector plus the combinator joining it to the
// PREVIOUS compound in the chain. The first compound's comb is
// combDescendant and is unused by matching.
type compound struct {
	comb combinator
	sel  simpleSelector
}

// Selector is a combinator chain of compound parts. "nav > ul li" parses to
// three compounds; matching walks right-to-left honoring each combinator.
type Selector struct {
	treeScoped bool
	scope      *El
	parts      []compound
}

// Rule is a group of selectors sharing a declaration block.
type Rule struct {
	Containers   []string // enclosing @container conditions, outermost first
	Selectors    []Selector
	Declarations []Declaration
	// Layer is the rule's cascade layer: 0 unlayered, else the layer's
	// rank (1 = first declared). Unlayered rules beat every layer; a later
	// layer beats an earlier one — before specificity is compared.
	Layer int
}

// selectorState is the interactive state passed into matching so state
// pseudo-classes (:hover/:focus/:active) select the right variant. The
// zero value is the resting state (no interactive pseudo matches).
//
// Subject vs non-subject: hover/focus/active describe the SUBJECT's own
// state. Non-subject (ancestor / preceding-sibling) compounds are gated
// separately — see matchesElement's compState:
//   - the subject's state propagates to ANCESTOR compounds only where CSS
//     implies it (hovering/pressing an element hovers/activates its
//     ancestors; :focus is normalized from :focus-within, so a focused
//     subject counts as focus-within every ancestor) — never to siblings;
//   - ancestorHover/Focus/Active turn the pseudo on for ALL non-subject
//     compounds at once (the union variants used for sensitivity checks);
//   - hoverNodes/focusNodes/activeNodes scope the pseudo to SPECIFIC nodes,
//     answering "does exactly this set of hovered/focused/pressed elements
//     activate the rule?" — the per-trigger variants (El.ancestorStateVariant).
type selectorState struct {
	scope *El
	// scopeRoot is the scoping root :scope represents (selectors-4
	// §the-scope-pseudo): the element querySelector*/matches/closest were
	// called on. nil means there is none — style rules — and :scope then
	// matches the document element, like :root.
	scopeRoot *Node
	hover     bool
	focus     bool
	active    bool
	// focusVisible narrows focus to keyboard focus (:focus-visible).
	focusVisible bool
	// noFocusWithin keeps :focus-within from matching (FocusOptIn: only a
	// real :focus rule makes an element a focus target).
	noFocusWithin bool

	ancestorHover  bool
	ancestorFocus  bool
	ancestorActive bool

	hoverNodes  []*Node
	focusNodes  []*Node
	activeNodes []*Node
}

func nodeIn(list []*Node, n *Node) bool {
	for _, x := range list {
		if x == n {
			return true
		}
	}
	return false
}

// stateSel indexes one selector that carries an interactive-state pseudo on
// a NON-subject compound (`.row:hover .del`), with which states it gates on.
// Trigger discovery (Stylesheet.stateTriggersFor) scans only these.
type stateSel struct {
	sel     Selector
	h, f, a bool
}

// Stylesheet is an ordered list of rules (source order is preserved and
// used as the final cascade tie-breaker).
type Stylesheet struct {
	ContainerConditions []string
	// Properties are document-local @property registrations.
	Properties   map[string]PropertyDef
	FontFamilies map[string]string
	Rules        []Rule
	// FontFaces holds each @font-face rule's descriptors (font-family,
	// src, font-weight, font-style, unicode-range, …) for the host to load.
	FontFaces [][]Declaration
	// Keyframes holds the @keyframes rules by name (CSS Animations).
	Keyframes map[string][]keyframe
	// idx buckets Rules by their selectors' subject (see ruleIndex);
	// built lazily, rebuilt when Rules changes.
	idxMu sync.Mutex
	idx   *ruleIndex
	// counterUse memoizes sheetUsesCounters (counters.go).
	counterUse counterUseEntry
	// HasHas is true when any selector uses :has(). Unlike ordinary supported
	// selectors, :has makes an element's match depend on descendants, so a
	// mutation may invalidate every ancestor up to its top-level style root.
	HasHas bool
	// HasSiblingCombinator is true when any selector uses "+" or "~": an
	// element's attributes then decide how its following siblings match.
	HasSiblingCombinator bool
	// HasDisplayContents is true when any rule declares display: contents
	// (parents then look through such children when laying out).
	HasDisplayContents bool
	// HasStructural is true when any selector depends on an element's
	// position among its siblings or on its children existing
	// (:first-child, :last-child, :only-child, :nth-*, :empty) or uses a
	// sibling combinator: changing a children list may then restyle the
	// siblings that stay.
	HasStructural bool
	// structKeys keys the elements those selectors can concern (see
	// StructuralRelevant).
	structKeys structKeys
	// hasKeys are the compounds carrying a :has() — the elements whose
	// match a change below or beside them can flip (StyleEngine.hasScope).
	hasKeys structKeys
	// hasCtxKeys stand in for a keyless :has() compound written below
	// another (`.menu :has(> svg)`): its subject is some descendant of an
	// element carrying one of these.
	hasCtxKeys structKeys
	// HasHover / HasFocus / HasActive are true when any rule is gated on the
	// matching interactive pseudo, so style resolution knows to compute the
	// corresponding per-element state variant.
	HasHover  bool
	HasFocus  bool
	HasActive bool
	// HasFocusVisible is true when a rule's subject is gated on
	// :focus-visible — gates the FocusVisible variant.
	HasFocusVisible bool
	// HasFocusWithin is true when a selector uses :focus-within — only then
	// can a focus variant come from it alone (ComputedStyle.FocusOptIn).
	HasFocusWithin bool
	// HasAncestorHover / Focus / Active are true when some selector carries
	// the state pseudo on a NON-subject compound (`.row:hover .del`) — gates
	// computing the per-element AncestorHover/Focus/Active union variants.
	HasAncestorHover  bool
	HasAncestorFocus  bool
	HasAncestorActive bool
	// stateSels are the selectors behind HasAncestor*; hasSiblingStateSel is
	// true when one of them reaches its state compound through a sibling
	// combinator (`.a:hover ~ .b`), so trigger discovery must also consider
	// preceding siblings, not just ancestors.
	stateSels          []stateSel
	hasSiblingStateSel bool
}

// stateTriggersFor reports which of cand's interactive states activate a
// non-subject state rule on n — i.e. whether some `cand…:hover … n` (resp.
// :focus/:active) rule matches n exactly because cand is in that state.
// Lets an ancestor-state reveal be scoped to the element(s) the selector
// names, not any hovered/focused ancestor on the hit path. want* skip the
// states the caller doesn't care about. Limitation: a rule needing TWO
// state compounds at once (`.a:hover .b:hover .c`) never reports a trigger
// (each candidate is tested alone).
func (s *Stylesheet) stateTriggersFor(n, cand *Node, wantH, wantF, wantA bool) (h, f, a bool) {
	if n == nil || cand == nil {
		return
	}
	nodes := []*Node{cand}
	for _, ss := range s.stateSels {
		if ss.h && wantH && !h && ss.sel.matchesElement(n, selectorState{hoverNodes: nodes}) {
			h = true
		}
		if ss.f && wantF && !f && ss.sel.matchesElement(n, selectorState{focusNodes: nodes}) {
			f = true
		}
		if ss.a && wantA && !a && ss.sel.matchesElement(n, selectorState{activeNodes: nodes}) {
			a = true
		}
		if (!wantH || h) && (!wantF || f) && (!wantA || a) {
			break
		}
	}
	return
}

// defaultViewportWidth sizes @media evaluation when no viewport is supplied
// (a typical desktop width). Render/Mount pass the real window width.
const defaultViewportWidth = 1280

// ParseCSS parses a stylesheet, evaluating @media blocks against a default
// desktop viewport width. Other at-rules (@font-face/@keyframes/…) are skipped.
func ParseCSS(src string) *Stylesheet {
	return ParseCSSViewport(src, defaultViewportWidth)
}

// ParseCSSViewport parses a stylesheet, evaluating @media (min-width/max-width)
// against viewportW. Matching @media blocks are flattened into the sheet after
// the base rules (so they win same-specificity ties, matching CSS source order).
// Non-@media at-rules are skipped. Evaluation is one-shot at parse time (not
// reactive to window resize).
func ParseCSSViewport(src string, viewportW float32) *Stylesheet {
	return parseCSSIn(src, viewportSize{viewportW, defaultViewport()[1]})
}

// parseCSSIn is ParseCSSViewport for a document's viewport: @media and
// vw / vh units evaluate against vp.
func parseCSSIn(src string, vp viewportSize) *Stylesheet {
	if vp[0] <= 0 {
		vp[0] = defaultViewportWidth
	}
	if vp[1] <= 0 {
		vp[1] = defaultViewport()[1]
	}
	viewportW := vp[0]
	sheet := &Stylesheet{}
	ctx := &cssParseCtx{viewportW: viewportW, viewportH: vp[1], layers: map[string]int{}}
	ctx.parseBlock(stripComments(src), sheet, 0, nil)
	ctx.rankLayers(sheet)
	return sheet
}

// cssParseCtx carries what a stylesheet parse shares across nested
// blocks: the viewport @media / @container evaluate against, and the
// cascade layers.
type cssParseCtx struct {
	viewportW float32
	viewportH float32
	// layers maps a layer's full name (`a.b` for b nested in a) to its id
	// (1-based, by first appearance); layerParent[id-1] is the id of the
	// layer it is nested in (0 at top level). rankLayers turns ids into
	// cascade ranks once the whole sheet is read.
	layers      map[string]int
	layerNames  []string
	layerParent []int
	anonLayer   int
	containers  []string
}

// layerID returns the id of the layer named name inside the layer parent
// (0: top level), declaring it — and, for a dotted name, each ancestor —
// on first appearance. An anonymous layer (empty name) is a fresh one
// each time (css-cascade-5 §6.4.1).
func (c *cssParseCtx) layerID(name string, parent int) int {
	if name == "" {
		c.anonLayer++
		name = "\x00anon" + strconv.Itoa(c.anonLayer)
	}
	id := parent
	for _, part := range strings.Split(name, ".") {
		part = strings.TrimSpace(part)
		full := part
		if id > 0 {
			full = c.layerNames[id-1] + "." + part
		}
		if r, ok := c.layers[full]; ok {
			id = r
			continue
		}
		c.layerNames = append(c.layerNames, full)
		c.layerParent = append(c.layerParent, id)
		id = len(c.layerNames)
		c.layers[full] = id
	}
	return id
}

// rankLayers replaces each rule's layer id with its cascade rank. Layers
// order by first declaration among siblings, and a layer's own rules come
// after all of its sublayers (css-cascade-5 §6.4.3, "layer order": a
// post-order walk), so `@layer a { @layer b {…} …}` ranks a.b below a.
func (c *cssParseCtx) rankLayers(sheet *Stylesheet) {
	n := len(c.layerNames)
	if n == 0 {
		return
	}
	children := make([][]int, n+1) // index 0: top level
	for i, p := range c.layerParent {
		children[p] = append(children[p], i+1)
	}
	rank := make([]int, n+1)
	next := 1
	var walk func(id int)
	walk = func(id int) {
		for _, ch := range children[id] {
			walk(ch)
		}
		if id > 0 {
			rank[id] = next
			next++
		}
	}
	walk(0)
	for i := range sheet.Rules {
		if l := sheet.Rules[i].Layer; l > 0 && l <= n {
			sheet.Rules[i].Layer = rank[l]
		}
	}
}

// parseBlock parses a list of rules (a stylesheet, or the body of a
// conditional group rule). layer is the cascade layer the rules belong to
// (0 = unlayered). parents, when set, are the selectors of the style rule
// this block is nested in (CSS Nesting: a conditional rule inside a style
// rule).
func (c *cssParseCtx) parseBlock(src string, sheet *Stylesheet, layer int, parents []string) {
	p := &cssParser{src: src}
	for !p.eof() {
		p.skipSpaces()
		if p.eof() {
			break
		}
		// A statement at-rule (@charset, @import, `@layer a, b;`) ends at
		// its ';' and has no block. Without this, readSelector would run
		// on to the NEXT rule's '{' and swallow that rule's selector.
		if p.src[p.pos] == '@' {
			rest := p.src[p.pos:]
			if semi := strings.IndexByte(rest, ';'); semi >= 0 {
				if brace := strings.IndexByte(rest, '{'); brace < 0 || semi < brace {
					stmt := strings.TrimSpace(rest[:semi])
					if names, ok := strings.CutPrefix(stmt, "@layer"); ok {
						// `@layer a, b;` fixes the layers' order.
						for _, n := range strings.Split(names, ",") {
							if n = strings.TrimSpace(n); n != "" {
								c.layerID(n, layer)
							}
						}
					}
					p.pos += semi + 1
					continue
				}
			}
		}
		selText := strings.TrimSpace(p.readSelector())
		if p.eof() {
			break
		}
		p.pos++ // consume '{'
		if strings.HasPrefix(selText, "@") {
			block := p.readBalancedBlock() // inner rules, braces balanced
			c.atRule(selText, block, sheet, layer, parents)
			continue
		}
		body := p.readBalancedBlock()
		if selText == "" {
			continue
		}
		c.styleRule(selText, body, sheet, layer, parents)
	}
}

// atRule handles a block at-rule: conditional group rules recurse when
// their condition holds, @layer opens a cascade layer, @font-face is
// collected, the rest is skipped.
func (c *cssParseCtx) atRule(prelude, block string, sheet *Stylesheet, layer int, parents []string) {
	name := prelude
	cond := ""
	if i := strings.IndexAny(prelude, " \t\n("); i > 0 {
		name, cond = prelude[:i], strings.TrimSpace(prelude[i:])
	}
	switch strings.ToLower(name) {
	case "@media":
		if mediaMatchesSize(cond, c.viewportW, c.viewportH) {
			c.nestedGroup(block, sheet, layer, parents)
		}
	case "@supports":
		if supportsMatches(cond) {
			c.nestedGroup(block, sheet, layer, parents)
		}
	case "@container":
		if !slices.Contains(sheet.ContainerConditions, cond) {
			sheet.ContainerConditions = append(sheet.ContainerConditions, cond)
		}
		c.containers = append(c.containers, cond)
		c.nestedGroup(block, sheet, layer, parents)
		c.containers = c.containers[:len(c.containers)-1]
	case "@layer":
		c.nestedGroup(block, sheet, c.layerID(strings.TrimSpace(cond), layer), parents)
	case "@scope", "@starting-style":
		// Not modeled: @starting-style only matters for transitions.
	case "@font-face":
		sheet.FontFaces = append(sheet.FontFaces, parseDeclarationsIn(block, c.vp()))
	case "@property":
		if !strings.HasPrefix(cond, "--") || len(cond) > 256 || strings.ContainsAny(cond, " \t\r\n") {
			return
		}
		var def PropertyDef
		var syntax, inherits bool
		for _, d := range parseDeclarationsIn(block, c.vp()) {
			switch d.Property {
			case "syntax":
				syntax = strings.Trim(d.Value, `"'`) != ""
			case "inherits":
				inherits = d.Value == "true" || d.Value == "false"
				def.Inherited = d.Value == "true"
			case "initial-value":
				def.Initial = d.Value
			}
		}
		if syntax && inherits {
			if sheet.Properties == nil {
				sheet.Properties = map[string]PropertyDef{}
			}
			sheet.Properties[cond] = def
		}
	case "@keyframes", "@-webkit-keyframes":
		if name := strings.Trim(strings.TrimSpace(cond), `"'`); name != "" {
			if sheet.Keyframes == nil {
				sheet.Keyframes = map[string][]keyframe{}
			}
			sheet.Keyframes[name] = parseKeyframes(block, c.vp())
		}
	default:
		// @keyframes, @page, @property, @counter-style, … are skipped.
	}
}

// nestedGroup parses a conditional group's body: rules at top level, or —
// inside a style rule — declarations for the parent selectors plus more
// nested rules.
func (c *cssParseCtx) nestedGroup(block string, sheet *Stylesheet, layer int, parents []string) {
	if parents == nil {
		c.parseBlock(block, sheet, layer, nil)
		return
	}
	c.styleRule(strings.Join(parents, ", "), block, sheet, layer, nil)
}

// styleRule adds a style rule; its body may hold nested rules (CSS
// Nesting), which are expanded against selText.
func (c *cssParseCtx) styleRule(selText, body string, sheet *Stylesheet, layer int, parents []string) {
	if parents != nil {
		selText = strings.Join(nestSelectors(parents, splitTopLevel(selText, ',')), ", ")
	}
	decls, nested := splitNestedBody(body)
	rule := Rule{
		Containers:   append([]string(nil), c.containers...),
		Selectors:    parseSelectorList(selText),
		Declarations: parsePropertyDeclarationsIn(decls, c.vp()),
		Layer:        layer,
	}
	if len(rule.Selectors) > 0 && len(rule.Declarations) > 0 {
		sheet.addRule(rule)
	}
	if nested != "" {
		own := []string{}
		for _, g := range splitTopLevel(selText, ',') {
			if g = strings.TrimSpace(g); g != "" {
				own = append(own, g)
			}
		}
		c.parseBlock(nested, sheet, layer, own)
	}
}

// nestSelectors expands nested selectors against their parents: `&` is
// replaced by the parent, and a selector without `&` is a descendant of it
// (a leading combinator relates it to the parent).
func nestSelectors(parents, nested []string) []string {
	var out []string
	for _, n := range nested {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		for _, p := range parents {
			switch {
			case strings.Contains(n, "&"):
				out = append(out, strings.ReplaceAll(n, "&", p))
			default:
				out = append(out, p+" "+n)
			}
		}
	}
	return out
}

// splitNestedBody separates a style rule's declarations from the rules
// nested in it (CSS Nesting). A chunk that opens a '{' before its ';' is
// a nested rule (or a nested conditional at-rule).
func splitNestedBody(body string) (decls, nested string) {
	if strings.IndexByte(body, '{') < 0 {
		return body, ""
	}
	var d, n strings.Builder
	p := &cssParser{src: body}
	for !p.eof() {
		start := p.pos
		// Scan to the first top-level ';' or '{'.
		depth := 0
		for !p.eof() {
			if p.skipString() {
				continue
			}
			ch := p.src[p.pos]
			if ch == '(' || ch == '[' {
				depth++
			} else if (ch == ')' || ch == ']') && depth > 0 {
				depth--
			} else if depth == 0 && (ch == ';' || ch == '{') {
				break
			}
			p.pos++
		}
		if p.eof() {
			d.WriteString(body[start:])
			break
		}
		if p.src[p.pos] == ';' {
			p.pos++
			d.WriteString(body[start:p.pos])
			continue
		}
		p.pos++ // '{'
		inner := p.readBalancedBlock()
		n.WriteString(body[start : p.pos-len(inner)-1])
		n.WriteString(inner)
		n.WriteString("}\n")
	}
	return d.String(), n.String()
}

// addRule appends a parsed style rule and records what it needs from the
// matcher (state pseudo-classes, structural selectors, :has).
func (sheet *Stylesheet) addRule(rule Rule) {
	sheet.Rules = append(sheet.Rules, rule)
	for _, d := range rule.Declarations {
		if d.Property == "display" && strings.EqualFold(strings.TrimSpace(d.Value), "contents") {
			sheet.HasDisplayContents = true
		}
	}
	for _, sel := range rule.Selectors {
		if sel.hasPseudo(pseudoHas) {
			sheet.HasHas = true
			for i, part := range sel.parts {
				if simpleHasPseudo(part.sel, pseudoHas) {
					addHasSubject(&sheet.hasKeys, &sheet.hasCtxKeys, sel.parts, i)
				}
			}
		}
		sib := sel.hasSiblingCombinator()
		sheet.HasSiblingCombinator = sheet.HasSiblingCombinator || sib
		if sib || sel.hasStructuralPseudo() {
			sheet.HasStructural = true
			sel.addStructKeys(&sheet.structKeys)
		}
		h, f, a := sel.stateGates()
		sheet.HasHover = sheet.HasHover || h
		sheet.HasFocus = sheet.HasFocus || f
		sheet.HasFocusVisible = sheet.HasFocusVisible || sel.usesFocusVisible()
		sheet.HasFocusWithin = sheet.HasFocusWithin || sel.usesFocusWithin()
		sheet.HasActive = sheet.HasActive || a
		nh, nf, na, viaSibling := sel.nonSubjectStateGates()
		if nh || nf || na {
			sheet.HasAncestorHover = sheet.HasAncestorHover || nh
			sheet.HasAncestorFocus = sheet.HasAncestorFocus || nf
			sheet.HasAncestorActive = sheet.HasAncestorActive || na
			sheet.stateSels = append(sheet.stateSels, stateSel{sel: sel, h: nh, f: nf, a: na})
			sheet.hasSiblingStateSel = sheet.hasSiblingStateSel || viaSibling
		}
	}
}

// hasPseudo reports whether any compound (including the argument of :not)
// carries kind. Keeping this on the parsed selector avoids error-prone text
// scanning and makes nested supported simple selectors safe too.
// structKeys is a conservative key set for the elements structural
// selectors concern: an element carrying none of these classes, ids or
// tags can neither be matched nor un-matched by a change of its siblings'
// positions or attributes. any = some such compound has no key at all
// (":first-child", "* + *"): every element counts.
type structKeys struct {
	any                bool
	classes, ids, tags map[string]bool
}

// addHasSubject records the keys of parts[i], a compound carrying :has():
// its own (subject) or, when it has none and sits below another compound
// (`.menu :has(> svg)`, `.menu > :has(svg)`), that compound's as context.
func addHasSubject(subject, ctx *structKeys, parts []compound, i int) {
	var own structKeys
	own.addSubject(parts[i].sel)
	if !own.any {
		subject.merge(own)
		return
	}
	if i > 0 && (parts[i].comb == combDescendant || parts[i].comb == combChild) {
		var c structKeys
		c.addSubject(parts[i-1].sel)
		if !c.any {
			ctx.merge(c)
			return
		}
	}
	subject.any = true
}

// addSubject is add for a compound that may carry its keys only inside
// :is() / :where() (`:is(.a, .b):has(x)`): an element it matches carries
// some key of every argument's subject compound.
func (k *structKeys) addSubject(ss simpleSelector) {
	if len(ss.classes) > 0 || ss.id != "" || ss.tag != "" && ss.tag != "*" {
		k.add(ss)
		return
	}
	for _, ps := range ss.pseudos {
		if ps.kind != pseudoIs && ps.kind != pseudoWhere || len(ps.args) == 0 {
			continue
		}
		var sub structKeys
		for _, a := range ps.args {
			if len(a.parts) == 0 {
				sub.any = true
				break
			}
			sub.addSubject(a.parts[len(a.parts)-1].sel)
		}
		if !sub.any {
			k.merge(sub)
			return
		}
	}
	k.any = true
}

func (k *structKeys) add(ss simpleSelector) {
	if len(ss.classes) == 0 && ss.id == "" && (ss.tag == "" || ss.tag == "*") {
		k.any = true
		return
	}
	put := func(m *map[string]bool, v string) {
		if *m == nil {
			*m = map[string]bool{}
		}
		(*m)[v] = true
	}
	for _, c := range ss.classes {
		put(&k.classes, c)
	}
	if ss.id != "" {
		put(&k.ids, ss.id)
	}
	if len(ss.classes) == 0 && ss.id == "" {
		put(&k.tags, ss.tag)
	}
}

func (k *structKeys) merge(o structKeys) {
	k.any = k.any || o.any
	for _, m := range []struct {
		dst *map[string]bool
		src map[string]bool
	}{{&k.classes, o.classes}, {&k.ids, o.ids}, {&k.tags, o.tags}} {
		for v := range m.src {
			if *m.dst == nil {
				*m.dst = map[string]bool{}
			}
			(*m.dst)[v] = true
		}
	}
}

// relevant reports whether n carries one of the keys.
func (k *structKeys) relevant(n *Node) bool {
	if k.any {
		return true
	}
	if n == nil || n.Type != ElementNode {
		return false
	}
	if k.tags[n.Tag] {
		return true
	}
	if id, ok := n.Attr("id"); ok && k.ids[id] {
		return true
	}
	if len(k.classes) > 0 {
		for _, c := range n.classFields() {
			if k.classes[c] {
				return true
			}
		}
	}
	return false
}

// StructuralRelevant reports whether a structural or sibling-combinator
// selector of the sheet can concern n.
func (s *Stylesheet) StructuralRelevant(n *Node) bool {
	return s != nil && s.HasStructural && s.structKeys.relevant(n)
}

// isStructuralPseudo reports whether kind depends on the element's
// position among its siblings or on its children: the child-indexed and
// typed-child-indexed pseudo-classes and :empty (selectors-4 §structural
// pseudos, §typed-child-index). It is the one table both the dependency
// extraction below and the sheet flags use.
func isStructuralPseudo(kind pseudoKind) bool {
	switch kind {
	case pseudoFirstChild, pseudoLastChild, pseudoOnlyChild, pseudoNthChild, pseudoNthLastChild,
		pseudoFirstOfType, pseudoLastOfType, pseudoOnlyOfType, pseudoNthOfType, pseudoNthLastOfType,
		pseudoEmpty:
		return true
	}
	return false
}

// isSiblingComb reports whether c relates an element to its siblings.
func isSiblingComb(c combinator) bool { return c == combAdjacent || c == combSibling }

// addStructKeys records the compounds of s a structural change can reach:
// those with a structural pseudo, and both sides of each "+" / "~" — at
// any depth, since a logical combinator's arguments (selectors-4
// §logical-combination) match against the same tree: `:is(.a ~ .b)`
// makes .a's siblings depend on it exactly as `.a ~ .b` does. A compound
// whose dependency lies only inside its arguments is covered by the keys
// those arguments add (the element matches their subject compound), so it
// adds its own keys only when it has some. In a :has() argument the
// leading combinator is real too (`:has(+ .x)`): .x and the anchor's own
// keys are recorded; a keyless anchor is left to the :has() invalidation
// (hasScope), which already looks at the anchor's siblings.
func (s Selector) addStructKeys(k *structKeys) {
	for i, part := range s.parts {
		structural, nested := false, false
		for _, ps := range part.sel.pseudos {
			if isStructuralPseudo(ps.kind) {
				structural = true
			}
			for _, a := range ps.args {
				lead := ps.kind == pseudoHas && len(a.parts) > 0 && isSiblingComb(a.parts[0].comb)
				if lead || a.hasStructuralPseudo() || a.hasSiblingCombinator() {
					a.addStructKeys(k)
					nested = true
				}
				if lead {
					k.add(a.parts[0].sel)
				}
			}
		}
		if structural || nested && (len(part.sel.classes) > 0 || part.sel.id != "" || part.sel.tag != "" && part.sel.tag != "*") {
			k.add(part.sel)
		}
		if i > 0 && isSiblingComb(part.comb) {
			k.add(part.sel)
			k.add(s.parts[i-1].sel)
		}
	}
}

// hasSiblingCombinator reports whether s joins compounds with "+" or "~",
// directly or inside a logical combinator's argument (`:is(.a ~ .b)`,
// `:not(.a + *)`, `:has(+ .x)`, whose leading combinator counts).
func (s Selector) hasSiblingCombinator() bool {
	for i, part := range s.parts {
		if i > 0 && isSiblingComb(part.comb) {
			return true
		}
		for _, ps := range part.sel.pseudos {
			for _, a := range ps.args {
				if a.hasSiblingCombinator() || ps.kind == pseudoHas && len(a.parts) > 0 && isSiblingComb(a.parts[0].comb) {
					return true
				}
			}
		}
	}
	return false
}

// hasStructuralPseudo reports whether s uses a pseudo-class that depends on
// the element's siblings or children, at any argument depth.
func (s Selector) hasStructuralPseudo() bool {
	for _, part := range s.parts {
		if simpleHasPseudoFunc(part.sel, isStructuralPseudo) {
			return true
		}
	}
	return false
}

func (s Selector) hasPseudo(kind pseudoKind) bool {
	for _, part := range s.parts {
		if simpleHasPseudo(part.sel, kind) {
			return true
		}
	}
	return false
}

// simpleHasPseudo reports whether one compound carries kind, directly or
// inside a pseudo-class argument (:is(.a:has(b)), :not(:has(b))).
func simpleHasPseudo(simple simpleSelector, kind pseudoKind) bool {
	return simpleHasPseudoFunc(simple, func(k pseudoKind) bool { return k == kind })
}

// simpleHasPseudoFunc is simpleHasPseudo for any kind pred accepts.
func simpleHasPseudoFunc(simple simpleSelector, pred func(pseudoKind) bool) bool {
	for _, ps := range simple.pseudos {
		if pred(ps.kind) {
			return true
		}
		for _, a := range ps.args {
			for _, part := range a.parts {
				if simpleHasPseudoFunc(part.sel, pred) {
					return true
				}
			}
		}
	}
	return false
}

// readBalancedBlock reads from just after a '{' up to its matching '}',
// returning the inner text and consuming the closing brace.
func (p *cssParser) readBalancedBlock() string {
	start := p.pos
	depth := 1
	for p.pos < len(p.src) {
		if p.skipString() {
			continue
		}
		switch p.src[p.pos] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				inner := p.src[start:p.pos]
				p.pos++ // consume matching '}'
				return inner
			}
		}
		p.pos++
	}
	return p.src[start:p.pos]
}

// parseRelativeSelectorList parses :has()'s argument: comma-separated
// selectors that may each start with a combinator (`> .x`, `+ li`). The
// leading combinator (descendant when absent) lands in parts[0].comb.
func parseRelativeSelectorList(s string) []Selector {
	var out []Selector
	for _, group := range splitTopLevel(s, ',') {
		group = strings.TrimSpace(group)
		lead := combDescendant
		if group != "" {
			if c, ok := combinatorFor(group[:1]); ok {
				lead = c
				group = strings.TrimSpace(group[1:])
			}
		}
		if group == "" {
			continue
		}
		if sel, ok := parseComplexSelector(group); ok {
			sel.parts[0].comb = lead
			out = append(out, sel)
		}
	}
	return out
}

// parseSelectorList splits a comma-separated selector list, then parses
// each group into a combinator chain of compounds. The tokenizer is
// bracket/paren aware so `[href="a b"]` and `:not(a b)` are not split on
// their inner spaces.
func parseSelectorList(s string) []Selector {
	var out []Selector
	for _, group := range splitTopLevel(s, ',') {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if sel, ok := parseComplexSelector(group); ok {
			out = append(out, sel)
		}
	}
	return out
}

// parseComplexSelector parses one comma-free group ("nav > ul li") into a
// Selector. Malformed groups (leading/trailing/double combinator) are
// dropped (ok=false) rather than reinterpreted — conservative failure.
func parseComplexSelector(group string) (Selector, bool) {
	toks := tokenizeSelector(group)
	if len(toks) == 0 {
		return Selector{}, false
	}
	var parts []compound
	pending := combDescendant
	expectCompound := true
	for _, tok := range toks {
		if c, isComb := combinatorFor(tok); isComb {
			if expectCompound {
				return Selector{}, false // leading or doubled combinator
			}
			pending = c
			expectCompound = true
			continue
		}
		parts = append(parts, compound{comb: pending, sel: parseSimple(tok)})
		pending = combDescendant
		expectCompound = false
	}
	if expectCompound {
		return Selector{}, false // trailing combinator
	}
	return Selector{parts: parts}, true
}

func combinatorFor(tok string) (combinator, bool) {
	switch tok {
	case ">":
		return combChild, true
	case "+":
		return combAdjacent, true
	case "~":
		return combSibling, true
	}
	return combDescendant, false
}

// tokenizeSelector splits a compound group into tokens: compound selectors
// and standalone combinator symbols. Whitespace separates tokens except
// inside `[...]` / `(...)`. Combinator glyphs `>`,`+`,`~` are emitted as
// their own tokens even when not surrounded by spaces (e.g. "ul>li").
func tokenizeSelector(s string) []string {
	var toks []string
	var cur strings.Builder
	depth := 0
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			// An escape (Tailwind's .md\:p-4, .w-\[2px\], .\32xl) is part
			// of the name, whatever it escapes.
			end := skipEscape(s, i)
			cur.WriteString(s[i:end])
			i = end - 1
		case c == '[' || c == '(':
			depth++
			cur.WriteByte(c)
		case c == ']' || c == ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(c)
		case depth == 0 && isSpace(c):
			flush()
		case depth == 0 && (c == '>' || c == '+' || c == '~'):
			flush()
			toks = append(toks, string(c))
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return toks
}

// splitTopLevel splits s on sep, ignoring sep inside `[...]` / `(...)`.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			end := skipEscape(s, i)
			cur.WriteString(s[i:end])
			i = end - 1
		case c == '[' || c == '(':
			depth++
			cur.WriteByte(c)
		case c == ']' || c == ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(c)
		case depth == 0 && c == sep:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	out = append(out, cur.String())
	return out
}

// parseSimple parses "div.card#main[type=text]:hover:not(.x)" into a
// simpleSelector. Bracketed attribute clauses and parenthesized pseudo
// arguments are read as whole units.
func parseSimple(tok string) simpleSelector {
	var ss simpleSelector
	i := 0
	// Leading tag / universal (up to the first .#:[ marker).
	for i < len(tok) && !isSimpleBoundary(tok[i]) {
		if tok[i] == '\\' {
			i = skipEscape(tok, i)
			continue
		}
		i++
	}
	ss.tag = strings.ToLower(UnescapeCSS(tok[:i]))
	for i < len(tok) {
		marker := tok[i]
		i++
		switch marker {
		case '.':
			name, next := readName(tok, i)
			if name != "" {
				ss.classes = append(ss.classes, name)
			}
			i = next
		case '#':
			name, next := readName(tok, i)
			if name != "" {
				ss.id = name
			}
			i = next
		case '[':
			clause, next := readBracket(tok, i)
			if a, ok := parseAttrSelector(clause); ok {
				ss.attrs = append(ss.attrs, a)
			}
			i = next
		case ':':
			// A second colon marks a pseudo-ELEMENT ("::before"); a single
			// colon before a known pseudo-element name (legacy ":before") too.
			if i < len(tok) && tok[i] == ':' {
				i++
			}
			name, arg, next := readPseudo(tok, i)
			if name == "slotted" {
				ss.slotArgs = parseSelectorList(arg)
			} else if name == "part" {
				ss.partName = strings.TrimSpace(arg)
			} else if isPseudoElement(name) {
				ss.pseudoElem = strings.ToLower(name)
			} else {
				ss.pseudos = append(ss.pseudos, classifyPseudo(name, arg))
			}
			i = next
		default:
			i++ // skip stray byte
		}
	}
	return ss
}

func isSimpleBoundary(b byte) bool {
	return b == '.' || b == '#' || b == ':' || b == '['
}

// isPseudoElement reports whether name is a CSS pseudo-element (as opposed to a
// pseudo-class). Only ::before/::after carry generated content in this engine.
func isPseudoElement(name string) bool {
	switch strings.ToLower(name) {
	case "before", "after", "first-line", "first-letter", "placeholder", "marker", "selection", "backdrop",
		"-webkit-search-cancel-button", "-webkit-search-decoration", "-webkit-search-results-button",
		"-webkit-search-results-decoration", "-webkit-inner-spin-button", "-webkit-outer-spin-button":
		return true
	}
	return false
}

// pseudoElement returns the pseudo-element the selector's subject targets
// ("before"/"after"/…), or "" when it targets a real element.
func (s Selector) pseudoElement() string {
	if len(s.parts) == 0 {
		return ""
	}
	return s.parts[len(s.parts)-1].sel.pseudoElem
}

// readName reads a class/id name up to the next simple-selector boundary
// (an escaped boundary character is part of the name) and resolves its
// escapes.
func readName(tok string, i int) (string, int) {
	start := i
	for i < len(tok) && !isSimpleBoundary(tok[i]) {
		if tok[i] == '\\' {
			i = skipEscape(tok, i)
			continue
		}
		i++
	}
	return UnescapeCSS(tok[start:i]), i
}

// skipEscape returns the index just past the CSS escape at s[i] ('\\'): up
// to six hex digits plus one whitespace, or the one escaped character.
func skipEscape(s string, i int) int {
	i++ // the backslash
	if i >= len(s) {
		return i
	}
	if !isHexDigit(s[i]) {
		return i + 1
	}
	j := i
	for j < len(s) && j-i < 6 && isHexDigit(s[j]) {
		j++
	}
	if j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n') {
		j++
	}
	return j
}

// readBracket reads the contents of an attribute clause after the '[' (at
// index i), returning the inner text and the index just past the ']'.
func readBracket(tok string, i int) (string, int) {
	start := i
	var quote byte
	for i < len(tok) && (quote != 0 || tok[i] != ']') {
		switch c := tok[i]; {
		case c == '\\':
			i = skipEscape(tok, i)
			continue
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		}
		i++
	}
	inner := tok[start:i]
	if i < len(tok) {
		i++ // consume ']'
	}
	return inner, i
}

// readPseudo reads a pseudo name and its optional (arg) after the ':'.
func readPseudo(tok string, i int) (name, arg string, next int) {
	start := i
	for i < len(tok) && !isSimpleBoundary(tok[i]) && tok[i] != '(' {
		i++
	}
	name = strings.ToLower(tok[start:i])
	if i < len(tok) && tok[i] == '(' {
		i++ // consume '('
		argStart := i
		depth := 1
		for i < len(tok) && depth > 0 {
			if tok[i] == '(' {
				depth++
			} else if tok[i] == ')' {
				depth--
				if depth == 0 {
					break
				}
			}
			i++
		}
		arg = tok[argStart:i]
		if i < len(tok) {
			i++ // consume ')'
		}
	}
	return name, arg, i
}

// parseAttrSelector parses the inside of `[...]` into an attrSelector.
func parseAttrSelector(clause string) (attrSelector, bool) {
	clause = strings.TrimSpace(clause)
	if clause == "" {
		return attrSelector{}, false
	}
	ops := []struct {
		sym string
		op  attrMatch
	}{
		{"^=", attrPrefix}, {"$=", attrSuffix}, {"*=", attrSubstr},
		{"~=", attrWord}, {"|=", attrDashHyph}, {"=", attrEquals},
	}
	// The operator is at the FIRST '=' (plus the byte before it): searching
	// for each operator anywhere would find `*=` inside `[v="a*=b"]`.
	eq := strings.IndexByte(clause, '=')
	for _, o := range ops {
		idx := eq - (len(o.sym) - 1)
		if eq > 0 && idx > 0 && clause[idx:eq+1] == o.sym {
			name := strings.TrimSpace(clause[:idx])
			val := strings.TrimSpace(clause[idx+len(o.sym):])
			// A trailing flag token (`"val" i` / `val i`) must be stripped
			// BEFORE unquoting, or the closing quote is no longer terminal.
			// `s` (force-sensitive) is the default, so it just gets dropped.
			ci := false
			if fl := strings.ToLower(val); strings.HasSuffix(fl, " i") || strings.HasSuffix(fl, " s") {
				ci = strings.HasSuffix(fl, " i")
				val = strings.TrimSpace(val[:len(val)-2])
			}
			val = unquote(val)
			if ci {
				val = strings.ToLower(val)
			}
			return attrSelector{name: strings.ToLower(name), op: o.op, val: val, ci: ci}, name != ""
		}
	}
	return attrSelector{name: strings.ToLower(clause), op: attrExists}, true
}

func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// classifyPseudo maps a pseudo name (+ optional arg) to a pseudoSelector.
func classifyPseudo(name, arg string) pseudoSelector {
	ps := pseudoSelector{raw: name}
	switch name {
	case "host", "host-context":
		ps.kind = pseudoHost
		if name == "host-context" {
			ps.kind = pseudoHostContext
		}
		ps.args = parseSelectorList(arg)
	case "hover":
		ps.kind = pseudoHover
	case "focus", "focus-within":
		ps.kind = pseudoFocus
	case "focus-visible":
		ps.kind = pseudoFocusVisible
	case "active":
		ps.kind = pseudoActive
	case "root":
		ps.kind = pseudoRoot
	case "first-child":
		ps.kind = pseudoFirstChild
	case "last-child":
		ps.kind = pseudoLastChild
	case "only-child":
		ps.kind = pseudoOnlyChild
	case "nth-child":
		if a, b, ok := parseAnB(arg); ok {
			ps.kind, ps.a, ps.b = pseudoNthChild, a, b
		} else {
			ps.kind = pseudoUnsupported
		}
	case "nth-of-type":
		if a, b, ok := parseAnB(arg); ok {
			ps.kind, ps.a, ps.b = pseudoNthOfType, a, b
		} else {
			ps.kind = pseudoUnsupported
		}
	case "checked":
		ps.kind = pseudoChecked
	case "disabled":
		ps.kind = pseudoDisabled
	case "enabled":
		ps.kind = pseudoEnabled
	case "required":
		ps.kind = pseudoRequired
	case "optional":
		ps.kind = pseudoOptional
	case "read-only":
		ps.kind = pseudoReadOnly
	case "read-write":
		ps.kind = pseudoReadWrite
	case "nth-last-child":
		if a, b, ok := parseAnB(arg); ok {
			ps.kind, ps.a, ps.b = pseudoNthLastChild, a, b
		} else {
			ps.kind = pseudoUnsupported
		}
	case "empty":
		ps.kind = pseudoEmpty
	case "has":
		ps.kind, ps.args = pseudoHas, parseRelativeSelectorList(arg)
		if len(ps.args) == 0 {
			ps.kind = pseudoUnsupported
		}
	case "not":
		ps.kind, ps.args = pseudoNot, parseSelectorList(arg)
		if len(ps.args) == 0 {
			ps.kind = pseudoUnsupported
		}
	case "is", "matches", "-webkit-any", "-moz-any", "where":
		// Forgiving selector list: unparseable arguments drop out.
		ps.kind, ps.args = pseudoIs, parseSelectorList(arg)
		if name == "where" {
			ps.kind = pseudoWhere
		}
		if len(ps.args) == 0 {
			ps.kind = pseudoUnsupported
		}
	case "link", "any-link", "-webkit-any-link":
		ps.kind = pseudoLink
	case "first-of-type":
		ps.kind = pseudoFirstOfType
	case "last-of-type":
		ps.kind = pseudoLastOfType
	case "only-of-type":
		ps.kind = pseudoOnlyOfType
	case "nth-last-of-type":
		if a, b, ok := parseAnB(arg); ok {
			ps.kind, ps.a, ps.b = pseudoNthLastOfType, a, b
		} else {
			ps.kind = pseudoUnsupported
		}
	case "placeholder-shown":
		ps.kind = pseudoPlaceholderShown
	case "lang":
		ps.kind, ps.raw = pseudoLang, strings.ToLower(strings.Trim(strings.TrimSpace(arg), `"'`))
	case "scope":
		ps.kind = pseudoScope
	case "defined", "valid", "in-range", "user-valid":
		ps.kind = pseudoAlways
	case "dir":
		ps.kind = pseudoUnsupported
		if strings.EqualFold(strings.TrimSpace(arg), "ltr") {
			ps.kind = pseudoAlways
		}
	default:
		// :visited (no history), :target, :invalid, :fullscreen, :modal,
		// :popover-open, vendor pseudos… never match.
		ps.kind = pseudoUnsupported
	}
	return ps
}

// parseAnB parses the :nth-child An+B microsyntax: "even", "odd", "3",
// "n", "2n", "2n+1", "-n+3", with arbitrary internal spaces.
func parseAnB(s string) (a, b int, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "")
	switch s {
	case "even":
		return 2, 0, true
	case "odd":
		return 2, 1, true
	case "":
		return 0, 0, false
	}
	if !strings.ContainsRune(s, 'n') {
		if v, err := strconv.Atoi(s); err == nil {
			return 0, v, true
		}
		return 0, 0, false
	}
	idx := strings.IndexByte(s, 'n')
	coef := s[:idx]
	rest := s[idx+1:]
	switch coef {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		v, err := strconv.Atoi(coef)
		if err != nil {
			return 0, 0, false
		}
		a = v
	}
	if rest == "" {
		return a, 0, true
	}
	v, err := strconv.Atoi(rest)
	if err != nil {
		return 0, 0, false
	}
	return a, v, true
}

func (c *cssParseCtx) vp() viewportSize { return viewportSize{c.viewportW, c.viewportH} }

// parseDeclarations parses a declaration block against the default
// viewport (vw / vh units); parseDeclarationsIn names a document's.
func parseDeclarations(body string) []Declaration {
	return parseDeclarationsIn(body, defaultViewport())
}

func parseDeclarationsIn(body string, vp viewportSize) []Declaration {
	out := rawDeclarations(body)
	for i := range out {
		out[i].Value = finishDeclValue(out[i].Value, vp)
	}
	return out
}

// parsePropertyDeclarationsIn parses the declarations of a style rule, a
// style attribute or a keyframe: unlike descriptor blocks (@font-face,
// @property), each is a property declaration, and one Chrome would reject
// is dropped at parse time so it never reaches the cascade (css-syntax-3
// §5.4.6 "consume a list of declarations" with the property grammar check
// of css-cascade-5 §… / RFC 0006 §4 rule 2). An earlier valid declaration
// of the same property then still applies.
func parsePropertyDeclarationsIn(body string, vp viewportSize) []Declaration {
	raw := rawDeclarations(body)
	out := raw[:0]
	for _, d := range raw {
		if !validDeclaration(d.Property, d.Value) {
			continue
		}
		d.Value = finishDeclValue(d.Value, vp)
		out = append(out, d)
	}
	return out
}

// rawDeclarations splits a declaration block into declarations, values
// as written (trimmed, !important removed).
func rawDeclarations(body string) []Declaration {
	var out []Declaration
	for _, chunk := range splitDeclChunks(body) {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		colon := strings.IndexByte(chunk, ':')
		if colon < 0 {
			continue
		}
		prop := strings.TrimSpace(chunk[:colon])
		// Custom property names (--x) are case-sensitive; normal property
		// names are lowercased.
		if !strings.HasPrefix(prop, "--") {
			prop = strings.ToLower(prop)
		}
		val := strings.TrimSpace(chunk[colon+1:])
		important := false
		if idx := strings.LastIndex(strings.ToLower(val), "important"); idx >= 0 &&
			strings.TrimSpace(val[idx+len("important"):]) == "" {
			// `!important`, `! important`: whitespace may follow the bang.
			if head := strings.TrimSpace(val[:idx]); strings.HasSuffix(head, "!") {
				important = true
				val = strings.TrimSpace(head[:len(head)-1])
			}
		}
		if prop != "" && (val != "" || strings.HasPrefix(prop, "--")) {
			out = append(out, Declaration{Property: prop, Value: val, Important: important})
		}
	}
	return out
}

// finishDeclValue applies the parse-time value rewrites the engine still
// performs on declaration text (viewport units, light-dark()).
func finishDeclValue(val string, vp viewportSize) string {
	val = resolveViewportUnits(val, vp)
	if strings.Contains(val, "light-dark(") || strings.Contains(val, "LIGHT-DARK(") {
		val = resolveLightDark(val)
	}
	return val
}

// splitDeclChunks splits a declaration body on ';' that are NOT inside
// parentheses or quotes — so a `;` within url(data:...;base64,…) or a quoted
// string doesn't prematurely end the declaration.
func splitDeclChunks(body string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case c == ';' && depth == 0:
			out = append(out, body[start:i])
			start = i + 1
		}
	}
	out = append(out, body[start:])
	return out
}

// specificity returns (ids, classes+attrs+pseudos, types) for cascade
// ordering. :not() contributes the specificity of its inner selector; a
// combinator contributes nothing (already handled by ignoring it).
func (s Selector) specificity() (int, int, int) {
	var ids, classes, types int
	for _, part := range s.parts {
		i, c, t := part.sel.specificity()
		ids += i
		classes += c
		types += t
	}
	return ids, classes, types
}

func (ss simpleSelector) specificity() (ids, classes, types int) {
	if len(ss.slotArgs) > 0 {
		types++
		for _, a := range ss.slotArgs {
			i, c, t := a.specificity()
			ids += i
			classes += c
			types += t
		}
	}
	if ss.partName != "" {
		types++
	}
	if ss.id != "" {
		ids++
	}
	classes += len(ss.classes) + len(ss.attrs)
	if ss.tag != "" && ss.tag != "*" {
		types++
	}
	for _, ps := range ss.pseudos {
		if ps.kind == pseudoWhere {
			continue // :where() contributes no specificity
		}
		if ps.kind == pseudoHost || ps.kind == pseudoHostContext {
			classes++
		}
		if (ps.kind == pseudoNot || ps.kind == pseudoHas || ps.kind == pseudoIs || ps.kind == pseudoHost || ps.kind == pseudoHostContext) && len(ps.args) > 0 {
			// Selectors 4: the specificity of its most specific argument.
			var bi, bc, bt int
			for _, a := range ps.args {
				i, c, t := a.specificity()
				if i > bi || (i == bi && (c > bc || (c == bc && t > bt))) {
					bi, bc, bt = i, c, t
				}
			}
			ids += bi
			classes += bc
			types += bt
			continue
		}
		if ps.kind != pseudoHost && ps.kind != pseudoHostContext {
			classes++
		} // structural / state pseudos count as a class
	}
	return ids, classes, types
}

// matches reports whether the selector matches node n under interactive
// state st. Matching is right-to-left: the last compound must match n,
// then each combinator constrains where the preceding compound may match.
func (s Selector) matches(n *Node, st selectorState) bool {
	// Pseudo-element selectors (::before/::after) don't style the host element
	// itself — only their generated content (resolved separately via
	// selectorMatchesIgnoringPseudoElem). Fail-closed here.
	if s.pseudoElement() != "" {
		return false
	}
	return s.matchesElement(n, st)
}

// selectorMatchesIgnoringPseudoElem matches s against n WITHOUT the
// pseudo-element fail-closed guard — used to resolve which element a
// ::before/::after generated-content rule attaches to.
func selectorMatchesIgnoringPseudoElem(s Selector, n *Node) bool {
	return s.matchesElement(n, selectorState{})
}

func (s Selector) matchesElement(n *Node, st selectorState) bool {
	return s.matchesAnchored(n, st, nil)
}

// matchesAnchored is matchesElement for a relative selector when anchor is
// non-nil (a :has() argument): the leftmost compound must also stand in
// parts[0].comb's relation to anchor.
func (s Selector) matchesAnchored(n *Node, st selectorState, anchor *Node) bool {
	if len(s.parts) == 0 || n.Tag == "#shadow-root" {
		return false
	}
	last := len(s.parts) - 1
	st.scope = s.scope
	subject := s.parts[last].sel
	if s.treeScoped {
		own := shadowScope(n)
		switch {
		case len(subject.slotArgs) > 0:
			if n.live == nil || n.live.assignedSlot == nil || shadowScope(n.live.assignedSlot.node) != s.scope {
				return false
			}
			match := false
			for _, arg := range subject.slotArgs {
				if arg.matchesElement(n, st) {
					match = true
					break
				}
			}
			if !match {
				return false
			}
			n = n.live.assignedSlot.node
		case subject.partName != "":
			if own == nil || shadowScope(own.shadowHost.node) != s.scope {
				return false
			}
			found := false
			for _, part := range strings.Fields(n.AttrOr("part", "")) {
				if part == subject.partName {
					found = true
				}
			}
			if !found {
				return false
			}
			n = own.shadowHost.node
		case own != s.scope:
			host := false
			for _, ps := range subject.pseudos {
				if ps.kind == pseudoHost || ps.kind == pseudoHostContext {
					host = true
				}
			}
			if !host || s.scope == nil || n.live != s.scope.shadowHost {
				return false
			}
		}
	}
	// The subject compound (rightmost) matches n under the element's OWN
	// interactive state (st.hover/focus/active). Non-subject compounds are
	// gated per candidate node by compState:
	//   - node-scoped sets (hoverNodes/…) turn the pseudo on for exactly the
	//     listed nodes (per-trigger variants);
	//   - the union flags (ancestorHover/…) turn it on for every non-subject
	//     compound (sensitivity detection);
	//   - the subject's own state propagates to ANCESTOR candidates only:
	//     hovering/pressing an element hovers/activates its ancestors per
	//     CSS, and :focus is normalized from :focus-within so a focused
	//     subject counts as focus-within every ancestor. Sibling candidates
	//     never inherit the subject's state. Candidates reached through
	//     child/descendant steps are always ancestors of n (a sibling's
	//     parent is a shared ancestor), so isAncestor comes straight from
	//     the combinator — no tree walk needed.
	compState := func(base selectorState, cand *Node, isAncestor bool) selectorState {
		cs := base
		cs.hover = base.ancestorHover || nodeIn(base.hoverNodes, cand) || (isAncestor && base.hover)
		cs.focus = base.ancestorFocus || nodeIn(base.focusNodes, cand) || (isAncestor && base.focus)
		// On a non-subject compound :focus-visible acts as :focus (focus
		// within an ancestor carries no keyboard/pointer distinction).
		cs.focusVisible = cs.focus
		cs.active = base.ancestorActive || nodeIn(base.activeNodes, cand) || (isAncestor && base.active)
		return cs
	}
	if !s.parts[last].sel.matches(n, st) {
		return false
	}
	// matchLeft reports whether parts[:i] match given parts[i] matched at
	// cur. Descendant and general-sibling steps try EVERY candidate, not
	// just the nearest: in `.menu > li a` the nearest li may be a nested
	// one whose parent isn't .menu while an outer li's is. Child and
	// adjacent steps have one candidate each, so the search only branches
	// on ` ` and `~`, and real selectors are a handful of compounds deep.
	var matchLeft func(i int, cur *Node) bool
	matchLeft = func(i int, cur *Node) bool {
		if i == 0 {
			return anchor == nil || relatedTo(cur, anchor, s.parts[0].comb)
		}
		prev := s.parts[i-1].sel
		switch s.parts[i].comb { // combinator joining parts[i] to parts[i-1]
		case combChild:
			p := cur.Parent
			if p != nil && p.Tag == "#shadow-root" && p.live == s.scope && s.scope != nil && prev.isHost() {
				p = s.scope.shadowHost.node
			}
			return p != nil && prev.matches(p, compState(st, p, true)) && matchLeft(i-1, p)
		case combAdjacent:
			sib := prevElementSibling(cur)
			return sib != nil && prev.matches(sib, compState(st, sib, false)) && matchLeft(i-1, sib)
		case combSibling:
			for sib := prevElementSibling(cur); sib != nil; sib = prevElementSibling(sib) {
				if prev.matches(sib, compState(st, sib, false)) && matchLeft(i-1, sib) {
					return true
				}
			}
			return false
		default: // combDescendant
			for p := cur.Parent; p != nil; p = p.Parent {
				if p.Tag == "#shadow-root" {
					if s.scope != nil && p.live == s.scope && prev.isHost() {
						host := s.scope.shadowHost.node
						return prev.matches(host, compState(st, host, true)) && matchLeft(i-1, host)
					}
					return false
				}
				if prev.matches(p, compState(st, p, true)) && matchLeft(i-1, p) {
					return true
				}
			}
			return false
		}
	}
	return matchLeft(last, n)
}

// nonSubjectStateGates reports which interactive-state pseudos appear on
// NON-subject compounds (everything left of the rightmost compound), and
// whether the selector uses a sibling combinator anywhere — such selectors
// can be triggered by a preceding sibling's state, so trigger discovery
// must look sideways, not just up.
func (s Selector) nonSubjectStateGates() (hover, focus, active, viaSibling bool) {
	for i, part := range s.parts {
		if i < len(s.parts)-1 {
			for _, ps := range part.sel.pseudos {
				switch ps.kind {
				case pseudoHover:
					hover = true
				case pseudoFocus, pseudoFocusVisible:
					focus = true
				case pseudoActive:
					active = true
				}
			}
		}
		if i > 0 && (part.comb == combAdjacent || part.comb == combSibling) {
			viaSibling = true
		}
	}
	return
}

// usesFocusVisible reports whether the selector's subject compound carries
// :focus-visible (which needs its own per-element variant).
func (s Selector) usesFocusVisible() bool {
	if len(s.parts) == 0 {
		return false
	}
	for _, ps := range s.parts[len(s.parts)-1].sel.pseudos {
		if ps.kind == pseudoFocusVisible {
			return true
		}
	}
	return false
}

// usesFocusWithin reports whether any compound carries :focus-within.
func (s Selector) usesFocusWithin() bool {
	for _, part := range s.parts {
		for _, ps := range part.sel.pseudos {
			if ps.kind == pseudoFocus && ps.raw == "focus-within" {
				return true
			}
		}
	}
	return false
}

// stateGates reports which interactive-state pseudos this selector uses,
// so the sheet knows which per-element variants to compute.
func (s Selector) stateGates() (hover, focus, active bool) {
	for _, part := range s.parts {
		for _, ps := range part.sel.pseudos {
			switch ps.kind {
			case pseudoHover:
				hover = true
			case pseudoFocus:
				focus = true
			case pseudoActive:
				active = true
			}
		}
	}
	return
}

// matches reports whether the compound matches n under interactive state
// st. Unsupported pseudos fail closed (never match) so their rule simply
// doesn't apply — instead of the old fail-open behavior that leaked every
// unrecognized pseudo's rule onto all elements.
func (ss simpleSelector) matches(n *Node, st selectorState) bool {
	if n.Type != ElementNode {
		return false
	}
	if ss.tag != "" && ss.tag != "*" && ss.tag != n.Tag && !(ss.tag == "svg" && n.svgStandIn()) {
		return false
	}
	if ss.id != "" && ss.id != n.ID() {
		return false
	}
	for _, c := range ss.classes {
		if !n.hasClass(c) {
			return false
		}
	}
	for _, a := range ss.attrs {
		if !a.matches(n) {
			return false
		}
	}
	for _, ps := range ss.pseudos {
		if !ps.matches(n, st) {
			return false
		}
	}
	return true
}

func (a attrSelector) matches(n *Node) bool {
	v, ok := n.Attr(a.name)
	if a.ci {
		v = strings.ToLower(v) // a.val was lowered at parse time
	}
	switch a.op {
	case attrExists:
		return ok
	case attrEquals:
		return ok && v == a.val
	case attrPrefix:
		return ok && a.val != "" && strings.HasPrefix(v, a.val)
	case attrSuffix:
		return ok && a.val != "" && strings.HasSuffix(v, a.val)
	case attrSubstr:
		return ok && a.val != "" && strings.Contains(v, a.val)
	case attrWord:
		if !ok || a.val == "" {
			return false
		}
		for _, w := range strings.Fields(v) {
			if w == a.val {
				return true
			}
		}
		return false
	case attrDashHyph:
		return ok && (v == a.val || strings.HasPrefix(v, a.val+"-"))
	}
	return false
}

func (ps pseudoSelector) matches(n *Node, st selectorState) bool {
	switch ps.kind {
	case pseudoHost, pseudoHostContext:
		if st.scope == nil || n.live != st.scope.shadowHost {
			return false
		}
		if len(ps.args) == 0 {
			return ps.kind == pseudoHost
		}
		for p := n; p != nil; p = p.Parent {
			for _, arg := range ps.args {
				if arg.matchesElement(p, st) {
					return true
				}
			}
			if ps.kind == pseudoHost {
				break
			}
		}
		return false
	case pseudoHover:
		return st.hover
	case pseudoFocus:
		return st.focus && !(st.noFocusWithin && ps.raw == "focus-within")
	case pseudoFocusVisible:
		return st.focus && st.focusVisible
	case pseudoActive:
		return st.active
	case pseudoRoot:
		return isRootElement(n)
	case pseudoScope:
		if st.scopeRoot != nil {
			return n == st.scopeRoot
		}
		return isRootElement(n)
	case pseudoFirstChild:
		return elementIndex(n) == 0
	case pseudoLastChild:
		return isLastElementChild(n)
	case pseudoOnlyChild:
		return elementIndex(n) == 0 && isLastElementChild(n)
	case pseudoNthChild:
		return nthMatches(elementIndex(n)+1, ps.a, ps.b) // 1-based position
	case pseudoNthOfType:
		return nthMatches(elementIndexOfType(n)+1, ps.a, ps.b) // 1-based, same-tag
	case pseudoChecked:
		_, ok := n.Attr("checked")
		return ok
	case pseudoDisabled:
		_, ok := n.Attr("disabled")
		return ok
	case pseudoEnabled:
		if !isFormControlNode(n) {
			return false // :enabled only applies to elements that CAN be disabled
		}
		_, disabled := n.Attr("disabled")
		return !disabled
	case pseudoRequired:
		if !isFormControlNode(n) {
			return false
		}
		_, ok := n.Attr("required")
		return ok
	case pseudoOptional:
		if !isFormControlNode(n) {
			return false
		}
		_, ok := n.Attr("required")
		return !ok
	case pseudoReadOnly:
		// Per spec :read-only matches everything that is NOT user-alterable —
		// including ordinary elements, not just locked fields.
		return !isEditableNode(n)
	case pseudoReadWrite:
		return isEditableNode(n)
	case pseudoNthLastChild:
		return nthMatches(elementIndexFromEnd(n)+1, ps.a, ps.b) // 1-based from end
	case pseudoEmpty:
		return isEmptyElement(n)
	case pseudoHas:
		for _, a := range ps.args {
			if hasRelativeMatch(n, a, st) {
				return true
			}
		}
		return false
	case pseudoNot:
		for _, a := range ps.args {
			if a.matchesElement(n, st) {
				return false
			}
		}
		return true
	case pseudoIs, pseudoWhere:
		for _, a := range ps.args {
			if a.matchesElement(n, st) {
				return true
			}
		}
		return false
	case pseudoLink:
		if n.Tag != "a" && n.Tag != "area" {
			return false
		}
		_, ok := n.Attr("href")
		return ok
	case pseudoFirstOfType:
		return elementIndexOfType(n) == 0
	case pseudoLastOfType:
		return elementIndexOfTypeFromEnd(n) == 0
	case pseudoOnlyOfType:
		return elementIndexOfType(n) == 0 && elementIndexOfTypeFromEnd(n) == 0
	case pseudoNthLastOfType:
		return nthMatches(elementIndexOfTypeFromEnd(n)+1, ps.a, ps.b)
	case pseudoPlaceholderShown:
		if n.Tag != "input" && n.Tag != "textarea" {
			return false
		}
		_, has := n.Attr("placeholder")
		v, _ := n.Attr("value")
		return has && v == ""
	case pseudoLang:
		for a := n; a != nil; a = a.Parent {
			if l, ok := a.Attr("lang"); ok {
				l = strings.ToLower(l)
				return l == ps.raw || strings.HasPrefix(l, ps.raw+"-")
			}
		}
		return false
	case pseudoAlways:
		return true
	default: // pseudoUnsupported
		return false
	}
}

// nthMatches reports whether 1-based position pos satisfies An+B.
func nthMatches(pos, a, b int) bool {
	if a == 0 {
		return pos == b
	}
	// pos = a*k + b for some integer k >= 0.
	diff := pos - b
	if diff == 0 {
		return true
	}
	if a > 0 {
		return diff > 0 && diff%a == 0
	}
	return diff < 0 && diff%a == 0
}

// stripComments removes /* ... */ blocks.
func stripComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	// One pass: `/*` inside a string (`content:"/*"`) is text, not a
	// comment — and rebuilding the string per comment was quadratic.
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' {
			end := skipEscape(s, i)
			b.WriteString(s[i:end])
			i = end
			continue
		}
		if c == '"' || c == '\'' {
			end := stringEnd(s, i)
			b.WriteString(s[i:end])
			i = end
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 2
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// stringEnd returns the index just past the CSS string literal opening at
// s[i] (a quote), honoring backslash escapes; len(s) if unterminated.
func stringEnd(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++ // skip the escaped character
		case q:
			return j + 1
		}
	}
	return len(s)
}

// skipString advances past a string literal or escaped character at the
// cursor. Both are opaque to block scanning: escaped quotes in identifiers
// do not open strings, and escaped braces do not open or close blocks.
func (p *cssParser) skipString() bool {
	if p.src[p.pos] == '\\' {
		p.pos = skipEscape(p.src, p.pos)
		return true
	}
	if c := p.src[p.pos]; c == '"' || c == '\'' {
		p.pos = stringEnd(p.src, p.pos)
		return true
	}
	return false
}

type cssParser struct {
	src string
	pos int
}

func (p *cssParser) eof() bool { return p.pos >= len(p.src) }

func (p *cssParser) skipSpaces() {
	for !p.eof() && isSpace(p.src[p.pos]) {
		p.pos++
	}
}

func (p *cssParser) readUntil(delim byte) string {
	start := p.pos
	for !p.eof() && p.src[p.pos] != delim {
		if !p.skipString() {
			p.pos++
		}
	}
	return p.src[start:p.pos]
}

// readSelector reads a selector prelude up to the block-opening '{',
// ignoring '{' that appears inside `[...]` (attribute values may contain
// braces). Stops at EOF or the '{'.
func (p *cssParser) readSelector() string {
	start := p.pos
	depth := 0
	for !p.eof() {
		if p.skipString() {
			continue
		}
		c := p.src[p.pos]
		if c == '[' {
			depth++
		} else if c == ']' {
			if depth > 0 {
				depth--
			}
		} else if c == '{' && depth == 0 {
			break
		}
		p.pos++
	}
	return p.src[start:p.pos]
}

// ruleIndex buckets a stylesheet's rules by the subject compound of their
// selectors — its first class, else its id, else its tag, else "any" —
// the way browsers do, so styling an element tests only the rules that
// could match it instead of every rule in the sheet.
type ruleIndex struct {
	n                    int   // len(Rules) when built
	first                *Rule // &Rules[0] when built (a replaced slice rebuilds)
	byClass, byID, byTag map[string][]int
	// byAttr keys rules whose subject has no class, id or tag but tests an
	// attribute (`[data-color-mode] …`, `[hidden]`) by its name; root
	// holds `:root` subjects. Chrome's RuleSet buckets these the same way.
	byAttr map[string][]int
	root   []int
	any    []int
	// states[i] is the interactive-state pseudos rule i uses anywhere in
	// any selector (stateHover | …), for stateMask.
	states []uint8
	// cand memoizes candidateRules by element signature (tag, id, class
	// attribute): pages repeat the same few signatures thousands of times.
	candMu sync.Mutex
	cand   map[string][]int
}

const (
	stateHover uint8 = 1 << iota
	stateFocus
	stateFocusVisible
	stateActive
)

func buildRuleIndex(rules []Rule) *ruleIndex {
	ix := &ruleIndex{n: len(rules), byClass: map[string][]int{}, byID: map[string][]int{}, byTag: map[string][]int{},
		byAttr: map[string][]int{}, states: make([]uint8, len(rules))}
	if len(rules) > 0 {
		ix.first = &rules[0]
	}
	add := func(m map[string][]int, k string, i int) {
		if l := m[k]; len(l) == 0 || l[len(l)-1] != i {
			m[k] = append(l, i)
		}
	}
	for i, r := range rules {
		for _, sel := range r.Selectors {
			if len(sel.parts) == 0 {
				continue
			}
			for _, st := range [...]struct {
				kind pseudoKind
				bit  uint8
			}{{pseudoHover, stateHover}, {pseudoFocus, stateFocus},
				{pseudoFocusVisible, stateFocusVisible}, {pseudoActive, stateActive}} {
				if sel.hasPseudo(st.kind) {
					ix.states[i] |= st.bit
				}
			}
			sub := sel.parts[len(sel.parts)-1].sel
			if len(sub.slotArgs) > 0 || sub.partName != "" {
				sub = simpleSelector{}
			}
			keys, ok := subjectBuckets(sub, nil)
			if !ok {
				if l := ix.any; len(l) == 0 || l[len(l)-1] != i {
					ix.any = append(ix.any, i)
				}
				continue
			}
			for _, k := range keys {
				switch k.kind {
				case bucketClass:
					add(ix.byClass, k.key, i)
				case bucketID:
					add(ix.byID, k.key, i)
				case bucketTag:
					add(ix.byTag, k.key, i)
				case bucketAttr:
					add(ix.byAttr, k.key, i)
				case bucketRoot:
					if l := ix.root; len(l) == 0 || l[len(l)-1] != i {
						ix.root = append(ix.root, i)
					}
				}
			}
		}
	}
	return ix
}

type bucketKind uint8

const (
	bucketClass bucketKind = iota
	bucketID
	bucketTag
	bucketAttr
	bucketRoot
)

type ruleBucket struct {
	kind bucketKind
	key  string
}

// subjectBuckets appends the index buckets an element must be in for sub
// to match it — one, or one per argument of a keyless :is() / :where()
// whose arguments all have one. ok is false when sub can match without
// any: such a rule is tried on every element.
func subjectBuckets(sub simpleSelector, out []ruleBucket) ([]ruleBucket, bool) {
	switch {
	case len(sub.classes) > 0:
		return append(out, ruleBucket{bucketClass, sub.classes[0]}), true
	case sub.id != "":
		return append(out, ruleBucket{bucketID, sub.id}), true
	case sub.tag != "" && sub.tag != "*":
		return append(out, ruleBucket{bucketTag, strings.ToLower(sub.tag)}), true
	case len(sub.attrs) > 0:
		return append(out, ruleBucket{bucketAttr, strings.ToLower(sub.attrs[0].name)}), true
	}
	for _, ps := range sub.pseudos {
		if ps.kind == pseudoRoot {
			return append(out, ruleBucket{bucketRoot, ""}), true
		}
	}
	for _, ps := range sub.pseudos {
		if ps.kind != pseudoIs && ps.kind != pseudoWhere || len(ps.args) == 0 {
			continue
		}
		start, all := len(out), true
		for _, a := range ps.args {
			if len(a.parts) == 0 {
				all = false
				break
			}
			var ok bool
			if out, ok = subjectBuckets(a.parts[len(a.parts)-1].sel, out); !ok {
				all = false
				break
			}
		}
		if all {
			return out, true
		}
		out = out[:start]
	}
	return out, false
}

func (s *Stylesheet) ruleIndex() *ruleIndex {
	s.idxMu.Lock()
	defer s.idxMu.Unlock()
	var first *Rule
	if len(s.Rules) > 0 {
		first = &s.Rules[0]
	}
	if s.idx == nil || s.idx.n != len(s.Rules) || s.idx.first != first {
		s.idx = buildRuleIndex(s.Rules)
	}
	return s.idx
}

// stateMask ORs the state pseudos of the author rules that may match n. A
// state absent from it cannot change which of those rules match, so that
// state's variant of n is its resting style.
func (s *Stylesheet) stateMask(n *Node) uint8 {
	ix := s.ruleIndex()
	var m uint8
	for _, i := range s.candidateRules(n) {
		m |= ix.states[i]
	}
	return m
}

// candidateRules lists, in source order, the indexes of the rules that
// may match n: those whose subject keys off one of n's classes, its id or
// its tag, plus the rules keyed off nothing.
func (s *Stylesheet) candidateRules(n *Node) []int {
	ix := s.ruleIndex()
	id, _ := n.Attr("id")
	cls, _ := n.Attr("class")
	key := n.Tag + "\x00" + id + "\x00" + cls
	// The signature also carries what the attribute and root buckets see.
	if isRootElement(n) && len(ix.root) > 0 {
		key += "\x00:root"
	}
	if len(ix.byAttr) > 0 && len(n.Attrs) > 0 {
		var names []string
		for a := range n.Attrs {
			if a = strings.ToLower(a); len(ix.byAttr[a]) > 0 {
				names = append(names, a)
			}
		}
		if len(names) > 0 {
			slices.Sort(names)
			key += "\x00" + strings.Join(names, "\x00")
		}
	}
	ix.candMu.Lock()
	if l, ok := ix.cand[key]; ok {
		ix.candMu.Unlock()
		return l
	}
	ix.candMu.Unlock()
	out := ix.collectCandidates(n, id)
	ix.candMu.Lock()
	if ix.cand == nil {
		ix.cand = map[string][]int{}
	}
	if len(ix.cand) < 1<<16 {
		ix.cand[key] = out
	}
	ix.candMu.Unlock()
	return out
}

// svgStandIn reports an <img> a host put in place of an inline <svg>
// (attribute data-svg-inline): `svg` type selectors match it too, so a
// page's `.icon > svg { width: 18px }` still sizes it.
func (n *Node) svgStandIn() bool {
	return n.Tag == "img" && n.Attrs["data-svg-inline"] != ""
}

func (ix *ruleIndex) collectCandidates(n *Node, id string) []int {
	lists := make([][]int, 0, 4)
	if len(ix.any) > 0 {
		lists = append(lists, ix.any)
	}
	if l := ix.byTag[strings.ToLower(n.Tag)]; len(l) > 0 {
		lists = append(lists, l)
	}
	if n.svgStandIn() {
		if l := ix.byTag["svg"]; len(l) > 0 {
			lists = append(lists, l)
		}
	}
	if id != "" {
		if l := ix.byID[id]; len(l) > 0 {
			lists = append(lists, l)
		}
	}
	if len(ix.root) > 0 && isRootElement(n) {
		lists = append(lists, ix.root)
	}
	if len(ix.byAttr) > 0 {
		for a := range n.Attrs {
			if l := ix.byAttr[strings.ToLower(a)]; len(l) > 0 {
				lists = append(lists, l)
			}
		}
	}
	for _, cl := range n.classFields() {
		if l := ix.byClass[cl]; len(l) > 0 {
			lists = append(lists, l)
		}
	}
	switch len(lists) {
	case 0:
		return nil
	case 1:
		return lists[0]
	}
	var out []int
	for _, l := range lists {
		out = append(out, l...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// elementIndexOfTypeFromEnd is n's 0-based position among its same-tag
// element siblings, counted from the last.
func elementIndexOfTypeFromEnd(n *Node) int {
	p := siblingParent(n)
	if p == nil {
		return 0
	}
	idx, seen := 0, false
	for i := len(p.Children) - 1; i >= 0; i-- {
		c := p.Children[i]
		if c == n {
			seen = true
			break
		}
		if c.Type == ElementNode && c.Tag == n.Tag {
			idx++
		}
	}
	if !seen {
		return 0
	}
	return idx
}

func (ss simpleSelector) isHost() bool {
	for _, ps := range ss.pseudos {
		if ps.kind == pseudoHost || ps.kind == pseudoHostContext {
			return true
		}
	}
	return false
}
