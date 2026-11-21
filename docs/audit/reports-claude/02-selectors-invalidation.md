# 模块 2 审计：选择器、匹配性能与样式失效（selectors / matching / invalidation）

审计对象：qui 工作树（含未提交实验，`git diff -- htmlcss`），q-browser `internal/js`；规范 csswg-drafts@804b7b0、whatwg-html@0e292f4；参考实现 Chromium@24c111ff。
所有 `path:line` 均为本次实际打开的文件。htmlcss 路径相对 `/opt/go_work/src/github.com/qizhanchan/qui/htmlcss/`，Blink 路径相对 `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/`。

许可证标注：`selector_checker.cc`、`selector_filter.cc/.h`、`rule_set.cc`、`element_rule_collector.cc`、`style_engine.cc`、`resolver/matched_properties_cache.cc`、`css_selector.cc`、`dom/element.cc`、`dom/container_node.cc` = **LGPL**（文件头含 GNU Library GPL）；`parser/css_selector_parser.cc`、`check_pseudo_has_*.{h,cc}`、`invalidation/rule_invalidation_data.cc`、`invalidation/style_invalidator.cc`、`invalidation/pending_invalidations.cc`、`invalidation/invalidation_set.h`、`dom/nth_index_cache.h` = **BSD**。下文只借鉴设计，不建议逐行翻译 LGPL 代码。

---

## 1. 现状概述

### 1.1 解析
- 选择器是**基于字符串的手写切分**，不是 css-syntax token 流：`parseSelectorList` 按顶层逗号切（css.go:914），`parseComplexSelector` 用 `tokenizeSelector` 按空白与 `> + ~` 切出 compound（css.go:931, 974），`parseSimple` 逐字节读 tag/.class/#id/[attr]/:pseudo（css.go:1048）。
- 数据模型：`Selector{parts []compound}`，每个 compound 是 `simpleSelector{tag,id,classes,attrs,pseudos,slotArgs,partName,pseudoElem}`（css.go:104-129）。伪类枚举 `pseudoKind`（css.go:49-84），伪元素只是一个字符串字段。
- **错误处理是“每个选择器失败闭合”而不是“整条规则无效”**：解析失败的 complex selector 被单独丢弃（css.go:914-929），未知伪类变成 `pseudoUnsupported`（永不匹配，css.go:1372-1375），未知伪元素名被当成伪类 → 同样永不匹配（css.go:1112-1121, 1093-1096）。
- 伪类分类 `classifyPseudo`（css.go:1269-1377）：`:focus-within` 与 `:focus` 共用 `pseudoFocus`（css.go:1280）；`:defined :valid :in-range :user-valid :scope` 恒真（css.go:1365）；`:dir(ltr)` 恒真、`:dir(rtl)` 恒假（css.go:1367-1371）；`:nth-child(An+B of S)` 因 `parseAnB` 不识别 `of` 而变 unsupported（css.go:1294-1299, 1382）。
- CSS Nesting：`&` 做**文本替换**，无 `&` 的嵌套选择器拼成 `parent + " " + nested`（css.go:520-539）；嵌套体用 `splitNestedBody` 拆分（css.go:542）。`@scope` 整块丢弃（css.go:440）。

### 1.2 匹配
- 右到左、带回溯的递归 `matchLeft`（css.go:1676-1719）：后代与 `~` 组合子枚举**所有**候选（无 Blink 的 `kSelectorFailsCompletely / kSelectorFailsAllSiblings` 剪枝）。
- 兄弟/位置查询都是对 `Parent.Children` 的线性扫描：`prevElementSibling`（dom.go:168）、`elementIndex`（dom.go:192）等；无 NthIndexCache、无兄弟指针。
- `:has()`：`hasRelativeMatch` 对锚点的整棵子树（或所有后续兄弟及其子树）做递归遍历，每个候选再走 `matchesAnchored` + `relatedTo`（dom.go:334-385），无遍历范围推导、无缓存、无 bloom 快速拒绝。
- 规则索引：`ruleIndex` 按 subject compound 的首个 class → id → tag → 属性名 → `:root` → any 分桶（css.go:2117-2257），`candidateRules` 以 (tag,id,class 属性原文,属性名集合) 为签名做 memo（css.go:2287-2327）。**没有祖先 bloom filter（SelectorFilter）**，桶内每条规则做完整匹配。
- 级联：`mergedDeclsRest` 对每个候选规则的每个 selector 匹配取最大 specificity（compute.go:843-879）；`computeMemo` 仅在一次 pass 内以 (node,parentCS) 去重（engine_live.go:903-918）；无 MatchedPropertiesCache。
- 交互态采用**预计算变体**：`computeNode` 为每个元素最多再算 7 份变体（Hover/Focus/FocusVisible/Active/AncestorHover/AncestorFocus/AncestorActive），以 `stateMask` 和 `stateRulesDiffer` 跳过无关变体（compute.go:417-505）；绘制时按 widget 的 hover/focus/press 状态换用变体（apply.go:268-272），影响布局或 transition 的变体走 `layoutStateVariant` + 触发者依赖表（el.go:5644-5741, 5809-5850）。

### 1.3 失效
- 每次 DOM 变更记录 `dirty[e] = dirtyKind`（`dirtyStyleAttr < dirtyLocalParent < dirtySelf < dirtyParent`，engine_live.go:393-408），flush 时把每个脏元素映射到一个**子树根 scope**，合并嵌套 scope 后对每个 scope `restyleWalk` 整棵子树（engine_live.go:744-878, 989-1065）。`restyleWalk` 即使样式未变也**总是递归所有子孙**（engine_live.go:1013-1027），只是跳过 `applyComputed`。
- 加宽规则：结构性规则（`:nth-*`/`:first-child`/`:empty`/`+`/`~`）经 `structKeys`（class/id/tag 键）判定是否“相关”，相关则 scope 升为父元素（engine_live.go:446-466, css.go:637-810）；样式表里只要有任何 `:has()`，`restyleScope/selfScope` 先走 `hasScope`：沿祖先链找到“compound 键可能匹配”的最顶层祖先（或其兄弟），scope 取其父，找到根则整棵文档（selector_invalidation.go:80-145, el.go:1301-1344）。
- 属性变更分流 `markAttributeDirty`（engine_live.go:492-519）：**无 `:has` 时任何属性都走 `markDirty` 重算自身子树**（engine_live.go:498-501，不看选择器是否提到该属性）；有 `:has` 时，`class/id/被提及属性` 若出现在 `:has` 参数中才加宽，否则 `dirtyLocalParent`（scope = 父元素子树）；其他属性走 `markStyleAttr`（仅自身）。
- 未提交实验（`git diff -- htmlcss`）：为每个 `:has` compound 记录 (subject, ctx, arg) 三组键（css.go:596-603, 644-666），`SetElementChildren` 计算增删子树（el.go:541-570），`childrenChanged` 用 `hasRulesHit` 判断增删子树是否带有某条规则的参数键，只用命中规则的 subject 键收窄 `hasScope`（engine_live.go:631-654, selector_invalidation.go:147-205）。评估见 §3.3。

