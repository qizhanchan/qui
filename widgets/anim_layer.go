package widgets

import (
	"fmt"
	"image"
	"math"
	"os"
	"slices"
	"time"

	. "github.com/qizhanchan/qui"
)

// Animated layers: a box whose transform animates (a CSS marquee sliding
// a row of photos) is drawn over a ScrollView's content cache instead of
// into it, the way a browser composites it as its own layer:
//
//   - the content cache holds what is under the box, so a frame of the
//     animation copies that back instead of re-rendering it (the box's
//     damage is composite-only, see CompositeLayerActive);
//   - the box's in-flow children are kept as device-pixel bitmaps and the
//     box's translation is snapped to whole device pixels, so moving the
//     row is a copy of a few bitmaps, not a re-raster of every photo.
//
// The box must paint as if alone: nothing between it and the content may
// transform it or apply an effect, rectangular overflow clips are applied
// over it, and no later sibling (of it or an ancestor) may overlap the
// area it can paint in. Otherwise it stays an ordinary box.

// animLayers are the boxes of a window marked with SetAnimatedLayer, kept
// per window: page windows paint on threads of their own.
type animLayersKey struct{}

func animLayersOf(w *Window, create bool) map[*Box]struct{} {
	if w == nil {
		return nil
	}
	m, _ := w.LocalValue(animLayersKey{}).(map[*Box]struct{})
	if m == nil && create {
		m = map[*Box]struct{}{}
		w.SetLocalValue(animLayersKey{}, m)
	}
	return m
}

// SetAnimatedLayer marks (or unmarks) b as an animated layer candidate:
// its transform is changing every frame.
func (b *Box) SetAnimatedLayer(on bool) {
	b.animLayer = on
	if on {
		if m := animLayersOf(b.Window(), true); m != nil {
			m[b] = struct{}{}
		}
		return
	}
	delete(animLayersOf(b.Window(), false), b)
	b.layerSeq = 0
	b.layerCoverSet = nil
	b.releaseLayerRasters(b.Window())
}

// releaseLayerRasters drops b's child bitmaps, their GPU textures in win's
// renderer and their pending rasters.
func (b *Box) releaseLayerRasters(win *Window) {
	b.motion = nil
	for _, cr := range b.childRasters {
		cr.pending.Cancel()
		if win != nil {
			win.ForgetRetainedDraw(cr) // its texture
		}
	}
	b.childRasters = nil
	b.gpuLayer = nil
	memNote("layer-children", b, 0, 0)
}

// SetWindow releases what b kept as an animated layer when it leaves its
// window (an element removed while it animates), before the window is
// forgotten: its textures live in that window's renderer.
func (b *Box) SetWindow(w *Window) {
	if old := b.Window(); old != nil && old != w {
		if b.childRasters != nil || b.gpuLayer != nil {
			b.releaseLayerRasters(old)
		}
		delete(animLayersOf(old, false), b)
	}
	if old := b.Window(); old != nil && old != w {
		delete(staticLayersOf(old, false), b)
	}
	b.Container.SetWindow(w)
	if b.animLayer && w != nil {
		animLayersOf(w, true)[b] = struct{}{}
	}
	if b.staticLayer && w != nil {
		staticLayersOf(w, true)[b] = struct{}{}
	}
}

type staticLayersKey struct{}

// staticLayersOf is the window's static layer candidates (SetStaticLayer).
func staticLayersOf(w *Window, create bool) map[*Box]struct{} {
	if w == nil {
		return nil
	}
	m, _ := w.LocalValue(staticLayersKey{}).(map[*Box]struct{})
	if m == nil && create {
		m = map[*Box]struct{}{}
		w.SetLocalValue(staticLayersKey{}, m)
	}
	return m
}

// SetStaticLayer marks (or unmarks) b as a layer that does not move — CSS
// will-change: transform, Blink's kWillChangeTransform compositing reason
// — for the layers inside fixed / sticky boxes only (anim_layer_box.go):
// it moves by a compositor curve that stands still (the caller sets one),
// so a mask over it changing every frame no longer repaints it in the
// frame. A video page's comments that stand still among the scrolling
// ones were painted through the player's mask each video frame.
func (b *Box) SetStaticLayer(on bool) {
	if b.staticLayer == on {
		return
	}
	b.staticLayer = on
	if on {
		if m := staticLayersOf(b.Window(), true); m != nil {
			m[b] = struct{}{}
		}
		return
	}
	delete(staticLayersOf(b.Window(), false), b)
	if !b.animLayer {
		b.releaseLayerRasters(b.Window())
	}
}

