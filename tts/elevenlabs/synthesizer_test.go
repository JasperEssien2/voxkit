package elevenlabs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	elevenlabstts "github.com/JasperEssien2/voxkit/elevenlabs/ttsclient"
	"github.com/JasperEssien2/voxkit/tts"
)

type fakeWebSocket struct {
	events chan elevenlabstts.WebSocketEvent
	errors chan error
	done   chan struct{}
	closed bool
}

func newFakeWebSocket(events ...elevenlabstts.WebSocketEvent) *fakeWebSocket {
	stream := &fakeWebSocket{
		events: make(chan elevenlabstts.WebSocketEvent, len(events)), errors: make(chan error), done: make(chan struct{}),
	}
	for _, event := range events {
		stream.events <- event
	}
	return stream
}

func (s *fakeWebSocket) Events() <-chan elevenlabstts.WebSocketEvent { return s.events }
func (s *fakeWebSocket) Errors() <-chan error                        { return s.errors }
func (s *fakeWebSocket) Done() <-chan struct{}                       { return s.done }
func (s *fakeWebSocket) KeepAlive(context.Context) error             { return nil }
func (s *fakeWebSocket) Close() error                                { s.closed = true; return nil }

type fakeTextToSpeechWebSocket struct {
	*fakeWebSocket
	requests []elevenlabstts.TextToSpeechWebSocketRequest
}

func (s *fakeTextToSpeechWebSocket) Send(_ context.Context, request elevenlabstts.TextToSpeechWebSocketRequest) error {
	s.requests = append(s.requests, request)
	return nil
}

type fakeTextToSpeechClient struct {
	streams []*fakeTextToSpeechWebSocket
	calls   int
	options *elevenlabstts.TextToSpeechWebSocketOptions
}

func (c *fakeTextToSpeechClient) ConnectTextToSpeechWebSocket(_ context.Context, options *elevenlabstts.TextToSpeechWebSocketOptions) (elevenlabstts.TextToSpeechWebSocket, error) {
	c.options = options
	stream := c.streams[c.calls]
	c.calls++
	return stream, nil
}

type fakeTextToDialogueWebSocket struct {
	*fakeWebSocket
	requests []elevenlabstts.TextToDialogueWebSocketRequest
}

func (s *fakeTextToDialogueWebSocket) Send(_ context.Context, request elevenlabstts.TextToDialogueWebSocketRequest) error {
	s.requests = append(s.requests, request)
	return nil
}

type fakeTextToDialogueClient struct {
	stream  *fakeTextToDialogueWebSocket
	options *elevenlabstts.TextToDialogueWebSocketOptions
}

func (c *fakeTextToDialogueClient) ConnectTextToDialogueWebSocket(_ context.Context, options *elevenlabstts.TextToDialogueWebSocketOptions) (elevenlabstts.TextToDialogueWebSocket, error) {
	c.options = options
	return c.stream, nil
}

func TestSynthesizeStreamUsesTextToSpeechWebSocket(t *testing.T) {
	stream := &fakeTextToSpeechWebSocket{fakeWebSocket: newFakeWebSocket(
		webSocketAudioEvent(1),
		webSocketAudioEvent(2, 3, 4),
		webSocketFinalEvent(),
	)}
	provider := newTestProvider(t, "eleven_flash_v2_5")
	provider.client = &fakeTextToSpeechClient{streams: []*fakeTextToSpeechWebSocket{stream}}

	events := synthesizeRequests(t, provider, tts.Request{Text: "hello"})
	if len(stream.requests) != 1 || stream.requests[0].Text != "hello" || !stream.requests[0].Flush {
		t.Fatalf("unexpected requests: %#v", stream.requests)
	}
	if len(events) != 2 || string(events[0].Data) != string([]byte{1, 2, 3, 4}) || !events[1].Finalized {
		t.Fatalf("unexpected events: %#v", events)
	}
}