### 1.4 COVERAGE.md 与代码不一致
COVERAGE.md:176/180 仍写 `:not(simple)`、“`:has()` 仅限单个简单后代选择器”，而代码已支持复杂 `:not/:is/:has`；COVERAGE.md:179 写 `:valid/:invalid/:placeholder-shown` 缺失，而代码里 `:valid` 恒真、`:placeholder-shown` 按 `value` 属性判断（css.go:1365, 1960-1966）。该文档不可作为现状依据。

---

## 2. 差距表

影响列：高 = 主流站点/框架常见且结果肉眼可见；中 = 特定组件或站点类常见；低 = 少见或仅边角。改动量：S（<1 天）/M（数天）/L（架构级）。

### 2.1 基础与语法

| 特性 | 规范出处 | 现状 + htmlcss path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 无效选择器 → 整条规则丢弃 | selectors-4 §invalid (Overview.bs:1364-1394) | **有偏差**：列表中坏的 selector 单独丢弃（css.go:914-929），未知伪类/伪元素“永不匹配”但规则其余 selector 仍生效（css.go:1372-1375）。如 `::-moz-placeholder, ::placeholder {}` Chrome 整条丢，htmlcss 生效 | parser/css_selector_parser.cc:1627, 1642（未知伪类 → 解析失败）(BSD) | 中 | M |
| `:not()` 内未知伪类 | selectors-4 §negation (Overview.bs:1559) + §invalid | **有偏差**：`:not(:unknown)` → 内层永不匹配 → `:not` 恒真，过匹配（css.go:1932-1938 + 1372） | css_selector_parser.cc 同上：整个选择器无效 (BSD) | 中 | S（随解析器重做） |
| DOM API 抛 SyntaxError | selectors-4 §parse-selector (Overview.bs:4710) | **有偏差**：`CompileSelectors` 仅在整个列表为空时报错（scripting.go:46-52），`matches(':foo')` 不抛；q-browser 抛的是 TypeError 文本（q-browser/internal/js/dom.go:374-380）。特性检测 `try{el.matches(':has(a)')}` 误判 | css_selector_parser.cc:245 (BSD) | 中 | S |
| `@supports selector()` | css-conditional（未打开具体节，未核实节号） | **有偏差**：恒真（media.go:383-385） | css_selector_parser.cc:230-250 `SupportsComplexSelector` (BSD) | 低 | S |
| css-syntax 级 tokenization（转义、字符串内括号） | selectors-4 §grammar (Overview.bs:4523) | **部分**：转义处理较好（css.go:1148-1166），但 `splitTopLevel`/`tokenizeSelector` 用括号深度计数，字符串内的 `)`/`]` 会打乱深度（css.go:1015-1046, 974-1011） | CSSParserTokenStream + CSSSelectorParser (BSD) | 低 | M |
| type / universal 选择器 | selectors-4 §type-selectors, §the-universal-selector (1821, 1837) | **完整**（HTML 元素；tag 小写比较 css.go:1059, 1795） | selector_checker.cc:164-200 (LGPL) | — | — |
| 命名空间 `ns|E`、`*|*`、`[ns|attr]`、`@namespace` | selectors-4 §type-nmsp (1878), §attrnmsp (2238) | **缺失**：`svg|rect` 解析成 tag 字符串 `svg|rect` 永不匹配；`*|*` 永不匹配；`@namespace` 被 atRule default 忽略（css.go:474） | selector_checker.cc:164-200 (LGPL) | 低 | M |
| 非 HTML 元素大小写（SVG camelCase） | whatwg source §Case-sensitivity of selectors (source:81575 附近) | **有偏差**：选择器 tag 一律小写（css.go:1059），`linearGradient` 等依赖 DOM tag 也小写；未核实 parser 是否保留大小写 | selector_checker.cc:164 (LGPL) | 低 | S |
| class / id | selectors-4 §class-html (2345), §id-selectors (2422) | **完整**（标准模式）；`#a#b` 只保留后一个 id（css.go:1068-1073）；无 quirks 模式大小写不敏感 | — | 低 | S |
| 属性选择器 7 种运算符 | selectors-4 §attribute-representation (2019), §attribute-substrings (2119) | **完整**（css.go:1819-1849，空值 `^= $= *= ~=` 不匹配正确） | selector_checker.cc:1297-1376 (LGPL) | — | — |
| 属性 `i`/`s` 标志 | selectors-4 §attribute-case (2169) | **部分**：只识别 `" i"`/`" s"` 带空格的结尾（css.go:1238-1243），`"x"i` 无空格不识别；用 Unicode `ToLower` 而非 ASCII | selector_checker.cc:1297 (LGPL) | 低 | S |
| HTML 属性值默认大小写不敏感列表（`type` 等） | whatwg source §Case-sensitivity of selectors | **缺失**：`[type=CHECKBOX]` 等区分大小写 | css_selector.cc:115-137 `LegacyCaseInsensitiveMatch` (LGPL) | 低 | S |
| 组合子 ` ` `>` `+` `~` | selectors-4 §combinators (4268-4419) | **完整**但无剪枝（css.go:1676-1719），见 §3.6 | selector_checker.cc:1078-1182 (LGPL) | 性能 | M |
| specificity：伪元素计入 C | selectors-4 §specificity-rules (4420-4430) | **有偏差**：`pseudoElem` 未计数（css.go:1515-1556）；同一伪元素间比较是常量偏移，实际影响极小 | css_selector.cc:249, 311 (LGPL) | 低 | S |
| specificity：`:is/:not/:has` 取参数最大 | 同上 4440-4446 | **完整**（css.go:1541-1552） | — | — | — |
| specificity：`:nth-child(of S)` | 同上 4447-4452 | **缺失**（无 of S） | — | 低 | 随 of S |
| 级联中 selector 列表取“匹配的最具体” | 同上 4432-4435 | **完整**（compute.go:864-873） | — | — | — |

### 2.2 逻辑组合与关系伪类

