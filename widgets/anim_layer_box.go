package widgets

import (
	"fmt"
	"image"
	"math"
	"os"
	"slices"

	. "github.com/qizhanchan/qui"
)

// Layers inside fixed / sticky boxes, with effects (RFC 0010).
//
// A fixed or sticky box is painted into the frame, not into the content
// cache, so an animated layer inside one could not be drawn over the cache
// like the others (anim_layer.go) — a video site's scrolling comments sit
// in a sticky column, each with an opacity, under a mask that changes
// every video frame. They are composited as overlay layers all the same,
// when the frame leaves the content to its host (scroll_hole.go): the host
// draws the content, then the overlay, then the frame's pixels of the
// fixed / sticky boxes over it (PageView.overlaid) — so whatever the box
// paints after the layer is above it without the overlay being cut. What
// the box paints BEFORE the layer in the layer's area (gpuLayerSet.under)
// is taken out of the boxes' rectangles the host draws again above the
// overlay (ScrollLayerFrame.Covers): there the host leaves the frame's
// pixels under the overlay, as a compositor paints what lies under a layer
// into a layer below it. Where something is painted both before and after
// the layers, the rectangle stays above (the earlier paint shows over the
// layer there). Nothing of a layer is ever painted into the frame: it
// moves on the host without the page repainting, so a part the frame
// painted would be stale the next frame — a comment cut in two at the
// edge of such a part. Elsewhere under the layer is only the content — or
// a video, which is drawn under the frame.
//
// The layer's own opacity and an ancestor's mask are not painted into its
// bitmaps: the compositor applies them (PixelEffects). A new mask is then
// a new mask bitmap and nothing else.

// boxLayersOff (QUI_BOX_LAYERS=0) leaves layers inside fixed / sticky
// boxes to their boxes, to bisect.
var boxLayersOff = os.Getenv("QUI_BOX_LAYERS") == "0"

// boxLayers lists the animated layers inside the cover boxes that can be
// composited as overlay layers. Each moves by a curve of time: the host
// runs the overlay. canvas is the frame's.
func (s *ScrollView) boxLayers(canvas Canvas) (layers []cacheLayer, under []Rect) {
	win := s.Window()
	animLayers, staticLayers := animLayersOf(win, false), staticLayersOf(win, false)
	if len(animLayers)+len(staticLayers) == 0 || s.Content == nil || len(s.vpBoxes) == 0 {
		return nil, nil
	}
	cands := make([]*Box, 0, len(animLayers)+len(staticLayers))
	for b := range animLayers {
		cands = append(cands, b)
	}
	for b := range staticLayers {
		if _, dup := animLayers[b]; !dup {
			cands = append(cands, b)
		}
	}
	byBox := map[Widget][]cacheLayer{}
	for _, b := range cands {
		self := b.Self()
		if b.Window() != win || isWidgetHiddenOrCollapsed(self) || slices.Contains(s.vpBoxes, self) {
			continue
		}
		p, ok := s.boxPath(self)
		if !ok {
			if debugGPULayers && p.inBox != nil {
				gpuLayerFallback("a layer inside a fixed / sticky box: its path there transforms, clips to a shape or applies an effect: " + describeForDebug(self))
			}
			continue
		}
		if b.compCurve == nil {
			if debugGPULayers {
				gpuLayerFallback("a layer inside a fixed / sticky box has no compositor curve: " + describeForDebug(self))
			}
			continue
		}
		if !b.animLayer && p.mask == nil {
			// A layer that stands still gains from compositing only what a
			// changing mask over it would cost the frame.
			continue
		}
		if b.Filter != nil || b.ClipPath != nil || b.Mask != nil || b.BackdropFilter != nil || b.BlendMode != BlendSrcOver {
			if debugGPULayers {
				gpuLayerFallback("a layer inside a fixed / sticky box has an effect of its own: " + describeForDebug(self))
			}
			continue
		}
		byBox[p.inBox] = append(byBox[p.inBox], cacheLayer{box: b, toContent: p.toContent, clip: p.clip, path: p.path,
			inBox: p.inBox, mask: p.mask, maskOff: p.maskOff})
	}
	var out []cacheLayer
	for box, ls := range byBox {
		slices.SortFunc(ls, func(a, b cacheLayer) int { return slices.Compare(a.path, b.path) })
		if u, ok := s.paintedUnder(canvas, box, ls); ok {
			out = append(out, ls...)
			under = append(under, u...)
		}
	}
	slices.SortFunc(out, func(a, b cacheLayer) int { return slices.Compare(a.path, b.path) })
	return out, under
}

