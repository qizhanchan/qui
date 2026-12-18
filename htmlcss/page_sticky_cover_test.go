package htmlcss

import (
	"fmt"
	"image/color"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

// A sticky header is a layer of its own while the host scrolls ahead of
// the page (widgets/scroll_cover.go): under its shadow the host must show
// the content at the NEW offset, not what the committed frame held there.
// Before, the host copied the header's paint rectangle — shadow included —
// from the flat frame, and a band of stale content sat under the header
// until the page caught up (react.dev: a heading cut in half while
// scrolling).
func TestStickyHeaderIsALayerWhileHostScrollsAhead(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	band := func(i int) string { return fmt.Sprintf("#%02x%02x%02x", (i*37+20)%256, (i*91+40)%256, (i*53+60)%256) }
	var sb strings.Builder
	// The shadow is all but transparent (1% black, less than the tolerance
	// below): it grows the header's paint bounds 30px past its box, and the
	// pixels under it are the content's.
	sb.WriteString(`<!doctype html><html><body style="margin:0;background:#fff">
<div id=hdr style="position:sticky;top:0;height:40px;background:#ffffff;box-shadow:0 30px 0 rgba(0,0,0,0.01)"></div>`)
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, `<div style="height:50px;background:%s"></div>`, band(i))
	}
	sb.WriteString(`</body></html>`)
	prev := webCompat
	SetWebCompat(true)
	t.Cleanup(func() { SetWebCompat(prev) })

	host, err := qui.NewHeadlessWindowForTest(300, 200)
	if err != nil {
		t.Skip(err)
	}
	defer host.Destroy()
	th := qui.NewPageThread("sticky")
	defer th.Close()
	var sv *widgets.ScrollView
	h := th.NewPageHost(qui.PageHostConfig{Width: 300, Height: 200, Setup: func(w *qui.Window) {
		sv = widgets.NewScrollView()
		sv.FixedViewport, sv.PixelScroll = true, true
		w.SetRoot(sv)
		rd := RenderDoc(sb.String(), "", Options{Window: w, ViewportWidth: 300, ViewportHeight: 200, DocumentRoot: true})
		sv.SetContentAuto(rd.Root)
	}})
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
	var layer qui.ScrollLayerFrame
	step(func() bool {
		ls, _ := h.TakeFrameLayersForTest()
		for _, l := range ls {
			if l.Depth == 0 && l.Composited && len(l.Tiles) > 0 && len(l.CoverLayers) > 0 {
				layer = l
				return true
			}
		}
		return false
	}, "a composited document with the header as a cover layer")

	// The layer holds the header alone: opaque where the box is,
	// transparent under its (invisible) shadow.
	cl := layer.CoverLayers[0]
	s := int(layer.Scale)
	if s < 1 || cl.Rect.Min.Y != 0 || cl.Rect.Dy() < 60*s {
		t.Fatalf("cover layer rect %v: want the header's paint bounds, shadow included", cl.Rect)
	}
	if a := cl.Image.RGBAAt(cl.Image.Rect.Min.X+150*s, cl.Image.Rect.Min.Y+20*s); a.A != 255 {
		t.Fatalf("cover layer inside the header: %v, want opaque", a)
	}
	if a := cl.Image.RGBAAt(cl.Image.Rect.Min.X+150*s, cl.Image.Rect.Min.Y+50*s); a.A > 4 {
		t.Fatalf("cover layer under the shadow: %v, want all but transparent (the content is not part of the layer)", a)
	}
	for _, r := range layer.Covers {
		if r.Min.Y < 40*s && r.Dx() > 100*s {
			t.Fatalf("the header is still a rectangle copied from the frame: %v", r)
		}
	}

	px := func(x, y int) color.RGBA {
		host.Invalidate()
		host.Step()
		img := host.Snapshot()
		k := img.Bounds().Dx() / 300
		return img.RGBAAt(x*k, y*k+k/2)
	}
	want := func(i int) color.RGBA {
		var r, g, b uint8
		fmt.Sscanf(band(i), "#%02x%02x%02x", &r, &g, &b)
		return color.RGBA{R: r, G: g, B: b, A: 255}
	}
	near := func(a, b color.RGBA) bool {
		d := func(x, y uint8) bool { return x-y <= 3 || y-x <= 3 }
		return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
	}
	if got := px(150, 45); !near(got, want(0)) {
		t.Fatalf("before scrolling, under the header: %v, want band 0 %v", got, want(0))
	}

	release := make(chan struct{})
	blocked := make(chan struct{})
	h.Do(func(*qui.Window) { close(blocked); <-release })
	<-blocked
	defer close(release)
	// Five notches: 200px. Document y = 245 at window y = 45: band 4.
	host.DispatchTestEvent(qui.NewScrollEvent(150, 120, 0, -5, 0))
	if got := px(150, 20); !near(got, color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("the header while the host is ahead: %v, want white", got)
	}
	if got := px(150, 45); !near(got, want(4)) {
		t.Fatalf("under the header's shadow while the host is ahead: %v, want band 4 %v (band 0 %v = stale content copied with the header)",
			got, want(4), want(0))
	}
	if got := px(150, 120); !near(got, want(5)) {
		t.Fatalf("content while the host is ahead: %v, want band 5 %v", got, want(5))
	}
}
