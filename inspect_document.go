package qui

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Documents in a window, for the agent (RFC 0008 §3.3).
//
// A window is ready when it is idle AND every document in it has loaded.
// What a "document" is belongs to the layers above: htmlcss reports each
// element tree it styles (a provider, consulted per call), and a host
// that navigates — q-browser — reports its page's navigation state on the
// window it renders into (SetDocumentStatus). Root only combines them, so
// one definition of ready holds for every app: a native app has no
// documents and is ready when idle, as before.

// Document ready states, as document.readyState.
const (
	DocumentLoading     = "loading"
	DocumentInteractive = "interactive"
	DocumentComplete    = "complete"
)

// DocumentStatus is one document's load state.
type DocumentStatus struct {
	// Source names who reports it: "htmlcss", or a host's key.
	Source string `json:"source"`
	// URL is the document's address when it has one.
	URL string `json:"url,omitempty"`
	// ReadyState is loading | interactive | complete.
	ReadyState string `json:"readyState"`
	// Pending lists what the document still waits for (resource URLs, or
	// a host's step: "navigation", "load event").
	Pending []string `json:"pending,omitempty"`
}

// DocumentStatusProvider reports the documents a subpackage renders in
// w. It runs on w's UI goroutine.
type DocumentStatusProvider func(w *Window) []DocumentStatus

var (
	docProvidersMu sync.Mutex
	docProviders   []DocumentStatusProvider
)

// RegisterDocumentStatusProvider adds a provider consulted by
// Window.DocumentStatuses. htmlcss registers one from init.
func RegisterDocumentStatusProvider(p DocumentStatusProvider) {
	if p == nil {
		return
	}
	docProvidersMu.Lock()
	docProviders = append(docProviders, p)
	docProvidersMu.Unlock()
}

// SetDocumentStatus sets (fn != nil) or clears (fn == nil) a host's own
// status for the window under key — q-browser reports its tab's
// navigation here: loading until the response is rendered, interactive
// until the page's load event, then complete. fn runs on the window's UI
// goroutine. Any goroutine.
func (w *Window) SetDocumentStatus(key string, fn func() DocumentStatus) {
	if w == nil {
		return
	}
	w.docStatusMu.Lock()
	defer w.docStatusMu.Unlock()
	if fn == nil {
		delete(w.docStatus, key)
		return
	}
	if w.docStatus == nil {
		w.docStatus = map[string]func() DocumentStatus{}
	}
	w.docStatus[key] = fn
}

