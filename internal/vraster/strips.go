package vraster

import (
	"image"
	"math"
	"slices"
	"sync"
)

// FillRule decides which regions of a self-overlapping path are inside.
type FillRule uint8

const (
	NonZero FillRule = iota
	EvenOdd
)

// BandHeight is the height of a strip row in pixels.
const BandHeight = 4

// Strip is a run of W columns of a band whose pixels are partly covered:
// Alpha[Off+4*i+r] is the coverage of pixel (X+i, Y+r), r < H.
type Strip struct {
	X, Y, W, H int32
	Off        int32
}

// Span is a run of W columns of a band (H ≤ 4 rows) the path covers fully.
type Span struct{ X, Y, W, H int32 }

// Coverage is a rasterized path: its strips and spans inside Bounds, in
// device pixels. It is what a GPU backend uploads (strips as an alpha
// texture plus instances, spans as solid instances).
type Coverage struct {
	Bounds image.Rectangle
	Strips []Strip
	Spans  []Span
	Alpha  []uint8
}

// Reset empties c for reuse.
func (c *Coverage) Reset() {
	c.Bounds = image.Rectangle{}
	c.Strips, c.Spans, c.Alpha = c.Strips[:0], c.Spans[:0], c.Alpha[:0]
}

// Empty reports coverage with nothing to paint.
func (c *Coverage) Empty() bool { return len(c.Strips) == 0 && len(c.Spans) == 0 }

// ForEachRow calls fn for each pixel row piece in order of the bands: x0,
// y, the coverage of n pixels from x0 (nil when all are fully covered).
func (c *Coverage) ForEachRow(fn func(x0, y, n int, cov []uint8)) {
	var row [1024]uint8
	for _, s := range c.Strips {
		for r := 0; r < int(s.H); r++ {
			for x0 := 0; x0 < int(s.W); x0 += len(row) {
				n := min(len(row), int(s.W)-x0)
				for i := 0; i < n; i++ {
					row[i] = c.Alpha[int(s.Off)+4*(x0+i)+r]
				}
				fn(int(s.X)+x0, int(s.Y)+r, n, row[:n])
			}
		}
	}
	for _, s := range c.Spans {
		for r := 0; r < int(s.H); r++ {
			fn(int(s.X), int(s.Y)+r, int(s.W), nil)
		}
	}
}

// line is a segment in coordinates relative to the raster bounds' origin.
type line struct{ x0, y0, x1, y1 float64 }

// Rasterizer turns paths into Coverage. It keeps its buffers between uses;
// it is not safe for concurrent use (take one from a pool per goroutine).
type Rasterizer struct {
	lines   []line
	bucket  []int32
	starts  []int32
	acc     []float32
	touched []bool
}

var rasterizers = sync.Pool{New: func() any { return new(Rasterizer) }}

// GetRasterizer takes a pooled Rasterizer; PutRasterizer returns it.
func GetRasterizer() *Rasterizer  { return rasterizers.Get().(*Rasterizer) }
func PutRasterizer(r *Rasterizer) { rasterizers.Put(r) }

// Tolerance is the default flattening tolerance in device pixels.
const Tolerance = 0.1

// Fill rasterizes path mapped by m into out (reset first), limited to clip.
// aa false snaps coverage to the pixel-center test (shape-rendering:
// crispEdges).
func (z *Rasterizer) Fill(out *Coverage, path *Path, m Affine, rule FillRule, clip image.Rectangle, aa bool) {
	out.Reset()
	if path.Empty() || clip.Empty() {
		return
	}
	z.FillPolylines(out, path.Flatten(m, Tolerance), rule, clip, aa)
}

