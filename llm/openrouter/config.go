package openrouter

import (
	"fmt"
	"strings"
	"time"

	"github.com/OpenRouterTeam/go-sdk/models/components"
)

const (
	defaultMaxCompletionTokens = 1024
	defaultTemperature         = 0.35
	defaultTimeout             = 60 * time.Second
)

type Config struct {
	APIKey      string
	Model       string
	Temperature *float64
	// NoTemperature sends no temperature at all, not even the default. Newer Claude and GPT models take none, and with
	// RequireParameters a structured request that has one finds no provider.
	NoTemperature       bool
	MaxCompletionTokens int
	RequireParameters   bool
	// WebSearchEngine searches for requests that ask for web search: "auto" (the default), "native" for the model
	// provider's own search (Google Search on Gemini models), "exa", "parallel", "perplexity" or "firecrawl".
	WebSearchEngine string
	// Timeout bounds one request, from sending it to the last byte of the reply. It is 60 seconds when zero, which is
	// too short for a reply of several thousand words. A context can end a request sooner, but not extend it.
	Timeout time.Duration
	// ReasoningEffort limits how much a reasoning model thinks before it answers: "none", "minimal", "low", "medium",
	// "high", "xhigh" or "max". Empty leaves it to the model. Thinking counts towards MaxCompletionTokens.
	ReasoningEffort string
}

func (c Config) withDefaults() Config {
	if c.MaxCompletionTokens == 0 {
		c.MaxCompletionTokens = defaultMaxCompletionTokens
	}
	if c.NoTemperature {
		c.Temperature = nil
	} else if c.Temperature == nil {
		temperature := defaultTemperature
		c.Temperature = &temperature
	}
	if c.Timeout == 0 {
		c.Timeout = defaultTimeout
	}
	return c
}

func (c Config) validate() error {
	if strings.TrimSpace(c.APIKey) == "" {
		return fmt.Errorf("OPENROUTER_API_KEY is required")
	}
	if strings.TrimSpace(c.Model) == "" {
		return fmt.Errorf("OPENROUTER_MODEL is required")
	}
	if c.MaxCompletionTokens < 0 {
		return fmt.Errorf("openrouter max completion tokens cannot be negative")
	}
	if c.Timeout < 0 {
		return fmt.Errorf("openrouter timeout cannot be negative")
	}
	switch components.ChatRequestEffort(c.ReasoningEffort) {
	case "", components.ChatRequestEffortNone, components.ChatRequestEffortMinimal, components.ChatRequestEffortLow,
		components.ChatRequestEffortMedium, components.ChatRequestEffortHigh, components.ChatRequestEffortXhigh,
		components.ChatRequestEffortMax:
	default:
		return fmt.Errorf("openrouter reasoning effort %q is unknown", c.ReasoningEffort)
	}
	return nil
}
