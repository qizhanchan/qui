# 模块 1 审计：CSS 语法、层叠与计算值（htmlcss）

审计对象：`/opt/go_work/src/github.com/qizhanchan/qui/htmlcss`（下文路径相对 qui 仓库根，Blink 路径相对 `third_party/blink/renderer/`，规范路径相对 `/opt/cpp_work/specs/csswg-drafts/`）。
所有结论都来自读代码，没有新增测试。我只运行过现有测试 `go test -run 'TestDOMStyle$|TestVarCyclesAreInvalid|TestSpacedImportant|TestLayeredAuthorBeatsUA|TestDOMLayout$' ./htmlcss/`，结果全部通过（ok 0.967s）。标注“代码推断”的行为只做过静态追踪，没有实际执行。

Blink 文件许可证（打开文件头核对过）：
- BSD（Chromium Authors 或 Google/Apple BSD 文本）：`core/css/parser/css_tokenizer.cc`、`css_parser_impl.cc`、`css_property_parser.cc`、`css_selector_parser.cc`、`css_supports_parser.cc`、`css_variable_parser.cc`、`core/css/properties/css_parsing_utils.cc`、`properties/shorthands/shorthands_custom.cc`、`core/css/resolver/style_cascade.cc`、`cascade_map.cc`、`cascade_priority.h`、`cascade_origin.h`、`cascade_expansion.cc`、`style_builder.cc`、`style_builder_converter.cc`、`core/css/cascade_layer_map.cc`、`css_length_resolver.cc`、`css_to_length_conversion_data.cc`、`css_math_expression_node.cc`、`css_variable_data.cc`、`property_registration.cc`、`media_query_evaluator.cc`、`css_properties.json5`。
- LGPL（WebKit 血统）：`core/css/css_primitive_value.cc`、`core/css/style_engine.cc`、`core/css/resolver/style_resolver.cc`、`platform/geometry/length.h`。这几个文件只能借鉴设计，不能逐行翻译。

---

## 1. 现状概述

**整条流水线都在处理字符串，没有 token，也没有类型化的值。**

1. **样式表解析**。入口是 `ParseCSS` / `parseCSSIn`（`htmlcss/css.go:307-337`），先 `stripComments`（`css.go:1999-2034`），再交给手写的字符扫描器 `cssParseCtx.parseBlock`（`css.go:367-412`）：
   - 用 `readSelector` 扫到 `{`（`css.go:2091-2112`），用 `readBalancedBlock` 配对括号（`css.go:862-883`）。
   - 语句型 at-rule 靠 `strings.IndexByte(rest, ';')` 识别（`css.go:378-397`）。
   - 块型 at-rule 交给 `atRule`（`css.go:416-477`）：
     - `@media` / `@supports` 在解析期求值，不匹配就整块丢弃（`css.go:423-430`）；
     - `@container` 把条件挂到 `Rule.Containers` 上（`css.go:431-437`）；
     - `@layer` 按首次出现分配一个扁平 rank（`css.go:349-365`、`438-439`）；
     - `@scope` 和 `@starting-style` 整块丢弃（`css.go:440-441`）；
     - `@font-face` 只收集描述符（`css.go:442-443`）；
     - `@property` 写入 `Stylesheet.Properties`（`css.go:444-466`）；
     - `@keyframes` 交给 `parseKeyframes`（`css.go:467-473`）；
     - 其余一律跳过（`css.go:474-476`）。
   - 嵌套规则用 `splitNestedBody` 把声明和嵌套规则分开（`css.go:542-584`），再由 `nestSelectors` 把 `&` 做**文本替换**（`css.go:520-537`）。
2. **声明**。`Declaration` 只是 `{Property, Value string, Important bool}`（`css.go:11-15`）。`parseDeclarationsIn`（`css.go:1432-1470`）的处理：
   - 按顶层 `;` 切分（`css.go:1473-1500`），属性名转小写；
   - `!important` 用尾部字符串匹配识别（`css.go:1451-1457`）；
   - **在解析期**用正则把 vw/vh/vmin/vmax 改写成 px（`css.go:1460`，`viewport_units.go:55-83`），把 `light-dark()` 改写成其中的 light 分支（`css.go:1461-1463`）；
   - **不对值做任何语法校验**，未知属性也照收不误。
3. **层叠**。`mergedDeclsRest`（`compute.go:772-959`）：
   - tier 0：按 tag 查的 UA 声明、`[hidden]`、框架 CSS、表现属性提示（`compute.go:796-858`）；
   - tier 1：候选作者规则，按最优匹配选择器的特异性入列（`compute.go:860-887`）；
   - tier 2：每次级联都重新解析一遍 inline `style`（`compute.go:889-894`）；
   - 稳定排序键为 `cascadeKey = tier(+10 if important) | layer | specificity`（`compute.go:967-979`）；shadow 上下文另用 `compareCascade` 比较（`compute.go:2875-2894`）；
   - 折叠成 `map[string]string`：**最后一条声明就是胜者**，简写靠 `shorthandLonghands` 驱逐它之前的长写（`compute.go:918-925`，`shorthand.go:111-152`），逻辑属性靠 `mergeLogicalBox` 在折叠时映射成物理属性（`shorthand.go:335-`）；
   - 文档级 `@property` 注册的属性在这里补初始值（`compute.go:926-953`）。
4. **计算值**。`interpret`（`compute.go:985-1720`）按以下顺序处理：
   1. 构建自定义属性表并做 `var()` 字符串替换（`compute.go:993-994`，`vars.go:31-176`）；
   2. 用正则改写 cq* 单位（`compute.go:995`，`container_queries.go:206-270`）；
   3. 改写 font-size 里的 rem（`compute.go:999-1001`）；
   4. 处理 CSS 全局关键字（`extend.go:428-484`）；
   5. 展开少数几个简写（`shorthand.go:13-48`）；
   6. 硬编码复制约 35 个“继承”字段（`compute.go:1018-1069`）；
   7. 改写其余属性的 rem（`compute.go:1195-`）；
   8. 用正则改写 ch/ex/ic/cap（`font_units.go:17-64`）；
   9. 逐属性解析字符串，结果写入 `ComputedStyle`。`ComputedStyle` 是一个由 px 浮点、布尔 Has* 标志和 `raw map[string]string` 混合而成的结构（`compute.go:19-336`）。
   - 长度解析器 `parseLength` 只认 px/rem/em/pt/%，无单位数字当 px（`values.go:341-388`）；calc 求值器不做类型检查（`values.go:574-745`）。
5. **应用**。`applyCommonStyle` 把 `ComputedStyle` 写进 `qui.Style`（`apply.go:540-652`）。`qui.Style` 采用“0 表示未设置”约定（`style.go:20-28`、`66-70`）。
6. **视口与环境**。`SetViewport` 会**重新解析整张样式表**再全量 restyle（`engine_live.go:220-235`）。`webCompat` 是进程级全局开关（`ua.go:155-168`），切换约 72 处分支。
7. **宿主 q-browser**：
   - `@import` 由正则拼接进样式文本（`q-browser/internal/doc/css.go:21`、`58-80`）；
   - JS 的 `CSS.supports()` 恒返回 false（`q-browser/internal/js/prelude.js:159`）；
   - `CSS.registerProperty` 是空函数（`q-browser/internal/js/prelude_web.js:1072`）。

**COVERAGE.md 中已过时或不准确的条目**（我核对过）：

| 原条目 | 实际情况 |
|---|---|
| “**No** vw/vh/ch”（`htmlcss/COVERAGE.md:195`） | 已经支持，见 `viewport_units.go`、`font_units.go` |
| `@media` “Not responsive” | `SetViewport` 会重解析，见 `engine_live.go:217-235` |
| `@supports` ❌ | 已实现，只是几乎恒为真，见 `media.go:380-399` |
| “important across layers ✅” | important 时层序没有反转，代码注释里自己承认了，见 `compute.go:972-974` |
| font 简写 “Not reset by the font shorthand” | 恰好违反 css-fonts-4 #font-prop：font-feature-settings 和 font-variant-ligatures 属于 Reset Implicitly，见 `css-fonts-4/Overview.bs:1913-1931` |

---

## 2. 差距表