// FillPolylines rasterizes polygons (each polyline implicitly closed).
func (z *Rasterizer) FillPolylines(out *Coverage, polys []Polyline, rule FillRule, clip image.Rectangle, aa bool) {
	out.Reset()
	bx0, by0, bx1, by1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, pl := range polys {
		for _, p := range pl.Pts {
			if !finite(p.X) || !finite(p.Y) {
				return
			}
			bx0, by0 = math.Min(bx0, p.X), math.Min(by0, p.Y)
			bx1, by1 = math.Max(bx1, p.X), math.Max(by1, p.Y)
		}
	}
	if !(bx1 > bx0) && !(by1 > by0) {
		return
	}
	// Rows above, below and left of the clip do not matter to it; the
	// right edge is clamped so lines past it still close their rows.
	b := image.Rect(clip.Min.X, int(math.Floor(by0)), clip.Max.X, int(math.Ceil(by1))).Intersect(clip)
	if b.Empty() || bx1 < float64(clip.Min.X) || bx0 > float64(clip.Max.X) {
		return
	}
	if ix0 := int(math.Floor(bx0)); ix0 > b.Min.X {
		b.Min.X = ix0
	}
	if ix1 := int(math.Ceil(bx1)); ix1 < b.Max.X {
		b.Max.X = ix1
	}
	if b.Empty() {
		return
	}
	W, H := b.Dx(), b.Dy()
	ox, oy := float64(b.Min.X), float64(b.Min.Y)

	// Lines relative to b, split where they cross x = 0 and x = W and
	// clamped to [0, W]: what lies left of the bounds counts as a vertical
	// edge at its left side, what lies right of it affects nothing inside.
	z.lines = z.lines[:0]
	fw := float64(W)
	for _, pl := range polys {
		n := len(pl.Pts)
		if n < 2 {
			continue
		}
		for i := 0; i < n; i++ {
			p, q := pl.Pts[i], pl.Pts[(i+1)%n]
			z.addClamped(p.X-ox, p.Y-oy, q.X-ox, q.Y-oy, fw)
		}
	}
	if len(z.lines) == 0 {
		return
	}
	out.Bounds = b

	// Bin by band.
	bands := (H + BandHeight - 1) / BandHeight
	z.starts = growI32(z.starts, bands+1)
	for i := range z.starts {
		z.starts[i] = 0
	}
	fh := float64(H)
	for _, l := range z.lines {
		b0, b1 := bandRange(l, fh)
		for k := b0; k <= b1; k++ {
			z.starts[k+1]++
		}
	}
	for k := 1; k <= bands; k++ {
		z.starts[k] += z.starts[k-1]
	}
	total := int(z.starts[bands])
	z.bucket = growI32(z.bucket, total)
	fillPos := growI32(nil, bands)
	copy(fillPos, z.starts[:bands])
	for i, l := range z.lines {
		b0, b1 := bandRange(l, fh)
		for k := b0; k <= b1; k++ {
			z.bucket[fillPos[k]] = int32(i)
			fillPos[k]++
		}
	}

	stride := W + 2
	z.acc = growF32(z.acc, stride*BandHeight)
	z.touched = growBool(z.touched, stride)
	for k := 0; k < bands; k++ {
		lo, hi := z.starts[k], z.starts[k+1]
		if lo == hi {
			continue
		}
		ty := k * BandHeight
		h := min(BandHeight, H-ty)
		minT, maxT := stride, -1
		for _, li := range z.bucket[lo:hi] {
			l := z.lines[li]
			t0, t1 := accumulate(z.acc, z.touched, stride, h, l.x0, l.y0-float64(ty), l.x1, l.y1-float64(ty))
			if t0 <= t1 {
				minT, maxT = min(minT, t0), max(maxT, t1)
			}
		}
		if maxT < 0 {
			continue
		}
		z.emitBand(out, b, ty, h, W, stride, minT, min(maxT, W), rule, aa)
	}
}

func bandRange(l line, h float64) (int, int) {
	y0, y1 := math.Min(l.y0, l.y1), math.Max(l.y0, l.y1)
	if y0 == y1 || y1 <= 0 || y0 >= h {
		return 0, -1
	}
	y0, y1 = math.Max(y0, 0), math.Min(y1, h)
	b0 := int(y0) / BandHeight
	b1 := (int(math.Ceil(y1)) - 1) / BandHeight
	return b0, max(b0, b1)
}

