# qui

[English](README.md) · **中文**

`qui` 是一个保留模式（retained-mode，而非即时模式）的 Go GUI 框架，自带纯 Go 的 CPU 光栅化器 —— 帧在 Dawn 可用时经 WebGPU（底层为 Metal / Vulkan / D3D12）呈现，否则经平台合成器呈现 —— 运行在原生窗口后端之上：macOS 用 AppKit，Linux 用 Xlib，浏览器（wasm）里是一个 `<canvas>`，另有用于离屏渲染的 headless 后端。它是单一的 Go module：`github.com/qizhanchan/qui`，根目录的 `package qui` 就是引擎。

**战略方向：用（轻量 HTML + CSS）+ Go 来开发应用。** 支撑它的技术栈是：

- `htmlcss` —— 一个小型 HTML5 + CSS 引擎，把标记与样式表转换成 qui 控件树，并提供可保留、可重样式的活动元素模式（`El` + `StyleEngine`）；
- `reactive` —— 声明式运行时（「React 形状的 API，Solid 形状的引擎」）：结构变化走 reconciler + hooks，细粒度更新走 signal，完全跳过 render 过程；
- `reactive/html` —— 把两者粘合起来的 DSL：组件返回 `h.Div(...)` / `h.Button(...)` 控件树，用普通 CSS class 描述样式。

`go run ./examples/reactive-html` 是这个方向的范例。原生 `widgets` 包在这套界面之下越来越多地扮演渲染 / 控件原语层（见下面的 backing-primitives 约定），同时仍然可以直接使用。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/overview.zh.md](docs/overview.zh.md) | qui 是什么、它解决的问题、设计原则、项目状态 |
| [docs/architecture.zh.md](docs/architecture.zh.md) | 引擎内部：帧循环、控件树、事件分发、布局、渲染、文字、主题、i18n、平台接缝、内省 |
| [docs/features.zh.md](docs/features.zh.md) | 引擎、widgets、htmlcss、reactive、i18n 以及各辅助包的功能清单 |
| [reactive/README.zh.md](reactive/README.zh.md) | reactive 运行时深入解析 |
| [htmlcss/COVERAGE.zh.md](htmlcss/COVERAGE.zh.md) | 权威的 HTML/CSS 能力矩阵 |
| [agent/llm.txt](agent/llm.txt) | agent 使用指南（运行中的应用在 `/llm.txt` 提供，后附由 schema 生成的方法参考） |
| [docs/rfc/0001-agent-protocol.zh.md](docs/rfc/0001-agent-protocol.zh.md) | CDP 形态调试协议的设计文档 |
| [docs/rfc/0003-webgpu.zh.md](docs/rfc/0003-webgpu.zh.md) | WebGPU / Dawn 设计：渲染器、GPU API、Dawn 加载 |

顶层文档都同时提供英文版；中文版与英文版并列，文件名以 `.zh.md` 结尾。

## 项目状态

- **Module：** `github.com/qizhanchan/qui`（Go 1.25）。
- **平台：** macOS、Linux（X11）与 Web（GOOS=js/wasm）是优先平台，各有原生窗口后端；Windows 仍运行在 GLFW 上。原生对话框、emoji、拼写检查与系统托盘目前仅支持 macOS。
- **渲染：** 光栅化始终由纯 Go 的 CPU 光栅器完成，位于 `Canvas` / `RasterBackend` 接缝之后；GPU 只负责呈现帧（`WebGPURenderer`；`CPURenderer` 是无 GPU 路径），并通过 `gpu` 包运行 GPU 内容（3D、自定义 WGSL 着色器）。qui 中不再有任何 OpenGL。WebGPU 由运行时加载的 Dawn 提供 —— 没有 Dawn 时 qui 照常构建，并走 CPU 路径运行：GPU 内容控件显示为空，`media.FrameView` 把帧画进 2D 层，`media.VideoView` 只显示背景。
- **窗口：** 默认使用原生后端（`cocoa` / `x11` / `web`），`headless` 处处可用；GLFW 改为可选（`-tags qui_glfw`），只在 Windows 上作为默认。见下方后端表。
- **它不是一个完整的浏览器，也不是一套完整的设计系统。** `htmlcss` 是有意为之的子集，qui 也只提供一套浅色的设计 token 主题 —— 真正「有设计感」的样式属于样式表。

