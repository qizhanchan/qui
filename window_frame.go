package qui

import (
	"image"
	"log"
	"slices"
	"time"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/render"
)

// paintDebugEnabled turns on QUI_DEBUG_PAINT=1 diagnostics: logs when a
// frame's repaint is promoted from scoped dirty rects to a full-window
// repaint because the layout pass moved a widget, naming the first mover.
// Use it to find what keeps a supposedly-idle window repainting.
var paintDebugEnabled = envFlag("QUI_DEBUG_PAINT")

// Invalidate marks the entire window as needing a redraw on the next frame.
// Use this when the change area is unknown or spans the whole window
// (theme change, global resize, uncertain event side-effects).
func (w *Window) Invalidate() {
	if w == nil {
		return
	}
	w.assertUIThread("Window.Invalidate")
	if debugDamage {
		// The whole window, content caches included: name who asked.
		w.noteDamage("window:"+damageCallerAt(1), Rect{W: w.lastSize.W, H: w.lastSize.H})
	}
	w.dirtyRegion = Rect{W: w.lastSize.W, H: w.lastSize.H}
	w.contentDirtyAll = true
}

// resizeTo records a logical window-size change and wakes both layout
// and paint. Step calls this defensively because GLFW may deliver size
// and framebuffer callbacks in platform-specific orders during live
// window drags.
func (w *Window) resizeTo(size Size) {
	if w == nil {
		return
	}
	w.assertUIThread("Window.resizeTo")
	if w.lastSize.W == size.W && w.lastSize.H == size.H {
		return
	}
	w.lastSize = size
	w.noteResizeProtocol(size)
	w.Invalidate()
	w.InvalidateLayout()
	// Defer the overlay notification until AFTER this frame's layout pass:
	// an overlay anchored to a widget in the main tree (a dropdown pinned
	// to a button) needs the trigger's NEW bounds to re-place correctly,
	// and those only refresh once root.Layout runs later in Step.
	w.overlayResizePending = true
}

// InvalidateRect marks a sub-region as dirty. The region is unioned into
// the current dirty region so multiple calls within a single frame
// accumulate. Coordinates are in logical (post-layout) window space.
func (w *Window) InvalidateRect(r Rect) {
	if w == nil || r.IsEmpty() || w.noInvalidation > 0 {
		return
	}
	w.assertUIThread("Window.InvalidateRect")
	if debugDamage {
		if w.damageNoted > 0 {
			w.damageNoted-- // attributed to its widget already
		} else {
			w.noteDamage(damageCaller(), r)
		}
	}
	w.unionDirty(r)
}

// noteBoundsChange records that a widget's layout bounds changed (see
// BaseWidget.Layout). During the frame's layout pass this flags the
// frame for a full repaint; outside the pass (caller-positioned
// overlays, programmatic Layout calls, tests) the widget's old and new
// paint extents are invalidated directly so the move is visible without
// a layout pass to promote it.
func (w *Window) noteBoundsChange(self Widget, oldRect, oldPaint, newPaint Rect) {
	if w == nil {
		return
	}
	w.assertUIThread("Window.noteBoundsChange")
	if w.inLayoutPass {
		if _, seen := w.jitterSeen[self]; seen {
			return
		}
		// Sub-pixel jitter (float text advances make flex hand a widget
		// 581.95px one frame and 582px the next) must not promote the
		// whole frame: both extents cover the same pixels, so repainting
		// them in place is exact. Only a real move (≥ boundsEpsilon on
		// some edge) needs the full repaint.
		//
		// The repaint waits for the end of the pass, like a real move's: a
		// box laid out twice in one pass may end exactly where it started,
		// and then nothing of it changed. A fixed box is — placed by its
		// container, then against the viewport — and when both places show
		// the same pixels (a box as large as the window: YouTube's hidden
		// guide drawer and its scrim) each layout pass used to repaint the
		// whole window twice.
		if _, moved := w.movedFirst[self]; !moved && rectsNearlyEqual(oldPaint, newPaint, boundsEpsilon) {
			if len(w.jitters) < maxJitterRects {
				if w.jitterSeen == nil {
					w.jitterSeen = map[Widget]struct{}{}
				}
				w.jitterSeen[self] = struct{}{}
				w.jitters = append(w.jitters, jitterEntry{w: self, rect: oldRect, paint: oldPaint})
				return
			}
			w.InvalidateRect(oldPaint)
			w.InvalidateRect(newPaint)
			return
		}
		// A real move: the widget's extent before the pass is kept, and
		// after the pass its final extent is compared with it (a box laid
		// out twice in one pass — a fixed box placed by its container,
		// then against the viewport — may end where it started). Kept as
		// a list while it is short; past it the rest are one rectangle
		// around their extents (boundsChanged, movedUnion).
		if w.movedFirst == nil {
			w.movedFirst = map[Widget]int{}
		}
		if _, seen := w.movedFirst[self]; seen {
			return
		}
		if len(w.movedRects) < maxMovedRects {
			w.movedFirst[self] = len(w.movedRects)
			w.movedRects = append(w.movedRects, oldPaint)
			w.movedWidgets = append(w.movedWidgets, self)
			return
		}
		if !w.boundsChanged && paintDebugEnabled.Load() {
			log.Printf("qui: more than %d moved boxes: the rest repaint as one rectangle; first of them: %+v -> %+v", len(w.movedRects), oldPaint, newPaint)
		}
		w.boundsChanged = true
		w.movedUnion = w.movedUnion.Union(oldPaint).Union(newPaint)
		return
	}
	w.InvalidateRect(oldPaint)
	w.InvalidateRect(newPaint)
}

