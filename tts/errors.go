package tts

import "errors"

// RetryableError marks a temporary transport or service failure: reconnecting
// and replaying the request is expected to succeed.
type RetryableError struct {
	err error
}

func (e *RetryableError) Error() string { return e.err.Error() }
func (e *RetryableError) Unwrap() error { return e.err }

// MarkRetryable wraps err as a RetryableError. It returns nil for nil and err
// unchanged when it is already retryable.
func MarkRetryable(err error) error {
	if err == nil || IsRetryable(err) {
		return err
	}
	return &RetryableError{err: err}
}

// IsRetryable reports whether err (or any error it wraps) is retryable.
func IsRetryable(err error) bool {
	var retryable *RetryableError
	return errors.As(err, &retryable)
}

// EmptyAudioError identifies a request that the provider completed without
// producing any audio. Keeping it distinct lets callers retry required speech
// while dropping optional, time-sensitive speech.
type EmptyAudioError struct {
	err error
}

func (e *EmptyAudioError) Error() string { return e.err.Error() }
func (e *EmptyAudioError) Unwrap() error { return e.err }

// MarkEmptyAudio wraps err as an EmptyAudioError. It returns nil for nil and
// err unchanged when it is already marked.
func MarkEmptyAudio(err error) error {
	if err == nil || IsEmptyAudio(err) {
		return err
	}
	return &EmptyAudioError{err: err}
}

// IsEmptyAudio reports whether err (or any error it wraps) is an EmptyAudioError.
func IsEmptyAudio(err error) bool {
	var emptyAudio *EmptyAudioError
	return errors.As(err, &emptyAudio)
}
