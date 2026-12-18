package render

import (
	"encoding/binary"
	"image"
	"math"
	"time"
	"unsafe"

	"github.com/qizhanchan/qui/internal/gfx"
	"github.com/qizhanchan/qui/internal/wgpu"
)

// The composite pass's pipelines share one vertex stage: an instanced
// quad whose per-instance data is the destination rect (NDC), the source
// rect (UV) and parameters (opacity, straight alpha). Three fragment
// stages:
//
//	fs_layer  the CPU raster, read texel-for-pixel (the frame texture has
//	          the target's size) — exact, no filtering;
//	fs_tex    a texture sampled (bilinear or nearest) onto any rect;
//	fs_yuv    planar YCbCr converted to RGB.
//
// All of them blend premultiplied source-over into a BGRA8 target.

const quadVertexWGSL = `
struct VOut {
    @builtin(position) pos: vec4f,
    @location(0) uv: vec2f,
    @location(1) @interpolate(flat) params: vec4f,
    @location(2) muv: vec2f,
};
@vertex fn vs_main(@builtin(vertex_index) vi: u32, @location(0) dst: vec4f,
                   @location(1) src: vec4f, @location(2) params: vec4f,
                   @location(3) mask: vec4f) -> VOut {
    let c = vec2f(f32(vi & 1u), f32(vi >> 1u));
    var o: VOut;
    o.pos = vec4f(mix(dst.x, dst.z, c.x), mix(dst.y, dst.w, c.y), 0.0, 1.0);
    o.uv = vec2f(mix(src.x, src.z, c.x), mix(src.y, src.w, c.y));
    o.params = params;
    o.muv = vec2f(mix(mask.x, mask.z, c.x), mix(mask.y, mask.w, c.y));
    return o;
}
`

// maskedWGSL is fs_tex times a mask: a second texture of coverage (its
// red channel), sampled at the quad's place in the mask (RFC 0010).
const maskedWGSL = quadVertexWGSL + `
@group(0) @binding(0) var tex: texture_2d<f32>;
@group(0) @binding(1) var smp: sampler;
@group(0) @binding(2) var mtex: texture_2d<f32>;

@fragment fn fs_masked(in: VOut) -> @location(0) vec4f {
    var c = textureSample(tex, smp, in.uv);
    if (in.params.y > 0.5) { c = vec4f(c.rgb * c.a, c.a); }
    let m = textureSample(mtex, smp, in.muv).r;
    return c * (in.params.x * m);
}
`

const compositeWGSL = quadVertexWGSL + `
@group(0) @binding(0) var tex: texture_2d<f32>;
@group(0) @binding(1) var smp: sampler;

@fragment fn fs_layer(in: VOut) -> @location(0) vec4f {
    let p = vec2u(in.pos.xy);
    let d = textureDimensions(tex);
    if (p.x >= d.x || p.y >= d.y) { return vec4f(0.0); }
    return textureLoad(tex, p, 0);
}

@fragment fn fs_tex(in: VOut) -> @location(0) vec4f {
    var c = textureSample(tex, smp, in.uv);
    if (in.params.y > 0.5) { c = vec4f(c.rgb * c.a, c.a); }
    return c * in.params.x;
}
`

const yuvWGSL = quadVertexWGSL + `
struct Conv { c0: vec4f, c1: vec4f, c2: vec4f, off: vec4f, scale: vec4f };
@group(0) @binding(0) var ty: texture_2d<f32>;
@group(0) @binding(1) var tu: texture_2d<f32>;
@group(0) @binding(2) var tv: texture_2d<f32>;
@group(0) @binding(3) var smp: sampler;
@group(0) @binding(4) var<uniform> k: Conv;

@fragment fn fs_yuv(in: VOut) -> @location(0) vec4f {
    var yuv = vec3f(textureSample(ty, smp, in.uv).r, textureSample(tu, smp, in.uv).r,
                    textureSample(tv, smp, in.uv).r);
    yuv = (yuv - k.off.xyz) * k.scale.xyz;
    let m = mat3x3f(k.c0.xyz, k.c1.xyz, k.c2.xyz);
    return vec4f(clamp(m * yuv, vec3f(0.0), vec3f(1.0)), 1.0) * in.params.x;
}
`

