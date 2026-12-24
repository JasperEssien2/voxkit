package deepgram

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	msgInterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/listen/v1/websocket/interfaces"
	clientInterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"
	listen "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/listen"

	"github.com/JasperEssien2/voxkit/internal/httpx"
	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/stt"
)

const (
	endpointingDisabled = "false"
	unknownErrorMessage = "unknown error"
)

type liveTranscriptionClient interface {
	Connect() bool
	Write([]byte) (int, error)
	Finalize() error
	Stop()
}

type liveTranscriptionClientFactory func(
	context.Context,
	*clientInterfaces.ClientOptions,
	*clientInterfaces.LiveTranscriptionOptions,
	msgInterfaces.LiveMessageChan,
) (liveTranscriptionClient, error)

type pendingSpeech struct {
	audio   stt.Speech
	failure error
}

type deepgramStreamState struct {
	pending *pendingSpeech
}

type deepgramStream struct {
	client       liveTranscriptionClient
	handler      *liveMessageHandler
	emitSTTEvent func(stt.Event) error
	state        deepgramStreamState
}

// Transcriber streams already-segmented speech audio to Deepgram's live
// transcription API.
type Transcriber struct {
	config    Config
	appLogger logging.Logger
	newClient liveTranscriptionClientFactory
}

func NewTranscriber(config Config, appLogger logging.Logger) *Transcriber {
	return &Transcriber{
		config:    config.withDefaults(),
		appLogger: logging.OrDefault(appLogger),
		newClient: newDeepgramLiveClient,
	}
}

func (s *Transcriber) TranscriptionStream(ctx context.Context, audioCh <-chan stt.Speech, emitSTTEvent func(stt.Event) error) error {
	if err := s.validateStream(ctx, audioCh, emitSTTEvent); err != nil {
		return err
	}

	handler := newLiveMessageHandler()
	client, err := s.connectStream(ctx, handler)
	if err != nil {
		return err
	}
	defer client.Stop()

	s.appLogger.Debug("[STT] Deepgram stream connected")
	stream := &deepgramStream{client: client, handler: handler, emitSTTEvent: emitSTTEvent}
	return s.runStream(ctx, audioCh, stream)
}

func (s *Transcriber) validateStream(ctx context.Context, audioCh <-chan stt.Speech, emitSTTEvent func(stt.Event) error) error {
	if err := stt.ValidateStreamArgs(ctx, audioCh, emitSTTEvent); err != nil {
		return err
	}
	return s.config.validate()
}

func (s *Transcriber) connectStream(ctx context.Context, handler *liveMessageHandler) (liveTranscriptionClient, error) {
	clientOptions := &clientInterfaces.ClientOptions{
		Host:            deepgramWebsocketHost(s.config.BaseURL),
		EnableKeepAlive: true,
		APIKey:          s.config.APIKey,
	}
	transcriptionOptions := &clientInterfaces.LiveTranscriptionOptions{
		Model:          s.config.Model,
		Language:       s.config.Language,
		Encoding:       s.config.Encoding,
		SampleRate:     s.config.SampleRate,
		Channels:       s.config.Channels,
		SmartFormat:    s.config.SmartFormat,
		Punctuate:      s.config.Punctuate,
		InterimResults: true,
		Endpointing:    endpointingDisabled,
	}

	client, err := s.newClient(ctx, clientOptions, transcriptionOptions, handler)
	if err != nil {
		return nil, fmt.Errorf("create deepgram streaming stt client: %w", err)
	}
	if client == nil {
		return nil, fmt.Errorf("create deepgram streaming stt client: empty client")
	}
	if !client.Connect() {
		return nil, fmt.Errorf("connect deepgram streaming stt client")
	}
	return client, nil
}

func (s *Transcriber) runStream(ctx context.Context, audioCh <-chan stt.Speech, stream *deepgramStream) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case response := <-stream.handler.errorCh:
			return deepgramStreamError(response)
		case <-stream.handler.closeCh:
			return fmt.Errorf("deepgram streaming stt connection closed")
		case response := <-stream.handler.messageCh:
			if err := s.forwardStreamingTranscript(stream, response); err != nil {
				return err
			}
		case speech, ok := <-audioCh:
			if !ok {
				return s.closeStream(&stream.state)
			}
			if err := s.handleStreamInput(ctx, stream, speech); err != nil {
				return err
			}
		}
	}
}

func (s *Transcriber) forwardStreamingTranscript(stream *deepgramStream, response *msgInterfaces.MessageResponse) error {
	pending := stream.state.pending
	if pending == nil {
		return nil
	}
	if _, _, err := emitDeepgramTranscript(stream.emitSTTEvent, pending.audio, response); err != nil {
		return fmt.Errorf("emit stt event: %w", err)
	}
	return nil
}