图例：现状一栏写 完整 / 部分 / 缺失 / 有偏差；影响分 高 / 中 / 低；改动量分 S / M / L。

### 2.A 语法（css-syntax-3、css-nesting-1）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| tokenizer（token 流） | css-syntax-3 § tokenization（#consume-token） | **缺失**。全程按字符扫描，各处各自识别字符串和括号：`css.go:367-412`、`2091-2112`、`1473-1500`、`862-883`；单位处理靠正则 `values.go:320`、`viewport_units.go:53`、`font_units.go:17`、`container_queries.go:206` | `parser/css_tokenizer.cc:130` NextToken（BSD） | 高 | L |
| 注释 | css-syntax-3 § consume-comment | 完整。字符串和转义内的 `/*` 已正确处理（`css.go:1999-2034`） | `css_tokenizer.cc:547`（BSD） | 低 | — |
| 顶层 CDO/CDC（`<!--` `-->`） | css-syntax-3 § consume-stylesheet-contents（L2659-2662） | **缺失**。`readSelector` 会把 `<!--` 吞进下一条规则的选择器，导致该规则失效（`css.go:2091-2112`） | `css_tokenizer.cc:97`、`199`；`css_parser_impl.cc:753` ConsumeRuleList（BSD） | 低 | S |
| 属性名 / 关键字 / 单位中的转义 | css-syntax-3 § consume-escaped-code-point | **部分**。选择器和 content 字符串会解转义（`css.go:1148`、`compute.go:600`）；属性名只做 ToLower，值不解转义（`css.go:1442-1447`） | `css_tokenizer.cc:594` ConsumeName、`689` ConsumeEscape（BSD） | 低 | S |
| bad-string（字符串遇换行） | css-syntax-3 § consume-string-token | **有偏差**。`stringEnd` 一直扫到 EOF 或配对引号（`css.go:2037-2050`），不产生 bad-string，所在声明也不会因此失效 | `css_tokenizer.cc:393-420`（BSD） | 低 | S |
| 数字语法（指数、`+.5`） | css-syntax-3 § consume-number | **部分**。rem 正则支持指数（`values.go:320`），vw/ch 正则不支持（`viewport_units.go:53`、`font_units.go:17`）；calc 的 token 在 `+`/`-` 处断开，`1e-3px` 会解析失败（`values.go:722-727`）；`strconv.ParseFloat` 会接受 `inf`/`nan`（`values.go:798-804`） | `css_tokenizer.cc:303` ConsumeNumber（BSD） | 低 | S |
| **无效声明在解析期丢弃** | css-syntax-3 § consume-declaration（L3068-）；css-conditional-3 § support-definition（L674-697） | **缺失**。值不校验，未知属性照收（`css.go:1432-1470`）。级联只按字符串取胜（`compute.go:918-924`），胜出值在 `interpret` 里解析失败时，结果回落到继承值或初始值，而不是回落到更早的有效声明。例：`color:red; color:bogus` 得到继承色（`compute.go:1196-1202`）。加上简写驱逐，`margin-left:5px; margin:bogus` 会把 5px 也丢掉（`compute.go:920-922`） | `css_parser_impl.cc:3429-3555` ConsumeDeclaration（只追加解析成功的值）；`css_property_parser.cc:134-266` ParseValueStart（BSD） | 高 | L |
| `!important` | css-syntax-3 § consume-declaration；css-cascade-5 § importance | 基本完整，`! important` 和大小写都处理了（`css.go:1451-1457`）。`@keyframes` 里带 `!important` 的声明没有按规范忽略（`anim.go:47-49`） | `css_parsing_utils.cc:10328` MaybeConsumeImportant（BSD） | 低 | S |
| 声明块错误恢复 / `{}` 块 | css-syntax-3 § consume-block-contents（L2911-） | **有偏差**。`splitDeclChunks` 不追踪 `{}`（`css.go:1473-1500`）；非自定义属性的值里出现 `{` 会被当成嵌套规则（`css.go:542-584`）；自定义属性值里的 `{a;b}` 会被拆坏 | `css_parser_impl.cc:3158-3290` ConsumeBlockContents（BSD） | 低 | M |
| 语句型 at-rule 的结束判定 | css-syntax-3 § consume-at-rule | **有偏差**。`IndexByte(';')` 不跳过字符串（`css.go:378-397`）。`@import url("a;b")` 这种写法会吞掉下一条规则的选择器（实际 `@import` 大多已被 q-browser 预先拼接掉） | `css_parser_impl.cc:802` ConsumeEndOfPreludeForAtRuleWithoutBlock（BSD） | 低 | S |
| 选择器列表中有一项无效时整条规则失效 | css-syntax-3 § style-rules（L3716-） | **有偏差**。`parseSelectorList` 只丢掉解析失败的那一项（`css.go:914-925`）；未知伪类被当作永不匹配，其余项照常生效（`css.go:1372-1375`）。与模块 2 重叠 | `parser/css_selector_parser.cc:293-315` ConsumeComplexSelectorList（任一项失败即返回空，BSD） | 低 | M |
| 嵌套：`&` 的语义 | css-nesting-1 § nest-selector（L947-）：`&` 等价于 `:is(父选择器)` | **有偏差**。`&` 做文本替换，父选择器列表逐个展开（`css.go:520-537`），因此特异性取的是各自父选择器而不是 `:is()` 的最大值 | `core/css/css_selector.cc:275-280`（kPseudoParent 取 MaximumSpecificity）；`css_selector_parser.cc:486`（BSD） | 中 | M |
| 嵌套：规则之后的声明（CSSNestedDeclarations） | css-nesting-1 § nested-declarations（L1180-） | **有偏差**。所有声明都并入父规则，排在嵌套规则之前（`css.go:542-584`，`492-516`） | `css_parser_impl.cc:1328` EmitDeclarationsRuleIfNeeded（BSD） | 低 | S |
| 嵌套的条件规则 | css-nesting-1 § conditionals | 完整（`css.go:482-489`） | `css_parser_impl.cc:3382` ConsumeNestedRule | 低 | — |
| 大小写不敏感 | css-syntax-3 § syntax-description | 部分。属性名和 at-rule 名已转小写（`css.go:1442-1446`、`422`）；`colorInherited` 精确比较 `"inherit"`，`COLOR: INHERIT` 会漏判（`compute.go:1003-1004`） | — | 低 | S |

