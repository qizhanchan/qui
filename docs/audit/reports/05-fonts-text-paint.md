# Module 5 审计报告：fonts、text 与 painted properties

## 1. 现状概述

**结论：需要重建共享的字体、计算值、绘制层和动画模型；继续逐属性补分支无法达到本模块要求的完整性。** 现有代码已经具备可复用的 shaping、二维绘制、字体注册、离屏合成和布局差分测试能力，但 CSS 层会提前丢弃字体族列表、颜色空间、背景层、变换维度等信息。相关证据见下表及第 3 节。

本次为只读源码审计，未运行 Go 测试、WPT 或浏览器像素比较。表中的“有偏差”包括能从源码直接推出的行为差异，不表示已经动态复现。影响等级和改动量是工程评估，不是网站采样统计。

核对到的本地版本：

| 源码 | HEAD |
|---|---|
| qui | `f2eb263` |
| q-browser | `bac6b98` |
| Chromium | `24c111ff23b52` |
| csswg-drafts | `804b7b0` |
| whatwg-html | `0e292f4` |

路径约定：

- `htmlcss/`、`widgets/`、`internal/`、`style.go` 相对于 `/opt/go_work/src/github.com/qizhanchan/qui/`。
- `q-browser/` 相对于 `/opt/go_work/src/github.com/qizhanchan/`。
- Blink 的 `core/`、`platform/` 相对于 `/opt/cpp_work/chromium/src/third_party/blink/renderer/`。
- 规范模块路径相对于 `/opt/cpp_work/specs/csswg-drafts/`。
- HTML 规范为 `/opt/cpp_work/specs/whatwg-html/source`。

为使差距表可读，下列引用使用明确的文件缩写；`LH:4710` 等价于对应文件的第 4710 行：

| 缩写 | 完整相对路径及许可证 |
|---|---|
| LH | `core/css/properties/longhands/longhands_custom.cc`，BSD，文件头第 1 行 |
| SH | `core/css/properties/shorthands/shorthands_custom.cc`，BSD，第 1 行 |
| PU | `core/css/properties/css_parsing_utils.cc`，BSD，第 1 行 |
| FB | `core/css/resolver/font_builder.cc`，LGPL，第 9 行 |
| CS | `core/style/computed_style.h`，LGPL，第 10 行 |
| FL | `core/style/fill_layer.h`，LGPL，第 9 行 |
| BP | `core/paint/box_painter_base.cc`，BSD，第 1 行 |
| CA | `core/animation/css/css_animations.cc`，BSD，第 4 行 |
| IM | `core/animation/interpolation_types_map.cc`，BSD，第 1 行 |

规范缩写 `F4/F5`、`T3/T4`、`D3/D4`、`C4/C5`、`BG3/BG4`、`I3/I4` 分别代表 `css-fonts-4/5`、`css-text-3/4`、`css-text-decor-3/4`、`css-color-4/5`、`css-backgrounds-3/4`、`css-images-3/4` 下的 `Overview.bs`。所有 `§#…` 均为已打开的本地 heading id。

当前链路如下：

1. `CLAUDE.md` 实际链接到 `README.md`。项目将字体与排版放在 `internal/typeset`、绘图词汇放在 `internal/gfx`、像素实现放在 `internal/render`，CSS 经 root facade 使用这些能力；重做应保持此依赖方向。证据：`README.md:84`、`README.md:90`、`README.md:113`。
2. live DOM 中 `El` 嵌入 `widgets.Box`；`StyleEngine` 持有树与样式表，重新计算后调用 `applyComputed()`。证据：`htmlcss/el.go:35`、`htmlcss/el.go:42`、`htmlcss/engine_live.go:42`、`htmlcss/engine_live.go:921`。
3. `interpret()` 从字符串声明表生成 `ComputedStyle`；字体目前主要为 size、weight、italic、单个 family、两类 OpenType features。`fontFrom()` 未传递 variation settings、字体宽度或 synthesis 策略。证据：`htmlcss/compute.go:985`、`htmlcss/compute.go:48`、`htmlcss/compute.go:88`、`htmlcss/apply.go:980`；对照 F4 §#font-feature-variation-resolution、FB:117、FB:241。
4. `@font-face` 已被 CSS parser 收集，不能继续描述为“完全跳过”。q-browser 再提取规则、下载字体、转换为文档别名并注册到 qui；迟到字体触发整个文档 `Restyle()`。证据：`htmlcss/css.go:442`、`q-browser/internal/doc/fonts.go:67`、`:81`、`:127`、`q-browser/internal/browser/fonts.go:24`；对照 F4 §#font-face-rule、`css-font-loading-3/Overview.bs` §#document-font-face-set。
5. root `Style` 仍以零值表示未指定，透明颜色、零尺寸、normal/default 枚举容易与合法 CSS 值混淆；CSS 侧已经靠 `HasOpacity`、`HasBackground`、负数 line-height 哨兵和 `El.Draw()` 特判补偿。证据：`style.go:9`、`htmlcss/compute.go:62`、`:120`、`:223`、`htmlcss/el.go:5857`；对照 C4 §#transparency、F4 §#font-size-prop。
6. `COVERAGE.md` 已明显滞后：它称不支持 `ch`、现代颜色、`text-wrap`、背景定位和重复，但对应代码已存在。反过来，它对 `font`、transition/animation 的“✅”掩盖了 reset、匹配和插值范围的重大缺口。证据：`htmlcss/COVERAGE.md:99`、`:121`、`:194`、`:195`、`:196`、`:247`；实际实现见 `htmlcss/font_units.go:17`、`htmlcss/color4.go:57`、`htmlcss/compute.go:1381`、`htmlcss/background.go:63`、`htmlcss/anim.go:362`。

## 2. 差距表

“缺失”指已检查的 CSS 解析—计算—应用链没有相应能力；底层 Go API 恰好具备类似字段，不算 CSS 支持。“部分”不等于对应规范或 WPT 全部通过。S/M/L 分别表示局部修复、跨若干层改造、共享模型重建。

### 2.1 字体资源、加载与匹配

| 特性 | 规范出处 | 现状及 qui/q-browser 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `@font-face` 规则与文档作用域 | F4 §#font-face-rule；Font Loading §#document-font-face-set | **部分**。parser 保存 descriptors，宿主用文档别名注册；字体集合未成为样式引擎的一等对象。`htmlcss/css.go:442`；`q-browser/internal/doc/fonts.go:79` | `core/css/css_font_selector.cc:124`、`:239`（BSD）；`core/css/font_face_set_document.cc:59`（BSD） | 高 | L |
| `src` 候选顺序、失败后下一项 | F4 §#src-desc、§#font-face-src-loading | **有偏差**。提前只选一个 URL；下载或解码失败直接结束该 face，没有继续尝试下一来源。`q-browser/internal/doc/fonts.go:104`、`:111`、`:246`、`:307` | `core/css/font_face.cc:955`；`core/css/css_font_face.cc:154`、`:200`（均 BSD） | 高 | M |
| `format()` | F4 §#font-face-src-formats | **部分**。正则识别有限格式名称，无结构化 source AST。`q-browser/internal/doc/fonts.go:303`、`:310` | `core/css/css_font_face_src_value.cc:88`（BSD；格式语法交给 descriptor parser） | 高 | M |
| `tech()` | F4 §#font-face-src-formats、§#font-tech-definitions | **缺失**。选源正则与格式检查没有 technology 条件。`q-browser/internal/doc/fonts.go:303`、`:307` | `core/css/parser/at_rule_descriptor_parser.cc:194`（BSD）；`core/css/css_font_face_src_value.cc:105`（BSD） | 中 | M |
| `local()` | F4 §#local-font-fallback | **缺失**。选源仅遍历 `url()`。`q-browser/internal/doc/fonts.go:303` | `core/css/font_face.cc:967`、`:990`（BSD） | 中 | M |
| URL 基址、集合字体 fragment | F4 §#font-face-src-loading | **部分/未核实**。选源以传入的 page base 解析；外部 stylesheet 是否预先重写 URL、集合字体 fragment 是否保持，未核实。`q-browser/internal/doc/fonts.go:75`、`:322` | `core/css/font_face.cc:969`、`:986`（BSD）；fragment 完整实现未核实 | 高 | M |
| `unicode-range` 与 composite face | F4 §#unicode-range-desc、§#composite-fonts | **有偏差**。只判断是否覆盖 `'a'`，同 family/首个 weight/style 仅保留一项，优先 Latin，丢失其他分片。`q-browser/internal/doc/fonts.go:187`、`:202`、`:207`、`:237` | `core/css/css_segmented_font_face.cc:127`、`:135`、`:163`（BSD） | 高 | L |
| `font-display` 五种策略 | F4 §#font-display-desc、§#font-display-timeline | **缺失**。全部使用统一 3 秒页面等待与 late swap；descriptor 未保存。`q-browser/internal/doc/fonts.go:36`、`:47`、`:133`、`:221` | `core/css/remote_font_face_source.cc:88`（BSD），分别处理 block/swap/fallback/optional | 高 | M |
| `size-adjust` | F5 §#size-adjust-desc | **缺失**。face 模型和 descriptor switch 无此项。`q-browser/internal/doc/fonts.go:47`、`:226` | `core/css/font_face.cc:287`；`core/css/css_font_face.cc:141`（BSD） | 高 | M |
| `ascent-override` | F4/F5 §#font-metrics-override-desc | **缺失**。同上，未进入字体 metrics。`q-browser/internal/doc/fonts.go:47`、`:226` | `core/css/font_face.cc:281`、`:1092`；`core/css/css_font_face.cc:183`（BSD） | 高 | M |
| `descent-override` | 同上 | **缺失**。`q-browser/internal/doc/fonts.go:226` | `core/css/font_face.cc:283`、`:1098`（BSD） | 高 | M |
| `line-gap-override` | 同上 | **缺失**。`q-browser/internal/doc/fonts.go:226` | `core/css/font_face.cc:285`、`:1104`（BSD） | 高 | M |
| face 的 weight/style/width 范围 | F4 §#font-prop-desc、§#font-style-matching | **有偏差**。weight range 离散注册到百位；style 为 bool；无 width range。`q-browser/internal/doc/fonts.go:47`、`:229`、`:290` | `core/css/font_face.cc:263`；`platform/fonts/font_selection_algorithm.cc:30`、`:53`、`:98`（BSD） | 高 | L |
| face 的 feature/variation/language descriptors | F4 §#font-rend-desc、§#font-language-override-desc | **缺失**。只读取 family、weight、style、src、unicode-range。`q-browser/internal/doc/fonts.go:226` | `core/css/font_face.cc:275`、`:277`；`core/css/css_font_face.cc:149`（BSD）；language 完整应用未核实 | 中 | M |
| `font-named-instance` | F4 §#font-named-instance | **缺失**。face 模型无实例名称。`q-browser/internal/doc/fonts.go:47` | 未核实 | 低 | M |
| Fonts 5 face `font-size`、上下标 metrics overrides | F5 §#font-size-desc、§#font-sup-sub-override-desc | **缺失**。descriptor switch 无相应信息。`q-browser/internal/doc/fonts.go:226` | 未核实；不能假定此版 Blink 已实现草案新增项 | 低 | M |
| family→width→style→weight 匹配 | F4 §#font-style-matching | **有偏差**。同族按 weight 绝对距离评分，italic 不同加 1000；没有 width 阶段，也不是规范的分段 weight 搜索。`internal/typeset/font_registry.go:397`、`:410` | `platform/fonts/font_selection_algorithm.cc:30`、`:98`、`:137`（BSD） | 高 | L |
| CSS family 列表逐字符 fallback | F4 §#font-style-matching、§#cluster-matching | **有偏差**。计算样式时选定一个 family；其后 fallback 为全局注册链，作者列表后续 family 已丢失。`htmlcss/compute.go:2510`；`internal/typeset/font_registry.go:488` | `platform/fonts/font_fallback_iterator.cc:122`、`:185`；`core/css/css_segmented_font_face.cc:135`（BSD） | 高 | L |
| grapheme/组合字符 fallback | F4 §#cluster-matching | **部分**。已有 shaping 与 grapheme 处理，但缺作者 family list/range 模型；所有脚本的 cluster fallback 合规性未核实。`internal/typeset/text_shaping.go:295`；`internal/typeset/font_registry.go:538` | `platform/fonts/font_fallback_iterator.cc:92`、`:122`（BSD）；完整 HarfBuzz fallback 流程未核实 | 高 | L |
| 同名 installed/web family | F4 §#font-style-matching | **有偏差**。文档 alias 已隔离，但 loader 拒绝与 installed family 同名的 web family。`q-browser/internal/doc/fonts.go:250`、`:261` | `core/css/css_font_selector.cc:239` 后再查 system font，`:254`（BSD） | 中 | M |
| `FontFace`/`document.fonts` 状态、load/check/ready | `css-font-loading-3/Overview.bs` §#fontface-interface、§#font-face-set-load、§#font-face-set-check、§#font-face-set-ready | **有偏差**。JS stub 一律 loaded，`check()` 恒 true，`load()` 返回空列表；不驱动实际字体加载。`q-browser/internal/js/prelude_web.js:1566`、`:1578` | `core/css/font_face_set_document.cc:78`、`:102`、`:127`（BSD） | 高 | L |
| late font 的依赖失效 | F4 §#font-matching-changes；Font Loading §#font-face-set-ready | **部分**。成功后整文档 restyle，未按受影响字体使用者更新。`q-browser/internal/browser/fonts.go:24` | `core/css/css_font_selector.cc:158`（BSD）；更细粒度失效范围未核实 | 中 | M |

