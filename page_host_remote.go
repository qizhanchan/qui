package qui

import (
	"image"

	"github.com/qizhanchan/qui/internal/gfx"
	"log"
	"os"
)

// Remote pages (q-browser RFC 0009): a PageHost whose page runs in another
// process. The page side is an ordinary PageHost on a PageThread there; a
// transport takes its compositor frames (TakeCompositorFrame), ships the
// changed tiles of the frame and of its scroll layers, and feeds input
// back through ApplyInput. The host side is NewRemotePageHost: a PageHost
// without a thread or Window, whose frames arrive through CommitRemoteFrame
// and whose input goes out through a PageLink. A PageView shows either the
// same way.

// PageInputKind says which input a PageInput carries.
type PageInputKind uint8

const (
	PageInputMouseMove PageInputKind = iota + 1
	PageInputMouseButton
	PageInputScroll
	PageInputGesture
	PageInputKey
	PageInputChar
	PageInputFocus
	PageInputPreedit
	PageInputCommitText
	PageInputFileDrop
)

// PageInput is one input event for a page, in page-logical coordinates:
// what the PageHost Send* methods deliver, as data a transport can carry.
type PageInput struct {
	Kind      PageInputKind
	X, Y      float64
	DX, DY    float64
	Mods      Modifiers
	Button    MouseButton
	Down      bool
	Repeat    bool
	Precise   bool
	Focused   bool
	Phase     GesturePhase
	Gesture   EventType
	DScale    float32
	DRotation float32
	Key       Key
	Scancode  int
	Rune      rune
	Text      string
	Cursor    int
	Paths     []string
}

// PageLink is where a remote PageHost sends what the page must hear. Its
// methods are called from the host's goroutines (usually the UI thread)
// and must not block.
type PageLink interface {
	SendInput(in PageInput)
	SetViewport(width, height int, scale float32)
	SetHidden(hidden bool)
	SetHostCompositing(on bool)
	// SetScrollLayerOffset forwards a UI-thread scroll of a remote page's
	// scroll layer (key as the frame's ScrollLayerFrame.Key carried it).
	SetScrollLayerOffset(key any, x, y float32, seq uint64)
	// Close: the host is done with the page.
	Close()
}

// NewRemotePageHost returns the host side of a page running elsewhere:
// show it with NewPageView, feed its frames with CommitRemoteFrame.
func NewRemotePageHost(link PageLink, width, height int, scale float32) *PageHost {
	h := &PageHost{link: link}
	h.pw = newEmbeddedWindow(h, width, height, scale)
	return h
}

// Remote reports whether h shows a page of another process.
func (h *PageHost) Remote() bool { return h != nil && h.link != nil }

// input delivers in: to the link when remote, else on the page thread.
func (h *PageHost) input(in PageInput) {
	if h == nil || h.closed.Load() {
		return
	}
	if h.link != nil {
		h.link.SendInput(in)
		return
	}
	h.sendInput(func(hd platformHandler) { h.applyInputOnThread(hd, in) })
}

// ApplyInput delivers an input event a transport received: the page side
// of a remote page. Any goroutine.
func (h *PageHost) ApplyInput(in PageInput) {
	if h == nil || h.link != nil {
		return
	}
	h.sendInput(func(hd platformHandler) { h.applyInputOnThread(hd, in) })
}

func (h *PageHost) applyInputOnThread(hd platformHandler, in PageInput) {
	switch in.Kind {
	case PageInputMouseMove:
		h.pw.cursorX, h.pw.cursorY, h.pw.mods = in.X, in.Y, in.Mods
		hd.onMouseMove(in.X, in.Y, in.Mods)
	case PageInputMouseButton:
		if h.pw.cursorX != in.X || h.pw.cursorY != in.Y {
			h.pw.cursorX, h.pw.cursorY = in.X, in.Y
			hd.onMouseMove(in.X, in.Y, in.Mods)
		}
		h.pw.mods = in.Mods
		hd.onMouseButton(in.Button, in.Down, in.Mods)
	case PageInputScroll:
		h.pw.cursorX, h.pw.cursorY, h.pw.mods = in.X, in.Y, in.Mods
		hd.onScroll(in.X, in.Y, in.DX, in.DY, in.Mods, in.Phase, in.Precise)
	case PageInputGesture:
		hd.onGesture(in.Gesture, in.Phase, in.DScale, in.DRotation, in.Mods)
	case PageInputKey:
		h.pw.mods = in.Mods
		hd.onKey(in.Key, in.Scancode, in.Down, in.Repeat, in.Mods)
	case PageInputChar:
		hd.onChar(in.Rune)
	case PageInputFocus:
		hd.onFocus(in.Focused)
	case PageInputPreedit:
		hd.onPreedit(in.Text, in.Cursor)
	case PageInputCommitText:
		hd.onCommitText(in.Text)
	case PageInputFileDrop:
		hd.onFileDrop(in.Paths, in.X, in.Y)
	}
}

