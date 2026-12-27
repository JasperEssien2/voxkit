package openrouter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/JasperEssien2/voxkit/llm"
)

func TestWebSearchOnlyWhenAsked(t *testing.T) {
	model := &Model{config: Config{Model: "m", WebSearchEngine: "native"}}
	for _, search := range []bool{true, false} {
		body, err := json.Marshal(model.chatRequest(llm.PromptRequest{Prompt: "p", WebSearch: search}, nil))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`"openrouter:web_search"`, `"engine":"native"`, `"max_total_results":15`} {
			if strings.Contains(string(body), want) != search {
				t.Errorf("search %v: %s in %s", search, want, body)
			}
		}
	}
}
