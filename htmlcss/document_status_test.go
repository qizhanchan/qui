package htmlcss

import (
	"image"
	"math"
	"testing"

	"github.com/qizhanchan/qui"
)

// pendingLoader answers Pending until release, then calls every waiter
// back with an image — the shape of q-browser's loader.
type pendingLoader struct {
	waiters []func()
	done    bool
}

func (l *pendingLoader) Image(src string, ready func()) ImageResource {
	if l.done {
		return ImageResource{Raster: image.NewRGBA(image.Rect(0, 0, 4, 4))}
	}
	l.waiters = append(l.waiters, ready)
	return ImageResource{Pending: true}
}

func (l *pendingLoader) release() {
	l.done = true
	ws := l.waiters
	l.waiters = nil
	for _, w := range ws {
		w()
	}
}

// An htmlcss document is interactive while an image it asked for is in
// flight, naming it, and complete once the loader answers; a document
// not in the window is not reported at all.
func TestDocumentStatusTracksPendingResources(t *testing.T) {
	win := qui.NewTestWindow(qui.Size{W: 300, H: 200})
	loader := &pendingLoader{}
	res := RenderDoc(`<body><img src="https://example.test/a.png" width="10" height="10"></body>`, "",
		Options{Window: win, Resources: loader})
	if docs := documentStatuses(win); len(docs) != 0 {
		t.Fatalf("a document not yet in the window was reported: %+v", docs)
	}
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 300, H: 200})

	docs := documentStatuses(win)
	if len(docs) != 1 || docs[0].ReadyState != qui.DocumentInteractive ||
		len(docs[0].Pending) != 1 || docs[0].Pending[0] != "https://example.test/a.png" {
		t.Fatalf("while the image loads: %+v", docs)
	}
	loader.release()
	docs = documentStatuses(win)
	if len(docs) != 1 || docs[0].ReadyState != qui.DocumentComplete || len(docs[0].Pending) != 0 {
		t.Fatalf("after the image loaded: %+v", docs)
	}
	if got := win.DocumentStatuses(); len(got) != 1 || got[0].Source != "htmlcss" {
		t.Fatalf("Window.DocumentStatuses = %+v", got)
	}
}

// A CSS animation that repeats forever makes its element's animator
// perpetual; a finite one or a transition does not.
func TestElementAnimatorPerpetual(t *testing.T) {
	inf := &El{anim: &elAnimations{anims: []*runAnimation{{spec: animSpec{iterations: math.Inf(1)}}}}}
	if !(&elAnimator{e: inf}).Perpetual() {
		t.Error("infinite animation not perpetual")
	}
	fin := &El{anim: &elAnimations{anims: []*runAnimation{{spec: animSpec{iterations: math.Inf(1)}}, {spec: animSpec{iterations: 2}}}}}
	if (&elAnimator{e: fin}).Perpetual() {
		t.Error("an element with a finite animation reported perpetual")
	}
	tr := &El{anim: &elAnimations{anims: []*runAnimation{{spec: animSpec{iterations: math.Inf(1)}}}, trans: map[string]*runTransition{"opacity": {}}}}
	if (&elAnimator{e: tr}).Perpetual() {
		t.Error("an element with a transition in flight reported perpetual")
	}
}

// A document rendered without Options.Window is owned by the window its
// root is attached to; another window never reads it.
func TestDocumentStatusOwnerWindow(t *testing.T) {
	loader := &pendingLoader{}
	res := RenderDoc(`<img src="https://example.test/b.png" width="10" height="10">`, "", Options{Resources: loader})
	win := qui.NewTestWindow(qui.Size{W: 100, H: 100})
	win.SetRoot(res.Root)
	res.Root.Layout(qui.Rect{W: 100, H: 100})
	if docs := documentStatuses(win); len(docs) != 1 || docs[0].ReadyState != qui.DocumentInteractive {
		t.Fatalf("attached document: %+v", docs)
	}
	other := qui.NewTestWindow(qui.Size{W: 100, H: 100})
	if docs := documentStatuses(other); len(docs) != 0 {
		t.Fatalf("another window reported this document: %+v", docs)
	}
}
