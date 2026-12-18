package stt

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

func TestChunkDerivesTiming(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	frames := []audio.Frame{
		{Sequence: 1, CapturedAt: start, Duration: 100 * time.Millisecond},
		{Sequence: 2, CapturedAt: start.Add(100 * time.Millisecond), Duration: 100 * time.Millisecond},
	}
	speech := Chunk("turn-1", frames...)
	if speech.ID != "turn-1" || speech.Type != SpeechTypeChunk || len(speech.Frames) != 2 {
		t.Fatalf("unexpected chunk %+v", speech)
	}
	if !speech.StartedAt.Equal(start) || !speech.EndedAt.Equal(start.Add(200*time.Millisecond)) || speech.Duration != 200*time.Millisecond {
		t.Fatalf("unexpected chunk timing %+v", speech)
	}
}

func TestChunkWithoutTimestamps(t *testing.T) {
	speech := Chunk("turn-1", audio.Frame{Duration: 50 * time.Millisecond})
	if !speech.StartedAt.IsZero() || !speech.EndedAt.IsZero() || speech.Duration != 50*time.Millisecond {
		t.Fatalf("unexpected untimed chunk %+v", speech)
	}
}

func TestFinalizeTurn(t *testing.T) {
	speech := FinalizeTurn("turn-1")
	if speech.ID != "turn-1" || speech.Type != SpeechTypeFinalizeTurn || speech.Frames != nil {
		t.Fatalf("unexpected finalize item %+v", speech)
	}
}

func TestEventID(t *testing.T) {
	events := []Event{
		TranscribedInterim{ID: "a"},
		TranscribedSuccess{ID: "a"},
		TranscribedError{ID: "a"},
		TranscribedFinalized{ID: "a"},
	}
	for _, event := range events {
		if EventID(event) != "a" {
			t.Fatalf("EventID(%T) = %q", event, EventID(event))
		}
	}
	if EventID(nil) != "" {
		t.Fatal("EventID(nil) should be empty")
	}
}

func TestEventJSONUsesWireNames(t *testing.T) {
	payload, err := json.Marshal(TranscribedFinalized{
		ID: "turn-1", Type: EventTypeTranscribedFinalized,
		CompleteTranscript: Transcript{Text: "hello", Confidence: 0.9},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"type":"transcribed_finalized"`, `"completeTranscript":{"text":"hello","confidence":0.9`} {
		if !strings.Contains(string(payload), want) {
			t.Fatalf("expected %s in %s", want, payload)
		}
	}
}

func TestTranscriberFunc(t *testing.T) {
	called := false
	var transcriber Transcriber = TranscriberFunc(func(context.Context, <-chan Speech, func(Event) error) error {
		called = true
		return nil
	})
	if err := transcriber.TranscriptionStream(context.Background(), make(chan Speech), func(Event) error { return nil }); err != nil || !called {
		t.Fatalf("TranscriberFunc did not delegate: called=%v err=%v", called, err)
	}
}

func TestValidateStreamArgs(t *testing.T) {
	speech := make(chan Speech)
	emit := func(Event) error { return nil }
	//nolint:staticcheck // A nil context is exactly what this test checks.
	if ValidateStreamArgs(nil, speech, emit) == nil {
		t.Fatal("expected nil context to be rejected")
	}
	if ValidateStreamArgs(context.Background(), nil, emit) == nil {
		t.Fatal("expected nil stream to be rejected")
	}
	if ValidateStreamArgs(context.Background(), speech, nil) == nil {
		t.Fatal("expected nil emitter to be rejected")
	}
	if err := ValidateStreamArgs(context.Background(), speech, emit); err != nil {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestValidatePCMChunk(t *testing.T) {
	valid := Chunk("turn", audio.Frame{Data: []byte{1, 2}, SampleRate: 16000, Channels: 1})
	tests := []struct {
		name    string
		speech  Speech
		whole   bool
		wantErr string
	}{
		{name: "valid", speech: valid, whole: true},
		{name: "missing id", speech: Chunk(" ", audio.Frame{Data: []byte{1, 2}}), wantErr: "id is required"},
		{name: "no frames", speech: Chunk("turn"), wantErr: "no frames"},
		{name: "no data", speech: Chunk("turn", audio.Frame{}), wantErr: "no data"},
		{name: "rate mismatch", speech: Chunk("turn", audio.Frame{Data: []byte{1, 2}, SampleRate: 8000}), wantErr: "sample rate 8000"},
		{name: "channel mismatch", speech: Chunk("turn", audio.Frame{Data: []byte{1, 2}, Channels: 2}), wantErr: "channel count 2"},
		{name: "odd bytes rejected", speech: Chunk("turn", audio.Frame{Data: []byte{1}}), whole: true, wantErr: "incomplete 16-bit"},
		{name: "odd bytes allowed", speech: Chunk("turn", audio.Frame{Data: []byte{1}}), whole: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidatePCMChunk(test.speech, 16000, 1, test.whole)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("expected error containing %q, got %v", test.wantErr, err)
			}
		})
	}
}
