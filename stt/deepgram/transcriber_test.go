package deepgram

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/listen/v1/websocket/interfaces"
	clientinterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/stt"
)

type fakeLiveTranscriptionClient struct {
	connected bool
	writes    [][]byte
	write     func([]byte) error
	finalize  func() error
	finalizes int
	stopped   bool
}

func (c *fakeLiveTranscriptionClient) Connect() bool { return c.connected }
func (c *fakeLiveTranscriptionClient) Write(data []byte) (int, error) {
	c.writes = append(c.writes, append([]byte(nil), data...))
	if c.write != nil {
		if err := c.write(data); err != nil {
			return 0, err
		}
	}
	return len(data), nil
}
func (c *fakeLiveTranscriptionClient) Finalize() error {
	c.finalizes++
	if c.finalize != nil {
		return c.finalize()
	}
	return nil
}
func (c *fakeLiveTranscriptionClient) Stop() { c.stopped = true }

func TestTranscriberTranscribesAndCorrelatesSpeech(t *testing.T) {
	client := &fakeLiveTranscriptionClient{connected: true}
	var handler msginterfaces.LiveMessageChan
	service := NewTranscriber(Config{APIKey: "test-key"}, nil)
	service.newClient = func(
		_ context.Context,
		clientOptions *clientinterfaces.ClientOptions,
		options *clientinterfaces.LiveTranscriptionOptions,
		messages msginterfaces.LiveMessageChan,
	) (liveTranscriptionClient, error) {
		if clientOptions.APIKey != "test-key" {
			t.Fatalf("unexpected api key %q", clientOptions.APIKey)
		}
		if clientOptions.Host != "api.deepgram.com" {
			t.Fatalf("unexpected host %q", clientOptions.Host)
		}
		if options.Model != "nova-3" || options.SampleRate != 16000 || options.Channels != 1 {
			t.Fatalf("unexpected transcription options: %+v", options)
		}
		if !options.InterimResults {
			t.Fatal("expected interim results to be enabled")
		}
		if options.Endpointing != "false" {
			t.Fatalf("expected endpointing to be disabled, got %q", options.Endpointing)
		}
		handler = messages
		return client, nil
	}
	client.finalize = func() error {
		messageChan := *handler.GetMessage()[0]
		messageChan <- &msginterfaces.MessageResponse{
			Channel: msginterfaces.Channel{Alternatives: []msginterfaces.Alternative{{
				Transcript: "interim text", Confidence: 0.52,
			}}},
		}
		messageChan <- &msginterfaces.MessageResponse{
			IsFinal: true,
			Channel: msginterfaces.Channel{Alternatives: []msginterfaces.Alternative{{
				Transcript: "chunk final only", Confidence: 0.91,
			}}},
		}
		messageChan <- &msginterfaces.MessageResponse{
			IsFinal:      true,
			FromFinalize: true,
			Channel: msginterfaces.Channel{Alternatives: []msginterfaces.Alternative{{
				Transcript: " hello venta ", Confidence: 0.87,
			}}},
		}
		return nil
	}

	startedAt := time.Now().UTC()
	speechCh := make(chan stt.Speech, 3)
	speechCh <- stt.Speech{
		ID:        "speech-1",
		StartedAt: startedAt,
		EndedAt:   startedAt.Add(500 * time.Millisecond),
		Frames:    []audio.Frame{{Data: []byte("abc"), SampleRate: 16000, Channels: 1}},
	}
	speechCh <- stt.Speech{
		ID:        "speech-1",
		StartedAt: startedAt.Add(500 * time.Millisecond),
		EndedAt:   startedAt.Add(time.Second),
		Frames:    []audio.Frame{{Data: []byte("def"), SampleRate: 16000, Channels: 1}},
	}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	var events []stt.Event
	if err := service.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("transcription stream: %v", err)
	}

	if !client.stopped {
		t.Fatal("expected client to be stopped")
	}
	if len(client.writes) != 2 || string(client.writes[0]) != "abc" || string(client.writes[1]) != "def" {
		t.Fatalf("unexpected audio writes: %q", client.writes)
	}
	if client.finalizes != 1 {
		t.Fatalf("expected one Deepgram finalize for two audio chunks, got %d", client.finalizes)
	}
	if len(events) != 4 {
		t.Fatalf("expected one interim, two final transcript events, and one finalized event, got %#v", events)
	}
	interim, ok := events[0].(stt.TranscribedInterim)
	if !ok || interim.ID != "speech-1" || interim.Transcript.Text != "interim text" {
		t.Fatalf("unexpected interim event: %#v", events[0])
	}
	first, ok := events[1].(stt.TranscribedSuccess)
	if !ok || first.ID != "speech-1" || first.Transcript.Text != "chunk final only" || first.Transcript.Confidence != 0.91 {
		t.Fatalf("unexpected first event: %#v", events[1])
	}
	second, ok := events[2].(stt.TranscribedSuccess)
	if !ok || second.ID != "speech-1" || second.Transcript.Text != "hello venta" || second.Transcript.Confidence != 0.87 {
		t.Fatalf("unexpected second event: %#v", events[2])
	}
	if !second.Transcript.StartedAt.Equal(startedAt) {
		t.Fatal("expected transcript timing from speech audio")
	}
	finalized, ok := events[3].(stt.TranscribedFinalized)
	if !ok || finalized.ID != "speech-1" || finalized.CompleteTranscript.Text != "chunk final only hello venta" {
		t.Fatalf("unexpected finalized event: %#v", events[3])
	}
	if finalized.CompleteTranscript.Confidence != 0.89 {
		t.Fatalf("expected aggregate confidence 0.89, got %f", finalized.CompleteTranscript.Confidence)
	}
}

