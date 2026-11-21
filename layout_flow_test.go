package qui

import "testing"

// flowChild is a minimal Widget for exercising FlowLayout geometry.
type flowChild struct {
	BaseWidget
	w, h  float32
	level FlowLevel
}

func newFlowChild(w, h float32, level FlowLevel) *flowChild {
	c := &flowChild{w: w, h: h, level: level}
	c.BaseWidget = NewBaseWidget()
	c.SetSelf(c)
	return c
}

func (c *flowChild) Measure(available Size) Size { return Size{W: c.w, H: c.h} }
func (c *flowChild) FlowLevel() FlowLevel        { return c.level }

func TestFlowLayoutStacksBlocksVertically(t *testing.T) {
	a := newFlowChild(50, 20, FlowBlock)
	b := newFlowChild(50, 30, FlowBlock)
	FlowLayout{}.Apply([]Widget{a, b}, Rect{X: 0, Y: 0, W: 200, H: 500})

	if a.Bounds().Y != 0 {
		t.Errorf("block a.Y = %v, want 0", a.Bounds().Y)
	}
	if b.Bounds().Y != 20 {
		t.Errorf("block b.Y = %v, want 20 (stacked below a)", b.Bounds().Y)
	}
	// Block boxes fill the content width.
	if a.Bounds().W != 200 {
		t.Errorf("block a.W = %v, want 200 (full width)", a.Bounds().W)
	}
}

func TestFlowLayoutWrapsInlineBoxes(t *testing.T) {
	// Three 80px boxes in a 200px line: first two share line 0, third wraps.
	a := newFlowChild(80, 20, FlowInline)
	b := newFlowChild(80, 20, FlowInline)
	c := newFlowChild(80, 20, FlowInline)
	FlowLayout{}.Apply([]Widget{a, b, c}, Rect{X: 0, Y: 0, W: 200, H: 500})

	if a.Bounds().Y != 0 || b.Bounds().Y != 0 {
		t.Errorf("a.Y=%v b.Y=%v, want both 0 (same line)", a.Bounds().Y, b.Bounds().Y)
	}
	if b.Bounds().X != 80 {
		t.Errorf("b.X = %v, want 80 (right of a)", b.Bounds().X)
	}
	if c.Bounds().Y != 20 {
		t.Errorf("c.Y = %v, want 20 (wrapped to line 1)", c.Bounds().Y)
	}
	if c.Bounds().X != 0 {
		t.Errorf("c.X = %v, want 0 (line start after wrap)", c.Bounds().X)
	}
}

// Style.WidthPct/HeightPct resolve against the band's available content
// area at layout time (CSS `width: 50%`).
func TestFlowLayoutPercentSize(t *testing.T) {
	a := newFlowChild(50, 20, FlowBlock)
	a.Style().WidthPct = 0.5
	b := newFlowChild(50, 20, FlowBlock)
	b.Style().HeightPct = 0.25
	FlowLayout{}.Apply([]Widget{a, b}, Rect{X: 0, Y: 0, W: 400, H: 200})

	if a.Bounds().W != 200 {
		t.Errorf("WidthPct 0.5 of 400: got %v, want 200", a.Bounds().W)
	}
	if a.Bounds().X != 0 {
		t.Errorf("pct-width block X = %v, want 0 (left-aligned like explicit width)", a.Bounds().X)
	}
	if b.Bounds().H != 50 {
		t.Errorf("HeightPct 0.25 of 200: got %v, want 50", b.Bounds().H)
	}
}

// Auto horizontal margins on an explicit-width block absorb the leftover
// band space: both auto centers, left-only pushes right.
func TestFlowLayoutAutoMargins(t *testing.T) {
	center := newFlowChild(100, 20, FlowBlock)
	center.Style().Width = 100
	center.Style().MarginLeftAuto = true
	center.Style().MarginRightAuto = true
	right := newFlowChild(100, 20, FlowBlock)
	right.Style().Width = 100
	right.Style().MarginLeftAuto = true
	FlowLayout{}.Apply([]Widget{center, right}, Rect{X: 0, Y: 0, W: 400, H: 200})

	if center.Bounds().X != 150 {
		t.Errorf("margin:0 auto X = %v, want 150 ((400-100)/2)", center.Bounds().X)
	}
	if right.Bounds().X != 300 {
		t.Errorf("margin-left:auto X = %v, want 300 (pushed to right edge)", right.Bounds().X)
	}
}

func TestFlowLayoutMeasureHeight(t *testing.T) {
	a := newFlowChild(50, 20, FlowBlock)
	b := newFlowChild(50, 30, FlowBlock)
	got := FlowLayout{}.Measure([]Widget{a, b}, Size{W: 200, H: 0})
	if got.H != 50 {
		t.Errorf("flow measure H = %v, want 50 (20+30)", got.H)
	}
	// Width is the intrinsic content width (widest child = 50), NOT the
	// full available width — a flow box used as a flex item must report
	// its content size so flex-basis sizes it to its content.
	if got.W != 50 {
		t.Errorf("flow measure W = %v, want 50 (intrinsic content width)", got.W)
	}
}

