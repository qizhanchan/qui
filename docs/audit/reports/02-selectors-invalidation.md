# 1. 现状概述

**结论：应重做选择器的语法树、匹配上下文和失效依赖模型，保留现有规则分桶、批处理调度及 widget 应用层作为迁移基础。未提交的 `:has()` 实验可以提供预过滤思路，但目前存在可由源码推导的漏失效路径，不宜直接合入作为长期方案。**

本报告是只读源码审计。未运行 Chromium、Go 测试、WPT 或性能基准；下面的复杂度是算法估计，实际耗时、通过数均为**未核实**。

## 1.1 基线及引用约定

已核对本地版本：

| 来源 | 版本 |
|---|---|
| qui | `f2eb2632f1ab588bdac222e66841498cb0f04af1`，另有用户指出的六个 `htmlcss` 文件未提交修改 |
| CSSWG | `804b7b0055e80dfaba091e7f32a4bca303e569e3` |
| WHATWG HTML | `0e292f402d0c3dd17fe00c1bb2ef3a3c94cd8bce` |
| Chromium | `24c111ff23b5271a51123516d85f6c2602e8caba` |

路径约定：

- `htmlcss/...`、`style.go`：相对于 `/opt/go_work/src/github.com/qizhanchan/qui`。
- `q-browser/...`：相对于 `/opt/go_work/src/github.com/qizhanchan`。
- `core/...`：相对于 `/opt/cpp_work/chromium/src/third_party/blink/renderer`。
- WPT 路径相对于 `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css`。
- 规范路径相对于 `/opt/cpp_work/specs/csswg-drafts`；HTML 的 `source` 相对于 `/opt/cpp_work/specs/whatwg-html`。

规范缩写：

| 缩写 | 文件 |
|---|---|
| S4 | `selectors-4/Overview.bs` |
| S5 | `selectors-5/Overview.bs` |
| SH | `css-shadow-1/Overview.bs` |
| N | `css-nesting-1/Overview.bs` |
| P | `css-pseudo-4/Overview.bs` |
| C6 | `css-cascade-6/Overview.bs` |
| POS4 | `css-position-4/Overview.bs` |
| HTML | WHATWG HTML `source`，§“Matching HTML elements using selectors and CSS”→“Pseudo-classes”，从 `source:81690` 开始 |

**固定版本的规范发生了迁移。** `css-scoping-1/Overview.html:1` 和 `css-shadow-parts-1/Overview.html:1` 只有重定向内容；实际规范合并在 SH。SH §`#intro` 明确记录了更名、合并以及 `@scope` 移至 CSS Cascade 6。下文据此引用，未把重定向页当作规范正文。

表中的 `L` 表示 **LGPL**，`B` 表示 **BSD**，均已检查相应文件头。网站影响及 S/M/L 是工程判断，不是站点实测。

## 1.2 当前实现路径

1. **分层基本清楚，但实现集中在大文件。** `CLAUDE.md:113` 规定 root、widgets、htmlcss 的导入方向，`CLAUDE.md:185` 描述 live `El` 路径。`Style` 的“零值表示未指定”实际约定位于 `style.go:11`。本模块不应再借助 `Style` 的零值表达选择器状态或失效语义。

2. **选择器实现主要在 `css.go`，不是 `selector_engine.go`。** `Selector` 是 compound 链，只有四种 combinator；compound 保存 tag、单个 id、classes、attributes、pseudos，以及单个 pseudo-element 名称。见 `htmlcss/css.go:18`、`:104`、`:125`。`selector_engine.go` 只是把 qui 查询转接至投影 DOM，见 `htmlcss/selector_engine.go:13`、`:17`。规范要求的匹配算法见 S4 §`#match-against-element`；Blink 对应入口是 `core/css/selector_checker.cc:519`（L）。

3. **已有真正的候选规则索引。** `ruleIndex` 包含 class/id/tag/attribute/root/universal 桶，候选签名缓存上限为 65,536；多桶结果排序、去重。见 `htmlcss/css.go:2117`、`:2219`、`:2287`、`:2333`。但桶装的是 **rule 编号**，进入候选后还遍历该 rule 的全部 selectors，见 `htmlcss/compute.go:852`、`:868`。Blink 的 `RuleData`、桶覆盖标记与快速路径更细，见 `core/css/rule_set.cc:629`、`:681`，`core/css/element_rule_collector.cc:611`、`:642`（均 L）。

4. **匹配是右向左递归搜索。** 对 descendant 和 general sibling 会回溯尝试所有候选，见 `htmlcss/css.go:1675`。`:has()` 对后代或后续 sibling 子树做递归扫描，见 `htmlcss/dom.go:334`。未见该路径具有祖先过滤器、`:has()` 结果缓存或按 combinator 推导的遍历距离上限。Blink 分别使用祖先过滤器及 `:has()` traversal scope/cache，见 `core/css/selector_filter.h:44`（L），`core/css/selector_checker.cc:2030`（L）。

5. **交互状态是预计算 variants 加触发器补丁。** `computeNode` 最多建立七个 variants，见 `htmlcss/compute.go:417`、`:443`；`linkAncestorState` 枚举祖先及前置 siblings，用逐个触发器匹配发现依赖，最多记录十个，见 `htmlcss/el.go:435`、`:5644`、`:5691`。这与 Blink 在真实元素状态上匹配、同时记录依赖标记的模型不同，见 `core/css/selector_checker.cc:2570`、`:2648`（L）。

6. **失效主要表示“重走哪棵子树”。** dirty 类型、结构特征、scope 合并及 restyle walk 分别位于 `htmlcss/engine_live.go:393`、`:431`、`:744`、`:989`。即使某个元素样式相等，通常仍继续计算后代，见 `:1013`、`:1020`。Blink 把“失效遍历”与“重新计算样式”分开，见 `core/css/invalidation/pending_invalidations.cc:21`、`core/css/invalidation/style_invalidator.cc:108`、`:257`（B）。

7. **`computeMemo` 不是跨元素样式共享。** key 是 `(*Node, *ComputedStyle)`，每个 pass 清空，见 `htmlcss/engine_live.go:897`。Blink 的 MatchedPropertiesCache 按匹配声明及附加上下文查找，并验证继承和显式 `inherit`，见 `core/css/resolver/matched_properties_cache.cc:106`、`:179`、`:201`（L）。

## 1.3 覆盖声明核验

`COVERAGE.md` 同时存在高估和滞后，不能作为验收依据：

| 声明 | 源码核验 |
|---|---|
| `:focus-within` 归一化到 `:focus`，标为支持，`htmlcss/COVERAGE.md:173` | 确实归一化，但这违反两者的独立语义，`htmlcss/css.go:1280`、`:1873`；S4 §`#the-focus-pseudo`、`#the-focus-within-pseudo`；Blink 分开处理，`core/css/selector_checker.cc:2570`、`:2593`（L）。 |
| `:has()` 仅支持 simple descendant，`htmlcss/COVERAGE.md:180` | 已过时：解析及匹配支持四种 relative combinator 和复杂参数，`htmlcss/css.go:888`、`htmlcss/dom.go:334`；但语法限制、状态依赖及失效仍不完整。S4 §`#relational`；Blink `core/css/selector_checker.cc:2117`（L）。 |
| `:checked`、`:disabled` 完整支持，`htmlcss/COVERAGE.md:178` | 高估：匹配核心仍是属性存在性，`htmlcss/css.go:1891`；未覆盖 HTML 的适用元素、selectedness、实际 disabled 状态等。HTML §“Pseudo-classes”；Blink `core/css/selector_checker.cc:2724`、`:2848`（L）。 |
| `:placeholder-shown` 缺失，其他伪元素不生成，`htmlcss/COVERAGE.md:179`、`:184` | 已有简化 `:placeholder-shown`、placeholder 颜色/透明度和部分 first-letter，`htmlcss/css.go:1960`、`htmlcss/el.go:7527`、`:3684`。P §`#placeholder-pseudo`、`#first-letter-pseudo`；Blink `core/css/selector_checker.cc:2435`、`:3393`，`core/dom/element.cc:11169`（L）。 |
| block children 不生成 before/after，`htmlcss/COVERAGE.md:181` | 已有部分真实 pseudo box 路径，`htmlcss/el.go:3353`、`:3707`；因此文档也低估了当前实现，但尚不足以证明完整。P §`#generated-content`；Blink `core/dom/element.cc:11367`（L）。 |

# 2. 差距表

“完整”只用于核实过的限定行为；“部分”包含静态匹配可用但动态失效不完整的情况。所有普通 pseudo-class 的标准 specificity 为 `(0,1,0)`，普通 pseudo-element 为 `(0,0,1)`；特殊规则另列。依据为 S4 §`#specificity-rules`、SH §`#host-selector`、`#slotted-pseudo`，Blink `core/css/css_selector.cc:249`（L）。

