package qui

import (
	"fmt"
	"image"
	"slices"
	"sync/atomic"
	"unsafe"
)

// Compositing scroll layers under the frame (RFC 0007 C3).
//
// A scroll layer committed with Hole is not in the frame's pixels: the
// frame is transparent there, and the host draws the layer's background
// and tiles under it on every frame, at the offset the UI thread shows. A
// scroll is then a new place for the same tiles — nothing is rastered,
// copied or uploaded for it — and the frame the user sees while the page
// is behind is made the same way as the one it sees once the page caught
// up. On a GPU host each tile is a texture uploaded when its version is
// new (viz: TileDrawQuads from resources, under the scroll transform); on a
// CPU host the tiles are blended into the window's frame.

// layerPlace is where a committed scroll layer's content shows: moved by
// move (device pixels; the content goes the other way) inside vp.
type layerPlace struct {
	f    *ScrollLayerFrame
	move image.Point
	vp   image.Rectangle
}

// place is layer i as this view shows it.
func (v *PageView) place(i int) layerPlace {
	l := v.layers[i]
	shift := v.containerShift(i)
	return layerPlace{f: &l.f, move: l.delta().Add(shift), vp: l.f.Viewport.Sub(shift)}
}

// tileDst is where tile k shows, before clipping to the viewport.
func (p layerPlace) tileDst(k image.Point, size image.Point) image.Rectangle {
	ts := p.f.TileSize
	min := image.Pt(k.X*ts, k.Y*ts).Sub(p.f.Origin).Sub(p.move)
	return image.Rectangle{Min: min, Max: min.Add(size)}
}

// missingTiles counts the tiles within (page device pixels) needs that the
// layer does not hold: drawContent shows the background there. Only tiles
// inside the content count (its size is the viewport plus the scroll
// range): past its end there is nothing to raster.
func (p layerPlace) missingTiles(within image.Rectangle) int {
	n, _ := p.tileCoverage(within)
	return n
}

// tileCoverage is missingTiles with the number of tiles within needs.
func (p layerPlace) tileCoverage(within image.Rectangle) (missing, needed int) {
	within = within.Intersect(p.vp)
	ts := p.f.TileSize
	if within.Empty() || ts <= 0 {
		return 0, 0
	}
	sc := p.f.Scale
	if sc <= 0 {
		sc = 1
	}
	c := within.Add(p.f.Origin).Add(p.move) // content device pixels
	// The content's extent in the same space: where the viewport's corner
	// is at offset 0, plus the viewport and the scroll range.
	o := p.f.Viewport.Min.Add(p.f.Origin).Sub(image.Pt(int(p.f.Offset.X*sc+0.5), int(p.f.Offset.Y*sc+0.5)))
	c = c.Intersect(image.Rectangle{Min: o, Max: o.Add(p.f.Viewport.Size()).Add(image.Pt(int(p.f.Max.X*sc), int(p.f.Max.Y*sc)))})
	if c.Empty() {
		return 0, 0
	}
	fl := func(a int) int {
		if a < 0 {
			return (a - ts + 1) / ts
		}
		return a / ts
	}
	for ty := fl(c.Min.Y); ty*ts < c.Max.Y; ty++ {
		for tx := fl(c.Min.X); tx*ts < c.Max.X; tx++ {
			needed++
			if _, ok := p.f.Tiles[image.Pt(tx, ty)]; !ok {
				missing++
			}
		}
	}
	return missing, needed
}

// drawContent draws the layer's background and tiles inside within (page
// device pixels) onto c; toLogical maps page device rectangles to c.
func (p layerPlace) drawContent(c Canvas, toLogical func(image.Rectangle) Rect, within image.Rectangle) {
	within = within.Intersect(p.vp)
	if within.Empty() {
		return
	}
	depth := c.Save()
	c.ClipRect(toLogical(within))
	bg := p.f.Background
	if bg.A == 0 {
		bg = ColorWhite
	}
	c.FillRect(toLogical(within), bg)
	for k, t := range p.f.Tiles {
		ib := t.Pix.Bounds()
		dst := p.tileDst(k, ib.Size())
		vis := dst.Intersect(within)
		if vis.Empty() {
			continue
		}
		sub := t.Pix.SubImage(vis.Sub(dst.Min).Add(ib.Min)).(*image.RGBA)
		c.DrawImage(sub, toLogical(vis))
	}
	c.RestoreTo(depth)
}

