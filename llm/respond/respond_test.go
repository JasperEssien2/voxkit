package respond

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/llm/llmtest"
)

func collect(t *testing.T, generator *Generator, request llm.PromptRequest) ([]Phrase, Result, error) {
	t.Helper()
	var phrases []Phrase
	result, err := generator.Stream(context.Background(), request, func(p Phrase) error {
		phrases = append(phrases, p)
		return nil
	})
	return phrases, result, err
}

func texts(phrases []Phrase) []string {
	out := make([]string, len(phrases))
	for i, p := range phrases {
		out[i] = p.Text
	}
	return out
}

func TestStreamEmitsPhrasesAsSentencesComplete(t *testing.T) {
	model := llmtest.NewStreaming("I hear ", "you. What ", "happened ", "next?")
	var order []string
	result, err := New(model).Stream(context.Background(), llm.PromptRequest{Prompt: "go"}, func(p Phrase) error {
		order = append(order, p.Text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"I hear you.", "What happened next?"}) {
		t.Fatalf("unexpected phrases %#v", order)
	}
	if result.Text != "I hear you. What happened next?" || result.Phrases != 2 || result.Silent {
		t.Fatalf("unexpected result %+v", result)
	}
	if model.LastRequest().Prompt != "go" {
		t.Fatal("the request must be forwarded to the model unchanged")
	}
}

func TestStreamIndexesPhrases(t *testing.T) {
	phrases, _, err := collect(t, New(llmtest.NewStreaming("One. Two. Three.")), llm.PromptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range phrases {
		if p.Index != i {
			t.Fatalf("phrase %d has index %d", i, p.Index)
		}
	}
	if len(phrases) != 3 {
		t.Fatalf("expected 3 phrases, got %#v", phrases)
	}
}

func TestStreamHandlesDoneWithoutChunks(t *testing.T) {
	model := &llmtest.Model{StreamFunc: func(_ context.Context, _ llm.PromptRequest, emit func(llm.StreamEvent) error) error {
		return emit(llm.NewStreamDoneEvent("Whole reply. In one go.", 0))
	}}
	phrases, result, err := collect(t, New(model), llm.PromptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(texts(phrases), []string{"Whole reply.", "In one go."}) || result.Text != "Whole reply. In one go." {
		t.Fatalf("unexpected phrases %#v / result %+v", phrases, result)
	}
}

func TestStreamFlushesUnpunctuatedTail(t *testing.T) {
	phrases, result, err := collect(t, New(llmtest.NewStreaming("Sure. Tell me more")), llm.PromptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(texts(phrases), []string{"Sure.", "Tell me more"}) || result.Text != "Sure. Tell me more" {
		t.Fatalf("unexpected phrases %#v / result %+v", phrases, result)
	}
}

func TestStreamSilenceMarker(t *testing.T) {
	model := llmtest.NewStreaming("[[SIL", "ENCE]]")
	phrases, result, err := collect(t, New(model, WithSilenceMarker(" [[silence]] ")), llm.PromptRequest{})
	if err != nil {
		t.Fatalf("silence is a valid reply, got %v", err)
	}
	if len(phrases) != 0 || !result.Silent || result.Text != "" {
		t.Fatalf("silence must emit nothing, got %#v / %+v", phrases, result)
	}

	// Without the option the marker is ordinary text.
	phrases, result, err = collect(t, New(llmtest.NewStreaming("[[SILENCE]]")), llm.PromptRequest{})
	if err != nil || result.Silent || len(phrases) != 1 {
		t.Fatalf("marker should be spoken when silence is not configured: %#v / %+v / %v", phrases, result, err)
	}
}

func TestStreamEmptyReplyIsAnError(t *testing.T) {
	_, _, err := collect(t, New(llmtest.NewStreaming()), llm.PromptRequest{})
	if !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("expected ErrEmptyResponse, got %v", err)
	}
}

func TestStreamFailureReturnsPartialText(t *testing.T) {
	streamErr := errors.New("connection reset")
	model := &llmtest.Model{StreamFunc: llmtest.StreamFailure(streamErr, "Partial answer. And then")}
	phrases, result, err := collect(t, New(model), llm.PromptRequest{})
	if !errors.Is(err, streamErr) {
		t.Fatalf("expected stream error, got %v", err)
	}
	if result.Text != "Partial answer. And then" || !reflect.DeepEqual(texts(phrases), []string{"Partial answer."}) {
		t.Fatalf("expected accumulated text on failure, got %#v / %+v", phrases, result)
	}
}

func TestStreamErrorEventWithoutReturnedErrorFails(t *testing.T) {
	model := &llmtest.Model{StreamFunc: func(_ context.Context, _ llm.PromptRequest, emit func(llm.StreamEvent) error) error {
		_ = emit(llm.NewStreamChunkEvent(1, "Hi.", "Hi."))
		return emit(llm.NewStreamErrorEvent(errors.New("upstream failure")))
	}}
	_, result, err := collect(t, New(model), llm.PromptRequest{})
	if err == nil || !strings.Contains(err.Error(), "upstream failure") || result.Text != "Hi." {
		t.Fatalf("expected the error event to fail the reply, got %v / %+v", err, result)
	}
}

func TestStreamEmitErrorAbortsModelStream(t *testing.T) {
	emitErr := errors.New("tts queue closed")
	model := llmtest.NewStreaming("One. ", "Two. ", "Three.")
	calls := 0
	_, err := New(model).Stream(context.Background(), llm.PromptRequest{}, func(Phrase) error {
		calls++
		return emitErr
	})
	if !errors.Is(err, emitErr) || calls != 1 {
		t.Fatalf("expected the first emit error to abort, got %v after %d calls", err, calls)
	}
}

func TestStreamRejectsMalformedEvents(t *testing.T) {
	for name, event := range map[string]llm.StreamEvent{
		"chunk": {Type: llm.StreamEventTypeChunk},
		"done":  {Type: llm.StreamEventTypeDone},
	} {
		t.Run(name, func(t *testing.T) {
			model := &llmtest.Model{StreamFunc: func(_ context.Context, _ llm.PromptRequest, emit func(llm.StreamEvent) error) error {
				return emit(event)
			}}
			if _, _, err := collect(t, New(model), llm.PromptRequest{}); err == nil {
				t.Fatal("expected a malformed event to fail")
			}
		})
	}
}

func TestPhrasePolicyOption(t *testing.T) {
	model := llmtest.NewStreaming("Okay then, let us begin")
	phrases, _, err := collect(t, New(model, WithPhrasePolicy(5, 0)), llm.PromptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(texts(phrases), []string{"Okay then,", "let us begin"}) {
		t.Fatalf("expected an early clause split, got %#v", texts(phrases))
	}
}

func TestGenerate(t *testing.T) {
	result, err := New(llmtest.NewStreaming("Done.")).Generate(context.Background(), llm.PromptRequest{})
	if err != nil || result.Text != "Done." || result.Phrases != 1 {
		t.Fatalf("unexpected generate result %+v / %v", result, err)
	}
}

func TestValidation(t *testing.T) {
	if _, err := New(nil).Generate(context.Background(), llm.PromptRequest{}); err == nil {
		t.Fatal("expected a nil model to be rejected")
	}
	var nilGenerator *Generator
	if _, err := nilGenerator.Generate(context.Background(), llm.PromptRequest{}); err == nil {
		t.Fatal("expected a nil generator to be rejected")
	}
	if _, err := New(llmtest.NewStreaming("x")).Stream(context.Background(), llm.PromptRequest{}, nil); err == nil {
		t.Fatal("expected a nil emitter to be rejected")
	}
}
