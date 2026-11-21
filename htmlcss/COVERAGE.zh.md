# htmlcss —— 能力矩阵

这是 `htmlcss` 引擎的权威能力清单。它回答：支持什么、哪些明确留给原生控件、边界在哪里。

> qui 不是一个完整的浏览器。目标是「**轻量 HTML5 + CSS 子集**」，覆盖应用开发中真正高频的排版、样式与交互；其余能力（媒体、画布、高级表格布局等）建议直接用原生 `widgets` 或专门的包。

> **审计状态（RFC 0006 P0）。** 各行已对照六份合并审计报告校正。行内写「审计 NN 编号」处，该缺口的详情在 `docs/audit/merged/NN-*.md`（01 级联 / 值、02 选择器 / 失效、03 块与行内布局、04 flex/grid、05 字体 / 文本 / 绘制、06 CSSOM；编号如 H1、M12、#7、G22）。收敛计划见 `docs/rfc/0006-css-engine-rebuild.zh.md`。原先写 ✅、现标 🟡 的行表示功能存在但审计发现了缺口；合并报告是详细的缺口来源，本文件只是摘要。

**图例：** ✅ 完整 · 🟡 部分（见备注）· ❌ 未实现 · 🚫 设计上不支持（走原生 widgets / 其他包）。

---

## 1. HTML 标签

### 结构 / 文本 / 语义

| 标签 | 状态 | 备注 |
|---|---|---|
| `html` `head` `body` | ✅ | head 及其内容不渲染；body 为根 |
| `div` `section` `article` `header` `footer` `nav` `main` `aside` | ✅ | 通用 block 容器 |
| `span` | ✅ | inline，折进文本 run |
| `p` `h1`–`h6` | ✅ | UA 默认 margin / font-size 与 Chrome 一致（标题按 em，`p` 为 1em） |
| `strong` `b` `em` `i` `small` `u` `s` `del` `ins` `strike` `mark` `abbr` `sub` `sup` | ✅ | inline，折叠为带样式 span |
| `code` `pre` | ✅ | monospace；`<pre>` / `white-space:pre` 保留空白与换行 |
| `a` | ✅ | href 点击调用 `OpenURL`；折叠 span 里也可点（`InlineBox.LinkAt`） |
| `br` | ✅ | inline 强制换行 |
| `blockquote` | ✅ | UA 左边框 + 缩进 |
| `hr` | ✅ | 渲染为 `widgets.Rule`；`border-*` 作用于线本身 |
| `ul` `ol` `li` | ✅ | 标记悬挂在内容之外（`list-style-position: outside`），内容从列表项内容边开始。只有 `display: list-item` 生成标记（inline-block / flex 的 `li` 没有；`display: list-item` 的 `div` 有）。`list-style-type`（继承）：disc/circle/square（嵌套 `ul` 默认 circle → square）、decimal、decimal-leading-zero、lower/upper-alpha/latin、lower/upper-roman、lower-greek、none、字符串；`<ol start reversed type>`、`<li value>`；剪贴板可重建列表结构 缺口：无 `list-style-position: inside` 与 `list-style-image`，outside 标记固定挂在左侧，RTL 与基线不对（审计 03 #46）；无 inline / flow-root 的 list-item（03 #76） |
| `img` | 🟡 | 本地光栅 + `.svg`（可染色）+ `data:` URI + `object-fit: cover/contain`；**不支持**远程 URL / `srcset` |
| `label` | 🟡 | 折叠为 inline 文本；`for=` 点击联动见下方 `label[for]` 行 |
| `table` `thead` `tbody` `tfoot` `tr` `td` `th` `caption` `colgroup` `col` | ✅ | 单元格拍平到一个网格（列跨行对齐），列宽在布局期按 CSS 2.1 算法求解：自动布局（列取 max-content、单元格 `width` 决定其列宽、`colspan` 超出部分分摊到所跨列、表比内容宽时按内容比例分配余量、比内容窄时从 min-content 收缩）与 `table-layout: fixed`（取 `<col>` / 首行宽度，其余等分）。`th` 粗体居中、`tr:nth-child` 行条纹、`border-spacing` 作用于单元格之间及四周（UA 默认 2px、单元格 padding 1px，同 Chrome）、auto-width 表 shrink-to-fit。另有：`<caption>` 全宽跨列行（`caption-side: top/bottom`）、`<colgroup>/<col>` 列宽（`width` 属性或内联样式，含 `span`、相对表宽的 `%`）、`border-collapse: collapse`（单线合并）、`rowspan` 行高贡献。限制：`<col>` 不接受 class 选择器 缺口：单元格 `vertical-align` 无消费方，内容一律贴顶（审计 03 #8）；`table-layout:fixed` 不检查 width 是否为 auto，单元格 `%` 宽度被忽略（03 #22）；`<col>` 的 class CSS 与样式表里的 `caption-side` 不生效（03 #23/#24）；自动列宽没有四档算法，`border-collapse` 冲突解决简化，缺匿名表格修复与 `inline-table`（03 #34/#41–#45、#60/#61） |
| `dl` `dt` `dd` `figure` `figcaption` | ✅ | UA 默认样式：dd/figure 缩进、dt 粗体、figcaption 弱化 |
| `script` `style` `meta` `link` `title` | 🚫 | 不渲染；`<style>` 内容会被采集进样式表 |

### 表单控件（经 backing widget 渲染）

