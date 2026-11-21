package htmlcss

import (
	"reflect"
	"strings"
)

// Descendant invalidation sets and the restyle cutoff (RFC 0006 P5 item 2,
// gap 02-4). Blink's model: a mutation of an element's class, id or an
// attribute only changes how its DESCENDANTS match through selectors whose
// non-subject compounds mention that feature, and only for descendants
// whose own (subject) features those selectors name; everything else below
// keeps its matched rules, and is recomputed only when what it inherits
// changed.
//
// The engine keeps its scoped restyle walk, with one addition: below an
// element whose change is known (changeInfo) the walk carries a selective
// policy — the invalidation sets of the changed features — and reuses the
// last computed style of every element the sets do not name, as long as
// its parent's style is equivalent for inheritance (parentEquivalent).

// invSet is the subject side of one descendant invalidation set: the
// elements a feature change above them can restyle.
type invSet struct {
	classes, ids, tags map[string]bool
	universal          bool // some selector's subject names none of these
}

func (s *invSet) add(sub simpleSelector) {
	any := false
	for _, c := range sub.classes {
		s.classes[strings.ToLower(c)] = true
		any = true
	}
	if sub.id != "" {
		s.ids[strings.ToLower(sub.id)] = true
		any = true
	}
	if sub.tag != "" && sub.tag != "*" {
		s.tags[strings.ToLower(sub.tag)] = true
		any = true
	}
	if !any {
		s.universal = true
	}
}

// hits reports whether n is an element s can restyle.
func (s *invSet) hits(n *Node) bool {
	if s.universal {
		return true
	}
	if n == nil || n.Type != ElementNode {
		return false
	}
	if s.tags[strings.ToLower(n.Tag)] {
		return true
	}
	if id, ok := n.Attr("id"); ok && s.ids[strings.ToLower(id)] {
		return true
	}
	for _, c := range n.Classes() {
		if s.classes[strings.ToLower(c)] {
			return true
		}
	}
	return false
}

// invIndex maps a feature ("c:name", "i:name", "a:name") to the set of
// subjects a change of it can restyle below the changed element.
type invIndex struct {
	sets map[string]*invSet
	// off disables the cutoff for sheets whose descendant styles depend on
	// ancestors in ways the sets do not describe (counters, container
	// style queries).
	off bool
	// inherits lists the properties some declaration sets to `inherit`:
	// a descendant then reads its parent's value even when not inherited.
	inherits map[string]bool
}

func newInvIndex() *invIndex {
	return &invIndex{sets: map[string]*invSet{}, inherits: map[string]bool{}}
}

// addFeatures collects the class / id / attribute features of a compound
// and, recursively, of every selector in its pseudo-class arguments.
func addFeatures(sel simpleSelector, out map[string]bool) {
	for _, c := range sel.classes {
		out["c:"+strings.ToLower(c)] = true
	}
	if sel.id != "" {
		out["i:"+strings.ToLower(sel.id)] = true
	}
	for _, a := range sel.attrs {
		out["a:"+strings.ToLower(a.name)] = true
	}
	for _, ps := range sel.pseudos {
		for _, arg := range ps.args {
			for _, part := range arg.parts {
				addFeatures(part.sel, out)
			}
		}
	}
	for _, arg := range sel.slotArgs {
		for _, part := range arg.parts {
			addFeatures(part.sel, out)
		}
	}
}

func (ix *invIndex) addRules(rules []Rule) {
	for i := range rules {
		r := &rules[i]
		for _, c := range r.Containers {
			if strings.Contains(strings.ToLower(c), "style(") {
				ix.off = true
			}
		}
		for _, d := range r.Declarations {
			if strings.EqualFold(strings.TrimSpace(d.Value), "inherit") {
				ix.inherits[strings.ToLower(d.Property)] = true
			}
		}
		for _, sel := range r.Selectors {
			ix.addSelector(sel)
		}
	}
}

