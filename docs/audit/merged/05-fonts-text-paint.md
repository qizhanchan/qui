# 模块 5 合并审计：fonts、text 与 painted properties

输入：报告 A（Codex，`docs/audit/reports/05-fonts-text-paint.md`）、报告 B（Claude Opus，`docs/audit/reports-claude/05-fonts-text-paint.md`）。
基线：qui `f2eb263`，q-browser `bac6b98`，Chromium `24c111ff`，csswg-drafts `804b7b0`，whatwg-html `0e292f4`。

引用约定：
- `htmlcss/…`、`widgets/…`、`internal/…` 相对 `/opt/go_work/src/github.com/qizhanchan/qui/`；`q-browser/…` 相对 `/opt/go_work/src/github.com/qizhanchan/`。
- 不带前缀的 `path:line` 是合并时**本人实际打开过**的行。带 “A:” 或 “B:” 前缀的是对应报告给出的引用，合并时没有重新打开。
- Blink 引用全部转自 A/B，合并时没有重新打开 Blink 源码。许可证标注沿用原报告（LGPL＝WebKit 继承的 GNU Library GPL 头；BSD＝Chromium Authors/Apple/Google 头）。LGPL 文件只能参考设计和算法，不得逐行翻译，UA CSS（`core/html/resources/html.css`，LGPL）也不得复制文本。
- 规范缩写：F4/F5＝css-fonts-4/5，T3/T4＝css-text-3/4，D3/D4＝css-text-decor-3/4，C4/C5＝css-color-4/5，BG3/BG4＝css-backgrounds-3/4，I3/I4＝css-images-3/4，均指 `/opt/cpp_work/specs/csswg-drafts/<module>/Overview.bs`；HTML＝whatwg-html `source`。

---

## 1. 摘要

1. 这个模块是“字符串表 + 计算期临时解析”：声明在解析期不校验（`htmlcss/css.go:1441-1470`），级联写入 `map[string]string`，`interpret()` 用 `strings.Contains` 等方式逐属性解析。无效声明会覆盖前面的有效声明，最后回落为**继承值**（`htmlcss/compute.go:1202-1208`），所以渐进增强写法会整片失效。这是本模块风险最高的结构问题。
2. 字体：计算样式只保留**一个**族名；逐字回退走进程级全局链，作者列表里的后续族不再参与。web 字体由 q-browser 用正则提取（`q-browser/internal/doc/fonts.go:44`），同一 family/weight/style 只保留一个 unicode-range 分片（`:186-219`），多语种网站和 Google Fonts 会受影响。
3. 颜色：`rgb()` 中无法解析的分量按 0 计且仍返回成功（`htmlcss/values.go:255-293`），相对颜色语法因此变成不透明黑色；`currentColor` 和 `light-dark()` 都被提前文本替换。
4. 绘制：`background` shorthand 只从整值或第一个 token 取颜色（`htmlcss/compute.go:1415-1427`）；有 per-side 边框时忽略圆角（`widgets/box.go:907-908`）；radial-gradient 丢弃形状、尺寸和位置（`htmlcss/effects.go:548-551`）；只有“全是渐变”的 shorthand 支持多层背景。
5. 动画：只有 opacity/transform/background-color 真正插值（`htmlcss/anim.go:362`）。transform 插值是对两端矩阵逐元素 lerp（`htmlcss/effects.go:56-62`），`rotate(0)→rotate(360deg)` 的转圈动画因此不转。过渡由**指定值字符串**比较触发（`htmlcss/anim.go:580-582`）。
6. 两个 “0 表示未设置” 残留已确认：`font-size: 0` 在 typeset 中被当作 14px（`internal/typeset/font_registry.go:144-145`、`internal/typeset/text.go:312-314`），在 em 换算中被当作 16px（`htmlcss/values.go:369-371`）。
7. 两份报告的主要差别在严重度：A 普遍偏高，几十项打成“高”；B 多数为“中/低”。合并时按真实网站影响逐项重定级（见 §3）。B 独有的高影响项（解析期不丢弃无效声明、per-side 边框忽略圆角、`-webkit-line-clamp` 缺失、`background` 颜色只取第一个 token）均已复核确认。

---

## 2. 合并差距表

列说明：影响 高/中/低；改动量 S/M/L；来源 A/B/A+B；核实列取值为 双方一致 / 已复核确认 / 已复核否定 / 部分成立 / 未复核。表内排序：先按影响，再按改动量（S→L）。

### 2.1 影响：高

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| H01 | `rgb()/rgba()` 宽松解析：取第一个 `)`；无法解析的分量按 0 计且返回 ok；非法 alpha 保留 1。`rgb(from …)` 会得到不透明黑色 | C4 §#rgb-functions、§#color-syntax | 有偏差。`htmlcss/values.go:255-293`（`parseColorComponent` 失败时返回 0） | `core/css/properties/css_color_function_parser.cc:170/209`（BSD） | 高 | S | A+B | 双方一致 |
| H02 | `font-size: 0` 在 typeset 中当 14px，在 em 换算中当 16px（“0 即未设置”类） | F4 §#font-size-prop | 有偏差。`internal/typeset/font_registry.go:144-145`；`internal/typeset/text.go:312-314`；`htmlcss/values.go:369-371` | FB `core/css/resolver/font_builder.cc:140`（LGPL） | 高 | S | A+B | 双方一致 |
| H03 | `background` shorthand 的颜色只尝试整值或第一个 token；`url(a.png) #f5f5f5 no-repeat` 的颜色丢失 | BG3 §#background | 有偏差。`htmlcss/compute.go:1415-1427` | `core/paint/box_painter_base.cc:58`（BSD）；A: SH:519（BSD） | 高 | S | A+B | 双方一致（B 给出具体失败例，A 只描述为“猜测”） |
| H04 | 有 per-side 边框时角为直角，背景却按圆角裁剪（例：`border:1px solid; border-top:0; border-radius:8px`） | BG3 §#corner-shaping | 有偏差。`widgets/box.go:849-850` 走 `paintPerSideBorders`，`:907-908` 注释写明 “Radius is ignored” | `core/paint/box_border_painter.cc:1254`（BSD） | 高 | M | B | 已复核确认 |
| H05 | radial-gradient 丢弃 shape/size/position 前缀，固定画 farthest-corner 圆 | I3 §#radial-gradients | 有偏差。`htmlcss/effects.go:548-551` 注释及 `:563-568` | A: PU `css_parsing_utils.cc:3055`（BSD）；B: `css_gradient_value.cc:1792`（BSD） | 高 | M | A+B | 双方一致 |
| H06 | transform 插值对两端矩阵逐元素 lerp，不做函数列表匹配和矩阵分解；`rotate(360deg)` 两端都是单位阵，转圈动画不转 | Transforms 1 §#interpolation-of-transforms、§#interpolation-of-2d-matrices | 有偏差。`htmlcss/anim.go:395-397`；`htmlcss/effects.go:56-62` | B: `platform/transforms/transform_operations.cc:182-215`（LGPL）；A: `core/animation/css_transform_interpolation_type.cc:26`（BSD） | 高 | M | A+B | 双方一致 |
| H07 | `-webkit-line-clamp` / `line-clamp` 完全缺失 | `css-overflow-4` §#block-ellipsis、§#max-lines | 缺失。qui 与 q-browser 的全部 Go 源码中 grep `line-clamp` 都没有结果 | B: `core/layout/block_layout_algorithm.cc:282`（BSD） | 高 | M | B | 已复核确认 |
| H08 | 解析期不校验：无效声明照样参与级联，覆盖前面的有效值，计算期失败后回落为继承值（`color:#333; color:color(display-p3 …)` 回退写法失效） | css-syntax / css-cascade（无效声明忽略） | 有偏差。`htmlcss/css.go:1441-1470`（只切分并处理 !important）；`htmlcss/compute.go:1202-1208`（`ColorOwn = colorInherited`，解析失败不覆盖） | B: `core/css/parser/css_property_parser.cc:75-134`（BSD） | 高 | L | B | 已复核确认 |
| H09 | `font-family` 在计算期只保留首个已注册族；逐字回退走全局链，作者后续族（如 `"Inter","PingFang SC"`）不参与 | F4 §#font-family-prop、§#cluster-matching | 有偏差。A/B: `htmlcss/compute.go:2510-2542`；`internal/typeset/font_registry.go:220-247,488` | `platform/fonts/font_fallback_list.cc:183`、`font_fallback_iterator.cc:122`（BSD） | 高 | L | A+B | 双方一致（按两报告共同引用） |
| H10 | `unicode-range` 复合字体：每个 (family, 首个 weight, style) 只保留一个分片，优先选覆盖 Latin 的那个 | F4 §#unicode-range-desc、§#composite-fonts | 有偏差。`q-browser/internal/doc/fonts.go:186-219` | `core/css/css_segmented_font_face.cc:82-135`（BSD） | 高 | L | A+B | 双方一致 |
| H11 | 多背景层：只有 shorthand 中“全部为渐变”时支持多层；混合 url+gradient 只取第一层 | BG3 §#layering | 有偏差。A/B: `htmlcss/background.go:121-151`；`htmlcss/compute.go:225,245` | FL `core/style/fill_layer.h:63`（LGPL）；BP `box_painter_base.cc:58/75`（BSD） | 高 | L | A+B | 双方一致 |
| H12 | 可动画属性只有 3 个；color/width/box-shadow/filter 等都是瞬变 | Web Animations §#animation-types；Transitions 1 | 缺失。`htmlcss/anim.go:362` | IM `interpolation_types_map.cc:140`（BSD）及约 60 个 `css_*_interpolation_type.cc`（BSD） | 高 | L | A+B | 双方一致 |
| H13 | 过渡触发比较 17 个属性的指定值字符串：继承或 var 引起的计算值变化不触发；`background` shorthand 变化不触发；同值不同写法会误触发 | Transitions 1 §#starting | 有偏差。`htmlcss/anim.go:366-368`、`:580-582` | CA `css_animations.cc:2846/3047`；`css_property_equality.cc:233`（BSD） | 高 | L | A+B | 双方一致（A 定高/L，B 定中/M；取高） |

