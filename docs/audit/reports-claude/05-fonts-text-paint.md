# 模块 5 审计：字体、文本与绘制属性（fonts / text / paint / animation / UA）

审计者：Claude（独立审计，未参考 docs/audit/reports/）
基线：qui 工作区当前状态；q-browser 当前状态；规范 csswg-drafts@804b7b0、whatwg-html@0e292f4；Chromium@24c111ff。

路径前缀约定（下文所有 `path:line` 均为本次实际打开或 grep 定位过的行）：

- `qui/` = /opt/go_work/src/github.com/qizhanchan/qui
- `qb/` = /opt/go_work/src/github.com/qizhanchan/q-browser
- `blink/` = /opt/cpp_work/chromium/src/third_party/blink/renderer
- `csswg/` = /opt/cpp_work/specs/csswg-drafts（`<module>/Overview.bs`，下文只写模块名 + 行号 + 标题 id）
- `whatwg` = /opt/cpp_work/specs/whatwg-html/source

许可：Blink 文件标注 LGPL（GNU Library GPL 头）或 BSD（Chromium Authors / Apple/Google "Redistribution and use" 头）。建议只借鉴设计与算法，不逐行翻译 LGPL 代码。

---

## 1. 现状概述

### 1.1 值的表示与计算流水线

- 声明在解析期**不做任何属性级校验**：`parseDeclarationsIn` 只切分 `prop: value`、处理 `!important`、视口单位与 `light-dark()` 文本替换，然后整串保存（`qui/htmlcss/css.go:1432-1470`）。
- 级联在字符串 map 上进行：`mergedDeclsRest` 排序后按顺序写入 `map[string]string`，shorthand 通过 `shorthandLonghands` 表驱逐此前的 longhand（`qui/htmlcss/compute.go:772-931`，表见 `qui/htmlcss/shorthand.go:108-131`）；表里只有 background/font/flex/inset/grid/outline/overflow/gap/text-decoration/list-style/border*，**没有** transition、animation、mask、text-wrap、white-space、font-variant、border-image 等。
- `interpret()`（`qui/htmlcss/compute.go:985-1720`）在计算期用 `strings.Contains`/`strings.Fields`/ad-hoc 解析器逐属性读字符串，结果写入扁平的 `ComputedStyle`（`qui/htmlcss/compute.go:19-342`）；大量属性没有字段，渲染时直接读 `cs.raw`（`qui/htmlcss/compute.go:335`，例：`background-clip` `qui/htmlcss/el.go:7470-7472`，`appearance` `qui/htmlcss/apply.go:705`，`isolation` `qui/htmlcss/apply.go:1094`，`caret-color` `qui/htmlcss/edit_view.go:485`）。
- shorthand 在级联之后用 `setIfAbsent` 展开（`qui/htmlcss/shorthand.go:13-50,154-161`）。
- `currentColor` 在声明元素上被文本替换成 `rgba(...)`（`qui/htmlcss/compute.go:1211`，`qui/htmlcss/filters.go:277-301`），之后继承的是已解析的颜色。
- getComputedStyle（q-browser）对大多数属性返回 `cs.raw` 里的**指定值字符串**，未声明时返回初始值表或空串（`qb/internal/js/window.go:529-541`，`qui/htmlcss/extend.go:164-175`）。

### 1.2 字体

- `ComputedStyle` 只有 `FontSize / FontWeight / Italic bool / FontFamily string`（单一族名）+ `LigatureFeatures/FeatureSettings`（`qui/htmlcss/compute.go:48-93`）；`fontFrom` 只把这些和 letter/word-spacing 交给 `qui.Font`（`qui/htmlcss/apply.go:979-989`）。`gfx.Font` 本身支持 `Variations`、`SmallCaps`（`qui/internal/gfx/fontspec.go:23-49`），htmlcss 都没接。
- `font-family` 在**计算期**被解析成“列表中第一个已注册的族”（`qui/htmlcss/compute.go:2510-2542`）；之后所有缺字形的字符走进程级全局回退链（`FontFallbacks` + `AutoFallbacks`，`qui/internal/typeset/font_registry.go:143-247`），不再回到作者的族列表。
- 字体选择：注册表按 `(family, weight, italic)` 精确键（`qui/internal/typeset/font_registry.go:90-95`），找不到时在 map 上遍历取 `|Δweight|` 最小者，斜体不符 +1000（`qui/internal/typeset/font_registry.go:379-430`）。无 stretch 维度、无 oblique、无规范的权重搜索方向，且 map 遍历顺序使并列结果不确定。
- 合成：只对“回退链里的字体”做合成粗体（`qui/internal/typeset/synthetic_bold.go:20-34`）；斜体合成为固定 0.22 斜切（`qui/internal/typeset/text.go:23-25`）。
- Web 字体完全在 q-browser：用正则从样式文本里抠 `@font-face{...}`（`qb/internal/doc/fonts.go:42,67-75`），每个 (family, weight, style) 只选**一个**源（偏好覆盖 'a' 的 unicode-range 段，`qb/internal/doc/fonts.go:189-219,236-237`），以文档作用域别名 `qb-webfont-<scope>-<n>` 注册到进程级注册表（`qb/internal/doc/fonts.go:77-86,126-131`），统一 3 s 阻塞期（`qb/internal/doc/fonts.go:37,133-148`）。`src` 只认 `url()`+`format()`（`qb/internal/doc/fonts.go:303-330`）。JS `FontFace`/`document.fonts` 是“永远 loaded”的桩（`qb/internal/js/prelude_web.js:1561-1604`）。注册表没有卸载 API（`qui/typeset.go:294-355` 仅 Load/Registered）。

### 1.3 文本与装饰

- `text-transform` 每个文本节点独立应用 Go 的 `strings.ToUpper/ToLower` + 仅以空白分词的 capitalize（`qui/htmlcss/shorthand.go:305-333`，调用点 `qui/htmlcss/el.go:4265`）。
- 装饰：`Underline/LineThrough/Overline` 布尔 + 单组 color/style/thickness/offset（`qui/htmlcss/compute.go:94-104,1330-1366`）。传播只发生在 inline 折叠路径、且仅 webCompat 时，祖先与后代的线被 OR 成一个集合并共用一套颜色/样式（`qui/htmlcss/el.go:4234-4247`）。
- `text-wrap` 只识别 balance/nowrap（`qui/htmlcss/compute.go:1381-1389`）；`text-overflow` 只识别 ellipsis，且不检查 overflow（`qui/htmlcss/compute.go:1405-1407`，`qui/htmlcss/apply.go:950-955`）；`tab-size`、`hanging-punctuation`、`text-emphasis`、`unicode-bidi`、`writing-mode`、`text-align-last`、`text-justify`、`line-break`、`white-space-collapse`、`text-spacing-trim`、`text-autospace`、`-webkit-line-clamp` 在 htmlcss 中无任何引用（本次 grep 结果为空）。

### 1.4 颜色与绘制

- 颜色是 `qui.Color` float32 sRGB，夹到 [0,1]（`qui/htmlcss/values.go:85-303`，`qui/htmlcss/color4.go:57-101`）。支持 hex/rgb/hsl/hwb/lab/lch/oklab/oklch/color-mix（sRGB 插值）/light-dark（恒取亮色），不支持 `color()`、相对颜色、系统颜色、`color-scheme`。
- 背景：一个 `Background` 颜色 + 一个 `Gradient` 或 `BackgroundImageURL`（`qui/htmlcss/compute.go:1412-1454`）；几何借用 mask 解析器且只取第一层（`qui/htmlcss/background.go:11-85`，`qui/htmlcss/masking.go:627-731`）；多层仅限 `background` shorthand 中全部为渐变的情况（`qui/htmlcss/background.go:121-151`）。
- 边框：一个统一 `BorderStyle`（double/groove/ridge/inset/outset 退化为 solid，`qui/htmlcss/compute.go:2269-2283`）；per-side 边框忽略圆角（`qui/widgets/box.go:906-958`）；虚线/点线边框丢圆角（`qui/widgets/box.go:851-858`）。
- 阴影：外阴影与内阴影都画在 border box、用统一 radius（`qui/widgets/box.go:776-845`）。
- 滤镜/clip-path/mask 有独立解析器（`qui/htmlcss/filters.go`，`qui/htmlcss/masking.go`）；mix-blend-mode / background-blend-mode 未实现。
- 变换：2D ops 列表，3D 函数取 2D 投影近似（`qui/htmlcss/effects.go:238-379`）；`transform-origin` 只认关键字和百分比（`qui/htmlcss/effects.go:413-452`）。

### 1.5 动画

- 只有 `opacity`、`transform`、`background-color` 逐帧插值（`qui/htmlcss/anim.go:362`）；17 个属性的**指定值字符串**变化触发过渡（`qui/htmlcss/anim.go:366-368,446-451,578-604`），其余属性瞬变，只发 transitionend。
- 变换插值：两端解析成矩阵后逐元素线性插值（`qui/htmlcss/effects.go:58-62`，`qui/htmlcss/anim.go:389-401`）。
- 缓动：cubic-bezier、keywords、steps(start/end)（`qui/htmlcss/anim.go:104-151`）；无 `linear()`、无 jump-none/jump-both。

### 1.6 UA 样式表

- 按 tag 的 Go `switch` 返回声明（`qui/htmlcss/ua.go:244-366`），不是 CSS，没有选择器、伪类或属性选择器能力（链接颜色等靠特判 `qui/htmlcss/compute.go:800-809`）。

---

## 2. 差距表

