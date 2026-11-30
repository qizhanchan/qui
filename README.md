# qui

**English** · [中文](README.zh.md)

`qui` is a retained-mode (not immediate-mode) Go GUI framework with its own pure-Go CPU rasterizer — frames presented through WebGPU (Dawn; Metal / Vulkan / D3D12 underneath) where it loads, or the platform compositor — over native windowing backends: AppKit on macOS, Xlib on Linux, a `<canvas>` in the browser (wasm), and a headless backend for offscreen rendering. It is a single Go module, `github.com/qizhanchan/qui`; the root `package qui` is the engine.

**Strategic direction: application development happens in (lightweight HTML + CSS) + Go.** The stack for that is:

- `htmlcss` — a small HTML5 + CSS engine that turns markup and stylesheets into qui widget trees, with a retained, restyleable live-element mode (`El` + `StyleEngine`);
- `reactive` — a declarative runtime ("React-shaped API, Solid-shaped engine"): a reconciler plus hooks for structure, and signals for fine-grained updates that skip the render pass entirely;
- `reactive/html` — the DSL gluing the two: components return `h.Div(...)` / `h.Button(...)` trees styled by plain CSS classes.

`go run ./examples/reactive-html` is the canonical demo of this direction. The native `widgets` package increasingly serves as the rendering/control primitive layer underneath this surface (see the backing-primitives contract below) while remaining usable directly.

## Documentation

| Document | Contents |
|---|---|
| [docs/overview.md](docs/overview.md) | What qui is, the problem it targets, design principles, project status |
| [docs/architecture.md](docs/architecture.md) | Engine internals: frame loop, widget tree, event dispatch, layout, rendering, text, theme, i18n, platform seam, introspection |
| [docs/features.md](docs/features.md) | Feature catalog across the engine, widgets, htmlcss, reactive, i18n and the auxiliary packages |
| [reactive/README.md](reactive/README.md) | Deep dive into the reactive runtime |
| [htmlcss/COVERAGE.md](htmlcss/COVERAGE.md) | The authoritative HTML/CSS coverage matrix |
| [agent/llm.txt](agent/llm.txt) | The agent guide (served live at `/llm.txt`, followed by the method reference generated from the schema) |
| [docs/rfc/0001-agent-protocol.zh.md](docs/rfc/0001-agent-protocol.zh.md) | Design of the CDP-shaped inspection protocol (Chinese) |
| [docs/rfc/0003-webgpu.zh.md](docs/rfc/0003-webgpu.zh.md) | WebGPU / Dawn design: renderers, GPU API, Dawn loading (Chinese) |

Chinese versions of the top-level documents live alongside the English ones with a `.zh.md` suffix.

## Project status

- **Module:** `github.com/qizhanchan/qui` (Go 1.25).
- **Platforms:** macOS, Linux (X11) and the web (GOOS=js/wasm) are the priority targets, each with a native windowing backend; Windows still runs on GLFW. Native dialogs, emoji, spell checking and system-tray integration are macOS-only today.
- **Rendering:** rasterization is always the pure-Go CPU rasterizer behind the `Canvas` / `RasterBackend` seam; the GPU only presents frames (`WebGPURenderer`; `CPURenderer` is the no-GPU path) and runs GPU content (3D, custom WGSL shaders) through the `gpu` package. There is no OpenGL anywhere. WebGPU is Dawn, loaded at run time — without it qui builds and runs on the CPU path: GPU-content widgets stay blank, `media.FrameView` draws its frames into the 2D layer and `media.VideoView` shows only its background.
- **Windowing:** native backends by default (`cocoa` / `x11` / `web`), `headless` everywhere; GLFW is opt-in (`-tags qui_glfw`) and the default only on Windows. See the backend table below.
- **Not a complete browser and not a complete design system.** `htmlcss` is a deliberate subset, and qui ships one light theme of design tokens — a designed look belongs in a stylesheet.

## Quick start

```go
package main

import (
	"log"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

func main() {
	app, err := qui.NewApp()
	if err != nil {
		log.Fatal(err)
	}
	window, err := app.NewWindow("Hello", 480, 320)
	if err != nil {
		log.Fatal(err)
	}
	window.SetRenderer(qui.NewAutoRenderer())

	root := qui.NewContainer(
		qui.FlexLayout{Direction: qui.Vertical, Gap: 12},
		widgets.NewLabel("Hello, qui."),
		widgets.NewButton("Quit", func() { app.CloseWindow(window) }),
	)
	window.SetRoot(root)

	app.Run()
}
```

