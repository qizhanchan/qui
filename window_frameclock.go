package qui

import (
	"os"
	"time"
)

// The animators' frame clock.
//
// Animators used to sample time.Now() when their Step ran. A Step starts
// wherever the loop happened to wake within a display refresh, while its
// frame is shown on the next refresh boundary: sampling a few milliseconds
// early on one frame and late on the next moves a steady animation by
// uneven amounts per displayed frame — visible judder on a slow marquee,
// even when no frame is dropped. A browser hands its animations the
// BeginFrame time instead, which advances on the vsync grid.
//
// frameTime does the same without a vsync timestamp from every backend:
// while frames keep coming, the clock advances by a whole number of
// refresh periods — the one closest to the real time that passed — so
// consecutive frames are exactly one period apart and a dropped frame
// shows as exactly two. The period is learned from the gaps between
// consecutive frames (60 Hz, a 120 Hz ProMotion panel). A pause longer
// than a few periods, or drift beyond half a period, re-anchors the clock
// on real time, so it never runs away from it.

//
// Where the platform reports the display's refreshes (a display link:
// contract.VsyncSource), nothing is estimated: the frame time is the time
// of the latest refresh, and the period is the display's. This is the
// BeginFrame time of a browser's compositor. It also numbers the refresh,
// which is what lets the window present at most one frame per refresh
// (presentedThisRefresh): a Step woken between two refreshes by a job —
// a page's committed frame, a timer — would otherwise present a second
// frame in the same refresh and leave the next one without any, and the
// eye sees the animation step unevenly.

// frameClockOff disables the clock (QUI_FRAME_CLOCK=0): animators see
// real time.
var frameClockOff = os.Getenv("QUI_FRAME_CLOCK") == "0"

// vsyncClockOff keeps the frame clock off the display's refresh clock
// (QUI_VSYNC_CLOCK=0): frames are timed on the learned clock and are not
// limited to one per refresh — to bisect.
var vsyncClockOff = os.Getenv("QUI_VSYNC_CLOCK") == "0"

type frameClock struct {
	last   time.Time     // the frame time handed out last
	period time.Duration // estimated refresh period
}

const (
	defaultRefreshPeriod = time.Second / 60
	minRefreshPeriod     = time.Second / 240
	maxRefreshPeriod     = time.Second / 24
)

// frameTime is the time this Step's animators see (see above).
func (w *Window) frameTime(now time.Time) time.Time {
	c := &w.frameClock
	if frameClockOff {
		return now
	}
	before := c.period
	t, frame := w.vsyncFrameTime(now)
	if frame == 0 {
		t = c.advance(now)
	}
	w.vsyncFrame = frame
	if c.period != before {
		w.refreshPeriod.Store(int64(c.period))
	}
	return t
}

// vsyncFrameTime is the frame time on the display's refresh grid — the
// time of its latest refresh — and that refresh's number; 0 when the
// platform has no refresh clock or it stopped (an occluded window, a
// sleeping display), which leaves the frame to the learned clock.
func (w *Window) vsyncFrameTime(now time.Time) (time.Time, uint64) {
	if vsyncClockOff || w.plat == nil {
		return time.Time{}, 0
	}
	var age, period time.Duration
	var seq uint64
	ok := false
	if w.vsyncForTest != nil {
		age, period, seq, ok = w.vsyncForTest()
	} else if s, isContract := w.plat.surface().(contractSurface); isContract {
		age, period, seq, ok = s.vsyncInfo()
	}
	if !ok {
		return time.Time{}, 0
	}
	back, frame, ok := vsyncGrid(age, period, seq)
	if !ok {
		return time.Time{}, 0
	}
	t := now.Add(-back)
	c := &w.frameClock
	if t.Before(c.last) {
		t = c.last // never backwards (the learned clock ran ahead)
	}
	c.last, c.period = t, period
	return t, frame
}

// vsyncGrid places now on a display's refresh grid, given one point of it
// (contract.VsyncSource): back is how long ago the latest refresh at or
// before now was, frame that refresh's number (never 0). The reported
// refresh is usually a period or two ahead of now — a display link reports
// the refresh its frame will show at — or behind it when the link's thread
// is late with a callback. ok is false for a period no display has or a
// report too far from now to trust (the link stopped: an occluded window,
// a sleeping display).
func vsyncGrid(age, period time.Duration, seq uint64) (back time.Duration, frame uint64, ok bool) {
	if period < minRefreshPeriod || period > maxRefreshPeriod || age > 4*period || age < -8*period {
		return 0, 0, false
	}
	k := age / period
	if age < 0 && age%period != 0 {
		k-- // floor
	}
	return age - k*period, uint64(int64(seq) + int64(k) + 16), true
}

// presentedThisRefresh reports whether a frame was already presented for
// the display refresh this Step is timed on: another would only queue
// behind it (or replace it) and show the animation at two positions sampled
// for the same refresh. The Step leaves its damage, or its GPU redraw, for
// the next refresh, which wakes the loop. Always false without a refresh
// clock, and for a frame at a new size (a resize shows at once).
func (w *Window) presentedThisRefresh(viewport Size) bool {
	return w.vsyncFrame != 0 && w.vsyncFrame == w.presentedVsync && viewport == w.presentedViewport
}

// notePresentedFrame records the refresh the frame just presented was
// made for.
func (w *Window) notePresentedFrame() {
	w.presentedVsync, w.presentedViewport = w.vsyncFrame, w.lastSize
	w.notePresented(time.Now())
}

// advance moves the clock to the frame at now (see above).
func (c *frameClock) advance(now time.Time) time.Time {
	if c.period == 0 {
		c.period = defaultRefreshPeriod
	}
	gap := now.Sub(c.last)
	if c.last.IsZero() || gap > 4*c.period || gap < -c.period/2 {
		c.last = now // first frame of a run: anchor on real time
		return now
	}
	if gap < c.period/2 {
		// An extra Step inside the same refresh (a job woke the loop):
		// the frame being built is the one already timed.
		return c.last
	}
	// Learn the period from consecutive single-frame gaps.
	if gap >= minRefreshPeriod && gap <= maxRefreshPeriod && gap < c.period*3/2 {
		c.period += (gap - c.period) / 64
	}
	k := (gap + c.period/2) / c.period
	if k < 1 {
		k = 1
	}
	t := c.last.Add(k * c.period)
	if d := t.Sub(now); d > c.period/2 || d < -c.period/2 {
		t = now // drifted: re-anchor
	}
	c.last = t
	return t
}
