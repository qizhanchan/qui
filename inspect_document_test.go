package qui

import (
	"errors"
	"math"
	"testing"
	"time"
)

// markLoadedForTest gives a test window the lifecycle a platform window
// reaches after its first layout and paint.
func markLoadedForTest(w *Window) {
	w.lifecycle.domContentLoaded.Store(math.Float64bits(1))
	w.lifecycle.load.Store(math.Float64bits(1))
}

// A window is ready only when every document in it is complete: a host
// reporting a navigation in flight holds wait-ready until it lands.
func TestWaitReadyWaitsForDocuments(t *testing.T) {
	w := NewTestWindow(Size{W: 100, H: 100}) // no root: nothing to repaint, so idle
	markLoadedForTest(w)
	if err := w.WaitReady(200 * time.Millisecond); err != nil {
		t.Fatalf("a loaded window without documents: %v", err)
	}
	state := DocumentLoading
	w.SetDocumentStatus("host", func() DocumentStatus {
		return DocumentStatus{URL: "https://example.test/", ReadyState: state, Pending: []string{"navigation"}}
	})
	if err := w.WaitReady(100 * time.Millisecond); !errors.Is(err, ErrWaitTimeout) {
		t.Fatalf("wait-ready while a document loads: %v, want timeout", err)
	}
	docs := w.DocumentStatuses()
	if len(docs) != 1 || docs[0].Source != "host" || docs[0].ReadyState != DocumentLoading {
		t.Fatalf("documents = %+v", docs)
	}
	state = DocumentComplete
	if err := w.WaitReady(200 * time.Millisecond); err != nil {
		t.Fatalf("wait-ready after the document completed: %v", err)
	}
	w.SetDocumentStatus("host", nil)
	if len(w.DocumentStatuses()) != 0 {
		t.Fatal("SetDocumentStatus(nil) left the status registered")
	}
}

// A page window knows the window that shows it; the host lists it as
// shown until the page is hidden; and a selector that misses in the host
// says it matches in the page (without acting there).
func TestPageWindowTreeAndCrossWindowHint(t *testing.T) {
	th := NewPageThread("test")
	defer th.Close()
	box := newPageTestBox()
	box.SetID("inpage")
	ready := make(chan *Window, 1)
	h := th.NewPageHost(PageHostConfig{Width: 100, Height: 100, Setup: func(w *Window) {
		w.SetRoot(box)
		ready <- w
	}})
	var page *Window
	select {
	case page = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("page window never built")
	}
	host := NewTestWindow(Size{W: 200, H: 200})
	view := NewPageView(h)
	host.SetRoot(view)
	view.Layout(Rect{W: 200, H: 200})

	if got, shown := page.EmbeddingWindow(); got != host || !shown {
		t.Fatalf("EmbeddingWindow = %v, %v; want the host, shown", got, shown)
	}
	if got := host.ShownPageWindows(); len(got) != 1 || got[0] != page {
		t.Fatalf("ShownPageWindows = %v", got)
	}
	page.SetTargetInfo(TargetInfo{URL: "https://example.test/", Title: "Example"})
	if info := page.TargetInfo(); info.URL != "https://example.test/" || info.Title != "Example" {
		t.Fatalf("TargetInfo = %+v", info)
	}

	err := host.noMatchHere("#inpage")
	var pe *ProtocolError
	if !errors.As(err, &pe) || pe.Reason != "no_match" {
		t.Fatalf("noMatchHere = %v", err)
	}
	in, _ := pe.Data["matchesIn"].([]WindowMatches)
	if len(in) != 1 || in[0].Target != page.TargetID() || in[0].Count != 1 || in[0].Title != "Example" {
		t.Fatalf("matchesIn = %+v, want the page window", pe.Data["matchesIn"])
	}

	h.SetHidden(true)
	if _, shown := page.EmbeddingWindow(); shown {
		t.Fatal("a hidden page still reports shown")
	}
	if got := host.ShownPageWindows(); len(got) != 0 {
		t.Fatalf("ShownPageWindows with the page hidden = %v", got)
	}
}

type perpetualTestAnimator struct{ perpetual bool }

func (a *perpetualTestAnimator) Tick(time.Time) (Rect, bool) { return Rect{}, false }
func (a *perpetualTestAnimator) Stop()                       {}
func (a *perpetualTestAnimator) Perpetual() bool             { return a.perpetual }

// Readiness waits for animations that will end, not for perpetual ones
// (a CSS iteration-count: infinite would hold it forever).
func TestWaitReadyIgnoresPerpetualAnimations(t *testing.T) {
	w := NewTestWindow(Size{W: 100, H: 100})
	markLoadedForTest(w)
	w.RegisterAnimator(&perpetualTestAnimator{perpetual: true})
	if st := w.IdleState(); st.PerpetualAnimators != 1 || !st.IsSettled() || st.IsIdle() {
		t.Fatalf("perpetual animator: %+v (settled %v, idle %v)", st, st.IsSettled(), st.IsIdle())
	}
	if err := w.WaitReady(300 * time.Millisecond); err != nil {
		t.Fatalf("wait-ready with only a perpetual animation: %v", err)
	}
	w.RegisterAnimator(&perpetualTestAnimator{})
	if st := w.IdleState(); st.IsSettled() {
		t.Fatalf("a finite animation in progress counts as settled: %+v", st)
	}
	if err := w.WaitReady(100 * time.Millisecond); !errors.Is(err, ErrWaitTimeout) {
		t.Fatalf("wait-ready during a finite animation: %v, want timeout", err)
	}
}

// A requestAnimationFrame loop is a perpetual animation too: it brings
// work every frame (Stripe's script-driven hero posts style flushes and
// tile jobs each frame), and readiness must not wait for that to stop.
func TestWaitReadyAcceptsAFrameLoop(t *testing.T) {
	w := NewTestWindow(Size{W: 100, H: 100})
	markLoadedForTest(w)
	var loop func(time.Time)
	loop = func(time.Time) {
		w.RequestAnimationFrame(loop)
		w.PostJob(func() {}) // the frame's own follow-up work
	}
	w.RequestAnimationFrame(loop)
	now := time.Now()
	for i := 0; i < frameLoopStreak+2; i++ {
		w.lastRAFWall = time.Time{}
		now = now.Add(16 * time.Millisecond)
		w.runAnimationFrames(now)
	}
	st := w.IdleState()
	if !st.FrameLoop || st.PendingJobs == 0 || !st.IsSettled() {
		t.Fatalf("rAF loop with per-frame jobs: %+v (settled %v)", st, st.IsSettled())
	}
	// One frame callback is not a loop.
	w2 := NewTestWindow(Size{W: 100, H: 100})
	w2.RequestAnimationFrame(func(time.Time) {})
	w2.PostJob(func() {})
	w2.runAnimationFrames(time.Now())
	if st := w2.IdleState(); st.FrameLoop || st.IsSettled() {
		t.Fatalf("a single frame callback with a job counts as settled: %+v", st)
	}
}
