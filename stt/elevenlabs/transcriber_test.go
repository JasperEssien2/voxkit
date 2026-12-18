package elevenlabs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	elevenlabssttws "github.com/JasperEssien2/voxkit/elevenlabs/sttclient"
	"github.com/JasperEssien2/voxkit/stt"
)

type fakeSpeechToTextConnection struct {
	events   chan elevenlabssttws.Event
	errors   chan error
	done     chan struct{}
	sent     []elevenlabssttws.AudioChunk
	commits  int
	closed   bool
	onCommit func()
}

func newFakeSpeechToTextConnection() *fakeSpeechToTextConnection {
	return &fakeSpeechToTextConnection{
		events: make(chan elevenlabssttws.Event, 8), errors: make(chan error, 1), done: make(chan struct{}),
	}
}

func (c *fakeSpeechToTextConnection) Send(_ context.Context, chunk elevenlabssttws.AudioChunk) error {
	chunk.Audio = append([]byte(nil), chunk.Audio...)
	c.sent = append(c.sent, chunk)
	return nil
}
func (c *fakeSpeechToTextConnection) Commit(context.Context) error {
	c.commits++
	if c.onCommit != nil {
		c.onCommit()
	}
	return nil
}
func (c *fakeSpeechToTextConnection) Events() <-chan elevenlabssttws.Event { return c.events }
func (c *fakeSpeechToTextConnection) Errors() <-chan error                 { return c.errors }
func (c *fakeSpeechToTextConnection) Done() <-chan struct{}                { return c.done }
func (c *fakeSpeechToTextConnection) Close() error                         { c.closed = true; return nil }

func TestSTTServiceStreamsAndCommitsVentaSpeechTurn(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	connection.onCommit = func() {
		connection.events <- &elevenlabssttws.PartialTranscriptEvent{MessageType: elevenlabssttws.EventPartialTranscript, Text: "interim hypothesis"}
		connection.events <- &elevenlabssttws.CommittedTranscriptEvent{MessageType: elevenlabssttws.EventCommittedTranscript, Text: " hello Venta "}
	}
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	provider.connect = func(_ context.Context, config elevenlabssttws.Config) (speechToTextConnection, error) {
		if config.ModelID != "scribe_v2_realtime" || config.AudioFormat != elevenlabssttws.AudioFormatPCM16000 || config.CommitStrategy != elevenlabssttws.CommitStrategyManual {
			t.Fatalf("unexpected Scribe config: %+v", config)
		}
		return connection, nil
	}

	startedAt := time.Now().UTC()
	speechCh := make(chan stt.Speech, 3)
	speechCh <- stt.Speech{ID: "speech-1", StartedAt: startedAt, EndedAt: startedAt.Add(100 * time.Millisecond), Frames: []audio.Frame{{Data: []byte("abcd"), SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", StartedAt: startedAt.Add(100 * time.Millisecond), EndedAt: startedAt.Add(200 * time.Millisecond), Frames: []audio.Frame{{Data: []byte("efgh"), SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	var events []stt.Event
	if err := provider.TranscriptionStream(t.Context(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("transcription stream: %v", err)
	}
	if !connection.closed || connection.commits != 1 {
		t.Fatalf("unexpected connection lifecycle: closed=%v commits=%d", connection.closed, connection.commits)
	}
	if len(connection.sent) != 2 || string(connection.sent[0].Audio) != "abcd" || string(connection.sent[1].Audio) != "efgh" {
		t.Fatalf("unexpected sent audio: %#v", connection.sent)
	}
	if len(events) != 2 {
		t.Fatalf("expected success and finalized events, got %#v", events)
	}
	success, ok := events[0].(stt.TranscribedSuccess)
	if !ok || success.ID != "speech-1" || success.Transcript.Text != "hello Venta" || !success.Transcript.StartedAt.Equal(startedAt) {
		t.Fatalf("unexpected success event: %#v", events[0])
	}
	finalized, ok := events[1].(stt.TranscribedFinalized)
	if !ok || finalized.CompleteTranscript.Text != "hello Venta" {
		t.Fatalf("unexpected finalized event: %#v", events[1])
	}
}

func TestSTTServiceForwardsPartialTranscriptsAsInterimsBeforeCommit(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) {
		return connection, nil
	}

	speechCh := make(chan stt.Speech)
	interimSeen := make(chan struct{})
	go func() {
		speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abcd"), SampleRate: 16000, Channels: 1}}}
		connection.events <- &elevenlabssttws.PartialTranscriptEvent{
			MessageType: elevenlabssttws.EventPartialTranscript, Text: " live words ",
		}
		select {
		case <-interimSeen:
		case <-time.After(time.Second):
		}
		close(speechCh)
	}()

	var events []stt.Event
	err := provider.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		if _, ok := event.(stt.TranscribedInterim); ok {
			close(interimSeen)
		}
		return nil
	})
	// The turn was never committed, so the stream reports the pending speech.
	if err == nil || !strings.Contains(err.Error(), "unfinalized") {
		t.Fatalf("expected unfinalized-speech error, got %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected exactly one interim event from the partial transcript, got %#v", events)
	}
	interim, ok := events[0].(stt.TranscribedInterim)
	if !ok || interim.ID != "speech-1" || interim.Transcript.Text != "live words" {
		t.Fatalf("unexpected event: %#v", events[0])
	}
}

func TestSTTServiceSurfacesErrorEventAsTranscriptionErrorWithoutBreakingStream(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) {
		return connection, nil
	}

	// Unbuffered: the first send returns only once runStream has taken the chunk,
	// so the pending turn is established before the error event is delivered.
	speechCh := make(chan stt.Speech)
	errSeen := make(chan struct{})
	go func() {
		speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abcd"), SampleRate: 16000, Channels: 1}}}
		connection.events <- &elevenlabssttws.ErrorEvent{
			MessageType: elevenlabssttws.EventTranscriberError, Message: "scribe exploded",
		}
		select {
		case <-errSeen:
		case <-time.After(time.Second):
		}
		close(speechCh)
	}()

	var events []stt.Event
	err := provider.TranscriptionStream(context.Background(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		if _, ok := event.(stt.TranscribedError); ok {
			close(errSeen)
		}
		return nil
	})
	// The error event did not stop the stream; it ran until the turn went
	// unfinalized when the audio channel closed.
	if err == nil || !strings.Contains(err.Error(), "unfinalized") {
		t.Fatalf("expected the stream to keep running past the error event, got %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one transcription error event, got %#v", events)
	}
	failure, ok := events[0].(stt.TranscribedError)
	if !ok || failure.ID != "speech-1" || !strings.Contains(failure.FailureMessage, "scribe exploded") {
		t.Fatalf("unexpected event: %#v", events[0])
	}
}

