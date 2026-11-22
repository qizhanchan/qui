package htmlcss

// CSSSupports answers the two-argument form of CSS.supports(property,
// value) (css-conditional-3 §the-css-namespace): does the declaration
// `property: value` hold as an @supports declaration test? It is
// evaluated by the same code as a stylesheet's @supports prelude, so
// script and stylesheet always agree (modeled on Blink's
// dom_window_css.cc, which also routes both through one parser).
//
// property must be a single identifier and value a balanced component
// value list: anything else could not be the one declaration the call
// names (a value such as "red) or (x" would otherwise rewrite the test).
func CSSSupports(property, value string) bool {
	closers, ok := balancedComponents(value)
	if !isSupportsIdent(property) || !ok {
		return false
	}
	// Blocks left open at the end of the value close there, as they do
	// when CSS is parsed (css-syntax-3 §5.4.8).
	return supportsMatches("(" + property + ": " + value + closers + ")")
}

// CSSSupportsCondition answers the one-argument form,
// CSS.supports(conditionText): true when conditionText, or conditionText
// wrapped in parentheses, holds as a <supports-condition>
// (css-conditional-3 §the-css-namespace, steps 1 and 2). The second
// try is what makes CSS.supports("color: red") true.
func CSSSupportsCondition(conditionText string) bool {
	return supportsMatches(conditionText) || supportsMatches("("+conditionText+")")
}

// isSupportsIdent reports whether s is a plain CSS identifier made of
// name code points (css-syntax-3 §4.2), as a property name is. Escapes
// are not accepted: no property name needs one.
func isSupportsIdent(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r == '-', r == '_', r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= 0x80:
		default:
			return false
		}
	}
	return true
}

// balancedComponents reports whether v parses as a component value list
// with no stray closer or top-level semicolon outside a string
// (css-syntax-3 §5.4.7–§5.4.9), and returns the closers of the blocks
// still open at its end (which the end of input closes).
func balancedComponents(v string) (string, bool) {
	var stack []byte
	var quote byte
	for i := 0; i < len(v); i++ {
		c := v[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			case '\n':
				return "", false // bad-string token
			}
			continue
		}
		switch c {
		case '\\':
			i++
		case '"', '\'':
			quote = c
		case '(', '[', '{':
			stack = append(stack, c)
		case ')', ']', '}':
			open := map[byte]byte{')': '(', ']': '[', '}': '{'}[c]
			if len(stack) == 0 || stack[len(stack)-1] != open {
				return "", false
			}
			stack = stack[:len(stack)-1]
		case ';':
			if len(stack) == 0 {
				return "", false
			}
		}
	}
	var closers []byte
	for i := len(stack) - 1; i >= 0; i-- {
		closers = append(closers, map[byte]byte{'(': ')', '[': ']', '{': '}'}[stack[i]])
	}
	return string(closers), true
}

// CloseOpenBlocks appends the closers of the blocks v leaves open at its
// end, as the end of input closes them (css-syntax-3 §5.4.7): a value
// set through CSSOM is stored complete.
func CloseOpenBlocks(v string) string {
	if closers, ok := balancedComponents(v); ok {
		return v + closers
	}
	return v
}
