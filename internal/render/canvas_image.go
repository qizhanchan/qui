package render

import (
	"image"
	"image/color"
	stddraw "image/draw"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/typeset"
)

// imageCanvas is the frontend Canvas. It owns the state stack (matrix +
// clip), does DrawShape switch dispatch, and projects logical inputs
// to physical pixels — then delegates ALL rasterization to a
// RasterBackend. The CPU reference backend (cpuBackend) writes into
// an *image.RGBA; a future gpuBackend issues GL draw calls.
//
// Value-receiver methods with pointer-inside mutation (via `*CanvasState`
// and the `layers` tracker pointer) so copies still share state — same
// convention the pre-refactor imageCanvas used.
type imageCanvas struct {
	*gfx.CanvasState
	// backend is where pixels actually get produced. Never nil in a
	// well-constructed canvas; the constructor helpers (Begin /
	// NewImageCanvas / NewImageCanvasForTest) wire a cpuBackend by
	// default.
	Backend RasterBackend
	// layers tracks the frontend-side (save-depth, clip-mask) pairs so
	// Restore knows when to pop and pass the right mask to
	// backend.PopLayer. Pointer so value-copies of ImageCanvas share
	// the stack — matches the earlier `*layerStack` convention.
	Layers *frontendLayerTracker
}

// frontendLayerTracker records what the frontend needs to know about
// each active layer — the state-stack depth at which it was pushed,
// and any clip mask attached by ClipPath. The BACKEND owns the actual
// layer buffers / FBOs.
type frontendLayerTracker struct {
	entries []frontendLayerEntry
}

type frontendLayerEntry struct {
	saveDepth int
	mask      *image.Alpha
	// lazyMask is a ClipPath mask a picture recording rasterizes at
	// playback instead.
	lazyMask *pathMask
}

func newFrontendLayerTracker() *frontendLayerTracker { return &frontendLayerTracker{} }

// SaveLayer composes:
//  1. State-stack Save + narrow clip to bounds.
//  2. backend.PushLayer with the physical bounds and the clip in effect.
//  3. Record (saveDepth, nil-mask) in the frontend tracker.
//
// Returns the depth to pass to RestoreTo. See canvas_layer.go for the
// composite-time paint semantics.
//
// **The clip applies to the COMPOSITE, not to the layer's content — and
// for a filtered layer those are different rects.** An unfiltered layer
// is pixel-local: a pixel of the result depends only on the same pixel of
// the content, so allocating (and clipping) to bounds ∩ clip is a free
// win. An ImageFilter breaks that — the blur at a pixel reads its
// NEIGHBORS. Feed it a slice cut at the dirty rect and it blurs the cut
// edge, so a partial repaint renders a shadow the full repaint never
// would. Filtered layers therefore get the whole of `bounds` as both
// allocation and content clip, and the outer clip is re-applied at
// composite time by the backend.
// RastersImmediately implements ImmediateCanvas: a canvas over a raster
// backend writes pixels as it draws; one over a PictureRecorder keeps the
// images it is given for later playback.
func (c imageCanvas) RastersImmediately() bool {
	_, rec := c.Backend.(*PictureRecorder)
	return !rec
}

// LayerDepth is how many offscreen layers (SaveLayer, ClipPath) are open:
// 0 means draws land in the canvas's own target. A widget that punches a
// hole for something composited under the frame (ClearRect) can only do so
// there — inside a layer the hole would be in the layer's pixels, and
// compositing the layer back would not clear the frame.
func (c imageCanvas) LayerDepth() int {
	if c.Layers == nil {
		return 0
	}
	return len(c.Layers.entries)
}

func (c imageCanvas) SaveLayer(bounds gfx.Rect, paint gfx.Paint) int {
	if c.Backend == nil || c.Layers == nil {
		// Degenerate — still balance the state stack.
		depth := c.CanvasState.Save()
		c.CanvasState.ClipRect(bounds)
		return depth
	}
	top := c.TopCopy()
	physBounds := top.Matrix.TransformRect(bounds)
	physAlloc := top.Clip.Intersect(physBounds)
	if paint.ImageFilter != nil {
		physAlloc = physBounds.Intersect(c.CanvasState.SurfaceBounds())
		physAlloc = filterLayerCrop(physAlloc, top.Clip, paint.ImageFilter)
	}
	physRect := rectToPixelRectOut(physAlloc)
	depth := c.CanvasState.Save()
	c.CanvasState.ClipRect(bounds)
	if paint.ImageFilter != nil {
		// Widen the content clip back to the layer itself: everything drawn
		// into it is cropped to `clip` when it composites, so nothing
		// escapes — it just gets to influence the filter first.
		c.CanvasState.SetClip(physAlloc)
	}
	c.Backend.PushLayer(physRect, rectToPixelRectOut(top.Clip), paint)
	c.Layers.entries = append(c.Layers.entries, frontendLayerEntry{saveDepth: depth})
	// A layer starts with an open AA clip; the clip it was saved under
	// applies when it composites back (as Skia's saveLayer).
	c.CanvasState.SetAAClip(nil)
	c.syncAAClip()
	return depth
}

// ClipPath narrows the current clip to the interior of `path`
// (non-zero winding + AA). Push a default-paint layer sized to the
// path's transformed bounds, then attach an alpha coverage mask
// rasterized from the same path. The mask lives on the frontend
// tracker; backend.PopLayer receives it at composite time and applies
// DstIn semantics.
func (c imageCanvas) ClipPath(path *gfx.Path) {
	if c.Backend == nil || c.Layers == nil || path == nil || path.IsEmpty() {
		return
	}
	// Compute physical bounds + mask BEFORE pushing so we can capture
	// the outer matrix. After SaveLayer the top-of-stack is the newly
	// pushed frame with a narrower clip.
	logicalBounds := path.Bounds()
	top := c.TopCopy()
	physBounds := top.Matrix.TransformRect(logicalBounds)
	physClip := top.Clip.Intersect(physBounds)
	physRect := image.Rect(
		int(math.Floor(float64(physClip.X))),
		int(math.Floor(float64(physClip.Y))),
		int(math.Ceil(float64(physClip.X+physClip.W))),
		int(math.Ceil(float64(physClip.Y+physClip.H))),
	)
	project := func(p gfx.Point) gfx.Point { return top.Matrix.TransformPoint(p) }
	subs := path.Flatten(project)
	// A recording keeps the path and rasterizes the mask at playback (on
	// a raster worker), not here.
	rec, recording := c.Backend.(*PictureRecorder)
	var mask *image.Alpha
	if !recording {
		mask = rasterizePathToAlpha(subs, physRect)
	}
	// SaveLayer with default paint — composite step just blits mask-
	// multiplied content through SrcOver / Alpha=1.
	c.SaveLayer(logicalBounds, gfx.Paint{})
	if n := len(c.Layers.entries); n > 0 {
		c.Layers.entries[n-1].mask = mask
		if recording {
			c.Layers.entries[n-1].lazyMask = rec.maskSpec(subs, physRect)
		}
	}
}

// restoreLayers pops any layer frames whose saveDepth ≥ keepDepth,
// letting the backend composite each back onto its parent using the
// paint remembered at PushLayer time and the mask attached by
// ClipPath (if any). Called from Restore / RestoreTo BEFORE unwinding
// the state stack — matches Skia's contract that composite reads the
// layer's own clip/matrix.
func (c imageCanvas) restoreLayers(keepDepth int) {
	if c.Layers == nil || c.Backend == nil {
		return
	}
	for len(c.Layers.entries) > 0 {
		top := c.Layers.entries[len(c.Layers.entries)-1]
		if top.saveDepth < keepDepth {
			return
		}
		c.Layers.entries = c.Layers.entries[:len(c.Layers.entries)-1]
		if top.lazyMask != nil {
			if rec, ok := c.Backend.(*PictureRecorder); ok {
				rec.popLayerPathMask(top.lazyMask)
				continue
			}
		}
		// The layer composites under the AA clip of the frame it was saved
		// from, not its own open one.
		if b, ok := c.Backend.(*CPUBackend); ok && top.saveDepth >= 1 && top.saveDepth <= len(c.CanvasState.Stack) {
			b.aa = c.CanvasState.Stack[top.saveDepth-1].AA
		}
		c.Backend.PopLayer(top.mask)
	}
}

// Restore overrides the promoted CanvasState.Restore so layer-aware
// composite runs before the state stack unwinds.
func (c imageCanvas) Restore() {
	if c.CanvasState == nil {
		return
	}
	if len(c.CanvasState.Stack) <= 1 {
		return
	}
	c.restoreLayers(len(c.CanvasState.Stack) - 1)
	c.CanvasState.Restore()
	c.syncAAClip()
}

// RestoreTo overrides the promoted CanvasState.RestoreTo. Composites
// every layer pushed at depth ≥ the target depth before unwinding.
func (c imageCanvas) RestoreTo(depth int) {
	if c.CanvasState == nil {
		return
	}
	if depth < 1 {
		depth = 1
	}
	if depth >= len(c.CanvasState.Stack) {
		return
	}
	c.restoreLayers(depth)
	c.CanvasState.RestoreTo(depth)
	c.syncAAClip()
}

