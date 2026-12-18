package cssprops

import (
	"errors"
	"strings"
)

// Status is the outcome of validating a declaration value.
type Status uint8

const (
	// Invalid: the declaration must be dropped at parse time
	// (css-syntax-3 §5.4.6, RFC 0006 §4 rule 2).
	Invalid Status = iota
	// Valid: the value matches the property grammar.
	Valid
	// CSSWide: the value is a CSS-wide keyword (css-values-4 §7.3).
	CSSWide
	// Pending: the value contains an arbitrary substitution function
	// (var(), env(), attr()); it is kept unparsed and re-validated after
	// substitution at computed-value time (css-variables-1 §3,
	// "pending-substitution value").
	Pending
)

func (s Status) String() string {
	return [...]string{"invalid", "valid", "css-wide", "pending-substitution"}[s]
}

var (
	// ErrUnknownProperty: no spec or Blink definition.
	ErrUnknownProperty = errors.New("cssprops: unknown property")
	// ErrNoGrammar: Blink knows the property but no spec module in the
	// table defines its grammar (SVG 2 properties, -webkit- legacy ones).
	ErrNoGrammar = errors.New("cssprops: property has no spec grammar")
	// ErrUnsupported: a spec property Chrome does not ship (absent from
	// Blink or behind a runtime flag that is off in stable builds).
	ErrUnsupported = errors.New("cssprops: property not supported by Chrome")
)

// Result describes a validated declaration value.
type Result struct {
	Status  Status
	Keyword string // the CSS-wide keyword, lowercased, for CSSWide
	Err     error  // set for unknown properties, unparsable grammars, step overflow
}

// substitutionFunctions are the arbitrary substitution functions
// (css-values-5 §3): their presence makes a declaration pending.
var substitutionFunctions = map[string]bool{"var": true, "env": true, "attr": true}

// Validate checks a declaration value (component values, whitespace
// allowed, without "!important") against the property's grammar.
func Validate(property string, value []ComponentValue) Result {
	vals := stripWS(value)
	if strings.HasPrefix(property, "--") {
		// css-variables-1 §2: a custom property name is a <dashed-ident>;
		// "--" alone is reserved.
		if !isDashedIdent(property) {
			return Result{Status: Invalid}
		}
		// Custom properties accept any <declaration-value>?
		// (css-variables-1 §2).
		if !validDeclarationValue(value) {
			return Result{Status: Invalid}
		}
		return Result{Status: Valid}
	}
	if len(vals) == 0 {
		return Result{Status: Invalid}
	}
	// Chrome alignment (RFC 0006 §8): a property Chrome does not ship is
	// unknown, so its declarations are dropped like any unknown property.
	if !Supported(property) {
		if _, ok := Lookup(property); ok {
			return Result{Status: Invalid, Err: ErrUnsupported}
		}
		return Result{Status: Invalid, Err: ErrUnknownProperty}
	}
	if len(vals) == 1 && vals[0].Kind() == KindIdent {
		if kw := strings.ToLower(vals[0].Text()); cssWideKeywords[kw] {
			return Result{Status: CSSWide, Keyword: kw}
		}
	}
	switch hasSubstitution(vals) {
	case subValid:
		if !validDeclarationValue(value) {
			return Result{Status: Invalid}
		}
		return Result{Status: Pending}
	case subInvalid:
		return Result{Status: Invalid}
	}
	name := strings.ToLower(property)
	g, err := Grammar(name)
	if err != nil {
		return Result{Status: Invalid, Err: err}
	}
	r := defaultRegistry()
	m := &matcher{reg: r, excluded: r.exclusions(name)}
	ok := m.node(g, vals, 0, func(j int) bool { return j == len(vals) })
	if m.steps > maxSteps {
		return Result{Status: Invalid, Err: ErrTooComplex}
	}
	if ok && extraChecks[name] != nil && !extraChecks[name](vals) {
		ok = false
	}
	if ok {
		return Result{Status: Valid}
	}
	return Result{Status: Invalid}
}

// ValidateString tokenizes value with the stand-in tokenizer and validates
// it.
func ValidateString(property, value string) Result {
	return Validate(property, ParseComponentList(value))
}

type subState uint8

const (
	subNone subState = iota
	subValid
	subInvalid
)

