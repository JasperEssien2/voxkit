package elevenlabs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	elevenlabssttws "github.com/JasperEssien2/voxkit/elevenlabs/sttclient"
	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/stt"
)

var _ stt.Transcriber = (*Transcriber)(nil)

// ---- interfaces & types ----

type speechToTextConnection interface {
	Send(context.Context, elevenlabssttws.AudioChunk) error
	Commit(context.Context) error
	Events() <-chan elevenlabssttws.Event
	Errors() <-chan error
	Done() <-chan struct{}
	Close() error
}

type connectSpeechToTextWebSocket func(context.Context, elevenlabssttws.Config) (speechToTextConnection, error)

type pendingSpeech struct {
	audio        stt.Speech
	audioBytes   []byte
	transcripts  []string
	failure      error
	transportErr error
}

type speechToTextStreamState struct {
	pending *pendingSpeech
}

type speechToTextConnectionError struct {
	err error
}

func (e *speechToTextConnectionError) Error() string { return e.err.Error() }
func (e *speechToTextConnectionError) Unwrap() error { return e.err }

type speechToTextStream struct {
	connection   speechToTextConnection
	errors       <-chan error
	done         <-chan struct{}
	events       <-chan elevenlabssttws.Event
	emitSTTEvent func(stt.Event) error
	state        speechToTextStreamState
}

// Transcriber adapts ElevenLabs Scribe v2 Realtime to Venta's persistent
// speech-to-text stream. Venta supplies turn boundaries, so the connection uses
// the manual commit strategy.
type Transcriber struct {
	config    Config
	appLogger logging.Logger
	connect   connectSpeechToTextWebSocket
}

// ---- constructor ----

func NewTranscriber(config Config, appLogger logging.Logger) *Transcriber {
	return &Transcriber{
		config: config.withDefaults(), appLogger: logging.OrDefault(appLogger), connect: newSpeechToTextWebSocket,
	}
}

// ---- Transcriber methods ----

func (s *Transcriber) TranscriptionStream(ctx context.Context, audioCh <-chan stt.Speech, emitSTTEvent func(stt.Event) error) error {
	if err := s.validateTranscriptionStream(ctx, audioCh, emitSTTEvent); err != nil {
		return err
	}
	stream, err := s.connectStream(ctx, emitSTTEvent)
	if err != nil {
		return err
	}
	defer stream.disconnect()
	s.appLogger.Debug("[STT] ElevenLabs speech-to-text websocket connected")
	return s.runStream(ctx, audioCh, stream)
}

func (s *Transcriber) validateTranscriptionStream(ctx context.Context, audioCh <-chan stt.Speech, emitSTTEvent func(stt.Event) error) error {
	if err := stt.ValidateStreamArgs(ctx, audioCh, emitSTTEvent); err != nil {
		return err
	}
	return s.config.validate()
}

func (s *Transcriber) connectStream(ctx context.Context, emitSTTEvent func(stt.Event) error) (*speechToTextStream, error) {
	connection, err := s.connect(ctx, s.webSocketConfig())
	if err != nil {
		return nil, fmt.Errorf("connect elevenlabs speech-to-text websocket: %w", err)
	}
	if connection == nil {
		return nil, fmt.Errorf("connect elevenlabs speech-to-text websocket: empty connection")
	}
	stream := &speechToTextStream{emitSTTEvent: emitSTTEvent}
	stream.setConnection(connection)
	return stream, nil
}

func (s *Transcriber) webSocketConfig() elevenlabssttws.Config {
	return elevenlabssttws.Config{
		APIKey: s.config.APIKey, BaseURL: s.config.BaseURL, ModelID: s.config.Model,
		AudioFormat: s.config.AudioFormat, SampleRate: s.config.SampleRate, LanguageCode: s.config.Language,
		CommitStrategy: elevenlabssttws.CommitStrategyManual, Keyterms: s.config.Keyterms, NoVerbatim: s.config.NoVerbatim,
	}
}

