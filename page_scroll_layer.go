package qui

import (
	"image"
	"log"
	"sort"
)

// Scroll layers (RFC 0005 §3.3, §8.2): the part of a page commit that lets
// the UI thread scroll without the page thread.
//
// A scroller whose content is kept as rasterized tiles (a ScrollView with a
// content cache: PixelScroll + FixedViewport) commits those tiles. Tiles are
// copy-on-write — once shown they are never drawn into again — so the UI
// thread can hold and composite them while the page thread goes on. A wheel
// over such a layer moves the tiles on the UI thread at once and tells the
// page the new offset; the page catches up on its next frame.
//
// Every other scroller that can scroll commits only its viewport, as a
// region the UI thread must leave to the page: a wheel there is forwarded,
// because only the page knows what it scrolls.

// ScrollLayerFrame is one scroller's committed state. Rectangles are in the
// page window's device pixels.
type ScrollLayerFrame struct {
	// Key identifies the scroller across commits. The host only compares
	// it and hands it back in SetScrollLayerOffset.
	Key any
	// Depth orders nested scrollers: an ancestor has a smaller depth.
	Depth int
	// Viewport is where the scroller shows its content.
	Viewport image.Rectangle
	// Offset is the scroll offset (logical points) the frame shows, Max the
	// largest offsets it can scroll to.
	Offset, Max Point
	// Composited reports that Tiles hold the content: the UI thread can
	// scroll it. A scroller that is not composited is a slow region.
	Composited bool
	// Tiles is the content, TileSize device pixels square, by tile index
	// in content device space. Origin maps it to the window: content
	// device point p shows at window device point p - Origin at Offset.
	Tiles    map[image.Point]ScrollTile
	TileSize int
	Origin   image.Point
	// Hole reports that the frame holds nothing of the content: it is
	// transparent in Viewport wherever nothing paints over the content, and
	// the host composites Background and Tiles under it on every frame — at
	// the offset the UI thread shows, which is the committed one once the
	// page has caught up (RFC 0007 C3). What paints over the content (fixed
	// and sticky boxes, scrollbars) is in the frame with its own alpha.
	// Without Hole the frame holds the content as the commit showed it and
	// the host draws the tiles only while it is ahead.
	Hole bool
	// Backdrops (Hole only) are the backdrop filters of what paints over
	// the content: the host filters the content inside each before the
	// frame goes over it.
	Backdrops []ScrollCoverBackdrop
	// CoverLayers are the fixed / sticky boxes painted over the content,
	// each with pixels of its own — transparent where the box paints
	// nothing — in paint order: the UI thread composites them over the
	// content it shows moved, as a compositor does a fixed layer.
	CoverLayers []ScrollCoverLayer
	// Covers are what else paints over the content at fixed window places
	// and has no pixels of its own (scrollbars, a box that draws through
	// the GPU, an animated layer drawn into the frame): the UI thread
	// copies these rectangles from the frame while it shows the content
	// moved — with whatever of the content was in them.
	Covers []image.Rectangle
	// OverlayKeys are the keys of the page's overlay draws
	// (PageRetainedDraw.Key) that show content of this scroller — its
	// animated layers composited on the GPU: the UI thread moves them
	// with the content.
	OverlayKeys []any
	// Background fills the viewport under the content.
	Background Color
	// Scale is device pixels per logical point; WheelStep and PreciseScale
	// turn notched and precise wheel deltas into logical points, as the
	// scroller itself would.
	Scale        float32
	WheelStep    float32
	PreciseScale float32
	// Applied is the last SetScrollLayerOffset sequence number the page
	// had applied when it committed this frame.
	Applied uint64
}

// ScrollTile is one content tile of a scroll layer. Pix is never written
// after the commit that carries it. Ver names its pixels, unique among all
// tiles; when the tile was made by repainting part of an earlier version,
// Base is that version and Dirty (tile pixels) what differs from it — a
// host holding a texture at Base uploads Dirty only. Pix is nil for a tile
// whose pixels the page let go of once its host confirmed holding Ver
// (PageHost.ScrollTilesDelivered): the tile is still part of the layer.
type ScrollTile struct {
	Pix   *image.RGBA
	Ver   uint64
	Base  uint64
	Dirty image.Rectangle
}

// ScrollCoverLayer is one fixed / sticky box of a scroll layer: Image
// (premultiplied, never written again once committed) shows at Rect, in
// the page window's device pixels.
//
// Backdrops are the box's backdrop filters (CSS backdrop-filter: a
// translucent header blurring what scrolls under it): what is behind the
// box inside each is filtered before Image is composited over it — the
// box's own pixels cannot hold that, it depends on the content's offset.
type ScrollCoverLayer struct {
	Rect      image.Rectangle
	Image     *image.RGBA
	Backdrops []ScrollCoverBackdrop
}

// ScrollCoverBackdrop is one backdrop filter of a cover layer: Rect and
// Shape (nil: all of Rect) in the page window's device pixels, Filter
// already scaled to them.
type ScrollCoverBackdrop struct {
	Rect   image.Rectangle
	Shape  *Path
	Filter ImageFilter
}

// ScrollLayerSource is implemented by scrollers that take part in page
// commits (widgets.ScrollView).
type ScrollLayerSource interface {
	Widget
	// ScrollLayer reports the scroller's state for a commit; ok is false
	// when it cannot scroll (or is not showing).
	ScrollLayer() (f ScrollLayerFrame, ok bool)
	// ScrollLayerTo scrolls to the given logical offsets, as a user scroll
	// on the UI thread already did.
	ScrollLayerTo(x, y float32)
}

