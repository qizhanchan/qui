package htmlcss

import (
	"log"
	"slices"
	"strconv"
	"strings"
)

// A document's stylesheet as separately parsed parts — one per <style> or
// <link> sheet — after Blink's StyleEngine, which keeps a StyleSheetContents
// per sheet, shares the parse of identical <style> text
// (text_to_sheet_cache_) and on a change re-collects the active sheets
// without parsing the unchanged ones. CSS-in-JS libraries insert a <style>
// per component batch; with one source string every insertion re-parsed the
// whole document's CSS (modelscope.cn: 1,160 <style> elements, 1.75 GB of
// parser allocation during the load, plus 0.6 GB diffing the old and new
// text to find the changed rules).
//
// Parts are merged rule by rule into the engine's Stylesheet (mergeSheets);
// the merge equals parsing the concatenated text (TestMergeSheetsEqualsParse)
// except where the concatenation was wrong: a part's unclosed block no
// longer swallows the next part, as each <style> is its own sheet in a
// browser. Cascade layers rank document-wide: each part keeps its own layer
// table and the merge ranks the layers of all parts again (GitHub's 3 MB of
// layered Primer CSS was parsed whole on each stylesheet a script added).

// sheetPartCache maps a part's text to its parse for the current viewport.
// It keeps the parts of the last two SetCSSSheets calls, so a style a
// library removes and inserts again (an antd spinner's keyframes) is not
// parsed again.
type sheetPartCache struct {
	cur, prev map[string]*Stylesheet
}

func (c *sheetPartCache) get(text string) *Stylesheet {
	if s := c.cur[text]; s != nil {
		return s
	}
	if s := c.prev[text]; s != nil {
		c.put(text, s)
		return s
	}
	return nil
}

func (c *sheetPartCache) put(text string, s *Stylesheet) {
	if c.cur == nil {
		c.cur = map[string]*Stylesheet{}
	}
	c.cur[text] = s
}

// rotate starts a new generation: what the last call did not touch is
// dropped on the next rotation.
func (c *sheetPartCache) rotate() {
	c.prev, c.cur = c.cur, nil
}

func (c *sheetPartCache) reset() { c.cur, c.prev = nil, nil }

// mergeSheets is the Stylesheet of parts in order, as if parsed from their
// concatenation. The parts are not modified; the merge shares their rules'
// selectors and declarations.
func mergeSheets(parts []*Stylesheet) *Stylesheet {
	m := &Stylesheet{}
	n := 0
	for _, p := range parts {
		n += len(p.Rules)
	}
	if n > 0 {
		m.Rules = make([]Rule, 0, n)
	}
	seenCond := map[string]bool{}
	for _, p := range parts {
		m.Rules = append(m.Rules, p.Rules...)
		for _, c := range p.ContainerConditions {
			if !seenCond[c] {
				seenCond[c] = true
				m.ContainerConditions = append(m.ContainerConditions, c)
			}
		}
		for k, v := range p.Properties {
			if m.Properties == nil {
				m.Properties = map[string]PropertyDef{}
			}
			m.Properties[k] = v
		}
		for k, v := range p.Keyframes {
			if m.Keyframes == nil {
				m.Keyframes = map[string][]keyframe{}
			}
			m.Keyframes[k] = v
		}
		for k, v := range p.PositionTry {
			if m.PositionTry == nil {
				m.PositionTry = map[string]map[string]string{}
			}
			m.PositionTry[k] = v
		}
		m.FontFaces = append(m.FontFaces, p.FontFaces...)
		m.HasHas = m.HasHas || p.HasHas
		m.HasStarting = m.HasStarting || p.HasStarting
		m.HasFormState = m.HasFormState || p.HasFormState
		m.HasSiblingCombinator = m.HasSiblingCombinator || p.HasSiblingCombinator
		m.HasDisplayContents = m.HasDisplayContents || p.HasDisplayContents
		m.HasStructural = m.HasStructural || p.HasStructural
		m.structKeys.merge(p.structKeys)
		m.hasKeys.merge(p.hasKeys)
		m.hasCtxKeys.merge(p.hasCtxKeys)
		m.hasArgKeys.merge(p.hasArgKeys)
		m.hasNonSubject = m.hasNonSubject || p.hasNonSubject
		m.hasSiblingArg = m.hasSiblingArg || p.hasSiblingArg
		m.hasThenSibling = m.hasThenSibling || p.hasThenSibling
		m.hasEntries = append(m.hasEntries, p.hasEntries...)
		m.HasHover = m.HasHover || p.HasHover
		m.HasFocus = m.HasFocus || p.HasFocus
		m.HasActive = m.HasActive || p.HasActive
		m.HasFocusVisible = m.HasFocusVisible || p.HasFocusVisible
		m.HasFocusWithin = m.HasFocusWithin || p.HasFocusWithin
		m.HasAncestorHover = m.HasAncestorHover || p.HasAncestorHover
		m.HasAncestorFocus = m.HasAncestorFocus || p.HasAncestorFocus
		m.HasAncestorActive = m.HasAncestorActive || p.HasAncestorActive
		m.stateSels = append(m.stateSels, p.stateSels...)
		m.hasSiblingStateSel = m.hasSiblingStateSel || p.hasSiblingStateSel
		m.layered = m.layered || p.layered
	}
	if m.layered {
		rankMergedLayers(m, parts)
	}
	return m
}

