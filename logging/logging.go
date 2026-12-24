// Package logging defines the small structured-logging contract that voxkit
// components accept. Any logger with Debug/Info/Error methods taking a message
// and alternating key/value pairs satisfies it, so applications can pass their
// existing logger (or FromSlog(...)) without an adapter.
//
// A nil Logger is always safe: components fall back to Default, which writes
// human-readable lines to standard error at Info level. Set VOXKIT_LOG_LEVEL
// to debug, info, error or off to change that, or pass Nop() to silence a
// component explicitly.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
)

const (
	levelDebug  = "debug"
	levelError  = "error"
	levelOff    = "off"
	levelNone   = "none"
	levelSilent = "silent"
)

// LevelEnv is the environment variable that selects the Default logger's level.
const LevelEnv = "VOXKIT_LOG_LEVEL"

// Logger is the logging contract used throughout voxkit.
type Logger interface {
	Debug(message string, keysAndValues ...any)
	Info(message string, keysAndValues ...any)
	Error(message string, keysAndValues ...any)
}

type nopLogger struct{}

func (nopLogger) Debug(string, ...any) {}
func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}

// Nop returns a Logger that discards every message.
func Nop() Logger { return nopLogger{} }

var (
	defaultOnce   sync.Once
	defaultLogger Logger
)

// Default returns the logger voxkit components use when none is supplied. It
// writes text lines to standard error, at Info level unless VOXKIT_LOG_LEVEL
// says otherwise (debug, info, error, off). It is created once and shared.
func Default() Logger {
	defaultOnce.Do(func() {
		level, enabled := levelFromEnv(os.Getenv(LevelEnv))
		if !enabled {
			defaultLogger = nopLogger{}
			return
		}
		defaultLogger = New(os.Stderr, level)
	})
	return defaultLogger
}

func levelFromEnv(value string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case levelDebug:
		return slog.LevelDebug, true
	case levelError:
		return slog.LevelError, true
	case levelOff, levelNone, levelSilent:
		return slog.LevelError, false
	default:
		return slog.LevelInfo, true
	}
}

// New returns a Logger that writes text lines to w at or above level.
func New(w io.Writer, level slog.Leveler) Logger {
	return FromSlog(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})))
}

// OrDefault returns the first non-nil logger, or Default when none is given.
// Components use it so that an omitted logger logs to the terminal.
func OrDefault(loggers ...Logger) Logger {
	for _, logger := range loggers {
		if logger != nil {
			return logger
		}
	}
	return Default()
}

// OrNop returns the first non-nil logger, or a no-op logger when none is given.
func OrNop(loggers ...Logger) Logger {
	for _, logger := range loggers {
		if logger != nil {
			return logger
		}
	}
	return nopLogger{}
}

// FromSlog adapts a *slog.Logger. A nil logger yields a no-op Logger.
func FromSlog(logger *slog.Logger) Logger {
	if logger == nil {
		return nopLogger{}
	}
	return slogLogger{logger: logger}
}

type slogLogger struct {
	logger *slog.Logger
}

func (l slogLogger) Debug(message string, keysAndValues ...any) {
	l.logger.Log(context.Background(), slog.LevelDebug, message, keysAndValues...)
}

func (l slogLogger) Info(message string, keysAndValues ...any) {
	l.logger.Log(context.Background(), slog.LevelInfo, message, keysAndValues...)
}

func (l slogLogger) Error(message string, keysAndValues ...any) {
	l.logger.Log(context.Background(), slog.LevelError, message, keysAndValues...)
}
