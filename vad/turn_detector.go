package vad

import (
	"fmt"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/internal/ids"
	"github.com/JasperEssien2/voxkit/logging"
)

const (
	defaultSpeechPad      = 150 * time.Millisecond
	defaultMinSpeech      = 250 * time.Millisecond
	defaultMaxSegment     = 30 * time.Second
	defaultPause          = 500 * time.Millisecond
	defaultEndTurnSilence = time.Second
)

// TurnConfig tunes how per-frame speech decisions become speech turns.
// Durations are compared against frame durations, so frames should set
// audio.Frame.Duration.
type TurnConfig struct {
	// SpeechPadDuration is how much audio is kept around speech: silence
	// captured just before a turn starts (so STT does not clip the first
	// word) and silence after speech before the segment is emitted. Zero
	// disables padding and emits speech on the first silent frame.
	SpeechPadDuration time.Duration
	// MinSpeechDuration filters short bursts (clicks, coughs): a turn's first
	// segment is held back until this much speech has accumulated, and a turn
	// that never reaches it is dropped without events.
	MinSpeechDuration time.Duration
	// MaxSegmentDuration bounds how much continuous speech is buffered before
	// it is emitted. Zero emits every speech frame as soon as it is detected,
	// which streams audio to STT with the lowest latency.
	MaxSegmentDuration time.Duration
	// PauseDuration is the in-turn silence after which a PauseEvent fires
	// (useful for backchannels or early LLM work). Zero fires a pause on the
	// first silent frame after speech.
	PauseDuration time.Duration
	// EndTurnSilenceDuration is the silence that ends the turn.
	EndTurnSilenceDuration time.Duration
	// RetainTurnAudio keeps every emitted frame of the active turn and
	// attaches it to the EndTurnEvent (for recording or analysis).
	RetainTurnAudio bool
	// NewTurnID generates turn IDs. Defaults to process-unique timestamp IDs.
	NewTurnID func() string
	// Logger receives debug/info diagnostics. Optional.
	Logger logging.Logger
}

// DefaultTurnConfig returns settings that work well for conversational
// agents on 16 kHz audio with ~30ms frames.
func DefaultTurnConfig() TurnConfig {
	return TurnConfig{
		SpeechPadDuration:      defaultSpeechPad,
		MinSpeechDuration:      defaultMinSpeech,
		MaxSegmentDuration:     defaultMaxSegment,
		PauseDuration:          defaultPause,
		EndTurnSilenceDuration: defaultEndTurnSilence,
	}
}

// Validate reports configuration errors.
func (c TurnConfig) Validate() error {
	if c.SpeechPadDuration < 0 || c.MinSpeechDuration < 0 || c.MaxSegmentDuration < 0 ||
		c.PauseDuration < 0 || c.EndTurnSilenceDuration < 0 {
		return fmt.Errorf("vad turn durations cannot be negative")
	}
	return nil
}

// TurnDetector groups per-frame speech decisions into speech turns. It is a
// deterministic state machine with no goroutines or clocks, which makes turn
// behavior easy to unit test. It is not safe for concurrent use.
type TurnDetector struct {
	config TurnConfig
	logger logging.Logger
	state  turnState
}

type turnState struct {
	preSpeech      []audio.Frame
	speechPad      []audio.Frame
	detectedSpeech []audio.Frame
	turnAudio      []audio.Frame
	speechTurnID   string
	speechDuration time.Duration
	pauseDuration  time.Duration
	emittedSpeech  bool
	paused         bool
	pauseEmitted   bool
}

// NewTurnDetector validates config and returns a TurnDetector.
func NewTurnDetector(config TurnConfig) (*TurnDetector, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if config.NewTurnID == nil {
		config.NewTurnID = ids.NewTimestampID
	}
	return &TurnDetector{config: config, logger: logging.OrDefault(config.Logger)}, nil
}

// Config returns the effective configuration.
func (t *TurnDetector) Config() TurnConfig { return t.config }

// ActiveTurnID returns the ID of the turn in progress, or "" when idle.
func (t *TurnDetector) ActiveTurnID() string { return t.state.speechTurnID }

// Reset discards the active turn and all buffered audio without emitting.
func (t *TurnDetector) Reset() { t.state = turnState{} }

// Push feeds one frame and its speech decision, returning the events it
// triggered in order.
func (t *TurnDetector) Push(frame audio.Frame, isSpeech bool) []Event {
	var events []Event
	if isSpeech {
		t.addSpeechFrame(frame)
		if audio.Span(t.state.detectedSpeech) >= t.config.MaxSegmentDuration {
			events = t.emitSpeech(events)
		}
		return events
	}
	return t.addSilenceFrame(frame, events)
}

// Flush ends the audio stream: pending speech is emitted and the active turn
// is ended. Call it when input closes so the last turn is not lost.
func (t *TurnDetector) Flush() []Event {
	var events []Event
	if !t.state.paused {
		events = t.emitSpeech(events)
	}
	return t.endTurn(events)
}

func (t *TurnDetector) idle() bool { return t.state.speechTurnID == "" }

