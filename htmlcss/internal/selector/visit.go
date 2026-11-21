package selector

// One AST walk serves both matching (rule-set bucket, which pseudo states and
// structural information a rule reads) and invalidation (which class, id,
// attribute and tag changes can flip a rule, where :has() arguments are). The
// RFC 0006 rule is that the two must come from the same visitor, so a new
// selector feature cannot be taught to the matcher and forgotten by
// invalidation (audit 02 §4 item 2; Blink's RuleInvalidationDataVisitor,
// core/css/invalidation/rule_invalidation_data_visitor.cc, BSD).

// VisitContext tells a Visitor where a node sits.
type VisitContext struct {
	// Subject: the node constrains the element the top-level selector
	// matches. True for the rightmost compound, and through the rightmost
	// compounds of :is() :where() :not() :nth-child(... of S) ::slotted()
	// arguments and of '&' expansions.
	Subject bool
	// InHas: inside a :has() argument (another element than the anchor).
	InHas bool
	// Negated: inside an odd number of :not().
	Negated bool
	// Within is the functional pseudo-class, pseudo-element or '&' whose
	// argument contains the node; nil at the top level.
	Within *Simple
	// Depth counts the enclosing arguments.
	Depth int
}

// Visitor receives the nodes of a selector in source order.
type Visitor interface {
	// Simple is called for each simple selector. Returning false skips its
	// arguments (and, for '&', the parent rule's selectors).
	Simple(s *Simple, ctx VisitContext) bool
	// Combinator is called for each combinator, including the leading
	// combinator of a relative selector in :has().
	Combinator(c Combinator, ctx VisitContext)
}

// Walk visits every item of l.
func Walk(l *List, v Visitor) {
	if l == nil {
		return
	}
	for _, c := range l.Items {
		walkComplex(c, v, VisitContext{Subject: true})
	}
}

// WalkComplex visits one complex selector as a top-level selector.
func WalkComplex(c *Complex, v Visitor) { walkComplex(c, v, VisitContext{Subject: true}) }

func walkComplex(c *Complex, v Visitor, ctx VisitContext) {
	if c.Unparsed {
		return
	}
	if c.Relative != CombNone {
		v.Combinator(c.Relative, ctx)
	}
	for i, cp := range c.Compounds {
		if i > 0 {
			v.Combinator(c.Combinators[i-1], ctx)
		}
		cctx := ctx
		cctx.Subject = ctx.Subject && i == len(c.Compounds)-1
		for _, s := range cp.Simples {
			walkSimple(s, v, cctx)
		}
	}
}

func walkSimple(s *Simple, v Visitor, ctx VisitContext) {
	if !v.Simple(s, ctx) {
		return
	}
	inner := ctx
	inner.Within = s
	inner.Depth++
	switch {
	case s.Kind == KindNesting:
		for _, c := range s.Parent.Resolved() {
			walkComplex(c, v, inner)
		}
		return
	case s.Args == nil:
		return
	}
	switch s.Pseudo {
	case PseudoHas:
		inner.InHas, inner.Subject = true, false
	case PseudoNot:
		inner.Negated = !ctx.Negated
	case PseudoHost, PseudoHostContext, PseudoCue, PseudoWebkitAny:
		inner.Subject = false
	}
	for _, c := range s.Args.Items {
		walkComplex(c, v, inner)
	}
}

// PseudoSet is a set of PseudoIDs.
type PseudoSet [(int(pseudoCount) + 63) / 64]uint64

// Add inserts p.
func (ps *PseudoSet) Add(p PseudoID) { ps[p/64] |= 1 << (p % 64) }

// Has reports whether p is in the set.
func (ps *PseudoSet) Has(p PseudoID) bool { return ps[p/64]&(1<<(p%64)) != 0 }

// FeatureSet lists the names a selector part tests. Tags and attribute names
// are as stored in the AST (ASCII-lowercased in HTML mode).
type FeatureSet struct {
	Classes    []string
	IDs        []string
	Attributes []string
	Tags       []string
	Pseudos    PseudoSet
}

func addUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func (f *FeatureSet) add(s *Simple) {
	switch s.Kind {
	case KindClass:
		f.Classes = addUnique(f.Classes, s.Name)
	case KindID:
		f.IDs = addUnique(f.IDs, s.Name)
	case KindAttribute:
		f.Attributes = addUnique(f.Attributes, s.Name)
	case KindType:
		f.Tags = addUnique(f.Tags, s.Name)
	case KindPseudoClass, KindPseudoElement:
		f.Pseudos.Add(s.Pseudo)
	}
}

