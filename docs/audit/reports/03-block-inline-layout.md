# Module 3 审计报告：块与行内格式化、定位、尺寸、溢出、表格

## 1. 现状概述

**结论：已有相当多的布局能力，但尚不能视为规范完整的 CSS 布局模型。优先重做的应是尺寸与约束表示、布局结果、包含块及格式化上下文边界，再替换各算法。**

本报告基于只读源码检查与文件统计；没有运行 Go 测试、WPT 或浏览器实验。下文的“有偏差”表示存在可从已打开代码直接推出的语义差异；不代表已经取得运行时失败结果。影响等级是对布局传播范围的工程判断，不是网站流量统计。

引用路径约定：

- qui 相对路径基于 `/opt/go_work/src/github.com/qizhanchan/qui`。
- `L/` = `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/layout/`。
- `C/` = 同一 Chromium 根目录下的 `third_party/blink/renderer/core/css/`。
- `P/` = 同一 Chromium 根目录下的 `third_party/blink/renderer/core/paint/`。
- 规范相对路径基于 `/opt/cpp_work/specs/csswg-drafts`。
- `H/source` = `/opt/cpp_work/specs/whatwg-html/source`。
- `W/` = `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`。

实际读取的 HEAD：qui `f2eb2632f1ab`；CSSWG `804b7b0055e8`；HTML `0e292f402d0c`；Chromium `24c111ff23b5`。后三者与指定版本一致。

### 当前实现链路

1. **DOM、样式和 widget 共用一个可变布局装配体系。** `RenderDoc` 建立实时 `El` 树及 `StyleEngine`；`interpret()` 产生 `ComputedStyle`，restyle 再调用 `applyComputed()`。普通流、行内折叠、滚动包装和表格提升均会改变实际 widget 子树。证据：`htmlcss/engine.go:42`、`htmlcss/compute.go:985`、`htmlcss/engine_live.go:989`、`htmlcss/engine_live.go:1034`、`htmlcss/el.go:4995`。规范对应 `css-display-3/Overview.bs §#the-display-properties`；Blink 将布局输入、约束和输出分开，见 `L/constraint_space.h:104`、`L/layout_result.h:41`（均 BSD）。

2. **块布局由 `FlowLayout` 同一过程完成测量和摆放。** 它处理块带、原子 inline、auto margins、margin run、float exclusions 和 clear；测量返回 `Size`，摆放修改 widget bounds。证据：`layout_flow.go:299`、`:375`、`:436`、`:562`、`:570`。规范对应 `css2/Overview.bs §#normal-flow`、`§#block-formatting`；Blink 对应 `L/block_layout_algorithm.cc:2028`、`:2040`、`:2043`（BSD）。

3. **尺寸表示正在从“0 为未设置”向局部 presence flags 演进。** `Style` 仍明确采用零值约定，但已增加 `WidthSet/HeightSet`；max-size 的显式零则以 `1/1024` 模拟。缓存也已有 epoch、失效版本及百分比 indefinite 标记，不能概括为“完全没有上下文缓存”。证据：`style.go:11`、`:73`、`htmlcss/compute.go:2896`、`layout_measure_cache.go:52`、`:58`、`:74`。规范对应 `css-sizing-3/Overview.bs §#terms`、`§#sizing-values`；Blink 使用有类型的长度、`kIndefiniteSize` 和独立百分比基准，见 `L/length_utils.cc:66`、`:149`、`L/constraint_space.h:181`（BSD）。

4. **行内排版有独立文本布局结果，但尚未形成完整 CSS fragment 模型。** `buildFlow()` 把可折叠文本、原子盒和块分组为 `InlineBox`；typeset 有行、baseline、strut、exclusions、bidi 排序及断字通道。证据：`htmlcss/el.go:3793`、`:3860`、`:3912`；`internal/typeset/inline.go:833`、`:1210`、`:1623`。规范对应 `css-inline-3/Overview.bs §#model`、`§#line-boxes`；Blink 对应 `L/inline/inline_node.cc:440`、`L/inline/inline_box_state.cc:1310`（BSD）。

5. **表格是专用列宽算法加 Grid 行列摆放。** `tr`、row group 不保留独立 widget box，cells 提升到 table；有 occupancy、跨度、auto/fixed 分支和折叠边框近似。证据：`htmlcss/table.go:10`、`:61`、`:135`、`:315`、`:521`。规范对应 `css-tables-3/Overview.bs §#table-structure`、`§#table-layout-algorithm`；Blink 对应 `L/table/table_layout_algorithm.cc:38`、`L/table/table_layout_utils.cc:194`（BSD）。

6. **浏览器宿主补齐了部分视口语义。** q-browser 启用 WebCompat、`DocumentRoot` 和 `FixedViewport`；fixed/sticky 在滚动后重新摆放。证据：q-browser `internal/browser/init.go:20`、`internal/browser/tab.go:102`、`:426`；qui `widgets/scroll.go:397`。规范对应 `css-position-3/Overview.bs §#def-cb`、`§#stickypos-insets`；Blink 对应 `L/layout_object.cc:2043`、`L/layout_box_model_object.cc:531`（均 LGPL）。

### COVERAGE.md 的可靠性

覆盖声明已经明显滞后：

- 文档称没有 float/clear，代码已有实现：`htmlcss/COVERAGE.md:153` 对照 `htmlcss/compute.go:1099`、`layout_float.go:125`。
- 文档把 aspect-ratio 列为缺口，代码已有解析、普通盒和 replaced sizing：`htmlcss/COVERAGE.md:232` 附近的 Known gaps，对照 `htmlcss/compute.go:1643`、`htmlcss/el.go:5416`、`:7414`。
- 文档对绝对百分比、混合 inline 保留空白等限制也不能直接作为现状结论：`htmlcss/COVERAGE.md:97`、`:106`，对照 `layout_absolute.go:56`、`htmlcss/el.go:3915`。

这些实现也不能反过来证明“完整”。下表按实际代码判断。

## 2. 差距表

改动量：S 为局部映射或算法修正；M 为一个子系统调整；L 为需要新的布局输入、结果或盒结构。

### 2.1 块布局、盒模型与 display

