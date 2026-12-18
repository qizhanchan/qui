package htmlcss

import "testing"

// ComputedValue reports computed values in Chrome's serialization.
func TestComputedValue(t *testing.T) {
	res := RenderDoc(`<body><div id="p" style="font-size: 20px; color: blue; font-weight: 600">
		<div id="c" style="margin: calc(0.5em + 10px) 1in; border-top: thick solid; border-left-width: thick;
			background-color: hsl(0 100% 50% / 50%); background-position-x: right 10px, center; font-weight: bolder;
			outline-color: currentcolor; width: calc(10px + 2em); min-height: calc(50% + 2px)">x</div></div></body>`, ``, Options{})
	c := res.ByID["c"].(*El)
	for prop, want := range map[string]string{
		"margin-top":            "20px",
		"margin-right":          "96px",
		"margin":                "20px 96px",
		"border-top-width":      "5px",
		"border-left-width":     "0px", // border-left-style is none
		"background-color":      "rgba(255, 0, 0, 0.5)",
		"background-position-x": "calc(100% - 10px), 50%",
		"font-weight":           "900",
		"color":                 "rgb(0, 0, 255)", // inherited
		"outline-color":         "rgb(0, 0, 255)",
		"width":                 "50px",
		"min-height":            "calc(50% + 2px)",
		"font-size":             "20px",
		"z-index":               "auto",
	} {
		if got := c.ComputedValue(nil, prop); got != want {
			t.Errorf("%s = %q, want %q", prop, got, want)
		}
	}
}
