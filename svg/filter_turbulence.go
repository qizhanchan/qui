package svg

import "math"

// feTurbulence: the reference implementation of Filter Effects 1 § 9.24
// (Perlin noise with the spec's lattice, gradients and random generator).

const (
	turbBSize   = 0x100
	turbBM      = 0xff
	turbPerlinN = 0x1000
	randM       = 2147483647
	randA       = 16807
	randQ       = 127773
	randR       = 2836
)

type turbulence struct {
	lattice  [turbBSize + turbBSize + 2]int
	gradient [4][turbBSize + turbBSize + 2][2]float64
}

func turbSetupSeed(seed int64) int64 {
	if seed <= 0 {
		seed = -(seed % (randM - 1)) + 1
	}
	if seed > randM-1 {
		seed = randM - 1
	}
	return seed
}

func turbRandom(seed int64) int64 {
	r := randA*(seed%randQ) - randR*(seed/randQ)
	if r <= 0 {
		r += randM
	}
	return r
}

func newTurbulence(seed int64) *turbulence {
	t := &turbulence{}
	seed = turbSetupSeed(seed)
	var i int
	for k := 0; k < 4; k++ {
		for i = 0; i < turbBSize; i++ {
			t.lattice[i] = i
			for j := 0; j < 2; j++ {
				seed = turbRandom(seed)
				t.gradient[k][i][j] = float64((seed%(turbBSize+turbBSize))-turbBSize) / turbBSize
			}
			g := &t.gradient[k][i]
			s := math.Sqrt(g[0]*g[0] + g[1]*g[1])
			if s != 0 {
				g[0] /= s
				g[1] /= s
			}
		}
	}
	for i--; i > 0; i-- {
		k := t.lattice[i]
		seed = turbRandom(seed)
		j := int(seed % turbBSize)
		t.lattice[i] = t.lattice[j]
		t.lattice[j] = k
	}
	for i = 0; i < turbBSize+2; i++ {
		t.lattice[turbBSize+i] = t.lattice[i]
		for k := 0; k < 4; k++ {
			t.gradient[k][turbBSize+i] = t.gradient[k][i]
		}
	}
	return t
}

type stitchInfo struct {
	width, height, wrapX, wrapY int
}

func sCurve(t float64) float64 { return t * t * (3 - 2*t) }

func (t *turbulence) noise2(ch int, vx, vy float64, st *stitchInfo) float64 {
	tt := vx + turbPerlinN
	bx0 := int(tt) & turbBM
	bx1 := (bx0 + 1) & turbBM
	rx0 := tt - float64(int(tt))
	rx1 := rx0 - 1
	tt = vy + turbPerlinN
	by0 := int(tt) & turbBM
	by1 := (by0 + 1) & turbBM
	ry0 := tt - float64(int(tt))
	ry1 := ry0 - 1
	if st != nil {
		if bx0 >= st.wrapX {
			bx0 -= st.width
		}
		if bx1 >= st.wrapX {
			bx1 -= st.width
		}
		if by0 >= st.wrapY {
			by0 -= st.height
		}
		if by1 >= st.wrapY {
			by1 -= st.height
		}
	}
	bx0 &= turbBM
	bx1 &= turbBM
	by0 &= turbBM
	by1 &= turbBM
	i := t.lattice[bx0]
	j := t.lattice[bx1]
	b00 := t.lattice[i+by0]
	b10 := t.lattice[j+by0]
	b01 := t.lattice[i+by1]
	b11 := t.lattice[j+by1]
	sx, sy := sCurve(rx0), sCurve(ry0)
	q := t.gradient[ch][b00]
	u := rx0*q[0] + ry0*q[1]
	q = t.gradient[ch][b10]
	v := rx1*q[0] + ry0*q[1]
	a := u + sx*(v-u)
	q = t.gradient[ch][b01]
	u = rx0*q[0] + ry1*q[1]
	q = t.gradient[ch][b11]
	v = rx1*q[0] + ry1*q[1]
	b := u + sx*(v-u)
	return a + sy*(b-a)
}

func (t *turbulence) sum(ch int, px, py, fx, fy float64, octaves int, fractal, stitch bool, tx, ty, tw, th float64) float64 {
	var st *stitchInfo
	if stitch {
		if fx != 0 {
			lo := math.Floor(tw*fx) / tw
			hi := math.Ceil(tw*fx) / tw
			if fx/lo < hi/fx {
				fx = lo
			} else {
				fx = hi
			}
		}
		if fy != 0 {
			lo := math.Floor(th*fy) / th
			hi := math.Ceil(th*fy) / th
			if fy/lo < hi/fy {
				fy = lo
			} else {
				fy = hi
			}
		}
		st = &stitchInfo{}
		st.width = int(tw*fx + 0.5)
		st.wrapX = int(tx*fx + turbPerlinN + float64(st.width))
		st.height = int(th*fy + 0.5)
		st.wrapY = int(ty*fy + turbPerlinN + float64(st.height))
	}
	sum := 0.0
	vx, vy := px*fx, py*fy
	ratio := 1.0
	for o := 0; o < octaves; o++ {
		n := t.noise2(ch, vx, vy, st)
		if fractal {
			sum += n / ratio
		} else {
			sum += math.Abs(n) / ratio
		}
		vx *= 2
		vy *= 2
		ratio *= 2
		if st != nil {
			st.width *= 2
			st.wrapX = 2*st.wrapX - turbPerlinN
			st.height *= 2
			st.wrapY = 2*st.wrapY - turbPerlinN
		}
	}
	return sum
}

func turbulenceBuf(p *fprim, fs *fspace) *fbuf {
	out := newFbuf(fs.w, fs.h, p.linear)
	t := newTurbulence(int64(math.Round(p.seed)))
	x0, y0, x1, y1 := fs.toPx(p.sub)
	tx, ty := p.sub.X0, p.sub.Y0
	tw, th := p.sub.X1-p.sub.X0, p.sub.Y1-p.sub.Y0
	octaves := max(p.octaves, 0)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			// the pixel's point in user space
			ux := (float64(x) - fs.ox) / fs.sx
			uy := (float64(y) - fs.oy) / fs.sy
			var c [4]float32
			for ch := 0; ch < 4; ch++ {
				v := t.sum(ch, ux, uy, p.baseFX, p.baseFY, octaves, p.fractal, p.stitch, tx, ty, tw, th)
				if p.fractal {
					v = (v*255 + 255) / 2
				} else {
					v *= 255
				}
				c[ch] = clamp01(float32(v / 255))
			}
			i := 4 * (y*fs.w + x)
			a := c[3]
			out.pix[i], out.pix[i+1], out.pix[i+2], out.pix[i+3] = c[0]*a, c[1]*a, c[2]*a, a
		}
	}
	return out
}
