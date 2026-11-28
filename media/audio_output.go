package media

import "github.com/qizhanchan/qui/media/internal/audioout"

// AudioFormat describes interleaved 16-bit little-endian PCM.
type AudioFormat = audioout.Format

// AudioSink is a running audio output (see SetAudioOutput).
type AudioSink = audioout.Sink

// SetAudioOutput replaces where every player and mixer of this process
// sends its PCM (nil restores the platform output). A process that may not
// open the audio device — a sandboxed browser renderer — installs a sink
// that forwards the PCM to a process that plays it with OpenAudioDevice.
func SetAudioOutput(open func(AudioFormat) (AudioSink, error)) { audioout.SetOpener(open) }

// OpenAudioDevice opens the platform's audio output directly, whatever
// SetAudioOutput installed.
func OpenAudioDevice(f AudioFormat) (AudioSink, error) { return audioout.OpenDevice(f) }
