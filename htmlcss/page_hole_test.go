package htmlcss

import (
	"fmt"
	"image"
	"image/color"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

func holeTestDoc(header string) string {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><body style="margin:0;background:#fff">`)
	sb.WriteString(header)
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, `<div style="height:50px;background:%s"></div>`, holeTestBand(i))
	}
	sb.WriteString(`</body></html>`)
	return sb.String()
}

func holeTestBand(i int) string {
	return fmt.Sprintf("#%02x%02x%02x", (i*37+20)%256, (i*91+40)%256, (i*53+60)%256)
}

func holeTestBandColor(i int) color.RGBA {
	var r, g, b uint8
	fmt.Sscanf(holeTestBand(i), "#%02x%02x%02x", &r, &g, &b)
	return color.RGBA{R: r, G: g, B: b, A: 255}
}

// holeTestView is a document scroller as a browser tab sets one up: fixed
// and sticky boxes follow the viewport, and the viewport has an opaque
// background of its own.
func holeTestView(w *qui.Window, doc string, width, height int) *widgets.ScrollView {
	sv := widgets.NewScrollView()
	sv.FixedViewport, sv.PixelScroll = true, true
	sv.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
	w.SetRoot(sv)
	rd := RenderDoc(doc, "", Options{Window: w, ViewportWidth: float32(width), ViewportHeight: float32(height), DocumentRoot: true})
	sv.SetContentAuto(rd.Root)
	return sv
}

func colorsNear(a, b color.RGBA, tol int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= tol && int(y)-int(x) <= tol }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// The scrolled content of a page is not in its frame (RFC 0007 C3): the
// frame is transparent where the document scrolls, holds only what paints
// over it — a sticky header, with its own alpha — and the content goes to
// the host as a layer of tiles composited under the frame. What the host
// shows is, pixel for pixel, what the same document paints into one
// window.
func TestScrolledContentIsALayerUnderTheFrame(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	for _, tc := range []struct{ name, header string }{
		{"opaque", `<div style="position:sticky;top:0;height:40px;background:#204060"></div>`},
		{"translucent", `<div style="position:sticky;top:0;height:40px;background:rgba(32,64,96,0.5)"></div>`},
		{"backdrop", `<div style="position:sticky;top:0;height:40px;background:rgba(255,255,255,0.4);backdrop-filter:blur(6px)"></div>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := holeTestDoc(tc.header)
			const W, H = 300, 200

			// The reference: the document painted straight into a window.
			ref, err := qui.NewHeadlessWindowForTest(W, H)
			if err != nil {
				t.Skip(err)
			}
			defer ref.Destroy()
			refView := holeTestView(ref, doc, W, H)
			ref.Step()
			ref.Step()

			host, err := qui.NewHeadlessWindowForTest(W, H)
			if err != nil {
				t.Skip(err)
			}
			defer host.Destroy()
			th := qui.NewPageThread("hole")
			defer th.Close()
			var sv *widgets.ScrollView
			h := th.NewPageHost(qui.PageHostConfig{Width: W, Height: H, Setup: func(w *qui.Window) { sv = holeTestView(w, doc, W, H) }})
			host.SetRoot(qui.NewPageView(h))
			step := func(cond func() bool, what string) {
				t.Helper()
				deadline := time.Now().Add(10 * time.Second)
				for !cond() {
					if time.Now().After(deadline) {
						t.Fatalf("timed out waiting for %s", what)
					}
					host.Step()
					time.Sleep(5 * time.Millisecond)
				}
				host.Step()
			}
			holeLayer := func() (image.Image, qui.ScrollLayerFrame, bool) {
				frame, ls := h.FrameAndLayersForTest()
				for _, l := range ls {
					if l.Depth == 0 && l.Composited && l.Hole && len(l.Tiles) > 0 {
						return frame, l, true
					}
				}
				return nil, qui.ScrollLayerFrame{}, false
			}
			step(func() bool { _, _, ok := holeLayer(); return ok }, "the document committed as a hole layer")
			frame, layer, _ := holeLayer()
			k := frame.Bounds().Dx() / W

			// The frame: the header, nothing of the content.
			if _, _, _, a := frame.At(150*k, 120*k).RGBA(); a != 0 {
				t.Fatalf("frame alpha in the content = %#x, want 0 (a hole)", a)
			}
			if _, _, _, a := frame.At(150*k, 20*k).RGBA(); a == 0 {
				t.Fatal("the sticky header is not in the frame")
			}
			if len(layer.CoverLayers) != 0 {
				t.Fatalf("%d cover bitmaps committed: the frame already holds the header", len(layer.CoverLayers))
			}
			if tc.name == "backdrop" && len(layer.Backdrops) == 0 {
				t.Fatal("the header's backdrop filter was not committed for the host to run")
			}

			// What the host shows — and what a snapshot of the page is —
			// against the reference.
			compare := func(what string, got, want *image.RGBA) {
				t.Helper()
				if got.Bounds().Size() != want.Bounds().Size() {
					t.Fatalf("%s: size %v, want %v", what, got.Bounds().Size(), want.Bounds().Size())
				}
				bad, worst := 0, 0
				var at image.Point
				b := got.Bounds()
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X-16*k; x++ { // not the scrollbar: it fades by the clock
						g, w := got.RGBAAt(x, y), want.RGBAAt(x+want.Rect.Min.X-b.Min.X, y+want.Rect.Min.Y-b.Min.Y)
						for _, d := range []int{int(g.R) - int(w.R), int(g.G) - int(w.G), int(g.B) - int(w.B), int(g.A) - int(w.A)} {
							if d < 0 {
								d = -d
							}
							if d > 2 {
								bad++
							}
							if d > worst {
								worst, at = d, image.Pt(x, y)
							}
						}
					}
				}
				if bad > 0 {
					t.Fatalf("%s: %d channel values differ from the direct paint by more than 2 (worst %d at %v: %v, want %v)",
						what, bad, worst, at, got.RGBAAt(at.X, at.Y), want.RGBAAt(at.X, at.Y))
				}
			}
			shot := func(w *qui.Window) *image.RGBA {
				w.Invalidate()
				w.Step()
				return w.Snapshot()
			}
			want := shot(ref)
			compare("page snapshot", h.Snapshot(), want)
			compare("host", shot(host), want)

			// Scrolled by the page (a script): the frame does not change
			// where the content is, the same tiles show at a new place.
			tilesBefore := layer.Tiles
			h.Do(func(*qui.Window) { sv.ScrollTo(130) })
			ref.PostJob(func() { refView.ScrollTo(130) })
			step(func() bool {
				_, l, ok := holeLayer()
				return ok && l.Offset.Y == 130
			}, "the page to commit the scroll")
			frame, layer, _ = holeLayer()
			if _, _, _, a := frame.At(150*k, 120*k).RGBA(); a != 0 {
				t.Fatalf("after scrolling, frame alpha in the content = %#x, want 0", a)
			}
			same := 0
			for key, tl := range layer.Tiles {
				if old, ok := tilesBefore[key]; ok {
					if old.Pix != tl.Pix || old.Ver != tl.Ver {
						t.Fatalf("tile %v was rastered or copied again for a scroll", key)
					}
					same++
				}
			}
			if same == 0 {
				t.Fatal("no tile survived a 130px scroll")
			}
			ref.Step()
			want = shot(ref)
			compare("page snapshot after scrolling", h.Snapshot(), want)
			compare("host after scrolling", shot(host), want)

			// Scrolled by the host while the page is busy: the content
			// moves, the header stays, with no frame from the page.
			release := make(chan struct{})
			blocked := make(chan struct{})
			h.Do(func(*qui.Window) { close(blocked); <-release })
			<-blocked
			host.DispatchTestEvent(qui.NewScrollEvent(150, 120, 0, -2, 0))
			got := shot(host)
			close(release)
			var notch float32
			ref.PostJob(func() {
				before := refView.ContentScroll().Y
				ref.DispatchTestEvent(qui.NewScrollEvent(150, 120, 0, -2, 0))
				notch = refView.ContentScroll().Y - before
			})
			ref.Step()
			ref.Step()
			if notch <= 0 {
				t.Fatalf("the reference did not scroll (%v)", notch)
			}
			compare("host scrolled ahead of the page", got, shot(ref))
		})
	}
}