// Clear sets the CURRENT CLIP (not the entire framebuffer) to `color`.
// This matches the pre-refactor semantics — Window.Step relies on
// Clear-clipped-to-dirty-region so a partial repaint (e.g. hover) leaves
// the rest of the framebuffer intact from the previous frame. Calling
// backend.Clear directly would wipe everything and defeat retained
// rendering.
func (c imageCanvas) Clear(color gfx.Color) {
	if c.Backend == nil {
		return
	}
	dst := rectToPixelRect(c.ClipBounds())
	if dst.Empty() {
		return
	}
	// Replace, don't blend: an opaque fill overwrites on its own; any
	// other color first takes the pixels back to transparent.
	if color.A < 1 {
		c.Backend.ClearRect(dst)
	}
	if color.A > 0 {
		c.Backend.FillRect(dst, color)
	}
}

// ClearRect makes rect transparent — the 2D layer's hole a GL-composited
// widget shows through. A rotated transform clears the axis-aligned
// bounds of the transformed rect.
func (c imageCanvas) ClearRect(rect gfx.Rect) {
	if c.Backend == nil {
		return
	}
	top := c.TopCopy()
	if top.Clip.IsEmpty() {
		return
	}
	dst := rectToPixelRect(top.Matrix.TransformRect(rect)).Intersect(rectToPixelRect(top.Clip))
	if dst.Empty() {
		return
	}
	c.Backend.ClearRect(dst)
}

// DrawShape is the single rasterization entry point. Every shape +
// paint combination dispatches here; the public convenience methods
// (FillRect / StrokeRoundedRect / …) build a (shape, paint) pair and
// forward. Adding a new visual property to Paint means touching ONE
// switch, not eight method tables.
func (c imageCanvas) DrawShape(shape gfx.Shape, paint gfx.Paint) {
	if c.Backend == nil {
		return
	}
	// Fill primitives with a shader route through the path rasterizer so
	// gradient handling lives in exactly one place. Strokes always use
	// Paint.Color — Paint.Shader is fill-only in v1.
	shaderFill := paint.Shader != nil && paint.Style != gfx.PaintStroke
	// A zero-alpha color paints nothing (see gfx.Canvas); erasing is
	// ClearRect's job.
	if !shaderFill && paint.Color.A <= 0 {
		return
	}
	top := c.TopCopy()
	// The clip starts as the surface bounds, so an empty one means
	// "clipped away entirely". Stop here: the GPU backend reads a
	// zero-size clip as "no clip" and would paint the whole shape.
	if top.Clip.IsEmpty() {
		return
	}
	s := top.Matrix.AvgScale()
	axisAligned := top.Matrix.IsAxisAligned()
	switch sh := shape.(type) {
	case gfx.ShapeRect:
		if !axisAligned || shaderFill {
			// Rotated rect / shader-fill rect → convert to a closed Path
			// and fall through to the path rasterizer.
			path := gfx.NewPath().AddRect(gfx.Rect(sh))
			c.DrawShape(gfx.ShapePath{Path: path}, paint)
			return
		}
		physR := projectAxisAlignedRect(top.Matrix, gfx.Rect(sh))
		if paint.Style == gfx.PaintStroke {
			if paint.StrokeWidth <= 0 {
				return
			}
			c.Backend.StrokeRect(physR, top.Clip, paint.Color, paint.StrokeWidth*s)
			return
		}
		dst := rectToPixelRect(physR).Intersect(rectToPixelRect(top.Clip))
		if dst.Empty() {
			return
		}
		c.Backend.FillRect(dst, paint.Color)
	case gfx.ShapeRRect:
		if !axisAligned || shaderFill {
			path := gfx.NewPath().AddRRect(sh.Rect, sh.Radius)
			c.DrawShape(gfx.ShapePath{Path: path}, paint)
			return
		}
		physRect, physRadius := projectAARoundedShape(top.Matrix, sh.Rect, sh.Radius)
		if paint.Style == gfx.PaintStroke {
			if paint.StrokeWidth <= 0 {
				return
			}
			c.Backend.StrokeRoundedRect(physRect, physRadius, top.Clip, paint.Color, paint.StrokeWidth*s)
			return
		}
		c.Backend.FillRoundedRect(physRect, physRadius, top.Clip, paint.Color)
	case gfx.ShapeLine:
		c.Backend.DrawLine(
			top.Matrix.TransformPoint(sh.P1),
			top.Matrix.TransformPoint(sh.P2),
			top.Clip, paint.Color, paint.StrokeWidth*s, paint.Cap,
		)
	case gfx.ShapePolyline:
		if len(sh) < 2 {
			return
		}
		// Project points to physical, then dispatch as a single-sub
		// path stroke so join / cap options come through uniformly.
		pts := make([]gfx.Point, len(sh))
		for i, p := range sh {
			pts[i] = top.Matrix.TransformPoint(p)
		}
		c.Backend.StrokePath([][]gfx.Point{pts}, []bool{false}, rectToPixelRect(top.Clip),
			paint.StrokeWidth*s, paint)
	case gfx.ShapePath:
		if sh.Path == nil || sh.Path.IsEmpty() {
			return
		}
		pxClip := rectToPixelRect(top.Clip)
		if pxClip.Empty() {
			return
		}
		project := func(p gfx.Point) gfx.Point { return top.Matrix.TransformPoint(p) }
		subs := sh.Path.Flatten(project)
		if paint.Style == gfx.PaintStroke {
			closedFlags := make([]bool, len(subs))
			for i, sub := range subs {
				closedFlags[i] = sh.Path.SubIsClosed(sub)
			}
			c.Backend.StrokePath(subs, closedFlags, pxClip, paint.StrokeWidth*s, paint)
			return
		}
		// Fill: non-zero winding rule with 4x supersampled AA. When a
		// shader is set, sampling happens at the pixel center in LOGICAL
		// coords — the inverse of the current matrix carries the physical
		// pixel back to shader space.
		inv := gfx.IdentityMatrix()
		if paint.Shader != nil {
			var ok bool
			inv, ok = top.Matrix.Invert()
			if !ok {
				return // degenerate transform — skip shader fill
			}
		}
		c.Backend.FillPath(subs, pxClip, paint, inv)
	}
}

// fillPolygonAA is the path-fill rasterizer. Walks each scanline at
// `subSamples` subpixel offsets, collects signed edge crossings
// (dy > 0 = +1, dy < 0 = -1) per subscan, sorts the crossings by X,
// and walks left-to-right tracking the winding count. For each pixel
// column it accumulates the fraction of subscans whose winding count
// is "inside" (non-zero for FillNonZero, odd for FillEvenOdd) — that
// fraction is the pixel's coverage.
//
// AA contract:
//   - aa == true: 4 subscans per pixel row, edge AA via fractional
//     subscan coverage, sub-pixel X edges blended via partial-pixel
//     fill at the leftmost / rightmost crossing in each row.
//   - aa == false: 1 subscan, binary coverage — matches the original
//     even-odd rasterizer behavior so pixel-perfect tests stay stable.
//
// Inspired by Skia's SkAnalyticEdge walker and the classic
// "supersampled scanline" approach in Foley & van Dam. Skia uses
// SkRunHead for run-length encoded coverage on horizontal spans; ours
// is simpler but the shape-level visual difference at 4x subsampling is
// small enough to defer that optimization.
// fillPolygonAA is a legacy alias — new callers should use fillPolygon
// which accepts a Shader / invMatrix pair. Kept because a few internal
// callers still pass a solid color.
func fillPolygonAA(img *image.RGBA, clip image.Rectangle, subs [][]gfx.Point, color gfx.Color, rule gfx.FillRule, aa bool) {
	fillPolygon(img, clip, subs, color, nil, gfx.IdentityMatrix(), rule, aa)
}

