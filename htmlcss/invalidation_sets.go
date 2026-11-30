package htmlcss

import (
	"fmt"
	"os"
	"reflect"
	"slices"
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
	// attrs: subjects keyed by an attribute they require ([data-x],
	// [href^=…]) — Blink's InvalidationSet keeps attributes alongside
	// classes, ids and tag names. Without them `body:has(.x) [attr]` named
	// every element below the anchor.
	classes, ids, tags, attrs map[string]bool
	universal                 bool // some selector's subject names none of these
	// univAnc: unkeyed subjects of selectors that need names on the
	// subject's ancestors (ancestorHashes) — `.prose-diff .removed:first-child
	// *` reaches only what is below a .prose-diff and a .removed. Only for a
	// feature that changes no name ("p:struct"): a removed class is no
	// longer on the ancestors of what its removal restyles.
	univAnc  [][]uint32
	univSeen map[string]bool
	// parent keys the children of the elements it hits: a subject with no
	// key of its own under a keyed parent (`.x > *`, Tailwind's `*:`
	// variants).
	parent *invSet
}

func newInvSet() *invSet {
	return &invSet{classes: map[string]bool{}, ids: map[string]bool{}, tags: map[string]bool{}, attrs: map[string]bool{}}
}

// ownKeyed reports a compound with a class, id, tag or attribute.
func ownKeyed(sel simpleSelector) bool {
	return len(sel.classes) > 0 || sel.id != "" || sel.tag != "" && sel.tag != "*" || len(sel.attrs) > 0
}

// compoundKeyed reports a compound keyed itself or through the tails of
// all its :is() / :where() arguments.
func compoundKeyed(sel simpleSelector) bool {
	if ownKeyed(sel) {
		return true
	}
	for _, ps := range sel.pseudos {
		if (ps.kind == pseudoIs || ps.kind == pseudoWhere) && len(ps.args) > 0 && argsKeyed(ps.args) {
			return true
		}
	}
	return false
}

// tailKeyed reports a compound list whose subject is keyed, or is a child
// of a keyed compound.
func tailKeyed(parts []compound) bool {
	if len(parts) == 0 {
		return false
	}
	last := len(parts) - 1
	return compoundKeyed(parts[last].sel) || last > 0 && parts[last].comb == combChild && compoundKeyed(parts[last-1].sel)
}

// argsKeyed reports whether every selector of an :is() list has a keyed
// tail.
func argsKeyed(args []Selector) bool {
	for _, a := range args {
		if !tailKeyed(a.parts) {
			return false
		}
	}
	return true
}

// addTail adds the subject of a compound list: by its keys, else by its
// keyed parent's, else universally.
func (s *invSet) addTail(parts []compound, parentKeys bool) {
	if len(parts) == 0 {
		s.universal = true
		return
	}
	last := len(parts) - 1
	if compoundKeyed(parts[last].sel) {
		s.add(parts[last].sel, parentKeys)
		return
	}
	if parentKeys && last > 0 && parts[last].comb == combChild && compoundKeyed(parts[last-1].sel) {
		if s.parent == nil {
			s.parent = newInvSet()
		}
		s.parent.add(parts[last-1].sel, false)
		return
	}
	s.universal = true
}

// maxUnivAnc bounds univAnc; past it the set is plainly universal.
const maxUnivAnc = 512

// addSelector adds sel's subject like addTail; ancKeys keys an unkeyed
// subject by the names sel needs on its ancestors (univAnc).
func (s *invSet) addSelector(sel Selector, parentKeys, ancKeys bool) {
	if !ancKeys || s.universal {
		s.addTail(sel.parts, parentKeys)
		return
	}
	s.addTail(sel.parts, parentKeys)
	if !s.universal {
		return
	}
	anc := sel.anc
	if anc == nil {
		anc = ancestorHashes(sel)
	}
	if len(anc) == 0 || len(s.univAnc) >= maxUnivAnc {
		return // stays universal
	}
	s.universal = false
	key := make([]byte, 0, len(anc)*4)
	for _, h := range anc {
		key = append(key, byte(h), byte(h>>8), byte(h>>16), byte(h>>24))
	}
	if s.univSeen == nil {
		s.univSeen = map[string]bool{}
	}
	if !s.univSeen[string(key)] {
		s.univSeen[string(key)] = true
		s.univAnc = append(s.univAnc, anc)
	}
}

