// rarefy moves rarely-set fields of a struct into lazily allocated side
// structs and rewrites every access in the package (tests included): reads
// become X.g().f, writes X.gMut().f, and a plain statement `X.f = <literal>`
// becomes a guarded write, so that resetting a field never allocates its
// group. It was written for htmlcss.El (el_rare.go, 2026-11-29: 3712 → 1960
// bytes); el.cfg is the grouping used then, kept as a record — those
// fields have moved, so it cannot be run again as it is.
//
//	cd tools/rarefy && GOFLAGS=-mod=mod go build -o /tmp/rarefy .
//	/tmp/rarefy -dir ../../htmlcss -type El -config my.cfg            # dry run: prints the side structs
//	/tmp/rarefy -dir ../../htmlcss -type El -config my.cfg -out ../../htmlcss/el_more.go -w
//
// config: one line per group, "group field field ..."; the group name is the
// accessor (g() / gMut()), the struct is el<Group>, its pointer field gp —
// add `gp *elGroup` to the struct and the imports to the generated file by
// hand. A separate module (it needs golang.org/x/tools, which qui does not
// vendor); packages are type-checked from source.
//
// What it cannot do for you: writes of computed values and multi-value
// assignments are rewritten to gMut() as they are, and one that runs for
// every element (a reset in applyComputed) makes every element allocate
// the group. Find them with QUI_DEBUG_CENSUS=1 (the gp fields' share) and
// guard them by hand: `if g := e.gp; g != nil { g.a, g.b = "", nil }`.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

type edit struct {
	pos, end int
	text     string
}

func main() {
	dir := flag.String("dir", ".", "package directory")
	typ := flag.String("type", "El", "struct type")
	cfg := flag.String("config", "", "group config")
	out := flag.String("out", "", "file for the generated side structs")
	write := flag.Bool("w", false, "write files")
	flag.Parse()

	groupOf := map[string]string{}
	var groups []string
	f, err := os.Open(*cfg)
	check(err)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 2 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		groups = append(groups, fs[0])
		for _, n := range fs[1:] {
			if groupOf[n] != "" {
				fatal("field %s listed twice", n)
			}
			groupOf[n] = fs[0]
		}
	}

	pkgs, err := packages.Load(&packages.Config{Mode: packages.LoadAllSyntax, Dir: *dir, Tests: true}, ".")
	check(err)
	var pkg *packages.Package
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			fatal("load: %v", p.Errors)
		}
		if strings.Contains(p.ID, ".test]") && !strings.HasSuffix(p.PkgPath, "_test") {
			pkg = p
		}
	}
	if pkg == nil {
		pkg = pkgs[0]
	}
	obj := pkg.Types.Scope().Lookup(*typ)
	st := obj.Type().Underlying().(*types.Struct)
	moved := map[*types.Var]string{}
	for i := 0; i < st.NumFields(); i++ {
		if g := groupOf[st.Field(i).Name()]; g != "" {
			moved[st.Field(i)] = g
		}
	}
	for n := range groupOf {
		found := false
		for v := range moved {
			if v.Name() == n {
				found = true
			}
		}
		if !found {
			fatal("no field %s in %s", n, *typ)
		}
	}

	edits := map[string][]edit{}
	src := map[string][]byte{}
	fset := pkg.Fset
	off := func(p token.Pos) int { return fset.Position(p).Offset }
	stats := map[string]int{}
	groupText := map[string]*bytes.Buffer{}
	for _, g := range groups {
		groupText[g] = &bytes.Buffer{}
	}

	for _, file := range pkg.Syntax {
		name := fset.Position(file.Pos()).Filename
		b, err := os.ReadFile(name)
		check(err)
		src[name] = b
		var stack []ast.Node
		ast.Inspect(file, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			// The struct definition: cut the moved fields out.
			if ts, ok := n.(*ast.TypeSpec); ok && ts.Name.Name == *typ {
				stx := ts.Type.(*ast.StructType)
				for _, fld := range stx.Fields.List {
					g := ""
					for i, nm := range fld.Names {
						gi := groupOf[nm.Name]
						if i > 0 && gi != g {
							fatal("declaration of %s mixes groups", nm.Name)
						}
						g = gi
					}
					if g == "" {
						continue
					}
					start, end := fld.Pos(), fld.End()
					if fld.Doc != nil {
						start = fld.Doc.Pos()
					}
					if fld.Comment != nil {
						end = fld.Comment.End()
					}
					s, e := off(start), off(end)
					for s > 0 && (b[s-1] == '\t' || b[s-1] == ' ') {
						s--
					}
					if e < len(b) && b[e] == '\n' {
						e++
					}
					groupText[g].Write(b[s:e])
					edits[name] = append(edits[name], edit{s, e, ""})
				}
				return true
			}
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			sl := pkg.TypesInfo.Selections[sel]
			if sl == nil || sl.Kind() != types.FieldVal {
				return true
			}
			v, _ := sl.Obj().(*types.Var)
			g := moved[v]
			if g == "" {
				return true
			}
			if isWrite(pkg.TypesInfo, sel, stack) {
				// A plain statement `X.f = lit`: guard it, so that a reset
				// never allocates the group.
				if len(stack) >= 3 {
					as, ok := stack[len(stack)-2].(*ast.AssignStmt)
					if ok && as.Tok == token.ASSIGN && len(as.Lhs) == 1 && as.Lhs[0] == ast.Expr(sel) && simpleValue(as.Rhs[0]) &&
						sideEffectFree(sel.X) && !containsMoved(pkg.TypesInfo, sel.X, moved) && inStmtList(stack[len(stack)-3], as) {
						x := string(b[off(sel.X.Pos()):off(sel.X.End())])
						rhs := string(b[off(as.Rhs[0].Pos()):off(as.Rhs[0].End())])
						stats["guarded"]++
						edits[name] = append(edits[name], edit{off(as.Pos()), off(as.End()),
							fmt.Sprintf("if %s.%s().%s != %s {\n%s.%sMut().%s = %s\n}", x, g, sel.Sel.Name, rhs, x, g, sel.Sel.Name, rhs)})
						stack = stack[:len(stack)-1]
						return false
					}
				}
				stats["write"]++
				edits[name] = append(edits[name], edit{off(sel.X.End()), off(sel.X.End()), "." + g + "Mut()"})
				return true
			}
			stats["read"]++
			edits[name] = append(edits[name], edit{off(sel.X.End()), off(sel.X.End()), "." + g + "()"})
			return true
		})
	}

	// The side structs and accessors.
	var gen bytes.Buffer
	fmt.Fprintf(&gen, "package %s\n\n", pkg.Name)
	for _, g := range groups {
		tn := "el" + strings.ToUpper(g[:1]) + g[1:]
		fmt.Fprintf(&gen, "type %s struct {\n%s}\n\nvar zero%s %s\n\n", tn, groupText[g].String(), tn[2:], tn)
		fmt.Fprintf(&gen, "func (e *%s) %s() *%s {\n\tif e.%sp != nil {\n\t\treturn e.%sp\n\t}\n\treturn &zero%s\n}\n\n", *typ, g, tn, g, g, tn[2:])
		fmt.Fprintf(&gen, "func (e *%s) %sMut() *%s {\n\tif e.%sp == nil {\n\t\te.%sp = new(%s)\n\t}\n\treturn e.%sp\n}\n\n", *typ, g, tn, g, g, tn, g)
	}
	fmt.Fprintf(os.Stderr, "reads %d writes %d guarded %d\n", stats["read"], stats["write"], stats["guarded"])
	if !*write {
		os.Stdout.Write(gen.Bytes())
		return
	}
	for name, es := range edits {
		sort.Slice(es, func(i, j int) bool {
			if es[i].pos != es[j].pos {
				return es[i].pos > es[j].pos
			}
			return es[i].end > es[j].end
		})
		b := src[name]
		last := len(b) + 1
		for _, e := range es {
			if e.end > last {
				fatal("%s: overlapping edits at %d", name, e.pos)
			}
			b = append(b[:e.pos:e.pos], append([]byte(e.text), b[e.end:]...)...)
			last = e.pos
		}
		check(os.WriteFile(name, b, 0o644))
	}
	if *out != "" {
		check(os.WriteFile(*out, gen.Bytes(), 0o644))
	}
}