// fillPolygon is the unified path rasterizer. Coverage is computed once
// per row (regardless of solid vs shader) using a 4× supersampled
// scanline; the composite step branches ONCE per row on `shader == nil`
// so the shader-sampling path stays a tight per-pixel loop when active.
// When shader is nil, invMatrix is ignored — solid color goes through
// the straight blendPixel path.
func fillPolygon(img *image.RGBA, clip image.Rectangle, subs [][]gfx.Point, solid gfx.Color, shader gfx.Shader, invMatrix gfx.Matrix, rule gfx.FillRule, aa bool) {
	if len(subs) == 0 {
		return
	}
	// Bounding box across all subpaths, intersected with the clip.
	first := true
	var minX, minY, maxX, maxY float32
	for _, sub := range subs {
		for _, p := range sub {
			if first {
				minX, minY, maxX, maxY = p.X, p.Y, p.X, p.Y
				first = false
				continue
			}
			if p.X < minX {
				minX = p.X
			}
			if p.X > maxX {
				maxX = p.X
			}
			if p.Y < minY {
				minY = p.Y
			}
			if p.Y > maxY {
				maxY = p.Y
			}
		}
	}
	if first {
		return
	}
	y0 := int(math.Floor(float64(minY)))
	y1 := int(math.Ceil(float64(maxY)))
	x0 := int(math.Floor(float64(minX)))
	x1 := int(math.Ceil(float64(maxX)))
	if y0 < clip.Min.Y {
		y0 = clip.Min.Y
	}
	if y1 > clip.Max.Y {
		y1 = clip.Max.Y
	}
	if x0 < clip.Min.X {
		x0 = clip.Min.X
	}
	if x1 > clip.Max.X {
		x1 = clip.Max.X
	}
	if y0 >= y1 || x0 >= x1 {
		return
	}

	subSamples := 4
	if !aa {
		subSamples = 1
	}
	rowWidth := x1 - x0
	coverage := make([]float32, rowWidth) // per-column accumulator (0..subSamples)
	type signedX struct {
		x float32
		d int8 // +1 or -1
	}
	crossings := make([]signedX, 0, 16)
	rgba := toRGBA(solid)
	pxRow := image.Rect(x0, 0, x1, 0)

	// An axis-aligned rectangle (most fills: a box's background) has the
	// same horizontal coverage on every row; only how many of a row's
	// subscans lie inside it varies. The rows are then looked up instead
	// of scan-converted — with the very sums the scan conversion makes,
	// so the pixels come out the same.
	var rectRows [][]float32 // [n-1]: the coverage of a row with n subscans inside
	rectMinY, rectMaxY := float32(0), float32(0)
	if rminX, rminY, rmaxX, rmaxY, ok := axisAlignedRect(subs); ok {
		rectMinY, rectMaxY = rminY, rmaxY
		sx0, sx1 := rminX, rmaxX
		if sx0 < float32(x0) {
			sx0 = float32(x0)
		}
		if sx1 > float32(x1) {
			sx1 = float32(x1)
		}
		rectRows = make([][]float32, subSamples)
		acc := make([]float32, rowWidth)
		for n := 0; n < subSamples; n++ {
			if sx1 > sx0 {
				addSubpixelSpan(acc, x0, sx0, sx1)
			}
			rectRows[n] = append([]float32(nil), acc...)
		}
	}
	// Shader fills sample a row at a time (gfx.BatchShader).
	var batch gfx.BatchShader
	var rowCols []int32
	var rowPts []gfx.Point
	var rowColors []gfx.Color
	if shader != nil {
		batch, _ = shader.(gfx.BatchShader)
		rowCols = make([]int32, rowWidth)
		rowPts = make([]gfx.Point, rowWidth)
		rowColors = make([]gfx.Color, rowWidth)
	}
	direct := image.Rect(x0, y0, x1, y1).In(img.Rect) // every pixel written lies in img

	scanInside := func(count int) bool {
		if rule == gfx.FillEvenOdd {
			return count%2 != 0
		}
		return count != 0
	}

	for y := y0; y < y1; y++ {
		if rectRows != nil {
			n := 0
			for sub := 0; sub < subSamples; sub++ {
				// The half-open rule of the scan conversion below.
				if fy := float32(y) + (float32(sub)+0.5)/float32(subSamples); fy >= rectMinY && fy < rectMaxY {
					n++
				}
			}
			if n == 0 {
				continue
			}
			coverage = rectRows[n-1]
		} else {
			for i := range coverage {
				coverage[i] = 0
			}
		}
		for sub := 0; sub < subSamples && rectRows == nil; sub++ {
			// Sample at the center of each subscan: y + (sub+0.5)/subSamples
			fy := float32(y) + (float32(sub)+0.5)/float32(subSamples)
			crossings = crossings[:0]
			for _, poly := range subs {
				if len(poly) < 2 {
					continue
				}
				for i := 0; i < len(poly)-1; i++ {
					p0 := poly[i]
					p1 := poly[i+1]
					dy := p1.Y - p0.Y
					if dy == 0 {
						continue
					}
					// Half-open scan rule: include p.Y == fy on the
					// ascending side only. Avoids double-counting a
					// vertex shared by two segments.
					if p0.Y > p1.Y {
						if fy < p1.Y || fy >= p0.Y {
							continue
						}
					} else {
						if fy < p0.Y || fy >= p1.Y {
							continue
						}
					}
					t := (fy - p0.Y) / dy
					x := p0.X + t*(p1.X-p0.X)
					sign := int8(1)
					if dy < 0 {
						sign = -1
					}
					crossings = append(crossings, signedX{x: x, d: sign})
				}
			}
			if len(crossings) < 2 {
				continue
			}
			// Insertion sort by x — crossings are short (<32 typically).
			for i := 1; i < len(crossings); i++ {
				v := crossings[i]
				j := i - 1
				for j >= 0 && crossings[j].x > v.x {
					crossings[j+1] = crossings[j]
					j--
				}
				crossings[j+1] = v
			}
			// Walk crossings left to right, tracking winding count.
			winding := 0
			prevX := crossings[0].x
			for i := 0; i < len(crossings); i++ {
				curX := crossings[i].x
				if scanInside(winding) {
					// Fill subpixel coverage for the [prevX, curX] span
					// into the per-column accumulator.
					sx0 := prevX
					sx1 := curX
					if sx0 < float32(x0) {
						sx0 = float32(x0)
					}
					if sx1 > float32(x1) {
						sx1 = float32(x1)
					}
					if sx1 > sx0 {
						addSubpixelSpan(coverage, x0, sx0, sx1)
					}
				}
				winding += int(crossings[i].d)
				prevX = curX
			}
		}
		// Composite the per-row coverage into the framebuffer. Pixels
		// with cov >= subSamples are solid; in-between are AA-blended.
		// Branch ONCE per row on shader != nil so the hot pixel loop
		// stays tight for both solid and shader paths.
		_ = pxRow
		if shader == nil {
			for col := 0; col < rowWidth; col++ {
				cov := coverage[col]
				if cov <= 0 {
					continue
				}
				alpha := cov / float32(subSamples)
				if alpha > 1 {
					alpha = 1
				}
				blendPixel(img, x0+col, y, rgba, alpha)
			}
		} else {
			fy := float32(y) + 0.5
			n := 0
			for col := 0; col < rowWidth; col++ {
				if coverage[col] > 0 {
					rowCols[n] = int32(col)
					rowPts[n] = invMatrix.TransformPoint(gfx.Point{X: float32(x0+col) + 0.5, Y: fy})
					n++
				}
			}
			if n == 0 {
				continue
			}
			if batch != nil {
				batch.ColorsAt(rowPts[:n], rowColors[:n])
			} else {
				for i := 0; i < n; i++ {
					rowColors[i] = shader.ColorAt(rowPts[i].X, rowPts[i].Y)
				}
			}
			rowBase := 0
			if direct {
				rowBase = img.PixOffset(x0, y)
			}
			for i := 0; i < n; i++ {
				col := int(rowCols[i])
				alpha := coverage[col] / float32(subSamples)
				if alpha > 1 {
					alpha = 1
				}
				src := toRGBA(rowColors[i])
				if direct && alpha >= 1 && src.A == 255 {
					// What blendPixel does for an opaque, fully covered
					// pixel, without the call.
					o := rowBase + col*4
					d := img.Pix[o : o+4 : o+4]
					d[0], d[1], d[2], d[3] = src.R, src.G, src.B, 255
					continue
				}
				blendPixel(img, x0+col, y, src, alpha)
			}
		}
	}
}

// axisAlignedRect reports whether subs is one axis-aligned rectangle
// (closed or not), and its edges.
func axisAlignedRect(subs [][]gfx.Point) (minX, minY, maxX, maxY float32, ok bool) {
	if len(subs) != 1 {
		return
	}
	p := subs[0]
	if len(p) == 5 && p[4] == p[0] {
		p = p[:4]
	}
	if len(p) != 4 {
		return
	}
	// Either p0→p1 is horizontal and p1→p2 vertical, or the other way.
	h := p[0].Y == p[1].Y && p[1].X == p[2].X && p[2].Y == p[3].Y && p[3].X == p[0].X
	v := p[0].X == p[1].X && p[1].Y == p[2].Y && p[2].X == p[3].X && p[3].Y == p[0].Y
	if !h && !v {
		return
	}
	minX, maxX = min(p[0].X, p[2].X), max(p[0].X, p[2].X)
	minY, maxY = min(p[0].Y, p[2].Y), max(p[0].Y, p[2].Y)
	return minX, minY, maxX, maxY, maxX > minX && maxY > minY
}

