//go:build darwin && cgo

// Package vtdec decodes H.264, HEVC and AV1 samples with VideoToolbox
// (hardware where the Mac has it) into 8-bit I420 planes.
//
// One Decoder is one VTDecompressionSession. Decode is synchronous: it
// returns once VideoToolbox has handed over the pictures the sample
// completes (decode order; callers reorder by PTS). Not safe for
// concurrent use.
package vtdec

/*
#cgo LDFLAGS: -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreFoundation
#include <VideoToolbox/VideoToolbox.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
	void *pb; // CVPixelBufferRef, retained
	int64_t tag;
	int64_t pts;
} vtOut;

typedef struct {
	VTDecompressionSessionRef s;
	CMVideoFormatDescriptionRef fd;
	pthread_mutex_t mu;
	vtOut *q;
	int n, cap;
	int errs;
} vtDec;

static void vtCallback(void *refcon, void *frameRefcon, OSStatus st, VTDecodeInfoFlags flags,
                       CVImageBufferRef img, CMTime pts, CMTime dur) {
	vtDec *d = (vtDec *)refcon;
	pthread_mutex_lock(&d->mu);
	if (st != noErr || img == NULL) {
		d->errs++;
		pthread_mutex_unlock(&d->mu);
		return;
	}
	if (d->n == d->cap) {
		int nc = d->cap ? d->cap * 2 : 8;
		vtOut *nq = realloc(d->q, nc * sizeof(vtOut));
		if (!nq) { d->errs++; pthread_mutex_unlock(&d->mu); return; }
		d->q = nq; d->cap = nc;
	}
	d->q[d->n].pb = (void *)CVPixelBufferRetain(img);
	d->q[d->n].tag = (int64_t)(intptr_t)frameRefcon;
	d->q[d->n].pts = pts.value;
	d->n++;
	pthread_mutex_unlock(&d->mu);
}

static vtDec *vtNew(void) {
	vtDec *d = calloc(1, sizeof(vtDec));
	if (d) pthread_mutex_init(&d->mu, NULL);
	return d;
}

static OSStatus vtFormatH264(vtDec *d, const uint8_t **ps, const size_t *sizes, int n) {
	return CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, n, ps, sizes, 4, &d->fd);
}

static OSStatus vtFormatHEVC(vtDec *d, const uint8_t **ps, const size_t *sizes, int n) {
	return CMVideoFormatDescriptionCreateFromHEVCParameterSets(NULL, n, ps, sizes, 4, NULL, &d->fd);
}

static OSStatus vtFormatAV1(vtDec *d, const uint8_t *av1c, size_t len, int w, int h) {
	CFDataRef data = CFDataCreate(NULL, av1c, len);
	const void *ak[] = { CFSTR("av1C") };
	const void *av[] = { data };
	CFDictionaryRef atoms = CFDictionaryCreate(NULL, ak, av, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	const void *ek[] = { kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms };
	const void *ev[] = { atoms };
	CFDictionaryRef ext = CFDictionaryCreate(NULL, ek, ev, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	OSStatus st = CMVideoFormatDescriptionCreate(NULL, kCMVideoCodecType_AV1, w, h, ext, &d->fd);
	CFRelease(ext); CFRelease(atoms); CFRelease(data);
	return st;
}

static OSStatus vtOpen(vtDec *d) {
	int32_t fmt = kCVPixelFormatType_420YpCbCr8Planar;
	CFNumberRef num = CFNumberCreate(NULL, kCFNumberSInt32Type, &fmt);
	const void *k[] = { kCVPixelBufferPixelFormatTypeKey };
	const void *v[] = { num };
	CFDictionaryRef attrs = CFDictionaryCreate(NULL, k, v, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	VTDecompressionOutputCallbackRecord cb = { vtCallback, d };
	OSStatus st = VTDecompressionSessionCreate(NULL, d->fd, NULL, attrs, &cb, &d->s);
	CFRelease(attrs); CFRelease(num);
	return st;
}

static OSStatus vtDecode(vtDec *d, const uint8_t *data, size_t len, int64_t tag, int64_t ptsNs) {
	CMBlockBufferRef bb = NULL;
	OSStatus st = CMBlockBufferCreateWithMemoryBlock(NULL, NULL, len, NULL, NULL, 0, len, kCMBlockBufferAssureMemoryNowFlag, &bb);
	if (st != noErr) return st;
	st = CMBlockBufferReplaceDataBytes(data, bb, 0, len);
	if (st != noErr) { CFRelease(bb); return st; }
	CMSampleTimingInfo ti = { kCMTimeInvalid, CMTimeMake(ptsNs, 1000000000), kCMTimeInvalid };
	CMSampleBufferRef sb = NULL;
	size_t sz = len;
	st = CMSampleBufferCreateReady(NULL, bb, d->fd, 1, 1, &ti, 1, &sz, &sb);
	CFRelease(bb);
	if (st != noErr) return st;
	VTDecodeInfoFlags info = 0;
	st = VTDecompressionSessionDecodeFrame(d->s, sb, 0, (void *)(intptr_t)tag, &info);
	CFRelease(sb);
	return st;
}

static void vtWait(vtDec *d) {
	if (d->s) {
		VTDecompressionSessionFinishDelayedFrames(d->s);
		VTDecompressionSessionWaitForAsynchronousFrames(d->s);
	}
}

// vtTake moves the oldest output into *o; 0 when none.
static int vtTake(vtDec *d, vtOut *o) {
	pthread_mutex_lock(&d->mu);
	int ok = d->n > 0;
	if (ok) {
		*o = d->q[0];
		memmove(d->q, d->q + 1, (d->n - 1) * sizeof(vtOut));
		d->n--;
	}
	pthread_mutex_unlock(&d->mu);
	return ok;
}

static int vtErrs(vtDec *d) {
	pthread_mutex_lock(&d->mu);
	int e = d->errs;
	d->errs = 0;
	pthread_mutex_unlock(&d->mu);
	return e;
}

static void vtFree(vtDec *d) {
	if (!d) return;
	if (d->s) {
		VTDecompressionSessionWaitForAsynchronousFrames(d->s);
		VTDecompressionSessionInvalidate(d->s);
		CFRelease(d->s);
	}
	vtOut o;
	while (vtTake(d, &o)) CVPixelBufferRelease((CVPixelBufferRef)o.pb);
	if (d->fd) CFRelease(d->fd);
	free(d->q);
	pthread_mutex_destroy(&d->mu);
	free(d);
}

static int vtHardware(CMVideoCodecType t) { return VTIsHardwareDecodeSupported(t); }

// vtPlanes locks pb and reports its planar I420 layout.
static void vtRelease(void *p) { CVPixelBufferRelease((CVPixelBufferRef)p); }
static int vtLock(void *ref, size_t *w, size_t *h, uint8_t **p, size_t *stride) {
	CVPixelBufferRef pb = (CVPixelBufferRef)ref;
	if (CVPixelBufferLockBaseAddress(pb, kCVPixelBufferLock_ReadOnly) != kCVReturnSuccess) return 0;
	if (CVPixelBufferGetPlaneCount(pb) != 3) { CVPixelBufferUnlockBaseAddress(pb, kCVPixelBufferLock_ReadOnly); return 0; }
	*w = CVPixelBufferGetWidth(pb);
	*h = CVPixelBufferGetHeight(pb);
	for (int i = 0; i < 3; i++) {
		p[i] = CVPixelBufferGetBaseAddressOfPlane(pb, i);
		stride[i] = CVPixelBufferGetBytesPerRowOfPlane(pb, i);
	}
	return 1;
}
static void vtUnlock(void *ref) {
	CVPixelBufferRef pb = (CVPixelBufferRef)ref;
	CVPixelBufferUnlockBaseAddress(pb, kCVPixelBufferLock_ReadOnly);
	CVPixelBufferRelease(pb);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

// Config describes the stream: the codec ("h264", "hevc", "av1"), the
// parameter sets of H.264 / HEVC (without length prefixes) or the AV1
// CodecConfigurationRecord (the av1C box payload), and the frame size.
type Config struct {
	Codec         string
	VPS, SPS, PPS [][]byte
	AV1C          []byte
	Width, Height int
}

// Frame is one decoded picture: 8-bit I420 planes the caller owns.
type Frame struct {
	Tag              int64
	PTS              time.Duration
	Width, Height    int
	Y, U, V          []byte
	YStride, CStride int
}

// ErrUnsupported: VideoToolbox cannot decode this stream here.
var ErrUnsupported = errors.New("vtdec: unsupported")

// Hardware reports whether this Mac decodes codec in hardware.
func Hardware(codec string) bool {
	switch codec {
	case "h264":
		return C.vtHardware(C.kCMVideoCodecType_H264) != 0
	case "hevc":
		return C.vtHardware(C.kCMVideoCodecType_HEVC) != 0
	case "av1":
		return C.vtHardware(C.kCMVideoCodecType_AV1) != 0
	}
	return false
}

// Decoder is one decompression session.
type Decoder struct {
	d     *C.vtDec
	codec string
	buf   []byte
}

// New opens a session for cfg.
func New(cfg Config) (*Decoder, error) {
	d := C.vtNew()
	if d == nil {
		return nil, errors.New("vtdec: out of memory")
	}
	var st C.OSStatus
	switch cfg.Codec {
	case "h264", "hevc":
		var sets [][]byte
		if cfg.Codec == "hevc" {
			sets = append(sets, cfg.VPS...)
		}
		sets = append(append(sets, cfg.SPS...), cfg.PPS...)
		if len(sets) == 0 || len(sets) > 64 {
			C.vtFree(d)
			return nil, ErrUnsupported
		}
		ptrs := C.malloc(C.size_t(len(sets)) * C.size_t(unsafe.Sizeof(uintptr(0))))
		sizes := C.malloc(C.size_t(len(sets)) * C.size_t(unsafe.Sizeof(C.size_t(0))))
		pp := unsafe.Slice((**C.uint8_t)(ptrs), len(sets))
		ss := unsafe.Slice((*C.size_t)(sizes), len(sets))
		var cbufs []unsafe.Pointer
		for i, s := range sets {
			if len(s) == 0 {
				for _, b := range cbufs {
					C.free(b)
				}
				C.free(ptrs)
				C.free(sizes)
				C.vtFree(d)
				return nil, ErrUnsupported
			}
			cb := C.CBytes(s)
			cbufs = append(cbufs, cb)
			pp[i] = (*C.uint8_t)(cb)
			ss[i] = C.size_t(len(s))
		}
		if cfg.Codec == "hevc" {
			st = C.vtFormatHEVC(d, (**C.uint8_t)(ptrs), (*C.size_t)(sizes), C.int(len(sets)))
		} else {
			st = C.vtFormatH264(d, (**C.uint8_t)(ptrs), (*C.size_t)(sizes), C.int(len(sets)))
		}
		for _, b := range cbufs {
			C.free(b)
		}
		C.free(ptrs)
		C.free(sizes)
	case "av1":
		if len(cfg.AV1C) < 4 || cfg.Width <= 0 || cfg.Height <= 0 {
			C.vtFree(d)
			return nil, ErrUnsupported
		}
		cb := C.CBytes(cfg.AV1C)
		st = C.vtFormatAV1(d, (*C.uint8_t)(cb), C.size_t(len(cfg.AV1C)), C.int(cfg.Width), C.int(cfg.Height))
		C.free(cb)
	default:
		C.vtFree(d)
		return nil, ErrUnsupported
	}
	if st != 0 {
		C.vtFree(d)
		return nil, fmt.Errorf("%w: format description %d", ErrUnsupported, int(st))
	}
	if st = C.vtOpen(d); st != 0 {
		C.vtFree(d)
		return nil, fmt.Errorf("%w: session %d", ErrUnsupported, int(st))
	}
	return &Decoder{d: d, codec: cfg.Codec}, nil
}

// Decode decodes one sample — an access unit with 4-byte NAL lengths for
// H.264 / HEVC, a temporal unit for AV1 — and returns the pictures it
// completed (decode order).
func (dec *Decoder) Decode(sample []byte, tag int64, pts time.Duration) ([]Frame, error) {
	if dec.d == nil {
		return nil, errors.New("vtdec: closed")
	}
	if len(sample) == 0 {
		return nil, nil
	}
	cb := C.CBytes(sample)
	st := C.vtDecode(dec.d, (*C.uint8_t)(cb), C.size_t(len(sample)), C.int64_t(tag), C.int64_t(pts))
	C.free(cb)
	out := dec.take()
	if st != 0 {
		return out, fmt.Errorf("vtdec: decode %d", int(st))
	}
	if C.vtErrs(dec.d) > 0 {
		return out, errors.New("vtdec: frame dropped by the decoder")
	}
	return out, nil
}

// Flush emits the pictures VideoToolbox still holds.
func (dec *Decoder) Flush() []Frame {
	if dec.d == nil {
		return nil
	}
	C.vtWait(dec.d)
	return dec.take()
}

func (dec *Decoder) take() []Frame {
	var out []Frame
	var o C.vtOut
	for C.vtTake(dec.d, &o) != 0 {
		if f, ok := copyFrame(o.pb); ok {
			f.Tag, f.PTS = int64(o.tag), time.Duration(o.pts)
			out = append(out, f)
		} else {
			C.vtRelease(o.pb)
		}
	}
	return out
}

// copyFrame copies pb's planes out and releases it.
func copyFrame(pb unsafe.Pointer) (Frame, bool) {
	var w, h C.size_t
	var p [3]*C.uint8_t
	var stride [3]C.size_t
	if C.vtLock(pb, &w, &h, &p[0], &stride[0]) == 0 {
		return Frame{}, false
	}
	defer C.vtUnlock(pb)
	W, H := int(w), int(h)
	cw, ch := (W+1)/2, (H+1)/2
	f := Frame{Width: W, Height: H, YStride: W, CStride: cw}
	// Pooled: the consumer gives them back with PutPlane (planepool.go).
	f.Y = GetPlane(W * H)
	f.U = GetPlane(cw * ch)
	f.V = GetPlane(cw * ch)
	plane := func(dst []byte, src *C.uint8_t, sstride C.size_t, rowLen, rows int) {
		s := unsafe.Slice((*byte)(unsafe.Pointer(src)), int(sstride)*(rows-1)+rowLen)
		for y := 0; y < rows; y++ {
			copy(dst[y*rowLen:(y+1)*rowLen], s[y*int(sstride):y*int(sstride)+rowLen])
		}
	}
	plane(f.Y, p[0], stride[0], W, H)
	plane(f.U, p[1], stride[1], cw, ch)
	plane(f.V, p[2], stride[2], cw, ch)
	return f, true
}

// Close ends the session.
func (dec *Decoder) Close() {
	if dec.d != nil {
		C.vtFree(dec.d)
		dec.d = nil
	}
}
