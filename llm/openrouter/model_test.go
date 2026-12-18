package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/OpenRouterTeam/go-sdk/models/components"
	"github.com/OpenRouterTeam/go-sdk/models/operations"
	"github.com/OpenRouterTeam/go-sdk/optionalnullable"
	openrouterstream "github.com/OpenRouterTeam/go-sdk/types/stream"
	"github.com/invopop/jsonschema"

	"github.com/JasperEssien2/voxkit/llm"
)

var _ llm.Model = (*Model)(nil)

func reflectStrict(value any) *jsonschema.Schema {
	reflector := jsonschema.Reflector{
		Anonymous:                  true,
		DoNotReference:             true,
		RequiredFromJSONSchemaTags: true,
	}
	schema := reflector.Reflect(value)
	schema.Version = ""
	schema.ID = ""
	schema.Ref = ""
	schema.Definitions = nil
	return schema
}

func TestPromptSendsOpenRouterChatCompletion(t *testing.T) {
	chat := &fakeChatSender{response: chatResponse("Take your time.")}
	logger := &recordingLogger{}
	provider, err := NewModel(Config{
		APIKey: "test-key",
		Model:  "openai/gpt-test",
	}, logger)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = chat

	response, err := provider.Prompt(context.Background(), llm.PromptRequest{
		Source:       "conversation_response",
		SystemPrompt: "You are a helpful assistant.",
		Instructions: "Be brief.",
		Prompt:       "respond",
		Resource:     "context",
	})
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}

	if response != "Take your time." {
		t.Fatalf("unexpected response %q", response)
	}
	if !logger.hasFields("[LLM] OpenRouter response received", "source", "conversation_response") {
		t.Fatal("expected the response and its source to be logged")
	}
	if !logger.hasFields("[LLM] OpenRouter response content", "response", "Take your time.") {
		t.Fatal("expected the response content to be logged at debug")
	}
	if chat.request.Model == nil || *chat.request.Model != "openai/gpt-test" {
		t.Fatalf("unexpected model %v", chat.request.Model)
	}
	if value, ok := chat.request.MaxCompletionTokens.Get(); !ok || value == nil || *value != int64(defaultMaxCompletionTokens) {
		t.Fatalf("expected default max completion tokens, got %v", chat.request.MaxCompletionTokens)
	}
	if value, ok := chat.request.Temperature.Get(); !ok || value == nil || *value != defaultTemperature {
		t.Fatalf("expected default temperature, got %v", chat.request.Temperature)
	}
	if len(chat.request.Messages) != 4 {
		t.Fatalf("expected system prompt, instructions, resource, and user messages, got %d", len(chat.request.Messages))
	}
	if last := chat.request.Messages[len(chat.request.Messages)-1]; last.ChatUserMessage == nil {
		t.Fatalf("expected the prompt to be sent as a user message, got %+v", last)
	}
}

