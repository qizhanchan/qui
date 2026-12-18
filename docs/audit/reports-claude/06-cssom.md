# 模块 6 审计：CSSOM 与面向脚本的样式 API

审计范围：q-browser `internal/js`（getComputedStyle、element.style、document.styleSheets / CSSStyleSheet / CSSRule、CSS 命名空间、几何 / 滚动 API、matchMedia、观察者、DOMParser）以及它们依赖的 htmlcss 数据接口（`ComputedStyleForState`、`ComputedStyle.Property/Var`、`StyleEngine.SetCSS/FlushPendingStyles`）。
参照：csswg-drafts@804b7b0（cssom-1、cssom-view-1、css-conditional-3、resize-observer-1；本地**没有** css-typed-om / css-properties-values-api 目录）、whatwg-html@0e292f4 `source`、Chromium@24c111ff。

已运行的既有测试：`go test -run 'TestDynamicStyles|TestInitialStylesheet|TestPreparedStylesheet|TestComputed|TestDOMParser|TestScrollHeight|TestGetComputedStyleReflectsHover|TestIntersectionObserver' ./internal/js/`，全部通过。这些测试读宽度前都先调用 `rt.win.DrainJobsForTest()`（如 q-browser/internal/js/webapi_test.go:93-96），所以测不到下文 S2 说的“同步读取拿到旧值”问题。

---

## 1. 现状概述

### 1.1 getComputedStyle
- `window.getComputedStyle` 每次调用都返回一个新的 `sobek.DynamicObject`（q-browser/internal/js/window.go:374-380），第二个参数 `pseudoElt` 被完全忽略。
- 每读一个属性都会进入 `computedStyle.value`（window.go:449-543），步骤如下：
  1. `FlushPendingStyles()`（window.go:453）；
  2. `el.ComputedStyleForState(hover, focus)`。这个函数（qui/htmlcss/extend.go:223-263）**每次**都为该元素及其整条继承祖先链重跑一遍 `mergedDeclsRest` 和 `interpret`，没有任何缓存；
  3. 按属性名分派：
     - 少数属性走类型化字段：opacity、display、visibility、color、background-color、border-*-color、font-size、position、text-decoration-line、margin-*、padding-*、line-height、font-family（window.go:463-536）；
     - width/height 改走布局几何 `rectOf`（window.go:493-496）；
     - 其余属性一律返回 `cs.Property(name)`，也就是 `raw` 声明映射（extend.go:164-175）。`raw` 是本元素级联合并之后、var() 替换之后的**声明值字符串**（compute.go:333-335、compute.go:1212），只展开了 font/flex/flex-flow/inset/grid 这几个简写（shorthand.go:13-48）；
     - 找不到时查 23 个属性的 `cssInitialValues` 白名单（window.go:547-557），不在白名单里就返回 `""`。
  4. `raw` 不包含**继承**来的内建属性。`propertyDefs` 默认是空表（extend.go:75），只服务 `RegisterProperty` 注册的属性。q-browser 自己的文档已承认这一点：q-browser/docs/debugging.md:72。
- `Keys()` 返回 nil，`Has()` 恒为 true（window.go:598-601）。结果是 `length`、`item()`、`cssText`、`getPropertyPriority` 都会被当作 CSS 属性名去查，得到 `""`。
- htmlcss 的测试代码里另有一套更正确的 resolved value 序列化器（qui/htmlcss/dom_style_test.go:177-326，例如 `font-weight` 走 `cs.FontWeight`），它和 q-browser 的生产序列化器已经分叉。

### 1.2 element.style（CSSStyleDeclaration）
- `styleDecl` 也是一个 DynamicObject，每次读 `el.style` 都新建一个（q-browser/internal/js/bind_element.go:283-284）。它没有自己的声明块：
  - 每次读写都把 `style` 属性字符串用 `strings.Split(s, ";")` 切开再拼回去（q-browser/internal/js/dom.go:541-578）；
  - 属性名一律转小写，包括自定义属性（bind_element.go:560、566、571）；
  - `!important` 被剥掉，`priority` 参数被忽略（bind_element.go:548、560）；
  - 不校验值，不处理简写和长写之间的映射；
  - `Has` 恒为 true（bind_element.go:593）。

### 1.3 样式表 CSSOM
- 整套都是 prelude_web.js 里的 JS 文本 shim（q-browser/internal/js/prelude_web.js:489-622）：
  - `CSSStyleSheet._rules` 是一组规则**字符串**，由 Go 的 `splitCSSRules` 按顶层 `;` / `}` 切出（q-browser/internal/js/cssom.go:148-190）；
  - `CSSRule` 只有一个类，按文本前缀猜 `type`（prelude_web.js:492-506）；`CSSStyleRule` 和 `CSSMediaRule` 都是同一个类的别名（prelude_web.js:540）；
  - 每次读 `cssRules` 都重新 `map` 出一批新对象（prelude_web.js:516）。
- 任何变更（insertRule、改 `<style>` 文本、增删 `<link>`、disabled、adoptedStyleSheets）都走同一条链：
  1. `schedule()` 排一个 microtask（prelude_web.js:614）；
  2. `collect()` 把整份文档的 `<style>`/`<link>`/adopted 文本拼成一个大字符串（prelude_web.js:581-613）；
  3. `__setDynamicCSS` 把 `rt.applyDynamicCSS` **PostJob** 到下一个任务（cssom.go:57-68）；
  4. `eng.SetCSS(base+dyn)` 全量重解析整份 CSS，再 `Restyle()` 全量重算所有 root（qui/htmlcss/engine_live.go:242-248、1215-1240）。
- 外部 `<link>` 在 prepare 阶段被内联成合成元素 `<style data-qb-stylesheet>`，插在 link 前面（q-browser/internal/doc/prepare.go:276-292）。

### 1.4 CSS 命名空间
`g.CSS = { supports() { return false; }, escape(...) }`（q-browser/internal/js/prelude.js:159）：`CSS.supports` **恒为 false**。`CSS.registerProperty` 是空函数（prelude_web.js:1072）。

### 1.5 几何
- 所有几何 API 都建在同一个原语 `rectOf` 上：先 `FlushPendingStyles + win.FlushLayout`，再取 `InteractionBoundsOf`，即**变换之后**的边界框，坐标换算到视口（dom.go:439-475）。
- offsetWidth、clientWidth 都等于这个矩形的宽（bind_element.go:299-304）。
- offsetLeft 等于视口 x 加页面滚动（bind_element.go:301-302）。
- offsetParent 等于父元素（bind_element.go:307）。
- `scrollTop/scrollLeft` 恒为 0，setter 是空操作（bind_element.go:308-309）。
- clientTop/Left 恒为 0（prelude_web.js:815-816）。
- `Element.scrollTo/scrollBy` 只对 html/body 转发给 window（prelude_web.js:647-649）。

### 1.6 matchMedia
返回普通对象，`matches` 是创建那一刻的快照，监听方法全是 no-op（window.go:381-393）。

### 1.7 观察者
- IntersectionObserver：跟随帧绘制钩子做检查（prelude.js:77-142），基本可用。
- ResizeObserver：只在 observe 后用 `setTimeout(0)` 回调一次，unobserve/disconnect 是空操作（prelude.js:143-155）。

### 1.8 DOMParser / createHTMLDocument
- createHTMLDocument 是 JS 拼出来的伪 document，元素用**活文档**的 `createElement` 创建（prelude.js:169-193）。
- DOMParser 用正则切出 head/body 后走 innerHTML（prelude.js:310-341）。
- 这些元素都由活文档的 `StyleEngine.NewEl` 创建。构造时调用 `engine.register(e)`（qui/htmlcss/el.go:466），把元素登记为 restyle root；`Restyle()` 会遍历全部 root（engine_live.go:1222-1233）。

