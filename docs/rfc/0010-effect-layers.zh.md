# RFC 0010：带效果的合成层（透明度、蒙版、位于 fixed / sticky 盒内的层）

状态：进行中（2026-11-29 起）。阶段 1–4 代码已写完并有测试，真实页面有一处回归且 CPU 未验收——见文末「进度」和「未完成 / TODO」。

## 问题

Bilibili 的弹幕：约 30 个 `will-change: transform` 的盒子做线性位移动画，各自 `opacity: 0.8`，
外面一层每个视频帧换一次 `mask-image`（人物轮廓的 SVG，“防挡弹幕”），整个播放器在一个
`position: sticky` 的列里。Chrome 播这个视频约 0.4 核；q-browser 的渲染进程 1.3 核
（修完能修的 CPU 端浪费之后，见 q-browser `docs/debugging.md`）。剩下的全是“画在帧里”的固有成本：

- 蒙版每帧变 → 整个 668×376@2x 的盒子每帧重画：内容层 + 蒙版层（DstIn）两次整层合成；
- 弹幕每帧移动 → 同一片区域的重画（自绘层只省了重新光栅化文字）。

现有的 GPU 合成层（`widgets/anim_layer_gpu.go`，RFC 0007 / 0009 的 OverlayScene）帮不上：
层不能在 fixed / sticky 盒内（那些盒子直接画进帧），祖先不能有蒙版，层自己不能有透明度。

## Chromium 怎么做（看的源码，`/opt/cpp_work/chromium/src`）

- 谁成为合成层：`third_party/blink/renderer/platform/graphics/compositing_reasons.h` —
  `kWillChangeTransform`、`kActiveTransformAnimation`，以及 `kStickyPosition` / `kFixedPosition`
  （sticky 盒自己也是层）。层光栅化一次，动画只改 transform 节点（`cc`）。
- 透明度、蒙版是**效果树**上的节点，不是层内容的一部分。CSS mask 在 blink 里是一个
  `blend_mode = SkBlendMode::kDstIn` 的效果节点（`core/paint/paint_property_tree_builder.cc`
  mask_state），在 cc 里让父效果得到一个 render surface
  （`cc/trees/effect_node.h` `RenderSurfaceReason::kBlendModeDstIn`；
  `platform/graphics/compositing/property_tree_manager.cc`）：子层先画进离屏表面，蒙版层以
  DstIn 画上去，表面再合成进父目标。蒙版图变了只重新光栅化蒙版层，弹幕的层不动。
- viz 还有不建表面的快路径：圆角和线性渐变蒙版作为 `SharedQuadState::mask_filter_info`
  （`ui/gfx/geometry/mask_filter_info.h`）逐四边形在着色器里乘上去。

## 设计

把“效果”放进合成：层的位图不含透明度和蒙版，合成时再乘。

### 合成器原语

`Compositor` 多一个可选能力（`EffectCompositor`）：画一张纹理时带 `alpha` 和一张蒙版纹理
（蒙版在目标空间里的矩形 + 纹理），片元 = `tex × alpha × mask.a`。WebGPU 多一条双纹理管线。

**与 Chromium 的差别（有意）**：蒙版是逐四边形乘（viz mask_filter_info 的做法推广到任意
蒙版纹理），不是 render surface。`(A over B)·m` 与 `A·m over B·m` 只在“两层重叠且蒙版在该
像素半透明”处不同（差 `αA·B·m(1−m)`），即人物轮廓的抗锯齿边上恰有两条弹幕重叠的像素。
换来的是不需要帧中途切换渲染目标。需要完全一致时再加表面（阶段 5）。

### 场景模型（`OverlayScene`，可跨进程）

- `SceneLayer.Opacity`（0 = 不透明，兼容旧值）；
- `OverlayScene.Masks []SceneMask{Key, Ver, Pix, Rect}`，`SceneLayer.Mask` 是下标 + 1；
- q-browser 线协议 `wireLayer` 相应多两个字段，蒙版位图和层的瓦片走同一套“按 ID + 版本只传一次”。

