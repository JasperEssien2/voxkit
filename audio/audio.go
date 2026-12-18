// Package audio holds the provider-neutral audio types shared by every voxkit
// capability, plus small PCM16 helpers. Unless stated otherwise audio is
// signed 16-bit little-endian PCM ("linear16").
package audio

import (
	"encoding/binary"
	"math"
	"time"
)

// PCM16BytesPerSample is the size of one signed 16-bit sample.
const PCM16BytesPerSample = 2

const pcm16FullScale = 32768.0

// Frame is one small chunk of captured audio, typically 10-40ms long.
//
// SampleRate and Channels may be zero when the producer and consumer agree on
// the format out of band; providers validate them only when they are set.
type Frame struct {
	// Sequence is a caller-assigned, monotonically increasing frame number.
	Sequence int64
	// Data is the raw audio payload.
	Data       []byte
	SampleRate int
	Channels   int
	// Duration is the wall-clock length of Data.
	Duration time.Duration
	// Energy is an optional loudness measure, usually PCM16RMS(Data).
	Energy float64
	// CapturedAt is when the first sample in Data was captured.
	CapturedAt time.Time
}

// PCM16Duration returns how long byteCount bytes of PCM16 audio last at the
// given sample rate and channel count. It returns zero for invalid formats.
func PCM16Duration(byteCount, sampleRate, channels int) time.Duration {
	if byteCount <= 0 || sampleRate <= 0 {
		return 0
	}
	if channels <= 0 {
		channels = 1
	}
	bytesPerSecond := sampleRate * channels * PCM16BytesPerSample
	return time.Duration(byteCount) * time.Second / time.Duration(bytesPerSecond)
}

// PCM16Bytes returns the number of PCM16 bytes needed to hold duration of
// audio, rounded down to a whole sample frame.
func PCM16Bytes(duration time.Duration, sampleRate, channels int) int {
	if duration <= 0 || sampleRate <= 0 {
		return 0
	}
	if channels <= 0 {
		channels = 1
	}
	samples := int(duration * time.Duration(sampleRate) / time.Second)
	return samples * channels * PCM16BytesPerSample
}

// PCM16RMS returns the root-mean-square amplitude of PCM16 audio normalized to
// roughly [0, 1]. A trailing odd byte is ignored. Empty input returns zero.
func PCM16RMS(data []byte) float64 {
	samples := len(data) / PCM16BytesPerSample
	if samples == 0 {
		return 0
	}
	var sumSquares float64
	for i := 0; i < samples; i++ {
		sample := float64(int16(binary.LittleEndian.Uint16(data[i*PCM16BytesPerSample:]))) / pcm16FullScale
		sumSquares += sample * sample
	}
	return math.Sqrt(sumSquares / float64(samples))
}

// Concat joins the payloads of frames into one buffer.
func Concat(frames []Frame) []byte {
	size := 0
	for _, frame := range frames {
		size += len(frame.Data)
	}
	data := make([]byte, 0, size)
	for _, frame := range frames {
		data = append(data, frame.Data...)
	}
	return data
}

// Span returns the wall-clock time covered by frames. When frames carry
// capture timestamps the span runs from the first frame's start to the last
// frame's end; otherwise frame durations are summed.
func Span(frames []Frame) time.Duration {
	if len(frames) == 0 {
		return 0
	}
	first, last := frames[0], frames[len(frames)-1]
	started := first.CapturedAt
	ended := last.CapturedAt.Add(nonNegative(last.Duration))
	if started.IsZero() || ended.Before(started) {
		var total time.Duration
		for _, frame := range frames {
			total += nonNegative(frame.Duration)
		}
		return total
	}
	return ended.Sub(started)
}

// TrimToDuration keeps the newest frames whose summed duration fits within
// maxDuration. It returns nil when maxDuration is not positive.
func TrimToDuration(frames []Frame, maxDuration time.Duration) []Frame {
	if maxDuration <= 0 || len(frames) == 0 {
		return nil
	}
	var total time.Duration
	for i := len(frames) - 1; i >= 0; i-- {
		total += nonNegative(frames[i].Duration)
		if total > maxDuration {
			return append([]Frame(nil), frames[i+1:]...)
		}
	}
	return frames
}

func nonNegative(duration time.Duration) time.Duration {
	if duration > 0 {
		return duration
	}
	return 0
}
