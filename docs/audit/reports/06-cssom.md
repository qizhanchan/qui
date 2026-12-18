# Module 6 审计报告：CSSOM 与脚本样式 API

## 1. 现状概述

**结论：需要重建 CSSOM 的声明对象、规则对象和同步刷新边界。** 现有实现已有可复用的布局、行内片段和局部 restyle 能力，但脚本接口主要由字符串 map、临时对象和异步收集 CSS 的 shim 组成。这些表示无法稳定满足声明优先级、对象身份、resolved value、规则修改和同步读取语义。对应证据及规范见下表。

本次仅执行源码读取和文件统计，没有修改文件，没有运行编译、Go 测试、WPT 或浏览器实验。表中的行为判断来自静态调用路径；网站影响和改动量是工程评估，不是实测故障率。

已核对本地 revision：

- Chromium：`24c111ff23b5271a51123516d85f6c2602e8caba`
- csswg-drafts：`804b7b0055e80dfaba091e7f32a4bca303e569e3`
- whatwg-html：`0e292f402d0c3dd17fe00c1bb2ef3a3c94cd8bce`

为避免重复长路径，以下引用使用这些固定前缀；均表示本地实际打开的文件：

| 前缀 | 绝对路径 |
|---|---|
| `Q/` | `/opt/go_work/src/github.com/qizhanchan/qui/` |
| `J/` | `/opt/go_work/src/github.com/qizhanchan/q-browser/internal/js/` |
| `QB/` | `/opt/go_work/src/github.com/qizhanchan/q-browser/` |
| `B/` | `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/` |
| `S/` | `/opt/cpp_work/specs/csswg-drafts/` |
| `HTML` | `/opt/cpp_work/specs/whatwg-html/source` |
| `W/` | `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/css/` |

规范简称：

- **O**：`S/cssom-1/Overview.bs`
- **V**：`S/cssom-view-1/Overview.bs`
- **C3**：`S/css-conditional-3/Overview.bs`

实现分为四层：

1. **引擎样式数据。** `interpret()` 解析级联声明并建立 `ComputedStyle`，同时保留声明字符串 map；`ComputedStyle.Property()` 主要返回这个 map 中的值，`Var()` 读取自定义属性表。它不是完整的 CSSOM computed/resolved value serializer。证据：`Q/htmlcss/compute.go:985`、`:1007`、`:1212`；`Q/htmlcss/extend.go:164`、`:178`。Blink 则按属性调用 `CSSValueFromComputedStyle(..., kResolvedValue)`：`B/css/css_computed_style_declaration.cc:337`、`:387`（LGPL）；规范为 O §`resolved-values`。

2. **脚本声明对象。** `element.style` 每次建立一个动态包装，读写 `style` attribute；声明解析按分号切分，没有独立的 priority、longhand 或 typed value 表示。证据：`J/bind_element.go:283`、`:534`、`:543`；`J/dom.go:541`。Blink 使用解析后的 property set 和持久的 inline declaration wrapper：`B/css/abstract_property_set_css_style_declaration.cc:53`、`:147`（LGPL），`B/dom/element.cc:12873`（LGPL）；规范为 O §`the-cssstyledeclaration-interface`、§`the-elementcssinlinestyle-mixin`。

3. **样式表对象。** JS shim 保存 `_rules: string[]`；`cssRules` 每次从文本重新构造对象；最终把所有活动样式表拼接为 CSS 字符串，异步调用 `StyleEngine.SetCSS()`。证据：`J/prelude_web.js:492`、`:516`、`:583`、`:614`；`J/cssom.go:57`、`:97`。Blink 保存规则树、CSSOM wrapper 和 mutation 状态：`B/css/css_style_sheet.cc:253`、`:431`、`:585`（LGPL）；规范为 O §`the-cssstylesheet-interface`、§`css-rules`。

4. **脚本几何。** 大多数尺寸统一经过 `rectOf()`，先刷新引擎样式和窗口布局，再返回边界矩形；但 offset、client、resolved width/height 本来需要不同的几何定义。证据：`J/dom.go:439`；`J/bind_element.go:293`；`J/window.go:493`。Blink 分开处理 client rect、offset、client size 和 scrolling area：`B/dom/element.cc:2500`、`:2678`、`:2970`、`:3501`（LGPL）；规范为 V §`extension-to-the-element-interface`、§`extensions-to-the-htmlelement-interface`。

项目约定也与本模块直接相关：`CLAUDE.md` 实际链接到 `README.md`；包分层见 `Q/README.md:86` 起，零值表示 unspecified 的真实定义见 `Q/style.go:11`。`COVERAGE.md` 对 `ComputedStyle.Property`、Go `RegisterProperty`、shorthand 和 inline cascade 的覆盖声明，不能外推为浏览器 CSSOM 支持：`Q/htmlcss/COVERAGE.md:185` 至 `:192`，下表逐项说明差别。

## 2. 差距表

状态针对该行完整语义。`部分` 表示有可用路径但覆盖不全；`有偏差` 表示已打开的实现与要求冲突。改动量：S 为绑定或局部修复，M 为单个子系统调整，L 为跨引擎、DOM 和绑定的重建。

### 2.1 getComputedStyle 与 resolved values