func TestSynthesizeStreamUsesDialogueWebSocketAndPreservesTags(t *testing.T) {
	stream := &fakeTextToDialogueWebSocket{fakeWebSocket: newFakeWebSocket(
		webSocketAudioEvent(1, 2), webSocketFinalAudioForTurnEvent(),
	)}
	provider := newTestProvider(t, "eleven_v3_conversational")
	provider.client = &fakeTextToDialogueClient{stream: stream}

	events := synthesizeRequests(t, provider, tts.Request{Text: "[softly] I hear you."})
	request := stream.requests[0]
	if len(request.Inputs) != 1 || request.Inputs[0].Text != "[softly] I hear you." || request.Inputs[0].NewTurn || !request.Flush {
		t.Fatalf("unexpected dialogue request: %#v", request)
	}
	if len(events) != 2 || !events[1].Finalized {
		t.Fatalf("unexpected events: %#v", events)
	}
}

func TestDialogueWebSocketUsesInstanceLanguageAndVoiceSettings(t *testing.T) {
	stability := 0.35
	speed := 1.1
	stream := &fakeTextToDialogueWebSocket{fakeWebSocket: newFakeWebSocket(
		webSocketAudioEvent(1, 2), webSocketFinalAudioForTurnEvent(),
	)}
	provider, err := NewSynthesizer(Config{
		APIKey: "runtime-key", Model: "eleven_v3_conversational", VoiceID: "user-voice",
		LanguageCode: "en", VoiceSettings: &elevenlabstts.VoiceSettings{Stability: &stability, Speed: &speed},
		OutputFormat: "pcm_16000", SampleRate: 16000,
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	client := &fakeTextToDialogueClient{stream: stream}
	provider.client = client

	synthesizeRequests(t, provider, tts.Request{Text: "Hello."})
	if client.options == nil {
		t.Fatal("expected explicit dialogue websocket options")
	}
	if client.options.ModelID != "eleven_v3_conversational" || client.options.OutputFormat != elevenlabstts.OutputFormatPCM16000 || client.options.LanguageCode != "en" {
		t.Fatalf("unexpected dialogue options: %#v", client.options)
	}
	if len(client.options.VoiceIDs) != 1 || client.options.VoiceIDs[0] != "user-voice" || client.options.APIKey != "runtime-key" {
		t.Fatalf("unexpected runtime credentials or voice: %#v", client.options)
	}
	if client.options.VoiceSettings == nil || client.options.VoiceSettings.Stability != &stability || client.options.VoiceSettings.Speed != &speed {
		t.Fatalf("unexpected voice settings: %#v", client.options.VoiceSettings)
	}
}

func TestTextToSpeechWebSocketUsesInstanceLanguageAndVoiceSettings(t *testing.T) {
	stability := 0.35
	stream := &fakeTextToSpeechWebSocket{fakeWebSocket: newFakeWebSocket(
		webSocketAudioEvent(1, 2), webSocketFinalEvent(),
	)}
	provider, err := NewSynthesizer(Config{
		APIKey: "runtime-key", Model: "eleven_flash_v2_5", VoiceID: "user-voice",
		LanguageCode: "fr", VoiceSettings: &elevenlabstts.VoiceSettings{Stability: &stability},
		OutputFormat: "pcm_16000", SampleRate: 16000,
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	client := &fakeTextToSpeechClient{streams: []*fakeTextToSpeechWebSocket{stream}}
	provider.client = client

	synthesizeRequests(t, provider, tts.Request{Text: "Bonjour."})
	if client.options == nil || client.options.LanguageCode != "fr" || client.options.VoiceSettings == nil ||
		client.options.VoiceSettings.Stability != &stability || client.options.APIKey != "runtime-key" {
		t.Fatalf("unexpected text-to-speech websocket options: %#v", client.options)
	}
}

func TestSynthesizeUsesOneShotTextToSpeechHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/proxy/v1/text-to-speech/voice-1" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("output_format") != "pcm_16000" || r.Header.Get("xi-api-key") != "key" {
			t.Errorf("unexpected query or API key: %s, %s", r.URL.RawQuery, r.Header.Get("xi-api-key"))
		}
		var body struct {
			Text         string `json:"text"`
			ModelID      string `json:"model_id"`
			LanguageCode string `json:"language_code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Text != "hello" || body.ModelID != "eleven_flash_v2_5" || body.LanguageCode != "en" {
			t.Errorf("unexpected body: %#v", body)
		}
		_, _ = w.Write([]byte{1, 2, 3, 4})
	}))
	defer server.Close()

	provider, err := NewSynthesizer(Config{
		APIKey: "key", BaseURL: server.URL + "/proxy", Model: "eleven_flash_v2_5", VoiceID: "voice-1",
		LanguageCode: "en", OutputFormat: "pcm_16000", SampleRate: 16000,
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	audio, err := provider.Synthesize(t.Context(), " hello ")
	if err != nil || string(audio) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("synthesize: %v, %v", audio, err)
	}
}

func TestSynthesizeUsesOneShotTextToDialogueHTTPForV3(t *testing.T) {
	stability := 0.35
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/text-to-dialogue" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Inputs   []elevenlabstts.TextToDialogueInput `json:"inputs"`
			ModelID  string                              `json:"model_id"`
			Settings *elevenlabstts.DialogueSettings     `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(body.Inputs) != 1 || body.Inputs[0].Text != "[softly] I hear you." || body.Inputs[0].VoiceID != "voice-1" {
			t.Errorf("unexpected dialogue inputs: %#v", body.Inputs)
		}
		if body.ModelID != "eleven_v3_conversational" || body.Settings == nil || body.Settings.Stability == nil || *body.Settings.Stability != stability {
			t.Errorf("unexpected dialogue options: %#v", body)
		}
		_, _ = w.Write([]byte{5, 6})
	}))
	defer server.Close()

	provider, err := NewSynthesizer(Config{
		APIKey: "key", BaseURL: server.URL, Model: "eleven_v3_conversational", VoiceID: "voice-1",
		VoiceSettings: &elevenlabstts.VoiceSettings{Stability: &stability}, OutputFormat: "pcm_16000", SampleRate: 16000,
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	audio, err := provider.Synthesize(t.Context(), "[softly] I hear you.")
	if err != nil || string(audio) != string([]byte{5, 6}) {
		t.Fatalf("synthesize: %v, %v", audio, err)
	}
}

func TestSynthesizeClassifiesRetryableHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":"quota exceeded"}`))
	}))
	defer server.Close()
	provider, err := NewSynthesizer(Config{
		APIKey: "key", BaseURL: server.URL, Model: "eleven_flash_v2_5", VoiceID: "voice-1",
		OutputFormat: "pcm_16000", SampleRate: 16000,
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	_, err = provider.Synthesize(t.Context(), "hello")
	if err == nil || !tts.IsRetryable(err) {
		t.Fatalf("expected retryable HTTP error, got %v", err)
	}
}

func TestSynthesizeStreamClassifiesFinalMarkerWithoutAudio(t *testing.T) {
	stream := &fakeTextToDialogueWebSocket{fakeWebSocket: newFakeWebSocket(
		webSocketFinalAudioForTurnEvent(),
	)}
	provider := newTestProvider(t, "eleven_v3_conversational")
	provider.client = &fakeTextToDialogueClient{stream: stream}
	requests := make(chan tts.Request, 1)
	requests <- tts.Request{Text: "Mm-hmm."}
	close(requests)

	err := provider.SynthesizeStream(t.Context(), requests, func(tts.Audio) error { return nil })
	if !tts.IsEmptyAudio(err) || !tts.IsRetryable(err) {
		t.Fatalf("expected retryable empty-audio error, got %v", err)
	}
}

func TestConfigAcceptsPCM32000(t *testing.T) {
	if _, err := NewSynthesizer(Config{
		APIKey: "key", Model: "eleven_flash_v2_5", VoiceID: "voice-1",
		OutputFormat: "pcm_32000", SampleRate: 32000,
	}, nil); err != nil {
		t.Fatalf("expected documented PCM format to be accepted: %v", err)
	}
}

func TestClassifyWebSocketErrorRetriesTransientProtocolFailures(t *testing.T) {
	err := classifyWebSocketError(&elevenlabstts.WebSocketError{Identifier: "rate_limited", Message: "try later"})
	if !tts.IsRetryable(err) {
		t.Fatalf("expected rate limit to be retryable, got %v", err)
	}
	err = classifyWebSocketError(&elevenlabstts.WebSocketError{Identifier: "invalid_voice", Message: "bad voice"})
	if tts.IsRetryable(err) {
		t.Fatalf("expected invalid voice to be permanent, got %v", err)
	}
}

func TestInterruptedSingleContextStreamReconnects(t *testing.T) {
	clear := make(chan struct{})
	first := &fakeTextToSpeechWebSocket{fakeWebSocket: newFakeWebSocket()}
	second := &fakeTextToSpeechWebSocket{fakeWebSocket: newFakeWebSocket(
		webSocketAudioEvent(1, 2), webSocketFinalEvent(),
	)}
	client := &fakeTextToSpeechClient{streams: []*fakeTextToSpeechWebSocket{first, second}}
	provider := newTestProvider(t, "eleven_flash_v2_5")
	provider.client = client
	requests := make(chan tts.Request)
	result := make(chan error, 1)
	go func() {
		result <- provider.SynthesizeStream(t.Context(), requests, func(tts.Audio) error { return nil })
	}()
	requests <- tts.Request{Text: "first", Clear: clear}
	close(clear)
	requests <- tts.Request{Text: "second"}
	close(requests)
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stream did not finish")
	}
	if client.calls != 2 || !first.closed {
		t.Fatalf("expected reconnect, calls=%d first_closed=%v", client.calls, first.closed)
	}
}

