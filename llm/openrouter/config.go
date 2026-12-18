package openrouter

import (
	"fmt"
	"strings"
)

const (
	defaultMaxCompletionTokens = 1024
	defaultTemperature         = 0.35
)

type Config struct {
	APIKey              string
	Model               string
	Temperature         *float64
	MaxCompletionTokens int
	RequireParameters   bool
}

func (c Config) withDefaults() Config {
	if c.MaxCompletionTokens == 0 {
		c.MaxCompletionTokens = defaultMaxCompletionTokens
	}
	if c.Temperature == nil {
		temperature := defaultTemperature
		c.Temperature = &temperature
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
	return nil
}
