# 模块 4 审计：Flexbox、Grid 与 Box Alignment（Claude 独立审计）

审计对象：qui 当前工作区代码（/opt/go_work/src/github.com/qizhanchan/qui），规范 csswg-drafts@804b7b0，Blink@24c111ff。
本报告引用的 Blink 文件全部带 "Copyright 20xx The Chromium Authors / BSD-style" 头（已逐个检查 `core/layout/flex/*`、`core/layout/grid/*`、`core/layout/block_layout_algorithm_utils.cc`、`core/style/style_self_alignment_data.h`），即 **全部 BSD**；本模块没有引用任何 LGPL 文件。

运行验证：`go test -count=1 -run TestDOMLayout ./htmlcss/` 通过（Chrome 录制的 golden 全部吻合）。下文的偏差都落在现有 fixture 没覆盖到的路径上；凡只靠读代码推断、没有用 golden 或测试复现的条目，都标了「代码推断」。

---

## 1. 现状概述

### 1.1 数据流
CSS → `interpret()`（htmlcss/compute.go:1648-1708）把 flex/grid/alignment 属性压成 `ComputedStyle` 的扁平字段：`FlexDirection qui.Direction`（只有 Horizontal/Vertical 两种）、`Justify qui.Justify`、`AlignItems/AlignSelf/JustifyItems/JustifySelf qui.AlignCross`、`AlignContent`、`Wrap bool`、`FlexGrow/FlexShrink/HasFlexShrink/FlexBasis/HasFlexBasis/FlexBasisAuto/FlexBasisPct`、`Order`（compute.go:195-216、255）。关键字由 `parseJustify` / `parseAlignContent` / `parseAlign`（compute.go:2701-2749）映射，**无法识别的值一律回落成 start 或 stretch**。

然后：
- 容器：`chooseLayout`（htmlcss/apply.go:182-218）为 flex 生成 `qui.FlexLayout{CSSSizing, Direction, Justify, AlignItems, Gap, CrossGap, Wrap, AlignContent}`；`gridLayout`（htmlcss/grid.go:15-50）生成 `qui.GridLayout`。
- 条目：`applyCommon` 的 flex 部分（apply.go:591-644）写 `qui.Style.Grow/Basis/BasisPct/BasisAuto/AlignSelf/JustifySelf/FlexAutoMinWidth/FlexAutoMinHeight`；`applyFlexItem`（apply.go:654-665）经 `qui.UpdateFlexItem` 写 `Order/NoShrink/Shrink`；el.go:3605-3630 另有一份几乎相同的设置（备份控件路径），**同一映射有两份实现**。grid 条目放置在 `El.applyGridItem`（grid.go:71-137）里算成 `qui.GridItem{Col,Row,ColSpan,RowSpan,Explicit,ColOnly}`。

### 1.2 FlexLayout（qui 根目录 layout_flex.go，1164 行）
- `measureFlexItems`（layout_flex.go:213-411）：逐个调用 `measureWithConstraints(ch, 容器尺寸)`，得到 `nat`，再根据零值约定推出 basis（layout_flex.go:328-336：`basis<=0` 时，Grow>0 且非 BasisAuto 就是 0，否则取 `nat`）。百分比 basis 和宽度单独处理（229-273）。auto 最小尺寸在 310-327。用 `sort.SliceStable` 按 `Order` 排序（407-409）。
- `resolveMainSizes`（553-716）：伸长和收缩是两段各自手写的循环；只有存在 `maxClamped` 条目时才改走 `resolveClampedBases`（layout_flex_constraints.go:8-83），那里才是比较接近规范的「总违约量」冻结实现。
- 单行 `Apply`（423-519）：主轴 auto margin、`distributeJustify`（930-956）、`resolveCross`（970-1013）、交叉轴 auto margin `autoCrossPlace`（526-551）。
- 换行 `applyWrap`（805-925）：`packLines`（768-793）→ 每行 `resolveMainSizes` + `remeasureCross` → align-content（838-871）→ 摆放。
- `Measure`（1017-1148）：单行和换行各一套「内在尺寸」近似。`MinContentWidth/MaxContentWidth` 另在 layout_mincontent.go:123-136 和 layout_maxcontent.go:130-145。
- 基线：只有 htmlcss 的 `flexRowBaseline`（htmlcss/el.go:6645-6697）用于 inline-flex 和周围文本对齐。它重新测量来推测位置，不读取布局结果。

### 1.3 GridLayout（layout_grid.go，850 行）
- 轨道只有三种：`GridFixed/GridFraction/GridAuto` 加上 `Min/Max/AutoMin/Pct/MinMax` 修饰（layout_grid.go:3-33）。CSS 的 `min-content`/`max-content` 都被并成 Auto（htmlcss/grid.go:356-357）。
- 放置：`withImplicit` + `autoPlace`（layout_grid.go:199-241、505-576），只有 row 方向的 sparse；htmlcss 端（grid.go:71-137）只能表示「两轴都确定」或「只有列确定」。
- 轨道尺寸 `resolveTracks`（587-731）：Fixed 取字面值；Auto 取单跨条目的 max-content（列）或测得的高度（行）；溢出时按「尺寸−最小内容」比例收缩 auto 列（757-782）；最后由 fr 平分剩余空间并冻结下限（693-722）。跨多行的条目由 `growAutoRowsForRowSpans` 平分到 auto 行（791-823）；**跨多列的条目不参与列宽**。
- 对齐：行轴有 `AlignContent`（277-309）；条目对齐由 `gridItemRect`（337-427）处理 start/center/end/stretch 和 auto margin。**没有 justify-content。**

---

## 2. 差距表

列说明：现状 = 完整/部分/缺失/有偏差。影响 = 对真实网站的影响（高/中/低）。改动量 = S/M/L。

### 2.1 Flexbox（css-flexbox-1/Overview.bs）

