package cssprops

import (
	"sort"
	"strings"
	"testing"
)

// blinkKnownMissing are Blink properties with no propdef in the CSSWG
// drafts (testdata/blink_report.txt). They are SVG 2 / MathML properties
// (defined outside csswg-drafts), -webkit- legacy properties Blink keeps
// for web compatibility, and experiments behind runtime flags.
var blinkKnownMissing = strings.Fields(`
	-alternative-line-clamp-shorthand -alternative-webkit-line-clamp-longhand
	-alternative-webkit-line-clamp-shorthand
	-webkit-border-horizontal-spacing -webkit-border-image -webkit-border-vertical-spacing
	-webkit-box-align -webkit-box-decoration-break -webkit-box-direction -webkit-box-flex
	-webkit-box-ordinal-group -webkit-box-orient -webkit-box-pack -webkit-box-reflect
	-webkit-column-break-after -webkit-column-break-before -webkit-column-break-inside
	-webkit-font-smoothing -webkit-line-break -webkit-locale
	-webkit-mask-box-image -webkit-mask-box-image-outset -webkit-mask-box-image-repeat
	-webkit-mask-box-image-slice -webkit-mask-box-image-source -webkit-mask-box-image-width
	-webkit-mask-position-x -webkit-mask-position-y -webkit-perspective-origin-x
	-webkit-perspective-origin-y -webkit-rtl-ordering -webkit-ruby-position
	-webkit-tap-highlight-color -webkit-text-combine -webkit-text-decorations-in-effect
	-webkit-text-fill-color -webkit-text-orientation -webkit-text-security -webkit-text-stroke
	-webkit-text-stroke-color -webkit-text-stroke-width -webkit-transform-origin-x
	-webkit-transform-origin-y -webkit-transform-origin-z -webkit-user-drag -webkit-user-modify
	-webkit-writing-mode
	animation-navigation-behavior app-region buffered-rendering color-interpolation
	color-rendering cx cy d grid-lanes grid-lanes-direction grid-lanes-pack
	marker marker-end marker-mid marker-start math-depth math-shift math-style
	max-content-sizing origin-trial-test-property page-margin-safety page-orientation
	paint-order path-length r rx ry shape-rendering stop-color stop-opacity text-anchor
	text-rendering touch-action vector-effect x y`)

func TestTableHeader(t *testing.T) {
	if SpecCommit != "804b7b0" {
		t.Errorf("SpecCommit = %q, want 804b7b0", SpecCommit)
	}
	if n := len(Properties()); n < 700 {
		t.Errorf("only %d spec properties", n)
	}
}

// TestBlinkCoverage: every Blink property name is in the spec table
// (directly or through an alias) or listed as known-missing.
func TestBlinkCoverage(t *testing.T) {
	known := map[string]bool{}
	for _, n := range blinkKnownMissing {
		known[n] = true
	}
	var missing []string
	for _, b := range BlinkProperties() {
		if b.DescriptorOnly {
			continue
		}
		if b.AliasFor != "" {
			if _, ok := Blink(b.AliasFor); !ok {
				t.Errorf("alias %s -> %s: target unknown to Blink", b.Name, b.AliasFor)
			}
			continue
		}
		if _, ok := Lookup(b.Name); ok {
			if known[b.Name] {
				t.Errorf("%s is listed as known-missing but the table has it now", b.Name)
			}
			continue
		}
		if !known[b.Name] {
			missing = append(missing, b.Name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("Blink properties neither in the table nor known-missing: %v", missing)
	}
}

func TestLookup(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"color", "color"},
		{"COLOR", "color"},
		{"-webkit-box-shadow", "box-shadow"}, // Blink alias
		{"word-wrap", "overflow-wrap"},       // css-text-4 legacy name alias
		{"font-stretch", "font-width"},       // css-fonts-4 legacy name alias
		{"grid-gap", "gap"},
	} {
		p, ok := Lookup(tc.in)
		if !ok || p.Name != tc.want {
			t.Errorf("Lookup(%q) = %v, %v; want %s", tc.in, p, ok, tc.want)
		}
	}
	if _, ok := Lookup("no-such-property"); ok {
		t.Error("Lookup(no-such-property) succeeded")
	}
}