func (s *Transcriber) runStream(ctx context.Context, audioCh <-chan stt.Speech, stream *speechToTextStream) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err, ok := <-stream.errors:
			s.handleStreamError(stream, stream.state.pending, err, ok)
		case <-stream.done:
			if err := s.handleStreamClosed(ctx, stream, stream.state.pending); err != nil {
				return err
			}
		case event, ok := <-stream.events:
			if !ok {
				stream.events = nil
				continue
			}
			if err := s.handleStreamEvent(stream, event); err != nil {
				return err
			}
		case speech, ok := <-audioCh:
			if !ok {
				return s.closeStream(stream)
			}
			if err := s.handleStreamInput(ctx, stream, speech); err != nil {
				return err
			}
		}
	}
}

func (s *Transcriber) closeStream(stream *speechToTextStream) error {
	if stream.state.pending != nil {
		return unfinalizedSpeechError(stream.state.pending.audio.ID)
	}
	s.appLogger.Debug("[STT] ElevenLabs websocket stream completed")
	return nil
}

func (s *Transcriber) handleStreamError(stream *speechToTextStream, pending *pendingSpeech, err error, open bool) {
	if !open {
		stream.errors = nil
		return
	}
	if err == nil {
		return
	}
	if pending == nil {
		s.appLogger.Debug("[STT] ElevenLabs idle websocket ended", "error", err)
		stream.disconnect()
		return
	}
	var apiErr *elevenlabssttws.APIError
	if errors.As(err, &apiErr) && !isRetryableSpeechToTextAPIError(apiErr) {
		pending.failure = err
	} else {
		pending.transportErr = err
	}
	s.appLogger.Debug("[STT] ElevenLabs websocket ended with speech pending; reconnecting before commit", "error", err)
	stream.disconnect()
}

func (s *Transcriber) handleStreamClosed(ctx context.Context, stream *speechToTextStream, pending *pendingSpeech) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// The read loop buffers the real error before signalling Done; prefer it
	// over a generic "closed" so fatal API errors are not treated as transport
	// failures that get replayed.
	select {
	case err, ok := <-stream.errors:
		if ok && err != nil {
			s.handleStreamError(stream, pending, err, true)
			return nil
		}
	default:
	}
	if pending == nil {
		s.appLogger.Debug("[STT] ElevenLabs idle websocket closed")
		stream.disconnect()
		return nil
	}
	pending.transportErr = unfinalizedSpeechError(pending.audio.ID)
	s.appLogger.Debug("[STT] ElevenLabs websocket closed with speech pending; reconnecting before commit", "speech_id", pending.audio.ID)
	stream.disconnect()
	return nil
}

func (s *Transcriber) handleStreamInput(ctx context.Context, stream *speechToTextStream, speech stt.Speech) error {
	switch speech.Type {
	case stt.SpeechTypeChunk:
		return s.handleSpeechChunk(ctx, stream, speech)
	case stt.SpeechTypeFinalizeTurn:
		return s.finalizeStreamState(ctx, stream, speech.ID)
	default:
		return fmt.Errorf("unsupported speech audio type %d", speech.Type)
	}
}

func (s *Transcriber) handleSpeechChunk(ctx context.Context, stream *speechToTextStream, speech stt.Speech) error {
	pending, err := updatePendingSpeech(stream.state.pending, speech)
	if err != nil {
		return err
	}
	stream.state.pending = pending
	if pending.failure != nil {
		return nil
	}

	if err := stt.ValidatePCMChunk(speech, s.config.SampleRate, s.config.Channels, s.config.AudioFormat != elevenlabssttws.AudioFormatULaw8000); err != nil {
		pending.failure = fmt.Errorf("validate speech audio %q: %w", speech.ID, err)
		return nil
	}
	chunk := audio.Concat(speech.Frames)

	pending.audioBytes = append(pending.audioBytes, chunk...)

	payload, err := s.audioForActiveStream(ctx, stream, s.webSocketConfig(), pending, chunk)
	if err == nil {
		if sendErr := stream.connection.Send(ctx, elevenlabssttws.AudioChunk{Audio: payload}); sendErr != nil {
			err = &speechToTextConnectionError{err: fmt.Errorf("send speech audio %q to elevenlabs speech-to-text websocket: %w", speech.ID, sendErr)}
		}
	}
	if err != nil {
		pending.transportErr = err
		stream.disconnect()
	} else {
		pending.transportErr = nil
	}
	return nil
}