// CompositeLayerActive reports whether b was drawn as a layer over a
// content cache in the last painted frame: its movement then only needs
// recomposition (Window.InvalidateCompositeRect semantics).
func (b *Box) CompositeLayerActive() bool {
	if b.layerSeq == 0 {
		return false
	}
	win := b.Window()
	return win != nil && win.PaintSeq()-b.layerSeq <= 1
}

// Self layers. A box whose transform animates but which no ScrollView draws
// over its content cache — it sits in a fixed or sticky box, which is
// painted straight into the frame, or its page has no content cache — is
// still painted as a layer when it is painted straight into the frame: its
// children come from their bitmaps (drawChildRaster) and its movement is
// composite-only damage. A frame of the animation then re-places bitmaps
// instead of painting the subtree again, the half of a compositor layer
// that matters most on the CPU: the layer is rasterized once (Chromium:
// a layer's tiles stay while its transform node changes). What it does not
// do is move without the page's thread — that takes an overlay draw
// (anim_layer_gpu.go), which needs the box over a content cache.
//
// Bilibili's bullet comments are this case: forty boxes with four blurred
// text-shadows each, sliding across a player that sits in a sticky column.
// Painted as content they cost 1,600 blurred layers a second.

// selfLayerWanted starts drawing b as a self layer on canvas when canvas is
// the frame itself: a recording (a tile's picture, another layer's child)
// keeps what is drawn into it, and a layer's composite-only damage would
// never reach those pixels again.
func (b *Box) selfLayerWanted(canvas Canvas) bool {
	if selfLayersOff {
		return false
	}
	ic, ok := canvas.(ImmediateCanvas)
	if !ok || !ic.RastersImmediately() {
		return false
	}
	win := b.Window()
	if win == nil {
		return false
	}
	b.layerSeq = win.PaintSeq()
	b.layerDrawing = true
	return true
}

func (b *Box) endSelfLayer() {
	b.layerDrawing = false
	b.evictChildRasters()
}

// selfLayersOff (QUI_SELF_LAYERS=0) paints such boxes as content, to bisect.
var selfLayersOff = os.Getenv("QUI_SELF_LAYERS") == "0"

// cacheLayer is one animated layer chosen for a frame.
type cacheLayer struct {
	box       *Box
	clip      Rect   // content coordinates; empty = none
	toContent Matrix // the box's parent space → content space (a translation)
	path      []int
	// covers paint after the box over the area it can paint in (an icon
	// stacked above an animated badge): they are kept out of the cache
	// too and drawn over the layer, in paint order.
	covers []layerCover
	// inBox: the layer sits inside this fixed / sticky box, which the
	// frame paints itself (RFC 0010): it is composited as an overlay
	// layer or not at all — never drawn over the content cache.
	inBox Widget
	// mask is the ancestor whose CSS mask the layer shows through, applied
	// by the compositor; maskOff moves that box's bounds into content
	// space.
	mask    *Box
	maskOff Point
}

// layerCover is a widget drawn over a layer, placed like one.
type layerCover struct {
	w         Widget
	clip      Rect
	toContent Matrix
}

// cacheLayers lists the animated layers that can be drawn over the
// content cache, in tree order, with what paints over each.
func (s *ScrollView) cacheLayers() []cacheLayer {
	win := s.Window()
	animLayers := animLayersOf(win, false)
	if len(animLayers) == 0 || s.Content == nil {
		return nil
	}
	var out []cacheLayer
	for b := range animLayers {
		if b.Window() != win || isWidgetHiddenOrCollapsed(b.Self()) {
			continue
		}
		if l, ok := s.layerFor(b); ok {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b cacheLayer) int { return slices.Compare(a.path, b.path) })
	return s.layerCovers(out)
}