// add adds a subject compound. parentKeys allows keying an unkeyed
// subject by its parent's compound — only for a feature that cannot
// change that parent's own match ("p:struct": a child list change).
func (s *invSet) add(sub simpleSelector, parentKeys bool) {
	if !ownKeyed(sub) {
		// A compound keyed only through :is() / :where() — nested CSS and
		// Tailwind variants (`:first-child > :is(… .in-data-stack)`) — is
		// keyed by the tail of each argument.
		for _, ps := range sub.pseudos {
			if (ps.kind == pseudoIs || ps.kind == pseudoWhere) && len(ps.args) > 0 && argsKeyed(ps.args) {
				for _, a := range ps.args {
					s.addTail(a.parts, parentKeys)
				}
				return
			}
		}
		s.universal = true
		return
	}
	for _, c := range sub.classes {
		s.classes[strings.ToLower(c)] = true
	}
	if sub.id != "" {
		s.ids[strings.ToLower(sub.id)] = true
	}
	if sub.tag != "" && sub.tag != "*" {
		s.tags[strings.ToLower(sub.tag)] = true
	}
	// One key per compound is enough (an element the compound matches has
	// all of its keys): an attribute only when nothing narrower is there.
	if len(sub.classes) == 0 && sub.id == "" && (sub.tag == "" || sub.tag == "*") {
		s.attrs[strings.ToLower(sub.attrs[0].name)] = true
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
	if s.parent != nil && n.Parent != nil && s.parent.hits(n.Parent) {
		return true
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
	if len(s.attrs) > 0 {
		for a := range n.Attrs {
			if s.attrs[strings.ToLower(a)] {
				return true
			}
		}
	}
	for _, anc := range s.univAnc {
		if n.ancestorsMayHave(anc) {
			return true
		}
	}
	return false
}

// invIndex maps a feature ("c:name", "i:name", "a:name", "p:has" — an
// element's :has() state, "p:struct" — the child list below an element,
// which positional pseudo-classes and sibling combinators read) to the set
// of
// subjects a change of it can restyle below the changed element.
type invIndex struct {
	// parentQ: what parentView leaves out, for styleEqual (parentEq)
	parentQ *styleEq
	sets    map[string]*invSet
	// structBy holds the "p:struct" subjects again, keyed by the element
	// whose position among its siblings the selector reads: the compound
	// carrying the positional pseudo-class or reached through a sibling
	// combinator ("c:name", "i:name", "t:name"), or "*" when it has no
	// name, the position is read inside a pseudo-class argument, or what
	// is read is the changed element's own emptiness. A child list change
	// concerns the children of that list: below each of them only the
	// sets of its own names restyle (structSets) — `tr:first-child td` is
	// no reason to re-match every <td> of a document when <body> gets
	// another child.
	structBy map[string]*invSet
	// sibSets is sets restricted to the selectors with a sibling
	// combinator: what a change of an element can restyle in and below
	// its siblings (rootPolicy). A custom element's upgrade under <body>
	// is no reason to re-match every `:not(:defined) x` subject of the
	// document.
	sibSets map[string]*invSet
	// emptySibling: some selector reads :empty next to a sibling
	// combinator — the emptiness of an element then reaches its
	// siblings (structBy[":empty"] holds the subjects below them).
	emptySibling bool
	// emptyBy: the names ("c:x", "t:x", "i:x"; "*" for none) of the
	// compounds that read :empty left of a subject.
	emptyBy map[string]bool
	// kidsBy: the structKeysOf keys of the subject compounds that read
	// their own element's position — `li:first-child`, `.a + .b`,
	// `.group > :last-child`. A child of a changed list re-matches only
	// when one concerns it; a document's <head> gaining a <script> used
	// to restyle its 700 other children.
	kidsBy map[string]bool
	// structStar holds the selectors structBy["*"] would otherwise get for
	// which a change of a child list P can matter only under a condition
	// on P (starRequirement); structStarSet builds the set of those that
	// hold for a given P.
	structStar []starRule
	// off disables the cutoff for sheets whose descendant styles depend on
	// ancestors in ways the sets do not describe (counters, container
	// style queries).
	off bool
	// inherits lists the properties some declaration sets to `inherit`:
	// a descendant then reads its parent's value even when not inherited.
	inherits map[string]bool
}

func newInvIndex() *invIndex {
	return &invIndex{sets: map[string]*invSet{}, sibSets: map[string]*invSet{}, structBy: map[string]*invSet{}, emptyBy: map[string]bool{}, kidsBy: map[string]bool{}, inherits: map[string]bool{}}
}

// addFeatures collects the class / id / attribute features of a compound
// and, recursively, of every selector in its pseudo-class arguments.
func addFeatures(sel simpleSelector, out map[string]bool, structKey string) {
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
		if isStructuralPseudo(ps.kind) {
			// The element's position among its siblings: what a child
			// list change of its parent can change (childrenChanged notes
			// "p:struct" and "p:kids").
			out[structKey] = true
		}
		if ps.kind == pseudoDefined {
			// The element's custom element state: an upgrade
			// (El.SetCustomElementUndefined notes "p:defined").
			out["p:defined"] = true
		}
		if ps.kind == pseudoHas {
			// The :has() state of the compound's element: what an anchor
			// mutation below it changes (markHasAnchors notes "p:has").
			out["p:has"] = true
		}
		for _, arg := range ps.args {
			for j, part := range arg.parts {
				// The argument's own last compound is this element; the ones
				// before it are its ancestors and preceding siblings, which a
				// child list higher up reaches ("p:struct").
				key := structKey
				if j < len(arg.parts)-1 || ps.kind == pseudoHas {
					key = "p:struct"
				}
				if isSiblingComb(part.comb) && ps.kind != pseudoHas {
					out[structKey] = true // :is(.a ~ .b): this element's siblings
				}
				addFeatures(part.sel, out, key)
			}
		}
	}
	for _, arg := range sel.slotArgs {
		for _, part := range arg.parts {
			addFeatures(part.sel, out, structKey)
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
	var structKeys []string
	// A "*" key with a requirement (starRequirement) for each compound
	// that made one; starAny: one made it with none.
	var starReqs []starReq
	starAny := false
	for i, part := range sel.parts {
		if i < last {
			// A sibling combinator or positional pseudo-class left of the
			// subject's own compound reaches the subject from an ancestor's
			// child list: "p:struct", a set over the subjects.
			if isSiblingComb(part.comb) {
				feats["p:struct"] = true
			}
			addFeatures(part.sel, feats, "p:struct")
			at := len(structKeys)
			structKeys = structKeysOf(sel.parts, i, structKeys)
			if slices.Contains(structKeys[at:], "*") {
				if r, ok := starRequirement(sel.parts, i); ok {
					starReqs = append(starReqs, r)
				} else {
					starAny = true
				}
			}
			if slices.Contains(structKeys[at:], ":empty") {
				// Which elements' emptiness a rule reads (emptyOf).
				k := compoundName(part.sel)
				if k == "" {
					k = "*"
				}
				ix.emptyBy[k] = true
			}
			continue
		}
		// On the subject's own compound they concern only the children of
		// the parent whose list changed: "p:kids" (childPolicy), no set.
		subject := part.sel
		subject.classes, subject.id, subject.attrs = nil, "", nil
		kid := map[string]bool{}
		addFeatures(subject, kid, "p:kids") // the subject's pseudo arguments only
		if isSiblingComb(part.comb) {
			kid["p:kids"] = true
		}
		// Which children of a changed list the rule can newly match or
		// stop matching (kidRelevant).
		for _, k := range structKeysOf(sel.parts, i, nil) {
			if k != ":empty" { // an element's own emptiness: it is dirty itself
				ix.kidsBy[k] = true
			}
		}
		for f := range kid {
			if f != "p:kids" {
				feats[f] = true
			}
		}
	}
	if debugStyle && feats["p:struct"] && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
		probe := newInvSet()
		if probe.addTail(sel.parts, true); probe.universal {
			fmt.Fprintf(os.Stderr, "style: universal p:struct subject in %s\n", debugSelector(sel))
		}
	}
	// Only a sibling combinator carries a feature of one element to the
	// subtrees of its siblings (sibSets).
	sib := sel.hasSiblingCombinator()
	for f := range feats {
		s := ix.sets[f]
		if s == nil {
			s = newInvSet()
			ix.sets[f] = s
		}
		s.addSelector(sel, f == "p:struct", f == "p:struct")
		if sib {
			if debugStyle && f == "p:defined" && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
				fmt.Fprintf(os.Stderr, "style: sibSets[%s] gets%s\n", f, debugSelector(sel))
			}
			s := ix.sibSets[f]
			if s == nil {
				s = newInvSet()
				ix.sibSets[f] = s
			}
			s.addSelector(sel, f == "p:struct", f == "p:struct")
		}
	}
	if !ix.emptySibling && sel.readsEmpty() && sel.hasSiblingCombinator() {
		ix.emptySibling = true
	}
	if feats["p:struct"] {
		if len(structKeys) == 0 {
			structKeys = append(structKeys, "*") // read somewhere this did not place
		}
		for _, k := range structKeys {
			if k == "*" && !starAny && len(starReqs) > 0 {
				// Every compound that read a position without a name to key
				// it by has a requirement on the changed list: kept apart,
				// joined to a list's sets only where one holds.
				ix.structStar = append(ix.structStar, starRule{reqs: starReqs, sel: sel})
				continue
			}
			if debugStyle && (k == "*" || k == ":empty") && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
				fmt.Fprintf(os.Stderr, "style: structBy[%s] gets%s\n", k, debugSelector(sel))
			}
			s := ix.structBy[k]
			if s == nil {
				s = newInvSet()
				ix.structBy[k] = s
			}
			s.addSelector(sel, true, true)
		}
	}
}

