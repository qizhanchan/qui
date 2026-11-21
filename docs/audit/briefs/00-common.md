# CSS engine audit — common instructions

You are auditing one module of `htmlcss`, the CSS engine of the Go GUI framework qui, against the CSS specifications, with Chromium's Blink as the reference implementation. The goal: a spec-complete, robust engine modeled on Blink, replacing years of point fixes. Your report decides what gets rebuilt, so it must be evidence-based and exhaustive within your module.

## Rules
- READ-ONLY. Do not edit, create or delete files anywhere. Your final message IS the report (it is saved to a file); output nothing else after it.
- Every claim needs evidence you actually opened: `path:line` in htmlcss/qui and in Blink, and the spec section (file + heading id/title). If you could not verify something, write 未核实 instead of guessing.
- Write in Chinese; code identifiers, property names and file paths in English.

## Sources (all local)
- Engine: /opt/go_work/src/github.com/qizhanchan/qui — read CLAUDE.md first (package map, layering, the "0 means unset" Style convention), then htmlcss/COVERAGE.md (the project's own coverage claims — verify, don't trust). htmlcss builds a live element tree (`El`, htmlcss/el.go) styled by `StyleEngine` (engine_live.go, engine.go); computed style is `ComputedStyle` from `interpret()` in compute.go; parsing in css.go/shorthand.go/values.go/vars.go; application to widgets in apply.go. Layout engines live in the qui root (layout_*.go), inline text in widgets/ (InlineBox) and internal/typeset.
- Browser using it: /opt/go_work/src/github.com/qizhanchan/q-browser (JS bindings in internal/js, documents in internal/doc and internal/browser).
- Specs, pinned: /opt/cpp_work/specs/csswg-drafts (commit 804b7b0, 2026-11-20; each module is <name>/Overview.bs in Bikeshed source) and /opt/cpp_work/specs/whatwg-html (commit 0e292f4; the spec is the single file `source` — use grep for sections such as "Rendering").
- Reference implementation: /opt/cpp_work/chromium/src (commit 24c111ff, 2026-11-18). Blink CSS: third_party/blink/renderer/core/css; layout: core/layout; style: core/style; DOM: core/dom.
- Tests: /opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css (WPT, same Chromium revision).

## License
Many Blink files under core/css (style_engine.cc, selector_checker.cc, style_resolver.cc, …) carry the GNU LGPL header (WebKit heritage); newer files say "Copyright 20xx The Chromium Authors" (BSD). qui is MIT. For every Blink file you cite, note LGPL or BSD. Recommendations must follow designs and algorithms, never translate LGPL code line by line.

## Report structure (Markdown)
1. 现状概述 — how the engine implements this module today, with path:line.
2. 差距表 — one row per spec feature in scope, exhaustive:
   特性 | 规范出处 (file § heading) | 现状 (完整/部分/缺失/有偏差) + path:line | Blink 实现 path:line (LGPL/BSD) | 对真实网站的影响 (高/中/低) | 改动量 (S/M/L)
3. 结构性问题 — architectural mismatches with Blink that make whole classes of bugs likely; for each, Blink's design (path:line) and why it avoids them.
4. WPT — relevant wpt/css directories, file counts (count them), testharness vs reftest, and which could run against htmlcss cheaply (the repo has a Chrome-recorded layout golden harness: see htmlcss dom_layout_test.go and htmlcss/testdata/layout).
5. 建议的重做顺序 — smallest safe steps first, each with an acceptance criterion (spec sections covered, WPT pass counts, golden diffs).
6. 未核实清单 — everything you could not verify.

Known recent bugs of the class we want to end (for calibration, not scope): a bare number in the `font` shorthand parsed as px font-size; `ch`/`ex` units unsupported; explicit `max-height: 0` treated as none because qui uses 0 for unset; `flex: 1 1 0px; width: 100%` letting the width replace the zero basis; getComputedStyle returning '' for unset longhands; DOMParser returning the live document; a `html:has(.x) .y` rule making every DOM mutation restyle the whole document; no `subgrid`.
