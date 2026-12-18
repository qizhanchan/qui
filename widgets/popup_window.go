package widgets

import (
	"math"

	. "github.com/qizhanchan/qui"
)

// popup_window.go — a Popup in an OS window of its own (qui.WindowPopup),
// as a desktop toolkit's menus and a browser's <select> lists are: placed
// against the display rather than the window, so a context menu opened
// near the bottom of a short window still hangs from the click point, and
// a long list is not squeezed to the window's height. Where the owner has
// no popup windows (x11 / web / headless test windows, a page window of
// RFC 0005, QUI_POPUP_WINDOWS=0) or Popup.InWindow is set, the popup stays
// an overlay of its window, as before.
//
// The callers do not change: positions stay in the owner window's
// coordinates (ShowAt, showAtSize, RelayoutAt), and room() tells them the
// area they may use — the display's work area mapped into the window, or
// the window. Inside its window the popup is laid out at (0, 0); Bounds()
// is that, OwnerBounds() the rect in the owner.
//
// The owner keeps the overlay's input rules through one event filter per
// owner (hostedPopups): a press there dismisses the popups that dismiss on
// outside clicks and is swallowed unless they all click through, moves and
// the wheel do not reach the owner while a popup that claims the pointer
// (or BlockScroll) is up.

// popupHost is the window a shown Popup lives in.
type popupHost struct {
	owner, win *Window
	// origin is the popup's top-left in owner coordinates; size its
	// logical size, the window's content size.
	origin Point
	size   Size
	shown  bool
	// focusable: the window takes keyboard focus (a menu, AutoFocus).
	focusable bool
	placing   bool
	unresize  func()
	// unpainted removes the one-shot frame hook that refreshes the native
	// shadow after a place.
	unpainted func()
}

// nativeShadowed is implemented by popup content that paints its own
// elevation shadow past its bounds: in a popup window of its own the
// window edge would cut that shadow off, and the window's native shadow
// stands in for it.
type nativeShadowed interface{ SetNativeShadow(on bool) }

// hostedPopupsKey keys an owner's hostedPopups (Window.LocalValue).
type hostedPopupsKey struct{}

// hostedPopups are the popups an owner shows in windows of their own, in
// show order, and the owner event filter they share.
type hostedPopups struct {
	list      []*Popup
	unfilter  func()
	swallowUp bool
}

func hostedOn(owner *Window, create bool) *hostedPopups {
	hp, _ := owner.LocalValue(hostedPopupsKey{}).(*hostedPopups)
	if hp == nil && create {
		hp = &hostedPopups{}
		owner.SetLocalValue(hostedPopupsKey{}, hp)
	}
	return hp
}

// popupWindowFor reports whether p shown on owner gets a window of its own.
func (p *Popup) popupWindowFor(owner *Window) bool {
	return !p.InWindow && owner != nil && PopupWindowsAvailable(owner)
}

// room is the area, in owner's window coordinates, a popup shown on owner
// around pt may cover: the work area of the display holding pt when the
// popup gets a window of its own, the window otherwise.
func (p *Popup) room(owner *Window, pt Point) Rect {
	if owner == nil {
		return Rect{}
	}
	win := owner.Size()
	inWindow := Rect{W: win.W, H: win.H}
	if !p.popupWindowFor(owner) {
		return inWindow
	}
	origin, ok := owner.ScreenOrigin()
	if !ok {
		return inWindow
	}
	z := owner.Zoom()
	if z <= 0 {
		z = 1
	}
	work, ok := owner.WorkAreaAt(Point{X: origin.X + pt.X*z, Y: origin.Y + pt.Y*z})
	if !ok {
		return inWindow
	}
	return Rect{X: (work.X - origin.X) / z, Y: (work.Y - origin.Y) / z, W: work.W / z, H: work.H / z}
}

// OwnerBounds is the popup's rect in the coordinates of the window it was
// shown on: Bounds() for an overlay, its window's place for a popup with
// a window of its own (whose Bounds() are in that window).
func (p *Popup) OwnerBounds() Rect {
	if h := p.host; h != nil {
		return Rect{X: h.origin.X, Y: h.origin.Y, W: h.size.W, H: h.size.H}
	}
	return p.Bounds()
}

