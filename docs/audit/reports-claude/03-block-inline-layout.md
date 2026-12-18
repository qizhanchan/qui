# 模块 3 审计：块/行内格式化、定位、尺寸、溢出、表格、列表

审计对象：qui `htmlcss` 及其布局层（qui 根包 layout_*.go、widgets/、internal/typeset）。
参照：CSS 规范（/opt/cpp_work/specs/csswg-drafts @804b7b0）、Chromium Blink（/opt/cpp_work/chromium/src @24c111ff）。

路径约定：
- 引擎路径相对 `/opt/go_work/src/github.com/qizhanchan/qui/`；q-browser 路径写全前缀 `q-browser/`。
- `blink/` = `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/`。每个 Blink 文件标注许可证：BSD（"Copyright 20xx The Chromium Authors"）或 LGPL（WebKit 遗留的 GNU Library GPL 头）。所有建议只借鉴设计与算法，不逐行翻译 LGPL 代码。
- 规范写作 `目录/Overview.bs § 标题id`。
- "代码推理"表示依据源码阅读得出、未实际运行确认；按要求未新增测试文件。

现状基线：`go test -count=1 -run TestDOMLayout ./htmlcss/` 通过，共 131 个 Chrome 录制的 golden fixture（`htmlcss/testdata/layout/*.html`），白名单 9 条（`htmlcss/dom_layout_test.go:57-80`）。

---

## 1. 现状概述

### 1.1 总体结构

- **盒树就是 widget 树。** 每个 DOM 元素对应一个 `htmlcss.El`（内嵌 `widgets.Box` → `qui.Container`）。布局协议只有两个调用：`Measure(available Size) Size` 和 `Layout(rect Rect)`。`El.Measure` 见 `htmlcss/el.go:5198-5250`，`El.Layout` 见 `htmlcss/el.go:5988-6020`，`Container.Measure/Layout` 见 `widget_container.go:419-494`。Measure 只返回尺寸，不带基线、margin strut、浮动、溢出等信息。
- **布局引擎按 computed display 选择**（`htmlcss/apply.go:183-215` `chooseLayout`；`htmlcss/el.go:3122-3141`）：
  - flex → `qui.FlexLayout`；
  - grid → `GridLayout`；
  - multicol → `ColumnsLayout`；
  - `display:table` → `tableLayout`，内部包一层 `GridLayout`（`htmlcss/table.go:40-185`）；
  - 其余 → `qui.FlowLayout`（`layout_flow.go`）。
- **正常流**：`FlowLayout.run` 在一个函数里同时做测量和布置（`layout_flow.go:299-554`），覆盖：
  - 块盒逐条竖排；
  - 原子行内盒的简单装行（`FlowInline`）；
  - 竖向 margin 折叠：`marginRun` 记录最大正值和最小负值（`layout_flow.go:236-247`）；父子折叠靠递归 `edgeMargin`/`collapseEdges`（`layout_flow.go:201-288`）；
  - 浮动：`floatBand` 维护矩形排除区（`layout_float.go:72-169`）；
  - clear（`layout_flow.go:441-449`）；
  - BFC 根避让浮动（`layout_flow.go:455-474`）。
- **浮动跨块传递靠副通道**：父流在布局时通过 `SetFloatExclusions` 把浮动塞给子容器（`layout_float.go:214-231`）。子容器在 Measure 期间写 `FloatState.Escaped`，再由 `FlowFloatExclusions` 读回，必要时绕过 memo 强制重测（`layout_float.go:234-253`，`layout_flow.go:543-552`）。
- **行内格式化**：
  - `buildFlow`（`htmlcss/el.go:3747-3993`）在构建期把连续的文本和行内子元素"折叠"进 `widgets.InlineBox`。能折叠的行内元素变成 span（`OpenSpan`），不能折叠的变成原子盒（`AddBox`）。是否可折叠由 `foldableInline` 决定（`htmlcss/el.go:4119-4170`），依据包括事件处理器、hover 样式、opacity 等与布局无关的属性。
  - 断行与行盒由 `typeset.BuildInlineLayout` 负责（`internal/typeset/inline.go:741` 起）：贪心断行，按 token 的 above/below 合成行高（`internal/typeset/inline.go:337-414, 1329-1377`），按行做 bidi 重排（`internal/typeset/inline.go:1623-1690`），矩形排除区实现绕浮动（`internal/typeset/inline.go:225-235`）。
- **绝对定位**：
  - 定位元素调用 `SetEstablishesAbsContainingBlock`。容器 Layout 结束后，收集"以自己为包含块"的脱流后代，用 `placeAbsolute` 放置（`widget_container.go:467-494, 512-516, 581-608`，`layout_absolute.go:121-220`）。
  - 静态位置由 `recordStaticPositions` 记录（`widget_container.go:524-574`）。
  - fixed/sticky 在文档 `ScrollView` 布局之后，由 `placeViewportBoxes` 二次放置（`widgets/scroll.go:357-425`，`layout_viewport.go:58-151`）。
- **溢出**：`overflow:auto/scroll` 在元素内包一个 `widgets.ScrollView`（`htmlcss/el.go:4939-4963`）；`hidden/clip` 只设 `ClipChildren`。滚动范围用 Measure 结果，或对实际布局做一次遍历得到（`htmlcss/el.go:5112-5182`，`widgets/scroll.go:435-462`）。
- **计算值**：`interpret()` 在级联阶段把大部分长度直接解析成 px，百分比参照值传 0（`htmlcss/values.go:341-385`）。只有 width/height、min/max 的纯百分比、flex-basis 和 abspos inset 的纯百分比保留成"比例"字段（`htmlcss/compute.go:1585-1641, 1520-1546`）。qui `Style` 用 0 表示"未设置"（`layout.go:91-135`），因此显式的 0 需要靠 `zeroMax` 之类的补丁表达（`htmlcss/compute.go:2892-2903`）。
- **内在尺寸**：`MaxContentWidth`/`MinContentWidth`/`ShrinkToFit`（`layout_maxcontent.go:36-203`，`layout_mincontent.go`）按 widget 缓存（`layout_measure_cache.go:59-114`），缓存键是 `(avail Size, indef bool)`。"百分比宽度是否不确定"由一个按窗口计数的全局状态表达（`layout.go:210-247`）。
- **基线**：不随布局产出，由 `El.InlineBaseline()` 现场重测得到（`htmlcss/el.go:6600-6646`）。
- **COVERAGE.md 与代码不一致**：COVERAGE.md:153 写 "`float` `clear` `columns` ❌"，但 `layout_float.go` 已实现浮动和 clear；COVERAGE.md:106 写 "Missing: … `%` on absolute"，但 abspos 的纯百分比 inset/size 已支持（`layout_absolute.go:56-75`）。文档已过时。

### 1.2 结论速览（影响最高的几处，均为代码推理）

1. **含 `%` 的长度在级联期按 0 解析。** 涉及流内 `padding`/`margin` 的百分比（`padding-bottom:56.25%` 视频比例技巧、`margin:0 5%`），以及 min/max、inset 里的 `calc(…%…)`。后果：
   - `max-width: calc(100% - 2rem)` 解析为 −32，再经 `explicitMax` 变成 1/1024 px，元素塌成约 0 宽；
   - `left: calc(50% - 100px)` 变成 −100px。
2. **绝对定位过约束与 auto margin 未实现。** `inset:0; margin:auto; width:W; height:H` 这一居中惯用法会被拉满整个包含块（`layout_absolute.go:180-188` 忽略显式尺寸）。auto 尺寸也没有按"包含块减去 inset"做 fit-content。
3. **被折叠的行内 span 丢失定位语义。** `position:relative` 的偏移被忽略（normalize.css/Bootstrap 的 `sup{position:relative;top:-.5em}` 因此失效）；span 内部的 `position:absolute` 后代根本不生成盒（`htmlcss/el.go:4316`）。
4. **表格单元格的 `vertical-align` 完全未实现**（Chrome UA 默认 middle），百分比列宽被忽略，`caption-side` 只读内联 style。
5. **浮动与绘制顺序**：浮动没有独立绘制阶段，后续块的背景会盖住浮动；段落中间的浮动会把段落拆成两段。

---

## 2. 差距表

列说明：影响 = 对真实网站；改动量 S/M/L。