## 2.1 基础语法、组合及逻辑选择器

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现及许可 | 影响 | 量 |
|---|---|---|---|---|---|
| type selector | S4 §`#type-selectors`、`#case-sensitive` | **部分**：HTML tag 匹配可用；统一 lowercase，DOM 不保存 namespace，不能覆盖 XML/SVG 完整语义。`htmlcss/css.go:1059`、`:1795`；`htmlcss/html.go:50` | `core/css/selector_checker.cc:1520`，QualifiedName 匹配（L） | 高 | M |
| universal selector | S4 §`#the-universal-selector` | **部分**：裸 `*` 可用；namespace-qualified universal 缺失。`htmlcss/css.go:1795` | `core/css/selector_checker.cc:1522`（L） | 中 | M |
| namespace：`ns|E`、`*|E`、`|E`、默认 namespace | S4 §`#namespaces`、`#type-nmsp` | **缺失**：selector 只有 tag 字符串，Node 也没有 namespace 字段。`htmlcss/css.go:104`；`htmlcss/dom.go:30` | `core/css/parser/css_selector_parser.cc:1358`、`:2304`（B）；`core/css/selector_checker.cc:1520`（L） | 中 | L |
| class selector | S4 §`#class-html`、`#case-sensitive` | **部分**：常规 class 可用；完整 quirks/文档语言语义未建立。`htmlcss/css.go:1064`、`:1801` | `core/css/parser/css_selector_parser.cc:1496`（B）；`core/css/selector_checker.cc:1524`（L） | 高 | M |
| ID selector及重复 ID simple selector | S4 §`#id-selectors`、`#specificity-rules` | **有偏差**：compound 只存一个 id；`#a#b` 后者覆盖前者，specificity 也只计一次。`htmlcss/css.go:106`、`:1070`、`:1528` | 每个 simple selector 独立保存、计数，`core/css/css_selector.cc:222`、`:254`（L） | 中 | M |
| descendant combinator | S4 §`#descendant-combinators` | **部分**：有正确回溯；复杂参数中的依赖提取不完整。`htmlcss/css.go:1698`、`:812` | `core/css/selector_checker.cc:519`；`core/css/selector_filter.cc:153`（L） | 高 | M |
| child combinator `>` | S4 §`#child-combinators` | **部分**：普通树可用，shadow host 存在专门补丁。`htmlcss/css.go:1682` | `core/css/selector_checker.cc:398`（L） | 高 | M |
| adjacent combinator `+` | S4 §`#adjacent-sibling-combinators` | **部分**：静态匹配可用；嵌套逻辑参数及 `:has()` 插删失效存在缺口。`htmlcss/css.go:1688`、`:812` | `core/css/style_engine.cc:2207`、`:2447`（L） | 高 | M |
| general sibling `~` | S4 §`#general-sibling-combinators` | **部分**：静态匹配可用；反复查前 sibling，且依赖提取只检查顶层 combinator。`htmlcss/css.go:1691`、`:812`；`htmlcss/dom.go:178` | `core/css/invalidation/style_invalidator.cc:155`（B）；`core/css/selector_checker.cc:409`（L） | 高 | M |
| 选择器列表、无效选择器及错误恢复 | S4 §`#invalid`、`#grouping`、`#grammar` | **有偏差**：所有列表都逐项保留成功分支；未知 pseudo 保留为 never-match；非法 attribute 可以被丢弃而扩大匹配。`htmlcss/css.go:914`、`:1076`、`:1372` | 普通列表有一项失败即失败，`core/css/parser/css_selector_parser.cc:265`、`:1613`（B） | 高 | L |
| escape、标点及 token 验证 | S4 §`#case-sensitive`、`#grammar` | **部分**：有 escape 处理，但 `parseSimple` 没有错误返回，跳过 stray byte，不能证明语法合法。`htmlcss/css.go:1048`、`:1099`、`:1134` | token 驱动且验证 token 类型，`core/css/parser/css_selector_parser.cc:1496`、`:1511`（B） | 高 | L |
| `:is()`，复杂参数、forgiving list | S4 §`#matches`、`#forgiving-selector` | **部分**：复杂匹配及 max specificity 已有；无效参数识别、pseudo-element 限制、动态依赖不足。`htmlcss/css.go:1338`、`:1939`、`:1542` | `core/css/parser/css_selector_parser.cc:1647`（B）；`core/css/selector_checker.cc:2519`（L） | 高 | M |
| `:where()` | S4 §`#zero-matches` | **部分**：匹配与零 specificity 已有；沿用 `:is()` 的语法及失效问题。`htmlcss/css.go:1341`、`:1536` | `core/css/css_selector.cc:258`（L）；`core/css/parser/css_selector_parser.cc:1662`（B） | 高 | M |
| `:not()`，复杂参数、严格列表 | S4 §`#negation` | **有偏差**：复杂参数可匹配，但复用宽松列表；未知 pseudo 的反转可能变成真。`htmlcss/css.go:1333`、`:1932` | `core/css/parser/css_selector_parser.cc:1732`（B）；`core/css/selector_checker.cc:2304`（L） | 高 | M |
| `:has()`：隐式 descendant、`>`、`+`、`~`及复杂 relative selector | S4 §`#relative`、`#relational` | **部分**：四种 relation 都有；匹配扫描范围宽、无结果缓存，动态状态与增量失效不完整。`htmlcss/css.go:888`、`:1590`；`htmlcss/dom.go:334` | `core/css/selector_checker.cc:2117`（L）；`core/css/check_pseudo_has_argument_context.cc:43`（B） | 高 | L |
| `:has()` 禁止嵌套、禁止非允许 pseudo-element、严格参数列表 | S4 §`#relational` | **有偏差**：没有对应上下文限制；参数继续使用通用 parser。`htmlcss/css.go:1328`、`:888` | `core/css/parser/css_selector_parser.cc:1613`、`:1709`（B）；匹配时另有重入防线，`core/css/selector_checker.cc:2144`（L） | 高 | M |

## 2.2 Attribute selectors

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现及许可 | 影响 | 量 |
|---|---|---|---|---|---|
| `[a]` | S4 §`#attribute-representation` | **部分**：存在性匹配已有；语法验证及 namespace 缺失。`htmlcss/css.go:1256`、`:1825` | `core/css/parser/css_selector_parser.cc:1511`（B）；`core/css/selector_checker.cc:1309`（L） | 高 | S |
| `[a=v]` | S4 §`#attribute-representation` | **部分**：字符串相等可用；HTML 默认大小写规则缺失。`htmlcss/css.go:1827` | `core/css/selector_checker.cc:1303`、`:1402`（L） | 高 | M |
| `[a~=v]` | S4 §`#attribute-representation`、`#whitespace` | **有偏差**：使用 Unicode `strings.Fields`，规范要求 CSS/HTML 的 ASCII whitespace。`htmlcss/css.go:1835` | `core/css/selector_checker.cc:1311`（L） | 中 | S |
| `[a|=v]` | S4 §`#attribute-representation` | **部分**：相等或 `v-` 前缀已有；通用属性语法和大小写缺口仍在。`htmlcss/css.go:1845` | `core/css/selector_checker.cc:1358`（L） | 中 | S |
| `[a^=v]` | S4 §`#attribute-substrings` | **部分**：含空参数不匹配规则；通用语法缺口仍在。`htmlcss/css.go:1829` | `core/css/selector_checker.cc:1345`（L） | 高 | S |
| `[a$=v]` | S4 §`#attribute-substrings` | **部分**：同上。`htmlcss/css.go:1831` | `core/css/selector_checker.cc:1352`（L） | 中 | S |
| `[a*=v]` | S4 §`#attribute-substrings` | **部分**：同上。`htmlcss/css.go:1833` | `core/css/selector_checker.cc:1339`（L） | 高 | S |
| `i` case flag | S4 §`#attribute-case` | **有偏差**：用 Unicode lowercase，`GRÜN` 等会被错误折叠；flag 分隔也只识别末尾普通空格形式。`htmlcss/css.go:1245`、`:1821` | ASCII 比较，`core/css/selector_checker.cc:1306`；token flag，`core/css/parser/css_selector_parser.cc:2159`（L/B） | 中 | S |
| `s` case flag | S4 §`#attribute-case` | **部分**：识别后丢弃，等同默认敏感；无法与 HTML 默认不敏感区分。`htmlcss/css.go:1243` | 独立 `kCaseSensitiveAlways`，`core/css/parser/css_selector_parser.cc:2167`（B）；其运行时开关默认值未核实 | 中 | S |
| HTML 默认属性值大小写、XML/SVG 属性名 | S4 §`#attribute-case`；HTML §“Case-sensitivity of selectors” | **有偏差**：统一 lowercase 属性名，值默认精确匹配；没有文档语言策略。`htmlcss/css.go:1253`、`:1820` | `core/css/selector_checker.cc:1402`、`:1417`（L） | 高 | M |
| attribute namespace：`ns|a`、`*|a`、`|a` | S4 §`#attrnmsp` | **缺失**：attribute 仅存 name 字符串，DOM 适配也丢失 namespace。`htmlcss/css.go:41`；`htmlcss/html.go:41` | `core/css/parser/css_selector_parser.cc:1516`、`:1530`（B） | 中 | M |

