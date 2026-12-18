package widgets

import . "github.com/qizhanchan/qui"

// Small form controls: CheckBox, Switch, Progress.
//
// All three share a few design choices with the existing widget set:
//   - BaseWidget for rect/style/enabled plumbing
//   - HitTest overridden to return the concrete widget pointer
//     (BaseWidget.HitTest returns its embedded self, which would be
//     the wrong Widget for event routing)
//   - Hover tracked via Enter/Leave, not MouseMove polling
//   - Rounded backgrounds / AA circles via FillRoundedRect

// -------------------------------------------------------------------
// CheckBox

// CheckBox is a boolean toggle with an optional label. Click or
// press Space (when focused) flips Checked and fires OnChange.
//
// Look: plain by default — thin gray outline when unchecked, blue
// fill + white checkmark when checked, black label. For a designed
// look, render a checkbox on the htmlcss layer and drive its fill from
// CSS (accent-color); this native widget is retinted through its color
// fields.
type CheckBox struct {
	BaseWidget
	Label string
	// labelKey, when set, supersedes Label and is resolved during
	// Measure/Draw. Read it through DisplayLabel().
	labelKey messageKey
	Checked  bool
	OnChange func(checked bool)
	// OnKeyActivate, when set, runs after a keyboard activation (Space)
	// changed the control — a browser's synthetic click. Optional.
	OnKeyActivate func()
	spaceArmed    bool // Space went down on this control; its keyup acts
	// NoPressToggle: a mouse press does not toggle; the owner runs the
	// click's activation (a scripted document toggles when it dispatches
	// the click, so a listener can cancel it — HTML legacy-pre-activation).
	NoPressToggle bool

	// Color knobs. Zero A on any field falls back to the raw HTML
	// default (see NewCheckBox); assign a theme token for a designed
	// look.
	OutlineColor     Color // unchecked outline
	FillColor        Color // unchecked fill; zero A = none (native)
	CheckedFillColor Color // fill when Checked
	CheckMarkColor   Color // checkmark stroke
	// CheckedOutlineColor strokes an outline around the checked fill —
	// for a fill close to the background (a dark box on a dark surface).
	// Zero A (the default) draws no outline when checked.
	CheckedOutlineColor Color
	LabelColor          Color // label text
	StateLayerColor     Color // hover/focus overlay; A=0 disables

	// Geometry knobs — native <input type=checkbox> defaults. A designed
	// checkbox typically enlarges the touch target: an 18 px box inside
	// a 40 px state layer, 2 px outline.
	//   BoxSize        visual box edge (default htmlCheckSize = 13).
	//   StateLayerSize hover/focus halo + click-target edge; 0 = none
	//                  (native), the box then sits flush at the leading
	//                  edge.
	//   BorderWidth    unchecked outline thickness (default 1).
	//   BoxRadius      box corner radius (default htmlControlRadius = 2).
	BoxSize        float32
	StateLayerSize float32
	BorderWidth    float32
	BoxRadius      float32

	focused      bool
	focusVisible bool
	hovering     bool
}

// SetLabel replaces the literal label and re-measures.
func (c *CheckBox) SetLabel(label string) {
	if c.Label == label {
		return
	}
	c.Label = label
	c.InvalidateLayout()
}

func NewCheckBox(label string, onChange func(bool)) *CheckBox {
	c := &CheckBox{
		BaseWidget:       NewBaseWidget(),
		Label:            label,
		OnChange:         onChange,
		OutlineColor:     htmlControlBorder,
		CheckedFillColor: htmlAccent,
		CheckMarkColor:   htmlControlBg,
		LabelColor:       htmlControlText,
		BoxSize:          htmlCheckSize,
		BorderWidth:      1,
	}
	c.SetSelf(c)
	// Fix at density-scaled 18-in-40 layout so flex overflow can't
	// collapse the box into a rectangle.
	c.UpdateFlexItem(func(item *FlexItem) { item.NoShrink = true })
	return c
}

func (c *CheckBox) Focusable() bool { return c.Enabled() }

// PaintBounds includes the focus ring / state-layer halo.
func (c *CheckBox) PaintBounds() Rect { return expandRect(c.Bounds(), 8) }

// CancelInteraction drops transient pointer/keyboard state. Called when a
// control is disabled or detached mid-gesture.
func (c *CheckBox) CancelInteraction() {
	c.spaceArmed = false
	c.hovering = false
	c.focusVisible = false
}

