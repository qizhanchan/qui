// Command svgsuite measures qui's svg package against Chrome on the resvg
// SVG test suite: it rasterizes every test with qui, compares each picture
// with Chrome's (tools/svgsuite/chrome.mjs) using ImageMagick `compare`, and
// writes a per-test table and an HTML report. See tools/svgsuite/README.md.
//
//	go run ./tools/svgsuite [-run substr] [-ref chrome|resvg] [-check]
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"html"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/svg"
)

var (
	runFlag   = flag.String("run", "", "only tests whose path contains one of these comma-separated substrings")
	refFlag   = flag.String("ref", "chrome", "reference images: chrome (tools/svgsuite/chrome.mjs) or resvg (the suite's own PNGs, to calibrate)")
	fuzzFlag  = flag.String("fuzz", "10%", "per-pixel color tolerance of compare")
	maxFlag   = flag.Float64("max", 1.0, "pass line: percent of pixels that differ after a 1px blur of both images")
	checkFlag = flag.Bool("check", false, "exit 1 when a test listed in tools/svgsuite/baseline.txt no longer passes")
	saveFlag  = flag.Bool("save", false, "rewrite tools/svgsuite/baseline.txt with the tests passing now")
	subjFlag  = flag.String("subject", "qui", "what is measured: qui, or chrome (Chrome's pictures against -ref resvg, to calibrate -max)")
	profFlag  = flag.String("cpuprofile", "", "with -bench: write a CPU profile of the raster phase")
	memFlag   = flag.String("memprofile", "", "with -bench: write an allocation profile of the raster phase")
	benchFlag = flag.Bool("bench", false, "time parse and rasterize of the selected tests serially (no compare)")
	jobsFlag  = flag.Int("j", runtime.NumCPU(), "parallel tests")
)

type result struct {
	Rel      string // category/feature/name, no extension
	Status   string // pass, fail, error, timeout, noref
	Raw      float64
	Blur     float64
	Note     string
	Duration time.Duration
}

func main() {
	flag.Parse()
	root := repoRoot()
	suite := filepath.Join(root, "svg/testdata/resvg/crates/resvg/tests")
	suiteRoot = suite
	tests := filepath.Join(suite, "tests")
	out := filepath.Join(root, "svg/testdata/out")
	if _, err := os.Stat(tests); err != nil {
		fatalf("no suite at %s: run tools/svgsuite/fetch.sh", tests)
	}
	if _, err := exec.LookPath("magick"); err != nil {
		fatalf("ImageMagick not found (brew install imagemagick)")
	}

	loadFonts(filepath.Join(suite, "fonts"))

	var files []string
	_ = filepath.Walk(tests, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".svg") && selected(p) {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)

	if *benchFlag {
		bench(tests, files)
		return
	}

	results := make([]result, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(1, *jobsFlag))
	for i, f := range files {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, f string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = runOne(tests, out, f)
		}(i, f)
	}
	wg.Wait()

	writeTSV(filepath.Join(out, "results.tsv"), results)
	writeReport(filepath.Join(out, "report.html"), results)
	summarize(results)
	fmt.Printf("report: %s\n", filepath.Join(out, "report.html"))

	baseline := filepath.Join(root, "tools/svgsuite/baseline.txt")
	if *saveFlag {
		saveBaseline(baseline, results)
	}
	if *checkFlag && !checkBaseline(baseline, results) {
		os.Exit(1)
	}
}