影响：高＝常见网站可见错误；中＝部分网站/特定组件可见；低＝罕见或细微。改动量：S＝局部函数；M＝跨文件；L＝需要新子系统。

### 2.1 字体（CSS Fonts 4/5、Font Loading 3）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `font-family` 列表与逐字符回退 | css-fonts-4:151 `#font-family-prop`；:4777 `#cluster-matching` | 有偏差：计算期只保留第一个已注册族（`qui/htmlcss/compute.go:2510-2542`），缺字形走全局回退链（`qui/internal/typeset/font_registry.go:220-247`），作者列表中第二、三个族永不参与逐字回退（如 `"Inter", "PingFang SC"` 的中文不会用 PingFang） | `blink/platform/fonts/font_fallback_list.cc:183` FontFallbackList::GetFontData 按族列表逐个取 FontData (BSD) | 高 | L |
| 通用族 (serif/sans-serif/monospace/system-ui/ui-*/emoji/math…) | css-fonts-4:479 `#generic-font-families` | 部分：关键字识别（`qui/htmlcss/compute.go:2678-2686`），映射由宿主注入（`qb/internal/browser/init.go:24-39`）；generic 未注册时终止搜索并返回作者第一个名字 | `blink/core/css/resolver/font_builder.cc:108` SetFamilyDescription (LGPL) | 低 | S |
| `font-weight` 数值 | css-fonts-4:856 `#font-weight-prop` | 部分：未做 [1,1000] 校验，任意数被接受（`qui/htmlcss/compute.go:2448-2461`） | `blink/core/css/resolver/style_builder_converter.cc:1188` ConvertFontWeight (BSD) | 低 | S |
| `bolder` / `lighter` 相对权重表 | css-fonts-4:956 `#relative-weights` | 有偏差：`bolder`→700、`lighter`→300 恒定（`qui/htmlcss/compute.go:2449-2455`）；规范按继承值查表（300→bolder 400，700→bolder 900，400→lighter 100） | `blink/platform/fonts/font_description.cc:153-183` LighterWeight/BolderWeight (BSD-Apple) | 中（配合 UA `b{bolder}` 时为高，见 2.11） | S |
| `font-style: italic/oblique <angle>` | css-fonts-4:1209 `#font-style-prop` | 有偏差：`Italic = Contains("italic")`，`oblique` 被当成 normal（`qui/htmlcss/compute.go:1244-1246`）；无角度 | `blink/core/css/resolver/style_builder_converter.cc:1147` ConvertFontStyle (BSD) | 低 | S |
| `font-width` / `font-stretch` | css-fonts-4:1037 `#font-width-prop` | 缺失：全仓无引用；`gfx.Font` 无该字段（`qui/internal/gfx/fontspec.go:23-49`） | `blink/core/css/resolver/font_builder.cc:134` SetStretch (LGPL) | 中（condensed 字体的网站） | M |
| `font-size` 关键字、`larger/smaller` | css-fonts-4:1385 `#font-size-prop`，:1526 `#absolute-size-mapping` | 基本完整：Chrome 表 + monospace 13px 表（`qui/htmlcss/compute.go:2498-2508`），larger/smaller ×/÷1.2（`qui/htmlcss/compute.go:1174-1181`）与 Blink 一致 | `blink/platform/fonts/font_description.cc:185-191`；`blink/core/css/resolver/style_builder_converter.cc:937-941` (BSD) | 低 | — |
| `font-size: 0` | css-fonts-4:1385 | 有偏差（“0 即未设置”类）：typeset 把 Size≤0 当 14px（`qui/internal/typeset/font_registry.go:144-146`，`qui/internal/typeset/text.go:312-314`），`em` 在字号 0 时按 16px（`qui/htmlcss/values.go:367-372`）。inline-block 去空白的 `font-size:0` 惯用法会出现空白缝（端到端未运行，见 §6） | Blink 允许 0 字号，FontDescription::Size 无此回退（未逐行核实） | 高 | S |
| `font-size-adjust` | css-fonts-4:1604；css-fonts-5:312 | 缺失 | `blink/core/css/resolver/style_builder_converter.cc:994` ConvertFontSizeAdjust (BSD) | 低 | M |
| `font` shorthand：值语法 | css-fonts-4:1828 `#font-prop` | 部分：`small-caps` 被忽略、`font-stretch` 关键字被忽略、`oblique` 映射为 italic（`qui/htmlcss/shorthand.go:198-212`） | 解析期 shorthand 展开（`blink/core/css/parser/css_property_parser.cc:75` ParseValue，BSD） | 中 | S |
| `font` shorthand：reset-only 子属性 | css-fonts-4:1828（"Reset Implicitly" 列表） | 有偏差：只补 line-height/font-weight/font-style 的初始值（`qui/htmlcss/shorthand.go:219-227`）；`font-feature-settings`、`font-variant-*`、`font-kerning`、`font-size-adjust`、`font-variation-settings`、`font-optical-sizing` 均不重置（COVERAGE.md 第 99 行把“不被 font 重置”写成特性，与规范相反） | 同上 | 中 | S |
| `font` shorthand 与 longhand 的级联顺序 | css-cascade（shorthand 等价于同位置 longhand） | 部分：`font` 在驱逐表中（`qui/htmlcss/shorthand.go:117-118`），但只列了 7 个子属性，不含 reset-only 组 | 同上 | 低 | S |
| 系统字体关键字 (`caption`/`menu`/`message-box`/`status-bar`/`-apple-system-body`…) | css-fonts-4:293 `#system-font-family-name-value`，:430 `#system` | 缺失：expandFont 找不到字号即返回（`qui/htmlcss/shorthand.go:195-197`） | `blink/core/layout/layout_theme.cc` SystemFont（未逐行核实） | 低 | S |
| 字体匹配算法（stretch→style→weight 逐步收窄、权重搜索方向） | css-fonts-4:4369 `#font-style-matching` | 有偏差：`|Δweight|` 最小 + 斜体罚分（`qui/internal/typeset/font_registry.go:410-428`）；要 600 而只有 500/700 时规范选 700，这里取决于 map 遍历顺序 | `blink/platform/fonts/font_selection_algorithm.cc:98-160` WeightDistance / IsBetterMatchForRequest (BSD-Apple) | 中 | M |
| 字体合成 (`font-synthesis-weight/style/small-caps/position`) | css-fonts-4:2103 `#font-synthesis-intro`，:2131-2312 | 部分：只为回退链字体合成粗体（`qui/internal/typeset/synthetic_bold.go:20-34`）；主字体缺粗体时不合成（只有 400 的 web 字体上 `<b>` 不加粗——由代码推断）；无 `font-synthesis` 属性 | `blink/core/css/css_segmented_font_face.cc:117-125` SetSyntheticBold/Italic 判定 (BSD-Apple)；`blink/core/css/resolver/font_builder.cc:181` (LGPL) | 中 | M |
| `font-variant-ligatures` | css-fonts-4:5265 | 完整（`qui/htmlcss/compute.go:2770-2808`） | `blink/platform/fonts/shaping/font_features.cc` (BSD) | — | — |
| `font-feature-settings` | css-fonts-4:6786 | 基本完整（`qui/htmlcss/compute.go:2810-2844`）；优先级顺序正确（`qui/htmlcss/compute.go:2756-2764`） | `blink/core/css/resolver/style_builder_converter.cc:683` (BSD) | — | — |
| `font-variant-caps`（small-caps 等） | css-fonts-4:5631 | 缺失：typeset 已支持 `SmallCaps` 合成（`qui/internal/gfx/fontspec.go:40-45`），htmlcss 未接 | `blink/core/css/resolver/font_builder.cc`（SetVariantCaps，未逐行核实） | 中 | S |
| `font-variant-numeric`（tabular-nums 等） | css-fonts-4:5826 | 缺失 | `blink/core/css/resolver/style_builder_converter.cc:1281`；`blink/platform/fonts/shaping/font_features.cc:174-177` (BSD) | 中（仪表盘/表格数字对齐，Tailwind `tabular-nums`） | S |
| `font-variant-position/east-asian/alternates/emoji`、`font-variant` shorthand、`@font-feature-values` | css-fonts-4:5401,6579,6003,8331,6722,6172 | 缺失（全仓无引用） | font_builder.cc 对应 setter（LGPL，未逐行核实） | 低 | M |
| `font-kerning` | css-fonts-4:5102 | 缺失 | 未核实 | 低 | S |
| `font-variation-settings` | css-fonts-4:7483 | 缺失于 htmlcss；typeset 支持 `Variations`（`qui/internal/typeset/text_shaping.go:741-749`） | `blink/core/css/resolver/style_builder_converter.cc:727` (BSD) | 中（可变字体网站） | S |
| `font-optical-sizing` | css-fonts-4:7379 | 部分：typeset 自动 `opsz=Size`（`qui/internal/typeset/text_shaping.go:741-743`），无 `none` 开关 | `blink/core/css/resolver/font_builder.cc:219` (LGPL) | 低 | S |
| `font-palette` / `@font-palette-values` / `font-language-override` | css-fonts-4:7662,7952,7038 | 缺失 | 未核实 | 低 | M |
| `@font-face` 解析 | css-fonts-4:2645 `#font-face-rule` | 部分且在宿主：q-browser 用正则 `(?is)@font-face\s*\{[^{}]*\}` 抠取（`qb/internal/doc/fonts.go:42`），忽略所在 `@media/@supports/@layer` 条件；htmlcss 自身跳过（COVERAGE.md 第 190 行） | `blink/core/css/css_font_face_rule.cc`、`blink/core/css/font_face.cc:115-130` (BSD) | 中 | M |
| `src`：`url()`/`format()`/`tech()`/`local()` 回退列表 | css-fonts-4:2797 `#src-desc`，:2827,:2918,:2960 | 部分：取第一个 format 可识别的 url（`qb/internal/doc/fonts.go:303-330`）；`local()` 与 `tech()` 被无视（不支持的 tech 也会被选中）；下载失败不回退到下一项 | `blink/core/css/local_font_face_source.cc:64` (BSD)；`blink/core/css/css_font_face_src_value.cc` (BSD) | 中 | M |
| `unicode-range` 与复合字体（段） | css-fonts-4:3419，:3494 `#composite-fonts` | 有偏差：同一 (family, weight, style) 只加载**一个**段（偏好覆盖 'a' 的段，`qb/internal/doc/fonts.go:189-219`）；Google Fonts 的 latin-ext/cyrillic/vietnamese 段、CJK 的上百个切片只取其一 | `blink/core/css/css_segmented_font_face.cc:82-135`（FontDataForRangeSet）、`blink/core/css/font_face.cc:100-117` (BSD) | 高（非 ASCII 网站、Google Fonts） | L |
| `@font-face` 的 `font-weight` 范围 / `font-style` / `font-width` 描述符 | css-fonts-4:3198 `#font-prop-desc`，:3392 | 部分：权重范围展开为整百注册（`qb/internal/doc/fonts.go:264-301`）；oblique 视为 italic（:233）；font-stretch 描述符忽略 | `blink/core/css/font_face.cc`（未逐行核实） | 低 | S |
| `font-display` 与字体显示时间线 | css-fonts-4:2569 `#font-display-timeline`，:3892 | 有偏差：所有字体统一最多阻塞 3 s，之后 swap（`qb/internal/doc/fonts.go:37,133-188`）；swap/optional/fallback 语义不存在 | `blink/core/css/remote_font_face_source.cc:88-130` ComputePeriod (BSD) | 中（首屏时间） | M |
| `size-adjust`/`ascent-override`/`descent-override`/`line-gap-override` | css-fonts-5:672 `#size-adjust-desc`；css-fonts-4:4135 | 缺失（`parseFontFace` 不读，`qb/internal/doc/fonts.go:221-249`） | `blink/core/css/font_face.cc:130,233` (BSD) | 中（Next.js `next/font` 回退字体大量使用） | M |
| 文档作用域字体集 | css-font-loading-3:1131 `#document-font-face-set` | 部分：用别名隔离（`qb/internal/doc/fonts.go:77-86`），但注册表进程级且不可卸载（`qui/typeset.go:294-355`），导航累积 | `blink/core/css/css_font_selector.cc:166` + FontFaceCache (BSD-Apple) | 中（内存） | M |
| CSS Font Loading API（FontFace/FontFaceSet） | css-font-loading-3:77 `#fontface-interface`，:517 | 有偏差：桩实现，`new FontFace(...).load()`/`document.fonts.add()` 不注册字体，状态恒 loaded（`qb/internal/js/prelude_web.js:1561-1604`） | `blink/core/css/font_face_set_document.cc:57` (BSD)、`blink/core/css/font_face.cc` (BSD) | 中（图标字体/JS 加载字体） | M |