### 2.2 影响：中

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| M01 | `box-shadow` 省略颜色时用 rgba(0,0,0,.35)，规范为 currentColor | BG3 §#box-shadow | 有偏差。`htmlcss/effects.go:213-215` | BP `box_painter_base.cc:281`（BSD）；B: `style_builder_converter.cc:2742`（BSD） | 中 | S | A+B | 双方一致（A 高、B 中，取中） |
| M02 | `bolder`/`lighter` 恒为 700/300，未按继承值查表；UA 中 `b,strong` 写的是 `bold` 而非 `bolder` | F4 §#relative-weights；HTML §Rendering Phrasing | 有偏差。`htmlcss/compute.go:2448-2455`；B: `htmlcss/ua.go:275-276` | B: `platform/fonts/font_description.cc:153-183`（BSD） | 中 | S | A+B | 双方一致 |
| M03 | `font-variant-caps` 未接通，typeset 已有 `SmallCaps` | F4 §#font-variant-caps-prop | 缺失。A/B: `internal/gfx/fontspec.go:40-45`；`htmlcss/apply.go:979-989` | FB:156（LGPL） | 中 | S | A+B | 双方一致 |
| M04 | `font-variant-numeric`（tabular-nums 等）缺失 | F4 §#font-variant-numeric-prop | 缺失 | FB:175（LGPL）；B: `font_features.cc:174`（BSD） | 中 | S | A+B | 双方一致 |
| M05 | `font-variation-settings` 未接通，typeset 已有 `Variations` | F4 §#font-variation-settings-def | 缺失于 CSS 链。A/B: `internal/typeset/text_shaping.go:741-749` | LH:4940（BSD）；FB:247（LGPL） | 中 | S | A+B | 双方一致（A 高、B 中，取中） |
| M06 | `image-set()` 缺失 | I4 §#image-set-notation | 缺失 | `core/css/css_image_set_value.cc:44-49`（BSD） | 中 | S | A+B | 双方一致 |
| M07 | `transform-origin` 不解析 length；轴按位置而非关键字解释（单独写 `top` 得到 x=0,y=.5）；没有 z | Transforms 1 §#transform-origin-property | 有偏差。`htmlcss/effects.go:413-450` | B: `style_builder_converter.cc:3321`（BSD） | 中 | S | A+B | 双方一致 |
| M08 | `text-transform: capitalize` 按文本节点重新起算（`foo<b>bar</b>`→FooBar），且只按空白分词 | T3 §#text-transform-property | 有偏差。`htmlcss/el.go:4265`，每段文本单独调用 `transformText` | B: `computed_style.cc:1978-1991`（LGPL） | 中 | S | B（A 只提分词） | 已复核确认 |
| M09 | `text-shadow`：默认色和 currentColor 在声明元素上就固定，后代换色时不跟随；负 blur 不被拒绝 | D3 §#text-shadow-property | 有偏差。B: `htmlcss/compute.go:1490-1492`；A: `htmlcss/filters.go:239,266` | B: `shadow_data.h:49`（LGPL） | 中 | S | A+B（各报一半） | 未复核 |
| M10 | `object-fit`：none→stretch，scale-down→contain | I3 §#the-object-fit | 有偏差。`htmlcss/el.go:4874-4881`（与模块 3 有交集） | LH:7523（BSD） | 中 | S | A（B 归模块 3） | 已复核确认 |
| M11 | UA：`mark` 无默认样式；`:focus-visible` 无 UA outline | HTML §Rendering Phrasing | 缺失。B: `htmlcss/ua.go:244-366` 无 mark；A: `htmlcss/ua.go:243` | `html.css:1686`、`:1719`（LGPL，只参考） | 中 | S | A+B | 双方一致 |
| M12 | UA：所有 `a` 都得到蓝色、下划线、pointer，而不是只有 `:link`；visited/active 缺失 | HTML §Rendering Phrasing | 有偏差。`htmlcss/ua.go:302-305` | `html.css:1849/1855`（LGPL） | 中 | S | A | 已复核确认（A 定高，降为中） |
| M13 | `cursor`：`none` 显示为箭头，grab/wait/not-allowed 等降级，`url()` 被跳过 | UI4 §#cursor | 有偏差。A/B: `htmlcss/compute.go:2402-2436` | LH:3587（BSD） | 中 | S | A+B | 双方一致 |
| M14 | 关键帧内的 `animation-timing-function` 被忽略 | Animations 1 §#keyframes | 缺失。A: `htmlcss/anim.go:901`；B: `:33-75` | CA:610（BSD） | 中 | S | A+B | 双方一致 |
| M15 | `@starting-style` 被丢弃；`transition-behavior` 缺失 | css-transitions-2 | 缺失。`htmlcss/css.go:440-441` | 未核实 | 中 | M | B | 已复核确认 |
| M16 | `outline`：style 不保留（总画实线）；无 `outline-offset`；outline 在 `Box.Draw` 返回后才画，不受该盒 transform/filter/opacity 影响 | UI4 §#outline、§#outline-offset | 有偏差。`htmlcss/el.go:5893-5903`（`Box.Draw` 已恢复 transform，见 `widgets/box.go:466-472`） | LH:7754/7828（BSD）；B: `outline_painter.cc:998`（BSD） | 中 | M | A+B | 已复核确认（transform 外画这一点仅 A 提出） |
| M17 | `visibility: hidden` 直接跳过整棵子树，后代 `visible` 无法恢复；hidden 与 collapse 相同 | CSS2 §#visibility | 有偏差。`htmlcss/el.go:5866-5868`；`htmlcss/compute.go:1158-1162` | CS:1905（LGPL） | 中 | M | A+B | 已复核确认（A 高、B 低，取中） |
| M18 | `appearance: none` 只对 `Select` 生效，checkbox/radio 等自定义控件仍按原生绘制 | UI4 §#appearance-switching | 部分。`htmlcss/apply.go:705` 是全包唯一读取点 | 未核实 | 中 | M | A+B | 已复核确认（A 高、B 低，取中） |
| M19 | `word-break`/`overflow-wrap` 折叠为一个 bool：break-all≈break-word，keep-all=normal，anywhere 不影响 min-content；`line-break` 缺失 | T3 §#word-break-property、§#overflow-wrap-property | 有偏差。`htmlcss/compute.go:1391-1403` | 未核实 | 中 | M | A+B | 双方一致 |
| M20 | `text-align`：right 与 end 合并，left 落到 start，RTL 下物理对齐错误 | T3 §#text-align-property | 有偏差。`htmlcss/compute.go:2688-2697` | LH:10018（BSD） | 中 | M | A+B | 已复核确认（A 高、B 低，取中） |
| M21 | `text-overflow` 只认 ellipsis，不检查 overflow 是否非 visible，没有 string/双值 | css-overflow-4 §#text-overflow | 部分。`htmlcss/compute.go:1405-1406`；A/B: `htmlcss/apply.go:950-955` | B: `line_truncator.cc:219`（BSD） | 中 | M | A+B | 双方一致 |
| M22 | 颜色插值为非预乘 sRGB 逐通道，`transparent→颜色` 的 hover 过渡会先变暗 | C4 §#interpolation-alpha | 有偏差。`htmlcss/anim.go:392-393` | IM:291（BSD） | 中 | M | A+B | 双方一致（A 高、B 低，取中） |
| M23 | `color-mix()` 不管 `in <space>` 写什么都按 sRGB 插值，hue 方法被忽略 | C5 §#color-mix | 有偏差。A/B: `htmlcss/color4.go:220-275` | PU:2157（BSD） | 中 | M | A+B | 双方一致 |
| M24 | `color()` 函数缺失 | C4 §#color-function | 缺失。A/B: `htmlcss/color4.go:79/93-95` | `css_color_function_parser.cc:71`（BSD） | 中 | M | A+B | 双方一致 |
| M25 | 系统颜色（Canvas/CanvasText/Mark/AccentColor…）缺失 | C4 §#css-system-colors | 缺失 | `style_color.h:60`（BSD）；B: `layout_theme.cc:642`（LGPL） | 中 | M | A+B | 双方一致 |
| M26 | `light-dark()` 在解析期替换为亮色分支；`color-scheme` 缺失 | C5 §#light-dark；color-adjust-1 §#color-scheme-prop | 有偏差。`htmlcss/css.go:1462-1464` | PU:890；LH:2673（BSD） | 中 | M | A+B | 双方一致 |
| M27 | `font` shorthand：语法不整体校验（缺 family 仍会写 longhand），small-caps/stretch 被忽略，oblique 被映射为 italic | F4 §#font-prop | 部分。A/B: `htmlcss/shorthand.go:171-212` | SH:3390（BSD） | 中 | M | A+B | 双方一致 |
| M28 | `font` reset-only 子属性只重置旧的子集（features/variant/kerning/variation 都不重置），COVERAGE 把这种行为写成了特性 | F4 §#font-prop | 有偏差。A/B: `htmlcss/shorthand.go:117,219-227` | SH:3407（BSD） | 中 | M | A+B | 双方一致。注意：`font-palette` 与 `font-synthesis-*` 按规范**不**由 `font` 重置（A 引 F4 `Overview.bs:1933`） |
| M29 | 字体匹配：按 \|Δweight\| 最小 + 斜体罚分；没有 width 阶段，也没有规范的 weight 搜索方向；平分时取决于 map 遍历顺序（结果不确定） | F4 §#font-style-matching | 有偏差。`internal/typeset/font_registry.go:410-428` | `font_selection_algorithm.cc:98-160`（BSD） | 中 | M | A+B | 已复核确认 |
| M30 | 合成粗体只作用于回退链字体；主字体缺粗体时（只有 400 的 web 字体上的 `<b>`）不加粗；`font-synthesis-*` 缺失 | F4 §#font-synthesis | 部分。`internal/typeset/synthetic_bold.go:20-34` | `css_segmented_font_face.cc:117-125`（BSD） | 中 | M | A+B | 部分成立（代码路径已确认；render 层有无其他合成路径未查） |
| M31 | `font-width`/`font-stretch` 在 CSS 链和 `gfx.Font` 中都没有 | F4 §#font-width-prop | 缺失 | FB:134（LGPL） | 中 | M | A+B | 双方一致 |
| M32 | `@font-face` 提取：先用正则 `(?is)@font-face\s*\{[^{}]*\}` 抠出规则，再交给 `htmlcss.ParseCSS`；所在 @media/@supports/@layer 条件被忽略 | F4 §#font-face-rule | 部分。`q-browser/internal/doc/fonts.go:44,70-74`；`htmlcss/css.go:442-443` | `css_font_selector.cc:124`（BSD） | 中 | M | A+B | 部分成立（见 §3 D1） |
| M33 | `src` 列表：只选一个 url；`local()`/`tech()` 被忽略；下载失败后不尝试下一项 | F4 §#src-desc | 有偏差。A/B: `q-browser/internal/doc/fonts.go:303-330` | `font_face.cc:955`；`local_font_face_source.cc:64`（BSD） | 中 | M | A+B | 双方一致（A 高、B 中，取中） |
| M34 | `font-display` 不区分：统一最多阻塞 3s 再 swap | F4 §#font-display-desc | 缺失。`q-browser/internal/doc/fonts.go:37` | `remote_font_face_source.cc:88`（BSD） | 中 | M | A+B | 双方一致 |
| M35 | `size-adjust`/`ascent-`/`descent-`/`line-gap-override` 缺失，也没有进入 line-height metrics | F5 §#size-adjust-desc；F4 §#font-metrics-override-desc | 缺失。A/B: `q-browser/internal/doc/fonts.go:221-249` | `font_face.cc:281-287`；`css_font_face.cc:183`（BSD） | 中 | M | A+B | 双方一致（A 另列的 line-height 高影响项并入此行） |
| M36 | CSS Font Loading API 是桩：状态恒为 loaded，`check()` 恒 true，`add()`/`load()` 不注册字体 | css-font-loading-3 §#fontface-interface | 有偏差。A/B: `q-browser/internal/js/prelude_web.js:1561-1604` | `font_face_set_document.cc:57`（BSD） | 中 | M | A+B | 双方一致 |
| M37 | 文档字体注册到进程级注册表，没有卸载 API，导航后会累积；迟到的字体触发整文档 restyle | Font Loading §#document-font-face-set | 部分。B: `typeset.go:294-355`；A: `q-browser/internal/browser/fonts.go:24` | `css_font_selector.cc:158/166`（BSD） | 中 | M | A+B | 未复核 |
| M38 | `ch`/`ex` 已读取实际字体 metrics，`ic`/`cap` 为近似（COVERAGE 中“不支持 ch/ex”已过时） | F4 §#font-relative | 部分。`htmlcss/compute.go:1250-1255` | FB:140（LGPL） | 中 | M | A | 部分成立（A 定高，降为中；“父字体单位语义未完成”这一点未复核） |
| M39 | `tab-size` 未接通，typeset 已有 `TabInterval` | T3 §#tab-size-property | 缺失于 CSS 链 | LH:9981（BSD） | 中 | S | A+B | 双方一致（A 高、B 低，取中：代码站点常用） |
| M40 | `background-size/position/repeat/origin`：借用 mask 解析器且只取第一层；space/round 当 repeat；axis longhands 缺失 | BG3 §#background-size 等 | 部分。A/B: `htmlcss/background.go:62-84`；`htmlcss/masking.go:733-744` | FL:115-137（LGPL）；B: `background_image_geometry.cc:407`（BSD） | 中 | M | A+B | 双方一致 |
| M41 | `background-clip`：只识别 `text`（gradient 专用路径），padding-box/content-box 对背景色无效 | BG3 §#background-clip | 有偏差。`htmlcss/el.go:5878`；A/B: `:7470-7472` | FL:126（LGPL） | 中 | M | A+B | 双方一致 |
| M42 | `background-attachment: fixed/local` 缺失 | BG3 §#background-attachment | 缺失 | BP:1512（BSD） | 中 | M | A+B | 双方一致 |
| M43 | 线性渐变朝角落方向时用固定 45° 倍数，没有按宽高比的 “magic corners” | I3 §#linear-gradients | 有偏差。B: `htmlcss/effects.go:636-649` | B: `css_gradient_value.cc:1413`（BSD） | 中 | S | B | 未复核 |
| M44 | 装饰传播：只在 inline 折叠且 webCompat 时传播；祖先与后代的线合并为一组并共用后代的颜色（`<a style=color:blue><span style=color:red>` 的下划线变红）；块级后代不继承 | D3 §#line-decoration | 有偏差。B: `htmlcss/el.go:4234-4247` | B: `computed_style.cc:2202-2253`（LGPL）；`text_decoration_painter.cc:163`（BSD） | 中 | M | A+B | 双方一致（A 标“部分/未核实”，B 给出具体机制） |
| M45 | `text-decoration-skip-ink` 缺失（Chrome 默认 auto） | D4 §#text-decoration-skip-ink-property | 缺失 | `text_decoration_painter.cc:159`（BSD） | 中 | M | A+B | 双方一致 |
| M46 | transition list 长度由首次建立的 out 决定；`transition`/`animation` 不在驱逐表里，写在前面的 longhand 会胜出 | Transitions 1 §#transition-shorthand-property | 有偏差。A/B: `htmlcss/anim.go:217-262`；`htmlcss/shorthand.go:108-131` | SH:5691；CA:2770（BSD） | 中 | M | A+B | 双方一致 |
| M47 | keyframe：只排序，不合并重复 offset，0–1 范围不校验；keyframe 内的值只有 3 个属性专门解析，不走统一 resolver | Animations 1 §#keyframes | 部分。A: `htmlcss/anim.go:33,68,422` | CA:410/522（BSD） | 中 | M | A+B | 双方一致（A 高、B 中，取中） |
| M48 | effect stack：动画值直接写 Box，没有通用的 property effect stack 和 underlying value | Web Animations §#the-effect-stack | 部分。A: `htmlcss/anim.go:736,1000` | CA:3700（BSD） | 中 | L | A | 未复核（A 定高，未核实前按中计） |
| M49 | `currentColor` 在声明元素上被文本替换成 rgba，继承属性不随后代 `color` 变化 | C4 §#currentcolor-color | 有偏差。`htmlcss/compute.go:1211-1212` | `style_color.h:79/272`（BSD） | 中 | L | A+B | 双方一致 |
| M50 | 相对颜色语法 `rgb(from …)` 缺失（现状会被 H01 误解析成黑色） | C5 §#relative-colors | 缺失 | `css_relative_color_value.cc`；`css_color_function_parser.cc:163`（BSD） | 中 | L | A+B | 双方一致（A/B 都定高；单独缺失时的影响为中，误解析的部分由 H01 承担） |
| M51 | 3D：rotateX/Y 投影成缩放，matrix3d 只取 2D 部分，perspective 视为单位变换；`perspective`/`transform-style`/`backface-visibility` 缺失 | Transforms 2 | 有偏差。A/B: `htmlcss/effects.go:278-344` | `transform_builder.cc:244-332`（LGPL） | 中 | L | A+B | 双方一致 |
| M52 | `mix-blend-mode`/`background-blend-mode` 缺失 | compositing-1 | 缺失 | LH:7515（BSD）；B: `paint_property_tree_builder.cc:1950`（BSD） | 中 | L | A+B | 双方一致 |
| M53 | `direction` 已有；`unicode-bidi`、`writing-mode`、`text-orientation` 缺失；UA bdi/bdo/dir=auto 缺失 | Writing Modes 4；HTML §#bidi-rendering | 部分/缺失。`htmlcss/compute.go:1007-1016`（A/B） | `html.css:1942`（LGPL） | 中 | L | A+B | 双方一致（A 高、B 中/低，取中） |
| M54 | ruby/rt/rp 被当作普通 inline | HTML §Rendering Phrasing | 缺失。A: `htmlcss/ua.go:134` | `html.css:1869-1882`（LGPL） | 中 | L | A+B | 双方一致（A 高、B 低，取中：日文站点） |
| M55 | `border-image-*` 缺失 | BG3 §#border-images | 缺失 | `nine_piece_image_painter.cc:180`（BSD） | 中 | L | A+B | 双方一致 |
| M56 | getComputedStyle 对本模块属性返回 `raw` 指定值：后代拿不到继承值，transform 不是 matrix，`bold` 不是 700 | CSSOM resolved value | 有偏差。B: `htmlcss/extend.go:164-175`；`q-browser/internal/js/window.go:536-541` | 未核实 | 中 | M | B | 未复核 |

