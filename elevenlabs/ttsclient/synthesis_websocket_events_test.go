package ttsclient

import (
	"strings"
	"testing"
)

func TestDecodeWebSocketEventVariants(t *testing.T) {
	param := "voice_id"
	tests := []struct {
		name    string
		payload string
		assert  func(*testing.T, WebSocketEvent)
	}{
		{
			name: "audio", payload: `{"audio":"AQI=","alignment":{"chars":["H"]}}`,
			assert: func(t *testing.T, event WebSocketEvent) {
				audio, ok := event.(*WebSocketAudioEvent)
				if !ok || string(audio.Audio) != string([]byte{1, 2}) || audio.Alignment == nil {
					t.Fatalf("unexpected audio variant: %#v", event)
				}
			},
		},
		{
			name: "final audio for turn", payload: `{"is_final_audio_for_turn":true}`,
			assert: func(t *testing.T, event WebSocketEvent) {
				final, ok := event.(*WebSocketFinalAudioForTurnEvent)
				if !ok || !final.IsFinalAudioForTurn {
					t.Fatalf("unexpected final-audio-for-turn variant: %#v", event)
				}
			},
		},
		{
			name: "final", payload: `{"is_final":true}`,
			assert: func(t *testing.T, event WebSocketEvent) {
				final, ok := event.(*WebSocketFinalEvent)
				if !ok || !final.IsFinal {
					t.Fatalf("unexpected final variant: %#v", event)
				}
			},
		},
		{
			name: "error", payload: `{"message":"invalid voice","error":"invalid_voice","code":1008,"param":"voice_id"}`,
			assert: func(t *testing.T, event WebSocketEvent) {
				protocolError, ok := event.(*WebSocketError)
				if !ok || protocolError.Message != "invalid voice" || protocolError.Identifier != "invalid_voice" || protocolError.Code != 1008 || protocolError.Param == nil || *protocolError.Param != param {
					t.Fatalf("unexpected error variant: %#v", event)
				}
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event, skip, err := decodeWebSocketEvent([]byte(test.payload))
			if err != nil || skip {
				t.Fatalf("decode event: skip=%v err=%v", skip, err)
			}
			test.assert(t, event)
		})
	}
}

func TestDecodeWebSocketEventRejectsMultipleVariants(t *testing.T) {
	_, _, err := decodeWebSocketEvent([]byte(`{"audio":"AQI=","is_final_audio_for_turn":true}`))
	if err == nil || !strings.Contains(err.Error(), "matches 2 event variants") {
		t.Fatalf("expected one-of error, got %v", err)
	}
}