| 特性 | 规范出处 | 现状 | Blink | 影响 | 改动量 |
|---|---|---|---|---|---|
| `:is()` / `:where()` 宽容列表 | selectors-4 §matches (1481), §zero-matches (1619), §forgiving-selector (4643) | **完整**（css.go:1356-1364, 1939-1945） | selector_checker.cc:2519-2522 (LGPL) | — | — |
| `:not()` 复杂参数 | selectors-4 §negation (1559) | **完整**（css.go:1932-1938）；不宽容语义见 2.1 | selector_checker.cc:1561 (LGPL) | — | — |
| `:has()` 全部相对组合子 | selectors-4 §relational (1671) | **匹配正确**（dom.go:334-385），但性能与失效见 §3.3/§3.6；未禁止 `:has` 嵌套与参数内伪元素 | selector_checker.cc:2117；check_pseudo_has_argument_context.h:15-60 (BSD) | 高（性能） | L |
| `:has()` 内的状态伪类（`:has(:hover)`、`:has(:focus-visible)`） | selectors-4 §relational + §useraction-pseudos | **有偏差**：`hasRelativeMatch` 把锚点自己的 `st` 原样传给参数（dom.go:334-360），故 `.card:has(.btn:hover)` 在 *card 被 hover* 时对所有 `.btn` 生效，btn 被 hover 而 card 未被视为 hover 时不生效；`li:has(+ li:hover)` 无触发器（`nonSubjectStateGates` 不看 `:has` 参数，css.go:1722-1741） | selector_checker.cc:2648-2665 `SetAncestorsOrSiblingsAffectedByHoverInHas` (LGPL) | 中 | M |
| `:nth-child(An+B of S)` / `:nth-last-child(... of S)` | selectors-4 §the-nth-child-pseudo (3905) | **缺失**：变 unsupported（css.go:1294-1299） | selector_checker.cc:2446-2462 + NthIndexCache (LGPL/BSD) | 中 | S |
| An+B 微语法严格性 | css-syntax-3 §anb（未打开） | **有偏差**：删除全部空格后解析（css.go:1384），`2 n` 被接受 | — | 低 | S |
| `:first/last/only-child`、`:nth-*`、`*-of-type` | selectors-4 §child-index (3814), §typed-child-index (4122) | **完整**，但每次 O(兄弟数)（dom.go:192-252, css.go:2382），见 §3.6 | NthIndexCache dom/nth_index_cache.h:92 (BSD) | 性能 | M |
| `:empty` | selectors-4 §the-empty-pseudo (3761-3775) | **与 Chrome 不同**：纯空白文本视为空（dom.go:315-331）。规范 ED 允许空白，但 Chrome 把仅含空白判为非空并计数（selector_checker.cc:2306-2333）。以 Chrome 为参照时为偏差 | selector_checker.cc:2306 (LGPL) | 中 | S |
| `:root` | selectors-4 §the-root-pseudo (3745) | **有偏差**：无父元素的任何元素都算 root（dom.go:388-395），游离子树/DocumentFragment 顶层误匹配 | selector_checker.cc:2948-2949 (LGPL) | 低 | S |
| `:scope` | selectors-4 §the-scope-pseudo (2907-2948) | **错误**：恒真（css.go:1365）。`el.querySelectorAll(':scope > li')` 返回所有后代 li；查询 API 不传 scoping root（scripting.go:66-115，q-browser dom.go:382-384） | selector_checker.cc:3686-3696 (LGPL) | 高（q-browser JS） | S |
| CSS Nesting `&` 语义（= `:is(parent)`） | css-nesting-1 §nest-selector (Overview.bs:947-1022) | **有偏差**：文本替换（css.go:520-539）→ specificity 错（`.a, #b { & .c }` 规范两条都是 (1,1,0)，htmlcss 为 (0,2,0)/(1,1,0)）；`& + &` 不做交叉组合；`&` 出现在属性字符串里也被替换 | selector_checker.cc:2523-2531 `kPseudoParent` (LGPL) | 中 | M |
| Nesting 声明与嵌套规则交错顺序（CSSNestedDeclarations） | css-nesting-1 §mixing (858), §nested-declarations (1180) | **有偏差**：所有声明合并为父规则、排在嵌套规则之前（css.go:492-518, 542-584） | rule_set.cc:1089 `AddChildRules` (LGPL) | 低 | S |
| `@scope` / `:scope` in `@scope` | css-cascade-6（未打开，未核实节号） | **缺失**：`@scope` 块整体丢弃（css.go:440） | selector_checker.cc:4089 `MatchesWithScope` (LGPL) | 中 | L |
| `:defined` | selectors-4 §the-defined-pseudo (1961) | **有偏差**：恒真（css.go:1365），`:not(:defined){visibility:hidden}` 永不生效 | selector_checker.cc:3164 (LGPL) | 低 | S |

### 2.3 位置、语言、用户动作伪类

| 特性 | 规范出处 | 现状 | Blink | 影响 | 改动量 |
|---|---|---|---|---|---|
| `:link` / `:any-link` | selectors-4 §the-any-link-pseudo (2770), §link (2787) | **完整**（a/area[href]，css.go:1946-1951） | selector_checker.cc:2553-2557 (LGPL) | — | — |
| `:visited`（隐私限制） | selectors-4 §link, §visited-privacy (5099) | **缺失**（永不匹配，可接受）；但 `:visited` 规则的“只允许颜色”限制无需实现 | selector_checker.cc:2558 (LGPL) | 低 | — |
| `:local-link`、`:target-within` | selectors-5（未逐节核实） | **缺失** | Blink 也未实现 `:local-link`（未在 CheckPseudoClass case 列表中看到） | 低 | — |
| `:target` | selectors-4 §the-target-pseudo (2861) | **缺失**：永不匹配（css.go:1372-1375）；纯 CSS tab/modal 失效 | selector_checker.cc:2511-2518 (LGPL) | 中 | S（需文档 CSS target + 失效钩子） |
| `:lang()` | selectors-4 §the-lang-pseudo (2556) | **部分**：只看最近祖先 `lang` 属性的前缀（css.go:1967-1975）；不支持参数列表、`*` 通配、`xml:lang`、`Content-Language` | selector_checker.cc:2961-2983 (LGPL) | 低 | S |
| `:dir()` | selectors-4 §the-dir-pseudo (2489) | **有偏差**：`ltr` 恒真、`rtl` 恒假（css.go:1367-1371）；RTL 页面全错 | selector_checker.cc:2984-3009 `CachedDirectionality` (LGPL) | 中（RTL 站点） | M |
| `:hover` 祖先传播 | selectors-4 §the-hover-pseudo (2998) | **部分**：hover 主体的祖先 compound 视为 hover（css.go:1655-1667, compute.go:457-462）；但只换“框装饰/文本色/visibility”，其他属性走 layoutStateVariant；`:hover::before/::after` 不生效（伪元素只按静止态计算，compute.go:512-513, 535） | Document::UpdateHoverState dom/document.cc:9148 + Element::SetHovered dom/element.cc:13660 (LGPL) | 高（`:hover::after` 下划线/提示） | M |
| `:active` | selectors-4 §the-active-pseudo (3033) | **部分**：Active 变体与 hover 绑定计算（compute.go:480-486） | selector_checker.cc:2687 (LGPL) | 低 | — |
| 同时多个状态（`:hover:focus`、两个非主体状态 compound） | selectors-4 §useraction-pseudos (2949) | **缺失**：每个变体只开一种状态（compute.go:457-505）；COVERAGE.md:175 自认“两个非主体状态 compound 不发现”；`maxStateTriggers = 10`（el.go:437） | 直接对 live 状态匹配，无组合问题 | 中 | L |
| `:focus` | selectors-4 §the-focus-pseudo (3058) | **有偏差**：`:focus` 与 `:focus-within` 同 kind（css.go:1280）；且**有 `:focus` 框装饰规则会让元素变成可聚焦**（apply.go:270 + widgets/box.go:167 `Focusable() = Focus!=nil`；el.go:3156 只为 focus-within 打补丁），DOM 可聚焦性被 CSS 决定 | selector_checker.cc:2570, 3843 (LGPL)；可聚焦性在 DOM 层 | 中 | M |
| `:focus-within` | selectors-4 §the-focus-within-pseudo (3216) | **部分**：靠 normalization + focusDeps 窗口监听（el.go:5536-5551） | element.cc:9535-9549 `SetHasFocusWithinUpToAncestor` (LGPL) | 低 | — |
| `:focus-visible` | selectors-4 §the-focus-visible-pseudo (3089) | **部分**（启发式见 COVERAGE.md:174） | selector_checker.cc:2582, 3862 (LGPL) | 低 | — |

