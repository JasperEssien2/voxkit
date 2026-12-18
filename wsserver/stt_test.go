package wsserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/stt"
	"github.com/JasperEssien2/voxkit/stt/stttest"
	"github.com/JasperEssien2/voxkit/tts"
	"github.com/JasperEssien2/voxkit/vad"
	"github.com/JasperEssien2/voxkit/vad/energy"
)

func byteCountTranscriber() *stttest.Transcriber {
	return &stttest.Transcriber{Transcribe: func(_ string, data []byte) (string, error) {
		return fmt.Sprintf("heard %d bytes", len(data)), nil
	}}
}

func newSTTServer(t *testing.T, config STTConfig) *testClient {
	t.Helper()
	handler, err := NewSTTHandler(config)
	if err != nil {
		t.Fatal(err)
	}
	return dial(t, startServer(t, handler))
}

func testTurnConfig() *vad.TurnConfig {
	return &vad.TurnConfig{
		SpeechPadDuration:      64 * time.Millisecond,
		MinSpeechDuration:      64 * time.Millisecond,
		MaxSegmentDuration:     10 * time.Second,
		PauseDuration:          96 * time.Millisecond,
		EndTurnSilenceDuration: 192 * time.Millisecond,
	}
}

func energyVAD() *VADOptions {
	return &VADOptions{
		NewDetector: func() (vad.Detector, error) { return energy.New(energy.Config{}) },
		Turns:       testTurnConfig(),
	}
}

func TestSTTManualTurns(t *testing.T) {
	transcriber := byteCountTranscriber()
	client := newSTTServer(t, STTConfig{Transcriber: transcriber})

	ready := client.expect(ServerReady)
	if ready["capability"] != "stt" || ready["mode"] != "manual" || ready["sampleRate"] != float64(16000) || ready["sessionId"] == "" {
		t.Fatalf("unexpected ready message %v", ready)
	}

	client.sendBinary(loud(20 * time.Millisecond))
	client.sendBinary(loud(20 * time.Millisecond))
	client.send(ClientMessage{Type: ClientFinalize})
	success := client.expect(string(stt.EventTypeTranscribedSuccess))
	final := client.expect(string(stt.EventTypeTranscribedFinalized))
	if success["text"] != "heard 1280 bytes" || final["text"] != "heard 1280 bytes" || final["turnId"] != success["turnId"] {
		t.Fatalf("unexpected transcripts %v / %v", success, final)
	}

	// A second turn gets a new ID.
	client.sendBinary(loud(10 * time.Millisecond))
	client.send(ClientMessage{Type: ClientFinalize})
	client.expect(string(stt.EventTypeTranscribedSuccess))
	second := client.expect(string(stt.EventTypeTranscribedFinalized))
	if second["turnId"] == final["turnId"] {
		t.Fatal("each turn must get its own ID")
	}

	client.send(ClientMessage{Type: ClientStop})
	client.expect(ServerDone)
	if code := client.expectClose(); code != websocket.CloseNormalClosure {
		t.Fatalf("expected a normal close, got %d", code)
	}
	if turns := transcriber.Turns(); len(turns) != 2 || turns[0].Chunks != 2 {
		t.Fatalf("unexpected turns %+v", turns)
	}
}

func TestSTTStopFinalizesPendingAudio(t *testing.T) {
	client := newSTTServer(t, STTConfig{Transcriber: byteCountTranscriber()})
	client.expect(ServerReady)
	client.sendBinary(loud(10 * time.Millisecond))
	client.send(ClientMessage{Type: ClientStop})
	messages := client.collectUntil(ServerDone)
	if !reflect.DeepEqual(kinds(messages), []string{"transcribed_success", "transcribed_finalized", "done"}) {
		t.Fatalf("pending audio must be transcribed before done, got %v", kinds(messages))
	}
}