// opCounts is how many draws of each kind a recording holds.
type opCounts struct {
	clears, fills, rounds, strokes, texts, images, vectors, lines, polys, shadows, paths int
}

func countOps(rc *RecordingCanvas) opCounts {
	return opCounts{len(rc.ClearRects), len(rc.Fills), len(rc.Rounds), len(rc.Strokes), len(rc.Texts), len(rc.Images),
		len(rc.Vectors), len(rc.Lines), len(rc.Polylines), len(rc.Shadows), len(rc.Paths)}
}

// paintedBetween lists where the recording painted between two counts, and
// where it cleared.
func paintedBetween(rc *RecordingCanvas, a, b opCounts) (painted, cleared []Rect) {
	painted = append(painted, rc.Fills[a.fills:b.fills]...)
	painted = append(painted, rc.Strokes[a.strokes:b.strokes]...)
	painted = append(painted, rc.Texts[a.texts:b.texts]...)
	painted = append(painted, rc.Images[a.images:b.images]...)
	painted = append(painted, rc.Vectors[a.vectors:b.vectors]...)
	for _, r := range rc.Rounds[a.rounds:b.rounds] {
		painted = append(painted, r.Rect)
	}
	for _, r := range rc.Shadows[a.shadows:b.shadows] {
		painted = append(painted, r.Rect)
	}
	for _, r := range rc.Paths[a.paths:b.paths] {
		painted = append(painted, r.Rect)
	}
	if b.lines > a.lines || b.polys > a.polys {
		// No rectangle recorded for these: somewhere in the clip.
		painted = append(painted, rc.ClipBounds())
	}
	return painted, rc.ClearRects[a.clears:b.clears]
}

// underPad grows what is painted under the layers (logical pixels): a
// recording has a text's rectangle, not its shadow's halo.
const underPad = 6