### 2.4 表单 / 显示状态伪类（HTML 定义）

| 特性 | 规范出处 | 现状 | Blink | 影响 | 改动量 |
|---|---|---|---|---|---|
| `:checked` | whatwg source §Pseudo-classes `:checked` (source:81889) | **有偏差**：读 `checked` **内容属性**（css.go:1891-1893），交互时反向改写属性（el.go:747-762）→ `[checked]` 与 `getAttribute('checked')` 跟着用户点击变化，违反 DOM；`option:checked` 看 `checked` 而非 `selected`，永不匹配 | selector_checker.cc:2848-2872 (LGPL) | 中 | M |
| `:indeterminate` | whatwg `:indeterminate`；selectors-4 §checked (3549) | **缺失** | selector_checker.cc:2940 (LGPL) | 低 | S |
| `:default` | selectors-4 §the-default-pseudo (3530) | **缺失** | selector_checker.cc:2722 (LGPL) | 低 | S |
| `:enabled`/`:disabled` | whatwg `:disabled` (source:81883, “actually disabled”) | **有偏差**：`:disabled` 只看自身 `disabled` 属性（css.go:1894-1896）：任何元素（`div[disabled]`）都匹配；`fieldset[disabled]` 后代、`optgroup[disabled] > option` 不继承 | Element::MatchesDisabledPseudoClass，selector_checker.cc:2724 (LGPL) | 中 | S |
| `:required`/`:optional` | selectors-4 §opt-pseudos (3650) | **有偏差**：把 button/fieldset/option 也算（dom.go:255-268, css.go:1903-1915）；HTML 只限 input/select/textarea | selector_checker.cc:2762-2787 (LGPL) | 低 | S |
| `:read-only`/`:read-write` | selectors-4 §rw-pseudos (3480) | **基本完整**（dom.go:272-313） | selector_checker.cc:2736-2760 (LGPL) | 低 | — |
| `:placeholder-shown` | whatwg `:placeholder-shown` (source:81948) | **有偏差**：看 `value` **内容属性**（css.go:1960-1966），用户输入不更新（`SetInputValue` 只改 backing widget，el.go:2091-2121）→ 浮动 label `input:not(:placeholder-shown)+label` 不工作；`textarea` 有初始文本仍判为 shown | selector_checker.cc:2435-2444 `IsPlaceholderVisible` (LGPL) | 高 | M |
| `:valid`/`:invalid`/`:user-valid`/`:user-invalid` | selectors-4 §validity-pseudos (3611), §user-pseudos (3665) | **有偏差**：`:valid`/`:user-valid` 恒真，`:invalid`/`:user-invalid` 恒假（css.go:1365, 1372） | selector_checker.cc:2788-2846 (LGPL) | 中 | M（依赖约束校验） |
| `:in-range`/`:out-of-range` | selectors-4 §range-pseudos (3634) | **有偏差**：`:in-range` 恒真、`:out-of-range` 恒假 | selector_checker.cc:3128-3153 (LGPL) | 低 | S |
| `:autofill` | selectors-4 §autofill (3523) | **缺失**（无自动填充，可接受） | selector_checker.cc:2532 (LGPL) | 低 | — |
| `:open` / `:popover-open` / `:modal` / `:fullscreen` / PiP | selectors-4 §open-state (3341), §popover-open-state (3374), §modal-state (3396), §fullscreen-state (3418) | **缺失**：全部永不匹配（css.go:1372-1375） | selector_checker.cc:3014, 3024, 3050, 3225 (LGPL) | 中（popover/dialog 站点） | S–M |
| 媒体状态 `:playing/:paused/...` | selectors-4 §video-state (3260) 等 | **缺失** | selector_checker.cc:3068-3108 (LGPL) | 低 | S |
| `:state()`（custom state） | css-shadow-1 / HTML custom elements（未打开节） | **缺失** | selector_checker.cc:3210 (LGPL) | 低 | S |

### 2.5 伪元素与 Shadow DOM

| 特性 | 规范出处 | 现状 | Blink | 影响 | 改动量 |
|---|---|---|---|---|---|
| `::before`/`::after` | css-pseudo-4（未逐节核实） | **部分**：生成内容可用，但仅静止态（compute.go:512-540）；`:hover::after` 等无效 | CheckPseudoElement selector_checker.cc:3333 (LGPL) | 高 | M |
| `::marker`、`::placeholder`、`::first-letter` | css-pseudo-4 | **部分**：有专门消费点（el.go:4916, 7542, 3684）；`::placeholder` 带原元素状态 | 同上 | 低 | — |
| `::first-line`、`::selection`、`::backdrop` | css-pseudo-4 | **缺失**：仅识别名字（css.go:1114），无消费者 | 同上 | 中（`::selection` 品牌色常见） | M |
| `::file-selector-button`、`::-webkit-input-placeholder`、`::-webkit-scrollbar*` | css-pseudo-4 / Blink 别名 | **缺失**：不在 `isPseudoElement`，被当作伪类 → 永不匹配（css.go:1112-1121） | css_selector_parser.cc ParsePseudoType:946 (BSD) | 低–中 | S |
| `:host` / `:host()` / `:host-context()` | css-shadow-1 §host-selector（Overview.bs 第 241 行起的 h4 `host-selector`） | **基本完整**（css.go:1600-1652, 1853-1870）；specificity 按 (0,1,0)+参数 | selector_checker.cc:3612 (LGPL) | 低 | — |
| `::slotted()` | css-shadow-1 §slotted-pseudo | **基本完整**（css.go:1605-1621） | rule_set.cc:597-600 slotted 桶 (LGPL) | 低 | — |
| `:has-slotted` | css-shadow-1 §the-has-slotted-pseudo | **缺失** | selector_checker.cc:2642 (LGPL) | 低 | S |
| `::part()`（多名、exportparts） | css-shadow-1 §part (1367), §exportparts-attr (1264) | **部分**：单名精确比较、仅一层（css.go:1622-1634）；`exportparts` 无实现（grep 无结果） | rule_set.cc:619-624 part 桶 (LGPL) | 低 | M |

