# 模块 1 合并审计：CSS 语法、层叠与计算值

输入：报告 A（Codex，`docs/audit/reports/01-cascade-values.md`）与报告 B（Claude Opus，`docs/audit/reports-claude/01-cascade-values.md`）。合并时核对的 qui 版本为 `f2eb263`。

路径约定：
- 未加前缀的路径相对 `/opt/go_work/src/github.com/qizhanchan/qui`。
- `R/` 指 `/opt/go_work/src/github.com/qizhanchan/q-browser/`。
- `B/` 指 `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/css/`。
- 规范路径相对 `/opt/cpp_work/specs/csswg-drafts/`，`模块#id` 是 `模块/Overview.bs §#id` 的缩写。
- `W/` 指 `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/`。

关于引用：
- 现状列中直接写出的 htmlcss/R 行号是本次合并时重新打开过的；标“据 A”或“据 B”的行号沿用原报告，没有重开。
- Blink 行号沿用原报告。合并时只重开了 `B/css_selector.cc:275`（kPseudoParent 取 MaximumSpecificity）和 `B/resolver/cascade_priority.h:21`（important 时对 origin 位取反），两处均标 ✓。
- 许可证已重新核对文件头。**LGPL**：`B/css_selector.cc`、`B/resolver/style_resolver.cc`、`B/style_engine.cc`、`third_party/blink/renderer/platform/geometry/length.h`，A 还列了 `B/element_rule_collector.cc` 和 `B/css_computed_style_declaration.cc`（这两个未重核）。**BSD**：`B/resolver/style_builder.cc`（Google/Apple BSD 文本）、`style_cascade.cc`、`cascade_layer_map.cc`、`cascade_priority.h`，以及 parser/ 下的所有文件、`css_math_expression_node.cc`、`css_to_length_conversion_data.cc`、`css_variable_data.cc`、`property_registration.cc`、`media_query_evaluator.cc`、`css_properties.json5`。
- LGPL 文件只能借鉴设计，不能逐行翻译。

合并时跑过的测试：无新增。只读过现有测试 `TestVarCyclesAreInvalid`（`htmlcss/color_box_regression_test.go:138`），它只覆盖两元环、不带 fallback 的情况。

---

## 1. 摘要

1. 整条流水线都基于字符串：声明是 `{Property, Value string}`，级联折叠成 `map[string]string`，“最后一条就胜出”（`htmlcss/compute.go:918-925`）。有效性检查、简写展开、var() 替换、全局关键字处理都发生在折叠**之后**的 `interpret()` 里（`htmlcss/compute.go:993-1006`）。这是绝大多数缺陷的共同根源，两份报告结论一致。
2. 最高风险是三类会让真实网站大面积出错的缺陷：
   - 无效声明不在解析期丢弃，无法回退到更早的有效值；
   - 缺少 `all`，`revert` 退化为 `unset`，“CSS reset”类写法会把块元素变成 inline；
   - `padding` 的百分比恒为 0，`margin` 的百分比只在绝对定位布局里解析。
3. 其次是几个改动小、影响大的点：
   - `font` 简写里的 `rem` 按 16px 计算；
   - `env()` 缺失，导致 `max(16px, env(safe-area-inset-bottom))` 整条声明失效；
   - `place-*` 简写完全缺失（合并时新确认）；
   - `opacity: 50%` 失效；
   - 无单位的非零长度被当作 px。
4. 结构上需要重建：tokenizer、解析期校验与简写展开、按长写保存候选链的级联（才能支持 revert / revert-layer）、单一属性元数据表、类型化计算值。
5. 共裁决 18 处分歧。其中 B 的 3 条“完整”结论被否定（注释、变量循环、clamp），A 的 1 条被否定（margin% 已在布局期重算），另有 6 条影响等级被下调。

---

## 2. 合并差距表

列说明：
- 影响取合并后的裁定值。
- 来源：A、B 或 A+B。
- 核实：双方一致 / 已复核确认 / 已复核否定 / 部分成立 / 未复核。