The HTML/CSS surface looks like this (from `examples/reactive-html`):

```go
rt := h.Mount(window, css, func() h.Node {
	n, set := reactive.UseState(0)
	return h.Div(
		h.H1("Counter"),
		h.Button(fmt.Sprintf("count: %d", n)).OnClick(func() { set(n + 1) }),
	)
})
```

## Package map

| Package | Role |
|---|---|
| root `qui` | Engine and public facade: window/frame loop, 3-phase event dispatch, layout engines (Flex/Grid/Flow/Absolute), widget tree, style + theme tokens, overlays, cross-widget text selection, native OS services (clipboard, cursors, dialogs, menus, tray, spell check, hotkeys), and the always-on AI-introspection surface (AX tree, selectors, snapshots, actions, waits, event recording, main-thread job queue). `gfx.go`, `typeset.go` and `render.go` re-export the internal layers' public names as aliases and wrappers, so `qui.Rect`, `qui.BuildTextLayout` and `qui.AutoRenderer` keep working |
| `internal/gfx` | Graphics vocabulary, the bottom layer: Point/Size/Rect/Insets, Color, Font (as a style value), Matrix + the canvas state stack, Paint, Path/Shape, shaders, color/image filters, and the `Canvas` / `Renderer` / `VectorSource` contracts; also `RecordingCanvas` |
| `internal/typeset` | Text engine: font registry + fallback chains, go-text shaping, bidi, line breaking, grapheme segmentation, paragraph / rich-text / inline (IFC) layout, caret + selection geometry, emoji, SFNT parsing and subsetting. Draws only through `gfx.Canvas`; the engine hands in its locale via `SetLocaleSource` |
| `internal/render` | Rasterizer and renderers: the pure-Go CPU raster backend and its image canvas, SaveLayer compositing, shadows, glyph-mask cache, shaped-text drawing, `CPURenderer` / `WebGPURenderer`, retained compositor draws and the GPU hooks |
| `internal/wgpu` | Go binding of the WebGPU C API (`webgpu.h` compiled in); Dawn is `dlopen`ed at run time, never linked |
| `internal/archtest` | Test-only: enforces the import layering below for every package and build configuration |
| `internal/platform/*` | Windowing backends (`cocoa`, `x11`, `web`, `headless`, `glfw`) behind `contract`, the seam they implement; `darwinkeys` holds the macOS keycode tables shared with root's AppKit bridges; `macos` holds every other AppKit/Carbon bridge (pasteboard, cursors, panels, Core Text emoji, IME and raw-keyboard hooks, event tap, menus, status items, printing, spell check, NSWindow chrome) behind plain Go functions and a callback `Host`, so root itself has no cgo |
| `widgets` | Native widgets: Box, Label, InlineBox, RichText, Anchor, Button, Input, TextArea, CheckBox, RadioButton/Group, Switch, Slider, Progress, Select, ScrollView, ListView, TableView, TabView, Popup, Dialog, MenuBar/ContextMenu, Image, Rule, FieldSet. Also `undo.go` (text-widget undo history) |
| `htmlcss` | HTML + CSS engine (details below) |
| `reactive`, `reactive/html` | Declarative runtime + web-like DSL (details below) |
| `icons` | Optional icon set: ~145 curated 24px outlined glyphs (Material Symbols, Apache 2.0) parsed into `*svg.Document`, usable anywhere a `qui.VectorSource` is accepted. Asset-only — nothing in root or `widgets` depends on it |
| `agent` + `cmd/qui-agent` | The inspection protocol's transport: CDP-shaped JSON-RPC over WebSocket and `POST /rpc` (UDS by default, TCP + bearer opt-in), discovery, sessions, events, Chrome DevTools compatibility; `agent/client` is a stdlib-only client, and `cmd/qui-agent` a CLI + MCP server on it. Keep `agent` thin — domains live in root's protocol registry (`protocol*.go`), subpackages register their own |
| `gpu` | Public WebGPU API: re-exports the `internal/wgpu` binding (`Device`, `Texture`, `Buffer`, WGSL `ShaderModule`, `RenderPipeline`, `BindGroup`, `CommandEncoder`, `RenderPass`, …); `gpu.Shared()` is the one process-wide device |
| `cmd/qui-dawn` | Installs Dawn once: downloads the pinned github.com/google/dawn release, checks its SHA-256 and builds `libwebgpu_dawn.dylib` (~8 MB) into the user cache dir; `-o DIR` also copies it (e.g. into an .app's `Contents/Frameworks`) |
| `scene3d` | 3D math + scene graph + `Viewport` widget (WebGPU into its own 4× MSAA color + depth textures, composited via `QueueRetainedGPUDraw`; WGSL materials); `Vec3Field` integrates with widgets, so `scene3d` may import `widgets` |
| `anim` | `Tween[T]` / `Spring` / `Timeline` + easing catalog; all satisfy `qui.Animator` |
| `graphs` | Stable scale/data primitives plus two native solutions: `graphs/chart` (ECharts-shaped declarative charting) and `graphs/diagram` (draw.io-class rendering/editing with pages, layers, groups, routing, undo/redo, AX, JSON/draw.io XML and PNG/SVG/PDF export) |
| `svg` | SVG renderer checked against Chrome on the resvg test suite (`tools/svgsuite`, RFC 0011): CSS cascade, shapes, markers, gradients/patterns, clip paths, masks, filters, text (incl. textPath, bidi), nested/external images; parse / rasterize (with tint); `Document` satisfies `qui.VectorSource`. Draws through `internal/vraster` (sparse-strip rasterizer whose layer/mask operations match a GPU scene). `svg.Canvas` is a `qui.Canvas` that records drawing as an SVG document (vector export) |
| `pdf` | Vector PDF output: `pdf.NewDoc()` pages are `qui.Canvas`es emitting real vector operators and selectable text with subset-embedded fonts; `pdf.Print` sends a PDF to the native print dialog (macOS) |
| `media` | `AudioPlayer` (service) + `VideoView` / `FrameView` (widgets) without ffmpeg; two backends behind an internal interface — native AVFoundation (`native`, macOS) and a pure-Go codec stack (`golang`), selected by `QUI_MEDIA_BACKEND` |
| `webview` | CEF-based embedded browser widget, gated behind the `webview_cef` build tag + fetched SDK; the default build compiles without CEF. The JS↔Go bridge is JSON-only. See `webview/scripts/` for the .app packaging workflow |
| `physics`, `physics/p2`, `physics/p3` | Game physics: dimension-independent vocabulary in root; 2D and 3D engines are API mirrors (swept AABB, spatial hash, contact flags, one-way platforms, sensors). Zero dependencies — not even root `qui` |
| `i18n` + `cmd/qui-i18n` | Message catalogs (JSON, CLDR plurals) + locale-sensitive formatting (number / currency / date / relative time / list / collation), plugged into root through the `qui.Translator` seam. The CLI extracts keys from source, lints catalogs, and generates a pseudo-locale for layout testing |
| `fonts/jetbrainsmono` | Embedded typeface; `jetbrainsmono.Use()` swaps the global default font family (all weights) |

**Strict import direction:** the module is layered, and `internal/archtest` fails the build's tests on any edge not listed here. Bottom up: `internal/gfx` imports nothing from the module; `internal/typeset` imports `gfx` (plus `internal/platform/contract` and `macos`); `internal/render` imports `gfx` + `typeset` + `internal/wgpu`; `internal/wgpu` imports nothing from the module; `internal/platform/*` import only each other. Root `qui` sits on top of those and must NEVER import a public subpackage. Subpackages import root `qui`; root↔subpackage coupling goes through interfaces defined in root (`qui.Animator`, `qui.IMEClient`, `qui.VectorSource`, `qui.Translator`, focusable/tickable contracts). Root reaches the windowing backends only through blank imports in `platform_backends*.go` plus `internal/platform/contract`, `darwinkeys` and `macos`. Outside root only the exporters reach into the internal layers: `pdf` → `gfx` + `typeset` (+ `macos` for printing), `svg` → root + `gfx` + `typeset` + `internal/vraster` (which imports nothing from the module), and `gpu` → `internal/wgpu`; everyone else goes through root's re-exports. Allowed cross-subpackage edges: `scene3d`→`widgets`+`gpu`, `htmlcss`→`widgets`+`svg`, `reactive/html`→`reactive`+`htmlcss`+`widgets`, `icons`→`svg`, `graphs/chart`→`graphs`, `graphs/diagram`→`pdf`+`svg`. `widgets` imports NOTHING but root — the menu's check/chevron marks are drawn geometrically rather than pulled from `icons`. (`i18n` imports ONLY root + `golang.org/x/text`; every other package reaches translations through `qui.Translate`, never by importing `i18n`.) **`reactive` itself imports ONLY root — it is backend-agnostic; keep it that way.** Everything else stays isolated. If root seems to need a subpackage symbol, move the symbol or define an interface in root; if an internal layer seems to need the engine, inject it (see `typeset.SetLocaleSource`, `render`'s capability interfaces).