## 2.3 树结构、位置与语言 pseudo-classes

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现及许可 | 影响 | 量 |
|---|---|---|---|---|---|
| `:root` | S4 §`#the-root-pseudo` | **有偏差**：没有 element parent 就视为 root，包括 detached 普通元素。`htmlcss/dom.go:388` | 仅 documentElement，`core/css/selector_checker.cc:2948`（L） | 高 | S |
| `:scope` | S4 §`#the-scope-pseudo`、`#match-against-element` | **有偏差**：恒真，查询不传 scoping root。`htmlcss/css.go:1365`；`htmlcss/scripting.go:94` | `core/css/selector_checker.cc:3686`（L） | 高 | M |
| `:defined` | S4 §`#the-defined-pseudo`；HTML §“Pseudo-classes” | **有偏差**：恒真，未读 custom-element definition 状态。`htmlcss/css.go:1365`、`:1975` | `core/css/selector_checker.cc:3164`（L） | 中 | M |
| `:empty` | S4 §`#the-empty-pseudo` | **有偏差**：用 Unicode TrimSpace，NBSP 等也被忽略。`htmlcss/dom.go:315`。对普通空白，当前 S4 与 Blink 又不一致，见下文 | `core/css/selector_checker.cc:2306`，仍把非空 whitespace text 判为非空（L） | 高 | S |
| `:first-child` | S4 §`#the-first-child-pseudo` | **部分**：基本位置匹配及结构标记已有。`htmlcss/css.go:1881`、`:824`；复杂嵌套失效仍不足 | `core/css/selector_checker.cc:2344`（L） | 高 | S |
| `:last-child` | S4 §`#the-last-child-pseudo` | **部分**：同上。`htmlcss/css.go:1883`、`:824` | `core/css/selector_checker.cc:2359`（L） | 高 | S |
| `:only-child` | S4 §`#the-only-child-pseudo` | **部分**：同上。`htmlcss/css.go:1885`、`:824` | `core/css/selector_checker.cc:2386`（L） | 中 | S |
| `:nth-child(An+B)` | S4 §`#the-nth-child-pseudo` | **部分**：基本算式已有；parser 删除所有普通空格，未遵循 token microsyntax；每次线性数 siblings。`htmlcss/css.go:1382`、`:1887`；`htmlcss/dom.go:192` | token parser及 NthIndexCache，`core/css/parser/css_selector_parser.cc:1951`（B）；`core/css/selector_checker.cc:2446`（L） | 高 | M |
| `:nth-last-child(An+B)` | S4 §`#the-nth-last-child-pseudo` | **部分**：基本反向计数已有，同样缺少 token 验证及缓存。`htmlcss/css.go:1320`；`htmlcss/dom.go:233` | `core/css/selector_checker.cc:2470`（L） | 高 | M |
| `:nth-child(... of S)`、`:nth-last-child(... of S)` | S4 §`#the-nth-child-pseudo`、`#the-nth-last-child-pseudo` | **缺失**：参数整体交给 `parseAnB`，没有 selector list 字段语义。`htmlcss/css.go:1294`、`:1320` | `core/css/parser/css_selector_parser.cc:1966`（B）；`core/css/selector_checker.cc:2452`（L） | 高 | M |
| `:nth-of-type()` | S4 §`#the-nth-of-type-pseudo` | **部分**：按 tag 计数，缺 namespace。`htmlcss/dom.go:213` | `core/css/selector_checker.cc:2463`（L） | 高 | M |
| `:nth-last-of-type()` | S4 §`#the-nth-last-of-type-pseudo` | **部分**：静态匹配已有，但没列入结构 pseudo 检测。`htmlcss/css.go:1958`、`:823` | `core/css/selector_checker.cc:2489`（L） | 高 | S |
| `:first-of-type` | S4 §`#the-first-of-type-pseudo` | **部分**：静态匹配已有，结构失效检测遗漏。`htmlcss/css.go:1952`、`:823` | `core/css/selector_checker.cc:2352`（L） | 高 | S |
| `:last-of-type` | S4 §`#the-last-of-type-pseudo` | **部分**：同上。`htmlcss/css.go:1954`、`:823` | `core/css/selector_checker.cc:2373`（L） | 高 | S |
| `:only-of-type` | S4 §`#the-only-of-type-pseudo` | **部分**：同上。`htmlcss/css.go:1956`、`:823` | `core/css/selector_checker.cc:2421`（L） | 中 | S |
| `:lang()` | S4 §`#the-lang-pseudo` | **部分**：仅一个 range，沿 Parent 查 `lang`，做相等/短横线前缀；缺列表、extended filtering 和完整内容语言来源。`htmlcss/css.go:1363`、`:1967` | `core/css/selector_checker.cc:2961`（L）；extended ranges 的开关默认值未核实 | 高 | M |
| `:dir()` | S4 §`#the-dir-pseudo`；HTML §“Pseudo-classes” | **有偏差**：`ltr` 恒真，`rtl` 永不匹配。`htmlcss/css.go:1367` | 使用 cached directionality，并在查询时处理 slot assignment，`core/css/selector_checker.cc:2984`（L） | 高 | M |

`:empty` 必须分开记录两个目标：固定版本 S4 允许 document whitespace children；固定版本 Blink 在 `core/css/selector_checker.cc:2325`（L）明确仍拒绝 whitespace-only text。htmlcss 的 Unicode `TrimSpace` 又比规范更宽。不能把“与 Blink 不同”直接等同为“不符合当前 S4”。

## 2.4 链接、交互及显示状态

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现及许可 | 影响 | 量 |
|---|---|---|---|---|---|
| `:any-link` | S4 §`#the-any-link-pseudo` | **部分**：仅 `a/area[href]`，缺其他宿主语言链接类型。`htmlcss/css.go:1946` | `core/css/selector_checker.cc:2553`（L） | 高 | M |
| `:link` | S4 §`#link`；HTML §“Pseudo-classes” | **部分**：与 any-link 共用，不区分访问状态。`htmlcss/css.go:1347` | `core/css/selector_checker.cc:2556`（L） | 中 | M |
| `:visited`及隐私限制 | S4 §`#link`、`#visited-privacy` | **缺失**：未知 pseudo，永不匹配。`htmlcss/css.go:1372` | 匹配上下文区分 visited；`:has()` 内强制禁用，`core/css/selector_checker.cc:2558`、`:2162`（L） | 中 | L |
| `:local-link` | S5 §`#local-pseudo` | **缺失**。`htmlcss/css.go:1372` | 本版本 pseudo 名映射无该项，`core/css/css_selector.cc:753`；未知项拒绝，`core/css/parser/css_selector_parser.cc:1627`（L/B） | 低 | M |
| `:target` | S4 §`#the-target-pseudo`；HTML §“Pseudo-classes” | **缺失**。`htmlcss/css.go:1373` | `core/css/selector_checker.cc:2511`（L） | 高 | M |
| `:hover`及祖先传播 | S4 §`#the-hover-pseudo`；HTML §“Pseudo-classes” | **部分**：有 variants、DOM hover path 和触发器；未建立完整 flat-tree、label-control、`:has()` descendant-state 模型。`htmlcss/css.go:1656`；`htmlcss/scripting.go:70`；`htmlcss/el.go:5714` | `core/css/selector_checker.cc:2648`；`core/dom/element.cc:7285`（L） | 高 | L |
| `:active`及祖先传播 | S4 §`#the-active-pseudo`；HTML §“Pseudo-classes” | **部分**：pressed variants 与 hover 组合；完整 activation、flat-tree、label-control 语义未核实。`htmlcss/compute.go:480`；`htmlcss/scripting.go:70` | `core/css/selector_checker.cc:2687`；`core/dom/element.cc:7290`（L） | 高 | L |
| `:focus` | S4 §`#the-focus-pseudo` | **有偏差**：非 subject compound 接收祖先 focus 传播，混入 focus-within 语义。`htmlcss/css.go:1280`、`:1659` | `core/css/selector_checker.cc:2570`（L） | 高 | M |
| `:focus-within` | S4 §`#the-focus-within-pseudo` | **有偏差**：与 focus 同 kind；查询与 computed-style 路径提供的 focus node 集也不一致。`htmlcss/css.go:1873`；`htmlcss/scripting.go:74`；`htmlcss/extend.go:240` | `core/css/selector_checker.cc:2593`（L） | 高 | M |
| `:focus-visible` | S4 §`#the-focus-visible-pseudo` | **部分**：自状态有独立 variant；祖先处被降为 focus。`htmlcss/css.go:1660`；`htmlcss/compute.go:476` | 还考虑文本输入、无障碍偏好、FocusOptions 等，`core/css/selector_checker.cc:3862`（L） | 高 | M |
| `:popover-open` | S4 §`#popover-open-state`；HTML §“Pseudo-classes” | **缺失**。`htmlcss/css.go:1373` | `core/css/selector_checker.cc:3014`（L） | 高 | M |
| `:modal` | S4 §`#modal-state`；HTML §“Pseudo-classes” | **缺失**。`htmlcss/css.go:1373` | modal dialog及 fullscreen，`core/css/selector_checker.cc:3225`（L） | 高 | M |
| `:open` | S4 §`#open-state` | **缺失**：`open` 属性可触发 dirty，但 selector 不匹配。`htmlcss/engine_live.go:503`；`htmlcss/css.go:1372` | dialog/details/select/input picker 等，`core/css/selector_checker.cc:3024`（L） | 高 | M |
| `:fullscreen` | S4 §`#fullscreen-state` | **缺失**。`htmlcss/css.go:1373` | `core/css/selector_checker.cc:3050`（L） | 中 | M |
| `:picture-in-picture` | S4 §`#pip-state` | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:3066`（L） | 中 | M |
| `:state()` | S5 §`#custom-state`；HTML §“Custom state pseudo-class” | **缺失**：没有对应 kind/匹配分支。`htmlcss/css.go:51`、`:1372` | ElementInternals states，`core/css/selector_checker.cc:3210`（L） | 中 | M |
| `:playing` | S4 §`#video-state` | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:3068`（L，受 feature gate 控制） | 中 | M |
| `:paused` | S4 §`#video-state` | **缺失**。同上 | `core/css/selector_checker.cc:3073`（L，受 feature gate 控制） | 中 | M |
| `:seeking` | S4 §`#video-state` | **缺失**。同上 | `core/css/selector_checker.cc:3078`（L，受 feature gate 控制） | 低 | M |
| `:buffering` | S4 §`#media-loading-state` | **缺失**。同上 | `core/css/selector_checker.cc:3083`（L，受 feature gate 控制） | 中 | M |
| `:stalled` | S4 §`#media-loading-state` | **缺失**。同上 | `core/css/selector_checker.cc:3093`（L，受 feature gate 控制） | 低 | M |
| `:muted` | S4 §`#sound-state` | **缺失**。同上 | `core/css/selector_checker.cc:3103`（L，受 feature gate 控制） | 中 | M |
| `:volume-locked` | S4 §`#sound-state` | **缺失**。同上 | 本版本识别但永不匹配，`core/css/selector_checker.cc:3108`（L） | 低 | S |

