# 模块 3 合并审计：块与行内格式化、定位、尺寸、溢出、表格、列表

输入：报告 A（Codex，`docs/audit/reports/03-block-inline-layout.md`）、报告 B（Opus，`docs/audit/reports-claude/03-block-inline-layout.md`），依据 `briefs/00-common.md` 与 `briefs/03-block-inline-layout.md`。

路径约定：
- qui 路径相对 `/opt/go_work/src/github.com/qizhanchan/qui/`。
- `blink/` = `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/`。
- 规范写作 `目录/Overview.bs §id`，根目录为 `/opt/cpp_work/specs/csswg-drafts`。

引用说明：
- 本次合并实际打开过的 qui 行号写成 `path:a-b`。
- Blink 行号中，本次重新打开过的有：`blink/layout/absolute_utils.cc:256-262`、`blink/layout/layout_object.cc:2017`、`blink/layout/layout_box_model_object.cc:531`、`blink/layout/block_layout_algorithm_utils.cc:17`、`blink/layout/block_layout_algorithm.cc:929-932`、`:2028-2051`。其余 Blink 行号引自原报告，标"(据 A)"或"(据 B)"。
- 许可证已逐一核对文件头：
  - LGPL：`layout/layout_object.cc`、`layout/layout_box_model_object.cc`、`layout/layout_replaced.cc`、`css/resolver/style_adjuster.cc`、`paint/paint_layer_stacking_node.cc`。
  - BSD（Chromium Authors）：`layout/absolute_utils.cc`、`layout/length_utils.cc`、`layout/block_layout_algorithm_utils.cc`、`layout/table/table_borders.cc`、`layout/inline/inline_items_builder.cc`、`paint/box_fragment_painter.cc`。
  - 其余 Blink 文件的许可证沿用原报告的标注。
- 建议只借鉴设计与算法；LGPL 代码不得逐行翻译。

运行验证：`go test -count=1 -run TestDOMLayout ./htmlcss/` 通过，覆盖 131 个 Chrome 录制的 fixture（`htmlcss/testdata/layout/*.html`），与 B 一致。A 写的是"未运行"。

---

## 1. 摘要

1. **整体状态。** 盒树就是 widget 树。布局协议只有 `Measure(Size)→Size` 和 `Layout(Rect)`。正常流、margin 折叠、浮动、绝对定位、行内排版（typeset IFC）和表格（提升为 GridLayout）都已有可用实现，131 个 golden 全绿。但 golden 只比较带 id 元素的 border box，看不到行内片段、单元格内容和绘制顺序。`COVERAGE.md` 已过时，双方都指出 float、aspect-ratio 和 abspos 百分比实际已经实现。
2. **最高风险 1：长度在级联期按百分比基准 0 解析。** 涉及流内百分比 padding/margin，以及 min/max 和 inset 里的 `calc(%)`、负百分比。例如 `max-width:calc(100% - 2rem)` 会塌缩成 1/1024px。
3. **最高风险 2：绝对定位方程不完整。** 两侧 inset 同时设置时会覆盖显式尺寸，auto margin 不参与求解，auto 尺寸不按 IMCB（inset 修正后的包含块）计算。`inset:0;margin:auto` 的居中写法因此失效。
4. **最高风险 3：被折叠的 inline span 丢失 `position`。** relative 偏移被丢弃；span 内的 absolute/fixed 后代根本不生成盒。
5. **最高风险 4：表格单元格的 `vertical-align` 完全没有消费方。** UA 表也缺少 middle 默认值，单元格内容一律贴顶。另有：单元格百分比宽度被忽略；`table-layout:fixed` 不检查 width 是否为 auto。
6. **最高风险 5：绝对定位的 blockify 错误。** absolute/fixed 把所有 `inline*` 改成 `block`，`inline-flex`/`inline-grid` 因此失去内部布局。B 原判为"完整"，本次复核否定。
7. **结构根因。** 缺少 Length/ConstraintSpace/LayoutResult 三件套：0 当哨兵、百分比基准在级联期丢失、基线和 margin strut 靠重测、浮动走副通道。行内元素是"span"还是"原子盒"取决于与布局无关的属性。表格被压平到 Grid。
8. **核实结果。** 差距表中"已复核确认"20 行、"部分成立"3 行。另有 1 条结论被否定、3 条部分成立、4 条降级或移除，详见 §7。共有 14 处分歧，均已裁决。

---

## 2. 合并差距表

影响：高/中/低。改动量：S/M/L。来源：A / B / A+B。

核实一列的取值：
- **双方一致**：抽查了所引代码。
- **已复核确认**、**已复核否定**、**部分成立**：本次打开代码后做出的裁决。
- **未复核**：单一来源、影响中或低的条目，原样沿用。

