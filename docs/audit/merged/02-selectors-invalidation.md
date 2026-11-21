# 模块 2 合并审计：选择器、匹配性能与样式失效

输入：报告 A（Codex，`docs/audit/reports/02-selectors-invalidation.md`）、报告 B（Claude Opus，`docs/audit/reports-claude/02-selectors-invalidation.md`）。
基线：qui `f2eb2632`，另有 6 个 `htmlcss` 文件未提交修改（`:has` 实验）；CSSWG `804b7b0`；WHATWG HTML `0e292f4`；Chromium `24c111ff`。

引用约定：
- htmlcss 路径相对 `/opt/go_work/src/github.com/qizhanchan/qui/htmlcss/`；Blink 路径相对 `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/`；WPT 相对 `.../web_tests/external/wpt/css/`。
- 不带标记的 `path:line` 是合并时**本人重新打开过**的行。带〔A〕或〔B〕的行号取自该报告，合并时未重开。
- 许可：**L** = LGPL（WebKit 系：`selector_checker.cc`、`selector_filter.*`、`rule_set.cc`、`element_rule_collector.cc`、`style_engine.cc`、`resolver/matched_properties_cache.cc`、`css_selector.cc`、`dom/element.cc`、`dom/container_node.cc`、`dom/document.cc`）；**B** = BSD（`parser/css_selector_parser.cc`、`check_pseudo_has_*`、`invalidation/*`、`dom/nth_index_cache.h`、`dom/node_rare_data.h`、`part_names.cc`）。已重开确认文件头：`style_engine.cc`（LGPL）和 `invalidation/rule_invalidation_data.cc`（BSD, 2024 Chromium Authors）。只借鉴设计，不逐行翻译 LGPL 代码。
- 规范：S4 = `selectors-4/Overview.bs`，S5 = `selectors-5`，SH = `css-shadow-1`（固定版本中 css-scoping-1 和 css-shadow-parts-1 只剩重定向，已并入 SH），N = `css-nesting-1`，P = `css-pseudo-4`，C6 = `css-cascade-6`，HTML = whatwg `source` §“Pseudo-classes”。

---

## 1. 摘要

1. 选择器**静态匹配**覆盖面较广：四种 combinator、复杂 `:is/:where/:not/:has`、全部 nth/of-type 家族、host/slotted/part 都能匹配。问题集中在**解析有效性、状态来源、失效粒度和匹配成本**。
2. **头号风险是失效模型。** 失效以“子树”为单位，`restyleWalk` 不截断（`engine_live.go:1013-1027`）。只要样式表有 `:has`，`hasScope` 就会把作用范围抬到 subject 祖先，`html:has(.x) .y` 因此每次变更都重算全文档。页面上只要有一条 `:has`，叶子元素的 class 切换就会重算整组兄弟（`engine_live.go:509-515, 788-795`）。没有 `:has` 时，未被任何选择器提及的属性也会重算自身子树（`engine_live.go:498-501`）。
3. **漏失效。** 结构依赖提取漏掉 `*-of-type` 和逻辑参数里的 `~`/`+`（`css.go:812-830, 790-797`）。未提交的 `:has` 实验有 5 类可由代码证实的漏失效路径（§3.6）。
4. **状态语义。** hover/focus/active 采用预计算 variants，不在真实状态上匹配，导致 `:hover::after` 不生效（`compute.go:512-513`）、`:has(.btn:hover)` 读取锚点的 hover 状态（`dom.go:334-360` + `css.go:1870`）、`:focus` 与 `:focus-within` 共用一个 kind（`css.go:1280`），且 `matches()` 与 getComputedStyle 的状态集合不一致（`scripting.go:66-82` 对比 `extend.go:223-262`）。表单伪类读取内容属性：`:checked` 在交互时会反写 `checked` 属性（`el.go:743-760`），`:placeholder-shown` 不随用户输入变化（`css.go:1960-1966`）。
5. **解析器。** 解析器把“看不懂”当作“永不匹配”，而规范要求整条规则无效。后果是 `:not(:unknown)` 恒真，`div[]` 退化为 `div`（`css.go:1219-1224, 1076-1080`），`:scope` 恒真（`css.go:1365`），`:nth-child(of S)` 缺失。
6. **性能。** 没有祖先 bloom filter、失败剪枝、Nth 缓存、`:has` 遍历上界和结果缓存，也没有 MPC。`:has(> x)` 也会扫描整棵子树（`dom.go:337-357`）。
7. **Shadow。** 所有 shadow CSS 拼进一张表，任何 sheet 或 slot 变化都触发完整 Restyle（`shadow.go:179-215`，`engine_live.go:749-752`）。
8. 重做主线：先建“增量结果与全量 Restyle 一致”的不变式测试，再做 token 化解析器 → DOM 状态位与统一匹配上下文 → invalidation sets 加重算截断 → `:has` 标志式失效 → live 状态匹配 → 性能结构。

---

## 2. 合并差距表

按影响（高→中→低）、再按改动量（S→M→L）排序。“核实”一列的取值含义：
- 双方一致：两份报告都报告了该问题，合并时抽查过代码；
- 已复核确认、已复核否定、部分成立：合并时打开代码后作出的裁决；
- 未复核：只有一方报告、影响为中或低，原样带入。

