package htmlcss

import (
	"strings"
)

// animation-range and its longhands (scroll-animations-1 §4.2) as Chrome
// serializes them: a range name in lowercase with its default offset (0%
// for the start, 100% for the end) left out, a bare 0 as 0px; the
// shorthand leaves out an end that is the one its start implies.

var timelineRangeNames = map[string]bool{"cover": true, "contain": true, "entry": true, "exit": true,
	"entry-crossing": true, "exit-crossing": true, "scroll": true}

// rangeEdge is one animation-range-start or -end item.
type rangeEdge struct {
	name   string // a timeline range name, "normal", or ""
	offset string // a length-percentage, or ""
}

func (r rangeEdge) text(end bool) string {
	off := r.offset
	if off == "0" {
		off = "0px"
	}
	if r.name != "" && r.name != "normal" {
		def := "0%"
		if end {
			def = "100%"
		}
		if off == def {
			off = ""
		}
	}
	return strings.TrimSpace(r.name + " " + off)
}

// takeRangeEdge reads one edge from the front of f.
func takeRangeEdge(f []string) (rangeEdge, []string, bool) {
	if len(f) == 0 {
		return rangeEdge{}, f, false
	}
	low := strings.ToLower(f[0])
	switch {
	case low == "normal":
		return rangeEdge{name: "normal"}, f[1:], true
	case timelineRangeNames[low]:
		e := rangeEdge{name: low}
		f = f[1:]
		if len(f) > 0 && !isRangeKeyword(f[0]) {
			e.offset, f = f[0], f[1:]
		}
		return e, f, true
	case !isRangeKeyword(f[0]):
		return rangeEdge{offset: f[0]}, f[1:], true
	}
	return rangeEdge{}, f, false
}

func isRangeKeyword(t string) bool {
	low := strings.ToLower(t)
	return low == "normal" || timelineRangeNames[low]
}

// canonicalRangeLonghand writes an animation-range-start (end=false) or
// -end list.
func canonicalRangeLonghand(v string, end bool) string {
	var out []string
	for _, layer := range splitTopLevel(v, ',') {
		e, rest, ok := takeRangeEdge(topLevelFields(layer))
		if !ok || len(rest) > 0 {
			return v
		}
		out = append(out, e.text(end))
	}
	return strings.Join(out, ", ")
}

// expandAnimationRange splits animation-range into its longhands: an
// omitted end is the start's range name at 100%, else normal.
func expandAnimationRange(v string) (start, end string, ok bool) {
	var ss, es []string
	for _, layer := range splitTopLevel(v, ',') {
		f := topLevelFields(layer)
		s, rest, ok := takeRangeEdge(f)
		if !ok {
			return "", "", false
		}
		var e rangeEdge
		if len(rest) > 0 {
			e, rest, ok = takeRangeEdge(rest)
			if !ok || len(rest) > 0 {
				return "", "", false
			}
		} else if s.name != "" && s.name != "normal" {
			e = rangeEdge{name: s.name}
		} else {
			e = rangeEdge{name: "normal"}
		}
		ss = append(ss, s.text(false))
		es = append(es, e.text(true))
	}
	return strings.Join(ss, ", "), strings.Join(es, ", "), true
}

// serializeAnimationRange writes animation-range from its longhands, or
// false when their lists differ in length.
func serializeAnimationRange(start, end string) (string, bool) {
	ss, es := splitTopLevel(start, ','), splitTopLevel(end, ',')
	if len(ss) != len(es) {
		return "", false
	}
	out := make([]string, len(ss))
	for i := range ss {
		s := SerializeSpecified("animation-range-start", strings.TrimSpace(ss[i]))
		e := SerializeSpecified("animation-range-end", strings.TrimSpace(es[i]))
		implied := "normal"
		if f := strings.Fields(s); len(f) > 0 && timelineRangeNames[f[0]] {
			implied = f[0]
		}
		if e == implied || implied == "normal" && e == "100%" {
			out[i] = s
		} else {
			out[i] = s + " " + e
		}
	}
	return strings.Join(out, ", "), true
}
