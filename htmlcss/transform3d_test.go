package htmlcss

import (
	"math"
	"testing"
)

// 3D functions keep their 3D matrix (for the projection under
// perspective); the 2D path draws the orthographic flattening.
func TestTransform3DOps(t *testing.T) {
	spec, ok := parseTransform("rotateX(60deg) translateZ(10px) perspective(500px)", 16)
	if !ok || !has3DOps(spec.ops) {
		t.Fatalf("3D ops not kept: %+v", spec)
	}
	m := resolveTransformOps(spec.ops, 100, 100)
	if math.Abs(float64(m.D)-0.5) > 1e-4 || m.A != 1 {
		t.Fatalf("flattened rotateX(60deg) = %+v, want a vertical scale of 0.5", m)
	}
	m4 := resolveTransformOps4(spec.ops, 100, 100)
	if m4[11] == 0 {
		t.Fatalf("perspective() missing from the 3D matrix: %v", m4)
	}
	// A transition from none interpolates the 3D functions argument-wise.
	half := interpTransformOps(nil, spec.ops, 0.5)
	if len(half) != 3 || half[0].kind != 'X' || math.Abs(float64(half[0].a)-math.Pi/6) > 1e-5 {
		t.Fatalf("interpolated ops %+v", half)
	}
}