// boundsEpsilon is the logical-pixel threshold below which a bounds
// change counts as sub-pixel jitter rather than a move. Real layout
// changes shift widgets by whole pixels; float text measurement noise
// is in the hundredths.
const boundsEpsilon = 0.25

// maxMovedRects bounds the moved extents a layout pass repaints one by
// one; the moves past it repaint as one rectangle around them.
//
// (They used to repaint the whole window, which is also "all content
// changed" to every content cache: a page whose late images push a column
// of boxes down — a news front page while it scrolls — had every tile it
// held rasterized again, several times a second, where only the tiles the
// moved boxes touch had changed: the ones above them, and to their sides,
// had not.)
const maxMovedRects = 128

// flushMovedRects repaints what the layout pass moved: each moved
// widget's extent before the pass and after it, when they differ.
func (w *Window) flushMovedRects() {
	for _, j := range w.jitters {
		if j.w.Bounds() == j.rect {
			continue // laid out again where it was: nothing changed
		}
		now := Rect{}
		if o, ok := j.w.(interface{ Window() *Window }); ok && o.Window() == w {
			now = DamageBoundsInWindow(j.w)
		}
		if debugDamage {
			// Named here: InvalidateRect below would only say "caller".
			w.noteDamage("jitter:"+damageLabel(j.w), now)
		}
		w.InvalidateRectFrom(j.w, j.paint)
		w.InvalidateRectFrom(j.w, now)
	}
	for i, wd := range w.movedWidgets {
		old := w.movedRects[i]
		now := Rect{}
		if o, ok := wd.(interface{ Window() *Window }); ok && o.Window() == w {
			now = DamageBoundsInWindow(wd)
		}
		if rectsNearlyEqual(old, now, boundsEpsilon) {
			continue
		}
		w.InvalidateRectFrom(wd, old)
		w.InvalidateRectFrom(wd, now)
	}
	if w.boundsChanged {
		w.InvalidateRect(w.movedUnion)
	}
	w.resetMoved()
}

func (w *Window) resetMoved() {
	w.movedUnion = Rect{}
	w.movedRects = w.movedRects[:0]
	clear(w.movedWidgets)
	w.movedWidgets = w.movedWidgets[:0]
	clear(w.movedFirst)
	clear(w.jitters)
	w.jitters = w.jitters[:0]
	clear(w.jitterSeen)
}

// jitterEntry is a widget whose bounds changed by less than boundsEpsilon
// during the layout pass: its rectangle and paint extent before the pass.
type jitterEntry struct {
	w           Widget
	rect, paint Rect
}

// maxJitterRects bounds the jitters a layout pass settles at its end; past
// it they repaint at once.
const maxJitterRects = 256

// rectsNearlyEqual reports whether every edge of a and b is within eps.
func rectsNearlyEqual(a, b Rect, eps float32) bool {
	return render.AbsF(a.X-b.X) <= eps && render.AbsF(a.Y-b.Y) <= eps &&
		render.AbsF(a.X+a.W-b.X-b.W) <= eps && render.AbsF(a.Y+a.H-b.Y-b.H) <= eps
}