// backdropMargin is how far around a backdrop filter's rectangle the
// content is composed before filtering, in device pixels: none. The
// canvas filters what is inside the rectangle and nothing else (a blur
// clamps at its edges), as it does where the page itself runs the filter
// over content in its frame; composing a margin was work nobody read.
const backdropMargin = 0

type backdropCanvas interface {
	BackdropFilter(bounds Rect, shape *Path, filter ImageFilter)
}

// logicalPath is a device-pixel path in c's space.
func logicalPath(p *Path, toLogical func(image.Rectangle) Rect) *Path {
	if p == nil {
		return nil
	}
	o := toLogical(image.Rect(0, 0, 1, 1))
	out := NewPath()
	for _, poly := range p.Flatten(func(q Point) Point { return Point{X: o.X + q.X*o.W, Y: o.Y + q.Y*o.H} }) {
		for i, q := range poly {
			if i == 0 {
				out.MoveTo(q.X, q.Y)
			} else {
				out.LineTo(q.X, q.Y)
			}
		}
		out.Close()
	}
	return out
}

// compositeFrame draws what a host shows of a committed frame onto c: the
// content of its hole layers, filtered where what paints over it has a
// backdrop filter, and the frame's own pixels over that.
func compositeFrame(c Canvas, toLogical func(image.Rectangle) Rect, f *PageCompositorFrame, holes []layerPlace) {
	for _, p := range holes {
		p.drawContent(c, toLogical, p.vp)
	}
	if bf, ok := c.(backdropCanvas); ok {
		for _, p := range holes {
			for _, bd := range p.f.Backdrops {
				bf.BackdropFilter(toLogical(bd.Rect), logicalPath(bd.Shape, toLogical), bd.Filter)
			}
		}
	}
	f.drawRect(f.Bounds(), func(sub *image.RGBA, at image.Rectangle) {
		c.DrawImage(sub, toLogical(at))
	})
}

// Compose returns the frame as a host shows it with every scroll layer at
// its committed offset: the hole layers' content under the frame's own
// pixels. Snapshots, tests, the zoom preview.
func (f *PageCompositorFrame) Compose() *image.RGBA {
	return f.composeWith(f.holePlaces())
}

func (f *PageCompositorFrame) holePlaces() []layerPlace {
	var out []layerPlace
	for i := range f.Layers {
		if l := &f.Layers[i]; l.Hole && l.Composited {
			out = append(out, layerPlace{f: l, vp: l.Viewport})
		}
	}
	return out
}

func (f *PageCompositorFrame) composeWith(holes []layerPlace) *image.RGBA {
	if len(holes) == 0 {
		return f.Flatten()
	}
	out := image.NewRGBA(f.Bounds())
	c := NewImageCanvas(out)
	compositeFrame(c, func(r image.Rectangle) Rect {
		return Rect{X: float32(r.Min.X), Y: float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}
	}, f, holes)
	return out
}

// holePlaces are the view's hole layers where it shows them.
func (v *PageView) holePlaces() []layerPlace {
	var out []layerPlace
	for i, l := range v.layers {
		if l.f.Hole && l.f.Composited {
			out = append(out, v.place(i))
		}
	}
	return out
}

// inHole reports whether layer i lies in a hole layer: its content is in
// that layer's tiles, not in the frame.
func (v *PageView) inHole(i int) bool {
	l := v.layers[i]
	for j := i - 1; j >= 0; j-- {
		p := v.layers[j]
		if p.f.Hole && p.f.Composited && p.f.Depth < l.f.Depth && l.f.Viewport.In(p.f.Viewport) {
			return true
		}
	}
	return false
}

// ---- GPU ----

// scrollTileKey names the texture of one content tile of a hole layer;
// scrollBGKey the 1x1 texture of its background.
type scrollTileKey struct {
	view  *PageView
	layer any
	k     image.Point
}

type scrollBGKey struct {
	view  *PageView
	layer any
}

