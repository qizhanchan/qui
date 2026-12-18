# 1. 现状概述

**结论：应重建声明解析、级联和计算值内核，保留现有 `El` 树、widget 适配及布局 golden 作为迁移边界。** 核心障碍是声明过早折叠为字符串 map：合法性检查、shorthand 展开和变量替换发生在其后，已经丢失的合法声明、来源、层及候选链无法恢复。证据见 `htmlcss/compute.go:918`、`:985`；Blink 对应阶段分别位于 `B/parser/css_property_parser.cc:134`、`B/resolver/style_cascade.cc:1452`、`:1532`（均 BSD）；规范为 `css-cascade-5/Overview.bs §#filtering、#shorthand、#value-stages`。

本次为只读静态审计及文件统计，**未运行 Go 测试、Chromium 或 WPT**。下文的执行结果均标为未核实；代码示例的错误结果是源码推导。

引用约定：

- qui 根目录：`/opt/go_work/src/github.com/qizhanchan/qui`，实际读取版本 `f2eb263`；未加前缀的 Go 路径相对于此目录。
- `R/`：`/opt/go_work/src/github.com/qizhanchan/q-browser/`。
- `B/`：`/opt/cpp_work/chromium/src/third_party/blink/renderer/core/css/`，版本 `24c111ff23b52`。
- 规范路径相对于 `/opt/cpp_work/specs/csswg-drafts/`，版本 `804b7b0`。下文 `模块#id` 是 `模块/Overview.bs §#id` 的缩写。
- `W/`：`/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`。
- 影响等级是依据失效语义范围作出的工程判断，未进行真实网站通过率测量。S/M/L 分别表示局部、跨文件、核心模型改造。

当前数据路径如下：

| 阶段 | 当前实现与证据 |
|---|---|
| 样式表装配 | `RenderDoc()` 把外部 CSS 与收集的 `<style>` 文本拼接，创建 live engine；`htmlcss/engine.go:42`、`:119`。缺少独立 stylesheet 的 owner、来源与 base URL 模型。 |
| 解析 | `cssParser` 是字符串及游标；通过扫描字符、括号和字符串分割规则、声明；`htmlcss/css.go:367`、`:862`、`:1432`、`:2065`。 |
| 级联 | 收集 UA、author、inline 声明，排序后写入 `map[string]string`；`htmlcss/compute.go:783`、`:838`、`:889`、`:918`。 |
| 计算 | `interpret()` 依次处理 custom properties、变量、容器单位、CSS-wide keywords、shorthand，再填充字段；`htmlcss/compute.go:985`。 |
| 继承 | 一组字段手工复制；另一份 `inheritedBuiltins` 决定关键词行为，两者不一致；`htmlcss/compute.go:1018`、`htmlcss/extend.go:395`。 |
| 使用值及应用 | 部分百分比留给布局；部分保留原始字符串重算；其余直接转换成数值并写入 `qui.Style`；`htmlcss/apply.go:521`、`htmlcss/el.go:2807`。 |
| 浏览器补偿 | 宿主处理 imports、web fonts、部分 computed-style 初始值；`R/internal/doc/css.go:58`、`R/internal/doc/fonts.go:67`、`R/internal/js/window.go:449`。不能计作 htmlcss 自身完整支持。 |

这些阶段的规范边界见 `css-cascade-5#declared、#cascaded、#specified、#computed、#used`；Blink 对应 `B/resolver/style_builder.cc:78`（BSD）、`B/resolver/style_builder_converter.cc:2074`（BSD）、`B/css_computed_style_declaration.cc:337`（LGPL）。

`COVERAGE.md` 不能作为当前事实依据：

- 文档仍称 `@supports`、`@font-face` 被跳过，`@media` 不响应 resize；实际已有对应入口及 `SetViewport()` 重解析。文档：`htmlcss/COVERAGE.md:189`；实现：`htmlcss/css.go:427`、`:442`，`htmlcss/engine_live.go:220`。
- `ch`/`ex` 已实现；`font` 已排除普通裸数字作为 size；`max-height:0` 已有极小正数补丁；特定零 flex basis 问题已有防护。证据：`htmlcss/font_units.go:21`、`htmlcss/shorthand.go:185`、`htmlcss/compute.go:2892`、`layout_flex.go:255`。
- 这些入口仍不等同规范完整，详见差距表。

许可证按**实际文件头**判定：

| 许可证 | 本报告引用的 Blink 文件 |
|---|---|
| BSD | `B/parser/css_tokenizer.cc:1`、`css_parser_impl.cc:1`、`css_property_parser.cc:1`、`css_supports_parser.cc:1`；`B/properties/css_parsing_utils.cc:1`；`B/resolver/style_cascade.cc:1`、`cascade_map.cc:1`、`cascade_priority.h:1`、`cascade_expansion.cc:1`、`cascade_expansion-inl.h:1`；`B/resolver/style_builder.cc:14`、`style_builder_converter.cc:4`；`B/css_to_length_conversion_data.cc:4`、`css_math_expression_node.cc:4`、`css_variable_data.cc:1`、`css_properties.json5:1`、`property_registration.cc:1`、`media_query_evaluator.cc:8`、`container_query_evaluator.cc:1`、`cascade_layer.cc:1`。 |
| LGPL | `B/resolver/style_resolver.cc:15`、`B/css_selector.cc:11`、`B/element_rule_collector.cc:15`、`B/css_computed_style_declaration.cc:9`；另有 `third_party/blink/renderer/platform/geometry/length.h:7`。 |
| BSD，WPT | `third_party/blink/web_tests/external/wpt/LICENSE.md:1`；以下 WPT 引用按该测试仓库许可证归类。 |

以下建议采用规范、数据模型及算法设计，**不建议逐行翻译 LGPL 实现**。

# 2. 差距表

## 2.1 CSS Syntax、错误恢复与嵌套

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现 | 影响 | 量 |
|---|---|---|---|---|---|
| 输入解码、预处理 | `css-syntax-3#input-byte-stream、#input-preprocessing` | **缺失/部分**：文件直接转 Go string；解析入口没有统一 NULL、换行等预处理；`htmlcss/engine.go:98`、`htmlcss/css.go:322`。完整编码处理未核实。 | `B/parser/css_tokenizer.cc:22`，说明并实现等价预处理策略，BSD | 中 | M |
| 标准 token 流 | `css-syntax-3#tokenization、#css-tree` | **缺失**：核心表示是字符串，没有 ident、dimension、bad-string、bad-url、simple-block 等统一 token 类型；`htmlcss/css.go:2065`、`:1432`。 | `B/parser/css_tokenizer.cc:129`、`:363`，BSD | 高 | L |
| 数值、dimension、percentage token | `css-syntax-3#consume-number、#consume-numeric-token` | **有偏差**：后续 suffix/float 解析代替 tokenizer；calc 的扫描还会切开指数中的符号；`htmlcss/values.go:341`、`:706`。 | `B/parser/css_tokenizer.cc:303`、`:363`，BSD | 高 | M |
| 注释与 token 边界 | `css-syntax-3#consume-comment` | **有偏差**：删除注释后重新解释连续字符串；`1/**/px` 会被拼成 `1px`；`htmlcss/css.go:1999`、`:332`。 | `B/parser/css_tokenizer.cc:205`、`:363`，BSD | 高 | M |
| 标识符转义 | `css-syntax-3#escaping、#consume-escaped-code-point` | **部分**：selector 名称、部分字符串/URL 解码；声明 property、at-keyword 没有相同处理；`htmlcss/css.go:1134`、`:1439`、`:416`，`htmlcss/compute.go:600`。 | `B/parser/css_tokenizer.cc:594`、`:689`，BSD | 中 | M |
| EOF 转义、CRLF 等 | 同上；`#input-preprocessing` | **有偏差**：尾部反斜杠直接写出；转义空白只特别处理 space/tab/LF；`htmlcss/compute.go:607`、`:622`。 | `B/css_variable_data.cc:105`、`B/parser/css_tokenizer.cc:393`，BSD | 中 | S/M |
| string / bad-string | `css-syntax-3#consume-string-token` | **部分**：字符串扫描有逃逸处理，但没有 bad-string token 及对应恢复；声明切分器的引号分支不处理反斜杠；`htmlcss/css.go:2037`、`:1473`。 | `B/parser/css_tokenizer.cc:393`，BSD | 高 | M |
| URL / bad-url | `css-syntax-3#consume-url-token、#consume-remnants-of-bad-url` | **部分**：从任意位置寻找 `url(` 并截取内容，没有标准 URL token 验证；`htmlcss/values.go:748`。 | `B/parser/css_tokenizer.cc:478`、`:531`，BSD | 中 | M |
| component values 与平衡块 | `css-syntax-3#consume-component-value、#consume-simple-block` | **有偏差**：多套分割器分别跟踪部分括号；声明分割只跟踪 `()`，嵌套规则分割另有规则；`htmlcss/css.go:542`、`:862`、`:1473`。 | `B/parser/css_parser_impl.cc:3158`，BSD | 高 | L |
| declaration grammar 与错误恢复 | `css-syntax-3#consume-declaration`；`css-cascade-5#filtering` | **有偏差**：首个冒号前的非空字符串即可成为 property，value 不先做属性语法验证；`htmlcss/css.go:1439`、`:1459`。 | `B/parser/css_parser_impl.cc:3429`；`B/parser/css_property_parser.cc:134`，BSD | 高 | L |
| `!important` | `css-syntax-3#consume-declaration` | **部分**：支持大小写及 bang 后空白，但依据字符串后缀判断，不依据最后两个 token；转义 ident 未统一处理；`htmlcss/css.go:1450`。 | `B/parser/css_property_parser.cc:187`、`:465`，BSD | 高 | M |
| statement at-rule 边界 | `css-syntax-3#consume-at-rule` | **有偏差**：先用 `IndexByte(';')` 与 `IndexByte('{')` 比较，未排除字符串/函数中的分隔符；`htmlcss/css.go:377`。 | `B/parser/css_parser_impl.cc:867`、`:1094`，BSD | 中 | M |
| CSS nesting 结构 | `css-nesting-1#nest-selector` | **部分**：父子 selector 做笛卡尔展开及 `ReplaceAll("&", parent)`，没有保留 nesting selector；`htmlcss/css.go:520`。 | `B/parser/css_parser_impl.cc:3013`、`:3158`；`B/css_selector.cc:275`（LGPL） | 高 | L |
| nesting specificity | `css-nesting-1#nest-selector`，尤其规范 `:1019` | **有偏差**：文本展开不能保留整个父 selector-list 的最大 specificity；`htmlcss/css.go:527`、`:1504`。 | `B/css_selector.cc:275`，以 parent rule 的最大 specificity 计算，LGPL | 高 | M |
| interleaved declarations | `css-nesting-1#nested-declarations` | **有偏差**：先收集所有父声明，再添加所有 nested rules，改变声明与规则的原始交错顺序；`htmlcss/css.go:496`、`:542`。 | `B/parser/css_parser_impl.cc:3150`、`:3203`、`:3245`，BSD | 高 | M |
| 资源上限与深度 | `css-values-5#long-substitution`；`css-values-4#limits` | **部分**：变量输出有 64 KiB 限制，但 nesting 展开、calc 及无环变量递归没有统一预算；`htmlcss/vars.go:13`、`:108`，`htmlcss/css.go:520`，`htmlcss/values.go:677`。是否可触发崩溃未核实。 | `B/resolver/style_cascade.cc:1113`、`B/css_math_expression_node.cc:5228`，BSD | 高 | M |

源码可直接推导的两个例子：

- `color:red; color:bogus`：后者先覆盖 map 中的合法颜色，之后解析失败，无法恢复 red。证据为 `htmlcss/compute.go:918`、`:1204`；规范 `css-cascade-5#filtering`；Blink `B/parser/css_property_parser.cc:204`（BSD）。
- `.a { color:red; & { color:blue } color:green }`：当前收集顺序使 nested blue 晚于 green；规范要求保留交错顺序。证据为 `htmlcss/css.go:496`、`:570`；规范 `css-nesting-1#nested-declarations`；Blink `B/parser/css_parser_impl.cc:3203`（BSD）。

## 2.2 At-rules

