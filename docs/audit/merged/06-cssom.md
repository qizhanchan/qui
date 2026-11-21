# 模块 6 合并审计：CSSOM 与面向脚本的样式 API

输入：报告 A（Codex，`docs/audit/reports/06-cssom.md`）、报告 B（Claude Opus，`docs/audit/reports-claude/06-cssom.md`）。合并依据 `briefs/merge.md`、`briefs/00-common.md`、`briefs/06-cssom.md`。

路径前缀（只用于本文实际打开过的行）：

| 前缀 | 绝对路径 |
|---|---|
| `Q/` | `/opt/go_work/src/github.com/qizhanchan/qui/` |
| `J/` | `/opt/go_work/src/github.com/qizhanchan/q-browser/internal/js/` |
| `QB/` | `/opt/go_work/src/github.com/qizhanchan/q-browser/` |
| `B/` | `/opt/cpp_work/chromium/src/third_party/blink/renderer/core/` |
| `W/` | `/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt/` |

Blink 引用：本次重新打开过的行直接写 `path:line`；只来自原报告、本次未重开的行标“（据 A）/（据 B）”。许可证按文件头核对过：`css_computed_style_declaration.cc`、`xml/dom_parser.cc` 是 LGPL（GNU Lesser）；`dom/element.cc`、`dom/document.cc`、`css/css_style_sheet.cc`、`css/abstract_property_set_css_style_declaration.cc`、`css/media_query_list.cc`、`css/style_engine.cc` 是 LGPL（GNU Library GPL）；`longhands_custom.cc`、`computed_style_utils.cc`、`resize_observer_controller.cc` 是 BSD（Chromium Authors）；`dom/tree_scope.cc`、`css/dom_window_css.cc`、`frame/local_dom_window.cc` 是 BSD（Apple/Google 风格的 BSD 头）。其余 Blink 文件的许可证沿用原报告的标注。

本次运行过的测试：`go test -count=1 -run 'TestDynamicStyles|TestComputed|TestDOMParser|TestScrollHeight|TestGetComputedStyleReflectsHover' ./internal/js/`（q-browser），结果 ok。这些测试先 drain jobs 再读取，所以覆盖不到同步读取的语义。

---

## 1. 摘要

1. CSSOM 层基本上由 JS 字符串 shim 和 Go DynamicObject 组成，没有真实的 declaration block、rule tree 或 resolved-value 层。几何 API 全部从同一个原语 `rectOf()` 派生，它返回的是变换后的 border box。
2. 最高风险是样式表修改异步生效：insertRule、`<style>`、link、adopted 的修改要经过 microtask 和 PostJob 才调用 `SetCSS`，而 `FlushPendingStyles` 看不到这些待处理的修改，所以同一调用栈里的 getComputedStyle 和几何读取都拿到旧值。
3. getComputedStyle 的问题：未声明或继承来的 longhand 大多返回 `""`（只有 38 项初始值白名单）；width/height 是变换后的 border box；margin、inset、transform 不是 used value；而且每读一个属性都要对整条祖先链重跑 cascade。
4. 几何的问题：getClientRects 永远只返回 1 个矩形；clientWidth 等于 border box，根元素也不例外；offsetParent 和 offsetTop 是错的；元素的 scrollTop/scrollLeft/scrollTo 不生效；scrollIntoView 不刷新布局，所以对刚插入的元素无效。
5. `CSS.supports` 永远返回 false，而 htmlcss 的 `@supports` 几乎永远为真，两者互相矛盾。`CSS.escape` 不转义开头的数字，内部的 getElementById 转发也因此受影响。
6. `innerHTML` 一律按 `<body>` 上下文解析，所以 `tbody.innerHTML='<tr>…'` 会丢掉表格结构。DOMParser、createHTMLDocument 和 template 的节点都挂在 live 引擎上，被登记为 restyle root。
7. 每次样式表修改都会全表重新解析并 Restyle 所有 root，CSS-in-JS 的批量 insertRule 会把这份开销放大。
8. matchMedia 是静态快照，不派发 change 事件。ResizeObserver 只回调一次。
9. 合并共得到 64 行差距，裁决了 22 处分歧，否定或降级了 13 条结论（见 §7）。

---

## 2. 合并差距表

规范简称：**O** = `css/cssom-1/Overview.bs`，**V** = `cssom-view-1/Overview.bs`，**C3** = `css-conditional-3/Overview.bs`，**HTML** = whatwg-html `source`（均在 `/opt/cpp_work/specs/` 下）。排序：先按影响（高→低），同一影响内按改动量（S→M→L）。

