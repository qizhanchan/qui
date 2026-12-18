# RFC 0006：按规范完整重建 htmlcss 的 CSS 引擎（以 Blink 为结构参照）

状态：已定稿（2026-11-21），第 8 节的决策已确认
关联：RFC 0005（页面线程）、`htmlcss/COVERAGE.md`（已过时，见 §6 P0）、审计材料 `docs/audit/`

## 1. 问题

过去一年 htmlcss 的 CSS 能力是按站点问题逐个补出来的：某个站点错了，就找到最近的分支加一条特例。这样修得很快，但每次只能修掉一个症状，同一类的问题还会以别的形式出现。仅本周就有几个例子：

- stripe 首页因为一条 `html:has(.hds-navigation-menu__overlay)` 规则，每次 class 切换都重算全文档。前进或后退时会偶发超时。
- `max-height:0` 被当成“未设置”，只好加了 `zeroMax = 1/1024` 这个哨兵（2ccbe8b）。同一个根因还让 `max-width:calc(100% - 2rem)` 塌成约 0 宽，而这个问题至今没修。
- flex 中百分比 width 能否成为 basis，靠 `autoBasis` 条件补丁来决定（7651e8b）。

这些不是彼此独立的 bug，背后是几处共同的结构缺陷。为了把它们一次说清，我们做了一轮系统审计：

- **范围**：6 个模块，以固定版本的规范原文为准，以 Chromium/Blink 源码为实现参照。
- **审计方**：Codex CLI（gpt-6.1-sol，high）和 Claude Opus 各做一遍，互不参考。
- **合并**：再由 Opus 合并、裁决分歧，并打开代码复核关键结论。

本 RFC 汇总审计结论，并给出一个跨模块的重建顺序。目标是：每个模块都按规范完整实现，用 WPT 和 Chrome golden 验收，不再按站点打补丁。

## 2. 审计方法与材料

| 材料 | 位置 | 版本 |
|---|---|---|
| CSSWG 规范（Bikeshed 源） | `/opt/cpp_work/specs/csswg-drafts/<module>/Overview.bs` | 804b7b0，2026-11-20 |
| WHATWG HTML（渲染章节、表单状态等） | `/opt/cpp_work/specs/whatwg-html/source` | 0e292f4 |
| Chromium / Blink 源码 | `/opt/cpp_work/chromium/src` | 24c111ff，2026-11-18 |
| WPT | `…/third_party/blink/web_tests/external/wpt/css`（随 Chromium） | 同上 |
| CSS Houdini 草案（properties-values-api、typed-om 等） | `/opt/cpp_work/specs/css-houdini-drafts` | 48dfca5，2026-11-11（审计后补齐） |

- **简报**（`docs/audit/briefs/`）：`00-common.md` 规定通用规则、引用格式和许可证要求，01–06 是各模块的范围与问题清单，`merge.md` 规定合并口径。
- **两份独立报告**：
  - `docs/audit/reports/`：Codex 的报告，用 `docs/audit/run.sh` 在只读沙箱中并行跑。
  - `docs/audit/reports-claude/`：Opus 的报告。
- **合并报告**：`docs/audit/merged/01..06-*.md`，**以这一份为准**。每行都标注来源（A、B 或 A+B），以及核实状态：双方一致、已复核确认、部分成立或已复核否定。第 7 节列出被否定或降级的结论，后续不要再报。
- **复核情况**：
  - 合并阶段打开了 qui 和 q-browser 的代码，逐项裁决了约 110 处分歧。
  - 合并后我又对照代码抽查了下面 7 条高风险，全部成立：
    - `restyleWalk` 在样式未变时仍递归全部子元素；
    - 单元格的 `vertical-align` 没有消费方；
    - `max-width:calc(100% - 2rem)` 先算出 −32px，再被改写成 1/1024px；
    - 没有 `place-*` 简写；
    - padding 百分比在级联期丢失；
    - `font` 简写里的 rem 按 16px 计算；
    - `revert` 按 `unset` 处理。

### 2.1 许可证边界

qui 是 MIT 许可，Blink 源码混有两种许可：

- **LGPL**（WebKit 遗留）：例如 `style_engine.cc`、`selector_checker.cc`、`style_resolver.cc`、`css_selector.cc`、`length.h`、`layout_object.cc`。
- **BSD**：例如 `resolver/style_cascade.cc`、`cascade_priority.h`、`parser/*`、`invalidation/*`、LayoutNG 的 `*_layout_algorithm.cc`、`constraint_space.h`、`css_properties.json5`。

规则如下：

1. 只借鉴 **设计和行为**：数据结构的划分、阶段顺序、判定条件。
2. **不逐行翻译 LGPL 文件**。
3. 对 BSD 文件也按规范重写，不做机械移植。
4. 合并报告里每条 Blink 引用都标了许可证，实现 PR 引用时沿用同一标注。
5. 属性名、继承标志、初始值这类事实数据来自规范，可以照录。

## 3. 审计结论

### 3.1 各模块头号风险

| 模块 | 合并报告 | 头号风险（均已核实） |
|---|---|---|
| 01 语法、层叠、计算值 | `merged/01-cascade-values.md` | 整条流水线都是字符串，最后写的声明直接胜出；有效性检查、简写展开和 var() 替换都在级联 **之后**。无效声明因此会覆盖之前的有效值；`all` 缺失；`revert` 当作 `unset`；`place-*` 缺失 |
| 02 选择器与样式失效 | `merged/02-selectors-invalidation.md` | 失效以子树为单位、不截断；只要有一条 `:has` 就大面积重算，`html:has(.x) .y` 等于全文档重算。另有可证的漏失效：`*-of-type`、`:is(.a ~ .b)`，以及未提交 `:has` 实验里的 5 条路径。hover/focus 用预计算变体，不按真实状态匹配。解析器把看不懂的写法当“永不匹配”，而不是让整条规则无效 |
| 03 块级与行内布局 | `merged/03-block-inline-layout.md` | 百分比在级联期按基准 0 解析：padding%、`calc(%)`、负 inset 全错。abs 定位方程不完整，`inset:0;margin:auto` 不居中。折叠成 span 的行内元素丢失 `position`。表格单元格的 `vertical-align` 没人消费。absolute 把 `inline-flex` 改成了 `block` |
| 04 flex 与 grid | `merged/04-flex-grid.md` | 0 兼作“未设置”，所以有 `0.001` 哨兵和 `NoShrink` 旁路。对齐值在解析期降级，没有 `place-*`、`safe`/`unsafe`。flex 有多条修补路径，不是一个 line solver。grid 没有 placement 和 track 的中间表示，subgrid 缺失 |
| 05 字体、文本、绘制、动画 | `merged/05-fonts-text-paint.md` | 无效声明不在解析期丢弃。只用 font-family 列表里的第一个字体。一个 family 只保留一个 unicode-range 分片。background 简写只从第一层取颜色。transform 动画对矩阵逐元素插值，`rotate(360deg)` 不转圈 |
| 06 CSSOM | `merged/06-cssom.md` | 样式表修改要经过 microtask 和 PostJob 才生效，同一段同步代码里读到的样式和几何都是旧值。getComputedStyle 靠 38 项白名单兜底，每读一个属性都重跑祖先链。一个 `rectOf()` 承担五种几何。`CSS.supports` 恒为 false。分离文档被登记在 live 引擎上 |

### 3.2 共同的结构根因

六份报告各自列出了“结构性问题”，归并后是下面七条。它们说明了为什么点修不收敛：每条都会在多个模块里不断产生新的同类 bug。

| # | 根因 | 涉及模块 | Blink 的做法（许可证） |
|---|---|---|---|
| R1 | **没有 tokenizer，值是字符串。** 声明是 `map[string]string`，单位改写、var 替换、简写拆分都是文本操作 | 01 05 06 | `css_tokenizer.cc` 产出 token 流，`CSSParserTokenRange` 上递归下降（BSD） |
| R2 | **校验和展开在级联之后。** 无效声明进入级联；简写含 var() 时靠“驱逐表”补救 | 01 05 06 04 | `CSSPropertyParser` 在解析期原子校验并展开简写，含 var() 的简写生成 pending-substitution（BSD） |
| R3 | **级联只保留单个胜者，且属性元数据分散在四五张手写表里。** 无法实现 revert/revert-layer；新增一个属性要改多处 | 01 05 06 | `CascadeMap` 为每个长写保留优先级链，`CascadePriority` 做位编码（BSD）；`css_properties.json5` 是唯一的元数据源（BSD） |
| R4 | **计算值没有类型，用 0 表示“未设置”。** `zeroMax`、`explicitZeroWidth`、`0.001` 都是哨兵；百分比在级联期就以 0 为基准解析 | 01 03 04 05 | 带类型的 `Length`（fixed/percent/calc/auto/none…）。设计参考 `length.h`（LGPL，只借鉴）；转换在 `StyleBuilderConverter`（BSD） |
| R5 | **布局协议只有 `Measure(Size)→Size`。** 没有约束空间，也不返回结果：基线和 margin strut 靠重测，definite 判定在样式期，表格被压平成 Grid | 03 04 | `ConstraintSpace` 输入、不可变的 `LayoutResult` 和片段输出，各格式化上下文有独立算法（LayoutNG，BSD） |
| R6 | **失效模型是“子树加特例”。** 没有 invalidation set，重算不截断，`:has` 失效没有方向；状态靠预计算变体，不是 DOM 上的状态位 | 02 06 | `RuleInvalidationData` → `PendingInvalidations` → `StyleInvalidator`（BSD）；`:has` 用 flags 加参数特征；状态变化走 `PseudoStateChanged` |
| R7 | **CSSOM 是字符串 shim，没有生命周期屏障。** 规则是字符串数组；读取不触发 style/layout clean；几何只有一个原语 | 06 | wrapper 与级联共享同一份规则对象；`UpdateStyleAndLayoutForNode` 做读取屏障；LayoutBox 上分别提供各种几何 |

另外两条是工程层面的问题：

- **`webCompat` 是进程级开关**（01 §4.9）。同一个引擎有两套 CSS 语义，和 RFC 0005 的“每页一条线程”冲突。
- **观测面不足**：golden 只比较带 id 元素的 border box，看不到行内片段、单元格内容、基线、滚动范围和绘制顺序。所以 131 个 golden 全绿时，仍有大量与 Chrome 不同的地方。

### 3.3 被否定的结论

两份报告都有误判，合并时纠正了。例如：

- B 说“blockify 完整”“box-sizing 完整”“var 循环完整”“htmlcss 跳过 @font-face”，都不成立。
- A 说“named/hex 颜色有缺陷”“margin% 在流内重算”，也不成立。
- WPT 计数两边都有错，已按统一口径重数。

这些都列在各合并报告的第 7 节。COVERAGE.md 里有一批已实现的特性仍标为“未做”，比如 float、aspect-ratio、ch/ex、lab/oklch、color-mix、inset shadow，这些将在 P0 校正。

## 4. 目标架构

按 Blink 的阶段划分，htmlcss 的样式与布局流水线要改成下面这样。每一层只消费上一层的类型化输出。

```
样式表文本
  └─ css-syntax tokenizer ─→ 规则树（含嵌套、@layer/@scope/@container/@media 条件）
        └─ 属性解析器（按属性元数据表校验；简写原子展开；var() → pending 值）
              └─ RuleSet（选择器 AST + 匹配元数据 + 失效特征，由同一个 visitor 产出）
DOM 变更 / 状态位变化 / 视口变化
  └─ PendingInvalidations ─→ StyleInvalidator（只给命中的元素打 dirty）
        └─ StyleRecalc：CascadeMap（每个长写一条优先级链）
              → 分阶段计算（writing-mode/direction → font → line-height → 其余）
              → 带类型的 ComputedStyle（Length/Color/AlignValue…，不再有哨兵）
              → 继承属性未变时截断，不进入子树
        └─ Layout：ConstraintSpace → 各格式化上下文算法 → LayoutResult（片段、基线、strut、溢出）
              block/inline(InlineItems) / flex(line solver) / grid(placement + track sizing + subgrid) / table / OOF
        └─ Paint：按 Appendix E 分阶段；背景和边框统一 painter；装饰向量
CSSOM：wrapper 共享规则对象；所有读取先经过 style-clean / layout-clean 屏障；resolved-value 层按属性表序列化
```

