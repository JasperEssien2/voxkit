package stt

import "errors"

// RetryableError marks a temporary transport or service failure (rate limit,
// server error, timeout): repeating the request is expected to succeed.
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
