package gfx

import (
	"bytes"
	"image"
	"math/rand"
	"testing"
)

// The fixed-point upsample must give the float version's bytes exactly: it
// replaced it on the backdrop-blur path, whose pixels are golden-tested.
func TestUpsampleFixedMatchesFloat(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, k := range []int{2, 4, 8} {
		for _, size := range []image.Point{{1, 1}, {3, 2}, {17, 9}, {64, 33}} {
			small := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
			rng.Read(small.Pix)
			// Targets that are not whole multiples of k, at an offset.
			for _, extra := range []image.Point{{0, 0}, {1, k - 1}, {k - 1, 1}} {
				bounds := image.Rect(5, 9, 5+size.X*k-extra.X, 9+size.Y*k-extra.Y)
				if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
					continue
				}
				want := upsampleRGBAFloat(small, bounds, k)
				got := upsampleRGBAFixed(small, bounds, k)
				for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
					a := want.Pix[want.PixOffset(bounds.Min.X, y) : want.PixOffset(bounds.Max.X-1, y)+4]
					b := got.Pix[got.PixOffset(bounds.Min.X, y) : got.PixOffset(bounds.Max.X-1, y)+4]
					if !bytes.Equal(a, b) {
						t.Fatalf("k=%d small=%v bounds=%v: row %d differs", k, size, bounds, y)
					}
				}
			}
		}
	}
}

func BenchmarkUpsampleRGBA(b *testing.B) {
	small := image.NewRGBA(image.Rect(0, 0, 640, 34))
	rand.New(rand.NewSource(1)).Read(small.Pix)
	bounds := image.Rect(0, 0, 2560, 136)
	b.Run("float", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			PutRGBA(upsampleRGBAFloat(small, bounds, 4))
		}
	})
	b.Run("fixed", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			PutRGBA(upsampleRGBAFixed(small, bounds, 4))
		}
	})
}
