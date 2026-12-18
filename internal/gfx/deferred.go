package gfx

import "image"

// DeferredImage is an image whose pixels are decoded on demand: Bounds
// is the natural size without decoding. DecodeFull decodes the whole
// image for the caller, who keeps only what it derives from it (the image
// decode cache keeps a copy at drawing scale and drops the full decode),
// as Chromium's ImageDecodeCache decodes to the scale a raster needs
// instead of keeping every original at full size. At still works and
// keeps a full decode — the fallback for paths that sample the original.
type DeferredImage interface {
	image.Image
	DecodeFull() image.Image
}
