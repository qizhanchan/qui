# RFC 0008：提升 agent 调试效率——控件视图与文档视图分开

| | |
|---|---|
| 状态 | E0–E3 已实现（2026-11-25，未提交），见第 7 节；E4–E6 未开始 |
| 前置 | RFC 0001（CDP 形态协议） |
| 涉及 | `protocol_agent.go`、`protocol_dom.go`、`inspect_*.go`、`htmlcss/inspect.go`、`htmlcss/protocol.go`、`agent/targets.go`、`cmd/qui-agent`；q-browser 只涉及 target 信息和日志转发 |
| 范围 | **只优化现有 agent 调试的效率**：更少的调用次数、更小的输出、更准的错误、不再需要协议外的工具。完整 CDP 语义（Runtime / Network / Debugger、Playwright 兼容）是 q-browser 后续的事，不在本 RFC |

---

## 1. 目标

agent（Claude Code、Codex 等）调试 qui 应用时，成本主要花在三件事上：

1. **token**：一次调用的输出太大，或者大量是噪音；
2. **往返次数**：拿到一个答案要连续调用好几个方法，或者出错后要猜下一步；
3. **跳出协议**：协议给不出答案时，就得去用 `qb-dump`、`qb-shot -rects`、`rects.js`、`QB_DEBUG_*`，或者加 `println` 后重新编译。

延迟不是瓶颈：实测各种调用都在 30–65ms。

本 RFC 的做法是：**同一个协议、同一个 target 模型，读取时明确分成两种视图**。

- **控件视图**：widget 树。用来调引擎本身，比如布局、绘制、命中测试、合成。
- **文档视图**：htmlcss 的元素树，加上 CSS。用来调用 HTML+CSS 写的界面，以及和 Chrome 做对照。

两种视图共用同一套 nodeId，可以互相跳转。

## 2. 实测（2026-11-25，headless q-browser + `qui-agent`）

测试脚本按顺序调用一组读取方法，记录每次的输出字节数、行数和耗时。页面选了两个：go.dev（轻）和 github.com/golang/go（重）。

| 调用 | go.dev | github.com/golang/go |
|---|---|---|
| `snapshot` | 16.9 KB / 332 行 | 18.3 KB / 389 行 |
| `snapshot -all` | 38.6 KB | **1.01 MB**（单行最长 822 KB，是一段 `<style>` 的全文） |
| `snapshot -json` | 758 KB | **4.4 MB** |
| `html` | 32 KB / 8 行 | **998 KB / 6 行** |
| `DOM.getDocument {depth:-1}` | 760 KB | **4.8 MB** |
| `Accessibility.getFullAXTree` | 297 KB | 1.6 MB |
| `styles <一个 h1>` | 3.9 KB / 179 行 | 6.5 KB / 276 行 |
| 耗时 | 25–48 ms | 33–65 ms |

除了大小，还观察到下面这些问题：

| # | 现象 | 后果 |
|---|---|---|
| O1 | q-browser 的页面在 `window-2` 里，它的 target 信息是 `type:"iframe"`、`title:""`、`url:"qui://window-2"`。`qui-agent` 默认连的是 `window-1`（浏览器外壳）。在外壳上执行 `click 'a.Primary'`，返回 `no_match`，提示是「重新 snapshot 调整选择器」 | agent 会去改选择器，而真正的原因是连错了窗口。提示把它引向了错误的方向 |
| O2 | github 页面上，`wait-ready` 返回了 `readyState:"complete"`，但这时标签标题还是 "New Tab"，页面内容是空的 | 「就绪」只表示窗口空闲，不表示文档已经加载完。agent 以为页面就绪，接着拿到一棵空树 |
| O3 | `click 'a:has-text("Issues")'` 返回 `modal_blocked`，`blockingPath:"htmlcss.El"`；同一时刻的 snapshot 里没有任何 `layer=modal`。读代码发现，`assertReachable`（`inspect_actions.go`）只要目标中心点的命中结果不在目标子树里，就报 `modal_blocked`，**任何遮挡都会报成 modal** | 原因被误标；不知道是哪个元素挡住了点击，也没有办法去关掉它 |
| O4 | 网页上的 snapshot 是 AX 视角：`<ul>` 显示成 `listbox`；按钮没有名字，名字挂在 `#text` 子节点上（github 首屏 9 个按钮里有 5 个是这样）；有 `pagehost/scrollview` 这样的管道节点；名字两端的空白不裁剪（`" An open-source … "`）；**没有 tag 和 class** | agent 没办法把 snapshot 里的一行转成 CSS 选择器，也没办法对上源码里的类名，只好再调一次 `DOM.describeNode` 或 `html` |
| O5 | `styles` 输出是缩进的 JSON，字段名直接是 Go 的（`Bottom/Left`、`X/Y/W/H`，而 `describeNode` 用的是 `x/y/w/h`）；`computed` 只列出级联设置过的属性，而且是**指定值**（`font-size: 2.45rem`、`margin: 1rem 0`），不是像素；不显示继承来的值 | 「这个元素实际多大的字号、从哪里继承的」要自己换算；一个元素就要 4–6 KB |
| O6 | `html` 里 `<head>` 是空的，内联 `<svg>` 的子节点被丢掉；输出是一整行，没有子树、深度或大小限制 | 读不到样式表和脚本，也没法只看一个局部 |
| O7 | 和 Chrome 做对照仍然要靠协议外的工具：`qb-shot -rects` 和 `chrome.mjs rects` 各自往页面注入 `rects.js`；`qb-dump` 看后备控件；网络、控制台、CSP 等信息要开 `QB_DEBUG_*` 重启 | 纯 htmlcss 应用（没有 JS）根本用不了 `rects.js`；每查一类问题就要换一个工具 |
| O8 | 从一个 DOM 元素出发，看不到渲染它的控件（`InlineBox`、`ScrollView`、表单后备控件），也看不到它们的测量尺寸、`PaintBounds` 和裁剪 | 布局、绘制类问题只能离线跑 `qb-dump`，或者加 `println`（`docs/debugging.md` 第 4 步） |