// isWrite reports whether the field selected by sel is modified or has its
// address taken in its context.
func isWrite(info *types.Info, sel *ast.SelectorExpr, path []ast.Node) bool {
	var top ast.Expr = sel
	i := len(path) - 2 // path[len-1] == sel
	for ; i >= 0; i-- {
		switch p := path[i].(type) {
		case *ast.ParenExpr:
			top = p
			continue
		case *ast.SelectorExpr:
			if p.X == top {
				if s := info.Selections[p]; s != nil {
					if s.Kind() == types.FieldVal && !isPointer(info.TypeOf(top)) {
						top = p
						continue
					}
					if s.Kind() == types.MethodVal && !isPointer(info.TypeOf(top)) {
						if sig, ok := s.Obj().Type().(*types.Signature); ok && sig.Recv() != nil && isPointer(sig.Recv().Type()) {
							return true // implicit &
						}
					}
				}
			}
		case *ast.IndexExpr:
			if p.X == top {
				if _, ok := info.TypeOf(top).Underlying().(*types.Array); ok {
					top = p
					continue
				}
			}
		case *ast.SliceExpr:
			if p.X == top {
				if _, ok := info.TypeOf(top).Underlying().(*types.Array); ok {
					return true
				}
			}
		}
		break
	}
	if i < 0 {
		return false
	}
	switch p := path[i].(type) {
	case *ast.AssignStmt:
		for _, l := range p.Lhs {
			if l == top {
				return true
			}
		}
	case *ast.IncDecStmt:
		return p.X == top
	case *ast.UnaryExpr:
		return p.Op == token.AND && p.X == top
	case *ast.RangeStmt:
		return p.Key == top || p.Value == top
	}
	return false
}

func inStmtList(parent ast.Node, st ast.Stmt) bool {
	var list []ast.Stmt
	switch p := parent.(type) {
	case *ast.BlockStmt:
		list = p.List
	case *ast.CaseClause:
		list = p.Body
	case *ast.CommClause:
		list = p.Body
	}
	for _, s := range list {
		if s == st {
			return true
		}
	}
	return false
}

func isPointer(t types.Type) bool {
	if t == nil {
		return false
	}
	_, ok := t.Underlying().(*types.Pointer)
	return ok
}

func simpleValue(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return v.Name == "nil" || v.Name == "true" || v.Name == "false"
	case *ast.UnaryExpr:
		return v.Op == token.SUB && simpleValue(v.X)
	}
	return false
}

func sideEffectFree(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return sideEffectFree(v.X)
	case *ast.ParenExpr:
		return sideEffectFree(v.X)
	case *ast.StarExpr:
		return sideEffectFree(v.X)
	}
	return false
}

func containsMoved(info *types.Info, e ast.Expr, moved map[*types.Var]string) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if sl := info.Selections[s]; sl != nil {
				if v, ok := sl.Obj().(*types.Var); ok && moved[v] != "" {
					found = true
				}
			}
		}
		return true
	})
	return found
}

func check(err error) {
	if err != nil {
		fatal("%v", err)
	}
}

func fatal(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "rarefy: "+f+"\n", a...)
	os.Exit(1)
}