### 2.3 影响：低

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|
| L01 | `opacity` 不接受百分比/math；opacity 0 不建立 stacking context | C4 §#transparency | `htmlcss/effects.go:225-232`；`htmlcss/apply.go:1092`（`op > 0 && op < 1`） | 低 | S | A+B | 已复核确认（A 高→低） |
| L02 | `font-weight` 数值不校验 [1,1000] | F4 §#font-weight-prop | `htmlcss/compute.go:2457-2458` | 低 | S | A+B | 双方一致 |
| L03 | `font-style: oblique <angle>` 被当作 normal | F4 §#font-style-prop | `htmlcss/compute.go:1244-1245` | 低 | S | A+B | 已复核确认（A 高→低） |
| L04 | `hsl()` hue 截断为整数，只认 deg（turn/rad 不支持） | C4 §#the-hsl-notation | `htmlcss/values.go:142-157` | 低 | S | A+B | 已复核确认（A 高→低） |
| L05 | `pointer-events` 任何非 none 值（含无效值）都设为可命中，会覆盖继承来的 none | UI4 §#pointer-events-control | `htmlcss/compute.go:1137-1147` | 低 | S | A | 已复核确认（A 高→低；B 判完整，大体正确） |
| L06 | `drop-shadow` 省略颜色时为 50% 黑；SVG `url()` 滤镜缺失；无效函数被跳过而不是使整条声明无效 | Filter Effects 1 | A/B: `htmlcss/filters.go:23-137` | 低 | S | A+B | 双方一致 |
| L07 | `steps()` 没有 jump-none/jump-both；`linear()` 缺失；cubic-bezier 的 x 越界不拒绝 | css-easing-1 | A/B: `htmlcss/anim.go:104-151` | 低 | S | A+B | 双方一致（A 高→低） |
| L08 | 反向过渡缩短：从当前值起步，但用完整 duration，没有 shortening factor | Transitions 1 §#reversing | `htmlcss/anim.go:592-600` | 低 | S | A+B | 已复核确认 |
| L09 | `font-optical-sizing`：auto 已由 typeset 设置 opsz=Size；缺少 `none` | F4 §#font-optical-sizing-def | A/B: `internal/typeset/text_shaping.go:741-743` | 低 | S | A+B | 双方一致（A 高→低：auto 本来就是初始值） |
| L10 | `@font-face` weight 范围按整百离散注册，style 为 bool，width 描述符被忽略 | F4 §#font-prop-desc | `q-browser/internal/doc/fonts.go:290-297` | 低 | S | A+B | 已复核确认（A 高→低） |
| L11 | `text-transform` upper/lower 不做完整映射（ß）且不感知 locale；full-width/full-size-kana 缺失 | T3 §#text-transform-property | A/B: `htmlcss/shorthand.go:305-315` | 低 | S | A+B | 双方一致（A 高→低） |
| L12 | `white-space: break-spaces`、`white-space-collapse` 缺失；`text-wrap` 用 `Contains` 判断，与 `white-space` 不按级联顺序竞争 | T4 §#white-space-property | `htmlcss/compute.go:1367-1389` | 低 | S | A+B | 已复核确认（A 高→低）。pre-line 会裁掉空行一说未复核 |
| L13 | `text-wrap: pretty/stable` 缺失；balance 已有（≤6 行） | T4 §#text-wrap-style | `htmlcss/compute.go:1385-1387` | 低 | M | A+B | 双方一致 |
| L14 | `text-decoration-line` 用子串匹配，不拒绝无效值；`thickness: 0` 与 auto 同义（“0 即未设置”）；from-font 当 auto | D4 | A/B: `htmlcss/compute.go:1330-1360` | 低 | S | A+B | 双方一致 |
| L15 | `text-underline-position`、`text-emphasis-*`、`hanging-punctuation`、`text-align-last`、`text-justify`、`text-indent` hanging/each-line、`text-spacing-trim`、`text-autospace`、`hyphenate-*` | T3/T4、D4 | 缺失或只解析长度 | 低 | S–M | A+B | 双方一致 |
| L16 | `border-style` double/groove/ridge/inset/outset 降级为 solid；四边只有一个 style | BG3 §#border-style | `htmlcss/compute.go:2266-2280` | 低 | M | A+B | 双方一致 |
| L17 | 虚线/点线边框丢失圆角；inset 阴影以 border box 为基准；阴影使用统一 radius | BG3 | `widgets/box.go:851-853` | 低 | M | B | 部分成立（虚线丢圆角已确认，阴影部分未复核） |
| L18 | border-radius 百分比、椭圆和重叠缩放已实现；内圆角用统一 inset 近似 | BG3 §#corner-overlap | `htmlcss/masking.go:74-92` | 低 | S | A+B | 已复核确认（A 高→低） |
| L19 | repeating-radial/conic 缺失；无颜色的插值提示被跳过；stop 中的 em 按 16px | I3/I4 | A/B: `htmlcss/effects.go:489-494,597-600,793` | 低 | S | A+B | 双方一致 |
| L20 | 渐变插值空间 `in <colorspace>` 缺失（恒为预乘 sRGB） | I4 §#color-interpolation | B: `internal/gfx/shader.go:167-195` | 低 | M | A+B | 双方一致（A 高→低） |
| L21 | lab/lch/oklab/oklch 夹到 sRGB，没有 gamut mapping；`none` 按 0 | C4 §#gamut-mapping | A/B: `htmlcss/color4.go:57-120` | 低 | M | A+B | 双方一致（A 高→低） |
| L22 | `clip-path: url()` 被拒绝；基本形状已有 | Masking 1 | A/B: `htmlcss/masking.go:291-515` | 低 | M | A+B | 双方一致 |
| L23 | `mask-*` 只取第一层；`mask-composite`/`mask-clip` 被吞掉；`mask-border` 缺失 | Masking 1 | A/B: `htmlcss/masking.go:651-744` | 低 | M | A+B | 双方一致（A 高→低） |
| L24 | 独立 `rotate` 的轴被丢弃，translate 的 z 被忽略；`transform-box` 缺失；变换函数中无效参数取默认值 | Transforms 1/2 | `htmlcss/effects.go:245-255`（`num` 失败时返回默认值） | 低 | S | A+B | 部分成立（B 称 2D 完整；A 指出的宽松解析属实，但影响低） |
| L25 | `backdrop-filter` 有 canvas hook，Backdrop Root 语义未核实；`isolation` 只影响 stacking | Filter Effects 2；Compositing 1 | `htmlcss/apply.go:1092-1094` | 低 | M | A+B | 部分成立 |
| L26 | `scrollbar-width: thin` 与 auto 相同；`caret-color` 只读本元素 raw，不继承；`accent-color` 已应用到若干控件 | UI4、scrollbars-1 | B: `htmlcss/edit_view.go:485` | 低 | S | A+B | 未复核 |
| L27 | `font-size` 关键字（Chrome 表 + monospace 13px 表）与 larger/smaller ×/÷1.2 与 Blink 一致；`math` 缺失 | F4 §#font-size-prop | `htmlcss/compute.go:1170-1181` | 低 | S | A+B | 部分成立（见 §3 D4） |
| L28 | generic 族由宿主映射；未注册时返回作者给的第一个名字 | F4 §#generic-font-families | A/B: `htmlcss/compute.go:2532,2678-2686` | 低 | S | A+B | 双方一致（逐字重新选择的问题归 H09） |
| L29 | `font-kerning`、`font-variant-position/east-asian/alternates/emoji`、`@font-feature-values`、`font-palette`、`font-language-override`、`font-size-adjust`、系统字体关键字 | F4/F5 | 缺失 | 低 | S–M | A+B | 双方一致 |
| L30 | 同名的 installed family 与 web family：loader 拒绝 web 字体 | F4 §#font-style-matching | A: `q-browser/internal/doc/fonts.go:250-261` | 低 | M | A | 未复核 |
| L31 | `-webkit-text-fill-color` 不被读取；渐变文字靠 `background-clip:text` 的专用路径只保留字形覆盖区域 | compat | `htmlcss/el.go:5878-5891`；只有 `htmlcss/gradient_text_test.go:10` 用到该属性 | 低 | S | B | 部分成立（B 定中，降为低：常见惯用法已由专用路径覆盖） |
| L32 | UA：sub/sup 的 vertical-align 未处理；table caption 加了 6px padding；hr/fieldset 边框与规范不同；表单控件硬编码 Arial 13.333px | HTML §Rendering | A: `htmlcss/ua.go:194-294`；B: `:325-354`；A: `htmlcss/apply.go:98` | 低 | S–M | A+B | 未复核 |
| L33 | `forced-color-adjust`/`print-color-adjust`；`image-rendering`；cross-fade/element/image()；`font-named-instance`；F5 superscript/subscript overrides | 各模块 | 缺失 | 低 | S–M | A+B | 双方一致 |
| L34 | `font-variant-ligatures` 解析完整；`font-feature-settings` 基本完整，优先级顺序正确 | F4 | A/B: `htmlcss/compute.go:2756-2844` | 低 | S | A+B | 部分成立（A 所说的“部分”实指 `font` reset 缺口，已归 M28） |

