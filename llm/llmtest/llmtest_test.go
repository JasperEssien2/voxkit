package llmtest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/JasperEssien2/voxkit/llm"
)

func TestNewStreamingFollowsStreamProtocol(t *testing.T) {
	model := NewStreaming("a", "b")
	var types []llm.StreamEventType
	var done *llm.StreamDoneEvent
	err := model.Stream(context.Background(), llm.PromptRequest{Prompt: "p"}, func(event llm.StreamEvent) error {
		types = append(types, event.Type)
		if event.Done != nil {
			done = event.Done
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []llm.StreamEventType{llm.StreamEventTypeInProgress, llm.StreamEventTypeChunk, llm.StreamEventTypeChunk, llm.StreamEventTypeDone}
	if len(types) != len(want) {
		t.Fatalf("unexpected event types %v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("unexpected event types %v", types)
		}
	}
	if done == nil || done.Content != "ab" || done.Chunks != 2 {
		t.Fatalf("unexpected done event %+v", done)
	}
	text, err := model.Prompt(context.Background(), llm.PromptRequest{Prompt: "q"})
	if err != nil || text != "ab" {
		t.Fatalf("unexpected prompt result %q / %v", text, err)
	}
	if requests := model.Requests(); len(requests) != 2 || requests[0].Prompt != "p" || model.LastRequest().Prompt != "q" {
		t.Fatalf("requests were not recorded: %+v", requests)
	}
}

func TestUnscriptedMethodsFail(t *testing.T) {
	model := &Model{}
	if _, err := model.Prompt(context.Background(), llm.PromptRequest{}); err == nil {
		t.Fatal("expected unscripted Prompt to fail")
	}
	if _, err := model.PromptStructured(context.Background(), llm.PromptRequest{}, nil); err == nil {
		t.Fatal("expected unscripted PromptStructured to fail")
	}
	if err := model.Stream(context.Background(), llm.PromptRequest{}, func(llm.StreamEvent) error { return nil }); err == nil {
		t.Fatal("expected unscripted Stream to fail")
	}
	if (&Model{}).LastRequest().Prompt != "" {
		t.Fatal("LastRequest without requests should be empty")
	}
}

func TestNewStructured(t *testing.T) {
	raw, err := NewStructured(json.RawMessage(`{"ok":true}`)).PromptStructured(context.Background(), llm.PromptRequest{}, nil)
	if err != nil || string(raw) != `{"ok":true}` {
		t.Fatalf("unexpected structured result %s / %v", raw, err)
	}
}

func TestStreamFailureEmitsErrorEvent(t *testing.T) {
	failure := errors.New("boom")
	var sawError bool
	err := StreamFailure(failure, "x")(context.Background(), llm.PromptRequest{}, func(event llm.StreamEvent) error {
		sawError = sawError || event.Type == llm.StreamEventTypeError
		return nil
	})
	if !errors.Is(err, failure) || !sawError {
		t.Fatalf("expected an error event and returned error, got %v / %v", sawError, err)
	}
}

func TestStreamDeltasHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := StreamDeltas("a")(ctx, llm.PromptRequest{}, func(llm.StreamEvent) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
