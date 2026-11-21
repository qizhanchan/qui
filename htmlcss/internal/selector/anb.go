package selector

import (
	"errors"
	"strconv"
)

var errANB = errors.New("invalid An+B")

// parseANB parses the <an+b> microsyntax from component values
// (css-syntax-3 §6.2 "The <an+b> type"), leaving s after the value. Whitespace
// is allowed between tokens except between a '+' and the ident starting with
// "n" that follows it.
func parseANB(s *stream) (a, b int, err error) {
	t := s.next()
	if t == nil || isBlock(t.Type()) {
		return 0, 0, errANB
	}
	if t.Type() == TokenNumber {
		v, integer, _ := t.Numeric()
		if !integer {
			return 0, 0, errANB
		}
		return 0, clampInt(v), nil // <integer>
	}
	if t.Type() == TokenIdent {
		switch asciiLower(t.Value()) {
		case "odd":
			return 2, 1, nil
		case "even":
			return 2, 0, nil
		}
	}

	// The 'n' is the start of an ident or of a dimension's unit; nstr is
	// "n", "n-" or "n-<digits>".
	var nstr string
	switch {
	case isDelim(t, '+') && isType(s.peek(), TokenIdent):
		a, nstr = 1, s.next().Value() // '+'? n... (no whitespace after '+')
	case t.Type() == TokenDimension:
		v, integer, _ := t.Numeric()
		if !integer {
			return 0, 0, errANB
		}
		a, nstr = clampInt(v), t.Value()
	case t.Type() == TokenIdent:
		v := t.Value()
		if len(v) > 0 && v[0] == '-' {
			a, nstr = -1, v[1:]
		} else {
			a, nstr = 1, v
		}
	default:
		return 0, 0, errANB
	}
	s.skipWS()
	if nstr == "" || (nstr[0] != 'n' && nstr[0] != 'N') {
		return 0, 0, errANB
	}
	if len(nstr) > 1 && nstr[1] != '-' {
		return 0, 0, errANB
	}
	if len(nstr) > 2 {
		// <ndashdigit-dimension>, <ndashdigit-ident>, <dashndashdigit-ident>.
		digits := nstr[2:]
		for i := 0; i < len(digits); i++ {
			if digits[i] < '0' || digits[i] > '9' {
				return 0, 0, errANB
			}
		}
		v, err := strconv.ParseFloat(digits, 64)
		if err != nil {
			return 0, 0, errANB
		}
		return a, -clampInt(v), nil
	}

	const (
		noSign = iota
		plus
		minus
	)
	sign := noSign
	if len(nstr) == 2 {
		sign = minus // "n-" <signless-integer>
	} else if c := s.peek(); c != nil && c.Type() == TokenDelim {
		switch {
		case isDelim(c, '+'):
			sign = plus
		case isDelim(c, '-'):
			sign = minus
		default:
			return 0, 0, errANB
		}
		s.next()
		s.skipWS()
	}
	if sign == noSign && !isType(s.peek(), TokenNumber) {
		return a, 0, nil // "n" alone
	}
	bt := s.peek()
	if !isType(bt, TokenNumber) {
		return 0, 0, errANB
	}
	v, integer, signed := bt.Numeric()
	if !integer {
		return 0, 0, errANB
	}
	// After an explicit '+'/'-' the integer must be signless; otherwise it
	// must carry its own sign (<signed-integer>).
	if signed == (sign != noSign) {
		return 0, 0, errANB
	}
	s.next()
	b = clampInt(v)
	if sign == minus {
		b = -b
	}
	return a, b, nil
}

// serializeANB implements css-syntax-3 §"Serializing <an+b>".
func serializeANB(a, b int) string {
	if a == 0 {
		return strconv.Itoa(b)
	}
	var out string
	switch a {
	case 1:
		out = "n"
	case -1:
		out = "-n"
	default:
		out = strconv.Itoa(a) + "n"
	}
	if b > 0 {
		out += "+" + strconv.Itoa(b)
	} else if b < 0 {
		out += strconv.Itoa(b)
	}
	return out
}
