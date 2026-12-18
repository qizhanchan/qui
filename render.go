package qui

import (
	"image"
	"image/color"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/render"
)

// The rasterizers and renderers live in internal/render. The aliases and
// wrappers below are their public face; the WebGPU entry points (GPU
// widgets, custom shaders) are in render_gpu.go.

type (
	// CPUReadback is the optional ability to produce a CPU-side copy of the
	// finished frame when the backend's pixels do NOT live in system memory.
	CPUReadback = render.CPUReadback

	// CPURenderer is the renderer for surfaces without a GPU path: the
	// browser canvas, X11, the headless backend. It stops at the finished
	// *image.RGBA and lets the platform surface composite it
	// (platformSurface.presentCPU).
	CPURenderer = render.CPURenderer

	// AutoRenderer asks the window for its best presentation: a
	// WebGPURenderer where the surface offers a GPU target and Dawn loads,
	// a CPURenderer otherwise — see window_renderer.go and
	// docs/rfc/0003-webgpu.zh.md.
	AutoRenderer = render.AutoRenderer

	// GLRenderer is the old name of AutoRenderer. There is no OpenGL in qui
	// any more.
	//
	// Deprecated: use AutoRenderer (NewAutoRenderer).
	GLRenderer = render.AutoRenderer

	// RasterBackend is the abstraction below the Canvas frontend. Everything
	// that reads state (matrix, clip stack, layer bookkeeping) and dispatches
	// on Shape lives on the ImageCanvas frontend. Everything that TURNS
	// primitives INTO PIXELS lives on a RasterBackend implementation.
	RasterBackend = render.RasterBackend

	// Compositor composites prepared pixels (video frames, pushed RGBA
	// frames) into the frame being presented — see
	// RetainedCompositorCanvas.
	Compositor = render.Compositor
	// ImmediateCanvas tells a canvas that rasters as it draws from one
	// that records (and keeps the images drawn).
	ImmediateCanvas = render.ImmediateCanvas
	// PartialPixelsCompositor updates part of a DrawPixels texture.
	PartialPixelsCompositor = render.PartialPixelsCompositor
	// EffectCompositor draws a bitmap with PixelEffects: opacity and a
	// mask applied as it is composited (RFC 0010).
	EffectCompositor = render.EffectCompositor
	PixelEffects     = render.PixelEffects

	// RetainedCompositorCanvas is implemented by the canvases of the GPU-
	// presenting renderer (WebGPU): retained draws that composite
	// video-like content under the 2D layer, shown through the holes
	// Canvas.ClearRect opened. Type-assert the canvas passed to Draw.
	RetainedCompositorCanvas = render.RetainedCompositorCanvas
	// RetainedOverlayCanvas composites retained draws over the 2D layer
	// (GPU-composited animated layers).
	RetainedOverlayCanvas = render.RetainedOverlayCanvas
	// CrossThreadRetainedCanvas takes retained draws a page window's host
	// composites under the 2D layer on its own threads (RFC 0005).
	CrossThreadRetainedCanvas = render.CrossThreadRetainedCanvas
	// VideoSurfaceCanvas takes a video surface of a page whose host is in
	// another process (page_video.go).
	VideoSurfaceCanvas = render.VideoSurfaceCanvas
	// CompositorOverlayCanvas queues overlay draws the compositor thread
	// may also run (RFC 0004 R4).
	CompositorOverlayCanvas = render.CompositorOverlayCanvas
	// FrameTimer gives a Compositor's frame time.
	FrameTimer = render.FrameTimer
	// GPURasterizer rasterizes Pictures into renderer textures (RFC 0004
	// R5); TextureCompositor shows them.
	GPURasterizer     = render.GPURasterizer
	TextureCompositor = render.TextureCompositor

	// Picture is a recorded display list (RFC 0004 R1): what a canvas from
	// NewPictureCanvas drew, replayable onto any raster target, on any
	// thread when WorkerSafe.
	Picture = render.Picture
	// PictureRecorder finishes a NewPictureCanvas recording.
	PictureRecorder = render.PictureRecorder
	// RasterTask is a Picture being rasterized by the worker pool.
	RasterTask = render.RasterTask

	// YUVPlane is one 8-bit plane for Compositor.DrawYUV420.
	YUVPlane = render.YUVPlane
)

// NewAutoRenderer returns a renderer request the window resolves to its
// best presentation (see AutoRenderer).
func NewAutoRenderer() *AutoRenderer { return render.NewAutoRenderer() }

// NewGLRenderer is the old name of NewAutoRenderer.
//
// Deprecated: use NewAutoRenderer.
func NewGLRenderer() *AutoRenderer { return render.NewAutoRenderer() }

// NewCPURenderer creates a renderer that rasterizes on the CPU and hands
// finished frames to the platform compositor.
func NewCPURenderer() *CPURenderer { return render.NewCPURenderer() }

// ColorToRGBA converts a qui.Color into the standard color.RGBA used by
// Go's image package — handy when callers need to fill an arbitrary
// *image.RGBA without going through the Canvas surface (e.g. to paint
// a background before handing the canvas to a widget for snapshotting).
func ColorToRGBA(c Color) color.RGBA { return render.ColorToRGBA(c) }

// NewImageCanvas wraps an *image.RGBA into a Canvas suitable for headless
// rendering — same rasterizer as the production CPU path, but with no
// Window or GPU dependency. Use this in tests and golden-image
// snapshot harnesses. The returned canvas comes pre-initialized with a
// state stack whose bottom frame's clip equals the image's full bounds,
// so test code can immediately FillRect / DrawText / Save / ClipRect
// without manual setup.
func NewImageCanvas(img *image.RGBA) Canvas { return render.NewImageCanvas(img) }

// MarkImageVolatile registers img as a bitmap its owner keeps drawing
// into after showing it (a <canvas> element's backing store): recorded
// display lists copy it instead of sharing it.
func MarkImageVolatile(img *image.RGBA) { gfx.MarkVolatile(img) }

// NewPictureCanvas returns a canvas that records into a Picture covering
// bounds (device pixels) instead of rasterizing.
func NewPictureCanvas(bounds image.Rectangle) (Canvas, *PictureRecorder) {
	return render.NewPictureCanvas(bounds)
}

// ScheduleRaster rasterizes rect of pic (device pixels of the recording)
// on the raster worker pool; see render.ScheduleRaster.
func ScheduleRaster(pic *Picture, rect image.Rectangle, prio int, onDone func(*RasterTask)) *RasterTask {
	return render.ScheduleRaster(pic, rect, prio, onDone)
}

// RegisterMemSource adds a cache to the QUI_DEBUG_MEM report: f returns
// its bytes and entries, and is called from a background goroutine.
func RegisterMemSource(name string, f func() (bytes int64, entries int)) {
	render.RegisterMemSource(name, f)
}

// DeferredImage is an image decoded on demand (see gfx.DeferredImage).
type DeferredImage = gfx.DeferredImage

// ScaledImage is img as sampled at scale, from the image decode cache
// (render.ScaledImage).
func ScaledImage(img image.Image, scale float32) image.Image { return render.ScaledImage(img, scale) }
