# RFC 0009：q-browser 多进程模型（草案）

状态：M0–M5 已实施（2026-11-28），见 §9；M6（OOPIF）、M7 未排期。承接 [RFC 0005](0005-page-thread.zh.md) §5 里列为 P6 的"多进程"。
参照：Chromium 源码 `/opt/cpp_work/chromium/src`（`docs/process_model_and_site_isolation.md`、`content/browser/renderer_host/render_process_host_impl.cc`、`content/browser/site_instance_impl.cc`、`content/browser/security/cpsp/child_process_security_policy_impl.cc`、`services/network/public/cpp/orb/`、`sandbox/policy/mac/renderer.sb`）。

## 1. 结论先行

**有必要做，但理由和 Chromium 不完全一样，范围也应该比 Chromium 小。**

- Chromium 做多进程，最初最重的理由是**安全**：Blink / V8 是 C++，加上 JIT，renderer 被打穿（任意代码执行）是常态威胁，必须靠进程 + 沙箱 + 站点隔离兜底。
- q-browser 的页面代码是 **Go + sobek 解释器（无 JIT）**，内存安全，这条理由弱很多（但没有消失，见 §2.4）。
- 真正让 q-browser 需要进程的，是 **Go 运行时在单进程里解决不了的四件事**（§2.1–2.3）：致命错误无法恢复、卡死的 goroutine 杀不掉、所有标签共用一个 GC 堆、拿不到 OS 级的资源控制。这四件事线程模型（RFC 0005）原理上就做不到，再怎么打磨也不行。
- 好消息是 RFC 0005 / 0007 已经把最难的接口做成了**可序列化的形状**：页面以"提交一帧"的方式交出 **CPU 光栅好的瓦片**（`PageTile`，`image.RGBA`），输入 / IME / 弹层走消息通道，外壳只读镜像（`TabHandle`）。拆进程主要是把这条线换成 IPC + 共享内存，而不是重写渲染。

建议路线：**先做"按站点的 renderer 进程 + 浏览器进程里的网络与存储服务 + 崩溃/卡死/内存治理"（M0–M3），再做站点锁与浏览器侧校验（M4）和 macOS 沙箱（M5）；跨站 iframe 进程外（OOPIF）暂不做**，跨站 iframe 留在父页面进程，与 Chromium 在 Android 上的"部分站点隔离"同档。

## 2. 为什么线程模型不够

### 2.1 致命错误：一个页面带走整个浏览器

`crash.go` 的 `recover()` 只能接住普通 panic。下面这些在 Go 里是 `fatal error`，**不可恢复，整个进程退出**：

| 情况 | 在浏览器里怎么触发 |
|---|---|
| goroutine 栈超过上限（默认 1 GB） | 极深的 DOM 嵌套让递归的样式 / 布局 / 序列化爆栈；sobek 的 JS 栈深有限制，但 Go 侧递归没有 |
| `concurrent map read and map write` | 页面线程化以后任何一处遗漏的共享状态（`frames.go` 的 `frameStates`/`bridges`、`ports.go` 的 `portHub` 这类进程级表都加了锁，但这是靠纪律） |
| 内存耗尽 | 单个页面跑飞的分配（大 canvas、无限增长的数组）让整个进程 OOM |
| 没有 recover 的 goroutine 里 panic | 页面起的任何后台 goroutine（解码、fetch 回调、worker） |
| cgo 里的段错误 | `qui/media` 的 AVFoundation 后端、`internal/wgpu`（Dawn）；另外 `qui/media/internal/av1`、`internal/render` 等十几个包用了 `unsafe` |

多进程后，这些只让一个 renderer 进程退出，外壳显示"页面崩溃"，其它标签不受影响。

### 2.2 卡死：goroutine 杀不掉

Go 没有终止 goroutine 的手段。今天的"页面无响应"（`hangWatch`，15 s + 1 s 心跳）能把**JS** 打断（`vm.Interrupt`），但如果卡在 Go 侧（布局死循环、样式重算的病态情况、cgo 调用阻塞），用户点"关闭标签"后：`TabHandle.Close` 关掉 host，`sharedThread.release` "不等它"——**那个线程永远留在进程里**，继续吃一个核和它持有的全部内存，直到浏览器退出。与它同线程的另一个同站标签也一起卡住。

多进程后，"关闭 / 等待"对话框的"关闭"就是 `kill`，资源当场还给 OS。

### 2.3 一个 GC 堆、一份内存账