// paintedUnder lists where box paints before the first of layers in the
// area they can show in, and nothing after them, content space (see the
// note at the top) — false when there is no such area. It notes on each layer's mask box whether the frame paints
// anything of its subtree other than the layers (gpuMask.frameless).
func (s *ScrollView) paintedUnder(canvas Canvas, box Widget, layers []cacheLayer) ([]Rect, bool) {
	win := s.Window()
	isLayer := make(map[Widget]bool, len(layers))
	var area Rect
	var masks []*Box
	for i, l := range layers {
		isLayer[l.box.Self()] = true
		// The host moves the layer by its curve anywhere inside its clip,
		// with no repaint here: all of that is its area.
		a := l.clip
		if a.IsEmpty() {
			a = layerArea(l)
		}
		if i == 0 {
			area = a
		} else {
			area = area.Union(a)
		}
		if l.mask != nil && !slices.Contains(masks, l.mask) {
			masks = append(masks, l.mask)
		}
	}
	if area.IsEmpty() {
		return nil, false
	}
	// What a mask box paints besides the layers is looked for in all of the
	// box, not only where the layers are.
	look := area
	for _, l := range layers {
		if l.mask != nil {
			b := l.mask.Bounds()
			look = look.Union(Rect{X: b.X + l.maskOff.X, Y: b.Y + l.maskOff.Y, W: b.W, H: b.H})
		}
	}
	for _, m := range masks {
		mc := m.maskCompState()
		mc.framePaints, mc.probing, mc.painted = false, true, mc.painted[:0]
	}
	defer func() {
		for _, m := range masks {
			m.maskComp.probing = false
		}
	}()
	// The box as the frame paints it, in content space, with what each
	// widget draws told apart by when it started.
	type event struct {
		w  Widget
		at opCounts
	}
	var events []event
	rc := &RecordingCanvas{}
	rc.ClipRect(look)
	// A video in the box leaves a hole for its picture on the frame's
	// canvas: it must see one that takes its draw the same way.
	// (The frame's canvas is a page window's here: a hole frame.)
	_ = canvas
	cc := underProbeCanvas{RecordingCanvas: rc}
	restore := win.TraceDraws(func(w Widget) { events = append(events, event{w, countOps(rc)}) })
	box.Draw(cc)
	restore()
	end := countOps(rc)
	inLayer := func(w Widget) bool { return isLayer[w] || coveredBy(isLayer, w) }
	var dirty, over []Rect
	seenLayer := false
	for i, ev := range events {
		next := end
		if i+1 < len(events) {
			next = events[i+1].at
		}
		if inLayer(ev.w) {
			seenLayer = true
			continue
		}
		painted, cleared := paintedBetween(rc, ev.at, next)
		if len(painted) > 0 {
			// Painted by the frame: under a layer's mask box, that box
			// still has something of its own to draw.
			for _, m := range masks {
				if ev.w == m.Self() || isWidgetAncestor(m.Self(), ev.w) {
					m.maskComp.framePaints = true
					m.maskComp.painted = append(m.maskComp.painted, painted...)
				}
			}
		}
		for _, r := range painted {
			if r = r.Intersect(area); !r.IsEmpty() {
				if seenLayer {
					over = append(over, r)
				} else {
					dirty = append(dirty, r)
				}
			}
		}
		if seenLayer {
			continue
		}
		// A hole punched after them (a video's) takes them away again.
		for _, c := range cleared {
			var left []Rect
			for _, r := range dirty {
				left = append(left, rectMinus(r, c)...)
			}
			dirty = left
		}
	}
	// (No layer drew at all: everything painted there counts.)
	pad := func(r Rect) Rect {
		return Rect{X: r.X - underPad, Y: r.Y - underPad, W: r.W + 2*underPad, H: r.H + 2*underPad}.Intersect(area)
	}
	for i, r := range dirty {
		dirty[i] = pad(r)
	}
	// Painted after the layers too: those parts stay above the overlay.
	for _, o := range over {
		o = pad(o)
		var left []Rect
		for _, r := range dirty {
			left = append(left, rectMinus(r, o)...)
		}
		dirty = left
	}
	return dirty, true
}

// underProbeCanvas is the recording paintedUnder draws a box into: a
// video in the box leaves a hole for its picture on the frame's canvas,
// and must find here a canvas that takes its draw the same way.
type underProbeCanvas struct{ *RecordingCanvas }

func (underProbeCanvas) QueueRetainedDraw(any, Rect, func(Compositor))            {}
func (underProbeCanvas) QueueCrossThreadRetainedDraw(any, Rect, func(Compositor)) {}
func (underProbeCanvas) QueueVideoSurface(any, Rect, Rect, Rect, uint64)          {}

// disjoint merges rectangles that overlap until none do.
func disjoint(rs []image.Rectangle) []image.Rectangle {
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(rs) && !merged; i++ {
			for j := i + 1; j < len(rs); j++ {
				if rs[i].Overlaps(rs[j]) {
					rs[i] = rs[i].Union(rs[j])
					rs = slices.Delete(rs, j, j+1)
					merged = true
					break
				}
			}
		}
	}
	return rs
}

// imageRectsMinus is every rectangle of rs less hole, as disjoint
// rectangles.
func imageRectsMinus(rs []image.Rectangle, hole image.Rectangle) []image.Rectangle {
	var out []image.Rectangle
	for _, r := range rs {
		in := r.Intersect(hole)
		if in.Empty() {
			out = append(out, r)
			continue
		}
		if in.Min.Y > r.Min.Y {
			out = append(out, image.Rect(r.Min.X, r.Min.Y, r.Max.X, in.Min.Y))
		}
		if in.Max.Y < r.Max.Y {
			out = append(out, image.Rect(r.Min.X, in.Max.Y, r.Max.X, r.Max.Y))
		}
		if in.Min.X > r.Min.X {
			out = append(out, image.Rect(r.Min.X, in.Min.Y, in.Min.X, in.Max.Y))
		}
		if in.Max.X < r.Max.X {
			out = append(out, image.Rect(in.Max.X, in.Min.Y, r.Max.X, in.Max.Y))
		}
	}
	return out
}

