package llm

// Message is one prior message supplied to prompt-level LLM calls.
type Message struct {
	Role    Role
	Content string
}

// Role identifies the speaker or channel for a prompt message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)
