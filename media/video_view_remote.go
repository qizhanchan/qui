package media

import (
	"unsafe"

	"github.com/qizhanchan/qui"
)

// A VideoView in a page whose host is in another process (qui
// page_video.go): Draw punches the hole and names the view's video
// surface; every new frame goes to the window's VideoSubmitter on its own,
// as Chromium's VideoFrameSubmitter submits frames apart from the page's
// paints. Nothing repaints or commits the page per frame.

// drawRemote is Draw on a VideoSurfaceCanvas. UI thread.
func (v *VideoView) drawRemote(canvas qui.Canvas, vc qui.VideoSurfaceCanvas, sub qui.VideoSubmitter) {
	v.mu.Lock()
	frame := v.currentFrame
	fit := v.fitMode
	track := v.track
	if v.surfaceID == 0 {
		v.surfaceID = qui.NewVideoSurfaceID()
	}
	id := v.surfaceID
	v.mu.Unlock()

	bounds := v.Bounds()
	bg := v.Style().Background
	if bg == (qui.Color{}) && !v.transparent {
		bg = qui.Color{A: 1}
	}
	canvas.FillRect(bounds, bg)
	if frame == nil || track == nil {
		return
	}
	src, dst, ok := cropToVisible(fitDstRect(fit, bounds, float32(track.Width), float32(track.Height)), bounds, float32(track.Width), float32(track.Height))
	if !ok {
		return
	}
	canvas.ClearRect(bounds)
	m := canvas.CurrentMatrix()
	vc.QueueVideoSurface(v, m.TransformRect(bounds), src, m.TransformRect(dst), id)
	if vvSample("remote_draw", 30) {
		vvDebugf("remote Draw surface=%d frame=%v", id, frame.PTS())
	}
	v.retained = true // new frames: submitRemote, not a repaint
	v.mu.Lock()
	v.remote, v.remoteSub = true, sub
	v.mu.Unlock()
	v.submitRemote(sub)
}

// submitRemote hands the current frame to sub. Any goroutine.
func (v *VideoView) submitRemote(sub qui.VideoSubmitter) {
	if sub == nil {
		return
	}
	v.mu.Lock()
	frame := v.currentFrame
	id := v.surfaceID
	if frame != nil {
		frame.Retain()
	}
	v.mu.Unlock()
	if frame == nil || id == 0 {
		return
	}
	defer frame.Release()
	var c yuvCapture
	r := qui.Rect{W: float32(frame.Width()), H: float32(frame.Height())}
	if !frame.Composite(&c, v, r, r) || !c.ok {
		return
	}
	// Once per frame, as Chromium's VideoFrameSubmitter submits a
	// compositor frame only for a new video frame: Draw, the tick and the
	// present loop all call here, and a 25 fps video went across 80 times
	// a second — each message a wake-up of the browser's IPC thread.
	v.mu.Lock()
	dup := c.f.Version != 0 && v.submitted == c.f.Version && v.surfaceID == id
	if !dup {
		v.submitted = c.f.Version
	}
	v.mu.Unlock()
	if dup {
		return
	}
	sub.SubmitVideoFrame(id, c.f)
	if vvSample("remote_submit", 30) {
		vvDebugf("remote submit surface=%d pts=%v", id, frame.PTS())
	}
}

// isRemote: Draw named a video surface. Any goroutine.
func (v *VideoView) isRemote() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.remote
}

// endRemote tells the submitter the surface is gone.
func (v *VideoView) endRemote() {
	v.mu.Lock()
	id := v.surfaceID
	v.surfaceID = 0
	v.remoteSub = nil
	v.submitted = 0
	v.mu.Unlock()
	if id == 0 {
		return
	}
	if w := v.Window(); w != nil {
		if sub := w.VideoSubmitter(); sub != nil {
			sub.EndVideo(id)
		}
	}
}

// yuvCapture is a Compositor that keeps what a frame's Composite passes
// to DrawYUV420: the planes and conversion, without drawing anything.
type yuvCapture struct {
	f  qui.VideoFrameData
	ok bool
}

func (c *yuvCapture) DrawPixelBuffer(unsafe.Pointer, qui.Rect, qui.Rect) bool { return false }
func (c *yuvCapture) DrawPixels(any, uint64, unsafe.Pointer, int, int, int, bool, qui.Rect, qui.Rect) bool {
	return false
}
func (c *yuvCapture) DrawYUV420(_ any, version uint64, planes [3]qui.YUVPlane, m [9]float32, off, scale [3]float32, _, _ qui.Rect) bool {
	c.f = qui.VideoFrameData{W: planes[0].W, H: planes[0].H, Planes: planes, M: m, Off: off, Scale: scale, Version: version}
	c.ok = planes[0].Pix != nil && planes[1].Pix != nil && planes[2].Pix != nil
	return c.ok
}
func (c *yuvCapture) FramebufferSize() qui.Size { return qui.Size{W: 1 << 14, H: 1 << 14} }
