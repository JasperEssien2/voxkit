// Package sttclient implements the ElevenLabs Scribe v2 Realtime WebSocket API.
package sttclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/audio"
	websocketconnection "github.com/JasperEssien2/voxkit/internal/wsconn"
)

const (
	connectionName = "elevenlabs speech-to-text websocket"
)

type AudioChunk struct {
	Audio        []byte
	Commit       bool
	SampleRate   int
	PreviousText string
}

type inputAudioChunk struct {
	MessageType  string `json:"message_type"`
	AudioBase64  string `json:"audio_base_64"`
	Commit       bool   `json:"commit"`
	SampleRate   int    `json:"sample_rate"`
	PreviousText string `json:"previous_text,omitempty"`
}

type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// Client talks to ElevenLabs speech-to-text: Connect opens a realtime
// WebSocket and Transcribe makes one batch HTTP request.
type Client struct {
	config     Config
	dialer     websocketconnection.Dialer
	httpClient httpDoer
}

func NewClient(config Config) (*Client, error) {
	config = config.withDefaults()
	if err := config.validate(); err != nil {
		return nil, err
	}
	return &Client{config: config, dialer: websocket.DefaultDialer, httpClient: http.DefaultClient}, nil
}

func (c *Client) Connect(ctx context.Context) (*Connection, error) {
	if ctx == nil {
		return nil, fmt.Errorf("speech-to-text websocket context is required")
	}
	endpoint, err := c.config.websocketURL()
	if err != nil {
		return nil, err
	}
	headers := make(http.Header)
	if c.config.APIKey != "" {
		headers.Set(apiKeyHeader, c.config.APIKey)
	}
	connection, response, err := websocketconnection.Connect(ctx, websocketconnection.Config[Event]{
		Endpoint: endpoint, Headers: headers, Name: connectionName,
		CloseReason: closeReason, EventBufferSize: eventBufferSize, ErrorBufferSize: errorBufferSize,
		Dialer: c.dialer, Decode: decodeSpeechToTextEvent,
	})
	if err != nil {
		if response != nil {
			if response.Body != nil {
				_ = response.Body.Close()
			}
			return nil, fmt.Errorf("connect elevenlabs speech-to-text websocket (http %d): %w", response.StatusCode, err)
		}
		return nil, fmt.Errorf("connect elevenlabs speech-to-text websocket: %w", err)
	}
	return &Connection{connection: connection, sampleRate: c.config.SampleRate, audioFormat: c.config.AudioFormat}, nil
}

type Connection struct {
	connection  *websocketconnection.Connection[Event]
	sampleRate  int
	audioFormat AudioFormat
}

func (c *Connection) Events() <-chan Event  { return c.connection.Events() }
func (c *Connection) Errors() <-chan error  { return c.connection.Errors() }
func (c *Connection) Done() <-chan struct{} { return c.connection.Done() }

func (c *Connection) Send(ctx context.Context, chunk AudioChunk) error {
	if len(chunk.Audio) == 0 && !chunk.Commit {
		return fmt.Errorf("speech-to-text websocket audio chunk is empty")
	}

	sampleRate := chunk.SampleRate
	if sampleRate == 0 {
		sampleRate = c.sampleRate
	}
	if sampleRate <= 0 {
		return fmt.Errorf("speech-to-text websocket sample rate must be positive")
	}
	if len(chunk.Audio) != 0 && c.audioFormat != AudioFormatULaw8000 && len(chunk.Audio)%audio.PCM16BytesPerSample != 0 {
		return fmt.Errorf("speech-to-text websocket PCM audio contains an incomplete 16-bit sample")
	}
	message := inputAudioChunk{
		MessageType: inputAudioChunkMessageType,
		AudioBase64: base64.StdEncoding.EncodeToString(chunk.Audio),
		Commit:      chunk.Commit, SampleRate: sampleRate, PreviousText: chunk.PreviousText,
	}
	return c.writeJSON(ctx, message)
}

func (c *Connection) Commit(ctx context.Context) error {
	return c.writeJSON(ctx, inputAudioChunk{
		MessageType: inputAudioChunkMessageType, AudioBase64: "", Commit: true, SampleRate: c.sampleRate,
	})
}

func (c *Connection) Close() error {
	return c.connection.CloseWith(nil)
}

func (c *Connection) writeJSON(ctx context.Context, value any) error {
	return c.connection.WriteJSON(ctx, value)
}

func decodeEvent(payload []byte) (event Event, skip bool, err error) {
	var envelope struct {
		MessageType EventType `json:"message_type"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return nil, false, fmt.Errorf("decode elevenlabs speech-to-text websocket message: %w", err)
	}

	switch envelope.MessageType {
	case EventSessionStarted:
		event = &SessionStartedEvent{}
	case EventPartialTranscript:
		event = &PartialTranscriptEvent{}
	case EventCommittedTranscript:
		event = &CommittedTranscriptEvent{}
	case EventCommittedTranscriptWithTimestamps:
		event = &CommittedTranscriptWithTimestampsEvent{}
	case EventCommittedTranscriptEntities:
		event = &CommittedTranscriptEntitiesEvent{}
	case EventWarning:
		event = &WarningEvent{}
	case EventError, EventAuthError, EventQuotaExceeded, EventCommitThrottled,
		EventUnacceptedTerms, EventRateLimited, EventQueueOverflow,
		EventResourceExhausted, EventSessionTimeLimitExceeded, EventInputError,
		EventInvalidRequest, EventChunkSizeExceeded, EventInsufficientAudioActivity,
		EventTranscriberError:
		event = &ErrorEvent{}
	default:
		return nil, true, nil
	}

	if err := json.Unmarshal(payload, event); err != nil {
		return nil, false, fmt.Errorf("decode elevenlabs speech-to-text websocket event %q: %w", envelope.MessageType, err)
	}
	return event, false, nil
}

func decodeSpeechToTextEvent(payload []byte) (Event, bool, error) {
	event, skip, err := decodeEvent(payload)
	if err != nil || skip {
		return nil, skip, err
	}
	if event, ok := event.(*ErrorEvent); ok {
		return nil, false, &APIError{Type: event.MessageType, Message: event.Message}
	}
	return event, false, nil
}