// RegisterAnimator adds an Animator to the window. The animator's
// Tick is invoked once per frame; when Tick reports done=true the
// animator is removed. Register forces an immediate paint so the
// first Tick observes a non-zero elapsed on frame 2.
//
// Animators keep the loop at display cadence only while frames are being
// painted. One that stays registered without changing anything is
// throttled to a slow poll after a short grace and logged (see window_idle.go):
// drain goroutine results with PostJob rather than from a Tick, and wake
// for a known moment with RequestTickAt.
func (w *Window) RegisterAnimator(a Animator) {
	if w == nil || a == nil {
		return
	}
	w.assertUIThread("Window.RegisterAnimator")
	w.animators = append(w.animators, a)
	// Each Tick reports the damage the animator causes, so registering one
	// only wakes the loop — invalidating the whole window here made every
	// smooth scroll or reactive flush re-rasterize all cached content.
	w.animQuietSince = time.Time{}
	w.tickWanted = true
	w.wakeLoop()
}

// minRAFGap bounds frame callbacks to display rate when the frame clock
// is off (QUI_FRAME_CLOCK=0) and frame times never repeat.
const minRAFGap = 8 * time.Millisecond

// rafSlack is how much earlier than a full refresh period after the last
// run frame callbacks may run again (wake-up jitter).
const rafSlack = 1500 * time.Microsecond

// RequestAnimationFrame runs fn once at the start of the next frame, with
// the frame's time (the display-aligned frame clock), before animators
// tick and before style, layout and paint — the frame then shows what fn
// changed. It is the window's counterpart of the web's
// requestAnimationFrame: a host runs its frame callbacks from it so they
// keep display cadence. Requesting a frame keeps the loop at display
// cadence for that frame only; it invalidates nothing. UI thread only.
func (w *Window) RequestAnimationFrame(fn func(now time.Time)) {
	if w == nil || fn == nil {
		return
	}
	w.assertUIThread("Window.RequestAnimationFrame")
	w.rafCallbacks = append(w.rafCallbacks, fn)
}

// runAnimationFrames runs the frame callbacks requested before this frame;
// ones they request run next frame.
func (w *Window) runAnimationFrames(now time.Time) {
	if len(w.rafCallbacks) == 0 {
		return
	}
	// Once per frame: a Step woken early (by a job, an event) within the
	// same display period shares its frame time and runs no callbacks —
	// they wait for the next period, as a browser's wait for BeginFrame.
	// Gated on wall time, not on the frame clock: a Step woken by a job
	// between two vsyncs can take the next frame time early, and the vsync
	// Step after it would then share it and skip the callbacks a period.
	period := time.Duration(w.refreshPeriod.Load())
	if period <= 0 {
		period = defaultRefreshPeriod
	}
	if !w.lastRAFWall.IsZero() && time.Since(w.lastRAFWall) < max(period-rafSlack, minRAFGap) {
		return
	}
	w.lastRAF, w.lastRAFWall = now, time.Now()
	cbs := w.rafCallbacks
	w.rafCallbacks = nil
	for _, fn := range cbs {
		fn(now)
	}
	if len(w.rafCallbacks) > 0 {
		w.rafStreak++
	} else {
		w.rafStreak = 0
	}
}

// frameLoopStreak is how many frames in a row a requestAnimationFrame loop
// must run before it counts as a perpetual animation (half a second).
const frameLoopStreak = 30

// tickAnimators ticks every currently-registered animator once, prunes
// any that reported done=true, and carries forward animators that were
// registered DURING a Tick (e.g. reactive's RequestRender path —
// state setter → RegisterAnimator — that commonly fires from inside
// another animator's Tick when async results bridge back into reactive
// state). Newcomers are appended past the walk and first tick next Step.
//
// The walk only ever nils slots (done animators here, unregistered ones
// in UnregisterAnimator) and compacts once it's over, so a Tick may
// register or unregister any animator without disturbing the walk.
func (w *Window) tickAnimators(now time.Time) {
	if len(w.animators) == 0 {
		return
	}
	w.tickingAnimators = true
	n := len(w.animators)
	for i := 0; i < n; i++ {
		a := w.animators[i]
		if a == nil { // unregistered by an earlier Tick this pass
			continue
		}
		dirty, done := a.Tick(now)
		if aw, ok := a.(WidgetAnimator); ok {
			w.damageSrc = aw.AnimatedWidget()
		}
		if debugDamage && !dirty.IsEmpty() {
			w.noteTickDamage("anim", a, w.damageSrc, dirty)
		}
		if ca, ok := a.(CompositeAnimator); ok && ca.CompositeOnlyDamage() {
			w.compositeOnlyInv++
			w.unionDirty(dirty)
			w.compositeOnlyInv--
		} else {
			w.unionDirty(dirty)
		}
		w.damageSrc = nil
		if done {
			w.animators[i] = nil
		}
	}
	w.tickingAnimators = false
	end := 0
	for _, a := range w.animators {
		if a != nil {
			w.animators[end] = a
			end++
		}
	}
	// Zero the tail so removed animators can be GC'd.
	clear(w.animators[end:])
	w.animators = w.animators[:end]
}