func TestSTTFinalizeWithoutAudioIsIgnored(t *testing.T) {
	transcriber := byteCountTranscriber()
	client := newSTTServer(t, STTConfig{Transcriber: transcriber})
	client.expect(ServerReady)
	client.send(ClientMessage{Type: ClientFinalize})
	client.send(ClientMessage{Type: ClientStop})
	client.expect(ServerDone)
	if len(transcriber.Turns()) != 0 {
		t.Fatal("finalize without audio must not create a turn")
	}
}

func TestSTTRejectsBadInputWithoutClosing(t *testing.T) {
	client := newSTTServer(t, STTConfig{Transcriber: byteCountTranscriber()})
	client.expect(ServerReady)

	client.sendBinary([]byte{1, 2, 3})
	if message := client.expect(ServerError); message["fatal"] != false || !strings.Contains(message["message"].(string), "whole") {
		t.Fatalf("unexpected odd-length error %v", message)
	}
	if err := client.conn.WriteMessage(websocket.TextMessage, []byte("not json")); err != nil {
		t.Fatal(err)
	}
	client.expect(ServerError)
	client.send(ClientMessage{Type: "dance"})
	if message := client.expect(ServerError); !strings.Contains(message["message"].(string), "dance") {
		t.Fatalf("unexpected unknown-type error %v", message)
	}

	// The session still works.
	client.sendBinary(loud(10 * time.Millisecond))
	client.send(ClientMessage{Type: ClientStop})
	messages := client.collectUntil(ServerDone)
	if len(filterKinds(messages, "transcribed_finalized")) != 1 {
		t.Fatalf("expected the session to keep working, got %v", kinds(messages))
	}
}

func TestSTTWithVADSegmentsTurns(t *testing.T) {
	transcriber := byteCountTranscriber()
	var mu sync.Mutex
	var vadEvents []string
	var transcriptEvents []string
	options := energyVAD()
	options.OnEvent = func(_ string, event vad.Event) {
		mu.Lock()
		defer mu.Unlock()
		vadEvents = append(vadEvents, fmt.Sprintf("%T", event))
	}
	client := newSTTServer(t, STTConfig{
		Transcriber: transcriber,
		VAD:         options,
		OnTranscript: func(_ string, event stt.Event) {
			mu.Lock()
			defer mu.Unlock()
			transcriptEvents = append(transcriptEvents, fmt.Sprintf("%T", event))
		},
	})
	if ready := client.expect(ServerReady); ready["mode"] != "vad" {
		t.Fatalf("unexpected ready %v", ready)
	}

	// One message with 320ms of speech then 320ms of silence; the server
	// re-frames it into 32ms detector windows.
	client.sendBinary(append(loud(320*time.Millisecond), quiet(320*time.Millisecond)...))
	messages := client.collectUntil(string(stt.EventTypeTranscribedFinalized))
	got := filterKinds(messages, "speech_started", "pause", "end_turn", "transcribed_success", "transcribed_finalized")
	want := []string{"speech_started", "pause", "end_turn", "transcribed_success", "transcribed_finalized"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected message order %v", got)
	}
	started := messages[0].json
	end := messages[len(messages)-1].json
	if started["turnId"] != end["turnId"] || started["audioDurationMs"] == nil {
		t.Fatalf("VAD and transcript messages must share the turn ID: %v / %v", started, end)
	}

	turns := transcriber.Turns()
	if len(turns) != 1 || len(turns[0].Audio) == 0 {
		t.Fatalf("expected one transcribed turn, got %+v", turns)
	}
	// Speech plus padding, but not the long trailing silence.
	if speechBytes := len(loud(320 * time.Millisecond)); len(turns[0].Audio) < speechBytes || len(turns[0].Audio) >= 2*speechBytes {
		t.Fatalf("unexpected turn audio size %d", len(turns[0].Audio))
	}

	client.send(ClientMessage{Type: ClientStop})
	client.expect(ServerDone)
	mu.Lock()
	defer mu.Unlock()
	if len(vadEvents) != 3 || len(transcriptEvents) != 2 {
		t.Fatalf("hooks were not called: vad=%v transcripts=%v", vadEvents, transcriptEvents)
	}
}