func (s *Transcriber) audioForActiveStream(ctx context.Context, stream *speechToTextStream, config elevenlabssttws.Config, pending *pendingSpeech, chunk []byte) ([]byte, error) {
	stream.disconnectIfClosed()
	if stream.connection != nil {
		return chunk, nil
	}
	if err := s.openSpeechToTextStream(ctx, stream, config); err != nil {
		return nil, err
	}
	return pending.audioBytes, nil
}

func (s *Transcriber) finalizeStreamState(ctx context.Context, stream *speechToTextStream, speechID string) error {
	pending := stream.state.pending
	if pending == nil {
		if err := stream.emitSTTEvent(stt.TranscribedFinalized{ID: speechID, Type: stt.EventTypeTranscribedFinalized}); err != nil {
			return fmt.Errorf("emit stt event: %w", err)
		}
		return nil
	}
	if pending.audio.ID != speechID {
		return fmt.Errorf("cannot finalize speech audio %q while %q is pending", speechID, pending.audio.ID)
	}
	if pending.failure != nil {
		if err := emitTranscriptionError(stream.emitSTTEvent, speechID, pending.failure); err != nil {
			return err
		}
		stream.state.reset()
		return nil
	}

	err := s.transcribePendingSpeech(ctx, stream, pending, stream.emitSTTEvent)
	if err == nil {
		stream.state.reset()
		return nil
	}
	if !isRetryableConnectionError(err) {
		if isConnectionError(err) {
			if emitErr := emitTranscriptionError(stream.emitSTTEvent, pending.audio.ID, err); emitErr != nil {
				return emitErr
			}
		}
		return err
	}
	if emitErr := emitTranscriptionError(stream.emitSTTEvent, pending.audio.ID, err); emitErr != nil {
		return emitErr
	}
	return err
}

func (s *Transcriber) transcribePendingSpeech(ctx context.Context, stream *speechToTextStream, pending *pendingSpeech, emitSTTEvent func(stt.Event) error) error {
	const maxAttempts = 2
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err = s.reconnectAndReplayPendingSpeech(ctx, stream, pending); err != nil {
			pending.transportErr = err
			stream.disconnect()
			continue
		}
		if commitErr := stream.connection.Commit(ctx); commitErr != nil {
			err = &speechToTextConnectionError{err: fmt.Errorf("commit speech audio %q with elevenlabs speech-to-text websocket: %w", pending.audio.ID, commitErr)}
		} else {
			err = s.waitForCommittedTranscript(ctx, stream.connection, pending, emitSTTEvent)
		}
		if err == nil {
			return nil
		}
		if !isRetryableConnectionError(err) {
			return err
		}
		pending.transportErr = err
		s.appLogger.Debug("[STT] ElevenLabs websocket failed during commit; replaying speech once", "speech_id", pending.audio.ID, "error", err)
		stream.disconnect()
	}
	if err == nil {
		err = pending.transportErr
	}
	if err == nil {
		err = fmt.Errorf("elevenlabs speech-to-text websocket failed while transcribing %q", pending.audio.ID)
	}
	if !isConnectionError(err) {
		err = &speechToTextConnectionError{err: err}
	}
	return err
}

func (s *Transcriber) reconnectAndReplayPendingSpeech(ctx context.Context, stream *speechToTextStream, pending *pendingSpeech) error {
	if stream.connection != nil {
		return nil
	}
	if err := s.openSpeechToTextStream(ctx, stream, s.webSocketConfig()); err != nil {
		return err
	}
	if sendErr := stream.connection.Send(ctx, elevenlabssttws.AudioChunk{Audio: pending.audioBytes}); sendErr != nil {
		return &speechToTextConnectionError{err: fmt.Errorf("send speech audio %q to elevenlabs speech-to-text websocket: %w", pending.audio.ID, sendErr)}
	}
	// The new connection receives the complete buffered turn, so any transcript
	// segments produced by the failed connection will be produced again.
	pending.transcripts = nil
	return nil
}

