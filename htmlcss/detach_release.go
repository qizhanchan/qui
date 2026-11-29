package htmlcss

import (
	"fmt"
	"os"
	"time"

	"github.com/qizhanchan/qui"
)

// What a subtree keeps once a script removed it from the document.
//
// An El is its own box: styled, it holds its computed style, the inline
// runs its text was folded into (parts, tokens, laid-out lines) and a
// label per text leaf — several times what the element itself weighs. A
// removed subtree keeps all of that for as long as a script holds one of
// its nodes, and pages hold them: react.dev kept the previous page's
// 18,000 nodes through the next navigation, ~315 MB of which the elements
// themselves were a quarter (2026-11-29).
//
// Chromium destroys a removed node's LayoutObject and clears its
// ComputedStyle at once (ContainerNode::RemoveChild → DetachLayoutTree,
// core/dom/container_node.cc; Node::DetachLayoutTree, core/dom/node.cc); a
// detached tree is DOM nodes and nothing else, and inserting it again
// styles and lays it out from scratch. Here an inserted orphan is styled
// whole already (StyleEngine.childrenChanged), so the same can be done:
// once the task that removed it is over, a subtree still out of the
// document goes back to the state of one that was never styled. "Still":
// a move is a removal and an insertion in one task, and by its end the
// node has a parent again.
//
// Script DOMs only. Elsewhere a removed element has no one to hold it.

// releaseDetachedOff (QUI_RELEASE_DETACHED=0) keeps a removed subtree's
// style and boxes, to bisect.
var releaseDetachedOff = os.Getenv("QUI_RELEASE_DETACHED") == "0"

// noteDetached records that e left its parent (it may be adopted again
// before its release) and has the release run once the current task is
// over: a job of the document's window, so a move — a removal and an
// insertion in one task — releases nothing even when the script forces a
// style flush in between. A document with no task to wait for (no window
// and no scheduler, a headless window) releases at the end of its next
// flush instead.
func (eng *StyleEngine) noteDetached(e *El) {
	if eng == nil || !eng.opts.ScriptDOM || releaseDetachedOff || eng.root == nil {
		return
	}
	eng.detached = append(eng.detached, e)
	if eng.releasePending {
		return
	}
	post := eng.releasePost
	if post == nil {
		switch win := eng.root.Window(); {
		case win == nil:
			post = eng.detachedPost
		case !win.IsHeadless():
			post = win.PostJob
		}
	}
	if post == nil {
		return
	}
	eng.releasePending = true
	post(func() {
		eng.releasePending = false
		eng.releaseDetached()
	})
}

// releaseDetached releases the subtrees removed since the last release
// that no parent adopted since.
func (eng *StyleEngine) releaseDetached() {
	list := eng.detached
	eng.detached = nil
	t0, n := time.Now(), 0
	for _, e := range list {
		if e.engine != eng || e.elParent != nil || !e.orphan || e == eng.root || e.styleParent != nil || eng.roots[e] {
			continue
		}
		n += e.releaseRender()
	}
	eng.stats.Released += n
	if debugStyle && n >= 100 {
		fmt.Fprintf(os.Stderr, "style: released %d elements of %d removed subtrees in %v\n", n, len(list), time.Since(t0).Round(10*time.Microsecond))
	}
}

// releaseRender returns e's subtree to the state of one never styled: no
// computed style, no inline runs, no text labels, no widget children.
// What a script can still read from a disconnected element stays — its
// attributes and text, a control's value (its widget), a canvas's pixels,
// an image, a scroll offset. It returns the number of elements released.
func (e *El) releaseRender() int {
	n := 0
	for _, k := range e.elementKids {
		if ke, ok := k.(*El); ok {
			n += ke.releaseRender()
			// Its widget parent may be a run of e's (an atomic inline
			// box): the link would hold the run, and through it the
			// run's text, for as long as the child lives.
			ke.SetParent(nil)
		}
	}
	if e.sdom().shadowRoot != nil {
		n += e.sdom().shadowRoot.releaseRender()
		e.sdom().shadowRoot.SetParent(nil)
	}
	if e.lastCS == nil && e.flowKids == nil && e.inlinePool == nil && e.textLabel == nil {
		return n // never styled
	}
	// Its interactive state no longer styles anything below, nor does an
	// ancestor's style it: the links would hold it from the document.
	if e.engine != nil && (len(e.lay().stateTriggers) > 0 || len(e.lay().stateDependents) > 0) {
		e.engine.removeStateDep(e)
	}
	if l := e.layp; l != nil {
		l.stateDependents, l.stateTriggers, l.ancestorVariants, l.stateBase = nil, nil, nil, nil
		l.gridGeom = nil
		l.baseItems = [2]qui.Widget{}
	}
	e.textStateActive = false

	e.flowKids = nil
	e.inlinePool = nil
	e.floats = nil
	switch {
	case e.isControl() || e.isCanvas() || e.isImg() || e.ctl().hostsWidget || e.media().iconSrc != nil || e.tag == "hr":
		// The widget is the element's state or content.
	case e.overflowScroll && e.scr().scrollView != nil && e.scr().scrollInner != nil:
		// The scroller keeps its offset; its content is rebuilt.
		e.scr().scrollInner.SetChildren()
		e.textLabel = nil
	default:
		e.setContainerChildren(nil)
		e.textLabel = nil
	}
	e.lastCS, e.cascadeParent, e.styledIn = nil, nil, nil
	return n + 1
}