// addSelector records, for every feature that can affect the selector's
// subject from an ancestor — any feature of a non-subject compound, and
// the features inside the subject's pseudo-class arguments (`:is(.dark *)`)
// — the subject's own features.
func (ix *invIndex) addSelector(sel Selector) {
	if len(sel.parts) == 0 {
		return
	}
	feats := map[string]bool{}
	last := len(sel.parts) - 1
	for i, part := range sel.parts {
		if i < last {
			addFeatures(part.sel, feats)
			continue
		}
		subject := part.sel
		subject.classes, subject.id, subject.attrs = nil, "", nil
		addFeatures(subject, feats) // the subject's pseudo arguments only
	}
	for f := range feats {
		s := ix.sets[f]
		if s == nil {
			s = &invSet{classes: map[string]bool{}, ids: map[string]bool{}, tags: map[string]bool{}}
			ix.sets[f] = s
		}
		s.add(sel.parts[last].sel)
	}
}

// invIndex returns the engine's index over author and framework rules,
// rebuilt when either changed.
func (eng *StyleEngine) invIndex() *invIndex {
	if eng.sheet == nil {
		return nil
	}
	frameworkCSS.mu.RLock()
	fw := len(frameworkCSS.rules)
	frameworkCSS.mu.RUnlock()
	key := [3]int{len(eng.sheet.Rules), fw, 0}
	if eng.invIdx != nil && eng.invIdxSheet == eng.sheet && eng.invIdxKey == key {
		return eng.invIdx
	}
	ix := newInvIndex()
	ix.addRules(eng.sheet.Rules)
	frameworkCSS.mu.RLock()
	ix.addRules(frameworkCSS.rules)
	frameworkCSS.mu.RUnlock()
	if sheetUsesCounters(eng.sheet) {
		ix.off = true
	}
	eng.invIdx, eng.invIdxSheet, eng.invIdxKey = ix, eng.sheet, key
	return ix
}

// elChange is what is known about why an element was marked dirty in the
// current burst: the selector features a mutation changed, or unknown.
type elChange struct {
	feats   []string
	unknown bool
}

// changeFeatures lists the selector features an attribute mutation
// changes, or ok=false for an attribute whose effect on descendants the
// invalidation sets do not cover (dir, lang, form state, open, slot …).
func changeFeatures(name, prev, now string) (feats []string, ok bool) {
	switch {
	case name == "class":
		old := map[string]bool{}
		for _, c := range strings.Fields(prev) {
			old[strings.ToLower(c)] = true
		}
		cur := map[string]bool{}
		for _, c := range strings.Fields(now) {
			cur[strings.ToLower(c)] = true
		}
		for c := range old {
			if !cur[c] {
				feats = append(feats, "c:"+c)
			}
		}
		for c := range cur {
			if !old[c] {
				feats = append(feats, "c:"+c)
			}
		}
		return feats, true
	case name == "id":
		return []string{"i:" + strings.ToLower(prev), "i:" + strings.ToLower(now), "a:id"}, true
	case strings.HasPrefix(name, "data-"), strings.HasPrefix(name, "aria-"), name == "role", name == "title":
		return []string{"a:" + name}, true
	}
	return nil, false
}

// noteChange records a known mutation of e for this burst (see
// markAttributeDirty); markDirtyKind marks every other dirtying unknown.
func (eng *StyleEngine) noteChange(e *El, feats []string) {
	if eng.changes == nil {
		eng.changes = map[*El]*elChange{}
	}
	c := eng.changes[e]
	if c == nil {
		c = &elChange{}
		eng.changes[e] = c
	}
	c.feats = append(c.feats, feats...)
}

func (eng *StyleEngine) noteUnknownChange(e *El) {
	if eng.changes == nil {
		eng.changes = map[*El]*elChange{}
	}
	c := eng.changes[e]
	if c == nil {
		c = &elChange{}
		eng.changes[e] = c
	}
	c.unknown = true
}

// invPolicy is the restyle policy below a known change: only elements one
// of sets hits are re-matched. A nil *invPolicy re-matches everything.
type invPolicy struct {
	sets []*invSet
}

