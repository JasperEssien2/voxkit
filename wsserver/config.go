package wsserver

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/internal/ids"
	"github.com/JasperEssien2/voxkit/internal/rates"
	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/vad"
)

const (
	defaultReadLimit    = 1 << 20
	defaultWriteTimeout = 10 * time.Second
	defaultPingInterval = 20 * time.Second
	closeGracePeriod    = time.Second
	outboundBufferSize  = 64
	inboundBufferSize   = 16
)

// Config holds settings shared by every handler.
type Config struct {
	// Authorize runs before the upgrade; a non-nil error rejects the request
	// with 401 Unauthorized. Use it to check tokens or API keys.
	Authorize func(r *http.Request) error
	// CheckOrigin decides whether a browser origin may connect. Nil uses the
	// gorilla/websocket default, which requires the Origin host to match the
	// request host.
	CheckOrigin func(r *http.Request) bool
	// ReadLimit caps the size of one client message in bytes. Default 1 MiB.
	ReadLimit int64
	// WriteTimeout bounds each write to the client. Default 10s.
	WriteTimeout time.Duration
	// PingInterval is how often the server pings; a client that misses two
	// pings is disconnected. Default 20s; negative disables pings.
	PingInterval time.Duration
	// NewSessionID generates session IDs. Defaults to timestamp IDs.
	NewSessionID func() string
	// OnConnect and OnDisconnect observe session lifecycles. Optional.
	OnConnect    func(sessionID string, r *http.Request)
	OnDisconnect func(sessionID string, err error)
	// Logger receives diagnostics. Optional.
	Logger logging.Logger
}

func (c Config) withDefaults() Config {
	if c.ReadLimit <= 0 {
		c.ReadLimit = defaultReadLimit
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = defaultWriteTimeout
	}
	if c.PingInterval == 0 {
		c.PingInterval = defaultPingInterval
	}
	if c.NewSessionID == nil {
		c.NewSessionID = ids.NewTimestampID
	}
	c.Logger = logging.OrDefault(c.Logger)
	return c
}

func (c Config) upgrader() *websocket.Upgrader {
	return &websocket.Upgrader{CheckOrigin: c.CheckOrigin}
}

// AudioFormat describes PCM16 little-endian client audio.
type AudioFormat struct {
	// SampleRate defaults to 16000.
	SampleRate int
	// Channels defaults to 1.
	Channels int
}

func (f AudioFormat) withDefaults() AudioFormat {
	if f.SampleRate == 0 {
		f.SampleRate = rates.Hz16000
	}
	if f.Channels == 0 {
		f.Channels = 1
	}
	return f
}

func (f AudioFormat) validate() error {
	if f.SampleRate <= 0 || f.Channels <= 0 {
		return fmt.Errorf("audio sample rate and channels must be positive")
	}
	return nil
}

func (f AudioFormat) frameBytes() int { return f.Channels * audio.PCM16BytesPerSample }

// VADOptions configures server-side voice-activity detection.
type VADOptions struct {
	// NewDetector creates one Detector per connection (detectors such as
	// Silero are stateful). Required.
	NewDetector func() (vad.Detector, error)
	// Turns tunes turn segmentation. Nil uses vad.DefaultTurnConfig().
	Turns *vad.TurnConfig
	// FrameSamples is the per-channel window passed to the detector.
	// Defaults to 512 at 16 kHz and 256 at 8 kHz (Silero's windows), else 32ms.
	FrameSamples int
	// OnEvent observes every VAD event. It runs on the session goroutine and
	// must not block.
	OnEvent func(sessionID string, event vad.Event)
}

func (o VADOptions) validate() error {
	if o.NewDetector == nil {
		return fmt.Errorf("vad detector factory is required")
	}
	if o.FrameSamples < 0 {
		return fmt.Errorf("vad frame samples cannot be negative")
	}
	if o.Turns != nil {
		return o.Turns.Validate()
	}
	return nil
}

func (o VADOptions) frameSamples(format AudioFormat) int {
	if o.FrameSamples > 0 {
		return o.FrameSamples
	}
	switch format.SampleRate {
	case rates.Hz16000:
		return rates.SileroWindow16kHz
	case rates.Hz8000:
		return rates.SileroWindow8kHz
	default:
		return 0
	}
}

func (o VADOptions) turnConfig(logger logging.Logger) vad.TurnConfig {
	config := vad.DefaultTurnConfig()
	if o.Turns != nil {
		config = *o.Turns
	}
	if config.Logger == nil {
		config.Logger = logger
	}
	return config
}
