package htmlcss

import (
	"log"
	"slices"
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
// browser. Cascade layers rank document-wide, so a source with any @layer
// falls back to parsing the joined text.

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
	return m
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
	layered := false
	for i, text := range sheets {
		p := eng.partCache.get(text)
		if p == nil {
			p = parseCSSIn(text, vp)
			eng.partCache.put(text, p)
		}
		parsed[i] = p
		layered = layered || p.layered
	}
	eng.partCache.rotate()
	for i, text := range sheets {
		eng.partCache.put(text, parsed[i])
	}
	if layered {
		// Layer ranks span sheets: parse the whole text.
		eng.partsMode, eng.partTexts, eng.partSheets = false, nil, nil
		eng.SetCSS(strings.Join(sheets, "\n"))
		return
	}
	oldTexts, oldParts, oldSheet, wasParts := eng.partTexts, eng.partSheets, eng.sheet, eng.partsMode
	eng.partsMode, eng.partTexts, eng.partSheets = true, append([]string(nil), sheets...), parsed
	eng.cssSrc, eng.cssJoined = "", false
	eng.sheet = mergeSheets(parsed)
	eng.sheet.FontFamilies = eng.opts.FontFamilies
	eng.applyScriptProperties()
	if wasParts {
		removed, added, ok := diffSheetParts(oldTexts, oldParts, sheets, parsed)
		if ok && eng.invalidateForPartsChange(oldSheet, eng.sheet, removed, added) {
			eng.stats.RuleSetInvalidations++
			if len(eng.dirty) > 0 {
				eng.schedule()
			}
			return
		}
	}
	eng.shadowSheetDirty = true
	eng.Restyle()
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
func (eng *StyleEngine) invalidateForPartsChange(oldSheet, nextSheet, removed, added *Stylesheet) bool {
	ok, why := eng.ruleSetApply(oldSheet, nextSheet, removed, added)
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
