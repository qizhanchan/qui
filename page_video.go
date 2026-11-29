package qui

import (
	"sync"
	"sync/atomic"

	"github.com/qizhanchan/qui/internal/gfx"
)

// Video of a page in another process (q-browser RFC 0009).
//
// A page thread's video composites on the host through a retained draw that
// reads the decoder's frame in the same address space. A page in another
// process cannot hand over a function: as in Chromium, where a video's
// frames are submitted to viz by VideoFrameSubmitter as a surface of their
// own and the page's paint only embeds that surface, the page here
//
//   - punches the video's hole in its frame and names the surface (a
//     PageRetainedDraw with Video set, through VideoSurfaceCanvas), and
//   - hands every new frame to its window's VideoSubmitter, which the
//     transport installs: the frame crosses on its own (shared memory),
//     never waiting for — or causing — a commit of the page.
//
// The host keeps each surface's latest frame (PageHost.SetRemoteVideoFrame)
// and asks its window for a redraw-only frame; the surface's draw shows
// whatever frame is latest when it runs.

// VideoFrameData is one decoded 4:2:0 frame as planes, with the conversion
// DrawYUV420 takes. W×H is the luma size. The planes are only valid during
// the call they are passed to.
type VideoFrameData struct {
	W, H       int
	Planes     [3]YUVPlane
	M          [9]float32
	Off, Scale [3]float32
	Version    uint64
}

// VideoSubmitter takes the frames of a remote page's video surfaces
// (Chromium's VideoFrameSubmitter). SubmitVideoFrame copies the frame
// before it returns; any goroutine. EndVideo: the surface is gone.
type VideoSubmitter interface {
	SubmitVideoFrame(id uint64, f VideoFrameData)
	EndVideo(id uint64)
}

var videoSurfaceSeq atomic.Uint64

// NewVideoSurfaceID returns a process-unique video surface id.
func NewVideoSurfaceID() uint64 { return videoSurfaceSeq.Add(1) }

// SetVideoSubmitter installs where this window's video frames go (a page
// window whose host is in another process); nil removes it.
func (w *Window) SetVideoSubmitter(s VideoSubmitter) {
	if s == nil {
		w.videoSubmitter.Store(nil)
		return
	}
	w.videoSubmitter.Store(&s)
}

// VideoSubmitter is SetVideoSubmitter's, or nil. Any goroutine.
func (w *Window) VideoSubmitter() VideoSubmitter {
	if w == nil {
		return nil
	}
	if p := w.videoSubmitter.Load(); p != nil {
		return *p
	}
	return nil
}

// remoteVideo is a video surface's latest frame on the host side. The
// planes point into memory the transport owns until release runs.
type remoteVideo struct {
	mu      sync.Mutex
	f       VideoFrameData
	has     bool
	drawn   bool // debug: composited once
	release func()
}

// SetRemoteVideoFrame makes f the latest frame of video surface id of this
// (remote) page and asks the window showing it for a redraw-only frame.
// release (may be nil) runs once the frame is no longer shown. Any
// goroutine.
func (h *PageHost) SetRemoteVideoFrame(id uint64, f VideoFrameData, release func()) {
	if h == nil || h.closed.Load() {
		if release != nil {
			release()
		}
		return
	}
	h.videoMu.Lock()
	if h.videos == nil {
		h.videos = map[uint64]*remoteVideo{}
	}
	rv := h.videos[id]
	if rv == nil {
		rv = &remoteVideo{}
		h.videos[id] = rv
	}
	h.videoMu.Unlock()
	rv.mu.Lock()
	old := rv.release
	first := !rv.has
	rv.f, rv.has, rv.release = f, true, release
	rv.mu.Unlock()
	if debugRemotePage && first {
		logRemote("video surface %d: first frame %dx%d", id, f.W, f.H)
	}
	if old != nil {
		old()
	}
	if v := h.view.Load(); v != nil {
		if w := v.win.Load(); w != nil {
			w.RequestGPURedraw()
		}
	}
}

// EndRemoteVideo drops video surface id's frame. Any goroutine.
func (h *PageHost) EndRemoteVideo(id uint64) {
	h.videoMu.Lock()
	rv := h.videos[id]
	delete(h.videos, id)
	h.videoMu.Unlock()
	if rv == nil {
		return
	}
	rv.mu.Lock()
	rel := rv.release
	rv.has, rv.release = false, nil
	rv.mu.Unlock()
	if rel != nil {
		rel()
	}
}

// endRemoteVideos drops every surface's frame (the host closed).
func (h *PageHost) endRemoteVideos() {
	h.videoMu.Lock()
	ids := make([]uint64, 0, len(h.videos))
	for id := range h.videos {
		ids = append(ids, id)
	}
	h.videoMu.Unlock()
	for _, id := range ids {
		h.EndRemoteVideo(id)
	}
}

// remoteVideoKey keys a surface's textures on the host renderer.
type remoteVideoKey struct {
	h  *PageHost
	id uint64
}

// videoDraw is the host-side draw of video surface id: its latest frame's
// src part at dst (page device pixels; the PageView offsets them).
func (h *PageHost) videoDraw(id uint64, src, dst gfx.Rect) func(Compositor) {
	return func(c Compositor) {
		h.videoMu.Lock()
		rv := h.videos[id]
		h.videoMu.Unlock()
		if rv == nil {
			return
		}
		rv.mu.Lock()
		defer rv.mu.Unlock()
		if !rv.has {
			return
		}
		f := rv.f
		if debugRemotePage && !rv.drawn {
			rv.drawn = true
			logRemote("video surface %d: first composite", id)
		}
		c.DrawYUV420(remoteVideoKey{h, id}, f.Version, f.Planes, f.M, f.Off, f.Scale, src, dst)
	}
}

// RequestCompositorRedraw asks whoever composites this window's retained
// draws for a redraw-only frame: the host of a page thread's window (the
// draws run on the host's threads, so a new video frame shows without the
// page thread, which may be busy in script — as Chromium's compositor
// shows video frames without the main thread), or the window itself.
// Any goroutine.
func (w *Window) RequestCompositorRedraw() {
	if w == nil {
		return
	}
	if ew, ok := w.plat.(*embeddedWindow); ok && ew.host != nil {
		if v := ew.host.view.Load(); v != nil {
			if hw := v.win.Load(); hw != nil {
				hw.RequestGPURedraw()
				return
			}
		}
	}
	w.RequestGPURedraw()
}