// rankMergedLayers ranks the cascade layers of merged parts as one sheet:
// layers are declared in document order across the parts (a name a later
// part repeats is the same layer; an anonymous layer is its own), and
// ranked as rankLayers does over the whole text.
func rankMergedLayers(m *Stylesheet, parts []*Stylesheet) {
	ids := map[string]int{}
	var parent []int
	global := make([]int, len(m.Rules))
	off := 0
	for pi, p := range parts {
		if p.layered && len(p.layerIDs) == len(p.Rules) {
			local := make([]int, len(p.layerNames)+1)
			for li, full := range p.layerNames {
				key := full
				if strings.Contains(full, "\x00anon") {
					key = strings.ReplaceAll(full, "\x00anon", "\x00anon"+strconv.Itoa(pi)+":")
					m.anonLayers = true
				}
				id, ok := ids[key]
				if !ok {
					parent = append(parent, local[p.layerParent[li]])
					id = len(parent)
					ids[key] = id
				}
				local[li+1] = id
			}
			for ri, l := range p.layerIDs {
				if l > 0 && int(l) < len(local) {
					global[off+ri] = local[l]
				}
			}
		}
		off += len(p.Rules)
	}
	rank := layerRanks(parent)
	for i, g := range global {
		if g > 0 {
			m.Rules[i].Layer = rank[g]
		}
	}
	m.layerRanks = make(map[string]int, len(ids))
	for key, id := range ids {
		m.layerRanks[key] = rank[id]
	}
}

// layerRanksKept reports whether every layer of old keeps its rank in
// next: the rules both sheets share cascade as before, and a change can
// be invalidated for the rules it adds or removes alone. (A new layer
// declared after all others keeps them; a new sublayer ranks below its
// parent and moves it.)
func layerRanksKept(old, next *Stylesheet) bool {
	if !old.layered && !next.layered {
		return true
	}
	if old.anonLayers || next.anonLayers || old.layerRanks == nil || next.layerRanks == nil {
		return false
	}
	for key, r := range old.layerRanks {
		if next.layerRanks[key] != r {
			return false
		}
	}
	return true
}

// SetCSSSheets replaces the engine's stylesheet with sheets, the texts of
// the document's style sheets in cascade order (a host's own CSS first).
// Only texts not parsed before are parsed; when every change is whole
// sheets added or removed, only what their rules can match is restyled.
// SetCSS(strings.Join(sheets, "\n")) gives the same cascade.
func (eng *StyleEngine) SetCSSSheets(sheets []string) {
	if eng.partsMode && slices.Equal(sheets, eng.partTexts) {
		return
	}
	vp := eng.viewport()
	parsed := make([]*Stylesheet, len(sheets))
	for i, text := range sheets {
		p := eng.partCache.get(text)
		if p == nil {
			p = parseCSSShared(text, vp)
			eng.partCache.put(text, p)
		}
		parsed[i] = p
	}
	eng.partCache.rotate()
	for i, text := range sheets {
		eng.partCache.put(text, parsed[i])
	}
	oldTexts, oldParts, oldSheet, wasParts := eng.partTexts, eng.partSheets, eng.partMerged, eng.partsMode
	if !wasParts && eng.sheet != nil && eng.cssSrc != "" {
		// The first call after SetCSS: when sheets hold, in order, the
		// texts the document was styled from (the page's sheets at load,
		// with what scripts added around them), those were the parts, and
		// only the rest is a change.
		if idx := joinedSubsequence(sheets, eng.cssSrc); len(idx) > 0 {
			oldTexts, oldParts = make([]string, len(idx)), make([]*Stylesheet, len(idx))
			for i, k := range idx {
				oldTexts[i], oldParts[i] = sheets[k], parsed[k]
			}
			oldSheet, wasParts = mergeSheets(oldParts), true
		}
	}
	eng.partsMode, eng.partTexts, eng.partSheets = true, append([]string(nil), sheets...), parsed
	eng.cssSrc, eng.cssJoined = "", false
	eng.sheet = mergeSheets(parsed)
	eng.partMerged = eng.sheet
	eng.sheet.FontFamilies = eng.opts.FontFamilies
	eng.applyScriptProperties()
	if wasParts {
		removed, added, ok := diffSheetParts(oldTexts, oldParts, sheets, parsed)
		// A part that declares layers can re-rank the layers of the parts
		// kept (`@layer b, a;` alone has no rules to invalidate for).
		layersKept := oldSheet != nil && layerRanksKept(oldSheet, eng.sheet)
		ok = ok && (layersKept || !(removed != nil && removed.layered) && !(added != nil && added.layered))
		if ok && eng.invalidateForPartsChange(oldSheet, eng.sheet, removed, added, layersKept) {
			eng.stats.RuleSetInvalidations++
			if len(eng.shadowRoots) > 0 {
				// The combined sheet (shadow.go) is rebuilt from the new
				// parts; the document's rules changed only where the
				// invalidation looked.
				eng.shadowSheetDirty, eng.shadowDocOnly = true, true
				eng.schedule()
			} else if len(eng.dirty) > 0 {
				eng.schedule()
			}
			return
		}
	}
	eng.shadowSheetDirty = true
	eng.Restyle()
}