// addClamped appends the segment split at x = 0 and x = w, each piece's x
// clamped into [0, w].
func (z *Rasterizer) addClamped(x0, y0, x1, y1, w float64) {
	if y0 == y1 {
		return
	}
	cut := func(x float64) (float64, bool) { // y where the segment crosses x
		if (x0 < x) == (x1 < x) || x0 == x1 {
			return 0, false
		}
		t := (x - x0) / (x1 - x0)
		return y0 + (y1-y0)*t, true
	}
	ys := [4]float64{y0}
	xs := [4]float64{x0}
	n := 1
	ya, oka := cut(0)
	yb, okb := cut(w)
	if oka && okb && (ya-y0)*(y1-y0) > (yb-y0)*(y1-y0) {
		ya, yb = yb, ya
		xs[n], ys[n] = w, ya
		n++
		xs[n], ys[n] = 0, yb
		n++
	} else {
		if oka {
			xs[n], ys[n] = 0, ya
			n++
		}
		if okb {
			xs[n], ys[n] = w, yb
			n++
		}
	}
	xs[n], ys[n] = x1, y1
	n++
	for i := 0; i+1 < n; i++ {
		a, b := clampF(xs[i], 0, w), clampF(xs[i+1], 0, w)
		if ys[i] != ys[i+1] {
			z.lines = append(z.lines, line{a, ys[i], b, ys[i+1]})
		}
	}
}

