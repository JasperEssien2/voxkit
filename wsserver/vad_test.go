package wsserver

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/vad"
)

func newVADServer(t *testing.T, config VADConfig) *testClient {
	t.Helper()
	handler, err := NewVADHandler(config)
	if err != nil {
		t.Fatal(err)
	}
	return dial(t, startServer(t, handler))
}

// closableDetector records Close calls so tests can check detector cleanup.
type closableDetector struct {
	vad.Detector
	closed *atomic.Bool
}

func (d closableDetector) Close() error {
	d.closed.Store(true)
	return nil
}

func TestVADReportsTurnEvents(t *testing.T) {
	var closed atomic.Bool
	options := *energyVAD()
	inner := options.NewDetector
	options.NewDetector = func() (vad.Detector, error) {
		detector, err := inner()
		return closableDetector{Detector: detector, closed: &closed}, err
	}
	client := newVADServer(t, VADConfig{VAD: options})
	if ready := client.expect(ServerReady); ready["capability"] != "vad" {
		t.Fatalf("unexpected ready %v", ready)
	}

	// Audio may arrive in arbitrary chunk sizes; 100ms chunks do not align
	// with the 32ms detector window.
	for range 4 {
		client.sendBinary(loud(100 * time.Millisecond))
	}
	for range 4 {
		client.sendBinary(quiet(100 * time.Millisecond))
	}
	messages := client.collectUntil("end_turn")
	if got := kinds(messages); !reflect.DeepEqual(got, []string{"speech_started", "pause", "end_turn"}) {
		t.Fatalf("unexpected events %v", got)
	}
	end := messages[2].json
	if end["speechDurationMs"].(float64) < 380 {
		t.Fatalf("unexpected speech duration %v", end)
	}

	client.send(ClientMessage{Type: ClientStop})
	client.expect(ServerDone)
	if code := client.expectClose(); code != websocket.CloseNormalClosure {
		t.Fatalf("expected a normal close, got %d", code)
	}
	waitFor(t, closed.Load, "the detector to be closed")
}

func TestVADStopFlushesActiveTurn(t *testing.T) {
	client := newVADServer(t, VADConfig{VAD: *energyVAD()})
	client.expect(ServerReady)
	// 330ms is not a whole number of 32ms windows; the remainder is padded.
	client.sendBinary(loud(330 * time.Millisecond))
	client.send(ClientMessage{Type: ClientStop})
	messages := client.collectUntil(ServerDone)
	if got := kinds(messages); !reflect.DeepEqual(got, []string{"speech_started", "end_turn", "done"}) {
		t.Fatalf("stop should flush the active turn, got %v", got)
	}
}

func TestVADFinalizeForcesTurnEnd(t *testing.T) {
	client := newVADServer(t, VADConfig{VAD: *energyVAD()})
	client.expect(ServerReady)
	client.sendBinary(loud(320 * time.Millisecond))
	client.send(ClientMessage{Type: ClientFinalize})
	client.expect("speech_started")
	client.expect("end_turn")
}

func TestVADDetectionErrorsAreReportedAndSkipped(t *testing.T) {
	var calls atomic.Int64
	options := VADOptions{
		Turns: testTurnConfig(),
		NewDetector: func() (vad.Detector, error) {
			return vad.DetectorFunc(func(ctx context.Context, frame audio.Frame) (vad.Result, error) {
				if calls.Add(1) == 1 {
					return vad.Result{}, errors.New("inference failed")
				}
				return vad.Result{IsSpeech: true}, nil
			}), nil
		},
	}
	client := newVADServer(t, VADConfig{VAD: options})
	client.expect(ServerReady)
	client.sendBinary(loud(320 * time.Millisecond))
	if message := client.expect(ServerError); message["fatal"] != false {
		t.Fatalf("detection errors must not be fatal: %v", message)
	}
	client.send(ClientMessage{Type: ClientStop})
	messages := client.collectUntil(ServerDone)
	if got := kinds(messages); !reflect.DeepEqual(got, []string{"speech_started", "end_turn", "done"}) {
		t.Fatalf("the remaining frames should still form a turn, got %v", got)
	}
}

func TestVADRejectsInvalidAudio(t *testing.T) {
	client := newVADServer(t, VADConfig{VAD: *energyVAD()})
	client.expect(ServerReady)
	client.sendBinary([]byte{1})
	client.expect(ServerError)
	client.send(ClientMessage{Type: ClientSpeak})
	client.expect(ServerError)
}

func TestVADHandlerValidation(t *testing.T) {
	if _, err := NewVADHandler(VADConfig{}); err == nil {
		t.Fatal("expected a missing detector factory to be rejected")
	}
	if _, err := NewVADHandler(VADConfig{VAD: VADOptions{NewDetector: energyVAD().NewDetector, FrameSamples: -1}}); err == nil {
		t.Fatal("expected negative frame samples to be rejected")
	}
	if _, err := NewVADHandler(VADConfig{VAD: *energyVAD(), Audio: AudioFormat{Channels: -1}}); err == nil {
		t.Fatal("expected an invalid audio format to be rejected")
	}
}

func TestVADOptionsFrameSamples(t *testing.T) {
	tests := []struct {
		options VADOptions
		format  AudioFormat
		want    int
	}{
		{VADOptions{}, AudioFormat{SampleRate: 16000}, 512},
		{VADOptions{}, AudioFormat{SampleRate: 8000}, 256},
		{VADOptions{}, AudioFormat{SampleRate: 48000}, 0},
		{VADOptions{FrameSamples: 160}, AudioFormat{SampleRate: 16000}, 160},
	}
	for _, test := range tests {
		if got := test.options.frameSamples(test.format); got != test.want {
			t.Fatalf("frameSamples(%+v, %+v) = %d, want %d", test.options, test.format, got, test.want)
		}
	}
}
