package silero

import (
	"fmt"
	"time"

	"github.com/JasperEssien2/voxkit/internal/rates"
)

const (
	defaultSpeechThreshold = 0.5
	defaultMinSilence      = 900 * time.Millisecond
	defaultSpeechPad       = 150 * time.Millisecond
)

type Config struct {
	// ModelPath points to the local Silero ONNX model file.
	ModelPath string
	// SampleRate must match the model window size: 16000 Hz uses 512 samples, 8000 Hz uses 256.
	SampleRate        int
	WindowSizeSamples int
	// SpeechThreshold is the model probability cutoff for speech vs silence.
	SpeechThreshold    float32
	MinSilenceDuration time.Duration
	SpeechPadDuration  time.Duration
	// RequireFrameSampleRate forces each AudioFrame to declare its sample rate at runtime.
	RequireFrameSampleRate bool
}

func DefaultConfig(modelPath string) Config {
	return Config{
		ModelPath:              modelPath,
		SampleRate:             rates.Hz16000,
		WindowSizeSamples:      rates.SileroWindow16kHz,
		SpeechThreshold:        defaultSpeechThreshold,
		MinSilenceDuration:     defaultMinSilence,
		SpeechPadDuration:      defaultSpeechPad,
		RequireFrameSampleRate: false,
	}
}

func (c Config) withDefaults() Config {
	defaults := DefaultConfig(c.ModelPath)
	if c.SampleRate == 0 {
		c.SampleRate = defaults.SampleRate
	}
	if c.WindowSizeSamples == 0 {
		c.WindowSizeSamples = defaultWindowSize(c.SampleRate)
	}
	if c.SpeechThreshold == 0 {
		c.SpeechThreshold = defaults.SpeechThreshold
	}
	if c.MinSilenceDuration == 0 {
		c.MinSilenceDuration = defaults.MinSilenceDuration
	}
	if c.SpeechPadDuration == 0 {
		c.SpeechPadDuration = defaults.SpeechPadDuration
	}
	return c
}

func (c Config) Validate() error {
	if c.ModelPath == "" {
		return fmt.Errorf("silero model path is required")
	}
	if c.SampleRate != rates.Hz8000 && c.SampleRate != rates.Hz16000 {
		return fmt.Errorf("silero sample rate must be 8000 or 16000, got %d", c.SampleRate)
	}
	expectedWindow := defaultWindowSize(c.SampleRate)
	if c.WindowSizeSamples != expectedWindow {
		return fmt.Errorf("silero window size must be %d samples for %d Hz, got %d", expectedWindow, c.SampleRate, c.WindowSizeSamples)
	}
	if c.SpeechThreshold <= 0 || c.SpeechThreshold >= 1 {
		return fmt.Errorf("silero speech threshold must be in range (0, 1), got %f", c.SpeechThreshold)
	}
	if c.MinSilenceDuration < 0 {
		return fmt.Errorf("silero min silence duration cannot be negative")
	}
	if c.SpeechPadDuration < 0 {
		return fmt.Errorf("silero speech pad duration cannot be negative")
	}
	return nil
}

func defaultWindowSize(sampleRate int) int {
	if sampleRate == rates.Hz8000 {
		return rates.SileroWindow8kHz
	}
	return rates.SileroWindow16kHz
}
