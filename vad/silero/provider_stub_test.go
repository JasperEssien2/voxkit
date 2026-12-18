//go:build !silero

package silero

import (
	"context"
	"testing"

	"github.com/JasperEssien2/voxkit/audio"
)

func TestStubProviderExplainsHowToEnableSilero(t *testing.T) {
	provider, err := NewProvider(DefaultConfig("model.onnx"))
	if err == nil || provider != nil {
		t.Fatalf("expected the stub to refuse construction, got %v / %v", provider, err)
	}
	var stub Provider
	if _, err := stub.Detect(context.Background(), audio.Frame{}); err == nil {
		t.Fatal("expected the stub detector to fail")
	}
	if stub.Close() != nil || stub.Reset() != nil {
		t.Fatal("stub Close and Reset should be no-ops")
	}
}