| 特性 | 规范出处 | 现状与证据 | Blink 实现及许可证 | 网站影响 | 改动量 |
|---|---|---|---|---|---|
| `getComputedStyle(Element)` 参数与返回接口 | O §`extensions-to-the-window-interface`，`:3376` | **有偏差**：无效参数返回空动态对象，未走 Element 参数类型错误路径；`J/window.go:374` | `B/frame/local_dom_window.cc:1958`（BSD），参数为 `Element*` | 中 | S |
| `pseudoElt` 与伪元素样式 | O §`extensions-to-the-window-interface`，`:3387` | **缺失**：绑定完全不读取第二参数；`J/window.go:374` | `B/css/css_computed_style_declaration.cc:119`、`:205`（LGPL） | 高 | M |
| live computed style | O §`extensions-to-the-window-interface`，`:3419` | **部分**：持有元素，每次读取重算，能反映后续变化；但 CSSOM 队列未同步，见刷新表；`J/window.go:444`、`:449` | `B/css/css_computed_style_declaration.cc:181`、`:337`（LGPL） | 高 | M |
| connected、flat tree、分离文档条件 | O §`extensions-to-the-window-interface`，`:3398` | **有偏差**：读取没有 connected/flat-tree 检查，直接使用元素及其 engine；`J/window.go:449`；`Q/htmlcss/extend.go:223` | `B/css/css_computed_style_declaration.cc:407`；`B/dom/document.cc:2985`（均 LGPL） | 高 | M |
| computed declaration 的只读异常 | O §`the-cssstyledeclaration-interface`，`:2733`、`:2804` | **有偏差**：仅 `Set` 返回 false；`setProperty/removeProperty` 没有方法实现，不能给出规定的 `NoModificationAllowedError`；`J/window.go:585` 至 `:601` | `B/css/css_computed_style_declaration.cc:137`、`:526`、`:537`（LGPL） | 中 | S |
| `length`、索引、`item()`、枚举 | O §`the-cssstyledeclaration-interface`，`:2677`；§`extensions-to-the-window-interface`，`:3404` | **缺失**：仅实现 `getPropertyValue`，`Keys()` 返回 nil，`length/item` 被当作属性名；`J/window.go:585` | `B/css/css_computed_style_declaration.cc:106`、`:407`、`:426`（LGPL） | 高 | M |
| computed `cssText`、`parentRule`、priority | O §`the-cssstyledeclaration-interface`；§`extensions-to-the-window-interface`，`:3420` | **部分**：`cssText` 偶然落入空字符串路径；`parentRule` 不能返回规定的 null，`getPropertyPriority` 不是方法；`J/window.go:537`、`:585` | `B/css/css_computed_style_declaration.cc:132`、`:513`（LGPL） | 中 | S |
| 所有受支持 longhand 的初始值与继承值 | O §`extensions-to-the-window-interface`，`:3404`；§`resolved-values` | **部分**：只有有限 switch 和 `cssInitialValues`；其他值读 raw map。未声明值仍可能为 `""`，继承字段也不一定回写 raw map；`J/window.go:463`、`:537`、`:547`；`Q/htmlcss/extend.go:164`；`Q/htmlcss/compute.go:918` | `B/css/css_computed_style_declaration.cc:106`、`:387`；`B/css/properties/longhands/longhands_custom.cc:4982`（前者 LGPL，后者 BSD） | 高 | L |
| `width` | O §`resolved-values`，`:3560` | **有偏差**：直接返回 `rectOf().W`，混入 border-box 和 transform 边界；没有 content-box、属性适用性及无盒 computed fallback；`J/window.go:493`；`J/dom.go:446` | `B/css/properties/longhands/longhands_custom.cc:12716`；`B/css/properties/computed_style_utils.cc:2402`（均 BSD） | 高 | M |
| `height` | O §`resolved-values`，`:3560` | **有偏差**：同样使用变换后边界高度；display:none/contents 与非适用元素没有规定分支；`J/window.go:495`；`J/dom.go:439` | `B/css/properties/longhands/longhands_custom.cc:5435`；`B/css/properties/computed_style_utils.cc:2420`（均 BSD） | 高 | M |
| 物理 `margin-*` | O §`resolved-values`，`:3563` | **有偏差**：序列化 `cs.Margin`，不读取布局使用的 auto margin 等结果，也不为此刷新布局；`J/window.go:517` | `B/css/properties/longhands/longhands_custom.cc:7068`、`:7074`（BSD） | 高 | M |
| 物理 `padding-*` | O §`resolved-values`，`:3571` | **部分**：数值字段转 px；没有按适用性、display 和布局依赖选择 used/computed value；`J/window.go:519` | `B/css/properties/longhands/longhands_custom.cc:8301`、`:8307`（BSD） | 高 | M |
| `block-size/inline-size`、逻辑 margin/padding | O §`resolved-values`，`:3560` 至 `:3575` | **缺失专用解析路径**：这些名称走 raw/default fallback，未共享物理尺寸的 resolved-value 算法；`J/window.go:463`、`:537` | `B/css/properties/longhands/longhands_custom.cc:1487`、`:5591`、`:6975`、`:8141`（BSD，已定位；具体函数体未逐项核实） | 中 | L |
| `top/right/bottom/left` 与逻辑 inset | O §`resolved-values`，`:3585` | **有偏差**：仅返回 raw 值或 `"auto"`，没有 positioned、百分比、auto、过约束分支；`J/window.go:537`、`:549` | `B/css/properties/longhands/longhands_custom.cc:10665`；`B/css/properties/computed_style_utils.cc:771`（均 BSD） | 高 | M |
| `line-height` | O §`resolved-values`，`:3557` | **部分且零值错误**：正长度和正倍数转 px；显式 `0` 在引擎中用 `-1` 表示，JS 读取却返回 `"normal"`；`Q/htmlcss/compute.go:1271`；`J/window.go:521` | `B/css/properties/longhands/longhands_custom.cc:6806`；`B/css/properties/computed_style_utils.cc:1024`（均 BSD） | 中 | S |
| `color/background-color/物理 border color` | O §`resolved-values`，`:3541`；§`serializing-css-values` | **部分**：有实际颜色字段和 rgb/rgba 输出；这不覆盖所有 color-like 属性及完整颜色序列化；`J/window.go:479`、`:574` | `B/css/properties/computed_style_utils.cc:204`（BSD） | 高 | M |
| `outline-color/caret-color/逻辑 border color/box-shadow` | O §`resolved-values`，`:3541` 至 `:3554` | **缺失统一 used-value 输出**：走 raw/default fallback；`J/window.go:537` | `B/css/css_computed_style_declaration.cc:387`（LGPL）；`B/css/properties/computed_style_utils.cc:204`（BSD） | 中 | M |
| `font-size/font-family/font-weight` | O §`resolved-values`、§`serializing-css-values` | **部分**：font-size 用数值；family 优先返回 authored list；weight 等走 raw/default，缺少统一 computed serializer；`J/window.go:491`、`:529`、`:537` | `B/css/properties/longhands/longhands_custom.cc:4982`（BSD）；`B/css/css_computed_style_declaration.cc:387`（LGPL） | 高 | M |
| `min/max-width/height` 等一般 computed lengths | O §`resolved-values`，`:3602` | **有偏差**：声明为 em、calc 等时可直接返回原字符串；初始值只有补丁 map；`J/window.go:537`、`:548`；`Q/htmlcss/extend.go:164` | `B/css/properties/longhands/longhands_custom.cc:7419`、`:7500`（BSD） | 高 | L |
| `transform` resolved serialization | O §`resolved-values`，`:3599`；具体 transform 规范条款**未核实** | **有偏差于 Blink**：raw `transform` 字符串或 `"none"`，不走 resolved transform；`J/window.go:537`、`:552` | `B/css/properties/longhands/longhands_custom.cc:10753`、`:10759`（BSD） | 高 | M |
| `opacity/display/visibility/position/text-decoration-line` | O §`resolved-values` | **部分**：有字段分支，但 `visibility` 仅区分 hidden/visible；未建立覆盖所有合法状态的 serializer；`J/window.go:464` 至 `:516` | `B/css/css_computed_style_declaration.cc:387`（LGPL） | 中 | M |
| 自定义属性读取与枚举 | O §`extensions-to-the-window-interface`，`:3408` | **部分**：`getPropertyValue("--X")` 保持大小写并读取 `Var()`；不枚举，也不增加 length；属性式访问还会经过 `cssName`；`J/window.go:458`、`:585`；`Q/htmlcss/extend.go:178` | `B/css/computed_style_css_value_mapping.cc:36`、`:48`；`B/css/css_computed_style_declaration.cc:407`（均 LGPL） | 高 | M |
| computed shorthand 序列化 | O §`the-cssstyledeclaration-interface`，`:2754`；§`serializing-css-values` | **缺失通用实现**：没有从完整 longhand 集合重建 shorthand；依赖 raw 中是否存在该名称；`J/window.go:537`；`Q/htmlcss/extend.go:164` | `B/css/css_computed_style_declaration.cc:387`（LGPL）；`B/css/properties/computed_style_utils.cc:3143`（BSD，已定位，完整实现未核实） | 中 | L |

### 2.2 CSSStyleDeclaration 与 style attribute

| 特性 | 规范出处 | 现状与证据 | Blink 实现及许可证 | 网站影响 | 改动量 |
|---|---|---|---|---|---|
| `element.style` 的 SameObject | O §`the-elementcssinlinestyle-mixin`，`:3342` | **有偏差**：每次 getter 都 `NewDynamicObject`；`J/bind_element.go:283` | `B/dom/element.cc:12873`（LGPL），复用 inline declaration | 中 | S |
| style attribute 双向同步 | O §`the-elementcssinlinestyle-mixin`；§`the-cssstyledeclaration-interface`，`:2740` | **部分**：读取 attribute，写回经过 `setAttr`，会进入 attribute mutation；缺少解析后 canonical declaration block；`J/bind_element.go:534`、`:539`；`J/mutate.go:157`、`:190` | `B/dom/element.cc:12868`；`B/css/abstract_property_set_css_style_declaration.cc:57`（均 LGPL） | 高 | M |
| `cssText` 解析与规范化 | O §`the-cssstyledeclaration-interface`，`:2728` | **有偏差**：getter 原样返回 attribute；setter 原样写入，不保证丢弃无效声明、展开或 canonical serialization；`J/bind_element.go:555`、`:585` | `B/css/abstract_property_set_css_style_declaration.cc:53`、`:74`（LGPL） | 高 | M |
| 声明 tokenization | O §`css-declaration-blocks`、§`parsing-css-values` | **有偏差**：`strings.Split(s, ";")` 会切开字符串、URL 或函数中的分号；`J/dom.go:541` | `B/css/abstract_property_set_css_style_declaration.cc:74`（LGPL），统一调用 declaration parser | 高 | L |
| `getPropertyValue()` | O §`the-cssstyledeclaration-interface`，`:2749` | **部分**：map 查找，值可能包含原始 `!important`，没有规定的 canonical value；`J/bind_element.go:563`；`J/dom.go:555` | `B/css/abstract_property_set_css_style_declaration.cc:86`（LGPL） | 高 | M |
| `setProperty()` 的属性与值验证 | O §`the-cssstyledeclaration-interface`，`:2804` | **有偏差**：任意名称和值都写入 map；没有 supported-property、grammar 或无效值不修改旧声明的机制；`J/bind_element.go:543`、`:558` | `B/css/abstract_property_set_css_style_declaration.cc:147`（LGPL） | 高 | L |
| priority 参数及 `getPropertyPriority()` | O §`the-cssstyledeclaration-interface`，`:2782`、`:2815` | **缺失/有偏差**：忽略第三参数；反而从 value 尾部去掉小写 `!important`；没有 priority getter 方法；`J/bind_element.go:548`、`:558` | `B/css/abstract_property_set_css_style_declaration.cc:100`、`:159`（LGPL） | 高 | M |
| shorthand 展开、读取与删除 | O §`the-cssstyledeclaration-interface`，`:2754`、`:2824`；§`serializing-css-values` | **缺失**：CSSOM map 保存 shorthand 原名，不能按 longhand priority 重建或删除整组；`J/bind_element.go:543`、`:563`、`:568` | `B/css/abstract_property_set_css_style_declaration.cc:86`、`:167`、`:171`（LGPL） | 高 | L |
| 重复声明、important 与顺序 | O §`the-cssstylerule-interface`，`:2250`；§`css-declaration-blocks` | **有偏差**：同名最后一个值覆盖，names 保留首次位置，不比较 important；`J/dom.go:548` 至 `:555` | `B/css/abstract_property_set_css_style_declaration.cc:77`、`:97`（LGPL） | 高 | M |
| `removeProperty()` 返回值与空值删除 | O §`the-cssstyledeclaration-interface`，`:2813` | **部分**：能删除一个原始 map key 并返回旧字符串；缺少 shorthand、canonical value、priority 分离；空值经 formatter 才消失；`J/bind_element.go:568`；`J/dom.go:560` | `B/css/abstract_property_set_css_style_declaration.cc:171`（LGPL） | 中 | M |
| 自定义属性名称大小写 | O §`the-cssstyledeclaration-interface`，`:2751`、`:2808` | **有偏差**：parser、get/set/remove 全部 lowercase，`--Base` 与 `--base` 被合并；`J/dom.go:548`；`J/bind_element.go:560`、`:566`、`:571` | `B/css/abstract_property_set_css_style_declaration.cc:93`、`:185`（LGPL） | 高 | S |
| `length`、`item()`、数字索引 | O §`the-cssstyledeclaration-interface`，`:2724`、`:2743` | **部分**：有 raw names 长度；没有 item 和索引映射，shorthand 未展开导致计数语义也不符；`J/bind_element.go:577`、`:581` | `B/css/abstract_property_set_css_style_declaration.cc:39`、`:43`（LGPL） | 中 | M |
| camelCase、dashed、`cssFloat`、webkit 名称 | O §`the-cssstyledeclaration-interface`，`:2960` 至 `:3018` | **部分**：`cssName()` 支持普通 camelCase、dashed、cssFloat 和大写 `Webkit`；没有 supported attribute 表，任意属性 `Has()` 都 true；小写 `webkitTransform` 不补初始 dash；`J/dom.go:578`；`J/bind_element.go:593` | `B/css/abstract_property_set_css_style_declaration.cc:147`（LGPL）；Blink 名称拦截器具体实现**未核实** | 高 | M |
| prototype、`parentRule` 与接口身份 | O §`the-cssstyledeclaration-interface`，`:2677` | **有偏差**：`CSSStyleDeclaration` 仅以是否存在 `getPropertyValue` 判断 instanceof；inline wrapper 没有 parentRule 分支；`J/prelude_web.js:860`；`J/bind_element.go:552` | `B/css/abstract_property_set_css_style_declaration.cc:23`、`:39`（LGPL）；完整 WebIDL 绑定**未核实** | 中 | M |

