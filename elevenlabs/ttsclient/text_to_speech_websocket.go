package ttsclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	textToSpeechWebSocketPath       = "/v1/text-to-speech/"
	textToSpeechWebSocketSuffix     = "/stream-input"
	maximumInactivityTimeoutSeconds = 180
	textToSpeechKeepAliveText       = " "
)

type TextToSpeechWebSocketOptions struct {
	VoiceID                         string
	ModelID                         string
	OutputFormat                    OutputFormat
	LanguageCode                    string
	EnableLogging                   *bool
	InactivityTimeout               int
	SyncAlignment                   *bool
	AutoMode                        *bool
	ApplyTextNormalization          TextNormalization
	Seed                            *uint32
	EnableSSMLParsing               *bool
	VoiceSettings                   *VoiceSettings
	GenerationConfig                *GenerationConfig
	PronunciationDictionaryLocators []PronunciationDictionaryLocator
	APIKey                          string
	Headers                         http.Header
	Query                           url.Values
}

type GenerationConfig struct {
	ChunkLengthSchedule []int `json:"chunk_length_schedule,omitempty"`
}

type TextToSpeechWebSocketRequest struct {
	Text                 string `json:"text"`
	Flush                bool   `json:"flush,omitempty"`
	TryTriggerGeneration bool   `json:"try_trigger_generation,omitempty"`
}

type TextToSpeechWebSocket interface {
	Events() <-chan WebSocketEvent
	Errors() <-chan error
	Done() <-chan struct{}
	Send(context.Context, TextToSpeechWebSocketRequest) error
	KeepAlive(context.Context) error
	Close() error
}

type textToSpeechWebSocket struct {
	connection *websocketConnection
}

func (c *Client) ConnectTextToSpeechWebSocket(ctx context.Context, options *TextToSpeechWebSocketOptions) (TextToSpeechWebSocket, error) {
	if ctx == nil {
		return nil, fmt.Errorf("elevenlabs text-to-speech websocket context is required")
	}
	resolved, err := c.resolveTextToSpeechOptions(options)
	if err != nil {
		return nil, err
	}
	connection, err := c.connectWebSocket(ctx, c.textToSpeechEndpoint(resolved), resolved.APIKey, resolved.Headers)
	if err != nil {
		return nil, err
	}
	stream := &textToSpeechWebSocket{connection: connection}
	if err := stream.initialize(ctx, resolved); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return stream, nil
}

func (c *Client) resolveTextToSpeechOptions(options *TextToSpeechWebSocketOptions) (TextToSpeechWebSocketOptions, error) {
	var value TextToSpeechWebSocketOptions
	if options != nil {
		value = *options
	}
	applyTextToSpeechDefaults(&value, c.config)
	if err := validateTextToSpeechOptions(value); err != nil {
		return TextToSpeechWebSocketOptions{}, err
	}
	return value, nil
}

func applyTextToSpeechDefaults(value *TextToSpeechWebSocketOptions, config Config) {
	if strings.TrimSpace(value.VoiceID) == "" {
		value.VoiceID = config.VoiceID
	}
	if strings.TrimSpace(value.ModelID) == "" {
		value.ModelID = config.ModelID
	}
	if value.OutputFormat == "" {
		value.OutputFormat = config.OutputFormat
	}
	if strings.TrimSpace(value.APIKey) == "" {
		value.APIKey = config.APIKey
	}
}

func validateTextToSpeechOptions(value TextToSpeechWebSocketOptions) error {
	if err := validateVoiceID(value.VoiceID); err != nil {
		return err
	}
	if strings.TrimSpace(value.ModelID) == "" {
		return fmt.Errorf("elevenlabs text-to-speech websocket model id is required")
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(value.ModelID)), elevenV3ModelPrefix) {
		return fmt.Errorf("elevenlabs model %q requires the text-to-dialogue websocket", value.ModelID)
	}
	if !validOutputFormat(value.OutputFormat) || strings.HasPrefix(string(value.OutputFormat), wavFormatPrefix) {
		return fmt.Errorf("unsupported elevenlabs websocket output format %q", value.OutputFormat)
	}
	if value.InactivityTimeout < 0 || value.InactivityTimeout > maximumInactivityTimeoutSeconds {
		return fmt.Errorf("elevenlabs inactivity timeout must be between 0 and %d seconds", maximumInactivityTimeoutSeconds)
	}
	if err := validateVoiceSettings(value.VoiceSettings); err != nil {
		return err
	}
	if err := validatePronunciationDictionaries(value.PronunciationDictionaryLocators); err != nil {
		return err
	}
	if strings.TrimSpace(value.APIKey) == "" {
		return fmt.Errorf("elevenlabs api key is required")
	}
	return nil
}

func (c *Client) textToSpeechEndpoint(options TextToSpeechWebSocketOptions) *url.URL {
	query := cloneValues(options.Query)
	query.Set(queryModelID, options.ModelID)
	query.Set(outputFormatQueryParameter, string(options.OutputFormat))
	setStringQuery(query, queryLanguageCode, options.LanguageCode)
	setBoolQuery(query, queryEnableLogging, options.EnableLogging)
	setBoolQuery(query, querySyncAlignment, options.SyncAlignment)
	setBoolQuery(query, queryAutoMode, options.AutoMode)
	setStringQuery(query, queryApplyTextNormalization, string(options.ApplyTextNormalization))
	setBoolQuery(query, queryEnableSSMLParsing, options.EnableSSMLParsing)
	if options.InactivityTimeout != 0 {
		query.Set(queryInactivityTimeout, strconv.Itoa(options.InactivityTimeout))
	}
	if options.Seed != nil {
		query.Set(querySeed, strconv.FormatUint(uint64(*options.Seed), 10))
	}
	path := textToSpeechWebSocketPath + url.PathEscape(strings.TrimSpace(options.VoiceID)) + textToSpeechWebSocketSuffix
	return c.endpoint(path, query)
}

func (s *textToSpeechWebSocket) initialize(ctx context.Context, options TextToSpeechWebSocketOptions) error {
	message := struct {
		Text                            string                           `json:"text"`
		VoiceSettings                   *VoiceSettings                   `json:"voice_settings,omitempty"`
		GenerationConfig                *GenerationConfig                `json:"generation_config,omitempty"`
		PronunciationDictionaryLocators []PronunciationDictionaryLocator `json:"pronunciation_dictionary_locators,omitempty"`
	}{
		Text: textToSpeechKeepAliveText, VoiceSettings: options.VoiceSettings,
		GenerationConfig: options.GenerationConfig, PronunciationDictionaryLocators: options.PronunciationDictionaryLocators,
	}
	return s.connection.writeJSON(ctx, message)
}

func (s *textToSpeechWebSocket) Events() <-chan WebSocketEvent { return s.connection.Events() }
func (s *textToSpeechWebSocket) Errors() <-chan error          { return s.connection.Errors() }
func (s *textToSpeechWebSocket) Done() <-chan struct{}         { return s.connection.Done() }

func (s *textToSpeechWebSocket) Send(ctx context.Context, request TextToSpeechWebSocketRequest) error {
	if strings.TrimSpace(request.Text) == "" {
		return fmt.Errorf("elevenlabs text-to-speech websocket text is required")
	}
	return s.connection.writeJSON(ctx, request)
}

func (s *textToSpeechWebSocket) KeepAlive(ctx context.Context) error {
	return s.connection.writeJSON(ctx, TextToSpeechWebSocketRequest{Text: textToSpeechKeepAliveText})
}

func (s *textToSpeechWebSocket) Close() error {
	return s.connection.closeWith(TextToSpeechWebSocketRequest{Text: ""})
}