### 1.9 刷新语义对照

| API | Blink | q-browser |
|---|---|---|
| getComputedStyle 非布局属性 | UpdateStyleAndLayoutTreeForElement（css_computed_style_declaration.cc:261-311，LGPL）。其中包含 UpdateActiveStyle（document.cc:2832）和 EvaluateMediaQueryList（document.cc:2825，LGPL） | 只调 `FlushPendingStyles`。**尚在 microtask/PostJob 里的样式表变更不会被刷新**（见 S2） |
| getComputedStyle 布局相关属性（width/height/margin/top…） | `IsLayoutDependent` 为真时调 UpdateStyleAndLayoutForNode（css_computed_style_declaration.cc:313-335） | width/height 走 rectOf 做全量布局；margin/padding/top 不刷布局，直接回声明值或 0 |
| getBoundingClientRect / offset* / client* / scroll* | UpdateStyleAndLayoutForNode（element.cc:2500-2552、2678-2720、2815-2850、2970-2994、3598-3602，LGPL） | rectOf 全量刷新；scrollTop/Left **不读任何东西** |
| elementFromPoint | UpdateStyleAndLayout(kHitTest)（tree_scope.cc:238，BSD） | `__elementFromPoint` 不刷新，直接调用 `win.WidgetAt`（q-browser/internal/js/prelude.go:103-114、events.go:351-372） |
| matchMedia().matches | 每次访问都重新求值（media_query_list.cc:110-122，LGPL） | 创建时的快照 |

---

## 2. 差距表

影响等级是按常见站点和库的典型用法估计的。表中提到的库内部行为（jQuery、Swiper、虚拟列表等）**没有在本地打开源码核实**，见第 6 节。

### 2.1 getComputedStyle 与 resolved value

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| pseudoElt 参数（`::before`、`:after` 等） | cssom-1 § Extensions to the Window Interface（Overview.bs:3373-3395） | **缺失**：第二个参数被忽略，返回元素本身的样式（window.go:374-380） | css_computed_style_declaration.cc:127（ParsePseudoElement）、214（GetStyledPseudoElement）LGPL | 中（用 `body::before{content}` 做断点探测、读图标字体等） | M |
| 未设置的长写返回初始值 | cssom-1 § Resolved Values（Overview.bs:3525 起）、§ getComputedStyle 第 5 步“all longhand properties” | **有偏差**：只有 23 个属性在 `cssInitialValues` 白名单里（window.go:547-557），其余返回 `""`，例如 font-weight、background-image、border-*-style、align-items、justify-content、gap、vertical-align、direction、content、box-shadow、outline-*、user-select | 各 longhand 的 `CSSValueFromComputedStyleInternal` 从 ComputedStyle 生成（如 longhands_custom.cc:4982 FontWeight，BSD） | 高（脚本对返回值做 parseInt / 比较） | M |
| 继承属性 | cssom-1 § Resolved Values（“Any other property → computed value”） | **缺失**：`raw` 只含本元素的声明（compute.go:1212），继承来的 text-align、font-weight、font-style、white-space、cursor、letter-spacing、direction 等返回白名单初始值或 `""`（window.go:537-542；q-browser/docs/debugging.md:72 已记录） | 同上：从继承后的 ComputedStyle 读 | 高 | M（htmlcss 已有类型化字段） |
| 计算值规范化（关键字转数值、长度转 px、颜色转 rgb） | cssom-1 § Resolved Values，各属性的 “Computed value” 行 | **有偏差**：返回的是声明值字符串，例如 `font-weight: bold` 返回 `"bold"` 而不是 `"700"`，`border-top-width: thin` 不转 px，`em/%` 不解析；rem 和 currentColor 有局部处理（compute.go:1195-1211） | longhands_custom.cc:4982（FontWeight）、computed_style_utils.cc:143（ZoomAdjustedPixelValueForLength）BSD | 中 | L（需要逐属性的序列化器） |
| width/height 是 used content-box 尺寸 | cssom-1 § Resolved Values（block-size/height/width 组） | **有偏差**：取 rectOf 的**边框盒**，而且是**变换后的边界框**（window.go:493-496 → dom.go:449）。content-box 元素会把 padding+border 算进去；`transform: scale/rotate` 也会改变返回值 | computed_style_utils.cc:2402-2433（UsedBoxSize 按 box-sizing 取 border box 或 padding box 减 computed padding）、longhands_custom.cc:12711-12727（Width::IsLayoutDependent / CSSValueFromComputedStyleInternal）BSD | 高（滑块、轮播常用 `parseFloat(cs.width)`） | S |
| display:none 或 contents 时 width/height 返回计算值 | 同上，“Otherwise the resolved value is the computed value” | **有偏差**：rectOf 得零矩形，返回 `"0px"`（规范应为 `auto` 或声明值） | longhands_custom.cc:12716-12727（无 layout_object 时回落到 style.Width()） | 低 | S |
| 非替换 inline 元素的 width/height | 同上，“applies to the element” | **有偏差**：返回首行片段并集的宽高（dom.go:452-474）；Blink 中 `IsLayoutDependent` 要求 IsBox，所以返回 `auto` | longhands_custom.cc:12711-12714 | 低 | S |
| margin-* / padding-* 使用 used value | cssom-1 § Resolved Values（margin/padding 组） | **有偏差**：取 `cs.Margin`/`cs.Padding`，由 `parseBox(m,…,fs)` 以 ref=0 解析（compute.go:1567、2335-2337），所以 `%` 和 `auto` 都得 `0px`；`margin:0 auto` 居中块返回 `0px`（Chrome 返回实际留白） | longhands_custom.cc:7068-7084（MarginLeft::IsLayoutDependent + `MarginOutsets()`）BSD | 中 | S |
| top/left/right/bottom（定位元素取 used 值） | cssom-1 § Resolved Values（bottom/left/... 组） | **有偏差**：返回声明字符串或白名单里的 `"auto"`（window.go:537-549）；`%`、`auto`、sticky 都不解析 | computed_style_utils.cc:771-860（ValueForPositionOffset，含 sticky 和 out-of-flow 片段的 UsedPositionInsets）BSD | 中 | M |
| line-height | cssom-1 § Resolved Values（line-height） | **部分**：normal、px、数字乘字号都处理了（window.go:521-528）；继承来的 line-height 取决于 cs.LineHeight 是否继承（未核实） | computed_style_utils.cc:1024-1033（ValueForLineHeight）BSD | 低 | S |
| 颜色类 used value（color、background、border、outline、caret、box-shadow） | cssom-1 § Resolved Values（第一组） | **部分**：color、background-color、border-*-color 已处理（window.go:479-490），alpha 用 `%.2g` 格式化（window.go:582）；outline-color、caret-color、box-shadow、text-decoration-color 走 raw，可能留下 `currentcolor` 以外的未规范化文本 | 对应各 longhand 的 Resolved phase（未逐一打开） | 低 | S |
| transform 解析成 matrix() | css-transforms（本地未打开，未核实）；Blink 行为 | **有偏差**：返回声明文本（如 `translateX(10px)`）。`WebKitCSSMatrix = DOMMatrix`，而 DOMMatrix 构造器不解析字符串，一律得单位矩阵（prelude_web.js:875-888） | longhands_custom.cc:10759-10767 → computed_style_utils.cc:3429（ResolvedTransform）BSD | 高（轮播或拖拽库用 matrix 字符串或 WebKitCSSMatrix 读当前平移量） | M |
| 简写属性（`margin`、`border`、`background`、`overflow`、`flex`…） | cssom-1 § getComputedStyle Issue #2529；§ Serializing CSS Values | **有偏差**：只有作者恰好写了这个简写时才能拿到 raw 文本，否则 `""`；`overflow` 落到白名单 `visible`，即使声明的是 overflow-x | style_property_serializer.cc:586（SerializeShorthand）LGPL | 低 | M |
| 自定义属性 `--x` | cssom-1 § getComputedStyle（“append all the custom properties”） | **部分**：`cs.Var` 已 trim（window.go:458-462）；@property 的 initial-value / inherits 是否进入 `customProps` 未核实；不可枚举 | ComputedStyleCSSValueMapping::GetVariables（css_computed_style_declaration.cc:255-258） | 中 | S |
| length / item() / 可枚举 / cssText | cssom-1 § The CSSStyleDeclaration Interface（Overview.bs:2672 起） | **缺失**：`Keys()` 为 nil，`length` 被当属性查得 `""`（window.go:585-601）；`item`、`getPropertyPriority`、`cssText` 也都被当属性名，调用时抛 TypeError | css_computed_style_declaration.cc:407-440（length/item）LGPL | 中（html2canvas、dom-to-image 一类工具按下标复制计算样式） | S |
| 只读语义 | cssom-1 § getComputedStyle（readonly flag）；setProperty 第 1 步 | **有偏差**：`Set` 返回 false，严格模式下抛 TypeError 而不是 NoModificationAllowedError（window.go:598） | css_computed_style_declaration.cc:532-541、589 LGPL | 低 | S |
| 非 Element 参数抛 TypeError | cssom-1 IDL（`Element elt`） | **有偏差**：返回一个全空对象（window.go:376-378） | IDL 绑定层负责（未打开） | 低 | S |
| 断开连接的元素 | cssom-1 § getComputedStyle 第 5 步（connected 才填 decls） | **有偏差**：返回 `lastCS`，可能是元素断开前的旧样式（extend.go:224-226） | css_computed_style_declaration.cc:407-410（不在活跃文档时 length 为 0） | 低 | S |
| 动画或过渡中的当前值 | cssom-1 § Resolved Values（computed value 含动画）；css-animations / transitions | **缺失**：`ComputedStyleForState` 重跑级联，不叠加动画（extend.go:262）；`el.animate` 立即结束且不应用效果（prelude_web.js:822-845） | （Blink 在 ComputedStyle 中合成动画，未打开具体行） | 中 | L |
| 读取性能（缓存） | —（实现质量） | **有偏差**：每读一个属性都对整条祖先链重跑级联（extend.go:231-263）；N 个元素 × M 个属性 × 深度 D 次 interpret | Blink 直接读缓存的 ComputedStyle，只在脏时更新（css_computed_style_declaration.cc:181-200） | 高（循环里读样式的页面会卡） | M |

