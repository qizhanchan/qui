# 模块 4 合并审计：Flexbox、Grid 与 Box Alignment

输入：报告 A（Codex，docs/audit/reports/04-flex-grid.md）、报告 B（Claude Opus，docs/audit/reports-claude/04-flex-grid.md）。qui HEAD `f2eb263`，Chromium `24c111ff`，规范 csswg-drafts@804b7b0。
本文引用的 Blink 文件（`core/layout/flex/*`、`core/layout/grid/*`、`core/layout/block_layout_algorithm.cc`、`core/layout/block_layout_algorithm_utils.cc`、`core/style/style_self_alignment_data.h`、`core/css/properties/shorthands/shorthands_custom.cc`）均为 "Copyright 20xx The Chromium Authors" **BSD** 头；本模块未引用 LGPL 文件。Blink 路径相对 `third_party/blink/renderer/core/layout/`。
合并时实际运行：`go test -count=1 -run TestDOMLayout ./htmlcss/` → `ok`（现有 golden 全绿；下列偏差均落在 fixture 未覆盖的路径）。

## 1. 摘要

1. Flex：主路径可用，但 §9.7 有两套求解器（常规 + 仅 `maxClamped` 时启用的 `resolveClampedBases`），wrap 路径另有放置逻辑；“0 表示未设置”让明确的 `0` basis、`height:0`、`max-*:0` 不可表达。
2. Grid：轨道只有 Fixed/Fraction/Auto 三类，`min-content`/`max-content`/`fit-content` 都并成 Auto；没有 base size / growth limit，跨列条目不参与列宽。
3. Alignment：`parseAlign` 把 baseline/safe/self-*/normal 等全部降级成 stretch，布局层枚举也表达不了；`place-*` 简写完全缺失。
4. 最高风险（高影响、改动小）：`place-items/place-content/place-self` 缺失；Grid 无 `justify-content`；Grid 列方向 auto 轨道不拉伸；只有行确定的 grid 条目丢失行号；flex 零值歧义。
5. 高影响、改动大：flex `align-items: baseline`；统一 §9.7 求解器；Grid track sizing 重建；subgrid。
6. 结构根因：类型丢失（零值哨兵、对齐值降级）、Measure 无约束上下文、布局无输出（基线/静态位置事后推算）、Grid 无 placement/track 中间表示。

## 2. 合并差距表

