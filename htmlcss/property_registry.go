package htmlcss

import (
	"strings"
	"sync"

	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Registered custom properties (css-properties-values-api-1, Blink's
// PropertyRegistry): @property rules and CSS.registerProperty() give a
// custom property a syntax, an inheritance flag and an initial value. A
// declared value that does not match the syntax after substitution is
// invalid at computed-value time (inherits or takes the initial value),
// and lengths in a matching value compute to px.

// propertySyntax is a parsed syntax descriptor (§5.1): the universal
// syntax "*", or a grammar of data type names and identifiers.
type propertySyntax struct {
	universal bool
	grammar   *cssprops.Node
	lengthy   bool // a component can hold a length (its lengths compute to px)
	numeric   bool // a <number> / <integer> component (a bare 0 stays a number)
}

// supportedSyntaxTypes are the §5.1 supported syntax component names.
var supportedSyntaxTypes = map[string]bool{
	"angle": true, "color": true, "custom-ident": true, "image": true,
	"integer": true, "length": true, "length-percentage": true, "number": true,
	"percentage": true, "resolution": true, "string": true, "time": true,
	"transform-function": true, "transform-list": true, "url": true,
}

var syntaxCache sync.Map // string → *propertySyntax (nil: invalid)

// parsePropertySyntax parses a syntax string (§5.4 consume a syntax
// definition).
func parsePropertySyntax(s string) (*propertySyntax, bool) {
	if v, ok := syntaxCache.Load(s); ok {
		ps, _ := v.(*propertySyntax)
		return ps, ps != nil
	}
	ps := parseSyntaxUncached(s)
	syntaxCache.Store(s, ps)
	return ps, ps != nil
}

func parseSyntaxUncached(s string) *propertySyntax {
	s = strings.Trim(s, " \t\n\r\f")
	if s == "" {
		return nil
	}
	if s == "*" {
		return &propertySyntax{universal: true}
	}
	var parts []string
	lengthy, numeric := false, false
	for _, comp := range strings.Split(s, "|") {
		comp = strings.Trim(comp, " \t\n\r\f")
		if comp == "" {
			return nil
		}
		mult := ""
		if last := comp[len(comp)-1]; last == '+' || last == '#' {
			mult, comp = string(last), comp[:len(comp)-1]
		}
		if strings.HasPrefix(comp, "<") {
			name, ok := strings.CutSuffix(comp[1:], ">")
			if !ok || !supportedSyntaxTypes[name] {
				return nil
			}
			switch name {
			case "transform-list":
				// <transform-list> is <transform-function>+ and takes no
				// multiplier of its own.
				if mult != "" {
					return nil
				}
				parts = append(parts, "<transform-function>+")
				continue
			case "length", "length-percentage", "transform-function":
				lengthy = true
			case "number", "integer":
				numeric = true
			}
			parts = append(parts, "<"+name+">"+mult)
			continue
		}
		// An identifier: a <custom-ident> naming a keyword, not a
		// CSS-wide keyword or "default" (§5.1).
		if !isPlainIdent(comp) || cssWideKeyword(comp) != "" || strings.EqualFold(comp, "default") {
			return nil
		}
		parts = append(parts, comp+mult)
	}
	g, err := cssprops.ParseGrammar(strings.Join(parts, " | "))
	if err != nil {
		return nil
	}
	return &propertySyntax{grammar: g, lengthy: lengthy, numeric: numeric}
}

// zeroLengths computes the unitless zeros of a registered length value to
// 0px (a <length>'s computed value is an absolute length, so `0` as
// `--w: 0` or `initial-value: 0` substitutes as 0px — calc(1px +
// var(--w)) stays valid). Values of a syntax with a <number> component
// keep their zeros.
func (ps *propertySyntax) zeroLengths(v string) string {
	if ps == nil || !ps.lengthy || ps.numeric || !strings.Contains(v, "0") {
		return v
	}
	fs := fieldsTopLevel(v)
	changed := false
	for i, f := range fs {
		for _, z := range []string{"0", "+0", "-0", "0.0", "0,"} {
			if f == z {
				fs[i] = strings.Replace(f, strings.TrimSuffix(z, ","), "0px", 1)
				changed = true
				break
			}
		}
	}
	if !changed {
		return v
	}
	return strings.Join(fs, " ")
}

// isPlainIdent reports whether s is a single <ident-token>.
func isPlainIdent(s string) bool {
	vs := csssyntax.ParseComponentValues(s)
	return len(vs) == 1 && vs[0].Type == csssyntax.Ident
}

// matches reports whether a (substituted) value matches the syntax.
func (ps *propertySyntax) matches(v string) bool {
	if ps == nil || ps.universal {
		return true
	}
	ok, err := cssprops.MatchGrammar(ps.grammar, cssprops.ParseComponentList(v))
	return err == nil && ok
}

// computationallyIndependent reports whether an initial value can be
// computed without an element (§3.1.1): no relative lengths, no
// substitution functions.
func computationallyIndependent(v string) bool {
	if hasSubstitution(v) || strings.Contains(strings.ToLower(v), "attr(") {
		return false
	}
	independent := true
	var walk func(vs []csssyntax.ComponentValue)
	walk = func(vs []csssyntax.ComponentValue) {
		for i := range vs {
			if vs[i].Type == csssyntax.Dimension {
				if _, rel := unitGroup(vs[i].Unit()); rel {
					independent = false
				}
			}
			walk(vs[i].Children)
		}
	}
	walk(csssyntax.ParseComponentValues(v))
	return independent
}

// registerPropertyRule validates an @property rule's descriptors (§3):
// syntax and inherits are required, initial-value is required unless the
// syntax is universal, and must then parse against the syntax and be
// computationally independent.
func registerPropertyRule(syntax, inherits, initial string, hasInitial bool) (PropertyDef, bool) {
	ps, ok := parsePropertySyntax(syntax)
	if !ok {
		return PropertyDef{}, false
	}
	var def PropertyDef
	switch inherits {
	case "true":
		def.Inherited = true
	case "false":
	default:
		return PropertyDef{}, false
	}
	def.Syntax = syntax
	if !ps.universal {
		if !hasInitial || !ps.matches(initial) || !computationallyIndependent(initial) {
			return PropertyDef{}, false
		}
	} else if hasInitial && !computationallyIndependent(initial) {
		return PropertyDef{}, false
	}
	def.Initial = ps.zeroLengths(initial)
	return def, true
}

// RegisterCustomProperty is CSS.registerProperty() for a document
// (css-properties-values-api-1 §4.1): name must be a custom property name
// not registered by script yet, and the definition valid as for @property.
// A script registration wins over @property rules.
func (e *StyleEngine) RegisterCustomProperty(name, syntax string, inherits bool, initial string, hasInitial bool) error {
	if !isDashedIdent(name) {
		return errSyntax("the name provided is not a valid custom property name")
	}
	if syntax == "" {
		syntax = "*"
	}
	inh := "false"
	if inherits {
		inh = "true"
	}
	def, ok := registerPropertyRule(syntax, inh, strings.TrimSpace(initial), hasInitial)
	if !ok {
		if _, ok := parsePropertySyntax(syntax); !ok {
			return errSyntax("the syntax provided is not a valid custom property syntax")
		}
		return errSyntax("the initial value provided does not parse for the given syntax")
	}
	if e.scriptProps == nil {
		e.scriptProps = map[string]PropertyDef{}
	}
	if _, dup := e.scriptProps[name]; dup {
		return errInvalidModification("the name provided has already been registered")
	}
	e.scriptProps[name] = def
	e.applyScriptProperties()
	e.Restyle()
	return nil
}

// RegisteredPropertyError is a CSS.registerProperty() failure; Name is the
// DOMException name ("SyntaxError", "InvalidModificationError").
type RegisteredPropertyError struct{ Name, Message string }

func (e *RegisteredPropertyError) Error() string { return e.Name + ": " + e.Message }

func errSyntax(msg string) error { return &RegisteredPropertyError{Name: "SyntaxError", Message: msg} }
func errInvalidModification(msg string) error {
	return &RegisteredPropertyError{Name: "InvalidModificationError", Message: msg}
}

func isDashedIdent(s string) bool {
	return strings.HasPrefix(s, "--") && len(s) > 2 && isPlainIdent(s)
}

// registeredCustom is the registration of a custom property: the
// document's (script, then @property), else a process-wide RegisterProperty
// of a dashed name.
func registeredCustom(props map[string]PropertyDef, name string) (PropertyDef, bool) {
	if def, ok := props[name]; ok {
		return def, true
	}
	registryMu.RLock()
	def, ok := propertyDefs[name]
	registryMu.RUnlock()
	return def, ok
}

// registeredSyntax is the parsed syntax of a registration (nil: universal).
func (d PropertyDef) registeredSyntax() *propertySyntax {
	if d.Syntax == "" || d.Syntax == "*" {
		return nil
	}
	ps, _ := parsePropertySyntax(d.Syntax)
	return ps
}

// applyScriptProperties copies the script registrations into the current
// stylesheet's registry, over its @property rules.
func (e *StyleEngine) applyScriptProperties() {
	if len(e.scriptProps) == 0 || e.sheet == nil {
		return
	}
	props := make(map[string]PropertyDef, len(e.sheet.Properties)+len(e.scriptProps))
	for k, v := range e.sheet.Properties {
		props[k] = v
	}
	for k, v := range e.scriptProps {
		props[k] = v
	}
	e.sheet.Properties = props
}

// registeredCustomProps is every registration that can apply in a
// document: its own, plus the process-wide ones of dashed names.
func registeredCustomProps(props map[string]PropertyDef) map[string]PropertyDef {
	registryMu.RLock()
	defer registryMu.RUnlock()
	global := false
	for name := range propertyDefs {
		if strings.HasPrefix(name, "--") {
			if _, own := props[name]; !own {
				global = true
				break
			}
		}
	}
	if !global {
		return props
	}
	out := make(map[string]PropertyDef, len(props)+len(propertyDefs))
	for name, def := range propertyDefs {
		if strings.HasPrefix(name, "--") {
			out[name] = def
		}
	}
	for name, def := range props {
		out[name] = def
	}
	return out
}

// registeredKey names the hidden cascaded entry carrying a declared
// registered property's registration into interpret (see
// customRevertKey).
func registeredKey(name string) string { return "\x00reg\x00" + name }

func encodeRegistration(d PropertyDef) string {
	inh := "0"
	if d.Inherited {
		inh = "1"
	}
	return inh + "\x00" + d.Syntax + "\x00" + d.Initial
}

func decodeRegistration(s string) PropertyDef {
	parts := strings.SplitN(s, "\x00", 3)
	if len(parts) != 3 {
		return PropertyDef{}
	}
	return PropertyDef{Inherited: parts[0] == "1", Syntax: parts[1], Initial: parts[2]}
}

// absolutizeRegistered rewrites the relative lengths of the declared
// registered properties in a custom property table (a copy when anything
// changes: tables are shared with descendants).
func absolutizeRegistered(props *propTable, hidden map[string]string, c *unitContext, em float32, vp viewportSize) (*propTable, bool) {
	var out map[string]string
	for k, enc := range hidden {
		name, ok := strings.CutPrefix(k, "\x00reg\x00")
		if !ok {
			continue
		}
		v, has := props.get(name)
		if !has {
			continue
		}
		ps := decodeRegistration(enc).registeredSyntax()
		if ps == nil || !ps.lengthy {
			continue
		}
		cc := *c
		cc.em, cc.vp, cc.cqW, cc.cqH = em, vp, vp[0], vp[1]
		nv := ps.zeroLengths(absolutizeLengths(v, unitsViewport|unitsContainer|unitsRem|unitsEm|unitsFont|unitsRootFont|unitsLh|unitsRlh, &cc))
		if nv == v {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = nv
	}
	if out == nil {
		return props, false
	}
	return (&propTable{parent: props, own: out}).layer(), true
}
