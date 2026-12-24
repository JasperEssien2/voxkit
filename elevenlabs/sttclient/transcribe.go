package sttclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/JasperEssien2/voxkit/internal/httpx"
)

const (
	requestIDHeader          = "request-id"
	defaultUploadFilename    = "audio.wav"
	defaultUploadContentType = "audio/wav"
)

const (
	speechToTextRESTPath = "/v1/speech-to-text"
	// DefaultTranscribeModelID is the batch model used by Transcribe. The
	// realtime model ID ("scribe_v2_realtime") is not valid for batch requests.
	DefaultTranscribeModelID = "scribe_v1"

	maximumHTTPErrorBody  = 64 << 10
	maximumHTTPResultBody = 32 << 20
)

// TranscribeRequest is one batch (HTTP) speech-to-text request.
type TranscribeRequest struct {
	// Audio is the complete file, including its container (for example WAV).
	Audio []byte
	// Filename and ContentType describe Audio. They default to
	// "audio.wav" and "audio/wav".
	Filename    string
	ContentType string
	// ModelID defaults to DefaultTranscribeModelID.
	ModelID string
	// LanguageCode is an optional ISO language hint; empty auto-detects.
	LanguageCode string
}

// TranscribeResult is the batch transcription response.
type TranscribeResult struct {
	Text                string  `json:"text"`
	LanguageCode        string  `json:"language_code"`
	LanguageProbability float64 `json:"language_probability"`
	Words               []Word  `json:"words"`
}

// HTTPError describes a non-success response from the batch API.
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
	return fmt.Sprintf("elevenlabs speech-to-text HTTP API (http %d): %s", e.StatusCode, message)
}

// Transcribe uploads one complete audio file and returns its transcript with a
// single HTTP request. It needs an API key (single-use tokens are only valid
// for the realtime WebSocket).
func (c *Client) Transcribe(ctx context.Context, request TranscribeRequest) (*TranscribeResult, error) {
	if ctx == nil {
		return nil, fmt.Errorf("speech-to-text context is required")
	}
	if len(request.Audio) == 0 {
		return nil, fmt.Errorf("speech-to-text audio is required")
	}
	if strings.TrimSpace(c.config.APIKey) == "" {
		return nil, fmt.Errorf("elevenlabs speech-to-text HTTP requests require an api key")
	}
	endpoint, err := c.config.restURL()
	if err != nil {
		return nil, err
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	modelID := strings.TrimSpace(request.ModelID)
	if modelID == "" {
		modelID = DefaultTranscribeModelID
	}
	if err := form.WriteField(queryModelID, modelID); err != nil {
		return nil, fmt.Errorf("encode speech-to-text request: %w", err)
	}
	if language := strings.TrimSpace(request.LanguageCode); language != "" {
		if err := form.WriteField(queryLanguageCode, language); err != nil {
			return nil, fmt.Errorf("encode speech-to-text request: %w", err)
		}
	}
	filename, contentType := request.Filename, request.ContentType
	if filename == "" {
		filename = defaultUploadFilename
	}
	if contentType == "" {
		contentType = defaultUploadContentType
	}
	header := make(textproto.MIMEHeader)
	header.Set(httpx.HeaderContentDisposition, fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
	header.Set(httpx.HeaderContentType, contentType)
	part, err := form.CreatePart(header)
	if err != nil {
		return nil, fmt.Errorf("encode speech-to-text request: %w", err)
	}
	if _, err := part.Write(request.Audio); err != nil {
		return nil, fmt.Errorf("encode speech-to-text request: %w", err)
	}
	if err := form.Close(); err != nil {
		return nil, fmt.Errorf("encode speech-to-text request: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, fmt.Errorf("create speech-to-text request: %w", err)
	}
	httpRequest.Header.Set(httpx.HeaderContentType, form.FormDataContentType())
	httpRequest.Header.Set(httpx.HeaderAccept, httpx.MediaTypeJSON)
	httpRequest.Header.Set(apiKeyHeader, c.config.APIKey)

	response, err := c.httpClient.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("send elevenlabs speech-to-text HTTP request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		errorBody, readErr := io.ReadAll(io.LimitReader(response.Body, maximumHTTPErrorBody))
		if readErr != nil {
			return nil, fmt.Errorf("read elevenlabs speech-to-text error response: %w", readErr)
		}
		return nil, &HTTPError{
			StatusCode: response.StatusCode, Status: response.Status,
			Message: httpErrorMessage(errorBody), RequestID: response.Header.Get(requestIDHeader),
		}
	}
	var result TranscribeResult
	if err := json.NewDecoder(io.LimitReader(response.Body, maximumHTTPResultBody)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode elevenlabs speech-to-text response: %w", err)
	}
	return &result, nil
}

// restURL maps the configured WebSocket base URL onto the HTTP API.
func (c Config) restURL() (string, error) {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", fmt.Errorf("parse speech-to-text base url: %w", err)
	}
	switch base.Scheme {
	case httpx.SchemeWSS, httpx.SchemeHTTPS:
		base.Scheme = httpx.SchemeHTTPS
	case httpx.SchemeWS, httpx.SchemeHTTP:
		base.Scheme = httpx.SchemeHTTP
	default:
		return "", fmt.Errorf("speech-to-text base url must use http, https, ws or wss")
	}
	if base.Host == "" {
		return "", fmt.Errorf("speech-to-text base url must include a host")
	}
	base.Path = strings.TrimRight(base.Path, "/") + speechToTextRESTPath
	base.RawQuery = ""
	return base.String(), nil
}

func httpErrorMessage(body []byte) string {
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
			var nested struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(payload.Detail, &nested) == nil && nested.Message != "" {
				return nested.Message
			}
			return string(payload.Detail)
		}
	}
	return strings.TrimSpace(string(body))
}
