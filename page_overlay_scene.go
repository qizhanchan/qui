package qui

import (
	"image"
	"math"
	"time"
	"unsafe"

	"github.com/qizhanchan/qui/internal/gfx"
)

// Overlay draws as data (q-browser RFC 0009).
//
// A page's compositor overlay draw (page_host_retained.go) is a function:
// the host's compositor thread calls it every refresh, and it places the
// bitmaps of an animated layer where the animation's curve puts them at
// that frame's time. A function cannot cross to a host in another process.
// An OverlayScene is the same draw as data — the bitmaps, where each layer
// shows, and its motion sampled over one period — which a transport can
// carry once; the host then moves the layer on its own for as long as the
// animation runs, with nothing sent per frame and no work in the page's
// process. This is what a browser's compositor does with a layer whose
// transform animates: the tiles are uploaded once, and a frame of the
// animation is a new transform. (Chromium by default samples the curve on
// the renderer's compositor thread — LayerTreeHostImpl::AnimateLayers — and
// submits quads every frame; its TreesInViz work moves the layer tree and
// its animations to the display compositor's process, cc/base/features.cc
// kTreeAnimationsInViz, which is where the compositor is here.)

// OverlayScene describes one overlay draw. Immutable once made: Draw may
// run on any thread.
type OverlayScene struct {
	Layers []SceneLayer
	// Covers are cut out of the layers: the frame draws them there, under
	// what paints over them. Page device pixels, as everything here.
	Covers []image.Rectangle
	// Masks are the masks layers are drawn through (SceneLayer.Mask).
	Masks []SceneMask
}

// SceneMask is a mask applied to layers as they are composited (RFC 0010):
// Pix is its coverage over Rect, one byte per pixel. Key (comparable) and
// Ver name the pixels for the host's texture cache, as a tile's do — a
// mask that changes every frame is a new Ver and one small upload, with
// nothing of the layers under it rasterized again.
type SceneMask struct {
	Key  any
	Ver  uint64
	Pix  *image.Alpha
	Rect image.Rectangle
}

// SceneLayer is one animated layer: bitmaps placed at At plus the
// motion's offset, shown inside Clip. Interest is what the bitmaps cover
// at offset zero.
type SceneLayer struct {
	Clip, Interest image.Rectangle
	Tiles          []SceneTile
	Motion         SceneMotion
	// Opacity multiplies the layer; 0 means 1 (RFC 0010: the layer's
	// bitmaps hold its content without it).
	Opacity float32
	// Mask is 1 + the index in OverlayScene.Masks of the mask the layer
	// is drawn through; 0 for none. The layer shows only inside it.
	Mask int
}

// SceneTile is one bitmap of a layer. Key (comparable) and Ver name its
// pixels for the host's texture cache.
type SceneTile struct {
	Key any
	Ver uint64
	Pix *image.RGBA
	At  image.Point
}

// SceneMotion is a layer's offset as a function of time: Samples at
// equal steps over one Period from Start (the first at Start, the last at
// the period's end), repeating; over Total in all (0: without end). Before
// Start the first sample holds, after Total the one reached then.
type SceneMotion struct {
	Start   time.Time
	Period  time.Duration
	Total   time.Duration
	Samples [][2]float32
}

// At is the offset at t.
func (m SceneMotion) At(t time.Time) (dx, dy float32) {
	n := len(m.Samples)
	if n == 0 {
		return 0, 0
	}
	if n == 1 || m.Period <= 0 {
		return m.Samples[0][0], m.Samples[0][1]
	}
	el := t.Sub(m.Start)
	if el < 0 {
		el = 0
	}
	if m.Total > 0 && el >= m.Total {
		el = m.Total - 1
	}
	f := float64(el%m.Period) / float64(m.Period) * float64(n-1)
	i := int(f)
	if i >= n-1 {
		return m.Samples[n-1][0], m.Samples[n-1][1]
	}
	a, b, k := m.Samples[i], m.Samples[i+1], float32(f-float64(i))
	return a[0] + (b[0]-a[0])*k, a[1] + (b[1]-a[1])*k
}

