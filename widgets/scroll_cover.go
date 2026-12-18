package widgets

import (
	"image"
	"math"
	"time"

	. "github.com/qizhanchan/qui"
)

// Cover layers: the fixed / sticky boxes a ScrollView draws over its
// content cache, kept as bitmaps of their own for the page commit.
//
// While the host's UI thread shows the content scrolled ahead of the page
// (qui/page_view_scroll.go), it has to draw these boxes over the moved
// tiles. The committed frame is flat: a box's rectangle in it also holds
// what was under the box — under its shadow, through a translucent
// background — at the OLD scroll offset, and copying that rectangle shows a
// band of stale content below a sticky header for as long as the page is
// behind. A compositor does not have the problem because the box is a
// layer with pixels of its own, transparent where it paints nothing
// (Chromium: a fixed or sticky element gets its own cc layer, composited
// over the scrolled content every frame). This is that layer: the box
// drawn alone into a transparent bitmap, re-rastered only when it changes.

// coverRaster is one cover box's bitmap. Its image is never drawn into
// again once made: the host composites it from another thread.
type coverRaster struct {
	img  *image.RGBA
	rect image.Rectangle // canvas device pixels of the frame that drew it
	key  coverKey
	// backdrops: the backdrop filters the box applied, in the frame's
	// device pixels — the host runs them on the content it shows.
	backdrops []ScrollCoverBackdrop
	// flat: the box cannot be drawn alone (it queues a GPU or retained
	// draw — a video): the host copies its rectangle from the frame.
	flat bool
	// bare: recorded for its rectangle and backdrop filters only, without
	// pixels — the frame itself holds the box over a hole (scroll_hole.go).
	bare bool
	at   time.Time // when it was recorded
}

// bareCoverRecordEvery is how often a bare cover record whose box keeps
// changing is made again.
const bareCoverRecordEvery = 250 * time.Millisecond

type coverKey struct {
	a, d           float32
	x, y, w, h     float32 // device rectangle of the paint bounds, to 1/64 px
	rx, ry, rw, rh int     // its visible part
}

// updateCoverRasters brings the cover boxes' bitmaps up to date with the
// frame being painted: canvas is the frame's canvas in the ScrollView's
// space, phys its viewport in device pixels. Page windows only. bare: the
// frame has a hole for the content, so it holds the boxes with their own
// alpha already — only where they are and what they filter is noted.
func (s *ScrollView) updateCoverRasters(canvas Canvas, win *Window, phys image.Rectangle, bare bool) {
	boxes := s.coverBoxes()
	if len(boxes) == 0 {
		s.coverRasters = nil
		return
	}
	geo := &RecordingCanvas{}
	geo.Concat(canvas.CurrentMatrix())
	s.applyContentTransform(geo)
	m := geo.CurrentMatrix()
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		s.coverRasters = nil
		return
	}
	q := func(v float32) float32 { return float32(math.Round(float64(v)*64) / 64) }
	live := make(map[Widget]*coverRaster, len(boxes))
	for _, w := range boxes {
		if isWidgetHiddenOrCollapsed(w) {
			continue
		}
		pb := PaintBoundsOf(w)
		dr := m.TransformRect(pb)
		r := image.Rect(int(math.Floor(float64(dr.X))), int(math.Floor(float64(dr.Y))),
			int(math.Ceil(float64(dr.X+dr.W))), int(math.Ceil(float64(dr.Y+dr.H)))).Intersect(phys)
		if r.Empty() || r.Dx()*r.Dy() > 16<<20 {
			continue
		}
		key := coverKey{a: m.A, d: m.D, x: q(dr.X), y: q(dr.Y), w: q(dr.W), h: q(dr.H),
			rx: r.Min.X, ry: r.Min.Y, rw: r.Dx(), rh: r.Dy()}
		cr := s.coverRasters[w]
		if cr != nil && cr.key == key && cr.bare == bare && !childContentDamaged(win, w, pb) {
			live[w] = cr
			continue
		}
		// A bare record holds no pixels — only where the box is and what it
		// filters behind it — and the frame draws the box itself: recording
		// the box again for every change of its content is recording it for
		// nothing. A large sticky box with content that changes every frame
		// (a page's main column with a video player in it) was recorded
		// whole, sixty times a second: 70 MB/s of display list thrown away.
		// Its backdrop filters are looked at again a few times a second.
		if cr != nil && cr.key == key && cr.bare && bare && time.Since(cr.at) < bareCoverRecordEvery {
			live[w] = cr
			continue
		}
		cr = &coverRaster{rect: r, key: key, bare: bare, at: time.Now()}
		live[w] = cr
		var cc Canvas
		var rec *PictureRecorder
		if bare {
			// Where the box is and what it filters: geometry only. A
			// picture records every glyph's coverage and rasterizes every
			// vector (a mask image the size of a video player, each video
			// frame) to throw them away here.
			gc := &RecordingCanvas{}
			gc.ClipRect(Rect{W: float32(r.Dx()), H: float32(r.Dy())})
			cc = coverCanvas{Canvas: gc, cr: cr}
		} else {
			var pc Canvas
			pc, rec = NewPictureCanvas(image.Rect(0, 0, r.Dx(), r.Dy()))
			cc = coverCanvas{Canvas: pc, cr: cr}
		}
		probe := &gpuProbe{}
		if _, isGPU := canvas.(GPUCanvas); isGPU {
			cc = gpuProbeCanvas{Canvas: cc, probe: probe}
		} else if _, isRetained := canvas.(RetainedCompositorCanvas); isRetained {
			cc = retainedProbeCanvas{Canvas: cc, probe: probe}
		} else if _, isPage := canvas.(CrossThreadRetainedCanvas); isPage {
			cc = crossThreadProbeCanvas{Canvas: cc, probe: probe}
		}
		cc.Translate(-float32(r.Min.X), -float32(r.Min.Y))
		cc.Concat(m)
		w.Draw(cc)
		if probe.used {
			cr.flat = true
			continue
		}
		if bare {
			continue
		}
		pic := rec.Finish()
		cr.img = pic.Rasterize(image.Rect(0, 0, r.Dx(), r.Dy()))
		if debugTiles {
			tileDbg.coverRasters++
		}
	}
	s.coverRasters = live
}

