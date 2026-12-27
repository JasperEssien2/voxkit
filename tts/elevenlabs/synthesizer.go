package elevenlabs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	voxaudio "github.com/JasperEssien2/voxkit/audio"
	elevenlabstts "github.com/JasperEssien2/voxkit/elevenlabs/ttsclient"
	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/tts"
)

const (
	transportDialogue = "text-to-dialogue"
	transportSpeech   = "text-to-speech"

	websocketClosedMessage = "elevenlabs synthesis websocket closed"
	activeRequestSuffix    = " while synthesizing the active request"

	// statusServerErrorEnd is one past the last 5xx status.
	statusServerErrorEnd   = 600
	errorRateLimited       = "rate_limited"
	errorSystemBusy        = "system_busy"
	errorTooManyConcurrent = "too_many_concurrent_requests"
)

var _ tts.Provider = (*Synthesizer)(nil)

const (
	webSocketKeepAliveInterval = 10 * time.Second
	dialogueModelPrefix        = "eleven_v3"
	pcm16BytesPerSample        = 2
	textToSpeechFlowName       = "text-to-speech"
	textToDialogueFlowName     = "text-to-dialogue"
)

type synthesisFlowKind string

const (
	textToSpeechFlow   synthesisFlowKind = textToSpeechFlowName
	textToDialogueFlow synthesisFlowKind = textToDialogueFlowName
)

type textToSpeechConnector interface {
	ConnectTextToSpeechWebSocket(context.Context, *elevenlabstts.TextToSpeechWebSocketOptions) (elevenlabstts.TextToSpeechWebSocket, error)
}

type textToDialogueConnector interface {
	ConnectTextToDialogueWebSocket(context.Context, *elevenlabstts.TextToDialogueWebSocketOptions) (elevenlabstts.TextToDialogueWebSocket, error)
}

type textToSpeechConverter interface {
	ConvertTextToSpeech(context.Context, elevenlabstts.TextToSpeechConvertRequest) ([]byte, error)
}

type textToDialogueConverter interface {
	ConvertTextToDialogue(context.Context, elevenlabstts.TextToDialogueConvertRequest) ([]byte, error)
}

type synthesisWebSocket interface {
	Events() <-chan elevenlabstts.WebSocketEvent
	Errors() <-chan error
	Done() <-chan struct{}
	KeepAlive(context.Context) error
	Close() error
}

type synthesisFlow struct {
	connection synthesisWebSocket
	send       func(context.Context, string) error
	kind       synthesisFlowKind
}

func (f synthesisFlow) name() string {
	return string(f.kind)
}

type Synthesizer struct {
	config    Config
	appLogger logging.Logger
	client    any
}

func NewSynthesizer(config Config, appLogger logging.Logger) (*Synthesizer, error) {
	config = config.withDefaults()
	if err := config.validate(); err != nil {
		return nil, err
	}
	client, err := elevenlabstts.NewClient(elevenlabstts.Config{
		APIKey: config.APIKey, BaseURL: config.BaseURL, ModelID: config.Model,
		VoiceID: config.VoiceID, OutputFormat: elevenlabstts.OutputFormat(config.OutputFormat),
	})
	if err != nil {
		return nil, err
	}
	return &Synthesizer{
		config: config, appLogger: logging.OrDefault(appLogger), client: client,
	}, nil
}

// Synthesize sends one complete HTTP conversion request and buffers the audio
// response. Streaming callers continue to use SynthesizeStream and WebSockets.
func (s *Synthesizer) Synthesize(ctx context.Context, text string) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("synthesis context is required")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("synthesis text is required")
	}

	requestCtx, cancel := context.WithTimeout(ctx, s.config.SynthesisTimeout)
	defer cancel()
	startedAt := time.Now()
	audio, err := s.synthesizeHTTP(requestCtx, text)
	if err != nil {
		if requestCtx.Err() != nil && ctx.Err() == nil {
			return nil, tts.MarkRetryable(fmt.Errorf("elevenlabs HTTP synthesis timed out after %s: %w", s.config.SynthesisTimeout, requestCtx.Err()))
		}
		return nil, classifyError(fmt.Errorf("synthesize with elevenlabs HTTP API: %w", err))
	}
	if len(audio) == 0 {
		return nil, tts.MarkRetryable(tts.MarkEmptyAudio(
			fmt.Errorf("elevenlabs HTTP synthesis returned empty audio"),
		))
	}
	if !s.config.isMP3() && len(audio)%pcm16BytesPerSample != 0 {
		return nil, fmt.Errorf("elevenlabs HTTP synthesis returned an incomplete PCM sample")
	}
	s.appLogger.Info("[TTS] ElevenLabs HTTP request completed", "flow", s.httpFlowName(), "duration", time.Since(startedAt))
	return audio, nil
}

