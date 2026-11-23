package widgets

import (
	"image"
	"testing"
)

func TestCoalesceDamage(t *testing.T) {
	// A spinner: its box and four dots inside it, plus a far-away one.
	dev := []image.Rectangle{
		image.Rect(100, 100, 140, 140),
		image.Rect(105, 100, 115, 110), image.Rect(125, 105, 135, 115),
		image.Rect(120, 125, 130, 135), image.Rect(100, 120, 110, 130),
		image.Rect(900, 900, 910, 910),
	}
	got := coalesceDamage(dev, 4)
	if len(got) != 2 || got[0] != image.Rect(100, 100, 140, 140) || got[1] != image.Rect(900, 900, 910, 910) {
		t.Fatalf("got %v", got)
	}
	// Within pad of each other: merged (each is drawn grown by pad).
	if got := coalesceDamage([]image.Rectangle{image.Rect(0, 0, 10, 10), image.Rect(13, 0, 20, 10)}, 4); len(got) != 1 {
		t.Errorf("near rects not merged: %v", got)
	}
}