func TestSTTWithVADFinalizeForcesTurnEnd(t *testing.T) {
	client := newSTTServer(t, STTConfig{Transcriber: byteCountTranscriber(), VAD: energyVAD()})
	client.expect(ServerReady)
	client.sendBinary(loud(320 * time.Millisecond))
	client.send(ClientMessage{Type: ClientFinalize})
	messages := client.collectUntil(string(stt.EventTypeTranscribedFinalized))
	if got := filterKinds(messages, "speech_started", "end_turn"); !reflect.DeepEqual(got, []string{"speech_started", "end_turn"}) {
		t.Fatalf("finalize should end the active turn, got %v", kinds(messages))
	}
}

func TestSTTTranscriberFailureIsFatal(t *testing.T) {
	failing := stt.TranscriberFunc(func(ctx context.Context, speechCh <-chan stt.Speech, emit func(stt.Event) error) error {
		select {
		case <-speechCh:
			return tts.MarkRetryable(errors.New("provider unavailable"))
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	client := newSTTServer(t, STTConfig{Transcriber: failing})
	client.expect(ServerReady)
	client.sendBinary(loud(10 * time.Millisecond))
	message := client.expect(ServerError)
	if message["fatal"] != true || message["retryable"] != true || !strings.Contains(message["message"].(string), "provider unavailable") {
		t.Fatalf("unexpected fatal error %v", message)
	}
	if code := client.expectClose(); code != websocket.CloseInternalServerErr {
		t.Fatalf("expected an internal-error close, got %d", code)
	}
}

func TestSTTClientDisconnectCancelsTranscriber(t *testing.T) {
	var cancelled atomic.Bool
	disconnected := make(chan error, 1)
	transcriber := stt.TranscriberFunc(func(ctx context.Context, speechCh <-chan stt.Speech, emit func(stt.Event) error) error {
		<-ctx.Done()
		cancelled.Store(true)
		return ctx.Err()
	})
	client := newSTTServer(t, STTConfig{
		Transcriber: transcriber,
		Config:      Config{OnDisconnect: func(_ string, err error) { disconnected <- err }},
	})
	client.expect(ServerReady)
	_ = client.conn.Close()
	select {
	case err := <-disconnected:
		if err == nil {
			t.Fatal("an abrupt disconnect should report a reason")
		}
	case <-time.After(readTimeout):
		t.Fatal("the session did not end after the client disconnected")
	}
	if !cancelled.Load() {
		t.Fatal("the transcriber context must be cancelled when the client leaves")
	}
}

func TestSTTDetectorFactoryFailureIsFatal(t *testing.T) {
	client := newSTTServer(t, STTConfig{
		Transcriber: byteCountTranscriber(),
		VAD: &VADOptions{NewDetector: func() (vad.Detector, error) {
			return nil, errors.New("model missing")
		}},
	})
	message := client.expect(ServerError)
	if message["fatal"] != true || !strings.Contains(message["message"].(string), "model missing") {
		t.Fatalf("unexpected setup error %v", message)
	}
	if code := client.expectClose(); code != websocket.CloseInternalServerErr {
		t.Fatalf("expected an internal-error close, got %d", code)
	}
}

func TestSTTHandlerValidation(t *testing.T) {
	if _, err := NewSTTHandler(STTConfig{}); err == nil {
		t.Fatal("expected a missing transcriber to be rejected")
	}
	if _, err := NewSTTHandler(STTConfig{Transcriber: byteCountTranscriber(), VAD: &VADOptions{}}); err == nil {
		t.Fatal("expected a missing detector factory to be rejected")
	}
	if _, err := NewSTTHandler(STTConfig{Transcriber: byteCountTranscriber(), Audio: AudioFormat{SampleRate: -1}}); err == nil {
		t.Fatal("expected an invalid audio format to be rejected")
	}
	if _, err := NewSTTHandler(STTConfig{Transcriber: byteCountTranscriber(), VAD: &VADOptions{
		NewDetector: func() (vad.Detector, error) { return nil, nil }, Turns: &vad.TurnConfig{PauseDuration: -1},
	}}); err == nil {
		t.Fatal("expected an invalid turn config to be rejected")
	}
}

func TestAuthorizeRejectsBeforeUpgrade(t *testing.T) {
	handler, err := NewSTTHandler(STTConfig{
		Transcriber: byteCountTranscriber(),
		Config: Config{Authorize: func(r *http.Request) error {
			if r.Header.Get("Authorization") != "Bearer secret" {
				return errors.New("bad token")
			}
			return nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := startServer(t, handler)
	url := "ws" + strings.TrimPrefix(server.URL, "http")
	_, response, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil || response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without a token, got %v / %v", response, err)
	}
	conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer secret"}})
	if err != nil {
		t.Fatalf("expected the authorized dial to succeed: %v", err)
	}
	_ = conn.Close()
}

func TestCheckOriginRejectsForeignOrigins(t *testing.T) {
	handler, _ := NewSTTHandler(STTConfig{
		Transcriber: byteCountTranscriber(),
		Config:      Config{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "https://app.example" }},
	})
	server := startServer(t, handler)
	url := "ws" + strings.TrimPrefix(server.URL, "http")
	_, response, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {"https://evil.example"}})
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for a foreign origin, got %v / %v", response, err)
	}
	conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {"https://app.example"}})
	if err != nil {
		t.Fatalf("expected the allowed origin to connect: %v", err)
	}
	_ = conn.Close()
}