**Root file groups.** Root files are named by subsystem so a directory listing reads as a table of contents: `app_*`, `window_*` (frame loop, dispatch, jobs, idle pacing, zoom, snapshots, OS window chrome), `event_*`, `keyboard_*` (accelerators, IME, capture, raw mode), `focus.go`, `widget_*`, `style*` / `theme.go`, `layout_*` (one file per engine), `overlay_*`, `selection*`, `native_*` (OS services; each `X.go` has `X_darwin.go` / `X_other.go`), `platform_*` (the backend seam), `inspect_*` + `protocol_*` (introspection and the CDP domains), and the facades `gfx.go` / `typeset.go` / `render.go`.

## Commands

macOS needs only Xcode's command-line tools. Linux needs only `libx11-dev`; `CGO_ENABLED=0` builds need nothing and get the headless backend. GLFW (`-tags qui_glfw`, and Windows) needs its usual native headers. GPU content (scene3d, custom shaders, the WebGPU renderer) needs Dawn at run time — install it once with `go run github.com/qizhanchan/qui/cmd/qui-dawn`; building never needs it.

```bash
go build ./...                              # compile everything
go test ./...                               # all tests
go test ./graphs/...                        # chart + diagram solutions
go test ./htmlcss ./reactive/...            # single packages
go test -run TestName ./widgets             # single test
go vet ./...

# The app-dev surface
go run ./examples/reactive-html             # reactive + htmlcss + h DSL (canonical)
go run ./examples/html-css                  # one-shot htmlcss.Render showcase
go run ./examples/chrome-tabs               # browser-style tab strip IN the title bar
go run ./examples/i18n                      # 7 languages switched at runtime, CLDR plurals, RTL

go run ./examples/overlay-panel                     # non-activating transparent panel (cocoa)

# Offscreen rendering check — no display, no GPU, works in CI/containers
QUI_PLATFORM=headless QUI_SNAPSHOT=/tmp/ui.png go run ./examples/reactive-html

# The same app in the browser (see examples/web/README.md)
GOOS=js GOARCH=wasm go build -o examples/web/app.wasm ./examples/reactive-html

# Other examples: 3dviewer animation customgpu debug-layout dialog filedialog
# flowchart graphs layouts listview media-audio media-video multiwindow
# multiwindow-sessions popup svg systray text textarea textfield theme
# webview (webview needs the CEF build — see webview/scripts)

# Drive a running app from outside (AI-native operability)
QUI_AGENT=1 go run ./examples/reactive-html &
go run ./cmd/qui-agent snapshot             # the UI as text, one [ref=@N] per node
go run ./cmd/qui-agent click @14            # or any selector: 'button.save', '[role=button][name="New"]'
go run ./cmd/qui-agent shot /tmp/ui.png -annotate
go run ./cmd/qui-agent mcp                  # the same surface as MCP tools on stdio
# or raw JSON-RPC: curl --unix-socket $TMPDIR/qui-agent-<pid>.sock http://localhost/rpc -d '{"method":"Agent.snapshot"}'
```