// TestMetadata spot-checks fields against the specs.
func TestMetadata(t *testing.T) {
	check := func(name string, f func(p *Property) bool, what string) {
		t.Helper()
		p, ok := Lookup(name)
		if !ok {
			t.Fatalf("%s missing", name)
		}
		if !f(p) {
			t.Errorf("%s: %s; got %+v", name, what, *p)
		}
	}
	check("color", func(p *Property) bool { return p.Inherited && p.Module == "css-color-4" }, "inherited, css-color-4")
	check("margin-top", func(p *Property) bool { return !p.Inherited && p.Initial == "0" && p.LogicalGroup == "margin" }, "margin logical group")
	check("background", func(p *Property) bool {
		return p.Shorthand && p.LonghandSource == "blink" && contains(p.Longhands, "background-color")
	}, "shorthand with Blink longhands")
	check("white-space", func(p *Property) bool { return p.Shorthand && p.Module == "css-text-4" }, "css-text-4 shorthand")
	check("top", func(p *Property) bool { return strings.Contains(p.Value, "<anchor()>") && len(p.Extensions) > 0 }, "anchor() partial merged")
	check("z-index", func(p *Property) bool { return p.Module == "css2" && !strings.Contains(p.Value, "inherit") }, "CSS 2 grammar without inherit")
	check("grid-template-areas", func(p *Property) bool { return p.AnimationType == "discrete" }, "discrete animation")
	check("animation", func(p *Property) bool { return p.CanonicalOrder == "per grammar" }, "canonical order")
	for _, p := range Properties() {
		if p.Value == "" {
			t.Errorf("%s has no value grammar", p.Name)
		}
		if p.Shorthand && len(p.Longhands) == 0 && p.Name != "all" {
			// Spec-only shorthands without a heuristic longhand list are
			// reported, not fatal.
			t.Logf("shorthand %s (%s) has no longhand list", p.Name, p.Module)
		}
	}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// knownUnresolved are <type>s the specs define only in prose that no
// supplement covers yet (css-speech-1 voice types and a few drafts).
var knownUnresolved = strings.Fields(`age animation-action decibel fade() gender id semitones
	size-keyword target-name timeline-range-center-subject voice-family-name`)

// TestGrammarsResolve parses every property grammar and production and
// checks that every <type> they reference resolves.
func TestGrammarsResolve(t *testing.T) {
	m := &matcher{reg: defaultRegistry()}
	for _, p := range Properties() {
		g, err := Grammar(p.Name)
		if err != nil {
			t.Errorf("%s: %v (%s)", p.Name, err, p.Value)
			continue
		}
		walkTypes(m, g, map[*Node]bool{})
	}
	for name, p := range Productions() {
		if _, err := ParseGrammar(p.Grammar); err != nil {
			t.Logf("production %s (%s) does not parse: %v", name, p.Module, err)
		}
	}
	known := map[string]bool{}
	for _, k := range knownUnresolved {
		known[k] = true
	}
	var got []string
	for k := range m.unresolved {
		if !known[k] {
			got = append(got, k)
		}
	}
	sort.Strings(got)
	if len(got) > 0 {
		t.Errorf("unresolved types: %v", got)
	}
}

func walkTypes(m *matcher, n *Node, seen map[*Node]bool) {
	if n == nil || seen[n] {
		return
	}
	seen[n] = true
	if n.Kind == NodeType {
		var g *Node
		if n.Property {
			g = m.reg.propertyGrammar(n.Name)
		} else if primitives[strings.ToLower(n.Name)] == nil {
			g = m.reg.production(n.Name)
		} else {
			return
		}
		if g == nil {
			m.unresolve(n.Name)
		}
		walkTypes(m, g, seen)
	}
	for _, c := range n.Children {
		walkTypes(m, c, seen)
	}
}