记法：qui 路径相对仓库根；Blink 路径全为 BSD。核实列含义见 merge.md。

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 (BSD) | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| G1 | `place-items` / `place-content` / `place-self` 简写 | css-align-3 §place-content、§place-items-property、§place-self-property | **缺失**：全仓库非测试 Go 代码 grep 不到这三个属性名 | ../css/properties/shorthands/shorthands_custom.cc:4828、4892、4951（A 引用） | 高 | S | A+B | 双方一致（grep 复核） |
| G2 | Grid `justify-content`（列方向内容分布） | css-grid-2 §grid-align；css-align-3 §align-justify-content | **缺失**：`gridLayout` 不传 `cs.Justify`，GridLayout 无该字段，htmlcss/grid.go:39-49 | grid/grid_track_sizing_algorithm.cc:179-270 | 高 | S | A+B | 双方一致 |
| G3 | Grid §12.8 stretch auto tracks：列缺失；行把 min/max-content、fit-content 也拉伸 | css-grid-2 §algo-stretch | **有偏差**：只对 `Rows` 中 `GridAuto` 平分剩余空间，layout_grid.go:278-293；而 `min-content`/`max-content`/`fit-content()` 都解析成 GridAuto，htmlcss/grid.go:356、380-384 | StretchAutoTracks grid/grid_track_sizing_algorithm.cc:1071（排除 fit-content） | 高 | S | A+B | 双方一致 |
| G4 | 只有行确定的 grid 条目（`grid-row: 1 / -1`，列 auto） | css-grid-2 §auto-placement-algo step 2 | **缺失**：`rowStart>=0 && colStart<0` 时既不设 Explicit 也不设 ColOnly，行号被丢弃，htmlcss/grid.go:125-135 | PlaceGridItemsLockedToMajorAxis grid/grid_placement.cc:220 | 高 | M | A+B | 双方一致（已开代码） |
| G5 | Flex 零值歧义：`flex:0 1 0px`/`flex:0`（Grow=0 的明确零 basis 回落到内容尺寸）；`height:0` 被 stretch 拉满；`max-*:0` 当作 none | css-flexbox-1 §flex-basis-property、§line-sizing、#algo-stretch；css-sizing-3 §max-size-properties | **有偏差**：`basis<=0` 且 Grow==0 取 nat，layout_flex.go:328-336；`explicitCross > 0` 才保留声明尺寸，layout_flex.go:999；apply.go 只传递正的 max，htmlcss/apply.go:604-609。`flex:1 1 0px; width:100%` 已有保护（layout_flex.go:256-262），勿重报 | flex/flex_layout_algorithm.cc:972-1050（basis 为 Length）；flex/flex_item.h:104-130 | 高 | M | A+B | 双方一致 |
| G6 | flex base size：auto/content basis 以“容器宽”测量而非 max-content；base 与 min/max 未分离 | css-flexbox-1 §line-sizing（#algo-main-item 3E） | **有偏差**：`nat = measureWithConstraints(ch, cb)`，layout_flex.go:220-226；只有 NoShrink（299-308）和 CSSSizing+max（340-345）两处补丁恢复 max-content | auto basis → `Length::MaxContent()` flex/flex_layout_algorithm.cc:1018-1036 | 高 | M | A+B | 双方一致 |
| G7 | §9.7 两套求解器：常规 shrink 无“因子和<1”规则；scaled shrink 用夹取后 basis−insets；grow 先冻 min 再冻 max 而非按总违约量 | css-flexbox-1 §resolve-flexible-lengths | **有偏差**：分叉 layout_flex.go:563-569；grow 的 <1 规则 610-611；shrink 循环 653-707 无 <1；shrinkBase 359-367 | 单一 LineFlexer flex/line_flexer.cc:11-19、90-104、140-175 | 高 | M | A+B | 双方一致（A 高 / B 中，取高：核心算法） |
| G8 | 对齐值模型：baseline、safe/unsafe、self-start/end、left/right、`normal` 在解析阶段降级 | css-align-3 §alignment-values、§overflow-values、§positional-values | **有偏差**：`parseAlign` default→AlignStretch，htmlcss/compute.go:2739-2751；`qui.AlignCross` 只有 start/center/end/stretch（layout.go:61-69，B 引用） | style/style_self_alignment_data.h:13-45 | 高 | M | A+B | 双方一致 |
| G9 | Flex `align-items/align-self: baseline`（含 line cross size 的 ascent/descent 聚合） | css-flexbox-1 §align-items-property、#algo-cross-line；css-align-3 §align-by-baseline | **缺失**：值被 G8 降级为 stretch；wrap 行高只取最大 natural cross，layout_flex.go:825-833 | flex/flex_layout_algorithm.cc:1530-1615、384-430 | 高 | L | A+B | 双方一致 |
| G10 | Grid track sizing：无 base/growth limit；auto/min/max-content 不分；跨多列条目不参与列宽；跨行缺口平分；maximize 改为“max-content 后按比例收缩”；fit-content 只 cap | css-grid-2 §algo-track-sizing、§algo-content、§extra-space、§algo-grow-tracks | **有偏差**：htmlcss/grid.go:353-403；layout_grid.go:587-731（A/B 引用 616-655、757-782、791-823） | GridSet grid/grid_track_collection.h:397-433；grid/grid_track_sizing_algorithm.cc:815、928、1041 | 高 | L | A+B | 双方一致 |
| G11 | Measure 缺少约束类型：available / definite / percentage base / min-max-content 探测只靠数值与全局计数 | css-flexbox-1 §definite-sizes；css-sizing-3 §terms、§cyclic-percentage-contribution | **部分**：Flex 步骤 2、3B–E、4、7、11、15 的诸多“部分”都源于此（layout.go:203-247 `pctIndefinite`；layout_flex.go:1097-1123 的 Measure 改写） | ConstraintSpace（constraint_space.h:181、443）；flex/flex_layout_algorithm.cc:693-799 | 高 | L | A+B | 部分成立（作为结构问题成立；逐步骤具体错误多为代码推断） |
| G12 | subgrid | css-grid-2 §subgrids | **缺失**：轨道解析无 subgrid，grep 无结果；嵌套 Grid 独立 Measure | grid/grid_data.h:98；grid/grid_layout_algorithm.cc:1183-1332；grid_sizing_tree.cc | 高 | L | A+B | 双方一致（B 中 / A 高；在已知 bug 清单中，取高） |
| G13 | `justify-content`/`align-content` 负自由空间（unsafe 溢出、distribution fallback）、safe | css-align-3 §distribution-values、§overflow-values | **有偏差**：`distributeJustify` free<=0 一律 0，layout_flex.go:930-933；flex align-content 只在 free>0 分配，layout_flex.go:846-871；grid 同，layout_grid.go:277 | flex/flex_layout_algorithm.cc:1668-1720 | 中 | S | A+B | 双方一致 |
| G14 | wrap 路径无主轴/交叉轴 auto margin | css-flexbox-1 §auto-margins、#algo-cross-margins | **缺失**：applyWrap 不读 `autoMain*`/`autoCross*`，layout_flex.go:805-925；单行路径有（472-551） | flex/flex_layout_algorithm.cc:1534、1969-1992 | 中 | S | A+B | 已复核确认（严重度分歧裁定为中） |
| G15 | wrap 路径把超宽条目截到 mainAvail（破坏 min-width / NoShrink 的合法溢出） | css-flexbox-1 §resolve-flexible-lengths step 6、#algo-line-break | **有偏差**：layout_flex.go:883-886 | 最终尺寸用 FlexedBorderBoxSize flex/flex_layout_algorithm.cc:1912 | 中 | S | A+B | 已复核确认（严重度分歧裁定为中） |
| G16 | 百分比 gap 解析为 0 | css-gaps-1 §gap-percent | **有偏差**：所有 gap 经 `parseLength(..., 0)`，htmlcss/grid.go:405-442 | flex/flex_layout_algorithm.cc:186；grid/grid_track_sizing_algorithm.cc:156-172 | 中 | S | A+B | 已复核确认（严重度分歧裁定为中） |
| G17 | Grid `fr` 因子和 < 1 应按 1 求解 | css-grid-2 §algo-find-fr-size | **有偏差**：`per := remaining / fractionSum`，`.5fr` 会填满剩余空间，layout_grid.go:695-721 | `ClampMax(flex_factor_sum, 1)`（即至少为 1）grid/grid_track_sizing_algorithm.cc:1208 | 中 | S | A | 已复核确认（A 高 → 中：少见写法） |
| G18 | Grid `MinContentWidth` 不运行放置，自动放置条目全算进第 0 列；min/max-content 都跳过跨列条目 | css-grid-2 §intrinsic-sizes | **有偏差**：layout_mincontent.go:141-164 直接读 `GridItemOf(c)`；layout_maxcontent.go:148-195（B 引用）同样跳过 ColSpan>1 | grid/grid_layout_algorithm.cc:262 | 中 | S | A+B | 已复核确认 |
| G19 | `grid-auto-flow: column` / `dense` | css-grid-2 §grid-auto-flow-property | **缺失**：grep 无 `grid-auto-flow`；autoPlace 固定行优先 sparse（layout_grid.go:536-575，B 引用） | grid/grid_placement.cc:38-50、93-110 | 中 | M | A+B | 双方一致（grep 复核） |
| G20 | Grid 中的 `order`；flex 容器基线用 DOM 顺序 | css-grid-2 §order-property；css-flexbox-1 §flex-baselines | Flex 布局排序完整（layout_flex.go:407-409）；Grid 不排序；`flexRowBaseline` 走 `ChildList`（htmlcss/el.go:6653，B 引用） | GridItems::SortByOrderProperty grid/grid_item.cc:505 | 中 | S | A+B | 双方一致 |
| G21 | 绝对定位 flex/grid 子元素：静态位置固定在内容盒起点；grid 包含块不取网格区域 | css-flexbox-1 §abspos-items；css-grid-2 §abspos-items、§static-position；css-align-3 §staticpos-rect | **有偏差**：`recordStaticPositions` 非 flow 容器取 `content.X/Y`，widget_container.go:524-545；包含块恒为 padding box（505-515） | flex/flex_layout_algorithm.cc:466-564；grid/grid_layout_algorithm.cc:2362、2501 | 中 | M | A+B | 双方一致（A 高 / B 中，取中） |
| G22 | `row-reverse`/`column-reverse`/`wrap-reverse` | css-flexbox-1 §flex-direction-property、§flex-wrap-property | **缺失**：只判断是否含 `column`，htmlcss/compute.go:1652；`wrap-reverse` 当 `wrap`，compute.go:1665；`qui.Direction` 只有两值 | ApplyReversals flex/flex_layout_algorithm.cc:1660-1664 | 中 | M | A+B | 双方一致（A 高 / B 中、wrap-reverse 低，裁定中） |
| G23 | Flex §9.9 intrinsic main size：贡献不按 basis/grow/shrink 限制 | css-flexbox-1 §intrinsic-main-sizes、§intrinsic-item-contributions | **有偏差**：layout_mincontent.go:123-136、layout_maxcontent.go:130-144 只累加子项 min/max-content | flex/flex_layout_algorithm.cc:2918-3036（cant_move 2990-3022） | 中 | M | A+B | 双方一致 |
| G24 | Flex §4.5 自动最小尺寸：`overflow:clip` 也关闭；仅交叉轴可滚动也关闭；无 transferred suggestion | css-flexbox-1 §min-size-auto | **有偏差**：`!cs.OverflowScroll && !cs.OverflowClip`（OverflowClip = hidden 或 clip，两轴合并），htmlcss/apply.go:591-597；layout_flex.go:310-327 | ShouldApplyAutoMinSize 只看主轴 computed overflow，flex/flex_layout_algorithm.cc:431-461 | 中 | M | A+B | 双方一致（Blink 主轴判定已复核） |
| G25 | 固定 `flex-basis` 未加 content-box 的 padding/border | css-flexbox-1 §flex-basis-property；css-sizing-3 §box-sizing | **有偏差**：`st.Basis = cs.FlexBasis` 无 extraH，htmlcss/apply.go:635-636；百分比 basis 才加 extra（637-641） | flex/flex_item.h:104-112 | 中 | S | A | 已复核确认（A 高 → 中：多数站点用 border-box reset） |
| G26 | 不定高度 column flex | css-flexbox-1 #algo-main-container、§definite-sizes | **部分**：无显式高度时关闭 column wrap（apply.go:191-198）；Measure 用 hypothetical 之和，layout_flex.go:1100-1120；golden flex-column-grow-intrinsic 通过 | flex/flex_layout_algorithm.cc:348-358 | 中 | L | A+B | 部分成立（见分歧 D4） |
| G27 | flex 容器基线导出（inline-flex，column，last baseline） | css-flexbox-1 §flex-baselines；css-align-3 §baseline-export | **部分**：只有 row 的 `flexRowBaseline`，重新测量推算，htmlcss/el.go:6645-6697（双方引用） | flex/flex_layout_algorithm.cc:2026、2784 | 中 | M | A+B | 双方一致 |
| G28 | Grid fr / 百分比行在不定可用空间下 Measure 与 Apply 不一致 | css-grid-2 §algo-flex-tracks、§track-sizes | **有偏差**：Measure 中 fr 行各取内容高、百分比行按 0（layout_grid.go:454-476）；Apply 再平分 | grid/grid_track_sizing_algorithm.cc:1127-1270 | 中 | M | A+B | 双方一致（未开行） |
| G29 | `repeat(auto-fill/auto-fit)`：仅列；次数只看 availW；auto-fit 用条目数近似折叠 | css-grid-2 #auto-repeat | **部分**：htmlcss/grid.go:261、326；layout_grid.go:103-137（双方引用） | grid/grid_layout_utils.cc:316-419 | 中 | L | A+B | 双方一致 |
| G30 | Grid 条目自动最小尺寸三条件（auto min 轨道、跨 flexible、滚动容器） | css-grid-2 §min-size-auto | **部分**：itemFloor 取 min-content，不区分 overflow，layout_grid.go:735-755（双方引用） | grid/grid_layout_utils.cc:637-746 | 中 | M | A+B | 双方一致 |
| G31 | Grid 基线（条目基线对齐、容器基线、baseline shim） | css-grid-2 §grid-baselines；css-align-3 §baseline-rules | **缺失** | grid/grid_layout_algorithm.cc:950、1285-1316；grid/grid_data.h:186 | 中 | L | A+B | 双方一致 |
| G32 | 块容器 `align-content` | css-align-3 §distribution-block | **缺失**：layout_flow.go 不含 `AlignContent`（grep 计数 0） | block_layout_algorithm_utils.cc:17-30 | 中 | M | A+B | 双方一致 |
| G33 | 无 `grid-template-columns` 时造 1fr 列，未用 `grid-auto-columns` | css-grid-2 §implicit-grids、§auto-tracks | **有偏差**：htmlcss/grid.go:20-30 | grid/grid_placement.cc:83；grid/grid_track_collection.h:514 | 中 | M | A | 部分成立（代码确认；常见单列场景 1fr≈拉伸的 auto，影响降为中） |
| G34 | Grid `normal` 对 replaced / aspect-ratio 条目应表现为 start | css-grid-2 §grid-item-sizing | normal 与 stretch 在 enum 层合并（compute.go:2739-2751）；替换元素分支未查 | grid/grid_item.cc:133-150；length_utils.cc:564 | 中 | L | A+B | 未复核（B 亦标未核实） |
| G35 | Block `justify-self` / `justify-items`（非 normal 时 fit-content） | css-align-3 §justify-block | **缺失**：FlowLayout 无相应字段（layout_flow.go grep 0） | block_layout_algorithm.cc:217-250、3400-3415（无 RuntimeEnabledFeatures 门控） | 低 | M | A | 已复核确认（B 称 N/A，被否定） |
| G36 | flex hypothetical main size 在 min>max 时 max 覆盖 min | css-sizing-3 §min-size-properties；css-flexbox-1 §line-sizing | **有偏差**：先 min 后 max，layout_flex.go:346-353；`resolveClampedBases` 却 min 优先（layout_flex_constraints.go:70，A 引用） | flex/flex_item.h:47 ClampSizeToMinAndMax | 低 | S | A | 部分成立（仅 min>max 冲突时；B 称完整） |
| G37 | column-wrap flex 的 intrinsic cross size | css-flexbox-1 §intrinsic-cross-sizes | **有偏差**：column 的 `MaxContentWidth` 只取最宽子项，layout_maxcontent.go:130-144 | flex/flex_layout_algorithm.cc:2889 | 低 | L | A | 已复核确认（B 称基本完整；但需定高 column wrap 才触发） |
| G38 | Grid 条目 auto margin：自然尺寸被截到 cell，溢出情形不对 | css-grid-2 §auto-margins | **部分**：`w = min(nat.W, in.W)`，layout_grid.go:380-392 | grid/grid_item.cc:64 | 低 | S | A | 部分成立（B 称完整；常规正空间正确） |
| G39 | Grid 条目百分比尺寸对“cell 减 margin”解析 | css-grid-2 §grid-item-sizing | **有偏差**：`s.pctWidth(s.WidthPct, in.W)`，in 已扣 margin，layout_grid.go:345-362；min/max 百分比是否解析未查 | constraint_space.h:185；grid/grid_layout_algorithm.cc:1025 | 低 | M | A | 部分成立 |
| G40 | 负索引越过显式网格起点 → 前置隐式轨道 | css-grid-2 §line-placement、§implicit-grids | **有偏差**：`n = max(last+1+n, 1)`，htmlcss/grid.go:545-553 | grid/grid_line_resolver.cc:780、883；grid/grid_data.h:60 | 低 | M | A+B | 已复核确认（A 高 / B 低，裁定低） |
| G41 | 命名线：`span <name>`；不存在的名字应回退到隐式线 | css-grid-2 §line-placement、§named-lines | **部分**：`spanOf` 只解析数字，htmlcss/grid.go:603-608；`resolveGridLine` 找不到名字返回失败（540-583） | grid/grid_line_resolver.cc:500、604-698、789-821 | 低 | M | A+B | 已复核确认（A 高 / B 低，裁定低） |
| G42 | `grid-*-start/end` longhand 固定在 shorthand 之后应用，不按声明顺序 | css-grid-2 §placement-shorthands | **有偏差**：htmlcss/grid.go:100-123 | shorthands_custom.cc:3822 | 低 | M | A | 已复核确认（A 高 → 低：需同元素多规则冲突） |
| G43 | `grid` 简写含 `auto-flow` 被跳过；reset 表不全 | css-grid-2 §grid-shorthand | htmlcss/shorthand.go:43-48、119-126（双方引用） | shorthands_custom.cc:3893 | 低 | S | A+B | 双方一致（A 高 / B 低，裁定低：依赖 G19） |
| G44 | `grid-template-areas` 非矩形/列数不等未判无效 | css-grid-2 §grid-template-areas-property | 取外接矩形，htmlcss/grid.go:188-226（双方引用） | ../css/properties/css_parsing_utils.cc:7380 | 低 | S | A+B | 未复核 |
| G45 | `visibility: collapse` 的 flex strut | css-flexbox-1 #algo-visibility | 缺失（collapse 与 hidden 同） | 未核实 | 低 | M | A+B | 双方一致 |
| G46 | `-webkit-box` 遗留 flex | css-flexbox-1 §webkit-aliases | 缺失：isFlexDisplay 只认 flex/inline-flex（compute.go:2568） | flex/flex_layout_algorithm.cc:432-435 | 低 | M | B | 未复核 |
| G47 | `flex-grow` 接受负数等值域检查 | css-flexbox-1 §flex-components | parseFloat 无非负检查，compute.go:1672-1676 | longhands_custom.cc:4428 | 低 | S | A | 未复核 |
| G48 | gap 负值、`normal`、legacy 别名竞争顺序 | css-gaps-1 §column-row-gap、§gap-legacy | 固定顺序覆盖，htmlcss/grid.go:420-441 | grid/grid_track_sizing_algorithm.cc:162 | 低 | M | A | 未复核（代码顺序已见，未验证 cascade 是否先规范化别名） |
| G49 | 过大网格：occupancy 仍按 nCols*nRows 分配 | css-grid-2 §overlarge-grids | 有 10000 轨上限（layout_grid.go:187） | grid/grid_placement.cc:67 | 低 | M | A | 未复核（B 称完整，分歧仅资源层面） |
| G50 | 匿名 flex/grid 条目（文本 run、纯空白） | css-flexbox-1 §flex-items；css-grid-2 §grid-items | **部分**：相邻文本合并、纯空白丢弃，htmlcss/el.go:4030-4093；未发现具体错误组合 | flex/flex_child_iterator.cc:18 | 低 | M | A | 部分成立（A 高 → 低：无具体缺陷证据） |