Useful env vars: `QUI_PLATFORM=cocoa|x11|web|headless|glfw` (windowing backend — see below), `QUI_SNAPSHOT=out.png` (render, wait for the UI to settle, write the frame, exit; `QUI_SNAPSHOT_SETTLE` / `QUI_SNAPSHOT_TIMEOUT` tune it), `QUI_HEADLESS_SCALE=2` (headless display scale), `QUI_X11_SCALE` (override Xft.dpi-derived scale), `QUI_RENDERER=webgpu|cpu` (override the automatic renderer choice; any other value, e.g. the removed `metal`, is logged once and ignored), `QUI_DEBUG_RENDERER=1` (log each window's presentation path, the Dawn adapter and any fallback to the CPU path), `QUI_WEBGPU=0` (never load Dawn), `QUI_DAWN_LIB=/path` (the Dawn library to load), `QUI_WEBGPU_SHARED=0` (WebGPU uploads frames instead of sharing IOSurfaces), `QUI_GPU_LAYERS=0` (draw animated layers — a CSS marquee — on the CPU instead of compositing their bitmaps on the GPU over the 2D layer), `QUI_DEBUG_GPU_LAYERS=1` (log per second how evenly GPU layers moved: draw intervals and per-frame step sizes), `QUI_FRAME_CLOCK=0` (animators see real time instead of a clock that advances in whole refresh periods), `QUI_VSYNC_CLOCK=0` (time frames on the clock learned from frame gaps instead of the display link's refresh grid, and do not limit the window to one presented frame per refresh — to bisect), `QUI_SCROLL_HOLES=0` (a page window keeps its scrolled content in the frame instead of leaving a hole for the host to composite it under — RFC 0007 C3; for A/B), `QUI_SCROLL_SKEWPORT=0` (a scroller pre-rasterizes a fixed margin around its viewport instead of also reaching one second ahead in the direction it is moving — for A/B), `QUI_SCROLL_LATE_TILES=0` (a page scrolled by its host waits for the tiles the scroll exposed before it commits, instead of committing the new offset at once and the tiles as they finish — for A/B), `QUI_TILE_BUDGET_MB=N` (a shown window's budget for rasterized tiles — content tiles, animated layers' bitmaps — default 96; a hidden page's is 0 after a 5 s grace; `QUI_DEBUG_MEM=1` prints a `tile-budget:` part — RFC 0007 C4), `QUI_STYLE_SHARE=0` (htmlcss computes every element's style on its own instead of sharing one `ComputedStyle` between elements with the same declarations under equivalent parents — to bisect a rendering difference), `QUI_SIBLING_SHARE=0` (htmlcss matches every element against the sheet instead of giving a sibling with the same tag and attributes, under the same parent, the style already computed for an earlier one when no selector can tell them apart — to bisect), `QUI_RELEASE_DETACHED=0` (a script DOM keeps the computed style, inline runs and text labels of a subtree a script removed, instead of returning it to the unstyled state once the removing task is over — to bisect; `QUI_DEBUG_STYLE=1` logs each release of 100 elements or more), `QUI_REST_RELEASE=0` (a page window keeps its renderer's full-window frame while it sits idle, instead of letting it go after 3 s without a paint and repainting the window's own layer on the next one — to bisect), `QUI_HELD_TILES=0` (a page whose host copies its scroll tiles out — another process — keeps its own copies of them instead of dropping the pixels the host confirmed and listing those tiles by version alone — to bisect; `QUI_DEBUG_MEM=1` prints a `content-tiles-held` count), `QUI_DEBUG_CENSUS=1` (htmlcss prints, at most every 20 s, the live widgets by type — count and bytes — and for the five largest types each field with the share of instances that set it: what a heap profile's large allocation site is made of, and which fields belong in a side struct), `QUI_DEFER_FILLS=0` (paint opaque fills immediately instead of skipping the ones a later fill covers — to bisect a rendering difference), `QUI_GLYPH_CACHE=0` (disable the glyph coverage-mask cache; `exact` keys sub-pixel x exactly), `QUI_AGENT=1` / `QUI_AGENT_TCP=:port` / `QUI_AGENT_TOKEN` / `QUI_AGENT_SOCK` / `QUI_AGENT_DEVTOOLS=1` (agent server), `QUI_DEBUG_LAYOUT=1` (flex overflow logging), `QUI_DEBUG_PAINT=1` (log full-repaint promotions + first moved widget), `QUI_DEBUG_DRAW=1` (fail-fast when Draw mutates the widget tree or invalidates layout), `QUI_DEBUG_LAYOUT_CACHE=1` (re-measure every measure-cache hit and log widgets whose size changed without `InvalidateLayout` on themselves), `QUI_DEBUG_THREAD=1` (fail-fast UI-thread ownership checks), `QUI_DEBUG_IDLE=1` (log once a second what kept the main loop awake: loops, steps, painted frames and pixels, jobs, and which condition asked for the next frame), `QUI_DEBUG_FPS=1` (log once a second what the user saw: frames each OS window presented and the gaps between them, and for PageViews the wheels scrolled on the host, commits adopted, how far the host ran ahead of the page, how many pictures lacked a content tile and `blank`, the share of the viewports' tiles that were missing — the number to quote for "does scrolling hold 60 fps", since a GPU-composited scroll repaints nothing), `QUI_DEBUG_WIDGETS=1` (log children whose Parent() mismatches — a missing `SetSelf`), `QUI_DEBUG_GESTURE=1` (log which gesture selectors the macOS bridge installed, incl. whether GLFW's scrollWheel: was preserved), `QUI_I18N_STRICT=1` (render unresolved message keys as ⟦key⟧ and log each once), `QUI_GOLDEN=1` (write golden snapshots), `QUI_HTMLCSS_SNAPSHOT=1` (htmlcss snapshot PNGs).

**Windowing backends (`QUI_PLATFORM`).** The OS windowing layer sits behind the platform seam. Each backend is a leaf package under `internal/platform/` implementing `internal/platform/contract` (which documents the seam); `platform_adapter.go` wraps it for the engine. Several can be compiled in; the highest-priority one is the default and `QUI_PLATFORM` picks another at *runtime*:

| Value | Package | Default on | Backend |
|---|---|---|---|
| `cocoa` | `internal/platform/cocoa` | macOS | Native AppKit — our own NSApplication event pump, NSWindow/NSView, gestures as real responder methods. `NewAutoRenderer()` resolves to a `WebGPURenderer` on the window's CAMetalLayer (`contract.MetalSurface`; Dawn's Metal backend; zero-copy IOSurface frames, GPU `ScrollPixels`, damage rects, retained compositor draws for FrameView / VideoView) when Dawn loads; otherwise `CPURenderer`, which presents as CALayer contents paced by a CVDisplayLink. No NSOpenGLContext. See docs/rfc/0003-webgpu.zh.md (docs/rfc/0002-metal-renderer.zh.md is historical — the Metal renderer was removed) |
| `x11` | `internal/platform/x11` | Linux (cgo) | Xlib — `NewAutoRenderer()` resolves to a `WebGPURenderer` on the X11 window (`contract.NativeSurface`, Vulkan; damaged rects uploaded with `writeTexture`) when Dawn loads, otherwise `CPURenderer` (XPutImage of the damaged rect); XIM text input, CLIPBOARD selection, Xft.dpi scale |
| `web` | `internal/platform/web` | GOOS=js | `<canvas>` + putImageData of the damaged rect, paced by requestAnimationFrame; keys from keydown, text + IME preedit from a hidden textarea anchored at the caret; glyphs the embedded fonts lack (CJK…) and color emoji drawn with the browser's own fonts; file drop via `Window.OpenDroppedFile`; Cmd shortcuts on Mac browsers |
| `headless` | `internal/platform/headless` | CGO_ENABLED=0 | In-memory windows; frames read back via `Window.Snapshot` / agent `shot` / `QUI_SNAPSHOT` |
| `glfw` | `internal/platform/glfw` | Windows | GLFW 3.3 as a windowing layer only — no GL context (`GLFW_NO_API`); `WebGPURenderer` draws on the native window (CAMetalLayer / HWND / X11 window); without Dawn, `CPURenderer`. Elsewhere only with `-tags qui_glfw` |

