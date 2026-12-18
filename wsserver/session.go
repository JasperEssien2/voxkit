package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/tts"
)

var errClientGone = errors.New("websocket client disconnected")

type outbound struct {
	messageType int
	data        []byte
}

type inbound struct {
	messageType int
	data        []byte
	err         error
}

// closeRequest asks the writer to flush queued messages and close with code.
// A zero code closes the connection without a close handshake.
type closeRequest struct {
	code   int
	reason string
}

// session owns one WebSocket connection: a single writer goroutine (gorilla
// allows one concurrent writer), a reader goroutine feeding incoming, and the
// handler's coordinator goroutine that consumes incoming and calls send.
type session struct {
	id     string
	conn   *websocket.Conn
	config Config
	logger logging.Logger

	ctx    context.Context
	cancel context.CancelFunc

	out        chan outbound
	closeCh    chan closeRequest
	incoming   chan inbound
	writerDone chan struct{}
	readerDone chan struct{}
	wg         sync.WaitGroup
}

// serve authorizes, upgrades and runs one session. run implements the
// capability protocol and returns how the connection should close.
func serve(w http.ResponseWriter, r *http.Request, config Config, run func(*session) closeRequest) {
	if config.Authorize != nil {
		if err := config.Authorize(r); err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	conn, err := config.upgrader().Upgrade(w, r, nil)
	if err != nil {
		config.Logger.Debug("[WS] upgrade failed", "error", err)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	s := &session{
		id: config.NewSessionID(), conn: conn, config: config, logger: config.Logger,
		ctx: ctx, cancel: cancel,
		out:        make(chan outbound, outboundBufferSize),
		closeCh:    make(chan closeRequest, 1),
		incoming:   make(chan inbound, inboundBufferSize),
		writerDone: make(chan struct{}),
		readerDone: make(chan struct{}),
	}
	s.wg.Add(2)
	go s.writeLoop()
	go s.readLoop()
	if config.OnConnect != nil {
		config.OnConnect(s.id, r)
	}
	s.logger.Debug("[WS] session started", "session_id", s.id)

	request := run(s)
	s.requestClose(request)
	s.wg.Wait()
	cancel()

	var closeErr error
	if request.code != websocket.CloseNormalClosure {
		closeErr = errors.New(request.reason)
	}
	if config.OnDisconnect != nil {
		config.OnDisconnect(s.id, closeErr)
	}
	s.logger.Debug("[WS] session ended", "session_id", s.id, "reason", request.reason)
}

func (s *session) requestClose(request closeRequest) {
	if request.code == 0 {
		s.cancel()
		return
	}
	select {
	case s.closeCh <- request:
	default:
	}
}

// send queues a message for the writer. It returns false once the session is
// shutting down; callers treat that as the client being gone.
func (s *session) send(message outbound) bool {
	select {
	case <-s.ctx.Done():
		return false
	case <-s.writerDone:
		return false
	default:
	}
	select {
	case s.out <- message:
		return true
	case <-s.writerDone:
		return false
	case <-s.ctx.Done():
		return false
	}
}

func (s *session) sendJSON(value any) bool {
	data, err := json.Marshal(value)
	if err != nil {
		s.logger.Error("[WS] encode message failed", "session_id", s.id, "error", err)
		return false
	}
	return s.send(outbound{messageType: websocket.TextMessage, data: data})
}

func (s *session) sendBinary(data []byte) bool {
	return s.send(outbound{messageType: websocket.BinaryMessage, data: data})
}

func (s *session) sendError(err error, fatal bool) bool {
	return s.sendJSON(ErrorMessage{Type: ServerError, Message: err.Error(), Fatal: fatal, Retryable: tts.IsRetryable(err)})
}

func (s *session) sendErrorText(message string) bool {
	return s.sendJSON(ErrorMessage{Type: ServerError, Message: message})
}

func (s *session) writeLoop() {
	defer s.wg.Done()
	defer close(s.writerDone)
	// Once the writer stops the connection is unusable; release everyone.
	defer s.cancel()

	var ping <-chan time.Time
	if s.config.PingInterval > 0 {
		ticker := time.NewTicker(s.config.PingInterval)
		defer ticker.Stop()
		ping = ticker.C
	}
	for {
		select {
		case message := <-s.out:
			if err := s.write(message); err != nil {
				s.logger.Debug("[WS] write failed", "session_id", s.id, "error", err)
				_ = s.conn.Close()
				return
			}
		case <-ping:
			if err := s.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(s.config.WriteTimeout)); err != nil {
				_ = s.conn.Close()
				return
			}
		case request := <-s.closeCh:
			s.flushQueued()
			_ = s.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(request.code, request.reason), time.Now().Add(s.config.WriteTimeout))
			// Give the client a moment to answer the close handshake.
			select {
			case <-s.readerDone:
			case <-time.After(closeGracePeriod):
			}
			_ = s.conn.Close()
			return
		case <-s.ctx.Done():
			_ = s.conn.Close()
			return
		}
	}
}

func (s *session) flushQueued() {
	for {
		select {
		case message := <-s.out:
			if err := s.write(message); err != nil {
				return
			}
		default:
			return
		}
	}
}

func (s *session) write(message outbound) error {
	if err := s.conn.SetWriteDeadline(time.Now().Add(s.config.WriteTimeout)); err != nil {
		return err
	}
	return s.conn.WriteMessage(message.messageType, message.data)
}

func (s *session) readLoop() {
	defer s.wg.Done()
	defer close(s.readerDone)

	s.conn.SetReadLimit(s.config.ReadLimit)
	var readWindow time.Duration
	if s.config.PingInterval > 0 {
		readWindow = 2*s.config.PingInterval + s.config.WriteTimeout
		_ = s.conn.SetReadDeadline(time.Now().Add(readWindow))
		s.conn.SetPongHandler(func(string) error {
			return s.conn.SetReadDeadline(time.Now().Add(readWindow))
		})
	}
	for {
		messageType, data, err := s.conn.ReadMessage()
		if err != nil {
			select {
			case s.incoming <- inbound{err: err}:
			case <-s.ctx.Done():
			}
			return
		}
		if readWindow > 0 {
			_ = s.conn.SetReadDeadline(time.Now().Add(readWindow))
		}
		select {
		case s.incoming <- inbound{messageType: messageType, data: data}:
		case <-s.ctx.Done():
			return
		}
	}
}

func parseClientMessage(data []byte) (ClientMessage, error) {
	var message ClientMessage
	if err := json.Unmarshal(data, &message); err != nil {
		return ClientMessage{}, errors.New("client message must be a JSON object with a type")
	}
	return message, nil
}

func isClientClose(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
}