// rasterizePathToAlpha turns a flattened subpath set into an
// *image.Alpha coverage mask. Every scanline collects signed edge
// crossings at 4 subpixel offsets (matching the AA subsample count of
// fillPolygonAA) and accumulates a per-column coverage; the mask
// stores coverage/subSamples * 255 per pixel. Non-zero winding rule.
// bounds is the alpha's Rect — the mask covers exactly that region
// and unbounded coordinates outside are clipped by the caller (which
// pairs the mask with a same-bounds image via compositeLayerMasked).
func rasterizePathToAlpha(subs [][]gfx.Point, bounds image.Rectangle) *image.Alpha {
	alpha := image.NewAlpha(bounds)
	if len(subs) == 0 || bounds.Empty() {
		return alpha
	}
	const subSamples = 4
	y0 := bounds.Min.Y
	y1 := bounds.Max.Y
	x0 := bounds.Min.X
	x1 := bounds.Max.X
	rowWidth := x1 - x0
	coverage := make([]float32, rowWidth)
	type signedX struct {
		x float32
		d int8
	}
	crossings := make([]signedX, 0, 16)
	for y := y0; y < y1; y++ {
		for i := range coverage {
			coverage[i] = 0
		}
		for sub := 0; sub < subSamples; sub++ {
			fy := float32(y) + (float32(sub)+0.5)/float32(subSamples)
			crossings = crossings[:0]
			for _, poly := range subs {
				if len(poly) < 2 {
					continue
				}
				for i := 0; i < len(poly)-1; i++ {
					p0 := poly[i]
					p1 := poly[i+1]
					dy := p1.Y - p0.Y
					if dy == 0 {
						continue
					}
					if p0.Y > p1.Y {
						if fy < p1.Y || fy >= p0.Y {
							continue
						}
					} else {
						if fy < p0.Y || fy >= p1.Y {
							continue
						}
					}
					t := (fy - p0.Y) / dy
					x := p0.X + t*(p1.X-p0.X)
					sign := int8(1)
					if dy < 0 {
						sign = -1
					}
					crossings = append(crossings, signedX{x: x, d: sign})
				}
			}
			if len(crossings) < 2 {
				continue
			}
			for i := 1; i < len(crossings); i++ {
				v := crossings[i]
				j := i - 1
				for j >= 0 && crossings[j].x > v.x {
					crossings[j+1] = crossings[j]
					j--
				}
				crossings[j+1] = v
			}
			winding := 0
			prevX := crossings[0].x
			for i := 0; i < len(crossings); i++ {
				curX := crossings[i].x
				// Non-zero winding rule (matches fillPolygonAA default).
				if winding != 0 {
					sx0 := prevX
					sx1 := curX
					if sx0 < float32(x0) {
						sx0 = float32(x0)
					}
					if sx1 > float32(x1) {
						sx1 = float32(x1)
					}
					if sx1 > sx0 {
						addSubpixelSpan(coverage, x0, sx0, sx1)
					}
				}
				winding += int(crossings[i].d)
				prevX = curX
			}
		}
		rowBase := (y - alpha.Rect.Min.Y) * alpha.Stride
		for col := 0; col < rowWidth; col++ {
			cov := coverage[col]
			if cov <= 0 {
				continue
			}
			v := cov / float32(subSamples)
			if v > 1 {
				v = 1
			}
			alpha.Pix[rowBase+col] = uint8(v * 255)
		}
	}
	return alpha
}

// addSubpixelSpan adds [sx0, sx1] (in absolute X) to the per-column
// coverage accumulator anchored at xStart. Whole-pixel runs add 1.0;
// fractional ends add the partial coverage of the cropped pixel.
func addSubpixelSpan(coverage []float32, xStart int, sx0, sx1 float32) {
	if sx1 <= sx0 {
		return
	}
	left := int(math.Floor(float64(sx0)))
	right := int(math.Ceil(float64(sx1)))
	if left < xStart {
		left = xStart
	}
	if right > xStart+len(coverage) {
		right = xStart + len(coverage)
	}
	for col := left; col < right; col++ {
		// Per-pixel overlap = min(sx1, col+1) - max(sx0, col).
		a := float32(col)
		b := a + 1
		if a < sx0 {
			a = sx0
		}
		if b > sx1 {
			b = sx1
		}
		if b > a {
			coverage[col-xStart] += b - a
		}
	}
}

// strokePolyline rasterizes a polyline (open or closed) with the
// given Paint cap / join settings. Points are projected through m
// (caller passes either the canvas matrix for unprojected polylines
// or the identity for already-projected path subs).
//
// CapRound is the existing capsule rasterizer (DrawLineInto). CapButt
// trims the rounded cap; CapSquare extends each end by halfW so the
// stroke renders with a flat-ended square.
//
// Joins: at width 1 they all look the same (within half a pixel) so
// we skip the join geometry for width < 1.5 — this saves a noticeable
// chunk of pixel work on grid lines / hairlines. Wider strokes get
// JoinMiter (with miterLimit fallback to bevel), JoinBevel (an outer-
// edge filled triangle), or JoinRound (a disk stamp at the corner —
// reuses stampDot).
func strokePolyline(img *image.RGBA, pxClip image.Rectangle, pts []gfx.Point, m gfx.Matrix, width float32, rgba color.RGBA, cap gfx.StrokeCap, join gfx.StrokeJoin, miterLimit float32, closed bool) {
	if len(pts) < 2 {
		return
	}
	if miterLimit <= 0 {
		miterLimit = 10
	}
	// Project endpoints once so segment / join math operates in
	// physical pixels.
	proj := make([]gfx.Point, len(pts))
	for i := range pts {
		proj[i] = m.TransformPoint(pts[i])
	}
	halfW := width * 0.5
	// Hairline shortcut — caps/joins indistinguishable at width <= 1.5.
	thin := width < 1.5
	// Interior segment endpoints render with cap=butt so the per-segment
	// capsule doesn't leak past the polyline's join (Skia does the
	// equivalent inside its stroker). Hairlines keep the cap: there the
	// overlap is what closes the corner.
	interior := cap
	if !thin {
		interior = gfx.CapButt
	}
	for i := 1; i < len(proj); i++ {
		startCap, endCap := cap, cap
		if i > 1 || closed {
			startCap = interior
		}
		if i < len(proj)-1 || closed {
			endCap = interior
		}
		drawSegmentInto(img, pxClip, proj[i-1], proj[i], width, rgba, startCap, endCap)
	}
	// Closed polyline — draw the closing segment + treat both ends as
	// joins, not caps.
	if closed && len(proj) >= 3 {
		drawSegmentInto(img, pxClip, proj[len(proj)-1], proj[0], width, rgba, interior, interior)
	}
	if thin {
		return // caps/joins blend into the segment overlap at width 1
	}
	// Joins between consecutive segments.
	for i := 1; i < len(proj)-1; i++ {
		paintJoin(img, pxClip, proj[i-1], proj[i], proj[i+1], halfW, rgba, join, miterLimit)
	}
	if closed && len(proj) >= 3 {
		paintJoin(img, pxClip, proj[len(proj)-2], proj[len(proj)-1], proj[0], halfW, rgba, join, miterLimit)
		paintJoin(img, pxClip, proj[len(proj)-1], proj[0], proj[1], halfW, rgba, join, miterLimit)
	}
}

// paintJoin paints the corner geometry where segments (a -> b) and
// (b -> c) meet. For JoinRound this is a filled disk; for JoinBevel
// it's a filled triangle; for JoinMiter it's a quadrilateral extending
// to the intersection of the outer offset lines.
func paintJoin(img *image.RGBA, pxClip image.Rectangle, a, b, c gfx.Point, halfW float32, rgba color.RGBA, join gfx.StrokeJoin, miterLimit float32) {
	if join == gfx.JoinRound {
		stampDot(img, pxClip, b, halfW, rgba)
		return
	}
	// Unit vectors along the two segments.
	ux := b.X - a.X
	uy := b.Y - a.Y
	ulen := float32(math.Sqrt(float64(ux*ux + uy*uy)))
	vx := c.X - b.X
	vy := c.Y - b.Y
	vlen := float32(math.Sqrt(float64(vx*vx + vy*vy)))
	if ulen < 1e-4 || vlen < 1e-4 {
		return
	}
	ux /= ulen
	uy /= ulen
	vx /= vlen
	vy /= vlen
	// Outer corner: perpendicular to each segment, pointing AWAY from
	// the bend. Cross product (u x v) sign tells us which side.
	cross := ux*vy - uy*vx
	if cross == 0 {
		return // collinear segments — no join needed
	}
	// Perpendiculars (left-hand for u, left-hand for v).
	nu := gfx.Point{X: -uy, Y: ux}
	nv := gfx.Point{X: -vy, Y: vx}
	if cross < 0 {
		nu.X, nu.Y = -nu.X, -nu.Y
		nv.X, nv.Y = -nv.X, -nv.Y
	}
	outer1 := gfx.Point{X: b.X + nu.X*halfW, Y: b.Y + nu.Y*halfW}
	outer2 := gfx.Point{X: b.X + nv.X*halfW, Y: b.Y + nv.Y*halfW}

	if join == gfx.JoinMiter {
		// Find the intersection of the two outer offset lines.
		// Line 1: outer1 + t*(ux,uy)
		// Line 2: outer2 - s*(vx,vy)
		denom := ux*(-vy) - uy*(-vx)
		if denom != 0 {
			rx := outer2.X - outer1.X
			ry := outer2.Y - outer1.Y
			t := (rx*(-vy) - ry*(-vx)) / denom
			miter := gfx.Point{X: outer1.X + t*ux, Y: outer1.Y + t*uy}
			miterLen := dist(miter, b)
			if miterLen <= miterLimit*halfW {
				fillTriangle(img, pxClip, b, outer1, miter, rgba)
				fillTriangle(img, pxClip, b, miter, outer2, rgba)
				return
			}
		}
		// Fall through to bevel.
	}
	// Bevel.
	fillTriangle(img, pxClip, b, outer1, outer2, rgba)
}

