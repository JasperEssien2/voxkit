package ttsclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTextToSpeechWebSocketUsesSingleContextProtocol(t *testing.T) {
	serverErr := make(chan error, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/v1/text-to-speech/voice-1/stream-input" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.URL.Query().Get("model_id") != "eleven_flash_v2_5" || r.URL.Query().Get("output_format") != "pcm_16000" {
			t.Errorf("unexpected query: %v", r.URL.Query())
		}
		if r.Header.Get("xi-api-key") != "test-key" {
			t.Errorf("unexpected headers: %v", r.Header)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		for _, expectedText := range []string{" ", "Hello", " "} {
			var request TextToSpeechWebSocketRequest
			if err := conn.ReadJSON(&request); err != nil {
				serverErr <- err
				return
			}
			if request.Text != expectedText {
				t.Errorf("expected text %q, got %#v", expectedText, request)
			}
		}
		if err := conn.WriteJSON(map[string]any{"audio": "AQI="}); err != nil {
			serverErr <- err
			return
		}
		if err := conn.WriteJSON(map[string]any{"isFinal": true}); err != nil {
			serverErr <- err
			return
		}
		var closeMessage TextToSpeechWebSocketRequest
		if err := conn.ReadJSON(&closeMessage); err != nil {
			serverErr <- err
			return
		}
		if closeMessage.Text != "" {
			t.Errorf("unexpected close message: %#v", closeMessage)
		}
	}))
	defer server.Close()

	client := newWebSocketTestClient(t, server.URL+"/proxy", "eleven_flash_v2_5")
	stream, err := client.ConnectTextToSpeechWebSocket(t.Context(), nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := stream.Send(t.Context(), TextToSpeechWebSocketRequest{Text: "Hello", Flush: true}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := stream.KeepAlive(t.Context()); err != nil {
		t.Fatalf("keep alive: %v", err)
	}
	assertWebSocketEvents(t, stream.Events(), stream.Errors())
	if err := stream.Close(); err != nil && !strings.Contains(err.Error(), "close sent") {
		t.Fatalf("close: %v", err)
	}
	assertNoServerError(t, serverErr)
}

func TestTextToSpeechWebSocketRejectsV3(t *testing.T) {
	client := newWebSocketTestClient(t, "http://example.com", "eleven_flash_v2_5")
	_, err := client.ConnectTextToSpeechWebSocket(context.Background(), &TextToSpeechWebSocketOptions{ModelID: "eleven_v3"})
	if err == nil || !strings.Contains(err.Error(), "text-to-dialogue") {
		t.Fatalf("expected model error, got %v", err)
	}
}

func newWebSocketTestClient(t *testing.T, baseURL, model string) *Client {
	t.Helper()
	client, err := NewClient(Config{
		APIKey: "test-key", BaseURL: baseURL, VoiceID: "voice-1", ModelID: model, OutputFormat: OutputFormatPCM16000,
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func assertWebSocketEvents(t *testing.T, events <-chan WebSocketEvent, errors <-chan error) {
	t.Helper()
	for index := range 2 {
		select {
		case event := <-events:
			if index == 0 {
				audio, ok := event.(*WebSocketAudioEvent)
				if !ok || string(audio.Audio) != string([]byte{1, 2}) {
					t.Fatalf("unexpected audio event: %#v", event)
				}
			}
			if index == 1 {
				final, ok := event.(*WebSocketFinalEvent)
				if !ok || !final.IsFinal {
					t.Fatalf("unexpected final event: %#v", event)
				}
			}
		case err := <-errors:
			t.Fatalf("websocket error: %v", err)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for websocket event")
		}
	}
}

func assertNoServerError(t *testing.T, errors <-chan error) {
	t.Helper()
	select {
	case err := <-errors:
		t.Fatalf("websocket server: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
}