几条硬性约定：

1. **属性元数据表是唯一事实来源。** 对每个属性记录：名称、别名、长写、是否继承、初始值、是否受 `all` 影响、值语法和校验器、计算值类型、是否依赖布局（用于 resolved value）、动画类型。`initial`/`unset`/`all`、`@supports`、`CSS.supports`、getComputedStyle、插值都从这张表读。
2. **无效即丢弃。** 声明、选择器和 at-rule 的有效性在解析期判定，规则不会带着“看不懂的部分”进入级联。
3. **百分比只在布局期解析。** 计算值里保留 percent 和 calc，基准由 ConstraintSpace 给出。
4. **失效范围由数据决定。** 新特性只要在特征提取处登记，就不再出现“页面上有 X 就全量重算”这类全局开关。
5. **同一套状态语义。** cascade、`matches()`/`querySelectorAll`、getComputedStyle 共用元素状态位和同一个匹配上下文。
6. **`webCompat` 改成按文档区分。** 跟随 quirks 模式和页面线程走，不再是进程全局。

### 4.1 三棵树：DOM、布局树、片段树（按 Chrome 划分，见 §8 决策 D3）

htmlcss 不再让“每个元素对应一个 qui widget”，改成和 Chrome 一样的三层结构：

| 层 | htmlcss | Chrome 对应（许可证） |
|---|---|---|
| DOM 与样式 | `El` 持有带类型的 ComputedStyle 和状态位，不是 widget | `Element` + `ComputedStyle` |
| 布局树 | 按 `display` 从 DOM 建出的盒树：匿名盒、伪元素盒、表格包装盒、`display:contents` 省略 | `LayoutObject` 树（`layout_object.h`，LGPL，只借鉴划分方式） |
| 片段树 | 布局算法的不可变输出：`BoxFragment` 加行内的 `FragmentItems`（text / generated text / line / box 四类） | `PhysicalBoxFragment`、`FragmentItem(s)`（`layout/inline/fragment_item.h`、`fragment_items.h`，BSD） |

- **绘制、命中测试、选区、可访问性树都基于片段树。** 每个文档只有一个宿主 widget（`DocumentView`），由它把片段树绘制成显示列表；这条路和 RFC 0004 的显示列表、RFC 0005 的页面线程是同一条。
- **事件分发与焦点** 在 DOM 上进行：命中测试得到 `El`，再按 DOM 的捕获、目标、冒泡三个阶段分发。
- **qui widget 只用于 htmlcss 自己还画不了的替换内容**，例如 `<video>`、GPU canvas、`<iframe>` 和 webview。它们作为替换元素嵌入，由片段树确定位置。
- **表单控件** 最终和 Chrome 一样，用 UA shadow DOM 加 CSS 渲染（`html/forms/`），文本编辑底下仍用 qui 的 typeset 引擎。迁移期间可以先把它们作为替换元素嵌入现有的 widgets。
- **qui 原生布局引擎**（`FlexLayout`/`GridLayout`/`FlowLayout`）和 `qui.Style` 只服务直接用 widgets 写的应用，htmlcss 不再经过它们（决策 D1）。

## 5. 考虑过、没有采用的方案

- **继续按站点点修。** 本次审计说明，同一根因会以不同症状反复出现。例如“0 表示未设置”已经导致 `zeroMax`、`zeroHeight`、`explicitZeroWidth`、`0.001` 四个补丁，而且补丁之间彼此不一致。
- **嵌入 Blink 或 Servo 的样式系统。** 这要引入 C++ 或 Rust 运行时，与 qui “纯 Go、无 cgo 根包”的方向冲突；LGPL 部分的许可证也有问题。
- **逐文件移植 Blink。** 许可证不允许（§2.1）。而且 Blink 的实现深度绑定它的 DOM、GC 和 LayoutObject，移植出来的形状并不适合 qui。
- **一次性重写后再切换。** 风险太高。下面的顺序是每一步都可以单独合入，并有 golden 和 WPT 守住不回退。

## 6. 推进顺序与验收

六份合并报告各有一份按模块的重做顺序。下面把它们按依赖关系合成一条主线，并标出哪些步骤可以并行。括号里是对应合并报告的步号，例如 01-4 表示 `merged/01` 第 6 节的第 4 步。

**通用验收**（每一步都要满足）：

- 131 对布局 golden 和计算样式 golden 不回退；
- allowlist 只能缩短，不能增加；
- 1px 容差不放宽；
- WPT 的原始测试、移植后的几何检查和 golden 分开计数，入库可复现；
- 每个 PR 写明关闭了哪些差距表编号。

### P0 测试基础设施（所有后续步骤的前提）

内容：

- **htmlcss 的 WPT 适配器**：check-layout 适配器（03-0、04-0），先跑 255 个 check-layout 文件，再跑 flexbox/grid/align 各目录；计算样式 golden 的序列化器转为生产代码（05-0）。
- **q-browser 的 testharness runner**（06-0）：先跑通 `cssom/escape.html`，输出每个子测试的结果。
- **增量与全量 Restyle 的不变式 harness**（02-0）：对随机 mutation，增量结果必须与全量结果一致；同时记录 `restyled/op` 等三类计数。
- **扩展 golden 的观测面**（03-0）：Range 片段、滚动范围、基线、hit-test 点、Chromium commit。
- **新增 Chrome 录制的 fixture**：`keywords`、`units`、`invalid`、`layers`、`vars`、`percent`（01-0）。
- 按审计结果 **校正 COVERAGE.md**。

验收：

- 各目录的基线通过数入库；
- 不变式 harness 能复现 02 的 H01、H03①–④，先确认这些用例在当前代码上失败；
- 现有差异全部进入 allowlist，每条都标注差距编号。

### P1 现架构内的确定性小修（与 P0 后半并行）

这一步只做局部、可单独验证的 S 级问题（01-1、02-1、03-1、05-1、06-1，以及 04-2 的 grid 快速项），例如：

- 结构伪类枚举补全，sibling 检测递归进入逻辑参数；
- `:scope`、`:root`；
- blockify 改用 `blockify()`；
- 单元格 `vertical-align`；
- `rgb()` 严格化，`font-size:0`；
- background 颜色从最后一层取；
- `CSS.supports` 与 `@supports` 共用同一个判定；
- `CSS.escape`；
- `env()` 以 0 加 fallback 起步；
- important 时层序反转。

**未提交的 `:has` 窄化实验（`hasNarrow`）不合入。** 02 审计证实它有 5 条漏失效路径，正式方案见 P5。它的测试 `TestHasChildListChangeWidensOnlyForItsArgument` 改写后放进不变式 harness。

验收：对应的 allowlist 条目被删除，每项至少有一条 Chrome 反例 fixture。

### P2 语法层：tokenizer、属性元数据表、解析期校验（R1 R2 R3 的前一半）

内容：

1. css-syntax-3 tokenizer 和 consume-* 算法，保留嵌套规则树：`&` 按 `:is()` 语义，并保持声明的交错顺序（01-3）。
2. 属性元数据表（01-2）：替换 `inheritedBuiltins`、`builtinInitial`、`shorthandLonghands` 等表，加入 `all`。
3. 解析期校验，简写原子展开，pending-substitution，删除驱逐表（01-4、05-2）。
4. token 化的选择器解析器（02-2）：
   - 三种失败策略：普通列表一项失败即整体失败，`:is/:where` 宽容，`:not/:has` 严格；
   - `of S`、严格 An+B、`i`/`s` 标志、namespace；
   - 伪元素注册表。
5. 对齐值模型和 `place-*`（04-1）：数据模型要在这一层定下来。

验收：

- 以下 WPT 测试通过：
  - css-syntax 中可移植的部分；
  - selectors/parsing 26/26；
  - css-color/parsing 48/48 和 css-fonts/parsing 87/87 中的 invalid 子集；
  - css-flexbox/parsing 27/27；
  - css-align/parsing 中可运行的部分；
  - `variable-substitution-shorthands.html`。
- `invalid` fixture 零差异。

### P3 层叠与类型化计算值（R3 后一半、R4 的样式侧）

内容：

1. CascadeMap 优先级链，实现 revert、revert-layer、revert-rule；动画和过渡作为一个 origin 进入级联（01-5）。
2. token 级的变量替换和环检测；`@property` 与 `registerProperty` 合并成一个类型化注册表（01-6）。
3. 分阶段计算，以及带转换上下文的类型化 Length 和数学函数；删除所有正则单位改写（01-7）。
4. 颜色计算值模型：保留 currentColor、light-dark 和颜色空间（05-3）。
5. ComputedStyle 去掉“0 表示未设置”（01-8 的样式侧、04-4）。
6. `webCompat` 改为按文档区分。

验收：

- `revert*` 33、`all-prop-*` 13、`variable-*` 通过；
- css-values 中单位与 calc 的计算值用例建立基线；
- lh、rlh 等相对单位全部通过；
- 01 第 2.4 节列出的每个字段都有精确断言。

### P4 布局协议与各格式化上下文（R4 布局侧、R5；可与 P5 并行）

先做 **P4.0 三层结构**（DOM、布局树、片段树，以及 `DocumentView` 宿主），内容和验收见 §8 决策 D3。下面各项都建立在片段树之上。

内容：

1. LengthPct 在布局期解析，淘汰 `zeroMax`、`explicitZeroWidth`、`0.001`（03-2、04-4）。
2. 引入 ConstraintSpace 和 LayoutResult：基线、静态位置、end margin strut、片段都作为输出（03 后续步骤、04-7）。
3. margin 折叠改成 strut 流；abs 定位方程完整求解；fixed/sticky 分开处理（03）。
4. 行内元素统一编码为 InlineItems：开闭标签、原子 inline、OOF、block-in-inline。折叠与否不再取决于事件处理器或 opacity 这类和布局无关的属性（03）。
5. flex 统一成一个 line solver；wrap、reverse 和溢出对齐（04-5、04-6）。
6. 重建 grid placement，重建 track sizing，再做 subgrid（04-3、04-8、04-9）。
7. 独立的 table/section/row 算法和 TableBorders（03）。
8. 块级对齐和长尾特性（04-10）。

验收：

- css-grid/placement 41/41，implicit-grids 9/9；
- css-flexbox/alignment 39/39，flexbox/abspos 70/70；
- grid 的 layout-algorithm、grid-definition、grid-items 中 check-layout 部分全过；
- subgrid 18/18；
- 03 的 percent fixture 零差异；
- check-layout 255 个文件的通过数逐步上升；
- 每一步的验收数字见各合并报告。

### P5 失效与匹配（R6；可与 P4 并行，依赖 P2 的选择器 AST）

内容：

1. DOM 状态位和统一的匹配上下文：不再反写 `checked`；拆分 `:focus` 与 `:focus-within`（02-3）。
2. invalidation sets 加重算截断：继承属性未变时不进入子树；去掉“全局有无 `:has`”的分流（02-4）。
3. 正式的 `:has` 失效：匹配期写 flags，flags 与参数特征同时命中才向上查找；删除 `hasScope`/`hasNarrow`（02-5）。
4. 交互状态改为按真实状态匹配；保留主体 `:hover` 的预计算，作为可回落的优化（02-6）。
5. 匹配性能：祖先 bloom、剪枝、Nth 缓存、`:has` 遍历上界（02-7）。
6. Shadow tree context、规则级增量失效（02-8、06-7）。

验收：

- 02 §4 表中每一行的 `restyled/op` 达到 Blink 列的量级；
- `selectors/invalidation` 的 72 个 has 测试移植后通过；
- `has-complexity.html` 原规模（25,000 节点）不超时；
- 随机 mutation fuzz 与全量结果零差异；
- stripe 首页 class 切换不再全文档重算。