// toOwner maps a rect in the popup's window coordinates (a row's
// InteractionBoundsOf) into its owner's.
func (p *Popup) toOwner(r Rect) Rect {
	if h := p.host; h != nil {
		r.X += h.origin.X
		r.Y += h.origin.Y
	}
	return r
}

func (p *Popup) toOwnerPoint(pt Point) Point {
	if h := p.host; h != nil {
		pt.X += h.origin.X
		pt.Y += h.origin.Y
	}
	return pt
}

// shownWindow is the window the popup's widgets are in while shown.
func (p *Popup) shownWindow() *Window {
	if h := p.host; h != nil {
		return h.win
	}
	return p.window
}

// focusContent gives w, inside the popup, the keyboard focus of the
// popup's window.
func (p *Popup) focusContent(w Widget) {
	if w == nil {
		return
	}
	if win := p.shownWindow(); win != nil {
		win.SetFocus(w)
	}
}

// showHosted shows the popup in a window of its own at (x, y) of owner,
// size given; false when no window can be had (the caller then pushes the
// overlay).
func (p *Popup) showHosted(owner *Window, x, y float32, size Size) bool {
	win, err := AcquirePopupWindow(owner)
	if err != nil {
		return false
	}
	h := &popupHost{owner: owner, win: win, origin: Point{X: x, Y: y}}
	h.focusable = p.AutoFocus || p.keyFocus != nil
	p.host = h
	win.SetPopupFocusable(h.focusable)
	if z := owner.Zoom(); z > 0 && z != win.Zoom() {
		win.SetZoom(z)
	}
	if ns, ok := p.Content.(nativeShadowed); ok {
		ns.SetNativeShadow(true)
	}
	win.SetRoot(p)
	p.placeHosted(size)
	hp := hostedOn(owner, true)
	hp.list = append(hp.list, p)
	if hp.unfilter == nil {
		hp.unfilter = owner.AddEventFilter(func(ev Event) bool { return hp.filter(ev) })
	}
	h.unresize = owner.OnResize(func(s Size) {
		if p.host == h {
			p.OnWindowResize(s)
		}
	})
	if p.DismissOnOutsideClick && !p.ClickThrough {
		// The owner is behind the popup now, as under an overlay: what
		// the pointer rests on leaves its hover.
		owner.ClearHover()
	}
	switch {
	case p.keyFocus != nil:
		win.SetFocus(p.keyFocus)
	case p.AutoFocus:
		if target := firstFocusable(p.Content); target != nil {
			win.SetFocus(target)
		}
	}
	return true
}

// placeHosted sizes the popup's window to size, lays the content out in
// it and puts it at the popup's origin on screen; the first call shows it.
func (p *Popup) placeHosted(size Size) {
	h := p.host
	if h == nil || h.placing {
		return
	}
	h.placing = true
	defer func() { h.placing = false }()
	z := h.owner.Zoom()
	if z <= 0 {
		z = 1
	}
	r, ok := h.owner.ToScreen(Rect{X: h.origin.X, Y: h.origin.Y, W: size.W, H: size.H})
	if !ok {
		r = Rect{W: size.W * z, H: size.H * z}
	}
	w := int(math.Ceil(float64(r.W)))
	hgt := int(math.Ceil(float64(r.H)))
	h.size = Size{W: float32(w) / z, H: float32(hgt) / z}
	if cur := h.win.WindowSize(); int(cur.W) != w || int(cur.H) != hgt {
		h.win.SetSize(w, hgt)
	}
	rect := Rect{W: h.size.W, H: h.size.H}
	p.BaseWidget.Layout(rect)
	if c := p.root(); c != nil {
		c.Layout(rect)
	}
	h.win.Invalidate()
	x, y := int(math.Round(float64(r.X))), int(math.Round(float64(r.Y)))
	if !h.shown {
		h.shown = true
		h.win.ShowAt(x, y)
	} else if pos := h.win.Position(); int(pos.X) != x || int(pos.Y) != y {
		h.win.SetPosition(x, y)
	}
	// The native shadow follows the window's alpha: recompute it from the
	// frame drawn at this size, not the one on screen now (the rounded
	// corners would get a rectangle's shadow).
	if h.unpainted == nil {
		h.unpainted = h.win.OnFramePainted(func() {
			if un := h.unpainted; un != nil {
				h.unpainted = nil
				un()
			}
			h.win.InvalidateShadow()
		})
	}
}

