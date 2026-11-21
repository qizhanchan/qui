package csssyntax

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// benchCSS returns a large real stylesheet: $CSSSYNTAX_BENCH_CSS, or a frozen
// site stylesheet from a sibling q-browser checkout's corpus (GitHub's
// primer CSS, ~820 KB; Tailwind's site CSS, ~650 KB), or, failing both, a
// synthesized sheet of similar shape.
func benchCSS(b *testing.B) (name, src string) {
	if p := os.Getenv("CSSSYNTAX_BENCH_CSS"); p != "" {
		data, err := os.ReadFile(p)
		if err != nil {
			b.Fatal(err)
		}
		return filepath.Base(p), string(data)
	}
	candidates := []string{
		"q-browser/corpus/github-repo/res/b3f4841f26f85ed8.bin", // primer-react-brand-css
		"q-browser/corpus/tailwind/res/d0e4dbab470f22e5.bin",
	}
	dir, _ := filepath.Abs(".")
	for d := dir; ; d = filepath.Dir(d) {
		for _, c := range candidates {
			if data, err := os.ReadFile(filepath.Join(d, c)); err == nil {
				return filepath.Base(filepath.Dir(filepath.Dir(c))), string(data)
			}
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return "synthetic", syntheticCSS(800 << 10)
}

func syntheticCSS(size int) string {
	var sb strings.Builder
	for i := 0; sb.Len() < size; i++ {
		fmt.Fprintf(&sb, ".btn-%d:not(.disabled):hover > .icon[data-x=\"%d\"], #id-%d::after{"+
			"color:rgb(%d 10%% 20%% / .5);margin:0 calc(var(--space-%d, 4px) * 1.5) -2px;"+
			"background:url(/img/%d.png) no-repeat,linear-gradient(90deg,#fff 0%%,#000 100%%);"+
			"font:600 14px/1.5 \"Segoe UI\",sans-serif;transition:opacity .2s ease-in-out}\n"+
			"@media (min-width:%dpx){.col-%d{flex:0 0 %d.333333%%;max-width:%d.333333%%}}\n",
			i, i, i, i%255, i%8, i, 544+i%1000, i%12, i%100, i%100)
	}
	return sb.String()
}

func BenchmarkTokenize(b *testing.B) {
	name, src := benchCSS(b)
	b.Logf("input %s: %d bytes", name, len(src))
	dst := make([]Token, 0, len(src)/3)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = AppendTokens(dst[:0], src)
	}
	b.ReportMetric(float64(len(dst)), "tokens")
}

func BenchmarkParseStylesheet(b *testing.B) {
	name, src := benchCSS(b)
	b.Logf("input %s: %d bytes", name, len(src))
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseStylesheet(src, nil)
	}
}