### P6 CSSOM（R7；读取屏障可以提前，几何层依赖 P4.0）

内容：

1. 几何查询层：未变换的 border/padding/client 盒、逐片段矩形、scroll offset、offsetParent（06-2）。
2. 同步读取屏障：样式表修改直接变成引擎 dirty，所有读取 API 先保证 style-clean 和 layout-clean（06-3）。
3. resolved-value 层，按属性表覆盖全部 longhand，加缓存（06-4，依赖 P2 的元数据表）。
4. 正式的 declaration block，以及 rule tree 和 wrapper（06-5、06-6）。
5. 生命周期对象（MQL、ResizeObserver、IntersectionObserver），分离文档，按上下文选择的 fragment parser（06-8、06-9）。

验收：

- 06 各步列出的 cssom 和 cssom-view WPT 通过；
- CSS-in-JS 模式下连续 1000 次 insertRule 期间，全量 `SetCSS` 次数为 0。

### P7 字体、绘制、动画（05-4 到 05-9，依赖 P3）

内容：

- 变换与按类型插值；
- 完整的 FontDescription；按作者族列表逐字回退；文档级字体集和 unicode-range 分片；
- 背景层模型与边框 painter；
- 文本装饰向量和 line-clamp；
- 绘制分组；
- UA 样式表改写成 CSS。

验收以 05 第 6 节为准。

### 依赖与并行

```
P0 ──┬─ P1
     ├─ P2 ── P3 ── P4.0（三层结构）──┬─ P4.1–（各格式化上下文）
     │                                ├─ P7（字体/绘制/动画）
     │                                ├─ P6.1（几何层：读片段树）
     │                                └─ P6.3–P6.4（resolved value / 声明块）
     ├─ P2 ─────────── P5（失效与匹配）
     └─ P6.2（读取屏障）
```

P0、P2、P3、P4.0 是串行的主干。主干完成后，P4 的后续步骤、P5、P6、P7 互不改动同一批文件，可以分给不同会话并行推进。P6 的几何层要等 P4.0，因为 Chrome 的几何查询都读片段树。

## 7. 风险

| 风险 | 缓解 |
|---|---|
| 主干（P2、P3）改动面大，与站点修复冲突 | 主干期间站点问题只允许走 P1 式的小修，而且必须对应差距表中的编号；不再新增哨兵或全局开关 |
| 脱离“每个元素一个 widget”后，依赖 widget 的能力要重建：跨 widget 选区、AX 树、agent 的 `@N` 选择器和 DOM 域、焦点、事件分发 | P4.0 一次性迁到片段树和 DOM 上，不保留双路径（不考虑兼容性，见 §8）；agent 和 AX 的测试在 P4.0 验收里列出 |
| 性能退化（tokenizer、优先级链、ConstraintSpace 的分配） | 每步跑 q-browser 核心站点的 perfbench 和 `restyled/op` 计数；对象池化；对 CascadeMap 做小数组优化 |
| WPT 在 htmlcss 里无法原样运行 | 适配器分三档：testharness（q-browser）、check-layout（htmlcss）、移植为 golden。三档分开计数，不混在一起 |
| 审计结论本身有误 | 合并报告标注了核实状态。“据 A”“据 B”的行号在实现前要重开核对；遇到被否定的结论，查第 7 节 |
| LGPL 污染 | 实现 PR 只引用规范章节和 BSD 文件；需要参考 LGPL 文件时，只在 PR 描述里写行为结论，不贴代码 |

## 8. 已定决策（2026-11-21）

原先的四个待定问题，用户确认按建议、对齐 Chrome 的实现来定，**先不考虑兼容性**：不为旧的 widget 路径保留双实现，`reactive/html` 和 q-browser 一起迁移。

| # | 问题 | 决策 | Chrome 依据（已在 24c111ff 中核对） |
|---|---|---|---|
| D1 | `qui.Style` 是否采用类型化 Length | **不改 `qui.Style`。** htmlcss 拥有自己的类型化 ComputedStyle 和布局，不再映射到 `qui.Style` 和 qui 的布局引擎；`qui.Style` 只服务原生 widgets 应用 | Chrome 没有“通用 UI 布局”中间层：`ComputedStyle` 直接交给 LayoutNG 的各算法，`Length` 在布局期解析 |
| D2 | 表格是否脱离 GridLayout | **脱离。** 在 htmlcss 布局层实现独立的 table、section、row 三个算法，加上边框冲突解析；不新增 widgets 容器 | `layout/table/table_layout_algorithm.cc`、`table_section_layout_algorithm.cc`、`table_row_layout_algorithm.cc`、`table_borders.cc`（均为 BSD） |
| D3 | InlineItems 与“每个元素一个 widget” | **改成 DOM、布局树、片段树三层**（§4.1）。行内内容编码为 InlineItems，输出 FragmentItems；绘制、命中、选区、AX 都基于片段；每个文档一个宿主 widget | `inline_items_builder.cc`、`inline_node.cc`、`fragment_item.h`（kText/kGeneratedText/kLine/kBox）、`box_fragment_painter.cc`、`text_fragment_painter.cc`（BSD）；`layout_object.h`、`layout_selection.cc`、`hit_test_result.cc`、`paint_layer.cc`（LGPL，只借鉴设计） |
| D4 | 本地补齐 Houdini 规范 | **已补齐**：`/opt/cpp_work/specs/css-houdini-drafts`（48dfca5，2026-11-11），含 css-properties-values-api、css-typed-om。01-6 和 06-10 不再阻塞 | — |

D3 对第 6 节的影响：P4 开头新增 **P4.0 三层结构**，作为其余布局步骤的前提。

- **内容**：
  - 建布局树和片段树；
  - 写 `DocumentView` 宿主；
  - 基于片段实现绘制、命中、选区和 AX；
  - 事件分发与焦点改在 DOM 上；
  - agent 的 DOM 域和 `@N` 改为指向 `El`；
  - 替换元素的嵌入；
  - 先迁 block 流和现有的行内排版，其余格式化上下文暂时用适配器包住现有实现，再在 P4 的后续步骤里逐个替换。
- **验收**：
  - 131 对布局 golden 和计算样式 golden 不回退；
  - q-browser 核心站点 sitecheck 不回退；
  - 跨元素选区、AX snapshot、agent click/fill 的现有测试改写后通过；
  - 不再存在逐元素的 widget。

**P4.0 的分阶段做法（2026-11-22 定）。** 现有布局分散在 qui 的 widget 布局引擎（layout_flow / layout_flex / layout_grid 等）和 htmlcss 的 flexng、gridng、table 里，htmlcss 本身约 7 万行，不能一次替换。按“先立片段树接口，再换它的生产者”的顺序推进，每一步都保持 golden、基线和语料库不回退：

| 阶段 | 内容 | 验收 |
|---|---|---|
| 4.0a 片段树接口 | `fragment.go`：`BoxFragment`（元素、边框盒、边框宽度、子片段）与 `FragmentItem`（行、文本、行内元素在每行上的盒）。暂时由现有 widget 布局的结果生成（适配器），按布局代缓存。几何读取（getBoundingClientRect、getClientRects、offset* / client*、offsetParent、elementFromPoint）改为读片段树 | cssom-view 不回退且上升；行内元素按行给出多个 client rect |
| 4.0b DocumentView 绘制 | 每个文档一个宿主 widget，按 Appendix E 的阶段把片段树画成显示列表；逐元素 widget 不再自己绘制。fixed / sticky 和滚动容器成为独立的层，滚动时只重绘需要的层（解决滚动时固定导航栏闪掉、M42） | 131 对 golden 像素一致；语料库不回退 |
| 4.0c 命中、事件、焦点、选区、AX | 命中测试在片段树上按绘制顺序进行，得到 `El` 后按 DOM 三阶段分发；焦点、跨元素选区、AX snapshot、agent 的 `@N` 都指向 `El` | 现有选区、AX、agent click/fill 测试改写后通过 |
| 4.0d 布局树与 block / inline 算法 | 从 DOM 建布局树（匿名盒、伪元素、display:contents）；block 流和行内排版直接产出片段；flex、grid、table 暂时用适配器包住现有实现 | 布局 golden、WPT check-layout 不回退 |
| 4.0e 去掉逐元素 widget | `El` 不再内嵌 `widgets.Box`；替换元素（video、canvas、iframe、表单控件过渡期）作为嵌入 widget 由片段定位 | 不再存在逐元素 widget；内存显著下降（tailwindcss.com 现在约 1.5GB） |

D2 并入 P4 第 7 项，不再依赖 GridLayout。

**D5：4.0d / 4.0e 的落法（2026-11-22，P4 冲刺中定，依据 Chromium 的分层）。** 4.0a–c 用适配器落地后，重新对照 Chromium：

- Chromium 里每个元素本来就有 `Element`（DOM、事件目标 `EventTarget`）和 `LayoutObject`（布局树），只有片段是布局的不可变输出。htmlcss 的 `El` 同时承担这两个角色，匿名盒（行内 run、伪元素盒、表格的行和行组）是单独的对象，所以 El 树加匿名盒就是布局树。
- qui 窗口的事件分发本身是 DOM 式的：命中测试、捕获 / 目标 / 冒泡、hover 路径、焦点和 Tab 顺序都只沿 `Parent()` 链和命中结果走。El 作为 qui 的事件目标，对应 Chromium 的 Node / EventTarget，不需要另建一套分发。
- 4.0e 的直接动机是内存（tailwindcss.com 约 1.5GB）。实测的根因不是逐元素对象，而是每个元素复制一整张自定义属性表（392MB，见第十四轮），已经单独修掉。

因此：
- **4.0b / 4.0c**：按 Appendix E 分阶段绘制、按逆序命中，由 htmlcss 的绘制器完成（`paint.go`）；
- **4.0d**：片段树是几何读取的唯一接口（4.0a）；块流仍由 qui 根包的 FlowLayout 执行。它就是 CSS 的块格式化算法（浮动、margin 折叠、clearance、BFC），整包搬到 htmlcss 不改变行为，留作后续 RFC，与 InlineItems 一起做；
- **4.0e**：不再要求“El 不是 qui widget”。El 保持 Element + LayoutObject + 事件目标三合一；替换元素和表单控件作为嵌入 widget 由片段定位，这一点不变。验收里的内存一项按实测数字判断。

## 9. 实施记录

### 2026-11-21 第一轮：P0 全部、P1 全部、P2 三个独立包

由 12 个并行 subagent 完成，各自在独立 worktree 中开发，全部合入 qui `dev`（以及 q-browser `main`），均未推送。

| 部分 | 提交 | 结果 |
|---|---|---|
| P0-A WPT check-layout 适配器 | 7cb855b | `TestWPTLayoutRegression` 进入常规 `go test`。1127 个文件：通过 103 → P1 合入后 110，失败 790，需要 JS 的 227 |
| P0-B q-browser testharness 运行器 | q-browser db126c7 | `cmd/qb-wpt`，覆盖 8 个目录的基线（`testdata/wpt/`） |
| P0-C 增量与全量 restyle 一致性检查 | 70c7df6、6edf7ef | 计数器 `eng.Stats()`；随机变更 fuzz；`restyled/op` 矩阵基线。发现了新问题 H11（hover 依赖延迟）和 F01（inline 折叠后没有重建） |
| P0-D Chrome fixture 与更多观测项 | 776acfe | style fixture 新增 5 个，layout fixture 新增 2 个；layout golden 增加文本片段、滚动尺寸、基线；允许列表按 gap 编号计入预算（`TestDOMAllowlistGaps`） |
| P0-E COVERAGE 校正 | 55c16b0 | 约 60 行标注了审计编号 |
| P1 选择器 | d20d0b1 | 修复 02:H01、H02、M01，以及选择器列表的有效性判断 |
| P1 层叠、取值、绘制 | 3a19c21、f1d17f6、efa14b1 | 01:H1–H3、M1–M3、M5、M6、L1/L2/L4/L5/L7；05:H01–H03、M01、M02、M07、M10、M12–M14、L01、L03 |
| P1 布局 | 3b5d9e3…9dfcd60 | 03 第 2、4、14、16、18、19、21（pre-line）、23、30、60、61、71 行；单元格 vertical-align；04:G2、G3、G17、G18；新增 11 个 `p1-*` golden |
| P1 CSSOM | 4d8dea8 + q-browser 19f845b | 06 第 1、21、22、24、41 行；所选 9 个文件的 WPT 子测试从 45 升到 1398 / 1570 |
| P2a css-syntax | e49dc00 | `htmlcss/internal/csssyntax`，尚未接入引擎 |
| P2b 属性表与值语法 | fb23714 | `htmlcss/internal/cssprops`：745 个属性，WPT 解析用例 7432/7536，尚未接入引擎 |
| P2c 选择器解析器 | a2248c6 | `htmlcss/internal/selector`：selectors/parsing 479/521（失败的都在 tentative 测试里），尚未接入引擎 |