## 3. 设计

### 3.0 原则

后面每一条设计和第 6 节的每个决议，都从这五条推出来。它们的优先级排在「省 token」之前：输出小但错，比输出大但对更糟。

1. **不静默丢信息。** 任何被省略、折叠、截断的内容，都在原位置留一行标记，写明省了什么、有多少、用什么参数能拿到（通常是 `root=@N`）。agent 永远能区分「没有」和「没显示」。
2. **agent 的动作和真实输入走同一条路径。** 能不能点到、点到的是谁、键盘被不被 modal 挡住，都和真实鼠标键盘的判定一致，不能更严，也不能更松。动作不自动改换目标、窗口或点击位置。
3. **一份数据，多种渲染。** 文本格式只是 JSON 结果的一种渲染，信息不多也不少。字段名统一用 CDP 风格的小写（`x/y/w/h`、`top/right/bottom/left`）。
4. **节点身份唯一。** 任何视图里拿到的 `@N`，在任何方法里都指同一个节点。视图只决定展示什么，不决定身份。
5. **坐标空间写明。** 所有几何量默认是 target 窗口的逻辑像素。文档坐标只出现在明确标出的地方（`DOM.getRects` 的默认值，为了对齐 Chrome 探针），并且输出头部注明坐标空间。

### 3.1 两种视图

| | 控件视图 | 文档视图 |
|---|---|---|
| 节点 | 每个 widget，管道控件也在 | 每个 htmlcss 元素和文本节点；管道控件折叠掉 |
| 每行显示 | `Type#id [ref] bounds` + 布局 / 绘制信息 | `tag#id.class[关键属性] "文本" [ref]` + 状态 |
| 选择器 | 控件语法（`[role=][name=]`、`@N`、`#id`） | CSS（现在就是这样） |
| 用途 | 布局、绘制、命中测试、合成 | 结构、样式、和 Chrome 对照 |
| 现状 | 只能间接从 AX snapshot 和 `qb-dump` 看到 | 由 AX 树投影而来，有 O4–O6 的问题 |

AX snapshot（现在的 `Agent.snapshot`）保留，作为第三种视图，也是**原生应用**的默认视图。对 htmlcss 内容，默认改成文档视图。

不引入新的 target 模型，仍然是「一个窗口一个 target」。视图只是读取方法上的一个参数。

### 3.2 Target：让 agent 不再连错

O1 对应的修复：

