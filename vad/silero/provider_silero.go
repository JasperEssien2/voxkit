//go:build silero

package silero

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/streamer45/silero-vad-go/speech"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/vad"
)

type Provider struct {
	mu     sync.Mutex
	config Config
	// Silero keeps recurrent state between inference windows, so access is serialized.
	detector *speech.Detector
}

func NewProvider(config Config) (*Provider, error) {
	config = config.withDefaults()
	if err := config.Validate(); err != nil {
		return nil, err
	}

	detector, err := speech.NewDetector(speech.DetectorConfig{
		ModelPath:            config.ModelPath,
		SampleRate:           config.SampleRate,
		Threshold:            config.SpeechThreshold,
		MinSilenceDurationMs: int(config.MinSilenceDuration / time.Millisecond),
		SpeechPadMs:          int(config.SpeechPadDuration / time.Millisecond),
	})
	if err != nil {
		return nil, fmt.Errorf("create silero detector: %w", err)
	}

	return &Provider{
		config:   config,
		detector: detector,
	}, nil
}

func (p *Provider) Detect(ctx context.Context, frame audio.Frame) (vad.Result, error) {
	if p == nil || p.detector == nil {
		return vad.Result{}, fmt.Errorf("silero provider is not initialized")
	}
	if err := p.validateFrame(frame); err != nil {
		return vad.Result{}, err
	}

	pcm, energy, err := pcm16LEToFloat32(frame.Data, p.config.WindowSizeSamples)
	if err != nil {
		return vad.Result{}, err
	}

	// Infer returns the probability that this fixed-size audio window contains speech.
	p.mu.Lock()
	probability, err := p.detector.Infer(pcm)
	p.mu.Unlock()
	if err != nil {
		return vad.Result{}, fmt.Errorf("silero infer: %w", err)
	}

	return vad.Result{
		IsSpeech:   probability >= p.config.SpeechThreshold,
		Confidence: float64(probability),
		Energy:     energy,
		DetectedAt: time.Now().UTC(),
	}, nil
}

func (p *Provider) Close() error {
	if p == nil || p.detector == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.detector.Destroy()
}

func (p *Provider) Reset() error {
	if p == nil || p.detector == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.detector.Reset()
}

func (p *Provider) validateFrame(frame audio.Frame) error {
	if frame.Channels != 0 && frame.Channels != 1 {
		return fmt.Errorf("silero requires mono audio, got %d channels", frame.Channels)
	}
	if p.config.RequireFrameSampleRate && frame.SampleRate == 0 {
		return fmt.Errorf("silero frame sample rate is required")
	}
	if frame.SampleRate != 0 && frame.SampleRate != p.config.SampleRate {
		return fmt.Errorf("silero sample rate mismatch: provider=%d frame=%d", p.config.SampleRate, frame.SampleRate)
	}
	return nil
}
