package audio

import (
	"testing"
	"time"
)

func TestNewFramerValidatesConfig(t *testing.T) {
	invalid := []FramerConfig{
		{},
		{SampleRate: 16000, Channels: -1},
		{SampleRate: 16000, FrameSamples: -1},
		{SampleRate: 16000, FrameDuration: -time.Millisecond},
		{SampleRate: 10, FrameDuration: time.Millisecond},
	}
	for _, config := range invalid {
		if _, err := NewFramer(config); err == nil {
			t.Fatalf("expected config %+v to be rejected", config)
		}
	}
}

func TestFramerDefaultsTo32msMonoFrames(t *testing.T) {
	framer, err := NewFramer(FramerConfig{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	if framer.FrameBytes() != 1024 || framer.FrameDuration() != 32*time.Millisecond {
		t.Fatalf("unexpected frame size %d bytes / %s", framer.FrameBytes(), framer.FrameDuration())
	}
}

func TestFramerSplitsAndBuffersAcrossPushes(t *testing.T) {
	framer, err := NewFramer(FramerConfig{SampleRate: 16000, FrameSamples: 4})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	frameDuration := framer.FrameDuration()

	// 12 bytes: one full 8-byte frame plus 4 pending bytes.
	frames := framer.Push([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, start)
	if len(frames) != 1 || framer.Pending() != 4 {
		t.Fatalf("expected one frame and 4 pending bytes, got %d frames / %d pending", len(frames), framer.Pending())
	}
	first := frames[0]
	if string(first.Data) != string([]byte{1, 2, 3, 4, 5, 6, 7, 8}) || first.Sequence != 1 ||
		first.SampleRate != 16000 || first.Channels != 1 || first.Duration != frameDuration || !first.CapturedAt.Equal(start) {
		t.Fatalf("unexpected first frame %+v", first)
	}

	// The pending bytes keep their original capture time.
	frames = framer.Push([]byte{13, 14, 15, 16, 17, 18}, start.Add(time.Second))
	if len(frames) != 1 || framer.Pending() != 2 {
		t.Fatalf("expected one frame and 2 pending bytes, got %d frames / %d pending", len(frames), framer.Pending())
	}
	second := frames[0]
	if string(second.Data) != string([]byte{9, 10, 11, 12, 13, 14, 15, 16}) || second.Sequence != 2 ||
		!second.CapturedAt.Equal(start.Add(frameDuration)) {
		t.Fatalf("unexpected second frame %+v", second)
	}
}

func TestFramerFrameDataIsNotAliased(t *testing.T) {
	framer, _ := NewFramer(FramerConfig{SampleRate: 16000, FrameSamples: 1})
	input := []byte{1, 2}
	frames := framer.Push(input, time.Time{})
	input[0] = 9
	if frames[0].Data[0] != 1 {
		t.Fatal("frame data must not alias the caller's buffer")
	}
}

func TestFramerFlush(t *testing.T) {
	framer, _ := NewFramer(FramerConfig{SampleRate: 16000, FrameSamples: 4})
	if framer.Flush(true) != nil {
		t.Fatal("flushing an empty framer should return nil")
	}

	framer.Push([]byte{1, 2, 3}, time.Time{})
	frames := framer.Flush(false)
	if len(frames) != 1 || string(frames[0].Data) != string([]byte{1, 2}) {
		t.Fatalf("unpadded flush should drop the incomplete sample, got %+v", frames)
	}
	if framer.Pending() != 0 {
		t.Fatal("flush should clear pending bytes")
	}

	framer.Push([]byte{1, 2}, time.Time{})
	frames = framer.Flush(true)
	if len(frames) != 1 || len(frames[0].Data) != framer.FrameBytes() || frames[0].Duration != framer.FrameDuration() {
		t.Fatalf("padded flush should produce a full frame, got %+v", frames)
	}

	framer.Push([]byte{1}, time.Time{})
	if got := framer.Flush(false); got != nil {
		t.Fatalf("a lone partial sample should not produce a frame, got %+v", got)
	}
}

func TestFramerStereoFrameSize(t *testing.T) {
	framer, err := NewFramer(FramerConfig{SampleRate: 8000, Channels: 2, FrameDuration: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	// 80 samples per channel * 2 channels * 2 bytes.
	if framer.FrameBytes() != 320 || framer.FrameDuration() != 10*time.Millisecond {
		t.Fatalf("unexpected stereo frame %d bytes / %s", framer.FrameBytes(), framer.FrameDuration())
	}
}