func (s *Synthesizer) synthesizeHTTP(ctx context.Context, text string) ([]byte, error) {
	if isDialogueModel(s.config.Model) {
		client, ok := s.client.(textToDialogueConverter)
		if !ok {
			return nil, fmt.Errorf("elevenlabs client does not support text-to-dialogue HTTP conversion")
		}
		return client.ConvertTextToDialogue(ctx, elevenlabstts.TextToDialogueConvertRequest{
			Inputs:  []elevenlabstts.TextToDialogueInput{{Text: text, VoiceID: s.config.VoiceID}},
			ModelID: s.config.Model, OutputFormat: elevenlabstts.OutputFormat(s.config.OutputFormat),
			LanguageCode: s.config.LanguageCode, Settings: dialogueSettingsFromVoiceSettings(s.config.VoiceSettings),
		})
	}
	client, ok := s.client.(textToSpeechConverter)
	if !ok {
		return nil, fmt.Errorf("elevenlabs client does not support text-to-speech HTTP conversion")
	}
	return client.ConvertTextToSpeech(ctx, elevenlabstts.TextToSpeechConvertRequest{
		Text: text, VoiceID: s.config.VoiceID, ModelID: s.config.Model,
		OutputFormat: elevenlabstts.OutputFormat(s.config.OutputFormat), LanguageCode: s.config.LanguageCode,
		VoiceSettings: s.config.VoiceSettings,
	})
}

func dialogueSettingsFromVoiceSettings(settings *elevenlabstts.VoiceSettings) *elevenlabstts.DialogueSettings {
	if settings == nil || settings.Stability == nil {
		return nil
	}
	return &elevenlabstts.DialogueSettings{Stability: settings.Stability}
}

func (s *Synthesizer) httpFlowName() string {
	if isDialogueModel(s.config.Model) {
		return transportDialogue
	}
	return transportSpeech
}

func (s *Synthesizer) SynthesizeStream(ctx context.Context, requestsCh <-chan tts.Request, emitSynthesizedAudio func(tts.Audio) error) error {
	if err := tts.ValidateStreamArgs(ctx, requestsCh, emitSynthesizedAudio); err != nil {
		return err
	}
	if s.config.isMP3() {
		return fmt.Errorf("elevenlabs streaming tts does not support mp3")
	}
	flow, err := s.connectSynthesisFlow(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = flow.connection.Close() }()
	s.startKeepAlive(ctx, flow.connection)

	var sequence int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err, ok := <-flow.connection.Errors():
			if !ok {
				return closedWebSocketError(false)
			}
			return classifyWebSocketError(err)
		case <-flow.connection.Done():
			return connectionClosedError(flow.connection, false)
		case request, ok := <-requestsCh:
			if !ok {
				s.appLogger.Debug("[TTS] ElevenLabs websocket stream completed", "flow", flow.name())
				return nil
			}
			reconnect, err := s.synthesizeRequest(ctx, flow, request, &sequence, emitSynthesizedAudio)
			if err != nil {
				return err
			}
			if reconnect {
				flow, err = s.reconnectSynthesisFlow(ctx, flow)
				if err != nil {
					return err
				}
			}
		}
	}
}

func (s *Synthesizer) connectSynthesisFlow(ctx context.Context) (synthesisFlow, error) {
	if isDialogueModel(s.config.Model) {
		return s.connectTextToDialogue(ctx)
	}
	return s.connectTextToSpeech(ctx)
}

func (s *Synthesizer) connectTextToSpeech(ctx context.Context) (synthesisFlow, error) {
	client, ok := s.client.(textToSpeechConnector)
	if !ok {
		return synthesisFlow{}, fmt.Errorf("elevenlabs client does not support text-to-speech websocket streaming")
	}
	stream, err := client.ConnectTextToSpeechWebSocket(ctx, &elevenlabstts.TextToSpeechWebSocketOptions{
		VoiceID:       s.config.VoiceID,
		ModelID:       s.config.Model,
		OutputFormat:  elevenlabstts.OutputFormat(s.config.OutputFormat),
		LanguageCode:  s.config.LanguageCode,
		VoiceSettings: s.config.VoiceSettings,
		APIKey:        s.config.APIKey,
	})
	if err != nil {
		return synthesisFlow{}, classifyError(fmt.Errorf("connect elevenlabs text-to-speech websocket: %w", err))
	}
	flow := synthesisFlow{connection: stream, kind: textToSpeechFlow}
	flow.send = func(requestCtx context.Context, text string) error {
		if err := stream.Send(requestCtx, elevenlabstts.TextToSpeechWebSocketRequest{Text: text, Flush: true}); err != nil {
			return tts.MarkRetryable(fmt.Errorf("send text to elevenlabs text-to-speech websocket: %w", err))
		}
		return nil
	}
	s.appLogger.Debug("[TTS] ElevenLabs websocket connected", "flow", flow.name())
	return flow, nil
}

