# WPT check-layout baseline

`layout-baseline.txt` records how htmlcss does on the WPT layout tests that
use `resources/check-layout-th.js` (RFC 0006 P0; audit `merged/03` §6 step 0
and `merged/04` §6 step 0). The adapter lives in
`htmlcss/wpt_layout_helper_test.go` and the tests in
`htmlcss/wpt_layout_test.go`.

## What the adapter does

For each test file it:

1. classifies the inline script. A file whose script only calls
   `checkLayout('<literal selector>')`, possibly wrapped in `onload`,
   `document.fonts.ready.then`, a named function or the testharness
   `setup`/`done` plumbing, is runnable. Anything else (DOM mutation,
   loops, module imports, extra external scripts such as
   `support/style-change.js`) is **needs-js** and is counted separately;
2. inlines every `<link rel=stylesheet>` in place (with `@import`s),
   resolving `/resources`, `/fonts`, `/css` paths against the WPT root and
   other paths against the file, and loads `@font-face` fonts that point at
   local TTF/OTF files (Ahem etc.);
3. renders the page with htmlcss as a whole document (`DocumentRoot`,
   `ScriptDOM`, quirks mode from the doctype) at 800×600;
4. finds the elements the selector matches and runs check-layout-th.js's
   `checkExpectedValues` on each one's parent and whole subtree:
   `data-expected-width/height` (offsetWidth/Height),
   `data-offset-x/y` (offsetLeft/Top against the CSSOM offsetParent),
   `data-expected-client-*`, `data-expected-scroll-*`,
   `data-expected-bounding-client-rect-*`, `data-total-x/y`,
   `data-expected-display`, `data-expected-padding-*` and
   `data-expected-margin-*` (string compare of the resolved px value, auto
   margins resolved to used values in block flow). Numeric checks pass when
   `|actual - expected| < 1`, the script's tolerance. Unknown `data-*`
   attributes fail, as in `checkDataKeys`. A selector htmlcss cannot parse
   falls back to every element carrying an expectation; a selector that
   matches nothing is a fail.

Known modelling limits: qui scrollbars overlay (no gutter), so
`clientWidth` of a scroller never subtracts a classic scrollbar; scrollable
overflow is approximated by the union of descendant border boxes.

## Files

`layout-baseline.txt` starts with per-directory counts (comment lines),
then one line per test: `path<TAB>pass|fail|needs-js<TAB>first failing check
or the needs-js reason`. Paths are relative to the WPT root.

## Running

The WPT root defaults to
`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt`;
override it with `QUI_WPT_ROOT`. Every test skips when the root is missing;
`QUI_WPT=0` skips them too.

```bash
# Adapter self-test (3 known-passing files + classifier + a forced failure)
# and the regression check: every file the baseline lists as pass must pass.
# Both run in the normal `go test ./htmlcss` when the WPT root exists.
go test ./htmlcss -run 'TestWPTLayout(Adapter|Regression)' -v

# Full run over all baseline directories (~1100 files, ~15 s); prints the
# counts, lists newly passing files and fails on regressions.
QUI_WPT=1 go test ./htmlcss -run TestWPTLayoutBaseline -v

# Rewrite the baseline after a fix (commit the diff with the fix).
QUI_WPT_UPDATE=1 go test ./htmlcss -run TestWPTLayoutBaseline

# One file, with every element's geometry dumped.
QUI_WPT_FILE=css/css-flexbox/justify-content-007.html go test ./htmlcss -run TestWPTLayoutFile -v
```

Directories covered: `css/css-flexbox`, `css/css-grid`, `css/css-align`,
`css/css-position`, `css/css-sizing`, `css/CSS2/normal-flow`,
`css/CSS2/margin-padding-clear` (no check-layout files), `css/css-tables`,
plus the rest of the merged/03 §5 set (`CSS2/floats`, `CSS2/positioning`,
`CSS2/linebox`, `css-box`, `css-overflow`, `css-inline`, `css-text`,
`css-logical`). The "merged/03 §5 set" row is the 255 files that audit
counts. Files follow the audit's counting rules: `.html/.htm/.xht/.xhtml`,
no `reference/`, `support/` or `resources/` directories, no `-ref` /
`-notref` files.
