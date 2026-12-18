package vad

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

const ms = time.Millisecond

// step is one frame of a scripted timeline.
type step struct {
	speech   bool
	duration time.Duration
}

func speech(n int, each time.Duration) []step  { return repeat(true, n, each) }
func silence(n int, each time.Duration) []step { return repeat(false, n, each) }

func repeat(speech bool, n int, each time.Duration) []step {
	steps := make([]step, n)
	for i := range steps {
		steps[i] = step{speech: speech, duration: each}
	}
	return steps
}

func timeline(parts ...[]step) []step {
	var all []step
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

// counterIDs returns a deterministic turn ID generator.
func counterIDs() func() string {
	next := 0
	return func() string {
		next++
		return fmt.Sprintf("turn-%d", next)
	}
}

func newDetector(t *testing.T, config TurnConfig) *TurnDetector {
	t.Helper()
	if config.NewTurnID == nil {
		config.NewTurnID = counterIDs()
	}
	detector, err := NewTurnDetector(config)
	if err != nil {
		t.Fatalf("new turn detector: %v", err)
	}
	return detector
}

// run pushes the steps as frames numbered from 1 and returns all events,
// optionally flushing at the end.
func run(detector *TurnDetector, steps []step, flush bool) []Event {
	var events []Event
	for i, s := range steps {
		frame := audio.Frame{Sequence: int64(i + 1), Duration: s.duration}
		events = append(events, detector.Push(frame, s.speech)...)
	}
	if flush {
		events = append(events, detector.Flush()...)
	}
	return events
}

func sequences(frames []audio.Frame) []int64 {
	out := make([]int64, len(frames))
	for i, frame := range frames {
		out[i] = frame.Sequence
	}
	return out
}

func seq(from, to int64) []int64 {
	var out []int64
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// describe renders events compactly for readable assertion failures.
func describe(events []Event) string {
	parts := make([]string, len(events))
	for i, event := range events {
		switch e := event.(type) {
		case SpeechStartedEvent:
			parts[i] = fmt.Sprintf("started(%s,%v,%s)", e.SpeechTurnID, sequences(e.Frames), e.Duration)
		case SpeechResumedEvent:
			parts[i] = fmt.Sprintf("resumed(%s,%v,%s)", e.SpeechTurnID, sequences(e.Frames), e.Duration)
		case PauseEvent:
			parts[i] = fmt.Sprintf("pause(%s,speech=%s,pause=%s)", e.SpeechTurnID, e.SpeechDuration, e.PauseDuration)
		case EndTurnEvent:
			parts[i] = fmt.Sprintf("end(%s,speech=%s)", e.SpeechTurnID, e.SpeechDuration)
		default:
			parts[i] = fmt.Sprintf("%T", event)
		}
	}
	return strings.Join(parts, " ")
}

func requireEvents(t *testing.T, got []Event, want ...string) {
	t.Helper()
	if describe(got) != strings.Join(want, " ") {
		t.Fatalf("unexpected events\n got: %s\nwant: %s", describe(got), strings.Join(want, " "))
	}
}

func conversationalConfig() TurnConfig {
	return TurnConfig{
		SpeechPadDuration:      100 * ms,
		MaxSegmentDuration:     30 * time.Second,
		PauseDuration:          200 * ms,
		EndTurnSilenceDuration: 400 * ms,
	}
}

func TestTurnDetectorSilenceOnlyProducesNoEvents(t *testing.T) {
	detector := newDetector(t, conversationalConfig())
	events := run(detector, silence(20, 50*ms), true)
	requireEvents(t, events)
	if detector.ActiveTurnID() != "" {
		t.Fatal("silence must not open a turn")
	}
}

func TestTurnDetectorCompleteTurn(t *testing.T) {
	detector := newDetector(t, conversationalConfig())
	// Frames 1-3 silence (only the newest 100ms, frames 2-3, is kept as
	// pre-speech padding), 4-6 speech, 7-14 silence.
	events := run(detector, timeline(silence(3, 50*ms), speech(3, 50*ms), silence(8, 50*ms)), false)
	requireEvents(t, events,
		// Speech is emitted once trailing silence reaches the 100ms pad (frame 8).
		"started(turn-1,[2 3 4 5 6 7 8],350ms)",
		// Pause fires once silence reaches 200ms (frame 10).
		"pause(turn-1,speech=150ms,pause=200ms)",
		// The turn ends once silence reaches 400ms (frame 14).
		"end(turn-1,speech=150ms)",
	)
	if detector.ActiveTurnID() != "" {
		t.Fatal("the turn should be closed")
	}
}

func TestTurnDetectorSpeechResumesAfterPause(t *testing.T) {
	detector := newDetector(t, conversationalConfig())
	events := run(detector, timeline(
		speech(3, 50*ms),  // 1-3
		silence(4, 50*ms), // 4-7: emits at 5, pause at 7
		speech(2, 50*ms),  // 8-9: resumes, keeping frames 6-7 as leading pad
		silence(8, 50*ms), // 10-17: emits at 11, pause at 13, ends at 17
	), false)
	requireEvents(t, events,
		"started(turn-1,[1 2 3 4 5],250ms)",
		"pause(turn-1,speech=150ms,pause=200ms)",
		"resumed(turn-1,[6 7 8 9 10 11],300ms)",
		"pause(turn-1,speech=250ms,pause=200ms)",
		"end(turn-1,speech=250ms)",
	)
}

func TestTurnDetectorPauseFiresOncePerSilence(t *testing.T) {
	config := conversationalConfig()
	config.EndTurnSilenceDuration = 10 * time.Second
	detector := newDetector(t, config)
	events := run(detector, timeline(speech(2, 50*ms), silence(40, 50*ms)), false)
	pauses := 0
	for _, event := range events {
		if _, ok := event.(PauseEvent); ok {
			pauses++
		}
	}
	if pauses != 1 {
		t.Fatalf("expected exactly one pause during continued silence, got %d: %s", pauses, describe(events))
	}
}

func TestTurnDetectorDiscardsSpeechShorterThanMinimum(t *testing.T) {
	config := conversationalConfig()
	config.MinSpeechDuration = 250 * ms
	detector := newDetector(t, config)
	events := run(detector, timeline(speech(2, 50*ms), silence(10, 50*ms)), false)
	requireEvents(t, events)
	if detector.ActiveTurnID() != "" {
		t.Fatal("a discarded burst must close its turn")
	}
	// The next real utterance starts a fresh turn.
	events = run(detector, timeline(speech(6, 50*ms), silence(8, 50*ms)), false)
	if len(events) == 0 {
		t.Fatal("expected events for speech above the minimum")
	}
	if started, ok := events[0].(SpeechStartedEvent); !ok || started.SpeechTurnID != "turn-2" {
		t.Fatalf("expected a new turn to start, got %s", describe(events))
	}
}

func TestTurnDetectorHoldsShortSegmentUntilMinimumReached(t *testing.T) {
	config := conversationalConfig()
	config.MinSpeechDuration = 200 * ms
	detector := newDetector(t, config)
	events := run(detector, timeline(
		speech(2, 50*ms),  // 1-2: 100ms speech, below minimum
		silence(2, 50*ms), // 3-4: pad reached but the segment is held back
		speech(2, 50*ms),  // 5-6: total speech now 200ms
		silence(2, 50*ms), // 7-8: pad reached, everything is emitted together
	), false)
	requireEvents(t, events, "started(turn-1,[1 2 3 4 5 6 7 8],400ms)")
}

func TestTurnDetectorZeroMaxSegmentStreamsEveryFrame(t *testing.T) {
	config := conversationalConfig()
	config.MaxSegmentDuration = 0
	detector := newDetector(t, config)
	events := run(detector, timeline(silence(1, 50*ms), speech(3, 50*ms)), true)
	requireEvents(t, events,
		"started(turn-1,[1 2],100ms)",
		"resumed(turn-1,[3],50ms)",
		"resumed(turn-1,[4],50ms)",
		"end(turn-1,speech=150ms)",
	)
}

func TestTurnDetectorMaxSegmentSplitsLongSpeech(t *testing.T) {
	config := conversationalConfig()
	config.SpeechPadDuration = 0
	config.MaxSegmentDuration = 100 * ms
	detector := newDetector(t, config)
	events := run(detector, speech(5, 50*ms), true)
	requireEvents(t, events,
		"started(turn-1,[1 2],100ms)",
		"resumed(turn-1,[3 4],100ms)",
		"resumed(turn-1,[5],50ms)",
		"end(turn-1,speech=250ms)",
	)
}

func TestTurnDetectorFlush(t *testing.T) {
	t.Run("idle", func(t *testing.T) {
		detector := newDetector(t, conversationalConfig())
		requireEvents(t, detector.Flush())
	})
	t.Run("emits pending speech before ending a non-paused turn", func(t *testing.T) {
		detector := newDetector(t, conversationalConfig())
		events := run(detector, speech(2, 50*ms), true)
		requireEvents(t, events, "started(turn-1,[1 2],100ms)", "end(turn-1,speech=100ms)")
	})
	t.Run("ends an already paused turn", func(t *testing.T) {
		detector := newDetector(t, conversationalConfig())
		events := run(detector, timeline(speech(2, 50*ms), silence(2, 50*ms)), true)
		requireEvents(t, events, "started(turn-1,[1 2 3 4],200ms)", "end(turn-1,speech=100ms)")
	})
	t.Run("drops a turn below the minimum", func(t *testing.T) {
		config := conversationalConfig()
		config.MinSpeechDuration = time.Second
		detector := newDetector(t, config)
		requireEvents(t, run(detector, speech(2, 50*ms), true))
	})
}

func TestTurnDetectorEndsTurnWithoutPauseWhenEndThresholdComesFirst(t *testing.T) {
	detector := newDetector(t, TurnConfig{
		PauseDuration: 300 * ms, EndTurnSilenceDuration: 200 * ms, MaxSegmentDuration: time.Second,
	})
	events := run(detector, timeline(speech(1, 100*ms), silence(2, 100*ms)), false)
	requireEvents(t, events, "started(turn-1,[1],100ms)", "end(turn-1,speech=100ms)")
}

func TestTurnDetectorEmitsPauseBeforeEndTurnAtSameThreshold(t *testing.T) {
	detector := newDetector(t, TurnConfig{
		PauseDuration: 200 * ms, EndTurnSilenceDuration: 200 * ms, MaxSegmentDuration: time.Second,
	})
	events := run(detector, timeline(speech(1, 100*ms), silence(2, 100*ms)), false)
	requireEvents(t, events,
		"started(turn-1,[1],100ms)",
		"pause(turn-1,speech=100ms,pause=200ms)",
		"end(turn-1,speech=100ms)",
	)
}

func TestTurnDetectorZeroPadEmitsOnFirstSilentFrame(t *testing.T) {
	detector := newDetector(t, TurnConfig{
		PauseDuration: time.Second, EndTurnSilenceDuration: 2 * time.Second, MaxSegmentDuration: time.Second,
	})
	events := run(detector, timeline(silence(2, 50*ms), speech(2, 50*ms), silence(1, 50*ms)), false)
	// No pre-speech padding and no trailing padding are kept.
	requireEvents(t, events, "started(turn-1,[3 4],100ms)")
}

func TestTurnDetectorNewTurnAfterEnd(t *testing.T) {
	detector := newDetector(t, conversationalConfig())
	events := run(detector, timeline(speech(2, 50*ms), silence(8, 50*ms), speech(2, 50*ms)), true)
	var turnIDs []string
	for _, event := range events {
		if started, ok := event.(SpeechStartedEvent); ok {
			turnIDs = append(turnIDs, started.SpeechTurnID)
		}
	}
	if !reflect.DeepEqual(turnIDs, []string{"turn-1", "turn-2"}) {
		t.Fatalf("expected two distinct turns, got %v (%s)", turnIDs, describe(events))
	}
	// The second turn keeps only the newest 100ms of the first turn's tail as padding.
	last := events[len(events)-2].(SpeechStartedEvent)
	if !reflect.DeepEqual(sequences(last.Frames), seq(11, 12)) {
		t.Fatalf("unexpected second-turn frames %v", sequences(last.Frames))
	}
}

func TestTurnDetectorRetainTurnAudio(t *testing.T) {
	config := conversationalConfig()
	config.RetainTurnAudio = true
	detector := newDetector(t, config)
	events := run(detector, timeline(speech(3, 50*ms), silence(4, 50*ms), speech(2, 50*ms), silence(8, 50*ms)), false)
	end, ok := events[len(events)-1].(EndTurnEvent)
	if !ok {
		t.Fatalf("expected the turn to end, got %s", describe(events))
	}
	if !reflect.DeepEqual(sequences(end.TurnFrames), seq(1, 11)) {
		t.Fatalf("turn audio should contain every emitted frame in order, got %v", sequences(end.TurnFrames))
	}

	// Without retention the event carries no audio.
	plain := newDetector(t, conversationalConfig())
	events = run(plain, timeline(speech(3, 50*ms), silence(8, 50*ms)), false)
	if end := events[len(events)-1].(EndTurnEvent); end.TurnFrames != nil {
		t.Fatalf("turn audio must not be retained by default, got %v", sequences(end.TurnFrames))
	}
}

func TestTurnDetectorUsesCaptureTimestampsForPadding(t *testing.T) {
	detector := newDetector(t, conversationalConfig())
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	frames := []struct {
		at     time.Duration
		speech bool
	}{{0, false}, {50 * ms, false}, {100 * ms, false}, {150 * ms, true}, {200 * ms, false}, {250 * ms, false}}
	var events []Event
	for i, f := range frames {
		events = append(events, detector.Push(audio.Frame{Sequence: int64(i + 1), Duration: 50 * ms, CapturedAt: start.Add(f.at)}, f.speech)...)
	}
	started, ok := events[0].(SpeechStartedEvent)
	if !ok {
		t.Fatalf("expected speech to start, got %s", describe(events))
	}
	if !reflect.DeepEqual(sequences(started.Frames), seq(2, 6)) || started.Duration != 250*ms {
		t.Fatalf("unexpected started event %s", describe(events[:1]))
	}
}

func TestTurnDetectorEmittedFramesAreIndependentCopies(t *testing.T) {
	detector := newDetector(t, TurnConfig{MaxSegmentDuration: 0, EndTurnSilenceDuration: time.Second, PauseDuration: time.Second})
	first := detector.Push(audio.Frame{Sequence: 1, Duration: 50 * ms}, true)
	second := detector.Push(audio.Frame{Sequence: 2, Duration: 50 * ms}, true)
	firstFrames := first[0].(SpeechStartedEvent).Frames
	if len(firstFrames) != 1 || firstFrames[0].Sequence != 1 {
		t.Fatalf("emitted frames changed after later pushes: %v", sequences(firstFrames))
	}
	if frames := second[0].(SpeechResumedEvent).Frames; len(frames) != 1 || frames[0].Sequence != 2 {
		t.Fatalf("unexpected second segment %v", sequences(frames))
	}
}

func TestTurnDetectorReset(t *testing.T) {
	detector := newDetector(t, conversationalConfig())
	run(detector, speech(3, 50*ms), false)
	if detector.ActiveTurnID() == "" {
		t.Fatal("expected an active turn")
	}
	detector.Reset()
	if detector.ActiveTurnID() != "" {
		t.Fatal("reset should discard the active turn")
	}
	requireEvents(t, detector.Flush())
}

func TestTurnDetectorDefaultsAndValidation(t *testing.T) {
	if err := DefaultTurnConfig().Validate(); err != nil {
		t.Fatalf("default config should be valid: %v", err)
	}
	for _, config := range []TurnConfig{
		{SpeechPadDuration: -1}, {MinSpeechDuration: -1}, {MaxSegmentDuration: -1},
		{PauseDuration: -1}, {EndTurnSilenceDuration: -1},
	} {
		if _, err := NewTurnDetector(config); err == nil {
			t.Fatalf("expected %+v to be rejected", config)
		}
	}
	detector, err := NewTurnDetector(DefaultTurnConfig())
	if err != nil {
		t.Fatal(err)
	}
	detector.Push(audio.Frame{Duration: 50 * ms}, true)
	if id := detector.ActiveTurnID(); id == "" || strings.Trim(id, "0123456789") != "" {
		t.Fatalf("default turn IDs should be numeric timestamps, got %q", id)
	}
	if detector.Config().EndTurnSilenceDuration != time.Second {
		t.Fatalf("unexpected effective config %+v", detector.Config())
	}
}

func TestTurnID(t *testing.T) {
	for _, event := range []Event{
		SpeechStartedEvent{SpeechTurnID: "x"}, PauseEvent{SpeechTurnID: "x"},
		SpeechResumedEvent{SpeechTurnID: "x"}, EndTurnEvent{SpeechTurnID: "x"},
	} {
		if TurnID(event) != "x" {
			t.Fatalf("TurnID(%T) = %q", event, TurnID(event))
		}
	}
	if TurnID(nil) != "" {
		t.Fatal("TurnID(nil) should be empty")
	}
}
