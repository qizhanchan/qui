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
	if !isSupportsIdent(property) || !balancedComponents(value) {
		return false
	}
	return supportsMatches("(" + property + ": " + value + ")")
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
// with every (), [] and {} block closed and no stray closer or top-level
// semicolon outside a string (css-syntax-3 §5.4.7–§5.4.9).
func balancedComponents(v string) bool {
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
				return false // bad-string token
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
				return false
			}
			stack = stack[:len(stack)-1]
		case ';':
			if len(stack) == 0 {
				return false
			}
		}
	}
	return len(stack) == 0
}