### 2.B at-rule

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `@media` | css-conditional-3 § at-media；mediaqueries-4 § mq-syntax、§ error-handling（L1030-） | **部分**。解析期求值，视口变化就整表重解析（`engine_live.go:220-235`）。特性多为写死的桌面答案，`prefers-color-scheme` 恒为 light（`media.go:150-226`）。没有三值逻辑，`not (unknown)` 会得到 true（`media.go:84-118`）。em 按 16px 计（`media.go:321-339`，正确） | `media_query_evaluator.cc:152-203` KleeneValue Eval（BSD）；`style_engine.cc:515-627` MediaQueryAffectingValueChanged（LGPL） | 中 | M |
| `@supports` | css-conditional-3 § at-supports、§ support-definition | **有偏差**。除少数其他引擎前缀外，声明测试一律为真（`media.go:380-399`），违反“不支持就不得声称支持”。JS 的 `CSS.supports` 却恒为 false（`q-browser/internal/js/prelude.js:159`），两边互相矛盾 | `parser/css_supports_parser.cc:267` ConsumeSupportsDecl（真正走属性解析器，BSD） | 中 | S（有校验器后） |
| `@layer`（block、statement、匿名） | css-cascade-5 § layering、§ layer-ordering、§ at-layer | **部分**，具体问题：<br>① 嵌套层名没有加父前缀：`@layer a{@layer b{}}` 中的 b 与顶层的 b 被当成同一层（`css.go:438-439`）；<br>② `a.b` 被当作扁平名，rank 排在 a 之后，于是子层压过了父层的直接规则，而规范是父层直接规则胜出；<br>③ important 时层序不反转（`compute.go:972-978`）；<br>④ 层名列表本身不校验 | `cascade_layer_map.cc:40-47` ComputeLayerOrder（后序：子层在前，父层在后）；`resolver/cascade_priority.h:45-51` EncodeLayerOrder（important 时取反）；`css_parser_impl.cc:2259` ConsumeLayerRule（BSD） | 中 | M |
| `@import`（含 `layer()`、`supports()`、media） | css-cascade-5 § at-import、§ conditional-import | **部分，放在引擎外**。q-browser 用正则拼接（`internal/doc/css.go:21`、`58-80`）：<br>① `@import url(x) layer(base);` 会被包成 `@media layer(base){…}`，htmlcss 把它当成未知媒体类型，**整张被导入的表被丢弃**（`internal/doc/css.go:68-74` 加 `media.go:66-77`）；<br>② `supports()` 没有处理；<br>③ 不检查 `@import` 必须位于表头；<br>④ 正则会匹配注释和字符串里的文本 | `css_parser_impl.cc:1094-1212` ConsumeImportRule（BSD） | 中 | M |
| `@container` | css-conditional-5 § container-rule、§ size-container、§ style-container | **部分**。尺寸查询按最近的同名容器的 `containerWidth` 求值（`container_queries.go:26-58`）；height 类查询用的是视口高（`media.go:401-410`）；`style()` 和 `scroll-state()` 缺失 | `css_parser_impl.cc:2215` ConsumeContainerRule（BSD） | 中 | M |
| `@font-face` | css-fonts-4 § font-face-rule | 部分。只收集描述符交给宿主，不做校验（`css.go:442-443`） | `css_parser_impl.cc:1523`（BSD） | 低 | S |
| `@keyframes` | css-animations-1 | 部分。能解析，同名后者覆盖前者；`!important` 没有剔除（`anim.go:31-60`）。动画语义属于其他模块 | `css_parser_impl.cc:1559`（BSD） | 中 | S |
| `@property` | css-properties-values-api-1（**本地 specs 无此文件，未核实**）；css-variables-2 § variable-units 有引用 | **部分**：<br>① syntax 只检查非空，initial-value 既不按 syntax 解析也不检查是否计算独立（`css.go:444-466`）；<br>② 没有类型化的计算值，`<length>` 的 em 会以字符串形式继承；<br>③ 不能插值；<br>④ 另有一个进程级 Go 注册表 `RegisterProperty`（`extend.go:72-112`），两套注册并存；<br>⑤ `CSS.registerProperty` 在 q-browser 里是空函数（`prelude_web.js:1072`） | `property_registration.cc:111-180` ConvertInitial / MaybeCreateForDeclaredProperty；`css_parser_impl.cc:1891`（BSD） | 中 | L |
| `@scope` | css-cascade-6 § scoped-styles（L451-） | **缺失**，整块丢弃（`css.go:440-441`） | `css_parser_impl.cc:2142` ConsumeScopeRule（BSD） | 中 | M |
| `@starting-style` | css-transitions-2 | 被丢弃。没有过渡起点语义时这样处理是等价的（`css.go:440-441`） | `css_parser_impl.cc:1491` | 低 | — |
| `@namespace` | css-namespaces-3 § declaration | **缺失**。语句被跳过，`ns\|E` 选择器不支持（`css.go:375-397`） | `css_parser_impl.cc:1213`（BSD） | 低 | S |
| `@page` | css-page-3 | 缺失。屏幕渲染可以忽略（`css.go:474-476`） | `css_parser_impl.cc:1850` | 低 | — |
| `@counter-style` | css-counter-styles-3 § the-counter-style-rule | **缺失**（`css.go:474-476` 的注释） | `css_parser_impl.cc:2057`（BSD） | 低 | M |
| `@charset` | css-syntax-3 § charset-rule | 完整，作为语句跳过（`css.go:378-397`） | — | — | — |
| `@font-feature-values`、`@font-palette-values`、`@position-try`、`@view-transition`、`@function` | 各自模块 | 缺失（`css.go:474-476`） | `css_parser_impl.cc:1742`、`2096`、`2355`、`2183`、`2423` | 低 | M |

### 2.C 层叠（css-cascade-5、css-cascade-6）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| origin 与 importance 的排序 | css-cascade-5 § cascade-sort（L951-990）、§ importance（L1137-1175） | **有偏差**。`tier+10`（`compute.go:967-971`）使作者 important（11）高于 UA important（10），规范要求 UA important 最高。例：UA 的 `input[type=hidden]{display:none !important}`（`compute.go:801-806`）会被作者的 `display:block !important` 盖掉。没有 user origin（合理） | `resolver/cascade_priority.h:21-27` EncodeOriginImportance（important 时位取反）；`resolver/cascade_origin.h:17-35`（BSD） | 低 | S |
| 动画 / 过渡 origin | css-cascade-5 § cascade-sort（Transition > important… > Animation） | **有偏差**。动画和过渡不进入级联，只在绘制时覆盖 opacity、transform、background-color（`anim.go:14-24`），因此作者 `!important` 压不住动画 | `cascade_origin.h:25-35`（kAnimation / kTransition）；`style_cascade.cc:880-921` ApplyInterpolations（BSD） | 中 | L |
| 上下文（shadow 树） | css-cascade-5 § cascade-context | 完整：normal 时外层胜，important 时内层胜（`compute.go:2875-2894`） | `cascade_priority.h:33-39` EncodeTreeOrder | — | — |
| 元素附着样式（inline） | css-cascade-5 § style-attr | 完整，tier 2（`compute.go:889-894`） | `cascade_priority.h:86` kIsInlineStyleOffset | — | — |
| 层（layer） | 同 2.B `@layer` 行 | 部分 | 同上 | 中 | M |
| 特异性 | selectors-4（模块 2）；css-cascade-5 § cascade-sort | 部分。每个分量截断到 99（`compute.go:976`）；取最优匹配选择器（`compute.go:870-880`）是对的；嵌套 `&` 的问题见 2.A | `cascade_priority.h:66-73` 注释（rule_index 已隐含特异性和顺序） | 低 | S |
| 出现顺序 | css-cascade-5 § cascade-sort | 完整。候选规则已排序（`css.go:2370-2378`），排序是稳定排序（`compute.go:898-900`） | 同上 | — | — |
| 表现属性提示 | css-cascade-5 § preshint（L1742-） | 基本完整：tier 0、排在 UA 之后（`compute.go:854-857`） | `cascade_origin.h:20` kAuthorPresentationalHint | 低 | — |
| 逻辑属性与物理属性同组竞争 | css-logical-1（未打开）；css-cascade-5 § cascade-sort | 部分。折叠时由 `mergeLogicalBox` 按出现顺序映射（`shorthand.go:335-`，`compute.go:918-924`），只支持 horizontal-tb | `style_cascade.cc:640-683` ApplyCascadeAffecting（direction / writing-mode 先算，必要时重新收集，BSD） | 低 | S |