func (s *Transcriber) openSpeechToTextStream(ctx context.Context, stream *speechToTextStream, config elevenlabssttws.Config) error {
	connection, err := s.connect(ctx, config)
	if err != nil {
		return fmt.Errorf("connect elevenlabs speech-to-text websocket: %w", err)
	}
	if connection == nil {
		return fmt.Errorf("connect elevenlabs speech-to-text websocket: empty connection")
	}
	stream.setConnection(connection)
	s.appLogger.Debug("[STT] ElevenLabs speech-to-text websocket connected")
	return nil
}

func (s *Transcriber) waitForCommittedTranscript(ctx context.Context, connection speechToTextConnection, pending *pendingSpeech, emitSTTEvent func(stt.Event) error) error {
	speech := pending.audio
	timer := time.NewTimer(s.config.CommitTimeout)
	defer timer.Stop()
	errorsCh := connection.Errors()
	eventsCh := connection.Events()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return &speechToTextConnectionError{err: fmt.Errorf("timed out waiting for elevenlabs to commit speech audio %q", speech.ID)}
		case err, ok := <-errorsCh:
			if !ok {
				errorsCh = nil
				continue
			}
			if err != nil {
				return &speechToTextConnectionError{err: err}
			}
		case <-connection.Done():
			return committedTranscriptConnectionClosedError(ctx, errorsCh, speech.ID)
		case event, ok := <-eventsCh:
			if !ok {
				eventsCh = nil
				continue
			}
			text, timestamped, ok := committedTranscriptText(event)
			if !ok {
				continue
			}
			appendCommittedTranscript(pending, text, timestamped)
			// Inline: emit TranscribedSuccess (if non-empty) then TranscribedFinalized.
			transcript := stt.Transcript{
				Text: strings.Join(pending.transcripts, " "), StartedAt: speech.StartedAt, EndedAt: speech.EndedAt,
			}
			if transcript.Text != "" {
				if err := emitSTTEvent(stt.TranscribedSuccess{
					ID: speech.ID, Transcript: transcript, Type: stt.EventTypeTranscribedSuccess,
				}); err != nil {
					return fmt.Errorf("emit stt event: %w", err)
				}
			}
			if err := emitSTTEvent(stt.TranscribedFinalized{
				ID: speech.ID, CompleteTranscript: transcript, Type: stt.EventTypeTranscribedFinalized,
			}); err != nil {
				return fmt.Errorf("emit stt event: %w", err)
			}
			return nil
		}
	}
}

func (s *Transcriber) handleStreamEvent(stream *speechToTextStream, event elevenlabssttws.Event) error {
	pending := stream.state.pending
	if pending == nil {
		return nil
	}
	switch e := event.(type) {
	case *elevenlabssttws.PartialTranscriptEvent:
		text := strings.TrimSpace(e.Text)
		if text == "" {
			return nil
		}
		if err := stream.emitSTTEvent(stt.TranscribedInterim{
			ID: pending.audio.ID,
			Transcript: stt.Transcript{
				Text: text, StartedAt: pending.audio.StartedAt, EndedAt: pending.audio.EndedAt,
			},
			Type: stt.EventTypeTranscribedInterim,
		}); err != nil {
			return fmt.Errorf("emit stt event: %w", err)
		}
	case *elevenlabssttws.CommittedTranscriptEvent:
		appendCommittedTranscript(pending, e.Text, false)
	case *elevenlabssttws.CommittedTranscriptWithTimestampsEvent:
		appendCommittedTranscript(pending, e.Text, true)
	case *elevenlabssttws.WarningEvent:
		s.appLogger.Info("[STT] ElevenLabs warning", "warning", e.Warning)
	case *elevenlabssttws.ErrorEvent:
		s.appLogger.Error("[STT] ElevenLabs error event", "error", e.Message)
		if err := emitTranscriptionError(stream.emitSTTEvent, pending.audio.ID,
			fmt.Errorf("elevenlabs speech-to-text websocket error: %s", e.Message)); err != nil {
			return err
		}
	case *elevenlabssttws.SessionStartedEvent,
		*elevenlabssttws.CommittedTranscriptEntitiesEvent:
	}
	return nil
}

// ---- speechToTextStream methods ----

func (s *speechToTextStream) setConnection(connection speechToTextConnection) {
	s.connection = connection
	s.errors = connection.Errors()
	s.done = connection.Done()
	s.events = connection.Events()
}

