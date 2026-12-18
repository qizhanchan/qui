package qui

import (
	"image"
	"image/color"
	"runtime"
	"testing"
	"unsafe"
)

// holeTestLayer is a hole layer over the viewport vp of a frame: cols×rows
// tiles of flat colour, content scrolled to offY logical points.
func holeTestLayer(key any, vp image.Rectangle, cols, rows int, offY float32) ScrollLayerFrame {
	f := ScrollLayerFrame{Key: key, Viewport: vp, Composited: true, Hole: true, TileSize: 256, Scale: 1,
		Offset: Point{Y: offY}, Max: Point{Y: 10000}, WheelStep: 40, PreciseScale: 1,
		Background: Color{R: 1, G: 1, B: 1, A: 1},
		// Content device point p shows at p - Origin.
		Origin: image.Pt(-vp.Min.X, int(offY)-vp.Min.Y),
		Tiles:  map[image.Point]ScrollTile{}}
	ver := uint64(100)
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			img := image.NewRGBA(image.Rect(0, 0, 256, 256))
			c := color.RGBA{R: uint8(40 * x), G: uint8(40 * y), B: 200, A: 255}
			for i := 0; i < len(img.Pix); i += 4 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
			}
			ver++
			f.Tiles[image.Pt(x, y)] = ScrollTile{Pix: img, Ver: ver}
		}
	}
	return f
}

// holeTestFrame gives v a w×h frame that is transparent but for an opaque
// bar over its top 40 rows, with layers as its scroll layers.
func holeTestFrame(v *PageView, w, h int, layers ...ScrollLayerFrame) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < 40; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	f := PageCompositorFrame{Seq: v.frontSeq + 1, Size: image.Pt(w, h), Cols: (w + pageTileSize - 1) / pageTileSize, Layers: layers}
	rows := (h + pageTileSize - 1) / pageTileSize
	for i := 0; i < f.Cols*rows; i++ {
		f.Tiles = append(f.Tiles, newPageTile(img, pageTileRect(i%f.Cols, i/f.Cols, f.Size)))
	}
	old := v.frame
	v.frame, v.hasFrame, v.frontSeq = f, true, f.Seq
	old.Release()
	v.noteFrameChanged(f.Bounds())
	v.adoptLayers(layers)
}