### 2.D CSS 全局关键字与 `all`

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `initial` | css-cascade-5 § initial（L1841-） | **有偏差**。不在 `builtinInitial`（`extend.go:410-419`，20 项）里的属性，`initial` 会被**删除**（`extend.go:476-481`）。对于 interpret 会复制父值的继承属性（text-shadow、cursor、direction、accent-color、pointer-events、scrollbar-color、overflow-wrap/word-break、hyphens、text-underline-offset 等，`compute.go:1018-1069`），删除就等于 **inherit**（代码推断） | `resolver/style_builder.cc:104-133`（Longhand::ApplyInitial，BSD） | 中 | M |
| `inherit` | css-cascade-5 § inherit（L1851-） | **部分**。非继承属性复制的是父元素 `raw` 里的**指定值字符串**（`extend.go:459-475`），em 等相对单位会在子元素上按子元素字号重新计算。例：`padding: inherit` 与父元素 `padding:2em` 字号不同（代码推断）。父元素的 display 若来自 `defaultDisplay`（不在 raw 里），`display: inherit` 会拿到 `inline` | `style_builder.cc:129-130` ApplyInherit（复制父元素的计算值） | 中 | M |
| `unset` | css-cascade-5 § inherit-initial（L1861-） | **有偏差**。是否继承取决于手写的 `inheritedBuiltins`（23 项，`extend.go:395-404`），这份表与 interpret 实际复制的约 35 个字段、以及 Blink 的 144 个继承属性都不一致 | `style_builder.cc:114-125` IsInheritedForUnset | 中 | M |
| **`revert`** | css-cascade-5 § default（L1876-） | **有偏差**，被当作 `unset`（`extend.go:452-457`、`compute.go:944`、`vars.go` 未处理）。`display: revert` 会变成 `inline`，而不是 UA 的 `block`。常见的 “The New CSS Reset” 写法 `*:where(...){all:unset; display:revert}` 在 qui 里只有 display 生效（因为 `all` 缺失），于是**所有块元素都变成内联**（代码推断） | `style_cascade.cc:1532-1556` ResolveRevert、`166` TargetOriginForRevert（BSD） | 高 | M |
| `revert-layer` | css-cascade-5 § revert-layer（L1914-） | **缺失**。`cssWideKeyword` 不认识它（`extend.go:386-392`），会作为字面值进入 interpret，比如 `cs.Display="revert-layer"` | `style_cascade.cc:1558-1566`；`resolver/cascade_map.cc:78` FindRevertLayer（BSD） | 中 | M |
| `revert-rule` | css-cascade-5 § revert-rule-keyword（L1973-） | 缺失 | `style_cascade.cc:1568-1576` | 低 | M |
| **`all` 简写** | css-cascade-5 § all-shorthand（L444-） | **缺失**，没有任何处理（全库 grep 不到 `m["all"]`，`shorthandLonghands` 里也没有）。`all: unset` 是按钮重置的常见写法 | `resolver/cascade_expansion.cc:66-76` IsInAllExpansion（BSD）；`css_properties.json5` 的 `affected_by_all` 字段（L154-160） | 高 | M |
| var() 替换后得到全局关键字 | css-variables-1 § using-variables | 基本完整：`resolveMapVars` 在 `resolveCSSWideKeywords` 之前执行（`compute.go:994-1005`） | `style_cascade.cc:1395-1405` | — | — |
| 全局关键字与其他 token 混用视为无效 | css-cascade-5 § defaulting-keywords | 完整（`extend.go:436-446`） | `css_property_parser.cc:112` | — | — |

### 2.E 简写

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 简写在解析期展开成长写 | css-cascade-5 § shorthand（L318-） | **有偏差**。简写以字符串形式一直留到 interpret，再靠三样东西维持“谁覆盖谁”：<br>① `shorthandLonghands` 驱逐表（`shorthand.go:111-152`）；<br>② interpret 优先读长写；<br>③ `setIfAbsent`（`shorthand.go:154-161`）。<br>`expandShorthands` 只处理 font、flex、flex-flow、inset、grid-template、grid（`shorthand.go:13-48`），其余简写由各属性在 interpret 中自己读 | `css_property_parser.cc:172-196`（ParseShorthand 展开成长写）；`style_builder.cc:100-102`（DCHECK 简写不会进入 builder） | 高 | L |
| 驱逐表的覆盖面 | 同上 | **缺项**。`shorthand.go:111-150` 没有 transition、animation、place-*、grid-area/row/column、columns、column-rule、border-image、mask、font-variant、text-emphasis、scroll-margin/padding、overscroll-behavior、container、border-block/inline 等。结果是“先写长写、后写简写”时，长写不会被覆盖 | 同上 | 中 | M |
| `font` 简写 | css-fonts-4 § font-prop（L1828-1950） | **部分**：<br>① 裸数字的 bug 已修（`shorthand.go:185-187`）；<br>② 缺 family 也照样接受，规范要求必须有 family；<br>③ 不支持系统字体关键字（caption、menu…）；<br>④ 不重置 Reset Implicitly 组，即 font-feature-settings、font-variant-*、font-kerning 等（`shorthand.go:115-116`）；<br>⑤ **font 简写里的 rem 不按根字号解析**：font-size 的 rem 改写（`compute.go:999-1001`）发生在 `expandShorthands`（`compute.go:1006`）之前，之后的 rem 循环又跳过 font-size（`compute.go:1195`），最终落到 `parseLength` 的 `rem×16`（`values.go:363-366`）。`html{font-size:62.5%} body{font:1.6rem/1.5 sans-serif}` 会得到 25.6px，而 Chrome 是 16px（代码推断） | `properties/shorthands/shorthands_custom.cc:3205-3238` ConsumeSystemFont / ConsumeFont，`3324-3332` 重置 font-kerning 和 font-feature-settings（BSD） | 高 | S |
| `flex`、`flex-flow`、`inset` | css-flexbox-1；css-position-3 | 基本完整（`shorthand.go:19-38`、`238-307`） | — | 低 | — |
| `border` 系列 | css-backgrounds-3 | **有偏差**。存在两套语义：非 webCompat 时 `border` 缺宽度默认 1px，style 默认 solid（`compute.go:1967`、`1983-1985`）；规范是 medium 和 none。webCompat 走 `parseWebBorder` | — | 中 | M |
| 简写中的 var()（pending-substitution） | css-variables-1 § using-variables | 基本完整。替换发生在展开之前（`compute.go:994`）；替换失败时整个简写被丢弃，被它驱逐的更早长写也一并丢失，结果等价于 unset，符合规范 | `style_cascade.cc:1452` ResolvePendingSubstitution；`css_property_parser.cc:250-258` | 低 | — |
| 逻辑简写（margin-inline、inset-block…） | css-logical-1（未打开） | 部分，只支持 horizontal-tb（`shorthand.go:335-`） | `properties/css_direction_aware_resolver.cc`（只看了文件名，**未核实**） | 低 | S |

### 2.F 自定义属性与 var()（css-variables-1/2、css-values-5、css-env-1）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 声明与继承 | css-variables-1 § defining-variables | 完整。会共享父表，属于正确的优化（`vars.go:31-68`、`226-`） | `style_cascade.cc:1357-1412` ResolveCustomProperty | — | — |
| guaranteed-invalid 与 `initial` | css-variables-1 § guaranteed-invalid（L484-） | 部分。`initial` 和 `inherit`/`unset` 已处理（`vars.go:52-58`）；`revert`、`revert-layer` 在自定义属性上被当成字面值 | `style_cascade.cc:2572-2600` GetInitial/Inherited/KeywordVariableData | 低 | S |
| 循环检测 | css-variables-1 § defining-variables | 完整（`vars.go:108-131`）。注册属性里 em/lh 与 font-size、line-height 之间的循环没有检测（同时缺少注册属性类型） | `style_cascade.cc:1374-1383`（font-size / line-height 依赖环） | 低 | S |
| fallback | css-variables-1 § using-variables | 完整，包括空 fallback（`vars.go:148-158`） | `style_cascade.cc:1745-1833` ResolveVarInto | — | — |
| 计算值时无效（IACVT） | css-variables-1 § using-variables（L493） | 部分。无法解析的 var() 会让属性被删除，等价于 unset，正确（`vars.go:78-95`）。替换后值的语法不合法时，各属性各自解析失败，后果同 2.A“无效声明”那一行，例如 `display: var(--x)`、`--x: foo` 会让 `cs.Display="foo"` | `style_cascade.cc:1414-1450`（重新 Parse，失败即 CSSUnsetValue） | 中 | M（随校验器一起做） |
| token 级替换 | css-variables-1 § using-variables | **有偏差**。纯字符串替换：`var(` 大小写敏感；字符串里的 `var(` 也会被替换；没有 token 边界（`vars.go:136-176`） | `style_cascade.cc:1668-1833` ResolveTokensInto / ResolveVarInto | 低 | S |
| 注册属性（类型、计算值、插值） | css-properties-values-api-1（**本地无，未核实**） | 部分，见 2.B `@property` 行（`compute.go:926-953`，`extend.go:120-160`） | `property_registration.cc`；`style_cascade.cc:2197` FindVariableType | 中 | L |
| `env()` | css-env-1 § env-function（L299-）、§ safe-area-insets（L88-） | **缺失**，htmlcss 里 grep 不到 `env(`。`padding-bottom: max(16px, env(safe-area-inset-bottom))` 会因 `parseMinMaxClamp` 失败而**整条声明失效**；带 fallback 的写法同样失效 | `style_cascade.cc:2356-2395` ResolveEnvInto（BSD） | 中 | S |
| `attr()`（typed） | css-values-5 § attr-notation（L1971-） | 部分，只在 `content` 中可用（`compute.go:680-690`） | `style_cascade.cc:2397` ResolveAttrInto | 低 | M |
| `if()`、`inherit()`、`@function`、变量单位 | css-values-5 § if-notation、§ inherit-notation；css-variables-2 § variable-units（L783-） | 缺失 | `style_cascade.cc:2929`、`1834`、`1866` | 低 | M |