// bench parses and rasterizes every file serially at its suite size, best
// of 3 rounds per phase, and prints the totals: parse (bytes → Document)
// and raster (Document → pixels, cache bypassed through Once).
func bench(tests string, files []string) {
	type item struct {
		data []byte
		dir  string
		w, h int
	}
	var items []item
	var bytesTotal int
	for _, f := range files {
		w, h, err := pngSize(strings.TrimSuffix(f, ".svg") + ".png")
		if err != nil {
			continue
		}
		data := must(os.ReadFile(f))
		if _, err := renderQui(f, w, h); err != nil {
			continue // skip what errors or panics
		}
		items = append(items, item{data, filepath.Dir(f), w, h})
		bytesTotal += len(data)
	}
	best := func(fn func()) time.Duration {
		b := time.Duration(1 << 62)
		for range 3 {
			t := time.Now()
			fn()
			b = min(b, time.Since(t))
		}
		return b
	}
	docs := make([]*svg.Document, len(items))
	parse := best(func() {
		for i, it := range items {
			docs[i], _ = svg.ParseWithOptions(it.data, svg.Options{BaseDir: it.dir, ResourceRoot: suiteRoot})
		}
	})
	var pixels int
	if *memFlag != "" {
		runtime.MemProfileRate = 4096
	}
	if *profFlag != "" {
		f := must(os.Create(*profFlag))
		_ = pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}
	raster := best(func() {
		pixels = 0
		for i, it := range items {
			if docs[i] == nil {
				continue
			}
			docs[i].Once().Rasterize(it.w, it.h, qui.Color{})
			pixels += it.w * it.h
		}
	})
	if *memFlag != "" {
		f := must(os.Create(*memFlag))
		_ = pprof.Lookup("allocs").WriteTo(f, 0)
		f.Close()
	}
	fmt.Printf("bench: %d files, %d KB\n  parse  %v (%.1f µs/file)\n  raster %v (%.2f ms/file, %.1f Mpx/s)\n",
		len(items), bytesTotal/1024, parse, float64(parse.Microseconds())/float64(max(1, len(items))),
		raster, float64(raster.Microseconds())/1000/float64(max(1, len(items))), float64(pixels)/raster.Seconds()/1e6)
}

// loadFonts registers the suite's fonts under the family names its tests
// use — the same faces chrome.mjs gives Chrome through @font-face.
func loadFonts(dir string) {
	faces := []struct {
		family string
		file   string
		weight qui.FontWeight
		italic bool
	}{
		{"Noto Sans", "NotoSans-Regular.ttf", 400, false},
		{"Noto Sans", "NotoSans-Italic.ttf", 400, true},
		{"Noto Sans", "NotoSans-Thin.ttf", 100, false},
		{"Noto Sans", "NotoSans-Light.ttf", 300, false},
		{"Noto Sans", "NotoSans-Bold.ttf", 700, false},
		{"Noto Sans", "NotoSans-Black.ttf", 900, false},
		{"Noto Serif", "NotoSerif-Regular.ttf", 400, false},
		{"Noto Mono", "NotoMono-Regular.ttf", 400, false},
		{"Noto Sans Devanagari", "NotoSansDevanagari-Regular.ttf", 400, false},
		{"Noto Sans Malayalam", "NotoSansMalayalam-Regular.ttf", 400, false},
		{"Noto Sans No OS2", "NotoSansNoOS2.subset.ttf", 400, false},
		{"Noto Color Emoji", "NotoColorEmojiCOLR.subset.ttf", 400, false},
		{"Twitter Color Emoji", "TwitterColorEmoji.subset.ttf", 400, false},
		{"Amiri", "Amiri-Regular.ttf", 400, false},
		{"Mplus 1p", "MPLUS1p-Regular.ttf", 400, false},
		{"Roboto Flex", "RobotoFlex.subset.ttf", 400, false},
		{"Sedgwick Ave Display", "SedgwickAveDisplay-Regular.ttf", 400, false},
		{"Source Sans Pro", "SourceSansPro-Regular.ttf", 400, false},
		{"Yellowtail", "Yellowtail-Regular.ttf", 400, false},
	}
	for _, f := range faces {
		if err := qui.LoadFontVariantFromFile(f.family, f.weight, f.italic, filepath.Join(dir, f.file)); err != nil {
			fmt.Fprintf(os.Stderr, "svgsuite: font %s: %v\n", f.file, err)
		}
	}
	// Like a browser: installed fonts by name, and Chrome's default font
	// settings on macOS for the generic families.
	qui.EnableSystemFonts(true)
	svg.SetGenericFontFamilies(map[string]string{"serif": "Times", "sans-serif": "Helvetica",
		"monospace": "Courier", "cursive": "Apple Chancery", "fantasy": "Papyrus"})
}