// On a GPU host the scrolled content is drawn from its tiles, a texture
// each, under the frame's own tiles: a scroll moves the quads and uploads
// nothing, a repainted tile uploads its dirty part, and a tile that
// scrolled far away gives its texture back.
func TestPageViewCompositesHoleLayerOnGPU(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 600, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	v := NewPageView(h)
	v.BaseWidget.Layout(Rect{X: 10, Y: 20, W: 600, H: 300})
	v.scale = 1
	key := new(int)
	vp := image.Rect(0, 0, 600, 300)
	layer := holeTestLayer(key, vp, 3, 8, 0)
	holeTestFrame(v, 600, 300, layer)

	img := image.NewRGBA(image.Rect(0, 0, 700, 400))
	comp := &uploadCounter{versions: map[any]uint64{}, uploads: map[any]int{}, dst: map[any]Rect{}, partial: map[any][]image.Rectangle{}}
	var order []any
	draw := func() {
		c := &tileTestCanvas{Canvas: NewImageCanvas(img)}
		v.Draw(c)
		order = order[:0]
		rec := &orderCompositor{partialCounter: partialCounter{comp}, order: &order}
		for _, fn := range c.draws {
			fn(rec)
		}
	}
	draw()
	tk := func(x, y int) scrollTileKey { return scrollTileKey{view: v, layer: key, k: image.Pt(x, y)} }
	// 600x300 of 256-px content tiles at offset 0: 3 columns x 2 rows, and
	// the background.
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			if comp.uploads[tk(x, y)] != 1 {
				t.Fatalf("content tile (%d,%d) uploaded %d times, want 1", x, y, comp.uploads[tk(x, y)])
			}
		}
	}
	if comp.uploads[tk(0, 2)] != 0 {
		t.Fatal("a content tile below the viewport was uploaded")
	}
	if got := comp.dst[tk(2, 1)]; got != (Rect{X: 10 + 512, Y: 20 + 256, W: 88, H: 44}) {
		t.Fatalf("content tile (2,1) placed at %v", got)
	}
	if got := comp.dst[scrollBGKey{view: v, layer: key}]; got != (Rect{X: 10, Y: 20, W: 600, H: 300}) {
		t.Fatalf("background placed at %v, want the viewport", got)
	}
	// Bottom up: background, content, then the frame's own tiles — of
	// which only the top row holds anything.
	pos := func(k any) int {
		for i, o := range order {
			if o == k {
				return i
			}
		}
		return -1
	}
	if b, c, f := pos(scrollBGKey{view: v, layer: key}), pos(tk(0, 0)), pos(pageTileKey{view: v, x: 0, y: 0}); b < 0 || c < b || f < c {
		t.Fatalf("draw order: background %d, content %d, frame %d; want that order", b, c, f)
	}
	if pos(pageTileKey{view: v, x: 0, y: 1}) >= 0 {
		t.Fatal("an empty frame tile was drawn")
	}
	uploads := func() int {
		n := 0
		for _, c := range comp.uploads {
			n += c
		}
		return n
	}
	before := uploads()

	// The host scrolls 100px: every quad moves, nothing is uploaded but
	// the row that came into view.
	v.Handle(NewScrollEvent(300, 150, 0, -2.5, 0))
	if got := v.layers[0].ui.Y; got != 100 {
		t.Fatalf("host scrolled to %v, want 100", got)
	}
	draw()
	if got := comp.dst[tk(0, 0)]; got != (Rect{X: 10, Y: 20, W: 256, H: 156}) {
		t.Fatalf("after scrolling, tile (0,0) at %v, want its lower 156 rows at the top", got)
	}
	if got := uploads() - before; got != 0 {
		t.Fatalf("scrolling 100px over tiles already shown uploaded %d tiles, want none", got)
	}
	// 200px more: the third row comes into view, and only that is new.
	v.Handle(NewScrollEvent(300, 150, 0, -5, 0))
	draw()
	if got := uploads() - before; got != 3 {
		t.Fatalf("scrolling a new row into view uploaded %d tiles, want its 3", got)
	}
	v.Handle(NewScrollEvent(300, 150, 0, 5, 0))
	draw()
	if got := uploads() - before; got != 3 {
		t.Fatalf("scrolling back uploaded again (%d in all, want 3): the row just left was not kept", got)
	}

	// The page repaints a small part of one tile: a partial upload.
	l2 := holeTestLayer(key, vp, 3, 8, 100)
	for k, old := range layer.Tiles {
		l2.Tiles[k] = old
	}
	changed := l2.Tiles[image.Pt(1, 1)]
	changed.Pix = image.NewRGBA(image.Rect(0, 0, 256, 256))
	changed.Base, changed.Ver, changed.Dirty = changed.Ver, 999, image.Rect(10, 10, 30, 30)
	l2.Tiles[image.Pt(1, 1)] = changed
	holeTestFrame(v, 600, 300, l2)
	draw()
	if got := comp.partial[tk(1, 1)]; len(got) != 1 || got[0] != image.Rect(10, 10, 30, 30) {
		t.Fatalf("repainted tile: partial uploads %v, want its dirty rectangle", got)
	}
	// (The frame's own tiles are new objects in this test's frame: only
	// the content tiles count here.)
	for k, n := range comp.uploads {
		if _, ok := k.(scrollTileKey); ok && n > 1 {
			t.Fatalf("content tile %v uploaded again (%d times) for another tile's repaint", k, n)
		}
	}

	// Far down the page: the tiles of the top are not kept.
	l3 := l2
	l3.Offset.Y = 1500
	l3.Applied = v.layerSeq // the page has applied the host's scrolls: its offset stands
	l3.Origin = image.Pt(0, 1500)
	holeTestFrame(v, 600, 300, l3)
	draw()
	if _, kept := v.holes.tiles[tk(0, 0)]; kept {
		t.Fatal("the texture of a tile 1500px above the viewport is still kept")
	}
	if _, kept := v.holes.tiles[tk(0, 6)]; !kept {
		t.Fatal("a visible tile has no texture")
	}
}

