package csssyntax

// ComponentValue is a css-syntax-3 component value (§5.2): a preserved
// token, a function or a simple block.
//
//   - Preserved token: the embedded Token; Children is nil.
//   - Function: Type == Function, Value is the name, Children the arguments.
//   - Simple block: Type is LeftBrace, LeftBracket or LeftParen (the
//     associated token), Children the contents.
//
// Start and End span the whole construct in the source, closing token
// included. FlagUnclosed marks a function or block that hit EOF.
type ComponentValue struct {
	Token
	Children []ComponentValue
}

// IsBlock reports whether c is a simple block with the given associated
// token type (LeftBrace, LeftBracket or LeftParen).
func (c *ComponentValue) IsBlock(open TokenType) bool {
	return c.Type == open && (open == LeftBrace || open == LeftBracket || open == LeftParen)
}

// IsFunction reports whether c is a function named name (ASCII
// case-insensitive; name must be lower-case).
func (c *ComponentValue) IsFunction(name string) bool {
	return c.Type == Function && EqualFold(c.Value, name)
}

// Declaration is a css-syntax-3 declaration (§5.2).
type Declaration struct {
	Name      string
	Value     []ComponentValue // trimmed, "!important" removed
	Important bool
	// OriginalText is the source text of Value, kept for custom properties
	// (names starting with "--"), as consume-a-declaration step 8 requires.
	OriginalText string
	Start, End   int32 // source span: name through the last value token
}

// Rule is one node of the rule tree: *QualifiedRule, *AtRule or
// *NestedDeclarations.
type Rule interface{ rule() }

// Block is the parsed contents of a rule's {}-block (css-syntax-3 "consume a
// block's contents" materialised per css-nesting-1 §3.2): Decls holds the
// declarations that precede the first child rule; every later run of
// declarations becomes a *NestedDeclarations entry in Rules, so Rules keeps
// child rules and declaration runs in source order.
type Block struct {
	Decls []Declaration
	Rules []Rule
}

// QualifiedRule is a css-syntax-3 qualified rule; for style rules the
// prelude is the selector list.
type QualifiedRule struct {
	Prelude []ComponentValue
	Block
	Start, End int32
}

// AtRule is a css-syntax-3 at-rule. Block is nil for statement at-rules
// (ending in ";" or EOF). Rules whose descriptors are all declarations (for
// example @font-face or @page) read Block.Decls followed by the Decls of any
// NestedDeclarations in Block.Rules.
type AtRule struct {
	Name    string
	Prelude []ComponentValue
	Block   *Block
	Start   int32
	End     int32
}

// NestedDeclarations is a css-nesting-1 nested declarations rule: a run of
// declarations that follows a nested rule inside a block.
type NestedDeclarations struct {
	Decls []Declaration
}

func (*QualifiedRule) rule()      {}
func (*AtRule) rule()             {}
func (*NestedDeclarations) rule() {}

// Stylesheet is the result of parsing a stylesheet.
type Stylesheet struct {
	Rules []Rule
	// Source is the preprocessed source; Start/End offsets index into it.
	Source string
}