// UnregisterAnimator removes an animator before it signals done.
// Safe to call on an animator that's already been pruned.
func (w *Window) UnregisterAnimator(a Animator) {
	if w == nil || a == nil {
		return
	}
	w.assertUIThread("Window.UnregisterAnimator")
	for i, existing := range w.animators {
		if existing == a {
			if w.tickingAnimators {
				// tickAnimators compacts the slice once its walk ends.
				w.animators[i] = nil
				return
			}
			w.animators = append(w.animators[:i], w.animators[i+1:]...)
			return
		}
	}
}

// InvalidateLayout forces the next Step to run Measure + Layout on
// the tree, discarding every cached measurement. Use when changing a
// widget's size-affecting state from outside the normal invalidation path
// (e.g., programmatic edits without a wrapping Container.AddChild or
// widget SetText), and for changes that reach every widget at once.
func (w *Window) InvalidateLayout() {
	if w == nil {
		return
	}
	w.assertUIThread("Window.InvalidateLayout")
	invalidateAllMeasures()
	// Overlays too: a theme or locale switch re-measures their text, and
	// relayoutDirtyOverlays only revisits overlays flagged dirty.
	for _, ov := range w.overlays {
		ov.InvalidateLayout()
	}
	if w.root == nil {
		return
	}
	w.root.InvalidateLayout()
}

// SetRenderer assigns the renderer implementation.
func (w *Window) SetRenderer(renderer Renderer) {
	if w == nil {
		return
	}
	w.assertUIThread("Window.SetRenderer")
	if renderer == nil {
		w.renderer = NoopRenderer{}
		return
	}
	renderer = w.preferredRenderer(renderer)
	if w.renderer != renderer {
		w.closeRenderer()
	}
	w.renderer = renderer
	w.applyGPUHooks()
	w.syncTransparent()
}

// syncTransparent makes the renderer of an overlay panel or a popup keep
// its framebuffer transparent where the widget tree drew nothing (a menu's
// rounded corners). Wired here — and where the window is built with its
// preferred renderer — rather than making every caller remember: the window
// already knows its kind, and forgetting produces black corners and a dark
// rim on every antialiased edge, which looks like a rendering bug rather
// than a missing call.
func (w *Window) syncTransparent() {
	if tr, ok := w.renderer.(render.TransparentRenderer); ok {
		tr.SetTransparent(w.kind == WindowOverlayPanel || w.kind == WindowPopup)
	}
}

// SetCustomRender registers a custom render hook invoked every frame.
func (w *Window) SetCustomRender(fn func(Canvas)) {
	if w == nil {
		return
	}
	w.assertUIThread("Window.SetCustomRender")
	w.onRender = fn
}

