# RFC 0007：页面帧改成合成帧，像素交给 GPU 合成

状态：C1–C4 全部完成（2026-11-23）

- C1（qui c8b5e7f / fd89a9a / b196b6d）：
  - PageView 按 256px 瓦片在 GPU 上合成；
  - 损伤按矩形传递（对应 cc 的 `InvalidationRegion`，上限 256）；
  - 瓦片局部上传（对应 partial raster）。
  - modelscope 静置上传从 380MB/s 降到 4.7MB/s。
- C2（未提交）：内容瓦片缓冲从像素池取、用完归还（对应 `ResourcePool`）。
  - 写时复制的新缓冲从池里取。
  - 被替换的旧缓冲：页面窗口里，等宿主 `TakeFrame` 采用了更晚的帧（`Window.LayerFrameSeqs`）再还；画进过录制的（`ImmediateCanvas` 判断）交给 GC。
  - 静置时 `repaintDamage` 下的 `image.NewRGBA` 降为 0（原来 2.8MB/s）。
  - 测试：`TestContentTileBuffersReturnAfterAdoption`、`TestContentTileBuffersInRecordingsAreNotReused`。
关联：
- RFC 0004（显示列表、瓦片、合成线程）
- RFC 0005（页面线程、PageFrame）
- q-browser `docs/debugging.md`「整体方案（2026-11-23）」

## 1. 问题

### 1.1 现象

modelscope.cn/models 静置时，页面上只剩一个 antd 加载动画（约 20k px²，每秒 25 次 `animationiteration`）。为了这个动画，页面线程和 UI 线程每秒都要各出约 55 帧。

### 1.2 一个变化像素要经过的 5 道处理

1. **瓦片光栅**（`ScrollView.repaintDamage`）。
   - 瓦片在上一次提交时已经共享给 UI 线程的滚动层，所以原地重画前要先复制整块 256×256 瓦片（copy-on-write）。
   - 这部分每秒约 6.5 MB 的 `image.NewRGBA`，是静置时最大的分配来源。
2. **瓦片合成进页面窗口的 CPU 帧**：`drawCached` → `drawOverRGBA`。
3. **`PageHost.commitPixels`**：把损伤区从渲染器缓冲拷进 `store`。
4. **`PageHost.TakeFrame`**：把 `store` 拷进 `PageView.front`。
5. **`PageView.Draw`**：先白色 `FillRect`，再用 CPU `DrawImage` 把 `front` 混合进 UI 窗口的 2D 帧，最后由 WebGPU 整帧合成并呈现。

### 1.3 同一场景下的 Chromium

- 渲染进程只在光栅线程重画动画所在的 tile。
- CompositorFrame 只带 `TileDrawQuad` 和资源 ID，不带像素。
- viz 按汇总后的损伤区用 GPU 合成。
- 结果：渲染进程约 1% 核，GPU 进程约 0.6% 核。

### 1.4 内存方面

| 位置 | 内容 | 每份约 |
|---|---|---|
| `CPURenderer` 帧 | 整帧副本 | 14.6 MB（1280×717 @2x） |
| `PageHost.store` | 整帧副本 | 14.6 MB |
| `PageView.front` | 整帧副本 | 14.6 MB |

另外，瓦片的 copy-on-write 在两个线程之间不断生成新位图，GC 要回收它们。

## 2. Chromium 的做法（源码核对，`/opt/cpp_work/chromium/src` 24c111ff）