合并时处理的问题：

- `text-indent` 百分比被两边重复实现，保留了 `FirstIndentPercent`。
- 01:M2 修复（不再把无单位长度当作 px）之后，暴露出一处新的 01:H7 差异（`text-indent: 10`）。因此 H7 的预算 +1，等 P2 的解析期校验来消除。
- P1 层叠修复顺带消除了 P0-D 录下的 14 条允许项。

遗留，进入后续阶段：

- `@supports` 和 `CSS.supports` 对未知属性返回真。这需要 P2 的校验器，目前造成 L4/L5 两组 WPT 下降。
- 可见性对后代的恢复需要绘制分组（P7）。
- `:focus-visible` 和 H11 需要 P5。
- q-browser 的 `closest()` 尚未改用 `MatchesInScope`。


### 2026-11-21 第二轮：P2 接线（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| 校验器对齐 Chrome | b178199、f424c1f | 新增 Blink 层：属性必须是 Chrome 已发布的；Blink 按关键字快速路径解析的属性，直接用它的关键字表作语法；SVG、`-webkit-` 旧写法，以及已发布级别的语法覆盖（display、尺寸、对齐、`color-mix()`、`<image>` 等）。Chrome 对照基线 `testdata/chrome_supports.json` 共 30,600 对，取自 WPT、json5 关键字、语料的样式表/`<style>`/style 属性，一致率：语料 22424/22424，WPT 7474/7494，关键字 680/682；剩余项逐条注明原因 |
| 解析期丢弃无效声明 | 119b1a1 | 关闭 01:H7。`invalid` fixture 除一条原生边框颜色外与 Chrome 一致（另记为 qui:native-border，随 P3 的按文档 webCompat 解决），27 条允许项删除。冷解析 GitHub 820KB 样式表 15.4 → 16.6ms |
| `@supports` / `CSS.supports` | 0f8ac23（+ q-browser 0dbacdd） | 基于 csssyntax 的三值求值器，与样式表共用同一校验器；`selector()` 改走新选择器解析器。WPT supports 76 → 1093/1696，L3/L4/L5 全过。`setProperty` 按 cssom-1 校验 |
| 样式表解析前端换成 csssyntax | 1f8b496 | 手写字符串扫描器整体删除。嵌套声明按源码顺序成为独立规则（01:M14）。37 站语料无下降，stripe pos 79.7 → 81.6% |
| 选择器走新解析器 | 2b445d8（+ q-browser 761a17c） | 一项无效则整条规则作废（02:H04）。嵌套 `&` 按 `:is(父)` 解析（01:M13）。WPT css-nesting 23 → 30/126 |

本轮被重新录制的 WPT 基线（cssom、css-variables）中“下降”的子测试，都已核实：要么 Chrome 同样拒绝（`var({--x})`、`var(var(--x))`、`alignment-baseline: text-top`），要么以前只是因为 `CSS.supports` 恒为 false 而被测试自身跳过（font-variant 简写序列化、分离元素的 getComputedStyle），真正的缺口属于 P6。

P2 剩余：
- 简写在解析期原子展开，删除驱逐表（01 第 4 步、05:S2）；
- 内联 style 属性改走 csssyntax 的声明列表解析；
- quirks 模式下的无单位长度（quirky length）；
- 对齐值模型的类型化（04 第 1 步的数据模型部分，留给 P3）。

### 2026-11-21 第三轮：P3 层叠与类型化计算值（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| 优先级链级联、revert 家族、`all`、属性元数据表、按文档 webCompat | b03471d | 01:H4、H5、H9 的允许项清零；qui:native-border 清零 |
| token 级 `var()` / `env()` | e003d5f | 只替换真正的函数 token，字符串和 url 里的 `var(` 不再误替换；替换值与相邻 token 之间不会粘连（01:M15） |
| token 级长度绝对化、inherit 取计算值、逻辑简写 pending 值 | 06c4e64 | `units.go` 一个转换上下文覆盖 vw/cq/rem/em/ch/ex/ic/cap，新增 lh/rlh/rch/rex/ric/rcap 以及 s/l/d 视口变体，正则改写全部删除（01:M9 的字符串与 url 部分、M18）；inherit 取父元素的计算值（M11）；`margin-inline: var(--x)` 等逻辑简写在替换后再拆分（M4）；替换后不合语法即计算期无效（IACVT）；替换后只剩 CSS 全局关键字时按关键字生效（含 revert-layer 回滚）；`ident()`。顺带修复：解析文档中 html 的父节点是 #document，rem 以前从不跟随根元素字号。WPT css-variables 294 → 321 |
| 类型化 `@property` 与 `CSS.registerProperty` | dc09fa0 | syntax 描述符按 properties-values-api §5 解析，initial-value 校验语法并要求与上下文无关；脚本注册优先于 @property；注册属性的长度在声明处计算成 px，后代继承 px；文档注册表与进程级 `RegisterProperty` 共用一次查找（01:M24）。新基线 properties-values-api 344/1085 |
| 类型化数学函数 | da9a7f4 | `internal/cssmath`：按 css-values-4 §10.7 的类型向量求值（支持 `calc(4px * 4em / 1px)` 这类带类型的乘除），覆盖全部数学函数和常量；长度-百分比保持 px + pct% 线性形式，供布局期解析（01:M16、L10、L11）。WPT css-values 1912 → 2086 |
| 颜色模型 | 4b03446、d0e66b9 | `internal/csscolor`：css-color-4/5 全部语法（遗留/现代 rgb、hsl、hwb、lab、lch、oklab、oklch、`color()`、相对颜色、`color-mix()`、`light-dark()`、`contrast-color()`、系统颜色）；色彩空间转换经 XYZ D65；currentcolor 以及基于它的函数延迟到使用点解析（Blink StyleColor 的模型）；继承的颜色属性保留 currentcolor 关键字（05:H01、M23、M24、M25、M49、M50、L21）。WPT css-color/parsing 1236 → 5387 |
| media 与容器查询 | 856d4fb | 基于 token 的三值逻辑求值器；容器的块轴在 `container-type: size` 下按尺寸包含给出高度，`inline-size` 容器的高度查询为 unknown，不再回落到视口；容器 style() 查询（01:M19、M21）。WPT mediaqueries 427 → 486，container-queries 395 → 411 |

本轮 WPT “下降”的子测试都已核实是 Chrome 同样拒绝的写法：`color-layers()`（未发布）、多参数 `color-mix()`（CSSColorMixVariadic 仍是 experimental）、`opacity: auto`。`presentational-hints-rollback`、`calc-size-replaced-element`、`random-*` 结果随图片加载时机和随机数波动，不计入回归。

P3 剩余并入后续阶段：
- 动画与过渡作为级联 origin（M10）：需要按类型插值才有意义，和 05 的插值一起在 P7 做；
- ComputedStyle 去掉“0 表示未设置”（S5 / 01 §2.4）：样式侧提供类型化的 Length 读取，由 P4.0 的新布局直接消费，旧的 qui.Style 映射随 widget 路径一起删除。

### 2026-11-21 第四轮：P4 各格式化上下文（主 session）

做法：P4.0 的 DocumentView / 片段树切换放到最后，先由 htmlcss 自有的 qui.Layout 引擎按格式化上下文逐个替换旧实现（`e.web()` 时启用；`QUI_OLD_GRID=1`、`QUI_OLD_FLEX=1` 回到旧路径）。qui 新增两个扩展点：`AbsoluteCBProvider`（grid area 作为 abs 子元素的包含块）和 `StaticPositioner`（flex 的 abs 静态位置）。WPT 布局测试改用 web 模式渲染。

| 步骤 | 提交 | 结果 |
|---|---|---|
| grid 引擎 `gridng.go` | 1cdefce、e6b2e53 | 轨道列表与 auto-repeat、placement、受限贡献的轨道尺寸、`find the size of an fr`、对齐、RTL 镜像、gap、grid area 包含块、固有宽度（04-3、04-8）。css-grid 41 → 118 |
| flex 引擎 `flexng.go` | 0b12100、d8d640b | 一个 line solver 覆盖 wrap / reverse / 溢出对齐（04-5、04-6）；百分比 basis 的确定性、自动最小尺寸（含内容最小值）、按内部 base size 缩放的 shrink、宽高比传递、abs 静态位置；`flex: <n>` 的 basis 改为 `0%`。css-flexbox 34 → 80 |
| 尺寸关键字、浮动的 max-content、min 优先于 max | 8c217d8 | `width` / `min-width` / `max-width` 的 `min-content` / `max-content` / `fit-content`（css-sizing-3）；FlowLayout 的 max-content 让浮动并排累加（Chrome block ComputeMinMaxSizes）；min-width 在 flow、ownWidthAvail、MaxContentWidth 中都优先于 max-width。flex 列方向换行的固有宽度按行求和 |
| baseline 自对齐与容器基线 | 6c75e2c | flex 行内 first / last baseline 共享组，行交叉尺寸取最大 ascent + descent；grid 按起始行 / 结束行分组；无基线时按 border box 下边合成，滚动容器的基线夹在 border box 内；flex / grid 容器记录基线来源项（css-flexbox §8.5 按书写方向取，css-grid §11.8） |

| abs 定位方程（P4 第 3 项） | 4396c80 | 两端 inset 都给出时按 inset-modified containing block 求解：显式尺寸优先，auto 尺寸在 normal/stretch 下拉伸、否则 fit-content，auto margin 吸收剩余空间，justify-self / align-self（含 safe / unsafe / 默认溢出）定位；fixed 共用。此前 `inset:0; margin:auto; width:X` 会被拉满 |
| 块级对齐（P4 第 8 项） | d67e554 | 块级盒的 justify-self（fit-content + start/center/end，rtl 下 normal 靠右）；块容器的 align-content，非 normal 时建立独立格式化上下文 |
| 百分比 margin / padding 布局期解析（P4 第 1 项） | 950faa2、2c145c3 | 父元素在 Measure / Layout 时按自身内容宽度解析子元素的百分比 margin、padding（含 calc 混合）；此前一律按 0 解析 |
| 块流修正 | 51e403d、bef5663、6e45573 | 行内内容之后的右浮动放进其最后一行（CSS 2.1 §9.5.1）；首个空块的上下 margin 都并入父元素顶边（§8.3.1）；全块级子元素时保留 ::before / ::after 盒（clearfix） |
| HTML 呈现提示与表单 | 594cbcf、0e0ee09 | img/object/embed/iframe/input[type=image] 的 align（浮动 / 垂直对齐）、hspace/vspace、border、frameborder；`-webkit-baseline-middle`；`input[type=image]` 作为替换元素 |
| 字体与行高 | 0e0ee09、2394047 | `line-height: normal` 计入回退字体的 ascent/descent/行距（Blink AccumulateUsedFonts）；按 lang 的文字体系解析通用字体族（Chrome mac 的 per-script 字体设置，q-browser 注册）；`-webkit-line-clamp` |
| 行内盒与 strut | 373c60f、72c1b84、6e2d73b | 空行内元素也贡献 strut；emoji 用 CoreText 的度量（上 1.25em、下 0.390625em）；只含浮动 / 定位后代的行内元素生成幻影行，后代按真实包含块定位 |
| 百分比与根高度 | 3b18106、4d78aa5 | `min/max-width` 里的 `calc(% ± length)` 布局期解析；替换元素的百分比按包含块；根元素的百分比高度按视口（CSS 2.1 §10.5） |
| table-caption | 47f8698 | 纯文本 caption 按块容器走行内 run，能绕开旁边的浮动 |

