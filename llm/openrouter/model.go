package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	openroutersdk "github.com/OpenRouterTeam/go-sdk"
	"github.com/OpenRouterTeam/go-sdk/models/components"
	"github.com/OpenRouterTeam/go-sdk/models/operations"
	"github.com/OpenRouterTeam/go-sdk/optionalnullable"
	"github.com/invopop/jsonschema"

	"github.com/JasperEssien2/voxkit/internal/httpx"
	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/logging"
)

const (
	jsonNull           = "null"
	responseSchemaName = "structured_response"
	// searchResults and searchResultsTotal bound what one search and one request may cost.
	searchResults      = 5
	searchResultsTotal = 15
	// resourcePreamble introduces PromptRequest.Resource to the model.
	resourcePreamble = "Use this structured context as source material. Do not quote private details unnecessarily.\n\n"
)

// Model implements llm.Model using OpenRouter chat completions.
type Model struct {
	config Config
	chat   chatSender
	logger logging.Logger
}

// chatSender mirrors the SDK chat client method so tests can inject a fake
// without wrapping or reconfiguring the full OpenRouter SDK client.
type chatSender interface {
	Send(ctx context.Context, chatRequest components.ChatRequest, xOpenRouterMetadata *components.MetadataLevel, opts ...operations.Option) (*operations.SendChatCompletionRequestResponse, error)
}

func NewModel(config Config, appLoggers ...logging.Logger) (*Model, error) {
	config = config.withDefaults()
	if err := config.validate(); err != nil {
		return nil, err
	}
	client := openroutersdk.New(
		openroutersdk.WithSecurity(config.APIKey),
		openroutersdk.WithClient(&http.Client{Timeout: config.Timeout}),
	)
	return &Model{config: config, chat: client.Chat, logger: logging.OrDefault(appLoggers...)}, nil
}

func (p *Model) Prompt(ctx context.Context, request llm.PromptRequest) (string, error) {
	if strings.TrimSpace(request.Prompt) == "" {
		return "", fmt.Errorf("prompt is required")
	}
	response, err := p.complete(ctx, request, nil)
	if err != nil {
		return "", err
	}
	return response, nil
}

func (p *Model) PromptStructured(ctx context.Context, request llm.PromptRequest, responseSchema *jsonschema.Schema) (json.RawMessage, error) {
	if strings.TrimSpace(request.Prompt) == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	if responseSchema == nil {
		return nil, fmt.Errorf("response schema is required")
	}
	responseFormat, err := structuredResponseFormat(responseSchema)
	if err != nil {
		return nil, err
	}
	response, err := p.complete(ctx, request, &responseFormat)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(response), &raw); err != nil {
		return nil, fmt.Errorf("openrouter structured response was not valid JSON: %w", err)
	}
	if len(raw) == 0 || string(raw) == jsonNull {
		return nil, fmt.Errorf("openrouter structured response was empty")
	}
	return raw, nil
}

