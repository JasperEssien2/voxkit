package wsserver

import (
	"fmt"
	"io"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/internal/ids"
	"github.com/JasperEssien2/voxkit/stt"
	"github.com/JasperEssien2/voxkit/vad"
)

// turnFeeder converts client audio into speech turns.
type turnFeeder interface {
	// audio handles one binary client message.
	audio(data []byte) error
	// finalize ends the current turn, if any.
	finalize() error
	// flush ends the stream: pending audio is processed and the turn ended.
	flush() error
	close()
}

// speechSink receives turn audio; for VAD-only sessions it is nil.
type speechSink func(stt.Speech) error

func validatePCM(data []byte, format AudioFormat) error {
	if len(data) == 0 {
		return fmt.Errorf("audio message is empty")
	}
	if len(data)%format.frameBytes() != 0 {
		return fmt.Errorf("audio message must contain whole %d-channel PCM16 samples; got %d bytes", format.Channels, len(data))
	}
	return nil
}

// manualFeeder groups audio into turns that the client ends with "finalize".
type manualFeeder struct {
	format AudioFormat
	sink   speechSink
	// maxTurn caps the audio buffered for one turn; zero disables the cap.
	maxTurn      time.Duration
	turnID       string
	turnDuration time.Duration
	sequence     int64
}

func (f *manualFeeder) audio(data []byte) error {
	if err := validatePCM(data, f.format); err != nil {
		return err
	}
	duration := audio.PCM16Duration(len(data), f.format.SampleRate, f.format.Channels)
	// A client that never sends "finalize" must not make the provider buffer
	// audio without bound: close the turn and start a new one instead.
	if f.maxTurn > 0 && f.turnID != "" && f.turnDuration+duration > f.maxTurn {
		if err := f.finalize(); err != nil {
			return err
		}
	}
	if f.turnID == "" {
		f.turnID = ids.NewTimestampID()
	}
	f.turnDuration += duration
	f.sequence++
	frame := audio.Frame{
		Sequence: f.sequence, Data: append([]byte(nil), data...),
		SampleRate: f.format.SampleRate, Channels: f.format.Channels,
		Duration: duration,
		Energy:   audio.PCM16RMS(data), CapturedAt: time.Now().UTC(),
	}
	return f.sink(stt.Chunk(f.turnID, frame))
}

func (f *manualFeeder) finalize() error {
	if f.turnID == "" {
		return nil
	}
	turnID := f.turnID
	f.turnID = ""
	f.turnDuration = 0
	return f.sink(stt.FinalizeTurn(turnID))
}

func (f *manualFeeder) flush() error { return f.finalize() }
func (f *manualFeeder) close()       {}

// vadFeeder re-frames audio for the detector and lets a vad.Segmenter decide
// turn boundaries. Speech audio is forwarded to sink when one is set.
type vadFeeder struct {
	session   *session
	format    AudioFormat
	framer    *audio.Framer
	segmenter *vad.Segmenter
	detector  vad.Detector
	sink      speechSink
	onEvent   func(sessionID string, event vad.Event)
}

func newVADFeeder(s *session, format AudioFormat, options VADOptions, sink speechSink) (*vadFeeder, error) {
	detector, err := options.NewDetector()
	if err != nil {
		return nil, fmt.Errorf("create vad detector: %w", err)
	}
	if detector == nil {
		return nil, fmt.Errorf("create vad detector: factory returned nil")
	}
	framer, err := audio.NewFramer(audio.FramerConfig{
		SampleRate: format.SampleRate, Channels: format.Channels, FrameSamples: options.frameSamples(format),
	})
	if err != nil {
		closeDetector(detector)
		return nil, err
	}
	segmenter, err := vad.NewSegmenter(detector, options.turnConfig(s.logger))
	if err != nil {
		closeDetector(detector)
		return nil, err
	}
	return &vadFeeder{session: s, format: format, framer: framer, segmenter: segmenter, detector: detector, sink: sink, onEvent: options.OnEvent}, nil
}

func (f *vadFeeder) audio(data []byte) error {
	if err := validatePCM(data, f.format); err != nil {
		return err
	}
	return f.process(f.framer.Push(data, time.Now().UTC()))
}

func (f *vadFeeder) process(frames []audio.Frame) error {
	for _, frame := range frames {
		events, err := f.segmenter.Process(f.session.ctx, frame)
		if err != nil {
			if f.session.ctx.Err() != nil {
				return f.session.ctx.Err()
			}
			// A failed frame is skipped; the stream keeps going.
			f.session.logger.Error("[WS] vad detection failed", "session_id", f.session.id, "error", err)
			f.session.sendErrorText(err.Error())
			continue
		}
		if err := f.handle(events); err != nil {
			return err
		}
	}
	return nil
}

func (f *vadFeeder) handle(events []vad.Event) error {
	for _, event := range events {
		if f.onEvent != nil {
			f.onEvent(f.session.id, event)
		}
		if message := vadMessage(event); message != nil {
			f.session.sendJSON(message)
		}
		if f.sink == nil {
			continue
		}
		var err error
		switch event := event.(type) {
		case vad.SpeechStartedEvent:
			err = f.sink(stt.Chunk(event.SpeechTurnID, event.Frames...))
		case vad.SpeechResumedEvent:
			err = f.sink(stt.Chunk(event.SpeechTurnID, event.Frames...))
		case vad.EndTurnEvent:
			err = f.sink(stt.FinalizeTurn(event.SpeechTurnID))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (f *vadFeeder) finalize() error { return f.handle(f.segmenter.Flush()) }

func (f *vadFeeder) flush() error {
	if err := f.process(f.framer.Flush(true)); err != nil {
		return err
	}
	return f.finalize()
}

func (f *vadFeeder) close() { closeDetector(f.detector) }

func closeDetector(detector vad.Detector) {
	if closer, ok := detector.(io.Closer); ok {
		_ = closer.Close()
	}
	if closer, ok := detector.(interface{ Close() }); ok {
		closer.Close()
	}
}