| 标签 | 状态 | 备注 |
|---|---|---|
| `input[type=text]`（默认） | ✅ | `widgets.Input`；placeholder / value / onInput / onSubmit |
| `input[type=checkbox]` | ✅ | `widgets.CheckBox`；onToggle；可选 value 标签 |
| `input[type=checkbox switch]` | ✅ | Safari 式 `switch` 布尔属性 → `widgets.Switch`；checkbox 语义（`checked`/`:checked`/表单序列化一致）；`accent-color` 染 on 轨道 |
| `input[type=radio]` | ✅ | 真 `RadioButton`，按 `name` 分组单选；`value` 为可见标签，`checked` 为初选 |
| `input[type=password]` | ✅ | 掩码显示（每字符 •），真值保留，caret / 选区按掩码测量 |
| `input[type=range]` | ✅ | `widgets.Slider`；min/max/value/step；onChange 回传数值字符串 |
| `input[type=number/email/search/tel/url]` | 🟡 | 渲染为普通文本框。`type=search` 有 UA 清空按钮（有内容时右侧 ✕，点击清空并触发 input、不触发 submit）。`type=number` 有步进器（按 `step` 缺省 1 增减、clamp 进 `[min,max]`、经 onInput 上报）。**欠**：类型校验（`:valid`/`:invalid`） |
| `readonly` / `maxlength` 属性 | ✅ | 经 backing widget 的 `BeforeInput` 否决钩子实现，每条改动路径都过这个闸。readonly 字段仍可聚焦 / 选中 / 复制。`maxlength` 按 rune 计数；删除永不拦；替换选区可释放其长度 |
| `input[type=date/time/datetime-local/month/week]` | 🟡 | 文本框 + 格式提示 placeholder（date→`YYYY-MM-DD`、time→`HH:MM` 等）；**无**原生日期选择器 / 校验 |
| `input[type=color]` | 🟡 | 渲染为填充色块按钮；点击弹应用内色板 `Popup`（None 行 + 灰阶行 + 10 色相矩阵 + 手写 hex 输入带实时预览）。弹出位置自适应（默认下方、放不下翻上、越界 clamp）。交互态只改边框环、不改填充。**无**原生取色面板 / 自由取色 |
| `input[type=submit/reset/button]` | ✅ | 渲染为按钮（Box + 文字，label 取 `value`，缺省 Submit/Reset），借用 `<button>` UA chrome。submit 提交上级 `<form>`、reset 恢复各控件默认、button 仅 author onClick。表单序列化里不算成功控件 |
| `input[type=file]` | ✅ | 渲染为按钮；点击弹原生文件对话框（`qui.OpenFile`/`OpenFiles`；`multiple`；`accept` 的 `.ext` 令牌→`AllowedExtensions`）。label 为所选文件基名（多选加 `(+N)`），缺省 `Choose File…`；序列化回传绝对路径。非 darwin 返回 `ErrDialogNotSupported` |
| `textarea` | ✅ | `widgets.TextArea` |
| `select` `option` `optgroup` | ✅ | 需 `Options.Window`；无 window 时降级为占位 label。`option value` 是提交值（缺省回退到可见文字）、`selected` 设初选且被 form reset 还原、`disabled` 被点击 / 方向键 / type-ahead 跳过；`<optgroup>` 在其选项前插一条不可点的分组标题行。键盘 type-ahead（连敲同一字母循环、1s 无输入清空缓冲）。限制：分组是「标题行 + 平铺」的近似；无 `multiple`/`size` |
| `button` | ✅ | Chrome 原生按钮外观（#efefef 底色、按其原生主题绘制的 1px #767676 圆角边框、13.33px 控件字号、居中）+ hover/press 反馈。Space 在 keyup 时按下，Enter 在 keydown 时按下。可以 Tab 到达，Enter / Space 按下（推按钮型 `<input>` 也一样）。鼠标点击不转移焦点（输入框保持焦点），除非作者写了 `:focus` 样式。不画内建焦点环，需要的话自己写 `:focus` |
| `form` | ✅ | `El.SetOnFormSubmit(func(map[string]string))` 收集具名后代控件的当前值。文本框回车或 submit 按钮触发；`<input type=reset>` 恢复默认。限制：无原生 action/method 网络提交、无 `formdata`/校验 |
| `fieldset` `legend` | ✅ | UA 边框 / 内距 + legend 粗体 |
| `label[for]` | ✅ | 点击激活关联控件（勾选 checkbox / 选中 radio / 聚焦文本框）。作为控件面，其文字不可拖选；点击只 toggle |
| `datalist` | ✅ | `<input list=ID>` 的原生补全：输入即过滤（大小写不敏感子串，同 Chrome）、非模态 `Popup` 锚在字段下方（字段保持焦点）、方向键移动、Enter 确认、Esc 关闭。导航键在 **capture 阶段**截获，避免确认建议的 Enter 被当作表单提交。`<datalist>` 自身不渲染。程序式入口 `El.SetSuggestions` / `h.Suggest`。已知差异：建议表按最宽项自适应，而非与字段等宽 |
| `output` | ❌ | 未实现 |

### 替换元素 / 自绘挂载点

| 标签 | 状态 | 备注 |
|---|---|---|
| `canvas` | ✅ | 替换元素：`width`/`height` 属性给出固有尺寸（默认 300×150；只设一个 CSS 尺寸时保持比例——它们不是 CSS 尺寸提示）。内容来自 `El.SetCanvasDraw(func(cv qui.Canvas, bounds qui.Rect))` 或 `El.SetCanvas(qui.Widget)`；网页的 `CanvasRenderingContext2D` 用 `htmlcss/canvas2d`（路径、全部合成模式、阴影、渐变 / 图案、裁剪、文字、drawImage、像素读写，有 Chrome 像素金标准），q-browser 把它绑定到 JS。未接线时画虚线占位。默认 `display:inline-block`，`Role()=image` |

### 明确不支持（🚫 走原生 widgets / 其他包）

| 标签 | 替代方案 |
|---|---|
| `audio` / `video` | 由 `media/htmlmedia` 支持（空导入即可）：HTMLMediaElement 状态机、Chrome 风格控件、海报图、`<source>` 回退；MP4 / WebM / Ogg / MP3，MSE 走 `media.MSEBuffer` |
| `iframe` / 内嵌浏览器 | 宿主注册的元素（q-browser 渲染嵌套文档），或 `webview`（CEF，需 build tag） |
| `svg`（内联标签） | `<img src=*.svg>` 或 `h.Icon` + `svg.Document`（`qui.VectorSource`） |
| `dialog` | reactive `h.Dialog`（外壳）/ `h.ModalPortalWith` / `widgets.Dialog`。portal 内容从声明它的元素继承样式，包括属性继承和祖先选择器 |
| `details/summary` `progress` `meter` | 原生 `widgets` 组合（ScrollView/Progress 等） |

---

## 2. CSS 属性

### 文本 / 字体（可继承）

