package cssprops

import (
	"strings"
	"sync"
)

// The metadata the cascade reads (RFC 0006 §4 rule 1: one table for
// inheritance, initial values, `all` and shorthand expansion). Blink's
// entry is preferred where both exist (Chrome alignment); the spec table
// fills in the rest.

// Inherited reports whether a property inherits by default.
func Inherited(name string) bool {
	n := resolveName(name)
	r := defaultRegistry()
	if lh := Longhands(n); len(lh) > 0 {
		// A shorthand "inherits" when all of its longhands do.
		for _, l := range lh {
			if !Inherited(l) {
				return false
			}
		}
		return true
	}
	if b, ok := r.blink[n]; ok {
		return b.Inherited
	}
	if p, ok := r.props[n]; ok {
		return p.Inherited
	}
	return false
}

// Longhands returns the longhands a shorthand sets (nil for a longhand).
func Longhands(name string) []string {
	n := resolveName(name)
	r := defaultRegistry()
	if b, ok := r.blink[n]; ok && len(b.Longhands) > 0 {
		return b.Longhands
	}
	if p, ok := r.props[n]; ok && p.Shorthand {
		return p.Longhands
	}
	return nil
}

// AffectedByAll reports whether the `all` shorthand sets the property
// (css-cascade-5 §3.2: every property except direction, unicode-bidi and
// custom properties; Blink also skips a few internal ones).
func AffectedByAll(name string) bool {
	if strings.HasPrefix(name, "--") {
		return false
	}
	n := resolveName(name)
	switch n {
	case "direction", "unicode-bidi", "all":
		return false
	}
	b, ok := defaultRegistry().blink[n]
	if !ok {
		return false
	}
	return !b.NotAffectedByAll && len(b.Longhands) == 0 && Supported(n)
}

// AllLonghands lists every longhand `all` sets, sorted by name.
func AllLonghands() []string {
	allOnce.Do(func() {
		for _, b := range blinkProperties {
			if b.AliasFor == "" && AffectedByAll(b.Name) {
				allList = append(allList, b.Name)
			}
		}
	})
	return allList
}

var (
	allOnce sync.Once
	allList []string
)

// InitialValue returns the property's initial value as a declaration
// value, when the spec gives one the property's own grammar accepts (a
// prose initial such as "depends on user agent" has none).
func InitialValue(name string) (string, bool) {
	n := resolveName(name)
	initMu.Lock()
	defer initMu.Unlock()
	if v, ok := initCache[n]; ok {
		return v, v != ""
	}
	v := ""
	if p, ok := defaultRegistry().props[n]; ok && p.Initial != "" && !proseInitial(p.Initial) {
		if ValidateString(n, p.Initial).Status == Valid {
			v = p.Initial
		}
	}
	initCache[n] = v
	return v, v != ""
}

var (
	initMu    sync.Mutex
	initCache = map[string]string{}
)

// proseInitial reports an initial value the spec states in words ("depends
// on user agent", "see individual properties").
func proseInitial(s string) bool {
	l := strings.ToLower(s)
	for _, w := range []string{"depends", "see ", "user agent", "ua-", "as specified", "n/a", "varies"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}
