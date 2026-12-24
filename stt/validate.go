package stt

import (
	"context"
	"fmt"
	"strings"

	"github.com/JasperEssien2/voxkit/audio"
)

// ValidateStreamArgs checks the arguments every TranscriptionStream
// implementation requires. Providers call it before connecting.
func ValidateStreamArgs(ctx context.Context, speechCh <-chan Speech, emit func(Event) error) error {
	if ctx == nil {
		return fmt.Errorf("transcription context is required")
	}
	if speechCh == nil {
		return fmt.Errorf("speech audio stream is required")
	}
	if emit == nil {
		return fmt.Errorf("stt event emitter is required")
	}
	return nil
}

// ValidatePCMChunk checks that a chunk carries audio in the expected format.
// Frames that leave SampleRate or Channels unset are accepted. When
// requireWholeSamples is true every frame must contain whole 16-bit samples.
func ValidatePCMChunk(speech Speech, sampleRate, channels int, requireWholeSamples bool) error {
	if strings.TrimSpace(speech.ID) == "" {
		return fmt.Errorf("speech audio id is required")
	}
	if len(speech.Frames) == 0 {
		return fmt.Errorf("speech audio contains no frames")
	}
	hasData := false
	for _, frame := range speech.Frames {
		if frame.SampleRate != 0 && frame.SampleRate != sampleRate {
			return fmt.Errorf("speech audio sample rate %d does not match stream sample rate %d", frame.SampleRate, sampleRate)
		}
		if frame.Channels != 0 && frame.Channels != channels {
			return fmt.Errorf("speech audio channel count %d does not match stream channel count %d", frame.Channels, channels)
		}
		if requireWholeSamples && len(frame.Data)%audio.PCM16BytesPerSample != 0 {
			return fmt.Errorf("speech audio PCM frame contains an incomplete 16-bit sample")
		}
		hasData = hasData || len(frame.Data) > 0
	}
	if !hasData {
		return fmt.Errorf("speech audio contains no data")
	}
	return nil
}

// ValidateRecognizeArgs checks the arguments every Recognize implementation
// requires. pcm must hold at least one whole 16-bit sample for each channel.
func ValidateRecognizeArgs(ctx context.Context, pcm []byte, channels int) error {
	if ctx == nil {
		return fmt.Errorf("recognition context is required")
	}
	if len(pcm) == 0 {
		return fmt.Errorf("recognition audio is required")
	}
	if channels <= 0 {
		channels = 1
	}
	if len(pcm)%(channels*audio.PCM16BytesPerSample) != 0 {
		return fmt.Errorf("recognition audio must contain whole %d-channel 16-bit samples", channels)
	}
	return nil
}
