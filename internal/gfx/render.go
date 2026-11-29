package gfx

import "image"

// VectorSource is something that can rasterize itself at an arbitrary
// pixel size. The svg subpackage's Icon type is the canonical
// implementation, but the interface is intentionally minimal so other
// resolution-independent assets (e.g. an emoji vector path, a future
// path/glyph type) can plug in without depending on a specific format.
//
// Rasterize must return an image whose Bounds().Dx() == width and
// Bounds().Dy() == height. tint applies as a monochrome recolor for
// single-color glyphs — implementations are free to ignore it for
// multi-color sources. Implementations are expected to cache results
// keyed by (width, height, tint), since DrawVector is called every
// repaint.
type VectorSource interface {
	Rasterize(width, height int, tint Color) image.Image
}

// OnceVectorSource is a VectorSource whose picture is drawn once and not
// kept: RasterizeInto renders it into dst (zeroed, with its origin at
// (0,0)) at dst's size. A canvas draws such a source through a pooled
// bitmap instead of asking for an image the source would keep — for a
// picture that is replaced before it is drawn again (a mask image a page
// sets anew every video frame), where a kept bitmap per picture is only
// garbage.
type OnceVectorSource interface {
	VectorSource
	RasterizeInto(dst *image.RGBA, tint Color)
}

// RegionVectorSource is a OnceVectorSource that can render part of its
// picture: RasterizeRegion renders what lies at origin of the picture
// drawn at w×h into dst (zeroed, its origin at (0,0)), dst's size — a
// canvas whose clip shows a small part of a large picture rasterizes that
// part, as Chromium plays a display list back only over the rect a tile
// needs.
type RegionVectorSource interface {
	OnceVectorSource
	RasterizeRegion(dst *image.RGBA, w, h int, origin image.Point, tint Color)
}

// DrawVector is a thin shim that forwards to the canvas's own DrawVector
// method. Kept as a free function for the historical call sites (svg
// examples, widget helpers, embedded apps) that pre-date DrawVector
// being part of Canvas. New code should call canvas.DrawVector(…)
// directly.
func DrawVector(canvas Canvas, src VectorSource, rect Rect, tint Color) {
	if canvas == nil || src == nil {
		return
	}
	canvas.DrawVector(src, rect, tint)
}

