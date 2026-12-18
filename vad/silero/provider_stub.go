//go:build !silero

package silero

import (
	"context"
	"fmt"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/vad"
)

type Provider struct{}

func NewProvider(config Config) (*Provider, error) {
	// Default builds stay portable; real Silero support is enabled with the silero build tag.
	return nil, fmt.Errorf("silero VAD provider requires building with -tags silero and installing ONNX Runtime")
}

func (p *Provider) Detect(ctx context.Context, frame audio.Frame) (vad.Result, error) {
	return vad.Result{}, fmt.Errorf("silero VAD provider is unavailable without -tags silero")
}

func (p *Provider) Close() error {
	return nil
}

func (p *Provider) Reset() error {
	return nil
}
