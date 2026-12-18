package svg

import (
	"image"
	"math"

	"github.com/qizhanchan/qui/internal/vraster"
)

// renderer draws a render tree through a vraster.Context.
type renderer struct {
	ctx *vraster.Context
	// rootScale is the device scale of the root viewport, for
	// non-scaling strokes.
	rootScale float64
}

var white = vraster.Solid(vraster.Color{R: 1, G: 1, B: 1, A: 1})

func (r *renderer) node(n rnode, m affine) {
	switch v := n.(type) {
	case *rgroup:
		r.group(v, m)
	case *rpath:
		r.path(v, m)
	case *rimage:
		r.image(v, m)
	}
}

// deviceRect is the pixel rectangle covering rect mapped by m.
func deviceRect(rect vraster.Rect, m affine) image.Rectangle {
	if rect.Empty() {
		return image.Rectangle{}
	}
	d := rect.Transform(m)
	if !finiteRect(d) {
		return image.Rectangle{}
	}
	const lim = 1 << 24
	return image.Rect(int(math.Max(-lim, math.Floor(d.X0)))-1, int(math.Max(-lim, math.Floor(d.Y0)))-1,
		int(math.Min(lim, math.Ceil(d.X1)))+1, int(math.Min(lim, math.Ceil(d.Y1)))+1)
}

func finiteRect(r vraster.Rect) bool {
	return !math.IsNaN(r.X0+r.Y0+r.X1+r.Y1) && !math.IsInf(r.X0+r.Y0+r.X1+r.Y1, 0)
}

// pixelAligned reports rect mapped by m as an axis-aligned rectangle on
// whole pixels (a clip that needs no coverage mask).
func pixelAligned(rect vraster.Rect, m affine) (image.Rectangle, bool) {
	if m.B != 0 || m.C != 0 {
		return image.Rectangle{}, false
	}
	d := rect.Transform(m)
	snap := func(v float64) (int, bool) {
		rv := math.Round(v)
		return int(rv), math.Abs(v-rv) < 1e-3
	}
	x0, ok0 := snap(d.X0)
	y0, ok1 := snap(d.Y0)
	x1, ok2 := snap(d.X1)
	y1, ok3 := snap(d.Y1)
	return image.Rect(x0, y0, x1, y1), ok0 && ok1 && ok2 && ok3
}

func rectPath(r vraster.Rect) *vraster.Path {
	p := &vraster.Path{}
	p.MoveTo(r.X0, r.Y0)
	p.LineTo(r.X1, r.Y0)
	p.LineTo(r.X1, r.Y1)
	p.LineTo(r.X0, r.Y1)
	p.Close()
	return p
}

// coverageMask is the coverage of path (mapped by m) as a mask over dev.
func (r *renderer) coverageMask(path *vraster.Path, m affine, rule vraster.FillRule, dev image.Rectangle) *vraster.Mask {
	r.ctx.BeginMask(dev)
	r.ctx.FillPath(path, m, rule, &white, true)
	return r.ctx.EndMask(vraster.MaskAlpha)
}

func (r *renderer) group(g *rgroup, m affine) {
	mm := m.Mul(g.m)
	dev := deviceRect(g.vb, mm).Intersect(r.ctx.ClipBounds())
	if g.clipRect != nil {
		dev = dev.Intersect(deviceRect(*g.clipRect, mm))
	}
	if g.filter != nil {
		dev = r.ctx.ClipBounds()
	}
	if dev.Empty() {
		return
	}
	needLayer := g.opacity < 1 || g.blend != vraster.BlendNormal || g.isolate || g.clip != nil || g.mask != nil || g.filter != nil
	var masks []*vraster.Mask
	pushedRect := false
	if g.clipRect != nil {
		if pr, ok := pixelAligned(*g.clipRect, mm); ok {
			r.ctx.PushClipRect(pr)
			pushedRect = true
		} else {
			masks = append(masks, r.coverageMask(rectPath(*g.clipRect), mm, vraster.NonZero, dev))
			needLayer = true
		}
	}
	if !needLayer {
		for _, k := range g.kids {
			r.node(k, mm)
		}
		if pushedRect {
			r.ctx.PopClipRect()
		}
		return
	}
	if g.clip != nil {
		masks = append(masks, r.clipMask(g.clip, mm, dev))
	}
	if g.mask != nil {
		masks = append(masks, r.maskMask(g.mask, mm, dev))
	}
	defer func() {
		for _, m := range masks {
			m.Release()
		}
	}()
	if g.filter != nil {
		r.filtered(g, mm, masks)
		if pushedRect {
			r.ctx.PopClipRect()
		}
		return
	}
	r.ctx.PushLayer(vraster.LayerOpts{Bounds: dev, Opacity: float32(g.opacity), Blend: g.blend, Masks: masks})
	for _, k := range g.kids {
		r.node(k, mm)
	}
	r.ctx.PopLayer()
	if pushedRect {
		r.ctx.PopClipRect()
	}
}