| 环节 | Chromium | 位置 |
|---|---|---|
| 帧内容 | `CompositorFrame` = render pass 列表 + quad。`TileDrawQuad` 引用 `ResourceId`；`resource_list` 是 `TransferableResource`（SharedImage mailbox + SyncToken） | `components/viz/common/quads/compositor_frame.h:66`，`cc/layers/tile_based_layer_impl.h:587` |
| 资源生命周期 | 客户端 `PrepareSendToParent`；viz `ReceiveFromChild`；用完后以 `ReturnedResource` 归还，客户端回收进 ResourcePool | `components/viz/client/client_resource_provider.h:80` |
| 损伤 | `SurfaceAggregator` 汇总各 surface 的损伤到根空间；与损伤区不相交的 quad 在聚合时丢弃 | `surface_aggregator.cc:509,1599,2153` |
| 绘制 | `DirectRenderer` 支持 partial swap 时，根损伤为空就跳过根 pass，否则各 pass 按损伤裁剪 | `direct_renderer.cc:113,422,752` |
| tile 内存 | TileManager 按 NOW/SOON/EVENTUALLY 分档，在统一预算内分配；隐藏页预算为 0 | `cc/tiles/tile_manager.cc:912`，`tile_priority.h:37` |
| 光栅缓冲 | tile 重画进 ResourcePool 里的新缓冲（或已归还的旧缓冲），从不在 compositor 正在用的缓冲上写 | `cc/resources/resource_pool.*` |

关键在于两点：tile 是**资源**，按 ID 在线程和进程间传递，用“归还”代替复制；合成只读资源，**不再产生像素副本**。

## 3. 目标架构

```
页面线程                                   UI 线程（viz 的角色）
─────────                                  ─────────────────────
显示列表 → worker 光栅 → TilePool 缓冲      PageView
   │                                         │
   └─ commit: PageCompositorFrame ──────────▶ 持有 frame + 资源引用
        layers[]: {key, transform, clip,      │
                   opacity, tiles[]{          ├─ GPU：每个 tile 一个纹理
                   rect, res *TileRes,        │   （版本变才上传，IOSurface 可零拷贝），
                   version}}                  │   按 quad 画在 2D 层之下（ClearRect 挖洞）
        damage（页面设备像素）                 │
        resources returned ◀──────────────────┴─ 替换后的旧 tile 归还 TilePool
```

### 3.1 PageCompositorFrame

替代现在的 `store` / `front` 位图：
- 页面根内容层与已经存在的 `ScrollLayerFrame` 统一成一个 layer 列表。
- 每个 layer 带它的 tile 列表；每个 tile 引用一块不可变的 `TileRes`，带版本号。
- 非滚动、非瓦片的区域（fixed 头部、页面窗口自己的覆盖物）也作为一个“剩余内容层”提交。这一层同样按 256 px 切成 tile，只有损伤到的 tile 产生新资源。

### 3.2 TilePool（对应 ResourcePool）

- 光栅写入池里的空闲缓冲；提交以后该缓冲就不可变。
- 下一次损伤这个 tile 时，写进一块新缓冲，并把旧缓冲排进“待归还”。
- UI 线程采用新 frame、不再引用旧缓冲之后，把它们还给池子。
- 结果：不再有 copy-on-write 复制，也不再每帧 `image.NewRGBA`。

### 3.3 UI 侧合成

**GPU 路径**（WebGPURenderer）：
- PageView 在 2D 层用 `ClearRect` 挖出页面区域。
- 用 `QueueRetainedDraw`（2D 层之下）逐 tile 调 `Compositor.DrawPixels(key=tileKey, version, …)`；版本没变就复用纹理。
- 只有版本变了的 tile 才上传；页面区域的 2D 层不再被重画。
- 浏览器自己的弹层（菜单、地址栏下拉）照常画在 2D 层上，盖在页面之上，层级正确。

**CPU 路径**（headless、测试、没有 Dawn）：PageView 直接按 tile `DrawImage`，不再保留整帧 `front`。

### 3.4 损伤与呈现

- PageView 只让版本变了的 tile 所在矩形失效。
- WebGPU 呈现目前每帧整帧合成；partial swap 作为后续一项（CAMetalLayer 不支持 post-sub-buffer，Chromium 在 mac 上走 CoreAnimation 层）。本 RFC 不处理。

## 4. 推进顺序与验收