// pageHolesDrawKey names the retained draw that composites the hole
// layers' content.
type pageHolesDrawKey struct{ view *PageView }

// holeTextures is the view's book of the textures the hole quads use.
type holeTextures struct {
	tiles map[scrollTileKey]struct{}
	bgs   map[scrollBGKey]struct{}
	// backs are the filtered backdrops of the scene the view shows, by
	// texture key: kept while what they were made from stays the same.
	backs map[scrollBackdropKey]*backdropImage
}

// scrollBackdropKey names the texture of one backdrop filter's result.
type scrollBackdropKey struct {
	view  *PageView
	layer any
	i     int
}

// backdropImage is the content behind a translucent box, filtered: pix
// (pooled, never written once made) shows at rect. sig names what it was
// made from. Scenes and the view's cache hold references.
type backdropImage struct {
	pix  *image.RGBA
	rect image.Rectangle
	ver  uint64
	sig  string
	refs atomic.Int32
}

func (b *backdropImage) release() {
	if b != nil && b.refs.Add(-1) == 0 {
		PutPooledRGBA(b.pix)
		b.pix = nil
	}
}

var backdropVer atomic.Uint64

// holeQuad is one textured rectangle of the hole draw.
type holeQuad struct {
	key        any
	pix        unsafe.Pointer
	stride     int
	w, h       int
	ver, base  uint64
	dirty      image.Rectangle
	src, dst   Rect
	background *[4]byte // keeps a background's pixel alive
}

// holeTextureMargin is how far outside the viewport a tile's texture is
// kept after the tile scrolled out, in device pixels: a scroll that turns
// back does not upload it again.
const holeTextureMargin = 2 * pageTileSize

// holeQuads lists the quads of the hole layers' content for a scene whose
// top-left device pixel is (ox, oy): a background and the visible tiles of
// each. forget gains the textures no longer wanted.
func (v *PageView) holeQuads(ox, oy float32, forget []any) ([]holeQuad, []any) {
	h := &v.holes
	devRect := func(r image.Rectangle) Rect {
		return Rect{X: ox + float32(r.Min.X), Y: oy + float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}
	}
	var quads []holeQuad
	keepTiles := map[scrollTileKey]struct{}{}
	keepBGs := map[scrollBGKey]struct{}{}
	for i, l := range v.layers {
		if !l.f.Hole || !l.f.Composited {
			continue
		}
		p := v.place(i)
		bg := l.f.Background
		if bg.A == 0 {
			bg = ColorWhite
		}
		px := &[4]byte{byte(bg.R*bg.A*255 + 0.5), byte(bg.G*bg.A*255 + 0.5), byte(bg.B*bg.A*255 + 0.5), byte(bg.A*255 + 0.5)}
		bk := scrollBGKey{view: v, layer: l.f.Key}
		keepBGs[bk] = struct{}{}
		quads = append(quads, holeQuad{key: bk, pix: unsafe.Pointer(px), stride: 4, w: 1, h: 1,
			ver: 1 + uint64(px[0])<<24 + uint64(px[1])<<16 + uint64(px[2])<<8 + uint64(px[3]),
			src: Rect{W: 1, H: 1}, dst: devRect(p.vp), background: px})
		near := p.vp.Inset(-holeTextureMargin)
		for k, t := range l.f.Tiles {
			ib := t.Pix.Bounds()
			dst := p.tileDst(k, ib.Size())
			tk := scrollTileKey{view: v, layer: l.f.Key, k: k}
			vis := dst.Intersect(p.vp)
			if vis.Empty() {
				if _, had := h.tiles[tk]; had && dst.Overlaps(near) {
					keepTiles[tk] = struct{}{}
				}
				continue
			}
			keepTiles[tk] = struct{}{}
			sr := vis.Sub(dst.Min)
			quads = append(quads, holeQuad{key: tk, pix: unsafe.Pointer(&t.Pix.Pix[t.Pix.PixOffset(ib.Min.X, ib.Min.Y)]),
				stride: t.Pix.Stride, w: ib.Dx(), h: ib.Dy(), ver: t.Ver, base: t.Base, dirty: t.Dirty,
				src: Rect{X: float32(sr.Min.X), Y: float32(sr.Min.Y), W: float32(sr.Dx()), H: float32(sr.Dy())},
				dst: devRect(vis)})
		}
	}
	for k := range h.tiles {
		if _, ok := keepTiles[k]; !ok {
			forget = append(forget, k)
		}
	}
	for k := range h.bgs {
		if _, ok := keepBGs[k]; !ok {
			forget = append(forget, k)
		}
	}
	h.tiles, h.bgs = keepTiles, keepBGs
	return quads, forget
}

