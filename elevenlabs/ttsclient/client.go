// Package ttsclient implements ElevenLabs text-to-speech and text-to-dialogue HTTP
// conversions and bidirectional synthesis WebSockets.
package ttsclient

import (
	"net/http"
	"net/url"

	"github.com/gorilla/websocket"

	websocketconnection "github.com/JasperEssien2/voxkit/internal/wsconn"
)

// Client is an ElevenLabs synthesis client. It is safe for concurrent
// use; Convert methods make one HTTP request and Connect methods create an
// independent WebSocket connection.
type Client struct {
	config     Config
	baseURL    *url.URL
	dialer     websocketconnection.Dialer
	httpClient httpDoer
}

type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

func NewClient(config Config) (*Client, error) {
	config = config.withDefaults()
	if err := config.validate(); err != nil {
		return nil, err
	}
	baseURL, err := parseBaseURL(config.BaseURL)
	if err != nil {
		return nil, err
	}
	config.Headers = config.Headers.Clone()
	return &Client{
		config: config, baseURL: baseURL, dialer: websocket.DefaultDialer, httpClient: http.DefaultClient,
	}, nil
}
