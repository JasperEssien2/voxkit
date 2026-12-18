package llm

import "time"

// StreamEventType identifies the state represented by a StreamEvent.
type StreamEventType string

const (
	StreamEventTypeInProgress StreamEventType = "in_progress"
	StreamEventTypeChunk      StreamEventType = "chunk"
	StreamEventTypeDone       StreamEventType = "done"
	StreamEventTypeError      StreamEventType = "error"
)

// StreamEvent is a discriminated union. Exactly one payload matching Type
// is populated for events created by the constructors below.
type StreamEvent struct {
	Type       StreamEventType        `json:"type"`
	InProgress *StreamInProgressEvent `json:"in_progress,omitempty"`
	Chunk      *StreamChunkEvent      `json:"chunk,omitempty"`
	Done       *StreamDoneEvent       `json:"done,omitempty"`
	Error      *StreamErrorEvent      `json:"error,omitempty"`
}

type StreamInProgressEvent struct {
	StartedAt time.Time `json:"started_at"`
}

type StreamChunkEvent struct {
	Sequence int64  `json:"sequence"`
	Delta    string `json:"delta"`
	Content  string `json:"content"`
}

type StreamDoneEvent struct {
	Content string `json:"content"`
	Chunks  int64  `json:"chunks"`
}

type StreamErrorEvent struct {
	Message string `json:"message"`
}

func NewStreamInProgressEvent(startedAt time.Time) StreamEvent {
	return StreamEvent{
		Type:       StreamEventTypeInProgress,
		InProgress: &StreamInProgressEvent{StartedAt: startedAt},
	}
}

func NewStreamChunkEvent(sequence int64, delta, content string) StreamEvent {
	return StreamEvent{
		Type: StreamEventTypeChunk,
		Chunk: &StreamChunkEvent{
			Sequence: sequence,
			Delta:    delta,
			Content:  content,
		},
	}
}

func NewStreamDoneEvent(content string, chunks int64) StreamEvent {
	return StreamEvent{
		Type: StreamEventTypeDone,
		Done: &StreamDoneEvent{Content: content, Chunks: chunks},
	}
}

func NewStreamErrorEvent(err error) StreamEvent {
	message := ""
	if err != nil {
		message = err.Error()
	}
	return StreamEvent{
		Type:  StreamEventTypeError,
		Error: &StreamErrorEvent{Message: message},
	}
}