func selected(p string) bool {
	if *runFlag == "" {
		return true
	}
	for _, s := range strings.Split(*runFlag, ",") {
		if s != "" && strings.Contains(p, s) {
			return true
		}
	}
	return false
}

func runOne(tests, out, file string) result {
	rel := strings.TrimSuffix(must(filepath.Rel(tests, file)), ".svg")
	r := result{Rel: filepath.ToSlash(rel)}
	resvgPNG := strings.TrimSuffix(file, ".svg") + ".png"
	w, h, err := pngSize(resvgPNG)
	if err != nil {
		r.Status, r.Note = "noref", "no resvg png"
		return r
	}
	ref := filepath.Join(out, "chrome", rel+".png")
	if *refFlag == "resvg" {
		ref = resvgPNG
	}
	if _, err := os.Stat(ref); err != nil {
		r.Status, r.Note = "noref", "no reference: run node tools/svgsuite/chrome.mjs"
		return r
	}

	quiPNG := filepath.Join(out, "qui", rel+".png")
	if *subjFlag == "chrome" {
		raw, blur, err := compare(ref, filepath.Join(out, "chrome", rel+".png"), filepath.Join(out, "diff", rel), w, h)
		if err != nil {
			r.Status, r.Note = "error", err.Error()
			return r
		}
		r.Raw, r.Blur, r.Status = raw, blur, "fail"
		if blur <= *maxFlag {
			r.Status = "pass"
		}
		return r
	}
	start := time.Now()
	img, err := renderQui(file, w, h)
	r.Duration = time.Since(start)
	if err != nil {
		r.Status, r.Note = "error", err.Error()
		if err == errTimeout {
			r.Status = "timeout"
		}
		img = image.NewRGBA(image.Rect(0, 0, w, h)) // compare an empty picture
	}
	if err := writePNG(quiPNG, img); err != nil {
		r.Status, r.Note = "error", err.Error()
		return r
	}
	raw, blur, err := compare(ref, quiPNG, filepath.Join(out, "diff", rel), w, h)
	if err != nil {
		r.Status, r.Note = "error", "compare: "+err.Error()
		return r
	}
	r.Raw, r.Blur = raw, blur
	if r.Status == "" {
		r.Status = "fail"
		if blur <= *maxFlag {
			r.Status = "pass"
		}
	}
	return r
}

var errTimeout = fmt.Errorf("render timed out")

// suiteRoot bounds what the tests' hrefs may read.
var suiteRoot string

// renderQui parses and rasterizes file at w×h, recovering a panic and
// giving up after 20s (the goroutine is left behind).
func renderQui(file string, w, h int) (image.Image, error) {
	type res struct {
		img image.Image
		err error
	}
	ch := make(chan res, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				ch <- res{err: fmt.Errorf("panic: %v", p)}
			}
		}()
		data, err := os.ReadFile(file)
		if err != nil {
			ch <- res{err: err}
			return
		}
		// Images load from the suite's resources (../../../resources).
		doc, err := svg.ParseWithOptions(data, svg.Options{BaseDir: filepath.Dir(file), ResourceRoot: suiteRoot})
		if err != nil {
			ch <- res{err: fmt.Errorf("parse: %v", err)}
			return
		}
		img := doc.Rasterize(w, h, qui.Color{})
		if img == nil {
			ch <- res{err: fmt.Errorf("rasterize returned nil")}
			return
		}
		ch <- res{img: img}
	}()
	select {
	case r := <-ch:
		return r.img, r.err
	case <-time.After(20 * time.Second):
		return nil, errTimeout
	}
}