### 2.3 CSSStyleSheet、CSSRule 和工具 API

| 特性 | 规范出处 | 现状与证据 | Blink 实现及许可证 | 网站影响 | 改动量 |
|---|---|---|---|---|---|
| `document.styleSheets` 顺序 | O §`css-style-sheet-collections`，`:1237` | **部分**：按 DOM 查询顺序收集 style/link；未实现 HTTP Link header 样式表集合，并直接排除 alternate link；`J/prelude_web.js:551`、`:566` | `B/css/style_sheet_list.cc:38`（LGPL）；HTTP Link 收集路径**未核实** | 高 | M |
| `StyleSheetList` SameObject、live、只读 | O §`extensions-to-the-document-or-shadow-root-interface`，`:1457`；§`the-stylesheetlist-interface` | **有偏差**：getter 每次返回新的可修改 Array，旧 list 不随 DOM 更新；`J/prelude_web.js:566` | `B/dom/tree_scope.cc:769`（BSD）；`B/css/style_sheet_list.cc:44`、`:51`（LGPL） | 高 | M |
| 样式表元数据与关联 | O §`the-stylesheet-interface`；§`the-linkstyle-interface` | **部分**：有 ownerNode/href/type 等基本字段；title 固定 null、父子关系基本为空；`J/prelude_web.js:508`、`:552` | `B/css/css_style_sheet.cc:183`、`:191`、`:597`（LGPL） | 中 | M |
| `disabled` | O §`the-stylesheet-interface`，`:1070` | **部分**：setter 会安排重收集，collector 跳过 disabled sheet；但同步读取仍旧值，sheetOf 未从节点 disabled 属性初始化；`J/prelude_web.js:513`、`:555`、`:588`；`J/mutate.go:185` | `B/css/css_style_sheet.cc:344`（LGPL） | 高 | M |
| `MediaList` 与 sheet media 修改 | O §`the-medialist-interface`；§`the-stylesheet-interface` | **有偏差**：普通 `{mediaText,length:0}`；没有 item/append/delete；collector 使用节点 media attribute，adopted sheet 忽略自身 media；`J/prelude_web.js:512`、`:585`、`:608` | `B/css/media_list.cc:177`、`:186`、`:195`、`:213`（LGPL） | 高 | M |
| `cssRules` live list、规则身份 | O §`the-cssstylesheet-interface`，`:1110`；§`the-cssrulelist-interface` | **有偏差**：每次 map 出新数组和新规则对象；旧规则列表不更新，规则 identity 不稳定；`J/prelude_web.js:516` | `B/css/css_style_sheet.cc:585`（LGPL）；`B/css/css_grouping_rule.cc:342`、`:357`（BSD） | 高 | L |
| `insertRule()` 语法与层级错误 | O §`the-cssstylesheet-interface`，`:1125`；§`css-rules` | **有偏差**：仅检查是否包含 `{` 或若干 at-rule 前缀；不保证恰好一条合法规则，也无 import/namespace 顺序约束；`J/prelude_web.js:518` | `B/css/css_style_sheet.cc:431` 至 `:487`（LGPL） | 高 | L |
| `deleteRule()`、索引转换和 wrapper 脱离 | O §`the-cssstylesheet-interface`，`:1154`；§`css-rules` | **部分**：有范围检查和 splice；没有完整 WebIDL 索引转换及被删 wrapper 的 parent 清理；`J/prelude_web.js:527` | `B/css/css_style_sheet.cc:490`（LGPL）；`B/css/css_grouping_rule.cc:270`（BSD） | 中 | M |
| origin-clean 与跨源 `cssRules` 权限 | O §`the-cssstylesheet-interface`，`:1113`、`:1128` | **缺失于 CSSOM 对象**：sheet/规则数组无 origin-clean 状态或访问门禁；`J/prelude_web.js:508`、`:516`、`:518` | `B/css/css_style_sheet.cc:434`、`:492`、`:585`（LGPL） | 高 | L |
| constructable sheet 构造上下文 | O §`the-cssstylesheet-interface`，`:1086`；§`css-style-sheets` | **部分**：可构造，但没有 constructor document、constructed 标志和 baseURL 处理；`J/prelude_web.js:508` | `B/css/css_style_sheet.cc:191`，特别是 `:197`（LGPL） | 高 | M |
| `replaceSync()` / `replace()` | O §`the-cssstylesheet-interface`，`:1163`、`:1183` | **有偏差**：所有 sheet 都可调用；不剔除 import、不检查修改锁，应用延迟；`J/prelude_web.js:533` | `B/css/css_style_sheet.cc:556`、`:574`（LGPL）。Blink 此版本也同步解析后 resolve，不能仅据“同步解析”判错 | 高 | M |
| `adoptedStyleSheets` 与数组修改 | O §`extensions-to-the-document-or-shadow-root-interface`，`:1466` | **部分**：Proxy 能捕捉 push/索引修改，支持 document/shadow；没有 sheet 类型、constructed 和同文档验证；`J/prelude_web.js:574` | `B/dom/tree_scope.cc:486`（BSD） | 高 | M |
| adopted 与普通 sheet 的级联顺序 | O §`css-style-sheet-collections`，`:1245` | **部分**：collector 将 adopted 放在 DOM sheets 后，方向正确；但异步生效且 media 未处理；`J/prelude_web.js:583`、`:608` | `B/css/style_engine.cc:3214`（LGPL）；最终完整排序路径**未核实** | 高 | M |
| `CSSRule` 类型、继承与 parent 链 | O §`the-cssrule-interface` | **有偏差**：单一 CSSRule 类按字符串前缀猜 type，未知规则默认 type=1；所有 parentRule 为 null；CSSStyleRule/CSSMediaRule 是同一类别名；`J/prelude_web.js:492`、`:540` | `B/css/css_grouping_rule.cc:342`（BSD）；`B/css/css_style_rule.cc:68`（LGPL） | 高 | L |
| `CSSStyleRule.style` 可变声明 | O §`the-cssstylerule-interface`，`:2213`、`:2235` | **有偏差**：每次产生普通对象；修改它不会修改 `_rules` 或触发样式失效，length 固定 0；`J/prelude_web.js:497` | `B/css/css_style_rule.cc:68`（LGPL），包装真实 mutable properties | 高 | L |
| `selectorText` getter/setter 与序列化 | O §`the-cssstylerule-interface`，`:2217`；§`serializing-selectors` | **有偏差**：只取 `{` 前的原文本；无 setter、解析验证或 canonical selector serialization；`J/prelude_web.js:495` | `B/css/css_style_rule.cc:77`、`:93`、`:143`（LGPL） | 高 | L |
| `CSSRule.cssText` 序列化与 setter | O §`the-cssrule-interface`；§`css-rules` | **有偏差**：作为普通可写字段保存原文本，修改 wrapper 不回写 sheet；`J/prelude_web.js:493` | `B/css/css_style_rule.cc:143`（LGPL）；各规则分别序列化 | 中 | L |
| `CSSGroupingRule` 与嵌套 style rules | O §`the-cssgroupingrule-interface`；§`the-cssstylerule-interface` | **缺失可修改层级**：仅 media/supports 能读临时子规则；没有子规则 insert/delete，普通 style rule 无 cssRules；`J/prelude_web.js:505` | `B/css/css_grouping_rule.cc:248`、`:270`、`:357`（BSD）；`B/css/css_style_rule.cc:249`、`:258`（LGPL，已定位，函数体未逐项核实） | 高 | L |
| `CSSMediaRule/CSSConditionRule` | C3 §`the-cssconditionrule-interface`、§`the-cssmediarule-interface` | **部分**：type=4 和临时 cssRules；media 是普通对象，无 conditionText、matches 和正确接口层级；`J/prelude_web.js:494` 至 `:505` | `B/css/css_media_rule.cc:44`、`:55`、`:66`（LGPL）。新 `matches` 成员在 Blink 中的完整绑定**未核实** | 高 | L |
| `CSSSupportsRule` | C3 §`the-csssupportsrule-interface` | **部分**：识别 type=12 和临时子规则，无独立接口、conditionText、matches；`J/prelude_web.js:494`、`:505` | `B/css/css_supports_rule.cc:38`、`:42`、`:52`（BSD） | 中 | M |
| `CSSLayerBlockRule` | `S/css-cascade-5/Overview.bs` §`the-csslayerblockrule-interface` | **缺失**：落入普通 type=1，无法暴露 name 和 grouping 语义；`J/prelude_web.js:494` | `B/css/css_layer_block_rule.cc:12`、`:18`、`:22`（BSD） | 高 | M |
| `CSSLayerStatementRule` | `S/css-cascade-5/Overview.bs` §`the-csslayerstatementrule-interface` | **缺失**：无 nameList 和正确类型；`J/prelude_web.js:494` | `B/css/css_layer_statement_rule.cc:12`、`:19`、`:23`（BSD） | 中 | M |
| `CSSContainerRule` | `S/css-conditional-5/Overview.bs` §`the-csscontainerrule-interface` | **缺失**：无 condition/containerName/containerQuery/conditions 和子规则接口；`J/prelude_web.js:494`、`:505` | `B/css/css_container_rule.cc:16`、`:22`、`:58`、`:70`（BSD）；多 conditions 完整实现**未核实** | 高 | M |
| `CSSFontFaceRule` | `S/css-fonts-4/Overview.bs` §`om-fontface` | **部分**：type=5 可识别，但 style 是临时普通对象，没有 descriptor declaration；`J/prelude_web.js:494`、`:497` | `B/css/css_font_face_rule.cc:37`、`:47`（LGPL） | 中 | M |
| `CSSKeyframesRule` | `S/css-animations-1/Overview.bs` §`interface-csskeyframesrule` | **部分**：只识别 type=7；无 name、live cssRules、append/delete/findRule；`J/prelude_web.js:494`、`:505` | `B/css/css_keyframes_rule.cc:101`、`:110`、`:119`、`:143`（BSD） | 高 | M |
| `CSSKeyframeRule` | `S/css-animations-1/Overview.bs` §`interface-csskeyframerule` | **缺失**：无 keyText 和关联 style wrapper；`J/prelude_web.js:492` 至 `:505` | `B/css/css_keyframe_rule.cc:39`、`:47`、`:66`（BSD） | 中 | M |
| `CSSImportRule` | O §`the-cssimportrule-interface` | **部分**：识别 type=3；没有 href、关联 styleSheet、layerName、supportsText；`J/prelude_web.js:494` | `B/css/css_import_rule.cc:54`、`:88`、`:102`、`:109`（LGPL） | 中 | M |
| `CSSNamespaceRule` | O §`the-cssnamespacerule-interface` | **缺失**：默认 type=1，无 namespaceURI/prefix；`J/prelude_web.js:494` | `B/css/css_namespace_rule.cc:19`、`:32`、`:36`（BSD） | 低 | M |
| `CSSPageRule` | O §`the-csspagerule-interface` | **缺失**：默认 type=1，无 page descriptor/grouping 模型；`J/prelude_web.js:494`、`:505` | `B/css/css_page_rule.cc:41`、`:50`、`:79`（LGPL） | 低 | M |
| `CSSMarginRule` | O §`the-cssmarginrule-interface` | **缺失**：无 name 和 margin descriptor declaration；`J/prelude_web.js:492` 至 `:505` | `B/css/css_margin_rule.cc:13`、`:17`、`:27`（BSD） | 低 | M |
| `CSS.supports(property,value)` | C3 §`the-css-namespace`，`:909` | **缺失**：恒为 false；即使引擎支持的基本声明也报告不支持；`J/prelude.js:159` | `B/css/dom_window_css.cc:44`（BSD），共用属性 parser | 高 | M |
| `CSS.supports(conditionText)` | C3 §`the-css-namespace`，`:933` | **缺失**：同样恒 false；`J/prelude.js:159` | `B/css/dom_window_css.cc:75`（BSD） | 高 | M |
| `CSS.escape()` | O §`the-css.escape()-method`；§`common-serializing-idioms` | **有偏差**：简单字符替换，没有起始数字、`-` 后数字、单独 `-`、NULL/control 的规则；`J/prelude.js:159` | `B/css/dom_window_css.cc:80`（BSD） | 高 | S |
| `CSS.registerProperty()` | 专用 Houdini 规范本地**未找到，规范条款未核实**；O §`utility-apis` 的文档状态原则见 `:3516` | **缺失实际功能**：空函数；Go 的 `RegisterProperty` 是进程级扩展、无 syntax，不能等同 Web API；`J/prelude_web.js:1072`；`Q/htmlcss/extend.go:72`、`:96`、`:108` | `B/css/property_registration.cc:181`、`:198`、`:206`、`:215`、`:257`（BSD） | 中 | L |
| CSS Typed OM，仅记录 | 本地 `css-typed-om` 规范目录**未找到，条款未核实** | **缺失已核实入口**：主动删除 `computedStyleMap`，未见 attributeStyleMap/typed value 接口；`J/prelude_web.js:661` | `B/dom/element.cc:12882`（LGPL）；`B/css/cssom/computed_style_property_map.cc:118`、`:129`、`:150`（BSD） | 低 | L |

