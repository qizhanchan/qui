package qui

import (
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/qizhanchan/qui/internal/render"
)

// The tile budget (RFC 0007 C4).
//
// Everything in a window that keeps rasterized pixels around to composite
// from — a scroller's content tiles, an animated layer's child bitmaps —
// takes its memory from one budget, in three bins, after cc's TileManager
// (tile_priority.h: NOW, SOON, EVENTUALLY; tile_manager.cc
// AssignGpuMemoryToTiles hands memory out in that order until it is gone):
//
//   - now: what this frame draws. Always held while the window shows.
//   - soon: what a scroll or the next animation frames will need (the
//     prepaint area around a viewport). Held as far as the budget goes
//     after every owner's now.
//   - far: what is merely still around (tiles scrolled past, a marquee's
//     pictures off screen). Kept only in what is left after now and soon.
//
// A hidden window's budget is zero (LayerTreeHostImpl: not visible means
// bytes_limit 0 and CUTOFF_ALLOW_NOTHING): its owners give everything back,
// and raster again when it shows.
//
// Before, each scroller had a budget of its own for its prepaint area and
// each animated layer another for its bitmaps (64 MiB each), nothing was
// kept past the prepaint area however much memory was free, and a
// background tab kept all of it.
//
// QUI_TILE_BUDGET_MB sets a shown window's budget (default 96).

// TileBudget is one window's tile budget. Owners are the window's widgets;
// they reserve on that window's UI thread, the report reads from any.
type TileBudget struct {
	mu      sync.Mutex
	win     *Window
	limit   int64
	evicted bool
	uses    map[any]*tileUse
	sweep   int
}

type tileUse struct{ now, soon, far int64 }

// TileBudgetStats is a budget's state: Limit is 0 while the window's tiles
// are evicted (it is hidden).
type TileBudgetStats struct {
	Limit, Now, Soon, Far int64
	Owners                int
	Evicted               bool
}

const defaultTileBudget = 96 << 20

var tileBudgetLimit = func() int64 {
	if v, err := strconv.Atoi(os.Getenv("QUI_TILE_BUDGET_MB")); err == nil && v > 0 {
		return int64(v) << 20
	}
	return defaultTileBudget
}()

var tileBudgets = struct {
	sync.Mutex
	all map[*TileBudget]struct{}
}{all: map[*TileBudget]struct{}{}}

// TileBudget is w's tile budget. UI thread of w.
func (w *Window) TileBudget() *TileBudget {
	if w.tileBudget == nil {
		w.tileBudget = &TileBudget{win: w, limit: tileBudgetLimit, uses: map[any]*tileUse{}}
		tileBudgets.Lock()
		tileBudgets.all[w.tileBudget] = struct{}{}
		tileBudgets.Unlock()
	}
	return w.tileBudget
}

// closeTileBudget takes w's budget out of the report (Window.Destroy).
func (w *Window) closeTileBudget() {
	if w.tileBudget != nil {
		tileBudgets.Lock()
		delete(tileBudgets.all, w.tileBudget)
		tileBudgets.Unlock()
	}
}

// SetLimit changes the budget of the window while it shows (tests, an
// embedder that knows the device).
func (b *TileBudget) SetLimit(bytes int64) {
	b.mu.Lock()
	b.limit = bytes
	b.mu.Unlock()
}

// Evicted reports whether the window's tiles are to be given back: it is
// hidden. An owner then holds nothing — not what it would draw either —
// and makes no tiles until the window shows again.
func (b *TileBudget) Evicted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.evicted
}