type webgpuPipes struct {
	dev                    *wgpu.Device
	layer, tex, yuv        *wgpu.RenderPipeline
	masked                 *wgpu.RenderPipeline
	layerLayout, texLayout *wgpu.BindGroupLayout
	yuvLayout              *wgpu.BindGroupLayout
	maskedLayout           *wgpu.BindGroupLayout
	linear, nearest        *wgpu.Sampler
}

var sharedPipes *webgpuPipes

// webgpuPipesFor returns the composite pipelines (one set per process: the
// device is shared).
func webgpuPipesFor(dev *wgpu.Device) (*webgpuPipes, error) {
	if sharedPipes != nil {
		return sharedPipes, nil
	}
	mod, err := dev.CreateShaderModule("qui composite", compositeWGSL)
	if err != nil {
		return nil, err
	}
	defer mod.Release()
	ymod, err := dev.CreateShaderModule("qui yuv", yuvWGSL)
	if err != nil {
		return nil, err
	}
	defer ymod.Release()
	mmod, err := dev.CreateShaderModule("qui masked", maskedWGSL)
	if err != nil {
		return nil, err
	}
	defer mmod.Release()
	quads := []wgpu.VertexBufferLayout{{
		Stride: quadFloats * 4, StepMode: wgpu.StepInstance,
		Attributes: []wgpu.VertexAttribute{
			{Format: wgpu.VertexFloat32x4, Offset: 0, Location: 0},
			{Format: wgpu.VertexFloat32x4, Offset: 16, Location: 1},
			{Format: wgpu.VertexFloat32x4, Offset: 32, Location: 2},
			{Format: wgpu.VertexFloat32x4, Offset: 48, Location: 3},
		},
	}}
	mk := func(label string, m *wgpu.ShaderModule, fs string) (*wgpu.RenderPipeline, error) {
		return dev.CreateRenderPipeline(wgpu.RenderPipelineDescriptor{
			Label: label, Module: m, FragmentEntry: fs, Buffers: quads,
			Topology: wgpu.TopologyTriangleStrip,
			Targets:  []wgpu.ColorTarget{{Format: wgpu.FormatBGRA8Unorm, Blend: wgpu.BlendPremultiplied()}},
		})
	}
	p := &webgpuPipes{dev: dev}
	if p.layer, err = mk("qui layer", mod, "fs_layer"); err != nil {
		return nil, err
	}
	if p.tex, err = mk("qui tex", mod, "fs_tex"); err != nil {
		return nil, err
	}
	if p.yuv, err = mk("qui yuv", ymod, "fs_yuv"); err != nil {
		return nil, err
	}
	if p.masked, err = mk("qui masked", mmod, "fs_masked"); err != nil {
		return nil, err
	}
	p.maskedLayout = p.masked.BindGroupLayout(0)
	p.layerLayout = p.layer.BindGroupLayout(0)
	p.texLayout = p.tex.BindGroupLayout(0)
	p.yuvLayout = p.yuv.BindGroupLayout(0)
	p.linear = dev.CreateSampler(wgpu.FilterLinear, wgpu.AddressClampToEdge)
	p.nearest = dev.CreateSampler(wgpu.FilterNearest, wgpu.AddressClampToEdge)
	sharedPipes = p
	return p, nil
}

func (p *webgpuPipes) textureBindGroup(view *wgpu.TextureView, nearest bool) *wgpu.BindGroup {
	s := p.linear
	if nearest {
		s = p.nearest
	}
	return p.dev.CreateBindGroup(p.texLayout,
		wgpu.BindGroupEntry{Binding: 0, TextureView: view},
		wgpu.BindGroupEntry{Binding: 1, Sampler: s})
}

// ---- compositor ----

type pixelTex struct {
	tex     *wgpu.Texture
	view    *wgpu.TextureView
	bg      *wgpu.BindGroup
	version uint64 // content last uploaded (0: unknown)
	// maskBG binds this texture with the mask texture maskOf for the
	// masked pipeline (DrawPixelsEffect); kept while the pair stands.
	maskBG *wgpu.BindGroup
	maskOf *wgpu.TextureView
	// gpuRaster: the texture was rasterized on the GPU (RasterizePicture);
	// DrawPixels replaces it with an uploadable one.
	gpuRaster bool
}

func (t *pixelTex) release() {
	if t.maskBG != nil {
		t.maskBG.Release()
	}
	if t.bg != nil {
		t.bg.Release()
	}
	t.view.Release()
	t.tex.Destroy()
}