// orderCompositor records the order keys are drawn in.
type orderCompositor struct {
	partialCounter
	order *[]any
}

func (o *orderCompositor) DrawPixels(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst Rect) bool {
	*o.order = append(*o.order, key)
	return o.partialCounter.DrawPixels(key, version, pix, stride, w, h, bgra, src, dst)
}

func (o *orderCompositor) DrawPixelsPartial(key any, version, base uint64, dirty image.Rectangle, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst Rect) bool {
	*o.order = append(*o.order, key)
	return o.partialCounter.DrawPixelsPartial(key, version, base, dirty, pix, stride, w, h, bgra, src, dst)
}

// The hole draw reads the layer's tile buffers when it first runs: until
// then the page must not reuse them, even after the host took a later
// frame.
func TestHoleDrawPinsLayerBuffers(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 600, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	th.RunUntilIdle(20)
	v := NewPageView(h)
	v.BaseWidget.Layout(Rect{W: 600, H: 300})
	v.scale = 1
	v.pullFrame()
	seq := v.frontSeq
	if seq == 0 {
		t.Fatal("no frame")
	}
	v.layers = nil
	v.adoptLayers([]ScrollLayerFrame{holeTestLayer(new(int), image.Rect(0, 0, 600, 300), 3, 2, 0)})
	adopted := func() uint64 {
		_, a, _ := h.win.LayerFrameSeqs()
		return a
	}
	c := &tileTestCanvas{Canvas: NewImageCanvas(image.NewRGBA(image.Rect(0, 0, 600, 300)))}
	v.Draw(c)
	// A later commit, taken by the host before the draw ran.
	h.frameMu.Lock()
	h.seq += 2
	h.taken = h.seq
	h.frameMu.Unlock()
	if got := adopted(); got != seq {
		t.Fatalf("with the hole draw of frame %d not run, the page sees frame %d adopted", seq, got)
	}
	comp := &uploadCounter{versions: map[any]uint64{}, uploads: map[any]int{}, dst: map[any]Rect{}}
	for _, fn := range c.draws {
		fn(comp)
	}
	if got := adopted(); got != seq+2 {
		t.Fatalf("after the hole draw ran, adopted = %d, want %d", got, seq+2)
	}
}

// A frame with a hole layer, composed on the CPU: the content at the
// layer's offset under the frame's own pixels.
func TestComposeHoleLayer(t *testing.T) {
	v := &PageView{}
	layer := holeTestLayer(new(int), image.Rect(0, 0, 300, 300), 2, 4, 100)
	holeTestFrame(v, 300, 300, layer)
	defer v.frame.Release()
	out := v.frame.Compose()
	if got := out.RGBAAt(100, 20); got != (color.RGBA{R: 10, G: 20, B: 30, A: 255}) {
		t.Fatalf("the frame's bar: %v", got)
	}
	// Window y = 100 is content y = 200: tile row 0; y = 200 is row 1.
	if got := out.RGBAAt(100, 100); got != (color.RGBA{R: 0, G: 0, B: 200, A: 255}) {
		t.Fatalf("content at y=100: %v, want tile (0,0)", got)
	}
	if got := out.RGBAAt(290, 200); got != (color.RGBA{R: 40, G: 40, B: 200, A: 255}) {
		t.Fatalf("content at (290,200): %v, want tile (1,1)", got)
	}
	if got := v.frame.Flatten().RGBAAt(100, 100); got.A != 0 {
		t.Fatalf("the frame alone holds content: %v", got)
	}
}

