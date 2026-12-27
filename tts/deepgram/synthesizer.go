package deepgram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	restspeak "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/speak/v1/rest"
	msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/speak/v1/websocket/interfaces"
	clientinterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"
	speak "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/speak"
	speakws "github.com/deepgram/deepgram-go-sdk/v3/pkg/client/speak/v1/websocket"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/internal/httpx"
	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/tts"
)

const (
	clearMessageType    = "Clear"
	unknownErrorMessage = "unknown error"
)

var _ tts.Provider = (*Synthesizer)(nil)

type liveSynthesisClient interface {
	Connect() bool
	SpeakWithText(string) error
	Flush() error
	Clear() error
	Stop()
}

type liveSynthesisClientFactory func(
	context.Context,
	*clientinterfaces.ClientOptions,
	*clientinterfaces.WSSpeakOptions,
	msginterfaces.SpeakMessageChan,
) (liveSynthesisClient, error)

// Synthesizer streams synthesized audio from Deepgram's live speech API.
type Synthesizer struct {
	config    Config
	appLogger logging.Logger
	newClient liveSynthesisClientFactory
}

func NewSynthesizer(config Config, appLogger logging.Logger) *Synthesizer {
	return &Synthesizer{
		config:    config.withDefaults(),
		appLogger: logging.OrDefault(appLogger),
		newClient: newDeepgramLiveClient,
	}
}

func (s *Synthesizer) Synthesize(ctx context.Context, text string) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("synthesis context is required")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("synthesis text is required")
	}
	if err := s.config.validate(); err != nil {
		return nil, err
	}

	synthesisCtx, cancel := context.WithTimeout(ctx, s.config.SynthesisTimeout)
	defer cancel()
	client := speak.NewREST(s.config.APIKey, &clientinterfaces.ClientOptions{Host: s.config.BaseURL})
	if client == nil {
		return nil, fmt.Errorf("create deepgram REST tts client")
	}

	api := restspeak.New(client)
	var raw clientinterfaces.RawResponse
	_, err := api.ToStream(synthesisCtx, text, &clientinterfaces.SpeakOptions{
		Model: s.config.Model, Encoding: s.config.Encoding, Container: s.config.Container, SampleRate: s.config.SampleRate,
		BitRate: s.config.BitRate,
	}, &raw)
	if err != nil {
		if synthesisCtx.Err() != nil && ctx.Err() == nil {
			return nil, tts.MarkRetryable(fmt.Errorf("deepgram REST tts timed out after %s: %w", s.config.SynthesisTimeout, err))
		}
		return nil, classifyRESTError(fmt.Errorf("synthesize speech with deepgram REST tts: %w", err))
	}
	if raw.Len() == 0 {
		return nil, tts.MarkRetryable(tts.MarkEmptyAudio(fmt.Errorf("deepgram REST tts returned empty audio")))
	}
	return append([]byte(nil), raw.Bytes()...), nil
}

// SynthesizeStream keeps one Deepgram websocket open for the lifetime of the
// request stream. Requests are synthesized serially so binary audio and the
// flushed response remain correlated with the text that produced them.
func (s *Synthesizer) SynthesizeStream(ctx context.Context, requestsCh <-chan tts.Request, emitSynthesizedAudio func(tts.Audio) error) error {
	if ctx == nil {
		return fmt.Errorf("synthesis context is required")
	}
	if requestsCh == nil {
		return fmt.Errorf("synthesis request stream is required")
	}
	if emitSynthesizedAudio == nil {
		return fmt.Errorf("streaming audio emitter is required")
	}
	if err := s.config.validate(); err != nil {
		return err
	}

	if s.config.Encoding == encodingMP3 {
		return fmt.Errorf("deepgram streaming tts does not support mp3")
	}

	handler := newLiveMessageHandler()
	clientOptions := &clientinterfaces.ClientOptions{
		Host:            deepgramWebsocketHost(s.config.BaseURL),
		EnableKeepAlive: true,
		APIKey:          s.config.APIKey,
	}
	synthesisOptions := &clientinterfaces.WSSpeakOptions{
		Model:      s.config.Model,
		Encoding:   s.config.Encoding,
		SampleRate: s.config.SampleRate,
	}

	client, err := s.newClient(ctx, clientOptions, synthesisOptions, handler)
	if err != nil {
		return tts.MarkRetryable(fmt.Errorf("create deepgram streaming tts client: %w", err))
	}
	if client == nil {
		return fmt.Errorf("create deepgram streaming tts client: empty client")
	}
	// Register cleanup before Connect: the SDK allocates a child context while
	// constructing the client, even when all connection attempts fail.
	defer client.Stop()
	if !client.Connect() {
		return tts.MarkRetryable(fmt.Errorf("connect deepgram streaming tts client"))
	}

	s.appLogger.Debug("[TTS] Deepgram stream connected")
	var sequence int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case response := <-handler.errorCh:
			return deepgramSynthesisError(response)
		case <-handler.closeCh:
			return tts.MarkRetryable(fmt.Errorf("deepgram streaming tts connection closed"))
		case request, ok := <-requestsCh:
			if !ok {
				s.appLogger.Debug("[TTS] Deepgram stream completed")
				return nil
			}
			if err := s.synthesizeRequest(ctx, client, handler, request, &sequence, emitSynthesizedAudio); err != nil {
				return err
			}
		}
	}
}

