package elevenlabs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/JasperEssien2/voxkit/audio"
	elevenlabssttws "github.com/JasperEssien2/voxkit/elevenlabs/sttclient"
	"github.com/JasperEssien2/voxkit/stt"
)

var _ stt.Provider = (*Transcriber)(nil)

// Recognize transcribes one complete clip of raw PCM16 audio (at the configured
// SampleRate, mono) with a single HTTP request to ElevenLabs' batch
// speech-to-text API. It needs no stream, turns or VAD, and is safe for
// concurrent use. Config.RecognizeModel selects the batch model.
//
// Failures that are worth retrying (rate limits, server errors, timeouts) can be
// detected with stt.IsRetryable. ElevenLabs reports no per-transcript
// confidence, so Transcript.Confidence is zero.
func (s *Transcriber) Recognize(ctx context.Context, pcm []byte) (stt.Transcript, error) {
	if err := stt.ValidateRecognizeArgs(ctx, pcm, s.config.Channels); err != nil {
		return stt.Transcript{}, err
	}
	if err := s.config.validate(); err != nil {
		return stt.Transcript{}, err
	}
	if s.config.AudioFormat == elevenlabssttws.AudioFormatULaw8000 {
		return stt.Transcript{}, fmt.Errorf("elevenlabs one-shot recognition requires PCM16 audio, not %q", s.config.AudioFormat)
	}
	wav, err := audio.PCM16ToWAV(pcm, s.config.SampleRate, s.config.Channels)
	if err != nil {
		return stt.Transcript{}, fmt.Errorf("prepare audio for elevenlabs: %w", err)
	}
	client, err := elevenlabssttws.NewClient(s.webSocketConfig())
	if err != nil {
		return stt.Transcript{}, err
	}

	requestCtx, cancel := context.WithTimeout(ctx, s.config.RecognizeTimeout)
	defer cancel()
	result, err := client.Transcribe(requestCtx, elevenlabssttws.TranscribeRequest{
		Audio: wav, ModelID: s.config.RecognizeModel, LanguageCode: s.config.Language,
	})
	if err != nil {
		if requestCtx.Err() != nil && ctx.Err() == nil {
			return stt.Transcript{}, stt.MarkRetryable(fmt.Errorf("elevenlabs HTTP stt timed out after %s: %w", s.config.RecognizeTimeout, err))
		}
		return stt.Transcript{}, classifyRecognizeError(fmt.Errorf("transcribe speech with elevenlabs HTTP API: %w", err))
	}
	return stt.Transcript{Text: strings.TrimSpace(result.Text)}, nil
}

func classifyRecognizeError(err error) error {
	var httpErr *elevenlabssttws.HTTPError
	if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusTooManyRequests || httpErr.StatusCode >= http.StatusInternalServerError) {
		return stt.MarkRetryable(err)
	}
	var networkErr interface{ Timeout() bool }
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return stt.MarkRetryable(err)
	}
	return err
}
