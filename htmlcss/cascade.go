package htmlcss

import (
	"slices"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
)

// foldCascade turns the declarations matching an element, already sorted
// into cascade order (lowest priority first), into the cascaded value of
// each property.
//
// Each property keeps its candidate chain (css-cascade-5 §6, Blink's
// CascadeMap keeps a priority list per property) so that the revert
// keywords can roll back to an earlier candidate:
//   - revert: to the last candidate of a lower origin (author → UA), or
//     none (css-cascade-5 §7.3.3);
//   - revert-layer: to the last candidate in another layer of the same
//     origin, or of a lower origin (§7.3.4);
//   - revert-rule: to the last candidate from another declaration block
//     (css-cascade-6).
//
// `all` (§3.2) is a candidate in the chain of every property it covers.
// The winners are then folded in cascade order as before: a shorthand
// evicts the longhands an earlier winner set, and logical box properties
// map onto physical ones.
func foldCascade(decls []matchedDecl, flow logicalFlow) map[string]string {
	chains := make(map[string][]int, len(decls))
	order := make([]string, 0, len(decls))
	var alls []int
	for i := range decls {
		p := decls[i].decl.Property
		// A legacy alias is the same property under another name
		// (css-cascade-5 §2.1 legacy name aliases).
		if std, ok := legacyNameAliases[p]; ok {
			decls[i].decl.Property = std
			p = std
		}
		if p == "all" {
			alls = append(alls, i)
			continue
		}
		if _, ok := chains[p]; !ok {
			order = append(order, p)
		}
		chains[p] = append(chains[p], i)
	}
	if len(alls) > 0 {
		order = addAllCandidates(decls, alls, chains, order)
	}

	type winner struct {
		at   int
		prop string
		val  string
	}
	winners := make([]winner, 0, len(order))
	for _, p := range order {
		chain := chains[p]
		k := len(chain) - 1
		if k < 0 || revertKeyword(decls[chain[k]].decl.Value) == "" {
			winners = append(winners, winner{at: chain[k], prop: p, val: decls[chain[k]].decl.Value})
			if k >= 0 && strings.HasPrefix(p, "--") && hasSubstitution(decls[chain[k]].decl.Value) {
				// Substitution may leave a revert keyword as the whole
				// value (css-variables-2 §2): keep where each would roll
				// back to.
				for _, kw := range []string{"revert", "revert-layer", "revert-rule"} {
					winners = append(winners, winner{at: chain[k], prop: customRevertKey(kw, p), val: customRevertValue(decls, chain, k, kw)})
				}
			}
			continue
		}
		// A revert keyword: roll back along the chain the property shares
		// with the shorthands that set it (the UA's `margin` is a
		// candidate for `margin-top: revert`).
		full := familyChain(chains, p)
		k = slices.Index(full, chain[k])
		for k >= 0 {
			kw := revertKeyword(decls[full[k]].decl.Value)
			if kw == "" {
				break
			}
			k = revertTarget(decls, full, k, kw)
		}
		if k < 0 {
			continue // reverted past every origin: unset, the absent value
		}
		d := &decls[full[k]]
		val := d.decl.Value
		if src := d.decl.Property; src != p && src != "all" {
			v, ok := longhandFromShorthand(src, val, p)
			if !ok {
				continue
			}
			val = v
		}
		// The rolled-back value takes the reverting declaration's place in
		// the cascade order: it still comes after an earlier shorthand.
		winners = append(winners, winner{at: chain[len(chain)-1], prop: p, val: val})
	}
	slices.SortFunc(winners, func(a, b winner) int { return a.at - b.at })

	merged := make(map[string]string, len(winners))
	for _, w := range winners {
		for _, lh := range shorthandLonghands[w.prop] {
			delete(merged, lh)
		}
		merged[w.prop] = w.val
		mergeLogicalBox(merged, Declaration{Property: w.prop, Value: w.val}, flow)
	}
	return merged
}

func revertKeyword(v string) string {
	switch kw := strings.ToLower(strings.TrimSpace(v)); kw {
	case "revert", "revert-layer", "revert-rule":
		return kw
	}
	return ""
}

// origin is a declaration's cascade origin for revert: 0 user agent, 1
// author (style rules, the style attribute, presentational hints).
func (m *matchedDecl) origin() int {
	if m.tier == 0 {
		return 0
	}
	return 1
}

