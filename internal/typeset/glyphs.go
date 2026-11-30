package typeset

import (
	"github.com/qizhanchan/qui/third_party/typesetting/di"
	gtfont "github.com/qizhanchan/qui/third_party/typesetting/font"
	gtot "github.com/qizhanchan/qui/third_party/typesetting/font/opentype"
	"github.com/qizhanchan/qui/third_party/typesetting/shaping"

	"github.com/qizhanchan/qui/internal/gfx"
)

// Glyph-level shaping for layouts that place glyphs themselves (SVG text:
// per-character positions, rotation, text on a path).

// ShapedGlyph is one glyph of a shaped line, in visual order.
type ShapedGlyph struct {
	// Cluster is the index of the first rune of the glyph's cluster in
	// the shaped text; Runes is how many runes the cluster spans.
	Cluster, Runes int
	// Advance and the offsets are in pixels; YOffset is upward.
	Advance, XOffset, YOffset float32
	RTL                       bool

	run  *shaping.Output
	gid  gtfont.GID
	spec gfx.Font
}

// ShapeGlyphs shapes text as one line (rtl picks the base direction) and
// returns its glyphs in visual order.
func ShapeGlyphs(text []rune, spec gfx.Font, rtl bool) []ShapedGlyph {
	dir := TextDirectionLTR
	if rtl {
		dir = TextDirectionRTL
	}
	line, ok := ShapeSingleLine(text, spec, dir)
	if !ok {
		return nil
	}
	var out []ShapedGlyph
	for _, ri := range VisualRunOrder(line.Runs) {
		run := &line.Runs[ri]
		rtlRun := run.Direction.Progression() == di.TowardTopLeft
		for _, g := range run.Glyphs {
			out = append(out, ShapedGlyph{
				Cluster: g.ClusterIndex, Runes: g.RuneCount,
				Advance: FixedToPx(g.Advance), XOffset: FixedToPx(g.XOffset), YOffset: FixedToPx(g.YOffset),
				RTL: rtlRun, run: run, gid: g.GlyphID, spec: spec,
			})
		}
	}
	return out
}

// OutlineOp is a glyph outline command.
type OutlineOp uint8

const (
	OutlineMove OutlineOp = iota
	OutlineLine
	OutlineQuad
	OutlineCubic
	OutlineClose
)

// HasOutline reports a glyph drawn by an outline (not a bitmap or color
// glyph, not the empty glyph).
func (g *ShapedGlyph) HasOutline() bool {
	if g.run == nil || g.gid == gtfont.EmptyGlyph {
		return false
	}
	_, ok := g.run.Face.GlyphData(g.gid).(gtfont.GlyphOutline)
	return ok
}

// Outline emits the glyph's contours in pixels relative to its pen
// position (offsets included), y down; pts holds 1, 2 or 3 points.
func (g *ShapedGlyph) Outline(emit func(op OutlineOp, pts []float32)) {
	if g.run == nil {
		return
	}
	outline, ok := g.run.Face.GlyphData(g.gid).(gtfont.GlyphOutline)
	if !ok {
		return
	}
	scale := FixedToPx(g.run.Size) / float32(g.run.Face.Upem())
	ox, oy := g.XOffset, -g.YOffset
	slant := SyntheticItalic(g.run.Face, g.spec)
	var buf [6]float32
	pt := func(i int, p gtot.SegmentPoint) {
		x := ox + p.X*scale
		y := oy - p.Y*scale
		if slant {
			x += p.Y * scale * ItalicFallbackShearFactor
		}
		buf[2*i], buf[2*i+1] = x, y
	}
	open := false
	for _, s := range outline.Segments {
		switch s.Op {
		case gtot.SegmentOpMoveTo:
			if open {
				emit(OutlineClose, nil)
			}
			open = true
			pt(0, s.Args[0])
			emit(OutlineMove, buf[:2])
		case gtot.SegmentOpLineTo:
			pt(0, s.Args[0])
			emit(OutlineLine, buf[:2])
		case gtot.SegmentOpQuadTo:
			pt(0, s.Args[0])
			pt(1, s.Args[1])
			emit(OutlineQuad, buf[:4])
		case gtot.SegmentOpCubeTo:
			pt(0, s.Args[0])
			pt(1, s.Args[1])
			pt(2, s.Args[2])
			emit(OutlineCubic, buf[:6])
		}
	}
	if open {
		emit(OutlineClose, nil)
	}
}

// LineMetrics are a font's metrics for decorations and baselines, in
// pixels; positions are distances above the alphabetic baseline.
type LineMetrics struct {
	Ascent, Descent             float32 // both positive
	UnderlinePosition           float32 // typically negative
	UnderlineThickness          float32
	StrikethroughPosition       float32
	StrikethroughThickness      float32
	XHeight, CapHeight          float32
	HasXHeight, HasCapHeight    bool
	HasUnderline, HasStrikeLine bool
}

// FontLineMetrics reads the primary face's line metrics at spec's size.
func FontLineMetrics(spec gfx.Font) LineMetrics {
	var m LineMetrics
	m.Ascent, m.Descent = FontVerticalMetrics(spec)
	line, ok := ShapeSingleLine([]rune("x"), spec, TextDirectionLTR)
	if !ok || len(line.Runs) == 0 || line.Runs[0].Face == nil {
		return m
	}
	run := &line.Runs[0]
	face := run.Face
	scale := FixedToPx(run.Size) / float32(face.Upem())
	get := func(metric gtfont.LineMetric) float32 { return face.LineMetric(metric) * scale }
	m.UnderlinePosition, m.UnderlineThickness = get(gtfont.UnderlinePosition), get(gtfont.UnderlineThickness)
	m.HasUnderline = m.UnderlineThickness > 0
	m.StrikethroughPosition, m.StrikethroughThickness = get(gtfont.StrikethroughPosition), get(gtfont.StrikethroughThickness)
	m.HasStrikeLine = m.StrikethroughThickness > 0
	m.XHeight, m.CapHeight = get(gtfont.XHeight), get(gtfont.CapHeight)
	m.HasXHeight, m.HasCapHeight = m.XHeight > 0, m.CapHeight > 0
	return m
}
