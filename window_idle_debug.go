package qui

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// QUI_DEBUG_IDLE=1 logs, once a second, what kept the main loop awake:
// how many loop iterations and Window.Steps ran, how many frames were
// painted (and how many device pixels they covered), how many jobs ran,
// and which condition in nextFrameWait asked for display cadence. A page
// that should be idle but costs CPU shows up here as a steady stream of
// steps with one dominant reason.
var debugIdle = os.Getenv("QUI_DEBUG_IDLE") == "1"

type idleDebugStats struct {
	start     time.Time
	loops     int
	steps     int
	painted   int
	paintedPx float64
	jobs      int
	tickDirty int
	layouts   int
	reasons   map[string]int
	tickers   map[string]int
	jobFuncs  map[string]int
	gaps      []time.Duration // between painted frames

	sleepTotal time.Duration
}

// idleDbgMu guards idleDbg's maps and lists: page threads run their own
// windows' Steps (and post jobs) concurrently with the UI thread.
var idleDbgMu sync.Mutex

var idleDbg = idleDebugStats{reasons: map[string]int{}, tickers: map[string]int{}, jobFuncs: map[string]int{}}

var lastPaintedFrame time.Time

// idleDebugFrame records the interval since the previous painted frame
// (gaps over 250 ms are idle time, not frames).
func idleDebugFrame(now time.Time) {
	idleDbgMu.Lock()
	defer idleDbgMu.Unlock()
	if !lastPaintedFrame.IsZero() {
		if g := now.Sub(lastPaintedFrame); g < 250*time.Millisecond {
			idleDbg.gaps = append(idleDbg.gaps, g)
		}
	}
	lastPaintedFrame = now
}

// idleDebugJob records where a posted job's closure was written.
func idleDebugJob(fn func()) {
	name := jobName(fn)
	idleDbgMu.Lock()
	idleDbg.jobFuncs[name]++
	idleDbgMu.Unlock()
}

func jobName(fn func()) string {
	name := "?"
	if f := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()); f != nil {
		name = f.Name()
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
	}
	return name
}

// longTaskThreshold is the job duration QUI_DEBUG_IDLE reports one by one
// (Chromium's long-task threshold): the UI thread could not respond to
// input for that long.
const longTaskThreshold = 50 * time.Millisecond

// runJob runs one queued job, and under QUI_DEBUG_IDLE names any that
// held the UI thread past longTaskThreshold.
func runJob(fn func()) {
	if debugHang {
		stop := watchHang(fn)
		defer stop()
	}
	if !debugIdle {
		fn()
		return
	}
	t0 := time.Now()
	fn()
	if d := time.Since(t0); d >= longTaskThreshold {
		log.Printf("qui/longtask %v job=%s", d.Round(100*time.Microsecond), jobName(fn))
	}
}

func idleDebugReason(r string) {
	if debugIdle {
		idleDbgMu.Lock()
		idleDbg.reasons[r]++
		idleDbgMu.Unlock()
	}
}

// idleDebugTicker records the concrete type of a Tickable whose Tick
// reported a dirty rect.
func idleDebugTicker(t any) {
	if debugIdle {
		name := fmt.Sprintf("%T", t)
		idleDbgMu.Lock()
		idleDbg.tickers[name]++
		idleDbgMu.Unlock()
	}
}

func idleDebugLoop(sleep time.Duration) {
	if !debugIdle {
		return
	}
	idleDbg.loops++
	if sleep < time.Hour {
		idleDbg.sleepTotal += sleep
	}
	now := time.Now()
	if idleDbg.start.IsZero() {
		idleDbg.start = now
		return
	}
	el := now.Sub(idleDbg.start)
	if el < time.Second {
		return
	}
	idleDbgMu.Lock()
	defer idleDbgMu.Unlock()
	s := &idleDbg
	gaps := ""
	if len(s.gaps) > 0 {
		sort.Slice(s.gaps, func(i, j int) bool { return s.gaps[i] < s.gaps[j] })
		pct := func(p float64) time.Duration {
			return s.gaps[int(p*float64(len(s.gaps)-1))].Round(100 * time.Microsecond)
		}
		gaps = fmt.Sprintf(" frame gap p50=%v p95=%v max=%v", pct(0.5), pct(0.95), pct(1))
	}
	jobs := ""
	if s.jobs > 100 {
		jobs = " jobfn=" + fmtCounts(s.jobFuncs)
	}
	if n := idleCompFrames.Swap(0); n > 0 {
		gaps += fmt.Sprintf(" compositor-thread frames=%d", n)
	}
	log.Printf("qui/idle %.1fs: loops=%d steps=%d painted=%d (%.2f Mpx)%s jobs=%d tickDirty=%d layouts=%d wait=%s tickers=%s%s",
		el.Seconds(), s.loops, s.steps, s.painted, s.paintedPx/1e6, gaps, s.jobs, s.tickDirty, s.layouts,
		fmtCounts(s.reasons), fmtCounts(s.tickers), jobs)
	*s = idleDebugStats{start: now, reasons: map[string]int{}, tickers: map[string]int{}, jobFuncs: map[string]int{}}
}

func fmtCounts(m map[string]int) string {
	if len(m) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] })
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s:%d", k, m[k])
	}
	return b.String()
}

// noteSlowStep logs a Step long enough to miss a 60 Hz frame, split into
// its job drain and the rest (ticks, layout, paint, present).
func noteSlowStep(start, jobsDone time.Time, jobs int) {
	total := time.Since(start)
	if total < 12*time.Millisecond {
		return
	}
	r := func(d time.Duration) time.Duration { return d.Round(100 * time.Microsecond) }
	p := stepPhase
	log.Printf("qui/idle slow step %v: jobs %d took %v, rest %v (tick %v, style+layout %v, paint %v, present %v)",
		r(total), jobs, r(jobsDone.Sub(start)), r(time.Since(jobsDone)), r(p.tick), r(p.styleLayout), r(p.paint), r(p.present))
	stepPhase = stepPhases{}
}

// stepPhases splits the Step being timed (QUI_DEBUG_IDLE).
type stepPhases struct {
	start                             time.Time
	tick, styleLayout, paint, present time.Duration
}

var stepPhase stepPhases

// debugHang (QUI_DEBUG_HANG=1) is a hang watcher in the spirit of
// Chromium's HangWatcher: a job still running after hangThreshold has the
// UI goroutine's stack printed (and again every hangThreshold), so a slow
// task shows where it spends its wall time — including time blocked
// (waiting on a lock, a channel, a GC assist) that a CPU profile misses.
var debugHang = os.Getenv("QUI_DEBUG_HANG") == "1"

const hangThreshold = time.Second

func watchHang(fn func()) (stop func()) {
	done := make(chan struct{})
	name := jobName(fn)
	t0 := time.Now()
	go func() {
		tk := time.NewTicker(hangThreshold)
		defer tk.Stop()
		for {
			select {
			case <-done:
				return
			case <-tk.C:
				buf := make([]byte, 1<<20)
				buf = buf[:runtime.Stack(buf, true)]
				// The UI goroutine is goroutine 1 (locked to the main thread).
				g1 := buf
				if i := bytes.Index(buf, []byte("goroutine 1 ")); i >= 0 {
					g1 = buf[i:]
					if j := bytes.Index(g1, []byte("\n\n")); j >= 0 {
						g1 = g1[:j]
					}
				}
				log.Printf("qui/hang job=%s running %v:\n%s", name, time.Since(t0).Round(time.Millisecond), g1)
			}
		}
	}()
	return func() { close(done) }
}
