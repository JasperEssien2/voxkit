package sttclient

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	defaultBaseURL            = "wss://api.elevenlabs.io"
	defaultModelID            = "scribe_v2_realtime"
	defaultSampleRate         = 16000
	speechToTextWebSocketPath = "/v1/speech-to-text/realtime"
)

type AudioFormat string

const (
	AudioFormatPCM8000  AudioFormat = "pcm_8000"
	AudioFormatPCM16000 AudioFormat = "pcm_16000"
	AudioFormatPCM22050 AudioFormat = "pcm_22050"
	AudioFormatPCM24000 AudioFormat = "pcm_24000"
	AudioFormatPCM44100 AudioFormat = "pcm_44100"
	AudioFormatPCM48000 AudioFormat = "pcm_48000"
	AudioFormatULaw8000 AudioFormat = "ulaw_8000"
)

type CommitStrategy string

const (
	CommitStrategyManual CommitStrategy = "manual"
	CommitStrategyVAD    CommitStrategy = "vad"
)

// Config contains the connection options supported by ElevenLabs Scribe
// Realtime. Server-side callers should use APIKey; browser-facing callers can
// supply a short-lived Token instead.
type Config struct {
	APIKey                   string
	Token                    string
	BaseURL                  string
	ModelID                  string
	AudioFormat              AudioFormat
	SampleRate               int
	LanguageCode             string
	SecondaryLanguages       []string
	CommitStrategy           CommitStrategy
	VADThreshold             float64
	VADSilenceThresholdSecs  float64
	MinSpeechDurationMS      int
	MinSilenceDurationMS     int
	IncludeTimestamps        bool
	IncludeLanguageDetection bool
	Keyterms                 []string
	NoVerbatim               bool
	FilterBackgroundAudio    bool
}

func (c Config) withDefaults() Config {
	if c.BaseURL == "" {
		c.BaseURL = defaultBaseURL
	}
	if c.ModelID == "" {
		c.ModelID = defaultModelID
	}
	if c.AudioFormat == "" {
		c.AudioFormat = AudioFormatPCM16000
	}
	if c.SampleRate == 0 {
		c.SampleRate = defaultSampleRate
	}
	if c.CommitStrategy == "" {
		c.CommitStrategy = CommitStrategyManual
	}
	return c
}

func (c Config) validate() error {
	if strings.TrimSpace(c.APIKey) == "" && strings.TrimSpace(c.Token) == "" {
		return fmt.Errorf("elevenlabs api key or single-use token is required")
	}
	if strings.TrimSpace(c.APIKey) != "" && strings.TrimSpace(c.Token) != "" {
		return fmt.Errorf("provide either an elevenlabs api key or single-use token, not both")
	}
	if c.SampleRate <= 0 {
		return fmt.Errorf("speech-to-text websocket sample rate must be positive")
	}
	if !validAudioFormat(c.AudioFormat) {
		return fmt.Errorf("unsupported speech-to-text websocket audio format %q", c.AudioFormat)
	}
	if expected := sampleRateFor(c.AudioFormat); c.SampleRate != expected {
		return fmt.Errorf("speech-to-text websocket sample rate %d does not match audio format %q (%d Hz)", c.SampleRate, c.AudioFormat, expected)
	}
	if c.CommitStrategy != CommitStrategyManual && c.CommitStrategy != CommitStrategyVAD {
		return fmt.Errorf("unsupported speech-to-text websocket commit strategy %q", c.CommitStrategy)
	}
	if len(c.Keyterms) > 50 {
		return fmt.Errorf("speech-to-text websocket accepts at most 50 keyterms")
	}
	if c.FilterBackgroundAudio && c.IncludeTimestamps {
		return fmt.Errorf("speech-to-text websocket background audio filtering cannot be combined with timestamps")
	}
	return nil
}

func (c Config) websocketURL() (string, error) {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", fmt.Errorf("parse speech-to-text websocket base url: %w", err)
	}
	if base.Scheme != "ws" && base.Scheme != "wss" {
		return "", fmt.Errorf("speech-to-text websocket base url must use ws or wss")
	}
	if base.Host == "" {
		return "", fmt.Errorf("speech-to-text websocket base url must include a host")
	}
	base.Path = strings.TrimRight(base.Path, "/") + speechToTextWebSocketPath
	query := base.Query()
	query.Set("model_id", c.ModelID)
	query.Set("audio_format", string(c.AudioFormat))
	query.Set("commit_strategy", string(c.CommitStrategy))
	if c.Token != "" {
		query.Set("token", c.Token)
	}
	setQuery(query, "language_code", c.LanguageCode)
	for _, language := range c.SecondaryLanguages {
		if language != "" {
			query.Add("secondary_languages", language)
		}
	}
	setFloatQuery(query, "vad_threshold", c.VADThreshold)
	setFloatQuery(query, "vad_silence_threshold_secs", c.VADSilenceThresholdSecs)
	setIntQuery(query, "min_speech_duration_ms", c.MinSpeechDurationMS)
	setIntQuery(query, "min_silence_duration_ms", c.MinSilenceDurationMS)
	setBoolQuery(query, "include_timestamps", c.IncludeTimestamps)
	setBoolQuery(query, "include_language_detection", c.IncludeLanguageDetection)
	for _, keyterm := range c.Keyterms {
		if keyterm != "" {
			query.Add("keyterms", keyterm)
		}
	}
	setBoolQuery(query, "no_verbatim", c.NoVerbatim)
	setBoolQuery(query, "filter_background_audio", c.FilterBackgroundAudio)
	base.RawQuery = query.Encode()
	return base.String(), nil
}

func validAudioFormat(format AudioFormat) bool { return sampleRateFor(format) != 0 }

func sampleRateFor(format AudioFormat) int {
	switch format {
	case AudioFormatPCM8000, AudioFormatULaw8000:
		return 8000
	case AudioFormatPCM16000:
		return 16000
	case AudioFormatPCM22050:
		return 22050
	case AudioFormatPCM24000:
		return 24000
	case AudioFormatPCM44100:
		return 44100
	case AudioFormatPCM48000:
		return 48000
	default:
		return 0
	}
}

func setQuery(query url.Values, key, value string) {
	if value != "" {
		query.Set(key, value)
	}
}

func setFloatQuery(query url.Values, key string, value float64) {
	if value != 0 {
		query.Set(key, strconv.FormatFloat(value, 'f', -1, 64))
	}
}

func setIntQuery(query url.Values, key string, value int) {
	if value != 0 {
		query.Set(key, strconv.Itoa(value))
	}
}

func setBoolQuery(query url.Values, key string, value bool) {
	if value {
		query.Set(key, "true")
	}
}