## 快速开始

```go
package main

import (
	"log"

	"github.com/qizhanchan/qui"
	"github.com/qizhanchan/qui/widgets"
)

func main() {
	app, err := qui.NewApp()
	if err != nil {
		log.Fatal(err)
	}
	window, err := app.NewWindow("Hello", 480, 320)
	if err != nil {
		log.Fatal(err)
	}
	window.SetRenderer(qui.NewAutoRenderer())

	root := qui.NewContainer(
		qui.FlexLayout{Direction: qui.Vertical, Gap: 12},
		widgets.NewLabel("Hello, qui."),
		widgets.NewButton("Quit", func() { app.CloseWindow(window) }),
	)
	window.SetRoot(root)

	app.Run()
}
```

HTML/CSS 这套界面大致长这样（摘自 `examples/reactive-html`）：

```go
rt := h.Mount(window, css, func() h.Node {
	n, set := reactive.UseState(0)
	return h.Div(
		h.H1("Counter"),
		h.Button(fmt.Sprintf("count: %d", n)).OnClick(func() { set(n + 1) }),
	)
})
```

## 包地图

| 包 | 角色 |
|---|---|
| 根 `qui` | 引擎与公开门面：窗口 / 帧循环、三阶段事件分发、布局引擎（Flex/Grid/Flow/Absolute）、控件树、样式与主题 token、浮层、跨控件文字选择、原生 OS 服务（剪贴板、光标、对话框、菜单、托盘、拼写检查、全局热键），以及始终开启的 AI 内省界面（AX 树、选择器、截图、动作、等待、事件录制、主线程任务队列）。`gfx.go`、`typeset.go`、`render.go` 以别名和包装函数重新导出内部层的公开名字，因此 `qui.Rect`、`qui.BuildTextLayout`、`qui.AutoRenderer` 照常可用 |
| `internal/gfx` | 图形词汇，最底层：Point/Size/Rect/Insets、Color、Font（作为样式值）、Matrix 与画布状态栈、Paint、Path/Shape、着色器、颜色 / 图像滤镜，以及 `Canvas` / `Renderer` / `VectorSource` 契约；另含 `RecordingCanvas` |
| `internal/typeset` | 文字引擎：字体注册表与回退链、go-text 整形、bidi、换行、字素切分、段落 / 富文本 / 行内（IFC）排版、caret 与选区几何、emoji、SFNT 解析与子集化。只通过 `gfx.Canvas` 绘制；引擎经 `SetLocaleSource` 注入 locale |
| `internal/render` | 光栅化与渲染器：纯 Go 的 CPU 光栅后端及其图像画布、SaveLayer 合成、阴影、字形遮罩缓存、整形文字绘制，`CPURenderer` / `WebGPURenderer`，以及保留式合成器绘制与 GPU 钩子 |
| `internal/wgpu` | WebGPU C API 的 Go 绑定（编入 `webgpu.h`）；Dawn 在运行时 `dlopen`，从不在构建期链接 |
| `internal/archtest` | 仅测试：对每个包、每种构建配置强制执行下文的导入分层 |
| `internal/platform/*` | 窗口后端（`cocoa`、`x11`、`web`、`headless`、`glfw`），实现 `contract` 定义的接缝；`darwinkeys` 存放与根包 AppKit 桥共享的 macOS 键码表；`macos` 存放其余所有 AppKit/Carbon 桥（剪贴板、光标、文件面板、Core Text emoji、IME 与 raw 键盘钩子、事件 tap、菜单、状态栏项、打印、拼写检查、NSWindow 外观），对外是纯 Go 函数加一个回调 `Host`，因此根包本身不含 cgo |
| `widgets` | 原生控件：Box、Label、InlineBox、RichText、Anchor、Button、Input、TextArea、CheckBox、RadioButton/Group、Switch、Slider、Progress、Select、ScrollView、ListView、TableView、TabView、Popup、Dialog、MenuBar/ContextMenu、Image、Rule、FieldSet。另有 `undo.go`（文本控件撤销历史） |
| `htmlcss` | HTML + CSS 引擎（详见下文） |
| `reactive`、`reactive/html` | 声明式运行时 + 类 Web DSL（详见下文） |
| `icons` | 可选图标集：约 145 个精选 24px 描边字形（Material Symbols，Apache 2.0），解析为 `*svg.Document`，可传给任何接受 `qui.VectorSource` 的位置。纯资源 —— 根包与 `widgets` 都不依赖它 |
| `agent` + `cmd/qui-agent` | 调试协议的传输层：CDP 形态的 JSON-RPC，走 WebSocket 和 `POST /rpc`（默认 UDS，可选 TCP + bearer），含发现、会话、事件与 Chrome DevTools 兼容；`agent/client` 是只依赖标准库的客户端，`cmd/qui-agent` 是基于它的 CLI 和 MCP server。保持 `agent` 精简——各个域在根包的协议注册表里（`protocol*.go`），子包注册自己的域 |
| `gpu` | 公开的 WebGPU API：重新导出 `internal/wgpu` 绑定（`Device`、`Texture`、`Buffer`、WGSL `ShaderModule`、`RenderPipeline`、`BindGroup`、`CommandEncoder`、`RenderPass` 等）；`gpu.Shared()` 是进程内唯一的设备 |
| `cmd/qui-dawn` | 一次性安装 Dawn：下载固定版本的 github.com/google/dawn 发布包，核对 SHA-256，把 `libwebgpu_dawn.dylib`（约 8 MB）构建进用户缓存目录；`-o DIR` 另复制一份（例如放进 .app 的 `Contents/Frameworks`） |
| `scene3d` | 3D 数学 + 场景图 + `Viewport` 控件（用 WebGPU 画进自己的 4× MSAA 颜色 + 深度纹理，经 `QueueRetainedGPUDraw` 合成；WGSL 材质）；`Vec3Field` 与 widgets 集成，因此 `scene3d` 可以 import `widgets` |
| `anim` | `Tween[T]` / `Spring` / `Timeline` + 缓动目录；都满足 `qui.Animator` |
| `graphs` | 稳定的 scale/data 基础能力，以及两个原生方案：`graphs/chart`（ECharts 形状的声明式图表）和 `graphs/diagram`（draw.io 级渲染/编辑，支持页面、图层、分组、路由、撤销/重做、AX、JSON/draw.io XML 与 PNG/SVG/PDF 导出） |
| `svg` | 在 resvg 测试集上对照 Chrome 校验的 SVG 渲染器（`tools/svgsuite`，RFC 0011）：CSS 层叠、形状、marker、渐变/图案、clip path、mask、滤镜、文本（含 textPath、双向文本）、嵌套/外部图像；解析 / 光栅化（可染色）；`Document` 满足 `qui.VectorSource`。经 `internal/vraster` 绘制（稀疏条带光栅器，图层/遮罩操作与 GPU scene 对应）。`svg.Canvas` 是把绘制记录成 SVG 文档的 `qui.Canvas`（矢量导出） |
| `pdf` | 矢量 PDF 输出：`pdf.NewDoc()` 的每一页都是 `qui.Canvas`，输出真实矢量指令和可选中的文字（子集嵌入字体）；`pdf.Print` 把 PDF 交给系统打印对话框（macOS） |
| `media` | `AudioPlayer`（服务）+ `VideoView` / `FrameView`（控件），不依赖 ffmpeg；内部接口后有两个后端——macOS 原生 AVFoundation（`native`）与纯 Go 编解码栈（`golang`），通过 `QUI_MEDIA_BACKEND` 选择 |
| `webview` | 基于 CEF 的内嵌浏览器控件，受 `webview_cef` build tag + 拉取的 SDK 门控；默认构建不包含 CEF。JS↔Go 桥只传 JSON。.app 打包流程见 `webview/scripts/` |
| `physics`、`physics/p2`、`physics/p3` | 游戏物理：与维度无关的词汇在根包；2D 与 3D 引擎 API 对称（扫掠 AABB、空间哈希、接触标志、单向平台、传感器）。零依赖 —— 连根 `qui` 都不依赖 |
| `i18n` + `cmd/qui-i18n` | 消息目录（JSON，CLDR 复数）+ 区域敏感格式化（数字 / 货币 / 日期 / 相对时间 / 列表 / 排序），通过 `qui.Translator` 接缝接入根包。CLI 可从源码提取 key、检查目录、生成用于布局测试的伪语言 |
| `fonts/jetbrainsmono` | 内嵌字体；`jetbrainsmono.Use()` 替换全局默认字族（所有字重） |

