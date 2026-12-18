// Command respond-to-speech chains the LLM and TTS layers: an OpenRouter reply
// is streamed phrase by phrase into a TTS stream, so audio for the first
// sentence is ready before the model finishes.
//
//	OPENROUTER_API_KEY=... DEEPGRAM_API_KEY=... go run ./examples/respond-to-speech "Give me a two sentence pep talk."
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/llm/openrouter"
	"github.com/JasperEssien2/voxkit/llm/respond"
	"github.com/JasperEssien2/voxkit/tts"
	deepgramtts "github.com/JasperEssien2/voxkit/tts/deepgram"
)

func main() {
	prompt := strings.Join(os.Args[1:], " ")
	if prompt == "" {
		log.Fatal("usage: respond-to-speech <prompt>")
	}
	model, err := openrouter.NewModel(openrouter.Config{
		APIKey: os.Getenv("OPENROUTER_API_KEY"), Model: envOr("OPENROUTER_MODEL", "openai/gpt-4o-mini"),
	})
	if err != nil {
		log.Fatal(err)
	}
	synthesizer := deepgramtts.NewSynthesizer(deepgramtts.Config{APIKey: os.Getenv("DEEPGRAM_API_KEY")}, nil)

	ctx := context.Background()
	requests := make(chan tts.Request, 16)
	ttsDone := make(chan error, 1)
	startedAt := time.Now()
	go func() {
		ttsDone <- synthesizer.SynthesizeStream(ctx, requests, func(chunk tts.Audio) error {
			if chunk.Finalized {
				fmt.Printf("  [audio ready +%s] %q\n", time.Since(startedAt).Round(time.Millisecond), chunk.Text)
			}
			return nil
		})
	}()

	generator := respond.New(model)
	result, err := generator.Stream(ctx, llm.PromptRequest{
		Source:       "respond-to-speech",
		SystemPrompt: "You are a warm, concise voice assistant. Reply in plain spoken sentences.",
		Prompt:       prompt,
	}, func(p respond.Phrase) error {
		fmt.Printf("[phrase %d +%s] %s\n", p.Index, time.Since(startedAt).Round(time.Millisecond), p.Text)
		requests <- tts.Request{Text: p.Text, CreatedAt: time.Now()}
		return nil
	})
	close(requests)
	if err != nil {
		log.Fatal(err)
	}
	if err := <-ttsDone; err != nil {
		log.Fatal(err)
	}
	fmt.Printf("full reply: %s\n", result.Text)
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