// Canvas is the drawing surface. Every draw method honors the current
// state-stack frame: input rects are in LOGICAL coordinates, the canvas
// scales them by the cumulative scale and intersects with the current
// clip before rasterizing.
//
// State stack (Save/Restore/ClipRect/Scale) is the Skia model — it
// replaced the previous clipCanvas / scaleCanvas wrappers. Lexical
// scoping is the idiomatic usage:
//
//	id := canvas.Save()
//	canvas.ClipRect(innerRect)
//	defer canvas.RestoreTo(id)
//	// ... drawing inside innerRect, in logical coords ...
//
// Adding a new draw primitive means adding one method here (and to
// every backend); the rasterizer at the bottom is the only place that
// has to know about clip / scale composition.
type Canvas interface {
	// State stack — matches Skia's SkCanvas matrix/clip stack contract.
	// Translate / Scale / Rotate / Concat all post-multiply the current
	// frame's matrix (drawing happens "after" the new transform).
	Save() int
	Restore()
	RestoreTo(depth int)
	ClipRect(rect Rect)
	Scale(sx, sy float32)
	Translate(dx, dy float32)
	Rotate(theta float32)
	Concat(m Matrix)
	ClipBounds() Rect
	CurrentMatrix() Matrix

	// SaveLayer pushes an offscreen compositing layer. All draw calls
	// between this point and the matching Restore/RestoreTo write into
	// a fresh RGBA sized to `bounds` (intersected with the current
	// clip); on unwind the offscreen composites back through
	// paint.BlendMode with paint.effectiveAlpha() as an extra opacity
	// multiplier. Returns the depth to pass to RestoreTo.
	//
	// This is the primitive Skia uses for blur / drop-shadow /
	// glassmorphism / faded-widget transitions. Nested SaveLayer is
	// supported; the innermost active layer receives all draws.
	SaveLayer(bounds Rect, paint Paint) int

	// ClipPath narrows the current clip to the interior of `path`
	// (non-zero winding rule + 4x AA coverage). Implemented as an
	// internal SaveLayer + DstIn mask on Restore, so nested clip paths
	// compose correctly and every rasterizer respects the mask without
	// per-rasterizer changes. The caller must wrap in Save/Restore
	// (same convention as ClipRect); a bare ClipPath is not
	// self-undoable.
	ClipPath(path *Path)

	// DrawShape is the unified geometry+paint primitive. Every
	// backend's rasterization funnels through this one method, so
	// adding a new visual property (AntiAlias, BlendMode, …) means
	// adding a field to Paint — not a new method to every backend.
	// The convenience methods below (FillRect, StrokeRoundedRect, …)
	// are thin wrappers that construct a Shape + Paint pair and call
	// DrawShape; widget code can use either surface.
	DrawShape(shape Shape, paint Paint)

	// Draw primitives — all auto-clipped to the current stack frame.
	//
	// A paint whose color has zero alpha draws nothing, as on a web
	// canvas: Color{} (ColorTransparent, CSS transparent) is "no paint",
	// never an eraser. To make pixels transparent use ClearRect.

	// Clear sets every pixel inside the current clip to color —
	// replacing what was there, not blending over it. Clear(ColorTransparent)
	// leaves the clip fully transparent.
	Clear(color Color)
	// ClearRect makes rect (under the current transform, inside the
	// clip) fully transparent, like CanvasRenderingContext2D.clearRect.
	// This is how a widget composited by GL underneath the 2D layer
	// (VideoView, scene3d.Viewport, WebView) opens a hole for its texture.
	// Inside a SaveLayer it clears the layer's pixels. Rotated transforms
	// clear the rect's axis-aligned bounds.
	ClearRect(rect Rect)
	FillRect(rect Rect, color Color)
	FillRoundedRect(rect Rect, radius float32, color Color)
	StrokeRect(rect Rect, color Color, width float32)
	StrokeRoundedRect(rect Rect, radius float32, color Color, width float32)
	DrawText(text string, rect Rect, color Color, font Font)
	DrawImage(img image.Image, rect Rect)
	DrawShadow(rect Rect, radius float32, spec ElevationSpec, color Color)
	DrawLine(p1, p2 Point, color Color, width float32)
	DrawPolyline(points []Point, color Color, width float32)
	DrawVector(src VectorSource, rect Rect, tint Color)
}

// RoundRectClipper is an optional Canvas capability: clip to a rounded
// rectangle without the offscreen layer ClipPath needs.
//
// ClipPath has to push a layer the size of the clipped box, rasterize a
// mask over all of it and composite it back — three passes over every
// pixel of the box, every frame. For a rounded rectangle only the corners
// need a mask: inside the corner boxes' complement the shape covers its
// bounds exactly. A rasterizing canvas therefore draws the content
// straight into its target under a rectangular clip and afterwards blends
// just the corner pixels back toward what was underneath (Skia's
// clipRRect, which needs no layer either). Overflow clipping doesn't
// isolate its content in CSS, so this is also the correct composition.
//
// path must be bounds with its corners rounded by the elliptical radii
// rx, ry (TL, TR, BR, BL; already overlap-scaled): the curve of each
// corner stays inside its rx×ry box. Like ClipPath, wrap the call in
// Save/RestoreTo. Canvases that can't take the fast path fall back to
// ClipPath(path).
type RoundRectClipper interface {
	ClipRoundRect(path *Path, bounds Rect, rx, ry [4]float32)
}

// ClipAware is implemented by Canvas (the state stack carries the
// current clip). The interface stays exported because external widgets
// (webview's GL scissor, ScrollView dirty-region short-circuit) use it
// as a capability probe — every qui Canvas satisfies it.
type ClipAware interface {
	// ClipBounds is the current clip in PHYSICAL pixels (GL scissor /
	// image-blit consumers).
	ClipBounds() Rect
	// ClipBoundsLogical is the same clip in LOGICAL coordinates — what
	// widgets that intersect it against their own Bounds() must use.
	ClipBoundsLogical() Rect
}

