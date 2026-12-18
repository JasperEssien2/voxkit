// Package energy provides a dependency-free voice-activity Detector based on
// RMS loudness. It is far less robust than Silero against background noise,
// but needs no model file or native runtime, which makes it ideal for
// prototypes, tests and quiet, close-talk microphones.
package energy

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/vad"
)

// DefaultThreshold is a reasonable RMS cutoff for close-talk speech.
const DefaultThreshold = 0.02

// Config configures a Detector.
type Config struct {
	// Threshold is the normalized RMS level (0-1) at or above which a frame is
	// speech. Defaults to DefaultThreshold.
	Threshold float64
	// Now returns the detection time. Defaults to time.Now.
	Now func() time.Time
}

// Detector classifies frames by RMS energy. It is stateless and safe for
// concurrent use.
type Detector struct {
	threshold float64
	now       func() time.Time
}

var _ vad.Detector = (*Detector)(nil)

// New validates config and returns a Detector.
func New(config Config) (*Detector, error) {
	if config.Threshold == 0 {
		config.Threshold = DefaultThreshold
	}
	if config.Threshold < 0 || config.Threshold > 1 || math.IsNaN(config.Threshold) {
		return nil, fmt.Errorf("energy vad threshold must be in (0, 1], got %f", config.Threshold)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Detector{threshold: config.Threshold, now: config.Now}, nil
}

// Detect measures the frame's PCM16 RMS (or uses frame.Energy when the frame
// has no data). Confidence is the fraction of the threshold reached, capped at 1.
func (d *Detector) Detect(ctx context.Context, frame audio.Frame) (vad.Result, error) {
	if err := ctx.Err(); err != nil {
		return vad.Result{}, err
	}
	energy := frame.Energy
	if len(frame.Data) > 0 {
		energy = audio.PCM16RMS(frame.Data)
	}
	return vad.Result{
		IsSpeech:   energy >= d.threshold,
		Confidence: math.Min(1, energy/d.threshold),
		Energy:     energy,
		DetectedAt: d.now().UTC(),
	}, nil
}
