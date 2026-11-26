package htmlcss

import (
	"fmt"
	"log"
	"reflect"
	"strings"

	"github.com/qizhanchan/qui"
)

// Rule-set invalidation (Blink StyleEngine::InvalidateForRuleSetChanges):
// when the document's CSS changes by whole rules — a CSS-in-JS library
// inserting a <style> as components mount — only the elements the added or
// removed rules can match are restyled, found by the same subject keys the
// rule index buckets by (class, id, tag, attribute). Anything that can
// reach elements without such a key (a keyless or :root subject, :has(),
// @property, cascade layers, @starting-style, the first or
// last display:contents rule)
// restyles the whole document, as Blink's kFullRecalcRules does.
//
// @keyframes changes follow ScopedStyleResolver::KeyframesRulesAdded: only
// the elements whose animation-name refers to a rule that actually changed
// are touched — running animations take the new keyframes, and the element
// is restyled so one waiting for its keyframes starts. antd's cssinjs adds
// and removes styles holding @keyframes as spinners and motion components
// mount and unmount; each one used to restyle all ~11,000 elements.
//
// modelscope.cn: antd's cssinjs inserts a style per component batch; every
// insertion restyled all ~11,000 elements (≈170 ms each, 47 in one task).

// ruleSetKeys are the subject keys of a set of changed rules.
type ruleSetKeys struct {
	class, id, tag, attr map[string]bool
	keyframes            map[string]bool // @keyframes names added or removed
}

func (k *ruleSetKeys) empty() bool {
	return len(k.class)+len(k.id)+len(k.tag)+len(k.attr)+len(k.keyframes) == 0
}

// animatesWith reports whether e's animation-name list refers to one of
// the changed @keyframes.
func (k *ruleSetKeys) animatesWith(e *El) bool {
	if len(k.keyframes) == 0 || e.lastCS == nil || (e.lastCS.raw["animation"] == "" && e.lastCS.raw["animation-name"] == "") {
		return false
	}
	for _, a := range e.lastCS.animations() {
		if k.keyframes[a.name] {
			return true
		}
	}
	return false
}

// matches reports whether e carries one of the keys.
func (k *ruleSetKeys) matches(e *El) bool {
	if k.tag[strings.ToLower(e.tag)] {
		return true
	}
	if len(k.id) > 0 {
		if id, ok := e.Attr("id"); ok && k.id[id] {
			return true
		}
	}
	if len(k.class) > 0 {
		if cls, ok := e.Attr("class"); ok {
			for _, c := range strings.Fields(cls) {
				if k.class[c] {
					return true
				}
			}
		}
	}
	for a := range k.attr {
		if _, ok := e.Attr(a); ok {
			return true
		}
	}
	return false
}

// add collects sheet's subject keys; it names the reason when some rule
// cannot be keyed.
func (k *ruleSetKeys) add(sheet *Stylesheet) string {
	for name := range sheet.Keyframes {
		if k.keyframes == nil {
			k.keyframes = map[string]bool{}
		}
		k.keyframes[name] = true
	}
	// @font-face rules feed no computed value: the embedder registers web
	// fonts (q-browser at document load), and a face arriving later is the
	// font registry's change, not the stylesheet's. (Blink's equivalent,
	// FontSelector::FontFaceInvalidated, relayouts text in that family when
	// the face loads.) So they add no keys.
	switch {
	case len(sheet.Properties) > 0:
		return "@property"
	case sheet.HasHas:
		return ":has()"
	case sheet.HasStarting:
		return "@starting-style"
	}
	for _, r := range sheet.Rules {
		if r.Layer != 0 || r.Starting {
			return "cascade layer / @starting-style rule"
		}
		for _, sel := range r.Selectors {
			if len(sel.parts) == 0 {
				return "empty selector"
			}
			sub := sel.parts[len(sel.parts)-1].sel
			if len(sub.slotArgs) > 0 || sub.partName != "" {
				return "::slotted / ::part"
			}
			keys, ok := subjectBuckets(sub, nil)
			if !ok {
				return fmt.Sprintf("unkeyed subject %+v", sub)
			}
			for _, b := range keys {
				var m *map[string]bool
				switch b.kind {
				case bucketClass:
					m = &k.class
				case bucketID:
					m = &k.id
				case bucketTag:
					m = &k.tag
				case bucketAttr:
					m = &k.attr
				default: // :root: the whole document inherits from it
					return ":root subject"
				}
				if *m == nil {
					*m = map[string]bool{}
				}
				(*m)[b.key] = true
			}
		}
	}
	return ""
}

// changedCSSRegions returns the source of the rules that differ between
// old and next: the text between their common prefix and suffix, widened
// to whole top-level rules.
func changedCSSRegions(old, next string) (removed, added string) {
	p := 0
	for p < len(old) && p < len(next) && old[p] == next[p] {
		p++
	}
	s := 0
	for s < len(old)-p && s < len(next)-p && old[len(old)-1-s] == next[len(next)-1-s] {
		s++
	}
	// Back to the end of the last top-level rule before the change, and on
	// to the end of the rule the change ends in.
	start := ruleBoundaryBefore(next, p)
	oldEnd := ruleBoundaryAfter(old, start, trimSpaceBack(old, start, len(old)-s))
	nextEnd := ruleBoundaryAfter(next, start, trimSpaceBack(next, start, len(next)-s))
	// Both sides keep the same shared tail.
	rem := min(len(old)-oldEnd, len(next)-nextEnd)
	return old[start : len(old)-rem], next[start : len(next)-rem]
}