| 特性 | 规范出处（file § heading） | 现状及 qui 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 普通块 auto/显式 width、水平 auto margins | `css2/Overview.bs §#blockwidth` | **部分**：基本填充、定宽、居中存在；坐标固定从物理左侧开始，未实现 RTL 过约束侧选择。`layout_flow.go:135`、`:504` | `L/block_layout_algorithm.cc:3427`、`:3443`；`L/length_utils.cc:1558`（BSD） | 高 | M |
| 显式 `width:0` | `css-sizing-3/Overview.bs §#preferred-size-properties` | **有偏差**：已有 `WidthSet`，但 flow 块仍以 `pref.W > 0` 判断显式宽度；零宽落入填满可用带宽的分支。`style.go:73`、`layout_flow.go:141` | `L/length_utils.cc:66`（BSD）将 fixed zero 作为长度值解析 | 高 | S |
| auto/显式 height | `css2/Overview.bs §#normal-block`、`§#root-height` | **部分**：自然高度、指定高度及 BFC 包含 floats 已实现；显式零依靠 `El.zeroHeight()` 另行覆盖。`layout_flow.go:160`、`:539`；`htmlcss/el.go:5244`、`:5996` | `L/length_utils.cc:201`；`L/block_layout_algorithm.cc:1510`（BSD） | 高 | M |
| min/max clamp 与显式零 | `css-sizing-3/Overview.bs §#min-size-properties`、`§#max-size-properties` | **有偏差**：正数 clamp 存在，`max-*:0` 被改成 `1/1024`，不是精确零；max 的 presence 仍未类型化。`layout_flow.go:94`；`htmlcss/compute.go:1628`、`:2896` | `L/length_utils.cc:66`、`:149`（BSD）区分 fixed zero、auto、none | 高 | M |
| content-box/border-box | `css-sizing-3/Overview.bs §#box-sizing` | **部分**：绝对尺寸与普通百分比有 padding/border 补偿；与 intrinsic、零尺寸、replaced constraints 的组合尚不完整。`htmlcss/compute.go:1795`；`htmlcss/apply.go:553`、`:569` | `L/length_utils.cc:104`、`:1528`（BSD） | 高 | M |
| definite/indefinite 百分比基准 | `css-sizing-3/Overview.bs §#terms`、`§#percentage-sizing` | **有偏差**：样式计算阶段删除部分 height 百分比；布局仅在 `cb.H > 0` 时解析，无法表达“definite 0”。`htmlcss/compute.go:1722`；`layout.go:203`、`:260` | `L/constraint_space.h:181`；`L/length_utils.cc:204`（BSD） | 高 | L |
| 循环百分比与 intrinsic contribution | `css-sizing-3/Overview.bs §#cyclic-percentage-contribution` | **部分**：有 `pctIndefinite` 及 replaced override；它是动态作用域标记，不是逐轴、逐基准的约束。`layout.go:210`、`:242`；`htmlcss/el.go:5329` | `L/constraint_space.h:185`；`L/block_node.cc:435`（BSD） | 高 | L |
| 百分比 margin/padding | `css2/Overview.bs §#margin-properties`、`§#padding-properties`；`css-logical-1/Overview.bs §#box` | **有偏差**：一般解析传入百分比基准 0，再直接写入 Style；absolute margin 另有 CB-width resolver，普通 flow 没走该接口。`htmlcss/compute.go:1566`、`:2336`；`htmlcss/apply.go:551`；`htmlcss/el.go:2833`；`layout_absolute.go:44` | `L/constraint_space.h:210`；`L/length_utils.cc:1534`（BSD） | 高 | M |
| 百分比数学表达式 | `css-sizing-3/Overview.bs §#sizing-values`、`§#percentage-sizing` | **部分**：width/height 保留部分表达式；min/max 大多仍直接以基准 0 调 `parseLength`；flow preferred-size 不调用 `ResolveRelativeSize`。`htmlcss/compute.go:1592`、`:1614`；`htmlcss/el.go:2809`；`layout_flow.go:81` | `L/length_utils.cc:66`、`:201`（BSD）统一处理 calculated length | 高 | M |
| 相邻兄弟正负 margin 折叠 | `css2/Overview.bs §#collapsing-margins` | **部分**：最大正值加最小负值的累积正确；是否允许相邻仍依赖后述近似条件。`layout_flow.go:232`、`:492` | `L/geometry/margin_strut.h:15`、`:40`（BSD） | 高 | M |
| 父子首尾 margin 折叠 | 同上 | **部分**：检查边缘 padding/border、高度及 BFC；通过递归探测 child margin 和测量高度推导，未返回布局结果中的边缘状态。`layout_flow.go:201`、`:249`；`htmlcss/el.go:7368` | `L/block_layout_algorithm.cc:2047`；`L/layout_result.h:81`（BSD） | 高 | L |
| 空块穿透折叠 | 同上 | **有偏差**：`through := h == 0` 没检查该 child 是否建立 BFC。空 `flow-root` 的自身上下 margin 会被合并，规范排除这一情况。`layout_flow.go:498` | `L/geometry/margin_strut.h:15`；`L/block_layout_algorithm.cc:2047`（BSD） | 高 | M |
| clearance 与折叠边界 | `css2/Overview.bs §#flow-control`、`§#collapsing-margins` | **有偏差**：clear 调整位置，但 pending margin 仍合并；父子边缘递归没有携带“发生 clearance、禁止向父底边折叠”的状态。`layout_flow.go:264`、`:438`、`:529` | `L/block_layout_algorithm.cc:143`、`:160`（BSD）明确将 clearance 与 adjoining margins 分离 | 高 | L |
| BFC 建立条件 | `css-display-3/Overview.bs §#inner-model`；`css-overflow-3/Overview.bs §#overflow-properties` | **有偏差**：flow-root、float、abspos 等已识别；`clip` 与 `hidden` 一起触发 BFC；contain 仅匹配少数完整字符串。`htmlcss/compute.go:2591`、`:2601`、`:2613` | `L/constraint_space_builder.h:31`；`L/block_layout_algorithm.cc:3375`（BSD） | 高 | M |
| float 左右放置、shrink-to-fit、跨普通块传播 | `css2/Overview.bs §#floats`、`§#float-width` | **部分**：并非缺失；有 margin-box placement、逃逸与继承 exclusions、clear。存在固定次数循环及可变中间状态；极端 float 集合未核实。`layout_float.go:125`、`:174`、`:234`；`layout_flow.go:379` | `L/exclusions/exclusion_space.h:51`、`:76`（BSD） | 高 | L |
| BFC 避让 floats | `css2/Overview.bs §#floats`、`§#block-formatting` | **有偏差**：只探测顶部 1px 的空带并比较 min-content，随后不按盒实际高度验证该 opportunity。`layout_flow.go:455` | `L/block_layout_algorithm.cc:2193`（BSD）检查 fragment block-size 是否适合 opportunity | 高 | M |
| block、inline、inline-block 基本角色 | `css-display-3/Overview.bs §#outer-role`、`§#legacy-display` | **部分**：支持基本分类和原子 inline；角色仍是字符串匹配，inline 的完整盒拆分不完整。`htmlcss/el.go:3793`、`:3825`；`layout_flow.go:42` | `C/properties/longhands/longhands_custom.cc:3989`；`L/inline/inline_node.cc:449`（BSD） | 高 | L |
| 两值/多值 display | `css-display-3/Overview.bs §#the-display-properties`、`§#list-items` | **缺失/有偏差**：没有规范化 outer/inner pair；`inline flow-root` 等不能可靠进入相应布局；list-item 仅特殊识别部分组合。`htmlcss/compute.go:1088`、`:2568`；`htmlcss/counters.go:27` | `C/properties/longhands/longhands_custom.cc:3993`（BSD）调用多关键字解析 | 中 | M |
| blockification | `css-display-3/Overview.bs §#transformations` | **有偏差**：float 有映射；absolute/fixed 却把所有 `inline*` 直接改成 `block`，会丢失 inline-flex、inline-grid、inline-table 的内部布局类型。`htmlcss/compute.go:1553`、`:2574` | `C/properties/longhands/longhands_custom.cc:3989`；`L/constraint_space.h:104`（BSD）；Blink 调整 computed display 的完整链路未核实 | 高 | M |
| `display:contents` | `css-display-3/Overview.bs §#box-generation`、`§#unbox` | **部分**：保持样式父链、扁平化布局 children；仅递归 32 层，特殊 replaced/control 元素处理未核实。`htmlcss/el.go:3995`、`:4006`、`:4022`、`:5025` | `C/properties/longhands/longhands_custom.cc:4005`（BSD）；特殊元素建盒链路未核实 | 中 | M |
| `display:none` | `css-display-3/Overview.bs §#box-generation` | **部分**：有静态剪枝及实时零尺寸；完整动态组合未运行验证。`htmlcss/engine.go:70`；`htmlcss/el.go:5202` | `C/properties/longhands/longhands_custom.cc:4005`（BSD）；动态 detach 全链路未核实 | 高 | S |
| inline 中嵌套 block 的匿名盒/续片 | `css2/Overview.bs §#inline-formatting`；`css-inline-3/Overview.bs §#model` | **有偏差**：把含 block child 的 inline 整体分类为 block，未表达前后 inline continuation。`htmlcss/el.go:3825`、`:3860` | `L/inline/inline_node.cc:440`、`:451`（BSD）保存 block-in-inline 项 | 高 | L |
| block `align-content`、`justify-self` | `css-align-3/Overview.bs §#distribution-block`、`§#justify-block` | **缺失**：属性可存入 computed/style，但 `FlowLayout` 不执行块内容对齐或普通块 self-alignment。`htmlcss/compute.go:1668`、`:1682`；`htmlcss/apply.go:634`；`layout_flow.go:299` | `L/block_layout_algorithm.cc:1524`、`:3400`（BSD） | 中 | M |
| `margin-trim` | `css-box-4/Overview.bs §#margin-trim`、`§#margin-trim-block` | **缺失**：margin run 没有 trim 状态或属性入口。`layout_flow.go:232`、`:299` | `L/geometry/margin_strut.h:32`（BSD） | 低 | M |

### 2.2 Intrinsic sizing、比例和 replaced elements

