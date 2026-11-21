package cssprops

// Kind is the type of a component value (css-syntax-3 §5: preserved tokens,
// functions and simple blocks).
type Kind uint8

const (
	KindIdent Kind = iota + 1
	KindFunction
	KindAtKeyword
	KindHash
	KindString
	KindURL // <url-token>: Text is the URL
	KindBadString
	KindBadURL
	KindDelim // Text is the single code point
	KindNumber
	KindPercentage // Number is the percentage value (50% -> 50)
	KindDimension  // Number + Unit
	KindWhitespace
	KindColon
	KindSemicolon
	KindComma
	KindCDO
	KindCDC
	KindBlock // simple block: Text is the opening "(", "[" or "{"
	KindCloseParen
	KindCloseSquare
	KindCloseCurly
)

// ComponentValue is the minimal view of a css-syntax-3 component value the
// matcher needs. The css-syntax package satisfies it (or wraps its tokens
// in a small adapter); Tokenize provides a stand-in until then.
type ComponentValue interface {
	Kind() Kind
	// Text is the ident / function / at-keyword name, the string or URL
	// value, the hash value (without '#'), the delim code point or the
	// block's opening bracket.
	Text() string
	// Number is the numeric value of number, percentage and dimension
	// tokens.
	Number() float64
	// IsInteger reports the token's type flag (css-syntax-3 §4.3.3).
	IsInteger() bool
	// Unit is a dimension's unit, as written.
	Unit() string
	// Children are a function's arguments or a block's contents,
	// whitespace included.
	Children() []ComponentValue
}

// Token is a plain ComponentValue implementation.
type Token struct {
	K     Kind
	S     string
	N     float64
	Int   bool
	U     string
	Sub   []ComponentValue
	IDish bool // hash type flag "id"
}

func (t *Token) Kind() Kind                 { return t.K }
func (t *Token) Text() string               { return t.S }
func (t *Token) Number() float64            { return t.N }
func (t *Token) IsInteger() bool            { return t.Int }
func (t *Token) Unit() string               { return t.U }
func (t *Token) Children() []ComponentValue { return t.Sub }

// stripWS drops whitespace component values (and comments, which never
// reach component values).
func stripWS(in []ComponentValue) []ComponentValue {
	n := 0
	for _, c := range in {
		if c.Kind() != KindWhitespace {
			n++
		}
	}
	if n == len(in) {
		return in
	}
	out := make([]ComponentValue, 0, n)
	for _, c := range in {
		if c.Kind() != KindWhitespace {
			out = append(out, c)
		}
	}
	return out
}
