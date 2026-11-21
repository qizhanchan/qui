package csssyntax

import (
	"strings"
	"testing"
)

// dump renders a rule tree compactly for assertions:
//
//	qualified rule:  prelude{decl;decl;child...}
//	at-rule:         @name prelude{...}  or  @name prelude;
//	nested decls:    &{decl;decl}
//	declaration:     name:value  (with " !important" when flagged)
func dump(rules []Rule) string {
	var b strings.Builder
	dumpRules(&b, rules)
	return b.String()
}

func dumpRules(b *strings.Builder, rules []Rule) {
	for i, r := range rules {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch r := r.(type) {
		case *QualifiedRule:
			b.WriteString(strings.TrimSpace(SerializeComponentValues(r.Prelude)))
			dumpBlock(b, &r.Block)
		case *AtRule:
			b.WriteString("@" + r.Name)
			if p := strings.TrimSpace(SerializeComponentValues(r.Prelude)); p != "" {
				b.WriteString(" " + p)
			}
			if r.Block == nil {
				b.WriteByte(';')
			} else {
				dumpBlock(b, r.Block)
			}
		case *NestedDeclarations:
			b.WriteString("&{")
			dumpDecls(b, r.Decls)
			b.WriteByte('}')
		}
	}
}

func dumpBlock(b *strings.Builder, blk *Block) {
	b.WriteByte('{')
	dumpDecls(b, blk.Decls)
	if len(blk.Decls) > 0 && len(blk.Rules) > 0 {
		b.WriteByte(' ')
	}
	dumpRules(b, blk.Rules)
	b.WriteByte('}')
}

func dumpDecls(b *strings.Builder, ds []Declaration) {
	for i := range ds {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(dumpDecl(&ds[i]))
		b.WriteByte(';')
	}
}

func dumpDecl(d *Declaration) string {
	s := d.Name + ":" + SerializeComponentValues(d.Value)
	if d.Important {
		s += " !important"
	}
	return s
}