## 3. 分歧裁决

| # | 议题 | A | B | 代码/参照显示 | 裁决 |
|---|---|---|---|---|---|
| D1 | flex hypothetical main size | 有偏差（max 覆盖 min） | 完整 | layout_flex.go:346-353 先 `basis<minMain` 再 `basis>maxMain`，min>max 时 max 胜 | 部分成立：一般情况正确，冲突情况错，低（G36） |
| D2 | 块级 `justify-self` | 缺失，Blink 有实现 | N/A，Chrome 不实现（未核实） | block_layout_algorithm.cc:217-250 `WebkitTextAlignAndJustifySelfOffset` 与 3400-3415 `SetInlineAutoBehavior(kFitContent)`，无特性门控 | A 正确，B 否定；影响低（G35） |
| D3 | column-wrap intrinsic cross | 有偏差 | 基本完整 | layout_maxcontent.go:130-144 column 只取最宽 | A 正确，但触发面窄，低（G37） |
| D4 | 不定高度 column flex | 部分（启发式），高 | 基本完整 | layout_flex.go:1100-1120 用 contentSum 修正；golden 通过 | 部分成立，中：常见情况正确，定义性来自启发式而非 definite 传递（G26） |
| D5 | Grid 条目 auto margin | 部分 | 完整 | layout_grid.go:380-392 截到 cell | 部分成立，低（G38） |
| D6 | 过大网格 | 部分 | 完整 | 上限存在；资源复杂度未测 | 未复核，低（G49） |
| D7 | wrap 超宽条目截断 | 高 | 低 | layout_flex.go:883-886 确实截断 | 中（G15） |
| D8 | wrap 交叉轴 auto margin | 高 | 低 | applyWrap 不读 autoCross | 中，与主轴合并（G14） |
| D9 | 百分比 gap | 高 | 低 | htmlcss/grid.go:405-442 全部 pctRef=0 | 中（G16） |
| D10 | 负索引前置轨道 | 高 / L | 低 / M | grid.go:551-553 clamp 到 1 | 低 / M（G40） |
| D11 | 命名线 fallback / named span | 高 / L | 低 / S | grid.go:540-608 | 低 / M（G41） |
| D12 | `grid` 简写 auto-flow | 高 | 低 | 依赖尚不存在的 grid-auto-flow | 低（G43） |
| D13 | reverse / wrap-reverse | 高 / L | 中 / M；wrap-reverse 低 | compute.go:1652、1665 | 合并为中 / M（G22） |
| D14 | `order` | 完整（限布局排序） | 部分 | 两者描述不同侧面：布局排序完整，基线与 Grid 不读 order | 不矛盾，按 G20 记录 |
| D15 | WPT 计数 | 按全部文件/页面（含 reference、support） | 排除 support/reference/`-ref.` 的测试文件 | 合并时重数（见 §5），B 的口径与重数一致 | 用重数结果；A 的“全部文件”不能作分母 |

