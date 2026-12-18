package render

import (
	"image"
	"os"

	"github.com/qizhanchan/qui/internal/gfx"
)

// CPURenderer is the renderer for surfaces without a GPU path: the browser
// canvas, X11, the headless backend, and cocoa windows presenting through
// CALayer contents. It runs the same ImageCanvas frontend and cpuBackend
// rasterizer as the GPU-presenting renderers, but stops at the finished
// *image.RGBA and lets the platform surface composite it
// (platformSurface.presentCPU).
//
// It is pure Go and compiles everywhere, which is what makes it the
// renderer for builds without cgo (GOOS=js, CGO_ENABLED=0).
//
// GPU affordances (GPUCanvas, RetainedCompositorCanvas, GPU hooks) are
// absent: its canvas does not implement them, so widgets that type-assert
// for them take their CPU fallback, exactly as under NoopRenderer.
type CPURenderer struct {
	img         *image.RGBA
	backend     *CPUBackend
	logicalSize gfx.Size
	// damage is the physical-pixel area the frame being rendered changed
	// (SetDamage); empty means unknown, i.e. the whole frame.
	damage image.Rectangle
	// damageRects: the separate rectangles within damage (SetDamageRects),
	// nil when unknown.
	damageRects []image.Rectangle
	// moved is what the frame's ScrollPixels moved (SetMovedDamage).
	moved       image.Rectangle
	transparent bool
	// recording is the frame's display list under QUI_RECORD_FRAMES=1:
	// the frame is recorded, then played onto the buffer at End.
	recording *PictureRecorder
	// sink takes the frame's retained overlay draws (renderer_cpu_sink.go).
	sink       RetainedSink
	sinkActive bool // this frame began on the sink
	// sinkDescribed: SetDescribedOverlays.
	sinkDescribed bool
}

// recordFrames turns on record-then-play for every CPU frame — the
// conformance mode for display lists (picture.go): with it on, every
// window test and golden runs through Picture playback.
var recordFrames = os.Getenv("QUI_RECORD_FRAMES") == "1"

// NewCPURenderer creates a renderer that rasterizes on the CPU and hands
// finished frames to the platform compositor.
func NewCPURenderer() *CPURenderer { return &CPURenderer{} }

// Begin starts a frame of the given physical size.
func (r *CPURenderer) Begin(windowSize gfx.Size) gfx.Canvas {
	w := int(maxFloat(windowSize.W, 1))
	h := int(maxFloat(windowSize.H, 1))
	if r.img == nil || r.img.Rect.Dx() != w || r.img.Rect.Dy() != h {
		r.img = image.NewRGBA(image.Rect(0, 0, w, h))
		// A reallocated buffer holds nothing from the previous frame, so
		// whatever damage the window computed, all of it must be shown.
		r.damage = image.Rectangle{}
		r.damageRects = nil
		r.moved = image.Rectangle{}
	}
	if r.logicalSize.W == 0 || r.logicalSize.H == 0 {
		r.logicalSize = windowSize
	}
	if r.backend == nil {
		r.backend = newCPUBackend(r.img)
		r.backend.SetDeferFills(deferFillsDefault)
	} else {
		r.backend.SetBase(r.img)
	}
	r.backend.Begin(windowSize)
	if recordFrames {
		c, rec := NewPictureCanvas(r.img.Rect)
		r.recording = rec
		return c
	}
	state := gfx.NewCanvasState(gfx.Rect{W: float32(w), H: float32(h)})
	ic := imageCanvas{CanvasState: state, Backend: r.backend, Layers: newFrontendLayerTracker()}
	if r.sink != nil {
		r.sinkActive = true
		r.sink.RetainedBegin(r.damage, r.damageRects)
		if r.sinkDescribed {
			return describedSinkCanvas{imageCanvas: ic, sink: r.sink}
		}
		return sinkImageCanvas{imageCanvas: ic, sink: r.sink}
	}
	return ic
}