| 特性 | 规范出处 | 现状 + qui 位置 | Blink 实现 (BSD) | 影响 | 改动量 |
|---|---|---|---|---|---|
| `flex-direction: row/column` | §flex-direction-property (L1564) | 完整：compute.go:1652-1654 | flex_layout_algorithm.cc（is_column_/is_horizontal_flow_ 贯穿全文件） | — | — |
| `row-reverse` / `column-reverse` | §flex-direction-property | **缺失**：compute.go:1652 只判断 `strings.Contains(v,"column")`，reverse 被丢弃；`qui.Direction` 只有两个值（layout.go:21-26） | ApplyReversals / is_reverse 偏移 flex_layout_algorithm.cc:1660-1664、1668-1720 | 中 | M |
| `flex-wrap: wrap` | §flex-wrap-property (L1719) | 部分：compute.go:1665；applyWrap layout_flex.go:805；auto 高度的 column 不换行 apply.go:194-198（与 Chrome 一致） | flex_line_breaker.cc:264-297 | — | — |
| `flex-wrap: wrap-reverse` | §flex-wrap-property | **缺失**：compute.go:1665 当成 `wrap` | ApplyReversals flex_layout_algorithm.cc:1660-1663；CrossAxisStaticPositionEdge 496-514 | 低 | S（建立在 reverse 支持之上） |
| `flex-flow` 简写 | §flex-flow-property | 完整：shorthand.go:20-38（但 reverse 值在 compute 里丢失） | — | — | — |
| `order` | §order-property (L1957) | 部分：只影响 FlexLayout 的摆放（layout_flex.go:407-409）；**不影响**绘制顺序（未核实）、`flexRowBaseline` 的「第一个条目」（el.go:6653 走 DOM 顺序 `ChildList`），grid 完全忽略（layout_grid.go 无 Order） | flex_item_iterator.cc；GridItems::SortByOrderProperty grid_item.cc:505 | 中 | S |
| `flex` 简写 | §flex-property (L2188)、§flex-common (L2470) | **有偏差**：shorthand.go:238-279 把 `flex:0`、`flex:0 0 0` 展成 basis `"0"`；之后 compute.go:1700-1701 记成 `HasFlexBasis, FlexBasis=0`，而 FlexLayout 把 `basis<=0 && Grow==0` 当作 auto（layout_flex.go:328-335），**定值 0 basis 变成了内容尺寸**（代码推断） | flex_layout_algorithm.cc:972-1050（basis 是 Length，没有零值歧义） | 中 | S（修复依赖「显式 0」标志，见 §3.1） |
| `flex-basis: <length>/<percentage>/auto/content` | §flex-basis-property (L2627) | 部分：`content` 当作 `auto`（compute.go:1694）；百分比走 BasisPct + `0.001` 哨兵（layout_flex.go:229-241）；`0%` 解析为 px 0，与上一行是同一个问题 | 同上；content 在 1018-1036 | 低-中 | S |
| §9.2 step 3 flex base size（auto → max-content） | §layout-algorithm `#algo-main-item`（L3696，E 条） | **有偏差**：内容型 basis 用 `measureWithConstraints(ch, 容器尺寸)` 测量（layout_flex.go:217-227），结果是 min(max-content, 容器宽)。只有带 max-width 的条目才在 layout_flex.go:340-345 改用 `contentMaxWidth`。两个都超长的文本条目在窄行里会按「容器宽」而不是各自的 max-content 计算收缩权重，最终宽度比例与 Chrome 不同（代码推断，fixture flex.html `#tight` 两项都未超宽，没有覆盖到） | auto basis 解析成 `Length::MaxContent()`：flex_layout_algorithm.cc:1018-1036 | 高 | M |
| hypothetical main size（basis 被 min/max 夹取） | `#algo-main-item` | 完整：layout_flex.go:346-353 | flex_item.h:66-90 | — | — |
| §9.3 收集行 | `#algo-line-break`（L3825） | 基本完整：packLines layout_flex.go:768-793 按外边距盒 hypothetical 尺寸断行 | flex_line_breaker.cc:264-297 | — | — |
| §9.7 解析弹性长度 | §resolve-flexible-lengths（L4073） | **有偏差**：两套实现。默认路径（layout_flex.go:578-707）：①收缩分支没有「flex 因子和 <1 时只分配一部分」的规则（只有伸长分支在 611 处有）；②伸长时先冻结 min 违约再冻结 max，而规范按总违约量的符号整体冻结；③缩放收缩因子用的是夹取后的 basis 减去 insets（359-367），规范用的是 inner flex base size。只有存在 maxClamped 条目时才走较规范的 resolveClampedBases（layout_flex_constraints.go:8-83） | LineFlexer：line_flexer.cc:11-19（模式）、90-104（<1 因子）、140-175（总违约冻结） | 中（`flex-shrink:.5` 等小数因子、min/max 混合场景） | M |
| §9.4 交叉尺寸：按最终主尺寸重新测量 | `#algo-cross-item`（L3896） | 完整（近似）：remeasureCross layout_flex.go:724-760 | BuildSpaceForLayout flex_layout_algorithm.cc:720 起 | — | — |
| 单行容器的行交叉尺寸 = 容器交叉尺寸 | `#algo-cross-line`（L3907） | 完整：Apply 直接用 crossAvail（layout_flex.go:494） | flex_layout_algorithm.cc:1802-1805 | — | — |
| §9.4 step 11 `stretch` | `#algo-stretch`（L3989） | **有偏差**：`explicitCross` 只认 `PreferredSize` 或百分比（layout_flex.go:279-293），没有检查 `HeightSet/WidthSet`。所以 **`height:0` 的行条目会被 stretch 拉满整行**（列容器里 `width:0` 同理）。`explicitZeroHeight` 在 layout.go:168 已经存在，这里没用上（代码推断）；`max-height:0` 也被零值当成无上限（已知问题类） | DoesItemStretch / DoesItemComputedCrossSizeHaveAuto flex_layout_algorithm.cc:669-691 | 中 | S |
| `align-items/align-self: baseline / first baseline / last baseline` | §align-items-property（L3053）；css-align-3 §baseline-values（L594）、§align-by-baseline（L2340） | **缺失**：`parseAlign` 把 baseline 当成 stretch（compute.go:2737-2749 default 分支）；`qui.AlignCross` 没有 baseline 值（layout.go:61-69） | max_major_ascent 计算 flex_layout_algorithm.cc:1530-1615；BaselineAscent 384-430 | **高**（导航栏、表单行大量使用 `align-items: baseline`） | M |
| `self-start/self-end/left/right`、`safe`/`unsafe` | css-align-3 §positional-values（L270）、§overflow-values（L787） | **有偏差**：`parseAlign`/`parseJustify` 不认识这些值。`align-items: safe center` 变成 stretch，`justify-content: safe center` 变成 start（compute.go:2701-2749） | OverflowAlignment::kSafe flex_layout_algorithm.cc:1698-1701；enum computed_style_constants.h:436-457 | 中 | S |
| justify-content（含负自由空间） | §justify-content-property（L2860）；css-align-3 §distribution-values（L695） | **有偏差**：`distributeJustify` 在 free<=0 时一律返回 0（layout_flex.go:931-933）。center/end 本应向两侧/起点溢出（unsafe）；space-around/evenly 本应回退到 safe center；space-between 只有一个条目时回退到 start（这一点 qui 正确，941） | InitialContentPositionOffset flex_layout_algorithm.cc:1668-1720 | 中（溢出的居中工具栏、模态） | S |
| align-content（多行） | §align-content-property（L3300） | 部分：layout_flex.go:846-871；负自由空间一律按 start；`normal` 按 stretch（compute.go:1668，正确）；不支持 baseline/safe | flex_layout_algorithm.cc:1790-1830 | 低 | S |
| 主轴 auto margin | §auto-margins（L2748） | 单行完整（layout_flex.go:472-515）；**换行路径缺失**（applyWrap 805-925 完全不读 autoMain*） | flex_layout_algorithm.cc:1875-1890（每行单独） | 中（wrap 卡片中的 `margin-left:auto`） | S |
| 交叉轴 auto margin | §auto-margins；`#algo-cross-margins`（L4039） | 单行完整（526-551）；**换行路径缺失** | flex_layout_algorithm.cc:1747 起 GiveItemsFinalPositionAndSize | 低 | S |
| 换行时单个超宽条目 | `#algo-line-break` | **有偏差**：applyWrap 把 `size` 截到 mainAvail（layout_flex.go:883-886），规范允许溢出（例如 min-width 大于容器的条目） | — | 低 | S |
| §4.5 自动最小尺寸 | §min-size-auto（L1288） | 部分：layout_flex.go:310-327 + apply.go:591-597。偏差：① `overflow: clip` 也被当作滚动容器而关掉 auto 最小值（apply.go:595 判断 `!cs.OverflowClip`，compute.go:264 的 OverflowClip 同时包含 hidden 和 clip），规范只排除滚动容器；② 只在交叉轴可滚动时（例如 row 条目带 `overflow-y:auto`）也被关掉，Blink 只看主轴；③ 没有 transferred size suggestion（aspect-ratio）；④ column 用 `nat.H`（按容器宽度测得）作为 content size suggestion，近似可接受 | ShouldApplyAutoMinSize flex_layout_algorithm.cc:431-461；specified/content suggestion 1066-1166 | 中（column 场景已被 dom_layout_test.go 的 allowlist 记录：pre-wrap / flex-short / h） | M |
| §9.9 内在主尺寸 | §intrinsic-main-sizes（L4381） | **有偏差**：`FlexLayout.MinContentWidth/MaxContentWidth`（layout_mincontent.go:123-136，layout_maxcontent.go:130-145）只累加条目的 min/max-content，忽略 flex-basis、flex-grow/shrink 为 0 时「不能移动」的条目、min/max 夹取；`Measure` 单行路径在 avail 有限时会把伸长量算进去（layout_flex.go:1121-1124 只在百分比不可解析时退回 basisSum） | ComputeMinMaxSizeOfRowContainer flex_layout_algorithm.cc:2918-3036（cant_move 规则 2990-3022） | 中（inline-flex、浮动/绝对定位里的 flex 行） | M |
| §9.9 内在交叉尺寸 | §intrinsic-cross-sizes（L4578） | 基本完整：Measure 取行交叉尺寸的最大值或总和（layout_flex.go:1040-1069、1127-1147） | — | — | — |
| flex 条目中的百分比 | §definite-sizes（L4225）；css-sizing-3 §cyclic-percentage-contribution（L1553） | 部分：容器尺寸确定时解析（layout_flex.go:257-273），内容型条目测量期间按循环百分比处理（measureIntrinsic layout.go:242）；stretch 后条目的高度视为确定（compute.go:1729-1747）。缺：column 中百分比 basis 依赖容器高度时的二次布局（Blink 的 has_column_percent_flex_basis_ flex_layout_algorithm.cc:973-975） | 同左 | 低-中 | M |
| 高度不定的 column flex | `#algo-main-container`（L3809） | 基本完整：Measure 对 column 用 hypothetical 尺寸之和（layout_flex.go:1107-1120）；golden flex-column-grow-intrinsic 通过 | MainAxisContentExtent flex_layout_algorithm.cc:348-358 | — | — |
| 绝对定位的 flex 子元素（静态位置） | §abspos-items（L985）；css-align-3 §staticpos-rect（L2373） | **有偏差**：`recordStaticPositions` 对非 flow 容器一律使用内容盒起点（widget_container.go:519-523 注释、543），没有应用 justify-content/align-self。`justify-content:center; align-items:center` 容器里 inset 为 auto 的绝对定位子元素在 Chrome 中居中，在 qui 中停在左上（代码推断） | MainAxisStaticPositionEdge / CrossAxisStaticPositionEdge flex_layout_algorithm.cc:466-514；HandleOutOfFlowPositionedItems 517 | 中 | S-M |
| flex 容器基线 | §flex-baselines（L3443） | 部分：只有 row（el.go:6645-6697）；取 DOM 第一个子元素而不是按 order 修改后的第一个，也不优先选参与基线对齐的条目；位置靠重新测量推测，而不是读布局结果；column 容器和 last baseline 没有实现 | BaselineAscent/SynthesizedBaselineAscent flex_layout_algorithm.cc:384-430；PropagateFlexItemInfo 2784 | 中 | M |
| gap（row-gap/column-gap） | css-gaps-1 §column-row-gap（L228）、§gap-percent（L302） | 部分：px/calc 完整（grid.go:407-442，apply.go:187-190）；**百分比 gap 解析为 0**（parseLength 的 pctRef=0，values.go:378-381） | flex_gap_accumulator.cc | 低 | S |
| `visibility: collapse` 条目 | `#algo-visibility`（L3962） | 缺失（grep 无结果） | flex_layout_algorithm.cc（collapsed items 处理，未细读，未核实具体行号） | 低 | M |
| `-webkit-box` 遗留 flex | css-flexbox-1 §webkit-aliases（L5181）；compat | 缺失：isFlexDisplay 只认 flex/inline-flex（compute.go:2568） | is_webkit_box_ 分支 flex_layout_algorithm.cc:432-435、1022-1027 | 低-中（`-webkit-line-clamp` 卡片） | M |

