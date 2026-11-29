package htmlcss

import (
	"strconv"
	"strings"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
)

// Relative lengths are made absolute on tokens (css-values-4 §6, Blink's
// CSSToLengthConversionData): every <dimension-token> whose unit depends on
// a context — the viewport, a size container, the root or the element's
// font, line heights — is rewritten to px against the conversion context
// of the element being computed. Working on tokens means a unit inside a
// string or a url() is never touched, and a number glued to an identifier
// (`a10vw`) is never mistaken for a length.

// unitGroups selects which units absolutizeLengths resolves.
type unitGroups uint16

const (
	unitsViewport  unitGroups = 1 << iota // vw vh vi vb vmin vmax and their s/l/d variants
	unitsContainer                        // cqw cqh cqi cqb cqmin cqmax
	unitsRem                              // rem
	unitsEm                               // em
	unitsFont                             // ch ex ic cap (the element's font)
	unitsRootFont                         // rch rex ric rcap (the root's font)
	unitsLh                               // lh
	unitsRlh                              // rlh
)

// unitContext is the conversion data for one element's lengths.
type unitContext struct {
	vp       viewportSize
	cqW, cqH float32 // the size container's content box (or the small viewport)
	rem, em  float32
	font     qui.Font // ch / ex / ic / cap
	rootFont qui.Font // rch / rex / ric / rcap
	lh, rlh  float32  // computed line-height in px, the element's and the root's

	// lhOf computes lh on first use when set (a normal line-height reads
	// font metrics).
	lhOf   *ComputedStyle
	lhFont qui.Font

	fontM, rootM fontUnitMetrics
}

// fontUnitMetrics caches a font's ch, ex, ic and cap.
type fontUnitMetrics struct {
	done              bool
	ch, ex, ic, capHt float32
}

func (m *fontUnitMetrics) of(f qui.Font) *fontUnitMetrics {
	if m.done {
		return m
	}
	m.done = true
	if f.Size <= 0 {
		f.Size = zeroFontSize
	}
	// css-values-4 §6.1.1: ch is the advance of "0", ex the x-height, ic
	// the advance of "水", cap the cap height; each falls back as the spec
	// says when the font lacks the metric (0.5em, 0.5em, 1em, ascent).
	m.ch = qui.RuneAdvance('0', f)
	if m.ch <= 0 {
		m.ch = f.Size / 2
	}
	met := qui.FontMetricsFor(f)
	m.ex = float32(met.XHeight) / 64
	if m.ex <= 0 {
		m.ex = f.Size / 2
	}
	m.capHt = float32(met.CapHeight) / 64
	if m.capHt <= 0 {
		m.capHt = float32(met.Ascent) / 64
	}
	if m.capHt <= 0 {
		m.capHt = f.Size * 0.7
	}
	m.ic = qui.RuneAdvance('水', f)
	if m.ic <= 0 {
		m.ic = f.Size
	}
	return m
}

// unitGroup classifies a dimension's unit (ASCII case-insensitive).
func unitGroup(unit string) (unitGroups, bool) {
	switch strings.ToLower(unit) {
	case "vw", "vh", "vi", "vb", "vmin", "vmax",
		"svw", "svh", "svi", "svb", "svmin", "svmax",
		"lvw", "lvh", "lvi", "lvb", "lvmin", "lvmax",
		"dvw", "dvh", "dvi", "dvb", "dvmin", "dvmax":
		return unitsViewport, true
	case "cqw", "cqh", "cqi", "cqb", "cqmin", "cqmax":
		return unitsContainer, true
	case "rem":
		return unitsRem, true
	case "em":
		return unitsEm, true
	case "ch", "ex", "ic", "cap":
		return unitsFont, true
	case "rch", "rex", "ric", "rcap":
		return unitsRootFont, true
	case "lh":
		return unitsLh, true
	case "rlh":
		return unitsRlh, true
	}
	return 0, false
}

// unitPx is the length of one unit in px.
func (c *unitContext) unitPx(unit string) float32 {
	u := strings.ToLower(unit)
	switch u {
	case "rem":
		return c.rem
	case "em":
		return c.em
	case "lh":
		if c.lhOf != nil {
			c.lh, c.lhOf = lineHeightPx(c.lhOf, c.lhFont), nil
		}
		return c.lh
	case "rlh":
		return c.rlh
	case "ch":
		return c.fontM.of(c.font).ch
	case "ex":
		return c.fontM.of(c.font).ex
	case "ic":
		return c.fontM.of(c.font).ic
	case "cap":
		return c.fontM.of(c.font).capHt
	case "rch":
		return c.rootM.of(c.rootFont).ch
	case "rex":
		return c.rootM.of(c.rootFont).ex
	case "ric":
		return c.rootM.of(c.rootFont).ic
	case "rcap":
		return c.rootM.of(c.rootFont).capHt
	}
	ref, _ := c.axisPx(unit)
	return ref / 100
}

// axisPx is the axis length a viewport or container unit is a percentage
// of. qui has no writing modes: the inline axis is horizontal. The small,
// large and dynamic viewports are the same (no retractable UI).
func (c *unitContext) axisPx(unit string) (float32, bool) {
	u := strings.ToLower(unit)
	if !strings.HasPrefix(u, "cq") && !strings.Contains(u, "v") {
		return 0, false
	}
	w, h := c.vp[0], c.vp[1]
	if strings.HasPrefix(u, "cq") {
		w, h = c.cqW, c.cqH
		u = u[2:]
	} else {
		u = strings.TrimLeft(u, "sld")
		u = strings.TrimPrefix(u, "v")
	}
	var ref float32
	switch u {
	case "w", "i":
		ref = w
	case "h", "b":
		ref = h
	case "min":
		ref = min(w, h)
	case "max":
		ref = max(w, h)
	}
	return ref, true
}