| 阶段 | 内容 | 验收 |
|---|---|---|
| C1 | PageView 按 tile 合成：把 `front` 切成 tile，带版本号，GPU 路径走 `DrawPixels` 放在 2D 层之下，去掉白色 FillRect 和 CPU 混合 | modelscope 静置时 UI 线程 `drawOverRGBA` 为 0；像素与 CPU 路径一致（新测试对比两条路径） |
| C2 | TilePool + 资源归还，替代瓦片的 copy-on-write | 静置时 `repaintDamage` 下的 `image.NewRGBA` 为 0；`TestContentTilesMatchFullRepaint` 通过 |
| C3 | PageCompositorFrame：页面线程直接提交 tile 资源，删掉 `commitPixels` / `store` / `TakeFrame` / `front` | 每份 14.6 MB 的整帧副本消失；`TestPageThreadsRenderFixtures`、`TestPageThreadCorpusPages` 通过 |
| C4 | 统一 tile 预算（按可见 / 预绘 / 远处分档），替代分散的 64 MB 预算 | 隐藏标签页 tile 内存降到 0；QUI_DEBUG_MEM 有 tile 预算一栏 |

### C3 的落地（2026-11-23）

分两步做完，代码入口见括号：

- **C3a 页面帧是 tile 资源**（`page_frame.go`）。`commitPixels` 不再往 `store` 拷像素：帧按 256 px 切成 `PageTile`（池里的不可变缓冲 + 版本号 + 引用计数），一次提交只替换像素真的变了的 tile（逐 tile 比较，重画但没变的不产生新资源）。宿主用 `TakeCompositorFrame` 按引用拿帧，`store` / `front` / `TakeFrame` 都删了。全透明的 tile 不占缓冲。
- **C3b 滚动内容不进页面帧**（`widgets/scroll_hole.go`、`page_view_hole.go`、`page_view_tiles.go`）。直接画进页面窗口帧的 ScrollView 不再把内容 tile 贴进帧，而是把视口留成透明的洞（`ScrollLayerFrame.Hole`），内容作为一层交给宿主，宿主每一帧都在帧的下面合成它。帧里只剩不随内容滚动的东西（fixed / sticky 盒子、滚动条），带各自的 alpha。结果：
  - 滚动 = 同一批 tile 换个位置。不光栅、不拷贝、不上传；宿主超前页面时看到的帧，和页面追上以后的帧是同一条路径画出来的。
  - 页面侧一次滚动只失效滚动条滑块和真的移动了的盒子（`holeScrolled`），不再整视口搬像素、重画导航栏。
  - GPU 宿主的绘制读“场景快照”（`gpuScene`）：提交或滚动只换快照并 `RequestGPURedraw`，宿主窗口的 2D 层不重画、不上传。2D 层里页面只剩两类矩形由 CPU 合成：backdrop-filter 的矩形（内容离屏合成 + 滤镜 + 帧像素），以及 fixed 盒子压在 GPU 叠加层上的矩形（只放内容，盒子由宿主在叠加层之上再画一遍，`drawSceneCovers`）。
  - 帧在“含内容”和“留洞”之间切换必须整帧切：只画了一部分视口的那一帧不提交，整窗重画后再提交（`Window.HoldCommit`）。
  - 内容 tile 的缓冲在宿主的绘制第一次跑完（上传完）之前不归还（`PageHost.pinLayers`）。

  条件：页面窗口自己的帧（不是录制、不在离屏层里）、视口有不透明的矩形底色。不满足的（嵌套滚动层、没设底色的视口）走原来的路径。`QUI_SCROLL_HOLES=0` 关掉，用来对照。

  实测（react.dev，1280×860 @2x，同一条滚动路径，开 / 关对照）：滚动时进程 CPU 约 2.1–2.3 核 → 约 1.0 核（剩下的主要是内容 tile 的 CPU 光栅）；滚动后 footprint 约 670 MB → 约 600 MB；走马灯压在导航栏下面时页面不再每帧重画。

  没做 / 有差异的：
  - fixed 盒子压住 GPU 叠加层的地方，叠加层没有经过盒子的 backdrop-filter（Chromium 会把走马灯也模糊掉；这里是透过 90% 不透明的导航栏看到没模糊的走马灯）。要对齐需要 GPU 上的 backdrop 滤镜。
  - 宿主超前时，画进帧里的 CPU 动画层、解除吸附的 sticky 盒子仍停在提交时的位置。
  - 页面内容里有 GPU / 跨线程绘制（视频）时内容缓存本来就不启用，也就没有洞。