| 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 | 影响 | 改动量 | 来源 | 核实 |
|---|---|---|---|---|---|---|---|---|
| 1 | `CSS.supports()` 两种形式 | C3 §the-css-namespace | **缺失**：恒为 false，`J/prelude.js:159`。htmlcss 的 `@supports` 几乎恒真（`Q/htmlcss/media.go:375-397`），两者矛盾 | `B/css/dom_window_css.cc:44-48`（BSD） | 高 | S（先对齐 `supportsMatches`）/M（真正的值校验） | A+B | 双方一致 |
| 2 | getComputedStyle 的 width/height | O §resolved-values | **有偏差**：取 `rectOf().W/H`（`J/window.go:493-496`），即变换后的 border box（`J/dom.go:446-449`）；不区分 content-box，不处理 display:none 或 inline 的回落 | `B/css/properties/longhands/longhands_custom.cc:12711-12727`（BSD，`UsedBoxSize`，非 box 时回落到 computed） | 高 | S | A+B | 双方一致 |
| 3 | getClientRects：多片段、无盒时返回空列表 | V §extension-to-the-element-interface | **有偏差**：永远返回 `[rectOf(el)]`，`J/bind_element.go:290-292`。display:none 也有 1 个矩形，jQuery `:visible` 一类判断会因此失效（库源码未核实） | `B/dom/element.cc:3501`（LGPL，据 A/B） | 高 | S | A+B | 双方一致 |
| 4 | clientWidth/clientHeight | V §extension-to-the-element-interface（clientWidth） | **有偏差**：等于 border box（`J/bind_element.go:303-304`），没有扣除 border 和滚动条；根元素返回的是文档高度，而不是视口高度 | `B/dom/element.cc:2705-2709`（LGPL，先 UpdateStyleAndLayoutForNode） | 高 | S | A+B | 双方一致 |
| 5 | 元素的 scrollTop/scrollLeft 读写，以及 `Element.scroll/scrollTo/scrollBy` | V §element-scrolling-members | **缺失**：getter 恒为 0，setter 是 noop（`J/bind_element.go:308-309`）；scrollTo/scrollBy 只对 html/body 转发给 window（`J/prelude_web.js:647-649`）。`documentElement.scrollTop` 同样恒为 0 | `B/dom/element.cc:2815`、`:2912`（LGPL，据 A/B） | 高 | S | A+B | 双方一致 |
| 6 | scrollIntoView：同步布局和参数 | V §extension-to-the-element-interface（scrollIntoView） | **有偏差**：绑定直接调用 `ScrollIntoView(ScrollBlockStart)`（`J/bind_element.go:310-312`），不刷新布局，忽略 boolean 和 options；而底层“未布局的元素保持不动”（`Q/htmlcss/scroll_into_view.go:28-33`），所以“追加消息后立即 scrollIntoView”这种用法无效 | `B/dom/element.cc:2402`（LGPL，据 A） | 高 | S | A+B | 已复核确认（严重度裁为高，见 §3 D5） |
| 7 | 未声明、继承来的 longhand 返回初始值或继承值 | O §extensions-to-the-window-interface（getComputedStyle 第 5 步）、§resolved-values | **有偏差**：其余属性读 raw 声明表（`J/window.go:537`，`Q/htmlcss/extend.go:164-175`），找不到就查 38 项的 `cssInitialValues`（`J/window.go:547-557`），都没有就返回 `""`。继承来的 font-weight、text-align 等也返回白名单值或 `""` | `B/css/properties/longhands/longhands_custom.cc:4982`（BSD，据 A/B） | 高 | M | A+B | 双方一致（B 给的“23 项”不对，实为 38 项） |
| 8 | 样式表修改后同步可见 | O §the-cssstylesheet-interface；HTML “update the rendering” | **缺失**：修改链是 `schedule()` microtask（`J/prelude_web.js:614`）→ `__setDynamicCSS` 的 PostJob（`J/cssom.go:57-66`）→ `SetCSS`（`J/cssom.go:97-106`）。`FlushPendingStyles` 只认 `dirty` 和 `reflow`（`Q/htmlcss/engine_live.go:727-729`），所以同一调用栈里的读取拿到旧值 | `B/dom/document.cc:2824-2832`（LGPL，UpdateStyleAndLayoutTree 内的 `UpdateActiveStyle()`）；`B/css/css_style_sheet.cc:253`（LGPL，DidMutate） | 高 | M | A+B | 双方一致 |
| 9 | getComputedStyle 的读取代价（缓存） | 实现质量；O §resolved-values | **有偏差**：每读一个属性都先 `FlushPendingStyles`（`J/window.go:453`），再对元素及其整条祖先链重跑 `mergedDeclsRest + interpret`（`Q/htmlcss/extend.go:223-264`），没有任何缓存 | `B/css/css_computed_style_declaration.cc:309-335`（LGPL，按 dirty 状态和 `IsLayoutDependent` 决定刷新） | 高 | M | A+B | 双方一致 |
| 10 | offsetParent | V §extensions-to-the-htmlelement-interface | **有偏差**：直接返回 DOM parent（`J/bind_element.go:307`） | `B/dom/element.cc:2546-2552`（LGPL） | 高 | M | A+B | 双方一致 |
| 11 | offsetTop/offsetLeft | 同上 | **有偏差**：变换后的视口坐标加页面滚动（`J/bind_element.go:301-302`），既不相对于 offsetParent，也没有忽略 transform | `B/dom/element.cc:2499-2503`（LGPL） | 高 | M | A+B | 双方一致 |
| 12 | matchMedia：live `matches` 和 change 事件 | V §the-mediaquerylist-interface | **缺失**：返回普通对象，`matches` 是创建时的快照，4 个监听方法都是 noop（`J/window.go:381-393`）；`media` 原样返回 query | `B/css/media_query_list.cc:110`（LGPL，据 A/B） | 高 | M | A+B | 双方一致 |
| 13 | ResizeObserver | resize-observer-1 §processing-model | **有偏差**：observe 后只 `setTimeout` 回调一次；contentRect 和两种 boxSize 都是变换后的 border box；unobserve/disconnect 是空操作（`J/prelude.js:143-154`） | `B/resize_observer/resize_observer_controller.cc:44`（BSD，据 A） | 高 | M | A+B | 双方一致 |
| 14 | transform 的 resolved value（matrix）与 WebKitCSSMatrix | O §resolved-values；css-transforms（未核实） | **有偏差**：返回 raw 文本或白名单里的 `"none"`（`J/window.go:537`、`:552`）；WebKitCSSMatrix 不解析字符串（据 B，prelude_web.js:875-888，未重开） | `longhands_custom.cc:10759`（BSD，据 A/B） | 高 | M | A+B | 双方一致 |
| 15 | inline 声明块的 tokenization | O §css-declaration-blocks | **有偏差**：`strings.Split(s, ";")` 加 `IndexByte(':')`（`J/dom.go:541-558`），会切开 data URI 里的 `;`，之后任何一次 setProperty 都会把碎片写回 style 属性 | `abstract_property_set_css_style_declaration.cc:74`（LGPL，据 A） | 高 | M | A+B | 双方一致 |
| 16 | CSSStyleRule.style 是活的声明 | O §the-cssstylerule-interface | **有偏差**：每次返回一个用 `;` 切分的新普通对象，修改它不回写规则（`J/prelude_web.js:497-504`），JSS 一类改 `rule.style` 的库因此失效 | `css_style_rule.cc:68`（LGPL，据 A/B） | 高 | M | A+B | 双方一致（A 高 / B 中，取高） |
| 17 | `innerHTML` 按上下文解析（table/select 等） | HTML §“fragment parsing algorithm steps” | **有偏差**：setter 调用 `parseFragment`（`J/bind_element.go:155-156`），后者一律解析成 `"<body>"+src+"</body>"`（`Q/htmlcss/scripting.go:124-131`），所以 `tbody.innerHTML='<tr>…'` 的 tr/td 结构被丢弃 | `B/dom/element.cc:10147`（LGPL，据 A） | 高 | M | A | 已复核确认 |
| 18 | 分离文档的归属与 restyle（createHTMLDocument / DOMParser） | HTML §“The DOMParser interface”；DOM Standard（本地未提供） | **有偏差**：createHTMLDocument 返回 JS 伪对象，节点由 live document 创建（`J/prelude.js:169-191`）；`NewEl` 把每个元素登记为 restyle root（`Q/htmlcss/el.go:466`），而 `Restyle()` 遍历所有 root（`Q/htmlcss/engine_live.go:1215-1233`）。结果是分离 DOM 也用 live 样式表做级联，并参与每次全量重算 | `xml/dom_parser.cc:37-45`；`dom_implementation.cc:128`（均 LGPL，据 A/B） | 高 | L | A+B | 双方一致（A 高 / B 中，取高：既影响正确性也影响性能） |
| 19 | 样式表修改的增量失效 | 实现设计；O §css-style-sheet-collections | **缺失**：任何修改都拼出整份 CSS，再执行 `SetCSS` → `parseCSSIn` + `Restyle()`（`J/cssom.go:97-106`；`Q/htmlcss/engine_live.go:242-248`） | `style_engine.cc:3214`（LGPL，据 A/B） | 高 | L | A+B | 双方一致 |
| 20 | 计算值规范化（关键字/em/calc/% 转为 computed 值） | O §resolved-values | **有偏差**：raw 返回声明文本，例如 `font-weight:bold` 返回 `"bold"`；min/max-* 等属性的 em/calc 原样返回（`J/window.go:537`；`Q/htmlcss/extend.go:164-175`）。逻辑属性（block-size 等）也没有专门路径 | `computed_style_utils.cc`（BSD，据 A/B） | 中 | L | A+B | 双方一致 |
| 21 | `line-height: 0` 的读取 | O §resolved-values | **有偏差**：引擎用 `-1` 表示显式 0（`Q/htmlcss/compute.go:1276-1280`，字段注释 `:62`），JS 只认 `>0`，于是返回 `"normal"`（`J/window.go:521-528`）。这属于“0 表示未设置”一类 bug。继承路径见 `compute.go:1028-1029` | `computed_style_utils.cc:1024`（BSD，据 A/B） | 中 | S | A | 已复核确认 |
| 22 | getComputedStyle 的 `length`、`item()`、枚举、`getPropertyPriority`、自定义属性枚举 | O §the-cssstyledeclaration-interface | **缺失**：`Keys()` 返回 nil，`Has()` 恒为 true（`J/window.go:599-601`）；除 `getPropertyValue` 外的名字都被当作属性名去查，返回字符串，所以调用 `item()` 会抛 TypeError（`J/window.go:585-596`） | `B/css/css_computed_style_declaration.cc:407-440`（LGPL，据 A/B） | 中 | S | A+B | 双方一致（A 高 / B 中，取中） |
| 23 | element.style 的 priority 参数与 `getPropertyPriority` | O §the-cssstyledeclaration-interface（setProperty） | **缺失**：忽略第三个参数，并从 value 尾部剥掉 `!important`（`J/bind_element.go:548`、`:558-562`）；没有 getPropertyPriority | `abstract_property_set_css_style_declaration.cc:100`、`:159`（LGPL，据 A/B） | 中 | S | A+B | 双方一致 |
| 24 | element.style 里自定义属性名的大小写 | O §setProperty 第 2 步 | **有偏差**：parse、get、set、remove 全部转小写（`J/dom.go:548`；`J/bind_element.go:560`、`:566`、`:571`）。computed 一侧保留了大小写（`J/window.go:590`） | 同上（LGPL，据 A/B） | 中 | S | A+B | 双方一致 |
| 25 | camelCase、webkit 名称与 `in` 查询 | O §camel-cased/webkit-cased attribute | **部分**：`cssName` 处理了 `cssFloat` 和 `Webkit…`，但小写 `webkitTransform` 变成 `webkit-transform`（`J/dom.go:579-597`）；`Has` 恒为 true（`J/bind_element.go:593`），所以 `'xxx' in el.style` 永远为真，前缀探测会失效 | `css_style_declaration.cc`（BSD，据 B） | 中 | S | A+B | 部分成立（A 高 / B 低，裁为中） |
| 26 | pseudoElt 参数 | O §extensions-to-the-window-interface | **缺失**：第二个参数被忽略（`J/window.go:374-380`） | `B/css/css_computed_style_declaration.cc:119`、`:205`（LGPL，据 A） | 中 | M | A+B | 双方一致（A 高 / B 中，取中） |
| 27 | 物理 margin/padding 的 used value | O §resolved-values | **有偏差**：读取 `cs.Margin`/`cs.Padding`（`J/window.go:517-520`），`auto` 和 `%` 得到 0，也不刷新布局 | `longhands_custom.cc:7068`（BSD，据 A/B） | 中 | M | A+B | 双方一致 |
| 28 | top/right/bottom/left 的 used value | O §resolved-values | **有偏差**：返回 raw 文本或 `"auto"`（`J/window.go:537`、`:549`） | `computed_style_utils.cc:771`（BSD，据 A/B） | 中 | M | A+B | 双方一致 |
| 29 | setProperty 校验属性名和值 | O §setProperty 第 5-6 步 | **缺失**：任意名称和值都写入（`J/bind_element.go:543-550`）。依赖“赋值后读回”的特性探测会全部为真 | `abstract_property_set_css_style_declaration.cc:147`（LGPL，据 A/B） | 中 | M | A+B | 部分成立（A 高 / B 低，裁为中） |
| 30 | element.style 的 shorthand 展开、读取与删除 | O §getPropertyValue、§removeProperty | **缺失**：按名字原样存取（`J/bind_element.go:563-576`） | `abstract_property_set_css_style_declaration.cc:86`、`:171`（LGPL，据 A） | 中 | M | A+B | 双方一致 |
| 31 | document.styleSheets（StyleSheetList） | O §css-style-sheet-collections、§the-stylesheetlist-interface | **有偏差**：每次 getter 都返回新数组（`J/prelude_web.js:566-571`）。合成的 `<style data-qb-stylesheet>` 与对应的 `<link>` 各算一张表，造成重复计数（`J/prelude_web.js:568`；合成节点见 `QB/internal/doc/prepare.go:283-290`）；alternate link 被排除（`J/prelude_web.js:551`）；没有 ShadowRoot.styleSheets | `tree_scope.cc:769`（BSD，据 A）；`style_sheet_list.cc:38`（LGPL，据 A） | 中 | M | A+B | 已复核确认（重复计数由 B 提出，代码成立） |
| 32 | cssRules 是 live 列表，规则对象身份稳定 | O §the-cssrulelist-interface | **有偏差**：每次 `map` 出新对象（`J/prelude_web.js:516`），没有 `item()` | `css_style_sheet.cc:585`（LGPL，据 A/B） | 中 | M | A+B | 双方一致 |
| 33 | insertRule 的语法和层级错误 | O §insert a CSS rule | **有偏差**：只要求包含 `{`，或以 `@import/@charset/@namespace/@layer` 开头（`J/prelude_web.js:522`）。无效选择器、一次插入多条规则都被接受；没有 HierarchyRequestError | `css_style_sheet.cc:431-487`（LGPL，据 A/B） | 中 | M | A+B | 已复核（A 的描述正确；B 说“只检查 `{`”不准确） |
| 34 | selectorText 的 setter 与序列化 | O §the-cssstylerule-interface、§serializing-selectors | **有偏差**：只读，取 `{` 之前的原文（`J/prelude_web.js:495`） | `css_style_rule.cc:93`（LGPL，据 A/B） | 中 | M | A+B | 双方一致 |
| 35 | CSSGroupingRule 及子接口（Media/Supports/Layer/Container/Keyframes/FontFace/Import/Namespace/Page/Margin） | O §the-cssgroupingrule-interface 等；C3；css-cascade-5；css-conditional-5；css-animations-1 | **缺失或部分**：只有一个 CSSRule 类（`J/prelude_web.js:492-506`），CSSStyleRule 和 CSSMediaRule 都是它的别名（`:540`）；只有 type 4/12 能读一次性生成的 cssRules（`:505`）；没有 conditionText、name、findRule，也没有子规则的 insert/delete | `css_grouping_rule.cc:342`；`css_layer_block_rule.cc:12`；`css_container_rule.cc:16`；`css_keyframes_rule.cc:101`（BSD，据 A） | 中 | L | A+B | 部分成立（A 多行高 / B 低，裁为中：polyfill 和动画库会遍历这些接口） |
| 36 | origin-clean 与跨源 `cssRules` | O §the-cssstylesheet-interface（origin-clean flag） | **缺失**：跨源 link 的规则照样暴露（`J/prelude_web.js:558`、`:516`）。这是安全/隐私偏差 | `css_style_sheet.cc:434`、`:585`（LGPL，据 A/B） | 中 | M | A+B | 部分成立（A 高 / B 低，按安全风险裁为中） |
| 37 | link 的 `load` 事件时机 | HTML link 处理模型（未打开） | **有偏差**：`load` 在 `then` 回调里同步派发（`J/prelude_web.js:598-603`），早于 collect 的 microtask 和 PostJob，所以 onload 里测量拿到的是旧 CSS | 未核实 | 中 | S | B | 已复核确认 |
| 38 | getBoundingClientRect | V §extension-to-the-element-interface | **部分**：有 widget 的元素取变换后的边界框，这是正确的（`J/dom.go:446-449`）；折叠进 InlineBox 的 inline 元素只变换左上角点，宽高保持未变换值（`J/dom.go:463-469`）；返回普通对象，不是 DOMRect（`J/dom.go:528-537`） | `B/dom/element.cc:3571`（LGPL，据 A） | 中 | S | A+B | 部分成立（两份报告各对一半，见 §3 D3） |
| 39 | offsetWidth/offsetHeight 应忽略 transform | V §extensions-to-the-htmlelement-interface | **有偏差**：取的是变换后的 rect（`J/bind_element.go:299-300`） | `B/dom/element.cc:2524`（LGPL，据 A/B） | 中 | S | A+B | 双方一致 |
| 40 | elementFromPoint 前刷新布局 | V §extensions-to-the-document-interface | **部分**：不刷新样式和布局（据 A/B，`J/prelude.go:103-114`，未重开）；JS 侧直接转发（`J/prelude_web.js:948`） | `B/dom/tree_scope.cc:238`（BSD，`UpdateStyleAndLayout(kHitTest)`） | 中 | S | A+B | 双方一致 |
| 41 | `CSS.escape()` | O §the-css.escape()-method → serialize an identifier | **有偏差**：只用正则在非 ident 字符前加 `\`（`J/prelude.js:159`），开头的数字、`-` 后的数字和 NUL 都没有处理。内部的 getElementById 转发也用它拼选择器（`J/prelude_web.js:100`；`J/prelude.js:181`），id 以数字开头时会生成 `#1x` | `B/css/dom_window_css.cc:80-84`（BSD） | 中 | S | A+B | 双方一致（A 高 / B 中，取中） |
| 42 | elementsFromPoint | V §extensions-to-the-document-interface | **有偏差**：返回命中元素的祖先链（`J/prelude_web.js:949`），看不到被遮挡的兄弟元素 | `tree_scope.cc:402`、`:428`（BSD，据 A/B） | 中 | M | A+B | 双方一致 |
| 43 | scrollWidth/scrollHeight | V §extension-to-the-element-interface | **部分**：从 border box 出发，取所有子孙 widget 的最大右/下边界（`J/dom.go:491-507`），没有形成规范定义的 scrolling area | `B/dom/element.cc:2973-2977`（LGPL，先刷新布局） | 中 | M | A+B | 双方一致 |
| 44 | IntersectionObserver | intersection-observer（规范未打开）；HTML update the rendering | **部分**：跟随帧做检查，最多 50ms 一次（`J/prelude.js:82-99`）；rootMargin 的百分比一律按根宽度算（`J/prelude.js:124`）；不考虑祖先 overflow 裁剪 | `intersection_observer_controller.cc:90`（BSD，据 A） | 中 | M | A+B | 部分成立（A 高 / B 低到中，裁为中） |
| 45 | DOMParser 的 HTML 解析 | HTML §“The DOMParser interface” | **有偏差**：用正则拆 head 和 body，再走 innerHTML（`J/prelude.js:324-340`），`<html>`、`<body>` 上的属性丢失；之前“返回 live document”的问题已经修复（`J/prelude.js:310-313`） | `xml/dom_parser.cc:37-45`（LGPL，据 A/B） | 中 | M | A+B | 双方一致 |
| 46 | DOMParser 的 MIME 与 XML | 同上 | **有偏差**：非 text/html 的类型都放进 div 走 HTML innerHTML（`J/prelude.js:315-322`），没有 XML parser，没有 parsererror，不支持的 type 也不抛 TypeError | 同上 | 中 | L | A+B | 双方一致 |
| 47 | template.content 的惰性 owner | HTML §“The template element” | **部分**：fragment 由 live 引擎的 `NewEl("#fragment")` 创建（`J/domclasses.go:286-299`），因此同样被登记为 root（`Q/htmlcss/el.go:466`） | `html_template_element.cc:72`（BSD，据 A） | 中 | L | A+B | 部分成立（A 高 / B 低，裁为中） |
| 48 | caretPositionFromPoint / caretRangeFromPoint | V §caretPositionFromPoint | **缺失**：caretRangeFromPoint 恒为 null（`J/prelude_web.js:950`），也没有 caretPositionFromPoint | `document.cc:2111`（LGPL，据 A/B） | 中 | L | A+B | 双方一致 |
| 49 | Range.getBoundingClientRect / getClientRects | V §extensions-to-the-range-interface | **有偏差**：取起点容器元素的整个盒（据 B，prelude_web.js:1039-1040） | 未打开 | 中 | M | B | 未复核 |
| 50 | 动画/过渡中的 computed 值与 `el.animate` | O §resolved-values；css-animations | **部分**：`el.animate` 立即结束，且不应用终态（`J/prelude_web.js:827-845`）；CSS 动画是否合成进 computed style 未核实 | 未打开 | 中 | L | B | 部分成立（animate 部分已确认） |
| 51 | `cssText` 的解析与规范化 | O §the-cssstyledeclaration-interface | **有偏差**：getter 原样返回 attribute，setter 原样写入（`J/bind_element.go:555-557`、`:586-588`） | `abstract_property_set_css_style_declaration.cc:53`（LGPL，据 A） | 低 | S | A+B | 部分成立（A 高 / B 低，裁为低） |
| 52 | element.style 的 SameObject，以及 length/item/下标 | O §the-elementcssinlinestyle-mixin | **有偏差**：每次 getter 都 `NewDynamicObject`（`J/bind_element.go:283`）；length 可用，item 和 `style[0]` 返回 `""`（`J/bind_element.go:577-582`） | `B/dom/element.cc:12873`（LGPL，据 A/B） | 低 | S | A+B | 双方一致 |
| 53 | getComputedStyle 的参数类型、只读异常、断开连接的元素 | O §extensions-to-the-window-interface | **有偏差**：非 Element 参数返回空对象（`J/window.go:375-378`）；`Set` 返回 false（`:598`），没有 NoModificationAllowedError；`ComputedStyleForState` 对没有 node 的元素返回 `lastCS`（`Q/htmlcss/extend.go:224-226`），也没有 connected 检查 | `css_computed_style_declaration.cc:407`（LGPL，据 A/B） | 低 | S | A+B | 部分成立（A 高 / B 低，裁为低） |
| 54 | 其他 color-like 属性（outline/caret/text-decoration-color/box-shadow） | O §resolved-values | **部分**：color、background-color 和四个物理 border color 有专门路径（`J/window.go:479-490`），其余走 raw | `computed_style_utils.cc:204`（BSD，据 A） | 低 | S | A+B | 双方一致 |
| 55 | `visibility` 序列化 | O §resolved-values | **部分**：只区分 hidden 和 visible，没有 collapse（`J/window.go:474-478`） | — | 低 | S | A | 已复核确认 |
| 56 | sheet 的 disabled | O §the-stylesheet-interface | **部分**：属性 setter 可用但异步生效（`J/prelude_web.js:513-514`、`:565`）；`sheetOf` 不读节点上的 `disabled` 内容属性（`:552-561`） | `css_style_sheet.cc:344`（LGPL，据 A/B） | 低 | S | A+B | 部分成立（A 高 / B 低，裁为低） |
| 57 | clientTop/clientLeft | V §extension-to-the-element-interface | **缺失**：恒为 0（`J/prelude_web.js:815-816`） | `element.cc:2555`（LGPL，据 A/B） | 低 | S | A+B | 部分成立（A 高 / B 低，裁为低） |
| 58 | 合成 `<style>` 对 DOM 可见；`<style media=print>` 被删除 | DOM 一致性；O §style-sheet association | **有偏差**：开启脚本时，在每个 stylesheet link 前插入真实的 `<style data-qb-stylesheet>`（`QB/internal/doc/prepare.go:283-290`）；media 不匹配的 `<style>` 直接 `RemoveChild`（`:313-314`） | 无对应（Blink 由 LinkStyle 持有 sheet） | 低 | M | B | 已复核确认 |
| 59 | constructable sheet、replace/replaceSync、adoptedStyleSheets 的校验与 media | O §the-cssstylesheet-interface、§extensions-to-the-document-or-shadow-root-interface | **部分**：构造、replaceSync 和 adopted Proxy 都可用（`J/prelude_web.js:508-535`、`:574-578`）；没有 constructed 标志、baseURL 和 NotAllowedError；@import 不剔除；adopted sheet 的 media 被忽略（`:608`）。Lit 等常用路径能工作 | `css_style_sheet.cc:191`、`:556`；`tree_scope.cc:486`（据 A） | 低 | M | A+B | 部分成立（A 高 / B 低，裁为低） |
| 60 | MediaList 与 CSSRule.type 常量 | O §the-medialist-interface、§the-cssrule-interface | **有偏差**：media 是普通对象 `{mediaText,length:0}`（`J/prelude_web.js:512`、`:496`）；type 按前缀猜，@layer、@container、@page 都被判为 1（`:494`）；常量表不全（`:507`） | `media_list.cc:177`（LGPL，据 A） | 低 | M | A+B | 部分成立（A 高 / B 低，裁为低） |
| 61 | window 滚动的 behavior 与 clamp 时机 | V §scrolling | **部分**：忽略 behavior（据 A/B，`J/window.go:53-83`，未重开）；host 用现有指标直接滚动（`QB/internal/browser/scripting.go:99-102`），内容增长后是否先布局未核实 | `local_dom_window.cc:2070`（BSD，据 A） | 低 | M | A+B | 部分成立（A 高 / B 低，裁为低；clamp 风险未复核） |
| 62 | innerWidth/innerHeight 与 devicePixelRatio | V §extensions-to-the-window-interface | **部分**：frame host 读 `view.Bounds()`，为 0 时回落到 render 尺寸（`QB/internal/browser/iframe.go:1021-1027`）；media 的 DPR 是进程级全局量（`Q/htmlcss/media.go:15-17`） | `local_dom_window.cc:1805`、`:1966`（BSD，据 A/B） | 低 | M | A+B | 部分成立（A 高 / B 低，裁为低） |
| 63 | computed shorthand 序列化、`CSS.registerProperty`、visualViewport、checkVisibility、matchMedia 按逗号切分 | O §serializing-css-values；Houdini（本地无规范）；V §visualviewport | **缺失或部分**：raw 中有该名称才有值；`registerProperty` 是空函数（`J/prelude_web.js:1072`）；checkVisibility 只看矩形和 visibility/display（`:651-656`）；visualViewport 与 matchMedia 切分据 B（未重开） | `property_registration.cc:181`（BSD，据 A/B） | 低 | M | A+B | 部分复核 |
| 64 | CSS Typed OM（只记录） | css-typed-om（本地无规范） | **缺失**：主动删除了 `computedStyleMap`（`J/prelude_web.js:661-663`） | `cssom/computed_style_property_map.cc`（BSD，据 A） | 低 | L | A+B | 双方一致 |