func TestSTTServiceEmitsInvalidAudioErrorAndContinues(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) { return connection, nil }
	speechCh := make(chan stt.Speech, 2)
	speechCh <- stt.Speech{ID: "bad", Frames: []audio.Frame{{SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "bad", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	var events []stt.Event
	if err := provider.TranscriptionStream(t.Context(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("transcription stream: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one event, got %#v", events)
	}
	failure, ok := events[0].(stt.TranscribedError)
	if !ok || !strings.Contains(failure.FailureMessage, "no data") {
		t.Fatalf("unexpected failure event: %#v", events[0])
	}
	if connection.commits != 0 {
		t.Fatal("invalid audio must not be committed")
	}
}

func TestSTTServiceTimesOutCommit(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	provider := NewTranscriber(Config{APIKey: "test-key", CommitTimeout: 5 * time.Millisecond}, nil)
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) { return connection, nil }
	speechCh := make(chan stt.Speech, 2)
	speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abcd"), SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	err := provider.TranscriptionStream(t.Context(), speechCh, func(stt.Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected commit timeout, got %v", err)
	}
}

func TestSTTServiceReturnsEmitterError(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	connection.onCommit = func() {
		connection.events <- &elevenlabssttws.CommittedTranscriptEvent{MessageType: elevenlabssttws.EventCommittedTranscript, Text: "hello"}
	}
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) { return connection, nil }
	speechCh := make(chan stt.Speech, 2)
	speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abcd"), SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	err := provider.TranscriptionStream(t.Context(), speechCh, func(stt.Event) error { return errors.New("sink failed") })
	if err == nil || !strings.Contains(err.Error(), "sink failed") {
		t.Fatalf("expected emitter error, got %v", err)
	}
}

func TestUpdatePendingSpeechRejectsDifferentTurnID(t *testing.T) {
	pending, err := updatePendingSpeech(nil, stt.Speech{ID: "first"})
	if err != nil {
		t.Fatalf("create pending speech: %v", err)
	}
	if _, err := updatePendingSpeech(pending, stt.Speech{ID: "second"}); err == nil || !strings.Contains(err.Error(), "first") {
		t.Fatalf("expected mismatched turn error, got %v", err)
	}
}

func TestCommittedTranscriptSegmentsArePreservedAndDeduplicated(t *testing.T) {
	pending := &pendingSpeech{}
	appendCommittedTranscript(pending, "first segment", false)
	// The timestamped counterpart of a segment already recorded is deduplicated.
	appendCommittedTranscript(pending, "first segment", true)
	appendCommittedTranscript(pending, "second segment", false)
	if got := strings.Join(pending.transcripts, " "); got != "first segment second segment" {
		t.Fatalf("unexpected accumulated transcript %q", got)
	}
}

