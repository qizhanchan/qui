package widgets

import (
	"testing"

	. "github.com/qizhanchan/qui"
)

// Popups in windows of their own on the headless backend: real popup
// windows that never reach the screen.

func headlessOwner(t *testing.T, w, h int) *Window {
	t.Helper()
	owner, err := NewHeadlessWindowForTest(w, h)
	if err != nil {
		t.Skip("no headless backend:", err)
	}
	owner.SetPosition(100, 50)
	owner.SetRoot(NewContainer(FlexLayout{Direction: Vertical}))
	owner.Step()
	return owner
}

func TestContextMenuHangsFromTheClickInAShortWindow(t *testing.T) {
	owner := headlessOwner(t, 400, 120)
	if !PopupWindowsAvailable(owner) {
		t.Skip("headless backend without popup windows")
	}
	items := make([]*MenuItem, 12)
	for i := range items {
		items[i] = &MenuItem{Label: "Item"}
	}
	// A click 100px down a 120px window: as an overlay the menu had to rise
	// or scroll; in its own window it hangs from the click.
	popup := ShowContextMenu(owner, 50, 100, items)
	if popup == nil || !popup.IsShown() {
		t.Fatal("menu not shown")
	}
	if n := len(owner.Overlays()); n != 0 {
		t.Fatalf("a windowed menu must not use the overlay stack (%d overlays)", n)
	}
	if popup.Scrolls() {
		t.Fatal("the menu scrolls: it was capped to the window, not the display")
	}
	b := popup.OwnerBounds()
	if b.X != 50 || b.Y != 100 {
		t.Fatalf("menu at %v in the owner, want its top-left at the click (50,100)", b)
	}
	if b.Y+b.H <= 120 {
		t.Fatalf("menu %v fits the window: the test needs a taller one", b)
	}
	pw := popup.Window()
	if pw == nil || pw == owner || pw.Kind() != WindowPopup || !pw.IsVisible() {
		t.Fatalf("menu window %v: want a shown WindowPopup", pw)
	}
	if p := pw.Position(); p.X != 150 || p.Y != 150 {
		t.Fatalf("menu window at %v, want (150,150): the owner's (100,50) + the click", p)
	}
	if pb := popup.Bounds(); pb.X != 0 || pb.Y != 0 {
		t.Fatalf("menu laid out at %v in its window, want (0,0)", pb)
	}

	// A press in the owner closes it and is swallowed with its release.
	closed := false
	popup.OnClose = func() { closed = true }
	owner.DispatchTestEvent(NewMouseEvent(EventMouseDown, 300, 10, MouseButtonLeft, 0))
	if !closed || popup.IsShown() {
		t.Fatal("a press in the owner must close a windowed menu")
	}
	if pw.IsVisible() {
		t.Fatal("the closed menu's window is still on screen")
	}
}

func TestWindowedSubmenuOpensBesideItsRow(t *testing.T) {
	owner := headlessOwner(t, 600, 400)
	if !PopupWindowsAvailable(owner) {
		t.Skip("headless backend without popup windows")
	}
	sub := []*MenuItem{{Label: "Child A"}, {Label: "Child B"}}
	items := []*MenuItem{{Label: "First"}, {Label: "More", Submenu: sub}}
	popup := ShowContextMenu(owner, 40, 30, items)
	if popup == nil {
		t.Fatal("menu not shown")
	}
	lv, ok := popup.Content.(*menuListView)
	if !ok {
		t.Fatalf("content %T", popup.Content)
	}
	lv.setFocused(1)
	lv.activate() // open "More"
	var subPopup *Popup
	if hp := hostedOn(owner, false); hp != nil && len(hp.list) == 2 {
		subPopup = hp.list[1]
	}
	if subPopup == nil || !subPopup.IsShown() {
		t.Fatal("submenu not shown in a window of its own")
	}
	pb, sb := popup.OwnerBounds(), subPopup.OwnerBounds()
	if sb.X < pb.X+pb.W-1 {
		t.Fatalf("submenu %v not beside its menu %v", sb, pb)
	}
	if sb.Y < pb.Y || sb.Y > pb.Y+pb.H {
		t.Fatalf("submenu %v not at its row (menu %v): rows mapped to the owner?", sb, pb)
	}
	popup.Close()
	if subPopup.IsShown() {
		t.Fatal("closing the menu must close its submenu")
	}
}