func TestTranscriberEmitsStreamingInterimBeforeFinalize(t *testing.T) {
	client := &fakeLiveTranscriptionClient{connected: true}
	var handler msginterfaces.LiveMessageChan
	service := NewTranscriber(Config{APIKey: "test-key"}, nil)
	service.newClient = func(_ context.Context, _ *clientinterfaces.ClientOptions, _ *clientinterfaces.LiveTranscriptionOptions, messages msginterfaces.LiveMessageChan) (liveTranscriptionClient, error) {
		handler = messages
		return client, nil
	}
	// Deepgram streams an interim result while audio is still flowing, before any
	// finalize is requested.
	client.write = func([]byte) error {
		*handler.GetMessage()[0] <- &msginterfaces.MessageResponse{
			Channel: msginterfaces.Channel{Alternatives: []msginterfaces.Alternative{{
				Transcript: "streaming interim", Confidence: 0.4,
			}}},
		}
		return nil
	}

	speechCh := make(chan stt.Speech)
	interimSeen := make(chan struct{})
	go func() {
		speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abc"), SampleRate: 16000, Channels: 1}}}
		select {
		case <-interimSeen:
		case <-time.After(time.Second):
		}
		close(speechCh)
	}()

	var events []stt.Event
	err := service.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		if _, ok := event.(stt.TranscribedInterim); ok {
			close(interimSeen)
		}
		return nil
	})
	// The turn was never finalized, so the stream reports the pending speech.
	if err == nil || !strings.Contains(err.Error(), "unfinalized") {
		t.Fatalf("expected unfinalized-speech error, got %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected exactly one streaming interim event before finalize, got %#v", events)
	}
	interim, ok := events[0].(stt.TranscribedInterim)
	if !ok || interim.ID != "speech-1" || interim.Transcript.Text != "streaming interim" {
		t.Fatalf("unexpected event: %#v", events[0])
	}
}