// Stream sends a streaming chat completion request and emits state transitions
// and non-empty content deltas as they arrive from OpenRouter.
func (p *Model) Stream(ctx context.Context, request llm.PromptRequest, emitLLMStreamEvent func(llm.StreamEvent) error) error {
	if strings.TrimSpace(request.Prompt) == "" {
		return fmt.Errorf("prompt is required")
	}
	if emitLLMStreamEvent == nil {
		return fmt.Errorf("streaming event emitter is required")
	}

	startedAt := time.Now()
	p.logger.Debug("[LLM] sending streaming request to OpenRouter", "source", request.Source)
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			p.logger.Info("[LLM] OpenRouter streaming request canceled", "source", request.Source, "reason", err)
		} else {
			p.logger.Error("[LLM] OpenRouter streaming request unavailable", "source", request.Source, "error", err)
		}
		return err
	}
	if err := emitLLMStreamEvent(llm.NewStreamInProgressEvent(startedAt.UTC())); err != nil {
		return fmt.Errorf("emit openrouter streaming in-progress event: %w", err)
	}

	requestBody := p.chatRequest(request, nil)
	streaming := true
	requestBody.Stream = &streaming
	response, err := p.chat.Send(ctx, requestBody, nil)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			p.logger.Info("[LLM] OpenRouter streaming request canceled", "source", request.Source, "reason", context.Canceled)
		} else {
			p.logger.Error("[LLM] OpenRouter streaming request failed", "source", request.Source, "error", err)
		}
		return emitStreamError(emitLLMStreamEvent, fmt.Errorf("openrouter streaming chat completion: %w", err))
	}
	if response == nil || response.EventStream == nil {
		return emitStreamError(emitLLMStreamEvent, fmt.Errorf("openrouter streaming response was empty"))
	}

	eventStream := response.EventStream
	defer eventStream.Close()
	var content strings.Builder
	var sequence int64
	for eventStream.Next() {
		event := eventStream.Value()
		if event == nil {
			continue
		}
		chunk := event.Data
		if chunk.Error != nil {
			return emitStreamError(emitLLMStreamEvent, fmt.Errorf("openrouter streaming response error %d: %s", chunk.Error.Code, chunk.Error.Message))
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		if truncated(chunk.Choices[0].FinishReason) {
			return emitStreamError(emitLLMStreamEvent, llm.ErrTruncated)
		}
		contentDelta, ok := chunk.Choices[0].Delta.Content.Get()
		if !ok || contentDelta == nil || *contentDelta == "" {
			continue
		}
		sequence++
		textDelta := *contentDelta
		content.WriteString(textDelta)
		if err := emitLLMStreamEvent(llm.NewStreamChunkEvent(sequence, textDelta, content.String())); err != nil {
			return fmt.Errorf("emit openrouter streaming chunk event: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			p.logger.Info("[LLM] OpenRouter streaming request canceled", "source", request.Source, "reason", err)
		}
		return err
	}
	if err := eventStream.Err(); err != nil {
		return emitStreamError(emitLLMStreamEvent, fmt.Errorf("read openrouter streaming response: %w", err))
	}
	if sequence == 0 {
		return emitStreamError(emitLLMStreamEvent, fmt.Errorf("openrouter streaming response content was empty"))
	}
	if err := emitLLMStreamEvent(llm.NewStreamDoneEvent(content.String(), sequence)); err != nil {
		return fmt.Errorf("emit openrouter streaming done event: %w", err)
	}

	p.logger.Info("[LLM] OpenRouter stream completed",
		"source", request.Source,
		"duration", time.Since(startedAt),
	)
	return nil
}

func emitStreamError(emitLLMStreamEvent func(llm.StreamEvent) error, streamErr error) error {
	if err := emitLLMStreamEvent(llm.NewStreamErrorEvent(streamErr)); err != nil {
		return fmt.Errorf("%w; emit openrouter streaming error event: %v", streamErr, err)
	}
	return streamErr
}

func (p *Model) complete(ctx context.Context, request llm.PromptRequest, responseFormat *components.ResponseFormat) (string, error) {
	startedAt := time.Now()
	p.logger.Debug("[LLM] sending request to OpenRouter", "source", request.Source)
	if err := ctx.Err(); err != nil {
		p.logger.Error("[LLM] OpenRouter request canceled", "source", request.Source, "error", err)
		return "", err
	}

	requestBody := p.chatRequest(request, responseFormat)

	response, err := p.chat.Send(ctx, requestBody, nil)
	if err != nil {
		p.logger.Error("[LLM] OpenRouter request failed", "source", request.Source, "error", err)
		return "", fmt.Errorf("openrouter chat completion: %w", err)
	}
	if response == nil || response.ChatResult == nil {
		return "", fmt.Errorf("openrouter response was empty")
	}

	if len(response.ChatResult.Choices) == 0 {
		return "", fmt.Errorf("openrouter response had no choices")
	}
	if truncated(response.ChatResult.Choices[0].FinishReason) {
		return "", llm.ErrTruncated
	}
	content, err := assistantContent(response.ChatResult.Choices[0].Message)
	if err != nil {
		return "", err
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return "", fmt.Errorf("openrouter response content was empty")
	}
	p.logger.Info("[LLM] OpenRouter response received",
		"source", request.Source,
		"chars", len(content),
		"duration", time.Since(startedAt),
	)
	// Model output can contain personal data, so it is only logged at Debug.
	p.logger.Debug("[LLM] OpenRouter response content", "source", request.Source, "response", content)
	return content, nil
}

func (p *Model) chatRequest(request llm.PromptRequest, responseFormat *components.ResponseFormat) components.ChatRequest {
	requestBody := components.ChatRequest{
		Model:    openroutersdk.Pointer(p.config.Model),
		Messages: openRouterMessages(request),
	}
	if p.config.MaxCompletionTokens > 0 {
		maxCompletionTokens := int64(p.config.MaxCompletionTokens)
		requestBody.MaxCompletionTokens = optionalnullable.From(&maxCompletionTokens)
	}
	if p.config.Temperature != nil {
		requestBody.Temperature = optionalnullable.From(p.config.Temperature)
	}
	if p.config.ReasoningEffort != "" {
		effort := components.ChatRequestEffort(p.config.ReasoningEffort)
		requestBody.Reasoning = &components.ChatRequestReasoning{Effort: optionalnullable.From(&effort)}
	}
	if request.WebSearch {
		requestBody.Tools = []components.ChatFunctionTool{webSearchTool(p.config.WebSearchEngine)}
	}
	if responseFormat != nil {
		requestBody.ResponseFormat = responseFormat
		if p.config.RequireParameters {
			requireParameters := true
			requestBody.Provider = optionalnullable.From(&components.ProviderPreferences{
				RequireParameters: optionalnullable.From(&requireParameters),
			})
		}
	}
	return requestBody
}

// webSearchTool is OpenRouter's own search tool, which it runs itself before replying.
func webSearchTool(engine string) components.ChatFunctionTool {
	maxResults, maxTotal := int64(searchResults), int64(searchResultsTotal)
	config := components.WebSearchConfig{MaxResults: &maxResults, MaxTotalResults: &maxTotal}
	if engine != "" {
		chosen := components.WebSearchEngineEnum(engine)
		config.Engine = &chosen
	}
	return components.CreateChatFunctionToolOpenRouterWebSearchServerTool(components.OpenRouterWebSearchServerTool{
		Parameters: &config,
		Type:       components.OpenRouterWebSearchServerToolTypeOpenrouterWebSearch,
	})
}

func openRouterMessages(request llm.PromptRequest) []components.ChatMessages {
	messages := make([]components.ChatMessages, 0, len(request.History)+4)
	if strings.TrimSpace(request.SystemPrompt) != "" {
		messages = append(messages, systemMessage(request.SystemPrompt))
	}
	if strings.TrimSpace(request.Instructions) != "" {
		messages = append(messages, systemMessage(request.Instructions))
	}
	if strings.TrimSpace(request.Resource) != "" {
		messages = append(messages, systemMessage(resourcePreamble+request.Resource))
	}
	for _, message := range request.History {
		if strings.TrimSpace(message.Content) == "" {
			continue
		}
		messages = append(messages, chatMessage(message.Role, message.Content))
	}
	// The prompt is end-user content (often a speech transcript), so it must not
	// be granted system-level authority.
	messages = append(messages, promptMessage(request.Prompt, request.Attachments))
	return messages
}

func truncated(reason *components.ChatFinishReasonEnum) bool {
	return reason != nil && *reason == components.ChatFinishReasonEnumLength
}

// promptMessage is the user message, with any attachments after the text.
func promptMessage(prompt string, attachments []llm.Attachment) components.ChatMessages {
	if len(attachments) == 0 {
		return userMessage(prompt)
	}
	items := []components.ChatContentItems{components.CreateChatContentItemsText(components.ChatContentText{
		Text: prompt, Type: components.ChatContentTextTypeText,
	})}
	for _, attachment := range attachments {
		url := httpx.DataURL(attachment.MIMEType, attachment.Data)
		if strings.HasPrefix(attachment.MIMEType, httpx.ImageMIMEPrefix) {
			items = append(items, components.CreateChatContentItemsImageURL(components.ChatContentImage{
				ImageURL: components.ChatContentImageImageURL{URL: url},
				Type:     components.ChatContentImageTypeImageURL,
			}))
			continue
		}
		name := attachment.Name
		items = append(items, components.CreateChatContentItemsFile(components.ChatContentFile{
			File: components.File{Filename: &name, FileData: &url},
			Type: components.ChatContentFileTypeFile,
		}))
	}
	return components.CreateChatMessagesUser(components.ChatUserMessage{
		Content: components.CreateChatUserMessageContentArrayOfChatContentItems(items),
	})
}

func structuredResponseFormat(schema *jsonschema.Schema) (components.ResponseFormat, error) {
	schemaObject, err := mapSchemaToMap(schema)
	if err != nil {
		return components.ResponseFormat{}, err
	}
	strict := true
	return components.CreateResponseFormatJSONSchema(
		components.ChatFormatJSONSchemaConfig{
			JSONSchema: components.ChatJSONSchemaConfig{
				Name:   responseSchemaName,
				Strict: optionalnullable.From(&strict),
				Schema: schemaObject,
			},
			Type: components.ChatFormatJSONSchemaConfigTypeJSONSchema,
		},
	), nil
}

func mapSchemaToMap(schema *jsonschema.Schema) (map[string]any, error) {
	if schema == nil {
		return nil, fmt.Errorf("response schema is required")
	}
	schemaBytes, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("encode response schema: %w", err)
	}
	var schemaObject map[string]any
	if err := json.Unmarshal(schemaBytes, &schemaObject); err != nil {
		return nil, fmt.Errorf("decode response schema: %w", err)
	}
	return schemaObject, nil
}

