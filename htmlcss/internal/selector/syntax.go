package selector

import "github.com/qizhanchan/qui/htmlcss/internal/csssyntax"

// syntaxValue adapts a csssyntax component value (the engine's css-syntax-3
// parser) to the parser's ComponentValue view.
type syntaxValue struct {
	cv       *csssyntax.ComponentValue
	children []ComponentValue
}

// FromSyntax wraps css-syntax component values for Parse. Their spans index
// into the source the csssyntax parser was given, which Parse must receive
// as src.
func FromSyntax(vs []csssyntax.ComponentValue) []ComponentValue {
	out := make([]ComponentValue, len(vs))
	for i := range vs {
		out[i] = &syntaxValue{cv: &vs[i]}
	}
	return out
}

func (v *syntaxValue) Type() TokenType {
	switch v.cv.Type {
	case csssyntax.Ident:
		return TokenIdent
	case csssyntax.Function:
		return TokenFunction
	case csssyntax.AtKeyword:
		return TokenAtKeyword
	case csssyntax.Hash:
		return TokenHash
	case csssyntax.String:
		return TokenString
	case csssyntax.BadString:
		return TokenBadString
	case csssyntax.URL:
		return TokenURL
	case csssyntax.BadURL:
		return TokenBadURL
	case csssyntax.Delim:
		return TokenDelim
	case csssyntax.Number:
		return TokenNumber
	case csssyntax.Percentage:
		return TokenPercentage
	case csssyntax.Dimension:
		return TokenDimension
	case csssyntax.Whitespace:
		return TokenWhitespace
	case csssyntax.CDO:
		return TokenCDO
	case csssyntax.CDC:
		return TokenCDC
	case csssyntax.Colon:
		return TokenColon
	case csssyntax.Semicolon:
		return TokenSemicolon
	case csssyntax.Comma:
		return TokenComma
	case csssyntax.LeftBracket:
		return TokenOpenSquare
	case csssyntax.RightBracket:
		return TokenCloseSquare
	case csssyntax.LeftParen:
		return TokenOpenParen
	case csssyntax.RightParen:
		return TokenCloseParen
	case csssyntax.LeftBrace:
		return TokenOpenCurly
	case csssyntax.RightBrace:
		return TokenCloseCurly
	}
	// A unicode-range token cannot appear in a valid selector.
	return TokenBadString
}

func (v *syntaxValue) Value() string {
	switch v.cv.Type {
	case csssyntax.Delim:
		return string(v.cv.Delim)
	case csssyntax.Dimension:
		return v.cv.Unit()
	}
	return v.cv.Value
}

func (v *syntaxValue) Numeric() (float64, bool, bool) {
	return v.cv.Num, v.cv.IsInteger(), v.cv.Sign() != 0
}

func (v *syntaxValue) IsIDHash() bool { return v.cv.IsID() }

func (v *syntaxValue) Children() []ComponentValue {
	if v.children == nil && len(v.cv.Children) > 0 {
		v.children = FromSyntax(v.cv.Children)
	}
	return v.children
}

func (v *syntaxValue) Span() (int, int) { return int(v.cv.Start), int(v.cv.End) }
