package htmlcss

// CSS anchor positioning (css-anchor-position-1): an absolutely or fixed
// positioned box placed against another element — its anchor — rather
// than only its containing block. GitHub's (Primer's) menus and select
// panels hang under their buttons this way:
//
//	button  { anchor-name: --menu }
//	.overlay { position: fixed; position-anchor: --menu;
//	           left: anchor(left); top: calc(anchor(bottom) + 4px);
//	           position-try-fallbacks: flip-block, --fit-bottom }
//
// The cascade keeps the declared values (ComputedStyle.anchor); the box is
// resolved each time it is placed (qui.AnchorPositionResolver, called from
// the containing block's layout and, for a fixed box, on every document
// scroll), so it follows its anchor: anchor() in the insets becomes the
// anchor edge's distance from the containing block's edge, and the
// position-try fallbacks (flip-block / flip-inline / flip-start, @position-try
// rules) are tried in order until one fits the containing block — none
// fitting keeps the base position, as Blink does.
//
// Supported: anchor-name, position-anchor, anchor() in the four insets (in
// calc(), with fallbacks, named or default anchor, physical / logical /
// center / percentage / inside / outside sides), justify-self / align-self
// anchor-center, position-try-fallbacks with the flips and @position-try
// rules (their insets, margins and self-alignment). Not yet: anchor-size(),
// position-area, sizes in @position-try, position-visibility, implicit
// (popover) anchors.

import (
	"strconv"
	"strings"

	"github.com/qizhanchan/qui"
)

// anchorStyle is the anchor-positioning part of an element's computed
// style; nil for the elements that use none of it.
type anchorStyle struct {
	names    []string // anchor-name
	position string   // position-anchor ("" = none: no default anchor)
	// insets: whether any of top/right/bottom/left uses anchor().
	insets bool
	// decl is the base position option: the declared insets, margins and
	// self-alignment, as cascaded.
	decl  anchorOption
	tries []string // position-try-fallbacks entries, lower-cased
	// centerX / centerY: justify-self / align-self: anchor-center.
	centerX, centerY bool
}

// parseAnchorStyle reads the anchor-positioning properties of a cascaded
// declaration map (shorthands expanded, var() resolved).
func parseAnchorStyle(m map[string]string) *anchorStyle {
	var a anchorStyle
	any := false
	if v := strings.TrimSpace(m["anchor-name"]); v != "" {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); strings.HasPrefix(p, "--") {
				a.names = append(a.names, p)
			}
		}
		any = any || len(a.names) > 0
	}
	if v := strings.TrimSpace(m["position-anchor"]); strings.HasPrefix(v, "--") {
		a.position, any = v, true
	}
	for _, p := range insetProps {
		if hasAnchorFn(m[p]) {
			a.insets = true
		}
	}
	any = any || a.insets
	tries := m["position-try-fallbacks"]
	if tries == "" {
		tries = m["position-try"] // the shorthand; an order keyword first is ignored
		for _, o := range []string{"most-width", "most-height", "most-block-size", "most-inline-size", "normal"} {
			if f := strings.Fields(tries); len(f) > 0 && strings.EqualFold(f[0], o) {
				tries = strings.TrimSpace(tries[len(f[0])+1:])
			}
		}
	}
	if t := strings.ToLower(strings.TrimSpace(tries)); t != "" && t != "none" {
		for _, p := range splitTopLevelCommas(t) {
			if p = strings.TrimSpace(p); p != "" {
				a.tries = append(a.tries, p)
			}
		}
		any = any || len(a.tries) > 0
	}
	a.centerX = strings.EqualFold(strings.TrimSpace(m["justify-self"]), "anchor-center")
	a.centerY = strings.EqualFold(strings.TrimSpace(m["align-self"]), "anchor-center")
	any = any || a.centerX || a.centerY
	if !any {
		return nil
	}
	a.decl = anchorOption{}
	for _, p := range anchorOptionProps {
		if v, ok := m[p]; ok {
			a.decl[p] = strings.TrimSpace(v)
		}
	}
	return &a
}