// SampleSceneMotion samples offset — a layer's offset at a time, false
// where it has none — into an SceneMotion: over one period from start,
// or over total when that is shorter. A motion that is a straight line
// over the period takes two samples; any other one per 8 ms, at most 2048.
// False when offset fails anywhere in the range.
func SampleSceneMotion(start time.Time, period, total time.Duration, offset func(time.Time) (dx, dy float32, ok bool)) (SceneMotion, bool) {
	m := SceneMotion{Start: start, Period: period, Total: total}
	if period <= 0 {
		return m, false
	}
	span := period
	if total > 0 && total < span {
		// Shorter than a period: the samples cover what plays.
		span, m.Period = total, total
	}
	// The end of the range belongs to the next iteration (a marquee jumps
	// back there): the last sample is the limit from before it.
	at := func(d time.Duration) (dx, dy float32, ok bool) {
		if d >= span {
			d = span - time.Microsecond
		}
		return offset(start.Add(d))
	}
	x0, y0, ok0 := at(0)
	x1, y1, ok1 := at(span)
	if !ok0 || !ok1 {
		return m, false
	}
	straight := true
	for i := 1; i < 8; i++ {
		x, y, ok := at(span * time.Duration(i) / 8)
		if !ok {
			return m, false
		}
		k := float32(i) / 8
		if math.Abs(float64(x-(x0+(x1-x0)*k))) > 0.02 || math.Abs(float64(y-(y0+(y1-y0)*k))) > 0.02 {
			straight = false
		}
	}
	if straight {
		m.Samples = [][2]float32{{x0, y0}, {x1, y1}}
		return m, true
	}
	n := int(span/(8*time.Millisecond)) + 1
	n = min(max(n, 16), 2048)
	m.Samples = make([][2]float32, n+1)
	for i := 0; i <= n; i++ {
		x, y, ok := at(span * time.Duration(i) / time.Duration(n))
		if !ok {
			return m, false
		}
		m.Samples[i] = [2]float32{x, y}
	}
	return m, true
}

// Draw is the scene's overlay draw: every bitmap at its layer's offset at
// the frame's time, cut to the layer's clip and around the covers.
func (sc *OverlayScene) Draw(c Compositor) {
	t := time.Now()
	if ft, ok := c.(FrameTimer); ok {
		t = ft.FrameTime()
	}
	for i := range sc.Layers {
		l := &sc.Layers[i]
		if l.Clip.Empty() {
			continue
		}
		dx, dy := l.Motion.At(t)
		clip := pixelRect(l.Clip)
		var fx PixelEffects
		ec, _ := c.(EffectCompositor)
		if l.Opacity > 0 && l.Opacity < 1 {
			fx.Opacity = l.Opacity
		}
		if l.Mask > 0 && l.Mask <= len(sc.Masks) {
			m := &sc.Masks[l.Mask-1]
			if ec == nil || m.Pix == nil || len(m.Pix.Pix) == 0 || m.Rect.Empty() {
				continue // the layer shows only through its mask
			}
			fx.MaskKey, fx.MaskVer = m.Key, m.Ver
			fx.MaskPix, fx.MaskStride = unsafe.Pointer(&m.Pix.Pix[0]), m.Pix.Stride
			fx.MaskW, fx.MaskH = m.Pix.Rect.Dx(), m.Pix.Rect.Dy()
			fx.MaskRect = pixelRect(m.Rect)
			clip = clip.Intersect(fx.MaskRect)
			if clip.W <= 0 || clip.H <= 0 {
				continue
			}
		}
		effects := ec != nil && (fx.Opacity != 0 || fx.MaskPix != nil)
		for _, tl := range l.Tiles {
			if tl.Pix == nil || len(tl.Pix.Pix) == 0 {
				continue
			}
			w, h := tl.Pix.Rect.Dx(), tl.Pix.Rect.Dy()
			r := gfx.Rect{X: float32(tl.At.X) + dx, Y: float32(tl.At.Y) + dy, W: float32(w), H: float32(h)}
			vis := r.Intersect(clip)
			if vis.W <= 0 || vis.H <= 0 {
				continue
			}
			parts := []gfx.Rect{vis}
			for _, cv := range sc.Covers {
				parts = subtractRect(parts, pixelRect(cv))
			}
			for _, part := range parts {
				src := gfx.Rect{X: part.X - r.X, Y: part.Y - r.Y, W: part.W, H: part.H}
				if effects {
					ec.DrawPixelsEffect(tl.Key, tl.Ver, unsafe.Pointer(&tl.Pix.Pix[0]), tl.Pix.Stride, w, h, false, src, part, fx)
					continue
				}
				c.DrawPixels(tl.Key, tl.Ver, unsafe.Pointer(&tl.Pix.Pix[0]), tl.Pix.Stride, w, h, false, src, part)
			}
		}
	}
}