// rectMinus is r less hole, as disjoint rectangles; slivers under half a
// pixel (the two were rounded apart) are dropped.
func rectMinus(r, hole Rect) []Rect {
	in := r.Intersect(hole)
	if in.IsEmpty() {
		return []Rect{r}
	}
	var out []Rect
	add := func(p Rect) {
		if p.W >= 0.5 && p.H >= 0.5 {
			out = append(out, p)
		}
	}
	add(Rect{X: r.X, Y: r.Y, W: r.W, H: in.Y - r.Y})
	add(Rect{X: r.X, Y: in.Y + in.H, W: r.W, H: r.Y + r.H - in.Y - in.H})
	add(Rect{X: r.X, Y: in.Y, W: in.X - r.X, H: in.H})
	add(Rect{X: in.X + in.W, Y: in.Y, W: r.X + r.W - in.X - in.W, H: in.H})
	return out
}

// describeForDebug names a widget in a log line: by its own description
// when it has one (an HTML element: tag, id, classes), with its ancestors'.
func describeForDebug(w Widget) string {
	var parts []string
	for cur := w; cur != nil && len(parts) < 4; cur = cur.Parent() {
		if d, ok := cur.(interface{ DebugLabel() string }); ok {
			parts = append(parts, d.DebugLabel())
		} else {
			parts = append(parts, fmt.Sprintf("%T", cur))
		}
	}
	slices.Reverse(parts)
	return fmt.Sprint(parts)
}

func firstRect(rs []Rect) Rect {
	if len(rs) == 0 {
		return Rect{}
	}
	return rs[0]
}

// gpuMaskKey names a box's mask bitmap to the compositor.
type gpuMaskKey struct{ _ byte }

// boxMaskComp is a box's state as a mask the compositor applies.
type boxMaskComp struct {
	gm          *gpuMask   // the bitmap in the current layer set
	key         gpuMaskKey // its texture's key, for as long as the box lives
	gen         uint64     // bumped by MaskChanged
	framePaints bool       // the frame paints something of the subtree besides the layers
	painted     []Rect     // where, content space (as of the last look)
	probing     bool       // drawn to find what it paints: the mask itself is left out
}

func (b *Box) maskCompState() *boxMaskComp {
	if b.maskComp == nil {
		b.maskComp = &boxMaskComp{}
	}
	return b.maskComp
}

// gpuMask is a mask the compositor applies to layers: the coverage a
// box's Mask paints, as a bitmap of the box's visible device rectangle.
type gpuMask struct {
	set  *gpuLayerSet
	box  *Box
	rect image.Rectangle // device pixels
	// toBitmap maps the box's own space onto the bitmap.
	toBitmap Matrix
	img      *image.Alpha
	ver      uint64
	gen      uint64 // the box's maskGen the bitmap was painted at
	// frameless: the frame paints nothing of the box's subtree — every
	// part of it that paints is one of the layers. The box is then not
	// drawn into the frame at all, and a new mask repaints nothing.
	frameless bool
	// parts: the frame paints something of the subtree besides the layers
	// only there (physical pixels, disjoint; partsWin: window
	// coordinates) — a comment that stands still among the scrolling
	// ones. The box is drawn into the frame there alone, and a new mask
	// repaints those. Nil with frameless false: all of the box is drawn.
	parts    []image.Rectangle
	partsWin []Rect
	// cut: where the frame draws the box at all (finishCuts).
	cut []image.Rectangle
}

var gpuMaskVersions uint64