### 2.2 element.style / CSSStyleDeclaration（声明块）

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 解析声明块（尊重字符串、url()、注释） | cssom-1 § CSS Declaration Blocks（Overview.bs:2465 起，parse a CSS declaration block） | **有偏差**：`strings.Split(s, ";")` 加 `IndexByte(':')`（dom.go:541-558）。`url("data:image/svg+xml;charset=utf8,…")` 会被切碎；之后对**任意**属性做一次 setProperty 都会把这些碎片写回 style 属性，原有背景被破坏 | Element::style() / MutableCSSPropertyValueSet（element.cc:12873），属性同步在 SynchronizeStyleAttributeInternal（element.cc:12862）LGPL | 中高（懒加载占位常用内联 data URI） | M |
| setProperty 的值校验 | cssom-1 § setProperty 第 5-6 步（Overview.bs:2804-2837） | **缺失**：任何文本都直接写进属性（bind_element.go:543-550）；带 `!important` 的值本应失败，这里被剥掉后照样应用 | abstract_property_set_css_style_declaration.cc:147-169（IsValidCSSPropertyID、ParseValue 失败即不改）LGPL | 低 | M |
| priority（`'important'`） | 同上第 4 步；getPropertyPriority | **缺失**：第三个参数被忽略，`!important` 被剥掉（bind_element.go:548、558-562）；没有 getPropertyPriority，调用会抛 TypeError | abstract_property_set_css_style_declaration.cc:100-115、159-167 LGPL | 中（常见写法 `setProperty('display','none','important')`，用来压过样式表里的 !important） | S |
| 自定义属性名区分大小写 | cssom-1 § setProperty 第 2 步（只有非自定义属性才转小写） | **有偏差**：setProperty、getPropertyValue、removeProperty 一律 `ToLower`，`--myVar` 变成 `--myvar`，与样式表里的 `var(--myVar)` 不再匹配（bind_element.go:560、566、571；dom.go:548） | abstract_property_set_css_style_declaration.cc:285-287（kVariable 分支） | 中 | S |
| 简写与长写的映射（设 `margin` 后读 `marginTop`，removeProperty 简写） | cssom-1 § setProperty 第 8 步；§ getPropertyValue（Overview.bs:2749 起）；§ removeProperty（2926 起） | **缺失**：按名字原样存取（bind_element.go:563-576） | style_property_serializer.cc:586；MutableCSSPropertyValueSet 展开简写 LGPL | 中 | M |
| camelCase、`webkit`/`Webkit` 前缀、dashed 属性访问 | cssom-1 § camel-cased / webkit-cased / dashed attribute（Overview.bs:2960-3020） | **部分**：`cssName` 处理了 `Webkit…` 和 `cssFloat`（dom.go:579-599），但小写 `webkitTransform` 被映射成 `webkit-transform` | css_style_declaration.cc:60-67、123-135 BSD | 低 | S |
| `in` 判断与命名属性查询 | WebIDL legacy platform object 语义；cssom-1 IDL 只暴露受支持的属性 | **有偏差**：`Has` 恒为 true（bind_element.go:593），`Get` 对任何键都返回字符串，所以 `el.style.toString`、`hasOwnProperty` 都是 `""` | css_style_declaration.cc:290-292（NamedPropertyQuery 只认合法属性） | 低 | S |
| cssText 序列化 | cssom-1 § cssText；§ Serializing CSS Values（Overview.bs:3105 起） | **有偏差**：getter 原样返回属性字符串，setter 原样写入，不丢弃无效声明（bind_element.go:555-557、586-588） | style_property_serializer.cc:371（AsText）LGPL | 低 | M |
| length / item() / 可枚举 | cssom-1 § CSSStyleDeclaration | **部分**：`length` 和 `Keys` 可用（bind_element.go:577-579、600-603），但下标 `style[0]` 和 `item(i)` 都返回 `""` | abstract_property_set_css_style_declaration.cc:43 | 低 | S |
| element.style 与 style 属性同步 | cssom-1 § update style attribute for（Overview.bs:2643）；§ ElementCSSInlineStyle（3335） | **完整**：两者本来就是同一个字符串。代价是每写一次就重新解析整个属性并重算样式 | element.cc:12862-12873、13004（InlineStyleChanged）LGPL | — | — |
| CSSStyleDeclaration 对象身份 | cssom-1 § ElementCSSInlineStyle（`[SameObject, PutForwards=cssText] style`） | **有偏差**：每次读都新建对象（bind_element.go:283），`el.style === el.style` 为 false | element.cc:12873 | 低 | S |