// RemoteTile is one tile of a remote frame: its pixels (never written once
// committed) and what to call when the host stops drawing from them — the
// transport hands the buffer back to the page's process then.
type RemoteTile struct {
	Index int
	Pix   *image.RGBA // nil when Empty
	Empty bool
	Free  func()
}

// RemoteFrame is a commit of a remote page: the tiles that changed since
// the one before (all of them after a resize) and the rectangles whose
// pixels changed.
type RemoteFrame struct {
	Size         image.Point
	Tiles        []RemoteTile
	ChangedRects []image.Rectangle
	Meta         PageMeta
	// Layers are the page's scroll layers, as an in-process page commits
	// them — hole layers included (RFC 0007 C3): the host composites a hole
	// layer's tiles under the frame on every frame, so a remote page scrolls
	// on the same path as a page thread's. Tiles are TileSize square at
	// most; Keys are comparable values the transport maps back. Backdrops
	// and cover layers' backdrops carry filters the transport rebuilt from
	// data. OverlayKeys name draws of Draws.
	Layers []ScrollLayerFrame
	// Draws are the page's overlay draws as data (PageRetainedDraw.Scene;
	// the host makes Draw from it) — with DrawsSet the whole list, in place
	// of the one before; without it the draws stay as they are. Keys, and
	// the keys of the scenes' bitmaps, are comparable values of the
	// transport. Forget lists keys of either kind whose textures can go.
	Draws    []PageRetainedDraw
	DrawsSet bool
	Forget   []any
}