// structKeysOf appends the keys of compound i of a selector when it reads
// an element's position among its siblings; none when it reads none.
//
//   - Its own element's position — a positional pseudo-class on it, also
//     inside a one-compound :not() / :is() / :where(), or a sibling
//     combinator before it: the compound's first class, id or type. A
//     compound with no name that is a child of a named one
//     (`.group > :first-child a`, `.stack > * + *`) is keyed by that
//     parent, "^name": the element whose child list changes.
//   - Another element's (an ancestor in `:is(.a:first-child .b)`, a
//     descendant in :has()), or no name to go by: "*".
//   - :empty — the emptiness of the element whose list changed, which a
//     sibling combinator carries to subjects outside it: ":empty".
func structKeysOf(parts []compound, i int, out []string) []string {
	part := parts[i]
	own, other, empty := isSiblingComb(part.comb), false, false
	var visit func(sel simpleSelector)
	visit = func(sel simpleSelector) {
		for _, ps := range sel.pseudos {
			if ps.kind == pseudoEmpty {
				empty = true
				continue
			}
			if isStructuralPseudo(ps.kind) {
				own = true
				if len(ps.args) > 0 {
					other = true // :nth-child(… of S)
				}
				continue
			}
			for _, arg := range ps.args {
				if ps.kind != pseudoHas && len(arg.parts) == 1 {
					visit(arg.parts[0].sel) // this element still
					continue
				}
				probe := map[string]bool{}
				for _, ap := range arg.parts {
					addFeatures(ap.sel, probe, "p:struct")
					if isSiblingComb(ap.comb) {
						probe["p:struct"] = true
					}
				}
				if probe["p:struct"] {
					other = true
				}
			}
		}
		for _, arg := range sel.slotArgs {
			probe := map[string]bool{}
			for _, ap := range arg.parts {
				addFeatures(ap.sel, probe, "p:struct")
			}
			if probe["p:struct"] {
				other = true
			}
		}
	}
	visit(part.sel)
	if empty {
		out = append(out, ":empty")
	}
	switch {
	case other:
		out = append(out, "*")
	case own:
		if k := compoundName(part.sel); k != "" {
			out = append(out, k)
			break
		}
		// No name: the element is a child of whatever the first of its
		// sibling chain is a child of (`.stack > * + *`).
		j := i
		for j > 0 && isSiblingComb(parts[j].comb) {
			j--
		}
		k := ""
		if j > 0 && parts[j].comb == combChild {
			k = compoundName(parts[j-1].sel)
		}
		if k == "" {
			out = append(out, "*")
		} else {
			out = append(out, "^"+k)
		}
	}
	return out
}

