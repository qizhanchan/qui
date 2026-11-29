package media

import (
	"errors"
	"os"
	"sort"
	"sync/atomic"
	"time"

	"github.com/qizhanchan/qui/media/internal/av1"
	"github.com/qizhanchan/qui/media/internal/h264"
	"github.com/qizhanchan/qui/media/internal/hevc"
	"github.com/qizhanchan/qui/media/internal/vtdec"
)

// Hardware video decoding (VideoToolbox on macOS).
//
// The pure-Go decoders stay the reference and the fallback. When a
// hardware decoder can take the stream, the playback decoder feeds it the
// samples instead and reorders its pictures (VideoToolbox emits them in
// decoding order) to the stream's bumping depth.
//
// Where the decoder runs is the embedder's choice: in this process by
// default (LocalHWVideoDecoder), or elsewhere through
// SetHWVideoDecoderFactory — q-browser's sandboxed renderers cannot reach
// VideoToolbox, so a decoder process does it for them, as Chromium's GPU
// process does for its renderers (media/mojo, MojoVideoDecoder).

// HWVideoConfig describes a stream for a hardware decoder: the codec
// ("h264", "hevc", "av1"), the H.264 / HEVC parameter sets (no length
// prefixes) or the AV1 CodecConfigurationRecord (av1C payload), and the
// frame size.
type HWVideoConfig struct {
	Codec         string
	VPS, SPS, PPS [][]byte
	AV1C          []byte
	Width, Height int
}

// HWVideoFrame is a decoded 8-bit I420 picture; Tag and PTS are what the
// sample that completed it was decoded with.
type HWVideoFrame struct {
	Tag              int64
	PTS              time.Duration
	Width, Height    int
	Y, U, V          []byte
	YStride, CStride int
}

// HWVideoDecoder decodes one stream. Decode takes a sample (an access
// unit with 4-byte NAL lengths for H.264 / HEVC, a temporal unit for AV1)
// and returns the pictures it completed, in decoding order; Flush returns
// the rest. Used by one goroutine at a time.
type HWVideoDecoder interface {
	Decode(sample []byte, tag int64, pts time.Duration) ([]HWVideoFrame, error)
	Flush() []HWVideoFrame
	Close()
}

// hwOpened counts hardware codecs opened (tests, debug).
var hwOpened atomic.Int64

var hwFactory atomic.Pointer[func(HWVideoConfig) (HWVideoDecoder, error)]

// hwDisabled: QUI_MEDIA_HWDECODE=0 keeps every stream on the pure-Go
// decoders.
var hwDisabled = os.Getenv("QUI_MEDIA_HWDECODE") == "0"

// SetHWVideoDecoderFactory sets where hardware decoders come from; nil
// restores the default (LocalHWVideoDecoder). A factory error falls back
// to the pure-Go decoder for that stream.
func SetHWVideoDecoderFactory(f func(HWVideoConfig) (HWVideoDecoder, error)) {
	if f == nil {
		hwFactory.Store(nil)
		return
	}
	hwFactory.Store(&f)
}

// LocalHWVideoDecoder opens a VideoToolbox decoder in this process; an
// error where there is none (other platforms, a sandbox without access,
// a codec this Mac lacks in hardware).
func LocalHWVideoDecoder(cfg HWVideoConfig) (HWVideoDecoder, error) {
	if !vtdec.Hardware(cfg.Codec) {
		return nil, vtdec.ErrUnsupported
	}
	d, err := vtdec.New(vtdec.Config{Codec: cfg.Codec, VPS: cfg.VPS, SPS: cfg.SPS, PPS: cfg.PPS, AV1C: cfg.AV1C, Width: cfg.Width, Height: cfg.Height})
	if err != nil {
		return nil, err
	}
	return localVT{d}, nil
}

type localVT struct{ d *vtdec.Decoder }

func (l localVT) Decode(sample []byte, tag int64, pts time.Duration) ([]HWVideoFrame, error) {
	fs, err := l.d.Decode(sample, tag, pts)
	return hwFrames(fs), err
}
func (l localVT) Flush() []HWVideoFrame { return hwFrames(l.d.Flush()) }
func (l localVT) Close()                { l.d.Close() }

