package wsserver

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/tts"
	"github.com/JasperEssien2/voxkit/tts/ttstest"
)

func newTTSServer(t *testing.T, config TTSConfig) *testClient {
	t.Helper()
	handler, err := NewTTSHandler(config)
	if err != nil {
		t.Fatal(err)
	}
	return dial(t, startServer(t, handler))
}

func TestTTSSynthesizesRequestsInOrder(t *testing.T) {
	synth := &ttstest.Synthesizer{AudioFor: func(text string) []byte { return []byte(strings.Repeat("ab", len(text))) }, ChunkBytes: 4}
	client := newTTSServer(t, TTSConfig{Synthesizer: synth, Audio: AudioFormat{SampleRate: 16000, Channels: 1}})
	if ready := client.expect(ServerReady); ready["capability"] != "tts" || ready["sampleRate"] != float64(16000) {
		t.Fatalf("unexpected ready %v", ready)
	}

	client.send(ClientMessage{Type: ClientSpeak, Text: "Hello.", ID: "greeting"})
	client.send(ClientMessage{Type: ClientSpeak, Text: "Bye."})
	client.send(ClientMessage{Type: ClientStop})
	messages := client.collectUntil(ServerDone)

	audioByID := map[string]int{}
	var doneOrder, queuedOrder []string
	var active string
	var queue []string
	for _, message := range messages {
		switch message.kind() {
		case ServerSpeechQueued:
			queuedOrder = append(queuedOrder, message.json["id"].(string))
			queue = append(queue, message.json["id"].(string))
		case "<binary>":
			if active == "" {
				active = queue[0]
			}
			audioByID[active] += len(message.data)
		case ServerSpeechDone:
			id := message.json["id"].(string)
			if message.json["cleared"] != false || id != queue[0] {
				t.Fatalf("unexpected speech_done %v (queue %v)", message.json, queue)
			}
			doneOrder = append(doneOrder, id)
			queue = queue[1:]
			active = ""
		}
	}
	if !reflect.DeepEqual(queuedOrder, []string{"greeting", "1"}) || !reflect.DeepEqual(doneOrder, []string{"greeting", "1"}) {
		t.Fatalf("unexpected request order queued=%v done=%v", queuedOrder, doneOrder)
	}
	if audioByID["greeting"] != 12 || audioByID["1"] != 8 {
		t.Fatalf("unexpected audio per request %v", audioByID)
	}
	if code := client.expectClose(); code != websocket.CloseNormalClosure {
		t.Fatalf("expected a normal close, got %d", code)
	}
	if got := synth.Requests(); !reflect.DeepEqual(got, []string{"Hello.", "Bye."}) {
		t.Fatalf("unexpected synthesized texts %v", got)
	}
}

func TestTTSClearAbandonsActiveAndQueuedRequests(t *testing.T) {
	synth := &ttstest.Synthesizer{
		AudioFor:   func(string) []byte { return make([]byte, 200) },
		ChunkBytes: 10, ChunkDelay: 20 * time.Millisecond,
	}
	client := newTTSServer(t, TTSConfig{Synthesizer: synth})
	client.expect(ServerReady)

	client.send(ClientMessage{Type: ClientSpeak, Text: "A long answer.", ID: "a"})
	client.send(ClientMessage{Type: ClientSpeak, Text: "More.", ID: "b"})
	// Acknowledgements and audio come from different goroutines, so their
	// relative order is not fixed. Wait for both acks and the first audio.
	queued, sawAudio := 0, false
	for queued < 2 || !sawAudio {
		switch message := client.mustNext(); message.kind() {
		case ServerSpeechQueued:
			queued++
		case "<binary>":
			sawAudio = true
		default:
			t.Fatalf("unexpected message before clearing: %s", message.data)
		}
	}
	client.send(ClientMessage{Type: ClientClear})

	var done []map[string]any
	for len(done) < 2 {
		message := client.mustNext()
		if message.kind() == ServerSpeechDone {
			done = append(done, message.json)
		}
	}
	for _, message := range done {
		if message["cleared"] != true {
			t.Fatalf("expected both requests to be cleared, got %v", done)
		}
	}

	// Requests after a clear are spoken normally.
	client.send(ClientMessage{Type: ClientSpeak, Text: "Fresh.", ID: "c"})
	client.send(ClientMessage{Type: ClientStop})
	messages := client.collectUntil(ServerDone)
	for _, message := range messages {
		if message.kind() == ServerSpeechDone && (message.json["id"] != "c" || message.json["cleared"] != false) {
			t.Fatalf("unexpected completion after clear %v", message.json)
		}
	}
}

func TestTTSRejectsInvalidRequests(t *testing.T) {
	client := newTTSServer(t, TTSConfig{Synthesizer: &ttstest.Synthesizer{}, MaxTextLength: 5})
	client.expect(ServerReady)
	client.send(ClientMessage{Type: ClientSpeak, Text: "   "})
	client.expect(ServerError)
	client.send(ClientMessage{Type: ClientSpeak, Text: "way too long"})
	if message := client.expect(ServerError); !strings.Contains(message["message"].(string), "exceeds") {
		t.Fatalf("unexpected length error %v", message)
	}
	client.sendBinary([]byte{1, 2})
	client.expect(ServerError)
	client.send(ClientMessage{Type: ClientFinalize})
	client.expect(ServerError)
	client.send(ClientMessage{Type: ClientStop})
	client.expect(ServerDone)
}

func TestTTSSynthesizerFailureIsFatal(t *testing.T) {
	client := newTTSServer(t, TTSConfig{Synthesizer: &ttstest.Synthesizer{Err: tts.MarkRetryable(errors.New("rate limited"))}})
	client.expect(ServerReady)
	client.send(ClientMessage{Type: ClientSpeak, Text: "Hi."})
	client.expect(ServerSpeechQueued)
	message := client.expect(ServerError)
	if message["fatal"] != true || message["retryable"] != true {
		t.Fatalf("unexpected error %v", message)
	}
	if code := client.expectClose(); code != websocket.CloseInternalServerErr {
		t.Fatalf("expected an internal-error close, got %d", code)
	}
}

func TestTTSHandlerValidation(t *testing.T) {
	if _, err := NewTTSHandler(TTSConfig{}); err == nil {
		t.Fatal("expected a missing synthesizer to be rejected")
	}
	if _, err := NewTTSHandler(TTSConfig{Synthesizer: &ttstest.Synthesizer{}, MaxQueuedRequests: -1}); err == nil {
		t.Fatal("expected negative limits to be rejected")
	}
}
