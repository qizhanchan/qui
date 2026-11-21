# Module 4 审计报告：Flexbox、Grid 与 Box Alignment

## 1. 现状概述

**结论：Flex 可以保留外围接入层，但应统一重建尺寸求解流程；Grid 需要重建 track 数据模型和 sizing algorithm；Alignment 需要独立的共享语义层。** 当前实现已有不少有效能力，但关键规范输入在进入算法前被合并，后续再补分支难以覆盖整类问题。主要证据是：

- `Basis == 0` 同时表示未设置和明确的零 basis，是否使用内容尺寸还取决于 `Grow`；`auto` 与 `content` 共用一个布尔值。见 `layout_flex.go:228`、`layout_flex.go:256`、`layout_flex.go:328`、`htmlcss/compute.go:1692`。Blink 分别保存 base、hypothetical size 和 basis 是否 indefinite，见 `flex/flex_item.h:24`、`:104`、`:129`（BSD）。规范：Flex `#line-sizing`、`#definite-sizes`。
- Flex 的完整 violation loop 仅在 `CSSSizing && maxClamped` 时进入；其余情况走另一套 grow/shrink 分支。见 `layout_flex.go:563`、`:578`、`:653`、`layout_flex_constraints.go:8`。Blink 每行统一交给 `LineFlexer`，见 `flex/flex_layout_algorithm.cc:1523`、`flex/line_flexer.cc:26`（BSD）。规范：Flex `#resolve-flexible-lengths`。
- Grid 将 `auto`、`min-content`、`max-content` 全部解析成 `GridAuto`，无法保留不同的 min/max sizing functions。见 `htmlcss/grid.go:353`、`layout_grid.go:14`。Blink 的 `GridSet` 分别保存 track definition、base size、growth limit、fit-content limit，见 `grid/grid_track_collection.h:397`（BSD）。规范：Grid `#track-sizes`、`#algo-track-sizing`。
- Alignment 的枚举只有 start、center、end、stretch，没有 baseline、overflow safety、logical/self position。见 `layout.go:30`、`:47`、`:61`。Blink 分开保存 position、legacy 类型和 overflow，见 `../style/style_self_alignment_data.h:13`（BSD）。规范：Align `#alignment-values`、`#baseline-values`、`#overflow-values`。

### 阅读范围与记法

已先阅读 `CLAUDE.md`，其分层约定见 `CLAUDE.md:88`，Flex 默认语义见 `CLAUDE.md:179`；尺寸零值约定的明确实现见 `style.go:67`、`layout.go:113`。

本次读取的 qui HEAD 为 `f2eb263`，Chromium HEAD 为 `24c111ff23b52`。规范按用户提供的本地固定版本读取，规范仓库提交哈希未独立核验。

以下路径约定用于压缩表格，均可直接展开：

- qui 路径相对于 `/opt/go_work/src/github.com/qizhanchan/qui/`。
- Blink 布局路径相对于 `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/layout/`；`../style/`、`../css/` 相对于该目录展开。
- **Flex**：`/opt/cpp_work/specs/csswg-drafts/css-flexbox-1/Overview.bs`
- **Grid**：`/opt/cpp_work/specs/csswg-drafts/css-grid-2/Overview.bs`
- **Align**：`/opt/cpp_work/specs/csswg-drafts/css-align-3/Overview.bs`
- **Sizing**：`/opt/cpp_work/specs/csswg-drafts/css-sizing-3/Overview.bs`
- **Gaps**：`/opt/cpp_work/specs/csswg-drafts/css-gaps-1/Overview.bs`
- **Grid3**：`/opt/cpp_work/specs/csswg-drafts/css-grid-3/Overview.bs`

所有下文引用的 **Blink 实现文件**均已打开文件头，标为 BSD；没有将旧 WebKit 文件默认为 BSD。建议仅采用规范、数据模型和算法设计，不逐行翻译 LGPL 实现。WPT 是第三方测试来源，不套用 Blink 实现文件的许可证标记。

影响等级是根据受影响布局模式作出的工程判断，未测量网站流行度。S/M/L 指局部修改、跨层修改、算法或数据模型重建，不是工期承诺。

### 当前执行链

`El` 是保留式元素 widget，见 `htmlcss/el.go:26`；`StyleEngine` 重算并重新应用样式，见 `htmlcss/engine_live.go:14`、`:1215`。`interpret()` 在变量和 CSS-wide keyword 处理后展开 shorthand，构造 `ComputedStyle`，见 `htmlcss/compute.go:985`、`:1005`。

Flex 通过 `chooseLayout()` 映射到 `qui.FlexLayout`，见 `htmlcss/apply.go:183`；Grid 通过 `gridLayout()` 和 `applyGridItem()` 映射，见 `htmlcss/el.go:2985`、`:3133`。容器把 content box 传给布局引擎，随后统一放置绝对定位后代，见 `widget_container.go:483`。

q-browser 启动时启用 `SetWebCompat(true)`，见 `/opt/go_work/src/github.com/qizhanchan/q-browser/internal/browser/init.go:12`、`:20`。因此本报告把 web-compat 路径作为浏览器行为的主要审计对象。

### 对覆盖声明的核对

`htmlcss/COVERAGE.md:141`—`:145` 的勾选不能视为规范完整：

- Grid longhands、named lines、负索引已经有实现，覆盖文档关于仅支持 shorthand 的说明已过时。实际代码见 `htmlcss/grid.go:106`、`:460`、`:540`。
- `justify-items`、`justify-self` 已有基础接入，不能继续笼统归为完全缺失；见 `htmlcss/compute.go:1661`、`:1682`、`layout_grid.go:350`。`place-*` 仍未展开，见 `htmlcss/shorthand.go:13`。
- wrap Flex 实际会逐行 grow/shrink，见 `layout_flex.go:811`；同文件 `:160`、`:795` 的注释仍声称不伸缩。
- `align-content` 的基础分布已经实现，但不能据此覆盖负空间、baseline、safe/unsafe 等行为；详见下表。对应规范为 Flex `#cross-alignment`、Align `#align-justify-content`。

## 2. 差距表

### 2.1 Flexbox：§9 全步骤及尺寸求解