表格按影响排序，同一影响内再按改动量排序。

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| 1 | min/max、inset、margin 中的 `calc(%)`、`min()`、负百分比在级联期按基准 0 解析 | css-sizing-3 §min-size-properties / §max-size-properties；css-position-3 §insets | **有偏差**。min/max 只识别纯百分比，其余走 `parseLength(v,fs,0)`（`htmlcss/compute.go:1614-1641`）；`%` 乘以 pctRef=0（`htmlcss/values.go:378-381`）。`max-width:calc(100% - 2rem)` 求得 −32，经 `explicitMax` 变为 1/1024（`htmlcss/compute.go:2898-2903`）。inset 同理（`:1521-1548`）。`parsePercentFraction` 拒绝 ≤0（`:2288-2297`），所以 `top:-50%` 得 0 | `blink/layout/length_utils.cc` ResolveInlineLengthInternal / ComputeMinMaxInlineSizes（据 B，BSD） | 高 | S | A+B | 已复核确认 |
| 2 | absolute/fixed 的 blockify 把 `inline-flex/inline-grid/inline-table` 变成 `block` | css-display-3 §transformations | **有偏差**。`strings.HasPrefix(cs.Display,"inline")` 时一律设为 `"block"`（`htmlcss/compute.go:1553-1556`）；同文件 float 路径则用了正确的 `blockify()`（`:1100-1106`）。结果是 abs 的 inline-flex 徽标失去 flex 布局 | `blink/css/resolver/style_adjuster.cc`（据 B :278/497/611，LGPL） | 高 | S | A（B 判"完整"） | 已复核确认（B 被否定） |
| 3 | abspos auto 尺寸未对 IMCB 做 fit-content | css-position-3 §abspos-auto-size | **有偏差**。`anchorMeasure` 按整个 `parentExtent` 测量，未减去 inset 和 margin（`layout_absolute.go:222-237`）。`left:200px` 的提示框会按包含块全宽折行并溢出 | `blink/layout/absolute_utils.cc` ComputeOofInlineDimensions（据 B :622-700，BSD） | 高 | S | A+B | 双方一致 |
| 4 | text-indent 在网页（InlineBox）路径缺失；百分比基准错误 | css-text-3 §text-indent-property | **缺失/有偏差**。`InlineBox.options()` 不设 `FirstIndent`（`widgets/inlineflow.go:299-313`），只有 Label 路径接了。百分比以字号为基准（据 A/B `htmlcss/compute.go:1326`）。`text-indent:-9999px` 图片替换会失效 | `blink/layout/inline/line_breaker.cc:46, 866-881`（据 A/B，BSD） | 高 | S | A+B | 双方一致 |
| 5 | 流内百分比 padding/margin 一律为 0 | css2 §margin-properties / §padding-properties | **缺失**。`parseBox`→`parseBoxRelative(...,0)`（`htmlcss/compute.go:1566-1567, 2336-2347`）。只有 abspos 的 margin 在布局期经 `ResolveRelativeMargin` 重解（`htmlcss/el.go:2833-2838`，`layout_absolute.go:41-46`）；padding 在任何路径都不解析。`padding-bottom:56.25%`、`margin:0 5%` 失效 | `blink/layout/length_utils.cc` ComputePadding；`constraint_space.h` MarginPaddingPercentageResolutionSize（据 A/B，BSD） | 高 | M | A+B | 双方一致 |
| 6 | abspos 过约束与 auto margin | css-position-3 §abspos-margins、§abspos-layout；css2 §abs-non-replaced-width | **缺失**。`start && end` 分支取 `parentExtent - start - end`，忽略显式尺寸（`layout_absolute.go:179-188`）；auto margin 只加数值、不求解（`:98-102`）；不按 direction 选择忽略哪一侧。`inset:0;margin:auto;width;height` 会被拉满。8 种轴组合的细表见 A §2.3 | `blink/layout/absolute_utils.cc:256-262` ComputeMargins（本次打开，BSD） | 高 | M | A+B | 双方一致 |
| 7 | 折叠的 inline span 丢失 `position` 语义：relative 偏移被丢，span 内的 abs/fixed 后代不生成盒 | css-position-3 §def-cb、§relpos-insets | **缺失**。`foldableInline`/`spanFoldable` 不检查 position（`htmlcss/el.go:4119-4169, 4434-4455`）；el.go 中没有任何 `"relative"` 分支。嵌套在 span 中的 abs/fixed 后代被 `continue // ... not drawn yet` 跳过（`htmlcss/el.go:4315-4316`）。normalize.css 的 `sup{position:relative;top:-.5em}`、链接内的 abs 徽标都受影响。A 只写了"多行 inline CB 缺失"（中），实际后果更重 | `blink/layout/inline/inline_items_builder.cc`（BSD）、`inline_containing_block_utils.cc`（据 B，BSD，未核实行号） | 高 | M | B（A 部分） | 已复核确认 |
| 8 | 表格单元格 `vertical-align`（含 baseline 行对齐） | css2 §height-layout；css-tables-3 §row-layout / §bounding-box-assignment | **缺失**。`valign` 被映射成 `vertical-align`（`htmlcss/presentational.go:67-71`），但 table.go 里没有任何 vertical/align 的消费方（grep 无）。UA 表缺 `tbody/thead{vertical-align:middle}`（`htmlcss/ua.go:277-284`）。单元格被 grid 拉伸，内容贴顶 | `blink/layout/block_layout_algorithm_utils.cc:17` ComputeContentAlignment（本次打开，BSD）；行基线见 `table/table_layout_utils.cc:199`（据 A，BSD） | 高 | M | A+B | 已复核确认 |
| 9 | 尺寸关键字 `min-content/max-content/fit-content/stretch`（含 `-webkit-fill-available`） | css-sizing-3 §sizing-values；css-sizing-4 §sizing-values | **缺失**。`parseLength` 不认这些关键字（`htmlcss/values.go:341-387`），被当作 auto。Tailwind 的 `w-fit/w-max/w-min` 退化 | `blink/layout/length_utils.cc:46,110-120`（据 A/B，BSD） | 高 | M | A+B | 双方一致 |
| 10 | "0=未设置"哨兵：显式 0、负值、auto 无法区分 | css-sizing-3 §preferred-size-properties | **有偏差**。`zeroMax=1/1024`（`htmlcss/compute.go:2896-2903`）；高度靠 `El.zeroHeight` 补丁（`htmlcss/el.go:5244-5265`）；`collapseEdges` 用 `s.Height==0` 判 auto（`layout_flow.go:224-225`） | `Length::Auto/None` 独立类型（据 B `absolute_utils.cc:270-279`，BSD） | 高 | M | A+B | 双方一致 |
| 11 | fixed 元素在 transform/filter/contain/will-change 祖先内仍贴视口 | css-position-3 §def-cb | **有偏差**。`ViewportPositioned` 无条件收集 `ViewportFixed`，不看祖先（`layout_viewport.go:58-90`）。CB 标志只覆盖 positioned、transform、filter（`htmlcss/apply.go:323-327`），contain 和 will-change 不在内 | `blink/layout/layout_object.cc:2017` ComputeIsFixedContainer（本次打开，LGPL，只借鉴规则） | 高 | M | A+B | 双方一致（严重度取 A，改动量折中） |
| 12 | margin 折叠的状态传播（父子、clearance、空块穿透） | css2 §collapsing-margins、§flow-control | **部分**。正负累计公式正确（`layout_flow.go:232-247`）。父子折叠靠递归 `edgeMargin`，并且用**上一次布局的** `w.Bounds().W` 重测（`:252-288`，尤其 `:283`）。clearance 只做位置推移（`:441-449`），没有"阻断父底边折叠"的状态 | `blink/layout/geometry/margin_strut.h`、`block_layout_algorithm.cc:132-169`（据 A/B，BSD） | 高 | L | A+B | 双方一致 |
| 13 | min/max-content 贡献算法 | css-sizing-3 §intrinsic-sizes、§intrinsic-contribution | **部分**。有独立 API，但回退路径用 `Measure(Size{})` 或巨大宽度（据 A）。`FlowLayout.MaxContentWidth` 让每个浮动独占一带，不累加左右浮动（`layout_maxcontent.go:103-125`），"左浮动+文字"的 max-content 被低估 | `blink/layout/block_layout_algorithm.cc:384-470`（据 A/B，BSD） | 高 | L | A+B | 已复核确认（B 的浮动细节） |
| 14 | 显式 `width:0` 的流内块被当作 auto 填满 | css-sizing-3 §preferred-size-properties | **有偏差**。`explicitW := pref.W > 0`（`layout_flow.go:141-142`）。`explicitZeroWidth()` 已存在（`layout.go:163-166`），但此处没有调用 | `blink/layout/length_utils.cc:66`（据 A，BSD） | 中 | S | A | 已复核确认（影响由高降为中） |
| 15 | relative 定位忽略百分比和 calc(%) inset；不按 direction 选择 | css-position-3 §relpos-insets | **有偏差**。`relOffset` 只读 px 字段（`htmlcss/apply.go:330-335, 405-413`），`InsetPct` 被忽略；left/top 始终优先 | `blink/layout/relative_utils.cc:18-82`（据 A，BSD） | 中 | S | A+B | 双方一致 |
| 16 | abspos 显式 0 尺寸被当作"需测量" | css-position-3 §abspos-layout | **有偏差**。`size <= 0 → anchorMeasure`（`layout_absolute.go:191-193, 199-201, 211-213`） | `blink/layout/absolute_utils.cc`（BSD） | 中 | S | A | 已复核确认 |
| 17 | object-fit `none/scale-down` | css-images-3 §the-object-fit | **有偏差**。`scale-down` 被当成 contain，`none` 被当成 stretch（`htmlcss/el.go:4874-4881`） | `blink/layout/layout_replaced.cc:372-393`（据 A，LGPL） | 中 | S | A+B | 双方一致（A 高 / B 中 → 中） |
| 18 | text-align 物理与逻辑值混用；match-parent | css-text-3 §text-align-property | **有偏差**。`right`/`end` 共用 `TextAlignEnd`，`left` 落入 Start（`htmlcss/compute.go:2688-2698`），RTL 下 left/right 反向；match-parent 被当作 start | `blink/css/properties/longhands/longhands_custom.cc:10026`（据 A，BSD） | 中 | S | A+B | 双方一致 |
| 19 | 段落基础方向：InlineBox 不传 `Direction` | css-writing-modes-4 §direction | **缺失**。`options()` 没有 Direction（`widgets/inlineflow.go:299-313`），段落方向一律按首个强字符自动判断 | `blink/layout/inline/inline_node.cc:1328`（据 A/B，BSD） | 中 | S | A+B | 双方一致 |
| 20 | `word-break`/`overflow-wrap` 合并成一个布尔值 | css-text-3 §word-break-property、§overflow-wrap-property | **有偏差**。`break-word/anywhere/break-all`→true，`keep-all`→false（`htmlcss/compute.go:1391-1404`）；后声明的属性覆盖前者；min-content 无法区分 | `blink/layout/inline/line_breaker.cc:4652-4680`（据 A/B，BSD） | 中 | M | A+B | 双方一致 |
| 21 | `pre-line` 在混排行内丢换行；`break-spaces` 缺失；`white-space-collapse` 长手缺失 | css-text-3 §white-space-property | **有偏差**。`pre-line` 只设 `PreserveNL`（`htmlcss/compute.go:1377-1378`），但 InlineBox 路径只看 `PreserveWS`，否则调用 `collapseInline`（`htmlcss/el.go:4260-4262`）；`ib.PreserveWhitespace = cs.PreserveWS`（`:3915`）。`break-spaces` 没有分支 | `blink/layout/inline/line_breaker.cc:4639-4710`（据 A，BSD） | 中 | M | A+B | 已复核确认（见分歧 D5） |
| 22 | `table-layout:fixed` 的启用条件；单元格百分比宽度 | css-tables-3 §table-layout-property；css2 §fixed-table-layout | **有偏差**。只看属性值就启用 fixed，不检查 width 是否 auto（`htmlcss/table.go:99`）；单元格宽度只读 `ch.Style().Width` 的 px（`:347-350`），`<td width=30%>` 失效 | `blink/layout/table/table_layout_utils.cc:779-890`（据 A/B，BSD） | 中 | M | A+B | 已复核确认 |
| 23 | `caption-side` 只读内联 style | css-tables-3 §caption-side-property | **有偏差**（`htmlcss/table.go:597-609`） | `table/table_layout_algorithm.cc:92`（据 A，BSD） | 中 | S | A+B | 双方一致 |
| 24 | `<col>`/`<colgroup>` 的 class CSS 不生效；百分比列只相对声明宽度 | css2 §columns | **有偏差**。代码注释明确"class-based CSS on `<col>` is not consulted"（`htmlcss/table.go:618-623`） | `table/table_layout_utils.cc:389, 805`（据 A，BSD） | 中 | M | A（B 有百分比部分） | 已复核确认（影响由高降为中） |
| 25 | `aspect-ratio` 的 `auto && <ratio>`、`16/9 auto`、自然比例优先 | css-sizing-4 §aspect-ratio | **有偏差**。前缀 `auto` 被直接剥掉（`htmlcss/compute.go:2846-2864`）；后缀写法 `16/9 auto` 中的 `"9 auto"` 解析失败，返回 0；作者比例覆盖图片的自然比例 | `blink/layout/layout_replaced.cc:384`（据 A，LGPL） | 中 | M | A+B | 已复核确认 |
| 26 | 替换元素约束表（§10.4）、min-height | css2 §inline-replaced-width / §min-max-widths | **部分**。`replacedSize` 依次夹 max-width → min-width → max-height，没有 min-height（`htmlcss/el.go:5416-5511`） | `blink/layout/length_utils.cc:1017-1240`（据 B，BSD） | 中 | M | A+B | 已复核确认 |
| 27 | 块中途的浮动：先 flushLine，且把 IFC 拆成两段 | css2 §floats、§float-position | **有偏差**。放置浮动前 `flushLine()`（`layout_flow.go:381`）；浮动被 blockify 后在 `buildFlow` 中归为 `kindBlock`（`htmlcss/el.go:3837-3838`），所以 `<p>文本<img float>文本</p>` 前半段不绕排 | `blink/layout/floats_utils.cc:40,218`（据 B，BSD） | 中 | M | B（A 判"部分"） | 已复核确认 |
| 28 | BFC 根避让浮动只探测 1px 条带 | css2 §floats、§block-formatting | **有偏差**。只比较 `MinContentWidth` 与 `[top,top+1)` 的带宽（`layout_flow.go:455-474`），不按实际块向尺寸验证机会区；margin 从机会区扣除 | `blink/layout/block_layout_algorithm.cc:2079-2193`（据 A/B，BSD） | 中 | M | A+B | 双方一致 |
| 29 | `clip` 建立 BFC；`hidden` 不是真正的滚动容器；overflow 计算值规则不对称 | css-overflow-3 §overflow-properties（`Overview.bs:428` 明文规定 clip 不建 FC，`:464`） | **有偏差**。hidden 与 clip 都归入 `OverflowClip`（`htmlcss/compute.go:1910-1913, 1944`），并触发 BFC（`:2601`）；只实现了 Y 方向滚动时 X 改为 auto（`:1941-1943`） | `blink/layout/layout_block_flow_hot.cc:18-56`（据 B，BSD） | 中 | M | A+B | 双方一致（见分歧 D7） |
| 30 | 根元素/body 的 overflow 传播条件 | css-overflow-3 §overflow-propagation | **有偏差**。只有 html 为 `OverflowScroll` 时 body 才保留自身 overflow（`htmlcss/el.go:2872-2887`）；html 为 hidden 或 clip 时 body 的 overflow 被错误剥离 | `blink/css/resolver/style_resolver.cc:3839`（据 A，LGPL） | 中 | S | A+B | 已复核确认（见分歧 D6） |
| 31 | 层叠收集在 `ClipChildren` 处终止，裁剪与层叠上下文耦合 | css2 §painting-order、§z-index | **有偏差**。`stackRoot` 与 `stackLayers` 都把 `ClipChildren` 当作层叠根（`widgets/stacking.go:44-50, 69`），overflow:hidden 内定位后代的 z 序与外部隔离 | `blink/paint/paint_layer_stacking_node.cc`（据 A :283-359，LGPL） | 中 | L | A | 已复核确认（影响由高降为中） |
| 32 | inline-block 基线 | css2 §leading；css-inline-3 §baseline-source | **有偏差**。有自身文本时返回**首行**基线 `textTopBaseline`（`htmlcss/el.go:6639-6642, 6701-6707`）；子块路径在 `Size{}` 下重测（`:6622-6633`）；所有 clip 一律按底边合成 | `blink/layout/physical_box_fragment.h:152-166`（据 A/B，BSD） | 中 | M | A+B | 双方一致 |
| 33 | `vertical-align: top/bottom/text-top/text-bottom` | css-inline-3 §transverse-alignment | **有偏差**。原子盒的 text-top 和 top 等同（`htmlcss/apply.go:98-107`）；span 上这四个关键字被忽略（`htmlcss/el.go:4516`） | `blink/layout/inline/inline_box_state.cc:1180-1370`（据 A/B，BSD） | 中 | M | A+B | 双方一致 |
| 34 | 多关键字 display（`inline flow-root`、`block flex`、`inline list-item`）；`inline-table` 不走表格 | css-display-3 §the-display-properties | **缺失**。Display 存原始字符串（据 A/B `htmlcss/compute.go:1087-1095, 2567-2568`），`inline-table` 不进 `buildTable`（据 A/B `htmlcss/el.go:3122`） | `longhands_custom.cc:3989-4010`（据 A/B，BSD） | 中 | M | A+B | 双方一致 |
| 35 | sticky：百分比 inset、双侧约束、逐轴 scrollport | css-position-3 §stickypos-insets | **部分**。只读 px 字段（`htmlcss/apply.go:337-345`）；约束矩形为父内容框（据 A/B `layout_viewport.go:120-151`）；通过改 Bounds 实现 | `blink/layout/layout_box_model_object.cc:531`（本次打开，LGPL） | 中 | L | A+B | 双方一致 |
| 36 | 静态位置矩形 | css-position-3 §staticpos-rect | **部分**。取上一个流内兄弟底边，不考虑折叠和浮动；flex/grid 中取内容起点（据 A/B `widget_container.go:518-574`） | `blink/layout/absolute_utils.cc:27-50`；`out_of_flow_layout_part.cc:728`（据 A/B，BSD） | 中 | L | A+B | 未复核（双方描述一致） |
| 37 | 百分比高度的 definite 判定在级联期完成；循环百分比用全局计数 | css-sizing-3 §percentage-sizing、§cyclic-percentage-contribution | **架构偏差**（据 A/B `htmlcss/compute.go:1722-1749`，`layout.go:203-247`） | `blink/layout/constraint_space.h:181-193`（据 A/B，BSD） | 中 | L | A+B | 未复核（双方一致） |
| 38 | 可滚动溢出区域（abspos 后代、transform、末端 padding） | css-overflow-3 §scrollable-overflow-calculation | **有偏差**（据 A/B `widgets/scroll.go:431-462`，`htmlcss/el.go:5112-5182`） | `blink/layout/scrollable_overflow_calculator.cc:62-147`（BSD） | 中 | L | A+B | 未复核（双方一致） |
| 39 | block-in-inline 匿名块拆分 | css2 §anonymous-block-level | **有偏差**。含块子的 inline 整体当作块（`htmlcss/el.go:3826-3827`） | `blink/layout/inline/inline_items_builder.cc:1313-1318`（据 B，BSD） | 中 | L | A+B | 双方一致 |
| 40 | bidi：`unicode-bidi`、按元素隔离、逐行重排启发式 | css-writing-modes-4 §unicode-bidi、§bidi-algo | **缺失**（据 A/B `internal/typeset/inline.go:1623-1690`） | `blink/layout/inline/inline_node.cc:1328`、`logical_line_builder.cc:699`（据 A/B，BSD） | 中 | L | A+B | 双方一致 |
| 41 | 自动表格布局的列类别与分配 | css-tables-3 §width-distribution-algorithm | **部分**。没有 percent/constrained 等四档猜测（据 A/B `htmlcss/table.go:315-500`） | `table/table_layout_utils.cc:466-770, 1010-1852`（据 A/B，BSD） | 中 | L | A+B | 双方一致 |
| 42 | 匿名表格修复、孤立的 `display:table-cell` | css-tables-3 §fixup-algorithm | **部分**（据 A/B `htmlcss/table.go:712-800`） | `table/table_layout_algorithm.cc:38`（据 A，BSD） | 中 | L | A+B | 未复核 |
| 43 | `border-collapse` 冲突解决 | css-tables-3 §border-conflict-resolution-algorithm | **有偏差**。每个单元格取一条代表边（据 A/B `htmlcss/table.go:521-591`） | `blink/layout/table/table_borders.cc:24-133`（BSD） | 中 | L | A+B | 双方一致 |
| 44 | 行高分配、表格多余高度分给行 | css-tables-3 §height-distribution | **部分**（据 A/B `htmlcss/table.go:110-186`）；grid 是否拉伸行未核实 | `table/table_layout_utils.cc:172-330, 1547`（据 A/B，BSD） | 中 | L | A+B | 未复核（见分歧 D10） |
| 45 | 表格层（行/组/列背景）、`empty-cells`、`visibility:collapse` | css2 §table-layers；css-tables-3 §visibility-collapse-rendering | **部分/缺失** | `table/table_layout_utils.cc:1530`（据 A，BSD） | 中 | L | A+B | 未复核（见分歧 D11） |
| 46 | 列表：outside 标记的位置/基线/RTL；`inside`、`list-style-image` 缺失 | css-lists-3 §list-style-position-property、§image-markers | **缺失/有偏差**。简写提取器忽略 position 和 image（`htmlcss/counters.go:132-133`）；标记固定挂在左侧（据 A/B `htmlcss/listmarker.go:136-171`） | `blink/layout/list/list_marker.cc:57-169`、`unpositioned_list_marker.cc:28-81`（据 A/B，BSD） | 中 | M | A+B | 双方一致 |
| 47 | 逻辑属性；逻辑 float/clear 不看 direction | css-logical-1 | **部分**。`inline-start` 固定映射为 left（`htmlcss/compute.go:1100-1110`） | `css_direction_aware_resolver.cc`（据 B，BSD） | 中 | M | A+B | 已复核确认（见分歧 D9） |
| 48 | writing-mode / text-orientation / 正交流 | css-writing-modes-4 §block-flow | **缺失**。全部使用物理坐标 | `block_layout_algorithm.cc:171-200`（据 B，BSD） | 中 | L | A+B | 双方一致（见分歧 D8） |
| 49 | 块内 RTL 过约束；负剩余空间 | css2 §blockwidth | **部分**。只在 `free>0` 时按 auto margin 分配，不看 direction（`layout_flow.go:504-516`） | `blink/layout/length_utils.cc:1558-1575`（据 A/B，BSD） | 中 | S | A+B | 双方一致 |
| 50 | 空 BFC 根的自身 margin 穿透折叠 | css2 §collapsing-margins | **与 Blink 有偏差**。`through := h == 0` 不排除 BFC 根（`layout_flow.go:498-500`）。CSS2.2 原文（`css2/Overview.bs:5511-5515`）没有按 BFC 排除；但 Blink 的新格式化上下文自行解析 BFC 偏移，不会自塌陷（`blink/layout/block_layout_algorithm.cc:929-932`，BSD） | 同左 | 中 | M | A（B 未核实） | 部分成立（见分歧 D3） |
| 51 | 浮动没有独立绘制/命中阶段，可能被后续块背景盖住 | css2 §painting-order（Appendix E） | **缺失**（据 B `widgets/box.go:603-633`） | `blink/paint/box_fragment_painter.cc:472-489, 1526`（据 B，BSD） | 中 | M | B | 未复核 |
| 52 | `line-clamp` / `-webkit-line-clamp` | css-overflow-4 | **缺失**。htmlcss 中 grep 不到 | `block_layout_algorithm.cc:769-790`（据 B，BSD） | 中 | M | B | 已复核确认（grep） |
| 53 | `line-break` 属性 | css-text-3 §line-break-property | **缺失** | `line_breaker.cc:4642`（据 A，BSD） | 中 | M | A+B | 双方一致 |
| 54 | q-browser 的 `offsetParent/clientWidth/scrollTop` | cssom-view | **有偏差**（据 B `q-browser/internal/js/bind_element.go:299-309`） | – | 中 | M | B | 未复核 |
| 55 | `object-position` 对位图无效 | css-images-3 §the-object-position | **部分**。只有 SVG 生效（据 A/B `htmlcss/svgimage.go:58-84`） | `layout_replaced.cc:427`（据 A，LGPL） | 中 | M | A+B | 双方一致 |
| 56 | aspect-ratio 跨比例 min/max 传递、自动最小值 | css-sizing-4 §aspect-ratio-size-transfers、§aspect-ratio-minimum | **部分**（据 A/B `htmlcss/el.go:7414-7458`） | `length_utils.cc:316, 742`（据 A/B，BSD） | 中 | L | A+B | 未复核（双方一致） |
| 57 | 分片（分页、多列 break） | css-break-3 | **无法表达**。没有 break token | `block_break_token.h`、`layout_result.h:49`（据 A/B，BSD） | 中（打印/分栏为高） | L | A+B | 双方一致 |
| 58 | contain-intrinsic-size 等 Sizing 4 扩展 | css-sizing-4 §intrinsic-size-override | **缺失** | Blink 启用状态未核实 | 中 | L | A | 未复核 |
| 59 | auto 与 scroll 的滚动条可见性 | css-overflow-3 | **有偏差**（据 A `widgets/scroll.go:1085`） | 未核实 | 中 | M | A | 未复核 |
| 60 | border-spacing 双值 | css-tables-3 §border-spacing-property | **有偏差**。`firstField(v)` 同时用作行间距和列间距（`htmlcss/table.go:806-815`） | `table_layout_utils.cc:1023, 1555`（据 A，BSD） | 低 | S | A+B | 已复核确认 |
| 61 | `rowspan=0` 被当作 1；rowspan 未限制在行组内 | whatwg-html §table-processing-model | **有偏差**。`v > 1` 才生效（`htmlcss/table.go:799-803`） | `table_layout_utils.cc:211, 1675`（据 A，BSD） | 低 | S | A | 已复核确认（影响由高降为低） |
| 62 | 无单位数字当作 px（标准模式下应整条丢弃） | css-values-4 §lengths | **有偏差**（`htmlcss/values.go:382-384`），与"font 简写裸数字"同类 | parser 层拒绝（未核实） | 低 | S | B | 已复核确认 |
| 63 | vertical-align 的 `%` 基准、middle 用块字体 | css-inline-3 §baseline-shift-property | **有偏差**。`%` 以 `LineHeight*FontSize` 为基准，normal 时为 0（`htmlcss/el.go:4517-4520`） | `inline_box_state.cc:1313-1355`（据 A/B，BSD） | 低 | S | A+B | 双方一致 |
| 64 | `overflow-clip-margin` | css-overflow-3 §overflow-clip-margin | **缺失** | – | 低 | M | A+B | 双方一致 |
| 65 | 非根滚动容器的 `scrollbar-gutter` | css-overflow-3 §scrollbar-gutter-property | **部分**。只对文档根生效（据 A/B `htmlcss/el.go:7493-7506`）；非根是 overlay 滚动条，与 macOS Chrome 一致 | `length_utils.cc:1550-1556`（据 A/B，BSD） | 低 | M | A+B | 双方一致 |
| 66 | 块容器上的 `align-content`、`justify-self` | css-align-3 §distribution-block | **缺失** | `block_layout_algorithm_utils.cc:17`（BSD） | 低 | M | A+B | 双方一致 |
| 67 | 行高 `normal`、strut、quirks | css-inline-3 §line-height-property | **基本完整**。模仿 Blink 的整数度量和 half-leading 取整（`internal/typeset/inline.go:2269-2283, 839-854`）；fallback 字体对 normal 行高的影响未核实；只实现了行高怪癖 | `inline_box_state.cc:109-159`（据 A/B，BSD） | 低 | M | A+B | 部分成立（见分歧 D4） |
| 68 | box-sizing | css-sizing-3 §box-sizing | **基本完整**。绝对尺寸与百分比都有补偿（`htmlcss/apply.go:553-569`）；与 intrinsic/零尺寸组合的缺口依附于第 10、13 行 | `length_utils.cc:104, 1528`（据 A，BSD） | 低 | S | A+B | 部分成立（见分歧 D2） |
| 69 | clearfix 启发式（`::after{clear}` 被视为 BFC） | css2 §flow-control | **启发式**（据 B `htmlcss/compute.go:2625-2632`），外部浮动对它失效 | Blink 无此特判 | 低 | S | B | 未复核 |
| 70 | `hyphens: manual`（U+00AD）；非 Darwin 平台无字典 | css-text-3 §hyphenation | **部分**（据 A `internal/typeset/hyphenate_other.go:5`） | `line_breaker.cc:4643, 4702`（据 A，BSD） | 低 | M | A+B | 未复核 |
| 71 | `tab-size` 没有接线 | css-text-3 §tab-size-property | **缺失**。InlineBox options 中没有（`widgets/inlineflow.go:299-313`） | `line_breaker.cc:4633`（据 A，BSD） | 低 | S | A+B | 双方一致 |
| 72 | `text-align-last` / `text-justify` / `justify-all` | css-text-3 §text-align-last-property | **缺失** | – | 低 | M | A+B | 双方一致 |
| 73 | quirks 布局怪癖（body 高度、百分比高度、margin quirk） | whatwg-html Rendering | **部分** | `margin_strut.h:20-30`（据 B，BSD） | 低 | M | B | 未复核 |
| 74 | `text-overflow: ellipsis` 多行；`box-decoration-break` | css-overflow-3、css-break-3 | **部分/缺失** | – | 低 | M | B | 未复核 |
| 75 | `margin-trim` | css-box-4 §margin-trim | **缺失** | `margin_strut.h:32`（据 A，BSD） | 低 | M | A+B | 双方一致 |
| 76 | inline list-item、flow-root list-item | css-lists-3 §declaring-a-list-item | **缺失**（据 A `htmlcss/counters.go:27-43`） | – | 低 | M | A | 未复核 |

