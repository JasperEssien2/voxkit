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
	textToDialogueWebSocketPath = "/v1/text-to-dialogue/stream-input"
	maximumDialogueVoices       = 10
)

type TextToDialogueWebSocketOptions struct {
	// ModelID selects the Eleven v3 model used to synthesize the dialogue.
	ModelID string
	// OutputFormat selects the encoding and sample rate of returned audio chunks.
	OutputFormat OutputFormat
	// LanguageCode optionally constrains synthesis to a language supported by the selected model.
	LanguageCode string
	// SyncAlignment requests alignment data synchronized with each audio chunk.
	SyncAlignment *bool
	// ApplyTextNormalization controls how ElevenLabs normalizes numbers, dates, and other text.
	ApplyTextNormalization TextNormalization
	// Seed optionally makes synthesis more repeatable for otherwise identical requests.
	Seed *uint32
	// EnableLogging controls whether ElevenLabs may retain request data for logging.
	EnableLogging *bool
	// VoiceIDs lists the voices that may be referenced by dialogue inputs.
	VoiceIDs []string
	// VoiceSettings overrides the selected voices' default stability, similarity, style, boost, and speed.
	VoiceSettings *VoiceSettings
	// PronunciationDictionaryLocators selects pronunciation dictionaries applied during synthesis.
	PronunciationDictionaryLocators []PronunciationDictionaryLocator
	// APIKey overrides the client-wide API key for this connection.
	APIKey string
	// Headers adds or overrides HTTP headers used during the WebSocket upgrade.
	Headers http.Header
	// Query adds custom query parameters; typed options take precedence for known parameters.
	Query url.Values
}

type DialogueInput struct {
	Text    string `json:"text"`
	VoiceID string `json:"voice_id"`
	NewTurn bool   `json:"new_turn,omitempty"`
}

type TextToDialogueWebSocketRequest struct {
	Inputs []DialogueInput `json:"inputs"`
	Flush  bool            `json:"flush,omitempty"`
}

type TextToDialogueWebSocket interface {
	Events() <-chan WebSocketEvent
	Errors() <-chan error
	Done() <-chan struct{}
	Send(context.Context, TextToDialogueWebSocketRequest) error
	KeepAlive(context.Context) error
	Close() error
}

type textToDialogueWebSocket struct {
	connection *websocketConnection
}

func (c *Client) ConnectTextToDialogueWebSocket(ctx context.Context, options *TextToDialogueWebSocketOptions) (TextToDialogueWebSocket, error) {
	if ctx == nil {
		return nil, fmt.Errorf("elevenlabs text-to-dialogue websocket context is required")
	}
	resolved, err := c.resolveTextToDialogueOptions(options)
	if err != nil {
		return nil, err
	}
	connection, err := c.connectWebSocket(ctx, c.textToDialogueEndpoint(resolved), resolved.APIKey, resolved.Headers)
	if err != nil {
		return nil, err
	}
	stream := &textToDialogueWebSocket{connection: connection}
	if err := stream.initialize(ctx, resolved); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return stream, nil
}

func (c *Client) resolveTextToDialogueOptions(options *TextToDialogueWebSocketOptions) (TextToDialogueWebSocketOptions, error) {
	var value TextToDialogueWebSocketOptions
	if options != nil {
		value = *options
	}
	applyTextToDialogueDefaults(&value, c.config)
	if err := validateTextToDialogueOptions(value); err != nil {
		return TextToDialogueWebSocketOptions{}, err
	}
	return value, nil
}

func applyTextToDialogueDefaults(value *TextToDialogueWebSocketOptions, config Config) {
	if strings.TrimSpace(value.ModelID) == "" {
		value.ModelID = config.ModelID
	}
	if value.OutputFormat == "" {
		value.OutputFormat = config.OutputFormat
	}
	if len(value.VoiceIDs) == 0 && strings.TrimSpace(config.VoiceID) != "" {
		value.VoiceIDs = []string{config.VoiceID}
	}
	if strings.TrimSpace(value.APIKey) == "" {
		value.APIKey = config.APIKey
	}
}