### 2.G 长度单位（css-values-4 § lengths，css-conditional-5 § container-lengths）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| px、em、rem、pt、% | css-values-4 § absolute-lengths、§ font-relative-lengths | 完整（`values.go:341-388`） | `css_length_resolver.cc:156-310` ZoomedComputedPixels（BSD） | — | — |
| cm、mm、Q、in、pc | css-values-4 § absolute-lengths（L2429-） | **缺失**，`parseLength` 里没有对应分支（`values.go:363-386`），声明失效 | `css_length_resolver.cc:164-181` | 低 | S |
| 无单位非零长度 | css-values-4 § deprecated-quirky-length（L5677-） | **有偏差**。一律当作 px（`values.go:383-385`）；标准模式下本应无效。与“无效声明不丢弃”叠加后：`width:200px; width:100` 在 Chrome 是 200，在 qui 是 100 | `css_parsing_utils.cc:1286-1292` ShouldAcceptUnitlessLength（只接受 0 或 quirks） | 中 | S |
| ex、ch、ic、cap | css-values-4 § font-relative-lengths（L1875-） | **部分**：<br>① 用正则改写（`font_units.go:17-64`），ic≈1em、cap≈1.4ex 都是近似；<br>② **font-size 里不支持**，因为改写时跳过了 font-size（`compute.go` 的 rem/ch 循环条件 `k == "font-size"`），而规范要求按父元素字体计算；<br>③ 字符串和 url 里的文本也会被改写 | `css_to_length_conversion_data.cc:95-189`（FontSizes::Ex/Ch/Ic/Cap，BSD） | 中 | S |
| rex、rch、ric、rcap、lh、rlh | css-values-4 § font-relative-lengths | **缺失** | `css_length_resolver.cc:281-310`；`css_to_length_conversion_data.cc:442-460`（LineHeight / RootLineHeight） | 中 | M |
| vw、vh、vi、vb、vmin、vmax 及 s/l/d 变体 | css-values-4 § viewport-relative-lengths（L2147-） | **部分**：<br>① **解析期**做文本替换（`css.go:1460`，`viewport_units.go:53-83`），s/l/d 三种变体一视同仁（桌面上可以接受）；<br>② vi/vb 不随 writing-mode 变化；<br>③ **字符串和 url 里的文本也被改写**，例如 `url(/img/10vw.png)` 会坏掉（`viewport_units.go:53`）；<br>④ 视口一变就整表重解析（`engine_live.go:220-235`）；<br>⑤ 不扣除滚动条 | `css_to_length_conversion_data.cc:224` ViewportSize；`style_cascade.cc:685-722` ApplyViewportUnitAffecting（扣除滚动条） | 中 | M |
| cqw、cqh、cqi、cqb、cqmin、cqmax | css-conditional-5 § container-lengths（L1915-） | 部分。cqh/cqb 回落到视口高；只跟踪 inline-size 容器（`container_queries.go:234-270`） | `css_to_length_conversion_data.cc:538-560` | 低 | S |
| 带引号或 url 的值里的 rem | css-values-4 § font-relative-lengths | **有偏差**。`resolveRemUnits` 遇到引号或 `url(` 就整值跳过（`values.go:324-327`），后面落到 `rem×16`（`values.go:363-366`）。例：`background: url(a.png) 0 0/2rem` 在 html 字号不是 16px 时尺寸错误 | 同 `css_length_resolver.cc:284` | 中 | S |

### 2.H 数学函数与类型（css-values-4 § math，css-values-5）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `calc()` 四则运算与类型检查 | css-values-4 § calc-func（L3181-）、§ calc-type-checking（L4485-） | **部分**：<br>① 没有类型系统（`values.go:574-745`），`calc(2 + 3px)`、`calc(1px*2px)` 都被接受，数字也当 px；<br>② 二元 `+`/`-` 不要求两侧有空白（`values.go:618-644`）；<br>③ 只能求出长度 | `css_math_expression_node.cc:78` UnitCategory、`343-395` CSSMathType::Category（BSD） | 中 | M |
| 除以零、∞、NaN | css-values-4 § calc-ieee（L4720-）、§ calc-range（L5215-） | **有偏差**。除以 0 直接判定为解析失败（`values.go:666-670`），规范要求得到 ∞ 再钳位 | `css_math_expression_node.cc`（**未逐行核实**） | 低 | S |
| `min()`、`max()`、`clamp()` | css-values-4 § comp-func（L3309-） | 基本完整（`values.go:487-546`）。含 % 的非线性表达式只有 width/height 会延迟到布局计算（`compute.go:1594-1611`，`el.go:2820-2828`），其余属性按 0 基准算 | `css_math_expression_node.cc:4351-4353` | 中 | M |
| `round()`、`mod()`、`rem()` | css-values-4 § round-func（L3426-） | round 部分支持，只限长度（`values.go:390-427`）；mod、rem **缺失** | `css_math_expression_node.cc:4366-4368` | 低 | S |
| abs、sign、sin…atan2、pow、sqrt、hypot、log、exp | css-values-4 § sign-funcs、§ trig-funcs、§ exponent-funcs | **缺失** | `css_math_expression_node.cc:1967-2190` | 低 | M |
| 常量 e、pi、infinity、NaN | css-values-4 § calc-constants（L4308-） | 缺失 | 同上 | 低 | S |
| progress()、calc-mix()、random()、sibling-index() | css-values-5 § progress、§ mixing、§ random、§ tree-counting | 缺失 | `css_math_expression_node.cc:702`（kProgress） | 低 | M |
| 非长度上下文中的数值（opacity、z-index、flex-grow、order 中的 calc 和百分比） | css-values-4 § numbers、§ percentages；css-color-4（opacity 允许 alpha 百分比） | **部分**：<br>① `opacity` 只走 `parseFloat`（`effects.go:225-231`），`opacity:50%` 和 `opacity:calc(...)` 都失效；<br>② order、z-index 用 `Atoi`（`compute.go:1708-1712`）；<br>③ line-height 的纯数字 calc 可以（`values.go:591-604`） | `css_parsing_utils.cc`（ConsumeNumber / ConsumeAlphaValue，**未逐行核实**） | 中 | S |

### 2.I 百分比、计算值与使用值

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| width/height 及 min-/max- 的百分比 | css-values-4 § percentages、§ mixed-percentages；css-cascade-5 § computed（L583-） | 部分。延迟到布局计算，`calc(%±px)` 拆成两部分（`compute.go:1592-1640`，`values.go:429-452`）。`height:0%` 会被当成 0px 的确定值，因为 `parsePercentFraction` 拒绝 ≤0 后落到 px 分支（`compute.go:2288-2299`），但在包含块高度不确定时规范要求按 auto 处理 | `style_builder_converter.cc:2074-2190`（ConvertLength / ConvertLengthSizing / ConvertLengthMaxSizing 保留百分比的 Length，BSD）；`platform/geometry/length.h:116-128`（LGPL） | 低 | S |
| **margin/padding 的百分比（相对包含块宽度）** | css-box-4（未打开）；css-values-4 § percentages | **缺失或有偏差**。`parseBox` 的 ref 传的是 0（`compute.go:1566-1567`、`2335-2337`），只有绝对定位布局会重新解析 margin%（`el.go:2833-2838`，`layout_absolute.go:41-46`）；整个仓库 grep 不到 padding 百分比字段。**padding% 恒为 0**，经典写法 `padding-top:56.25%` 的宽高比容器会塌成 0（代码推断） | 同上，Length 在布局期按 kPercent 解析 | 高 | M |
| 计算值的表示 | css-cascade-5 § computed、§ used（L583-662） | **结构性问题**。`ComputedStyle` 混合了 px 浮点、Has* 标志和 `raw` 指定值字符串（`compute.go:330-333`）；没有类型化计算值，所以 inherit、过渡、注册属性和 getComputedStyle 都只能靠重新解析字符串 | `core/style/ComputedStyle` 加 `platform/geometry/length.h`（LGPL） | 高 | L |
| line-height 继承（数字与长度） | css-inline-3 / CSS2 § line-height | 完整（`compute.go:1265-1290`） | — | — | — |
| font-size 关键字、smaller/larger、等宽字体 13px | css-fonts-4 § font-size-prop | 基本完整（`compute.go:1170-1188`）。smaller/larger 统一用 1.2 倍，不走关键字表 | `css_to_length_conversion_data.cc:84`（FontSizes） | 低 | S |

