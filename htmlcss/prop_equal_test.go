package htmlcss

import "testing"

// propTablesEqualMemo compares layer by layer when the parents are equal
// and falls back to the full comparison otherwise; it must agree with
// propTablesEqual (flattened contents) in every case.
func TestPropTablesEqualMemo(t *testing.T) {
	root := func(v string) *propTable {
		m := map[string]string{"--c": v}
		for i := 0; i < 200; i++ {
			m["--k"+string(rune('a'+i%26))+string(rune('a'+i/26))] = "x"
		}
		return &propTable{own: m}
	}
	over := func(p *propTable, own map[string]string, gone ...string) *propTable {
		t := &propTable{parent: p, own: own, gone: map[string]bool{}}
		for _, g := range gone {
			t.gone[g] = true
		}
		return t.layer()
	}
	r1, r2, r3 := root("red"), root("red"), root("blue")
	cases := []struct {
		name string
		a, b *propTable
	}{
		{"same roots rebuilt", over(r1, map[string]string{"--a": "1"}), over(r2, map[string]string{"--a": "1"})},
		{"top layer differs", over(r1, map[string]string{"--a": "1"}), over(r2, map[string]string{"--a": "2"})},
		{"parent differs", over(r1, map[string]string{"--a": "1"}), over(r3, map[string]string{"--a": "1"})},
		{"override hides parent difference", over(r1, map[string]string{"--c": "g"}), over(r3, map[string]string{"--c": "g"})},
		{"removal", over(r1, map[string]string{"--a": "1"}, "--c"), over(r2, map[string]string{"--a": "1"})},
		{"two layers", over(over(r1, map[string]string{"--a": "1"}), map[string]string{"--b": "2"}), over(over(r2, map[string]string{"--a": "1"}), map[string]string{"--b": "2"})},
	}
	for _, c := range cases {
		eng := &StyleEngine{}
		want := mapsEqual(c.a.flat(), c.b.flat())
		if got := propTablesEqual(c.a, c.b); got != want {
			t.Errorf("%s: propTablesEqual = %v, want %v", c.name, got, want)
		}
		if got := eng.propTablesEqualMemo(c.a, c.b); got != want {
			t.Errorf("%s: propTablesEqualMemo = %v, want %v", c.name, got, want)
		}
		if got := eng.propTablesEqualMemo(c.a, c.b); got != want {
			t.Errorf("%s: memoized second answer = %v, want %v", c.name, got, want)
		}
	}
}

func mapsEqual(a, b map[string]string) bool {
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