---

## 3. 分歧裁决

| # | 议题 | A 说 | B 说 | 代码显示 | 裁决 |
|---|---|---|---|---|---|
| D1 | absolute/fixed 的 blockify | 有偏差，inline-flex 等被改成 block，高 | 完整，低 | `htmlcss/compute.go:1553-1556` 对任何 `inline*` 写入 `"block"`；同文件 float 路径用 `blockify()`（`:1105`） | **A 成立**，B 的"完整"被否定（第 2 行） |
| D2 | box-sizing | 部分，高 | 完整，低 | `htmlcss/apply.go:553-569` 对绝对尺寸和百分比都加了 extra；A 所说的缺口来自零尺寸和 intrinsic，已归入第 10、13 行 | **部分成立**，影响为低 |
| D3 | 空 BFC 根自塌陷 | 有偏差，"规范排除" | 未核实 | `layout_flow.go:498` 不看 BFC；CSS2.2 原文（`css2/Overview.bs:5511-5515`）**没有**按 BFC 排除；Blink 在新格式化上下文里先解析 BFC 偏移（`block_layout_algorithm.cc:929-932`），因而不自塌陷 | **部分成立**：这是与 Blink 的兼容性偏差，不是规范原文的要求；影响为中 |
| D4 | line-height / strut | 部分，高 | 基本完整，低 | `internal/typeset/inline.go:2269-2283` 按 Blink 的整数度量实现；没有发现具体缺陷 | 取 **低**，A 列的 fallback 字体问题保留为未核实 |
| D5 | 混排行内的 white-space | 混合 inline 已传 PreserveWhitespace，不应判为完全折叠 | pre-line 在 InlineBox 路径丢换行 | `pre-line` 只设 `PreserveNL`（`htmlcss/compute.go:1377-1378`），而 `appendInlineChild` 只看 `PreserveWS`（`htmlcss/el.go:4260-4262`） | **两者都对**：pre/pre-wrap 正常，pre-line 丢换行（第 21 行） |
| D6 | 根元素/body overflow 传播 | 有偏差，高 | 部分，低 | `htmlcss/el.go:2880` 只在 html 为 `OverflowScroll` 时保留 body；html 为 hidden 时 body 被错误剥离 | 缺陷**确认**；`html{overflow:hidden}` 加 body 滚动的组合不常见，取 **中** |
| D7 | clip 与 hidden 的 BFC 区分 | 高，L | 低到中，M | 代码与规范冲突已确认（`compute.go:1912, 2601`；`css-overflow-3/Overview.bs:428`） | 取 **中、M**：BFC 的修正只是一行，hidden 可滚动需要改容器 |
| D8 | writing-mode 的影响 | 高 | 低（中文竖排站点为中） | 双方都确认缺失 | 取 **中**；按 A 的意见放在重做顺序末尾 |
| D9 | 逻辑属性的影响和改动量 | 高，L | 低到中，S | 物理映射已存在；float/clear 不看 direction（`compute.go:1104-1110`） | 取 **中、M** |
| D10 | 表格行高分配 | 高，L | 低，M | 未打开 GridLayout 的拉伸路径 | 取 **中、L**，标未核实 |
| D11 | 表格层与 visibility:collapse | 高，L | 低，M | 两方都说缺失 | 取 **中、L** |
| D12 | display 单值 | 部分，高（字符串匹配、inline 拆分） | 大体完整，低 | 基本单值可用；具体缺口已分到第 2、34、39 行 | 本行降为 **低**，不单独列 |
| D13 | positioned inline 的严重度与根因 | 多行 inline CB 缺失，中 | 折叠 span 丢偏移、abs 后代不生成，高 | `htmlcss/el.go:4119-4169` 不看 position；`:4315-4316` 直接 continue | **B 的根因更准**，取高（第 7 行） |
| D14 | fixed 在 transform 内 | 高，L | 中，S | `layout_viewport.go:58-90` 无条件收集 | 取 **高、M**：收集阶段停在 CB 祖先处，再配上 fixed 专用 CB 类型 |

