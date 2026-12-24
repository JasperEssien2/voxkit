package llm

import "errors"

// Attachment is a file sent to the model along with the prompt. The model must accept its type: images are widely
// supported, documents such as PDF only by some models and providers.
type Attachment struct {
	Name     string
	MIMEType string // for example "image/png" or "application/pdf"
	Data     []byte
}

// ErrTruncated is returned when a reply stopped at the completion token limit, so it is incomplete.
var ErrTruncated = errors.New("llm reply was cut off at the completion token limit")
