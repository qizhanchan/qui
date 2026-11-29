package htmlcss

import (
	"slices"
	"strings"
)

// Custom property changes and the restyle cutoff.
//
// A custom property set high in the tree — `<html style="--header-height:
// 60px">` from a ResizeObserver, a script-added `:root { --x: … }` sheet —
// changes the property table every descendant inherits, so no descendant's
// parent style is equivalent to the one it was styled against
// (parentEquivalent) and the whole document used to run its cascade again:
// 4,000 elements for one variable two of them read.
//
// Nothing a descendant computes can change unless one of its declarations
// substitutes a changed property (var()) or declares one. So below a style
// whose only difference for its children is its custom properties, an
// element whose candidate rules and style attribute name none of the
// changed properties keeps its computed values, widgets and measurements;
// only its property table is re-based on the new parent's (rebaseVars).
// Blink recalculates such a subtree too, but through its matched
// properties cache: the cost per element is a table pointer there as well.

// varChange describes a computed style whose children see nothing new but
// custom property values: old is the style they were styled against.
type varChange struct {
	old   *ComputedStyle
	names []string
	// rules[i]: rule i of sheet substitutes or declares one of names.
	sheet *Stylesheet
	rules []bool
	// off: something outside the rules reads one of the names (a registered
	// property, @position-try, a framework rule): every element recomputes.
	off bool
}

// maxVarChangeNames bounds the properties one change tracks: a theme switch
// rewrites hundreds, and nearly every element reads one of them.
const maxVarChangeNames = 32

// diffPropNames lists the custom properties whose value differs between a
// and b; ok is false when there are more than max.
func diffPropNames(a, b *propTable, max int) (names []string, ok bool) {
	if a == b {
		return nil, true
	}
	inA := map[*propTable]bool{}
	for t := a; t != nil; t = t.parent {
		inA[t] = true
	}
	var common *propTable
	for t := b; t != nil; t = t.parent {
		if inA[t] {
			common = t
			break
		}
	}
	seen := map[string]bool{}
	for _, t := range [2]*propTable{a, b} {
		for ; t != nil && t != common; t = t.parent {
			for _, m := range [2]int{0, 1} {
				visit := func(k string) bool {
					if seen[k] {
						return true
					}
					seen[k] = true
					va, oka := a.get(k)
					vb, okb := b.get(k)
					if oka != okb || va != vb {
						names = append(names, k)
					}
					return len(names) <= max
				}
				if m == 0 {
					for k := range t.own {
						if !visit(k) {
							return nil, false
						}
					}
				} else {
					for k := range t.gone {
						if !visit(k) {
							return nil, false
						}
					}
				}
			}
		}
	}
	slices.Sort(names)
	return names, true
}

// diffOverBases is diffPropNames for a over aBase and b over bBase — each
// the base itself or one layer of own declarations on it — where the bases
// differ in baseNames only. ok is false when a table is not such a layer
// (flattened) or more than max names differ.
func diffOverBases(a, aBase, b, bBase *propTable, baseNames []string, max int) (names []string, ok bool) {
	over := func(t, base *propTable) bool { return t == base || t != nil && t.parent == base }
	if !over(a, aBase) || !over(b, bBase) {
		return nil, false
	}
	check := func(k string) bool {
		if slices.Contains(names, k) {
			return true
		}
		va, oka := a.get(k)
		vb, okb := b.get(k)
		if oka != okb || va != vb {
			names = append(names, k)
		}
		return len(names) <= max
	}
	for _, k := range baseNames {
		if !check(k) {
			return nil, false
		}
	}
	for _, tb := range [2][2]*propTable{{a, aBase}, {b, bBase}} {
		if tb[0] == tb[1] {
			continue
		}
		for k := range tb[0].own {
			if !check(k) {
				return nil, false
			}
		}
		for k := range tb[0].gone {
			if !check(k) {
				return nil, false
			}
		}
	}
	slices.Sort(names)
	return names, true
}

