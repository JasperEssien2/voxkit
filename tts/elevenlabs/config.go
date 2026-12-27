package elevenlabs

import (
	"fmt"
	"strings"
	"time"

	elevenlabstts "github.com/JasperEssien2/voxkit/elevenlabs/ttsclient"
	"github.com/JasperEssien2/voxkit/internal/rates"
)

const (
	defaultSynthesisTimeout = 30 * time.Second
	defaultBaseURL          = "https://api.elevenlabs.io"
	defaultModel            = "eleven_v3_conversational"
	defaultOutputFormat     = "pcm_16000"
	defaultSampleRate       = 16000
	mp3FormatPrefix         = "mp3_"
)

type Config struct {
	APIKey        string
	BaseURL       string
	Model         string
	VoiceID       string
	LanguageCode  string
	VoiceSettings *elevenlabstts.VoiceSettings
	// OutputFormat is raw PCM, pcm_16000 when empty, or an MP3 format such as mp3_44100_64 to have Synthesize return an
	// MP3 file. SynthesizeStream needs PCM.
	OutputFormat string
	// SampleRate is that of a PCM format. It is not used with MP3.
	SampleRate       int
	SynthesisTimeout time.Duration
}

func (c Config) withDefaults() Config {
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = defaultBaseURL
	}
	if strings.TrimSpace(c.Model) == "" {
		c.Model = defaultModel
	}
	if strings.TrimSpace(c.OutputFormat) == "" {
		c.OutputFormat = defaultOutputFormat
	}
	if c.SampleRate == 0 {
		c.SampleRate = defaultSampleRate
	}
	if c.SynthesisTimeout == 0 {
		c.SynthesisTimeout = defaultSynthesisTimeout
	}
	return c
}

func (c Config) validate() error {
	if strings.TrimSpace(c.APIKey) == "" {
		return fmt.Errorf("elevenlabs api key is required")
	}
	if strings.TrimSpace(c.Model) == "" {
		return fmt.Errorf("elevenlabs tts model is required")
	}
	if strings.TrimSpace(c.VoiceID) == "" {
		return fmt.Errorf("elevenlabs tts voice id is required")
	}
	expectedRate, ok := pcmSampleRate(c.OutputFormat)
	if !ok && !c.isMP3() {
		return fmt.Errorf("elevenlabs tts output format %q is not supported; raw PCM or MP3 is required", c.OutputFormat)
	}
	if ok && c.SampleRate != expectedRate {
		return fmt.Errorf("elevenlabs tts sample rate %d does not match output format %q (%d Hz)", c.SampleRate, c.OutputFormat, expectedRate)
	}
	if c.SynthesisTimeout <= 0 {
		return fmt.Errorf("elevenlabs tts synthesis timeout must be positive")
	}
	return nil
}

// isMP3 leaves checking the rest of the format to the client.
func (c Config) isMP3() bool { return strings.HasPrefix(c.OutputFormat, mp3FormatPrefix) }

func pcmSampleRate(format string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case string(elevenlabstts.OutputFormatPCM8000):
		return rates.Hz8000, true
	case string(elevenlabstts.OutputFormatPCM16000):
		return rates.Hz16000, true
	case string(elevenlabstts.OutputFormatPCM22050):
		return rates.Hz22050, true
	case string(elevenlabstts.OutputFormatPCM24000):
		return rates.Hz24000, true
	case string(elevenlabstts.OutputFormatPCM32000):
		return rates.Hz32000, true
	case string(elevenlabstts.OutputFormatPCM44100):
		return rates.Hz44100, true
	case string(elevenlabstts.OutputFormatPCM48000):
		return rates.Hz48000, true
	default:
		return 0, false
	}
}