### 2.1 影响：高

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| H1 | `font` 简写里的 rem 不按根字号计算 | css-values-4#font-relative-lengths；css-fonts-4#font-prop | **有偏差**。font-size 的 rem 改写在 `expandShorthands` 之前执行（`htmlcss/compute.go:999-1006`），之后的 rem 循环又跳过 font-size（`htmlcss/compute.go:1196`），最终落到 `rem×16`（`htmlcss/values.go:362-365`）。含引号或 `url(` 的值整个跳过 rem 改写（`htmlcss/values.go:324`） | `B/css_to_length_conversion_data.cc:381`（BSD） | 高 | S | A+B | 已复核确认 |
| H2 | `env()` 缺失 | css-env-1#env-function | **缺失**，htmlcss 中没有 `env(` 的实现（grep 无结果）。含 env() 的 `max()`、`calc()` 整条声明失效 | `B/resolver/style_cascade.cc:2356`（BSD） | 高 | S | A+B | 已复核确认 |
| H3 | `place-content` / `place-items` / `place-self` 缺失 | css-align-3#place-items-property 等 | **缺失**，htmlcss 中没有 `"place-` 的处理（grep 无结果）。Tailwind 的 `place-items-center` 等写法因此无效 | `B/css_properties.json5:10015`、`:10020`、`:10025`（BSD） | 高 | S/M | A | 已复核确认 |
| H4 | `all` 简写缺失 | css-cascade-5#all-shorthand | **缺失**，`all` 只在 transition 中出现（`htmlcss/anim.go:172`） | `B/resolver/cascade_expansion-inl.h:56`（BSD） | 高 | M | A+B | 双方一致 |
| H5 | `revert` 被当作 `unset` | css-cascade-5#default | **有偏差**（`htmlcss/extend.go:452-457`）。`display: revert` 因此得到 `builtinInitial["display"]="inline"`（`htmlcss/extend.go:418`） | `B/resolver/style_cascade.cc:1532`（BSD） | 高 | M（完整实现依赖 H9 的候选链，为 L） | A+B | 已复核确认 |
| H6 | padding% 和 margin% 的基准 | css-box-3#margin-physical、#padding-physical | **有偏差**。`parseBox` 传入的 ref 是 0（`htmlcss/compute.go:2335-2337`），单项解析失败也被吞掉（`:2346`）。margin% 只在 `layout_absolute.go:45` 通过 `ResolveRelativeMargin`（`htmlcss/el.go:2833`）重算；padding 没有任何重算入口 | `B/resolver/style_builder_converter.cc:2074`（BSD）；`length.h:116`（LGPL） | 高 | M | A+B | 已复核确认（分歧见 D4） |
| H7 | 无效声明在解析期不丢弃，也无法回退到更早的有效值 | css-syntax-3#consume-declaration；css-cascade-5#filtering | **缺失**。值不做校验，`map` 中最后一条胜出（`htmlcss/compute.go:918-925`）。例：`color:red;color:bogus`；`margin-left:5px;margin:bogus` 会连 5px 一起丢掉（简写驱逐在 `:921`） | `B/parser/css_property_parser.cc:134`；`B/parser/css_parser_impl.cc:3429`（BSD） | 高 | L | A+B | 双方一致 |
| H8 | 简写不在解析期展开；驱逐表不全 | css-cascade-5#shorthand | **有偏差**。`expandShorthands` 只处理 6 个简写（`htmlcss/shorthand.go:13-48`），驱逐表在 `htmlcss/shorthand.go:111-152`。缺 transition、animation、container、grid-area/row/column、columns、mask、white-space 等，导致“先写长写、后写简写”时长写不被覆盖 | `B/parser/css_property_parser.cc:175`、`:251`（BSD） | 高 | L | A+B | 双方一致 |
| H9 | 单赢家 map 无法支持 revert / revert-layer | css-cascade-5#revert-layer | **缺失**。`revert-layer` 不在 `cssWideKeyword` 里（`htmlcss/extend.go:386-392`），会作为字面值进入 interpret | `B/resolver/cascade_map.cc:78`；`style_cascade.cc:1558`（BSD） | 高 | L | A+B | 双方一致 |
| H10 | 没有 tokenizer / component value | css-syntax-3#tokenization | **缺失**。多套字符扫描器（`htmlcss/css.go:367-412`、`:542-584`、`:1473-1500`）；单位改写靠正则（`htmlcss/values.go:320`） | `B/parser/css_tokenizer.cc:129`（BSD） | 高 | L | A+B | 双方一致 |
| H11 | ComputedStyle 混合了 px、Has* 标志和 raw 指定值 | css-cascade-5#computed、#used | **结构性问题**。inherit、注册属性、getComputedStyle 都要重新解析字符串（据 B：`htmlcss/compute.go:330-333`） | `B/resolver/style_builder_converter.cc:2074`（BSD）；`length.h:116`（LGPL） | 高 | L | A+B | 双方一致 |