// clipMask renders a clip path's coverage over dev.
func (r *renderer) clipMask(c *rclip, m affine, dev image.Rectangle) *vraster.Mask {
	cm := m.Mul(c.m)
	r.ctx.BeginMask(dev)
	for _, k := range c.kids {
		km := cm.Mul(k.m)
		if k.clip != nil {
			inner := r.clipMask(k.clip, km, dev)
			r.ctx.PushLayer(vraster.LayerOpts{Bounds: dev, Opacity: 1, Masks: []*vraster.Mask{inner}})
			r.ctx.FillPath(k.path, km, k.rule, &white, true)
			r.ctx.PopLayer()
			inner.Release()
			continue
		}
		r.ctx.FillPath(k.path, km, k.rule, &white, true)
	}
	mask := r.ctx.EndMask(vraster.MaskAlpha)
	if c.clip != nil {
		inner := r.clipMask(c.clip, m, dev)
		both := vraster.IntersectMasks(mask, inner)
		mask.Release()
		inner.Release()
		mask = both
	}
	return mask
}

// maskMask renders a mask's coverage over dev.
func (r *renderer) maskMask(mk *rmask, m affine, dev image.Rectangle) *vraster.Mask {
	region := deviceRect(mk.region, m).Intersect(dev)
	kind := vraster.MaskLuminance
	if mk.alpha {
		kind = vraster.MaskAlpha
	}
	aligned, isAligned := pixelAligned(mk.region, m)
	r.ctx.BeginMask(region)
	if isAligned {
		r.ctx.PushClipRect(aligned)
	}
	r.node(mk.content, m)
	if isAligned {
		r.ctx.PopClipRect()
	}
	mask := r.ctx.EndMask(kind)
	and := func(other *vraster.Mask) {
		both := vraster.IntersectMasks(mask, other)
		mask.Release()
		other.Release()
		mask = both
	}
	if !isAligned {
		and(r.coverageMask(rectPath(mk.region), m, vraster.NonZero, region))
	}
	if mk.mask != nil {
		and(r.maskMask(mk.mask, m, dev))
	}
	return mask
}

func (r *renderer) path(p *rpath, m affine) {
	for _, o := range p.order {
		switch o {
		case 'f':
			if p.fill != nil {
				r.ctx.FillPath(p.path, m, p.rule, r.paintFor(p.fill, m), !p.crisp)
			}
		case 's':
			if p.stroke != nil {
				r.stroke(p, m)
			}
		case 'm':
			if p.markers != nil {
				r.group(p.markers, m)
			}
		}
	}
}

func (r *renderer) stroke(p *rpath, m affine) {
	st := p.stroke
	var polys []vraster.Polyline
	if st.nonScaling {
		s := st.st
		s.Width *= r.rootScale
		s.DashOffset *= r.rootScale
		s.Dash = append([]float64(nil), s.Dash...)
		for i := range s.Dash {
			s.Dash[i] *= r.rootScale
		}
		polys = vraster.StrokePolylines(p.path.Flatten(m, vraster.Tolerance), s, vraster.Tolerance)
	} else {
		scale := m.MaxScale()
		if scale <= 0 || !finite(scale) {
			return
		}
		tol := vraster.Tolerance / scale
		polys = vraster.StrokePolylines(p.path.Flatten(identity, tol), st.st, tol)
		for i := range polys {
			for j, q := range polys[i].Pts {
				polys[i].Pts[j] = m.Apply(q)
			}
		}
	}
	r.ctx.FillPolylines(polys, vraster.NonZero, r.paintFor(&st.paint, m), !p.crisp)
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// paintFor places a paint in device space (rendering a pattern's tile).
func (r *renderer) paintFor(rp *rpaint, m affine) *vraster.Paint {
	p := rp.paint
	if rp.pattern != nil {
		img, tm := r.patternTile(rp.pattern, m)
		if img == nil {
			return &vraster.Paint{}
		}
		p.Kind = vraster.PaintImage
		p.Image = &vraster.ImagePaint{Img: img, Transform: tm, Spread: vraster.SpreadRepeat, Smooth: true}
		p.Transform = identity
		return &p
	}
	p.Transform = m.Mul(p.Transform)
	return &p
}

// patternTile renders one tile at device resolution; tm maps tile pixels
// to device space.
func (r *renderer) patternTile(pat *rpattern, m affine) (*image.RGBA, affine) {
	d := m.Mul(pat.m)
	sx, sy := math.Hypot(d.A, d.B), math.Hypot(d.C, d.D)
	tw, th := pat.tile.X1-pat.tile.X0, pat.tile.Y1-pat.tile.Y0
	pw, ph := math.Ceil(tw*sx), math.Ceil(th*sy)
	const maxTile = 4096
	if pw > maxTile {
		pw = maxTile
	}
	if ph > maxTile {
		ph = maxTile
	}
	if !(pw >= 1) || !(ph >= 1) {
		return nil, identity
	}
	img := image.NewRGBA(image.Rect(0, 0, int(pw), int(ph))) // kept by the paint while it draws
	sub := vraster.NewContext(img)
	tileM := vraster.ScaleXY(pw/tw, ph/th).Mul(vraster.Translate(-pat.tile.X0, -pat.tile.Y0))
	(&renderer{ctx: sub, rootScale: r.rootScale}).node(pat.content, tileM)
	sub.Release()
	tm := d.Mul(vraster.Translate(pat.tile.X0, pat.tile.Y0)).Mul(vraster.ScaleXY(tw/pw, th/ph))
	return img, tm
}

func (r *renderer) image(im *rimage, m affine) {
	p := vraster.Paint{Kind: vraster.PaintImage, Opacity: 1, Transform: m,
		Image: &vraster.ImagePaint{Img: im.img, Transform: im.m, Spread: vraster.SpreadPad, Smooth: im.smooth}}
	r.ctx.FillPath(rectPath(im.view), m, vraster.NonZero, &p, true)
}
