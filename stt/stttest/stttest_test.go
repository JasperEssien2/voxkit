package stttest

import (
	"context"
	"errors"
	"testing"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/stt"
)

func runStream(t *testing.T, transcriber *Transcriber, items ...stt.Speech) ([]stt.Event, error) {
	t.Helper()
	speechCh := make(chan stt.Speech, len(items))
	for _, item := range items {
		speechCh <- item
	}
	close(speechCh)
	var events []stt.Event
	err := transcriber.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		return nil
	})
	return events, err
}

func TestTranscriberFinalizesTurns(t *testing.T) {
	transcriber := &Transcriber{
		EmitInterims: true,
		Transcribe: func(turnID string, data []byte) (string, error) {
			return turnID + ":" + string(data), nil
		},
	}
	events, err := runStream(t, transcriber,
		stt.Chunk("t1", audio.Frame{Data: []byte("ab")}),
		stt.Chunk("t1", audio.Frame{Data: []byte("cd")}),
		stt.FinalizeTurn("t1"),
		stt.FinalizeTurn("empty"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 6 {
		t.Fatalf("expected 2 interims, success, finalized and an empty finalized; got %#v", events)
	}
	if _, ok := events[0].(stt.TranscribedInterim); !ok {
		t.Fatalf("expected an interim first, got %T", events[0])
	}
	if success, ok := events[2].(stt.TranscribedSuccess); !ok || success.Transcript.Text != "t1:abcd" {
		t.Fatalf("unexpected success %#v", events[2])
	}
	if final, ok := events[3].(stt.TranscribedFinalized); !ok || final.CompleteTranscript.Text != "t1:abcd" {
		t.Fatalf("unexpected finalized %#v", events[3])
	}
	turns := transcriber.Turns()
	if len(turns) != 2 || turns[0].Chunks != 2 || string(turns[0].Audio) != "abcd" || turns[1].ID != "empty" {
		t.Fatalf("unexpected recorded turns %+v", turns)
	}
}

func TestTranscriberReportsTranscribeErrorsPerTurn(t *testing.T) {
	transcriber := &Transcriber{Transcribe: func(string, []byte) (string, error) { return "", errors.New("bad audio") }}
	events, err := runStream(t, transcriber, stt.Chunk("t1", audio.Frame{Data: []byte("ab")}), stt.FinalizeTurn("t1"))
	if err != nil {
		t.Fatal(err)
	}
	if failure, ok := events[0].(stt.TranscribedError); !ok || failure.FailureMessage != "bad audio" {
		t.Fatalf("expected a turn error, got %#v", events)
	}
}

func TestTranscriberProtocolErrors(t *testing.T) {
	if _, err := runStream(t, Fixed("x"), stt.Chunk("t1", audio.Frame{Data: []byte("ab")})); err == nil {
		t.Fatal("closing with an unfinalized turn should fail")
	}
	if _, err := runStream(t, Fixed("x"), stt.Chunk("t1", audio.Frame{}), stt.Chunk("t2", audio.Frame{})); err == nil {
		t.Fatal("interleaving turns should fail")
	}
	if _, err := runStream(t, Fixed("x"), stt.Chunk("t1", audio.Frame{}), stt.FinalizeTurn("t2")); err == nil {
		t.Fatal("finalizing the wrong turn should fail")
	}
	if _, err := runStream(t, Fixed("x"), stt.Speech{ID: "t1", Type: 99}); err == nil {
		t.Fatal("unknown speech types should fail")
	}
}

func TestTranscriberHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Fixed("x").TranscriptionStream(ctx, make(chan stt.Speech), func(stt.Event) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestRecognizeIsAOneShotCall(t *testing.T) {
	transcriber := Fixed("hello world")
	transcript, err := transcriber.Recognize(context.Background(), make([]byte, 320))
	if err != nil || transcript.Text != "hello world" {
		t.Fatalf("unexpected result %+v, %v", transcript, err)
	}
	if turns := transcriber.Turns(); len(turns) != 1 || len(turns[0].Audio) != 320 {
		t.Fatalf("expected the clip to be recorded, got %+v", turns)
	}
	if _, err := transcriber.Recognize(context.Background(), nil); err == nil {
		t.Fatal("expected an error for empty audio")
	}
}