// revertTarget returns the index in chain of the candidate a revert
// keyword at chain[k] rolls back to, or -1.
func revertTarget(decls []matchedDecl, chain []int, k int, kw string) int {
	cur := &decls[chain[k]]
	for j := k - 1; j >= 0; j-- {
		c := &decls[chain[j]]
		switch kw {
		case "revert":
			if c.origin() < cur.origin() {
				return j
			}
		case "revert-layer":
			if c.origin() < cur.origin() || c.layer != cur.layer || c.tier != cur.tier && cur.tier == 2 {
				return j
			}
		case "revert-rule":
			if c.rule != cur.rule || c.origin() != cur.origin() {
				return j
			}
		}
	}
	return -1
}

// addAllCandidates inserts each `all` declaration into the chain of every
// property it sets. Only properties with candidates of their own, plus —
// for the keywords that differ from absence — the inherited (initial) or
// non-inherited (inherit) longhands the engine reads, need a chain.
func addAllCandidates(decls []matchedDecl, alls []int, chains map[string][]int, order []string) []string {
	need := map[string]bool{}
	for _, a := range alls {
		switch strings.ToLower(strings.TrimSpace(decls[a].decl.Value)) {
		case "initial", "unset":
			if strings.EqualFold(strings.TrimSpace(decls[a].decl.Value), "initial") {
				for p := range inheritedBuiltins {
					need[p] = true
				}
			}
			// Properties whose tag default is not their initial value.
			for _, p := range engineNonInherited {
				need[p] = true
			}
		case "inherit":
			for p := range builtinInitial {
				if !inheritedBuiltins[p] {
					need[p] = true
				}
			}
			for _, p := range engineNonInherited {
				need[p] = true
			}
		}
	}
	for p := range chains {
		need[p] = true
	}
	for p := range need {
		if strings.HasPrefix(p, "--") || p == "direction" || p == "unicode-bidi" {
			continue
		}
		if lh := shorthandLonghands[p]; len(lh) == 0 && !cssprops.AffectedByAll(p) {
			if _, known := cssprops.Lookup(p); known || cssprops.Supported(p) {
				continue
			}
		}
		c := chains[p]
		if c == nil {
			order = append(order, p)
		}
		for _, a := range alls {
			c = append(c, a)
		}
		slices.Sort(c)
		chains[p] = c
	}
	return order
}

// engineNonInherited are non-inherited properties whose absence the
// engine does not read as their initial value for an element with UA
// defaults, so `all: inherit` must name them.
var engineNonInherited = []string{
	"display", "margin", "padding", "border", "background", "width", "height",
	"position", "top", "right", "bottom", "left", "float", "clear", "overflow",
	"text-decoration", "vertical-align", "opacity", "box-sizing", "outline",
}