- **GC 成本跟着全体标签走**：Go 的 GC 是整个进程一个堆。modelscope 1.75 GB、GitHub ~0.9 GB 时，每轮标记都要扫所有标签的活对象，标记期间的 assist 会拖慢**正在交互的**那个页面；后台标签即使完全空闲，也在为前台标签的分配付 GC 账。分进程后每个堆小而独立，空闲的后台进程根本不触发 GC。
- **回收不干净**：关掉一个标签，Go 堆的空间要等 scavenger 慢慢还，碎片也留着；`QB_MEMLIMIT`/`SetMemoryLimit` 是全进程一个数。分进程后关标签 = 进程退出，内存立刻归零；每个 renderer 可以有自己的 `SetMemoryLimit`，超限的是那一个页面。
- **账算不清**：现在无法回答"哪个标签占了多少内存 / CPU"。进程是 OS 能直接计量的单位，任务管理器、按内存压力丢弃后台标签（Chromium 的 tab discarding）都以它为基础。
- **优先级**：后台标签所在进程可以降 QoS（macOS `taskpolicy` / `setpriority`，Chromium 对后台 renderer 也这样做），线程级做不到同样的效果。

### 2.4 安全：理由变弱，但没有消失

- 内存安全的 Go + 无 JIT 的解释器，让"renderer 被拿下任意代码执行"难很多。但 cgo、`unsafe`、媒体解码（解析不可信输入的典型高危区）仍在页面进程里。
- 更现实的威胁是**逻辑漏洞**：同源检查、CORS、`postMessage` 源判断、存储分区写错一处，页面就能读到别站数据——单进程里所有站点的 Cookie、localStorage、IndexedDB、历史都在同一个地址空间。Chromium 的应对是"浏览器侧强制"（`ChildProcessSecurityPolicy::CanAccessDataForOrigin` 的 jail / citadel 检查）：renderer 说自己是哪个站点不算数，浏览器按进程锁判断。这套在单进程里不存在，因为没有一个"不可信的一侧"。
- Spectre 类旁路：解释器下实用性低，`SharedArrayBuffer`/`crossOriginIsolated` 目前也没开放；以后若开放，就需要进程隔离做前提（Chromium 同样要求）。

### 2.5 代价（为什么 RFC 0005 当时没先做）

RFC 0005 §5 的判断仍然成立："跨进程传输显示列表和位图、跨进程 IME 和弹层、进程管理，工程量是线程方案的数倍"。现在情况变了的是：

- 线程方案已经落地，接口形状（PageFrame 提交、消息通道、镜像）是现成的；
- qui 的光栅在页面一侧完成，跨进程只需要传**像素瓦片**，不需要像 Chromium 那样序列化 `PaintRecord` 再在 GPU 进程里光栅——这是 Chromium 软件合成路径的形状，简单得多。

剩下的真实代价：每进程的固定内存（§6.1）、同步 API 变成 IPC（§4.4）、agent / DevTools 跨进程（§4.6）、测试与调试复杂度。

## 3. Chromium 的做法（只取需要的部分）

| Chromium 概念 | 含义 | q-browser 取舍 |
|---|---|---|
| Browser 进程 | UI、导航决策、存储、权限、进程管理 | 照搬：现在的 `shell` + `browser` 外壳部分 + `store` |
| Renderer 进程，按 **SiteInstance**（站点 = scheme + eTLD+1）分配 | Blink + V8 | 照搬，粒度沿用 `threads.go` 的 `SiteOf` |
| 进程复用：`kProcessPerSiteUpToMainFrameThreshold`、进程上限 | 上限 = 物理内存/2 ÷ 85 MB，夹在 [3, 82]（`render_process_host_impl.cc` `GetMaxRendererProcessCount`） | 沿用 `siteThreadTabs`（同站最多 2 个标签共享）+ 按实测每进程开销算上限 |
| Spare renderer（`spare_render_process_host_manager_impl.cc`） | 预先拉起一个空 renderer，导航时直接用 | 做：Go 进程启动快，但字体 / UA 样式 / sobek 内建脚本的预热要时间 |
| Network service（独立进程或浏览器内） | 网络、Cookie、HTTP 缓存、CORS、ORB | 放**浏览器进程**内（不单独起进程），renderer 通过 IPC 发请求 |
| GPU / Viz 进程 | 光栅、合成、呈现 | **不做**：qui 光栅在 CPU，Dawn 只做呈现，留在浏览器进程 |
| Utility 进程（音视频解码、数据解码） | 隔离高危解析 | 后续可选：把不可信媒体解码挪进 utility 进程 |
| OOPIF（跨站 iframe 进程外） | 完整站点隔离 | **暂不做**（§5 M6） |
| 沙箱（macOS Seatbelt `renderer.sb`） | renderer 无文件 / 网络 / 窗口权限 | 最后做（M5），前提是 renderer 已经不需要直接访问这些 |
| Mojo / ipcz | IPC、句柄传递、共享内存 | 自己做一层很薄的：socketpair + 定长帧 + 共享内存，见 §4.2 |

## 4. 目标架构

