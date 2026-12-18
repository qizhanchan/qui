# htmlcss — Coverage

This is the authoritative capability list for the `htmlcss` engine. It answers what is supported, what is deliberately left to native widgets, and where the boundaries are.

> qui is not a full browser. The goal is a **lightweight HTML5 + CSS subset** covering the layout, styling and interaction that application development actually uses often; for everything else (media, canvas, advanced table layout, …) prefer native `widgets` or a dedicated package.

> **Audit status (RFC 0006 P0).** Rows were reconciled against the six merged audit reports. Where a row says "audit NN ID", that gap is detailed in `docs/audit/merged/NN-*.md` (01 cascade/values, 02 selectors/invalidation, 03 block/inline layout, 04 flex/grid, 05 fonts/text/paint, 06 CSSOM; IDs such as H1, M12, #7, G22). The plan to close them is `docs/rfc/0006-css-engine-rebuild.zh.md`. 🟡 on a row that used to say ✅ means the feature exists but the audit found gaps; the merged reports are the detailed gap source, this file is the summary.

**Legend:** ✅ complete · 🟡 partial (see note) · ❌ not implemented · 🚫 deliberately not supported (use native widgets / another package).

---

## 1. HTML tags

### Structure / text / semantics

| Tag | Status | Notes |
|---|---|---|
| `html` `head` `body` | ✅ | head and its contents are not rendered; body is the root |
| `div` `section` `article` `header` `footer` `nav` `main` `aside` | ✅ | generic block containers |
| `span` | ✅ | inline, folds into text runs |
| `p` `h1`–`h6` | ✅ | UA default margin / font-size as in Chrome (headings in em, `p` 1em) |
| `strong` `b` `em` `i` `small` `u` `s` `del` `ins` `strike` `mark` `abbr` `sub` `sup` | ✅ | inline, fold to styled spans |
| `code` `pre` | ✅ | monospace; `<pre>` / `white-space:pre` preserves whitespace and newlines |
| `a` | ✅ | href click calls `OpenURL`; also clickable inside a folded span (`InlineBox.LinkAt`) |
| `br` | ✅ | inline forced break |
| `blockquote` | ✅ | UA left border + indent |
| `hr` | ✅ | rendered as `widgets.Rule`; `border-*` applies to the line itself |
| `ul` `ol` `li` | ✅ | the marker hangs outside the content (`list-style-position: outside`), so content starts at the item's content edge. Only `display: list-item` gets a marker (an inline-block / flex `li` has none; a `div` with `display: list-item` does). `list-style-type` (inherited): disc/circle/square (nested `ul` defaults circle → square), decimal, decimal-leading-zero, lower/upper-alpha/latin, lower/upper-roman, lower-greek, none, a string; `<ol start reversed type>`, `<li value>`; the clipboard rebuilds list structure Gaps: no `list-style-position: inside` or `list-style-image`, and the outside marker is fixed to the left, so RTL and baseline are off (audit 03 #46); no `inline`/`flow-root` list-item (03 #76) |
| `img` | 🟡 | local raster (PNG / JPEG / GIF first frame / BMP / TIFF / WebP / ICO·CUR) + `.svg` (with tint) + `data:` URI + an in-memory `image.Image` (`h.Img().Image(img)` / `El.SetImage`) + `object-fit: cover/contain/scale-down`; **no** remote URL / `srcset` / animated GIF |
| `label` | 🟡 | folds to inline text; `for=` click linkage is implemented on the `label[for]` row below |
| `table` `thead` `tbody` `tfoot` `tr` `td` `th` `caption` `colgroup` `col` | ✅ | cells flattened onto one grid (columns align across rows) with column widths from the CSS 2.1 algorithms at layout time: automatic layout (max-content columns, cell `width` sizes its column, `colspan` excess spread over the spanned columns, a wider table's extra shared in proportion to content, a narrower one shrunk from min-content) and `table-layout: fixed` (`<col>` / first-row widths, the rest equal). `th` bold + centered, `tr:nth-child` striping, `border-spacing` between and around cells (UA default 2px, cell padding 1px, as in Chrome), auto-width shrink-to-fit. Also: `<caption>` as a full-width spanning row (`caption-side: top/bottom`), `<colgroup>`/`<col>` widths (`width` attr or inline style, with `span`, `%` of table width), `border-collapse: collapse` (single-line merging), `rowspan` row-height contribution. Limit: `<col>` does not take class selectors Gaps: cell `vertical-align` is never consumed, so content sticks to the top (audit 03 #8); `table-layout:fixed` ignores whether width is auto and cell `%` widths are ignored (03 #22); class CSS on `<col>` and `caption-side` from stylesheets are ignored (03 #23/#24); no four-class automatic column algorithm, simplified `border-collapse` conflict resolution, anonymous-table repair and `inline-table` (03 #34/#41-#45, #60/#61) |
| `dl` `dt` `dd` `figure` `figcaption` | ✅ | UA defaults: `dd`/`figure` indented, `dt` bold, `figcaption` muted |
| `script` `style` `meta` `link` `title` | 🚫 | not rendered; `<style>` contents are collected into the stylesheet |

### Form controls (rendered through backing widgets)

| Tag | Status | Notes |
|---|---|---|
| `input[type=text]` (default) | ✅ | `widgets.Input`; placeholder / value / onInput / onSubmit |
| `input[type=checkbox]` | ✅ | `widgets.CheckBox`; onToggle; optional value label |
| `input[type=checkbox switch]` | ✅ | Safari-style `switch` boolean attribute → `widgets.Switch`; checkbox semantics (`checked` / `:checked` / form serialization); `accent-color` tints the on-track |
| `input[type=radio]` | ✅ | real `RadioButton`, grouped by `name`; `value` is the visible label, `checked` the initial selection |
| `input[type=password]` | ✅ | masked display (• per character), real value retained, caret/selection measured on the mask |
| `input[type=range]` | ✅ | `widgets.Slider`; min/max/value/step; onChange reports a numeric string |
| `input[type=number/email/search/tel/url]` | 🟡 | rendered as ordinary text boxes. `type=search` has a UA clear button (an inline ✕ that clears and fires input, not submit). `type=number` has a stepper (increments by `step`, default 1, clamps to `[min,max]`, reports via onInput). Missing: type validation (`:valid`/`:invalid`) |
| `readonly` / `maxlength` attributes | ✅ | via the backing widget's `BeforeInput` veto hook — every mutation path goes through it. Readonly fields stay focusable / selectable / copyable. `maxlength` counts runes; deletion is never blocked; replacing a selection frees its length |
| `input[type=date/time/datetime-local/month/week]` | 🟡 | text box + format-hint placeholder (`date`→`YYYY-MM-DD`, `time`→`HH:MM`, …); **no** native date picker or validation |
| `input[type=color]` | 🟡 | rendered as a filled swatch button; click opens an in-app palette `Popup` (None row + grayscale row + 10-hue matrix + hand-written hex input with live preview). Popup position is adaptive (below, flips above if needed, clamps to the viewport). Interaction states change only the border ring, never the fill. **No** native color panel / free-form picker |
| `input[type=submit/reset/button]` | ✅ | rendered as buttons (Box + text, label from `value`, defaults Submit/Reset) reusing `<button>` UA chrome. Submit submits the enclosing `<form>`, reset restores each control's default, button fires only author `onClick`. Not successful controls in form serialization |
| `input[type=file]` | ✅ | rendered as a button; click opens the native file dialog (`qui.OpenFile`/`OpenFiles`; `multiple`; `accept` `.ext` tokens → `AllowedExtensions`). Label is the selected file's base name (`(+N)` for multiple), default `Choose File…`; serializes absolute paths. Non-darwin returns `ErrDialogNotSupported` |
| `textarea` | ✅ | `widgets.TextArea` (`BoxModel`: CSS padding sits inside the border, `border-radius` shapes the border, the scrollbar sits against the border's inner edge; `:hover` / `:focus` / `:disabled` restyle it; unpadded keeps the UA inset) |
| `select` `option` `optgroup` | ✅ | requires `Options.Window` (or attachment to a window); without one it degrades to a placeholder label until attached. `option value` is the submitted value (falling back to visible text), `selected` is initial and restored by form reset (none = the first enabled option, as in a browser; an explicit `-1` stays blank), `disabled` is skipped by click / arrows / type-ahead; `<optgroup>` inserts a non-clickable group header. Keyboard type-ahead (cycles on repeated letters, buffer clears after 1s). Limits: groups are a header + flattened approximation; no `multiple`/`size` |
| `button` | ✅ | Chrome's push button (#efefef face, 1px #767676 rounded border as its native theme paints it, 13.33px control font, centered) + hover/press feedback. Space presses on keyup, Enter on keydown. Tab-reachable and pressed by Enter / Space (also push-button `<input>`s); a mouse click does not move focus (a text field keeps it) unless the author styles `:focus`. No built-in focus ring — style `:focus` |
| `form` | ✅ | `El.SetOnFormSubmit(func(map[string]string))` collects the current values of named descendant controls. Triggered by Enter in a text field or a submit button; `<input type=reset>` restores defaults. Limits: no native action/method network submit, no `formdata`/validation |
| `fieldset` `legend` | ✅ | UA border/padding + bold legend |
| `label[for]` | ✅ | click activates the control (toggle checkbox, select radio, focus text field). As a control surface its text is not drag-selectable; a click only toggles |
| `datalist` | ✅ | native autocomplete for `<input list=ID>`: filters on case-insensitive substring (like Chrome), opens a non-modal `Popup` anchored to the field (the field keeps focus), arrow keys move, Enter confirms, Esc closes. Navigation keys are intercepted in the capture phase so the confirming Enter is not read as a form submit. The `<datalist>` itself is not rendered. Programmatic `El.SetSuggestions` / `h.Suggest`. Known difference: the suggestion list auto-sizes to the widest item rather than matching the field width |
| `output` | ❌ | not implemented |

### Embedded / custom-draw mount points

| Tag | Status | Notes |
|---|---|---|
| `canvas` | ✅ | a replaced element: `width`/`height` attributes give its intrinsic size (300×150 default; one CSS dimension keeps the ratio — they are not CSS dimension hints). Content comes from `El.SetCanvasDraw(func(cv qui.Canvas, bounds qui.Rect))` or `El.SetCanvas(qui.Widget)`; for a web `CanvasRenderingContext2D` use `htmlcss/canvas2d` (paths, all composite ops, shadows, gradients/patterns, clip, text, drawImage, image data — Chrome pixel goldens), which q-browser binds to JS. Unwired renders a dashed placeholder. Default `display:inline-block`, `Role()=image` |

### Deliberately not supported (use native widgets / other packages)

| Tag | Alternative |
|---|---|
| `audio` / `video` | supported by `media/htmlmedia` (blank-import it): HTMLMediaElement state machine, Chrome-like controls, poster, `<source>` fallback; MP4 / WebM / Ogg / MP3, MSE through `media.MSEBuffer` |
| `iframe` / embedded browser | a host-registered element (q-browser renders nested documents), or `webview` (CEF, build tag) |
| `svg` (inline tag) | `<img src=*.svg>` or `h.Icon` + `svg.Document` (`qui.VectorSource`) |
| `dialog` | reactive `h.Dialog` (shell) / `h.ModalPortalWith` / `widgets.Dialog`. Portal content cascades from its declaring element (inheritance + ancestor selectors) |
| `details/summary` `progress` `meter` | composed native `widgets` (ScrollView/Progress etc.) |

---

## 2. CSS properties

### Text / font (inheritable)

| Property | Status | Notes |
|---|---|---|
| `color` | ✅ | also pushed to form-control text color; overrides the UA default only when explicitly declared |
| `accent-color` | ✅ | inheritable; drives control active chrome (checkbox box, radio dot, switch track, slider active track/handle/state layer). The key property for a business dark theme expressed as CSS |
| `font-size` | ✅ | px/em/rem/pt/% |
| `font-weight` | 🟡 | bold/normal/lighter + numeric. `bolder`/`lighter` always give 700/300 instead of the inherited-weight table (audit 05 M02); numeric values are not range-checked (05 L02) |
| `font-style` | ✅ | italic |
| `font-family` | ✅ | first installed (registered) family of the list; a generic keyword ends the search; none installed → first name. Gap: only the first registered family is kept at compute time, so later author families do not take part in per-glyph fallback (audit 05 H09) |
| `font` (shorthand) | 🟡 | `expandFont`. `rem` in the shorthand is not resolved against the root size (audit 01 H1); the syntax is not validated as a whole and reset-only sub-properties reset an old subset (05 M27/M28) |
| `line-height` | ✅ | `normal` (the initial value: the face's own metrics, as in Chrome) / unitless multiple (inherits as a factor) / length or % (inherits as that length). Form controls reset it to `normal` |
| `vertical-align` (inline boxes) | ✅ | `baseline` (an inline-block's last text baseline; its bottom edge when it has no text or clips; a checkbox's border-box bottom), `middle`, `top` / `bottom` (pinned to the line box, growing it away from that edge). Gaps: an inline-block baseline is its first line, not the last (audit 03 #32); `text-top`/`text-bottom` and span keywords are approximated or ignored (03 #33); the `%` basis is wrong (03 #63) |
| `text-align` | ✅ | start/center/end/**justify**. Justify stretches only soft-wrapped lines; it flows through the root `JustifyExtra` + `Font.WordSpacing` channel on both plain (Label) and inline (InlineBox) paths, so drawing/selection/hit-testing agree. Rich-text spans do not participate. Gaps: `left`/`right` merge into start/end, so they flip under RTL (audit 03 #18, 05 M20); `text-align-last`/`text-justify` missing (03 #72) |
| `text-decoration` / `-line` | ✅ | underline / line-through / overline + `-color` + `-style` (solid/double/dotted/dashed/wavy) + `-thickness`. The root `DecorationPaint` runs through plain / rich / inline paths. Limit: wavy is approximated with a zig-zag path. Gaps: propagation only when inline-folded in web-compat mode (audit 05 M44); no `text-decoration-skip-ink` (05 M45) |
| `text-transform` | ✅ | upper/lower/capitalize. Gaps: `capitalize` restarts per text node, so `foo<b>bar</b>` becomes FooBar (audit 05 M08); no full-width / locale mapping (05 L11) |
| `overflow-wrap` / `word-wrap` / `word-break` | ✅ | `break-word`/`anywhere`/`break-all` enable intra-word breaks (URLs, unbroken digit/CJK strings); `normal`/`keep-all` overflow. Both text assemblies honor it (plain and inline), with break points on grapheme boundaries so the caret can cross them. Limit: `break-all` is approximated by `break-word`; `hyphens` not implemented. `word-break` and `overflow-wrap` fold into one boolean (audit 03 #20, 05 M19) |
| `text-overflow: ellipsis` | 🟡 | only with `white-space:nowrap`, single line. Gaps: multi-line ellipsis and `box-decoration-break` (audit 03 #74); the property does not check `overflow` (05 M21) |
| `white-space` | ✅ | normal / nowrap / `pre` / `pre-wrap` / `pre-line`. Limit: mixed inline children inside `<pre>` still collapse. Gaps: `pre-line` loses newlines in mixed inline content; `break-spaces` and `white-space-collapse` are missing (audit 03 #21, 05 L12) |
| `letter-spacing` `word-spacing` | ✅ | via `Font.LetterSpacing`/`WordSpacing`; `normal` zeroes; inheritable; tracking scales with canvas scale. Limit: synthetic italic shear degrades on the spacing path |
| `font-variant-ligatures` `font-feature-settings` | ✅ | → `Font.Features` (`-calt`, `ss01=2`); `none` turns off liga / clig / dlig / hlig / calt; inherited; font-feature-settings applies after font-variant-ligatures. App-wide default: `qui.SetDefaultFontFeatures`. Not reset by the `font` shorthand |
| `text-indent` | 🟡 | first-line indent (`ParagraphStyle.FirstIndent`). Limit: combined with `text-align:center/end` and unbounded width the indent is overridden. Gaps: the InlineBox (web content) path does not apply it and `%` uses the font size as basis (audit 03 #4, 01 L5), so `text-indent:-9999px` image replacement fails |
| `text-wrap` `hyphens` `text-underline-offset` | 🟡 | `text-wrap: balance` (up to 6 lines) works, `pretty`/`stable` do not (audit 05 L13); `hyphens` is partial and has no dictionary off Darwin (03 #70); `text-underline-offset` is read |
| `-webkit-line-clamp` / `line-clamp` | ❌ | not implemented (audit 03 #52, 05 H07) |
| `tab-size` `font-variant-caps` `font-variant-numeric` `font-variation-settings` `font-stretch` | ❌ | not wired to the CSS chain although the typeset layer has `TabInterval`, `SmallCaps` and `Variations` (audit 03 #71, 05 M03/M04/M05/M31/M39) |

### Box model / borders

| Property | Status | Notes |
|---|---|---|
| `width` `height` `min-*` `max-*` | 🟡 | px/em/rem/pt/`calc()`; normal-flow blocks respect explicit width/height (left-aligned, not full-width; min/max clamp), and so do flex / grid items and inline-blocks. `%` resolves against the containing block during layout, including min/max (e.g. `max-width:100%` prevents overflow), honoring `box-sizing` (content-box adds padding + border). `%` on absolute boxes resolves against the padding box (see `position: absolute`). Gaps: `calc(%)`, `min()` and negative `%` in min/max resolve against base 0 at cascade time (audit 03 #1); `min-content`/`max-content`/`fit-content`/`stretch` are not parsed (03 #9); `0` doubles as "unset", so an explicit `width:0` fills the line (03 #10/#14/#16) |
| `padding` `margin` (shorthand + per-side) | 🟡 | 1–4 value rules; CSS margin-box semantics (Flex/Flow); vertical margin collapsing in normal flow (siblings, empty blocks, parent with first / last child unless the parent is a BFC root or has padding / border there); `margin: 0 auto` horizontal centering; flex-item auto margins. Missing: flex auto margin under overflow (treated as 0, per spec). Gaps: in normal flow `%` padding and margin resolve to 0 (`padding-bottom:56.25%` fails; only abspos margins re-resolve at layout) (audit 03 #5, 01 H6); margin collapsing reads the previous layout and has no clearance state (03 #12); one invalid value counts as 0 instead of rejecting the declaration (01 M5) |
| `border` / `border-width/color/style` | ✅ | `border: none` explicitly clears a control's native border (`HasBorder` distinguishes "declared none" from "undeclared") |
| `border-<side>*` per-side | ✅ | |
| `border-style` | 🟡 | solid/dashed/dotted/none; double/groove/ridge/inset/outset degrade to solid. One style for all four sides (audit 05 L16) |
| `border-radius` | 🟡 | uniform + per-corner + 1–4 value shorthand + elliptical `a / b`; `overflow:hidden` clips children to the rounded shape. Limit: `box-shadow` still uses the uniform radius. Gaps: with per-side borders the corners are square while the background still clips round (audit 05 H04); dashed/dotted borders lose the radius (05 L17) |
| `box-sizing` | ✅ | default `content-box`; `border-box` supported. Border is drawn inside and does not add layout extent, so the content area can differ by the border thickness |
| `aspect-ratio` | 🟡 | implemented (`<ratio>`, `auto`, on blocks, flex/grid items and replaced boxes; Chrome goldens `web-calc-pct-aspect`, `web-absolute-math-aspect`). Gaps: `auto && <ratio>` and `16/9 auto` ordering, natural-ratio priority (audit 03 #25); min/max transfer and the automatic minimum (03 #56) |
| `outline` | ✅ | `outline`/`-width`/`-color` → a stroke outside the border (does not affect layout); no `outline-offset`/style. `outline: none` (or a 0 width) on an `<input>`/`<textarea>`/`<select>` or its `:focus` rule drops the native focus ring. The style is not kept (always solid) (audit 05 M16) |

### Background / visual effects

| Property | Status | Notes |
|---|---|---|
| `background` / `background-color` | ✅ | shorthand parsed as a color. Gaps: only the whole value or the first token is tried as a color, so `url(a.png) #f5f5f5 no-repeat` fails (audit 05 H03); multi-layer backgrounds work only when every layer is a gradient (05 H11) |
| `background-image: linear-gradient()` | ✅ | angle + `to <side>`; multi-stop |
| `background-image: url()` | 🟡 | bitmap stretched to fill via `qui.ImageShader` (including `data:` URIs); sized, positioned and tiled by the properties below. `background-size`, `background-position`, `background-repeat` (incl. `space`/`round`) and `background-origin` ARE implemented, through the mask parser (`background.go`), first layer only (audit 05 M40); `background-clip` accepts only `text` (05 M41); no `background-attachment: fixed/local` (05 M42) |
| `radial-gradient` | 🟡 | shape/size/position prefixes ignored, always farthest-corner; multi-stop. audit 05 H05 |
| `conic-gradient` | ✅ | `from <angle>` + stops (`qui.ConicGradient`); position ignored (centered). Gap: no `in <colorspace>` interpolation (audit 05 L20) |
| `repeating-*` gradient | 🟡 | `repeating-linear-gradient()` is implemented (`effects.go`); `repeating-radial-gradient()` / `repeating-conic-gradient()` are not (audit 05 L19) |
| `background-size` | ✅ | `cover`/`contain`/lengths/`%`/two-value forms, with `background-position`, `-repeat` and `-origin` (first layer only; see the `url()` row) |
| `box-shadow` | 🟡 | multiple layers (comma-separated); `inset` supported. `inset` shadows ARE drawn (`effects.go`). Gaps: an omitted color uses rgba(0,0,0,.35) instead of `currentColor` (audit 05 M01); inset shadows use the border box and a uniform radius (05 L17) |
| `opacity` | 🟡 | Gaps: percentages and `calc()` are not accepted (audit 01 M1, 05 L01); `opacity:0` does not create a stacking context (05 L01) |
| `transform` | ✅ | translate/rotate/scale/skew/matrix (2D, via `Canvas.Concat`) + `transform-origin` (keyword/%); **no** 3D. Gaps: 3D functions are projected to 2D (audit 05 M51); animation interpolates matrices element-wise instead of matching function lists (05 H06); `transform-origin` ignores lengths (05 M07) |
| `filter` | ✅ | function lists in order: `blur()`, `drop-shadow()`, `brightness()`, `contrast()`, `grayscale()`, `sepia()`, `invert()`, `saturate()`, `hue-rotate()`, `opacity()` (SaveLayer image filter; lengths scale with the device). No `url()` SVG filters |
| `backdrop-filter` (+ `-webkit-`) | 🟡 | same functions, applied to what is painted under the border box (rounded corners / clip-path respected) on the CPU raster canvas. Reads only the box's region (edges extended) and only within the nearest ancestor layer |
| `text-shadow` | ✅ | multiple layers with blur, on labels and folded inline runs (and their decorations); inherited. Gap: default and `currentColor` are fixed on the declaring element, not the descendant (audit 05 M09) |
| `clip-path` (+ `-webkit-`) | ✅ | `inset()` (with `round`), `circle()`, `ellipse()` (radii, `closest-side`/`farthest-side`, `at <position>`), `polygon()` (`evenodd`), `path()`, a reference box (`border-box`/`padding-box`/`content-box`/`margin-box`); clips painting AND hit testing. No `url()`. `url()` is rejected (audit 05 L22) |
| `mask-image` / `mask` (+ `-webkit-`) | ✅ | every layer, composited with `mask-composite: add` (the union of their coverage): `url()` (raster, or SVG kept as a vector — the `background: currentColor` + SVG mask icon idiom) or a gradient; `mask-size`, `mask-position`, `mask-repeat`, `mask-origin`, `mask-mode` (alpha; luminance approximated) per layer, lists repeating to the number of images. Images load through the resource loader like `background-image`. A gradient layer is filled only where it is not transparent; an SVG `data:` URL that replaces another (a mask a script animates per frame) is drawn without a kept raster. Other `mask-composite` values and `mask-clip` are swallowed; no `mask-border` (audit 05 L23) |
| `currentColor` | 🟡 | in any property other than `color`. It is substituted as rgba on the declaring element, so inherited properties do not follow a descendant `color` (audit 05 M49) |

### Layout / positioning

| Property | Status | Notes |
|---|---|---|
| `display: block/inline/inline-block/none/flex/grid` | ✅ | static `none` pruned at compile time; runtime toggling to/from `none` also works and the parent layout skips the box entirely (no flex/grid gap residue). Gaps: multi-keyword `display` (`inline flow-root`, `block flex`, `inline list-item`) and `inline-table` as a table are missing (audit 03 #34/#76); absolute/fixed blockify wrongly turns `inline-flex`/`inline-grid` into `block` (03 #2) |
| Flex: `flex-direction/justify-content/align-items/flex-wrap/gap/row-gap/column-gap/flex-grow` | 🟡 | `gap` takes one or two values (row column), and the longhands override it in cascade order; `align-items:stretch` (default) stretches only cross-axis-auto items; explicit `width` (column) / `height` (row), including percentages, keep their size and align to the start, like the browser. Gaps: `row-reverse`/`column-reverse`/`wrap-reverse` are not honored (audit 04 G22); `baseline` alignment is downgraded to stretch (04 G8/G9); the wrap path has no auto margins and clips over-wide items (04 G14/G15); a percentage `gap` resolves to 0 (04 G16); negative free space ignores unsafe/safe alignment (04 G13); no `-webkit-box` (04 G46) |
| Flex: `align-self/flex-shrink/flex-basis/order` | ✅ | `flex` shorthand expands grow/shrink/basis (none/auto/initial); `order` uses stable sort; `flex-shrink:0` → `NoShrink`. Gaps: zero-basis ambiguity (`flex:0`), base sizes measured at the container width instead of max-content, and no "factor sum < 1" rule (audit 04 G5/G6/G7); a fixed `flex-basis` omits content-box padding/border (04 G25); the automatic minimum size also switches off for `overflow:clip` (04 G24) |
| Flex: `align-content` | ✅ | multi-line distribution in the remaining cross-axis space: start/center/end/space-between/around/evenly/stretch |
| Grid: `grid-template-columns/rows` (px/fr/auto/repeat), `grid-auto-rows/columns`, `gap`/`row-gap`/`column-gap` | 🟡 | items past the template get implicit tracks sized by `grid-auto-*`. Gaps: no `place-*` shorthands and no grid `justify-content` (audit 04 G1/G2, 01 H3); `fr` sums below 1 fill all the space (04 G17); stretch applies only to rows and track sizing has no base/growth limits (04 G3/G10); no `subgrid` (04 G12); `repeat(auto-fill/auto-fit)` is columns-only and approximated (04 G29) |
| Grid placement: `grid-column/row`, `span`, `grid-template-areas` | ✅ | line numbers (1-based `a / b`), `span N`, `grid-area` (named area or 4 line numbers); named areas with implicit track counts. Limit: only the `grid-column/row` shorthand (not `*-start`/`*-end`); mixing an explicit axis with an auto axis degrades to pure span auto-placement. Gaps: no `grid-auto-flow` (`column`/`dense`) (audit 04 G19); an item with only a row defined loses the row number (04 G4); negative indices past the explicit grid create no leading tracks (04 G40); `grid-*-start/end` apply after the shorthand regardless of source order (04 G42) |
| `position: relative` | 🟡 | top/right/bottom/left offsets; establishes a containing block. Gaps: `%` and `calc(%)` insets are ignored and `left`/`top` always win over `right`/`bottom` (audit 03 #15); on a folded inline `span` (e.g. `sup{position:relative;top:-.5em}`) the offset is dropped (03 #7) |
| `position: absolute` | 🟡 | out of flow, positioned against the nearest positioned ancestor's padding box; `%` insets and sizes resolve against it; an `auto` side uses the static position (inline-level boxes too), `max-width` clamps before end-anchoring. Gaps: the over-constrained equation is incomplete — both insets set overrides an explicit size and auto margins are not solved, so `inset:0;margin:auto` centering fails (audit 03 #6); auto size is not fit to the inset-modified containing block (03 #3); an explicit 0 size is treated as "measure" (03 #16); the static position ignores margin collapsing and floats (03 #36); descendants of a folded inline `span` generate no box (03 #7) |
| `position: fixed` | 🟡 | relative to the viewport when the document is in a `ScrollView` with `FixedViewport` (re-placed on every scroll; does not add scroll overflow); otherwise like absolute. Gap: always viewport-fixed, even inside a `transform`/`filter`/`contain`/`will-change` ancestor that should be its containing block (audit 03 #11) |
| `position: sticky` | 🟡 | insets against the scrolling viewport (`ScrollView.FixedViewport`), constrained to the containing block. Gap: `%` insets, two-sided constraints and per-axis scrollports are only partly done (audit 03 #35) |
| `overflow: hidden/clip/auto/scroll` (incl. `-x`/`-y`) | ✅ | `auto`/`scroll` hosts a `ScrollView` with an overlay scrollbar (no gutter, like Chrome on macOS). Both axes scroll when both are `auto`/`scroll` — and when one is `visible` beside a scrolling one, which computes to `auto` as in Chrome (`overflow-y: auto` alone also scrolls content overflowing to the right; `overflow-x: hidden` keeps it out): the content is laid out at the box's width and X scrolls over its scrollable overflow (the widest descendant's right edge), with a second bar, sideways wheel / trackpad input and ←/→. Limits: an `overflow-x: auto` strip does not also scroll Y; descendants overflowing a non-clipping parent are hit-testable only inside such a two-axis scroller. Gaps: `hidden` and `clip` (and `auto`/`scroll`) are merged and `clip` wrongly forms a BFC (audit 03 #29); root/body overflow propagation is incomplete (03 #30); scrollable overflow ignores abspos descendants and transforms (03 #38); `overflow-clip-margin` is missing (03 #64) |
| `visibility: hidden/collapse` | ✅ | keeps the layout box, does not draw (self + subtree). Limit: descendant `visibility:visible` re-show is not supported. The subtree is skipped as a whole (audit 01 M22, 05 M17) |
| `z-index` | ✅ | stacking contexts (positioned + z-index, fixed/sticky, opacity < 1, transform, filter, isolation); positioned boxes paint by z in their stacking root, hit testing in reverse. Gap: stacking roots are coupled to `ClipChildren`, so `overflow:hidden` wrongly forms a stacking context (audit 03 #31) |
| `float` `clear` `columns` | 🟡 | `float: left/right` and `clear` ARE implemented: the floated box is blockified, placed by `FlowLayout`, and BFC roots avoid it (Chrome goldens `web-float-clear-margin*`). Multi-column (`columns`, `column-count`, `column-width`) is implemented too (golden `web-columns-avoid`). Gaps: a mid-block float flushes the line and splits the inline formatting context (audit 03 #27); BFC avoidance probes only a 1px band (03 #28); no separate float paint/hit phase (03 #51); logical `float`/`clear` ignore direction (03 #47); no fragmentation or page breaks (03 #57) |

### Interaction / pointer

| Property | Status | Notes |
|---|---|---|
| `cursor` | ✅ | inheritable; resolved declaratively at the root in two levels — an explicit declaration (CSS or `SetCursorShape`) wins from innermost out, otherwise the widget's own shape is used (link hand, text I-beam, anchor hand, tooltip). UA adds `pointer` to `a[href]`; `<button>` is not given `pointer` (browser behavior). Limit: GLFW 3.3 has only six standard cursors, so `not-allowed`/`move`/`grab`/`wait`/`zoom-*`/diagonal-resize degrade to the arrow; no `url()` custom cursor |
| `user-select` | ✅ | inheritable (incl. `-webkit-` alias). `none` removes the element's text from drag-selection and the clipboard; `text`/`auto`/`all`/`contain` restore it. Control surfaces are non-selectable even without a declaration. Two-way: dropping the rule restores selectability |
| `pointer-events: none / auto` | ✅ | inheritable; filtered at target selection, so hover/focus/tooltip/cursor/drag all see the same target. A transparent element is not a target itself but descendants are still probed first, so an `auto` descendant re-opens a hole (browser behavior). SVG-specific values are treated as hittable |
| `scrollbar-color` | ✅ | inheritable; `<thumb> <track>` or `auto`, applied to `overflow: auto/scroll` scrollbars |
| `scrollbar-width` | 🟡 | `none` hides the bar (no slot, still scrolls by wheel / keys / `scrollIntoView`); `thin` / `auto` keep the one bar size. Non-root `scrollbar-gutter` is not supported (audit 03 #65) |
| Native popup colors | ✅ | the `<select>` dropdown, datalist list and color palette take their colors from the inherited custom properties `--popup-background` / `--popup-color` / `--popup-border` / `--popup-accent`, else the opening element's own `background-color` / `color` / `accent-color`, else the theme. `title` tooltips read `--tooltip-background` / `--tooltip-color` / `--tooltip-border` (falling back to `--popup-*`) from the root element |

### Selectors / variables / at-rules

| Feature | Status | Notes |
|---|---|---|
| tag / `.class` / `#id` / `*` | ✅ | |
| attribute selectors `[a]` `=` `^=` `$=` `*=` `~=` `\|=` | ✅ | case-insensitive flag `i` supported |
| combinators (descendant / `>` / `+` / `~`) | ✅ | right-to-left matching |
| `:hover` `:focus` `:active` | ✅ | `focus-within` normalizes to focus |
| `:focus-visible` | ✅ | follows the input modality: keyboard focus (Tab, a key pressed while focused) shows it, a click doesn't; programmatic focus (`RequestFocus`, `autofocus`) shows it unless the last input was a pointer press — autofocus on a fresh window does, a `focus()` from a click handler doesn't. It doesn't opt a push button into click focus. On a non-subject compound it acts as `:focus`. On `<input>` / `<textarea>` / `<select>` the author's `:focus` / `:focus-visible` background, border and color replace the native focus ring. Gap: degrades to `:focus` on non-subject compounds (audit 02 M06) |
| Ancestor/sibling state triggering descendants (`.row:hover .del`, `.a:hover ~ .b`, …) | ✅ | the state of the element named by the selector drives box decoration / text color / `visibility`. Triggers are discovered precisely; payload is computed per active trigger combination. Limits: `display:none` reveal not supported; a rule with two non-subject state compounds is not discovered |
| `:root` `:first-child` `:last-child` `:only-child` `:nth-child(An+B)` `:not(simple)` | ✅ | |
| `:nth-of-type(An+B)` | ✅ | counts same tag |
| `:checked` `:disabled` | ✅ | attribute-driven + runtime relink: toggling a checkbox/radio or `El.SetDisabled(bool)` syncs the attribute and triggers a scoped restyle, so `:checked`/`:disabled` (including `:has(:checked)` etc.) re-cascade immediately. Gaps: interaction writes back the `checked` content attribute (audit 02 M08); `:disabled` matches any element with a `disabled` attribute (02 M03) |
| `:enabled` `:required` `:optional` `:read-only` `:read-write` | 🟡 | attribute-driven. `:enabled`/`:required`/`:optional` apply only to form controls; `:read-only` matches everything not user-editable (per spec); `:read-write` matches editable controls. `:placeholder-shown` exists but reads the `placeholder`/`value` attributes, so typed input does not update it (audit 02 H05). `:valid`/`:in-range`/`:user-valid` always match and `:invalid`/`:out-of-range`/`:user-invalid` never do (02 M09); `:indeterminate`/`:default` are missing (02 L10); `:target`/`:open`/`:modal`/`:state()` are missing (02 M10/M11/M22) |
| `:nth-last-child(An+B)` `:empty` `:has()` | 🟡 | `:has()` takes relative selectors with `>`, `+`, `~` (`dom.go`), but each match walks the whole subtree or following siblings (audit 02 H07) and invalidation is over-broad (02 H03/H09). `:nth-child(An+B of S)` is missing (02 M04); `:scope` always matches (02 H02); `:dir()`, `:lang()` and `:root` are approximate (02 M01/M12/L07) |
| `::before` `::after` | 🟡 | generate `content` text (leaf/inline elements fold into the same InlineBox). `content` supports quoted strings + `attr(name)` + concatenation. `counter()` / `counters()` (with a counter style) and `open-quote`/`close-quote` resolve. Limits: not generated on elements with block children; no full generated-box model. Gap: computed only for the resting state, so `:hover::after` / `:focus::before` do not apply (audit 02 H06) |
| `::marker` | ✅ | `color`, `font-*`, `content` (incl. `counter(list-item)`) |
| `counter-reset` / `counter-increment` / `counter-set` | ✅ | CSS Lists 3 scoping, implicit `list-item` counter (reset by `ol`/`ul`/`menu`), on elements and `::before`/`::after` |
| Other pseudo-elements (`::first-line`, …) | ❌ | parsed but not generated. `::selection`, `::first-line`, `::backdrop` are recognized by name only (audit 02 M16). `::placeholder` is generated but applies only `color`/`opacity`, in the resting and focus states (02 M15) |
| CSS variables `--x` / `var(--x, fallback)` / `:root` | ✅ | inheritance + recursive resolution (depth limit 16). Readable from Go with `ComputedStyle.Var`. Gaps: a cycle can be rescued by the fallback (audit 01 M3); `var()` replacement has no token boundary (01 M15); `env()` is missing (01 H2) |
| CSS-wide keywords `inherit` / `initial` / `unset` / `revert` | 🟡 | on every property; `revert` behaves as `unset`. A shorthand mixing one with other tokens is dropped as invalid. Gaps: `revert-layer` is missing and `revert` is really `unset` (audit 01 H5/H9); `inherit` copies the parent's specified string, so `em` re-resolves against the child (01 M11); the `all` shorthand is missing (01 H4) |
| Custom properties and elements | ✅ | `RegisterProperty(name, PropertyDef{Inherited, Initial})` makes any property name readable through `ComputedStyle.Property` (`inherit` / `initial` / `unset` resolve as on built-in properties); `RegisterElement(tag, ElementDef{Create, Apply})` backs a custom tag with a native widget that the element hosts, with `Apply` mapping the computed style onto it after each restyle. `El.SetOnStyle` is the per-element form |
| Shorthands `font` `flex` `inset` | 🟡 | `place-content`/`place-items`/`place-self` and `all` are missing (audit 01 H3/H4); only 54 of Blink's 149 shorthands with longhands are consumed (01 M27). Invalid declarations are not dropped at parse time and cannot fall back to an earlier valid value, so `color:red;color:bogus` loses the red (01 H7) |
| `@media` | 🟡 | `min-width`/`max-width` (`and`, screen/all/print) evaluated at parse time against the viewport; matching blocks flatten into the stylesheet. **Not live**: the engine does not re-evaluate on resize (a host re-renders). Level-4 range syntax (`width >= 600px`) and the `hover`/`pointer`/`prefers-*` features are evaluated, against a fixed environment (desktop, light, fine pointer). Gaps: no three-valued logic, a square viewport counts as landscape and `prefers-color-scheme` is always light (audit 01 M21); viewport units are rewritten in every declaration, strings and custom properties included (01 M9) |
| `@font-face` `@import` `@supports` | 🟡 | `@supports` is evaluated, but almost always true (it excludes only four prefixes) and JS `CSS.supports()` is always false (audit 01 M7, 06 #1); `@font-face` descriptors are collected and the host loads the fonts (01 M26, 05 M32-M35); `@import` is resolved by the host with regexes, and `layer()` imports lose the sheet (01 M8). `@container` size queries, `@layer` (flat ranks, 01 M6) and `@property` (syntax unchecked, 01 M24) work; `@scope` and `@starting-style` are dropped (01 M25, 05 M15) |
| `@keyframes` | ✅ | (+ `-webkit-`) see `animation` |
| `!important` / cascade priority / inline style | ✅ | UA < author < inline, important across layers. Gaps: `!important` does not reverse layer order and layer names are flat (audit 01 M6); a UA `!important` ranks below an author one (01 L1) |
| Runtime stylesheet swap `StyleEngine.SetCSS` | ✅ | re-parses and full-restyles in place — the theme-switch hook (swap `:root` variables). `RenderResult.Engine` exposes the static render's engine |
| Colors: hex 3/6/8, `rgb()`/`rgba()`, `hsl()`/`hsla()`, full named set | 🟡 | `hwb()`, `lab()`, `lch()`, `oklab()`, `oklch()`, `color-mix()` and `light-dark()` ARE implemented (`color4.go`). Gaps: `rgb()` parsing is lenient, with unparseable components counting as 0 (audit 05 H01); `color-mix()` interpolates in sRGB whatever `in <space>` says (05 M23); no `color()` (05 M24), system colors (05 M25) or relative color syntax (05 M50); no gamut mapping (05 L21); `light-dark()` resolves to the light branch at parse time and `color-scheme` is missing (05 M26); `hsl()` hue is truncated and takes only `deg` (05 L04) |
| Lengths: px/em/rem/pt/%/unitless/`calc()`/`min()`/`max()`/`clamp()` | 🟡 | `vw`/`vh`/`vmin`/`vmax` (and the `s`/`l`/`d` variants), `ch`/`ex` (read from the real font metrics; `ic`/`cap` approximated) and container units (`cqw`, …) ARE supported (`viewport_units.go`, `font_units.go`). Gaps: `cm`/`mm`/`in`/`pc`/`Q` (audit 01 L4) and `rex`/`rch`/`lh`/`rlh` (01 M18) are missing; a bare nonzero number counts as px (01 M2); `calc()` has no type checking (01 M16); `clamp()` with min > max favors max (01 L2); `cqh`/`cqb` fall back to the viewport height (01 M19) |
| `transition` / `animation` | 🟡 | longhands + shorthands; easing (cubic-bezier, steps, keywords), delay, iterations, direction, fill-mode; animated properties: `opacity`, `transform` (matrix interpolation), `background-color`; events via `StyleEngine.SetAnimationEventHandler` (transition run/start/end/cancel, animation start/iteration/end/cancel). Gaps: only three animatable properties (audit 05 H12); transitions compare 17 specified strings, so inherited or `var()`-driven changes do not trigger (05 H13); animations live outside the cascade (01 M10); no `animation-timing-function` inside keyframes (05 M14); no `linear()` or `steps()` jump-none/both (05 L07) |

---

## 3. Events and interaction

| Capability | Status | Notes |
|---|---|---|
| Click `onClick` | ✅ | `OnClickEvent` adds position, button, modifiers, click count and `PreventDefault` (stops a submit button submitting, a link navigating, a file / color input opening its picker). A press dragged off the element and released elsewhere doesn't click it (pointerup still fires); an ancestor containing both ends gets the click |
| Click propagation / `stopPropagation` | ✅ | click, dblclick and contextmenu bubble as in Chrome — every ancestor's handler runs, innermost first, after the whole pointerup bubble (dblclick after the clicks, its own bubble); keyboard / `El.Click()` activation sends a synthetic click that bubbles too. Stop it with `PointerEvent.StopPropagation()` (from `OnClickEvent`; stops the click, not the release) or declare a barrier with `El.SetStopClickPropagation` / DSL `StopClickPropagation()` (click, dblclick and contextmenu); `HearsNestedClicks()` declares an outer handler that is meant to hear its descendants' clicks (the audit then skips it). The default action (form submit, label activation, link) runs once, after the dispatch, for the innermost element that has one, unless a handler called `PreventDefault`. Audit with `QUI_DEBUG_CLICKS=1` (or a file path) or `h.AuditClicks(fn)`: each place one click would run two elements' handlers, by source line (`htmlcss.AuditClickNesting`). A contextmenu on a form control is still owned by the control's own handler |
| `onPointerDown` / `onPointerMove` / `onPointerUp` | ✅ | position (window + element-local), button, modifiers, click count; return true to consume. A press captures the pointer, so moves and the release keep arriving outside the element |
| `onContextMenu` | ✅ | reports window coordinates, so a menu can be anchored |
| `<a href>` navigation | ✅ | clickable as the element or inside a folded span. `StyleEngine.SetLinkHandler` decides first (in-app routes such as `#/settings`) and receives the `<a>` element either way; without it only `http(s)` and `mailto` links open, in the system handler — other schemes and relative / fragment links do nothing. An author click handler on the link owns the click (a deliberate difference: Chrome would also navigate unless the handler called `preventDefault`) |
| `:hover`/`:active` box decoration | ✅ | buttons get built-in darken/press when the author has no rule |
| `:hover`/`:focus`/`:active` text color + text-decoration | ✅ | both standalone elements and folded inline links. Limit: state changing `font-weight`/`size` re-lays-out, so it is not applied at draw time |
| `:focus` / `:focus-visible` box style | ✅ | a focusable box disables child-label selection to take focus |
| Input `onInput` / Enter `onSubmit` | ✅ | input/textarea |
| checkbox `onToggle` / select `onChange` | ✅ | toggling syncs the `checked` attribute and relinks `:checked` |
| `<form>` submit `onFormSubmit` | ✅ | `SetOnFormSubmit(map[string]string)`; triggered by Enter or a submit button; collects named control values |
| `onMouseEnter` / `onMouseLeave` | ✅ | fired once per crossing (synthesized by diffing the hit path; DOM mouseenter/leave semantics, non-bubbling) |
| `onDoubleClick` | ✅ | synthesized from two left releases within 400ms + 5px; click→click→dblclick order |
| `onWheel` | ✅ | receives `(dx, dy)`; return true to consume, otherwise the outer ScrollView scrolls (equivalent to not calling preventDefault). Bubble phase, inner-first |
| `onKeyDown` / `onKeyUp` | ✅ | receives `qui.KeyEvent`; return true to consume. Reached either because the element holds focus (declaring a key handler makes it focusable) or because the event bubbles from a focused descendant. Disabled elements swallow keys |
| `onFocus` / `onBlur` | ✅ | fired once per focus transition |
| Cross-widget text selection | ✅ | Label + InlineBox implement `TextSelectable` |
| Clipboard copy (plain text + HTML flavor) | ✅ | images inline as data URIs; lists rebuilt as `<ol>/<ul>`; tables rebuilt as `<table>` (HTML → real tables in Docs/Word; plain → TSV for Sheets). Mixed selections each stay structured, in document order. Selection coordinates normalize to the bounding box. Limits: nested lists inside a cell flatten to `<br>`; spanning cells in a whole-block selection are approximated |
| Drag & drop reorder | ✅ | Draggable/DragHandle/OnDrop/OnDragOver with paint-only Transform feedback |
| OS file drop onto an element | ✅ | `OnFileDrop(paths)`; the window-level `SetOnFileDrop` only sees drops no element took |
| Paste hook | ✅ | `OnPaste(text) bool` intercepts Cmd/Ctrl+V inside the element, ahead of the focused field |
| `<canvas>` drawing | ✅ | `SetCanvasDraw`, or `SetCanvasPaint` / `h.Canvas` with the computed style (`ctx.Color`, `ctx.Font`, `ctx.Style.Var`) |
| `app-region: drag / no-drag` | ✅ | inheritable (Electron `-webkit-app-region` alias); `drag` on a title-bar strip lets the whole subtree drag the window, `no-drag` children opt back out. Backed by `Window.BeginWindowDrag()` (native window-manager drag). Only meaningful with `Window.SetTitlebarStyle(qui.TitlebarOverlay)`; unsupported platforms degrade to a normal press |
| Keyboard focus / Tab cycling | ✅ | framework-level; control editing uses the backing widget. Selectable text is click-focusable (for copy) but not a Tab stop. `El.RequestFocus()` focuses programmatically; `tabindex` adjusts the order |
| `scrollIntoView` | ✅ | `El.ScrollIntoView(block)` — `ScrollBlockNearest` / `Center` / `Start` / `End`, plus `CenterIfNeeded` (WebKit's `scrollIntoViewIfNeeded`); scrolls every enclosing `overflow:auto` element, innermost first, clamped to the content |
| HTML `disabled` attribute | ✅ | disables the backing control; `El.SetDisabled(bool)` toggles at runtime and relinks `:disabled` |
| HTML `title` attribute → hover tooltip | ✅ | pushed to the widget's tooltip on restyle; folded inline elements have no widget of their own |
| HTML `hidden` attribute | ✅ | implemented per UA rules (a tier-0 `display:none`), so author CSS can override it. Static `Render` prunes resolved-none subtrees at compile time |
| `autofocus` | ✅ | focuses the element (its editing control for form elements) once, when it first mounts — including inside a portal |
| `tabindex` | ✅ | any integer makes an element focusable (click, `RequestFocus`, keys); Tab order follows HTML — positive values first ascending (ties in document order), then `0` and natively focusable elements in document order; negative = click/script focus only, skipped by Tab. A click on text inside a tabindex element focuses the element (checked at click time, so rows added later count). On a form control it orders / removes the backing control's Tab stop. A tabindex `overflow:auto` element is one focus target: its internal ScrollView steps aside and the element scrolls with the arrow keys. Non-integer values are ignored. DSL: `h.Div().TabIndex(0)` |
| `contenteditable` / `designMode` | ✅ | caret, mouse / keyboard selection, typing into the real text nodes, Enter splits blocks (`<div>`), Shift+Enter `<br>`, ⌘B/I/U, undo/redo, plain-text clipboard, IME composition (only editing hosts are IME clients). Hosts get edit callbacks to fire `beforeinput`/`input` and sync a DOM Selection. Limits: no list-aware Enter/Backspace, no typing-style removal |
| `accesskey` / `minlength` / `pattern` / `rows` / `cols` / `inputmode` / `spellcheck` | ❌ | not read |
| `label[for]` click focus | ✅ | toggle / select / focus |
| AX roles (button/link/textbox/img/list/heading…) | ✅ | `El.Role()` + `AccessibleName()`, addressable by the agent |

---

## 4. Known gaps

Grouped by how likely a desktop application is to need them.

**High value (native + everyday):** `:placeholder-shown` that follows typed input and `:valid`/`:invalid`/`:indeterminate`/`:default` (all need a "value changed → scoped restyle" hook; `::placeholder` exists but styles only color/opacity); `::selection`; `-webkit-line-clamp`; `place-*` shorthands, `all`, `env()`; the `scroll` and `change` events; the `minlength`/`pattern`/`rows`/`cols`/`inputmode`/`spellcheck` attributes.

**Medium value:** grid `justify-content`, `grid-auto-flow`, `subgrid`; flex/grid `baseline` alignment and `*-reverse` directions; `min-content`/`max-content`/`fit-content`/`stretch` sizing keywords on `width`/`height`; live `@media` re-evaluation and a real `prefers-color-scheme`; `color-scheme`; `color()` and gamut mapping; text polish (`tab-size`, `font-variant-caps`/`-numeric`, `text-wrap: pretty`, `break-spaces`); `background-attachment`, multi-layer `background`/`mask`, `repeating-radial/conic-gradient`; more animatable properties and `@starting-style`; `@scope`; `:target`, `:dir()`, `:nth-child(of S)`; remote image URLs / `srcset` beyond the host `ResourceLoader`; scroll and resize polish (`resize`, `appearance`, `overscroll-behavior`, `scroll-behavior`, scroll-snap); `<select multiple>`/`size`; native date/color pickers; `<a target>`/`download`.

**Structural gaps** (cross-cutting, from audit section 4 of each report; fixing them closes many rows above): 0-as-unset length sentinel and cascade-time percentage resolution (03 #1/#5/#10); declarations are not validated at parse time (01 H7); no single property-metadata table (01 M23); the interaction-state variant model (02 H11); restyle re-walks whole subtrees (02 H10); CSSOM reads raw specified values instead of computed/resolved ones (06 #7/#20).

**Deliberately not supported:** `writing-mode`; `mix-blend-mode`; real 3D `transform`; `<iframe>` in the engine itself (hosts register it, or use `webview`); Shadow DOM / `<template>` / `<slot>` in widgets; `content-visibility`/`will-change`.

---

## 5. Backing-widget contract

htmlcss renders through `widgets.Box`, `Label`, `InlineBox`, `Rule`, `Input`, `TextArea`, `CheckBox`, `Select`, `ScrollView`, `Image` (and `reactive/html` uses `MenuItem`/`ShowContextMenu`). These APIs are a stable contract — changing them silently breaks CSS rendering. Run `go test ./htmlcss ./reactive/...` after touching them.