// dist returns the Euclidean distance between two points.
func dist(p, q gfx.Point) float32 {
	dx := p.X - q.X
	dy := p.Y - q.Y
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

// fillTriangle rasterizes a triangle into img clipped to pxClip with
// 4x supersampled AA — small enough that we use the polygon
// rasterizer directly (one subpath, the three vertices).
func fillTriangle(img *image.RGBA, pxClip image.Rectangle, a, b, c gfx.Point, rgba color.RGBA) {
	col := gfx.Color{
		R: float32(rgba.R) / 255,
		G: float32(rgba.G) / 255,
		B: float32(rgba.B) / 255,
		A: float32(rgba.A) / 255,
	}
	sub := [][]gfx.Point{{a, b, c, a}}
	fillPolygonAA(img, pxClip, sub, col, gfx.FillNonZero, true)
}

// FillRect — convenience over DrawShape.
func (c imageCanvas) FillRect(rect gfx.Rect, color gfx.Color) {
	c.DrawShape(gfx.ShapeRect(rect), gfx.Paint{Color: color})
}

// clearPixels sets dst to transparent (0,0,0,0).
func clearPixels(img *image.RGBA, dst image.Rectangle) {
	stddraw.Draw(img, dst, image.Transparent, image.Point{}, stddraw.Src)
}

// replaceRect sets dst to c — an overwrite, unlike fillRectBlend's
// source-over for translucent colors.
func replaceRect(img *image.RGBA, dst image.Rectangle, c gfx.Color) {
	if c.A < 1 {
		clearPixels(img, dst)
	}
	fillRectBlend(img, dst, c)
}

// fillRectBlend writes color into dst with the right Porter-Duff op for
// its alpha: stddraw.Src (replace) for opaque colors — the fast path the
// background fills take — and a manual per-pixel src-over for
// translucent colors. Without this the translucent state-layer overlays
// (DrawStateLayer, ripple tail) would REPLACE the widget's opaque fill
// with their own near-transparent alpha, leaking the framebuffer
// background through and producing the "filled button goes black on
// hover" artifact the render calibration tests caught.
//
// Going through stddraw.Over with image.Uniform won't work — Go's
// color.RGBA is documented as premultiplied, but qui's ToRGBA stores
// straight RGBA so the corner AA math (drawCornerAA) and the rest of
// the renderer agree on the format. Premultiplying at this single
// blend boundary keeps that contract intact.
func fillRectBlend(img *image.RGBA, dst image.Rectangle, c gfx.Color) {
	if c.A < 0 {
		return
	}
	rgba := toRGBA(c)
	// Zero alpha (exactly, or a tiny float alpha rounding to 0 — the
	// first ms of a state-layer hover fade) is invisible: skip. This
	// used to double as the hole-punch idiom for Color{}, which made any
	// unset or CSS-transparent color an eraser; holes are ClearRect now.
	if rgba.A == 0 {
		return
	}
	if rgba.A == 0xff {
		stddraw.Draw(img, dst, &image.Uniform{C: rgba}, image.Point{}, stddraw.Src)
		return
	}
	a := uint32(rgba.A)
	r := uint32(rgba.R) * a / 255
	g := uint32(rgba.G) * a / 255
	b := uint32(rgba.B) * a / 255
	ia := 255 - a
	stride := img.Stride
	pix := img.Pix
	imgMin := img.Rect.Min
	// Row-base offset in Pix for dst's top row. Adding (x-imgMin.X)*4
	// on top gives the byte offset for pixel (x, y). Non-zero-origin
	// images (SaveLayer offscreens) rely on this.
	for y := dst.Min.Y; y < dst.Max.Y; y++ {
		rowBase := (y - imgMin.Y) * stride
		for x := dst.Min.X; x < dst.Max.X; x++ {
			i := rowBase + (x-imgMin.X)*4
			pix[i+0] = uint8(r + uint32(pix[i+0])*ia/255)
			pix[i+1] = uint8(g + uint32(pix[i+1])*ia/255)
			pix[i+2] = uint8(b + uint32(pix[i+2])*ia/255)
			outA := a + uint32(pix[i+3])*ia/255
			if outA > 255 {
				outA = 255
			}
			pix[i+3] = uint8(outA)
		}
	}
}

// FillRoundedRect — convenience over DrawShape.
func (c imageCanvas) FillRoundedRect(rect gfx.Rect, radius float32, color gfx.Color) {
	c.DrawShape(gfx.ShapeRRect{Rect: rect, Radius: radius}, gfx.Paint{Color: color})
}

// drawCornerAA paints a single rounded corner into the image.
// (cx, cy) is the corner's circle-center in logical coordinates; the
// [x0,y0]..[x1,y1] rectangle is the pixel box to iterate over.
// Pixels whose distance from (cx, cy) is <= radius receive full
// coverage; pixels within a 1-pixel transition zone receive partial
// coverage (blended over the existing image pixel).
func drawCornerAA(img *image.RGBA, cx, cy, radius float32, x0, y0, x1, y1 int, src color.RGBA) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dx := float32(px) + 0.5 - cx
			dy := float32(py) + 0.5 - cy
			dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
			cov := radius + 0.5 - dist
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			// Inside-the-arc fast path: when src is fully opaque AND
			// coverage is full, an unblended SetRGBA is correct (this
			// is the hot path for solid widget backgrounds). Anything
			// translucent must go through the src-over blend so a
			// state-layer overlay over a previously-filled corner
			// doesn't wipe out the underlying color with its alpha —
			// that's the "pill ends turn black on press" bug.
			if cov >= 1 && src.A == 0xff {
				img.SetRGBA(px, py, src)
				continue
			}
			dst := img.RGBAAt(px, py)
			a := float32(src.A) / 255 * cov
			ia := 1 - a
			out := color.RGBA{
				R: uint8(float32(src.R)*a + float32(dst.R)*ia),
				G: uint8(float32(src.G)*a + float32(dst.G)*ia),
				B: uint8(float32(src.B)*a + float32(dst.B)*ia),
				A: uint8(float32(src.A)*cov + float32(dst.A)*ia),
			}
			img.SetRGBA(px, py, out)
		}
	}
}

// StrokeRect — convenience over DrawShape.
func (c imageCanvas) StrokeRect(rect gfx.Rect, color gfx.Color, width float32) {
	c.DrawShape(gfx.ShapeRect(rect), gfx.Paint{Color: color, Style: gfx.PaintStroke, StrokeWidth: width})
}

// StrokeRoundedRect — convenience over DrawShape.
func (c imageCanvas) StrokeRoundedRect(rect gfx.Rect, radius float32, color gfx.Color, width float32) {
	c.DrawShape(gfx.ShapeRRect{Rect: rect, Radius: radius},
		gfx.Paint{Color: color, Style: gfx.PaintStroke, StrokeWidth: width})
}

// strokeRoundedRectClipped is the rasterization workhorse for stroked
// rounded rects, taking physical inputs + explicit pixel clip. Called
// from the state-aware StrokeRoundedRect.
// drawCornerRingAA paints the annular slice of a corner. Coverage at
// each pixel is the outer-disc coverage minus the inner-disc coverage,
// giving a uniform AA stroke that joins seamlessly with the straight
// edges painted by StrokeRoundedRect.
func drawCornerRingAA(img *image.RGBA, cx, cy, rOuter, rInner float32, x0, y0, x1, y1 int, src color.RGBA) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dx := float32(px) + 0.5 - cx
			dy := float32(py) + 0.5 - cy
			dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
			outerCov := rOuter + 0.5 - dist
			if outerCov <= 0 {
				continue
			}
			if outerCov > 1 {
				outerCov = 1
			}
			innerCov := rInner + 0.5 - dist
			if innerCov < 0 {
				innerCov = 0
			} else if innerCov > 1 {
				innerCov = 1
			}
			cov := outerCov - innerCov
			if cov <= 0 {
				continue
			}
			dst := img.RGBAAt(px, py)
			a := float32(src.A) / 255 * cov
			ia := 1 - a
			out := color.RGBA{
				R: uint8(float32(src.R)*a + float32(dst.R)*ia + .5),
				G: uint8(float32(src.G)*a + float32(dst.G)*ia + .5),
				B: uint8(float32(src.B)*a + float32(dst.B)*ia + .5),
				// Keep opaque destinations opaque. Truncating alpha alone can
				// leave RGB=255, A=254, which PNG unpremultiplication
				// wraps to an isolated black pixel on a white outline.
				A: uint8(float32(src.A)*cov + float32(dst.A)*ia + .5),
			}
			img.SetRGBA(px, py, out)
		}
	}
}

