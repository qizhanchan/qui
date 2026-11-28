package qui

import (
	"image"
	"log"
	"os"
)

// Remote pages (q-browser RFC 0009): a PageHost whose page runs in another
// process. The page side is an ordinary PageHost on a PageThread there
// (PageHostConfig.NoScrollLayers: its scrollers paint into the frame, no
// layer crosses the process boundary); a transport takes its compositor
// frames (TakeCompositorFrame), ships the changed tiles, and feeds input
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
	// Layers are the page's scroll layers (no holes: the frame holds their
	// content; tiles TileSize square at most, Keys comparable values the
	// transport maps back).
	Layers []ScrollLayerFrame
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
		if l.Hole || l.TileSize <= 0 || l.TileSize > 1024 || !l.Viewport.In(bounds) {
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
			l.Backdrops, l.CoverLayers, l.OverlayKeys = nil, nil, nil
			h.layers = append(h.layers, l)
		}
	}
	for _, r := range f.ChangedRects {
		if r = r.Intersect(bounds); !r.Empty() {
			h.pending.add(r)
		}
	}
	h.meta = f.Meta
	h.seq++
	h.frameMu.Unlock()
	h.notifyFrame()
	return true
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