共裁决 15 处分歧。

## 4. 结构性问题

1. **零值哨兵承担语义（A 3.1 / B 3.1）**：`Basis==0`、`Shrink==0`、`explicitCross==0`、`MaxWidth==0` 都兼作“未设置”，于是有 `0.001` 哨兵（layout_flex.go:238-240）、`NoShrink` 旁路字段，以及 apply.go:622-665 与 el.go:3605-3630 两份映射（B）。Blink 的 `FlexItem` 从 `Length` 构造，分开保存 content base、hypothetical、min/max、border/padding 和 `is_used_flex_basis_indefinite`（flex/flex_item.h:24-137）；`Length` 本身区分 auto / fixed(0) / percent，零值不会歧义。建议：CSS 路径输入 `LengthOrAuto` + 显式 Kind，由 htmlcss 一次填好；原生 Grow/Shrink/Basis API 作为适配层保留。
2. **Measure(avail Size) 不携带约束种类（A 3.2 / B 3.2）**：可用空间、min/max-content 探测、definite 与否都靠数值或全局计数 `pctIndefinite`（layout.go:203-247），高度 definiteness 甚至在 `interpret()` 提前推断。Blink 每次测量构造 ConstraintSpace（available、percentage resolution、AutoSizeBehavior、fixed、initial-indefinite），intrinsic 另走 `ComputeMinMaxSizes`（flex/flex_layout_algorithm.cc:693-799；constraint_space.h:181、443）。建议引入内部 `MeasureContext`，逐步包住 widget Measure。
3. **Flex 多条修补路径（A 3.3 / B 3.3）**：常规 grow/shrink、`resolveClampedBases`、wrap 放置、Measure 的 mainAvail 改写、`flexRowBaseline` 再测量。Blink 用一个 LineFlexer（flex/line_flexer.cc:11-180）同时服务布局与 intrinsic sizing（flex_layout_algorithm.cc:2926-2931），一处修好处处生效。
4. **对齐值在解析阶段降级（A 3.7 / B 3.4）**：`parseAlign` 默认 stretch（compute.go:2739-2751）。Blink 在 ComputedStyle 保存 `StyleSelfAlignmentData{position, overflow, position_type}` 与 content 版本（style/style_self_alignment_data.h:13-45），由各布局 resolve（flex_layout_algorithm.cc:223-347；grid/grid_item.cc:301）。建议共享 `AlignValue` 类型，不认识的值使声明无效而非回落。
5. **Grid 无 placement/track 中间表示（A 3.4、3.5 / B 3.5）**：`GridTrack` 三分类 + 修饰无法表达两个 sizing function；`GridItem` 表达不了 locked-row、负线、dense、column flow；placement 在 Measure、Apply、intrinsic 中各算一遍（G18 即此类）。Blink：`GridPlacementData` / `GridItemData` / `GridSizingTrackCollection`（GridSet 带 base_size、growth_limit、fit-content limit），五阶段 `GridTrackSizingAlgorithm`（grid/grid_data.h:20-66；grid/grid_track_collection.h:397-433）。subgrid 与基线都叠在这层之上。
6. **基线、静态位置是事后推算而非布局输出（A 3.5 / B 3.6、3.7）**：Layout 接口无返回值，`flexRowBaseline` 重新测量；`recordStaticPositions` 对 flex/grid 取内容盒起点。Blink 在 fragment 中向上传递基线（flex_layout_algorithm.cc:2784），绝对定位交给各算法（flex 517；grid 2362/2501）。建议 Layout 返回结果对象（基线集合、`StaticPosition(child)`、`ContainingRect(child)`）。
7. **subgrid 不能靠复制父轨数值（A 3.6）**：需要共享轴、贡献、gap、baseline 的 sizing tree（grid_sizing_tree.cc；grid_layout_algorithm.cc:1183-1332），前提是第 5 条。

