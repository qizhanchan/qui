package media

import (
	"context"
	"time"
)

// presentLoop presents a remote view's frames off the UI thread.
//
// In Chromium a video's frames never wait for the page's main thread: the
// VideoRendererImpl runs on the media thread and the VideoFrameSubmitter
// hands frames to viz from the compositor thread, so a page busy in script
// for seconds keeps a moving picture (third_party/blink/renderer/platform/
// graphics/video_frame_submitter.h). Here Tick runs on the page's UI
// thread; a remote view (video_view_remote.go) also promotes due frames
// and submits them from this goroutine, which runs for the pump's
// lifetime. promoteDue serialises both, so a frame is promoted once.
//
// An in-process view whose retained draw is up (drawWin) is presented here
// too: the draw reads the current frame when its compositor runs, and
// RequestCompositorRedraw reaches a page thread's host directly. For any
// playing view it also releases or holds the clock (video_view_hold.go)
// and nudges a pump waiting behind a frame that came due while nobody
// showed it, so the pump can expire it (pumpLoop).
func (v *VideoView) presentLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		wait := 50 * time.Millisecond
		v.updateHold()
		v.mu.Lock()
		remote, sub, clock := v.remote, v.remoteSub, v.clock
		playing := v.state == StatePlaying && !v.resumeSeek
		v.mu.Unlock()
		if playing {
			now := clock.HostTime()
			if remote && sub != nil && v.promoteDue(now, false) {
				v.submitRemote(sub)
				now = clock.HostTime()
			} else if w := v.drawWin.Load(); !remote && w != nil && v.promoteDue(now, false) {
				// An in-process retained draw reads the current frame when
				// its compositor runs: ask that compositor (a page
				// thread's host) for a frame.
				w.RequestCompositorRedraw()
				now = clock.HostTime()
			}
			v.pumpMu.Lock()
			if pf := v.pumpFrame; pf != nil {
				if pf.PTS() <= now {
					// Due but not shown (the UI thread is busy): let the
					// pump re-check whether its next frame expires it.
					v.pumpReady.Broadcast()
				} else if remote || v.drawWin.Load() != nil {
					rate := clock.Rate()
					if rate <= 0 {
						rate = 1
					}
					wait = max(time.Duration(float32(pf.PTS()-now)/rate), time.Millisecond)
				}
			}
			v.pumpMu.Unlock()
		}
		t.Reset(min(wait, 100*time.Millisecond))
		select {
		case <-ctx.Done():
			return
		case <-v.presentWake: // Reset discards a pending fire (Go 1.23 timers)
		case <-t.C:
		}
	}
}