// DrawText scales fontSpec.Size + rect through the state stack, then
// hands the physical-coord parameters to the backend. Rotated / skewed
// frames divert to drawTextTransformed — see there for why.
func (c imageCanvas) DrawText(text string, rect gfx.Rect, color gfx.Color, fontSpec gfx.Font) {
	if c.Backend == nil {
		return
	}
	if text != "" {
		if !strings.ContainsRune(text, '\n') {
			if line, ok := typeset.ShapeSingleLine([]rune(text), fontSpec, typeset.TextDirectionAuto); ok {
				c.DrawShapedLine(line, rect, color, fontSpec)
				return
			}
		} else if c.drawShapedMultiline(text, rect, color, fontSpec) {
			return
		}
	}
	top := c.TopCopy()
	scaledFont := fontSpec
	s := top.Matrix.AvgScale()
	scaledFont.Size = fontSpec.Size * s
	// Tracking is a per-glyph pixel amount: it must scale with the canvas
	// like the glyphs do, or letter/word-spacing (and the justify stretch
	// riding on WordSpacing) paints at half strength on a 2× display while
	// measurement assumed full strength.
	scaledFont.LetterSpacing = fontSpec.LetterSpacing * s
	scaledFont.WordSpacing = fontSpec.WordSpacing * s
	if !top.Matrix.IsAxisAligned() {
		c.drawTextTransformed(text, rect, top, color, scaledFont, s)
		return
	}
	c.Backend.DrawText(text, top.Matrix.TransformRect(rect), top.Clip, color, scaledFont)
}

func (c imageCanvas) drawShapedMultiline(text string, rect gfx.Rect, color gfx.Color, fontSpec gfx.Font) bool {
	layout := typeset.BuildTextLayout(text, fontSpec, typeset.TextLayoutOptions{})
	for _, line := range layout.Lines {
		if line.Text != "" && line.Shaped == nil {
			return false
		}
	}
	metrics := typeset.FontMetricsFor(fontSpec)
	ascent := metrics.Ascent.Ceil()
	descent := metrics.Descent.Ceil()
	lineHeight := metrics.Height.Ceil()
	totalInk := (len(layout.Lines)-1)*lineHeight + ascent + descent
	extraY := int(rect.H) - totalInk
	if extraY < 0 {
		extraY = 0
	} else {
		extraY /= 2
	}
	baseline := rect.Y + float32(ascent+extraY)
	for _, line := range layout.Lines {
		if line.Shaped != nil {
			c.drawShapedLineAtBaseline(line.Shaped, rect.X+line.Offset, baseline, color, fontSpec)
		}
		baseline += float32(lineHeight)
	}
	return true
}

// textTransformPad is the slack, in physical pixels, added around the
// offscreen text buffer. Glyph ink is not bounded by the layout rect:
// descenders, italic overhang, accents and emoji bitmaps all spill, and
// on the axis-aligned path they simply spill onto the framebuffer. The
// offscreen has no such neighbours, so anything past its edge would be
// cut off.
const textTransformPad = 8

// drawTextTransformed renders rotated text by rasterizing it upright into
// an offscreen buffer at physical scale, then blitting that buffer
// through the canvas affine.
//
// Why not draw rotated glyphs directly: the underlying font.Drawer walks
// a horizontal baseline and blits axis-aligned glyph masks — it has no
// transform input. Rasterize-then-transform is the standard answer, it
// keeps hinting and the emoji bitmap path intact, and it means the
// backend needs exactly one new primitive rather than a rotated variant
// of every text entry point.
//
// Cost is one allocation plus one resample per rotated DrawText call.
// That is fine because rotation is rare and opt-in (the axis-aligned
// fast path above is untouched), but it is why a widget animating rotated
// text at 60 Hz wants a cached layer rather than this path.
func (c imageCanvas) drawTextTransformed(text string, rect gfx.Rect, top gfx.StateFrame, color gfx.Color, scaledFont gfx.Font, s float32) {
	if text == "" || s <= 0 {
		return
	}
	// Offscreen is sized in physical pixels: the rect at display scale,
	// plus pad on every side.
	wpx := int(rect.W*s+0.5) + 2*textTransformPad
	hpx := int(rect.H*s+0.5) + 2*textTransformPad
	if wpx <= 0 || hpx <= 0 {
		return
	}
	buf := image.NewRGBA(image.Rect(0, 0, wpx, hpx))
	drawTextIntoRaw(buf, text, gfx.Rect{
		X: textTransformPad,
		Y: textTransformPad,
		W: rect.W * s,
		H: rect.H * s,
	}, color, scaledFont)

	// Map buffer pixels back to logical space: undo the physical scale,
	// then shift so the padded origin lands on the rect's origin.
	pad := textTransformPad / s
	m, ok := srcToDeviceMatrix(top.Matrix, gfx.Rect{
		X: rect.X - pad,
		Y: rect.Y - pad,
		W: float32(wpx) / s,
		H: float32(hpx) / s,
	}, wpx, hpx)
	if !ok {
		return
	}
	c.Backend.DrawImageTransformed(buf, m, top.Clip)
}

// drawTextLine walks the line rune-by-rune, dispatching contiguous
// "plain" runs to font.Drawer (fast path, grayscale outline) and
// emoji runs to the EmojiProvider (color bitmap blit). Text advances
// consistently on both paths so mixed text/emoji stays aligned.
//
// Baseline alignment for emoji: the provider returns a rectangular
// bitmap whose logical center matches text mid-height. We anchor it
// vertically so the center of the bitmap lands at text center
// (baseline - ascent/2) — close enough to how native text layout
// handles emoji in a line of mixed content.
func drawTextLineRaw(emojiDst *image.RGBA, line string, drawer *font.Drawer, fontSpec gfx.Font, faces []font.Face,
	x0, y, ascent, capHeight, lineHeight int) {

	x := x0
	runes := []rune(line)

	// Partition into contiguous segments of same "kind" (emoji vs plain).
	// Process one segment at a time to keep text shaping hints intact.
	segStart := 0
	segEmoji := false
	if len(runes) > 0 {
		segEmoji = typeset.IsEmojiAt(runes, 0)
	}

	flush := func(end int) {
		if segStart >= end {
			return
		}
		if segEmoji {
			// Walk by extended emoji cluster (base + modifiers / ZWJ
			// composition / regional-indicator pair) and rasterize the
			// joined UTF-8 string. Letting the provider see the whole
			// cluster lets Core Text produce the combined glyph (e.g.
			// 👌🏻 instead of 👌 + a standalone skin-tone square).
			i := segStart
			for i < end {
				j := typeset.EmojiClusterEnd(runes, i)
				if j <= i {
					i++
					continue
				}
				img := typeset.LookupEmojiSequence(string(runes[i:j]), fontSpec.Size)
				i = j
				if img == nil {
					// Provider declined — skip advance so layout
					// doesn't leak a hole.
					continue
				}
				bounds := img.Bounds()
				// Center the bitmap vertically on the text's OPTICAL center
				// — the middle of the cap-height box (baseline up to cap
				// height), which is exactly where uppercase letters and
				// digits sit. The earlier formula centered on `y - ascent/2`
				// (the ascent midline), which works only when ascent ≈ cap
				// height. Fonts with generous internal leading break that
				// assumption: JetBrains Mono at 16px has ascent 16.3 but cap
				// height 11.7, so the ascent midline floats ~2.6px above the
				// glyphs and the emoji reads as too high. cap-height
				// centering is font-metric-independent and keeps the emoji
				// aligned with neighboring digits across any face.
				capCenter := y - capHeight/2
				dstY := capCenter - bounds.Dy()/2
				dst := image.Rect(x, dstY, x+bounds.Dx(), dstY+bounds.Dy())
				stddraw.Draw(emojiDst, dst, img, bounds.Min, stddraw.Over)
				x += bounds.Dx()
			}
		} else {
			plain := runes[segStart:end]
			if len(plain) == 0 {
				return
			}
			faceStart := 0
			currFace := FaceForRune(plain[0], faces)
			for i := 1; i < len(plain); i++ {
				nextFace := FaceForRune(plain[i], faces)
				if nextFace != currFace {
					drawer.Face = currFace
					x = drawStyledRunRaw(emojiDst, drawer, string(plain[faceStart:i]), fontSpec, x, y, ascent, lineHeight)
					faceStart = i
					currFace = nextFace
				}
			}
			drawer.Face = currFace
			x = drawStyledRunRaw(emojiDst, drawer, string(plain[faceStart:]), fontSpec, x, y, ascent, lineHeight)
		}
	}

	for i := 1; i < len(runes); i++ {
		kind := typeset.IsEmojiAt(runes, i)
		if kind != segEmoji {
			flush(i)
			segStart = i
			segEmoji = kind
		}
	}
	flush(len(runes))
}