// OverlayDescriber is implemented by the key of an overlay draw that can
// be described as data. DescribeOverlay returns the draw as it is now — the
// same pointer while nothing of it changed — or nil when it cannot be
// described. Page thread.
type OverlayDescriber interface {
	DescribeOverlay() *OverlayScene
}

// Limits on what a remote page may ask the host to draw as an overlay.
const (
	maxRemoteOverlayLayers  = 256
	maxRemoteOverlayMasks   = 8
	maxRemoteOverlayTiles   = 4096
	maxRemoteOverlaySamples = 4096
	maxRemoteOverlayEdge    = 1 << 14
)

// valid reports whether sc is something a remote page may ask the host to
// draw: bounded counts, bitmaps of a sane size with their own pixels,
// finite offsets.
func (sc *OverlayScene) valid() bool {
	if sc == nil || len(sc.Layers) > maxRemoteOverlayLayers || len(sc.Covers) > 256 || len(sc.Masks) > maxRemoteOverlayMasks {
		return false
	}
	for i := range sc.Masks {
		m := &sc.Masks[i]
		if m.Pix == nil || m.Key == nil {
			return false
		}
		b := m.Pix.Bounds()
		if b.Min != (image.Point{}) || b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxRemoteOverlayEdge || b.Dy() > maxRemoteOverlayEdge ||
			m.Pix.Stride != b.Dx() || len(m.Pix.Pix) < b.Dx()*b.Dy() || m.Rect.Empty() ||
			m.Rect.Dx() > maxRemoteOverlayEdge || m.Rect.Dy() > maxRemoteOverlayEdge {
			return false
		}
	}
	tiles := 0
	for i := range sc.Layers {
		l := &sc.Layers[i]
		tiles += len(l.Tiles)
		m := l.Motion
		if l.Mask < 0 || l.Mask > len(sc.Masks) || l.Opacity < 0 || l.Opacity > 1 || math.IsNaN(float64(l.Opacity)) {
			return false
		}
		if tiles > maxRemoteOverlayTiles || len(m.Samples) == 0 || len(m.Samples) > maxRemoteOverlaySamples || m.Period < 0 || m.Total < 0 {
			return false
		}
		for _, s := range m.Samples {
			for _, v := range s {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v > 1<<24 || v < -(1<<24) {
					return false
				}
			}
		}
		for _, t := range l.Tiles {
			if t.Pix == nil || t.Key == nil {
				return false
			}
			b := t.Pix.Bounds()
			if b.Min != (image.Point{}) || b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxRemoteOverlayEdge || b.Dy() > maxRemoteOverlayEdge ||
				t.Pix.Stride != b.Dx()*4 || len(t.Pix.Pix) < b.Dx()*b.Dy()*4 {
				return false
			}
		}
	}
	return true
}
