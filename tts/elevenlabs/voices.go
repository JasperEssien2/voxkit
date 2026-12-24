package elevenlabs

import (
	"context"
	"fmt"
	"slices"
	"strings"

	elevenlabstts "github.com/JasperEssien2/voxkit/elevenlabs/ttsclient"
	"github.com/JasperEssien2/voxkit/tts"
)

const (
	labelGender      = "gender"
	labelAccent      = "accent"
	labelAge         = "age"
	labelDescription = "description"
	labelUseCase     = "use_case"
	labelLanguage    = "language"
)

var (
	_ tts.VoiceLister = (*Synthesizer)(nil)
	_ tts.VoiceLister = (*VoiceLister)(nil)
)

// VoiceLister lists the voices available to an ElevenLabs account. Unlike a
// Synthesizer it needs no VoiceID, so it can be used to choose one.
type VoiceLister struct {
	client voiceClient
}

type voiceClient interface {
	ListVoices(context.Context, elevenlabstts.ListVoicesRequest) ([]elevenlabstts.Voice, error)
}

// NewVoiceLister uses only the APIKey and BaseURL of config.
func NewVoiceLister(config Config) (*VoiceLister, error) {
	config = config.withDefaults()
	client, err := elevenlabstts.NewClient(elevenlabstts.Config{APIKey: config.APIKey, BaseURL: config.BaseURL})
	if err != nil {
		return nil, err
	}
	return &VoiceLister{client: client}, nil
}

// ListVoices implements tts.VoiceLister. Each Voice.ID is a value for
// Config.VoiceID. filter.IncludeOutdated is Deepgram-only and ignored.
func (s *Synthesizer) ListVoices(ctx context.Context, filter tts.VoiceFilter) ([]tts.Voice, error) {
	client, ok := s.client.(voiceClient)
	if !ok {
		return nil, fmt.Errorf("elevenlabs client cannot list voices")
	}
	return (&VoiceLister{client: client}).ListVoices(ctx, filter)
}

// ListVoices implements tts.VoiceLister.
func (l *VoiceLister) ListVoices(ctx context.Context, filter tts.VoiceFilter) ([]tts.Voice, error) {
	if ctx == nil {
		return nil, fmt.Errorf("list voices context is required")
	}
	requestCtx, cancel := context.WithTimeout(ctx, defaultSynthesisTimeout)
	defer cancel()
	listed, err := l.client.ListVoices(requestCtx, elevenlabstts.ListVoicesRequest{Category: filter.Category})
	if err != nil {
		err = fmt.Errorf("list elevenlabs voices: %w", err)
		if requestCtx.Err() != nil && ctx.Err() == nil {
			return nil, tts.MarkRetryable(err)
		}
		return nil, classifyError(err)
	}
	var voices []tts.Voice
	for _, item := range listed {
		if voice := toVoice(item); filter.Matches(voice) {
			voices = append(voices, voice)
		}
	}
	return voices, nil
}

func toVoice(item elevenlabstts.Voice) tts.Voice {
	voice := tts.Voice{
		ID: item.VoiceID, Name: item.Name, Category: item.Category, PreviewURL: item.PreviewURL,
		Gender: strings.ToLower(item.Labels[labelGender]), Accent: item.Labels[labelAccent], Age: item.Labels[labelAge],
		Description: item.Description,
	}
	if voice.Description == "" {
		voice.Description = item.Labels[labelDescription]
	}
	if useCase := item.Labels[labelUseCase]; useCase != "" {
		voice.UseCases = []string{useCase}
	}
	addLanguage := func(code string) {
		if code != "" && !slices.Contains(voice.Languages, code) {
			voice.Languages = append(voice.Languages, code)
		}
	}
	addLanguage(item.Labels[labelLanguage])
	for _, verified := range item.VerifiedLanguages {
		addLanguage(verified.Language)
		addLanguage(verified.Locale)
	}
	return voice
}