### 2.1 影响：高

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| H01 | 结构依赖提取遗漏：`hasStructuralPseudo`/`addStructKeys` 未列入 `first/last/only-of-type`、`nth-last-of-type`；`hasSiblingCombinator` 只检查顶层 parts，`:is(.a ~ .b)` 不会置 sibling 标记 → 插删、class 切换后旧兄弟保留过期样式 | S4 §logical-combination、§typed-child-index | `css.go:812-830`（两张枚举表），`css.go:790-797`，`css.go:606-610`；matcher 已支持这些 kind（`css.go:1952-1959`） | `invalidation/rule_invalidation_data_visitor.cc`（B，〔A〕:1140）递归访问逻辑参数；`selector_checker.cc`（L）在匹配时设置 positional flags | 高 | S | A | 已复核确认（代码证实，未运行复现） |
| H02 | `:scope` 恒真；查询 API 不传 scoping root（`el.querySelectorAll(':scope > li')` 会返回全部后代 li） | S4 §the-scope-pseudo | `css.go:1365`；`scripting.go:66-115`（`MatchesForState`/`QueryAllForState` 无 scope 参数） | `selector_checker.cc`（L，〔B〕:3686-3696） | 高 | S | A+B | 双方一致 |
| H03 | 未提交 `:has` 实验的漏失效：①`addHasArgs` 只收直接 `pseudoHas`，而 `simpleHasPseudo` 会递归识别 `:not(:has())`/`:is(.a:has())`，导致 arg 键为空、永不命中；②参数含 `+`/`~`/位置伪类时，插删一个无键元素即可翻转结果；③`hasNarrow[e] = narrow` 是赋值而不是并集，且对 e 的**所有** dirty 原因生效（同帧 class 变更的加宽会被吞掉）；④纯重排时 `changedKids` 为 nil，退回旧的宽 scope，“重排+新增”只看新增部分；⑤4096 上限只计 element 数 | S4 §relational、§adjacent-sibling-combinators、§the-nth-child-pseudo | diff：`css.go`（`hasRule`/`addHasArgs`，`simpleHasPseudo` 在 `css.go:838-851`），`el.go` `changedKids`，`engine_live.go` `childrenChanged` 新分支，`selector_invalidation.go` `hasRulesHit`（`hasArgWalkLimit=4096`） | `style_engine.cc:2447-2458`（L）：`ChildrenAffectedByDirectAdjacentRules` 时无条件做 `:has` 失效；`pending_invalidations.cc`（B，〔A〕:90,118）逐项累积 | 高 | S–M | A+B（①② 双方；③ A 报“批次覆盖”，B 报“按元素而非按变更”，是同一缺陷的两面；④⑤ 仅 A） | 已复核确认（读 diff 证实；现有 `go test -run 'Has\|Restyle' ./htmlcss/` 通过，说明现有测试覆盖不到这些路径） |
| H04 | 选择器有效性：列表里坏的一项单独丢弃，其余仍生效；未知伪类/伪元素变成永不匹配，使 `:not(:unknown)` 恒真；`div[]` 的空属性子句被丢弃，扩大为 `div`；`CompileSelectors` 仅在整个列表为空时报错，`matches(':foo')` 不抛 SyntaxError（`@supports selector()` 也恒真，〔B〕`media.go:383`） | S4 §invalid、§forgiving-selector、§negation、§parse-selector | `css.go:1048-1080`（`parseSimple` 无错误返回，`default: i++` 跳过 stray byte），`css.go:1219-1224`（空 clause 返回 false → 子句被丢弃），`css.go:1372-1375`，`scripting.go:47-52` | `parser/css_selector_parser.cc`（B，〔B〕:1627,1642,245） | 高 | M | A+B | 双方一致；`div[]` 部分已复核确认 |
| H05 | `:placeholder-shown` 读取 `value` **内容属性**，用户输入不改该属性（浮动 label `input:not(:placeholder-shown)+label` 失效）；适用 input type 也未限定 | HTML §Pseudo-classes `:placeholder-shown`；S4 §placeholder | `css.go:1960-1966`；`SetInputValue` 只写 backing widget（`el.go:2091-2112`）；el.go 中无写 `value` 属性的路径 | `selector_checker.cc`（L，〔B〕:2435 `IsPlaceholderVisible`） | 高 | M | A+B（用户输入的根因是 B 提出） | 已复核确认 |
| H06 | `::before/::after` 只按静止态计算，`:hover::after`、`:focus::before` 等无效；同时还没有统一的伪元素树 | P §generated-content；S4 §useraction-pseudos | `pseudoDecls` 固定传 `selectorState{}`（`compute.go:512-513`）；调用点 `compute.go:565,582`、`el.go:2660`；只有 `::placeholder` 带状态（`el.go:7542`） | `dom/element.cc`（L，〔A〕:11367）；`selector_checker.cc` CheckPseudoElement（L，〔B〕:3333） | 高 | M（状态）/ L（统一树） | A+B（B：状态根因；A：伪元素树） | 已复核确认（状态部分） |
| H07 | `:has()` 匹配成本：`hasRelativeMatch` 对 `>`/`+` 也递归整棵子树（或全部后续兄弟及其子树），没有遍历上界、结果缓存或 fast-reject；`html:has(.x) .y` 每个 `.y` 都重扫一次 | S4 §relational | `dom.go:334-360` | `check_pseudo_has_argument_context.*`、`check_pseudo_has_cache_scope.*`、`check_pseudo_has_fast_reject_filter.*`（B，〔B〕〔A〕行号） | 高 | M | A+B | 双方一致 |
| H08 | 属性变更分流依赖“全局有无 `:has`”：无 `:has` 时任何属性（`data-*`、`aria-*`）都走 `markDirty`，重算自身子树，即使没有选择器提及；有 `:has` 时，未被 `:has` 提及的 class/id/被提及属性走 `dirtyLocalParent`，即重算**父元素整棵子树**（千项列表切换一项会重算千项） | S4 §attribute-selectors（语义）；架构问题 | `engine_live.go:494-516`；`dirtyLocalParent` → `s = e.elParent`（`engine_live.go:788-792`） | `style_engine.cc`（L，〔B〕:1869-1904, 2010）按特征查 set，与是否有 `:has` 无关 | 高 | M | B（A §3.8 表中部分提及） | 已复核确认 |
| H09 | `:has()` 失效过宽：只要有 `:has`，任何 dirty 元素都沿祖先查 subject 键，命中最顶层后 scope 取其父或文档根；不区分 subject/non-subject、方向，也不看元素是否参与过 `:has` 检查 | S4 §relational | `selector_invalidation.go:89-145`（`hasScope`） | `style_engine.cc:1616-1630`（L）：只对 `AffectedBySubjectHas` 做 `kLocalStyleChange`，且自带 TODO 承认跨规则保守；flags 见 `selector_checker.cc`（L，〔A〕〔B〕:2117-2140） | 高 | L | A+B | 双方一致 |
| H10 | 失效 = 重走子树：`restyleWalk` 即使样式相等也无条件递归全部子孙；没有 invalidation set，也没有“继承属性未变即停止”的截断（`body.dark` 切换 = 全文档匹配） | 架构（S4 §match-against-tree 只要求结果正确） | `engine_live.go:989-1028` | `invalidation/rule_invalidation_data.cc`、`pending_invalidations.cc`、`style_invalidator.cc`（B）；`dom/element.cc` ApplyComputedStyleDiff（L，〔B〕:5889-5907） | 高 | L | A+B | 双方一致 |
| H11 | 交互态 variants 模型：每个 variant 只开一种状态，`:hover:focus` 等组合、两个非主体状态 compound 都发现不了；触发器上限 10；`:has(.btn:hover)` 的参数匹配直接沿用锚点的 `st.hover`（card 被 hover 时所有 `.btn` 都算 hover）；`:active` variant 固定附带 hover | S4 §useraction-pseudos、§the-hover-pseudo、§the-active-pseudo；HTML | `compute.go:417-505`；`dom.go:334-360` + `css.go:1870`（`pseudoHover: return st.hover`）；`el.go:437` `maxStateTriggers = 10` | `selector_checker.cc`（L）在 live 状态上匹配，并有受限的 `kPrecomputedHoverMatch`（〔B〕:2674）；`dom/element.cc` SetHovered（L，〔B〕:13660） | 高 | L | A+B | 已复核确认（`:has(:hover)` 是 B 提出，代码证实） |
| H12 | 匹配架构性能：没有祖先 bloom filter；`matchLeft` 对 descendant/`~` 无剪枝回溯；兄弟、位置查询是 O(n) 线性扫描，没有 NthIndexCache（长列表 nth 为 O(n²)）；桶以 **rule** 为粒度，候选规则的全部 selector 都要重配；`computeMemo` 只在同一 pass 内去重，没有 MPC；桶的优先级是 class 先于 id | 架构 | `css.go:2143-2198`（`buildRuleIndex`）；`dom.go:168-200`；`css.go:1675-1719`〔A〕〔B〕；`engine_live.go:897-918`〔A〕〔B〕 | `selector_filter.*`、`rule_set.cc`、`element_rule_collector.cc`、`resolver/matched_properties_cache.cc`（L）；`dom/nth_index_cache.h`（B） | 高（大页） | M–L | A+B | 双方一致；B 的实测“约 11.7 µs/元素，4 条规则”未重跑 |
| H13 | Shadow：document CSS 与全部 shadow CSS 拼接后重新解析，再按规则数回填 scope；sheet 或 slot 分配一变就完整 `Restyle()`；`:has` 等 sheet 级标志在各 tree 间共享 | SH §selectors-data-model、§flattening | `shadow.go:179-215`；`engine_live.go:749-752` | `selector_checker.cc`（L）的 context 带 tree scope；`invalidation/style_invalidator.cc`（B）有边界感知 | 高 | L | A | 已复核确认 |

