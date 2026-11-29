//go:build !darwin || !cgo

package vtdec

import (
	"errors"
	"time"
)

// Config describes the stream (see vtdec_darwin.go).
type Config struct {
	Codec         string
	VPS, SPS, PPS [][]byte
	AV1C          []byte
	Width, Height int
}

// Frame is one decoded picture.
type Frame struct {
	Tag              int64
	PTS              time.Duration
	Width, Height    int
	Y, U, V          []byte
	YStride, CStride int
}

// ErrUnsupported: no VideoToolbox on this platform.
var ErrUnsupported = errors.New("vtdec: unsupported")

// Hardware is false without VideoToolbox.
func Hardware(string) bool { return false }

// Decoder is never created here.
type Decoder struct{}

// New fails without VideoToolbox.
func New(Config) (*Decoder, error) { return nil, ErrUnsupported }

func (*Decoder) Decode([]byte, int64, time.Duration) ([]Frame, error) { return nil, ErrUnsupported }
func (*Decoder) Flush() []Frame                                       { return nil }
func (*Decoder) Close()                                               {}