### 2.6 匹配架构

| 特性 | 规范/参照 | 现状 | Blink | 影响 | 改动量 |
|---|---|---|---|---|---|
| 规则分桶 | — | **部分**：class 优先于 id（Blink id 优先，rule_set.cc:681-693）；无 focus/link/universal 专用桶；以规则（非 selector）为粒度返回候选，候选规则内所有 selector 都要再匹配（css.go:2143-2198, compute.go:864） | rule_set.cc:586-700 `FindBestBucketAndAdd` (LGPL) | 性能 | M |
| 祖先 bloom filter | — | **缺失**：后代组合子每次走到根 | selector_filter.cc:290 `PushParent`, selector_filter.h:129/165 `FastRejectSelector` (LGPL)；element_rule_collector.cc:614-620 (LGPL) | 性能（大页） | M |
| 失败剪枝状态 | — | **缺失**：`matchLeft` 每个祖先/兄弟都回溯（css.go:1676-1719），`.a .a .a .b` 类选择器 O(depth^k) | selector_checker.cc:1078-1182 `kSelectorFailsCompletely/AllSiblings` (LGPL) | 性能 | S |
| Nth 位置缓存 / 兄弟指针 | — | **缺失**：O(n) 扫描，列表 `:nth-child` 总成本 O(n²) | dom/nth_index_cache.h:92 (BSD) | 性能（长列表） | M |
| `:has` 遍历范围 / 缓存 / 快速拒绝 | — | **缺失**：`:has(> img)` 也遍历整棵子树（dom.go:337-345 递归不限深度）；`:has(+ .x)` 还会下钻兄弟子树（dom.go:351-356） | check_pseudo_has_argument_context.h:15-60；check_pseudo_has_cache_scope.h:224；check_pseudo_has_fast_reject_filter.h:38 (BSD) | 高（性能） | M |
| MatchedPropertiesCache | — | **缺失**：仅同 pass (node,parentCS) memo（engine_live.go:903-918）；每次都 interpret 完整 map | resolver/matched_properties_cache.cc:106 Find, 357-396 可缓存条件 (LGPL) | 性能 | L |
| 查询 API 快速路径 | — | **缺失**：`querySelectorAll` 对子树每个元素跑完整列表匹配（scripting.go:94-115），无 id/class 快速路径 | （未打开 SelectorQuery，未核实行号） | 中 | S |

---

## 3. 结构性问题

### 3.1 解析器不是规范语法驱动，错误处理与 Blink 相反
htmlcss 的原则是“看不懂就让这一个 selector 永不匹配”（css.go:1849 注释、1372-1375），Blink/规范是“看不懂就整条规则无效”（selectors-4 §invalid；css_selector_parser.cc:1627/1642/245）。两者在三处必然分叉：选择器列表部分生效（2.1 行 1）、`:not()` 反向过匹配（2.1 行 2）、DOM API 不抛错导致特性检测误判（2.1 行 3）。此外字符串级切分无法区分字符串/块内容（css.go:1015-1046），且伪元素与伪类共用一条 `:` 分支（css.go:1084-1096），新增任何伪元素都要改白名单。
**Blink 设计**：token 流 + 递归下降 `CSSSelectorParser`，每个伪类/伪元素名查表得到 `PseudoType`，未知即 `kPseudoUnknown` → 失败；`:is/:where` 在自己的 `AutoReset failed_parsing_` 作用域内宽容（css_selector_parser.cc:426, 545）。**建议**：按 selectors-4 §grammar 重写一个基于 css-syntax token 的解析器（BSD 文件可参考结构），输出与现有 `Selector` 兼容的 AST，先以 WPT `css/selectors/parsing`（24 个 testharness）验收。

### 3.2 失效粒度是“子树”，没有 invalidation set，也没有重算截断
- 现状：任何 mutation 被映射为一个子树根（self / parent / :has 顶层祖先的父 / 文档根），`restyleWalk` 无条件递归整个子树（engine_live.go:1013-1027, 1044-1051）。`<body class="dark">` 切换 = 全文档；`data-*`/`aria-*` 在无 `:has` 的页面上即使没有任何选择器提及也重算整个子树（engine_live.go:498-501，未用已有的 `mentionsAttr`）。
- **Blink 设计**：规则加载时为每个 class/id/attribute/伪类建 descendant/sibling invalidation set（rule_invalidation_data.cc:90-123），变更时只把 set 挂到元素上（pending_invalidations.cc:21），`StyleInvalidator` 下行时只给命中特征的元素打 `kLocalStyleChange`（style_invalidator.cc:326-369）；重算时 `ApplyComputedStyleDiff` 只有继承属性变了才 `kRecalcChildren`，否则不碰子元素（dom/element.cc:5889-5907）。两层截断让“改容器 class”只重算真正受影响的后代。
- 为什么能避免整类 bug：htmlcss 每发现一个“全文档重算”站点就加一个特例（`dirtyLocalParent`、`dirtyStyleAttr`、`hasIdentityInHas`、`hasNarrow`…），而 invalidation set 是从规则自动推导的统一机制，新选择器特性只需在“特征提取”处登记。