### 2.1 块布局（宽高、margin、display）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 块级非替换元素宽度方程（auto 宽填满、auto margin 居中/推右） | css2/Overview.bs § blockwidth；css-align-3 § justify-block | **部分**。LTR 下 `margin:0 auto` 与仅左 auto 正确（`layout_flow.go:504-516`）。不看 `direction`：RTL 过约束时应忽略 margin-left，代码未处理。负剩余空间不做处理（只在 `free>0` 时分配） | `blink/layout/length_utils.cc:1558-1575` `ResolveInlineAutoMargins`（BSD） | 中（RTL 站点） | S |
| min/max-width/height 夹逼 | css2 § min-max-widths、§ min-max-heights；css-sizing-3 § min-size-properties / max-size-properties | **部分**。流内夹逼见 `layout_flow.go:153-170`。0 表示"无"（`layout.go:113-135`），显式 0 靠 `zeroMax=1/1024` 补丁（`htmlcss/compute.go:2892-2903`）。**min/max 不支持 `calc(%)`**：`compute.go:1614-1641` 只识别纯百分比，其余走 `parseLength(v,fs,0)`，`%` 按 0 计。于是 `max-width: calc(100% - 2rem)` 得 −32 → `explicitMax` → 约 0 宽；`max-width:min(100%,1200px)` 得 0 → 同样塌缩；`min-width: calc(100% - X)` 得负值，等于失效（代码推理） | `blink/layout/length_utils.cc:763` `ComputeMinMaxInlineSizes`；`:29-120` `ResolveInlineLengthInternal`（BSD） | **高** | S |
| 百分比 padding / margin（流内，参照包含块**宽度**） | css2 § margin-properties、§ padding-properties；css-box-4 | **缺失**。`cs.Padding/Margin = parseBox(m, …, fs)`（`htmlcss/compute.go:1566-1567`）→ `parseBoxRelative` 的 ref 为 0（`compute.go:2339-2358`），百分比一律为 0。只有 abspos 的 margin 通过 `ResolveRelativeMargin` 在布局期解析（`htmlcss/el.go:2833-2838`，`layout_absolute.go:44-52`）；padding 在任何路径都不解析。也没有 golden 覆盖（全仓 grep 无 `padding-*: N%`）。`padding-bottom:56.25%` 的响应式嵌入、`margin:0 5%` 全部失效（代码推理） | `blink/layout/length_utils.cc:1521-1548` `ComputePadding` 以 `MarginPaddingPercentageResolutionSize` 解析；`blink/layout/constraint_space.h:211-231`（BSD） | **高** | M |
| 无单位数字当 px | css-values-4/Overview.bs § lengths（标准模式下非 0 数字是无效长度） | **偏差**。`parseLength` 的默认分支把无单位数当 px（`htmlcss/values.go:381-383`），作用于 width/height/margin/padding/inset 等全部长度。与已知的"font 简写裸数字"同类 bug；在 quirks 以外应整条声明丢弃 | 解析层由 CSS parser 拒绝（未核实具体行） | 低-中 | S |
| box-sizing | css-sizing-3 § box-sizing | **完整**。content-box 补偿通过 `PctExtra`/`boxSizingExtra` 实现（`htmlcss/apply.go:560-610`），abspos 与替换元素分别处理（`htmlcss/apply.go:377`，`htmlcss/el.go:5440-5452`） | `blink/layout/length_utils.cc:606` `ComputeInlineSizeForFragment`（BSD） | 低 | – |
| 百分比高度与 definite 判定 | css2 § percentage-units；css-sizing-3 § percentage-sizing | **部分/架构偏差**。在**级联期**根据父样式判断 definite，否则丢弃百分比（`htmlcss/compute.go:1722-1749`）。flex 项的 definite flex-basis、abspos 包含块不是父元素等情况无法正确判定。布局期把 `avail.H` 当作百分比基准（`layout_flow.go:81-92`） | 布局期由 `PercentageResolutionBlockSize` 传入（`blink/layout/constraint_space.h:187-193`，BSD） | 中 | M |
| 尺寸关键字 `min-content`/`max-content`/`fit-content`/`stretch`（含 `-webkit-fill-available`） | css-sizing-3 § sizing-values；css-sizing-4 § sizing-values | **缺失**。width/height/min/max 一律交给 `parseLength`，不认这些关键字，视作 auto（`htmlcss/values.go:341-385`；htmlcss 中 grep 不到对它们的处理，只有 grid 轨道认识它们：`htmlcss/grid.go:351-382`）。Tailwind 的 `w-fit`/`w-max`/`w-min` 全部退化为 auto | `blink/layout/length_utils.cc:46,111-120` 分别处理 `kStretch/kMaxContent/kMinContent/kFitContent`（BSD） | 中-高 | M |
| `aspect-ratio`（含 `auto && <ratio>`、尺寸传递、自动最小值） | css-sizing-4 § aspect-ratio、§ aspect-ratio-automatic、§ aspect-ratio-size-transfers | **部分**。`parseAspectRatio` 丢掉 `auto`；`16/9 auto` 写法解析失败（`htmlcss/compute.go:2846-2865`）。`aspectSize` 只做 `max(content, ratio)`（`htmlcss/el.go:7414-7458`）：min/max 不按比例传递，overflow≠visible 时内容仍会撑大盒子。`MaxContentWidth` 只考虑 Height 传宽（`layout_maxcontent.go:208-222`） | `blink/layout/length_utils.cc:742` `ComputeMinMaxInlineSizesFromAspectRatio`（BSD） | 中 | M |
| 竖向 margin 折叠（兄弟、父子首/末、空块穿透、负值） | css2 § collapsing-margins | **部分**。用 `marginRun` 正负分别累计（`layout_flow.go:236-247`）。父子折叠条件见 `layout_flow.go:201-230`；底边条件用 `s.Height==0`，无法区分显式 `height:0`（`layout_flow.go:224-225`）。空块穿透只看 `h == 0`（`layout_flow.go:498`），而 `edgeMargin` 判断"空"时用的是**上一次布局的** `w.Bounds().W`（`layout_flow.go:283`），结果依赖历史状态。quirks 模式的 margin 规则（body/td 首子）缺失。空 BFC 根能否自塌陷：未核实 | margin strut 作为 ConstraintSpace 输入、LayoutResult 输出：`blink/layout/geometry/margin_strut.h:16-57`、`blink/layout/block_layout_algorithm.cc:1172-1300`（FinishLayout 中 end strut 的取舍）、`blink/layout/block_layout.md:100-200`（BSD） | 中 | L |
| clearance（含"阻断父子折叠"、自塌陷子块带 clearance） | css2 § flow-control（dfn `clearance`） | **部分**。把边框边直接推到浮动底部（`layout_flow.go:441-449`），对常见情况等价。父子 margin 的交互、自塌陷块带 clearance 的情况未建模 | `blink/layout/block_layout_algorithm.cc:132-169` `HasClearancePastAdjoiningFloats` / `ApplyClearance`（BSD） | 中 | M |
| 浮动定位规则（§9.5.1 规则 1-9）与行内浮动 | css2 § floats、§ float-position | **部分**。`floatBand.place` 实现了"不高于前一个浮动顶部"、左右不重叠、放不下就下移（`layout_float.go:125-153`）。但放置前先 `flushLine()`（`layout_flow.go:381`），浮动永远落在当前行**之下**。浮动被 blockify 后在 `buildFlow` 里归为 `kindBlock`（`htmlcss/el.go:3833-3841`），所以 `<p>文本<img style=float:left>文本</p>` 会被拆成两个 InlineBox，浮动前那段不会绕排。没有 shape-outside | `blink/layout/floats_utils.cc:40` `FindLayoutOpportunityForFloat`、`:218` `PositionFloat`；行内浮动作为 inline item 在断行时放置（BSD） | 中-高 | M |
| BFC 根避让浮动（layout opportunity） | css2 § flow-control / § block-formatting；css-display-3 | **部分**。只用 `MinContentWidth(child)` 判断能否放进 `[top, top+1)` 这一条带（`layout_flow.go:455-474`），没有按子盒实际布局后的块向尺寸检查整块机会区。margin 从机会区里扣除，而规范和 Blink 允许 margin 与浮动重叠 | `blink/layout/block_layout_algorithm.cc:2079-2180` `LayoutNewFormattingContext` 逐个机会区布局后检验（BSD）；`blink/layout/exclusions/exclusion_space.h:53-98`（BSD） | 中 | M |
| 何时建立 BFC | css-display-3 § inner-model；css-overflow-3 § overflow-control（`clip` 不建立 BFC） | **有偏差**。`newFormattingContext()` 把 `OverflowClip`（`hidden` 和 `clip` 合并后的标志）一并当作 BFC（`htmlcss/compute.go:2591-2625`、`:1909-1951`），但规范明确 `clip` "does not cause the element to establish a new formatting context"（css-overflow-3/Overview.bs 约 427 行）。缺少以下条件：`align-content` 非 normal、size 容器、line-clamp、`column-span:all` | `blink/layout/layout_block_flow_hot.cc:18-56`（BSD） | 低-中 | S |
| clearfix 识别 | css2 § flow-control | **启发式**。检测到 `::after{clear}` 就把元素当作 BFC（包含浮动并忽略外部浮动）（`htmlcss/el.go:2792-2805`，`htmlcss/compute.go:2629`）。外部浮动对它不再生效，与规范不同 | Blink 不做特判，clear 的生成盒自然产生 clearance | 低 | S |
| `display` 单值（block/inline/inline-block/flow-root/none/contents/list-item） | css-display-3 § the-display-properties | **大体完整**。contents 通过 `flatKids` 展开（`htmlcss/el.go:3995-4020`）；none 不生成盒；flow-root 建立 BFC | `blink/css/properties/longhands/longhands_custom.cc:3989-4010`（BSD） | 低 | – |
| `display` 多关键字语法（`inline flow-root`、`block flex`、`inline list-item` 等）与 `inline-table` | css-display-3 § outer-role / inner-model / list-items | **缺失**。`Display` 存原始字符串（`htmlcss/compute.go:1087-1095`）。`isFlexDisplay` 只认 `flex`/`inline-flex`（`compute.go:2567-2568`），所以 `inline flex` 只被当作 inline。`inline list-item` 明确不支持（`htmlcss/counters.go:27-39`）。`inline-table` 不进 `buildTable`（`htmlcss/el.go:3122`） | 同上 `ParseDisplayMultipleKeywords`（BSD） | 低-中 | S |
| blockify（float/abs/flex/grid 项） | css-display-3 § transformations | **完整**（`htmlcss/compute.go:1098-1106, 1550-1556, 2574-2587`） | `blink/css/resolver/style_adjuster.cc:278, 497, 611`（LGPL） | 低 | – |
| 块盒嵌在行内盒中（block-in-inline，匿名块拆分） | css2 § anonymous-block-level | **有偏差**。含块子的 inline 元素整体当作块（`htmlcss/el.go:3826-3827`）。更深层的块后代变成"前后各插一个 break 的原子盒"（`htmlcss/el.go:4270-4282`），宽度按 shrink-to-fit 而非填满包含块，inline 的边框/背景也不拆分 | `blink/layout/inline/inline_items_builder.cc:1313-1318` `AppendBlockInInline`（BSD） | 中 | M |
| quirks 模式布局怪癖（body 高度、百分比高度、margin quirk） | whatwg-html `source` "Rendering" 节；quirks spec | **部分**。只实现了行高怪癖（`StrutNeedsText`，`htmlcss/el.go:3929`，`htmlcss/apply.go:54-58`） | `blink/layout/geometry/margin_strut.h:20-30` 的 quirky margin（BSD） | 低-中 | M |