// Step advances one frame of layout and rendering.
//
// Pipeline:
//  1. Tick animation-driven widgets (e.g., cursor blink). Each Tickable
//     returns its dirty Rect; the union is merged into dirtyRegion.
//  2. If dirtyRegion is empty, return without painting — the CPU image
//     buffer and front framebuffer retain the previous frame, so the
//     screen is stable. A window with nothing changing is not even
//     Stepped: App.Run sleeps until an event or deadline (see window_idle.go).
//  3. Otherwise Measure/Layout the tree, then route Draw through a
//     clipCanvas scoped to dirtyRegion. Only pixels inside the clip are
//     touched; widgets outside the region are effectively no-ops at the
//     canvas layer. Background inside the region is reset to black so
//     text/cursor changes don't composite on top of stale pixels.
func (w *Window) Step() {
	if w == nil {
		return
	}
	w.assertUIThread("Window.Step")
	if w.plat == nil || w.inStep {
		return
	}
	w.damageEpoch++
	defer w.reportPanic("frame")
	w.inStep = true
	defer func() {
		// Whatever path the frame took — painted, nothing to paint, ended
		// early — work waiting on a finished frame sees it now.
		w.runAfterFrame()
		w.inStep = false
		w.noteAnimatorActivity(time.Now())
		if w.plat != nil {
			w.syncCompositorThread()
			w.driveCompositorOverlays()
		}
	}()
	rasterized := w.frameRasterized
	w.framePainted, w.frameRasterized = false, false
	w.paintDeferred = false

	// Drain cross-goroutine jobs (agent actions, deferred callbacks)
	// before any Tick / layout work so their state mutations show up
	// in this frame. New jobs posted during drain land in the next
	// Step — keeps frame time bounded.
	tStep := time.Now()
	nj := w.runJobs()
	if debugIdle {
		idleDbg.steps++
		idleDbg.jobs += nj
		tJobs := time.Now()
		defer func() { noteSlowStep(tStep, tJobs, nj) }()
	}
	// A job may have closed this window (app.CloseWindow / Destroy).
	if w.plat == nil {
		return
	}
	// Raw-mode wishes can change in any handler or job; keep the system
	// key tap in step.
	w.syncKeyCapture()
	// Fullscreen can change behind the app's back (traffic-light button,
	// Ctrl+Cmd+F); a change callback may close this window, ending the frame.
	if !w.pollFullscreenChange() {
		return
	}
	winW, winH := w.plat.size()
	viewport := w.noteWindowSize(winW, winH)
	w.resizeTo(viewport)
	now := time.Now()
	// A reached RequestTickAt deadline is spent; the Tickables that asked
	// for it re-request during the tick walk below if they need another.
	tickDue := !w.tickAt.IsZero() && !now.Before(w.tickAt)
	if tickDue {
		w.tickAt = time.Time{}
	}
	// Close a grace-pending tooltip before the overlay tick loop so
	// removing it doesn't mutate the slice ranged below.
	w.tickTooltip(now)
	if debugIdle {
		stepPhase = stepPhases{start: now}
	}
	frameNow := w.anim.now(w.frameTime(now))
	w.runAnimationFrames(frameNow)
	w.tickAnimators(frameNow)
	if w.root != nil && w.treeTickDue(now, w.treeTicking || tickDue) {
		td := tickWidget(w.root, now)
		w.treeTicking = !td.IsEmpty()
		if debugIdle && !td.IsEmpty() {
			idleDbg.tickDirty++
		}
		w.unionDirty(td)
	} else if rasterized || !w.dirtyRegion.IsEmpty() {
		// A frame that only painted: tick the widgets that animate
		// themselves, not the whole tree.
		td := w.tickSelfTickers(now)
		if debugIdle && !td.IsEmpty() {
			idleDbg.tickDirty++
		}
		w.unionDirty(td)
	}
	// Overlays animate independently. A popup with its own blink/timer
	// contributes its Tick Rect to the dirty region.
	for _, ov := range w.overlays {
		w.unionDirty(tickWidget(ov, now))
	}
	for _, ov := range slices.Clone(w.exitingOverlays) {
		w.unionDirty(tickWidget(ov, now))
	}
	// Deferred work that belongs to this frame (a style engine's coalesced
	// restyle after this frame's jobs mutated the DOM) runs before layout,
	// so the frame never paints the half-updated state.
	if debugIdle {
		stepPhase.tick = time.Since(now)
	}
	w.runBeforeLayout()
	// Layout caching: skip Measure+Layout unless something explicitly
	// invalidated the layout. This is the win for high-frequency
	// repaints like cursor blink — the layout hasn't changed, only
	// pixels need refreshing.
	//
	// Layout runs BEFORE the paint decision so the repaint can be
	// scoped: InvalidateLayout dirty-rects only its caller's extent; a
	// widget the relayout then MOVES has its extents before and after
	// repainted as well (flushMovedRects) — its old and new pixels, with
	// their shadows and halos. A relayout that moves nothing (text tick
	// measuring to the same size) keeps the paint clipped to the mutated
	// widget's rect.
	w.lastSize = viewport
	tLayout := time.Now()
	w.layoutPass()
	w.noteLayoutLifecycle()
	layoutDur := time.Since(tLayout)
	if debugIdle {
		stepPhase.styleLayout = time.Since(now) - stepPhase.tick
	}
	// A RequestGPURedraw is satisfied by any frame: a painted one replays
	// retained draws anyway, so only a frame with nothing dirty needs the
	// redraw-only path.
	redrawOnly := w.gpuRedraw.Swap(false)
	// An animator, Tick or layout callback may have closed the window.
	if w.plat == nil {
		return
	}
	if w.dirtyRegion.IsEmpty() {
		if redrawOnly && w.presentedThisRefresh(viewport) {
			// One frame per display refresh: the next one wakes the loop
			// (nextFrameWait sees the pending redraw).
			w.gpuRedraw.Store(true)
			return
		}
		if redrawOnly {
			t := time.Now()
			w.redrawRetainedOnly()
			if w.framePainted {
				d := time.Since(t)
				w.frameStats.add(FrameTiming{Start: now, Present: d, Total: time.Since(now), RedrawOnly: true})
			}
		}
		return
	}
	// A page window has no display to block its present on: without
	// pacing, every job that dirties it (a script's DOM write, a timer)
	// paints a frame of its own — hundreds a second for a page animating
	// from script. Paint at most once per frame interval, as Chromium's
	// BeginFrame does; the damage waits (and accumulates) for the next.
	if w.presentedThisRefresh(viewport) {
		// One frame per display refresh (window_frameclock.go): the damage
		// waits for the next, which wakes the loop.
		w.paintDeferred = true
		return
	}
	if w.pacePaints && !w.lastPagePaint.IsZero() {
		if wait := frameInterval - rafSlack - now.Sub(w.lastPagePaint); wait > 0 {
			w.RequestTickAt(now.Add(wait))
			w.paintDeferred = true
			return
		}
	}
	if w.pacePaints {
		w.lastPagePaint = now
	}
	fbWidth, fbHeight := w.plat.framebufferSize()

	// Bind the surface before anything reads the dirty region: a renderer
	// that cannot use it (device lost, surface broken) is replaced by the
	// CPU path here, and that fresh frame needs a full repaint — which
	// rendererFailed's Invalidate must reach this frame's clip rather than
	// be wiped by resetDirty at its end.
	w.bindSurface()

	// Clamp dirty region to current window bounds (a widget could return
	// a Rect that extends past a resized window).
	// Pixels a ScrollPixels moved go first: the paint below fills what the
	// move exposed. A move the renderer declines leaves stale pixels, so
	// the frame repaints everything instead.
	w.restoreReleasedFrame()
	moved := w.applyPixelScrolls()
	clip := w.dirtyRegion.Intersect(Rect{W: w.lastSize.W, H: w.lastSize.H})
	if clip.IsEmpty() {
		w.resetDirty()
		return
	}

	// Tell the renderer the true logical (point) size so GPU draws see a
	// correct GPUFrame.LogicalSize. Without this the renderer would
	// default to the framebuffer size and DPR math inside GPU draws would
	// always compute to 1×.
	if fi, ok := w.renderer.(render.FrameInfoRenderer); ok {
		fi.SetLogicalSize(w.lastSize)
	}
	var clips []Rect
	tDraw := time.Now()
	canvas := w.renderer.Begin(Size{W: float32(fbWidth), H: float32(fbHeight)})
	if canvas != nil {
		// HiDPI: push the device-pixel ratio onto the canvas state stack
		// once per frame. Every subsequent draw call sees logical inputs
		// scaled to physical pixels. The Save/RestoreTo bookends below
		// keep this DPR isolated from any state widgets push internally.
		drawCanvas := canvas
		dprID := drawCanvas.Save()
		// Dividing the framebuffer by the VIEWPORT (not the window) makes
		// this ratio dpr×zoom, so viewport zoom needs no multiply of its
		// own here — and text, GPU draws and shadows all pick it up.
		if viewport.W > 0 && viewport.H > 0 && fbWidth > 0 && fbHeight > 0 {
			scaleX := float32(fbWidth) / viewport.W
			scaleY := float32(fbHeight) / viewport.H
			if scaleX != 1 || scaleY != 1 {
				drawCanvas.Scale(scaleX, scaleY)
			}
			// Grow the dirty region out to whole PHYSICAL pixels. Widget
			// bounds are fractional, so an un-snapped dirty rect cuts through
			// the middle of an edge pixel — and the primitives disagree about
			// what that means. An AA fill covers such a pixel partially (it
			// is clipped by the float rect), while a layer composite is a
			// per-pixel blit that either writes the pixel or doesn't. The
			// mismatch shows up as a one-pixel line of whatever was UNDER the
			// widget along the dirty rect's edge — a shape's drop shadow
			// bleeding through the bottom row of a repainted menu row, say.
			// Snapping outward costs at most one pixel per edge and makes
			// every primitive agree; a partial repaint then reproduces the
			// full repaint exactly.
			clip = gfx.SnapRectOutward(clip, scaleX, scaleY)
			clips = w.paintClips(clip, Rect{W: w.lastSize.W, H: w.lastSize.H}, scaleX, scaleY)
			// Everything below is clipped to clip, so only those pixels
			// (and the ones a ScrollPixels moved) need to reach the GPU.
			if fi, ok := w.renderer.(render.FrameInfoRenderer); ok {
				fi.SetDamage(gfx.PhysicalRect(clip, scaleX, scaleY).Union(moved))
			}
			if dr, ok := w.renderer.(render.DamageRectsRenderer); ok {
				phys := make([]image.Rectangle, len(clips))
				for i, c := range clips {
					phys[i] = gfx.PhysicalRect(c, scaleX, scaleY)
				}
				dr.SetDamageRects(phys)
			}
			// The pixels a ScrollPixels moved changed too, wherever they
			// lie relative to the clips: a renderer that hands its damage
			// on as rectangles must include them.
			if md, ok := w.renderer.(render.MovedDamageRenderer); ok {
				md.SetMovedDamage(moved)
			}
		}
		if clips == nil {
			clips = []Rect{clip}
		}
		w.takeContentCarry()
		w.inPaint = true
		func() {
			w.beginPaintPass()
			for _, c := range clips {
				w.paintClip(drawCanvas, c)
			}
		}()
		w.inPaint = false
		drawCanvas.RestoreTo(dprID)
	}
	tPresent := time.Now()
	if cr, ok := w.renderer.(render.CompositorRenderer); ok {
		cr.SetFrameTime(frameNow)
	}
	w.renderer.End()
	w.present()
	w.notePresentedFrame()
	if debugIdle {
		stepPhase.paint, stepPhase.present = tPresent.Sub(tDraw), time.Since(tPresent)
	}
	{
		sx, sy := float32(fbWidth)/max(viewport.W, 1), float32(fbHeight)/max(viewport.H, 1)
		w.frameStats.add(FrameTiming{
			Start: now, Layout: layoutDur, Draw: tPresent.Sub(tDraw), Present: time.Since(tPresent),
			Total: time.Since(now),
			Dirty: dirtyArea(clips, clip, sx, sy), Full: fbWidth * fbHeight,
			Scrolled: moved.Dx() * moved.Dy(),
		})
	}
	// A popup's native shadow is computed from the alpha it drew; once the
	// card changed shape the shadow of the old shape would linger.
	if w.kind == WindowPopup {
		w.InvalidateShadow()
	}
	w.afterPaintProtocol(clip, fullRepaintClip(clip, viewport))
	if debugIdle {
		idleDbg.painted++
		idleDebugFrame(time.Now())
		idleDbg.paintedPx += float64(dirtyArea(clips, clip, float32(fbWidth)/max(viewport.W, 1), float32(fbHeight)/max(viewport.H, 1)))
	}
	w.resetDirty()
	w.framePainted, w.frameRasterized = true, true
	w.noteRestActivity()
	w.retryDroppedFrame()
	if w.onFramePainted.len() > 0 {
		for _, fn := range w.onFramePainted.snapshot() {
			fn()
		}
	}
}

