package htmlcss

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/qizhanchan/qui"
)

// Incremental-vs-full restyle invariant harness (RFC 0006 P0, audit
// merged/02 §6 step 0).
//
// The invariant: after any mutation, the scoped flush must leave every
// element exactly as a full Restyle of the same DOM would. The harness
// mounts a document, applies a mutation (which flushes incrementally),
// snapshots every element's computed style, generated ::before / ::after
// and laid-out geometry, then runs a full Restyle + layout of the same tree
// and snapshots again. Any difference names the element and the property.

const invViewW, invViewH = 600, 2000

// invDoc is a mounted live document under test.
type invDoc struct {
	eng  *StyleEngine
	root *El
	win  *qui.Window
}

// newInvDoc builds body > (html fragment) with css, mounts it in a test
// window and styles it fully.
func newInvDoc(t testing.TB, html, css string) *invDoc {
	t.Helper()
	eng := NewStyleEngine(css)
	root := eng.NewEl("body")
	root.SetElementChildren(eng.ParseFragment(html))
	eng.SetRoot(root)
	win := qui.NewTestWindow(qui.Size{W: invViewW, H: invViewH})
	win.SetRoot(root)
	eng.Restyle()
	d := &invDoc{eng: eng, root: root, win: win}
	d.layout()
	return d
}

func (d *invDoc) layout() {
	d.root.Layout(qui.Rect{W: invViewW, H: invViewH})
}

// el returns the element with the given id (fatal when missing).
func (d *invDoc) el(t testing.TB, id string) *El {
	t.Helper()
	var found *El
	d.walk(func(e *El, _ string) {
		if found == nil && e.attrs["id"] == id {
			found = e
		}
	})
	if found == nil {
		t.Fatalf("no element #%s", id)
	}
	return found
}

// walk visits every attached element (text segments included) depth-first
// with a readable path label.
func (d *invDoc) walk(fn func(e *El, path string)) {
	var rec func(e *El, path string)
	rec = func(e *El, path string) {
		fn(e, path)
		i := 0
		for _, k := range e.elementKids {
			ke, ok := k.(*El)
			if !ok {
				continue
			}
			i++
			rec(ke, path+">"+elLabel(ke, i))
		}
	}
	rec(d.root, elLabel(d.root, 1))
}

func elLabel(e *El, i int) string {
	if e.isTextSeg() {
		return fmt.Sprintf("#text[%d]", i)
	}
	var b strings.Builder
	b.WriteString(e.tag)
	fmt.Fprintf(&b, "[%d]", i)
	if id := e.attrs["id"]; id != "" {
		b.WriteString("#" + id)
	}
	for _, c := range strings.Fields(e.attrs["class"]) {
		b.WriteString("." + c)
	}
	return b.String()
}

// elSnap is what the harness compares for one element.
type elSnap struct {
	path           string
	cs             *ComputedStyle
	pbText, paText string
	pbCS, paCS     *ComputedStyle
	bounds         qui.Rect
	// placed: e is a widget of the laid-out tree (not folded into an
	// ancestor's inline run, not a text segment), so bounds is its box.
	placed bool
}

type docSnap struct {
	order []*El
	els   map[*El]elSnap
}

// placed reports whether e is laid out as a widget of the document: not a
// text segment or folded into an ancestor's inline run, and reachable from
// the root through widget parents.
func (d *invDoc) placed(e *El) bool {
	if e.isTextSeg() || e.folded {
		return false
	}
	for w := qui.Widget(e); w != nil; w = w.Parent() {
		if w == qui.Widget(d.root) {
			return true
		}
	}
	return false
}

func (d *invDoc) snapshot() docSnap {
	d.layout()
	s := docSnap{els: map[*El]elSnap{}}
	d.walk(func(e *El, path string) {
		s.order = append(s.order, e)
		// The cascade result proper: an element styled through an active
		// layout-changing state rule (El.layoutStateVariant) keeps its
		// resting style in stateBase. Whether the variant is folded into
		// lastCS is bookkeeping the paint path resolves either way; its
		// layout effect shows in the geometry.
		cs := e.lastCS
		if e.lay().stateBase != nil {
			cs = e.lay().stateBase
		}
		s.els[e] = elSnap{path: path, cs: cs, pbText: e.gen().pbText, paText: e.gen().paText,
			pbCS: e.gen().pbCS, paCS: e.gen().paCS, bounds: e.Bounds(), placed: d.placed(e)}
	})
	return s
}