| 特性 | 规范出处 | 现状及 htmlcss/宿主证据 | Blink 实现 | 影响 | 量 |
|---|---|---|---|---|---|
| `@media` 结构及更新 | `css-conditional-3#at-media、#processing` | **部分**：匹配分支扁平化；resize 可通过重新解析整份 CSS 更新，并非完全不响应；`htmlcss/css.go:423`、`htmlcss/engine_live.go:220`。 | `B/parser/css_parser_impl.cc:1369`；`B/media_query_evaluator.cc:152`，BSD | 高 | M/L |
| media 布尔、范围、错误语法 | `mediaqueries-4#mq-syntax、#error-handling`；`mediaqueries-5#evaluating` | **部分/有偏差**：字符串表达式按布尔计算，未建 unknown 三值状态；`htmlcss/media.go:84`、`:121`、`:238`。 | `B/media_query_evaluator.cc:152`、`:203`，BSD | 高 | M |
| media feature 环境 | `mediaqueries-4#mf-dimensions、#mf-colors、#mf-interaction`；`mediaqueries-5#mf-user-preferences、#mf-scripting` | **部分**：尺寸、比例、resolution 等有入口；偏好、输入能力、scripting 等写死；正方形被判断为 landscape，规范应为 portrait；`htmlcss/media.go:150`、`:166`、`:171`。 | `B/media_query_evaluator.cc:152`、`:334`，BSD；各平台真实环境接线未逐项核实 | 高 | M |
| `@supports` declaration | `css-conditional-3#at-supports、#support-definition` | **有偏差**：除四个浏览器探测 property 外基本返回 true，未验证 property/value；`htmlcss/media.go:380`。 | `B/parser/css_supports_parser.cc:267`，调用真实声明解析，BSD | 高 | M |
| `@supports selector()` | `css-conditional-4#at-supports-ext、#support-definition-ext` | **有偏差**：直接 true；`htmlcss/media.go:383`。 | `B/parser/css_supports_parser.cc:141`，BSD | 高 | M |
| supports font、at-rule、named feature 扩展 | `css-conditional-5#at-supports-ext` | **缺失/有偏差**：没有专用解析，部分未知条件可能被当 true；`htmlcss/media.go:386`。 | `B/parser/css_supports_parser.cc:110`、`:158`，BSD；全部扩展的启用状态未核实 | 中 | M |
| `@layer` | `css-cascade-5#layering、#layer-names、#layer-ordering、#at-layer` | **部分**：支持声明顺序、匿名层、块层，但仅 flat name→rank，没有嵌套层路径；`htmlcss/css.go:339`、`:349`、`:382`、`:438`。 | `B/cascade_layer.cc:24`；`B/parser/css_parser_impl.cc:2259`，BSD | 高 | L |
| `@container` size queries | `css-conditional-5#container-rule、#size-container` | **部分**：追踪最近的标记容器及 width；height 条件使用默认 viewport height，未按查询轴选择合格容器；`htmlcss/container_queries.go:26`、`:61`，`htmlcss/media.go:401`。 | `B/container_query_evaluator.cc:120`、`:213`，BSD | 高 | L |
| container style / scroll-state queries | `css-conditional-5#style-container、#scroll-state-container` | **缺失**：容器类型只接受 inline-size/size，条件仍复用 media feature；`htmlcss/container_queries.go:14`、`htmlcss/media.go:409`。 | `B/container_query_evaluator.cc:195`、`:213`、`:392`，BSD | 中 | L |
| `@font-face` | `css-fonts-4#font-face-rule、#font-face-src-parsing` | **部分**：htmlcss 收集通用 declaration；宿主加载字体，但提取规则及 unicode-range 选择有简化；`htmlcss/css.go:442`，`R/internal/doc/fonts.go:67`、`:187`、`:221`。 | `B/parser/css_parser_impl.cc:1523`、`:3445`，BSD | 高 | L |
| `@keyframes` | `css-animations-1#keyframes` | **部分/有偏差**：未过滤范围外百分比；`!important` 标记被丢掉后 value 仍写入；custom property name 被 lower-case；未记录定义所属 layer；`htmlcss/anim.go:33`、`:48`、`:60`，`htmlcss/css.go:467`。 | `B/parser/css_parser_impl.cc:1559`、`:2921`、`:3483`，BSD | 高 | M/L |
| `@import` | `css-cascade-5#at-import、#conditional-import、#import-processing` | **engine 缺失、宿主部分**：engine 跳过 statement；宿主正则抓取并拼接、深度限 4，把尾部整体当 media，不能正确表示 `layer()`/`supports()`；`htmlcss/css.go:377`，`R/internal/doc/css.go:21`、`:58`。 | `B/parser/css_parser_impl.cc:1094`、`:1106`，BSD | 高 | L |
| `@property` | 本地 Properties & Values API 规范**未找到，规范细节未核实**；相关语义见 `css-values-5#invalid-substitution` | **部分/有偏差**：只判断 syntax 字符串非空及 inherits 为布尔；不保存 syntax、不验证 initial-value 类型及 computational independence；`htmlcss/css.go:444`，`htmlcss/compute.go:926`。 | `B/parser/css_parser_impl.cc:1891`；`B/property_registration.cc:112`、`:150`，BSD | 高 | L |
| `@scope` | `css-cascade-6#scoped-styles、#scope-limits、#cascade-sort` | **缺失**：整个块忽略；无 scope root、limit、proximity；`htmlcss/css.go:440`，`htmlcss/compute.go:408`。 | `B/parser/css_parser_impl.cc:2142`（BSD）；`B/element_rule_collector.cc:1499`（LGPL） | 高 | L |
| `@namespace` | `css-namespaces-3#declaration、#syntax、#scope` | **缺失**：statement 被跳过，selector 没有 namespace 解析状态；`htmlcss/css.go:377`、`:1048`。 | `B/parser/css_parser_impl.cc:1213`，BSD | 中 | M/L |
| `@page` | `css-page-3#at-page-rule、#cascading-and-page-context` | **缺失**：无处理分支，块跳过；`htmlcss/css.go:474`。 | `B/parser/css_parser_impl.cc:1850`、`:1045`，BSD | 中，打印高 | L |
| `@counter-style` | `css-counter-styles-3#the-counter-style-rule` | **缺失**：块跳过；现有固定 counter formatter 不等于自定义 counter style；`htmlcss/css.go:474`、`htmlcss/counters.go:151`。 | `B/parser/css_parser_impl.cc:2057`，BSD | 中 | M |
| `@charset` | `css-syntax-3#charset-rule、#input-byte-stream` | **部分/缺失**：作为 statement 跳过；宿主正则删除，未见据此完成 CSS 字节解码；`htmlcss/css.go:377`，`R/internal/doc/css.go:22`、`:59`。 | `B/parser/css_parser_impl.cc:1077`，BSD；字节解码完整链未核实 | 中 | M |
| `@starting-style` | `css-transitions-2` 对应具体章节**未核实** | **缺失**：明确忽略；`htmlcss/css.go:440`。 | `B/parser/css_parser_impl.cc:1491`，BSD | 中 | M |
| `@when` / `@else`、`@custom-media` | `css-conditional-5#when-rule、#else-rule`；`mediaqueries-5#custom-mq` | **缺失**：当前 at-rule 分派无对应分支；`htmlcss/css.go:422`。 | `B/parser/css_parser_impl.cc:985` 具有 custom-media 入口（BSD）；when/else 实现未核实 | 低/中 | M/L |

## 2.3 Cascade、defaulting、继承

| 特性 | 规范出处 | 现状及 htmlcss 证据 | Blink 实现 | 影响 | 量 |
|---|---|---|---|---|---|
| UA / author / inline 普通优先级 | `css-cascade-5#cascade-sort` | **部分**：三 tier 基本顺序存在；`htmlcss/compute.go:783`、`:838`、`:889`、`:967`。 | `B/resolver/cascade_priority.h:53`，BSD | 高 | M |
| user origin | `css-cascade-5#cascading-origins` | **缺失**：无 user tier；`htmlcss/compute.go:408`、`:967`。 | `B/resolver/style_resolver.cc:1137`，LGPL | 高，尤其可访问性 | M |
| important 的 origin 反转 | `css-cascade-5#cascade-sort、#importance` | **有偏差**：简单 `tier += 10`，使 author important 高于 UA important；`htmlcss/compute.go:969`。 | `B/resolver/cascade_priority.h:21`，BSD | 高 | M |
| animation origin | `css-cascade-5#cascade-sort`；`css-animations-1#animations` | **有偏差**：动画在级联外写 widget，不受 author important 的优先级约束；`htmlcss/anim.go:727`、`:1000`。 | `B/resolver/style_resolver.cc:2890`（LGPL）；`B/resolver/style_cascade.cc:880`（BSD） | 高 | L |
| transition origin | `css-cascade-5#cascade-sort` | **部分**：动画之后再覆盖，但不是统一 origin 候选，computed style 也没有同步更新；`htmlcss/anim.go:737`、`:754`、`:1018`。 | `B/resolver/style_resolver.cc:2891`，LGPL | 高 | L |
| inline style | `css-cascade-5#cascade-sort`，Element-Attached Styles | **部分**：普通/important author 内基本通过 tier 表达，但继承了错误的跨 origin 顺序；`htmlcss/compute.go:889`、`:967`。 | `B/resolver/cascade_priority.h:139`，BSD | 高 | M |
| layer 普通顺序 | `css-cascade-5#layer-ordering` | **部分**：未分层高于已分层、后层高于前层；嵌套层及超过内部 rank 范围的情况不完整；`htmlcss/compute.go:975`。 | `B/cascade_layer.cc:24`；`B/resolver/cascade_priority.h:45`，BSD | 高 | M/L |
| layer important 反序 | 同上 | **缺失**：代码明确未建模；`htmlcss/compute.go:972`。 | `B/resolver/cascade_priority.h:45`，BSD | 高 | M |
| specificity 基本三元组 | `selectors-4#specificity-rules` | **部分**：`:is/:not/:has` 最大参数、`:where` 为零已有；重复 ID 仅存一个，普通 pseudo-element 未计入类型分量；`htmlcss/css.go:1070`、`:1515`。 | `B/css_selector.cc:214`、`:249`，LGPL | 中/高 | M |
| `:nth-child(... of S)` specificity | 同上 | **缺失**：参数仅走 An+B 解析；`htmlcss/css.go:1294`。 | `B/css_selector.cc:285`，LGPL | 中 | M |
| specificity 饱和与比较一致性 | 同上 | **部分**：主体路径各分量 cap 99，pseudo/framework 路径有未截断的十进制打包。cap 本身获规范允许，**不应单独报错**；不一致及进位风险需修复；`htmlcss/compute.go:537`、`:871`、`htmlcss/ua.go:108`。 | `B/css_selector.cc:214`，分量饱和，LGPL | 低/中 | S |
| order of appearance | `css-cascade-5#cascade-sort` | **部分**：候选按 rule index 排序并稳定折叠；普通规则顺序可保留。嵌套交错、跨 stylesheet 装配有损；`htmlcss/css.go:2372`、`htmlcss/compute.go:898`、`htmlcss/engine.go:44`。 | `B/element_rule_collector.cc:1528`，LGPL | 高 | M |
| presentational hints | `css-cascade-5#preshint`；HTML `source §The CSS user agent style sheet and presentational hints`，`:154438` | **有偏差**：与 framework/UA 一起置于 tier 0，没有单独 author presentational-hint origin；`htmlcss/compute.go:833`。 | `B/resolver/style_resolver.cc:1337`，LGPL | 中 | M |
| `initial` | `css-cascade-5#initial` | **部分**：初始值表不全；缺条目时删除 map，可能又继承父字段；`htmlcss/extend.go:410`、`:477`。 | `B/resolver/style_builder.cc:127`，BSD | 高 | L |
| `inherit` | `css-cascade-5#inherit、#inheriting` | **有偏差**：非手工登记 inherited 属性从 `parent.raw` 取表达式，可能按子元素字体再次计算；`htmlcss/extend.go:459`。 | `B/resolver/style_builder.cc:129`，BSD | 高 | L |
| `unset` | `css-cascade-5#inherit-initial` | **部分**：依赖不完整的 `inheritedBuiltins`；与字段复制规则不统一；`htmlcss/extend.go:395`、`:452`。 | `B/resolver/style_builder.cc:114`，BSD | 高 | M/L |
| `revert` | `css-cascade-5#default` | **有偏差**：等同 unset，无法回到 UA/user 候选；`htmlcss/extend.go:452`。 | `B/resolver/style_cascade.cc:1532`，BSD | 高 | L |
| `revert-layer` | `css-cascade-5#revert-layer` | **缺失**：不是已识别 CSS-wide keyword，也没有层候选链；`htmlcss/extend.go:386`、`htmlcss/compute.go:918`。 | `B/resolver/cascade_map.cc:78`；`B/resolver/style_cascade.cc:1558`，BSD | 高 | L |
| pinned 草案中的 `revert-rule` | `css-cascade-5#revert-rule-keyword` | **缺失**：同样没有候选规则回退；`htmlcss/extend.go:386`。 | `B/resolver/style_cascade.cc:1568`，BSD | 低/中 | M，依赖候选链 |
| `all` | `css-cascade-5#all-shorthand` | **缺失**：无全属性展开，raw 中保留 `all` 不产生重置；`htmlcss/shorthand.go:111`、`htmlcss/extend.go:428`。 | `B/resolver/cascade_expansion-inl.h:56`，BSD | 高 | M，依赖元数据 |
| logical/physical 属性竞争 | `css-logical-1#box、#dimension-properties、#margin-properties、#border-shorthands` | **部分/有偏差**：在变量和 CSS-wide defaulting 前，以 literal direction 映射；`direction:var(...)`、逻辑 shorthand 的变量多值替换会出错；`htmlcss/compute.go:906`、`htmlcss/shorthand.go:335`。 | `B/resolver/style_cascade.cc:640`、`:1517`，BSD | 高 | L |
| legacy aliases | `css-cascade-5#aliasing` | **有偏差**：名称作为不同 map key，消费者按固定顺序挑选，未统一竞争；如 `gap` 与 `grid-gap`；`htmlcss/grid.go:421`、`:427`，`htmlcss/compute.go:1485`。 | `B/parser/css_property_parser.cc:141`；`B/css_properties.json5:11280`，BSD | 高 | M |

## 2.4 Shorthand 完整清单及缺口

读取的 `B/css_properties.json5` 共含 **836 条 `name` 记录**，包括 descriptor、alias、内部及实验项目，不能当成 836 个默认启用的网页属性。其中 **149 条含 `longhands`**；`all` 是另一个特殊展开项，见 `B/css_properties.json5:9086`、`B/resolver/cascade_expansion-inl.h:56`（BSD）。

下表覆盖找到消费入口的 **54 个 shorthand 名称**。花括号表示逐项展开，例如 `border-{top,right,bottom,left}` 指四个名字；“有入口”不等于规范完整。

共同规范：`css-cascade-5#shorthand` 要求原位展开、重置所有遗漏子属性、整体拒绝非法值；含变量的例外为 `css-values-5#substitution-in-shorthands`。Blink 通用路径为 `B/parser/css_property_parser.cc:175`、`:237`（BSD）。