| 特性 | 规范出处 | 现状及 qui 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| min-content/max-content 测量与贡献 | `css-sizing-3/Overview.bs §#intrinsic-sizes`、`§#intrinsic-contribution` | **部分**：已有独立 API、布局接口、文本/replaced override；回退路径分别使用 `Measure(Size{})`、巨大宽度及启发式阈值，尚不能替代规范贡献算法。`layout_mincontent.go:32`、`:74`；`layout_maxcontent.go:28`、`:77` | `L/block_layout_algorithm.cc:384`；`L/length_utils.cc:110`（BSD） | 高 | L |
| `width/min/max: min-content/max-content/fit-content` | `css-sizing-3/Overview.bs §#sizing-values` | **缺失**：有 intrinsic 测量能力，但尺寸属性解析没有保留这些值。`htmlcss/compute.go:1592`、`:1614`；`htmlcss/values.go:341` | `L/length_utils.cc:110`、`:118`（BSD） | 高 | M |
| fit-content 约束、stretch、Sizing 4 内在尺寸函数 | `css-sizing-3/Overview.bs §#stretch-fit-sizing`；`css-sizing-4/Overview.bs §#sizing-values`、`§#calc-size` | **缺失**：没有相应 SizeKind；`parseLength` 只处理其列出的数值函数。`htmlcss/values.go:341`；`layout.go:9` | `L/constraint_space.h:69`；`L/length_utils.cc:79`、`:118`（BSD）；Sizing 4 各新值在 Blink 的启用范围未核实 | 中 | L |
| `aspect-ratio` 普通盒基本自动尺寸 | `css-sizing-4/Overview.bs §#aspect-ratio`、`§#aspect-ratio-automatic` | **部分**：实现比例及 box-sizing；以已测尺寸、offer 和 `max()` 补算，未统一到尺寸约束求解。`htmlcss/el.go:7414` | `L/constraint_space.h:73`；`L/absolute_utils.cc:445`（BSD） | 高 | M |
| `aspect-ratio:auto <ratio>`、自然比例优先 | `css-sizing-4/Overview.bs §#aspect-ratio` | **有偏差**：解析直接去掉 `auto`，自然图片比例被作者 fallback ratio 无条件覆盖。`htmlcss/compute.go:2846`；`htmlcss/el.go:5467` | `L/layout_replaced.cc:384`（LGPL）保留 natural sizing 信息；该复合值的 Blink computed-style 表示未核实 | 高 | M |
| 跨比例 min/max transfer | `css-sizing-4/Overview.bs §#aspect-ratio-size-transfers`、`§#aspect-ratio-minimum` | **部分/有偏差**：普通盒只补 auto 轴；replaced 路径依次 clamp，未表达规范的约束转移与优先级。`htmlcss/el.go:5486`、`:7435` | `L/length_utils.cc:316`；`L/constraint_space.h:73`（BSD）；所有交叉组合未核实 | 高 | L |
| replaced 自然宽高、仅比例、指定单轴 | `css2/Overview.bs §#inline-replaced-width`、`§#inline-replaced-height`；`css-sizing-3/Overview.bs §#min-content-zero` | **部分**：已有 natural size/ratio、单轴比例推导及 compressible contribution；高度约束组合不完整，例如此路径未应用 `MinHeight`、`MaxHeightPct`。`htmlcss/el.go:5287`、`:5317`、`:5416`、`:5504` | `L/length_utils.cc:316`；`L/replaced_layout_algorithm.cc:1`（BSD） | 高 | M |
| `object-fit` 五种值 | `css-images-3/Overview.bs §#the-object-fit` | **有偏差**：cover/contain/fill 存在；scale-down 被当成 contain，none 落到 stretch。`htmlcss/el.go:4874`；`widgets/basic.go:565` | `L/layout_replaced.cc:372`、`:393`（LGPL） | 高 | S |
| `object-position` | `css-images-3/Overview.bs §#the-object-position` | **部分**：SVG 有位置通道；raster `Image` 只有 Fit，非 stretch 固定居中。`htmlcss/svgimage.go:58`、`:82`；`widgets/basic.go:538`、`:580` | `L/layout_replaced.cc:427`（LGPL） | 中 | M |
| contain-intrinsic 尺寸覆盖等 Sizing 4 扩展 | `css-sizing-4/Overview.bs §#intrinsic-size-override`、`§#intrinsic-contribution-override` | **缺失**：当前尺寸字段和 intrinsic dispatch 没有这些状态。`htmlcss/compute.go:152`；`layout_mincontent.go:74` | Blink 对这些扩展的逐项实现与启用状态 **未核实** | 中 | L |

### 2.3 定位、包含块和堆叠

| 特性 | 规范出处 | 现状及 qui 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| relative 四侧 inset、百分比、过约束 | `css-position-3/Overview.bs §#relpos-insets`、`§#insets` | **有偏差**：普通 px 偏移存在；应用只读 px 字段，不读 `InsetPct`；始终 left/top 优先，没有按 containing writing mode 选择 start。`htmlcss/compute.go:1522`；`htmlcss/apply.go:330`、`:405` | `L/relative_utils.cc:18`、`:30`、`:82`（BSD） | 高 | M |
| absolute/fixed 八种 inset/size 组合 | `css-position-3/Overview.bs §#abspos-layout`、`§#abspos-old` | **有偏差**：采用 anchor 四分支，双 inset 必然拉伸，覆盖显式 size；零尺寸仍被视作需要测量。`layout_absolute.go:155`、`:179` | `L/absolute_utils.cc:458`、`:497`、`:258`（BSD） | 高 | L |
| absolute 百分比、calc、min/max | `css-position-3/Overview.bs §#insets`、`§#abspos-auto-size` | **部分**：基本百分比及 deferred width/height 已接入；约束使用 `widgetMinSize/MaxSize`，未采用 CB-aware percentage min/max；负百分比 inset 解析亦不保留正确基准。`layout_absolute.go:56`、`:131`、`:161`；`htmlcss/compute.go:2293` | `L/absolute_utils.cc:471`；`L/length_utils.cc:66`（BSD） | 高 | M |
| absolute auto margins | `css-position-3/Overview.bs §#abspos-margins` | **缺失**：只把数值 margin 加到 inset/static point；不分配剩余空间给 auto margins。`layout_absolute.go:98`、`:127` | `L/absolute_utils.cc:256`、`:293`（BSD） | 高 | M |
| static-position rectangle | `css-position-3/Overview.bs §#staticpos-rect` | **部分**：有 inline placeholder；一般情况仍由前一 sibling 的边界推导，非 FlowLayout 默认 content 起点，不能表达完整 static rectangle 和 self-alignment。`widget_container.go:518`、`:544`；`htmlcss/el.go:7383` | `L/absolute_utils.cc:27`、`:202`；`L/out_of_flow_layout_part.cc:728`（BSD） | 高 | L |
| positioned block 的 padding-box CB | `css-position-3/Overview.bs §#def-cb` | **部分**：普通 positioned ancestor 的 padding box 正确接入；这是已有能力。`widget_container.go:488`、`:512` | `L/out_of_flow_layout_part.cc:2931`（BSD） | 高 | M |
| 多行 positioned inline 的 CB | 同上，inline fragments 规则 | **缺失**：当前通过 widget containing-block 标记和单矩形搜集，未建立首尾 inline fragment CB。`htmlcss/apply.go:317`；`widget_container.go:512`；`htmlcss/el.go:3825` | `L/out_of_flow_layout_part.cc:1080`、`:1093`、`:2962`（BSD） | 中 | L |
| fixed：viewport 与 transform/filter/contain/will-change CB | `css-position-3/Overview.bs §#def-cb` | **有偏差**：transform/filter 设置了通用 abs CB 标志，但视口遍历仍收集其内部 fixed 并执行 `PlaceFixed`；没有独立 fixed CB 类型，contain/will-change 也不进入该判定。`htmlcss/apply.go:323`；`layout_viewport.go:66`；`widgets/scroll.go:409` | `L/layout_object.cc:2043`、`:2063`、`:2070`、`:2080`（LGPL） | 高 | L |
| sticky：scrollport、百分比、双侧约束、margin box | `css-position-3/Overview.bs §#stickypos-insets`、`§#stickypos-scroll` | **有偏差**：能在滚动后移动并限制在 parent content box；sticky 分支漏传百分比；无逐轴 scrollport、负 end inset 调整和规范 position box。`htmlcss/apply.go:337`；`layout_viewport.go:120` | `L/layout_box_model_object.cc:531`、`:644`、`:668`（LGPL） | 高 | L |
| z-index、stacking context 和 hit order | `css2/Overview.bs §#z-index`、`§#painting-order`；`css-position-3/Overview.bs §#stacking` | **部分/有偏差**：有 context 标志、z 排序和反向命中；但 `ClipChildren` 被当成堆叠遍历边界，裁剪与 stacking context 被耦合。`htmlcss/apply.go:1079`；`widgets/stacking.go:44`、`:69`；`widgets/box.go:312` | `P/paint_layer_stacking_node.cc:283`、`:329`、`:359`（LGPL）以真正 stacking context 停止收集 | 高 | L |

八种轴向组合的具体核查如下；水平方向的 auto size 还需 shrink-to-fit，垂直方向需按内容求 auto height，不能用同一个“自然尺寸”替代。

| start inset | size | end inset | 当前行为与差距 |
|---|---|---|---|
| auto | auto | auto | 使用 static point，但测量使用完整 parent extent，没有完整 static-position rectangle。`layout_absolute.go:207`、`:222` |
| 指定 | auto | auto | 从 start 摆放；测量预算未扣除 start 和相应 margins。`:189`、`:222` |
| auto | auto | 指定 | 从 end 回推；测量预算未扣除 end，测量后 clamp 也可能破坏 end anchoring。`:198`、`:135` |
| 指定 | auto | 指定 | 拉伸分支存在；min/max 之后没有重新求解 inset/margin 方程。`:180`、`:135` |
| auto | 指定 | auto | static point 加显式尺寸基本存在；显式零重新测量。`:207`、`:212` |
| 指定 | 指定 | auto | 正尺寸基本存在；显式零重新测量。`:189`、`:192` |
| auto | 指定 | 指定 | 正尺寸 end anchoring 存在；显式零与百分比 min/max 不完整。`:198`、`:200` |
| 指定 | 指定 | 指定 | **确定偏差**：忽略 size，按两侧拉伸；也没有 direction-aware 过约束规则。`:180` |

