package htmlcss

import "github.com/qizhanchan/qui"

// FilterStep is one step of an image filter as plain data: what a
// transport carries when a page's backdrop filter has to run somewhere the
// page's own values cannot go (a host in another process compositing the
// content behind a translucent header — q-browser RFC 0009). Lengths are
// device pixels: the filter was scaled before it was described.
type FilterStep struct {
	// Kind is "blur" (Radius), "shadow" (Offset, Radius, Color) or
	// "matrix" (Matrix: 4×5 over straight RGBA, as feColorMatrix).
	Kind   string       `json:"k"`
	Radius float32      `json:"r,omitempty"`
	Offset [2]float32   `json:"o,omitempty"`
	Color  [4]float32   `json:"c,omitempty"`
	Matrix *[20]float32 `json:"m,omitempty"`
}

// DescribeFilter returns f as steps; ok is false for a filter this package
// did not make (nothing else can be rebuilt from data).
func DescribeFilter(f qui.ImageFilter) (steps []FilterStep, ok bool) {
	switch v := f.(type) {
	case qui.BlurImageFilter:
		return []FilterStep{{Kind: "blur", Radius: v.Radius}}, true
	case qui.DropShadowImageFilter:
		return []FilterStep{{Kind: "shadow", Radius: v.Blur, Offset: [2]float32{v.Offset.X, v.Offset.Y},
			Color: [4]float32{v.Color.R, v.Color.G, v.Color.B, v.Color.A}}}, true
	case cssFilterChain:
		for _, st := range v {
			if st.matrix != nil {
				m := *st.matrix
				steps = append(steps, FilterStep{Kind: "matrix", Matrix: &m})
				continue
			}
			sub, ok := DescribeFilter(st.image)
			if !ok {
				return nil, false
			}
			steps = append(steps, sub...)
		}
		return steps, len(steps) > 0
	}
	return nil, false
}

// maxFilterRadius bounds a described blur: the steps may come from a
// process that is not trusted, and a blur's cost grows with its radius.
const maxFilterRadius = 512

// BuildFilter is the filter the steps describe, or ok false when a step
// is not one DescribeFilter makes or is out of bounds (more than 8 steps,
// a radius or offset beyond 512 device pixels, a value that is not a
// number).
func BuildFilter(steps []FilterStep) (f qui.ImageFilter, ok bool) {
	if len(steps) == 0 || len(steps) > 8 {
		return nil, false
	}
	fin := func(vs ...float32) bool {
		for _, v := range vs {
			if v != v || v > 1e6 || v < -1e6 {
				return false
			}
		}
		return true
	}
	chain := make(cssFilterChain, 0, len(steps))
	for _, st := range steps {
		switch st.Kind {
		case "blur":
			if !(st.Radius > 0 && st.Radius <= maxFilterRadius) {
				return nil, false
			}
			chain = append(chain, filterStep{image: qui.BlurImageFilter{Radius: st.Radius}})
		case "shadow":
			if !(st.Radius >= 0 && st.Radius <= maxFilterRadius) || !fin(st.Offset[:]...) || !fin(st.Color[:]...) ||
				st.Offset[0] > maxFilterRadius || st.Offset[0] < -maxFilterRadius || st.Offset[1] > maxFilterRadius || st.Offset[1] < -maxFilterRadius {
				return nil, false
			}
			chain = append(chain, filterStep{image: qui.DropShadowImageFilter{Offset: qui.Point{X: st.Offset[0], Y: st.Offset[1]}, Blur: st.Radius,
				Color: qui.Color{R: st.Color[0], G: st.Color[1], B: st.Color[2], A: st.Color[3]}}})
		case "matrix":
			if st.Matrix == nil || !fin(st.Matrix[:]...) {
				return nil, false
			}
			m := *st.Matrix
			chain = append(chain, filterStep{matrix: &m})
		default:
			return nil, false
		}
	}
	if len(chain) == 1 && chain[0].image != nil {
		return chain[0].image, true
	}
	return chain, true
}