### 3.3 `:has()` 失效：静态键近似 + 子树重算；实验的评估
- 现状 `hasScope`：只要样式表里有 `:has`，任何 dirty 元素都要沿祖先（含祖先的所有兄弟）查 subject 键，命中最顶层祖先即把 scope 抬到其父（selector_invalidation.go:89-145）。`html:has(.x) .y` 的 subject 是 `html` → 任何 mutation 都全文档重算（这正是已知 stripe.com 问题）。
- **Blink 设计**：匹配时给真正被 `:has` 检查过的元素打 `AffectedBySubjectHas/AffectedByNonSubjectHas/AffectedByPseudoInHas`（selector_checker.cc:2117-2140），给参数检查范围内的元素打 `AncestorsOrAncestorSiblingsAffectedByHas/SiblingsAffectedByHas`；变更时只当变更元素带这些标志、且其 class/id/attr/tag 出现在“`:has` 参数特征集”中（rule_invalidation_data.cc:329-352）才向上找，被找到的 subject 只做 `kLocalStyleChange`，非 subject 用 `:has` 的 invalidation set 下行（style_engine.cc:1616-1647）。插入/删除还特别处理“改变相邻顺序”（style_engine.cc:2449-2455 `ChildrenAffectedByDirectAdjacentRules` → 无条件 :has 失效）。
- **对未提交实验（hasRules/hasRulesHit/hasNarrow）的评估**：
  - 方向正确：按“参数特征”过滤 child-list 变更，对应 Blink 的 `NeedsHasInvalidationForInsertedOrRemovedElement`；按规则配对 (subject, arg) 甚至比 Blink 全局特征集更细（Blink 自己的 TODO：style_engine.cc:1624-1628）。
  - **正确性缺陷 1（嵌套 `:has`）**：`addHasArgs` 只看 compound 直接带的 `pseudoHas`（diff 中 css.go:652-666），而 `addRule` 用 `simpleHasPseudo` 也会为 `:not(:has(.y))`、`:is(.a:has(.b))` 建 hasRule（css.go:596-603）→ 这类规则的 arg 键为空且 `any=false` → `hasRulesHit` 永不命中 → 插入/删除 `.y` 时**不加宽**，`.x:not(:has(.y))` 不更新。Blink 对 `:not` 在 `:has` 中直接置 `not_pseudo_in_has_argument`（rule_invalidation_data.cc:331-333）。
  - **正确性缺陷 2（相邻/位置敏感参数）**：参数含 `+`、或位置伪类（`:has(> .a:first-child)`、`:has(.a + .b)`、锚点相对 `:has(+ .x)`）时，插入/删除一个**不带任何参数键**的元素也能翻转匹配（夹在 `.a` 与 `.b` 之间、或改变 first-child）；实验只看增删子树是否带键 → 漏失效；纯重排（`changedKids` 为空）回落旧逻辑，但“重排 + 新增”混合时只看新增部分。Blink 正是为此在 style_engine.cc:2449-2455 无条件失效。
  - **正确性缺陷 3（按元素而非按变更收窄）**：`hasNarrow` 以元素为键，`hasScope` 对该元素的**任何** dirty 原因都使用收窄键（selector_invalidation.go:92-94）；同一帧内对同一元素既改 children 又改 class（reactive 渲染常见），class 变更的 `:has` 加宽会被 child-list 的收窄结果（可能为空）吞掉。新插入子元素也继承 narrow（engine_live.go:643-647），其同帧属性变更同样被收窄。
  - 收益上限：命中时仍按 subject 键抬 scope 并重算整棵子树，`html:has(.overlay)` 真正命中时依旧全文档；只有“无关插入”被修好。
  - 结论：可作为临时止血，但需补 (a) 嵌套 `:has` 的参数键收集（递归进 `:not/:is` 参数，或保守 `any=true`），(b) 参数含 `+`/`~`/位置伪类时强制命中，(c) narrow 只作用于 childrenChanged 自己登记的那次 dirty。长期应换成 Blink 式“匹配期标志 + 特征集 + subject 局部失效”。

### 3.4 交互态是预计算变体，而不是对 live 状态匹配
- 现状：每个元素最多 8 次级联（compute.go:417-505），变体只能表达“一种状态开”，因而：`:hover:focus` 组合无效；`:has(:hover)` 语义错（2.2）；伪元素状态无效（2.5）；两个非主体状态 compound 不发现（COVERAGE.md:175）；触发者上限 10（el.go:437）；绘制期“换装”只覆盖框装饰/文本色/visibility（apply.go:430-440），其余属性另走 `layoutStateVariant` 重算——两条路径的语义边界就是 bug 来源。还连带出现“CSS 决定可聚焦性”（widgets/box.go:167）。
- **Blink 设计**：hover/active/focus 是 DOM 上的真实状态（Document::UpdateHoverState dom/document.cc:9148；Element::SetHovered dom/element.cc:13660），状态变化时对 `AffectedByHover` 的元素做 `kLocalStyleChange` 并按 invalidation set 失效非主体（style_engine.cc:2093-2130），重新匹配一次即可，任何组合天然正确。Blink 也在实验“预计算 hover 样式”（`kPrecomputedHoverMatch`，selector_checker.cc:2674-2684），但仅限主体、非 `:has`、非嵌套复杂选择器，且失败可回落——即“预计算是优化，不是语义模型”。
- 建议：把状态作为 `selectorState` 的真实输入（元素级 hovered/focused/active/focus-within 位），状态变化走失效 + 局部重算；保留变体作为 Blink 同款的“主体 :hover 快速路径”。

### 3.5 状态类伪类读取内容属性而非 DOM 状态
`:checked`（css.go:1891）、`:placeholder-shown`（css.go:1960）、`:disabled`（css.go:1894）都以内容属性为真值来源，并为此在交互时**改写内容属性**（el.go:747-762）。这既违反 HTML（checkedness ≠ `checked` 属性；whatwg source:81889-81900），又让 `[checked]` 选择器与 `getAttribute` 行为变形。Blink 让 `HTMLInputElement::ShouldAppearChecked()`、`IsPlaceholderVisible()`、`MatchesDisabledPseudoClass()` 回答伪类（selector_checker.cc:2848-2872, 2435-2444, 2724），并在状态变化时 `PseudoStateChanged`。建议给 `Node` 增加 `elementState` 位集（checked/indeterminate/placeholder-shown/invalid/disabled-effective/open/popover-open/modal/target/dir），由 El 在状态变化时更新并调用统一的“伪类状态变更”失效入口。

### 3.6 匹配成本无上界保护
无 bloom filter、无剪枝、O(n) 兄弟查找、`:has` 全子树遍历且无缓存。实测（本机 Apple M5，`go test -bench Restyle ./htmlcss/`，仅 4 条规则的样式表）：`BenchmarkRestyleFull/1350` 31.7 ms / ≈2 700 元素 ≈ **11.7 µs/元素**、≈14 KB 与 45 次分配/元素（含 applyComputed，非纯匹配）；`BenchmarkRestyleAppendRows` 940 µs 仅重算 10 个元素（主要是 1 350 行的 children 列表重建成本）。真实站点规则数上千、存在 `:has` 与后代选择器时，每元素成本会线性甚至超线性增长（估算，未实测）。Blink 的对应结构：SelectorFilter（selector_filter.cc:290）+ RuleData 自身 class/attr bloom（element_rule_collector.cc:611-620）+ `MatchStatus` 剪枝（selector_checker.cc:1109-1182）+ NthIndexCache + CheckPseudoHasCacheScope/FastRejectFilter + MatchedPropertiesCache（matched_properties_cache.cc:106）。

### 3.7 查询 API 没有 scoping root
`:scope` 恒真（css.go:1365），`QueryAllForState` 不传 scope（scripting.go:94-115）。按规范 `:scope` 应为调用 `querySelector` 的元素（selectors-4 §the-scope-pseudo 2907-2930；Blink CheckPseudoScope selector_checker.cc:3686-3696）。修复只需在 `selectorState` 加一个 scoping root（现有 `scope *El` 字段是 shadow 作用域，不可复用）。

### 3.8 全局开关式加宽导致路径不一致
`hasHasRule()` 是“样式表里有没有 :has”的全局布尔（engine_live.go:412-430）：有 `:has` 时，无关属性只重算自身（更好），无 `:has` 时反而重算整个子树（更差）；有 `:has` 时 class 变更若未被 `:has` 提及则 `dirtyLocalParent`=父元素子树（engine_live.go:509-515, 791-795），即**一千项列表里切换一项的 class 会重算一千项**，仅仅因为页面别处有个 `:has`。Blink 每条路径都只问“这个特征在规则里出现了吗”，与是否存在 `:has` 无关。