// scrollLayerState is the page window's view of its scrollers.
type scrollLayerState struct {
	sources map[ScrollLayerSource]struct{}
	applied map[any]uint64
}

// WantsScrollLayers reports whether w commits scroll layers: true for a
// page window (PageHost). Scrollers check it before doing commit work.
func (w *Window) WantsScrollLayers() bool {
	if w == nil || w.plat == nil {
		return false
	}
	pw, ok := w.plat.(*embeddedWindow)
	return ok && !pw.noLayers
}

// ScrollHolesWanted reports whether w's scrollers may leave their content
// out of the frame for the host to composite under it (RFC 0007 C3): a
// page window, unless its host carries only the frame's own pixels across
// a process boundary (PageHostConfig.NoScrollHoles).
func (w *Window) ScrollHolesWanted() bool {
	if !w.WantsScrollLayers() {
		return false
	}
	pw, _ := w.plat.(*embeddedWindow)
	return pw != nil && !pw.noHoles
}

// LayerFrameSeqs reports, for a page window, how many frames it has
// committed and the last one the host has adopted: from then on the UI
// thread draws from that frame's scroll layers only, so tile buffers no
// longer in it can be reused once adopted passes the commit they were
// replaced in (cc's ReturnedResource). ok is false for any other window,
// where nothing outside its own frames holds what it draws.
func (w *Window) LayerFrameSeqs() (committed, adopted uint64, ok bool) {
	if w == nil || w.plat == nil {
		return 0, 0, false
	}
	ew, isPage := w.plat.(*embeddedWindow)
	if !isPage || ew.host == nil {
		return 0, 0, false
	}
	h := ew.host
	h.frameMu.Lock()
	defer h.frameMu.Unlock()
	adopted = h.taken
	if h.pinned != 0 && h.pinned < adopted {
		adopted = h.pinned
	}
	return h.seq, adopted, true
}

// HoldCommit keeps the frame being painted out of the page's commits and
// has the whole window painted again first. A scroller calls it when the
// frame changes between holding its content and leaving a hole for it
// (ScrollLayerFrame.Hole) in a paint that does not cover its viewport: the
// part not painted is still in the other form, and the host must never see
// the two mixed. Page windows only; during a paint.
func (w *Window) HoldCommit() {
	if w.WantsScrollLayers() {
		w.holdCommit = true
	}
}

// RegisterScrollLayer adds s to the scrollers w commits. Scrollers call it
// when laid out in a page window; detached ones drop out by themselves.
// UI thread of w.
func (w *Window) RegisterScrollLayer(s ScrollLayerSource) {
	if !w.WantsScrollLayers() || s == nil {
		return
	}
	if w.scrollLayers.sources == nil {
		w.scrollLayers.sources = map[ScrollLayerSource]struct{}{}
	}
	w.scrollLayers.sources[s] = struct{}{}
}

// applyScrollLayerOffset applies a UI-thread scroll to the page.
func (w *Window) applyScrollLayerOffset(key any, x, y float32, seq uint64) {
	src, ok := key.(ScrollLayerSource)
	if !ok {
		return
	}
	if _, live := w.scrollLayers.sources[src]; !live || widgetWindow(src) != w {
		return
	}
	src.ScrollLayerTo(x, y)
	if debugPageView {
		log.Printf("qui/pageview: page applied layer offset %v,%v seq %d", x, y, seq)
	}
	if w.scrollLayers.applied == nil {
		w.scrollLayers.applied = map[any]uint64{}
	}
	if seq > w.scrollLayers.applied[key] {
		w.scrollLayers.applied[key] = seq
	}
}

// collectScrollLayers snapshots the scrollers for a commit, ancestors
// first.
func (w *Window) collectScrollLayers() []ScrollLayerFrame {
	if len(w.scrollLayers.sources) == 0 {
		return nil
	}
	var out []ScrollLayerFrame
	for s := range w.scrollLayers.sources {
		if widgetWindow(s) != w || !widgetShowing(s) {
			delete(w.scrollLayers.sources, s)
			delete(w.scrollLayers.applied, any(s))
			continue
		}
		f, ok := s.ScrollLayer()
		if !ok {
			continue
		}
		f.Key = s
		f.Depth = widgetDepth(s)
		f.Applied = w.scrollLayers.applied[any(s)]
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		a, b := out[i].Viewport, out[j].Viewport
		if a.Min.Y != b.Min.Y {
			return a.Min.Y < b.Min.Y
		}
		return a.Min.X < b.Min.X
	})
	return out
}

func widgetDepth(w Widget) int {
	d := 0
	for p := w.Parent(); p != nil; p = p.Parent() {
		d++
	}
	return d
}

// widgetShowing reports whether w has a size and no ancestor (or w) is
// collapsed or visibility-hidden.
func widgetShowing(w Widget) bool {
	if b := w.Bounds(); b.W <= 0 || b.H <= 0 {
		return false
	}
	for cur := w; cur != nil; cur = cur.Parent() {
		if c, ok := cur.(interface{ Collapsed() bool }); ok && c.Collapsed() {
			return false
		}
		if h, ok := cur.(VisibilityHider); ok && h.VisibilityHidden() {
			return false
		}
	}
	return true
}
