package qui

import (
	"image"
	"image/color"
	"runtime"
	"testing"
	"unsafe"
)

// tileTestCanvas composites retained draws under its 2D layer (a WebGPU
// host's canvas, minus the GPU).
type tileTestCanvas struct {
	Canvas
	draws []func(Compositor)
}

func (c *tileTestCanvas) QueueRetainedDraw(_ any, _ Rect, fn func(Compositor)) {
	c.draws = append(c.draws, fn)
}

// uploadCounter records DrawPixels: which keys uploaded (version changed)
// and where each tile landed.
type uploadCounter struct {
	versions map[any]uint64
	uploads  map[any]int
	dst      map[any]Rect
	// partial records the dirty rectangle of each partial upload; nil
	// makes the counter a plain Compositor.
	partial map[any][]image.Rectangle
}

// partialCounter is an uploadCounter that also updates parts of textures.
type partialCounter struct{ *uploadCounter }

func (u partialCounter) DrawPixelsPartial(key any, version, base uint64, dirty image.Rectangle, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst Rect) bool {
	if u.versions[key] == version {
		u.dst[key] = dst
		return true
	}
	if u.versions[key] != base {
		return u.DrawPixels(key, version, pix, stride, w, h, bgra, src, dst)
	}
	u.partial[key] = append(u.partial[key], dirty)
	u.versions[key] = version
	u.dst[key] = dst
	return true
}

func (u *uploadCounter) DrawPixelBuffer(unsafe.Pointer, Rect, Rect) bool { return false }
func (u *uploadCounter) DrawYUV420(any, uint64, [3]YUVPlane, [9]float32, [3]float32, [3]float32, Rect, Rect) bool {
	return false
}
func (u *uploadCounter) FramebufferSize() Size { return Size{W: 1000, H: 1000} }
func (u *uploadCounter) DrawPixels(key any, version uint64, _ unsafe.Pointer, _, w, h int, _ bool, _, dst Rect) bool {
	if version == 0 || u.versions[key] != version {
		u.uploads[key]++
		u.versions[key] = version
	}
	u.dst[key] = dst
	return true
}

// The frame goes to a GPU host as tiles under the 2D layer; a commit that
// changed one small area re-uploads only the tiles it touched.
func TestPageViewGPUTiles(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 600, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	v := NewPageView(h)
	v.BaseWidget.Layout(Rect{X: 10, Y: 20, W: 600, H: 300})
	v.scale = 1
	setTestFrame(v, 600, 300)

	img := image.NewRGBA(image.Rect(0, 0, 700, 400))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	comp := &uploadCounter{versions: map[any]uint64{}, uploads: map[any]int{}, dst: map[any]Rect{}}
	draw := func() {
		c := &tileTestCanvas{Canvas: NewImageCanvas(img)}
		v.Draw(c)
		if len(c.draws) == 0 {
			t.Fatal("no retained tile draw queued")
		}
		for _, fn := range c.draws {
			fn(comp)
		}
	}
	draw()
	// 600x300 in 256-px tiles: 3 columns x 2 rows.
	if len(comp.uploads) != 6 {
		t.Fatalf("first frame uploaded %d tiles, want 6", len(comp.uploads))
	}
	if got := comp.dst[pageTileKey{view: v, x: 2, y: 1}]; got != (Rect{X: 10 + 512, Y: 20 + 256, W: 88, H: 44}) {
		t.Fatalf("corner tile placed at %v", got)
	}
	// The 2D layer is open over the page so the tiles show through.
	if a := img.RGBAAt(300, 200).A; a != 0 {
		t.Fatalf("page area alpha in the 2D layer = %d, want 0 (a hole)", a)
	}
	if px := img.RGBAAt(5, 5); px != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("outside the view = %v, want untouched", px)
	}

	changeTestFrame(v, image.Rect(300, 10, 320, 30)) // inside tile (1,0)
	draw()
	for k, n := range comp.uploads {
		want := 1
		if k == (pageTileKey{view: v, x: 1, y: 0}) {
			want = 2
		}
		if n != want {
			t.Errorf("tile %v uploaded %d times, want %d", k, n, want)
		}
	}
}

