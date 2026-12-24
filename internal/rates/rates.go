// Package rates holds the audio sample rates, in Hz, used across the module.
package rates

const (
	Hz8000  = 8000
	Hz16000 = 16000
	Hz22050 = 22050
	Hz24000 = 24000
	Hz32000 = 32000
	Hz44100 = 44100
	Hz48000 = 48000
)

// Silero VAD window sizes, in samples, for each rate it supports.
const (
	SileroWindow8kHz  = 256
	SileroWindow16kHz = 512
)