### 2.2 影响：中

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| M1 | `opacity` 不接受百分比和 calc() | css-color-4 opacity propdef | **缺失**，只走 `parseFloat`（`htmlcss/effects.go:224-230`） | `B/properties/css_parsing_utils.cc`（ConsumeAlphaValue，未逐行核实，BSD） | 中 | S | B | 已复核确认 |
| M2 | 无单位的非零长度被当作 px | css-values-4#deprecated-quirky-length | **有偏差**（`htmlcss/values.go:381-383`）。叠加 H7 后，`width:200px;width:100` 得到 100 | `B/properties/css_parsing_utils.cc:1286`（BSD） | 中 | S | B | 已复核确认 |
| M3 | 自定义属性循环可被 fallback “救活” | css-variables-1#cycles；css-values-5#substitution | **有偏差**。`resolveProp` 在 visiting 时返回 false，外层随后取 fallback（`htmlcss/vars.go:112-114`、`:160-167`）。`--a:var(--a,red)` 得到 red，规范要求 guaranteed-invalid；两元环带 fallback 时结果还依赖求值顺序 | `B/resolver/style_cascade.cc:1366`、`:1383`（BSD） | 中 | S | A | 已复核确认（分歧见 D2） |
| M4 | 简写中的 var()：逻辑简写在替换之前就被拆分 | css-values-5#substitution-in-shorthands | **部分**。物理简写在替换后展开，结果正确（`htmlcss/compute.go:994`、`:1006`）。`margin-inline:var(--x)`（`--x:1px 2px`）在折叠时就按字面拆成两侧（`htmlcss/shorthand.go:359-364`、`:416-430`），两侧都得到 `1px 2px`；`direction` 只认字面值（`htmlcss/compute.go:909-913`） | `B/parser/css_property_parser.cc:251`；`B/resolver/style_cascade.cc:640`（BSD） | 中 | M | A | 部分成立（分歧见 D3） |
| M5 | margin/padding 单项解析失败当作 0，而不是整条拒绝 | css-cascade-5#shorthand | **有偏差**，`px, _ := parseLength(...)`（`htmlcss/compute.go:2346`）；gap 同样如此（`htmlcss/grid.go:414-416`） | `B/parser/css_property_parser.cc:200`（BSD） | 中 | S | A | 已复核确认 |
| M6 | `!important` 下层序不反转；嵌套层名扁平；`a.b` 排在 a 之后 | css-cascade-5#layer-ordering | **部分**。代码注释自认未建模（`htmlcss/compute.go:972-974`）；`layerRank` 只按名字分配扁平 rank（`htmlcss/css.go:349-360`、`:438-439`），外层 layer 被忽略 | `B/cascade_layer_map.cc:40`；`B/resolver/cascade_priority.h:45`（BSD） | 中 | M | A+B | 已复核确认 |
| M7 | `@supports` 几乎恒为真，JS 的 `CSS.supports()` 恒为假 | css-conditional-3#support-definition | **有偏差**。`supportsMatches` 只排除 4 个前缀（`htmlcss/media.go:380-398`）；`R/internal/js/prelude.js:159` 里 `supports()` 恒返回 false | `B/parser/css_supports_parser.cc:267`（BSD） | 中 | S（有校验器之后） | A+B | 已复核确认 |
| M8 | `@import` 在引擎外用正则拼接；`layer()` 导入会丢整张表 | css-cascade-5#at-import | **部分**。`R/internal/doc/css.go:21`、`:58-80`：`layer(base)` 被当作 media，包成 `@media layer(base)`，htmlcss 视为未知媒体类型（`htmlcss/media.go:66-77`）；`supports()` 未处理 | `B/parser/css_parser_impl.cc:1094`（BSD） | 中 | M | A+B | 已复核确认 |
| M9 | 视口单位在解析期改写；字符串、url、自定义属性值都会被改写；s/l/d 变体一视同仁 | css-values-4#viewport-relative-lengths；css-variables-1#syntax | **有偏差**。对所有声明（包括 `--*`）执行 `resolveViewportUnits` 和 light-dark 改写（`htmlcss/css.go:1459-1463`）；视口变化时整表重解析（据 A+B：`htmlcss/engine_live.go:220`） | `B/css_to_length_conversion_data.cc:224`（BSD） | 中 | M | A+B | 已复核确认 |
| M10 | 动画和过渡不在级联中 | css-cascade-5#cascade-sort | **有偏差**，在级联外改 widget（据 A+B：`htmlcss/anim.go:14-24`、`:1000`） | `B/resolver/style_cascade.cc:880`（BSD）；`style_resolver.cc:2890`（LGPL） | 中 | L | A+B | 双方一致 |
| M11 | `inherit` 复制的是父元素 raw 中的指定值字符串 | css-cascade-5#inherit | **有偏差**，`parent.raw[prop]`（`htmlcss/extend.go:465-469`），em 会按子元素字号重新计算 | `B/resolver/style_builder.cc:129`（BSD） | 中 | M | A+B | 已复核确认 |
| M12 | `initial`/`unset` 依赖不完整的表；继承属性上的 `initial` 被删除后等于继承 | css-cascade-5#initial | **有偏差**。`builtinInitial` 共 20 项、`inheritedBuiltins` 共 23 项（`htmlcss/extend.go:395-419`），与 interpret 实际复制的字段不一致；不在表中的属性被直接 `delete`（`:476-481`） | `B/resolver/style_builder.cc:104-133`（BSD） | 中 | M | A+B | 已复核确认 |
| M13 | CSS 嵌套：声明与嵌套规则的交错顺序丢失 | css-nesting-1#nested-declarations | **有偏差**。`splitNestedBody` 把所有声明并入父规则，嵌套规则一律排在后面（`htmlcss/css.go:496-513`、`:542-584`） | `B/parser/css_parser_impl.cc:3203`（BSD） | 中 | S/M | A+B | 已复核确认（分歧见 D7） |
| M14 | CSS 嵌套：`&` 做文本替换，特异性不按 `:is()` 取最大值；选择器数量做笛卡尔展开 | css-nesting-1#nest-selector | **有偏差**（`htmlcss/css.go:519-537`），深层嵌套时选择器数量是父子数量的乘积 | `B/css_selector.cc:275` ✓（LGPL） | 中 | M | A+B | 已复核确认 |
| M15 | `var()` 替换没有 token 边界：大小写敏感、字符串里的 `var(` 也被替换、`var(--n)px` 会拼成长度 | css-variables-1#using-variables | **有偏差**，`strings.HasPrefix(value[i:], "var(")`（`htmlcss/vars.go:140-147`） | `B/resolver/style_cascade.cc:1113`、`:1668`（BSD） | 中 | M | A+B | 已复核确认（分歧见 D10） |
| M16 | calc() 没有类型检查（如 `calc(2px*3px)`、`calc(2 + 3px)`） | css-values-4#calc-type-checking | **缺失**（据 A+B：`htmlcss/values.go:574-745`） | `B/css_math_expression_node.cc:1790`（BSD） | 中 | L | A+B | 双方一致 |
| M17 | flex-basis 中 auto 与 content 合并；`0%` 被当作固定的 0 | css-flexbox-1#flex-basis-property | **有偏差**（`htmlcss/compute.go:1692-1700`，要求 `frac > 0`） | `B/resolver/style_builder_converter.cc:2143`（BSD） | 中 | M | A | 已复核确认 |
| M18 | rex/rch/ric/rcap/lh/rlh 缺失；cap/ic 是近似值；font-size 自身的 ex/ch 不按父字体计算 | css-values-4#font-relative-lengths | **缺失或有偏差**。`parseLength` 只认 px/rem/em/pt/%（`htmlcss/values.go:360-380`）；其余据 A+B：`htmlcss/font_units.go:17-64` | `B/css_to_length_conversion_data.cc:95-213`（BSD） | 中 | M | A+B | 双方一致 |
| M19 | cqh/cqb 回落到视口高；容器不按查询轴挑选 | css-conditional-5#container-lengths | **有偏差**（`htmlcss/media.go:402-410` 用的是 `defaultViewport()[1]`） | `B/css_to_length_conversion_data.cc:538`（BSD） | 中 | M | A+B | 已复核确认 |
| M20 | `@container` 只支持尺寸查询；`container` 简写不论出现顺序总是覆盖长写 | css-conditional-5#container-rule | **部分**（`htmlcss/container_queries.go:13-22`） | `B/container_query_evaluator.cc:120`（BSD） | 中 | M | A+B | 已复核确认 |
| M21 | 媒体查询没有三值逻辑；偏好类特性写死；正方形视口被判为 landscape | mediaqueries-4#error-handling、#orientation | **部分**。`vw >= vh` 时判为 landscape（`htmlcss/media.go:166-170`，规范规定正方形应为 portrait）；`prefers-color-scheme` 恒为 light（`:171-172`） | `B/media_query_evaluator.cc:152`（BSD） | 中 | M | A+B | 已复核确认 |
| M22 | visibility 不继承，子元素无法用 visible 重新显示 | css-display-3 visibility | **有偏差**。`Hidden` 只由本元素的值设置（`htmlcss/compute.go:1158-1163`）；子树绘制直接 return（据 B：`htmlcss/el.go:5866`） | `B/css_properties.json5:7044`（BSD） | 中 | S | A+B | 部分成立（内联路径未核实） |
| M23 | 没有属性元数据唯一来源（继承、初始值、长写、`all`、supports） | css-cascade-5#defaulting | **缺失**：`shorthandLonghands`、`inheritedBuiltins`、`builtinInitial`、手写继承复制，加上宿主初始值表（据 A：`R/internal/js/window.go:547`） | `B/css_properties.json5:41-174`（BSD） | 中 | M | A+B | 双方一致 |
| M24 | `@property` 不校验 syntax 和 initial-value，没有类型；`CSS.registerProperty` 是空函数；存在两套注册表 | properties-values-api（**本地无规范**） | **部分**。syntax 只检查非空（`htmlcss/css.go:444-466`）；`R/internal/js/prelude_web.js:1072`（据 A+B） | `B/property_registration.cc:112`（BSD） | 中 | L | A+B | 部分成立（规范未核实） |
| M25 | `@scope` 缺失 | css-cascade-6#scoped-styles | **缺失**，整块丢弃（`htmlcss/css.go:440-441`） | `B/parser/css_parser_impl.cc:2142`（BSD） | 中 | L | A+B | 已复核确认 |
| M26 | `@font-face` 只收集描述符，加载交给宿主 | css-fonts-4#font-face-rule | **部分**（`htmlcss/css.go:442-443`）；宿主侧据 A：`R/internal/doc/fonts.go:67` | `B/parser/css_parser_impl.cc:1523`（BSD） | 中 | L | A+B | 未复核（宿主部分） |
| M27 | 其余缺失的简写：font-variant、font-synthesis、border-image、scroll-margin/padding、overscroll-behavior、contain-intrinsic-size、`page-break-*` 别名、text-emphasis 等 | css-cascade-5#shorthand | **缺失**（据 A 的清单：Blink 共有 149 个带 longhands 的简写，htmlcss 只消费其中 54 个） | `B/css_properties.json5`（BSD） | 中 | M | A | 未复核（逐项） |
| M28 | 注释删除后两侧 token 被拼接：`1/**/px` 变成 `1px` | css-syntax-3#consume-comment | **有偏差**。注释直接删除，不插入分隔（`htmlcss/css.go:2023-2030`）；字符串内的 `/*` 处理正确 | `B/parser/css_tokenizer.cc:205`（BSD） | 低 | S（并入 H10） | A | 部分成立（分歧见 D1；影响降为低，列在此处只为保持与 H10 相邻） |

