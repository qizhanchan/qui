# RFC 0011：SVG 渲染重写（以 Chrome 为准）

状态：P0–P4 完成 · 2026-11-30

## 背景

`svg` 包是从图标渲染长出来的：解析时直接产出绘制元素，`<defs>`、渐变、mask、clipPath、filter 各靠一遍对原始 XML 的再扫描接上；绘制直接写 rasterx，没有通用离屏层。这个结构带来几类系统性问题：

- **组透明度、mask、filter、mix-blend-mode、isolation** 没有图层，透明度被乘进每个子元素（重叠处错误），mask/filter 各自临时拼凑。
- **引用** 只认解析阶段收集到的少数元素类型：`<use>`、`<symbol>`、嵌套 `<svg>`、`<switch>`、marker、`href` 继承链要么缺失要么残缺。
- **样式** 只有类型/类/ID 选择器，没有完整层叠与继承，单位（em/ex/%/mm…）只覆盖部分属性。

## 测量

`tools/svgsuite`（见其 README）：resvg 测试集 1817 个单特性用例，Chrome 158 出参考图，ImageMagick `compare` 判定（白底，1px 模糊后 fuzz 10% 的差异像素 ≤ 1% 为通过）。

| | 通过 |
|---|---|
| Chrome 对 resvg（校准：两个成熟实现之间） | 1659 / 1817（91.3%） |
| qui 重写前 | 805 / 1817（44.3%），13 个报错 |
| **qui 重写后** | **1716 / 1817（94.4%），0 报错** |

`tools/svgsuite/baseline.txt` 记录当前通过的用例，`-check` 防回退。

## 目标

1. **符合 spec**：以 SVG 2 / CSS Masking / Filter Effects / Compositing 为准，spec 留白处以 Chromium 行为为准（读 `third_party/blink/renderer/core/{svg,layout/svg,paint/svg}`，不凭记忆）。
2. **高性能**：图标和页面内 SVG 是热路径；解析一次、构建一次渲染树，绘制只走渲染树；只在真正需要时开离屏层。
3. 不背兼容包袱：包内部全部重写，调用方（htmlcss、icons、graphs/diagram、canvas2d）随之调整。

## 架构

参考 resvg/usvg 的分层（解析 → 规范化树 → 渲染），光栅化换成新写的 `internal/vraster`：

```
XML ──dom.go──▶ DOM（节点、属性、文本；实体、xml:space）
    ──css.go / style.go──▶ 计算样式（presentation 属性 < 样式表 < style 属性；!important；继承；
                           @import / @media；单位解析，含 ex/ch/ic/lh/rlh/cap/vi/vb）
    ──build.go──▶ 渲染树：rgroup{transform, opacity, blend, isolate, clip, mask, filter} / rpath / rimage
                 （use/symbol/嵌套 svg/switch 展开，形状转路径，marker 展开成组，paint server
                   解析 href 链与 objectBoundingBox，文字排版后转成字形路径）
    ──render.go──▶ vraster.Context：PushLayer/PopLayer 做组透明度/混合/隔离，
                   BeginMask/EndMask 产生 clip/mask 覆盖率，filter 在预乘浮点缓冲上做
```

- **DOM 与样式** 只在解析期存在；`Document` 按视口尺寸缓存渲染树与位图，`Once()` 绕过缓存。
- **`internal/vraster`**（替代 rasterx，模块内零依赖）：Vello hybrid 式稀疏条带——4 行一带、
  font-rs 式精确面积累加（nonzero/evenodd），输出 Strip（带 alpha 列）与 Span（整块满覆盖）；
  Context 是图层栈（clip 矩形、mask 层、透明度/混合合成），paint 有纯色、线性、双点锥形渐变、
  图像（双线性/最近邻、spread），描边/虚线在用户空间展开成路径。这些操作与 GPU scene 一一对应，
  以后换 GPU 后端只需换掉 Context 的实现。缓冲按 2 的幂分级放进 sync.Pool。
