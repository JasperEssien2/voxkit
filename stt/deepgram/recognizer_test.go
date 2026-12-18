package deepgram

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JasperEssien2/voxkit/stt"
)

func TestRecognizeSendsWAVAndParsesTranscript(t *testing.T) {
	var (
		mu      sync.Mutex
		path    string
		query   map[string][]string
		auth    string
		payload []byte
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		path, query, auth = r.URL.Path, r.URL.Query(), r.Header.Get("Authorization")
		payload, _ = io.ReadAll(r.Body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"results":{"channels":[{"alternatives":[{"transcript":" hello there ","confidence":0.9}]}]}}`)
	}))
	defer server.Close()

	transcriber := NewTranscriber(Config{APIKey: "secret", BaseURL: server.URL, SmartFormat: true, Punctuate: true}, nil)
	pcm := make([]byte, 3200)
	transcript, err := transcriber.Recognize(context.Background(), pcm)
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	if transcript.Text != "hello there" || transcript.Confidence != 0.9 {
		t.Fatalf("unexpected transcript %+v", transcript)
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.HasSuffix(path, "/listen") {
		t.Fatalf("unexpected path %q", path)
	}
	if auth != "token secret" {
		t.Fatalf("unexpected authorization header %q", auth)
	}
	if query["model"][0] != "nova-3" || query["language"][0] != "en" || query["smart_format"][0] != "true" {
		t.Fatalf("unexpected query %v", query)
	}
	if len(payload) != 44+len(pcm) || string(payload[:4]) != "RIFF" || binary.LittleEndian.Uint32(payload[24:]) != 16000 {
		t.Fatalf("expected a 16 kHz WAV upload, got %d bytes", len(payload))
	}
}

func TestRecognizeEmptyResultIsNotAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"results":{"channels":[{"alternatives":[{"transcript":""}]}]}}`)
	}))
	defer server.Close()
	transcript, err := NewTranscriber(Config{APIKey: "k", BaseURL: server.URL}, nil).Recognize(context.Background(), make([]byte, 320))
	if err != nil || transcript.Text != "" {
		t.Fatalf("expected an empty transcript, got %+v, %v", transcript, err)
	}
}

func TestRecognizeClassifiesHTTPFailures(t *testing.T) {
	for status, wantRetry := range map[int]bool{http.StatusTooManyRequests: true, http.StatusBadGateway: true, http.StatusUnauthorized: false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := NewTranscriber(Config{APIKey: "k", BaseURL: server.URL}, nil).Recognize(context.Background(), make([]byte, 320))
		server.Close()
		if err == nil || stt.IsRetryable(err) != wantRetry {
			t.Fatalf("status %d: err=%v retryable=%v, want retryable=%v", status, err, stt.IsRetryable(err), wantRetry)
		}
	}
}

func TestRecognizeTimeoutIsRetryable(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	transcriber := NewTranscriber(Config{APIKey: "k", BaseURL: server.URL, RecognizeTimeout: 50 * time.Millisecond}, nil)
	_, err := transcriber.Recognize(context.Background(), make([]byte, 320))
	if err == nil || !stt.IsRetryable(err) {
		t.Fatalf("expected a retryable timeout, got %v", err)
	}
}

func TestRecognizeValidatesInput(t *testing.T) {
	transcriber := NewTranscriber(Config{APIKey: "k"}, nil)
	if _, err := transcriber.Recognize(context.Background(), nil); err == nil {
		t.Fatal("expected an error for empty audio")
	}
	if _, err := transcriber.Recognize(context.Background(), []byte{1}); err == nil {
		t.Fatal("expected an error for a partial sample")
	}
	if _, err := NewTranscriber(Config{}, nil).Recognize(context.Background(), make([]byte, 320)); err == nil {
		t.Fatal("expected an error for a missing api key")
	}
}
