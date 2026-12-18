package mp4x

import (
	"testing"

	mp4 "github.com/abema/go-mp4"
)

// A track fragment's sample defaults come from its tfhd where it gives
// them and from the track's trex otherwise (Chromium's TrackRunIterator).
func TestFragDefaultsFallBackToTrex(t *testing.T) {
	trex := &mp4.Trex{DefaultSampleDuration: 1024, DefaultSampleSize: 7, DefaultSampleFlags: 0x10000}
	none := &mp4.Tfhd{}
	if got := fragDefaultsOf(none, trex); got != (fragDefaults{size: 7, dur: 1024, flags: 0x10000}) {
		t.Errorf("tfhd without defaults: %+v, want trex's", got)
	}
	all := &mp4.Tfhd{DefaultSampleDuration: 512, DefaultSampleSize: 9, DefaultSampleFlags: 0}
	all.SetFlags(mp4.TfhdDefaultSampleDurationPresent | mp4.TfhdDefaultSampleSizePresent | mp4.TfhdDefaultSampleFlagsPresent)
	if got := fragDefaultsOf(all, trex); got != (fragDefaults{size: 9, dur: 512, flags: 0}) {
		t.Errorf("tfhd with defaults: %+v, want tfhd's", got)
	}
	zero := &mp4.Tfhd{}
	zero.SetFlags(mp4.TfhdDefaultSampleDurationPresent)
	if got := fragDefaultsOf(zero, trex); got.dur != 1024 {
		t.Errorf("tfhd duration 0: %d, want trex's 1024", got.dur)
	}
	if got := fragDefaultsOf(none, nil); got != (fragDefaults{}) {
		t.Errorf("no trex: %+v", got)
	}
}
