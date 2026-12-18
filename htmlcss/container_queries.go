package htmlcss

import (
	"fmt"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qizhanchan/qui"
)

// queryContainerStyle reads container-type / container-name (or the
// container shorthand): whether the element is a size query container,
// whether for both axes, and its names.
func queryContainerStyle(cs *ComputedStyle) (container, size bool, names string) {
	kind, name := cs.raw["container-type"], cs.raw["container-name"]
	if value, ok := cs.raw["container"]; ok {
		parts := strings.SplitN(value, "/", 2)
		name = strings.TrimSpace(parts[0])
		kind = "normal"
		if len(parts) == 2 {
			kind = strings.TrimSpace(parts[1])
		}
	}
	for _, k := range strings.Fields(strings.ToLower(kind)) {
		switch k {
		case "size":
			container, size = true, true
		case "inline-size":
			container = true
		}
	}
	if strings.EqualFold(name, "none") {
		name = ""
	}
	return container, size, name
}

// containerContentHeight is a size container's content height: size
// containment makes it independent of the content — its definite height
// (clamped by min / max-height), else 0.
func containerContentHeight(cs *ComputedStyle) float32 {
	h := float32(0)
	if cs.HasHeight {
		h = cs.Height
		if cs.BoxSizing == "border-box" {
			h -= cs.Padding.Vertical() + cs.borderExtentV()
		}
	}
	if cs.MaxHeight > 0 {
		h = min(h, cs.MaxHeight)
	}
	h = max(h, cs.MinHeight)
	return max(h, 0)
}

