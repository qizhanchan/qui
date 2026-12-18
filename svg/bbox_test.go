package svg

import (
	"image"
	"testing"

	"github.com/qizhanchan/qui"
)

// An opacity="0" child still sizes its group's objectBoundingBox (Blink's
// container bbox ignores opacity). Bilibili's lottie volume icon masks the
// speaker with a group whose objectBoundingBox filter is sized only by such
// a rect; dropping it emptied the filter region and hid the speaker.
func TestOpacityZeroChildKeepsBBox(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 88 88" width="88" height="88">
<defs>
  <filter id="f" filterUnits="objectBoundingBox" x="0%" y="0%" width="100%" height="100%">
    <feComponentTransfer in="SourceGraphic"><feFuncA type="table" tableValues="1 0"/></feComponentTransfer>
  </filter>
  <mask id="m" mask-type="alpha">
    <g filter="url(#f)">
      <rect width="88" height="88" fill="#fff" opacity="0"/>
      <g style="display: none"><path d="M10,10 L20,20 L10,20z" fill="#fff"/></g>
    </g>
  </mask>
</defs>
<rect x="20" y="20" width="48" height="48" fill="#00f" mask="url(#m)"/>
</svg>`
	img := MustParseBytes([]byte(src)).Once().Rasterize(88, 88, qui.Color{}).(*image.RGBA)
	c := img.RGBAAt(44, 44)
	if c.B < 250 || c.A < 250 {
		t.Fatalf("masked rect at center = %v, want opaque blue", c)
	}
	if a := img.RGBAAt(5, 5).A; a != 0 {
		t.Fatalf("outside the rect alpha = %d, want 0", a)
	}
}