**未核实（两份报告都没有结论）：** root/body 背景向画布的传播（BG3 §#root-background）；transform 与 hit-test/包含块的一致性；blur 半径是否等于规范标准差（B 未核实 7/8）。这些需要单独追踪，在追踪之前不能宣称“支持”。

---

## 3. 分歧裁决

只列严重度相差两级、实现与否判断相反、或根因不同的点。共裁决 **24** 项。

| # | 问题 | A 的说法 | B 的说法 | 代码显示 | 裁决 |
|---|---|---|---|---|---|
| D1 | `@font-face` 是谁在解析 | htmlcss parser 收集 descriptors（`css.go:442`），不应再说“完全跳过” | q-browser 用正则抠取，忽略 @media，htmlcss 自身跳过 | `htmlcss/css.go:442-443` 确实收集；`q-browser/internal/doc/fonts.go:44,70-74` 先用正则抠出块，再交给 `htmlcss.ParseCSS` | **两者都对一半**：htmlcss 能解析 @font-face，但 q-browser 的入口是正则，@media/@supports 条件因此丢失（M32） |
| D2 | `font-weight` 严重度 | 高 | 低（数值）/中（相对） | `compute.go:2448-2458`：bolder/lighter 常量化，数值不夹取 | 相对权重定中（M02），数值校验定低（L02） |
| D3 | `font-style` | 高 | 低 | `compute.go:1244-1245`：只做 Contains("italic") | 低：oblique 在真实网站上少见（L03） |
| D4 | larger/smaller | 有偏差 | 与 Blink 一致 | `compute.go:1174-1181`：×/÷1.2；规范只给 1.2–1.5 的建议比例 | **B 基本正确**；仅缺 `math`（L27） |
| D5 | font-variant-ligatures | 部分 | 完整 | A 的理由是 shorthand reset 缺口 | 属性本身完整；reset 问题归 M28（L34） |
| D6 | font-optical-sizing | 高，有偏差 | 低 | auto 本来就是初始值，typeset 自动 opsz 符合 auto 语义 | 低，只缺 `none`（L09） |
| D7 | @font-face weight 范围 | 高 | 低 | `q-browser/internal/doc/fonts.go:290-297` 在整百处注册；非整百的 weight 请求通过匹配就近选取 | 低（L10） |
| D8 | tab-size | 高 | 低 | htmlcss 完全没有接通 | 中（M39）：代码站点常用 |
| D9 | white-space/text-wrap/balance | 高 | 低 | 五个常用值都有（`compute.go:1367-1389`），只缺 break-spaces 和 collapse | 低（L12/L13） |
| D10 | text-align | 高 | 低 | `compute.go:2688-2697`：right→End；在 RTL 下 End 落在左侧 | 中（M20），只影响 RTL |
| D11 | hex/named colors | 部分、高（理由：未逐项动态验证） | 完整 | 两人都没有指出具体缺陷 | **A 的条目不构成发现**，删除（见 §7） |
| D12 | hsl/lab/gamut 系列 | 高 | 低 | `values.go:142-157`：hue 取整，只认 deg | 低（L04/L21） |
| D13 | pointer-events | 部分、高 | 完整 | `compute.go:1137-1147`：default 分支置为 false | A 指出的问题属实但影响低（L05） |
| D14 | accent-color | 部分 | 完整 | 未打开 | 维持“基本完成”，L26 未复核 |
| D15 | 2D transform | 部分、高 | 完整 | `effects.go:245-255`：参数解析失败时取默认值，不使整条声明无效 | 函数本身实现完整；宽松解析定低（L24） |
| D16 | outline | 高 | 低 | `el.go:5893-5903` 在 `Box.Draw` 之后画实线，盒内的 transform 已经恢复 | 中（M16），新增“outline 不随 transform”这一确认 |
| D17 | visibility | 高 | 低 | `el.go:5866-5868` 直接 return | 中（M17） |
| D18 | appearance | 高 | 低 | 全包只有 `apply.go:705`（Select）读取 | 中（M18）：自定义 checkbox 常见 |
| D19 | 动画事件 | 有偏差、高（非插值属性也发 transitionend） | 基本完整 | `anim.go:768-776`：非插值属性也按时长发出 transitionend | 事件时序本身不算错（Chrome 对这些属性同样会发事件）；真正的缺口是没有插值（H12）。降为低，并入 H12 |
| D20 | reversing | 高 | 低，未核实 | `anim.go:592-600`：从当前值起步，用完整 duration | 确认没有缩短；低（L08） |
| D21 | 颜色插值 | 高 | 低 | `anim.go:392-393` 为非预乘逐通道 lerp | 中（M22）：transparent→颜色的 hover 很常见 |
| D22 | 动画 longhand/steps/cubic-bezier | 高 | 低 | 未逐行打开 | 低（L07） |
| D23 | 合成粗体 | A 只说 CSS 不传合成策略 | 只对回退链字体合成 | `synthetic_bold.go:20-34` 证实 B 的说法 | M30 部分成立 |
| D24 | object-fit 范围 | 在本模块列为高 | 归模块 3 | `el.go:4874-4881`：none→stretch | 定中（M10），合并模块 3 时去重 |