### 2.J 继承与初始值（与 Blink `css_properties.json5` 对照）

Blink 中 `inherited: true` 的属性共 144 个（用脚本解析 `css_properties.json5` 得到，含 -internal-*）。qui 有三份互不一致的“继承表”：
- `extend.go:395-404` `inheritedBuiltins`：23 项；
- `compute.go:1018-1069` 硬编码复制：约 35 个字段；
- `builtinInitial`（`extend.go:410-419`）：20 项初始值。

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 属性元数据唯一来源（是否继承、初始值、是否受 all 影响、长写列表） | css-cascade-5 § inheriting（L1800-）、§ initial-values（L1791-） | **缺失**。元数据散落在 4 张手写表和 interpret 代码里 | `css_properties.json5`：例如 text-shadow L6603、pointer-events L5379、visibility L7044、accent-color L1420、cursor L3455、word-break L8400、overflow-wrap L5015、hyphens L4095、text-underline-offset L6695、scrollbar-color L5657、direction L1480、border-collapse L2566、quotes L5485 均为 inherited | 中 | M |
| interpret 会继承、但不在 `inheritedBuiltins` 里的属性 | 同上 | 有偏差。text-shadow、pointer-events、scrollbar-color、hyphens、overflow-wrap、word-break、text-underline-offset 及 lang 被复制（`compute.go:1018-1069`）；对这些属性，`unset`/`revert` 走“initial”路径，而 `initial` 又被删除，结果成了继承（`extend.go:452-481`） | 同上 | 中 | M |
| visibility | css-display-3 § visibility | **有偏差**。`cs.Hidden` 不继承（`compute.go:1157-1164`），隐藏靠 `Draw` 整棵子树直接 return（`el.go:5866-5868`），所以子元素的 `visibility:visible` 无法显示出来（代码推断；内联折叠路径**未核实**） | `css_properties.json5:7044` | 中 | S |
| Blink 中继承、qui 未实现或未核实的属性 | — | quotes、border-collapse、border-spacing（-webkit-border-*-spacing）、caption-side、empty-cells、tab-size、font-variant-*、font-stretch、font-kerning、color-scheme、-webkit-text-fill-color、-webkit-text-stroke-*、text-rendering、orphans/widows、line-break、paint-order、caret-color 等，是否被其他文件实现、是否参与继承：**未逐一核实** | 同上 | 低 | M |
| app-region 的继承 | — | qui 让它继承（`compute.go:1056-1057`）；Blink 里 -webkit-app-region 不是 inherited。这是有意的设计偏差 | — | 低 | — |

### 2.K “0 表示未设置”清单（qui.Style 与 ComputedStyle）

| 字段 | 位置 | 冲突 | 现有补丁 | Blink 做法 |
|---|---|---|---|---|
| `qui.Style.Opacity` | `style.go:169` | 0 表示未指定，渲染时按 1 处理，因此 CSS `opacity:0` 无法表达 | `el.go:5857-5861` 走专门路径；`ComputedStyle.HasOpacity` | float 默认值为 1 |
| `qui.Style.MinWidth/MinHeight` | `style.go:77-78` | 0 表示无约束，`min-width:auto` 与 `min-width:0` 无法区分 | `FlexAutoMinWidth/Height`（`style.go:119-120`），由 raw 字符串推出（`apply.go:593-597`），且**只在 webCompat 下**生效 | Length kAuto 与 kFixed(0)（`length.h:116-128`） |
| `qui.Style.MaxWidth/MaxHeight`、`ComputedStyle.MaxWidth` | `style.go:79-80`，`compute.go:180` | 0 表示 none，显式写 0 无法表达 | `zeroMax = 1/1024`（`compute.go:2896-2903`、`1632`） | Length kNone（`length.h:128`）；`style_builder_converter.cc:2174` |
| `qui.Style.WidthPct/HeightPct` 及 Min/Max*Pct | `style.go:88-89`，`141-144` | 0 表示没有百分比，`0%` 无法表达 | 落到 px 0 分支（`compute.go:2295-2297`），于是 `height:0%` 变成确定的 0 | Length kPercent(0) |
| `qui.Style.Shrink` | `style.go:150` | 0 表示默认 1，`flex-shrink:0` 无法表达 | `FlexItem.NoShrink`（`apply.go:656-664`，注释在 `apply.go:629-632`） | 普通 float，初始值 1 |
| `qui.Style.Basis` | `style.go:151` | 0 表示未设置，且 Grow>0 时隐含 basis 0（`CLAUDE.md:179`） | `BasisAuto`、`HasFlexBasis`、`BasisPct`（`style.go:155-163`；`compute.go:1694-1706`）；已知 bug `flex:1 1 0px; width:100%` 属于这一类 | Length kAuto / kFixed / kPercent / kContent |
| `ComputedStyle.LineHeight`、`qui.Style.LineHeight` | `compute.go:62`，`style.go:63` | 0 表示 normal | 用 -1 表示显式 0（`compute.go:1279`、`1286`） | Length kFixed / kPercent，normal 单独用 -100% 表示（**未核实**具体编码） |
| `qui.Style.BorderStyle` | `style.go:457` | 零值是 Solid，而 CSS 初始值是 none | `HasBorder` 标志；webCompat 时走 `parseWebBorder`；非 webCompat 下默认 solid / 1px（`compute.go:1967-1985`） | EBorderStyle 初始值为 kNone |
| `ComputedStyle.DecorationThickness` | `compute.go:102` | 0 表示 auto，`text-decoration-thickness:0` 无法表达 | 无 | Length kAuto / kFixed（Chrome 对 0 的渲染**未核实**） |
| `ComputedStyle.RowGap/ColumnGap` | `compute.go:199` | 0 表示 normal，多列布局下 normal 应为 1em | 无（多列实现**未核实**） | std::optional<Length> |
| `ComputedStyle.Display` | `compute.go:1093-1098` | 空串表示 tag 默认值，`display: inherit/revert` 拿不到 tag 默认 | `builtinInitial` 设为 `inline` | EDisplay 是枚举，UA 默认值走级联 |
| `ComputedStyle.Corners` / `qui.Style.Corners` | `style.go:46-50` | 全零表示使用 Radius | 四角相等时折叠回 uniform（`compute.go:2228-2236`），**目前没有实际错误** | 每个角各自一个 LengthSize |
| Color 零值即透明 | `style.go:31-33` | 透明色与未设置无法区分 | `HasColor`、`HasBackground`、`HasAccentColor` 等标志 | StyleColor 含 currentcolor 标志 |

---

## 3. 结构性问题

1. **没有 tokenizer，也没有类型化的值，整个系统围绕字符串打转。**
   - qui 的做法：值以字符串形式活到 `interpret`，靠正则在 map 上逐键改写单位（rem、vw、ch、cq*），var() 做字符串替换，calc 做字符串求值。
   - 由此产生的错误：单位改写会作用到字符串和 url 里；rem 改写依赖处理顺序（font 简写的 rem bug 就是直接后果）；`1e-3px` 解析失败；`var(` 大小写敏感；calc 没有类型。
   - Blink 的设计：`css_tokenizer.cc:130` 产出 token 流，`css_property_parser.cc:134-266` 把它解析成 `CSSValue` 对象，var() 在 token 级处理（`style_cascade.cc:1668-1833`），单位到计算期才统一解析（`css_length_resolver.cc:156-310`）。字符串、url、函数都是独立的 token，单位改写不可能误伤它们。