// positioned reports whether the box's position depends on an anchor.
func (a *anchorStyle) positioned() bool {
	return a != nil && (a.insets || len(a.tries) > 0 || a.centerX || a.centerY)
}

func anchorStylesEqual(a, b *anchorStyle) bool {
	if a == nil || b == nil {
		return a == b
	}
	if len(a.decl) != len(b.decl) {
		return false
	}
	for k, v := range a.decl {
		if b.decl[k] != v {
			return false
		}
	}
	return a.position == b.position && a.insets == b.insets && a.centerX == b.centerX &&
		a.centerY == b.centerY && strings.Join(a.names, ",") == strings.Join(b.names, ",") &&
		strings.Join(a.tries, ",") == strings.Join(b.tries, ",")
}

// hasAnchorFn reports an anchor() call in a declared value.
func hasAnchorFn(v string) bool {
	_, _, ok := findAnchorFn(strings.ToLower(v), 0)
	return ok
}

// findAnchorFn finds the next anchor( … ) in lower-cased v from index
// from: the call's start and the index after its closing parenthesis.
func findAnchorFn(v string, from int) (start, end int, ok bool) {
	for {
		i := strings.Index(v[from:], "anchor(")
		if i < 0 {
			return 0, 0, false
		}
		i += from
		if i > 0 && (isIdentByte(v[i-1])) {
			from = i + 7 // anchor-size( / --my-anchor( are not anchor()
			continue
		}
		depth := 0
		for j := i + 6; j < len(v); j++ {
			switch v[j] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return i, j + 1, true
				}
			}
		}
		return 0, 0, false
	}
}

// anchorOption is one candidate position: the declared values of the
// properties a position option may change (css-anchor-position-1 §5.1:
// insets, margins, self-alignment).
type anchorOption map[string]string

var anchorOptionProps = []string{
	"top", "right", "bottom", "left",
	"margin-top", "margin-right", "margin-bottom", "margin-left",
	"justify-self", "align-self",
}

// ResolveAnchorPosition implements qui.AnchorPositionResolver.
func (e *El) ResolveAnchorPosition(pos qui.AbsolutePosition, cb qui.Rect, static qui.Point) qui.AbsolutePosition {
	cs := e.lastCS
	if cs == nil || !cs.anchor.positioned() {
		return pos
	}
	base := cs.anchor.decl
	basePos, ok := e.anchorOptionPos(pos, cb, base, base)
	if !ok {
		return pos
	}
	if len(cs.anchor.tries) == 0 || e.anchorFits(basePos, cb, static) {
		return basePos
	}
	for _, t := range cs.anchor.tries {
		opt, ok := e.tryOption(base, t)
		if !ok {
			continue
		}
		if p, ok := e.anchorOptionPos(pos, cb, opt, base); ok && e.anchorFits(p, cb, static) {
			return p
		}
	}
	return basePos
}

// anchorFits: the option's box lies inside the containing block (its
// inset-modified containing block, for the fallbacks' purpose).
func (e *El) anchorFits(pos qui.AbsolutePosition, cb qui.Rect, static qui.Point) bool {
	r := qui.AbsoluteRectWith(e, pos, cb, static)
	const eps = 0.5
	return r.X >= cb.X-eps && r.Y >= cb.Y-eps && r.X+r.W <= cb.X+cb.W+eps && r.Y+r.H <= cb.Y+cb.H+eps
}

// tryOption builds a position-try-fallbacks entry from the base values:
// an @position-try rule's declarations over them, then the flips.
func (e *El) tryOption(base anchorOption, entry string) (anchorOption, bool) {
	opt := anchorOption{}
	for k, v := range base {
		opt[k] = v
	}
	for _, tok := range strings.Fields(entry) {
		switch {
		case strings.HasPrefix(tok, "--"):
			rule := e.positionTryRule(tok)
			if rule == nil {
				return nil, false
			}
			for k, v := range rule {
				opt[k] = v
			}
		case tok == "flip-block":
			opt.swap("top", "bottom", anchorSwapBlock)
		case tok == "flip-inline":
			opt.swap("left", "right", anchorSwapInline)
		case tok == "flip-start":
			opt.flipStart()
		default:
			return nil, false // a position-area option (not modeled)
		}
	}
	return opt, true
}