### 2.2 文本（CSS Text 3/4、Overflow 4 的省略）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `text-transform: uppercase/lowercase` | css-text-3:598 `#text-transform-property` | 有偏差：Go `strings.ToUpper` 不做完整大小写映射（ß→SS）且不感知语言（土耳其 i）（`qui/htmlcss/shorthand.go:305-315`） | `blink/core/style/computed_style.cc:1992-2003` 经 CaseMap+locale (LGPL) | 低 | S |
| `text-transform: capitalize` | 同上 | 有偏差：仅按空白分词，且每个文本节点从“词首”重新开始（`qui/htmlcss/shorthand.go:317-333`，调用点 `qui/htmlcss/el.go:4265`）：`foo<b>bar</b>` → “FooBar” | `blink/core/style/computed_style.cc:1978-1991` 传入 previous_character + ToTitle (LGPL) | 中 | S |
| `text-transform: full-width/full-size-kana` | css-text-4:600；css-text-3:7968 `#small-kana` | 缺失 | `blink/core/style/computed_style.cc:2005` 起 (LGPL) | 低 | S |
| `white-space` / `white-space-collapse` / `text-wrap-mode` | css-text-4:1456，:4224 | 部分：normal/nowrap/pre/pre-wrap/pre-line（`qui/htmlcss/compute.go:1367-1380`）；`break-spaces`、`white-space-collapse` 缺失；`text-wrap` 与 `white-space` 不按级联顺序竞争 `text-wrap-mode`（两者都不在驱逐表，`qui/htmlcss/shorthand.go:108-131`，`qui/htmlcss/compute.go:1381-1389`） | Blink 解析期展开 longhand（BSD） | 低 | S |
| `tab-size` | css-text-3:2912 | 缺失：typeset 有 `TabInterval`（`qui/internal/typeset/inline.go:269-295`），htmlcss 未接 | `blink/core/style/computed_style.h:3556` SetTabSize (LGPL) | 低 | S |
| `text-wrap-style: balance` | css-text-4:5550 | 部分：支持（`qui/internal/typeset/inline.go:125-127,742`），但 `text-wrap` 用 `Contains` 判定（`qui/htmlcss/compute.go:1381-1384`） | `blink/core/layout/inline/paragraph_line_breaker.cc:145` (BSD) | 低 | — |
| `text-wrap-style: pretty/stable` | css-text-4:5550 | 缺失 | `blink/core/layout/inline/score_line_breaker.cc:55` (BSD) | 低 | M |
| `word-break` / `overflow-wrap` / `line-break` | css-text-3:3381,4642,3804 | 部分：三者折叠为一个 `BreakWord` 布尔，break-all≈break-word，keep-all=normal（`qui/htmlcss/compute.go:1391-1404`）；`anywhere` 不影响 min-content；`line-break` 缺失 | 未逐行核实（LineBreaker） | 中（CJK keep-all、长串） | M |
| `hyphens` | css-text-3:4272 | 部分：只识别 auto（`qui/htmlcss/compute.go:1082-1086`） | 未核实 | 低 | — |
| `letter-spacing` / `word-spacing` | css-text-3:6173,5983 | 基本完整（`qui/htmlcss/compute.go:1302-1315`）；接受无单位数作 px（`qui/htmlcss/values.go:383-385`） | 未逐行核实 | 低 | S |
| `text-align` / `text-align-last` / `text-justify` | css-text-3:5103,5432,5526 | 部分：text-align 有（`qui/htmlcss/compute.go:1288-1296`）；`-last`、`text-justify`、`match-parent` 缺失 | 未核实 | 低 | S |
| `text-indent` | css-text-3:6740 | 部分：仅长度（`qui/htmlcss/compute.go:1325-1329`），无 `hanging`/`each-line` | 未核实 | 低 | S |
| `hanging-punctuation` | css-text-3:7033 | 缺失 | 未核实 | 低 | M |
| `text-spacing-trim` / `text-autospace` | css-text-4:10768,10497 | 缺失 | 未核实 | 低（CJK 排版） | M |
| `text-overflow` | css-overflow-4:292 `#text-overflow` | 部分：仅 ellipsis，单行且需 nowrap（`qui/htmlcss/apply.go:950-955`）；不检查 `overflow` 是否非 visible；无字符串值/双值 | `blink/core/layout/inline/line_truncator.cc:219` (BSD) | 中 | S |
| `-webkit-line-clamp` / `line-clamp` | css-overflow-4:771 `#block-ellipsis`，:1419 `#max-lines` | 缺失（无引用） | `blink/core/layout/block_layout_algorithm.cc:282` line_clamp_data_ (BSD) | 高（卡片/新闻列表截断） | M |
| `direction` / `unicode-bidi` / `writing-mode` / `text-orientation` | css-writing-modes（不在本模块规范清单内，仅列现状） | 部分：`direction` 与 `dir` 属性（`qui/htmlcss/compute.go:1007-1016`）；`unicode-bidi`、`writing-mode` 缺失（COVERAGE 声明不支持） | 未核实 | 中（RTL 混排、竖排） | L |

