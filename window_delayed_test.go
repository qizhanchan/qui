package qui

import (
	"testing"
	"time"
)

// A delayed job runs on the first Step after it is due, earliest first,
// and until then the loop may sleep only until it is due.
func TestPostJobAtRunsWhenDueAndBoundsTheWait(t *testing.T) {
	w := NewTestWindow(Size{W: 100, H: 100})
	now := time.Now()
	var ran []int
	w.PostJobAt(now.Add(60*time.Millisecond), func() { ran = append(ran, 2) })
	w.PostJobAt(now.Add(30*time.Millisecond), func() { ran = append(ran, 1) })
	w.PostJobAt(now.Add(60*time.Millisecond), func() { ran = append(ran, 3) })
	w.runJobs()
	if len(ran) != 0 {
		t.Fatalf("ran %v before due", ran)
	}
	if d := w.nextFrameWait(time.Now()); d > 30*time.Millisecond {
		t.Fatalf("the loop may sleep %v with a job due in 30ms", d)
	}
	time.Sleep(70 * time.Millisecond)
	w.runJobs()
	if len(ran) != 3 || ran[0] != 1 || ran[1] != 2 || ran[2] != 3 {
		t.Fatalf("ran %v, want [1 2 3]", ran)
	}
	if !w.nextDelayedJob().IsZero() {
		t.Fatal("a delayed job is left")
	}
}