```
┌──────────────────────── 浏览器进程 (qbrowser) ────────────────────────┐
│ UI 线程：shell（标签栏/地址栏/菜单）、PageView 合成、WebGPU 呈现        │
│ 进程管理：RendererHost（启动/复用/上限/spare/崩溃/卡死/kill）           │
│ 服务：NetworkService(netx.Loader+HTTP缓存+Cookie+CORS/ORB)             │
│       StorageService(localStorage/sessionStorage/IDB/历史/权限)        │
│       系统服务(剪贴板/文件对话框/下载/通知/打印)                        │
│ 安全策略：进程锁表 + 每条 IPC 的 CanAccessDataForOrigin 校验            │
└───────────────▲──────────────────────────────▲────────────────────────┘
                │ socketpair（控制 / 服务消息）   │ 共享内存（瓦片、大响应体）
┌───────────────┴───────────── renderer 进程 (qbrowser --type=renderer --site=…) ┐
│ 页面线程（现有 qui.PageThread / PageHost，一个进程里可有 1–2 个同站标签）       │
│ DOM / sobek / htmlcss 样式布局 / CPU 光栅 → PageTile 写入共享内存               │
│ iframe（含跨站，M6 之前）、Worker、媒体解码                                    │
└──────────────────────────────────────────────────────────────────────────────┘
```

### 4.1 进程分配

- 单位是**站点**（`SiteOf`），与现在的线程分配同一规则；同站标签共享进程直到 `siteThreadTabs`，超过开新进程。
- **跨站导航换进程**（现在是"标签导航到别处仍留在原线程"）：导航提交前按目标站点选 / 起 renderer，旧页面 paint holding 到新进程首帧（RFC 0005 已有 paint holding）。`about:`、`data:`、内部页面各自走"无站点"进程或浏览器进程内渲染（内部页面是可信的，可以继续用线程模式）。
- 进程上限：M0 实测单进程开销后定公式，参照 Chromium "物理内存一半 ÷ 每进程估计值"；超过上限时同站优先、再按最近最少用复用（这时站点隔离降级，M4 的 citadel 检查兜底）。
- 保留 `QB_PROCESS_MODEL=threads|process` 开关，threads 即今天的行为，用于对照和二分。

### 4.2 IPC

不引入 Mojo / protobuf 这类重依赖：

- **控制通道**：每个 renderer 一对 `socketpair(AF_UNIX, SOCK_SEQPACKET)`（macOS 不支持 SEQPACKET 时用 `SOCK_STREAM` + 长度前缀帧）。消息 = `type uint16 + id uint32 + payload`；payload 用代码生成的定长二进制编解码（与 qui agent 协议的 schema 同一套生成方式），不用 `encoding/gob`（反射慢、不适合不可信输入）。**浏览器侧把每条 renderer 消息当不可信输入解码**，长度、枚举、坐标都校验（安全策略要求）。
- **句柄传递**：`SCM_RIGHTS` 传 fd（共享内存段、管道）。
- **共享内存**：瓦片池用 `shm_open`/匿名 `mmap` 段，按 256 px 瓦片切片；`PageTile.Pix` 改为指向共享段的切片，`refs` 归还走消息（就是 RFC 0007 C3 已有的 ReturnedResource 语义）。浏览器侧用 `writeTexture` 上传脏瓦片（即今天 `QUI_WEBGPU_SHARED=0` 的路径）；以后再做 IOSurface 经 mach port 传递实现零拷贝（Chromium 的 `MachPortRendezvous`），不在第一期。
- **同步调用**：只给少数必须同步的 Web API 用（§4.4），带超时；浏览器 UI 线程**永远不发同步请求给 renderer**（Chromium 同规则：浏览器不等 renderer）。

### 4.3 PageHost 跨进程

qui 侧：`PageHost` / `PageView` 已经只通过"提交 + 消息"交互，加一个传输抽象：

- `PageHostTransport` 接口：in-process（现状，直接传指针）与 IPC 两个实现；`PageFrame` 的瓦片列表、滚动层、overlay draws、`PageMeta`，以及反方向的输入事件、IME、尺寸 / DPR / 主题、`PreviewZoom`，都定义成可编码的结构体。
- 页面弹层（RFC 0005 P4 已经是窗口内 overlay）随帧提交，不用跨进程开窗。
- 视频：`CrossThreadRetainedCanvas` 换成共享内存帧 + 帧号；RFC 0005 记录的"页面线程卡住时视频也停"问题保留（以后视频解码挪进 utility 进程可解决）。

### 4.4 网络与存储服务

这是工程量最大的一块：今天 `Tab` / `js.Runtime` 直接调 `netx.Loader` 和 `store.Profile`，要全部收口成服务接口。

