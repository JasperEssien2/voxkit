package ttsclient

import (
	"fmt"
	"strings"
)

type OutputFormat string

const (
	OutputFormatALaw8000     OutputFormat = "alaw_8000"
	OutputFormatMP32205032   OutputFormat = "mp3_22050_32"
	OutputFormatMP32400048   OutputFormat = "mp3_24000_48"
	OutputFormatMP34410032   OutputFormat = "mp3_44100_32"
	OutputFormatMP34410064   OutputFormat = "mp3_44100_64"
	OutputFormatMP34410096   OutputFormat = "mp3_44100_96"
	OutputFormatMP344100128  OutputFormat = "mp3_44100_128"
	OutputFormatMP344100192  OutputFormat = "mp3_44100_192"
	OutputFormatOpus4800032  OutputFormat = "opus_48000_32"
	OutputFormatOpus4800064  OutputFormat = "opus_48000_64"
	OutputFormatOpus4800096  OutputFormat = "opus_48000_96"
	OutputFormatOpus48000128 OutputFormat = "opus_48000_128"
	OutputFormatOpus48000192 OutputFormat = "opus_48000_192"
	OutputFormatPCM8000      OutputFormat = "pcm_8000"
	OutputFormatPCM16000     OutputFormat = "pcm_16000"
	OutputFormatPCM22050     OutputFormat = "pcm_22050"
	OutputFormatPCM24000     OutputFormat = "pcm_24000"
	OutputFormatPCM32000     OutputFormat = "pcm_32000"
	OutputFormatPCM44100     OutputFormat = "pcm_44100"
	OutputFormatPCM48000     OutputFormat = "pcm_48000"
	OutputFormatULaw8000     OutputFormat = "ulaw_8000"
	OutputFormatWAV8000      OutputFormat = "wav_8000"
	OutputFormatWAV16000     OutputFormat = "wav_16000"
	OutputFormatWAV22050     OutputFormat = "wav_22050"
	OutputFormatWAV24000     OutputFormat = "wav_24000"
	OutputFormatWAV32000     OutputFormat = "wav_32000"
	OutputFormatWAV44100     OutputFormat = "wav_44100"
	OutputFormatWAV48000     OutputFormat = "wav_48000"
)

type TextNormalization string

const (
	TextNormalizationAuto TextNormalization = "auto"
	TextNormalizationOn   TextNormalization = "on"
	TextNormalizationOff  TextNormalization = "off"
)

type VoiceSettings struct {
	Stability       *float64 `json:"stability,omitempty"`
	UseSpeakerBoost *bool    `json:"use_speaker_boost,omitempty"`
	SimilarityBoost *float64 `json:"similarity_boost,omitempty"`
	Style           *float64 `json:"style,omitempty"`
	Speed           *float64 `json:"speed,omitempty"`
}

type PronunciationDictionaryLocator struct {
	PronunciationDictionaryID string `json:"pronunciation_dictionary_id"`
	VersionID                 string `json:"version_id,omitempty"`
}

type Alignment struct {
	Characters            []string `json:"chars"`
	CharacterStartTimesMS []int    `json:"char_start_times_ms"`
	CharacterDurationsMS  []int    `json:"char_durations_ms"`
}

// WebSocketEvent is the closed set of message shapes received from an
// ElevenLabs synthesis WebSocket.
type WebSocketEvent interface {
	isWebSocketEvent()
}

// WebSocketAudioEvent contains one decoded audio chunk and its optional alignments.
type WebSocketAudioEvent struct {
	Audio               []byte
	Alignment           *Alignment
	NormalizedAlignment *Alignment
}

func (*WebSocketAudioEvent) isWebSocketEvent() {}

// WebSocketFinalAudioForTurnEvent marks the exact end of one dialogue turn's audio.
type WebSocketFinalAudioForTurnEvent struct {
	IsFinalAudioForTurn bool
}

func (*WebSocketFinalAudioForTurnEvent) isWebSocketEvent() {}

// WebSocketFinalEvent marks the end of the socket's closing flush sequence.
type WebSocketFinalEvent struct {
	IsFinal bool
}

func (*WebSocketFinalEvent) isWebSocketEvent() {}

// WebSocketError contains the error payload sent immediately before ElevenLabs
// closes the WebSocket with Code.
type WebSocketError struct {
	Message    string
	Identifier string
	Code       int
	Param      *string
}

func (*WebSocketError) isWebSocketEvent() {}

func (e *WebSocketError) Error() string {
	return "elevenlabs synthesis websocket: " + e.Message
}

func validOutputFormat(format OutputFormat) bool {
	switch format {
	case OutputFormatALaw8000,
		OutputFormatMP32205032, OutputFormatMP32400048, OutputFormatMP34410032,
		OutputFormatMP34410064, OutputFormatMP34410096, OutputFormatMP344100128, OutputFormatMP344100192,
		OutputFormatOpus4800032, OutputFormatOpus4800064, OutputFormatOpus4800096, OutputFormatOpus48000128, OutputFormatOpus48000192,
		OutputFormatPCM8000, OutputFormatPCM16000, OutputFormatPCM22050, OutputFormatPCM24000, OutputFormatPCM32000, OutputFormatPCM44100, OutputFormatPCM48000,
		OutputFormatULaw8000,
		OutputFormatWAV8000, OutputFormatWAV16000, OutputFormatWAV22050, OutputFormatWAV24000, OutputFormatWAV32000, OutputFormatWAV44100, OutputFormatWAV48000:
		return true
	default:
		return false
	}
}

func validateVoiceID(voiceID string) error {
	voiceID = strings.TrimSpace(voiceID)
	if voiceID == "" {
		return fmt.Errorf("elevenlabs voice id is required")
	}
	if strings.ContainsAny(voiceID, invalidVoiceIDChars) {
		return fmt.Errorf("elevenlabs voice id contains invalid path characters")
	}
	return nil
}

func validateVoiceSettings(settings *VoiceSettings) error {
	if settings == nil {
		return nil
	}
	for name, value := range map[string]*float64{
		"stability": settings.Stability, "similarity boost": settings.SimilarityBoost, "style": settings.Style,
	} {
		if value != nil && (*value < 0 || *value > 1) {
			return fmt.Errorf("elevenlabs voice %s must be between 0 and 1", name)
		}
	}
	if settings.Speed != nil && (*settings.Speed < minSpeed || *settings.Speed > maxSpeed) {
		return fmt.Errorf("elevenlabs voice speed must be between 0.7 and 1.2")
	}
	return nil
}

func validatePronunciationDictionaries(locators []PronunciationDictionaryLocator) error {
	const maximumPronunciationDictionaries = 3

	if len(locators) > maximumPronunciationDictionaries {
		return fmt.Errorf("elevenlabs accepts at most %d pronunciation dictionaries", maximumPronunciationDictionaries)
	}
	for _, locator := range locators {
		if strings.TrimSpace(locator.PronunciationDictionaryID) == "" {
			return fmt.Errorf("elevenlabs pronunciation dictionary id is required")
		}
	}
	return nil
}