### 2.3 样式表、规则层次、集合

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| 变更后同步生效（插入或删除样式之后立刻读样式或几何） | cssom-1 § insertRule 修改 CSS rules；html “update the rendering”；Blink 在读取时 UpdateActiveStyle | **缺失**：insertRule、改 `<style>`、增删 `<link>` 都要等 microtask 加下一个 PostJob 才 `SetCSS`（prelude_web.js:614、cssom.go:57-68）。同一段脚本里随后调用 getComputedStyle 或 offsetHeight 拿到旧值，因为 `FlushPendingStyles` 不认识这类待处理变更（engine_live.go:727-737） | css_style_sheet.cc:253-283（DidMutate → SetNeedsActiveStyleUpdate）；document.cc:2832（UpdateActiveStyle 在 UpdateStyleAndLayoutTree 内）LGPL | 高 | M |
| 增量更新（只解析变动的表，按 RuleSet 差异做失效） | —（实现设计）；cssom-1 § CSS Style Sheets | **缺失**：每次变更都把整份文档的 CSS 重新拼接、全量 `parseCSSIn`，再对所有 root 全量 `Restyle`（cssom.go:97-110、engine_live.go:242-248、1215-1240）；CSS-in-JS 每批 insertRule 都触发一次 | style_engine.cc:430、2934、3214（SetNeedsActiveStyleUpdate / InvalidateForRuleSetChanges / ApplyRuleSetChanges）LGPL；active_style_sheets.cc:75（CompareActiveStyleSheets）BSD | 高（性能） | L |
| insertRule 校验与异常 | cssom-1 § insertRule（Overview.bs:1125）；§ insert a CSS rule（2006） | **有偏差**：只检查文本里有没有 `{`（prelude_web.js:522）；无效选择器、一次插入多条规则都被接受；HierarchyRequestError 没有实现（例如在样式规则之后插入 @import） | css_style_sheet.cc:431-488（ParseRule 失败抛 SyntaxError，WrapperInsertRule 失败抛 HierarchyRequestError，构造表禁止 @import）LGPL | 中（部分库靠 try/catch insertRule 来跳过不支持的选择器） | M |
| deleteRule、addRule、removeRule、rules | cssom-1 § CSSStyleSheet、§ Deprecated members（Overview.bs:1192） | **部分**：已实现（prelude_web.js:527-532） | css_style_sheet.cc:490 起 | 低 | — |
| cssRules 是活的 CSSRuleList，规则对象身份稳定 | cssom-1 § CSSRuleList（Overview.bs:2058）；§ CSSStyleSheet `[SameObject] cssRules` | **有偏差**：每次读都重新 map 出新数组和新对象（prelude_web.js:516），`cssRules[0] === cssRules[0]` 为 false；`for (i < s.cssRules.length) s.cssRules[i]` 是 O(n²) 次分配；没有 `item()` | css_style_sheet.cc:396-411（child_rule_cssom_wrappers_ 缓存）、585-595（rule_list_cssom_wrapper_）LGPL | 中 | M |
| CSSRule.type 与常量 | cssom-1 § CSSRule（Overview.bs:2084） | **有偏差**：按前缀猜（prelude_web.js:494）；@page、@layer、@container、@namespace、@counter-style 都被判成 1；缺 SUPPORTS_RULE、NAMESPACE_RULE 等常量（prelude_web.js:507） | 各 CSSxxxRule 子类的 type()（未逐个打开） | 低 | S |
| CSSStyleRule（selectorText 可写，style 是活声明） | cssom-1 § CSSStyleRule（Overview.bs:2205） | **有偏差**：`style` 是一次性的普通对象快照（`;` 切分，同样破坏 data URI，prelude_web.js:497-504），写入无效；selectorText 只读；注释会被当成选择器前缀（splitCSSRules 把前导注释包进规则文本，cssom.go:152-156、171-176） | css_style_rule.cc:68（style()）、93（setSelectorText）LGPL | 中（JSS 类库改 `rule.style`） | M |
| CSSGroupingRule（CSSMediaRule、CSSSupportsRule、CSSLayerBlockRule、CSSContainerRule 的 cssRules、insertRule、deleteRule） | cssom-1 § CSSGroupingRule（2296）、CSSMediaRule（2324）；css-conditional-3 § CSSConditionRule（Overview.bs:752）、CSSSupportsRule（838） | **部分或缺失**：只有 @media 和 @supports 能读 cssRules（一次性切分，prelude_web.js:505），没有 insertRule、deleteRule、conditionText；@layer、@container 返回 undefined | （未打开 css_grouping_rule.cc） | 低 | M |
| CSSImportRule、CSSFontFaceRule、CSSKeyframesRule（findRule/appendRule）、CSSPageRule、CSSNamespaceRule、CSSLayerStatementRule、CSSPropertyRule | cssom-1 § CSSImportRule（2255）、CSSPageRule（2330）、CSSNamespaceRule（2424）；css-animations（未打开） | **缺失**：都只是 CSSRule 加一个 type 号，没有专有成员 | （未打开） | 低 | M |
| 选择器、值、规则的序列化 | cssom-1 § Serializing Selectors（684）、§ Serializing CSS Values（3105） | **缺失**：cssText 和 selectorText 是源文本原样 | style_property_serializer.cc:371 LGPL | 低 | L |
| document.styleSheets（StyleSheetList） | cssom-1 § StyleSheetList（1426）、§ DocumentOrShadowRoot（1454） | **部分**：按 `querySelectorAll('style, link')` 文档顺序（prelude_web.js:566-574），每次返回新数组。偏差：prepare 插入的合成 `<style data-qb-stylesheet>` 和真实 `<link>` 各算一张表（prepare.go:281-286），重复计数；`<link rel="alternate stylesheet">` 不在列表里；尚未加载的 link 也在列表里；没有 ShadowRoot.styleSheets | style_engine 维护的活跃表集合（style_engine.cc:663 UpdateActiveStyleSheets）LGPL | 中 | S |
| 合成 `<style>` 节点对 DOM 可见 | html “link type stylesheet”（未打开）；DOM 一致性 | **有偏差**：开启脚本时 prepare 在每个 stylesheet `<link>` 前插入真实的 `<style data-qb-stylesheet>` 元素（prepare.go:276-292），`head.children`、`querySelectorAll('style')` 都能看见它 | 无对应：Blink 用 LinkStyle 持有 CSSStyleSheet，不改 DOM | 低到中 | M |
| `<style media=print>` 被删出 DOM | cssom-1 § LinkStyle / Style Sheet Association（1482、1534） | **有偏差**：`mediaApplies` 为假时 `RemoveChild`（prepare.go:308-311） | — | 低 | S |
| disabled（StyleSheet.disabled、`<link disabled>` 属性） | cssom-1 § StyleSheet（1039） | **部分**：sheet.disabled 和 link.disabled 属性可用（prelude_web.js:513-514、565）；HTML 的 `disabled` 内容属性在初始解析时不生效 | css_style_sheet.cc:344-350 LGPL | 低 | S |
| 跨源表 cssRules 抛 SecurityError | cssom-1 § CSSStyleSheet（origin-clean flag） | **缺失**：跨源 link 的规则照样暴露 | css_style_sheet.cc:423-437、585-589（CanAccessRules）LGPL | 低（这是安全或隐私差异，不影响兼容） | S |
| link 的 load 事件时机 | html § link 处理模型（未打开） | **有偏差**：`load` 在 then 回调里同步派发，早于 collect 的 microtask 和 PostJob，onload 里测量拿到的是旧 CSS（prelude_web.js:597-604） | （未打开 html_link_element / link_style.cc） | 中 | S |
| 可构造样式表（constructor、replace、replaceSync、构造表禁止 @import） | cssom-1 § CSSStyleSheet constructor、replaceSync（Overview.bs:1180） | **部分**：已实现（prelude_web.js:509-535）；`replace()` 同步 resolve；@import 不剔除也不报错；构造器的 baseURL 选项缺失 | css_style_sheet.cc:556-583（replace/replaceSync）、465-469 LGPL | 低 | S |
| adoptedStyleSheets（document 和 ShadowRoot，级联顺序在文档表之后） | cssom-1 § DocumentOrShadowRoot（1454） | **部分**：用 Proxy 数组触发重收集（prelude_web.js:575-578），顺序正确；没有校验非 CSSStyleSheet 或非构造表时抛 NotAllowedError | （未打开 tree_scope adoptedStyleSheets 相关） | 低 | S |