// absolutizeLengths rewrites the lengths of the selected unit groups in a
// declaration value to px.
func absolutizeLengths(val string, groups unitGroups, c *unitContext) string {
	if !mayHaveUnit(val, groups) {
		return val
	}
	p := csssyntax.NewParser(val, nil)
	vs := p.ParseComponentValues()
	src := p.Source()
	var b strings.Builder
	if !absolutizeList(src, vs, 0, len(src), groups, c, &b) {
		return val
	}
	return b.String()
}

// absolutizeList writes src[from:to], whose component values are vs, with
// the selected dimensions rewritten. It reports whether anything changed.
func absolutizeList(src string, vs []csssyntax.ComponentValue, from, to int, groups unitGroups, c *unitContext, b *strings.Builder) bool {
	changed := false
	at := from
	for k := range vs {
		cv := &vs[k]
		start, end := int(cv.Start), int(cv.End)
		switch {
		case cv.Type == csssyntax.Dimension:
			g, ok := unitGroup(cv.Unit())
			if !ok || g&groups == 0 {
				continue
			}
			b.WriteString(src[at:start])
			px := float32(cv.Num) * c.unitPx(cv.Unit())
			if per, ok := c.axisPx(cv.Unit()); ok {
				px = float32(cv.Num) / 100 * per // the percentage, as the spec divides
			}
			b.WriteString(strconv.FormatFloat(float64(px), 'f', -1, 32))
			b.WriteString("px")
			at, changed = end, true
		case len(cv.Children) > 0 && !cv.IsFunction("url") && !cv.IsFunction("src"):
			var inner strings.Builder
			inStart := int(cv.Children[0].Start)
			inEnd := int(cv.Children[len(cv.Children)-1].End)
			if !absolutizeList(src, cv.Children, inStart, inEnd, groups, c, &inner) {
				continue
			}
			b.WriteString(src[at:inStart])
			b.WriteString(inner.String())
			at, changed = inEnd, true
		}
	}
	b.WriteString(src[at:to])
	return changed
}

// mayHaveUnit is a cheap pre-check: a digit or '.' followed by a letter
// that starts one of the selected units.
func mayHaveUnit(val string, groups unitGroups) bool {
	for i := 0; i+1 < len(val); i++ {
		c := val[i]
		if c == '"' || c == '\'' || c == 'u' || c == 'U' {
			// A string or a url() holds no dimension: a mask image given as
			// a data: URL — tens of kilobytes of base64, set anew every
			// video frame — is full of digits followed by letters.
			if j := skipStringOrURL(val, i); j > i {
				i = j - 1
				continue
			}
		}
		if !(c >= '0' && c <= '9' || c == '.') {
			continue
		}
		switch val[i+1] | 0x20 {
		case 'v', 's', 'l', 'd':
			if groups&(unitsViewport|unitsLh) != 0 {
				return true
			}
		case 'c':
			if groups&(unitsContainer|unitsFont) != 0 {
				return true
			}
		case 'r':
			if groups&(unitsRem|unitsRootFont|unitsRlh) != 0 {
				return true
			}
		case 'e':
			if groups&(unitsEm|unitsFont) != 0 {
				return true
			}
		case 'i':
			if groups&unitsFont != 0 {
				return true
			}
		}
	}
	return false
}

// skipStringOrURL returns the index just past the string or url() token
// starting at val[i], or i when none starts there (css-syntax-3 §4.3.5,
// §4.3.6; an unterminated one runs to the end).
func skipStringOrURL(val string, i int) int {
	c := val[i]
	if c == '"' || c == '\'' {
		for j := i + 1; j < len(val); j++ {
			switch val[j] {
			case '\\':
				j++
			case c:
				return j + 1
			}
		}
		return len(val)
	}
	if len(val)-i < 4 || !strings.EqualFold(val[i:i+4], "url(") || i > 0 && isNameByte(val[i-1]) {
		return i
	}
	j := i + 4
	for j < len(val) && (val[j] == ' ' || val[j] == '\t' || val[j] == '\n') {
		j++
	}
	if j < len(val) && (val[j] == '"' || val[j] == '\'') {
		j = skipStringOrURL(val, j)
	}
	for ; j < len(val); j++ {
		switch val[j] {
		case '\\':
			j++
		case ')':
			return j + 1
		}
	}
	return len(val)
}

func isNameByte(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' || c >= 0x80
}

// absolutizeMap rewrites the selected units in every property of m except
// custom properties (whose values are token sequences, css-variables-1
// §2) and the skip list. m is changed in place.
func absolutizeMap(m map[string]string, groups unitGroups, c *unitContext, skip ...string) {
	for k, v := range m {
		if strings.HasPrefix(k, "--") || (len(skip) > 0 && containsString(skip, k)) {
			continue
		}
		if nv := absolutizeLengths(v, groups, c); nv != v {
			m[k] = nv
		}
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// lineHeightPx is the computed line-height in px of a style (lh): a
// length, a multiple of the font size, or normal's font metrics.
func lineHeightPx(cs *ComputedStyle, f qui.Font) float32 {
	switch {
	case cs.LineHeightPx > 0:
		return cs.LineHeightPx
	case cs.LineHeight > 0:
		return cs.LineHeight * cs.FontSize
	case cs.LineHeight < 0:
		return 0
	}
	if f.Size <= 0 {
		return cs.FontSize * 1.2
	}
	return qui.NaturalLineHeight(f)
}
