// Package audioout is the single cgo island of the media stack: a thin audio
// output sink over CoreAudio (macOS), WASAPI (Windows) or ALSA (Linux).
//
// Everything above it — decoders, the render pump, A/V sync — is pure Go. When
// built with CGO_ENABLED=0 (or on a platform without a sink) Open returns
// ErrNotSupported, so the rest of the stack stays buildable and testable.
package audioout

import (
	"errors"
	"sync/atomic"
	"time"
)

// ErrNotSupported is returned when no audio sink is available (CGO disabled,
// or an unsupported platform).
var ErrNotSupported = errors.New("audioout: not supported on this build/platform")

// Format describes the PCM stream fed to a Sink. Samples are interleaved
// 16-bit little-endian signed integers.
type Format struct {
	SampleRate int // e.g. 44100, 48000
	Channels   int // 1 = mono, 2 = stereo
	// BufferFrames is the device buffer size in frames; 0 keeps the
	// backend default. Low values (256–512) suit interactive audio such
	// as games, at the cost of more frequent callbacks. Backends that
	// cannot honor it ignore it.
	BufferFrames int
}

// Sink is a running audio output. It owns its own playback thread; the methods
// below are control-plane only and are safe to call from any goroutine.
type Sink interface {
	// Write queues interleaved PCM for playback without blocking. It
	// returns the number of bytes accepted (less than len(pcm) when the
	// bounded buffer is full; callers retry later) and an error.
	Write(pcm []byte) (int, error)
	// Buffered reports how much accepted PCM is still queued.
	Buffered() time.Duration
	// Flush drops queued PCM and restarts HostTime at zero (after a seek).
	Flush()
	// SetRate sets the playback rate with pitch preservation (0.5–2.0).
	SetRate(r float32)
	// Play starts (or resumes) playback. Idempotent.
	Play() error
	// Pause halts playback at the current position. Idempotent.
	Pause() error
	// SetVolume sets the linear gain in [0, 1]; values outside are clamped.
	SetVolume(v float32)
	// HostTime is the content time (of the PCM written since Open or the
	// last Flush) currently being heard, derived from the device's sample
	// clock. Used as the master clock for A/V sync.
	HostTime() time.Duration
	// Close stops playback and releases the device. Idempotent.
	Close() error
}

// Open returns a Sink for the given format, or ErrNotSupported when no sink is
// available. The concrete implementation is selected by build tags.
func Open(format Format) (Sink, error) {
	if fn := opener.Load(); fn != nil {
		return (*fn)(format)
	}
	return open(format)
}

// OpenDevice opens the platform's own output, whatever SetOpener installed.
func OpenDevice(format Format) (Sink, error) { return open(format) }

// opener replaces the platform output for the whole process (SetOpener).
var opener atomic.Pointer[func(Format) (Sink, error)]

// SetOpener makes Open use fn (nil restores the platform output): a process
// that may not touch the audio device — a sandboxed browser renderer —
// hands its PCM to another process that plays it.
func SetOpener(fn func(Format) (Sink, error)) {
	if fn == nil {
		opener.Store(nil)
		return
	}
	opener.Store(&fn)
}

// Available reports whether an audio sink can be opened on this build.
func Available() bool { return opener.Load() != nil || available() }