// compoundName is the key of a compound's first class, id or type ("" for
// one that names none).
func compoundName(sel simpleSelector) string {
	switch {
	case len(sel.classes) > 0:
		return "c:" + strings.ToLower(sel.classes[0])
	case sel.id != "":
		return "i:" + strings.ToLower(sel.id)
	case sel.tag != "" && sel.tag != "*":
		return "t:" + strings.ToLower(sel.tag)
	}
	return ""
}

// structSets appends the structBy sets an element with n's names can be
// the positional element of.
func (ix *invIndex) structSets(n *Node, out []*invSet) []*invSet {
	if len(ix.structBy) == 0 || n == nil {
		return out
	}
	add := func(k string) {
		if s := ix.structBy[k]; s != nil {
			out = append(out, s)
			if debugStyle && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
				fmt.Fprintf(os.Stderr, "style: structBy[%s] for <%s.%.30s> universal=%v classes=%d tags=%d ids=%d univAnc=%d\n", k, n.Tag, n.AttrOr("class", ""), s.universal, len(s.classes), len(s.tags), len(s.ids), len(s.univAnc))
			}
		}
	}
	add("*")
	names := func(n *Node, prefix string) {
		add(prefix + "t:" + strings.ToLower(n.Tag))
		if id := n.ID(); id != "" {
			add(prefix + "i:" + strings.ToLower(id))
		}
		for _, c := range n.classFields() {
			add(prefix + "c:" + strings.ToLower(c))
		}
	}
	names(n, "")
	if n.Parent != nil {
		names(n.Parent, "^") // a nameless positional child of a named parent
	}
	return out
}