Apps call `window.SetRenderer(qui.NewAutoRenderer())` or set nothing: `AutoRenderer` resolves to `WebGPURenderer` on any surface that offers a GPU target (`cocoa`, `x11`, `glfw`) when Dawn loads, and to `CPURenderer` otherwise (and always on `web` / `headless`), which presents CPU frames directly (`platformSurface.presentCPU`) — so desktop app code runs unchanged everywhere. `GLRenderer` / `NewGLRenderer` remain only as deprecated aliases of `AutoRenderer` / `NewAutoRenderer`; there is no OpenGL in any build. When Dawn is missing (a one-time log line says so), windows present CPU frames, GPU-content widgets (scene3d, custom shaders, GPU hooks) stay blank, `media.FrameView` draws its frames into the 2D layer and `media.VideoView` shows only its background. If the WebGPU device is lost or the surface can't be bound, the window drops to the CPU path permanently. Prebuilt Dawn exists for darwin/arm64, darwin/amd64 and linux/amd64 (none for linux/arm64); `cmd/qui-dawn` links the macOS dylib with `-mmacosx-version-min` = `$MACOSX_DEPLOYMENT_TARGET` or 11.0, but the prebuilt Dawn objects target macOS 26, so older macOS is not guaranteed. An unrecognized name is an error listing what's available — a typo shouldn't look like "nothing changed".