- **target 信息由内容提供。** 页面窗口（`PageHost`）的 `title` / `url` 取自它的文档，由宿主通过钩子填写，qui 只定接口。`type` 从 `iframe` 改为 `page`：从 agent 的角度看，它就是一个顶层文档（q-browser 里真正的 `<iframe>` 和父文档在同一个页面窗口里，不是单独的 target）。页面窗口带上 `parentId`（显示它的那个窗口）；宿主窗口带上 `qui.childTargets`，并标出其中哪个正在显示（`active`）。
- **默认 target 有一条明确的规则。** 不传 target 时：进程里只有一个应用窗口，就选它；**如果这个窗口正好显示着一个页面窗口，就选那个页面窗口**。有多个应用窗口时仍然报 `ambiguous_target`，不替调用方挑（原则 2；这也是 RFC 0001 已有的规则）。选中的是谁写在每次结果的头部（snapshot 的第一行、错误的 `data.target`）和 `Target.getTargets` 的 `default: true` 上。规则在 `agent` 里实现，CLI 和 MCP 共用。
- **没匹配到时查一遍所有窗口。** 选择器在当前 target 上 `no_match` 时，在进程里所有可寻址的 target 上只读地再匹配一次，包括页面窗口和 OS 弹出窗口（窗口内的 overlay 本来就在当前窗口的树里）。如果别处能匹配，错误里带上 `data.matchesIn: [{target, count, title}]`。**只提示，不自动改到那个窗口去执行**（原则 2）。

### 3.3 就绪：等文档，不只等窗口

O2 对应的修复：htmlcss 给每个文档定义统一的 `readyState`（`loading` / `interactive` / `complete`，含义与 HTML 规范相同），`Agent.waitForReady` 的定义改为：

> **窗口已完成首次布局和绘制，窗口里每个文档都是 `complete`，并且已稳定：布局不脏、没有排队的任务、没有会结束的动画在进行。** 无限循环的动画（CSS `iteration-count: infinite`，通过 `PerpetualAnimator` 识别）和单纯的重绘不算：它们永远不会结束，等它们就永远就绪不了。等画面完全静止是 `waitForIdle` 的事。

这个定义对所有应用都一样，区别只在 `readyState` 怎么推进：

| 文档来源 | `interactive` | `complete` |
|---|---|---|
| `htmlcss.Render` / `RenderDoc`、reactive/html 挂载 | 元素树建好、首次样式计算完 | 再加上 htmlcss 自己发起的资源（图片、`@font-face`）全部结束（成功、失败或超时） |
| q-browser 页面 | 宿主报告解析完成（`DOMContentLoaded`） | 宿主报告 `load` 事件已触发 |

- 宿主开始一次新导航时，把文档标回 `loading`。这样「点击链接后 `wait-ready`」自然就会等到新页面加载完，不需要额外的 URL 参数。
- 不等网络空闲：页面里的统计、长轮询请求可能永远不会结束，`load` 才是稳定的完成点，和 Chrome 一致。
- 返回值和超时错误里都带上 `documents: [{url, readyState, pendingResources:[…]}]`，超时时能看出卡在哪个资源上。
- 另外提供 `wait-ready -url-contains X`：等到 URL 符合、并且就绪。用于「导航目标可能被重定向」的场景。

### 3.4 文档视图的 snapshot

O4 对应的修复：`Agent.snapshot {view:"dom"}`（`qui-agent snapshot -dom`）。htmlcss 窗口默认使用它。

```
# window-2 page "GitHub - golang/go" https://github.com/golang/go 1280x783 scrollY=0/4210 coords=window
- header.AppHeader [ref=@31]
  - div.AppHeader-globalBar > nav[aria-label=Global] [ref=@38]
    - button.HeaderMenu-link "Products" [ref=@42] [haspopup]
    - a.HeaderMenu-link[href=/pricing] "Pricing" [ref=@544]
- main#repo-content [ref=@600]
  - a.prc-UnderlineItem[href=/golang/go/issues] "Issues 5k+" [ref=@641]
  - section.Footer [ref=@900] [offscreen]
    … 214 elements, 9.8 KB (snapshot root=@900)
# hidden: 3 subtrees (display:none) — snapshot -all
```

规则：

