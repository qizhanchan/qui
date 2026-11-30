package htmlcss

import (
	"reflect"
	"strings"
	"sync"
	"unsafe"
)

// Comparing two computed styles while ignoring some of their properties —
// "the same but for the mask", "the same as far as children inherit" —
// used to copy both styles (1.7 KB each), rebuild their declaration maps
// without the ignored keys and run reflect.DeepEqual over the copies. A
// video page whose player sets a new mask image every frame and restyles
// its comments did that thousands of times a second: about a sixth of the
// renderer's allocations, and so of its garbage collection. styleEqual
// compares in place, field by field, skipping what a styleEq says to.

// styleEq says what styleEqual ignores.
type styleEq struct {
	skip   []bool            // by ComputedStyle field index
	rawKey func(string) bool // declarations (raw) to ignore; nil: none
	// states: compare the state variants (Hover, …) under the same
	// rules; false ignores them.
	states bool
}

// styleField is one field of ComputedStyle as styleEqual reads it.
type styleField struct {
	off  uintptr
	typ  reflect.Type
	kind reflect.Kind
}

var (
	styleFieldsOnce sync.Once
	styleFields     []styleField
	styleFieldIndex map[string]int
	// the fields styleEqual handles itself
	styleRawField   int
	styleStateField [7]int
)

func styleFieldTable() {
	styleFieldsOnce.Do(func() {
		t := reflect.TypeOf(ComputedStyle{})
		styleFields = make([]styleField, t.NumField())
		styleFieldIndex = make(map[string]int, t.NumField())
		for i := range styleFields {
			f := t.Field(i)
			styleFields[i] = styleField{off: f.Offset, typ: f.Type, kind: f.Type.Kind()}
			styleFieldIndex[f.Name] = i
		}
		styleRawField = styleFieldIndex["raw"]
		for i, n := range []string{"Hover", "Focus", "Active", "FocusVisible", "AncestorHover", "AncestorFocus", "AncestorActive"} {
			styleStateField[i] = styleFieldIndex[n]
		}
	})
}

// newStyleEq returns a styleEq skipping the named fields (unknown names
// panic: a renamed field must not silently become compared).
func newStyleEq(states bool, rawKey func(string) bool, fields ...string) *styleEq {
	styleFieldTable()
	q := &styleEq{skip: make([]bool, len(styleFields)), rawKey: rawKey, states: states}
	q.skipFields(fields...)
	return q
}

func (q *styleEq) skipFields(fields ...string) {
	for _, n := range fields {
		i, ok := styleFieldIndex[n]
		if !ok {
			panic("htmlcss: styleEq: no ComputedStyle field " + n)
		}
		q.skip[i] = true
	}
}

// styleEqual reports whether a and b are equal but for what q ignores —
// what reflect.DeepEqual of copies with those fields zeroed and those
// declarations deleted reported (a nil and an empty declaration map are
// equal here).
func styleEqual(a, b *ComputedStyle, q *styleEq) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if !rawEqual(a.raw, b.raw, q.rawKey) {
		return false
	}
	pa, pb := unsafe.Pointer(a), unsafe.Pointer(b)
	for i := range styleFields {
		if q.skip[i] || i == styleRawField {
			continue
		}
		f := &styleFields[i]
		x, y := unsafe.Add(pa, f.off), unsafe.Add(pb, f.off)
		if isStateField(i) {
			if q.states && !styleEqual(*(**ComputedStyle)(x), *(**ComputedStyle)(y), q) {
				return false
			}
			continue
		}
		if !fieldEqual(f, x, y) {
			return false
		}
	}
	return true
}

func isStateField(i int) bool {
	for _, s := range styleStateField {
		if s == i {
			return true
		}
	}
	return false
}

func fieldEqual(f *styleField, x, y unsafe.Pointer) bool {
	switch f.kind {
	case reflect.Bool:
		return *(*bool)(x) == *(*bool)(y)
	case reflect.Int:
		return *(*int)(x) == *(*int)(y)
	case reflect.Int8, reflect.Uint8:
		return *(*uint8)(x) == *(*uint8)(y)
	case reflect.Int16, reflect.Uint16:
		return *(*uint16)(x) == *(*uint16)(y)
	case reflect.Int32, reflect.Uint32:
		return *(*uint32)(x) == *(*uint32)(y)
	case reflect.Int64, reflect.Uint64, reflect.Uint, reflect.Uintptr:
		return *(*uint64)(x) == *(*uint64)(y)
	case reflect.Float32:
		return *(*float32)(x) == *(*float32)(y) // NaN unequal, as DeepEqual
	case reflect.Float64:
		return *(*float64)(x) == *(*float64)(y)
	case reflect.String:
		return *(*string)(x) == *(*string)(y)
	case reflect.Pointer, reflect.Map:
		if *(*unsafe.Pointer)(x) == *(*unsafe.Pointer)(y) {
			return true
		}
	}
	// Pointers to the two fields: DeepEqual of those compares what they
	// hold, deeply, and boxing a pointer allocates nothing.
	return reflect.DeepEqual(reflect.NewAt(f.typ, x).Interface(), reflect.NewAt(f.typ, y).Interface())
}

// rawEqual compares two declaration maps but for the keys skip names.
func rawEqual(a, b map[string]string, skip func(string) bool) bool {
	if skip == nil {
		if len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || w != v {
				return false
			}
		}
		return true
	}
	na := 0
	for k, v := range a {
		if skip(k) {
			continue
		}
		na++
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	nb := 0
	for k := range b {
		if !skip(k) {
			nb++
		}
	}
	return na == nb
}

// The views compared by the restyle walk (each was a function building a
// copy of the style; see the comment at their use).
var (
	// widgetStyleView: custom properties only affect widgets through the
	// declarations that consume them.
	eqWidget = newStyleEq(true, nil, "customProps", "restOf")
	// stripMask: the mask image.
	eqButMask = newStyleEq(true, func(k string) bool {
		return strings.HasPrefix(k, "mask") || strings.HasPrefix(k, "-webkit-mask")
	}, "customProps", "restOf", "Mask")
	// stripInteraction: cursor and user-select.
	eqButInteraction = newStyleEq(true, func(k string) bool {
		return k == "cursor" || k == "user-select" || k == "-webkit-user-select"
	}, "customProps", "restOf", "Cursor", "HasCursor", "NoSelect")
	// stripPointerEvents: pointer-events.
	eqButPointerEvents = newStyleEq(true, func(k string) bool { return k == "pointer-events" },
		"customProps", "restOf", "PointerNone")
	// inheritView: the element's own box sizes.
	eqInherit = newStyleEq(true, func(k string) bool { return boxSizeProp[k] }, inheritViewSkips...)
)

var inheritViewSkips = []string{"customPropsID", "restOf",
	"Width", "HasWidth", "Height", "HasHeight", "WidthPct", "HeightPct",
	"MinWidth", "MinHeight", "MaxWidth", "MaxHeight",
	"MinWidthPct", "MinHeightPct", "MaxWidthPct", "MaxHeightPct"}