### 2.2 影响：中

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| M01 | `:root`：任何没有 element 父节点的元素都会匹配（游离子树、DocumentFragment 顶层、qui portal/dialog 顶层根） | S4 §the-root-pseudo | `dom.go:388-395` | `selector_checker.cc`（L，〔A〕〔B〕:2948） | 中 | S | A+B | 已复核确认，裁决见 §3 D6 |
| M02 | `:empty`：用 Unicode `TrimSpace`，NBSP 也被当作空白；纯空白文本被视为空，S4 ED 允许这样，但 Chrome 判为非空 | S4 §the-empty-pseudo | `dom.go:315-331` | `selector_checker.cc:2306`（L）起，有 `has_whitespace` 分支 | 中 | S | A+B | 双方一致 |
| M03 | `:disabled`/`:enabled`：`:disabled` 对任何带 `disabled` 属性的元素都成立（`div[disabled]`）；没有 fieldset/optgroup 继承 | HTML §“actually disabled” | `css.go:1894-1896` | `selector_checker.cc`（L，〔A〕〔B〕:2724） | 中 | S | A+B | 双方一致 |
| M04 | `:nth-child(An+B of S)`/`:nth-last-child(... of S)` 缺失，被判为 unsupported；specificity 的 `max(S)` 部分也缺失；`parseAnB` 删掉全部空格后再解析，`2 n` 也被接受 | S4 §the-nth-child-pseudo、§specificity-rules | `css.go:1294-1299`；`css.go:1381-1384` | `parser/css_selector_parser.cc`（B）；`selector_checker.cc`（L） | 中 | M | A+B | 双方一致 |
| M05 | `:focus` 与 `:focus-within` 共用 `pseudoFocus`，非主体 compound 会接收后代的 focus（`.row:focus .x` 误匹配）；查询路径只把焦点目标放进 `focusNodes`，`ComputedStyleForState` 却把焦点的全部祖先都放进去，于是 `matches(':focus-within')` 与 getComputedStyle 结果不一致 | S4 §the-focus-pseudo、§the-focus-within-pseudo | `css.go:1280-1281`、`css.go:1871-1872`；`scripting.go:66-82`；`extend.go:237-244` | `selector_checker.cc`（L，〔A〕:2570,2593） | 中 | M | A（B 只提到 kind 合并） | 已复核确认，裁决见 §3 D7 |
| M06 | `:focus-visible` 在祖先处降级为 `:focus`；启发式不完整 | S4 §the-focus-visible-pseudo | `css.go:1661-1663`（`cs.focusVisible = cs.focus`） | `selector_checker.cc`（L，〔A〕:3862） | 中 | M | A+B | 裁决见 §3 D11 |
| M07 | 有 `:focus`/`:focus-visible` 框装饰规则的 box 会变成可聚焦（Tab 顺序由 CSS 决定） | HTML focusable area | `apply.go:270-271`；`widgets/box.go:166-167` | 可聚焦性在 DOM 层决定 | 中 | M | B | 已复核确认（代码路径；Tab 顺序未运行验证） |
| M08 | `:checked`：读 `checked` 内容属性，交互时**反写**该属性（`[checked]`、`getAttribute` 随用户点击变化，违反 DOM）；`option:checked` 不看 selectedness | HTML §Pseudo-classes `:checked` | `css.go:1891-1893`；`setCheckedState`（`el.go:743-760`） | `selector_checker.cc`（L，〔B〕:2848-2872） | 中 | M | A+B（属性反写是 B 提出） | 已复核确认 |
| M09 | `:valid/:invalid/:user-valid/:user-invalid/:in-range/:out-of-range`：前三个正向的恒真，反向的恒假 | S4 §validity-pseudos、§user-pseudos、§range-pseudos；HTML | `css.go:1365`；`css.go:1372-1375` | `selector_checker.cc`（L，〔A〕:2788-2846, 3128-3153） | 中 | M | A+B | 双方一致 |
| M10 | `:target` 缺失（纯 CSS tab/modal 失效） | S4 §the-target-pseudo | `css.go:1372-1375` | `selector_checker.cc`（L，〔A〕〔B〕:2511） | 中 | M | A+B | 双方一致 |
| M11 | `:open`/`:popover-open`/`:modal`/`:fullscreen`/`:picture-in-picture` 缺失 | S4 §open-state 等；HTML | `css.go:1372-1375` | `selector_checker.cc`（L，〔A〕:3014,3024,3050,3225） | 中 | M | A+B | 双方一致（A 标高，B 标中，相差一级，取中） |
| M12 | `:dir()`：`ltr` 恒真、`rtl` 恒假 | S4 §the-dir-pseudo；HTML | `css.go:1367-1371` | `selector_checker.cc`（L，〔A〕〔B〕:2984） | 中（RTL 站点为高） | M | A+B | 双方一致 |
| M13 | CSS Nesting：`&` 做文本替换（`css.go:520-539`）而不是 `:is(parent)`，因此 specificity 错、`& + &` 不做交叉组合、字符串里的 `&` 也会被替换 | N §nest-selector | `css.go:517-538` | `parser/css_selector_parser.cc`（B）；`selector_checker.cc` kPseudoParent（L） | 中 | M | A+B | 双方一致，裁决见 §3 D12 |
| M14 | 嵌套声明与嵌套规则交错时顺序丢失：声明全部归父规则、排在嵌套规则之前 | N §mixing、§nested-declarations | 〔A〕〔B〕`css.go:492-518, 542-584` | `rule_set.cc`（L，〔B〕:1089） | 中 | S–M | A+B | 裁决见 §3 D12 |
| M15 | `::placeholder` 只应用 color/opacity（不支持 font-style、font-size 等），且只有静止和 focus 两组 | P §placeholder-pseudo | `el.go:7526-7569` | `selector_checker.cc`（L，〔A〕:3393） | 中 | M | A（B 列为部分、低） | 已复核确认，裁决见 §3 D13 |
| M16 | `::selection`/`::first-line`/`::backdrop` 只识别名字，没有消费者 | P §highlight-selectors、§first-line-pseudo；POS4 §backdrop | `css.go:1113-1121`（`isPseudoElement`） | `dom/element.cc`（L，〔A〕） | 中 | L | A+B | 双方一致（A 标高，B 标中，取中） |
| M17 | `::part()` 只支持单个名字、一层；`exportparts` 未实现 | SH §part、§exportparts-attr | `css.go:1615-1628`（单个 `partName`，在直接 shadow 内比较） | `part_names.cc`（B，〔A〕:26） | 中 | M | A+B | 裁决见 §3 D9 |
| M18 | 查询 API 没有 id/class 快速路径，对子树每个元素跑完整列表 | DOM（非 CSS） | `scripting.go:94-115` | SelectorQuery（未打开） | 中 | S | B | 已复核确认（无快速路径） |
| M19 | `@scope` 整块丢弃 | C6 §scoped-styles | `css.go:439`（`case "@scope", "@starting-style"`，〔B〕称丢弃） | `element_rule_collector.cc`（L，〔A〕:635） | 中 | L | A+B | 双方一致 |
| M20 | `::marker` 由专门的 marker widget 生成，允许属性的完整性未核实 | P §marker-pseudo | 〔A〕`el.go:3475, 4912` | `selector_checker.cc`（L，〔A〕:3540） | 中 | M | A（B 标低） | 未复核 |
| M21 | `:visited` 缺失（永不匹配，可接受），没有隐私模型 | S4 §link、§visited-privacy | `css.go:1372-1375` | `selector_checker.cc`（L，〔A〕:2558） | 中/低 | L | A+B | 双方一致 |
| M22 | `:state()` custom state 缺失 | S5 §custom-state | `css.go:1372-1375` | `selector_checker.cc`（L，〔A〕:3210） | 中 | M | A+B | 双方一致 |
| M23 | `:autofill`、媒体状态（`:playing/:paused/:muted/...`）缺失 | S4 §autofill、§video-state | `css.go:1372-1375` | `selector_checker.cc`（L，有 feature gate，〔A〕:3068-3108） | 中/低 | M | A+B | 双方一致 |
| M24 | `::file-selector-button`、`::-webkit-input-placeholder`、`::-webkit-scrollbar*` 不在伪元素白名单，被当作伪类 → 永不匹配 | P §file-selector-button-pseudo | `css.go:1113-1121` | `parser/css_selector_parser.cc`（B） | 中 | S | A+B | 双方一致 |
| M25 | `ComputedStyleForState` 递归重新解释全部继承祖先，不用 memo | 性能 | 〔A〕`extend.go:227,264`（结构与 `extend.go:223-262` 一致） | MPC（L） | 中 | M | A | 未复核 |
| M26 | 每次 focus 移动遍历全部 `focusDeps` | 性能 | 〔A〕`engine_live.go:301,317` | `dom/element.cc`（L）的 focus flags | 中 | M | A | 未复核 |

