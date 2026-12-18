package ttstest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/tts"
)

func TestSynthesizeStreamChunksAndFinalizes(t *testing.T) {
	synth := &Synthesizer{AudioFor: func(string) []byte { return make([]byte, 10) }, ChunkBytes: 4}
	requests := make(chan tts.Request, 1)
	requests <- tts.Request{Text: "hi"}
	close(requests)
	var chunks []tts.Audio
	if err := synth.SynthesizeStream(context.Background(), requests, func(a tts.Audio) error {
		chunks = append(chunks, a)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 4 {
		t.Fatalf("expected 3 chunks and a finalized marker, got %+v", chunks)
	}
	if len(chunks[0].Data) != 4 || len(chunks[2].Data) != 2 || chunks[2].Sequence != 3 {
		t.Fatalf("unexpected chunking %+v", chunks)
	}
	if last := chunks[3]; !last.Finalized || last.Cleared || last.Sequence != 3 || last.Text != "hi" {
		t.Fatalf("unexpected finalized marker %+v", last)
	}
	if got := synth.Requests(); len(got) != 1 || got[0] != "hi" {
		t.Fatalf("unexpected recorded requests %v", got)
	}
}

func TestSynthesizeStreamClearMidRequest(t *testing.T) {
	synth := &Synthesizer{AudioFor: func(string) []byte { return make([]byte, 100) }, ChunkBytes: 10, ChunkDelay: 20 * time.Millisecond}
	clear := make(chan struct{})
	requests := make(chan tts.Request, 1)
	requests <- tts.Request{Text: "long", Clear: clear}
	close(requests)
	var chunks []tts.Audio
	err := synth.SynthesizeStream(context.Background(), requests, func(a tts.Audio) error {
		chunks = append(chunks, a)
		if len(chunks) == 1 {
			close(clear)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	last := chunks[len(chunks)-1]
	if !last.Finalized || !last.Cleared || len(chunks) != 2 {
		t.Fatalf("expected one chunk then a cleared marker, got %+v", chunks)
	}
}

func TestSynthesizeStreamPreClearedRequest(t *testing.T) {
	clear := make(chan struct{})
	close(clear)
	requests := make(chan tts.Request, 1)
	requests <- tts.Request{Text: "skip", Clear: clear}
	close(requests)
	var chunks []tts.Audio
	_ = (&Synthesizer{}).SynthesizeStream(context.Background(), requests, func(a tts.Audio) error {
		chunks = append(chunks, a)
		return nil
	})
	if len(chunks) != 1 || !chunks[0].Cleared {
		t.Fatalf("a pre-cleared request should only emit a cleared marker, got %+v", chunks)
	}
}

func TestSynthesizeDefaultsAndErrors(t *testing.T) {
	synth := &Synthesizer{}
	data, err := synth.Synthesize(context.Background(), "abc")
	if err != nil || len(data) != 3*320 {
		t.Fatalf("expected 10ms of 16 kHz silence per character, got %d bytes / %v", len(data), err)
	}
	if _, err := synth.Synthesize(context.Background(), "  "); err == nil {
		t.Fatal("expected empty text to be rejected")
	}
	failure := tts.MarkRetryable(errors.New("down"))
	failing := &Synthesizer{Err: failure}
	if _, err := failing.Synthesize(context.Background(), "x"); !errors.Is(err, failure) {
		t.Fatalf("expected scripted error, got %v", err)
	}
	requests := make(chan tts.Request, 1)
	requests <- tts.Request{Text: "x"}
	if err := failing.SynthesizeStream(context.Background(), requests, func(tts.Audio) error { return nil }); !tts.IsRetryable(err) {
		t.Fatalf("expected the scripted retryable error, got %v", err)
	}
}

func TestSynthesizeStreamCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := (&Synthesizer{}).SynthesizeStream(ctx, make(chan tts.Request), func(tts.Audio) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