### 2.2 内在尺寸、替换元素

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| min/max-content 贡献、shrink-to-fit | css-sizing-3 § intrinsic-sizes、§ intrinsic-contribution；css2 § float-width / shrink-to-fit-float | **部分**。`ShrinkToFit = min(max(min, avail), max)`（`layout_maxcontent.go:192-203`）。`FlowLayout.MaxContentWidth` **不让浮动并排**，每个浮动各占一条（`layout_maxcontent.go:106-124`），因此"左浮动 + 文字"的 max-content 被低估，导致 shrink-to-fit 的父元素提前折行 | `blink/layout/block_layout_algorithm.cc:384-470`：浮动累加 `float_left/right_inline_size`（BSD） | 中 | S |
| 百分比在内在尺寸中的循环处理（cyclic percentage） | css-sizing-3 § cyclic-percentage-contribution、§ min-content-zero | **部分**。用全局计数 `pctIndefinite` 让测量期间的百分比宽度视作 auto（`layout.go:210-247`）。替换元素的百分比宽度在 min-content 中贡献 0（`htmlcss/el.go:5329-5364`）。不区分"已解析为 0"与"视作 auto"两种行为（min-size 应解析为 0） | `blink/layout/length_utils.cc:1534-1538` 中 `ClampIndefiniteToZero`（BSD） | 中 | M |
| 替换元素尺寸（自然尺寸/比例/默认 300×150、§10.4 约束表） | css2 § inline-replaced-width、§ inline-replaced-height、§ min-max-widths（表格）；css-images | **部分**。`replacedSize` 依次夹 max-width → min-width → max-height（`htmlcss/el.go:5416-5512`）：不处理 min-height，也不是 §10.4 的完整约束表。百分比高度基准只取 `elParent.lastCS.Height`（`el.go:5458-5468`），而不是真正的包含块。ratio-only 时宽度默认 300（`el.go:5476-5482`） | `blink/layout/length_utils.cc:1017-1240` `ComputeReplacedSizeInternal`（BSD） | 中 | M |
| `object-fit` / `object-position` | css-images-3（未逐节核对）| **部分**。`none` 被当作 stretch，`scale-down` 被当作 contain（`htmlcss/el.go:4874-4882`；`internal/gfx/shader.go:213-215` 只有 Stretch/Cover/Contain，固定居中）。`object-position` 只在 SVG 图像生效（`htmlcss/svgimage.go:84`），位图不支持 | 未核实 | 中 | S |

