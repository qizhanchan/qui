package htmlcss

import (
	"math"
	"testing"

	"github.com/qizhanchan/qui"
)

func nearF(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }

func matNear(a, b qui.Matrix) bool {
	return nearF(a.A, b.A) && nearF(a.B, b.B) && nearF(a.C, b.C) && nearF(a.D, b.D) && nearF(a.TX, b.TX) && nearF(a.TY, b.TY)
}

// Matching transform lists interpolate per function (the spinner case);
// decomposition round-trips and turns rotations the short way.
func TestTransformInterpolation(t *testing.T) {
	ops := interpTransformOps([]transformOp{{kind: 'r', a: 0}}, []transformOp{{kind: 'r', a: 2 * math.Pi}}, 0.25)
	if len(ops) != 1 || ops[0].kind != 'r' || !nearF(ops[0].a, math.Pi/2) {
		t.Fatalf("rotate(0) → rotate(360deg) at 25%% = %+v, want rotate(90deg)", ops)
	}
	none := interpTransformOps(nil, []transformOp{{kind: 't', a: 100}}, 0.5)
	if len(none) != 1 || !nearF(none[0].a, 50) {
		t.Fatalf("none → translateX(100px) at 50%% = %+v", none)
	}
	for _, m := range []qui.Matrix{
		qui.IdentityMatrix(),
		qui.RotateMatrix(0.7).Concat(qui.ScaleMatrix(2, 3)),
		qui.TranslateMatrix(10, -4).Concat(qui.RotateMatrix(-1.2)),
		qui.ScaleMatrix(-1, 2),
	} {
		if got := interpolateMatrix2D(m, m, 0.5); !matNear(got, m) {
			t.Errorf("decompose/recompose %+v = %+v", m, got)
		}
	}
	half := interpolateMatrix2D(qui.IdentityMatrix(), qui.RotateMatrix(math.Pi/2), 0.5)
	if want := qui.RotateMatrix(math.Pi / 4); !matNear(half, want) {
		t.Errorf("matrix rotate 0 → 90deg at 50%% = %+v, want %+v", half, want)
	}
}

// Colors interpolate premultiplied; shadow lists pad with transparent
// zero shadows.
func TestTypedInterpolation(t *testing.T) {
	c := lerpColorPremul(qui.Color{R: 1, A: 1}, qui.Color{}, 0.5)
	if !nearF(c.R, 1) || !nearF(c.A, 0.5) {
		t.Errorf("red → transparent at 50%% = %+v, want rgba(255,0,0,.5)", c)
	}
	sh := lerpShadows([]qui.ShadowStyle{{X: 10, Y: 10, Blur: 4, Color: qui.Color{A: 1}}}, nil, 0.5)
	if len(sh) != 1 || !nearF(sh[0].X, 5) || !nearF(sh[0].Blur, 2) || !nearF(sh[0].Color.A, 0.5) {
		t.Errorf("shadow → none at 50%% = %+v", sh)
	}
	v := lerpVal("border-color", animVal{c: qui.Color{B: 1, A: 1}}, animVal{c: qui.Color{R: 1, A: 1}}, 0.5)
	if !nearF(v.c.R, 0.5) || !nearF(v.c.B, 0.5) {
		t.Errorf("border-color blue → red at 50%% = %+v", v.c)
	}
}