### 2.3 文本装饰（CSS Text Decoration 3/4）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `text-decoration-line` 解析 | css-text-decor-4:196 | 有偏差：`Contains("none")`/`Contains("underline")` 子串匹配（`qui/htmlcss/compute.go:1330-1343`），无效值不被拒绝；`blink`/`spelling-error` 等未识别 | `blink/core/css/parser/css_property_parser.cc:75` (BSD) | 低 | S |
| 装饰传播（decorating box） | css-text-decor-3:76 `#line-decoration` | 有偏差：只在 inline 折叠、webCompat 下传播（`qui/htmlcss/el.go:4234-4247`）；块级后代不继承装饰；祖先与后代的线被合并为一组，共用后代的颜色/样式；祖先未显式设 decoration-color 时用**后代**文字色画祖先的线（`<a style="color:blue;text-decoration:underline"><span style="color:red">`→ 下划线变红） | `blink/core/style/computed_style.cc:2202-2224,2253` AppliedTextDecoration 向量，每条线自带颜色/样式/粗细 (LGPL) | 中 | M |
| `text-decoration-style` | css-text-decor-4:281 | 部分：wavy 用折线近似（COVERAGE 第 93 行；`qui/internal/typeset/text.go:98,710`） | `blink/core/paint/decoration_line_painter.cc:444` (BSD) | 低 | S |
| `text-decoration-color` | css-text-decor-4:305 | 基本完整，但 currentColor 提前解析（见 §3 S3） | 同上 | 低 | S |
| `text-decoration-thickness` | css-text-decor-4:325 | 部分：`0` 与 auto 同义（字段 0=auto，`qui/htmlcss/compute.go:102,1353-1360`）；from-font 当 auto；百分比相对 1em（规范亦如此） | 未逐行核实 | 低 | S |
| `text-underline-offset` | css-text-decor-4:669 | 部分：长度（`qui/htmlcss/compute.go:1361-1366`），被当作继承属性复制（`qui/htmlcss/compute.go:1041`，规范为继承——正确） | 未核实 | 低 | — |
| `text-underline-position` | css-text-decor-4:521 | 缺失 | 未核实 | 低 | S |
| `text-decoration-skip-ink` | css-text-decor-4:976 `#text-decoration-skipping` | 缺失（全仓无 skip-ink 引用）；Chrome 默认 auto（下划线避让降部） | `blink/core/paint/text_decoration_info.cc:224` 起 (BSD) | 中（所有带下划线链接的视觉差） | M |
| `text-shadow` | css-text-decor-4:2037 | 部分：多层/模糊有（`qui/htmlcss/filters.go:239-275`）；默认/currentColor 在声明元素上解析后继承（`qui/htmlcss/compute.go:1068,1490-1492`），后代换色时阴影颜色不跟随 | 阴影色为 StyleColor（`blink/core/style/shadow_data.h:49`，LGPL；默认 currentColor `blink/core/css/resolver/style_builder_converter.cc:2742`，BSD） | 中 | S |
| `text-emphasis-*` | css-text-decor-4:1344-1634 | 缺失 | `blink/core/paint/text_painter.cc:408,509` (BSD) | 低（CJK） | M |
| `-webkit-text-fill-color` / `-webkit-text-stroke` | 无标准（compat） | 缺失（无引用）；`background-clip:text` 有专门路径（`qui/htmlcss/el.go:7470-7472`） | 未核实 | 中（渐变文字惯用法依赖 fill-color:transparent；实际效果未核实） | S |

### 2.4 颜色（CSS Color 4/5、Color Adjust 1）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| hex / 命名色 / transparent | css-color-4:1586 `#named-colors` | 完整（`qui/htmlcss/values.go:14-82,218-253`） | — | — | — |
| `rgb()`/`rgba()` 语法与无效值 | css-color-4:1004 `#color-syntax` | 有偏差：取第一个 `)`（嵌套 calc 失败），**无法解析的分量按 0 计且仍返回 ok**（`qui/htmlcss/values.go:255-293`）。例：`rgb(from var(--c) r g b / .1)` 得到不透明黑色而非被丢弃 | `blink/core/css/properties/css_color_function_parser.cc:170` (BSD) | 高（相对颜色语法的站点出现黑块） | S |
| `hsl()` | css-color-4 `#the-hsl-notation`（hsl 小节，未取 id） | 部分：色相只认 deg 且被截断为整数（`qui/htmlcss/values.go:144-158`）；`turn/rad` 不支持 | 同上 | 低 | S |
| `hwb()`/`lab()`/`lch()`/`oklab()`/`oklch()` | css-color-4:3211,3431,3619 | 部分：已实现但按 sRGB 逐通道夹取（`qui/htmlcss/color4.go:57-101`），不做 CSS 色域映射；`none` 按 0 | `blink/platform/graphics/color.cc`（BSD-Apple） | 低 | S |
| `color()` 函数（srgb/display-p3/rec2020/xyz…） | css-color-4:3867 `#color-function` | 缺失：`parseColor4` 的 default 分支返回 false（`qui/htmlcss/color4.go:93-95`） | 同上 (BSD) | 中 | M |
| 相对颜色语法 `rgb(from …)` 等 | css-color-5:973 `#relative-colors` | 缺失且误解析（见上行 rgb） | `blink/core/css/css_relative_color_value.cc` (BSD) | 高 | M |
| `color-mix()` | css-color-5:121,233 | 有偏差：无论 `in <space>` 写什么都在 sRGB 中插值；色相插值方法被忽略（`qui/htmlcss/color4.go:221-275`） | `blink/core/css/properties/css_parsing_utils.cc:2157` (BSD)；`blink/platform/graphics/color.cc:301` FromColorMix (BSD-Apple) | 中（Tailwind v4 大量用 `in oklab`） | S |
| `light-dark()` | css-color-5:2841 | 有偏差：解析期文本替换为亮色分支（`qui/htmlcss/color4.go:18-38`，`qui/htmlcss/css.go:1461-1463`），与 `color-scheme`/`prefers-color-scheme` 无关 | `blink/core/css/properties/css_parsing_utils.cc:890` ConsumeLightDark (BSD) | 中 | M |
| `currentColor` 计算值 | css-color-4:2154 `#currentcolor-color` | 有偏差：在声明元素上文本替换（`qui/htmlcss/filters.go:277-301`，`qui/htmlcss/compute.go:1211`），继承属性中的 currentColor 不随后代 `color` 变化 | `blink/core/css/style_color.h:272` IsCurrentColor (BSD) | 中 | M |
| 系统颜色（Canvas/CanvasText/LinkText/ButtonFace/Field/GrayText/Highlight/Mark/AccentColor…） | css-color-4:1954 `#css-system-colors` | 缺失（全仓无 canvastext 等引用；`mark` UA 规则依赖 Mark/MarkText） | `blink/core/layout/layout_theme.cc:642` DefaultSystemColor (LGPL) | 中 | S |
| `color-scheme` | css-color-adjust-1:250 `#color-scheme-prop` | 缺失 | `blink/core/css/resolver/style_builder_converter.cc:3887` ExtractColorSchemes (BSD) | 中（暗色站点的表单控件/滚动条） | M |
| `forced-color-adjust` / `print-color-adjust` | css-color-adjust-1:721,835 | 缺失（媒体查询只做 forced-colors 判定，`qui/htmlcss/media.go:175,230`） | 未核实 | 低 | S |
| `opacity` 百分比 | css-color-4:667 `#transparency` | 有偏差：`opacity: 50%` 被丢弃（`parseFloat` 不认 %，`qui/htmlcss/effects.go:225-232`，`qui/htmlcss/values.go:798-804`） | 未逐行核实 | 低 | S |
| 解析期无效即丢弃（回退链 `color:#333; color: color(display-p3 …)`） | css-syntax / css-cascade（声明无效即忽略） | 有偏差：无效声明照样参与级联并覆盖前面的有效声明，最后在计算期解析失败回落为**继承值**（`qui/htmlcss/css.go:1432-1470`，`qui/htmlcss/compute.go:1203-1209`） | `blink/core/css/parser/css_property_parser.cc:75-134` (BSD) | 高 | L |

### 2.5 背景与边框（CSS Backgrounds 3/4）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `background` shorthand 中的颜色 | css-backgrounds-3:1600 `#background` | 有偏差：只尝试整值或**第一个字段**解析颜色（`qui/htmlcss/compute.go:1415-1428`）；`background: url(a.png) #f5f5f5 no-repeat` 颜色丢失变透明 | `blink/core/paint/box_painter_base.cc:58` PaintFillLayers (BSD) | 高 | S |
| 多层背景（`background-image` 列表、混合 url+gradient） | css-backgrounds-3:141 `#layering` | 部分：只有 shorthand 中“全是渐变”的多层（`qui/htmlcss/background.go:121-151`）；`background-image: url(), linear-gradient()` 只取第一层 | 同上 (BSD) | 高 | L |
| `background-size/position/repeat` | css-backgrounds-3:1114,717,399 | 部分：借 mask 解析器、仅第一层（`qui/htmlcss/background.go:62-84`）；`space`/`round` 当 repeat（`qui/htmlcss/masking.go:733-744`）；`background-position-x/y` 长手、四值语法未核实 | `blink/core/paint/background_image_geometry.cc:407` (BSD) | 中 | M |
| `background-clip` | css-backgrounds-3:924 | 有偏差：只识别 `text`（`qui/htmlcss/el.go:7470-7472`）；padding-box/content-box 对背景色无效（多渐变层除外，`qui/htmlcss/background.go:139-143`） | 同上 | 中 | S |
| `background-origin` | css-backgrounds-3:1030 | 部分：仅第一层（经 mask spec，`qui/htmlcss/background.go:73-76`） | 同上 | 低 | S |
| `background-attachment: fixed/local` | css-backgrounds-3:578 | 缺失（无引用） | 同上 | 中（视差/固定背景） | M |
| `background-blend-mode` | compositing-1:372 | 缺失 | 未核实 | 低 | M |
| `border-style` double/groove/ridge/inset/outset | css-backgrounds-3:1929 | 有偏差：退化为 solid（`qui/htmlcss/compute.go:2266-2283`）；四边只有一个 style | `blink/core/paint/box_border_painter.cc:1254` (BSD) | 低 | M |
| per-side 边框 + 圆角 | css-backgrounds-3:2427 `#corner-shaping` | 有偏差：per-side 边框画成直角（`qui/widgets/box.go:906-907`），背景却按圆角裁剪；`border:1px solid; border-top:0; border-radius:8px` 显示错误 | 同上 (BSD) | 高 | M |
| 虚线/点线边框 + 圆角 | 同上 | 有偏差：丢圆角（`qui/widgets/box.go:851-858`） | 同上 | 中 | M |
| `border-width` 关键字 | css-backgrounds-3:2072 | 完整（thin/medium/thick，`qui/htmlcss/compute.go:2244-2250`） | — | — | — |
| `border-radius` 百分比、椭圆、重叠缩放 | css-backgrounds-3:2270,2602 `#corner-overlap` | 基本完整：相对/椭圆路径（`qui/htmlcss/masking.go:26-104`），px 路径的重叠缩放（`qui/internal/gfx/path.go:185-210`）；内圆角用统一 inset 近似（`qui/htmlcss/masking.go:89-92`） | `blink/platform/geometry/float_rounded_rect.cc:289` ConstrainRadii (BSD-Adobe) | 低 | S |
| `border-image-*` | css-backgrounds-3:2687-3271 | 缺失（无引用） | `blink/core/paint/nine_piece_image_painter.cc:180` (BSD) | 中 | M |
| `box-shadow` 默认颜色 | css-backgrounds-3:3345，:3451 | 有偏差：无颜色时用 rgba(0,0,0,.35) 而非 currentColor（`qui/htmlcss/effects.go:213-215`） | `blink/core/css/resolver/style_builder_converter.cc:2742` (BSD) | 中（`box-shadow:0 0 0 2px` 焦点环） | S |
| `box-shadow` inset 几何 | css-backgrounds-3:3345 | 部分：已绘制（COVERAGE“inset ignored”已过时），但以 border box 而非 padding box 为基准，圆角统一（`qui/widgets/box.go:837-845`） | `blink/core/paint/box_painter_base.cc:384` PaintInsetBoxShadow (BSD) | 低 | S |
| `box-shadow` 外阴影 + per-corner 圆角 | 同上 | 部分：阴影本身用统一 radius，仅裁剪用路径（`qui/widgets/box.go:776-801`） | `blink/core/paint/box_painter_base.cc:281` (BSD) | 低 | S |
| 根元素/body 背景传播到画布 | css-backgrounds-4:1963 `#root-background`，:1984 `#body-background` | 未核实（不在本次读到的代码中） | 未核实 | 中 | — |