---

## 3.9 变更类型 × 重算范围对照表

| 变更 | htmlcss 当前 scope（path:line） | Blink 机制 | 被重算元素数（htmlcss / Blink） |
|---|---|---|---|
| 叶子元素 class 切换，无 `:has`、无相关结构规则 | `markDirty` → `dirtySelf` → `selfScope`=自身（engine_live.go:446-466；el.go:1301-1325） | `ClassChangedForElement` → class invalidation set（style_engine.cc:1869-1904；rule_invalidation_data.cc:90） | 1 / 1（若无规则提及该 class 则 0） |
| 同上，但样式表任意处有 `:has`，class 未被 `:has` 参数提及 | `dirtyLocalParent` → 父元素整个子树（engine_live.go:509-515, 791-795） | 与是否有 `:has` 无关；`NeedsHasInvalidationForClass` 为假则不做 :has 处理（style_engine.cc:1879-1891） | 兄弟数×子树 / 1 |
| 同上，class 被 `:has` 参数提及（如 `html:has(.open)`） | `hasScope` → 最顶层 subject 祖先的父或文档根（selector_invalidation.go:89-145） | 仅带 `AffectedBySubjectHas` 的祖先 `kLocalStyleChange`，非主体走 invalidation set（style_engine.cc:1616-1647） | 全文档 / subject 1 个 + 规则右侧匹配的后代 |
| 容器 class 切换（`body.dark`，规则 `.dark .card`） | 自身整棵子树（engine_live.go:1013-1027 无截断） | descendant invalidation set 只命中 `.card`；继承属性变化才 `kRecalcChildren`（element.cc:5889-5907） | 子树全部 / `.card` 数 + 继承变化路径 |
| 非 class 属性（`data-state`/`aria-*`），无 `:has` | `markDirty` 自身子树，即使无选择器提及（engine_live.go:498-501） | `AttributeChangedForElement` 无对应 set → 0（style_engine.cc:2010） | 子树全部 / 0（或仅提及时命中者） |
| 非 class 属性，有 `:has`，未被提及 | `markStyleAttr` → 自身，继承变化才下行（engine_live.go:479-490, 921-987） | 同上 | 1 / 0 |
| 文本变更（SetTextContent） | `markDirty` → 自身；结构规则相关则父子树；有 `:has` 则 hasScope（el.go:827-848） | 不重算样式，仅 `:empty` 标志检查（element.cc:8387）与 :has | ≥1 / 0（布局除外） |
| 插入/删除节点，无结构规则、无 `:has` | 只给新子元素打 `dirtySelf`，父元素 reflow（engine_live.go:657-668） | 新节点需要样式；`CheckForSiblingStyleChanges` 仅在父元素带结构标志时动作（container_node.cc:1705-1770） | 新增子树 / 新增子树 |
| 插入/删除，结构规则相关（`:nth-child`/`+`） | 父元素 `dirtySelf` → 父元素整棵子树（engine_live.go:620-631, 658-659） | `ScheduleNthPseudoInvalidations` 只命中 nth set；`+` 只失效后一兄弟（container_node.cc:1732-1769；style_engine.cc:2207-2257） | 所有兄弟×子树 / 受影响兄弟 |
| 插入/删除，有 `:has` | `dirtyParent` + `hasScope`（实验收窄见 §3.3）（engine_live.go:631-656） | `ScheduleInvalidationsForHasPseudoAffectedByInsertion/Removal`（style_engine.cc:2416-2536） | 最坏全文档 / 带 has 标志的 subject |
| hover 一个链接（`a:hover{color}`） | 绘制期换变体，不重算（apply.go:268-272；el.go:3158-3175） | `SetHovered` 沿 hover 链，`AffectedByHover` 元素局部重算（element.cc:13660-13682；document.cc:9148-9221） | 0（仅重绘）/ hover 链上受影响者 |
| hover 触发布局/transition 变化（`.card:hover{transform}`） | 依赖表 → `dirtySelf` 依赖元素子树（el.go:5743-5755） | 同上 + 非主体 hover invalidation set | 依赖元素子树 / 受影响元素 |
| 聚焦输入框（`input:focus{border}`、`.row:focus-within .x`） | 绘制期换 Focus 变体；focusDeps 由窗口焦点监听失效（engine_live.go:128-134） | `FocusStateChanged` + `SetHasFocusWithinUpToAncestor`（element.cc:9437, 9549） | 0 或依赖子树 / 焦点链受影响者 |

---

## 4. WPT

计数方法：`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/` 下 `.html/.xhtml/.htm/.xht/.svg`，排除 `reference/`、`support/`、`*-ref.*`；含 `testharness.js` 计为 testharness，含 `rel=match|mismatch` 计为 reftest（两类可能少量重叠或都不是，如 crashtest）。

| 目录 | 测试数 | testharness | reftest | 备注 |
|---|---|---|---|---|
| css/selectors（含子目录） | 558 | 301 | 227 | 其中 `has-*` 顶层 44 个，名含 `nth` 127 个，`focus-visible*` 51 个 |
| css/selectors/invalidation | 148 | 81 | 61 | 名含 `has` 的 75 个；正好覆盖 §3.3 缺陷（`has-with-not.html`、`has-in-adjacent-position.html`、`has-with-nth-child.html`、`has-sibling-insertion-removal.html` 等，见 selectors-4 Overview.bs:1700-1760 的 wpt 列表） |
| css/selectors/parsing | 24 | 24 | 0 | `test_valid_selector`/`test_invalid_selector`，需要 CSSOM `selectorText`/`insertRule` |
| css/selectors/query | 2 | 2 | 0 | |
| css/css-nesting | 47 | 24 | 17 | |
| css/css-pseudo | 394 | 65 | 273 | 多为布局/绘制 reftest，超出本模块 |
| css/css-shadow（含 part/） | 209 | 91 | — | css-scoping、css-shadow-parts 两个目录在此 Chromium 版本中不存在，已并入 css/css-shadow（`part/` 49 个，41 个 testharness）；另有 wpt/shadow-dom 386 个 |

