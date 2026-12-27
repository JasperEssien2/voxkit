package deepgram

import (
	"fmt"
	"time"

	"github.com/JasperEssien2/voxkit/internal/rates"
)

const (
	defaultModel     = "aura-2-thalia-en"
	defaultEncoding  = "linear16"
	defaultContainer = "none"
	encodingMP3      = "mp3"
)

const defaultBaseURL = "https://api.deepgram.com"
const defaultSynthesisTimeout = 30 * time.Second

type Config struct {
	APIKey  string
	BaseURL string
	Model   string
	// Encoding is linear16 when empty. Set mp3 to have Synthesize return an MP3 file. Deepgram fixes the container and
	// sample rate of MP3, so leave Container and SampleRate empty with it. SynthesizeStream does not support MP3.
	Encoding   string
	Container  string
	SampleRate int
	// BitRate is in bits per second and only applies to MP3. Zero means Deepgram's default.
	BitRate int
	// SynthesisTimeout bounds the wait for Deepgram's Flushed response for one
	// request. It prevents a stalled websocket from blocking engine shutdown.
	SynthesisTimeout time.Duration
}

func (c Config) withDefaults() Config {
	if c.BaseURL == "" {
		c.BaseURL = defaultBaseURL
	}
	if c.Model == "" {
		c.Model = defaultModel
	}
	if c.Encoding == "" {
		c.Encoding = defaultEncoding
	}
	if c.Container == "" && c.Encoding != encodingMP3 {
		c.Container = defaultContainer
	}
	if c.SampleRate == 0 && c.Encoding != encodingMP3 {
		c.SampleRate = rates.Hz16000
	}
	if c.SynthesisTimeout == 0 {
		c.SynthesisTimeout = defaultSynthesisTimeout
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
		return fmt.Errorf("deepgram tts model is required")
	}
	if c.Encoding == "" {
		return fmt.Errorf("deepgram tts encoding is required")
	}
	if c.Encoding == encodingMP3 {
		if c.Container != "" || c.SampleRate != 0 {
			return fmt.Errorf("deepgram tts container and sample rate cannot be set for mp3")
		}
	} else {
		if c.Container == "" {
			return fmt.Errorf("deepgram tts container is required")
		}
		if c.SampleRate <= 0 {
			return fmt.Errorf("deepgram tts sample rate must be positive")
		}
	}
	if c.BitRate < 0 {
		return fmt.Errorf("deepgram tts bit rate must not be negative")
	}
	if c.SynthesisTimeout <= 0 {
		return fmt.Errorf("deepgram tts synthesis timeout must be positive")
	}
	return nil
}