func (c *CheckBox) SetFocused(f bool) {
	if c.focused == f {
		return
	}
	c.focused = f
	if !f {
		c.focusVisible = false
	}
	c.Invalidate()
}

// SetFocusVisible — see qui's focusVisibleAware. Only paints the focus
// state-layer when focus came from keyboard (Tab) or a key event landed
// on the checkbox, matching CSS :focus-visible on the web.
func (c *CheckBox) SetFocusVisible(v bool) {
	if c.focusVisible == v {
		return
	}
	c.focusVisible = v
	c.Invalidate()
}

// labelFont returns the checkbox label font: the caller-set Style().Font
// when present (so an inherited/explicit font-size applies), otherwise
// the theme's body text.
func (c *CheckBox) labelFont() Font {
	if f := c.Style().Font; f.Size > 0 {
		return f
	}
	return ThemeFont(TextBody)
}

// slotSize returns the horizontal/vertical area reserved for the control
// itself: the state-layer edge when one is configured, else the box
// edge (native <input type=checkbox>).
func (c *CheckBox) slotSize() (box, slot float32) {
	box = c.BoxSize
	if box <= 0 {
		box = htmlCheckSize
	}
	slot = box
	if c.StateLayerSize > 0 {
		slot = c.StateLayerSize
	}
	return box, slot
}

func (c *CheckBox) Measure(available Size) Size {
	_, slot := c.slotSize()
	h := slot
	w := slot
	if label := c.DisplayLabel(); label != "" {
		textW, textH := TextMetrics(label, c.labelFont())
		if textH > h {
			h = textH
		}
		w += 4 + textW
	}
	if available.W > 0 && w > available.W {
		w = available.W
	}
	return Size{W: w, H: h}
}

func (c *CheckBox) Draw(canvas Canvas) {
	theme := CurrentTheme()
	b := c.Bounds()
	boxSize, slot := c.slotSize()
	// Box is centered within the reserved slot (== box edge when no
	// state layer, so it lands flush at the leading edge like <input>).
	box := Rect{
		X: b.X + (slot-boxSize)/2,
		Y: b.Y + (b.H-boxSize)/2,
		W: boxSize,
		H: boxSize,
	}

	// State layer overlay (opt-in via StateLayerColor + StateLayerSize).
	// Skipped for raw-HTML checkboxes and while disabled.
	hasLayer := themed(c.StateLayerColor).A > 0 && c.StateLayerSize > 0
	if c.Enabled() && hasLayer {
		stateRect := Rect{X: b.X, Y: b.Y + (b.H-slot)/2, W: slot, H: slot}
		switch {
		case c.hovering:
			DrawStateLayer(canvas, stateRect, slot/2, themed(c.StateLayerColor), theme.HoverOpacity)
		case c.focusVisible:
			DrawStateLayer(canvas, stateRect, slot/2, themed(c.StateLayerColor), theme.FocusOpacity)
		}
	} else if c.focusVisible {
		r := c.BoxRadius
		if r <= 0 {
			r = htmlControlRadius
		}
		ring := Rect{X: box.X - 3, Y: box.Y - 3, W: box.W + 6, H: box.H + 6}
		canvas.StrokeRoundedRect(ring, r+3, theme.Accent, 2)
	}

	borderW := c.BorderWidth
	if borderW <= 0 {
		borderW = 1
	}
	radius := c.BoxRadius
	if radius <= 0 {
		radius = htmlControlRadius
	}
	disabledAlpha := float32(1)
	if !c.Enabled() {
		disabledAlpha = 0.4
	}
	dim := func(col Color) Color {
		col = themed(col)
		if disabledAlpha == 1 {
			return col
		}
		return mixAlpha(col, disabledAlpha)
	}
	if c.Checked {
		canvas.FillRoundedRect(box, radius, dim(c.CheckedFillColor))
		// Checkmark — three-point polyline within an 18-unit box, same
		// anchors at any scale.
		ssx := boxSize / 18
		ssy := boxSize / 18
		pts := []Point{
			{X: box.X + 3.0*ssx, Y: box.Y + 9.5*ssy},
			{X: box.X + 7.5*ssx, Y: box.Y + 13.5*ssy},
			{X: box.X + 14.5*ssx, Y: box.Y + 6.0*ssy},
		}
		canvas.DrawPolyline(pts, dim(c.CheckMarkColor), 2)
		if c.CheckedOutlineColor.A > 0 {
			canvas.StrokeRoundedRect(box, radius, dim(c.CheckedOutlineColor), borderW)
		}
	} else {
		if c.FillColor.A > 0 {
			canvas.FillRoundedRect(box, radius, dim(c.FillColor))
		}
		canvas.StrokeRoundedRect(box, radius, dim(c.OutlineColor), borderW)
	}

	if label := c.DisplayLabel(); label != "" {
		labelRect := Rect{X: b.X + slot + 4, Y: b.Y, W: b.W - slot - 4, H: b.H}
		canvas.DrawText(label, labelRect, dim(c.LabelColor), c.labelFont())
	}
}