### 2.3 影响：低

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| L1 | UA 的 important 低于作者的 important | css-cascade-5#importance | **有偏差**，`tier += 10`（`htmlcss/compute.go:967-971`） | `B/resolver/cascade_priority.h:21` ✓（BSD） | 低 | S | A+B | 已复核确认（分歧见 D6） |
| L2 | `clamp()` 在 MIN > MAX 时结果偏向 MAX | css-values-4#comp-func | **有偏差**，先夹下限再夹上限（`htmlcss/values.go:531-542`）：`clamp(100px,20px,10px)` 得到 10，规范是 100 | `B/css_math_expression_node.cc:1844`（BSD） | 低 | S | A | 已复核确认（分歧见 D5） |
| L3 | em 在 font-size ≤ 0 时按 16 计算；字体层把 0 字号默认成 14 | css-values-4#font-relative-lengths | **有偏差**（`htmlcss/values.go:367-370`；`internal/typeset/font_registry.go:143-145`） | `B/css_to_length_conversion_data.cc:376`（BSD） | 低 | S | A | 已复核确认 |
| L4 | 绝对单位 cm/mm/Q/in/pc 缺失 | css-values-4#absolute-lengths | **缺失**（`htmlcss/values.go:360-380`） | `B/properties/css_parsing_utils.cc:1312`（BSD） | 低 | S | A+B | 已复核确认 |
| L5 | text-indent 的百分比按字号计算（应按包含块宽度） | css-text-4#text-indent-property | **有偏差**，`parseLength(v, fs, fs)`（`htmlcss/compute.go:1326-1328`） | `B/resolver/style_builder_converter.cc:2074`（BSD） | 低 | S | A | 已复核确认 |
| L6 | `@keyframes`：`!important` 未剔除；自定义属性名被转成小写 | css-animations-1#keyframes | **有偏差**（`htmlcss/anim.go:47-49`） | `B/parser/css_parser_impl.cc:3483`（BSD） | 低 | S | A+B | 已复核确认 |
| L7 | 旧别名的处理顺序固定（如 `grid-gap` 总是覆盖 `gap`） | css-cascade-5#aliasing | **有偏差**（`htmlcss/grid.go:421-426`） | `B/css_properties.json5:11280`（BSD） | 低 | S | A | 已复核确认 |
| L8 | 没有 user origin | css-cascade-5#cascading-origins | **缺失**；对嵌入式 GUI 来说合理 | `B/resolver/style_resolver.cc:1137`（LGPL） | 低 | M | A+B | 双方一致（分歧见 D8） |
| L9 | 特异性：重复 ID 只计一次；伪元素是否计入未核实；`:nth-child(of S)` 不计入 | selectors-4#specificity-rules | **部分**。`ss.id` 是单个字段（`htmlcss/css.go:1529-1531`）；分量截断到 99（`htmlcss/compute.go:976`）。属于模块 2 | `B/css_selector.cc:214`（LGPL） | 低 | M | A | 部分成立 |
| L10 | mod()/rem()/三角函数/指数函数/abs/sign/常量缺失；除以 0 直接判为失败 | css-values-4#math | **缺失或有偏差**（据 A+B：`htmlcss/values.go:346`、`:666`） | `B/css_math_expression_node.cc:4669-4901`（BSD） | 低 | M | A+B | 双方一致 |
| L11 | order/z-index 用 `Atoi`，不能写 calc() | css-values-4#calc-type-checking | **缺失**（`htmlcss/compute.go:1516`、`:1706`） | — | 低 | S | A+B | 已复核确认 |
| L12 | typed `attr()` 缺失，只在 content 中可用 | css-values-5#attr-notation | **部分**（据 A+B：`htmlcss/compute.go:680`） | `B/resolver/style_cascade.cc:2397`（BSD） | 低 | L | A+B | 双方一致（分歧见 D11） |
| L13 | `if()`、`inherit()`、progress()、random()、`@function`、Variables 2 自定义单位 | css-values-5；css-variables-2 | **缺失** | `B/resolver/style_cascade.cc:1687`（BSD） | 低 | M/L | A+B | 双方一致 |
| L14 | 语句型 at-rule 用 `IndexByte(';')` 判断结束，不跳过字符串 | css-syntax-3#consume-at-rule | **有偏差**（`htmlcss/css.go:378-397`） | `B/parser/css_parser_impl.cc:802`（BSD） | 低 | S | A+B | 已复核确认 |
| L15 | bad-string、属性名中的转义、`COLOR: INHERIT` 的大小写、`1e-3px` 数字解析 | css-syntax-3 | **部分**（据 A+B：`htmlcss/css.go:2037`、`htmlcss/values.go:722`）；`colorInherited` 精确比较 `"inherit"`（`htmlcss/compute.go:1003`） | `B/parser/css_tokenizer.cc:303`、`:393`（BSD） | 低 | S（并入 H10） | A+B | 部分成立 |
| L16 | 顶层 CDO/CDC | css-syntax-3#consume-stylesheet-contents | **缺失**（据 B：`htmlcss/css.go:2091`） | `B/parser/css_tokenizer.cc:97`（BSD） | 低 | S | B | 未复核 |
| L17 | 选择器列表中有一项无效时，只丢掉该项，不让整条规则失效 | css-syntax-3#style-rules | **有偏差**（据 B：`htmlcss/css.go:914`），属于模块 2 | `B/parser/css_selector_parser.cc:293`（BSD） | 低 | M | B | 未复核 |
| L18 | `@namespace`、`@page`、`@counter-style`、`@starting-style`、`@font-feature-values`、`@position-try`、`@when`、`@custom-media` | 各自模块 | **缺失**（`htmlcss/css.go:440-441`、`:474-476`） | `B/parser/css_parser_impl.cc:1213`、`:1850`、`:2057`、`:1491`（BSD） | 低 | M | A+B | 已复核确认 |
| L19 | overflow 中 hidden 与 clip、auto 与 scroll 被合并；接受超过两个值 | css-overflow-3#overflow-control | **有偏差**（`htmlcss/compute.go:1910-1917`） | `B/css_properties.json5:10143`（BSD） | 低 | M | A | 部分成立（合并已确认，“超过两值”未复核） |
| L20 | 非 webCompat 模式下 `border` 默认 1px solid | css-backgrounds-3#border-shorthands | **有偏差**（据 B：`htmlcss/compute.go:1967-1985`）；只影响应用模式 | — | 低 | M | B | 未复核 |
| L21 | white-space / text-wrap / animation / transition / columns / mask / border-spacing 的简写语义不全 | 各自模块 | **部分**（据 A 2.4 节） | `B/css_properties.json5`（BSD） | 低 | M | A | 未复核 |
| L22 | 资源上限：嵌套展开、calc、无环变量递归没有统一预算 | css-values-5#long-substitution | **部分**。有 64 KiB 替换上限（测试见 `htmlcss/color_box_regression_test.go:155-162`）；嵌套是笛卡尔展开（M14） | `B/resolver/style_cascade.cc:1113`（BSD） | 低 | M | A | 部分成立（是否可触发崩溃未核实） |
| L23 | getComputedStyle 的 resolved value（如 line-height 显式 0 被报为 normal） | cssom-1#resolved-values | **有偏差**（`R/internal/js/window.go:521-525`）；属于 CSSOM 模块 | `B/css_computed_style_declaration.cc:337`（LGPL） | 低（对本模块） | L | A | 部分成立 |