// kidRelevant reports whether a positional rule's subject can be n, a
// child of a list that changed.
func (ix *invIndex) kidRelevant(n *Node) bool {
	if n == nil || ix.kidsBy["*"] {
		return true
	}
	has := func(n *Node, prefix string) bool {
		if ix.kidsBy[prefix+"t:"+strings.ToLower(n.Tag)] {
			return true
		}
		if id := n.ID(); id != "" && ix.kidsBy[prefix+"i:"+strings.ToLower(id)] {
			return true
		}
		for _, c := range n.classFields() {
			if ix.kidsBy[prefix+"c:"+strings.ToLower(c)] {
				return true
			}
		}
		return false
	}
	return has(n, "") || n.Parent != nil && has(n.Parent, "^")
}

// emptyOf reports whether a rule reads n's emptiness next to a sibling
// combinator: n becoming empty or not then concerns its siblings.
func (ix *invIndex) emptyOf(n *Node) bool {
	if !ix.emptySibling || n == nil {
		return false
	}
	if ix.emptyBy["*"] || ix.emptyBy["t:"+strings.ToLower(n.Tag)] {
		return true
	}
	if id := n.ID(); id != "" && ix.emptyBy["i:"+strings.ToLower(id)] {
		return true
	}
	for _, c := range n.classFields() {
		if ix.emptyBy["c:"+strings.ToLower(c)] {
			return true
		}
	}
	return false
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
	// The UA sheet inherits too (`td { vertical-align: inherit }`): a
	// non-inherited property a child reads from its parent all the same.
	base, web := uaStylesheets()
	for _, ua := range [...]*Stylesheet{base, web} {
		for i := range ua.Rules {
			for _, d := range ua.Rules[i].Declarations {
				if strings.EqualFold(strings.TrimSpace(d.Value), "inherit") {
					ix.inherits[strings.ToLower(d.Property)] = true
				}
			}
		}
	}
	frameworkCSS.mu.RLock()
	ix.addRules(frameworkCSS.rules)
	frameworkCSS.mu.RUnlock()
	eng.invIdx, eng.invIdxSheet, eng.invIdxKey = ix, eng.sheet, key
	if debugStyle && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
		// The positional sets by key: a universal or very large one is what
		// makes a child list change restyle a subtree.
		for k, st := range ix.structBy {
			if st.universal || len(st.classes)+len(st.tags)+len(st.ids) > 40 || k == "*" || strings.HasPrefix(k, "t:") {
				fmt.Fprintf(os.Stderr, "style: structBy[%s] universal=%v classes=%d tags=%d ids=%d attrs=%d univAnc=%d\n", k, st.universal, len(st.classes), len(st.tags), len(st.ids), len(st.attrs), len(st.univAnc))
			}
		}
	}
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
	case attrReachesDescendants[name] || formStateAttr(name):
		return nil, false
	}
	// Any other attribute reaches descendants only through selectors
	// naming it ([inert] *, [open] > x): Blink's attribute invalidation
	// sets. `inert` toggled on a page's main column by a menu or dialog
	// must not re-match the whole page.
	return []string{"a:" + name}, true
}

