// Package vad provides voice-activity detection in two layers:
//
//   - Detector classifies a single audio frame as speech or not. Silero
//     (vad/silero, needs ONNX Runtime) and a dependency-free energy detector
//     (vad/energy) are provided.
//   - TurnDetector is a pure state machine that groups per-frame decisions
//     into speech turns and emits SpeechStarted, SpeechResumed, Pause and
//     EndTurn events carrying the audio to transcribe.
//
// Segmenter wires a Detector to a TurnDetector for the common case.
package vad

import (
	"context"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

// Result is the voice-activity decision for one audio frame.
type Result struct {
	IsSpeech bool
	// Confidence is the detector's speech probability in [0, 1].
	Confidence float64
	Energy     float64
	DetectedAt time.Time
}

// Detector classifies individual frames. Implementations may keep state
// between frames (Silero does), so use one Detector per audio stream.
type Detector interface {
	Detect(ctx context.Context, frame audio.Frame) (Result, error)
}

// DetectorFunc adapts a function to the Detector interface.
type DetectorFunc func(ctx context.Context, frame audio.Frame) (Result, error)

func (f DetectorFunc) Detect(ctx context.Context, frame audio.Frame) (Result, error) {
	return f(ctx, frame)
}

// EventType is the JSON discriminator for a VAD event.
type EventType string

const (
	EventSpeechStarted EventType = "speech_started"
	EventPause         EventType = "pause"
	EventSpeechResumed EventType = "speech_resumed"
	EventEndTurn       EventType = "end_turn"
)

// Event is one voice-activity state transition. Its concrete type is one of
// SpeechStartedEvent, PauseEvent, SpeechResumedEvent or EndTurnEvent.
//
//sumtype:decl
type Event interface {
	isVADEvent()
}

// SpeechStartedEvent indicates that a speech turn has begun. Frames includes
// the buffered pre-speech padding, and Duration covers all included frames.
type SpeechStartedEvent struct {
	Type         EventType     `json:"type"`
	SpeechTurnID string        `json:"speechTurnId"`
	Frames       []audio.Frame `json:"frames"`
	Duration     time.Duration `json:"duration"`
}

// PauseEvent indicates that silence inside a turn reached the pause threshold.
// It fires at most once per silence and the turn may still resume.
type PauseEvent struct {
	Type           EventType     `json:"type"`
	SpeechTurnID   string        `json:"speechTurnId"`
	SpeechDuration time.Duration `json:"speechDuration"`
	PauseDuration  time.Duration `json:"pauseDuration"`
}

// SpeechResumedEvent carries further speech audio for an active turn: either
// speech after a pause or a segment flushed because it reached the maximum
// segment duration.
type SpeechResumedEvent struct {
	Type         EventType     `json:"type"`
	SpeechTurnID string        `json:"speechTurnId"`
	Frames       []audio.Frame `json:"frames"`
	Duration     time.Duration `json:"duration"`
}

// EndTurnEvent indicates that the speaker completed the turn.
// SpeechDuration counts confirmed speech frames and excludes pauses and padding.
type EndTurnEvent struct {
	Type           EventType     `json:"type"`
	SpeechTurnID   string        `json:"speechTurnId"`
	SpeechDuration time.Duration `json:"speechDuration"`
	// TurnFrames holds every frame emitted for the turn, in order, when
	// TurnConfig.RetainTurnAudio is enabled. It is never serialized.
	TurnFrames []audio.Frame `json:"-"`
}

func (SpeechStartedEvent) isVADEvent() {}
func (PauseEvent) isVADEvent()         {}
func (SpeechResumedEvent) isVADEvent() {}
func (EndTurnEvent) isVADEvent()       {}

var (
	_ Event = SpeechStartedEvent{}
	_ Event = PauseEvent{}
	_ Event = SpeechResumedEvent{}
	_ Event = EndTurnEvent{}
)

// TurnID returns the speech turn an event belongs to.
func TurnID(event Event) string {
	switch event := event.(type) {
	case SpeechStartedEvent:
		return event.SpeechTurnID
	case PauseEvent:
		return event.SpeechTurnID
	case SpeechResumedEvent:
		return event.SpeechTurnID
	case EndTurnEvent:
		return event.SpeechTurnID
	default:
		return ""
	}
}