// overlaid lists, for hole layer place p, where what the frame paints over
// the content (fixed and sticky boxes, scrollbars) lies over one of the
// layer's GPU overlays — the page's animated layers, composited above the
// window's 2D layer and moved with the content. There the frame's pixels
// must come after the overlay: the view draws them again above it
// (drawSceneCovers), and what is under the overlay must not hold them
// already (a translucent box would be blended twice), so the frame's tiles
// are not drawn there under it.
func (v *PageView) overlaid(p layerPlace) []image.Rectangle {
	if len(p.f.OverlayKeys) == 0 || len(p.f.Covers) == 0 {
		return nil
	}
	var out []image.Rectangle
	for _, d := range v.draws {
		if d.Under || !slices.Contains(p.f.OverlayKeys, d.Key) {
			continue
		}
		area := drawRect(d.Bounds).Sub(p.move).Intersect(p.vp)
		for _, cv := range p.f.Covers {
			if r := cv.Intersect(area); !r.Empty() {
				out = append(out, r)
			}
		}
	}
	return out
}

// backdropQuads composes, for a GPU host, what shows behind the hole
// layers' translucent boxes: inside each backdrop filter's rectangle the
// content is blended and filtered on the CPU into an image of its own,
// which the scene draws
// as one more quad between the content tiles and the frame. The frame's
// tiles (the box, with its own alpha) then go over it on the GPU like
// everywhere else, and the window's 2D layer is not touched: painting the
// result there instead made every scroll frame repaint and re-upload the
// window's whole 2D surface for a strip the height of a header.
//
// An image is kept while its inputs are the same (a commit that changed
// something elsewhere does not filter it again). forget gains the textures
// no longer wanted; the images the scene uses come back with a reference
// each.
func (v *PageView) backdropQuads(ox, oy float32, forget []any) ([]holeQuad, []*backdropImage, []any) {
	h := &v.holes
	var quads []holeQuad
	var used []*backdropImage
	keep := map[scrollBackdropKey]*backdropImage{}
	for _, p := range v.holePlaces() {
		for i, bd := range p.f.Backdrops {
			r := bd.Rect.Intersect(p.vp)
			if r.Empty() {
				continue
			}
			key := scrollBackdropKey{view: v, layer: p.f.Key, i: i}
			big := r.Inset(-backdropMargin).Intersect(p.vp)
			sig := p.contentSig(big) + fmt.Sprintf("|%v|%v|%#v", r, bd.Shape != nil, bd.Filter)
			img := h.backs[key]
			if img == nil || img.sig != sig {
				tmp := GetPooledRGBA(image.Rect(0, 0, big.Dx(), big.Dy()), true)
				local := func(d image.Rectangle) Rect {
					return Rect{X: float32(d.Min.X - big.Min.X), Y: float32(d.Min.Y - big.Min.Y), W: float32(d.Dx()), H: float32(d.Dy())}
				}
				oc := NewImageCanvas(tmp)
				p.drawContent(oc, local, big)
				if bf, ok := oc.(backdropCanvas); ok {
					bf.BackdropFilter(local(bd.Rect), logicalPath(bd.Shape, local), bd.Filter)
				}
				out := GetPooledRGBA(image.Rect(0, 0, r.Dx(), r.Dy()), false)
				for y := 0; y < r.Dy(); y++ {
					copy(out.Pix[y*out.Stride:][:4*r.Dx()], tmp.Pix[tmp.PixOffset(r.Min.X-big.Min.X, r.Min.Y-big.Min.Y+y):])
				}
				PutPooledRGBA(tmp)
				img = &backdropImage{pix: out, rect: r, ver: backdropVer.Add(1), sig: sig}
				img.refs.Store(1) // the cache's
			} else {
				delete(h.backs, key)
			}
			keep[key] = img
			img.refs.Add(1) // the scene's
			used = append(used, img)
			quads = append(quads, holeQuad{key: key, pix: unsafe.Pointer(&img.pix.Pix[0]), stride: img.pix.Stride,
				w: r.Dx(), h: r.Dy(), ver: img.ver,
				src: Rect{W: float32(r.Dx()), H: float32(r.Dy())},
				dst: Rect{X: ox + float32(r.Min.X), Y: oy + float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}})
		}
	}
	for key, old := range h.backs {
		old.release()
		if _, ok := keep[key]; !ok {
			forget = append(forget, key)
		}
	}
	h.backs = keep
	return quads, used, forget
}

