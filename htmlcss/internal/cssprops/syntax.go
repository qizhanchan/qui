package cssprops

import "github.com/qizhanchan/qui/htmlcss/internal/csssyntax"

// syntaxValue adapts a csssyntax component value to the matcher's
// ComponentValue view, so declarations parsed by the engine's css-syntax-3
// parser validate without re-tokenizing.
type syntaxValue struct {
	cv       *csssyntax.ComponentValue
	children []ComponentValue
}

// FromSyntax wraps css-syntax component values for Validate.
func FromSyntax(vs []csssyntax.ComponentValue) []ComponentValue {
	out := make([]ComponentValue, len(vs))
	for i := range vs {
		out[i] = &syntaxValue{cv: &vs[i]}
	}
	return out
}

func (v *syntaxValue) Kind() Kind {
	switch v.cv.Type {
	case csssyntax.Ident:
		return KindIdent
	case csssyntax.Function:
		return KindFunction
	case csssyntax.AtKeyword:
		return KindAtKeyword
	case csssyntax.Hash:
		return KindHash
	case csssyntax.String:
		return KindString
	case csssyntax.URL:
		return KindURL
	case csssyntax.BadString:
		return KindBadString
	case csssyntax.BadURL:
		return KindBadURL
	case csssyntax.Delim:
		return KindDelim
	case csssyntax.Number:
		return KindNumber
	case csssyntax.Percentage:
		return KindPercentage
	case csssyntax.Dimension:
		return KindDimension
	case csssyntax.Whitespace:
		return KindWhitespace
	case csssyntax.Colon:
		return KindColon
	case csssyntax.Semicolon:
		return KindSemicolon
	case csssyntax.Comma:
		return KindComma
	case csssyntax.CDO:
		return KindCDO
	case csssyntax.CDC:
		return KindCDC
	case csssyntax.LeftParen, csssyntax.LeftBracket, csssyntax.LeftBrace:
		return KindBlock
	case csssyntax.RightParen:
		return KindCloseParen
	case csssyntax.RightBracket:
		return KindCloseSquare
	case csssyntax.RightBrace:
		return KindCloseCurly
	}
	// A unicode-range token is only meaningful to the unicode-range
	// descriptor; to a property grammar it matches nothing.
	return KindBadString
}

func (v *syntaxValue) Text() string {
	switch v.cv.Type {
	case csssyntax.Delim:
		return string(v.cv.Delim)
	case csssyntax.LeftParen:
		return "("
	case csssyntax.LeftBracket:
		return "["
	case csssyntax.LeftBrace:
		return "{"
	}
	return v.cv.Value
}

func (v *syntaxValue) Number() float64 { return v.cv.Num }
func (v *syntaxValue) IsInteger() bool { return v.cv.IsInteger() }
func (v *syntaxValue) Unit() string    { return v.cv.Unit() }

func (v *syntaxValue) Children() []ComponentValue {
	if v.children == nil && len(v.cv.Children) > 0 {
		v.children = FromSyntax(v.cv.Children)
	}
	return v.children
}