### 2.4 “0 表示未设置”清单（合并）

A 与 B 的清单基本一致，合并结论如下。

**已有补偿、不应再笼统报告为缺陷的字段**：
- `Width/Height` 有 `HasWidth/HasHeight`；
- `Opacity` 有 `HasOpacity` 和 El 的绘制路径；
- 颜色字段有 `Has*` 标志；
- `ZIndex` 有 `ZIndexSet`；
- `Corners` 在四角相等时折叠，目前没有实际错误。

**仍然存在混淆的字段**：
- `MaxWidth/MaxHeight`：0 表示 none，显式 0 改写成 1/1024（据 A+B：`htmlcss/compute.go:2896`），1px 容差的 golden 发现不了；
- `MinWidth/MinHeight`：0 与 auto 无法区分；
- `*Pct`：0% 被降为固定 0（M17、H6）；
- `Shrink`：0 表示默认 1，靠 `NoShrink` 补偿；
- `Basis`：auto 与 content 合并；
- `LineHeight`：-1 表示显式 0，但 getter 不认识这个哨兵；
- `DecorationThickness`：0、auto、from-font 合并；
- `RowGap/ColumnGap`：normal 与 0 合并；
- `BorderStyle`：零值是 Solid；
- `Display` 的空串：表示“用 tag 默认值”。

**`qui.Style.MergedWith` 的问题**：它在 Bool、Pct、各种标志位上没有覆盖分支（据 A：`style.go:515-620`）。这是 native merge 的问题，和计算值的问题分开处理。

---

## 3. 分歧裁决