### 2.3 影响：低

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| L01 | `#a#b` 只保留后一个 id，specificity 也只计一次；`pseudoElem` 不计入 C | S4 §specificity-rules | `css.go:1068-1073`；〔A〕〔B〕`css.go:1515-1556` | `css_selector.cc`（L） | 低 | S | A+B | 裁决见 §3 D10 |
| L02 | 属性 `i`/`s` 标志：只识别结尾带空格的形式（`"x"i` 不识别）；`i` 用 Unicode `ToLower`，`s` 被丢弃，无法与 HTML 默认的大小写不敏感区分 | S4 §attribute-case | `css.go:1238-1244` | `selector_checker.cc`（L）、`parser/css_selector_parser.cc`（B） | 低 | S | A+B | 双方一致 |
| L03 | `[a~=v]` 用 Unicode `strings.Fields`，规范要求 ASCII whitespace | S4 §attribute-representation | `css.go:1835-1843` | `selector_checker.cc`（L） | 低 | S | A | 已复核确认，裁决见 §3 D1 |
| L04 | HTML 属性值默认大小写不敏感的列表（`[type=CHECKBOX]`）缺失 | HTML §Case-sensitivity of selectors | `css.go:1827` | `css_selector.cc` LegacyCaseInsensitiveMatch（L，〔B〕:115） | 低 | S | A+B | 裁决见 §3 D1 |
| L05 | `:required/:optional` 的适用集合包含 button/fieldset/optgroup/option | HTML | `dom.go:252-265`（`isFormControlNode`） | `selector_checker.cc`（L，〔A〕:2762-2787） | 低 | S | A+B | 裁决见 §3 D4 |
| L06 | `:read-write`：只看自身 `disabled`；任意非 `false` 的 contenteditable 值都算 | HTML | `dom.go:272-313` | `selector_checker.cc`（L，〔A〕:2749） | 低 | S | A+B | 裁决见 §3 D3 |
| L07 | `:lang()`：只支持单个 range、前缀匹配；不支持列表、`*` 通配、`xml:lang`、Content-Language | S4 §the-lang-pseudo | `css.go:1363`、`css.go:1967-1975` | `selector_checker.cc`（L，〔A〕〔B〕:2961） | 低 | S | A+B | 裁决见 §3 D5 |
| L08 | `:link/:any-link` 只覆盖 HTML `a/area[href]`（SVG `a` 等不算）；不区分 visited | S4 §the-any-link-pseudo | `css.go:1946-1951` | `selector_checker.cc`（L，〔A〕:2553） | 低 | S | A+B | 裁决见 §3 D2 |
| L09 | `:defined` 恒真（`:not(:defined)` 永不生效） | S4 §the-defined-pseudo；HTML | `css.go:1365` | `selector_checker.cc`（L，〔A〕:3164） | 低 | S | A+B | 双方一致 |
| L10 | `:indeterminate`、`:default` 缺失 | S4 §checked、§the-default-pseudo；HTML | `css.go:1372-1375` | `selector_checker.cc`（L） | 低 | S | A+B | 双方一致（A 对 `:indeterminate` 标高，未提出新证据） |
| L11 | `:host` 没按 featureless 处理：`.foo:host` 会匹配带 class 的 host；`:host()/:host-context()` 接受复杂 selector list（规范只允许一个 compound）；`:host-context` 只沿普通 Parent 上行 | SH §host-selector | `css.go:1272-1277`（`parseSelectorList(arg)`）；`css.go:1629-1638` 之后落到 `simpleSelector.matches`（`css.go:1790-1805`）检查 classes | `parser/css_selector_parser.cc`（B）；`selector_checker.cc`（L，〔A〕:3612,3657） | 低 | M | A+B | 部分成立，裁决见 §3 D8 |
| L12 | `::slotted()` 参数接受完整 selector list（规范只允许一个 compound）；只检查一个 `assignedSlot` | SH §slotted-pseudo | `css.go:1088-1089`；`css.go:1600-1614` | `parser/css_selector_parser.cc`（B） | 低 | M | A+B | 部分成立，裁决见 §3 D8 |
| L13 | 命名空间 `ns|E`、`*|*`、`[ns|a]`、`@namespace` 缺失；DOM 适配丢掉 namespace；tag 一律小写 | S4 §type-nmsp、§attrnmsp | `css.go:1059`；`html.go:41-50` | `parser/css_selector_parser.cc`（B） | 低 | M | A+B | 裁决见 §3 D1 |
| L14 | pseudo-element 链：只存一个 `pseudoElem`，后者覆盖前者；不保存单冒号/双冒号的区别 | S4 §pseudo-element-syntax | `css.go:1084-1093` | `selector_checker.cc`（L） | 低 | L | A | 未复核 |
| L15 | `splitTopLevel`/`tokenizeSelector` 用括号深度计数，字符串里的 `)`/`]` 会打乱深度 | S4 §grammar | 〔B〕`css.go:974-1046` | token 流（B） | 低 | M | B | 未复核（会被 H04 的重写覆盖） |
| L16 | `:has-slotted` 缺失 | SH §the-has-slotted-pseudo | 〔B〕 | `selector_checker.cc`（L，〔B〕:2642） | 低 | S | B | 未复核 |
| L17 | `:local-link`、`:unchecked`、`:volume-locked` 缺失；Blink 本版也没有实现前两个 | S5 §local-pseudo；S4 §checked | `css.go:1372-1375` | `css_selector.cc`（L）的名字映射中没有 | 低 | M | A+B | 双方一致 |

