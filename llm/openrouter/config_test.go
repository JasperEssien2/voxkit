package openrouter

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/llm"
)

func TestConfigTimeout(t *testing.T) {
	if got := (Config{}).withDefaults().Timeout; got != defaultTimeout {
		t.Errorf("default %s", got)
	}
	if got := (Config{Timeout: 5 * time.Minute}).withDefaults().Timeout; got != 5*time.Minute {
		t.Errorf("chosen %s", got)
	}
	if err := (Config{APIKey: "key", Model: "m", Timeout: -1}).validate(); err == nil {
		t.Error("a negative timeout was accepted")
	}
}

func TestReasoningEffortIsSentOnlyWhenSet(t *testing.T) {
	for effort, want := range map[string]bool{"": false, "low": true} {
		model, err := NewModel(Config{APIKey: "key", Model: "m", ReasoningEffort: effort})
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(model.chatRequest(llm.PromptRequest{Prompt: "go"}, nil))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(body), `"reasoning":{"effort":"low"}`); got != want {
			t.Errorf("effort %q: %s", effort, body)
		}
	}
	if _, err := NewModel(Config{APIKey: "key", Model: "m", ReasoningEffort: "lots"}); err == nil {
		t.Error("an unknown effort was accepted")
	}
}

func TestNoTemperatureLeavesItOut(t *testing.T) {
	temperature := 0.7
	config := Config{APIKey: "key", Model: "a/b", Temperature: &temperature, NoTemperature: true}.withDefaults()
	request := (&Model{config: config}).chatRequest(llm.PromptRequest{Prompt: "hi"}, nil)
	if _, sent := request.Temperature.Get(); sent {
		t.Error("a temperature was sent")
	}
}