// CommitRemoteFrame installs a frame of a remote page and tells its view.
// It reports false (and frees the frame's tiles) when the frame does not
// fit: a tile index or size outside the frame — the page's process sent
// something no page side makes, and the transport should drop it. Any
// goroutine.
func (h *PageHost) CommitRemoteFrame(f RemoteFrame) bool {
	free := func() {
		for _, t := range f.Tiles {
			if t.Free != nil {
				t.Free()
			}
		}
	}
	if h == nil || h.link == nil || h.closed.Load() || f.Size.X <= 0 || f.Size.Y <= 0 || f.Size.X > 1<<15 || f.Size.Y > 1<<15 {
		free()
		return false
	}
	cols := (f.Size.X + pageTileSize - 1) / pageTileSize
	n := cols * ((f.Size.Y + pageTileSize - 1) / pageTileSize)
	for _, t := range f.Tiles {
		if t.Index < 0 || t.Index >= n {
			free()
			return false
		}
		want := pageTileRect(t.Index%cols, t.Index/cols, f.Size).Size()
		if !t.Empty && (t.Pix == nil || t.Pix.Bounds().Size() != want || t.Pix.Bounds().Min != (image.Point{})) {
			free()
			return false
		}
	}
	h.frameMu.Lock()
	if h.tiles == nil || h.frameSize != f.Size {
		releaseTiles(h.tiles)
		h.frameSize = f.Size
		h.frameCols = cols
		h.tiles = make([]*PageTile, n)
		h.pending.reset()
		h.pending.add(image.Rectangle{Max: f.Size})
	}
	for _, t := range f.Tiles {
		size := pageTileRect(t.Index%cols, t.Index/cols, f.Size).Size()
		nt := &PageTile{Ver: pageTileVer.Add(1), Empty: t.Empty, size: size, free: t.Free}
		if !t.Empty {
			nt.Pix = t.Pix
		}
		nt.refs.Store(1)
		if old := h.tiles[t.Index]; old != nil {
			old.release()
		}
		h.tiles[t.Index] = nt
	}
	for i, t := range h.tiles {
		if t == nil {
			// A frame that left a tile out after a resize: show nothing there.
			nt := &PageTile{Ver: pageTileVer.Add(1), Empty: true, size: pageTileRect(i%cols, i/cols, f.Size).Size()}
			nt.refs.Store(1)
			h.tiles[i] = nt
		}
	}
	bounds := image.Rectangle{Max: f.Size}
	h.layers = h.layers[:0:0]
	for _, l := range f.Layers {
		if l.TileSize <= 0 || l.TileSize > 1024 || !l.Viewport.In(bounds) || l.Viewport.Empty() {
			continue // not something a remote page may ask the host to draw
		}
		ok := true
		for _, t := range l.Tiles {
			if t.Pix == nil || t.Pix.Bounds().Dx() > l.TileSize || t.Pix.Bounds().Dy() > l.TileSize {
				ok = false
				break
			}
		}
		if ok {
			if len(l.OverlayKeys) > 16 {
				l.OverlayKeys = l.OverlayKeys[:16]
			}
			l.Backdrops = remoteBackdrops(l.Backdrops, l.Viewport)
			l.CoverLayers = remoteCoverLayers(l.CoverLayers, bounds)
			h.layers = append(h.layers, l)
		}
	}
	for _, r := range f.ChangedRects {
		if r = r.Intersect(bounds); !r.Empty() {
			h.pending.add(r)
		}
	}
	if f.DrawsSet {
		h.draws = h.remoteDraws(f.Draws, bounds)
		h.drawsSeq++
	}
	if len(f.Forget) > 0 && len(h.forgetPending) < 1<<16 {
		h.forgetPending = append(h.forgetPending, f.Forget...)
	}
	h.meta = f.Meta
	h.seq++
	if debugRemotePage {
		empty := 0
		for _, t := range f.Tiles {
			if t.Empty {
				empty++
			}
		}
		comp := 0
		for _, l := range h.layers {
			if l.Composited {
				comp++
			}
		}
		logRemote("frame %d size=%v tiles=%d (empty %d) rects=%d layers=%d (composited %d)", h.seq, f.Size, len(f.Tiles), empty, len(f.ChangedRects), len(h.layers), comp)
	}
	h.frameMu.Unlock()
	h.notifyFrame()
	return true
}

// remoteDraws keeps the overlay draws a remote page may ask the host to
// run: described as data, bounded, and showing nowhere but inside the
// page's frame — the host draws them over its own window.
func (h *PageHost) remoteDraws(ds []PageRetainedDraw, bounds image.Rectangle) []PageRetainedDraw {
	var out []PageRetainedDraw
	for _, d := range ds {
		if d.Video != 0 && d.Key != nil && len(out) < 64 {
			// A video surface: its frames come on their own route
			// (SetRemoteVideoFrame); the draw shows the latest one, only
			// inside the frame.
			if !finiteRects(d.Bounds, d.VideoSrc, d.VideoDst) {
				continue
			}
			fb := gfx.Rect{W: float32(bounds.Dx()), H: float32(bounds.Dy())}
			hole := d.Bounds.Intersect(fb)
			if hole.IsEmpty() || d.VideoSrc.W <= 0 || d.VideoSrc.H <= 0 || d.VideoSrc.W > 1<<14 || d.VideoSrc.H > 1<<14 {
				continue
			}
			dst := d.VideoDst.Intersect(hole)
			if dst.IsEmpty() {
				continue
			}
			// The part of src that dst kept, as the clipped dst kept of it.
			sx, sy := d.VideoSrc.W/d.VideoDst.W, d.VideoSrc.H/d.VideoDst.H
			src := gfx.Rect{X: d.VideoSrc.X + (dst.X-d.VideoDst.X)*sx, Y: d.VideoSrc.Y + (dst.Y-d.VideoDst.Y)*sy, W: dst.W * sx, H: dst.H * sy}
			if debugRemotePage {
				logRemote("video surface %d in frame: hole=%v dst=%v", d.Video, hole, dst)
			}
			out = append(out, PageRetainedDraw{Key: d.Key, Bounds: hole, Under: true, Video: d.Video, VideoSrc: src, VideoDst: dst,
				Draw: h.videoDraw(d.Video, src, dst)})
			continue
		}
		sc := d.Scene
		if d.Key == nil || len(out) >= 64 || !sc.valid() {
			continue
		}
		area := image.Rectangle{}
		for i := range sc.Layers {
			sc.Layers[i].Clip = sc.Layers[i].Clip.Intersect(bounds)
			area = area.Union(sc.Layers[i].Clip)
		}
		if area.Empty() {
			continue
		}
		out = append(out, PageRetainedDraw{Key: d.Key, Bounds: pixelRect(area), Draw: sc.Draw, Scene: sc})
	}
	return out
}