---

## 3. 分歧裁决

| # | 分歧 | A 说 | B 说 | 代码显示 | 裁决 |
|---|---|---|---|---|---|
| D1 | type/class/属性运算符是否完整 | 部分，高（namespace、quirks、Unicode whitespace、大小写） | HTML 下完整 | `simpleSelector.matches`（`css.go:1790-1805`）与 `attrSelector.matches`（`css.go:1819-1849`）对 HTML 正确；`~=` 用 `strings.Fields`（`css.go:1840`）；`html.go:50` 把 tag 小写、`html.go:41-48` 丢掉属性 namespace | HTML 场景**基本完整**。偏差（Unicode whitespace、namespace、默认大小写列表）降为**低**（L03/L04/L13）。B 的未核实项“SVG camelCase”已解决：DOM 侧也小写，两边一致地不区分大小写 |
| D2 | `:link/:any-link` | 部分，高 | 完整 | `css.go:1946-1951` 只认 `a/area[href]` | 对 HTML 页面完整；SVG 链接是边角情况。降为**低**（L08） |
| D3 | `:read-only/:read-write` | 部分，高 | 基本完整，低 | `dom.go:272-313`：contenteditable 继承、designMode、文本 input types 都有；fieldset 继承的 disabled 未处理 | **低**（L06） |
| D4 | `:required/:optional` | 有偏差，高 | 有偏差，低 | `dom.go:252-265` 的适用集合过宽，但对常见的 `input:required` 结果正确 | **低**（L05） |
| D5 | `:lang()` | 部分，高 | 部分，低 | `css.go:1967-1975`：单个 range 前缀匹配能覆盖 `:lang(zh)` 等常见写法 | **低**（L07） |
| D6 | `:root` | 有偏差，高 | 有偏差，低 | `dom.go:388-395`：父节点为 nil 或非元素即为 root；qui 的 portal/dialog 顶层根（`engine_live.go:71` 注释“every top-level element”）也会匹配 | 取**中**（M01）：除游离节点外，还影响 qui 多根和 DocumentFragment 查询 |
| D7 | `:focus-within` | 有偏差，高（查询与计算样式不一致） | 部分，低 | `scripting.go:66-82` 只放焦点目标；`extend.go:237-244` 放焦点及全部祖先；`css.go:1280` 两者共用一个 kind | A 的根因**确认**。cascade 路径靠归一化基本可用，错在 JS 查询和 `:focus` 被污染，取**中**（M05） |
| D8 | `:host`/`:host()`/`::slotted()` | 部分或有偏差，高 | 基本完整，低 | `css.go:1272-1277` 和 `css.go:1088-1089` 都用 `parseSelectorList`；`.foo:host` 落到 `matches` 检查 host 的 class；只检查一个 `assignedSlot`（`css.go:1601`） | A 指出的偏差**成立**，B 的“基本完整”**部分否定**。但合法作者 CSS 很少触发这些偏差，取**低**（L11/L12） |
| D9 | `::part`/`exportparts` | 高 | 低 | `css.go:1615-1628`：单名、一层；grep 不到 exportparts（B） | 组件库（Shoelace 类）依赖 exportparts，取**中**（M17） |
| D10 | specificity 偏差 | 高（与单 id 模型合并） | 低 | `css.go:1068-1073` | 只影响 `#a#b` 这种罕见写法和伪元素之间的比较，取**低**（L01） |
| D11 | `:active`/`:focus-visible` | 部分，高 | 低 | `compute.go:476-486`：Active variant 固定附带 hover；`css.go:1661-1663` | 属于 variants 模型的问题，并入 H11；单列项取**中**（M06） |
| D12 | Nesting `&` 与嵌套声明 | 高 L / 高 M | 中 M / 低 S | `css.go:517-538` 是文本替换；常见写法（`&:hover`、`& .x`）结果正确 | `&` 取**中、M**（M13）；嵌套声明顺序取**中、S–M**（M14） |
| D13 | `::placeholder` | 部分，高 | 部分，低 | `el.go:7526-7569` 只读 color/opacity | A 的事实**确认**，取**中**（M15） |
| D14 | `::before/::after` 的根因 | 不是统一伪元素树（高，L） | 只有静止态（高，M） | `compute.go:512-513` 固定传 `selectorState{}` | 两个根因都成立，合并为 H06，分两档改动量 |
| D15 | `:has` 实验缺陷清单 | 5 项 | 3 项 | diff 中全部可见（§3.6） | 取并集，H03 全部确认。B 的“按元素收窄”和 A 的“批次覆盖”是同一缺陷 |
| D16 | WPT 计数 | selectors 986 个 markup，476 harness / 341 reftest | 558 个测试，301 harness / 227 reftest | 重新计数（§5）：harness 476、reftest 342 | **B 的 selectors 计数否定**。用 `echo $list \| xargs` 复现会得到 301，原因是文件名含特殊字符时 xargs 管道断裂，空字符安全的计数为 476 |
| D17 | `:is/:where/:not` 是否完整 | 部分或有偏差 | 完整 | 匹配与 max specificity 正确（`css.go:1932-1945`）；无效参数处理归 H04，依赖提取归 H01 | 匹配**完整**；剩余问题已分别计入 H01/H04，不另列 |