// invOptions tunes check.
type invOptions struct {
	noGeometry bool // compare styles only
}

// check snapshots the incrementally styled document, runs a full Restyle of
// the same DOM and returns every difference ("<path>: <property>: incremental
// X, full Y"), at most 20.
func (d *invDoc) check(opt ...invOptions) []string {
	var o invOptions
	if len(opt) > 0 {
		o = opt[0]
	}
	d.eng.FlushPendingStyles()
	inc := d.snapshot()
	d.eng.Restyle()
	full := d.snapshot()
	var diffs []string
	add := func(s string) {
		if len(diffs) < 20 {
			diffs = append(diffs, s)
		}
	}
	for _, e := range full.order {
		f := full.els[e]
		i, ok := inc.els[e]
		if !ok {
			add(f.path + ": missing from the incremental tree")
			continue
		}
		var out []string
		diffStyle("style", i.cs, f.cs, &out)
		if i.pbText != f.pbText {
			out = append(out, fmt.Sprintf("::before content: incremental %q, full %q", i.pbText, f.pbText))
		}
		if i.paText != f.paText {
			out = append(out, fmt.Sprintf("::after content: incremental %q, full %q", i.paText, f.paText))
		}
		diffStyle("::before", i.pbCS, f.pbCS, &out)
		diffStyle("::after", i.paCS, f.paCS, &out)
		if i.placed != f.placed {
			out = append(out, fmt.Sprintf("placed as a widget: incremental %v, full %v", i.placed, f.placed))
		} else if !o.noGeometry && f.placed && i.bounds != f.bounds {
			out = append(out, fmt.Sprintf("bounds: incremental %v, full %v", i.bounds, f.bounds))
		}
		for _, s := range out {
			add(f.path + ": " + s)
		}
	}
	return diffs
}

// diffStyle appends a line per differing (leaf) property of a and b.
func diffStyle(prefix string, a, b *ComputedStyle, out *[]string) {
	diffValue(prefix, reflect.ValueOf(a), reflect.ValueOf(b), out, 0)
}

// skipStyleField are ComputedStyle fields that carry identity, not style.
var skipStyleField = map[string]bool{
	"customPropsID": true, // interning token for the custom-property table
}

func diffValue(path string, a, b reflect.Value, out *[]string, depth int) {
	if len(*out) >= 8 || depth > 16 {
		return
	}
	report := func(x, y any) {
		*out = append(*out, fmt.Sprintf("%s: incremental %v, full %v", path, x, y))
	}
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			if a.IsNil() != b.IsNil() {
				report(nilness(a), nilness(b))
			}
			return
		}
		if a.Pointer() == b.Pointer() {
			return
		}
		diffValue(path, a.Elem(), b.Elem(), out, depth+1)
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			if a.IsNil() != b.IsNil() {
				report(nilness(a), nilness(b))
			}
			return
		}
		if a.Elem().Type() != b.Elem().Type() {
			report(a.Elem().Type(), b.Elem().Type())
			return
		}
		diffValue(path, a.Elem(), b.Elem(), out, depth+1)
	case reflect.Struct:
		t := a.Type()
		for i := 0; i < t.NumField(); i++ {
			name := t.Field(i).Name
			if skipStyleField[name] {
				continue
			}
			diffValue(path+"."+name, a.Field(i), b.Field(i), out, depth+1)
		}
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			report(fmt.Sprintf("len %d", a.Len()), fmt.Sprintf("len %d", b.Len()))
			return
		}
		for i := 0; i < a.Len(); i++ {
			diffValue(fmt.Sprintf("%s[%d]", path, i), a.Index(i), b.Index(i), out, depth+1)
		}
	case reflect.Map:
		keys := map[string]reflect.Value{}
		for _, k := range a.MapKeys() {
			keys[fmt.Sprint(k)] = k
		}
		for _, k := range b.MapKeys() {
			keys[fmt.Sprint(k)] = k
		}
		names := make([]string, 0, len(keys))
		for name := range keys {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			k := keys[name]
			va, vb := a.MapIndex(k), b.MapIndex(k)
			if !va.IsValid() || !vb.IsValid() {
				*out = append(*out, fmt.Sprintf("%s[%s]: incremental %s, full %s", path, name, mapEntry(va), mapEntry(vb)))
				continue
			}
			diffValue(path+"["+name+"]", va, vb, out, depth+1)
		}
	case reflect.Func:
		if a.IsNil() != b.IsNil() {
			report(nilness(a), nilness(b))
		}
	case reflect.Bool:
		if a.Bool() != b.Bool() {
			report(a.Bool(), b.Bool())
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if a.Int() != b.Int() {
			report(a.Int(), b.Int())
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if a.Uint() != b.Uint() {
			report(a.Uint(), b.Uint())
		}
	case reflect.Float32, reflect.Float64:
		x, y := a.Float(), b.Float()
		if x != y && !(math.IsNaN(x) && math.IsNaN(y)) {
			report(x, y)
		}
	case reflect.String:
		if a.String() != b.String() {
			report(fmt.Sprintf("%q", a.String()), fmt.Sprintf("%q", b.String()))
		}
	case reflect.Invalid:
	default:
		report(a.Kind(), "(uncompared kind)")
	}
}