// CanvasWrapper is implemented by a canvas that wraps another to intercept
// a few methods (the scroll cache's probe canvases): Unwrap returns the
// wrapped canvas, so capability probes for optional drawing interfaces —
// typeset's baseline-anchored shaped lines — still find what the inner
// canvas implements. A wrapper must not override the drawing a probe
// reaches through it.
type CanvasWrapper interface {
	UnwrapCanvas() Canvas
}

// Renderer drives per-frame rendering and exposes a canvas.
type Renderer interface {
	Begin(windowSize Size) Canvas
	End()
}

// CPUFrameSource is an optional Renderer capability: the renderer can hand
// out the finished frame as a CPU image instead of presenting it itself.
//
// It exists so a platform surface that composites CPU pixels directly
// (CALayer contents on macOS, wl_shm on Wayland) can bypass the GPU
// round-trip entirely. Renderers that only know how to present through a
// GPU context simply don't implement it, and Window.present falls back to
// a buffer swap.
//
// The returned image is the renderer's own buffer and is reused on the next
// frame — a consumer must copy it or finish with it before returning.
type CPUFrameSource interface {
	// FrameImage returns the frame just rendered, or nil when this frame
	// has no CPU representation (a GPU-native backend that never touched
	// system memory).
	FrameImage() *image.RGBA
}

// NoopRenderer is a placeholder renderer that performs no drawing.
type NoopRenderer struct{}

type NoopCanvas struct {
	*CanvasState
}

func (NoopRenderer) Begin(s Size) Canvas {
	return NoopCanvas{CanvasState: NewCanvasState(Rect{W: s.W, H: s.H})}
}
func (NoopRenderer) End() {}

func (c NoopCanvas) Translate(dx, dy float32) { c.CanvasState.Translate(dx, dy) }
func (c NoopCanvas) Rotate(theta float32)     { c.CanvasState.Rotate(theta) }
func (c NoopCanvas) Concat(m Matrix)          { c.CanvasState.Concat(m) }
func (c NoopCanvas) CurrentMatrix() Matrix    { return c.CanvasState.CurrentMatrix() }

// SaveLayer on NoopCanvas degenerates to a plain Save — no offscreen
// buffer is allocated because NoopCanvas never rasterizes, but the
// clip-stack behavior still matches so callers using
// `depth := c.SaveLayer(...); defer c.RestoreTo(depth)` unwind the
// same amount of state as they would on a real canvas.
func (c NoopCanvas) SaveLayer(bounds Rect, _ Paint) int {
	depth := c.CanvasState.Save()
	c.CanvasState.ClipRect(bounds)
	return depth
}

// ClipPath on NoopCanvas narrows the rectangular clip to the path's
// bounding box — a no-op for the rasterizer (there isn't one) but the
// clip-stack behavior stays symmetric with ImageCanvas so tests that
// interleave ClipPath calls balance their Save/Restore pairs.
func (c NoopCanvas) ClipPath(path *Path) {
	if path == nil || path.IsEmpty() {
		return
	}
	c.CanvasState.ClipRect(path.Bounds())
}

func (NoopCanvas) DrawShape(Shape, Paint)                          {}
func (NoopCanvas) Clear(Color)                                     {}
func (NoopCanvas) ClearRect(Rect)                                  {}
func (NoopCanvas) FillRect(Rect, Color)                            {}
func (NoopCanvas) FillRoundedRect(Rect, float32, Color)            {}
func (NoopCanvas) StrokeRect(Rect, Color, float32)                 {}
func (NoopCanvas) StrokeRoundedRect(Rect, float32, Color, float32) {}
func (NoopCanvas) DrawText(string, Rect, Color, Font)              {}
func (NoopCanvas) DrawImage(image.Image, Rect)                     {}
func (NoopCanvas) DrawVector(VectorSource, Rect, Color)            {}
func (NoopCanvas) DrawShadow(Rect, float32, ElevationSpec, Color)  {}
func (NoopCanvas) DrawLine(Point, Point, Color, float32)           {}
func (NoopCanvas) DrawPolyline([]Point, Color, float32)            {}