type yuvTex struct {
	planes  [3]*wgpu.Texture
	views   [3]*wgpu.TextureView
	conv    *wgpu.Buffer
	bg      *wgpu.BindGroup
	version uint64 // content last uploaded (0: unknown)
}

func (t *yuvTex) release() {
	t.bg.Release()
	t.conv.Release()
	for i := range t.planes {
		t.views[i].Release()
		t.planes[i].Destroy()
	}
}

func (r *WebGPURenderer) forgetTextures(key any) {
	if t, ok := r.pixels[key]; ok {
		t.release()
		delete(r.pixels, key)
	}
	if t, ok := r.yuv[key]; ok {
		t.release()
		delete(r.yuv, key)
	}
}

type webgpuCompositor struct{ r *WebGPURenderer }

// FrameTime implements FrameTimer.
func (c webgpuCompositor) FrameTime() time.Time {
	if c.r.frameTime.IsZero() {
		return time.Now()
	}
	return c.r.frameTime
}

func (c webgpuCompositor) FramebufferSize() gfx.Size {
	return gfx.Size{W: float32(c.r.img.Rect.Dx()), H: float32(c.r.img.Rect.Dy())}
}

func (c webgpuCompositor) DrawPixels(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst gfx.Rect) bool {
	r := c.r
	if key == nil || pix == nil || w <= 0 || h <= 0 {
		return false
	}
	format := wgpu.FormatRGBA8Unorm
	if bgra {
		format = wgpu.FormatBGRA8Unorm
	}
	t := r.pixels[key]
	if t == nil || t.gpuRaster || t.tex.Width() != w || t.tex.Height() != h || t.tex.Format() != format {
		if t != nil {
			t.release()
		}
		tex := r.dev.CreateTexture(wgpu.TextureDescriptor{Label: "qui pixels", Width: w, Height: h,
			Format: format, Usage: wgpu.UsageTextureBinding | wgpu.UsageCopyDst})
		if tex == nil {
			return false
		}
		view := tex.CreateView()
		t = &pixelTex{tex: tex, view: view, bg: r.pipes.textureBindGroup(view, false)}
		if r.pixels == nil {
			r.pixels = map[any]*pixelTex{}
		}
		r.pixels[key] = t
	}
	if version == 0 || t.version != version {
		noteKeyUpload(key, w*h*4)
		r.dev.WriteTexture(t.tex, 0, 0, w, h, pix, stride)
		t.version = version
	}
	r.addQuad(r.pipes.tex, t.bg, dst, src, gfx.Rect{}, w, h, 1, false)
	return true
}

// maskTexture returns the coverage texture cached under key, uploaded when
// its version is new: R8, one byte per pixel.
func (r *WebGPURenderer) maskTexture(key any, version uint64, pix unsafe.Pointer, stride, w, h int) *pixelTex {
	if key == nil || pix == nil || w <= 0 || h <= 0 {
		return nil
	}
	t := r.pixels[key]
	if t == nil || t.gpuRaster || t.tex.Width() != w || t.tex.Height() != h || t.tex.Format() != wgpu.FormatR8Unorm {
		if t != nil {
			t.release()
		}
		tex := r.dev.CreateTexture(wgpu.TextureDescriptor{Label: "qui mask", Width: w, Height: h,
			Format: wgpu.FormatR8Unorm, Usage: wgpu.UsageTextureBinding | wgpu.UsageCopyDst})
		if tex == nil {
			delete(r.pixels, key)
			return nil
		}
		t = &pixelTex{tex: tex, view: tex.CreateView()}
		if r.pixels == nil {
			r.pixels = map[any]*pixelTex{}
		}
		r.pixels[key] = t
	}
	if version == 0 || t.version != version {
		noteKeyUpload(key, w*h)
		r.dev.WriteTexture(t.tex, 0, 0, w, h, pix, stride)
		t.version = version
	}
	return t
}