func TestPingsKeepAnIdleSessionAlive(t *testing.T) {
	client := newSTTServer(t, STTConfig{
		Transcriber: byteCountTranscriber(),
		Config:      Config{PingInterval: 50 * time.Millisecond, WriteTimeout: 50 * time.Millisecond},
	})
	client.expect(ServerReady)
	// The read window is 150ms (2 pings + write timeout); idling for more
	// than three windows only works if the client's automatic pong replies
	// extend it. The margins leave room for scheduler pauses under load.
	readErr := make(chan error, 1)
	go func() {
		_, err := client.next()
		readErr <- err
	}()
	time.Sleep(500 * time.Millisecond)
	client.send(ClientMessage{Type: ClientStop})
	select {
	case err := <-readErr:
		if err != nil {
			t.Fatalf("the idle session was dropped: %v", err)
		}
	case <-time.After(readTimeout):
		t.Fatal("expected the done message")
	}
}

func TestManualFeederSplitsTurnsAtMaxDuration(t *testing.T) {
	var sent []stt.Speech
	feeder := &manualFeeder{
		format:  AudioFormat{SampleRate: 16000, Channels: 1}.withDefaults(),
		maxTurn: 100 * time.Millisecond,
		sink:    func(speech stt.Speech) error { sent = append(sent, speech); return nil },
	}
	chunk := make([]byte, 16000*2/20) // 50ms
	for i := 0; i < 5; i++ {          // 250ms of audio, never finalized by the client
		if err := feeder.audio(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := feeder.flush(); err != nil {
		t.Fatal(err)
	}

	turns := map[string]int{}
	finalized := 0
	for _, speech := range sent {
		if speech.Type == stt.SpeechTypeFinalizeTurn {
			finalized++
			continue
		}
		turns[speech.ID]++
	}
	if len(turns) != 3 || finalized != 3 {
		t.Fatalf("expected 250ms to split into 3 finalized turns, got %d turns and %d finalizes", len(turns), finalized)
	}
	for id, chunks := range turns {
		if chunks > 2 {
			t.Fatalf("turn %s buffered %d chunks, more than the 100ms cap allows", id, chunks)
		}
	}
}