### 2.3 定位

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| relative 定位偏移（含百分比 inset、`calc`） | css-position-3 § relpos-insets | **部分**。`relOffset` 只读 px 字段（`htmlcss/apply.go:332-336, 405-413`），百分比 inset（`InsetPct`）对 relative 被忽略。`top: calc(50% - 10px)` 得 −10px | `blink/layout/layout_box_model_object.cc`（relative 偏移，LGPL；未核实行号） | 中 | S |
| abspos inset 解析（百分比、`calc(%)`、负百分比） | css-position-3 § insets、§ abspos-insets | **部分**。纯百分比可用（`layout_absolute.go:56-65`）。`calc(…%…)` 走 `parseLength(v,fs,0)`（`htmlcss/compute.go:1520-1546`），于是 `left: calc(50% - 100px)` 得 −100px。`parsePercentFraction` 拒绝 ≤0（`compute.go:2288-2299`），`top:-50%` 变成 0（代码推理） | `blink/layout/absolute_utils.cc:458` `ComputeOutOfFlowInsets`（BSD） | **高** | S |
| abspos 过约束与 auto margin（`inset:0;margin:auto;width/height` 居中） | css-position-3 § resolving-inset-overconstraint、§ abspos-margins；css2 § abs-non-replaced-width / § abs-non-replaced-height | **缺失**。两侧 inset 都设置时尺寸 = 包含块 − 两侧 inset，**忽略显式 width/height**（`layout_absolute.go:180-188`）。auto margin 不参与求解（`absoluteMargin` 只加数值 margin，`layout_absolute.go:98-103`）。经典的模态框/图标居中写法会被拉满 | `blink/layout/absolute_utils.cc:256-321` `ComputeMargins`（BSD） | **高** | M |
| abspos auto 尺寸 = 对 inset-modified CB 做 fit-content | css-position-3 § abspos-auto-size | **有偏差**。`anchorMeasure` 用整个包含块宽 `parentExtent` 测量（`layout_absolute.go:222-238`），没有减去 left/right。`left:200px` 的提示框会按包含块全宽折行，溢出右边 | `blink/layout/absolute_utils.cc:622-700` `ComputeOofInlineDimensions`（IMCB + `Length::FitContent`）（BSD） | 中-高 | S |
| 静态位置（static position） | css-position-3 § staticpos-rect；css2 § abs-non-replaced-width | **部分**。块级取"上一个流内兄弟底边 + 其 margin-bottom"（`widget_container.go:524-574`），不考虑 margin 折叠和兄弟之间的浮动；行内静态位置靠占位 marker（`htmlcss/el.go:3963-3984`）。flex/grid 容器中一律取内容框起点（`widget_container.go:519-523`），不按 align 推算 | `blink/layout/out_of_flow_layout_part.cc:1222` 起（BSD）；`blink/layout/absolute_utils.cc:27-50` `GetStaticPositionInsetBias`（BSD） | 中 | M |
| abspos/fixed 的包含块判定（transform/filter/backdrop-filter/contain/will-change/perspective） | css-position-3 § def-cb；css-transforms-1；filter-effects-1；css-contain | **部分**。只有定位元素、transform、filter 建立包含块（`htmlcss/apply.go:327`）。fixed 元素：`collectAbsoluteDescendants` 先按最近定位祖先放一次，`ViewportPositioned` 又无条件按视口放第二次（`layout_viewport.go:58-91`），所以**处于 transform 祖先内的 fixed 仍贴视口**。不在 `FixedViewport` 滚动视图中时，fixed 退化为 absolute（COVERAGE.md:148） | `blink/layout/layout_object.cc:2017-2090` `ComputeIsFixedContainer`/`ComputeIsAbsoluteContainer`（LGPL，只借鉴规则） | 中 | S |
| 行内包含块（相对定位的行内元素作为 abs 包含块） | css-position-3 § def-cb（inline 包含块为首/末片段包围盒） | **缺失**。可折叠的 relative span 会被折进 InlineBox（`foldableInline`/`spanFoldable` 不看 position：`htmlcss/el.go:4119-4170, 4434-4453`），偏移被丢弃。其内部的 abs/fixed 后代被直接跳过、**不生成盒**：`continue // out of the run (an absolute one is not drawn yet)`（`htmlcss/el.go:4316`）。例如 `<a href><span>文字</span><span class=badge style="position:absolute">3</span></a>` 中的徽标不显示。normalize.css 的 `sup{position:relative;top:-.5em;vertical-align:baseline}` 因此失效（代码推理） | `blink/layout/inline/inline_containing_block_utils.cc`（BSD；按 inline 片段计算包含块，未核实行号） | **高** | M |
| sticky | css-position-3 § stickypos-insets、§ stickypos-scroll | **部分**。可贴文档视口，也可贴嵌套的 `overflow:auto` 滚动容器（`htmlcss/el.go:4950`，`widgets/scroll.go:357-391`）。`hidden` 算作滚动容器（`htmlcss/el.go:2578-2587`）。`StickyRect` 用父元素内容框作为约束矩形（`layout_viewport.go:120-151`）：百分比 inset 被忽略（只读 `pos.Top` 等 px），top+bottom 同时设置时只取 top，没有在滚动区内的 sticky view rect 计算 | `blink/layout/layout_box_model_object.cc:531` `ComputeStickyPositionConstraints`（LGPL） | 中 | M |
| z-index 与绘制/命中顺序（Appendix E） | css2 § painting-order、§ z-index | **部分**。定位元素按层叠上下文分层绘制，负 z 在下（`widgets/box.go:116-126, 603-633`），层叠上下文条件见 `htmlcss/apply.go:1079-1095`。**浮动没有独立阶段**：浮动只是普通子盒，后续块的背景（块盒会延伸到浮动下方）会**盖住浮动**，而 Appendix E 要求浮动画在块背景之后。命中测试同样问题 | `blink/paint/box_fragment_painter.cc:1526` `PaintFloats`、`:472-489` `PaintPhase::kFloat`（BSD） | 中 | M |
| `offsetParent`/`clientWidth`/`scrollTop` 等布局观测 API（q-browser） | cssom-view（未逐节核对） | **偏差**。`offsetParent` 返回 DOM 父元素；`clientWidth` 取 border-box 宽；`scrollTop/scrollLeft` 恒为 0 且不能写入（`q-browser/internal/js/bind_element.go:299-309`） | – | 中（脚本驱动的轮播、吸顶） | M |

### 2.4 溢出

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `overflow` 计算值规则（visible/clip 与可滚动值并存时变成 auto/hidden） | css-overflow-3 § overflow-control | **部分**。只实现了"另一轴滚动时 visible → auto"（`htmlcss/compute.go:1942-1944`）。`overflow-x:hidden` + `overflow-y:visible` 时，y 应计算为 auto（成为滚动容器），引擎只裁剪 x、而 `ClipChildren` 两轴都裁（`htmlcss/apply.go` 中 `box.ClipChildren = cs.OverflowClip`） | 计算值规则在 style_adjuster（LGPL，未核实行号） | 中 | S |
| hidden 与 clip 的区分（hidden 允许程序滚动、建立 BFC；clip 不建立） | css-overflow-3 § overflow-control | **偏差**。两者合并为 `OverflowClip`（`htmlcss/compute.go:1912-1951`）。hidden 不是真正的滚动容器（没有 ScrollView），程序滚动不可用，即便用了 q-browser 的 `scrollLeft` 也无效（`q-browser/internal/js/bind_element.go:308-309`）。clip 被当作 BFC | `blink/layout/layout_block_flow_hot.cc:20` 用 `IsScrollContainer()`（BSD） | 中（JS 轮播用 `overflow:hidden` + `scrollLeft`） | M |
| 可滚动溢出区域（含 abspos 后代、relative 偏移、transform、末端 padding） | css-overflow-3 § scrollable | **部分**。竖向优先用 Measure 结果（脱流后代不计入），必要时遍历实际布局（`htmlcss/el.go:5112-5182`）。横向用最右边界（`widgets/scroll.go:435-462`）。容器内的 abspos 下拉/弹层不扩展滚动范围 | `blink/layout/scrollable_overflow_calculator.cc:62, 97-137`（BSD） | 中 | M |
| `overflow-clip-margin` | css-overflow-3 § overflow-clip-margin | **缺失**（grep 无） | – | 低 | S |
| 根元素/body 的 overflow 传播到视口 | css-overflow-3 § overflow-propagation | **部分**。html/body 不成为滚动容器（`htmlcss/el.go:2578-2582`）；`hidden` 锁定视口滚轮（`htmlcss/el.go:2594-2612`） | 未核实 | 低 | S |
| `scrollbar-gutter` | css-overflow-3 § scrollbar-gutter-property | **部分**。只对文档根生效（`htmlcss/el.go:7493-7506`）。非根滚动容器是 overlay 滚动条（`htmlcss/el.go:4946`），不占布局空间，与 macOS Chrome 一致，与经典滚动条平台不一致 | `blink/layout/length_utils.cc:1550-1556` `ComputeScrollbarsForNonAnonymous`（BSD） | 低 | S |
| `text-overflow: ellipsis` | css-overflow-3 § text-overflow | **部分**。只支持 nowrap 单行（COVERAGE.md:96） | 未核实 | 低 | – |
| `line-clamp` / `-webkit-line-clamp` | css-overflow-4 | **缺失**（htmlcss 中 grep 无） | `blink/layout/block_layout_algorithm.cc:769-790`（BSD） | 中 | M |