**严格的依赖方向：** 模块是分层的，任何未在此列出的依赖边都会让 `internal/archtest` 的测试失败。自底向上：`internal/gfx` 不 import 模块内任何包；`internal/typeset` import `gfx`（外加 `internal/platform/contract` 与 `macos`）；`internal/render` import `gfx` + `typeset` + `internal/wgpu`；`internal/wgpu` 不 import 模块内任何包；`internal/platform/*` 只互相 import。根 `qui` 位于它们之上，绝不 import 任何公开子包。子包 import 根 `qui`；根↔子包的耦合通过根包定义的接口进行（`qui.Animator`、`qui.IMEClient`、`qui.VectorSource`、`qui.Translator`，以及 focusable/tickable 约定）。根包只通过 `platform_backends*.go` 中的空白导入，外加 `internal/platform/contract`、`darwinkeys` 与 `macos` 接触窗口后端。根包之外，只有导出器可以直接使用内部层：`pdf` → `gfx` + `typeset`（打印另需 `macos`），`svg` → 根包 + `gfx` + `typeset` + `internal/vraster`（后者不 import 模块内任何包），`gpu` → `internal/wgpu`；其余包一律通过根包的重新导出。允许的跨子包边：`scene3d`→`widgets`+`gpu`，`htmlcss`→`widgets`+`svg`，`reactive/html`→`reactive`+`htmlcss`+`widgets`，`icons`→`svg`，`graphs/chart`→`graphs`，`graphs/diagram`→`pdf`+`svg`。`widgets` 除根包外什么都不 import —— 菜单里的对勾 / 折角是几何绘制，而不是从 `icons` 拉取。（`i18n` 只 import 根包 + `golang.org/x/text`；其他包一律通过 `qui.Translate` 拿译文，绝不 import `i18n`。）**`reactive` 自身只 import 根包 —— 它后端无关；请保持这一点。** 其余包保持隔离。如果根包看起来需要某个子包符号，就把符号移过去，或在根包定义接口；如果某个内部层看起来需要引擎，就用注入（参见 `typeset.SetLocaleSource` 与 `render` 的能力接口）。