2. **级联结果是“最后一条声明的字符串”，有效性要到 interpret 才知道。**
   - 因为解析期不校验（`css.go:1432-1470`），无效值也能赢得级联，然后在 interpret 中“消失”，后果是回落到继承值或初始值，而不是回落到上一条有效声明。
   - Blink 的设计：只有解析成功的声明才进入 `parsed_properties_`（`css_parser_impl.cc:3555`）。级联按长写维护 `CascadeMap`（`cascade_map.cc:152-249`），每个属性带优先级列表 `CascadePriorityList`（`cascade_map.cc:208`）。有了这份列表，`revert` 和 `revert-layer` 才能实现：沿着优先级列表往回找（`cascade_map.cc:78-130`，`style_cascade.cc:1532-1595`）。
   - qui 的 `map[string]string` 只保留胜者，所以 `revert` 只能退化成 `unset`。

3. **简写不在解析期展开。**
   - qui 靠三样东西拼出“简写与长写的出现顺序”：驱逐表（`shorthand.go:111-152`）、`setIfAbsent`、interpret 优先读长写。驱逐表每漏一个简写，就多一类覆盖错误；`all` 也无从实现。
   - Blink 的设计：`ParseShorthand` 直接产出长写（`css_property_parser.cc:172-196`）。含 var() 的简写展开为每个长写的 `CSSPendingSubstitutionValue`（`css_property_parser.cc:250-258`），builder 里永远见不到简写（`style_builder.cc:100-102`）。

4. **属性元数据没有唯一来源。**
   - 是否继承、初始值、长写列表、是否受 `all` 影响、`@supports` 是否支持，分别散落在 `inheritedBuiltins`、`builtinInitial`、`compute.go:1018-1069`、`shorthandLonghands`、`supportsMatches` 中，彼此不一致：initial、unset 的错误，以及 `@supports` 与 `CSS.supports` 的矛盾都由此而来。
   - Blink 的设计：用一份 `css_properties.json5`（字段有 inherited、initial、longhands、affected_by_all、priority）生成所有 `CSSProperty` 类。
   - 建议：qui 也用一张 Go 数据表（属性名、继承、初始值、长写、校验器）驱动全部逻辑。属性名和继承标志属于事实数据，抄录不涉及 LGPL 问题。

5. **依赖环境的值在解析期定死。**
   - vw/vh（`css.go:1460`）、`light-dark()`（`css.go:1461-1463`）、`@media`、`@supports` 都在解析时确定，于是视口每变一次就要整表重解析、重建规则索引（`engine_live.go:220-235`）；`color-scheme` 和 prefers-* 也无法动态响应。
   - Blink 的设计：规则集只记录媒体查询结果，环境变化时按依赖重新求值（`style_engine.cc:515-627`，LGPL）；视口单位到计算期才读 `CSSToLengthConversionData::ViewportSize`（`css_to_length_conversion_data.cc:224`），并且会先应用影响滚动条的属性（`style_cascade.cc:685-722`）。

6. **计算期没有按依赖顺序分阶段。**
   - qui 中 rem、ch、ex、cq 的改写顺序是手工排的（`compute.go:993-1001`、`1195-`、`1240-1264`）。font-size 自己的 ch/ex 不支持，font 简写的 rem 也算错。
   - Blink 的设计：先算 cascade-affecting 属性（direction、writing-mode、zoom），再算 high-priority 属性（font-*），然后 `UpdateFont`，再算 line-height 并 `UpdateLineHeight`，最后才算其余属性（`style_cascade.cc:280-317`、`640-733`）。lh、rlh、ch 这类单位因此天然可得。

7. **“0 表示未设置”的表示法（见 2.K）。**
   - 每个可能取 0 的 CSS 值都要额外加一个 Has* 标志或哨兵值（1/1024、-1、NoShrink、FlexAutoMin、BasisAuto），而且这些标志散落在 compute、apply 和根布局三层。
   - Blink 的设计：`Length` 自带类型（kAuto、kPercent、kFixed、kNone、kMinContent…，`length.h:116-128`，LGPL，只借鉴设计），由 `StyleBuilderConverter::ConvertLength*` 系列（`style_builder_converter.cc:2074-2190`）产出。

8. **`webCompat` 是进程级全局开关**（`ua.go:155-168`，约 72 处分支）。
   - 它让同一引擎存在两套 CSS 语义（border 默认值、flex 最小尺寸、未知标签的 display…），测试矩阵翻倍。它又是全局可变状态，而 RFC 0005 要求每页独立线程。
   - Blink 只有一套语义，quirks 模式按文档区分（`css_parsing_utils.cc:1286-1292` 中的 kHTMLQuirksMode）。

9. **动画和过渡不在级联中**（`anim.go:14-24`），因此 origin 排序（important 压住动画、过渡高于一切）无从实现。Blink 把插值作为 origin 合并进同一个 CascadeMap（`style_cascade.cc:522-565`、`880-921`）。

10. **两套自定义属性注册表**：文档级 `Stylesheet.Properties`（`css.go:444-466`）和进程级 `RegisterProperty`（`extend.go:72-112`），语义不同，也都不做类型化。Blink 只有一个 `PropertyRegistry`，`@property` 和 `registerProperty` 都写进去（`property_registration.cc:150-181`）。

---

## 4. WPT

路径：`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`。下表计数用 grep 得出：总数排除了 `support/`、`resources/`、`reference/` 和 `-ref.` 文件；testharness 按是否引用 `testharness.js` 统计；reftest 按 `rel=match/mismatch` 统计；“用 gCS”表示 testharness 文件里出现 `getComputedStyle`。

| 目录 | 测试总数 | testharness | reftest | 用 gCS 的 testharness | 涉及 CSSOM 的（cssRules / insertRule / CSS.supports / registerProperty / cssText） |
|---|---|---|---|---|---|
| css-syntax | 52 | 47 | 1 | 22 | 15 |
| css-cascade | 154 | 95 | 51 | 80 | 28 |
| css-variables | 251 | 64 | 183 | 50 | 15 |
| css-values | 530 | 290 | 214 | 140（另有 72 个用 test_computed_value 等 helper） | 15 |
| css-conditional（含 container-queries 的 350 个 .html） | 472 | 235 | 173 | 176 | 29 |
| css-nesting | 47 | 24 | 17 | 17 | 11 |
| css-properties-values-api | 126 | 112 | 7 | 49 | 29 |
| mediaqueries | 98 | 36 | 58 | 3 | 8 |
| css-env | 12 | 12 | 0 | 7 | 3 |

值得优先关注的子集：
- `css-cascade/all-prop-*.html`：17 个；
- `css-cascade/revert-*.html` 与 `revert-layer-*.html`：合计 34 个；
- `css-cascade/layer-*.html`：25 个；
- `css-cascade/parsing/`：6 个；
- `css-values/calc-*.html`：112 个；
- `css-values/*unit*.html`：103 个；
- `css-values/*-computed.html`：21 个；
- `css-values/*invalid*.html`：42 个；
- `css-variables/variable-*.html`：238 个，大部分是 reftest。

**哪些能低成本地跑在 htmlcss 上**：
- **计算样式差分 harness 已经存在**：`htmlcss/dom_style_test.go:18-38`。它用 `widgets/scripts/web/dom-style.mjs` 在 Chrome 里录制 getComputedStyle，结果存为 `testdata/style/*.golden.json`，qui 侧逐属性比较，并维护允许差异表。目前只有 2 个 fixture（`testdata/style/cascade.html`、`controls.html`）。
  - 最省事的路线：把“用 gCS”的 testharness 用例手工改写成静态 HTML fixture，交给 Chrome 录制 golden。这样不需要 JS 引擎，也不需要 testharness。
  - 适合这样改写的有：all-prop-*、revert-*、layer-basic、layer-important、important-vs-inline-*、inherit-initial、css-variables 中的 computed 类用例、css-values 的单位与 calc computed 类用例、css-env、css-nesting 的 gCS 子集。
- **布局差分 harness**：`htmlcss/dom_layout_test.go:20-45`，`testdata/layout` 下有 262 个文件。适合覆盖 padding%、vw/cq 单位一类会影响几何的项。
- **reftest**（css-variables 183、css-values 214）需要像素比较，现有 harness 不直接支持。可以把 test 和 ref 两页各自的 getComputedStyle 转成同一份 golden 来近似，成本中等。
- **依赖 CSSOM 的用例**（cssRules、insertRule、`CSS.supports`、`registerProperty`、序列化）：htmlcss 没有 CSSOM（q-browser 里只有部分 polyfill，`prelude_web.js:494`），短期跑不了。

