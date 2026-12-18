package htmlcss

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// A page whose host is in another process hands its marquee over as data
// (qui.OverlayScene): the row's bitmaps and its offset over a period of the
// animation. The host then moves it by itself — the page commits nothing
// per frame of the animation, which is the point: a renderer process that
// repainted and shipped tiles sixty times a second for a marquee cost
// two-thirds of a core with the browser's uploads.
func TestMarqueeCrossesAsAScene(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><style>
@keyframes marquee { from { transform: translateX(0) } to { transform: translateX(-100%) } }
body { margin: 0; height: 2000px }
.clip { display: flex; overflow-x: clip }
.row { display: flex; padding: 20px 0; animation: marquee 3s linear infinite }
.card { min-width: 150px; height: 80px; margin: 0 10px; border-radius: 10px }
</style></head><body><div class=clip><div id=row class=row>`)
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&sb, `<div class=card style="background:#%02x%02x%02x"></div>`, (i*61)%256, (i*97)%256, (i*29)%256)
	}
	sb.WriteString(`</div></div></body></html>`)
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })

	const W, H = 500, 200
	th := qui.NewPageThread("scene")
	defer th.Close()
	h := th.NewPageHost(qui.PageHostConfig{Width: W, Height: H, OverlayScenes: true, Setup: func(w *qui.Window) {
		sv := widgets.NewScrollView()
		sv.FixedViewport, sv.PixelScroll = true, true
		sv.Style().Background = qui.Color{R: 1, G: 1, B: 1, A: 1}
		w.SetRoot(sv)
		rd := RenderDoc(sb.String(), "", Options{Window: w, ViewportWidth: W, ViewportHeight: H, DocumentRoot: true})
		sv.SetContentAuto(rd.Root)
		// A restyle in the window: the row's animator registers, as on a
		// loaded page.
		rd.ByID["row"].(*El).SetAttr("style", "color: black")
		rd.Engine.FlushPendingStyles()
	}})
	h.SetHostCompositing(true)

	// The commit that carries the scene with its bitmaps.
	var sc *qui.OverlayScene
	var key any
	deadline := time.Now().Add(10 * time.Second)
	for sc == nil {
		if time.Now().After(deadline) {
			t.Fatal("no commit described the marquee as a scene")
		}
		time.Sleep(10 * time.Millisecond)
		f, ok := h.TakeCompositorFrame()
		if !ok {
			continue
		}
		for _, d := range f.Draws {
			if d.Scene != nil && len(d.Scene.Layers) == 1 && len(d.Scene.Layers[0].Tiles) > 0 {
				sc, key = d.Scene, d.Key
			}
		}
		// The scroller names the draw: the host moves it with the content.
		if sc != nil {
			named := false
			for _, l := range f.Layers {
				for _, k := range l.OverlayKeys {
					named = named || k == key
				}
			}
			if !named {
				t.Fatal("no scroll layer names the marquee's draw (OverlayKeys)")
			}
		}
		f.Release()
	}

	// The motion is the animation's: a straight line over one iteration,
	// two samples, a full row's width in three seconds.
	m := sc.Layers[0].Motion
	if m.Period != 3*time.Second || m.Total != 0 || len(m.Samples) != 2 {
		t.Fatalf("motion: period %v total %v samples %d, want 3s, endless, 2", m.Period, m.Total, len(m.Samples))
	}
	x0, _ := m.At(m.Start.Add(500 * time.Millisecond))
	x1, _ := m.At(m.Start.Add(1500 * time.Millisecond))
	x2, _ := m.At(m.Start.Add(4500 * time.Millisecond))
	if x1 >= x0 || abs32(x2-x1) > 0.01 {
		t.Fatalf("offsets %v, %v after 0.5 s and 1.5 s, %v a period later: want leftwards and repeating", x0, x1, x2)
	}
	if speed := (x0 - x1); abs32(speed-1700.0/3) > 2 {
		t.Fatalf("the row moves %v px/s, want its width (1700 px) in 3 s", speed)
	}

	// Its draw places the bitmaps at the frame's time.
	drawAt := func(sc *qui.OverlayScene, at time.Time) []qui.Rect {
		c := &timedCompositor{t: at}
		sc.Draw(c)
		return c.dst
	}
	a, b := drawAt(sc, m.Start.Add(200*time.Millisecond)), drawAt(sc, m.Start.Add(500*time.Millisecond))
	if len(a) == 0 || len(b) == 0 || fmt.Sprint(a) == fmt.Sprint(b) {
		t.Fatalf("the scene drew %v after 0.2 s and %v after 0.5 s: want bitmaps, moved", a, b)
	}

	// The row moves past the cards captured for it within a second or two:
	// the page captures again in time (nothing in this process draws the
	// scene to notice), and the scene of the day always has cards to show.
	latest := sc
	for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f, ok := h.TakeCompositorFrame(); ok {
			for _, d := range f.Draws {
				if d.Scene != nil {
					latest = d.Scene
				}
			}
			f.Release()
		}
		if got := drawAt(latest, time.Now()); len(got) == 0 {
			t.Fatalf("%v into the animation the scene has no bitmap to show", time.Since(m.Start).Round(time.Millisecond))
		}
	}
	if latest == sc {
		t.Fatal("the page never captured the row again")
	}

	// Nothing more is committed while the animation runs.
	seq := h.FrameSeq()
	time.Sleep(400 * time.Millisecond)
	if n := h.FrameSeq() - seq; n > 3 {
		t.Fatalf("%d commits in 400 ms of a marquee the host moves by itself", n)
	}

	// A host that cannot composite takes it back: the page paints it.
	h.SetHostCompositing(false)
	deadline = time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("the scene stayed after the host stopped compositing")
		}
		time.Sleep(10 * time.Millisecond)
		if f, ok := h.TakeCompositorFrame(); ok {
			n := len(f.Draws)
			f.Release()
			if n == 0 {
				break
			}
		}
	}
}
