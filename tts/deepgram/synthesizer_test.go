package deepgram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/speak/v1/websocket/interfaces"
	clientinterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"

	"github.com/JasperEssien2/voxkit/tts"
)

type fakeLiveSynthesisClient struct {
	connected bool
	connects  int
	handler   msginterfaces.SpeakMessageChan
	texts     []string
	flush     func() error
	clear     func() error
	stopped   bool
}

func (c *fakeLiveSynthesisClient) Connect() bool {
	c.connects++
	return c.connected
}

func (c *fakeLiveSynthesisClient) SpeakWithText(text string) error {
	c.texts = append(c.texts, text)
	return nil
}

func (c *fakeLiveSynthesisClient) Flush() error {
	if c.flush != nil {
		return c.flush()
	}
	return nil
}

func (c *fakeLiveSynthesisClient) Clear() error {
	if c.clear != nil {
		return c.clear()
	}
	return nil
}

func (c *fakeLiveSynthesisClient) Stop() { c.stopped = true }

func synthesisRequestStream(requests ...tts.Request) <-chan tts.Request {
	stream := make(chan tts.Request, len(requests))
	for _, request := range requests {
		stream <- request
	}
	close(stream)
	return stream
}

func TestSynthesizerSynthesizesAndEmitsAudio(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key"}, nil)
	factoryCalls := 0
	provider.newClient = func(
		_ context.Context,
		clientOptions *clientinterfaces.ClientOptions,
		options *clientinterfaces.WSSpeakOptions,
		handler msginterfaces.SpeakMessageChan,
	) (liveSynthesisClient, error) {
		factoryCalls++
		if clientOptions.APIKey != "test-key" {
			t.Fatalf("unexpected api key %q", clientOptions.APIKey)
		}
		if clientOptions.Host != "api.deepgram.com" {
			t.Fatalf("unexpected host %q", clientOptions.Host)
		}
		if options.Model != "aura-2-thalia-en" || options.Encoding != "linear16" || options.SampleRate != 16000 {
			t.Fatalf("unexpected synthesis options: %+v", options)
		}
		client.handler = handler
		return client, nil
	}
	client.flush = func() error {
		first := []byte{1, 2, 3, 4}
		second := []byte{5, 6}
		*client.handler.GetBinary()[0] <- &first
		*client.handler.GetBinary()[0] <- &second
		*client.handler.GetFlush()[0] <- &msginterfaces.FlushedResponse{}
		return nil
	}

	var chunks []tts.Audio
	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(
		tts.Request{Text: "hello venta"},
		tts.Request{Text: "still here"},
	), func(audio tts.Audio) error {
		if audio.Finalized {
			return nil
		}
		chunks = append(chunks, audio)
		return nil
	})
	if err != nil {
		t.Fatalf("synthesize stream: %v", err)
	}
	if len(client.texts) != 2 || client.texts[0] != "hello venta" || client.texts[1] != "still here" {
		t.Fatalf("unexpected synthesized texts %q", client.texts)
	}
	if !client.stopped {
		t.Fatal("expected client to be stopped")
	}
	if factoryCalls != 1 || client.connects != 1 {
		t.Fatalf("expected one client for both requests, got factory calls=%d connects=%d", factoryCalls, client.connects)
	}
	if len(chunks) != 4 {
		t.Fatalf("expected 4 chunks, got %d", len(chunks))
	}
	if chunks[0].Sequence != 1 || chunks[1].Sequence != 2 || chunks[2].Sequence != 3 || chunks[3].Sequence != 4 {
		t.Fatalf("unexpected sequences: %+v", chunks)
	}
	if string(chunks[0].Data) != string([]byte{1, 2, 3, 4}) || chunks[0].Text != "hello venta" {
		t.Fatalf("unexpected first chunk: %+v", chunks[0])
	}
}

