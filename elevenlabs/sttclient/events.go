package sttclient

import "fmt"

const (
	eventBufferSize            = 32
	errorBufferSize            = 1
	inputAudioChunkMessageType = "input_audio_chunk"
	apiKeyHeader               = "xi-api-key"
	closeReason                = "User ended session"
)

type EventType string

const (
	EventSessionStarted                    EventType = "session_started"
	EventPartialTranscript                 EventType = "partial_transcript"
	EventCommittedTranscript               EventType = "committed_transcript"
	EventCommittedTranscriptWithTimestamps EventType = "committed_transcript_with_timestamps"
	EventCommittedTranscriptEntities       EventType = "committed_transcript_entities"
	EventWarning                           EventType = "warning"
	EventError                             EventType = "error"
	EventAuthError                         EventType = "auth_error"
	EventQuotaExceeded                     EventType = "quota_exceeded"
	EventCommitThrottled                   EventType = "commit_throttled"
	EventUnacceptedTerms                   EventType = "unaccepted_terms"
	EventRateLimited                       EventType = "rate_limited"
	EventQueueOverflow                     EventType = "queue_overflow"
	EventResourceExhausted                 EventType = "resource_exhausted"
	EventSessionTimeLimitExceeded          EventType = "session_time_limit_exceeded"
	EventInputError                        EventType = "input_error"
	EventInvalidRequest                    EventType = "invalid_request"
	EventChunkSizeExceeded                 EventType = "chunk_size_exceeded"
	EventInsufficientAudioActivity         EventType = "insufficient_audio_activity"
	EventTranscriberError                  EventType = "transcriber_error"
)

// Event is a server event received from the realtime speech-to-text API.
// Use Type to select the corresponding concrete event type.
//
//sumtype:decl
type Event interface {
	Type() EventType
	isSpeechToTextEvent()
}

type WordType string

const (
	WordTypeWord    WordType = "word"
	WordTypeSpacing WordType = "spacing"
)

type Word struct {
	Text       string   `json:"text"`
	Start      float64  `json:"start"`
	End        float64  `json:"end"`
	Type       WordType `json:"type,omitempty"`
	SpeakerID  string   `json:"speaker_id,omitempty"`
	LogProb    float64  `json:"logprob,omitempty"`
	Characters []string `json:"characters,omitempty"`
}

type Entity struct {
	Text       string `json:"text"`
	EntityType string `json:"entity_type"`
	StartChar  int    `json:"start_char"`
	EndChar    int    `json:"end_char"`
}

type SessionConfig struct {
	SampleRate               int            `json:"sample_rate"`
	AudioFormat              AudioFormat    `json:"audio_format"`
	LanguageCode             string         `json:"language_code"`
	CommitStrategy           CommitStrategy `json:"commit_strategy"`
	VADSilenceThresholdSecs  float64        `json:"vad_silence_threshold_secs"`
	VADThreshold             float64        `json:"vad_threshold"`
	MinSpeechDurationMS      int            `json:"min_speech_duration_ms"`
	MinSilenceDurationMS     int            `json:"min_silence_duration_ms"`
	ModelID                  string         `json:"model_id"`
	EnableLogging            bool           `json:"enable_logging"`
	IncludeTimestamps        bool           `json:"include_timestamps"`
	IncludeLanguageDetection bool           `json:"include_language_detection"`
	Keyterms                 []string       `json:"keyterms"`
	NoVerbatim               bool           `json:"no_verbatim"`
}

type SessionStartedEvent struct {
	MessageType EventType     `json:"message_type"`
	SessionID   string        `json:"session_id"`
	Config      SessionConfig `json:"config"`
}

func (e SessionStartedEvent) Type() EventType    { return e.MessageType }
func (SessionStartedEvent) isSpeechToTextEvent() {}

type PartialTranscriptEvent struct {
	MessageType EventType `json:"message_type"`
	Text        string    `json:"text"`
}

func (e PartialTranscriptEvent) Type() EventType    { return e.MessageType }
func (PartialTranscriptEvent) isSpeechToTextEvent() {}

type CommittedTranscriptEvent struct {
	MessageType EventType `json:"message_type"`
	Text        string    `json:"text"`
}

func (e CommittedTranscriptEvent) Type() EventType    { return e.MessageType }
func (CommittedTranscriptEvent) isSpeechToTextEvent() {}

type CommittedTranscriptWithTimestampsEvent struct {
	MessageType  EventType `json:"message_type"`
	Text         string    `json:"text"`
	LanguageCode string    `json:"language_code"`
	Words        []Word    `json:"words"`
}

func (e CommittedTranscriptWithTimestampsEvent) Type() EventType    { return e.MessageType }
func (CommittedTranscriptWithTimestampsEvent) isSpeechToTextEvent() {}

type CommittedTranscriptEntitiesEvent struct {
	MessageType EventType `json:"message_type"`
	Text        string    `json:"text"`
	Entities    []Entity  `json:"entities"`
}

func (e CommittedTranscriptEntitiesEvent) Type() EventType    { return e.MessageType }
func (CommittedTranscriptEntitiesEvent) isSpeechToTextEvent() {}

type WarningEvent struct {
	MessageType EventType `json:"message_type"`
	Warning     string    `json:"warning"`
}

func (e WarningEvent) Type() EventType    { return e.MessageType }
func (WarningEvent) isSpeechToTextEvent() {}

// ErrorEvent is the common wire shape for every error message type.
type ErrorEvent struct {
	MessageType EventType `json:"message_type"`
	Message     string    `json:"error"`
}

func (e ErrorEvent) Type() EventType    { return e.MessageType }
func (ErrorEvent) isSpeechToTextEvent() {}

type APIError struct {
	Type    EventType
	Message string
}

func (e *APIError) Error() string {
	if e.Type == "" {
		return "elevenlabs speech-to-text websocket: " + e.Message
	}
	return fmt.Sprintf("elevenlabs speech-to-text websocket: %s: %s", e.Type, e.Message)
}
