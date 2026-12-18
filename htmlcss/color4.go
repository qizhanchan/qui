package htmlcss

import (
	"strings"
)

// CSS Color 4/5 functions beyond rgb()/hsl(): hwb(), lab(), lch(),
// oklab(), oklch(), color-mix() and light-dark(). Colors are produced in
// sRGB (clamped), which is what the renderer paints.

// resolveLightDark rewrites light-dark(a, b) to its light branch: qui
// documents render with color-scheme: light. Done textually at parse
// time so shorthands (`background: light-dark(...)`) see a plain color.
func resolveLightDark(val string) string {
	for {
		low := strings.ToLower(val)
		i := strings.Index(low, "light-dark(")
		if i < 0 {
			return val
		}
		open := i + len("light-dark")
		closeI := matchParen(val, open)
		if closeI < 0 {
			return val
		}
		args := splitTopLevelCommas(val[open+1 : closeI])
		light := ""
		if len(args) > 0 {
			light = strings.TrimSpace(args[0])
		}
		if strings.EqualFold(light, "none") {
			// An image light-dark() keeps a layer: none is a transparent
			// image (Chrome's computed value).
			light = "image(rgba(0, 0, 0, 0))"
		}
		val = val[:i] + light + val[closeI+1:]
	}
}

// matchParen returns the index of the ')' closing the '(' at open.
func matchParen(s string, open int) int {
	depth := 0
	for j := open; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}