### 2.2 `font` 与全部字体属性

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `font` grammar、整体无效处理 | F4 §#font-prop | **部分**。裸数字作为 size 的近期问题已修；但忽略部分前置 token，缺 family 仍可能写入其他 longhand，未整体校验。`htmlcss/shorthand.go:171`、`:185`、`:198`、`:228` | SH:3390、SH:3407（BSD） | 高 | M |
| `font` reset-only 子属性 | F4 §#font-prop | **有偏差**。reset 表只列旧子集，features/ligatures 等不 reset；覆盖文档甚至把“不 reset”作为支持说明。`htmlcss/shorthand.go:117`、`:219`；`htmlcss/COVERAGE.md:99` | SH:3407（BSD）；完整 reset 列表另见规范 §#font-prop | 高 | M |
| system font keywords | F4 §#font-prop、§#system-font | **缺失**。没有 size token 就退出，`caption/menu/message-box/status-bar` 等无法展开。`htmlcss/shorthand.go:195` | SH:3413（BSD） | 中 | M |
| `font-family` 名称语法与列表 | F4 §#font-family-prop、§#font-family-name-syntax | **有偏差**。按逗号直接 split、剥除引号，不能保持带逗号 family 名和 quoted generic 的语义。`htmlcss/compute.go:2510`、`:2514` | LH:4608；`core/css/css_font_selector.cc:239`（BSD） | 高 | M |
| generic families | F4 §#generic-font-families；F5 §#generic-font-families | **部分**。有 host 映射，但提前解析成单个 family，不能按字符/语言重新选择。`htmlcss/compute.go:2532`；`q-browser/internal/browser/init.go:24` | `core/css/css_font_selector.cc:248`（BSD）；FB:78（LGPL） | 高 | M |
| `font-size` 长度、百分比、零值 | F4 §#font-size-prop | **部分/有偏差**。可解析多种长度；但 CSS size 0 到 shaping 层会触发 `Size<=0→14`。`htmlcss/compute.go:1181`；`internal/typeset/text_shaping.go:295` | LH:4686（BSD）；FB:140（LGPL） | 高 | M |
| absolute-size keywords | F4 §#absolute-size-mapping | **部分**。固定 16px/13px 两张表，未体现完整用户字体设置。`htmlcss/compute.go:2474`、`:2498` | FB:102（LGPL） | 中 | M |
| `larger`/`smaller`、`math` | F4 §#font-size-prop | **有偏差**。相对字号统一 ×/÷1.2，`math` 无专门分支。`htmlcss/compute.go:1170` | LH:4686（BSD）；完整相对字号/MathML 算法未核实 | 中 | M |
| `font-weight` numeric、relative | F4 §#font-weight-prop、§#relative-weights | **有偏差**。`bolder` 固定 bold，`lighter` 固定 light；numeric 转 int 且未在该函数约束 1–1000。`htmlcss/compute.go:2448` | FB:117（LGPL）；`platform/fonts/font_selection_algorithm.cc:98`（BSD） | 高 | M |
| `font-style` | F4 §#font-style-prop | **有偏差**。仅检查字符串包含 `italic`，合法 `oblique <angle>` 不能保留。`htmlcss/compute.go:1244` | LH:4724（BSD）保留 slope 与语法来源 | 高 | M |
| `font-width`、`font-stretch` alias | F4 §#font-width-prop、§#font-stretch-prop | **缺失**。CSS 字体模型及 `fontFrom()` 无 width。`htmlcss/compute.go:48`；`htmlcss/apply.go:980` | FB:134（LGPL）；LH:4702（BSD）。新版 `font-width` alias 的完整覆盖未核实 | 高 | M |
| `font-size-adjust` | F4/F5 §#font-size-adjust-prop | **缺失**。无 CSS 字段或应用。`htmlcss/compute.go:48`；`htmlcss/apply.go:980` | LH:4670（BSD）；FB:144（LGPL） | 中 | M |
| `font-kerning` | F4 §#font-kerning-prop | **缺失**。CSS 无独立控制，不能把 shaper 默认 kerning 算作属性支持。`htmlcss/apply.go:980` | FB:208（LGPL）；LH:4646（BSD） | 中 | S |
| `font-variant` shorthand | F4 §#font-variant-prop | **缺失**。无完整展开；`font` 中 small-caps 被明确忽略。`htmlcss/shorthand.go:205`；`htmlcss/compute.go:1316` | SH:3427（BSD） | 中 | M |
| `font-variant-ligatures` | F4 §#font-variant-ligatures-prop | **部分**。关键词到 features 的映射存在，但 shorthand reset 有缺口，lowercasing/整体 grammar 完整性未验证。`htmlcss/compute.go:2768`、`:2783` | FB:168（LGPL）；LH:4800（BSD） | 中 | S |
| `font-variant-caps` | F4 §#font-variant-caps-prop | **缺失**。底层虽有 `Font.SmallCaps`，CSS 未接通。`internal/gfx/fontspec.go:43`；`htmlcss/apply.go:980` | FB:156（LGPL）；LH:4748（BSD） | 中 | M |
| `font-variant-position` | F4 §#font-variant-position-prop | **缺失**。无 CSS→font 字段。`htmlcss/apply.go:980` | LH:5017（BSD） | 中 | M |
| `font-variant-numeric` | F4 §#font-variant-numeric-prop | **缺失**。只有 low-level feature settings。`htmlcss/compute.go:88` | FB:175（LGPL）；LH:4835（BSD） | 中 | S |
| `font-variant-east-asian` | F4 §#font-variant-east-asian-prop | **缺失**。`htmlcss/apply.go:980` | FB:162（LGPL）；LH:4766（BSD） | 中 | M |
| `font-variant-alternates`、`@font-feature-values` | F4 §#font-variant-alternates-prop、§#font-feature-values | **缺失**。未建别名表，CSS 字体只携带 raw features。`htmlcss/compute.go:88`；`htmlcss/css.go:474` | FB:230（LGPL）；`core/css/css_font_selector.cc:192`（BSD） | 中 | M |
| `font-variant-emoji` | F4 §#font-variant-emoji-prop | **缺失**。无 CSS emoji presentation 策略。`htmlcss/apply.go:980` | LH:5025（BSD） | 中 | M |
| `font-feature-settings` | F4 §#font-feature-settings-prop、§#feature-variation-precedence | **部分**。tag/on/off/integer 可进入 shaper，顺序在 ligatures 后；缺 shorthand reset，escaped string grammar 未完整实现。`htmlcss/compute.go:2756`、`:2810` | FB:241（LGPL）；LH:4638（BSD） | 中 | M |
| `font-language-override` | F4 §#font-language-override-prop | **缺失**。`lang` 被保存，但不是 OpenType language override。`htmlcss/compute.go:1079`；`htmlcss/apply.go:980` | FB:253（LGPL）；LH:4967（BSD） | 中 | S |
| `font-variation-settings` | F4 §#font-variation-settings-def | **缺失于 CSS 链**。底层 `Variations` 与 axis 实例化已有；`fontFrom()` 不传入。`internal/gfx/fontspec.go:34`；`internal/typeset/text_shaping.go:807`；`htmlcss/apply.go:980` | LH:4940（BSD）；FB:247（LGPL） | 高 | M |
| `font-optical-sizing` | F4 §#font-optical-sizing-def | **有偏差**。底层默认自动设置 `opsz=Size`，CSS 无 `none` 控制。`internal/typeset/text_shaping.go:741`；`htmlcss/apply.go:980` | FB:219（LGPL）；LH:4654（BSD） | 高 | M |
| `font-synthesis` shorthand | F4 §#font-synthesis | **缺失**。CSS 不传合成策略。`htmlcss/apply.go:980` | SH:3600（BSD） | 中 | M |
| `font-synthesis-weight` | F4 §#font-synthesis-weight | **缺失**。无独立 allow/deny。`internal/gfx/fontspec.go:23`；`htmlcss/apply.go:980` | FB:181（LGPL）；`core/css/css_segmented_font_face.cc:118`（BSD） | 中 | M |
| `font-synthesis-style` | F4 §#font-synthesis-style | **缺失**。italic bool 不表示合成策略。`htmlcss/compute.go:50` | FB:188（LGPL）；LH:4999（BSD） | 中 | M |
| `font-synthesis-small-caps` | F4 §#font-synthesis-small-caps | **缺失**。底层 small-caps 能力未接 CSS，也无禁用策略。`internal/gfx/fontspec.go:43`；`htmlcss/apply.go:980` | FB:195（LGPL）；LH:5008（BSD） | 中 | M |
| `font-synthesis-position` | F4 §#font-synthesis-position | **缺失**。`htmlcss/apply.go:980` | 未核实；不能据 Blink synthesis 其他三项推断 | 低 | M |
| `font-palette`、`palette-mix()`、`@font-palette-values` | F4 §#font-palette-prop、§#font-palette-values | **缺失于 CSS 链**。无 palette 字段和规则处理。`htmlcss/apply.go:980`；`htmlcss/css.go:474` | FB:225（LGPL）；`core/css/css_font_selector.cc:173`（BSD） | 中 | M |
| `ch`/`ex`，及 `ic`/`cap` | F4 §#font-relative；F5 §#size-adjust-desc | **部分，旧声明应纠正**。`ch/ex` 已读实际 advance/x-height；`ic/cap` 近似。`font-size` 自身被跳过，父字体单位语义未完成。`htmlcss/font_units.go:17`、`:32`、`:55`；`htmlcss/compute.go:1253` | FB:140、FB:144（LGPL）；Blink 对各字体单位的最终换算路径未核实 | 高 | M |
| `line-height` 与字体 metrics | F4 §#font-prop；F5 §#font-metrics-override-desc | **部分**。区分 multiplier、absolute length、normal 与显式零；缺 face metrics overrides，跨文本路径一致性未核实。`htmlcss/compute.go:62`、`:1266`；`htmlcss/apply.go:956` | FB:140（LGPL）；`core/css/css_font_face.cc:183`（BSD） | 高 | M |

