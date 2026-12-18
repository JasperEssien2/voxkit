package ttsclient

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConvertTextToSpeechUsesOneShotEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/proxy/v1/text-to-speech/voice-1" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("output_format") != "pcm_16000" || r.Header.Get(apiKeyHeader) != "test-key" {
			t.Errorf("unexpected query or API key: %s, %s", r.URL.RawQuery, r.Header.Get(apiKeyHeader))
		}
		var body struct {
			Text         string `json:"text"`
			ModelID      string `json:"model_id"`
			LanguageCode string `json:"language_code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body.Text != "hello" || body.ModelID != "eleven_flash_v2_5" || body.LanguageCode != "en" {
			t.Errorf("unexpected body: %#v", body)
		}
		_, _ = w.Write([]byte{1, 2})
	}))
	defer server.Close()
	client := newHTTPTestClient(t, server.URL+"/proxy", "eleven_flash_v2_5")

	audio, err := client.ConvertTextToSpeech(t.Context(), TextToSpeechConvertRequest{Text: " hello ", LanguageCode: "en"})
	if err != nil || string(audio) != string([]byte{1, 2}) {
		t.Fatalf("convert: %v, %v", audio, err)
	}
}

func TestConvertTextToDialogueUsesOneShotEndpoint(t *testing.T) {
	stability := 0.35
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/text-to-dialogue" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Inputs   []TextToDialogueInput `json:"inputs"`
			ModelID  string                `json:"model_id"`
			Settings *DialogueSettings     `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if len(body.Inputs) != 1 || body.Inputs[0].Text != "[softly] Hello" || body.Inputs[0].VoiceID != "voice-1" {
			t.Errorf("unexpected inputs: %#v", body.Inputs)
		}
		if body.ModelID != "eleven_v3_conversational" || body.Settings == nil || body.Settings.Stability == nil || *body.Settings.Stability != stability {
			t.Errorf("unexpected options: %#v", body)
		}
		_, _ = w.Write([]byte{3, 4})
	}))
	defer server.Close()
	client := newHTTPTestClient(t, server.URL, "eleven_v3_conversational")

	audio, err := client.ConvertTextToDialogue(t.Context(), TextToDialogueConvertRequest{
		Inputs:   []TextToDialogueInput{{Text: "[softly] Hello", VoiceID: "voice-1"}},
		Settings: &DialogueSettings{Stability: &stability},
	})
	if err != nil || string(audio) != string([]byte{3, 4}) {
		t.Fatalf("convert: %v, %v", audio, err)
	}
}

func TestConvertReturnsTypedHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("request-id", "request-1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":"quota exceeded"}`))
	}))
	defer server.Close()
	client := newHTTPTestClient(t, server.URL, "eleven_flash_v2_5")

	_, err := client.ConvertTextToSpeech(t.Context(), TextToSpeechConvertRequest{Text: "hello"})
	var apiErr *HTTPError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests || apiErr.Message != "quota exceeded" || apiErr.RequestID != "request-1" {
		t.Fatalf("unexpected HTTP error: %#v (%v)", apiErr, err)
	}
}

func newHTTPTestClient(t *testing.T, baseURL, model string) *Client {
	t.Helper()
	client, err := NewClient(Config{
		APIKey: "test-key", BaseURL: baseURL, VoiceID: "voice-1", ModelID: model, OutputFormat: OutputFormatPCM16000,
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}