func newTestProvider(t *testing.T, model string) *Synthesizer {
	t.Helper()
	provider, err := NewSynthesizer(Config{
		APIKey: "key", Model: model, VoiceID: "voice-1", OutputFormat: "pcm_16000", SampleRate: 16000,
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	return provider
}

func webSocketAudioEvent(audio ...byte) elevenlabstts.WebSocketEvent {
	return &elevenlabstts.WebSocketAudioEvent{Audio: audio}
}

func webSocketFinalAudioForTurnEvent() elevenlabstts.WebSocketEvent {
	return &elevenlabstts.WebSocketFinalAudioForTurnEvent{IsFinalAudioForTurn: true}
}

func webSocketFinalEvent() elevenlabstts.WebSocketEvent {
	return &elevenlabstts.WebSocketFinalEvent{IsFinal: true}
}

func synthesizeRequests(t *testing.T, provider *Synthesizer, requests ...tts.Request) []tts.Audio {
	t.Helper()
	input := make(chan tts.Request, len(requests))
	for _, request := range requests {
		input <- request
	}
	close(input)
	var events []tts.Audio
	if err := provider.SynthesizeStream(t.Context(), input, func(event tts.Audio) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("synthesize stream: %v", err)
	}
	return events
}

// A protocol error is buffered before the connection reports Done. When both
// are ready the real (fatal) error must win over a generic retryable "closed".
func TestSynthesizeStreamReportsBufferedErrorWhenConnectionCloses(t *testing.T) {
	for i := 0; i < 50; i++ {
		socket := newFakeWebSocket()
		socket.errors = make(chan error, 1)
		socket.errors <- &elevenlabstts.WebSocketError{Message: "invalid api key", Identifier: "invalid_api_key", Code: 401}
		close(socket.done)
		stream := &fakeTextToSpeechWebSocket{fakeWebSocket: socket}
		provider := newTestProvider(t, "eleven_flash_v2_5")
		provider.client = &fakeTextToSpeechClient{streams: []*fakeTextToSpeechWebSocket{stream}}

		requests := make(chan tts.Request)
		err := provider.SynthesizeStream(t.Context(), requests, func(tts.Audio) error { return nil })
		if err == nil || tts.IsRetryable(err) {
			t.Fatalf("iteration %d: expected a non-retryable error, got %v", i, err)
		}
	}
}

func TestSynthesizeReturnsMP3(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("output_format"); got != "mp3_44100_64" {
			t.Errorf("output format %q", got)
		}
		_, _ = w.Write([]byte{1, 2, 3}) // an odd length, which PCM may not have
	}))
	defer server.Close()

	provider, err := NewSynthesizer(Config{
		APIKey: "key", BaseURL: server.URL, Model: "eleven_flash_v2_5", VoiceID: "voice-1", OutputFormat: "mp3_44100_64",
	}, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	audio, err := provider.Synthesize(t.Context(), "hello")
	if err != nil || len(audio) != 3 {
		t.Fatalf("synthesize: %v, %v", audio, err)
	}
	requests := make(chan tts.Request)
	if err := provider.SynthesizeStream(t.Context(), requests, func(tts.Audio) error { return nil }); err == nil {
		t.Error("streaming mp3 should be refused")
	}
	if _, err := NewSynthesizer(Config{APIKey: "key", VoiceID: "voice-1", OutputFormat: "mp3_1_1"}, nil); err == nil {
		t.Error("an unknown mp3 format should be refused")
	}
}