// positionTryRule is the @position-try rule named name, its values
// substituted (var()) and expanded, only the properties an option takes.
func (e *El) positionTryRule(name string) anchorOption {
	if e.engine == nil || e.engine.sheet == nil {
		return nil
	}
	decls, ok := e.engine.sheet.PositionTry[name]
	if !ok {
		return nil
	}
	m := make(map[string]string, len(decls))
	for k, v := range decls {
		m[k] = v
	}
	if e.lastCS != nil {
		m = resolveMapVars(m, e.lastCS.customProps)
	}
	expandShorthands(m)
	out := anchorOption{}
	for _, p := range anchorOptionProps {
		if v, ok := m[p]; ok {
			out[p] = strings.TrimSpace(v)
		}
	}
	return out
}

var (
	anchorSwapBlock  = [][2]string{{"top", "bottom"}, {"start", "end"}, {"self-start", "self-end"}}
	anchorSwapInline = [][2]string{{"left", "right"}, {"start", "end"}, {"self-start", "self-end"}}
)

// swap exchanges the values of properties a and b (and their margins),
// with the anchor sides inside the moved values exchanged too.
func (o anchorOption) swap(a, b string, sides [][2]string) {
	va, vb := o[a], o[b]
	o[a], o[b] = swapAnchorSides(vb, sides), swapAnchorSides(va, sides)
	ma, mb := o["margin-"+a], o["margin-"+b]
	o["margin-"+a], o["margin-"+b] = mb, ma
}

// flipStart transposes the option: top ↔ left, bottom ↔ right.
func (o anchorOption) flipStart() {
	sides := [][2]string{{"top", "left"}, {"bottom", "right"}}
	t, l, b, r := o["top"], o["left"], o["bottom"], o["right"]
	o["top"], o["left"] = swapAnchorSides(l, sides), swapAnchorSides(t, sides)
	o["bottom"], o["right"] = swapAnchorSides(r, sides), swapAnchorSides(b, sides)
	mt, ml, mb, mr := o["margin-top"], o["margin-left"], o["margin-bottom"], o["margin-right"]
	o["margin-top"], o["margin-left"], o["margin-bottom"], o["margin-right"] = ml, mt, mr, mb
	o["justify-self"], o["align-self"] = o["align-self"], o["justify-self"]
}

// swapAnchorSides exchanges the side keywords in v's anchor() calls.
func swapAnchorSides(v string, pairs [][2]string) string {
	low := strings.ToLower(v)
	var b strings.Builder
	last := 0
	for from := 0; ; {
		s, end, ok := findAnchorFn(low, from)
		if !ok {
			break
		}
		args := splitTopLevelCommas(low[s+7 : end-1])
		fields := strings.Fields(args[0])
		for i, f := range fields {
			for _, p := range pairs {
				switch f {
				case p[0]:
					fields[i] = p[1]
				case p[1]:
					fields[i] = p[0]
				}
			}
		}
		args[0] = strings.Join(fields, " ")
		if len(args) > 1 {
			args[1] = swapAnchorSides(args[1], pairs)
		}
		b.WriteString(v[last:s])
		b.WriteString("anchor(" + strings.Join(args, ",") + ")")
		last, from = end, end
	}
	b.WriteString(v[last:])
	return b.String()
}