func (s *speechToTextStream) disconnect() {
	if s.connection != nil {
		_ = s.connection.Close()
	}
	s.connection = nil
	s.errors = nil
	s.done = nil
	s.events = nil
}

func (s *speechToTextStream) disconnectIfClosed() {
	if s.done == nil {
		return
	}
	select {
	case <-s.done:
		s.disconnect()
	default:
	}
}

// ---- speechToTextStreamState methods ----

func (s *speechToTextStreamState) reset() {
	s.pending = nil
}

// ---- package-level helpers ----

func updatePendingSpeech(pending *pendingSpeech, speech stt.Speech) (*pendingSpeech, error) {
	if pending == nil {
		metadata := speech
		metadata.Frames = nil
		return &pendingSpeech{audio: metadata}, nil
	}
	if pending.audio.ID != speech.ID {
		return nil, fmt.Errorf("cannot append speech audio %q while %q is pending", speech.ID, pending.audio.ID)
	}
	pending.audio.EndedAt = speech.EndedAt
	pending.audio.Duration += speech.Duration
	return pending, nil
}

func appendCommittedTranscript(pending *pendingSpeech, text string, timestamped bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	// When timestamps are requested ElevenLabs sends both the plain committed
	// transcript and its timestamped counterpart for the same segment.
	if timestamped && len(pending.transcripts) != 0 && pending.transcripts[len(pending.transcripts)-1] == text {
		return
	}
	pending.transcripts = append(pending.transcripts, text)
}

func committedTranscriptText(event elevenlabssttws.Event) (text string, timestamped, ok bool) {
	switch event := event.(type) {
	case *elevenlabssttws.CommittedTranscriptEvent:
		return event.Text, false, true
	case *elevenlabssttws.CommittedTranscriptWithTimestampsEvent:
		return event.Text, true, true
	default:
		return "", false, false
	}
}

func committedTranscriptConnectionClosedError(ctx context.Context, errorsCh <-chan error, speechID string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case err, ok := <-errorsCh:
		if ok && err != nil {
			return &speechToTextConnectionError{err: err}
		}
	default:
	}
	return &speechToTextConnectionError{err: fmt.Errorf("elevenlabs speech-to-text websocket closed while transcribing %q", speechID)}
}

func emitTranscriptionError(emitSTTEvent func(stt.Event) error, speechID string, err error) error {
	if emitErr := emitSTTEvent(stt.TranscribedError{
		ID: speechID, FailureMessage: err.Error(), Type: stt.EventTypeTranscribedError,
	}); emitErr != nil {
		return fmt.Errorf("emit stt event: %w", emitErr)
	}
	return nil
}

func isRetryableConnectionError(err error) bool {
	var connectionErr *speechToTextConnectionError
	if !errors.As(err, &connectionErr) {
		return false
	}
	var apiErr *elevenlabssttws.APIError
	return (!errors.As(err, &apiErr) || isRetryableSpeechToTextAPIError(apiErr)) &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

var retryableSpeechToTextAPIErrors = []elevenlabssttws.EventType{
	elevenlabssttws.EventCommitThrottled, elevenlabssttws.EventRateLimited,
	elevenlabssttws.EventQueueOverflow, elevenlabssttws.EventResourceExhausted,
	elevenlabssttws.EventSessionTimeLimitExceeded, elevenlabssttws.EventTranscriberError,
}

func isRetryableSpeechToTextAPIError(err *elevenlabssttws.APIError) bool {
	if err == nil {
		return false
	}
	return slices.Contains(retryableSpeechToTextAPIErrors, err.Type)
}

func isConnectionError(err error) bool {
	var connectionErr *speechToTextConnectionError
	return errors.As(err, &connectionErr)
}

func unfinalizedSpeechError(speechID string) error {
	return fmt.Errorf("elevenlabs speech-to-text websocket closed with unfinalized speech audio %q", speechID)
}

func newSpeechToTextWebSocket(ctx context.Context, config elevenlabssttws.Config) (speechToTextConnection, error) {
	client, err := elevenlabssttws.NewClient(config)
	if err != nil {
		return nil, err
	}
	return client.Connect(ctx)
}