### 2.4 CSSOM View、媒体查询与观察器

| 特性 | 规范出处 | 现状与证据 | Blink 实现及许可证 | 网站影响 | 改动量 |
|---|---|---|---|---|---|
| `getBoundingClientRect()` | V §`extension-to-the-element-interface`，`:1340` | **部分**：有同步刷新、viewport 转换和 inline union；返回普通对象，零尺寸 fragment、SVG/table caption 等完整规则未覆盖；`J/dom.go:439`、`:463`、`:528` | `B/dom/element.cc:3465`、`:3571`（LGPL） | 高 | M |
| `getClientRects()` 多片段、空 list | V §`extension-to-the-element-interface`，`:1309` | **有偏差**：始终返回 `[rectOf(element)]`；无盒也有一个零矩形，多行被合并；`J/bind_element.go:290` | `B/dom/element.cc:3501`、`:3552`（LGPL） | 高 | M |
| inline fragment transform | V §`extension-to-the-element-interface`，`:1313` | **部分且有偏差**：InlineBox 已有逐行 SpanRects，但 JS 合并后只变换左上点，宽高保持原值；`Q/widgets/inlineflow_spans.go:134`；`J/dom.go:464` 至 `:469`；`Q/widget.go:191` | `B/dom/element.cc:3494`、`:3559`（LGPL），逐 quad 再取边界 | 高 | M |
| `offsetWidth/offsetHeight` | V §`extensions-to-the-htmlelement-interface`，`:1950`、`:1969` | **有偏差**：复用含 transform 的 rect；规范要求忽略 transform 的 unscaled fragment border-box 尺寸；`J/bind_element.go:293`、`:299` | `B/dom/element.cc:2524`、`:2535`（LGPL） | 高 | M |
| `offsetTop/offsetLeft` | V §`extensions-to-the-htmlelement-interface`，`:1919` | **有偏差**：viewport rect 加页面 scroll，得到页面坐标而非相对 offsetParent padding edge；`J/bind_element.go:301` | `B/dom/element.cc:2500`、`:2512`（LGPL） | 高 | M |
| `offsetParent` | V §`extensions-to-the-htmlelement-interface`，`:1893` | **有偏差**：直接返回 DOM parent，不处理 containing block、body、table、fixed、无盒和 zoom；`J/bind_element.go:307` | `B/dom/element.cc:2546`（LGPL） | 高 | M |
| `clientWidth/clientHeight` | V §`extension-to-the-element-interface`，`:1707` | **有偏差**：直接复用 border bounding rect；没有 padding edge、scrollbar 排除、inline=0、root/body 特例；`J/bind_element.go:303` | `B/dom/element.cc:2678`、`:2707`（LGPL） | 高 | M |
| `clientTop/clientLeft` | V §`extension-to-the-element-interface`，`:1688`、`:1702` | **缺失**：恒为 0；`J/prelude_web.js:815` | `B/dom/element.cc:2555`、`:2561`（LGPL，已定位；具体函数体未核实） | 高 | S |
| `scrollWidth/scrollHeight` | V §`extension-to-the-element-interface`，`:1657`、`:1678`；§`terminology` 的 scrolling area | **部分且有偏差**：递归取所有 widget 的右/下边界，起点已含 border-box，未形成规范 scrolling area；嵌套裁剪、边框和负 margin 会受影响；`J/dom.go:491` 至 `:507` | `B/dom/element.cc:2970`、`:2994`（LGPL），读取 LayoutBox scroll extent | 高 | L |
| `scrollTop/scrollLeft` 读写 | V §`extension-to-the-element-interface`，`:1590`、`:1626` | **缺失**：getter=0，setter noop；`J/bind_element.go:308` | `B/dom/element.cc:2775`、`:2815`、`:2855`、`:2912`（LGPL） | 高 | M |
| 元素 `scroll/scrollTo/scrollBy` | V §`extension-to-the-element-interface`、§`element-scrolling-members` | **部分**：仅 html/body 代理 window；普通 overflow element 无操作；`J/prelude_web.js:647` | `B/dom/element.cc:3018`、`:3043`（LGPL） | 高 | M |
| `scrollIntoView()` 参数和同步布局 | V §`extension-to-the-element-interface`，`:1429` | **部分**：底层可遍历 enclosing scroller，但 JS 总传 block=start，忽略 boolean/options；底层要求已有布局，不主动 flush；`J/bind_element.go:310`；`Q/htmlcss/scroll_into_view.go:28`、`:33` | `B/dom/element.cc:2373`、`:2402`（LGPL） | 高 | M |
| window scrolling、behavior、有限数和返回值 | V §`extensions-to-the-window-interface`，`:671`；§`scrolling` | **部分**：支持数值/options 和相对滚动；忽略 behavior、无规范 Promise 返回、读取布局后 clamp 的边界未建立；`J/window.go:57`；`QB/internal/browser/scripting.go:99`；`Q/widgets/scroll.go:894` | `B/frame/local_dom_window.cc:2050`、`:2070`、`:2085`（BSD） | 高 | M |
| `elementFromPoint()` | V §`extensions-to-the-document-interface`，`:1090` | **部分**：支持 InlineBox source hit，但没有 style/layout flush，只检查负坐标；`J/prelude.go:103`；`J/events.go:351`；`Q/window_dispatch.go:42` | `B/dom/tree_scope.cc:228`、`:238`（BSD） | 高 | M |
| `elementsFromPoint()` | V §`extensions-to-the-document-interface`，`:1117` | **有偏差**：返回最上命中元素的祖先链，漏掉被遮挡的同级元素；`J/prelude_web.js:949` | `B/dom/tree_scope.cc:402`、`:428`（BSD），穿透式 list hit test | 高 | M |
| `caretPositionFromPoint()` | V §`extensions-to-the-document-interface`，`:1147`；§`the-caretposition-interface` | **缺失**：未见该 API；邻近 `caretRangeFromPoint` 恒 null；`J/prelude_web.js:948` 至 `:951` | `B/dom/document.cc:2111`（LGPL） | 中 | L |
| `matchMedia()` 初始匹配与序列化 | V §`extensions-to-the-window-interface`；§`the-mediaquerylist-interface` | **部分**：使用当前 host viewport，media 却原样返回 query；环境偏好是固定值，resolution 使用进程全局 DPR；`J/window.go:381`；`Q/htmlcss/media.go:15`、`:150` | `B/frame/local_dom_window.cc:1117`（BSD）；`B/css/media_query_matcher.cc:97`（LGPL） | 高 | M |
| live `matches` 和 change 事件 | V §`the-mediaquerylist-interface`，`:875` | **缺失**：matches 是创建时布尔值，四个 listener 方法均 noop；`J/window.go:386` 至 `:390` | `B/css/media_query_list.cc:89`、`:110`；`B/css/media_query_matcher.cc:125`（均 LGPL） | 高 | M |
| `innerWidth/innerHeight` | V §`extensions-to-the-window-interface`，`:645` | **部分**：顶层 host 返回 CSS px viewport；frame host 直接读可能尚未更新的 Bounds，没有父文档布局同步；`J/window.go:48`；`QB/internal/browser/scripting.go:86`；`QB/internal/browser/iframe.go:1021` | `B/frame/local_dom_window.cc:1780`、`:1805`（BSD） | 高 | M |
| `devicePixelRatio` 与媒体 resolution 一致性 | V §`extensions-to-the-window-interface`；§`css-pixels`、§`zooming` | **部分**：JS 读 window ContentScale.X；media query 读进程级值，创建 engine 时覆盖；多窗口一致性存在结构风险；`J/window.go:52`；`Q/htmlcss/engine.go:54`；`Q/htmlcss/media.go:15` | `B/frame/local_dom_window.cc:1966`（BSD） | 中 | M |
| ResizeObserver 持续观察与布局时序 | `S/resize-observer-1/Overview.bs` §`processing-model`、§`gather-active-observations-h`、§`broadcast-resize-notifications-h`；HTML §“update the rendering”，`:124572` | **缺失完整模型**：observe 仅安排一次 timeout；contentRect 和两种 boxSize 都用 bounding rect；unobserve/disconnect noop；`J/prelude.js:143` | `B/resize_observer/resize_observer_controller.cc:44`、`:64`（BSD） | 高 | L |
| IntersectionObserver 与布局、绘制顺序 | HTML §“update the rendering”，`:124621` | **部分**：随 painted frame 通知，最多每 50ms 用 rect 检查；与规范 rendering update 中观察步骤不同，并使回调触发逐元素同步布局读取；`J/prelude.js:77`、`:122`；`J/prelude.go:177` | `B/intersection_observer/intersection_observer_controller.cc:90`、`:148`（BSD） | 高 | L |