// maskBitmapScale caps the resolution of a compositor mask's bitmap at one
// pixel per CSS pixel: the compositor stretches it over gm.rect (device
// pixels) with bilinear filtering. Deliberately unlike cc, which rasters a
// mask layer at the device scale: a video page's mask is a new picture
// every video frame — Bilibili's is a silhouette traced at 320×180 — and
// at 2× it was a quarter of the renderer's time for no detail the source
// has; the cost is a softer edge, half a CSS pixel.
const maskBitmapScale = 1.0

// render paints the box's mask into a new bitmap: gm.rect's size, or
// coarser on a high-density display (maskBitmapScale).
func (gm *gpuMask) render() {
	b := gm.box
	if b.Mask == nil || gm.rect.Empty() {
		gm.img = nil
		return
	}
	w, h := gm.rect.Dx(), gm.rect.Dy()
	toBitmap := gm.toBitmap
	if dev := gm.toBitmap.A; dev > maskBitmapScale*1.25 {
		k := maskBitmapScale / dev
		bw, bh := int(math.Ceil(float64(float32(w)*k))), int(math.Ceil(float64(float32(h)*k)))
		if bw < 1 || bh < 1 {
			bw, bh = w, h
		}
		toBitmap = ScaleMatrix(float32(bw)/float32(w), float32(bh)/float32(h)).Concat(toBitmap)
		w, h = bw, bh
	}
	tmp := GetPooledRGBA(image.Rect(0, 0, w, h), true)
	c := NewImageCanvas(tmp)
	c.Concat(toBitmap)
	b.Mask(c, b.Bounds())
	a := image.NewAlpha(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		src := tmp.Pix[y*tmp.Stride : y*tmp.Stride+w*4]
		dst := a.Pix[y*a.Stride : y*a.Stride+w]
		for x := range dst {
			dst[x] = src[x*4+3]
		}
	}
	PutPooledRGBA(tmp)
	if debugGPULayers {
		gpuDbgMu.Lock()
		gpuDbg.maskRenders++
		gpuDbgMu.Unlock()
	}
	gpuMaskVersions++
	gm.img, gm.ver, gm.gen = a, gpuMaskVersions, b.maskComp.gen
}

// maskFor returns the set's mask of l's mask box, rendered, making it on
// first use; nil when the box's mask cannot be a bitmap here.
func (set *gpuLayerSet) maskFor(l cacheLayer, contentToDev Matrix) *gpuMask {
	for _, gm := range set.masks {
		if gm.box == l.mask {
			return gm
		}
	}
	b := l.mask
	// The box's bounds in content space, then on the device.
	toDev := contentToDev.Concat(TranslateMatrix(l.maskOff.X, l.maskOff.Y))
	if toDev.B != 0 || toDev.C != 0 || toDev.A <= 0 || toDev.D <= 0 {
		return nil
	}
	d := toDev.TransformRect(b.Bounds())
	rect := image.Rect(int(math.Floor(float64(d.X))), int(math.Floor(float64(d.Y))),
		int(math.Ceil(float64(d.X+d.W))), int(math.Ceil(float64(d.Y+d.H))))
	if rect.Empty() || rect.Dx() > 1<<13 || rect.Dy() > 1<<13 {
		return nil
	}
	mc := b.maskCompState()
	gm := &gpuMask{set: set, box: b, rect: rect, frameless: !mc.framePaints,
		toBitmap: TranslateMatrix(float32(-rect.Min.X), float32(-rect.Min.Y)).Concat(toDev)}
	if mc.framePaints {
		// Where the frame paints through the mask, when that is a small
		// part of the box.
		sum := 0
		for _, r := range mc.painted {
			d := contentToDev.TransformRect(Rect{X: r.X - underPad, Y: r.Y - underPad, W: r.W + 2*underPad, H: r.H + 2*underPad})
			p := image.Rect(int(math.Floor(float64(d.X))), int(math.Floor(float64(d.Y))),
				int(math.Ceil(float64(d.X+d.W))), int(math.Ceil(float64(d.Y+d.H)))).Intersect(rect)
			if !p.Empty() {
				gm.parts = append(gm.parts, p)
			}
		}
		gm.parts = disjoint(gm.parts)
		for _, p := range gm.parts {
			sum += p.Dx() * p.Dy()
		}
		if len(gm.parts) == 0 || sum*2 > rect.Dx()*rect.Dy() {
			gm.parts = nil
		}
	}
	// The set this one replaces painted the same mask at the same place:
	// its bitmap, and the texture made of it, stand.
	if old := mc.gm; old != nil && old.img != nil && old.gen == mc.gen && old.rect == rect && old.toBitmap == gm.toBitmap {
		gm.img, gm.ver, gm.gen = old.img, old.ver, old.gen
	} else {
		gm.render()
	}
	if gm.img == nil {
		return nil
	}
	set.masks = append(set.masks, gm)
	return gm
}

