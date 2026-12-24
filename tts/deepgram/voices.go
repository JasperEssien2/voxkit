package deepgram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/JasperEssien2/voxkit/internal/httpx"
	"github.com/JasperEssien2/voxkit/tts"
)

const (
	modelsPath           = "/v1/models"
	includeOutdatedQuery = "include_outdated=true"
	maxErrorBodyBytes    = 4 << 10

	tagFeminine  = "feminine"
	tagMasculine = "masculine"
	genderFemale = "female"
	genderMale   = "male"
)

var (
	_ tts.VoiceLister = (*Synthesizer)(nil)
	_ tts.VoiceLister = (*VoiceLister)(nil)
)

// VoiceLister reads Deepgram's model catalog. Deepgram has no separate voice
// resource: every text-to-speech model is one voice.
type VoiceLister struct {
	config Config
}

// NewVoiceLister uses only the APIKey and BaseURL of config.
func NewVoiceLister(config Config) *VoiceLister {
	return &VoiceLister{config: config.withDefaults()}
}

// ListVoices implements tts.VoiceLister. Each Voice.ID is a value for
// Config.Model. filter.Category is ElevenLabs-only and ignored.
func (s *Synthesizer) ListVoices(ctx context.Context, filter tts.VoiceFilter) ([]tts.Voice, error) {
	return (&VoiceLister{config: s.config}).ListVoices(ctx, filter)
}

type modelsResponse struct {
	TTS []struct {
		Name          string   `json:"name"`
		CanonicalName string   `json:"canonical_name"`
		Architecture  string   `json:"architecture"`
		Languages     []string `json:"languages"`
		Metadata      struct {
			Accent   string   `json:"accent"`
			Age      string   `json:"age"`
			Sample   string   `json:"sample"`
			Tags     []string `json:"tags"`
			UseCases []string `json:"use_cases"`
		} `json:"metadata"`
	} `json:"tts"`
}

// ListVoices implements tts.VoiceLister.
func (l *VoiceLister) ListVoices(ctx context.Context, filter tts.VoiceFilter) ([]tts.Voice, error) {
	if ctx == nil {
		return nil, fmt.Errorf("list voices context is required")
	}
	if l.config.APIKey == "" {
		return nil, fmt.Errorf("deepgram api key is required")
	}
	endpoint, err := modelsEndpoint(l.config.BaseURL, filter.IncludeOutdated)
	if err != nil {
		return nil, err
	}

	requestCtx, cancel := context.WithTimeout(ctx, defaultSynthesisTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create deepgram list voices request: %w", err)
	}
	request.Header.Set(httpx.HeaderAuthorization, httpx.AuthTokenPrefix+l.config.APIKey)

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		err = fmt.Errorf("list deepgram voices: %w", err)
		if ctx.Err() == nil {
			return nil, tts.MarkRetryable(err)
		}
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
		err := fmt.Errorf("list deepgram voices: http %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= http.StatusInternalServerError {
			return nil, tts.MarkRetryable(err)
		}
		return nil, err
	}

	var models modelsResponse
	if err := json.NewDecoder(response.Body).Decode(&models); err != nil {
		return nil, fmt.Errorf("decode deepgram voices: %w", err)
	}
	var voices []tts.Voice
	for _, model := range models.TTS {
		voice := tts.Voice{
			ID: model.CanonicalName, Name: model.Name, Languages: model.Languages,
			Gender: genderFromTags(model.Metadata.Tags), Accent: model.Metadata.Accent, Age: model.Metadata.Age,
			UseCases: model.Metadata.UseCases, PreviewURL: model.Metadata.Sample,
			Architecture: model.Architecture, Tags: model.Metadata.Tags,
		}
		if filter.Matches(voice) {
			voices = append(voices, voice)
		}
	}
	return voices, nil
}

// modelsEndpoint accepts the same base URL forms as synthesis, including bare
// hosts and websocket schemes.
func modelsEndpoint(baseURL string, includeOutdated bool) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	if !strings.Contains(baseURL, httpx.SchemeSeparator) {
		baseURL = httpx.PrefixHTTPS + baseURL
	}
	endpoint, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("parse deepgram base url: %w", err)
	}
	switch endpoint.Scheme {
	case httpx.SchemeWS:
		endpoint.Scheme = httpx.SchemeHTTP
	case httpx.SchemeWSS:
		endpoint.Scheme = httpx.SchemeHTTPS
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + modelsPath
	if includeOutdated {
		endpoint.RawQuery = includeOutdatedQuery
	}
	return endpoint.String(), nil
}

// genderFromTags converts Deepgram's "feminine" and "masculine" tags to the
// values tts.Voice uses.
func genderFromTags(tags []string) string {
	for _, tag := range tags {
		switch strings.ToLower(tag) {
		case tagFeminine:
			return genderFemale
		case tagMasculine:
			return genderMale
		}
	}
	return ""
}