// hasSubstitution reports whether vals contain an arbitrary substitution
// function anywhere, and whether each var() names a custom property
// (css-variables-1 §3: var( <custom-property-name> , <declaration-value>? )).
func hasSubstitution(vals []ComponentValue) subState {
	st := subNone
	for _, v := range vals {
		switch v.Kind() {
		case KindFunction:
			name := strings.ToLower(v.Text())
			if substitutionFunctions[name] {
				st = subValid
				if name == "var" {
					args := stripWS(v.Children())
					if len(args) == 0 || args[0].Kind() != KindIdent || !strings.HasPrefix(args[0].Text(), "--") {
						return subInvalid
					}
					if len(args) > 1 && args[1].Kind() != KindComma {
						return subInvalid
					}
				}
			}
			if s := hasSubstitution(v.Children()); s == subInvalid {
				return subInvalid
			} else if s == subValid {
				st = subValid
			}
		case KindBlock:
			if s := hasSubstitution(v.Children()); s == subInvalid {
				return subInvalid
			} else if s == subValid {
				st = subValid
			}
		}
	}
	return st
}

// validDeclarationValue rejects what <declaration-value> excludes at top
// level and in nested blocks: bad tokens and unmatched closers.
func validDeclarationValue(vals []ComponentValue) bool {
	for _, v := range vals {
		switch v.Kind() {
		case KindBadString, KindBadURL, KindCloseParen, KindCloseSquare, KindCloseCurly, KindSemicolon:
			return false
		case KindFunction, KindBlock:
			if !validNested(v.Children()) {
				return false
			}
		}
	}
	return true
}

func validNested(vals []ComponentValue) bool {
	for _, v := range vals {
		switch v.Kind() {
		case KindBadString, KindBadURL:
			return false
		case KindFunction, KindBlock:
			if !validNested(v.Children()) {
				return false
			}
		}
	}
	return true
}

// extraChecks are prose constraints that no value definition expresses.
var extraChecks = map[string]func(vals []ComponentValue) bool{
	// css-transitions-1 §2.4 / css-animations-1 §3.10: in each layer "the
	// first value that can be parsed as a time is assigned to the
	// duration", and a negative duration is invalid.
	"transition": firstTimeNonNegative,
	"animation":  firstTimeNonNegative,
	// Chrome rejects an empty <string> as a keyframes name.
	"animation-name": func(vals []ComponentValue) bool {
		for _, v := range vals {
			if v.Kind() == KindString && strings.Trim(v.Text(), `"'`) == "" {
				return false
			}
		}
		return true
	},
	// css-fonts-4 §6.12: the <string> is an OpenType language system tag;
	// Chrome takes one to four printable ASCII characters (shorter tags
	// are padded with spaces).
	"font-language-override": func(vals []ComponentValue) bool {
		if len(vals) != 1 || vals[0].Kind() != KindString {
			return true // normal
		}
		t := vals[0].Text()
		if len(t) == 0 || len(t) > 4 {
			return false
		}
		for i := 0; i < len(t); i++ {
			if t[i] < 0x20 || t[i] > 0x7e {
				return false
			}
		}
		return true
	},
	// css-grid-2 §7.3: every string must hold at least one cell token and
	// all rows the same number of columns.
	"grid-template-areas": func(vals []ComponentValue) bool {
		if len(vals) == 1 && vals[0].Kind() == KindIdent {
			return true // none
		}
		cols := -1
		for _, v := range vals {
			n := len(gridAreaTokens(v.Text()))
			if n == 0 || cols >= 0 && n != cols {
				return false
			}
			cols = n
		}
		return true
	},
}

// gridAreaTokens tokenizes a grid-template-areas row (css-grid-2 §7.3.1):
// runs of name code points, runs of "." and single trash characters.
func gridAreaTokens(s string) []string {
	var out []string
	rs := []rune(s)
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case r == ' ' || r == '\t' || r == '\n':
			i++
		case r == '.':
			j := i
			for j < len(rs) && rs[j] == '.' {
				j++
			}
			out = append(out, ".")
			i = j
		case isName(r):
			j := i
			for j < len(rs) && isName(rs[j]) {
				j++
			}
			out = append(out, string(rs[i:j]))
			i = j
		default:
			out = append(out, string(r))
			i++
		}
	}
	return out
}

func firstTimeNonNegative(vals []ComponentValue) bool {
	seen := false
	for _, v := range vals {
		switch v.Kind() {
		case KindComma:
			seen = false
		case KindDimension:
			if b, ok := unitBase[strings.ToLower(v.Unit())]; ok && b == baseTime && !seen {
				if v.Number() < 0 {
					return false
				}
				seen = true
			}
		case KindFunction:
			if mathFunctions[strings.ToLower(v.Text())] {
				seen = true // a typed time math function; its sign is a computed-value matter
			}
		}
	}
	return true
}

// isDashedIdent reports whether s is one <ident-token> starting with "--"
// and longer than "--" (escapes are not expected in property names here).
func isDashedIdent(s string) bool {
	if len(s) <= 2 || !strings.HasPrefix(s, "--") {
		return false
	}
	for _, r := range s[2:] {
		switch {
		case r == '-', r == '_', r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= 0x80:
		default:
			return false
		}
	}
	return true
}
