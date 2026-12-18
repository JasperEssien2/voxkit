package vad

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

// energyDecider treats frames with Energy >= 0.5 as speech and fails for
// sequences listed in failures.
func energyDecider(failures map[int64]error) DetectorFunc {
	return func(ctx context.Context, frame audio.Frame) (Result, error) {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if err := failures[frame.Sequence]; err != nil {
			return Result{}, err
		}
		return Result{IsSpeech: frame.Energy >= 0.5, Energy: frame.Energy}, nil
	}
}

func scriptedFrames(steps []step) []audio.Frame {
	frames := make([]audio.Frame, len(steps))
	for i, s := range steps {
		energy := 0.1
		if s.speech {
			energy = 0.9
		}
		frames[i] = audio.Frame{Sequence: int64(i + 1), Duration: s.duration, Energy: energy}
	}
	return frames
}

func feed(frames []audio.Frame) <-chan audio.Frame {
	ch := make(chan audio.Frame, len(frames))
	for _, frame := range frames {
		ch <- frame
	}
	close(ch)
	return ch
}

func newSegmenter(t *testing.T, detector Detector, options ...SegmenterOption) *Segmenter {
	t.Helper()
	config := conversationalConfig()
	config.NewTurnID = counterIDs()
	segmenter, err := NewSegmenter(detector, config, options...)
	if err != nil {
		t.Fatal(err)
	}
	return segmenter
}

func TestSegmenterRunEmitsTurnAndFlushesOnClose(t *testing.T) {
	segmenter := newSegmenter(t, energyDecider(nil))
	var events []Event
	err := segmenter.Run(context.Background(), feed(scriptedFrames(timeline(speech(3, 50*ms), silence(2, 50*ms)))), func(event Event) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	requireEvents(t, events, "started(turn-1,[1 2 3 4 5],250ms)", "end(turn-1,speech=150ms)")
}

func TestSegmenterRunStopsOnDetectionErrorByDefault(t *testing.T) {
	detectErr := errors.New("detect failed")
	segmenter := newSegmenter(t, energyDecider(map[int64]error{1: detectErr}))
	err := segmenter.Run(context.Background(), feed(scriptedFrames(speech(2, 50*ms))), func(Event) error { return nil })
	if !errors.Is(err, detectErr) {
		t.Fatalf("expected detection error, got %v", err)
	}
}

func TestSegmenterRunSkipsFailedFramesWithHandler(t *testing.T) {
	detectErr := errors.New("detect failed")
	var reported []int64
	segmenter := newSegmenter(t, energyDecider(map[int64]error{1: detectErr}),
		WithDetectErrorHandler(func(frame audio.Frame, err error) {
			if !errors.Is(err, detectErr) {
				t.Errorf("unexpected reported error %v", err)
			}
			reported = append(reported, frame.Sequence)
		}))
	var events []Event
	err := segmenter.Run(context.Background(), feed(scriptedFrames(speech(2, 50*ms))), func(event Event) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reported) != 1 || reported[0] != 1 {
		t.Fatalf("expected frame 1 to be reported, got %v", reported)
	}
	// The failed frame never enters the speech timeline.
	requireEvents(t, events, "started(turn-1,[2],50ms)", "end(turn-1,speech=50ms)")
}

func TestSegmenterRunReturnsOnCancellationWithoutFlushing(t *testing.T) {
	segmenter := newSegmenter(t, energyDecider(nil))
	ctx, cancel := context.WithCancel(context.Background())
	frames := make(chan audio.Frame)
	done := make(chan error, 1)
	emitted := 0
	go func() {
		done <- segmenter.Run(ctx, frames, func(Event) error { emitted++; return nil })
	}()
	frames <- audio.Frame{Sequence: 1, Duration: 50 * ms, Energy: 0.9}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("run did not return after cancellation")
	}
	if emitted != 0 {
		t.Fatalf("cancellation must not flush pending speech, emitted %d events", emitted)
	}
}

func TestSegmenterRunPropagatesEmitError(t *testing.T) {
	segmenter := newSegmenter(t, energyDecider(nil))
	emitErr := errors.New("consumer gone")
	err := segmenter.Run(context.Background(), feed(scriptedFrames(timeline(speech(3, 50*ms), silence(2, 50*ms)))), func(Event) error {
		return emitErr
	})
	if !errors.Is(err, emitErr) {
		t.Fatalf("expected emit error, got %v", err)
	}
}

func TestSegmenterValidation(t *testing.T) {
	if _, err := NewSegmenter(nil, DefaultTurnConfig()); err == nil {
		t.Fatal("expected nil detector to be rejected")
	}
	if _, err := NewSegmenter(energyDecider(nil), TurnConfig{PauseDuration: -1}); err == nil {
		t.Fatal("expected invalid turn config to be rejected")
	}
	segmenter := newSegmenter(t, energyDecider(nil), nil)
	if err := segmenter.Run(context.Background(), nil, func(Event) error { return nil }); err == nil {
		t.Fatal("expected nil frame stream to be rejected")
	}
	if err := segmenter.Run(context.Background(), make(chan audio.Frame), nil); err == nil {
		t.Fatal("expected nil emitter to be rejected")
	}
	if segmenter.Turns() == nil {
		t.Fatal("Turns should expose the turn detector")
	}
}

func TestSegmenterProcessWrapsDetectionErrors(t *testing.T) {
	detectErr := errors.New("boom")
	segmenter := newSegmenter(t, energyDecider(map[int64]error{7: detectErr}))
	_, err := segmenter.Process(context.Background(), audio.Frame{Sequence: 7})
	if !errors.Is(err, detectErr) {
		t.Fatalf("expected wrapped detection error, got %v", err)
	}
}