| 特性 | 规范出处（文件 § heading） | 现状 + qui path:line | Blink 实现 path:line（许可证） | 真实网站影响 | 改动量 |
|---|---|---|---|---|---|
| §9 步骤1：匿名 Flex item、空白文本 | Flex `#box-manip`、`#flex-items` | **部分**：合并相邻文本并丢弃纯空白 run；text-only 容器保留匿名 item。`htmlcss/el.go:4033`、`:4084`、`:3375`；所有混合内容组合未核实 | 布局读取生成后的 child boxes：`flex/flex_child_iterator.cc:18`（BSD）；匿名 box 生成端未核实 | 高 | M |
| 步骤2：确定 available main/cross space | Flex `#line-sizing`；Sizing `#terms` | **部分**：只有数值 `Size/Rect`；非正 available 表示无约束，无法明确表达 definite zero、infinity、min/max-content constraint。`layout.go:8`、`layout_flex.go:428`、`:1083` | 独立 available、percentage resolution、fixed/indefinite 标志：`constraint_space.h:181`、`:443`（BSD） | 高 | L |
| 步骤3A：definite flex basis | Flex `#line-sizing` | **有偏差**：正 basis 可表达；明确 `0px` 依赖 Grow 判断。`Grow == 0` 时零 basis 会回落到 natural size。`layout_flex.go:256`、`:328` | 按 `Length` 解析 basis，再单独保存 base：`flex/flex_layout_algorithm.cc:972`、`:1038`、`:1061`（BSD） | 高 | M |
| `auto` 与 `content` basis 的区别 | Flex `#flex-basis-property`、`#line-sizing` | **有偏差**：二者均设置 `FlexBasisAuto=true`，不能表达 content 应忽略 preferred main size 的区别。`htmlcss/compute.go:1693`、`layout_flex.go:251` | `auto` 才回退到 width/height：`flex/flex_layout_algorithm.cc:981`、`:1029`（BSD） | 高 | M |
| 步骤3B：content basis + aspect ratio + definite cross size | Flex `#line-sizing` | **部分**：依赖通用 Measure，没有独立对应分支。`layout_flex.go:220`、`:328` | replaced、aspect ratio、transferred constraints 分别处理：`flex/flex_layout_algorithm.cc:919`、`:927`、`:956`（BSD） | 高 | L |
| 步骤3C/D/E：intrinsic constraint、无限 available、orthogonal flow、fit-content cross size | Flex `#line-sizing` | **部分**：row content basis 有 intrinsic probe，column 有 ShrinkToFit；没有完整约束种类与轴映射。`layout_flex.go:221`、`:751`；`layout.go:20` | 按 child writing mode 和测量阶段构造 space：`flex/flex_layout_algorithm.cc:693`、`:799`、`:867`（BSD） | 高 | L |
| base 计算忽略 min/max | Flex `#line-sizing` | **有偏差**：初始 natural size 已经 `measureWithConstraints()`；只有部分 row/max 情况恢复 max-content base。`layout_flex.go:218`、`:224`、`:337` | base 与 min/max 独立计算，hypothetical 才 clamp：`flex/flex_item.h:46`、`flex/flex_layout_algorithm.cc:1174`（BSD） | 高 | L |
| basis 的 content-box / border-box 输入 | Flex `#flex-basis-property`、`#line-sizing`；Sizing `#box-sizing` | **有偏差**：固定 basis 直接传入 `st.Basis`；百分比 basis 才加 content-box extra。`htmlcss/apply.go:635`、`:639`；布局将 basis 当外部尺寸，`layout_flex.go:355` | 单独保存 content base 与 border/padding：`flex/flex_item.h:104`、`:112`（BSD） | 高 | M |
| hypothetical main size，min 优先于 max | Flex `#line-sizing`；Sizing `#sizing-properties` | **有偏差**：常规路径先 min 后 max，冲突时 max 覆盖 min；专用 loop 又采用 min 优先。`layout_flex.go:348`、`:708`；`layout_flex_constraints.go:70` | 统一 `ClampSizeToMinAndMax`：`flex/flex_item.h:47`、`flex/line_flexer.cc:160`（BSD） | 高 | M |
| 步骤4：容器 main size | Flex `#line-sizing` | **部分**：由外围 Measure/Layout 提供；column Measure 用 contentSum 修正 offered height，未完整表示 definite/indefinite。`layout_flex.go:1077`、`:1100` | column main extent 显式结合 intrinsic、block size、max size：`flex/flex_layout_algorithm.cc:348`（BSD） | 高 | L |
| 步骤5：按 outer hypothetical size 收集行 | Flex `#main-sizing` | **部分**：`packLines()` 基本使用含 margin、clamp 后 basis；超宽首项能独占一行，但后续会被强制截断。`layout_flex.go:768`、`:883` | 按 hypothetical margin-box 收行：`flex/flex_line_breaker.cc:264`（BSD） | 高 | M |
| 步骤6：每行独立解析 flexible lengths | Flex `#main-sizing`、`#resolve-flexible-lengths` | **部分**：nowrap、wrap 都调用 resolver；wrap 放置时再次 clamp，破坏已求解结果。`layout_flex.go:440`、`:820`、`:881` | 每行统一运行 LineFlexer，最终使用 flexed size：`flex/flex_layout_algorithm.cc:1520`、`:1912`（BSD） | 高 | M |
| §9.7 步骤1：用 hypothetical sum 选择 grow/shrink | Flex `#resolve-flexible-lengths` | **部分**：两条路径均有对应判断，但后续使用的 base 和冻结规则不同。`layout_flex.go:571`；`layout_flex_constraints.go:10` | 统一 mode：`flex/line_flexer.cc:11`（BSD） | 高 | M |
| §9.7 步骤2–3：target 初始化、冻结 inflexible items | Flex `#resolve-flexible-lengths` | **部分**：专用路径保留 base/hypothetical 比较；常规路径没有同一套初始冻结。`layout_flex_constraints.go:19`；`layout_flex.go:587`、`:658` | `FreezeItems()` 统一处理 factor=0 和 base/hypothetical 关系：`flex/line_flexer.cc:26`（BSD） | 高 | M |
| §9.7 步骤4：initial free space | Flex `#resolve-flexible-lengths` | **部分**：专用路径区分 frozen target 与 unfrozen base；常规 shrink 从 clamped basisSum 出发。`layout_flex_constraints.go:33`；`layout_flex.go:571` | `flex/line_flexer.cc:45`、`:85`（BSD） | 高 | M |
| §9.7 步骤5b：flex-factor sum < 1 | Flex `#resolve-flexible-lengths` | **有偏差**：grow 和专用 loop 有处理；常规 shrink 没有。`layout_flex.go:610`、`:653`；`layout_flex_constraints.go:57` | grow/shrink 共用 fractional free-space 限制：`flex/line_flexer.cc:90`（BSD） | 高 | M |
| §9.7 步骤5c：scaled shrink factor | Flex `#resolve-flexible-lengths` | **有偏差**：常规 `shrinkBase` 从 clamp 后 basis 得到，规范要求 inner flex base。`layout_flex.go:346`、`:359`、`:667` | 使用原始 `base_content_size`：`flex/line_flexer.cc:79`（BSD） | 高 | M |
| §9.7 步骤5d/e：min/max violation 总和、冻结、重分配 | Flex `#resolve-flexible-lengths` | **部分**：专用路径已有 violation 总和；仅由 maxClamped 触发。常规路径分别冻结 min 或 max，不能替代通用 loop。`layout_flex.go:563`、`:615`、`:674`；`layout_flex_constraints.go:60` | `flex/line_flexer.cc:140`、`:165`、`:173`（BSD） | 高 | M |
| §9.7 步骤6：最终 used main size | Flex `#resolve-flexible-lengths` | **有偏差**：wrap 把求解后大于 mainAvail 的 item 强制缩小，包括 NoShrink/min-size 产生的合法 overflow。`layout_flex.go:881` | 最终 child space 使用 `FlexedBorderBoxSize()`：`flex/flex_layout_algorithm.cc:1912`（BSD） | 高 | S |
| 步骤7：hypothetical cross size | Flex `#cross-sizing` | **部分**：主尺寸确定后重新 Measure；column auto width 有 ShrinkToFit 特判。`layout_flex.go:724`、`:751` | 测量与最终布局分别构造 constraint space：`flex/flex_layout_algorithm.cc:720`、`:1553`（BSD） | 高 | L |
| 步骤8：line cross size，含 baseline ascent/descent | Flex `#cross-sizing` | **部分**：wrap 只取最大 natural cross size，缺 baseline 两侧距离聚合。`layout_flex.go:825` | 分 major/minor baseline 汇总 ascent/descent：`flex/flex_layout_algorithm.cc:1591`（BSD） | 高 | L |
| 步骤9：`align-content:stretch` 扩大行 | Flex `#cross-sizing` | **部分**：对正 free space 等量扩行；只有数值 crossAvail，没有 definite 判据。`layout_flex.go:838` | line cross size 和最终 content distribution 分阶段处理：`flex/flex_layout_algorithm.cc:1624`、`:1783`（BSD） | 中 | M |
| 步骤10：`visibility:collapse` strut、重启布局 | Flex `#cross-sizing`、`#visibility-collapse` | **缺失**：collapse 与 hidden 同样保留布局空间，没有 strut/restart。`htmlcss/compute.go:1158`；`layout_flex.go:805` | **未核实**：已读 Flex 算法未找到对应 strut 流程；不能据此声称 Chromium 完整实现该规范步骤 | 中 | L |
| 步骤11：used cross size、stretch 后重新布局百分比后代 | Flex `#cross-sizing`、`#definite-sizes` | **部分**：stretch 尊重正 explicitCross 和 min/max；零 cross size 被当 auto，definiteness 主要提前在 computed style 阶段推断。`layout_flex.go:970`、`:999`；`htmlcss/compute.go:1722` | 最终 line cross size、fixed size、auto behavior 随 space 传递：`flex/flex_layout_algorithm.cc:769`、`:789`、`:1912`（BSD） | 高 | L |
| 步骤12：main-axis auto margins 优先于 justify | Flex `#main-alignment`、`#auto-margins` | **部分**：nowrap 吸收正 free space；wrap 放置没有使用 auto-margin 标志。`layout_flex.go:468`；`:892`—`:917` | 每行统计并分配 main auto margins：`flex/flex_layout_algorithm.cc:1534`、`:1992`（BSD） | 高 | M |
| 步骤13：cross-axis auto margins | Flex `#cross-alignment` | **部分**：nowrap 有自然尺寸、正空间分配；wrap 没有调用 `autoCrossPlace()`。`layout_flex.go:499`、`:526`、`:897` | 按行处理 cross auto margins：`flex/flex_layout_algorithm.cc:1969`（BSD） | 高 | M |
| 步骤14：cross-axis self alignment | Flex `#cross-alignment`；Align `#align-self-property` | **部分**：支持 start/center/end/stretch；缺 baseline、safe/unsafe、self-start/end。`layout_flex.go:970`、`layout.go:63` | `flex/flex_layout_algorithm.cc:274`、`:2001`（BSD） | 高 | L |
| 步骤15：容器 used cross size | Flex `#cross-alignment` | **部分**：Measure 使用 cross max 或各行 cross sum；缺 baseline 和完整约束语义。`layout_flex.go:1040`、`:1127` | line cross size 纳入 baseline，再生成最终布局：`flex/flex_layout_algorithm.cc:1591`、`:1627`（BSD） | 高 | L |
| 步骤16：`align-content` 对齐行 | Flex `#cross-alignment`；Align `#distribution-flex` | **部分**：正 free space 的常见分布已实现；负空间一律 start，center/end 行为不符。`layout_flex.go:847` | 区分 positional、distribution fallback、safe overflow：`flex/flex_layout_algorithm.cc:1668`（BSD） | 中 | M |

### 2.2 Flexbox：自动最小尺寸、intrinsic sizing 与其他必需行为