// Reserve records that owner draws now bytes of tiles this frame and
// reports how many bytes it may hold beyond them: soonOK of the soon bytes
// it asks for, farOK of the far ones. Owners call it whenever what they
// need changes, at least once per frame they paint.
func (b *TileBudget) Reserve(owner any, now, soon, far int64) (soonOK, farOK int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sweep++; b.sweep >= 256 {
		b.sweep = 0
		for o := range b.uses {
			// An owner that left the window without releasing.
			if wd, ok := o.(Widget); ok && o != owner && widgetWindow(wd) != b.win {
				delete(b.uses, o)
			}
		}
	}
	u := b.uses[owner]
	if u == nil {
		u = &tileUse{}
		b.uses[owner] = u
	}
	if b.evicted {
		*u = tileUse{}
		return 0, 0
	}
	u.now = now
	var others tileUse
	for o, x := range b.uses {
		if o != owner {
			others.now += x.now
			others.soon += x.soon
			others.far += x.far
		}
	}
	clamp := func(v, max int64) int64 {
		if v < 0 {
			return 0
		}
		if v > max {
			return max
		}
		return v
	}
	avail := b.limit - others.now - now
	u.soon = clamp(avail-others.soon, soon)
	u.far = clamp(avail-others.soon-u.soon-others.far, far)
	return u.soon, u.far
}

// Release takes owner out of the budget: it holds nothing any more.
func (b *TileBudget) Release(owner any) {
	b.mu.Lock()
	delete(b.uses, owner)
	b.mu.Unlock()
}

// Stats reports the budget's state. Any goroutine.
func (b *TileBudget) Stats() TileBudgetStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := TileBudgetStats{Limit: b.limit, Owners: len(b.uses), Evicted: b.evicted}
	if b.evicted {
		s.Limit = 0
	}
	for _, u := range b.uses {
		s.Now += u.now
		s.Soon += u.soon
		s.Far += u.far
	}
	return s
}

// setTilesEvicted evicts (or allows again) the window's tiles and has all
// of it painted, so that every owner acts on it. UI thread of w.
func (w *Window) setTilesEvicted(evicted bool) {
	b := w.TileBudget()
	b.mu.Lock()
	changed := b.evicted != evicted
	b.evicted = evicted
	b.mu.Unlock()
	if changed {
		w.InvalidateCompositeRect(Rect{W: w.lastSize.W, H: w.lastSize.H})
	}
}

// hiddenTileGrace is how long a page stays hidden before its tiles are
// evicted: flipping through tabs does not raster each one again.
var hiddenTileGrace = 5 * time.Second

// SetHiddenTileGraceForTest changes hiddenTileGrace and returns a function
// that restores it.
func SetHiddenTileGraceForTest(d time.Duration) (restore func()) {
	old := hiddenTileGrace
	hiddenTileGrace = d
	return func() { hiddenTileGrace = old }
}

// noteHiddenForTiles follows the page's visibility with its tile budget.
func (h *PageHost) noteHiddenForTiles(hidden bool) {
	apply := func() {
		h.thread.post(func() {
			if w := h.win; w != nil && !h.closed.Load() && h.hidden.Load() == hidden {
				w.setTilesEvicted(hidden)
			}
		})
		h.thread.wake()
	}
	if !hidden || hiddenTileGrace <= 0 {
		apply()
		return
	}
	time.AfterFunc(hiddenTileGrace, apply)
}

func init() {
	render.RegisterMemLine("tile-budget", func() string {
		tileBudgets.Lock()
		list := make([]*TileBudget, 0, len(tileBudgets.all))
		for b := range tileBudgets.all {
			list = append(list, b)
		}
		tileBudgets.Unlock()
		if len(list) == 0 {
			return ""
		}
		var t TileBudgetStats
		evicted := 0
		for _, b := range list {
			s := b.Stats()
			t.Limit += s.Limit
			t.Now += s.Now
			t.Soon += s.Soon
			t.Far += s.Far
			t.Owners += s.Owners
			if s.Evicted {
				evicted++
			}
		}
		mb := func(v int64) string { return fmt.Sprintf("%.1fM", float64(v)/(1<<20)) }
		return fmt.Sprintf("limit=%s used=%s (now %s, soon %s, far %s) owners=%d windows=%d evicted=%d",
			mb(t.Limit), mb(t.Now+t.Soon+t.Far), mb(t.Now), mb(t.Soon), mb(t.Far), t.Owners, len(list), evicted)
	})
}