以上各行共同对应 `css-position-3/Overview.bs §#abspos-layout`、`§#abspos-margins`、`§#abspos-old`；Blink 证据为 `L/absolute_utils.cc:258`、`:458`、`:497`（BSD）。

### 2.4 Overflow

| 特性 | 规范出处 | 现状及 qui 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| hidden 与 clip 的滚动/BFC 区别 | `css-overflow-3/Overview.bs §#overflow-properties` | **有偏差**：两者变成相同 clip flags；clip 错误建立 BFC；hidden 虽被部分识别为 scroll container，却没有相应滚动宿主，`ScrollIntoView` 仅访问 auto/scroll 包装。`htmlcss/compute.go:1910`、`:2601`；`htmlcss/el.go:2578`；`htmlcss/scroll_into_view.go:37` | `L/constraint_space.h:104`；`L/scrollable_overflow_calculator.cc:83`（BSD）；hidden 程序滚动完整调用链未核实 | 高 | L |
| overflow-x/y 联动与单轴滚动 | 同上；`§#scrolling` | **有偏差**：只有 Y-scroll 推导 X-auto，反向不对称；hidden 也没有作为联动的 scrollable value；绘制 clip 最后仍是单个 bool。`htmlcss/compute.go:1938`；`htmlcss/apply.go:293`；`widgets/scroll.go:427` | `L/layout_box_model_object.cc:644`（LGPL）逐轴 sticky constraints；Blink overflow computed-value 调整完整实现未核实 | 高 | M |
| auto 与 scroll 的 scrollbar 可见性 | `css-overflow-3/Overview.bs §#overflow-properties` | **有偏差**：计算后不再区分 auto/scroll；scrollbar 仅在 `maxScroll()>0` 时显示。`htmlcss/compute.go:1914`；`widgets/scroll.go:1085` | `L/length_utils.cc:1550`（BSD）；Blink scrollbar 显示策略具体分支未核实 | 中 | M |
| scrollable overflow area | `css-overflow-3/Overview.bs §#scrollable-overflow-calculation` | **有偏差**：分别遍历 descendants 的右/下 bounds，未统一纳入 line boxes、transform projection、方向性 scroll origin 和逐轴裁剪。`widgets/scroll.go:431`；`htmlcss/el.go:5149` | `L/scrollable_overflow_calculator.cc:72`、`:117`、`:147`；`L/layout_box.cc:3180`（前者 BSD，后者 LGPL） | 高 | L |
| overflow-clip-margin、clip edge | `css-overflow-3/Overview.bs §#overflow-clip-margin` | **缺失**：CSS clipping 最后写成 `ClipChildren`，没有 clip edge/扩张距离。`htmlcss/apply.go:293`；`widgets/box.go:317` | `L/scrollable_overflow_calculator.cc:72`（BSD）；扩张 clip edge 的具体计算分支未核实 | 中 | M |
| scrollbar-gutter | `css-overflow-3/Overview.bs §#scrollbar-gutter-property` | **部分**：只对 document root 减宽/偏移，支持 stable/both-edges 和宿主宽度；普通 scroller 没有 gutter 布局。`htmlcss/el.go:7493`、`:5989`；`htmlcss/el.go:4948` | `L/length_utils.cc:1550`；`L/constraint_space.h:104`（BSD）把 scrollbars 纳入布局约束 | 中 | M |
| root/body overflow propagation | `css-overflow-3/Overview.bs §#overflow-propagation` | **有偏差**：已有传播和 viewport lock；body 是否保留自己的 overflow 仅检查 html `OverflowScroll`，没有覆盖 html hidden/clip、body display:none、contain 等规范条件。`htmlcss/el.go:2872`、`:2594` | `C/resolver/style_resolver.cc:3839`（LGPL）按 root 双轴 visible 选择 body | 高 | M |

**版本注意：**本次固定的 Overflow 3 在 `Overview.bs:466` 明确允许另一轴保持 clip，形成 single-axis scroll container；不能用旧版“clip 必然计算成 hidden”的规则作为修复依据。

### 2.5 行内格式化与 CSS Text

| 特性 | 规范出处 | 现状及 qui 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 行盒、匿名 inline、跨行盒片段 | `css-inline-3/Overview.bs §#model`、`§#line-boxes`、`§#line-layout` | **部分**：有 line/frag 和 span rects；DOM inline continuation、block-in-inline 与布局盒的对应不完整。`htmlcss/el.go:3860`；`widgets/inlineflow_spans.go:134`；`internal/typeset/inline.go:1210` | `L/inline/inline_node.cc:440`；`L/physical_box_fragment.h:148`（BSD） | 高 | L |
| line-height normal、数值、长度、百分比继承 | `css-inline-3/Overview.bs §#line-height-property`；`css2/Overview.bs §#leading` | **部分**：四种基本形式及显式零已区分；normal 下全部实际 fallback fonts 对行高的影响未核实。`htmlcss/compute.go:1266`；`internal/typeset/inline.go:839` | `L/inline/inline_box_state.cc:139`、`:159`（BSD） | 高 | M |
| strut、空行与 quirks | `css2/Overview.bs §#leading`；`css-inline-3/Overview.bs §#invisible-line-boxes` | **部分**：WebCompat 下启用 strut，并有 quirks text 条件；普通模式走不同策略，空 inline/空行组合未完整验证。`htmlcss/el.go:3890`、`:3928`；`internal/typeset/inline.go:854` | `L/inline/inline_box_state.cc:281`、`:339`（BSD） | 高 | M |
| vertical-align baseline/middle/top/bottom/text-top/text-bottom | `css-inline-3/Overview.bs §#transverse-alignment`；`css2/Overview.bs §#leading` | **有偏差**：原子盒把 text-top/text-bottom 当 line top/bottom；折叠 span 的这些关键字又没有等价对齐状态。`htmlcss/apply.go:94`；`htmlcss/el.go:4501` | `L/inline/inline_box_state.cc:1192`、`:1345`、`:1356`（BSD） | 高 | M |
| vertical-align sub/super、长度和百分比 | 同上；`css-inline-3/Overview.bs §#baseline-shift-property` | **部分**：folded spans 有 shift；atomic boxes 的 mapper 无此通道；百分比以 `LineHeight*FontSize` 求值，normal 时为 0。`htmlcss/el.go:4502`、`:4518`；`htmlcss/apply.go:94` | `L/inline/inline_box_state.cc:1313`、`:1329`（BSD） | 中 | M |
| inline-block 最后一行 baseline、无行 baseline synthesis | `css2/Overview.bs §#leading`；`css-align-3/Overview.bs §#baseline-export` | **部分/有偏差**：接口存在，但从重测高度和 child 推导；未保存 first/last baseline。所有 clip 都被视为底边合成，不能区分 clip 与 scrollable overflow。`htmlcss/el.go:6600`、`:6622`、`:6639` | `L/physical_box_fragment.h:152`、`:158`、`:168`（BSD） | 高 | L |
| white-space 六种基本值 | `css-text-3/Overview.bs §#white-space-property`、`§#white-space-processing` | **部分**：normal/nowrap/pre/pre-wrap/pre-line 有状态；break-spaces 没有分支；混合 inline 已传 PreserveWhitespace，不能继续按文档判为完全折叠。`htmlcss/compute.go:1367`；`htmlcss/el.go:3915` | `L/inline/line_breaker.cc:4639`、`:4710`（BSD） | 高 | M |
| white-space longhands 与 shorthand reset | `css-text-4/Overview.bs §#white-space-property`、`§#white-space-trim` | **部分/缺失**：有 text-wrap-mode/style；没有 white-space-collapse/trim 的独立状态和完整 shorthand 组合。`htmlcss/compute.go:106`、`:1367`、`:1381` | `L/inline/line_breaker.cc:4639`、`:4710`（BSD）；各 longhand parser 未核实 | 中 | M |
| text-align start/end/left/right/match-parent | `css-text-3/Overview.bs §#text-align-property` | **有偏差**：right 与 end 共用 enum，left 与 start 共用；match-parent 落到默认 start。`htmlcss/compute.go:2688`；`internal/typeset/inline.go:1263` | `C/properties/longhands/longhands_custom.cc:10026`（BSD） | 高 | M |
| justify、最后一行、justification method | `css-text-3/Overview.bs §#text-align-last-property`、`§#text-justify-property`、`§#justify-algos` | **部分**：软换行按空格 gap 分配空间；没有独立 text-align-last/text-justify 状态，不能表达完整书写系统规则。`internal/typeset/inline.go:1226`；`htmlcss/compute.go:73` | `L/inline/line_breaker.cc:861`（BSD）；Blink justification 算法细节未核实 | 中 | L |
| text-indent 长度、百分比、混合 inline | `css-text-3/Overview.bs §#text-indent-property` | **有偏差**：Label 接收 FirstIndent；InlineBox options 未传；百分比用 font-size 作为 reference，非 containing block inline-size；hanging/each-line 未表达。`htmlcss/compute.go:1326`；`htmlcss/apply.go:959`；`widgets/inlineflow.go:299` | `L/inline/line_breaker.cc:46`、`:868`（BSD） | 高 | M |
| word-break normal/break-all/keep-all | `css-text-3/Overview.bs §#word-break-property` | **有偏差**：统一压成 BreakWord；break-all 实际是溢出时断词，keep-all 与 normal 同值。`htmlcss/compute.go:1391` | `L/inline/line_breaker.cc:4652`（BSD） | 高 | M |
| overflow-wrap normal/break-word/anywhere 与 intrinsic sizing | `css-text-3/Overview.bs §#overflow-wrap-property` | **有偏差**：break-word/anywhere 共用同一开关，无法保持“只影响 layout”与“还影响 min-content”的区别；word-break 又覆盖此开关。`htmlcss/compute.go:1393` | `L/inline/line_breaker.cc:4680`（BSD） | 高 | M |
| line-break 严格度与语言规则 | `css-text-3/Overview.bs §#line-break-property`、`§#line-break-details` | **缺失属性语义**：底层有 Unicode break opportunities，但 computed/style 没有 line-break 模式。`htmlcss/compute.go:111`；`internal/typeset/inline.go:1882` | `L/inline/line_breaker.cc:4642`（BSD） | 中 | M |
| hyphens none/manual/auto | `css-text-3/Overview.bs §#hyphenation` | **部分**：已有 auto 及语言通道；只保存 bool；非 Darwin/cgo 的 dictionary 实现返回 nil，manual/none 的软连字符差异未核实。`htmlcss/compute.go:1082`；`internal/typeset/hyphenate.go:18`；`hyphenate_other.go:5` | `L/inline/line_breaker.cc:4643`、`:4702`（BSD） | 中 | M |
| tab-size | `css-text-3/Overview.bs §#tab-size-property` | **缺失 CSS 接线**：typeset 有 tab facilities，但 htmlcss/InlineBox options 没有传入 CSS tab-size。`widgets/inlineflow.go:299`；`internal/typeset/inline.go:171` | `L/inline/line_breaker.cc:4633`（BSD）；Blink tab-size 具体计算未核实 | 中 | S |
| bidi paragraph base direction | `css-writing-modes-4/Overview.bs §#direction`、`§#bidi-para-direction` | **有偏差**：ComputedStyle 有 Direction；InlineBox options 没传 Direction，保留 `TextDirectionAuto`，不能执行显式 ltr/rtl 的 paragraph base。`htmlcss/compute.go:72`；`widgets/inlineflow.go:299`；`internal/typeset/text_shaping.go:29` | `L/inline/inline_node.cc:1328`（BSD） | 高 | M |
| unicode-bidi、isolates/overrides、跨行 bidi levels | `css-writing-modes-4/Overview.bs §#unicode-bidi`、`§#bidi-algo`、`§#bidi-box-model` | **缺失/有偏差**：IFC 逐行重建文本，再按 caret X 排 token；没有元素级 unicode-bidi 状态或段落 embedding levels 的输出。`internal/typeset/inline.go:1623`、`:1659`；`htmlcss/compute.go:72` | `L/inline/inline_node.cc:1328`、`:1406`（BSD） | 高 | L |
| 跨元素边界 shaping | `css-text-3/Overview.bs §#boundary-shaping` | **部分，完整性未核实**：有“样式边界不应产生换行机会”的处理，但 GSUB/连接字跨所有 inline 边界的结果未验证。`internal/typeset/inline.go:789` | `L/inline/inline_node.cc:1210`（BSD）；跨边界 shaping 细节未核实 | 高 | L |