func TestSTTAPIErrorRetryClassification(t *testing.T) {
	retryable := &speechToTextConnectionError{err: &elevenlabssttws.APIError{Type: elevenlabssttws.EventRateLimited}}
	if !isRetryableConnectionError(retryable) {
		t.Fatal("expected rate limit to be retryable")
	}
	permanent := &speechToTextConnectionError{err: &elevenlabssttws.APIError{Type: elevenlabssttws.EventAuthError}}
	if isRetryableConnectionError(permanent) {
		t.Fatal("expected authentication error to be permanent")
	}
}

func TestSTTServiceReturnsContextCancellationWhenScribeChannelsClose(t *testing.T) {
	connection := newFakeSpeechToTextConnection()
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	connectCalls := 0
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) {
		connectCalls++
		return connection, nil
	}
	speechCh := make(chan stt.Speech)
	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() {
		result <- provider.TranscriptionStream(ctx, speechCh, func(stt.Event) error { return nil })
	}()

	close(connection.errors)
	cancel()
	close(connection.done)

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("transcription stream did not stop after cancellation")
	}
	if connectCalls != 1 {
		t.Fatalf("expected Scribe connection to open immediately, connected %d times", connectCalls)
	}
}

func TestSTTServiceReconnectsAfterIdleScribeStreamCloses(t *testing.T) {
	first := newFakeSpeechToTextConnection()
	first.onCommit = func() {
		first.events <- &elevenlabssttws.CommittedTranscriptEvent{MessageType: elevenlabssttws.EventCommittedTranscript, Text: "first"}
	}
	second := newFakeSpeechToTextConnection()
	second.onCommit = func() {
		second.events <- &elevenlabssttws.CommittedTranscriptEvent{MessageType: elevenlabssttws.EventCommittedTranscript, Text: "second"}
	}
	connections := []speechToTextConnection{first, second}
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	connectCalls := 0
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) {
		connection := connections[connectCalls]
		connectCalls++
		return connection, nil
	}

	speechCh := make(chan stt.Speech)
	events := make(chan stt.Event, 4)
	result := make(chan error, 1)
	go func() {
		result <- provider.TranscriptionStream(t.Context(), speechCh, func(event stt.Event) error {
			events <- event
			return nil
		})
	}()

	sendSpeechTurn := func(id string) {
		speechCh <- stt.Speech{ID: id, Frames: []audio.Frame{{Data: []byte("pcmx"), SampleRate: 16000, Channels: 1}}}
		speechCh <- stt.Speech{ID: id, Type: stt.SpeechTypeFinalizeTurn}
		for {
			select {
			case event := <-events:
				if finalized, ok := event.(stt.TranscribedFinalized); ok && finalized.ID == id {
					return
				}
			case <-time.After(time.Second):
				t.Fatalf("timed out waiting for finalized event for %q", id)
			}
		}
	}

	sendSpeechTurn("first")
	close(first.errors)
	close(first.events)
	close(first.done)
	sendSpeechTurn("second")
	close(speechCh)

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("transcription stream: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("transcription stream did not finish")
	}
	if connectCalls != 2 {
		t.Fatalf("expected two Scribe connections, got %d", connectCalls)
	}
}

func TestSTTServiceReconnectsAndReplaysPendingSpeechWhenCommitConnectionCloses(t *testing.T) {
	first := newFakeSpeechToTextConnection()
	first.onCommit = func() {
		first.errors <- errors.New("websocket: close 1006 (abnormal closure): unexpected EOF")
		close(first.errors)
		close(first.events)
		close(first.done)
	}
	second := newFakeSpeechToTextConnection()
	second.onCommit = func() {
		second.events <- &elevenlabssttws.CommittedTranscriptEvent{MessageType: elevenlabssttws.EventCommittedTranscript, Text: "recovered transcript"}
	}
	connections := []speechToTextConnection{first, second}
	provider := NewTranscriber(Config{APIKey: "test-key"}, nil)
	connectCalls := 0
	provider.connect = func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error) {
		connection := connections[connectCalls]
		connectCalls++
		return connection, nil
	}

	speechCh := make(chan stt.Speech, 3)
	speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("abcd"), SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", Frames: []audio.Frame{{Data: []byte("efgh"), SampleRate: 16000, Channels: 1}}}
	speechCh <- stt.Speech{ID: "speech-1", Type: stt.SpeechTypeFinalizeTurn}
	close(speechCh)

	var events []stt.Event
	if err := provider.TranscriptionStream(t.Context(), speechCh, func(event stt.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("transcription stream: %v", err)
	}
	if connectCalls != 2 {
		t.Fatalf("expected one reconnect, got %d total connections", connectCalls)
	}
	if len(second.sent) != 1 || string(second.sent[0].Audio) != "abcdefgh" {
		t.Fatalf("expected pending audio to be replayed, got %#v", second.sent)
	}
	if len(events) != 2 {
		t.Fatalf("expected success and finalized events after recovery, got %#v", events)
	}
	if success, ok := events[0].(stt.TranscribedSuccess); !ok || success.Transcript.Text != "recovered transcript" {
		t.Fatalf("unexpected recovered transcript event: %#v", events[0])
	}
}