此外，A 普遍把影响定为“高”，B 普遍定为“中/低”，相差一级的约 40 项都按“对真实网站是否可见”取一个值，处理结果已直接体现在 §2 的核实列（“A 高→中/低”）中，这里不逐条列出。

---

## 4. 结构性问题（合并）

**S1. 解析期没有类型化值；无效声明进入级联**（B S1，A 3.2）。
现状：`parseDeclarationsIn` 只做切分（`htmlcss/css.go:1441-1470`）；`interpret()` 在计算期用临时字符串函数逐属性解析；解析失败时静默降级为 0、默认色或继承值（`htmlcss/values.go:282-293`，`htmlcss/compute.go:1202-1208`）。
Blink 的做法：`CSSPropertyParser::ParseValue` 按 longhand 调用生成的解析器，失败即丢弃整条声明（B: `core/css/parser/css_property_parser.cc:75-134`，BSD）；`StyleBuilderConverter` 把类型化值转成 ComputedStyle 字段（BSD）。
为什么能避免这类 bug：每个属性的语法只在一处定义，非法值根本进不了级联，回退写法自然生效。

**S2. shorthand 在级联之后展开，驱逐表不全**（B S2，A 2.2 注）。
现状：`shorthandLonghands` 不含 transition/animation/mask/text-wrap/white-space/font-variant/border-image（B: `htmlcss/shorthand.go:108-131`）；reset-only 子属性不重置。
Blink 的做法：在解析期把 shorthand 展开成全部 longhand（含 reset-only），级联只看见 longhand，顺序类和重置类 bug 不会出现。