共裁决 **17** 处分歧。

---

## 4. 结构性问题

1. **解析器缺少“有效性”这一第一类结果。** `parseSimple` 总返回一个 compound（`css.go:1048-1080`），未知名字一律变成 `pseudoUnsupported`。普通列表要求一项失败即整体失败，`:is/:where` 应宽容，`:not/:has` 应严格，这三种策略因此无法区分。**Blink**：`CSSSelectorParser`（BSD）在 token 流上做递归下降，未知 PseudoType 直接失败；`:is/:where` 在自己的 `failed_parsing_` 作用域内宽容处理。规范在语法层定义有效性，按这个结构实现，H04 这一类偏差会一起消失。
2. **匹配元数据和失效元数据分开维护。** 结构 pseudo 的枚举表在 `css.go:823-826` 和 `css.go:790-792` 各写了一份，sibling 检测只看顶层，于是新增 matcher 能力时失效漏登记（H01、H03①）。**Blink**：`RuleInvalidationDataVisitor`（BSD）用一个 visitor 递归访问逻辑参数，统一产出 class/id/attr/pseudo → invalidation set。**要求**：同一个 AST visitor 同时产出匹配所需和失效所需的元数据。
3. **“重算子树”和“传播失效”混成一步。** 用 dirtyKind 表示失效能达到的范围，用 scope 决定子树，`restyleWalk` 不截断（H08–H10）。每发现一个全文档重算，就加一个特例（`dirtyLocalParent`、`dirtyStyleAttr`、`hasIdentityInHas`、`hasNarrow`）。**Blink**：分三个阶段，依次是特征提取（`rule_invalidation_data.cc`，B）、积累变更（`pending_invalidations.cc`，B）、下行时只给命中的元素打 `kLocalStyleChange`（`style_invalidator.cc`，B）。重算阶段再按继承属性是否变化决定是否下行。新特性只需在特征提取处登记，失效范围由数据决定，不依赖“页面是否有 `:has`”这类全局开关。
4. **`:has` 失效没有方向，也没有“是否参与过检查”的信息。** `hasScope` 只看静态键（H09）；实验加了按规则配对的参数键，但仍是静态近似（H03）。**Blink**：匹配时设置 `AffectedBySubjectHas/NonSubjectHas/PseudoInHas` 以及 ancestor/sibling flags（`node_rare_data.h`，B），变更时同时要求 flags 和参数特征命中，subject 只做局部重算（`style_engine.cc:1616-1630`，L）；任何改变相邻顺序的插删都无条件失效（`style_engine.cc:2447-2458`，L）。Blink 自身也承认跨规则存在保守失效，它的优势在于保守程度可控、有方向，而不是零误报。
5. **状态是预计算 variants，不是 DOM 的真实状态。** 有三条各自解释状态的路径：cascade variants（`compute.go:417-505`）、查询（`scripting.go:66-82`）、`ComputedStyleForState`（`extend.go:223-262`）。表单伪类读取内容属性，并为此反写属性（`el.go:743-760`）。**Blink**：hover/focus/active/checked/placeholder-visible 都是元素上的真实状态，匹配时读取并设置依赖 flags，状态变化调用 `PseudoStateChanged`；hover 预计算（`kPrecomputedHoverMatch`）只是可回落的优化。**要求**：`Node` 增加状态位集，由同一个匹配上下文服务 cascade、`matches/querySelectorAll` 和 CSSOM。
6. **匹配成本没有上界保护**（H07、H12）。**Blink**：SelectorFilter（祖先 bloom）、RuleData 自带的 bloom 与桶覆盖标记、`kSelectorFailsCompletely/AllSiblings` 剪枝、NthIndexCache、CheckPseudoHas 的遍历上界、缓存和 fast-reject、MatchedPropertiesCache。
7. **Shadow 没有独立的 tree context**（H13）。树语义分散在 Parent、`inheritParent`、`assignedSlot`、`renderKids` 中，matcher 在局部分支里临时改写目标节点（`css.go:1600-1638`）。**Blink**：SelectorChecker 的 context 带 tree scope，parent 遍历在 host 边界停止，part 使用独立的名字映射（`part_names.cc`，B）。