附注：A 把 fragment 里 script 的惰性记为“高、部分已实现”。核对后已实现（`J/dynamic_scripts.go:15-31` 标记为 started），不构成差距，见 §7。

---

## 3. 分歧裁决

| # | 议题 | A 的说法 | B 的说法 | 代码显示 | 裁决 |
|---|---|---|---|---|---|
| D1 | element.style ↔ style attribute 同步 | 部分，高：缺少 canonical block | 完整：两者本就是同一个字符串 | getter 读 attribute，setter 经 `setAttr` 写回（`J/bind_element.go:534-541`） | 同步本身完整（B 对）。A 指出的问题已分别并入第 15、29、30、51 行 |
| D2 | insertRule 的校验内容 | 包含 `{` 或以若干 at-rule 开头 | 只检查 `{` | `J/prelude_web.js:522` 还接受不带 `{` 的 `@import/@charset/@namespace/@layer` | A 正确 |
| D3 | getBoundingClientRect | 部分；inline 只变换左上角点 | 变换后的边界框，“正确” | widget 路径用 `InteractionBoundsOf`（`J/dom.go:449`）；折叠 inline 路径只换算点、不缩放宽高（`:463-469`） | 两者各对一半；裁为中 |
| D4 | 白名单规模 | 有限 map | “23 个属性” | `J/window.go:547-557` 共 38 项 | B 的数字不对 |
| D5 | scrollIntoView 严重度 | 高：底层要求已布局，绑定不刷新 | 低：只是忽略选项 | `J/bind_element.go:310-312` 不刷新；`Q/htmlcss/scroll_into_view.go:31-32` 写明“未布局的元素保持不动” | 高（A 对） |
| D6 | 断开连接的元素 | 高 | 低 | `Q/htmlcss/extend.go:224-226` 返回 `lastCS` | 偏差成立，影响低 |
| D7 | setProperty 校验 | 高 | 低 | `J/bind_element.go:543-550` 无校验 | 中：会破坏“赋值后读回”的特性探测 |
| D8 | camelCase、webkit 与 `Has` | 高 | 低 | `J/dom.go:579-597`；`J/bind_element.go:593` | 中 |
| D9 | cssText | 高 | 低 | `J/bind_element.go:555-557`、`:586-588` | 低：依赖规范化文本的脚本很少 |
| D10 | sheet disabled | 高 | 低 | 属性能用但异步（`J/prelude_web.js:513-514`），不读初始 `disabled` 属性 | 低；异步部分归入第 8 行 |
| D11 | origin-clean | 高 | 低（不影响兼容） | 没有门禁（`J/prelude_web.js:516`） | 中：兼容影响小，但会把跨源样式表内容暴露给页面脚本 |
| D12 | constructable、replace、adopted | 多行，均为高 | 低 | 基本路径可用（`J/prelude_web.js:508-535`、`:574-578`） | 低 |
| D13 | CSSRule 子接口 | 各行均为高 | 低 | 单一类，按前缀猜 type（`J/prelude_web.js:492-540`） | 中 |
| D14 | clientTop/Left | 高 | 低 | 恒为 0（`J/prelude_web.js:815-816`） | 低 |
| D15 | window 滚动 | 高 | 低 | behavior 被忽略；clamp 与布局的先后未复核 | 低（clamp 风险标为未复核） |
| D16 | innerWidth/DPR | 高 | 低 | `QB/internal/browser/iframe.go:1021-1027`；`Q/htmlcss/media.go:15-17` | 低 |
| D17 | IntersectionObserver | 高 | 低到中 | `J/prelude.js:82-140` 基本可用，有 rootMargin 偏差 | 中 |
| D18 | template.content | 高 | 低 | `J/domclasses.go:290`，由 live 引擎创建并登记为 root | 中 |
| D19 | 分离文档的归属 | 高 | 中（结构问题 S7） | `J/prelude.js:169-191`；`Q/htmlcss/el.go:466`；`engine_live.go:1222-1233` | 高：ownerDocument 错误，同时有 restyle 开销 |
| D20 | line-height | 部分，显式 0 返回 normal（中） | 部分，低；继承情况未核实 | `Q/htmlcss/compute.go:1276-1280` 用 -1 表示显式 0；`J/window.go:523-528` 只认 >0；继承在 `compute.go:1028-1029` | A 的 bug 成立（中）；B 的未核实项已核实：会继承 |
| D21 | width/height 改动量 | M | S | 绑定只需把 `rectOf` 换成 box-sizing 感知的 used size；前提是 htmlcss 暴露 padding/border 数据 | S（前置条件是 §6 第 2 步的几何查询层） |
| D22 | WPT 文件数 | 计入资源、参考页和 expected（例如 cssom 389） | 排除 support/resources/reference/-ref（例如 cssom 302） | 本次按 B 的口径重数，结果与 B 一致 | 采用 B 的口径，见 §5 |