| 特性 | 规范出处（文件 § heading） | 现状 + qui path:line | Blink 实现 path:line（许可证） | 真实网站影响 | 改动量 |
|---|---|---|---|---|---|
| §4.5 自动最小尺寸的 overflow 条件 | Flex `#min-size-auto` | **有偏差**：统一排除 `OverflowScroll` 和 `OverflowClip`，没有在此按 main axis 的 computed overflow 分类；clip 不应简单等同 scrollable。`htmlcss/apply.go:591` | 按 main axis 检查 scrollable computed overflow：`flex/flex_layout_algorithm.cc:431`（BSD） | 高 | M |
| §4.5 specified/content/transferred suggestion，replaced 区别 | Flex `#min-size-auto` | **部分**：row 使用 ContentMinWidth、column 使用 nat.H，再以 preferred size 封顶；没有完整的 replaced/non-replaced 与 transferred suggestion 分支。`layout_flex.go:308` | `flex/flex_layout_algorithm.cc:1064`、`:1146`、`:1151`（BSD） | 高 | L |
| §9.9 单行/多行 intrinsic main size | Flex `#intrinsic-main-sizes-compat`、`#intrinsic-main-sizes-multiline` | **部分**：row sum、wrap max 的骨架存在，但没有完整 contribution 规则。`layout_mincontent.go:123`、`layout_maxcontent.go:130` | 复用 item 构造，再处理 contribution：`flex/flex_layout_algorithm.cc:2924`、`:2993`、`:3034`（BSD） | 高 | L |
| intrinsic item contribution 的 basis/grow/shrink 限制 | Flex `#intrinsic-item-contributions` | **缺失**：当前 intrinsic 汇总只读取子项 min/max-content 和 margins，不按不增长/不收缩的 basis 限制贡献。`layout_mincontent.go:125`、`layout_maxcontent.go:132` | `flex/flex_layout_algorithm.cc:2993`、`:3012`（BSD） | 高 | M |
| column-wrap intrinsic cross size | Flex `#intrinsic-cross-sizes` | **有偏差**：`MaxContentWidth()` 对所有 column 取最大子宽，未按 column-wrap 算法累加各列。`layout_maxcontent.go:130` | 专用 column-wrap intrinsic 阶段：`flex/flex_layout_algorithm.cc:2889`（BSD） | 中 | L |
| 百分比 basis、item sizes 与 post-flex definiteness | Flex `#flex-basis-property`、`#definite-sizes`；Sizing `#cyclic-percentage-contribution` | **部分**：有百分比 basis 和宽度 intrinsic probe；column basis 使用 `widthPctDefinite()`，height percentages 会在布局前删除，无法完整表达 post-flex definite。`layout_flex.go:229`；`layout.go:233`；`htmlcss/compute.go:1733` | available 与 percentage base 分离，并保存 initial indefinite：`flex/flex_layout_algorithm.cc:706`、`:740`、`:799`（BSD） | 高 | L |
| column Flex 的 indefinite height | Flex `#line-sizing`、`#definite-sizes` | **部分**：无显式高度时关闭 column wrap，Measure 用 contentSum 避免无条件 grow；属于静态启发式。`htmlcss/apply.go:191`；`layout_flex.go:1100` | `flex/flex_layout_algorithm.cc:348`、`:799`（BSD） | 高 | L |
| `order` 的布局顺序 | Flex `#order-property`、`#layout-algorithm` | **完整（限稳定布局排序）**：按 Order stable sort。`layout_flex.go:404`；绘制、命中顺序未核实 | `flex/flex_child_iterator.cc:26`（BSD） | 高 | S |
| row/column reverse、wrap-reverse、逻辑轴 | Flex `#flex-direction-property`、`#flex-wrap-property`；Align `#positional-values` | **有偏差**：direction 只检查是否含 column；wrap-reverse 仅转为 Wrap=true；布局 API 无 reverse 字段。`htmlcss/compute.go:1652`、`:1665`；`layout_flex.go:153` | 分开保存 reverse flags 和 writing mode：`flex/flex_layout_algorithm.cc:171`、`:337`、`:1660`、`:1908`（BSD） | 高 | L |
| absolutely positioned Flex children | Flex `#abspos-items` | **部分**：正确移出 in-flow；static position 固定在 content start，未按 sole flex item 的 justify/align 计算。`widget_container.go:368`、`:518` | 独立计算 main/cross static-position edges：`flex/flex_layout_algorithm.cc:517`、`:564`（BSD） | 高 | M |
| `flex` / `flex-flow` shorthand 与数值有效性 | Flex `#flex-property`、`#flex-components`、`#flex-flow-property` | **部分**：常见展开存在；grow 接受负数，`parseFloat` 本身无非负/有限性检查；无效 basis 也没有完整语法验证。`htmlcss/shorthand.go:20`、`:238`；`htmlcss/compute.go:1672`；`htmlcss/values.go:798` | grow parser 强制 nonnegative：`../css/properties/longhands/longhands_custom.cc:4428`（BSD）；完整 shorthand parser 本次未核实 | 中 | M |
| 明确 `max-*:0`、明确零 cross size | Sizing `#max-size-properties`；Flex `#line-sizing`、`#cross-sizing` | **有偏差**：Style 有 WidthSet/HeightSet，却无 Max*Set；apply 只传递正 max，Flex explicitCross 又用正数判断。`style.go:73`；`htmlcss/apply.go:604`；`layout_flex.go:999` | typed length、content/base 与 min/max 分离：`length_utils.cc:66`；`flex/flex_item.h:104`（BSD） | 高 | M |

**两个可以直接由代码推导的反例，尚未运行：**

1. 单个 item，basis=100、`flex-shrink:.2`、`min-width:0`，容器宽50：规范 §9.7 只应缩10，结果90；常规 shrink 路径会尝试缩至50。证据：`layout_flex.go:653`；Blink `flex/line_flexer.cc:90`（BSD）。
2. `flex:0 1 0px; width:100px; min-width:0`：明确零 basis 会因为 `Grow==0` 回落到 natural width。证据：`layout_flex.go:256`、`:328`；规范 Flex `#line-sizing`；Blink `flex/flex_layout_algorithm.cc:972`（BSD）。

用户列举的 `flex:1 1 0px; width:100%` 特定问题已有保护，见 `layout_flex.go:255`。不能把该修复误报为仍完全缺失，也不能据此认为零 basis 的表示问题已解决。

### 2.3 Grid 2：定义与 placement

