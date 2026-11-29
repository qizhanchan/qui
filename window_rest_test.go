package qui

import (
	"image"
	"runtime"
	"testing"
	"time"
)

// restTestBox fills its bounds red and draws a square that changes colour;
// changing it damages the square alone.
type restTestBox struct {
	BaseWidget
	on bool
}

func (b *restTestBox) Measure(avail Size) Size { return avail }
func (b *restTestBox) Draw(c Canvas) {
	c.FillRect(b.Bounds(), pageRed)
	col := Color{G: 1, A: 1}
	if b.on {
		col = pageBlue
	}
	c.FillRect(Rect{X: 10, Y: 10, W: 20, H: 20}, col)
}

// A page window that has painted nothing for a while lets its renderer's
// frame go; the frame the host took is untouched, and the next paint —
// whatever small part it damages — makes a whole frame again.
func TestPageWindowReleasesItsFrameAtRest(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	saved := restDelay
	restDelay = 20 * time.Millisecond
	defer func() { restDelay = saved }()
	th := NewSyncPageThread("test")
	defer th.Close()
	box := &restTestBox{BaseWidget: NewBaseWidget()}
	box.SetSelf(box)
	h := th.NewPageHost(PageHostConfig{Width: 120, Height: 80, Scale: 2, Setup: func(w *Window) { w.SetRoot(box) }})
	th.RunUntilIdle(20)
	before := h.Snapshot()
	if before == nil {
		t.Fatal("no frame committed")
	}
	frame := func() *image.RGBA {
		return h.win.renderer.(interface{ FrameImage() *image.RGBA }).FrameImage()
	}
	if frame() == nil {
		t.Fatal("the renderer holds no frame right after painting")
	}
	deadline := time.Now().Add(5 * time.Second)
	for frame() != nil {
		if time.Now().After(deadline) {
			t.Fatal("the page window still holds its frame long after its last paint")
		}
		time.Sleep(10 * time.Millisecond)
		th.RunUntilIdle(20)
	}
	if bad, ok := FramesClose(before, h.Snapshot(), 0); !ok || bad != 0 {
		t.Fatalf("the committed frame changed when the window came to rest (%d pixels)", bad)
	}

	box.on = true
	h.Do(func(w *Window) { w.InvalidateRect(Rect{X: 10, Y: 10, W: 20, H: 20}) })
	th.RunUntilIdle(20)
	img := h.Snapshot()
	pixelAt(t, img.RGBAAt(40, 40), 0, 255, "the changed square after the rest")
	pixelAt(t, img.RGBAAt(200, 140), 255, 0, "far from the damage after the rest")
	pixelAt(t, img.RGBAAt(2, 2), 255, 0, "the frame's corner after the rest")
	if frame() == nil {
		t.Fatal("the renderer holds no frame after painting again")
	}
}

// AtRest hooks run once, after the window stopped painting.
func TestAtRestRunsOnceAfterThePaintsStop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	saved := restDelay
	restDelay = 20 * time.Millisecond
	defer func() { restDelay = saved }()
	th := NewSyncPageThread("test")
	defer th.Close()
	box := &restTestBox{BaseWidget: NewBaseWidget()}
	box.SetSelf(box)
	ran := 0
	h := th.NewPageHost(PageHostConfig{Width: 120, Height: 80, Setup: func(w *Window) {
		w.SetRoot(box)
		w.AtRest(func() { ran++ })
	}})
	th.RunUntilIdle(20)
	if ran != 0 {
		t.Fatal("the hook ran before the window rested")
	}
	deadline := time.Now().Add(5 * time.Second)
	for ran == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the hook never ran")
		}
		time.Sleep(10 * time.Millisecond)
		th.RunUntilIdle(20)
	}
	h.Do(func(w *Window) { w.Invalidate() })
	th.RunUntilIdle(20)
	time.Sleep(60 * time.Millisecond)
	th.RunUntilIdle(20)
	if ran != 1 {
		t.Fatalf("the hook ran %d times, want once", ran)
	}
}