### 页面侧：哪些盒子成为“帧内层”

动画层（`SetAnimatedLayer`）在一个直接画进帧的 fixed / sticky 盒（cover box）之内时：

- 到该盒的路径上只允许：平移、矩形裁剪、至多一个带 `Mask` 的祖先；层自己可以有透明度；
  层只画子节点的位图（同现有 GPU 层）；
- 层必须由时间曲线驱动（`SetCompositorCurve`），宿主合成器自己推进；
- **覆盖物**：记录一次该盒的绘制（`TraceDraws`），层之后绘制、与层的活动区域相交、且
  **自己画了东西**的部件是覆盖物；它们的矩形从 GPU 绘制里挖掉，帧在那里自己画这个层
  （在覆盖物下面）。没画东西的透明浮层（播放器上有好几个全尺寸的）不算；
- 层在帧里不再绘制（覆盖物矩形内除外）。

### 蒙版每帧变化时不重画帧

带蒙版的祖先盒若除了帧内层之外什么也不画（弹幕容器就是），蒙版变化 = 重新光栅化蒙版位图
（只要 alpha）+ 重新发布场景；帧只在覆盖物矩形内损坏。这是 cc 里“只有蒙版层失效”的对应物。

## 阶段

1. 合成器原语 + 场景模型（Opacity / Masks）+ `OverlayScene.Draw` + 校验；WebGPU 管线；测试。
2. q-browser 线协议与宿主端重建（进程模式）。
3. 页面侧：帧内层的选择、覆盖物、捕获、帧里的抑制；层自身透明度。
4. 蒙版祖先：蒙版位图、版本、蒙版变化不损坏帧。
5. （按需）render surface，使重叠层在蒙版边缘与 Chromium 完全一致；蒙版只光栅化 alpha / 降采样。

验收：Bilibili BV1GJ411x7h7 带弹幕 + 蒙版播放，渲染进程 CPU 明显低于 1 核并与 Chrome
（约 0.4 核，全部进程）对比；`tools/probe/danmaku.mjs` 的速度比仍为 1.0；截图里人物处镂空。

## 实现笔记（读代码得到的，后续阶段要用）

- **宿主端的合成顺序已经对帧内层有利**（`page_view_hole.go` `overlaid` / `drawSceneCovers`）：
  挖洞模式下，内容瓦片 → 覆盖层（OverlayScene）→ 帧里 fixed / sticky 盒的像素（在覆盖层区域内
  **只在覆盖层之上再画一遍**，下面不画）。所以 sticky 盒里的层不需要在场景里为“盒内后画的
  东西”（播放器控件、提示条）挖洞——它们本来就画在覆盖层上面。唯一的条件是：**盒子在层的
  活动区域内、在层之前什么都没画**（否则那部分也会跑到层上面）。视频站点满足：层下面是
  视频的洞（视频是帧下面的 under draw）。
- 因此阶段 3 只在挖洞模式（`s.holed`，即页面窗口 / 进程模式）下做帧内层；非挖洞窗口保持
  自绘层。
- 内容层的覆盖物计算（`layerCovers`）在追踪内容绘制时抑制了 cover boxes，所以帧内层不会
  得到 `covers`，`drawGPULayers` 里“有 covers 就整体回退”不受影响。
- 覆盖层随内容一起被宿主的超前滚动移动（`p.move`）。粘住的 sticky 盒不该动：页面提交前
  会有一帧到几帧的偏差（未粘住时正确）。已知限制。
- 层集合变化（弹幕出现 / 消失，约 10 次/秒）要一次帧重绘来重新捕获（`drawGPULayers` 在
  `drawCached` 里）。弹幕起点在裁剪区外，重绘区域很小。
