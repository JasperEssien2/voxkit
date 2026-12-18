package vad_test

import (
	"fmt"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/vad"
)

// A TurnDetector turns per-frame speech decisions into turn events. Any
// detector (Silero, energy, a remote model) can supply the decisions.
func ExampleTurnDetector() {
	turns, _ := vad.NewTurnDetector(vad.TurnConfig{
		SpeechPadDuration:      60 * time.Millisecond,
		MaxSegmentDuration:     10 * time.Second,
		PauseDuration:          200 * time.Millisecond,
		EndTurnSilenceDuration: 400 * time.Millisecond,
		NewTurnID:              func() string { return "turn-1" },
	})
	// 120ms of speech followed by 420ms of silence, in 30ms frames.
	decisions := append(repeat(true, 4), repeat(false, 14)...)
	for i, isSpeech := range decisions {
		frame := audio.Frame{Sequence: int64(i + 1), Duration: 30 * time.Millisecond}
		for _, event := range turns.Push(frame, isSpeech) {
			switch event := event.(type) {
			case vad.SpeechStartedEvent:
				fmt.Printf("speech started: %d frames\n", len(event.Frames))
			case vad.PauseEvent:
				fmt.Printf("pause after %s of speech\n", event.SpeechDuration)
			case vad.EndTurnEvent:
				fmt.Printf("turn %s ended\n", event.SpeechTurnID)
			}
		}
	}
	// Output:
	// speech started: 6 frames
	// pause after 120ms of speech
	// turn turn-1 ended
}

func repeat(value bool, n int) []bool {
	out := make([]bool, n)
	for i := range out {
		out[i] = value
	}
	return out
}