### 2.4 CSS 命名空间

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| `CSS.supports(prop, value)` 和 `CSS.supports(cond)` | css-conditional-3 § The CSS namespace, and the supports() function（Overview.bs:895-956） | **缺失**：恒为 false（prelude.js:159）。htmlcss 自己的 `@supports` 走 `supportsMatches`，几乎恒为 true（qui/htmlcss/media.go:375-397），两者自相矛盾 | dom_window_css.cc:44-78（ParseValue / ParseValueForCustomProperty / ParseSupportsCondition）BSD | 高（`CSS.supports('display','grid')`、`selector(:has())`、自定义属性探测为假，会加载 polyfill 或走降级路径） | S（短期）/ M（真校验） |
| `CSS.escape` | cssom-1 § CSS.escape()（Overview.bs:3479）→ serialize an identifier（Overview.bs:283-306） | **有偏差**：正则只给非 ident 字符前加 `\`（prelude.js:159）；首位数字、`-` 后的数字、控制字符没有按码点转义，NUL 没有替换成 U+FFFD。该函数被 DocumentFragment/ShadowRoot 的 getElementById 和 `labels` 内部使用（prelude_web.js:100、763），id 以数字开头时生成 `#1x` 这种非法选择器；htmlcss 对它是否报错未核实 | dom_window_css.cc:80-83（SerializeIdentifier）BSD | 中 | S |
| `CSS.registerProperty` | css-properties-values-api（本地无此目录，未核实条款） | **缺失**：空函数（prelude_web.js:1072）。htmlcss 支持 `@property`（css.go:444-467），但 JS 注册没有接上 | property_registration.cc:181 BSD | 低 | S |
| Typed OM（`computedStyleMap`、`attributeStyleMap`、`CSS.px`…） | css-typed-om（本地无此 spec） | **缺失**（有意删除：prelude_web.js:661-663） | （仅记录） | 低 | L |

### 2.5 CSSOM View：几何

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| getBoundingClientRect | cssom-view-1 § Extensions to the Element Interface（Overview.bs:1259 起） | **部分**：变换后的边界框，正确（dom.go:446-450）；inline 取片段并集（dom.go:452-474）。返回普通对象而非 DOMRect，没有 toJSON，`instanceof DOMRect` 为 false（dom.go:528-537） | element.cc:3598-3602 LGPL | 低 | S |
| getClientRects（每个片段一个矩形；无盒时返回空列表） | cssom-view-1 § getClientRects（Overview.bs:1309） | **有偏差**：永远返回 1 个矩形（bind_element.go:290-292），display:none 时也是。jQuery 3 的 `:visible` 判断用的是 `offsetWidth \|\| offsetHeight \|\| getClientRects().length`（未在本地核实库源码），于是所有元素都被判为可见 | element.cc:3465-3512（ClientQuads → 每个盒一个） | 高 | S |
| offsetWidth/offsetHeight（布局边框盒，忽略变换） | cssom-view-1 § Extensions to the HTMLElement Interface（Overview.bs:1862 起） | **有偏差**：取变换后的边界框（bind_element.go:299-300 → dom.go:449） | element.cc:2524-2544 LGPL | 中 | S |
| offsetParent（最近的定位祖先、td/th/table、body；display:none 或 fixed 时为 null） | 同上（Overview.bs:1893 起） | **有偏差**：直接返回父元素（bind_element.go:307） | element.cc:2546-2552 → LayoutObject::OffsetParent | 高（沿 offsetParent 累加 offsetTop 的老代码会重复累计；焦点陷阱一类库用 `offsetParent === null` 判断隐藏） | M |
| offsetTop/offsetLeft（相对 offsetParent 的边框边，忽略变换） | 同上（Overview.bs:1919 起） | **有偏差**：取视口坐标加页面滚动，相当于文档绝对坐标且含变换（bind_element.go:301-302） | element.cc:2500-2522（OffsetPoint(OffsetParent())） | 高 | M |
| clientWidth/clientHeight（padding 盒减滚动条；根元素取视口） | cssom-view-1 § clientWidth（Overview.bs:1707） | **有偏差**：等于边框盒，包含 border 和滚动条（bind_element.go:303-304）；根元素也一样，所以 `document.documentElement.clientHeight` 得到的是**文档高度**，而不是视口高度 | element.cc:2678-2720（IsViewportScrollElement 分支取 LayoutView 尺寸，否则取 PhysicalClientRect）LGPL | 高 | S |
| clientTop/clientLeft（边框宽度） | cssom-view-1 § clientTop（Overview.bs:1688） | **缺失**：恒为 0（prelude_web.js:815-816） | element.cc:2554-2558 | 低 | S |
| scrollWidth/scrollHeight | cssom-view-1 § scrollWidth（Overview.bs:1657） | **部分**：取子孙 widget 边界的最大延伸（dom.go:491-509），没有按滚动溢出矩形和 padding 计算；根元素没有特殊处理 | element.cc:2970-2994（滚动根取 LayoutViewport ContentsSize，其他取 LayoutBox::ScrollWidth） | 中 | M |
| scrollTop/scrollLeft 读写（元素滚动容器） | cssom-view-1 § Element Scrolling Members（Overview.bs:1589 起） | **缺失**：恒为 0，setter 是空操作（bind_element.go:308-309）。htmlcss 其实已有 `scrollView.ScrollOffset/ScrollTo`（qui/htmlcss/scroll_into_view.go:42-56） | element.cc:2815-2850、2912 LGPL | 高（虚拟列表、聊天滚到底、滚动同步） | S |
| scrollingElement（html）上的 scrollTop | cssom-view-1 § scrollTop 步骤（scrolling element 委托给 window） | **缺失**：`document.documentElement.scrollTop` 恒为 0，赋值无效（bind_element.go:308、657） | element.cc:2829-2834（ScrollingElementNoLayout 时返回 scrollY） | 高（回到顶部按钮、滚动监听、吸顶头部） | S |
| Element.scroll、scrollTo、scrollBy（非根元素） | cssom-view-1 § Element Scrolling Members（scroll an element，Overview.bs:1836） | **缺失**：只对 html/body 生效（prelude_web.js:647-649） | element.cc（scrollTo 系列，未打开具体行） | 中 | S |
| scrollIntoView(options) | cssom-view-1 § scroll a target into view（Overview.bs:1733-1800） | **部分**：忽略 block、inline、behavior，也忽略 `false` 参数，固定用 `ScrollBlockStart`（bind_element.go:310-313）；htmlcss 已支持 nearest、center、end（scroll_into_view.go:10-27） | element.cc:2399-2475 | 低 | S |
| window.scrollX/Y、scrollTo/scrollBy | cssom-view-1 § Extensions to the Window Interface（Overview.bs:505） | **完整/部分**（window.go:53-83）：behavior 被忽略 | local_dom_window.cc:1887 起 BSD | 低 | — |
| innerWidth/innerHeight、devicePixelRatio | cssom-view-1 § innerWidth（Overview.bs:645） | **部分**（window.go:48-52）：DPR 变化没有通知（与 matchMedia 相关） | local_dom_window.cc:1805、1966 | 低 | — |
| elementFromPoint | cssom-view-1 § Extensions to the Document Interface（Overview.bs:1070 起） | **部分**：不先刷新样式和布局；只拒绝负坐标，不检查是否超出视口宽高（prelude.go:103-114） | tree_scope.cc:238（UpdateStyleAndLayout(kHitTest)）、274 BSD | 中 | S |
| elementsFromPoint（按绘制顺序列出所有命中的盒） | cssom-view-1 § elementsFromPoint（Overview.bs:1117-1127） | **有偏差**：返回命中元素的祖先链（prelude_web.js:949），被覆盖的兄弟层看不到 | tree_scope.cc:428-440（kListBased 命中测试） | 中（拖放时排除遮罩层） | M |
| caretPositionFromPoint / caretRangeFromPoint | cssom-view-1 § caretPositionFromPoint（Overview.bs:1147）、§ CaretPosition（1222） | **缺失**：没有 caretPositionFromPoint；caretRangeFromPoint 恒为 null（prelude_web.js:950） | document.cc:2097、2111 LGPL | 中（富文本编辑器点击定位） | M |
| Range.getBoundingClientRect / getClientRects | cssom-view-1 § Extensions to the Range Interface（Overview.bs:2006） | **有偏差**：取起点容器元素的整盒（prelude_web.js:1039-1040） | （未打开 range.cc） | 中（选区浮层、编辑器） | M |
| visualViewport | cssom-view-1 § VisualViewport（Overview.bs:2410） | **部分**：静态属性，没有 resize/scroll 事件（prelude_web.js:1054-1059） | （未打开） | 低 | S |
| checkVisibility | cssom-view-1（Overview.bs:1259 起，Element 扩展） | **部分**：只看矩形加 visibility/display（prelude_web.js:651-656） | （未打开） | 低 | S |

