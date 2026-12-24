package tts

import (
	"context"
	"slices"
	"strings"
)

// VoiceLister lists the voices a provider offers. It is separate from Provider
// so that synthesizers without a voice catalog stay valid.
type VoiceLister interface {
	// ListVoices returns every voice matching filter. The zero VoiceFilter
	// returns all of them. Errors can be checked with IsRetryable.
	ListVoices(ctx context.Context, filter VoiceFilter) ([]Voice, error)
}

// Voice describes one voice. Providers publish different metadata, so any
// field other than ID and Name may be empty.
type Voice struct {
	// ID selects this voice when synthesizing. Use it as Config.Model with
	// Deepgram (for example "aura-2-thalia-en") and as Config.VoiceID with
	// ElevenLabs.
	ID   string
	Name string
	// Languages holds language codes such as "en" or "en-US". ElevenLabs
	// reports the languages a voice is labelled or verified for; its
	// multilingual models may speak others too.
	Languages []string
	// Gender is lower case: usually "female", "male" or "neutral".
	Gender      string
	Accent      string
	Age         string
	Description string
	UseCases    []string
	// PreviewURL links to a sample recording of the voice.
	PreviewURL string
	// Category is specific to ElevenLabs: "premade", "cloned", "generated" or
	// "professional". Deepgram leaves it empty.
	Category string
	// Architecture is specific to Deepgram: the model family, such as
	// "aura-2". ElevenLabs leaves it empty, as its voices and models are
	// chosen separately.
	Architecture string
	// Tags is specific to Deepgram: traits such as "deep" or "smooth".
	Tags []string
}

// VoiceFilter narrows ListVoices. Empty fields match everything, and set
// fields must all match. Matching ignores case.
type VoiceFilter struct {
	// Language matches a code exactly or by its prefix: "en" matches "en-US".
	Language string
	Gender   string
	Accent   string
	// Search matches part of the name, ID, description, use cases or tags.
	Search string
	// Category is specific to ElevenLabs (see Voice.Category). Deepgram
	// ignores it.
	Category string
	// IncludeOutdated is specific to Deepgram: it also returns older versions
	// of its models. ElevenLabs ignores it.
	IncludeOutdated bool
}

// Matches reports whether voice satisfies the fields that every provider
// supports: Language, Gender, Accent and Search. It is meant for VoiceLister
// implementations, which handle the provider-specific fields themselves.
func (f VoiceFilter) Matches(voice Voice) bool {
	if gender := strings.TrimSpace(f.Gender); gender != "" && !strings.EqualFold(gender, voice.Gender) {
		return false
	}
	if accent := strings.TrimSpace(f.Accent); accent != "" && !strings.EqualFold(accent, voice.Accent) {
		return false
	}
	if language := strings.ToLower(strings.TrimSpace(f.Language)); language != "" &&
		!slices.ContainsFunc(voice.Languages, func(code string) bool {
			code = strings.ToLower(code)
			return code == language || strings.HasPrefix(code, language+"-")
		}) {
		return false
	}
	search := strings.ToLower(strings.TrimSpace(f.Search))
	if search == "" {
		return true
	}
	fields := append([]string{voice.Name, voice.ID, voice.Description}, voice.UseCases...)
	return slices.ContainsFunc(append(fields, voice.Tags...), func(field string) bool {
		return strings.Contains(strings.ToLower(field), search)
	})
}