// paintedLayers is cacheLayers as of the frame last painted: what a commit
// describes. Finding what paints over each layer records a draw of the
// content (layerCovers), and a page whose animations run on its host's
// compositor commits after every step without painting — sixty times a
// second for a marquee — so the answer is kept until the next paint, the
// only thing that can show a change of it.
func (s *ScrollView) paintedLayers() []cacheLayer {
	win := s.Window()
	seq := win.PaintSeq()
	if s.layersMemoOK && s.layersMemoSeq == seq {
		for _, l := range s.layersMemo {
			if l.box.Window() != win || !l.box.animLayer {
				return s.rememberLayers(s.cacheLayers(), seq)
			}
		}
		return s.layersMemo
	}
	return s.rememberLayers(s.cacheLayers(), seq)
}

func (s *ScrollView) rememberLayers(layers []cacheLayer, seq uint64) []cacheLayer {
	s.layersMemo, s.layersMemoSeq, s.layersMemoOK = layers, seq, true
	return layers
}

// layerFor checks b's path to the content: nothing on it may transform
// (beyond translations), apply an effect or clip other than to a
// rectangle. It collects the clip and the translation.
func (s *ScrollView) layerFor(b *Box) (cacheLayer, bool) {
	self := b.Self()
	if slices.Contains(s.vpBoxes, self) {
		return cacheLayer{}, false
	}
	p, ok := s.contentPath(self)
	if !ok {
		return cacheLayer{}, false
	}
	return cacheLayer{box: b, toContent: p.toContent, clip: p.clip, path: p.path}, true
}

// contentPathInfo is how a widget's parent space maps into the content.
type contentPathInfo struct {
	toContent Matrix
	clip      Rect // content space; empty = none
	path      []int
	// Set by boxPath only: the fixed / sticky box the path goes through,
	// and the ancestor with a mask (maskOff: its bounds → content space).
	inBox   Widget
	mask    *Box
	maskOff Point
}

// contentPath walks w's ancestors to the content: w can be drawn on its
// own over the cache when nothing between transforms it (other than by a
// translation), applies an effect or clips it to other than a rectangle.
func (s *ScrollView) contentPath(w Widget) (contentPathInfo, bool) {
	return s.pathToContent(w, false)
}

// boxPath is contentPath for a widget inside a fixed / sticky box that the
// frame paints (RFC 0010): the path may go through one such box, and one
// ancestor may have a mask — the compositor applies it.
func (s *ScrollView) boxPath(w Widget) (contentPathInfo, bool) {
	p, ok := s.pathToContent(w, true)
	return p, ok && p.inBox != nil
}

func (s *ScrollView) pathToContent(w Widget, box bool) (contentPathInfo, bool) {
	p := contentPathInfo{toContent: IdentityMatrix()}
	var clip Rect // in the current level's child space
	var maskAt Matrix
	child := w
	for cur := w.Parent(); cur != nil; child, cur = cur, cur.Parent() {
		if slices.Contains(s.vpBoxes, cur) {
			if !box || p.inBox != nil || s.inTiles(cur) {
				return p, false // drawn with its fixed / sticky ancestor
			}
			p.inBox = cur
		}
		idx := -1
		if cl, ok := cur.(ChildLister); ok {
			idx = slices.Index(cl.ChildList(), child)
		}
		p.path = append(p.path, idx)
		if cur != s.Content {
			if t, ok := cur.(ChildPaintTransformer); ok {
				m := t.ChildPaintTransform()
				if m.A != 1 || m.B != 0 || m.C != 0 || m.D != 1 {
					return p, false
				}
				if !clip.IsEmpty() {
					clip = m.TransformRect(clip)
				}
				p.toContent = m.Concat(p.toContent)
			}
		}
		if c, ok := cur.(PaintClipper); ok && !c.PaintClip().IsEmpty() {
			clip = intersectClip(clip, c.PaintClip())
		}
		if pb := asStackBox(cur); pb != nil {
			op := pb.Style().Opacity
			if (op > 0 && op < 1) || pb.Filter != nil || pb.ClipPath != nil || pb.BackdropFilter != nil ||
				pb.BlendMode != BlendSrcOver {
				return p, false
			}
			if pb.Mask != nil {
				if !box || p.mask != nil {
					return p, false
				}
				// The mask shows nothing outside the box (mask-clip).
				// (cur's own child transform is already in toContent: it moves
				// the layer, not the box.)
				p.mask, maskAt = pb, p.toContent
				clip = intersectClip(clip, pb.Bounds())
			}
			if pb.ClipChildren {
				st := pb.Style()
				if pb.BorderPath != nil || st.Radius > 0 || !st.Corners.IsZero() {
					return p, false
				}
				clip = intersectClip(clip, pb.Bounds())
			}
			if pb.Perspective > 0 {
				return p, false
			}
		}
		// A transform of cur moves all it paints, its children included:
		// a translation (a centered badge's translate(-50%, -50%)) only
		// moves the layer's place in the content.
		if t, ok := cur.(PaintTransformer); ok {
			if m := t.PaintTransform(); m != IdentityMatrix() {
				if m.A != 1 || m.B != 0 || m.C != 0 || m.D != 1 {
					return p, false
				}
				if !clip.IsEmpty() {
					clip = m.TransformRect(clip)
				}
				p.toContent = m.Concat(p.toContent)
			}
		}
		if cur == s.Content {
			slices.Reverse(p.path)
			p.clip = clip
			if p.mask != nil {
				// maskAt took the layer's parent space to the mask box's
				// level; the rest of the path is what moves that level.
				p.maskOff = Point{X: p.toContent.TX - maskAt.TX, Y: p.toContent.TY - maskAt.TY}
			}
			return p, true
		}
	}
	return p, false
}

