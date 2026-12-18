package widgets

import (
	"os"
	"runtime"
	"sync"
	"unsafe"

	. "github.com/qizhanchan/qui"
)

// QUI_DEBUG_MEM=1 (qui/internal/render/mem_debug.go) also reports the
// widgets' caches: content tiles and their recordings, and animated
// layers' child bitmaps. Owners publish their totals from the UI thread
// (memNote); the report sums them from its goroutine.
var debugMem = os.Getenv("QUI_DEBUG_MEM") == "1"

type memCounts struct{ bytes, entries int64 }

// memOwners holds each owner's totals by the owner's address, not the
// owner: a scroller a page removed never draws again to report zero, and
// listed here by pointer it — and the subtree it scrolls — lived for as
// long as the process, in exactly the runs that measure memory. Its entry
// goes when the owner is collected (memCleanup).
var memOwners = struct {
	sync.Mutex
	by map[string]map[uintptr]memCounts
}{by: map[string]map[uintptr]memCounts{}}

// memNote records what owner holds in the named cache (zero: nothing).
func memNote[T any](name string, owner *T, bytes, entries int) {
	if !debugMem || owner == nil {
		return
	}
	key := uintptr(unsafe.Pointer(owner))
	memOwners.Lock()
	defer memOwners.Unlock()
	m := memOwners.by[name]
	if m == nil {
		m = map[uintptr]memCounts{}
		memOwners.by[name] = m
		RegisterMemSource(name, func() (int64, int) {
			memOwners.Lock()
			defer memOwners.Unlock()
			var b, n int64
			for _, c := range memOwners.by[name] {
				b += c.bytes
				n += c.entries
			}
			return b, int(n)
		})
	}
	if bytes == 0 && entries == 0 {
		delete(m, key)
		return
	}
	if _, known := m[key]; !known {
		runtime.AddCleanup(owner, memCleanup, memKey{name, key})
	}
	m[key] = memCounts{int64(bytes), int64(entries)}
}

type memKey struct {
	name string
	addr uintptr
}

// memCleanup drops a collected owner's totals: what it held went with it.
// (An owner that reported zero and then something again has a cleanup per
// first report; each deletes the same entry, which by then is gone.)
func memCleanup(k memKey) {
	memOwners.Lock()
	defer memOwners.Unlock()
	delete(memOwners.by[k.name], k.addr)
}
