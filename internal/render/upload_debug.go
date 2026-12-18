package render

import (
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// QUI_DEBUG_UPLOADS=1 logs once a second the pixel uploads of retained
// compositor draws (DrawPixels) by key type: bytes and count. The total is
// in QUI_DEBUG_MEM's uploads=; this says which drawer re-uploads.
var debugUploads = os.Getenv("QUI_DEBUG_UPLOADS") == "1"

var uploadStats struct {
	sync.Mutex
	bytes map[string]int64
	n     map[string]int
	once  sync.Once
}

func noteKeyUpload(key any, n int) {
	if !debugUploads {
		return
	}
	k := fmt.Sprintf("%T", key)
	u := &uploadStats
	u.Lock()
	if u.bytes == nil {
		u.bytes, u.n = map[string]int64{}, map[string]int{}
	}
	u.bytes[k] += int64(n)
	u.n[k]++
	u.Unlock()
	u.once.Do(func() {
		go func() {
			for range time.Tick(time.Second) {
				u.Lock()
				keys := make([]string, 0, len(u.bytes))
				for k := range u.bytes {
					keys = append(keys, k)
				}
				sort.Slice(keys, func(i, j int) bool { return u.bytes[keys[i]] > u.bytes[keys[j]] })
				var sb strings.Builder
				for _, k := range keys {
					fmt.Fprintf(&sb, " %s=%.1fM/%d", k, float64(u.bytes[k])/(1<<20), u.n[k])
				}
				clear(u.bytes)
				clear(u.n)
				u.Unlock()
				if sb.Len() > 0 {
					log.Printf("qui/uploads 1s:%s", sb.String())
				}
			}
		}()
	})
}