| 特性 | 规范出处（文件 § heading） | 现状 + qui path:line | Blink 实现 path:line（许可证） | 真实网站影响 | 改动量 |
|---|---|---|---|---|---|
| 匿名 Grid items、移出绝对定位 item | Grid `#grid-items`、`#static-position` | **部分**：文本 run 有统一组装，绝对定位项由容器过滤；全部 mixed-content 组合未核实。`htmlcss/el.go:3375`、`:4033`；`widget_container.go:368` | `grid/grid_node.cc:75`（BSD）；匿名生成端未核实 | 高 | M |
| 未声明 template 时的 explicit/implicit grid | Grid `#explicit-grids`、`#implicit-grids`、`#auto-tracks` | **有偏差**：没有 columns 时制造一个或多个 `1fr` 列，首列未直接按 `grid-auto-columns` 初始化。`htmlcss/grid.go:20` | 分开读取 explicit/implicit track definitions：`grid/grid_placement.cc:83`；`grid/grid_track_collection.h:514`（BSD） | 高 | M |
| line-number placement、数字 spans、颠倒端点 | Grid `#line-placement`、`#grid-placement-errors` | **部分**：支持基础 start/end、span 和倒置端点；`auto / end` 在 shorthand 通用解析中不能完整反推 start。`htmlcss/grid.go:591`、`:616`、`:627` | 对两端 auto/span/definite 统一解析：`grid/grid_line_resolver.cc:834`（BSD） | 高 | M |
| `grid-*-start/end` longhands 与 shorthand cascade | Grid `#placement-shorthands`、`#line-placement` | **有偏差**：longhands 已接入，但固定在 shorthand 后应用；shorthand reset 表缺少 `grid-column/row/area` 的完整映射。`htmlcss/grid.go:100`、`:106`；`htmlcss/shorthand.go:119`；`htmlcss/compute.go:918` | shorthand 解析成独立 longhands：`../css/properties/shorthands/shorthands_custom.cc:3822`（BSD） | 高 | M |
| 负索引，显式网格前的 implicit tracks | Grid `#line-placement`、`#auto-tracks` | **部分**：显式范围内负索引可解析；超出起点被 clamp 到1，不能生成 leading tracks。`htmlcss/grid.go:545`、`:552` | 保留未平移的负位置：`grid/grid_line_resolver.cc:780`、`:883`；保存 start offsets：`grid/grid_data.h:60`（BSD） | 高 | L |
| named lines、同名线的正/负 ordinal | Grid `#named-lines`、`#line-placement` | **部分**：基础命名线、ordinal 可查；超出已知命名线返回失败，缺 implicit-line fallback。`htmlcss/grid.go:460`、`:575` | 缺少命名线时使用 implicit lines：`grid/grid_line_resolver.cc:789`、`:821`（BSD） | 高 | L |
| named spans、named area fallback | Grid `#line-placement` | **部分**：`spanOf()` 只解析整数尾部；`span foo` 等不能按命名线计数。单个 grid-area 名称主要查显式 area map。`htmlcss/grid.go:79`、`:603` | 对 opposite edge 解析 named span：`grid/grid_line_resolver.cc:604`、`:698`（BSD） | 中 | L |
| `grid-template-areas` 的词法、等列数、矩形有效性 | Grid `#grid-template-areas-property` | **有偏差**：按空白分词，只识别单个 `"."`，用 bounding rectangle 接受非矩形/断开区域，未验证各行等列数。`htmlcss/grid.go:54`、`:188` | 拒绝不等列数、非连续矩形：`../css/properties/css_parsing_utils.cc:7380`（BSD） | 中 | M |
| area 隐式 `name-start/end`、line-name implicit areas | Grid `#implicit-named-lines`、`#implicit-named-areas` | **部分**：由 area 生成 start/end names；反向由命名线形成 area 的全部行为未实现。`htmlcss/grid.go:525`、`:79` | `grid/grid_line_resolver.cc:789`（BSD） | 中 | M |
| `grid-template`、`grid` shorthand | Grid `#explicit-grid-shorthand`、`#grid-shorthand` | **部分**：支持基本 template/area 形式；含 auto-flow 的 grid 被跳过，grid reset 仅列出三项 template 属性。`htmlcss/shorthand.go:43`、`:46`、`:123` | grid shorthand 有六个 longhands：`../css/properties/shorthands/shorthands_custom.cc:3893`（BSD） | 高 | M |
| auto-placement 步骤1：确定位置项、允许显式重叠 | Grid `#auto-placement-algo` | **部分**：先标记 Explicit occupancy；基础显式重叠可表达，受 line resolver 限制。`layout_grid.go:517` | `grid/grid_placement.cc:65`（BSD） | 高 | M |
| 步骤2：locked row，auto column | Grid `#auto-placement-algo` | **缺失**：GridItem 仅有 ColOnly；只确定 row 的结果没有写入对应状态。`layout_grid.go:56`；`htmlcss/grid.go:125` | 专门先处理 locked major-axis items：`grid/grid_placement.cc:79`、`:220`（BSD） | 高 | L |
| 步骤3：implicit tracks 与 pattern | Grid `#auto-placement-algo`、`#auto-tracks` | **部分**：尾部扩展和循环 pattern 已有；无前向扩展和反向 pattern。`layout_grid.go:190`、`:199` | placement 保存偏移并区分轴：`grid/grid_data.h:51`；`grid/grid_placement.cc:83`（BSD） | 高 | L |
| 步骤4：row sparse cursor、definite column | Grid `#auto-placement-algo` | **部分**：有共享 cursor、ColOnly 和 occupancy 检查；缺完整前置 locked-row 阶段。`layout_grid.go:536` | `grid/grid_placement.cc:92`、`:280`（BSD） | 高 | M |
| `grid-auto-flow:column` | Grid `#grid-auto-flow-property` | **缺失**：GridLayout 没有 flow direction，始终 row-major。`layout_grid.go:82`、`:505` | 按样式切换 major/minor axis：`grid/grid_placement.cc:38`（BSD） | 高 | M |
| `dense` | Grid `#grid-auto-flow-property`、`#auto-placement-algo` | **缺失**：没有 dense 状态和逐项重置 cursor。`layout_grid.go:82`、`:541` | dense 时重置 cursor：`grid/grid_placement.cc:108`（BSD） | 中 | M |
| Grid `order` | Grid `#order-property`、`#auto-placement-algo` | **缺失（布局）**：Grid 按 children 原序放置，没有读取 FlexItem.Order 排序。`layout_grid.go:202`、`:542` | 构造 GridItems 时按 order 排序：`grid/grid_node.cc:99`（BSD） | 中 | M |
| 大网格限制与资源复杂度 | Grid `#overlarge-grids` | **部分**：有10000轨限制，但 occupancy 仍分配 `nCols*nRows`；完整 explicit track 总量也没有统一预算。`layout_grid.go:184`、`:229`、`:507`；`htmlcss/grid.go:289` | placement 使用 placed-item list/cursor，track 使用 ranges/sets：`grid/grid_placement.cc:67`；`grid/grid_track_collection.h:433`（BSD） | 中 | L |

### 2.4 Grid 2：track sizing、subgrid、定位与对齐