## 2.5 输入与表单状态

以下 HTML 适用元素和状态定义均来自 HTML §“Pseudo-classes”，不能用同名属性统一替代。

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现及许可 | 影响 | 量 |
|---|---|---|---|---|---|
| `:checked` | S4 §`#checked`；HTML | **有偏差**：任何带 checked 属性的元素都匹配；option selectedness 不匹配。`htmlcss/css.go:1891` | input checked/indeterminate及 option selectedness，`core/css/selector_checker.cc:2848`（L） | 高 | M |
| `:unchecked` | S4 §`#checked` | **缺失**。`htmlcss/css.go:1372` | 固定版本映射也无该项，`core/css/css_selector.cc:795`；未知 pseudo 拒绝，`core/css/parser/css_selector_parser.cc:1627`（L/B） | 低 | M |
| `:indeterminate` | S4 §`#checked`；HTML | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:2940`（L） | 高 | M |
| `:default` | S4 §`#the-default-pseudo`；HTML | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:2722`（L） | 中 | M |
| `:placeholder-shown` | S4 §`#placeholder` | **有偏差**：只检查 placeholder 属性与 `value==""`，不查询实际显示状态及适用 input type。`htmlcss/css.go:1960` | TextControl 实际 placeholder visibility，`core/css/selector_checker.cc:2435`（L） | 高 | M |
| `:valid` | S4 §`#validity-pseudos`；HTML | **有偏差**：恒真，包括非验证元素。`htmlcss/css.go:1365` | `core/css/selector_checker.cc:2822`（L） | 高 | M |
| `:invalid` | S4 §`#validity-pseudos`；HTML | **缺失**。`htmlcss/css.go:1373` | `core/css/selector_checker.cc:2834`（L） | 高 | M |
| `:user-valid` | S4 §`#user-pseudos`；HTML | **有偏差**：恒真。`htmlcss/css.go:1365` | 用户交互后的 validity 状态，`core/css/selector_checker.cc:2805`（L） | 高 | M |
| `:user-invalid` | S4 §`#user-pseudos`；HTML | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:2788`（L） | 高 | M |
| `:in-range` | S4 §`#range-pseudos`；HTML | **有偏差**：恒真。`htmlcss/css.go:1365` | `core/css/selector_checker.cc:3128`（L） | 高 | M |
| `:out-of-range` | S4 §`#range-pseudos`；HTML | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:3141`（L） | 高 | M |
| `:required` | S4 §`#opt-pseudos`；HTML | **有偏差**：把 button/fieldset/option 等也纳入统一 form-control 集。`htmlcss/css.go:1903`；`htmlcss/dom.go:255` | `core/css/selector_checker.cc:2775`（L） | 高 | M |
| `:optional` | S4 §`#opt-pseudos`；HTML | **有偏差**：同一适用元素集合问题。`htmlcss/css.go:1909` | `core/css/selector_checker.cc:2762`（L） | 高 | M |
| `:read-only` | S4 §`#rw-pseudos`；HTML | **部分**：采用 read-write 的补集；底层 editable 判断未覆盖完整 disabled/编辑宿主规则。`htmlcss/css.go:1915`；`htmlcss/dom.go:272` | `core/css/selector_checker.cc:2736`（L） | 高 | M |
| `:read-write` | S4 §`#rw-pseudos`；HTML | **部分**：支持 inherited contenteditable/designMode 和文本 input types；仅看自身 disabled，且任意非 false contenteditable 值都当真。`htmlcss/dom.go:279`、`:295`、`:307` | `core/css/selector_checker.cc:2749`（L） | 高 | M |
| `:autofill` | S4 §`#autofill`；HTML | **缺失**。`htmlcss/css.go:1372` | `core/css/selector_checker.cc:2532`（L） | 中 | M |
| `:enabled` | S4 §`#enableddisabled`；HTML | **部分**：限制为部分 form tags，但仅检查自身 disabled 属性。`htmlcss/css.go:1897` | 实际 enabled 状态，`core/css/selector_checker.cc:2707`（L） | 高 | M |
| `:disabled` | S4 §`#enableddisabled`；HTML | **有偏差**：任意元素只要有 disabled 属性即匹配；没有在 matcher 中计算 fieldset/optgroup 等实际 disabled 状态。`htmlcss/css.go:1894` | `core/css/selector_checker.cc:2724`（L） | 高 | M |

