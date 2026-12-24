package wsserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/stt"
)

const (
	speechBufferSize       = 64
	defaultMaxTurnDuration = 5 * time.Minute
)

// STTConfig configures an STT endpoint.
type STTConfig struct {
	Config
	// Transcriber is shared by all sessions; each session opens its own
	// provider stream. Required.
	Transcriber stt.Transcriber
	// Audio is the client audio format. Defaults to 16 kHz mono PCM16.
	Audio AudioFormat
	// VAD enables server-side turn detection. When nil the client marks turn
	// ends with {"type":"finalize"}.
	VAD *VADOptions
	// MaxTurnDuration caps one turn in manual mode (no VAD). When a client
	// streams audio for longer without sending "finalize", the turn is
	// finalized automatically and a new one starts, so a misbehaving client
	// cannot make the provider buffer audio without bound. Default 5 minutes;
	// negative disables the cap.
	MaxTurnDuration time.Duration
	// OnTranscript observes every STT event, e.g. to hand finalized turns to
	// an LLM. It runs on the transcriber goroutine and must not block.
	OnTranscript func(sessionID string, event stt.Event)
}

// STTHandler streams client audio to a Transcriber.
type STTHandler struct {
	config STTConfig
}

var _ http.Handler = (*STTHandler)(nil)

// NewSTTHandler validates config and returns the handler.
func NewSTTHandler(config STTConfig) (*STTHandler, error) {
	if config.Transcriber == nil {
		return nil, fmt.Errorf("stt transcriber is required")
	}
	config.Config = config.Config.withDefaults()
	config.Audio = config.Audio.withDefaults()
	if config.MaxTurnDuration == 0 {
		config.MaxTurnDuration = defaultMaxTurnDuration
	}
	if err := config.Audio.validate(); err != nil {
		return nil, err
	}
	if config.VAD != nil {
		if err := config.VAD.validate(); err != nil {
			return nil, err
		}
	}
	return &STTHandler{config: config}, nil
}

func (h *STTHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serve(w, r, h.config.Config, h.run)
}

func (h *STTHandler) run(s *session) closeRequest {
	speechCh := make(chan stt.Speech, speechBufferSize)
	transcriberDone := make(chan struct{})
	sink := func(speech stt.Speech) error {
		select {
		case speechCh <- speech:
			return nil
		case <-transcriberDone:
			return errors.New("transcriber stopped")
		case <-s.ctx.Done():
			return s.ctx.Err()
		}
	}
	// Build the feeder first so a setup failure needs no transcriber cleanup.
	feeder, mode, err := h.newFeeder(s, sink)
	if err != nil {
		s.sendError(err, true)
		return closeRequest{code: websocket.CloseInternalServerErr, reason: reasonSetupFailed}
	}
	defer feeder.close()

	var transcriberErr error
	go func() {
		defer close(transcriberDone)
		transcriberErr = h.config.Transcriber.TranscriptionStream(s.ctx, speechCh, func(event stt.Event) error {
			if h.config.OnTranscript != nil {
				h.config.OnTranscript(s.id, event)
			}
			if message := transcriptMessage(event); message != nil && !s.sendJSON(message) {
				return errClientGone
			}
			return nil
		})
	}()

	speechOpen := true
	closeSpeech := func() {
		if speechOpen {
			close(speechCh)
			speechOpen = false
		}
	}
	// abort tears the session down without a close handshake.
	abort := func(reason string) closeRequest {
		s.cancel()
		closeSpeech()
		<-transcriberDone
		return closeRequest{reason: reason}
	}

	s.sendJSON(ReadyMessage{
		Type: ServerReady, SessionID: s.id, Capability: capabilitySTT, Mode: mode,
		SampleRate: h.config.Audio.SampleRate, Channels: h.config.Audio.Channels,
	})

	for {
		select {
		case <-s.ctx.Done():
			return abort(reasonCancelled)
		case <-transcriberDone:
			return h.transcriberEnded(s, transcriberErr)
		case in := <-s.incoming:
			if in.err != nil {
				return abort(clientCloseReason(in.err))
			}
			if in.messageType == websocket.BinaryMessage {
				if err := feeder.audio(in.data); err != nil && !h.feedFailed(s, err, transcriberDone) {
					s.sendErrorText(err.Error())
				}
				continue
			}
			message, err := parseClientMessage(in.data)
			if err != nil {
				s.sendErrorText(err.Error())
				continue
			}
			switch message.Type {
			case ClientFinalize:
				if err := feeder.finalize(); err != nil && !h.feedFailed(s, err, transcriberDone) {
					s.sendErrorText(err.Error())
				}
			case ClientStop:
				return h.stop(s, feeder, closeSpeech, transcriberDone, &transcriberErr)
			default:
				s.sendErrorText(fmt.Sprintf("unsupported message type %q", message.Type))
			}
		}
	}
}

func (h *STTHandler) newFeeder(s *session, sink speechSink) (turnFeeder, string, error) {
	if h.config.VAD == nil {
		return &manualFeeder{format: h.config.Audio, sink: sink, maxTurn: max(h.config.MaxTurnDuration, 0)}, modeManual, nil
	}
	feeder, err := newVADFeeder(s, h.config.Audio, *h.config.VAD, sink)
	return feeder, modeVAD, err
}

// feedFailed reports whether err came from the transcriber or session ending
// (handled by the main loop) rather than from bad client input.
func (h *STTHandler) feedFailed(s *session, err error, transcriberDone <-chan struct{}) bool {
	if s.ctx.Err() != nil {
		return true
	}
	select {
	case <-transcriberDone:
		return true
	default:
		return false
	}
}

func (h *STTHandler) stop(s *session, feeder turnFeeder, closeSpeech func(), transcriberDone <-chan struct{}, transcriberErr *error) closeRequest {
	flushErr := feeder.flush()
	closeSpeech()
	select {
	case <-transcriberDone:
	case <-s.ctx.Done():
		<-transcriberDone
		return closeRequest{reason: reasonCancelled}
	}
	if err := *transcriberErr; err != nil {
		return h.transcriberEnded(s, err)
	}
	if flushErr != nil {
		s.sendErrorText(flushErr.Error())
	}
	s.sendJSON(DoneMessage{Type: ServerDone})
	return closeRequest{code: websocket.CloseNormalClosure, reason: reasonStopped}
}

func (h *STTHandler) transcriberEnded(s *session, err error) closeRequest {
	if err == nil {
		s.sendJSON(DoneMessage{Type: ServerDone})
		return closeRequest{code: websocket.CloseNormalClosure, reason: reasonTranscriberFinished}
	}
	if errors.Is(err, errClientGone) || errors.Is(err, context.Canceled) {
		s.cancel()
		return closeRequest{reason: reasonClientDisconnected}
	}
	s.logger.Error("[WS] transcriber failed", "session_id", s.id, "error", err)
	s.sendError(err, true)
	return closeRequest{code: websocket.CloseInternalServerErr, reason: reasonTranscriberFailed}
}

func clientCloseReason(err error) string {
	if isClientClose(err) {
		return reasonClientClosed
	}
	return reasonClientReadFailed + err.Error()
}