共裁决 **22** 处分歧。

---

## 4. 结构性问题

**S1. CSSOM 是字符串 shim，没有共享的、解析后的对象模型。**（A §3.2，B S1）规则是 `_rules: string[]`，cssRules 每次重新构造，rule.style 是快照（`J/prelude_web.js:492-516`）；inline style 是临时 map（`J/dom.go:541-558`）。Blink 的 wrapper 与级联共享同一份 `StyleSheetContents/StyleRule` 和 property set，wrapper 被缓存，修改后调用 `DidMutate`（`B/css/css_style_sheet.cc:253`，LGPL）。读和写都作用于级联实际使用的对象，所以不会出现两份文本互相漂移。重建方向：htmlcss 暴露按 owner 划分的 StyleSheet、Rule 和 DeclarationBlock 句柄，q-browser 只做 wrapper 和缓存。

**S2. 修改与读取之间没有统一的生命周期屏障。**（A §3.3，B S2）至少有三层待处理状态：JS 的 microtask（`J/prelude_web.js:614`）、Go 的 PostJob（`J/cssom.go:57-66`）、引擎的 dirty/reflow（`Q/htmlcss/engine_live.go:727-729`）。读取 API 只处理最后一层。Blink 在 `UpdateStyleAndLayoutTree` 里先执行 `EvaluateMediaQueryListIfNeeded` 和 `UpdateActiveStyle`（`B/dom/document.cc:2824-2832`，LGPL），所有读取都经由它进入。重建方向：把“待处理的样式表集合变更”变成 StyleEngine 内部的 dirty 状态，由 `FlushPendingStyles` 统一消化；不要靠执行任意 job 来模拟屏障。