### 2.6 表格、列表与书写模式

| 特性 | 规范出处 | 现状及 qui 证据 | Blink 实现及许可证 | 影响 | 改动量 |
|---|---|---|---|---|---|
| table wrapper、匿名 table fixup、CSS table roles | `css-tables-3/Overview.bs §#fixup-algorithm`；`css2/Overview.bs §#anonymous-boxes` | **有偏差**：按已知 rows/groups 收集，缺完整匿名修复；HTML tag 优先于非-none 的 computed display；inline-table 也未进入同一 table 分支。`htmlcss/table.go:712`、`:737`；`htmlcss/el.go:3122` | `L/table/table_layout_algorithm.cc:38`（BSD）；Blink 匿名建盒全过程未核实 | 高 | L |
| auto table layout、列贡献与分配 | `css-tables-3/Overview.bs §#computing-column-measures`、`§#width-distribution-algorithm` | **部分/有偏差**：有 min/max-content 与跨度分摊，但主要是按宽度比例伸缩，未保存 percent/constrained/mergeable 等列类别。`htmlcss/table.go:315`、`:423`、`:451` | `L/table/table_layout_utils.cc:1010`、`:1852`（BSD） | 高 | L |
| fixed table layout | `css-tables-3/Overview.bs §#table-layout-property`；`css2/Overview.bs §#fixed-table-layout` | **有偏差**：不论 width 是否允许 fixed 都启用；首行 spanning widths 被跳过；全为指定列时剩余宽度没有规范分配。`htmlcss/table.go:99`、`:347`、`:361`、`:399` | `L/table/table_layout_utils.cc:779`、`:824`（BSD） | 高 | M |
| col/colgroup 样式、百分比列 | `css2/Overview.bs §#columns`；`css-tables-3/Overview.bs §#computing-column-measures` | **有偏差**：只读 width attribute/inline style，明确不读 class CSS；百分比提前对 table 声明宽度求值。`htmlcss/table.go:618`、`:669`、`:687` | `L/table/table_layout_utils.cc:389`、`:805`（BSD） | 高 | M |
| colspan/rowspan occupancy、row group 边界、rowspan=0 | `css-tables-3/Overview.bs §#dimensioning-the-row-column-grid`；`H/source §#table-processing-model` | **部分/有偏差**：基本 occupancy 已有；rowspan 限制到全表末尾而非 row group；0 变成 1。`htmlcss/table.go:61`、`:74`、`:799` | `L/table/table_layout_utils.cc:211`、`:1675`（BSD）；HTML 规则见 `H/source:47998`、`:48009` | 高 | M |
| 行高、百分比高度与 rowspan 分配 | `css-tables-3/Overview.bs §#height-distribution`、`§#row-relayout`、`§#table-cell-content-relayout` | **部分**：tr 指定高度作为 Grid min；余下依赖 Grid，没有 table-specific 两遍 cell layout 与 section 分配模型。`htmlcss/table.go:115`、`:186`、`:270` | `L/table/table_layout_utils.cc:194`、`:1547`、`:1559`（BSD） | 高 | L |
| table/cell baseline 与 vertical-align | `css2/Overview.bs §#height-layout`；`css-tables-3/Overview.bs §#row-layout`、`§#bounding-box-assignment` | **缺失专用算法**：table 没有 row baseline tabulation，Grid 布局不接收 cell baseline。`htmlcss/table.go:135`、`:270`；`htmlcss/apply.go:619` | `L/table/table_layout_utils.cc:199`、`:1614`（BSD） | 高 | L |
| border-collapse 与冲突优先级 | `css-tables-3/Overview.bs §#border-conflict-resolution-algorithm`；`css2/Overview.bs §#border-conflict-resolution` | **有偏差**：以每 cell 的代表宽度/颜色重写四边；没有对相邻 cell、row、group、column、table 的边逐段竞争。`htmlcss/table.go:521`、`:555`、`:566` | `L/table/table_borders.cc:31`、`:115`、`:133`（BSD） | 高 | L |
| border-spacing 双值 | `css-tables-3/Overview.bs §#border-spacing-property` | **有偏差**：只解析第一个值，并同时作为 row/column gap。`htmlcss/table.go:135`、`:808` | `L/table/table_layout_utils.cc:1023`、`:1555`（BSD）分别使用 inline/block spacing | 中 | S |
| captions、caption-side、wrapper 尺寸 | `css-tables-3/Overview.bs §#caption-side-property`、`§#bounding-box-assignment`；`css2/Overview.bs §#model` | **部分/有偏差**：仅第一 HTML caption，side 仅来自 inline style，并将 caption 当跨全列 Grid row。`htmlcss/table.go:42`、`:146`、`:597` | `L/table/table_layout_algorithm.cc:38`、`:92`（BSD） | 中 | M |
| table layers、empty-cells、visibility:collapse | `css2/Overview.bs §#table-layers`、`§#empty-cells`；`css-tables-3/Overview.bs §#visibility-collapse-rendering` | **部分/缺失**：row/group 无独立布局盒；visibility collapse 被一般隐藏处理，不是删除 track 并重新分配的模型；empty-cells 专用行为未发现。`htmlcss/table.go:10`；`htmlcss/compute.go:23`；`htmlcss/el.go:5602` | `L/table/table_layout_utils.cc:1530`（BSD）；完整 table paint layers 未核实 | 高 | L |
| list-item、marker content、计数器 | `css-lists-3/Overview.bs §#declaring-a-list-item`、`§#marker-pseudo`、`§#auto-numbering` | **部分**：已有 marker style/content、计数器与 HTML ordinal；inline list-item 明确不支持，flow-root list-item 又被规范化成 block。`htmlcss/counters.go:27`、`:43`；`htmlcss/compute.go:1094`；`htmlcss/el.go:4912` | `L/list/list_marker.cc:72`、`:90`、`:159`（BSD）；计数器所有作用域规则未核实 | 中 | M |
| list-style-position inside/outside、RTL marker | `css-lists-3/Overview.bs §#list-style-position-property` | **有偏差**：position 被 shorthand 提取器忽略；marker 始终采用物理左侧 outside host。`htmlcss/counters.go:132`；`htmlcss/listmarker.go:158` | `L/list/list_marker.cc:57`（BSD）区分 inside/outside marker 类型 | 中 | M |
| list-style-image、marker-size/基线组合 | `css-lists-3/Overview.bs §#image-markers`、`§#marker-properties` | **部分/缺失**：当前 marker 输出是文字或几何 bullet；未接入 list-style-image；overflow scroller 的 list-item 直接不生成 marker。`htmlcss/el.go:3477`、`:3485`、`:4912` | `L/list/list_marker.cc:169`（BSD）有 image marker 分支 | 中 | M |
| logical sizes、margins、padding、insets、borders | `css-logical-1/Overview.bs §#dimension-properties`、`§#margin-properties`、`§#padding-properties`、`§#position-properties`、`§#border-properties` | **部分**：cascade 中已有按 direction 的水平映射；inline 永远是 width、block 永远是 height。`htmlcss/shorthand.go:335`、`:345`、`:370`、`:416` | `L/constraint_space.h:161`；`L/absolute_utils.cc:483`（BSD） | 高 | L |
| logical float/clear、logical corners | `css-logical-1/Overview.bs §#float-clear`、`§#border-radius-properties` | **有偏差/缺失**：inline-start 固定映成 left、inline-end 固定映成 right；逻辑圆角没有映射分支。`htmlcss/compute.go:1104`、`:1110`；`htmlcss/shorthand.go:370` | `L/block_layout_algorithm.cc:132`；`L/constraint_space.h:165`（BSD）；圆角映射具体实现未核实 | 中 | M |
| writing-mode、text-orientation、orthogonal flows | `css-writing-modes-4/Overview.bs §#block-flow`、`§#text-orientation`、`§#orthogonal-flows` | **缺失**：layout 及 logical mapping 固定物理横排坐标，没有 writing mode 约束。`layout_flow.go:306`；`htmlcss/shorthand.go:336`；`internal/typeset/inline.go:120` | `L/constraint_space.h:161`、`:169`；`L/table/table_layout_algorithm.cc:98`（BSD） | 高 | L |
| 块、inline、table、OOF fragmentation | `css2/Overview.bs §#page-breaks`；`css-tables-3/Overview.bs §#fragmentation`；`css-position-3/Overview.bs §#abspos-breaking` | **缺失通用模型**：Measure 返回 Size，Layout 只写一个 Rect，没有 continuation/break token 或多 fragment 输出。`layout.go:3`、`:16`；`widget_container.go:483` | `L/block_node.cc:407`；`L/physical_fragment.h:644`；`L/layout_result.h:49`（BSD） | 中；打印/分栏为高 | L |