// contentSig names what drawContent shows inside within: the tiles there,
// by version and place.
func (p layerPlace) contentSig(within image.Rectangle) string {
	type ent struct {
		k   image.Point
		ver uint64
	}
	var es []ent
	for k, t := range p.f.Tiles {
		if p.tileDst(k, t.Pix.Bounds().Size()).Overlaps(within) {
			es = append(es, ent{k, t.Ver})
		}
	}
	slices.SortFunc(es, func(a, b ent) int {
		if a.k.Y != b.k.Y {
			return a.k.Y - b.k.Y
		}
		return a.k.X - b.k.X
	})
	return fmt.Sprintf("%v|%v|%v|%v|%v", p.f.Origin.Add(p.move), p.vp, within, p.f.Background, es)
}

// subtractDevice is parts minus every hole.
func subtractDevice(parts, holes []image.Rectangle) []image.Rectangle {
	for _, h := range holes {
		var out []image.Rectangle
		for _, p := range parts {
			in := p.Intersect(h)
			if in.Empty() {
				out = append(out, p)
				continue
			}
			for _, r := range []image.Rectangle{
				image.Rect(p.Min.X, p.Min.Y, p.Max.X, in.Min.Y),
				image.Rect(p.Min.X, in.Max.Y, p.Max.X, p.Max.Y),
				image.Rect(p.Min.X, in.Min.Y, in.Min.X, in.Max.Y),
				image.Rect(in.Max.X, in.Min.Y, p.Max.X, in.Max.Y),
			} {
				if !r.Empty() {
					out = append(out, r)
				}
			}
		}
		parts = out
	}
	return parts
}

// holeDirty lists what changed on screen between a hole layer as it was
// shown (old) and as it is now (l): all of the viewport when the content
// moved or its frame changed, otherwise the tiles whose pixels differ.
func holeDirty(old, l *viewLayer) []image.Rectangle {
	if old == nil || !old.f.Hole || !l.f.Hole || !old.f.Composited || !l.f.Composited {
		out := []image.Rectangle{l.f.Viewport}
		if old != nil {
			out = append(out, old.f.Viewport)
		}
		return out
	}
	// Where content device point 0 shows: the same before and after means
	// the tiles did not move.
	at := func(x *viewLayer) image.Point { return x.f.Origin.Add(x.delta()) }
	if at(old) != at(l) || old.f.Viewport != l.f.Viewport || old.f.Background != l.f.Background ||
		len(old.f.Backdrops) != len(l.f.Backdrops) || old.f.TileSize != l.f.TileSize {
		return []image.Rectangle{l.f.Viewport, old.f.Viewport}
	}
	for i, bd := range l.f.Backdrops {
		if bd.Rect != old.f.Backdrops[i].Rect {
			return []image.Rectangle{l.f.Viewport}
		}
	}
	p := layerPlace{f: &l.f, move: l.delta(), vp: l.f.Viewport}
	var out []image.Rectangle
	note := func(k image.Point) {
		if r := p.tileDst(k, image.Pt(l.f.TileSize, l.f.TileSize)).Intersect(p.vp); !r.Empty() {
			out = append(out, r)
		}
	}
	for k, t := range l.f.Tiles {
		if ot, ok := old.f.Tiles[k]; !ok || ot.Ver != t.Ver {
			note(k)
		}
	}
	for k := range old.f.Tiles {
		if _, ok := l.f.Tiles[k]; !ok {
			note(k)
		}
	}
	return out
}