| Shorthand，完整展开名称族 | 规范出处 | 现状及证据 | Blink 元数据/实现（BSD） | 影响 | 量 |
|---|---|---|---|---|---|
| `font` | `css-fonts-4#font-prop` | **部分**：裸数字 size 问题已修；缺 system fonts、完整 grammar、reset-only 子属性；允许省略 family；rem size 在展开后错过 root rem 预处理。`htmlcss/shorthand.go:171`；`htmlcss/compute.go:999`、`:1006`、`:1181` | `B/css_properties.json5:9968` | 高 | M |
| `flex` | `css-flexbox-1#flex-property` | **部分**：有关键字及常见组合；没有完整非负数、basis grammar 验证，省略 basis 写为裸 `0`；`htmlcss/shorthand.go:238` | `B/css_properties.json5:9954` | 高 | M |
| `flex-flow` | `css-flexbox-1#flex-direction-property、#flex-wrap-property` | **部分**：本地 token 检查较完整，但没有 parse-time 原子展开；`htmlcss/shorthand.go:20` | `B/css_properties.json5:9963` | 中 | S |
| `inset` | `css-position-3#inset-shorthands` | **部分**：1–4 值数量检查，没有每个值的原子合法性检查；`htmlcss/shorthand.go:283` | `B/css_properties.json5:10070` | 高 | S/M |
| `inset-{block,inline}` | `css-logical-1#position-properties` | **部分**：水平 writing-mode 映射，展开早于变量；`htmlcss/shorthand.go:345` | `B/css_properties.json5:10077`、`:10084` | 高 | M |
| `margin`、`padding` | `css-box-3#margin-shorthand、#padding-shorthand` | **有偏差**：单项 parse 失败被当零，未拒绝整个 shorthand；padding 未统一拒绝负值；`htmlcss/compute.go:2339` | `B/css_properties.json5:10096`、`:10156` | 高 | M |
| `margin-{block,inline}`、`padding-{block,inline}` | `css-logical-1#margin-properties、#padding-properties` | **部分**：1–2 值映射但无 pending substitution；`htmlcss/shorthand.go:416` | `B/css_properties.json5:10106`、`:10114`、`:10166`、`:10172` | 高 | M |
| `border` | `css-backgrounds-3#border-shorthands` | **部分**：普通模式与 webCompat 不同；reset 集合缺 border-image；`htmlcss/compute.go:1962`、`:2050`，`htmlcss/shorthand.go:138` | `B/css_properties.json5:9370` | 高 | M |
| `border-{top,right,bottom,left}` | 同上 | **部分**：webCompat 有每边默认重置；非 webCompat 不完整；字段只有单个 BorderStyle；`htmlcss/compute.go:2023`、`:2106`、`:2147` | `B/css_properties.json5:9464`、`:9573`、`:9603`、`:9640` | 高 | M |
| `border-{width,style,color}` | `css-backgrounds-3#border-width、#border-style、#border-color` | **部分**：webCompat 支持四值，其他模式不等价；未做整体验证；`htmlcss/compute.go:1992`、`:2073` | `B/css_properties.json5:9476`、`:9622`、`:9650` | 高 | M |
| `border-{block,inline}` | `css-logical-1#border-shorthands` | **部分**：映射为两边 shorthand；受方向及早展开问题影响；`htmlcss/shorthand.go:394` | `B/css_properties.json5:9387`、`:9496` | 中/高 | M |
| `border-{block,inline}-{width,style,color}` | 同上 | **部分**：数量验证，无完整 value grammar；`htmlcss/shorthand.go:404` | `B/css_properties.json5:9396`、`:9444`、`:9450`、`:9505`、`:9553`、`:9559` | 中/高 | M |
| `border-{block,inline}-{start,end}` | 同上 | **部分**：映射为 physical side；`htmlcss/shorthand.go:382` | `B/css_properties.json5:9410`、`:9431`、`:9519`、`:9540` | 中/高 | M |
| `border-radius` | `css-backgrounds-3#border-radius` | **部分**：既有相对/椭圆半径结构，又保留只取水平半径的旧字段路径；`htmlcss/masking.go:26`，`htmlcss/compute.go:2168` | `B/css_properties.json5:9585`；`B/properties/css_parsing_utils.cc:595` | 高 | M |
| `outline` | `css-ui-4#outline` | **部分**：未知 token 被忽略，不是整体失败；`htmlcss/compute.go:1751` | `B/css_properties.json5:10135` | 中 | S/M |
| `overflow` | `css-overflow-3#overflow-control` | **部分**：接受超过两个值，只读前两个；计算字段合并 hidden/clip、auto/scroll；`htmlcss/compute.go:1910` | `B/css_properties.json5:10143` | 高 | M |
| `gap` | `css-align-3#gaps` | **部分**：1–2 值；parse 失败被当零，alias 后处理覆盖规范顺序；`htmlcss/grid.go:407` | `B/css_properties.json5:10031` | 高 | S/M |
| `grid-template` | `css-grid-2#explicit-grid-shorthand` | **部分**：解析 rows/columns/areas，未完整验证和重置；`htmlcss/shorthand.go:54` | `B/css_properties.json5:10061` | 高 | M |
| `grid` | `css-grid-2#grid-shorthand` | **部分**：跳过 auto-flow 形式；reset 集合缺 `grid-auto-*`；`htmlcss/shorthand.go:46`、`:123` | `B/css_properties.json5:10005` | 高 | M |
| `grid-{area,column,row}` | `css-grid-2#placement-shorthands` | **部分**：在布局适配时读取 raw；未进入统一 shorthand reset 集合，longhand 优先处理不等于真实级联；`htmlcss/grid.go:71`，`htmlcss/shorthand.go:111` | `B/css_properties.json5:10036`、`:10044`、`:10056` | 高 | M |
| `background` | `css-backgrounds-3#backgrounds`；`css-cascade-5#shorthand` | **部分**：颜色、image 及部分几何分别解析；不是统一 layer list；未知成分可被忽略；`htmlcss/compute.go:1415`，`htmlcss/background.go:63`、`:121` | `B/css_properties.json5:9345` | 高 | L |
| `background-position` | `css-backgrounds-3#background-position` | **部分**：作为 raw 几何读取，没有 x/y longhand 级联展开；`htmlcss/background.go:66` | `B/css_properties.json5:9362` | 中 | M |
| `list-style` | `css-lists-3#list-style-property` | **部分**：仅主要提取 type；position/image 未实现；`htmlcss/counters.go:77`、`:134` | `B/css_properties.json5:10091` | 中 | M |
| `text-decoration` | `css-text-decor-4#text-decoration-property` | **部分**：按 line 文本及 extras 解析；非法组合未整体拒绝；`htmlcss/compute.go:1331`、`:1823` | `B/css_properties.json5:10332` | 中 | M |
| `white-space` | `css-text-4`，White Space Shorthand；`css-cascade-5#shorthand` | **部分**：旧关键字映射为三个 bool；无 `white-space-collapse` longhand 展开，reset map 也没有该 shorthand；`htmlcss/compute.go:1367`、`htmlcss/shorthand.go:111` | `B/css_properties.json5:8282` | 高 | M |
| `text-wrap` | `css-text-4#text-wrap-shorthand` | **部分**：直接写 NoWrap/TextBalance；longhand 与 shorthand 的顺序不统一；`htmlcss/compute.go:1381` | `B/css_properties.json5:8306` | 中 | M |
| `animation` | `css-animations-1#animation` | **部分**：消费者独立解析；不在 reset map；旧 longhand 可错误压过更晚 shorthand；`htmlcss/anim.go:280`，`htmlcss/shorthand.go:111` | `B/css_properties.json5:9322` | 高 | M |
| `transition` | `css-transitions-1#transition-shorthand-property` | **部分**：同上，且没有 transition-behavior；`htmlcss/anim.go:217` | `B/css_properties.json5:10339` | 高 | M |
| `container` | `css-conditional-5#container-shorthand` | **有偏差**：消费者固定让 shorthand 覆盖同存的 longhands，与声明顺序无关；`htmlcss/container_queries.go:14` | `B/css_properties.json5:9707` | 高 | S/M |
| `columns` | `css-multicol-2`，Columns shorthand；具体 heading id 未核实 | **部分**：消费 count/width，未纳入 reset map；新子属性未支持；`htmlcss/apply.go:1097` | `B/css_properties.json5:10402` | 中 | M |
| `mask` | `css-masking-1#the-mask` | **部分**：主要第一层，clip/composite 关键字被忽略；没有 cascade reset 集合；`htmlcss/masking.go:627`、`:678` | `B/css_properties.json5:10408` | 高 | M/L |
| `mask-position` | `css-masking-1#the-mask-position` | **部分**：读取 raw pair，没有与 x/y 子属性统一级联；`htmlcss/masking.go:708` | `B/css_properties.json5:10435` | 中 | M |
| `border-spacing` | `css-tables-3#border-spacing-property` | **有偏差**：只取第一值，无法计算不同的水平/垂直间距；未按继承属性传播；`htmlcss/table.go:808` | `B/css_properties.json5:9615`，子属性记录 `:7148`、`:7176` | 中 | M |

**另外 95 个 `longhands` 记录未找到内建展开/消费入口**。证据边界为完整的 dispatcher/reset 集合 `htmlcss/shorthand.go:13`、`:111` 及 `interpret()` 主路径 `htmlcss/compute.go:985`；raw 保存未知属性不是支持。下面逐项列名；各族的通用规范要求为 `css-cascade-5#shorthand`，没有逐项核实的新草案专属章节明确标注。

| 缺失名称，花括号展开为独立名称 | 规范出处 | Blink 记录，均 BSD | 影响 | 量 |
|---|---|---|---|---|
| `font-variant`、`font-synthesis` | `css-fonts-4#font-variant-prop、#font-synthesis` | `B/css_properties.json5:9984`、`:9997` | 高/中 | M |
| `place-content`、`place-items`、`place-self` | `css-align-3#align-justify-content、#place-items-property、#self-alignment` | `B/css_properties.json5:10015`、`:10020`、`:10025` | 高 | S/M |
| `border-image` | `css-backgrounds-3#border-image` | `B/css_properties.json5:9486` | 中 | M/L |
| `border-{top,right,bottom,left}-radius` | `css-cascade-5#shorthand`；专属新草案章节未核实 | `B/css_properties.json5:9456`、`:9565`、`:9595`、`:9632` | 低 | M |
| `border-{block,inline}-{start,end}-radius` | 同上 | `B/css_properties.json5:9402`、`:9423`、`:9511`、`:9532` | 中 | M |
| `contain-intrinsic-size` | `css-cascade-5#shorthand`；专属章节未核实 | `B/css_properties.json5:9699` | 中 | M |
| `overscroll-behavior` | 同上 | `B/css_properties.json5:10150` | 中 | M |
| `scroll-margin`、`scroll-margin-{block,inline}` | 同上 | `B/css_properties.json5:10294`、`:10299`、`:10304` | 中 | M |
| `scroll-padding`、`scroll-padding-{block,inline}` | 同上 | `B/css_properties.json5:10309`、`:10317`、`:10322` | 中 | M |
| `page-break-{after,before,inside}`、`-webkit-column-break-{after,before,inside}` | `css-cascade-5#aliasing`；分页专属章节未核实 | `B/css_properties.json5:10178`、`:10183`、`:10189`、`:10373`、`:10378`、`:10383` | 中 | M/L |
| `column-rule`、`row-rule` | `css-cascade-5#shorthand`；gap decorations 专属章节未核实 | `B/css_properties.json5:10388`、`:10395` | 中/低 | M/L |
| `{column,row}-rule-inset` | 同上 | `B/css_properties.json5:10260`、`:10266` | 低 | M |
| `{column,row}-rule-inset-{cap,end,start,junction}` | 同上 | `B/css_properties.json5:9659`、`:10199` 及紧邻记录 | 低 | M |
| `rule`、`rule-break`、`rule-color`、`rule-width`、`rule-style`、`rule-visibility-items` | 同上 | `B/css_properties.json5:10219`、`:10226`、`:10231`、`:10279`、`:10284`、`:10289` | 低 | L |
| `rule-inset`、`rule-inset-{cap,junction,end,start}` | 同上 | `B/css_properties.json5:10236`、`:10242`、`:10248`、`:10254`、`:10272` | 低 | M |
| `corner-shape`、`corner-{top,right,bottom,left}-shape`、`corner-{block,inline}-{start,end}-shape` | `css-cascade-5#shorthand`；corner 专属章节未核实 | `B/css_properties.json5:9715` 至 `:9779` 各命名记录 | 低/中 | L |
| `corner`、`corner-{top,right,bottom,left}`、`corner-{top,bottom}-{left,right}`、`corner-{start,end}-{start,end}`、`corner-{block,inline}-{start,end}` | 同上 | `B/css_properties.json5:9789` 至 `:9941` 各命名记录 | 低/中 | L |
| `animation-range`、`scroll-timeline`、`view-timeline` | `css-cascade-5#shorthand`；timeline 专属章节未核实 | `B/css_properties.json5:9335`、`:10327`、`:10351` | 中 | L |
| `timeline-trigger`、`timeline-trigger-activation-range`、`timeline-trigger-active-range` | 同上 | `B/css_properties.json5:10450`、`:10462`、`:10472` | 低 | L |
| `offset`、`position-try` | `css-cascade-5#shorthand`；专属章节未核实 | `B/css_properties.json5:10127`、`:10194` | 中 | L |
| `text-box`、`text-spacing`、`text-emphasis`、`-webkit-text-stroke` | `css-cascade-5#shorthand`；各专属章节未逐项核实 | `B/css_properties.json5:6374`、`:6651`、`:10445`、`:10482` | 中 | M/L |
| `marker`、`-webkit-mask-box-image` | 同上 | `B/css_properties.json5:10122`、`:10424` | 低/中 | M/L |
| `interest-delay`、`grid-lanes` | 同上；实验特性专属章节未核实 | `B/css_properties.json5:4063`、`:10049` | 低 | L |
| `-alternative-line-clamp-shorthand`、`-alternative-webkit-line-clamp-shorthand` | Blink 内部 alternative 记录，不应直接当作需公开实现的 CSS 名称 | `B/css_properties.json5:7747`、`:7790` | 低 | 未定 |

`all` 不在上述 149 条内，其缺失已单独列出。legacy aliases 如 `grid-gap`、`grid-row-gap`、`grid-column-gap`、`word-wrap` 也不能遗漏；它们需要先规范化名称，不能依靠消费者固定覆盖顺序。证据为 `htmlcss/grid.go:421`、`htmlcss/compute.go:1393`；Blink `B/css_properties.json5:11280`（BSD）；规范 `css-cascade-5#aliasing`。

## 2.5 Custom properties、变量与注册

