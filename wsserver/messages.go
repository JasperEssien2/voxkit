package wsserver

import (
	"time"

	"github.com/JasperEssien2/voxkit/stt"
	"github.com/JasperEssien2/voxkit/vad"
)

const (
	reasonSetupFailed         = "session setup failed"
	reasonCancelled           = "session cancelled"
	reasonStopped             = "stopped"
	reasonTranscriberFinished = "transcriber finished"
	reasonTranscriberFailed   = "transcriber failed"
	reasonSynthesizerFinished = "synthesizer finished"
	reasonSynthesizerFailed   = "synthesizer failed"
	reasonClientDisconnected  = "client disconnected"
	reasonClientClosed        = "client closed"
	reasonClientReadFailed    = "client read failed: "

	capabilitySTT = "stt"
	capabilityTTS = "tts"
	capabilityVAD = "vad"

	modeManual = "manual"
	modeVAD    = "vad"
)

// Client message types.
const (
	ClientFinalize = "finalize"
	ClientStop     = "stop"
	ClientSpeak    = "speak"
	ClientClear    = "clear"
)

// Server message types not shared with stt or vad event types.
const (
	ServerReady        = "ready"
	ServerDone         = "done"
	ServerError        = "error"
	ServerSpeechQueued = "speech_queued"
	ServerSpeechDone   = "speech_done"
)

// ClientMessage is any JSON message a client sends.
type ClientMessage struct {
	Type string `json:"type"`
	// Text is the text to synthesize ("speak").
	Text string `json:"text,omitempty"`
	// ID optionally names a "speak" request; the server generates one if empty.
	ID string `json:"id,omitempty"`
}

// ReadyMessage opens every session.
type ReadyMessage struct {
	Type       string `json:"type"`
	SessionID  string `json:"sessionId"`
	Capability string `json:"capability"`
	Mode       string `json:"mode,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
}

// DoneMessage is the last message of a gracefully stopped session.
type DoneMessage struct {
	Type string `json:"type"`
}

// ErrorMessage reports a problem. Fatal errors are followed by a close.
type ErrorMessage struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	Fatal     bool   `json:"fatal"`
	Retryable bool   `json:"retryable,omitempty"`
}

// TranscriptMessage carries an interim, success or finalized transcript.
type TranscriptMessage struct {
	Type       string     `json:"type"`
	TurnID     string     `json:"turnId"`
	Text       string     `json:"text"`
	Confidence float64    `json:"confidence"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
}

// TranscriptErrorMessage reports that one turn could not be transcribed.
type TranscriptErrorMessage struct {
	Type    string `json:"type"`
	TurnID  string `json:"turnId"`
	Message string `json:"message"`
}

// VADMessage reports a voice-activity transition.
type VADMessage struct {
	Type             string `json:"type"`
	TurnID           string `json:"turnId"`
	AudioDurationMS  int64  `json:"audioDurationMs,omitempty"`
	SpeechDurationMS int64  `json:"speechDurationMs,omitempty"`
	PauseDurationMS  int64  `json:"pauseDurationMs,omitempty"`
}

// SpeechQueuedMessage acknowledges a "speak" request.
type SpeechQueuedMessage struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// SpeechDoneMessage marks the end of a request's audio.
type SpeechDoneMessage struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Cleared bool   `json:"cleared"`
}

func transcriptMessage(event stt.Event) any {
	switch event := event.(type) {
	case stt.TranscribedInterim:
		return newTranscriptMessage(string(stt.EventTypeTranscribedInterim), event.ID, event.Transcript)
	case stt.TranscribedSuccess:
		return newTranscriptMessage(string(stt.EventTypeTranscribedSuccess), event.ID, event.Transcript)
	case stt.TranscribedFinalized:
		return newTranscriptMessage(string(stt.EventTypeTranscribedFinalized), event.ID, event.CompleteTranscript)
	case stt.TranscribedError:
		return TranscriptErrorMessage{Type: string(stt.EventTypeTranscribedError), TurnID: event.ID, Message: event.FailureMessage}
	default:
		return nil
	}
}

func newTranscriptMessage(messageType, turnID string, transcript stt.Transcript) TranscriptMessage {
	message := TranscriptMessage{Type: messageType, TurnID: turnID, Text: transcript.Text, Confidence: transcript.Confidence}
	if !transcript.StartedAt.IsZero() {
		startedAt := transcript.StartedAt.UTC()
		message.StartedAt = &startedAt
	}
	if !transcript.EndedAt.IsZero() {
		endedAt := transcript.EndedAt.UTC()
		message.EndedAt = &endedAt
	}
	return message
}

func vadMessage(event vad.Event) any {
	switch event := event.(type) {
	case vad.SpeechStartedEvent:
		return VADMessage{Type: string(vad.EventSpeechStarted), TurnID: event.SpeechTurnID, AudioDurationMS: event.Duration.Milliseconds()}
	case vad.SpeechResumedEvent:
		return VADMessage{Type: string(vad.EventSpeechResumed), TurnID: event.SpeechTurnID, AudioDurationMS: event.Duration.Milliseconds()}
	case vad.PauseEvent:
		return VADMessage{
			Type: string(vad.EventPause), TurnID: event.SpeechTurnID,
			SpeechDurationMS: event.SpeechDuration.Milliseconds(), PauseDurationMS: event.PauseDuration.Milliseconds(),
		}
	case vad.EndTurnEvent:
		return VADMessage{Type: string(vad.EventEndTurn), TurnID: event.SpeechTurnID, SpeechDurationMS: event.SpeechDuration.Milliseconds()}
	default:
		return nil
	}
}