func (t *TurnDetector) addSpeechFrame(frame audio.Frame) {
	state := &t.state
	if t.idle() {
		state.speechTurnID = t.config.NewTurnID()
		t.logger.Debug("[VAD] new speech turn detected",
			"speech_turn_id", state.speechTurnID,
			"pre_speech_frame_count", len(state.preSpeech),
			"pre_speech_duration_seconds", audio.Span(state.preSpeech).Seconds(),
		)
		state.detectedSpeech = append(state.detectedSpeech, state.preSpeech...)
		state.preSpeech = nil
	}
	state.detectedSpeech = append(state.detectedSpeech, state.speechPad...)
	state.speechPad = nil
	state.paused = false
	state.pauseDuration = 0
	state.pauseEmitted = false
	state.detectedSpeech = append(state.detectedSpeech, frame)
	state.speechDuration += frameDuration(frame)
}

func (t *TurnDetector) addSilenceFrame(frame audio.Frame, events []Event) []Event {
	state := &t.state
	config := t.config
	if t.idle() {
		state.preSpeech = audio.TrimToDuration(append(state.preSpeech, frame), config.SpeechPadDuration)
		return events
	}

	state.pauseDuration += frameDuration(frame)
	if state.paused {
		state.speechPad = audio.TrimToDuration(append(state.speechPad, frame), config.SpeechPadDuration)
	} else {
		if audio.Span(state.speechPad) < config.SpeechPadDuration {
			state.speechPad = append(state.speechPad, frame)
		}
		if config.SpeechPadDuration == 0 || state.pauseDuration >= config.SpeechPadDuration {
			events = t.emitSpeech(events)
			state.paused = true
		}
	}

	if !state.paused && state.pauseDuration >= config.PauseDuration {
		events = t.emitSpeech(events)
		state.paused = true
	}
	if state.emittedSpeech && !state.pauseEmitted && state.pauseDuration >= config.PauseDuration {
		events = append(events, PauseEvent{
			Type: EventPause, SpeechTurnID: state.speechTurnID,
			SpeechDuration: state.speechDuration, PauseDuration: state.pauseDuration,
		})
		state.pauseEmitted = true
		t.logger.Debug("[VAD] pause threshold reached",
			"speech_turn_id", state.speechTurnID,
			"pause_duration_seconds", state.pauseDuration.Seconds(),
		)
	}
	if state.pauseDuration >= config.EndTurnSilenceDuration {
		if !state.paused {
			events = t.emitSpeech(events)
			state.paused = true
		}
		t.logger.Debug("[VAD] end-turn silence threshold reached",
			"speech_turn_id", state.speechTurnID,
			"pause_duration_seconds", state.pauseDuration.Seconds(),
		)
		events = t.endTurn(events)
	}
	return events
}

func (t *TurnDetector) emitSpeech(events []Event) []Event {
	state := &t.state
	if len(state.detectedSpeech) == 0 {
		return events
	}
	if !state.emittedSpeech && state.speechDuration < t.config.MinSpeechDuration {
		t.logger.Debug("[VAD] speech segment below minimum duration",
			"speech_turn_id", state.speechTurnID,
			"speech_duration_seconds", state.speechDuration.Seconds(),
		)
		return events
	}
	frames := make([]audio.Frame, 0, len(state.detectedSpeech)+len(state.speechPad))
	frames = append(frames, state.detectedSpeech...)
	frames = append(frames, state.speechPad...)
	state.detectedSpeech = nil
	state.speechPad = nil
	if t.config.RetainTurnAudio {
		state.turnAudio = append(state.turnAudio, frames...)
	}
	duration := audio.Span(frames)

	if !state.emittedSpeech {
		state.emittedSpeech = true
		t.logger.Info("[VAD] speech started",
			"speech_turn_id", state.speechTurnID, "frame_count", len(frames), "duration_seconds", duration.Seconds())
		return append(events, SpeechStartedEvent{
			Type: EventSpeechStarted, SpeechTurnID: state.speechTurnID, Frames: frames, Duration: duration,
		})
	}
	t.logger.Debug("[VAD] speech resumed",
		"speech_turn_id", state.speechTurnID, "frame_count", len(frames), "duration_seconds", duration.Seconds())
	return append(events, SpeechResumedEvent{
		Type: EventSpeechResumed, SpeechTurnID: state.speechTurnID, Frames: frames, Duration: duration,
	})
}

func (t *TurnDetector) endTurn(events []Event) []Event {
	state := &t.state
	if t.idle() {
		return events
	}
	if state.emittedSpeech {
		t.logger.Info("[VAD] speech turn ended",
			"speech_turn_id", state.speechTurnID,
			"speech_duration_seconds", state.speechDuration.Seconds(),
			"final_pause_duration_seconds", state.pauseDuration.Seconds(),
		)
		events = append(events, EndTurnEvent{
			Type: EventEndTurn, SpeechTurnID: state.speechTurnID,
			SpeechDuration: state.speechDuration, TurnFrames: state.turnAudio,
		})
	} else {
		t.logger.Debug("[VAD] speech turn discarded below minimum duration", "speech_turn_id", state.speechTurnID)
	}
	t.state = turnState{}
	return events
}

func frameDuration(frame audio.Frame) time.Duration {
	if frame.Duration > 0 {
		return frame.Duration
	}
	return 0
}