### 变更类型 × 重算范围（两份报告合并，核心行已复核）

| 变更 | htmlcss 今天 | Blink 机制 | 重算元素（htmlcss / Blink） |
|---|---|---|---|
| 叶子 class 切换，无 `:has`、无结构规则 | `dirtySelf` → 自身子树 | class invalidation set | 1（叶子）/ 0–1 |
| 同上，页面上有 `:has`，但该 class 不在 `:has` 参数中 | `dirtyLocalParent` → 父元素整棵子树（`engine_live.go:509-515, 788-792`） | 与是否有 `:has` 无关 | 兄弟数 × 子树 / 0–1 |
| class 在 `:has` 参数中（`html:has(.open)`） | `hasScope` → 文档根（`selector_invalidation.go:89-145`） | subject `kLocalStyleChange`，非 subject 走 set | 全文档 / subject 加命中的后代 |
| 容器 class（`body.dark`，规则 `.dark .card`） | 整棵子树，无截断（`engine_live.go:1013-1027`） | descendant set 只命中 `.card`，继承属性变化才下行 | 子树全部 / `.card` 数 + 继承路径 |
| 无关属性（`data-*`），无 `:has` | 自身子树（`engine_live.go:498-501`） | 没有对应 set → 0 | 子树全部 / 0 |
| 文本变更 | `markDirty`，可能被 hasScope 放大 | 只检查 `:empty`/`:has` 依赖 | ≥1 / 通常为 0 |
| 插删，结构规则相关 | 父元素子树 | nth set 或只失效后一个兄弟 | 全部兄弟 × 子树 / 受影响的兄弟 |
| 插删，有 `:has` | `dirtyParent` + hasScope（实验收窄，有漏失效） | flags + 特征；相邻顺序变化无条件失效 | 最坏全文档 / 带 flag 的 subject |
| hover 链接（`a:hover{color}`） | 绘制期换 variant，不重算 | `AffectedByHover` 局部重算 | 0 / hover 链上受影响者 |
| hover 改布局（`.card:hover{transform}`） | 依赖表 → 依赖元素子树（可能被 hasScope 放大） | 同上，加非主体 hover set | 依赖子树 / 受影响元素 |
| focus 输入框 | 换 variant；遍历全部 `focusDeps`（〔A〕） | focus/focus-within flags | 0 或依赖子树 / 焦点链 |

---

## 5. WPT

合并时的重新计数口径：文件扩展名为 `.html/.htm/.xhtml/.xht/.svg/.xml`，排除 `reference/`、`support/`、`*-ref.*`、`*-ref-*`；用空字符安全的管道 grep，包含 `testharness.js` 计为 harness，包含 `rel=match|mismatch` 计为 reftest（两类可能重叠，crashtest 等两类都不算）。

| 目录 | 测试入口 | harness | reftest | 备注 |
|---|---:|---:|---:|---|
| `selectors/`（含子目录） | 853 | 476 | 342 | A 的 476/341 与此一致；B 的 558/301/227 **否定** |
| ↳ `selectors/parsing/` | 24 | 24 | 0 | 双方一致 |
| ↳ `selectors/query/` | 2 | 2 | 0 | |
| ↳ `selectors/invalidation/` | 148 | 81 | 61 | 文件名含 `has` 的非 ref 文件 72 个（B 写 75）；包括 `has-with-not.html`、`has-in-adjacent-position.html`、`has-with-nth-child.html`、`has-with-nth-child-sibling-remove.html`、`has-sibling-insertion-removal.html`、`has-complexity.html`，正好对应 H03 |
| ↳ `selectors/i18n/` | 45 | 44 | 1 | `:lang`/`:dir` |
| 顶层 `selectors/has-*` | 44 | — | — | |
| `css-nesting/` | 47 | 24 | 17 | |
| `css-shadow/`（css-scoping、css-shadow-parts 已并入此目录） | 208 | 91 | 113 | |
| ↳ `css-shadow/part/` | 49 | 41 | 7 | 含 `simple-forward.html`（exportparts） |
| `css-pseudo/` | 388 | 65 | 273 | 多数是布局或绘制 reftest，超出本模块 |

**最便宜的切入点：**
1. **Go 不变式测试**（不需要 Chrome）：样式化 → mutation → `FlushPendingStyles`，再与从零 `Restyle()` 的结果逐元素比较。按 `selectors/invalidation` 中 72 个 has 测试的 DOM 和选择器改写，能系统性抓出 H01/H03 一类漏失效。
2. **parsing**：暴露“selector 是否有效 + 规范化序列化”的 Go API，即可跑 `selectors/parsing` 24 个文件的 `test_valid_selector/test_invalid_selector` 数据表，再加 `query/` 2 个，共 26 个。
3. **静态匹配 reftest → 计算样式 golden**：仓库已有 Chrome 录制的计算样式 golden（`dom_style_test.go` 加 `testdata/style`）和布局 golden（`dom_layout_test.go` 加 `testdata/layout`，A 计为 131 对）。布局 golden 发现不了只改颜色的差异，选择器测试应优先走计算样式 golden。
4. **`restyled/op` 计数基准**：沿用 `restyle_bench_test.go`（B），为上表每一行建门槛。
5. 原始 testharness 的 invalidation 测试需要 q-browser 的 JS 运行器；是否已有可直接使用的 runner，两份报告都**未核实**。

---

## 6. 合并后的重做顺序