// drawStyledRun draws one plain-text run using drawer.Face while applying
// style fallbacks when a true variant is unavailable:
//   - Bold: draw a second pass at x+1.
//   - Italic: shear a temporary run image to emulate oblique text.
func drawStyledRunRaw(dst *image.RGBA, drawer *font.Drawer, text string, fontSpec gfx.Font, x, y, ascent, lineHeight int) int {
	if text == "" {
		return x
	}
	// CSS letter-spacing / word-spacing: draw glyph-by-glyph, advancing the
	// dot by the real glyph advance plus the tracking so painted positions
	// match runeAdvanceWithFaces (which adds the same). Only taken when
	// spacing is set, so the common run stays on the whole-string fast path.
	if fontSpec.LetterSpacing != 0 || fontSpec.WordSpacing != 0 {
		return drawSpacedRunRaw(drawer, text, fontSpec, x, y)
	}
	drawer.Dot = fixed.Point26_6{X: fixed.I(x), Y: fixed.I(y)}
	if !fontSpec.Bold && !fontSpec.Italic {
		drawer.DrawString(text)
		return drawer.Dot.X.Round()
	}
	advance := drawer.MeasureString(text).Round()
	if advance < 0 {
		advance = 0
	}
	// Bold without italic can stay on the fast direct-draw path.
	if !fontSpec.Italic {
		drawer.DrawString(text)
		if fontSpec.Bold {
			drawer.Dot = fixed.Point26_6{X: fixed.I(x + 1), Y: fixed.I(y)}
			drawer.DrawString(text)
		}
		return advance + x
	}

	// Italic fallback: render to a temporary image, then row-shear.
	// Use a gentle slope so normal body text remains legible.
	shear := int(math.Ceil(float64(float32(lineHeight) * typeset.ItalicFallbackShearFactor)))
	if shear < 1 {
		shear = 1
	}
	boldPad := 0
	if fontSpec.Bold {
		boldPad = 1
	}
	tmpW := advance + shear + boldPad + 1
	if tmpW < 1 {
		tmpW = 1
	}
	tmpH := lineHeight
	if tmpH < 1 {
		tmpH = 1
	}
	tmp := image.NewRGBA(image.Rect(0, 0, tmpW, tmpH))
	baseline := ascent
	if baseline < 0 {
		baseline = 0
	}
	if baseline >= tmpH {
		baseline = tmpH - 1
	}
	tmpDrawer := font.Drawer{
		Dst:  tmp,
		Src:  drawer.Src,
		Face: drawer.Face,
		Dot:  fixed.Point26_6{X: fixed.I(0), Y: fixed.I(baseline)},
	}
	tmpDrawer.DrawString(text)
	if fontSpec.Bold {
		tmpDrawer.Dot = fixed.Point26_6{X: fixed.I(1), Y: fixed.I(baseline)}
		tmpDrawer.DrawString(text)
	}
	rowDenom := tmpH - 1
	top := y - baseline
	for row := 0; row < tmpH; row++ {
		shift := shear
		if rowDenom > 0 {
			shift = ((tmpH - 1 - row) * shear) / rowDenom
		}
		dstRow := image.Rect(x+shift, top+row, x+shift+tmpW, top+row+1)
		stddraw.Draw(dst, dstRow, tmp, image.Point{X: 0, Y: row}, stddraw.Over)
	}
	return advance + x
}

// drawSpacedRunRaw draws text one glyph at a time, advancing the dot by the
// glyph's own advance plus CSS letter-spacing (and word-spacing after a
// space). This mirrors runeAdvanceWithFaces so caret / selection / wrap math
// stays aligned with the painted glyphs. Bold double-draws each glyph;
// italic shear is skipped in this path (spacing + synthetic italic is rare).
func drawSpacedRunRaw(drawer *font.Drawer, text string, fontSpec gfx.Font, x, y int) int {
	ls := fixed.Int26_6(math.Round(float64(fontSpec.LetterSpacing) * 64))
	ws := fixed.Int26_6(math.Round(float64(fontSpec.WordSpacing) * 64))
	dotX := fixed.I(x)
	yy := fixed.I(y)
	for _, r := range text {
		drawer.Dot = fixed.Point26_6{X: dotX, Y: yy}
		drawer.DrawString(string(r))
		if fontSpec.Bold {
			drawer.Dot = fixed.Point26_6{X: dotX + fixed.I(1), Y: yy}
			drawer.DrawString(string(r))
		}
		adv, _ := drawer.Face.GlyphAdvance(r)
		dotX += adv + ls
		if r == ' ' {
			dotX += ws
		}
	}
	return dotX.Round()
}

func FaceForRune(r rune, faces []font.Face) font.Face {
	if len(faces) == 0 {
		return basicfont.Face7x13
	}
	for _, f := range faces {
		if f == nil {
			continue
		}
		if _, ok := f.GlyphAdvance(r); ok {
			return f
		}
	}
	return faces[0]
}

// DrawImage projects rect through the state stack and delegates to
// the backend for resampled blit. Under a rotated / skewed matrix
// TransformRect would only yield an axis-aligned bounding box, so those
// frames route to DrawImageTransformed instead.
func (c imageCanvas) DrawImage(img image.Image, rect gfx.Rect) {
	if c.Backend == nil || img == nil {
		return
	}
	top := c.TopCopy()
	if !top.Matrix.IsAxisAligned() {
		if m, ok := srcToDeviceMatrix(top.Matrix, rect, img.Bounds().Dx(), img.Bounds().Dy()); ok {
			c.Backend.DrawImageTransformed(img, m, top.Clip)
		}
		return
	}
	c.Backend.DrawImage(img, top.Matrix.TransformRect(rect), top.Clip)
}

// DrawVector projects rect through the state stack and delegates to
// the backend for on-demand rasterization at physical pixel size.
//
// Rotated frames rasterize at the matrix's average scale (so the glyph /
// icon is sampled at display resolution rather than at logical size) and
// then blit through the affine.
func (c imageCanvas) DrawVector(src gfx.VectorSource, rect gfx.Rect, tint gfx.Color) {
	if c.Backend == nil || src == nil {
		return
	}
	top := c.TopCopy()
	if !top.Matrix.IsAxisAligned() {
		s := top.Matrix.AvgScale()
		rw, rh := int(rect.W*s+0.5), int(rect.H*s+0.5)
		if rw <= 0 || rh <= 0 {
			return
		}
		raster := src.Rasterize(rw, rh, tint)
		if raster == nil {
			return
		}
		if m, ok := srcToDeviceMatrix(top.Matrix, rect, rw, rh); ok {
			c.Backend.DrawImageTransformed(raster, m, top.Clip)
		}
		return
	}
	c.Backend.DrawVector(src, top.Matrix.TransformRect(rect), top.Clip, tint)
}

// srcToDeviceMatrix composes the affine that maps a source raster's own
// pixel space — (0,0) to (srcW,srcH) — onto physical device space, given
// the logical `rect` the raster should fill and the canvas matrix.
//
// Concat applies right-to-left, so this reads as: scale pixels down to
// the rect's logical size, translate to the rect's origin, then apply the
// canvas transform.
func srcToDeviceMatrix(canvas gfx.Matrix, rect gfx.Rect, srcW, srcH int) (gfx.Matrix, bool) {
	if srcW <= 0 || srcH <= 0 || rect.W == 0 || rect.H == 0 {
		return gfx.Matrix{}, false
	}
	return canvas.
		Concat(gfx.TranslateMatrix(rect.X, rect.Y)).
		Concat(gfx.ScaleMatrix(rect.W/float32(srcW), rect.H/float32(srcH))), true
}

// DrawLine — convenience over DrawShape.
func (c imageCanvas) DrawLine(p1, p2 gfx.Point, color gfx.Color, width float32) {
	c.DrawShape(gfx.ShapeLine{P1: p1, P2: p2},
		gfx.Paint{Color: color, Style: gfx.PaintStroke, StrokeWidth: width})
}

// DrawPolyline — convenience over DrawShape.
func (c imageCanvas) DrawPolyline(points []gfx.Point, color gfx.Color, width float32) {
	c.DrawShape(gfx.ShapePolyline(points),
		gfx.Paint{Color: color, Style: gfx.PaintStroke, StrokeWidth: width})
}

// drawLineInto is the shared capsule rasterizer. pxClip bounds the
// pixel-iteration rectangle and is expected to already be clamped to
// the image's bounds. Width clamps to a 0.5px minimum so hairlines
// still produce a visible 1-pixel trace.
//
// `cap` controls the endpoint shape:
//   - CapRound: classic capsule (rounded ends) — distance is measured
//     to the nearest point of the segment, so the ends are half-disks.
//   - CapButt: endpoints are perpendicular to the segment — pixels whose
//     foot falls outside [0, segLen] contribute zero coverage.
//   - CapSquare: like CapButt but with the segment extended by halfW at
//     each end, so the square cap juts out by halfW past the endpoint.
func drawLineInto(img *image.RGBA, pxClip image.Rectangle, p1, p2 gfx.Point, width float32, rgba color.RGBA, cap gfx.StrokeCap) {
	drawSegmentInto(img, pxClip, p1, p2, width, rgba, cap, cap)
}

