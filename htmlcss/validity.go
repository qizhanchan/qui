package htmlcss

import (
	"sync"

	"github.com/qizhanchan/qui/htmlcss/internal/cssprops"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// validDeclaration reports whether Chrome would keep the declaration
// property: value at parse time (cssprops.Validate over the css-syntax-3
// component values; a value with var() / env() / attr() is kept pending
// substitution). Results are memoized: real stylesheets repeat the same
// declarations many times.
func validDeclaration(property, value string) bool {
	if isRegisteredProperty(property) {
		// An app property (RegisterProperty) takes any value: qui's
		// extension point, outside Chrome's property set.
		return true
	}
	key := property + "\x00" + value
	validityCache.RLock()
	ok, hit := validityCache.m[key]
	validityCache.RUnlock()
	if hit {
		return ok
	}
	ok = cssprops.Validate(property, cssprops.FromSyntax(csssyntax.ParseComponentValues(value))).Status != cssprops.Invalid ||
		validFontShorthand(property, value)
	validityCache.Lock()
	if len(validityCache.m) >= validityCacheMax {
		validityCache.m = make(map[string]bool, validityCacheMax/4)
	}
	validityCache.m[key] = ok
	validityCache.Unlock()
	return ok
}

const validityCacheMax = 1 << 16

var validityCache = struct {
	sync.RWMutex
	m map[string]bool
}{m: map[string]bool{}}

func isRegisteredProperty(name string) bool {
	registryMu.RLock()
	_, ok := propertyDefs[name]
	registryMu.RUnlock()
	return ok
}