// MaskChanged tells the box its Mask is a new one. True when the
// compositor applies the mask and the frame holds nothing painted through
// it: the new mask is on its way to the compositor and nothing needs to be
// repainted. False: the caller invalidates the box as for any change of
// how it paints.
func (b *Box) MaskChanged() bool {
	mc := b.maskComp
	if mc == nil {
		return false // never composited
	}
	mc.gen++
	gm := mc.gm
	if gm == nil || gm.set.s.gpuSet != gm.set {
		return false
	}
	if b.Mask == nil {
		// No mask any more: the layers are captured again without one.
		gm.set.requestRepaint()
		return false
	}
	gm.render()
	gm.set.publish()
	if win := gm.set.win; win != nil {
		win.RequestGPURedraw()
		// Where the frame paints the layers itself, or something else of
		// the box, it paints through the mask.
		for _, r := range gm.partsWin {
			win.InvalidateCompositeRect(r)
		}
	}
	return gm.frameless || gm.parts != nil
}

// frameCut is how the frame paints b when the compositor shows it: b is a
// layer inside a fixed / sticky box (not at all), or the mask box of such
// layers. skip: not at all. parts (b's parent space): only there — where
// the mask box paints something besides its layers. Neither: as usual.
func (b *Box) frameCut(canvas Canvas) (skip bool, parts []Rect) {
	var set *gpuLayerSet
	var cut []image.Rectangle
	if gl := b.gpuLayer; gl != nil && gl.inBox != nil && gl.set.s.gpuSet == gl.set {
		set = gl.set
	} else if mc := b.maskComp; mc != nil && mc.gm != nil && mc.gm.set.s.gpuSet == mc.gm.set && (mc.gm.frameless || mc.gm.parts != nil) {
		set = mc.gm.set
		cut = mc.gm.cut
	}
	if set == nil {
		return false, nil
	}
	if ic, ok := canvas.(ImmediateCanvas); !ok || !ic.RastersImmediately() {
		return false, nil
	}
	if len(cut) == 0 {
		return true, nil
	}
	m := canvas.CurrentMatrix()
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return false, nil
	}
	var clip Rect
	if ca, ok := canvas.(ClipAware); ok {
		clip = ca.ClipBoundsLogical()
	}
	for _, u := range cut {
		r := Rect{X: (float32(u.Min.X) - m.TX) / m.A, Y: (float32(u.Min.Y) - m.TY) / m.D, W: float32(u.Dx()) / m.A, H: float32(u.Dy()) / m.D}
		if !clip.IsEmpty() {
			if r.Intersect(clip) == clip {
				return false, nil // all that is being painted is inside one
			}
			r = r.Intersect(clip)
		}
		if !r.IsEmpty() {
			parts = append(parts, r)
		}
	}
	return len(parts) == 0, parts
}

// finishCuts settles where the frame draws each mask box: its own parts,
// disjoint.
func (set *gpuLayerSet) finishCuts() {
	for _, gm := range set.masks {
		gm.cut = nil
		if !gm.frameless && gm.parts == nil {
			continue // drawn whole
		}
		gm.cut = disjoint(slices.Clone(gm.parts))
		gm.partsWin = gm.partsWin[:0]
		for _, p := range gm.parts {
			gm.partsWin = append(gm.partsWin, set.toWindow(p))
		}
	}
}