### 2.6 图像与渐变（CSS Images 3/4）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `linear-gradient` 角度/方向 | css-images-3:320 `#linear-gradients` | 部分：渐变线长度公式正确（`qui/htmlcss/effects.go:134-143`）；`to top right` 等角落用固定 45° 倍数（`qui/htmlcss/effects.go:636-649`），规范要求随宽高比的“magic corners” | `blink/core/css/css_gradient_value.cc:1413-1433` (BSD-Apple) | 中（非方形盒子的对角渐变） | S |
| `radial-gradient` 形状/尺寸/位置 | css-images-3:487 `#radial-gradients` | 有偏差：前缀被丢弃，永远画半对角线为半径的**圆**（`qui/htmlcss/effects.go:107-121,551-578`）；默认应为 ellipse farthest-corner，`at` 位置、`closest-side` 等全无 | `blink/core/css/css_gradient_value.cc:1792,1986` (BSD-Apple) | 高（光晕、按钮高光常用） | M |
| `conic-gradient` | css-images-4:1052 `#gradients` | 部分：from/at 有（`qui/htmlcss/effects.go:509-549`） | 同上 | 低 | — |
| `repeating-*-gradient` | css-images-3:768 | 部分：只有 repeating-linear（`qui/htmlcss/effects.go:489-494`）；radial/conic 无 | 同上 | 低 | S |
| 颜色停止修正与插值提示 | css-images-3:1059 `#color-stop-fixup`，:940 | 部分：双位置/修正在 `gradientStopsAt`（`qui/htmlcss/effects.go:771`）；插值提示（裸百分比）被当作无效停止跳过（`qui/htmlcss/effects.go:597-600`）；停止位置的 em 固定按 16px（`qui/htmlcss/effects.go:793`） | 同上 | 低 | S |
| 渐变颜色插值空间 `in <colorspace>`、默认（非遗留色用 oklab） | css-images-4:1178 `#color-interpolation`；css-color-4:5342 | 有偏差：恒为预乘 sRGB（`qui/internal/gfx/shader.go:167-195`，预乘正确） | `blink/platform/graphics/color.cc:583` InterpolateColors (BSD-Apple) | 低 | S |
| `image-set()` | css-images-4:187 | 缺失（无引用） | `blink/core/css/css_image_set_value.cc:44` (BSD) | 中（响应式背景图） | S |
| `cross-fade()`/`element()`/`image()` | css-images-4:436,393 | 缺失 | 未核实 | 低 | M |
| `image-rendering` | css-images-3:1813 | 缺失（无引用） | 未核实 | 低 | S |
| `object-fit`/`object-position` | css-images-3:1474,1576 | 部分（模块 3 范围；`qui/htmlcss/svgimage.go:84` 读 object-position） | — | — | — |

### 2.7 效果：opacity / filter / 合成 / 裁剪 / 遮罩

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `filter` 函数列表 | filter-effects-1:310 `#FilterProperty`，:368 | 基本完整（`qui/htmlcss/filters.go:23-137`）；`drop-shadow` 默认色为 50% 黑而非 currentColor（`qui/htmlcss/filters.go:85-88`）；`url()` SVG 滤镜缺失 | `blink/core/paint/filter_effect_builder.cc:378` (BSD) | 低 | S |
| `backdrop-filter` | filter-effects-2:44 | 部分（COVERAGE 第 130 行；`qui/htmlcss/compute.go:1485-1489`） | 未核实 | 低 | — |
| `mix-blend-mode` | compositing-1:124 | 缺失（COVERAGE 声明不支持） | `blink/core/paint/paint_property_tree_builder.cc:1950` (BSD) | 中 | M |
| `isolation` | compositing-1:334 | 部分：只影响层叠上下文判定（`qui/htmlcss/apply.go:1094`） | 同上 | 低 | — |
| `clip-path` 基本形状/几何盒 | css-masking-1:327 `#the-clip-path` | 基本完整（`qui/htmlcss/masking.go:291-515`）；`url()` 缺失 | `blink/core/paint/clip_path_clipper.cc:115` (BSD) | 低 | S |
| `mask-*` | css-masking-1:842-1405 | 部分：只第一层（`qui/htmlcss/masking.go:652,698`）；`mask-composite`/`mask-clip` 被吞掉；luminance 近似 | `blink/core/paint/css_mask_painter.cc:44` (BSD) | 低 | M |
| `mask-border-*` | css-masking-1:1502-1709 | 缺失 | 未核实 | 低 | M |
| 旧 `clip: rect()` | css-masking-1:1899 `#clip-property` | 完整（`qui/htmlcss/compute.go:1508-1514`） | — | — | — |

### 2.8 变换（CSS Transforms 1/2）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| 2D 变换函数 | css-transforms-1:900 `#transform-functions` | 完整（`qui/htmlcss/effects.go:238-379`） | `blink/core/css/resolver/style_builder_converter.cc:3314` (BSD) | — | — |
| 3D 函数 / `perspective` / `transform-style` / `backface-visibility` | css-transforms-2:201,241,797,924 | 有偏差：rotateX/Y 投影为缩放，matrix3d 取 2D 部分，perspective 视为单位变换（`qui/htmlcss/effects.go:278-301,339-344`）；属性全缺 | `blink/platform/transforms/transform_operations.cc` (LGPL) | 中（卡片翻转、3D 轮播） | L |
| `transform-origin` | css-transforms-1:416 | 有偏差：只认关键字/百分比，长度被忽略；按位置而非关键字轴向解释（单独 `top` 得到 x=0,y=50%）（`qui/htmlcss/effects.go:413-452`）；无 z 分量 | `blink/core/css/resolver/style_builder_converter.cc:3321` (BSD) | 中 | S |
| 独立变换属性 `translate/rotate/scale` | css-transforms-2:606 `#individual-transforms` | 部分：顺序正确（`qui/htmlcss/effects.go:381-411`）；`rotate: <axis> <angle>` 只取角度当 z 轴 | 未核实 | 低 | S |
| `transform-box` | css-transforms-1:463 | 缺失 | 未核实 | 低 | S |
| 变换插值（函数列表逐项 / 矩阵分解） | css-transforms-1:1014 `#interpolation-of-transforms`，:1213 `#interpolation-of-2d-matrices` | 有偏差：两端矩阵逐元素线性插值（`qui/htmlcss/effects.go:58-62`，`qui/htmlcss/anim.go:389-401`）。`@keyframes spin{to{transform:rotate(360deg)}}` 两端矩阵均为单位阵 → 不旋转；`rotate(0)→rotate(180deg)` 中途塌缩为零矩阵（端到端未运行，见 §6） | `blink/platform/transforms/transform_operations.cc:182-215` Blend：匹配前缀逐函数插值，剩余用矩阵分解插值 (LGPL) | 高（加载转圈动画极常见） | M |