### 2.2 Grid（css-grid-2/Overview.bs）

| 特性 | 规范出处 | 现状 + qui 位置 | Blink 实现 (BSD) | 影响 | 改动量 |
|---|---|---|---|---|---|
| 轨道函数：`<length>`、`%`、`fr`、`auto`、`minmax()`、`fit-content()`、`repeat(n)` | §track-sizing（L1517）、§track-sizes（L1616）、§repeat-notation（L1815） | 部分：parseGridTrack htmlcss/grid.go:353-403。偏差：`min-content`/`max-content` 都当作 Auto（356-357）；`fit-content(%)` 退化成普通 auto（382 用 parseLength，pctRef=0 时百分比得 0）；`minmax(%, …)` 的百分比最小值丢失；`minmax(auto, 200px)` 变成 MinMax Fixed、Min=0，即 minmax(0,200px)（368-373），失去 auto 最小值 | GridSizingTrackCollection grid_track_collection.h:433；InitializeTrackSizes grid_layout_algorithm.cc:1046-1170 | 中 | M |
| 命名网格线 | §named-lines（L1773） | 部分：gridLineNames grid.go:460-534；auto-repeat 里的名字不计（472 注释）；**`span <name>` 不支持**（spanOf 只解析数字，grid.go:603-608） | DefiniteGridSpanWithNamedSpanAgainstOpposite grid_line_resolver.cc:500；LookAhead/LookBack 449-499 | 低 | S |
| `grid-template-areas` 与隐式命名线 | §grid-template-areas-property（L2239）、§implicit-named-lines（L2364） | 基本完整：parseGridAreas grid.go:188-226；非矩形区域应使声明无效，这里取了外接矩形（代码推断） | NamedAreasMap grid_line_resolver.cc:676 | 低 | S |
| `grid-template` / `grid` 简写 | §explicit-grid-shorthand（L2396）、§grid-shorthand（L2772） | 部分：shorthand.go:43-48、53-96；**含 `auto-flow` 的 `grid` 简写整体被忽略**（46 行） | 解析在 core/css（未细读） | 低 | S |
| `grid-auto-flow: row/column/dense` | §grid-auto-flow-property（L2616） | **缺失**：整个仓库 grep 不到 `grid-auto-flow`；autoPlace 固定按行优先 sparse（layout_grid.go:536-575） | GridPlacement 构造 grid_placement.cc:38-50；dense 的游标重置 93-110；HasSparsePacking 411 | 中（`grid-auto-flow: column` 横向条、`dense` 图库） | M |
| 两轴都确定的放置 | §line-placement（L3123） | 完整：grid.go:126-127 | PlaceNonAutoGridItems grid_placement.cc:117 | — | — |
| 只有列确定（行 auto） | §auto-placement-algo（L3382）step 4 | 完整：ColOnly layout_grid.go:547-560 | PlaceAutoMajorAxisGridItem grid_placement.cc:280 | — | — |
| **只有行确定**（列 auto，例如 `grid-row: 1 / -1`） | §auto-placement-algo step 2「锁定到某行的条目」 | **缺失**：grid.go:126-135 只有 rowStart>=0 时既不设 Explicit 也不设 ColOnly，行号被丢掉，按普通 auto 放置（只保留 span） | PlaceGridItemsLockedToMajorAxis grid_placement.cc:220 | **高**（侧栏 `grid-row: 1 / -1`、叠放 `grid-row: 1`） | S-M |
| 只有结束线（`grid-column-end: 3`） | §line-placement；§grid-placement-errors（L3285） | 部分：列 grid.go:109-113（start = end − span，结果是 ColOnly）；行 117-123 | ResolveGridPositionAgainstOppositePosition grid_line_resolver.cc:698 | 低 | S |
| 负数行号越过显式网格起点 → 在前面生成隐式轨道 | §implicit-grids（L2503）、§line-placement | **有偏差**：resolveGridLine 把结果夹到第 1 条线（grid.go:552），不会在前面生成隐式轨道 | start_offset grid_placement.cc:126-180 | 低 | M |
| 隐式轨道与 `grid-auto-rows/columns` 模式 | §auto-tracks（L2540） | 部分：只在显式网格之后按模式循环（implicitTrack layout_grid.go:190-195）；前置轨道不存在，所以负向模式也就无从谈起 | grid_track_collection.cc | 低 | S |
| grid 中的 `order` | css-grid-2 §order-property（L1254） | **缺失**：GridLayout 按 children 顺序自动放置，FlexItem.Order 只有 FlexLayout 读取 | GridItems::SortByOrderProperty grid_item.cc:505 | 低-中 | S |
| §12.5 解析内在轨道尺寸（base size / growth limit，跨轨条目） | §algo-content（L4763）、§extra-space（L5063） | **有偏差**：没有 base/growth limit 的二元模型；auto 列 = 单跨条目的 max-content（layout_grid.go:617-648）；**跨多列的条目完全不参与列尺寸**（620、MinContentWidth/MaxContentWidth 同样 `ColSpan>1` 时 continue，layout_mincontent.go:154、layout_maxcontent.go:168）；跨多行的缺口平分给 auto 行（791-823），没有规范的「按跨度递增、先固有再弹性」顺序 | IncreaseTrackSizesToAccommodateGridItems grid_track_sizing_algorithm.cc:815；ResolveIntrinsicTrackSizes 928 | 中-高（`grid-column: span 2` 的标题撑宽 auto 列） | L |
| §12.6 maximize tracks / auto 列溢出 | §algo-grow-tracks（L5189） | **有偏差**：auto 列先取 max-content，溢出时按 (size−floor) 比例收缩（layout_grid.go:757-782）。规范是从 base（min-content）开始，把空余空间平均分配直到 growth limit。两个长文本 auto 列在窄容器中的宽度与 Chrome 不同（代码推断） | MaximizeTracks grid_track_sizing_algorithm.cc:1041 | 中 | M |
| §12.8 拉伸 auto 轨道（`justify-content/align-content: normal`） | §algo-stretch（L5304） | 行：完整（AlignContentStretch layout_grid.go:280-293）；**列：缺失**。只有 auto 列、没有 fr 的模板（如 `repeat(3, auto)`、`auto auto`）不会填满容器宽度，空余空间留在右侧（代码推断，现有 fixture 的列模板都含 fr 或固定值） | StretchAutoTracks grid_track_sizing_algorithm.cc:1071 | **高** | S |
| §12.7 弹性轨道 / 求 fr 大小 | §algo-flex-tracks（L5211）、§algo-find-fr-size（L5269） | 部分：可用空间确定时有冻结循环（layout_grid.go:693-722，相当于 hypothetical fr）。**可用空间不确定时**：列在 MaxContentWidth 里做了 fr 归一（layout_maxcontent.go:173-187），行却没有——Measure 中 fr 行各自取内容高度（layout_grid.go:454-476），Apply 再把总和平分（697-721）；Chrome 是每行 = max(内容/flex)，例如 `grid-template-rows: 1fr 1fr` 的总高会比 qui 高 | ExpandFlexibleTracks / FindFrSize grid_track_sizing_algorithm.cc:1127-1270 | 中 | M |
| 百分比轨道 | §track-sizes；§algo-terms | 部分：列在可用空间确定时解析（resolvePctTracks layout_grid.go:154-174）；**行：Measure 时百分比行按 Fixed Size=0 计**（456-459，Pct 未解析），而且 466 行让该行条目不参与测量；Apply 时又按「由内容推出的高度」解析。Measure 与 Apply 不一致，形成循环 | grid_layout_algorithm.cc:1046-1170 | 低-中 | S |
| `repeat(auto-fill/auto-fit)` | §repeat-notation `#auto-repeat` | 部分：只支持列（GridLayout.AutoRepeat）；次数按 `gridTrackBase`（layout_grid.go:177-182）算，百分比轨道的 base 为 0 会算错次数；auto-fit 只在「所有条目都是单跨自动放置」时折叠（121-137），不会把空轨道和间隙折叠成 0；行方向的 auto-repeat 缺失；可用宽度不定但 max-width 确定时的规则缺失 | ComputeAutomaticRepetitions grid_layout_algorithm.cc:874；CalculateAutomaticRepetitions grid_layout_utils.cc:316 | 中 | M |
| gap | css-gaps-1 §gap-shorthand（L273）、§gap-percent | 部分：px/calc 完整；**百分比为 0**（grid.go:414、429，parseLength pctRef=0）；`grid-gap` 别名支持 | CalculateGutterSize grid_track_sizing_algorithm.cc:156 | 低-中 | S |
| `justify-content`（列方向的内容分布） | css-grid-2 §grid-align（L4211）；css-align-3 §align-justify-content（L1004） | **缺失**：gridLayout（grid.go:39-49）不传 `cs.Justify`，GridLayout 也没有对应字段；`justify-content: center/space-between` 对 grid 没有效果 | ComputeFirstSetGeometry grid_track_sizing_algorithm.cc:180-270 | **高** | S |
| `align-content`（行方向） | 同上 | 部分：layout_grid.go:277-309；负自由空间按 start；不支持 safe/baseline | 同上 | 低 | S |
| justify/align-items/-self：start/center/end/stretch | css-grid-2 §row-align（L4163）、§column-align（L4192）；css-align-3 §justify-self-property（L1395）、§align-self-property（L1628） | 部分：gridItemRect layout_grid.go:349-409；`normal` 对有尺寸条目不拉伸（SizedItemsKeepSize）；**baseline、self-*、left/right、safe/unsafe 都被解析为 stretch**（compute.go:2737-2749）；`normal` 对有比例/替换元素的条目应表现为 start：未核实 | SetAlignmentFallback grid_item.cc:301；StyleSelfAlignmentData style_self_alignment_data.h:13-45 | 中 | S |
| `place-items` / `place-content` / `place-self` | css-align-3 §place-content（L1185）、§place-self-property（L1818）、§place-items-property（L2037） | **缺失**：整个仓库没有任何代码处理这三个简写（仅 fixture web-svg-percentage-height-intrinsic.html:6 用到 `place-items:center`，但对它的结果没有影响） | core/css 简写解析（未细读） | **高**（`display:grid; place-items:center` 是最常见的居中写法） | S |
| grid 条目的 auto margin | css-grid-2 §auto-margins（L4139） | 完整：layout_grid.go:378-425 | grid_layout_algorithm.cc（条目对齐，未细读） | — | — |
| grid 条目的自动最小尺寸 | css-grid-2 §min-size-auto（L1348） | 部分：fr 的 `AutoMin` 下限用 min-content（itemFloor layout_grid.go:735-755）；auto 列收缩下限用 min-content。缺：「只有跨越 min 为 auto 的轨道才生效」「跨弹性轨道且 >1 时不生效」「滚动容器取 0」——itemFloor 对 overflow 不做区分（未核实 MinContentWidth 对滚动容器的返回值）；行方向的 floor 用的是测得的内容高度 | CalculateIntrinsicMinimumContribution grid_layout_utils.cc:637；ClampIntrinsicMinSize 746 | 中 | M |
| grid 基线（容器基线和条目基线对齐） | css-grid-2 §grid-baselines（L4289）；css-align-3 §baseline-rules（L2100） | **缺失** | ComputeGridItemBaselines grid_layout_algorithm.cc:950；ComputeBaselineAlignment 1285；grid_baseline_accumulator.h | 中 | M |
| 绝对定位的 grid 子元素（包含块 = 网格区域） | css-grid-2 §abspos-items（L3955）、§static-position（L4034） | **缺失**：静态位置是内容盒起点（widget_container.go:519-543）；包含块始终是 padding box，不考虑 grid-placement | PlaceOutOfFlowItems grid_layout_algorithm.cc:2362；ComputeOutOfFlowItemContainingRect 2501；ComputeOutOfFlowItemPlacement grid_item.cc:410 | 中（叠层、角标） | M |
| grid 内在尺寸 | css-grid-2 §intrinsic-sizes（L968） | **有偏差**：`GridLayout.MinContentWidth`（layout_mincontent.go:141-164）直接读 `GridItemOf(c)`，**没有运行 withImplicit/expandRepeat**。自动放置条目的 Col=0，所以全都算进第 0 列；跨列条目被忽略。MaxContentWidth（layout_maxcontent.go:148-195）做了放置，但同样忽略跨列条目（代码推断） | ComputeMinMaxSizes grid_layout_algorithm.cc:262 | 中（浮动/inline-grid/flex 中的 grid） | S |
| 过大网格的截断 | css-grid-2 §overlarge-grids（L1023） | 完整：gridMaxTracks=10000（layout_grid.go:187） | kGridMaxTracks（未细读） | — | — |
| `subgrid` | css-grid-2 §subgrids（L3555） | **缺失**（grep 无结果） | IsSubgridded grid_line_resolver.cc:521；ComputeSubgridMinMaxSizes grid_layout_algorithm.cc:337；grid_sizing_tree.cc；ClampGridItemsToFitSubgridArea grid_placement.cc:354 | 中 | L |
| masonry → 现名 grid-lanes（仅记录） | css-grid-3（`#grid-lanes-model`，旧 id masonry-model，L204） | 缺失；规范与 WPT 目录都已改名为 grid-lanes | core/layout/grid_lanes/grid_lanes_layout_algorithm.cc | 低 | L |