## 2.6 Pseudo-elements、Shadow DOM、Nesting 与 specificity

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现及许可 | 影响 | 量 |
|---|---|---|---|---|---|
| `::before` | P §`#generated-content` | **部分**：有 inline及 pseudo box 路径；尚非统一 pseudo-element 树。`htmlcss/el.go:3353`、`:3634`、`:3707` | `core/dom/element.cc:11367`（L） | 高 | L |
| `::after` | P §`#generated-content` | **部分**：同上。`htmlcss/el.go:3694`、`:3707` | `core/dom/element.cc:11367`（L） | 高 | L |
| `::marker` | P §`#marker-pseudo` | **部分**：颜色、字体、content 路径已有；仍由 marker widget 专门生成。完整允许属性/子 pseudo 行为未核实。`htmlcss/el.go:3475`、`:4912` | `core/css/selector_checker.cc:3540`；`core/dom/element.cc:11377`（L） | 高 | M |
| `::placeholder` | P §`#placeholder-pseudo` | **部分**：只应用 color/opacity，且仅静止及 focus 两组。`htmlcss/el.go:7527`、`:7546` | `core/css/selector_checker.cc:3393`（L） | 高 | M |
| `::selection` | P §`#highlight-selectors`、`#highlight-cascade` | **缺失**：识别名称，但未找到消费该 pseudo style 的路径。`htmlcss/css.go:1114`；现有 pseudo 消费见 `htmlcss/el.go:4912`、`:7527` | 独立 highlight inheritance，`core/dom/element.cc:7611`（L） | 高 | L |
| `::first-line` | P §`#first-line-pseudo`、`#first-line-inheritance` | **缺失**：名称可解析，未找到布局后首行样式应用。`htmlcss/css.go:1114`；`htmlcss/el.go:3634` | `core/dom/element.cc:11821`（L） | 中 | L |
| `::first-letter` | P §`#first-letter-pseudo`、`#first-letter-application` | **部分**：某些文本 leaf 按 rune/标点切前缀；没有完整布局子树和浮动 first-letter 模型。`htmlcss/el.go:3684`、`:7476` | `core/dom/element.cc:11169`、`:11183`（L；其注释也承认部分规范限制） | 中 | L |
| `::backdrop` | POS4 §`#backdrop` | **缺失**：仅名称解析，未找到 top-layer backdrop 生成路径。`htmlcss/css.go:1114` | `core/dom/element.cc:11120`（L） | 高 | L |
| `::file-selector-button` | P §`#file-selector-button-pseudo` | **缺失**：不在已知 pseudo-element 集中，落为 unsupported pseudo-class。`htmlcss/css.go:1112`、`:1372` | `core/css/selector_checker.cc:3379`（L） | 中 | M |
| `::part()` | SH §`#part` | **部分**：仅一个字符串名字、直接一层 shadow；不支持多个 ident 的交集。后置 pseudo 状态还会在 host 上求值。`htmlcss/css.go:1091`、`:1615`、`:1666` | `core/css/selector_checker.cc:3369`；`core/css/element_rule_collector.cc:1170`（L） | 高 | L |
| `exportparts` | SH §`#exportparts-attr` | **缺失**：当前 part matcher 只看直接内部元素 `part`，没有转发映射。`htmlcss/css.go:1615` | `core/css/part_names.cc:26`、`:30`（B）；变更失效 `core/css/style_engine.cc:2152`（L） | 高 | M |
| `::slotted()` | SH §`#slotted-pseudo` | **部分**：有 assignedSlot 匹配；参数误用完整 selector list，未限定一个 compound；只检查一个 assigned slot。`htmlcss/css.go:1089`、`:1600` | `core/css/parser/css_selector_parser.cc:1878`（B）；slot 链查找 `core/css/selector_checker.cc:419`（L） | 高 | L |
| `:host` | SH §`#host-selector`、`#host-element-in-tree` | **部分**：有 host 身份限制；未完整实施 featureless compound 语义，直接 `.foo:host` 仍可能匹配 host class。`htmlcss/css.go:1629`、`:1795`、`:1853` | `core/css/selector_checker.cc:3612`、`:644`（L） | 高 | M |
| `:host()` | SH §`#host-selector` | **有偏差**：接受 complex selector list，规范只允许一个 compound。`htmlcss/css.go:1272` | `core/css/parser/css_selector_parser.cc:1677`（B） | 高 | M |
| `:host-context()` | SH §`#host-selector` | **部分**：只沿普通 Parent 上行，嵌套 shadow 边界传播不完整；参数同样过宽。`htmlcss/css.go:1860` | 使用 composed/flat ancestor traversal，`core/css/selector_checker.cc:3657`（L） | 中 | M |
| shadow tree 选择器隔离 | SH §`#selectors-data-model` | **部分**：有 treeScoped 和 shadow 边界；所有 shadow CSS 合并至一张 sheet，依赖标记共享。`htmlcss/shadow.go:179`、`:199`；`htmlcss/css.go:1597` | 匹配上下文带 tree scope，`core/css/selector_checker.cc:369`、`:398`（L） | 高 | L |
| flat tree 与继承 | SH §`#flattening`、`#slots-in-shadow-tree` | **部分**：`renderKids`、slot 分配已有；分配变化触发完整 Restyle。`htmlcss/shadow.go:68`、`:144`、`:179`；`htmlcss/engine_live.go:749` | 有边界感知 invalidator，`core/css/invalidation/style_invalidator.cc:276`（B） | 高 | L |
| nesting `&`、隐式 nesting | N §`#nest-selector` | **有偏差**：逐 parent 字符串替换，没有 `:is(parent-list)` 语义；多 `&` 组合、字符串中的 `&`、顶层 `&` 均不能正确建模。`htmlcss/css.go:520` | parent-rule AST 引用，`core/css/parser/css_selector_parser.cc:2056`（B）；匹配 `core/css/selector_checker.cc:2523`（L） | 高 | L |
| nested declarations 的顺序 | N §`#nested-declarations` | **有偏差**：声明与 nested rules 分流，声明集中在父 rule，丢失交错顺序。`htmlcss/css.go:496`、`:542` | nesting 使用结构化 selector/parser；本次未追到 Blink nested-declaration rule 的具体构建实现，**未核实** | 高 | M |
| 普通 specificity、重复 simple selector | S4 §`#specificity-rules` | **有偏差**：单 id 数据模型丢计数；pseudoElem 不加 C。`htmlcss/css.go:1515` | `core/css/css_selector.cc:214`、`:249`（L） | 高 | M |
| `:is/:not/:has` max、`:where` 零 specificity | S4 §`#specificity-rules` | **部分**：合法参数的核心公式正确；无效参数留存可能污染 max。`htmlcss/css.go:1535` | `core/css/css_selector.cc:258`、`:268`（L） | 高 | S |
| nth `of S` specificity | S4 §`#specificity-rules` | **缺失**：没有 `B + max(S)`。`htmlcss/css.go:1294`、`:1556` | `core/css/css_selector.cc:285`（L） | 高 | M |
| host/slotted/part specificity | SH §`#host-selector`、`#slotted-pseudo`、`#part` | **部分**：host 加 B、part 加 C 已有；slotted 对多个非法参数求和，合法语法边界缺失。`htmlcss/css.go:1516`、`:1539` | `core/css/css_selector.cc:260`、`:313`（L） | 中 | S |
| nesting specificity | N §`#nest-selector` | **有偏差**：按展开分支计算，没有 parent-list 的最大 specificity。`htmlcss/css.go:527`、`:1504` | `core/css/css_selector.cc:275`（L） | 高 | M |
| pseudo-element 链、legacy 单冒号限制 | S4 §`#pseudo-element-syntax`、`#sub-pseudo-elements` | **有偏差**：只保存一个 pseudoElem，后一个覆盖；单/双冒号未保存区别。`htmlcss/css.go:1082`、`:1094` | 保留 pseudo ancestor chain，`core/css/selector_checker.cc:3333`、`:3559`（L） | 中 | L |
| `@scope`及 scope root/proximity | C6 §`#scoped-styles`、`#scope-effects` | **缺失**：直接忽略整个规则。`htmlcss/css.go:440` | `core/css/element_rule_collector.cc:635`；scope activations `core/css/selector_checker.cc:3905`（L） | 中 | L |

# 3. 结构性问题

## 3.1 Parser 没有“有效性”作为第一类结果

`parseSimple` 始终返回 compound；未知 pseudo 也被保留为一种运行时 false。这使以下三种情况无法正确区分：

- 普通 selector list：任一分支非法，整个列表非法。
- `:is()`、`:where()`：丢弃非法分支。
- `:not()`、`:has()`：参数列表严格校验。

源码证据为 `htmlcss/css.go:914`、`:1048`、`:1333`。例如，`div[]` 的空 attribute 被忽略，可能变成 `div`；`:not(:unknown)` 会把 unsupported 的 false 反转成 true。

Blink 使用 token parser、失败状态和不同列表入口，见 `core/css/parser/css_selector_parser.cc:265`、`:388`、`:1613`、`:1732`（B）。规范依据为 S4 §`#invalid`、`#forgiving-selector`、`#negation`、`#relational`。

**重做要求：** AST 构建必须携带语法失败、上下文限制和列表恢复策略；unsupported 不应在所有上下文中统一表示“合法但永不匹配”。

## 3.2 依赖提取没有覆盖完整 AST

当前至少有两个可直接定位的缺口：

1. `hasStructuralPseudo` 漏掉 `first-of-type`、`last-of-type`、`only-of-type`、`nth-last-of-type`，见 `htmlcss/css.go:823`，而 matcher 已支持它们，见 `:1952`。
2. `hasSiblingCombinator` 只遍历最外层 parts，见 `htmlcss/css.go:812`。`:is(.a ~ .b)` 里的 sibling 关系不会使 stylesheet 的 sibling 标记置位。

因此，在仅存在上述规则时，插入同类型节点或切换 `.a` class，可能只重新计算新节点或变更节点，而旧 `.b`、旧 first-of-type 保留过期样式。推导路径是 `htmlcss/engine_live.go:457`、`:618`、`:655`。

Blink 在匹配结构 pseudo 时设置前向/后向 positional flags，在失效特征访问器中递归分析逻辑参数；见 `core/css/selector_checker.cc:2352`、`:2373`、`:2489`（L），`core/css/invalidation/rule_invalidation_data_visitor.cc:1140`（B）。规范依据为 S4 §`#logical-combination`、`#typed-child-index`。

**重做要求：** 由同一个 AST visitor 生成匹配元数据和失效元数据，禁止分别维护容易遗漏的 pseudo 枚举表。

## 3.3 状态 variants 不能替代真实 DOM 状态

当前存在三个不同的状态解释路径：

- stylesheet variants：`htmlcss/compute.go:417`；
- 查询：`htmlcss/scripting.go:66`；
- 当前 computed style：`htmlcss/extend.go:223`。

查询只把 focus target 放入 `focusNodes`，但 computed-style 路径把其祖先全部加入；同时 `:focus` 与 `:focus-within` 共用一个 kind。见 `htmlcss/scripting.go:74`、`htmlcss/extend.go:240`、`htmlcss/css.go:1280`。这足以造成 `matches()`、`querySelectorAll()`、`getComputedStyle()` 之间不一致。q-browser 确实分别调用这些入口，见 `q-browser/internal/js/bind_element.go:267`、`:671`，`q-browser/internal/js/window.go:454`。

触发器发现又是“每次只激活一个候选节点”，见 `htmlcss/css.go:279`；需要两个 non-subject 状态同时成立的规则不能据此完整发现。十个触发器上限见 `htmlcss/el.go:435`、`:5701`。`:has()` 的状态依赖需要向 descendant 或后续 sibling 方向发现，而当前候选仅枚举祖先及前置 siblings，见 `htmlcss/el.go:5714`。

Blink 直接检查 `IsHovered`、`IsActive`、`HasFocusWithin` 等真实状态，并在匹配时设置对应依赖标记，见 `core/css/selector_checker.cc:2570`、`:2593`、`:2648`（L）；状态变更按标记失效，见 `core/dom/element.cc:7261`（L）。规范依据为 S4 §`#useraction-pseudos`，HTML §“Pseudo-classes”。

**重做要求：** 一个匹配上下文统一服务 cascade、DOM 查询和 CSSOM。paint-only variant 可作为后续优化，但必须由同一状态语义生成。

## 3.4 “重算子树”与“传播失效”混为一体

当前 `dirtyKind` 记录 reach，`hasScope` 选择一个最大 scope，随后 `restyleWalk` 重新匹配整棵 scope；样式相等主要减少 widget 重建，不能消除 selector/cascade 成本。见 `htmlcss/engine_live.go:393`、`:788`、`:989`、`:1013`，`htmlcss/selector_invalidation.go:118`。

