package deepgram

import (
	"fmt"
	"time"

	"github.com/JasperEssien2/voxkit/internal/rates"
)

const (
	defaultModel    = "nova-3"
	defaultLanguage = "en"
	defaultEncoding = "linear16"
)

const (
	defaultBaseURL          = "https://api.deepgram.com"
	defaultFinalizeTimeout  = 10 * time.Second
	defaultRecognizeTimeout = 60 * time.Second
)

type Config struct {
	APIKey      string
	BaseURL     string
	Model       string
	Language    string
	Encoding    string
	SampleRate  int
	Channels    int
	SmartFormat bool
	Punctuate   bool
	// FinalizeTimeout bounds the wait for Deepgram to answer a finalize
	// request. Deepgram may not answer when too little audio is buffered, so
	// without a bound a turn could block the stream forever. On expiry the turn
	// is reported with a TranscribedError and the stream ends with an error.
	// Default 10s.
	FinalizeTimeout time.Duration
	// RecognizeTimeout bounds one Recognize (one-shot HTTP) call. Default 60s.
	RecognizeTimeout time.Duration
}

func (c Config) withDefaults() Config {
	if c.BaseURL == "" {
		c.BaseURL = defaultBaseURL
	}
	if c.Model == "" {
		c.Model = defaultModel
	}
	if c.Language == "" {
		c.Language = defaultLanguage
	}
	if c.Encoding == "" {
		c.Encoding = defaultEncoding
	}
	if c.SampleRate == 0 {
		c.SampleRate = rates.Hz16000
	}
	if c.Channels == 0 {
		c.Channels = 1
	}
	if c.FinalizeTimeout == 0 {
		c.FinalizeTimeout = defaultFinalizeTimeout
	}
	if c.RecognizeTimeout == 0 {
		c.RecognizeTimeout = defaultRecognizeTimeout
	}
	return c
}

func (c Config) validate() error {
	if c.APIKey == "" {
		return fmt.Errorf("deepgram api key is required")
	}
	if c.BaseURL == "" {
		return fmt.Errorf("deepgram base url is required")
	}
	if c.Model == "" {
		return fmt.Errorf("deepgram stt model is required")
	}
	if c.Encoding == "" {
		return fmt.Errorf("deepgram stt encoding is required")
	}
	if c.SampleRate <= 0 {
		return fmt.Errorf("deepgram stt sample rate must be positive")
	}
	if c.Channels <= 0 {
		return fmt.Errorf("deepgram stt channels must be positive")
	}
	if c.FinalizeTimeout <= 0 {
		return fmt.Errorf("deepgram stt finalize timeout must be positive")
	}
	if c.RecognizeTimeout <= 0 {
		return fmt.Errorf("deepgram stt recognize timeout must be positive")
	}
	return nil
}
