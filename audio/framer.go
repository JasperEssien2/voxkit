package audio

import (
	"fmt"
	"time"
)

const (
	defaultFrameDuration = 32 * time.Millisecond
)

// FramerConfig describes the fixed-size frames a Framer produces.
type FramerConfig struct {
	SampleRate int
	// Channels defaults to 1.
	Channels int
	// FrameSamples is the number of samples per channel in each frame. Silero
	// VAD, for example, needs 512 samples at 16 kHz. When zero, FrameDuration
	// is used instead.
	FrameSamples int
	// FrameDuration is used when FrameSamples is zero. Defaults to 32ms.
	FrameDuration time.Duration
}

// Framer re-chunks an arbitrary PCM16 byte stream into fixed-size frames.
// Network transports rarely deliver audio in the exact window a VAD model
// expects; a Framer buffers the remainder between pushes. It is not safe for
// concurrent use.
type Framer struct {
	sampleRate int
	channels   int
	frameBytes int
	duration   time.Duration
	pending    []byte
	pendingAt  time.Time
	sequence   int64
}

// NewFramer validates config and returns a Framer.
func NewFramer(config FramerConfig) (*Framer, error) {
	if config.SampleRate <= 0 {
		return nil, fmt.Errorf("framer sample rate must be positive")
	}
	if config.Channels == 0 {
		config.Channels = 1
	}
	if config.Channels < 0 {
		return nil, fmt.Errorf("framer channels must be positive")
	}
	if config.FrameSamples < 0 || config.FrameDuration < 0 {
		return nil, fmt.Errorf("framer frame size cannot be negative")
	}
	samples := config.FrameSamples
	if samples == 0 {
		duration := config.FrameDuration
		if duration == 0 {
			duration = defaultFrameDuration
		}
		samples = int(duration * time.Duration(config.SampleRate) / time.Second)
	}
	if samples <= 0 {
		return nil, fmt.Errorf("framer frame must contain at least one sample")
	}
	frameBytes := samples * config.Channels * PCM16BytesPerSample
	return &Framer{
		sampleRate: config.SampleRate,
		channels:   config.Channels,
		frameBytes: frameBytes,
		duration:   PCM16Duration(frameBytes, config.SampleRate, config.Channels),
	}, nil
}

// FrameBytes returns the size of every frame the Framer emits.
func (f *Framer) FrameBytes() int { return f.frameBytes }

// FrameDuration returns the duration of every frame the Framer emits.
func (f *Framer) FrameDuration() time.Duration { return f.duration }

// Pending returns the number of buffered bytes that do not yet fill a frame.
func (f *Framer) Pending() int { return len(f.pending) }

// Push appends data captured at capturedAt and returns every complete frame.
// Frames carry sequence numbers, format, duration, RMS energy and capture
// times derived from capturedAt and their position in the stream.
func (f *Framer) Push(data []byte, capturedAt time.Time) []Frame {
	if len(data) == 0 {
		return nil
	}
	if len(f.pending) == 0 {
		f.pendingAt = capturedAt
	}
	f.pending = append(f.pending, data...)
	var frames []Frame
	for len(f.pending) >= f.frameBytes {
		chunk := append([]byte(nil), f.pending[:f.frameBytes]...)
		frames = append(frames, f.frame(chunk))
		f.pending = f.pending[f.frameBytes:]
		if !f.pendingAt.IsZero() {
			f.pendingAt = f.pendingAt.Add(f.duration)
		}
	}
	if len(f.pending) == 0 {
		f.pending = nil
	}
	return frames
}

// Flush returns any buffered partial frame, zero-padded to the full frame size
// when pad is true. Without padding the final frame may be shorter (but always
// holds whole samples). It returns nil when nothing is buffered.
func (f *Framer) Flush(pad bool) []Frame {
	if len(f.pending) == 0 {
		return nil
	}
	sampleFrame := f.channels * PCM16BytesPerSample
	chunk := append([]byte(nil), f.pending[:len(f.pending)-len(f.pending)%sampleFrame]...)
	f.pending = nil
	if pad {
		chunk = append(chunk, make([]byte, f.frameBytes-len(chunk))...)
	}
	if len(chunk) == 0 {
		return nil
	}
	return []Frame{f.frame(chunk)}
}

func (f *Framer) frame(data []byte) Frame {
	f.sequence++
	return Frame{
		Sequence:   f.sequence,
		Data:       data,
		SampleRate: f.sampleRate,
		Channels:   f.channels,
		Duration:   PCM16Duration(len(data), f.sampleRate, f.channels),
		Energy:     PCM16RMS(data),
		CapturedAt: f.pendingAt,
	}
}