**Process lifecycle for shell-driven testing:** `go run` does NOT forward signals to the spawned binary — always `go build -o /tmp/app ./... && /tmp/app &` when you need to `kill` the real host process. `App.Run` traps SIGINT/SIGTERM through the normal close path (agent socket unlinked, `OnClose` callbacks run).

## Engine architecture

Single-threaded loop pinned to the OS main thread. Each `Window.Step()` drains the job queue, ticks animators, re-lays-out if something is layout-dirty, and — **only if the dirty region is non-empty** — clears and redraws that region. Widget trees, focus, overlays, layout metadata and rendering state belong to that UI goroutine; cross-goroutine code goes through `Window.PostJob` / `TryPostJob` / `PostPriorityJob`, and read-side agent code uses the `*Synced` APIs.

Rendering is Skia-shaped and two-layered: a `Canvas` frontend (state stack, `Path`, `Paint`, shaders, filters, `SaveLayer`) over a `RasterBackend` that produces pixels (`internal/render/backend_cpu.go`, the only one; the GPU presents frames, it does not rasterize). Text uses `go-text/typesetting` glyph-run shaping with OpenType GSUB/GPOS, Unicode bidi, UAX #14 line breaking and UAX #29 grapheme boundaries; measurement, drawing, PDF output, wrapping, hit testing, selection and editor carets all share the same shaped clusters.