func TestParseStylesheet(t *testing.T) {
	cases := []struct{ in, want string }{
		// §5.5.1: CDO/CDC and whitespace are skipped at the top level (L16).
		{"<!-- a{b:c} -->", "a{b:c;}"},
		{"-->\n--foo { color: blue; }", "--foo{color:blue;}"}, // WPT cdc-vs-ident-tokens
		// §5.5.2: statement at-rules end at ";" (L14: not inside strings).
		{`@import "a;b.css"; a{}`, `@import "a;b.css"; a{}`},
		{`@import url(a;b); a{}`, `@import url(a;b); a{}`},
		{"@layer a, b;", "@layer a, b;"},
		{"@media screen{a{color:red}}", "@media screen{a{color:red;}}"},
		{"@font-face{font-family:x;src:url(a)}", "@font-face{font-family:x; src:url(a);}"},
		// WPT charset-is-not-a-rule.
		{`@charset "utf-8"; @charset "utf-8"; foo { color: blue; } @charset "utf-8";`, "foo{color:blue;}"},
		// §5.5.3: a stray "}" at the top level joins the prelude.
		{"} a{}", "} a{}"},
		// Unclosed constructs at EOF still produce rules.
		{"a{color:red", "a{color:red;}"},
		{"@media x{a{", "@media x{a{}}"},
		// WPT custom-property-rule-ambiguity stylesheet1/2.
		{".a { } --x:hover { } .b { }", ".a{} .b{}"},
		{".a { } --x:hover { ] } .b { }", ".a{} .b{}"},
		// Prelude without a block is dropped.
		{"a b c", ""},
		{"a; b{}", "a; b{}"},
	}
	for _, c := range cases {
		if got := dump(ParseStylesheet(c.in, nil).Rules); got != c.want {
			t.Errorf("ParseStylesheet(%q)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

// css-syntax-3 §5.5.5 + css-nesting-1 §3.2: declarations and nested rules
// interleave, in source order (M13).
func TestNestingOrder(t *testing.T) {
	cases := []struct{ in, want string }{
		{".a{color:red; .b{x:y} color:blue}", ".a{color:red; .b{x:y;} &{color:blue;}}"},
		{".a{.b{} c:d; e:f; .g{} h:i}", ".a{.b{} &{c:d; e:f;} .g{} &{h:i;}}"},
		{".a{&:hover{c:d}}", ".a{&:hover{c:d;}}"},
		{".a{div:hover{c:d}}", ".a{div:hover{c:d;}}"},
		{".a{@media x{c:d; .e{}} f:g}", ".a{@media x{c:d; .e{}} &{f:g;}}"},
		// WPT invalid-nested-rules: parsing continues after the invalid
		// rule's block. (A selector check would reject the first rule; the
		// generic parser keeps both.)
		{".a{.b <::::invalid::::> {} & .c {}}", ".a{.b <::::invalid::::>{} & .c{}}"},
		// WPT at-rule-in-declaration-list.
		{"div{@at {} color:green}", "div{@at{} &{color:green;}}"},
		{"div{@at at; color:green}", "div{@at at; &{color:green;}}"},
		{"@page{@at{} margin-top:20px}", "@page{@at{} &{margin-top:20px;}}"},
		// WPT custom-property-rule-ambiguity stylesheet3: inside a block the
		// "rule" is a custom property running to the end of the block.
		{"div{.a{} --x:hover { }\n .b { }}", "div{.a{} &{--x:hover { } .b { };}}"},
		// stylesheet4: an invalid custom property is skipped to the next ";"
		// or "}", never reparsed as a rule.
		{"div{.a{} --x:hover { ] }\n .b { }}", "div{.a{}}"},
		{"div{.a{} --x:hover { ] }; .b { }}", "div{.a{} .b{}}"},
		// Semicolons alone are skipped.
		{"a{;;b:c;;}", "a{b:c;}"},
		// A "rule" ending in ";" inside a block is dropped (stop token).
		{"a{b c; d:e}", "a{d:e;}"},
	}
	for _, c := range cases {
		if got := dump(ParseStylesheet(c.in, nil).Rules); got != c.want {
			t.Errorf("ParseStylesheet(%q)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

// An invalid rule (the context rejects it) still splits the declaration run;
// an invalid at-rule does not, but the run was already flushed before it
// (css-syntax-3 §5.5.5).
func TestInvalidRuleSplitsDeclarations(t *testing.T) {
	opts := &Options{
		ValidQualifiedRule: func(_ Rule, r *QualifiedRule) bool {
			return !strings.Contains(SerializeComponentValues(r.Prelude), "bad")
		},
		ValidAtRule: func(_ Rule, r *AtRule) bool { return r.Name != "bad" },
	}
	cases := []struct{ in, want string }{
		{"a{b:c; .bad{} d:e}", "a{b:c; &{d:e;}}"},
		{"a{b:c; @bad; d:e}", "a{b:c; &{d:e;}}"},
		{"a{.bad{} d:e}", "a{d:e;}"},
	}
	for _, c := range cases {
		if got := dump(ParseStylesheet(c.in, opts).Rules); got != c.want {
			t.Errorf("%q\n got %s\nwant %s", c.in, got, c.want)
		}
	}
	// Context: the validators see the parent rule.
	var parents []string
	opts = &Options{ValidDeclaration: func(p Rule, d *Declaration) bool {
		if q, ok := p.(*QualifiedRule); ok {
			parents = append(parents, strings.TrimSpace(SerializeComponentValues(q.Prelude))+">"+d.Name)
		}
		return true
	}}
	ParseStylesheet("a{x:1; b{y:2}}", opts)
	if strings.Join(parents, ",") != "a>x,b>y" {
		t.Errorf("parents = %v", parents)
	}
}

// css-syntax-3 §5.5.6 consume a declaration.
func TestDeclarations(t *testing.T) {
	cases := []struct{ in, want string }{
		// WPT declarations-trim-whitespace.
		{"--foo-1:bar;", "--foo-1:bar;"},
		{"--foo-2: bar;", "--foo-2:bar;"},
		{"--foo-3:bar ;", "--foo-3:bar;"},
		{"--foo-4: bar ;", "--foo-4:bar;"},
		{"--foo-5: bar !important;", "--foo-5:bar !important;"},
		{"--foo-6: bar !important ;", "--foo-6:bar !important;"},
		{"--foo-7:bar!important;", "--foo-7:bar !important;"},
		{"--foo-8:bar!important ;", "--foo-8:bar !important;"},
		{"--foo-9:bar\n   ", "--foo-9:bar;"},
		// "!important" is ASCII case-insensitive and may contain whitespace.
		{"a: b ! IMPORTANT", "a:b !important;"},
		{"a: b !importantx", "a:b !importantx;"},
		{"a: !important", "a: !important;"},
		// Name case is kept; values are component values.
		{"COLOR: INHERIT", "COLOR:INHERIT;"},
		{"a:1px solid rgb(1,2,3)", "a:1px solid rgb(1,2,3);"},
		{"--x:", "--x:;"},
		// WPT parse-invalid-input.
		{"color: red; }", "color:red;"},
		{`color: "red`, `color:"red";`},
		{"color: red;' ", "color:red;"},
		{"color: red; /*", "color:red;"},
		{"color: attr(", "color:attr();"},
		{"color: ", "color:;"},
		{"color: /*red", "color:;"},
		{"color:: red", "color:: red;"},
		// At-rules in a declaration list are consumed and dropped.
		{"@x { a: b } c: d", "c:d;"},
		// Not an ident, or no colon: skip to ";".
		{"1a: b; c: d", "c:d;"},
		{"a b; c: d", "c:d;"},
		// WPT var-with-blocks (standard properties): a {}-block is only
		// allowed as the whole value.
		{"color:{var(--x)}", "color:{var(--x)};"},
		{"color: { var(--x) }", "color:{ var(--x) };"},
		{"color:var(--x) { }", ""},
		{"color:{ } var(--x)", ""},
		{"color:{ var(--x) } A", ""},
		{"color:A { var(--x) }", ""},
		{"color:{ } !important", "color:{ } !important;"},
		// … but anything goes for custom properties.
		{"--y:var(--x) { }", "--y:var(--x) { };"},
		{"--y:{ } var(--x)", "--y:{ } var(--x);"},
		{"--y:A { var(--x) }", "--y:A { var(--x) };"},
		// Invalid custom property values (unmatched closers, bad tokens).
		{"--y: a ] b; c:d", "c:d;"},
		{"--y: (]) ; c:d", "c:d;"},
		{"--y: url(a b); c:d", "c:d;"},
	}
	for _, c := range cases {
		var b strings.Builder
		dumpDecls(&b, ParseDeclarationList(c.in, nil))
		if got := b.String(); got != c.want {
			t.Errorf("ParseDeclarationList(%q)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestOriginalText(t *testing.T) {
	ds := ParseDeclarationList("--x:  a /* c */ b  !important; --y:{ x } ; --z:", nil)
	if len(ds) != 3 {
		t.Fatalf("got %d decls", len(ds))
	}
	if ds[0].OriginalText != "a /* c */ b" || !ds[0].Important {
		t.Errorf("--x original %q important %v", ds[0].OriginalText, ds[0].Important)
	}
	if ds[1].OriginalText != "{ x }" {
		t.Errorf("--y original %q", ds[1].OriginalText)
	}
	if ds[2].OriginalText != "" || len(ds[2].Value) != 0 {
		t.Errorf("--z original %q", ds[2].OriginalText)
	}
	// WPT escaped-eof: custom property values ending in an escaped EOF.
	for _, c := range []struct {
		src  string
		want Token
	}{
		{"foo { --foo:foo\\", tIdent("foo�")},
		{"foo { --foo:1foo\\", tDim(intT, 1, "foo�")},
		{"foo { --foo:url(foo\\", tURL("foo�")},
		{"foo { --foo:\"foo\\", tStr("foo")},
	} {
		rs := ParseStylesheet(c.src, nil).Rules
		if len(rs) != 1 {
			t.Fatalf("%q: %d rules", c.src, len(rs))
		}
		d := rs[0].(*QualifiedRule).Decls
		if len(d) != 1 || len(d[0].Value) != 1 || !sameToken(c.want, d[0].Value[0].Token) {
			t.Errorf("%q: %s", c.src, dump(rs))
		}
	}
}

// css-syntax-3 §5.5.6 step 8: the unicode-range descriptor is re-tokenized
// with unicode ranges allowed.
func TestUnicodeRangeDescriptor(t *testing.T) {
	rs := ParseStylesheet("@font-face { unicode-range: U+0025-00FF, u+4?? ; font-family: u+a }", nil).Rules
	blk := rs[0].(*AtRule).Block
	ur := blk.Decls[0].Value
	if len(ur) != 4 || !sameToken(tUR(0x25, 0xff), ur[0].Token) || !sameToken(tUR(0x400, 0x4ff), ur[3].Token) {
		t.Errorf("unicode-range value: %s", describe(tokensOf(ur)))
	}
	ff := blk.Decls[1].Value
	if len(ff) != 3 || ff[0].Type != Ident {
		t.Errorf("font-family value: %s", describe(tokensOf(ff)))
	}
}

func tokensOf(vs []ComponentValue) []Token {
	ts := make([]Token, len(vs))
	for i := range vs {
		ts[i] = vs[i].Token
	}
	return ts
}

// css-syntax-3 §5.5.8–§5.5.10: blocks and functions nest; mismatched
// closers inside a block are ordinary tokens; EOF closes everything.
func TestComponentValues(t *testing.T) {
	vs := ParseComponentValues("a(b [c) d] e) {f")
	if len(vs) != 3 {
		t.Fatalf("got %d values", len(vs))
	}
	fn := vs[0]
	if !fn.IsFunction("a") || len(fn.Children) != 5 {
		t.Fatalf("function: %+v", fn)
	}
	sq := fn.Children[2]
	if !sq.IsBlock(LeftBracket) || len(sq.Children) != 4 || sq.Children[1].Type != RightParen {
		t.Errorf("[] block: %s", describe(tokensOf(sq.Children)))
	}
	br := vs[2]
	if !br.IsBlock(LeftBrace) || br.Flags&FlagUnclosed == 0 || len(br.Children) != 1 {
		t.Errorf("{} block: %+v", br)
	}
	if fn.Flags&FlagUnclosed != 0 || fn.Start != 0 || fn.End != 13 {
		t.Errorf("function span %d-%d flags %v", fn.Start, fn.End, fn.Flags)
	}
	// Deep nesting is iterative: no stack growth per level.
	deep := strings.Repeat("(", 200000) + strings.Repeat(")", 200000)
	if v, err := ParseComponentValue(deep); err != nil || !v.IsBlock(LeftParen) {
		t.Errorf("deep nesting: %v", err)
	}
}

func TestEntryPoints(t *testing.T) {
	// parse a rule
	if r, err := ParseRule("  a { b: c }  ", nil); err != nil || dump([]Rule{r}) != "a{b:c;}" {
		t.Errorf("ParseRule: %v %v", r, err)
	}
	for _, bad := range []string{"", "  ", "a{} b{}", "a", "@charset 'x';", "--x:hover{}"} {
		if _, err := ParseRule(bad, nil); err == nil {
			t.Errorf("ParseRule(%q) succeeded", bad)
		}
	}
	if r, err := ParseRule("@media x { a {} }", nil); err != nil || dump([]Rule{r}) != "@media x{a{}}" {
		t.Errorf("ParseRule at-rule: %v %v", r, err)
	}
	// parse a declaration (used by @supports)
	if d, err := ParseDeclaration(" color : red !important ", nil); err != nil || dumpDecl(&d) != "color:red !important" {
		t.Errorf("ParseDeclaration: %v %v", d, err)
	}
	for _, bad := range []string{"", "color", "color: red; x: y", "1: 2"} {
		if _, err := ParseDeclaration(bad, nil); err == nil {
			t.Errorf("ParseDeclaration(%q) succeeded", bad)
		}
	}
	// parse a component value
	if v, err := ParseComponentValue("  calc(1px + 2%)  "); err != nil || !v.IsFunction("calc") || len(v.Children) != 5 {
		t.Errorf("ParseComponentValue: %+v %v", v, err)
	}
	for _, bad := range []string{"", " ", "a b"} {
		if _, err := ParseComponentValue(bad); err == nil {
			t.Errorf("ParseComponentValue(%q) succeeded", bad)
		}
	}
	// parse a list of component values: whitespace is kept.
	if vs := ParseComponentValues(" a  b "); len(vs) != 5 {
		t.Errorf("ParseComponentValues: %d", len(vs))
	}
	// parse a comma-separated list of component values.
	groups := ParseCommaSeparatedComponentValues("a, f(b, c), ,d")
	var parts []string
	for _, g := range groups {
		parts = append(parts, "["+SerializeComponentValues(g)+"]")
	}
	if got := strings.Join(parts, ""); got != "[a][ f(b, c)][ ][d]" {
		t.Errorf("comma list: %s", got)
	}
	// parse a block's contents.
	blk := ParseBlockContents("a:b; .c{} } d:e", nil)
	if got := dump([]Rule{&QualifiedRule{Block: blk}}); got != "{a:b; .c{} &{d:e;}}" {
		t.Errorf("ParseBlockContents: %s", got)
	}
	// Token-input entry point.
	src := Preprocess("x{y:z}")
	p := NewTokenParser(Tokenize(src), src, nil)
	if rs := p.ParseStylesheetContents(); dump(rs) != "x{y:z;}" {
		t.Errorf("token parser: %s", dump(rs))
	}
}

// Nested rules are linear in input size even when each level first looks
// like a declaration ("a:b{…}" is tried as a declaration, then as a rule).
func TestNestingIsLinear(t *testing.T) {
	const depth = 400
	src := strings.Repeat("a:hover{", depth) + strings.Repeat("}", depth)
	rs := ParseStylesheet(src, nil).Rules
	n := 0
	for r := rs[0]; ; n++ {
		q := r.(*QualifiedRule)
		if len(q.Rules) == 0 {
			break
		}
		r = q.Rules[0]
	}
	if n != depth-1 {
		t.Errorf("depth %d, want %d", n, depth-1)
	}
	// Past MaxNesting the innermost blocks are dropped, not crashed on.
	src = strings.Repeat("a{", MaxNesting+50) + strings.Repeat("}", MaxNesting+50)
	if rs := ParseStylesheet(src, nil).Rules; len(rs) != 1 {
		t.Errorf("deep rules: %d top-level rules", len(rs))
	}
}