Blink 的三个阶段有明确区别：

1. **提取规则依赖**：class/id/attribute/pseudo → descendant/sibling sets，见 `core/css/invalidation/rule_invalidation_data.cc:90`、`:205`（B）。
2. **积累变更**：self、whole subtree、descendant、sibling 分开调度并去重，见 `core/css/invalidation/pending_invalidations.cc:35`、`:90`、`:118`（B）。
3. **传播与筛选**：只对命中 invalidation set 的元素标记样式重算，sibling set 可带距离上限，见 `core/css/invalidation/style_invalidator.cc:108`、`:155`、`:257`（B）。

规范要求更新后的匹配结果正确，不规定必须采用 Blink 架构；相关语义见 S4 §`#match-against-element`、`#match-against-tree`。此处是为避免系统性过度重算而提出的架构建议。

## 3.5 `:has()` 失效缺少方向和已观察依赖

htmlcss 的 `hasScope` 沿全部祖先检查 subject keys，并检查每层 siblings，最后选择一棵包含它们的子树，见 `htmlcss/selector_invalidation.go:118`。它没有区分：

- `:has()` 在规则 subject 上，还是在祖先 compound 上；
- 参数只涉及 child、固定距离 sibling，还是任意 descendant；
- 某元素是否曾参与相关 `:has()` 检查；
- 参数中的 pseudo、位置关系和逻辑否定。

Blink 区分 `AffectedBySubjectHas`、`AffectedByNonSubjectHas`、ancestor/sibling flags 和 pseudo-in-has flags；见 `core/css/selector_checker.cc:2120`（L），`core/dom/node_rare_data.h:449`（B）。前者只安排 local recalc，后者再通过 `:has` 对应 invalidation sets 传播，见 `core/css/style_engine.cc:1616`（L）。

**也不能把 Blink 描述成完全精确的逐规则依赖系统。** `core/css/style_engine.cc:1625`（L）明确承认不同 `:has()` 规则之间仍可能保守地多失效。它的优势是受控的保守性和依赖方向，而不是零误报。规范依据为 S4 §`#relational`。

## 3.6 未提交实验评估

实验入口为：

- 每个 compound 的 `hasRule{subject,ctx,arg}`：`htmlcss/css.go:642`。
- 参数 keys 收集：`htmlcss/css.go:652`。
- 变更子树对称差：`htmlcss/el.go:547`。
- 最多收集 4,096 个 element nodes：`htmlcss/selector_invalidation.go:149`、`:168`。
- 缩小 scope 的 `hasNarrow`：`htmlcss/engine_live.go:631`。
- 唯一新增测试主要覆盖 `.overlay` 插入、移除：`htmlcss/has_restyle_test.go:61`。

### 可以保留的设计

对明确依赖 `.overlay` 存在性的规则，新增子树不含该 class，确实可以减少无关检查。Blink 也有 class/id/tag/attribute/pseudo 的参数特征集合，见 `core/css/invalidation/rule_invalidation_data.cc:308`，`core/css/invalidation/rule_invalidation_data_builder.cc:47`（B）。

### 不能据此排除失效的情况

| 问题 | 源码推导 | Blink 防线 |
|---|---|---|
| **无关元素也会改变相邻关系** | `.panel:has(> .a + .b)` 中，在 `.a`、`.b` 之间插入无 class 的 `i`，参数 keys 不命中，但结果由真变假。`htmlcss/css.go:661`、`:717`；`htmlcss/selector_invalidation.go:189`；`htmlcss/engine_live.go:648` | 插删只要影响 direct-adjacent 关系就强制安排 has 失效，`core/css/style_engine.cc:2447`、`:2501`（L）。S4 §`#relational`、`#adjacent-sibling-combinators`。 |
| **位置 pseudo 依赖现有节点的索引** | `.panel:has(> .x:nth-child(2))` 中插入无关节点，会改变现有 `.x` 的位置；只扫描新旧子树 keys 不足。上述收集路径没有位置关系信息 | `core/css/check_pseudo_has_argument_context.cc:64`（B）专门提取 indexed pseudo 的 sibling 关系；`core/css/selector_checker.cc:2446`（L）。S4 §`#the-nth-child-pseudo`。 |
| **外层逻辑 pseudo 中的 has 被漏收集** | `simpleHasPseudo` 递归识别 `:is(.panel:has(.x))`，但 `addHasArgs` 只接受直接 `pseudoHas`，最终 arg keys 可能为空。`htmlcss/css.go:844`、`:652` | 递归访问逻辑参数，`core/css/invalidation/rule_invalidation_data_visitor.cc:1140`、`:1187`（B）。S4 §`#logical-combination`。 |
| **同一批次的 narrowed dependencies 被覆盖** | `hasNarrow[e] = narrow` 是赋值，没有 union；同一 parent 在 flush 前先插入相关节点、再插入无关节点，后一次可覆盖前一次依赖。dirtyKind 虽合并，scope 仍读取最终 narrow。`htmlcss/engine_live.go:641`、`:683`、`:788` | pending sets 逐项累积、去重，`core/css/invalidation/pending_invalidations.cc:90`、`:118`（B）。S4 §`#match-against-tree`。 |
| **纯重排仍退回宽 scope** | `changedKids` 使用集合对称差，纯 reorder 返回 nil；`changed != nil` 分支不进入。因此保守回退仍在，不能声称已解决重排性能。`htmlcss/el.go:557`；`htmlcss/engine_live.go:631` | 按 insertion/removal 的原 sibling 位置及依赖标记处理，`core/css/style_engine.cc:2375`（L）。S4 §`#combinators`。 |

以上是静态推导的反例，**运行复现未核实**。它们足以否定实验注释中的一般性前提：“不含参数键的新增/移除元素不能翻转规则”。

另外，4,096 限制统计的是 element 数，不是所有访问节点数；不能把它视为严格的遍历工作量上限，见 `htmlcss/selector_invalidation.go:169`、`:172`、`:175`。

**建议定位：** 作为有保守回退的 feature prefilter；先补齐 adjacency、positional、nested logical、pseudo-state、text/empty 和批次 union，再评估保留。不要把它升级为最终失效模型。

## 3.7 单元素匹配及整体成本估计

定义：

- `C`：某元素候选 rules 数。
- `A`：候选 rules 中实际需要尝试的 selectors 数。
- `H`：祖先深度。
- `S`：相关 sibling 数。
- `D`：参与 cascade 的声明数。
- `T`：一次 `:has()` 的搜索区域元素数。
- `V`：需要计算的状态 variants 数，当前最多七个。

| 场景 | htmlcss 成本估计及证据 | Blink 对照 |
|---|---|---|
| 候选桶缓存命中 | 仍需构造 tag/id/class/attribute signature，随后匹配；缓存只缓存候选编号。`htmlcss/css.go:2287` | `RuleData` 带已被 bucketing 覆盖的条件，可完全跳过简单 selector checker；`core/css/element_rule_collector.cc:642`（L）。 |
| 普通祖先规则 | 简单情况下约 `O(A·H + D log D)`；多个 descendant combinator 回溯可更差。`htmlcss/css.go:1675`；`htmlcss/compute.go:898` | ancestor filter 先做必要特征否定，再进入 checker；`core/css/selector_filter.h:165`，`core/css/element_rule_collector.cc:616`（L）。 |
| `~`、nth family | sibling/index helper 扫描 Children；对大量 siblings 分别求样式容易形成平方级工作。`htmlcss/dom.go:178`、`:192`、`:213` | sibling traversal 和 NthIndexCache；`core/css/selector_checker.cc:409`、`:2461`（L）。 |
| `:has(> .x)` / `:has(+ .x)` | 即使 relation 有界，候选扫描仍可遍历整棵 descendant 或所有后续 sibling 子树，再在匹配尾部检查 relation。`htmlcss/dom.go:334`、`:362` | 计算 traversal scope、宽度/深度上限，见 `core/css/selector_checker.cc:2030`（L）；`core/css/check_pseudo_has_argument_context.cc:43`（B）。 |
| 重复检查同一 ancestor 的 has | 没有共享 has 结果；`html:has(.x) .y` 可为每个 `.y` 再扫描一次 html 子树。`htmlcss/css.go:1707`、`:1925`；`htmlcss/dom.go:334` | recalc 内共享正/负结果及 fast-reject filter，`core/css/check_pseudo_has_cache_scope.cc:45`、`:216`，`core/css/check_pseudo_has_fast_reject_filter.cc:66`（B）。 |
| variants | 基础 cascade 加最多七组状态处理；已有非状态规则复用，但仍需状态差异检测、cascade/interpret。`htmlcss/compute.go:445`、`:453`、`:838` | 真实状态匹配及依赖失效；本版本也有受限 precomputed-hover 优化，不能概括为完全不预计算。`core/css/selector_checker.cc:2673`（L）。 |
| trigger discovery | 约“祖先及前置 sibling 候选数 × state selectors 数 × 匹配成本”。`htmlcss/el.go:5691`；`htmlcss/css.go:284` | 匹配时记录 dependency flags，状态变更读取 flags；`core/css/selector_checker.cc:2570`、`core/dom/element.cc:7261`（L）。 |
| computed style 查询 | 递归重新解释所有继承祖先，没有使用 `computeMemo`；一次深节点查询可重新计算 `H` 层。`htmlcss/extend.go:227`、`:264` | MPC 可共享匹配声明计算结果；`core/css/resolver/matched_properties_cache.cc:106`（L）。查询完整成本本次未测。 |
| has 实验预过滤 | 约 `O(M + R_has·M)`，`M` 是已收集元素数，最多约 4,096；还要扫描 keys。`htmlcss/selector_invalidation.go:154` | 已按变更特征索引，许多 class/attribute 变更直接查集合；`core/css/invalidation/rule_invalidation_data.cc:308`（B）。 |