### 2.5 DOM 解析 API 与样式隔离

| 特性 | 规范出处 | 现状与证据 | Blink 实现及许可证 | 网站影响 | 改动量 |
|---|---|---|---|---|---|
| DOMParser 返回新文档 | HTML §“The DOMParser interface”，`:127031`、`:127109` | **部分，旧问题已修复**：确实调用 createHTMLDocument 并返回新对象；现有回归测试检查不等于 live document；`J/prelude.js:310`；`J/domparser_test.go:10` | `B/xml/dom_parser.cc:34`（LGPL） | 高 | M |
| DOMParser HTML 文档解析 | HTML 同节，`:127129` | **有偏差**：用正则拆 head/title/body，再调用 fragment parser；不能等同完整 HTML document parser；`J/prelude.js:324` 至 `:340`；`Q/htmlcss/scripting.go:124` | `B/xml/dom_parser.cc:37`、`:45`（LGPL） | 高 | L |
| MIME enum 与 XML 解析错误 | HTML 同节，`:127056`、`:127077`、`:127142` | **有偏差**：缺省为 text/html，任意其他 MIME 都进入 HTML fragment 路径；无真正 XML parser/error document；`J/prelude.js:314` 至 `:322` | `B/xml/dom_parser.cc:34`、`:49`（LGPL） | 高 | L |
| createHTMLDocument 的真实文档归属 | HTML `source:3471` 引用 DOM Standard；完整 DOM 条款**未核实** | **有偏差于 Blink**：返回普通 JS 对象，节点由 live `document.createElement()` 创建；所有 node.ownerDocument 固定返回 live document；`J/prelude.js:169` 至 `:190`；`J/bind_dom.go:162` | `B/dom/dom_implementation.cc:128` 至 `:153`（LGPL） | 高 | L |
| detached document 中的 selector/borrowed 方法 | HTML §“The DOMParser interface”，新 Document 要求 | **部分**：五个 query 方法专门转发到 detached 对象，旧 live-document 查询问题有针对性修补；不代表其余 Document API 已独立；`J/prelude.js:197`；`J/domparser_test.go:14` | `B/xml/dom_parser.cc:37`（LGPL），直接创建真正 Document | 高 | M |
| `template.content` 独立 fragment 与 owner document | HTML §“The template element”，`:70303`、`:70323` | **部分**：有持久 fragment，innerHTML 也转入 content；但 fragment 用同一个 StyleEngine 创建，ownerDocument 仍固定 live；`J/domclasses.go:286`；`J/mutate.go:93`；`J/bind_dom.go:162` | `B/html/html_template_element.cc:72`、`:97`（BSD） | 高 | L |
| detached/XML/context-sensitive `innerHTML` | HTML §“The innerHTML property”，`:128829`；§“fragment parsing algorithm steps”，`:129058` | **有偏差**：所有 target 都调用不带 context 的 parser，并包进 `<body>`；不能按 table/select、XML document 或真正 detached owner document 选择解析模式；`J/bind_element.go:155`；`Q/htmlcss/scripting.go:124` | `B/dom/element.cc:10124`，特别是 `:10147`（LGPL） | 高 | L |
| fragment script inertness | HTML §“fragment parsing algorithm steps”，`:129081` | **部分已实现**：fragment 内 script 标记为 started，插入后不执行；不据此宣称整个 detached document 的资源和自定义元素生命周期正确；`J/dynamic_scripts.go:15` 至 `:35` | `B/dom/element.cc:10140`；`B/xml/dom_parser.cc:43`（均 LGPL） | 高 | M |

