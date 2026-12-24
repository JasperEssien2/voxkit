package elevenlabs

import (
	"fmt"
	"strings"
	"time"

	elevenlabssttws "github.com/JasperEssien2/voxkit/elevenlabs/sttclient"
	"github.com/JasperEssien2/voxkit/internal/rates"
)

const (
	defaultCommitTimeout = 15 * time.Second
	defaultModel         = "scribe_v2_realtime"
	defaultSampleRate    = rates.Hz16000
	defaultChannelCount  = 1

	defaultRecognizeModel   = elevenlabssttws.DefaultTranscribeModelID
	defaultRecognizeTimeout = 60 * time.Second
)

type Config struct {
	APIKey        string
	BaseURL       string
	Model         string
	Language      string
	AudioFormat   elevenlabssttws.AudioFormat
	SampleRate    int
	Channels      int
	CommitTimeout time.Duration
	Keyterms      []string
	NoVerbatim    bool
	// RecognizeModel is the batch model used by Recognize (one-shot HTTP).
	// Model is the realtime streaming model and is not valid there. Default
	// "scribe_v1".
	RecognizeModel string
	// RecognizeTimeout bounds one Recognize call. Default 60s.
	RecognizeTimeout time.Duration
}

func (c Config) withDefaults() Config {
	if c.Model == "" {
		c.Model = defaultModel
	}
	if c.AudioFormat == "" {
		c.AudioFormat = elevenlabssttws.AudioFormatPCM16000
	}
	if c.SampleRate == 0 {
		c.SampleRate = defaultSampleRate
	}
	if c.Channels == 0 {
		c.Channels = defaultChannelCount
	}
	if c.CommitTimeout == 0 {
		c.CommitTimeout = defaultCommitTimeout
	}
	if c.RecognizeModel == "" {
		c.RecognizeModel = defaultRecognizeModel
	}
	if c.RecognizeTimeout == 0 {
		c.RecognizeTimeout = defaultRecognizeTimeout
	}
	return c
}

func (c Config) validate() error {
	if strings.TrimSpace(c.APIKey) == "" {
		return fmt.Errorf("elevenlabs api key is required")
	}
	if strings.TrimSpace(c.Model) == "" {
		return fmt.Errorf("elevenlabs speech-to-text websocket model is required")
	}
	if c.SampleRate <= 0 {
		return fmt.Errorf("elevenlabs speech-to-text websocket sample rate must be positive")
	}
	if c.Channels != defaultChannelCount {
		return fmt.Errorf("elevenlabs speech-to-text websocket only supports mono audio")
	}
	if c.CommitTimeout <= 0 {
		return fmt.Errorf("elevenlabs speech-to-text websocket commit timeout must be positive")
	}
	if c.RecognizeTimeout <= 0 {
		return fmt.Errorf("elevenlabs speech-to-text recognize timeout must be positive")
	}
	return nil
}
