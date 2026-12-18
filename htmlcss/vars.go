package htmlcss

import (
	"strconv"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// CSS custom properties (--x) + var() resolution. Custom properties
// cascade like any declaration and INHERIT down the tree; var(--x,
// fallback) references are substituted into other property values after
// the cascade picks winners but before interpret reads them.

// maxVarExpansion caps a custom property's substituted length: chained
// `--b: var(--a) var(--a)` doubles per link, so a few dozen links would
// otherwise build gigabytes. Over the cap the property is invalid.
const maxVarExpansion = 64 << 10

// buildCustomProps computes this node's inherited-then-overridden custom
// property table from the parent's table plus any `--x` declarations in
// the (post-cascade) merged map m. var() inside custom-prop values is
// itself resolved, so `--a: var(--b)` works. A property in a reference
// cycle (or over maxVarExpansion) is invalid and left out of the table,
// so a var() naming it falls back — as in CSS.
//
// The tables are never written once built, so an element that declares no
// custom property shares its parent's (a page styled through a few dozen
// tokens on its root would otherwise copy them into every element).
// varResolver only writes into the fresh table built here.
func buildCustomProps(parent *ComputedStyle, m map[string]string) *propTable {
	props, _ := buildCustomPropTable(parent, m)
	return props
}

// propTable is a node's custom-property table: what it sets (or removes)
// as a layer over its parent's table, shared, never written once built —
// Blink's StyleInheritedVariables keep a shared root the same way. A page
// that sets a few hundred tokens on every element (Tailwind's
// `*, ::before, ::after { --tw-…: … }`) would otherwise copy the whole
// table into every node.
type propTable struct {
	parent *propTable
	own    map[string]string
	gone   map[string]bool // removed at this layer (initial, invalid)
	depth  int
}

// maxPropDepth bounds lookups: a deeper layer is flattened.
const maxPropDepth = 8

func (t *propTable) get(k string) (string, bool) {
	for ; t != nil; t = t.parent {
		if v, ok := t.own[k]; ok {
			return v, true
		}
		if t.gone[k] {
			return "", false
		}
	}
	return "", false
}

// flat returns the merged table (a fresh map).
func (t *propTable) flat() map[string]string {
	out := map[string]string{}
	var walk func(t *propTable)
	walk = func(t *propTable) {
		if t == nil {
			return
		}
		walk(t.parent)
		for k := range t.gone {
			delete(out, k)
		}
		for k, v := range t.own {
			out[k] = v
		}
	}
	walk(t)
	return out
}

// propTableOf builds a one-layer table from a map.
func propTableOf(m map[string]string) *propTable {
	if m == nil {
		return nil
	}
	return &propTable{own: m}
}

// layer finishes a layer built over parent: shared as-is when it changes
// nothing, flattened when the chain grows too deep.
func (t *propTable) layer() *propTable {
	if len(t.own) == 0 && len(t.gone) == 0 {
		return t.parent
	}
	if t.parent != nil {
		t.depth = t.parent.depth + 1
	}
	if t.depth > maxPropDepth {
		return &propTable{own: t.flat()}
	}
	return t
}

func propTablesEqual(a, b *propTable) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	// Tables share their ancestry (a child's table is a layer over its
	// parent's): only keys some layer above the closest common ancestor
	// sets or removes can differ. Flattening both — hundreds of Tailwind
	// variables per element, for every element a restyle compares — made
	// this the hottest part of restyling. No maps are built here: a key
	// set by both sides is looked up twice instead (YouTube's restyles
	// spent a third of their load in the key sets' map writes).
	common := commonPropAncestor(a, b)
	for _, t := range [2]*propTable{a, b} {
		for ; t != nil && t != common; t = t.parent {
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
	}
	return true
}

// propSame: a and b give key k the same value (or both lack it).
func propSame(a, b *propTable, k string) bool {
	va, oka := a.get(k)
	vb, okb := b.get(k)
	return oka == okb && va == vb
}

// commonPropAncestor is the closest table both a and b are layered over
// (nil when none). Chains are at most maxPropDepth+1 long.
func commonPropAncestor(a, b *propTable) *propTable {
	var buf [maxPropDepth + 2]*propTable
	chain := buf[:0]
	for t := a; t != nil; t = t.parent {
		chain = append(chain, t)
	}
	for t := b; t != nil; t = t.parent {
		for _, c := range chain {
			if c == t {
				return t
			}
		}
	}
	return nil
}

func buildCustomPropTable(parent *ComputedStyle, m map[string]string, reverts ...map[string]string) (*propTable, *byte) {
	own := false
	for k := range m {
		if strings.HasPrefix(k, "--") {
			own = true
			break
		}
	}
	var base *propTable
	if parent != nil {
		base = parent.customProps
	}
	if base != nil && (!own || sameCustomProps(base, m)) {
		return base, parent.customPropsID
	}
	t := &propTable{parent: base, own: map[string]string{}, gone: map[string]bool{}}
	r := varResolver{done: t.own, base: base, gone: t.gone, raw: map[string]string{}, parent: base}
	if len(reverts) > 0 {
		r.reverts = reverts[0]
	}
	for k, v := range m {
		if strings.HasPrefix(k, "--") {
			if v == "initial" {
				t.gone[k] = true
				continue
			}
			if v == "inherit" || v == "unset" {
				continue
			}
			if hasSubstitution(v) {
				r.raw[k] = v
				t.gone[k] = true // until it resolves
			} else {
				t.own[k] = v
			}
		}
	}
	for k := range r.raw {
		r.resolveProp(k) // stores into t.own or leaves it out
	}
	for k := range t.own {
		delete(t.gone, k)
	}
	if !own {
		return base, new(byte)
	}
	return t.layer(), new(byte)
}

// resolveMapVars returns a copy of m with var() substituted in every
// non-custom property value, using the supplied custom-prop table. A
// value whose var() can't be resolved (unset with no fallback) is invalid
// at computed-value time and dropped, so the property inherits or takes
// its initial value instead of reaching interpret as literal `var(...)`.
func resolveMapVars(m map[string]string, props *propTable) map[string]string {
	out := make(map[string]string, len(m))
	r := varResolver{done: map[string]string{}, base: props}
	for k, v := range m {
		if strings.HasPrefix(k, "--") {
			continue // custom props aren't consumed as normal properties
		}
		if hasSubstitution(v) {
			// A value that does not match the property's grammar once
			// substituted is invalid at computed-value time: the property
			// computes as unset — absent here (css-variables-1 §3.1).
			var sub string
			var ok bool
			if strings.HasPrefix(v, pendingSide) {
				sub, ok = resolvePendingSide(v, &r)
			} else {
				sub, ok = r.substitute(v)
			}
			if ok && validDeclaration(k, sub) {
				out[k] = sub
			}
		} else {
			out[k] = v
		}
	}
	return out
}

// varResolver resolves custom properties on demand. done holds resolved
// values (and receives newly resolved ones); raw holds this node's own
// declarations still containing var(); visiting detects cycles.
type varResolver struct {
	done    map[string]string
	base    *propTable      // resolved values inherited from above (read only)
	gone    map[string]bool // set to initial or unresolved here: not inherited
	raw     map[string]string
	stack   []string // custom properties being substituted (the guards)
	cyclic  map[string]bool
	invalid map[string]bool

	parent  *propTable        // the parent's custom properties (inherit)
	reverts map[string]string // customRevertKey → rolled-back value
}

// resolveProp returns the resolved value of custom property name, or
// false when it is unset or invalid (a cycle member, or too long).
//
// Cycles follow css-values-5 §7.3 (substitution contexts): meeting a
// property already being substituted marks every property on the guard
// stack from it onward as cyclic, and a cyclic property is invalid at
// computed-value time even if a fallback let its own substitution finish
// (`--a: var(--a, red)` is invalid, not red).
func (r *varResolver) resolveProp(name string) (string, bool) {
	if v, ok := r.done[name]; ok {
		return v, true
	}
	raw, ok := r.raw[name]
	if !ok {
		if !r.gone[name] {
			return r.base.get(name)
		}
		return "", false
	}
	if r.invalid[name] {
		return "", false // known-bad
	}
	for i, g := range r.stack {
		if g == name {
			if r.cyclic == nil {
				r.cyclic = map[string]bool{}
			}
			for _, p := range r.stack[i:] {
				r.cyclic[p] = true
			}
			return "", false
		}
	}
	r.stack = append(r.stack, name)
	v, ok := r.substitute(raw)
	if ok {
		v, ok = r.wideKeyword(name, v)
	}
	if enc, reg := r.reverts[registeredKey(name)]; reg {
		// A registered property whose substituted value misses its syntax
		// is invalid at computed-value time: unset — the parent's value
		// when it inherits, else its initial value.
		def := decodeRegistration(enc)
		if ps := def.registeredSyntax(); !ok || !ps.matches(v) {
			v, ok = def.Initial, def.Initial != ""
			if pv, has := r.parent.get(name); def.Inherited && has {
				v, ok = pv, true
			}
		} else {
			v = ps.zeroLengths(v)
		}
	}
	r.stack = r.stack[:len(r.stack)-1]
	if !ok || r.cyclic[name] {
		if r.invalid == nil {
			r.invalid = map[string]bool{}
		}
		r.invalid[name] = true
		return "", false
	}
	r.done[name] = v
	return v, true
}

// wideKeyword applies a CSS-wide keyword that is a custom property's whole
// value after substitution as if it had been specified (css-variables-2
// §2, Blink StyleCascade::ResolveSubstitutions): initial is the
// guaranteed-invalid value, inherit and unset the parent's value, and the
// revert keywords roll the cascade back.
func (r *varResolver) wideKeyword(name, v string) (string, bool) {
	for range 8 {
		kw := cssWideKeyword(v)
		switch kw {
		case "":
			return v, true
		case "initial":
			return "", false
		case "inherit", "unset":
			pv, ok := r.parent.get(name)
			return pv, ok
		}
		back, ok := r.reverts[customRevertKey(kw, name)]
		if !ok || back == revertedAway {
			pv, ok := r.parent.get(name)
			return pv, ok
		}
		if hasSubstitution(back) {
			sub, ok := r.substitute(back)
			if !ok {
				return "", false
			}
			back = sub
		}
		v = back
	}
	return "", false
}

// hasSubstitution reports whether a value holds an arbitrary substitution
// function qui resolves at computed-value time: var() or env().
func hasSubstitution(v string) bool {
	if strings.Contains(v, "var(") || strings.Contains(v, "env(") {
		return true
	}
	// Function names are ASCII case-insensitive (VAR(--x)).
	if strings.ContainsAny(v, "VvEe") && strings.ContainsRune(v, '(') {
		l := strings.ToLower(v)
		return strings.Contains(l, "var(") || strings.Contains(l, "env(")
	}
	return false
}

// isIdentByte reports whether c can continue a CSS identifier (css-syntax-3
// §4.2 ident code point, by byte; non-ASCII counts).
func isIdentByte(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// uaEnvironment is the UA-defined environment variables (css-env-1 §2),
// with the values a desktop window without a notch, an on-screen keyboard
// or a folding screen has — the set and defaults Blink starts every
// document with (style_environment_variables.cc).
var uaEnvironment = map[string]string{
	"safe-area-inset-top": "0px", "safe-area-inset-right": "0px",
	"safe-area-inset-bottom": "0px", "safe-area-inset-left": "0px",
	"safe-area-max-inset-top": "0px", "safe-area-max-inset-right": "0px",
	"safe-area-max-inset-bottom": "0px", "safe-area-max-inset-left": "0px",
	"keyboard-inset-top": "0px", "keyboard-inset-right": "0px",
	"keyboard-inset-bottom": "0px", "keyboard-inset-left": "0px",
	"keyboard-inset-width": "0px", "keyboard-inset-height": "0px",
	"preferred-text-scale": "1",
}

// substitute replaces every var(--name[, fallback]) and env(name[,
// fallback]) in value. It fails when a reference is unresolvable with no
// (valid) fallback, or the result grows past maxVarExpansion.
//
// Substitution works on css-syntax-3 component values (css-variables-1
// §3, css-values-5 §3): only var() / env() function tokens (ASCII
// case-insensitive) are replaced — not "var(" inside a string or a url —
// and a substituted value never merges with the token next to it
// (`var(--n)px` stays a number then an ident: a space keeps them apart in
// the text the value code reads).
func (r *varResolver) substitute(value string) (string, bool) {
	if !hasSubstitution(value) {
		return value, true
	}
	p := csssyntax.NewParser(value, nil)
	vs := p.ParseComponentValues()
	var b strings.Builder
	if !r.substituteList(p.Source(), vs, 0, len(p.Source()), &b) {
		return "", false
	}
	return strings.TrimSpace(b.String()), true
}

// substituteList writes src[from:to], whose component values are vs,
// with their substitution functions replaced.
func (r *varResolver) substituteList(src string, vs []csssyntax.ComponentValue, from, to int, b *strings.Builder) bool {
	at := from
	for k := range vs {
		cv := &vs[k]
		if !containsSubstitution(cv) {
			continue
		}
		start, end := int(cv.Start), int(cv.End)
		b.WriteString(src[at:start])
		if cv.IsFunction("var") || cv.IsFunction("env") {
			repl, ok := r.substituteFunction(src, cv)
			if !ok {
				return false
			}
			repl = strings.TrimSpace(repl)
			if repl != "" && b.Len() > 0 && mergesAcross(b.String()[b.Len()-1], repl[0]) {
				b.WriteByte(' ')
			}
			b.WriteString(repl)
			if repl != "" && end < len(src) && end < to && mergesAcross(repl[len(repl)-1], src[end]) {
				b.WriteByte(' ')
			}
		} else {
			// A function or block holding a substitution: keep its
			// opening and closing text, substitute inside.
			inStart, inEnd := end-1, end-1
			if len(cv.Children) > 0 {
				inStart = int(cv.Children[0].Start)
				inEnd = int(cv.Children[len(cv.Children)-1].End)
			} else if open := strings.IndexByte(src[start:end], '('); open >= 0 {
				inStart = start + open + 1
			}
			if cv.Flags&csssyntax.FlagUnclosed != 0 {
				inEnd = end
			}
			b.WriteString(src[start:inStart])
			if !r.substituteList(src, cv.Children, inStart, inEnd, b) {
				return false
			}
			b.WriteString(src[inEnd:end])
		}
		if b.Len() > maxVarExpansion {
			return false
		}
		at = end
	}
	b.WriteString(src[at:to])
	return true
}

// substituteFunction resolves one var() / env() function.
func (r *varResolver) substituteFunction(src string, cv *csssyntax.ComponentValue) (string, bool) {
	args := cv.Children
	i := 0
	for i < len(args) && args[i].Type == csssyntax.Whitespace {
		i++
	}
	if i == len(args) {
		return "", false
	}
	var name string
	switch {
	case args[i].Type == csssyntax.Ident:
		name = args[i].Value
	case args[i].IsFunction("ident"):
		// css-values-5 §ident(): the name may be built with ident().
		n, ok := identFunction(&args[i])
		if !ok {
			return "", false
		}
		name = n
	default:
		return "", false
	}
	// The fallback is everything after the first top-level comma
	// (css-variables-1 §3: it may itself hold commas and var()).
	comma := -1
	for k := i + 1; k < len(args); k++ {
		if args[k].Type == csssyntax.Comma {
			comma = k
			break
		}
		if args[k].Type != csssyntax.Whitespace && cv.IsFunction("var") {
			return "", false // var( --name junk ): invalid
		}
	}
	var repl string
	var ok bool
	if cv.IsFunction("env") {
		// css-env-1 §3: a UA-defined name (no index arguments) takes its
		// value; anything else falls back, or is invalid.
		repl, ok = uaEnvironment[name]
	} else {
		repl, ok = r.resolveProp(name)
	}
	if ok {
		return repl, true
	}
	if comma < 0 {
		return "", false
	}
	fbStart := int(args[comma].End)
	fbEnd := int(cv.End) - 1
	if cv.Flags&csssyntax.FlagUnclosed != 0 {
		fbEnd = int(cv.End)
	}
	if fbEnd < fbStart {
		fbEnd = fbStart
	}
	fb := src[fbStart:fbEnd]
	if !hasSubstitution(fb) {
		return fb, true
	}
	return r.substitute(fb)
}

// containsSubstitution reports whether cv is, or holds, a var() / env().
func containsSubstitution(cv *csssyntax.ComponentValue) bool {
	if cv.IsFunction("var") || cv.IsFunction("env") {
		return true
	}
	for k := range cv.Children {
		if containsSubstitution(&cv.Children[k]) {
			return true
		}
	}
	return false
}

// mergesAcross reports whether two characters written next to each other
// could join into one token (identifier / number characters, %, #, .).
func mergesAcross(a, c byte) bool {
	cont := func(x byte) bool { return isIdentByte(x) || x == '%' || x == '.' }
	return cont(a) && (cont(c) || c == '(')
}

// splitVarArgs splits `--name, fallback...` at the first top-level comma.
// The fallback (which may itself contain commas / var()) is returned whole.
func splitVarArgs(inner string) (name, fallback string) {
	parts := splitTopLevel(inner, ',')
	if len(parts) == 0 {
		return "", ""
	}
	name = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		fallback = strings.TrimSpace(strings.Join(parts[1:], ","))
	}
	return name, fallback
}

// sameCustomProps reports whether every custom property m declares already
// has that exact value in the inherited table. Universal resets such as
// Tailwind's `*, ::before, ::after { --tw-…: … }` redeclare the same values
// on every element; sharing the parent's (read-only) table then avoids a
// full copy per element. A value containing var() is resolved per element,
// so it never counts as the same.
func sameCustomProps(inherited *propTable, m map[string]string) bool {
	for k, v := range m {
		if !strings.HasPrefix(k, "--") {
			continue
		}
		if hasSubstitution(v) {
			return false
		}
		if pv, ok := inherited.get(k); !ok || pv != v {
			return false
		}
	}
	return true
}

// identFunction evaluates ident( <ident-arg>+ ), <ident-arg> = <string> |
// <integer> | <ident> (css-values-5): the arguments concatenated into one
// identifier.
func identFunction(cv *csssyntax.ComponentValue) (string, bool) {
	var b strings.Builder
	n := 0
	for k := range cv.Children {
		a := &cv.Children[k]
		switch a.Type {
		case csssyntax.Whitespace:
			continue
		case csssyntax.String, csssyntax.Ident:
			b.WriteString(a.Value)
		case csssyntax.Number:
			if !a.IsInteger() {
				return "", false
			}
			b.WriteString(strconv.FormatInt(int64(a.Num), 10))
		default:
			return "", false
		}
		n++
	}
	return b.String(), n > 0
}
