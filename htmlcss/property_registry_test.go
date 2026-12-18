package htmlcss

import "testing"

func TestPropertySyntax(t *testing.T) {
	for _, c := range []struct {
		syntax, value string
		ok            bool
	}{
		{"<length>", "10px", true},
		{"<length>", "red", false},
		{"<length>+", "1px 2px", true},
		{"<length>#", "1px, 2px", true},
		{"<color> | none", "none", true},
		{"<color> | none", "#fff", true},
		{"<transform-list>", "rotate(10deg) scale(2)", true},
		{"*", "anything at all", true},
		{"<integer>", "1.5", false},
	} {
		ps, ok := parsePropertySyntax(c.syntax)
		if !ok {
			t.Errorf("syntax %q did not parse", c.syntax)
			continue
		}
		if got := ps.matches(c.value); got != c.ok {
			t.Errorf("%q matches %q = %v, want %v", c.syntax, c.value, got, c.ok)
		}
	}
	for _, bad := range []string{"", "<lenght>", "<transform-list>+", "inherit", "<length> |", "<length"} {
		if _, ok := parsePropertySyntax(bad); ok {
			t.Errorf("syntax %q parsed, want invalid", bad)
		}
	}
}

func TestAtPropertyValidation(t *testing.T) {
	sheet := ParseCSS(`
@property --ok { syntax: "<length>"; inherits: false; initial-value: 4px }
@property --rel { syntax: "<length>"; inherits: false; initial-value: 4em }
@property --noinit { syntax: "<length>"; inherits: false }
@property --any { syntax: "*"; inherits: true }
@property --badinh { syntax: "*"; inherits: maybe }
@property --ident { syntax: <length>; inherits: false; initial-value: 1px }`)
	for name, want := range map[string]bool{"--ok": true, "--rel": false, "--noinit": false, "--any": true, "--badinh": false, "--ident": false} {
		if _, got := sheet.Properties[name]; got != want {
			t.Errorf("%s registered = %v, want %v", name, got, want)
		}
	}
}

// A declared value missing the syntax is invalid at computed-value time;
// registered lengths compute to px and inherit as px.
func TestRegisteredComputedValues(t *testing.T) {
	dom := ParseHTML(`<div class="p"><div class="c">x</div></div>`)
	styles := resolveStyles(dom, ParseCSS(`
@property --len { syntax: "<length>"; inherits: true; initial-value: 3px }
@property --col { syntax: "<color>"; inherits: false; initial-value: red }
.p { font-size: 10px; --len: 2em; --col: 12px }
.c { font-size: 20px; --col: var(--len) }`))
	p, c := styles[nthOfTag(dom, "div", 0)], styles[nthOfTag(dom, "div", 1)]
	if got := cpGet(p.customProps, "--len"); got != "20px" {
		t.Errorf("parent --len = %q, want 20px", got)
	}
	if got := cpGet(c.customProps, "--len"); got != "20px" {
		t.Errorf("child --len = %q, want inherited 20px", got)
	}
	if got := cpGet(p.customProps, "--col"); got != "red" {
		t.Errorf("parent --col = %q, want initial red (12px is not a color)", got)
	}
	if got := cpGet(c.customProps, "--col"); got != "red" {
		t.Errorf("child --col = %q, want initial red after substitution", got)
	}
}

func cpGet(t *propTable, k string) string { v, _ := t.get(k); return v }