| # | 主题 | A 的说法 | B 的说法 | 代码实际情况 | 裁决 |
|---|---|---|---|---|---|
| D1 | 注释 | 有偏差（高）：`1/**/px` 会被拼成 `1px` | 完整：字符串中的 `/*` 处理正确 | `stripComments` 跳过字符串和转义（`htmlcss/css.go:2009-2020`），但删除注释时不留分隔（`:2023-2030`） | **部分成立**：两份报告各说对一半。真实 CSS 中几乎不会出现这种写法，影响降为低，并入 tokenizer（H10） |
| D2 | 变量循环 | 有偏差：自引用加 fallback 会被救活 | 完整 | 处于 visiting 状态时 `resolveProp` 返回 false，于是取 fallback（`htmlcss/vars.go:112-114`、`:160-167`）；现有测试只覆盖不带 fallback 的环 | **A 成立**，B 的“完整”被否定。影响：中 |
| D3 | 简写中的 var() | 部分（高）：逻辑简写失效 | 基本完整（低） | 物理简写在替换之后展开（`htmlcss/compute.go:994-1006`），没有问题；逻辑简写在折叠时就按字面拆分（`htmlcss/shorthand.go:359-364`） | **部分成立**。影响：中 |
| D4 | margin% | 已在布局期按包含块宽度重算，应保留 | 只在绝对定位时重算；padding% 恒为 0 | `ResolveRelativeMargin` 唯一的调用方是 `layout_absolute.go:45` | **B 成立**。A 的“已在布局期重算”降级为“只在绝对定位时重算”。影响：高 |
| D5 | clamp() | 有偏差：MIN > MAX 时出错 | min/max/clamp 基本完整 | `htmlcss/values.go:536-541` 先夹下限再夹上限 | **A 成立**。影响：低 |
| D6 | UA important 与作者 important | 高 | 低 | 确有偏差（`htmlcss/compute.go:969`）；但真实 UA 表里带 `!important` 的规则极少 | **影响定为低**，改动量 S，可顺手修 |
| D7 | 嵌套中声明的交错顺序 | 高 | 低 | 确有偏差（`htmlcss/css.go:496-513`） | **影响定为中**：嵌套规则之后再写声明在现代 CSS 中会出现，但不常见 |
| D8 | user origin | 缺失（高，可访问性） | 合理省略 | 确实没有 user tier | **影响定为低**：嵌入式 GUI 没有用户样式表；可访问性需求另立 |
| D9 | `@font-face` | 高 | 低 | 引擎只收集描述符，加载在宿主；宿主实现没有重核 | **影响定为中**，未复核 |
| D10 | token 级替换 | 高 | 低 | 字符串里的 `var(` 会被替换，`var(` 大小写敏感（`htmlcss/vars.go:140-147`） | **影响定为中** |
| D11 | `attr()` | 高 | 低 | 只在 content 中可用 | **影响定为低**：typed attr() 是新特性，真实网站用得少 |
| D12 | px/em/rem/pt/% | em 在 font-size ≤ 0 时有偏差 | 完整 | `htmlcss/values.go:367-370`；rem 回落 16（H1） | **B 的“完整”被否定**（em 的偏差影响低，rem 的偏差见 H1） |
| D13 | 出现顺序 | 部分 | 完整 | 普通规则是稳定排序，结果正确；嵌套规则的顺序有误（M13） | **部分成立**：A 的结论来自嵌套问题，不单独立项 |
| D14 | `@supports` | 高 | 中，另指出 `CSS.supports` 恒为 false | 两者都确认（`htmlcss/media.go:380-398`、`R/internal/js/prelude.js:159`） | **影响定为中**，并补入 B 发现的矛盾 |
| D15 | `@layer` 的影响与改动量 | 高 / L | 中 / M | 现有的扁平 rank 加上 important 反转和嵌套前缀，不需要重构 | **影响中，改动量 M** |
| D16 | `@charset` | 部分或缺失（字节解码） | 完整（跳过即可） | 引擎拿到的是已经解码的字符串 | **B 成立**：解码属于宿主模块，不在本模块立项 |
| D17 | `@starting-style` / `@page` | 中（打印时高） | 低 | 两者都是整块丢弃 | **影响定为低**（屏幕渲染） |
| D18 | WPT 计数 | 见第 5 节 | 见第 5 节 | 按统一方法重新计数 | 以第 5 节为准 |

---

## 4. 结构性问题（合并）

1. **阶段倒置：验证和展开发生在级联之后。**
   - 现状：字符串声明 → 排序 → 覆盖 map → var 替换 → 全局关键字 → 简写展开 → 逐属性解析（`htmlcss/compute.go:918-1006`）。由此产生的缺陷类：H7、H8、M4、M5。
   - Blink 的设计：在解析期做原子校验，并把简写展开成长写；含 var() 的简写，给每个长写放一个 pending-substitution 值（`B/parser/css_property_parser.cc:175`、`:251`，BSD）；计算期统一重新解析，失败即视为 unset（`B/resolver/style_cascade.cc:1414`、`:1452`，BSD）。
   - 为什么能避免这类缺陷：无效值根本进不了级联，自然能回退到更早的有效值；简写永远不会进入 builder，所以不需要驱逐表。

2. **级联只保留单个胜者。**
   - `map[string]string` 丢掉了来源、层和候选链，`revert` / `revert-layer` / `revert-rule` 无法实现（H5、H9）。
   - Blink 的设计：`CascadeMap` 为每个长写保存一个优先级列表（`B/resolver/cascade_map.cc:48`、`:78`，BSD）；优先级是结构化的位编码：origin 加 importance，important 时取反（`B/resolver/cascade_priority.h:21` ✓），层序同样在 important 时反转（`:45`）。
   - 为什么能避免：回退就是沿着列表往下查，L1 和 M6 也能用同一套编码一并修掉。

3. **没有单一的属性元数据源。**
   - 现状：四五张手写表彼此不一致（M12、M23）。
   - Blink 的设计：用 `css_properties.json5` 生成所有属性类（字段包括 inherited、initial、longhands、affected_by_all），`style_builder.cc:104` 中的 ApplyInitial/ApplyInherit 统一走元数据（BSD）。
   - 为什么能避免：新增一个属性时，继承、initial、`all`、supports、序列化会同时生效。属性名和继承标志属于事实数据，抄录不涉及 LGPL 问题。

4. **没有 tokenizer，替换和单位改写都是文本操作。**
   - 现状导致的缺陷：H10、M9、M15、M28、L15。
   - Blink 的设计：`css_tokenizer.cc` 产出 token 流（BSD）；var() 在 token 层替换，必要时插入注释来保持 token 边界（`B/resolver/style_cascade.cc:1113`）；单位到计算期才通过 `CSSToLengthConversionData` 解析。
   - 为什么能避免：字符串、url 都是独立 token，单位改写不可能误伤它们。