### 2.9 UI 属性（CSS UI 4 等）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `outline` / `outline-width/color` | css-ui-4:365,472,555 | 部分：一圈实线（`qui/htmlcss/compute.go:1751-1793`） | `blink/core/paint/outline_painter.cc:998` (BSD) | 低 | S |
| `outline-style`（dashed/dotted/double/auto） | css-ui-4:501 | 缺失：只用于判断 none（同上） | 同上 | 低 | S |
| `outline-offset` | css-ui-4:611 | 缺失（无引用） | 同上 | 中（焦点环设计常用） | S |
| `visibility` 继承与后代 `visible` | css-display（不在清单，仅列现状） | 有偏差：`Hidden` 不继承（未在 `qui/htmlcss/compute.go:1018-1069` 复制），绘制时整子树跳过，后代 `visibility:visible` 无效（COVERAGE 第 151 行）；getComputedStyle 对后代报 visible（`qb/internal/js/window.go:474-478`） | 未核实 | 低 | S |
| `cursor` | css-ui-4:872 `#pointer-interaction` | 有偏差：`none` 当 default 箭头；grab/move/not-allowed/wait/help 等退化为箭头（`qui/htmlcss/compute.go:2402-2436`）；`url()` 跳过 | `blink/core/input/event_handler.cc:820-821` NoneCursor (BSD-Apple) | 中 | S |
| `pointer-events` | css-ui-4:2465 | 完整（none/auto；`qui/htmlcss/compute.go:1137-1147`） | — | — | — |
| `user-select` | css-ui-4:2200 | 基本完整（`qui/htmlcss/compute.go:1148-1158`） | — | — | — |
| `accent-color` | css-ui-4:2718 | 完整（`qui/htmlcss/compute.go:1213-1220`） | — | — | — |
| `caret-color` | css-ui-4:1363 | 部分：只读元素自身声明（不继承，`qui/htmlcss/edit_view.go:485`） | 未核实 | 低 | S |
| `appearance` | css-ui-4:2866 | 部分：只识别 none（`qui/htmlcss/apply.go:705`） | 未核实 | 低 | S |
| `scrollbar-color` / `scrollbar-width` | css-scrollbars（不在清单） | 部分：color 完整，width 只有 none（`qui/htmlcss/compute.go:1221-1238`） | 未核实 | 低 | S |

### 2.10 动画与过渡（CSS Animations 1、Transitions 1、Easing 1）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| 可动画属性集合 | css-transitions-1:149 `#transitions`；各属性 Animation type 行 | 有偏差：仅 opacity/transform/background-color（`qui/htmlcss/anim.go:362`）；color、border-color、box-shadow、width/height、top/left、filter、clip-path、background-position、stroke-* 等全部瞬变 | `blink/core/animation/` 下约 60 个 `css_*_interpolation_type.cc`（如 css_color_interpolation_type.cc、css_shadow_list_interpolation_type.cc，BSD） | 高 | L |
| 过渡触发（before/after-change 计算值比较） | css-transitions-1:547 `#starting` | 有偏差：比较固定 17 个属性的**指定值字符串**（`qui/htmlcss/anim.go:366-368,446-451,580-604`）；`background: red`→`background: blue` 不触发（只看 background-color 键）；经继承/var 引起的变化不触发 | `blink/core/animation/css/css_animations.cc:3047` CalculateTransitionUpdateForProperty + `blink/core/css/css_property_equality.cc:233` (BSD) | 中 | M |
| `transition` shorthand 与 longhand 的级联 | css-transitions-1:505 | 有偏差：transition/animation 不在驱逐表（`qui/htmlcss/shorthand.go:108-131`），`transition-duration` 写在 `transition` 之前也会胜出（`qui/htmlcss/anim.go:217-262`） | 解析期展开 (BSD) | 低 | S |
| 反向过渡缩短 (reversing) | css-transitions-1:1106 `#reversing` | 未核实：从当前值起步（`qui/htmlcss/anim.go:596-599`），未见缩短系数 | `blink/core/animation/css/css_animations.cc`（未逐行核实） | 低 | S |
| `transition-behavior: allow-discrete`、`@starting-style` | css-transitions-2（不在清单） | 缺失（`@starting-style` 被丢弃，`qui/htmlcss/css.go:440-441`） | 未核实 | 中（dialog/popover 入场动画） | M |
| `@keyframes` 解析 | css-animations-1:196 `#keyframes` | 部分：from/to/百分比（`qui/htmlcss/anim.go:33-75`）；关键帧内 `animation-timing-function` 被忽略；`!important` 未排除 | `blink/core/animation/css/css_keyframe_effect_model.cc`（未逐行核实） | 中 | S |
| `animation-*` longhand 与 shorthand | css-animations-1:460-802 | 基本完整（`qui/htmlcss/anim.go:280-355`）；`animation-composition`/`animation-timeline` 缺失 | `blink/core/animation/css/css_animations.cc` (BSD) | 低 | S |
| 缓动：cubic-bezier / steps / linear() | css-easing-1:138,146,250 | 部分：steps 只识别 start/end（`qui/htmlcss/anim.go:140-151`），无 jump-none/jump-both；`linear()` 缺失；无效 cubic-bezier 回落为 ease 而非拒绝 | `blink/platform/animation/timing_function.cc:17` 起 (BSD) | 低 | S |
| 颜色插值 | css-color-4:5207 `#interpolation` | 有偏差：非预乘 sRGB 逐通道（`qui/htmlcss/anim.go:392-393`），透明→色会经过暗色 | `blink/platform/graphics/color.cc:583` (BSD-Apple) | 低 | S |
| 事件 | css-animations-1:848；css-transitions-1:1257 | 基本完整（`qui/htmlcss/anim.go:541-556`） | — | — | — |

### 2.11 UA 样式表（whatwg Rendering）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `b, strong { font-weight: bolder }` | whatwg:154812 “Phrasing content”（:154817） | 有偏差：`bold`（`qui/htmlcss/ua.go:275-276`），加上 bolder 自身常量化 → 细体正文（300）里的 `<strong>` 变 700（Chrome 400），粗体中的 `<b>` 不变 900 | `blink/core/html/resources/html.css:1666-1668` (LGPL) | 中 | S |
| `mark { background: yellow/Mark; color: black/MarkText }` | whatwg:154836 | 缺失（`mark` 无 UA 声明，`qui/htmlcss/ua.go:244-366`） | `blink/core/html/resources/html.css:1686-1689` (LGPL) | 中 | S |
| `hr` inset 1px 灰边、auto 侧边距 | whatwg “The hr element”（未取行号） | 有偏差：仅 margin（`qui/htmlcss/ua.go:330-331`），线由 `widgets.Rule` 画 | `blink/core/html/resources/html.css:129-139` (LGPL) | 低 | S |
| `:focus-visible { outline: auto 1px -webkit-focus-ring-color }` | whatwg Rendering（focus 部分，未取行号） | 缺失：只有原生控件自绘焦点环 | `blink/core/html/resources/html.css:1719-1721` (LGPL) | 中（键盘可达性视觉） | S |
| `fieldset` groove 边框 | whatwg “The fieldset and legend elements” | 有偏差：2px solid #c0c0c0（`qui/htmlcss/ua.go:325-328`） | html.css (LGPL) | 低 | S |
| `rt`/`ruby`、`q::before/after` quotes、`bdo`/`[dir]` unicode-bidi、`dialog` UA 盒样式 | whatwg Rendering 相应小节 | 缺失或未核实（`qui/htmlcss/ua.go` 无对应 case；dialog 仅 display，`qui/htmlcss/compute.go:811-815`） | `blink/core/html/resources/html.css:1877,1953-2010` (LGPL) | 低 | S |
| 表单控件字体 `-webkit-small-control` | 未核实 | 部分：硬编码 13.3333px + Arial（`qui/htmlcss/ua.go:246-254,342-354`） | html.css (LGPL) | 低 | — |
| UA 表达方式 | — | 结构差异：Go switch，非 CSS（见 §3 S10） | html.css 作为 UA sheet 解析 | 中 | M |

### 2.12 计算值对外暴露（与本模块属性相关）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 (许可) | 影响 | 改动量 |
|---|---|---|---|---|---|
| getComputedStyle 对本模块属性的序列化 | cssom `resolved value`（不在清单） | 有偏差：除少数属性外返回 `raw` 指定值（`qb/internal/js/window.go:536-541`，`qui/htmlcss/extend.go:164-175`）：继承来的 font-weight/text-transform/letter-spacing 在后代上返回初始值或 ''；`transform` 返回原文而非 `matrix()`；`font-weight: bold` 返回 "bold" 而非 "700"；颜色函数返回原文 | Blink ComputedStyleUtils（未逐行核实） | 中 | M |

---

## 3. 结构性问题

**S1. 无解析期类型化值，计算期字符串解析。** 每个属性在 `interpret()` 中用临时字符串函数解析（`qui/htmlcss/compute.go:985-1720`），解析器在多处重复且宽松：`parseLength` 把无单位数当 px（`qui/htmlcss/values.go:383-385`），`parseRGBColor` 对任意分量返回 ok（`qui/htmlcss/values.go:255-279`），`text-decoration-line`/`text-wrap`/`text-overflow` 用 `strings.Contains`（`qui/htmlcss/compute.go:1330-1343,1381-1407`）。无效声明在解析期不被丢弃（`qui/htmlcss/css.go:1432-1470`），因此覆盖了前面的有效声明，计算期解析失败时回落为**继承值**——这正是 `color: #333; color: color(display-p3 …)`、`background: #fff; background: -webkit-…` 这类渐进增强写法失败的根源。
Blink：`CSSPropertyParser::ParseValue`（`blink/core/css/parser/css_property_parser.cc:75-134`，BSD）对每个 longhand 调用生成的解析器，失败即整条声明丢弃；级联只处理 `CSSValue`；`StyleBuilderConverter`（`blink/core/css/resolver/style_builder_converter.cc`，BSD）把类型化值转为 ComputedStyle 字段。这样一个属性的语法只在一个地方定义，非法值不可能进入级联。

**S2. shorthand 在级联后展开，驱逐表不全。** `shorthandLonghands`（`qui/htmlcss/shorthand.go:108-131`）不包含 transition/animation/mask/text-wrap/white-space/font-variant/border-image/text-emphasis 等；`setIfAbsent` 展开时也不重置 reset-only 子属性（`qui/htmlcss/shorthand.go:219-227`）。Blink 在解析期把 shorthand 展开成全部 longhand（含 reset-only），级联只见 longhand，因此不存在顺序/重置类 bug。

