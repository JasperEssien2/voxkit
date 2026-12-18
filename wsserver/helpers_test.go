package wsserver

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/audio"
)

const readTimeout = 3 * time.Second

type testClient struct {
	t    *testing.T
	conn *websocket.Conn
}

type received struct {
	messageType int
	data        []byte
	json        map[string]any
}

func (r received) kind() string {
	if r.messageType == websocket.BinaryMessage {
		return "<binary>"
	}
	kind, _ := r.json["type"].(string)
	return kind
}

func startServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func dial(t *testing.T, server *httptest.Server) *testClient {
	t.Helper()
	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		t.Fatalf("dial: %v (status %d)", err, status)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &testClient{t: t, conn: conn}
}

func (c *testClient) next() (received, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(readTimeout))
	messageType, data, err := c.conn.ReadMessage()
	if err != nil {
		return received{}, err
	}
	message := received{messageType: messageType, data: data}
	if messageType == websocket.TextMessage {
		if err := json.Unmarshal(data, &message.json); err != nil {
			c.t.Fatalf("server sent invalid JSON %q: %v", data, err)
		}
	}
	return message, nil
}

func (c *testClient) mustNext() received {
	c.t.Helper()
	message, err := c.next()
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	return message
}

func (c *testClient) expect(kind string) map[string]any {
	c.t.Helper()
	message := c.mustNext()
	if message.kind() != kind {
		c.t.Fatalf("expected %q, got %q (%s)", kind, message.kind(), message.data)
	}
	return message.json
}

// collectUntil reads messages until one of kind arrives (inclusive).
func (c *testClient) collectUntil(kind string) []received {
	c.t.Helper()
	var messages []received
	for {
		message := c.mustNext()
		messages = append(messages, message)
		if message.kind() == kind {
			return messages
		}
	}
}

// expectClose reads until the server closes and returns the close code.
func (c *testClient) expectClose() int {
	c.t.Helper()
	for {
		_, err := c.next()
		if err == nil {
			continue
		}
		var closeErr *websocket.CloseError
		if errors.As(err, &closeErr) {
			return closeErr.Code
		}
		c.t.Fatalf("expected a close frame, got %v", err)
	}
}

func (c *testClient) send(value any) {
	c.t.Helper()
	if err := c.conn.WriteJSON(value); err != nil {
		c.t.Fatalf("write json: %v", err)
	}
}

func (c *testClient) sendBinary(data []byte) {
	c.t.Helper()
	if err := c.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		c.t.Fatalf("write binary: %v", err)
	}
}

func kinds(messages []received) []string {
	out := make([]string, len(messages))
	for i, message := range messages {
		out[i] = message.kind()
	}
	return out
}

func filterKinds(messages []received, keep ...string) []string {
	var out []string
	for _, message := range messages {
		for _, kind := range keep {
			if message.kind() == kind {
				out = append(out, kind)
			}
		}
	}
	return out
}

// pcm returns duration of 16 kHz mono PCM16 at a constant amplitude.
func pcm(duration time.Duration, amplitude int16) []byte {
	data := make([]byte, audio.PCM16Bytes(duration, 16000, 1))
	for i := 0; i < len(data); i += 2 {
		binary.LittleEndian.PutUint16(data[i:], uint16(amplitude))
	}
	return data
}

func loud(duration time.Duration) []byte  { return pcm(duration, 16384) }
func quiet(duration time.Duration) []byte { return pcm(duration, 0) }

func waitFor(t *testing.T, condition func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(readTimeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