| 属性 | 状态 | 备注 |
|---|---|---|
| `color` | ✅ | 也推到表单控件文字色；仅显式声明时覆盖 UA 默认 |
| `accent-color` | ✅ | 继承；驱动控件 active chrome（checkbox 勾选框 / radio 圆点 / switch 轨道 / slider active track+handle+state layer）。业务暗色主题以 CSS 表达时的关键属性 |
| `font-size` | ✅ | px/em/rem/pt/% |
| `font-weight` | 🟡 | bold/normal/lighter + 数值。`bolder`/`lighter` 恒为 700/300，不按继承值查表（审计 05 M02）；数值不校验范围（05 L02） |
| `font-style` | ✅ | italic |
| `font-family` | ✅ | 取列表中第一个已安装（已注册）的 family；遇到通用族关键字即停止；都未安装时取第一个。缺口：计算期只保留首个已注册族，作者后续族不参与逐字回退（审计 05 H09） |
| `font`（简写） | 🟡 | `expandFont`。简写里的 `rem` 不按根字号计算（审计 01 H1）；不整体校验语法，reset-only 子属性只重置旧的子集（05 M27/M28） |
| `line-height` | ✅ | `normal`（初始值：取字体自身度量，同 Chrome）/ 无单位倍数（按倍数继承）/ 长度或 %（按算出的长度继承）。表单控件重置为 `normal` |
| `vertical-align`（行内盒） | ✅ | `baseline`（inline-block 取其文本基线；无文本或裁剪溢出时取底边；复选框取 border-box 底边）、`middle`、`top` / `bottom`（贴住行盒边缘，并向另一侧撑高行盒）。缺口：inline-block 基线取首行而非末行（审计 03 #32）；`text-top`/`text-bottom` 与 span 上的关键字被近似或忽略（03 #33）；`%` 基准有误（03 #63） |
| `text-align` | ✅ | start/center/end/**justify**。justify 只拉伸软换行行；经 root `JustifyExtra` + `Font.WordSpacing` 通道贯穿 plain（Label）与 inline（InlineBox）两条路径，绘制 / 选择 / 命中一致。富文本 spans 不参与。缺口：`left`/`right` 并入 start/end，RTL 下方向反了（审计 03 #18、05 M20）；缺 `text-align-last`/`text-justify`（03 #72） |
| `text-decoration` / `-line` | ✅ | underline / line-through / overline + `-color` + `-style`（solid/double/dotted/dashed/wavy）+ `-thickness`。root `DecorationPaint` 贯穿 plain / rich / inline 三路径。限制：wavy 用 zig-zag path 近似。缺口：仅在行内折叠且 web-compat 时传播（审计 05 M44）；缺 `text-decoration-skip-ink`（05 M45） |
| `text-transform` | ✅ | upper/lower/capitalize。缺口：`capitalize` 按文本节点重新起算，`foo<b>bar</b>` 会变成 FooBar（审计 05 M08）；无 full-width / 区域映射（05 L11） |
| `overflow-wrap` / `word-wrap` / `word-break` | ✅ | `break-word`/`anywhere`/`break-all` 打开长词内断行（贴 URL、无空格的数字/CJK 长串）；`normal`/`keep-all` 溢出。两条文本装配同时生效（plain 与 inline），切点落在 grapheme 边界、caret 可穿过。限制：`break-all` 按 `break-word` 近似；`hyphens` 未实现。`word-break` 与 `overflow-wrap` 折成一个布尔值（审计 03 #20、05 M19） |
| `text-overflow: ellipsis` | 🟡 | 仅配合 `white-space:nowrap` 单行。缺口：多行省略与 `box-decoration-break`（审计 03 #74）；不检查 `overflow`（05 M21） |
| `white-space` | ✅ | normal / nowrap / `pre` / `pre-wrap` / `pre-line`。限制：`<pre>` 内混排行内子元素的空白仍走折叠。缺口：`pre-line` 在混排行内丢换行；缺 `break-spaces` 与 `white-space-collapse`（审计 03 #21、05 L12） |
| `letter-spacing` `word-spacing` | ✅ | 经 `Font.LetterSpacing`/`WordSpacing`；`normal` 归零；均继承；tracking 随 canvas scale 缩放。限制：spacing 路径下合成斜体 shear 退化 |
| `text-indent` | 🟡 | 首行缩进（`ParagraphStyle.FirstIndent`）。限制：与 `text-align:center/end` 且无界宽度组合时缩进被对齐重算覆盖。缺口：InlineBox（网页内容）路径不生效，`%` 以字号为基准（审计 03 #4、01 L5），`text-indent:-9999px` 图片替换失效 |
| `text-wrap` `hyphens` `text-underline-offset` | 🟡 | `text-wrap: balance`（至多 6 行）可用，`pretty`/`stable` 未实现（审计 05 L13）；`hyphens` 为部分实现，非 Darwin 无字典（03 #70）；`text-underline-offset` 已读取 |
| `-webkit-line-clamp` / `line-clamp` | ❌ | 未实现（审计 03 #52、05 H07） |
| `tab-size` `font-variant-caps` `font-variant-numeric` `font-variation-settings` `font-stretch` | ❌ | 未接入 CSS 链，尽管 typeset 层已有 `TabInterval`、`SmallCaps`、`Variations`（审计 03 #71、05 M03/M04/M05/M31/M39） |

### 盒模型 / 边框

| 属性 | 状态 | 备注 |
|---|---|---|
| `width` `height` `min-*` `max-*` | 🟡 | px/em/rem/pt/`calc()`；常规流 block 认显式 width/height（左对齐、不撑满；min/max clamp），flex / grid 项与 inline-block 同样认。`%` 参照包含块在布局期解析（含 min/max，如 `max-width:100%` 防溢出），遵循 `box-sizing`（content-box 再加 padding + border）。绝对定位盒的 `%` 相对 padding box 解析（见 `position: absolute`）。 缺口：min/max 中的 `calc(%)`、`min()` 与负 `%` 在级联期按基准 0 解析（审计 03 #1）；`min-content`/`max-content`/`fit-content`/`stretch` 不解析（03 #9）；`0` 兼作「未设置」，显式 `width:0` 会撑满（03 #10/#14/#16） |
| `padding` `margin`（简写 + 单边） | 🟡 | 1–4 值规则；CSS margin-box 语义（Flex/Flow）；常规流纵向 margin 折叠（相邻兄弟、空块、父与首/末子元素——父为 BFC 根或该边有 padding / border 时不折叠）；`margin: 0 auto` 水平居中；flex 项 auto margin。**欠**：flex 项 auto margin 在 overflow 下按 0（合规）。缺口：常规流中 `%` 的 padding / margin 解析为 0（`padding-bottom:56.25%` 失效，只有绝对定位的 margin 在布局期重解）（审计 03 #5、01 H6）；margin 折叠读取上一次布局，没有 clearance 状态（03 #12）；单项无效按 0 处理而不是整条拒绝（01 M5） |
| `border` / `border-width/color/style` | ✅ | `border: none` 显式声明会清除控件的原生边框（`HasBorder` 区分「声明了 none」与「未声明」） |
| `border-<side>*` 单边 | ✅ | |
| `border-style` | 🟡 | solid/dashed/dotted/none；double/groove/ridge/inset/outset 退化为 solid。四边共用一个样式（审计 05 L16） |
| `border-radius` | 🟡 | 统一半径 + 单角 + 1–4 值简写 + 椭圆 `a / b`；`overflow:hidden` 按圆角裁子元素。限制：box-shadow 仍按统一 `Radius`。缺口：有单边边框时角为直角，背景却仍按圆角裁剪（审计 05 H04）；虚线 / 点线边框丢失圆角（05 L17） |
| `box-sizing` | ✅ | 默认 `content-box`，支持 `border-box`。border 画在内、不额外占布局，故 content 面积可能差 border 厚度 |
| `aspect-ratio` | 🟡 | 已实现（`<ratio>`、`auto`，作用于块、flex/grid 项与替换盒；Chrome golden `web-calc-pct-aspect`、`web-absolute-math-aspect`）。缺口：`auto && <ratio>` 与 `16/9 auto` 的顺序、自然比例优先（审计 03 #25）；min/max 传递与自动最小值（03 #56） |
| `outline` | ✅ | `outline`/`-width`/`-color` → 边框外描一圈（不占布局）；无 `outline-offset`/style。`<input>`/`<textarea>`/`<select>` 或其 `:focus` 规则上的 `outline: none`（或宽度 0）会去掉原生焦点环。style 不保留（总画实线）（审计 05 M16） |

### 背景 / 视觉效果

| 属性 | 状态 | 备注 |
|---|---|---|
| `background` / `background-color` | ✅ | 简写按颜色解析。缺口：颜色只尝试整值或首个 token，`url(a.png) #f5f5f5 no-repeat` 会失败（审计 05 H03）；多层背景仅在全为渐变时支持（05 H11） |
| `background-image: linear-gradient()` | ✅ | 角度 + `to <side>`；多色标 |
| `background-image: url()` | 🟡 | 位图经 `qui.ImageShader` 拉伸铺满（含 `data:` URI）；按下列属性定尺寸、定位、平铺。`background-size`、`background-position`、`background-repeat`（含 `space`/`round`）与 `background-origin` 已经实现，走 mask 解析器（`background.go`），仅取第一层（审计 05 M40）；`background-clip` 只认 `text`（05 M41）；缺 `background-attachment: fixed/local`（05 M42） |
| `radial-gradient` | 🟡 | 忽略 shape/size/position 前缀，恒 farthest-corner；多色标。审计 05 H05 |
| `conic-gradient` | ✅ | `from <angle>` + 多色标（`qui.ConicGradient`）；position 忽略（居中）。缺口：无 `in <colorspace>` 插值（审计 05 L20） |
| `repeating-*` gradient | 🟡 | `repeating-linear-gradient()` 已实现（`effects.go`）；`repeating-radial-gradient()` / `repeating-conic-gradient()` 未实现（审计 05 L19） |
| `background-size` | ✅ | `cover`/`contain`/长度/`%`/双值写法，配合 `background-position`、`-repeat`、`-origin`（仅第一层；见 `url()` 行） |
| `box-shadow` | 🟡 | 多层（逗号分隔）；支持 `inset`。`inset` 内阴影已绘制（`effects.go`）。缺口：省略颜色时用 rgba(0,0,0,.35) 而非 `currentColor`（审计 05 M01）；内阴影以 border box 与统一半径为基准（05 L17） |
| `opacity` | 🟡 | 缺口：不接受百分比和 `calc()`（审计 01 M1、05 L01）；`opacity:0` 不建立层叠上下文（05 L01） |
| `transform` | ✅ | translate/rotate/scale/skew/matrix（2D，经 `Canvas.Concat`）+ `transform-origin`（关键字/%）；**无** 3D。缺口：3D 函数被投影成 2D（审计 05 M51）；动画对矩阵逐元素插值而不是匹配函数列表（05 H06）；`transform-origin` 不解析长度（05 M07） |
| `filter` | ✅ | 按顺序应用函数列表：`blur()`、`drop-shadow()`、`brightness()`、`contrast()`、`grayscale()`、`sepia()`、`invert()`、`saturate()`、`hue-rotate()`、`opacity()`（SaveLayer 图像滤镜；长度随设备缩放）。不支持 `url()` SVG 滤镜 |
| `backdrop-filter`（含 `-webkit-`） | 🟡 | 同样的函数，作用于边框盒下方已绘制的内容（遵循圆角 / clip-path），仅 CPU 光栅画布。只读取盒自身区域（边缘延伸），且只在最近的祖先图层内 |
| `text-shadow` | ✅ | 多层 + 模糊，作用于标签与折叠的行内文本（含装饰线）；继承。缺口：默认色与 `currentColor` 在声明元素上就固定，后代不跟随（审计 05 M09） |
| `clip-path`（含 `-webkit-`） | ✅ | `inset()`（含 `round`）、`circle()`、`ellipse()`（半径、`closest-side`/`farthest-side`、`at <position>`）、`polygon()`（`evenodd`）、`path()`、参考盒（`border-box`/`padding-box`/`content-box`/`margin-box`）；同时裁剪绘制与命中测试。不支持 `url()`。`url()` 被拒绝（审计 05 L22） |
| `mask-image` / `mask`（含 `-webkit-`） | ✅ | 首层：`url()`（位图，或保持矢量的 SVG——`background: currentColor` + SVG 遮罩图标写法）或渐变；`mask-size`、`mask-position`、`mask-repeat`、`mask-origin`、`mask-mode`（alpha；luminance 为近似）。图片与 `background-image` 一样经资源加载器加载。只取第一层；`mask-composite`/`mask-clip` 被吞掉；无 `mask-border`（审计 05 L23） |
| `currentColor` | 🟡 | 在 `color` 以外的任意属性中。在声明元素上被替换成 rgba，继承属性不随后代 `color` 变化（审计 05 M49） |

### 布局 / 定位

| 属性 | 状态 | 备注 |
|---|---|---|
| `display: block/inline/inline-block/none/flex/grid` | ✅ | 静态 `none` 编译期剪除；运行时切换 `none` 也生效且父布局彻底跳过该盒（无 flex/grid gap 残留）。缺口：多关键字 `display`（`inline flow-root`、`block flex`、`inline list-item`）与 `inline-table` 作为表格缺失（审计 03 #34/#76）；绝对 / 固定定位的 blockify 把 `inline-flex`/`inline-grid` 错改成 `block`（03 #2） |
| Flex：`flex-direction/justify-content/align-items/flex-wrap/gap/flex-grow` | 🟡 | `align-items:stretch`（默认）只拉伸交叉轴为 auto 的项；显式 `width`（column）/`height`（row），含百分比，保持自己的尺寸并贴行首，同浏览器。缺口：`row-reverse`/`column-reverse`/`wrap-reverse` 不生效（审计 04 G22）；`baseline` 对齐被降级为 stretch（04 G8/G9）；wrap 路径无 auto margin 且会截断超宽项（04 G14/G15）；百分比 `gap` 解析为 0（04 G16）；负自由空间不处理 safe/unsafe 对齐（04 G13）；无 `-webkit-box`（04 G46） |
| Flex：`align-self/flex-shrink/flex-basis/order` | ✅ | `flex` 简写展开 grow/shrink/basis（none/auto/initial）；`order` 稳定排序；`flex-shrink:0`→NoShrink。缺口：零 basis 歧义（`flex:0`）、base size 按容器宽而非 max-content 测量、缺「因子和 < 1」规则（审计 04 G5/G6/G7）；固定 `flex-basis` 未加 content-box 的 padding/border（04 G25）；自动最小尺寸在 `overflow:clip` 时也被关闭（04 G24） |
| Flex：`align-content` | ✅ | wrap 多行在剩余交叉轴空间的分布：start/center/end/space-between/around/evenly/stretch |
| Grid：`grid-template-columns/rows`（px/fr/auto/repeat）、`grid-auto-rows/columns`、`gap`/`row-gap`/`column-gap` | 🟡 | 超出模板的项获得按 `grid-auto-*` 定尺寸的隐式轨道。缺口：无 `place-*` 简写与 grid `justify-content`（审计 04 G1/G2、01 H3）；`fr` 因子和小于 1 时填满全部空间（04 G17）；stretch 只作用于行，轨道尺寸没有 base/growth limit（04 G3/G10）；无 `subgrid`（04 G12）；`repeat(auto-fill/auto-fit)` 只支持列且为近似（04 G29） |
| Grid 单元格放置：`grid-column/row`、`span`、`grid-template-areas` | ✅ | 行/列线号（1-based `a / b`）、`span N`、`grid-area`（命名区或 4 线号）；命名区 + 隐含轨道数。限制：仅 `grid-column/row` 简写（不读 `*-start`/`*-end`）；混合「显式一轴 + 自动另一轴」退化为纯 span 自动排布。缺口：无 `grid-auto-flow`（`column`/`dense`）（审计 04 G19）；只定行的条目丢失行号（04 G4）；越过显式网格的负索引不生成前置隐式轨道（04 G40）；`grid-*-start/end` 固定在简写之后应用，不按声明顺序（04 G42） |
| `position: relative` | 🟡 | top/right/bottom/left 偏移；建立包含块。缺口：`%` 与 `calc(%)` 偏移被忽略，`left`/`top` 总是优先于 `right`/`bottom`（审计 03 #15）；折叠的行内 `span` 上（如 `sup{position:relative;top:-.5em}`）偏移被丢弃（03 #7） |
| `position: absolute` | 🟡 | 脱离常规流，相对最近 positioned 祖先的 padding box 定位；`%` 偏移和尺寸相对它解析；`auto` 一侧取静态位置（行内级盒子也支持），`max-width` 在靠右 / 靠下锚定之前收紧。缺口：过约束方程不完整——两侧 inset 同时设置会覆盖显式尺寸，auto margin 不参与求解，`inset:0;margin:auto` 居中失效（审计 03 #6）；auto 尺寸不按 inset 修正后的包含块做 fit-content（03 #3）；显式 0 尺寸被当作「需测量」（03 #16）；静态位置不考虑 margin 折叠与浮动（03 #36）；折叠行内 `span` 内的后代不生成盒（03 #7） |
| `position: fixed` | 🟡 | 文档在开启 `FixedViewport` 的 `ScrollView` 里时相对视口固定（每次滚动重新放置，不撑出滚动溢出）；否则同 absolute。缺口：始终相对视口固定，即使祖先有 `transform`/`filter`/`contain`/`will-change` 本应成为其包含块（审计 03 #11） |
| `position: sticky` | 🟡 | 相对滚动视口（`ScrollView.FixedViewport`）的偏移，受包含块约束。缺口：`%` 偏移、双侧约束与逐轴 scrollport 只做了一部分（审计 03 #35） |
| `overflow: hidden/clip/auto/scroll`（含 `-x`/`-y`） | ✅ | auto/scroll 托管 `ScrollView`，滚动条为覆盖式（不占位，同 macOS 上的 Chrome）。缺口：`hidden` 与 `clip`（及 `auto`/`scroll`）被合并，`clip` 错误地建立 BFC（审计 03 #29）；根 / body 的 overflow 传播不完整（03 #30）；可滚动溢出区域不含绝对定位后代与 transform（03 #38）；缺 `overflow-clip-margin`（03 #64） |
| `visibility: hidden/collapse` | ✅ | 保留布局盒、不绘制（自身 + 子树）。限制：子孙 `visibility:visible` 反显未支持。整棵子树被跳过（审计 01 M22、05 M17） |
| `z-index` | ✅ | 层叠上下文（positioned + z-index、fixed / sticky、opacity < 1、transform、filter、isolation）；positioned 盒子在所属层叠根内按 z 绘制，命中测试反向。缺口：层叠根与 `ClipChildren` 耦合，`overflow:hidden` 被误当作层叠上下文（审计 03 #31） |
| `float` `clear` `columns` | 🟡 | `float: left/right` 与 `clear` 已实现：浮动盒 blockify，由 `FlowLayout` 摆放，BFC 根会避让（Chrome golden `web-float-clear-margin*`）。多列（`columns`、`column-count`、`column-width`）也已实现（golden `web-columns-avoid`）。缺口：块中途的浮动会 flushLine 并拆开 IFC（审计 03 #27）；BFC 避让只探测 1px 条带（03 #28）；浮动没有独立绘制 / 命中阶段（03 #51）；逻辑 `float`/`clear` 不看 direction（03 #47）；无分片 / 分页（03 #57） |

### 交互 / 指针

| 属性 | 状态 | 备注 |
|---|---|---|
| `cursor` | ✅ | 继承；root 层两级声明式解析 —— 显式声明（CSS / `SetCursorShape`）由内向外胜出，否则用 widget 内建形状（链接手型、文字 I 形、Anchor 手型、tooltip）。UA 给 `a[href]` 加 `pointer`；`<button>` 不加（浏览器行为）。限制：GLFW 3.3 只有 6 种标准光标，`not-allowed`/`move`/`grab`/`wait`/`zoom-*`/斜向 resize 退化成箭头；不支持 `url()` 自定义光标 |
| `user-select` | ✅ | 继承（含 `-webkit-` 别名）。`none` 把元素文字移出拖选与剪贴板；`text`/`auto`/`all`/`contain` 复原。控件面即使没声明也不可选。双向：撤掉规则会交还可选性 |
| `pointer-events: none / auto` | ✅ | 继承；在选目标处过滤，所以 hover/focus/tooltip/cursor/drag 看到同一目标。透明元素自己不当目标，但先下钻子元素，于是 `auto` 后代能重新开洞（浏览器行为）。SVG 专用值按「可命中」处理 |
| `scrollbar-color` | ✅ | 继承；`<thumb> <track>` 或 `auto`，作用于 `overflow: auto/scroll` 的滚动条 |
| `scrollbar-width` | 🟡 | `none` 隐藏滚动条（不占位，滚轮 / 键盘 / `scrollIntoView` 照常滚动）；`thin` / `auto` 仍是唯一的滚动条尺寸。非根元素不支持 `scrollbar-gutter`（审计 03 #65） |
| 原生弹出层配色 | ✅ | `<select>` 下拉、datalist 列表与调色板取色顺序：可继承的自定义属性 `--popup-background` / `--popup-color` / `--popup-border` / `--popup-accent` → 打开它的元素自身的 `background-color` / `color` / `accent-color` → 主题。`title` 提示从根元素读 `--tooltip-background` / `--tooltip-color` / `--tooltip-border`（缺省回落到 `--popup-*`） |

### 选择器 / 变量 / at-rules

| 特性 | 状态 | 备注 |
|---|---|---|
| 标签 / `.class` / `#id` / `*` | ✅ | |
| 属性选择器 `[a]` `=` `^=` `$=` `*=` `~=` `\|=` | ✅ | 支持大小写不敏感标志 `i` |
| 组合器（后代 / `>` / `+` / `~`） | ✅ | 右到左匹配 |
| `:hover` `:focus` `:active` | ✅ | `focus-within` 归一为 focus |
| `:focus-visible` | ✅ | 跟随输入方式：键盘焦点（Tab、获焦后按键）显示，点击不显示；程序设焦点（`RequestFocus`、`autofocus`）在最近一次输入不是指针按下时显示——新窗口上的 autofocus 显示，点击回调里调用的 `focus()` 不显示。不会让按钮因此接受点击取焦。出现在非主体复合选择器上时等同 `:focus`。在 `<input>` / `<textarea>` / `<select>` 上，作者写的 `:focus` / `:focus-visible` 背景、边框和文字颜色会替换原生焦点框。缺口：在非主体 compound 上降级为 `:focus`（审计 02 M06） |
| 祖先/兄弟状态触发后代（`.row:hover .del`、`.a:hover ~ .b` 等） | ✅ | 由选择器点名的那个元素的状态驱动盒装饰 / 文字色 / `visibility`。触发器精确发现；payload 按当前活跃触发器组合计算。限制：`display:none`→揭示未支持；一条规则带两个非主体状态 compound 不发现触发器 |
| `:root` `:first-child` `:last-child` `:only-child` `:nth-child(An+B)` `:not(simple)` | ✅ | |
| `:nth-of-type(An+B)` | ✅ | 按同 tag 计数 |
| `:checked` `:disabled` | ✅ | 属性驱动 + 运行时实时联动：勾选 / 切换单选或 `El.SetDisabled(bool)` 会同步属性并触发作用域 restyle，使 `:checked`/`:disabled`（含 `:has(:checked)` 等）即时重级联。缺口：交互会反写 `checked` 内容属性（审计 02 M08）；`:disabled` 对任何带 `disabled` 属性的元素成立（02 M03） |
| `:enabled` `:required` `:optional` `:read-only` `:read-write` | 🟡 | 属性驱动。`:enabled`/`:required`/`:optional` 只作用于表单控件；`:read-only` 按规范匹配一切非用户可改元素；`:read-write` 只匹配可编辑控件。`:placeholder-shown` 已有，但读取 `placeholder`/`value` 属性，用户输入不会更新它（审计 02 H05）。`:valid`/`:in-range`/`:user-valid` 恒真，`:invalid`/`:out-of-range`/`:user-invalid` 恒假（02 M09）；缺 `:indeterminate`/`:default`（02 L10）；缺 `:target`/`:open`/`:modal`/`:state()`（02 M10/M11/M22） |
| `:nth-last-child(An+B)` `:empty` `:has()` | 🟡 | `:has()` 支持带 `>`、`+`、`~` 的相对选择器（`dom.go`），但每次匹配都遍历整棵子树 / 后续兄弟（审计 02 H07），失效范围过宽（02 H03/H09）。缺 `:nth-child(An+B of S)`（02 M04）；`:scope` 恒真（02 H02）；`:dir()`、`:lang()`、`:root` 为近似（02 M01/M12/L07） |
| `::before` `::after` | 🟡 | 生成 `content` 文本（叶 / 行内元素折进同一 InlineBox）。`content` 支持引号字符串 + `attr(name)` + 拼接，`counter()` / `counters()`（含计数器样式）与 `open-quote`/`close-quote`。限制：带块级子元素的元素上不生成；无生成盒的完整盒模型。缺口：只按静止态计算，`:hover::after` / `:focus::before` 不生效（审计 02 H06） |
| `::marker` | ✅ | `color`、`font-*`、`content`（含 `counter(list-item)`） |
| `counter-reset` / `counter-increment` / `counter-set` | ✅ | CSS Lists 3 作用域，隐式 `list-item` 计数器（由 `ol`/`ul`/`menu` 重置），作用于元素及 `::before`/`::after` |
| 其他伪元素（`::first-line`…） | ❌ | 解析但不生成。`::selection`、`::first-line`、`::backdrop` 只识别名字（审计 02 M16）。`::placeholder` 会生成，但只应用 `color`/`opacity`，且只有静止和 focus 状态（02 M15） |
| CSS 变量 `--x` / `var(--x, fallback)` / `:root` | ✅ | 继承 + 递归解析（深度上限 16）。Go 侧用 `ComputedStyle.Var` 读取。缺口：循环引用可被 fallback 救活（审计 01 M3）；`var()` 替换没有 token 边界（01 M15）；缺 `env()`（01 H2） |
| CSS 全局关键字 `inherit` / `initial` / `unset` / `revert` | 🟡 | 作用于所有属性；`revert` 按 `unset` 处理。简写中混入其他值时整条声明按无效丢弃。缺口：缺 `revert-layer`，`revert` 实为 `unset`（审计 01 H5/H9）；`inherit` 复制父元素指定值字符串，`em` 会按子元素重算（01 M11）；缺 `all` 简写（01 H4） |
| 自定义属性与自定义元素 | ✅ | `RegisterProperty(name, PropertyDef{Inherited, Initial})` 让任意属性名可经 `ComputedStyle.Property` 读取（`inherit` / `initial` / `unset` 的解析与内置属性一致）；`RegisterElement(tag, ElementDef{Create, Apply})` 让自定义标签承载一个原生 widget，`Apply` 在每次 restyle 后把计算样式映射到它上面。逐元素版本是 `El.SetOnStyle` |
| 简写 `font` `flex` `inset` | 🟡 | 缺 `place-content`/`place-items`/`place-self` 与 `all`（审计 01 H3/H4）；Blink 149 个带 longhands 的简写中只消费 54 个（01 M27）。无效声明解析期不丢弃，也无法回退到更早的有效值，`color:red;color:bogus` 会丢掉 red（01 H7） |
| `@media` | 🟡 | `min-width`/`max-width`（`and`、screen/all/print）在解析时对视口求值；匹配块扁平进样式表。**非实时**：引擎不随 resize 重算（由宿主重新渲染）。支持 level-4 范围语法（`width >= 600px`）与 `hover`/`pointer`/`prefers-*` 特性，对固定环境求值（桌面、亮色、精细指针）。缺口：无三值逻辑，正方形视口被判为 landscape，`prefers-color-scheme` 恒为 light（审计 01 M21）；视口单位对所有声明（含字符串与自定义属性）改写（01 M9） |
| `@font-face` `@import` `@supports` | 🟡 | `@supports` 会求值，但几乎恒为真（只排除 4 个前缀），JS 的 `CSS.supports()` 恒为 false（审计 01 M7、06 #1）；`@font-face` 描述符被收集，字体由宿主加载（01 M26、05 M32–M35）；`@import` 由宿主用正则解析，`layer()` 导入会丢整张表（01 M8）。`@container` 尺寸查询、`@layer`（扁平 rank，01 M6）与 `@property`（不校验 syntax，01 M24）可用；`@scope` 与 `@starting-style` 被丢弃（01 M25、05 M15） |
| `@keyframes` | ✅ | （含 `-webkit-`）见 `animation` |
| `!important` / 级联优先级 / 内联 style | ✅ | UA < author < inline，important 跨层。缺口：`!important` 下层序不反转，层名扁平（审计 01 M6）；UA 的 important 低于作者的 important（01 L1） |
| 运行时换样式表 `StyleEngine.SetCSS` | ✅ | 重解析并全量 Restyle，树原地重级联 —— 主题切换钩子（换一套 `:root` 变量即可）。`RenderResult.Engine` 暴露静态渲染的引擎 |
| 颜色：hex 3/6/8、`rgb()`/`rgba()`、`hsl()`/`hsla()`、具名色全集 | 🟡 | `hwb()`、`lab()`、`lch()`、`oklab()`、`oklch()`、`color-mix()`、`light-dark()` 已实现（`color4.go`）。缺口：`rgb()` 解析宽松，无法解析的分量按 0 计（审计 05 H01）；`color-mix()` 不论 `in <space>` 都按 sRGB 插值（05 M23）；无 `color()`（05 M24）、系统颜色（05 M25）、相对颜色语法（05 M50）；无 gamut mapping（05 L21）；`light-dark()` 在解析期取亮色分支，缺 `color-scheme`（05 M26）；`hsl()` hue 被截断且只认 `deg`（05 L04） |
| 长度：px/em/rem/pt/%/无单位/`calc()`/`min()`/`max()`/`clamp()` | 🟡 | `vw`/`vh`/`vmin`/`vmax`（及 `s`/`l`/`d` 变体）、`ch`/`ex`（读取真实字体 metrics，`ic`/`cap` 为近似）与容器单位（`cqw` 等）已支持（`viewport_units.go`、`font_units.go`）。缺口：缺 `cm`/`mm`/`in`/`pc`/`Q`（审计 01 L4）与 `rex`/`rch`/`lh`/`rlh`（01 M18）；无单位的非零数字按 px（01 M2）；`calc()` 无类型检查（01 M16）；`clamp()` 在 min > max 时偏向 max（01 L2）；`cqh`/`cqb` 回落到视口高（01 M19） |
| `transition` / `animation` | 🟡 | 分项与简写；缓动（cubic-bezier、steps、关键字）、延迟、次数、方向、fill-mode；可动画属性：`opacity`、`transform`（矩阵插值）、`background-color`；事件经 `StyleEngine.SetAnimationEventHandler`（transition run/start/end/cancel、animation start/iteration/end/cancel）。缺口：可动画属性只有 3 个（审计 05 H12）；过渡触发比较 17 个属性的指定值字符串，继承或 `var()` 引起的变化不触发（05 H13）；动画不在级联中（01 M10）；关键帧内的 `animation-timing-function` 被忽略（05 M14）；缺 `linear()` 与 `steps()` 的 jump-none/both（05 L07） |

---

## 3. 事件与交互

| 能力 | 状态 | 备注 |
|---|---|---|
| 点击 `onClick` | ✅ | `OnClickEvent` 额外给出位置、按键、修饰键、点击次数与 `PreventDefault`（阻止 submit 按钮提交、链接跳转、file / color 输入打开选择器）。在元素上按下、拖到别处松开不算点击（pointerup 照常触发）；同时包含按下点和松开点的祖先会收到点击 |
| 点击冒泡 / `stopPropagation` | ✅ | click、dblclick、contextmenu 按 Chrome 冒泡：祖先的 handler 由内向外依次执行，且在整轮 pointerup 冒泡之后（dblclick 在 click 之后单独冒泡一轮）；键盘激活 / `El.Click()` 发出的合成 click 同样冒泡。停止方式：`PointerEvent.StopPropagation()`（在 `OnClickEvent` 里调用；只停 click，不停 release），或用 `El.SetStopClickPropagation` / DSL `StopClickPropagation()` 声明屏障（覆盖 click、dblclick、contextmenu）；`HearsNestedClicks()` 声明外层 handler 有意接收子元素冒泡上来的点击（审计会跳过它）。默认动作（表单提交、label 激活、链接）在分发结束后执行一次，由路径上最内层有默认动作的元素执行，除非有 handler 调用了 `PreventDefault`。审计：`QUI_DEBUG_CLICKS=1`（或文件路径）或 `h.AuditClicks(fn)`，按源码行列出一次点击会触发两个元素 handler 的位置（`htmlcss.AuditClickNesting`）。表单控件上的 contextmenu 仍由控件自己的 handler 独占 |
| `onPointerDown` / `onPointerMove` / `onPointerUp` | ✅ | 位置（窗口 + 元素局部）、按键、修饰键、点击次数；返回 true 即消费。按下会捕获指针，移出元素后仍收到移动与松开 |
| 右键 `onContextMenu` | ✅ | 回传窗口坐标，可锚定菜单 |
| `<a href>` 导航 | ✅ | 元素本身或折叠 span 均可点。`StyleEngine.SetLinkHandler` 优先决定（应用内路由，如 `#/settings`），两种情况下拿到的都是 `<a>` 元素本身；未设置时只有 `http(s)` 与 `mailto` 交给系统打开，其他协议与相对 / 片段链接什么也不做。链接上的作者点击处理器拥有这次点击 |
| `:hover`/`:active` 盒装饰 | ✅ | button 无 author 规则时有内建 darken/press |
| `:hover`/`:focus`/`:active` 改文字色 + text-decoration | ✅ | 独立元素与折叠行内链接均可。限制：状态改 `font-weight`/`size` 会重排，未在 draw 时应用 |
| `:focus` / `:focus-visible` 盒样式 | ✅ | focusable 盒子会禁用子 Label 选择以抢焦点 |
| 输入 `onInput` / 回车 `onSubmit` | ✅ | input/textarea |
| checkbox `onToggle` / select `onChange` | ✅ | 用户切换会同步 `checked` 属性 + relink `:checked` |
| `<form>` 提交 `onFormSubmit` | ✅ | `SetOnFormSubmit(map[string]string)`；回车 / submit 按钮触发，收集具名控件值 |
| `onMouseEnter` / `onMouseLeave` | ✅ | 每次进出各触发一次（窗口按命中路径 diff 合成，DOM mouseenter/leave 语义、不冒泡） |
| `onDoubleClick` | ✅ | 两次左键释放在 400ms + 5px 内合成；顺序 click→click→dblclick |
| `onWheel` | ✅ | 收 `(dx, dy)`；返回 true 才消费，否则外层 ScrollView 继续滚动（等价于不调 preventDefault）。冒泡阶段，内层优先 |
| `onKeyDown` / `onKeyUp` | ✅ | 收 `qui.KeyEvent`，返回 true 消费。元素自己持有焦点（声明 key handler 即变可聚焦），或事件从聚焦的后代冒泡上来。disabled 元素吞键 |
| `onFocus` / `onBlur` | ✅ | 在焦点跃变上各触发一次 |
| 跨 widget 文本选择 | ✅ | Label + InlineBox 实现 `TextSelectable` |
| 剪贴板复制（纯文本 + HTML flavor） | ✅ | 图片内联 data URI；列表重建 `<ol>/<ul>`；表格重建 `<table>`（HTML→Docs/Word 真表格；plain→TSV 供 Sheets）。混排选区各自成结构、按文档顺序。选区坐标归一到包围盒。限制：单元格内嵌套列表 flatten 成 `<br>`；整块选区里跨行/跨列合并单元格为近似 |
| 拖拽重排 Drag & Drop | ✅ | Draggable/DragHandle/OnDrop/OnDragOver，paint-only Transform 反馈 |
| 系统文件拖放到元素 | ✅ | `OnFileDrop(paths)`；窗口级 `SetOnFileDrop` 只收到没有元素接住的拖放 |
| 粘贴钩子 | ✅ | `OnPaste(text) bool` 在元素内先于获焦输入框拦截 Cmd/Ctrl+V |
| `<canvas>` 绘制 | ✅ | `SetCanvasDraw`，或带计算样式的 `SetCanvasPaint` / `h.Canvas`（`ctx.Color`、`ctx.Font`、`ctx.Style.Var`） |
| `app-region: drag / no-drag` | ✅ | 可继承（Electron `-webkit-app-region` 别名）；`drag` 声明在标题栏条上，整个子树可拖窗，`no-drag` 子元素挖回来。落到 `Window.BeginWindowDrag()`。只在 `Window.SetTitlebarStyle(qui.TitlebarOverlay)` 的窗口有意义；不支持的平台退化为普通按下 |
| 键盘焦点 / Tab 循环 | ✅ | 框架层；控件编辑走 backing widget。可选中的文字能点击聚焦（用于复制），但不是 Tab 停靠点。`El.RequestFocus()` 可以用代码设置焦点；`tabindex` 调整顺序 |
| `scrollIntoView` | ✅ | `El.ScrollIntoView(block)`——`ScrollBlockNearest` / `Center` / `Start` / `End`，外加 `CenterIfNeeded`（WebKit 的 `scrollIntoViewIfNeeded`）；由内向外滚动所有外层 `overflow:auto` 元素，按内容边界截断 |
| HTML `disabled` 属性 | ✅ | 禁用 backing 控件；`El.SetDisabled(bool)` 运行时切换并 relink `:disabled` |
| HTML `title` 属性 → hover tooltip | ✅ | restyle 时推到 widget `SetTooltip`；折叠进行内元素无独立 widget |
| HTML `hidden` 属性 | ✅ | 按 UA 规则实现（tier 0 的 `display:none`），作者 CSS 可覆盖。静态 `Render` 下命中 display:none 的编译期剪枝 |
| `autofocus` | ✅ | 元素首次挂载时聚焦一次，表单元素会聚焦到它的编辑控件；在 portal 里同样有效 |
| `tabindex` | ✅ | 任意整数都让元素可聚焦（点击、`RequestFocus`、接收按键）；Tab 顺序同 HTML——正值优先、升序（相同值按文档顺序），然后是 `0` 和原生可聚焦元素按文档顺序；负值只能点击/代码聚焦，Tab 跳过。点击 tabindex 元素里的文字聚焦的是该元素（点击时判定，之后新增的行同样生效）。用在表单控件上时调整/移除其 backing 控件的 Tab 停靠。带 tabindex 的 `overflow:auto` 元素只算一个焦点目标：内部 ScrollView 让出焦点，元素自己用方向键滚动。非整数值忽略。DSL：`h.Div().TabIndex(0)` |
| `contenteditable` / `designMode` | ✅ | 光标、鼠标 / 键盘选区、直接写入真实文本节点、回车分块（`<div>`）、Shift+回车 `<br>`、⌘B/I/U、撤销重做、纯文本剪贴板、输入法组字（只有可编辑区域接输入法）。宿主拿到编辑回调后派发 `beforeinput`/`input` 并同步 DOM Selection。限制：列表内回车 / 退格无特殊处理，光标处格式不自动取消 |
| `accesskey` / `minlength` / `pattern` / `rows` / `cols` / `inputmode` / `spellcheck` | ❌ | 不读取 |
| `label[for]` 点击聚焦控件 | ✅ | toggle / select / focus |
| AX 角色（button/link/textbox/img/list/heading…） | ✅ | `El.Role()` + `AccessibleName()`，agent 可寻址 |

---

## 4. 已知缺口

按桌面应用需要它的高频程度分组。

**高价值（原生 + 日常）：** 随用户输入变化的 `:placeholder-shown`，以及 `:valid`/`:invalid`/`:indeterminate`/`:default`（都需要「值变化 → 作用域 restyle」钩子；`::placeholder` 已有，但只支持 color/opacity）；`::selection`；`-webkit-line-clamp`；`place-*` 简写、`all`、`env()`；`scroll` 与 `change` 事件；`minlength`/`pattern`/`rows`/`cols`/`inputmode`/`spellcheck` 属性。

**中价值：** grid `justify-content`、`grid-auto-flow`、`subgrid`；flex/grid 的 `baseline` 对齐与 `*-reverse` 方向；`width`/`height` 上的 `min-content`/`max-content`/`fit-content`/`stretch` 尺寸关键字；`@media` 实时重算与真实的 `prefers-color-scheme`；`color-scheme`；`color()` 与 gamut mapping；文本抛光（`tab-size`、`font-variant-caps`/`-numeric`、`text-wrap: pretty`、`break-spaces`）；`background-attachment`、多层 `background`/`mask`、`repeating-radial/conic-gradient`；更多可动画属性与 `@starting-style`；`@scope`；`:target`、`:dir()`、`:nth-child(of S)`；宿主 `ResourceLoader` 之外的远程图片 URL / `srcset`；滚动与 resize 抛光（`resize`、`appearance`、`overscroll-behavior`、`scroll-behavior`、scroll-snap）；`<select multiple>`/`size`；原生日期 / 颜色选择器；`<a target>`/`download`。

**结构性缺口**（跨模块，来自各报告第 4 节；修好它们会关闭上面许多行）：以 0 作「未设置」的长度哨兵与级联期的百分比解析（03 #1/#5/#10）；声明在解析期不校验（01 H7）；没有统一的属性元数据表（01 M23）；交互态 variants 模型（02 H11）；restyle 重走整棵子树（02 H10）；CSSOM 读取原始指定值而非 computed / resolved 值（06 #7/#20）。

**明确不做：** `writing-mode`；`mix-blend-mode`；真正的 3D `transform`；引擎本身的 `<iframe>`（由宿主注册，或走 `webview`）；widgets 里的 Shadow DOM / `<template>` / `<slot>`；`content-visibility`/`will-change`。

---

## 5. 后备控件契约

htmlcss 通过 `widgets.Box`、`Label`、`InlineBox`、`Rule`、`Input`、`TextArea`、`CheckBox`、`Select`、`ScrollView`、`Image` 渲染（`reactive/html` 还会用 `MenuItem`/`ShowContextMenu`）。这些 API 是稳定契约 —— 改动会悄悄破坏 CSS 渲染。改动后运行 `go test ./htmlcss ./reactive/...`。