// On a GPU host a scroll, or a commit that changed the content, is a new
// scene for the draws already queued: the host window is asked to replay
// them and paints nothing — not even where a translucent box filters the
// content behind it: the filtered content is one more quad of the scene.
func TestGPUHostReplaysInsteadOfPainting(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	host, err := NewHeadlessWindowForTest(700, 400)
	if err != nil {
		t.Skip(err)
	}
	defer host.Destroy()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 700, Height: 400, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	v := NewPageView(h)
	host.SetRoot(v)
	host.Step()
	v.scale = 1
	key := new(int)
	vp := image.Rect(0, 0, 600, 300)
	layer := holeTestLayer(key, vp, 3, 8, 0)
	bar := image.Rect(0, 0, 600, 40)
	layer.Backdrops = []ScrollCoverBackdrop{{Rect: bar, Filter: BlurImageFilter{Radius: 2}}}
	holeTestFrame(v, 600, 300, layer)
	c := &tileTestCanvas{Canvas: NewImageCanvas(image.NewRGBA(image.Rect(0, 0, 700, 400)))}
	v.Draw(c)
	if !v.gpuActive() {
		t.Fatal("the view does not count as GPU-composited after a draw on a GPU canvas")
	}
	host.resetDirty()
	host.gpuRedraw.Store(false)
	painted := func() Rect { return host.dirtyRegion }
	backKey := scrollBackdropKey{view: v, layer: key, i: 0}
	back := func(sc *gpuScene) *holeQuad {
		for i := range sc.holes {
			if sc.holes[i].key == backKey {
				return &sc.holes[i]
			}
		}
		return nil
	}
	first := back(v.scene.Load())
	if first == nil || first.dst != (Rect{X: v.Bounds().X, Y: v.Bounds().Y, W: 600, H: 40}) {
		t.Fatalf("the filtered backdrop is not a quad of the scene over the bar: %+v", first)
	}

	// A host scroll.
	before := v.scene.Load()
	v.Handle(NewScrollEvent(300, 150, 0, -1.5, 0)) // 60px
	sc := v.scene.Load()
	if sc == before {
		t.Fatal("a host scroll did not make a new scene")
	}
	if !host.gpuRedraw.Load() {
		t.Fatal("a host scroll did not ask for the draws to be replayed")
	}
	if got := painted(); !got.IsEmpty() {
		t.Fatalf("a host scroll invalidated %v, want nothing", got)
	}
	// Other content is behind the bar now: filtered again.
	if b := back(sc); b == nil || b.ver == first.ver {
		t.Fatalf("after scrolling, the backdrop quad %+v is the one from before (version %d)", b, first.ver)
	}
	scrolled := back(sc).ver
	// The new scene shows the tiles 60px up.
	found := false
	for _, q := range sc.holes {
		if q.key == (scrollTileKey{view: v, layer: key, k: image.Pt(0, 0)}) {
			found = true
			b := v.Bounds()
			if q.dst != (Rect{X: b.X, Y: b.Y, W: 256, H: 196}) {
				t.Fatalf("tile (0,0) in the new scene at %v", q.dst)
			}
		}
	}
	if !found {
		t.Fatal("tile (0,0) is not in the new scene")
	}

	// A commit that repainted one content tile away from the bar (and
	// from the margin its blur reads): nothing of the window is painted.
	host.resetDirty()
	host.gpuRedraw.Store(false)
	l2 := holeTestLayer(key, vp, 3, 8, 60)
	for k, old := range layer.Tiles {
		l2.Tiles[k] = old
	}
	l2.Backdrops = layer.Backdrops
	l2.Applied = v.layerSeq
	changed := l2.Tiles[image.Pt(1, 1)]
	changed.Base, changed.Ver, changed.Dirty = changed.Ver, 999, image.Rect(10, 10, 30, 30)
	l2.Tiles[image.Pt(1, 1)] = changed
	v.frontSeq++
	moved, holes := v.adoptLayers([]ScrollLayerFrame{l2})
	if len(holes) != 1 || len(moved) != 0 {
		t.Fatalf("one repainted tile: holes %v, moved %v", holes, moved)
	}
	before = v.scene.Load()
	v.showChanges(nil, moved, holes)
	if v.scene.Load() == before || !host.gpuRedraw.Load() {
		t.Fatal("a content commit did not make a new scene and ask for a replay")
	}
	if got := painted(); !got.IsEmpty() {
		t.Fatalf("a content commit away from the bar invalidated %v, want nothing", got)
	}
	// Nothing behind the bar changed: the same image, not filtered again.
	if b := back(v.scene.Load()); b == nil || b.ver != scrolled {
		t.Fatalf("a commit away from the bar filtered its backdrop again: %+v, want version %d", b, scrolled)
	}
}

