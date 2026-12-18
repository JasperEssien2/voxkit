package llm

import (
	"errors"
	"testing"
	"time"
)

func TestLLMStreamEventConstructorsPopulateOnlyMatchingPayload(t *testing.T) {
	startedAt := time.Now().UTC()
	tests := []struct {
		name      string
		event     StreamEvent
		eventType StreamEventType
	}{
		{name: "in progress", event: NewStreamInProgressEvent(startedAt), eventType: StreamEventTypeInProgress},
		{name: "chunk", event: NewStreamChunkEvent(1, "hello", "hello"), eventType: StreamEventTypeChunk},
		{name: "done", event: NewStreamDoneEvent("hello", 1), eventType: StreamEventTypeDone},
		{name: "error", event: NewStreamErrorEvent(errors.New("failed")), eventType: StreamEventTypeError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := test.event
			if event.Type != test.eventType {
				t.Fatalf("expected type %q, got %q", test.eventType, event.Type)
			}
			populated := 0
			for _, payload := range []any{event.InProgress, event.Chunk, event.Done, event.Error} {
				if !isNilStreamPayload(payload) {
					populated++
				}
			}
			if populated != 1 {
				t.Fatalf("expected exactly one payload, got %#v", event)
			}
		})
	}
}

func isNilStreamPayload(payload any) bool {
	switch value := payload.(type) {
	case *StreamInProgressEvent:
		return value == nil
	case *StreamChunkEvent:
		return value == nil
	case *StreamDoneEvent:
		return value == nil
	case *StreamErrorEvent:
		return value == nil
	default:
		return true
	}
}
