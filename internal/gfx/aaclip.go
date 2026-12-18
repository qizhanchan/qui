package gfx

import "image"

// AAClip is the antialiased part of a canvas clip, in the spirit of Skia's
// SkAAClip: the frame's rectangular Clip bounds every draw, and inside it
// coverage is 255 except on the patches listed here, where each pixel's
// coverage comes from the patch mask. A rounded-rect clip is four corner
// patches (plus a one-pixel strip on an edge that falls mid-pixel), so the
// clip's cost scales with its corners, not its area.
//
// Every draw under the clip is scaled by its coverage — a pixel the draw
// would set to d over destination D becomes D + c·(d − D), which is what
// Skia's AA-clip blitter computes from the multiplied coverage. Patches
// are disjoint. An AAClip is immutable once built: state frames share it
// across Save.
type AAClip struct {
	Patches []AAClipPatch
}

// AAClipPatch is one partially covered region. Mask holds coverage in
// absolute device coordinates and spans at least R (several patches may
// share one mask).
type AAClipPatch struct {
	R    image.Rectangle
	Mask *image.Alpha
}

// IntersectAAClip returns the AA clip of old ∩ the shape whose partially
// covered patches are add (disjoint, coverage 255 elsewhere inside it),
// confined to clip — the frame's new rectangular clip in device pixels.
// Where an old patch meets a new one the coverages multiply.
func IntersectAAClip(old *AAClip, add []AAClipPatch, clip image.Rectangle) *AAClip {
	var olds []AAClipPatch
	if old != nil {
		for _, o := range old.Patches {
			if o.R = o.R.Intersect(clip); !o.R.Empty() {
				olds = append(olds, o)
			}
		}
	}
	var news []AAClipPatch
	for _, n := range add {
		if n.R = n.R.Intersect(clip); !n.R.Empty() {
			news = append(news, n)
		}
	}
	if len(olds)+len(news) == 0 {
		return nil
	}
	out := &AAClip{}
	newRects := make([]image.Rectangle, len(news))
	for i, n := range news {
		newRects[i] = n.R
	}
	oldRects := make([]image.Rectangle, len(olds))
	for i, o := range olds {
		oldRects[i] = o.R
	}
	for _, o := range olds {
		for _, r := range SubtractRects(o.R, newRects) {
			out.Patches = append(out.Patches, AAClipPatch{R: r, Mask: o.Mask})
		}
	}
	for _, n := range news {
		for _, r := range SubtractRects(n.R, oldRects) {
			out.Patches = append(out.Patches, AAClipPatch{R: r, Mask: n.Mask})
		}
		for _, o := range olds {
			x := n.R.Intersect(o.R)
			if x.Empty() {
				continue
			}
			m := image.NewAlpha(x)
			for y := x.Min.Y; y < x.Max.Y; y++ {
				mp := m.Pix[m.PixOffset(x.Min.X, y):]
				np := n.Mask.Pix[n.Mask.PixOffset(x.Min.X, y):]
				op := o.Mask.Pix[o.Mask.PixOffset(x.Min.X, y):]
				for i := range x.Dx() {
					mp[i] = uint8((uint32(np[i])*uint32(op[i]) + 127) / 255)
				}
			}
			out.Patches = append(out.Patches, AAClipPatch{R: x, Mask: m})
		}
	}
	return out
}

// SubtractRects returns r minus every rect in cut, as disjoint rects.
func SubtractRects(r image.Rectangle, cut []image.Rectangle) []image.Rectangle {
	pieces := []image.Rectangle{r}
	for _, c := range cut {
		next := pieces[:0:0]
		for _, p := range pieces {
			next = appendRectMinus(next, p, c)
		}
		pieces = next
		if len(pieces) == 0 {
			break
		}
	}
	return pieces
}

// appendRectMinus appends p − c as up to four disjoint rects: full-width
// bands above and below c, then the parts left and right of it.
func appendRectMinus(dst []image.Rectangle, p, c image.Rectangle) []image.Rectangle {
	i := p.Intersect(c)
	if i.Empty() {
		return append(dst, p)
	}
	if p.Min.Y < i.Min.Y {
		dst = append(dst, image.Rect(p.Min.X, p.Min.Y, p.Max.X, i.Min.Y))
	}
	if i.Max.Y < p.Max.Y {
		dst = append(dst, image.Rect(p.Min.X, i.Max.Y, p.Max.X, p.Max.Y))
	}
	if p.Min.X < i.Min.X {
		dst = append(dst, image.Rect(p.Min.X, i.Min.Y, i.Min.X, i.Max.Y))
	}
	if i.Max.X < p.Max.X {
		dst = append(dst, image.Rect(i.Max.X, i.Min.Y, p.Max.X, i.Max.Y))
	}
	return dst
}