| 特性 | 规范出处 | 现状及证据 | Blink 实现，均 BSD | 影响 | 量 |
|---|---|---|---|---|---|
| case-sensitive custom property 名称 | `css-variables-1#defining-variables、#syntax` | **部分**：普通声明保留大小写；keyframes 却 lower-case；Go registry 也 lower-case 名称；`htmlcss/css.go:1443`，`htmlcss/anim.go:48`，`htmlcss/extend.go:108` | `B/parser/css_parser_impl.cc:3482` | 高 | S/M |
| 任意合法 token 序列 | `css-variables-1#syntax` | **有偏差**：string 保存，没有完整 bad token、未配对括号、顶层 `!` 检查；`htmlcss/css.go:1432` | `B/parser/css_property_parser.cc:237`；`B/css_variable_data.cc:88` | 高 | L |
| custom properties 的值不得提前计算 | `css-variables-1#syntax`，Unresolved token stream | **有偏差**：parseDeclarations 对包括 custom properties 的全部 value 先替换 viewport units / light-dark；`htmlcss/css.go:1459` | `B/css_variable_data.cc:88`，保留原始 token 信息 | 高 | M |
| 普通继承 | `css-variables-1#defining-variables` | **部分**：父表复制/共享，父值先计算再继承，基本方向正确；但受 token 与注册语义缺口影响；`htmlcss/vars.go:31` | `B/resolver/style_cascade.cc:1357` | 高 | M |
| guaranteed-invalid 与合法空值 | `css-variables-1#guaranteed-invalid` | **部分**：map lookup 的 bool 可区分缺失和合法空字符串，`initial` 删除条目；没有独立值类型；`htmlcss/vars.go:52`、`:108`、`:165` | `B/resolver/style_cascade.cc:1383` | 高 | M |
| custom property CSS-wide keywords | `css-variables-1#defining-variables`；`css-cascade-5#defaulting-keywords` | **有偏差**：只以大小写敏感的 literal 处理 initial/inherit/unset；未正确处理 revert/layer；`htmlcss/vars.go:50` | `B/resolver/style_cascade.cc:1395`、`:1532` | 高 | M |
| `var()` 识别与 token 保真 | `css-variables-1#using-variables`；`css-values-5#substitution` | **有偏差**：小写 substring 替换会处理引号中的文本，并可把相邻 token 拼成新 dimension；`htmlcss/vars.go:136`。如 `var(--n)px` 不应靠文本拼接形成 length。 | `B/resolver/style_cascade.cc:1113`、`:1668` | 高 | L |
| fallback、空 fallback、多逗号 | `css-variables-1#using-variables` | **部分**：支持递归 fallback、空 fallback、多逗号；函数参数分隔仍不是 token grammar；`htmlcss/vars.go:161`、`:187` | `B/resolver/style_cascade.cc:2102` | 高 | M |
| 循环及 fallback 中循环 | `css-variables-1#using-variables`；`css-values-5#substitution` | **有偏差**：发现 visiting 只返回 false，允许内部 fallback“救活”自循环，例如 `--a:var(--a,red)`；没有把整个循环上下文标为 cyclic；`htmlcss/vars.go:108`、`:164` | `B/resolver/style_cascade.cc:1366`、`:1383` | 高 | M |
| nested variable-name substitution | pinned `css-variables-1#using-variables`，规范示例 `:768` | **缺失**：第一个参数直接作为字符串查名，不能处理 `var(var(--name))`；`htmlcss/vars.go:162` | `B/resolver/style_cascade.cc:1668` | 中 | M |
| invalid at computed-value time | `css-values-5#invalid-substitution` | **部分**：无法替换的普通声明被丢弃；结果正确性依赖缺失字段的默认行为，不是统一 unset；`htmlcss/vars.go:78`、`htmlcss/compute.go:1018` | `B/resolver/style_cascade.cc:1414` | 高 | L |
| shorthand pending substitution | `css-values-5#substitution-in-shorthands` | **部分**：物理 shorthand 的常见变量用法可工作，但没有每个 longhand 的 pending 值；逻辑 shorthand 在 substitution 前展开会失效；`htmlcss/compute.go:918`、`:993`、`htmlcss/shorthand.go:359` | `B/parser/css_property_parser.cc:251`；`B/resolver/style_cascade.cc:1452` | 高 | L |
| 长替换限制 | `css-values-5#long-substitution` | **部分**：有合理的 64 KiB 输出上限，值得保留；不替代递归/工作预算；`htmlcss/vars.go:13`、`:173` | `B/resolver/style_cascade.cc:1113` | 中/高 | M |
| animation-tainted / attr-tainted | `css-variables-1#using-variables`；`css-values-5#attr-security` | **缺失**：变量只存 string；keyframes custom value 无 taint；`htmlcss/vars.go:99`、`htmlcss/anim.go:48` | `B/css_variable_data.cc:88`；`B/resolver/style_cascade.cc:1148` | 中/高 | M/L |
| registered syntax、initial、inheritance、unit cycles | API 规范本地缺失，**专属规范未核实**；`css-values-5#invalid-substitution` | **部分/有偏差**：`PropertyDef` 没有 syntax；sheet registration 只补字符串默认值，不能做 typed computation、类型失效或 font-size/line-height cycle；`htmlcss/extend.go:96`、`htmlcss/compute.go:926` | `B/property_registration.cc:112`；`B/resolver/style_cascade.cc:1375` | 高 | L |
| `CSS.registerProperty()` | API 规范本地缺失，**规范细节未核实** | **缺失**：浏览器仅提供 no-op；Go `RegisterProperty()` 是不同扩展 API；`R/internal/js/prelude_web.js:1072`，`htmlcss/extend.go:103` | `B/property_registration.cc:194` | 高 | M/L |
| Variables 2 自定义单位 | `css-variables-2#variable-units` | **缺失**：length parser 与变量替换器无 dashed unit 处理；`htmlcss/values.go:341`、`htmlcss/vars.go:136` | 当前 Blink 是否实现该 pinned 草案特性：**未核实** | 低 | M，依赖 typed arithmetic |

## 2.6 单位、数学函数、百分比及计算阶段

### 长度单位

| 特性 | 规范出处 | 现状及证据 | Blink 实现（BSD） | 影响 | 量 |
|---|---|---|---|---|---|
| `px`、`pt` | `css-values-4#absolute-lengths` | **换算部分完整**：pt=96/72 px；语法合法性仍受通用问题影响；`htmlcss/values.go:360` | `B/properties/css_parsing_utils.cc:1300` | 高 | S |
| `cm`、`mm`、`Q`、`in`、`pc` | 同上 | **缺失**：没有对应 suffix；`htmlcss/values.go:360` | `B/properties/css_parsing_utils.cc:1312` | 中 | S |
| `em` | `css-values-4#font-relative-lengths` | **部分**：通常按给定 font size；font size≤0 强制改 16，使显式零字体上下文错误；`htmlcss/values.go:367` | `B/css_to_length_conversion_data.cc:376` | 高 | M |
| `rem` | 同上 | **部分**：longhand 主路径有 root size；shorthand 展开的 font-size 错过处理；带引号 value 的 rewrite 整体跳过；`htmlcss/values.go:324`，`htmlcss/compute.go:999`、`:1006`、`:1195` | `B/css_to_length_conversion_data.cc:381` | 高 | M |
| `ex` | 同上 | **部分**：读取 XHeight，有 0.5em fallback；font-size 自身的 ex 被跳过，没有按父 font 计算；`htmlcss/font_units.go:36`，`htmlcss/compute.go:1253` | `B/css_to_length_conversion_data.cc:95` | 中/高 | M |
| `ch` | 同上 | **部分**：测量 `0` advance；同样缺 font-size 上的父字体语义，字体特征及书写方向不完整；`htmlcss/font_units.go:32`，`htmlcss/compute.go:1261` | `B/css_to_length_conversion_data.cc:117` | 高 | M |
| `cap` | 同上 | **有偏差**：固定 `ex*1.4`，不是 cap-height 或规范 fallback；`htmlcss/font_units.go:57` | `B/css_to_length_conversion_data.cc:169` | 中 | M |
| `ic` | 同上 | **有偏差**：始终用 font size，不测“水”的 inline advance；`htmlcss/font_units.go:55` | `B/css_to_length_conversion_data.cc:139` | 中 | M |
| `rex` | 同上 | **缺失**；`htmlcss/font_units.go:17`、`htmlcss/values.go:360` | `B/css_to_length_conversion_data.cc:106` | 中 | M |
| `rch` | 同上 | **缺失**；同上 | `B/css_to_length_conversion_data.cc:128` | 中 | M |
| `rcap` | 同上 | **缺失**；同上 | `B/css_to_length_conversion_data.cc:180` | 中 | M |
| `ric` | 同上 | **缺失**；同上 | `B/css_to_length_conversion_data.cc:154` | 中 | M |
| `lh` | 同上 | **缺失**；`htmlcss/values.go:360` | `B/css_to_length_conversion_data.cc:202` | 高 | M |
| `rlh` | 同上 | **缺失**；同上 | `B/css_to_length_conversion_data.cc:213` | 中/高 | M |
| `vw/vh/vmin/vmax` | `css-values-4#viewport-relative-lengths` | **部分**：parse-time regex 转 px；字符串、URL、custom property 内也可能被改写；`htmlcss/viewport_units.go:54`，`htmlcss/css.go:1460` | `B/css_to_length_conversion_data.cc:486` | 高 | M |
| `vi/vb` | 同上 | **有偏差**：固定 vi=width、vb=height；`htmlcss/viewport_units.go:69` | `B/properties/css_parsing_utils.cc:1300`；writing-mode 先处理见 `B/resolver/style_cascade.cc:640` | 中 | M |
| `svw/svh/svi/svb/svmin/svmax` | 同上，`#viewport-variants` | **有偏差**：s 前缀不改变 viewport；`htmlcss/viewport_units.go:54`、`:69` | `B/css_to_length_conversion_data.cc:224`、`:496` | 高，移动端 | M |
| `lvw/lvh/lvi/lvb/lvmin/lvmax` | 同上 | **部分**：与唯一 viewport 等同，缺独立 large size；同上 | `B/css_to_length_conversion_data.cc:506` | 中 | M |
| `dvw/dvh/dvi/dvb/dvmin/dvmax` | 同上 | **有偏差**：没有独立 dynamic viewport 状态；同上 | `B/css_to_length_conversion_data.cc:516` | 高，移动端 | M |
| `cqw/cqi` | `css-conditional-5#container-lengths` | **部分**：最近标记容器的单一 width，不按每个查询轴选择容器；`htmlcss/container_queries.go:234` | `B/css_to_length_conversion_data.cc:49`、`:538` | 高 | M/L |
| `cqh/cqb` | 同上 | **有偏差**：容器 height 未追踪，使用 viewport height；`htmlcss/container_queries.go:242`、`:258` | `B/css_to_length_conversion_data.cc:543` | 高 | M/L |
| `cqmin/cqmax` | 同上 | **有偏差**：组合的 height 仍是 viewport，且缺轴合格性；`htmlcss/container_queries.go:260` | `B/css_to_length_conversion_data.cc:49`、`:538` | 中/高 | M |
| 单位科学计数、字符串隔离 | `css-syntax-3#consume-numeric-token` | **有偏差**：font/viewport/container regex 不支持完整 exponent；font/viewport/container 替换未统一跳过 string/URL；`htmlcss/font_units.go:17`、`htmlcss/viewport_units.go:54`、`htmlcss/container_queries.go:206` | `B/parser/css_tokenizer.cc:303`，BSD | 中 | M |

### 数学与替换函数

| 特性 | 规范出处 | 现状及证据 | Blink 实现，均 BSD | 影响 | 量 |
|---|---|---|---|---|---|
| `calc()`、运算符及嵌套 | `css-values-4#calc-func、#calc-syntax` | **部分**：递归下降四则运算；不执行完整 CSS token/空白 grammar；`htmlcss/values.go:574`、`:618`、`:677` | `B/css_math_expression_node.cc:4669` | 高 | L |
| typed arithmetic | `css-values-4#calc-type-checking` | **缺失**：所有操作数先转 float32，单位维度丢失；`calc(2px*3px)` 可被当 6px；`htmlcss/values.go:605`、`:646` | `B/css_math_expression_node.cc:1790`，先 `DetermineType` | 高 | L |
| `min()`、`max()` | `css-values-4#comp-func` | **部分**：数值结果计算存在，没有一致类型检查；`htmlcss/values.go:487` | `B/css_math_expression_node.cc:1844` | 高 | M |
| `clamp()` | 同上 | **有偏差**：先夹 min 再夹 max，min>max 时错误偏向 max；不支持端点 none；`htmlcss/values.go:531` | `B/css_math_expression_node.cc:1844`、`:4708` | 高 | S，类型部分 L |
| `round()` | `css-values-4#round-func` | **部分**：四种基本策略；要求两个数值参数，不支持可省 step、line-width 等 pinned 扩展及完整非有限值规则；`htmlcss/values.go:390` | `B/css_math_expression_node.cc:4735`、`:4878` | 中 | M |
| `mod()` | 同上 | **缺失**；`htmlcss/values.go:346` | `B/css_math_expression_node.cc:4739` | 中 | M |
| `rem()` 数学函数 | 同上 | **缺失**，不能与 rem 长度单位混同；同上 | `B/css_math_expression_node.cc:4740` | 中 | M |
| `sin/cos/tan/asin/acos/atan/atan2` | `css-values-4#trig-funcs` | **缺失**；`htmlcss/values.go:346`、`:719` | `B/css_math_expression_node.cc:4713`、`:4744`、`:4850` | 中 | M |
| `pow/sqrt/hypot/log/exp` | `css-values-4#exponent-funcs` | **缺失**；同上 | `B/css_math_expression_node.cc:4721`、`:4865` | 中 | M |
| `abs/sign` | `css-values-4#sign-funcs` | **缺失**；同上 | `B/css_math_expression_node.cc:4748`、`:4901` | 中 | M |
| `e/pi/infinity/-infinity/NaN`、带符号零 | `css-values-4#calc-constants、#calc-error-constants、#calc-ieee` | **缺失/有偏差**：没有 CSS 常量模型；division-by-zero 一律失败；未统一做 finite/range 检查；`htmlcss/values.go:668`、`:798` | `B/css_math_expression_node.cc:4669`；`B/properties/css_parsing_utils.cc:1361` | 中 | M |
| integer 中的数学表达式 | `css-values-4#calc-type-checking` | **缺失/部分**：order/z-index 直接 `Atoi`，不能按数学结果取整；`htmlcss/compute.go:1515`、`:1705` | `B/css_math_expression_node.cc:1790`；具体 integer consumer 未核实 | 中 | M |
| `attr()` | `css-values-5#attr-notation、#attr-substitution、#attr-security` | **部分**：只在 content 拼接取 attribute；不实现 typed attr、fallback 或通用属性 substitution；`htmlcss/compute.go:680`、`:985` | `B/resolver/style_cascade.cc:2397` | 高 | L |
| `env()` | `css-env-1#env-function` | **缺失**：无环境变量替换；`htmlcss/vars.go:136`、`htmlcss/values.go:346` | `B/resolver/style_cascade.cc:2356` | 高，safe area 等 | M/L |
| `progress()`、tree-counting、`random()` | `css-values-5#progress、#tree-counting、#random` | **缺失**；函数 dispatcher 无入口；`htmlcss/values.go:346` | `B/css_math_expression_node.cc:4680`、`:4691`、`:4753`；部分受 flag 控制 | 中/低 | M/L |
| `if()`、`inherit()`、`ident()` | `css-values-5#if-notation、#inherit-notation、#ident` | **缺失**：变量替换只识别 var；`htmlcss/vars.go:136` | `B/resolver/style_cascade.cc:1687`、`:1703`、`:1707` | 中 | L |
| `calc-mix/transform-mix/*-interpolate/mix/first-valid/cycle/random-item` | `css-values-5#mixing、#interpolation-notation、#value-insert、#random-item` | **缺失**：无对应入口；`htmlcss/values.go:346`、`htmlcss/vars.go:136`。 | 各函数在当前 Blink 的实现/flag：**未核实** | 低/中 | L |