// anchorOptionPos is pos with an option's insets resolved against the
// anchors in cb's coordinates. Margins an option changes from base shift
// the insets on their side (resolvedIn adds the box's own margins).
func (e *El) anchorOptionPos(pos qui.AbsolutePosition, cb qui.Rect, opt, base anchorOption) (qui.AbsolutePosition, bool) {
	cs := e.lastCS
	fs := cs.FontSize
	pos.Anchor = 0
	pos.Top, pos.Right, pos.Bottom, pos.Left = 0, 0, 0, 0
	pos.TopPct, pos.RightPct, pos.BottomPct, pos.LeftPct = 0, 0, 0, 0
	bits := [4]qui.AnchorSide{qui.AnchorTop, qui.AnchorRight, qui.AnchorBottom, qui.AnchorLeft}
	fields := [4]*float32{&pos.Top, &pos.Right, &pos.Bottom, &pos.Left}
	for i, p := range insetProps {
		v := opt[p]
		if v == "" || strings.EqualFold(v, "auto") {
			continue
		}
		vertical := i%2 == 0
		ref := cb.W
		if vertical {
			ref = cb.H
		}
		s, ok := e.substituteAnchors(v, p, cb)
		if !ok {
			continue // invalid at computed-value time: auto
		}
		px, ok := parseLength(s, fs, ref)
		if !ok {
			continue
		}
		mo, _ := parseLength(opt["margin-"+p], fs, cb.W)
		mb, _ := parseLength(base["margin-"+p], fs, cb.W)
		*fields[i] = px + mo - mb
		pos.Anchor |= bits[i]
	}
	// anchor-center: centered on the anchor where both insets are auto.
	cx := strings.EqualFold(opt["justify-self"], "anchor-center")
	cy := strings.EqualFold(opt["align-self"], "anchor-center")
	if cx || cy {
		a, ok := e.anchorRect("", cb)
		if ok {
			r := qui.AbsoluteRectWith(e, pos, cb, qui.Point{X: cb.X, Y: cb.Y})
			if cx && pos.Anchor&(qui.AnchorLeft|qui.AnchorRight) == 0 {
				pos.Left = a.X + a.W/2 - r.W/2 - cb.X
				pos.Anchor |= qui.AnchorLeft
				pos.JustifySelf = qui.SelfAlignNormal
			}
			if cy && pos.Anchor&(qui.AnchorTop|qui.AnchorBottom) == 0 {
				pos.Top = a.Y + a.H/2 - r.H/2 - cb.Y
				pos.Anchor |= qui.AnchorTop
				pos.AlignSelf = qui.SelfAlignNormal
			}
		}
	}
	return pos, true
}

// substituteAnchors replaces each anchor() in the value of inset property
// prop with its length (or its fallback); ok is false when one resolves to
// nothing — the declaration is then invalid at computed-value time.
func (e *El) substituteAnchors(v, prop string, cb qui.Rect) (string, bool) {
	low := strings.ToLower(v)
	var b strings.Builder
	last := 0
	for from := 0; ; {
		s, end, ok := findAnchorFn(low, from)
		if !ok {
			break
		}
		args := splitTopLevelCommas(low[s+7 : end-1])
		repl, ok := e.anchorValue(strings.TrimSpace(args[0]), prop, cb)
		if !ok {
			if len(args) < 2 {
				return "", false
			}
			fb, ok := e.substituteAnchors(strings.TrimSpace(strings.Join(args[1:], ",")), prop, cb)
			if !ok {
				return "", false
			}
			repl = fb
		}
		b.WriteString(low[last:s])
		b.WriteString(repl)
		last, from = end, end
	}
	b.WriteString(low[last:])
	return b.String(), true
}