### 2.3 Box Alignment（css-align-3/Overview.bs）：跨布局部分

| 特性 | 规范出处 | 现状 + qui 位置 | Blink 实现 (BSD) | 影响 | 改动量 |
|---|---|---|---|---|---|
| 统一的对齐值模型（position + overflow + distribution） | §alignment-values（L251） | **缺失**：qui 有三种互不相通的 int 枚举（Justify / AlignContent / AlignCross，layout.go:30-69），没有 safe/unsafe、baseline、self-*、left/right、normal 与 stretch 的区分 | StyleSelfAlignmentData style_self_alignment_data.h:13；StyleContentAlignmentData style_content_alignment_data.h:13；enums computed_style_constants.h:436-459 | 高（是上面多行偏差的根源） | M |
| 溢出对齐 safe/unsafe（以及 auto safety） | §overflow-values（L787）、§auto-safety（L891） | 缺失 | flex_layout_algorithm.cc:1698-1701；grid_track_sizing_algorithm.cc:213 | 中 | S |
| 块容器上的 `align-content` | §align-justify-content（L1004，distribution-block） | **缺失**：FlowLayout 不读 AlignContent（layout_flow.go grep 无结果）；Chrome 123+ 已支持 | ComputeContentAlignment block_layout_algorithm_utils.cc:17-30 | 中（`display:block; align-content:center` 新写法） | S-M |
| 块容器中的 `justify-self`/`justify-items` | §justify-self-property | N/A：Chrome 在块布局中也不实现（未核实 Blink 是否完全没有块级 justify-self） | — | 低 | — |
| last baseline / 基线集合导出 | §baseline-values、§baseline-export（L2122） | 缺失（只有 inline-block 的末行基线，el.go:6592-6640） | BaselineAscent is_last_baseline flex_layout_algorithm.cc:390、412 | 中 | M |
| 绝对定位盒的静态位置矩形 | §staticpos-rect（L2373）、§abspos-sizing（L1872） | 缺失（flex/grid 都只用内容盒起点，见上） | AlignmentOffsetForOutOfFlow grid_layout_utils.cc:597 | 中 | S-M |

