package qui

import (
	"fmt"
	"image"
	"log"
	"os"
	"sort"
	"sync"
	"time"
)

// QUI_DEBUG_FPS=1 logs, once a second while frames are being presented,
// what the user actually saw: how many frames each OS window presented and
// how far apart (a gap over two refresh periods is a dropped frame), and —
// for every PageView — how its scroll layers kept up: scenes built, commits
// adopted, how far the screen ran ahead of the page, and how many scenes
// had a tile missing in a viewport (the background shows there:
// checkerboarding) — and, the number that says how much of it the user
// saw, "blank": missing tiles as a share of the tiles the viewports needed
// over all the scenes of the second.
//
// This is the number to quote for "does scrolling hold 30 / 60 fps": the
// per-second line of QUI_DEBUG_IDLE counts repaints of the 2D layer only,
// and a scroll that is composited on the GPU repaints nothing.
var debugFPS = os.Getenv("QUI_DEBUG_FPS") == "1"

type fpsStats struct {
	mu    sync.Mutex
	start time.Time
	last  map[*Window]time.Time
	gaps  []time.Duration
	n     int

	scenes, commits, missing, wheels int
	missingTiles, neededTiles        int
	aheadMax                         int
	// missSample describes one layer that lacked tiles this second.
	missSample string
}

var fpsDbg = fpsStats{last: map[*Window]time.Time{}}

// fpsNotePresent records a presented frame of w. Any goroutine.
func fpsNotePresent(w *Window, now time.Time) {
	if !debugFPS || w == nil {
		return
	}
	if _, embedded := w.plat.(*embeddedWindow); embedded {
		return // a page window commits to its host; it presents nothing
	}
	s := &fpsDbg
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.start.IsZero() {
		s.start = now
	}
	if t, ok := s.last[w]; ok {
		if g := now.Sub(t); g < 500*time.Millisecond {
			s.gaps = append(s.gaps, g)
		}
	}
	s.last[w] = now
	s.n++
	if el := now.Sub(s.start); el >= time.Second {
		s.flushLocked(el)
		s.start = now
	}
}

func (s *fpsStats) flushLocked(el time.Duration) {
	gaps := ""
	if len(s.gaps) > 0 {
		sort.Slice(s.gaps, func(i, j int) bool { return s.gaps[i] < s.gaps[j] })
		pct := func(p float64) time.Duration {
			return s.gaps[int(p*float64(len(s.gaps)-1))].Round(100 * time.Microsecond)
		}
		over := 0
		for _, g := range s.gaps {
			if g > 34*time.Millisecond {
				over++
			}
		}
		gaps = fmt.Sprintf(" gap p50=%v p95=%v max=%v over34ms=%d", pct(0.5), pct(0.95), pct(1), over)
	}
	blank := 0.0
	if s.neededTiles > 0 {
		blank = 100 * float64(s.missingTiles) / float64(s.neededTiles)
	}
	log.Printf("qui/fps %.1fs: presented=%d (%.0f fps)%s | page: wheels=%d scenes=%d commits=%d ahead-max=%dpx missing-scenes=%d missing-tiles=%d of %d (blank %.1f%%)",
		el.Seconds(), s.n, float64(s.n)/el.Seconds(), gaps, s.wheels, s.scenes, s.commits, s.aheadMax, s.missing, s.missingTiles, s.neededTiles, blank)
	if s.missSample != "" {
		log.Printf("qui/fps   missing e.g. %s", s.missSample)
		s.missSample = ""
	}
	s.gaps = s.gaps[:0]
	s.n, s.scenes, s.commits, s.missing, s.missingTiles, s.neededTiles, s.wheels, s.aheadMax = 0, 0, 0, 0, 0, 0, 0, 0
}

// fpsNoteWheel, fpsNoteCommit and fpsNoteScene record a PageView's side: a
// wheel it scrolled itself, a commit it adopted, and a picture it put
// together — with how far that picture is ahead of the committed frame
// (device pixels) and how many tiles it lacks inside the viewports.
func fpsNoteWheel() {
	if debugFPS {
		fpsDbg.mu.Lock()
		fpsDbg.wheels++
		fpsDbg.mu.Unlock()
	}
}

func fpsNoteCommit() {
	if debugFPS {
		fpsDbg.mu.Lock()
		fpsDbg.commits++
		fpsDbg.mu.Unlock()
	}
}

func (v *PageView) fpsNoteScene() {
	if !debugFPS {
		return
	}
	ahead, miss, needed := 0, 0, 0
	sample := ""
	for i, l := range v.layers {
		if !l.f.Composited {
			continue
		}
		d := l.delta()
		ahead = max(ahead, max(abs(d.X), abs(d.Y)))
		if !l.f.Hole && (d == (image.Point{}) && (v.containerShift(i) == (image.Point{}) || v.inHole(i))) {
			// Shown from the frame, or from the tiles of the layer around
			// it: its own tiles are not drawn (drawMovedLayers).
			continue
		}
		p := v.place(i)
		n, all := p.tileCoverage(p.vp)
		needed += all
		if n > 0 {
			miss += n
			sample = fmt.Sprintf("layer %d/%d hole=%v depth=%d vp=%v origin=%v off=%v max=%v ahead=%v: %d of its tiles missing (%d held)",
				i, len(v.layers), l.f.Hole, l.f.Depth, p.vp, l.f.Origin, l.f.Offset, l.f.Max, d, n, len(l.f.Tiles))
		}
	}
	s := &fpsDbg
	s.mu.Lock()
	s.scenes++
	s.aheadMax = max(s.aheadMax, ahead)
	s.neededTiles += needed
	if miss > 0 {
		s.missing++
		s.missingTiles += miss
		s.missSample = sample
	}
	s.mu.Unlock()
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}