| 能力 | 方式 | Chromium 对照 |
|---|---|---|
| fetch / XHR / 子资源 / 导航请求 | renderer 发请求描述，浏览器执行，响应头走消息、响应体走共享内存流 | `URLLoaderFactory` + data pipe |
| HTTP 缓存、HSTS、CSP 报告、混合内容 | 留在浏览器 | network service |
| CORS / ORB | 移到浏览器侧执行（renderer 不可信，不能由它判断）；ORB 拦截跨站的 HTML/JSON/XML 进 renderer | `services/network/cors`、`orb_impl.cc` |
| `document.cookie` | 同步 IPC + renderer 内按站点缓存、变更通知失效 | `RestrictedCookieManager` |
| localStorage | renderer 内缓存整个 area，写入异步提交，`storage` 事件由浏览器广播 | `StorageArea` + 本地缓存 |
| IndexedDB | 异步 IPC（API 本身就是异步） | IDB 在浏览器 / storage service |
| 字体文件 | renderer 只读系统字体目录（沙箱放行）；Web 字体由网络服务下载后传字节 | 字体代理 / 沙箱放行 |
| 剪贴板、文件选择、下载、通知、权限 | 全部经浏览器，带用户手势校验 | 同 |

`ports.go` 的 `portHub`（MessageChannel）在同进程内保持；跨进程的 `postMessage`（opener 是别的站点进程时）经浏览器转发。

### 4.5 崩溃、卡死与资源治理

- renderer 退出（任何原因）→ 浏览器收到 EOF / `SIGCHLD` → 该进程上所有标签显示"页面崩溃"（复用 `crash.go` 的页面）；崩溃日志（stderr 里的 Go 栈）存到 profile 目录，供调试。
- 卡死：沿用 `hangWatch` 的 1 s 心跳，改成跨进程 ping；对话框"关闭"= `SIGKILL`。
- 每进程 `SetMemoryLimit`（按系统内存与进程数分配），超过硬上限由浏览器杀掉并显示"内存不足"页（Chromium 的 OOM 页同理）。
- 后台标签：进程降 QoS；内存压力下按 LRU 丢弃后台标签（只留 URL 和滚动位置，切回时重载）。
- 任务管理器（内部页 `about:processes`）：每个进程的站点、标签、RSS、CPU。

### 4.6 agent / DevTools / 测试

- qui agent 协议今天按"窗口"暴露目标，页面窗口是 `iframe` 子目标（RFC 0005 P5）。多进程后，renderer 进程内跑自己的 agent 端点（UDS），浏览器的 agent 服务把页面目标**代理**过去（Chrome 的 DevTools 也是浏览器代理到 renderer）。`qui-agent`、sitecheck、`dbg-*.mjs` 对外接口不变。
- DevTools 面板：已经是"标签线程上的第二个 PageHost"，进程化后它跟着 renderer 走，对外仍是一个 PageView。
- 回归：sitecheck core 档、prbench 三项指标、qb-corpus 在 `process` 和 `threads` 两种模式下都跑；性能预算仍是 ≤ 2× Chromium（`q-browser` 现行标准）。

## 5. 分阶段

| 阶段 | 内容 | 验收 |
|---|---|---|
| **M0 收口与测量**（仍单进程） | ① `Tab`/`js` 对 `netx`、`store`、系统服务的调用全部经接口（`NetworkService`、`StorageService`、`HostServices`），in-process 实现；加 archtest 式检查：renderer 侧包不得 import `store`、不得直接用 `netx.Loader`。② 清点进程级全局状态（`frames.go`、`ports.go`、`storage.go` 的 `memLocal`、qui 的字体 / 字形缓存……）并标注"进程内共享 / 必须分到浏览器"。③ 实测：一个空 renderer（about:blank）和 react.dev / GitHub PR 页的 RSS、启动到首帧时间，得出每进程固定开销 | 现有测试全绿；给出实测表；据此确认或调整 M1 之后的计划（若固定开销 > 150 MB，先做字体 / UA 样式共享内存再继续） |
| **M1 renderer 进程** | `qbrowser --type=renderer`；控制通道 + 共享内存瓦片；`PageHostTransport` IPC 实现；输入 / IME / 尺寸 / 主题 / 缩放；网络、Cookie、存储经 IPC；`QB_PROCESS_MODEL` 开关 | sitecheck core 档在 process 模式全过；prbench 三项不比 threads 模式慢 15% 以上；UI 延迟（`QB_DEBUG_UILAT`）不退化 |
| **M2 崩溃 / 卡死 / 内存** | 崩溃页、kill、每进程内存上限、OOM 页、后台 QoS、`about:processes`、spare renderer | 注入测试：Go 侧死循环、爆栈、OOM、cgo 段错误各一个页面，浏览器和其它标签存活且可用；关闭卡死标签后 CPU 与内存回落 |
| **M3 进程分配完善** | 跨站导航换进程 + paint holding；进程上限与复用；内部页面策略；agent / DevTools 代理 | 打开 30 个不同站点标签，进程数与内存符合上限公式；agent 全部用例在 process 模式通过 |
| **M4 站点锁与浏览器侧校验** | 进程锁表；每条存储 / Cookie / 权限 IPC 做 jail + citadel 检查；CORS、ORB 移到浏览器 | 构造"伪造来源"的 renderer 消息测试，全部被拒并杀掉该 renderer（Chromium 的 bad-message 处理） |
| **M5 macOS 沙箱** | renderer 启动后 `sandbox_init` 一份参照 `sandbox/policy/mac/renderer.sb` 的 Seatbelt 配置：禁网络、禁写文件、只读字体与自身二进制 | renderer 内尝试打开 `~/` 文件或建 socket 失败；所有 core 站点照常 |
| M6（暂不排期）OOPIF | 跨站 iframe 进程外：跨进程帧树、iframe 区域合成、跨进程输入路由与 `postMessage`、跨进程 `window.parent` 代理 | 视 M4 后的安全需求再评估 |
| M7（可选）utility 进程 | 不可信媒体 / 图片解码移出 renderer | — |