// A tile whose small part changed uploads only that part onto the texture
// it already has (cc's partial raster); a draw that never ran leaves the
// texture behind, and the next one uploads the whole tile.
func TestPageViewGPUTilesPartial(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := NewSyncPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 600, Height: 300, Scale: 1, Setup: func(w *Window) { w.SetRoot(newPageTestBox()) }})
	v := NewPageView(h)
	v.BaseWidget.Layout(Rect{X: 10, Y: 20, W: 600, H: 300})
	v.scale = 1
	setTestFrame(v, 600, 300)
	img := image.NewRGBA(image.Rect(0, 0, 700, 400))
	uc := &uploadCounter{versions: map[any]uint64{}, uploads: map[any]int{}, dst: map[any]Rect{}, partial: map[any][]image.Rectangle{}}
	comp := partialCounter{uc}
	queue := func() []func(Compositor) {
		c := &tileTestCanvas{Canvas: NewImageCanvas(img)}
		v.Draw(c)
		return c.draws
	}
	run := func(draws []func(Compositor)) {
		for _, fn := range draws {
			fn(comp)
		}
	}
	run(queue())
	if len(uc.uploads) != 6 || len(uc.partial) != 0 {
		t.Fatalf("first frame: %d full uploads, %d partial; want 6, 0", len(uc.uploads), len(uc.partial))
	}
	tile := pageTileKey{view: v, x: 1, y: 0}
	// Two changes in tile (1,0) before one draw: one partial upload of
	// their union, in tile pixels.
	changeTestFrame(v, image.Rect(300, 10, 320, 30))
	changeTestFrame(v, image.Rect(330, 40, 340, 50))
	run(queue())
	if got := uc.partial[tile]; len(got) != 1 || got[0] != image.Rect(44, 10, 84, 50) {
		t.Fatalf("partial uploads of tile (1,0) = %v, want [(44,10)-(84,50)]", got)
	}
	if uc.uploads[tile] != 1 {
		t.Fatalf("tile (1,0) uploaded whole %d times, want 1 (the first frame)", uc.uploads[tile])
	}
	for k, n := range uc.uploads {
		if n != 1 {
			t.Errorf("tile %v uploaded whole %d times, want 1", k, n)
		}
	}
	// Replaying the same draw uploads nothing.
	draws := queue()
	run(draws)
	if len(uc.partial[tile]) != 1 || uc.uploads[tile] != 1 {
		t.Fatal("a replay uploaded again")
	}
	// A draw that never runs: the next one finds the texture behind and
	// uploads the tile whole.
	changeTestFrame(v, image.Rect(300, 10, 310, 20))
	queue()
	changeTestFrame(v, image.Rect(300, 100, 310, 110))
	run(queue())
	if uc.uploads[tile] != 2 || len(uc.partial[tile]) != 1 {
		t.Fatalf("after a skipped draw: %d whole, %d partial uploads of tile (1,0); want 2, 1", uc.uploads[tile], len(uc.partial[tile]))
	}
}

// setTestFrame gives v an opaque frame of w×h, as a commit would.
func setTestFrame(v *PageView, w, h int) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	f := PageCompositorFrame{Size: image.Pt(w, h), Cols: (w + pageTileSize - 1) / pageTileSize}
	rows := (h + pageTileSize - 1) / pageTileSize
	for i := 0; i < f.Cols*rows; i++ {
		f.Tiles = append(f.Tiles, newPageTile(img, pageTileRect(i%f.Cols, i/f.Cols, f.Size)))
	}
	v.frame, v.hasFrame = f, true
	v.noteFrameChanged(f.Bounds())
}

// changeTestFrame replaces the tiles r touches with new versions, as a
// commit that changed r would.
func changeTestFrame(v *PageView, r image.Rectangle) {
	f := &v.frame
	eachTileIn(f.Size, f.Cols, r, func(i int, _ image.Rectangle, _ image.Point) {
		old := f.Tiles[i]
		img := image.NewRGBA(image.Rectangle{Max: f.Size})
		for k := range img.Pix {
			img.Pix[k] = 0x80
		}
		f.Tiles[i] = newPageTile(img, f.TileRect(i))
		old.release()
	})
	v.noteFrameChanged(r)
}