// DocumentStatuses reports every document in the window: the hosts'
// (sorted by key), then the providers'. UI goroutine only.
func (w *Window) DocumentStatuses() []DocumentStatus {
	if w == nil {
		return nil
	}
	w.docStatusMu.Lock()
	keys := make([]string, 0, len(w.docStatus))
	for k := range w.docStatus {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fns := make([]func() DocumentStatus, len(keys))
	for i, k := range keys {
		fns[i] = w.docStatus[k]
	}
	w.docStatusMu.Unlock()
	var out []DocumentStatus
	for i, fn := range fns {
		st := fn()
		if st.Source == "" {
			st.Source = keys[i]
		}
		out = append(out, st)
	}
	docProvidersMu.Lock()
	providers := append([]DocumentStatusProvider(nil), docProviders...)
	docProvidersMu.Unlock()
	for _, p := range providers {
		out = append(out, p(w)...)
	}
	return out
}

// DocumentStatusesSynced is DocumentStatuses from any goroutine.
func (w *Window) DocumentStatusesSynced() ([]DocumentStatus, error) {
	var out []DocumentStatus
	err := w.synchronously(func() error { out = w.DocumentStatuses(); return nil })
	return out, err
}

// documentsComplete reports whether every document in the window is
// complete. Any goroutine (a UI hop).
func (w *Window) documentsComplete() bool {
	docs, err := w.DocumentStatusesSynced()
	if err != nil {
		return false
	}
	for _, d := range docs {
		if d.ReadyState != DocumentComplete {
			return false
		}
	}
	return true
}

// TargetInfo is what a host tells the protocol about a window's content:
// the document it shows. Empty fields fall back to the window's own
// (title) or a qui:// address.
type TargetInfo struct {
	URL   string
	Title string
}

// SetTargetInfo records the document a window shows (q-browser: the
// tab's URL and title on its page window), for Target.getTargets and the
// snapshot header. Any goroutine.
func (w *Window) SetTargetInfo(info TargetInfo) {
	if w == nil {
		return
	}
	w.targetInfo.Store(&info)
}

// TargetInfo returns what SetTargetInfo recorded, with the window's own
// title when the host gave none. Any goroutine.
func (w *Window) TargetInfo() TargetInfo {
	var info TargetInfo
	if w == nil {
		return info
	}
	if p := w.targetInfo.Load(); p != nil {
		info = *p
	}
	if info.Title == "" {
		info.Title = w.Title()
	}
	return info
}

// EmbeddingWindow returns, for a page window (PageHost), the window whose
// PageView shows it and whether the page is shown there now (its host is
// not hidden — a background tab is). Nil for any other window, or before
// the view has been laid out. Any goroutine.
func (w *Window) EmbeddingWindow() (*Window, bool) {
	if w == nil || !w.isPageWindow {
		return nil, false
	}
	w.platMu.RLock()
	plat := w.plat
	w.platMu.RUnlock()
	pw, ok := plat.(*embeddedWindow)
	if !ok || pw.host == nil {
		return nil, false
	}
	v := pw.host.view.Load()
	if v == nil {
		return nil, false
	}
	host := v.win.Load()
	return host, host != nil && !pw.host.hidden.Load() && !pw.host.closed.Load()
}

// ShownPageWindows returns the page windows shown in w right now, in
// target order. Any goroutine.
func (w *Window) ShownPageWindows() []*Window {
	var out []*Window
	for _, p := range PageWindows() {
		if host, shown := p.EmbeddingWindow(); shown && host == w {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return atomic.LoadUint64(&out[i].targetSeq) < atomic.LoadUint64(&out[j].targetSeq)
	})
	return out
}

// crossWindowWait bounds each window's answer when a failed selector is
// tried in the other windows: a busy page thread must not stall the
// error.
const crossWindowWait = 400 * time.Millisecond

// WindowMatches is how many nodes a selector matches in another window.
type WindowMatches struct {
	Target string `json:"target"`
	Title  string `json:"title,omitempty"`
	Count  int    `json:"count" desc:"matches, counted up to 100"`
}

// matchesElsewhere tries selector, read-only, in every live window but w
// (page windows included), and reports where it matches. Windows that do
// not answer within crossWindowWait are skipped. At most 16 windows.
func (w *Window) matchesElsewhere(selector string) []WindowMatches {
	var others []*Window
	for _, x := range allLiveWindows() {
		if x != w && len(others) < 16 {
			others = append(others, x)
		}
	}
	type answer struct {
		i int
		n int
	}
	ch := make(chan answer, len(others))
	for i, x := range others {
		go func() {
			done := make(chan int, 1)
			x.PostPriorityJob(func() {
				nodes, err := x.FindNodes(selector)
				if err != nil {
					done <- 0
					return
				}
				done <- min(len(nodes), 100)
			})
			select {
			case n := <-done:
				ch <- answer{i, n}
			case <-time.After(crossWindowWait):
				ch <- answer{i, 0}
			}
		}()
	}
	counts := make([]int, len(others))
	for range others {
		a := <-ch
		counts[a.i] = a.n
	}
	var out []WindowMatches
	for i, x := range others {
		if counts[i] > 0 {
			out = append(out, WindowMatches{Target: x.TargetID(), Title: x.TargetInfo().Title, Count: counts[i]})
		}
	}
	return out
}

// ContainsWidget reports whether x is in w's tree: under its root or one
// of its overlays. UI goroutine only.
func (w *Window) ContainsWidget(x Widget) bool {
	if w == nil || x == nil {
		return false
	}
	top := x
	for p := x.Parent(); p != nil; p = p.Parent() {
		top = p
	}
	if top == w.root {
		return true
	}
	for _, ov := range w.overlays {
		if top == ov {
			return true
		}
	}
	return false
}