### 2.5 行内格式化与文本

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 行盒、行高（`normal` 与 strut、每个 inline box 自带 line-height） | css2 § line-height、§ leading；css-inline-3 § inline-height | **基本完整**。`CSSInlineMetrics` 模仿 Blink 的整数度量与 half-leading 取整（`internal/typeset/inline.go:2271-2283`），每个 span 自带 lh（`inline.go:1329-1377`），strut 见 `inline.go:394-404` | `blink/layout/inline/inline_box_state.cc:109` `ComputeTextMetrics`（BSD） | 低 | – |
| `vertical-align`：`baseline/sub/super/middle/<length>/<%>` | css2 § line-height（propdef-vertical-align）；css-inline-3 § baseline-shift-property | **部分**。span 用 `BaselineShift`（`htmlcss/el.go:4501-4520`），sub/super 系数与 Blink 一致。`<percentage>` 以 `cs.LineHeight*FontSize` 为基准，`line-height:normal` 时为 0（`el.go:4517`）。原子盒的 middle 用块字体的 x-height/2（`internal/typeset/inline.go:850-853`），而不是父 inline box 的字体 | `blink/layout/inline/inline_box_state.cc:1313-1355`（BSD） | 低-中 | S |
| `vertical-align: top/bottom/text-top/text-bottom` | 同上 | **有偏差**。span 上直接忽略（`htmlcss/el.go:4512`）。原子盒的 `text-top/text-bottom` 被当作 `top/bottom`（line box 边缘），不是父 inline box 的文字边（`htmlcss/apply.go:94-108`）。top/bottom 对齐的是整行，而不是 aligned subtree | `blink/layout/inline/inline_box_state.cc:1180-1240`（pending descendants 机制）、`:1356-1370`（BSD） | 中 | M |
| inline-block 基线（末行基线；overflow≠visible 时用 margin-box 底边） | css2 § line-height；css-inline-3 § baseline-source | **有偏差**。有自身文本的 inline-block 返回**首行**基线 `textTopBaseline`（`htmlcss/el.go:6638-6646`）。其余情况在 `Size{}` 无约束条件下重测估算（`el.go:6623-6634`），与实际布局宽度不一致；多行按钮会错位。`baseline-source` 缺失 | `blink/layout/physical_box_fragment.h:152-166`（`FirstBaseline/LastBaseline/UseLastBaselineForInlineBaseline`，布局时产出，BSD） | 中 | M |
| `white-space` 与长手（`white-space-collapse`、`text-wrap-mode`）、`break-spaces`、`pre-line` | css-text-3 § white-space-property、§ white-space-rules | **部分**。`break-spaces` 缺失；`white-space-collapse` 长手缺失（`htmlcss/compute.go:1367-1391`）。`pre-line` 只在纯文本 Label 路径处理（`htmlcss/apply.go:1023-1037`），InlineBox 路径的 `appendInlineChild` 对非 PreserveWS 一律 `collapseInline`（`htmlcss/el.go:4260-4262`），**混排行内里的换行丢失**。`collapseFor` 把 HTML 解析器"`<pre>` 后首个换行"规则套到所有 pre-wrap 元素上（`apply.go:1026`）。`tab-size` 缺失 | `blink/layout/inline/inline_items_builder.cc`（BSD） | 中 | M |
| `text-align`（start/end/left/right/justify/match-parent、`-webkit-*`）与 `text-align-last` | css-text-3 § text-align-property、§ text-align-last-property | **有偏差**。`left` 被映射为 Start，`right` 为 End（`htmlcss/compute.go:2688-2699`），RTL 段落下 left/right 反了。`match-parent` 当作 start。`justify-all`、`text-align-last` 缺失 | 未核实 | 中（RTL） | S |
| `text-indent`（`<length-percentage>`、`hanging`、`each-line`） | css-text-3 § text-indent-property | **网页路径缺失**。只在 Label 段落生效（`htmlcss/apply.go:959`）。InlineBox 的 `options()` 不设 `FirstIndent`（`widgets/inlineflow.go:299-324`），而网页文本几乎都走 InlineBox（`buildFlow`，`htmlcss/el.go:3772`）。百分比以字号为基准（`compute.go:1326-1329`，应为包含块宽）。golden `inline-text.html#indent` 只比较盒尺寸，测不到这一点 | `blink/layout/inline/line_breaker.cc:46-55, 866-881`（百分比以可用 inline size 为基准，BSD） | 中（`text-indent:-9999px` 图片替换、段首缩进） | S |
| `word-break`（break-all/keep-all/break-word）、`overflow-wrap`（anywhere/break-word）、`line-break` | css-text-3 § word-break-property、§ overflow-wrap-property、§ line-break-property | **部分**。三者合并为一个 `BreakWord` 布尔值（`htmlcss/compute.go:1393-1405`）：`break-all` 近似为 break-word，`keep-all` 当作 normal，anywhere 与 break-word 对 min-content 的不同影响未区分（未核实）。`line-break` 缺失 | `blink/layout/inline/line_breaker.cc:4657-4666`（BSD） | 中（CJK） | M |
| `hyphens`（auto/manual/none，软连字符） | css-text-3 § hyphenation | **部分**。auto 支持（`htmlcss/compute.go:1082-1086`，`internal/typeset/hyphenate*.go`）。manual（U+00AD）：typeset 中 grep 不到 U+00AD 处理（未核实） | `blink/layout/inline/hyphen_result.cc`（BSD） | 低 | S |
| bidi：`direction`、`unicode-bidi`、`dir`、行内隔离 | css-writing-modes-4 § direction、§ unicode-bidi、§ bidi-algo | **部分**。`direction` 只用于逻辑属性映射（`htmlcss/compute.go:905-925, 1005-1016`）。InlineBox 不传 Direction（`widgets/inlineflow.go:299-313`），段落方向一律按首个强字符 auto。重排是"整行文本 + 基础字体做 caret 排序"的启发式（`internal/typeset/inline.go:1623-1690`），没有按 inline 元素做 isolate/embedding。`unicode-bidi` 缺失（grep 无）。块级布局不按 RTL 镜像 | `blink/layout/inline/inline_items_builder.cc:1467-1515`（按元素插入 bidi 控制符，BSD）；`blink/layout/inline/inline_node.cc:1328` `SegmentBidiRuns`；`blink/layout/inline/logical_line_builder.cc:699` `BidiReorder`（BSD） | 中（阿拉伯语/希伯来语站点） | L |
| `text-wrap: balance` | css-text-4 | **完整**（`htmlcss/compute.go:1381-1387`，`internal/typeset/inline.go` Balance） | `blink/layout/inline/score_line_breaker.cc`（BSD） | 低 | – |
| 行内元素的 margin/border/padding（含 `box-decoration-break`） | css2 § inline-formatting；css-break-3 | **部分**。span 的水平 margin/padding/border 作为 Inset 占位（`internal/typeset/inline.go:84-92`，`htmlcss/el.go:4461-4500`）。`box-decoration-break` 缺失 | 未核实 | 低 | S |

### 2.6 表格

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 匿名表格对象修复（缺 row/cell 时补匿名盒） | css2 § anonymous-boxes；css-tables-3 § fixup-algorithm | **部分**。只认 tr/td 标签或 display 值（`htmlcss/table.go:741-783`）。没有 table 结构的 `display:table` 当作 shrink-to-fit 块（`table.go:789-800`）。**孤立的 `display:table-cell`**（常见的 `display:table-cell;vertical-align:middle` 居中法）不生成匿名表格，退化为普通流 | `blink/layout/table/`（BSD；未核实具体行） | 中 | M |
| 单元格 `vertical-align`（UA 默认 middle、baseline 行对齐） | css2 § height-layout；css-tables-3 § bounding-box-assignment；css-align-3 § distribution-block | **缺失**。`valign` 属性被映射成 `vertical-align`（`htmlcss/presentational.go:67-71`），但没有任何代码消费它（`vertical-align` 只用于行内：`htmlcss/apply.go:94-108`、`htmlcss/el.go:4501`）。UA 表也没有 `tbody/thead{vertical-align:middle}`（`htmlcss/ua.go:278-284`）。单元格以 grid 默认 stretch 拉伸，内容**一律贴顶**；Chrome 默认居中（`blink/html/resources/html.css:256-296`，LGPL）。golden 只比较单元格盒，测不到 | `blink/layout/block_layout_algorithm_utils.cc:16-110` `ComputeContentAlignment`（table cell 分支，BSD） | **高** | S |
| 自动表格布局（列宽分配、百分比列、colspan） | css2 § auto-table-layout；css-tables-3 § width-distribution-algorithm、§ computing-column-measures | **部分**。max/min 两档加比例分配（`htmlcss/table.go:315-500`）。**单元格百分比宽度被忽略**：只读 `ch.Style().Width` 的 px（`table.go:349`），`<td width="30%">` 失效。`<col>` 的百分比只相对表格**声明的** px 宽（`table.go:707-719`）。没有 css-tables-3 的 min/percent/specified/max 四档 guess | `blink/layout/table/table_layout_utils.cc:145-166`（百分比总量裁剪）、`:466-770` `DistributeInlineSizeToComputedInlineSizeAuto`（BSD） | 中-高 | M |
| 固定表格布局 | css2 § fixed-table-layout；css-tables-3 § width-distribution-in-fixed-mode | **部分**。只取首行 px 宽和 `<col>`（`htmlcss/table.go:353-358, 383-403`）。百分比列、表格宽度不足时的处理缺失 | `blink/layout/table/table_layout_utils.cc:779-890` `SynchronizeAssignableTableInlineSizeAndColumnsFixed`（BSD） | 低-中 | S |
| 行高分配、表格 height 大于内容时分配给行 | css2 § height-layout；css-tables-3 § height-distribution-algorithm | **部分**。`<tr>` 高度作为行最小值（`htmlcss/table.go:110-121`）；表格 height 转成 min-height（`table.go:162-168`）。多出的高度不分配给行（未核实 grid 是否拉伸） | `blink/layout/table/table_layout_utils.cc:172-330` `ComputeMinimumRowBlockSize`（BSD） | 低 | M |
| `border-collapse` 冲突解决（宽度 > 样式 > 来源优先级） | css2 § collapsing-borders、§ border-conflict-resolution；css-tables-3 § border-conflict-resolution-algorithm | **有偏差**。每个单元格取一个"代表边"（最宽的一侧）并各分一半（`htmlcss/table.go:521-591`）。表格自身的边框只是减半（`table.go:169-173`）。没有相邻格、行、组、列之间的冲突比较 | `blink/layout/table/table_borders.cc:24` `IsSourceMoreSpecificThanEdge`（BSD） | 中 | M |
| `border-spacing`（双值）、`empty-cells`、`caption-side` | css-tables-3 § border-spacing-property、§ caption-side-property | **部分**。border-spacing 只取第一个值（`htmlcss/table.go:808-815`）。**`caption-side` 只从内联 `style` 属性读取**（`table.go:599-610`），类选择器上的规则无效。`empty-cells` 缺失 | 未核实 | 中 | S |
| 行/行组/列的背景与绘制分层 | css-tables-3 § drawing-table-backgrounds-and-borders | **部分**。单元格只继承 `<tr>` 的背景（`htmlcss/el.go:3183-3189`）；tbody/col 的背景缺失。行没有盒（`dom_layout_test.go:66-70` 白名单） | 未核实 | 低-中 | M |
| 表格基线、`visibility:collapse` | css-tables-3 § visibility-collapse-rendering | **缺失** | 未核实 | 低 | M |