注意：规范明确规定 `font-palette` 与 `font-synthesis-*` **不由 `font` reset**；重做不能把所有 `font-*` 一概重置。证据：F4 `Overview.bs:1933`，§#font-prop。

### 2.3 文本、断行、方向与装饰

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `text-transform` casing、语言规则 | T3 §#text-transform-property、§#text-transform-mapping | **有偏差**。Go 全局 upper/lower，无语言参数；capitalize 仅空格/tab/newline 分词。`htmlcss/shorthand.go:305`、`:317` | LH:10513（BSD）；CS:1274（LGPL）。完整 locale casing 内部实现未核实 | 高 | M |
| `full-width`、`full-size-kana`、`math-auto` 及组合 | T3/T4 §#text-transform-property | **缺失**。switch 仅三种 casing。`htmlcss/shorthand.go:306` | LH:10520、LH:10547（BSD） | 中 | M |
| `letter-spacing` | T3/T4 §#letter-spacing-property | **部分**。值被压成 px，`normal` 与 0 合并；需验证连字、cursive 与边界处理。`htmlcss/compute.go:1301`；`internal/typeset/text_styled_shaping.go:286` | IM:160（BSD）；完整 shaping spacing 实现未核实 | 高 | M |
| `word-spacing` | T3/T4 §#word-spacing-property | **部分**。px 字段；底层声明按 U+0020 加间距，百分比等未保留原类型。`htmlcss/compute.go:1309`；`internal/gfx/fontspec.go:36` | IM:201（BSD）；完整文字脚本规则未核实 | 中 | M |
| `tab-size` | T3/T4 §#tab-size-property | **缺失于 CSS 链**。计算模型及应用未接入。`htmlcss/compute.go:82`、`:106`；`htmlcss/apply.go:940` | LH:9981（BSD）；`core/layout/inline/line_breaker.cc:3010`（BSD） | 高 | M |
| `white-space` 六种传统值 | T3 §#white-space-property、§#white-space-rules | **部分**。没有 `break-spaces`；三个 bool 不能完整表达规则，pre-line 会 trim 空行。`htmlcss/compute.go:1367`；`htmlcss/apply.go:1023` | LH:12670（BSD）；完整空白处理链未核实 | 高 | M |
| `white-space-collapse` | T4 §#white-space-collapsing | **缺失**。没有独立字段/解释。`htmlcss/compute.go:106`、`:1367` | LH:12670（BSD） | 中 | M |
| `white-space-trim` | T4 §#white-space-trim | **缺失**。`htmlcss/compute.go:106` | 未核实 | 低 | M |
| `text-wrap`/`text-wrap-mode` | T4 §#text-wrap-mode、§#text-wrap-shorthand | **部分**。substring/字符串判定到 nowrap、balance 两个 bool，缺整体 grammar。`htmlcss/compute.go:1381` | LH:12678（BSD） | 高 | M |
| `text-wrap-style:balance` | T4 §#text-wrap-style | **部分**。已有二分收窄算法，限 ≤6 行、无 exclusions、非 preserve whitespace；不应再标为缺失。`internal/typeset/inline.go:742` | LH:12686（BSD）；Blink balance 求解算法未核实 | 高 | M |
| `pretty`、`stable`、`avoid-short-last-line` | T4 §#text-wrap-style | **缺失**。只有 `v=="balance"`。`htmlcss/compute.go:1385` | LH:12686（BSD）仅确认字段；各值实际算法未核实 | 中 | L |
| `wrap-inside`、`wrap-before`、`wrap-after` | T4 §#wrap-inside、§#wrap-before | **缺失**。没有对应 CSS 控制。`htmlcss/compute.go:105`、`:1381` | 未核实 | 低 | L |
| `word-break` | T3/T4 §#word-break-property | **有偏差**。`break-all` 与 emergency break 合并，`keep-all` 等同 normal；manual/auto-phrase 未实现。`htmlcss/compute.go:111`、`:1393` | `core/layout/inline/line_breaker.cc:3010`（BSD）仅为相关入口；具体各值实现未核实 | 高 | M |
| `overflow-wrap`/`word-wrap` | T3/T4 §#overflow-wrap-property | **有偏差**。anywhere/break-word 合并为 bool，无法表达两者对 min-content 的区别；与 word-break 按固定属性顺序合并。`htmlcss/compute.go:1391` | Blink 精确实现未核实 | 高 | M |
| `line-break` | T3/T4 §#line-break-property | **缺失于 CSS 链**。`htmlcss/compute.go:111`、`:1393` | 未核实 | 中 | M |
| `hyphens` | T3 §#hyphenation；T4 §#hyphens-property | **部分**。已有 auto/language 字段，不能继续照文档判完全缺失；manual/none、soft hyphen 与词典覆盖未完整核实。`htmlcss/compute.go:20`、`:1079`；`htmlcss/dom_layout_test.go:134` | 未核实 | 中 | M |
| `hyphenate-character`、各 `hyphenate-limit-*` | T4 §#hyphenate-character、§#hyphenate-size-limits、§#hyphenate-char-limits、§#hyphenate-line-limits | **缺失于 CSS 链**。hyphenation 只保存 bool/language。`htmlcss/compute.go:20` | 未核实 | 低 | M |
| `text-align`、物理/逻辑方向 | T3/T4 §#text-align-property | **有偏差**。`right` 与 `end` 合并，`left` 落到 start，RTL 下无法保留物理对齐语义。`htmlcss/compute.go:2688` | LH:10018、LH:10026（BSD） | 高 | M |
| `text-align-all`、`text-align-last` | T3/T4 §#text-align-all-property、§#text-align-last-property | **缺失**。只有一个 TextAlign 字段。`htmlcss/compute.go:73` | LH:10062（BSD）；`text-align-all` 独立支持未核实 | 中 | M |
| `text-justify` | T3/T4 §#text-justify-property | **缺失**。justify 有实现，但无算法选择属性。`htmlcss/compute.go:2694`；`htmlcss/apply.go:947` | LH:10383、LH:10391（BSD） | 中 | M |
| `text-indent` 百分比、hanging/each-line | T3/T4 §#text-indent-property | **部分/有偏差**。解析成单一 px，百分比 reference 使用 fs，未保存 flags。`htmlcss/compute.go:1326` | LH:10285、LH:10356（BSD）；CS:1268（LGPL） | 中 | M |
| `hanging-punctuation` | T3/T4 §#hanging-punctuation-property | **缺失**。文本模型无此项。`htmlcss/compute.go:82` | LH:5414（BSD）；完整绘制效果未核实 | 中 | M |
| `text-overflow` | `css-overflow-3/Overview.bs` §#text-overflow；Level 4 同 id | **部分**。仅 contains ellipsis→bool；nowrap 时 MaxLines=1，未以 overflow 非 visible 为条件；双端、string/fade 无模型。`htmlcss/compute.go:1405`；`htmlcss/apply.go:950` | LH:10431（BSD）；Level 4 新值实际支持未核实 | 高 | M |
| `direction` | `css-writing-modes-4/Overview.bs` §#direction | **部分**。ltr/rtl 被保存；整个布局、控件、inline 的方向传播合规性未核实。`htmlcss/compute.go:1007`；`internal/typeset/inline.go:824` | LH:3803（BSD）；CS:1220（LGPL） | 高 | M |
| `unicode-bidi` | Writing Modes 4 §#unicode-bidi | **缺失于 CSS 链**。没有 embed/isolate/override 等字段。`htmlcss/compute.go:72` | HTML UA `core/html/resources/html.css:1942`（LGPL）；完整 bidi 算法未核实 | 高 | L |
| `writing-mode`、`text-orientation` | Writing Modes 4 §#block-flow、§#text-orientation | **缺失于 CSS 链**。模型为水平流；不能靠现有 bidi 等同竖排。`htmlcss/compute.go:72`；`htmlcss/shorthand.go:333` | LH:10407、LH:12923（BSD）；CS:1222（LGPL） | 高 | L |
| `word-space-transform` | T4 §#word-space-transform | **缺失**。`htmlcss/shorthand.go:305` | 未核实 | 低 | M |
| `text-autospace`、`text-autospace-size` | T4 §#text-autospace-property、§#text-autospace-size-property | **缺失于 CSS 链**。`htmlcss/compute.go:82` | LH:10078（BSD）确认 autospace 字段；size 新属性未核实 | 中 | M |
| `text-spacing`、`text-spacing-trim` | T4 §#text-spacing-property、§#text-spacing-trim-property | **缺失**。`htmlcss/compute.go:82` | FB:214（LGPL）；LH:10504（BSD） | 中 | M |
| `line-padding`、`text-group-align` | T4 §#line-padding-property、§#text-group-align-property | **缺失**。`htmlcss/compute.go:82` | 未核实 | 低 | M |
| decoration 传播与 decorating box | D3/D4 §#line-decoration | **部分/未核实**。ComputedStyle 仅存本元素 bool/paint，不能据此证明跨 fragment、匿名 box、atomic inline 的完整传播。`htmlcss/compute.go:94`、`:1331` | `core/paint/text_decoration_painter.cc:163`（BSD）遍历 applied decorations | 高 | L |
| `text-decoration-line` | D3/D4 §#text-decoration-line-property | **部分**。underline/overline/line-through 用 substring；spelling/grammar 等无模型，invalid 整体拒绝不完整。`htmlcss/compute.go:1331` | LH:10154；`core/paint/text_decoration_painter.cc:178`（BSD） | 中 | M |
| `text-decoration-style` | D3/D4 §#text-decoration-style-property | **部分**。有五种 style；wavy 文档声明为 zig-zag 近似，像素一致性未核实。`htmlcss/compute.go:1345`；`htmlcss/COVERAGE.md:93` | `core/paint/text_decoration_info.cc:130`（BSD） | 中 | S |
| `text-decoration-color` | D3/D4 §#text-decoration-color-property | **部分**。支持颜色但提前实化 currentColor，装饰传播时的颜色归属需专项验证。`htmlcss/compute.go:1348`；`htmlcss/filters.go:277` | LH:10139（BSD）；`core/paint/text_decoration_painter.cc:175`（BSD） | 中 | M |
| `text-decoration-thickness` | D4 §#text-decoration-thickness-property | **有偏差**。`auto` 与 `from-font` 都不设置数值；不能保留不同策略。`htmlcss/compute.go:1353` | `core/paint/text_decoration_info.cc:698`、`:719`（BSD） | 中 | M |
| `text-underline-offset` | D4 §#underline-offset | **部分**。有继承与显式值；auto、百分比、不同 decorating box 的完整行为未验证。`htmlcss/compute.go:1039`、`:1361` | `core/paint/text_decoration_info.cc:615`（BSD） | 中 | S |
| `text-underline-position` | D3/D4 §#text-underline-position-property | **缺失**。`htmlcss/compute.go:97` | LH:10560（BSD） | 中 | M |
| `text-decoration-skip-ink` | D4 §#text-decoration-skip-ink-property | **缺失**。decoration paint 无 skip-ink 策略。`htmlcss/compute.go:97`、`:1879` | `core/paint/text_decoration_painter.cc:159`（BSD） | 中 | M |
| decoration `inset`、skip/self/box/spaces | D4 §#text-decoration-inset-property、§#text-decoration-skipping | **缺失**。`htmlcss/compute.go:97` | LH:10170、LH:10223（BSD）确认 inset/spaces；其他新增值未核实 | 低 | M |
| `text-shadow` | D3 §#text-shadow-property | **部分**。多层、blur、继承已接入；负 blur 被当作无 blur 接受，未拒绝声明。`htmlcss/filters.go:239`、`:266`；`htmlcss/apply.go:924` | LH:10454（BSD）；`core/paint/text_decoration_painter.cc:161`（BSD） | 中 | S |
| `text-emphasis`、style/color/position/skip | D3/D4 §#emphasis-marks、§#text-emphasis-style-property、§#text-emphasis-color-property、§#text-emphasis-position-property；D4 §#text-emphasis-skip | **缺失于 CSS 链**。文本模型未携带 emphasis。`htmlcss/compute.go:94` | CS:800（LGPL）；LH:12376（BSD）；skip 新值未核实 | 中 | M |

