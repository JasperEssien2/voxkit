package wsconn

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type testEvent struct {
	Text string `json:"text"`
	Skip bool   `json:"skip"`
}

func TestConnectionSharesDialReadWriteAndCloseLifecycle(t *testing.T) {
	upgrader := websocket.Upgrader{}
	received := make(chan testEvent, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-test-key") != "secret" {
			t.Errorf("unexpected header %q", r.Header.Get("x-test-key"))
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		var event testEvent
		if err := conn.ReadJSON(&event); err != nil {
			t.Errorf("read message: %v", err)
			return
		}
		received <- event
		_ = conn.WriteJSON(testEvent{Skip: true})
		_ = conn.WriteJSON(testEvent{Text: "ready"})
	}))
	defer server.Close()

	connection, response, err := Connect(t.Context(), Config[testEvent]{
		Endpoint: "ws" + strings.TrimPrefix(server.URL, "http"), Name: "test websocket",
		Headers: http.Header{"x-test-key": []string{"secret"}}, Decode: decodeTestEvent,
	})
	if err != nil || response != nil {
		t.Fatalf("connect: response=%v err=%v", response, err)
	}
	defer connection.CloseWith(nil)
	if err := connection.WriteJSON(t.Context(), testEvent{Text: "hello"}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if event := <-received; event.Text != "hello" {
		t.Fatalf("unexpected written event: %#v", event)
	}
	if event := <-connection.Events(); event.Text != "ready" {
		t.Fatalf("unexpected received event: %#v", event)
	}
}

func TestConnectionReportsDecoderError(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte("not-json"))
	}))
	defer server.Close()

	connection, _, err := Connect(context.Background(), Config[testEvent]{
		Endpoint: "ws" + strings.TrimPrefix(server.URL, "http"), Name: "test websocket", Decode: decodeTestEvent,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := <-connection.Errors(); err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("unexpected decoder error: %v", err)
	}
}

func TestCloseUnblocksReadLoopWhenEventBufferIsFull(t *testing.T) {
	upgrader := websocket.Upgrader{}
	sent := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for range 2 {
			if err := conn.WriteJSON(testEvent{Text: "buffered"}); err != nil {
				return
			}
		}
		close(sent)
		<-r.Context().Done()
	}))
	defer server.Close()

	connection, _, err := Connect(context.Background(), Config[testEvent]{
		Endpoint: "ws" + strings.TrimPrefix(server.URL, "http"), Name: "test websocket",
		EventBufferSize: 1, Decode: decodeTestEvent,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	<-sent
	if err := connection.CloseWith(nil); err != nil && !errors.Is(err, websocket.ErrCloseSent) {
		t.Fatalf("close: %v", err)
	}
	select {
	case <-connection.Done():
	case <-time.After(time.Second):
		t.Fatal("read loop remained blocked on a full event buffer")
	}
}

func decodeTestEvent(payload []byte) (testEvent, bool, error) {
	var event testEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		return testEvent{}, false, err
	}
	return event, event.Skip, nil
}