**S3. 没有生产级的 resolved-value 层。**（A §3.1，B S3）数据有三个来源：类型化字段、raw map、JS 白名单（`J/window.go:463-557`；`Q/htmlcss/extend.go:164-175`）。htmlcss 测试里另有一套序列化器（据 B，`Q/htmlcss/dom_style_test.go:177-326`），和生产代码已经分叉。Blink 在每个 longhand 上实现 `CSSValueFromComputedStyleInternal(..., kResolvedValue)` 和 `IsLayoutDependent`（`B/css/properties/longhands/longhands_custom.cc:12711-12727`，BSD），由 declaration 决定只刷新样式还是连布局一起刷新（`B/css/css_computed_style_declaration.cc:313-335`，LGPL）。重建方向：在 htmlcss 实现由属性表驱动的 `ResolvedValue(prop)`；“0 表示未设置”的约定不能泄漏到 CSSOM（第 21 行就是这个约定直接造成的 bug）。

**S4. getComputedStyle 的读取不走缓存。**（B S4，A 刷新表）`Q/htmlcss/extend.go:223-264` 对每个属性都重跑整条祖先链的 cascade。Blink 读缓存的 ComputedStyle，只在 dirty 时更新（`B/css/css_computed_style_declaration.cc:309-335`）。重建方向：没有状态差异时直接用 `lastCS`；有 hover/focus 等状态时，按 (el, state, styleGen) 做缓存。

