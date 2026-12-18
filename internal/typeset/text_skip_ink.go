package typeset

import (
	"slices"

	gtfont "github.com/qizhanchan/qui/third_party/typesetting/font"

	"github.com/qizhanchan/qui/internal/gfx"
)

// InkGaps returns the x-intervals where the glyphs of text (shaped as one
// line with the pen at x, baseline) have ink inside the band [y0, y1],
// each widened by pad: where text-decoration-skip-ink: auto interrupts an
// underline or overline (css-text-decor-4 §2.6). Sorted and merged.
func InkGaps(text string, spec gfx.Font, x, baseline, y0, y1, pad float32) [][2]float32 {
	line, ok := ShapeSingleLine([]rune(text), spec, TextDirectionAuto)
	if !ok {
		return nil
	}
	var gaps [][2]float32
	penX := x
	identity := func(p gfx.Point) gfx.Point { return p }
	for _, ri := range VisualRunOrder(line.Runs) {
		run := &line.Runs[ri]
		for _, g := range run.Glyphs {
			if g.GlyphID != gtfont.EmptyGlyph {
				path := gfx.NewPath()
				AppendGlyphOutline(path, run, g, penX, baseline, spec)
				if lo, hi, ok := bandExtent(path.Flatten(identity), y0, y1); ok {
					gaps = append(gaps, [2]float32{lo - pad, hi + pad})
				}
			}
			penX += FixedToPx(g.Advance)
		}
	}
	return mergeIntervals(gaps)
}

// bandExtent is the horizontal extent of the outline's parts that lie
// within [y0, y1]: every segment clipped to the band.
func bandExtent(polys [][]gfx.Point, y0, y1 float32) (lo, hi float32, ok bool) {
	add := func(x float32) {
		if !ok {
			lo, hi, ok = x, x, true
			return
		}
		lo, hi = min(lo, x), max(hi, x)
	}
	for _, poly := range polys {
		for i := range poly {
			a, b := poly[i], poly[(i+1)%len(poly)]
			if a.Y > b.Y {
				a, b = b, a
			}
			if b.Y < y0 || a.Y > y1 {
				continue
			}
			at := func(y float32) float32 {
				if b.Y == a.Y {
					return a.X
				}
				return a.X + (b.X-a.X)*(y-a.Y)/(b.Y-a.Y)
			}
			add(at(max(a.Y, y0)))
			add(at(min(b.Y, y1)))
		}
	}
	return lo, hi, ok
}

func mergeIntervals(iv [][2]float32) [][2]float32 {
	if len(iv) < 2 {
		return iv
	}
	slices.SortFunc(iv, func(a, b [2]float32) int {
		switch {
		case a[0] < b[0]:
			return -1
		case a[0] > b[0]:
			return 1
		}
		return 0
	})
	out := [][2]float32{iv[0]}
	for _, g := range iv[1:] {
		last := &out[len(out)-1]
		if g[0] <= last[1] {
			last[1] = max(last[1], g[1])
			continue
		}
		out = append(out, g)
	}
	return out
}

// splitByGaps returns the parts of [x, x+w] outside the gaps.
func splitByGaps(x, w float32, gaps [][2]float32) [][2]float32 {
	var out [][2]float32
	cur := x
	end := x + w
	for _, g := range gaps {
		if g[1] <= cur || g[0] >= end {
			continue
		}
		if g[0] > cur {
			out = append(out, [2]float32{cur, g[0]})
		}
		cur = max(cur, g[1])
	}
	if cur < end {
		out = append(out, [2]float32{cur, end})
	}
	return out
}