**S3. currentColor 与颜色的计算值模型。** `resolveCurrentColor` 在声明元素上把 `currentcolor` 文本替换成 `rgba(...)`（`qui/htmlcss/filters.go:277-301`，`qui/htmlcss/compute.go:1211`），`text-shadow` 的默认色也在此时固定（`qui/htmlcss/compute.go:1490-1492`）并继承给后代。Blink 用 `StyleColor` 保存 currentColor 关键字（`blink/core/css/style_color.h:272`，BSD），在使用点通过 `VisitedDependentColor` 解析（`blink/core/style/computed_style.cc:2220`，LGPL），因此继承属性和 `:visited` 都正确。同一缺口也导致无法支持 `color()`/宽色域：`qui.Color` 只有夹取后的 sRGB float。

**S4. 字体模型过薄且全局。** 计算样式里只有单一族名 + weight + italic（`qui/htmlcss/compute.go:48-51`）；没有 FontDescription（族列表、stretch、slope 角度、variant、features、variations、size-adjust、synthesis、locale）。字体注册表进程级，按精确 `(family, weight, italic)` 键（`qui/internal/typeset/font_registry.go:90-95`），没有“一个族 = 多个带能力区间和 unicode-range 的 face”的概念；逐字回退是全局链。Web 字体由宿主用正则处理并只挑一个段（`qb/internal/doc/fonts.go:42,189-219`）。
Blink：`FontBuilder`（`blink/core/css/resolver/font_builder.cc:108-427`，LGPL）构造 FontDescription；`CSSFontSelector`（`blink/core/css/css_font_selector.cc:166`，BSD）+ `FontFaceCache` 按文档管理 @font-face；`CSSSegmentedFontFace` 把同族多个 face 按 unicode-range 拼成 SegmentedFontData 并决定合成（`blink/core/css/css_segmented_font_face.cc:82-135`，BSD）；`FontSelectionAlgorithm` 依次按 stretch/style/weight 距离选择（`blink/platform/fonts/font_selection_algorithm.cc:98-160`，BSD）；`FontFallbackList` 对每个字符按作者列表逐族查找（`blink/platform/fonts/font_fallback_list.cc:183`，BSD）；`RemoteFontFaceSource` 实现 font-display 时间线（`blink/core/css/remote_font_face_source.cc:88-130`，BSD）。这套分层天然覆盖 unicode-range、合成、族回退和文档作用域。

**S5. “0 表示未设置”在本模块的残留。** `FontSize==0`→typeset 改为 14px（`qui/internal/typeset/font_registry.go:144-146`），`em` 在字号 0 时按 16px（`qui/htmlcss/values.go:367-372`），`DecorationThickness==0` 视为 auto（`qui/htmlcss/compute.go:102`）。与已知的 `max-height: 0` bug 同类。Blink 的值都有显式的 auto/keyword 表示（Length::Auto 等），0 就是 0。

**S6. 装饰传播在布局折叠时合并布尔值。** `appendInlineChild` 把祖先和自身的线 OR 成一个集合，样式只保留一份（`qui/htmlcss/el.go:4234-4247`），块级后代没有传播。Blink 在样式阶段维护 `AppliedTextDecoration` 向量（每条线自带颜色/样式/粗细/偏移，`blink/core/style/computed_style.cc:2202-2253`，LGPL），绘制时逐条画（`blink/core/paint/text_decoration_painter.cc:19`，BSD），因此嵌套装饰颜色各自正确，且跨块传播。

**S7. 动画系统写死属性，插值不按类型。** `animVal` 是 {float, Color, ops} 三元联合（`qui/htmlcss/anim.go:379-386`），属性表写死（`qui/htmlcss/anim.go:362-368`），过渡用指定值字符串触发（`qui/htmlcss/anim.go:446-451`），变换用矩阵逐元素 lerp（`qui/htmlcss/effects.go:58-62`）。Blink 为每类值定义 `InterpolationType`（`blink/core/animation/css_*_interpolation_type.cc`，约 60 个，BSD），过渡由 `CSSAnimations::CalculateTransitionUpdateForProperty` 基于**计算值**与 `CSSPropertyEquality` 判定（`blink/core/animation/css/css_animations.cc:3047`；`blink/core/css/css_property_equality.cc:233`，BSD），变换用 `TransformOperations::Blend` 匹配前缀逐函数插值（`blink/platform/transforms/transform_operations.cc:182-215`，LGPL）。这样新增可动画属性只需注册类型，而不是在 anim.go 加分支。

**S8. Box 绘制模型无“背景层”与完整边框绘制。** `widgets.Box` 只有一个背景色 + 一个 `BackgroundShader`，一个 `BorderStyle`，per-side 边框无圆角（`qui/widgets/box.go:802-858,906-958`）；htmlcss 用 mask 解析器拼第一层背景几何（`qui/htmlcss/background.go:62-84`）。Blink 的 `FillLayer` 链表 + `BoxPainterBase::PaintFillLayers`（`blink/core/paint/box_painter_base.cc:58`，BSD）+ `BackgroundImageGeometry`（`blink/core/paint/background_image_geometry.cc:407`，BSD）统一处理多层 image/size/position/repeat/clip/origin/attachment；`BoxBorderPainter`（`blink/core/paint/box_border_painter.cc:1254`，BSD）统一处理四边独立宽度/颜色/样式与圆角。

**S9. 计算值对外暴露读的是指定值。** `ComputedStyle.Property` 返回 `raw`（`qui/htmlcss/extend.go:164-175`），q-browser 的 getComputedStyle 依赖它（`qb/internal/js/window.go:536-541`），继承属性在后代上缺失。需要一个“从类型化计算值序列化”的出口（Blink：ComputedStyleUtils / CSSProperty::CSSValueFromComputedStyle）。

**S10. UA 样式表不是 CSS。** `uaDeclarations` 是按 tag 的 switch（`qui/htmlcss/ua.go:244-366`），无法表达 `:focus-visible`、`abbr[title]`、`[dir]`、`dialog:modal`、`::marker` 等；规则只能逐个用 Go 特判补（`qui/htmlcss/compute.go:780-830`）。Blink 把 `html.css`（LGPL）作为 UA 样式表解析，与作者样式走同一级联。qui 可以自写 UA CSS（按 whatwg Rendering 一节，不复制 LGPL 文本），走现有 tier 0 级联。

---

## 4. WPT

计数方法：`blink/../web_tests/external/wpt/css/<dir>` 下排除 `support/`、`reference/` 与 `*-ref*` 的 html/xht/svg 文件；testharness＝引用 testharness.js 的文件；reftest＝含 `rel=match|mismatch` 的文件；parsing＝`parsing/` 子目录下 html 数。

| 目录 | 测试数 | testharness | reftest | parsing/ |
|---|---|---|---|---|
| css/css-fonts | 578 | 177 | 386 | 93 |
| css/css-font-loading | 36 | 25 | 7 | 0 |
| css/css-text | 1980 | 379 | 1419 | 96 |
| css/css-text-decor | 476 | 48 | 339 | 34 |
| css/css-color | 383 | 72 | 308 | 49 |
| css/css-color-adjust | 41 | 15 | 25 | 4 |
| css/css-backgrounds | 971 | 132 | 720 | 74 |
| css/css-images | 549 | 45 | 495 | 28 |
| css/css-transforms | 935 | 108 | 799 | 28 |
| css/filter-effects | 431 | 33 | 373 | 15 |
| css/compositing | 92 | 18 | 60 | 11 |
| css/css-masking | 579 | 67 | 502 | 29 |
| css/css-animations | 282 | 131 | 37 | 45 |
| css/css-transitions | 202 | 128 | 6 | 18 |
| css/css-easing | 15 | 13 | 0 | 0 |
| css/css-ui | 1309 | 115 | 963 | 44 |
| html/rendering/non-replaced-elements | 255 | — | — | — |

（testharness 与 reftest 有少量重叠/遗漏，属于粗计数。）

**能低成本跑的部分：**

1. **parsing/*-computed.html、*-valid.html、*-invalid.html（约 560 个文件）**：它们用 `test_computed_value`/`test_valid_value`/`test_invalid_value` 检查单个元素上一条声明的计算值。仓库已有 Chrome 录制的计算样式 golden 框架：`qui/htmlcss/dom_style_test.go`（比较序列化后的计算值，长度 0.05px、颜色每通道 1）+ `qui/widgets/scripts/web/dom-style.mjs`（`PROPS` 列表在 :25-34，目前只有 32 个属性，本模块只覆盖 color/background-color/font-size/font-weight/font-style/text-transform/letter-spacing/text-decoration-line/border-top-color/border-top-left-radius）。把 PROPS 扩展到本模块属性（font-*、text-shadow、box-shadow、transform、filter、background-*、outline-*、text-decoration-*、transition-*/animation-*），再把 parsing 测试的输入机械地转成 `testdata/style/*.html` fixture，就能得到 Chrome 录制的期望值，不需要在 qui 里跑 JS。前提：htmlcss 需要一个从类型化计算值序列化的函数（S9）。
   - 首批建议：css-fonts/parsing（font-weight/style/size/shorthand/feature-settings/variation，93 个）、css-color/parsing（color-valid/invalid/computed，49 个）、css-backgrounds/parsing（box-shadow、background-*，74 个）、css-text-decor/parsing（34 个）。
