// Package respond streams a language-model reply as speakable phrases.
//
// Voice agents should start speaking as soon as the first sentence exists,
// not when the whole reply is done. Generator wraps any llm.Model, pushes
// streamed deltas through a phrase.Buffer and emits each completed phrase
// (ready for a tts.StreamSynthesizer) while also assembling the full reply.
//
// Prompting (system prompt, history, context) stays with the caller: build an
// llm.PromptRequest for your product and hand it to Stream.
package respond

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/phrase"
)

// ErrEmptyResponse is returned when the model finished without any content
// (and did not choose silence).
var ErrEmptyResponse = errors.New("generated response was empty")

// Phrase is one speakable piece of the reply.
type Phrase struct {
	// Index counts phrases from zero within one reply.
	Index int
	Text  string
}

// Result is the aggregate reply.
type Result struct {
	// Text is the complete reply. After a failure it holds the text received
	// before the failure.
	Text string
	// Phrases is the number of phrases emitted.
	Phrases int
	// Silent reports that the model answered with the silence marker.
	Silent bool
}

// Generator turns streaming model output into phrases. It is safe for
// concurrent use; each Stream call has its own buffer.
type Generator struct {
	model          llm.Model
	silenceMarker  string
	minClauseRunes int
	maxPhraseRunes int
}

// Option customizes a Generator.
type Option func(*Generator)

// WithSilenceMarker lets the model decline to speak by replying with exactly
// marker (case-insensitive, surrounding whitespace ignored). Such a reply
// emits no phrases and yields Result.Silent. The marker must not contain
// sentence or clause punctuation and should be short, so the phrase buffer
// never releases it before the reply completes; "[[SILENCE]]" works well.
func WithSilenceMarker(marker string) Option {
	return func(g *Generator) { g.silenceMarker = strings.TrimSpace(marker) }
}

// WithPhrasePolicy overrides when phrases are released; see phrase.Buffer.
func WithPhrasePolicy(minClauseRunes, maxPhraseRunes int) Option {
	return func(g *Generator) {
		g.minClauseRunes = minClauseRunes
		g.maxPhraseRunes = maxPhraseRunes
	}
}

// New returns a Generator for model.
func New(model llm.Model, options ...Option) *Generator {
	generator := &Generator{model: model}
	for _, option := range options {
		if option != nil {
			option(generator)
		}
	}
	return generator
}

// Generate runs the request and returns the complete reply without
// per-phrase callbacks.
func (g *Generator) Generate(ctx context.Context, request llm.PromptRequest) (Result, error) {
	return g.Stream(ctx, request, func(Phrase) error { return nil })
}

// Stream runs the request, calling emit for every completed phrase in order.
// An error from emit aborts the model stream and is returned.
func (g *Generator) Stream(ctx context.Context, request llm.PromptRequest, emit func(Phrase) error) (Result, error) {
	if g == nil || g.model == nil {
		return Result{}, fmt.Errorf("llm model is required")
	}
	if emit == nil {
		return Result{}, fmt.Errorf("phrase emitter is required")
	}

	state := streamState{
		generator: g,
		emit:      emit,
		buffer:    phrase.Buffer{MinClauseRunes: g.minClauseRunes, MaxPhraseRunes: g.maxPhraseRunes},
	}
	err := g.model.Stream(ctx, request, state.handle)
	result := Result{Text: strings.TrimSpace(state.text.String()), Phrases: state.phrases, Silent: state.silent}
	if err != nil {
		return result, err
	}
	if state.streamErr != nil {
		return result, state.streamErr
	}
	if result.Text == "" && !result.Silent {
		return Result{}, ErrEmptyResponse
	}
	return result, nil
}

type streamState struct {
	generator *Generator
	emit      func(Phrase) error
	buffer    phrase.Buffer
	text      strings.Builder
	phrases   int
	sawChunk  bool
	silent    bool
	streamErr error
}

func (s *streamState) handle(event llm.StreamEvent) error {
	switch event.Type {
	case llm.StreamEventTypeChunk:
		if event.Chunk == nil {
			return fmt.Errorf("llm stream chunk payload is required")
		}
		s.sawChunk = true
		s.text.WriteString(event.Chunk.Delta)
		return s.emitAll(s.buffer.PushSpeechDelta(event.Chunk.Delta))
	case llm.StreamEventTypeDone:
		if event.Done == nil {
			return fmt.Errorf("llm stream done payload is required")
		}
		if s.isSilence(event.Done.Content) {
			s.silent = true
			s.buffer.Reset()
			s.text.Reset()
			return nil
		}
		if !s.sawChunk {
			if err := s.emitAll(s.buffer.PushSpeechDelta(event.Done.Content)); err != nil {
				return err
			}
		}
		if err := s.emitAll(s.buffer.Flush()); err != nil {
			return err
		}
		s.text.Reset()
		s.text.WriteString(event.Done.Content)
	case llm.StreamEventTypeError:
		if event.Error != nil {
			s.streamErr = errors.New(event.Error.Message)
		}
	case llm.StreamEventTypeInProgress:
	}
	return nil
}

func (s *streamState) isSilence(content string) bool {
	marker := s.generator.silenceMarker
	return marker != "" && strings.EqualFold(strings.TrimSpace(content), marker)
}

func (s *streamState) emitAll(texts []string) error {
	for _, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if err := s.emit(Phrase{Index: s.phrases, Text: text}); err != nil {
			return err
		}
		s.phrases++
	}
	return nil
}
