package htmlcss

import "testing"

func TestMediaQueries(t *testing.T) {
	for _, c := range []struct {
		q    string
		want bool
	}{
		{"", true},
		{"all", true},
		{"screen and (min-width: 700px)", true},
		{"print", false},
		{"not print", true},
		{"only screen and (max-width: 600px)", false},
		{"(400px <= width <= 900px)", true},
		{"(width > 50em)", false}, // em is 16px in a query
		{"(orientation: landscape)", true},
		{"(aspect-ratio: 4/3)", true},
		{"(min-aspect-ratio: 16/9)", false},
		{"(hover) and (pointer: fine)", true},
		{"(prefers-color-scheme: dark)", false},
		{"(prefers-reduced-motion)", false},
		{"not (prefers-reduced-motion)", true},
		{"(color)", true},
		{"(monochrome)", false},
		{"(min-resolution: 1dppx)", true},
		{"(resolution: 96dpi)", true},
		{"(unknown-feature)", false},
		{"not (unknown-feature)", false}, // unknown stays unknown under not
		{"(foo(bar)) or (min-width: 1px)", true},
		{"(width: 800px) and (height: 600px)", true},
		{"(400px < width) or (width < 100px)", true},
		{"(min-width: 100px) and (max-width: 200px), (min-width: 700px)", true},
		{"screen and (min-width: 100px) or (max-width: 200px)", false}, // or after a media type: invalid
		{"(width > calc(50rem - 1px))", true},
		{"(-webkit-min-device-pixel-ratio: 1)", true},
	} {
		if got := mediaMatchesSize(c.q, 800, 600); got != c.want {
			t.Errorf("@media %s = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestContainerQueries(t *testing.T) {
	inline := &Node{queryContainer: true, containerWidth: 500}
	size := &Node{queryContainer: true, containerWidth: 500, containerSize: true, containerHeight: 200}
	for _, c := range []struct {
		node *Node
		q    string
		want bool
	}{
		{inline, "(min-width: 400px)", true},
		{inline, "(inline-size > 600px)", false},
		{inline, "(height > 100px)", false}, // no block-axis containment: unknown
		{inline, "not (height > 100px)", false},
		{size, "(height > 100px)", true},
		{size, "(orientation: landscape)", true},
		{size, "(aspect-ratio > 2)", true},
		{size, "card (width >= 500px) and (block-size < 300px)", true},
	} {
		if got := containerNodeMatches(c.q, c.node); got != c.want {
			t.Errorf("@container %s = %v, want %v", c.q, got, c.want)
		}
	}
}