M0 可以马上开始，且即使最后不进程化，它带来的边界清晰本身也有价值。M1–M2 是收益最集中的部分（稳定性 + 内存治理）。

## 6. 风险与对策

### 6.1 每进程固定内存

Go 运行时本身只有几 MB，真正的大头预计是**每个进程各加载一份**的东西：系统字体与 CJK 回退字体的解析结果、字形掩码缓存、UA 样式表与 htmlcss 规则索引、sobek 内建脚本的编译结果（`sobek-interpreter` 轮次里"内建脚本只编译一次"在多进程下变成每进程一次）。M0 实测。对策按需：

- 同站共享进程（已有）+ 进程上限；
- 字体文件 `mmap` 只读共享（OS 页缓存天然共享），解析后的结构尽量懒加载；
- 进一步可以把内建脚本编译结果、UA 规则索引序列化成文件 `mmap`（类似 V8 snapshot），是 M3 之后的优化。

### 6.2 延迟

- 瓦片多一次共享内存写 + 上传，与 `QUI_WEBGPU_SHARED=0` 相同量级，可接受；零拷贝 IOSurface 作为后续优化。
- `document.cookie`、`localStorage` 读用 renderer 缓存，不走往返；网络请求多一次本地 IPC（微秒级），相对网络延迟可忽略。
- 导航换进程：spare renderer 抵消启动时间。

### 6.3 工程量与回归

最大的一块是 §4.4 的服务收口——`internal/js`（~2 万行）里调用网络与存储的点很多。M0 先在单进程里完成收口，可逐步合入、逐步验证，不需要大爆炸切换。`threads` 模式长期保留，回归可以随时对照。

### 6.4 调试

多进程后 `dlv` 需要 attach 到 renderer；`QB_DEBUG_*` 环境变量要传给子进程；崩溃栈要收集。M1 一起做：renderer 继承环境变量，stderr 按进程前缀汇入浏览器日志，`QB_RENDERER_WAIT_DEBUGGER=1` 让 renderer 启动后等待 attach（Chromium 的 `--renderer-startup-dialog`）。

## 7. 考虑过、没有采用的

- **继续只用线程，加固 recover**：§2.1–2.3 的问题是 Go 运行时的性质，无法在进程内解决。否决。
- **每标签一个进程（不按站点）**：隔离更强，但同站多标签内存翻倍，且同站多标签之间的 `window.opener` 脚本访问必须在同进程（同一 agent cluster）。按站点 + 阈值共享与 Chromium 一致。
- **一开始就做完整站点隔离（含 OOPIF）**：OOPIF 是 Chromium 花了数年的工作，涉及帧树、布局、输入、焦点、无障碍全部跨进程；在 Go + 内存安全引擎下收益不足以抵消。留到 M6 再评估。
- **独立 GPU 进程**：qui 不在 GPU 上光栅，GPU 只呈现，Dawn 崩溃的代价与浏览器 UI 一致，不值得多一跳。页面开放 WebGPU / WebGL 内容时再议。
- **独立网络进程**：Chromium 在桌面上默认把 network service 放独立进程，主要为了崩溃隔离和沙箱化网络栈（C++）。Go 的 `net/http` 风险低，先放浏览器进程；若需要再拆，接口不变。
- **gob / JSON 做 IPC 编码**：反射开销大，且对不可信输入不够严格；用生成的定长编码。

## 8. 待定问题

1. 每进程固定开销的实测值（M0），决定进程上限公式和是否要先做共享 snapshot。
2. 跨站导航换进程时，`window.opener` 关系（同 browsing context group 的跨站弹窗）如何处理——Chromium 用 BrowsingInstance 内的跨进程代理；M3 之前先让带 opener 的跨站弹窗留在开启者进程。
3. go-code 等普通 qui 应用的 `qui.PageHost`（RFC 0005 P5b）是否也提供进程模式——建议不提供，应用内嵌 HTML 面板是可信内容，线程足够。

## 9. 实施记录（2026-11-28）

代码在 q-browser（`internal/ipc`、`internal/browser/{process,remote_tab,page_side,protocol,orb,sandbox_*}.go`、`internal/netx/remote.go`、`internal/store/remote.go`）和 qui（`page_host_remote.go`）。`QB_PROCESS_MODEL=threads` 保留 RFC 0005 的行为。

### 9.1 与设计不同的地方

