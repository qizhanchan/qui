package htmlcss

import (
	"strings"
)

// The background shorthand as a declaration block sets and reads it
// (css-backgrounds-3 §3.10, cssom-1), in the forms Chrome serializes:
// each layer's position splits into background-position-x / -y, and the
// shorthand reads back with initial components omitted.

var backgroundLonghandOrder = []string{"background-image", "background-position-x", "background-position-y",
	"background-size", "background-repeat", "background-attachment", "background-origin", "background-clip",
	"background-color"}

func isHorizEdge(s string) bool { return s == "left" || s == "right" }
func isVertEdge(s string) bool  { return s == "top" || s == "bottom" }
func isPosKeyword(s string) bool {
	return isHorizEdge(s) || isVertEdge(s) || s == "center"
}

// splitPositionXY splits a <bg-position> (1–4 components) into its
// horizontal and vertical parts as written ("left 10px", "center", "20%").
func splitPositionXY(toks []string) (x, y string, ok bool) {
	for i := range toks {
		toks[i] = strings.ToLower(toks[i])
	}
	switch len(toks) {
	case 1:
		t := toks[0]
		switch {
		case isVertEdge(t):
			return "center", t, true
		case isHorizEdge(t), t == "center":
			return t, "center", true
		default:
			return t, "center", true
		}
	case 2:
		a, b := toks[0], toks[1]
		if isVertEdge(a) || isHorizEdge(b) || (a == "center" && isHorizEdge(b)) {
			if isPosKeyword(a) && isPosKeyword(b) {
				return b, a, true
			}
			if isVertEdge(a) || isHorizEdge(b) {
				return "", "", false // `top 10px` as two values is invalid
			}
		}
		if (!isPosKeyword(a) && isVertEdge(a)) || (isPosKeyword(b) && isHorizEdge(b)) {
			return "", "", false
		}
		return a, b, true
	}
	// Three or four components: keyword [offset] keyword [offset].
	var groups [][]string
	for _, t := range toks {
		if isPosKeyword(t) {
			groups = append(groups, []string{t})
		} else if len(groups) > 0 && len(groups[len(groups)-1]) == 1 && groups[len(groups)-1][0] != "center" {
			groups[len(groups)-1] = append(groups[len(groups)-1], t)
		} else {
			return "", "", false
		}
	}
	if len(groups) != 2 {
		return "", "", false
	}
	g0, g1 := groups[0], groups[1]
	switch {
	case isVertEdge(g0[0]) || isHorizEdge(g1[0]):
		g0, g1 = g1, g0
	case g0[0] == "center" && isHorizEdge(g1[0]):
		g0, g1 = g1, g0
	}
	if isVertEdge(g0[0]) || isHorizEdge(g1[0]) {
		return "", "", false
	}
	return strings.Join(g0, " "), strings.Join(g1, " "), true
}

// joinPositionXY writes one layer's position from its axes: an offset from
// an edge on one axis does not combine with a bare <length-percentage> on
// the other, which then anchors to its own default edge.
func joinPositionXY(x, y string) string {
	xEdge, yEdge := len(strings.Fields(x)) == 2, len(strings.Fields(y)) == 2
	bare := func(s string) bool { f := strings.Fields(s); return len(f) == 1 && !isPosKeyword(f[0]) }
	if xEdge && bare(y) {
		y = "top " + y
	}
	if yEdge && bare(x) {
		x = "left " + x
	}
	return x + " " + y
}

// expandBackground splits a background shorthand into its longhands, each
// a comma list with one entry per layer; false when it does not parse.
func expandBackground(v string) (map[string]string, bool) {
	layers := splitTopLevel(v, ',')
	per := map[string][]string{}
	for i, layer := range layers {
		l := strings.TrimSpace(layer)
		if l == "" {
			return nil, false
		}
		parts := parseBackgroundLayer(l)
		if parts["color"] != "" && i != len(layers)-1 {
			return nil, false // only the final layer carries a color
		}
		img := parts["image"]
		if img == "" {
			img = "none"
		}
		x, y := "0%", "0%"
		if p := fieldsTopLevel(parts["position"]); len(p) > 0 {
			var ok bool
			if x, y, ok = splitPositionXY(p); !ok {
				return nil, false
			}
		}
		size := parts["size"]
		if size == "" {
			size = "auto"
		} else if parts["position"] == "" {
			return nil, false // a size only follows a position
		}
		repeat := parts["repeat"]
		if repeat == "" {
			repeat = "repeat"
		}
		att := parts["attachment"]
		if att == "" {
			att = "scroll"
		}
		origin, clip := parts["origin"], parts["clip"]
		if origin == "" {
			origin = "padding-box"
		}
		if clip == "" {
			clip = "border-box"
		}
		for k, val := range map[string]string{"background-image": img, "background-position-x": x,
			"background-position-y": y, "background-size": size, "background-repeat": repeat,
			"background-attachment": att, "background-origin": origin, "background-clip": clip} {
			per[k] = append(per[k], val)
		}
		if i == len(layers)-1 {
			c := parts["color"]
			if c == "" {
				c = "transparent"
			}
			per["background-color"] = []string{c}
		}
	}
	out := map[string]string{}
	for k, l := range per {
		out[k] = strings.Join(l, ", ")
	}
	return out, true
}