func (s *Transcriber) closeStream(state *deepgramStreamState) error {
	if state.pending != nil {
		return fmt.Errorf("deepgram stream closed with unfinalized speech audio %q", state.pending.audio.ID)
	}
	s.appLogger.Debug("[STT] Deepgram stream completed")
	return nil
}

func (s *Transcriber) handleStreamInput(
	ctx context.Context,
	stream *deepgramStream,
	speech stt.Speech,
) error {
	switch speech.Type {
	case stt.SpeechTypeChunk:
		return stream.state.addChunk(speech, func() error {
			return s.writeSpeechAudio(stream.client, speech)
		})
	case stt.SpeechTypeFinalizeTurn:
		return s.finalizeStreamState(ctx, stream, speech.ID)
	default:
		return fmt.Errorf("unsupported speech audio type %d", speech.Type)
	}
}

func (s *Transcriber) writeSpeechAudio(client liveTranscriptionClient, speech stt.Speech) error {
	if err := stt.ValidatePCMChunk(speech, s.config.SampleRate, s.config.Channels, false); err != nil {
		return fmt.Errorf("validate speech audio %q: %w", speech.ID, err)
	}

	for _, frame := range speech.Frames {
		if len(frame.Data) == 0 {
			continue
		}
		if _, err := client.Write(frame.Data); err != nil {
			return fmt.Errorf("send speech audio %q to deepgram: %w", speech.ID, err)
		}
	}
	return nil
}

func (s *Transcriber) finalizeStreamState(
	ctx context.Context,
	stream *deepgramStream,
	speechTurnID string,
) error {
	pending := stream.state.pending
	if pending == nil {
		if err := stream.emitSTTEvent(stt.TranscribedFinalized{
			ID: speechTurnID, Type: stt.EventTypeTranscribedFinalized,
		}); err != nil {
			return fmt.Errorf("emit stt event: %w", err)
		}
		return nil
	}
	if pending.audio.ID != speechTurnID {
		return fmt.Errorf("cannot finalize speech audio %q while %q is pending", speechTurnID, pending.audio.ID)
	}
	if pending.failure != nil {
		if err := stream.emitSTTEvent(stt.TranscribedError{
			ID: pending.audio.ID, FailureMessage: pending.failure.Error(), Type: stt.EventTypeTranscribedError,
		}); err != nil {
			return fmt.Errorf("emit stt event: %w", err)
		}
		stream.state.reset()
		return nil
	}
	if err := s.finalizeSpeech(ctx, stream.client, stream.handler, pending.audio, stream.emitSTTEvent); err != nil {
		return err
	}
	stream.state.reset()
	return nil
}

func (s *Transcriber) finalizeSpeech(
	ctx context.Context,
	client liveTranscriptionClient,
	handler *liveMessageHandler,
	speech stt.Speech,
	emitSTTEvent func(stt.Event) error,
) error {
	if err := client.Finalize(); err != nil {
		return fmt.Errorf("finalize speech audio %q with deepgram: %w", speech.ID, err)
	}

	var finalParts []string
	var confidenceTotal float64
	// Deepgram does not guarantee a FromFinalize response when too little audio
	// is buffered. A late response could be mistaken for the next turn's, so the
	// stream cannot safely continue after a timeout: report the turn and end it.
	timeout := time.NewTimer(s.config.FinalizeTimeout)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			err := fmt.Errorf("deepgram streaming stt timed out after %s finalizing %q", s.config.FinalizeTimeout, speech.ID)
			if emitErr := emitSTTEvent(stt.TranscribedError{
				ID: speech.ID, FailureMessage: err.Error(), Type: stt.EventTypeTranscribedError,
			}); emitErr != nil {
				return fmt.Errorf("emit stt event: %w", emitErr)
			}
			return err
		case response := <-handler.errorCh:
			err := deepgramStreamError(response)
			if emitErr := emitSTTEvent(stt.TranscribedError{
				ID:             speech.ID,
				FailureMessage: err.Error(),
				Type:           stt.EventTypeTranscribedError,
			}); emitErr != nil {
				return fmt.Errorf("emit stt event: %w", emitErr)
			}
			return err
		case <-handler.closeCh:
			return fmt.Errorf("deepgram streaming stt connection closed while transcribing %q", speech.ID)
		case response := <-handler.messageCh:
			if response == nil {
				continue
			}

			finalText, finalConfidence, err := emitDeepgramTranscript(emitSTTEvent, speech, response)
			if err != nil {
				return fmt.Errorf("emit stt event: %w", err)
			}
			if finalText != "" {
				finalParts = append(finalParts, finalText)
				confidenceTotal += finalConfidence
			}

			if response.FromFinalize {
				var confidence float64
				if len(finalParts) > 0 {
					confidence = confidenceTotal / float64(len(finalParts))
				}
				if err := emitSTTEvent(stt.TranscribedFinalized{
					ID: speech.ID,
					CompleteTranscript: stt.Transcript{
						Text:       strings.Join(finalParts, " "),
						Confidence: confidence,
						StartedAt:  speech.StartedAt,
						EndedAt:    speech.EndedAt,
					},
					Type: stt.EventTypeTranscribedFinalized,
				}); err != nil {
					return fmt.Errorf("emit stt event: %w", err)
				}
				return nil
			}
		}
	}
}

