package qui

import (
	"runtime"
	"testing"
	"time"
)

// The refresh grid: whatever point of it the display link reports — a
// refresh still ahead, or one behind because its callback is late — a
// moment in time maps to the latest refresh at or before it, and its
// number advances by exactly one per period.
func TestVsyncGrid(t *testing.T) {
	const p = 16 * time.Millisecond
	// The display refreshes at …, 0, 16, 32, 48 ms; the link reports
	// refresh `seq` at 16*seq ms, some periods ahead of when it is asked.
	at := func(now time.Duration, reported uint64) (back time.Duration, frame uint64) {
		t.Helper()
		back, frame, ok := vsyncGrid(now-time.Duration(reported)*p, p, reported)
		if !ok {
			t.Fatalf("now=%v reported=%d: not ok", now, reported)
		}
		return
	}
	// At 5 ms into the refresh at 32 ms (refresh 2), the link reporting
	// the refresh two ahead (4), one ahead (3), the current one (2), or —
	// its callbacks late — the previous ones (1, 0).
	var want uint64
	for _, reported := range []uint64{4, 3, 2, 1, 0} {
		back, frame := at(37*time.Millisecond, reported)
		if back != 5*time.Millisecond {
			t.Fatalf("reported %d: latest refresh %v ago, want 5ms", reported, back)
		}
		if want == 0 {
			want = frame
		}
		if frame != want || frame == 0 {
			t.Fatalf("reported %d: frame %d, want %d whatever the link reports", reported, frame, want)
		}
	}
	// One number per period, changing exactly on the grid.
	_, f0 := at(47*time.Millisecond, 4)
	_, f1 := at(48*time.Millisecond, 4)
	_, f2 := at(63*time.Millisecond, 5)
	_, f3 := at(64*time.Millisecond, 5)
	if f0 != want || f1 != want+1 || f2 != want+1 || f3 != want+2 {
		t.Fatalf("frames at 47, 48, 63, 64 ms: %d %d %d %d, want %d %d %d %d", f0, f1, f2, f3, want, want+1, want+1, want+2)
	}
	// A link that stopped, or a period no display has: no grid.
	if _, _, ok := vsyncGrid(5*p, p, 9); ok {
		t.Fatal("a report five periods old must not be trusted")
	}
	if _, _, ok := vsyncGrid(0, time.Second, 9); ok {
		t.Fatal("a one-second period is not a display's")
	}
}

// With a refresh clock, frames are timed on the grid and the window
// presents at most one per refresh: a Step woken again inside the same
// refresh (a job, a timer) keeps its damage for the next one. Without the
// limit a second frame is queued behind the first and the next refresh
// gets none — an animation then moves by 2, 0, 1 steps per displayed frame.
func TestOneFramePerRefresh(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewHeadlessWindowForTest(200, 100)
	if err != nil {
		t.Skip(err)
	}
	defer w.Destroy()
	w.SetRoot(NewContainer(FlexLayout{}))
	const p = 16 * time.Millisecond
	seq := uint64(10)
	age := time.Millisecond
	w.SetVsyncForTest(func() (time.Duration, time.Duration, uint64, bool) { return age, p, seq, true })

	w.Invalidate()
	w.Step()
	painted := w.PaintSeq()
	if painted == 0 {
		t.Fatal("the first frame of a refresh must paint")
	}
	first := w.LastFrameTimeForTest()

	// Same refresh, 6 ms later: damage waits.
	age = 7 * time.Millisecond
	w.Invalidate()
	w.Step()
	if w.PaintSeq() != painted {
		t.Fatalf("a second frame was painted in the same refresh (paint seq %d -> %d)", painted, w.PaintSeq())
	}
	if !w.LastFrameTimeForTest().Equal(first) {
		t.Fatalf("frame time moved inside one refresh: %v -> %v", first, w.LastFrameTimeForTest())
	}
	if w.nextFrameWait(time.Now()) > frameInterval {
		t.Fatal("deferred damage must keep the loop awake for the next refresh")
	}

	// The next refresh: the deferred damage is painted.
	seq, age = 11, time.Millisecond
	time.Sleep(time.Millisecond) // real time moves on with the fake grid
	w.Step()
	if w.PaintSeq() == painted {
		t.Fatal("the deferred damage was not painted on the next refresh")
	}
	if !w.LastFrameTimeForTest().After(first) {
		t.Fatalf("the next refresh's frame is not later: %v -> %v", first, w.LastFrameTimeForTest())
	}

	// A resize shows at once, refresh or not.
	painted = w.PaintSeq()
	w.presentedViewport = Size{W: 1, H: 1} // as if the last frame had another size
	w.Invalidate()
	w.Step()
	if w.PaintSeq() == painted {
		t.Fatal("a frame at a new size must not wait for the next refresh")
	}

	// No refresh clock: every Step with damage paints, as before.
	w.SetVsyncForTest(nil)
	for i := 0; i < 2; i++ {
		painted = w.PaintSeq()
		w.Invalidate()
		w.Step()
		if w.PaintSeq() == painted {
			t.Fatal("without a refresh clock a Step with damage must paint")
		}
	}
}