// serializeBackground writes the background shorthand from its longhands
// (each already a comma list), omitting initial components; false when
// the lists disagree in length.
func serializeBackground(vals map[string]string) (string, bool) {
	list := func(lh string) []string {
		var out []string
		for _, s := range splitTopLevel(vals[lh], ',') {
			out = append(out, strings.TrimSpace(s))
		}
		return out
	}
	images := list("background-image")
	n := len(images)
	cols := map[string][]string{}
	for _, lh := range backgroundLonghandOrder[1:8] {
		l := list(lh)
		if len(l) != n {
			return "", false
		}
		cols[lh] = l
	}
	var out []string
	for i := 0; i < n; i++ {
		var parts []string
		at := func(lh string) string { return strings.ToLower(cols[lh][i]) }
		if img := SerializeSpecified("background-image", images[i]); !strings.EqualFold(img, "none") {
			parts = append(parts, img)
		}
		x, y := SerializeSpecified("background-position-x", cols["background-position-x"][i]),
			SerializeSpecified("background-position-y", cols["background-position-y"][i])
		size := SerializeSpecified("background-size", cols["background-size"][i])
		if f := strings.Fields(size); len(f) == 1 && size != "cover" && size != "contain" && size != "auto" {
			size += " auto" // a <bg-size> serializes as two values here
		}
		posInitial := x == "0%" && y == "0%"
		if !posInitial || (size != "auto" && size != "auto auto") {
			p := joinPositionXY(x, y)
			if size != "auto" && size != "auto auto" {
				p += " / " + size
			}
			parts = append(parts, p)
		}
		if r := canonicalRepeat(at("background-repeat")); r != "repeat" {
			parts = append(parts, r)
		}
		if a := at("background-attachment"); a != "scroll" {
			parts = append(parts, a)
		}
		origin, clip := at("background-origin"), at("background-clip")
		if strings.Contains(clip, "border-area") || strings.Contains(clip, "text") {
			if origin != "border-box" {
				parts = append(parts, origin)
			}
			parts = append(parts, clip)
		} else if origin != "padding-box" || clip != "border-box" {
			if origin == clip {
				parts = append(parts, origin)
			} else {
				parts = append(parts, origin, clip)
			}
		}
		if i == n-1 {
			if c := SerializeSpecified("background-color", vals["background-color"]); !strings.EqualFold(c, "transparent") {
				parts = append(parts, c)
			}
		}
		if len(parts) == 0 {
			parts = []string{"none"}
		}
		out = append(out, strings.Join(parts, " "))
	}
	return strings.Join(out, ", "), true
}

// canonicalRepeat collapses two-keyword background-repeat values.
func canonicalRepeat(r string) string {
	f := strings.Fields(r)
	if len(f) == 2 {
		switch {
		case f[0] == f[1]:
			return f[0]
		case f[0] == "repeat" && f[1] == "no-repeat":
			return "repeat-x"
		case f[0] == "no-repeat" && f[1] == "repeat":
			return "repeat-y"
		}
	}
	return r
}

// computedPositionAxis is one axis of a position as a computed value: a
// keyword as a percentage, an offset from the far edge as calc() (or the
// complementary percentage).
func computedPositionAxis(s string, vertical bool) string {
	f := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	pct := map[string]string{"left": "0%", "top": "0%", "center": "50%", "right": "100%", "bottom": "100%"}
	switch len(f) {
	case 1:
		if p, ok := pct[f[0]]; ok {
			return p
		}
		return f[0]
	case 2:
		edge, off := f[0], f[1]
		if edge == "left" || edge == "top" {
			return off
		}
		if strings.HasSuffix(off, "%") {
			if v, ok := parseFloat(strings.TrimSuffix(off, "%")); ok {
				return fmtNum(float64(100-v)) + "%"
			}
		}
		if strings.HasPrefix(off, "-") {
			return "calc(100% + " + off[1:] + ")"
		}
		return "calc(100% - " + off + ")"
	}
	return s
}

