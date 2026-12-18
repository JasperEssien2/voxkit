// Package stt defines the provider-neutral speech-to-text contract.
//
// A Transcriber consumes a stream of Speech items and emits Events. Speech is
// grouped into turns by ID: send one or more SpeechTypeChunk items carrying
// audio frames for a turn, then one SpeechTypeFinalizeTurn item with the same
// ID. Providers emit interim and final transcripts while audio flows and
// exactly one TranscribedFinalized (or TranscribedError) per finalized turn.
//
// Turn boundaries usually come from a vad.TurnDetector, but any caller can
// supply them (push-to-talk, fixed windows, a client "done" message, ...).
//
// Two shapes are offered so callers depend on exactly what they use:
//
//   - Recognizer: one-shot request/response. Hand over a complete clip of PCM16
//     audio and get the transcript back over HTTP, with no channels or turns.
//   - Transcriber: a long-lived stream of turns over a provider WebSocket.
//
// Implementations live in sub-packages: stt/deepgram and stt/elevenlabs. The
// stt/stttest package provides a scriptable fake for tests.
package stt

import (
	"context"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

// Transcriber converts streams of speech audio into transcript events.
//
// TranscriptionStream blocks until speechCh is closed (returning nil once all
// finalized turns are reported), ctx is cancelled, emit returns an error, or
// the provider fails unrecoverably. Implementations must not call emit after
// TranscriptionStream returns.
type Transcriber interface {
	TranscriptionStream(ctx context.Context, speechCh <-chan Speech, emit func(Event) error) error
}

// Recognizer converts one complete clip of audio into a transcript with a
// single request. It needs no stream, turn IDs or VAD, which makes it the right
// fit for voice notes, uploaded files and any "audio in, text out" call.
//
// pcm is raw little-endian PCM16 in the sample rate and channel layout the
// provider was configured with (16 kHz mono by default). An empty transcript
// Text means no speech was recognized.
type Recognizer interface {
	Recognize(ctx context.Context, pcm []byte) (Transcript, error)
}

// Provider is implemented by transcribers that support both shapes.
type Provider interface {
	Recognizer
	Transcriber
}

// RecognizerFunc adapts a function to the Recognizer interface.
type RecognizerFunc func(ctx context.Context, pcm []byte) (Transcript, error)

func (f RecognizerFunc) Recognize(ctx context.Context, pcm []byte) (Transcript, error) {
	return f(ctx, pcm)
}

// TranscriberFunc adapts a function to the Transcriber interface.
type TranscriberFunc func(ctx context.Context, speechCh <-chan Speech, emit func(Event) error) error

func (f TranscriberFunc) TranscriptionStream(ctx context.Context, speechCh <-chan Speech, emit func(Event) error) error {
	return f(ctx, speechCh, emit)
}

// SpeechType distinguishes audio-carrying chunks from turn finalization.
type SpeechType uint8

const (
	// SpeechTypeChunk carries audio for the turn identified by Speech.ID.
	SpeechTypeChunk SpeechType = iota
	// SpeechTypeFinalizeTurn asks the provider to finish the turn and report
	// the complete transcript.
	SpeechTypeFinalizeTurn
)

// Speech is one unit of transcriber input.
type Speech struct {
	// ID identifies the speech turn. Every chunk of a turn and its finalize
	// item share the same ID; a provider handles one turn at a time.
	ID        string
	Type      SpeechType
	Frames    []audio.Frame
	StartedAt time.Time
	EndedAt   time.Time
	Duration  time.Duration
}

// Chunk builds a SpeechTypeChunk item from frames, deriving its timing.
func Chunk(turnID string, frames ...audio.Frame) Speech {
	speech := Speech{ID: turnID, Type: SpeechTypeChunk, Frames: frames, Duration: audio.Span(frames)}
	if len(frames) > 0 {
		speech.StartedAt = frames[0].CapturedAt
		last := frames[len(frames)-1]
		if !last.CapturedAt.IsZero() {
			speech.EndedAt = last.CapturedAt.Add(last.Duration)
		}
	}
	return speech
}

// FinalizeTurn builds the SpeechTypeFinalizeTurn item for turnID.
func FinalizeTurn(turnID string) Speech {
	return Speech{ID: turnID, Type: SpeechTypeFinalizeTurn}
}

// Transcript is recognized text and its timing.
type Transcript struct {
	Text       string    `json:"text"`
	Confidence float64   `json:"confidence"`
	StartedAt  time.Time `json:"startedAt"`
	EndedAt    time.Time `json:"endedAt"`
}

// EventType is the JSON discriminator of an Event.
type EventType string

const (
	EventTypeTranscribedSuccess   EventType = "transcribed_success"
	EventTypeTranscribedInterim   EventType = "transcribed_interim"
	EventTypeTranscribedError     EventType = "transcribed_error"
	EventTypeTranscribedFinalized EventType = "transcribed_finalized"
)

// Event is one speech-to-text event. Its concrete type defines its payload:
// TranscribedInterim, TranscribedSuccess, TranscribedError or
// TranscribedFinalized.
//
//sumtype:decl
type Event interface {
	isSTTEvent()
}

// TranscribedInterim is a partial hypothesis that may still change.
type TranscribedInterim struct {
	ID         string     `json:"id"`
	Transcript Transcript `json:"transcript"`
	Type       EventType  `json:"type"`
}

// TranscribedSuccess is a stable (final) segment within the turn.
type TranscribedSuccess struct {
	ID         string     `json:"id"`
	Transcript Transcript `json:"transcript"`
	Type       EventType  `json:"type"`
}

// TranscribedError reports that a turn could not be transcribed. The stream
// itself may continue with later turns.
type TranscribedError struct {
	ID             string    `json:"id"`
	FailureMessage string    `json:"failureMessage"`
	Type           EventType `json:"type"`
}

// TranscribedFinalized carries the complete transcript of a finalized turn.
// CompleteTranscript.Text is empty when no speech was recognized.
type TranscribedFinalized struct {
	ID                 string     `json:"id"`
	CompleteTranscript Transcript `json:"completeTranscript"`
	Type               EventType  `json:"type"`
}

func (TranscribedInterim) isSTTEvent()   {}
func (TranscribedSuccess) isSTTEvent()   {}
func (TranscribedError) isSTTEvent()     {}
func (TranscribedFinalized) isSTTEvent() {}

var (
	_ Event = TranscribedSuccess{}
	_ Event = TranscribedInterim{}
	_ Event = TranscribedError{}
	_ Event = TranscribedFinalized{}
)

// EventID returns the turn ID an event belongs to.
func EventID(event Event) string {
	switch event := event.(type) {
	case TranscribedInterim:
		return event.ID
	case TranscribedSuccess:
		return event.ID
	case TranscribedError:
		return event.ID
	case TranscribedFinalized:
		return event.ID
	default:
		return ""
	}
}