// compare flattens both pictures onto white, counts the pixels that differ
// by more than -fuzz as drawn (raw) and after a 1px blur of both (blur,
// which forgives anti-aliasing and keeps geometry), and writes
// <stem>.diff.png and <stem>.side.png (reference | qui | diff).
func compare(ref, got, stem string, w, h int) (raw, blur float64, err error) {
	if err := os.MkdirAll(filepath.Dir(stem), 0o755); err != nil {
		return 0, 0, err
	}
	size := fmt.Sprintf("%dx%d", w, h)
	rn, gn, rb, gb := stem+".ref.png", stem+".qui.png", stem+".refb.png", stem+".quib.png"
	for _, p := range [][3]string{{ref, rn, rb}, {got, gn, gb}} {
		cmd := exec.Command("magick", p[0], "-background", "white", "-alpha", "remove", "-alpha", "off",
			"-extent", size, "+repage", "-write", p[1], "-blur", "0x1", p[2])
		if out, err := cmd.CombinedOutput(); err != nil {
			return 0, 0, fmt.Errorf("%v: %s", err, out)
		}
	}
	px := float64(w * h)
	n, err := ae(rn, gn, stem+".diff.png")
	if err != nil {
		return 0, 0, err
	}
	raw = n * 100 / px
	n, err = ae(rb, gb, "null:")
	if err != nil {
		return 0, 0, err
	}
	blur = n * 100 / px
	_ = exec.Command("magick", rn, gn, stem+".diff.png", "+append", stem+".side.png").Run()
	for _, f := range []string{rb, gb} {
		os.Remove(f)
	}
	return raw, blur, nil
}

// ae runs compare -metric AE; it prints the count on stderr and exits 1
// when the pictures differ.
func ae(a, b, diff string) (float64, error) {
	cmd := exec.Command("magick", "compare", "-metric", "AE", "-fuzz", *fuzzFlag, a, b, diff)
	out, _ := cmd.CombinedOutput()
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return 0, fmt.Errorf("no metric from compare")
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, fmt.Errorf("compare: %s", strings.TrimSpace(string(out)))
	}
	return n, nil
}

func pngSize(file string) (int, int, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	var hdr [24]byte
	if _, err := f.Read(hdr[:]); err != nil {
		return 0, 0, err
	}
	return int(binary.BigEndian.Uint32(hdr[16:])), int(binary.BigEndian.Uint32(hdr[20:])), nil
}

func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func category(rel string) string {
	p := strings.Split(rel, "/")
	if len(p) >= 2 {
		return p[0] + "/" + p[1]
	}
	return p[0]
}

