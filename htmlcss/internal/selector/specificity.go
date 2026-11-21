package selector

// Specificity is the (A, B, C) triple of selectors-4 §15.
type Specificity struct {
	A, B, C int
}

// Less reports whether s is less specific than o.
func (s Specificity) Less(o Specificity) bool {
	if s.A != o.A {
		return s.A < o.A
	}
	if s.B != o.B {
		return s.B < o.B
	}
	return s.C < o.C
}

func (s Specificity) add(o Specificity) Specificity {
	return Specificity{s.A + o.A, s.B + o.B, s.C + o.C}
}

func maxSpec(a, b Specificity) Specificity {
	if a.Less(b) {
		return b
	}
	return a
}

// Specificity returns the specificity of one complex selector. The
// specificity of a list depends on which item matched (selectors-4 §15), so
// callers ask per item; MaxSpecificity gives the :is()-style maximum.
//
//   - ids count in A; classes, attributes and pseudo-classes in B; types and
//     pseudo-elements in C; the universal selector counts nothing;
//   - :is(), :not(), :has() and '&' take the maximum over their argument
//     (for '&': the parent rule's list, css-nesting-1 §3), :where() is zero,
//     :nth-child(An+B of S) is one pseudo-class plus the maximum of S;
//   - :host(), :host-context() are a pseudo-class plus their argument and
//     ::slotted() a pseudo-element plus its argument (css-shadow-1);
//   - items a forgiving list dropped count zero (selectors-4 §4.1);
//   - an implicit '&' (relative nested selector) counts like an explicit one
//     (css-nesting-1 §2); a '&' outside nesting is :scope-like and counts
//     zero (WPT css-nesting/top-level-parent-pseudo-specificity.html).
func (c *Complex) Specificity() Specificity {
	var sp Specificity
	if c.Unparsed {
		return sp
	}
	for _, cp := range c.Compounds {
		for _, s := range cp.Simples {
			sp = sp.add(s.Specificity())
		}
	}
	return sp
}

// MaxSpecificity is the largest item specificity of l (zero when empty).
func (l *List) MaxSpecificity() Specificity {
	var sp Specificity
	if l == nil {
		return sp
	}
	for _, c := range l.Items {
		sp = maxSpec(sp, c.Specificity())
	}
	return sp
}

// Specificity returns the contribution of one simple selector.
func (s *Simple) Specificity() Specificity {
	switch s.Kind {
	case KindID:
		return Specificity{A: 1}
	case KindClass, KindAttribute:
		return Specificity{B: 1}
	case KindType:
		return Specificity{C: 1}
	case KindUniversal:
		return Specificity{}
	case KindNesting:
		var sp Specificity
		for _, c := range s.Parent.Resolved() {
			sp = maxSpec(sp, c.Specificity())
		}
		return sp
	case KindPseudoElement:
		sp := Specificity{C: 1}
		if s.Pseudo == PseudoSlotted {
			sp = sp.add(s.Args.MaxSpecificity())
		}
		return sp
	}
	// Pseudo-classes.
	switch s.Pseudo {
	case PseudoIs, PseudoNot, PseudoHas:
		return s.Args.MaxSpecificity()
	case PseudoWhere:
		return Specificity{}
	case PseudoNthChild, PseudoNthLastChild, PseudoHost, PseudoHostContext:
		return Specificity{B: 1}.add(s.Args.MaxSpecificity())
	}
	return Specificity{B: 1}
}