---

## 3. 结构性问题

### 3.1 「0 表示未设置」与 flex/grid 的输入不相容
`FlexItem`（layout_flex.go:35-48）和 `qui.Style` 的 `Grow/Shrink/Basis/MaxWidth/Height` 都用 0 表示未设置：
- `Basis==0` 表示 auto，除非 Grow>0。于是 `flex-basis:0` 加 `flex-grow:0` 无法表达（2.1 中 `flex` 简写那一行）。百分比 basis 为 0 时要用 `0.001` 哨兵（layout_flex.go:238-240）。
- `Shrink==0` 表示 1，所以需要 `NoShrink` 这个旁路字段，而它又只能走 FlexItem 接口（apply.go:629-631 注释）。结果是同一映射写了两遍（apply.go:622-665 与 el.go:3605-3630）。
- `explicitCross==0` 表示 auto，所以 `height:0` 会被 stretch 拉满（2.1 stretch 那一行）；`max-height:0` 表示无上限（已知问题类）。

Blink 的做法：`FlexItem` 用 `LayoutUnit` 加 `MinMaxSizes`，在构造时从 `Length` 解析，basis 是否确定由 `is_used_flex_basis_indefinite` 显式记录（flex_item.h:26-137；flex_layout_algorithm.cc:977-1050）。`Length` 本身区分 auto / fixed(0) / percent，零值天然不歧义。**建议**：FlexLayout 的输入改成 `struct { Basis LengthOrAuto; Grow, Shrink float32; Min, Max, Cross LengthOrAuto … }`，用显式 `Kind` 取代「0 表示未设置」，这一层由 htmlcss 一次性填好。这样能结束整类 0 歧义 bug。

