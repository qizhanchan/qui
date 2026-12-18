package gfx

import (
	"testing"
	"time"
)

// A pool filled with sizes nobody asks for any more makes room for the
// sizes in use: the buffer returned now is the one the next frame takes.
func TestPixPoolMakesRoomForSizesInUse(t *testing.T) {
	TrimPixPool()
	t.Cleanup(TrimPixPool)
	// Fill the budget with large buffers (a page's first paints).
	var big [][]uint8
	for i := 0; i < 8; i++ {
		big = append(big, GetPix(4<<20, false))
	}
	for _, b := range big {
		PutPix(b)
	}
	if PixPoolBytes() < pixPoolBudget-(4<<20) {
		t.Fatalf("pool not full: %d", PixPoolBytes())
	}
	pixPool.Lock()
	for j := range pixPool.lastGet {
		if !pixPool.lastGet[j].IsZero() {
			pixPool.lastGet[j] = pixPool.lastGet[j].Add(-time.Second) // long ago
		}
	}
	pixPool.Unlock()
	// A size in use now: returned buffers must come back.
	a := GetPix(300<<10, false)
	PutPix(a)
	b := GetPix(300<<10, false)
	if &a[:1][0] != &b[:1][0] {
		t.Fatal("a buffer of the size in use was not kept: the pool stayed full of idle sizes")
	}
	PutPix(b)
	if PixPoolBytes() > pixPoolBudget {
		t.Fatalf("pool over budget: %d", PixPoolBytes())
	}
}
