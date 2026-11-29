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

// A remote page's cover layers (a sticky header's own pixels) reach the
// host when they fit; what no page side makes is dropped, and so is a
// backdrop filter outside its box or a blur without bounds.
func TestRemoteCoverLayersValidated(t *testing.T) {
	bounds := image.Rect(0, 0, 100, 100)
	img := image.NewRGBA(image.Rect(0, 0, 10, 4))
	box := image.Rect(5, 5, 15, 9)
	in := []ScrollCoverLayer{
		{Rect: box, Image: img, Backdrops: []ScrollCoverBackdrop{
			{Rect: box, Filter: BlurImageFilter{Radius: 8}},
			{Rect: box, Filter: DropShadowImageFilter{Blur: 2}},
			{Rect: image.Rect(0, 0, 50, 50), Filter: BlurImageFilter{Radius: 8}}, // outside the box
			{Rect: box, Filter: BlurImageFilter{Radius: 1e9}},                    // unbounded
			{Rect: box}, // no filter
		}},
		{Rect: image.Rect(5, 5, 16, 9), Image: img},     // wrong size
		{Rect: image.Rect(95, 95, 105, 99), Image: img}, // outside the frame
		{Rect: image.Rect(0, 0, 10, 4)},                 // no pixels
	}
	out := remoteCoverLayers(in, bounds)
	if len(out) != 1 || out[0].Image != img {
		t.Fatalf("kept %d cover layers, want the one that fits", len(out))
	}
	bds := out[0].Backdrops
	if len(bds) != 2 || bds[0].Filter != (BlurImageFilter{Radius: 8}) || bds[1].Filter != (DropShadowImageFilter{Blur: 2}) {
		t.Fatalf("backdrops = %+v, want the two bounded filters inside the box", bds)
	}
}

// A remote frame's hole layer reaches the view as one: the host composites
// its tiles under the frame, as it does an in-process page's (RFC 0007 C3).
func TestRemoteFrameCarriesHoleLayers(t *testing.T) {
	remote := NewRemotePageHost(nopLink{}, 256, 256, 1)
	defer remote.Close()
	tile := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for i := 0; i < len(tile.Pix); i += 4 {
		tile.Pix[i], tile.Pix[i+3] = 200, 255
	}
	vp := image.Rect(0, 0, 256, 256)
	ok := remote.CommitRemoteFrame(RemoteFrame{Size: image.Pt(256, 256), Tiles: []RemoteTile{{Index: 0, Empty: true}},
		Layers: []ScrollLayerFrame{
			{Key: uint64(1), Viewport: vp, Composited: true, Hole: true, TileSize: 256, Scale: 1, Max: Point{Y: 1000},
				Tiles:     map[image.Point]ScrollTile{{}: {Pix: tile, Ver: 1}},
				Backdrops: []ScrollCoverBackdrop{{Rect: image.Rect(0, 0, 256, 32), Filter: BlurImageFilter{Radius: 4}}, {Rect: image.Rect(0, 0, 999, 32), Filter: BlurImageFilter{Radius: 4}}}},
			{Key: uint64(2), Viewport: image.Rect(0, 0, 999, 999), Composited: true, Hole: true, TileSize: 256}, // outside the frame
		}})
	if !ok {
		t.Fatal("the frame was refused")
	}
	ls, _ := remote.TakeFrameLayersForTest()
	if len(ls) != 1 || !ls[0].Hole || len(ls[0].Backdrops) != 1 {
		t.Fatalf("layers = %+v, want the hole layer with its one valid backdrop", ls)
	}
	// The frame itself is empty there: what the host shows is the layer.
	if got := remote.Snapshot().RGBAAt(100, 100); got.R != 200 || got.A != 255 {
		t.Fatalf("the host shows %v where the hole layer's tile is", got)
	}
}

type nopLink struct{}

func (nopLink) SendInput(PageInput)                                {}
func (nopLink) SetViewport(int, int, float32)                      {}
func (nopLink) SetHidden(bool)                                     {}
func (nopLink) SetHostCompositing(bool)                            {}
func (nopLink) SetScrollLayerOffset(any, float32, float32, uint64) {}
func (nopLink) Close()                                             {}
