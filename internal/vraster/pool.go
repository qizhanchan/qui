package vraster

import (
	"image"
	"math/bits"
	"sync"
)

// Pixel buffers are pooled by size class (powers of two): layers, masks
// and scratch images are made and dropped many times per picture.

const minPoolClass = 12 // 4 KB

var bytePools [40]sync.Pool

func sizeClass(n int) int {
	if n <= 1<<minPoolClass {
		return minPoolClass
	}
	return bits.Len(uint(n - 1))
}

// GetBytes returns a zeroed buffer of n bytes.
func GetBytes(n int) []byte {
	c := sizeClass(n)
	if c >= len(bytePools) {
		return make([]byte, n)
	}
	if v := bytePools[c].Get(); v != nil {
		b := (*v.(*[]byte))[:n]
		clear(b)
		return b
	}
	return make([]byte, n, 1<<c)
}

// PutBytes returns a buffer from GetBytes.
func PutBytes(b []byte) {
	c := bits.Len(uint(cap(b))) - 1
	if cap(b) == 0 || 1<<c != cap(b) || c >= len(bytePools) || c < minPoolClass {
		return
	}
	b = b[:0]
	bytePools[c].Put(&b)
}

// GetRGBA returns a cleared image covering r from the pool.
func GetRGBA(r image.Rectangle) *image.RGBA {
	return &image.RGBA{Pix: GetBytes(4 * r.Dx() * r.Dy()), Stride: 4 * r.Dx(), Rect: r}
}

// PutRGBA returns an image from GetRGBA; it must not be used after.
func PutRGBA(img *image.RGBA) {
	if img != nil && img.Pix != nil {
		PutBytes(img.Pix)
		img.Pix = nil
	}
}

// GetAlpha returns a cleared alpha image covering r from the pool.
func GetAlpha(r image.Rectangle) *image.Alpha {
	return &image.Alpha{Pix: GetBytes(r.Dx() * r.Dy()), Stride: r.Dx(), Rect: r}
}

// Release returns a mask's pixels to the pool; it must not be used after.
func (m *Mask) Release() {
	if m != nil && m.A != nil && m.A.Pix != nil {
		PutBytes(m.A.Pix)
		m.A.Pix = nil
	}
}
