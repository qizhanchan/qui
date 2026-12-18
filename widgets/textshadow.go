package widgets

import (
	"image"
	"log"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	. "github.com/qizhanchan/qui"
)

// CSS text-shadow: each layer repaints the text in the shadow color, offset
// by (X, Y) and blurred by Blur (the CSS blur radius; the Gaussian's σ is
// half of it), behind the text. Layers listed first paint on top, so they
// are drawn last-to-first. Spread does not apply to text shadows.

// textShadowExtent is how far the shadows can reach past the text box.
func textShadowExtent(shadows []ShadowStyle) (left, top, right, bottom float32) {
	for _, sh := range shadows {
		halo := sh.Blur * 1.5 // 3σ with σ = blur/2
		left = max(left, halo-sh.X)
		right = max(right, halo+sh.X)
		top = max(top, halo-sh.Y)
		bottom = max(bottom, halo+sh.Y)
	}
	return
}

// textShadowBounds grows r by the shadows' reach.
func textShadowBounds(r Rect, shadows []ShadowStyle) Rect {
	if len(shadows) == 0 || r.IsEmpty() {
		return r
	}
	l, t, rt, b := textShadowExtent(shadows)
	return Rect{X: r.X - l, Y: r.Y - t, W: r.W + l + rt, H: r.H + t + b}
}

// tintColorFilter paints every source pixel in c, keeping the source's
// coverage: the shadow silhouette of whatever the layer holds.
func tintColorFilter(c Color) MatrixColorFilter {
	return MatrixColorFilter{M: [20]float32{
		0, 0, 0, 0, c.R,
		0, 0, 0, 0, c.G,
		0, 0, 0, 0, c.B,
		0, 0, 0, c.A, 0,
	}}
}

// drawTextShadowLayer paints one shadow pass: draw paints the text at its
// normal position; it lands offset by the shadow and, when tint is set,
// recolored to the shadow color through a layer (callers that draw the
// text in the shadow color themselves pass tint=false). area is the text's
// own paint extent, before the offset.
func drawTextShadowLayer(canvas Canvas, sh ShadowStyle, area Rect, tint bool, draw func(Canvas)) {
	if sh.Color.A <= 0 {
		return
	}
	depth := canvas.Save()
	defer canvas.RestoreTo(depth)
	canvas.Translate(sh.X, sh.Y)
	var p Paint
	layer := false
	if tint {
		p.ColorFilter = tintColorFilter(sh.Color)
		layer = true
	}
	if sh.Blur > 0 {
		p.ImageFilter = BlurImageFilter{Radius: sh.Blur / 2 * canvasScale(canvas)}
		layer = true
	}
	if layer {
		halo := sh.Blur * 1.5
		canvas.SaveLayer(Rect{X: area.X - halo, Y: area.Y - halo, W: area.W + 2*halo, H: area.H + 2*halo}, p)
	}
	draw(canvas)
}

// drawTextShadows paints every shadow layer of a text drawn by draw.
func drawTextShadows(canvas Canvas, shadows []ShadowStyle, area Rect, draw func(Canvas)) {
	for i := len(shadows) - 1; i >= 0; i-- {
		drawTextShadowLayer(canvas, shadows[i], area, true, draw)
	}
}

// Blurred text shadows, kept. A blurred shadow pass is the text painted
// into an offscreen layer and blurred: a few hundred microseconds for a
// line of text, every time the text is painted. Text that is painted often
// without changing — a caption over a video, forty bullet comments with
// four shadows each sliding over one another, anything inside a box that
// is painted straight into the frame on every damage near it — paid it on
// every frame (Bilibili: 1,600 blurred layers a second). The pass is kept
// as a bitmap instead, as the glyph masks under it are, and drawn again
// while the text, its shadow and its device scale stay the same (Chromium
// keeps such text in its layer's tiles; this is the part of that a paint
// straight into the frame can have).

// textShadowRaster is one blurred shadow pass of a text, as a bitmap.
type textShadowRaster struct {
	key textShadowKey
	img *image.RGBA
}

type textShadowKey struct {
	lines  unsafe.Pointer // the layout's lines: new for every new layout
	nlines int
	sig    uint64 // the pass's colors
	sh     ShadowStyle
	area   Rect
	a, d   float32 // device scale
	fx, fy int8    // sub-pixel phase of the layer's origin, in quarters
	w, h   int
}

// textShadowCacheOff (QUI_TEXT_SHADOW_CACHE=0) paints every pass anew, to
// bisect.
var textShadowCacheOff = os.Getenv("QUI_TEXT_SHADOW_CACHE") == "0"

// textShadowCacheMax bounds one kept pass, in device pixels.
const textShadowCacheMax = 1 << 20

