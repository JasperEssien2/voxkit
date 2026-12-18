package audio_test

import (
	"fmt"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
)

// A Framer re-chunks network audio into the fixed windows a VAD model needs.
func ExampleFramer() {
	framer, _ := audio.NewFramer(audio.FramerConfig{SampleRate: 16000, FrameSamples: 512})
	frames := framer.Push(make([]byte, 2500), time.Now())
	fmt.Printf("%d frames of %s, %d bytes pending\n", len(frames), framer.FrameDuration(), framer.Pending())
	// Output: 2 frames of 32ms, 452 bytes pending
}