`clamp(100px,20px,10px)` 的规范结果是 100px；当前源码返回 10px。证据为 `htmlcss/values.go:535`；规范 `css-values-4#comp-func`，`:3320`；Blink `B/css_math_expression_node.cc:1844`（BSD）。运行复现未核实。

### 百分比及 computed / used / resolved value

| 特性 | 规范出处 | 现状及证据 | Blink 实现 | 影响 | 量 |
|---|---|---|---|---|---|
| width/height 百分比保留 | `css-sizing-3#preferred-size-properties`；`css-values-4#calc-computed-value` | **部分**：有比例+offset，以及 widthExpr/heightExpr；但零百分比被降成绝对零，计算阶段丢失百分比类型；`htmlcss/compute.go:1592`、`:2288` | `B/resolver/style_builder_converter.cc:2074`；`platform/geometry/length.h:116`（LGPL） | 高 | L |
| min/max 百分比与 calc | `css-sizing-3#min-size-properties、#max-size-properties` | **部分**：纯正百分比保留；没有统一 calc/非线性表达式存储；`htmlcss/compute.go:1614` | `B/resolver/style_builder_converter.cc:2143`、`:2174`，BSD | 高 | L |
| margin 百分比基准 | `css-box-3#margin-physical` | **部分**：已有 layout-time 按 containing width 重算，应保留；ComputedStyle 中仍先按 0 计算，宿主 getter 读的是这个旧字段；`htmlcss/el.go:2833`、`htmlcss/compute.go:2335`，`R/internal/js/window.go:517` | `B/css_computed_style_declaration.cc:387`，LGPL | 高 | M/L |
| padding 百分比基准 | `css-box-3#padding-physical` | **有偏差**：与 margin 一样先用 ref=0，但没有对应的相对 padding 重算入口；`htmlcss/compute.go:1566`、`:2335`，`htmlcss/apply.go:551` | `B/resolver/style_builder_converter.cc:2074`（BSD）；`B/css_computed_style_declaration.cc:387`（LGPL） | 高 | L |
| inset 混合百分比表达式 | `css-position-3#inset-shorthands`；`css-values-4#calc-computed-value` | **部分**：纯百分比或绝对值；`calc(50% + 10px)` 落入 ref=0 的计算，未保留两部分；`htmlcss/compute.go:1521` | `B/resolver/style_builder_converter.cc:2122`，BSD | 高 | M |
| flex-basis auto/content/0/0% | `css-flexbox-1#flex-basis-property` | **有偏差**：auto 与 content 合成一个 bool；0% 失去百分比类型；HasFlexBasis 未作为独立 basis presence 传入布局；`htmlcss/compute.go:1692`、`htmlcss/apply.go:628` | `B/resolver/style_builder_converter.cc:2143`（BSD）；`platform/geometry/length.h:116`（LGPL） | 高 | L |
| font-size 百分比 | `css-fonts-4#font-size-prop` | **部分**：通常相对父 font-size 计算；font shorthand rem 和 font metric units 路径不同；`htmlcss/compute.go:1170`、`:1253` | `B/css_to_length_conversion_data.cc:84`，BSD | 高 | M |
| line-height number/length/%/normal | `css-inline-3#line-height-property` | **部分**：number 与 length 的继承区别已有，显式零用 -1；但后续序列化把零报 normal；`htmlcss/compute.go:1266`，`R/internal/js/window.go:521` | `B/resolver/style_builder_converter.cc:2213`，BSD | 高 | M |
| text-indent 百分比 | `css-text-4#text-indent-property` | **有偏差**：按 font-size 作为 pctRef，而不是 block inline size，并提前转绝对值；`htmlcss/compute.go:1326` | `B/css_properties.json5:6558`（BSD）；通用长度转换 `B/resolver/style_builder_converter.cc:2074` | 中/高 | M |
| letter/word-spacing 百分比 | `css-text-4#letter-spacing-property、#word-spacing-property` | **部分**：立即按 fs 计算；pinned 规范区分 computed percentage 与 used font-size；`htmlcss/compute.go:1301` | `B/css_properties.json5:4280`、`:8414`（BSD）；完整新百分比 consumer 未核实 | 中 | M |
| background/mask position、radius、transform 百分比 | `css-backgrounds-3#background-position、#border-radius`；`css-masking-1#the-mask-position`；`css-transforms-2#individual-transforms` | **部分**：存在 lenPct/box-time 计算，方向正确；各自独立实现，未形成通用 computed value；`htmlcss/masking.go:109`、`:163`，`htmlcss/background.go:80`，`htmlcss/effects.go:381` | `B/resolver/style_builder_converter.cc:2074`、`:3331`，BSD | 高 | L |
| `getComputedStyle()` resolved values | `cssom-1#resolved-values`；`§getComputedStyle()` 算法 `:3382` | **有偏差**：部分 typed 字段、部分原始字符串、部分初始值表拼接；width/height 直接返回 border-box rect，没有统一适用条件；伪元素参数未处理；`R/internal/js/window.go:374`、`:449`、`:493`、`:537` | `B/css_computed_style_declaration.cc:337`，LGPL | 高 | L |
| 所有支持 longhand 的默认输出 | 同上 | **部分**：宿主已有有限 fallback 表，所以“所有 unset 都返回空”已不准确；但 font-weight 等未列入时仍可能空，继承 raw 缺失也不正确；`R/internal/js/window.go:537`、`:547`，`htmlcss/extend.go:164` | `B/css_computed_style_declaration.cc:353`、`:387`，LGPL | 高 | M/L |

## 2.7 支持属性的 inheritance / initial 对照

以下列出已找到内建消费者的属性族，包含动态构造的 physical/logical 名称及别名。shorthand 的 initial/inheritance 均由其子属性决定，已在上一节完整列出。

`I` 表示继承，`N` 表示不继承。**普通默认外观近似正确，不代表 `initial/inherit/unset` 正确**：后二者仍受 `htmlcss/extend.go:395`、`:410`、`:428` 的公共缺陷影响。Blink 的集中元数据与独立 ApplyInitial/ApplyInherit 见 `B/css_properties.json5:174`、`B/resolver/style_builder.cc:104`（BSD）；规范 `css-cascade-5#initial-values、#inheriting、#defaulting-keywords`。

