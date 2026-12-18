// Package llm defines the provider-neutral contract for prompting language
// models: plain completion, JSON-schema structured output and streaming.
// llm/openrouter implements it; llm/respond turns a streaming Model into
// speakable phrases for TTS; llm/llmtest provides a scriptable fake.
package llm

import (
	"context"
	"encoding/json"

	"github.com/invopop/jsonschema"
)

// Model is the provider-neutral contract for prompting a generative AI model.
//
// Stream emits an in-progress event, then chunk events carrying deltas, then
// exactly one done event with the complete content. On failure an error event
// is emitted (when possible) and the error is returned.
type Model interface {
	Prompt(ctx context.Context, request PromptRequest) (string, error)
	PromptStructured(ctx context.Context, request PromptRequest, responseSchema *jsonschema.Schema) (json.RawMessage, error)
	Stream(ctx context.Context, request PromptRequest, emit func(StreamEvent) error) error
}