// varNamesIn appends the custom property names text substitutes: every
// `--name` after a `var(`.
func varNamesIn(text string, out []string) []string {
	for {
		i := strings.Index(text, "var(")
		if i < 0 {
			return out
		}
		text = text[i+4:]
		j := 0
		for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n') {
			j++
		}
		k := j
		for k < len(text) && text[k] != ',' && text[k] != ')' && text[k] != ' ' && text[k] != '\t' && text[k] != '\n' {
			k++
		}
		if k > j+2 && text[j] == '-' && text[j+1] == '-' {
			out = append(out, text[j:k])
		}
		text = text[k:]
	}
}

// varRules maps a custom property name to the rules that substitute it in
// a declaration or declare it (built on first use; the index is rebuilt
// with the rules).
func (ix *ruleIndex) varRulesOf(rules []Rule) map[string][]int32 {
	ix.varOnce.Do(func() {
		m := map[string][]int32{}
		var buf []string
		add := func(name string, i int) {
			if l := m[name]; len(l) == 0 || l[len(l)-1] != int32(i) {
				m[name] = append(l, int32(i))
			}
		}
		for i := range rules {
			for _, d := range rules[i].Declarations {
				if strings.HasPrefix(d.Property, "--") {
					add(d.Property, i)
				}
				if strings.Contains(d.Value, "var(") {
					buf = varNamesIn(d.Value, buf[:0])
					for _, n := range buf {
						add(n, i)
					}
				}
			}
		}
		ix.varRules = m
	})
	return ix.varRules
}

// declsMention reports whether a declaration list substitutes or declares
// one of names.
func declsMention(decls []Declaration, names []string) bool {
	for _, d := range decls {
		if slices.Contains(names, d.Property) {
			return true
		}
		if strings.Contains(d.Value, "var(") {
			for _, n := range names {
				if strings.Contains(d.Value, n) {
					return true
				}
			}
		}
	}
	return false
}

// newVarChange describes the change of the names between old and its
// successor for the engine's current sheet.
func (eng *StyleEngine) newVarChange(old *ComputedStyle, names []string) *varChange {
	vc := &varChange{old: old, names: names, sheet: eng.sheet}
	sheet := eng.sheet
	if sheet == nil {
		vc.off = true
		return vc
	}
	// The same names again (each restyled element below passes them on):
	// one rule table per set.
	key := strings.Join(names, "\x00")
	if prev := eng.varChangeMemo[key]; prev != nil && prev.sheet == sheet {
		vc.rules, vc.off = prev.rules, prev.off
		return vc
	}
	for _, n := range names {
		if _, reg := sheet.Properties[n]; reg {
			vc.off = true
		}
		if _, reg := eng.scriptProps[n]; reg {
			vc.off = true
		}
	}
	for _, decls := range sheet.PositionTry {
		for _, v := range decls {
			for _, n := range names {
				if strings.Contains(v, n) {
					vc.off = true
				}
			}
		}
	}
	frameworkCSS.mu.RLock()
	for i := range frameworkCSS.rules {
		if declsMention(frameworkCSS.rules[i].Declarations, names) {
			vc.off = true
			break
		}
	}
	frameworkCSS.mu.RUnlock()
	if !vc.off {
		ix := sheet.ruleIndex()
		byName := ix.varRulesOf(sheet.Rules)
		vc.rules = make([]bool, len(sheet.Rules))
		for _, n := range names {
			for _, ri := range byName[n] {
				if int(ri) < len(vc.rules) {
					vc.rules[ri] = true
				}
			}
		}
	}
	if eng.varChangeMemo == nil {
		eng.varChangeMemo = map[string]*varChange{}
	}
	eng.varChangeMemo[key] = vc
	return vc
}