| 特性 | 规范出处（文件 § heading） | 现状 + qui path:line | Blink 实现 path:line（许可证） | 真实网站影响 | 改动量 |
|---|---|---|---|---|---|
| 固定长度 tracks | Grid `#track-sizes`、`#algo-init` | **部分**：基础固定轨存在；非法负长度和完整语法验证不足。`htmlcss/grid.go:398`；`layout_grid.go:613` | typed track definitions 与初始化：`grid/grid_track_collection.h:405`、`:514`（BSD） | 高 | M |
| `auto`、`min-content`、`max-content` 的独立语义 | Grid `#track-sizes`、`#algo-content` | **有偏差**：三者均为 GridAuto；auto 先取 max-content，再按 overflow 比例缩小。`htmlcss/grid.go:356`；`layout_grid.go:616`、`:655` | 分 contribution 类型计算：`grid/grid_track_sizing_algorithm.cc:984`（BSD） | 高 | L |
| `minmax()` | Grid `#track-sizes`、`#algo-init` | **部分**：支持若干 length/fr 组合；intrinsic minimum 被压缩成 Min/AutoMin，百分比 minimum 用 reference=0 解析。`htmlcss/grid.go:358` | 保存完整 min/max function：`grid/grid_track_collection.h:405`、`:421`（BSD） | 高 | L |
| `fit-content()`，minimum 不能被 limit 压低 | Grid `#track-sizes` | **有偏差**：只保存 Auto.Max，并直接 cap 测量值，没有实现 `max(auto-minimum,min(limit,max-content))`。`htmlcss/grid.go:380`；`layout_grid.go:645` | 独立 fit-content limit，且不参与 auto stretch：`grid/grid_track_collection.h:427`；`grid/grid_track_sizing_algorithm.cc:1093`（BSD） | 高 | L |
| track sizing 第1步：base size/growth limit | Grid `#algo-init` | **部分**：只有最终 sizes、Min/Max，没有完整独立 growth-limit 状态。`layout_grid.go:591`；`layout_grid.go:14` | `grid/grid_track_collection.h:410`、`:423`（BSD） | 高 | L |
| 第2步：单轨 intrinsic minimum/maximum contributions | Grid `#algo-content` | **部分**：只在 Auto track 取单 span 最大宽/高；未区分 minimum、min-content、max-content contribution。`layout_grid.go:616` | `grid/grid_track_sizing_algorithm.cc:984`—`:1003`（BSD） | 高 | L |
| 第2步：跨轨项，按 span 分组及计划增量 | Grid `#algo-content`、`#extra-space` | **缺失主体**：列 sizing 跳过多列 span；行只对 Auto rows 逐项均分 deficit，Fixed/Fraction 不参与。`layout_grid.go:620`、`:784` | 按 span 分组，最后处理跨 flexible track 的项：`grid/grid_track_sizing_algorithm.cc:946`、`:1009`（BSD） | 高 | L |
| baseline shim 参与 intrinsic contribution | Grid `#algo-content` 中 `#algo-baseline-shims` | **缺失**：无 baseline contribution 数据。`layout_grid.go:587`、`layout.go:63` | sizing 与 final baseline 阶段分离：`grid/grid_layout_algorithm.cc:1285`、`:1316`（BSD） | 高 | L |
| 第3步：Maximize Tracks | Grid `#algo-grow-tracks` | **缺失通用算法**：当前以 max-content 起步，再 shrink；没有从 base 向 growth limit 的统一等量增长/冻结。`layout_grid.go:610`、`:655` | `grid/grid_track_sizing_algorithm.cc:1041`（BSD）；其 max-size 重跑仍有 TODO，见 `:1064` | 高 | L |
| 第4步：definite available 下 `fr`、freeze/restart | Grid `#algo-flex-tracks`、`#algo-find-fr-size` | **部分**：有 floor 冻结和再分配。`layout_grid.go:693`；依赖不完整的 intrinsic floors | `grid/grid_track_sizing_algorithm.cc:1139`、`:1206`（BSD） | 高 | L |
| `fr` factor sum < 1 | Grid `#fr-unit`、`#algo-find-fr-size` | **有偏差**：直接除以 fractionSum，会把 `.5fr` 填满剩余空间。`layout_grid.go:703`、`:719` | factor sum 至少按1参与求解：`grid/grid_track_sizing_algorithm.cc:1208`（BSD） | 高 | S |
| indefinite available 下 `fr`，含跨轨贡献 | Grid `#algo-flex-tracks` | **部分**：MaxContentWidth 有单 span proportional fr；Measure 的 auto-height rows 按各行自然高度，未保留统一 fr 比例和跨轨 max-content 求解。`layout_maxcontent.go:166`、`:175`；`layout_grid.go:454` | indefinite 分支对跨 flexible track items 调用 FindFrSize：`grid/grid_track_sizing_algorithm.cc:1247`（BSD） | 高 | L |
| 第5步：仅 auto maximum tracks 可 stretch | Grid `#algo-stretch` | **有偏差**：只对 rows 的 GridAuto 扩张；由于 intrinsic/fit-content 都映射成 GridAuto，会错误 stretch；columns 无对应实现。`layout_grid.go:278`；`htmlcss/grid.go:356` | 检查 AutoMax 且排除 FitContent，两轴通用：`grid/grid_track_sizing_algorithm.cc:1071`（BSD） | 高 | L |
| track 百分比、循环百分比的两阶段解析 | Grid `#track-sizes`、`#layout-algorithm`；Sizing `#cyclic-percentage-contribution` | **部分**：简单正百分比有 auto fallback；零百分比与非百分比合并，minmax/fit-content 百分比不完整；Measure/Apply 不是统一算法阶段。`htmlcss/grid.go:393`；`layout_grid.go:154`、`:437` | track definition 记录 indefinite 状态，并按阶段重建：`grid/grid_track_collection.h:401`；`grid/grid_layout_algorithm.cc:1181`（BSD） | 高 | L |
| 列→行→必要时重算列/行的依赖处理 | Grid `#algo-grid-sizing` | **部分**：固定一次 columns→rows，加 rowspan 补偿，没有完整 changed-contribution 重跑。`layout_grid.go:267` | 检测 block-size-dependent items、additional pass：`grid/grid_layout_algorithm.cc:1199`、`:1228`（BSD） | 高 | L |
| Grid container min/max-content sizes | Grid `#intrinsic-sizes` | **部分**：独立 width 汇总；min-content 路径没有统一 auto-placement，多 span 被跳过。`layout_mincontent.go:141`；`layout_maxcontent.go:148` | intrinsic sizing 仍通过 track sizing/contribution 入口：`grid/grid_layout_algorithm.cc:1172`（BSD） | 高 | L |
| `repeat(integer,…)`、auto-fill 两轴和 definite/min/max 规则 | Grid `#repeat-syntax`、`#auto-repeat` | **部分**：整数次数用 float 转 int；auto-repeat 只用于 columns，rows 丢弃 repeat 元数据；计数只看 availW。`htmlcss/grid.go:261`、`:326`；`layout_grid.go:103` | `CalculateAutomaticRepetitions` 接收 available/min/max 并处理 fixed min/max：`grid/grid_layout_utils.cc:316`、`:354`、`:419`（BSD） | 高 | L |
| auto-fit 空轨 collapse、保留线号、相邻 gap collapse | Grid `#auto-repeat` | **有偏差**：用 item 数提前减少重复次数；显式放置/span 时停止近似，未在 placement 后折叠真实空轨。`layout_grid.go:121` | track collection 保留 collapsed-track 信息：`grid/grid_track_collection.h:490`、`:509`（BSD）；具体 collapse 判定流程未核实 | 高 | L |
| Grid item 自动最小尺寸 | Grid `#min-size-auto` | **部分**：fraction floors 直接取单 span MinContentWidth/content height；未按 overflow、auto min-track、跨 flexible tracks 三条件决定。`layout_grid.go:602`、`:735` | `grid/grid_layout_utils.cc:675`、`:689`（BSD）；该文件 `:695` 仍注明部分 aspect-ratio TODO | 高 | L |
| Grid item 百分比尺寸、百分比 min/max | Grid `#layout-algorithm`、`#grid-item-sizing`；Sizing `#percentage-sizing` | **有偏差**：百分比 preferred size 对减去 margin 的 `in.W/H` 解析；最终 clamp 使用 widgetMin/MaxSize，未使用 resolvedMin/MaxSize。`layout_grid.go:343`、`:357`、`:392` | area 与 item constraint space 分离；percentage resolution 独立：`constraint_space.h:185`；`grid/grid_layout_algorithm.cc:1025`（BSD） | 高 | L |
| Grid item `normal`、stretch、replaced/aspect-ratio 特例 | Grid `#grid-item-sizing`；Align `#justify-grid`、`#align-grid` | **部分**：指定尺寸可保留；normal 与 stretch 在枚举/默认值层合并，没有完整 replaced/ratio 分支。`htmlcss/compute.go:1650`；`layout_grid.go:344` | normal 的 replaced fit-content 与 explicit stretch 分开：`grid/grid_item.cc:133`、`:150`；`length_utils.cc:564`（BSD） | 高 | L |
| Grid item start/center/end、auto margins | Grid `#row-align`、`#column-align`、`#auto-margins` | **部分**：基础对齐和正 free space auto margins 已有；auto margin 时自然尺寸被强行限制到 cell，overflow 情况不完整。`layout_grid.go:370`、`:380`、`:410` | auto margins 优先且安全对齐：`grid/grid_item.cc:64`（BSD） | 高 | M |
| Grid content alignment 两轴 | Grid `#grid-align`；Align `#distribution-grid` | **部分**：只有 rows 的 AlignContent；GridLayout 没有 JustifyContent；负 free space 不处理。`htmlcss/grid.go:39`；`layout_grid.go:96`、`:278` | 两轴分别读取 justify/align-content，处理 safety、collapsed tracks：`grid/grid_track_sizing_algorithm.cc:179`、`:202`（BSD） | 高 | L |
| Grid first/last baseline，baseline export | Grid `#grid-baselines`；Align `#baseline-export`、`#align-by-baseline` | **缺失布局主体**：AlignCross 无 baseline；Grid 没有 baseline sets/shims。`layout.go:63`；`layout_grid.go:337` | `grid/grid_item.cc:138`；`grid/grid_data.h:186`；`grid/grid_layout_algorithm.cc:1285`（BSD） | 高 | L |
| absolutely positioned Grid children | Grid `#abspos-items`、`#static-position` | **部分**：移出 flow 正确；统一 padding-box containing block，未按 grid lines 形成 area，也未按 self alignment 求 static position。`widget_container.go:506`、`:518` | `grid/grid_layout_algorithm.cc:2362`、`:2501`（BSD） | 高 | L |
| subgrid：共享 tracks、lines、贡献、gap 与 baseline | Grid `#subgrids`、`#algo-grid-sizing` | **缺失**：track parser 无 subgrid 类型；GridLayout 无父轨共享关系，嵌套 Grid 独立 Measure。`htmlcss/grid.go:353`；`layout_grid.go:82`、`:437` | 共享 track collections、递归 baseline 和 subgrid sizing：`grid/grid_data.h:98`；`grid/grid_layout_algorithm.cc:1183`、`:1217`、`:1332`（BSD） | 高 | L |
| masonry / grid lanes（仅注明） | Grid3 `#grid-lanes-model` | **缺失**：当前 GridTrack/GridLayout 没有 lane/stacking axis 模型。`layout_grid.go:4`、`:82` | 已存在独立 `grid_lanes/grid_lanes_layout_algorithm.cc:837`（BSD）；启用状态和完整一致性未核实 | 中 | L |

### 2.5 Box Alignment 与 gaps：Flex、Grid、Block