**根包文件分组。** 根包文件按子系统命名，目录列表即目录：`app_*`、`window_*`（帧循环、分发、任务队列、空闲调度、缩放、截图、OS 窗口外观）、`event_*`、`keyboard_*`（快捷键、IME、捕获、raw 模式）、`focus.go`、`widget_*`、`style*` / `theme.go`、`layout_*`（每种布局引擎一个文件）、`overlay_*`、`selection*`、`native_*`（OS 服务；每个 `X.go` 配 `X_darwin.go` / `X_other.go`）、`platform_*`（后端接缝）、`inspect_*` + `protocol_*`（内省与 CDP 域），以及门面 `gfx.go` / `typeset.go` / `render.go`。

## 常用命令

macOS 只需要 Xcode 命令行工具。Linux 只需要 `libx11-dev`；`CGO_ENABLED=0` 构建什么都不需要，得到 headless 后端。GLFW（`-tags qui_glfw` 及 Windows）需要它通常的原生头文件。GPU 内容（scene3d、自定义着色器、WebGPU 渲染器）在运行时需要 Dawn —— 用 `go run github.com/qizhanchan/qui/cmd/qui-dawn` 安装一次即可；构建从不需要它。

```bash
go build ./...                              # 编译全部
go test ./...                               # 全部测试
go test ./htmlcss ./reactive/...            # 单个包
go test -run TestName ./widgets             # 单个测试
go vet ./...

# 应用开发界面
go run ./examples/reactive-html             # reactive + htmlcss + h DSL（范例）
go run ./examples/html-css                  # 一次性 htmlcss.Render 展示
go run ./examples/chrome-tabs               # 标题栏内的浏览器风格标签条
go run ./examples/i18n                      # 运行时切换 7 种语言、CLDR 复数、RTL

go run ./examples/overlay-panel                     # 不激活、透明的浮层（cocoa）

# 离屏渲染检查 —— 无需显示器、无需 GPU，可在 CI / 容器中运行
QUI_PLATFORM=headless QUI_SNAPSHOT=/tmp/ui.png go run ./examples/reactive-html

# 同一个应用跑在浏览器里（见 examples/web/README.md）
GOOS=js GOARCH=wasm go build -o examples/web/app.wasm ./examples/reactive-html

# 其他示例：3dviewer animation customgpu debug-layout dialog filedialog
# flowchart graphs layouts listview media-audio media-video multiwindow
# multiwindow-sessions popup svg systray text textarea textfield theme
# webview（webview 需要 CEF 构建 —— 见 webview/scripts）

# 从外部驱动运行中的应用（AI 原生可操作性）
QUI_AGENT=1 go run ./examples/reactive-html &
go run ./cmd/qui-agent snapshot             # 文本形式的界面，每个节点一个 [ref=@N]
go run ./cmd/qui-agent click @14            # 也可以用任意选择器：'button.save'、'[role=button][name="New"]'
go run ./cmd/qui-agent shot /tmp/ui.png -annotate
go run ./cmd/qui-agent mcp                  # 以 MCP 工具形式（stdio）提供同一套能力
# 或者直接发 JSON-RPC：curl --unix-socket $TMPDIR/qui-agent-<pid>.sock http://localhost/rpc -d '{"method":"Agent.snapshot"}'
```