## 5. WPT

合并时重数（`wpt/css` 下 `*.html|htm|xht|xhtml|svg`，排除 `support/`、`resources/`、`reference(s)/` 目录与 `-ref.`/`-ref-` 文件；testharness=含 `testharness.js`；reftest=含 `rel=match|mismatch`；checkLayout=含 `checkLayout|check-layout-th`，是 testharness 子集）：

| 目录 | 测试 | testharness | reftest | checkLayout |
|---|---:|---:|---:|---:|
| css-flexbox | 1474 | 385 | 1024 | 232 |
| css-flexbox/abspos | 70 | 38 | 32 | 37 |
| css-flexbox/alignment | 39 | 31 | 8 | 31 |
| css-flexbox/parsing | 27 | 27 | 0 | 0 |
| css-grid（含 grid-lanes） | 2588 | 768 | 1768 | 567 |
| css-grid/placement | 41 | 24 | 17 | 24 |
| css-grid/implicit-grids | 9 | 6 | 3 | 6 |
| css-grid/layout-algorithm | 106 | 60 | 42 | 48 |
| css-grid/grid-definition | 98 | 51 | 42 | 29 |
| css-grid/grid-items | 240 | 50 | 189 | 46 |
| css-grid/grid-model | 77 | 22 | 55 | 19 |
| css-grid/alignment | 454 | 287 | 167 | 282 |
| css-grid/abspos | 219 | 58 | 153 | 58 |
| css-grid/subgrid | 142 | 26 | 102 | 18 |
| css-grid/parsing | 61 | 60 | 0 | 0 |
| css-grid/grid-lanes（Grid 3，仅跟踪） | 1046 | 99 | 937 | 36 |
| css-align | 307 | 242 | 64 | 107 |
| css-align/blocks | 58 | 37 | 21 | 34 |
| css-align/parsing | 50 | 50 | 0 | 0 |
| css-gaps（含 gap decorations，非本模块分母） | 650 | 77 | 552 | 0 |
| css-sizing | 791 | 214 | 569 | 97 |