### 2.4 颜色

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| named colors、transparent、hex 3/4/6/8 | C4 §#named-colors、§#transparent-color、§#hex-notation | **部分**。相关入口与数据存在；所有 named 值和边界无效输入未逐项动态验证。`htmlcss/values.go:14`、`:79`、`:218` | PU:2321（BSD）；完整 fast path 未核实 | 高 | S |
| legacy/modern `rgb()`、`rgba()` | C4 §#rgb-functions、§#color-syntax-modern | **有偏差**。按分隔字符拆分，允许多余字段；非法 channel 转 0，非法 alpha 可能保留 1。`htmlcss/values.go:262`、`:271`、`:281` | `core/css/properties/css_color_function_parser.cc:209`（BSD） | 高 | M |
| `hsl()`、`hsla()` | C4 §#the-hsl-notation、§#hue-syntax | **有偏差**。hue 转 int 丢失小数；仅去 `deg`，不能完整处理角度单位；grammar 宽松。`htmlcss/values.go:108`、`:144` | `core/css/properties/css_color_function_parser.cc:47`、`:209`（BSD） | 高 | M |
| `hwb()` | C4 §#the-hwb-notation | **部分**。已实现转换，文档“无 hwb”失实；无严格 token 校验。`htmlcss/color4.go:80`、`:102`、`:130` | `core/css/properties/css_color_function_parser.cc:47`（BSD） | 中 | M |
| `lab()`、`lch()`、`oklab()`、`oklch()` | C4 §#specifying-lab-lch、§#specifying-oklab-oklch | **部分/有偏差**。立即转为 clipped sRGB，原空间及越界信息丢失；数字转换忽略错误。`htmlcss/color4.go:85`、`:99`、`:120` | `core/css/properties/css_color_function_parser.cc:47`、`:194`（BSD） | 高 | L |
| `color()` 全部 predefined spaces | C4 §#color-function、§#predefined | **缺失**。parseColor4 switch 无 `color`。`htmlcss/color4.go:79` | `core/css/properties/css_color_function_parser.cc:71`、`:180`（BSD）；部分新空间受 runtime flag 控制 | 高 | L |
| `none`/missing components、channel math | C4 §#missing、§#interpolation-missing | **有偏差**。值被普通 float/0 取代，不能保留 missing；calc channel 无 AST。`htmlcss/color4.go:120` | `core/css/properties/css_color_function_parser.cc:209`、`:218`、`:299`（BSD） | 中 | L |
| `color-mix()` | C5 §#color-mix、§#color-mix-space、§#color-mix-percent-norm | **有偏差**。无论声明何空间都按 sRGB；只接三段参数，未验证首段；缺默认 Oklab、多色与 hue 方法。`htmlcss/color4.go:220`、`:224`、`:245`、`:261` | PU:2157、PU:2174、PU:2188（BSD）；多色受 flag 控制 | 高 | L |
| relative colors | C5 §#relative-colors、§#relative-syntax | **缺失**。无 origin/channel 表达式模型。`htmlcss/color4.go:74`、`:79` | `core/css/properties/css_color_function_parser.cc:163`、`:196`（BSD） | 高 | L |
| `currentColor` 与延迟求值 | C4 §#currentcolor-color、§#resolving-color-values | **有偏差**。直接文本替换成 rgba，并改写 raw map；无法保留依赖，也会扫描非颜色语境。`htmlcss/compute.go:1210`；`htmlcss/filters.go:277` | `core/css/style_color.h:79`、`:83`、`:299`（BSD） | 高 | L |
| system colors | C4 §#css-system-colors | **缺失**。named map 无 system palette，函数解析也不识别。`htmlcss/values.go:14`、`:85` | `core/css/style_color.h:60`、`:282`、`:308`（BSD） | 高 | M |
| `color-scheme`、`light-dark()` | `css-color-adjust-1/Overview.bs` §#color-scheme-prop、§#color-scheme-resolution；C5 §#light-dark | **有偏差**。解析声明时直接替换为 light 分支，无法响应元素 scheme、继承或切换。`htmlcss/css.go:1459`；`htmlcss/color4.go:15`、`:67` | LH:2673、LH:2785；PU:890（BSD） | 高 | L |
| `contrast-color()`、relative alpha/`alpha()` | C5 §#contrast-color、§#relative-alpha | **缺失**。`htmlcss/color4.go:57`、`:79` | PU:2217、PU:2230（BSD） | 中 | M |
| `device-cmyk()`、custom profiles、`@color-profile` | C5 §#device-cmyk、§#custom-color、§#at-profile | **缺失**。无相应颜色类型/规则。`htmlcss/color4.go:79`；`htmlcss/css.go:474` | 未核实；不应据规范存在就宣称 Blink 已实现 | 低 | L |
| 色域映射、插值空间、premultiplied alpha | C4 §#gamut-mapping、§#interpolation、§#interpolation-alpha | **有偏差**。颜色入口提前裁剪，只有 color-mix 做局部预乘；动画颜色逐 RGBA 分量插值。`htmlcss/color4.go:99`、`:262`；`htmlcss/anim.go:394` | `core/css/css_gradient_value.cc:270`（BSD）；IM:291（BSD）；完整 gamut mapping 实现未核实 | 高 | L |

