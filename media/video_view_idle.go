package media

import (
	"os"
	"time"

	"github.com/qizhanchan/qui"
)

// Idle suspend, after Chromium's WebMediaPlayerImpl: a player that has
// been paused (or ended) for idleSuspendAfter becomes stale and releases
// its decoders — the decode-ahead frames, the reference pictures and the
// frame pool, ~100–150 MB for a 4K AV1 or a 2.5K HEVC stream — keeping
// only the picture on screen. Play or a seek decodes again from the
// current position. As in Chromium (RendererWebMediaPlayerDelegate
// idle_timeout_ 15 s; WebMediaPlayerImpl::UpdatePlayState idle_suspended =
// stale && paused && !seeking && !needs_first_frame; OnIdleTimeout keeps a
// player that is the dominant visible content), a view that has not shown
// a frame yet, or fills ≥ 85% of its window
// (kMostlyFillViewportIntersectionThreshold), stays loaded.
//
// QUI_MEDIA_IDLE_SUSPEND=<duration> changes the delay; 0 turns it off.
var idleSuspendAfter = func() time.Duration {
	if s := os.Getenv("QUI_MEDIA_IDLE_SUSPEND"); s != "" {
		if s == "0" {
			return 0
		}
		if d, err := time.ParseDuration(s); err == nil {
			return d
		}
	}
	return 15 * time.Second
}()

const dominantVisibleFraction = 0.85

// syncIdleLocked (re)arms the idle timer when the view is not playing and
// stops it when it is. Every state change calls it, so the timer always
// measures time since the last one. Caller holds v.mu.
func (v *VideoView) syncIdleLocked() {
	v.idleGen++
	if v.idleTimer != nil {
		v.idleTimer.Stop()
		v.idleTimer = nil
	}
	if idleSuspendAfter <= 0 || v.destroyed || v.src == nil || v.state == StatePlaying {
		return
	}
	gen := v.idleGen
	v.idleTimer = time.AfterFunc(idleSuspendAfter, func() { v.idleTimeout(gen) })
}

// idleTimeout runs on the timer's goroutine; the visibility check needs
// the UI thread.
func (v *VideoView) idleTimeout(gen uint64) {
	w := v.Window()
	if w == nil {
		v.idleSuspend(gen)
		return
	}
	w.PostJob(func() {
		if dominantVisible(v, w) {
			// Likely to be resumed: stay loaded, look again later.
			v.mu.Lock()
			if v.idleGen == gen {
				v.syncIdleLocked()
			}
			v.mu.Unlock()
			return
		}
		v.idleSuspend(gen)
	})
}

// dominantVisible reports whether v covers most of its window's viewport.
func dominantVisible(v *VideoView, w *qui.Window) bool {
	ws := w.Size()
	vp := qui.Rect{W: ws.W, H: ws.H}
	if vp.W <= 0 || vp.H <= 0 {
		return false
	}
	r := qui.PaintBoundsInWindow(v).Intersect(vp)
	return r.W > 0 && r.H > 0 && r.W*r.H >= dominantVisibleFraction*vp.W*vp.H
}

// idleSuspend releases the source's decoders if nothing changed since the
// timer was armed (gen).
func (v *VideoView) idleSuspend(gen uint64) {
	v.mu.Lock()
	sp, ok := v.src.(suspender)
	if !ok || v.idleGen != gen || v.destroyed || v.state == StatePlaying {
		v.mu.Unlock()
		return
	}
	if v.currentFrame == nil {
		// needs_first_frame: wait for the picture, then go stale again.
		v.syncIdleLocked()
		v.mu.Unlock()
		return
	}
	v.idleTimer = nil
	if v.state != StateEnded && !v.resumeSeek {
		// Play must start a decoder at the displayed position (the
		// precise seek shows the current picture again, then continues).
		v.resumeSeek, v.resumePTS = true, v.clock.HostTime()
	}
	v.suspendCount++
	v.mu.Unlock()
	vvDebugf("idle suspend")
	sp.Suspend()
	// A frame the pump took from the ring before it stopped.
	v.invalidatePump()
}