例如，3,000 个元素、1,000 个 `.y`、缺失 `.x` 时，`html:has(.x) .y` 可能产生约 **300 万次子树候选检查/次全量 restyle**；这是上述循环的数量级估计，不是计时结果。

`has_restyle_test.go:58` 注释中的网站元素数、秒数及累计耗时没有本次采样证据，**未核实**。

## 3.8 变更类型 × 失效范围

以下为源码推导。`subtree(X)` 表示当前 scope 中实际被 restyle walk 访问的元素；Blink 的 invalidation 遍历数量与真正 style recalc 数量分开，不能混计。

| 变更 | htmlcss 当前 scope及重算元素 | Blink 机制及重算元素 | 规范 |
|---|---|---|---|
| leaf class toggle | 无 has 时通常只 leaf；若结构相关则 parent subtree。有 has 时，未提及该 class 可走 `dirtyLocalParent`，否则经 `hasScope` 扩大，最坏全树。`htmlcss/engine_live.go:492`、`:507`、`:457`；`htmlcss/selector_invalidation.go:7`、`:118` | 对新旧 class 差集收集 sets；has 先检查参数特征与依赖 flags。无相关规则可为 0 个，纯 leaf 自规则通常为 leaf，关系规则再传播。`core/css/style_engine.cc:1918`、`:1947`、`:1962`；`core/css/invalidation/rule_invalidation_data.cc:90`（L/B） | S4 §`#class-html`、`#relational` |
| attribute change | type/checked/disabled/value/open/dir/lang/href 等直接走通用 dirty；普通属性按是否被规则或 has 提及分流。可能 leaf、parent subtree 或最大 has scope。`htmlcss/engine_live.go:503`、`:521`、`:554` | attribute-indexed sets，加属性派生 pseudo/state；只重算被命中元素及必要继承后代。`core/css/style_engine.cc:2010`、`:2036`（L） | S4 §`#attribute-selectors`、`#input-pseudos`；HTML |
| text change | `SetTextContent` 通用 markDirty，另重建 inline owner；即使 text 不影响 has，也可能经 hasScope 扩大。`htmlcss/el.go:827`；`htmlcss/engine_live.go:453` | `StyleAffectedByEmpty` 等依赖驱动，只有空性/方向等相关语义变化才进一步失效。`core/dom/element.cc:8387`、`:8414`、`:8436`（L） | S4 §`#the-empty-pseudo`、`#the-dir-pseudo` |
| insert node | 无结构相关规则时只新子树，另 reflow parent；结构相关时 parent subtree；has 实验先扫新增/移除子树 keys，再决定扩大，存在上述漏失效。`htmlcss/engine_live.go:612`、`:655` | 新子树需要初次 style；另按 sibling、positional、empty、has flags 影响现有元素。`core/dom/element.cc:8417`；`core/css/style_engine.cc:2375`、`:2416`（L） | S4 §`#structural-pseudos`、`#relational` |
| remove node | 无相关规则时可能只 reflow；结构/has 时走上述 scope；实验检查移除子树 keys。`htmlcss/el.go:547`；`htmlcss/engine_live.go:655` | 检查旧 sibling 位置、adjacency、被移除子树特征；只标记受影响现有节点。`core/css/style_engine.cc:2488`（L） | 同上 |
| hover link | paint-only 可不 restyle，只换样式/重绘；layout 或继承相关依赖走 `dirtySelf`，又可能被 hasScope 放大。触发器漏发现时会少重算。`htmlcss/el.go:5664`、`:5743`；`htmlcss/engine_live.go:796` | hover flags决定 self/descendant/sibling/has 方向；实际重算为相关端点及必要后代。本版本另有受限 hover 预计算。`core/css/selector_checker.cc:2648`、`:2673`；`core/dom/element.cc:7285`（L） | S4 §`#the-hover-pseudo`；HTML |
| focus input | 每次 focus move 遍历全部 `focusDeps`；layout dependent 各自 markDirty，scope 合并。不是仅旧、新 focus 路径。`htmlcss/engine_live.go:301`、`:317` | focus/focus-visible/focus-within 各有依赖 flags，按状态变更传播。`core/dom/element.cc:7267`；`core/css/style_engine.cc:2093`（L） | S4 §`#the-focus-pseudo`、`#the-focus-visible-pseudo`、`#the-focus-within-pseudo` |

精确的“每次重算几个元素”取决于规则、树、继承属性和缓存。上表给出了可证实的范围，未伪造固定数字或 Blink 实测计数。

## 3.9 Shadow 需要独立的 tree context

当前把 document CSS 和所有 shadow CSS 拼接、重复解析，再按 rule 数量回填 scope；分配变化或 sheet 变化返回 `changed=true` 后完整 Restyle。见 `htmlcss/shadow.go:179`、`:199`、`:210`，`htmlcss/engine_live.go:749`。

这使每个 shadow 的规则索引、依赖标记和生命周期缺乏隔离。与此同时，ordinary DOM Parent、inheritParent、assignedSlot、renderKids 分散承担树语义，见 `htmlcss/shadow.go:68`、`:81`，`htmlcss/css.go:1600`。

Blink 的 selector context 明确带 tree scope；parent traversal 在 host 边界停止，slotted 查目标 scope 对应的 slot，part 使用独立名称映射。见 `core/css/selector_checker.cc:369`、`:398`、`:419`（L），`core/css/part_names.cc:26`（B）。规范依据为 SH §`#selectors-data-model`、`#flattening`、`#slotted-pseudo`、`#part`。

**重做要求：** DOM tree、flat tree、inheritance tree 和 pseudo-element tree 必须有明确、可测试的 traversal API；不能继续在 matcher 的局部分支中临时改写目标节点。

# 4. WPT

## 4.1 实数统计

计数方式：递归枚举实际文件；markup 扩展名为 `.html/.htm/.xhtml/.xml/.svg`；源码包含 `testharness.js` 计为 harness，包含 `<link rel=match/mismatch>` 计为 reftest。其余包括 reference、support、manual、crash 等。

**这不是 WPT manifest 的 runnable/subtest 数，也不是通过数。** 四个主目录之间不重叠；缩进子目录已包含在父目录总数中。

| 目录 | 全部文件 | markup 文件 | harness 入口 | reftest 入口 | 其他 markup |
|---|---:|---:|---:|---:|---:|
| `selectors/` | 1,043 | 986 | 476 | 341 | 169 |
| ↳ `selectors/parsing/` | 32 | 24 | 24 | 0 | 0 |
| ↳ `selectors/query/` | 3 | 2 | 2 | 0 | 0 |
| ↳ `selectors/invalidation/` | 190 | 186 | 81 | 61 | 44 |
| ↳ `selectors/attribute-selectors/` | 11 | 10 | 6 | 0 | 4 |
| ↳ `selectors/i18n/` | 49 | 46 | 44 | 1 | 1 |
| ↳ `selectors/selectors-4/` | 35 | 34 | 1 | 29 | 4 |
| ↳ `selectors/media/` | 8 | 6 | 6 | 0 | 0 |
| `css-nesting/` | 59 | 55 | 24 | 17 | 14 |
| `css-shadow/` | 242 | 225 | 91 | 114 | 20 |
| ↳ `css-shadow/part/` | 58 | 55 | 41 | 7 | 7 |
| `css-pseudo/` | 632 | 609 | 65 | 279 | 265 |
| ↳ `css-pseudo/parsing/` | 8 | 5 | 5 | 0 | 0 |
| ↳ `css-pseudo/highlight-cascade/` | 66 | 64 | 14 | 26 | 24 |
| **四个主目录合计** | **1,976** | **1,875** | **656** | **751** | **468** |

固定版本目录已使用 `css-shadow/` 及 `css-shadow/part/`；规范正文中的部分 WPT 路径仍使用历史名称，不应据历史名称误判测试不存在。

## 4.2 已打开的代表测试

| 测试 | 可直接借鉴的断言 |
|---|---|
| `selectors/parsing/parse-has.html:10` | 四种 relative combinator、复杂逻辑参数及严格非法参数；`:33` 开始测试非法语法。 |
| `selectors/invalidation/has-in-adjacent-position.html:9` | has subject 位于相邻位置，组合 class、attribute、child、sibling、sibling-descendant。 |
| `selectors/invalidation/has-complexity.html:9` | 多种 has 形状；`:37` 使用 25,000 节点，检查批量插删不会超时，不能只检查最终颜色。 |
| `css-nesting/nesting-basic.html:5` | 静态 reftest，包含反向 ancestor nesting；`:32` 的复杂 parent 不能简单做裸字符串拼接。 |
| `css-shadow/part/simple-forward.html:13` | 跨两层 host 的 `exportparts` 转发，`:27` 验证最终颜色。 |

