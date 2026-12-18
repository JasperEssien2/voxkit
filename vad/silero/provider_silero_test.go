//go:build silero

package silero

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/JasperEssien2/voxkit/audio"
)

// These tests need ONNX Runtime and a model file. Run with, for example:
//
//	VOXKIT_SILERO_MODEL=/path/silero_vad.onnx go test -tags silero ./vad/silero
func newTestProvider(t *testing.T) *Provider {
	t.Helper()
	modelPath := os.Getenv("VOXKIT_SILERO_MODEL")
	if modelPath == "" {
		t.Skip("VOXKIT_SILERO_MODEL is not set")
	}
	provider, err := NewProvider(DefaultConfig(modelPath))
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	return provider
}

func TestSileroClassifiesSilenceAsNonSpeech(t *testing.T) {
	provider := newTestProvider(t)
	silence := make([]byte, 512*2)
	for range 5 {
		result, err := provider.Detect(context.Background(), audio.Frame{Data: silence, SampleRate: 16000, Channels: 1})
		if err != nil {
			t.Fatalf("detect: %v", err)
		}
		if result.IsSpeech || result.Confidence < 0 || result.Confidence > 1 || result.DetectedAt.IsZero() {
			t.Fatalf("unexpected silence result %+v", result)
		}
	}
	if err := provider.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func TestSileroValidatesFrames(t *testing.T) {
	provider := newTestProvider(t)
	tests := []struct {
		name  string
		frame audio.Frame
		want  string
	}{
		{name: "window size", frame: audio.Frame{Data: make([]byte, 100)}, want: "expected 512 PCM samples"},
		{name: "stereo", frame: audio.Frame{Data: make([]byte, 1024), Channels: 2}, want: "mono"},
		{name: "sample rate", frame: audio.Frame{Data: make([]byte, 1024), SampleRate: 8000}, want: "sample rate mismatch"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := provider.Detect(context.Background(), test.frame); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestSileroRejectsInvalidConfig(t *testing.T) {
	if _, err := NewProvider(Config{ModelPath: "model.onnx", SampleRate: 44100}); err == nil {
		t.Fatal("expected invalid config to be rejected")
	}
}