- 场景层数上限从 64 提到 256（`maxRemoteOverlayLayers` / q-browser `maxRemoteDrawLayers`）。
- `CGO_ENABLED=0 go build ./...` 目前因 `media/backend_hw.go` 的 `golangSource` 失败（本 RFC 之前就有）。

## 进度

- 2026-11-29：RFC 起草。
- 2026-11-29：**阶段 1 完成**——`render.EffectCompositor` / `PixelEffects`，WebGPU 双纹理管线
  `fs_masked`（实例多 4 个 float 的蒙版 UV），`OverlayScene.Masks` / `SceneLayer.Opacity`、`Mask`，
  `Draw` 与 `valid`。测试：`TestWebGPUDrawPixelsEffect`（真机回读）、`TestOverlaySceneDrawsEffects`。
- 2026-11-29：**阶段 2 完成**——q-browser `wireDMask`、`wireDLayer.Opacity/Mask`，蒙版位图与瓦片
  同一套“按 ID + 版本只传一次”，蒙版未到的层不画。测试：`TestOverlayEffectsCrossTheWire`。
- 2026-11-29：**阶段 3、4 代码完成，真实页面未验收**（见下面「未完成 / TODO」）。
  - `widgets/anim_layer_box.go`：`boxLayers` 选出 fixed / sticky 盒内、由时间曲线驱动的层；
    `paintedUnder` 记录一次该盒的绘制（`TraceDraws` + 各类绘制矩形计数），得到“盒子在层之前、
    层的活动区域内画了什么”；`gpuMask`（蒙版位图 `image.Alpha`，纹理键随盒子稳定、版本单调）；
    `Box.MaskChanged`；`Box.frameCut`。
  - **和最初设计不同的地方**：不是“层之后的覆盖物挖洞”（宿主本来就把帧里 cover 盒的像素画在
    覆盖层之上），而是**层之前画的东西**要处理——它们随帧一起会跑到层上面。做法：这些矩形
    （`gpuLayerSet.under`，加 6px 余量，合并成互不相交）并入 `covers`，覆盖层在那里挖空，帧在
    那里自己按绘制顺序画层（`frameCut` 返回 parts，`Box.Draw` 逐矩形裁剪后画）；占层区域一半
    以上时整组回退到帧内绘制。视频的洞（`ClearRect`）会把它之前的填充从“层下内容”里减掉。
  - 蒙版盒：子树里除了层什么都不画 → 帧里完全不画（frameless）；只在少数矩形里画别的
    （居中 / 固定弹幕）→ 帧只在这些矩形里画它（`gpuMask.parts`），换蒙版只让这些矩形重新合成；
    否则整盒照旧。
  - htmlcss：`maskOnly` 快路径（只有 mask 变了：换位图 + `MaskChanged`，不重建部件）；
    `El.DebugLabel`。
  - 顺带修的、与本 RFC 无关但挡路的问题（各自独立成立）：
    - `Box.Draw`：`opacity < 0.0004` 的盒子不画（Chromium `PaintLayerPainter::PaintedOutputInvisible`
      的 `kMinimumVisibleOpacity`；有 backdrop-filter 的除外）。弹幕池里停放的元素是 `opacity:0`。
    - 内容损伤记来源部件（`damageOwner.src`，`Window.ContentDirtyWithin` / `ContentDirtyForExcept`）：
      动画层的子位图只对层内部的损伤重录（祖先换蒙版不再让 30 条弹幕每帧重录、重做模糊）；
      cover 盒内部的损伤不再作废滚动内容的瓦片（“large damage” 240 次/秒 → 15–30）。
    - 内容缓存的“内容里有视频”闩锁（`cacheOffFor`）记下是哪个部件（`cacheOffBy`），它进入
      cover 盒或离开内容后解除。之前播放器在左栏变成 sticky 之前画过一次，整页就永久没有瓦片、
      没有洞、没有合成层——同一页面两次加载 CPU 相差一倍的“双峰”就是它。
    - 宿主 `offsetCompositor` 转发 `DrawPixelsEffect`（蒙版矩形跟着平移）。
  - 测试：`htmlcss/box_layer_test.go`（`TestLayerInStickyBoxIsCompositedWithEffects`：透明度、
    蒙版位图覆盖率、帧里没有层的像素、换蒙版 = 新位图且页面不重画；
    `TestLayerInStickyBoxOverItsBackgroundStaysInTheFrame`）。
  - 调试：`QUI_DEBUG_GPU_LAYERS=1` 现在每秒打印被描述的层集合（content / boxed / masks / under，
    捕获次数、蒙版位图次数、子位图重录次数**及原因和损伤来源**）和每个放弃点的原因；
    `QUI_BOX_LAYERS=0` 关掉帧内层；`QUI_DEBUG_TILES=1` 的 bypass 里会写出是哪个部件让缓存关掉。