Layout engines are `FlexLayout`, `GridLayout`, `FlowLayout` and `AbsoluteLayout`. Two CSS-matching rules bite if unknown: `Grow > 0` with unset `Basis` implies `Basis = 0`, and `Shrink` defaults to 1 (opt out with `NoShrink: true`).

See [docs/architecture.md](docs/architecture.md) for the full treatment: frame loop, event dispatch and coordinate spaces, viewport zoom, the theme, i18n, platform bridges, and the AI-native introspection surface.

## App-dev surface: htmlcss + reactive

`htmlcss` parses HTML + CSS into a widget tree through one assembly, the live `El`. It supports the full selector set (including interactive states), `var()` + `:root`, shorthands, the box model with per-side borders, shadow/gradient/opacity/transform, `position:relative`, overflow, `display:flex/grid`, list markers, text-decoration/transform/overflow, and white-space. Restyle is subtree-scoped. Inline text folds into Unicode-shaped runs inside `widgets.InlineBox`, so wrapped text still participates in cross-widget selection.

`reactive` runs two engines on one runtime: a **reconciler** for structure (`UseState`, keyed lists) and a **signal** engine for high-frequency values (`Signal.Set` calls a widget setter directly and skips the render pass). `reactive/html` is the fluent DSL — every tag is `h.Tag(...any) *Builder`, and components can also be written as HTML fragments compiled with `h.MustParse` and filled per render through a flat `Scope`. `h.Mount(window, css, app)` wires a per-window style engine.

See [docs/features.md](docs/features.md) for the feature catalog and [reactive/README.md](reactive/README.md) for the reactive runtime deep dive.

## AI-native introspection + operability

Every qui app has a built-in accessibility + operability surface: read the UI (AX tree, DOM, computed styles, reactive components) and dispatch real click / type / scroll events — from inside the process, or over a CDP-shaped protocol (Chrome DevTools Protocol: `Domain.method` JSON-RPC over WebSocket or `POST /rpc`) via `agent.BindEnv(window)`. Every node has a process-wide, never-reused `nodeId`, addressable as `@N` in any selector; the `Agent` domain adds a compact text snapshot and auto-waiting actions for LLMs. The server is UDS by default (TCP + bearer opt-in), covers every window of the process, and serves its guide at `/llm.txt` and its schema at `/json/protocol`.