func intersectClip(clip, r Rect) Rect {
	if clip.IsEmpty() {
		return r
	}
	return clip.Intersect(r)
}

// layerArea is where l can paint, content space: its clip, or around its
// bounds — grown by its size on every side, for an animation that scales
// it up (a ping badge doubles).
func layerArea(l cacheLayer) Rect {
	b := l.box
	r := b.PaintBounds().Union(b.Bounds())
	r = Rect{X: r.X - r.W, Y: r.Y - r.H, W: 3 * r.W, H: 3 * r.H}
	r = l.toContent.TransformRect(r)
	if !l.clip.IsEmpty() {
		r = r.Intersect(l.clip)
	}
	return r
}

// layerCovers finds, for each layer, what paints after it over its area —
// in paint order, as the content's own draw reports it (TraceDraws):
// stacking contexts and z-index decide, not the tree. A layer one of whose
// covers cannot be drawn on its own over the cache is dropped. Covers are
// remembered per box while it stays a layer, so a cache rendered without
// them stays valid as the layer's area changes.
func (s *ScrollView) layerCovers(layers []cacheLayer) []cacheLayer {
	win := s.Window()
	isLayer := make(map[Widget]bool, len(layers))
	var area Rect
	for i, l := range layers {
		isLayer[l.box.Self()] = true
		if i == 0 {
			area = layerArea(l)
		} else {
			area = area.Union(layerArea(l))
		}
	}
	var order []Widget
	if !area.IsEmpty() {
		rc := &RecordingCanvas{}
		rc.ClipRect(area)
		restoreSup := win.SuppressDraw(s.coverBoxes())
		restore := win.TraceDraws(func(w Widget) { order = append(order, w) })
		if !boxChildHidden(s.Content) {
			s.Content.Draw(rc)
		}
		restore()
		restoreSup()
	}
	first := make(map[Widget]int, len(order))
	for i, w := range order {
		if _, ok := first[w]; !ok {
			first[w] = i
		}
	}
	kept := layers[:0]
	for _, l := range layers {
		self := l.box.Self()
		bb := l.box.PaintBounds().Union(l.box.Bounds())
		la := RectInWindow(self, Rect{X: bb.X - bb.W, Y: bb.Y - bb.H, W: 3 * bb.W, H: 3 * bb.H})
		found := l.box.layerCoverSet
		if at, ok := first[self]; ok {
			for _, w := range order[at+1:] {
				if first[w] <= at || isLayer[w] || found[w] || isWidgetAncestor(self, w) || isWidgetAncestor(w, self) {
					continue
				}
				if coveredBy(found, w) {
					continue // drawn with its ancestor
				}
				if coveredBy(isLayer, w) {
					// Inside another layer of this frame (the second row of a
					// two-row marquee sliding in over the first): that layer
					// draws it, in paint order — as a compositor's layers
					// each paint their own subtree.
					continue
				}
				if !PaintBoundsInWindow(w).Intersects(la) {
					continue
				}
				if found == nil {
					found = map[Widget]bool{}
				}
				found[w] = true
			}
		}
		l.box.layerCoverSet = found
		ok := true
		for w := range found {
			if ww, _ := w.(interface{ Window() *Window }); w.Parent() == nil || ww == nil || ww.Window() != win {
				delete(found, w)
				continue
			}
			if isWidgetHiddenOrCollapsed(w) {
				continue
			}
			if coveredBy(isLayer, w) {
				delete(found, w) // its ancestor became a layer: drawn with it
				continue
			}
			p, pok := s.contentPath(w)
			if !pok {
				ok = false
				break
			}
			l.covers = append(l.covers, layerCover{w: w, clip: p.clip, toContent: p.toContent})
		}
		if !ok {
			continue
		}
		// Draw them in paint order.
		slices.SortFunc(l.covers, func(a, b layerCover) int {
			fa, oka := first[a.w]
			fb, okb := first[b.w]
			switch {
			case oka && okb:
				return fa - fb
			case oka:
				return -1
			case okb:
				return 1
			}
			return 0
		})
		kept = append(kept, l)
	}
	return kept
}