A 报告中的“全部文件/页面”数（如 css-flexbox 2080/2021、css-grid/abspos 342）含 reference 与 support，不是测试数。

最便宜的入口（两份报告一致）：
1. **checkLayout 适配器**：期望几何写在 `data-expected-width/height/offset-x/offset-y`，无需 Chrome 录制。在 htmlcss/dom_layout_test.go 的 golden harness 旁加一个读取这些属性的变体（按 offsetParent 计算 offset，像 GoRegular 一样注册 `wpt/fonts/Ahem.ttf`，忽略 `<script>`）。首批：flexbox 232（B：其中 221 不依赖 Ahem）、grid 非 lanes 约 531、css-align 107。
2. **定点算法回归**：`css-flexbox/total-min-max-violation-zero.html`（§9.7 统一 loop）、`css-flexbox/flex-shrink-005.html`、`css-grid/layout-algorithm/grid-find-fr-size-restart-algorithm.html`、`css-grid/placement/grid-negative-line-placement-001.html`、`css-grid/placement/grid-auto-flow-sparse-001.html`、`css-grid/subgrid/auto-track-sizing-001.html`（A 列出）。
3. **parsing 类**（27/61/50）需要 JS `getComputedStyle`，q-browser JS 层能否跑 testharness.js 未核实。
4. **reftest** 需像素比较，成本中到高；只挑 Ahem 方块类。
5. 继续补手写 fixture + Chrome 录制 golden（testdata/layout 131 对 HTML/JSON，其中 flex/grid/align/gap 相关约 30 对）。