- **IPC 编码**：没有做代码生成的定长编码，改成“JSON 元数据 + 二进制块”。元数据都很小（命令、镜像状态、帧的瓦片表），JSON 用 `DisallowUnknownFields` 严格解码，长度在分配之前检查；大块数据（响应体、IDB 快照、下载）走二进制块，瓦片走共享内存。实测输入、帧消息的开销远低于一帧的预算，没有必要上生成器。
- **共享内存由浏览器分配**：渲染进程要内存时发 `shm.alloc`，浏览器 `shm_open` 后立即 unlink，把 fd 传过去。这样沙箱里的渲染进程不需要创建共享内存的权限，浏览器也能按“这是我分配的段”校验帧里的每个瓦片。
- **滚动层跨进程（2026-11-28 第二轮）**：渲染进程的页面窗口用 `NoScrollHoles`（滚动层照常提交，但帧里不留洞），每帧把滚动层描述（层 id、视口、内容尺寸、偏移、瓦片表）放进元数据，新的层瓦片像素放进二进制块；浏览器校验后拷进自己的堆，交给 `CommitRemoteFrame` 的 `Layers`，由 UI 线程按 RFC 0005 §3.3 合成和滚动。UI 线程上滚了的偏移经 `tab.scroll` 送回页面。不做零拷贝：层瓦片只在新内容露出时传，prbench 没有显示退化。`QB_REMOTE_SCROLL_LAYERS=0` 回到第一轮的“滚动区画进帧里”。
- **粘贴板、音频经浏览器（第二轮）**：渲染进程里装 `remoteClipboard`（`clip.get` / `clip.set`）和 `media.SetAudioOutput` 的远端声卡（`audio.open/write/ctl`，PCM 走二进制块，浏览器每 20 ms 回报播放位置作为时钟）。浏览器只在最近 2 s 内有过用户输入（键盘、鼠标按键、输入法提交）时才允许读粘贴板，每进程最多 16 个声卡。沙箱随之去掉 pasteboard、coreaudiod、IOKit 和音频插件路径。
- **弹窗与 opener（第二轮）**：带 opener 的弹窗（`window.open` 未带 `noopener`）开在开启者的页面线程上——进程模式下就在开启者的渲染进程里，以后访问什么站点都不换进程（没有 `CrossSite` 钩子）。`window.opener` / `window.open` 的返回值是跟随标签（而不是某个文档）的 WindowProxy：同源时经 frames 的膜同步访问，跨源只有 postMessage、closed、close、focus、location 赋值。这是 §8 问题 2 的“留在开启者进程”方案，不做 Chromium 的跨进程代理；代价是 OAuth 一类弹窗里的第三方站点与开启者同进程。`window.open` 需要 5 s 内的用户手势（弹窗拦截）。
- **跨站重定向换进程（第三轮）**：标签有站点锁时（`CrossSite` 钩子），顶层文档请求带 `Request.SiteLocked`。浏览器发现重定向把它带到当前进程不能代表的站点，就不交付响应，回 `netx.CrossSiteError{URL}`；渲染进程把当前历史条目改成最终 URL（POST 变 GET），走与跨站导航相同的 `tab.xsite` 换进程，新进程再请求一次最终 URL。Chromium 把响应转交给新进程，省掉这次重复请求；这里换来的是实现简单。
- **COOP（第三轮）**：渲染进程按 HTML 规范比对 Cross-Origin-Opener-Policy（`coop.go`，只认 https 和本机地址）。弹窗新文档的策略与它替换的文档（第一个文档用开启者的策略）不匹配时，弹窗离开开启者的浏览上下文组：开启者手里的句柄读到 `closed`，弹窗里 `window.opener` 为 null。浏览器负责进程那一半：顶层文档带了非 `unsafe-none` 的 COOP、而当前进程不能代表它的站点时，同样回 `CrossSiteError`，弹窗切断 opener 后换到自己站点的进程。设了 COOP 的站点（OAuth 提供方、银行）因此不会和开启者同进程，这缓解了“弹窗留在开启者进程”的代价。没做的：开启者自己导航到带 COOP 的文档时切断它的弹窗；报告（report-to）。
- **站点锁是“授权集合”，不是单一站点**：没有 OOPIF，跨站 iframe 留在父页面的进程里，所以一个渲染进程合法地要访问多个站点的 Cookie / 存储。浏览器按“我交付给它的文档”授权：网络服务每交付一个文档请求（导航、iframe），就把最终 URL 的站点加进该进程的集合；进程数超上限共享进程时，也把新站点加进去。Cookie、localStorage、IndexedDB、历史、CORS 的 `From`、WebSocket 的 `Origin`、请求声称的文档 URL 都按这个集合检查（Chromium 的 jail 检查）。这是“部分站点隔离”：渲染进程若被攻破，可以伪造一个 iframe 文档请求来获得某个站点的授权——与 Chromium 在 Android 上不做全站隔离时的弱点同类，要彻底解决需要 M6。
- **ORB**：跨站（不在授权集合里）、非文档、非 CORS 的子资源，如果类型和内容都表明是 HTML / JSON / XML（或带 nosniff），交给渲染进程时去掉响应体。被标成 text/html 的脚本照常可用（与 Chromium 的嗅探一致）。
- **明确的伪造直接杀进程**：帧越界、冒充别的站点读写 Cookie / 存储、冒充别的源发 CORS / WebSocket，浏览器回绝后杀掉该渲染进程（Chromium 的 bad message）。请求声称的文档 URL 不在授权集合里时只回绝不杀。
- **媒体解码**：沙箱里没有平台解码器的服务，渲染进程默认用纯 Go 管线（`QUI_MEDIA_BACKEND=golang`，显式设置时以设置为准）。
- **DevTools**：做成渲染进程里的第二个页面（与标签同线程），浏览器像显示标签一样显示它；`internal/devtools` 依赖 `browser` 包，所以工厂函数由 shell 包在 `init` 里注入（渲染进程是同一个可执行文件，同样会执行）。

