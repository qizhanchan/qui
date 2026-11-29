package htmlcss

// QUI_DEBUG_CENSUS=1: what the live widgets are, and which of their fields
// are ever set.
//
// At most every 20 seconds, after a style flush, the engine walks its
// document (widget children, and an element's own children — the ones a
// run folded or display:none hides have no widget parent) and prints, per
// concrete widget type, how many there are and what they take, then for
// the five largest types every field with the share of instances in which
// it is not zero. A heap profile says which allocation site is large; this
// says why: react.dev's tutorial (2026-11-29) had 17,000 elements of 3.7 KB
// in which all but 330 bytes were fields under 1% of them set, and 9,000
// inline runs that hung off no window. Nested structs of 40 bytes or more
// are listed field by field.

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/qizhanchan/qui"
)

var (
	censusOn   = os.Getenv("QUI_DEBUG_CENSUS") == "1"
	censusLast time.Time
)

type censusType struct {
	n      int
	names  []string
	sizes  []uintptr
	offs   []uintptr
	counts []int
}

func censusNested(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.Size() >= 40 && t.String() != "time.Time"
}

func censusLeaves(t reflect.Type, prefix string, base uintptr, ct *censusType) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if censusNested(f.Type) {
			censusLeaves(f.Type, prefix+f.Name+".", base+f.Offset, ct)
			continue
		}
		ct.names = append(ct.names, prefix+f.Name)
		ct.sizes = append(ct.sizes, f.Type.Size())
		ct.offs = append(ct.offs, base+f.Offset)
	}
}

func censusCount(v reflect.Value, ct *censusType, idx *int) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if censusNested(t.Field(i).Type) {
			censusCount(v.Field(i), ct, idx)
			continue
		}
		if !v.Field(i).IsZero() {
			ct.counts[*idx]++
		}
		*idx++
	}
}

// census prints the report (see the file comment). UI thread.
func (eng *StyleEngine) census() {
	if !censusOn || eng.root == nil || time.Since(censusLast) < 20*time.Second {
		return
	}
	censusLast = time.Now()
	seen := map[qui.Widget]bool{}
	types := map[reflect.Type]*censusType{}
	var walk func(w qui.Widget)
	walk = func(w qui.Widget) {
		if w == nil || seen[w] {
			return
		}
		seen[w] = true
		if v := reflect.ValueOf(w); v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct {
			v = v.Elem()
			ct := types[v.Type()]
			if ct == nil {
				ct = &censusType{}
				censusLeaves(v.Type(), "", 0, ct)
				ct.counts = make([]int, len(ct.names))
				types[v.Type()] = ct
			}
			ct.n++
			idx := 0
			censusCount(v, ct, &idx)
		}
		if c, ok := w.(interface{ Children() []qui.Widget }); ok {
			for _, k := range c.Children() {
				walk(k)
			}
		}
		if e, ok := w.(*El); ok {
			for _, k := range e.elementKids {
				walk(k)
			}
			if r := e.sdom().shadowRoot; r != nil {
				walk(r)
			}
		}
	}
	walk(eng.root)
	var ts []reflect.Type
	for t := range types {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return types[ts[i]].n*int(ts[i].Size()) > types[ts[j]].n*int(ts[j].Size()) })
	var sb strings.Builder
	folded, unparented := 0, 0
	for w := range seen {
		if e, ok := w.(*El); ok {
			if e.folded {
				folded++
			}
			if e.Parent() == nil {
				unparented++
			}
		}
	}
	fmt.Fprintf(&sb, "census: %d widgets; elements folded into a run: %d, without a widget parent: %d\n", len(seen), folded, unparented)
	for i, t := range ts {
		ct := types[t]
		fmt.Fprintf(&sb, "census: == %s n=%d size=%d total=%.1fMB\n", t, ct.n, t.Size(), float64(ct.n)*float64(t.Size())/1e6)
		if i >= 5 {
			continue
		}
		for j, name := range ct.names {
			fmt.Fprintf(&sb, "census:   +%-5d %-4d %6.2f%% %s\n", ct.offs[j], ct.sizes[j], 100*float64(ct.counts[j])/float64(ct.n), name)
		}
	}
	os.Stderr.WriteString(sb.String())
}