### 2.5 背景、边框、图像与绘制效果

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `background` shorthand | BG3/BG4 §#background | **部分**。颜色与第一图片来源分开猜测；没有完整分层 grammar。`htmlcss/compute.go:1415`、`:1444` | SH:519（BSD）；FL:63（LGPL） | 高 | L |
| `background-color` 与图片下面的底色 | BG3 §#background-color | **部分**。底色先于 shader 绘制已正确建链；完整 clip 和 root propagation 未完成。`widgets/box.go:811` | BP:58（BSD）；FL:126（LGPL） | 高 | M |
| 多背景图层、列表循环匹配 | BG3 §#layering；BG4 §#background-layers | **有偏差**。一般只有一个 Gradient/URL；只有 shorthand 中全为 gradient 的特殊路径支持多层，混合 URL/gradient 不通用。`htmlcss/compute.go:225`、`:245`；`htmlcss/background.go:121`、`:133` | FL:63、FL:80、FL:145（LGPL）；BP:75（BSD） | 高 | L |
| `background-image` | BG3 §#background-image | **部分**。gradient/URL 单值路径存在；不能完整保留 image list。`htmlcss/compute.go:1435` | FL:114、FL:145（LGPL） | 高 | M |
| `background-size` | BG3/BG4 §#background-size | **部分，覆盖文档滞后**。有 explicit、cover/contain、intrinsic sizing 复用；多层与所有百分比/auto 组合未验证。`htmlcss/background.go:63`；`htmlcss/masking.go:746`、`:775` | FL:137（LGPL）；BP:1333（BSD） | 高 | M |
| `background-position` | BG3/BG4 §#background-position | **部分**。已有剩余空间上的 len/pct 定位；多层、axis longhands、全部 edge-offset grammar 未完成。`htmlcss/background.go:81`；`htmlcss/masking.go:163` | FL:115、FL:117（LGPL） | 高 | M |
| `background-repeat` | BG3/BG4 §#background-repeat | **有偏差**。repeat/no-repeat 两轴存在；space/round 被当普通 repeat。`htmlcss/background.go:94`；`htmlcss/masking.go:733` | FL:55、FL:128（LGPL）；BP:1333（BSD） | 高 | M |
| `background-attachment` | BG3/BG4 §#background-attachment | **缺失**。背景 applier 没有 attachment 行为。`htmlcss/background.go:65` | FL:123（LGPL）；BP:1512（BSD） | 高 | M |
| `background-origin` | BG3/BG4 §#background-origin | **部分**。已有 referenceBox；未统一到每层。`htmlcss/background.go:75`、`:81` | FL:127（LGPL） | 中 | M |
| `background-clip` | BG3/BG4 §#background-clip | **有偏差**。通常按 border shape 绘制；text clip 有 gradient 专用路径，非完整逐层 clip。`widgets/box.go:813`、`:824`；`htmlcss/el.go:5878`、`:7470` | FL:126（LGPL）；BP:1495（BSD） | 高 | M |
| BG4 position/repeat axis longhands | BG4 §#background-position-longhands、§#background-repeat-longhands | **缺失于现有 applier**。`htmlcss/background.go:65` | FL:115、FL:128（LGPL）；全部新语法支持未核实 | 中 | M |
| root/body/canvas 背景传播 | BG3 §#root-background、§#body-background | **未核实**。单元素背景模型已读，未完成 document canvas 传播链追踪。`htmlcss/compute.go:1412` | BP:1333（BSD）为相关 painter；传播入口未核实 | 高 | M |
| border color/width/style 与四边 shorthand | BG3 §#border-color、§#border-width、§#border-style、§#border-shorthands | **部分/有偏差**。web 模式有四边 width/color，但最后只保留一个 BorderStyle，不能表达四边不同 style。`htmlcss/compute.go:2050`、`:2147` | `core/paint/box_border_painter.cc:907`（BSD） | 高 | M |
| double/groove/ridge/inset/outset | BG3 §#border-style | **有偏差**。全部降级 solid。`htmlcss/compute.go:2266` | `core/paint/box_border_painter.cc:616`、`:723`、`:907`（BSD） | 中 | M |
| `border-radius` 百分比/椭圆/四角 | BG3 §#border-radius、§#corner-shaping | **部分，不能判缺失**。lenPct 与椭圆 path 已存在；不同 border/shadow 路径一致性未验证。`htmlcss/masking.go:26`、`:74`、`:1000` | BP:1185（BSD）；精确 radii 构造入口未核实 | 高 | M |
| radius overlap scaling | BG3 §#corner-overlap | **部分**。百分比/椭圆 path 路径已有全局最小比例缩放；纯绝对半径走其他路径，不能据此宣称所有路径通过。`htmlcss/masking.go:68`、`:81` | Blink 精确缩放实现未核实 | 中 | S |
| `border-image` 与 source/slice/width/outset/repeat | BG3 §#border-images、§#border-image-source、§#border-image-slice、§#border-image-width、§#border-image-outset、§#border-image | **缺失**。ComputedStyle 的 border 结构无 nine-slice image。`htmlcss/compute.go:122`、`:129` | LH:1626、LH:1649、LH:1678、LH:1713、LH:1742；CS:565（LGPL）；LH 为 BSD。最终 nine-piece painter 未核实 | 中 | L |
| `box-shadow` 列表、inset/spread | BG3 §#box-shadow | **部分**。多层顺序、inset、spread 已有；解析忽略未知 token、负 blur 校验不足。`htmlcss/effects.go:176`；`widgets/box.go:778`、`:838` | BP:281、BP:522（BSD） | 高 | M |
| box-shadow 省略颜色 | BG3 §#box-shadow | **有偏差**。规范默认 currentColor，代码默认黑色 alpha .35。`htmlcss/effects.go:213` | BP:281（BSD）；规范 `Overview.bs:3414`、`:3451` | 高 | S |
| linear gradients | I3/I4 §#linear-gradients | **部分**。角度/方向、多 stops 存在；全部几何和 invalid grammar 未验证。`htmlcss/effects.go:454`、`:626` | PU:3187（BSD）；`core/css/css_gradient_value.cc:556`（BSD） | 高 | M |
| radial gradients | I3/I4 §#radial-gradients | **有偏差**。shape/size/position 前缀被忽略，固定 radial fill。`htmlcss/effects.go:548`、`:569` | PU:3055（BSD）保存 shape、size、position | 高 | M |
| conic gradients | I4 §#conic-gradients | **部分**。from/at/角度 stops 已有；无完整插值和验证。`htmlcss/effects.go:509` | PU:3265（BSD） | 中 | M |
| repeating gradients | I3/I4 §#repeating-gradients | **部分**。dispatcher 仅处理 repeating-linear；radial/conic repeating 缺失。`htmlcss/effects.go:490` | PU:3590、PU:3625（BSD） | 中 | M |
| stops fixup、双位置、hints | I3/I4 §#color-stop-syntax、§#color-stop-fixup；I4 §#coloring-gradient-line | **部分**。线性/径向有双位置和未指定 stop 分配；无颜色的 hint 被跳过。conic 使用另一套简化 stops。`htmlcss/effects.go:541`、`:584`、`:771` | PU:2943；`core/css/css_gradient_value.cc:270`（BSD） | 高 | M |
| gradient interpolation space/hue | I4 §#color-interpolation；C4 §#hue-interpolation | **缺失**。gradientSpec 不保留空间/hue 方法，颜色已转 sRGB。`htmlcss/effects.go:465`；`htmlcss/color4.go:99` | PU:3200；`core/css/css_gradient_value.cc:556`（BSD） | 高 | M |
| `image-set()` | I4 §#image-set-notation | **缺失**。背景只选 gradient/URL。`htmlcss/compute.go:1435` | `core/css/css_image_set_value.cc:49`（BSD）按类型/分辨率筛选 | 高 | M |
| `image()`、`cross-fade()`、`element()`、`stripes()` | I4 §#image-notation、§#cross-fade-function、§#element-notation、§#stripes | **缺失于 CSS image 模型**。`htmlcss/compute.go:1435` | PU:3590 为相关 image dispatch（BSD）；各新功能完整支持未核实 | 中 | L |
| `image-rendering` | I3 §#the-image-rendering | **缺失于 CSS 链**。图片 widget 只有 image/fit。`widgets/basic.go:538` | LH:5560（BSD）；实际采样策略未核实 | 中 | M |
| `image-orientation`、`image-resolution` | I3 §#the-image-orientation；I4 §#the-image-resolution | **未核实**。CSS image widget 未见字段；未追踪解码层 EXIF 和 density 处理。`widgets/basic.go:538` | 未核实 | 中 | M |
| `object-fit` | I3/I4 §#the-object-fit | **有偏差**。scale-down 等同 contain，none 落到 stretch。`htmlcss/el.go:4874` | LH:7523（BSD）；实际 replaced layout 算法未核实 | 高 | S |
| `object-position` | I3 §#the-object-position | **部分/有偏差**。SVG 有 position；raster Image 固定居中，无 position 字段。`htmlcss/svgimage.go:82`；`widgets/basic.go:538`、`:580` | LH:7531（BSD） | 高 | M |
| `opacity` 与子树分组 | C4 §#transparency | **部分**。0 有 CSS 特判，0–1 有离屏层；百分比/math 被 parseFloat 拒绝，opacity 0 没被 applyStacking 判为 context。`htmlcss/effects.go:225`；`htmlcss/el.go:5860`；`widgets/box.go:496`；`htmlcss/apply.go:1092` | IM:258（BSD）；CS:1515（LGPL）仅相关 style 结构；paint property 入口未核实 | 高 | M |
| `filter` 函数列表与 `url()` | `filter-effects-1/Overview.bs` §#FilterProperty、§#supported-filter-functions | **部分/有偏差**。常见函数已实现；未知/无效函数被跳过，未整体拒绝；无 SVG URL filter。`htmlcss/filters.go:23`、`:29`、`:59` | LH:4363、LH:4371（BSD） | 高 | M |
| drop-shadow 省略颜色 | Filter Effects 1 §#supported-filter-functions | **有偏差**。固定 black alpha .5；不是当前颜色。`htmlcss/filters.go:86` | LH:4371、PU:2321（BSD）；最终 filter builder 未核实 | 中 | S |
| `backdrop-filter`、Backdrop Root | `filter-effects-2/Overview.bs` §#BackdropFilterProperty、§#BackdropRootTriggers | **部分**。有读取 backdrop 的 canvas hook；完整 Backdrop Root 截止、坐标和 nesting 行为未核实。`htmlcss/compute.go:1485`；`widgets/box.go:481` | LH:1031、LH:1039（BSD）；完整 property tree 路径未核实 | 高 | L |
| `mix-blend-mode`、`background-blend-mode` | `compositing-1/Overview.bs` §#mix-blend-mode、§#background-blend-mode | **缺失于 CSS 元素链**。canvas 有 blend 不等于 CSS 属性支持。`htmlcss/apply.go:1079`；`htmlcss/background.go:158` | LH:7515（BSD）；FL:136（LGPL） | 高 | L |
| `isolation` | Compositing 1 §#isolation、§#isolatedgroups | **部分**。只设置 StackingContext，未核实独立 compositing group 语义。`htmlcss/apply.go:1094` | CS:1835（LGPL）；LH:6402（BSD） | 中 | M |
| `clip-path` basic shapes/path/geometry box | `css-masking-1/Overview.bs` §#the-clip-path | **部分**。有 inset/circle/ellipse/polygon/path；SVG `url()` 明确拒绝。`htmlcss/masking.go:291`、`:320`、`:417` | LH:2470（BSD）接受 URL 与 geometry/basic-shape | 高 | M |
| `mask`/`mask-image` 多层 | Masking 1 §#the-mask-image、§#the-mask、§#layering | **部分**。只取第一层。`htmlcss/masking.go:651`、`:699` | FL:63、FL:145（LGPL）；BP:1394（BSD） | 高 | L |
| mask size/position/repeat/origin | Masking 1 §#the-mask-size、§#the-mask-position、§#the-mask-repeat、§#the-mask-origin | **部分**。有几何解析；space/round 降级 repeat，多层无模型。`htmlcss/masking.go:705`、`:713`、`:722`、`:733` | FL:115、FL:127、FL:128、FL:137（LGPL） | 中 | M |
| `mask-mode`、`match-source` | Masking 1 §#the-mask-mode、§#MaskValues | **部分/有偏差**。luminance 有近似变换；match-source 不按 source 类型选择。`htmlcss/masking.go:672`、`:727`、`:927` | FL:129（LGPL）；BP:1290（BSD） | 中 | M |
| `mask-clip`、`mask-composite` | Masking 1 §#the-mask-clip、§#the-mask-composite | **缺失**。clip 固定 border-box；composite token 被忽略。`htmlcss/masking.go:678`、`:891` | FL:126、FL:132（LGPL）；BP:1284（BSD） | 中 | M |
| `mask-border-*`、SVG `<mask>` reference | Masking 1 §#the-mask-border、§#MaskElement | **缺失/未核实**。无 mask-border 数据；SVG 文件当 vector image 不等于引用 `<mask>` 语义。`htmlcss/masking.go:627`、`:911` | CS:765（LGPL）；BP:1394（BSD）；完整 mask-border 标准名支持未核实 | 中 | L |

### 2.6 变换、UI 与交互绘制

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 2D transform list、顺序与百分比 | `css-transforms-1/Overview.bs` §#transform-functions、§#transform-function-lists | **部分**。有 ordered ops 与 box-size 解析；invalid function/参数可能被跳过或使用默认值，缺整体合法性。`htmlcss/effects.go:43`、`:238`、`:245`、`:350` | `core/css/resolver/transform_builder.cc:131`、`:353`（LGPL） | 高 | M |
| 3D functions、matrix3d | `css-transforms-2/Overview.bs` §#three-d-transform-functions、§#3d-transform-rendering | **有偏差**。translateZ/perspective 无效果，rotateX/Y 变 cosine scale，matrix3d 截取 2D 系数。`htmlcss/effects.go:278`、`:292`、`:344` | `core/css/resolver/transform_builder.cc:244`、`:295`、`:332`（LGPL） | 高 | L |
| `transform-origin` | Transforms 1 §#transform-origin-property | **有偏差**。仅关键词/%，length 不解析，z 不保存；单关键词轴语义也被简化。`htmlcss/effects.go:413` | IM:407（BSD）；CS 相关字段已存在，最终 resolver 未核实 | 高 | M |
| `transform-box` | Transforms 1 §#transform-box | **缺失**。变换模型没有 reference-box 选择。`htmlcss/effects.go:43`、`:413` | 精确实现未核实 | 中 | M |
| individual `translate`、`rotate`、`scale` | Transforms 2 §#individual-transforms | **部分/有偏差**。顺序已实现；translate z 忽略，rotate 只取最后 angle、轴丢失，scale 仅前两数。`htmlcss/effects.go:381`；`htmlcss/compute.go:1474` | LH:8808、LH:8965；IM:403、IM:425（BSD） | 高 | M |
| `perspective`/origin、`transform-style`、`backface-visibility` | Transforms 2 §#perspective-property、§#perspective-origin-property、§#transform-style-property、§#backface-visibility-property | **缺失**。二维 Matrix 无 3D context。`htmlcss/effects.go:278`、`:344` | `core/css/resolver/transform_builder.cc:332`（LGPL）仅 perspective function；其余完整 rendering context 未核实 | 高 | L |
| transform 与 hit-test/包含块/overflow 的一致性 | Transforms 1 §#transform-rendering | **未核实完整性**。已有 paint transform 与 stacking 标记，但未完成所有坐标/containing-block 链检查。`widgets/box.go:468`；`htmlcss/apply.go:1092` | 完整 Blink 链未核实 | 高 | L |
| `outline`、width/color/style | `css-ui-4/Overview.bs` §#outline、§#outline-width、§#outline-color、§#outline-style | **有偏差**。parser 识别 style，但 ComputedStyle 不保留 style，最终总画实线 stroke。`htmlcss/compute.go:1751`、`:1786`；`htmlcss/el.go:5895` | LH:7754、LH:7844、LH:7895（BSD） | 高 | M |
| `outline-offset`、outline 合成顺序 | UI4 §#outline-offset；Transforms 1 §#transform-rendering；C4 §#transparency | **缺失/有偏差**。无 offset；outline 在 Box.Draw 完成后画，脱离该 Box 的 transform/filter/opacity 包装。`htmlcss/el.go:5893`、`:5899`；`widgets/box.go:466` | LH:7828（BSD）；完整 outline painter 入口未核实 | 高 | M |
| `visibility` 继承、后代恢复、collapse | `css2/Overview.bs` §#visibility | **有偏差**。hidden/collapse 同 bool；父 El 在绘制前返回，visible 后代无法恢复。`htmlcss/compute.go:1158`；`htmlcss/el.go:5866` | CS:1905（LGPL）；IM:369（BSD）；table collapse 算法未核实 | 高 | M |
| `cursor` keywords、`none`、URL/hotspot | UI4 §#cursor、§#predefined-cursors | **有偏差**。URL 跳过；none/wait/grab 等映射 default，`none` 不隐藏。`htmlcss/compute.go:2402`、`:2425` | LH:3587、LH:3705（BSD） | 中 | M |
| `pointer-events` | UI4 §#pointer-events-control | **部分**。继承和 auto 后代重新开放设计存在；所有未知值都转可命中，invalid 处理不正确，完整 hit-test 未核实。`htmlcss/compute.go:1136`；`htmlcss/apply.go:515` | LH:8612（BSD） | 高 | S |
| `accent-color` | UI4 §#widget-accent | **部分**。保存 inherited color 并应用到若干控件；所有控件与对比度策略未核实。`htmlcss/compute.go:1213`；`htmlcss/apply.go:710` | LH:7765（BSD）；CS:950（LGPL） | 中 | M |
| `caret-color` | UI4 §#caret-color | **部分**。contenteditable 绘制从 raw 读取，未进入统一 inherited computed 字段；Input/TextArea 一致性未核实。`htmlcss/edit_view.go:482` | LH:2285、LH:2345（BSD）；CS:940（LGPL） | 中 | M |
| `appearance` | UI4 §#appearance-switching | **部分**。已核实的 none 应用仅 Select 的 NoAppearance；auto/base/base-select 和其他控件未完整接通。`htmlcss/apply.go:704` | Blink 对全部新值与平台主题路径未核实 | 高 | M |
| `scrollbar-color` | `css-scrollbars-1/Overview.bs` §#scrollbar-color | **部分**。thumb/track 与 auto 已应用；forced colors、viewport 与系统 scheme 联动未核实。`htmlcss/compute.go:1226`；`htmlcss/popup_palette.go:104` | LH:9087、LH:9115（BSD） | 中 | M |
| `scrollbar-width` | Scrollbars 1 §#scrollbar-width | **有偏差**。none 隐藏；thin 与 auto 使用相同宽度。`htmlcss/compute.go:1221`；`htmlcss/popup_palette.go:109` | LH:9205（BSD）；平台实际尺寸未核实 | 中 | S |