### 9.2 实测

- **每进程固定开销**（phys_footprint，1280×660，dpr 2）：example.com threads 234 MB → 进程模式 154 + 140 = 294 MB（+60 MB）；react.dev 419 MB → 159 + 279 = 438 MB（+19 MB）。远低于 §5 M0 设的 150 MB 门槛，所以没有先做共享 snapshot。渲染进程的大头是页面像素（窗口帧 + 已提交瓦片，约 57 MB），不是运行时。
- **进程上限**：按“内存一半 ÷ 150 MB”，夹在 [3, 82]。
- **sitecheck core 档（12 站，4 并发）**：进程模式（含沙箱）与 threads 模式失败项相同——apple / bbc / mdn / react 的布局差（B）、wiki-en 的滚动与菜单（两种模式都失败，与进程无关）、github-repo 的一个点击在 4 并发下偶发（单独跑通过）。rust-lang 的 `selectOption` 在加了 `QBrowser.pageCall` 代理后通过。
- **prbench（第二轮，交替各跑多次取中位数）**：进程模式 / threads 模式 load 6.7 / 6.5 s，files 1.96 / 2.13 s，conv 1.14 / 1.13 s，持平。第一轮的进程模式 load 慢（7.4 vs 5.8 s）是渲染进程漏了 `loadBurst` 的 GC 策略和内存上限，大部分时间在 GC；另外 prbench 原来测到的其实是页面线程标签（无站点的新标签导航后没进渲染进程），也一并修了（`moveToRenderer`）。
- **页面忙时滚动**（`TestRemoteScrollWhilePageBusy`）：页面线程死循环 3 s 期间，浏览器 UI 线程几十毫秒内就滚动了画面；`QB_REMOTE_SCROLL_LAYERS=0` 时该测试失败（符合预期）。
- **沙箱里的粘贴板和音频**（`TestSandboxedRendererClipboardAndAudio`，真实子进程）；弹窗（`TestPopupOpener`，threads / process 两种模式）：跨站弹窗与开启者同进程，postMessage 双向可达，跨源读 `location.href` 是 SecurityError，`w.close()` 后 `w.closed === true`。
- **prbench 偶发卡死（第三轮调查）**：第二轮在约 35 次里出现两次，现象是渲染进程启动后约 60 s 没有动静，之后页面继续。之后连跑 51 次（开沙箱和不开沙箱都试了，一部分与模糊测试并行加负载）没有复现，原因未定。可能是 Go HTTP/2 连接已死时，请求要等 30 s 的 `ResponseHeaderTimeout` 才失败，但没有证据，所以没改代码。prbench 现在会在某阶段超过 `stall=`（默认 20 s）时自动抓浏览器和渲染进程的 goroutine，下次复现就有现场。
- **模糊测试（第三轮）**：`FuzzBrowserMessages` 把任意消息（31 种渲染进程→浏览器消息加未知名字，任意元数据和二进制块）经真实通道发给浏览器，要求浏览器回复、拒绝或杀掉渲染进程，不能 panic、不能不回复；跑 8 分钟，唯一的发现是 harness 的误报（把普通消息当调用发出、等回复）。`FuzzIPCFrames` 把任意字节当帧写进连接，要求读端出错结束，不 panic、不阻塞；跑 415 万次无问题。离线进行（replay loader），不碰网络、磁盘、粘贴板和声卡。
- **故障注入**（地址栏 `qbrowser://crash|hang|oom|stackoverflow|segv`）：浏览器和另一站点的标签都存活；崩溃、爆栈、写只读内存显示“Aw, snap!”，内存超限显示“Out of memory”，卡死 15 s 后出现 Wait / Exit page 提示条，Exit page 杀掉进程；Reload 在新进程里恢复页面。
- **沙箱**（`TestRendererProcessIsSandboxed`，真实子进程）：读、写用户文件，列目录，连 TCP，启动进程全部 `operation not permitted`；页面（含中文回退字体）照常渲染；视频（经浏览器下载）和 WebSocket（握手在浏览器、帧走传入的 socket）在沙箱里可用（`TestSandboxedRendererMediaAndWebSocket`）。