5. **计算期没有按依赖分阶段。**
   - 现状：rem、cq、ch、ex 的改写顺序是手工排的（H1、M18）。
   - Blink 的设计：依次计算 cascade-affecting 属性（direction/writing-mode）→ font → `UpdateFont` → line-height → 其余属性（据 B：`B/resolver/style_cascade.cc:280-317`、`:640-733`，BSD）。
   - 为什么能避免：lh、rlh、font-size 自身的 ex 等单位天然就有正确的上下文，逻辑属性也能按真实的 direction 映射（M4）。

6. **值的表示混合了指定值、计算值和使用值，加上“0 表示未设置”。**
   - 现状：见 H11、2.4 节。
   - Blink 的设计：带类型的 `Length`（auto/fixed/percent/calc/none/content，`length.h:116`，LGPL，只借鉴设计），由 `StyleBuilderConverter::ConvertLength*` 产出（`:2074-2190`，BSD）。
   - 为什么能避免：0、0%、auto、none 各自是不同的类型，不再需要 1/1024、-1 之类的哨兵。

7. **依赖环境的值在解析期就定死了。**
   - 现状：`@media`、`@supports`、vw、light-dark 都在解析时确定，视口每变一次就整表重解析（M9、M21）。
   - Blink 的设计：规则集保留条件，环境变化时按依赖重新求值（`B/style_engine.cc:515`，LGPL）；视口单位在计算期读取（BSD）。

8. **动画和 CSSOM 是两套外接补丁。**
   - 现状：动画直接改 widget；getter 自己补初始值（M10、L23）。
   - Blink 的设计：插值作为一个 origin 进入同一个 CascadeMap（`B/resolver/style_cascade.cc:880`，BSD）。

9. **`webCompat` 是进程级全局开关**（B 提出，`htmlcss/ua.go:155`、`:168`）。
   - 现状：同一个引擎有两套 CSS 语义，测试矩阵翻倍，也与 RFC 0005 的“每页独立线程”相冲突。
   - Blink 只有一套语义，quirks 模式按文档区分。

10. **两套自定义属性注册表**（M24）：文档级的 `Stylesheet.Properties` 和进程级的 `RegisterProperty`。Blink 只有一个 `PropertyRegistry`。

---

## 5. WPT

### 5.1 重新计数

计数方法：
- 统计 `.html/.htm/.xht/.xhtml/.svg` 文件；
- 排除 `support/`、`resources/`、`reference/`、`references/` 目录，以及文件名含 `-ref.` / `-ref-` 的文件；
- TH = 文件中出现 `testharness.js`；REF = 出现 `rel=match|mismatch`。

这是静态统计，不等于 WPT manifest 中的测试数。

| `W/` 目录 | 测试文件 | TH | REF | 与原报告的差异 |
|---|---:|---:|---:|---|
| css-syntax | 52 | 44 | 1 | A 的 TH 一致（候选数 53 含 1 个 ref）；B 的 TH 47 偏高 |
| css-cascade | 154 | 95 | 51 | 与 B 一致；A 的 169 含 ref |
| css-variables | 251 | 64 | 183 | 与 B 一致 |
| css-values | 530 | 291 | 214 | B 的 TH 少 1；A 的 586 含 ref |
| css-conditional（含 container-queries） | 472 | 235 | 173 | 与 B 一致 |
| css-nesting | 47 | 24 | 17 | 与 B 一致 |
| css-properties-values-api | 126 | 112 | 7 | 与 B 一致 |
| mediaqueries | 98 | 36 | 58 | 与 B 一致 |
| css-env | 12 | 12 | 0 | 一致 |

前缀子集（`W/css-cascade/`，排除 ref 和 txt 文件）：

| 子集 | 文件数 | 说明 |
|---|---:|---|
| `scope-*` | 52 | A 写的 58 含 `-ref` |
| `revert*`（含 revert-layer、revert-val、revert-rule） | 33 | 其中 17 个 TH；B 写 34，A 写 27 |
| `all-prop-*` | 13 | B 写 17，含 4 个 ref |
| `layer-*` | 25 | 与 B 一致 |

A 与 B 列出的其他子集（`css-values/calc-*` 112 个、`*unit*` 103 个等）未重新计数。

### 5.2 现有 harness

- **布局 golden**：`htmlcss/testdata/layout` 下有 131 个 HTML 和 131 个 golden（两份报告一致），容差 1px。适合测几何结果：H6 的 padding%、M9、M19、M17。不适合测 tokenization、颜色和精确的 0 值。
- **计算样式 golden**：`htmlcss/testdata/style` 只有 2 个 fixture（`cascade.html`、`controls.html`），用 `dom-style.mjs` 在 Chrome 里录制 getComputedStyle，允许差异写在 allowlist 里。这是最便宜的入口：把使用 getComputedStyle 的 testharness 用例手工改写成静态 fixture，交给 Chrome 录制。
- **依赖 CSSOM 的用例**（insertRule、`CSS.supports`、`registerProperty`、序列化）短期跑不了。

### 5.3 最便宜的入口

1. `W/css-variables/variable-cycles.html`：数据表可以直接复用，验证 M3。
2. `W/css-variables/variable-substitution-shorthands.html`：验证 M4 和 H8。
3. `W/css-env/*`：共 12 个 TH，纯替换语义，验证 H2。
4. `W/css-cascade/all-prop-*`（13 个）与 `revert*`（33 个）：改写成计算样式 fixture，验证 H4、H5、H9。
5. `W/css-cascade/layer-*`（25 个）：验证 M6、L1。
6. `W/css-syntax/input-preprocessing.html`、`escaped-eof.html`：作为 tokenizer（H10）的单元数据。

注意：Go 移植版的结果必须单独记录，不能算作原始 WPT 的 PASS。

---

## 6. 合并后的重做顺序

A 的顺序是“先 schema 再 tokenizer”，B 的顺序是“先补测试基建和现架构内的小修”。合并后采用 B 的前两步，然后接 A 的结构步骤。