// Layout lays the popup out; in a window of its own the window lays its
// root out, and a popup sized by its content follows the content's size.
func (p *Popup) Layout(r Rect) {
	h := p.host
	if h == nil {
		p.BaseWidget.Layout(r)
		return
	}
	if h.placing {
		return
	}
	if p.natural && p.Content != nil {
		room := p.room(h.owner, h.origin)
		size := p.fit(Size{W: room.W, H: room.H})
		if size != h.size {
			p.relayoutHosted(h.origin.X, h.origin.Y, size)
			return
		}
	}
	p.BaseWidget.Layout(r)
	if c := p.root(); c != nil {
		c.Layout(r)
	}
}

// relayoutHosted moves / resizes a popup shown in its own window, kept in
// its room unless NoClamp.
func (p *Popup) relayoutHosted(x, y float32, size Size) {
	h := p.host
	if !p.NoClamp {
		x, y = clampPopup(p.room(h.owner, Point{X: x, Y: y}), x, y, size)
	}
	h.origin = Point{X: x, Y: y}
	p.placeHosted(size)
}

// closeHosted takes the popup's window away (back to the pool) and hands
// the keyboard back: to the popup below it that took it, else the owner.
func (p *Popup) closeHosted() {
	h := p.host
	if h == nil {
		return
	}
	p.host = nil
	if h.unresize != nil {
		h.unresize()
	}
	if un := h.unpainted; un != nil {
		h.unpainted = nil
		un()
	}
	if ns, ok := p.Content.(nativeShadowed); ok {
		ns.SetNativeShadow(false)
	}
	var restore *Window
	if hp := hostedOn(h.owner, false); hp != nil {
		for i, q := range hp.list {
			if q == p {
				hp.list = append(hp.list[:i:i], hp.list[i+1:]...)
				break
			}
		}
		if len(hp.list) == 0 && hp.unfilter != nil {
			hp.unfilter()
			hp.unfilter = nil
			hp.swallowUp = false
		}
		for i := len(hp.list) - 1; i >= 0 && h.focusable; i-- {
			if q := hp.list[i]; q.host != nil && q.host.focusable {
				restore = q.host.win
				break
			}
		}
	}
	ReleasePopupWindow(h.owner, h.win)
	if h.focusable {
		if restore == nil {
			restore = h.owner
		}
		restore.Raise()
	}
}

// filter is the owner's event filter while it has hosted popups.
func (hp *hostedPopups) filter(ev Event) bool {
	me, ok := ev.(MouseEvent)
	if !ok || len(hp.list) == 0 {
		return false
	}
	popups := append([]*Popup(nil), hp.list...)
	switch me.Type() {
	case EventMouseDown:
		swallow := false
		for i := len(popups) - 1; i >= 0; i-- {
			q := popups[i]
			if q.host == nil || !q.DismissOnOutsideClick {
				continue
			}
			if !q.ClickThrough {
				swallow = true
			}
			q.closeFor(PopupCloseOutsideClick)
		}
		hp.swallowUp = swallow
		return swallow
	case EventMouseUp:
		if hp.swallowUp {
			hp.swallowUp = false
			return true
		}
	case EventScroll:
		for _, q := range popups {
			if q.BlockScroll || q.DismissOnOutsideClick && !q.ClickThrough {
				return true
			}
		}
	case EventMouseMove, EventMouseEnter:
		for _, q := range popups {
			if q.DismissOnOutsideClick && !q.ClickThrough {
				return true
			}
		}
	}
	return false
}