// A fixed box over one of the page's GPU overlays (a sticky header over a
// marquee composited on the GPU): the overlay is above the window's 2D
// layer, so the view draws the frame's pixels of the box again above it,
// and shows the content alone under it. The overlay is not cut around the
// box — a cut moves with the overlay when the host scrolls ahead of the
// page, and left a gap under the header as wide as the scroll was fast.
func TestFixedBoxIsDrawnOverMovedOverlay(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 600, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	v := NewPageView(h)
	v.BaseWidget.Layout(Rect{W: 600, H: 300})
	v.scale = 1
	key, overlay := new(int), new(int)
	vp := image.Rect(0, 0, 600, 300)
	layer := holeTestLayer(key, vp, 3, 8, 200)
	bar := image.Rect(0, 0, 600, 40) // the frame's opaque bar (holeTestFrame)
	layer.Covers = []image.Rectangle{bar}
	layer.OverlayKeys = []any{overlay}
	// The overlay shows content at window rows 60..160: clear of the bar.
	v.draws = []PageRetainedDraw{{Key: overlay, Bounds: Rect{X: 0, Y: 60, W: 600, H: 100}, Draw: func(Compositor) {}}}
	holeTestFrame(v, 600, 300, layer)
	v.syncOverlayMoves()
	c := &tileTestCanvas{Canvas: NewImageCanvas(image.NewRGBA(image.Rect(0, 0, 600, 300)))}
	v.Draw(c)
	if sc := v.scene.Load(); sc == nil || len(sc.covers) != 0 {
		t.Fatalf("overlay clear of the bar: %d cover quads, want none", len(sc.covers))
	}

	// The host scrolls up 40px: the content — and the overlay — move down…
	// no: scrolling DOWN 40px moves them up, the overlay to rows 20..120,
	// under the bar's lower half.
	v.Handle(NewScrollEvent(300, 150, 0, -1, 0))
	if got := v.layers[0].delta(); got != image.Pt(0, 40) {
		t.Fatalf("host ahead by %v, want (0,40)", got)
	}
	mv := v.overlayMoveOf(overlay).Load()
	if mv == nil || mv.shift != image.Pt(0, 40) {
		t.Fatalf("overlay move %+v, want a shift of (0,40)", mv)
	}
	if len(mv.holes) != 0 {
		t.Fatalf("the moved overlay is cut around %v: over a hole layer the frame is drawn above it instead", mv.holes)
	}
	v.Draw(c)
	sc := v.scene.Load()
	want := image.Rect(0, 20, 600, 40)
	var got image.Rectangle
	for _, q := range sc.covers {
		got = got.Union(image.Rect(int(q.dst.X), int(q.dst.Y), int(q.dst.X+q.dst.W), int(q.dst.Y+q.dst.H)))
	}
	if got != want {
		t.Fatalf("the bar is drawn above the overlay over %v, want %v (where the two overlap)", got, want)
	}
	// Under the overlay the frame is not drawn there: the bar's tiles
	// stop at row 20.
	for _, q := range sc.tiles {
		if q.dst.Y < 40 && q.dst.Y+q.dst.H > 20 {
			t.Fatalf("a frame quad %v is drawn under the overlay where the bar is drawn above it", q.dst)
		}
	}
}
