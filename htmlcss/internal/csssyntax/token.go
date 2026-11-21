// Package csssyntax implements CSS Syntax Level 3 (css-syntax-3): input
// preprocessing, the tokenizer, the consume-* parser algorithms and their
// entry points, plus the rule tree that CSS Nesting (css-nesting-1) needs:
// nested style rules, at-rules with their preludes kept as component values,
// and interleaved declarations wrapped in nested-declarations rules, all in
// source order.
//
// The package is purely syntactic. It knows no property names and no
// selector grammar; callers decide what is "valid in the current context"
// through Options. Blink's core/css/parser/css_tokenizer.cc,
// css_parser_impl.cc and css_parser_token_stream.h (BSD) served as the design
// model; the code is written from the spec.
//
// Allocation notes: tokens are plain values collected in a slice; a token's
// string fields are substrings of the (preprocessed) source unless an escape
// forced a decoded copy, so tokenizing a typical stylesheet allocates little
// beyond the token slice itself.
package csssyntax

import (
	"math"
	"strconv"
)

// TokenType is the kind of a css-syntax-3 token (css-syntax-3 §4).
type TokenType uint8

const (
	EOF          TokenType = iota // <EOF-token>, never stored by Tokenize
	Ident                         // <ident-token>
	Function                      // <function-token>; Value is the name
	AtKeyword                     // <at-keyword-token>; Value excludes the "@"
	Hash                          // <hash-token>; Value excludes the "#"
	String                        // <string-token>
	BadString                     // <bad-string-token>
	URL                           // <url-token>
	BadURL                        // <bad-url-token>
	Delim                         // <delim-token>; the code point is Token.Delim
	Number                        // <number-token>
	Percentage                    // <percentage-token>
	Dimension                     // <dimension-token>
	UnicodeRange                  // <unicode-range-token>
	Whitespace                    // <whitespace-token>
	CDO                           // <CDO-token> "<!--"
	CDC                           // <CDC-token> "-->"
	Colon                         // <colon-token>
	Semicolon                     // <semicolon-token>
	Comma                         // <comma-token>
	LeftBracket                   // <[-token>
	RightBracket                  // <]-token>
	LeftParen                     // <(-token>
	RightParen                    // <)-token>
	LeftBrace                     // <{-token>
	RightBrace                    // <}-token>
)

var typeNames = [...]string{
	EOF: "EOF", Ident: "ident", Function: "function", AtKeyword: "at-keyword",
	Hash: "hash", String: "string", BadString: "bad-string", URL: "url",
	BadURL: "bad-url", Delim: "delim", Number: "number", Percentage: "percentage",
	Dimension: "dimension", UnicodeRange: "unicode-range", Whitespace: "whitespace",
	CDO: "CDO", CDC: "CDC", Colon: "colon", Semicolon: "semicolon", Comma: "comma",
	LeftBracket: "[", RightBracket: "]", LeftParen: "(", RightParen: ")",
	LeftBrace: "{", RightBrace: "}",
}

func (t TokenType) String() string {
	if int(t) < len(typeNames) {
		return typeNames[t]
	}
	return "TokenType(" + strconv.Itoa(int(t)) + ")"
}

// Flags carries the per-token type flags of css-syntax-3 §4.
type Flags uint8

const (
	// FlagID marks a <hash-token> whose type flag is "id"; without it the
	// type flag is "unrestricted".
	FlagID Flags = 1 << iota
	// FlagNumber marks a <number-token> or <dimension-token> whose type flag
	// is "number"; without it the type flag is "integer". Percentages carry
	// it too (informational: the spec drops the distinction for them).
	FlagNumber
	// FlagSignPlus / FlagSignMinus record the numeric sign character.
	FlagSignPlus
	FlagSignMinus
	// FlagUnclosed marks a string, url, function or simple block that ran
	// into EOF before its closing code point or token (a parse error that
	// still yields the construct).
	FlagUnclosed
)

