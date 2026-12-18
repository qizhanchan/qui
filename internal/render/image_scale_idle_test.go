package render

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/qizhanchan/qui/internal/gfx"
)

// A copy nothing draws goes after imageScaleIdle; one that is drawn stays;
// and two rasters asking for the same copy at once make it once.
func TestScaledCopiesExpireWhenIdle(t *testing.T) {
	savedIdle, savedSweep := imageScaleIdle, imageScaleSweep
	imageScaleIdle, imageScaleSweep = 80*time.Millisecond, 20*time.Millisecond
	defer func() { imageScaleIdle, imageScaleSweep = savedIdle, savedSweep }()

	idle := image.NewYCbCr(image.Rect(0, 0, 64, 64), image.YCbCrSubsampleRatio420)
	busy := image.NewYCbCr(image.Rect(0, 0, 64, 64), image.YCbCrSubsampleRatio420)
	m := gfx.ScaleMatrix(1, 1)
	has := func(img image.Image) bool {
		scaledCache.Lock()
		defer scaledCache.Unlock()
		_, ok := scaledCache.items[scaledKey{img: img}]
		return ok
	}

	var wg sync.WaitGroup
	outs := make([]image.Image, 8)
	for i := range outs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i], _ = scaledForDraw(idle, m)
		}()
	}
	wg.Wait()
	for i, o := range outs {
		if o != outs[0] {
			t.Fatalf("raster %d got a copy of its own: the copy was made more than once", i)
		}
	}
	scaledForDraw(busy, m)
	if !has(idle) || !has(busy) {
		t.Fatal("the copies are not cached")
	}
	deadline := time.Now().Add(5 * time.Second)
	for has(idle) {
		if time.Now().After(deadline) {
			t.Fatal("a copy nothing drew is still cached long after imageScaleIdle")
		}
		scaledForDraw(busy, m) // drawn all along
		time.Sleep(10 * time.Millisecond)
		// The sweep itself, not its timer: another test of the package
		// may have armed that at the real interval.
		scaledCache.Lock()
		dropIdleScaled(time.Now())
		scaledCache.Unlock()
	}
	if !has(busy) {
		t.Fatal("a copy that was drawn all along expired")
	}
}
