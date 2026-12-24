package tts

import "testing"

func TestVoiceFilterMatches(t *testing.T) {
	voice := Voice{
		ID: "aura-2-thalia-en", Name: "thalia", Gender: "female", Accent: "American",
		Languages: []string{"en-US"}, Tags: []string{"Energetic"},
	}
	for name, test := range map[string]struct {
		filter VoiceFilter
		want   bool
	}{
		"zero":            {VoiceFilter{}, true},
		"language prefix": {VoiceFilter{Language: "EN"}, true},
		"other language":  {VoiceFilter{Language: "es"}, false},
		"partial code":    {VoiceFilter{Language: "e"}, false},
		"gender":          {VoiceFilter{Gender: "Female"}, true},
		"male":            {VoiceFilter{Gender: "male"}, false},
		"accent":          {VoiceFilter{Accent: "british"}, false},
		"search tag":      {VoiceFilter{Search: "energ"}, true},
		"search miss":     {VoiceFilter{Search: "calm"}, false},
		"all must match":  {VoiceFilter{Gender: "female", Language: "es"}, false},
	} {
		if got := test.filter.Matches(voice); got != test.want {
			t.Errorf("%s: got %v, want %v", name, got, test.want)
		}
	}
}