// trimSpaceBack moves end back over whitespace, not past start.
func trimSpaceBack(src string, start, end int) int {
	for end > start {
		switch src[end-1] {
		case ' ', '\t', '\n', '\r', '\f':
			end--
			continue
		}
		break
	}
	return end
}

// ruleBoundaryBefore is the offset just after the last top-level '}' (or
// ';' ending a top-level at-rule) at or before p.
func ruleBoundaryBefore(src string, p int) int {
	depth, last := 0, 0
	for i := 0; i < p && i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				last = i + 1
			}
		case ';':
			if depth == 0 {
				last = i + 1
			}
		}
	}
	return last
}

// ruleBoundaryAfter is the first top-level rule end at or after end,
// scanning from start (a top-level position).
func ruleBoundaryAfter(src string, start, end int) int {
	if end <= start {
		return start
	}
	depth := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
			if depth == 0 && i+1 >= end {
				return i + 1
			}
		case ';':
			if depth == 0 && i+1 >= end {
				return i + 1
			}
		}
	}
	return len(src)
}

// invalidateForRuleSetChange marks for restyle what the change from the
// sheet parsed from old to next (already parsed) can affect, and reports
// false when that is the whole document.
func (eng *StyleEngine) invalidateForRuleSetChange(old, next string, oldSheet, nextSheet *Stylesheet) bool {
	ok, why := eng.ruleSetChange(old, next, oldSheet, nextSheet)
	if !ok && debugStyle {
		log.Printf("style: ruleset change → full restyle (%s)", why)
	}
	return ok
}

func (eng *StyleEngine) ruleSetChange(old, next string, oldSheet, nextSheet *Stylesheet) (bool, string) {
	if oldSheet == nil || eng.root == nil || len(eng.shadowRoots) > 0 {
		return false, "no old sheet / root / shadow roots"
	}
	if oldSheet.HasHas != nextSheet.HasHas || oldSheet.HasSiblingCombinator != nextSheet.HasSiblingCombinator ||
		oldSheet.HasStructural != nextSheet.HasStructural || oldSheet.HasFormState != nextSheet.HasFormState ||
		// flatKids looks through display:contents children only while the
		// sheet has such rules; with the flag unchanged, a keyed element
		// turning contents (or back) rebuilds its parent like a class change.
		oldSheet.HasDisplayContents != nextSheet.HasDisplayContents {
		return false, "dependency flags changed"
	}
	removedSrc, addedSrc := changedCSSRegions(old, next)
	vp := eng.viewport()
	removed, added := parseCSSIn(removedSrc, vp), parseCSSIn(addedSrc, vp)
	// The regions must account for the whole difference.
	if len(nextSheet.Rules) != len(oldSheet.Rules)-len(removed.Rules)+len(added.Rules) {
		return false, "regions do not account for the difference"
	}
	return eng.ruleSetApply(oldSheet, nextSheet, removed, added)
}

// ruleSetApply marks for restyle what replacing the rules of removed with
// those of added (oldSheet → nextSheet) can affect, and reports false (with
// the reason) when that is the whole document.
func (eng *StyleEngine) ruleSetApply(oldSheet, nextSheet, removed, added *Stylesheet) (bool, string) {
	if oldSheet == nil || eng.root == nil || len(eng.shadowRoots) > 0 {
		return false, "no old sheet / root / shadow roots"
	}
	if oldSheet.HasHas != nextSheet.HasHas || oldSheet.HasSiblingCombinator != nextSheet.HasSiblingCombinator ||
		oldSheet.HasStructural != nextSheet.HasStructural || oldSheet.HasFormState != nextSheet.HasFormState ||
		oldSheet.HasDisplayContents != nextSheet.HasDisplayContents {
		return false, "dependency flags changed"
	}
	if !reflect.DeepEqual(oldSheet.PositionTry, nextSheet.PositionTry) {
		// Anchored boxes read them at layout: re-place every one.
		return false, "@position-try rules changed"
	}
	var keys ruleSetKeys
	if why := keys.add(removed); why != "" {
		return false, "removed: " + why
	}
	if why := keys.add(added); why != "" {
		return false, "added: " + why
	}
	// A @keyframes rule re-inserted unchanged (or shadowed by a later rule
	// of the same name) changes nothing.
	for name := range keys.keyframes {
		if reflect.DeepEqual(oldSheet.Keyframes[name], nextSheet.Keyframes[name]) {
			delete(keys.keyframes, name)
		}
	}
	if keys.empty() {
		return true, "" // comments, whitespace, rules no media query applies to
	}
	var walk func(qui.Widget)
	walk = func(w qui.Widget) {
		e, ok := w.(*El)
		if !ok || e.IsText() || e.IsComment() {
			return
		}
		if keys.animatesWith(e) {
			// Running animations take the new keyframes (Blink's
			// InvalidateKeyframeEffects); the restyle starts the ones that
			// were waiting for theirs.
			for _, a := range e.anim.animsOrNil() {
				if keys.keyframes[a.spec.name] {
					a.frames = e.keyframesFor(a.spec.name)
				}
			}
			eng.recordDirty(e, dirtySelf)
		} else if keys.matches(e) {
			eng.recordDirty(e, dirtySelf) // its subtree: inherited values
			if len(keys.keyframes) == 0 {
				return
			}
		}
		for _, k := range e.elementKids {
			walk(k)
		}
	}
	for r := range eng.roots {
		walk(r)
	}
	return true, ""
}