常用环境变量：`QUI_PLATFORM=cocoa|x11|web|headless|glfw`（窗口后端 —— 见下）、`QUI_SNAPSHOT=out.png`（渲染、等待界面稳定、写出帧后退出；`QUI_SNAPSHOT_SETTLE` / `QUI_SNAPSHOT_TIMEOUT` 可调）、`QUI_HEADLESS_SCALE=2`（headless 显示缩放）、`QUI_X11_SCALE`（覆盖由 Xft.dpi 推出的缩放）、`QUI_RENDERER=webgpu|cpu`（覆盖自动选择的渲染器；其他取值，如已移除的 `metal`，记录一次日志后被忽略）、`QUI_DEBUG_RENDERER=1`（记录每个窗口的呈现方式、Dawn 适配器与回退到 CPU 路径）、`QUI_WEBGPU=0`（不加载 Dawn）、`QUI_DAWN_LIB=/path`（指定要加载的 Dawn 库）、`QUI_WEBGPU_SHARED=0`（WebGPU 上传帧，而不共享 IOSurface）、`QUI_AGENT=1` / `QUI_AGENT_TCP=:port` / `QUI_AGENT_TOKEN` / `QUI_AGENT_SOCK` / `QUI_AGENT_DEVTOOLS=1`（agent 服务）、`QUI_DEBUG_LAYOUT=1`（flex 溢出日志）、`QUI_DEBUG_PAINT=1`（记录全量重绘提升 + 第一个移动的控件）、`QUI_DEBUG_DRAW=1`（Draw 期间修改控件树或触发重新布局时快速失败）、`QUI_DEBUG_LAYOUT_CACHE=1`（每次命中测量缓存都重新测量，并记录未对自身调用 `InvalidateLayout` 就改变了尺寸的控件）、`QUI_DEBUG_THREAD=1`（UI 线程归属快速失败检查）、`QUI_DEBUG_GESTURE=1`（记录 macOS 桥装了哪些手势选择器，含是否保留 GLFW 的 scrollWheel:）、`QUI_I18N_STRICT=1`（未解析的 key 渲染为 ⟦key⟧ 并各记录一次）、`QUI_GOLDEN=1`（写入 golden 截图）、`QUI_HTMLCSS_SNAPSHOT=1`（htmlcss 快照 PNG）。

**窗口后端（`QUI_PLATFORM`）。** 操作系统窗口层位于平台接缝之后。每个后端都是 `internal/platform/` 下的一个叶子包，实现 `internal/platform/contract`（接缝的设计说明也在那里）；`platform_adapter.go` 把它包装给引擎使用。可以同时编译进多个后端，优先级最高的为默认，`QUI_PLATFORM` 在*运行时*选择其他后端：

