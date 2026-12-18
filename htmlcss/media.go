package htmlcss

import (
	"math"
	"sync/atomic"
)

// Media Queries 4 / Conditional Rules / Container Queries evaluation.
// Everything is decided at parse time against the viewport the document
// is laid out for (a host re-renders on resize), for a screen in light
// mode with a fine hovering pointer — a desktop browser window.

// devicePixelRatioBits holds the ratio resolution queries see
// (SetDevicePixelRatio): the display's, process-wide.
var devicePixelRatioBits atomic.Uint32

func devicePixelRatio() float32 {
	if b := devicePixelRatioBits.Load(); b != 0 {
		return math.Float32frombits(b)
	}
	return 1
}

// SetDevicePixelRatio sets the ratio `resolution` / `-webkit-device-pixel-
// ratio` media queries see.
func SetDevicePixelRatio(r float32) {
	if r > 0 {
		devicePixelRatioBits.Store(math.Float32bits(r))
	}
}

// mediaMatches evaluates a media query list: it matches when any
// comma-separated query does.
func mediaMatches(cond string, viewportW float32) bool {
	return mediaMatchesSize(cond, viewportW, defaultViewport()[1])
}

func mediaMatchesSize(cond string, viewportW, viewportH float32) bool {
	return evalMediaList(cond, mediaEnv(viewportW, viewportH))
}

func flipOp(op string) string {
	switch op {
	case "<":
		return ">"
	case "<=":
		return ">="
	case ">":
		return "<"
	case ">=":
		return "<="
	}
	return op
}

// cmpLen compares v with a CSS length (em/rem against 16px, as media
// queries do).
func cmpLen(v float32, op, length string) bool {
	l, ok := parseLength(length, 16, 0)
	if !ok {
		return false
	}
	switch op {
	case ">=":
		return v >= l
	case "<=":
		return v <= l
	case ">":
		return v > l
	case "<":
		return v < l
	case "=":
		return v == l
	}
	return false
}

// containerMatches evaluates an @container prelude (`[name] (cond)`)
// against the viewport — an upper bound for any container's size.
func containerMatches(prelude string, vw float32) bool {
	return evalContainerCondition(prelude, containerEnv(vw))
}