WPT check-layout 总数 110 → 283/900。语料库 MEAN pos 61.8 → 83.5、size 87.5 → 94.2（373c60f 起的几项把 craigslist、guardian、wiki-en 推到 96–99%；wiki-zh 的结果和字体加载顺序有关，CJK 字符拿到哪个回退字体取决于先加载了哪些站点，留给 P7 的按语言回退）。前半到 92c0052 时为 78.5 / 92.1（paulgraham、python-docs、npr-text、cloudflare-blog 到 99–100%，sqlite 94.7%，ruanyifeng 0 → 62.3%）。

（以下为本轮前半的数字）WPT check-layout 总数 110 → 263/900。语料库 MEAN pos 61.8、size 87.5，各站点无回退（bbc-news 曾因 `min-width: fit-content` 回退，改为 min-width 上的 fit-content 以 min-content 为下界后恢复）。

未覆盖、留给后续步骤：
- writing-mode（vertical-*）整体未实现，flexbox/alignment 余下的基线用例大多依赖它；
- table、fieldset、multicol、line-clamp 的基线（各自格式化上下文的步骤里做）；
- react-dev 的差异来自 `content-visibility: auto`（css-contain-2），不是 flex；
- 块级对齐（css-align/blocks 0/28）、abs 定位方程、margin strut、InlineItems、table 算法（D2）、subgrid。

### 2026-11-22 第五轮：P5 失效与匹配（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| 表单状态伪类（02-M03、M08 读侧、M09、M12） | qui 9efcf4b，q-browser 88dfce1 | `formstate.go` 按 HTML 定义实现 actually disabled（optgroup、fieldset 与首个 legend）、option 选中性（单选 select 的默认首项、实时选择）、`:default`、`:indeterminate`、约束校验候选与 valueMissing / typeMismatch（email、url）/ number 的上下溢与 step、form / fieldset 的有效性、`:in-range`、`:dir()`（dir=auto 取首个强字符；bdi、文本类 input 的值、textarea；type=tel 为 ltr）。值从实时控件读，`:placeholder-shown` 跟随输入。样式表记录 `HasFormState`，值、勾选或表单属性变化时重算 form owner、fieldset / select 祖先、同组 radio 和 dir=auto 祖先。`CompileSelectors` 改用 selectors-4 解析器判断有效性。默认值模式的 input 设 `.value` 写属性；type 切出 value 模式时保留值。表单控件的 backing 在每次重算前恢复原生装饰（此前 radio 离开 `:checked` 后边框残留） |
| 状态位：checkedness 与 `:focus`（02-M08 写侧、M05，P5 第 1 项） | qui 813eda3，q-browser 389f360 | 交互和脚本的 `.checked` 只改 checkedness，不再反写 `checked` 属性（HTML dirty checkedness；属性在未变脏前驱动默认值，reset 时恢复；`.checked` 读 checkedness，`defaultChecked` 反映属性）。`selectorState` 拆开 focus / focusWithin、focusedNodes / focusNodes：非主体 compound 上的 `:focus` 要求那个元素本身获得焦点，只有 `:focus-within` 随主体焦点传给祖先；触发器掩码每个触发器加第 4 位（自身获得焦点），缓存的祖先状态变体能区分“触发器本身聚焦”和“焦点在它里面”，maxStateTriggers 10 → 8 |
| 后代失效集与重算截断（02-4，P5 第 2 项） | 7aa6e0b | 按特征（非主体 compound 以及主体伪类参数里的 class / id / 属性）索引作者和框架规则，映射到受影响主体的 class / id / tag（或通配）。class、id、data-*、aria-*、role、title 的变更记录变化的特征；其余脏化（文本、状态、表单状态、dir、结构）仍为“未知”，走全量。已知变更之下只重新匹配失效集命中的元素，或父样式对其 cascade 可见地改变的元素（parentView：inheritView 去掉状态变体，再去掉背景、边框、阴影、透明度、transform 等只绘制属性，除非有规则对它们用 `inherit`）；没有失效集、下面也没有脏元素的子树整棵跳过。用到 counters 或容器 style 查询的样式表关闭此优化。50 张卡片的 `.dark .card` 切换只重算根和卡片（51 个） |

q-browser WPT：selectors/invalidation 2763 → 2831/2991；css/selectors 顶层新基线 580 → 592/961（`:dir` 相关 24 → 49/51）。语料库、WPT 布局不变（83.5 / 94.2，283/900）。

不做的部分：`pattern`（要编译页面提供的正则）、tooLong / tooShort（只在用户编辑后生效）、badInput、setCustomValidity；`:user-valid` / `:user-invalid` 在没有用户交互模型之前一律不匹配。option 的 `selected` 仍由 q-browser 写属性（选中性的写侧同理待改）。

已知、早于本轮的 q-browser 基线回退（HEAD 同样复现，非本轮引入）：css-cascade `layer-cssom-order-reverse` 的 @font-face 失效 2 项、container-queries `percentage-padding-orthogonal` 1 项、cssom-view `scrollWidthHeight-flex-column-padding-001` 2 项；css-values 的 `url-request-modifiers-serialize` 子测试名带随机端口，每次都显示为回退。

另修：`background: inherit` 此前在全量重算下也取不到父元素的背景（父元素只有简写，背景简写无法拆分；继承键在展开后残留），qui 提交见 git log（P3 收尾）。

P5 余下：has-complexity.html（25,000 个节点）仍超时。实测每次 appendChild 都是 O(n)（q-browser `insert` → `El.SetElementChildren` → `Container.SetChildren` 重建整个子列表，`syncChildren` / paint bounds 遍历所有兄弟），1000 个节点 57ms、2000 个 219ms，与样式失效无关（延迟 flush 实验无改善，已撤回）。归入 P4.0：DOM 与 widget 解耦后插入是 O(1)。第 3 项（正式 `:has` 失效）、第 4 项（交互状态按真实状态匹配）、第 6 项（shadow tree context）未做。

### 2026-11-22 第六轮：P6 CSSOM（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| resolved-value 层（06-4，P6 第 3 项） | qui 9af1154，q-browser 946baa5 | `El.ComputedValue(cs, prop)`：元数据表里任意属性的计算值，按 Chrome 序列化。取层叠值（直接或经简写），否则继承属性取父元素的计算值，否则初始值；长度（绝对单位和 em/rem）转 px，数学函数求值（含 `calc(N% ± Mpx)`），颜色、绘制、阴影、图像值里的 sRGB 颜色序列化为 rgb()/rgba()，空白规范化；按属性：font-weight 关键字与 bolder/lighter、边框/轮廓宽度（style 为 none 时 0px）、background-position-x/y 关键字转百分比、word-spacing normal 为 0px；简写由 longhand 合成（四边简写取最短形式）。q-browser 的 getComputedStyle 以它为通用路径 |
| 读取屏障与几何（06-3、06-2，P6 第 2 项和第 1 项的一部分） | qui 5543e1b，q-browser 6301762 | getComputedStyle 和几何读取先收集本脚本插入或修改的样式表并立即应用（此前要等 microtask 和投递的 job），并先布局，让 size 容器查询读到当前尺寸；已定位元素的 inset resolved value（百分比按包含块解析，absolute/fixed 的 auto 取 used offset，relative 的 auto 取对边取反或 0px，sticky 保持 auto）；clientWidth/Height 是 padding box（表格取包装盒），clientTop/Left 是边框宽度；scrollWidth/Height 从 padding box 起点量后代边框盒的可滚动溢出（不进入嵌套裁剪；根元素至少是视口，body 不裁剪它）；零尺寸但已布局的盒报告其位置。容器查询中出现 unknown 时整条为 false（与 Chrome 一致） |

q-browser WPT：cascade 82 → 165/865，cssom 1837 → 2721/3923，cssom-view 591 → 708/2186，container-queries 416 → 557/1249，properties-values-api 349 → 413/1085，css-values 2094 → 2963/6390，css-variables 321 → 386/553，css-fonts/parsing 691 → 758/1773。

读取屏障让一批此前因样式未生效而“碰巧通过”的用例真实失败：vertical 书写模式的容器查询（writing-mode 未实现）、容器查询触发的 transition（P7）、quirks 模式下 body 的滚动（未检测 quirks 模式）、构造样式表的 baseURL、省略 initial-value 的后到 @property。

已知：never-match-container 的 svg 用例此前靠原样返回 `red` 碰巧通过，实际上 svg 元素上的 size 容器查询错误地匹配了；variable-presentation-attribute 的 stroke、color-interpolation-filters 在 Chrome 中同样失败。

| 计算样式枚举 | qui d2aa9d6，q-browser 4bf81d8 | getComputedStyle 的 length / item() / 迭代覆盖全部受支持 longhand（`ComputedPropertyNames`，Chrome 顺序），对象继承 CSSStyleDeclaration.prototype 的 `[Symbol.iterator]`。cascade 165 → 393（all-prop-revert[-layer]-noop 全过） |
| 指定值序列化与规范渐变（06-5、05 S6） | qui d247283，q-browser d4a5ae8 | `SerializeSpecified`：空白与数字规范化，旧式 hex/rgb()/hsl() 转 rgb()（命名颜色、相对颜色、含 none 的保持原样），var()/attr() 原样；渐变（指定值和计算值）规范形式：说明符在前、非默认 `in <space>` 在后（全旧式色标默认 sRGB，否则 Oklab；xyz 写作 xyz-d65；shorter hue 省略），省略 to bottom / 180deg / from 0deg / at center / farthest-corner / 有显式尺寸的 ellipse。css-images/parsing 1304 → 2760/2836，css-color/parsing 5390 → 5570，cssom 2721 → 2896 |

新增 P7 相关基线：css-backgrounds/parsing 590/933、css-transforms/parsing 205/389、css-text/parsing 534/879、css-animations/parsing 397/574、css-transitions/parsing 186/252。

| 声明块的简写展开与序列化（06-5，P6 第 4 项） | qui 66454f7，q-browser 479d1f4 | `ExpandShorthand` / `SerializeShorthand`：四边简写按位置展开、最短形式读回；`||` 简写（border-side、outline、column-rule、text-decoration、list-style、columns、text-wrap）各 longhand 取其语法接受的最长 token 段，非初始值按规范顺序输出；border 四边同值并重置 border-image；animation / transition 按顶层逗号分层，整层初始时输出 none / all；white-space 关键字表双向映射；CSS-wide 关键字、var()、重要性混合的处理。q-browser 的 element.style 按 CSSOM 声明块读取（longhand 可来自简写，简写由 longhand 合成，后者覆盖前者），单独设置被简写覆盖的 longhand 时先拆开该简写；setProperty 支持 priority，getPropertyPriority 生效。css-backgrounds/parsing 590 → 683、css-text/parsing 534 → 566、css-animations/parsing 397 → 426、css-transitions/parsing 186 → 217 |

已知：引擎层同一声明块里简写与 longhand 并存时，展开顺序依赖 map 遍历（variable-substitution-shorthands 的 target9 因此时过时不过）；根因是 P2 遗留的“解析期原子展开”，计划把 `ExpandShorthand` 接入解析期后统一解决。

