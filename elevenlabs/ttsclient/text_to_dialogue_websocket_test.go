package ttsclient

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestTextToDialogueWebSocketUsesSingleContextProtocol(t *testing.T) {
	serverErr := make(chan error, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/v1/text-to-dialogue/stream-input" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		var initialization struct {
			Voices []string `json:"voices"`
		}
		if err := conn.ReadJSON(&initialization); err != nil {
			serverErr <- err
			return
		}
		if len(initialization.Voices) != 1 || initialization.Voices[0] != "voice-1" {
			t.Errorf("unexpected initialization: %#v", initialization)
		}
		var request TextToDialogueWebSocketRequest
		if err := conn.ReadJSON(&request); err != nil {
			serverErr <- err
			return
		}
		if len(request.Inputs) != 1 || request.Inputs[0].Text != "[softly] I am listening." || request.Inputs[0].NewTurn || !request.Flush {
			t.Errorf("unexpected request: %#v", request)
		}
		var keepAlive map[string]any
		if err := conn.ReadJSON(&keepAlive); err != nil {
			serverErr <- err
			return
		}
		if keepAlive["keep_alive"] != true {
			t.Errorf("unexpected keepalive: %#v", keepAlive)
		}
		if err := conn.WriteJSON(map[string]any{"audio": "AQI="}); err != nil {
			serverErr <- err
			return
		}
		if err := conn.WriteJSON(map[string]any{"is_final_audio_for_turn": true}); err != nil {
			serverErr <- err
			return
		}
		var closeMessage map[string]any
		if err := conn.ReadJSON(&closeMessage); err != nil {
			serverErr <- err
			return
		}
		if closeMessage["close_socket"] != true {
			t.Errorf("unexpected close message: %#v", closeMessage)
		}
	}))
	defer server.Close()

	client := newWebSocketTestClient(t, server.URL+"/proxy", "eleven_v3_conversational")
	stream, err := client.ConnectTextToDialogueWebSocket(t.Context(), nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := stream.Send(t.Context(), TextToDialogueWebSocketRequest{
		Inputs: []DialogueInput{{Text: "[softly] I am listening.", VoiceID: "voice-1"}}, Flush: true,
	}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := stream.KeepAlive(t.Context()); err != nil {
		t.Fatalf("keep alive: %v", err)
	}
	select {
	case event := <-stream.Events():
		audio, ok := event.(*WebSocketAudioEvent)
		if !ok || string(audio.Audio) != string([]byte{1, 2}) {
			t.Fatalf("unexpected audio event: %#v", event)
		}
	case err := <-stream.Errors():
		t.Fatalf("websocket error: %v", err)
	}
	select {
	case event := <-stream.Events():
		final, ok := event.(*WebSocketFinalAudioForTurnEvent)
		if !ok || !final.IsFinalAudioForTurn {
			t.Fatalf("unexpected final-audio-for-turn event: %#v", event)
		}
	case err := <-stream.Errors():
		t.Fatalf("websocket error: %v", err)
	}
	if err := stream.Close(); err != nil && !strings.Contains(err.Error(), "close sent") {
		t.Fatalf("close: %v", err)
	}
	assertNoServerError(t, serverErr)
}

func TestTextToDialogueWebSocketRejectsNonV3Model(t *testing.T) {
	client := newWebSocketTestClient(t, "http://example.com", "eleven_v3_conversational")
	_, err := client.ConnectTextToDialogueWebSocket(t.Context(), &TextToDialogueWebSocketOptions{ModelID: "eleven_flash_v2_5"})
	if err == nil || !strings.Contains(err.Error(), "requires an eleven_v3 model") {
		t.Fatalf("expected model error, got %v", err)
	}
}