// remoteBackdrops keeps the backdrop filters a remote page may ask the
// host to run: a filter over a non-empty rectangle inside within.
func remoteBackdrops(bds []ScrollCoverBackdrop, within image.Rectangle) []ScrollCoverBackdrop {
	var out []ScrollCoverBackdrop
	for _, bd := range bds {
		if bd.Filter == nil || bd.Rect.Empty() || !bd.Rect.In(within) || len(out) >= 16 {
			continue
		}
		// The transport bounds the filters it rebuilds; a plain blur is
		// checked here too, since its cost grows with its radius.
		if bf, ok := bd.Filter.(BlurImageFilter); ok && !(bf.Radius > 0 && bf.Radius <= 512) {
			continue
		}
		out = append(out, bd)
	}
	return out
}

// remoteCoverLayers keeps the cover layers a remote page may ask the host
// to composite: an image of exactly its rectangle's size inside bounds.
func remoteCoverLayers(cls []ScrollCoverLayer, bounds image.Rectangle) []ScrollCoverLayer {
	var out []ScrollCoverLayer
	for _, cl := range cls {
		if cl.Image == nil || cl.Rect.Empty() || !cl.Rect.In(bounds) || cl.Image.Bounds() != (image.Rectangle{Max: cl.Rect.Size()}) {
			continue
		}
		cl.Backdrops = remoteBackdrops(cl.Backdrops, cl.Rect)
		out = append(out, cl)
	}
	return out
}

// SetRemoteCursor records the pointer shape a remote page asked for.
func (h *PageHost) SetRemoteCursor(shape CursorShape) {
	if h == nil || h.pw == nil || CursorShape(h.pw.cursorShape.Swap(int32(shape))) == shape {
		return
	}
	h.noteCursor(shape)
}

// SetRemoteCrashed marks a remote page dead (its process exited) and runs
// the OnCrash callback. The last frame stays on screen.
func (h *PageHost) SetRemoteCrashed() {
	if h == nil || h.link == nil || !h.crashed.CompareAndSwap(false, true) {
		return
	}
	h.listenerMu.Lock()
	fn := h.onCrash
	h.listenerMu.Unlock()
	if fn != nil {
		fn()
	}
}

// SetPageMark records the zoom-preview token a remote host's
// PreviewZoomRemote handed over, once the page applied the zoom: the next
// commit carries it in PageMeta.Mark. Page thread.
func (w *Window) SetPageMark(tok uint64) {
	w.pageMark = tok
	w.Invalidate()
}

// PreviewZoomRemote is PreviewZoom for a remote page: send gets the token
// to hand the page, which applies the zoom and calls Window.SetPageMark.
func (v *PageView) PreviewZoomRemote(ratio float32, send func(tok uint64)) {
	if v.host == nil || ratio <= 0 {
		return
	}
	v.markSeq++
	tok := v.markSeq
	if ratio != 1 {
		v.previews = append(v.previews, zoomPreview{tok: tok, ratio: ratio})
		v.Invalidate()
	}
	send(tok)
}

var debugRemotePage = os.Getenv("QUI_DEBUG_REMOTE_PAGE") != ""

func logRemote(format string, args ...any) {
	if debugRemotePage {
		log.Printf("qui/remote-page: "+format, args...)
	}
}

// finiteRects reports whether every coordinate is a finite number (a
// remote page's rectangles are untrusted).
func finiteRects(rs ...gfx.Rect) bool {
	for _, r := range rs {
		for _, v := range [4]float32{r.X, r.Y, r.W, r.H} {
			if v != v || v > 1<<20 || v < -(1<<20) {
				return false
			}
		}
	}
	return true
}