### C4 的落地（2026-11-23）

`tile_budget.go`：每个窗口一个 `TileBudget`，窗口里所有“留着光栅结果用来合成”的东西都从它拿内存，分三档，照 cc 的 TileManager（`tile_priority.h` 的 NOW / SOON / EVENTUALLY，`AssignGpuMemoryToTiles` 按这个顺序发内存）：

| 档 | 是什么 | 规则 |
|---|---|---|
| now | 这一帧要画的（视口内的内容 tile、最近画过的动画层位图） | 窗口可见就一定给 |
| soon | 滚动马上会用到的（视口上下各一屏的预绘区） | 所有 owner 的 now 之后，预算剩多少给多少；不够就缩小预绘区 |
| far | 只是还留着的（滚过去的 tile、走马灯转到屏幕外的图片） | now 和 soon 之后还有剩才留，离视口近的优先，最远 3 屏 |

- 接入的 owner：`ScrollView` 的内容 tile（`readyArea` / `prepareTiles`）、动画层的子位图（`evictChildRasters`）。原来各自的 64 MB 常量（`contentTileBudget`、`childRasterBudget`）删了。
- **隐藏的页面预算为 0**（`LayerTreeHostImpl` 不可见时 `bytes_limit` 为 0、`CUTOFF_ALLOW_NOTHING`）。`PageHost.SetHidden(true)` 之后过 5 秒宽限（来回切标签页不重光栅），页面把内容缓存、动画层位图、GPU 层都放掉，之后不再光栅；留洞的帧保持原样，提交一个没有 tile 的层，宿主随之放掉它引用的缓冲和纹理。再显示时整窗重画、重新光栅。
- 默认每个可见窗口 96 MB，`QUI_TILE_BUDGET_MB` 可调。`QUI_DEBUG_MEM=1` 的报告末尾有 `tile-budget: limit=… used=… (now …, soon …, far …) owners=… windows=… evicted=…`。

实测（react.dev，1280×860 @2x）：可见时 `used=72M (now 33M, soon 40M)`；开第二个标签页 9 秒后该页 tile 归零（`evicted=1`），约 30 秒后进程 footprint 515 MB → 385 MB；切回后 150 ms 内画面完整。同一段路径第二遍滚动因为 far tile 还在，CPU 约 0.96 → 0.71 核。

没纳入预算的：页面帧自己的 tile（留洞后只剩固定盒子那几块）、宿主侧的 GPU 纹理（跟着层的 tile 走，不单独记账）、图片缩放缓存和字形缓存（各有自己的上限）。

整体验收（perfsuite，modelscope 静置）：qb CPU ≤ 0.1 核；footprint 减少整帧副本和瓦片 copy-on-write 的部分。

## 5. 风险

- **跨线程资源生命周期**：归还必须保证 UI 线程已经不再引用旧缓冲；GPU 路径下，纹理上传完成之前也不能归还。做法是用提交序号：PageView 回报“已采用的 seq”，页面线程归还 seq 之前的旧缓冲。
- **层级**：页面画在 2D 层之下，所有画在页面区域上方的浏览器 UI 都必须进 2D 层，不能是另一个 retained 绘制。现有的视频 `ClearRect` 洞机制已经验证过这一点。
- **缩放预览**（`drawPreview`）、滚动层的 covers 都依赖 `front`。C3 之前保留 `front`，供这两条路径使用。
  - C3 之后：`front` 没有了。留洞的帧本身就是这些盒子的“层”（带 alpha），预览用 `PageCompositorFrame.Compose` 现合成。下面这条只对不留洞的层还成立。
  - 2026-11-23 更新：fixed / sticky 盒子已经不再从 `front` 拷贝。它们各自作为带透明度的层随帧提交（`ScrollLayerFrame.CoverLayers`，含 backdrop-filter），GPU 合成的动画层按滚动层的先行偏移移动（`OverlayKeys`）。仍依赖 `front` 的只剩滚动条、画进帧里的 CPU 动画层和不能单独绘制的盒子（视频）。
