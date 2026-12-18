package htmlcss

import (
	"slices"
	"sync"
)

// parseMemo remembers the result of a pure parse by its input. Layout
// asks for the same few strings again and again (a grid's templates and
// its items' lines, once per measure); the tables are process-wide like
// the font and style sheet caches, and dropped whole when full.
type parseMemo[K comparable, V any] struct {
	mu sync.Mutex
	m  map[K]V
}

const parseMemoLimit = 4096

func (p *parseMemo[K, V]) get(k K, parse func() V) V {
	p.mu.Lock()
	v, ok := p.m[k]
	p.mu.Unlock()
	if ok {
		return v
	}
	v = parse() // unlocked: a track list's repeat() parses its own list
	p.mu.Lock()
	if p.m == nil || len(p.m) >= parseMemoLimit {
		p.m = map[K]V{}
	}
	p.m[k] = v
	p.mu.Unlock()
	return v
}

type trackListKey struct {
	src string
	fs  float32
}

type gridAreasParse struct {
	rows, cols int
	names      map[string][4]int
}

var (
	trackListMemo parseMemo[trackListKey, gTrackList]
	gridLineMemo  parseMemo[string, gLine]
	gridAreasMemo parseMemo[string, gridAreasParse]
)

// clone copies the list's slices: the remembered parse stays as parsed
// whatever a caller appends to its copy.
func (l gTrackList) clone() gTrackList {
	names := func(n [][]string) [][]string {
		if n == nil {
			return nil
		}
		out := make([][]string, len(n))
		for i := range n {
			out[i] = slices.Clone(n[i])
		}
		return out
	}
	l.tracks, l.autoTracks = slices.Clone(l.tracks), slices.Clone(l.autoTracks)
	l.names, l.autoNames = names(l.names), names(l.autoNames)
	l.autoPre = slices.Clone(l.autoPre)
	return l
}