// OnFramePainted registers fn to run after every frame that painted
// pixels, on the UI goroutine at the end of Step. It is the hook for work
// that only matters when something visibly changed — layout moved a box,
// the page scrolled, an animation advanced — and that should cost nothing
// while the window is idle (a browser's IntersectionObserver checks). fn
// must stay cheap; it may post jobs or request ticks.
func (w *Window) OnFramePainted(fn func()) (remove func()) {
	if w == nil || fn == nil {
		return func() {}
	}
	w.assertUIThread("Window.OnFramePainted")
	return w.onFramePainted.add(fn)
}

// runAfterFrame runs the work queued for the end of this Step. Work queued
// while it runs waits for the next Step's end.
func (w *Window) runAfterFrame() {
	if len(w.afterFrame) == 0 {
		return
	}
	fns := w.afterFrame
	w.afterFrame = nil
	for _, fn := range fns {
		fn()
	}
}

// present hands the finished frame to the platform.
//
// A WebGPU renderer has presented its own drawable already.
// Otherwise the CPU frame goes to the compositor (CALayer contents,
// XPutImage, a canvas); a surface that declines gets Present, which only
// a backend with a backbuffer of its own would implement.
func (w *Window) present() {
	if w.rendererPresentsItself() {
		return
	}
	surface := w.plat.surface()
	if surface == nil {
		return
	}
	if src, ok := w.renderer.(CPUFrameSource); ok {
		var damage image.Rectangle
		if d, ok := w.renderer.(render.FrameDamageSource); ok {
			damage = d.FrameDamage()
		}
		img := src.FrameImage()
		// A surface that keeps damage as separate rectangles (a page
		// host: its view re-uploads only the tiles they touch) gets them.
		if rs, ok := surface.(cpuRectsSurface); ok && img != nil {
			if d, ok := w.renderer.(render.FrameDamageRectsSource); ok {
				if rects := d.FrameDamageRects(); rects != nil {
					rs.presentCPURects(img, rects)
					return
				}
			}
		}
		if img != nil && surface.presentCPU(img, damage) {
			return
		}
	}
	surface.present()
}