- **默认输出整个文档里渲染出来的元素**，视口外的也在，标 `[offscreen]`。`-viewport` 只列视口附近，作为可选的过滤。理由见第 6 节决议 1。
- 每一行都可以直接抄成 CSS 选择器：tag、`#id`、最多 2 个 class（多出的写成 `+3`），再加上少量关键属性（`href`、`type`、`name`、`aria-label`、`role`、`data-testid`）。
- **元素一个不丢**。只有一个子元素、自己没有文字也不能交互的包装元素，不单独占一行，而是和子元素合并成一行，用 `>` 连起来（`div.AppHeader-globalBar > nav[…]`）。这样层级关系保持准确，组合选择器照着写就对；行内每一段都可以用 `@N` 单独寻址（`describeNode` 能列出合并链上的 ref）。
- 文字是元素自己的可见文本，按 CSS 的规则折叠空白，超过 80 字时截断并注明原长度。没有名字的按钮直接取子文本做名字，不再单独列 `#text` 子节点。
- 不出现在这一视图里的东西：管道控件（它们不是元素，在控件视图里看）；`<style>`、`<script>`、`<template>` 的内容只显示为一行 `style (12.4 KB)`，全文用 `html` 看；`display:none` 的子树默认在末尾汇总计数，`-all` 时按原位置输出并标 `[hidden]`。
- 超出字节预算（3.6）时，从最深、最靠后的子树开始折叠成 `… N elements (snapshot root=@N)` 的标记行，直到放得下。哪些被折叠由树的位置决定，不由视口决定，同一个页面状态每次的结果一样。
- 头部一行写出文档的 URL、标题、滚动位置和坐标空间，省掉一次 `getLayoutMetrics`。
- 数据源：文档视图（以及 `html`、`DOM.getDocument`）改为直接遍历 El 树，AX 树只用来附加 role 和状态。理由见第 6 节决议 5。

### 3.5 控件视图与跨层桥

O8 对应的修复，相当于在线版的 `qb-dump`：

- `Agent.snapshot {view:"widget", root}`：以 root 为根的控件子树，每行是 `Type#id [ref] x,y wxh` 加上和布局相关的字段：使用的布局引擎、preferred size、约束、测量缓存是否命中、`PaintBounds`（和 bounds 不同时才显示）、裁剪、是否独立合成层、dirty 位。
- `DOM.describeNode` 和文档视图的每一行都可以跳到对应的控件：`Agent.explain {target}` 对一个元素给出「元素 → 后备控件链 → 每层的尺寸、裁剪、绘制范围」，以及计算样式里与盒子相关的那几个值。比如 go.dev 上「按钮阴影底边被截掉」那个问题，用一次调用就能看出原因是 `InlineBox` 的 `PaintBounds` 没有把阴影算进去。
- 反向：控件视图里属于某个元素的控件，会标出 `el=@641`。

### 3.6 输出预算（所有读取方法）

O3、O5、O6，以及第 2 节表里的大小问题，对应的修复：

- 统一的 `maxBytes` 参数，默认 64 KB（MCP 工具默认 32 KB）。超出时**在结构边界上截断**（树按行、按子树截，不切断 JSON），并返回 `truncated:true` 以及具体怎么缩小的提示（`pass root=@N`、`depth=3`、`-all`）。
- 所有文本字段（AX 名字、DOM 文本、属性值）单独有一个截断长度（默认 200 字），被截断时注明原长度。`<style>`、`<script>` 的内容默认不输出。
- `html {root, depth, pretty, maxBytes}`：可以只看子树、限制深度、缩进输出。`<head>` 里的 `<link>`、`<style>`、`<script>` 输出标签和属性，内容只给出长度；内联 svg 保留它的子节点。
- `snapshot -json`、`DOM.getDocument`、`getFullAXTree` 都受上面的预算约束。CDP 客户端（DevTools 前端）连接时不受影响：只有通过 `/rpc` 和 MCP 调用才应用默认值。

### 3.7 样式：直接回答「为什么」

O5 对应的修复：`CSS.getNodeStyles` 改成以文本为主（`qui-agent styles`），JSON 形式保留，但字段统一用小写的 `x/y/w/h` 和 `top/right/bottom/left`。

```
a.prc-UnderlineItem "Issues" @641   border-box 134.8,128 132.1x32   display:inline-flex
font-size      14px      ← .prc-UnderlineItem { font-size: var(--text-body-size-medium) }  = 0.875rem
color          #1f2328   ← inherited from nav.prc-UnderlineNav @630 (.prc-UnderlineNav { color: … })
padding        0 8px     ← .prc-UnderlineItem
  ✗ padding: 0 16px     .UnderlineNav-item (0,1,0)  lost to (0,1,0) later in sheet
```

- 新增参数 `props:[…]`，只看指定的属性，这是最常见的用法。不传的时候列出所有非默认值。
- 每个属性给出**使用值**（像素、解析后的颜色），后面跟赢下的声明和它的来源：选择器、样式表、`var()` 的展开结果；值是继承来的时候，写明来自哪个祖先。
- 输输掉的声明列在下面，标出输的原因：优先级、出现顺序、`!important`、`@layer`、媒体条件不成立。
- 新增 `forceState: ["hover","focus"]`：在不移动鼠标的情况下，计算强制状态下的样式。引擎里已经有 `MatchesForState`，这里只是复用它。这样对照 Chrome 的悬停样式就不用真的悬停。

