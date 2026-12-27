package llm

import (
	"context"
	"errors"
)

// File is a file a model made.
type File struct {
	Name     string
	MIMEType string
	Data     []byte
}

// ErrNoFiles is returned when a model finished without making any of the files asked for.
var ErrNoFiles = errors.New("the model made none of the requested files")

// FileModel is a model that makes files, such as documents or slide decks, by writing and running code in a sandbox of
// its provider.
type FileModel interface {
	// GenerateFiles asks for files with the given names and returns those the model made, which may not be all.
	GenerateFiles(ctx context.Context, request PromptRequest, names []string) ([]File, error)
}