| 特性 | 规范出处（文件 § heading） | 现状 + qui path:line | Blink 实现 path:line（许可证） | 真实网站影响 | 改动量 |
|---|---|---|---|---|---|
| start/end、flow-start/end、self-start/end、left/right | Align `#positional-values` | **部分**：仅解析少数单关键词；right 无条件映射 end，未按轴/方向决定；flow/self 值落入默认。`htmlcss/compute.go:2701`、`:2739` | Flex 解析逻辑/物理轴：`flex/flex_layout_algorithm.cc:244`、`:326`；Grid：`grid/grid_item.cc:99`（BSD） | 高 | L |
| `safe` / `unsafe` 与默认 overflow alignment | Align `#overflow-values`、`#auto-safety` | **缺失**：多 token 值被默认值吞掉；主轴负空间一律 start，cross center/end 又允许负 offset，行为不统一。`htmlcss/compute.go:2701`、`:2739`；`layout_flex.go:931`、`:1003` | position 与 overflow 分开保存：`../style/style_self_alignment_data.h:21`；`flex/flex_layout_algorithm.cc:1698`、`:2003`（BSD） | 高 | L |
| space-between/around/evenly 与 fallback | Align `#distribution-values` | **部分**：正 free space 已有常见分布；overflow、reverse、单 subject fallback 不是统一语义。`layout_flex.go:930`、`:847`；`layout_grid.go:278` | `flex/flex_layout_algorithm.cc:1668`；`grid/grid_track_sizing_algorithm.cc:221`（BSD） | 中 | M |
| `normal` 与 explicit stretch 的区别 | Align `#align-justify-content`、`#justify-self-property`、`#align-self-property` | **部分**：normal/未知值常直接解析成 stretch，丢失 layout-dependent 默认行为。`htmlcss/compute.go:2720`、`:2739` | `grid/grid_item.cc:133`、`:150`；Block 默认 start：`block_layout_algorithm_utils.cc:77`（BSD） | 高 | L |
| `align-items/self`、`justify-items/self` 默认链 | Align `#default-alignment`、`#self-alignment` | **部分**：Flex/Grid 基础 enum override 存在；不能保留完整 computed keywords、安全性与 legacy 行为。`layout_flex.go:971`；`layout_grid.go:350` | `../style/style_self_alignment_data.h:17`；`grid/grid_item.cc:38`（BSD） | 高 | L |
| `place-content` | Align `#place-content` | **缺失**：未展开，也没有 shorthand reset 元数据。`htmlcss/shorthand.go:13`、`:113` | `../css/properties/shorthands/shorthands_custom.cc:4828`（BSD） | 高 | S |
| `place-items` | Align `#place-items-property` | **缺失**：同上。`htmlcss/shorthand.go:13`、`:113` | `../css/properties/shorthands/shorthands_custom.cc:4892`（BSD） | 高 | S |
| `place-self` | Align `#place-self-property` | **缺失**：同上。`htmlcss/shorthand.go:13`、`:113` | `../css/properties/shorthands/shorthands_custom.cc:4951`（BSD） | 中 | S |
| first/last baseline、sharing groups、fallback | Align `#baseline-values`、`#baseline-terms`、`#align-by-baseline` | **缺失布局主体**：没有相应 enum/data；不能通过把 baseline 解析成 stretch 实现。`layout.go:63`；`htmlcss/compute.go:2739` | Flex major/minor ascent/descent：`flex/flex_layout_algorithm.cc:1599`；Grid first/last：`grid/grid_item.cc:138`（BSD） | 高 | L |
| baseline export，inline-flex 与 inline-grid | Align `#baseline-export`；Flex `#flex-baselines`；Grid `#grid-baselines` | **部分**：存在 row inline-flex first-child baseline 近似，但按 DOM first child，不是完整 order/line/baseline sets。`htmlcss/el.go:6645`、`:6654`、`:6682` | Flex baseline groups：`flex/flex_item.h:125`、`flex/flex_layout_algorithm.cc:2026`；Grid：`grid/grid_data.h:186`（BSD） | 高 | L |
| Block `align-content`，含 safe 默认与建立独立 formatting context | Align `#distribution-block` | **缺失**：普通 block 映射 FlowLayout，只传 TextAlign；newFormattingContext 没检查 align-content。`htmlcss/apply.go:217`；`layout_flow.go:26`；`htmlcss/compute.go:2591` | `block_layout_algorithm_utils.cc:17`、`:60`、`:183`；调用点 `block_layout_algorithm.cc:1524`（BSD） | 高 | M |
| Block `justify-self` / `justify-items`，非 normal 时 fit-content | Align `#justify-block`、`#justify-items-property` | **缺失布局接入**：属性能解析，但 FlowLayout 没有相应字段或放置逻辑。`htmlcss/compute.go:1661`、`:1682`；`layout_flow.go:26` | `block_layout_algorithm.cc:217`、`:3391`（BSD） | 中 | M |
| `justify-items:legacy` 默认传递 | Align `#justify-items-property` | **缺失独立语义**：默认 stretch，legacy 也落到 stretch。`htmlcss/compute.go:1651`、`:2739` | legacy 类型独立保存：`../style/style_self_alignment_data.h:24`、`:55`（BSD） | 中 | M |
| Flex 的 justify-self 不适用；Block 的 align-self 不适用 | Align `#justify-flex`、`#align-block` | **完整（限未应用到这些布局）**：Flex resolver 不读 JustifySelf；Flow 不读 AlignSelf。`layout_flex.go:970`；`layout_flow.go:26` | Flex cross alignment 只处理 AlignSelf：`flex/flex_layout_algorithm.cc:274`；Block inline 处理 JustifySelf：`block_layout_algorithm.cc:226`（BSD） | 低 | S |
| 固定 gap、双值 shorthand、row/column 轴映射 | Gaps `#column-row-gap`、`#gap-shorthand` | **部分**：基础值与轴映射存在；值域和百分比另有缺陷。`htmlcss/grid.go:407`；`htmlcss/apply.go:185` | `flex/flex_layout_algorithm.cc:186`；`grid/grid_track_sizing_algorithm.cc:156`（BSD） | 高 | M |
| 百分比 gap，Flex 与 Grid 的循环差异 | Gaps `#gap-percent` | **有偏差**：所有 gap 经 `parseLength(...,0)` 提前变成数值；正百分比通常变为0，丢失后续 layout 所需信息。`htmlcss/grid.go:414`、`:429`；`htmlcss/values.go:378` | Flex 用 percentage size：`flex/flex_layout_algorithm.cc:186`；Grid 用对应 available axis：`grid/grid_track_sizing_algorithm.cc:172`（BSD） | 高 | M |
| `normal` gap、非负值与 pinned draft 的 line-width 值 | Gaps `#column-row-gap` | **部分**：normal 回落0对 Flex/Grid 基本合适；负长度未拒绝；thin/medium/thick 没有专门解析。`htmlcss/grid.go:407`；`htmlcss/values.go:341` | 布局侧保留 normal 与 typed length：`grid/grid_track_sizing_algorithm.cc:162`（BSD）；line-width parser 支持情况**未核实** | 中 | M |
| legacy `grid-gap/grid-row-gap/grid-column-gap` 别名 | Gaps `#gap-legacy` | **有偏差**：固定顺序覆盖，尚非同一 canonical property；例如两个别名竞争不按声明顺序。`htmlcss/grid.go:421`、`:424`、`:427`；`htmlcss/shorthand.go:126` | 布局只读取 canonical RowGap/ColumnGap：`grid/grid_track_sizing_algorithm.cc:162`（BSD）；别名 parser 注册未核实 | 中 | M |
| gap 与 distributed alignment、spans、collapsed tracks | Grid `#gutters`、`#grid-align`；Gaps `#gap-shorthand` | **部分**：普通 span 包含内部 gap，rows 分布可增 gap；无 auto-fit collapse 后的完整 gutter 语义。`layout_grid.go:325`、`:298`、`:103` | 按 non-collapsed track count 分布：`grid/grid_track_sizing_algorithm.cc:221`（BSD） | 高 | L |

## 3. 结构性问题

### 3.1 CSS 尺寸在接口边界丢失类型

`Style.WidthSet/HeightSet` 是对零值歧义的局部补救；MaxWidth/MaxHeight、Basis、BasisPct、GridTrack.Max 仍以零值承担其他语义。见 `style.go:67`、`:73`、`:149`，`layout_grid.go:18`。`ComputedStyle.HasFlexBasis` 进入 Style 后也没有对应的 presence 字段，见 `htmlcss/compute.go:209`、`htmlcss/apply.go:635`。

因此算法不能稳定区分：

- `auto`、明确 `0px`、`0%`；
- `none` 与明确 `max-height:0`；
- content basis 与 auto basis；
- definite zero 与 indefinite available size。

Blink 的 `FlexItem` 分开保存 content base、hypothetical size、min/max、border/padding 和 indefinite 标志，见 `flex/flex_item.h:104`—`:130`（BSD）。`ConstraintSpace` 又分开 available size、percentage resolution 和 fixed/initial-indefinite，见 `constraint_space.h:181`、`:443`（BSD）。这与 Flex `#line-sizing`、`#definite-sizes`、Sizing `#terms` 的输入区分一致。

**建议**：内部使用带种类的尺寸值和显式 presence；不要继续为每个零值问题增加 epsilon 或单个布尔特判。当前 `0.001` basis 哨兵已见于 `layout_flex.go:239`。

### 3.2 Measure 缺少显式布局上下文

`LayoutMeasurer.Measure(children, Size)` 只能表达两个数；intrinsic width probe 通过 window/detached counter 改变整棵树的百分比行为，见 `layout.go:8`、`:210`、`:240`。height definiteness 则在 `interpret()` 阶段提前推断和删除百分比，见 `htmlcss/compute.go:1722`。

Blink 在每次测量/最终布局时构造 child space，明确 available、percentage base、fixed size、auto sizing behavior 和初始 indefinite，见 `flex/flex_layout_algorithm.cc:706`、`:720`、`:799`（BSD）。

这避免用“现在正在测量某棵树”代替“这个 child 的哪个轴，在此阶段是否 definite”。规范依据：Flex `#definite-sizes`、Grid `#layout-algorithm`、Sizing `#cyclic-percentage-contribution`。

**建议**：给 CSS 布局引入内部 `MeasureContext`，逐步包住现有 widget Measure；原生 widget API 可以保留。

### 3.3 Flex 不是一个完整算法，而是多条修补路径

当前至少存在：

- 常规 grow/shrink；
- max-clamped 专用 violation loop；
- wrap 独立放置；
- 独立 intrinsic width 汇总；
- `El.flexRowBaseline()` 的再次测量与位置估计。

证据：`layout_flex.go:558`、`:805`，`layout_flex_constraints.go:8`，`layout_mincontent.go:123`，`layout_maxcontent.go:130`，`htmlcss/el.go:6649`。

Blink 每行使用统一的 `LineFlexer`，intrinsic sizing 复用 item 构造，baseline 进入布局结果；见 `flex/flex_layout_algorithm.cc:1523`、`:2924`、`:1599`（BSD）。这减少了同一 min/max、basis、margin 规则在多个路径中不一致的机会。规范依据：Flex `#layout-algorithm`、`#resolve-flexible-lengths`、`#intrinsic-item-contributions`。

**建议**：先抽出纯粹的 item 输入、line solver 和结果，再让 nowrap/wrap 共用 sizing 与 placement。

### 3.4 Grid 缺少 track sizing 所需的状态空间