// layoutPass runs the frame's layout work: the main tree when it is
// layout-dirty, overlay resize notification and overlay relayout — then the
// AfterLayout callbacks, which see final geometry. A callback that dirties
// layout again (a popover positioning itself against what it just measured)
// gets one more pass before paint, up to a small bound.
func (w *Window) layoutPass() {
	for pass := 0; pass < 4; pass++ {
		if w.root != nil && w.root.IsLayoutDirty() {
			w.inLayoutPass = true
			if debugIdle {
				idleDbg.layouts++
			}
			w.boundsChanged = false
			w.resetMoved()
			MeasureChild(w.root, w.lastSize)
			w.root.Layout(Rect{X: 0, Y: 0, W: w.lastSize.W, H: w.lastSize.H})
			w.root.ClearLayoutDirty()
			w.inLayoutPass = false
			w.damageEpoch++
			if widgetDebugEnabled.Load() {
				debugCheckTree(w.root)
			}
			w.flushMovedRects()
		}
		// Overlay resize handling runs AFTER the layout pass so anchored
		// overlays (dropdowns pinned to a main-tree trigger) re-place against
		// the trigger's freshly-laid-out bounds. Their reposition dirties its
		// own rects, so this must precede the empty-dirty-region early return.
		if w.overlayResizePending {
			w.overlayResizePending = false
			w.notifyOverlaysResize(w.lastSize)
		}
		// Overlays are pre-positioned by their caller, so the layout pass
		// above skips them; one whose subtree invalidated layout re-lays
		// itself out here (OverlayLayouter). Its relayout dirties its own
		// rects, so this too must precede the early return.
		w.relayoutDirtyOverlays()
		if len(w.afterLayout) == 0 {
			return
		}
		fns := w.afterLayout
		w.afterLayout = nil
		for _, fn := range fns {
			fn()
		}
		if (w.root == nil || !w.root.IsLayoutDirty()) && len(w.afterLayout) == 0 {
			return
		}
	}
}