- **图层按需**：只有 opacity<1 且多于一个绘制子项、或有 blend/isolation/mask/filter 时才开层。
- **滤镜** 在 linearRGB/sRGB 的预乘 float32 缓冲上实现全部原语，滤镜区域/子区域按 spec，
  模糊为三遍盒式（σ<2 用真高斯核），形态学用 van Herk，缓冲按大小分级复用。

## 结果

| 区域 | qui | Chrome↔resvg 校准 |
|---|---|---|
| structure / shapes / painting / paint-servers / masking | 均 ≥ 校准值 | — |
| filters | 407 / 418 | 392 |
| text | 342 / 398 | 325 |
| 全部 | 1716 / 1817 | 1659 |

性能（`go run ./tools/svgsuite -bench`，1817 个文件，按 resvg 参考图尺寸，单线程，取 3 轮最好）：

| | 每文件光栅 |
|---|---|
| 重写前（跳过了滤镜与大部分文字） | 0.80 ms |
| 重写后，全部特性 | 0.69 ms |
| 解析 | ≈12 µs |

剩余开销里最大一块是每次 `Once().Rasterize` 新分配输出位图（GC/madvise）；需要反复绘制的调用方用
`RasterizeInto` 复用目标。`-cpuprofile` / `-memprofile` 用于继续分析。

## 以 Chrome 为准的细节（spec 留白或与 resvg 不同处）

- **引用**：循环引用在闭合处丢弃；`display:none` 祖先下的资源无效，资源自身 display:none 无效
  （marker 除外）；条件属性不作用于资源元素本身；`<mask>` 上的 mask 属性忽略。
- **根元素**：display:none 忽略；root transform 以 CSS px 绕 50% 50%；绘制 background-color。
- **image**：SVG 图像忽略 preserveAspectRatio，内在尺寸按 CSS contain 300×150；data URL 须声明
  image/svg+xml；不读 .svgz；`width="auto"` 属性无效。
- **paint server**：linear↔radial 的 href 只继承共有属性；无效 gradientTransform 沿 href 链继续找。
- **滤镜**：color-interpolation-filters 初值 linearRGB；找不到的 url 视为无滤镜（列表中跳过该项）；
  空/负区域不绘制；无效原语直通；未知 `in` 用默认；specular/spot 指数按 Skia 夹到 [1,128]，
  limitingConeAngle 0 视为无；`<filter>` 不支持 href；feBlend 不接受 plus-lighter；feImage 引用元素时
  画在子区域原点（Blink `FEImage::SourceToDestinationTransform`）。
- **文字**：不支持 tref；textPath 只引用 `<path>`，用全部子路径；每个元素单独整形，绝对 x/y 处断开
  整形；只有行内方向的绝对位置开新 chunk，anchor 用 chunk 范围与起笔点（含首个 dx/dy）；
  基线按 Blink 的 FixedAscent 算法（central h/2、middle asc−xh/2、hanging 0.2asc、mathematical 0.5asc，
  sub/super ±h/2，alignment shift 逐层累加含根）；text-decoration 严格解析并从祖先传播；
  font 简写会重置 kerning 等子属性。

## 阶段

| 阶段 | 内容 | 状态 |
|---|---|---|
| P0 | 测量工具、基线 | ✅ |
| P1 | DOM + 层叠 + 渲染树 + vraster 渲染器：structure、shapes、painting、paint-servers、masking | ✅ 均 ≥ 校准值 |
| P2 | 滤镜：全部原语、区域、color-interpolation-filters、CSS 滤镜函数 | ✅ 407/418 |
| P3 | 文字：tspan、定位列表、textPath、基线、装饰、书写方向、textLength | ✅ 342/398 |
| P4 | 性能：池化、条带热循环、盒式模糊 | ✅ 0.69 ms/文件，快于重写前 |

## 未完成

剩余 101 个失败用例见 `svg/testdata/out/results.tsv`（`go run ./tools/svgsuite` 生成）：需要网络的
外部图像、`context-fill/stroke` 在 use 坐标系下的图案、部分竖排（writing-mode）、彩色字体、
阿拉伯文 dy 等。GPU 后端（vraster 的 Context 换成 WebGPU 实现）留待后续。