// Token is one css-syntax-3 token. It is a small value type; Start and End
// are byte offsets of the token's source text in the preprocessed input
// (Tokenizer.Source).
//
// Field use by type:
//
//   - Ident, Function, AtKeyword, Hash, String, URL: Value.
//   - Delim: Delim.
//   - Number, Percentage: Num is the numeric value, Value the source
//     representation of the number ("+12.50"), Flags the type and sign.
//   - Dimension: Num, Flags as above; Value is the number representation
//     followed by the unit and Delim is the byte length of the
//     representation, so Unit() == Value[Delim:]. Use Unit and NumberText.
//   - UnicodeRange: the range is [Delim, rune(Num)]; use Range.
type Token struct {
	Type  TokenType
	Flags Flags
	Delim rune
	Num   float64
	Value string
	Start int32
	End   int32
}

// IsID reports whether a hash token has the "id" type flag.
func (t Token) IsID() bool { return t.Flags&FlagID != 0 }

// IsInteger reports whether a number or dimension token has the "integer"
// type flag.
func (t Token) IsInteger() bool { return t.Flags&FlagNumber == 0 }

// Sign returns the numeric sign character: '+', '-' or 0.
func (t Token) Sign() rune {
	switch {
	case t.Flags&FlagSignPlus != 0:
		return '+'
	case t.Flags&FlagSignMinus != 0:
		return '-'
	}
	return 0
}

// Unit returns a dimension token's unit.
func (t Token) Unit() string {
	if t.Type != Dimension {
		return ""
	}
	return t.Value[t.Delim:]
}

// NumberText returns the source representation of a numeric token's number
// (without unit or "%").
func (t Token) NumberText() string {
	switch t.Type {
	case Number, Percentage:
		return t.Value
	case Dimension:
		return t.Value[:t.Delim]
	}
	return ""
}

// Range returns the inclusive code point range of a unicode-range token.
// A range whose end precedes its start is empty (css-syntax-3 §4).
func (t Token) Range() (lo, hi rune) { return t.Delim, rune(t.Num) }

// IsDelim reports whether t is a delim token with code point c.
func (t Token) IsDelim(c rune) bool { return t.Type == Delim && t.Delim == c }

// IsIdent reports whether t is an ident token ASCII case-insensitively equal
// to name (name must be lower-case ASCII).
func (t Token) IsIdent(name string) bool {
	return t.Type == Ident && EqualFold(t.Value, name)
}

// String returns a debugging representation of t.
func (t Token) String() string {
	switch t.Type {
	case Ident, Function, AtKeyword, String, URL:
		return t.Type.String() + "(" + strconv.Quote(t.Value) + ")"
	case Hash:
		if t.IsID() {
			return "hash-id(" + strconv.Quote(t.Value) + ")"
		}
		return "hash(" + strconv.Quote(t.Value) + ")"
	case Delim:
		return "delim(" + strconv.QuoteRune(t.Delim) + ")"
	case Number, Percentage, Dimension:
		s := t.Type.String() + "(" + strconv.FormatFloat(t.Num, 'g', -1, 64)
		if t.Type != Percentage {
			if t.IsInteger() {
				s += " int"
			} else {
				s += " num"
			}
		}
		if sg := t.Sign(); sg != 0 {
			s += " " + string(sg)
		}
		if t.Type == Dimension {
			s += " " + strconv.Quote(t.Unit())
		}
		return s + ")"
	case UnicodeRange:
		lo, hi := t.Range()
		return "unicode-range(" + strconv.FormatInt(int64(lo), 16) + "-" + strconv.FormatInt(int64(hi), 16) + ")"
	}
	return t.Type.String()
}

// EqualFold reports whether s and lower are equal under ASCII case-insensitive
// comparison (Infra "ASCII case-insensitive"); lower must be lower-case ASCII.
// Non-ASCII code points only match themselves, as the spec requires.
func EqualFold(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// parseNumber interprets a number representation that consume-a-number
// produced (sign, digits, optional fraction, optional exponent). Values beyond
// the double range clamp to ±MaxFloat64 so tokens stay finite.
func parseNumber(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil && math.IsInf(v, 0) {
		if v > 0 {
			return math.MaxFloat64
		}
		return -math.MaxFloat64
	}
	return v
}
