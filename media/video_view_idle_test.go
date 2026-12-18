package media

import (
	"testing"
	"time"
)

// TestVideoViewIdleSuspend: a paused view releases its decoders after the
// idle delay and keeps its picture; Play, a seek and a frame step decode
// again (Chromium's idle suspend, video_view_idle.go).
func TestVideoViewIdleSuspend(t *testing.T) {
	old := idleSuspendAfter
	idleSuspendAfter = 30 * time.Millisecond
	defer func() { idleSuspendAfter = old }()

	for _, c := range e2eClips {
		t.Run(c.codec, func(t *testing.T) {
			src, err := golangBackend{}.OpenSource(c.file)
			if err != nil {
				t.Fatal(err)
			}
			gs := src.(*golangSource)
			v := NewVideoView()
			defer v.Destroy()
			if err := v.OpenSource(src); err != nil {
				t.Fatal(err)
			}
			first := tickUntil(t, v, func(pts time.Duration) bool { return true })
			suspended := func() bool {
				v.mu.Lock()
				n := v.suspendCount
				v.mu.Unlock()
				gs.mu.Lock()
				defer gs.mu.Unlock()
				return n > 0 && gs.ahead == nil && gs.play.dec == nil
			}
			waitFor(t, "idle suspend", suspended)
			if f := v.CurrentFrame(); f == nil || f.PTS() != first {
				t.Fatalf("suspend dropped the picture (want PTS %v)", first)
			} else {
				f.Release()
			}

			// A seek while suspended shows the frame at the target.
			if err := v.SeekTo(500 * time.Millisecond); err != nil {
				t.Fatal(err)
			}
			// (The frame at the target itself may be dropped by
			// seekAndInvalidate's second pass; the next one shows.)
			got := tickUntil(t, v, func(pts time.Duration) bool {
				return pts+time.Second/24 > 500*time.Millisecond && pts <= 500*time.Millisecond+time.Second/12
			})
			waitFor(t, "suspend after seek", func() bool {
				v.mu.Lock()
				defer v.mu.Unlock()
				return v.suspendCount >= 2
			})

			// A frame step decodes through the restarted scrub decoder.
			if err := v.StepForward(); err != nil {
				t.Fatalf("step after suspend: %v", err)
			}
			if f := v.CurrentFrame(); f == nil || f.PTS() <= got {
				t.Fatalf("step after suspend did not advance past %v", got)
			} else {
				got = f.PTS()
				f.Release()
			}

			// Play resumes from the displayed position.
			if err := v.Play(); err != nil {
				t.Fatal(err)
			}
			tickUntil(t, v, func(pts time.Duration) bool { return pts > got })
		})
	}
}

// tickUntil ticks v until its current frame satisfies ok, returning its PTS.
func tickUntil(t *testing.T, v *VideoView, ok func(time.Duration) bool) time.Duration {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v.Tick(time.Now())
		if f := v.CurrentFrame(); f != nil {
			pts := f.PTS()
			f.Release()
			if ok(pts) {
				return pts
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no matching frame")
	return 0
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