**S3. 颜色计算值模型**（A 3.2，B S3）。
现状：`currentColor` 和 `light-dark()` 被文本替换；颜色立即夹到 sRGB float。
Blink 的做法：`StyleColor` 保存 currentColor、未解析的颜色函数和 theme 上下文，在使用点再解析（`core/css/style_color.h:60/79/272`，BSD；`computed_style.cc:2220` VisitedDependentColor，LGPL）。
为什么能避免这类 bug：继承属性、:visited、color-scheme 和宽色域都取决于“推迟解析”。

**S4. 字体请求过薄，且字体集合是全局的**（A 3.1，B S4）。
现状：只有单个 family、bool italic 和 weight；注册表按精确 `(family, weight, italic)` 取键；逐字回退走全局链；q-browser 用正则提取 web 字体，只取一个分片。
Blink 的做法：`FontBuilder` 构造 FontDescription（`font_builder.cc`，LGPL）；`CSSFontSelector` + FontFaceCache 按文档管理 @font-face（BSD）；`CSSSegmentedFontFace` 按 unicode-range 拼接分片并决定合成（BSD）；`FontSelectionAlgorithm` 依次按 width→style→weight 选择（BSD）；`FontFallbackList`/`FontFallbackIterator` 对每个字符遍历作者列表（BSD）；`RemoteFontFaceSource` 实现 display 时间线（BSD）。
为什么能避免这类 bug：分片、合成、族回退和文档作用域由各层分别负责。现有 go-text shaping、可变轴和 SmallCaps 能力可以直接复用。