## 3. 结构性问题

### 3.1 尺寸值、可用空间、百分比基准混在浮点数里

规范同时需要区分：

- `auto`、`none`、显式零、长度/百分比表达式；
- definite 0、indefinite、min-content/max-content constraint；
- available size 与 percentage resolution size；
- preferred size、intrinsic size 和 intrinsic contribution。

当前 `Size`、Style 数值字段、`Has*`、epsilon、`HeightDefinite` 和动态 `pctIndefinite` 分散承担这些职责。已有 presence 和缓存补救，但没有统一语义。证据：`style.go:67`、`layout.go:203`、`htmlcss/compute.go:1722`、`:2896`。

Blink 的 `ConstraintSpace` 分开保存 available size、percentage size、writing direction、replaced percentage base；长度解析按 main/min/max 的角色处理 indefinite。证据：`L/constraint_space.h:181`、`:195`、`:210`；`L/length_utils.cc:201`（BSD）。对应规范：`css-sizing-3/Overview.bs §#terms`、`§#intrinsic-contribution`、`§#percentage-sizing`。

**应建立独立 CSS 布局值类型。** 在转换到 widget Style 之前保留语义，避免继续增加特殊浮点哨兵。

### 3.2 Measure 不返回布局副产品，缓存只能缓存一部分事实

当前 measurement cache 返回 Size；float escaped geometry 却保存在可变 `FloatState` 中。源码已经专门说明：intrinsic margin probe 可能替换 float geometry，而尺寸缓存仍保留另一次测量结果，因此需要 bypass cache 重建状态。证据：`layout_measure_cache.go:58`、`layout_float.go:184`、`:234`。

Blink 的 `LayoutResult` 同时保留 fragment、margin/BFC 等布局信息，并以 constraint space、fragmentation input 查询缓存。证据：`L/layout_result.h:41`、`:81`；`L/block_node.cc:407`、`:435`（BSD）。对应规范概念：`css2/Overview.bs §#block-formatting`、`§#collapsing-margins`；`css-sizing-3/Overview.bs §#intrinsic-sizes`。

**应缓存完整 LayoutResult。** Size、exclusions、end margin strut、baselines、overflow 与 break state 必须属于同一次布局结果。

### 3.3 margin run 只有数值，没有“允许相邻”的布局状态

qui 已实现正确的正负 margin 累积公式，但折叠资格靠递归检查和 `h==0` 推断，缺少 self-collapsing、clearance barrier、BFC offset 和跨父边界传播状态。证据：`layout_flow.go:201`、`:249`、`:438`、`:498`。

Blink 的 margin strut 除正负值，还可表达 quirky、discard、trim；block algorithm 明确分离 clearance，并将后续 inflow position 从 child result 计算。证据：`L/geometry/margin_strut.h:15`、`:25`、`:32`；`L/block_layout_algorithm.cc:143`、`:2047`（BSD）。对应规范：`css2/Overview.bs §#collapsing-margins`、`§#flow-control`；`css-box-4/Overview.bs §#margin-trim`。

**重做重点是状态传播，不是换一个 max/min 公式。**

### 3.4 单 widget Rect 不能承担 CSS box/fragment 的全部语义

inline 可能产生多个行片段；block-in-inline 有 continuation；一个盒需要 first/last baseline；fragmentation 又让一个布局盒产生多个物理 fragment。

qui 已有文本 fragments 和 span rects，但 DOM inline、widget bounds、table row geometry 与 baseline 仍通过不同补丁连接。证据：`htmlcss/el.go:3825`、`:6600`；`htmlcss/table.go:294`；`widgets/inlineflow_spans.go:134`。现有 golden 也公开允许部分 inline 高度差异，见 `htmlcss/dom_layout_test.go:60`。

Blink 保存 fragment items、可选 first/last baseline、break token，fragment 主体按不可变结果使用，另有生命周期与 post-layout 维护接口。证据：`L/physical_box_fragment.h:148`、`:152`；`L/physical_fragment.h:499`、`:644`（BSD）。对应规范：`css-inline-3/Overview.bs §#model`、`§#baseline-source`；`css-align-3/Overview.bs §#baseline-export`。

**需要独立布局盒树及 fragment tree；widget 可以继续作为绘制/交互适配层。**

### 3.5 absolute、fixed、sticky 共用锚点和通用 CB 标记，丢失各自模型

anchor bitmask 能表达“指定了哪一侧”，不能表达 static-position rectangle、auto margin 方程、absolute/fixed 不同 CB、逐轴 sticky scrollport 等。证据：`layout_absolute.go:13`、`:179`；`htmlcss/apply.go:327`；`layout_viewport.go:58`、`:120`。

Blink 分别处理 OOF candidate、inline containing-block fragments、逻辑 inset/自对齐、fixed containment 和 sticky per-axis constraints。证据：`L/out_of_flow_layout_part.cc:1093`（BSD）、`L/absolute_utils.cc:258`（BSD）、`L/layout_object.cc:2063`（LGPL）、`L/layout_box_model_object.cc:644`（LGPL）。对应规范：`css-position-3/Overview.bs §#def-cb`、`§#staticpos-rect`、`§#abspos-margins`、`§#stickypos-insets`。

### 3.6 clipping、scrolling、stacking 和 hit testing 的边界没有独立建模

`OverflowClip`、`ClipChildren` 同时参与 BFC、绘制裁剪、overflow 遍历终止和堆叠收集终止。一个标志承载多个不同规范概念，使修复某一行为容易改变其他行为。证据：`htmlcss/compute.go:2601`；`htmlcss/apply.go:293`；`htmlcss/el.go:5184`；`widgets/stacking.go:44`。