func validateTextToDialogueOptions(value TextToDialogueWebSocketOptions) error {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(value.ModelID)), elevenV3ModelPrefix) {
		return fmt.Errorf("elevenlabs text-to-dialogue websocket requires an eleven_v3 model, got %q", value.ModelID)
	}
	if len(value.VoiceIDs) == 0 || len(value.VoiceIDs) > maximumDialogueVoices {
		return fmt.Errorf("elevenlabs text-to-dialogue websocket requires between 1 and %d voices", maximumDialogueVoices)
	}
	if strings.EqualFold(strings.TrimSpace(value.ModelID), conversationalModelID) && len(value.VoiceIDs) != 1 {
		return fmt.Errorf("eleven_v3_conversational requires exactly one voice")
	}
	for _, voiceID := range value.VoiceIDs {
		if err := validateVoiceID(voiceID); err != nil {
			return err
		}
	}
	if !validOutputFormat(value.OutputFormat) || strings.HasPrefix(string(value.OutputFormat), wavFormatPrefix) {
		return fmt.Errorf("unsupported elevenlabs websocket output format %q", value.OutputFormat)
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

func (c *Client) textToDialogueEndpoint(options TextToDialogueWebSocketOptions) *url.URL {
	query := cloneValues(options.Query)
	query.Set(queryModelID, options.ModelID)
	query.Set(outputFormatQueryParameter, string(options.OutputFormat))
	setStringQuery(query, queryLanguageCode, options.LanguageCode)
	setBoolQuery(query, querySyncAlignment, options.SyncAlignment)
	setStringQuery(query, queryApplyTextNormalization, string(options.ApplyTextNormalization))
	setBoolQuery(query, queryEnableLogging, options.EnableLogging)
	if options.Seed != nil {
		query.Set(querySeed, strconv.FormatUint(uint64(*options.Seed), 10))
	}
	return c.endpoint(textToDialogueWebSocketPath, query)
}

func (s *textToDialogueWebSocket) initialize(ctx context.Context, options TextToDialogueWebSocketOptions) error {
	message := struct {
		Voices                          []string                         `json:"voices"`
		VoiceSettings                   *VoiceSettings                   `json:"voice_settings,omitempty"`
		PronunciationDictionaryLocators []PronunciationDictionaryLocator `json:"pronunciation_dictionary_locators,omitempty"`
	}{
		Voices: options.VoiceIDs, VoiceSettings: options.VoiceSettings,
		PronunciationDictionaryLocators: options.PronunciationDictionaryLocators,
	}
	return s.connection.writeJSON(ctx, message)
}

func (s *textToDialogueWebSocket) Events() <-chan WebSocketEvent { return s.connection.Events() }
func (s *textToDialogueWebSocket) Errors() <-chan error          { return s.connection.Errors() }
func (s *textToDialogueWebSocket) Done() <-chan struct{}         { return s.connection.Done() }

func (s *textToDialogueWebSocket) Send(ctx context.Context, request TextToDialogueWebSocketRequest) error {
	if len(request.Inputs) == 0 {
		return fmt.Errorf("elevenlabs text-to-dialogue websocket inputs are required")
	}
	for _, input := range request.Inputs {
		if strings.TrimSpace(input.Text) == "" {
			return fmt.Errorf("elevenlabs dialogue input text is required")
		}
		if err := validateVoiceID(input.VoiceID); err != nil {
			return err
		}
	}
	return s.connection.writeJSON(ctx, request)
}

func (s *textToDialogueWebSocket) KeepAlive(ctx context.Context) error {
	return s.connection.writeJSON(ctx, struct {
		KeepAlive bool `json:"keep_alive"`
	}{KeepAlive: true})
}

func (s *textToDialogueWebSocket) Close() error {
	return s.connection.closeWith(struct {
		CloseSocket bool `json:"close_socket"`
	}{CloseSocket: true})
}
