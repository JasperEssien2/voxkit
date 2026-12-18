// Package llmtest provides a scriptable llm.Model for tests and offline
// prototyping.
package llmtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/invopop/jsonschema"

	"github.com/JasperEssien2/voxkit/llm"
)

// Model is a fake llm.Model. Each method delegates to its Func field; unset
// fields return an error. Every request is recorded. Safe for concurrent use.
type Model struct {
	PromptFunc           func(ctx context.Context, request llm.PromptRequest) (string, error)
	PromptStructuredFunc func(ctx context.Context, request llm.PromptRequest, schema *jsonschema.Schema) (json.RawMessage, error)
	StreamFunc           func(ctx context.Context, request llm.PromptRequest, emit func(llm.StreamEvent) error) error

	mu       sync.Mutex
	requests []llm.PromptRequest
}

var _ llm.Model = (*Model)(nil)

// NewStreaming returns a Model whose Stream emits deltas as chunks and whose
// Prompt returns their concatenation.
func NewStreaming(deltas ...string) *Model {
	content := strings.Join(deltas, "")
	return &Model{
		StreamFunc: StreamDeltas(deltas...),
		PromptFunc: func(context.Context, llm.PromptRequest) (string, error) { return content, nil },
	}
}

// NewStructured returns a Model whose PromptStructured returns response.
func NewStructured(response json.RawMessage) *Model {
	return &Model{PromptStructuredFunc: func(context.Context, llm.PromptRequest, *jsonschema.Schema) (json.RawMessage, error) {
		return response, nil
	}}
}

// Requests returns a copy of every request received, in order.
func (m *Model) Requests() []llm.PromptRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]llm.PromptRequest(nil), m.requests...)
}

// LastRequest returns the most recent request, or the zero value.
func (m *Model) LastRequest() llm.PromptRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		return llm.PromptRequest{}
	}
	return m.requests[len(m.requests)-1]
}

func (m *Model) record(request llm.PromptRequest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, request)
}

func (m *Model) Prompt(ctx context.Context, request llm.PromptRequest) (string, error) {
	m.record(request)
	if m.PromptFunc == nil {
		return "", fmt.Errorf("llmtest: Prompt is not scripted")
	}
	return m.PromptFunc(ctx, request)
}

func (m *Model) PromptStructured(ctx context.Context, request llm.PromptRequest, schema *jsonschema.Schema) (json.RawMessage, error) {
	m.record(request)
	if m.PromptStructuredFunc == nil {
		return nil, fmt.Errorf("llmtest: PromptStructured is not scripted")
	}
	return m.PromptStructuredFunc(ctx, request, schema)
}

func (m *Model) Stream(ctx context.Context, request llm.PromptRequest, emit func(llm.StreamEvent) error) error {
	m.record(request)
	if m.StreamFunc == nil {
		return fmt.Errorf("llmtest: Stream is not scripted")
	}
	return m.StreamFunc(ctx, request, emit)
}

// StreamDeltas scripts a successful stream: an in-progress event, one chunk
// per delta, then a done event with the full content.
func StreamDeltas(deltas ...string) func(context.Context, llm.PromptRequest, func(llm.StreamEvent) error) error {
	return func(ctx context.Context, _ llm.PromptRequest, emit func(llm.StreamEvent) error) error {
		if err := emit(llm.NewStreamInProgressEvent(time.Now().UTC())); err != nil {
			return err
		}
		var content strings.Builder
		for i, delta := range deltas {
			if err := ctx.Err(); err != nil {
				return err
			}
			content.WriteString(delta)
			if err := emit(llm.NewStreamChunkEvent(int64(i+1), delta, content.String())); err != nil {
				return err
			}
		}
		return emit(llm.NewStreamDoneEvent(content.String(), int64(len(deltas))))
	}
}

// StreamFailure scripts a stream that emits deltas and then fails with err,
// emitting an error event first as real providers do.
func StreamFailure(err error, deltas ...string) func(context.Context, llm.PromptRequest, func(llm.StreamEvent) error) error {
	return func(_ context.Context, _ llm.PromptRequest, emit func(llm.StreamEvent) error) error {
		var content strings.Builder
		for i, delta := range deltas {
			content.WriteString(delta)
			if emitErr := emit(llm.NewStreamChunkEvent(int64(i+1), delta, content.String())); emitErr != nil {
				return emitErr
			}
		}
		_ = emit(llm.NewStreamErrorEvent(err))
		return err
	}
}