### 3.8 和 Chrome 对照：协议里的 rects

O7 对应的修复：新增 `DOM.getRects {selector, props, scope:"document"|"viewport"}`，CLI 是 `qui-agent rects SEL -props a,b`。它的输出**逐字符对齐 `tools/probe/chrome.mjs rects` 的格式**：

```
h1 [58.0 112.0 840.0 54.9] font-size=39.2px line-height=48px
```

- 坐标是文档坐标，保留 1 位小数；属性给的是使用值。
- 不依赖 JS，纯 htmlcss 应用也能用。q-browser 的 `qb-shot -rects` 改成调用这个方法，`cmd/qb-shot/rects.js` 只保留给 Chrome 那一侧。
- 有了它，`docs/debugging.md` 里「两边取盒对比」那一步就变成：用同一个选择器跑两条命令，再 `diff` 一下。

### 3.9 错误要能指路

- **遮挡拆成两个原因**（O3，第 6 节决议 4）：命中点落在一个 modal overlay 里时报 `modal_blocked`；其他情况报新的 `obscured`。两者都在 `data.interceptor` 里给出实际接到点击的节点 `{nodeId, desc:"div.Overlay-backdrop", layer, bounds, visible, pointerEvents}`，以及点击用的坐标。snapshot 头部列出当前所有的 modal 层，即使它们是空的或不可见。
- `no_match`：除了 3.2 里的跨窗口提示，还附上**最接近的候选**。同 tag 的元素去掉最后一个约束后能匹配到的，最多 3 个，以文档视图的行格式给出。
- `not_visible`：说明不可见的原因：`display:none` 的是哪个祖先，被哪个元素裁掉，或者在视口外。

### 3.10 日志进同一个事件流

- q-browser 把页面的 console 输出、脚本异常、失败的请求、CSP 拒绝转发到已有的 `Log.entryAdded` 事件（加上 `source: "console"|"javascript"|"network"|"security"`）。这样 `qui-agent events` 一个命令就能看全，不用再开 `QB_DEBUG_CONSOLE/NET/CSP` 重启。
- qui 这边只需要保证 `Log.entryAdded` 能带 `source` 和 `url` 字段，以及按窗口过滤。

## 4. 不做的事

- 不新增 frame 树，不做 DOM 推送和写操作，不做 Runtime / Network / Debugger 域。这些等 q-browser 做完整 CDP 时再做，本 RFC 的接口不会妨碍它们。
- 不改选择器语法。

## 5. 分期与验收

每一期都用第 2 节的测试脚本（会收进 `tools/agentbench`）在 go.dev、github、一个 qui 原生应用（go-code）上重跑一遍，对比前后的大小和调用次数。

| 期 | 内容 | 验收 |
|---|---|---|
| E0 遮挡判定 | 决议 4：拆分 `modal_blocked` / `obscured`，给出 interceptor；查清 github 上 Issues 链接被谁挡住，如果真实鼠标也点不到，就是 htmlcss 命中测试的 bug，单独修 | 同一个点，agent 的判定与真实鼠标点击的结果一致（写成测试）；O3 的报错能直接看出原因 |
| E1 预算与截断 | 3.6；所有读取方法加 `maxBytes`、文本截断，默认不输出 style/script 的内容 | github 上任何读取方法的默认输出都 ≤ 64 KB；每一处省略都有标记和取回方式 |
| E2 target 与就绪 | 3.2、3.3；htmlcss 文档的 `readyState`；q-browser 填写 target 信息并在导航和 `load` 时调用钩子 | O1、O2 都不再出现：`qui-agent snapshot` 默认就是页面；github 上 `wait-ready` 返回时内容已经在；点击链接后再 `wait-ready` 能等到新页面 |
| E3 文档视图 snapshot | 3.4；文档视图、`html`、`DOM.getDocument` 改为直接遍历 El 树 | 典型任务「找到 Issues 链接并点击」从 3 次调用降到 2 次（snapshot → click），全程不用 `describeNode` / `html`；`<head>`、svg 子节点、`display:none` 子树都能看到 |
| E4 样式与 rects | 3.7、3.8 | 重做 `docs/debugging.md` 里 go.dev 那一轮的几个案例，全程不用 `qb-shot -rects` 和 `qb-dump -props` |
| E5 控件视图与 explain | 3.5 | Run/Share/Tour 阴影被截的问题，一次 `explain` 就能定位到 `InlineBox.PaintBounds` |
| E6 错误与日志 | 3.9、3.10 | O3 的报错里能看出是哪个元素；github 上的 console 报错和失败请求能在 `events` 里看到 |