---

## 5. 建议的重做顺序

每一步先做最小、最安全的改动，并给出可检验的验收标准。

| 步骤 | 内容 | 覆盖的规范 | 验收标准 |
|---|---|---|---|
| 0. 补测试基建（S） | 在 `testdata/style/` 新增 fixture：`keywords.html`（initial/inherit/unset/revert/revert-layer/all）、`units.html`（全部长度单位，含 font 简写 rem、引号或 url 中的 rem）、`invalid.html`（`color:red;color:bogus`、`width:200px;width:100`、`margin-left:5px;margin:bogus`）、`layers.html`（嵌套层、`a.b`、important 反转、UA important）、`vars.html`（IACVT、env）、`percent.html`（布局 fixture，padding%）。用 `REFRESH_REF=1` 从 Chrome 录制 | — | 新 fixture 入库；现有差异全部列进 `domStyleAllowlist`，每条写明原因，作为后续步骤的待办清单 |
| 1. 现架构内的小修（S） | 修 font 简写里的 rem 和引号或 url 中的 rem（`compute.go:999-1006`、`1195`；`values.go:324-327`）；UA important 排在作者 important 之上（`compute.go:967-971`）；important 时层序反转；嵌套层名加前缀，并按后序计算 rank（参照 `cascade_layer_map.cc:40-47` 的设计）；`opacity` 接受百分比；补齐绝对单位；拒绝无单位非零长度；实现 `env()`（safe-area-inset-* 取 0，并支持 fallback）；visibility 改为继承，子元素可以用 visible 恢复 | css-cascade-5 § importance、§ layer-ordering；css-values-4 § absolute-lengths、§ deprecated-quirky-length；css-env-1 § env-function | 第 0 步中这些项的 allowlist 条目被删除；css-env 的 gCS 子集（7 个）改写成 fixture 后全部通过；`layer-important.html`、`layer-basic.html` 改写版通过 |
| 2. 属性元数据表（M） | 建一张 Go 表，每个属性记录名称、是否继承、初始值、长写、是否受 all 影响，替换 `inheritedBuiltins`、`builtinInitial`、`shorthandLonghands`；`initial`/`unset` 改为查这张表；新增 `all` 展开；在 `mergedDeclsRest` 中额外记录每个属性的 UA tier 胜者，用于实现 `revert`；`revert-layer` 记录每层的胜者 | css-cascade-5 § defaulting-keywords、§ all-shorthand、§ default、§ revert-layer | `all-prop-*`（17 个）、`revert-*` / `revert-layer-*`（34 个）中可改写成 gCS 的用例通过；“The New CSS Reset”的 fixture 布局与 Chrome 一致 |
| 3. 解析期声明校验（M→L） | 给每个属性配一个语法校验器，从 interpret 已读的属性开始覆盖；未知属性和非法值在解析期丢弃；`@supports` 和 JS 的 `CSS.supports` 共用这套校验器 | css-syntax-3 § consume-declaration；css-conditional-3 § support-definition | `invalid.html` fixture 零差异；`@supports not (foo:bar)` 为真；css-conditional 中 @supports 的 gCS 子集通过数有明确基线并且上升 |
| 4. tokenizer 与规则解析器（L） | 按 css-syntax-3 § 4、§ 5 实现 token 流和 consume-* 算法，替换 `css.go:367-584`、`1432-1500`、`1999-2112` 的字符扫描；支持 CDO/CDC、bad-string、nested declarations 规则；`&` 实现为 `:is()` 语义；选择器列表中有一项无效则整条规则失效；@scope 至少先正确解析 | css-syntax-3 全部；css-nesting-1 § nest-selector、§ nested-declarations | css-syntax 的 gCS 子集（22 个）与 css-nesting 的 gCS 子集（17 个）改写版通过；现有 `TestDOMStyle`、`TestDOMLayout` 不回归 |
| 5. 类型化值与按长写的级联（L） | 简写在解析期展开，含 var() 时生成 pending-substitution；用“每个长写一个 CascadeMap 加优先级列表”取代 `map[string]string` 加驱逐表；删除 `expandShorthands` 和 `setIfAbsent` 这一层；`ComputedStyle.raw` 改为保存类型化的计算值 | css-cascade-5 § shorthand、§ value-stages；css-variables-1 § using-variables | 删除 `shorthandLonghands`；没有新增 allowlist 条目；`revert-layer` 改用真实的优先级列表实现 |
| 6. 计算期长度解析与完整的 calc（L） | 引入转换上下文结构（字体度量、根字号、line-height、视口、容器），删除 rem、vw、ch、cq 的正则改写；按 Blink 的阶段顺序计算（cascade-affecting → font → line-height → 其余）；calc 实现类型检查和 Values-4 的全部函数与常量 | css-values-4 § lengths、§ math | `css-values/*unit*` 与 `calc-*` 中的 computed 类用例改写版：有明确基线，并且 lh/rlh/rex/rch/rcap/ric 全部通过 |
| 7. 环境依赖的动态求值（M） | 媒体查询、视口单位、light-dark、prefers-* 改为计算期读取并记录依赖，视口变化时只失效受影响的部分，不再整表重解析 | mediaqueries-4；css-color-5 § light-dark | 调整视口时 `parseCSSIn` 不再被调用；mediaqueries 的 gCS 子集通过 |
| 8. 去掉“0 表示未设置”（L，与布局模块协同） | `qui.Style` 改用带类型的 Length（auto/none/percent/fixed/calc），逐步删除 zeroMax、-1、NoShrink、FlexAutoMin、BasisAuto 等哨兵；padding/margin 百分比交给布局期计算 | css-sizing-3、css-box-4 | 2.K 表中每一行都有对应测试；padding% 的 layout fixture 零差异 |
| 9. 其余（M/L） | @scope 的层叠语义（邻近度）；`@property` 与 `registerProperty` 合并为一个注册表并支持类型化；动画和过渡并入级联 origin；@counter-style | css-cascade-6 § scoped-styles；css-properties-values-api（本地无）；css-counter-styles-3 | css-properties-values-api 的 gCS 子集（49 个）通过率有基线；css-cascade 的 at-scope 解析用例通过 |

---

## 6. 未核实清单

1. **css-properties-values-api-1 规范不在本地**（csswg-drafts 中没有，位于 houdini 仓库），所以 `@property` 和 `registerProperty` 两行的规范条款未核实。
2. 以下行为结论来自代码静态追踪，**没有实际运行**：
   - font 简写中 rem 算错（25.6px 与 16px）；
   - `display: revert` 得到 inline；
   - 继承属性上 `initial` 实际变成继承；
   - `padding%` 恒为 0；
   - `inherit` 复制指定值，导致 em 被重算；
   - visibility 的子元素无法用 visible 恢复（只看了 `El.Draw`，内联折叠路径没看）；
   - `@import … layer()` 导致整张表被丢弃。
3. padding 百分比是否在根布局（root `layout_*.go`）的其他路径被解析：只在仓库里 grep 过 `PaddingPct`、`RelativePadding` 等名字，没有通读全部布局代码。
4. Blink 中 normal line-height 的具体编码、calc 除以零的具体实现、`ConsumeAlphaValue` 的位置，都没有逐行核实。
5. Chrome 对 `text-decoration-thickness: 0` 的渲染方式，以及 qui 多列布局对 `column-gap: normal` 的处理，未核实。
6. 2.J 中列出的 Blink 继承属性在 qui 其他文件（table.go、counters.go、listmarker.go 等）中是否实现、是否继承，没有逐一核对。
7. Tailwind v4 是否大量输出 `opacity: N%`，凭印象，没有对照真实产物核实，所以“对真实网站的影响”一栏偏保守（中）。
8. WPT 计数靠 grep 启发式得出：总数和 testharness / reftest 的分类可能有个位数误差；css-conditional 的计数包含 container-queries。
9. `css_direction_aware_resolver.cc` 只看了文件名，没有打开。
10. 两项冒烟测试没有做：用 css-parsing-tests 语料测 tokenizer（本地是否存在未核实）；q-browser 中 `getComputedStyle` 对 `revert-layer`、`all` 的表现（属于 CSSOM 模块）。
