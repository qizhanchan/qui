package htmlcss

import (
	"github.com/qizhanchan/qui"
	"strings"
)

// Shadow roots remain separate DOM trees. Only renderKids projects them into
// the widget tree; Kids, ParentEl and the selector mirror never change scope.
func (e *El) ShadowRoot() *El    { return e.shadowRoot }
func (e *El) ShadowHost() *El    { return e.shadowHost }
func (e *El) ShadowMode() string { return e.shadowMode }
func (e *El) AttachShadow(mode string) *El {
	if e.shadowRoot != nil {
		return nil
	}
	r := e.engine.NewEl("#shadow-root")
	r.shadowHost, r.shadowMode = e, mode
	e.shadowRoot = r
	e.engine.unregister(r)
	e.engine.shadowRoots = append(e.engine.shadowRoots, r)
	e.engine.shadowSheetDirty = true
	e.engine.noteShadowHostDirty(e)
	e.engine.distributionDirty = true
	// A label leaf becomes a real light-DOM text node when a root is attached.
	if e.text != "" {
		t := newTextEl(e.TextContent(), e.engine)
		e.text = ""
		e.domTextSet = false
		e.SetElementChildren(append([]qui.Widget{t}, e.elementKids...))
	}
	e.markDirty()
	return r
}
func (e *El) SetShadowCSS(css string) {
	e.shadowCSSOverride = true
	if e.shadowCSS == css {
		return
	}
	e.shadowCSS = css
	e.engine.shadowSheetDirty = true
	e.engine.noteShadowHostDirty(e.shadowHost)
	e.markDirty()
}
func (eng *StyleEngine) SetSlotChangeHandler(f func(*El)) { eng.slotChange = f }
func (e *El) AssignedSlot() *El                           { e.engine.distributeSlots(); return e.assignedSlot }
func (e *El) AssignedNodes(flatten bool) []*El {
	e.engine.distributeSlots()
	out := append([]*El(nil), e.assigned...)
	if flatten {
		if len(out) == 0 {
			for _, w := range e.elementKids {
				if n, ok := w.(*El); ok && !n.IsComment() {
					out = append(out, n)
				}
			}
		}
		var flat []*El
		for _, n := range out {
			if n.tag == "slot" {
				flat = append(flat, n.AssignedNodes(true)...)
			} else {
				flat = append(flat, n)
			}
		}
		out = flat
	}
	return out
}
func (e *El) renderKids() []qui.Widget {
	if e.shadowRoot != nil {
		return e.shadowRoot.elementKids
	}
	if e.tag == "slot" && len(e.assigned) > 0 {
		out := make([]qui.Widget, len(e.assigned))
		for i, n := range e.assigned {
			out[i] = n
		}
		return out
	}
	return e.elementKids
}
func shadowScope(n *Node) *El {
	for ; n != nil; n = n.Parent {
		if n.live != nil && n.live.shadowHost != nil {
			return n.live
		}
	}
	return nil
}
func (eng *StyleEngine) distributeSlots() {
	if !eng.distributionDirty {
		return
	}
	eng.distributionDirty = false
	for _, r := range eng.shadowRoots {
		h := r.shadowHost
		oldSlots := r.shadowSlots
		for _, s := range oldSlots {
			for _, n := range s.assigned {
				if n.assignedSlot == s {
					n.assignedSlot = nil
				}
			}
		}
		for _, w := range h.elementKids {
			if e, ok := w.(*El); ok {
				e.assignedSlot = nil
			}
		}
		slots := map[string]*El{}
		var all []*El
		var walk func(*El)
		walk = func(e *El) {
			if e.tag == "slot" {
				all = append(all, e)
				name := e.attrs["name"]
				if slots[name] == nil {
					slots[name] = e
				}
			}
			for _, w := range e.elementKids {
				if k, ok := w.(*El); ok {
					walk(k)
				}
			}
		}
		walk(r)
		r.shadowSlots = all
		for _, s := range oldSlots {
			found := false
			for _, n := range all {
				if n == s {
					found = true
					break
				}
			}
			if !found && len(s.assigned) > 0 {
				s.assigned = nil
				eng.noteDistributionChanged(h)
				if eng.slotChange != nil {
					eng.slotChange(s)
				}
			}
		}
		next := map[*El][]*El{}
		for _, w := range h.elementKids {
			if e, ok := w.(*El); ok && !e.IsComment() {
				if s := slots[e.attrs["slot"]]; s != nil {
					next[s] = append(next[s], e)
					e.assignedSlot = s
				}
			}
		}
		for _, s := range all {
			ns := next[s]
			changed := len(ns) != len(s.assigned)
			if !changed {
				for i, n := range ns {
					if n != s.assigned[i] {
						changed = true
						break
					}
				}
			}
			s.assigned = ns
			if changed {
				eng.noteDistributionChanged(h)
			}
			if changed && eng.slotChange != nil {
				eng.slotChange(s)
			}
		}
	}
}

