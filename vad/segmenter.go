package vad

import (
	"context"
	"fmt"

	"github.com/JasperEssien2/voxkit/audio"
)

// Segmenter runs a Detector over frames and feeds the decisions to a
// TurnDetector. Use one Segmenter per audio stream.
type Segmenter struct {
	detector      Detector
	turns         *TurnDetector
	onDetectError func(audio.Frame, error)
}

// SegmenterOption customizes a Segmenter.
type SegmenterOption func(*Segmenter)

// WithDetectErrorHandler makes the Segmenter skip frames whose detection
// fails, reporting each failure to handler, instead of stopping.
func WithDetectErrorHandler(handler func(frame audio.Frame, err error)) SegmenterOption {
	return func(s *Segmenter) { s.onDetectError = handler }
}

// NewSegmenter combines detector with a TurnDetector built from config.
func NewSegmenter(detector Detector, config TurnConfig, options ...SegmenterOption) (*Segmenter, error) {
	if detector == nil {
		return nil, fmt.Errorf("vad detector is required")
	}
	turns, err := NewTurnDetector(config)
	if err != nil {
		return nil, err
	}
	segmenter := &Segmenter{detector: detector, turns: turns}
	for _, option := range options {
		if option != nil {
			option(segmenter)
		}
	}
	return segmenter, nil
}

// Turns exposes the underlying TurnDetector.
func (s *Segmenter) Turns() *TurnDetector { return s.turns }

// Process classifies one frame and returns the turn events it triggered.
func (s *Segmenter) Process(ctx context.Context, frame audio.Frame) ([]Event, error) {
	result, err := s.detector.Detect(ctx, frame)
	if err != nil {
		return nil, fmt.Errorf("detect voice activity: %w", err)
	}
	return s.turns.Push(frame, result.IsSpeech), nil
}

// Flush ends the stream and returns the closing events of the active turn.
func (s *Segmenter) Flush() []Event { return s.turns.Flush() }

// Run processes frames until the channel closes (flushing the final turn and
// returning nil), ctx is cancelled (returning ctx.Err() without flushing), or
// emit fails. A detection error stops Run unless WithDetectErrorHandler was
// supplied.
func (s *Segmenter) Run(ctx context.Context, frames <-chan audio.Frame, emit func(Event) error) error {
	if frames == nil {
		return fmt.Errorf("audio frame stream is required")
	}
	if emit == nil {
		return fmt.Errorf("vad event emitter is required")
	}
	emitAll := func(events []Event) error {
		for _, event := range events {
			if err := emit(event); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok := <-frames:
			if !ok {
				return emitAll(s.Flush())
			}
			events, err := s.Process(ctx, frame)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if s.onDetectError == nil {
					return err
				}
				s.onDetectError(frame, err)
				continue
			}
			if err := emitAll(events); err != nil {
				return err
			}
		}
	}
}