// FlushLayout lays the main tree out now if it is layout-dirty — a
// forced synchronous layout, for code that must read fresh geometry
// between frames (a script engine's getBoundingClientRect after a DOM
// change). AfterLayout callbacks still wait for the frame. A no-op inside
// a layout pass.
func (w *Window) FlushLayout() {
	if w == nil || w.inLayoutPass || w.root == nil || !w.root.IsLayoutDirty() {
		return
	}
	w.assertUIThread("Window.FlushLayout")
	w.inLayoutPass = true
	w.boundsChanged = false
	w.resetMoved()
	MeasureChild(w.root, w.lastSize)
	w.root.Layout(Rect{X: 0, Y: 0, W: w.lastSize.W, H: w.lastSize.H})
	w.root.ClearLayoutDirty()
	w.inLayoutPass = false
	w.damageEpoch++
	// Paint what moved on the next frame.
	w.flushMovedRects()
}

// AfterLayout schedules fn to run once, right after the next layout pass
// and before that frame paints: every widget's Bounds() is final, so fn can
// measure, scroll a new row into view, or place a popover against its
// anchor. If fn invalidates layout, the window lays out again before
// painting. Runs on the UI thread; a headless test window runs it from
// LayoutForTest.
func (w *Window) AfterLayout(fn func()) {
	if w == nil || fn == nil {
		return
	}
	w.assertUIThread("Window.AfterLayout")
	w.afterLayout = append(w.afterLayout, fn)
}

// LayoutForTest runs the layout pass a frame would (main tree, overlays,
// AfterLayout callbacks) on a headless window.
func (w *Window) LayoutForTest() {
	if w == nil {
		return
	}
	w.assertUIThread("Window.LayoutForTest")
	invalidateAllMeasures()
	if w.root != nil {
		w.root.InvalidateLayout()
	}
	w.layoutPass()
}
