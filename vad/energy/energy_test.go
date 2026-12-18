package energy

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

func constantPCM(value int16, samples int) []byte {
	data := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		binary.LittleEndian.PutUint16(data[i*2:], uint16(value))
	}
	return data
}

func TestNewValidatesThreshold(t *testing.T) {
	for _, threshold := range []float64{-0.1, 1.5} {
		if _, err := New(Config{Threshold: threshold}); err == nil {
			t.Fatalf("expected threshold %f to be rejected", threshold)
		}
	}
	detector, err := New(Config{})
	if err != nil || detector.threshold != DefaultThreshold {
		t.Fatalf("expected default threshold, got %v / %v", detector, err)
	}
}

func TestDetectClassifiesByRMS(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	detector, err := New(Config{Threshold: 0.1, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	loud, err := detector.Detect(context.Background(), audio.Frame{Data: constantPCM(16384, 160)})
	if err != nil {
		t.Fatal(err)
	}
	if !loud.IsSpeech || loud.Confidence != 1 || loud.Energy < 0.49 || !loud.DetectedAt.Equal(now) {
		t.Fatalf("unexpected loud result %+v", loud)
	}
	quiet, _ := detector.Detect(context.Background(), audio.Frame{Data: constantPCM(328, 160)})
	if quiet.IsSpeech || quiet.Confidence <= 0 || quiet.Confidence >= 1 {
		t.Fatalf("unexpected quiet result %+v", quiet)
	}
	silent, _ := detector.Detect(context.Background(), audio.Frame{Data: constantPCM(0, 160)})
	if silent.IsSpeech || silent.Confidence != 0 {
		t.Fatalf("unexpected silent result %+v", silent)
	}
}

func TestDetectFallsBackToFrameEnergyWithoutData(t *testing.T) {
	detector, _ := New(Config{Threshold: 0.5})
	result, _ := detector.Detect(context.Background(), audio.Frame{Energy: 0.9})
	if !result.IsSpeech || result.Energy != 0.9 {
		t.Fatalf("expected frame energy to be used, got %+v", result)
	}
}

func TestDetectHonoursCancellation(t *testing.T) {
	detector, _ := New(Config{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := detector.Detect(ctx, audio.Frame{}); err == nil {
		t.Fatal("expected cancelled context to fail detection")
	}
}