func (s *Synthesizer) synthesizeRequest(
	ctx context.Context,
	client liveSynthesisClient,
	handler *liveMessageHandler,
	request tts.Request,
	sequence *int64,
	emitSynthesizedAudio func(tts.Audio) error,
) error {
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return fmt.Errorf("synthesis text is required")
	}

	startedAt := time.Now()
	timeout := time.NewTimer(s.config.SynthesisTimeout)
	defer timeout.Stop()
	if err := client.SpeakWithText(text); err != nil {
		return tts.MarkRetryable(fmt.Errorf("send text to deepgram streaming tts: %w", err))
	}
	if err := client.Flush(); err != nil {
		return tts.MarkRetryable(fmt.Errorf("flush deepgram streaming tts: %w", err))
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return tts.MarkRetryable(fmt.Errorf("deepgram streaming tts timed out synthesizing %q after %s", text, s.config.SynthesisTimeout))
		case response := <-handler.errorCh:
			return deepgramSynthesisError(response)
		case <-handler.closeCh:
			return tts.MarkRetryable(fmt.Errorf("deepgram streaming tts connection closed while synthesizing %q", text))
		case data := <-handler.binaryCh:
			if err := emitAudioChunk(emitSynthesizedAudio, text, s.config.SampleRate, sequence, data); err != nil {
				return err
			}
		case <-request.Clear:
			return s.clearRequest(ctx, client, handler, request, timeout, emitSynthesizedAudio, text, sequence)
		case <-handler.flushCh:
			if err := drainAudioChunks(handler, emitSynthesizedAudio, text, s.config.SampleRate, sequence); err != nil {
				return err
			}
			if err := emitSynthesizedAudio(tts.Audio{Sequence: *sequence, Text: text, CreatedAt: time.Now().UTC(), Finalized: true}); err != nil {
				return fmt.Errorf("emit synthesized audio finalization: %w", err)
			}
			s.appLogger.Info("[TTS] Deepgram request completed", "duration", time.Since(startedAt))
			return nil
		}
	}
}

func (s *Synthesizer) clearRequest(
	ctx context.Context,
	client liveSynthesisClient,
	handler *liveMessageHandler,
	request tts.Request,
	timeout *time.Timer,
	emitSynthesizedAudio func(tts.Audio) error,
	text string,
	sequence *int64,
) error {
	if err := client.Clear(); err != nil {
		return tts.MarkRetryable(fmt.Errorf("clear deepgram streaming tts: %w", err))
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return tts.MarkRetryable(fmt.Errorf("deepgram streaming tts timed out clearing %q after %s", text, s.config.SynthesisTimeout))
		case response := <-handler.errorCh:
			return deepgramSynthesisError(response)
		case <-handler.closeCh:
			return tts.MarkRetryable(fmt.Errorf("deepgram streaming tts connection closed while clearing %q", text))
		case <-handler.binaryCh:
			// Audio already in flight belongs to the interrupted response.
		case <-handler.flushCh:
			// A pending flush also belongs to the interrupted response.
		case <-handler.clearCh:
			if err := emitSynthesizedAudio(tts.Audio{
				Sequence: *sequence, Text: request.Text, CreatedAt: time.Now().UTC(), Finalized: true, Cleared: true,
			}); err != nil {
				return fmt.Errorf("emit synthesized audio clear confirmation: %w", err)
			}
			s.appLogger.Info("[TTS] Deepgram request cleared")
			return nil
		}
	}
}