### 2.6 matchMedia 与观察者

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| MediaQueryList 是活对象（matches 随视口变化） | cssom-view-1 § MediaQueryList（Overview.bs:860、926） | **缺失**：创建时的快照，不是 EventTarget，也没有 `MediaQueryList` 接口（window.go:381-393） | media_query_list.cc:101-122 LGPL；local_dom_window.cc:1117 | 高（响应式 JS） | M |
| change 事件、addListener | cssom-view-1 § evaluate media queries and report changes（Overview.bs:875）、§ Event summary（998） | **缺失**：监听方法全是 no-op（window.go:388-391） | document.cc:5765-5772（EvaluateMediaQueryList）LGPL；media_query_matcher.cc:125 LGPL | 高 | M |
| 媒体查询求值语义 | mediaqueries（模块 Media 范围，此处只列与 JS 相关的部分） | **有偏差**：matchMedia 用 `strings.Split(q, ",")`（scripting.go:159-166），样式表用的是 `splitTopLevel`（media.go:39-51），两条路径不一致；`scripting` 对开启 JS 的页面也恒为 `none`（media.go:174-175） | — | 低 | S |
| ResizeObserver（尺寸变化时触发、box 选项、unobserve/disconnect、在更新渲染阶段派发） | resize-observer-1 § ResizeObserver interface（Overview.bs:137）、§ Algorithms（396） | **有偏差**：observe 后只回调一次，之后的尺寸变化不再通知；unobserve/disconnect 无效；contentRect 是变换后的边框盒，不是 content box（prelude.js:143-155） | resize_observer.cc:137-156 BSD；local_frame_view.cc:2481（NotifyResizeObservers）LGPL | 高（图表、虚拟列表、组件库靠它跟随尺寸） | M |
| IntersectionObserver | intersection-observer（不在 csswg 目录，未打开规范） | **部分**：跟随帧检查，有阈值（prelude.js:77-142）；rootMargin 的百分比一律按根宽度算（prelude.js:124）；不考虑祖先 overflow 裁剪 | （未打开） | 低到中 | M |

### 2.7 DOM 解析 API 与样式

| 特性 | 规范出处 | 现状 + path:line | Blink 实现 | 影响 | 改动量 |
|---|---|---|---|---|---|
| DOMParser 产出独立的惰性 Document（无浏览上下文，不计算样式） | whatwg-html `source` § The DOMParser interface（第 127031 行起） | **有偏差**：不再返回活文档（已修复），但仍有问题：(1) 元素属于活文档的 StyleEngine，并被登记为 restyle root（el.go:466、engine_live.go:1222），对分离的 DOM 也做级联和重算；(2) `<html>`、`<body>` 上的属性丢失（prelude.js:331-340）；(3) XML 走 HTML 的 innerHTML，大小写和 parsererror 语义错误（prelude.js:315-322）；(4) 不支持的 type 不抛 TypeError | dom_parser.cc:37-45、63 LGPL；dom_implementation.cc:128-143 LGPL | 中（Turbo/htmx 一类库每次导航都用 DOMParser 解析整页，未在本地核实库源码） | M |
| createHTMLDocument | DOM 标准（本地未打开） | **有偏差**：返回 JS 伪对象；createElement 调的是活文档（prelude.js:169-193）；没有 doctype，没有 `implementation`，没有 styleSheets | dom_implementation.cc:128-143 | 中 | M |
| template.content 惰性 | html § template（未打开） | **部分**：内容被移进 `#fragment`，但这个 fragment 由活引擎创建（q-browser/internal/js/domclasses.go:286-300），同样会被当成 root 参与级联 | （未打开） | 低 | M |
| getComputedStyle 作用于分离或惰性文档的元素 | cssom-1 § getComputedStyle 第 5 步 | **有偏差**：由于上一条，返回活文档样式表对它的级联结果；Chrome 返回空值 | css_computed_style_declaration.cc:407-410 | 低 | S |

---

## 3. 结构性问题

**S1. CSSOM 是 JS 字符串 shim，没有共享的解析后对象模型。**
- 现状：样式表在 JS 里是规则字符串数组（prelude_web.js:508-535），送进引擎时拼成一个大字符串（prelude_web.js:581-613），引擎再全量 `parseCSSIn`（engine_live.go:242-248）。
- 后果：规则对象身份不稳定，`CSSStyleRule.style` 不是活的，类型靠猜，没有序列化，错误不能在 insertRule 时同步抛出，`;` 和注释切分出错。这些全是同一个根因。
- Blink 的做法：CSSOM 包装器（CSSStyleSheet、CSSRule、CSSStyleDeclaration）与级联共享同一份 `StyleSheetContents` 和 `StyleRule` 对象。包装器懒创建并缓存（css_style_sheet.cc:396-411、585-595），修改走写时复制（css_style_sheet.cc:236-251），修改之后 `DidMutate` 只标记“活跃样式需要更新”（css_style_sheet.cc:253-283）。
- 为什么能避免：CSSOM 读到的就是级联用的东西，不会有两份文本互相漂移。
- 建议：在 htmlcss 暴露一个按 owner 划分的 `StyleSheet` 对象，带规则列表和 Insert/Delete/Rule(i)，q-browser 通过句柄绑定它，不再在 JS 里拼文本。

**S2. 样式表变更异步生效，读取时不会被刷新。**
- 现状：链路是 microtask（prelude_web.js:614），再 PostJob（cssom.go:63-66），然后才 SetCSS。`FlushPendingStyles` 只认 `eng.dirty` 和 `eng.reflow`（engine_live.go:727-737）。所以 “插入 `<style>` 或 insertRule，然后马上读 getComputedStyle 或 getBoundingClientRect” 在同一任务内必然拿到旧值。link 的 onload 同理（prelude_web.js:603）。
- Blink 的做法：`UpdateStyleAndLayoutTree` 在重算样式之前先执行 `style_engine.UpdateActiveStyle()`（document.cc:2832），并做 `EvaluateMediaQueryListIfNeeded`（document.cc:2825）。任何读取 API 都经由它（css_computed_style_declaration.cc:309、element.cc:2501 等）。
- 建议：把“待处理的样式表集合变更”变成 StyleEngine 内部的脏状态，由 FlushPendingStyles 统一处理。