// coveredBy reports whether an ancestor of w is in set.
func coveredBy(set map[Widget]bool, w Widget) bool {
	for p := w.Parent(); p != nil; p = p.Parent() {
		if set[p] {
			return true
		}
	}
	return false
}

// isWidgetAncestor reports whether a is a strict ancestor of w.
func isWidgetAncestor(a, w Widget) bool {
	for p := w.Parent(); p != nil; p = p.Parent() {
		if p == a {
			return true
		}
	}
	return false
}

// drawLayers draws the frame's layers over the composited cache.
func (s *ScrollView) drawLayers(canvas Canvas, effClip Rect, layers []cacheLayer, seq uint64) {
	for _, l := range layers {
		depth := canvas.Save()
		canvas.ClipRect(effClip)
		s.applyContentTransform(canvas)
		if !l.clip.IsEmpty() {
			canvas.ClipRect(l.clip)
		}
		canvas.Concat(l.toContent)
		l.box.layerSeq = seq
		l.box.layerDrawing = true
		l.box.Self().Draw(canvas)
		l.box.layerDrawing = false
		canvas.RestoreTo(depth)
		l.box.evictChildRasters()
		for _, c := range l.covers {
			depth := canvas.Save()
			canvas.ClipRect(effClip)
			s.applyContentTransform(canvas)
			if !c.clip.IsEmpty() {
				canvas.ClipRect(c.clip)
			}
			canvas.Concat(c.toContent)
			c.w.Draw(canvas)
			canvas.RestoreTo(depth)
		}
	}
}

// layerSignature identifies a frame's layer set: the boxes and what
// covers them, all kept out of the cache.
func layerSignature(layers []cacheLayer) []Widget {
	out := make([]Widget, 0, len(layers))
	for _, l := range layers {
		out = append(out, l.box)
		for _, c := range l.covers {
			out = append(out, c.w)
		}
	}
	return out
}

// layerSuppressed is what the cache leaves out for layers.
func layerSuppressed(layers []cacheLayer) []Widget {
	var out []Widget
	for _, l := range layers {
		out = append(out, l.box.Self())
		for _, c := range l.covers {
			out = append(out, c.w)
		}
	}
	return out
}

// --- per-child bitmaps -------------------------------------------------

type childRaster struct {
	img      *image.RGBA
	key      childRasterKey
	lastUsed time.Time
	noCache  bool   // the child draws through the GPU
	ver      uint64 // bumped on every new bitmap (its texture's version)
	// pending is the raster of the child's latest recording, on the
	// worker pool (RFC 0004 R2); img stays what was shown until it lands.
	pending    *RasterTask
	pendingKey childRasterKey
	// gpu: the bitmap is a renderer texture rasterized on the GPU (RFC 0004
	// R5) under this childRaster as key, gpuW×gpuH; img is nil then.
	gpu        bool
	gpuW, gpuH int
}

// bytes is what cr's bitmap holds, on the CPU or the GPU.
func (cr *childRaster) bytes() int {
	if cr.img != nil {
		return len(cr.img.Pix)
	}
	if cr.gpu {
		return cr.gpuW * cr.gpuH * 4
	}
	return 0
}

type childRasterKey struct {
	a, d   float32
	fx, fy float32 // sub-pixel phase of the child's device origin
	w, h   int
	pb     Rect
}

const childRasterIdle = 2 * time.Second