func (c *CheckBox) Handle(event Event) bool {
	if !c.Enabled() {
		return false
	}
	switch e := event.(type) {
	case MouseEvent:
		switch e.Type() {
		case EventMouseEnter:
			c.hovering = true
			c.Invalidate()
		case EventMouseLeave:
			c.hovering = false
			c.Invalidate()
		case EventMouseDown:
			if c.Bounds().Contains(Point{X: e.X, Y: e.Y}) && e.Button == MouseButtonLeft {
				if !c.NoPressToggle {
					c.toggle()
				}
				return true
			}
		}
	case KeyEvent:
		if c.focused && keyActivate(e, &c.spaceArmed) {
			c.toggle()
			if c.OnKeyActivate != nil {
				c.OnKeyActivate()
			}
			return true
		}
		if c.focused && e.Key == KeySpace {
			return true // the keydown that armed it
		}
	}
	return false
}

func (c *CheckBox) toggle() {
	c.Checked = !c.Checked
	c.Invalidate()
	if c.OnChange != nil {
		c.OnChange(c.Checked)
	}
}

// -------------------------------------------------------------------
// Switch

// (Switch lives in switch.go.)

// -------------------------------------------------------------------
// Progress

// Progress visualizes a numeric value between Min and Max.
// Not focusable, no interaction — purely a display widget.
// For indeterminate progress (unknown duration), set Indeterminate
// and the bar fills fully in a neutral color; animated "barber-pole"
// striping can come later once we have pattern fills.
type Progress struct {
	BaseWidget
	Min, Max      float32
	Value         float32
	Indeterminate bool

	// TrackColor / FillColor / Radius drive the look. NewProgress
	// fills them for a plain gray-track / blue-fill look; assign them to
	// follow a theme or a brand palette.
	TrackColor Color
	FillColor  Color
	Radius     float32
}

// NewProgress returns a plain progress bar covering [min, max].
// Light-gray track, blue fill. Set TrackColor / FillColor (e.g. from
// CurrentTheme) for a themed look.
func NewProgress(min, max float32) *Progress {
	p := &Progress{
		BaseWidget: NewBaseWidget(),
		Min:        min,
		Max:        max,
		TrackColor: baselineTrack,
		FillColor:  baselineBlue,
		Radius:     4,
	}
	p.SetSelf(p)
	return p
}

func (p *Progress) Measure(available Size) Size {
	w := float32(200)
	if available.W > 0 && w > available.W {
		w = available.W
	}
	return Size{W: w, H: 8}
}

func (p *Progress) Draw(canvas Canvas) {
	b := p.Bounds()
	radius := p.Radius
	if themed(p.TrackColor).A > 0 {
		canvas.FillRoundedRect(b, radius, themed(p.TrackColor))
	}
	progress := p.fraction()
	if progress <= 0 {
		return
	}
	fillW := b.W * progress
	fill := Rect{X: b.X, Y: b.Y, W: fillW, H: b.H}
	r := radius
	if fillW < 2*r {
		r = fillW / 2
	}
	canvas.FillRoundedRect(fill, r, themed(p.FillColor))
}

// fraction returns the clamped [0,1] progress.
func (p *Progress) fraction() float32 {
	if p.Indeterminate {
		return 1
	}
	span := p.Max - p.Min
	if span <= 0 {
		return 0
	}
	f := (p.Value - p.Min) / span
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// keyActivate is the browser's keyboard activation of a checkable control:
// Space arms it on keydown and activates it on the matching keyup (so a
// Space that started elsewhere and released here does nothing). Enter does
// not toggle a checkbox / radio / switch — inside a form it falls through
// to implicit submission, as in a browser.
func keyActivate(e KeyEvent, armed *bool) bool {
	if e.Key != KeySpace {
		return false
	}
	switch e.Type() {
	case EventKeyDown:
		*armed = true
	case EventKeyUp:
		if *armed {
			*armed = false
			return true
		}
	}
	return false
}