| 步 | 工作 | 验收标准 |
|---|---|---|
| 0 | **基线与不变式框架**：增量结果与全量 Restyle 的对比 harness；`restyled/op` 基准；固定三类计数（失效遍历数、selector/cascade 重算数、widget 应用/布局数） | 131 对布局 golden 和计算样式 golden 全量运行并记录基线；不变式 harness 能复现 H01 和 H03①–④（先确认用例会失败） |
| 1 | **止血（S）**：补全结构 pseudo 枚举，并让 sibling 检测递归进入逻辑参数（H01）；实验要么按 H03 补齐（嵌套 `:has` 参数递归或保守设 `any=true`；参数含 `+`/`~`/位置伪类时强制命中；narrow 只作用于本次 child-list 的 dirty 且取并集），要么先撤回；`:scope` 接收 scoping root（H02）；`:root` 只匹配 documentElement（M01）；`CompileSelectors` 遇到任一无效项即报错 | 第 0 步的失败用例全部通过；改写自 `has-with-not`、`has-in-adjacent-position`、`has-with-nth-child`、`has-sibling-insertion-removal` 的不变式测试通过；`:scope` 用例通过 |
| 2 | **token 化 selector 解析器（M）**：列表、宽容和严格三种策略；未知名字使规则无效；`of S`；严格 An+B；`i/s` 标志；namespace（至少 `*|`、`svg|`）；带 Blink 别名的伪元素注册表；`:host()`/`::slotted()` 限定为 compound；Nesting 在 AST 层实现 `&` = `:is(parent)`，并保留嵌套声明顺序 | `selectors/parsing` 24 个加 `query/` 2 个，共 26/26；`css-nesting` 24 个 harness 中的解析和 specificity 用例通过；golden 无回归 |
| 3 | **DOM 状态位 + 统一匹配上下文（M）**：`Node` 状态位（checked/indeterminate/placeholder-shown/validity/in-range/effective-disabled/open/popover-open/modal/target/dir）；不再反写 `checked`；输入时更新 placeholder-shown 和 validity；拆分 focus 与 focus-within；cascade、`Matches/QueryAll` 和 `ComputedStyleForState` 共用一套状态解释 | `matches()` 与 getComputedStyle 的一致性测试通过；`selectors/` 中 placeholder-shown、checked、invalid、dir 相关测试改写后通过（数量待逐项归属）；`:has(:checked)` 不变式测试通过 |
| 4 | **invalidation sets + 重算截断（L，核心）**：特征提取与匹配元数据由同一个 visitor 产出；descendant/sibling/nth sets；PendingInvalidations；`restyleWalk` 在继承属性未变时不进入子元素；去掉“全局有无 `:has`”的分流 | §4 表每行的 `restyled/op` 达到 Blink 列的量级（无关属性 0；容器 class ≤ 命中数 + 继承路径）；随机 mutation 的 fuzz 与全量结果差异为 0 |
| 5 | **`:has` 正式失效（M，依赖第 4 步）**：匹配期写入 flags；flags 与参数特征同时命中才向上查找；subject 局部重算；相邻顺序变化无条件失效；删除 `hasScope/hasNarrow` | `selectors/invalidation` 72 个 has 测试的移植版通过；`html:has(.x) .y` 加 3k 元素的 fixture 上，无关插入的 `restyled/op` 等于新增元素数；`has-complexity.html` 原规模（25,000 节点）不超时 |
| 6 | **交互态改为 live 状态匹配（L，依赖第 3、4 步）**：状态作为匹配输入；hover/focus 链变化走伪类失效；保留主体 `:hover` 预计算作为可回落优化；可聚焦性与 CSS 解耦（M07） | `:hover::after`、`:hover:focus`、`:has(.btn:hover)`、`li:has(+ li:hover)`、两个非主体状态 compound 的测试通过；去掉 10 个触发器的上限；`focus-visible*` 中可移植部分通过 |
| 7 | **匹配性能（M，可与第 4 步并行）**：桶细化到 selector 粒度并以 id 优先；祖先 bloom；MatchStatus 剪枝；Nth 缓存；`:has` 遍历上界与单次 recalc 内的缓存；查询 API 快速路径；最后评估 MPC | 1k 规则 × 5k 元素基准的单元素匹配耗时下降 ≥3×；长列表 nth 从 O(n²) 降到 O(n)；golden 无新增差异 |
| 8 | **Shadow tree context（L）**：按 tree 建规则索引和标志；slot 或 sheet 变化做局部失效；多名 `::part` 和 `exportparts` | `css-shadow` 91 harness / 113 reftest 建立逐项结果；`part/simple-forward.html` 通过；shadow/slot 变更不触发全树 Restyle |
| 9 | **统一伪元素表示**：先做 before/after（带状态）、marker、placeholder（全部允许属性）、file-selector-button，再做 first-letter/first-line/selection/backdrop | `css-pseudo` 65 harness / 273 reftest 建立逐项结果；颜色类断言用计算样式或像素比较 |

---

## 7. 被否定或降级的结论

后续审计不要重复报告以下结论：

- **B：`css/selectors` 共 558 个测试（301 harness / 227 reftest）**：否定。正确值为 853 个入口，476 harness，342 reftest。B 的 css-shadow 209 和 css-pseudo 394 也有小幅偏差，正确值分别为 208 和 388。
- **B：invalidation 下 has 测试 75 个**：修正为 72 个（不含 ref 文件）。
- **A：type selector、class selector、`[a]`/`[a=v]`/`[a^=v]`/`[a*=v]` 的影响为“高”**：降为低。HTML 场景下匹配正确，偏差只在 namespace、quirks 和 Unicode whitespace。
- **A：HTML 属性值默认大小写的影响为“高”**：降为低（L04）。
- **A：`:any-link`、`:read-only/:read-write`、`:required/:optional`、`:lang`、`:host`、`::slotted`、重复 id specificity 的影响为“高”**：均降为低（D2–D5、D8、D10）。
- **A：`::part`/`exportparts`、`::selection`、`::backdrop`、`:target`、`:open` 等、`:dir`、`:empty`、`:checked`、`:disabled`、`:valid` 家族、Nesting 的影响为“高”**：降为中。
- **B：`:host/:host()/:host-context()` 与 `::slotted()`“基本完整”**：部分否定。`.foo:host` 会匹配，参数也不限定为 compound（L11/L12），但影响仍为低。
- **B：`:not()`“完整”**：部分否定。复杂参数的匹配正确，但 `:not(:unknown)` 恒真（H04），这一点 B 自己在 2.1 也已指出。
- **B：`:focus-within` 影响为低**：升为中。查询路径与计算样式路径不一致（M05）。
- **B：嵌套声明顺序为低、S**：升为中、S–M（M14）。
- **B：`:root` 影响为低**：升为中（M01）。
- **B 的未核实项“HTML 解析器是否保留 SVG camelCase”**：已解决。`html.go:50` 会小写 tag，与选择器的小写一致。
- **实验注释的前提“不含参数键的新增/移除元素不能翻转规则”**：否定（H03②）。
- **“Blink 的 `:has` 失效是逐规则精确的”**：否定。`style_engine.cc:1622-1626`（L）的 TODO 承认存在跨规则的保守失效。
- **`has_restyle_test.go` 注释里的网站元素数与耗时**：两份报告都没有独立采样，仍未核实，不能作为验收依据。