## 未完成 / TODO（2026-11-29 收尾时的状态）

1. **回归：弹幕文字显示不完整**（用户在 BV1GJ411x7h7 上看到：一条弹幕左半截被切掉，同屏弹幕
   明显变少）。收尾时未定位、未验证。先用 `QUI_BOX_LAYERS=0` 判断是不是帧内层引起的，再查：
   - `under` 切分：覆盖层在 under 矩形处挖空后，帧是否真的在那里画了层（`frameCut` 的 parts 是
     用当前画布矩阵从设备矩形反算的——在蒙版盒的 `SaveLayer` 里矩阵是否还是帧的设备空间没有
     确认过）；under 矩形来自“高级弹幕”（`<pre>`，z-index:10 的独立容器），它们自己在动，
     矩形每帧都变；
   - 宿主超前滚动时 `overlayMove.holes` 会把覆盖层在 cover 盒处裁掉（RFC 0007 的旧逻辑），
     粘住的 sticky 盒里的层会被整块裁掉；
   - 子位图只对层内部损伤重录这一条：复用的弹幕元素换文字时，损伤来源如果不是层自己或其
     子孙（比如来自祖先的重排），旧位图会留着。
2. **真实页面 CPU 没有验收**。同一二进制的 A/B（`QUI_BOX_LAYERS=0/1` 交替）没跑完。零散读数
   （渲染进程，15 s 窗口）：帧内层开启 160–250%，关闭 170–256%，都高于本轮开始前记录的
   130–140%（那个基线可能落在“缓存被闩锁关掉”或弹幕没加载的另一种状态，不可比）。
   最后一份 pprof（15 s）里绘制已降下来（`drawCached` 8.1 s → 3.5 s，`PopLayer` 5.8 s → 2.2 s），
   剩下的大头不在合成：
   - 样式重算 6.8 s：页面脚本在 `forEach` 里读 `getComputedStyle`，每次读都触发一次刷新。
     `QUI_DEBUG_STYLE=1` 60 s 内 22983 次刷新、21 s：推荐卡片（`.framepreview-box` 12189 次、
     `a.up-avatar`、`.info`）有东西不停地被标脏（`a.video-awesome-img[k3 unknown]`），
     以及 `.bpx-player-render-dm-wrap` 555 次 × 11 ms；
   - GC 7 s；蒙版 SVG 光栅化 2.6 s（现在在 `gpuMask.render` 和帧内切分两处）；
   - 层集合每次页面绘制都整组重新捕获（约 20 次/秒，每次约 5 ms）：应在“候选层、几何、
     盒内内容损伤都没变”时复用上一组。
3. 页面绘制一次就整组重新捕获；`paintedUnder` 每次都重录整个 cover 盒（已按裁剪剔除）。
4. 居中 / 固定弹幕（不动的 `will-change: transform`）还在帧里画，没有作为静态层。
5. 阶段 5（render surface、蒙版只光栅化 alpha / 降采样）未开始。
