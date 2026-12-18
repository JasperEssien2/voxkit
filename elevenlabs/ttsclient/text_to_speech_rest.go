package ttsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	textToSpeechRESTPath       = "/v1/text-to-speech/"
	textToDialogueRESTPath     = "/v1/text-to-dialogue"
	outputFormatQueryParameter = "output_format"
	contentTypeHeader          = "Content-Type"
	acceptHeader               = "Accept"
	requestIDHeader            = "request-id"
	jsonMediaType              = "application/json"
	audioMediaType             = "audio/*"
	maximumHTTPErrorBody       = 64 << 10
)

// TextToSpeechConvertRequest contains the inputs accepted by ElevenLabs' one-shot
// text-to-speech conversion endpoint. Empty client-wide options use Config defaults.
type TextToSpeechConvertRequest struct {
	Text          string
	VoiceID       string
	ModelID       string
	OutputFormat  OutputFormat
	LanguageCode  string
	VoiceSettings *VoiceSettings
	APIKey        string
	Headers       http.Header
	Query         url.Values
}

// DialogueSettings controls one-shot Eleven v3 dialogue generation.
type DialogueSettings struct {
	Stability *float64 `json:"stability,omitempty"`
}

// TextToDialogueInput assigns one text segment to an ElevenLabs voice.
type TextToDialogueInput struct {
	Text    string `json:"text"`
	VoiceID string `json:"voice_id"`
}

// TextToDialogueConvertRequest contains the inputs accepted by ElevenLabs'
// one-shot text-to-dialogue conversion endpoint.
type TextToDialogueConvertRequest struct {
	Inputs       []TextToDialogueInput
	ModelID      string
	OutputFormat OutputFormat
	LanguageCode string
	Settings     *DialogueSettings
	APIKey       string
	Headers      http.Header
	Query        url.Values
}

// HTTPError describes a non-success response from an ElevenLabs HTTP API.
type HTTPError struct {
	StatusCode int
	Status     string
	Message    string
	RequestID  string
}

func (e *HTTPError) Error() string {
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = e.Status
	}
	return fmt.Sprintf("elevenlabs HTTP API (http %d): %s", e.StatusCode, message)
}

// ConvertTextToSpeech creates speech with one HTTP request and returns the
// complete encoded audio response.
func (c *Client) ConvertTextToSpeech(ctx context.Context, request TextToSpeechConvertRequest) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("elevenlabs text-to-speech context is required")
	}
	applyTextToSpeechConvertDefaults(&request, c.config)
	if err := validateTextToSpeechConvertRequest(request); err != nil {
		return nil, err
	}
	query := cloneValues(request.Query)
	query.Set(outputFormatQueryParameter, string(request.OutputFormat))
	endpoint := c.restEndpoint(textToSpeechRESTPath+request.VoiceID, query)
	body := struct {
		Text          string         `json:"text"`
		ModelID       string         `json:"model_id"`
		LanguageCode  string         `json:"language_code,omitempty"`
		VoiceSettings *VoiceSettings `json:"voice_settings,omitempty"`
	}{request.Text, request.ModelID, request.LanguageCode, request.VoiceSettings}
	return c.convertREST(ctx, endpoint, request.APIKey, request.Headers, body)
}

// ConvertTextToDialogue creates Eleven v3 dialogue with one HTTP request and
// returns the complete encoded audio response.
func (c *Client) ConvertTextToDialogue(ctx context.Context, request TextToDialogueConvertRequest) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("elevenlabs text-to-dialogue context is required")
	}
	applyTextToDialogueConvertDefaults(&request, c.config)
	if err := validateTextToDialogueConvertRequest(request); err != nil {
		return nil, err
	}
	query := cloneValues(request.Query)
	query.Set(outputFormatQueryParameter, string(request.OutputFormat))
	endpoint := c.restEndpoint(textToDialogueRESTPath, query)
	body := struct {
		Inputs       []TextToDialogueInput `json:"inputs"`
		ModelID      string                `json:"model_id"`
		LanguageCode string                `json:"language_code,omitempty"`
		Settings     *DialogueSettings     `json:"settings,omitempty"`
	}{request.Inputs, request.ModelID, request.LanguageCode, request.Settings}
	return c.convertREST(ctx, endpoint, request.APIKey, request.Headers, body)
}