// DrawPixelsEffect implements EffectCompositor.
func (c webgpuCompositor) DrawPixelsEffect(key any, version uint64, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst gfx.Rect, fx PixelEffects) bool {
	r := c.r
	op := fx.Opacity
	if op <= 0 || op > 1 {
		op = 1
	}
	if fx.MaskPix == nil {
		nInst := len(r.inst)
		if !c.DrawPixels(key, version, pix, stride, w, h, bgra, src, dst) {
			return false
		}
		if op != 1 && len(r.inst) == nInst+quadFloats {
			r.inst[nInst+8] = op // the quad's opacity (params.x)
		}
		return true
	}
	if fx.MaskRect.W <= 0 || fx.MaskRect.H <= 0 {
		return false
	}
	// The bitmap's texture, uploaded as DrawPixels does (the quad it
	// queues is taken back: this one goes through the masked pipeline).
	nOps, nInst := len(r.ops), len(r.inst)
	if !c.DrawPixels(key, version, pix, stride, w, h, bgra, src, dst) {
		return false
	}
	r.ops, r.inst = r.ops[:nOps], r.inst[:nInst]
	t := r.pixels[key]
	m := r.maskTexture(fx.MaskKey, fx.MaskVer, fx.MaskPix, fx.MaskStride, fx.MaskW, fx.MaskH)
	if t == nil || m == nil {
		return false
	}
	if t.maskBG == nil || t.maskOf != m.view {
		if t.maskBG != nil {
			r.later = append(r.later, t.maskBG.Release)
		}
		t.maskBG = r.pipes.dev.CreateBindGroup(r.pipes.maskedLayout,
			wgpu.BindGroupEntry{Binding: 0, TextureView: t.view},
			wgpu.BindGroupEntry{Binding: 1, Sampler: r.pipes.linear},
			wgpu.BindGroupEntry{Binding: 2, TextureView: m.view})
		t.maskOf = m.view
	}
	r.addMaskedQuad(r.pipes.masked, t.maskBG, dst, src, gfx.Rect{}, w, h, op, false, fx.MaskRect)
	return true
}

// DrawPixelsPartial implements PartialPixelsCompositor.
func (c webgpuCompositor) DrawPixelsPartial(key any, version, base uint64, dirty image.Rectangle, pix unsafe.Pointer, stride, w, h int, bgra bool, src, dst gfx.Rect) bool {
	r := c.r
	if key == nil || pix == nil || w <= 0 || h <= 0 || version == 0 || base == 0 {
		return c.DrawPixels(key, version, pix, stride, w, h, bgra, src, dst)
	}
	format := wgpu.FormatRGBA8Unorm
	if bgra {
		format = wgpu.FormatBGRA8Unorm
	}
	t := r.pixels[key]
	dirty = dirty.Intersect(image.Rect(0, 0, w, h))
	if t == nil || t.gpuRaster || t.tex.Width() != w || t.tex.Height() != h || t.tex.Format() != format ||
		t.version != base || dirty.Empty() {
		return c.DrawPixels(key, version, pix, stride, w, h, bgra, src, dst)
	}
	noteKeyUpload(key, dirty.Dx()*dirty.Dy()*4)
	p := unsafe.Add(pix, dirty.Min.Y*stride+dirty.Min.X*4)
	r.dev.WriteTexture(t.tex, dirty.Min.X, dirty.Min.Y, dirty.Dx(), dirty.Dy(), p, stride)
	t.version = version
	r.addQuad(r.pipes.tex, t.bg, dst, src, gfx.Rect{}, w, h, 1, false)
	return true
}

