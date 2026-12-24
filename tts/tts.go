// Package tts defines the provider-neutral text-to-speech contract.
//
// Two shapes are offered so callers can depend on exactly what they use:
//
//   - Synthesizer: one-shot text to a complete audio buffer.
//   - StreamSynthesizer: a long-lived stream that turns a channel of Requests
//     into incremental Audio chunks, keeping one provider connection open
//     and supporting mid-utterance cancellation (barge-in) via Request.Clear.
//
// Providers that publish a voice catalog also implement VoiceLister.
//
// Implementations live in sub-packages: tts/deepgram and tts/elevenlabs.
// The tts/ttstest package provides a scriptable fake for tests.
package tts

import (
	"context"
	"fmt"
	"time"
)

// Synthesizer converts one complete text into audio.
type Synthesizer interface {
	Synthesize(ctx context.Context, text string) ([]byte, error)
}

// StreamSynthesizer converts a stream of text requests into audio chunks.
//
// Requests are synthesized serially. For every request the implementation
// emits zero or more Audio chunks followed by exactly one Audio with
// Finalized set (and Cleared set when the request was abandoned through its
// Clear channel). SynthesizeStream returns nil when requestsCh is closed,
// ctx.Err() on cancellation, and an error otherwise; use IsRetryable to decide
// whether to reconnect.
type StreamSynthesizer interface {
	SynthesizeStream(ctx context.Context, requestsCh <-chan Request, emit func(Audio) error) error
}

// Provider is implemented by synthesizers that support both shapes.
type Provider interface {
	Synthesizer
	StreamSynthesizer
}

// Request is one piece of text to synthesize.
type Request struct {
	Text      string
	CreatedAt time.Time
	// Clear is closed when the current synthesis should be abandoned while the
	// underlying streaming connection remains available for the next request.
	// A nil channel means the request cannot be cleared.
	Clear <-chan struct{}
}

// Audio is one chunk of synthesized audio, or the terminal marker of a request.
type Audio struct {
	// Sequence increases with every audio chunk on a stream. A terminal
	// marker repeats the sequence of the last chunk.
	Sequence int64
	Data     []byte
	// Text is the request text this audio was synthesized from.
	Text      string
	Duration  time.Duration
	CreatedAt time.Time
	// Finalized marks the end of the request; it carries no audio.
	Finalized bool
	// Cleared reports that the request was abandoned through Request.Clear.
	Cleared bool
}

// ValidateStreamArgs checks the arguments every SynthesizeStream
// implementation requires.
func ValidateStreamArgs(ctx context.Context, requestsCh <-chan Request, emit func(Audio) error) error {
	if ctx == nil {
		return fmt.Errorf("synthesis context is required")
	}
	if requestsCh == nil {
		return fmt.Errorf("synthesis request stream is required")
	}
	if emit == nil {
		return fmt.Errorf("streaming audio emitter is required")
	}
	return nil
}