func applyTextToSpeechConvertDefaults(request *TextToSpeechConvertRequest, config Config) {
	request.Text = strings.TrimSpace(request.Text)
	if strings.TrimSpace(request.VoiceID) == "" {
		request.VoiceID = config.VoiceID
	}
	if strings.TrimSpace(request.ModelID) == "" {
		request.ModelID = config.ModelID
	}
	if request.OutputFormat == "" {
		request.OutputFormat = config.OutputFormat
	}
	if strings.TrimSpace(request.APIKey) == "" {
		request.APIKey = config.APIKey
	}
}

func applyTextToDialogueConvertDefaults(request *TextToDialogueConvertRequest, config Config) {
	if strings.TrimSpace(request.ModelID) == "" {
		request.ModelID = config.ModelID
	}
	if request.OutputFormat == "" {
		request.OutputFormat = config.OutputFormat
	}
	if strings.TrimSpace(request.APIKey) == "" {
		request.APIKey = config.APIKey
	}
}

func validateTextToSpeechConvertRequest(request TextToSpeechConvertRequest) error {
	if request.Text == "" {
		return fmt.Errorf("elevenlabs text-to-speech text is required")
	}
	if err := validateVoiceID(request.VoiceID); err != nil {
		return err
	}
	if strings.TrimSpace(request.ModelID) == "" {
		return fmt.Errorf("elevenlabs text-to-speech model id is required")
	}
	if !validOutputFormat(request.OutputFormat) {
		return fmt.Errorf("unsupported elevenlabs HTTP output format %q", request.OutputFormat)
	}
	if err := validateVoiceSettings(request.VoiceSettings); err != nil {
		return err
	}
	if strings.TrimSpace(request.APIKey) == "" {
		return fmt.Errorf("elevenlabs api key is required")
	}
	return nil
}

func validateTextToDialogueConvertRequest(request TextToDialogueConvertRequest) error {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.ModelID)), elevenV3ModelPrefix) {
		return fmt.Errorf("elevenlabs text-to-dialogue conversion requires an eleven_v3 model, got %q", request.ModelID)
	}
	if len(request.Inputs) == 0 {
		return fmt.Errorf("elevenlabs text-to-dialogue inputs are required")
	}
	for _, input := range request.Inputs {
		if strings.TrimSpace(input.Text) == "" {
			return fmt.Errorf("elevenlabs dialogue input text is required")
		}
		if err := validateVoiceID(input.VoiceID); err != nil {
			return err
		}
	}
	if !validOutputFormat(request.OutputFormat) {
		return fmt.Errorf("unsupported elevenlabs HTTP output format %q", request.OutputFormat)
	}
	if request.Settings != nil && request.Settings.Stability != nil && (*request.Settings.Stability < 0 || *request.Settings.Stability > 1) {
		return fmt.Errorf("elevenlabs dialogue stability must be between 0 and 1")
	}
	if strings.TrimSpace(request.APIKey) == "" {
		return fmt.Errorf("elevenlabs api key is required")
	}
	return nil
}

func (c *Client) restEndpoint(path string, query url.Values) *url.URL {
	endpoint := *c.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawQuery = query.Encode()
	return &endpoint
}

func (c *Client) convertREST(ctx context.Context, endpoint *url.URL, apiKey string, headers http.Header, body any) ([]byte, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode elevenlabs HTTP request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("create elevenlabs HTTP request: %w", err)
	}
	request.Header = c.config.Headers.Clone()
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	for key, values := range headers {
		request.Header.Del(key)
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	request.Header.Set(contentTypeHeader, jsonMediaType)
	request.Header.Set(acceptHeader, audioMediaType)
	request.Header.Set(apiKeyHeader, apiKey)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("send elevenlabs HTTP request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		errorBody, readErr := io.ReadAll(io.LimitReader(response.Body, maximumHTTPErrorBody))
		if readErr != nil {
			return nil, fmt.Errorf("read elevenlabs HTTP error response: %w", readErr)
		}
		return nil, &HTTPError{
			StatusCode: response.StatusCode, Status: response.Status,
			Message: extractHTTPErrorMessage(errorBody), RequestID: response.Header.Get(requestIDHeader),
		}
	}
	audio, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read elevenlabs HTTP response: %w", err)
	}
	return audio, nil
}

func extractHTTPErrorMessage(body []byte) string {
	var payload struct {
		Detail  json.RawMessage `json:"detail"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		if payload.Message != "" {
			return payload.Message
		}
		if len(payload.Detail) != 0 {
			var detail string
			if json.Unmarshal(payload.Detail, &detail) == nil {
				return detail
			}
			return string(payload.Detail)
		}
	}
	return string(body)
}