E0 是正确性问题，先做；E1 和 E2 收益最大、改动最小，紧随其后。E3 是 token 收益最大的一项。

## 6. 决议（原待决问题）

### 决议 1：文档视图默认输出整个文档，视口过滤是可选项

- 只列视口会让 agent 把「屏幕上没显示」误当成「页面上没有」（违反原则 1）。agent 查找元素、判断「某个东西是否存在」是最常见的任务，这类判断必须基于完整的文档。
- token 由两件事控制：64 KB 的预算，以及按树位置的确定性折叠（3.4）。折叠总是留下 `root=@N` 的取回方式。实测 github 上 AX snapshot 是 18 KB，文档视图加上 class 后预计在同一量级，大多数页面不会触发折叠。
- `-viewport` 保留为可选过滤，用于「屏幕上看到的是什么」这类问题。它也遵守原则 1：视口外的内容在末尾汇总一行。

### 决议 2：跨窗口提示覆盖所有可寻址的 target，只提示，不改道

- 范围是进程里所有能当 target 的窗口：应用窗口、页面窗口、OS 弹出窗口（go-code 的弹出层就在这里）。窗口内的 overlay 不用单独查，它们本来就在当前窗口的树里，可以用 `:layer()` 选到。
- 只做只读匹配，有数量上限（每个窗口最多数到 100 个，最多查 16 个窗口），开销可以忽略。
- 永远不自动在别的窗口上执行动作。`llm.txt` 里已经写过，「对错误的应用操作也会报成功」是最危险的失败，换成窗口也一样（原则 2）。

### 决议 3：就绪的定义对所有 htmlcss 文档都一样，默认开启

- 只在宿主声明时才开启，会让同一个方法在不同应用里含义不同，违反自洽。所以用统一的定义：窗口空闲，并且每个 htmlcss 文档都是 `complete`（3.3）。
- reactive/html 和静态渲染的文档没有导航，`complete` 由 htmlcss 自己推进：元素树建好、首次样式计算完、它自己发起的资源全部结束。对原生应用，行为和现在完全一样。
- 只有导航是宿主的事：宿主在开始导航时把文档标回 `loading`，在 `DOMContentLoaded` 和 `load` 时推进状态。
- 资源只算 htmlcss 自己发起的，有超时，不等网络空闲。所以这个条件一定会在有限时间内结束，超时时报出卡住的资源。

### 决议 4：遮挡按真实输入判定，原因如实报告；O3 先当作潜在的 bug 排查

- 「能不能点到」以真实鼠标的命中测试为准（原则 2）：agent 和真实点击在同一个点上必须得到同一个结果，这一点写成测试。
- 拆分原因：命中点落在 modal overlay 里才报 `modal_blocked`，其他遮挡报 `obscured`，两者都给出 interceptor（3.9）。
- 不自动换一个点去点。点击位置仍然是目标可见区域的中心（确定、可复现）；调用方可以通过 `position {x, y}`（相对于元素）指定其他位置。
- github 上的那次失败要单独查清：如果真实鼠标也点不到 Issues 链接，就是 htmlcss 命中测试或层叠的 bug（Chrome 能点到），按 `docs/debugging.md` 的流程修，并补上对照测试；如果真实鼠标能点到，就是 `assertReachable` 和真实路径不一致，修 agent 这边。

### 决议 5：文档视图的数据直接来自 El 树

（原第 4 节「不重做 DOM 的数据源」，按准确性优先改为做。）

- 从 AX 树投影是 O4、O6 的根源：AX 树本来就不包含 `<head>`、`display:none` 的子树、svg 内部，文本也是渲染后的结果。在投影里一处处补，只会越补越多。
- El 树已经提供了需要的接口（`ParentEl`、`Kids`、`AttrNames`、`IsComment`，以及脚本看到的源文本），nodeId 本来就是 El 的 widget NodeID，身份不变（原则 4）。
- AX 树只用来给元素附加 role、可访问名字和状态，按 nodeId 关联。
- 影响范围限于 `htmlcss/inspect.go` 和 `htmlcss/protocol.go`，在 E3 里做。性能上，遍历 El 树不会比现在先截 AX 树再投影更慢。

### 由决议带来的改动汇总

