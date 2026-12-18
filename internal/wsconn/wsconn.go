// Package wsconn provides the shared WebSocket client transport used by
// voxkit's provider clients (dial, serialized writes, decoded read loop).
package wsconn

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	defaultEventBufferSize = 32
	defaultErrorBufferSize = 1
	defaultCloseReason     = "User ended session"
	defaultCloseTimeout    = 5 * time.Second
	// defaultWriteTimeout bounds writes whose context has no deadline, so a
	// stalled peer cannot hold the write lock (and block Close) forever.
	defaultWriteTimeout = 30 * time.Second
)

// Dialer is implemented by gorilla/websocket.Dialer and supports test doubles.
type Dialer interface {
	DialContext(context.Context, string, http.Header) (*websocket.Conn, *http.Response, error)
}

// Decoder translates one WebSocket payload into a protocol-specific event.
// skip may be used for valid control messages that consumers do not need.
type Decoder[T any] func([]byte) (event T, skip bool, err error)

// Config describes a protocol-specific WebSocket connection.
type Config[T any] struct {
	Endpoint        string
	Headers         http.Header
	Name            string
	CloseReason     string
	EventBufferSize int
	ErrorBufferSize int
	Dialer          Dialer
	Decode          Decoder[T]
}

// Connection owns the shared WebSocket transport lifecycle.
type Connection[T any] struct {
	conn        *websocket.Conn
	decode      Decoder[T]
	name        string
	closeReason string
	eventsCh    chan T
	errorsCh    chan error
	doneCh      chan struct{}
	closingCh   chan struct{}
	writeMu     sync.Mutex
	closeOnce   sync.Once
}

// Connect dials and starts a shared WebSocket read loop. The HTTP response is
// returned on dial failure so the protocol SDK can construct its own API error.
func Connect[T any](ctx context.Context, config Config[T]) (*Connection[T], *http.Response, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("websocket context is required")
	}
	if config.Decode == nil {
		return nil, nil, fmt.Errorf("websocket decoder is required")
	}
	if config.Dialer == nil {
		config.Dialer = websocket.DefaultDialer
	}
	if config.EventBufferSize <= 0 {
		config.EventBufferSize = defaultEventBufferSize
	}
	if config.ErrorBufferSize <= 0 {
		config.ErrorBufferSize = defaultErrorBufferSize
	}
	if config.CloseReason == "" {
		config.CloseReason = defaultCloseReason
	}
	conn, response, err := config.Dialer.DialContext(ctx, config.Endpoint, config.Headers)
	if err != nil {
		return nil, response, err
	}
	connection := &Connection[T]{
		conn: conn, decode: config.Decode, name: config.Name, closeReason: config.CloseReason,
		eventsCh: make(chan T, config.EventBufferSize), errorsCh: make(chan error, config.ErrorBufferSize),
		doneCh: make(chan struct{}), closingCh: make(chan struct{}),
	}
	go connection.readLoop(ctx)
	return connection, nil, nil
}

func (c *Connection[T]) Events() <-chan T      { return c.eventsCh }
func (c *Connection[T]) Errors() <-chan error  { return c.errorsCh }
func (c *Connection[T]) Done() <-chan struct{} { return c.doneCh }

// WriteJSON serializes writes because gorilla WebSocket permits only one
// concurrent writer.
func (c *Connection[T]) WriteJSON(ctx context.Context, value any) error {
	if ctx == nil {
		return fmt.Errorf("%s write context is required", c.name)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.doneCh:
		return fmt.Errorf("%s is closed", c.name)
	case <-c.closingCh:
		return fmt.Errorf("%s is closing", c.name)
	default:
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.doneCh:
		return fmt.Errorf("%s is closed", c.name)
	case <-c.closingCh:
		return fmt.Errorf("%s is closing", c.name)
	default:
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(defaultWriteTimeout)
	}
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		return fmt.Errorf("set %s write deadline: %w", c.name, err)
	}
	defer c.conn.SetWriteDeadline(time.Time{})
	if err := c.conn.WriteJSON(value); err != nil {
		return fmt.Errorf("write %s message: %w", c.name, err)
	}
	return nil
}

// CloseWith optionally writes a protocol finalizer before the normal close
// frame. It is safe to call more than once.
func (c *Connection[T]) CloseWith(finalMessage any) error {
	var closeErr error
	c.closeOnce.Do(func() {
		close(c.closingCh)
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		_ = c.conn.SetWriteDeadline(time.Now().Add(defaultCloseTimeout))
		if finalMessage != nil {
			if err := c.conn.WriteJSON(finalMessage); err != nil && !errors.Is(err, websocket.ErrCloseSent) {
				closeErr = err
			}
		}
		if err := c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, c.closeReason)); closeErr == nil && err != nil {
			closeErr = err
		}
		if err := c.conn.Close(); closeErr == nil {
			closeErr = err
		}
	})
	return closeErr
}

func (c *Connection[T]) readLoop(ctx context.Context) {
	defer close(c.doneCh)
	defer close(c.eventsCh)
	defer close(c.errorsCh)
	defer c.conn.Close()
	go c.closeWhenContextEnds(ctx)
	for {
		_, payload, err := c.conn.ReadMessage()
		if err != nil {
			c.handleReadError(ctx, err)
			return
		}
		event, skip, err := c.decode(payload)
		if err != nil {
			c.reportError(err)
			return
		}
		if skip {
			continue
		}
		select {
		case c.eventsCh <- event:
		case <-ctx.Done():
			return
		case <-c.closingCh:
			return
		}
	}
}

func (c *Connection[T]) closeWhenContextEnds(ctx context.Context) {
	select {
	case <-ctx.Done():
		_ = c.conn.Close()
	case <-c.doneCh:
	}
}

func (c *Connection[T]) handleReadError(ctx context.Context, err error) {
	if ctx.Err() != nil || c.isClosing() || errors.Is(err, websocket.ErrCloseSent) || websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
		return
	}
	c.reportError(fmt.Errorf("read %s message: %w", c.name, err))
}

func (c *Connection[T]) reportError(err error) {
	select {
	case c.errorsCh <- err:
	default:
	}
}

func (c *Connection[T]) isClosing() bool {
	select {
	case <-c.closingCh:
		return true
	default:
		return false
	}
}
