package qui

import (
	"image"
	"image/color"
	"runtime"
	"testing"
	"unsafe"
)

// tileTestCanvas composites retained draws under its 2D layer (a WebGPU
// host's canvas, minus the GPU).
type tileTestCanvas struct {
	Canvas
	draws []func(Compositor)
}

func (c *tileTestCanvas) QueueRetainedDraw(_ any, _ Rect, fn func(Compositor)) {
	c.draws = append(c.draws, fn)
}

// uploadCounter records DrawPixels: which keys uploaded (version changed)
// and where each tile landed.
type uploadCounter struct {
	versions map[any]uint64
	uploads  map[any]int
	dst      map[any]Rect
}

func (u *uploadCounter) DrawPixelBuffer(unsafe.Pointer, Rect, Rect) bool { return false }
func (u *uploadCounter) DrawYUV420(any, uint64, [3]YUVPlane, [9]float32, [3]float32, [3]float32, Rect, Rect) bool {
	return false
}
func (u *uploadCounter) FramebufferSize() Size { return Size{W: 1000, H: 1000} }
func (u *uploadCounter) DrawPixels(key any, version uint64, _ unsafe.Pointer, _, w, h int, _ bool, _, dst Rect) bool {
	if version == 0 || u.versions[key] != version {
		u.uploads[key]++
		u.versions[key] = version
	}
	u.dst[key] = dst
	return true
}

// The frame goes to a GPU host as tiles under the 2D layer; a commit that
// changed one small area re-uploads only the tiles it touched.
func TestPageViewGPUTiles(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 600, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	v := NewPageView(h)
	v.BaseWidget.Layout(Rect{X: 10, Y: 20, W: 600, H: 300})
	v.scale = 1
	v.front = image.NewRGBA(image.Rect(0, 0, 600, 300))
	v.noteFrontChanged(v.front.Bounds())

	img := image.NewRGBA(image.Rect(0, 0, 700, 400))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	comp := &uploadCounter{versions: map[any]uint64{}, uploads: map[any]int{}, dst: map[any]Rect{}}
	draw := func() {
		c := &tileTestCanvas{Canvas: NewImageCanvas(img)}
		v.Draw(c)
		if len(c.draws) == 0 {
			t.Fatal("no retained tile draw queued")
		}
		for _, fn := range c.draws {
			fn(comp)
		}
	}
	draw()
	// 600x300 in 256-px tiles: 3 columns x 2 rows.
	if len(comp.uploads) != 6 {
		t.Fatalf("first frame uploaded %d tiles, want 6", len(comp.uploads))
	}
	if got := comp.dst[pageTileKey{view: v, x: 2, y: 1}]; got != (Rect{X: 10 + 512, Y: 20 + 256, W: 88, H: 44}) {
		t.Fatalf("corner tile placed at %v", got)
	}
	// The 2D layer is open over the page so the tiles show through.
	if a := img.RGBAAt(300, 200).A; a != 0 {
		t.Fatalf("page area alpha in the 2D layer = %d, want 0 (a hole)", a)
	}
	if px := img.RGBAAt(5, 5); px != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("outside the view = %v, want untouched", px)
	}

	v.noteFrontChanged(image.Rect(300, 10, 320, 30)) // inside tile (1,0)
	draw()
	for k, n := range comp.uploads {
		want := 1
		if k == (pageTileKey{view: v, x: 1, y: 0}) {
			want = 2
		}
		if n != want {
			t.Errorf("tile %v uploaded %d times, want %d", k, n, want)
		}
	}
}