// End finishes the frame. The pixels stay in the renderer's buffer for
// FrameImage / Snapshot.
func (r *CPURenderer) End() {
	if rec := r.recording; rec != nil && r.backend != nil {
		r.recording = nil
		rec.Finish().Playback(r.backend, image.Point{}, r.img.Rect)
	}
	if r.backend != nil {
		r.backend.End()
	}
	if r.sinkActive {
		r.sinkActive = false
		r.sink.RetainedEnd()
	}
}

// ReleaseFrame drops the frame buffer between frames; the next Begin
// allocates a fresh one and reports the whole frame as new. False when
// there was none to drop.
func (r *CPURenderer) ReleaseFrame() bool {
	if r == nil || r.img == nil {
		return false
	}
	r.img = nil
	r.damage, r.damageRects, r.moved = image.Rectangle{}, nil, image.Rectangle{}
	if r.backend != nil {
		r.backend.SetBase(nil)
	}
	return true
}

// FrameImage implements CPUFrameSource.
func (r *CPURenderer) FrameImage() *image.RGBA {
	if r == nil {
		return nil
	}
	return r.img
}

// FrameDamage reports the area of FrameImage the last frame changed, or
// an empty rectangle when the whole frame must be treated as new.
func (r *CPURenderer) FrameDamage() image.Rectangle {
	if r == nil || r.img == nil {
		return image.Rectangle{}
	}
	return r.damage.Intersect(r.img.Rect)
}

// SetLogicalSize records the window's logical (point) size for the next
// frame. Window.Step calls it before Begin.
func (r *CPURenderer) SetLogicalSize(s gfx.Size) {
	if r != nil {
		r.logicalSize = s
	}
}

// SetDamage records the physical-pixel area the coming frame repaints.
func (r *CPURenderer) SetDamage(rect image.Rectangle) {
	if r != nil {
		r.damage = rect
		r.damageRects = r.damageRects[:0]
		r.moved = image.Rectangle{}
	}
}

// SetDamageRects records the separate rectangles of the coming frame's
// damage (the window's paint clips). Called after SetDamage, whose
// rectangle also covers what a ScrollPixels moved.
func (r *CPURenderer) SetDamageRects(rects []image.Rectangle) {
	if r == nil {
		return
	}
	r.damageRects = append(r.damageRects[:0], rects...)
}

// SetMovedDamage records what the coming frame's ScrollPixels moved.
func (r *CPURenderer) SetMovedDamage(m image.Rectangle) {
	if r != nil {
		r.moved = m
	}
}

// FrameDamageRects reports the separate rectangles of FrameDamage: the
// window's paint clips and what a ScrollPixels moved. nil when they are
// not known, or do not make up FrameDamage exactly.
func (r *CPURenderer) FrameDamageRects() []image.Rectangle {
	if r == nil || r.img == nil || len(r.damageRects) == 0 || r.damage.Empty() {
		return nil
	}
	out := make([]image.Rectangle, 0, len(r.damageRects)+1)
	var all image.Rectangle
	for _, d := range append(r.damageRects, r.moved) {
		if d = d.Intersect(r.img.Rect); !d.Empty() {
			out = append(out, d)
			all = all.Union(d)
		}
	}
	if len(out) < 2 || all != r.damage.Intersect(r.img.Rect) {
		return nil
	}
	return out
}

// SetTransparent records whether untouched pixels should stay transparent
// (overlay panels). The CPU rasterizer already preserves alpha; the flag
// is kept for the presenting surface.
func (r *CPURenderer) SetTransparent(on bool) {
	if r != nil {
		r.transparent = on
	}
}

// IsTransparent reports whether SetTransparent turned transparency on.
func (r *CPURenderer) IsTransparent() bool { return r != nil && r.transparent }

// Snapshot returns a copy of the last rendered frame, or nil before the
// first frame.
func (r *CPURenderer) Snapshot() *image.RGBA {
	if r == nil || r.img == nil {
		return nil
	}
	dst := image.NewRGBA(r.img.Rect)
	copy(dst.Pix, r.img.Pix)
	return dst
}
