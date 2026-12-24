package ttsclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	voicesPath     = "/v2/voices"
	voicesPageSize = 100

	queryPageSize      = "page_size"
	queryCategory      = "category"
	queryNextPageToken = "next_page_token"
)

// Voice is one voice available to the account.
type Voice struct {
	VoiceID           string             `json:"voice_id"`
	Name              string             `json:"name"`
	Category          string             `json:"category"`
	Description       string             `json:"description"`
	PreviewURL        string             `json:"preview_url"`
	Labels            map[string]string  `json:"labels"`
	VerifiedLanguages []VerifiedLanguage `json:"verified_languages"`
}

// VerifiedLanguage is a language a voice has been verified to speak.
type VerifiedLanguage struct {
	Language string `json:"language"`
	ModelID  string `json:"model_id"`
	Accent   string `json:"accent"`
	Locale   string `json:"locale"`
}

// ListVoicesRequest narrows ListVoices. Empty fields are not sent.
type ListVoicesRequest struct {
	Category string
}

// ListVoices returns every voice available to the account, following all
// pages.
func (c *Client) ListVoices(ctx context.Context, request ListVoicesRequest) ([]Voice, error) {
	if ctx == nil {
		return nil, fmt.Errorf("elevenlabs list voices context is required")
	}
	query := url.Values{queryPageSize: {strconv.Itoa(voicesPageSize)}}
	if category := strings.TrimSpace(request.Category); category != "" {
		query.Set(queryCategory, category)
	}

	var voices []Voice
	for {
		var page struct {
			Voices        []Voice `json:"voices"`
			HasMore       bool    `json:"has_more"`
			NextPageToken string  `json:"next_page_token"`
		}
		if err := c.getJSON(ctx, c.restEndpoint(voicesPath, query), &page); err != nil {
			return nil, err
		}
		voices = append(voices, page.Voices...)
		if !page.HasMore {
			return voices, nil
		}
		if page.NextPageToken == "" || page.NextPageToken == query.Get(queryNextPageToken) {
			return nil, fmt.Errorf("elevenlabs list voices returned no new page token")
		}
		query.Set(queryNextPageToken, page.NextPageToken)
	}
}

func (c *Client) getJSON(ctx context.Context, endpoint *url.URL, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return fmt.Errorf("create elevenlabs HTTP request: %w", err)
	}
	if headers := c.config.Headers.Clone(); headers != nil {
		request.Header = headers
	}
	request.Header.Set(apiKeyHeader, c.config.APIKey)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("send elevenlabs HTTP request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, err := io.ReadAll(io.LimitReader(response.Body, maximumHTTPErrorBody))
		if err != nil {
			return fmt.Errorf("read elevenlabs HTTP error response: %w", err)
		}
		return &HTTPError{
			StatusCode: response.StatusCode, Status: response.Status,
			Message: extractHTTPErrorMessage(body), RequestID: response.Header.Get(requestIDHeader),
		}
	}
	if err := json.NewDecoder(response.Body).Decode(target); err != nil {
		return fmt.Errorf("decode elevenlabs HTTP response: %w", err)
	}
	return nil
}