func TestSynthesizerClearsRequestAndReusesConnection(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key"}, nil)
	provider.newClient = func(
		_ context.Context,
		_ *clientinterfaces.ClientOptions,
		_ *clientinterfaces.WSSpeakOptions,
		handler msginterfaces.SpeakMessageChan,
	) (liveSynthesisClient, error) {
		client.handler = handler
		return client, nil
	}

	flushes := 0
	client.flush = func() error {
		flushes++
		if flushes == 2 {
			data := []byte{3, 4}
			*client.handler.GetBinary()[0] <- &data
			*client.handler.GetFlush()[0] <- &msginterfaces.FlushedResponse{}
		}
		return nil
	}
	client.clear = func() error {
		*client.handler.GetClear()[0] <- &msginterfaces.ClearedResponse{}
		return nil
	}

	clearFirst := make(chan struct{})
	close(clearFirst)
	var audio []tts.Audio
	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(
		tts.Request{Text: "interrupted", Clear: clearFirst},
		tts.Request{Text: "next response"},
	), func(chunk tts.Audio) error {
		audio = append(audio, chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("synthesize stream: %v", err)
	}
	if client.connects != 1 {
		t.Fatalf("expected one reused connection, got %d connections", client.connects)
	}
	if len(client.texts) != 2 {
		t.Fatalf("expected both requests on the same connection, got %q", client.texts)
	}
	if len(audio) != 3 || !audio[0].Cleared || string(audio[1].Data) != string([]byte{3, 4}) || !audio[2].Finalized {
		t.Fatalf("unexpected clear and audio events: %#v", audio)
	}
}

func TestSynthesizerMarksClearFailureRetryable(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key"}, nil)
	provider.newClient = func(
		_ context.Context,
		_ *clientinterfaces.ClientOptions,
		_ *clientinterfaces.WSSpeakOptions,
		handler msginterfaces.SpeakMessageChan,
	) (liveSynthesisClient, error) {
		client.handler = handler
		return client, nil
	}
	client.clear = func() error { return errors.New("socket write failed") }
	clearRequest := make(chan struct{})
	close(clearRequest)

	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(
		tts.Request{Text: "interrupt me", Clear: clearRequest},
	), func(tts.Audio) error { return nil })
	if !tts.IsRetryable(err) {
		t.Fatalf("expected a retryable clear failure, got %v", err)
	}
}

func TestSynthesizerMarksClearTimeoutRetryable(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key", SynthesisTimeout: 10 * time.Millisecond}, nil)
	provider.newClient = func(
		_ context.Context,
		_ *clientinterfaces.ClientOptions,
		_ *clientinterfaces.WSSpeakOptions,
		handler msginterfaces.SpeakMessageChan,
	) (liveSynthesisClient, error) {
		client.handler = handler
		return client, nil
	}
	clearRequest := make(chan struct{})
	close(clearRequest)

	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(
		tts.Request{Text: "interrupt me", Clear: clearRequest},
	), func(tts.Audio) error { return nil })
	if !tts.IsRetryable(err) {
		t.Fatalf("expected a retryable clear timeout, got %v", err)
	}
}

func TestSynthesizerSynthesizesRawAudioOverREST(t *testing.T) {
	wantAudio := []byte{1, 2, 3, 4, 5, 6}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/speak" {
			t.Errorf("unexpected REST path %q", request.URL.Path)
		}
		if request.URL.Query().Get("model") != "aura-2-thalia-en" || request.URL.Query().Get("encoding") != "linear16" {
			t.Errorf("unexpected synthesis query %q", request.URL.RawQuery)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		if !strings.Contains(string(body), `"text":"Mm-hmm."`) {
			t.Errorf("unexpected request body %q", body)
		}
		response.Header().Set("Content-Type", "audio/l16")
		response.Header().Set("dg-char-count", "7")
		_, _ = response.Write(wantAudio)
	}))
	defer server.Close()

	provider := NewSynthesizer(Config{APIKey: "test-key", BaseURL: server.URL}, nil)
	audio, err := provider.Synthesize(context.Background(), " Mm-hmm. ")
	if err != nil {
		t.Fatalf("synthesize REST audio: %v", err)
	}
	if string(audio) != string(wantAudio) {
		t.Fatalf("unexpected raw audio %v", audio)
	}
}

func TestSynthesizerReturnsEmitterFailure(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key"}, nil)
	provider.newClient = func(_ context.Context, _ *clientinterfaces.ClientOptions, _ *clientinterfaces.WSSpeakOptions, handler msginterfaces.SpeakMessageChan) (liveSynthesisClient, error) {
		client.handler = handler
		return client, nil
	}
	client.flush = func() error {
		data := []byte{1, 2}
		*client.handler.GetBinary()[0] <- &data
		return nil
	}

	want := errors.New("consumer stopped")
	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(tts.Request{Text: "hello"}), func(tts.Audio) error {
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("expected emitter error, got %v", err)
	}
}

func TestSynthesizerReturnsDeepgramError(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key"}, nil)
	provider.newClient = func(_ context.Context, _ *clientinterfaces.ClientOptions, _ *clientinterfaces.WSSpeakOptions, handler msginterfaces.SpeakMessageChan) (liveSynthesisClient, error) {
		client.handler = handler
		return client, nil
	}
	client.flush = func() error {
		*client.handler.GetError()[0] <- &msginterfaces.ErrorResponse{ErrCode: "BAD_REQUEST", ErrMsg: "invalid text"}
		return nil
	}

	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(tts.Request{Text: "hello"}), func(tts.Audio) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "BAD_REQUEST: invalid text") {
		t.Fatalf("unexpected Deepgram error: %v", err)
	}
}