### 2.7 列表

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| outside 标记的位置与对齐 | css-lists-3 § list-style-position-property、§ marker-pseudo | **部分**。标记用固定间距（6px 或 0.65em）挂在内容左侧，Y 取内容顶部（`htmlcss/listmarker.go:136-171`，`htmlcss/el.go:6002-6006`），不与首行基线对齐（首子元素字号更大或带 margin 时错位）。RTL 下不放到右侧 | `blink/layout/list/unpositioned_list_marker.cc:28-81`（`InlineOffset`、`ContentAlignmentBaseline`，BSD） | 中 | M |
| `list-style-position: inside`、`list-style-image` | css-lists-3 § list-style-position-property、§ image-markers | **缺失**。只出现在简写展开表里（`htmlcss/shorthand.go:128`），没有任何消费方 | `blink/layout/list/layout_inside_list_marker.cc`（BSD） | 中 | S |
| 计数器、`::marker` content、list-style-type | css-lists-3 § auto-numbering、§ content-property | **基本完整**（`htmlcss/counters.go`，`htmlcss/el.go:4912-4937`） | – | 低 | – |

### 2.8 书写模式与逻辑属性

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 逻辑属性（尺寸/margin/padding/inset/border） | css-logical-1 § dimension-properties … § border-properties | **部分**。级联期按水平书写模式和元素自身的 direction 映射成物理属性（`htmlcss/shorthand.go:333-415`），与物理属性按级联顺序竞争。`float/clear: inline-start/end` 不看 direction（`htmlcss/compute.go:1100-1110`）。logical `caption-side` 缺失 | `blink/css/css_direction_aware_resolver.cc`（BSD；未核实行号） | 低-中 | S |
| `writing-mode` / `text-orientation` / 正交流 | css-writing-modes-4 § block-flow、§ orthogonal-flows | **缺失**（COVERAGE.md:249 声明不支持）。引擎坐标全是物理坐标 | 全部算法以 logical 坐标编写：`blink/layout/block_layout_algorithm.cc:171-200` `LogicalFromBfcOffsets`（BSD） | 低（中文竖排站点为中） | L |

### 2.9 块内容对齐、其他

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 块容器上的 `align-content`（Chrome 123+） | css-align-3 § distribution-block | **缺失**。FlowLayout 不读 align-content（`htmlcss/apply.go:183-215`） | `blink/layout/block_layout_algorithm_utils.cc:16-110`（BSD） | 低-中 | S |
| `margin-trim` | css-box-4 § margin-trim-block | **缺失** | `blink/layout/block_layout_algorithm.cc:1246-1272`（BSD） | 低 | S |
| 分片（fragmentation：分页/多列的 break） | css-break-3 | **无法表达**。Measure/Layout 没有 break token。`ColumnsLayout` 存在（`layout_columns.go`），但不是分片 | `blink/layout/block_break_token.h`、`block_layout_algorithm.cc:3146-3340`（BSD） | 低（打印、多列） | L |

---

## 3. 结构性问题

### S1. 长度在级联期解析成 px，百分比与 calc 丢失参照

- **现状**：`interpret()` 调用 `parseLength(v, fs, 0)` 把大多数属性立即变成 float32（`htmlcss/compute.go:1520-1546, 1566-1567, 1614-1641`；`htmlcss/values.go:341-385`）。只有少数属性额外开了 "Pct" 字段（`WidthPct`、`MaxWidthPct`、`InsetPct`、`FlexBasisPct`），或存了原始表达式（`widthExpr`、`htmlcss/el.go:2809-2831`）。每加一个属性的百分比支持都要新开字段，漏掉的就静默变成 0 或负数。2.1–2.3 节的"高"影响行（百分比 padding/margin、min/max 和 inset 的 `calc(%)`、relative 的百分比）都源于此。
- **Blink**：ComputedStyle 保存 `Length`（fixed/percent/calc/auto/关键字），布局时用 `ConstraintSpace` 提供的 `PercentageResolutionSize` 和 `MarginPaddingPercentageResolutionSize` 解析（`blink/layout/constraint_space.h:187-231`；`blink/layout/length_utils.cc:1521-1548`）。参照值只在布局时才确定，"参照为 0"这一类 bug 在结构上不会出现。
- **建议**：引入 `LengthPct{px, frac, kind}`（kind 覆盖 auto/none/关键字/表达式），所有 box 属性统一存它；布局层的一个 `resolve(len, basis, indefinite)` 函数负责全部解析。

### S2. "0 表示未设置"的哨兵约定

- **现状**：`qui.Style` 的 Width/Min/Max/Margin 都用 0 表示 auto/none（`layout.go:83-135`）。显式 `max-height:0` 要用 1/1024 px 冒充（`htmlcss/compute.go:2892-2903`）；`height:0` 要另加 `HeightSet` 并由 `zeroHeight` 补丁处理（`htmlcss/el.go:5252-5269`）；flex 项的 `min-width:auto` 要回查原始字符串 `cs.raw`（`htmlcss/apply.go:593-597`）。负数和无效值（`max-width:-10px`，或 calc 求出的负值）也会落入"0 → 1/1024"分支，`collapseEdges` 也因此无法区分 `height:0` 和 auto（`layout_flow.go:224-225`）。
- **Blink**：`Length::Auto()`、`Length::None()` 是独立类型；`IsAuto()`、`IsNone()` 显式判断（例如 `blink/layout/absolute_utils.cc:270-279`）。
- **建议**：让 S1 的 `LengthPct` 一并承载 auto/none，逐步淘汰 `Style` 上的数值哨兵（htmlcss 层可以先行，qui 原生 widget API 保持兼容）。

### S3. 布局协议只有 `Measure(Size)→Size`，缺少约束空间和布局结果对象

- **现状**：可用尺寸只有一个 `Size`，没有以下区分：
  - definite / indefinite / min-content / max-content 四类可用尺寸（只能用全局计数 `pctIndefinite` 模拟，`layout.go:210-247`）；
  - 百分比参照尺寸与可用尺寸分开；
  - stretch 与 fit-content 两种 auto 行为；
  - BFC 偏移、exclusion space、margin strut、clearance offset。

  布局结果也只有一个 `Size`，因此其余信息全靠副作用或重测得到：
  - 基线：`InlineBaseline` 以 `Size{}` 重测（`htmlcss/el.go:6600-6646`）；
  - 末端 margin：`edgeMargin` 递归重测，并读取旧的 `Bounds()`（`layout_flow.go:252-288`）；
  - 逃逸浮动：Measure 时写入 `FloatState.Escaped`，`FlowFloatExclusions` 绕过 memo 强制重测（`layout_flow.go:543-552`，`layout_float.go:234-253`）；
  - 滚动溢出：`scrollOverflowAt` 先 Layout 再遍历（`htmlcss/el.go:5149-5182`）。

  测量缓存的键只有 `(avail, indef)`（`layout_measure_cache.go:59-62, 103-114`）。浮动、margin strut、百分比基准这些输入变化时，只能靠各自调用 `InvalidateLayout` 来让缓存失效（`layout_float.go:226-230`），漏一处就出现陈旧结果（`QUI_DEBUG_LAYOUT_CACHE` 的存在本身就说明这一点）。
- **Blink**：
  - `ConstraintSpace` 携带 available/percentage size、fixed-size 标志、auto 行为、exclusion space、margin strut、BFC offset、clearance offset（`blink/layout/constraint_space.h:155, 183-231, 443-479, 650`）；
  - `LayoutResult` 携带不可变片段（含 first/last baseline：`blink/layout/physical_box_fragment.h:152-166`）、end margin strut、`IsSelfCollapsing`、`IsPushedByFloats`（`blink/layout/layout_result.h:395-412`）；
  - 缓存按完整约束空间比较，并能在 BFC 内平移复用（`blink/layout/layout_utils.cc:418-480`）。
