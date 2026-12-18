package respond_test

import (
	"context"
	"fmt"

	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/llm/llmtest"
	"github.com/JasperEssien2/voxkit/llm/respond"
)

// Phrases are emitted as soon as each sentence completes, ready for TTS.
func ExampleGenerator_Stream() {
	model := llmtest.NewStreaming("That sounds ", "tough. What helped ", "last time?")
	generator := respond.New(model)
	result, _ := generator.Stream(context.Background(), llm.PromptRequest{Prompt: "I had a rough day."}, func(p respond.Phrase) error {
		fmt.Printf("speak %d: %s\n", p.Index, p.Text)
		return nil
	})
	fmt.Println("full:", result.Text)
	// Output:
	// speak 0: That sounds tough.
	// speak 1: What helped last time?
	// full: That sounds tough. What helped last time?
}