func TestSynthesizerTimesOutStalledRequest(t *testing.T) {
	client := &fakeLiveSynthesisClient{connected: true}
	provider := NewSynthesizer(Config{APIKey: "test-key", SynthesisTimeout: 10 * time.Millisecond}, nil)
	provider.newClient = func(_ context.Context, _ *clientinterfaces.ClientOptions, _ *clientinterfaces.WSSpeakOptions, handler msginterfaces.SpeakMessageChan) (liveSynthesisClient, error) {
		client.handler = handler
		return client, nil
	}

	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(tts.Request{Text: "hello"}), func(tts.Audio) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected synthesis timeout, got %v", err)
	}
	if !client.stopped {
		t.Fatal("expected timed-out client to be stopped")
	}
}

func TestSynthesizerStopsClientAfterConnectFailure(t *testing.T) {
	client := &fakeLiveSynthesisClient{}
	provider := NewSynthesizer(Config{APIKey: "test-key"}, nil)
	provider.newClient = func(_ context.Context, _ *clientinterfaces.ClientOptions, _ *clientinterfaces.WSSpeakOptions, _ msginterfaces.SpeakMessageChan) (liveSynthesisClient, error) {
		return client, nil
	}

	err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(), func(tts.Audio) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "connect") {
		t.Fatalf("expected connection error, got %v", err)
	}
	if !client.stopped {
		t.Fatal("expected failed client to be stopped")
	}
}

func TestSynthesizerValidatesDependencies(t *testing.T) {
	provider := NewSynthesizer(Config{}, nil)
	if err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(tts.Request{Text: "hello"}), func(tts.Audio) error { return nil }); err == nil || !strings.Contains(err.Error(), "api key") {
		t.Fatalf("expected API key error, got %v", err)
	}

	provider = NewSynthesizer(Config{APIKey: "test-key"}, nil)
	if err := provider.SynthesizeStream(context.Background(), synthesisRequestStream(tts.Request{Text: "hello"}), nil); err == nil || !strings.Contains(err.Error(), "emitter") {
		t.Fatalf("expected emitter error, got %v", err)
	}
	if err := provider.SynthesizeStream(context.Background(), nil, func(tts.Audio) error { return nil }); err == nil || !strings.Contains(err.Error(), "request stream") {
		t.Fatalf("expected request stream error, got %v", err)
	}
}

func TestDeepgramWebsocketHostNormalizesRESTBaseURL(t *testing.T) {
	if got := deepgramWebsocketHost("https://api.deepgram.com"); got != "api.deepgram.com" {
		t.Fatalf("unexpected websocket host %q", got)
	}
}

func TestLiveMessageHandlerBuffersSDKAndStopCloseNotifications(t *testing.T) {
	handler := newLiveMessageHandler()
	if cap(handler.closeCh) < 2 {
		t.Fatalf("close channel capacity %d cannot hold reader and Stop notifications", cap(handler.closeCh))
	}
	closeEvents := handler.GetClose()[0]
	*closeEvents <- &msginterfaces.CloseResponse{}
	*closeEvents <- &msginterfaces.CloseResponse{}
	if len(handler.closeCh) != 2 {
		t.Fatalf("expected both close notifications to be buffered, got %d", len(handler.closeCh))
	}
}

func TestSynthesizerReturnsMP3OverREST(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		query := request.URL.Query()
		if query.Get("encoding") != "mp3" || query.Get("bit_rate") != "48000" {
			t.Errorf("unexpected query: %s", request.URL.RawQuery)
		}
		// Deepgram refuses either of these with MP3.
		if query.Has("container") || query.Has("sample_rate") {
			t.Errorf("fixed options were sent: %s", request.URL.RawQuery)
		}
		response.Header().Set("dg-char-count", "5")
		_, _ = response.Write([]byte{1, 2, 3})
	}))
	defer server.Close()

	provider := NewSynthesizer(Config{APIKey: "key", BaseURL: server.URL, Encoding: "mp3", BitRate: 48000}, nil)
	audio, err := provider.Synthesize(t.Context(), "hello")
	if err != nil || len(audio) != 3 {
		t.Fatalf("synthesize: %v, %v", audio, err)
	}
	requests := make(chan tts.Request)
	if err := provider.SynthesizeStream(t.Context(), requests, func(tts.Audio) error { return nil }); err == nil {
		t.Error("streaming mp3 should be refused")
	}
}