// propTablesEqualMemo is propTablesEqual remembered for the pass, and
// layer by layer: a restyle compares an element's old table chain with
// its new one, built the same way over the parent's new chain, so when
// the parents' tables are equal only the keys the two top layers set can
// differ. Without it every element under a restyled root compared the
// root's whole table (YouTube: ~1,500 custom properties per element,
// a quarter of its load). Tables are never written once built.
func (eng *StyleEngine) propTablesEqualMemo(a, b *propTable) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	key := [2]*propTable{a, b}
	if eq, ok := eng.propEqMemo[key]; ok {
		return eq
	}
	var eq bool
	if a.parent != nil && b.parent != nil && eng.propTablesEqualMemo(a.parent, b.parent) {
		eq = topLayersSame(a, b)
	} else {
		eq = propTablesEqual(a, b)
	}
	if eng.propEqMemo == nil {
		eng.propEqMemo = map[[2]*propTable]bool{}
	}
	eng.propEqMemo[key] = eq
	return eq
}

// topLayersSame: a and b, whose parents' tables are equal, agree on every
// key their own layers set or remove.
func topLayersSame(a, b *propTable) bool {
	for _, t := range [2]*propTable{a, b} {
		for k := range t.own {
			if !propSame(a, b, k) {
				return false
			}
		}
		for k := range t.gone {
			if !propSame(a, b, k) {
				return false
			}
		}
	}
	return true
}

// noteVarChange records cs — e's style just computed in place of prev —
// when its children see nothing new but custom property values: what e
// inherits stands (or changed in custom properties only), and e's own
// declarations changed nothing a child reads. The walk below then re-bases
// the children that read none of the changed properties (rebaseVars).
func (eng *StyleEngine) noteVarChange(e *El, oldParent, parent, prev, cs *ComputedStyle) {
	if !eng.scoped || eng.flushIdx == nil || prev == nil || cs == nil || prev == cs || eng.containerRestyling {
		return
	}
	if prev.customProps == cs.customProps {
		return
	}
	// Below a change that is itself only custom properties, an element's
	// tables are its own few declarations over its parent's: what differs
	// is among the parent's changed names and its own. Comparing the whole
	// tables instead walked the root's 1,500 properties for every element
	// restyled under it — the 0.1 s of a `--header-height` set on <html>.
	var names []string
	known := false
	up := eng.varRebased[parent]
	if up != nil && oldParent != nil && parent != nil && oldParent != parent && oldParent == up.old {
		names, known = diffOverBases(prev.customProps, oldParent.customProps, cs.customProps, parent.customProps, up.names, maxVarChangeNames)
		if known && len(names) == 0 {
			return // the same properties
		}
	}
	if !known && eng.propTablesEqualMemo(prev.customProps, cs.customProps) {
		return
	}
	if oldParent != parent {
		if up == nil || !eng.sameInput(oldParent, up.old) {
			if !eng.parentEquivalent(oldParent, parent) {
				return
			}
		}
	}
	if !eng.childrenUnaffectedProps(prev, cs) {
		return
	}
	if !known {
		var ok bool
		names, ok = diffPropNames(prev.customProps, cs.customProps, maxVarChangeNames)
		if !ok || len(names) == 0 {
			return
		}
	}
	if eng.varRebased == nil {
		eng.varRebased = map[*ComputedStyle]*varChange{}
	}
	eng.varRebased[cs] = eng.newVarChange(prev, names)
}

// varDependent reports whether e may compute something else when the
// properties of vc change above it: a candidate rule or its style attribute
// names one, or it reads its property table outside the cascade.
func (eng *StyleEngine) varDependent(e *El, vc *varChange) bool {
	n := e.node
	if vc.off || n == nil || vc.sheet != eng.sheet || e.lastCS == nil {
		return true
	}
	if e.ev().onStyle != nil || e.media().inlineSVG != nil || e.lay().stateBase != nil || e.anim != nil ||
		e.sdom().shadowRoot != nil || e.sdom().shadowHost != nil || n.Tag == "slot" || n.Tag == "#shadow-root" {
		return true
	}
	for _, ri := range eng.sheet.candidateRules(n) {
		if ri < len(vc.rules) && vc.rules[ri] {
			return true
		}
	}
	if style, ok := n.Attr("style"); ok && strings.Contains(style, "--") {
		for _, name := range vc.names {
			if strings.Contains(style, name) {
				return true
			}
		}
	}
	return false
}