### 2.7 动画与过渡

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| keyframe selectors、重复 offset 合并、范围与 invalid | `css-animations-1/Overview.bs` §#keyframes | **部分/有偏差**。只排序 frames，不见 0–1 范围拒绝；重复 offset 未合并成规范的 property-specific frame。`htmlcss/anim.go:33`、`:68`、`:870` | CA:410、CA:580、CA:640（BSD） | 高 | M |
| keyframe 值的 CSS 解析、shorthand、var、继承 | Animations 1 §#keyframes | **有偏差**。只有三个 property 专门解析，未通过统一 computed-value resolver。`htmlcss/anim.go:422` | CA:522、CA:673（BSD） | 高 | L |
| keyframe 内 easing | Animations 1 §#timing-functions | **缺失**。插值只用 animation spec 的 easing。`htmlcss/anim.go:901` | CA:610（BSD） | 高 | M |
| animation 全部 Level 1 longhands/shorthand/list matching | Animations 1 §#animation-definition、§#animation | **部分**。字段与解析存在，完整 invalid/list matching 未验证；按 name map 复用会丢同名多实例的身份。`htmlcss/anim.go:178`、`:280`、`:626` | SH:285；CA:1969（BSD） | 高 | M |
| duration/delay/iteration/direction/fill/play-state | Animations 1 对应 §#animation-duration 至 §#animation-fill-mode | **部分**。已有采样与 pause，不能据存在判全边界合规。`htmlcss/anim.go:476`、`:794`、`:838` | CA:1969、CA:2161（BSD） | 高 | M |
| cubic-bezier easing | `css-easing-1/Overview.bs` §#cubic-bezier-easing-functions | **有偏差**。有数值求解，但没有拒绝 x1/x2 越界。`htmlcss/anim.go:122` | PU:429、PU:453（BSD） | 中 | S |
| steps、jump-*、边界 before flag | Easing 1 §#step-easing-functions、§#step-easing-algo | **有偏差**。仅根据是否包含 start 选择 ceil/floor；jump-none/jump-both 语义缺失，step-start 在精确边界也需修正。`htmlcss/anim.go:117`、`:136` | PU:359、PU:387、PU:413（BSD） | 高 | M |
| transition longhands/shorthand/list 数量 | `css-transitions-1/Overview.bs` §#transition-property-property、§#transition-shorthand-property | **部分/有偏差**。列表长度由首次建立的 out 决定，而非以 property list 统一展开。`htmlcss/anim.go:217`、`:239` | SH:5691（BSD）；CA:2770（BSD） | 高 | M |
| transition 触发：before/after computed style | Transitions 1 §#starting | **有偏差**。比较 raw specified string，继承/环境导致的 computed 改变可漏掉，同值不同写法可误触发。`htmlcss/anim.go:575`、`:580` | CA:2803、CA:2846、CA:2848（BSD） | 高 | L |
| transition cancellation、completed set、反向缩短 | Transitions 1 §#starting、§#reversing、§#complete | **部分/有偏差**。已有 cancel/current sample；无规范 reversing-adjusted value/shortening factor，移除 transition spec 后的完整取消条件未核实。`htmlcss/anim.go:568`、`:595` | CA:2832、CA:2980、CA:2994（BSD） | 高 | L |
| number/length/percentage/font 插值 | `web-animations-1/Overview.bs` §#animation-types；各属性 Animation type | **缺失，opacity 除外**。width/height/color 等只检测并发事件，不实际插值。`htmlcss/anim.go:362`、`:366`、`:768` | IM:140、IM:258、IM:279、IM:348（BSD） | 高 | L |
| color 插值 | C4 §#interpolation-alpha；Web Animations §#animation-types | **有偏差**。只有 background-color，普通 RGBA 直接 lerp，无颜色空间与预乘。`htmlcss/anim.go:394` | IM:291（BSD）；具体 CSSColorInterpolationType 算法未完整核实 | 高 | M |
| transform 插值 | Transforms 1 §#interpolation-of-transforms、§#interpolation-of-2d-matrices；Transforms 2 §#matrix-interpolation | **有偏差**。最终 resolved matrix 系数直接 lerp，不是按兼容函数/矩阵分解插值。`htmlcss/anim.go:395`；`htmlcss/effects.go:58` | `core/animation/css_transform_interpolation_type.cc:26`、`:184`（BSD） | 高 | L |
| shadow/filter/image/position/radius/shape 插值 | Web Animations §#animation-types；Filter Effects 1 §#interpolation-of-filters；I4 §#interpolation | **缺失**。animatedProps 只有三个。`htmlcss/anim.go:362` | IM:329、IM:334、IM:381、IM:396、IM:412（BSD）；各类型细节未逐一验证 | 高 | L |
| visibility/discrete/non-animatable 处理 | Web Animations §#animation-types；Transitions 1 §#starting | **有偏差**。非插值属性也可报告 transitionend，不能等同规范的 transitionability 判断。`htmlcss/anim.go:14`、`:366`、`:774` | CA:2863、CA:2890；IM:369（BSD） | 高 | M |
| effect stack、优先级、underlying value | Web Animations §#the-effect-stack、§#effect-composition | **部分**。有 animation 后 transition 覆盖的 map；没有通用 property effect stack，动画值直接写 Box。`htmlcss/anim.go:736`、`:1000` | CA:3700、CA:3730、CA:3752（BSD） | 高 | L |
| lifecycle events、elapsedTime、负 delay | Animations 1 §#events；Transitions 1 §#transition-events | **部分**。事件 hook 已有；因 unsupported property 也发事件，不能依赖当前事件语义；顺序/elapsed 全边界未核实。`htmlcss/anim.go:548`、`:760`、`:774` | CA:1969、CA:2694（BSD）；具体 event delegate 未完整核实 | 高 | M |

### 2.8 UA stylesheet

q-browser 的额外 UA CSS 只有 root 字体、template、popover、iframe 四组规则，经 UA origin 注册；不能假定它补齐了 `htmlcss/ua.go` 的字体、颜色和 bidi 缺口。证据：`q-browser/internal/browser/ua.go:12`、`:21`。

| 特性 | 规范出处 | 现状及证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| body、p、h1–h6 默认字号/间距 | HTML `source` §Rendering → Sections and headings、Lists | **部分**。常见值已对应；logical axes、quirks、更新的 heading 模型未完整核实。`htmlcss/ua.go:261`、`:359` | `core/html/resources/html.css:57`、`:187`（LGPL） | 高 | M |
| b/strong、big/small | HTML §Rendering → Phrasing content | **有偏差**。b/strong 用 bold 而非 bolder，big 固定 1.2em；相对 weight 算法也有偏差。`htmlcss/ua.go:275`、`:292`；`htmlcss/compute.go:2448` | `core/html/resources/html.css:187` 为字号相关 UA；这些 phrasing 规则精确行未核实；HTML `source:154816` 已确认 | 中 | S |
| sub/sup | HTML §Rendering → Phrasing content | **部分/有偏差**。UA 有 super/sub，但 inlineVAlignOf 不处理它们；line-height reset 也未与规范完整对应。`htmlcss/ua.go:294`；`htmlcss/apply.go:98` | Blink 精确 sub/sup layout 实现未核实 | 中 | M |
| link、visited、active、无 href anchor | HTML §Rendering → Phrasing content | **有偏差**。所有 `a` 获得蓝色/下划线/pointer，非 `:link` 条件；visited/active UA 颜色缺失。`htmlcss/ua.go:302` | `core/html/resources/html.css:1849`、`:1855`（LGPL） | 高 | M |
| `:focus-visible` UA outline | HTML §Rendering → Phrasing content | **缺失于 UA 规则**。内置 UA 无通用规则，按钮说明要求作者自行添加。`htmlcss/ua.go:243`；`htmlcss/COVERAGE.md:52` | `core/html/resources/html.css:1719`（LGPL） | 高 | S |
| `mark`、abbr/acronym decoration | HTML §Rendering → Phrasing content | **部分**。abbr[title] 有 web-mode 分支；mark 无默认黄底，acronym 对应规则未见。`htmlcss/ua.go:226`、`:247`、`:257` | Blink 对这些规则精确行未核实；HTML `source:154836`、`:154838` 已确认 | 中 | S |
| ruby/rt/rp | HTML §Rendering → Phrasing content | **缺失于正确 UA box 模型**。全被作为普通 inline/foldable tag。`htmlcss/ua.go:134`；`htmlcss/apply.go:89` | `core/html/resources/html.css:1869`、`:1873`、`:1882`（LGPL） | 高 | L |
| bidi UA、bdi/bdo、dir=auto | HTML `source` §#bidi-rendering | **缺失/部分**。只处理 dir=ltr/rtl，无 isolate/isolate-override/plaintext UA 模型。`htmlcss/compute.go:1007`；`htmlcss/ua.go:132` | `core/html/resources/html.css:1942`、`:1946`（LGPL） | 高 | L |
| form-control 字体、颜色、appearance、平台主题 | HTML §Rendering → Form controls | **部分/有偏差**。Arial/13.3333px/固定边框颜色大量硬编码，不是 system font、scheme 与平台 theme 解析。`htmlcss/ua.go:249`、`:336` | `core/html/resources/html.css:419`、`:424`、`:896`（LGPL）；native theme 完整链未核实 | 高 | L |
| table UA 字体/对齐/默认 padding | HTML §Rendering → Tables | **部分/有偏差**。caption 添加 6px padding，thead/tfoot 统一 row-group，col/colgroup 不建标准类型。`htmlcss/ua.go:194`、`:200`、`:277`、`:285` | `core/html/resources/html.css:256`、`:268`、`:279`、`:310`（LGPL） | 中 | M |
| UA 默认字体与用户设置 | HTML §Rendering → Phrasing content；F4 §#font-family-prop | **部分**。browser 硬编码 Times/root 16px 和一组平台 family 映射。`q-browser/internal/browser/ua.go:13`；`q-browser/internal/browser/init.go:24` | FB:61、FB:67（LGPL）从 settings 解析 | 中 | M |

## 3. 结构性问题

### 3.1 字体请求在 shaping 之前被过度简化