2. **布局 golden**（`qui/htmlcss/dom_layout_test.go`，fixture 在 `testdata/layout`，262 个文件，用 `getBoundingClientRect` 比较几何）：适合 `font-size:0` 空白、`text-transform`、`font-size` 关键字、`-webkit-line-clamp`、`tab-size`、`letter-spacing` 等影响几何的项，fixture 字体固定为 Go Regular。
3. **像素对比**：`qui/widgets/html_golden_test.go` + `widgets/scripts/web/capture.mjs` + `compare-html.sh`（ImageMagick AE）已能对单个 widget 做 Chrome 像素对比。把它推广到“整页截图 vs Chrome 截图”，就能跑 reftest 的**测试页本身**（不需要 ref 页）：css-backgrounds（box-shadow、border-radius、background-position）、css-images/gradient、css-text-decor（装饰传播）首先受益。成本中等（需要容差和字体固定）。
4. **testharness 行为测试**（css-animations/css-transitions/css-font-loading 共约 280 个）大多依赖 Web Animations API（`getAnimations()`、`currentTime`）或 FontFace API，q-browser 目前是桩，成本高，放到后期。

---

## 5. 建议的重做顺序

每一步都可独立合入，前面的步骤不依赖后面的架构。

**第 0 步：基线（S）** 扩展 `dom-style.mjs` 的 PROPS 与 `dom_style_test.go` 的序列化器到本模块属性；导入首批 parsing fixture。验收：录制 golden；allowlist 中逐项列出当前差异（预期数十项），之后每一步只允许 allowlist 缩短。

**第 1 步：低风险值修正（S，各 < 50 行）**
- `bolder/lighter` 查表（css-fonts-4 `#relative-weights`）；UA `b,strong{font-weight:bolder}`；UA `mark`。
- `box-shadow`/`drop-shadow` 默认色为 currentColor（css-backgrounds-3:3451）。
- `font-style: oblique`→斜体（css-fonts-4:1209）；`opacity` 接受 %。
- `font` shorthand 重置 reset-only 组（css-fonts-4:1828）。
- `background` shorthand 从最后一层取颜色（css-backgrounds-3:1600）。
- `transform-origin` 长度与按关键字轴向解析（css-transforms-1:416）；`cursor: none` 等原生形状。
- `font-size:0` 不回退 14px / 16px（去掉 typeset 与 parseLength 的 ≤0 默认）。
- `text-transform: capitalize` 跨节点携带前一字符（css-text-3:598）。
验收：css-fonts/parsing font-weight-*/font-style-*/font-*.html 对应 golden 通过；新增布局 fixture `font-size-zero-inline-block` 与 Chrome 差 ≤1px。

**第 2 步：解析期校验（M→L，S1/S2）** 引入属性语法注册表：每个 longhand 一个 `parse(tokens) (Value, ok)`，在 `parseDeclarationsIn` 阶段拒绝无效声明；shorthand 在解析期展开为完整 longhand（含 reset-only）。先覆盖本模块的颜色、字体、阴影、变换、渐变、过渡/动画属性。验收：css-color/parsing `color-invalid-*.html`、css-fonts/parsing `*-invalid.html`、css-backgrounds/parsing `box-shadow-invalid.html` 全部转成 golden 并通过；“`color:#333; color: color(display-p3 …)` 回退”回归测试通过。

**第 3 步：颜色模型（M，S3）** 计算值中保留 currentColor 关键字（使用点解析）；`rgb()` 严格化；实现 `color()`、相对颜色、`color-mix` 按指定空间插值、系统颜色；`light-dark` 依 `color-scheme`。验收：css-color/parsing `color-computed-*`（含 relative-color、color-mix）golden 通过；text-shadow 后代换色 fixture 通过。

**第 4 步：变换与动画插值（M，S7 的第一部分）** 实现 css-transforms-1 `#interpolation-of-transforms`：前缀匹配逐函数插值 + 2D 矩阵分解插值；然后把 `animVal` 换成按属性类型注册的插值器（数值、长度、颜色、阴影列表、滤镜列表），过渡改为比较计算值。验收：spinner fixture（rotate 0→360deg 在 25% 时矩阵等于 rotate(90deg)）；css-transforms/animation 中纯计算类 testharness 子集；color/box-shadow 过渡的中间帧与 Chrome 截图对比。

**第 5 步：字体子系统（L，S4）**
- 5a：ComputedStyle 保存完整族列表与 FontDescription 字段（stretch、slope、variant-*、variation-settings、size-adjust、synthesis）；接通已存在的 typeset `SmallCaps`/`Variations`。验收：css-fonts/parsing 全部 computed golden。
- 5b：实现 css-fonts-4 `#font-style-matching` 的 stretch→style→weight 选择与合成判定。验收：css-fonts/matching 相关 reftest（像素对比，Go Regular/Ahem）。
- 5c：逐字符按作者族列表回退，再到系统回退（css-fonts-4 `#cluster-matching`）。
- 5d：@font-face 移入 htmlcss：真正解析规则（尊重 @media/@supports），一族多 face + unicode-range 段、`src` 列表回退含 `local()`/`tech()`、`font-display` 时间线、metric overrides；注册表改为文档作用域并可释放；q-browser 只负责网络获取。FontFace/FontFaceSet 接到真实加载。验收：css-fonts 中 unicode-range、font-display、size-adjust 相关测试；css-font-loading testharness 子集。

**第 6 步：背景层与边框绘制（M→L，S8）** 引入 FillLayer 式的多层背景模型（image 列表 × size/position/repeat/clip/origin/attachment），`BoxBorderPainter` 式的边框绘制（四边独立样式、圆角下的 per-side/虚线、double/groove/ridge/inset/outset），inset 阴影以 padding box 为基准、per-corner 半径。径向渐变实现形状/尺寸/位置，角落方向用 magic corners，repeating-radial/conic，`image-set()`，`border-image`。验收：css-backgrounds 与 css-images/gradient 的测试页 vs Chrome 截图（容差内），优先 box-shadow、border-radius、background-position、radial-gradient 子目录。

**第 7 步：文本装饰与文本属性（M，S6）** 样式阶段维护“已应用装饰”向量并传播到块级后代；skip-ink、underline-position、text-emphasis；`tab-size`、`text-wrap: pretty`、`-webkit-line-clamp`、`text-overflow` 检查 overflow；`word-break: keep-all`。验收：css-text-decor 测试页像素对比；css-text/tab-size、line-clamp 布局 golden。

**第 8 步：UA 样式表 CSS 化（M，S10）** 依 whatwg Rendering 一节自写 UA CSS（不复制 html.css 文本），由现有 tier 0 级联加载；删除对应 Go 特判。验收：html/rendering/non-replaced-elements 中的计算值类测试转为 style golden 通过；现有 htmlcss 测试不回退。

**第 9 步：其余** mix-blend-mode/background-blend-mode、3D 变换渲染上下文、`@starting-style`/allow-discrete、getComputedStyle 从类型化值序列化（S9，可在第 2 步后随时做）。

---

## 6. 未核实清单

1. `font-size: 0` 的端到端表现：依据 `qui/internal/typeset/font_registry.go:144-146`、`qui/internal/typeset/text.go:312-314` 推断空白文本按 14px 排版，未用布局 golden 实测；htmlcss 是否在别处跳过零字号文本未全面检查。
2. `rotate(0)→rotate(360deg)` 动画不旋转：依据 `qui/htmlcss/effects.go:58-62` 与 `qui/htmlcss/anim.go:389-401,870-902` 推断，未实际运行。
3. 只含 400 字重的 web 字体上 `<b>` 不加粗：依据 `qui/internal/typeset/synthetic_bold.go:20-34` 只对回退源合成，渲染器对主字体是否另有合成路径未逐一检查 `internal/render`。
4. per-side 边框中某侧颜色为 transparent 时是否回落到统一颜色（`qui/widgets/box.go:913-918` 的 `sideColor` 在 A==0 时返回 `st.Border`）；`border_triangle_paint_test.go` 暗示有特殊处理，未追查。
5. `-webkit-text-fill-color` 缺失对渐变文字惯用法的实际影响（`background-clip:text` 路径如何隐藏文字未读）。
6. 根元素/body 背景向画布传播、`background-position-x/y` 长手、四值 position 语法是否支持。
7. `blur()` 的 `Radius` 是否等于规范的标准差（`qui.BlurImageFilter` 语义未读）。
8. 外阴影模糊是否按规范的 σ = blur/2（未读 `internal/render` 的 DrawShadow）。
9. Blink 中系统字体关键字、font-kerning、font-variant-caps、keyframe 解析、反向过渡缩短的具体行号（标为“未逐行核实”的 Blink 单元格）。
10. 动态插入的 `<style>`/`<link>` 中的 `@font-face` 是否会被 q-browser 加载（`loadFonts` 只在 `qb/internal/doc/prepare.go:131` 调用一次，未追查后续路径）。
11. q-browser 是否能直接运行 WPT testharness 的 parsing 测试（需要 CSSOM `element.style` 序列化、`CSS.supports`），未检查。
12. html/rendering 中 `dialog`、`q` 引号、`ruby` 的 UA 行为是否由其他 Go 代码补齐（只查了 `ua.go` 与 `compute.go` 的 tier 0 部分）。
13. `writing-mode`/`unicode-bidi` 属于 css-writing-modes，不在本模块规范清单内，只记录现状，未读规范。
14. COVERAGE.md 与代码的若干不一致（inset box-shadow 已绘制、background-size/position 已部分支持、oklch/color-mix/hwb/lab 已实现但列为未做），说明 COVERAGE.md 已过时；未逐条核对其余行。