// rebaseTable is t — a table built over oldBase — over newBase instead.
func rebaseTable(t, oldBase, newBase *propTable) (*propTable, bool) {
	if t == oldBase {
		return newBase, true
	}
	if t == nil || t.parent != oldBase {
		return nil, false // flattened, or not built over the parent's
	}
	nt := &propTable{parent: newBase, own: t.own, gone: t.gone}
	if newBase != nil {
		nt.depth = newBase.depth + 1
	}
	if nt.depth > maxPropDepth {
		return nil, false
	}
	return nt, true
}

// rebaseVars returns e's style with its custom property table (and its
// state variants') re-based from the parent style it was computed against
// onto parent, or nil when e has to be recomputed. Every other computed
// value is shared with the old style.
func (eng *StyleEngine) rebaseVars(e *El, parent *ComputedStyle, vc *varChange) (rebased *ComputedStyle) {
	if eng.varDependent(e, vc) {
		return nil
	}
	// The table e's was built over: its cascade parent's, which is vc.old
	// or a style equivalent to it (sameInput) with its own table object.
	var oldBase *propTable
	if e.cascadeParent != nil {
		oldBase = e.cascadeParent.customProps
	}
	newBase := parent.customProps
	// Elements share styles (style_share.go), and what one of them is
	// re-based to depends only on the style and the two tables: the rows
	// of a table get one copy between them, not one each — a custom
	// property set on <html> copied 4,000 styles (with their variants)
	// to change a pointer in each.
	key := rebaseKey{e.lastCS, oldBase, newBase, parent.customPropsID}
	if cs, ok := eng.rebaseMemo[key]; ok {
		return cs
	}
	defer func() {
		if eng.rebaseMemo == nil {
			eng.rebaseMemo = map[rebaseKey]*ComputedStyle{}
		}
		eng.rebaseMemo[key] = rebased
	}()
	var done [8][2]*ComputedStyle
	nDone := 0
	var rebase func(cs *ComputedStyle, top bool) *ComputedStyle
	rebase = func(cs *ComputedStyle, top bool) *ComputedStyle {
		if cs == nil {
			return nil
		}
		for i := 0; i < nDone; i++ {
			if done[i][0] == cs {
				return done[i][1]
			}
		}
		nt, ok := rebaseTable(cs.customProps, oldBase, newBase)
		if !ok {
			return nil
		}
		nc := *cs
		nc.customProps = nt
		if nt == newBase {
			nc.customPropsID = parent.customPropsID
		} else {
			nc.customPropsID = new(byte)
		}
		if nDone < len(done) {
			done[nDone] = [2]*ComputedStyle{cs, &nc}
			nDone++
		}
		if top {
			for _, v := range [...]**ComputedStyle{&nc.Hover, &nc.Focus, &nc.Active, &nc.FocusVisible,
				&nc.AncestorHover, &nc.AncestorFocus, &nc.AncestorActive} {
				if *v == nil {
					continue
				}
				nv := rebase(*v, false)
				if nv == nil {
					return nil
				}
				if nv.restOf == cs {
					nv.restOf = &nc // still a copy of its (re-based) resting style
				}
				*v = nv
			}
		}
		return &nc
	}
	return rebase(e.lastCS, true)
}

// sameInput reports whether a child styled against have was styled
// against old as far as its cascade can tell: the same style, or one a
// skipped walk left behind that is equivalent to it (restyleWalk keeps a
// child's cascadeParent when its parent comes out equivalent).
func (eng *StyleEngine) sameInput(have, old *ComputedStyle) bool {
	return have == old || have != nil && old != nil && eng.parentEquivalent(have, old)
}

// rebaseKey names a re-based style: the style, the table it was built
// over and the one it is moved onto.
type rebaseKey struct {
	cs               *ComputedStyle
	oldBase, newBase *propTable
	newID            *byte // the new table's identity (customPropsID)
}