// anchorValue resolves the arguments of one anchor() call — [<name>]
// <side> — used in inset property prop, to a length.
func (e *El) anchorValue(spec, prop string, cb qui.Rect) (string, bool) {
	name, side := "", ""
	for _, f := range strings.Fields(spec) {
		if strings.HasPrefix(f, "--") {
			name = f
		} else {
			side = f
		}
	}
	vertical := prop == "top" || prop == "bottom"
	rtl := e.lastCS != nil && e.lastCS.ParentDirection == "rtl"
	var frac float32
	switch side {
	case "top":
		if !vertical {
			return "", false
		}
		frac = 0
	case "bottom":
		if !vertical {
			return "", false
		}
		frac = 1
	case "left":
		if vertical {
			return "", false
		}
		frac = 0
	case "right":
		if vertical {
			return "", false
		}
		frac = 1
	case "center":
		frac = 0.5
	case "start", "self-start":
		frac = 0
		if !vertical && rtl {
			frac = 1
		}
	case "end", "self-end":
		frac = 1
		if !vertical && rtl {
			frac = 0
		}
	case "inside", "outside":
		frac = 0
		if prop == "bottom" || prop == "right" {
			frac = 1
		}
		if side == "outside" {
			frac = 1 - frac
		}
	default:
		f, ok := parsePercentFraction(side)
		if !ok {
			return "", false
		}
		frac = f
	}
	a, ok := e.anchorRect(name, cb)
	if !ok {
		return "", false
	}
	var px float32
	switch prop {
	case "top":
		px = a.Y + frac*a.H - cb.Y
	case "bottom":
		px = cb.Y + cb.H - (a.Y + frac*a.H)
	case "left":
		px = a.X + frac*a.W - cb.X
	case "right":
		px = cb.X + cb.W - (a.X + frac*a.W)
	}
	return formatPx(px), true
}

func formatPx(v float32) string {
	return strconv.FormatFloat(float64(v), 'f', -1, 32) + "px"
}

// anchorRect is the border box of the anchor named name (the default
// anchor, position-anchor, for "") in e's layout coordinates.
func (e *El) anchorRect(name string, cb qui.Rect) (qui.Rect, bool) {
	if name == "" && e.lastCS != nil && e.lastCS.anchor != nil {
		name = e.lastCS.anchor.position
	}
	if name == "" || e.engine == nil {
		return qui.Rect{}, false
	}
	a := e.engine.anchorElement(name, e)
	if a == nil {
		return qui.Rect{}, false
	}
	return qui.RectBetween(a, e, a.Bounds()), true
}

// anchorElement is the element whose anchor-name includes name that box
// may anchor to: the last one in tree order that is neither box nor one
// of its descendants and has a box.
func (eng *StyleEngine) anchorElement(name string, box *El) *El {
	idx := eng.anchorIndex()
	els := idx[name]
	for i := len(els) - 1; i >= 0; i-- {
		a := els[i]
		if a == box || a.lastCS == nil || a.lastCS.Display == "none" || !a.attachedTo(eng.root) {
			continue
		}
		inside := false
		for p := a.elParent; p != nil; p = p.elParent {
			if p == box {
				inside = true
				break
			}
		}
		if !inside {
			return a
		}
	}
	return nil
}

// attachedTo reports whether root is e or an ancestor of e.
func (e *El) attachedTo(root *El) bool {
	for p := e; p != nil; p = p.elParent {
		if p == root {
			return true
		}
	}
	return false
}

// anchorIndex maps each anchor-name to its elements in tree order, built
// once per style generation.
func (eng *StyleEngine) anchorIndex() map[string][]*El {
	if eng.anchorIdx != nil && eng.anchorIdxGen == eng.styleGen {
		return eng.anchorIdx
	}
	idx := map[string][]*El{}
	var walk func(e *El, depth int)
	walk = func(e *El, depth int) {
		if e.lastCS != nil && e.lastCS.anchor != nil {
			for _, n := range e.lastCS.anchor.names {
				idx[n] = append(idx[n], e)
			}
		}
		if depth > 512 {
			return
		}
		for _, k := range e.renderKids() {
			if ke, ok := k.(*El); ok && !ke.isTextSeg() {
				walk(ke, depth+1)
			}
		}
	}
	if eng.root != nil {
		walk(eng.root, 0)
	}
	eng.anchorIdx, eng.anchorIdxGen = idx, eng.styleGen
	return idx
}