```go
import "github.com/qizhanchan/qui/agent"

if srv, err := agent.BindEnv(window); err == nil && srv != nil {
	window.OnClose(func() { _ = srv.Stop() })
}
```

Run with `QUI_AGENT=1` and drive it with `cmd/qui-agent` (`snapshot`, `click`, `fill`, `press`, `wait`, `shot`, `pick`, `call`, …) or `qui-agent mcp`. With `QUI_AGENT_DEVTOOLS=1` (plus TCP + token) Chrome's DevTools can attach for the Elements / Styles panes and a screencast. `Cmd/Ctrl+Shift+A` toggles an in-window overlay that labels every widget with its ID / role / name in ANY qui app, with no code change.

## Conventions

- **Where new code goes:** engine changes → root (only when it affects the engine, not one widget), in the file group of their subsystem. Geometry, color, paint, path or Canvas-contract changes → `internal/gfx`; fonts, shaping and text layout → `internal/typeset`; pixels → `internal/render`; a new AppKit bridge → `internal/platform/macos` (root keeps the pure-Go side in a `native_*_darwin.go` file). A name an app needs from an internal layer gets an alias or wrapper in the matching root facade (`gfx.go`, `typeset.go`, `render.go`, or `render_gpu.go` for WebGPU names). New widget → `widgets/` (file named after the widget). CSS features → `htmlcss` (implement in the shared appliers so BOTH paths get it; add both an engine test and, when visual, a snapshot test).
- **User-facing strings:** never hard-code one in `widgets/`, `htmlcss` or the engine. Use `qui.TOr(key, literal)` so an app without catalogs is unaffected, and give any new text-bearing widget a `TextKey`-style field resolved in Measure/Draw (see `widgets/i18n.go`). Widgets whose caption comes from a key must implement `AccessibleNameKey()` — otherwise `[key=]` selectors silently stop covering them.
- **Locale-dependent caches:** anything memoizing measured or shaped text must include `LocaleGeneration()` in its key, exactly like `FontRegistryGeneration()`. Reactive runtime → `reactive`; DSL surface → `reactive/html`. AX overrides → each subpackage's `accessibility.go`. Protocol domains → root `protocol*.go`, or the owning subpackage's `protocol.go` (htmlcss, reactive); `agent/` is transport only. Platform code follows the `_darwin.go`/`_other.go` split — never spread darwin code across a tagged and a generic file. Windowing goes in a backend under `internal/platform/` — never in root; if the engine needs something new from the OS, add it to `internal/platform/contract` and implement it in every backend.
- `widgets/` files use `import . "github.com/qizhanchan/qui"` (dot import) — the one blessed place; qualify normally everywhere else. The dot import does NOT bypass unexported fields: use accessors (`Bounds()`, `Style()`, `Enabled()`).
- Container subclasses must call `SetSelf` after construction.
- Tests use root `testhelpers.go` fixtures: `NewTestWindow`, `NewMouseEvent`/`NewKeyEvent`/`NewCharEvent`/`NewScrollEvent`, `DrainJobsForTest`, plus `RecordingCanvas` (from `internal/gfx`) and `NewImageCanvas` (from `internal/render`), both re-exported by root. Test-mode windows run actions inline (no frame pump needed). A test of an internal layer lives in that package; one that needs a window stays in root.
- Widgets that animate implement `Tickable`; text input implements `IMEClient`; focusables implement `Focusable() bool` + `SetFocused(bool)`.
- Dependencies: `go-gl/glfw` (Windows / `-tags qui_glfw` only, windowing without a GL context), `go-text/typesetting`, `golang.org/x/{image,net,sys,text}`. Dawn is a run-time library (`cmd/qui-dawn`), not a Go dependency.

`CLAUDE.md` and `AGENTS.md` are symlinks to this file, so coding agents read the same front page.

## License

Released under the MIT License — see [LICENSE](LICENSE).

```text
MIT License

Copyright (c) 2026 qizhanchan

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
