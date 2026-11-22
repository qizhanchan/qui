package widgets

import (
	"testing"

	. "github.com/qizhanchan/qui"
)

// backdropCanvas records BackdropFilter calls.
type backdropCanvas struct {
	Canvas
	calls int
}

func (c *backdropCanvas) BackdropFilter(Rect, *Path, ImageFilter) { c.calls++ }
func (c *backdropCanvas) ClipBounds() Rect                        { return Rect{W: 1, H: 1} }
func (c *backdropCanvas) ClipBoundsLogical() Rect                 { return Rect{W: 2, H: 2} }

// The probe wrappers around a recording canvas (content tiles, retained
// and cross-thread layers) must forward the optional canvas capabilities:
// an embedded Canvas interface hides them, and backdrop-filter silently
// stopped painting in page windows.
func TestProbeCanvasesForwardCapabilities(t *testing.T) {
	inner := &backdropCanvas{}
	for name, c := range map[string]Canvas{
		"gpu":         gpuProbeCanvas{Canvas: inner},
		"retained":    retainedProbeCanvas{Canvas: inner},
		"crossThread": crossThreadProbeCanvas{Canvas: inner},
	} {
		bf, ok := c.(BackdropFilterCanvas)
		if !ok {
			t.Fatalf("%s probe hides BackdropFilterCanvas", name)
		}
		before := inner.calls
		bf.BackdropFilter(Rect{}, nil, nil)
		if inner.calls != before+1 {
			t.Errorf("%s probe did not forward BackdropFilter", name)
		}
		ca, ok := c.(ClipAware)
		if !ok {
			t.Fatalf("%s probe hides ClipAware", name)
		}
		if ca.ClipBounds().W != 1 || ca.ClipBoundsLogical().W != 2 {
			t.Errorf("%s probe clip bounds not forwarded", name)
		}
	}
}
