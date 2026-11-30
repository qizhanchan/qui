package svg

import "strings"

// Align is the alignment part of preserveAspectRatio.
type Align uint8

const (
	AlignXMidYMid Align = iota // the default
	AlignNone
	AlignXMinYMin
	AlignXMidYMin
	AlignXMaxYMin
	AlignXMinYMid
	AlignXMaxYMid
	AlignXMinYMax
	AlignXMidYMax
	AlignXMaxYMax
)

// PreserveAspect is a parsed preserveAspectRatio; the zero value is
// "xMidYMid meet".
type PreserveAspect struct {
	Align Align
	Slice bool
}

// FillsViewport reports a value other than the default — the picture
// places itself in its box rather than letting the embedder fit it.
func (p PreserveAspect) FillsViewport() bool { return p != PreserveAspect{} }

func (a Align) factors() (float64, float64) {
	switch a {
	case AlignXMinYMin:
		return 0, 0
	case AlignXMidYMin:
		return 0.5, 0
	case AlignXMaxYMin:
		return 1, 0
	case AlignXMinYMid:
		return 0, 0.5
	case AlignXMaxYMid:
		return 1, 0.5
	case AlignXMinYMax:
		return 0, 1
	case AlignXMidYMax:
		return 0.5, 1
	case AlignXMaxYMax:
		return 1, 1
	case AlignNone:
		return 0, 0
	}
	return 0.5, 0.5
}

func parsePreserveAspect(v string) PreserveAspect {
	f := strings.Fields(v)
	if len(f) > 0 && f[0] == "defer" {
		f = f[1:]
	}
	if len(f) == 0 || len(f) > 2 {
		return PreserveAspect{}
	}
	al, ok := map[string]Align{"none": AlignNone, "xMinYMin": AlignXMinYMin, "xMidYMin": AlignXMidYMin,
		"xMaxYMin": AlignXMaxYMin, "xMinYMid": AlignXMinYMid, "xMidYMid": AlignXMidYMid, "xMaxYMid": AlignXMaxYMid,
		"xMinYMax": AlignXMinYMax, "xMidYMax": AlignXMidYMax, "xMaxYMax": AlignXMaxYMax}[f[0]]
	if !ok {
		return PreserveAspect{}
	}
	p := PreserveAspect{Align: al}
	if len(f) == 2 {
		switch f[1] {
		case "slice":
			p.Slice = true
		case "meet":
		default:
			return PreserveAspect{}
		}
	}
	return p
}
