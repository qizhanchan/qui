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