func emitDeepgramTranscript(
	emitSTTEvent func(stt.Event) error,
	speech stt.Speech,
	response *msgInterfaces.MessageResponse,
) (finalText string, finalConfidence float64, err error) {
	if response == nil || len(response.Channel.Alternatives) == 0 {
		return "", 0, nil
	}
	alternative := response.Channel.Alternatives[0]
	text := strings.TrimSpace(alternative.Transcript)
	if text == "" {
		return "", 0, nil
	}
	transcript := stt.Transcript{
		Text: text, Confidence: alternative.Confidence, StartedAt: speech.StartedAt, EndedAt: speech.EndedAt,
	}
	if !response.IsFinal {
		return "", 0, emitSTTEvent(stt.TranscribedInterim{
			ID: speech.ID, Transcript: transcript, Type: stt.EventTypeTranscribedInterim,
		})
	}
	if err := emitSTTEvent(stt.TranscribedSuccess{
		ID: speech.ID, Transcript: transcript, Type: stt.EventTypeTranscribedSuccess,
	}); err != nil {
		return "", 0, err
	}
	return text, alternative.Confidence, nil
}

func (s *deepgramStreamState) addChunk(speech stt.Speech, write func() error) error {
	if s.pending != nil && s.pending.audio.ID != speech.ID {
		return fmt.Errorf("received speech audio %q before finalizing %q", speech.ID, s.pending.audio.ID)
	}
	if s.pending == nil {
		metadata := speech
		metadata.Frames = nil
		s.pending = &pendingSpeech{audio: metadata}
	} else {
		s.pending.audio.EndedAt = speech.EndedAt
		s.pending.audio.Duration += speech.Duration
	}
	if s.pending.failure == nil {
		s.pending.failure = write()
	}
	return nil
}

func (s *deepgramStreamState) reset() {
	s.pending = nil
}

func deepgramStreamError(response *msgInterfaces.ErrorResponse) error {
	if response == nil {
		return fmt.Errorf("deepgram streaming stt error")
	}
	message := strings.TrimSpace(response.ErrMsg)
	if message == "" {
		message = strings.TrimSpace(response.Description)
	}
	if message == "" {
		message = unknownErrorMessage
	}
	if code := strings.TrimSpace(response.ErrCode); code != "" {
		return fmt.Errorf("deepgram streaming stt: %s: %s", code, message)
	}
	return fmt.Errorf("deepgram streaming stt: %s", message)
}

// deepgramWebsocketHost converts a base URL into the SDK's Host option. The
// SDK defaults to TLS (wss) for a bare host, so plain-text endpoints (a local
// or on-prem Deepgram) keep an explicit ws:// scheme.
func deepgramWebsocketHost(baseURL string) string {
	baseURL = strings.TrimSpace(baseURL)
	insecure := strings.HasPrefix(baseURL, httpx.PrefixHTTP) || strings.HasPrefix(baseURL, httpx.PrefixWS)
	host := baseURL
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Host != "" {
		host = parsed.Host
	} else {
		for _, prefix := range []string{httpx.PrefixHTTPS, httpx.PrefixHTTP, httpx.PrefixWSS, httpx.PrefixWS} {
			host = strings.TrimPrefix(host, prefix)
		}
		host = strings.TrimSuffix(host, "/")
	}
	if insecure {
		return httpx.PrefixWS + host
	}
	return host
}

func newDeepgramLiveClient(
	ctx context.Context,
	clientOptions *clientInterfaces.ClientOptions,
	transcriptionOptions *clientInterfaces.LiveTranscriptionOptions,
	handler msgInterfaces.LiveMessageChan,
) (liveTranscriptionClient, error) {
	return listen.NewWSUsingChan(ctx, "", clientOptions, transcriptionOptions, handler)
}
