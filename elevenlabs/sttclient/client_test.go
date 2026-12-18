package sttclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestConfigBuildsRealtimeURL(t *testing.T) {
	config := Config{
		Token: "single-use", BaseURL: "wss://example.com/api", ModelID: "scribe_v2_realtime",
		AudioFormat: AudioFormatPCM16000, SampleRate: 16000, CommitStrategy: CommitStrategyVAD,
		LanguageCode: "en", SecondaryLanguages: []string{"fr", "es"}, IncludeTimestamps: true,
		VADThreshold: 0.4, Keyterms: []string{"Venta", "therapy"}, NoVerbatim: true,
	}
	endpoint, err := config.websocketURL()
	if err != nil {
		t.Fatalf("build websocket url: %v", err)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatalf("parse websocket url: %v", err)
	}
	if parsed.Path != "/api/v1/speech-to-text/realtime" {
		t.Fatalf("unexpected path %q", parsed.Path)
	}
	query := parsed.Query()
	if query.Get("token") != "single-use" || query.Get("audio_format") != "pcm_16000" || query.Get("commit_strategy") != "vad" {
		t.Fatalf("unexpected required query: %v", query)
	}
	if got := query["secondary_languages"]; len(got) != 2 || got[0] != "fr" || got[1] != "es" {
		t.Fatalf("unexpected secondary languages: %v", got)
	}
	if got := query["keyterms"]; len(got) != 2 || got[0] != "Venta" || got[1] != "therapy" {
		t.Fatalf("unexpected keyterms: %v", got)
	}
}

func TestClientSendsAudioAndReceivesCommittedTranscript(t *testing.T) {
	upgrader := websocket.Upgrader{}
	received := make(chan inputAudioChunk, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("xi-api-key") != "test-key" {
			t.Errorf("unexpected api key header %q", r.Header.Get("xi-api-key"))
		}
		if r.URL.Query().Get("model_id") != defaultModelID {
			t.Errorf("unexpected model id %q", r.URL.Query().Get("model_id"))
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(SessionStartedEvent{MessageType: EventSessionStarted, SessionID: "session-1"})
		for range 2 {
			var message inputAudioChunk
			if err := conn.ReadJSON(&message); err != nil {
				t.Errorf("read input audio: %v", err)
				return
			}
			received <- message
		}
		_ = conn.WriteJSON(CommittedTranscriptEvent{MessageType: EventCommittedTranscript, Text: "hello Venta"})
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))
	}))
	defer server.Close()

	client, err := NewClient(Config{APIKey: "test-key", BaseURL: "ws" + strings.TrimPrefix(server.URL, "http")})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	connection, err := client.Connect(t.Context())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer connection.Close()
	if err := connection.Send(t.Context(), AudioChunk{Audio: []byte("pcmx"), PreviousText: "context"}); err != nil {
		t.Fatalf("send audio: %v", err)
	}
	if err := connection.Commit(t.Context()); err != nil {
		t.Fatalf("commit: %v", err)
	}

	first := <-received
	if first.AudioBase64 != "cGNteA==" || first.Commit || first.SampleRate != 16000 || first.PreviousText != "context" {
		t.Fatalf("unexpected audio message: %+v", first)
	}
	second := <-received
	if second.AudioBase64 != "" || !second.Commit {
		t.Fatalf("unexpected commit message: %+v", second)
	}

	for event := range connection.Events() {
		if event.Type() == EventCommittedTranscript {
			transcript, ok := event.(*CommittedTranscriptEvent)
			if !ok || transcript.Text != "hello Venta" {
				t.Fatalf("unexpected transcript event %#v", event)
			}
			return
		}
	}
	t.Fatal("connection closed before committed transcript")
}

func TestClientReportsAPIError(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(map[string]string{"message_type": "quota_exceeded", "error": "quota exhausted"})
	}))
	defer server.Close()

	client, err := NewClient(Config{APIKey: "test-key", BaseURL: "ws" + strings.TrimPrefix(server.URL, "http")})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	connection, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	err = <-connection.Errors()
	if err == nil || !strings.Contains(err.Error(), "quota_exceeded") || !strings.Contains(err.Error(), "quota exhausted") {
		t.Fatalf("unexpected api error: %v", err)
	}
}

func TestEventJSONMatchesWireNames(t *testing.T) {
	payload, err := json.Marshal(CommittedTranscriptWithTimestampsEvent{
		MessageType: EventCommittedTranscriptWithTimestamps,
		Text:        "hello",
	})
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if !strings.Contains(string(payload), `"message_type":"committed_transcript_with_timestamps"`) {
		t.Fatalf("unexpected event payload: %s", payload)
	}
}