func TestPromptStructuredSendsJSONSchemaResponseFormat(t *testing.T) {
	chat := &fakeChatSender{response: chatResponse(`{"summary":"Patient felt overwhelmed"}`)}
	provider, err := NewModel(Config{
		APIKey:            "test-key",
		Model:             "openai/gpt-test",
		RequireParameters: true,
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = chat

	raw, err := provider.PromptStructured(context.Background(), llm.PromptRequest{
		Instructions: "Return JSON.",
		Prompt:       "analyze",
	}, reflectStrict(&struct {
		Summary string `json:"summary" jsonschema:"required"`
	}{}))
	if err != nil {
		t.Fatalf("prompt structured: %v", err)
	}

	if string(raw) != `{"summary":"Patient felt overwhelmed"}` {
		t.Fatalf("unexpected raw JSON %s", raw)
	}
	responseFormat, err := json.Marshal(chat.request.ResponseFormat)
	if err != nil {
		t.Fatalf("marshal response format: %v", err)
	}
	var responseFormatPayload map[string]any
	if err := json.Unmarshal(responseFormat, &responseFormatPayload); err != nil {
		t.Fatalf("decode response format: %v", err)
	}
	if responseFormatPayload["type"] != "json_schema" {
		t.Fatalf("expected json_schema response format, got %#v", responseFormatPayload)
	}
	providerPreferences, ok := chat.request.Provider.Get()
	if !ok || providerPreferences == nil {
		t.Fatalf("expected provider preferences, got %#v", chat.request.Provider)
	}
	requireParameters, ok := providerPreferences.RequireParameters.Get()
	if !ok || requireParameters == nil || !*requireParameters {
		t.Fatalf("expected require_parameters provider preference, got %#v", providerPreferences.RequireParameters)
	}
}

func TestStructuredResponseFormatUsesReflectedSchemaWithoutReferences(t *testing.T) {
	type decision struct {
		Action string `json:"action" jsonschema:"required,enum=wait,enum=backchannel"`
		Text   string `json:"text" jsonschema:"required"`
	}
	schema := reflectStrict(&decision{})
	responseFormat, err := structuredResponseFormat(schema)
	if err != nil {
		t.Fatalf("build structured response format: %v", err)
	}
	payload, err := json.Marshal(responseFormat)
	if err != nil {
		t.Fatalf("marshal structured response format: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode structured response format: %v", err)
	}
	responseFormatPayload := decoded.(map[string]any)
	jsonSchemaPayload := responseFormatPayload["json_schema"].(map[string]any)
	rootSchema := jsonSchemaPayload["schema"].(map[string]any)
	for _, forbidden := range []string{"$schema", "$id", "$ref", "$defs"} {
		if _, exists := rootSchema[forbidden]; exists {
			t.Fatalf("strict reflected response must not contain %s: %#v", forbidden, rootSchema)
		}
	}
	if rootSchema["type"] != "object" || rootSchema["additionalProperties"] != false {
		t.Fatalf("structured response root must be a strict object: %#v", rootSchema)
	}
}

func TestPromptReturnsOpenRouterError(t *testing.T) {
	provider, err := NewModel(Config{APIKey: "test-key", Model: "bad/model"})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = &fakeChatSender{err: errors.New("bad model")}

	if _, err := provider.Prompt(context.Background(), llm.PromptRequest{Prompt: "respond"}); err == nil {
		t.Fatal("expected openrouter error")
	}
}

func TestStreamEmitsOpenRouterContentDeltas(t *testing.T) {
	chat := &fakeChatSender{response: streamingChatResponse(
		chatStreamEvent(`{"content":"Take "}`),
		chatStreamEvent(`{"content":"your time."}`),
	)}
	logger := &recordingLogger{}
	provider, err := NewModel(Config{
		APIKey: "test-key",
		Model:  "openai/gpt-test",
	}, logger)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = chat

	var events []llm.StreamEvent
	err = provider.Stream(context.Background(), llm.PromptRequest{
		Source: "conversation_response",
		Prompt: "respond",
	}, func(event llm.StreamEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}

	if len(events) != 4 {
		t.Fatalf("expected in-progress, two chunks, and done, got %#v", events)
	}
	if events[0].Type != llm.StreamEventTypeInProgress || events[0].InProgress == nil {
		t.Fatalf("unexpected initial event %#v", events[0])
	}
	if events[1].Type != llm.StreamEventTypeChunk || events[1].Chunk == nil ||
		events[1].Chunk.Sequence != 1 || events[1].Chunk.Delta != "Take " || events[1].Chunk.Content != "Take " {
		t.Fatalf("unexpected first chunk event %#v", events[1])
	}
	if events[2].Type != llm.StreamEventTypeChunk || events[2].Chunk == nil ||
		events[2].Chunk.Sequence != 2 || events[2].Chunk.Delta != "your time." || events[2].Chunk.Content != "Take your time." {
		t.Fatalf("unexpected second chunk event %#v", events[2])
	}
	if events[3].Type != llm.StreamEventTypeDone || events[3].Done == nil ||
		events[3].Done.Content != "Take your time." || events[3].Done.Chunks != 2 {
		t.Fatalf("unexpected done event %#v", events[3])
	}
	if chat.request.Stream == nil || !*chat.request.Stream {
		t.Fatalf("expected streaming to be enabled, got %v", chat.request.Stream)
	}
	if !logger.hasFields("[LLM] OpenRouter stream completed", "source", "conversation_response") {
		t.Fatal("expected stream completion and its source to be logged")
	}
}

func TestStreamReturnsEmitterError(t *testing.T) {
	provider, err := NewModel(Config{APIKey: "test-key", Model: "openai/gpt-test"})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = &fakeChatSender{response: streamingChatResponse(chatStreamEvent(`{"content":"hello"}`))}
	emitErr := errors.New("consumer stopped")

	err = provider.Stream(context.Background(), llm.PromptRequest{Prompt: "respond"}, func(event llm.StreamEvent) error {
		if event.Type == llm.StreamEventTypeChunk {
			return emitErr
		}
		return nil
	})
	if !errors.Is(err, emitErr) {
		t.Fatalf("expected emitter error, got %v", err)
	}
}

func TestStreamReturnsContextCancellationInsteadOfEmptyContent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	eventStream := openrouterstream.NewEventStream(
		ctx,
		strings.NewReader(""),
		func(data []byte) (components.ChatStreamingResponse, error) {
			var event components.ChatStreamingResponse
			return event, json.Unmarshal(data, &event)
		},
		"[DONE]",
	)
	response := operations.CreateSendChatCompletionRequestResponseEventStream(eventStream)
	provider, err := NewModel(Config{APIKey: "test-key", Model: "openai/gpt-test"})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = &fakeChatSender{response: &response, onSend: cancel}

	err = provider.Stream(ctx, llm.PromptRequest{Prompt: "respond"}, func(llm.StreamEvent) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}

func TestStreamReturnsOpenRouterChunkError(t *testing.T) {
	provider, err := NewModel(Config{APIKey: "test-key", Model: "openai/gpt-test"})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	provider.chat = &fakeChatSender{response: streamingChatResponse(
		`{"id":"stream-id","choices":[],"created":1,"model":"test","object":"chat.completion.chunk","error":{"code":429,"message":"rate limited"}}`,
	)}

	var events []llm.StreamEvent
	err = provider.Stream(context.Background(), llm.PromptRequest{Prompt: "respond"}, func(event llm.StreamEvent) error {
		events = append(events, event)
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "429: rate limited") {
		t.Fatalf("expected chunk error, got %v", err)
	}
	if len(events) != 2 || events[1].Type != llm.StreamEventTypeError || events[1].Error == nil ||
		!strings.Contains(events[1].Error.Message, "429: rate limited") {
		t.Fatalf("expected terminal error event, got %#v", events)
	}
}

type fakeChatSender struct {
	request  components.ChatRequest
	response *operations.SendChatCompletionRequestResponse
	err      error
	onSend   func()
}

type recordingLogger struct {
	mu      sync.Mutex
	entries []logEntry
}

type logEntry struct {
	message string
	fields  []any
}

func (l *recordingLogger) Initialize() error { return nil }
func (l *recordingLogger) Info(message string, fields ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, logEntry{message: message, fields: append([]any(nil), fields...)})
}
func (l *recordingLogger) Error(string, ...any)                {}
func (l *recordingLogger) Debug(message string, fields ...any) { l.Info(message, fields...) }

func (l *recordingLogger) hasFields(message string, expected ...any) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, entry := range l.entries {
		if entry.message != message {
			continue
		}
		fields := make(map[any]any, len(entry.fields)/2)
		for index := 0; index+1 < len(entry.fields); index += 2 {
			fields[entry.fields[index]] = entry.fields[index+1]
		}
		matched := true
		for index := 0; index+1 < len(expected); index += 2 {
			if fields[expected[index]] != expected[index+1] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func (s *fakeChatSender) Send(ctx context.Context, request components.ChatRequest, xOpenRouterMetadata *components.MetadataLevel, opts ...operations.Option) (*operations.SendChatCompletionRequestResponse, error) {
	s.request = request
	if s.onSend != nil {
		s.onSend()
	}
	return s.response, s.err
}

func chatResponse(content string) *operations.SendChatCompletionRequestResponse {
	messageContent := components.CreateChatAssistantMessageContentStr(content)
	response := operations.CreateSendChatCompletionRequestResponseChatResult(components.ChatResult{
		Choices: []components.ChatChoice{
			{
				Message: components.ChatAssistantMessage{
					Content: optionalnullable.From(&messageContent),
				},
			},
		},
	})
	return &response
}

func streamingChatResponse(events ...string) *operations.SendChatCompletionRequestResponse {
	var body strings.Builder
	for _, event := range events {
		body.WriteString("data: ")
		body.WriteString(event)
		body.WriteString("\n\n")
	}
	body.WriteString("data: [DONE]\n\n")
	eventStream := openrouterstream.NewEventStream(
		context.Background(),
		strings.NewReader(body.String()),
		func(data []byte) (components.ChatStreamingResponse, error) {
			var event components.ChatStreamingResponse
			err := json.Unmarshal(data, &event)
			return event, err
		},
		"[DONE]",
	)
	response := operations.CreateSendChatCompletionRequestResponseEventStream(eventStream)
	return &response
}

func chatStreamEvent(delta string) string {
	return `{"id":"stream-id","choices":[{"delta":` + delta + `,"index":0}],"created":1,"model":"test","object":"chat.completion.chunk"}`
}