另外两处属于描述互补，不算分歧：
- inline-block 基线：A 说"重测推导"，B 说"有文本时取首行"。两者都成立（`htmlcss/el.go:6622-6642`）。
- BFC 避让：A 说"只探测 1px"，B 说"margin 从机会区扣除"。两者都成立（`layout_flow.go:461-466`）。

---

## 4. 结构性问题（合并）

1. **长度在级联期解析成 px，百分比基准为 0（B S1 + A 3.1）**
   - 现状：`interpret()` 用 `parseLength(v, fs, 0)`（`htmlcss/compute.go:1521-1641`；`htmlcss/values.go:341-387`）。只有少数属性另开了 `*Pct` 字段或 `widthExpr`（`htmlcss/el.go:2809-2831`），漏开的属性就静默变成 0 或负数。第 1、5、15 行都源于此。
   - Blink：ComputedStyle 保存 `Length`（fixed/percent/calc/auto/关键字）。布局时由 `ConstraintSpace` 提供 PercentageResolutionSize 和 MarginPaddingPercentageResolutionSize 来解析（据 A/B `blink/layout/constraint_space.h:181-231`，`length_utils.cc:1521-1548`，BSD）。基准只在布局时确定，"基准为 0"这类 bug 在结构上不可能出现。
2. **"0 表示未设置"的哨兵（B S2 + A 3.1）**
   - 现状：`zeroMax`、`zeroHeight`、`explicitZeroWidth` 各自补丁，补丁之间也没统一：第 14 行就是已有的 `explicitZeroWidth` 在 flow 路径漏用。
   - Blink：`Length::Auto/None` 是独立类型。