func (c webgpuCompositor) DrawYUV420(key any, version uint64, planes [3]YUVPlane, m [9]float32, off, scale [3]float32, src, dst gfx.Rect) bool {
	r := c.r
	if key == nil {
		return false
	}
	for _, p := range planes {
		if p.Pix == nil || p.W <= 0 || p.H <= 0 {
			return false
		}
	}
	t := r.yuv[key]
	ok := t != nil
	for i := 0; ok && i < 3; i++ {
		ok = t.planes[i].Width() == planes[i].W && t.planes[i].Height() == planes[i].H
	}
	if !ok {
		if t != nil {
			t.release()
		}
		t = &yuvTex{}
		for i, p := range planes {
			t.planes[i] = r.dev.CreateTexture(wgpu.TextureDescriptor{Label: "qui yuv", Width: p.W, Height: p.H,
				Format: wgpu.FormatR8Unorm, Usage: wgpu.UsageTextureBinding | wgpu.UsageCopyDst})
			t.views[i] = t.planes[i].CreateView()
		}
		t.conv = r.dev.CreateBuffer("qui yuv conv", wgpu.BufferUniform|wgpu.BufferCopyDst, 80)
		t.bg = r.dev.CreateBindGroup(r.pipes.yuvLayout,
			wgpu.BindGroupEntry{Binding: 0, TextureView: t.views[0]},
			wgpu.BindGroupEntry{Binding: 1, TextureView: t.views[1]},
			wgpu.BindGroupEntry{Binding: 2, TextureView: t.views[2]},
			wgpu.BindGroupEntry{Binding: 3, Sampler: r.pipes.linear},
			wgpu.BindGroupEntry{Binding: 4, Buffer: t.conv})
		if r.yuv == nil {
			r.yuv = map[any]*yuvTex{}
		}
		r.yuv[key] = t
	}
	if version == 0 || t.version != version {
		for i, p := range planes {
			r.dev.WriteTexture(t.planes[i], 0, 0, p.W, p.H, p.Pix, p.Stride)
		}
		t.version = version
	}
	k := [20]float32{
		m[0], m[1], m[2], 0, m[3], m[4], m[5], 0, m[6], m[7], m[8], 0,
		off[0], off[1], off[2], 0, scale[0], scale[1], scale[2], 0,
	}
	buf := make([]byte, 80)
	for i, v := range k {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(v))
	}
	r.dev.WriteBuffer(t.conv, 0, buf)
	r.addQuad(r.pipes.yuv, t.bg, dst, src, gfx.Rect{}, planes[0].W, planes[0].H, 1, false)
	return true
}

func (c webgpuCompositor) DrawPixelBuffer(pb unsafe.Pointer, src, dst gfx.Rect) bool {
	r := c.r
	e := r.pbuf.get(r.dev, r.pipes, pb)
	if e == nil {
		return false
	}
	seen := false
	for _, a := range r.access {
		seen = seen || a == &e.sharedTex
	}
	if !seen {
		r.access = append(r.access, &e.sharedTex)
	}
	r.addQuad(r.pipes.tex, e.bg, dst, src, gfx.Rect{}, e.tex.Width(), e.tex.Height(), 1, false)
	return true
}

// sharedTex is a texture over imported memory, accessed by the GPU only
// between BeginAccess and EndAccess around a submit.
type sharedTex struct {
	mem *wgpu.SharedMemory
	tex *wgpu.Texture
}

// DrawTexture implements TextureCompositor: a texture RasterizePicture
// left under key.
func (c webgpuCompositor) DrawTexture(key any, version uint64, src, dst gfx.Rect) bool {
	r := c.r
	t := r.pixels[key]
	if t == nil || !t.gpuRaster || t.version != version || version == 0 {
		return false
	}
	r.addQuad(r.pipes.tex, t.bg, dst, src, gfx.Rect{}, t.tex.Width(), t.tex.Height(), 1, false)
	return true
}

// RasterizePicture implements GPURasterizer: pic's rect is rasterized on
// the GPU into the texture cached under key (the pixels a DrawPixels of
// the same key would upload), tagged version. UI thread.
func (r *WebGPURenderer) RasterizePicture(key any, version uint64, pic *Picture, rect image.Rectangle) bool {
	if r == nil || gpuRasterOff || key == nil || version == 0 || pic == nil || rect.Empty() {
		return false
	}
	defer r.uiLock()()
	if r.dev == nil || r.pipes == nil {
		return false
	}
	w, h := rect.Dx(), rect.Dy()
	t := r.pixels[key]
	if t == nil || !t.gpuRaster || t.tex.Width() != w || t.tex.Height() != h {
		if t != nil {
			t.release()
			delete(r.pixels, key)
		}
		gt := newGPUTex(r.dev, "qui gpu raster", w, h, wgpu.FormatRGBA8Unorm)
		if gt == nil {
			return false
		}
		t = &pixelTex{tex: gt.tex, view: gt.view, bg: r.pipes.textureBindGroup(gt.view, false), gpuRaster: true}
		if r.pixels == nil {
			r.pixels = map[any]*pixelTex{}
		}
		r.pixels[key] = t
	}
	if !gpuRasterPicture(r.dev, pic, rect, &gpuTex{tex: t.tex, view: t.view, w: w, h: h}) {
		return false
	}
	t.version = version
	return true
}

var (
	_ TextureCompositor = webgpuCompositor{}
	_ GPURasterizer     = (*WebGPURenderer)(nil)
)