## 6. 合并后的重做顺序

每步通用验收：`TestDOMLayout` 现有 golden 无回退、allowlist 不新增、1px 容差不放宽；WPT 原始测试、移植几何检查、golden 分开计数。

0. **建测试基线**（A0 + B §4.1）：实现 checkLayout 适配器，跑出 flexbox/grid/align 各目录当前通过数并入库。验收：基线数字可复现；适配器自身用 3 个已知通过的 WPT 自测。
1. **对齐值模型 + `place-*`**（B1 + A1 的对齐部分；G1、G8、G13 解析侧）：`AlignValue{Pos, Overflow, Baseline}` / `ContentAlign{Pos, Distribution, Overflow}`，不认识的值使声明无效。验收：css-align/parsing 可运行部分全过；新 golden `place-items:center`、`safe center` 溢出与 Chrome 一致。
2. **Grid 快速项**（B2；G2、G3、G17、G18）：GridLayout 增加 JustifyContent，列方向 stretch auto，仅真 auto 轨道可拉伸，fr 和<1，MinContentWidth 先放置。验收：`auto auto` 模板 + 四种 justify-content golden；css-grid/alignment checkLayout 通过数较基线上升。
3. **Grid placement 重建**（A4 + B3；G4、G19、G20、G40-G43）：GridItem 改为 `{ColStart, ColEnd, RowStart, RowEnd}` 可选线 AST，GridLayout 自行按 §8.5 四步放置，支持 column/dense、order、负线前置轨道、named span、声明顺序。验收：css-grid/placement 41/41、implicit-grids 9/9；`grid-row:1/-1` 侧栏与 dense 图库 golden。
4. **Flex 输入去零值**（A1 尺寸部分 + B4；G5、G25、G36）：typed basis/cross/min/max，合并 apply.go 与 el.go 两份映射。验收：`flex:0 1 0px`、`flex:0`、`height:0` stretch、`max-height:0`、content-box 固定 basis 五个 golden 与 Chrome 一致；css-flexbox/parsing 27/27。
5. **统一 Flex line solver**（A2 + B5；G6、G7、G11 的 flex 部分、G23）：引入最小 `MeasureContext`（至少 MaxContent/MinContent 显式入口），basis=content 取 max-content；删除 `resolveClampedBases` 分叉，Measure 复用同一求解器。验收：`total-min-max-violation-zero.html`、`flex-shrink-005.html` 2/2；factor sum<1 shrink、min>max、超长双文本条目 golden；css-flexbox checkLayout 通过数达到 232 的大多数。
6. **wrap / reverse / 溢出对齐**（A3 + B6；G13 布局侧、G14、G15、G16、G22、G24）：wrap 与 nowrap 共用放置，删除截断，auto margins、reverse、负自由空间 unsafe、百分比 gap、auto-min 主轴判定。验收：css-flexbox/alignment 39/39；wrap Measure/Apply 结果一致；reverse 类 checkLayout 通过。
7. **布局输出：基线与静态位置**（B7 + A3/A6 部分；G9、G21、G27、G31）：Layout 返回基线集合、StaticPosition、ContainingRect。验收：css-flexbox/abspos 70/70（checkLayout 37 先行）、css-grid/abspos checkLayout 58；`align-items: baseline` 导航栏 golden。
8. **Grid track sizing 重建**（A5 + B8；G10、G28、G29、G30、G33、G34、G39）：track definition + runtime GridSet（base/growth limit/fit-content limit），五阶段算法，Measure 与 Apply 共用。验收：layout-algorithm 106、grid-definition 98、grid-items 240 中 checkLayout 部分全过；跨列 auto、`1fr 1fr` 不定高、fit-content minimum 数值断言。
9. **subgrid**（A7 + B9；G12）：基于第 8 步的 sizing tree。验收：css-grid/subgrid checkLayout 18/18，`auto-track-sizing-001.html` 必含。
10. **块级对齐与长尾**（A6 部分 + B10；G32、G35、G45、G46、G37）：块 `align-content`、`justify-self`、`visibility:collapse`、`-webkit-box`。验收：css-align/blocks checkLayout 34 通过。grid-lanes 仅跟踪。