| 位置 | 改动 |
|---|---|
| 3.0 | 新增五条原则，是上面各决议的依据 |
| 3.2 | 页面窗口 `type` 改为 `page`，带 `parentId`；默认 target 规则；跨窗口提示的范围 |
| 3.3 | htmlcss 文档的 `readyState` 及就绪的统一定义 |
| 3.4 | 默认输出整个文档；包装元素用 `>` 合并而不是删掉；确定性折叠；数据源改为 El 树 |
| 3.9 | `modal_blocked` / `obscured` 拆分 |
| 第 4 节 | 删去「不重做 DOM 数据源」 |
| 第 5 节 | 新增 E0；E2、E3 的内容和验收相应调整 |

## 7. 实施记录（2026-11-25，E0–E3）

代码改在 qui（dev 分支，未提交）和 q-browser（main，未提交）；没有改 q-office、go-code。

### 7.1 做了什么

| 期 | 内容 | 主要文件 |
|---|---|---|
| E0 | `obscured` 与 `modal_blocked` 拆开，两者都带 `data.interceptor`；`InspectDescriber`（htmlcss 元素描述为 `tag#id.class`）。**顺带修了 htmlcss 的命中测试 bug**：计算后 `visibility:hidden` 的元素（继承而来）不再接收指针。github 首页的收起下拉菜单（`visibility:hidden` + `overflow:clip` + `opacity:0`，带一个可见后代）因此不再挡住 Issues 标签——真实鼠标之前同样点不到 | `inspect_actions.go`、`protocol.go`、`htmlcss/el.go`（`PointerTransparent`）、`htmlcss/inspect_el.go` |
| E1 | 一次性调用默认 64 KB（MCP 32 KB），请求顶层 `maxBytes` 可改（0 = 不限）；snapshot（文本与 JSON）、`DOM.getDocument`、`DOM.getOuterHTML` 按结构折叠，其余命令超出时报 `too_large`；截图豁免。折叠算法见下 | `protocol_budget.go`、`agent/rpc.go`、`protocol_dom.go`、`cmd/qui-agent` |
| E2 | 页面窗口 `type: page`、真实 URL 和标题、`parentId`；宿主窗口 `childTargets`；默认 target 规则；错误都带 `data.target`；no_match 错误带 `matchesIn`；文档就绪：根包 `DocumentStatus` 接口，htmlcss 按引擎统计未完成的资源请求，q-browser 报告导航/脚本/load；就绪改为「稳定」而非「空闲」 | `inspect_document.go`、`inspect_wait.go`、`agent/targets.go`、`htmlcss/document_status.go`、q-browser `internal/browser/agent.go` |
| E3 | 文档视图 snapshot（`view: dom`，htmlcss 窗口默认）；htmlcss 的 DOM 投影改为直接遍历 El 树 | `htmlcss/snapshot_dom.go`、`htmlcss/inspect.go`、`protocol_agent.go` |

### 7.2 与设计的偏差

1. **折叠算法改为广度优先保留。** 最初实现的是「最深、最后的子树先折」，测试中发现兄弟节点多时，每个小节各留一个标记，标记加起来反而超预算，最后整棵树被折成一行。现在先保留上层，同一父节点的子节点按顺序保留到放不下为止，其余合成一条「… N more rows, from @X — snapshot root=@P」的尾部标记。每个标记只报自己这一层被截掉的部分，各标记的数目相加等于省略的节点总数。
2. **默认 target**：有多个应用窗口时保留 `ambiguous_target`，不选「最前面的窗口」（见 §3.2 修订）。
3. **就绪**：从「空闲」改为「稳定」（见 §3.3 修订）。github 首页有 45 个无限 CSS 动画，按原定义永远不会就绪。
4. **`<head>` 里的内容**：htmlcss 在普通渲染模式下不保留 `<head>` 和 `<style>` 元素（解析时就消化了）；ScriptDOM 模式（q-browser）保留它们。DOM 视图如实反映 El 树里有的东西。
5. **文档视图对 `<svg>` 的处理**：svg 内部的形状不单独成行，在 svg 行上计数（`{N svg elements}`），以 svg 为 root 时展开。设计里没有写，实测 github 上图标的 `path` 占了大量行。
6. **AX 的 `hidden` 状态**在文档视图里不显示：AX 的 hidden 指「没有交互区域」（包括尺寸为 0），与文档视图的 `[hidden]`（不渲染）不是一回事。

### 7.3 实测（github.com/golang/go，headless）