func drainAudioChunks(handler *liveMessageHandler, emitSynthesizedAudio func(tts.Audio) error, text string, sampleRate int, sequence *int64) error {
	// Binary messages are routed synchronously before the flushed event, but
	// live on a separate channel. Drain already-routed audio in case select
	// observed the flushed event first.
	for {
		select {
		case data := <-handler.binaryCh:
			if err := emitAudioChunk(emitSynthesizedAudio, text, sampleRate, sequence, data); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

func emitAudioChunk(emitSynthesizedAudio func(tts.Audio) error, text string, sampleRate int, sequence *int64, data *[]byte) error {
	if data == nil || len(*data) == 0 {
		return nil
	}
	*sequence = *sequence + 1
	createdAt := time.Now().UTC()
	if err := emitSynthesizedAudio(tts.Audio{
		Sequence:  *sequence,
		Data:      append([]byte(nil), (*data)...),
		Text:      text,
		Duration:  audio.PCM16Duration(len(*data), sampleRate, 1),
		CreatedAt: createdAt,
	}); err != nil {
		return fmt.Errorf("emit synthesized audio: %w", err)
	}
	return nil
}

// classifyRESTError marks rate limits, server errors and network timeouts as
// retryable, matching how the streaming path and the ElevenLabs provider report
// them.
func classifyRESTError(err error) error {
	var statusErr *clientinterfaces.StatusError
	if errors.As(err, &statusErr) && statusErr.Resp != nil &&
		(statusErr.Resp.StatusCode == http.StatusTooManyRequests || statusErr.Resp.StatusCode >= http.StatusInternalServerError) {
		return tts.MarkRetryable(err)
	}
	var networkErr interface{ Timeout() bool }
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return tts.MarkRetryable(err)
	}
	return err
}

func deepgramSynthesisError(response *msginterfaces.ErrorResponse) error {
	if response == nil {
		return fmt.Errorf("deepgram streaming tts error")
	}
	message := strings.TrimSpace(response.ErrMsg)
	if message == "" {
		message = strings.TrimSpace(response.Description)
	}
	if message == "" {
		message = unknownErrorMessage
	}
	if code := strings.TrimSpace(response.ErrCode); code != "" {
		err := fmt.Errorf("deepgram streaming tts: %s: %s", code, message)
		if code == strconv.Itoa(http.StatusTooManyRequests) || code == strconv.Itoa(http.StatusServiceUnavailable) {
			return tts.MarkRetryable(err)
		}
		return err
	}
	return fmt.Errorf("deepgram streaming tts: %s", message)
}

// deepgramWebsocketHost converts a base URL into the SDK's Host option. The
// SDK defaults to TLS (wss) for a bare host, so plain-text endpoints (a local
// or on-prem Deepgram) keep an explicit ws:// scheme.
func deepgramWebsocketHost(baseURL string) string {
	baseURL = strings.TrimSpace(baseURL)
	insecure := strings.HasPrefix(baseURL, httpx.PrefixHTTP) || strings.HasPrefix(baseURL, httpx.PrefixWS)
	host := baseURL
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Host != "" {
		host = parsed.Host
	} else {
		for _, prefix := range []string{httpx.PrefixHTTPS, httpx.PrefixHTTP, httpx.PrefixWSS, httpx.PrefixWS} {
			host = strings.TrimPrefix(host, prefix)
		}
		host = strings.TrimSuffix(host, "/")
	}
	if insecure {
		return httpx.PrefixWS + host
	}
	return host
}

func newDeepgramLiveClient(
	ctx context.Context,
	clientOptions *clientinterfaces.ClientOptions,
	synthesisOptions *clientinterfaces.WSSpeakOptions,
	handler msginterfaces.SpeakMessageChan,
) (liveSynthesisClient, error) {
	client, err := speak.NewWSUsingChan(ctx, "", clientOptions, synthesisOptions, handler)
	if err != nil {
		return nil, err
	}
	return &deepgramLiveClient{WSChannel: client}, nil
}

type deepgramLiveClient struct {
	*speakws.WSChannel
}

var _ liveSynthesisClient = (*deepgramLiveClient)(nil)

func (c *deepgramLiveClient) Clear() error {
	return c.WriteJSON(struct {
		Type string `json:"type"`
	}{Type: clearMessageType})
}