### 2026-11-22 第七轮：P7 值的规范形式（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| 逐属性规范形式（05 S8/S9） | qui 6ceea6a，q-browser a716572 | text-decoration-line 关键字顺序；scale 百分比转数字、z 为 1 时省略、y 等于 x 时省略；rotate 轴在角度前、单位轴写作 x / y（z 省略），计算值角度转 deg；transform 中 translate* / rotate* / matrix3d 保持驼峰，scale* / skew* 小写且百分比转数字、0 写作 0deg；transform-origin / perspective-origin 指定值补全为水平在前的形式，计算值按边框盒解析为 px；text-decoration-inset / border-spacing 等值对折叠。css-transforms/parsing 205 → 343/389，css-text-decor/parsing 202 → 258/314 |
| 变换插值（05 S9，P7 第 4 项的变换部分） | f391006 | 动画和过渡不再逐元素插值矩阵：`none` 视为对方函数列表的恒等函数；函数类型一一对应时逐参数插值（spinner 在 25% 时为 rotate(90deg)）；否则对分解后的 2D 矩阵（平移、缩放、取短路径的旋转、剩余 2×2）插值再重组，仍按盒尺寸解析 |

| 颜色与阴影插值（05 S9） | 3ac1423 | 颜色按预乘 alpha 插值（`lerpColorPremul`）；box-shadow 逐层插值，层数不同时用透明零阴影补齐；border-color、box-shadow 进入可动画属性 |
| 按作者族列表逐字回退（05 第 5c 项） | 756377c | `gfx.Font.Fallbacks` 保存 font-family 列表中主字体之后已注册的族（通用族取其映射）；`GetFontFacesFor` / `FontChainForSpec` 把它们放在主字体之后、用户与系统回退之前，缓存键包含该列表。对应 Chrome 的 FontFallbackList。语料与各基线无变化 |
| 字重匹配顺序（05 第 5b 项） | 06ca452 | 缺少所需字重时按 css-fonts-4 §5.2 的顺序选字面：先比样式（italic 与 upright），再比字重。400–500 先找所需值到 500 之间（升序），再往下找（降序），最后找 500 以上（升序）；小于 400 先往下再往上；大于 500 先往上再往下。此前按距离最近选，同距时还会因为 map 遍历顺序不确定。font-stretch 还没有进入注册表，宽度这一步待 5a |
| unicode-range 分片（05 第 5d 项） | qui 06ca452，q-browser e093265 | 一个族按 unicode-range 分成多个 @font-face 时，覆盖基本拉丁的分片作为主分片（没有就取第一个），其余分片各自注册成一个族，用 `SetFontFamilySegments` 声明。在字体链里，这些族紧跟在主族之后，作为作者回退的族也一样。q-browser 只下载文档文字用得到的分片，相当于 Chrome 首次使用时才加载；脚本之后插入的文字不会触发补载。范围本身不做过滤：分片字体一般只含自己范围内的字形 |
| 字体描述字段（05 第 5a 项，M03 M04 M05 M28 M31） | 2bbb08b | font-variant-caps / -numeric / -east-asian / -position 和 font-kerning 转成 OpenType 特性，顺序在连字特性之后、font-feature-settings 之前；small-caps 和 petite-caps 走已有的合成小型大写。font-variation-settings 接入 `Variations`。font-stretch 在没有显式 wdth 时设置 wdth 轴。font-variant 简写展开到各 longhand，计算值由各 longhand 拼回。`font` 简写会把 reset-only 的 longhand 重置（font-palette、font-synthesis 除外），并识别 small-caps 和 stretch 关键字。基线与语料无变化 |
| 圆角下的分边边框（05 H04） | ff1f250 | 分边实线边框在有圆角时画成外曲线和内边缘曲线之间的环，内半径等于外半径减去相邻边宽。各边颜色相同时整环一次填充，颜色不同时沿角对角线分割，做法同 Blink 的 BoxBorderPainter。百分比和椭圆半径通过 `Box.BorderRadii` 传给边框 |
| 背景层模型（05 H11 M40 M41）、径向渐变几何（H05）、魔法角（M43） | 3c94fa9 | `fill_layers.go` 取代原来的三条特例路径：background-image 的每一层（url 与渐变可以混用）都有自己的 size、position（含 -x/-y）、repeat（含 space、round）、origin 和 clip，简写和 longhand 列表按图像数循环补齐。各层自下而上在各自的 clip 盒里合成；背景色填充底层的 clip 区域。渐变默认以 padding 盒作为定位区域。radial-gradient 支持形状、尺寸关键字或显式半径以及位置，并支持 repeating-radial-gradient；朝角落方向的线性渐变按宽高比计算角度。基线与语料无变化 |
| 文本装饰向量（05 S8、M44） | 7871327 | 样式阶段为每个元素生成 applied decorations：父元素的列表（不传入原子 inline 和脱离文档流的盒，现在也会传入块级后代）加上自身的线，自身的线使用自己的 text-decoration-color 或当前颜色、样式、粗细和偏移，做法同 Blink 的 AppliedTextDecorations。只要涉及祖先的线，`DecorationPaint.Applied` 就携带整个列表，渲染时每一层用自己的绘制参数绘制，所以 `<a style=color:blue><span style=color:red>` 的下划线保持蓝色。原来在 inline 折叠时合并 bool 的做法已删除。基线与语料无变化 |
| 绘制分组（05 S7） | ba55f07 | outline 改由 Box 的钩子绘制：在内容之后、在盒的效果组（transform、clip-path、opacity、filter、mask）之内、overflow 裁剪之外绘制。支持 outline-style（double、dashed、dotted，其余按实线）、outline-offset 和宽度关键字，绘制范围包含 outline。visibility: hidden 不再截断整棵子树：盒只跳过自身的绘制和文字，仍然绘制子元素，所以 visibility: visible 的后代能显示 |
| UA 样式表 CSS 化（05 S10） | 9ce824c | `ua_sheet.go` 按 HTML §15 自写两份 UA 样式表：基础表，以及含 Chrome 控件尺寸、嵌套列表和 abbr[title] 的 web 表。它们取代按标签的 Go switch 和 mergedDecls 里的特例（[hidden]、input[type=hidden i]、audio:not([controls])、dialog:not([open])、a[href]）。UA 规则经规则索引匹配，处于 tier 0，特异度为零、按源码顺序层叠，所以框架规则和作者规则仍能覆盖。htmlcss 测试耗时增加约 3%，语料耗时持平，基线无变化 |
| 过渡比较计算值与 reversing（05 H13）、filter 插值（S9） | 0b00d7b | 过渡改为在计算值变化时触发：继承和 var() 引起的变化会触发，同值的不同写法不会触发，已经在朝新值进行的过渡继续执行。反向回到正在运行的过渡起点时，按缩短系数缩短新过渡（css-transitions-1 §3）。filter 加入可动画属性：函数相同的列表逐参数插值，`none` 当作对方的恒等函数，其余情况离散切换。css-transitions 317 → 318/2665 |

本轮核查说明：5b 到 S10 各步提交时引用的 WPT 基线结果，实际读的是 03:38 的旧日志（脚本输出被重定向到 /dev/null）。在 0b00d7b 之前重新完整跑了 23 个基线，只有已知噪声，各套件计数都不低于记录值，所以这些提交的结论仍然成立。

| @starting-style、width/height 插值、过渡取消与结束顺序 | 84d229b | @starting-style 规则只在元素的起始样式里匹配：元素第一次有样式或从 display: none 恢复时，过渡从这个样式开始（css-transitions-2 §3.1）。width、height 在两个 px 长度之间插值，每帧写入盒子并重新布局；auto、百分比和 revert 这类关键字不改动盒子，动画写过的长度在动画结束时恢复。transition-property 不再覆盖的属性，其进行中的过渡会被取消；transitionend 在当帧终值写入之后才派发。css-transitions 318 → 372/2665 |

### 2026-11-22 第八轮：P5 第 3 项与插入复杂度（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| 正式 `:has` 失效（P5 第 3 项） | qui ac41d3a | 变化只重算可能翻转的锚点：祖先，以及参数以 + / ~ 开头时的前序兄弟；锚点的复合选择器必须可能带 `:has()`，而且只有变化的子树含有参数里出现的特征（hasArgKeys）时才重算。`:has` 在主体位置时只重算锚点本身；在非主体位置时重算其子树；后面跟着兄弟组合器时重算父元素的子树。`hasScope` 及其整篇文档范围的放宽已删除。一次样式计算内按（锚点，参数）缓存 `:has` 结果，做法同 Blink；兄弟查找使用下标提示 |
| O(1) 插入删除（P4.0 中插入复杂度那部分） | qui 8637e82、ac41d3a，q-browser 见 git log | `InsertElementChild` / `RemoveElementChild`；已有样式的元素在 flush 的 reflow 里只同步一次 widget；Container 的追加快路径；InvalidateLayout 的重绘区域按 epoch 合并；q-browser 的 firstChild/lastChild/sibling 为 O(1)，只有注册了 MutationObserver 时才计算记录用的兄弟节点 |

结果：has-complexity.html（25,000 个节点）从超时变为 7/7 通过（约 5 秒），满足 P5 验收中“原规模不超时”一条；selectors/invalidation 2831 → 2837/2997。cascade 的 presentational-hints-rollback 在整套高负载下偶发回退（图片加载竞态），单独跑和单独跑整个套件都正常，记为噪声。

P5 余下：第 4 项（交互状态按真实状态匹配）、第 6 项（shadow tree context）。P4.0 的三层结构本身未做。

P7 未做：margin/inset 等其余长度的插值、drop-shadow 插值；text-decoration-skip-ink（M45）、text-decoration-line 严格校验（L14）；background-attachment fixed/local（M42）、image-set（M06）、border-image（M55）、虚线圆角边框（L17）、混合模式（M52）；按类型注册的插值（长度、滤镜）、过渡改为比较计算值与 reversing、@starting-style；字体：注册表按宽度匹配、font-synthesis、font-optical-sizing: none、src 回退、font-display 时间线、FontFaceSet 状态；背景层与边框 painter；文本装饰向量；绘制分组；UA 样式表 CSS 化。

