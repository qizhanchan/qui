package htmlcss

import "testing"

// css-nesting-1 §3.3 (merged audit 01:M14): declarations that follow a
// nested rule form a nested declarations rule of their own, after it in
// the cascade order, so `color: green` below beats the `&` rule.
func TestNestedDeclarationsKeepSourceOrder(t *testing.T) {
	sheet := ParseCSS(`.a { color: red; & { color: blue } color: green }`)
	var got []string
	for _, r := range sheet.Rules {
		for _, d := range r.Declarations {
			got = append(got, d.Value)
		}
	}
	want := []string{"red", "blue", "green"}
	if len(got) != len(want) {
		t.Fatalf("declarations %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("declarations %v, want %v (source order)", got, want)
		}
	}
}