// joinedSubsequence returns the indices of texts that, joined with
// newlines in order, are src (blank texts and newlines around them may be
// left out: SetCSS of an empty host sheet joined to the page's), or nil.
func joinedSubsequence(texts []string, src string) []int {
	var idx []int
	at := 0
	for k, t := range texts {
		for at < len(src) && src[at] == '\n' {
			at++
		}
		if t == "" || !strings.HasPrefix(src[at:], t) {
			continue
		}
		idx = append(idx, k)
		at += len(t)
	}
	if strings.Trim(src[at:], "\n") != "" {
		return nil
	}
	return idx
}

// diffSheetParts finds the parts removed from old and added in next, by
// text. ok is false when the parts both keep were reordered (the cascade
// order of their rules changed).
func diffSheetParts(oldTexts []string, oldParts []*Stylesheet, nextTexts []string, nextParts []*Stylesheet) (removed, added *Stylesheet, ok bool) {
	count := make(map[string]int, len(nextTexts))
	for _, t := range nextTexts {
		count[t]++
	}
	var rem, kept []int
	for i, t := range oldTexts {
		if count[t] > 0 {
			count[t]--
			kept = append(kept, i)
		} else {
			rem = append(rem, i)
		}
	}
	count = make(map[string]int, len(oldTexts))
	for _, i := range kept {
		count[oldTexts[i]]++
	}
	var add []int
	var keptNext []string
	for i, t := range nextTexts {
		if count[t] > 0 {
			count[t]--
			keptNext = append(keptNext, t)
		} else {
			add = append(add, i)
		}
	}
	for j, i := range kept {
		if oldTexts[i] != keptNext[j] {
			return nil, nil, false
		}
	}
	rp := make([]*Stylesheet, len(rem))
	for j, i := range rem {
		rp[j] = oldParts[i]
	}
	ap := make([]*Stylesheet, len(add))
	for j, i := range add {
		ap[j] = nextParts[i]
	}
	return mergeSheets(rp), mergeSheets(ap), true
}

// invalidateForPartsChange is invalidateForRuleSetChange for whole parts
// added and removed: no text to diff or parse.
func (eng *StyleEngine) invalidateForPartsChange(oldSheet, nextSheet, removed, added *Stylesheet, layersKept bool) bool {
	ok, why := eng.ruleSetApplyOpts(oldSheet, nextSheet, removed, added, true, layersKept)
	if !ok && debugStyle {
		log.Printf("style: sheet parts change → full restyle (%s)", why)
	}
	return ok
}

// cssText is the engine's whole stylesheet source.
func (eng *StyleEngine) cssText() string {
	if eng.partsMode && !eng.cssJoined {
		eng.cssSrc, eng.cssJoined = strings.Join(eng.partTexts, "\n"), true
	}
	return eng.cssSrc
}

// reparseForViewport parses the stylesheet again for a new viewport
// (@media and viewport units are evaluated at parse time).
func (eng *StyleEngine) reparseForViewport() {
	if !eng.partsMode {
		eng.sheet = parseCSSIn(eng.cssSrc, eng.viewport())
		return
	}
	eng.partCache.reset()
	vp := eng.viewport()
	for i, text := range eng.partTexts {
		p := parseCSSIn(text, vp)
		eng.partSheets[i] = p
		eng.partCache.put(text, p)
	}
	eng.sheet = mergeSheets(eng.partSheets)
}
