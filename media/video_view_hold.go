package media

import "time"

// Playback waits for video, as in Chromium.
//
// Chromium's RendererImpl lets media time tick only while every renderer
// has enough data (RendererImpl::WaitingForEnoughData, media/renderers/
// renderer_impl.cc): play starts the clock once the video renderer has
// prerolled, a seek prerolls again, and when the video renderer runs out
// of frames while audio still has data the underflow is deferred by
// video_underflow_threshold_ (3 s, renderer_impl.h) and then pauses time
// until video has frames again. A page then sees currentTime stand still
// and shows its buffering state; sound never runs on ahead of a picture
// that is not there.
//
// Here the clock is the audio renderer's when there is audio (audioClock),
// so starting it is starting the sound. "Enough" is one decoded frame
// parked by the pump (or the pump at end of stream): the decoder runs
// ahead on its own goroutine.

// videoUnderflowThreshold is Chromium's default video_underflow_threshold_.
const videoUnderflowThreshold = 3 * time.Second

// videoReady: the pump has a frame for the clock to start on, or the
// stream is over. Takes pumpMu; call without mu.
func (v *VideoView) videoReady() bool {
	v.pumpMu.Lock()
	have := v.pumpFrame != nil
	v.pumpMu.Unlock()
	return have || v.pumpEOF.Load()
}

// startClockLocked starts the clock of a playing view now (ready) or
// holds it until the pump has a frame (updateHold). mu held.
func (v *VideoView) startClockLocked(ready bool) {
	v.holdFrom = v.clock.HostTime()
	vvDebugf("view %p: start clock at %v ready=%v eof=%v", v, v.holdFrom, ready, v.pumpEOF.Load())
	if ready {
		v.holding = false
		v.clock.Play()
		return
	}
	// Not ready with a seek to follow (Play after an idle suspend, a
	// frame step, a replay; SeekTo): the pump's end of stream, if it was
	// parked there, is about the old position.
	v.pumpEOF.Store(false)
	if !v.holding {
		v.holding = true
		v.clock.Pause()
		vvDebugf("hold clock at %v: waiting for video", v.holdFrom)
	}
}

// updateHold releases a held clock once video has a frame, and holds a
// running one whose video has made no progress for
// videoUnderflowThreshold of media time. Any goroutine; takes pumpMu,
// then mu.
func (v *VideoView) updateHold() {
	ready := v.videoReady()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.state != StatePlaying || v.src == nil || v.resumeSeek {
		return
	}
	if v.holding {
		if ready {
			v.holding = false
			v.clock.Play()
			vvDebugf("release clock at %v", v.clock.HostTime())
		}
		return
	}
	if ready {
		return
	}
	if now := v.clock.HostTime(); now-v.holdFrom > videoUnderflowThreshold {
		v.holding = true
		v.clock.Pause()
		vvDebugf("video underflow: hold clock at %v (last frame %v)", now, v.holdFrom)
	}
}