| 取值 | 包 | 默认于 | 后端 |
|---|---|---|---|
| `cocoa` | `internal/platform/cocoa` | macOS | 原生 AppKit —— 自己的 NSApplication 事件泵、NSWindow/NSView，手势是真正的 responder 方法。`NewAutoRenderer()` 在 Dawn 可用时解析为窗口 CAMetalLayer（`contract.MetalSurface`）上的 `WebGPURenderer`（Dawn 的 Metal 后端；零拷贝 IOSurface 帧、GPU `ScrollPixels`、脏矩形、FrameView / VideoView 走保留式合成器绘制），否则为 `CPURenderer`，以 CALayer contents 呈现并由 CVDisplayLink 控制节奏。不再有 NSOpenGLContext。见 docs/rfc/0003-webgpu.zh.md（docs/rfc/0002-metal-renderer.zh.md 仅作历史 —— Metal 渲染器已移除） |
| `x11` | `internal/platform/x11` | Linux（cgo） | Xlib —— Dawn 可用时 `NewAutoRenderer()` 解析为 X11 窗口（`contract.NativeSurface`，Vulkan）上的 `WebGPURenderer`（脏矩形经 `writeTexture` 上传），否则为 `CPURenderer`（XPutImage 脏矩形）、XIM 文本输入、CLIPBOARD 选区、Xft.dpi 缩放 |
| `web` | `internal/platform/web` | GOOS=js | `<canvas>` + 只 putImageData 脏矩形，由 requestAnimationFrame 控制节奏；按键来自 keydown，文本与 IME 预编辑来自锚定在光标处的隐藏 textarea；内嵌字体缺失的字形（中日韩等）与彩色 emoji 用浏览器自身字体绘制；文件拖放经 `Window.OpenDroppedFile` 读取；Mac 浏览器上使用 Cmd 快捷键 |
| `headless` | `internal/platform/headless` | CGO_ENABLED=0 | 内存中的窗口；通过 `Window.Snapshot` / agent `shot` / `QUI_SNAPSHOT` 读回帧 |
| `glfw` | `internal/platform/glfw` | Windows | GLFW 3.3，只作窗口层 —— 不建 GL 上下文（`GLFW_NO_API`）；`WebGPURenderer` 直接画在原生窗口上（CAMetalLayer / HWND / X11 窗口）；没有 Dawn 时为 `CPURenderer`。其他平台仅在 `-tags qui_glfw` 时编译 |

应用调用 `window.SetRenderer(qui.NewAutoRenderer())` 或不设置：`AutoRenderer` 在任何提供 GPU 目标的表面（`cocoa`、`x11`、`glfw`）上、Dawn 可加载时解析为 `WebGPURenderer`，否则（`web`、`headless` 上始终）为 `CPURenderer`，后者直接呈现 CPU 帧（`platformSurface.presentCPU`）—— 因此桌面应用代码在各处无需修改。`GLRenderer` / `NewGLRenderer` 只作为 `AutoRenderer` / `NewAutoRenderer` 的 deprecated 别名保留；任何构建都不含 OpenGL。缺少 Dawn 时（记录一次日志）窗口呈现 CPU 帧，GPU 内容控件（scene3d、自定义着色器、GPU 钩子）不显示，`media.FrameView` 把帧画进 2D 层，`media.VideoView` 只显示背景。WebGPU 设备丢失或 surface 无法绑定时，窗口永久退到 CPU 路径。预编译 Dawn 覆盖 darwin/arm64、darwin/amd64、linux/amd64（没有 linux/arm64）；`cmd/qui-dawn` 以 `-mmacosx-version-min` = `$MACOSX_DEPLOYMENT_TARGET`（默认 11.0）链接 macOS dylib，但预编译的 Dawn 目标文件面向 macOS 26，更早的 macOS 不保证可用。无法识别的名字会报错并列出可用项 —— 拼错不应该看起来像“什么都没变”。

**shell 驱动的测试中的进程生命周期：** `go run` 不会把信号转发给子进程 —— 需要 `kill` 真正的宿主进程时，请始终用 `go build -o /tmp/app ./... && /tmp/app &`。`App.Run` 通过正常的关闭路径处理 SIGINT/SIGTERM（卸载 agent socket、运行 `OnClose` 回调）。

