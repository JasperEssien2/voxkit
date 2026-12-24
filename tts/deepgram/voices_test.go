package deepgram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JasperEssien2/voxkit/tts"
)

func TestListVoices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.URL.Query().Get("include_outdated") != "true" || r.Header.Get("Authorization") != "Token key" {
			t.Errorf("unexpected request %s %v", r.URL, r.Header)
		}
		_, _ = io.WriteString(w, `{"stt":[{"name":"nova"}],"tts":[
			{"name":"zeus","canonical_name":"aura-2-zeus-en","architecture":"aura-2","languages":["en","en-US"],
			 "metadata":{"accent":"American","age":"Adult","sample":"https://example.com/z.wav","tags":["masculine","deep"],"use_cases":["IVR"]}},
			{"name":"thalia","canonical_name":"aura-2-thalia-en","languages":["en"],"metadata":{"tags":["feminine"]}}]}`)
	}))
	defer server.Close()

	synthesizer := NewSynthesizer(Config{APIKey: "key", BaseURL: server.URL}, nil)
	voices, err := synthesizer.ListVoices(context.Background(), tts.VoiceFilter{Gender: "male", IncludeOutdated: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(voices) != 1 || voices[0].ID != "aura-2-zeus-en" || voices[0].Gender != "male" ||
		voices[0].Accent != "American" || voices[0].PreviewURL != "https://example.com/z.wav" {
		t.Fatalf("unexpected voices %+v", voices)
	}
}

func TestListVoicesErrors(t *testing.T) {
	for status, retryable := range map[int]bool{http.StatusUnauthorized: false, http.StatusTooManyRequests: true, http.StatusBadGateway: true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		_, err := NewVoiceLister(Config{APIKey: "key", BaseURL: server.URL}).ListVoices(context.Background(), tts.VoiceFilter{})
		server.Close()
		if err == nil || tts.IsRetryable(err) != retryable {
			t.Errorf("status %d: got %v", status, err)
		}
	}
	if _, err := NewVoiceLister(Config{}).ListVoices(context.Background(), tts.VoiceFilter{}); err == nil {
		t.Error("expected a missing api key to be rejected")
	}
}