func hwFrames(fs []vtdec.Frame) []HWVideoFrame {
	out := make([]HWVideoFrame, len(fs))
	for i, f := range fs {
		out[i] = HWVideoFrame{Tag: f.Tag, PTS: f.PTS, Width: f.Width, Height: f.Height, Y: f.Y, U: f.U, V: f.V, YStride: f.YStride, CStride: f.CStride}
	}
	return out
}

// hwMayDecode reports whether a hardware decoder may take codec here: a
// factory is set (a decoder process), or this Mac has the hardware.
func hwMayDecode(codec string) bool {
	if hwDisabled {
		return false
	}
	return hwFactory.Load() != nil || vtdec.Hardware(codec)
}

// openHWVideoDecoder is the configured factory's decoder for cfg, or nil.
func openHWVideoDecoder(cfg HWVideoConfig) HWVideoDecoder {
	if hwDisabled {
		return nil
	}
	f := LocalHWVideoDecoder
	if p := hwFactory.Load(); p != nil {
		f = *p
	}
	d, err := f(cfg)
	if err != nil || d == nil {
		return nil
	}
	return d
}

// hwConfigOf is the hardware decoder configuration of s's video track.
func (s *golangSource) hwConfigOf() (HWVideoConfig, int, bool) {
	cfg := HWVideoConfig{}
	if s.video != nil {
		cfg.Width, cfg.Height = s.video.Width, s.video.Height
	}
	switch {
	case s.vp9:
		return cfg, 0, false // VideoToolbox's VP9 is not hardware on most Macs
	case s.av1:
		if len(s.params) == 0 {
			return cfg, 0, false
		}
		seq, err := av1.SequenceHeaderOf(s.params[0])
		if err != nil {
			return cfg, 0, false
		}
		cfg.Codec = "av1"
		cfg.AV1C = seq.CodecConfigurationRecord(s.params[0])
		if cfg.Width <= 0 {
			cfg.Width, cfg.Height = seq.MaxWidth, seq.MaxHeight
		}
		return cfg, 0, true
	case s.hevc:
		cfg.Codec = "hevc"
		reorder := 0
		for _, n := range s.params {
			if len(n) < 2 {
				continue
			}
			switch (n[0] >> 1) & 0x3f {
			case 32:
				cfg.VPS = append(cfg.VPS, n)
			case 33:
				cfg.SPS = append(cfg.SPS, n)
				if p, err := hevc.ParseSPSAnyDepth(n); err == nil {
					reorder = max(reorder, p.MaxNumReorder)
				}
			case 34:
				cfg.PPS = append(cfg.PPS, n)
			}
		}
		return cfg, reorder, len(cfg.VPS) > 0 && len(cfg.SPS) > 0 && len(cfg.PPS) > 0
	default:
		cfg.Codec = "h264"
		reorder := 0
		for _, n := range s.params {
			if len(n) < 1 {
				continue
			}
			switch n[0] & 0x1f {
			case 7:
				cfg.SPS = append(cfg.SPS, n)
				if p, err := h264.ParseSPS(n); err == nil {
					reorder = max(reorder, h264.ReorderDepth(p))
				}
			case 8:
				cfg.PPS = append(cfg.PPS, n)
			}
		}
		return cfg, reorder, len(cfg.SPS) > 0 && len(cfg.PPS) > 0
	}
}

// newHWCodec is a hardware codec for s's video track, or nil (no
// hardware decoder for it: the pure-Go decoder runs).
func (s *golangSource) newHWCodec() *hwCodec {
	cfg, reorder, ok := s.hwConfigOf()
	if !ok {
		return nil
	}
	d := openHWVideoDecoder(cfg)
	if d == nil {
		return nil
	}
	hwOpened.Add(1)
	vvDebugf("hardware %s decoder %dx%d", cfg.Codec, cfg.Width, cfg.Height)
	return &hwCodec{d: d, av1: cfg.Codec == "av1", reorder: reorder, matrix: 2}
}

// hwCodec adapts an HWVideoDecoder to videoCodec: it rebuilds each sample
// from the NAL units the playback decoder split it into, and outputs the
// pictures by PTS once more than reorder of them wait (all of them after
// Flush).
type hwCodec struct {
	d        HWVideoDecoder
	av1      bool
	reorder  int
	tag      int64
	pts      time.Duration
	waiting  []HWVideoFrame
	flushing bool
	buf      []byte
	matrix   int
}