- **影响**：margin 折叠、浮动、基线、百分比这四类 bug 都根源于此，逐点修补只会继续增加副通道。

### S4. margin 折叠用"向前看递归"实现，不是 margin strut 流

- **现状**：父流在放置子块前调用 `edgeMargin(child)`，递归下钻首/末子，并用 `MeasureChild` 判断子块是否为空（`layout_flow.go:252-288`）。复杂度随嵌套深度叠加，空块判定依赖上一次布局的宽度，clearance 与折叠的交互只能特判（`layout_flow.go:441-449, 492-496`）。静态位置的计算又独立做了一遍，并且不折叠（`widget_container.go:562-569`）。
- **Blink**：把问题反转，strut 作为输入向下传、作为输出向上传，BFC 块偏移在遇到非空内容时才解析，浮动在偏移解析前保持"未定位"（`blink/layout/block_layout.md:180-200`；`blink/layout/block_layout_algorithm.cc:3843-3900` `ResolveBfcBlockOffset`；`:1841-2000` 中需要时中止并重排）。

### S5. 行内元素是"折叠成 span"还是"原子盒"，取决于与布局无关的属性

- **现状**：`foldableInline`（`htmlcss/el.go:4119-4170`）和 `spanFoldable`（`:4434-4453`）根据下列条件决定一个 `display:inline` 元素是否进入 IFC：事件处理器、`id`（非 webCompat 模式下）、opacity、transform、shadow、hover 是否改变盒装饰。一旦变成原子盒，它就按 inline-block 语义处理：line-height 高的盒（白名单 `dom_layout_test.go:60-63`）、不跨行断开、宽度 shrink-to-fit。被折叠的 span 则失去 relative 偏移、包含块身份和 abs 后代（`el.go:4316`）。
- **Blink**：`LayoutInline` 始终是 inline box。`InlineItemsBuilder` 把开/闭标签、原子 inline、浮动、OOF、block-in-inline 统一编码为 InlineItem（`blink/layout/inline/inline_items_builder.cc:1313-1318, 1467-1515`）。命中测试和绘制基于片段（FragmentItem），不需要每个元素一个 widget。

### S6. 表格映射到 GridLayout

- **现状**：单元格被平铺到 grid 上，tr/tbody 没有盒（`htmlcss/table.go:9-18, 122-160`）。以下内容在 grid 模型里没有位置：单元格内容的块向对齐、行/列/组的背景层、collapse 边框冲突、基线行对齐、`visibility:collapse`、百分比列与四档 guess 分配。
- **Blink**：独立的 table/section/row 算法，加上 `TableBorders`、`table_layout_utils`（`blink/layout/table/table_layout_utils.cc:145-166, 466-770`；`table_borders.cc:24`）。

### S7. 绘制顺序是 widget 树序加定位分层

- **现状**：浮动、行内内容、块背景之间没有 Appendix E 的阶段划分（`widgets/box.go:603-633`），浮动可能被后续块的背景遮住，命中测试同样如此。
- **Blink**：按 PaintPhase 分阶段（`blink/paint/box_fragment_painter.cc:472-489, 1526`）。

### S8. fixed/sticky 由 ScrollView 后置二次布局

- **现状**：fixed 元素先被最近的定位祖先放置，再由 `ViewportPositioned`/`PlaceFixed` 覆盖（`layout_viewport.go:58-117`，`widgets/scroll.go:357-425`）。fixed 的包含块规则（transform/filter/contain/will-change）因此只能在"收集"阶段特判，目前没有特判。sticky 通过直接改 Bounds 实现（`widgets/scroll.go:417-421`），会与正常布局缓存互相覆盖（代码里已有 `stickyBase/stickyPlaced` 的补偿逻辑）。
- **Blink**：fixed 的容器由样式决定（`blink/layout/layout_object.cc:2017-2090`，LGPL）。sticky 是绘制和合成层的偏移，不改布局几何（`blink/layout/layout_box_model_object.cc:531`，LGPL）。

### S9. 高度百分比的 definite 判定在样式期完成

- **现状**：`resolveHeightDefiniteness` 只看父样式（`htmlcss/compute.go:1722-1749`），无法知道布局期的 definite 来源：flex 的 definite flex-basis、abspos 包含块不是父元素、表格单元格等。
- **Blink**：由父算法在 `ConstraintSpace` 中决定是否 fixed/definite（`blink/layout/constraint_space.h:443-463`）。

---

## 4. WPT

目录：`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css`。

统计口径：排除 `reference/`、`support/`、`resources/` 和 `*-ref*`。testharness = 引用 `testharness.js`；reftest = 含 `rel=match/mismatch`；check-layout = 引用 `check-layout-th.js`，它用 `data-expected-width/height/offset-x/y` 属性断言盒几何，**最适合直接接到 golden 机制**。

| 目录 | 文件数 | testharness | reftest | check-layout |
|---|---|---|---|---|
| CSS2/normal-flow | 868 | 31 | 751 | 12 |
| CSS2/floats | 164 | 20 | 123 | 4 |
| CSS2/floats-clear | 249 | 2 | 214 | 0 |
| CSS2/positioning | 579 | 9 | 520 | 1 |
| CSS2/abspos | 33 | 4 | 29 | 0 |
| CSS2/linebox | 249 | 7 | 190 | 1 |
| CSS2/tables | 1140 | 2 | 373 | 0 |
| CSS2/text | 564 | 0 | 403 | 0 |
| css-display | 134 | 41 | 90 | 0 |
| css-sizing（含 aspect-ratio 297、stretch 78） | 791 | 214 | 569 | 97 |
| css-box | 95 | 53 | 42 | 8 |
| css-position（含 sticky 116、static-position 36） | 396 | 116 | 253 | 4 |
| css-overflow（含 scrollbar-gutter 55 个文件名） | 1026 | 249 | 721 | 24 |
| css-inline | 271 | 60 | 204 | 14 |
| css-text（white-space 479、text-indent 29、text-align 110、word-break 105、overflow-wrap 59、line-breaking 133） | 1980 | 379 | 1419 | 7 |
| css-tables | 356 | 142 | 173 | 45 |
| css-lists | 255 | 38 | 198 | 0 |
| css-logical | 92 | 86 | 6 | 4 |
| css-writing-modes | 1376 | 87 | 1141 | 0 |
| css-align/blocks | 58 | 37 | 21 | 34 |

其他统计：
- margin 折叠相关文件：`CSS2/floats-clear` 34 个、`CSS2/normal-flow` 12 个（按文件名 `*margin-collapse*` 统计）。
- 宽高族：`CSS2/normal-flow` 中 `max-height` 75、`min-height` 73、`max-width` 73、`width` 68、`min-width` 67、`block-in-inline-insert` 41、`block-formatting-contexts` 15。
- 竖向对齐：`CSS2/linebox` 中 `vertical-align` 115 个；`css-inline/baseline-source` 18 个。
- `CSS2/normal-flow`、`floats`、`floats-clear`、`positioning`、`linebox` 五个目录中有 458 个文件引用 Ahem 字体（`wpt/fonts/Ahem.ttf` 存在）。

**低成本接入路径：**

1. **check-layout-th.js 测试（共约 255 个）**。分布：css-sizing 97、css-tables 45、css-align/blocks 34、css-overflow 24、css-inline 14、CSS2/normal-flow 12、css-box 8、css-text 7 等。断言写在 `data-expected-*` 属性上，可以不跑 JS：在 Go 侧解析 HTML，用 htmlcss 布局，读取 El 的 bounds 并对照属性。形式与现有 `TestDOMLayout`（`htmlcss/dom_layout_test.go:20-88`）几乎一样。注意 `offset-x/y` 相对 offsetParent，需要实现正确的 offsetParent（目前 q-browser 是错的：`q-browser/internal/js/bind_element.go:307`）。
2. **reftest（数千个）**。需要像素对比：qui 可以 headless 渲染测试页和参照页（`QUI_SNAPSHOT`），然后比对 PNG。前提是 htmlcss 能加载 Ahem 字体（fixture 已经能用 `@font-face` 加载本地 TTF：`htmlcss/testdata/layout/table.html:3`），且 WPT 参照页多用纯色块，所以对文本渲染差异不敏感。建议先跑 `CSS2/normal-flow`、`CSS2/floats-clear`、`CSS2/positioning`、`CSS2/abspos`（共 1514 个，Ahem 为主）。
3. **testharness（需要 JS）**。只能经 q-browser 运行；testharness.js 能否在 q-browser 的 JS 引擎里跑通：未核实。
4. **现有 golden 的盲区**：只记录**带 id 元素的 border box**（`dom_layout_test.go:23-25`），看不到折叠 span 内的文字位置。因此本报告中的 text-indent、表格单元格内容的竖向对齐、行内 relative 偏移都可能"golden 全绿但与 Chrome 不同"。建议让 `widgets/scripts/web/dom-layout.mjs` 额外录制每个 id 元素首个文本节点的 `Range.getClientRects()`，Go 侧用 `InlineBox` 片段进行对比。