3. **布局协议只返回 Size，没有 ConstraintSpace 和 LayoutResult（A 3.2 + B S3）**
   - 现状：基线靠重测（`htmlcss/el.go:6622-6633`）；末端 margin 靠递归重测并读取旧 Bounds（`layout_flow.go:283`）；逃逸浮动写在可变的 `FloatState` 里，再绕过缓存读回（`layout_flow.go:543-552`）。缓存键只有 `(avail, indef)`。
   - Blink：`LayoutResult` 携带不可变片段、first/last 基线、end margin strut、IsSelfCollapsing 等，缓存按完整约束空间比较（据 A/B `blink/layout/layout_result.h`、`layout_utils.cc:418-480`，BSD）。
4. **margin 折叠是"向前看递归"，不是 strut 流（A 3.3 + B S4）**
   - 现状：clearance 与折叠的交互只能特判（`layout_flow.go:441-449`）。
   - Blink：strut 作为输入向下传、作为输出向上传，clearance 单独处理（据 A/B `block_layout_algorithm.cc:132-169`、`margin_strut.h`，BSD）。新格式化上下文先解析 BFC 偏移（`block_layout_algorithm.cc:929-932`，本次打开）。
5. **行内元素进入 IFC 的方式取决于与布局无关的属性（B S5 + A 3.4）**
   - 现状：`foldableInline`/`spanFoldable` 依据事件处理器、opacity、transform、hover 决定折叠还是做原子盒（`htmlcss/el.go:4119-4169, 4434-4455`）。原子盒按 inline-block 语义处理；折叠的 span 失去 position、包含块身份和 abs 后代（第 7 行）。
   - Blink：`InlineItemsBuilder` 把开/闭标签、原子 inline、浮动、OOF、block-in-inline 统一编码为 InlineItem（`blink/layout/inline/inline_items_builder.cc`，BSD）。绘制和命中基于 FragmentItem，不需要每个元素一个 widget。