// snapLayerTranslation moves the canvas by less than a device pixel so
// the box's content lands on whole device pixels: its children's bitmaps
// then composite 1:1 wherever the animation has moved them.
func snapLayerTranslation(canvas Canvas) {
	m := canvas.CurrentMatrix()
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return
	}
	dx := float32(math.Round(float64(m.TX))) - m.TX
	dy := float32(math.Round(float64(m.TY))) - m.TY
	if dx != 0 || dy != 0 {
		canvas.Translate(dx/m.A, dy/m.D)
	}
}

// drawChildRaster draws child from its bitmap. A missing, stale or
// changed bitmap is re-recorded as a Picture on this thread — cheap — and
// rasterized on the worker pool; until the raster lands the old bitmap
// keeps showing. Only a child with no bitmap at all that must show now
// waits for its raster (and its siblings', which run in parallel).
func (b *Box) drawChildRaster(canvas Canvas, child Widget) {
	m := canvas.CurrentMatrix()
	win := b.Window()
	if win == nil || m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		child.Draw(canvas)
		return
	}
	pb := PaintBoundsOf(child)
	dr := m.TransformRect(pb)
	x0, y0 := math.Floor(float64(dr.X)), math.Floor(float64(dr.Y))
	x1, y1 := math.Ceil(float64(dr.X+dr.W)), math.Ceil(float64(dr.Y+dr.H))
	w, h := int(x1-x0), int(y1-y0)
	if w <= 0 || h <= 0 || w*h > 4<<20 {
		child.Draw(canvas)
		return
	}
	key := childRasterKey{a: m.A, d: m.D, fx: dr.X - float32(x0), fy: dr.Y - float32(y0), w: w, h: h, pb: pb}
	// While capturing for the GPU (anim_layer_gpu.go) canvas records;
	// children must see the frame's real canvas capabilities.
	probeBase := canvas
	if b.gpuCapture != nil {
		probeBase = b.gpuCapture.real
	}
	if b.childRasters == nil {
		b.childRasters = map[Widget]*childRaster{}
	}
	cr := b.childRasters[child]
	if cr != nil && cr.noCache {
		child.Draw(canvas)
		return
	}
	at := image.Pt(int(x0), int(y0))
	if cr == nil {
		cr = &childRaster{}
		b.childRasters[child] = cr
	}
	current := cr.key
	if cr.pending != nil {
		current = cr.pendingKey
	}
	// Drawn into the 2D frame, a GPU texture is no use: raster on the CPU.
	cpuNeeded := b.gpuCapture == nil && cr.gpu && cr.img == nil && cr.pending == nil
	if (cr.img == nil && !cr.gpu && cr.pending == nil) || cpuNeeded || current != key || b.layerDirty[child] || childContentDamaged(win, child, pb) {
		if debugGPULayers {
			switch {
			case cr.img == nil && !cr.gpu && cr.pending == nil:
				noteChildRecord("new")
			case cpuNeeded:
				noteChildRecord("cpu")
			case current != key:
				noteChildRecord(fmt.Sprintf("key fx=%.2f/%.2f fy=%.2f/%.2f size=%v", current.fx, key.fx, current.fy, key.fy, current.w != key.w || current.h != key.h || current.pb != key.pb))
			case b.layerDirty[child]:
				noteChildRecord("dirty")
			default:
				src, _ := win.ContentDirtySourceWithin(b.Self(), RectInWindow(child, pb))
				why := "damaged, source unknown"
				if src != nil {
					why = "damaged by " + describeForDebug(src)
					if len(why) > 150 {
						why = why[:150]
					}
				}
				noteChildRecord(why)
			}
		}
		delete(b.layerDirty, child)
		var cc Canvas
		cc, rec := NewPictureCanvas(image.Rect(0, 0, w, h))
		probe := &gpuProbe{}
		if _, isGPU := probeBase.(GPUCanvas); isGPU {
			cc = gpuProbeCanvas{Canvas: cc, probe: probe}
		} else if _, isRetained := probeBase.(RetainedCompositorCanvas); isRetained {
			cc = retainedProbeCanvas{Canvas: cc, probe: probe}
		} else if _, isPage := probeBase.(CrossThreadRetainedCanvas); isPage {
			cc = crossThreadProbeCanvas{Canvas: cc, probe: probe}
		} else if _, isVideo := probeBase.(VideoSurfaceCanvas); isVideo {
			cc = videoProbeCanvas{Canvas: cc, probe: probe}
		}
		cc.Translate(-float32(x0), -float32(y0))
		cc.Concat(m)
		tRec := time.Now()
		child.Draw(cc)
		pic := rec.Finish()
		if debugGPULayers {
			gpuDbg.records++
			gpuDbg.recordTime += time.Since(tRec)
		}
		if probe.used {
			cr.pending.Cancel()
			cr.noCache, cr.img, cr.pending = true, nil, nil
			child.Draw(canvas)
			return
		}
		cr.pending.Cancel()
		cr.pending = nil
		// Composited on the GPU, the child is rasterized there, now: a few
		// GPU commands instead of a CPU raster and an upload.
		if b.gpuCapture != nil && !b.gpuCapture.fx { // an effect is applied to pixels the compositor is handed
			if gr := win.GPURasterizer(); gr != nil {
				t0 := time.Now()
				if gr.RasterizePicture(cr, cr.ver+1, pic, image.Rect(0, 0, w, h)) {
					cr.ver++
					cr.key, cr.img, cr.gpu, cr.gpuW, cr.gpuH = key, nil, true, w, h
					if debugGPULayers {
						gpuDbg.gpuRasters++
						gpuDbg.gpuRasterTime += time.Since(t0)
					}
					goto placed
				}
			}
		}
		cr.pendingKey = key
		var task *RasterTask
		task = ScheduleRaster(pic, image.Rect(0, 0, w, h), 1, func(*RasterTask) {
			win.PostJob(func() { b.adoptChildRaster(cr, task) })
		})
		cr.pending = task
		if task.Done() { // ran inline (not worker-safe, or raster threads off)
			b.adoptChildRaster(cr, task)
		}
	}
