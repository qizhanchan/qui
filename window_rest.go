package qui

import (
	"os"
	"time"
)

// A window at rest — nothing painted for restDelay — gives back what only
// a frame in progress needs. A page window (PageHost) lets go of its
// renderer's full-window frame: its content lives in tiles the host has
// already taken, and a page sits idle for most of its life (every
// background tab does), holding a window of pixels nobody reads. The next
// frame repaints the window's own layer in full; content tiles are not
// touched. Widgets add their own releases with AtRest.
//
// QUI_REST_RELEASE=0 keeps everything (to compare).

var (
	restDelay      = 3 * time.Second // var for tests
	restReleaseOff = os.Getenv("QUI_REST_RELEASE") == "0"
)

// frameReleaser is a renderer that can drop its frame buffer between
// frames (CPURenderer); the next Begin allocates a fresh one.
type frameReleaser interface{ ReleaseFrame() bool }

// AtRest runs fn on the UI thread the next time the window comes to rest
// (once). UI thread.
func (w *Window) AtRest(fn func()) {
	if w == nil || fn == nil {
		return
	}
	w.assertUIThread("Window.AtRest")
	w.restHooks = append(w.restHooks, fn)
	w.armRest()
}

// noteRestActivity records a painted frame. UI thread.
func (w *Window) noteRestActivity() {
	w.lastPaintAt = time.Now()
	if _, page := w.plat.(*embeddedWindow); page || len(w.restHooks) > 0 {
		w.armRest()
	}
}

func (w *Window) armRest() {
	if w.restArmed || restReleaseOff {
		return
	}
	w.restArmed = true
	w.restAfter(restDelay)
}

func (w *Window) restAfter(d time.Duration) {
	if w.restTimer == nil {
		w.restTimer = time.AfterFunc(d, func() { w.PostJob(w.rest) })
		return
	}
	w.restTimer.Reset(d)
}

// rest runs the releases if the window really sat still. UI thread (a job).
func (w *Window) rest() {
	if !w.restArmed || w.plat == nil {
		return
	}
	if wait := restDelay - time.Since(w.lastPaintAt); wait > 0 {
		w.restAfter(wait)
		return
	}
	w.restArmed = false
	hooks := w.restHooks
	w.restHooks = nil
	for _, fn := range hooks {
		fn()
	}
	if _, page := w.plat.(*embeddedWindow); page && w.dirtyRegion.IsEmpty() {
		if fr, ok := w.renderer.(frameReleaser); ok && fr.ReleaseFrame() {
			w.frameReleased = true
		}
	}
}

// restoreReleasedFrame widens a frame that paints into a released buffer
// to the whole window: the fresh buffer holds nothing. Content caches are
// left alone (unlike Invalidate). Step, before it reads the dirty region.
func (w *Window) restoreReleasedFrame() {
	// Damage that lies outside the window paints nothing: no frame yet.
	win := Rect{W: w.lastSize.W, H: w.lastSize.H}
	if !w.frameReleased || w.dirtyRegion.Intersect(win).IsEmpty() {
		return
	}
	w.frameReleased = false
	w.dirtyRegion = win
}

// restoreFrameSoon asks for the frame a released buffer no longer holds.
func (w *Window) restoreFrameSoon() {
	w.frameReleased = false
	w.dirtyRegion = Rect{W: w.lastSize.W, H: w.lastSize.H}
	w.wakeLoop()
}