### 3.2 Measure(avail Size) 混淆了「可用空间」和「尺寸约束」
qui 的 widget `Measure(avail)` 同时承担三种角色：可用空间、min-content 探测（W 很小）、max-content 探测（W=0 或巨大）。是否「不定」只能靠 `avail<=0` 或全局计数器 `pctIndefinite`（layout.go:203-247）表达。后果：
- flex base size 用「容器宽」测量，而不是 max-content（2.1 flex base size 那一行），只能逐个打补丁（layout_flex.go:299-307、337-345 的 NoShrink 和 maxClamped 特例）；
- `FlexLayout.Measure` 和 `GridLayout.Measure` 在 avail 有限时返回的是「填满 avail 后的尺寸」，不是内在尺寸（layout_flex.go:1083-1124 的大段注释就是在修这个歧义）；
- grid 行的百分比、fr 在 Measure 与 Apply 之间不一致（2.2 中百分比轨道和弹性轨道两行）。

Blink 的做法：`ConstraintSpace` 显式携带 available size、percentage resolution size、`AutoSizeBehavior`（kStretchExplicit 等）、是否固定尺寸、`is_new_fc`，内在尺寸另走 `ComputeMinMaxSizes(MinMaxSizesInput)`（flex_layout_algorithm.cc:693-720 的 BuildSpaceForIntrinsicInlineSize/BuildSpaceForFlexBasis；2918 ComputeMinMaxSizeOfRowContainer；grid_layout_algorithm.cc:262、1397-1546）。「这个盒子在什么约束下测量」是类型化的参数，不靠 0 或全局计数推断。

### 3.3 弹性长度算法有两套实现，Measure 中还有第三套近似
`resolveMainSizes` 的默认路径和 `resolveClampedBases` 并存（layout_flex.go:563-569 按 maxClamped 切换）；`Measure` 又对 column、row 和不定宽度各有一套 mainAvail 改写（1097-1123）；wrap 路径对每行复制一份条目（815-824）。规范 §9.7 只有一个循环。Blink 用一个 `LineFlexer`（line_flexer.cc:11-180）同时服务布局和内在尺寸（ComputeMinMaxSizeOfRowContainer 复用 ConstructAndAppendFlexItems，flex_layout_algorithm.cc:2926-2931），所以不会出现「这条路径修好了，另一条还错」。

### 3.4 对齐值在解析阶段就丢失
`parseAlign`/`parseJustify` 把不认识的值折叠成 stretch 或 start（compute.go:2701-2749），layout 层的枚举也表达不了 baseline/safe/self-*/left/right/normal。因此即便 layout 想实现基线对齐，也拿不到输入。Blink 在 ComputedStyle 上保存完整的 `StyleSelfAlignmentData{position, overflow, position_type}` 和 `StyleContentAlignmentData{position, distribution, overflow}`，在各布局算法里各自 resolve（ResolvedJustifyContent / ResolvedAlignSelf，flex_layout_algorithm.cc:223-347；GridItemData::SetAlignmentFallback grid_item.cc:301）。