`GridTrack` 的 Fixed/Fraction/Auto 三分类无法表达两个独立 sizing functions；`resolveTracks()` 直接产生最终尺寸，随后对 overflow shrink，再另行补 rowspan。见 `layout_grid.go:4`、`:587`、`:655`、`:791`。

Blink 的 `GridSet` 保存 base、growth limit、planned increase、fit-content limit；`GridTrackSizingAlgorithm` 明确执行五个阶段，见 `grid/grid_track_collection.h:397`、`grid/grid_track_sizing_algorithm.cc:322`（BSD）。

这使 intrinsic minimum、intrinsic maximum、spanning contribution、maximize、fr、stretch 能使用各自的规则，而不会全部退化成“取最大 Measure 后再缩小”。规范依据：Grid `#algo-track-sizing`。

**建议**：重建 track definition 与 runtime track state；当前三分类只作为兼容构造入口。

### 3.5 placement 结果没有成为后续阶段共享的数据

Grid 的 placement 在 Measure、Apply 和 intrinsic width 中分别计算；min-content width 甚至直接读取未统一放置的 GridItem。见 `layout_grid.go:261`、`:447`，`layout_maxcontent.go:149`，`layout_mincontent.go:152`。绝对定位阶段则只知道通用 containing block，见 `widget_container.go:512`。

Blink 用 `GridPlacementData` 保存 resolved positions、start offsets、line resolver；`GridLayoutData` 再保存 sizing/layout track collections 和 baselines，见 `grid/grid_data.h:20`、`:66`（BSD）。绝对定位也消费这些数据，见 `grid/grid_layout_algorithm.cc:2377`、`:2509`（BSD）。

**建议**：建立一次 placement、阶段化 sizing、最终 geometry 的结果对象。其必要性直接来自 Grid `#auto-placement-algo`、`#layout-algorithm`、`#abspos-items`。

### 3.6 subgrid 不能通过复制父 track 数值实现

当前嵌套 Grid 通过普通 widget Measure 隔离，父级无法直接汇总孙级贡献，见 `layout_grid.go:437`、`:618`。

Blink 具有共享 track collection、subgrid margin 贡献、父 baseline 继承和递归布局阶段，见 `grid/grid_layout_algorithm.cc:1183`、`:1217`、`:1298`、`:1332`，`grid/grid_data.h:98`（BSD）。

**建议**：先具备 Grid sizing tree 和共享轴，再实现 subgrid。仅复制父轨宽高会遗漏 intrinsic contribution、standalone axis 依赖、gap 和 baseline。规范依据：Grid `#subgrids`、`#algo-grid-sizing`。

### 3.7 对齐值不应在解析阶段降级

`parseAlign()` 把 baseline、self-start、安全性组合等统一落到 stretch；`parseAlignContent()` 把未知值也变成 stretch，见 `htmlcss/compute.go:2720`、`:2739`。一旦降级，布局阶段已经无法恢复作者意图。

Blink 将 computed position、overflow、legacy 类型分开，随后按 Flex/Grid/Block 上下文解析 used behavior，见 `../style/style_self_alignment_data.h:21`，`grid/grid_item.cc:38`，`block_layout_algorithm_utils.cc:17`（BSD）。

**建议**：共享 alignment value 类型；各布局只负责建立 alignment subject/container、baseline groups 与轴映射。规范依据：Align `#alignment-values`、`#self-alignment`、`#content-distribution`。

## 4. WPT

### 4.1 实际文件统计

统计根目录：

`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`

统计为递归文件数；页面包括 `.html/.htm/.xht/.xhtml/.svg`。testharness 按页面引用 `testharness.js` 识别，reftest 按 `link rel=match/mismatch` 识别；两类本次无交集。“其他页面”包含 reference、support、manual 等，**不是失败数，也不是测试数**。

| 目录 | 全部文件 | 页面 | testharness 页面 | reftest 页面 | 其他页面 |
|---|---:|---:|---:|---:|---:|
| `css-flexbox/` | 2,080 | 2,021 | 385 | 1,024 | 612 |
| `css-grid/` | 3,800 | 3,767 | 767 | 1,769 | 1,231 |
| `css-align/` | 401 | 354 | 241 | 64 | 49 |
| `css-sizing/` | 997 | 939 | 214 | 569 | 156 |
| `css-gaps/` | 1,153 | 1,151 | 77 | 552 | 522 |

Grid 子目录：

| 目录 | 全部文件 | 页面 | testharness | reftest |
|---|---:|---:|---:|---:|
| `css-grid/placement/` | 42 | 42 | 24 | 17 |
| `css-grid/implicit-grids/` | 9 | 9 | 6 | 3 |
| `css-grid/grid-definition/` | 122 | 118 | 51 | 42 |
| `css-grid/grid-items/` | 288 | 280 | 50 | 189 |
| `css-grid/grid-model/` | 94 | 94 | 22 | 55 |
| `css-grid/layout-algorithm/` | 119 | 119 | 60 | 42 |
| `css-grid/alignment/` | 526 | 522 | 287 | 167 |
| `css-grid/abspos/` | 342 | 339 | 58 | 153 |
| `css-grid/subgrid/` | 208 | 206 | 26 | 102 |
| `css-grid/parsing/` | 62 | 61 | 60 | 0 |
| `css-grid/animation/` | 18 | 17 | 13 | 2 |
| `css-grid/grid-lanes/` | 1,822 | 1,818 | 99 | 938 |

另外：

| 目录 | 全部文件 | 页面 | testharness | reftest |
|---|---:|---:|---:|---:|
| `css-flexbox/abspos/` | 87 | 87 | 38 | 32 |
| `css-flexbox/alignment/` | 44 | 44 | 31 | 8 |
| `css-flexbox/parsing/` | 27 | 27 | 27 | 0 |
| `css-align/blocks/` | 81 | 70 | 37 | 21 |

不存在单独的 `css-grid-3/` 目录；本版本相关测试位于 `css-grid/grid-lanes/`。因此不能把全部 Grid 文件计入 Grid 2 的完成指标。`css-gaps/` 也包含本次未审计的 gap decorations，不能整体作为普通 gap 的分母。

以上是本次直接遍历并读取页面标记得到的数量，不是 WPT manifest 的展开用例数；查询参数、动态 subtests 和实际运行状态未统计。

### 4.2 现有 golden harness 能做什么

本次统计 `htmlcss/testdata/layout/` 有 **131 个 HTML、131 个 golden JSON**。其中按文件名含 flex/grid/align/gap 筛得30个候选 fixture；该筛选不是完整的模块覆盖统计。

现有机制：

- Chrome 记录所有带 id 元素的 border-box `[x,y,w,h]`，见 `widgets/scripts/web/dom-layout.mjs:35`。
- Go 侧固定 viewport 为640×480，默认容差1px，见 `htmlcss/dom_layout_test.go:43`。
- 使用相同 GoRegular 字体，见 `htmlcss/dom_layout_test.go:102`；Chrome 字体加载见 `widgets/scripts/web/dom-layout.mjs:69`。
- 只有 `web-*` fixture 启用 web-compat，见 `htmlcss/dom_layout_test.go:147`。
- allowlist 必须对应实际差异，否则失败，见 `htmlcss/dom_layout_test.go:125`。
- `REFRESH_REF=1` 会写 golden，见 `htmlcss/dom_layout_test.go:91`、`widgets/scripts/web/dom-layout.mjs:77`；**本次未调用**。

它适合几何差分，不能直接证明 computed style、CSSOM、动态变更、绘制顺序或像素匹配符合规范。

### 4.3 便宜接入的测试候选

以下统计仅识别“适合进一步筛选”的文件，未声称它们已能直接通过 htmlcss：

| 目录 | 引用 check-layout-th 的 testharness 页面 | 不含 script 的 reftest 页面 |
|---|---:|---:|
| `css-flexbox/abspos/` | 37 | 30 |
| `css-flexbox/alignment/` | 31 | 8 |
| `css-align/blocks/` | 34 | 20 |
| `css-grid/placement/` | 24 | 16 |
| `css-grid/implicit-grids/` | 6 | 2 |
| `css-grid/layout-algorithm/` | 48 | 40 |
| `css-grid/alignment/` | 282 | 156 |
| `css-grid/subgrid/` | 18 | 88 |

优先接入方式：

1. **读取已有 data-expected-* 几何断言。**  
   `css-grid/placement/grid-auto-flow-sparse-001.html:23` 引用 check-layout，`:33` 起提供尺寸和偏移。可以实现窄范围几何适配器，但必须保留其坐标系含义，不能直接把 offset 与 window rect 混用。

2. **静态纯盒 reftest 先转几何回归。**  
   `css-flexbox/flex-shrink-005.html:10` 是固定尺寸 NoShrink 场景；`css-grid/layout-algorithm/grid-find-fr-size-restart-algorithm.html:9` 是固定尺寸、零 fr 和重启求解场景。它们可低成本验证相关几何，但移植后的矩形检查不能计作原始像素 reftest 通过。

3. **直接采用已有规范断言定位算法回归。**  
   `css-flexbox/total-min-max-violation-zero.html:8` 明确给出两项最终250px、50px，并在 `:38` 使用 testharness。它适合验证统一 violation loop。

