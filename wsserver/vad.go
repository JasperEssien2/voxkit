package wsserver

import (
	"fmt"
	"net/http"

	"github.com/gorilla/websocket"
)

// VADConfig configures a VAD-only endpoint.
type VADConfig struct {
	Config
	// Audio is the client audio format. Defaults to 16 kHz mono PCM16.
	Audio AudioFormat
	// VAD configures detection. NewDetector is required.
	VAD VADOptions
}

// VADHandler reports voice-activity events for client audio.
type VADHandler struct {
	config VADConfig
}

var _ http.Handler = (*VADHandler)(nil)

// NewVADHandler validates config and returns the handler.
func NewVADHandler(config VADConfig) (*VADHandler, error) {
	if err := config.VAD.validate(); err != nil {
		return nil, err
	}
	config.Config = config.Config.withDefaults()
	config.Audio = config.Audio.withDefaults()
	if err := config.Audio.validate(); err != nil {
		return nil, err
	}
	return &VADHandler{config: config}, nil
}

func (h *VADHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serve(w, r, h.config.Config, h.run)
}

func (h *VADHandler) run(s *session) closeRequest {
	feeder, err := newVADFeeder(s, h.config.Audio, h.config.VAD, nil)
	if err != nil {
		s.sendError(err, true)
		return closeRequest{code: websocket.CloseInternalServerErr, reason: reasonSetupFailed}
	}
	defer feeder.close()

	s.sendJSON(ReadyMessage{
		Type: ServerReady, SessionID: s.id, Capability: capabilityVAD, Mode: modeVAD,
		SampleRate: h.config.Audio.SampleRate, Channels: h.config.Audio.Channels,
	})
	for {
		select {
		case <-s.ctx.Done():
			return closeRequest{reason: reasonCancelled}
		case in := <-s.incoming:
			if in.err != nil {
				s.cancel()
				return closeRequest{reason: clientCloseReason(in.err)}
			}
			if in.messageType == websocket.BinaryMessage {
				if err := feeder.audio(in.data); err != nil {
					if s.ctx.Err() != nil {
						return closeRequest{reason: reasonCancelled}
					}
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
				_ = feeder.finalize()
			case ClientStop:
				_ = feeder.flush()
				s.sendJSON(DoneMessage{Type: ServerDone})
				return closeRequest{code: websocket.CloseNormalClosure, reason: reasonStopped}
			default:
				s.sendErrorText(fmt.Sprintf("unsupported message type %q", message.Type))
			}
		}
	}
}
