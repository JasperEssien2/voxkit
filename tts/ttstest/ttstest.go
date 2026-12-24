// Package ttstest provides a scriptable tts.Provider for tests and offline
// prototyping.
package ttstest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/internal/rates"
	"github.com/JasperEssien2/voxkit/tts"
)

const (
	// audioPerRune is how much silence the fake emits for each character.
	audioPerRune = 10 * time.Millisecond
)

// Synthesizer is a fake tts.Provider following the real providers' protocol:
// requests are served serially, each yielding audio chunks and then one
// finalized marker (with Cleared set when the request's Clear channel closes).
// Safe for concurrent use.
type Synthesizer struct {
	// AudioFor returns the PCM16 audio for text. Defaults to 10ms of silence
	// per character at SampleRate.
	AudioFor func(text string) []byte
	// ChunkBytes splits audio into chunks of at most this size. Zero emits
	// the audio as one chunk.
	ChunkBytes int
	// ChunkDelay waits between chunks, so tests can clear mid-request.
	ChunkDelay time.Duration
	// SampleRate is used for durations and default audio. Defaults to 16000.
	SampleRate int
	// Err, when set, is returned for every request instead of audio.
	Err error
	// Voices is the catalog ListVoices filters.
	Voices []tts.Voice

	mu       sync.Mutex
	requests []string
}

var (
	_ tts.Provider    = (*Synthesizer)(nil)
	_ tts.VoiceLister = (*Synthesizer)(nil)
)

// ListVoices returns the Voices matching filter, or Err when set. It ignores
// the provider-specific filter fields.
func (s *Synthesizer) ListVoices(ctx context.Context, filter tts.VoiceFilter) ([]tts.Voice, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.Err != nil {
		return nil, s.Err
	}
	var voices []tts.Voice
	for _, voice := range s.Voices {
		if filter.Matches(voice) {
			voices = append(voices, voice)
		}
	}
	return voices, nil
}

// Requests returns the text of every request received, in order.
func (s *Synthesizer) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

func (s *Synthesizer) sampleRate() int {
	if s.SampleRate > 0 {
		return s.SampleRate
	}
	return rates.Hz16000
}

func (s *Synthesizer) audioFor(text string) []byte {
	if s.AudioFor != nil {
		return s.AudioFor(text)
	}
	return make([]byte, len([]rune(text))*audio.PCM16Bytes(audioPerRune, s.sampleRate(), 1))
}

func (s *Synthesizer) Synthesize(ctx context.Context, text string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("synthesis text is required")
	}
	s.mu.Lock()
	s.requests = append(s.requests, text)
	s.mu.Unlock()
	if s.Err != nil {
		return nil, s.Err
	}
	return s.audioFor(text), nil
}

func (s *Synthesizer) SynthesizeStream(ctx context.Context, requestsCh <-chan tts.Request, emit func(tts.Audio) error) error {
	if err := tts.ValidateStreamArgs(ctx, requestsCh, emit); err != nil {
		return err
	}
	var sequence int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case request, ok := <-requestsCh:
			if !ok {
				return nil
			}
			if err := s.serve(ctx, request, &sequence, emit); err != nil {
				return err
			}
		}
	}
}

func (s *Synthesizer) serve(ctx context.Context, request tts.Request, sequence *int64, emit func(tts.Audio) error) error {
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return fmt.Errorf("synthesis text is required")
	}
	s.mu.Lock()
	s.requests = append(s.requests, text)
	s.mu.Unlock()
	if s.Err != nil {
		return s.Err
	}
	finalize := func(cleared bool) error {
		return emit(tts.Audio{Sequence: *sequence, Text: text, CreatedAt: time.Now().UTC(), Finalized: true, Cleared: cleared})
	}
	data := s.audioFor(text)
	chunkBytes := s.ChunkBytes
	if chunkBytes <= 0 || chunkBytes > len(data) {
		chunkBytes = len(data)
	}
	for offset := 0; offset < len(data); offset += chunkBytes {
		if closed(request.Clear) {
			return finalize(true)
		}
		end := min(offset+chunkBytes, len(data))
		*sequence++
		chunk := append([]byte(nil), data[offset:end]...)
		if err := emit(tts.Audio{
			Sequence: *sequence, Data: chunk, Text: text,
			Duration: audio.PCM16Duration(len(chunk), s.sampleRate(), 1), CreatedAt: time.Now().UTC(),
		}); err != nil {
			return err
		}
		if s.ChunkDelay > 0 && end < len(data) {
			timer := time.NewTimer(s.ChunkDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-request.Clear:
				timer.Stop()
				return finalize(true)
			case <-timer.C:
			}
		}
	}
	return finalize(closed(request.Clear))
}

func closed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
