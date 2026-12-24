package ttsclient

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/JasperEssien2/voxkit/internal/httpx"
)

const (
	defaultBaseURL      = "https://api.elevenlabs.io"
	defaultModelID      = "eleven_multilingual_v2"
	defaultOutputFormat = OutputFormatMP344100128
)

// Config contains client-wide options. VoiceID, ModelID, and OutputFormat are
// defaults used by convenience methods and may be overridden per request.
type Config struct {
	APIKey       string
	BaseURL      string
	VoiceID      string
	ModelID      string
	OutputFormat OutputFormat
	Headers      http.Header
}

func (c Config) withDefaults() Config {
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = defaultBaseURL
	}
	if strings.TrimSpace(c.ModelID) == "" {
		c.ModelID = defaultModelID
	}
	if strings.TrimSpace(string(c.OutputFormat)) == "" {
		c.OutputFormat = defaultOutputFormat
	}
	return c
}

func (c Config) validate() error {
	if strings.TrimSpace(c.APIKey) == "" {
		return fmt.Errorf("elevenlabs api key is required")
	}
	if !validOutputFormat(c.OutputFormat) {
		return fmt.Errorf("unsupported elevenlabs tts output format %q", c.OutputFormat)
	}
	if strings.TrimSpace(c.VoiceID) != "" {
		if err := validateVoiceID(c.VoiceID); err != nil {
			return err
		}
	}
	_, err := parseBaseURL(c.BaseURL)
	return err
}

func parseBaseURL(rawURL string) (*url.URL, error) {
	base, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse elevenlabs tts base url: %w", err)
	}
	if base.Scheme != httpx.SchemeHTTP && base.Scheme != httpx.SchemeHTTPS {
		return nil, fmt.Errorf("elevenlabs tts base url must use http or https")
	}
	if base.Host == "" {
		return nil, fmt.Errorf("elevenlabs tts base url must include a host")
	}
	return base, nil
}