`ComputedStyle.FontFamily string`、`Italic bool` 和独立 weight 不能表示 CSS 的 ordered family list、width/style ranges、unicode-range、synthesis、palette 和 per-face overrides。提前选 family、提前删除 Unicode 分片以后，下层 shaper 无法恢复作者意图。证据：`htmlcss/compute.go:48`、`:2510`；`q-browser/internal/doc/fonts.go:187`；`internal/typeset/font_registry.go:488`。

Blink 将字体请求、face capabilities、segmented font data 和 fallback iterator 分离：

- width→style→weight 分阶段比较：`platform/fonts/font_selection_algorithm.cc:137`（BSD）。
- 同一 composite face 保留每个 Unicode range：`core/css/css_segmented_font_face.cc:127`（BSD）。
- 按待排字符继续遍历字体候选：`platform/fonts/font_fallback_iterator.cc:122`（BSD）。
- font builder 保存不同排版控制：FB:144、FB:181、FB:247（LGPL）。

这对应 F4 §#font-style-matching、§#cluster-matching、§#font-feature-variation-resolution。重做应定义可传递的完整 font request 与 document font set，而非继续给 `firstFontFamily()` 增加例外。现有 go-text shaping 与 registry 可以保留，通过 root facade 接受新模型。

### 3.2 specified、computed、used value 缺少稳定边界

当前 raw 字符串表既参与继承、shorthand、currentColor，又被字体单位和颜色替换改写；数值转换经常直接产生 float。证据：`htmlcss/compute.go:993`、`:1005`、`:1210`、`:1253`；`htmlcss/css.go:1459`；`htmlcss/color4.go:99`。

结果是一整类问题：

- `normal` 与 0、auto 与具体数值被合并。
- `currentColor` 与颜色空间依赖被提前消除。
- 非法 channel/函数可能静默降级。
- 动画无法比较和插值真正的 computed value。

Blink 用 `StyleColor` 保留 currentColor、unresolved function 和 theme context，用 `FillLayer` 区分 specified/computed/used list，用 interpolation types 转换计算值。证据：`core/css/style_color.h:60`、`:79`、`:126`（BSD）；FL:63、FL:182（LGPL）；CA:2846、CA:2863（BSD）。规范依据为 C4 §#resolving-color-values、BG3 §#layering、Transitions 1 §#starting。

应建立类型化 CSS 值及明确的解析失败结果。不能让“解析失败”自动变成 0、默认色或忽略单个函数。

### 3.3 原生 `Style` merge 约定不能承担 CSS 计算样式

root `Style` 的约定有意把零当作未指定，`MergeFont()` 也无法用 false 清除 italic、用 0 覆盖 size。证据：`style.go:9`；`internal/gfx/fontspec.go:51`、`:63`、`:74`。CSS 侧目前使用多种额外 flag 和特殊绘制分支补偿：`htmlcss/compute.go:62`、`:120`、`:223`；`htmlcss/el.go:5857`。

CSS 合法零值、transparent、normal 和 auto 应在 CSS→widget 边界之前已区分。Blink 的颜色 discriminator、font description 和 per-layer set flags 提供了相应设计依据：`core/css/style_color.h:83`（BSD）、FB:117（LGPL）、FL:153（LGPL）。规范依据为 F4 §#font-size-prop、C4 §#transparency、BG3 §#background-color。

建议保留原生 Style 的应用接口，但引入明确的 resolved CSS application 数据，避免继续通过原生 merge 推断 CSS 是否声明。

### 3.4 背景、遮罩与图像缺少统一层列表

现有模型是一个 gradient、一个 URL、一个 mask，再为“全 gradient shorthand”增加特殊多层路径。`background-size` 存在时又走不同路径。证据：`htmlcss/compute.go:225`、`:245`；`htmlcss/background.go:12`、`:32`、`:121`；`htmlcss/masking.go:651`。

Blink 的 `FillLayer` 保存每层 image、position、size、repeat、origin、clip、attachment、mask mode 和 composite；列表补齐与绘制次序是共享机制。证据：FL:63、FL:114、FL:145（LGPL）；BP:58、BP:75（BSD）。规范依据为 BG3 §#layering 和 Masking 1 §#layering。

应先建通用 layer list，再扩展 image 类型。否则 mixed backgrounds、mask-composite、逐层 clip 和 image-set 会持续互相破坏。

### 3.5 CSS 绘制不是若干独立 widget 特效的叠加

`Box.Draw()` 已按 filter→clip→mask→opacity 进行离屏包装，但 outline 和 contenteditable caret 在外面另画；visibility hidden 则直接停止整个子树。证据：`widgets/box.go:455`、`:496`；`htmlcss/el.go:5866`、`:5893`、`:5906`。

Blink 在背景和文字绘制中使用统一的 layer/fragment 上下文，装饰通过 applied decoration 集合绘制。证据：BP:58、BP:1333（BSD）；`core/paint/text_decoration_painter.cc:148`、`:163`（BSD）。规范依据为 Compositing 1 §#compositingandblendingorder、Transforms 1 §#transform-rendering、D3 §#line-decoration。

应先明确一个元素的完整绘制内容、effect group、ink overflow 和 hit geometry，再实现 blend/backdrop/3D。此次未完整核实 Blink paint property tree，不能把这些已读 painter 当作其全部架构证明。

### 3.6 动画以 raw string 和三个特效属性为中心

transition 比较 specified string，keyframe 绕过统一计算值解析；非插值属性仍发送结束事件，矩阵直接按系数插值。证据：`htmlcss/anim.go:362`、`:389`、`:422`、`:580`、`:768`。

Blink 将 before/after computed style、transitionability、property interpolation types、effect stack 和反向缩短状态分开。证据：CA:2846、CA:2863、CA:2980、CA:3700；IM:140、IM:291、IM:329（均 BSD）。规范依据为 Transitions 1 §#starting、§#reversing，Web Animations §#the-effect-stack、§#animation-types。

应先建立 property metadata 与计算值插值接口，再让 CSS animation/transition 和 compositor 共用它。无需为每个新属性再写一套 `animVal` 特判。

### 3.7 UA 规则、环境与平台设置分散

UA 一部分在 Go switch，一部分在 browser CSS，一部分在 backing widgets 的原生默认值。字体、颜色和 appearance 因而不能统一响应环境。证据：`htmlcss/ua.go:243`；`q-browser/internal/browser/ua.go:12`；`htmlcss/apply.go:683`、`:704`。

Blink 的 UA CSS 使用 system/theme 值，font builder 从 settings 解析默认字体，system color 有独立 theme context。证据：`core/html/resources/html.css:1719`、`:1849`（LGPL）；FB:67（LGPL）；`core/css/style_color.h:60`（BSD）。规范依据为 HTML §Rendering、Color Adjust 1 §#color-scheme-resolution。

重做应提供 document environment，统一用户字体、used color scheme、system palette 和控件主题。应按规范和独立测试编写 MIT 实现；**不得逐行翻译 LGPL 的 UA CSS、font builder 或 computed style 代码。**

## 4. WPT

### 4.1 本地目录计数

计数根目录为：

`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`

递归统计实际文件。文档扩展名包括 `.html/.htm/.xhtml/.xht/.svg`；testharness 按内容引用 `testharness.js` 识别，reftest 按 `<link rel=match/mismatch>` 识别。两类在这些文档中没有交集。“其他文档”包含 reference、support、manual、crashtest 等，**不能当作可运行测试数**。JS 生成测试另计，文件数也不等于子断言数。

| 目录 | 全部文件 | 文档 | testharness 文档 | reftest 文档 | 其他文档 |
|---|---:|---:|---:|---:|---:|
| `css-fonts` | 2549 | 913 | 177 | 386 | 350 |
| `css-font-loading` | 53 | 43 | 25 | 7 | 11 |
| `css-text` | 3180 | 3056 | 379 | 1555 | 1122 |
| `css-text-decor` | 749 | 727 | 48 | 339 | 340 |
| `css-color` | 553 | 531 | 72 | 308 | 151 |
| `css-color-adjust` | 72 | 66 | 15 | 25 | 26 |
| `css-backgrounds` | 1554 | 1410 | 132 | 720 | 558 |
| `css-borders` | 367 | 342 | 85 | 129 | 128 |
| `css-images` | 925 | 826 | 45 | 494 | 287 |
| `css-transforms` | 1324 | 1257 | 108 | 799 | 350 |
| `filter-effects` | 735 | 677 | 36 | 371 | 270 |
| `compositing` | 174 | 154 | 18 | 60 | 76 |
| `css-masking` | 857 | 829 | 67 | 388 | 374 |
| `css-animations` | 328 | 308 | 131 | 37 | 140 |
| `css-transitions` | 272 | 208 | 128 | 6 | 74 |
| `css-easing` | 23 | 15 | 13 | 0 | 2 |
| `css-ui` | 1672 | 1450 | 115 | 963 | 372 |
| `css-scrollbars` | 112 | 109 | 25 | 31 | 53 |
| `css-writing-modes` | 2037 | 1899 | 87 | 1143 | 669 |
| `css-overflow` | 1519 | 1496 | 249 | 721 | 526 |

另外发现 `filter-effects` 中 1 个 `.any/.window/.worker.js` 形式的生成测试文件；其余上述目录该类文件计数为 0。没有执行这些测试，当前通过率全部为**未核实**。

### 4.2 可优先接入的子集

| 子目录 | 文档数 | testharness 文档数 | 接入方式 |
|---|---:|---:|---|
| `css-fonts/parsing` | 87 | 87 | 声明合法性、展开、序列化/计算值适配 |
| `css-fonts/matching` | 16 | 2 | 固定字体 fixture，几何或像素比较 |
| `css-fonts/variations` | 54 | 14 | 固定 variable font；CSS 接通后使用 |
| `css-color/parsing` | 48 | 48 | 纯解析和计算值测试 |
| `css-text/parsing` | 96 | 96 | 值语法与 computed longhands |
| `css-text/white-space` | 636 | 33 | 先静态几何，再 reference 像素 |
| `css-text-decor/parsing` | 31 | 31 | decoration longhand/shorthand 测试 |
| `css-backgrounds/parsing` | 74 | 74 | layer AST 与列表计算值 |
| `css-images/parsing` | 25 | 25 | image/gradient grammar |
| `css-transforms/parsing` | 28 | 28 | function list、origin、individual transforms |
| `css-transforms/animation` | 84 | 37 | 需要确定性采样与动画 API 适配 |
| `css-animations/parsing` | 43 | 41 | 声明语法；两份非 harness 文档另分流 |
| `css-transitions/parsing` | 18 | 18 | shorthand/longhands/list matching |
| `css-easing` | 15 | 13 | timing function 语法与数值输出 |

不能直接把所有 testharness 当作现成可运行集：它们可能依赖 CSSOM、`getComputedStyle()`、FontFace、WAAPI、事件循环和测试辅助 JS。纯 Go parser 适配应标记为“移植的 WPT 断言”；只有原文档经测试环境执行才计作原始 WPT 通过。

已打开、能直接证明接入价值的例子：

- `css-fonts/parsing/font-invalid.html:14`–`:32`：重复 style/weight、缺 family、非法 variant 等，直接覆盖 `expandFont()` 的验证缺口；规范 F4 §#font-prop。
- `css-color/parsing/opacity-valid.html:20`–`:44`：百分比与 math，直接覆盖当前 `parseOpacity()` 仅 parseFloat 的限制；规范 C4 §#transparency。
- `css-backgrounds/box-shadow-currentcolor.html:13`、`:16`、`:21`：reftest，覆盖继承与 currentColor 的延迟语义；规范 BG3 §#box-shadow、C4 §#currentcolor-color。该测试文件自身声明 Public Domain，不能把 WPT 许可证一概视为 Blink BSD。

