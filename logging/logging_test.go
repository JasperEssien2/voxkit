package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

type recordingLogger struct{ messages []string }

func (l *recordingLogger) Debug(message string, _ ...any) { l.messages = append(l.messages, message) }
func (l *recordingLogger) Info(message string, _ ...any)  { l.messages = append(l.messages, message) }
func (l *recordingLogger) Error(message string, _ ...any) { l.messages = append(l.messages, message) }

func TestOrNopReturnsFirstNonNilLogger(t *testing.T) {
	recorder := &recordingLogger{}
	logger := OrNop(nil, recorder)
	logger.Info("hello")
	if len(recorder.messages) != 1 || recorder.messages[0] != "hello" {
		t.Fatalf("expected the supplied logger to be used, got %v", recorder.messages)
	}
}

func TestOrNopWithoutLoggersIsSafe(t *testing.T) {
	logger := OrNop()
	logger.Debug("ignored", "key", "value")
	logger.Info("ignored")
	logger.Error("ignored")
	Nop().Info("ignored")
}

func TestFromSlogWritesLevelsAndAttributes(t *testing.T) {
	var buffer bytes.Buffer
	logger := FromSlog(slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})))
	logger.Debug("debug message", "stage", "stt")
	logger.Info("info message")
	logger.Error("error message", "attempt", 2)

	output := buffer.String()
	for _, want := range []string{"level=DEBUG", "debug message", "stage=stt", "level=INFO", "level=ERROR", "attempt=2"} {
		if !strings.Contains(output, want) {
			t.Fatalf("expected %q in slog output:\n%s", want, output)
		}
	}
}

func TestFromSlogNilIsNop(t *testing.T) {
	FromSlog(nil).Info("ignored")
}

func TestOrDefaultPrefersSuppliedLogger(t *testing.T) {
	recorder := &recordingLogger{}
	OrDefault(nil, recorder).Info("hello")
	if len(recorder.messages) != 1 {
		t.Fatalf("expected supplied logger to be used, got %v", recorder.messages)
	}
}

func TestOrDefaultFallsBackToDefault(t *testing.T) {
	if OrDefault() != Default() {
		t.Fatal("expected Default when no logger is supplied")
	}
}

func TestNewHonoursLevel(t *testing.T) {
	var buffer bytes.Buffer
	logger := New(&buffer, slog.LevelInfo)
	logger.Debug("hidden")
	logger.Info("shown")
	if strings.Contains(buffer.String(), "hidden") || !strings.Contains(buffer.String(), "shown") {
		t.Fatalf("unexpected output: %s", buffer.String())
	}
}

func TestLevelFromEnv(t *testing.T) {
	cases := map[string]struct {
		level   slog.Level
		enabled bool
	}{
		"": {slog.LevelInfo, true}, "DEBUG": {slog.LevelDebug, true},
		"error": {slog.LevelError, true}, "off": {slog.LevelError, false}, "junk": {slog.LevelInfo, true},
	}
	for in, want := range cases {
		level, enabled := levelFromEnv(in)
		if level != want.level || enabled != want.enabled {
			t.Fatalf("%q: got %v,%v want %v,%v", in, level, enabled, want.level, want.enabled)
		}
	}
}