// prepareShadowTrees brings slot distribution and the combined sheet up to
// date before a style pass, marking dirty the hosts whose shadow tree
// changed. It reports whether the whole document must restyle (never, now:
// every change names its hosts).
func (eng *StyleEngine) prepareShadowTrees() (changed bool) {
	if len(eng.shadowRoots) == 0 {
		return false
	}
	eng.distributeSlots()
	eng.distributionChanged = false
	eng.shadowDocOnly = false
	// What changed in a shadow tree — its style sheet, its slots' assigned
	// nodes — styles that tree, its host (:host) and the host's slotted
	// children (::slotted, inheritance through the slot): the host's
	// subtree in the flat tree. Those hosts restyle, like Blink's
	// tree-scoped invalidation; the document around them keeps its styles.
	// Restyling the whole document for every attachShadow made a page of
	// custom elements (GitHub: a dozen upgrade after load) pay for a full
	// restyle several times over.
	hosts := eng.shadowDirtyHosts
	eng.shadowDirtyHosts = nil
	for _, r := range eng.shadowRoots {
		if !r.shadowCSSOverride {
			css := collectShadowStyles(r)
			if css != r.shadowCSS {
				r.shadowCSS = css
				eng.shadowSheetDirty = true
				if hosts == nil {
					hosts = map[*El]bool{}
				}
				hosts[r.shadowHost] = true
			}
		}
	}
	for h := range hosts {
		if h != nil && h.engine == eng {
			eng.recordDirty(h, dirtySelf)
			eng.noteUnknownChange(h)
		}
	}
	if !eng.shadowSheetDirty {
		return false
	}
	eng.shadowSheetDirty = false
	// The document's own rules change through SetCSS / SetCSSSheets, which
	// invalidate what the change reaches or restyle the document themselves;
	// a root's rules through AttachShadow / SetShadowCSS, which mark the
	// host. Here the sheet is only rebuilt.
	// The combined sheet is the document's parts and then each shadow
	// tree's, merged from their parses (as parsing the whole text would
	// give, dependency flags and layer ranks included), every selector
	// bound to its tree. Parsing the joined text instead cost GitHub's
	// pull request page — 3 MB of document CSS — two full parses on every
	// shadow root attached and every stylesheet a script added.
	vp := eng.viewport()
	var docParts []*Stylesheet
	if eng.partsMode {
		docParts = eng.partSheets
	} else {
		if eng.docParse == nil || eng.docParseSrc != eng.cssSrc || eng.docParseVP != vp {
			eng.docParse, eng.docParseSrc, eng.docParseVP = parseCSSIn(eng.cssSrc, vp), eng.cssSrc, vp
		}
		docParts = []*Stylesheet{eng.docParse}
	}
	if eng.shadowParsVP != vp {
		eng.shadowParses, eng.shadowParsVP = nil, vp
	}
	kept := make(map[string]*Stylesheet, len(eng.shadowRoots))
	parts := append(make([]*Stylesheet, 0, len(docParts)+len(eng.shadowRoots)), docParts...)
	for _, r := range eng.shadowRoots {
		p := eng.shadowParses[r.shadowCSS]
		if p == nil {
			p = kept[r.shadowCSS]
		}
		if p == nil {
			p = parseCSSIn(r.shadowCSS, vp)
		}
		kept[r.shadowCSS] = p
		parts = append(parts, p)
	}
	eng.shadowParses = kept
	sheet := mergeSheets(parts)
	sheet.FontFamilies = eng.opts.FontFamilies
	at := 0
	for i, p := range parts {
		var scope *El
		if i >= len(docParts) {
			scope = eng.shadowRoots[i-len(docParts)]
		}
		for range p.Rules {
			r := &sheet.Rules[at]
			// The parts' selectors are shared with their cached parses.
			sels := append([]Selector(nil), r.Selectors...)
			for k := range sels {
				sels[k].treeScoped = true
				sels[k].scope = scope
			}
			r.Selectors = sels
			at++
		}
	}
	eng.sheet = sheet
	eng.applyScriptProperties()
	return changed
}

// collectShadowStyles deliberately stops at nested hosts' DOM roots and inert
// templates. Adopted CSS is supplied by the owning document's CSSOM.
func collectShadowStyles(r *El) string {
	var b strings.Builder
	var walk func(*El)
	walk = func(e *El) {
		if e.tag == "style" {
			b.WriteString(e.TextContent())
			b.WriteByte('\n')
			return
		}
		if e.tag == "template" {
			return
		}
		for _, w := range e.elementKids {
			if k, ok := w.(*El); ok {
				walk(k)
			}
		}
	}
	walk(r)
	return b.String()
}

// noteDistributionChanged records that a slot of host h's shadow tree got
// other assigned nodes: h's subtree restyles at the next flush.
func (eng *StyleEngine) noteDistributionChanged(h *El) {
	eng.distributionChanged = true
	eng.noteShadowHostDirty(h)
}

// noteShadowHostDirty records a host whose shadow tree's rules or slots
// changed (the shadow root itself is in no restyle scope).
func (eng *StyleEngine) noteShadowHostDirty(h *El) {
	if h == nil {
		return
	}
	if eng.shadowDirtyHosts == nil {
		eng.shadowDirtyHosts = map[*El]bool{}
	}
	eng.shadowDirtyHosts[h] = true
}