Blink 有独立 scrollable overflow calculator、fragment overflow、stacking-node 收集和 sticky scroll constraints。证据：`L/scrollable_overflow_calculator.cc:72`（BSD）；`P/paint_layer_stacking_node.cc:329`（LGPL）；`L/layout_box_model_object.cc:644`（LGPL）。对应规范：`css-overflow-3/Overview.bs §#overflow-properties`、`§#scrollable-overflow-calculation`；`css2/Overview.bs §#painting-order`。

### 3.7 表格提升成 Grid，抹掉了算法所需的结构

row、section、column、caption 各有不同尺寸、baseline、边框竞争和 fragmentation 规则。当前提升为 cells 后，再通过特殊查询补 row bounds，已经出现补回结构信息的需求。证据：`htmlcss/table.go:10`、`:294`。

Blink 保留 grouped children、列约束、row baseline tabulator、section 高度分配和独立 border edge grid。证据：`L/table/table_layout_algorithm.cc:38`；`L/table/table_layout_utils.cc:199`、`:1547`；`L/table/table_borders.cc:115`（BSD）。对应规范：`css-tables-3/Overview.bs §#table-structure`、`§#height-distribution`、`§#border-collapsing`。

**建议替换 table layout 内核，保留现有 occupancy 与资源加载中可独立验证的部分。**

### 许可证处理

表中各 Blink 文件的 BSD/LGPL 标注来自实际打开的文件头。qui 的 MIT 声明见 `CLAUDE.md:218`。建议只采用规范模型、数据流和算法设计；LGPL 文件不应逐行翻译进 qui。BSD 文件若实际复用，也应保留其要求的版权与许可声明。

## 4. WPT

### 4.1 统计口径

以下为实际递归读取统计：

- “全部文件”包括 support、reference、图片、元数据等。
- “测试文档候选”包括 HTML/XHTML/XHT/SVG，以及 `.any.js/.window.js/.worker.js`。
- H：引用 `testharness.js` 或上述 harness JS 文件。
- R：包含 `rel=match/mismatch`。
- “其他”包括 reference、manual、crash、support 文档等，**不是失败数**。
- 本次所列集合 H/R 交集均为 0。
- 这是内容分类，不是 WPT manifest 展开后的 runnable test/subtest 数；后者未核实。

| `W/` 下目录 | 全部文件 | 文档候选 | H | R | 其他 |
|---|---:|---:|---:|---:|---:|
| `CSS2/normal-flow` | 1124 | 1076 | 31 | 793 | 252 |
| `CSS2/floats` | 231 | 230 | 20 | 125 | 85 |
| `CSS2/floats-clear` | 411 | 365 | 2 | 214 | 149 |
| `CSS2/abspos` | 41 | 41 | 4 | 29 | 8 |
| `CSS2/positioning` | 763 | 722 | 9 | 520 | 193 |
| `CSS2/linebox` | 327 | 312 | 7 | 190 | 115 |
| `CSS2/tables` | 1283 | 1240 | 2 | 373 | 865 |
| `CSS2/stacking-context` | 14 | 14 | 0 | 7 | 7 |
| `css-display` | 198 | 182 | 41 | 90 | 51 |
| `css-box` | 108 | 102 | 53 | 42 | 7 |
| `css-sizing` | 997 | 939 | 214 | 569 | 156 |
| `css-position` | 511 | 499 | 116 | 253 | 130 |
| `css-overflow` | 1519 | 1496 | 249 | 721 | 526 |
| `css-inline` | 479 | 441 | 60 | 204 | 177 |
| `css-text` | 3180 | 3056 | 379 | 1555 | 1122 |
| `css-tables` | 462 | 441 | 142 | 173 | 126 |
| `css-lists` | 427 | 416 | 38 | 198 | 180 |
| `css-logical` | 105 | 98 | 86 | 6 | 6 |
| `css-writing-modes` | 2037 | 1899 | 87 | 1144 | 668 |
| `css-align` | 401 | 354 | 242 | 64 | 48 |
| `css-images` | 925 | 826 | 45 | 495 | 286 |

关键子集如下，**已包含于父目录，不能再次相加**：

| 子集 | 全部文件 | 文档候选 | H | R | 其他 |
|---|---:|---:|---:|---:|---:|
| `css-position/sticky` | 168 | 166 | 33 | 76 | 57 |
| `css-sizing/aspect-ratio` | 317 | 310 | 24 | 269 | 17 |
| `css-text/white-space` | 644 | 636 | 33 | 443 | 160 |
| `css-text/overflow-wrap` | 78 | 76 | 9 | 49 | 18 |
| `css-text/word-break` | 181 | 179 | 1 | 104 | 74 |
| `css-text/line-break` | 138 | 136 | 1 | 89 | 46 |
| `css-text/hyphens` | 122 | 120 | 1 | 58 | 61 |

所查 WPT 根许可为 3-Clause BSD，见 Chromium `third_party/blink/web_tests/external/wpt/LICENSE.md:1`；字体等 support 资源仍需分别检查许可。

### 4.2 现有 golden harness 能做什么

实际库存：`htmlcss/testdata/layout` 有 **131 个 HTML、131 个配对 golden、其中 116 个 web-* 页面，共 1,023 个记录元素框**。

其能力和限制：

- Chrome 记录有 id 元素的单个 `getBoundingClientRect()`，Go 比较 x/y/w/h；统一 GoRegular 字体，默认容差 1px。证据：`htmlcss/dom_layout_test.go:20`、`:44`、`:48`；`widgets/scripts/web/dom-layout.mjs:35`。
- allowlist 有“已不再出现差异则失败”的机制，值得保留。证据：`htmlcss/dom_layout_test.go:117`、`:125`。
- 不记录 `getClientRects()`、baseline、scrollWidth/Height、滚动后的几何或 hit-test。单框比较不能证明 IFC、overflow、stacking 完整。
- `web-hyphens-auto` 在非 Darwin 跳过。证据：`htmlcss/dom_layout_test.go:134`。
- golden 保存浏览器版本，但未保存 Chromium commit；已打开样例记录 `Chrome/157.0.8103.79`，不能直接断言它由指定 `24c111ff` 生成。证据：`htmlcss/testdata/layout/web-scrollbar-gutter.golden.json:3`；记录代码见 `widgets/scripts/web/dom-layout.mjs:80`。

### 4.3 可低成本接入的实际用例

以下文件已打开，不是按名称推测：

| 用例 | 类型、源码证据 | 接入方式 |
|---|---|---|
| `W/CSS2/floats/float-avoids-float-with-margin-001.html` | R；`:8` 断言 margin-box 避让，`:16`、`:23` 给出静态盒 | 增加元素 id、加载 Ahem，转换为几何 golden |
| `W/css-inline/inline-block-baseline-with-block-in-inline.html` | R；`:7` 描述 baseline synthesis，`:14` 为静态结构 | 几何迁移加 baseline probe；保留 upstream 像素比较 |
| `W/css-text/overflow-wrap/overflow-wrap-min-content-size-001.html` | R；`:7` 检查 anywhere 的 min-content，`:10` 为 table 约束 | 静态几何 golden，检查 table/cell 宽高 |
| `W/css-tables/zero-rowspan-002.html` | R；`:7`、`:8` 使用 rowspan=0 | 记录所有 cell rects |
| `W/css-tables/visibility-collapse-border-spacing-001.html` | R；`:5`、`:7` 为 collapsed row 与 spacing | 几何可检查 track 删除；背景/outline 仍需像素比较 |
| `W/css-tables/fixed-layout-excess-width-distribution-001.html` | H；`:35`—`:37` 声明预期宽度，`:42` 调 checkLayout | 最便宜：导入 data-expected-* 检查器 |
| `W/css-overflow/overflow-clip-margin-005.html` | R；`:15`—`:26` 检查 paint containment、clip margin 与 overflow | 扩展 scroll extent oracle 后接入；单框 golden 不足 |
| `W/css-position/position-absolute-fit-content-auto-margin.html` | H；`:43`—`:75` 为模板数据，`:82` 后生成组合 | 静态展开 horizontal 子集可作迁移测试；原始 WPT 需 DOM/template/JS |
| `W/css-position/sticky/position-sticky-horizontal-rtl-overconstrained.html` | H；`:49`—`:76` 有四个滚动状态断言 | 通过 q-browser 跑原始 harness，或 Go 驱动四个状态 |
| `W/css-logical/logical-values-float-clear-4.html` | R；`:6` 为 vertical-rl，`:9`—`:14` 是逻辑 float/clear 与方向 | 静态可接入，属于 writing-mode 后期验收 |
| `W/css-tables/fixed-layout-2.html` | H；`:56`—`:74` 枚举 sizing 值，`:90` 开始 computed-style 检查 | 需要 CSSOM/模板支持；不宜算作纯静态低成本集合 |

**迁移成 Go/golden 的用例必须标为“WPT 派生回归测试”，不能计作原始 WPT 通过。** 原始 H/R 通过数，本次均为 **未核实**。