**S5. 一个几何原语承担了五种不同的几何。**（A §3.5，B S5）`rectOf()`（`J/dom.go:439-476`）同时被 CSS width/height、offset*、client*、getClientRects 和 ResizeObserver 使用；`scrollSize()`（`:491-507`）又在它的基础上扩展。Blink 在 LayoutBox 上分别提供 border box、padding box、client rect、OffsetPoint、scrollable area 和 ClientQuads（`B/dom/element.cc:2499-2503`、`:2546-2552`、`:2705-2709`、`:2973-2977`，LGPL）。重建方向：htmlcss 暴露未变换的盒尺寸、padding/client 盒、逐片段矩形（`InlineBox.SpanRects` 已有这份数据）、滚动偏移和 offsetParent；q-browser 只按各 API 的规范算法组合这些数据。

**S6. 分离文档挂在 live 引擎上。**（A §3.6，B S7）`NewEl` 把元素登记为 root（`Q/htmlcss/el.go:466`）；DOMParser、createHTMLDocument 和 template 都用 live 工厂创建节点（`J/prelude.js:169-191`；`J/domclasses.go:290`）。Blink 为这些场景创建独立的 Document，它没有 frame，也不做样式重算（`xml/dom_parser.cc:37`，LGPL，据 A/B）。重建方向：把文档身份、节点归属和解析上下文做成 DOM 层的正式数据；惰性文档不登记 root。同属这一类的还有：innerHTML 不带上下文（第 17 行）。