## 引擎架构

单线程循环，绑定在操作系统主线程上。每次 `Window.Step()` 会：排空任务队列 → tick 动画器 → 若有布局脏则重新布局 → **仅当脏区域非空时**才清除并重绘该区域。控件树、焦点、浮层、布局元数据和渲染状态都属于这个 UI goroutine；跨 goroutine 的代码走 `Window.PostJob` / `TryPostJob` / `PostPriorityJob`，agent 的读取侧代码走 `*Synced` API。

渲染是 Skia 形状的两层结构：上层的 `Canvas` 前端（状态栈、`Path`、`Paint`、着色器、滤镜、`SaveLayer`）位于下层产出像素的 `RasterBackend` 之上（`internal/render/backend_cpu.go`，唯一的实现；GPU 只呈现帧，不做光栅化）。文字使用 `go-text/typesetting` 的字形串整形，支持 OpenType GSUB/GPOS、Unicode bidi、UAX #14 换行和 UAX #29 字素簇边界；测量、绘制、PDF 输出、换行、命中测试、选区和编辑器 caret 共享同一套整形簇。

布局引擎有 `FlexLayout`、`GridLayout`、`FlowLayout`、`AbsoluteLayout`。有两条与 CSS 一致、但不知道就会踩坑的规则：`Grow > 0` 且未设 `Basis` 时隐含 `Basis = 0`；`Shrink` 默认是 1（用 `NoShrink: true` 关闭）。

完整内容见 [docs/architecture.zh.md](docs/architecture.zh.md)：帧循环、事件分发与坐标空间、视口缩放、主题、i18n、平台桥，以及 AI 原生内省界面。

## 应用开发界面：htmlcss + reactive

`htmlcss` 通过唯一的装配体 —— 活动元素 `El` —— 把 HTML + CSS 解析成控件树。它支持完整的选择器集（含交互状态）、`var()` + `:root`、简写属性、逐边边框的盒模型、阴影 / 渐变 / 透明 / transform、`position:relative`、overflow、`display:flex/grid`、列表标记、text-decoration/transform/overflow 与 white-space。重样式是子树作用域的。行内文字折进 `widgets.InlineBox` 里的 Unicode 整形 run，因此换行后的文字仍可参与跨控件选择。

`reactive` 在一个运行时上跑两套引擎：负责结构的 **reconciler**（`UseState`、带 key 的列表）和负责高频值的 **signal** 引擎（`Signal.Set` 直接调用控件 setter，跳过 render 过程）。`reactive/html` 是流式 DSL —— 每个标签都是 `h.Tag(...any) *Builder`，组件也可以写成 HTML 片段，用 `h.MustParse` 编译后通过扁平的 `Scope` 每次渲染填充。`h.Mount(window, css, app)` 为每个窗口接好样式引擎。

功能清单见 [docs/features.zh.md](docs/features.zh.md)，reactive 运行时深入解析见 [reactive/README.zh.md](reactive/README.zh.md)。

## AI 原生内省 + 可操作性

每个 qui 应用都内置一套无障碍 + 可操作的界面：读出界面（AX 树、DOM、计算样式、reactive 组件），并派发真实的点击 / 输入 / 滚动事件——既可以在进程内调用，也可以通过 `agent.BindEnv(window)` 走 CDP 形态的协议（Chrome DevTools Protocol：`Domain.method` 形式的 JSON-RPC，走 WebSocket 或 `POST /rpc`）。每个节点都有进程级、永不复用的 `nodeId`，在任何选择器里都能写成 `@N`；`Agent` 域为 LLM 提供紧凑的文本快照和自动等待的动作。服务默认走 UDS（可选 TCP + bearer），覆盖进程内所有窗口，在 `/llm.txt` 提供使用指南，在 `/json/protocol` 提供 schema。

```go
import "github.com/qizhanchan/qui/agent"

if srv, err := agent.BindEnv(window); err == nil && srv != nil {
	window.OnClose(func() { _ = srv.Stop() })
}
```