placed:
	cr.lastUsed = time.Now()
	if b.gpuCapture != nil {
		// A slot in paint order; an empty one is filled when its raster
		// lands (captureGPULayer waits for those that show now).
		b.gpuCapture.tiles = append(b.gpuCapture.tiles, cr.tile(at))
		return
	}
	if cr.img == nil {
		b.waitChildRaster(cr)
	}
	if cr.img == nil {
		return
	}
	iw, ih := cr.img.Rect.Dx(), cr.img.Rect.Dy()
	canvas.DrawImage(cr.img, Rect{
		X: (float32(x0) - m.TX) / m.A, Y: (float32(y0) - m.TY) / m.D,
		W: float32(iw) / m.A, H: float32(ih) / m.D,
	})
}

// waitChildRaster blocks until cr's pending raster is in (running it on
// this thread if no worker has started it).
func (b *Box) waitChildRaster(cr *childRaster) {
	t := cr.pending
	if t == nil {
		return
	}
	start := time.Now()
	t.Wait()
	if debugGPULayers {
		gpuDbg.waits++
		gpuDbg.waitTime += time.Since(start)
	}
	b.adoptChildRaster(cr, t)
}

// adoptChildRaster makes a finished raster cr's bitmap, on the UI thread.
// A GPU-composited layer shows it on the next GPU redraw — no repaint;
// a layer drawn in the 2D frame repaints the child's area.
func (b *Box) adoptChildRaster(cr *childRaster, t *RasterTask) {
	if cr.pending != t {
		return // superseded or dropped
	}
	cr.pending = nil
	img := t.Image()
	if img == nil {
		return
	}
	cr.img, cr.key, cr.gpu = img, cr.pendingKey, false
	cr.ver++
	if debugGPULayers {
		gpuDbg.rasters++
		gpuDbg.rasterTime += t.Duration()
	}
	win := b.Window()
	if win == nil {
		return
	}
	if gl := b.gpuLayer; gl != nil {
		for i := range gl.tiles {
			if gl.tiles[i].cr == cr {
				gl.tiles[i] = cr.tile(gl.tiles[i].at)
			}
		}
		gl.set.publish()
		win.RequestGPURedraw()
		return
	}
	if b.layerSeq != 0 {
		win.InvalidateCompositeRect(RectInWindow(b, PaintBoundsOf(b)))
	}
}