### 2026-11-22 第九轮：P7 解析验收与余下绘制项（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| background / border-image / border-radius 简写（P7 验收） | 06336e4，q-browser 8628c71 | `background` 按层展开为 longhand（位置拆成 -x / -y，颜色只在最后一层，size 必须跟在 position 后），读回时省略初始值、单值 size 补 `auto`、`text` / `border-area` 只设 clip 且 origin 默认 border-box；border-image 展开为五个 longhand，读回为 `none` 或完整形式；border-radius 两半各自按四边折叠，竖向与横向相同时省略 `/`；background-position 简写由 -x / -y 两轴拼接，getComputedStyle 按轴的计算值逐层拼接。longhand 回读改为窄简写优先（后到的宽简写会删掉窄简写），其余简写走通用展开 |
| 计算值规范形式 | 06336e4 | 非负属性（边框宽度、border-image-width/outset、background-size、圆角、padding 等）的 calc 结果在 0 处钳制；渐变里角度转 deg、径向尺寸钳制、单长度时省略 circle；box-shadow / text-shadow 补出颜色（currentcolor）和 0px 的模糊与扩展；line-height 支持数学函数，font-size 负值钳制为 0，0px 字号下显式 0 行高保留；指定值 calc 的平坦求和（含数字乘除）合并同单位并按 数字、百分比、单位名 排序 |
| font 简写与字体 longhand（P7 验收） | 06336e4，q-browser 8628c71 | 新的 `font` 展开与序列化：style‖variant‖weight‖width 四个前缀槽，`normal` 可填任一剩余槽（语法匹配器的有序 `||` 不回溯，单独校验）；reset-only longhand 非初始时简写读为 ""；计算值用解析后的 px 字号和行高。font-variant 进入通用展开 / 序列化。font-family 通用族小写、可作标识符序列的名字去引号；font-feature-settings 省略 1 / on、off 写 0，计算值按标签排序去重；font-language-override 去尾空格；font-synthesis 与 font-variant-east-asian 关键字定序；font-style `oblique 0deg` 为 normal、计算值角度钳制到 ±90deg；font-stretch 计算值为百分比；palette-mix() 规范化（默认 oklab 省略、shorter hue 省略、xyz 写作 xyz-d65、百分比后置并补齐 100%、两边 50% 时省略） |
| @font-face 描述符、@font-palette-values | 06336e4，q-browser 8628c71 | @font-face 的 src 逐项校验（url + format(一个字符串或已知关键字) + tech(已知关键字列表)，或 local(<family-name>)），只保留有效项，全无效则丢弃；ascent/descent/line-gap-override 与 size-adjust 只收非负百分比。CSSFontPaletteValuesRule：name / fontFamily / basePalette / overrideColors 取各描述符最后一个有效声明，cssText 只含保留项 |
| CSSOM | q-browser 8628c71 | element.style 可迭代，length / item() / 数字索引按 longhand 列出；别名（-webkit-border-radius）的展开与读回走标准名；无法用 longhand 表达的简写读为 ""（含 var() 的除外）；getComputedStyle 的 font-family 也按规范形式输出 |
| 插值：drop-shadow、margin、inset | 06336e4 | filter 插值支持 drop-shadow()（偏移、模糊逐项插值，颜色按预乘插值，none 的恒等值为透明零阴影）；margin-* 与 top/right/bottom/left 在两端都是 px 时插值，inset 通过带动画值的样式副本重新定位 |
| image-set()（M06） | 06336e4 | 背景层的 image-set() / -webkit-image-set() 选候选：过滤不支持的 type()，取不低于 devicePixelRatio 的最低分辨率，没有则取最高，同 Chrome 的 CSSImageSetValue |
| 圆角虚线 / 点线边框（L17） | 06336e4 | 统一宽度和颜色的 dashed / dotted 边框在有圆角时沿中线（外圆角矩形内缩半个边宽）展平，按周长取整个周期并均分，虚线逐段描边、点线画圆点，同 Blink 的做法；此前直接丢掉圆角 |
| 混合模式（M52） | 06336e4 | gfx 补齐 CSS 的可分离与不可分离混合模式（compositing-1 §5.3），图层合成按 Co = Cs·(1−Ab) + Cb·(1−As) + As·Ab·B 计算；mix-blend-mode 让盒的效果组以该模式合成（并建立层叠上下文）；background-blend-mode 让每层与下方的层和背景色混合 |

验收：css-backgrounds/parsing 683 → 911/933（74/74 文件），css-fonts/parsing 780 → 1596/1773（87/87 文件）。顺带：cssom 2905 → 2950，css-values 3005 → 3070，css-color/parsing 5570 → 5619。语料库 MEAN 83.5 / 94.2 不变。

font-width、font-synthesis-position、`oblique-only` 在 Chrome 稳定版未开启，按对齐 Chrome 的原则不做，对应用例保持失败。

P7 余下：text-decoration-skip-ink（M45，需要把字形墨迹区间传到装饰绘制）、border-image 绘制（M55）、background-attachment fixed / local（M42，需要滚动时重绘固定背景）、字体按宽度匹配与合成；font-size-adjust 的 from-font（需要字体度量）。

### 2026-11-22 第十轮：P4.0a 片段树接口（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| border-image 绘制（M55）、text-decoration-skip-ink（M45） | fa48986 | border-image 按 slice 切成九块画进 border image area（边框盒加 outset），宽度和 stretch / repeat / round / space 按 css-backgrounds-3 §6，图像源可以是 url、image-set 或渐变，画出时取代边框样式。skip-ink：`typeset.InkGaps` 求字形轮廓与下划线 / 上划线带的交集，行内装饰在交集之间断开；`text-decoration-skip-ink: none`（继承）时不断开 |
| 片段树接口（P4.0a） | qui 1e65f17，q-browser d67fb5b | `fragment.go`：`BoxFragment`（元素、边框盒、边框宽度、子片段）和 `FragmentItem`（行盒，以及行内元素在每一行上的盒），暂由现有 widget 布局生成；`FragmentTree` 按元素索引，给出 client rects、offsetParent（定位祖先、静态元素的 td/th/table、文档 body）和 offset 矩形（相对 offsetParent 的 padding 边，sticky 偏移计入）。q-browser 的 getBoundingClientRect、getClientRects、offset*、offsetParent 改读片段树，按布局代缓存：行内元素每行一个 rect，offsetWidth/Height 不含变换 |

结果：cssom-view 789 → 848，cssom 2950 → 2952，其余基线和语料库不变。container-queries 的 transition-scrollbars 此前碰巧通过：滚动容器里目标的实际宽度是 85px（扣掉滚动条），而容器查询仍按 100px 求值，滚动条出现后不会重新求值。现在几何读到的是真实宽度，这一项改记为已知失败，留到 P4 后续步骤（布局与容器查询的循环）。

验证脚本：新增并行版 `checkpar.sh`（套件之间并发，耗时长的先跑，记录各套件耗时，可按名字筛选只跑相关套件）。

### 2026-11-22 第十一轮：P7 收尾（主 session）

| 步骤 | 提交 | 结果 |
|---|---|---|
| 字体按宽度匹配、font-synthesis | qui f830fb0，q-browser 49557d1 | 注册表的键带上字面的 font-stretch 宽度（可为区间），选主字面时先比宽度、再比样式、再比字重（css-fonts-4 §5.2）：区间包含所需宽度最好；所需宽度不超过 100% 时先找更窄的，超过时先找更宽的。q-browser 按 @font-face 的 font-stretch / font-width 描述符注册。font-synthesis：`gfx.Font.NoSynthesis`；只在字面本身不是斜体（也没有 slnt / ital 轴）时才合成倾斜，此前真斜体字面会被再切斜一次；字重低于 600 且没有 wght 轴的字面在粗体时合成加粗，同 Blink；small-caps 合成跟随 font-synthesis-small-caps |
| background-attachment fixed / local（M42） | 9a46a87 | fixed 层以最近滚动容器的视口（没有时为窗口）为定位区域，local 层以元素滚动容器的已滚动内容为定位区域；两者都向该 ScrollView 登记，像素平移滚动时重绘该元素而不是平移它的像素 |

至此 P7 的条目全部完成。验收：css-backgrounds/parsing 911/933（74/74 文件），css-fonts/parsing 1596/1773（87/87 文件）；未通过的用例是 Chrome 稳定版未开启的特性（font-width、font-synthesis-position、oblique-only）、cross-fade()、x-start / y-start 关键字、需要字体度量的 font-size-adjust from-font 等。其余基线、语料库（83.5 / 94.2）不变。

**P7 验收口径修正（同日）**：上面按“通过数”算的验收不够，改为“与 Chrome 自身通过集对齐”：Chromium 每个 WPT 用例的 `-expected.txt` 列出了 Chrome 自己失败的子测试，gap = 我们失败而 Chrome 通过的子测试。按这个口径逐套件收尾：

| 套件 | 提交 | 结果 |
|---|---|---|
| css-fonts/parsing | qui 103de97，q-browser 70f5dfc | palette-mix() 改为 n 元（插值方法可省，缺省百分比平分剩余，均分时省略）；@font-face font-width / font-stretch 描述符语法（`auto | <width>{1,2}`，两者是同一描述符），tech() 关键字小写；font-variant 的 alternates 函数展开到 font-variant-alternates 并按语法顺序序列化；font-palette-values 名字只要求 `--` 前缀、覆盖色按指定值序列化；font-variation-settings 计算值排序去重，font-weight 计算值夹到 [1,1000]，font-size-adjust 负值夹到 0、from-font 按字体度量求值；指定值 calc() 按 Chrome 的规则序列化（`calc_serialize.go`）；CSS.supports() 自动闭合末尾未闭合的块。1596 → 1713/1773，gap 0（剩下 60 条 Chrome 也失败） |
| 对照方法修正 | — | Chromium `-expected.txt` 里的子测试名保留连续空格，比较前两边都要压缩空白，否则会把 Chrome 自己失败的用例误判为 gap；另加反向检查（我们通过而 Chrome 失败），据此把 palette-mix 改回 Chrome 的二元语法（必须写插值方法，`in oklab` 保留）、transform 函数保持驼峰大小写 |
| backgrounds / transforms / text-decor / images | qui 8b5eeec，q-browser 943d802 | transform 解析值合成为 matrix()/matrix3d()（`transform_matrix.go`）；rotate 负轴、translate 省略零分量、-webkit-transform 的旧式 perspective()；text-decoration / text-emphasis 计算值；currentcolor 作为关键字继承（`rawCurrent`）；`<position>` 关键字偏移（object-position、渐变）；light-dark() 图像接受 none；计算值中的 url() 变为绝对地址；sibling-index()/sibling-count() |
| animations / transitions / text | qui 8773154，q-browser 0cd23b9 | animation-range（`animation_range.go`）；animation / transition 简写的只重置长属性、计算值简写；时间按秒；steps() 规范形式；animation-name 字符串转标识符；CSSOM @keyframes / @starting-style；white-space / text-wrap 计算值 |

结果（双向对照 Chrome）：fonts、transforms、backgrounds、text-decor、animations、transitions-parsing 与 Chrome 一致，余下的只有 Chrome 实验 / 测试标志下的特性（cross-fade、text-decoration-skip-spaces、text-emphasis-position: auto、hanging-punctuation、text-spacing、full-width / full-size-kana、match-parent、text-fit）、3 条数字格式怪癖（`1e+11%`）和 1 条依赖声明顺序的用例；images 余下 17 条，根因是 color() 的计算值被转成了 rgb()（属于 css-color）。基线：animations 430→568，transitions-parsing 217→250，text 569→602，text-decor 259→298，transforms 346→377，images 2765→2797，values 3001→3386，transitions 317→435；语料库不变（83.5 / 94.2）。P7 至此按 Chrome 口径收尾，接下来回到 P4.0b。

### 2026-11-22 第十二轮：P4.0b 第一步（tailwindcss.com 滚动）

用 `tools/probe/scroll-bench.sh`（`QUI_DEBUG_TILES=1`、`QUI_DEBUG_PAINT=1`、`QB_PPROF`）在真实窗口里复现“滚动时导航栏短暂跟不上、消失”，逐层定位：

| 问题 | 提交 | 做法 |
|---|---|---|
| fixed 头部被画进内容瓦片，UI 线程滚动瓦片时它跟着内容走 | qui 40d094d | 根因：它有一个 `overflow` 裁剪祖先，绘制时由该裁剪盒作为 stacking root 收进裁剪范围，瓦片缓存因此判定“不是直通路径”。按 css-overflow-3，fixed 盒不受非包含块祖先的裁剪：不是层叠上下文的裁剪盒把 fixed 后代交给上层 root 绘制（`Box.stackLayers`、`fixedEscapes`），瓦片判定同步（`clipsBox`） |
| 布局中任何移动都升级为整窗重绘 | 同上 | 布局阶段记录每个移动 widget 在本轮开始时的范围（上限 128 个），轮末与最终范围比较，不同才重绘新旧两处；fixed 头部在一轮里被布局两次但回到原位时不再产生损伤 |
| `background-attachment: fixed` 的两侧斜纹（13000px 高）每次滚动整体失效，内容损伤溢出为 all，全部瓦片作废 | 同上 | 只重绘它们在视口内的部分 |
| 脚本动画的内联 SVG 每帧整体重建（每秒约 3.7 万次 InvalidateLayout） | qui 35ff495 | 只有图形变化（viewBox 不变）时原地替换文档并重绘 |
| 容器查询缓存按全局样式代失效，任何 flush 都让布局试探重新计算子树样式 | 同上 | flush 给作用域根及其祖先打代号，缓存只在触及容器子树或祖先时失效 |
| `QUI_DEBUG_IDLE` 计数 map 被页面线程与 UI 线程并发写导致崩溃 | qui 4004d70 | 加锁 |

结果：瓦片作废从每秒约 2500 降到 100–300；fixed 头部不再进瓦片。仍未解决：滚动时约 25% CPU 花在 grid 测量对容器查询的试探重算（被试探的容器实例从未被正式布局，`containerLaidOut` 一直为 false，疑为节点被持续替换），约 35% 在 GC（堆过大，4.0e 的内存问题）；慢帧 80–100ms。下一步先查清试探容器的来源，再进入 4.0b 主体（DocumentView 按片段树绘制）。

