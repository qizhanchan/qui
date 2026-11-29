package widgets

import (
	"image"
	"testing"
	"time"

	. "github.com/qizhanchan/qui"
)

// flipStripes is stripes whose band 1 changes colour when flipped.
type flipStripes struct {
	stripes
	flipped bool
}

func (s *flipStripes) Draw(c Canvas) {
	s.stripes.Draw(c)
	if s.flipped {
		b := s.Bounds()
		c.FillRect(Rect{X: b.X + 10, Y: b.Y + 60, W: 20, H: 20}, Color{R: 1, A: 1})
	}
}

// A host that copies the tiles out (a browser process) tells the page so,
// and the page lets its own copies go: the layer still lists every tile,
// by version. Damage paints a held tile whole again, and a host that lost
// the tiles gets all of them back.
func TestHeldTilesLeaveThePageAndComeBack(t *testing.T) {
	saved := heldAfter
	heldAfter = 0
	defer func() { heldAfter = saved }()
	th := NewPageThread("test")
	defer th.Close()
	var sv *ScrollView
	doc := &flipStripes{}
	doc.BaseWidget = NewBaseWidget()
	doc.SetSelf(doc)
	h := th.NewPageHost(PageHostConfig{Width: 300, Height: 200, Setup: func(w *Window) {
		sv = NewScrollView()
		sv.PixelScroll = true
		sv.FixedViewport = true
		st := sv.Style()
		st.Background = Color{R: 1, G: 1, B: 1, A: 1} // opaque: the host composites the content (a hole)
		sv.SetContentAuto(doc)
		w.SetRoot(sv)
	}})
	var layer ScrollLayerFrame
	wait := func(what string, cond func(l ScrollLayerFrame) bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if ls, _ := h.TakeFrameLayersForTest(); len(ls) == 1 && cond(ls[0]) {
				layer = ls[0]
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			h.Do(func(w *Window) {}) // a step of the page
			time.Sleep(2 * time.Millisecond)
		}
	}
	pixels := func(l ScrollLayerFrame) (with, without int) {
		for _, tl := range l.Tiles {
			if tl.Pix != nil {
				with++
			} else {
				without++
			}
		}
		return
	}
	wait("a composited hole layer", func(l ScrollLayerFrame) bool {
		w, _ := pixels(l)
		return l.Composited && l.Hole && w >= 2
	})
	// The host acknowledges each commit's tiles as it copies them (the
	// ones around the view go on landing for a while).
	vers := map[image.Point]uint64{}
	wait("the page to let the delivered tiles go", func(l ScrollLayerFrame) bool {
		fresh := map[image.Point]uint64{}
		for k, tl := range l.Tiles {
			if tl.Pix != nil {
				fresh[k], vers[k] = tl.Ver, tl.Ver
			}
		}
		h.ScrollTilesDelivered(l.Key, fresh)
		return len(fresh) == 0 && len(l.Tiles) >= 2
	})
	total := len(layer.Tiles)
	if len(layer.Tiles) != total {
		t.Fatalf("the layer lists %d tiles after the drop, had %d: a held tile left the layer", len(layer.Tiles), total)
	}
	for k, tl := range layer.Tiles {
		if tl.Ver != vers[k] {
			t.Fatalf("tile %v changed version (%d → %d) by being held", k, vers[k], tl.Ver)
		}
	}
	held := make(chan [2]int, 1)
	h.Do(func(*Window) { a, b := sv.HeldTilesForTest(); held <- [2]int{a, b} })
	if got := <-held; got[0] != total || got[1] != 0 {
		t.Fatalf("the view holds %d tiles with the host and %d with pixels, want %d and 0", got[0], got[1], total)
	}

	// Damage inside tile (0,0): the tile is painted whole — the band
	// around the changed square included — and sent whole (no base).
	h.Do(func(w *Window) {
		doc.flipped = true
		w.InvalidateRect(Rect{X: 10, Y: 60, W: 20, H: 20})
	})
	wait("the damaged tile's pixels", func(l ScrollLayerFrame) bool { return l.Tiles[image.Pt(0, 0)].Pix != nil })
	tl := layer.Tiles[image.Pt(0, 0)]
	if tl.Ver == vers[image.Pt(0, 0)] || tl.Base != 0 {
		t.Fatalf("the repainted tile has version %d (was %d) and base %d: want a new version sent whole", tl.Ver, vers[image.Pt(0, 0)], tl.Base)
	}
	s := tl.Pix.Bounds().Dx() / contentTileSize
	if s < 1 {
		s = 1
	}
	scale := int(layer.Scale)
	at := func(x, y int) [4]uint8 {
		c := tl.Pix.RGBAAt(x*scale, y*scale)
		return [4]uint8{c.R, c.G, c.B, c.A}
	}
	if got := at(20, 70); got != [4]uint8{255, 0, 0, 255} {
		t.Fatalf("the changed square reads %v, want red", got)
	}
	if got, want := at(100, 20), rgbaOf(stripeColor(0)); got != [4]uint8{want.R, want.G, want.B, 255} {
		t.Fatalf("away from the damage the repainted tile reads %v, want band 0 %v: it was not painted whole", got, want)
	}
	if w, wo := pixels(layer); w != 1 || wo != total-1 {
		t.Fatalf("after the repaint %d tiles have pixels and %d are held, want 1 and %d", w, wo, total-1)
	}

	h.ScrollTilesLost(layer.Key)
	wait("every tile's pixels after the host lost them", func(l ScrollLayerFrame) bool {
		w, wo := pixels(l)
		return w > 0 && wo == 0
	})
}

// A host that never says it holds the tiles (one drawing from the page's
// buffers) keeps getting their pixels.
func TestUndeliveredTilesKeepTheirPixels(t *testing.T) {
	saved := heldAfter
	heldAfter = 0
	defer func() { heldAfter = saved }()
	th := NewPageThread("test")
	defer th.Close()
	h := th.NewPageHost(PageHostConfig{Width: 300, Height: 200, Setup: func(w *Window) {
		sv := NewScrollView()
		sv.PixelScroll = true
		sv.FixedViewport = true
		sv.Style().Background = Color{R: 1, G: 1, B: 1, A: 1}
		sv.SetContentAuto(newStripes())
		w.SetRoot(sv)
	}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		ls, _ := h.TakeFrameLayersForTest()
		if len(ls) == 1 && ls[0].Composited && len(ls[0].Tiles) >= 2 {
			time.Sleep(50 * time.Millisecond)
			h.Do(func(w *Window) {})
			ls, _ = h.TakeFrameLayersForTest()
			for k, tl := range ls[0].Tiles {
				if tl.Pix == nil {
					t.Fatalf("tile %v has no pixels and nobody said the host holds it", k)
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for a composited layer")
		}
		time.Sleep(2 * time.Millisecond)
	}
}