// Percentage min/max sizes resolve against the band, clamping the block.
// max-width:50% caps a full-width block; min-height:50% floors its height.
func TestFlowLayoutPercentMinMax(t *testing.T) {
	capped := newFlowChild(50, 20, FlowBlock)
	capped.Style().MaxWidthPct = 0.5 // 50% of 400 = 200
	tall := newFlowChild(50, 20, FlowBlock)
	tall.Style().MinHeightPct = 0.5 // 50% of 200 = 100
	FlowLayout{}.Apply([]Widget{capped, tall}, Rect{X: 0, Y: 0, W: 400, H: 200})

	if capped.Bounds().W != 200 {
		t.Errorf("max-width:50%% of 400: got %v, want 200 (full-width block capped)", capped.Bounds().W)
	}
	if tall.Bounds().H != 100 {
		t.Errorf("min-height:50%% of 200: got %v, want 100", tall.Bounds().H)
	}
}

func TestFlowMaxContentFloatsSideBySide(t *testing.T) {
	float := func(w float32, side FloatSide, clear ClearSide) *flowChild {
		c := newFlowChild(w, 10, FlowBlock)
		c.Style().Width, c.Style().Float, c.Style().Clear = w, side, clear
		return c
	}
	got := FlowLayout{}.MaxContentWidth([]Widget{float(75, FloatLeft, ClearNone), float(75, FloatLeft, ClearNone), float(30, FloatRight, ClearNone)})
	if got != 180 {
		t.Errorf("floats max-content = %v, want 180 (side by side)", got)
	}
	got = FlowLayout{}.MaxContentWidth([]Widget{float(75, FloatLeft, ClearNone), float(60, FloatLeft, ClearLeft)})
	if got != 75 {
		t.Errorf("cleared float max-content = %v, want 75", got)
	}
}

func TestFlowBlockMinWidthWinsOverMaxWidth(t *testing.T) {
	c := newFlowChild(50, 20, FlowBlock)
	c.Style().MinWidth, c.Style().MaxWidth = 120, 80
	FlowLayout{}.Apply([]Widget{c}, Rect{W: 200, H: 100})
	if c.Bounds().W != 120 {
		t.Errorf("width = %v, want 120 (min-width beats max-width)", c.Bounds().W)
	}
}

// lastLineRun is an inline run whose last line ends at x = end.
type lastLineRun struct {
	flowChild
	end float32
}

func (r *lastLineRun) LastLineEnd(w float32) (top, right float32, ok bool) { return 0, r.end, true }

func TestFlowRightFloatJoinsPrecedingLine(t *testing.T) {
	run := &lastLineRun{end: 120}
	run.flowChild = *newFlowChild(0, 20, FlowBlock)
	run.SetSelf(run)
	fl := newFlowChild(60, 20, FlowBlock)
	fl.Style().Width, fl.Style().Float = 60, FloatRight
	wide := newFlowChild(0, 20, FlowBlock)
	wide.Style().Width, wide.Style().Float = 150, FloatRight
	FlowLayout{Floats: &FloatState{}}.Apply([]Widget{run, fl, wide}, Rect{W: 300, H: 100})
	if fl.Bounds().Y != 0 || fl.Bounds().X != 240 {
		t.Errorf("fitting float at %v, want on the run's line at x=240", fl.Bounds())
	}
	if wide.Bounds().Y != 20 {
		t.Errorf("float too wide for the line's rest at y=%v, want below (20)", wide.Bounds().Y)
	}
}

// collapser is a flow container whose margins collapse with its children.
type collapser struct {
	Container
}

func (c *collapser) MarginsCollapseWithChildren() bool { return true }

// An empty first child's margins collapse through it into the container's
// top margin, and the next block's top margin adjoins them (CSS 2.1 §8.3.1).
func TestFlowLeadingEmptyBlockCollapsesIntoParent(t *testing.T) {
	empty := newFlowChild(0, 0, FlowBlock)
	empty.Style().Margin = Insets{Top: 16, Bottom: 16}
	next := newFlowChild(0, 30, FlowBlock)
	host := &collapser{Container: *NewContainer(FlowLayout{}, empty, next)}
	host.SetSelf(host)
	host.Style().Padding = Insets{}
	head := newFlowChild(0, 30, FlowBlock)
	head.Style().Margin = Insets{Bottom: 20}
	outer := NewContainer(FlowLayout{}, head, host)
	outer.Style().Padding = Insets{}
	outer.Layout(Rect{W: 200, H: 200})
	if y := host.Bounds().Y; y != 50 {
		t.Errorf("container y = %v, want 50 (max(20, 16, 16) below the header)", y)
	}
	if y := next.Bounds().Y; y != 50 {
		t.Errorf("block after the empty one y = %v, want 50", y)
	}
}
