package htmlcss

import "testing"

func TestAbsolutizeLengthsTokens(t *testing.T) {
	c := &unitContext{vp: viewportSize{1000, 500}, cqW: 400, cqH: 200, rem: 20, em: 10, lh: 30, rlh: 24}
	all := unitsViewport | unitsContainer | unitsRem | unitsEm | unitsLh | unitsRlh
	for _, tc := range []struct{ in, want string }{
		{`10vw`, `100px`},
		{`calc(50SVH + 1rem)`, `calc(250px + 20px)`},
		{`url(a10vw.png) 10vw`, `url(a10vw.png) 100px`},
		{`url("x.png") 1dvmin`, `url("x.png") 5px`},
		{`"10vw" 2lh 1rlh`, `"10vw" 60px 24px`},
		{`10cqi 10cqb`, `40px 20px`},
		{`a10vw 2em`, `a10vw 20px`},
		{`10px 1e1vw`, `10px 100px`},
	} {
		if got := absolutizeLengths(tc.in, all, c); got != tc.want {
			t.Errorf("absolutizeLengths(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// css-cascade-5 §7.3.1: inherit takes the computed value; an em length
// resolves against the parent's font size, not the child's (M11).
func TestInheritComputedEm(t *testing.T) {
	dom := ParseHTML(`<div class="p"><div class="c">x</div></div>`)
	styles := resolveStyles(dom, ParseCSS(`.p { font-size: 10px; padding-left: 2em } .c { font-size: 30px; padding-left: inherit }`))
	c := styles[nthOfTag(dom, "div", 1)]
	if got := c.raw["padding-left"]; got != "20px" {
		t.Errorf("inherited padding-left = %q, want 20px", got)
	}
}

// lh / rlh / rem and friends resolve on the element (css-values-4 §6.1.1).
func TestLineRelativeUnits(t *testing.T) {
	dom := ParseHTML(`<html><body><div class="a">x</div></body></html>`)
	styles := resolveStyles(dom, ParseCSS(`html { line-height: 20px } .a { font-size: 10px; line-height: 2; margin-left: 1lh; margin-right: 2rlh }`))
	a := styles[nthOfTag(dom, "div", 0)]
	if got := a.raw["margin-left"]; got != "20px" {
		t.Errorf("1lh = %q, want 20px", got)
	}
	if got := a.raw["margin-right"]; got != "40px" {
		t.Errorf("2rlh = %q, want 40px", got)
	}
}