func chatMessage(role llm.Role, content string) components.ChatMessages {
	switch role {
	case llm.RoleSystem, llm.RoleTool:
		return systemMessage(content)
	case llm.RoleAssistant:
		assistantContent := components.CreateChatAssistantMessageContentStr(content)
		return components.CreateChatMessagesAssistant(components.ChatAssistantMessage{
			Content: optionalnullable.From(&assistantContent),
		})
	case llm.RoleUser:
		return userMessage(content)
	default:
		return userMessage(content)
	}
}

func systemMessage(content string) components.ChatMessages {
	return components.CreateChatMessagesSystem(components.ChatSystemMessage{
		Content: components.CreateChatSystemMessageContentStr(content),
	})
}

func userMessage(content string) components.ChatMessages {
	return components.CreateChatMessagesUser(components.ChatUserMessage{
		Content: components.CreateChatUserMessageContentStr(content),
	})
}

func assistantContent(message components.ChatAssistantMessage) (string, error) {
	contentRef, ok := message.Content.Get()
	if !ok || contentRef == nil {
		return "", nil
	}
	if contentRef.Str != nil {
		return *contentRef.Str, nil
	}
	if contentRef.ArrayOfChatContentItems != nil {
		bytes, err := json.Marshal(contentRef.ArrayOfChatContentItems)
		if err != nil {
			return "", fmt.Errorf("encode openrouter assistant content: %w", err)
		}
		return string(bytes), nil
	}
	return "", nil
}