// BucketKind is the rule-set bucket a selector is filed under.
type BucketKind uint8

const (
	BucketUniversal BucketKind = iota
	BucketID
	BucketClass
	BucketAttribute
	BucketTag
)

// Bucket is the most selective key of the subject compound's own simple
// selectors (id, then class, then attribute, then tag), the rule-set index a
// matcher looks a candidate element up by (Blink's RuleSet buckets).
type Bucket struct {
	Kind BucketKind
	Name string
}

// Metadata is everything matching and invalidation read from a complex
// selector, produced by one Walk.
type Metadata struct {
	Specificity Specificity
	Bucket      Bucket

	// Subject: features of the subject compound (see VisitContext.Subject).
	// All: features anywhere, including ancestors, siblings and :has().
	Subject FeatureSet
	All     FeatureSet

	// Has lists the :has() pseudo-classes in walk order, including ones
	// nested in :is()/:not() or reached through '&'; their Args are the
	// relative selectors invalidation must watch.
	Has []*Simple

	// Structural: a structural pseudo-class (selectors-4 §14) occurs.
	// SiblingIndex: a child-index pseudo-class occurs (sibling insertion or
	// removal can flip it). Sibling: a '+' or '~' combinator occurs anywhere,
	// including inside logical-combination and :has() arguments.
	// Ancestor: a descendant or child combinator occurs.
	Structural   bool
	SiblingIndex bool
	Sibling      bool
	Ancestor     bool
	// UserAction: :hover/:active/:focus/:focus-visible/:focus-within occur.
	UserAction bool
	// Nesting: '&' occurs (resolved against its parent when one is set).
	Nesting bool
	// PseudoElement is the subject compound's (first) pseudo-element, or
	// PseudoUnknown.
	PseudoElement PseudoID
}

type metaVisitor struct{ m *Metadata }

func (mv metaVisitor) Simple(s *Simple, ctx VisitContext) bool {
	m := mv.m
	m.All.add(s)
	if ctx.Subject {
		m.Subject.add(s)
	}
	switch s.Kind {
	case KindNesting:
		m.Nesting = true
	case KindPseudoClass:
		switch {
		case s.Pseudo == PseudoHas:
			m.Has = append(m.Has, s)
		}
		if s.Pseudo.IsStructural() {
			m.Structural = true
		}
		if s.Pseudo.DependsOnSiblings() {
			m.SiblingIndex = true
		}
		if s.Pseudo.IsUserAction() {
			m.UserAction = true
		}
	case KindPseudoElement:
		if ctx.Subject && ctx.Depth == 0 && m.PseudoElement == PseudoUnknown {
			m.PseudoElement = s.Pseudo
		}
	}
	return true
}

func (mv metaVisitor) Combinator(c Combinator, ctx VisitContext) {
	switch c {
	case CombNextSibling, CombSubsequentSibling:
		mv.m.Sibling = true
	case CombDescendant, CombChild:
		mv.m.Ancestor = true
	}
}

// Analyze computes the Metadata of one complex selector.
func Analyze(c *Complex) Metadata {
	m := Metadata{Specificity: c.Specificity()}
	WalkComplex(c, metaVisitor{&m})
	if rm := c.Rightmost(); rm != nil {
		m.Bucket = bucketOf(rm)
	}
	return m
}

func bucketOf(cp *Compound) Bucket {
	var b Bucket
	rank := func(k BucketKind) int {
		switch k {
		case BucketID:
			return 4
		case BucketClass:
			return 3
		case BucketAttribute:
			return 2
		case BucketTag:
			return 1
		}
		return 0
	}
	for _, s := range cp.Simples {
		var cand Bucket
		switch s.Kind {
		case KindID:
			cand = Bucket{BucketID, s.Name}
		case KindClass:
			cand = Bucket{BucketClass, s.Name}
		case KindAttribute:
			cand = Bucket{BucketAttribute, s.Name}
		case KindType:
			cand = Bucket{BucketTag, s.Name}
		case KindPseudoElement:
			return b // simples after a pseudo-element describe the pseudo-element
		default:
			continue
		}
		if rank(cand.Kind) > rank(b.Kind) {
			b = cand
		}
	}
	return b
}