func TestTranscriberEmitsCorrelatedInvalidAudioErrorAndContinues(t *testing.T) {
	client := &fakeLiveTranscriptionClient{connected: true}
	service := NewTranscriber(Config{APIKey: "test-key"}, nil)
	service.newClient = func(context.Context, *clientinterfaces.ClientOptions, *clientinterfaces.LiveTranscriptionOptions, msginterfaces.LiveMessageChan) (liveTranscriptionClient, error) {
		return client, nil
	}

	speechCh := make(chan stt.Speech, 2)
	speechCh <- stt.Speech{ID: "bad-audio", Frames: []audio.Frame{{SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "bad-audio", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	var events []stt.Event
	if err := service.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("transcription stream: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one error event, got %#v", events)
	}
	failure, ok := events[0].(stt.TranscribedError)
	if !ok || failure.ID != "bad-audio" || !strings.Contains(failure.FailureMessage, "no data") {
		t.Fatalf("unexpected error event: %#v", events[0])
	}
	if len(client.writes) != 0 {
		t.Fatal("invalid audio must not be written")
	}
}

func TestTranscriberReturnsEmitterFailure(t *testing.T) {
	client := &fakeLiveTranscriptionClient{connected: true}
	var handler msginterfaces.LiveMessageChan
	service := NewTranscriber(Config{APIKey: "test-key"}, nil)
	service.newClient = func(_ context.Context, _ *clientinterfaces.ClientOptions, _ *clientinterfaces.LiveTranscriptionOptions, messages msginterfaces.LiveMessageChan) (liveTranscriptionClient, error) {
		handler = messages
		return client, nil
	}
	client.finalize = func() error {
		*handler.GetMessage()[0] <- &msginterfaces.MessageResponse{
			IsFinal: true, FromFinalize: true,
			Channel: msginterfaces.Channel{Alternatives: []msginterfaces.Alternative{{Transcript: "hello"}}},
		}
		return nil
	}

	speechCh := make(chan stt.Speech, 2)
	speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte{1}, SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)
	want := errors.New("consumer stopped")
	err := service.TranscriptionStream(context.Background(), speechCh, func(stt.Event) error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("expected emitter error, got %v", err)
	}
}

func TestTranscriberValidatesDependencies(t *testing.T) {
	service := NewTranscriber(Config{}, nil)
	speechCh := make(chan stt.Speech)
	if err := service.TranscriptionStream(context.Background(), speechCh, func(stt.Event) error { return nil }); err == nil || !strings.Contains(err.Error(), "api key") {
		t.Fatalf("expected API key error, got %v", err)
	}

	service = NewTranscriber(Config{APIKey: "test-key"}, nil)
	if err := service.TranscriptionStream(context.Background(), speechCh, nil); err == nil || !strings.Contains(err.Error(), "emitter") {
		t.Fatalf("expected emitter error, got %v", err)
	}
}

func TestTranscriberTimesOutWhenDeepgramNeverAnswersFinalize(t *testing.T) {
	client := &fakeLiveTranscriptionClient{connected: true}
	service := NewTranscriber(Config{APIKey: "test-key", FinalizeTimeout: 50 * time.Millisecond}, nil)
	service.newClient = func(
		context.Context, *clientinterfaces.ClientOptions, *clientinterfaces.LiveTranscriptionOptions, msginterfaces.LiveMessageChan,
	) (liveTranscriptionClient, error) {
		return client, nil
	}

	speechCh := make(chan stt.Speech, 2)
	speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abc")}}}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}

	var events []stt.Event
	done := make(chan error, 1)
	go func() {
		done <- service.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
			events = append(events, event)
			return nil
		})
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected a finalize timeout error, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream hung waiting for a finalize response that never arrives")
	}
	if len(events) != 1 {
		t.Fatalf("expected one error event, got %#v", events)
	}
	if failed, ok := events[0].(stt.TranscribedError); !ok || failed.ID != "speech-1" {
		t.Fatalf("unexpected event %#v", events[0])
	}
}

func TestDeepgramWebsocketHost(t *testing.T) {
	cases := map[string]string{
		"https://api.deepgram.com":  "api.deepgram.com",
		"api.deepgram.com":          "api.deepgram.com",
		"wss://api.deepgram.com/":   "api.deepgram.com",
		"http://localhost:8080":     "ws://localhost:8080",
		"ws://localhost:8080/":      "ws://localhost:8080",
		"https://dg.internal:8443/": "dg.internal:8443",
	}
	for input, want := range cases {
		if got := deepgramWebsocketHost(input); got != want {
			t.Errorf("deepgramWebsocketHost(%q) = %q, want %q", input, got, want)
		}
	}
}