func writeTSV(path string, rs []result) {
	f, err := os.Create(path)
	if err != nil {
		fatalf("%v", err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	fmt.Fprintln(w, "test\tstatus\traw%\tblur%\tms\tnote")
	for _, r := range rs {
		fmt.Fprintf(w, "%s\t%s\t%.2f\t%.2f\t%d\t%s\n", r.Rel, r.Status, r.Raw, r.Blur, r.Duration.Milliseconds(), strings.ReplaceAll(r.Note, "\t", " "))
	}
	w.Flush()
}

type catStat struct {
	name                 string
	total, pass, errs, n int
}

func stats(rs []result) []catStat {
	m := map[string]*catStat{}
	for _, r := range rs {
		if r.Status == "noref" {
			continue
		}
		c := category(r.Rel)
		s := m[c]
		if s == nil {
			s = &catStat{name: c}
			m[c] = s
		}
		s.total++
		switch r.Status {
		case "pass":
			s.pass++
		case "error", "timeout":
			s.errs++
		}
	}
	var out []catStat
	for _, s := range m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func summarize(rs []result) {
	var total, pass, errs, noref int
	for _, r := range rs {
		switch r.Status {
		case "noref":
			noref++
			continue
		case "pass":
			pass++
		case "error", "timeout":
			errs++
		}
		total++
	}
	fmt.Printf("svgsuite (ref %s, fuzz %s, pass ≤ %.2f%% after blur)\n", *refFlag, *fuzzFlag, *maxFlag)
	for _, s := range stats(rs) {
		fmt.Printf("  %-36s %4d/%-4d", s.name, s.pass, s.total)
		if s.errs > 0 {
			fmt.Printf("  (%d errors)", s.errs)
		}
		fmt.Println()
	}
	fmt.Printf("total: %d/%d pass (%.1f%%), %d errors, %d without reference\n", pass, total, float64(pass)*100/float64(max(1, total)), errs, noref)
}

func writeReport(path string, rs []result) {
	f, err := os.Create(path)
	if err != nil {
		fatalf("%v", err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>svgsuite</title><style>
body{font:13px system-ui;margin:16px;background:#fafafa;color:#222}table{border-collapse:collapse}
td,th{padding:2px 8px;text-align:left}tr:nth-child(even){background:#f0f0f0}
.t{margin:12px 0;padding:8px;background:#fff;border:1px solid #ddd}.t img{width:450px;image-rendering:pixelated}
.pass{color:#2a7}.fail{color:#c33}.error,.timeout{color:#a50}code{font-size:12px}
</style><h1>svgsuite: qui vs `+html.EscapeString(*refFlag)+`</h1><p>Each row: reference | qui | diff (red = differs by more than `+html.EscapeString(*fuzzFlag)+`). Failures sorted by blur%.</p><table><tr><th>category</th><th>pass</th><th>total</th><th>errors</th></tr>`)
	for _, s := range stats(rs) {
		fmt.Fprintf(w, `<tr><td><a href="#%s">%s</a></td><td>%d</td><td>%d</td><td>%d</td></tr>`,
			html.EscapeString(s.name), html.EscapeString(s.name), s.pass, s.total, s.errs)
	}
	fmt.Fprint(w, `</table>`)
	byCat := map[string][]result{}
	var cats []string
	for _, r := range rs {
		if r.Status == "pass" || r.Status == "noref" {
			continue
		}
		c := category(r.Rel)
		if byCat[c] == nil {
			cats = append(cats, c)
		}
		byCat[c] = append(byCat[c], r)
	}
	sort.Strings(cats)
	for _, c := range cats {
		list := byCat[c]
		sort.Slice(list, func(i, j int) bool { return list[i].Blur > list[j].Blur })
		fmt.Fprintf(w, `<h2 id="%s">%s (%d failing)</h2>`, html.EscapeString(c), html.EscapeString(c), len(list))
		for _, r := range list {
			fmt.Fprintf(w, `<div class="t"><b class="%s">%s</b> <code>%s</code> raw %.2f%% blur %.2f%% %s<br><img loading="lazy" src="diff/%s.side.png"></div>`,
				html.EscapeString(r.Status), html.EscapeString(r.Status), html.EscapeString(r.Rel), r.Raw, r.Blur,
				html.EscapeString(r.Note), html.EscapeString(r.Rel))
		}
	}
}

func saveBaseline(path string, rs []result) {
	var lines []string
	for _, r := range rs {
		if r.Status == "pass" {
			lines = append(lines, r.Rel)
		}
	}
	body := "# Tests of the resvg suite qui draws like Chrome (go run ./tools/svgsuite -save).\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		fatalf("%v", err)
	}
	fmt.Printf("baseline: %d passing tests saved\n", len(lines))
}

func checkBaseline(path string, rs []result) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		fatalf("%v", err)
	}
	now := map[string]result{}
	for _, r := range rs {
		now[r.Rel] = r
	}
	ok := true
	for _, l := range strings.Split(string(data), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if r, ran := now[l]; ran && r.Status != "pass" {
			fmt.Printf("REGRESSION %s: %s blur %.2f%% %s\n", l, r.Status, r.Blur, r.Note)
			ok = false
		}
	}
	return ok
}

func repoRoot() string {
	dir := must(os.Getwd())
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "svg")); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			fatalf("run from inside the qui repository")
		}
		dir = parent
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		fatalf("%v", err)
	}
	return v
}

func fatalf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "svgsuite: "+format+"\n", a...)
	os.Exit(2)
}