func (s *Synthesizer) connectTextToDialogue(ctx context.Context) (synthesisFlow, error) {
	client, ok := s.client.(textToDialogueConnector)

	if !ok {
		return synthesisFlow{}, fmt.Errorf("elevenlabs client does not support text-to-dialogue websocket streaming")
	}

	stream, err := client.ConnectTextToDialogueWebSocket(ctx, &elevenlabstts.TextToDialogueWebSocketOptions{
		ModelID:       s.config.Model,
		OutputFormat:  elevenlabstts.OutputFormat(s.config.OutputFormat),
		LanguageCode:  s.config.LanguageCode,
		VoiceIDs:      []string{s.config.VoiceID},
		VoiceSettings: s.config.VoiceSettings,
		APIKey:        s.config.APIKey,
	})
	if err != nil {
		return synthesisFlow{}, classifyError(fmt.Errorf("connect elevenlabs text-to-dialogue websocket: %w", err))
	}
	flow := synthesisFlow{connection: stream, kind: textToDialogueFlow}
	flow.send = func(requestCtx context.Context, text string) error {
		request := elevenlabstts.TextToDialogueWebSocketRequest{
			// Each Venta request is already finalized by Flush. NewTurn would
			// finalize the previous pending segment before applying this text;
			// on the first request that segment is empty, so ElevenLabs emits an
			// empty is_final_audio_for_turn control message ahead of the audio.
			Inputs: []elevenlabstts.DialogueInput{{Text: text, VoiceID: s.config.VoiceID}}, Flush: true,
		}
		if err := stream.Send(requestCtx, request); err != nil {
			return tts.MarkRetryable(fmt.Errorf("send text to elevenlabs text-to-dialogue websocket: %w", err))
		}
		return nil
	}
	s.appLogger.Debug("[TTS] ElevenLabs websocket connected", "flow", flow.name())
	return flow, nil
}

func (s *Synthesizer) reconnectSynthesisFlow(ctx context.Context, previous synthesisFlow) (synthesisFlow, error) {
	_ = previous.connection.Close()
	flow, err := s.connectSynthesisFlow(ctx)
	if err != nil {
		return synthesisFlow{}, err
	}
	s.startKeepAlive(ctx, flow.connection)
	return flow, nil
}

func (s *Synthesizer) startKeepAlive(ctx context.Context, connection synthesisWebSocket) {
	go func() {
		ticker := time.NewTicker(webSocketKeepAliveInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-connection.Done():
				return
			case <-ticker.C:
				if err := connection.KeepAlive(ctx); err != nil {
					return
				}
			}
		}
	}()
}

func (s *Synthesizer) synthesizeRequest(ctx context.Context, flow synthesisFlow, request tts.Request, sequence *int64, emitSynthesizedAudio func(tts.Audio) error) (bool, error) {
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return false, fmt.Errorf("synthesis text is required")
	}
	if channelClosed(request.Clear) {
		return false, emitFinalized(emitSynthesizedAudio, *sequence, text, true)
	}

	requestCtx, cancel := context.WithTimeout(ctx, s.config.SynthesisTimeout)
	defer cancel()
	if err := flow.send(requestCtx, text); err != nil {
		return false, err
	}

	startedAt := time.Now()
	state := synthesisState{}
	for {
		if channelClosed(request.Clear) {
			return true, emitFinalized(emitSynthesizedAudio, *sequence, text, true)
		}

		event, interrupted, err := waitForSynthesisEvent(ctx, requestCtx, flow.connection, request.Clear, s.config.SynthesisTimeout)
		if err != nil {
			return false, err
		}

		if interrupted {
			return true, emitFinalized(emitSynthesizedAudio, *sequence, text, true)
		}
		// clear and an already-buffered audio event can become ready together.
		// Recheck before emitting so interruption does not leak stale audio.
		if channelClosed(request.Clear) {
			return true, emitFinalized(emitSynthesizedAudio, *sequence, text, true)
		}
		switch event := event.(type) {
		case *elevenlabstts.WebSocketAudioEvent:
			if err := s.handleAudioEvent(event, text, sequence, &state, emitSynthesizedAudio); err != nil {
				return false, err
			}
			continue
		case *elevenlabstts.WebSocketFinalAudioForTurnEvent, *elevenlabstts.WebSocketFinalEvent:
			// Both terminal shapes complete the active synthesis request.
		default:
			return false, fmt.Errorf("elevenlabs websocket returned an invalid event variant")
		}

		if err := state.validateComplete(); err != nil {
			return false, err
		}
		s.appLogger.Info("[TTS] ElevenLabs request completed", "flow", flow.name(), "duration", time.Since(startedAt))
		return false, emitFinalized(emitSynthesizedAudio, *sequence, text, false)
	}
}

