package audio

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func pcm16(samples ...int16) []byte {
	data := make([]byte, len(samples)*PCM16BytesPerSample)
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(data[i*2:], uint16(sample))
	}
	return data
}

func TestPCM16Duration(t *testing.T) {
	tests := []struct {
		name                  string
		bytes, rate, channels int
		want                  time.Duration
	}{
		{name: "one second mono 16k", bytes: 32000, rate: 16000, channels: 1, want: time.Second},
		{name: "32ms mono 16k", bytes: 1024, rate: 16000, channels: 1, want: 32 * time.Millisecond},
		{name: "stereo halves duration", bytes: 32000, rate: 16000, channels: 2, want: 500 * time.Millisecond},
		{name: "zero channels treated as mono", bytes: 32000, rate: 16000, channels: 0, want: time.Second},
		{name: "invalid rate", bytes: 32000, rate: 0, channels: 1, want: 0},
		{name: "empty", bytes: 0, rate: 16000, channels: 1, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := PCM16Duration(test.bytes, test.rate, test.channels); got != test.want {
				t.Fatalf("PCM16Duration = %s, want %s", got, test.want)
			}
		})
	}
}

func TestPCM16BytesRoundTripsDuration(t *testing.T) {
	bytes := PCM16Bytes(32*time.Millisecond, 16000, 1)
	if bytes != 1024 {
		t.Fatalf("PCM16Bytes = %d, want 1024", bytes)
	}
	if got := PCM16Duration(bytes, 16000, 1); got != 32*time.Millisecond {
		t.Fatalf("round trip duration = %s", got)
	}
	if PCM16Bytes(-time.Second, 16000, 1) != 0 || PCM16Bytes(time.Second, 0, 1) != 0 {
		t.Fatal("invalid input should return zero bytes")
	}
}

func TestPCM16RMS(t *testing.T) {
	if got := PCM16RMS(nil); got != 0 {
		t.Fatalf("empty RMS = %f", got)
	}
	if got := PCM16RMS(pcm16(0, 0, 0)); got != 0 {
		t.Fatalf("silence RMS = %f", got)
	}
	full := PCM16RMS(pcm16(math.MinInt16, math.MinInt16))
	if math.Abs(full-1) > 1e-9 {
		t.Fatalf("full-scale RMS = %f, want 1", full)
	}
	half := PCM16RMS(pcm16(16384, -16384))
	if math.Abs(half-0.5) > 1e-9 {
		t.Fatalf("half-scale RMS = %f, want 0.5", half)
	}
	// A trailing odd byte is ignored rather than misread.
	if got := PCM16RMS(append(pcm16(16384, -16384), 0x7f)); math.Abs(got-0.5) > 1e-9 {
		t.Fatalf("odd-length RMS = %f, want 0.5", got)
	}
}

func TestConcat(t *testing.T) {
	got := Concat([]Frame{{Data: []byte{1, 2}}, {Data: nil}, {Data: []byte{3}}})
	if string(got) != string([]byte{1, 2, 3}) {
		t.Fatalf("Concat = %v", got)
	}
}

func TestSpanUsesTimestampsWhenAvailable(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	frames := []Frame{
		{CapturedAt: start, Duration: 100 * time.Millisecond},
		// A gap between frames is part of the wall-clock span.
		{CapturedAt: start.Add(300 * time.Millisecond), Duration: 100 * time.Millisecond},
	}
	if got := Span(frames); got != 400*time.Millisecond {
		t.Fatalf("Span = %s, want 400ms", got)
	}
}

func TestSpanFallsBackToSummedDurations(t *testing.T) {
	frames := []Frame{{Duration: 100 * time.Millisecond}, {Duration: 50 * time.Millisecond}, {Duration: -time.Second}}
	if got := Span(frames); got != 150*time.Millisecond {
		t.Fatalf("Span = %s, want 150ms", got)
	}
	if Span(nil) != 0 {
		t.Fatal("empty span should be zero")
	}
}

func TestTrimToDurationKeepsNewestFrames(t *testing.T) {
	frames := []Frame{
		{Sequence: 1, Duration: 100 * time.Millisecond},
		{Sequence: 2, Duration: 100 * time.Millisecond},
		{Sequence: 3, Duration: 100 * time.Millisecond},
	}
	trimmed := TrimToDuration(frames, 250*time.Millisecond)
	if len(trimmed) != 2 || trimmed[0].Sequence != 2 || trimmed[1].Sequence != 3 {
		t.Fatalf("unexpected trimmed frames %+v", trimmed)
	}
	if got := TrimToDuration(frames, time.Second); len(got) != 3 {
		t.Fatalf("frames within the limit should be kept, got %d", len(got))
	}
	if TrimToDuration(frames, 0) != nil {
		t.Fatal("a zero limit should drop every frame")
	}
}

func TestPCM16ToWAV(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	wav, err := PCM16ToWAV(pcm, 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(wav) != 44+len(pcm) || string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || string(wav[36:40]) != "data" {
		t.Fatalf("unexpected wav layout: %q", wav[:44])
	}
	if got := binary.LittleEndian.Uint32(wav[4:]); got != uint32(len(wav)-8) {
		t.Fatalf("riff size = %d, want %d", got, len(wav)-8)
	}
	if rate := binary.LittleEndian.Uint32(wav[24:]); rate != 16000 {
		t.Fatalf("sample rate = %d", rate)
	}
	if byteRate := binary.LittleEndian.Uint32(wav[28:]); byteRate != 32000 {
		t.Fatalf("byte rate = %d", byteRate)
	}
	if string(wav[44:]) != string(pcm) {
		t.Fatal("pcm payload was altered")
	}
	if _, err := PCM16ToWAV([]byte{1, 2, 3}, 16000, 1); err == nil {
		t.Fatal("expected an error for a partial sample")
	}
	if _, err := PCM16ToWAV(pcm, 0, 1); err == nil {
		t.Fatal("expected an error for a zero sample rate")
	}
}