// InvalidateLayerDescendant hands b a change of w, a widget in its subtree,
// when b is drawn as an active animated layer: the bitmap of b's child
// holding w is re-recorded on the next draw, and the caller's damage only
// needs recomposition. This is a raster invalidation of the layer itself,
// as Chromium's RasterInvalidator issues per composited layer — the
// content cache under it is not invalidated. False: b took nothing.
func (b *Box) InvalidateLayerDescendant(w Widget) bool {
	if !b.CompositeLayerActive() {
		return false
	}
	self := b.Self()
	for c := w; c != nil; c = c.Parent() {
		if c.Parent() == self {
			if b.layerDirty == nil {
				b.layerDirty = map[Widget]bool{}
			}
			b.layerDirty[c] = true
			return true
		}
	}
	return false
}

// childContentDamaged reports whether this frame's content damage touches
// child (a hover restyle, an image that finished loading).
func childContentDamaged(win *Window, child Widget, pb Rect) bool {
	// Damage from outside the layer is not the child's: an ancestor that
	// repaints for a change of its own (a mask image replaced every video
	// frame over a player's scrolling comments) left what the child draws
	// as it was. The layer box itself counts: it may hold the state its
	// anonymous children draw from.
	root := child
	if p := child.Parent(); p != nil {
		root = p
	}
	return win.ContentDirtyWithin(root, RectInWindow(child, pb))
}

// A layer cycles through its children (a marquee shows the same photos
// over and over), so keeping their bitmaps — like a compositor keeping a
// layer's tiles within its memory budget — makes every later pass free.
// How many it keeps is the window's tile budget's to say (qui.TileBudget):
// those drawn lately are what the layer needs now; the others, idle for
// childRasterIdle, are "far" tiles, kept in what the budget has left.

// dropChildRasters gives back every bitmap of the layer (its window's
// tiles are evicted).
func (b *Box) dropChildRasters() {
	win := b.Window()
	for w, cr := range b.childRasters {
		cr.pending.Cancel()
		if win != nil {
			win.ForgetRetainedDraw(cr)
		}
		delete(b.childRasters, w)
	}
	if win != nil {
		win.TileBudget().Release(b)
	}
	if debugMem {
		memNote("layer-children", b, 0, 0)
	}
}

// evictChildRasters drops the least recently used bitmaps while the layer
// is over its budget.
func (b *Box) evictChildRasters() {
	total := 0
	for _, cr := range b.childRasters {
		total += cr.bytes()
	}
	if debugMem {
		defer func() {
			t := 0
			for _, cr := range b.childRasters {
				t += cr.bytes()
			}
			memNote("layer-children", b, t, len(b.childRasters))
		}()
	}
	now := time.Now()
	win := b.Window()
	limit := total
	if win != nil {
		used := 0
		for _, cr := range b.childRasters {
			if now.Sub(cr.lastUsed) <= childRasterIdle {
				used += cr.bytes()
			}
		}
		_, farOK := win.TileBudget().Reserve(b, int64(used), 0, int64(total-used))
		limit = used + int(farOK)
	}
	if total <= limit {
		return
	}
	type aged struct {
		w  Widget
		cr *childRaster
	}
	list := make([]aged, 0, len(b.childRasters))
	for w, cr := range b.childRasters {
		list = append(list, aged{w, cr})
	}
	slices.SortFunc(list, func(x, y aged) int { return x.cr.lastUsed.Compare(y.cr.lastUsed) })
	for _, a := range list {
		if total <= limit || now.Sub(a.cr.lastUsed) <= childRasterIdle {
			break
		}
		delete(b.childRasters, a.w)
		a.cr.pending.Cancel()
		total -= a.cr.bytes()
		if win != nil {
			win.ForgetRetainedDraw(a.cr) // its texture, if composited on the GPU
		}
	}
}

// ChildRasterCountForTest lists the children whose bitmaps b keeps.
func (b *Box) ChildRasterCountForTest() []Widget {
	out := make([]Widget, 0, len(b.childRasters))
	for w := range b.childRasters {
		out = append(out, w)
	}
	return out
}

// ChildRastersForTest counts the bitmaps b keeps of its children.
func (b *Box) ChildRastersForTest() int {
	n := 0
	for _, cr := range b.childRasters {
		if cr.img != nil || cr.gpu || cr.pending != nil {
			n++
		}
	}
	return n
}

// SetSelfLayersForTest switches self layers on or off.
func SetSelfLayersForTest(on bool) { selfLayersOff = !on }
