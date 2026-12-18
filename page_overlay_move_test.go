package qui

import (
	"image"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/render"
)

type recComp struct {
	src, dst []gfx.Rect
}

func (r *recComp) DrawPixelBuffer(unsafe.Pointer, gfx.Rect, gfx.Rect) bool { return true }
func (r *recComp) DrawPixels(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst gfx.Rect) bool {
	r.src, r.dst = append(r.src, src), append(r.dst, dst)
	return true
}
func (r *recComp) DrawYUV420(any, uint64, [3]render.YUVPlane, [9]float32, [3]float32, [3]float32, gfx.Rect, gfx.Rect) bool {
	return true
}
func (r *recComp) FramebufferSize() gfx.Size { return gfx.Size{} }

// An overlay draw of scrolled content (a marquee composited on the GPU)
// moves with its scroller while the host shows it ahead of the page — and
// is cut to the scroller's viewport and kept off the fixed boxes over it,
// which are in the 2D layer UNDER the overlay: unmoved, it stayed where
// the page last drew it while the text around it scrolled; moved without
// the cut, it would slide over the sticky header.
func TestOverlayDrawMovesWithHostScroll(t *testing.T) {
	draw := func(o offsetCompositor) *recComp {
		rc := &recComp{}
		o.c = rc
		// A 100x100 tile at page (50, 300), drawn 1:1.
		o.DrawPixels(nil, 1, nil, 0, 100, 100, false, gfx.Rect{W: 100, H: 100}, gfx.Rect{X: 50, Y: 300, W: 100, H: 100})
		return rc
	}
	// The view shows the page at (10, 80) of the host.
	base := offsetCompositor{dx: 10, dy: 80}

	rc := draw(base)
	if len(rc.dst) != 1 || rc.dst[0] != (gfx.Rect{X: 60, Y: 380, W: 100, H: 100}) || rc.src[0] != (gfx.Rect{W: 100, H: 100}) {
		t.Fatalf("not ahead: %v from %v", rc.dst, rc.src)
	}

	// The host is 260 px ahead: the tile's top 40 px slide under a header
	// that covers page y < 80; the scroller's viewport is the whole page.
	mv := &overlayMove{shift: image.Pt(0, 260), clip: image.Rect(0, 0, 400, 600), holes: []image.Rectangle{image.Rect(0, 0, 400, 80)}}
	withMove := base
	withMove.move = mv
	rc = draw(withMove)
	if len(rc.dst) != 1 {
		t.Fatalf("moved under the header: %d parts %v, want the one below it", len(rc.dst), rc.dst)
	}
	// Page y 40..140 after the move; 80..140 shows: host y 160..220.
	if want := (gfx.Rect{X: 60, Y: 160, W: 100, H: 60}); rc.dst[0] != want {
		t.Fatalf("moved: drawn at %v, want %v", rc.dst[0], want)
	}
	if want := (gfx.Rect{X: 0, Y: 40, W: 100, H: 60}); rc.src[0] != want {
		t.Fatalf("moved: source %v, want %v (the tile's lower 60 px)", rc.src[0], want)
	}

	// Moved out of the scroller's viewport: nothing is drawn.
	mv2 := &overlayMove{shift: image.Pt(0, -400), clip: image.Rect(0, 0, 400, 600)}
	withMove.move = mv2
	if rc = draw(withMove); len(rc.dst) != 0 {
		t.Fatalf("moved out of the viewport: still drawn at %v", rc.dst)
	}
}

type overlaysShownRenderer struct {
	*CPURenderer
	shown bool
}

func (r *overlaysShownRenderer) CompositorOverlaysShown() bool { return r.shown }

// While the window shows a compositor-safe overlay draw the compositor
// thread is not presenting, the window itself keeps a redraw pending for
// every refresh: the animation's frames come from the display, not from
// whenever the draw's owner (a page thread on a timer) asks.
func TestWindowDrivesCompositorOverlays(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewHeadlessWindowForTest(200, 100)
	if err != nil {
		t.Skip(err)
	}
	defer w.Destroy()
	r := &overlaysShownRenderer{CPURenderer: NewCPURenderer()}
	w.SetRenderer(r)
	w.SetRoot(NewContainer(FlexLayout{}))
	w.Invalidate()
	w.Step()
	if w.gpuRedrawPending() {
		t.Fatal("no overlay shown: nothing to drive")
	}
	r.shown = true
	w.Step()
	if !w.gpuRedrawPending() {
		t.Fatal("an overlay is shown: a redraw must be pending for the next refresh")
	}
	if d := w.nextFrameWait(time.Now()); d > frameInterval {
		t.Fatalf("the loop would sleep %v with an animating overlay", d)
	}
	r.shown = false
	w.Step() // consumes the pending redraw
	w.Step()
	if w.gpuRedrawPending() {
		t.Fatal("the overlay is gone: the window must go back to sleep")
	}
}