## 3. 结构性问题

### 3.1 把声明字符串当作 computed/resolved value

`ComputedStyle` 的数值字段、raw map、JS 初始值 map 是三个不同的事实来源。`Property()` 的注释称“computed value as written”，实际直接返回 raw；JS 再用有限 switch 补出浏览器接口。证据：`Q/htmlcss/extend.go:160`、`:164`；`Q/htmlcss/compute.go:1007`；`J/window.go:463`、`:547`。

这会持续产生两类错误：新属性在布局中已实现但脚本返回空字符串；旧属性返回 authored 单位、关键字或 shorthand，而非规范值。O §`resolved-values` 明确要求按属性选择 computed/used value，不能只看是否存在声明。

Blink 将转换挂到属性定义，并显式传入 value phase；width/height 使用 `UsedBoxSize()`，line-height 单独保留 normal，custom property 经过 registry。证据：`B/css/css_computed_style_declaration.cc:387`（LGPL）；`B/css/properties/computed_style_utils.cc:1024`、`:2402`（BSD）；`B/css/computed_style_css_value_mapping.cc:36`（LGPL）。

**建议：**建立属性元数据与 serializer 注册表，分别表示 specified、computed、used 和 resolved。零、auto、none、unset 的存在状态必须独立表达，不能让 CSSOM 反向猜测 `qui.Style` 的零值约定；该约定见 `Q/style.go:11`。

### 3.2 CSSOM 没有真实 declaration block 和 rule tree

inline style 是临时解析的 map，rule.style 又是另一种临时普通对象；规则修改、优先级、声明顺序和对象身份没有共同模型。证据：`J/dom.go:541`；`J/bind_element.go:534`；`J/prelude_web.js:497`、`:516`。

Blink 的 inline 与 rule declaration 都包装 property set，grouping rule 则缓存真实子规则 wrapper，删除时清理 parent。证据：`B/css/abstract_property_set_css_style_declaration.cc:77`、`:147`（LGPL）；`B/css/css_style_rule.cc:68`（LGPL）；`B/css/css_grouping_rule.cc:270`、`:342`（BSD）。这与 O §`css-declaration-blocks`、§`the-cssrulelist-interface`、§`the-cssgroupingrule-interface` 一致。

**建议：**先建立可独立于 widget 存在的 declaration block 和 rule AST，再让 JS wrapper 持有这些对象。禁止通过“读文本—拼文本—全表重解析”实现单条规则声明修改。

### 3.3 同步读取没有统一的生命周期边界

当前存在至少三种待处理状态：

- JS stylesheet collector 的 microtask：`J/prelude_web.js:614`。
- dynamic CSS 的 Go job：`J/cssom.go:57` 至 `:66`。
- htmlcss dirty/reflow 和窗口 layout dirty：`Q/htmlcss/engine_live.go:727`；`Q/window_frame.go:685`。

`rectOf()` 只处理最后一层，`computedStyle.value()` 更只普遍刷新 style。按静态调用链，同一 JS 调用栈内执行 `insertRule()` 后立即读 computed style，尚未执行 collector；已经排入 Go job 的修改也不由该读取排空。这不是仅靠多调用一次 `FlushLayout()` 能解决的问题。

| API | q-browser/qui 当前边界 | Blink 边界 | 结论与规范 |
|---|---|---|---|
| `getComputedStyle()` 创建对象 | 不刷新，`J/window.go:374` | 同样创建 wrapper，`B/frame/local_dom_window.cc:1958`（BSD） | 创建时不 flush 本身不是缺陷；O §`extensions-to-the-window-interface` |
| computed 普通属性读取 | FlushPendingStyles 后递归重新 cascade，`J/window.go:453`；`Q/htmlcss/extend.go:227`、`:264` | 按目标检查 style dirty，再读缓存 style；`B/css/css_computed_style_declaration.cc:309`、`:361`（LGPL） | 干净树上仍重复 cascade；O §`resolved-values` |
| computed width/height | 再进入 rectOf，刷新整窗口 layout，`J/window.go:493`；`J/dom.go:441` | 属性判断 layout dependence，`B/css/css_computed_style_declaration.cc:325`（LGPL） | flush 方向基本正确，但读错几何；O §`resolved-values` |
| computed margin/padding/inset/transform | 没有对应 layout dependency，`J/window.go:517`、`:537` | property `IsLayoutDependent()` 决定是否布局；`B/css/properties/longhands/longhands_custom.cc:7068`、`:10665`、`:10753`（BSD） | 可能返回旧或非 used 值；O §`resolved-values` |
| rect、offset/client size、scroll extent | rectOf 刷 style/layout，`J/dom.go:439`；`J/bind_element.go:293` | `UpdateStyleAndLayoutForNode`，`B/dom/element.cc:2501`、`:2707`、`:2975`、`:3556`（LGPL） | 漏 CSSOM 两层队列；V 对应 Element/HTMLElement 算法 |
| `offsetParent` | 直接 ParentEl，`J/bind_element.go:307` | 先同步 style/layout，`B/dom/element.cc:2546`（LGPL） | 既可能旧，又语义错误；V §`extensions-to-the-htmlelement-interface` |
| hit testing | 不 flush，`J/events.go:351`；`Q/window_dispatch.go:42` | hit test 前同步布局，`B/dom/tree_scope.cc:238`（BSD） | DOM/style 改后可命中旧布局；V §`extensions-to-the-document-interface` |
| scrolling | 直接按现存 scroll metrics clamp，`J/window.go:76`；`QB/internal/browser/scripting.go:99`；`Q/widgets/scroll.go:894` | 非零或需保留分量的 window scroll 先布局，`B/frame/local_dom_window.cc:2070`（BSD） | 内容增长后立即滚到底可能按旧范围截断；V §`scrolling` |
| `scrollIntoView` | 要求已布局，未同步，`Q/htmlcss/scroll_into_view.go:28` | `B/dom/element.cc:2402`（LGPL）先同步 | 新插入元素存在旧几何风险；V §`extension-to-the-element-interface` |

Blink 的 `UpdateStyleAndLayoutForNode()` 也可能更新文档布局，不能把名字误解为“只布局一个节点”；其实现明确调用 `UpdateStyleAndLayout()`：`B/dom/document.cc:3030`。关键优势是统一生命周期、dirty 检查和属性依赖，而非所有操作都天然局部。

**建议：**建立读取屏障，先同步 CSSOM 对象的已发生修改，再按需要推进到 style-clean 或 layout-clean；不通过执行任意 microtask/普通业务 job 来模拟屏障。

### 3.4 小范围样式表修改必然走整表替换

任意有效 dynamic CSS 文本变化最终调用 `SetCSS()`；后者重解析并 `Restyle()`。证据：`J/cssom.go:97`、`:106`；`Q/htmlcss/engine_live.go:242`。因此单个 `insertRule/deleteRule`、disabled 和 adopted 修改，最终都可能触发全表重建。当前同步读未必立即触发这次工作，而是在后续 job 执行时发生。

Blink 标记受影响 TreeScope，并比较活动表和 `RuleSetDiff`，将 changed rule sets 交给 invalidation；只有某些变化，例如 layer 重排，才提升为广泛重算。证据：`B/css/css_style_sheet.cc:253`；`B/css/style_engine.cc:3214`、`:3232`、`:3270`（均 LGPL）。规范对应 O §`the-cssstylesheet-interface`、§`css-style-sheet-collections`；局部失效策略本身是实现设计。