// A frame is committed whole in one form or the other. When a paint that
// covers only part of the viewport finds the content has to go back into
// the frame (here: the viewport lost its opaque background), the host must
// not get a frame that holds the content in the painted part and a hole
// around it.
func TestHoleFrameSwitchesWhole(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })
	const W, H = 300, 200
	th := qui.NewSyncPageThread("hole")
	defer th.Close()
	var sv *widgets.ScrollView
	var win *qui.Window
	doc := holeTestDoc(`<div style="position:sticky;top:0;height:40px;background:#204060"></div>`)
	h := th.NewPageHost(qui.PageHostConfig{Width: W, Height: H, Scale: 1, Setup: func(w *qui.Window) {
		win = w
		sv = holeTestView(w, doc, W, H)
	}})
	// Every commit, as it is made.
	commits, holes, flats := 0, 0, 0
	check := func() {
		frame, ls := h.FrameAndLayersForTest()
		if frame == nil {
			return
		}
		commits++
		hole := false
		for _, l := range ls {
			if l.Depth == 0 && l.Hole {
				hole = true
			}
		}
		if hole {
			holes++
		} else {
			flats++
		}
		for _, p := range []image.Point{{20, 60}, {150, 100}, {280, 150}, {40, 190}, {150, 45}} {
			_, _, _, a := frame.At(p.X, p.Y).RGBA()
			if hole && a != 0 {
				t.Fatalf("commit %d has a hole layer, but the frame holds content at %v (alpha %#x)", commits, p, a)
			}
			if !hole && a != 0xffff {
				t.Fatalf("commit %d has no hole layer, but the frame is open at %v (alpha %#x)", commits, p, a)
			}
		}
	}
	h.OnFrame(check)
	th.RunUntilIdle(50)
	if holes == 0 {
		t.Fatalf("no hole frame committed (%d commits)", commits)
	}
	if !sv.FrameHoleForTest() {
		t.Fatal("the view is not leaving its viewport to the host")
	}

	// A small repaint, and the viewport fill gone: no hole any more.
	holes, flats = 0, 0
	h.Do(func(*qui.Window) {
		sv.Style().Background = qui.Color{}
		win.InvalidateCompositeRect(qui.Rect{X: 10, Y: 50, W: 20, H: 20})
	})
	th.RunUntilIdle(50)
	if flats == 0 || holes != 0 {
		t.Fatalf("after losing the viewport fill: %d flat commits, %d hole commits; want flat only", flats, holes)
	}
	if sv.FrameHoleForTest() {
		t.Fatal("the view still reports a hole")
	}

	// And back.
	holes, flats = 0, 0
	h.Do(func(*qui.Window) {
		sv.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
		win.InvalidateCompositeRect(qui.Rect{X: 200, Y: 120, W: 30, H: 30})
	})
	th.RunUntilIdle(50)
	if holes == 0 || flats != 0 {
		t.Fatalf("with the viewport fill back: %d hole commits, %d flat commits; want hole only", holes, flats)
	}
}

