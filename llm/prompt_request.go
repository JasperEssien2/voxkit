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
	// Attachments are sent with the prompt, as part of the user message.
	Attachments []Attachment
	// WebSearch lets the model search the web while answering, as often as it sees fit. Searches cost extra, and what
	// the model searches for leaves for the search provider.
	WebSearch bool
}