**S3. 没有生产级的 resolved value 层。**
- 现状：q-browser 拿的是 `raw` 声明映射，加 14 个特例，再加 23 项白名单（window.go:449-557）。htmlcss 测试里又有一套更好的序列化器（dom_style_test.go:177-326）。
- 后果：继承属性、计算值规范化、layout-dependent 判断三类错误同时出现。
- Blink 的做法：每个 longhand 有 `CSSValueFromComputedStyleInternal(style, layout_object, …, CSSValuePhase::kResolvedValue)` 和 `IsLayoutDependent`（longhands_custom.cc:12711-12727、7068-7084，computed_style_utils.cc:771、2402，BSD）。CSSComputedStyleDeclaration 按属性决定只刷样式还是同时刷布局（css_computed_style_declaration.cc:313-335）。
- 建议：在 htmlcss 实现一张由属性表驱动的 `ResolvedValue(prop)`，所有属性都从 `ComputedStyle` 的类型化字段出发，再加上 layout 回调。dom_style 的 golden 测试改为测它。

**S4. getComputedStyle 每次读都重跑祖先链级联。**
- 现状：`ComputedStyleForState` 对元素和每个祖先都执行 `mergedDeclsRest + interpret`（extend.go:231-262）。循环读样式时，代价是 O(元素数 × 属性数 × 深度 × 候选规则数)，属于“看似无害的 API 让整页变慢”的那类 bug（与 `html:has()` 全量重算同类）。
- Blink 的做法：读取已缓存的 ComputedStyle，只有脏的时候才更新（css_computed_style_declaration.cc:181-200、261-311）。
- 建议：没有 hover/focus 状态差异时直接用 `lastCS`。有状态时按 (el, hover, focus, styleGen) 做缓存。

**S5. 几何只有一个原语：变换后的边框盒。**
- 现状：offset*、client*、getComputedStyle width/height、ResizeObserver 全部从 `rectOf` 派生（dom.go:439-475）。缺少这些查询层：未变换边框盒、padding 盒、client 盒（扣除滚动条）、offsetParent 链、滚动偏移、逐片段矩形。所以 clientHeight、offsetTop、scrollTop、getClientRects、content-box 宽度一起出错。
- Blink 的做法：LayoutBox 提供一族物理矩形，包括 `PhysicalBorderBoxRect`、`PhysicalPaddingBoxRect`、`PhysicalClientRect`、`OffsetPoint(OffsetParent())`、`ScrollableArea`、`ClientQuads`（element.cc:2500-2552、2678-2720、2815-2850、3465-3512；computed_style_utils.cc:2402-2433）。
- 建议：htmlcss 的 `El` 已经知道 border、padding、scrollView（scroll_into_view.go:42-56），应在 htmlcss 暴露这些盒查询，q-browser 只做绑定。

**S6. 行内样式以字符串往返。**
- 现状：每次 `style.x = v` 都把整个属性用 `;` 切开、改一项、再拼回（dom.go:541-578）。这导致 data URI 被破坏、优先级丢失、自定义属性名被转小写、不校验、没有简写映射。
- Blink 的做法：行内样式是解析过的 `MutableCSSPropertyValueSet`，属性文本只在需要时懒同步（element.cc:12862-12873、13004，LGPL）。
- 建议：htmlcss 提供声明块解析和序列化，可复用 `parseDeclarationsIn`。

**S7. 惰性和分离文档挂在活文档的 StyleEngine 上。**
- 现状：`NewEl` 把每个新元素登记为 root（el.go:466），全量 `Restyle()` 会遍历所有 root（engine_live.go:1222-1233）。DOMParser 结果、template 内容、未插入的元素都参与级联，而 CSS-in-JS 的每批 insertRule 都触发全量 Restyle（S1、S2），两者叠加放大开销。
- Blink 的做法：DOMParser 和 createHTMLDocument 创建的是独立 Document，没有 frame，不做样式重算（dom_parser.cc:37-45、dom_implementation.cc:128-134）。
- 建议：给分离文档一个惰性引擎，或者不登记为 root。

**S8. 活对象和事件没有接入生命周期。**
- 现状：MediaQueryList 没有 change 事件；ResizeObserver 只回调一次；elementFromPoint 不刷新。
- Blink 的做法：在更新渲染的步骤里统一处理，包括 `Document::EvaluateMediaQueryList`（document.cc:5772）、`LocalFrameView::NotifyResizeObservers`（local_frame_view.cc:2481），以及命中测试前的 `UpdateStyleAndLayout(kHitTest)`（tree_scope.cc:238）。
- 建议：q-browser 已有 `__setGeometryHook` 帧钩子（prelude.go:138-143、prelude.js:93-99），可以在这里统一派发 RO 和 MQL 变化。

---

## 4. WPT

路径前缀：/opt/cpp_work/chromium/src/third_party/blink/web_tests/external/wpt。统计用 find，排除了 support/、resources/、reference/ 和 *-ref.*；testharness 指引用了 testharness.js 的文件。

| 目录 | 测试文件数 | testharness | 其余（≈reftest） | 备注 |
|---|---|---|---|---|
| css/cssom | 302 | 271 | 31 | getComputedStyle-* 60 个；CSSStyleSheet、adopted、StyleSheetList、insertRule 相关 47 个；声明、序列化、cssText 相关 51 个；escape.html、CSS-escape-numeric-id.html |
| css/cssom-view | 252 | 235 | 17 | 文件名含 scroll 的 109 个（按文件名粗计，含 .js/.html）；offset、client、GBCR、getClientRects 相关 60 个；element(s)FromPoint、caretPosition 33 个；matchMedia、MediaQueryList 8 个 |
| css/css-conditional | 472 | 235 | 237 | `js/` 下 11 个 html：CSS-supports-L3/L4/L5、supports-conditionText、conditional-CSSGroupingRule 等 |
| css/css-typed-om | 368 | 352 | 16 | 只记录，不建议近期做 |
| css/css-properties-values-api | 126 | 112 | 14 | registerProperty |
| resize-observer | 38 | 34 | 4 | |
| intersection-observer | 163 | 158 | 5 | |
| domparsing | 98 | 94 | 4 | 文件名含 DOMParser 的 21 个 |

**能低成本跑的部分：**
- 这个模块几乎全是 testharness 测试，不适合 htmlcss 的布局 golden 框架（dom_layout_test.go 只比较边框盒，testdata/layout 有 262 个文件，约 131 个夹具）。
- q-browser 目前**没有 WPT/testharness 运行器**（在 q-browser 内搜索 `testharness` 没有命中）。最划算的投入是给 q-browser 加一个运行器：在 `newRT` 风格的测试运行时里加载 testharness.js，再注入 `add_completion_callback` 收集结果。之后可以立刻跑以下低依赖用例：
  - css/cssom/escape.html、CSS-escape-numeric-id.html；
  - css-conditional/js/CSS-supports-*.html；
  - css/cssom/CSSStyleSheet*.html、StyleSheetList*.html、insertRule 系列；
  - css/cssom/cssom-setProperty-*、cssstyledeclaration-*；
  - getComputedStyle-line-height、getComputedStyle-insets-*（依赖布局）；
  - cssom-view 的 scrollTop、offsetParent*、client*；
  - resize-observer、domparsing 中的 DOMParser-*。
- 现有 golden 框架里，最接近本模块的是 htmlcss 的 dom_style：testdata/style 下只有 2 个夹具（cascade、controls，共 4 个文件）；录制脚本 qui/widgets/scripts/web/dom-style.mjs 记录 33 个属性的 resolved value，但比较的是测试代码里的序列化器（dom_style_test.go:177），**不是** q-browser 生产代码的输出。建议：
  1. 把序列化器提进生产（S3），dom_style 直接测它；
  2. 给 dom-layout.mjs 增加 offset*、client*、scroll* 和 getClientRects().length 的录制，用同一批夹具验证 S5。