| | 改动前 | 改动后（默认） |
|---|---|---|
| `wait-ready` | 返回时页面还是空的 New Tab | 8 秒后返回，文档全部 complete，45 个无限动画被识别 |
| 默认 target | 外壳窗口（`click 'a.Primary'` → no_match） | 页面窗口 |
| `snapshot -all` | 1.01 MB | ≤ 64 KB（超出部分有标记） |
| `snapshot -json` | 4.4 MB | ≤ 64 KB（`omittedNodes`） |
| `html` | 998 KB | ≤ 64 KB |
| `DOM.getDocument` | 4.8 MB | ≤ 64 KB |
| `getFullAXTree` | 1.6 MB | `too_large`（附大小） |
| 点击 Issues | `modal_blocked`，`blockingPath: "htmlcss.El"` | 成功（E0 修复）；修复前的报错为 `obscured by img.DarkImage__B4rswp`，`visible: false` |
| 找到并点击 Issues | snapshot → describeNode/html → click | 文档视图 snapshot → click |

文档视图的大小：github 整页 63 KB / 609 行，AX 视图 18 KB / 389 行。多出来的主要是 CSS Modules 的长类名（行长中位数 90 字节）。这是「行可以直接当选择器」的代价。

### 7.4 已知差距与后续

- **隐藏祖先下的可见后代**：首次渲染时 htmlcss 不标记「有可见后代」（`El.visibleDesc` 在子元素先于父元素应用样式时漏标），在一次重新应用样式之前，这个后代既不绘制也不接收输入。和本次修复无关，未改。
- **文档视图的体积**：可以考虑把只含文本的行内元素（`span`、`b`…）并进父行的文本，并在父行上计数。估计能减少约四分之一。未做。
- **下游**：q-office（parity 脚本取整棵 AX 树）和 go-code（scrollbench 在 snapshot 里找文字）钉在旧版 qui，暂不受影响；升级 qui 时，脚本要加 `-max-bytes 0`，Go 客户端要设 `client.MaxBytes`。q-browser 的 sitecheck 驱动已改为显式发往外壳窗口并取完整结果。q-browser `docs/debugging.md` 里 `call Input.dispatchMouseEvent` 的坐标现在默认是页面窗口坐标（之前是外壳窗口坐标）。

### 7.5 审核与修正（子 agent 审核一次）

| # | 问题 | 处理 |
|---|---|---|
| 1 | 文档状态查询在一个窗口的 UI 线程上遍历进程里所有引擎，会读到其他页面线程的 `eng.roots`，可能触发 Go 的「并发 map 读写」崩溃 | 已修：引擎记录所属窗口（原子字段，构造时取 `Options.Window`，根元素挂到窗口时更新），不属于本窗口的引擎一律不读 |
| 2 | Stop、崩溃或离开页面取消了图片加载，加载器直接返回，不回调等待者，页面永远停在 interactive | 已修（q-browser `internal/doc/images.go`）：取消的加载标记为失败并照常回调；有测试，去掉修复时测试失败 |
| 3 | `scriptsPending` 可能卡在 true（被一个非 El 根的新渲染替换时） | 已修：每次渲染先清零，只在本次文档排队脚本时置位。后台标签页若一直不布局，仍会停在 interactive，未处理 |
| 4 | DOM 投影改读 El 树后，`:has-text` 会匹配隐藏节点、脚本和注释里的文字，隐藏的后代还会挡掉可见的祖先 | 已修：`:has-text` 只看渲染出来的文字，候选元素也必须是渲染的；不带 `:has-text` 的 CSS 查询仍包含隐藏元素（与 Chrome 一致） |
| 5 | DOM JSON 的部分截断没有标记 | 已修：截过子节点的节点带 `omittedNodes`（与 AX JSON 同名），`childNodeCount` 保持真实值 |
| 6 | dom 视图忽略 `maxDepth` | 已修，语义与 ax 视图相同 |
| 7 | 合并行中间段的隐藏子元素没有计入脚注 | 已修 |
| 8 | 就绪的「稳定」不看 tickable 和重绘区域 | 有意如此（光标闪烁、无限动画都靠 tickable/重绘），未改 |
| 9 | 每个空结果的 `Agent.query` 都去所有窗口（包括后台标签页）构建 AX 树 | 已改：跨窗口提示只在 no_match 错误时给，`Agent.query` 不再带 `matchesIn` |
| 10 | 结果本来放得下也会截长文本、替换样式体；进程内 `Server.Call` 也有默认预算；`too_large` 在命令执行之后才判定 | 第一条已修：放得下就原样返回，放不下才截文本、替换样式体。后两条记录在案：目前没有会产生大结果的写命令 |

审核修正期间还改了一处：dom 视图里 `name=` 只在可交互或带标签意义的角色上显示（按钮、链接、输入框、标题、图片等），容器从子元素文字推出来的名字只会重复下面的行。
