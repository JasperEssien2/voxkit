package deepgram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	restlisten "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/listen/v1/rest"
	clientInterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"
	listen "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/listen"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/stt"
)

var _ stt.Provider = (*Transcriber)(nil)

// Recognize transcribes one complete clip of raw PCM16 audio (in the configured
// SampleRate and Channels) with a single request to Deepgram's pre-recorded
// API. It needs no stream, turns or VAD, and is safe for concurrent use.
//
// Failures that are worth retrying (rate limits, server errors, timeouts) can be
// detected with stt.IsRetryable.
func (s *Transcriber) Recognize(ctx context.Context, pcm []byte) (stt.Transcript, error) {
	if err := stt.ValidateRecognizeArgs(ctx, pcm, s.config.Channels); err != nil {
		return stt.Transcript{}, err
	}
	if err := s.config.validate(); err != nil {
		return stt.Transcript{}, err
	}
	// Deepgram's pre-recorded API accepts containers; wrapping the PCM in a WAV
	// header tells it the sample rate and channel count without extra options.
	wav, err := audio.PCM16ToWAV(pcm, s.config.SampleRate, s.config.Channels)
	if err != nil {
		return stt.Transcript{}, fmt.Errorf("prepare audio for deepgram: %w", err)
	}

	requestCtx, cancel := context.WithTimeout(ctx, s.config.RecognizeTimeout)
	defer cancel()
	client := listen.NewREST(s.config.APIKey, &clientInterfaces.ClientOptions{Host: s.config.BaseURL})
	if client == nil {
		return stt.Transcript{}, fmt.Errorf("create deepgram REST stt client")
	}
	response, err := restlisten.New(client).FromStream(requestCtx, bytes.NewReader(wav), &clientInterfaces.PreRecordedTranscriptionOptions{
		Model:        s.config.Model,
		Language:     s.config.Language,
		SmartFormat:  s.config.SmartFormat,
		Punctuate:    s.config.Punctuate,
		Multichannel: s.config.Channels > 1,
	})
	if err != nil {
		if requestCtx.Err() != nil && ctx.Err() == nil {
			return stt.Transcript{}, stt.MarkRetryable(fmt.Errorf("deepgram REST stt timed out after %s: %w", s.config.RecognizeTimeout, err))
		}
		return stt.Transcript{}, classifyRecognizeError(fmt.Errorf("transcribe speech with deepgram REST stt: %w", err))
	}
	if response == nil || response.Results == nil {
		return stt.Transcript{}, fmt.Errorf("deepgram REST stt returned no results")
	}

	var parts []string
	var confidence float64
	for _, channel := range response.Results.Channels {
		if len(channel.Alternatives) == 0 {
			continue
		}
		if text := strings.TrimSpace(channel.Alternatives[0].Transcript); text != "" {
			parts = append(parts, text)
			confidence += channel.Alternatives[0].Confidence
		}
	}
	transcript := stt.Transcript{Text: strings.Join(parts, " ")}
	if len(parts) > 0 {
		transcript.Confidence = confidence / float64(len(parts))
	}
	return transcript, nil
}

func classifyRecognizeError(err error) error {
	var statusErr *clientInterfaces.StatusError
	if errors.As(err, &statusErr) && statusErr.Resp != nil &&
		(statusErr.Resp.StatusCode == http.StatusTooManyRequests || statusErr.Resp.StatusCode >= http.StatusInternalServerError) {
		return stt.MarkRetryable(err)
	}
	var networkErr interface{ Timeout() bool }
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return stt.MarkRetryable(err)
	}
	return err
}