6. **absolute/fixed/sticky 共用锚点位掩码和通用 CB 标志（A 3.5 + B S8）**
   - 现状：anchor 只能表达"指定了哪一侧"（`layout_absolute.go:179-218`）。fixed 由视口二次放置（`layout_viewport.go:58-90`）；sticky 直接改 Bounds。
   - Blink：fixed 容器由样式决定（`blink/layout/layout_object.cc:2017`，LGPL，只借鉴规则）；sticky 是逐轴约束，作为绘制和合成偏移（`layout_box_model_object.cc:531`，LGPL）；abs 方程单独求解（`absolute_utils.cc:256-262`，BSD）。
7. **一个标志承担裁剪、滚动、层叠、BFC 多种语义（A 3.6 + B S7）**
   - 现状：`OverflowClip`/`ClipChildren` 同时决定 BFC（`compute.go:2601`）、裁剪、层叠收集终止（`widgets/stacking.go:44-50, 69`）。浮动没有 Appendix E 的绘制阶段。
   - Blink：scrollable overflow calculator、stacking node 收集、PaintPhase 分阶段，三者独立（BSD/LGPL 见第 31、38、51 行）。
8. **表格提升为 GridLayout（A 3.7 + B S6）**
   - 现状：row、section、column 没有盒，单元格块向对齐、基线行、边框冲突、列类别、visibility:collapse 都没有位置（第 8、41-45 行）。
   - Blink：独立的 table/section/row 算法，加上 `TableBorders`（`table_borders.cc`，BSD）。
