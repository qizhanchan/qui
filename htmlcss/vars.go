package htmlcss

import "strings"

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
func buildCustomProps(parent *ComputedStyle, m map[string]string) map[string]string {
	props, _ := buildCustomPropTable(parent, m)
	return props
}

func buildCustomPropTable(parent *ComputedStyle, m map[string]string) (map[string]string, *byte) {
	own := false
	for k := range m {
		if strings.HasPrefix(k, "--") {
			own = true
			break
		}
	}
	if parent != nil && parent.customProps != nil && (!own || sameCustomProps(parent.customProps, m)) {
		return parent.customProps, parent.customPropsID
	}
	props := map[string]string{}
	if parent != nil {
		// Inherited values were resolved on the parent: no var() left.
		for k, v := range parent.customProps {
			props[k] = v
		}
	}
	r := varResolver{done: props, raw: map[string]string{}}
	for k, v := range m {
		if strings.HasPrefix(k, "--") {
			if v == "initial" {
				delete(props, k)
				continue
			}
			if v == "inherit" || v == "unset" {
				continue
			}
			if hasSubstitution(v) {
				r.raw[k] = v
				delete(props, k)
			} else {
				props[k] = v
			}
		}
	}
	for k := range r.raw {
		r.resolveProp(k) // stores into props (r.done) or leaves it out
	}
	return props, new(byte)
}

// resolveMapVars returns a copy of m with var() substituted in every
// non-custom property value, using the supplied custom-prop table. A
// value whose var() can't be resolved (unset with no fallback) is invalid
// at computed-value time and dropped, so the property inherits or takes
// its initial value instead of reaching interpret as literal `var(...)`.
func resolveMapVars(m, props map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	r := varResolver{done: props}
	for k, v := range m {
		if strings.HasPrefix(k, "--") {
			continue // custom props aren't consumed as normal properties
		}
		if hasSubstitution(v) {
			if sub, ok := r.substitute(v); ok {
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
	raw     map[string]string
	stack   []string // custom properties being substituted (the guards)
	cyclic  map[string]bool
	invalid map[string]bool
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
	if !ok || r.invalid[name] {
		return "", false // unset or known-bad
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

// hasSubstitution reports whether a value holds an arbitrary substitution
// function qui resolves at computed-value time: var() or env().
func hasSubstitution(v string) bool {
	return strings.Contains(v, "var(") || strings.Contains(v, "env(")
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
func (r *varResolver) substitute(value string) (string, bool) {
	if !hasSubstitution(value) {
		return value, true
	}
	var b strings.Builder
	for i := 0; i < len(value); {
		isVar := strings.HasPrefix(value[i:], "var(")
		isEnv := !isVar && strings.HasPrefix(value[i:], "env(") && (i == 0 || !isIdentByte(value[i-1]))
		if !isVar && !isEnv {
			b.WriteByte(value[i])
			i++
			continue
		}
		j := i + 4
		pd := 1
		for j < len(value) {
			switch value[j] {
			case '(':
				pd++
			case ')':
				pd--
			}
			if pd == 0 {
				break
			}
			j++
		}
		inner := value[i+4 : j]
		name, fallback := splitVarArgs(inner) // between '(' and ')'
		var repl string
		var ok bool
		if isEnv {
			// css-env-1 §3: a UA-defined name (no index arguments) takes
			// its value; anything else falls back, or is invalid.
			repl, ok = uaEnvironment[strings.TrimSpace(name)]
		} else {
			repl, ok = r.resolveProp(strings.TrimSpace(name))
		}
		if !ok {
			if fallback == "" && len(splitTopLevel(inner, ',')) < 2 {
				return "", false
			}
			if repl, ok = r.substitute(fallback); !ok {
				return "", false
			}
		}
		b.WriteString(strings.TrimSpace(repl))
		if b.Len() > maxVarExpansion {
			return "", false
		}
		if j < len(value) {
			i = j + 1 // skip past ')'
		} else {
			i = j
		}
	}
	return b.String(), true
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
func sameCustomProps(inherited, m map[string]string) bool {
	for k, v := range m {
		if !strings.HasPrefix(k, "--") {
			continue
		}
		if hasSubstitution(v) {
			return false
		}
		if pv, ok := inherited[k]; !ok || pv != v {
			return false
		}
	}
	return true
}
