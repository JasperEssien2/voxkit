package wsserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/tts"
)

const defaultMaxQueuedRequests = 32

// TTSConfig configures a TTS endpoint.
type TTSConfig struct {
	Config
	// Synthesizer is shared by all sessions; each session opens its own
	// provider stream. Required.
	Synthesizer tts.StreamSynthesizer
	// Audio describes the synthesizer's output format. It is only reported to
	// clients in the "ready" message; leave it zero if unknown.
	Audio AudioFormat
	// MaxQueuedRequests bounds requests waiting for synthesis. Default 32.
	MaxQueuedRequests int
	// MaxTextLength rejects longer "speak" texts (in runes). Zero disables.
	MaxTextLength int
}

// TTSHandler synthesizes client text with a StreamSynthesizer.
type TTSHandler struct {
	config TTSConfig
}

var _ http.Handler = (*TTSHandler)(nil)

// NewTTSHandler validates config and returns the handler.
func NewTTSHandler(config TTSConfig) (*TTSHandler, error) {
	if config.Synthesizer == nil {
		return nil, fmt.Errorf("tts synthesizer is required")
	}
	if config.MaxQueuedRequests < 0 || config.MaxTextLength < 0 {
		return nil, fmt.Errorf("tts limits cannot be negative")
	}
	if config.MaxQueuedRequests == 0 {
		config.MaxQueuedRequests = defaultMaxQueuedRequests
	}
	config.Config = config.Config.withDefaults()
	return &TTSHandler{config: config}, nil
}

func (h *TTSHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serve(w, r, h.config.Config, h.run)
}

// requestQueue tracks the IDs of requests handed to the synthesizer. Requests
// are served in order, so audio always belongs to the head of the queue.
type requestQueue struct {
	mu  sync.Mutex
	ids []string
}

func (q *requestQueue) push(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ids = append(q.ids, id)
}

func (q *requestQueue) pop() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.ids) == 0 {
		return "", false
	}
	id := q.ids[0]
	q.ids = q.ids[1:]
	return id, true
}

func (q *requestQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ids)
}

func (h *TTSHandler) run(s *session) closeRequest {
	requests := make(chan tts.Request, h.config.MaxQueuedRequests)
	queue := &requestQueue{}
	synthDone := make(chan struct{})
	var synthErr error
	go func() {
		defer close(synthDone)
		synthErr = h.config.Synthesizer.SynthesizeStream(s.ctx, requests, func(chunk tts.Audio) error {
			if chunk.Finalized {
				if id, ok := queue.pop(); ok && !s.sendJSON(SpeechDoneMessage{Type: ServerSpeechDone, ID: id, Cleared: chunk.Cleared}) {
					return errClientGone
				}
				return nil
			}
			if len(chunk.Data) > 0 && !s.sendBinary(chunk.Data) {
				return errClientGone
			}
			return nil
		})
	}()

	requestsOpen := true
	closeRequests := func() {
		if requestsOpen {
			close(requests)
			requestsOpen = false
		}
	}
	abort := func(reason string) closeRequest {
		s.cancel()
		closeRequests()
		<-synthDone
		return closeRequest{reason: reason}
	}

	clear := make(chan struct{})
	nextID := 0
	s.sendJSON(ReadyMessage{
		Type: ServerReady, SessionID: s.id, Capability: capabilityTTS,
		SampleRate: h.config.Audio.SampleRate, Channels: h.config.Audio.Channels,
	})

	for {
		select {
		case <-s.ctx.Done():
			return abort(reasonCancelled)
		case <-synthDone:
			return h.synthesizerEnded(s, synthErr)
		case in := <-s.incoming:
			if in.err != nil {
				return abort(clientCloseReason(in.err))
			}
			if in.messageType == websocket.BinaryMessage {
				s.sendErrorText("binary messages are not supported by the tts endpoint")
				continue
			}
			message, err := parseClientMessage(in.data)
			if err != nil {
				s.sendErrorText(err.Error())
				continue
			}
			switch message.Type {
			case ClientSpeak:
				text := strings.TrimSpace(message.Text)
				if text == "" {
					s.sendErrorText("speak text is required")
					continue
				}
				if h.config.MaxTextLength > 0 && len([]rune(text)) > h.config.MaxTextLength {
					s.sendErrorText(fmt.Sprintf("speak text exceeds %d characters", h.config.MaxTextLength))
					continue
				}
				if queue.len() >= h.config.MaxQueuedRequests {
					s.sendErrorText("too many queued speak requests")
					continue
				}
				id := strings.TrimSpace(message.ID)
				if id == "" {
					nextID++
					id = strconv.Itoa(nextID)
				}
				queue.push(id)
				s.sendJSON(SpeechQueuedMessage{Type: ServerSpeechQueued, ID: id})
				select {
				case requests <- tts.Request{Text: text, CreatedAt: time.Now().UTC(), Clear: clear}:
				case <-synthDone:
					return h.synthesizerEnded(s, synthErr)
				case <-s.ctx.Done():
					return abort(reasonCancelled)
				}
			case ClientClear:
				// Every queued and active request shares this channel; later
				// requests get a fresh one.
				close(clear)
				clear = make(chan struct{})
			case ClientStop:
				closeRequests()
				select {
				case <-synthDone:
				case <-s.ctx.Done():
					<-synthDone
					return closeRequest{reason: reasonCancelled}
				}
				if synthErr != nil {
					return h.synthesizerEnded(s, synthErr)
				}
				s.sendJSON(DoneMessage{Type: ServerDone})
				return closeRequest{code: websocket.CloseNormalClosure, reason: reasonStopped}
			default:
				s.sendErrorText(fmt.Sprintf("unsupported message type %q", message.Type))
			}
		}
	}
}

func (h *TTSHandler) synthesizerEnded(s *session, err error) closeRequest {
	if err == nil {
		s.sendJSON(DoneMessage{Type: ServerDone})
		return closeRequest{code: websocket.CloseNormalClosure, reason: reasonSynthesizerFinished}
	}
	if errors.Is(err, errClientGone) || errors.Is(err, context.Canceled) {
		s.cancel()
		return closeRequest{reason: reasonClientDisconnected}
	}
	s.logger.Error("[WS] synthesizer failed", "session_id", s.id, "error", err)
	s.sendError(err, true)
	return closeRequest{code: websocket.CloseInternalServerErr, reason: reasonSynthesizerFailed}
}