func (p *invPolicy) hits(n *Node) bool {
	for _, s := range p.sets {
		if s.hits(n) {
			return true
		}
	}
	return false
}

// childPolicy is the policy for e's children given e's own. The scope root
// re-matches its subtree unless it is a known change; a known change below
// adds its sets; an unknown dirty element re-matches everything below it.
func (eng *StyleEngine) childPolicy(e *El, pol *invPolicy, root bool) *invPolicy {
	ch, dirty := eng.flushChanges[e]
	if !dirty {
		if root {
			return nil
		}
		return pol
	}
	if ch == nil || ch.unknown || eng.flushIdx == nil {
		return nil
	}
	if pol == nil && !root {
		return nil
	}
	next := &invPolicy{}
	if pol != nil {
		next.sets = append(next.sets, pol.sets...)
	}
	for _, f := range ch.feats {
		if s := eng.flushIdx.sets[f]; s != nil {
			next.sets = append(next.sets, s)
		}
	}
	return next
}

// paintOnlyFields are ComputedStyle fields no descendant's cascade reads
// from its parent, keyed by the property family whose `inherit` would
// read them after all.
var paintOnlyFields = map[string][]string{
	"background":      {"Background", "HasBackground", "Gradient", "BackgroundImageURL"},
	"border":          {"BorderColor", "BorderWidth", "BorderStyle", "HasBorder", "HasSideBorders", "SideWidths", "SideColors", "Radius", "Corners"},
	"outline":         {"OutlineWidth", "OutlineColor", "HasOutline", "OutlineNone"},
	"box-shadow":      {"Shadow", "HasShadow", "ExtraShadows"},
	"opacity":         {"Opacity", "HasOpacity"},
	"transform":       {"Transform"},
	"filter":          {"Filter"},
	"backdrop-filter": {"BackdropFilter"},
	"clip-path":       {"ClipPath"},
	"mask":            {"Mask"},
	"padding":         {"Padding", "PaddingPct"},
	"margin":          {"Margin", "MarginPct", "MarginLeftAuto", "MarginRightAuto", "MarginTopAuto", "MarginBottomAuto"},
}

// parentView is cs as its children's cascade sees it: inheritView without
// the state variants (children inherit from the resting style) and without
// the paint-only properties no `inherit` in the sheet reads.
func (ix *invIndex) parentView(cs *ComputedStyle) *ComputedStyle {
	v := inheritView(cs)
	v.Hover, v.Focus, v.Active, v.FocusVisible = nil, nil, nil, nil
	v.AncestorHover, v.AncestorFocus, v.AncestorActive = nil, nil, nil
	v.FocusOptIn = false
	rv := reflect.ValueOf(v).Elem()
	for family, fields := range paintOnlyFields {
		if ix.inheritsFamily(family) {
			continue
		}
		for _, f := range fields {
			if fv := rv.FieldByName(f); fv.IsValid() && fv.CanSet() {
				fv.Set(reflect.Zero(fv.Type()))
			}
		}
		for k := range v.raw {
			if k == family || strings.HasPrefix(k, family+"-") {
				delete(v.raw, k)
			}
		}
	}
	return v
}

func (ix *invIndex) inheritsFamily(family string) bool {
	for p := range ix.inherits {
		if p == "all" || p == family || strings.HasPrefix(p, family+"-") || strings.HasPrefix(family, p+"-") {
			return true
		}
	}
	return false
}

// parentEquivalent reports whether a child styled against parent a styles
// the same against b.
func (eng *StyleEngine) parentEquivalent(a, b *ComputedStyle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || eng.flushIdx == nil {
		return false
	}
	k := [2]*ComputedStyle{a, b}
	if eq, ok := eng.parentEq[k]; ok {
		return eq
	}
	eq := reflect.DeepEqual(eng.flushIdx.parentView(a), eng.flushIdx.parentView(b))
	if eng.parentEq == nil {
		eng.parentEq = map[[2]*ComputedStyle]bool{}
	}
	eng.parentEq[k] = eq
	return eq
}