// drawTextShadowKept is drawTextShadowLayer through *slot: the pass is
// drawn from the bitmap kept there when lines, sig, sh, area and the
// canvas's scale and sub-pixel phase are those it was made for, and made
// (and kept) otherwise. Only blurred passes are kept: an unblurred one is
// the text's own glyph masks again.
func drawTextShadowKept(canvas Canvas, slot **textShadowRaster, lines unsafe.Pointer, nlines int, sig uint64, sh ShadowStyle, area Rect, tint bool, draw func(Canvas)) {
	m := canvas.CurrentMatrix()
	if textShadowCacheOff || sh.Blur <= 0 || sh.Color.A <= 0 || m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		drawTextShadowLayer(canvas, sh, area, tint, draw)
		return
	}
	halo := sh.Blur*1.5 + 1
	dr := m.TransformRect(Rect{X: area.X + sh.X - halo, Y: area.Y + sh.Y - halo, W: area.W + 2*halo, H: area.H + 2*halo})
	x0, y0 := math.Floor(float64(dr.X)), math.Floor(float64(dr.Y))
	// The phase the bitmap is made at: the layer's origin to a quarter of a
	// device pixel (a blurred shadow shows no less).
	fx, fy := int8(math.Floor((float64(dr.X)-x0)*4)), int8(math.Floor((float64(dr.Y)-y0)*4))
	w := int(math.Ceil(float64(dr.X+dr.W)-x0)) + 1
	h := int(math.Ceil(float64(dr.Y+dr.H)-y0)) + 1
	if w <= 0 || h <= 0 || w*h > textShadowCacheMax {
		drawTextShadowLayer(canvas, sh, area, tint, draw)
		return
	}
	key := textShadowKey{lines: lines, nlines: nlines, sig: sig, sh: sh, area: area, a: m.A, d: m.D, fx: fx, fy: fy, w: w, h: h}
	sr := *slot
	if sr == nil || sr.key != key {
		// A bitmap is made — and the kept one replaced — only by a paint
		// straight into the frame. A recording (a tile's picture, a layer's
		// child, a cover box recorded for its geometry) may never be played
		// back, and is made at whatever phase its content has then: bullet
		// comments recorded mid-flight made four bitmaps each per recording
		// and threw away the ones the frame was drawing from. There the pass
		// is recorded as the layer it is.
		if ic, ok := canvas.(ImmediateCanvas); !ok || !ic.RastersImmediately() {
			drawTextShadowLayer(canvas, sh, area, tint, draw)
			return
		}
		if textShadowDebug {
			noteTextShadowMiss(sr, key)
		}
		cc, rec := NewPictureCanvas(image.Rect(0, 0, w, h))
		// The text at its place in the frame, moved to the bitmap's origin
		// and to the phase the key names.
		cc.Translate(float32(fx)/4-(dr.X-float32(x0)), float32(fy)/4-(dr.Y-float32(y0)))
		cc.Translate(-float32(x0), -float32(y0))
		cc.Concat(m)
		drawTextShadowLayer(cc, sh, area, tint, draw)
		sr = &textShadowRaster{key: key, img: rec.Finish().Rasterize(image.Rect(0, 0, w, h))}
		*slot = sr
		textShadowRastersMade.Add(1)
	}
	if sr.img == nil {
		return
	}
	canvas.DrawImage(sr.img, Rect{
		X: (float32(x0) - m.TX) / m.A, Y: (float32(y0) - m.TY) / m.D,
		W: float32(w) / m.A, H: float32(h) / m.D,
	})
}

// shadowSig mixes v into a pass's signature (FNV-1a).
func shadowSig(sig uint64, v float32) uint64 {
	return (sig ^ uint64(math.Float32bits(v))) * 1099511628211
}

var textShadowRastersMade atomic.Int64

// TextShadowRastersMadeForTest counts the shadow bitmaps made so far.
func TextShadowRastersMadeForTest() int64 { return textShadowRastersMade.Load() }

// SetTextShadowCacheForTest switches the kept shadow passes on or off.
func SetTextShadowCacheForTest(on bool) { textShadowCacheOff = !on }

// textShadowDebug (QUI_DEBUG_TEXT_SHADOW=1) logs, once a second, how many
// shadow bitmaps were made and which part of their key had changed.
var textShadowDebug = os.Getenv("QUI_DEBUG_TEXT_SHADOW") == "1"

var textShadowMiss struct {
	sync.Mutex
	at      time.Time
	reasons map[string]int
}

func noteTextShadowMiss(old *textShadowRaster, key textShadowKey) {
	why := "new"
	if old != nil {
		o := old.key
		switch {
		case o.lines != key.lines || o.nlines != key.nlines:
			why = "layout"
		case o.sig != key.sig:
			why = "colors"
		case o.sh != key.sh:
			why = "shadow"
		case o.area != key.area:
			why = "area"
		case o.a != key.a || o.d != key.d:
			why = "scale"
		case o.fx != key.fx || o.fy != key.fy:
			why = "phase"
		default:
			why = "size"
		}
	}
	textShadowMiss.Lock()
	defer textShadowMiss.Unlock()
	if textShadowMiss.reasons == nil {
		textShadowMiss.reasons, textShadowMiss.at = map[string]int{}, time.Now()
	}
	textShadowMiss.reasons[why]++
	if time.Since(textShadowMiss.at) >= time.Second {
		log.Printf("qui/text-shadow: bitmaps made in %.1fs: %v", time.Since(textShadowMiss.at).Seconds(), textShadowMiss.reasons)
		textShadowMiss.reasons = nil
	}
}