// attrReachesDescendants are attributes whose change can restyle
// descendants beyond selectors naming them: through inheritance or
// :dir() / :lang() (dir, lang), through pseudo-classes of the element
// (:checked ~ x, :disabled *, :open …), or through presentational hints
// a table hands to its cells.
var attrReachesDescendants = map[string]bool{
	"style": true, "dir": true, "lang": true, "xml:lang": true,
	"type": true, "checked": true, "selected": true, "disabled": true, "required": true, "readonly": true,
	"contenteditable": true, "placeholder": true, "value": true, "open": true, "href": true,
	"min": true, "max": true, "step": true, "multiple": true, "size": true, "form": true,
	"border": true, "cellpadding": true, "cellspacing": true, "rules": true, "frame": true,
	"hidden": true, "popover": true, "slot": true, "part": true, "exportparts": true,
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
	// kidsOf: the children of these re-match where a positional rule can
	// concern them (their child list changed; idx.kidRelevant).
	kidsOf []*Node
	idx    *invIndex
}

func (p *invPolicy) hits(n *Node) bool {
	for _, k := range p.kidsOf {
		if n != nil && n.Parent == k {
			if p.idx == nil || p.idx.kidRelevant(n) {
				return true
			}
			break
		}
	}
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
	next := eng.childPolicyOwn(e, pol, root)
	// e is a child of a list that changed: its position among its
	// siblings may have, and with it what positional rules select below
	// it — the sets keyed by its names.
	if next != nil && pol != nil && eng.flushIdx != nil && e.node != nil && len(pol.kidsOf) > 0 &&
		slices.Contains(pol.kidsOf, e.node.Parent) {
		sets := eng.flushIdx.structSets(e.node, nil)
		if star := eng.structStarFor(e.node.Parent); star != nil {
			sets = append(sets, star)
		}
		if len(sets) > 0 {
			with := &invPolicy{kidsOf: next.kidsOf, idx: next.idx}
			with.sets = append(append(with.sets, next.sets...), sets...)
			next = with
		}
	}
	return next
}

func (eng *StyleEngine) childPolicyOwn(e *El, pol *invPolicy, root bool) *invPolicy {
	ch, dirty := eng.flushChanges[e]
	if !dirty {
		if root {
			return eng.rootPolicy(e)
		}
		return pol
	}
	if ch == nil || ch.unknown || eng.flushIdx == nil {
		return nil
	}
	if pol == nil && !root {
		return nil
	}
	next := &invPolicy{idx: eng.flushIdx}
	if pol != nil {
		next.sets = append(next.sets, pol.sets...)
		next.kidsOf = append(next.kidsOf, pol.kidsOf...)
	}
	for _, f := range ch.feats {
		if f == "p:struct" {
			// The children restyle (kidsOf); below each, what its own
			// position can select (childPolicy, structSets).
			if e.node != nil {
				next.kidsOf = append(next.kidsOf, e.node)
			}
			continue
		}
		if f == "p:empty" {
			// Below e what reads its emptiness (`.x:not(:empty) .y`); its
			// siblings: rootPolicy.
			if s := eng.flushIdx.structBy[":empty"]; s != nil {
				next.sets = append(next.sets, s)
			}
			continue
		}
		if s := eng.flushIdx.sets[f]; s != nil {
			next.sets = append(next.sets, s)
			if debugStyle && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
				fmt.Fprintf(os.Stderr, "style: set %s at <%s> universal=%v classes=%d tags=%d ids=%d\n", f, e.tag, s.universal, len(s.classes), len(s.tags), len(s.ids))
			}
		}
	}
	return next
}

