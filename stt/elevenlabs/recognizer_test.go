package elevenlabs

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/stt"
)

func TestRecognizeUploadsWAVAndReturnsText(t *testing.T) {
	type upload struct {
		path, apiKey string
		fields       map[string]string
		file         []byte
	}
	got := make(chan upload, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := upload{path: r.URL.Path, apiKey: r.Header.Get("xi-api-key"), fields: map[string]string{}}
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("content type: %v", err)
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(part)
			if part.FormName() == "file" {
				u.file = data
			} else {
				u.fields[part.FormName()] = string(data)
			}
		}
		got <- u
		_, _ = io.WriteString(w, `{"text":" hello world ","language_code":"eng","language_probability":0.99,"words":[]}`)
	}))
	defer server.Close()

	transcriber := NewTranscriber(Config{APIKey: "secret", BaseURL: server.URL, Language: "en"}, nil)
	pcm := make([]byte, 3200)
	transcript, err := transcriber.Recognize(context.Background(), pcm)
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	if transcript.Text != "hello world" {
		t.Fatalf("unexpected transcript %+v", transcript)
	}
	u := <-got
	if u.path != "/v1/speech-to-text" || u.apiKey != "secret" {
		t.Fatalf("unexpected request path=%q key=%q", u.path, u.apiKey)
	}
	if u.fields["model_id"] != "scribe_v1" || u.fields["language_code"] != "en" {
		t.Fatalf("unexpected form fields %v", u.fields)
	}
	if len(u.file) != 44+len(pcm) || string(u.file[:4]) != "RIFF" {
		t.Fatalf("expected a WAV upload, got %d bytes", len(u.file))
	}
}

func TestRecognizeClassifiesHTTPFailures(t *testing.T) {
	for status, wantRetry := range map[int]bool{http.StatusTooManyRequests: true, http.StatusServiceUnavailable: true, http.StatusUnauthorized: false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"detail":{"status":"x","message":"nope"}}`)
		}))
		_, err := NewTranscriber(Config{APIKey: "k", BaseURL: server.URL}, nil).Recognize(context.Background(), make([]byte, 320))
		server.Close()
		if err == nil || stt.IsRetryable(err) != wantRetry {
			t.Fatalf("status %d: err=%v retryable=%v, want %v", status, err, stt.IsRetryable(err), wantRetry)
		}
	}
}

func TestRecognizeTimeoutIsRetryable(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	transcriber := NewTranscriber(Config{APIKey: "k", BaseURL: server.URL, RecognizeTimeout: 50 * time.Millisecond}, nil)
	if _, err := transcriber.Recognize(context.Background(), make([]byte, 320)); err == nil || !stt.IsRetryable(err) {
		t.Fatalf("expected a retryable timeout, got %v", err)
	}
}

func TestRecognizeValidatesInput(t *testing.T) {
	transcriber := NewTranscriber(Config{APIKey: "k"}, nil)
	if _, err := transcriber.Recognize(context.Background(), nil); err == nil {
		t.Fatal("expected an error for empty audio")
	}
	if _, err := NewTranscriber(Config{}, nil).Recognize(context.Background(), make([]byte, 320)); err == nil {
		t.Fatal("expected an error for a missing api key")
	}
}