// In a frame that leaves the content to the host, a GPU-composited layer
// (a marquee) is not cut around a fixed header and nothing of it is painted
// into the frame under the header: the host draws the header again above
// the layer's overlay. The page then has nothing to repaint while the
// marquee runs under the header, and the overlay has no cut that could
// part from the header when the host scrolls ahead of the page.
func TestHoleFrameDoesNotCutMarqueeUnderHeader(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><style>
@keyframes marquee { from { transform: translateX(0) } to { transform: translateX(-100%) } }
body { margin: 0 }
nav { position: fixed; top: 0; left: 0; right: 0; height: 50px; background: rgba(255,255,255,0.9); z-index: 10 }
.clip { display: flex; overflow-x: clip }
.row { display: flex; padding: 20px 0; animation: marquee 3s linear infinite }
.card { min-width: 150px; height: 120px; margin: 0 10px; border-radius: 10px }
</style></head><body><nav></nav><div class=clip><div id=row class=row>`)
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&sb, `<div class=card style="background:#%02x%02x%02x"></div>`, (i*61)%256, (i*97)%256, (i*29)%256)
	}
	sb.WriteString(`</div></div><div style="height:2000px"></div></body></html>`)
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })

	host, err := qui.NewHeadlessWindowForTest(500, 200)
	if err != nil {
		t.Skip(err)
	}
	defer host.Destroy()
	r := &compRenderer{overlayRenderer: &overlayRenderer{CPURenderer: qui.NewCPURenderer()}}
	host.SetRenderer(r)
	th := qui.NewPageThread("hole-marquee")
	defer th.Close()
	var row *El
	h := th.NewPageHost(qui.PageHostConfig{Width: 500, Height: 200, Setup: func(w *qui.Window) {
		view := widgets.NewScrollView()
		view.FixedViewport, view.PixelScroll = true, true
		view.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
		w.SetRoot(view)
		rd := RenderDoc(sb.String(), "", Options{Window: w, ViewportWidth: 500, ViewportHeight: 200, DocumentRoot: true})
		view.SetContentAuto(rd.Root)
		row = rd.ByID["row"].(*El)
		row.SetAttr("style", "color: black") // restyle in the window: the animator registers
		rd.Engine.FlushPendingStyles()
		w.Invalidate()
	}})
	host.SetRoot(qui.NewPageView(h))
	deadline := time.Now().Add(10 * time.Second)
	var layer qui.ScrollLayerFrame
	for {
		if time.Now().After(deadline) {
			t.Fatal("the host never received a hole layer with the marquee's overlay")
		}
		host.Step()
		time.Sleep(10 * time.Millisecond)
		found := false
		_, ls := h.FrameAndLayersForTest()
		for _, l := range ls {
			if l.Depth == 0 && l.Hole && len(l.OverlayKeys) > 0 {
				layer, found = l, true
			}
		}
		if found && r.CompositorWanted() {
			break
		}
	}
	host.Step()
	var covered []qui.Rect
	done := make(chan struct{})
	h.Do(func(*qui.Window) { covered = row.Box.GPULayerCovered(); close(done) })
	<-done
	if len(covered) != 0 {
		t.Fatalf("the marquee is cut around %v: in a hole frame the host draws the header above it", covered)
	}
	s := int(layer.Scale)
	header := false
	for _, cv := range layer.Covers {
		if cv.Min.Y == 0 && cv.Max.Y >= 50*s && cv.Dx() >= 400*s {
			header = true
		}
	}
	if !header {
		t.Fatalf("the header is not among what the frame paints over the content: %v", layer.Covers)
	}
	// The cards span y = 20..140, the header covers down to 50: the
	// overlay draws them whole, under it too.
	top := float32(1000)
	for _, d := range r.replayAt(time.Now()) {
		if d.H >= 100 { // a card (the header's own quads are 50 high)
			top = min(top, d.Y)
		}
	}
	if top > 25 {
		t.Fatalf("the cards are drawn from y=%v down, want from 20: the overlay is cut under the header", top)
	}
}