---

## 5. 建议的重做顺序

每一步都很小、可以独立回滚，并且各自有验收标准。

1. **CSS.supports 和 CSS.escape（S）**
   - 做法：`CSS.supports` 接入 htmlcss 的 `supportsMatches` 与声明解析（先和 `@supports` 保持一致，再逐步收紧成真正的值校验）；`CSS.escape` 按 cssom-1 的 serialize an identifier（Overview.bs:283-306）实现。
   - 验收：WPT css/cssom/escape.html 和 CSS-escape-numeric-id.html 全过；css-conditional/js 的 CSS-supports-L3.html 通过率 ≥90%；`CSS.supports('display','grid')`、`CSS.supports('selector(:has(a))')` 为 true，`CSS.supports('-moz-appearance','none')` 为 false。

2. **几何查询层（S/M，S5）**
   - htmlcss 新增未变换边框盒、padding 盒、client 盒、ScrollOffset/SetScrollOffset、OffsetParent、ClientRects。
   - q-browser 绑定：clientWidth/Height 及根元素视口分支、clientTop/Left、offset*（忽略变换，相对 offsetParent）、scrollTop/Left 读写（滚动容器取 scrollView，根元素委托 window）、Element.scrollTo/scrollBy、getClientRects（无盒时返回空，inline 每片段一个矩形）、scrollIntoView 的选项。
   - 验收：cssom-view 中 offsetParent*、scrollTop、scrollLeft、client*、getClientRects-* 用例；新增 dom-layout 录制字段后，现有 131 个布局夹具的 offset/client 值与 Chrome 差 ≤1px。

3. **resolved value 层（M，S3）**
   - 在 htmlcss 实现 `(*El).ResolvedValue(prop) string`，覆盖所有 longhand：类型化字段、继承、初始值表、按 Blink 的 `IsLayoutDependent` 区分是否需要布局（width/height 按 box-sizing、margin/padding 取 used、top/left 取 used、transform 转 matrix）。
   - getComputedStyle 改用它，加上 `length`、`item` 枚举、pseudoElt（`::before`/`::after`），以及无状态时直接用 `lastCS` 的缓存（S4）。
   - 验收：dom_style 夹具扩充到 PROPS 加 30 项，0 差异；WPT css/cssom/getComputedStyle-* 60 个中的 testharness 子集通过率记录基线并 ≥70%；性能上，1000 元素 × 10 属性的读取循环耗时下降 10 倍以上（基准需新建，当前未测）。

4. **样式表变更同步可见（M，S2）**
   - 让 `__setDynamicCSS` 同步把引擎标脏；`FlushPendingStyles` 在读取 API 中应用待处理的样式表变更。collect 改为在读取时按需执行，microtask 只作兜底。
   - link 的 load 事件推迟到样式表应用之后再派发。
   - 验收：新增用例“插入 `<style>` 后同步读 getComputedStyle 和 offsetHeight”得到新值；WPT css/cssom/CSSStyleSheet-insertRule-computed.html、CSSGroupingRule-insertRule-computed.html 通过。

5. **inline 声明块（M，S6）**
   - htmlcss 提供解析和序列化声明块，正确处理字符串、url()、注释；q-browser 的 styleDecl 基于它实现 setProperty（校验、priority）、getPropertyPriority、简写映射、自定义属性大小写、`item`，并缓存对象身份。
   - 验收：WPT css/cssom/cssom-setProperty-*、cssstyledeclaration-* 子集；含 data URI 的内联背景在 setProperty 后保持不变。

6. **解析后的样式表对象模型与增量失效（L，S1）**
   - htmlcss 按 owner 维护 `StyleSheet`，规则对象与级联共享；insertRule、deleteRule 只重建受影响的规则索引，并按选择器失效（参照 Blink 的 RuleSet 差异做法设计，不翻译 LGPL 代码）。
   - q-browser 的 CSSRule 包装器层级补齐 Style、Media、Supports、Layer、Container、FontFace、Keyframes、Import，提供活的 `style`，selectorText 可写，序列化 cssText，规则对象身份稳定，跨源访问抛 SecurityError。
   - 去掉对 DOM 可见的合成 `<style data-qb-stylesheet>`，改为 link 自身持有 sheet。
   - 验收：WPT css/cssom 中 CSSStyleSheet*、StyleSheetList*、adoptedstylesheets*、CSSRule 类用例通过率 ≥80%；基准测试中，1000 次 insertRule（CSS-in-JS 模式）期间 SetCSS 全量解析次数为 0。

7. **生命周期对象（M，S8）**
   - MediaQueryList 实现成 EventTarget，帧钩子里求值并派发 change；ResizeObserver 按规范的 gather/deliver 深度循环实现，支持 box 选项和 unobserve；elementFromPoint 先刷新；elementsFromPoint 用列表式命中测试；实现 caretPositionFromPoint。
   - 验收：WPT resize-observer 34 个 testharness 通过率 ≥70%；cssom-view 的 matchMedia、MediaQueryList 8 个测试；elementsFromPoint-simple.html 和 elementsFromPoint.html 通过。

8. **惰性文档（M，S7）**
   - DOMParser 和 createHTMLDocument 使用不登记 root、不级联的惰性引擎，或给 El 加惰性标志；DOMParser 保留 html/body 属性；不支持的 type 抛 TypeError。
   - 验收：WPT domparsing 中 DOMParser-* 21 个；解析 1 MB HTML 后 `Restyle()` 遍历的 root 数不增加。

---

## 6. 未核实清单

- `CompileSelectors("#1x")` 是否判为无效（这决定 `CSS.escape` 的偏差会不会让 DocumentFragment/ShadowRoot 的 getElementById 抛错还是正常匹配）。
- `win.WidgetAt` 是否遵守 `pointer-events: none` 和 `visibility: hidden`（关系到 elementFromPoint 的正确性）。
- display:none 子树内的元素是否有 `lastCS`（关系到 getComputedStyle 对隐藏子树是否返回 `""`）。没找到 restyleWalk 跳过 display:none 的代码，但没有完整读完。
- `@property` 注册的 initial-value 和 inherits 是否进入 `customProps`，即 `cs.Var` 对已注册未设置的属性返回什么。
- 继承来的 line-height、border-*-color 未设置时（应为 currentColor）实际返回值。
- 行内样式中不带单位的数字（如 `el.style.width = '100'`）在 htmlcss 中是否按 px 解析。
- 页面视口滚动根是否也是某个 El 的 scrollView，即 `El.ScrollIntoView` 对页面根级滚动是否生效。
- css-transforms 中 transform 的 resolved value 条款（本地没有打开 css-transforms 规范，只依据 Blink 实现）。
- intersection-observer、DOM 标准中 createHTMLDocument、html 中 template 和 link 的加载事件条款：本地没有打开对应规范段落。
- 第 2 节“影响”列提到的库行为（jQuery 3 的 `:visible` 实现、Swiper 的 getTranslate 使用 WebKitCSSMatrix、react-window 等虚拟列表读 scrollTop、Turbo/htmx 用 DOMParser、html2canvas 按下标复制计算样式、JSS 修改 `rule.style`）都来自经验，没有在本地打开库源码。
- 性能结论（S1 全量重解析、S4 祖先链重算、S7 分离 root 参与 Restyle）只依据代码路径推断，没有做基准测量。
- Blink 中 css_grouping_rule.cc、range.cc、各 CSSxxxRule 子类的具体实现行没有打开，表中对应单元格已标注“未打开”。
