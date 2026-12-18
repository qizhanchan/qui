package htmlcss

import (
	"math"
	"testing"
)

func TestMathFunctions(t *testing.T) {
	for _, c := range []struct {
		in   string
		want float32
	}{
		{"calc(10px + 2 * 3px)", 16},
		{"calc(50% - 10px)", 40}, // basis 100
		{"min(10px, 5%)", 5},
		{"clamp(30px, 10px, 20px)", 30},
		{"round(17px, 5px)", 15},
		{"round(up, 11px, 5px)", 15},
		{"round(to-zero, -11px, 5px)", -10},
		{"mod(-7px, 3px)", 2},
		{"rem(-7px, 3px)", -1},
		{"calc(cos(60deg) * 10px)", 5},
		{"calc(sin(0.5turn) * 0px + 3px)", 3},
		{"hypot(3px, 4px)", 5},
		{"calc(pow(2, 3) * 1px)", 8},
		{"calc(sqrt(16) * 1px)", 4},
		{"abs(-3px)", 3},
		{"calc(sign(-3px) * 2px)", -2},
		{"calc(1in - 90px)", 6},
		{"calc(2em)", 20},                      // font size 10
		{"calc(atan2(1, 1) / 45deg * 1px)", 1}, // typed arithmetic: angle / angle is a number
		{"calc(4px * 4em / 1px)", 160},
		{"calc(20% * 0.5em / 1px)", 100},
	} {
		got, ok := parseLength(c.in, 10, 100)
		if !ok || math.Abs(float64(got-c.want)) > 1e-3 {
			t.Errorf("parseLength(%q) = %v, %v; want %v", c.in, got, ok, c.want)
		}
	}
	for _, bad := range []string{"calc(2px * 3px)", "calc(2 + 3px)", "calc(10px 20px)", "min(1px, 1s)", "calc(1px + 1deg)"} {
		if got, ok := parseLength(bad, 10, 100); ok {
			t.Errorf("parseLength(%q) = %v, want a type error", bad, got)
		}
	}
}

func TestMathLengthPctLinear(t *testing.T) {
	px, frac, hasPct, ok := parseLengthPct("calc(100% - 2 * 16px)", 10)
	if !ok || !hasPct || px != -32 || frac != 1 {
		t.Errorf("calc(100%% - 2 * 16px) = %v + %v (pct %v, ok %v)", px, frac, hasPct, ok)
	}
	if _, _, _, ok := parseLengthPct("min(50%, 10px)", 10); ok {
		t.Error("min() over a percentage needs the basis: want not evaluated")
	}
	px, frac, hasPct, ok = parseLengthPct("calc((50% + 10px) / 2)", 10)
	if !ok || !hasPct || px != 5 || frac != 0.25 {
		t.Errorf("calc((50%% + 10px) / 2) = %v + %v", px, frac)
	}
}