| 属性，名称族逐项展开 | 规范 / Blink initial、inheritance 证据 | htmlcss 对照 |
|---|---|---|
| `color` | `css-color-4#the-color-property`；I，CanvasText；`B/css_properties.json5:1443`（BSD，内部默认黑） | 黑色起点，继承字段存在；系统色初始环境简化；`htmlcss/compute.go:1020`、`:1071` |
| `font-family` | `css-fonts-4#font-family-prop`；I，UA 决定；`B/css_properties.json5:1498`（BSD） | 只保存选出的 family；`initial` 没有初始表条目，可能继续继承；`:1025`、`:1247`，`htmlcss/extend.go:410` |
| `font-size` | `css-fonts-4#font-size-prop`；I，medium；`B/css_properties.json5:1578`（BSD） | 固定 16px/关键字表；显式零到字体底层被默认成 14；`htmlcss/compute.go:1072`、`:1170`，`internal/typeset/font_registry.go:143` |
| `font-weight` | `css-fonts-4#font-weight-prop`；I，normal；`B/css_properties.json5:1775`（BSD） | 起点 normal、字段继承；`:1023`、`:1074`、`:1241` |
| `font-style` | `css-fonts-4#font-style-prop`；I，normal；`B/css_properties.json5:1647`（BSD） | 仅 Italic bool；oblique/角度无法保留；`:1024`、`:1244` |
| `font-variant-ligatures`、`font-feature-settings` | `css-fonts-4#font-variant-ligatures-prop、#font-feature-settings-prop`；I，normal；`B/css_properties.json5:1671`、`:1852`（BSD） | 继承 slice；对应 initial 已登记，但 font shorthand 不完整重置；`:1037`、`:1316`，`htmlcss/shorthand.go:117` |
| `line-height` | `css-inline-3#line-height-property`；I，normal；`B/css_properties.json5:4324`（BSD） | 有 number/length 区别及零哨兵；normal/零的序列化错误；`htmlcss/compute.go:62`、`:1266` |
| `direction` | `css-cascade-5#all-shorthand` 例外；I，ltr；`B/css_properties.json5:1480`（BSD） | 字段继承；initial 表没有 ltr，且 logical 映射先于变量；`htmlcss/compute.go:1007`，`htmlcss/extend.go:410` |
| `text-align` | `css-text-4#text-align-property`；I，start；`B/css_properties.json5:6302`（BSD） | 有继承/initial；部分物理与逻辑 keyword 合并为 enum；`htmlcss/compute.go:1030`、`:1292` |
| `letter-spacing`、`word-spacing` | `css-text-4#letter-spacing-property、#word-spacing-property`；I，normal；`B/css_properties.json5:4280`、`:8414`（BSD） | 数值 0 代表 normal，普通继承存在；`:1033`、`:1301` |
| `text-indent` | `css-text-4#text-indent-property`；I，0；`B/css_properties.json5:6558`（BSD） | 数值继承，但百分比基准错误；`:1035`、`:1326` |
| `text-transform` | `css-text-4#text-transform-property`；I，none；`B/css_properties.json5:6671`（BSD） | 字符串字段继承；`:1031`、`:1408` |
| `white-space`；隐含 `white-space-collapse` | `css-text-4` White Space Shorthand；I 子属性，normal=collapse+wrap；`B/css_properties.json5:8282`（BSD） | 旧 shorthand bool 模型；缺独立 collapse longhand；`:1049`、`:1367` |
| `text-wrap-mode`、`text-wrap-style` | `css-text-4#text-wrap-mode、#text-wrap-style`；I，wrap/auto；`B/css_properties.json5:8314`、`:8328`（BSD） | bool 继承；pretty/stable 等值被合并；`:1050`、`:1381` |
| `overflow-wrap` / `word-wrap`、`word-break` | `css-text-4#overflow-wrap-property、#word-break-property`；I，normal；`B/css_properties.json5:5015`、`:8400`、`:11280`（BSD） | 三者共用 BreakWord；initial 缺登记，且固定遍历顺序不是别名级联；`:1054`、`:1393` |
| `hyphens` / `-webkit-hyphens` | `css-text-4#hyphens-property`；I，manual；`B/css_properties.json5:4095`（BSD） | manual/none 同为 false；initial 可继续继承 auto；`:1047`、`:1082` |
| `visibility` | `css-cascade-5#inheriting`；I，visible；`B/css_properties.json5:7044`（BSD） | `Hidden` 不在继承复制中；hidden/collapse 合并；CSS-wide inherit 删除声明后也不能恢复继承；`:1018`、`:1159` |
| `text-shadow` | `css-text-decor-4#text-shadow-property`；I，none；`B/css_properties.json5:6603`（BSD） | 普通继承存在，但 initial 未登记，删除声明后继续复制父阴影；`:1068`、`:1490`，`htmlcss/extend.go:410` |
| `text-underline-offset` | `css-text-decor-4#underline-offset`；I，auto；`B/css_properties.json5:6695`（BSD） | 有 Has 标记及普通继承；initial 未登记；`:1039`、`:1361` |
| `cursor` | `css-ui-4#cursor`；I，auto；`B/css_properties.json5:3455`（BSD） | 普通继承；auto 是“交还 native widget”，initial 在公共阶段删除后可能继续继承；`:1059`、`:1123` |
| `pointer-events` | `css-ui-4#pointer-events-control`；I，auto；`B/css_properties.json5:5379`（BSD） | 继承 PointerNone，但未登记初始值；`:1066`、`:1136` |
| `user-select` / `-webkit-user-select` | `css-ui-4#content-selection`：**规范 N、auto**；`B/css_properties.json5:8261`：**Blink I**（BSD） | 模仿 Blink 的继承，但用 bool 合并 auto/text/all/contain；这是规范与 Blink 本身的差异，需明确兼容策略；`:1063`、`:1146` |
| `accent-color` | `css-ui-4` Accent Color propdef `:2722`；I，auto；`B/css_properties.json5:1420`（BSD） | Has 标记和普通继承存在；initial 未登记；`:1040`、`:1214` |
| `scrollbar-color` | `css-scrollbars-1#scrollbar-color`；I，auto；`B/css_properties.json5:5657`（BSD） | 普通继承，有 auto 重置分支；initial 未登记；`:1042`、`:1227` |
| `caret-color` | `css-ui-4#caret-color`；I，auto；`B/css_properties.json5:3095`（BSD） | 仅 contenteditable 绘制时读本元素 raw，没有普通继承；`htmlcss/edit_view.go:482` |
| `list-style-type` | `css-lists-3` Type of Marker propdef `:380`；I，disc；`B/css_properties.json5:4392`（BSD） | 有普通继承，但 UA/tag/type attribute 又在 interpret 内覆盖，不全经过级联；`htmlcss/compute.go:1069`，`htmlcss/counters.go:43` |
| `list-style-image`、`list-style-position` | `css-lists-3#list-style-position-property` 及 Image Marker propdef `:325`；I，none/outside；`B/css_properties.json5:4362`、`:4381`（BSD） | 仅出现在 reset 名单，没有完整消费者；**缺失**；`htmlcss/shorthand.go:128`、`htmlcss/counters.go:77` |
| `border-collapse`、`border-spacing`、`caption-side` | `css-tables-3#border-collapse-property、#border-spacing-property、#caption-side-property`；I，separate/0 0/top；`B/css_properties.json5:2566`、`:9615`、`:3073`（BSD） | raw 不自动继承；spacing 只取一个值；caption-side 仅直接读 caption inline style，绕过 stylesheet cascade；`htmlcss/table.go:127`、`:599`、`:808` |
| `display` | `css-cascade-5#initial-values`；N，inline；`B/css_properties.json5:3521`（BSD） | 无声明时用 tag/UA；initial 有 inline；list-item 被改成 block+flag；`htmlcss/compute.go:1087` |
| `position`、`top/right/bottom/left`；`inset-{block,inline}-{start,end}` | `css-position-3#position-property、#inset-shorthands`；N，static/auto；`B/css_properties.json5:5393`、`:6750`、`:5553`、`:2956`、`:4257`（BSD） | 有 HasInset 区分显式零；logical 仅水平映射；`:1507`、`:1521`，`htmlcss/shorthand.go:345` |
| `z-index` | `css-cascade-5#initial-values`；N，auto；`B/css_properties.json5:8438`（BSD，另有 auto 状态） | `ZIndexSet` 可区分 0/auto；`:1515` |
| `float`、`clear` | `css-logical-1#float-clear`；N，none；`B/css_properties.json5:3755`、`:3123`（BSD） | inline-start/end 固定映射 left/right，未依据 direction；`:1100` |
| `width/height`、`inline-size/block-size` | `css-sizing-3#preferred-size-properties`；N，auto；`B/css_properties.json5:8356`、`:4021`、`:8458`、`:8473`（BSD） | 明确零已有 HasWidth/Height；非线性表达式另存 string；logical 仅水平；`:1592`，`htmlcss/shorthand.go:337` |
| `min-{width,height,inline-size,block-size}` | `css-sizing-3#min-size-properties`；N，auto；`B/css_properties.json5:4668`、`:4695`、`:8488`（BSD） | 数值零无法在字段层区分 auto；webCompat 从 raw 补 FlexAutoMin；`:1614`，`htmlcss/apply.go:593` |
| `max-{width,height,inline-size,block-size}` | `css-sizing-3#max-size-properties`；N，none；`B/css_properties.json5:4620`、`:4644`、`:8521`（BSD） | 0 表示 none，显式 0 改为 1/1024；`:1628`、`:2892` |
| `box-sizing`、`aspect-ratio` | `css-sizing-3#specifying-sizes`；N，content-box/auto；`B/css_properties.json5:3008`、`:2168`（BSD）；aspect-ratio 专属规范章节未核实 | box sizing 有字符串；aspect ratio 用 0 合并 auto/无值；`:1591`、`:1643` |
| `margin-{top,right,bottom,left}`、`padding-{top,right,bottom,left}`，以及两者 `{block,inline}-{start,end}` | `css-box-3#margin-physical、#padding-physical`；`css-logical-1#margin-properties、#padding-properties`；N，0；`B/css_properties.json5:4410`、`:4436`、`:4463`、`:4490`、`:5252`（BSD） | 数值 Insets；margin auto 另有 flags；百分比及非法 padding 问题见前表；`:1566`，`htmlcss/shorthand.go:416` |
| `border-{top,right,bottom,left}-{width,style,color}`，以及 `{block,inline}-{start,end}-{width,style,color}` | `css-backgrounds-3#border-width、#border-style、#border-color`；`css-logical-1#border-properties`；N，medium/none/currentColor；`B/css_properties.json5:2811`、`:2888`、`:2911`（BSD） | webCompat 有各边暂存，但最终 style 只留一个；普通模式初始行为不同；`:1962`、`:2050`、`:2147` |
| `border-{top-left,top-right,bottom-right,bottom-left}-radius` | `css-backgrounds-3#border-radius`；N，0；`B/css_properties.json5:2838`（BSD，其他 corner 同族） | 多套半径表示并存；`:2168`，`htmlcss/masking.go:26` |
| `outline-width/style/color` | `css-ui-4#outline-width、#outline-style、#outline-color`；规范 medium/none/**auto**；Blink width=3、style=none、color=currentColor：`B/css_properties.json5:4923`、`:4959`、`:4985`（BSD） | 默认 width 3、style none、color 当前文本色；规范与 Blink 初始 color 差异应单列；`:1751` |
| `background-color/image/size/repeat/origin/clip`、`background-position` | `css-backgrounds-3#backgrounds` 各属性 propdef；N，transparent/none/auto/repeat/padding-box/border-box/0% 0%；`B/css_properties.json5:2251`、`:2270`、`:2302`、`:2323`、`:2379`、`:2393`、`:9362`（BSD） | 颜色/image 有 typed 字段；几何多在 raw；clip 只部分消费；background-attachment 只有 reset 名称，未实现；`:1412`，`htmlcss/background.go:11`，`htmlcss/el.go:7470` |
| `opacity` | `css-color-4` Opacity propdef `:677`；N，1；`B/css_properties.json5:4858`（BSD） | HasOpacity 已区分显式零；El 有绘制补偿；不能再笼统判“opacity:0 无效”；`:1464`，`htmlcss/el.go:5860` |
| `transform/transform-origin/translate/rotate/scale` | `css-transforms-1` propdef `:379`、`:420`；`css-transforms-2#individual-transforms`；N，none/50% 50%/none/none/none；`B/css_properties.json5:6796`、`:6826`、`:6856`、`:6876`、`:6893`（BSD） | 有 2D consumer，none 多为 nil；origin 依附 transform 对象；`:1469`、`:1500`，`htmlcss/effects.go:381` |
| `filter`、`backdrop-filter` / `-webkit-backdrop-filter`、`clip-path` / `-webkit-clip-path`、`clip`、`box-shadow` | `css-cascade-5#initial-values`；各效果专属章节未全部核实；N，none/none/none/auto/none；`B/css_properties.json5:3637`、`:2182`、`:3151`、`:3134`、`:2988`（BSD） | 有 consumer，主要 nil/HasShadow 表示；显式 inherit 仍重用 raw；`:1455`、`:1480`、`:1510` |
| `mask-image/size/repeat/origin/mode`、`mask-position` 及已有 `-webkit-` alias | `css-masking-1#the-mask-image、#the-mask-size、#the-mask-repeat、#the-mask-origin、#the-mask-mode、#the-mask-position`；N，none/auto/repeat/border-box/match-source/0% 0%；`B/css_properties.json5:7854`、`:7894`、`:7910`、`:7947`、`:7960`、`:10435`（BSD） | 第一层、部分默认几何，match-source 近似 alpha；alias 固定优先级；`htmlcss/masking.go:627` |
| `text-decoration-line/style/color/thickness` | `css-text-decor-4#text-decoration-line-property、#text-decoration-style-property、#text-decoration-color-property、#text-decoration-thickness-property`；N，none/solid/currentColor/auto；`B/css_properties.json5:6417`、`:6441`、`:6522`、`:6537`（BSD） | line bool；thickness 的 auto/from-font/0 合并；`:1331`、`:1353` |
| `text-overflow` | `css-overflow-3#text-overflow`；N，clip；`B/css_properties.json5:6589`（BSD） | 仅 Ellipsis bool；`:1405` |
| `overflow-x/y` | `css-overflow-3#overflow-control`；N，visible；`B/css_properties.json5:5059`、`:5084`（BSD） | hidden/clip、auto/scroll 合并；可见轴的双向计算不对称；`:1910`、`:1938` |
| `flex-direction/wrap/grow/shrink/basis`、`order` | `css-flexbox-1#flex-direction-property、#flex-wrap-property、#flex-grow-property、#flex-shrink-property、#flex-basis-property、#order-property`；N，row/nowrap/0/1/auto/0；`B/css_properties.json5:3675` 至 `:3755`、`:4883`（BSD） | shrink 缺省以 Has=false 表示；basis 默认受 webCompat 影响，auto/content 合并；direction reverse 也未保留在 Direction 字段；`:1648`、`:1687`、`:1692` |
| `align-items/self/content`、`justify-content/items/self` | `css-align-3#align-justify-content、#align-items-property、#align-self-property、#default-alignment、#self-alignment`；N，normal/auto/normal/normal/legacy/auto；`B/css_properties.json5:2088`、`:2099`、`:2122`、`:4219`、`:4230`、`:4241`（BSD） | 提前折成布局 enum；justify-items 默认 stretch，normal/legacy 的 computed 区别丢失；`:1649`、`:1668` |
| `row-gap/column-gap` 及 `grid-row-gap/grid-column-gap` | `css-align-3#gaps`；N，normal；`B/css_properties.json5:7291`、`:7308`、`:11284`（BSD） | 数值 0 合并 normal；alias 顺序错误；`htmlcss/grid.go:407` |
| `grid-template-{columns,rows,areas}`、`grid-auto-{rows,columns}`、`grid-{column,row}-{start,end}` | `css-grid-2#grid-definition、#placement-shorthands`；N，none/auto/auto；`B/css_properties.json5:3818` 至 `:3999`（BSD） | 布局时解析 raw，缺统一 computed tracks/placement；未实现 grid-auto-flow；`htmlcss/grid.go:15`、`:71` |
| `container-type/name` | `css-conditional-5#container-type、#container-name`；N，normal/none；`B/css_properties.json5:3291`、`:3305`（BSD） | raw consumer；仅 size/inline-size，shorthand 优先级固定；`htmlcss/container_queries.go:14` |
| `column-count/width` | `css-multicol-2` propdef `:876`、`:705`；N，auto；`B/css_properties.json5:7276`、`:7617`（BSD） | 0 表示 auto；count/width 从 raw 读取；`htmlcss/apply.go:1097` |
| `table-layout` | `css-tables-3#table-layout-property`；N，auto；`B/css_properties.json5:6273`（BSD） | bool fixed；`htmlcss/table.go:99` |
| `vertical-align` | `css-inline-3` propdef `:726`；N；完整当前 shorthand/longhand关系未核实；`B/css_properties.json5:6938`（BSD） | 主要关键字映射，length/% 缺少通用 computed 表示；`htmlcss/apply.go:94` |
| `object-fit/position` | `css-images-3#the-object-fit、#the-object-position`；N，fill/50% 50%；`B/css_properties.json5:4739`、`:4750`（BSD） | fit consumer 存在；position 已验证 SVG image 路径，其他路径未全面核实；`htmlcss/el.go:4874`，`htmlcss/svgimage.go:82` |
| `counter-reset/increment/set`、`content` | `css-lists-3#counter-reset、#counter-functions`；N，none；content 专属初始语义未全面核实；`B/css_properties.json5:3319`、`:3416`、`:3429`、`:3442`（BSD） | counter op 列表及 content 拼接存在，语法验证不完整；`htmlcss/counters.go:87`，`htmlcss/compute.go:649` |
| `scrollbar-width/gutter` | `css-scrollbars-1#scrollbar-width`；gutter 专属章节未核实；N，auto；`B/css_properties.json5:5673`、`:5690`（BSD） | width 只区分 none；gutter 主要 root 特殊逻辑；`htmlcss/compute.go:1223`，`htmlcss/el.go:7493` |
| `appearance` / `-webkit-appearance` | `css-ui-4#appearance-switching`；N，none；`B/css_properties.json5:7091`（BSD） | 控件 NoAppearance bool，alias 不统一级联；`htmlcss/apply.go:705` |
| `contain`、`isolation` | `css-contain-2` Containment propdef `:110`；isolation 专属章节未核实；N，none/auto；`B/css_properties.json5:3246`、`:4208`（BSD） | 分别只部分影响 formatting context/stacking；`htmlcss/compute.go:2613`，`htmlcss/apply.go:1094` |
| `animation-name/duration/delay/timing-function/iteration-count/direction/fill-mode/play-state` | `css-animations-1#animation-definition` 及各属性节；N，none/0s/0s/ease/1/normal/none/running；`B/css_properties.json5:983` 至 `:1180`（BSD） | 独立 raw parser；默认值多在 animSpec，不在 ComputedStyle 元数据；`htmlcss/anim.go:280` |
| `transition-property/duration/delay/timing-function` | `css-transitions-1` 各属性节，propdef `:274、:408、:485、:452`；N，all/0s/0s/ease；`B/css_properties.json5:1308` 至 `:1373`（BSD） | 独立 raw parser；只实际动画化三种属性；`htmlcss/anim.go:217`、`:362` |
| `fill`、`stroke` | `B/css_properties.json5:3581`、`:6139`（BSD）：I，black/none；本地 SVG 专属规范**未核实** | 已验证 inline SVG root paint 消费；未通过 ComputedStyle 的普通继承表；SVG 子树内完整 CSS 属性范围未核实；`htmlcss/el.go:4707` |
| `app-region` / `-webkit-app-region`、Go 注册扩展属性 | 非标准/宿主扩展；`B/css_properties.json5:7117`（BSD）仅供对照 | app-region 自定义继承；Go registry 可登记任意名称，不能算标准 property registration；`htmlcss/compute.go:1115`、`htmlcss/extend.go:96` |

# 3. 结构性问题

## 3.1 验证、展开和级联的阶段倒置

当前顺序是：

`字符串声明 → 排序 → 覆盖 map → var 替换 → CSS-wide 处理 → shorthand → 各属性解析`

这同时产生三类问题：非法普通声明不能回退；shorthand 重置不完整；逻辑属性在 substitution 前失去正确分解。证据为 `htmlcss/compute.go:918`、`:993`、`:1005`。

Blink 在 parse-time 原子验证并展开普通 shorthand，失败时撤销全部新增子属性；含 substitution 时给每个 longhand 放 pending 值，计算期再统一解析。证据为 `B/parser/css_property_parser.cc:175`、`:200`、`:251`，`B/resolver/style_cascade.cc:1452`（BSD）。这符合 `css-cascade-5#filtering、#shorthand`、`css-values-5#substitution-in-shorthands`。

**建议模型：** validated declaration、typed value、pending shorthand、invalid-at-computed-value-time 必须是不同状态。

## 3.2 单赢家 map 无法支撑 rollback cascade

`map[string]string` 不保留获胜值之下的来源、层和规则候选；`revert`、`revert-layer` 不是补几个 keyword 分支就能实现。证据为 `htmlcss/compute.go:918`、`htmlcss/extend.go:452`。

Blink `CascadeMap` 保留 priority list，可按 origin 和 layer 查询较低候选；见 `B/resolver/cascade_map.cc:48`、`:78`，回退重新进入 resolver，见 `B/resolver/style_cascade.cc:1532`（BSD）。对应 `css-cascade-5#default、#revert-layer`。

**建议模型：** 每个 canonical longhand 保留足够的有序候选链，优先级使用结构字段；inline 是 author 内标志，animation/transition 是 origin。

## 3.3 缺少单一属性元数据源

目前至少存在：

- `shorthandLonghands`：`htmlcss/shorthand.go:111`；
- `inheritedBuiltins`、`builtinInitial`：`htmlcss/extend.go:395`、`:410`；
- 手写继承字段：`htmlcss/compute.go:1018`；
- 宿主初始值表：`R/internal/js/window.go:547`；
- 测试序列化 switch：`htmlcss/dom_style_test.go:177`；
- 失效缓存的继承视图：`htmlcss/engine_live.go:956`。

新增属性必须同时修改多处，容易出现“能绘制但不能 initial/继承/序列化”。Blink 的 `B/css_properties.json5:41`、`:154`、`:174` 与 `B/resolver/style_builder.cc:104`（BSD）把 shorthand、all、inheritance、initial/apply 路径连接起来；规范为 `css-cascade-5#defaulting`、`cssom-1#resolved-values`。

**建议模型：** 用项目自有声明式 schema 生成 property ID、aliases、longhands/reset-only、inheritance、initial、parser、computed serializer、布局依赖及继承比较字段。

## 3.4 值表示混合了 authored、computed 和 used 状态

`ComputedStyle.raw` 仍含相对表达式；宽高另有比例字段和 expression string；`qui.Style` 又是 border-box、native merge 语义。证据为 `htmlcss/compute.go:333`、`:137`、`:164`，`htmlcss/apply.go:553`。

Blink 用带类型的 Length 保留 auto、fixed、percent、calculated、none、content，直到适当阶段解析；见 `platform/geometry/length.h:116`（LGPL），转换入口 `B/resolver/style_builder_converter.cc:2074`、`:2122`、`:2174`（BSD）。对应 `css-cascade-5#computed、#used`、`css-values-4#calc-computed-value`。

**建议模型：** CSS computed style 不承担 native patch 的“未声明”语义；布局只消费 computed value 并产生独立 used values。

## 3.5 嵌套和条件规则过早扁平化

文本展开 nesting 改变 specificity，产生组合增长；`@media` 丢弃未匹配分支后只能重解析；独立 stylesheet 的 owner 丢失，也无法表达隐式 scope。证据为 `htmlcss/css.go:423`、`:492`、`:520`，`htmlcss/engine.go:119`。

Blink 保留 nested declarations、parent rule、scope 及 group rule 结构；见 `B/parser/css_parser_impl.cc:2142`、`:3150`（BSD），`B/css_selector.cc:275`（LGPL）。规范为 `css-nesting-1#nest-selector、#nested-declarations`、`css-cascade-6#scope-limits`。

**建议模型：** 保留 stylesheet AST、规则位置、owner/base URL、条件、层路径和 scope；匹配与过滤时求值。

## 3.6 替换器没有 token 边界和依赖信息

substring 替换既不能保持 `var(--n)px` 的 token 边界，也无法区分 string、function、typed registration、taint 和单位依赖；见 `htmlcss/vars.go:136`、`htmlcss/font_units.go:17`。

Blink 的 TokenSequence 在需要时插入注释保持边界，并记录 taint；`B/resolver/style_cascade.cc:1113`。变量数据提取 font/root-font/line-height 等依赖；`B/css_variable_data.cc:22`。两者 BSD。规范为 `css-values-5#substitution、#attr-security`、`css-values-4#font-relative-lengths`。

**建议模型：** token-based substitution + 可传播的依赖位；无环长链也必须有工作预算。

## 3.7 动画和 CSSOM 是两套外接补丁

动画改 widget，getter 读静态 ComputedStyle；getter 自己又补初始值。由此 computed style、绘制结果和规范 origin 可能互不一致；`htmlcss/anim.go:1000`，`R/internal/js/window.go:449`。

Blink 把 animation/transition 插值注入同一 cascade；`B/resolver/style_resolver.cc:2884`（LGPL）。CSSOM 按 property 获取 resolved value，并按需更新 style/layout；`B/css_computed_style_declaration.cc:337`（LGPL）。对应 `css-cascade-5#cascade-sort`、`cssom-1#resolved-values`。

**建议模型：** 动画采样、computed style、resolved-value serializer 共用属性定义和级联结果。

## 3.8 “0 means unset” 字段审计

必须区分三个事实：

1. `Style.MergedWith()` 不能用零覆盖 base；
2. 布局/绘制会把零解释为 auto/none/default；
3. `ComputedStyle` 是否已有 Has/enum 补偿。

它们不是同一个问题。`StylePatch` 已提供部分 presence mask，但不能消除下游布局对零的特殊解释；`style.go:176`、`:222`。Blink 对照是显式类型而非数值哨兵：`platform/geometry/length.h:116`（LGPL）；规范 `css-cascade-5#value-stages`。

### `qui.Style`

| 字段 | 已验证的混淆/不能覆盖 | 证据与现有补偿 |
|---|---|---|
| `Background/Foreground/Border` | alpha=0 与未提供合并；不能用透明 override 清除 base color | `style.go:517`；StylePatch 可直接替换，`:236` |
| `BorderSize`、`Radius` | 显式 0 不能覆盖已有边框/圆角 | `style.go:526`、`:529` |
| `BorderWidths/BorderColors/BorderStyle` | `MergedWith()` 没有覆盖分支；全零 widths 又代表使用 uniform border；透明 side color 的 fallback 约定有歧义 | `style.go:35`、`:515`、`:431`；StylePatch 有分支 `:248` |
| `Corners` | 全部零与“采用 uniform Radius”混合；**单个零角在其他角非零时能表达** | `style.go:415`、`:418`、`:532` |
| `Padding/Margin` | 全零 Insets 无法清除 base Insets；有任意非零时整体替换 | `style.go:535`、`:538` |
| `Font.Family/Size/Weight` | 空 family、size 0、weight 0 代表保留 base | `internal/gfx/fontspec.go:51`、`:60` |
| `Font.Bold/Italic`、`Features/Variations` | false 或空集合不能重置已有值 | `internal/gfx/fontspec.go:69` |
| `Font.LetterSpacing/WordSpacing/SmallCaps` | `MergeFont()` 未覆盖这些字段，不能靠该 merge 更新 | `internal/gfx/fontspec.go:58` |
| `LineHeight/LetterSpacing/TextAlign` | 0/default enum 不能覆盖 base；line-height normal 的 0 与 merge omission 混淆 | `style.go:542`、`:545`、`:548` |
| `Width/Height` | 数值 0 是 auto；新增 `WidthSet/HeightSet` 能表示明确零，**但 MergedWith 不传这些标志** | `style.go:67`、`:73`、`:551`；布局检查 `layout.go:165` |
| `MinWidth/MinHeight` | 0 与无最小约束/auto 状态混合，不能清除 base；自动最小尺寸另依赖 flags | `style.go:557`；`htmlcss/apply.go:593` |
| `MaxWidth/MaxHeight` | 0 表示 none，无法原生表达严格 max=0 | `style.go:67`、`:563`；htmlcss 补丁 `htmlcss/compute.go:2892` |
| `WidthPct/HeightPct`、`Min*Pct/Max*Pct` | 0 代表没有百分比，丢失 `0%` 类型，不能清除 base | `style.go:82`、`:130`、`:569`、`:587` |
| `Margin*Auto` 四字段 | false 无法覆盖 true | `style.go:575` |
| `Grow/Shrink/Basis` | 0 不能清除 base；Shrink=0 被当默认 1；Basis=0 缺明确 basis presence | `style.go:599`；`htmlcss/apply.go:630`；`layout_flex.go:228` |
| `BasisPct/BasisExtra/BasisExtraV` | 0% 与无值混合；extras 只在非零 BasisPct merge 时带入 | `style.go:608` |
| `BasisAuto`、`PctExtra`、`FlexAutoMinWidth/Height`、`Float/Clear/NewFormattingContext`、`AspectRatio/AspectBorderBox`、`JustifySelf` | `MergedWith()` 没有对应覆盖分支；问题不限于显式零 | `style.go:515` 至 `:620` |
| `AlignSelf` | default/auto enum 与未提供合并 | `style.go:611` |
| `Opacity` | 0 表示未指定/1，不能直接表达完全透明的 native Style | `style.go:165`、`:614`；El 静态补偿 `htmlcss/el.go:5860`；动画用 0.0001 补偿 `htmlcss/anim.go:1021` |
| `Shadow/ExtraShadows` | 零 Shadow 不能清除 base；ExtraShadows 没有 MergedWith 覆盖分支 | `style.go:473`、`:617` |

### `htmlcss.ComputedStyle`

| 字段 | 状态及剩余问题 | 证据 |
|---|---|---|
| `Width/Height + HasWidth/HasHeight` | **已能表达绝对显式零**，不应继续列为完全缺失；0% 的类型仍丢失 | `htmlcss/compute.go:153`、`:1592`、`:2288` |
| `MinWidth/MinHeight` | 0 与 auto/无值混合，raw 被用于补自动最小尺寸 | `htmlcss/compute.go:178`，`htmlcss/apply.go:593` |
| `MaxWidth/MaxHeight` | 0=none；显式零被改为 1/1024，负值也走相同补丁，不能代替非法值拒绝 | `htmlcss/compute.go:180`、`:2892` |
| `WidthPct/HeightPct/Min*Pct/Max*Pct` | 无独立类型/presence；零百分比被降为 fixed zero | `htmlcss/compute.go:164`、`:2288` |
| `FlexBasis + HasFlexBasis` | ComputedStyle 能记显式 0，但传入 Style 后丢失 presence | `htmlcss/compute.go:209`，`htmlcss/apply.go:628` |
| `FlexBasisAuto` | auto 与 content 合并；两者是否读取 width 的语义不同 | `htmlcss/compute.go:1694`；规范 `css-flexbox-1#flex-basis-property`；Blink `platform/geometry/length.h:129`（LGPL） |
| `FlexBasisPct` | 0% 与 fixed zero 合并，影响 indefinite main-size | `htmlcss/compute.go:1698` |
| `LineHeight/LineHeightPx` | -1 已表示显式零，0 表 normal；getter/测试 serializer 未识别 -1 | `htmlcss/compute.go:62`、`:1278`，`R/internal/js/window.go:521`，`htmlcss/dom_style_test.go:226` |
| `FontSize` | 0 数值可写入，但底层重新默认 14px；em 在零字体上下文也重置16 | `htmlcss/compute.go:1181`，`internal/typeset/font_registry.go:143`，`htmlcss/values.go:369` |
| `DecorationThickness` | 0、auto、from-font 合并 | `htmlcss/compute.go:102`、`:1353` |
| `LetterSpacing/WordSpacing` | normal 与数值零合并；不一定构成绘制错误，但需要按规范序列化 | `htmlcss/compute.go:82`、`:1301`；`css-text-4#letter-spacing-property` |
| `RowGap/ColumnGap` | normal 与 0 合并；multicol 的 normal 不等于普遍零 | `htmlcss/compute.go:199`，`htmlcss/grid.go:407` |
| `Radius/Corners` | 没有明确 authored-zero 标志；native 圆角应用仅在 >0 时覆盖 | `htmlcss/compute.go:135`，`htmlcss/apply.go:545` |
| `Hidden` | visible/default false；hidden 与 collapse 合并，且普通继承缺失 | `htmlcss/compute.go:23`、`:1159` |
| `Overflow*` | hidden/clip、auto/scroll 合并，不能还原完整 computed keyword | `htmlcss/compute.go:264`、`:1910` |
| `HyphensAuto`、`BreakWord`、`TextBalance`、`NoSelect` | 多个不同 computed keyword 合并成 bool | `htmlcss/compute.go:20`、`:117`、`:105`、`:293` |
| `AspectRatio` | 0 与 auto 合并，不能表示 auto+ratio 的完整状态 | `htmlcss/compute.go:253`、`:1643` |
| `AlignItems/JustifyItems/AlignContent` 等 | normal、legacy 与布局阶段 stretch 等语义提前合并 | `htmlcss/compute.go:1649` |
| `Color/Background/AccentColor/ScrollbarColor/Opacity/Border/Outline/UnderlineOffset/ZIndex/Insets` | 已有 Has/Set 标记或独立 flags，**不能笼统判为不能表达透明/零/none**；问题在具体 adapter、默认值和 serializer | `htmlcss/compute.go:27`、`:39`、`:120`、`:125`、`:144`、`:223`、`:249`、`:257` |

上述 native merge 问题不能直接推出“所有 HTML 样式都受影响”：htmlcss 多处直接替换或自行清除 Style。具体影响应沿 adapter 验证；已验证的入口是 `htmlcss/apply.go:521`。Blink 的区别是 computed value 本身已经完成 defaulting，无需依靠非零字段表示“有声明”；见 `B/resolver/style_builder.cc:104`（BSD），规范 `css-cascade-5#specified、#computed`。

# 4. WPT

## 4.1 实际文件计数

计数方法：

- “全部文件”递归统计目录下普通文件，包含 metadata、resources、references。
- “候选文档”统计 `.html/.htm/.xhtml/.xht/.svg/.xml`，排除名为 `support/resources/reference/references` 的子目录。
- TH：文档包含 `testharness.js`；REF：存在 `link rel=match/mismatch`。
- 这是静态 marker 分类，**不是 WPT manifest 的正式可运行测试数**。other 包括顶层 `*-ref`、manual、crash 等；两类 marker 在本次统计中没有交集。

| `W/` 目录 | 全部文件 | 候选文档 | TH | REF | other |
|---|---:|---:|---:|---:|---:|
| `css-syntax` | 80 | 53 | 44 | 1 | 8 |
| `css-cascade` | 186 | 169 | 95 | 51 | 23 |
| `css-variables` | 287 | 268 | 64 | 183 | 21 |
| `css-values` | 732 | 586 | 291 | 214 | 81 |
| `css-conditional` | 530 | 503 | 235 | 173 | 95 |
| `css-nesting` | 59 | 55 | 24 | 17 | 14 |
| `css-properties-values-api` | 151 | 129 | 112 | 7 | 10 |
| `mediaqueries` | 118 | 106 | 36 | 58 | 12 |
| `css-contain` | 849 | 731 | 98 | 436 | 197 |
| `css-fonts` | 2549 | 910 | 177 | 386 | 347 |
| `css-animations` | 328 | 306 | 131 | 37 | 138 |
| `css-counter-styles` | 537 | 530 | 12 | 259 | 259 |
| `css-namespaces` | 41 | 24 | 0 | 23 | 1 |
| `css-page` | 533 | 481 | 23 | 229 | 229 |
| `css-env` | 18 | 12 | 12 | 0 | 0 |

`W/css-scoping` 目录不存在；本模块 `@scope` 测试在 `W/css-cascade/scope-*.html`，共 58 文件：35 TH、13 REF、10 other。不能据目录名缺失判定没有 scope 测试。

## 4.2 已打开、适合优先移植的测试

| 测试 | 类型及证据 | 低成本运行方式 |
|---|---|---|
| `W/css-syntax/input-preprocessing.html` | TH；`:16` 通过 CSSOM roundtrip 检查 NULL/surrogate | 提取输入/期望表，先做 Go tokenizer/serializer 对照。原始页面仍需 CSSOM。 |
| `W/css-syntax/escaped-eof.html` | TH；`:22` 检查 ident/dimension/url/string | 同上；覆盖当前 `UnescapeCSS` 边界。 |
| `W/css-cascade/revert-layer-001.html` | REF；`:13` 两个匿名层，`:20` revert-layer | 颜色字段断言很便宜；单纯几何 golden 看不出颜色错误。 |
| `W/css-cascade/scope-specificity.html` | TH；`:40` 动态修改 style、比较 z-index | 可先将声明/DOM 组合移植成 Go cascade fixture；原始文件依赖 CSSOM mutation。 |
| `W/css-variables/variable-cycles.html` | TH；`:14` 声明列表与 expected-invalid/valid | 非常适合直接复用数据表，断言 custom property 的有效/无效状态。 |
| `W/css-variables/variable-substitution-shorthands.html` | TH；`:25` 至 `:35` shorthand/important/longhand 组合 | 适合直接做 engine 字段断言；保留至少一个 CSSOM mutation 版本。 |
| `W/css-values/calc-unit-analysis.html` | TH；`:26` 检查非法赋值不覆盖旧声明 | 必须同时测试 parser 接受性和 computed result；仅检查最终数值不足。 |
| `W/css-values/attr-length-valid.html` | REF；`:33` typed attr 决定 width | 可低成本改为 width=200 的布局 golden。 |
| `W/css-properties-values-api/invalid-at-computed-value-time.html` | TH；`:10` 比较 universal 与 typed registration | engine 注册模型完成后移植；原始文件当前被 no-op registerProperty 阻挡。 |
| `W/css-env/env-fallback-substitution.html` | TH；`:15` fallback、空参数、indexed env、custom properties | 适合纯 substitution 单元测试，需保留 token/空值语义。 |

Go 移植例应保留原 WPT 路径、原 subtest 名称和期望，**不能把移植例通过数标为原始 WPT PASS**。

## 4.3 现有 golden harness 的适用边界

实际目录计数：

- `htmlcss/testdata/layout`：**131 HTML + 131 golden JSON**。
- `htmlcss/testdata/style`：**2 HTML + 2 golden JSON**。

布局 harness 记录每个 id 元素的 border-box，固定 640×480，默认每坐标容差 **1px**；见 `htmlcss/dom_layout_test.go:20`、`:44`、`:48`、`:133`。这适合：

- 由变量、单位、shorthand、media/container 条件改变宽高/间距的测试；
- typed `attr()`、`env()` fallback、百分比基准；
- stylesheet 动态替换后的几何一致性。

但它不适合单独验证 tokenization、非法声明回退、颜色层级、精确零、computed serialization；1px 容差尤其会隐藏 `zeroMax=1/1024`。需增加精确语义断言。证据为 `htmlcss/compute.go:2896`；规范 `css-sizing-3#max-size-properties`；Blink `B/resolver/style_builder_converter.cc:2174`（BSD）。

style harness 已有颜色/长度比较，但覆盖 fixture 很少，而且其 serializer 是独立手写 switch；显式 line-height 零也被报 normal。证据为 `htmlcss/dom_style_test.go:20`、`:177`、`:226`。它需要改为调用生产 computed/resolved serializer，规范为 `cssom-1#resolved-values`；Blink 对照 `B/css_computed_style_declaration.cc:387`（LGPL）。

# 5. 建议的重做顺序

下面的通过数是**验收目标，不是本次结果**。原始 TH 页面只有全部 subtests 通过才计一个文件 PASS；reftest 按原参考图比较。需要 Go 移植时，单独记录“移植例”结果。

| 顺序 | 最小安全步骤 | 验收标准 |
|---|---|---|
| 1 | 建立自有 property schema、canonical ID 和显式值类型；先不替换所有消费者。为零尺寸、max none、basis auto/content/fixed、line-height normal/number/length 建标签。 | 覆盖 `css-cascade-5#initial-values、#inheriting`、`css-sizing-3` 三类 sizing 属性；所有已列消费属性都有 metadata 或明确 unsupported。精确断言 max=0、font-size=0、0% 与0px；现有 131 layout、2 style fixture 不新增未解释 diff。 |
| 2 | 新 tokenizer/component-value parser 替换注释删除和多套字符分割；保留旧 StyleEngine 接口。 | 优先集合 4 文件：`input-preprocessing.html`、`escaped-eof.html`、`parse-invalid-input.html`、`var-with-blocks.html`，目标 **4/4**；覆盖 Syntax 的 preprocessing、escape、component、declaration recovery。随后以 `css-syntax` 44 TH 为完整目标。 |
| 3 | 普通声明 parse-time 验证及原子 shorthand 展开；先接 margin/padding/inset/border/font/flex，再补其余 54 个入口及 aliases。 | 覆盖 `css-cascade-5#filtering、#shorthand、#aliasing`。非法后声明不得覆盖合法前声明；遗漏子属性全部重置；shorthand/longhand/important 的每种顺序都有断言。`variable-substitution-shorthands.html` 的普通、无变量变体全部通过；131 golden 无新增未解释 diff。 |
| 4 | 换成可回退候选链，正确处理 origins、important、layers、inline、all、revert 系列。 | 覆盖 `css-cascade-5#cascade-sort、#layer-ordering、#all-shorthand、#default、#revert-layer`。已统计 `revert-layer-*.html` + `revert-val-*.html` 共27文件，其中10 TH、16 REF；可执行 **26/26** 为目标，剩余1个 other 单独分类。 |
| 5 | token-based custom properties、循环上下文、pending substitution、ICVT；先保留未注册属性功能，再加入 typed registration。 | 覆盖 Variables 1 与 Values 5 substitution。优先变量集合4文件：cycles、invalid-recovery、substitution-shorthands、substitute-guaranteed-invalid，目标 **4/4**；自循环带 fallback 仍 invalid；合法空值与 guaranteed-invalid 内部可区分。 |
| 6 | 统一 length/math AST、维度运算、单位上下文及百分比延迟解析；替换 regex 单位改写。 | 覆盖 `css-values-4#font-relative-lengths、#absolute-lengths、#math、#calc-type-checking、#calc-computed-value`。已统计数学前缀集合25 TH，目标 **25/25**；单位集合45文件（6 TH、39 REF），目标 **45/45**。两个集合有重叠，不相加作总数。既有 golden 不放宽容差。 |
| 7 | typed `@property` / `CSS.registerProperty`、attr/env 和完整 defaulting/serializer 接入同一 property 元数据。 | API规范须先补齐本地来源。注册优先集合3 TH，目标 **3/3**；`css-env` 12 TH，目标 **12/12**；attr 前缀集合26 TH、21 REF，目标 **47/47**，另外9个 other 独立分类。生产 serializer 与style golden共用，禁止补另一份初始值表。 |
| 8 | 保留规则树，修 nesting specificity/交错顺序；实现 scope。 | 覆盖 `css-nesting-1#nest-selector、#nested-declarations` 与 `css-cascade-6#scoped-styles、#scope-limits、#cascade-sort`。nesting 24 TH+17 REF，目标 **41/41**；scope 前缀35 TH+13 REF，目标 **48/48**。同时验证嵌套 selector 数量不会笛卡尔爆炸。 |
| 9 | media/supports/container 使用真实 parser、三值条件及 document environment；保留条件节点、按依赖失效。 | 覆盖 Conditional 3/4/5、MQ4/5。先修 `@supports` 与 `CSS.supports()` 一致性，再以 mediaqueries 36 TH+58 REF，目标 **94/94**；container-queries 子目录统计350文档、212 TH、49 REF，最终可执行目标 **261/261**，89 other 另分类。 |
| 10 | 将 animation/transition origin、imports/font-face/scope ownership 接入统一 stylesheet/cascade；最后处理 page、namespace、counter-style 及剩余公开 shorthand。 | 覆盖相应 at-rule 表列章节。不得把宿主预处理的部分支持记录为 engine 完整；按目录生成 manifest 后报告 PASS/FAIL/TIMEOUT/NOTRUN 和所有 subtests，不能仅给总百分比。原有131 layout和2 style fixture的变化逐项说明。 |

这些步骤的设计依据分别是 Blink 的 parse-time validation/pending 值（`B/parser/css_property_parser.cc:175`，BSD）、候选链（`B/resolver/cascade_map.cc:48`，BSD）、typed conversion（`B/resolver/style_builder_converter.cc:2074`，BSD）、规则树（`B/parser/css_parser_impl.cc:3158`，BSD）与统一插值 origin（`B/resolver/style_resolver.cc:2890`，LGPL）。实施应独立设计 Go 数据结构与算法，不逐行翻译 LGPL 代码。

# 6. 未核实清单

1. **执行结果未核实。** 本次没有运行 Go tests、fuzz、Chromium、q-browser 或 WPT；没有现有通过率、性能数字或截图 diff。文中的错误例子均为源码推导。

2. **Properties & Values API 规范缺失。** 提供的本地 `csswg-drafts` 中未找到该模块；`/opt/cpp_work/specs` 仅有 csswg-drafts 与 whatwg-html。已核对 Blink `B/property_registration.cc:112`、`:194`（BSD）和对应 WPT，但不能把它们冒充已核实的规范章节。

3. **Blink runtime flags 未全面核实。** json5 的836条记录和149条 longhands 记录包含内部/实验/alternative 项；未逐项确认当前平台默认启用状态。Values 5 的 variable units、mix/interpolation/cycle/random-item 等实现状态亦未全面核实。

4. **新增或相邻模块的专属规范未逐项核实。** 缺失 shorthand 清单中的 corner、gap decorations、timeline、anchor/position-try、interest-delay、grid-lanes，以及 starting-style、部分效果属性的专属章节已明确标注。不能据通用 shorthand 规则声称已完成这些模块的功能审计。

5. **完整 SVG 属性集合未核实。** 仅验证 htmlcss 对 inline SVG root 的 `fill/stroke` 消费；SVG 子树自己的属性、继承和 computed values 不在本次已验证清单内，见 `htmlcss/el.go:4707`。

6. **字体与环境端到端行为未核实。** 已验证 ch/ex 度量调用、ic/cap 近似以及 root/font-size 路径；未全面核对字体加载完成后的单位失效、所有 OpenType 特征、竖排字体度量、各平台 UA 字体偏好及 small/large/dynamic viewport 接线。

7. **所有百分比到最终布局的组合未核实。** 已核对主要 ComputedStyle、adapter、相对 margin/size 入口；没有穷举所有 flex/grid/table/replaced/absolute 路径的实际 used values。本文不把这些路径的布局算法完整性计作本模块已完成验证。

8. **WPT 分类是静态统计。** 已实际计数并打开代表性测试；没有解析正式 WPT manifest、展开 variant、审核所有 manual/crash/reference 文件或子测试数量。目录文件数不能当通过数。

9. **资源耗尽的可利用性未核实。** 已找到未统一限深的递归及 nesting 展开路径，也找到64 KiB替换上限；未测得崩溃、最大内存、超时阈值或攻击复杂度。

10. **零值的具体 native 状态影响未全部核实。** `MergedWith()` 的表达能力缺口已逐字段列出，但 htmlcss 某些路径直接覆盖、重建或另有 Has 标志。未沿每个 widget 的所有状态切换证明残留外观；不能将表示缺陷一概报告为已复现渲染错误。