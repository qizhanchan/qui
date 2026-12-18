package qui

import (
	"fmt"
	"log"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"
)

// QUI_DEBUG_DAMAGE=1 logs once a second which widgets invalidated the most
// area (logical px², summed over the second) and how often — the text form
// of Chrome DevTools' Paint flashing. A page that should be idle but keeps
// the raster busy shows its culprit at the top. Widgets can name
// themselves through DamageLabeler (htmlcss elements print tag.class#id);
// bare Window.InvalidateRect calls are attributed to their caller, and the
// rectangles animators and Tickables return from Tick — damage that never
// passes through Invalidate — to the animated widget (anim:, tick:,
// selftick:).
var debugDamage = os.Getenv("QUI_DEBUG_DAMAGE") == "1"

// DamageLabeler names a widget in QUI_DEBUG_DAMAGE output.
type DamageLabeler interface{ DamageLabel() string }

type damageSource struct {
	area  float64
	count int
}

type damageDebug struct {
	start   time.Time
	sources map[string]*damageSource
}

func damageLabel(w Widget) string {
	if l, ok := w.(DamageLabeler); ok {
		return l.DamageLabel()
	}
	return reflect.TypeOf(w).String()
}

// noteDamage records r as invalidated by label.
func (w *Window) noteDamage(label string, r Rect) {
	if r.IsEmpty() {
		return
	}
	if w.compositeOnlyInv > 0 {
		// Pixels a retained layer already holds, put together again
		// (InvalidateCompositeRect): no content cache re-rasters for it.
		label += "(composite)"
	}
	d := w.damageDbg
	if d == nil {
		d = &damageDebug{start: time.Now(), sources: map[string]*damageSource{}}
		w.damageDbg = d
	}
	s := d.sources[label]
	if s == nil {
		s = &damageSource{}
		d.sources[label] = s
	}
	s.area += float64(r.W) * float64(r.H)
	s.count++
	if time.Since(d.start) < time.Second {
		return
	}
	type row struct {
		label string
		damageSource
	}
	var rows []row
	var total float64
	for l, s := range d.sources {
		rows = append(rows, row{l, *s})
		total += s.area
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].area > rows[j].area })
	var b strings.Builder
	for i, r := range rows {
		if i == 8 {
			break
		}
		fmt.Fprintf(&b, " %s=%.0fk×%d", r.label, r.area/1000, r.count)
	}
	log.Printf("qui/damage %.1fs: total=%.0fk px² from %d sources:%s", time.Since(d.start).Seconds(), total/1000, len(rows), b.String())
	w.damageDbg = nil
}

// noteTickDamage records r, returned by a Tick of kind ("anim": an
// Animator, "tick": a Tickable widget, "selftick": a SelfTicker), against
// the widget it animates, or the ticker's type.
func (w *Window) noteTickDamage(kind string, ticker any, wd Widget, r Rect) {
	label := kind + ":"
	switch {
	case wd != nil:
		label += damageLabel(wd)
	case ticker != nil:
		label += reflect.TypeOf(ticker).String()
	}
	w.noteDamage(label, r)
}

// damageCaller names the function that called Window.InvalidateRect.
func damageCaller() string { return "caller:" + damageCallerAt(2) }

// damageCallerAt names the function skip frames above its caller,
// skipping the engine's own invalidation helpers.
func damageCallerAt(skip int) string {
	pcs := make([]uintptr, 8)
	n := runtime.Callers(skip+2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		name := f.Function
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if !strings.Contains(name, "Invalidat") && !strings.HasSuffix(name, ".CompositeOnly") || !more {
			return name
		}
	}
}
