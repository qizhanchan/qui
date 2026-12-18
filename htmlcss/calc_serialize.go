package htmlcss

import (
	"slices"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Specified calc() serialization as Chrome writes it (css-values-4
// §10.12 simplification, §10.13 serialization): numeric leaves of a sum
// combine by unit and sort (number, percentage, then units by name)
// before the other terms; a product folds its numbers into one
// coefficient written first; a product inside a sum is parenthesized;
// math functions inside keep their names with their arguments
// serialized the same way.

type calcNode struct {
	leaf  bool
	num   float64
	unit  string     // "" number, "%" percentage, else a dimension unit
	sum   []calcTerm // a sum (len >= 1)
	prod  []calcFactor
	fn    string // a math function's name, args in fnArgs
	args  []*calcNode
	isSum bool
}

type calcTerm struct {
	neg  bool
	node *calcNode
}

type calcFactor struct {
	div  bool
	node *calcNode
}

// canonicalSpecifiedCalc serializes calc(children); false when the
// expression holds anything this serializer does not model (it is then
// kept as written).
func canonicalSpecifiedCalc(children []csssyntax.ComponentValue) (string, bool) {
	n, ok := parseCalcSum(children)
	if !ok {
		return "", false
	}
	n = simplifyCalc(n)
	return "calc(" + n.text(true) + ")", true
}

func parseCalcSum(vs []csssyntax.ComponentValue) (*calcNode, bool) {
	var terms []calcTerm
	var cur []csssyntax.ComponentValue
	neg := false
	flush := func() bool {
		if len(cur) == 0 {
			return false
		}
		p, ok := parseCalcProduct(cur)
		if !ok {
			return false
		}
		terms = append(terms, calcTerm{neg: neg, node: p})
		cur = nil
		return true
	}
	for i := range vs {
		c := vs[i]
		if c.Type == csssyntax.Whitespace {
			continue
		}
		if (c.IsDelim('+') || c.IsDelim('-')) && len(cur) > 0 {
			if !flush() {
				return nil, false
			}
			neg = c.IsDelim('-')
			continue
		}
		cur = append(cur, c)
	}
	if !flush() {
		return nil, false
	}
	if len(terms) == 1 && !terms[0].neg {
		return terms[0].node, true
	}
	return &calcNode{isSum: true, sum: terms}, true
}

func parseCalcProduct(vs []csssyntax.ComponentValue) (*calcNode, bool) {
	var factors []calcFactor
	div := false
	expect := true
	for i := range vs {
		c := &vs[i]
		if !expect {
			switch {
			case c.IsDelim('*'):
				div = false
			case c.IsDelim('/'):
				div = true
			default:
				return nil, false
			}
			expect = true
			continue
		}
		f, ok := parseCalcValue(c)
		if !ok {
			return nil, false
		}
		factors = append(factors, calcFactor{div: div, node: f})
		expect = false
	}
	if expect || len(factors) == 0 {
		return nil, false
	}
	if len(factors) == 1 && !factors[0].div {
		return factors[0].node, true
	}
	return &calcNode{prod: factors}, true
}

func parseCalcValue(c *csssyntax.ComponentValue) (*calcNode, bool) {
	switch c.Type {
	case csssyntax.Number:
		return &calcNode{leaf: true, num: c.Num}, true
	case csssyntax.Percentage:
		return &calcNode{leaf: true, num: c.Num, unit: "%"}, true
	case csssyntax.Dimension:
		return &calcNode{leaf: true, num: c.Num, unit: strings.ToLower(c.Unit())}, true
	case csssyntax.LeftParen:
		return parseCalcSum(c.Children)
	case csssyntax.Function:
		name := strings.ToLower(c.Value)
		if name == "calc" {
			return parseCalcSum(c.Children)
		}
		switch name {
		case "min", "max", "clamp", "sign", "abs", "round", "mod", "rem", "sqrt", "pow", "hypot",
			"sin", "cos", "tan", "asin", "acos", "atan", "atan2", "exp", "log":
		default:
			return nil, false
		}
		n := &calcNode{fn: name}
		for _, g := range splitCommas(c.Children) {
			a, ok := parseCalcSum(g)
			if !ok {
				// A keyword argument (round's strategy): keep it verbatim.
				g = nonWS(g)
				if len(g) == 1 && g[0].Type == csssyntax.Ident {
					n.args = append(n.args, &calcNode{fn: "\x00" + strings.ToLower(g[0].Value)})
					continue
				}
				return nil, false
			}
			n.args = append(n.args, simplifyCalc(a))
		}
		return n, true
	}
	return nil, false
}

// simplifyCalc folds numbers in products and like leaves in sums,
// flattening nested sums.
func simplifyCalc(n *calcNode) *calcNode {
	switch {
	case n.isSum:
		var leaves []*calcNode
		var others []calcTerm
		var add func(t calcTerm)
		add = func(t calcTerm) {
			x := simplifyCalc(t.node)
			if x.isSum {
				for _, st := range x.sum {
					add(calcTerm{neg: st.neg != t.neg, node: st.node})
				}
				return
			}
			if x.leaf {
				v := x.num
				if t.neg {
					v = -v
				}
				for _, l := range leaves {
					if l.unit == x.unit {
						l.num += v
						return
					}
				}
				leaves = append(leaves, &calcNode{leaf: true, num: v, unit: x.unit})
				return
			}
			if len(x.prod) > 0 && t.neg {
				x = negateProduct(x)
				t.neg = false
			}
			others = append(others, calcTerm{neg: t.neg, node: x})
		}
		for _, t := range n.sum {
			add(t)
		}
		slices.SortStableFunc(leaves, func(a, b *calcNode) int { return strings.Compare(unitRank(a.unit), unitRank(b.unit)) })
		out := &calcNode{isSum: true}
		for _, l := range leaves {
			out.sum = append(out.sum, calcTerm{node: l})
		}
		out.sum = append(out.sum, others...)
		if len(out.sum) == 1 && !out.sum[0].neg {
			return out.sum[0].node
		}
		return out
	case len(n.prod) > 0:
		coef := 1.0
		unit := ""
		var rest []calcFactor
		for _, f := range n.prod {
			x := simplifyCalc(f.node)
			if x.leaf && (x.unit == "" || unit == "" && !f.div) {
				if x.unit != "" {
					unit = x.unit
				}
				if f.div {
					if x.num == 0 {
						return n
					}
					coef /= x.num
				} else {
					coef *= x.num
				}
				continue
			}
			rest = append(rest, calcFactor{div: f.div, node: x})
		}
		lead := &calcNode{leaf: true, num: coef, unit: unit}
		if len(rest) == 0 {
			return lead
		}
		out := &calcNode{}
		if coef != 1 || unit != "" {
			out.prod = append(out.prod, calcFactor{node: lead})
		}
		out.prod = append(out.prod, rest...)
		if len(out.prod) == 1 && !out.prod[0].div {
			return out.prod[0].node
		}
		return out
	}
	return n
}

// negateProduct folds a sum term's minus sign into a product's leading
// coefficient.
func negateProduct(x *calcNode) *calcNode {
	if f := x.prod[0]; !f.div && f.node.leaf {
		c := *f.node
		c.num = -c.num
		out := &calcNode{prod: append([]calcFactor{{node: &c}}, x.prod[1:]...)}
		return out
	}
	return &calcNode{prod: append([]calcFactor{{node: &calcNode{leaf: true, num: -1}}}, x.prod...)}
}

func unitRank(u string) string {
	switch u {
	case "":
		return "0"
	case "%":
		return "1"
	}
	return "2" + u
}

// text serializes the node; top marks the calc()'s own level, where a
// product needs no parentheses.
func (n *calcNode) text(top bool) string {
	switch {
	case n.leaf:
		return fmtNum(n.num) + n.unit
	case strings.HasPrefix(n.fn, "\x00"):
		return n.fn[1:]
	case n.fn != "":
		parts := make([]string, len(n.args))
		for i, a := range n.args {
			parts[i] = a.text(true)
		}
		return n.fn + "(" + strings.Join(parts, ", ") + ")"
	case n.isSum:
		var b strings.Builder
		for i, t := range n.sum {
			s := t.node.text(false)
			neg := t.neg
			if t.node.leaf && t.node.num < 0 && i > 0 {
				neg, s = !neg, fmtNum(-t.node.num)+t.node.unit
			} else if len(t.node.prod) > 0 && i > 0 {
				if l := t.node.prod[0].node; l.leaf && l.num < 0 {
					c := *t.node
					lc := *l
					lc.num = -lc.num
					c.prod = append([]calcFactor{{node: &lc}}, t.node.prod[1:]...)
					neg, s = !neg, c.text(false)
				}
			}
			switch {
			case i == 0 && neg:
				b.WriteString("-" + s) // never produced for leaves
			case i == 0:
				b.WriteString(s)
			case neg:
				b.WriteString(" - " + s)
			default:
				b.WriteString(" + " + s)
			}
		}
		if top {
			return b.String()
		}
		return "(" + b.String() + ")"
	case len(n.prod) > 0:
		var b strings.Builder
		for i, f := range n.prod {
			if i > 0 {
				if f.div {
					b.WriteString(" / ")
				} else {
					b.WriteString(" * ")
				}
			}
			b.WriteString(f.node.text(false))
		}
		if top {
			return b.String()
		}
		return "(" + b.String() + ")"
	}
	return ""
}