9. **百分比高度的 definite 判定在样式期完成（B S9）**
   - 现状：`htmlcss/compute.go:1722-1749` 只看父样式。
   - Blink：由父算法在 ConstraintSpace 中给出（据 B `constraint_space.h:443-463`，BSD）。
10. **观测面不足（A 4.2 + B §4 第 4 点）**
    - golden 只记录带 id 元素的 border box，看不到 IFC 片段、单元格内容位置、滚动范围、基线和绘制顺序。第 4、7、8、21 行都可能在 golden 全绿时与 Chrome 不同。

---

## 5. WPT

本次重新计数（两份报告的数字不同）。目录根为 `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css`。

统计口径：
- 计入 `.html/.htm/.xht/.xhtml/.svg`。
- 排除 `reference/`、`support/`、`resources/` 目录，以及 `*-ref*`、`*-notref*` 文件。
- H：引用 `testharness.js` 的文件数。
- R：含 `rel=match/mismatch` 的文件数。
- CL：引用 `check-layout-th.js` 的文件数，这类测试断言写在 `data-expected-*` 上，最便宜。

我的口径与 B 基本一致。A 的"全部文件"包含 support/reference，因此 R 偏高（例如 normal-flow 793 对 751）。

| 目录 | 文件 | H | R | CL |
|---|---:|---:|---:|---:|
| CSS2/normal-flow | 868 | 31 | 751 | 12 |
| CSS2/floats | 161 | 20 | 122 | 4 |
| CSS2/floats-clear | 249 | 2 | 214 | 0 |
| CSS2/positioning | 579 | 9 | 520 | 1 |
| CSS2/abspos | 33 | 4 | 29 | 0 |
| CSS2/linebox | 249 | 7 | 190 | 1 |
| CSS2/tables | 1140 | 2 | 373 | 0 |
| CSS2/text | 564 | 0 | 403 | 0 |
| css-display | 134 | 41 | 90 | 0 |
| css-sizing | 791 | 214 | 569 | 97 |
| css-box | 95 | 53 | 42 | 8 |
| css-position | 396 | 116 | 253 | 4 |
| css-overflow | 1026 | 249 | 721 | 24 |
| css-inline | 271 | 60 | 204 | 14 |
| css-text | 1980 | 379 | 1538 | 7 |
| css-tables | 356 | 142 | 173 | 45 |
| css-lists | 255 | 38 | 198 | 0 |
| css-logical | 91 | 86 | 5 | 4 |
| css-writing-modes | 1391 | 87 | 1142 | 0 |
| css-align/blocks | 58 | 37 | 21 | 34 |

- check-layout 合计 **255** 个，与 B 一致。
- 子目录计数（已包含在父目录内，不要相加，据 A）：sticky 168 个文件、aspect-ratio 317、white-space 644、word-break 181、overflow-wrap 78、line-break 138、hyphens 122。

**最便宜的接入点（按成本排序）：**

1. **check-layout 255 个。** 在 Go 侧解析 HTML，用 htmlcss 布局，对照 `data-expected-width/height/offset-x/y`，形式与 `TestDOMLayout` 相同。
   - 分布：css-sizing 97、css-tables 45、css-align/blocks 34、css-overflow 24、css-inline 14、normal-flow 12。
   - 前提：offset-x/y 需要正确的 offsetParent（第 54 行）。
   - A 已打开的具体样例：`css-tables/fixed-layout-excess-width-distribution-001.html`。
2. **A 打开并逐一列出的 11 个试点文件**，作为"WPT 派生回归测试"，与原始 WPT 通过数分开计：
   - `CSS2/floats/float-avoids-float-with-margin-001.html`
   - `css-inline/inline-block-baseline-with-block-in-inline.html`
   - `css-text/overflow-wrap/overflow-wrap-min-content-size-001.html`
   - `css-tables/zero-rowspan-002.html`
   - `css-tables/visibility-collapse-border-spacing-001.html`
   - `css-tables/fixed-layout-excess-width-distribution-001.html`
   - `css-tables/fixed-layout-2.html`
   - `css-overflow/overflow-clip-margin-005.html`
   - `css-position/position-absolute-fit-content-auto-margin.html`
   - `css-position/sticky/position-sticky-horizontal-rtl-overconstrained.html`
   - `css-logical/logical-values-float-clear-4.html`
3. **reftest**。用 `QUI_SNAPSHOT` 无头渲染测试页和参照页，再比对 PNG。
   - 先跑 Ahem 为主的目录：CSS2/normal-flow、floats-clear、positioning、abspos，合计 1729 个文件。B 写的 1514 是按其旧计数。
   - htmlcss 可以用 `@font-face` 加载本地 TTF（据 B `htmlcss/testdata/layout/table.html:3`）。
4. **testharness**：只能通过 q-browser 运行，可行性未核实。
5. **扩展 golden 录制。** 在 `widgets/scripts/web/dom-layout.mjs` 中增加：
   - 首个文本节点的 `Range.getClientRects()`；
   - scrollWidth/Height；
   - baseline probe；
   - 指定点的 hit-test；
   - Chromium commit 号。

   golden 目前只记录 Chrome 版本（据 A `web-scrollbar-gutter.golden.json:3`）。

---

## 6. 合并后的重做顺序

两份方案的取舍：
- A 主张先建观测面，再从底层逐步上推。
- B 主张先修高频站点症状，再升级协议。

合并方案：先补观测面，再修一批局部且可验证的 S 级问题；然后引入 LengthPct，按 OOF → 表格 → 尺寸关键字的顺序推进；最后做协议升级、IFC 重做、专用表格算法和书写模式。

**第 0 步：扩展观测面（A1 + B §4.4）**
- 内容：录制 Range 片段、scroll extents、baseline、hit-test 点、Chromium commit；实现 check-layout 适配器。
- 验收：
  - 131 个现有 fixture 全部重放通过，白名单不增加；
  - 新字段在 Chrome 中稳定；
  - check-layout 适配器跑通 255 个文件，记录基线通过数；
  - 11 个试点文件建立清单。

**第 1 步：局部接线与确定的局部错误，全部 S 级**
- 范围：第 2、4、14、16、17、18、19、23、30、60、61、62、71 行，以及第 21 行的 pre-line 部分。
- 内容：
  - blockify 改用 `blockify()`；
  - InlineBox 接上 FirstIndent（百分比以包含块为基准）和 Direction；
  - text-align 区分物理值与逻辑值；
  - object-fit 补全 none/scale-down；
  - flow 中使用 `explicitZeroWidth`；
  - caption-side 改走级联；
  - border-spacing 支持双值；
  - rowspan=0；
  - root/body 传播条件；
  - pre-line 在 InlineBox 路径保留换行。
- 验收：
  - 每项有一个 Chrome golden，使用 Range 录制；
  - 同时覆盖 Label 和 InlineBox 两条路径；
  - 现有 golden 无新增差异。

**第 2 步：LengthPct 表示（B1 + A3 前半）**
- 内容：
  - margin/padding/inset/min/max 统一存 `{px, frac, kind}`；
  - 非线性表达式保留原文，在布局期求值；
  - 布局期按包含块宽度解析 margin/padding；
  - 淘汰 `zeroMax`。