### 3.5 Grid 没有「轨道集合 + 条目数据」的中间表示
qui 的 `GridTrack` 是一组扁平标志（Kind + Min/Max/AutoMin/Pct/MinMax，layout_grid.go:14-33），min 和 max 两个轨道尺寸函数被压成一个 Kind，无法表达 `minmax(min-content, max-content)`、`minmax(auto, 200px)`、`fit-content(%)`。也没有 base size / growth limit，导致 §12.5 的跨轨分配、§12.6 maximize、§12.8 stretch 都只能做近似。放置结果 `GridItem` 只有 Col/Row/Span 加两个布尔，表达不了「只有行确定」、负线、dense、column flow。

Blink 的做法：`GridItemData`（grid_item.h:29）保存解析后的 span、对齐、基线信息和 set indices；`GridSizingTrackCollection`（grid_track_collection.h:433）把轨道合并成 sets，每个 `GridSet` 带 `base_size`/`growth_limit`（grid_track_collection.h:397-425）；`GridPlacement`（grid_placement.cc:51-116）实现完整的 §8.5 四步算法加 dense。这个分层让 subgrid（grid_sizing_tree.cc）和基线（grid_baseline_accumulator.h）可以叠加上去。qui 的 GridLayout 想支持 subgrid，必须先补上这一层。

### 3.6 基线靠「事后模拟」，不是布局的输出
`flexRowBaseline`（el.go:6645-6697）用 `MeasureConstrained` 重新测量容器和条目，自己推算对齐偏移，而不是读取 FlexLayout 实际放置的结果；它也看不到 order 和 auto margin。Blink 在布局片段（fragment）中把基线作为输出向上传递（PropagateFlexItemInfo flex_layout_algorithm.cc:2784；grid 在 grid_layout_utils.cc:165-235 StoreItemBaseline/ComputeBaselineOffset），容器基线直接取自第一行实际放置的条目。qui 的 Layout 接口没有返回值，所以基线、溢出区域这类「布局产物」只能事后推算，这是基线类 bug 反复出现的根源。

### 3.7 静态位置与绝对定位的包含块不经过布局算法
`Container.recordStaticPositions`（widget_container.go:519-569）对 flex/grid 一律取内容盒起点。规范要求「把它当作唯一的 flex 条目来对齐」，grid 还要求「包含块是网格区域」。Blink 把绝对定位子元素交给各自的布局算法处理（flex_layout_algorithm.cc:517 HandleOutOfFlowPositionedItems；grid_layout_algorithm.cc:2362/2501）。qui 应让 Layout 接口提供 `StaticPosition(child)` 和 `ContainingRect(child)` 这两个回调。

---

## 4. WPT

统计方法：在 /opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css 下数 `*.html|*.htm|*.xht|*.xhtml|*.svg`，排除 support/resources/reference 目录和 `-ref.` 文件。testharness = 含 `testharness.js` 的文件；reftest = 含 `rel=match`；checkLayout = 含 `checkLayout`/`check-layout-th`（是 testharness 的子集，用 `data-expected-width/height/offset-x/offset-y` 标注期望几何）。

| 目录 | 测试总数 | testharness | reftest | 其中 checkLayout |
|---|---|---|---|---|
| css-flexbox | 1474 | 385 | 1023 | 232 |
| css-flexbox/abspos | 70 | 38 | 32 | 37 |
| css-flexbox/parsing | 27 | 27 | 0 | 0 |
| css-grid（含 grid-lanes） | 2587 | 768 | 1769 | 567 |
| css-grid/alignment | 454 | 287 | 167 | 282 |
| css-grid/placement | 41 | 24 | 17 | 24 |
| css-grid/layout-algorithm | 106 | 60 | 42 | 48 |
| css-grid/abspos | 219 | 58 | 153 | 58 |
| css-grid/grid-definition | 98 | 51 | 42 | 29 |
| css-grid/grid-items | 239 | 50 | 189 | 46 |
| css-grid/grid-model | 77 | 22 | 55 | 19 |
| css-grid/subgrid | 142 | 26 | 102 | 18 |
| css-grid/grid-lanes（原 masonry；`css-grid/masonry` 已不存在） | 1046 | 99 | 938 | 36 |
| css-grid/parsing | 61 | 60 | 0 | 0 |
| css-align | 307 | 242 | 64 | 107 |
| css-align/baseline-rules | 12 | 4 | 8 | 3 |
| css-align/parsing | 50 | 50 | 0 | 0 |
| css-gaps | 650 | 77 | 552 | 0 |
| css-sizing | 791 | 214 | 569 | 97 |

补充：只数 `*.html` 时，css-grid 中带 checkLayout 且不在 grid-lanes 下的有 447 个；css-flexbox 的 232 个 checkLayout 中有 221 个不依赖 Ahem 字体。`wpt/fonts/Ahem.ttf` 和 `wpt/resources/check-layout-th.js` 都在本地。

**哪些可以便宜地接入 htmlcss：**
1. **checkLayout 类（最便宜，优先做）**：期望值就写在 DOM 属性里，不需要 Chrome 录制。现有 golden harness（htmlcss/dom_layout_test.go:20-41，按 id 比较 x/y/w/h）只需新增一个读取 `data-expected-*` 的变体：按 offsetParent 计算 offset，把 Ahem.ttf 像 GoRegular 一样注册（dom_layout_test.go:103-115 已有注册方式），忽略 `<script>`。估计 flexbox 约 230 个、grid（非 lanes）约 450-530 个、css-align 约 107 个可以直接跑出「通过数」作为验收指标。
2. **reftest**：需要两边渲染后做像素比较。qui 有 `QUI_HTMLCSS_SNAPSHOT` 快照能力，但抗锯齿和字体差异会带来噪声，成本中到高。建议只挑 Ahem 方块类的 flexbox/grid reftest，并用容差比较。
3. **parsing 类 testharness**（flexbox 27、grid 61、align 50）：需要 JS 执行 `getComputedStyle`/`CSS.supports`。能否在 q-browser 的 JS 层（internal/js）跑 testharness.js 未核实；如果能，它们正好能盯住 §3.4（对齐值解析丢失）这类问题。
4. 也可以继续用现有方式：手写 fixture 加 Chrome 录制 golden（testdata/layout 共 262 个文件，其中 flex/grid 相关约 30 对），补上本报告指出、但现有 fixture 都没覆盖的用例。

---

## 5. 建议的重做顺序

每步都要保证 `TestDOMLayout` 现有 golden 不回退，并且 allowlist 不新增条目。