**建议：**保留现有 htmlcss scoped dirty 能力（`Q/htmlcss/engine_live.go:738`），为规则增删和 declaration 修改提供专门的失效入口，而不是继续增加 `SetCSS()` 调用。

### 3.5 一个矩形函数承担了四种互不等价的几何

`rectOf()` 的变换后 viewport bounding box，被复用于 CSS width/height、offset 和 client metrics。`scrollSize()` 又在其上递归扩展 widget 边界。证据：`J/dom.go:439`、`:491`；`J/window.go:493`；`J/bind_element.go:299`。

规范分别要求：

- transformed fragment border boxes：V `getClientRects()`，`:1309`；
- 忽略 transforms 的 offset metrics：V §`extensions-to-the-htmlelement-interface`；
- padding edge/client area：V `clientWidth`，`:1707`；
- scrolling area：V `scrollWidth`，`:1657`；
- 按 box-sizing 选择的 used width/height：O §`resolved-values`。

Blink 相应分开实现：`B/dom/element.cc:2524`、`:2678`、`:2970`、`:3501`（LGPL）；`B/css/properties/computed_style_utils.cc:2402`（BSD）。

**建议：**先暴露布局 fragment、未变换 box metrics 和 scroll extent；各 Web API 再按自身算法组合。`InlineBox.SpanRects()` 已有逐行数据，可作为第一步：`Q/widgets/inlineflow_spans.go:134`。

### 3.6 分离文档仍然共用 live document 的对象归属

DOMParser 已不再直接返回 live document，但创建出的节点仍由 live document 工厂创建，`ownerDocument` 也统一返回 live document；template fragment 同样依赖当前 engine。证据：`J/prelude.js:169`、`:177`；`J/bind_dom.go:162`；`J/domclasses.go:290`。

Blink 的 DOMParser 直接创建 Document；template content 使用 `EnsureTemplateDocument()`；innerHTML 以目标元素作为 parser context。证据：`B/xml/dom_parser.cc:37`（LGPL）；`B/html/html_template_element.cc:72`（BSD）；`B/dom/element.cc:10147`（LGPL）。对应 HTML §“The DOMParser interface”、§“The template element”、§“fragment parsing algorithm steps”。

**建议：**文档身份、节点归属、解析上下文和是否拥有 browsing context 应成为 DOM 层的正式数据；不能靠更多 borrowed-method 转发修补。

### 3.7 Observer shim 不属于统一渲染生命周期

ResizeObserver 的一次性 timeout 和 IntersectionObserver 的 paint 后定时器，与 layout-clean 状态之间没有统一协议。证据：`J/prelude.js:77`、`:143`；`J/prelude.go:177`。HTML 的 rendering update 明确包含 resize gather/broadcast 循环，随后更新 intersection observations：`HTML:124572`、`:124621`。

Blink 将 gather/delivery 与 intersection 计算、任务派发分开：`B/resize_observer/resize_observer_controller.cc:44`、`:64`；`B/intersection_observer/intersection_observer_controller.cc:90`、`:148`（均 BSD）。

**建议：**在稳定布局阶段批量收集 observation snapshot，回调若改变尺寸，再按规范深度规则推进；避免为每个被观察元素分别重新进入同步布局。

**许可证约束：**以上每个 Blink 文件均按实际文件头标注 LGPL 或 BSD；`local_dom_window.cc` 是 Apple 风格 BSD 头，不能按目录或文件年代推断许可证。重建建议只采用规范算法、对象关系和失效设计，不逐行翻译 LGPL 实现。

## 4. WPT

### 4.1 文件统计

以下为实际递归读取统计，口径如下：

- “全部文件”包含资源、参考页、metadata 和 Chromium `-expected.txt`，**不是测试数量**。
- “标记页面”统计 `.html/.htm/.xhtml/.xht/.svg`。
- testharness 页面以直接引用 `testharness.js` 识别。
- reftest 页面以 `<link rel=match/mismatch>` 识别。
- JS 入口统计 `.any.js/.window.js/.worker.js` 文件；一个入口可能展开多个运行变体。
- 主目录统计包含其子目录；下面的子目录行不可重复相加。

| WPT 目录，相对 external/wpt | 全部文件 | 标记页面 | testharness 页面 | reftest 页面 | JS 入口 |
|---|---:|---:|---:|---:|---:|
| `css/cssom` | 389 | 312 | 271 | 12 | 1 |
| `css/cssom-view` | 331 | 266 | 235 | 11 | 1 |
| `css/css-conditional` | 530 | 507 | 235 | 173 | 0 |
| `css/css-conditional/js`，上一行子集 | 13 | 11 | 11 | 0 | 0 |
| `css/css-conditional/container-queries`，同为子集 | 362 | 350 | 212 | 49 | 0 |
| `css/css-cascade` | 186 | 172 | 95 | 51 | 0 |
| `css/css-fonts` | 2549 | 913 | 177 | 386 | 0 |
| `css/css-animations` | 328 | 308 | 131 | 37 | 0 |
| `css/css-properties-values-api` | 151 | 129 | 112 | 7 | 0 |
| `css/css-typed-om` | 472 | 370 | 352 | 5 | 11 |
| `css/mediaqueries` | 118 | 112 | 36 | 58 | 0 |
| `resize-observer`，位于 css 目录外 | 51 | 43 | 33 | 3 | 1 |
| `intersection-observer`，位于 css 目录外 | 202 | 185 | 159 | 1 | 1 |

`cssom`、`cssom-view` 的 testharness/reftest 分类没有重叠。未被两种标记识别的页面，不能一概视为手动测试，可能是参考页、资源页或其他测试形式。

`css-fonts`、`css-animations` 等整目录的大部分测试超出本模块；统计表示可检索语料规模，不表示这些测试都应成为本模块验收项。Typed OM 的 WPT 本地存在，而对应规范源目录不在提供的 specs checkout 中。

### 4.2 可以低成本接入的测试

现有 JS 单测可建立 test window、渲染文档并执行脚本：`J/runtime_test.go:39`、`:56`。因此优先适配同步 testharness 和断言，不必先建立完整截图 runner。

| 层级 | 已打开的代表测试 | 接入判断 |
|---|---|---|
| 纯函数 | `W/cssom/escape.html:9`、`:38` | 最便宜；检查参数、NULL、数字前缀，无布局依赖 |
| declaration block | `W/cssom/cssstyledeclaration-csstext-important.html:7`；`cssstyledeclaration-csstext-final-delimiter.html:14` | 很便宜；能直接揭示 priority、shorthand 与 cssText canonicalization 缺陷 |
| computed declaration | `W/cssom/cssstyledeclaration-custom-properties.html:12`；`computed-style-001.html:36` | 低成本；覆盖枚举、只读异常、继承、百分比 resolved width |
| sheet mutation | `W/cssom/insertRule-syntax-error-01.html:10`；`adoptedstylesheets-modify-array-and-sheet.html:13` | 低成本且价值高；特别适合发现“修改后立即读取”与 rule.style 不回写 |
| conditional CSSOM | `W/css-conditional/js/supports-conditionText.html:13` | 低成本；不需要复杂布局，检查规则对象和 conditionText |
| 简单 geometry | `W/cssom-view/cssom-getClientRects-002.html:18`；`scrollWidthHeight-negative-margin-001.html:36` | 中低成本；须使用真实布局，并保留整数和 fragment 语义 |
| iframe resolved style | `W/cssom/computed-style-002.html:9`、`computed-style-003.html:9`、`computed-style-004.html:9` | 不宜归入最便宜批次；依赖 iframe document、document.write 和父子布局同步 |
| 视觉 geometry | `W/cssom-view/getClientRects-inline.html:4`、`:40` | 是 reftest，且含 float、writing-mode；不能因名称含 getClientRects 就归入廉价纯 API 测试 |

不得用“手动 DrainJobs 后通过”替代同步语义测试。现有 dynamic sheet 单测在每次检查前显式 drain jobs 和 layout：`J/webapi_test.go:92`、`:145`，它验证最终结果，但没有验证同一调用栈内立即可见。

### 4.3 layout golden 的可复用范围

实际统计 `Q/htmlcss/testdata/layout` 有 **131 个 HTML fixture 和 131 个 `.golden.json`**。

harness 使用 Chrome 记录有 id 元素的 border rect，并在 Go 中比较 x/y/w/h；固定 viewport 为 640×480，默认误差 1px，allowlist 匹配不到差异也会失败。证据：`Q/htmlcss/dom_layout_test.go:20`、`:43`、`:89`、`:125`、`:169`。

它适合保护重建 CSSOM 时的既有布局结果，但不能直接证明 CSSOM 接口合规，因为它没有通过 q-browser 的 JS `getComputedStyle/offset/client` 绑定读取结果。应扩充记录格式，额外记录：