- 验收：
  - golden 覆盖 `padding-bottom:56.25%`、`margin:0 5%`、`max-width:calc(100% - 2rem)`、`max-width:min(100%,600px)`、`left:calc(50% - 100px)`、`top:-50%`、`position:relative;left:10%`，全部 ±1px；
  - normal-flow 中 min/max 相关的 check-layout 测试全部通过；
  - 不再存在 1/1024 哨兵。

**第 3 步：abspos 求解器（B2 + A5 前半）**
- 内容：IMCB → fit-content/stretch → auto margin → 按 direction 处理过约束，按 min/max 重解；同时处理显式 0。
- 验收：
  - A 的 8 种轴组合 × 2 轴 × LTR/RTL 均有数值断言；
  - `position-absolute-fit-content-auto-margin.html` 的全部 subtests 通过；
  - CSS2/abspos 33 个文件与 css-position/static-position 的 reftest 通过率 ≥80%。

**第 4 步：行内定位语义（B3）**
- 内容：带 `position` 的 inline 不丢偏移；折叠 span 下的 abs/fixed 后代由包含块收集，静态位置取 span 片段。
- 验收：
  - normalize.css 的 `sup` 用 Range 录制，y 偏移 ±1px；
  - `<a><span style=position:absolute>` 徽标可见且位置正确。

**第 5 步：表格快修（B4）**
- 内容：
  - 单元格 vertical-align，包括 UA 规则 `thead,tbody,tfoot{vertical-align:middle}`、`tr,td,th{vertical-align:inherit}`；
  - 单元格百分比宽度；
  - fixed 布局的启用条件；
  - `<col>` 走级联。
- 验收：
  - css-tables 的 45 个 check-layout 通过率 ≥70%；
  - `fixed-layout-excess-width-distribution-001.html` 通过 1/1；
  - golden 覆盖不同高度单元格的内容 y 坐标。

**第 6 步：尺寸关键字与 aspect-ratio（B6）**
- 验收：
  - css-sizing 的 97 个 check-layout 通过率 ≥70%；
  - aspect-ratio reftest 通过率 ≥60%；
  - `overflow-wrap-min-content-size-001.html` 通过 1/1（需同时拆分第 20 行的 word-break/overflow-wrap）。

**第 7 步：overflow、clip、包含块、层叠（A6 + B7）**
- 内容：
  - clip 不建 BFC；hidden 成为可程序滚动的容器；按轴处理计算值规则；
  - fixed 的 CB 由 transform/filter/contain/will-change 判定；
  - 层叠收集与 ClipChildren 解耦；
  - 浮动独立绘制阶段；
  - 可滚动溢出区域。
- 验收：
  - css-overflow 的 24 个 check-layout 通过；
  - `overflow-clip-margin-005.html` 通过 1/1；
  - 同一场景同时检查 scrollWidth、像素和 hit-test。

**第 8 步：ConstraintSpace + LayoutResult，块流核心替换（A3/A4 + B8）**
- 内容：
  - 可用尺寸与百分比基准分离，区分 definite/indefinite/min/max；
  - 结果对象含 first/last 基线、end strut、self-collapsing、clearance、exclusions、overflow；
  - margin 折叠改为 strut 流；
  - 可以先在 FlowLayout 内部实现，对外仍保留 Measure/Layout。
- 验收：
  - `QUI_DEBUG_LAYOUT_CACHE=1` 跑全部 golden 零告警；
  - `float-avoids-float-with-margin-001.html` 通过 1/1；
  - normal-flow、floats、floats-clear 的 reftest 通过率比第 3 步基线提高 ≥20 个百分点；
  - 空 BFC 根不自塌陷（与 Blink 一致）。

**第 9 步：IFC 重做（A7 + B9）**
- 内容：
  - inline 元素一律作为 InlineItem，不再按事件处理器决定是否折叠；
  - 按元素做 bidi 隔离，`unicode-bidi`；
  - vertical-align 的 pending descendants 机制；
  - 浮动作为 inline item；
  - block-in-inline 拆分；
  - word-break、line-break、hyphens 各自独立保存。
- 验收：
  - 移除白名单中的 `[cr]-span`、`l1`；
  - CSS2/linebox 中 vertical-align 相关 reftest 通过率 ≥60%；
  - css-inline 的 14 个 check-layout 通过；
  - `inline-block-baseline-with-block-in-inline.html` 通过 1/1。

**第 10 步：专用表格算法与列表（A8 + B10）**
- 内容：
  - 保留 wrapper/section/row/column 结构；
  - 列类别分配、行高与基线的两遍布局、border edge grid、visibility:collapse；
  - 列表的 inside/image 标记与基线对齐。
- 验收：
  - 4 个表格试点（fixed excess、fixed-layout-2、zero-rowspan、visibility-collapse）通过 4/4；
  - css-lists reftest 通过率 ≥50%。

**第 11 步：writing-mode、正交流、分片**
- 前提：第 8 步的约束空间已采用逻辑坐标。
- 验收：
  - `logical-values-float-clear-4.html` 通过 1/1；
  - 11 个试点文件全部通过（11/11）；
  - 之后按目录公开 runnable/subtest/pass/fail/skip，模块完成的标准是范围内没有未解释的失败。

---

## 7. 被否定或降级的结论（不要再报告）

**被否定：**
1. B："blockify（float/abs/flex/grid 项）完整"。
   - 否定理由：absolute/fixed 的 blockify 把 `inline-flex/inline-grid/inline-table` 变成 `block`（`htmlcss/compute.go:1553-1556`）。

**部分成立：**
2. B："box-sizing 完整"。
   - 绝对尺寸和百分比的补偿确实完整。
   - 但零尺寸、intrinsic 尺寸组合里的缺口来自第 10、13 行。
3. A："空 flow-root 自身 margin 合并为规范所排除"。
   - CSS2.2 原文（`css2/Overview.bs:5511-5515`）没有排除 BFC。
   - 这只是与 Blink 不一致，因此降为"与 Blink 有偏差"，影响为中。
4. A："混合 inline 已传 PreserveWhitespace，不能继续按完全折叠判断"。
   - pre/pre-wrap 确实如此。
   - 但 pre-line 在 InlineBox 路径仍然丢换行（`htmlcss/el.go:4260-4262`）。

**降级：**
5. A：line-height normal/strut 定为"高"，降为**低**。
   - 实现按 Blink 的整数度量建模（`internal/typeset/inline.go:2269-2283`）；没有发现具体缺陷。
6. A：`display:none` 定为"高 S"，降为**低**，并从差距表移除。
   - A 没有给出具体缺陷，只写了"动态组合未运行验证"。
7. A：positioned 块的 padding-box 包含块定为"高 M"，从差距表移除。
   - A 自己也说明这是已有能力，不是差距。
8. A："跨元素边界 shaping 高 L"降为**未核实**，不计入差距表。
   - 证据只有"未验证"，没有反例。

**影响下调（问题本身已确认）：**
9. A："显式 width:0 高"降为**中**；`rowspan=0` 高降为**低**；col class CSS 高降为**中**；层叠收集 ClipChildren 高降为**中**。
   - 缺陷都已确认，只是真实站点出现频率较低。
10. A 与 B 在 writing-mode、逻辑属性、clip/BFC、根元素 overflow 上的极端评级（高或低），统一取**中**。理由见分歧 D6–D9。
