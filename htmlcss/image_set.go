package htmlcss

import (
	"strings"
)

// image-set() picks one of its options for the display (css-images-4
// §2.2), as Chrome's CSSImageSetValue does: the options whose type() is
// supported, the lowest resolution at or above the device pixel ratio,
// else the highest.

var imageSetTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/jpg": true, "image/gif": true,
	"image/webp": true, "image/svg+xml": true, "image/bmp": true, "image/x-icon": true, "image/avif": true}

// imageSetURL returns the url image-set() (or -webkit-image-set()) picks;
// false when v is not one or no option is a usable url / string.
func imageSetURL(v string, dpr float32) (string, bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	var inner string
	switch {
	case strings.HasPrefix(low, "image-set(") && strings.HasSuffix(v, ")"):
		inner = v[len("image-set(") : len(v)-1]
	case strings.HasPrefix(low, "-webkit-image-set(") && strings.HasSuffix(v, ")"):
		inner = v[len("-webkit-image-set(") : len(v)-1]
	default:
		return "", false
	}
	best, bestRes := "", float32(-1)
	for _, opt := range splitTopLevel(inner, ',') {
		var url string
		res := float32(1)
		usable := true
		for _, t := range fieldsTopLevel(strings.TrimSpace(opt)) {
			lt := strings.ToLower(t)
			switch {
			case strings.HasPrefix(lt, "url("):
				if u, ok := parseCSSURL(t); ok {
					url = u
				}
			case len(t) >= 2 && (t[0] == '"' || t[0] == '\''):
				if s, ok := unquoteCSS(t); ok {
					url = s
				}
			case strings.HasPrefix(lt, "type(") && strings.HasSuffix(lt, ")"):
				if s, ok := unquoteCSS(t[5 : len(t)-1]); !ok || !imageSetTypes[strings.ToLower(s)] {
					usable = false
				}
			default:
				if r, ok := imageSetResolution(lt); ok {
					res = r
				}
			}
		}
		if url == "" || !usable {
			continue
		}
		// The lowest resolution >= dpr wins; below dpr, the highest.
		switch {
		case bestRes < 0:
		case res >= dpr && (bestRes < dpr || res < bestRes):
		case res < dpr && bestRes < dpr && res > bestRes:
		default:
			continue
		}
		best, bestRes = url, res
	}
	return best, best != ""
}

// imageSetResolution reads an option's <resolution> in dppx.
func imageSetResolution(t string) (float32, bool) {
	for _, u := range []struct {
		unit string
		f    float32
	}{{"dppx", 1}, {"dpcm", 2.54 / 96}, {"dpi", 1.0 / 96}, {"x", 1}} {
		if strings.HasSuffix(t, u.unit) {
			if n, ok := parseFloat(strings.TrimSuffix(t, u.unit)); ok && n > 0 {
				return n * u.f, true
			}
		}
	}
	return 0, false
}