func nilness(v reflect.Value) string {
	if v.IsNil() {
		return "nil"
	}
	return "set"
}

func mapEntry(v reflect.Value) string {
	if !v.IsValid() {
		return "(absent)"
	}
	if v.Kind() == reflect.String {
		return fmt.Sprintf("%q", v.String())
	}
	return "(present)"
}

// --- mutations --------------------------------------------------------

// kidsOf returns e's element children as *El.
func kidsOf(e *El) []*El {
	var out []*El
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok {
			out = append(out, ke)
		}
	}
	return out
}

// insertAt inserts fresh elements built from html as e's children at i.
func (d *invDoc) insertAt(e *El, i int, html string) {
	kids := append([]qui.Widget(nil), e.elementKids...)
	if i > len(kids) {
		i = len(kids)
	}
	add := d.eng.ParseFragment(html)
	kids = append(kids[:i], append(add, kids[i:]...)...)
	e.SetElementChildren(kids)
}

// removeAt removes e's i-th child (element or text segment).
func (d *invDoc) removeAt(e *El, i int) {
	kids := append([]qui.Widget(nil), e.elementKids...)
	if i < 0 || i >= len(kids) {
		return
	}
	kids = append(kids[:i], kids[i+1:]...)
	e.SetElementChildren(kids)
}

// hover sends e a mouse enter (on) or leave.
func hover(e *El, on bool) {
	kind := qui.EventMouseLeave
	if on {
		kind = qui.EventMouseEnter
	}
	b := e.Bounds()
	e.Handle(qui.NewMouseEvent(kind, b.X+1, b.Y+1, 0, 0))
}

// --- known bugs ---------------------------------------------------------

// invCase is one invariant scenario. known names the audit gap it
// reproduces while the bug stands: the case must still fail (so a fix
// flips it, and the mark is then dropped), and is reported as a skip.
type invCase struct {
	name  string
	html  string
	css   string
	known string
	opt   invOptions
	// mutate applies the mutation(s); each call to step checks the
	// invariant at that point.
	mutate func(t *testing.T, d *invDoc, step func(what string))
}

func runInvCases(t *testing.T, cases []invCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newInvDoc(t, c.html, c.css)
			if diffs := d.check(c.opt); len(diffs) > 0 {
				t.Fatalf("fixture differs from a full restyle before any mutation:\n  %s", strings.Join(diffs, "\n  "))
			}
			var failures []string
			c.mutate(t, d, func(what string) {
				if diffs := d.check(c.opt); len(diffs) > 0 {
					failures = append(failures, "after "+what+":\n    "+strings.Join(diffs, "\n    "))
				}
			})
			switch {
			case c.known != "" && len(failures) > 0:
				t.Skipf("known: %s\n  %s", c.known, strings.Join(failures, "\n  "))
			case c.known != "":
				t.Errorf("known bug %q no longer reproduces: drop its known mark", c.known)
			case len(failures) > 0:
				t.Errorf("incremental restyle differs from full restyle:\n  %s", strings.Join(failures, "\n  "))
			}
		})
	}
}