// rootPolicy is the policy below a scope root that is not itself dirty —
// the parent a dirty child's scope widened to, for sibling combinators
// (dirtyLocalParent): the sets of its dirty children's changes, which name
// the siblings those changes reach; the dirty children are restyled
// anyway. Any child changed in an unknown way re-matches everything.
func (eng *StyleEngine) rootPolicy(e *El) *invPolicy {
	if eng.flushIdx == nil {
		return nil
	}
	next := &invPolicy{idx: eng.flushIdx}
	for _, k := range e.elementKids {
		ke, ok := k.(*El)
		if !ok {
			continue
		}
		ch, dirty := eng.flushChanges[ke]
		if !dirty {
			continue
		}
		if ch == nil || ch.unknown {
			return nil
		}
		for _, f := range ch.feats {
			switch f {
			case "p:struct":
				// Its children, and what is below them: childPolicy.
				if ke.node != nil {
					next.kidsOf = append(next.kidsOf, ke.node)
				}
				continue
			case "p:empty":
				// Its emptiness: its siblings, and below them the subjects
				// of the rules that read it.
				if e.node != nil {
					next.kidsOf = append(next.kidsOf, e.node)
				}
				if s := eng.flushIdx.structBy[":empty"]; s != nil {
					next.sets = append(next.sets, s)
				}
				continue
			}
			if s := eng.flushIdx.sibSets[f]; s != nil {
				next.sets = append(next.sets, s)
				if debugStyle && os.Getenv("QUI_DEBUG_STYLE_SETS") != "" {
					fmt.Fprintf(os.Stderr, "style: sibling set %s of <%s> universal=%v classes=%d tags=%d ids=%d univAnc=%d\n", f, ke.tag, s.universal, len(s.classes), len(s.tags), len(s.ids), len(s.univAnc))
				}
			}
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

// parentEq is parentView as a styleEqual rule: two styles equal under it
// have equal parentViews, without building them.
func (ix *invIndex) parentEq() *styleEq {
	if ix.parentQ != nil {
		return ix.parentQ
	}
	var drop []string // paint-only families no `inherit` reads
	q := newStyleEq(false, nil, inheritViewSkips...)
	q.skipFields("FocusOptIn")
	for family, fields := range paintOnlyFields {
		if ix.inheritsFamily(family) {
			continue
		}
		drop = append(drop, family)
		q.skipFields(fields...)
	}
	q.rawKey = func(k string) bool {
		if boxSizeProp[k] {
			return true
		}
		for _, f := range drop {
			if k == f || strings.HasPrefix(k, f+"-") {
				return true
			}
		}
		return false
	}
	ix.parentQ = q
	return q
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
	if eng.parentEq == nil {
		eng.parentEq = map[[2]*ComputedStyle]bool{}
	}
	// Reentry (styles are shared between elements through the cascade
	// memo, so the input chain below can loop back) answers "no".
	eng.parentEq[k] = false
	eq := styleEqual(a, b, eng.flushIdx.parentEq())
	if !eq {
		if in, ok := eng.styleInputs[b]; ok && in[0] != nil && (in[0] == in[1] || eng.parentEquivalent(in[0], in[1])) {
			eq = eng.childrenUnaffected(a, b)
		}
	}
	eng.parentEq[k] = eq
	return eq
}

// debugSelector is a rough rendering of sel for debug logs.
func debugSelector(sel Selector) string {
	var b strings.Builder
	for _, p := range sel.parts {
		fmt.Fprintf(&b, " c%d %s", p.comb, p.sel.tag)
		for _, c := range p.sel.classes {
			b.WriteString("." + c)
		}
		for _, ps := range p.sel.pseudos {
			fmt.Fprintf(&b, ":k%d", ps.kind)
			if len(ps.args) > 0 {
				b.WriteString("(")
				for _, a := range ps.args {
					b.WriteString(debugSelector(a) + ",")
				}
				b.WriteString(")")
			}
		}
	}
	return b.String()
}

// starReq is a necessary condition for a positional rule keyed "*" to
// change its match when the child list of an element P changes:
//
//   - anchor: the position is read inside a descendant-relative :has()
//     argument (`.group:has(div:first-child) a`). The element whose
//     position changed is a child of P and a descendant of the :has()
//     anchor, so the anchor — the compound named name — is P or one of
//     P's ancestors.
//   - sibling: the position is reached through a sibling chain with a
//     compound named name (`.trigger:checked ~ * .details`): that
//     compound's element is in the list, a child of P — now, or before
//     the change (a removed child: the engine's record of the list's
//     changed children, StyleEngine.listChanged).
type starReq struct {
	anchor bool
	name   string // compoundName form: "c:x", "i:x", "t:x"
}

type starRule struct {
	reqs []starReq // any one holding brings the rule in
	sel  Selector
}

// starRequirement is the requirement of compound i of parts, which
// structKeysOf keyed "*", or false when there is none to go by (a
// sibling-relative :has(), :nth-child(… of S), a logical pseudo-class
// over several compounds, a nameless anchor, a nameless compound reading
// its own position).
func starRequirement(parts []compound, i int) (starReq, bool) {
	part := parts[i]
	hasArg, otherArg, own := false, false, isSiblingComb(part.comb)
	var visit func(sel simpleSelector)
	visit = func(sel simpleSelector) {
		for _, ps := range sel.pseudos {
			if isStructuralPseudo(ps.kind) {
				own = true
				if len(ps.args) > 0 {
					otherArg = true
				}
				continue
			}
			for _, arg := range ps.args {
				if ps.kind != pseudoHas && len(arg.parts) == 1 {
					visit(arg.parts[0].sel)
					continue
				}
				probe := map[string]bool{}
				for _, ap := range arg.parts {
					addFeatures(ap.sel, probe, "p:struct")
					if isSiblingComb(ap.comb) {
						probe["p:struct"] = true
					}
				}
				if !probe["p:struct"] {
					continue
				}
				if ps.kind == pseudoHas && len(arg.parts) > 0 && !isSiblingComb(arg.parts[0].comb) {
					hasArg = true
				} else {
					otherArg = true
				}
			}
		}
		if len(sel.slotArgs) > 0 {
			otherArg = true
		}
	}
	visit(part.sel)
	if otherArg {
		return starReq{}, false
	}
	if hasArg {
		if own {
			return starReq{}, false // its own position too: it is a child of P
		}
		name := compoundName(part.sel)
		return starReq{anchor: true, name: name}, name != ""
	}
	// A nameless compound reading its own position (structKeysOf's "own"
	// case): every compound of its sibling chain before it is a sibling,
	// a child of P — the first one with a name is required.
	j := i
	for j > 0 && isSiblingComb(parts[j].comb) {
		j--
	}
	for k := j; k < i; k++ {
		if name := compoundName(parts[k].sel); name != "" {
			return starReq{name: name}, true
		}
	}
	return starReq{}, false
}

// nodeHasName reports whether n has the compoundName-form name.
func nodeHasName(n *Node, name string) bool {
	if n == nil || len(name) < 3 {
		return false
	}
	v := name[2:]
	switch name[0] {
	case 'c':
		for _, c := range n.classFields() {
			if strings.EqualFold(c, v) {
				return true
			}
		}
	case 'i':
		return strings.EqualFold(n.ID(), v)
	case 't':
		return strings.EqualFold(n.Tag, v)
	}
	return false
}

// structStarSet is the set of the structStar rules a change of p's child
// list can concern (nil when none). The caller memoizes it per list.
func (ix *invIndex) structStarSet(p *Node, changed []*Node) *invSet {
	if len(ix.structStar) == 0 || p == nil {
		return nil
	}
	var set *invSet
	for _, r := range ix.structStar {
		if !r.holds(p, changed) {
			continue
		}
		if set == nil {
			set = newInvSet()
		}
		set.addSelector(r.sel, true, true)
	}
	return set
}

func (r starRule) holds(p *Node, changed []*Node) bool {
	for _, q := range r.reqs {
		if q.anchor {
			for a := p; a != nil; a = a.Parent {
				if nodeHasName(a, q.name) {
					return true
				}
			}
			continue
		}
		for _, k := range p.Children {
			if nodeHasName(k, q.name) {
				return true
			}
		}
		for _, k := range changed {
			if nodeHasName(k, q.name) {
				return true
			}
		}
	}
	return false
}

// structStarFor is flushIdx.structStarSet(p), once per list per flush.
func (eng *StyleEngine) structStarFor(p *Node) *invSet {
	if len(eng.flushIdx.structStar) == 0 || p == nil {
		return nil
	}
	if set, ok := eng.starMemo[p]; ok {
		return set
	}
	if eng.starMemo == nil {
		eng.starMemo = map[*Node]*invSet{}
	}
	set := eng.flushIdx.structStarSet(p, eng.listChanged[p])
	eng.starMemo[p] = set
	return set
}