可廉价运行的部分：
1. **selectors 匹配类 reftest → 计算样式 golden**：仓库已有 Chrome 录制的计算样式差分（dom_style_test.go，testdata/style/*.html + `.golden.json`，由 widgets/scripts/web/dom-style.mjs 录制）。selectors reftest 大多是“匹配则绿色”，把它们改写为带 id 的 fixture、比较 `color/background-color` 即可，无需绘制。也可用布局 golden（dom_layout_test.go, testdata/layout）比较 `display:none` 类测试。估计 227 个 reftest 中静态匹配类可转大半（未逐个核实）。
2. **parsing testharness**：只要给 htmlcss 暴露“selector 是否有效 + 规范化序列化”的 Go API，即可在 Go 测试中直接跑 `test_valid_selector` 的数据表（需从 24 个文件抽取用例，未核实格式一致性）。
3. **invalidation testharness**：需要 JS（改 class/插入节点后读 `getComputedStyle`），只能在 q-browser 跑；q-browser 是否已有 testharness.js 运行器 **未核实**。在 Go 侧可用同构 fixture：先样式化、做 mutation、`FlushPendingStyles`、再与“从零 Restyle”的结果比较（不变式测试，不需要 Chrome）——这能系统性抓出 §3.3 的漏失效。
4. **计数型测试**：沿用 restyle_bench_test.go 的 `restyled/op`，为 §3.9 表的每一行建基准，作为失效粒度的回归门槛。

---

## 5. 建议的重做顺序

每一步都可独立合入、带验收标准。

1. **正确性止血（S，1–2 天）**
   - `:scope` 接收 scoping root；`CompileSelectors` 对任一无效 selector 报错；`@supports selector()` 用同一解析判定。
   - 修实验三处缺陷（嵌套 `:has` 参数键、参数含 `+`/`~`/位置伪类时强制命中、narrow 只作用于本次 child-list dirty）。
   - `:empty` 对齐 Chrome（空白文本非空）；`:root` 仅文档元素；`:disabled` 只限可禁用元素并继承 fieldset/optgroup。
   - 验收：WPT `css/selectors/invalidation/has-with-not.html`、`has-in-adjacent-position.html`、`has-with-nth-child.html`、`has-sibling-insertion-removal.html` 改写为 Go 不变式测试通过；`scope-selector.html`（selectors-4 §the-scope-pseudo wpt）语义用例通过。
2. **规范语法解析器（M，约 1 周）**
   - 基于 css-syntax token 的递归下降解析；未知伪类/伪元素 → 整条规则无效；`:is/:where` 宽容；`:not` 不宽容；An+B 严格；`of S`；属性 `i/s` 标志；命名空间（至少 `*|`、`svg|`）；伪元素注册表含 Blink 别名（`-webkit-input-placeholder` 等）。
   - Nesting 改为 AST 层 `&` = `:is(parent)`（specificity 正确），CSSNestedDeclarations 顺序。
   - 验收：WPT `css/selectors/parsing` 24 个文件全部用例通过；`css/css-nesting` 24 个 testharness 中纯解析/specificity 用例通过；dom_style golden 无回归。
3. **DOM 状态位 + 统一伪类状态变更入口（M）**
   - `Node.state` 位集（checked/indeterminate/placeholder-shown/valid/in-range/disabled-effective/open/popover-open/modal/target/dir），停止为 `:checked` 改写内容属性；输入时更新 placeholder-shown/validity；`:dir()` 用计算方向。
   - 验收：selectors-4 §input-pseudos 相关 WPT（`css/selectors` 下 `placeholder-shown*`、`checked*`、`invalid*`、`dir-*`，具体数量未核实）转 golden 通过；新增 `:has(:checked)`/`:has(:placeholder-shown)` 不变式测试。
4. **Invalidation set（L，核心）**
   - 规则加载时提取特征 → class/id/attribute/伪类的 descendant/sibling/nth 失效集（设计参考 BSD 的 rule_invalidation_data.cc / invalidation_set.h）；mutation 只挂 set；flush 时一次下行打 `localStyleChange`；`restyleWalk` 引入“继承属性未变则不进子元素”截断。
   - 验收：§3.9 表每行建 `restyled/op` 基准，目标与 Blink 列一致（容器 class 切换 ≤ 命中元素数 + 继承变化路径；无关属性 0）；随机 mutation + 全量 Restyle 对比的不变式 fuzz 0 差异；dom_style/dom_layout golden 无回归。
5. **`:has` 正式失效（M，依赖 4）**
   - 匹配期设置 AffectedBySubjectHas / AncestorsOrSiblingsAffectedByHas 等标志；变更只在标志 + 参数特征命中时向上找；subject 局部失效，非 subject 用 set；相邻顺序变化无条件失效（对应 style_engine.cc:2449-2455）。删除 `hasScope`/`hasNarrow`。
   - 验收：WPT `css/selectors/invalidation` 中 75 个 `has` 相关测试的 Go 移植版通过；stripe.com 类 fixture（`html:has(.x) .y` + 3k 元素）任意无关插入 `restyled/op` = 新增元素数，命中插入 = `.y` 数。
6. **交互态改为 live 状态匹配（L，依赖 4）**
   - 状态作为匹配输入；hover 链/焦点链变化走伪类失效；保留“主体 :hover 预计算”作为可回落的优化；可聚焦性与 CSS 解耦。
   - 验收：`:hover::after`、`:hover:focus`、`:has(:hover)`、`li:has(+ li:hover)`、两个非主体状态 compound 的 golden/不变式测试通过；`css/selectors/focus-visible*`（51 个）中可移植部分通过。
7. **匹配性能（M，可与 4 并行）**
   - 祖先 bloom filter（遍历时维护）、`MatchStatus` 剪枝、Nth 缓存/兄弟索引、`:has` 遍历范围推导 + 每次 recalc 的结果缓存、桶顺序 id 优先、查询 API 快速路径；之后评估 MatchedPropertiesCache。
   - 验收：新增 1 000 规则 × 5 000 元素基准，单元素匹配耗时下降 ≥3×（目标值待基线测量）；`:nth-child` 长列表从 O(n²) 降为 O(n)。

---

## 6. 未核实清单
- q-browser 是否已有 testharness.js 运行器，能否直接跑 `css/selectors/invalidation` 的 81 个 testharness。
- HTML 解析器是否保留 SVG camelCase 标签名（影响 type 选择器大小写判定）。
- `css/selectors` 下按功能细分（`placeholder-shown*`、`dir-*` 等）的确切文件数；selectors reftest 中可转为计算样式 golden 的比例。
- `:has(:hover)` / `:has(:focus-visible)` 与 `:hover::after` 的错误行为是**读代码推断**（dom.go:334-360、compute.go:512-540），未写测试运行验证（审计规则禁止新增测试文件）。实验三处缺陷同样是读代码推断。
- “有 `:focus` 框装饰规则即可 Tab 聚焦”只追到 apply.go:270 → widgets/box.go:167，未在运行中验证 Tab 顺序。
- Blink 每元素样式重算的典型耗时（本报告未引用任何 Blink 实测数字）。
- `@supports selector()`、`@scope` 所在规范（css-conditional-4、css-cascade-6）的节号未打开核对。
- selectors-5 中 `:local-link`/`:target-within`/`:current` 等是否在 Blink 实现（只看了 CheckPseudoClass 的 case 列表，未见 `kPseudoLocalLink`）。
- Blink SelectorQuery（querySelector 快速路径）的具体文件与行号未打开。
- `ruleIndex` 以规则而非 selector 为粒度对真实站点的额外匹配成本未测量。