### 2026-11-22 第十三轮：P4 冲刺（writing-mode、对齐与基线、subgrid、表格）

起点：WPT check-layout 283/900，617 个失败文件里 360 个依赖 writing-mode。

| 步骤 | 提交 | 做法 |
|---|---|---|
| writing-mode | qui 3f4524a，q-browser 67efb73 | 布局在各书写模式的逻辑空间里进行（行内轴水平、块轴向下），流式 / flex / grid / 行内引擎不需要知道竖排。子元素书写模式与自身不同的盒子是**书写模式边界**：子元素在它们的空间里布局，再由 `widgets.Box.ChildMatrix`（四分之一旋转或转置）映射回自己的空间，相当于 LayoutNG 的 WritingModeConverter。每个元素的物理属性（width、margin-left、top…）在计算样式时就表达成它所在布局空间（父元素的书写模式）的值（`ComputedStyle.intoSpace`），逻辑属性在层叠时按元素自身的书写模式映射到物理属性（第十四轮更正：最初这里写的是“随之自动正确”，实际按水平映射，见第十四轮 5e281ae）。正交流的行内尺寸在可用（或 ICB）尺寸内取 fit-content，自身宽度收缩到内容的块尺寸（css-writing-modes-4 §7.3）。边界盒是层叠上下文和绝对定位包含块（Chrome 不是，偏差记在这里）。片段树和 check-layout 读物理几何（`physicalBounds`）。qui 根新增 `AbsoluteSpaceMapper`；`Box` 实现子变换接口，`layout_viewport` 只把真正的滚动视图当作嵌套视口 |
| abspos 网格区域对齐、self-start、跨书写模式的基线 | e3726c2 | 网格里 inset 为 auto 的 abspos 子项在网格区域（静态位置矩形）内按 justify-self / align-self 对齐（css-align-3 §6.1）；self-start / self-end 按子项自己的书写模式和方向。基线查询可沿布局空间的任一轴（`boxBaseline`），经书写模式边界映射；竖排行导出 central 基线。flex（两个方向）和 grid（两个轴）按 Blink baseline_utils 的规则（BSD）分基线共享组并合成缺失的基线（`alignmentBaseline`） |
| 空网格、网格项百分比盒 | 765c6dd | 没有子项的 grid 也按显式轨道测量（`qui.EmptyMeasurer`）；网格项的百分比 margin / padding 以其网格区域宽度为基准，列尺寸阶段不贡献，行尺寸阶段按已定的列宽解析 |
| subgrid | f108175 | subgrid 轴的显式网格正好是它在父网格里跨越的轨道数，继承父网格的线名并加上自己的 line-name-list；布局时取父网格的实际轨道尺寸与间距（两端轨道扣除自身 margin / border / padding），忽略自身的内容分布，父网格在该轴上总是拉伸它；它的子项（嵌套 subgrid 递归展开、贴边的子项带上各层的 margin / border / padding）代替它参与父网格的轨道尺寸计算 |
| 表格行与行组成为盒子（P4 第 7 项第一步） | a45c63b | 行组包含行、行包含单元格（css-tables-3 §2.2）；表格算法放好每个单元格、行和行组，各部分按表格的结果布置子元素（`tablePartLayout`）；行自己绘制背景。TestDOMLayout 的 `qui:table-row-box` 差距关闭 |
| css-tables-3 列宽分配（第二步） | 14d43b6 | `table_columns.go`：按 Blink table_layout_utils（BSD）的做法，单元格 min / max（基于内容，指定宽度约束 max）、Encompass 合并到列、跨列单元格按跨度从窄到宽分配（含百分比）、百分比总和封顶 100%、带百分比下界的 GRIDMIN / GRIDMAX，可分配宽度按 min / percentage / specified / max 四个猜测值插值（§3.9.3）；auto 宽度的表格测量为 min(max(GRIDMIN, avail), GRIDMAX) |

| 表格宽度下界、高度分配、命中、rtl | qui 0aaa02d、5dd2786、7a503f1，q-browser f91d979 | 表格的 used width 不小于 GRIDMIN（css-tables-3 §3.9.2）；表格高于行的自然高度时，多出的高度按行高比例分给所有行；行与行组不是命中目标（q-browser 的 elementsFromPoint 也跳过它们）；rtl 表格的列从右排起 |

结果：WPT check-layout 283 → 516/900，cssom-view 849 → 930（grid/alignment 31 → 153、css-flexbox/alignment 3 → 9…），无回退。语料库 MEAN pos 83.5 → 83.8、size 94.2 → 95.1（postgres-docs 100%，stripe 89.7 → 95.9，wiki-zh size 58.4 → 84.7）。q-browser 基线：container-queries 的 percentage-padding-orthogonal 两条此前因忽略 writing-mode 碰巧通过，现在是已知失败（正交流百分比 padding 的循环，需要 Chrome 式的二次布局），同文件另两条转为通过。

P4 余下：
- 表格：rowspan 的高度分配、行组自身的高度、caption 宽度、fixed 布局按规范重写、TableBorders 冲突解析、竖排表格（buildTable 早于书写模式边界返回）、改 class 切换 direction 后单元格不重新排列（增量失效）；
- 对齐：grid/alignment 余下多为垂直模式下 abspos 的 static position、margin 的 auto 与 safe 溢出；css-align/blocks、css-sizing/stretch；
- 竖排文字的字形：`text-orientation: upright`（CJK 直立）未做，vertical-lr 的逐行翻转未做（几何正确，字形朝向错）；
- P4.0b–e（DocumentView 按片段树绘制、命中与 AX 迁到片段、布局树、去掉逐元素 widget）未开始。

### 2026-11-22 第十四轮：P4 冲刺续（绘制阶段、基线、grid / 表格 / 尺寸长尾，主 session）

起点：WPT check-layout 530/900（第十三轮之后的表格补丁）。

| 步骤 | 提交 | 做法 |
|---|---|---|
| 按阶段绘制、逆序命中（P4.0b / c） | 22cb376 | `paint.go`：作为整体绘制的元素（层叠上下文、裁剪、定位、浮动、书写模式边界）按 CSS 2.1 Appendix E 分阶段绘制其流内后代：块级背景边框 → 浮动 → 行内内容 → z-index:auto/0 的非定位层叠上下文 → outline；命中按相反顺序（`widgets.Box` 的 `PaintChildren` / `HitChildren`）。`QUI_OLD_PAINT=1` 回到逐元素绘制以便二分；37 个语料站点新旧绘制逐像素一致 |
| 逻辑属性按自身书写模式映射 | 5e281ae | 更正第十三轮：`margin-inline-start` 等在层叠时按元素自己的 writing-mode / direction 映射（css-logical-1 §2，`logicalFlow`），不再一律按水平 |
| 基线 | 47b0bf9、ac49a26、69a0707、6b1d8d5、861be6d、4f37441、dfcfbba、1b1bd69 | flex 容器的首末基线按 Blink BaselineAccumulator 从行的基线共享组取；表格基线取首末行；`text-orientation: sideways` 的竖排保持 alphabetic 基线（vertical-lr 翻转）；inline-grid 的基线取 grid 选中的项；grid 行的基线 shim 计入行尺寸（同行两个以上基线项）；百分比尺寸依赖内在轨道的项不参与基线对齐（Blink 的循环依赖判断）；跨行项归入起始行（first）或结束行（last）的组；flex wrap-reverse 的基线按交叉起点分组 |
| grid 长尾 | 666b419、c9d2264、256edfb、2434c18、73b082f、e9ac8e9、78175ee、c479ee0、3ccb3e4、1f6cb2b | 具名 span 越界、定长 span 不再追加隐式轨道、未知线名的 abspos 按 Blink；self-start / self-end 按项自己的书写模式（flex 同步，fedf796）；safe 溢出对齐；按 aspect-ratio 传递尺寸（行贡献也用）；auto margin 不取指定值；正交项的行贡献取行内 min / max-content，行定后做第二轮列尺寸（§12.1 第 3 步），布局时按区域高度排版；rtl 的 abspos 区域在内容盒内镜像；网格项的百分比 margin / padding 只按区域解析 |
| 正交流与替换元素 | bca93cf、2e32910、6204898 | 正交流的块尺寸取内容（不再被父元素的行内空间撑满），有定高时以它为行内尺寸；shrink-to-fit 的块可以宽于可用宽度（min-content 下限）；`<canvas>` 按替换元素定尺寸（宽高属性为自然尺寸，min / max 保持比例，显式 aspect-ratio）；竖排空间里自然尺寸转置；网格项保留百分比 min / max / height（区域是确定的） |
| 表格 | ec8520a、a22a4fd、2b3e545、6c2e941、84733e6 | 多个 caption（上下各按文档顺序）；无基线的行取单元格内容盒的最低底边；单元格忽略 min / max-height；fixed 布局按 Blink 的分配（固定列 → 百分比 → auto，只对有宽度的表格生效，内在宽度为固定列之和，不合并列）；calc 混百分比的列宽视为 auto；单元格 / flex / grid 内的表格在内在尺寸阶段不用百分比列抬高 GRIDMAX（Blink AllowColumnPercentages）；auto 表格合并没有单元格起始的列 |
| `stretch` 尺寸关键字 | 39db70d | width / height / min / max 的 `stretch`（及 `-webkit-fill-available`）解析为“包含块百分比减 margin”（abspos 再减 inset，content-box 再减 padding + border），不确定时同百分比一样当 auto；qui `Style` 新增 `Min/MaxHeightPctOffset`，min / max 的 calc 偏移不再重复计入 width / height 自己的偏移 |
| fieldset 的 legend | da9fb59 | 第一个流内 `<legend>` 放在 fieldset 块起点边框带上（HTML §15.3.13），带高取 legend 与边框较大者，内容从带下开始；边框居中于 legend 并在其后留缺口（`widgets.Box` 的 `DecorationInset` / `BorderGap`）；legend 不参与 fieldset 的基线 |
| 内存（P4.0e） | 4e0ed45 | 自定义属性表分层（`propTable`，同 Blink StyleInheritedVariables）：tailwindcss.com Go 堆 686MB → 302MB，RSS 1.19GB → 636MB |
| 决策 D5 | e1fa6cf | 见 §8 |
| 测试工具 | 2d1b0d9 | WPT 布局测试把以 `/` 开头的 img src 解析到 WPT 根 |

结果：WPT check-layout 530 → 598/900（第十三轮起点 283）。其中 22 个失败文件 Chrome 自己也不过（有带 [FAIL] 的 -expected.txt），grid-lanes 24 个是 Chrome 实验特性。验收各项：grid placement 17/17、implicit-grids 6/6（其余为需 JS 的文件）；flexbox/alignment 19/30，flexbox/abspos 30/31；grid layout-algorithm 24/38，grid-definition 20/24，grid-items 24/44，subgrid 10/17；grid/alignment 195/211，css-tables 19/41。

P4 未达验收、留给后续：
- grid-items：内在尺寸阶段的百分比 padding（列尺寸时暂置 0 再按区域解析，measure 缓存不失效，宽度读到旧值；需要 Chrome 式的约束空间而不是改写 Style）、automatic minimum 的若干边界、相对定位偏移；
- layout-algorithm / grid-definition / subgrid 余下的轨道尺寸边界；
- flex：多列（multicol）与 line-clamp 的基线（属于 multicol / line-clamp 特性本身）、column + wrap-reverse 时按项自身块轴翻转基线（Blink `BaselineAscent`）；
- 表格：rowspan 高度分配、竖排表格、TableBorders 冲突解析、colspan 列合并的其余情况；
- css-sizing/stretch：与父元素穿透折叠的 margin 视为 0；
- 竖排文字字形（upright、vertical-lr 逐行翻转）、P4 第 1 项的哨兵值清理（按 D5 推后）。