**S5. “0 表示未设置” 的残留**（A 3.3，B S5）。
现状：font-size 0 被当作 14 或 16；`DecorationThickness==0` 被当作 auto；opacity 0 依赖 `HasOpacity` 加 `El.Draw` 里的特判（`htmlcss/el.go:5857-5861`）；`MergeFont` 无法清除字段。
Blink 的做法：用 Length::Auto、keyword 判别式和 FillLayer 的 set flags 区分“未设置”与 0。
改法：在 CSS→widget 边界之前就把 0 与 unset 区分开，不要让 root `Style` 的 merge 约定承担 CSS 语义。

**S6. 背景/遮罩没有统一的层列表；边框不是统一的 painter**（A 3.4，B S8）。
Blink 的做法：`FillLayer` 链（LGPL）+ `PaintFillLayers` + `BackgroundImageGeometry`（BSD）统一处理每层的 image/size/position/repeat/clip/origin/attachment/composite；`BoxBorderPainter`（BSD）统一处理四边各自的宽度/颜色/样式与圆角。
为什么能避免这类 bug：多层、逐层 clip、per-side 加圆角都只是同一路径上的参数，不会再出现 H03、H04、H11 这种分叉路径。

**S7. 元素的绘制分组不完整**（A 3.5）。
现状：outline 和 caret 在 `Box.Draw` 外面单独画；visibility 直接终止整棵子树（`htmlcss/el.go:5866-5906`）。
Blink 的做法：装饰按 applied decoration 集合逐条绘制，paint property tree 管理 effect、transform 和 clip（A/B 均未完整核实 paint property tree）。
改法：先把一个元素的完整绘制内容、effect group 和 hit geometry 定义清楚，再做 blend、backdrop 和 3D。

**S8. 装饰传播是在布局折叠时合并 bool**（B S6）。
Blink 的做法：在样式阶段维护 `AppliedTextDecoration` 向量，每条线自带颜色、样式和粗细（`computed_style.cc:2202-2253`，LGPL），绘制时逐条画（`text_decoration_painter.cc`，BSD）。

**S9. 动画系统写死属性，插值不按类型**（A 3.6，B S7）。
Blink 的做法：每类值一个 InterpolationType（BSD）；过渡用 `CalculateTransitionUpdateForProperty` + `CSSPropertyEquality` 比较**计算值**；变换用 `TransformOperations::Blend`（LGPL）做前缀匹配再分解插值。
为什么能避免这类 bug：新增可动画属性只需注册一个类型，不用再写 `animVal` 特判。

**S10. UA 样式表不是 CSS，环境散落各处**（A 3.7，B S10）。
现状：`uaDeclarations` 是按 tag 的 Go switch（B: `htmlcss/ua.go:244-366`），表达不了 `:link`、`:focus-visible`、`[dir]`；字体、system color 和 scheme 没有统一的 document environment。
改法：按 HTML §Rendering 自写 MIT 版 UA CSS，走现有 tier 0 级联，**不复制 LGPL 的 html.css**。

**S11. 计算值对外暴露读的是指定值**（B S9）。
现状：`ComputedStyle.Property` 返回 raw。
改法：需要从类型化计算值序列化，这也是 WPT `*-computed.html` 能接入的前提。

---

## 5. WPT

本次重新计数。根目录 `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`，统计 `.html/.htm/.xht/.xhtml/.svg`，排除 `support/`、`reference/`、`resources/`、`*-ref*`、`*-notref*`。testharness 判据为引用 `testharness.js`，reftest 判据为含 `rel=match|mismatch`。

两份报告口径不同：A 统计全部文档（含 ref），B 统计排除 ref 后的数量。本表采用 B 的口径重算，数值以本表为准。

| 目录 | 测试文件 | testharness | reftest | parsing/（全为 testharness，animations 除外） |
|---|---:|---:|---:|---:|
| css-fonts | 578 | 177 | 385 | 87 |
| css-font-loading | 36 | 25 | 7 | 0 |
| css-text | 1980 | 379 | 1538 | 96 |
| css-text-decor | 475 | 48 | 339 | 34 |
| css-color | 383 | 72 | 308 | 48 |
| css-color-adjust | 41 | 15 | 25 | 4 |
| css-backgrounds | 970 | 132 | 717 | 74 |
| css-borders | 217 | 84 | 129 | 45 |
| css-images | 547 | 45 | 493 | 25 |
| css-transforms | 933 | 107 | 794 | 28 |
| filter-effects | 399 | 36 | 349 | 15 |
| compositing | 92 | 18 | 60 | 10 |
| css-masking | 563 | 67 | 486 | 29 |
| css-animations | 280 | 131 | 37 | 43（41 testharness） |
| css-transitions | 202 | 128 | 6 | 18 |
| css-easing | 15 | 13 | 0 | 0 |
| css-ui | 1309 | 115 | 962 | 39 |
| css-overflow | 1026 | 249 | 721 | 36 |

更正：B 报的 css-fonts/parsing 93、css-color/parsing 49 偏高，A 的 87、48 正确；A 报的 css-text-decor/parsing 31 偏低，实为 34。

**最便宜的入口（按成本递增）：**

1. **计算值 golden**：已有 `htmlcss/dom_style_test.go` + `widgets/scripts/web/dom-style.mjs`。目前 `PROPS` 只有 32 个属性（`dom-style.mjs:25-34`），`testdata/style` 只有 4 个文件。把 PROPS 扩展到本模块属性，再把 parsing 测试的输入机械地转成 fixture，就能用 Chrome 录制期望值，不需要在 qui 里跑 JS。首批建议 css-fonts/parsing 87、css-color/parsing 48、css-backgrounds/parsing 74、css-text-decor/parsing 34、css-transforms/parsing 28。前提是 S11（从类型化计算值序列化）。
2. **布局 golden**：`htmlcss/testdata/layout` 共 262 个文件（131 对）。适合 `font-size:0`、`text-transform`、`tab-size`、`line-clamp`、`letter-spacing`、object-fit 等影响几何的项。
3. **像素对比**：B 指出的 `widgets/html_golden_test.go` + `capture.mjs` 可以推广到整页截图，用来跑 reftest 的测试页本身。适合 box-shadow、border-radius、radial-gradient、装饰传播。
4. **行为类 testharness**（animations/transitions/font-loading 约 284 个）依赖 WAAPI 和 FontFace。需要先有可控的时钟；当前触发用 `time.Now()`（`htmlcss/anim.go:573`），所以放在后期。

