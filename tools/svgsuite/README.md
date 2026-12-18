# svgsuite — qui's SVG renderer against Chrome

Measures `svg` (parse + rasterize) on the [resvg test suite](https://github.com/linebender/resvg/tree/main/crates/resvg/tests):
~1800 small single-feature SVGs grouped by spec area (structure, shapes,
painting, paint-servers, masking, filters, text). Chrome is the reference;
ImageMagick `compare` decides.

```bash
tools/svgsuite/fetch.sh                      # suite → svg/testdata/resvg (gitignored, pinned commit)
npm ci --prefix widgets/scripts/web          # once: puppeteer-core for the Chrome side
node tools/svgsuite/chrome.mjs               # Chrome references → svg/testdata/out/chrome (cached)
go run ./tools/svgsuite                      # qui pictures, compare, results.tsv + report.html
go run ./tools/svgsuite -run masking/mask/   # one area (comma-separated substrings)
go run ./tools/svgsuite -check               # exit 1 if a test in baseline.txt stopped passing
go run ./tools/svgsuite -save                # rewrite baseline.txt after an improvement
go run ./tools/svgsuite -bench               # serial parse/raster timing (-cpuprofile / -memprofile FILE)
```

`svg/testdata/out/report.html` lists the pass count per area and, for every
failing test, Chrome | qui | diff side by side, worst first.

## How a test is scored

- **Size.** Every picture is drawn at the size of resvg's own PNG for that
  test (300px wide; the SVGs are 200 user units, so scaling is exercised).
  Chrome opens the SVG as a top-level document; a root with an absolute
  `width` is drawn at that width with `deviceScaleFactor = 300 / width`, a
  root sized by its viewBox alone fills a 300px viewport. qui calls
  `Document.Rasterize(w, h)`.
- **Fonts.** Chrome gets the suite's fonts (`tests/fonts`) through
  `@font-face` in an adopted style sheet (the document tree is untouched, so
  structural selectors still see what the test wrote).
- **Metric.** Both pictures are flattened onto white. `raw` is the percent of
  pixels differing by more than `-fuzz` (10%) as drawn; `blur` is the same
  after a 1px blur of both, which forgives anti-aliasing and keeps geometry.
  A test passes when `blur ≤ -max` (1%).
- **Calibration.** `go run ./tools/svgsuite -subject chrome -ref resvg`
  scores Chrome against resvg — two mature renderers — which shows what the
  metric reports for "the same picture, different rasterizer".

## Spec references

The suite's areas map onto these specifications; read the relevant section
before changing behavior, and check Chromium's implementation
(`/opt/cpp_work/chromium/src/third_party/blink/renderer/core/{svg,layout/svg,paint/svg}`)
where the spec leaves room.

| Area | Specification |
|---|---|
| structure (svg, g, use, symbol, switch, style, image, transform) | [SVG 2](https://www.w3.org/TR/SVG2/) ch. 5 Document Structure, 6 Styling, 8 Coordinate Systems; [CSS Transforms 1](https://www.w3.org/TR/css-transforms-1/) (transform-origin) |
| shapes, paths | SVG 2 ch. 9 Paths, 10 Basic Shapes (incl. implementation notes for arcs) |
| painting (fill, stroke, markers, paint-order, mix-blend-mode, isolation) | SVG 2 ch. 13 Painting; [CSS Fill and Stroke 3](https://www.w3.org/TR/fill-stroke-3/); [Compositing and Blending 1](https://www.w3.org/TR/compositing-1/) |
| paint servers (gradients, patterns, stops) | SVG 2 ch. 14 Paint Servers |
| masking (clipPath, mask, clip) | [CSS Masking 1](https://www.w3.org/TR/css-masking-1/) |
| filters | [Filter Effects 1](https://www.w3.org/TR/filter-effects-1/) |
| text | SVG 2 ch. 11 Text; [CSS Fonts 4](https://www.w3.org/TR/css-fonts-4/), [CSS Text 3](https://www.w3.org/TR/css-text-3/), [CSS Inline 3](https://www.w3.org/TR/css-inline-3/) (baselines) |
| colors, units | [CSS Color 4](https://www.w3.org/TR/css-color-4/), [CSS Values 4](https://www.w3.org/TR/css-values-4/) |