**S7. 样式表修改只能整表替换。**（A §3.4，B S1/S2 的后果）`J/cssom.go:97-106` → `Q/htmlcss/engine_live.go:242-248` → `Restyle()` 遍历所有 root。Blink 比较活动表之间的 RuleSet 差异，只对受影响的部分失效（`style_engine.cc:3214`，LGPL，据 A/B）。重建方向：复用 htmlcss 已有的 scoped dirty 能力，为规则增删提供专门的失效入口。

**S8. live 对象和观察器没有接入渲染生命周期。**（A §3.7，B S8）matchMedia 是快照，ResizeObserver 只回调一次，elementFromPoint 和 scrollIntoView 都不刷新。Blink 在 rendering update 里统一处理 MQL 求值、RO 的收集与派发、命中测试前的布局（`B/dom/tree_scope.cc:238`，BSD）。重建方向：在已有的 `__setGeometryHook` 帧钩子（`J/prelude.js:93-99`）上，统一对 MQL 求值并做 RO 的 gather/broadcast。

许可证约束：上面引用的 LGPL 文件只用于理解行为和设计边界，不逐行翻译成 MIT 代码。

---

## 5. WPT

本次按 B 的口径重数（排除 `support/`、`resources/`、`reference/` 和 `*-ref.*`，只数标记页面；testharness = 引用了 `testharness.js` 的页面）。A 的“全部文件”还计入了资源和 expected 文件，所以数字更大，不能当作测试数量。

| 目录（相对 `W/`） | 测试页面 | testharness | 其余（主要是 reftest） | 来源 |
|---|---:|---:|---:|---|
| `css/cssom` | 302 | 271 | 31 | 本次重数，与 B 一致 |
| `css/cssom-view` | 252 | 235 | 17 | 本次重数，与 B 一致 |
| `css/css-conditional/js` | 11 | 11 | 0 | 本次重数 |
| `resize-observer` | 38 | 34 | 4 | 本次重数，与 B 一致 |
| `domparsing` | 98 | 94 | 4 | 本次重数，与 B 一致 |
| `css/css-typed-om` | 368（B）/ 370（A 的标记页面数） | 352 | — | 未重数 |
| `css/css-properties-values-api` | 126（B）/ 129（A） | 112 | — | 未重数 |
| `intersection-observer` | 163（B）/ 185（A） | 158（B）/ 159（A） | — | 未重数，两份报告口径不同 |

现状：q-browser 里**没有** testharness 运行器（在 `QB/` 的 `.go` 文件中搜索 `testharness` 无命中）。htmlcss 的 layout golden 有 131 对 fixture（`Q/htmlcss/testdata/layout` 共 262 个文件），只比较 border rect；style golden 只有 2 个 fixture（`Q/htmlcss/testdata/style`：cascade、controls）。两者都不经过 q-browser 的 JS 绑定。

成本最低的入口，按顺序：
1. 先给 q-browser 写一个最小的 testharness runner：在现有 `newRT` 风格的测试运行时里加载 `testharness.js`，用 `add_completion_callback` 收集结果。这是后续所有 WPT 验收的前提。
2. 纯函数类：`css/cssom/escape.html`、`CSS-escape-numeric-id.html`；`css-conditional/js/CSS-supports-*.html`、`supports-conditionText.html`。
3. 声明块：`css/cssom/cssstyledeclaration-csstext-important.html`、`cssstyledeclaration-csstext-final-delimiter.html`、`cssom-setProperty-*`。
4. 样式表修改：`insertRule-syntax-error-01.html`、`adoptedstylesheets-modify-array-and-sheet.html`、`CSSStyleSheet-insertRule-computed.html`（同步读取）。
5. 简单几何：`cssom-view` 的 offsetParent*、scrollTop、client*、`cssom-getClientRects-002.html`、`scrollWidthHeight-negative-margin-001.html`。
6. 不宜放进第一批：依赖 iframe/document.write 的 `computed-style-002/003/004.html`，以及 reftest 形式的 `getClientRects-inline.html`。
7. layout golden 可以扩展录制格式（offset/client/scroll、`getClientRects()` 列表、指定 longhand 的 resolved value），用同一批 131 个 fixture 验证几何查询层。

验收规则：不允许在断言前加 `DrainJobsForTest()` 来绕过同步语义。

---

## 6. 合并后的重做顺序

把 A 的 9 步和 B 的 8 步合成一个顺序：先做独立的小修和测试基础设施，再做几何和同步屏障（这两项影响最大），然后是 resolved-value 层和声明块，最后是 rule tree、增量失效和分离文档。