func waitForSynthesisEvent(ctx, requestCtx context.Context, connection synthesisWebSocket, clear <-chan struct{}, timeout time.Duration) (elevenlabstts.WebSocketEvent, bool, error) {
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case <-requestCtx.Done():
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, tts.MarkRetryable(fmt.Errorf("elevenlabs websocket synthesis timed out after %s", timeout))
	case <-clear:
		return nil, true, nil
	case err, ok := <-connection.Errors():
		if !ok {
			return nil, false, closedWebSocketError(true)
		}
		return nil, false, classifyWebSocketError(err)
	case <-connection.Done():
		return nil, false, connectionClosedError(connection, true)
	case event, ok := <-connection.Events():
		if !ok {
			return nil, false, closedWebSocketError(true)
		}
		return event, false, nil
	}
}

type synthesisState struct {
	carry        []byte
	emittedAudio bool
}

func (s *Synthesizer) handleAudioEvent(event *elevenlabstts.WebSocketAudioEvent, text string, sequence *int64, state *synthesisState, emitSynthesizedAudio func(tts.Audio) error) error {
	if len(event.Audio) == 0 {
		return nil
	}
	combined := append(append([]byte(nil), state.carry...), event.Audio...)
	completeLength := len(combined) - len(combined)%pcm16BytesPerSample
	state.carry = append(state.carry[:0], combined[completeLength:]...)
	if completeLength == 0 {
		return nil
	}
	(*sequence)++
	audio := combined[:completeLength]
	if err := emitSynthesizedAudio(tts.Audio{
		Sequence: *sequence, Data: audio, Text: text,
		Duration: voxaudio.PCM16Duration(len(audio), s.config.SampleRate, 1), CreatedAt: time.Now().UTC(),
	}); err != nil {
		return fmt.Errorf("emit synthesized audio: %w", err)
	}
	state.emittedAudio = true
	return nil
}

func (s synthesisState) validateComplete() error {
	if len(s.carry) != 0 {
		return fmt.Errorf("elevenlabs websocket returned an incomplete PCM sample")
	}
	if !s.emittedAudio {
		return tts.MarkRetryable(tts.MarkEmptyAudio(
			fmt.Errorf("elevenlabs websocket completed the synthesis turn without audio"),
		))
	}
	return nil
}

func isDialogueModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), dialogueModelPrefix)
}

func emitFinalized(emitSynthesizedAudio func(tts.Audio) error, sequence int64, text string, cleared bool) error {
	if err := emitSynthesizedAudio(tts.Audio{
		Sequence: sequence, Text: text, CreatedAt: time.Now().UTC(), Finalized: true, Cleared: cleared,
	}); err != nil {
		return fmt.Errorf("emit synthesized audio finalization: %w", err)
	}
	return nil
}

func channelClosed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// connectionClosedError reports why a closed connection ended. The read loop
// buffers a protocol error before it signals Done, but select picks randomly
// when both are ready, so look for the real error first; otherwise a fatal
// error such as an auth failure would be misreported as a retryable close.
func connectionClosedError(connection synthesisWebSocket, activeRequest bool) error {
	select {
	case err, ok := <-connection.Errors():
		if ok && err != nil {
			return classifyWebSocketError(err)
		}
	default:
	}
	return closedWebSocketError(activeRequest)
}

func closedWebSocketError(activeRequest bool) error {
	message := websocketClosedMessage
	if activeRequest {
		message += activeRequestSuffix
	}
	return tts.MarkRetryable(fmt.Errorf("%s", message))
}

func classifyError(err error) error {
	var httpErr *elevenlabstts.HTTPError
	if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusTooManyRequests || httpErr.StatusCode >= http.StatusInternalServerError) {
		return tts.MarkRetryable(err)
	}
	var apiErr *elevenlabstts.APIError
	if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusTooManyRequests || apiErr.StatusCode >= http.StatusInternalServerError) {
		return tts.MarkRetryable(err)
	}
	var networkErr interface{ Timeout() bool }
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return tts.MarkRetryable(err)
	}
	return err
}

func classifyWebSocketError(err error) error {
	var protocolErr *elevenlabstts.WebSocketError
	if errors.As(err, &protocolErr) {
		identifier := strings.ToLower(strings.TrimSpace(protocolErr.Identifier))
		if protocolErr.Code == http.StatusTooManyRequests || (protocolErr.Code >= http.StatusInternalServerError && protocolErr.Code < statusServerErrorEnd) ||
			identifier == errorRateLimited || identifier == errorSystemBusy || identifier == errorTooManyConcurrent {
			return tts.MarkRetryable(err)
		}
		return err
	}
	return tts.MarkRetryable(err)
}
