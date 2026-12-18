package qui

import (
	"image"
	"math"
	"testing"
	"time"
	"unsafe"
)

// A motion sampled from a curve gives the curve back: two samples for a
// straight line that starts over every period, many for an eased one, and
// the place reached at the end for one that stops.
func TestSceneMotionFollowsItsCurve(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	const period = 3 * time.Second
	line := func(at time.Time) (float32, float32, bool) {
		p := float64(at.Sub(start)%period) / float64(period)
		return float32(-1700 * p), 0, true
	}
	m, ok := SampleSceneMotion(start, period, 0, line)
	if !ok || len(m.Samples) != 2 {
		t.Fatalf("a straight line: ok %v, %d samples, want 2", ok, len(m.Samples))
	}
	for _, d := range []time.Duration{0, 700 * time.Millisecond, 2999 * time.Millisecond, 3 * time.Second, 10*time.Second + 123*time.Millisecond} {
		want, _, _ := line(start.Add(d))
		if got, _ := m.At(start.Add(d)); math.Abs(float64(got-want)) > 0.6 {
			t.Fatalf("line at %v: %v, want %v", d, got, want)
		}
	}

	ease := func(at time.Time) (float32, float32, bool) {
		p := float64(at.Sub(start)%period) / float64(period)
		return float32(400 * p * p), float32(-50 * math.Sin(p*math.Pi)), true
	}
	m, ok = SampleSceneMotion(start, period, 0, ease)
	if !ok || len(m.Samples) < 16 {
		t.Fatalf("an eased curve: ok %v, %d samples", ok, len(m.Samples))
	}
	for _, d := range []time.Duration{50 * time.Millisecond, 1234 * time.Millisecond, 5 * time.Second} {
		wx, wy, _ := ease(start.Add(d))
		if gx, gy := m.At(start.Add(d)); math.Abs(float64(gx-wx)) > 0.1 || math.Abs(float64(gy-wy)) > 0.1 {
			t.Fatalf("eased at %v: %v,%v want %v,%v", d, gx, gy, wx, wy)
		}
	}

	// Two and a half iterations in all: it holds where it stopped.
	m, ok = SampleSceneMotion(start, period, 7500*time.Millisecond, line)
	if !ok {
		t.Fatal("a finite animation was not sampled")
	}
	if got, _ := m.At(start.Add(time.Minute)); math.Abs(float64(got-(-850))) > 1 {
		t.Fatalf("after its end: %v, want -850 (half an iteration)", got)
	}
	if got, _ := m.At(start.Add(-time.Second)); got != 0 {
		t.Fatalf("before its start: %v, want 0", got)
	}

	// A curve that is not a plain move somewhere cannot be described.
	if _, ok := SampleSceneMotion(start, period, 0, func(at time.Time) (float32, float32, bool) {
		return 0, 0, at.Sub(start) < time.Second
	}); ok {
		t.Fatal("a curve that fails mid-period was sampled")
	}
}

// What a remote page may ask the host to draw as an overlay: scenes with
// real bitmaps and finite motion, shown nowhere outside the page's frame —
// the draw runs on the host's window, over its own interface.
func TestRemoteOverlayDrawsValidated(t *testing.T) {
	bounds := image.Rect(0, 0, 800, 600)
	scene := func(clip image.Rectangle, pix *image.RGBA, x float32) *OverlayScene {
		return &OverlayScene{Layers: []SceneLayer{{Clip: clip, Interest: clip.Inset(-100),
			Tiles:  []SceneTile{{Key: "t", Ver: 1, Pix: pix, At: clip.Min}},
			Motion: SceneMotion{Start: time.Now(), Period: time.Second, Samples: [][2]float32{{0, 0}, {x, 0}}}}}}
	}
	pix := image.NewRGBA(image.Rect(0, 0, 64, 64))
	got := (&PageHost{}).remoteDraws([]PageRetainedDraw{
		{Key: 1, Scene: scene(image.Rect(100, 100, 2000, 300), pix, -50)},                                           // clipped to the frame
		{Key: 2, Scene: scene(image.Rect(900, 100, 1000, 300), pix, -50)},                                           // outside it
		{Key: 3, Scene: scene(image.Rect(0, 0, 100, 100), nil, -50)},                                                // no pixels
		{Key: 4, Scene: scene(image.Rect(0, 0, 100, 100), pix, float32(math.NaN()))},                                // not a place
		{Key: 5, Scene: scene(image.Rect(0, 0, 100, 100), pix.SubImage(image.Rect(8, 8, 32, 32)).(*image.RGBA), 0)}, // not its own buffer
		{Key: nil, Scene: scene(image.Rect(0, 0, 100, 100), pix, 0)},
		{Key: 6},
	}, bounds)
	if len(got) != 1 || got[0].Key != 1 || got[0].Draw == nil {
		t.Fatalf("kept %d draws (%v), want only the first", len(got), got)
	}
	if c := got[0].Scene.Layers[0].Clip; c != image.Rect(100, 100, 800, 300) {
		t.Fatalf("clip %v, want it cut to the frame", c)
	}

	// Committed, they reach the view with the frame; a frame that does not
	// name them leaves them as they are; forgotten keys are passed on.
	h := NewRemotePageHost(nopLink{}, 400, 300, 2)
	commit := func(f RemoteFrame) PageCompositorFrame {
		t.Helper()
		f.Size = image.Pt(800, 600)
		if !h.CommitRemoteFrame(f) {
			t.Fatal("frame refused")
		}
		out, ok := h.TakeCompositorFrame()
		if !ok {
			t.Fatal("no frame to take")
		}
		return out
	}
	f := commit(RemoteFrame{DrawsSet: true, Draws: []PageRetainedDraw{{Key: 1, Scene: scene(image.Rect(0, 0, 100, 100), pix, -50)}}})
	if len(f.Draws) != 1 || f.Draws[0].Draw == nil {
		t.Fatalf("committed draws: %v", f.Draws)
	}
	seq := f.DrawsSeq
	f.Release()
	f = commit(RemoteFrame{Forget: []any{"gone"}})
	if len(f.Draws) != 1 || f.DrawsSeq != seq || len(f.Forget) != 1 {
		t.Fatalf("a frame without draws: %d draws, seq %d (was %d), forget %v", len(f.Draws), f.DrawsSeq, seq, f.Forget)
	}
	f.Release()
	f = commit(RemoteFrame{DrawsSet: true})
	if len(f.Draws) != 0 || f.DrawsSeq == seq {
		t.Fatalf("an empty draw list: %d draws, seq %d (was %d)", len(f.Draws), f.DrawsSeq, seq)
	}
	f.Release()
}