// familyChain merges the chain of property p with those of the shorthands
// that set it, in cascade order.
func familyChain(chains map[string][]int, p string) []int {
	out := append([]int(nil), chains[p]...)
	for _, sh := range shorthandsOf[p] {
		out = append(out, chains[sh]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// shorthandsOf maps a longhand (or sub-shorthand) to the shorthands that
// set it.
var shorthandsOf = func() map[string][]string {
	m := map[string][]string{}
	for sh, lhs := range shorthandLonghands {
		for _, lh := range lhs {
			m[lh] = append(m[lh], sh)
		}
	}
	// The narrowest shorthand first: when a wider one and a narrower one
	// both survive the cascade, the narrower came later (a later wider
	// shorthand drops it).
	for _, shs := range m {
		slices.SortFunc(shs, func(a, b string) int {
			if d := len(shorthandLonghands[a]) - len(shorthandLonghands[b]); d != 0 {
				return d
			}
			return strings.Compare(a, b)
		})
	}
	return m
}()

// longhandFromShorthand extracts one longhand's value from a shorthand
// declaration, for the shorthands whose components are positional (the
// box properties: css-box-4 §margin, §padding, css-backgrounds-3 §border,
// css-position-3 §inset, css-align-3 §gap, css-overflow-3 §overflow).
func longhandFromShorthand(sh, val, lh string) (string, bool) {
	if cssWideKeyword(val) != "" || revertKeyword(val) != "" {
		return val, true
	}
	if strings.Contains(strings.ToLower(val), "var(") {
		return "", false
	}
	f := fieldsTopLevel(val)
	side := func(sides []string) (string, bool) {
		if len(f) == 0 || len(f) > 4 {
			return "", false
		}
		i := slices.Index(sides, lh)
		if i < 0 {
			return "", false
		}
		// 1 value: all; 2: block | inline; 3: top | inline | bottom; 4: t r b l.
		idx := [5][4]int{{}, {0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}[len(f)]
		return f[idx[i]], true
	}
	switch sh {
	case "border-radius":
		corners, ok := expandBorderRadius(val)
		if i := slices.Index(borderRadiusCorners[:], lh); ok && i >= 0 {
			return corners[i], true
		}
		return "", false
	case "margin", "padding":
		return side([]string{sh + "-top", sh + "-right", sh + "-bottom", sh + "-left"})
	case "inset":
		return side([]string{"top", "right", "bottom", "left"})
	case "border-width", "border-style", "border-color":
		part := strings.TrimPrefix(sh, "border-")
		return side([]string{"border-top-" + part, "border-right-" + part, "border-bottom-" + part, "border-left-" + part})
	case "gap":
		if len(f) == 0 || len(f) > 2 {
			return "", false
		}
		if lh == "row-gap" || len(f) == 1 {
			return f[0], true
		}
		return f[1], true
	case "border", "border-top", "border-right", "border-bottom", "border-left", "outline":
		// <line-width> || <line-style> || <color>: classify each token.
		part := lh[strings.LastIndexByte(lh, '-')+1:]
		if sh != "outline" && sh != "border" && !strings.HasPrefix(lh, sh+"-") {
			return "", false
		}
		if sh == "border" && !strings.HasPrefix(lh, "border-") {
			return "", false
		}
		width, style, color := "medium", "none", "currentcolor"
		for _, t := range f {
			switch lt := strings.ToLower(t); {
			case lineStyles[lt]:
				style = t
			case lt == "thin" || lt == "medium" || lt == "thick" || isLengthToken(lt):
				width = t
			default:
				color = t
			}
		}
		switch part {
		case "width":
			return width, true
		case "style":
			return style, true
		case "color":
			return color, true
		}
		return "", false
	case "overflow":
		if len(f) == 0 || len(f) > 2 {
			return "", false
		}
		if lh == "overflow-x" || len(f) == 1 {
			return f[0], true
		}
		return f[1], true
	}
	// Any other shorthand the engine expands.
	if _, vals, ok := ExpandShorthand(sh, val); ok {
		if v, ok := vals[lh]; ok {
			return v, true
		}
		// A position sub-shorthand reads back from its two axes.
		if x, ok := vals[lh+"-x"]; ok {
			xs, ys := splitTopLevel(x, ','), splitTopLevel(vals[lh+"-y"], ',')
			if len(xs) == len(ys) {
				out := make([]string, len(xs))
				for i := range xs {
					out[i] = joinPositionXY(strings.TrimSpace(xs[i]), strings.TrimSpace(ys[i]))
				}
				return strings.Join(out, ", "), true
			}
		}
	}
	return "", false
}

var lineStyles = map[string]bool{"none": true, "hidden": true, "dotted": true, "dashed": true,
	"solid": true, "double": true, "groove": true, "ridge": true, "inset": true, "outset": true, "auto": true}

// isLengthToken reports a <length> token (a dimension, a zero, or a math
// function).
func isLengthToken(t string) bool {
	if t == "0" || strings.HasPrefix(t, "calc(") || strings.HasPrefix(t, "min(") ||
		strings.HasPrefix(t, "max(") || strings.HasPrefix(t, "clamp(") {
		return true
	}
	if t == "" || !(t[0] >= '0' && t[0] <= '9' || t[0] == '.' || t[0] == '-' || t[0] == '+') {
		return false
	}
	return strings.IndexFunc(t, func(r rune) bool { return r >= 'a' && r <= 'z' }) > 0
}

// customRevertKey names the hidden entry holding where a custom property's
// value rolls back to when substitution turns it into a revert keyword.
// interpret takes these entries out (takeCustomReverts) before anything
// reads the map.
func customRevertKey(kw, prop string) string {
	return "\x00" + kw + "\x00" + prop
}

// revertedAway marks a custom property reverted past every origin: unset,
// which for a custom property inherits.
const revertedAway = "\x00unset"

// customRevertValue is the value chain[k]'s revert keyword kw would roll
// back to.
func customRevertValue(decls []matchedDecl, chain []int, k int, kw string) string {
	for {
		k = revertTarget(decls, chain, k, kw)
		if k < 0 {
			return revertedAway
		}
		v := decls[chain[k]].decl.Value
		next := revertKeyword(v)
		if next == "" {
			return v
		}
		kw = next
	}
}

// takeCustomReverts splits the hidden revert entries off a cascaded map:
// m without them (a copy when there were any) and the entries by key.
func takeCustomReverts(m map[string]string) (map[string]string, map[string]string) {
	var reverts map[string]string
	for k := range m {
		if strings.HasPrefix(k, "\x00") {
			if reverts == nil {
				reverts = map[string]string{}
			}
		}
	}
	if reverts == nil {
		return m, nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if strings.HasPrefix(k, "\x00") {
			reverts[k] = v
		} else {
			out[k] = v
		}
	}
	return out, reverts
}