func clampF(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// accumulate adds the signed area of the segment, in band rows [0,h), to
// acc (stride per row) — the exact-area accumulation of font-rs: summing
// acc along a row gives each pixel's winding-weighted coverage. It returns
// the first and last column it wrote.
func accumulate(acc []float32, touched []bool, stride, h int, x0, y0, x1, y1 float64) (int, int) {
	if y0 == y1 {
		return 1, 0
	}
	dir := float32(1)
	if y0 > y1 {
		dir = -1
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	fh := float64(h)
	if y1 <= 0 || y0 >= fh {
		return 1, 0
	}
	dxdy := (x1 - x0) / (y1 - y0)
	if y0 < 0 {
		x0 -= y0 * dxdy
		y0 = 0
	}
	if y1 > fh {
		y1 = fh
	}
	tmin, tmax := stride, -1
	maxX := float64(stride - 2)
	x := x0
	yEnd := int(math.Ceil(y1))
	for y := int(y0); y < yEnd; y++ {
		ls := y * stride
		dy := math.Min(float64(y+1), y1) - math.Max(float64(y), y0)
		xnext := x + dxdy*dy
		d := float32(dy) * dir
		xa, xb := x, xnext
		if xa > xb {
			xa, xb = xb, xa
		}
		// Extrapolation along the segment can step a hair past the
		// clamped range.
		xa, xb = math.Max(0, math.Min(xa, maxX)), math.Max(0, math.Min(xb, maxX))
		x0f := math.Floor(xa)
		x0i := int(x0f)
		x1c := math.Ceil(xb)
		x1i := int(x1c)
		if x1i <= x0i+1 {
			xmf := float32(0.5*(xa+xb) - x0f)
			acc[ls+x0i] += d - d*xmf
			acc[ls+x0i+1] += d * xmf
			x1i = x0i + 1
		} else {
			s := float32(1 / (xb - xa))
			x0frac := float32(xa - x0f)
			a0 := 0.5 * s * (1 - x0frac) * (1 - x0frac)
			x1frac := float32(xb - x1c + 1)
			am := 0.5 * s * x1frac * x1frac
			acc[ls+x0i] += d * a0
			if x1i == x0i+2 {
				acc[ls+x0i+1] += d * (1 - a0 - am)
			} else {
				a1 := s * (1.5 - x0frac)
				acc[ls+x0i+1] += d * (a1 - a0)
				for xi := x0i + 2; xi < x1i-1; xi++ {
					acc[ls+xi] += d * s
				}
				a2 := a1 + float32(x1i-x0i-3)*s
				acc[ls+x1i-1] += d * (1 - a2 - am)
			}
			acc[ls+x1i] += d * am
		}
		for xi := x0i; xi <= x1i && xi < stride; xi++ {
			touched[xi] = true
		}
		tmin, tmax = min(tmin, x0i), max(tmax, x1i)
		x = xnext
	}
	return tmin, tmax
}

// coverageByte maps an accumulated winding sum to a coverage byte.
func coverageByte(sum float32, rule FillRule, aa bool) uint8 {
	c := sum
	if c < 0 {
		c = -c
	}
	if rule == EvenOdd {
		c -= 2 * float32(math.Floor(float64(c/2)))
		if c > 1 {
			c = 2 - c
		}
	} else if c > 1 {
		c = 1
	}
	if !aa {
		if c >= 0.5 {
			return 255
		}
		return 0
	}
	return uint8(c*255 + 0.5)
}

// emitBand sweeps one band's accumulation (columns minT..maxT were
// written), appends its strips and spans, and clears what it used.
func (z *Rasterizer) emitBand(out *Coverage, b image.Rectangle, ty, h, W, stride, minT, maxT int, rule FillRule, aa bool) {
	var sums [BandHeight]float32
	var col [BandHeight]uint8
	const (
		kEmpty = iota
		kSpan
		kStrip
	)
	runKind, runX := kEmpty, minT
	var stripOff int
	y := b.Min.Y + ty
	flushRun := func(endX int) {
		if endX <= runX {
			return
		}
		switch runKind {
		case kSpan:
			out.Spans = append(out.Spans, Span{X: int32(b.Min.X + runX), Y: int32(y), W: int32(endX - runX), H: int32(h)})
		case kStrip:
			out.Strips = append(out.Strips, Strip{X: int32(b.Min.X + runX), Y: int32(y), W: int32(endX - runX), H: int32(h), Off: int32(stripOff)})
		}
	}
	classify := func(touched bool) int {
		uniform := true
		for r := 1; r < h; r++ {
			if col[r] != col[0] {
				uniform = false
				break
			}
		}
		switch {
		case touched || !uniform:
			return kStrip
		case col[0] == 255:
			return kSpan
		case col[0] == 0:
			return kEmpty
		}
		return kStrip
	}
	x := minT
	end := min(maxT+1, W)
	acc, touched := z.acc, z.touched
	for x < end {
		if !touched[x] {
			// Untouched columns keep the sums (and coverage) of the column
			// before: classify once and emit the whole run.
			x1 := x + 1
			for x1 < end && !touched[x1] {
				x1++
			}
			k := classify(false)
			if k != runKind {
				flushRun(x)
				runKind, runX = k, x
				stripOff = len(out.Alpha)
			}
			if k == kStrip {
				out.Alpha = appendCols(out.Alpha, col, x1-x)
			}
			x = x1
			continue
		}
		touched[x] = false
		if h == BandHeight {
			i := x
			sums[0] += acc[i]
			sums[1] += acc[i+stride]
			sums[2] += acc[i+2*stride]
			sums[3] += acc[i+3*stride]
			acc[i], acc[i+stride], acc[i+2*stride], acc[i+3*stride] = 0, 0, 0, 0
			col[0] = coverageByte(sums[0], rule, aa)
			col[1] = coverageByte(sums[1], rule, aa)
			col[2] = coverageByte(sums[2], rule, aa)
			col[3] = coverageByte(sums[3], rule, aa)
		} else {
			for r := 0; r < h; r++ {
				sums[r] += acc[r*stride+x]
				acc[r*stride+x] = 0
				col[r] = coverageByte(sums[r], rule, aa)
			}
		}
		if runKind != kStrip {
			flushRun(x)
			runKind, runX = kStrip, x
			stripOff = len(out.Alpha)
		}
		out.Alpha = append(out.Alpha, col[0], col[1], col[2], col[3])
		x++
	}
	// Past the last written column the sums stay as they are to the
	// bounds' right edge.
	if x < W {
		k := classify(false)
		if k != runKind {
			flushRun(x)
			runKind, runX = k, x
			stripOff = len(out.Alpha)
		}
		if k == kStrip {
			out.Alpha = appendCols(out.Alpha, col, W-x)
			x = W
		}
	}
	flushRun(W)
	// Clear the columns past W the segments may have written.
	for xi := W; xi < stride; xi++ {
		for r := 0; r < BandHeight; r++ {
			z.acc[r*stride+xi] = 0
		}
		z.touched[xi] = false
	}
}

// appendCols appends n copies of a 4-byte column.
func appendCols(a []uint8, col [BandHeight]uint8, n int) []uint8 {
	o := len(a)
	a = slices.Grow(a, 4*n)[:o+4*n]
	for i := o; i < len(a); i += 4 {
		a[i], a[i+1], a[i+2], a[i+3] = col[0], col[1], col[2], col[3]
	}
	return a
}

func growI32(s []int32, n int) []int32 {
	if cap(s) < n {
		return make([]int32, n)
	}
	return s[:n]
}

func growF32(s []float32, n int) []float32 {
	if cap(s) < n {
		return make([]float32, n)
	}
	return s[:n]
}

func growBool(s []bool, n int) []bool {
	if cap(s) < n {
		return make([]bool, n)
	}
	return s[:n]
}