var errHWDecode = errors.New("media: hardware decoder error")

func (c *hwCodec) SetTag(tag int64)           { c.tag = tag }
func (c *hwCodec) SetPTS(pts time.Duration)   { c.pts = pts }
func (c *hwCodec) DecodeNAL(nal []byte) error { return nil } // parameter sets: in the config

func (c *hwCodec) DecodeNALs(nals [][]byte) error {
	c.flushing = false
	b := c.buf[:0]
	if c.av1 {
		for _, n := range nals {
			b = append(b, n...)
		}
	} else {
		for _, n := range nals {
			b = append(b, byte(len(n)>>24), byte(len(n)>>16), byte(len(n)>>8), byte(len(n)))
			b = append(b, n...)
		}
	}
	c.buf = b
	fs, err := c.d.Decode(b, c.tag, c.pts)
	c.waiting = append(c.waiting, fs...)
	if err != nil {
		return errHWDecode
	}
	return nil
}

func (c *hwCodec) Flush() {
	c.waiting = append(c.waiting, c.d.Flush()...)
	c.flushing = true
}

// Next is the waiting picture with the smallest PTS, as a pooled frame.
func (c *hwCodec) Next() *h264.Frame {
	if len(c.waiting) == 0 || (!c.flushing && len(c.waiting) <= c.reorder) {
		return nil
	}
	sort.SliceStable(c.waiting, func(i, j int) bool { return c.waiting[i].PTS < c.waiting[j].PTS })
	hf := c.waiting[0]
	c.waiting = c.waiting[1:]
	if hf.Width <= 0 || hf.Height <= 0 || hf.YStride < hf.Width || hf.CStride < (hf.Width+1)/2 ||
		len(hf.Y) < hf.YStride*hf.Height || len(hf.U) < hf.CStride*((hf.Height+1)/2) || len(hf.V) < hf.CStride*((hf.Height+1)/2) {
		return c.Next()
	}
	f := h264.NewFrame(hf.Width, hf.Height)
	copyPlane(f.Y, hf.Y, hf.YStride, hf.Width, hf.Height)
	cw, ch := (hf.Width+1)/2, (hf.Height+1)/2
	copyPlane(f.Cb, hf.U, hf.CStride, cw, ch)
	copyPlane(f.Cr, hf.V, hf.CStride, cw, ch)
	f.Tag = hf.Tag
	f.Matrix = c.matrix
	f.FullRange = false // VideoToolbox's 'y420' output is video range
	if _, local := c.d.(localVT); local {
		RecycleHWVideoFrame(hf) // copied: its planes go back to the decoder
	}
	return f
}

// RecycleHWVideoFrame gives the planes of a frame a LocalHWVideoDecoder
// returned back to it, once the caller has copied them out and will not
// touch them again. Only for frames of a local decoder: a frame from
// anywhere else is left alone at worst, never reused wrongly — but its
// planes may be parts of a buffer the caller still owns.
func RecycleHWVideoFrame(f HWVideoFrame) {
	vtdec.PutPlane(f.Y)
	vtdec.PutPlane(f.U)
	vtdec.PutPlane(f.V)
}

func copyPlane(dst *h264.Plane, src []byte, stride, w, h int) {
	for y := 0; y < h && y < dst.H; y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+min(w, dst.W)], src[y*stride:y*stride+w])
	}
}

func (c *hwCodec) Close() {
	if c.d != nil {
		c.d.Close()
		c.d = nil
	}
	c.waiting = nil
}

// noHWCodec stands in for the hardware decoder a stream needs (HEVC
// Main 10) when none opened: every sample fails as unsupported.
type noHWCodec struct{}

func (noHWCodec) SetTag(int64)              {}
func (noHWCodec) DecodeNAL([]byte) error    { return hevc.ErrUnsupported }
func (noHWCodec) DecodeNALs([][]byte) error { return hevc.ErrUnsupported }
func (noHWCodec) Next() *h264.Frame         { return nil }
func (noHWCodec) Flush()                    {}