4. **负索引和 leading tracks 单独成组。**  
   `css-grid/placement/grid-negative-line-placement-001.html:7` 描述前置 implicit tracks，`:34` 起包含几何断言，可直接针对当前 clamp-to-1 的差距。

5. **subgrid 使用真实依赖用例，而非仅固定轨示例。**  
   `css-grid/subgrid/auto-track-sizing-001.html:23` 定义 subgrid，`:43` 起覆盖父级100px约束与子级内容贡献，适合检验 sizing tree。

需要额外处理的依赖包括 support stylesheets、Ahem/字体、动态 JS、writing-mode、CSSOM 和原始 reftest 渲染。例：`css-flexbox/auto-margins-001.html:5` 引用外部支持样式，`:35` 包含 vertical writing mode，`:43` 还检查 computed margins，不能整页当作纯静态几何测试。

**本次 WPT、Go tests、golden 的实际通过数均为未核实。**

## 5. 建议的重做顺序

以下数字是**建议验收门槛**，不是本次测得的通过数。每阶段必须分别记录原始 WPT、移植几何检查和 golden；跳过项单列，不能并入通过。

| 顺序 | 工作及依据 | 验收标准 |
|---|---|---|
| 0 | 固定只读审计版本，建立测试清单和现有结果基线。依据 `htmlcss/dom_layout_test.go:89`、`:147` 及上节实数统计 | 131对 golden 全部进入基线记录；记录实际通过/失败/跳过。后续每阶段新增非预期 golden diff 为0；不得扩大1px容差掩盖算法错误。WPT 初始通过数必须实际测量 |
| 1 | 引入内部 typed size、presence、alignment values；补齐合法性检查和 shorthand canonicalization。覆盖 Sizing `#terms/#sizing-properties/#max-size-properties`，Flex `#flex-components`，Align 三个 `place-*` heading | 明确区分 auto/0px/0%/none；修复 Grow=0 的零 basis、max=0、normal/stretch。目标 `css-flexbox/parsing` 27/27、`css-grid/parsing` 60/60 原始页面通过；现有 golden 无新增回退 |
| 2 | 用纯 line solver 替换两套 Flex grow/shrink；保留原生 API 适配。覆盖 Flex `#line-sizing/#resolve-flexible-lengths` | `total-min-max-violation-zero.html` 和 `flex-shrink-005.html` 两个原始测试目标2/2；补充 factor sum<1、min>max、padding/border basis、明确零 basis 的数值断言，全部通过；所有相关 golden 无新增差异 |
| 3 | 统一 nowrap/wrap sizing 与 placement，删除求解后的强制截断；实现 auto margins、reverse、逻辑轴、cross sizing 和 baseline。覆盖 Flex `#main-sizing/#cross-sizing/#main-alignment/#cross-alignment/#definite-sizes` | 目标 `css-flexbox/abspos` 70/70、`css-flexbox/alignment` 39/39 已识别原始测试页面通过；writing-mode 等依赖必须实现或明确报告阻塞，不能删掉测试。wrap Measure/Apply 结果一致，相关 golden diff 为0 |
| 4 | 重建 Grid line/area AST、placement data、leading implicit tracks、两轴 sparse/dense 与 order。覆盖 Grid `#line-placement/#auto-placement-algo/#auto-tracks/#grid-template-areas-property` | 目标 placement 41/41、implicit-grids 9/9 原始测试页面通过；负索引、locked-row、named spans、auto/end 和声明顺序有独立回归；现有 named-lines 等 golden 无回退 |
| 5 | 重建 Grid track definition/runtime state，按五阶段实现 intrinsic、spans、maximize、fr、stretch、百分比与重跑。覆盖 Grid `#algo-grid-sizing/#algo-track-sizing` 全部子阶段及 `#min-size-auto` | 目标 layout-algorithm 102/102、grid-definition 93/93、grid-items 239/239 原始页面通过；不足1的 fr、auto-height fr 比例、跨轨贡献、fit-content minimum 均有数值断言；现有 Grid golden diff 为0 |
| 6 | 引入共享 alignment resolver，完成 Grid 两轴、Block align-content/justify-self、safe/unsafe、baseline sets、百分比 gaps 和 aliases。覆盖 Align `#alignment-values/#content-distribution/#self-alignment/#baseline-rules`；Gaps `#column-row-gap/#gap-percent/#gap-legacy` | 目标 Grid alignment 454/454、css-align 已识别305/305 原始页面通过；gaps 必须先按本模块筛出固定测试集合再报告通过分母。几何移植和原始 reftest 分开计数；golden 无新增回退 |
| 7 | 建立 Grid sizing/layout tree，完成 subgrid 共享轴、命名线、贡献、边距、gap 与 baseline。覆盖 Grid `#subgrids/#algo-grid-sizing` | 目标 subgrid 128/128 原始测试页面通过；`auto-track-sizing-001.html` 必须包含在内；新增 nested subgrid、单轴 subgrid 和父子约束变化 golden，全部无差异 |
| 8 | 补齐剩余 intrinsic sizing、动态失效和绝对定位组合；masonry 保持独立后续模块 | 对 Flex 全部1,409个已识别原始测试页面、Grid 各目录分别发布实测结果；grid-lanes、animation 及超出范围的依赖单列。禁止以“主 golden 全绿”宣称规范完整 |

几个实施边界：

- Flex §9.9 明确允许 Ideal 或 Web-compatible intrinsic main-size algorithm；应先选择与 Blink 行为一致的兼容路径，不能把未实现 Ideal algorithm 本身判为错误。规范见 Flex `#intrinsic-main-sizes`、`#intrinsic-main-sizes-ideal`、`#intrinsic-main-sizes-compat`；Blink 当前仍有兼容性处理，见 `flex/flex_layout_algorithm.cc:2990`（BSD）。
- Blink 也是参考实现，不是规范正确性的替代品。其 Grid MaximizeTracks 的 max-size 重跑仍有 TODO，见 `grid/grid_track_sizing_algorithm.cc:1064`；Grid automatic minimum 的部分 transferred aspect-ratio 处理也有 TODO，见 `grid/grid_layout_utils.cc:695`（BSD）。
- 原生 `Grow/Shrink/Basis/NoShrink` 可以继续提供便利接口，但 CSS 算法输入应先转换为无歧义的内部结构。现有 `CSSSizing` 开关不宜继续承载更多互不相关的算法差异；证据见 `layout_flex.go:154`、`:563`、`:751`。

## 6. 未核实清单

1. **运行结果未核实。** 未执行 Go 编译、测试、Chrome 录制、原始 WPT runner 或像素比较；没有实际通过率、截图或性能测量。
2. **规范仓库哈希未独立核验。** 已读取指定本地规范文件，提交号沿用用户提供的固定版本。
3. **`computed_style_base.json5` 未找到。** 指定 `core/style/computed_style_base.json5` 路径不存在；未核实其生成位置。本报告的 alignment 数据模型结论来自已打开的 `style_self_alignment_data.h` 和实际布局代码。
4. **Flex `visibility:collapse` 的 Blink 完整行为未核实。** 已确认 qui 合并 hidden/collapse；未确认 Chromium 是否实现规范 strut/restart 的全部步骤。
5. **匿名 item 生成与 blockification 的所有组合未核实。** 已读 qui 文本组装与 Blink 布局 child 收集入口；未完整审计 Blink DOM→layout tree 生成链。
6. **`order` 对绘制、命中、焦点与无障碍顺序的影响未核实。** 本报告仅确认 Flex 稳定布局排序和 Grid 布局排序缺失。
7. **所有 replaced element、原生控件、SVG、table-as-flex/grid-item 组合未核实。** 通用 Measure 和控件 hoist 已读，见 `htmlcss/el.go:3548`；各控件测量契约未逐个追踪。
8. **动态重排和测量缓存失效的完整性未核实。** 未验证修改 order、named lines、spans、字体、百分比 containing block 后是否全部正确失效。
9. **auto-fit 的 Blink 空轨判定细节未完整追踪。** 已读 collapsed-track 数据结构与分布使用点，未审完判定流程。
10. **legacy gap aliases 的 Blink parser 注册、pinned Gaps draft 新增 line-width 值支持情况未核实。**
11. **Box Alignment 的默认安全滚动行为、滚动初始位置和 fragmentation 全组合未核实。** 本报告识别基础表示和布局差距，未审计滚动及分页模块。
12. **WPT manifest 展开和单文件 subtest 数未核实。** 报告数字是文件与页面标记计数；低成本候选尚未逐页做依赖兼容性筛选。
13. **golden 所用 Chrome 是否与固定 Chromium revision 一致未核实。** 录制脚本记录 browser.version，见 `widgets/scripts/web/dom-layout.mjs:82`，但本次未逐份核对 golden 元数据。
14. **masonry/grid-lanes 的启用条件和规范一致性未核实。** 仅记录 pinned Grid3 已采用 grid-lanes 模型及 Blink 存在独立实现。
15. **`css-gaps-1` 的 gap decorations 未审计。** 本模块仅审计 gap 的尺寸、轴、循环百分比、别名及其与布局分布的关系；decorations、rule geometry 和绘制不计入完成范围。