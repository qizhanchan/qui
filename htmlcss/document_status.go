package htmlcss

import (
	"sort"
	"sync"
	"weak"

	"github.com/qizhanchan/qui"
)

// Document load state for the agent (RFC 0008 §3.3): each StyleEngine is
// one document. It is interactive once its tree is built and styled, and
// complete when no resource it asked the ResourceLoader for is still in
// flight (images, background and mask images). Only documents whose tree
// is in the window count, so a navigated-away document cannot hold
// readiness hostage.

func init() {
	qui.RegisterDocumentStatusProvider(documentStatuses)
}

var (
	enginesMu sync.Mutex
	engines   []weak.Pointer[StyleEngine]
)

// registerEngine records eng for the document-status provider. The
// registry holds it weakly: a document nobody references is collected.
func registerEngine(eng *StyleEngine) {
	enginesMu.Lock()
	defer enginesMu.Unlock()
	live := engines[:0]
	for _, p := range engines {
		if p.Value() != nil {
			live = append(live, p)
		}
	}
	engines = append(live, weak.Make(eng))
}

// pendingRequest is one resource request that answered Pending.
type pendingRequest struct{ src string }

// notePending records a request still in flight and returns the callback
// that clears it. UI goroutine (loadExternal runs while styling).
func (eng *StyleEngine) notePending(src string) func() {
	if eng == nil {
		return func() {}
	}
	r := &pendingRequest{src: src}
	if eng.pendingLoads == nil {
		eng.pendingLoads = map[*pendingRequest]struct{}{}
	}
	eng.pendingLoads[r] = struct{}{}
	return func() { delete(eng.pendingLoads, r) }
}

// documentStatuses is the provider: every engine with a root in w.
func documentStatuses(w *qui.Window) []qui.DocumentStatus {
	enginesMu.Lock()
	var live []*StyleEngine
	for _, p := range engines {
		if e := p.Value(); e != nil {
			live = append(live, e)
		}
	}
	enginesMu.Unlock()
	var out []qui.DocumentStatus
	for _, eng := range live {
		// Another window's engine belongs to another goroutine (a page
		// thread): read nothing of it.
		if eng.ownerWin.Load() != w || !eng.inWindow(w) {
			continue
		}
		st := qui.DocumentStatus{Source: "htmlcss", ReadyState: qui.DocumentComplete}
		if len(eng.pendingLoads) > 0 {
			st.ReadyState = qui.DocumentInteractive
			seen := map[string]bool{}
			for r := range eng.pendingLoads {
				if !seen[r.src] {
					seen[r.src] = true
					st.Pending = append(st.Pending, r.src)
				}
			}
			sort.Strings(st.Pending)
			if len(st.Pending) > 20 {
				st.Pending = append(st.Pending[:20], "…")
			}
		}
		out = append(out, st)
	}
	return out
}

// inWindow reports whether one of eng's roots is in w's tree.
func (eng *StyleEngine) inWindow(w *qui.Window) bool {
	if eng.root != nil && w.ContainsWidget(eng.root) {
		return true
	}
	found := false
	eng.eachRoot(func(r *El) bool {
		found = w.ContainsWidget(r)
		return !found
	})
	if found {
		return true
	}
	return false
}
