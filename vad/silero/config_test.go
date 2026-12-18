package silero

import (
	"strings"
	"testing"
	"time"
)

func TestDefaultConfigIsValid(t *testing.T) {
	if err := DefaultConfig("/models/silero_vad.onnx").Validate(); err != nil {
		t.Fatalf("default config should be valid: %v", err)
	}
}

func TestConfigWithDefaultsFillsWindowForSampleRate(t *testing.T) {
	config := Config{ModelPath: "model.onnx", SampleRate: 8000}.withDefaults()
	if config.WindowSizeSamples != 256 || config.SpeechThreshold != 0.5 ||
		config.MinSilenceDuration != 900*time.Millisecond || config.SpeechPadDuration != 150*time.Millisecond {
		t.Fatalf("unexpected defaults %+v", config)
	}
	if config := (Config{ModelPath: "model.onnx"}).withDefaults(); config.SampleRate != 16000 || config.WindowSizeSamples != 512 {
		t.Fatalf("unexpected 16 kHz defaults %+v", config)
	}
}

func TestConfigValidate(t *testing.T) {
	valid := DefaultConfig("model.onnx")
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{name: "model path", mutate: func(c *Config) { c.ModelPath = "" }, want: "model path"},
		{name: "sample rate", mutate: func(c *Config) { c.SampleRate = 44100 }, want: "8000 or 16000"},
		{name: "window", mutate: func(c *Config) { c.WindowSizeSamples = 100 }, want: "window size"},
		{name: "threshold low", mutate: func(c *Config) { c.SpeechThreshold = 0 }, want: "threshold"},
		{name: "threshold high", mutate: func(c *Config) { c.SpeechThreshold = 1 }, want: "threshold"},
		{name: "silence", mutate: func(c *Config) { c.MinSilenceDuration = -1 }, want: "silence"},
		{name: "pad", mutate: func(c *Config) { c.SpeechPadDuration = -1 }, want: "pad"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := valid
			test.mutate(&config)
			if err := config.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestPCM16LEToFloat32RejectsInvalidInput(t *testing.T) {
	if _, _, err := pcm16LEToFloat32(nil, 0); err == nil {
		t.Fatal("expected empty input to be rejected")
	}
	if _, _, err := pcm16LEToFloat32([]byte{1, 2, 3}, 0); err == nil {
		t.Fatal("expected odd byte count to be rejected")
	}
	if _, _, err := pcm16LEToFloat32([]byte{1, 2, 3, 4}, 3); err == nil {
		t.Fatal("expected sample count mismatch to be rejected")
	}
}