### 9.4 第四轮：进程模式与线程模式走同一条合成路径（2026-11-28）

第二轮的“滚动层跨进程”用的是 `NoScrollHoles`：帧里保留滚动内容，宿主只在超前时用层瓦片画。这条路径只有进程模式走，问题都出在它身上（整帧重画和拷贝、宿主 CPU 合成、fixed 盒子下的旧内容条带）。这一轮把它换掉：

- **渲染进程的页面照常留洞**（RFC 0007 C3）。帧里只剩不随内容滚动的东西；洞层随帧过进程边界：瓦片走共享内存槽位（带 `Base` / `Dirty`，宿主可以局部上传），backdrop 滤镜以数据形式传（`htmlcss.DescribeFilter` / `BuildFilter`，浏览器侧按上限重建：最多 8 步、半径 ≤ 512 px；形状是折线多边形）。`CommitRemoteFrame` 接受洞层，`PageView` 用同一个 GPU 场景合成。视口内的层瓦片必须和帧同一条消息到（洞里的内容别处没有），预绘区的仍按预算分批。
- **“合成器在哪”**：没有像 Chromium 那样在渲染进程里加合成线程，滚动仍由浏览器 UI 线程上的 `PageView` 做。理由：Go 没有线程优先级，渲染进程里的合成协程要和光栅 worker、页面线程抢 P；放在浏览器进程里，滚动与渲染进程的负载天然隔离（Chromium 用合成线程换来的正是这一点）。代价是浏览器要合成不可信进程给的层，所以每一项都校验。以后要搬，搬的是 `rebuildScene` 的输入，帧格式不用变。
- **IPC**：发送排队、写协程写出，`Send` 不等对端（UI 线程和页面线程不会被对端或排在前面的大消息堵住）；`SendWait` 和带大块数据的回复等写完（反压）；`Close` 先把队列写完（最多 250 ms）。套接字两端缓冲 4 MB；读端一帧分配一次。
- **修掉一个死锁**：发帧协程持锁等浏览器回复、读协程等同一把锁（见 q-browser `docs/debugging.md`）。

`QB_REMOTE_SCROLL_HOLES=0` 保留旧路径用于对照。验收：`TestRemotePageCompositesLikeThreadedPage`（两种模式在静止、滚动后、宿主超前三种状态下画面一致）、`tools/probe/fling.sh`、`tools/probe/modecmp.sh`。实测见 q-browser `docs/debugging.md`「进程模式下滚动卡、白屏、页面卡住」。

### 9.5 第五轮：合成器动画过进程边界（2026-11-28）

§9.4 之后滚动走同一条路径了，但动画层没有：页面线程的页面把跑马灯这类“位移是时间的函数”的层交给宿主的合成线程（`PageRetainedDraw.Draw`，一个闭包），远端页面过不去，退回每帧重画并提交瓦片——react.dev 跑马灯处两个进程合计 62% 的核。

做法：闭包之外再给一份数据描述 `OverlayScene`（`page_overlay_scene.go`）：每层的位图、显示区域、动画曲线在一个周期内的位移采样。`PageHostConfig.OverlayScenes` 让页面一侧只提交“能被描述”的叠加层（`describedSinkCanvas`；画在帧下面的 under draw——视频——不提供，仍画进帧里），`RemoteFrame.Draws` 把它们带到宿主，宿主用 `OverlayScene.Draw` 生成绘制函数，之后与页面线程的叠加层走同一段 `PageView` 代码（随宿主滚动移动、被固定盒子盖住等）。`PageLink.SetHostCompositing` 告诉页面宿主能不能合成。结果 62% → 13%，与 Chrome 的 13% 持平；动画期间零提交。

与 Chromium 的关系：现行默认在渲染进程的合成线程采样动画、每帧提交 quad；TreesInViz（默认关闭）把层树和动画放到显示合成器所在的进程——我们的合成器本来就在那里（§9.4），所以曲线交过去采样。

约束：
- 宿主把每层的显示区域裁到页面帧内，校验位图与采样值（`remoteDraws`、`OverlayScene.valid`）。
- 两个进程用墙上时钟对时（`SceneMotion.Start`）；页面的单调时钟不共享。
- 描述模式下没有绘制函数在页面进程里运行，“位图快不够用了”由页面线程沿曲线前看得出（`gpuLayer.recaptureBefore`）。

### 9.3 已知缺口

- 带 opener 的弹窗留在开启者进程（§9.1），只有带 COOP 的站点会换出去；`window.open` 的 name（具名窗口复用）和 features 里的尺寸未实现。
- Linux / Windows 没有渲染进程沙箱（`sandbox_other.go` 返回错误，渲染进程在这些平台上不进沙箱）。
