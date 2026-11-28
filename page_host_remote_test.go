package qui

import (
	"image"
	"runtime"
	"sync"
	"testing"
)

// loopLink relays a remote host's input to a local page host, as a
// transport between processes would.
type loopLink struct {
	page     *PageHost
	mu       sync.Mutex
	viewport [3]float32
	hidden   bool
	closed   bool
}

func (l *loopLink) SendInput(in PageInput) { l.page.ApplyInput(in) }
func (l *loopLink) SetViewport(w, h int, s float32) {
	l.mu.Lock()
	l.viewport = [3]float32{float32(w), float32(h), s}
	l.mu.Unlock()
	l.page.SetViewport(w, h, s)
}
func (l *loopLink) SetHidden(h bool)           { l.hidden = h; l.page.SetHidden(h) }
func (l *loopLink) SetHostCompositing(on bool) {}
func (l *loopLink) Close()                     { l.closed = true }
func (l *loopLink) SetScrollLayerOffset(key any, x, y float32, seq uint64) {
	l.page.SetScrollLayerOffset(key, x, y, seq)
}

// relay copies the page's new frame into the remote host: changed tiles
// only, each in a buffer of its own, freed through the callback.
func relay(t *testing.T, page, remote *PageHost, lastVer map[int]uint64, frees *int) bool {
	t.Helper()
	f, ok := page.TakeCompositorFrame()
	if !ok {
		return false
	}
	defer f.Release()
	rf := RemoteFrame{Size: f.Size, ChangedRects: f.ChangedRects, Meta: f.Meta}
	for i, tile := range f.Tiles {
		if tile == nil || lastVer[i] == tile.Ver {
			continue
		}
		lastVer[i] = tile.Ver
		rt := RemoteTile{Index: i, Empty: tile.Empty, Free: func() { *frees++ }}
		if !tile.Empty {
			cp := image.NewRGBA(image.Rectangle{Max: tile.Pix.Bounds().Size()})
			copy(cp.Pix, tile.Pix.Pix)
			rt.Pix = cp
		}
		rf.Tiles = append(rf.Tiles, rt)
	}
	if !remote.CommitRemoteFrame(rf) {
		t.Fatal("CommitRemoteFrame refused a page's own frame")
	}
	return true
}

func TestRemotePageHostRelaysFramesAndInput(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("remote-test")
	defer th.Close()
	box := newPageTestBox()
	page := th.NewPageHost(PageHostConfig{Width: 300, Height: 300, Scale: 1, NoScrollLayers: true, Setup: func(w *Window) {
		w.SetRoot(box)
	}})
	link := &loopLink{page: page}
	remote := NewRemotePageHost(link, 300, 300, 1)
	if !remote.Remote() || page.Remote() {
		t.Fatal("Remote() wrong")
	}
	frames := 0
	remote.OnFrame(func() { frames++ })
	lastVer := map[int]uint64{}
	frees := 0

	th.RunUntilIdle(20)
	if !relay(t, page, remote, lastVer, &frees) {
		t.Fatal("no first frame")
	}
	if frames != 1 {
		t.Fatalf("OnFrame ran %d times, want 1", frames)
	}
	img := remote.Snapshot()
	pixelAt(t, img.RGBAAt(280, 280), 255, 0, "remote first frame")
	u, ok := remote.TakeCompositorFrame()
	if !ok || u.Changed != u.Bounds() {
		t.Fatalf("remote TakeCompositorFrame: ok=%v changed=%v", ok, u.Changed)
	}

	// Input crosses through the link.
	remote.SendMouseButton(MouseButtonLeft, true, 10, 10, 0)
	remote.SendMouseButton(MouseButtonLeft, false, 10, 10, 0)
	th.RunUntilIdle(20)
	if box.clicks.Load() != 1 {
		t.Fatalf("clicks = %d, want 1", box.clicks.Load())
	}
	relay(t, page, remote, lastVer, &frees)
	pixelAt(t, remote.Snapshot().RGBAAt(280, 280), 0, 255, "remote after click")
	// The replaced tiles stay drawn by the frame the view took before.
	if frees != 0 {
		t.Fatalf("tiles freed while a taken frame holds them: %d", frees)
	}
	u.Release()
	if frees == 0 {
		t.Fatal("releasing the old frame freed no replaced tile")
	}

	// Viewport and visibility go to the page.
	remote.SetViewport(100, 50, 2)
	if link.viewport != [3]float32{100, 50, 2} {
		t.Fatalf("viewport = %v", link.viewport)
	}
	th.RunUntilIdle(20)
	relay(t, page, remote, map[int]uint64{}, &frees)
	if got := remote.Snapshot().Bounds().Size(); got != image.Pt(200, 100) {
		t.Fatalf("remote frame after resize = %v", got)
	}

	// A frame no page makes is refused.
	if remote.CommitRemoteFrame(RemoteFrame{Size: image.Pt(200, 100), Tiles: []RemoteTile{{Index: 99}}}) {
		t.Fatal("out-of-range tile accepted")
	}
	bad := image.NewRGBA(image.Rect(0, 0, 3, 3))
	if remote.CommitRemoteFrame(RemoteFrame{Size: image.Pt(200, 100), Tiles: []RemoteTile{{Index: 0, Pix: bad}}}) {
		t.Fatal("wrongly sized tile accepted")
	}

	crashed := false
	remote.OnCrash(func() { crashed = true })
	remote.SetRemoteCrashed()
	if !crashed || !remote.Crashed() {
		t.Fatal("SetRemoteCrashed did not report the crash")
	}
	remote.Close()
	if !link.closed {
		t.Fatal("Close did not reach the link")
	}
}