带 `QUI_AGENT=1` 运行，用 `cmd/qui-agent` 驱动（`snapshot`、`click`、`fill`、`press`、`wait`、`shot`、`pick`、`call` 等），或用 `qui-agent mcp`。设置 `QUI_AGENT_DEVTOOLS=1`（再加 TCP + token）后，Chrome DevTools 可以连上来使用 Elements / Styles 面板和屏幕投屏。在任意 qui 应用中按 `Cmd/Ctrl+Shift+A` 可切换窗口内叠加层，显示每个控件的 ID / 角色 / 名称，无需改代码。

## 约定

- **新代码放哪里：** 引擎改动 → 根包（仅当它影响引擎而非单个控件时），放进所属子系统的文件组。几何、颜色、画笔、路径或 Canvas 契约 → `internal/gfx`；字体、整形与文字排版 → `internal/typeset`；像素 → `internal/render`；新的 AppKit 桥 → `internal/platform/macos`（根包在 `native_*_darwin.go` 中保留纯 Go 一侧）。应用需要的内部层名字，在对应的根包门面（`gfx.go`、`typeset.go`、`render.go`，WebGPU 名字放 `render_gpu.go`）里加别名或包装函数。新控件 → `widgets/`（文件以控件命名）。CSS 特性 → `htmlcss`（在共享 applier 中实现，让两条路径都受益；同时补一个引擎测试，视觉相关时再补快照测试）。
- **面向用户的字符串：** 绝不在 `widgets/`、`htmlcss` 或引擎中硬编码。用 `qui.TOr(key, literal)`，这样没有目录的应用不受影响；给任何带文字的控件加一个在 Measure/Draw 时解析的 `TextKey` 式字段（见 `widgets/i18n.go`）。标题来自 key 的控件必须实现 `AccessibleNameKey()` —— 否则 `[key=]` 选择器会悄悄漏掉它。
- **依赖 locale 的缓存：** 任何缓存测量 / 整形结果的代码，key 里都要带上 `LocaleGeneration()`，就像 `FontRegistryGeneration()` 那样。reactive 运行时 → `reactive`；DSL 界面 → `reactive/html`。AX 覆写 → 各子包的 `accessibility.go`。协议域 → 根包的 `protocol*.go`，或所属子包的 `protocol.go`（htmlcss、reactive）；`agent/` 只做传输。平台代码遵循 `_darwin.go`/`_other.go` 拆分 —— 绝不把 darwin 代码散落到带 tag 和通用的文件里。窗口相关代码放进 `internal/platform/` 下的后端 —— 绝不放进根包；引擎需要 OS 的新能力时，加到 `internal/platform/contract` 并在每个后端实现。
- `widgets/` 文件使用 `import . "github.com/qizhanchan/qui"`（点 import）—— 这是唯一被允许的位置，其他位置一律正常限定包名。点 import 不会绕过未导出字段：用访问器（`Bounds()`、`Style()`、`Enabled()`）。
- Container 子类构造后必须调用 `SetSelf`。
- 测试使用根包 `testhelpers.go` 的 fixture：`NewTestWindow`、`NewMouseEvent`/`NewKeyEvent`/`NewCharEvent`/`NewScrollEvent`、`DrainJobsForTest`，以及由根包重新导出的 `RecordingCanvas`（来自 `internal/gfx`）与 `NewImageCanvas`（来自 `internal/render`）。测试模式窗口内联执行动作（无需帧泵）。内部层的测试放在该包内；需要窗口的测试留在根包。
- 做动画的控件实现 `Tickable`；文本输入实现 `IMEClient`；可聚焦控件实现 `Focusable() bool` + `SetFocused(bool)`。
- 依赖：`go-gl/glfw`（仅 Windows / `-tags qui_glfw`，只作窗口层，不建 GL 上下文）、`go-text/typesetting`、`golang.org/x/{image,net,sys,text}`。Dawn 是运行时库（`cmd/qui-dawn`），不是 Go 依赖。

`CLAUDE.md` 和 `AGENTS.md` 是指向本文件的符号链接，因此编码 agent 读到的是同一个首页。

## 许可证

基于 MIT 许可证发布 —— 详见 [LICENSE](LICENSE)。

```text
MIT License

Copyright (c) 2026 qizhanchan

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
