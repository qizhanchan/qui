package media

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/qizhanchan/qui/media/internal/vtdec"
)

// Where VideoToolbox decodes a codec in hardware, playback goes through it
// and the pictures are FFmpeg's, bit for bit, in presentation order (the
// same hashes as the pure-Go decoders).
func TestHWDecodeMatchesFFmpeg(t *testing.T) {
	for _, c := range e2eClips {
		t.Run(c.codec, func(t *testing.T) {
			if !vtdec.Hardware(c.codec) {
				t.Skipf("no hardware %s decoder here", c.codec)
			}
			before := hwOpened.Load()
			testMatchesFFmpeg(t, c.file, c.codec, c.hash)
			if hwOpened.Load() == before {
				t.Fatal("the hardware decoder was not used")
			}
		})
	}
}

// A factory error (a sandbox without VideoToolbox) falls back to the
// pure-Go decoder.
func TestHWDecodeFallsBack(t *testing.T) {
	SetHWVideoDecoderFactory(func(HWVideoConfig) (HWVideoDecoder, error) { return nil, vtdec.ErrUnsupported })
	defer SetHWVideoDecoderFactory(nil)
	before := hwOpened.Load()
	testMatchesFFmpeg(t, e2eClips[0].file, e2eClips[0].codec, e2eClips[0].hash)
	if hwOpened.Load() != before {
		t.Fatal("a hardware codec was opened although the factory failed")
	}
}

// A factory decoder sees whole samples with 4-byte lengths and the
// configuration's parameter sets; its pictures come out in PTS order.
func TestHWDecodeFactoryGetsSamples(t *testing.T) {
	if !vtdec.Hardware("h264") {
		t.Skip("no hardware H.264 decoder here")
	}
	var got HWVideoConfig
	samples := 0
	SetHWVideoDecoderFactory(func(cfg HWVideoConfig) (HWVideoDecoder, error) {
		got = cfg
		d, err := LocalHWVideoDecoder(cfg)
		if err != nil {
			return nil, err
		}
		return countingDecoder{d, &samples}, nil
	})
	defer SetHWVideoDecoderFactory(nil)
	testMatchesFFmpeg(t, e2eClips[0].file, "h264", e2eClips[0].hash)
	if got.Codec != "h264" || len(got.SPS) == 0 || len(got.PPS) == 0 || got.Width != 160 || got.Height != 90 {
		t.Fatalf("config %+v", got)
	}
	if samples < e2eFrames {
		t.Fatalf("decoder saw %d samples, want at least %d", samples, e2eFrames)
	}
}

type countingDecoder struct {
	HWVideoDecoder
	n *int
}

func (c countingDecoder) Decode(b []byte, tag int64, pts time.Duration) ([]HWVideoFrame, error) {
	*c.n++
	return c.HWVideoDecoder.Decode(b, tag, pts)
}

// HEVC Main 10 plays through the hardware decoder (the pure-Go decoder is
// 8-bit only); without one the stream fails as unsupported instead of
// decoding garbage.
func TestHWDecodeHEVCMain10(t *testing.T) {
	const clip = "testdata/hevc_main10_160x90.mp4" // ffmpeg testsrc2, libx265 yuv420p10le, 3 B-frames
	if !vtdec.Hardware("hevc") {
		t.Skip("no hardware HEVC decoder here")
	}
	src, err := golangBackend{}.OpenSource(clip)
	if err != nil {
		t.Fatalf("OpenSource: %v", err)
	}
	n, last := 0, time.Duration(-1)
	for {
		f, err := src.NextVideoFrame(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if f.PTS() <= last {
			t.Errorf("frame %d PTS %v not after %v", n, f.PTS(), last)
		}
		last = f.PTS()
		if gf := f.(*golangVideoFrame); n == 0 && meanLuma(gf.frame.Y.Pix) < 16 {
			t.Errorf("first frame is black (mean luma %d)", meanLuma(gf.frame.Y.Pix))
		}
		f.Release()
		n++
	}
	src.Close()
	if n != 24 {
		t.Fatalf("decoded %d frames, want 24", n)
	}

	hwDisabled = true
	defer func() { hwDisabled = false }()
	if src, err := (golangBackend{}).OpenSource(clip); err == nil {
		src.Close()
		t.Fatal("Main 10 opened without a hardware decoder")
	}
}

func meanLuma(p []byte) int {
	s := 0
	for _, v := range p {
		s += int(v)
	}
	return s / max(len(p), 1)
}