## 7. 被否定或降级的结论（勿重报）

- **否定**（B）：“块容器 `justify-self`/`justify-items` 为 N/A，Chrome 不实现”——Blink block_layout_algorithm.cc:217-250、3400-3415 无门控实现。
- **否定**（B）：“column-wrap 的内在交叉尺寸基本完整”——column 只取最宽子项（layout_maxcontent.go:130-144）。
- **降级**（B）：“hypothetical main size 完整”→ 部分（min>max 冲突错）；“Grid 条目 auto margin 完整”→ 部分；“过大网格完整”→ 未复核。
- **降级**（A）：匿名 flex/grid 条目 高 → 低（无具体缺陷证据）；固定 basis content-box 高 → 中；无模板时 1fr 列 高 → 中；负索引、命名线 fallback、`grid` 简写 auto-flow、longhand 顺序 高 → 低；wrap 截断、wrap auto margin、百分比 gap、abspos 静态位置、reverse 高 → 中。
- **降级**（B）：wrap-reverse 低、wrap 交叉 auto margin 低、百分比 gap 低 → 中（因与相应高频场景合并/实测代码确认）。
- **不得重报为“仍缺失”**：`flex: 1 1 0px; width: 100%` 的零 basis 已有保护（layout_flex.go:256-262）；Grid longhands、named lines、显式范围内负索引已实现（COVERAGE.md 相关描述过时）；wrap flex 已逐行 grow/shrink。
- **WPT 口径**：A 的“全部文件/页面”计数含 reference/support，不能用作通过率分母；以 §5 重数为准。