- 每元素的完整 `getClientRects()` 列表；
- 未变换 offset/client metrics；
- scroll extent 和 scroll offset；
- 指定 longhand 的 resolved value；
- 同步 mutation-read 序列。

现有相关 Go 回归测试已经覆盖 detached DOMParser 和 clipped panel scrollHeight：`J/domparser_test.go:10`、`:28`；本次没有执行，不能报告其当前通过数。

## 5. 建议的重做顺序

下面的 WPT 数字是**建议验收目标，不是本次测试结果**。以整文件全部子测试通过计为一份；不允许删断言或通过额外异步 drain 改写同步要求。

| 顺序 | 工作 | 验收标准 |
|---|---|---|
| 1 | 固定最小差分基线，并修 `CSS.escape`、自定义属性大小写及 `line-height:0` 读取 | 覆盖 O §`common-serializing-idioms`、§`the-cssstyledeclaration-interface`、§`resolved-values` 的相应分支；`escape.html` **1/1 文件全通过**；补充大小写和零值同步读取断言；131 对 golden 无新增非豁免差异 |
| 2 | 建立正式 declaration block，统一 inline style 与 rule.style 的 parser、priority、longhand、顺序、序列化和 SameObject | 覆盖 O §`css-declaration-blocks`、§`the-cssstyledeclaration-interface`、§`the-elementcssinlinestyle-mixin`；`cssstyledeclaration-csstext-important.html`、`cssstyledeclaration-csstext-final-delimiter.html` **2/2 文件全通过**；额外验证字符串中分号、无效值不覆盖、remove shorthand、attribute mutation |
| 3 | 建立 CSSOM mutation 到 style/layout 的同步读取屏障 | 覆盖 O §`extensions-to-the-window-interface`、§`the-cssstylesheet-interface`，V 对应几何/滚动算法；`computed-style-001.html` **1/1 文件全通过**；新增 insert/delete/disabled/adopted/rule.style 修改后同栈读取用例，禁止 DrainJobs；干净树重复读取不增加 restyle/layout 次数 |
| 4 | 建立属性元数据与 computed/resolved serializer | 逐项覆盖 O §`resolved-values` 中 color-like、line-height、尺寸、margin/padding、inset 和一般 computed value 分支；`cssstyledeclaration-custom-properties.html`、`resolved-border-width.html` **2/2 文件全通过**；对所有引擎支持 longhand 建立清单，逐项检查初始、继承、显式值、CSS-wide keyword、无盒和伪元素；未核实项不得标完整 |
| 5 | 建立真实 stylesheet/rule tree、live wrapper 和权限状态，再接条件规则、layers、font/keyframes | 覆盖 O 的 sheet/rule 各接口、C3 CSSCondition/Media/Supports、Cascade 5 layer API、Fonts 4 font-face API、Animations 1 keyframe API；`insertRule-syntax-error-01.html`、`adoptedstylesheets-modify-array-and-sheet.html`、`css-conditional/js/supports-conditionText.html` **3/3 文件全通过**；跨源访问门禁、constructed/import、adoption 文档限制单独验收 |
| 6 | 拆分 fragment rect、box metrics 和 scroll extent，并完成元素滚动接口 | 覆盖 V §`extension-to-the-element-interface`、§`extensions-to-the-htmlelement-interface`、§`scrolling`；`cssom-getClientRects-002.html`、`scrollWidthHeight-negative-margin-001.html` **2/2 文件全通过**；新增 multiline、transform、border/padding、无盒、嵌套 clip、负 margin、RTL 和根元素差分；扩展后的 golden 无未解释差异 |
| 7 | 重建真正的分离 Document 和上下文 fragment parser，再接父子文档 flush | 覆盖 HTML DOMParser、template、innerHTML/fragment parsing；验证 ownerDocument、文档 identity、template inert owner、MIME 错误和 XML error document；`computed-style-002/003/004.html` **3/3 文件全通过**后，才声明 iframe resolved style 同步已覆盖 |
| 8 | 将 live matchMedia、ResizeObserver、IntersectionObserver 纳入布局生命周期 | 覆盖 V §`the-mediaquerylist-interface`、Resize Observer processing model、HTML rendering update；从对应 WPT 中建立固定 manifest，再要求 **manifest 内全部通过，零 timeout**；同时记录 resize→layout→observer→paint 顺序，验证 disconnect、重复尺寸变化及回调引起的再布局 |
| 9 | 改为规则级失效，最后推进注册属性和 Typed OM | 依据实际 dirty/rule diff 限制 restyle；单条规则编辑不得无条件全表重解析；此前 WPT 全部保持通过，131 对旧 golden 及新增 API golden 无新增差异。`CSS.registerProperty` 和 Typed OM 必须先补齐本地规范源，再制定独立 manifest |

步骤 3 和 5 不应依赖“执行所有排队任务”完成同步；步骤 4 也不应继续扩充 `cssInitialValues` 补丁表。对应问题分别由 `J/cssom.go:57`、`J/prelude_web.js:614` 和 `J/window.go:547` 直接显示。

所有重建应从规范算法和独立数据模型实现。Blink 的 LGPL 文件用于理解行为及设计边界；不能逐行转换为 MIT Go 代码。

## 6. 未核实清单

1. **实际测试结果未核实。** 本次没有运行 Go tests、131 对 golden、WPT 或 Chromium；没有可报告的 pass/fail/timeout 基线。表中的确定偏差来自已打开源码，具体页面触发结果仍需差分执行。

2. **真实网站影响未实测。** 高/中/低为基于 API 用途和错误传播范围的工程评估。没有复现任何网站，也没有把注释中的网站事故当成本次实验结果。

3. **所有 CSS 属性的完整矩阵未核实。** 已核对 resolved-value 特殊类别及通用 fallback；没有逐个打开 Chromium 数百个 longhand serializer，也没有证明所有 htmlcss 支持属性的 grammar、继承、初始值和动画值均正确。

4. **transform 专用规范细节未核实。** 已核对 O 的外部 special-case 入口和 Blink resolved transform 路径；没有完整审计 CSS Transforms 对 matrix、transform-origin、SVG 和 3D 的序列化要求。

5. **颜色完整序列化未核实。** 已确认有限 rgb/rgba 输出和部分属性直接 raw fallback；Color 4/5 的所有色空间、精度、alpha 和 visited-style 隐私分支未逐项核对。

6. **动画/transition 采样与 computed style 一致性未核实。** `ComputedStyleForState()` 会重新 interpret 声明已核实；其与动画合成、采样时间和动态状态布局的完整关系未审完，不能据此宣称动画 computed value 正确或全部错误。

7. **Houdini 规范缺失。** 提供的 specs 目录只有 csswg-drafts 和 whatwg-html；未找到 CSS Properties and Values API、CSS Typed OM 的对应规范源。已报告 JS 空实现及 Blink 对照，专用规范条款未核实。

8. **完整 DOM Standard 未提供。** `createHTMLDocument()` 的完整规范在 DOM Standard；本地 HTML 只引用该方法。节点归属错误可由 q-browser 与 Blink 对照确认，但其所有 DOM 合规分支未核实。

9. **DOMParser 的资源、自定义元素和安全策略全链路未核实。** 本次核对了新文档对象、MIME/XML、解析上下文和 fragment script inertness；未完成 detached image/font/link 加载、Trusted Types、CSP、custom element upgrade 及 adopt/import 后行为审计。

10. **部分新接口及完整 WebIDL 绑定未核实。** 包括 `CSSMediaRule.matches`、`CSSSupportsRule.matches` 的 Blink 暴露状态、`CSSContainerRule.conditions` 全实现、命名属性拦截器，以及 NaN/Infinity、异常顺序和所有 descriptor/prototype 细节。

11. **其他现代 CSSRule 扩展未逐项审计。** `CSSScopeRule`、`CSSStartingStyleRule`、`CSSPropertyRule`、`CSSCounterStyleRule`、`CSSNestedDeclarations`、`CSSPositionTryRule`、字体其他规则等，当前 generic fallback 的结构问题已显示，但各接口的规范、Blink 实现和 WPT 尚未建立完整证据链。

12. **复杂几何边界未执行验证。** SVG、table caption、分页/分栏 fragmentation、writing-mode、zoom、overlay scrollbar、shadow retargeting 和空 fragment 的全部组合未核实。不能把矩形基础路径已有实现解释为这些情况已合规。

13. **宿主 resize/DPR 生命周期未完整审计。** 已确认 frame viewport 读取 Bounds、media DPR 为进程级；窗口移动到不同显示器、页面缩放和宿主重建 engine 的实际触发顺序未核实。

14. **WPT 统计不是 runner manifest。** 本次使用源码标记统计文件，没有展开 WPT URL variants、生成入口、运行环境、manual/crash 分类或所有间接 harness 引用；不应将目录文件数换算为通过率。