区分要求：移植后的断言记作“移植 WPT 断言”，原文件在测试环境里执行通过才记作 WPT 通过。WPT 文件许可证要逐个看，不能一律当作 BSD。

---

## 6. 合并后的重做顺序

0. **基线**：扩展 dom-style PROPS 和序列化器；导入首批 parsing fixture；冻结 131 对布局 golden 和 allowlist；校正 COVERAGE.md（ch/ex、hwb/lab/oklch/color-mix、inset shadow、background-size/position 都已实现但被列为未做；`font` 不重置 features 被写成特性）。
   **验收**：golden 已录制；allowlist 逐项列出差异；之后每一步只允许 allowlist 缩短。
1. **小而确定的修正（各 S）**：H01 rgb 严格化；H02 font-size 0；H03 background 颜色从最后一层取；M01 阴影默认 currentColor；M02 bolder/lighter 查表 + UA `b,strong{bolder}`；M07 transform-origin；M10 object-fit；M11 mark/focus-visible；M12 `a:link`；M13 cursor none；M14 keyframe easing；L01 opacity 百分比和 0 时的 stacking；L03 oblique。
   **验收**：css-color/parsing 中 rgb 相关用例与 Chrome 一致；新增 `font-size-zero-inline-block` 布局 fixture，差距 ≤1px；每个已确认偏差至少有一条反例 fixture。
2. **解析期校验和 shorthand 展开（S1/S2）**：建立属性语法注册表，在 `parseDeclarationsIn` 阶段拒绝无效声明，shorthand 在解析期展开（含 reset-only，但要遵守 font-palette/synthesis 不重置的例外）。先覆盖颜色、字体、阴影、变换、渐变、transition/animation。
   **验收**：css-color/parsing 48/48、css-fonts/parsing 87/87 的 invalid 子集通过；`color:#333; color:color(display-p3 …)` 回退回归通过；M28/M46 关闭。
3. **类型化计算值和颜色模型（S3/S5/S11）**：保留 currentColor、light-dark 和颜色空间；区分 unset/0/auto/normal/transparent；实现 color()、相对颜色、按空间插值的 color-mix、系统颜色、color-scheme；getComputedStyle 从计算值序列化。
   **验收**：css-color/parsing 全部 computed 用例通过；text-shadow 和 box-shadow 在后代换色时跟随（fixture 加 `box-shadow-currentcolor.html` reftest）。
4. **变换与动画插值（S9）**：先做 transform 的前缀匹配 + 2D 分解插值；再把 `animVal` 改成按类型注册（number/length/color 预乘/shadow/filter）；过渡改为比较计算值；补 reversing、list matching、@starting-style。
   **验收**：spinner fixture 在 25% 时为 rotate(90deg)；css-animations/parsing 41、css-transitions/parsing 18、css-easing 13 的 testharness 断言通过；color/box-shadow 过渡的中间帧与 Chrome 截图在容差内。
5. **字体子系统（S4）**：
   - 5a 完整的 FontDescription（族列表、width、slope、variant-*、variation、synthesis），接通已有的 SmallCaps/Variations；
   - 5b width→style→weight 匹配，结果确定，并加入合成判定；
   - 5c 按作者族列表逐字回退；
   - 5d @font-face 移入 htmlcss 的文档字体集：一族多 face 带 unicode-range 分片，src 回退含 local/tech，font-display 时间线，metric overrides，可卸载；FontFace/FontFaceSet 接上真实状态。
   **验收**：css-fonts/parsing 87/87；matching 子集通过；第一 URL 失败后能用第二 URL、Latin/CJK 分片共存、两个 document 的同名 family 互相隔离；css-font-loading 25 个 testharness 作为阶段目标。
6. **背景层和边框 painter（S6）**：FillLayer 式的多层模型；BoxBorderPainter 式的边框（per-side 加圆角、虚线加圆角、double/groove 等）；完整的 radial gradient、magic corners、repeating radial/conic、image-set、border-image、background-attachment/clip。
   **验收**：css-backgrounds/parsing 74、css-images/parsing 25 通过；H04/H05/H11 和 mixed url+gradient 各有像素 reftest。
7. **文本与装饰（S8）**：applied decoration 向量与块级传播、skip-ink、line-clamp、tab-size、word-break/overflow-wrap 拆分、物理/逻辑 text-align、text-overflow 检查 overflow、跨节点的 capitalize。
   **验收**：css-text/parsing 96 + css-text-decor/parsing 34 通过；line-clamp/tab-size 布局 golden 通过；装饰颜色像素 reftest 通过。
8. **绘制分组与 UI（S7）**：outline 进入 effect group 并支持 style/offset；visibility 允许后代恢复；`appearance:none` 覆盖所有控件；之后做 mix-blend、isolation、backdrop root、3D 渲染上下文。
   **验收**：outline 与 transform/opacity 组合、visible 后代的像素加 hit-test 双重验证；css-transforms/parsing 28 通过。
9. **UA CSS 化与 document environment（S10）**：按 HTML §Rendering 自写 UA CSS；处理 bidi/bdi/bdo、ruby、form scheme、平台字体设置。
   **验收**：html/rendering/non-replaced-elements 中的计算值类测试转为 style golden 后通过；现有测试不回退。

---

## 7. 被否定或降级的结论（后续不要再报）

**否定**
- A 的“named colors/hex 部分、高”：理由只是“未逐项动态验证”，没有具体缺陷。不构成发现。
- A 的“动画事件因 unsupported property 而有偏差、高”：对 width 等属性发 transitionend 与 Chrome 的事件语义一致；问题在于没有插值（H12），不在事件。
- B 的“htmlcss 自身跳过 @font-face”：`htmlcss/css.go:442-443` 会收集 FontFaces。准确的说法是 q-browser 用正则做入口，所以丢失了条件规则。
- B 的 css-fonts/parsing 93、css-color/parsing 49 计数，以及 A 的 css-text-decor/parsing 31 计数：已按 §5 重新计数更正。

**降级**
- A 定“高”、合并后为“低”：font-style oblique、font-optical-sizing、@font-face weight 范围、hsl/lab/gamut、opacity 百分比、pointer-events、white-space/text-wrap/balance、text-transform 大小写、border-radius、clip-path、mask、2D transform 宽松解析、steps、reversing、渐变插值空间、stops 提示。
- A 定“高”、合并后为“中”：text-align、visibility、appearance、outline、`a` 无 href、font-display、src 回退、metrics overrides、FontFace API、字体匹配、font shorthand/reset、color-mix、currentColor、系统颜色、light-dark、tab-size、ruby、bidi、3D、mix-blend-mode、ch/ex。
- B 定“中”、合并后为“低”：`-webkit-text-fill-color`（`background-clip:text` 的专用路径已覆盖常见的渐变文字写法）。
- B 判“完整”、合并后有保留：pointer-events（无效值会变成可命中）、2D transform（无效参数取默认值）、动画事件（依赖缺失的插值）、larger/smaller（缺 `math`）。
- A 的“line-height 与字体 metrics、高”：唯一具体缺口是 face metrics overrides，已并入 M35，不再单列。