func TestDecodeEventUsesMessageSpecificShape(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    Event
	}{
		{name: "session started", payload: `{"message_type":"session_started","session_id":"session-1","config":{"sample_rate":16000,"audio_format":"pcm_16000"}}`, want: &SessionStartedEvent{}},
		{name: "partial transcript", payload: `{"message_type":"partial_transcript","text":"hel"}`, want: &PartialTranscriptEvent{}},
		{name: "committed transcript", payload: `{"message_type":"committed_transcript","text":"hello"}`, want: &CommittedTranscriptEvent{}},
		{name: "committed transcript with timestamps", payload: `{"message_type":"committed_transcript_with_timestamps","text":"hello","language_code":"en","words":[]}`, want: &CommittedTranscriptWithTimestampsEvent{}},
		{name: "committed transcript entities", payload: `{"message_type":"committed_transcript_entities","text":"Call Ada","entities":[{"text":"Ada","entity_type":"person_name","start_char":5,"end_char":8}]}`, want: &CommittedTranscriptEntitiesEvent{}},
		{name: "warning", payload: `{"message_type":"warning","warning":"session is still logged"}`, want: &WarningEvent{}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event, skip, err := decodeEvent([]byte(test.payload))
			if err != nil {
				t.Fatalf("decode event: %v", err)
			}
			if skip {
				t.Fatal("known message type must not be skipped")
			}
			if reflect.TypeOf(event) != reflect.TypeOf(test.want) {
				t.Fatalf("expected %T, got %T", test.want, event)
			}
		})
	}
}

func TestDecodeEventSupportsEveryErrorMessageType(t *testing.T) {
	errorTypes := []EventType{
		EventError,
		EventAuthError,
		EventQuotaExceeded,
		EventCommitThrottled,
		EventUnacceptedTerms,
		EventRateLimited,
		EventQueueOverflow,
		EventResourceExhausted,
		EventSessionTimeLimitExceeded,
		EventInputError,
		EventInvalidRequest,
		EventChunkSizeExceeded,
		EventInsufficientAudioActivity,
		EventTranscriberError,
	}

	for _, eventType := range errorTypes {
		t.Run(string(eventType), func(t *testing.T) {
			payload := []byte(fmt.Sprintf(`{"message_type":%q,"error":"failed"}`, eventType))
			event, _, err := decodeEvent(payload)
			if err != nil {
				t.Fatalf("decode event: %v", err)
			}
			apiEvent, ok := event.(*ErrorEvent)
			if !ok || apiEvent.Type() != eventType || apiEvent.Message != "failed" {
				t.Fatalf("unexpected error event: %#v", event)
			}
		})
	}
}

func TestDecodeSpeechToTextEventSkipsUnknownMessageType(t *testing.T) {
	event, skip, err := decodeSpeechToTextEvent([]byte(`{"message_type":"some_future_message","text":"hi"}`))
	if err != nil {
		t.Fatalf("an unknown message type must not be a decode error: %v", err)
	}
	if !skip {
		t.Fatal("an unknown message type must be skipped")
	}
	if event != nil {
		t.Fatalf("expected no event for an unknown message type, got %#v", event)
	}
}

func TestDecodeSpeechToTextEventStillFailsOnMalformedPayload(t *testing.T) {
	if _, _, err := decodeSpeechToTextEvent([]byte(`not json`)); err == nil {
		t.Fatal("expected a malformed payload to remain a decode error")
	}
}

func TestConfigRejectsMismatchedAudioFormatAndRate(t *testing.T) {
	_, err := NewClient(Config{APIKey: "test-key", AudioFormat: AudioFormatPCM16000, SampleRate: 48000})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("expected format mismatch error, got %v", err)
	}
}

func TestConfigDefaultsToAutomaticLanguageDetection(t *testing.T) {
	config := (Config{APIKey: "test-key"}).withDefaults()
	endpoint, err := config.websocketURL()
	if err != nil {
		t.Fatalf("build websocket url: %v", err)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatalf("parse websocket url: %v", err)
	}
	if _, forced := parsed.Query()["language_code"]; forced {
		t.Fatalf("language_code should be omitted by default: %s", parsed.RawQuery)
	}
}

func TestConfigRejectsBaseURLWithoutHost(t *testing.T) {
	config := (Config{APIKey: "test-key", BaseURL: "wss:///missing-host"}).withDefaults()
	if _, err := config.websocketURL(); err == nil || !strings.Contains(err.Error(), "include a host") {
		t.Fatalf("expected host validation error, got %v", err)
	}
}

func TestConfigRejectsDocumentedOptionConflicts(t *testing.T) {
	_, err := NewClient(Config{APIKey: "test-key", FilterBackgroundAudio: true, IncludeTimestamps: true})
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected background filtering conflict, got %v", err)
	}

	keyterms := make([]string, 51)
	_, err = NewClient(Config{APIKey: "test-key", Keyterms: keyterms})
	if err == nil || !strings.Contains(err.Error(), "50 keyterms") {
		t.Fatalf("expected keyterm limit error, got %v", err)
	}
}
