package htmlcss

import "testing"

func TestImageSetURL(t *testing.T) {
	cases := []struct {
		v    string
		dpr  float32
		want string
	}{
		{`image-set(url(a.png) 1x, url(b.png) 2x)`, 1, "a.png"},
		{`image-set(url(a.png) 1x, url(b.png) 2x)`, 2, "b.png"},
		{`image-set(url(a.png) 1x, url(b.png) 2x)`, 3, "b.png"},
		{`image-set("a.png" 1x, "b.png" 2dppx)`, 1.5, "b.png"},
		{`-webkit-image-set(url(a.png) 1x, url(b.png) 192dpi)`, 2, "b.png"},
		{`image-set("a.jxl" type("image/jxl") 1x, "a.png" type("image/png") 1x)`, 1, "a.png"},
		{`image-set("a.png")`, 1, "a.png"},
	}
	for _, c := range cases {
		if got, _ := imageSetURL(c.v, c.dpr); got != c.want {
			t.Errorf("imageSetURL(%s, %v) = %q, want %q", c.v, c.dpr, got, c.want)
		}
	}
}