func matchesContainers(n *Node, conditions []string) bool {
	for _, condition := range conditions {
		name := containerQueryName(condition)
		var container *Node
		for p := n.Parent; p != nil; p = p.Parent {
			if !p.queryContainer {
				continue
			}
			if name != "" {
				found := false
				for _, candidate := range strings.Fields(p.containerNames) {
					if candidate == name {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			container = p
			break
		}
		if container == nil || !containerNodeMatches(condition, container) {
			return false
		}
	}
	return true
}

// Inline-size query containers resolve their descendants against the offered
// content width before measuring their height. This also runs for the final
// flex/grid width, after an intrinsic probe used a different width.
func (e *El) updateContainerWidth(offer float32, placed ...bool) {
	eng := e.engine
	used := len(placed) > 0 && placed[0]
	if eng == nil || eng.containerRestyling || !e.node.queryContainer || offer <= 0 || offer >= 1e6 || !used && (e.node.containerLaidOut || qui.IntrinsicWidthMeasurement(e)) {
		return
	}
	if used {
		e.node.containerLaidOut = true
	}
	st := e.Style()
	width := offer
	if st.Width > 0 {
		width = st.Width
	}
	if st.MaxWidth > 0 {
		width = min(width, st.MaxWidth)
	}
	width = max(0, width-st.ContentInsets().Horizontal())
	if absf(width-e.node.containerWidth) < .01 {
		return
	}
	prevWidth := e.node.containerWidth
	changed := false
	for _, condition := range eng.sheet.ContainerConditions {
		if containerMatches(condition, width) != containerMatches(condition, e.node.containerWidth) {
			changed = true
			break
		}
	}
	e.node.containerWidth = width
	// Container units below resolve against this width too.
	changed = changed || e.node.containerUnitsUsed
	if !changed {
		return
	}
	eng.containerRestyling = true
	if debugStyle {
		t0, st, ap := time.Now(), eng.styled, eng.applied
		defer func() {
			fmt.Fprintf(os.Stderr, "style: container <%s> %.1f->%.1f placed=%v styled=%d applied=%d in %v\n",
				e.tag, prevWidth, width, used, eng.styled-st, eng.applied-ap, time.Since(t0))
		}()
	}
	// Layout probes a container at several widths before placing it (a
	// flex/grid track sized from its content, then the final width), and
	// may go back and forth between them. Two things keep that cheap:
	// descendants whose style comes out unchanged keep their widgets (the
	// scoped walk's skip), and the cascade results for a set of matched
	// conditions are remembered, so returning to a width already seen
	// recomputes nothing — until any other style change (styleGen) or a
	// query container inside the subtree makes them unsafe to reuse.
	sig := containerSignature(eng.sheet.ContainerConditions, width, e.node.containerUnitsUsed)
	prevScoped, prevMust := eng.scoped, eng.mustApply
	defer func() {
		eng.containerRestyling = false
		eng.scoped, eng.mustApply = prevScoped, prevMust
	}()
	prevSig := containerSignature(eng.sheet.ContainerConditions, prevWidth, e.node.containerUnitsUsed)
	if c := e.node.containerStyleCache; c != nil && e.containerCacheValid(c) && c.equiv[[2]string{prevSig, sig}] {
		return // switching between these two changed no style last time
	}
	applied0 := eng.applied
	eng.pass++
	clear(eng.memo)
	eng.memoPass = eng.pass
	if eng.memo == nil {
		eng.memo = map[cascadeMemoKey]*ComputedStyle{}
	}
	cache := e.node.containerStyleCache
	if cache != nil && e.containerCacheValid(cache) && !cache.nested {
		if m, ok := cache.bySig[sig]; ok {
			for k, v := range m {
				eng.memo[k] = v
			}
		}
	} else {
		cache = &containerStyleCache{gen: eng.styleGen, bySig: map[string]map[cascadeMemoKey]*ComputedStyle{}}
		e.node.containerStyleCache = cache
	}
	eng.scoped, eng.mustApply = true, map[*El]bool{}
	for _, kid := range e.elementKids {
		if child, ok := kid.(*El); ok {
			eng.restyleWalk(child, e.lastCS)
		}
	}
	if !cache.nested {
		cache.nested = subtreeHasQueryContainer(e)
	}
	if eng.applied == applied0 && prevSig != sig {
		if cache.equiv == nil {
			cache.equiv = map[[2]string]bool{}
		}
		cache.equiv[[2]string{prevSig, sig}] = true
		cache.equiv[[2]string{sig, prevSig}] = true
	}
	if !cache.nested && len(cache.bySig) < 8 {
		m := make(map[cascadeMemoKey]*ComputedStyle, len(eng.memo))
		for k, v := range eng.memo {
			m[k] = v
		}
		cache.bySig[sig] = m
	}
	if eng.applied != applied0 {
		// Only a width that changed some style changes the layout below;
		// dropping the measurements otherwise made every layout probe the
		// container again (and restyle it again) — a loop that kept a page
		// with nested query containers re-laying itself out every frame.
		e.invalidateStyledLayout()
	}
}

// containerCacheValid reports whether c still describes e's subtree: no
// full restyle since it was filled, and no flush since restyled e, a
// descendant (descGen) or an ancestor's subtree (scopeGen). Style flushes
// elsewhere in the document — an animated SVG, a hovered link — leave it
// valid, so layout probing a container at widths it has seen recomputes
// nothing.
func (e *El) containerCacheValid(c *containerStyleCache) bool {
	eng := e.engine
	if c.gen < eng.fullGen || e.node.descGen > c.gen {
		return false
	}
	for p := e; p != nil; p = p.elParent {
		if p.node != nil && p.node.scopeGen > c.gen {
			return false
		}
	}
	return true
}

// containerStyleCache remembers, per set of matched container conditions,
// the cascade results of a query container's subtree (updateContainerWidth).
type containerStyleCache struct {
	gen    uint64 // StyleEngine.styleGen it was filled under
	nested bool   // the subtree holds another query container: never reuse
	bySig  map[string]map[cascadeMemoKey]*ComputedStyle
	// equiv holds signature pairs a switch between which re-applied
	// nothing in this generation.
	equiv map[[2]string]bool
}

// containerSignature names what a container's descendants can see of its
// width: which conditions hold, and the width itself when container units
// resolve against it.
func containerSignature(conditions []string, width float32, units bool) string {
	b := make([]byte, 0, len(conditions)+8)
	for _, c := range conditions {
		if containerMatches(c, width) {
			b = append(b, '1')
		} else {
			b = append(b, '0')
		}
	}
	if units {
		b = strconv.AppendFloat(append(b, '@'), float64(width), 'f', 2, 32)
	}
	return string(b)
}

func subtreeHasQueryContainer(e *El) bool {
	for _, kid := range e.elementKids {
		if k, ok := kid.(*El); ok && k.node != nil {
			if k.node.queryContainer || subtreeHasQueryContainer(k) {
				return true
			}
		}
	}
	return false
}

// resolveContainerUnits rewrites container query length units (cqw, cqi …)
// — and viewport units a var() brought in — in n's declared values to px,
// against the nearest size query container above n: its content box, as
// last laid out. Without one (or before its first layout) they fall back
// to the small viewport units, as in CSS Containment 3 §6. GitHub sizes
// its hero media with `min(100cqw - 4rem, 71.25rem)`.
func resolveContainerUnits(n *Node, m map[string]string) (resolved map[string]string, container bool) {
	var out map[string]string
	var ctx *unitContext
	marked := false
	for k, v := range m {
		if strings.HasPrefix(k, "--") || !mayHaveUnit(v, unitsViewport|unitsContainer) {
			continue
		}
		if ctx == nil {
			ctx = containerUnitContext(n, false)
		}
		if !marked && strings.Contains(strings.ToLower(v), "cq") {
			containerUnitContext(n, true)
			marked = true
		}
		nv := absolutizeLengths(v, unitsViewport|unitsContainer, ctx)
		if nv == v {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(m))
			for kk, vv := range m {
				out[kk] = vv
			}
		}
		out[k] = nv
	}
	if out == nil {
		return m, marked
	}
	return out, marked
}

// containerUnitContext is the conversion data for viewport and container
// units on n. mark records on the container that its size is read.
func containerUnitContext(n *Node, mark bool) *unitContext {
	vp := nodeViewport(n)
	c := &unitContext{vp: vp, cqW: vp[0], cqH: vp[1]}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.queryContainer {
			if mark {
				p.containerUnitsUsed = true
			}
			if p.containerWidth > 0 {
				c.cqW = p.containerWidth
				// Only inline-size containers are tracked: block-axis
				// units fall back to the viewport.
			}
			break
		}
	}
	return c
}

// containerNodeMatches evaluates a container condition against a query
// container: its width, and its height when it has size containment.
func containerNodeMatches(condition string, c *Node) bool {
	env := containerEnv(c.containerWidth)
	if c.containerSize {
		env.height, env.hasHeight = float64(c.containerHeight), true
	}
	env.style = containerStyleQuery(c)
	return evalContainerCondition(condition, env)
}

// containerEnv is a query container's environment for its width.
func containerEnv(width float32) mqEnv {
	return mqEnv{width: float64(width), hasWidth: true, container: true, em: initialRemPx}
}

// containerStyleQuery answers style(--name: value) against the
// container's computed custom properties (css-conditional-5 §style
// queries; Chrome supports custom properties only).
func containerStyleQuery(c *Node) func(name, value string, hasValue bool) mqResult {
	return func(name, value string, hasValue bool) mqResult {
		var props *propTable
		if c.live != nil && c.live.lastCS != nil {
			props = c.live.lastCS.customProps
		}
		v, ok := props.get(name)
		if !hasValue {
			return mqBool(ok && strings.TrimSpace(v) != "")
		}
		return mqBool(ok && normalizeTokens(v) == normalizeTokens(value))
	}
}

// containerQueryName is an @container prelude's container name: a leading
// <custom-ident> — not the `not` / `and` / `or` of the query that follows
// (`@container not (min-width: 64rem)`), nor a style() function.
func containerQueryName(prelude string) string { return parsedContainerPrelude(prelude).name }

// containerPrelude is an @container prelude parsed once: its container
// name and the query after it. Rules are matched against containers for
// every element and every container width a layout probes; parsing the
// prelude text each time was a tenth of a GitHub pull request page's
// first layout.
type containerPrelude struct {
	name  string
	query []csssyntax.ComponentValue // read only: shared by every caller
}

var containerPreludes sync.Map // prelude string → *containerPrelude

func parsedContainerPrelude(prelude string) *containerPrelude {
	if p, ok := containerPreludes.Load(prelude); ok {
		return p.(*containerPrelude)
	}
	p := &containerPrelude{}
	vs := trimCalcTokens(csssyntax.ParseComponentValues(prelude))
	p.query = vs
	if len(vs) > 0 && vs[0].Type == csssyntax.Ident {
		switch strings.ToLower(vs[0].Value) {
		case "not", "and", "or", "none":
		default:
			p.name = vs[0].Value
			p.query = trimCalcTokens(vs[1:]) // the container name (matched by the caller)
		}
	}
	got, _ := containerPreludes.LoadOrStore(prelude, p)
	return got.(*containerPrelude)
}

// evalContainerCondition evaluates a container prelude's query: an
// optional container name, then a <container-query>.
func evalContainerCondition(prelude string, env mqEnv) bool {
	vs := parsedContainerPrelude(prelude).query
	if len(vs) == 0 {
		return true
	}
	unknown := false
	env.unknown = &unknown
	s := &mqStream{v: vs}
	r, ok := s.condition(env, true)
	s.ws()
	return ok && s.end() && r == mqTrue && !unknown
}

// normalizeTokens re-serializes a value so token-equal values compare
// equal.
func normalizeTokens(v string) string {
	return tokensText(trimCalcTokens(csssyntax.ParseComponentValues(v)))
}