| 步骤 | 内容 | 验收标准 |
|---|---|---|
| 0. 测试基建（S） | 在 `testdata/style/` 新增 fixture：`keywords.html`（initial/inherit/unset/revert/revert-layer/all）、`units.html`（H1、L4、M18、引号或 url 中的 rem）、`invalid.html`（`color:red;color:bogus`、`width:200px;width:100`、`margin-left:5px;margin:bogus`）、`layers.html`、`vars.html`（M3、M4、H2）；布局 fixture `percent.html`（H6）。全部从 Chrome 录制 | fixture 入库；现有差异全部列入 allowlist，每条写明对应本表编号 |
| 1. 现架构内的小修（S） | H1、H2（safe-area-inset-* 取 0，支持 fallback）、H3、M1、M2、M3、M5、L1、L2、L4、L5、L7；M6 的 important 层序反转、嵌套层名加前缀并按后序排序；M22；M7 先让 `CSS.supports` 与 `@supports` 共用同一个判定函数 | 第 0 步中对应的 allowlist 条目被删除；css-env 12 个用例的改写版全部通过；`layer-*` 中可改写的用例通过；131 个布局 golden 和 2 个计算样式 golden 无新增未解释的差异 |
| 2. 属性元数据表（M） | 建一张 Go 表：属性名、别名、长写、是否继承、初始值、是否受 `all` 影响、校验器入口；替换 `inheritedBuiltins`、`builtinInitial`、`shorthandLonghands`；加入 `all` 展开（H4）；`initial`/`unset` 查这张表（M12）；`inherit` 复制计算值（M11） | `all-prop-*` 13 个、`revert*` 中可改写的用例通过；“New CSS Reset”fixture 的布局与 Chrome 一致 |
| 3. tokenizer 与规则树（L） | 实现 css-syntax-3 的 token 流和 consume-* 算法，替换字符扫描（H10、M28、L14-L16）；保留嵌套规则树：`&` 按 `:is()` 语义、保持交错顺序（M13、M14） | css-syntax 44 个 TH 中可移植的部分，先过 `input-preprocessing.html`、`escaped-eof.html`；css-nesting 中可用 getComputedStyle 检查的 17 个用例改写版通过；嵌套选择器数量是线性的 |
| 4. 解析期校验与原子展开简写（L） | 每个属性配一个校验器，非法值在解析期丢弃（H7）；简写原子展开，含 var() 时生成 pending 值（H8、M4、M27、L21）；`@supports` 与 `CSS.supports` 共用这套校验器（M7） | `invalid.html` 零差异；`variable-substitution-shorthands.html` 通过；删除驱逐表 |
| 5. 候选链级联（L） | 每个长写一份优先级列表，origin/importance/layer/inline/tree 用结构化编码；实现 revert、revert-layer、revert-rule（H5、H9）；动画和过渡作为 origin 进入级联（M10） | `revert*` 33 个用例中可执行的全部通过；层与 important 的组合都有断言 |
| 6. token 级变量与注册属性（M/L） | token 级替换（M15）、按环上下文检测循环（M3 的根本修复）、IACVT 回退为 unset；`@property` 与 `registerProperty` 合并为一个类型化注册表（M24） | `variable-cycles.html`、`variable-substitution-*` 通过；css-properties-values-api 中用 getComputedStyle 的用例有基线并逐步上升（本地缺少该规范，需先补齐） |
| 7. 类型化长度与数学（L） | 转换上下文（字体度量、根字号、line-height、视口、容器）；删除所有正则单位改写（M9、M18、M19）；按依赖阶段计算；calc 类型检查与全部数学函数（M16、L10、L11） | `css-values` 中单位与 calc 的计算值用例有基线；lh/rlh/rex/rch/rcap/ric 全部通过；不放宽 golden 容差 |
| 8. 去掉“0 表示未设置”（L，与布局模块协同） | 带类型的 Length 贯穿 ComputedStyle 和 `qui.Style`；padding%/margin% 在布局期解析（H6 的根本修复）；M17 与 2.4 节中的每个字段 | 2.4 节每个字段都有精确断言（不用 1px 容差）；percent 布局 fixture 零差异 |
| 9. 环境依赖与剩余 at-rule（M/L） | 媒体查询、视口单位改为计算期读取，并带三值逻辑（M21）；`@import` 移进引擎（M8）；`@scope`（M25）、`@container` style 查询（M20）、L18 | 调整视口时不再整表重解析；mediaqueries 36 个 TH 与 58 个 REF 有基线；scope-* 52 个用例中可执行的有基线 |

---

## 7. 被否定或降级的结论（不要再次上报）

**被否定：**
- B：“注释处理完整”。注释删除会拼接相邻 token（D1）。
- B：“循环检测完整”。带 fallback 的环会被救活（D2）。
- B：“min/max/clamp 基本完整”。clamp 在 MIN > MAX 时结果错误（D5）。
- B：“px/em/rem/pt/% 完整”。em 与 rem 都有回落偏差（D12、H1）。
- A：“margin 百分比已在布局期按包含块宽度重算”。只在绝对定位布局中重算（D4）。

**降级：**
- B：“简写中的 var() 基本完整”。降为部分成立：逻辑简写失效（D3）。
- A：UA/作者 important 顺序，高 → 低（D6）。
- A：user origin 缺失，高 → 低（D8）。
- A：`@font-face`，高 → 中（D9）。
- A：`attr()`，高 → 低（D11）。
- A：nesting 交错顺序，高 → 中（D7）。
- A：特异性，中/高 → 低，并移交模块 2（L9）。
- A：`@charset` 字节解码，移交宿主模块（D16）。

**已修复或已有补偿，不得再报为缺失：**
- `font` 简写里的裸数字被当作 px：已修。
- `ch`/`ex` 单位：已支持。
- 显式 `max-height:0`：已有 1/1024 补丁，但仍应在步骤 8 中去掉。
- `opacity:0`、`width:0`：已有 Has* 标志。
- Corners：四角相等时折叠，没有实际错误。
- `@media` 响应 resize：通过重解析实现。
- `@supports`：已有实现，问题在于几乎恒为真（M7）。

**WPT 计数更正：**
- B 的 css-syntax TH 47 → 44；
- B 的 `all-prop-*` 17 → 13；
- A 的 `scope-*` 58 → 52（A 的数字含 ref）；
- A 的 `revert*` 27 / B 的 34 → 33。