// expandBorderImage splits `border-image: <source> || <slice> [/ <width>
// | / <width>? / <outset>]? || <repeat>` into its longhands, the omitted
// ones initial (css-backgrounds-3 §6.8).
func expandBorderImage(v string) (map[string]string, bool) {
	toks := fieldsTopLevel(strings.Join(splitTopLevel(v, '/'), " / "))
	out := map[string]string{"border-image-source": "none", "border-image-slice": "100%",
		"border-image-width": "1", "border-image-outset": "0", "border-image-repeat": "stretch"}
	var source, repeat, slice, width, outset []string
	stage := 0 // 0 slice, 1 width, 2 outset (after a slash)
	sliceDone := false
	isRepeat := func(t string) bool {
		switch strings.ToLower(t) {
		case "stretch", "repeat", "round", "space":
			return true
		}
		return false
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		lt := strings.ToLower(t)
		switch {
		case t == "/":
			if len(slice) == 0 || stage == 2 {
				return nil, false
			}
			stage++
		case isRepeat(t):
			if len(repeat) > 0 && (i == 0 || !isRepeat(toks[i-1])) || len(repeat) == 2 {
				return nil, false
			}
			repeat = append(repeat, lt)
			if stage > 0 {
				sliceDone = true
			}
		case lt == "none" || isFillImage(t):
			if len(source) > 0 {
				return nil, false
			}
			source = append(source, t)
			if len(slice) > 0 {
				sliceDone = true
			}
		default:
			switch stage {
			case 0:
				if sliceDone {
					return nil, false
				}
				slice = append(slice, lt)
			case 1:
				width = append(width, lt)
			case 2:
				outset = append(outset, lt)
			}
		}
	}
	if len(source) > 0 {
		out["border-image-source"] = source[0]
	}
	if len(slice) > 0 {
		out["border-image-slice"] = strings.Join(slice, " ")
	}
	if len(width) > 0 {
		out["border-image-width"] = strings.Join(width, " ")
	}
	if len(outset) > 0 {
		out["border-image-outset"] = strings.Join(outset, " ")
	}
	if len(repeat) > 0 {
		out["border-image-repeat"] = strings.Join(repeat, " ")
	}
	for lh, val := range out {
		if !CSSSupports(lh, val) {
			return nil, false
		}
	}
	return out, true
}

// serializeBorderImage writes border-image from its longhands as Chrome
// does: `none` when every component is initial, else every component
// (source slice / width / outset repeat), a doubled repeat keyword once.
func serializeBorderImage(vals map[string]string) (string, bool) {
	get := func(lh string) string { return SerializeSpecified(lh, vals[lh]) }
	src, slice, width, outset := get("border-image-source"), get("border-image-slice"), get("border-image-width"), get("border-image-outset")
	repeat := get("border-image-repeat")
	if f := strings.Fields(repeat); len(f) == 2 && f[0] == f[1] {
		repeat = f[0]
	}
	if strings.EqualFold(src, "none") && slice == "100%" && width == "1" && outset == "0" && repeat == "stretch" {
		return "none", true
	}
	return src + " " + slice + " / " + width + " / " + outset + " " + repeat, true
}

// borderRadiusCorners are border-radius's longhands in the order its
// values assign them.
var borderRadiusCorners = [4]string{"border-top-left-radius", "border-top-right-radius",
	"border-bottom-right-radius", "border-bottom-left-radius"}

// expandBorderRadius splits `border-radius: <h>{1,4} [/ <v>{1,4}]?` into
// its corners, each `h` or `h v` (css-backgrounds-3 §5.1).
func expandBorderRadius(v string) ([4]string, bool) {
	var out [4]string
	halves := splitTopLevel(v, '/')
	if len(halves) > 2 {
		return out, false
	}
	idx := [5][4]int{{}, {0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}
	var hv [2][4]string
	for k, half := range halves {
		f := fieldsTopLevel(strings.TrimSpace(half))
		if len(f) == 0 || len(f) > 4 {
			return out, false
		}
		for i := 0; i < 4; i++ {
			hv[k][i] = f[idx[len(f)][i]]
		}
	}
	if len(halves) == 1 {
		hv[1] = hv[0]
	}
	for i := 0; i < 4; i++ {
		out[i] = hv[0][i]
		if hv[1][i] != hv[0][i] {
			out[i] += " " + hv[1][i]
		}
		if !CSSSupports(borderRadiusCorners[i], out[i]) {
			return out, false
		}
	}
	return out, true
}

// serializeBorderRadius writes border-radius from its corners: each half
// collapsed like a box shorthand, the vertical half only when it differs.
func serializeBorderRadius(vals map[string]string) (string, bool) {
	var h, v []string
	for _, lh := range borderRadiusCorners {
		f := strings.Fields(SerializeSpecified(lh, vals[lh]))
		switch len(f) {
		case 1:
			h, v = append(h, f[0]), append(v, f[0])
		case 2:
			h, v = append(h, f[0]), append(v, f[1])
		default:
			return "", false
		}
	}
	hs, vs := strings.Join(collapseSides(h), " "), strings.Join(collapseSides(v), " ")
	if hs == vs {
		return hs, true
	}
	return hs + " / " + vs, true
}