// drawSegmentInto is DrawLineInto with an independent cap at each end:
// cap1 at p1 and cap2 at p2. StrokePolyline uses it to keep interior
// segment ends butt so a round or square cap doesn't leak past the join.
func drawSegmentInto(img *image.RGBA, pxClip image.Rectangle, p1, p2 gfx.Point, width float32, rgba color.RGBA, cap1, cap2 gfx.StrokeCap) {
	if pxClip.Empty() {
		return
	}
	halfW := width * 0.5
	if halfW < 0.5 {
		halfW = 0.5
	}
	// Segment direction + length.
	dx := p2.X - p1.X
	dy := p2.Y - p1.Y
	lenSq := dx*dx + dy*dy
	if lenSq < 1e-6 {
		// Degenerate segment — still draw a round dot of diameter=width
		// (round/square) or nothing (butt).
		if cap1 != gfx.CapButt || cap2 != gfx.CapButt {
			stampDot(img, pxClip, p1, halfW, rgba)
		}
		return
	}
	segLen := float32(math.Sqrt(float64(lenSq)))
	invLen := 1 / segLen
	ux := dx * invLen
	uy := dy * invLen

	edge := halfW + 0.5
	// [tMin, tMax] is the parametric range a pixel's foot may fall in;
	// feet outside it are culled. Inside it, the foot is clamped to
	// [footMin, footMax] before measuring distance — that clamp is what
	// rounds a CapRound end (its cull range reaches out by the AA edge).
	tMin, footMin := float32(0), float32(0)
	switch cap1 {
	case gfx.CapSquare:
		tMin, footMin = -halfW, -halfW
	case gfx.CapRound:
		tMin = -edge
	}
	tMax, footMax := segLen, segLen
	switch cap2 {
	case gfx.CapSquare:
		tMax, footMax = segLen+halfW, segLen+halfW
	case gfx.CapRound:
		tMax = segLen + edge
	}

	// Iteration bbox = segment bbox inflated by halfW + 1 for the AA
	// transition band, plus CapSquare's extension along the segment.
	pad := halfW + 1
	bbMinX := gfx.MinF(p1.X, p2.X) - pad
	bbMinY := gfx.MinF(p1.Y, p2.Y) - pad
	bbMaxX := gfx.MaxF(p1.X, p2.X) + pad
	bbMaxY := gfx.MaxF(p1.Y, p2.Y) + pad
	if cap1 == gfx.CapSquare || cap2 == gfx.CapSquare {
		bbMinX -= halfW * AbsF(ux)
		bbMinY -= halfW * AbsF(uy)
		bbMaxX += halfW * AbsF(ux)
		bbMaxY += halfW * AbsF(uy)
	}
	x0 := int(math.Floor(float64(bbMinX)))
	y0 := int(math.Floor(float64(bbMinY)))
	x1 := int(math.Ceil(float64(bbMaxX)))
	y1 := int(math.Ceil(float64(bbMaxY)))
	if x0 < pxClip.Min.X {
		x0 = pxClip.Min.X
	}
	if y0 < pxClip.Min.Y {
		y0 = pxClip.Min.Y
	}
	if x1 > pxClip.Max.X {
		x1 = pxClip.Max.X
	}
	if y1 > pxClip.Max.Y {
		y1 = pxClip.Max.Y
	}

	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			cx := float32(px) + 0.5 - p1.X
			cy := float32(py) + 0.5 - p1.Y
			t := cx*ux + cy*uy
			if t < tMin || t > tMax {
				continue
			}
			if t < footMin {
				t = footMin
			} else if t > footMax {
				t = footMax
			}
			ex := cx - t*ux
			ey := cy - t*uy
			dist := float32(math.Sqrt(float64(ex*ex + ey*ey)))
			cov := edge - dist
			if cov <= 0 {
				continue
			}
			if cov >= 1 {
				cov = 1
			}
			blendPixel(img, px, py, rgba, cov)
		}
	}
}

func AbsF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func stampDot(img *image.RGBA, pxClip image.Rectangle, p gfx.Point, halfW float32, rgba color.RGBA) {
	pad := halfW + 1
	x0 := int(math.Floor(float64(p.X - pad)))
	y0 := int(math.Floor(float64(p.Y - pad)))
	x1 := int(math.Ceil(float64(p.X + pad)))
	y1 := int(math.Ceil(float64(p.Y + pad)))
	if x0 < pxClip.Min.X {
		x0 = pxClip.Min.X
	}
	if y0 < pxClip.Min.Y {
		y0 = pxClip.Min.Y
	}
	if x1 > pxClip.Max.X {
		x1 = pxClip.Max.X
	}
	if y1 > pxClip.Max.Y {
		y1 = pxClip.Max.Y
	}
	edge := halfW + 0.5
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dx := float32(px) + 0.5 - p.X
			dy := float32(py) + 0.5 - p.Y
			dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
			cov := edge - dist
			if cov <= 0 {
				continue
			}
			if cov >= 1 {
				cov = 1
			}
			blendPixel(img, px, py, rgba, cov)
		}
	}
}

func blendPixel(img *image.RGBA, px, py int, src color.RGBA, cov float32) {
	if cov >= 1 && src.A == 255 {
		img.SetRGBA(px, py, src)
		return
	}
	dst := img.RGBAAt(px, py)
	a := float32(src.A) / 255 * cov
	ia := 1 - a
	out := color.RGBA{
		R: uint8(float32(src.R)*a + float32(dst.R)*ia),
		G: uint8(float32(src.G)*a + float32(dst.G)*ia),
		B: uint8(float32(src.B)*a + float32(dst.B)*ia),
		A: uint8(float32(src.A)*cov + float32(dst.A)*ia),
	}
	img.SetRGBA(px, py, out)
}

func clampRect(bounds image.Rectangle, rect gfx.Rect) image.Rectangle {
	x0 := int(rect.X)
	y0 := int(rect.Y)
	x1 := int(rect.X + rect.W)
	y1 := int(rect.Y + rect.H)
	if x1 < x0 {
		x1 = x0
	}
	if y1 < y0 {
		y1 = y0
	}
	r := image.Rect(x0, y0, x1, y1)
	return r.Intersect(bounds)
}

func toRGBA(c gfx.Color) color.RGBA {
	return color.RGBA{
		R: toByte(c.R),
		G: toByte(c.G),
		B: toByte(c.B),
		A: toByte(c.A),
	}
}

// toPremultipliedRGBA is ToRGBA for the one consumer that needs the
// STANDARD LIBRARY's convention rather than this package's.
//
// Color (and ToRGBA) are straight/unassociated: R is the ink's own red
// whatever the alpha is, which is what the hand-written blend helpers in
// backend_cpu.go expect. Go's color.RGBA is alpha-PREMULTIPLIED, and
// image/draw — which the glyph rasterizer composites through — reads it
// that way. Handing it a straight colour makes any channel above the alpha
// an invalid premultiplied value, and semi-transparent text came out dark
// and hue-shifted (grey #b7b7b7 at 50% painted as #373737, red as grey).
func toPremultipliedRGBA(c gfx.Color) color.RGBA {
	a := c.A
	switch {
	case a <= 0:
		return color.RGBA{}
	case a > 1:
		a = 1
	}
	return color.RGBA{
		R: toByte(c.R * a),
		G: toByte(c.G * a),
		B: toByte(c.B * a),
		A: toByte(a),
	}
}

// uniformCache memoizes the result of image.NewUniform per color so
// the text-drawing hot path (which builds a font.Drawer per call)
// doesn't allocate a fresh Uniform on every glyph run. Keyed by the
// already-quantized color.RGBA (4 bytes, comparable). Set-once +
// read-many — a typical theme + syntax palette has under 100 distinct
// colors, so cap and eviction aren't needed.
var (
	uniformCacheMu sync.RWMutex
	uniformCache   = map[color.RGBA]*image.Uniform{}
)

func cachedUniform(c color.RGBA) *image.Uniform {
	uniformCacheMu.RLock()
	if u, ok := uniformCache[c]; ok {
		uniformCacheMu.RUnlock()
		return u
	}
	uniformCacheMu.RUnlock()

	uniformCacheMu.Lock()
	defer uniformCacheMu.Unlock()
	if u, ok := uniformCache[c]; ok {
		return u
	}
	u := image.NewUniform(c)
	uniformCache[c] = u
	return u
}

func toByte(v float32) uint8 {
	switch {
	case v <= 0:
		return 0
	case v >= 1:
		return 255
	default:
		return uint8(v*255 + 0.5)
	}
}

func maxFloat(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

// filterLayerCrop is the part of a filtered layer (full, device pixels) a
// paint under clip has to render: all of it for a filter of unknown reach,
// otherwise the clip grown by the filter's reach (gfx.InputMargined) and cut
// on the layer's FilterGrid, so that the pixels inside the clip come out as
// in a render of the whole layer. YouTube's watch page has a 1280×490
// blur(15px) backdrop under its player; a repaint of the progress bar over
// it rendered and blurred all 2.5 M device pixels of it, every frame.
func filterLayerCrop(full, clip gfx.Rect, f gfx.ImageFilter) gfx.Rect {
	im, ok := f.(gfx.InputMargined)
	if !ok {
		return full
	}
	m := im.InputMargin()
	if m < 0 || full.IsEmpty() {
		return full
	}
	fr := rectToPixelRectOut(full)
	cr := rectToPixelRectOut(clip).Inset(-m)
	g := gfx.FilterGrid
	down := func(v, org int) int { return org + floorDivInt(v-org, g)*g }
	up := func(v, org int) int { return org + -floorDivInt(-(v-org), g)*g }
	cr = image.Rect(down(cr.Min.X, fr.Min.X), down(cr.Min.Y, fr.Min.Y), up(cr.Max.X, fr.Min.X), up(cr.Max.Y, fr.Min.Y)).Intersect(fr)
	if cr.Empty() {
		// Nothing of the layer shows: keep a sliver so the stack stays
		// balanced without rendering anything.
		return gfx.Rect{X: float32(fr.Min.X), Y: float32(fr.Min.Y)}
	}
	if cr == fr {
		return full
	}
	return gfx.Rect{X: float32(cr.Min.X), Y: float32(cr.Min.Y), W: float32(cr.Dx()), H: float32(cr.Dy())}
}

func floorDivInt(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}
