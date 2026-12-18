package llm

// PromptRequest is the shared input for prompt-level LLM calls.
type PromptRequest struct {
	// Source identifies the component making the request for observability.
	Source       string
	SystemPrompt string
	Instructions string
	Prompt       string
	History      []Message
	Resource     string
}