// coverLayers lists the cover boxes for a commit: those with a bitmap as
// layers, the rest by the rectangle the host copies from the frame. shift
// moves the frame's canvas device space to window device pixels (a nested
// layer recorded into its parent's tiles).
func (s *ScrollView) coverLayers(f *ScrollLayerFrame, scale float32, shift image.Point) {
	for _, w := range s.coverBoxes() {
		if isWidgetHiddenOrCollapsed(w) {
			continue
		}
		if cr := s.coverRasters[w]; cr != nil && f.Hole {
			// In the frame, over the hole: the host needs where it is (an
			// overlay it moves is cut around it) and what it filters.
			if r := cr.rect.Sub(shift).Intersect(f.Viewport); !r.Empty() {
				// Where the box paints only under its overlay layers, its
				// pixels stay under the overlay (anim_layer_box.go).
				parts := []image.Rectangle{r}
				if set := s.gpuSet; set != nil {
					for _, u := range set.under {
						parts = imageRectsMinus(parts, u.Sub(shift))
					}
				}
				f.Covers = append(f.Covers, parts...)
				f.Backdrops = append(f.Backdrops, cr.backdrops...)
			}
			continue
		}
		if cr := s.coverRasters[w]; cr != nil && cr.img != nil {
			if r := cr.rect.Sub(shift); r.Overlaps(f.Viewport) {
				cl := ScrollCoverLayer{Rect: r, Image: cr.img}
				for _, bd := range cr.backdrops {
					bd.Rect = bd.Rect.Sub(shift)
					if bd.Shape != nil && shift != (image.Point{}) {
						bd.Shape = movedPath(bd.Shape, -float32(shift.X), -float32(shift.Y))
					}
					cl.Backdrops = append(cl.Backdrops, bd)
				}
				f.CoverLayers = append(f.CoverLayers, cl)
			}
			continue
		}
		if d := deviceRectOf(PaintBoundsInWindow(w), scale).Intersect(f.Viewport); !d.Empty() {
			f.Covers = append(f.Covers, d)
		}
	}
}

// coverCanvas records a cover box into its own bitmap. A backdrop filter
// has nothing to filter there — the box is drawn alone — so it is noted
// instead, in the frame's device pixels, for the host to run on the
// content it shows behind the box.
type coverCanvas struct {
	Canvas
	cr *coverRaster
}

func (c coverCanvas) BackdropFilter(bounds Rect, shape *Path, filter ImageFilter) {
	if filter == nil {
		return
	}
	m := c.Canvas.CurrentMatrix()
	org := c.cr.rect.Min
	dr := m.TransformRect(bounds)
	r := image.Rect(int(math.Floor(float64(dr.X))), int(math.Floor(float64(dr.Y))),
		int(math.Ceil(float64(dr.X+dr.W))), int(math.Ceil(float64(dr.Y+dr.H)))).Add(org).Intersect(c.cr.rect)
	if r.Empty() {
		return
	}
	bd := ScrollCoverBackdrop{Rect: r, Filter: filter}
	if shape != nil && !shape.IsEmpty() {
		bd.Shape = polygonPath(shape.Flatten(func(p Point) Point {
			q := m.TransformPoint(p)
			return Point{X: q.X + float32(org.X), Y: q.Y + float32(org.Y)}
		}))
	}
	c.cr.backdrops = append(c.cr.backdrops, bd)
}

func (c coverCanvas) ClipBounds() Rect        { return probeClip(c.Canvas, false) }
func (c coverCanvas) ClipBoundsLogical() Rect { return probeClip(c.Canvas, true) }

// polygonPath is the closed polygons as a path.
func polygonPath(polys [][]Point) *Path {
	out := NewPath()
	for _, poly := range polys {
		for i, p := range poly {
			if i == 0 {
				out.MoveTo(p.X, p.Y)
			} else {
				out.LineTo(p.X, p.Y)
			}
		}
		out.Close()
	}
	return out
}

// movedPath is p translated by (dx, dy), flattened.
func movedPath(p *Path, dx, dy float32) *Path {
	return polygonPath(p.Flatten(func(q Point) Point { return Point{X: q.X + dx, Y: q.Y + dy} }))
}

// CoverRastersForTest reports the cover boxes that have a bitmap of their
// own and how many of them the last paint had to raster.
func (s *ScrollView) CoverRastersForTest() map[Widget]*image.RGBA {
	out := make(map[Widget]*image.RGBA, len(s.coverRasters))
	for w, cr := range s.coverRasters {
		if cr.img != nil {
			out[w] = cr.img
		}
	}
	return out
}