### 4.3 现有 golden harness 的用途与边界

现有 `htmlcss/testdata/layout` 有 **131 个 HTML、131 个 `.golden.json`，共 262 个文件**。

`dom_layout_test.go` 明确：

- Chrome 记录有 id 元素的 border-box `x/y/w/h`：`:20`–`:33`。
- 固定 viewport 为 640×480：`:44`。
- 默认容差 1px，可由元素调整：`:46`、`:226`。
- 使用一致 GoRegular，另注册 variable fixture：`:102`–`:110`。
- allowlist 不再对应差异时会失败：`:125`。
- `web-*` 打开 web compatibility：`:147`。

低成本适配对象包括字号、fallback 导致的宽度、空白/tab、spacing、wrap、text-transform、object-fit 几何和 UA metrics。现有 `web-balanced-text.html:3` 与 `web-variable-font-shaping-order.html:3` 已提供起点。

颜色、边框样式、radius 轮廓、gradient、decoration、shadow、filter、blend、mask、outline、visibility 绘制必须增加像素 reftest。仅几何相同不能作为它们的验收。动画还必须能在确定时间采样；现有 `time.Now()` 触发路径不适合作为稳定 WPT 时钟，证据：`htmlcss/anim.go:573`。

## 5. 建议的重做顺序

下列通过数量是**拟定验收门槛**，不是本次实测结果。每阶段都应同时报告“测试文件通过数/选中数”和“子断言通过数/总数”，不能用文件数代替断言数。

1. **建立可复现基线与属性能力清单。**  
   先把“解析、计算值、used value、绘制、动画、CSSOM”分开登记，纠正 `COVERAGE.md`。冻结当前 131 对布局 golden 和 allowlist，增加像素 reftest 入口与固定采样时钟。依据：`htmlcss/dom_layout_test.go:20`、`:57`、`:125`；动画时钟见 `htmlcss/anim.go:573`。  
   **验收：**131/131 fixtures 有基线结果；已有允许差异不扩大；第 4 节目录计数与选中清单可复现；WPT 状态不得混用“未执行”和“失败”。

2. **先修小而确定的语义错误，同时确立严格解析合同。**  
   优先处理 opacity 百分比、阴影默认 currentColor、negative blur、cursor none、object-fit none/scale-down、font 缺 family/重复 token 整体无效。依据见第 2 节对应行。引入“无效声明不产出部分计算值”的统一结果，避免每个 parser 自行容错。  
   **验收：**覆盖 F4 §#font-prop、C4 §#transparency、BG3 §#box-shadow、I3 §#the-object-fit、UI4 §#cursor；所选对应 WPT 全部通过；每个已确认偏差至少一条反例；新增 golden 不增加旧差异。

3. **建立类型化计算值和 CSS→widget 应用边界。**  
   优先区分 unset、zero、auto、normal、transparent、currentColor、length-percentage、颜色空间；保留原始声明与计算结果的独立性。依据：`style.go:9`、`htmlcss/filters.go:277`；Blink `core/css/style_color.h:83`（BSD）、FL:153（LGPL）。  
   **验收：**`css-color/parsing` 目标 **48/48** 文件；颜色/透明度合法值与非法值断言全通过；父子 currentColor、显式 0、transparent、font-size 0 均有结果；131 个旧布局 fixtures 无新增未解释差异。

4. **重做字体请求与匹配，接通已有 shaping 能力。**  
   保留 ordered family list、width/style/weight、variant/features/variation、optical sizing 与 synthesis；按规范阶段匹配，在字符/cluster 阶段 fallback。现有 variable-axis 实例化可复用：`internal/typeset/text_shaping.go:738`、`:807`。设计参照 `platform/fonts/font_selection_algorithm.cc:137`（BSD）与 F4 §#font-style-matching。  
   **验收：**`css-fonts/parsing` **87/87** 文件；`matching` 16 个文档逐项分流后，所有被列入可执行清单的测试通过；覆盖 400–500 特殊匹配、relative weight、quoted generic、后续 family 才有 glyph、cluster、opsz none/auto；固定字体 golden 无未经解释差异。

5. **把 web font loader 变成 document font set。**  
   source 列表、local/format/tech、unicode-range、metrics overrides 与 display timeline 进入统一对象；保留现有资源授权、跨文档隔离和加载限制。JS FontFace/FontFaceSet 必须连接真实状态。依据：`q-browser/internal/doc/fonts.go:47`、`:187`；`q-browser/internal/js/prelude_web.js:1566`；Font Loading §#font-face-set-ready。  
   **验收：**`css-font-loading` 中 **25/25 testharness 文档**为阶段目标；7 个 reftest 逐项执行；额外验证第一 URL 失败后第二 URL、Latin/CJK 分片共存、各 font-display 状态、size-adjust/metrics、两个 document 同 family 隔离。所有 promise/event 与可见字体状态一致。

6. **统一文本格式化与 decoration 数据。**  
   先完成 white-space/tab/spacing、物理与逻辑 text-align、断词与 min-content 区别，再做 locale transform、pretty/stable、decorating box/skip-ink/emphasis。依据：T3/T4 对应章节；`htmlcss/compute.go:1393`、`:2688`；Blink decoration 集合见 `core/paint/text_decoration_painter.cc:163`（BSD）。  
   **验收：**解析集 **96+31=127/127** 文件；白空格目录 636 个文档先完成 runnable/reference 分类，再为各新增能力提交全选子集通过数；balance、tab、RTL 对齐和混合 inline 的 geometry golden 无新增差异；装饰与阴影必须像素通过。

7. **用统一 image/layer 模型替换背景和遮罩特殊路径。**  
   先实现单层完整几何，再实现任意混合多层、列表循环、clip/origin/attachment、mask-composite；随后扩展 gradients、image-set、border-image。依据：BG3 §#layering、Masking 1 §#layering；FL:63（LGPL，参考设计）、BP:75（BSD）。  
   **验收：**background/image parsing 合计 **99/99** 文件；mixed URL/gradient、不同层数、space/round、透明底色、radius overlap、mask 多层和 border-image 各有像素 reftest；每类报告选中数与实际通过数；不得仅以解析成功验收。

8. **统一元素绘制组，再完成 UI、blend、filter 与变换。**  
   先让 outline 等内容进入正确的 transform/filter/opacity 范围，修 visibility 后代恢复，再完善 reference box、2D、individual transforms，最后建 3D context、perspective/backface 和 backdrop root。依据：`htmlcss/el.go:5893`、`widgets/box.go:455`；Transforms 1/2、Compositing 1、Filter Effects 2 对应章节。  
   **验收：**transform parsing **28/28** 文件；outline+opacity/transform/filter 组合、opacity 0 stacking、visible 后代、mix-blend/isolation/backdrop、3D nesting 以像素与 hit-test 双重验证；不能把 3D 截成 2D 记为支持。

9. **重建 animation/transition 的属性类型系统和时序状态机。**  
   先正确触发与取消，再扩展 number/length/color/transform，最后 shadow/filter/list/shape；所有 keyframe 值走统一 CSS resolver。保留独立的 completed transitions 与 reversing 状态。依据：Transitions 1 §#starting、§#reversing；CA:2846、CA:2980、IM:140（BSD）。  
   **验收：**animation parsing 41、transition parsing 18、easing 13，合计 **72/72 testharness 文档**；随后选中 runtime tests 全通过。确定时间采样必须覆盖相同 computed value 不触发、继承改变触发、中途反转、负 delay、重复 offset、keyframe easing、unsupported/non-animatable 不伪造 transition；事件与视觉结果同时验收。

10. **用规范驱动的 UA 与 document environment 收尾。**  
    按 HTML Rendering 重写独立 UA 规则，统一 system font、palette、scheme、focus、link、bidi、form appearance；竖排/ruby 应按明确里程碑实现。依据：`htmlcss/ua.go:243`、`q-browser/internal/browser/ua.go:12`；HTML §Rendering；FB:67（LGPL，设计参考）。  
    **验收：**每组 HTML Rendering 规则均有最小无作者 CSS fixture；focus ring、visited/active 条件、b/strong 相对粗细、mark、bdi/bdo、sub/sup、表单 scheme 和平台字体逐项比较；不同 OS 的允许差异须单独列出，不能使用一个通用“原生控件不同”豁免。

## 6. 未核实清单

以下事项不得根据本报告推定为“完整支持”或“Blink 必然已实现”：

1. **所有动态通过率、性能与真实网站效果。** 未执行 Go/WPT/Chrome；影响等级为预期影响。既有 131 fixtures 及其 allowlist 的当前实际通过结果未核实。
2. **工作树与提交的差异。** 已确认 HEAD；未逐文件确认所有工作树文件是否与 HEAD 一致。本报告针对实际打开的文件内容。
3. **字体加载完整安全与资源链。** 外部 stylesheet URL 基址预处理、CORS/CSP、字体 sanitizer、WOFF/WOFF2 解码的完整性、collection fragment、动态新增/删除 `@font-face` 的加载同步未完成审计。
4. **字体生命周期与缓存。** 文档关闭后全局 alias 注册的回收、跨文档 cache generation、字体替换时缓存失效范围和内存上限未核实。
5. **所有脚本的 shaping/fallback 正确性。** 已确认存在 go-text、bidi、grapheme 和自动 fallback；阿拉伯文、Indic、组合附标、emoji ZWJ、variation selector 的完整 cluster fallback 与 caret 映射未逐一比较。
6. **字体新草案项的 Blink 状态。** Fonts 5 superscript/subscript overrides、face font-size、font-named-instance、font-synthesis-position，以及部分新增 generic/width 语法的启用状态未核实。
7. **全部文本草案新增能力的 Blink 算法。** pretty/stable、avoid-short-last-line、wrap-before/after/inside、white-space-trim、hyphenate limits、text-autospace-size、部分 decoration skip 新值，仅确认规范定义或相关字段，未完整追踪实现。
8. **decoration 全部传播与像素细节。** atomic inline、跨行 fragment、ruby、字体 metrics、skip-ink、wavy phase、阴影和选择高亮叠加未完整验证。
9. **颜色管理端到端。** display-P3/HDR 输出、图片 ICC/EXIF、全部 gamut mapping、打印 CMYK/custom profile；部分 Blink 语法受 runtime flag 控制，parser 分支存在不等于默认启用。
10. **绘制与命中全部组合。** root/body canvas 背景传播、所有 radius fast path、滤镜边界、Backdrop Root、独立 isolation group、SVG mask/filter reference、transform containing block、3D hit-test 和 ink overflow 未完整追踪。
11. **native UI 平台差异。** caret-color 对 Input/TextArea、appearance 各关键字、accent 对比度、scrollbar viewport/forced-colors 行为及不同 OS cursor 实现未完整比较。
12. **动画运行时完整语义。** 全部事件排序/elapsedTime、动态 keyframe stylesheet 变化、同名多实例身份、样式优先级、CSSOM 动画值可见性、全部 property interpolation 类型未逐项动态验证。
13. **UA 全量一致性。** 已比较本模块相关的字体、颜色、装饰、方向、控件与常见 box defaults；未逐规则审计整个 HTML Rendering、所有 obsolete presentational hints、打印/分页和 native theme stylesheet。
14. **WPT 实际运行清单与许可证。** 统计是文件内容分类，不是 WPT manifest 的测试实例数；参考文件、manual、crashtest、tentative、flagged 和 JS 依赖仍需分流。未逐文件核对 WPT 许可证，不能将它们统一标为 BSD。

许可证结论限于已打开的文件头。LGPL 文件只作为架构和行为参考；重做应依据规范、独立数据结构与测试重新实现，不能逐行翻译其代码或 UA CSS。