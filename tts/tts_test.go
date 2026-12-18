package tts

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestMarkRetryablePreservesCause(t *testing.T) {
	cause := errors.New("temporary transport failure")
	err := MarkRetryable(cause)
	if !IsRetryable(err) {
		t.Fatal("expected retryable classification")
	}
	if !errors.Is(err, cause) {
		t.Fatal("expected retryable error to preserve its cause")
	}
	if MarkRetryable(err) != err {
		t.Fatal("expected retryable marking to be idempotent")
	}
	if err.Error() != cause.Error() {
		t.Fatalf("expected message to be preserved, got %q", err.Error())
	}
}

func TestRetryableEmptyAudioKeepsBothClassifications(t *testing.T) {
	cause := errors.New("provider completed without audio")
	err := MarkRetryable(MarkEmptyAudio(cause))
	if !IsRetryable(err) {
		t.Fatal("expected empty audio to remain retryable")
	}
	if !IsEmptyAudio(err) {
		t.Fatal("expected empty-audio classification through retry wrapper")
	}
	if !errors.Is(err, cause) {
		t.Fatal("expected classifications to preserve the original cause")
	}
	if MarkEmptyAudio(err) != err {
		t.Fatal("expected empty-audio marking to be idempotent")
	}
}

func TestClassificationSurvivesWrapping(t *testing.T) {
	err := fmt.Errorf("stream failed: %w", MarkRetryable(errors.New("reset")))
	if !IsRetryable(err) {
		t.Fatal("expected classification to survive fmt.Errorf wrapping")
	}
}

func TestMarkingNilReturnsNil(t *testing.T) {
	if MarkRetryable(nil) != nil || MarkEmptyAudio(nil) != nil {
		t.Fatal("marking nil must return nil")
	}
	if IsRetryable(nil) || IsEmptyAudio(nil) {
		t.Fatal("nil must not be classified")
	}
	if IsRetryable(errors.New("plain")) {
		t.Fatal("an unmarked error must not be retryable")
	}
}

func TestValidateStreamArgs(t *testing.T) {
	requests := make(chan Request)
	emit := func(Audio) error { return nil }
	//nolint:staticcheck // A nil context is exactly what this test checks.
	if err := ValidateStreamArgs(nil, requests, emit); err == nil {
		t.Fatal("expected nil context to be rejected")
	}
	if err := ValidateStreamArgs(context.Background(), nil, emit); err == nil {
		t.Fatal("expected nil request stream to be rejected")
	}
	if err := ValidateStreamArgs(context.Background(), requests, nil); err == nil {
		t.Fatal("expected nil emitter to be rejected")
	}
	if err := ValidateStreamArgs(context.Background(), requests, emit); err != nil {
		t.Fatalf("expected valid arguments, got %v", err)
	}
}