// effectRecorder is a Compositor that records what a scene draws.
type effectRecorder struct {
	plain   []Rect
	effects []PixelEffects
	dsts    []Rect
}

func (e *effectRecorder) DrawPixelBuffer(unsafe.Pointer, Rect, Rect) bool { return false }
func (e *effectRecorder) DrawPixels(_ any, _ uint64, _ unsafe.Pointer, _, _, _ int, _ bool, _, dst Rect) bool {
	e.plain = append(e.plain, dst)
	return true
}
func (e *effectRecorder) DrawYUV420(any, uint64, [3]YUVPlane, [9]float32, [3]float32, [3]float32, Rect, Rect) bool {
	return false
}
func (e *effectRecorder) FramebufferSize() Size { return Size{W: 1000, H: 1000} }
func (e *effectRecorder) DrawPixelsEffect(_ any, _ uint64, _ unsafe.Pointer, _, _, _ int, _ bool, _, dst Rect, fx PixelEffects) bool {
	e.effects = append(e.effects, fx)
	e.dsts = append(e.dsts, dst)
	return true
}

// plainOnly hides the effects capability of an effectRecorder.
type plainOnly struct{ Compositor }

// A scene's layer is drawn with its opacity and through its mask as
// effects of the compositor (RFC 0010): clipped to the mask's rectangle,
// and not at all where the compositor cannot apply the mask.
func TestOverlaySceneDrawsEffects(t *testing.T) {
	tile := func(key string) SceneTile {
		return SceneTile{Key: key, Ver: 1, Pix: image.NewRGBA(image.Rect(0, 0, 40, 20)), At: image.Pt(100, 100)}
	}
	still := SceneMotion{Samples: [][2]float32{{0, 0}}}
	sc := &OverlayScene{
		Masks: []SceneMask{{Key: "m", Ver: 7, Pix: image.NewAlpha(image.Rect(0, 0, 30, 30)), Rect: image.Rect(90, 90, 120, 120)}},
		Layers: []SceneLayer{
			{Clip: image.Rect(0, 0, 500, 500), Tiles: []SceneTile{tile("plain")}, Motion: still},
			{Clip: image.Rect(0, 0, 500, 500), Tiles: []SceneTile{tile("faded")}, Motion: still, Opacity: 0.8},
			{Clip: image.Rect(0, 0, 500, 500), Tiles: []SceneTile{tile("masked")}, Motion: still, Opacity: 0.5, Mask: 1},
		},
	}
	if !sc.valid() {
		t.Fatal("the scene should be valid")
	}
	rec := &effectRecorder{}
	sc.Draw(rec)
	if len(rec.plain) != 1 || len(rec.effects) != 2 {
		t.Fatalf("drew %d plain and %d effect bitmaps, want 1 and 2", len(rec.plain), len(rec.effects))
	}
	if fx := rec.effects[0]; fx.Opacity != 0.8 || fx.MaskPix != nil {
		t.Errorf("the faded layer's effects = %+v, want opacity 0.8 and no mask", fx)
	}
	fx := rec.effects[1]
	if fx.Opacity != 0.5 || fx.MaskPix == nil || fx.MaskKey != "m" || fx.MaskVer != 7 || fx.MaskW != 30 || fx.MaskH != 30 ||
		fx.MaskRect != (Rect{X: 90, Y: 90, W: 30, H: 30}) {
		t.Errorf("the masked layer's effects = %+v", fx)
	}
	// The tile is at 100,100 40×20; inside the mask only 20×20 of it.
	if d := rec.dsts[1]; d != (Rect{X: 100, Y: 100, W: 20, H: 20}) {
		t.Errorf("the masked layer drew at %+v, want its part inside the mask", d)
	}

	// Without the capability: opacity is lost (the bitmap shows), a masked
	// layer is not drawn — it shows only through its mask.
	rec = &effectRecorder{}
	sc.Draw(plainOnly{rec})
	if len(rec.plain) != 2 || len(rec.effects) != 0 {
		t.Errorf("without effects: %d plain draws, %d effect draws; want 2 and 0", len(rec.plain), len(rec.effects))
	}

	bad := *sc
	bad.Layers = append([]SceneLayer(nil), sc.Layers...)
	bad.Layers[2].Mask = 2
	if bad.valid() {
		t.Error("a layer naming a mask that is not there should not be valid")
	}
	bad = *sc
	bad.Masks = []SceneMask{{Key: "m", Ver: 1, Pix: image.NewAlpha(image.Rect(0, 0, 4, 4))}}
	if bad.valid() {
		t.Error("a mask with no rectangle should not be valid")
	}
}
