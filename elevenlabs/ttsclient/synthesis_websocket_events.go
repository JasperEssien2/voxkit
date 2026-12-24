package ttsclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/JasperEssien2/voxkit/internal/httpx"
	websocketconnection "github.com/JasperEssien2/voxkit/internal/wsconn"
)

type APIError struct {
	StatusCode int
	Status     string
	Message    string
	RequestID  string
}

func (e *APIError) Error() string {
	if e.StatusCode == 0 {
		return "elevenlabs websocket: " + e.Message
	}
	return fmt.Sprintf("elevenlabs websocket (http %d): %s", e.StatusCode, e.Message)
}

type websocketConnection struct {
	*websocketconnection.Connection[WebSocketEvent]
}

func (c *Client) connectWebSocket(ctx context.Context, endpoint *url.URL, apiKey string, headers http.Header) (*websocketConnection, error) {
	requestHeaders := c.config.Headers.Clone()
	if requestHeaders == nil {
		requestHeaders = make(http.Header)
	}
	for key, values := range headers {
		requestHeaders.Del(key)
		for _, value := range values {
			requestHeaders.Add(key, value)
		}
	}
	requestHeaders.Set(apiKeyHeader, apiKey)

	connection, response, err := websocketconnection.Connect(ctx, websocketconnection.Config[WebSocketEvent]{
		Endpoint: endpoint.String(), Headers: requestHeaders, Name: websocketConnectionName,
		CloseReason:     closeReason,
		EventBufferSize: websocketEventBufferSize, ErrorBufferSize: websocketErrorBufferSize,
		Dialer: c.dialer, Decode: decodeSynthesisWebSocketEvent,
	})
	if err != nil {
		return nil, websocketDialError(response, err)
	}
	return &websocketConnection{Connection: connection}, nil
}

func websocketDialError(response *http.Response, err error) error {
	if response == nil {
		return fmt.Errorf("connect elevenlabs websocket: %w", err)
	}
	if response.Body != nil {
		defer response.Body.Close()
	}
	return fmt.Errorf("connect elevenlabs websocket: %w", &APIError{
		StatusCode: response.StatusCode, Status: response.Status, Message: err.Error(),
		RequestID: response.Header.Get("request-id"),
	})
}

func (c *Client) endpoint(path string, query url.Values) *url.URL {
	endpoint := *c.baseURL
	switch endpoint.Scheme {
	case httpx.SchemeHTTPS:
		endpoint.Scheme = httpx.SchemeWSS
	case httpx.SchemeHTTP:
		endpoint.Scheme = httpx.SchemeWS
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawQuery = query.Encode()
	return &endpoint
}

func (c *websocketConnection) writeJSON(ctx context.Context, value any) error {
	return c.WriteJSON(ctx, value)
}

func (c *websocketConnection) closeWith(finalMessage any) error {
	return c.CloseWith(finalMessage)
}

func decodeSynthesisWebSocketEvent(payload []byte) (WebSocketEvent, bool, error) {
	event, skip, err := decodeWebSocketEvent(payload)
	if err != nil || skip {
		return event, skip, err
	}
	if protocolError, ok := event.(*WebSocketError); ok {
		return nil, false, protocolError
	}
	return event, false, nil
}

func decodeWebSocketEvent(payload []byte) (WebSocketEvent, bool, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, false, fmt.Errorf("decode elevenlabs websocket message: %w", err)
	}

	_, hasError := fields[fieldError]
	_, hasAudio := fields[fieldAudio]
	hasFinalAudioForTurn := isTrueJSONField(fields, fieldFinalAudioForTurn)
	hasFinal := isTrueJSONField(fields, fieldIsFinal) || isTrueJSONField(fields, fieldIsFinalCamel)
	variantCount := boolCount(hasError, hasAudio, hasFinalAudioForTurn, hasFinal)
	if variantCount > 1 {
		return nil, false, fmt.Errorf("decode elevenlabs websocket message: payload matches %d event variants", variantCount)
	}

	if hasError {
		protocolError, err := decodeProtocolError(payload)
		if err != nil {
			return nil, false, err
		}
		return protocolError, false, nil
	}

	if hasFinalAudioForTurn {
		return &WebSocketFinalAudioForTurnEvent{IsFinalAudioForTurn: true}, false, nil
	}
	if hasFinal {
		return &WebSocketFinalEvent{IsFinal: true}, false, nil
	}
	if hasAudio {
		event, err := decodeAudioEvent(payload)
		if err != nil {
			return nil, false, err
		}
		return event, false, nil
	}
	return nil, true, nil
}

func boolCount(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}

func isTrueJSONField(fields map[string]json.RawMessage, name string) bool {
	var value bool
	return json.Unmarshal(fields[name], &value) == nil && value
}

func decodeAudioEvent(payload []byte) (*WebSocketAudioEvent, error) {
	var message struct {
		Audio                    string     `json:"audio"`
		Alignment                *Alignment `json:"alignment"`
		NormalizedAlignment      *Alignment `json:"normalized_alignment"`
		NormalizedAlignmentCamel *Alignment `json:"normalizedAlignment"`
	}
	if err := json.Unmarshal(payload, &message); err != nil {
		return nil, fmt.Errorf("decode elevenlabs websocket audio event: %w", err)
	}
	audio, err := decodeAudio(message.Audio)
	if err != nil {
		return nil, err
	}
	normalized := message.NormalizedAlignment
	if normalized == nil {
		normalized = message.NormalizedAlignmentCamel
	}
	return &WebSocketAudioEvent{Audio: audio, Alignment: message.Alignment, NormalizedAlignment: normalized}, nil
}

func decodeProtocolError(payload []byte) (*WebSocketError, error) {
	var message struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
		Code    int             `json:"code"`
		Param   *string         `json:"param"`
	}
	if err := json.Unmarshal(payload, &message); err != nil {
		return nil, fmt.Errorf("decode elevenlabs websocket error event: %w", err)
	}
	var identifier string
	if err := json.Unmarshal(message.Error, &identifier); err != nil {
		var nested struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if nestedErr := json.Unmarshal(message.Error, &nested); nestedErr == nil {
			identifier = nested.Error
			if message.Message == "" {
				message.Message = nested.Message
			}
		} else {
			identifier = strings.Trim(string(message.Error), `"`)
		}
	}
	if strings.TrimSpace(message.Message) == "" {
		message.Message = identifier
	}
	return &WebSocketError{
		Message: strings.TrimSpace(message.Message), Identifier: identifier, Code: message.Code, Param: message.Param,
	}, nil
}

func decodeAudio(encoded string) ([]byte, error) {
	if encoded == "" {
		return nil, nil
	}
	audio, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode elevenlabs websocket audio: %w", err)
	}
	return audio, nil
}

func cloneValues(values url.Values) url.Values {
	cloned := make(url.Values, len(values))
	for key, entries := range values {
		cloned[key] = append([]string(nil), entries...)
	}
	return cloned
}

func setStringQuery(query url.Values, key, value string) {
	if value != "" {
		query.Set(key, value)
	}
}

func setBoolQuery(query url.Values, key string, value *bool) {
	if value != nil {
		query.Set(key, fmt.Sprintf("%t", *value))
	}
}
