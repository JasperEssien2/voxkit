package elevenlabs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/JasperEssien2/voxkit/tts"
)

func TestListVoicesFollowsPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/voices" || r.URL.Query().Get("category") != "premade" || r.Header.Get("xi-api-key") != "key" {
			t.Errorf("unexpected request %s %v", r.URL, r.Header)
		}
		if r.URL.Query().Get("next_page_token") == "" {
			_, _ = io.WriteString(w, `{"has_more":true,"next_page_token":"two","voices":[{"voice_id":"a","name":"Ada","category":"premade",
				"labels":{"gender":"female","accent":"british","use_case":"narration"},
				"verified_languages":[{"language":"en","model_id":"m","locale":"en-GB"},{"language":"en","model_id":"n"}]}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"has_more":false,"next_page_token":null,"voices":[{"voice_id":"b","name":"Bo","labels":{"language":"es"}}]}`)
	}))
	defer server.Close()

	lister, err := NewVoiceLister(Config{APIKey: "key", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	voices, err := lister.ListVoices(context.Background(), tts.VoiceFilter{Category: "premade"})
	if err != nil {
		t.Fatal(err)
	}
	if len(voices) != 2 || voices[0].ID != "a" || voices[1].ID != "b" {
		t.Fatalf("unexpected voices %+v", voices)
	}
	if !slices.Equal(voices[0].Languages, []string{"en", "en-GB"}) || voices[0].Gender != "female" ||
		!slices.Equal(voices[0].UseCases, []string{"narration"}) {
		t.Fatalf("unexpected mapping %+v", voices[0])
	}
}

func TestListVoicesFromSynthesizerAndErrors(t *testing.T) {
	for status, retryable := range map[int]bool{http.StatusUnauthorized: false, http.StatusServiceUnavailable: true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		synthesizer, err := NewSynthesizer(Config{APIKey: "key", BaseURL: server.URL, VoiceID: "a"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = synthesizer.ListVoices(context.Background(), tts.VoiceFilter{})
		server.Close()
		if err == nil || tts.IsRetryable(err) != retryable {
			t.Errorf("status %d: got %v", status, err)
		}
	}
}
