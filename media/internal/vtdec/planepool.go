package vtdec

import "sync"

// Plane buffers of decoded frames, reused. A decoder hands out three
// planes per picture and its consumer copies them on (into the playback
// pipeline's frame, or onto a pipe to another process) within the same
// call or the next: 30 to 60 pictures a second of fresh megabyte slices
// were a steady 20–180 MB/s of garbage — the collector then ran without
// pause for the whole of a video. PutPlane gives a plane back once its
// consumer has copied it.

const (
	planePoolPerSize = 12
	planePoolBytes   = 96 << 20
)

var planePool struct {
	sync.Mutex
	free  map[int][][]byte
	bytes int
}

// GetPlane returns a plane of n bytes; its contents are undefined.
func GetPlane(n int) []byte {
	if n <= 0 {
		return nil
	}
	planePool.Lock()
	if l := planePool.free[n]; len(l) > 0 {
		b := l[len(l)-1]
		l[len(l)-1] = nil
		planePool.free[n] = l[:len(l)-1]
		planePool.bytes -= n
		planePool.Unlock()
		return b
	}
	planePool.Unlock()
	return make([]byte, n)
}

// PutPlane gives a plane GetPlane returned back. The caller must not use
// it afterwards. A slice of anything else (a part of a larger buffer) is
// ignored.
func PutPlane(b []byte) {
	n := len(b)
	if n == 0 || cap(b) != n {
		return
	}
	planePool.Lock()
	defer planePool.Unlock()
	if planePool.free == nil {
		planePool.free = map[int][][]byte{}
	}
	if len(planePool.free[n]) >= planePoolPerSize {
		return
	}
	if planePool.bytes+n > planePoolBytes {
		// Another size is in use now (the stream changed resolution): the
		// old sizes go.
		for k, l := range planePool.free {
			if k != n {
				planePool.bytes -= k * len(l)
				delete(planePool.free, k)
			}
		}
		if planePool.bytes+n > planePoolBytes {
			return
		}
	}
	planePool.free[n] = append(planePool.free[n], b)
	planePool.bytes += n
}