---

## 5. 建议的重做顺序

先做最小且安全的步骤，每步都给出验收标准。验收里的 golden 指 `htmlcss/testdata/layout` 新增 fixture，由 Chrome 录制（`REFRESH_REF=1`）。

1. **LengthPct 表示（S1、S2 第一步，只改 htmlcss 计算层与解析函数）**
   - 内容：margin/padding/inset/min/max 存成 `{px, frac}`，`calc` 按线性拆分（复用 `parseLengthPct`，`htmlcss/values.go:429-451`）；非线性表达式保留原文，在布局期求值；布局期按包含块宽解析 margin/padding。
   - 覆盖规范：css2 § margin-properties / § padding-properties / § min-max-widths；css-position-3 § insets。
   - 验收：新 golden 覆盖 `padding-bottom:56.25%`、`margin:0 5%`、`max-width:calc(100% - 2rem)`、`max-width:min(100%,600px)`、`left:calc(50% - 100px)`、`top:-50%`、`position:relative;left:10%`，全部 ±1px；CSS2/normal-flow 中 min/max-width 的 check-layout 测试全部通过。
2. **abspos 求解按 css-position-3 §4 重写 `placeAbsolute`**
   - 内容：IMCB → fit-content/stretch 自动尺寸 → auto margin 求解 → 过约束按方向忽略一侧 inset。
   - 覆盖规范：§ resolving-inset-overconstraint、§ abspos-auto-size、§ abspos-margins。
   - 验收：golden 覆盖 `inset:0;margin:auto;width;height` 居中、`left:200px` 长文本折行宽度、`left:0;right:0;width:50%`；`css-position/static-position`（36）和 `CSS2/abspos`（33）用 reftest 管线通过率 ≥80%。
3. **行内定位语义**
   - 内容：带 `position` 的 inline 元素不再丢失偏移，可以做成原子 span 并带偏移，或给片段加 offset；折叠 span 下的 abs/fixed 后代改由包含块收集，静态位置取 span 片段。
   - 验收：golden 覆盖 normalize.css 的 `sup`、`<a><span style=position:absolute>` 徽标可见且位置正确；新增 `Range` 录制后，文字 y 偏移 ±1px。
4. **表格补齐**
   - 内容：单元格 vertical-align（UA 规则 `thead,tbody,tfoot{vertical-align:middle}`、`tr,td,th{vertical-align:inherit}`）；单元格内容块向对齐；百分比列（单元格与 `<col>`）；`caption-side` 改走级联；border-spacing 支持双值。
   - 覆盖规范：css2 § height-layout、§ auto-table-layout；css-tables-3 § width-distribution-algorithm。
   - 验收：css-tables check-layout 45 个通过率 ≥70%；golden 覆盖不同高度单元格的内容 y、`<td width=30%>`。
5. **文本**
   - 内容：InlineBox 接上 `FirstIndent`（百分比以包含块为基准）、`Direction`、`text-align` 的物理 left/right、`pre-line` 在混排行内保留换行、`break-spaces`、`word-break` 拆分为三态。
   - 验收：`css-text/text-indent`（29）、`css-text/white-space` 中 pre-line/break-spaces 子集通过 reftest；golden 用 Range 录制验证 text-indent。
6. **尺寸关键字与 aspect-ratio**
   - 内容：width/height/min/max 支持 `min-content`/`max-content`/`fit-content`/`stretch`；`aspect-ratio: auto && <ratio>`；min/max 经比例传递。
   - 验收：`css-sizing` check-layout 97 个通过率 ≥70%；`css-sizing/aspect-ratio` reftest 通过率 ≥60%。
7. **绘制与包含块规则**
   - 内容：浮动独立绘制/命中阶段（S7）；fixed 包含块按 transform/filter/backdrop-filter/contain/will-change 判定，`ViewportPositioned` 遇到这些祖先就停止收集（S8）；overflow 计算值规则；hidden 成为可程序滚动的容器；clip 不建 BFC。
   - 验收：golden 覆盖"浮动图 + 后续带背景块"像素、"transform 祖先内 fixed"位置；`css-overflow` check-layout 24 个通过。
8. **布局协议升级（S3、S4，大步，放在前述回归网之后）**
   - 内容：为 htmlcss 的流布局引入 `ConstraintSpace{avail, pctBasis, kinds, bfcOffset, exclusions, marginStrut, clearance}` 和不可变 `LayoutResult{size, baselines, endStrut, selfCollapsing, escapedFloats, scrollableOverflow}`。缓存按约束空间比较。margin 折叠改为 strut 流，浮动改为 exclusion space，基线由布局产出。可以先在 `FlowLayout` 内部实现，对外仍暴露 `Measure/Layout`。
   - 验收：现有 131 个 golden 全部通过、白名单不增加；`CSS2/normal-flow`、`CSS2/floats`、`CSS2/floats-clear` 的 reftest 通过率较第 2 步基线提升 ≥20 个百分点；`QUI_DEBUG_LAYOUT_CACHE=1` 跑全部 golden 零告警。
9. **IFC 重做（S5）**
   - 内容：inline 元素一律作为 InlineItem（开/闭标签、原子 inline、浮动、OOF、block-in-inline），不再依据事件处理器等决定是否折叠；按元素做 bidi 隔离；vertical-align 引入 pending descendants 机制，支持 top/bottom/text-top/text-bottom。
   - 验收：移除白名单中的 `[cr]-span`、`l1` 两条；`CSS2/linebox` 中 vertical-align 115 个 reftest 通过率 ≥60%；`css-inline` check-layout 14 个通过。
10. **表格专用算法（S6）、列表 inside/image 与基线对齐、block-in-inline 匿名块拆分**
    - 验收：css-tables 的 testharness 用 q-browser 跑（如可行）；`css-lists` reftest 通过率 ≥50%。
11. **最后：writing-mode / 正交流、分片**
    - 前提：第 8 步的约束空间已采用 logical 坐标。

---

## 6. 未核实清单

- 本报告中所有"代码推理"结论均未运行验证（按要求未新增测试），尤其是：
  - `max-width: calc(100% - 2rem)` 塌缩；
  - 百分比 padding/margin 为 0；
  - `left: calc(50% - 100px)` 得 −100px；
  - abspos `inset:0;margin:auto` 拉满；
  - 折叠 span 内 abs 后代不显示；
  - 表格单元格内容贴顶；
  - InlineBox 路径 text-indent 无效；
  - 浮动被后续块背景覆盖。

  建议按第 5 节第 1–5 步的 golden 先行确认。
- 空的 BFC 根（如 `overflow:hidden; height:0` 的空块）在 qui 中会自塌陷穿透 margin，Blink 是否同样处理：未核实。
- `overflow-wrap:anywhere` 与 `break-word` 对 min-content 的不同影响，qui 是否区分：未核实。
- 软连字符（U+00AD，`hyphens:manual`）在 typeset 中的处理：未核实（grep 无命中）。
- 表格高度大于内容时，多出的高度是否由 GridLayout 拉伸行：未核实。
- quirks 模式下 body 高度怪癖、百分比高度怪癖：未核实 qui 现状（grep 只见行高怪癖）。
- 以下 Blink 位置未打开源码具体行，表中已标"未核实行号"：
  - relative 偏移计算（`layout_box_model_object.cc`）；
  - 行内包含块（`inline_containing_block_utils.cc`）；
  - overflow 计算值调整（style_adjuster）；
  - 逻辑属性解析（`css_direction_aware_resolver.cc`）；
  - 匿名表格对象修复。
- testharness.js 能否在 q-browser 的 JS 引擎中运行：未核实。
- object-fit/object-position 的规范节（css-images-3）未逐节对照。
- cssom-view 的 offsetParent/clientWidth 定义未打开规范。
- `ColumnsLayout`（多列）与本模块的交互（column-span、列内浮动）未审计，属于相邻模块。
- flex/grid 内部的块/行内子布局只在接口处涉及，flex/grid 算法本身属于模块 4，未在此审计。