## 5. 建议的重做顺序

### 第一步：固定观测面，先补能发现整类错误的 oracle

保留现有 golden，增加 per-element fragments、scroll extents、可选 baseline probe、指定点 hit-test 和多个滚动状态。记录 Chromium commit、字体及 scrollbar 模式。依据：`htmlcss/dom_layout_test.go:20`、`widgets/scripts/web/dom-layout.mjs:35`；Blink `L/layout_result.h:41`（BSD）。

**验收：**

- 重放全部 131 个 fixture，记录实际结果及现存 allowlist；本次通过数未核实。
- 新字段有稳定 Chrome 对照；不放大现有默认容差。
- 建立上述 11 个 upstream 用例的明确清单；分别记录原始 WPT、派生几何测试的结果。

### 第二步：先修接线和确定的局部错误

优先处理 InlineBox 的 Direction/FirstIndent、raster object-position、object-fit none/scale-down、border-spacing 双值，以及 display tuple 的解析与规范化。依据见差距表对应行。

**验收：**

- `css-text-3 §#text-indent-property`、`css-writing-modes-4 §#direction`、`css-images-3 §#the-object-fit/#the-object-position`、`css-tables-3 §#border-spacing-property` 各有确定性断言。
- 现有 golden 无新增未解释差异、无新增 blanket allowlist。
- baseline、RTL 显式方向与混合 inline 的测试同时覆盖 Label 和 InlineBox 路径。

### 第三步：引入 CSS 专用 Length/SizeKind 与 ConstraintSpace

先在 htmlcss 内引入，不要求立即替换原生 qui 布局 API。区分 auto/none/zero、表达式和 intrinsic keyword；分开 available size、逐轴 percentage bases、writing direction、intrinsic constraint。

**验收：**

- 覆盖 `css-sizing-3 §#terms/#sizing-values/#percentage-sizing/#cyclic-percentage-contribution`。
- definite 0 与 indefinite 的全部尺寸分支结果不同且正确；删除 `zeroMax` 的 epsilon 语义。
- 普通流、absolute、replaced 共用百分比与 box-sizing 求值入口。
- `overflow-wrap-min-content-size-001.html` 原始用例达到 **1/1**；派生测试另计。

### 第四步：让测量返回完整 LayoutResult，再替换块流核心

结果至少含 fragment、intrinsic contributions、first/last baseline、end margin strut、self-collapsing/clearance 状态、float exclusions、overflow。缓存完整结果；Apply 消费结果，避免再次求解。

**验收：**

- 覆盖 `css2 §#blockwidth/#collapsing-margins/#floats/#flow-control`。
- 空 flow-root 不发生自身 margin 穿透；clearance 阻断应阻断的父底边折叠。
- float probe 与正式布局交错后，geometry 和缓存结果一致。
- `float-avoids-float-with-margin-001.html` 原始用例达到 **1/1**。
- 全部既有 golden 重放，无新增未解释差异。

### 第五步：重做 OOF 方程与包含块，再做 sticky

先实现八种轴组合、auto margins、零尺寸、min/max 后重解；随后 static-position rectangle、inline CB、独立 absolute/fixed CB；最后逐轴 sticky constraints。

**验收：**

- 覆盖 `css-position-3 §#def-cb/#staticpos-rect/#abspos-layout/#abspos-margins/#stickypos-insets`。
- 八种轴组合 × 两轴 × LTR/RTL，均有数值验收；百分比和 definite-zero 单独覆盖。
- 两个已打开 positioning H 文件达到 **2/2**，其所有原始 subtests 全通过；具体 subtest 总数接入时记录。
- fixed 在 transform/filter/contain/will-change 祖先内的 CB 与 viewport 情况分别验证。
- 滚动前后 painting、geometry、hit-test 使用同一结果。

### 第六步：独立 overflow、clip、scroll 与 stacking 模型

逐轴保存枚举、scrollport/scroll origin、overflow clip edge 与 scrollable overflow；再将 stacking 收集与 clipping 解耦。

**验收：**

- 覆盖 `css-overflow-3 §#overflow-properties/#overflow-propagation/#scrollable-overflow-calculation/#scrollbar-gutter-property`。
- hidden 可程序滚动、clip 不可滚动；clip 不自动建立 BFC。
- `overflow-clip-margin-005.html` 达到 **1/1** 原始 reftest 通过。
- 同一个场景同时检查 scrollWidth/Height、像素和 hit-test；只比较元素框不算完成。

### 第七步：完整 IFC、段落 bidi 与 baseline 输出

保留可用 shaping 底层，但将 CSS whitespace、word-break、overflow-wrap、line-break、hyphens 各自保存；段落先解析 bidi levels，换行后再进行行级重排；保存真正的 inline fragments 和 baselines。

**验收：**

- 覆盖差距表所列 CSS Inline 3、Text 3、Writing Modes 4 bidi 小节。
- `inline-block-baseline-with-block-in-inline.html` 达到 **1/1** 原始 reftest 通过。
- `break-word` 与 `anywhere` 在 min-content 下可区分；normal 与显式 ltr/rtl 可区分。
- 每次修复同时检查 fragments、selection/hit geometry 和绘制，不能仅让总高度一致。
- 平台无 dictionary 的 hyphens 行为明确登记，不伪报 auto 通过。

### 第八步：专用 table layout，随后补 lists 和 writing modes

table 保留 wrapper/caption/section/row/column/cell 结构，依次实现列约束、宽度分配、行高/baseline 两遍布局、边框 edge grid、visibility collapse。lists 使用真正 inside/outside marker；所有算法最后接入 logical axes 和 orthogonal flows。

**验收：**

- 覆盖 `css-tables-3 §#fixup-algorithm/#width-distribution/#height-distribution/#border-collapsing`。
- 本报告四个表格用例：fixed excess、fixed-layout-2、zero-rowspan、visibility-collapse，达到 **4/4** 原始文件通过，所有 subtests 通过。
- `logical-values-float-clear-4.html` 达到 **1/1**。
- 至此上述试点集合达到 **11/11** 原始文件通过；这仅是起点，不能宣称整个模块完成。
- 后续按统计目录建立范围 manifest，公开 runnable 文件数、subtest 数、通过/失败/skip 数；模块完成要求范围内未解释失败为 0。
- fragmentation 使用同一结果/continuation 模型实施，另建分页、分栏、table repeated headers 与 OOF fragmentation 验收集合。

## 6. 未核实清单

1. **所有实际通过率和运行时反例。** 本次只读，没有执行 Go tests、刷新 goldens 或运行 WPT；表中偏差来自源码推导。
2. **工作树是否存在未提交修改。** 已核对 HEAD，未完成全仓 diff 审核；引用针对实际打开内容。
3. **WPT manifest 生成后的精确 runnable/subtest 数。** 已给出文件内容分类统计，未将其冒充 manifest 结果。
4. **全部 131 组 golden 与指定 Chromium revision 的一致性。** 样例只记录 Chrome 版本，生成器没有记录 commit。
5. **Blink 的完整 display adjustment、匿名 table 建盒、特殊 `display:contents` 元素处理链。** 已打开 parser 和下游布局证据，未验证全部中间步骤。
6. **Blink overflow computed-value 调整、auto/scroll scrollbar 显示及 hidden 程序滚动的全部调用链。** 相关布局结构已核实；具体未打开分支不作确定结论。
7. **Sizing 4 新值及实验特性的 Blink 启用范围。** `calc-size()`、contain-intrinsic、min-intrinsic-sizing 等未逐项核查 runtime flags 与完整算法。
8. **CSS Align 所有新增 block alignment 与浏览器互操作状态。** 已核实所引规范和 Blink 入口，未执行行为比较。
9. **字体 fallback 对 normal line-height、跨 inline 边界 shaping、所有文字系统 justification 的完整符合性。**
10. **完整 Unicode bidi、软连字符、断字字典的符合性及平台差异。** 已确认 IFC Direction 漏传和非 Darwin dictionary 空实现。
11. **计数器全部作用域、reversed counters、display:none/contents、generated content 组合。** 已核实入口与基本结构，没有逐例证明 CSS Lists 3 完整性。
12. **表格全部 background layers、empty-cells、复杂匿名修复、baseline、rowspan/colspan 交叉组合的运行结果。**
13. **高数量 floats、深层 contents、极端跨度输入的性能与稳定性上界。** 已发现固定迭代/深度限制，但未压测。
14. **完整 pagination/multicol fragmentation。** 已确认当前公开布局输入/输出缺少通用 continuation 模型，未审计所有分栏或打印实现。
15. **q-browser JS 几何/滚动 API 与 WPT testharness 的完整兼容性。** 仅核实 WebCompat、DocumentRoot、FixedViewport 宿主接线。
16. **第三方测试字体及 support 资源逐文件许可。** 已核实 WPT 根 BSD 许可和所有本报告引用的 Blink 实现文件头；字体资源需另查。