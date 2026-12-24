// Package stttest provides a scriptable stt.Transcriber for tests and offline
// prototyping.
package stttest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/stt"
)

const (
	// recognizeTurnID is the turn ID recorded for Recognize calls.
	recognizeTurnID = "recognize"
)

// Turn records the audio a Transcriber received for one turn.
type Turn struct {
	ID     string
	Audio  []byte
	Chunks int
}

// Transcriber is a fake stt.Transcriber that follows the real providers'
// protocol: one turn at a time, an optional interim event per chunk, then a
// success event (when text is non-empty) and a finalized event per turn.
// Safe for concurrent use.
type Transcriber struct {
	// Transcribe returns the text for a finalized turn. Returning an error
	// emits a TranscribedError for the turn. Defaults to an empty transcript.
	Transcribe func(turnID string, audio []byte) (string, error)
	// EmitInterims emits a TranscribedInterim after every chunk with the
	// number of bytes received so far.
	EmitInterims bool

	mu    sync.Mutex
	turns []Turn
}

var _ stt.Provider = (*Transcriber)(nil)

// Fixed returns a Transcriber that answers every turn with text.
func Fixed(text string) *Transcriber {
	return &Transcriber{Transcribe: func(string, []byte) (string, error) { return text, nil }}
}

// Turns returns a copy of every finalized turn, in order.
func (t *Transcriber) Turns() []Turn {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Turn(nil), t.turns...)
}

// Recognize implements the one-shot stt.Recognizer shape. It calls Transcribe
// with the turn ID "recognize", records the audio as a turn, and returns the
// text as a transcript (an error from Transcribe is returned as-is).
func (t *Transcriber) Recognize(ctx context.Context, pcm []byte) (stt.Transcript, error) {
	if err := stt.ValidateRecognizeArgs(ctx, pcm, 1); err != nil {
		return stt.Transcript{}, err
	}
	t.mu.Lock()
	t.turns = append(t.turns, Turn{ID: recognizeTurnID, Audio: append([]byte(nil), pcm...), Chunks: 1})
	t.mu.Unlock()
	if t.Transcribe == nil {
		return stt.Transcript{}, nil
	}
	text, err := t.Transcribe(recognizeTurnID, pcm)
	if err != nil {
		return stt.Transcript{}, err
	}
	return stt.Transcript{Text: strings.TrimSpace(text), Confidence: 1}, nil
}

func (t *Transcriber) TranscriptionStream(ctx context.Context, speechCh <-chan stt.Speech, emit func(stt.Event) error) error {
	if err := stt.ValidateStreamArgs(ctx, speechCh, emit); err != nil {
		return err
	}
	var pending *Turn
	var startedAt, endedAt time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case speech, ok := <-speechCh:
			if !ok {
				if pending != nil {
					return fmt.Errorf("stttest: stream closed with unfinalized speech %q", pending.ID)
				}
				return nil
			}
			switch speech.Type {
			case stt.SpeechTypeChunk:
				if pending != nil && pending.ID != speech.ID {
					return fmt.Errorf("stttest: received speech %q before finalizing %q", speech.ID, pending.ID)
				}
				if pending == nil {
					pending = &Turn{ID: speech.ID}
					startedAt = speech.StartedAt
				}
				endedAt = speech.EndedAt
				pending.Audio = append(pending.Audio, audio.Concat(speech.Frames)...)
				pending.Chunks++
				if t.EmitInterims {
					if err := emit(stt.TranscribedInterim{
						ID: speech.ID, Type: stt.EventTypeTranscribedInterim,
						Transcript: stt.Transcript{Text: fmt.Sprintf("[%d bytes]", len(pending.Audio)), StartedAt: startedAt, EndedAt: endedAt},
					}); err != nil {
						return err
					}
				}
			case stt.SpeechTypeFinalizeTurn:
				turn := Turn{ID: speech.ID}
				if pending != nil {
					if pending.ID != speech.ID {
						return fmt.Errorf("stttest: cannot finalize %q while %q is pending", speech.ID, pending.ID)
					}
					turn = *pending
				}
				pending = nil
				t.mu.Lock()
				t.turns = append(t.turns, turn)
				t.mu.Unlock()
				if err := t.finalize(turn, startedAt, endedAt, emit); err != nil {
					return err
				}
				startedAt, endedAt = time.Time{}, time.Time{}
			default:
				return fmt.Errorf("stttest: unsupported speech type %d", speech.Type)
			}
		}
	}
}

func (t *Transcriber) finalize(turn Turn, startedAt, endedAt time.Time, emit func(stt.Event) error) error {
	text := ""
	if t.Transcribe != nil {
		var err error
		text, err = t.Transcribe(turn.ID, turn.Audio)
		if err != nil {
			return emit(stt.TranscribedError{ID: turn.ID, FailureMessage: err.Error(), Type: stt.EventTypeTranscribedError})
		}
	}
	transcript := stt.Transcript{Text: strings.TrimSpace(text), Confidence: 1, StartedAt: startedAt, EndedAt: endedAt}
	if transcript.Text != "" {
		if err := emit(stt.TranscribedSuccess{ID: turn.ID, Transcript: transcript, Type: stt.EventTypeTranscribedSuccess}); err != nil {
			return err
		}
	}
	return emit(stt.TranscribedFinalized{ID: turn.ID, CompleteTranscript: transcript, Type: stt.EventTypeTranscribedFinalized})
}