这些 WPT 文件的单独许可声明本次未核实；上述 LGPL/BSD 标记针对 Blink 产品实现源码，不据测试路径推定许可。

## 4.3 低成本接入顺序

**最低成本：解析和纯匹配断言。** 可从 WPT 提取 selector、DOM、期望匹配集合，直接调用 `CompileSelectors`、`Matches`、`QueryAll`；现有入口见 `htmlcss/scripting.go:47`、`:66`、`:94`。但这只算“WPT 派生 Go 测试”，不能冒充原始 WPT 已通过。涉及 CSSOM serialization、`CSS.supports`、异常对象的原测试，需要 q-browser 的 JS/CSSOM 适配；其 selector 编译桥接见 `q-browser/internal/js/dom.go:374`。

**次低成本：mutation + computed-style harness。** class/attribute/insert/remove/focus 的测试可以经 q-browser 执行，并在同步读取样式前 flush。它比截图更适合发现漏失效。相关桥接已存在于 `q-browser/internal/js/bind_element.go:252`、`:267` 和 `q-browser/internal/js/window.go:454`。完整 WPT runner、资源服务器和报告适配是否已有，未核实。

**现有 Chrome layout golden 可用于 selector 驱动几何结果。** 当前 `htmlcss/testdata/layout` 实数为 **131 个 HTML、131 个 golden JSON**。harness 比较带 id 元素的 `[x,y,w,h]`，viewport 为 640×480、默认容差 1px，见 `htmlcss/dom_layout_test.go:20`、`:44`、`:48`、`:133`、`:208`。

因此：

- 能廉价覆盖 `display`、尺寸、位置、nesting、部分 before/after 造成的几何差异。
- **不能发现颜色、specificity 只改变颜色、selection 绘制或无几何变化的漏失效。**
- 当前只读取最终布局，不记录动态 mutation 的中间状态；需要增加步骤化快照才能检验失效。
- 不应为新差异直接扩大 allowlist；现有 harness 已要求失效的 allowlist 条目报错，见 `htmlcss/dom_layout_test.go:125`。

本次所有 WPT 和 131 个 golden 的实际通过数：**未核实**。

# 5. 建议的重做顺序

所有步骤应独立提交，先保证正确性，再缩小失效范围。以下数字是**建议验收目标**，不是本次已取得的结果。

| 顺序 | 工作 | 验收标准 |
|---|---|---|
| 1 | 建立可读的测试基线和计数口径 | 为上述 656 harness、751 reftest 入口生成范围清单；分别记录原始 WPT、派生测试、排除项和超时。131 个 golden 全量运行，新增差异为 0；本次基线通过数待测。 |
| 2 | 修复 parser 的有效性与列表策略，不先更换 matcher | 覆盖 S4 `#invalid`、`#grammar`、`#forgiving-selector`、`#relational`。`selectors/parsing` 的 24 个入口和 `selectors/query` 的 2 个入口作为首批 **26/26** 目标；CSSOM 能力不足造成的阻塞单列，不计为通过。补齐 `div[]`、`:not(:unknown)`、非法 has 嵌套等反例。 |
| 3 | 修复依赖提取完整性，并让实验保守退回 | 用统一 AST visitor 覆盖 S4 `#logical-combination`、`#structural-pseudos`。首先要求已打开的 `has-in-adjacent-position.html`、`has-complexity.html` 两个入口 **2/2**；新增 adjacency、nth、嵌套 has、批次覆盖、纯重排用例全部通过。对相同 mutation 同时比较增量结果与强制全量 restyle，差异为 0。 |
| 4 | 统一真实状态与匹配上下文 | 分开 focus/focus-within/focus-visible；统一 cascade、Matches、QueryAll、ComputedStyleForState。覆盖 S4 `#useraction-pseudos`、`#the-scope-pseudo` 和 HTML pseudo 定义。删除十触发器截断作为正确性边界；对多状态 conjunction、has descendant-state、slot 状态传播逐项验收。`selectors` 476 个 harness 入口逐项归属，范围内入口全通过并公布分母。 |
| 5 | 补齐基础 DOM 语义、nth-of、语言及表单状态 | 覆盖 S4 namespace、attribute-case、child-index、linguistic/input sections，S5 `#custom-state`、`#local-pseudo`。`selectors/attribute-selectors` 6 个 harness、`selectors/i18n` 44 个 harness分别以 **6/6、44/44** 为目标；对 Blink 尚未实现或 feature-gated 的规范项单独保留规范测试。 |
| 6 | 在保持全量对照的情况下引入 invalidation sets | 实现 feature→self/descendant/sibling sets、PendingInvalidations、方向/位置 flags、has subject/non-subject 标记。`selectors/invalidation` 以 **81 个 harness、61 个 reftest 全通过**为目标；范围外项必须实名排除。每项 mutation 的增量/全量样式及 pseudo 结果一致；不能以少重算掩盖错误。 |
| 7 | 加匹配性能优化 | 先 selector 级桶与 bucket coverage，再祖先过滤器、NthIndexCache、has traversal bounds及 recalc-local 正负缓存，最后 MPC 式跨元素计算共享。S4 `#match-against-element` 结果不变；`has-complexity.html` 原规模不超时；1k/2k/4k 节点规模记录匹配次数、has 访问量和 p50/p95，避免平方增长。131 个 golden 无新增差异。 |
| 8 | 重建 Shadow tree context 和 Nesting AST | 覆盖 SH `#selectors-data-model`、`#host-selector`、`#slotted-pseudo`、`#part`、`#exportparts-attr`，N `#nest-selector`、`#nested-declarations`。目标为 `css-shadow` **91 harness/114 reftest**、`css-nesting` **24 harness/17 reftest**；当前范围外的新规范能力单列。至少 `simple-forward.html` **1/1** 通过，shadow/slot mutation 不默认全树 restyle。 |
| 9 | 统一 pseudo-element 表示及布局/绘制接点 | 先 before/after/marker/placeholder/file-selector-button，再 first-letter/first-line/selection/backdrop。覆盖 P 与 POS4 对应章节；`css-pseudo` 的 **65 harness/279 reftest** 建立逐项结果，范围内全部通过。颜色及 highlight 使用像素或 computed-style 断言，不能仅靠几何 golden。 |

建议长期固定三类计数，避免再次混淆“少做了什么”：

1. **失效遍历元素数**；
2. **selector/cascade 实际重算元素数及匹配次数**；
3. **widget 重新应用、布局和绘制数**。

当前 `styled`、`applied` 已提供部分基础，见 `htmlcss/engine_live.go:881`、`:1002`、`:1033`；Blink 的 invalidation/recalc 分离设计见 `core/css/invalidation/pending_invalidations.cc:55`、`core/css/invalidation/style_invalidator.cc:108`（B）。

许可证边界：上述建议只采用规范、数据结构职责及算法设计。`selector_checker`、`rule_set`、`selector_filter`、`element_rule_collector`、`style_engine`、`matched_properties_cache`、`css_selector`、`element` 的已引用实现为 LGPL；**不得逐行翻译至 MIT 的 qui**。较新的 invalidation、has 辅助类、selector parser、NodeRareData、PartNames 文件为 BSD，也应保留适用许可要求。

# 6. 未核实清单

- **执行结果：** 未运行任何 Go 测试、WPT、golden、Chromium 或网站复现；所有实际通过数、耗时和内存数均未核实。
- **实验反例：** adjacency、nth 索引、外层逻辑 pseudo、批次 `hasNarrow` 覆盖均为源码推导，运行复现未核实。
- **网站数据：** 仓库注释中的 Stripe/GitHub 元素数与耗时，没有独立采样核验。
- **Blink 开关：** `CSSCaseSensitiveSelectorEnabled`、extended `:lang()`、media pseudos、logical pseudo-element combinations、composite hover 等默认启用状态及平台差异未核实。
- **样式共享：** MPC 的跨元素共享条件已核实；是否还存在本版本独立的旧式 style-sharing 搜索机制、其完整调用链未核实。
- **表单完整链路：** matcher 的简化已证实；q-browser 对 checkedness、selectedness、dirty value、validation、autofill、custom states 的所有写入和通知路径未逐一审完。
- **Shadow：** 当前基本隔离和 slot 路径已读；delegatesFocus、跨 shadow 的语言/方向传播、所有 adopted stylesheet/CSSOM 变更路径未完整核实。
- **Nesting：** htmlcss 交错声明丢序已定位；Blink nested-declaration rule 的具体创建实现未核实。
- **Pseudo 绘制：** before/after、marker、placeholder、部分 first-letter 的消费路径已核实；全部允许属性、命中测试、选择、动画及 accessibility 行为未完整核实。
- **WPT 计数边界：** 已统计文件及源码标记入口；manifest 展开的 `.sub`、variant、manual、每文件 subtest 数与完整 runner 兼容性未核实。
- **WPT 许可：** 单个测试文件及资源的许可归属未逐一核实。
- **Selectors 5 范围：** 本报告核验了用户明确要求的 `:local-link`、`:state()`；S5 其余新增提案，如 class-prefix、interest、blank、heading、column/idref 等，不属于本次“Selectors 4 全部特性”的补充实现承诺，未逐项审计。