1. **对齐值模型（S-M）**：新增 `qui.AlignValue{Pos, Overflow(Default/Safe/Unsafe), Baseline(First/Last)}` 和 `ContentAlign{Pos, Distribution, Overflow}`，重写 `parseAlign/parseJustify/parseAlignContent`，不认识的值改为「声明无效」而不是回落；同时实现 `place-items/place-content/place-self` 简写。
   - 覆盖：css-align-3 §alignment-values、§place-content、§place-self-property、§place-items-property。
   - 验收：css-align/parsing 50 个中可运行部分全过（需要第 4 节第 3 点）；新增 golden `web-grid-place-items.html`（`place-items:center`、`justify-content:space-between`、`safe center` 溢出）与 Chrome 一致。
2. **grid：justify-content 加 stretch auto 列（S）**：GridLayout 增加 `JustifyContent`，实现 §12.8 对列的拉伸和 css-align-3 的内容分布（包括负自由空间时的 unsafe 行为）。
   - 覆盖：css-grid-2 §algo-stretch、§grid-align。
   - 验收：新增 golden（`grid-template-columns: auto auto` 加四种 justify-content）；css-grid/alignment 中 checkLayout 的通过数作为基线指标记录下来。
3. **grid 放置补全（S-M）**：「只有行确定」的条目（§8.5 step 2）、`grid-auto-flow: column/dense`、grid 的 `order`、`span <name>`、负线前置隐式轨道。GridItem 改成 `{ColStart, ColEnd, RowStart, RowEnd: optional int}`，由 GridLayout 自己按规范四步放置。
   - 覆盖：css-grid-2 §auto-placement-algo、§grid-auto-flow-property、§line-placement、§implicit-grids。
   - 验收：css-grid/placement 的 24 个 checkLayout 全过；新增 golden（`grid-row:1/-1` 侧栏、dense 图库）。
4. **flex 输入去零值（M）**：按 §3.1 把 FlexItem 和交叉尺寸改为显式 Kind。修复 `flex:0`、`flex:0 0 0`、`height:0` 被拉伸、`max-height:0`；合并 apply.go 与 el.go 两份映射。
   - 覆盖：css-flexbox-1 §flex-property、§flex-basis-property、`#algo-stretch`。
   - 验收：新增 golden（四个零值用例）与 Chrome 一致；css-flexbox 中 `flex-basis-*`、`flex-shorthand-*` 类 checkLayout 通过数上升。
5. **flex base size 改为 max-content，统一到单一的 LineFlexer（M）**：引入「按约束测量」接口（至少 `MaxContent(w)`、`MinContent(w)` 两个显式入口，§3.2），basis 为 content 时取 max-content；删除 `resolveClampedBases` 与默认路径的分叉，换成一个按 §9.7 实现的冻结循环，Measure 复用它。
   - 覆盖：`#algo-main-item`、§resolve-flexible-lengths、§intrinsic-main-sizes。
   - 验收：新增 golden（两个超宽文本条目收缩、`flex-shrink:.5`、min/max 混合违约）；css-flexbox 中 checkLayout 通过数达到约 230 个的大多数。
6. **reverse 与 wrap 路径补全（S-M）**：row-reverse/column-reverse/wrap-reverse；wrap 路径的 auto margin 和超宽条目溢出；justify-content/align-content 负自由空间按 unsafe 处理；百分比 gap。
   - 覆盖：§flex-direction-property、§flex-wrap-property、§auto-margins、css-gaps-1 §gap-percent。
   - 验收：对应 golden 加上 css-flexbox 中 reverse 类 checkLayout。
7. **基线作为布局产物（M）**：Layout 接口增加返回值或回调，用于 first/last baseline 和静态位置矩形；实现 flex 的 `align-items: baseline`、flex/grid 容器基线、grid 条目基线对齐；abspos 静态位置按 justify-content/align-self，grid 的 abspos 包含块取网格区域。
   - 覆盖：css-flexbox-1 §flex-baselines、§abspos-items；css-grid-2 §grid-baselines、§abspos-items；css-align-3 §baseline-rules、§staticpos-rect。
   - 验收：css-flexbox/abspos 的 37 个、css-grid/abspos 的 58 个 checkLayout；新增 baseline golden。
8. **grid 轨道尺寸重写（L）**：引入 base size / growth limit 和 set 化的轨道集合，按 §12.3-12.8 完整实现：跨轨按跨度递增分配、maximize、不定空间下的 fr、min-content/max-content/fit-content(%)/minmax(auto, x)，统一 Measure 与 Apply（同时修掉 MinContentWidth 不做放置的 bug）。
   - 覆盖：css-grid-2 §algo-track-sizing 到 §algo-stretch、§intrinsic-sizes、§min-size-auto。
   - 验收：css-grid/layout-algorithm 的 48 个与 grid-definition 的 29 个 checkLayout 达到大部分通过。
9. **subgrid（L）**：建立在第 8 步之上，参考 Blink 的 grid_sizing_tree。
   - 覆盖：css-grid-2 §subgrids。
   - 验收：css-grid/subgrid 的 18 个 checkLayout。
10. **块容器 align-content、`visibility: collapse`、`-webkit-box`（S-M，按需）**。grid-lanes 只做跟踪，不实现。

---

## 6. 未核实清单

- 所有标「代码推断」的偏差（flex base size 不是 max-content、`flex:0` 的 basis、`height:0` 被拉伸、abspos 静态位置、auto 列不拉伸、grid MinContentWidth 把自动放置条目都算进第 0 列、maximize 分配方式、fr 行总高）都没有用 golden 或现有测试复现（按约束不能新增测试文件）。建议在第 5 节对应步骤里先写 fixture 确认。
- flex 条目的绘制顺序与 Tab 顺序是否遵循 `order`（只确认了布局层排序）。
- `MinContentWidth` 对 overflow 滚动容器是否返回 0，这决定 grid 自动最小尺寸那一行的偏差有多大。
- grid 中 `normal` 对替换元素和有 aspect-ratio 的条目是否表现为 start（widgetPreferredSize 对 `<img>` 返回什么没有核实）。
- Blink 中 `visibility: collapse` flex 条目处理和 `kGridMaxTracks` 的具体行号没有打开核实。
- q-browser 的 JS 层能否运行 testharness.js / check-layout-th.js 没有核实。
- WPT 计数是按文件内容 grep 得到的启发式分类（`rel=match` 与 `testharness.js`），个别同时包含两者或通过 `<link rel=match>` 以外方式标注的文件可能有误差；css-grid 的 checkLayout 数在两种过滤口径下分别是 567（*.htm*/*.xht*，含 grid-lanes）和 447（仅 *.html，不含 grid-lanes），口径差异没有逐一排查。
- `grid-template-areas` 非矩形区域的处理只读了解析代码（取外接矩形），没有确认是否在别处校验。
- core/css 中 `place-*` 和 `grid` 简写的 Blink 解析代码没有打开（只引用了布局侧）。