| 步 | 内容 | 覆盖行 | 验收标准 |
|---|---|---|---|
| 0 | 搭建 q-browser 的 testharness runner；固定 131 对 layout golden 作为基线 | — | runner 能跑通 `escape.html`，并输出每个子测试的 pass/fail；golden 无新增差异 |
| 1 | 小修：`CSS.supports` 接入 htmlcss（先与 `@supports` 一致）；`CSS.escape` 按 serialize-an-identifier 实现；element.style 保留自定义属性大小写；`line-height:0` 返回 `0px`；getComputedStyle 加 length/item/getPropertyPriority 方法 | 1、21、22、24、41 | `escape.html`、`CSS-escape-numeric-id.html` 全过；`CSS-supports-L3.html` ≥90%；`CSS.supports('display','grid')` 为 true，`CSS.supports('-moz-appearance','none')` 为 false；补充大小写和零值的同步读取断言 |
| 2 | 几何查询层（S5）：htmlcss 暴露未变换的 border/padding/client 盒、逐片段矩形、ScrollOffset/SetScrollOffset 和 OffsetParent；q-browser 重新绑定 client*、offset*、scrollTop/Left、Element.scroll*、getClientRects、clientTop/Left，以及 width/height 的 used size | 2、3、4、5、10、11、38、39、43、57 | cssom-view 的 offsetParent*、scrollTop/Left、client*、`cssom-getClientRects-002.html`、`scrollWidthHeight-negative-margin-001.html` 通过；扩展 golden 录制后，131 个 fixture 的 offset/client 值与 Chrome 相差 ≤1px |
| 3 | 同步读取屏障（S2）：把样式表集合的修改变成引擎 dirty；所有读取 API（computed、几何、scrollIntoView、elementFromPoint、滚动）统一经过“style-clean → layout-clean”；link 的 load 推迟到 CSS 应用之后再派发 | 6、8、37、40 | `CSSStyleSheet-insertRule-computed.html`、`CSSGroupingRule-insertRule-computed.html`、`computed-style-001.html` 通过；新增“insert/delete/disabled/adopted/rule.style 修改后在同一调用栈读取”的用例，且不允许 DrainJobs；“追加元素后立即 scrollIntoView”能滚到位；干净的树上重复读取不增加 restyle/layout 次数 |
| 4 | resolved-value 层（S3、S4）：在 htmlcss 实现 `ResolvedValue(prop)`，按属性表覆盖所有 longhand，包括继承、初始值、规范化和 IsLayoutDependent；加 pseudoElt（`::before/::after`）；加 computed style 缓存 | 7、9、14、20、26、27、28、53、54、55 | dom_style 的 golden 改为测试生产代码，属性从 33 个扩到 60 个以上，0 差异；`cssstyledeclaration-custom-properties.html`、`resolved-border-width.html` 通过；`getComputedStyle-*` 的 testharness 子集先记录基线，再要求 ≥70%；1000 个元素 × 10 个属性的读取循环耗时下降 ≥10 倍（需新建基准） |
| 5 | 正式的 declaration block（S1 的一半）：htmlcss 提供声明块的解析和序列化，处理字符串、url() 和注释；inline style 与 rule.style 共用它；支持 priority、shorthand、校验和 SameObject | 15、16、23、25、29、30、51、52 | `cssstyledeclaration-csstext-*`、`cssom-setProperty-*` 子集通过；含 data URI 的内联背景在 setProperty 后保持不变；无效值不覆盖旧值 |
| 6 | rule tree 与 CSSOM wrapper（S1 的另一半）：活的 cssRules 和稳定的身份；insertRule 抛出 SyntaxError/HierarchyRequestError；selectorText setter；Grouping/Media/Supports/Layer/Container/Keyframes/FontFace/Import 子接口；origin-clean；constructed 标志与 MediaList；去掉对 DOM 可见的合成 `<style>` | 16、31-36、56、58、59、60 | `insertRule-syntax-error-01.html`、`adoptedstylesheets-modify-array-and-sheet.html`、`supports-conditionText.html` 通过；CSSStyleSheet*、StyleSheetList*、CSSRule 类用例 ≥80%；跨源 cssRules 抛 SecurityError |
| 7 | 规则级增量失效（S7） | 19 | 1000 次 insertRule（CSS-in-JS 模式）期间，全量 `SetCSS` 解析 0 次；此前所有 WPT 和 golden 保持通过 |
| 8 | 生命周期对象（S8）：MediaQueryList 实现为 EventTarget，在帧钩子里求值；ResizeObserver 按 gather/broadcast 深度循环实现并支持 box 选项；IntersectionObserver 修正 rootMargin 和裁剪；elementsFromPoint 改为列表式命中测试；caretPositionFromPoint | 12、13、42、44、48 | 固定一份 manifest：resize-observer testharness ≥70%，matchMedia/MediaQueryList 相关 8 个文件全过，`elementsFromPoint*.html` 通过，零 timeout；记录 resize→layout→observer→paint 的顺序 |
| 9 | 分离文档与上下文 fragment parser（S6）：DOMParser 和 createHTMLDocument 用惰性文档或惰性引擎（不登记 root）；innerHTML 按目标元素选择上下文；XML parser 和 parsererror；template 的 owner document | 17、18、45、46、47 | `tbody.innerHTML='<tr><td>x</td></tr>'` 的结构与 Chrome 一致；domparsing 的 DOMParser-* 21 个文件通过；解析 1MB HTML 后 `Restyle()` 遍历的 root 数不增加；`computed-style-002/003/004.html` 全过后，才能声明 iframe 场景已覆盖 |
| 10 | 只记录：registerProperty 和 Typed OM | 63、64 | 先补齐本地的 Houdini 规范源，再制定独立的 manifest |

---

## 7. 被否定或降级的结论

后续审计不要再按原样重报以下结论：

1. **B：“`cssInitialValues` 有 23 个属性”**。否定，`J/window.go:547-557` 实为 38 项。
2. **B：“insertRule 只检查文本里有没有 `{`”**。否定，还接受 `@import/@charset/@namespace/@layer` 开头的无 `{` 规则（`J/prelude_web.js:522`）。
3. **B：“getBoundingClientRect 取变换后的边界框，正确”**。部分成立：折叠 inline 元素在祖先有变换时宽高不对（`J/dom.go:463-469`）。
4. **A：“style attribute 双向同步只是部分实现”**。降级：同步本身是完整的，A 列的缺陷属于声明块的其他行（D1）。
5. **A：“fragment script 惰性，高”**。降级，不构成差距：已实现（`J/dynamic_scripts.go:15-31`）。
6. **A：“DOMParser 返回新文档，高/M”**。降级：旧 bug 已修复（`J/prelude.js:310-313`），剩下的问题见第 18、45、46 行。
7. **A 的以下严重度从高降为低**：getComputedStyle 断开连接/参数类型/只读异常（53）、cssText（51）、disabled（56）、clientTop/Left（57）、constructable/replace/adopted（59）、MediaList 与 type 常量（60）、window 滚动（61）、innerWidth/DPR（62）。
8. **A 的以下严重度从高降为中**：pseudoElt（26）、margin/inset（27、28）、computed 的 length/item（22）、setProperty 校验（29）、camelCase（25）、styleSheets（31）、cssRules 身份（32）、insertRule（33）、CSSRule 子接口（35）、origin-clean（36，按安全风险）、CSS.escape（41）、IntersectionObserver（44）、template（47）。
9. **B：“line-height 部分实现，影响低”**。升级为中：显式 0 被读成 `normal`（`Q/htmlcss/compute.go:1276-1280` 对 `J/window.go:523-528`）。B 未核实的“继承来的 line-height”已核实：会继承（`compute.go:1028-1029`）。
10. **B：“scrollIntoView 影响低”**。升级为高：绑定不刷新布局，对新元素无效（D5）。
11. **B：“分离文档影响中”**。升级为高（D19）。
12. **B 引用的 `prepare.go:308-311`（删除 `<style media=print>`）**。行号已漂移，实际在 `QB/internal/doc/prepare.go:313-314`。
13. **A 的 WPT“全部文件”数（cssom 389、cssom-view 331 等）**。这些不是测试数，计入了资源和 expected 文件；以 §5 的重数为准。
